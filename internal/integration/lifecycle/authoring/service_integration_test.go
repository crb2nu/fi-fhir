//go:build integration

package authoring

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"gitlab.flexinfer.ai/libs/fi-fhir/internal/api/requestsecurity"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/connection"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/lifecycle"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/registry"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/integration"
)

func authoringCaller(roles ...string) context.Context {
	return requestsecurity.WithSecurityContext(context.Background(), integration.SecurityContext{
		TenantID: testTenant,
		Principal: integration.Principal{
			ID: "engineer-1", Kind: integration.PrincipalKindHuman, AuthMethod: "oidc", Roles: roles,
		},
	})
}

type catalogFixture struct {
	Kind           connection.Kind             `json:"kind"`
	Spec           json.RawMessage             `json:"spec"`
	SecretBindings []integration.SecretBinding `json:"secret_bindings"`
}

// compileFixture declares and compiles one connection from the connection
// catalog's own testdata, returning its revision.
func compileFixture(t *testing.T, service *connection.Service, ctx context.Context, kind connection.Kind, id string) connection.Revision {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "connection", "testdata", string(kind)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture catalogFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	direction, _ := kind.Direction()
	created, err := service.Create(ctx, connection.CreateRequest{
		ID: id, Direction: direction, Kind: kind, Name: "fixture " + id,
		Spec: fixture.Spec, SecretBindings: fixture.SecretBindings, Reason: "declare " + id,
	})
	if err != nil {
		t.Fatalf("create %s: %v", id, err)
	}
	result, err := service.Compile(ctx, connection.CommandRequest{ID: id, ExpectedVersion: created.Version, Reason: "compile " + id})
	if err != nil || result.Revision == nil {
		t.Fatalf("compile %s: %v %v", id, err, result.Problems)
	}
	return *result.Revision
}

func problemCodes(problems []connection.Problem) []string {
	codes := make([]string, 0, len(problems))
	for _, problem := range problems {
		codes = append(codes, problem.Code)
	}
	return codes
}

// The definition editor end to end against PostgreSQL, composed as serve
// composes it: the lifecycle catalog with the mode-dispatching validator over
// CatalogFacts, the connection catalog, and the golden static registry. Compiled MLLP and
// FHIR connections plus registry entry adt-east become a draft; the
// pre-flight refuses an unbound secret, a destination the workflow does not
// deliver to, and a taken revision ID without writing; STATIC fails while no
// replica mounts the source and passes once one reports it; a stale version is
// a conflict; approve and publish produce the approval event and a
// digest-verified release; REAL is refused for a source this replica does not
// mount, SKIP with a short reason is refused, and a caller without the
// deployment grant cannot write.
func TestDefinitionAuthoringPostgres_EditorAuthorsValidatesApprovesAndPublishes(t *testing.T) {
	ctx := t.Context()
	db := authoringDB(t)
	store, err := connection.NewPostgresStore(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	// The same facts serve's STATIC check reads, bound late as serve binds them.
	var facts CatalogFacts
	validators := Validators{Skip: SkipValidator(), Static: StaticValidator(facts.Checks())}
	catalog, err := lifecycle.NewPostgresCatalog(db, lifecycle.Config{ValidateConnection: validators.Func()})
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	connections, err := connection.NewService(store, catalog, nil, testTenant)
	if err != nil {
		t.Fatal(err)
	}
	facts.Bind(connections, nil)
	file, err := os.Open(filepath.Join("..", "..", "..", "..", "testdata", "golden", "integration", "adt-http", "preview-registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	static, err := registry.DecodeStaticRegistry(file)
	_ = file.Close()
	if err != nil {
		t.Fatal(err)
	}
	proven, err := NewRegistry(testTenant, static)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(Config{Catalog: catalog, Revisions: connections, Registry: proven, TenantID: testTenant})
	if err != nil {
		t.Fatal(err)
	}

	writer := authoringCaller(ReadRole, WriteRole)
	source := compileFixture(t, connections, writer, connection.KindMLLP, "adt-mllp")
	primary := compileFixture(t, connections, writer, connection.KindFHIR, "fhir-primary")
	other := compileFixture(t, connections, writer, connection.KindFHIR, "fhir-other")

	artifacts, err := service.RegistryArtifacts(writer)
	if err != nil {
		t.Fatal(err)
	}
	var adtEast *RegistryArtifact
	for index := range artifacts {
		if artifacts[index].IntegrationID == "adt-east" {
			adtEast = &artifacts[index]
		}
	}
	if adtEast == nil {
		t.Fatalf("registry artifacts %+v lack adt-east", artifacts)
	}

	reference := func(provider integration.SecretProviderKind, key string) integration.SecretReference {
		return integration.SecretReference{Provider: provider, Key: key}
	}
	input := DraftInput{
		DefinitionID: "adt-east-mllp", RevisionID: "v1",
		Source:       RevisionRef{ArtifactID: source.ArtifactID, RevisionID: source.RevisionID},
		Destinations: []RevisionRef{{ArtifactID: primary.ArtifactID, RevisionID: primary.RevisionID}},
		Profile:      adtEast.Profile, Workflow: adtEast.Workflow,
		SecretBindings: []integration.SecretBinding{
			{Name: "mllp-server-cert", Reference: reference(integration.SecretProviderFile, "mllp/server-cert.pem")},
			{Name: "mllp-server-key", Reference: reference(integration.SecretProviderFile, "mllp/server-key.pem")},
			{Name: "mllp-client-ca", Reference: reference(integration.SecretProviderFile, "mllp/client-ca.pem")},
			{Name: "fhir-token", Reference: reference(integration.SecretProviderEnvironment, "FHIR_PRIMARY_TOKEN")},
			{Name: "fhir-ca", Reference: reference(integration.SecretProviderFile, "destinations/fhir-ca.pem")},
		},
	}

	// Pre-flight refusals write nothing.
	unbound := input
	unbound.SecretBindings = input.SecretBindings[1:]
	wrongDestination := input
	wrongDestination.Destinations = []RevisionRef{{ArtifactID: other.ArtifactID, RevisionID: other.RevisionID}}
	for _, test := range []struct {
		name  string
		input DraftInput
		code  string
	}{
		{"unbound secret", unbound, connection.CodeUnboundSecret},
		{"workflow destination missing", wrongDestination, CodeWorkflowDestinationMissing},
	} {
		result, err := service.CreateDraft(writer, test.input, "author the east MLLP definition")
		if err != nil || result.Definition != nil || !contains(problemCodes(result.Problems), test.code) {
			t.Fatalf("%s: result %+v, %v; want problem %s", test.name, result, err, test.code)
		}
	}
	if rows, err := catalog.ListDefinitions(ctx, testTenant, true, "", "", 10); err != nil || len(rows) != 0 {
		t.Fatalf("a refused draft wrote %d rows (%v)", len(rows), err)
	}

	problems, err := service.Check(writer, input)
	if err != nil || connection.HasBlocking(problems) {
		t.Fatalf("check = %+v, %v", problems, err)
	}
	created, err := service.CreateDraft(writer, input, "author the east MLLP definition")
	if err != nil || created.Definition == nil {
		t.Fatalf("create = %+v, %v", created, err)
	}
	definition := created.Definition
	if definition.Snapshot.State != integration.DeploymentStateDraft || definition.Snapshot.Version != 1 ||
		definition.Revision.Source.Digest != source.Digest || definition.Revision.Source.SourceID != "adt-east" ||
		definition.Revision.Deployment.ConnectionValidation.MaxAgeSeconds != DefaultValidationMaxAgeSeconds {
		t.Fatalf("draft = %+v", definition)
	}
	// Identical content is the stored revision (the seed's resume rule);
	// different content under the same ID is refused.
	again, err := service.CreateDraft(writer, input, "author the east MLLP definition")
	if err != nil || again.Definition == nil || again.Definition.Revision.Digest != definition.Revision.Digest {
		t.Fatalf("identical second create = %+v, %v", again, err)
	}
	changed := input
	changed.SecretBindings = append([]integration.SecretBinding(nil), input.SecretBindings...)
	changed.SecretBindings[0].Reference.Key = "mllp/another-cert.pem"
	conflict, err := service.CreateDraft(writer, changed, "author the east MLLP definition")
	if err != nil || conflict.Definition != nil || !contains(problemCodes(conflict.Problems), CodeAlreadyExists) {
		t.Fatalf("changed second create = %+v, %v", conflict, err)
	}

	command := Command{DefinitionID: "adt-east-mllp", RevisionID: "v1", ExpectedVersion: 1, Reason: "static check of the east listener"}
	validated, err := service.Validate(writer, command, ModeStatic)
	if err != nil || validated.Snapshot.State != integration.DeploymentStateDraft || validated.Validation == nil ||
		validated.Validation.Passed || !reflect.DeepEqual(validated.Validation.Codes, []string{CodeStatic, CodeSourceNotMounted, CodeBindingsNotChecked}) {
		t.Fatalf("unmounted static = %+v, %v", validated, err)
	}
	if err := store.UpsertObservation(ctx, connection.Observation{
		TenantID: testTenant, ReplicaID: "replica-a", Adapter: connection.AdapterMLLP, DefinitionID: "adt-east-mllp",
		ArtifactID: source.ArtifactID, RevisionID: source.RevisionID, Digest: source.Digest,
	}); err != nil {
		t.Fatal(err)
	}
	command.ExpectedVersion = validated.Snapshot.Version
	validated, err = service.Validate(writer, command, ModeStatic)
	if err != nil || validated.Snapshot.State != integration.DeploymentStateValidated || !validated.Validation.Passed ||
		!reflect.DeepEqual(validated.Validation.Codes, []string{CodeStatic, CodeSourceMounted, CodeBindingsNotChecked}) {
		t.Fatalf("mounted static = %+v, %v", validated, err)
	}

	if _, err := service.Validate(writer, command, ModeReal); !errors.Is(err, ErrRealUnavailable) {
		t.Fatalf("real for an unmounted batch source = %v", err)
	}
	short := command
	short.ExpectedVersion = validated.Snapshot.Version
	short.Reason = "too short"
	if _, err := service.Validate(writer, short, ModeSkip); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("skip with a short reason = %v", err)
	}
	if _, err := service.Approve(authoringCaller(ReadRole), Command{
		DefinitionID: "adt-east-mllp", RevisionID: "v1", ExpectedVersion: validated.Snapshot.Version, Reason: "approve",
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("approve without the deployment grant = %v", err)
	}
	if _, err := service.Approve(writer, Command{
		DefinitionID: "adt-east-mllp", RevisionID: "v1", ExpectedVersion: 1, Reason: "approve",
	}); !errors.Is(err, lifecycle.ErrVersionConflict) {
		t.Fatalf("approve at a stale version = %v", err)
	}
	approved, err := service.Approve(writer, Command{
		DefinitionID: "adt-east-mllp", RevisionID: "v1", ExpectedVersion: validated.Snapshot.Version, Reason: "approve the east listener",
	})
	if err != nil || approved.Snapshot.State != integration.DeploymentStateApproved || approved.Approval == nil ||
		approved.Approval.Audit.Reason != "approve the east listener" {
		t.Fatalf("approve = %+v, %v", approved, err)
	}
	published, err := service.Publish(writer, Command{
		DefinitionID: "adt-east-mllp", RevisionID: "v1", ExpectedVersion: approved.Snapshot.Version, Reason: "publish the east listener",
	})
	if err != nil || published.Snapshot.State != integration.DeploymentStatePublished || published.Release == nil ||
		published.Release.ApprovalEventID != approved.Approval.ID || published.Release.ValidationID != validated.Validation.ID {
		t.Fatalf("publish = %+v, %v", published, err)
	}
	rows, err := service.List(authoringCaller(ReadRole), false)
	if err != nil || len(rows) != 1 || rows[0].Revision.Digest != definition.Revision.Digest {
		t.Fatalf("list = %+v, %v", rows, err)
	}
	// The definition now appears in both connections' references.
	used, err := connections.Get(writer, source.ArtifactID)
	if err != nil || len(used.References) != 1 || used.References[0].State != string(integration.DeploymentStatePublished) {
		t.Fatalf("source references = %+v, %v", used.References, err)
	}
}

// ListDefinitions pages by keyset against PostgreSQL: six snapshots, two of
// them retired and two definitions holding two revisions each, read two at a
// time come back in (definition, revision) order with no duplicate and no
// gap, with and without retired revisions; Service.List returns the same
// rows; and the per-call limit, the tenant and a half-empty cursor are still
// refused.
func TestDefinitionAuthoringPostgres_ListDefinitionsPagesByKeyset(t *testing.T) {
	ctx := t.Context()
	db := authoringDB(t)
	validators := Validators{Skip: SkipValidator()}
	catalog, err := lifecycle.NewPostgresCatalog(db, lifecycle.Config{ValidateConnection: validators.Func()})
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	type seed struct {
		definitionID, revisionID string
		retired                  bool
	}
	// Created out of order, so the listing's order is the query's.
	seeds := []seed{
		{"gamma", "v2", true}, {"alpha", "v2", false}, {"delta", "v1", false},
		{"beta", "v1", true}, {"gamma", "v1", false}, {"alpha", "v1", false},
	}
	for _, seed := range seeds {
		revision := testDefinitionRevision(t, seed.definitionID, seed.revisionID, "mllp-"+seed.definitionID)
		snapshot, err := catalog.CreateDraft(ctx, revision)
		if err != nil {
			t.Fatalf("create %s/%s: %v", seed.definitionID, seed.revisionID, err)
		}
		if !seed.retired {
			continue
		}
		snapshot, err = catalog.ValidateConnection(WithMode(ctx, ModeSkip), testCommand(revision, snapshot.Version, "skip validation to seed a retired revision"))
		if err != nil {
			t.Fatalf("validate %s/%s: %v", seed.definitionID, seed.revisionID, err)
		}
		for _, step := range []func(context.Context, lifecycle.Command) (lifecycle.Snapshot, error){catalog.Approve, catalog.Publish, catalog.Retire} {
			snapshot, err = step(ctx, testCommand(revision, snapshot.Version, "seed a retired revision"))
			if err != nil {
				t.Fatalf("advance %s/%s from %s: %v", seed.definitionID, seed.revisionID, snapshot.State, err)
			}
		}
		if snapshot.State != integration.DeploymentStateRetired {
			t.Fatalf("%s/%s state = %s, want retired", seed.definitionID, seed.revisionID, snapshot.State)
		}
	}

	ref := func(definitionID, revisionID string) string { return definitionID + "/" + revisionID }
	for _, test := range []struct {
		includeRetired bool
		want           []string
	}{
		{false, []string{ref("alpha", "v1"), ref("alpha", "v2"), ref("delta", "v1"), ref("gamma", "v1")}},
		{true, []string{ref("alpha", "v1"), ref("alpha", "v2"), ref("beta", "v1"), ref("delta", "v1"), ref("gamma", "v1"), ref("gamma", "v2")}},
	} {
		var got []string
		afterDefinitionID, afterRevisionID := "", ""
		for pages := 0; ; pages++ {
			if pages > len(test.want) {
				t.Fatalf("includeRetired=%v: paging did not end; read %v", test.includeRetired, got)
			}
			page, err := catalog.ListDefinitions(ctx, testTenant, test.includeRetired, afterDefinitionID, afterRevisionID, 2)
			if err != nil {
				t.Fatalf("includeRetired=%v: page after %q/%q: %v", test.includeRetired, afterDefinitionID, afterRevisionID, err)
			}
			if len(page) > 2 {
				t.Fatalf("includeRetired=%v: page of %d rows over the limit of 2", test.includeRetired, len(page))
			}
			for _, row := range page {
				if row.Revision.Reference() != row.Snapshot.DefinitionRevision {
					t.Fatalf("row revision %+v does not match its snapshot %+v", row.Revision.Reference(), row.Snapshot.DefinitionRevision)
				}
				got = append(got, ref(row.Snapshot.DefinitionRevision.ArtifactID, row.Snapshot.DefinitionRevision.RevisionID))
			}
			if len(page) < 2 {
				break
			}
			last := page[len(page)-1].Snapshot.DefinitionRevision
			afterDefinitionID, afterRevisionID = last.ArtifactID, last.RevisionID
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Fatalf("includeRetired=%v: paged %v, want %v", test.includeRetired, got, test.want)
		}

		service, err := NewService(Config{Catalog: catalog, Revisions: &fakeRevisions{}, Registry: &Registry{}, TenantID: testTenant})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := service.List(authoringCaller(ReadRole), test.includeRetired)
		if err != nil || len(rows) != len(test.want) {
			t.Fatalf("includeRetired=%v: service list = %d rows, %v", test.includeRetired, len(rows), err)
		}
		for index, row := range rows {
			if got := ref(row.Snapshot.DefinitionRevision.ArtifactID, row.Snapshot.DefinitionRevision.RevisionID); got != test.want[index] {
				t.Fatalf("includeRetired=%v: service row %d = %s, want %s", test.includeRetired, index, got, test.want[index])
			}
		}
	}

	for _, test := range []struct {
		name                               string
		tenantID                           string
		afterDefinitionID, afterRevisionID string
		limit                              int
	}{
		{name: "limit over 500", tenantID: testTenant, limit: 501},
		{name: "zero limit", tenantID: testTenant, limit: 0},
		{name: "invalid tenant", tenantID: " tenant-a", limit: 2},
		{name: "cursor without a revision", tenantID: testTenant, afterDefinitionID: "alpha", limit: 2},
		{name: "cursor without a definition", tenantID: testTenant, afterRevisionID: "v1", limit: 2},
		{name: "invalid cursor", tenantID: testTenant, afterDefinitionID: "alpha\n", afterRevisionID: "v1", limit: 2},
	} {
		rows, err := catalog.ListDefinitions(ctx, test.tenantID, true, test.afterDefinitionID, test.afterRevisionID, test.limit)
		if !errors.Is(err, lifecycle.ErrInvalidCommand) || rows != nil {
			t.Fatalf("%s: = %d rows, %v; want ErrInvalidCommand", test.name, len(rows), err)
		}
	}
}

// testDefinitionRevision is testDefinition at a chosen revision ID, so one
// definition can hold several revisions.
func testDefinitionRevision(t *testing.T, definitionID, revisionID, sourceArtifactID string) integration.IntegrationDefinitionRevision {
	t.Helper()
	revision, err := BuildDefinition(Draft{
		DefinitionID: definitionID, RevisionID: revisionID, TenantID: testTenant,
		Source: Source{
			Ref:      integration.ArtifactRevisionRef{ArtifactID: sourceArtifactID, RevisionID: "1", Digest: testDigest('a')},
			SourceID: sourceArtifactID, Kind: SourceKindMLLP,
		},
		Profile:  integration.ArtifactRevisionRef{ArtifactID: "profile-adt", RevisionID: "1", Digest: testDigest('b')},
		Workflow: integration.ArtifactRevisionRef{ArtifactID: "workflow-adt", RevisionID: "1", Digest: testDigest('c')},
		Destinations: []Destination{{Ref: integration.DestinationRevisionRef{
			ArtifactRevisionRef: integration.ArtifactRevisionRef{ArtifactID: "fhir-primary", RevisionID: "1", Digest: testDigest('d')},
			Class:               integration.DestinationClassSandbox,
		}}},
		Policy:     DefaultPolicy(),
		Deployment: DefaultDeploymentPolicy(0),
		Created: integration.AuditEnvelope{
			TenantID: testTenant, Principal: testPrincipal(), Reason: "author a test definition",
			OccurredAt: time.Now().UTC().Truncate(time.Second),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}
