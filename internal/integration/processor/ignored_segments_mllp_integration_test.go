//go:build integration

package processor_test

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lib/pq"

	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/fhirout"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/lifecycle"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/mllp"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/processor"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/events"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/integration"
)

// Synthetic values planted only in NK1 and IN1. They must not appear in any
// row the durable admission writes or in the FHIR Bundle built from it.
var ignoredMLLPSentinels = []string{"KINMLLPSENTINEL4414", "Quorvane", "INPLANMLLPSENTINEL4414", "Brindlecott"}

const ignoredMLLPProfileBase = `{"hl7v2":{"default_version":"2.5.1","timezone":"UTC"%s,"event_classifications":[{"message_type":"ADT^A01","condition":"PV1.2 == 'I'","event_type":"inpatient_admit","priority":1},{"message_type":"ADT^A01","event_type":"patient_admit","priority":2}]},"identifiers":{"assigning_authorities":[{"code":"HOSP","system":"urn:oid:1.2.3"}],"normalization":{"ssn_strip_dashes":true,"phone_normalize":false}}}`

const ignoredMLLPWorkflow = `dsl_version: "1"
name: mllp-ignored-segments
version: "1"
routes:
  - name: matched
    filter:
      event_type: patient_admit
    actions:
      - id: send-fhir
        type: fhir
        destination: fhir-primary
`

func ignoredMLLPFrame(controlID string) []byte {
	return []byte(strings.Join([]string{
		"MSH|^~\\&|SENDER|FAC|FI-FHIR|FAC|20260715120000-0400||ADT^A01^ADT_A01|" + controlID + "|P|2.5.1",
		"EVN|A01|20260715120000||||20260715115900-0400",
		"PID|1||MRN-123^^^HOSP^MR||Patient^Test||19800101|F",
		"NK1|1|KINMLLPSENTINEL4414|SPO|1 Quorvane Way^^Kincity^ST^00000",
		"PV1|1|I|UNIT^101^A^FAC||||||||||||||||visit-123|||||||||||||||||||||||||20260715120000",
		"IN1|1|INPLANMLLPSENTINEL4414|PAYER-1|Synthetic Payer||||||||||||Zyxwins^Brindlecott",
	}, "\r") + "\r")
}

// TestIgnoredSegmentsMLLPAdmission drives a frame carrying NK1 and IN1
// through the real MLLP listener, the durable processor and PostgreSQL. Under
// a profile that does not list both segments the frame is refused exactly as
// before the list existed (AR, or CR in commit-acknowledgment mode, with no
// durable row); under a profile that lists both it is accepted (AA, or CA),
// the stored diagnostics name each ignored segment and its position, and no
// planted value reaches the canonical event, the lineage, the delivery
// outbox, or the FHIR Bundle a `fhir` destination builds from the stored
// payload.
func TestIgnoredSegmentsMLLPAdmission(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_URL")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("POSTGRES_TEST_URL is required in CI")
		}
		t.Skip("POSTGRES_TEST_URL is required for the ignored-segment MLLP admission proof")
	}

	tests := []struct {
		name      string
		tolerance string
		mode      mllp.AcknowledgementMode
		want      string
	}{
		{name: "default profile application mode", mode: mllp.AcknowledgementModeApplication, want: "AR"},
		{name: "default profile commit mode", mode: mllp.AcknowledgementModeCommit, want: "CR"},
		{name: "IN1 unlisted application mode", tolerance: `,"tolerance":{"ignored_segments":["NK1"]}`, mode: mllp.AcknowledgementModeApplication, want: "AR"},
		{name: "IN1 unlisted commit mode", tolerance: `,"tolerance":{"ignored_segments":["NK1"]}`, mode: mllp.AcknowledgementModeCommit, want: "CR"},
		{name: "NK1 and IN1 listed application mode", tolerance: `,"tolerance":{"ignored_segments":["NK1","IN1"]}`, mode: mllp.AcknowledgementModeApplication, want: "AA"},
		{name: "NK1 and IN1 listed commit mode", tolerance: `,"tolerance":{"ignored_segments":["NK1","IN1"]}`, mode: mllp.AcknowledgementModeCommit, want: "CA"},
	}
	for index, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := ignoredMLLPDatabase(t, dsn, fmt.Sprintf("mllp_ignored_%d_%d", time.Now().UnixNano(), index))
			harness := newIgnoredMLLPHarness(t, db, fmt.Sprintf(ignoredMLLPProfileBase, tt.tolerance), tt.mode)

			code, errorCode := harness.roundTrip(t, ignoredMLLPFrame(fmt.Sprintf("control-%d", index)))
			if code != tt.want {
				t.Fatalf("ACK = %s (ERR-3 %q), want %s", code, errorCode, tt.want)
			}
			accepted := code == "AA" || code == "CA"
			if !accepted && errorCode != "INVALID_HL7V2_MESSAGE" {
				t.Fatalf("refusal ERR-3 = %q, want INVALID_HL7V2_MESSAGE", errorCode)
			}

			eventRows := ignoredMLLPRows(t, db, `SELECT event_type || ' ' || payload_json::text FROM integration_canonical_events`)
			lineage := ignoredMLLPRows(t, db, `SELECT diagnostics_json::text FROM integration_message_lineage`)
			outbox := ignoredMLLPRows(t, db, `SELECT payload_json::text FROM integration_delivery_outbox`)
			receipts := ignoredMLLPRows(t, db, `SELECT row_to_json(r)::text FROM integration_receipts r`)
			for where, rows := range map[string][]string{"canonical events": eventRows, "lineage": lineage, "delivery outbox": outbox, "receipts": receipts} {
				for _, row := range rows {
					assertNoIgnoredMLLPSentinel(t, where, row)
				}
			}
			if !accepted {
				if len(eventRows) != 0 || len(outbox) != 0 {
					t.Fatalf("a refused frame was durably admitted: %d events, %d outbox rows", len(eventRows), len(outbox))
				}
				return
			}

			if len(eventRows) != 1 || len(lineage) != 1 || len(outbox) != 1 {
				t.Fatalf("accepted frame wrote %d events, %d lineage rows, %d outbox rows; want 1 each", len(eventRows), len(lineage), len(outbox))
			}
			var diagnostics []struct {
				Code     string `json:"code"`
				Stage    string `json:"stage"`
				Severity string `json:"severity"`
				Path     string `json:"path"`
			}
			if err := json.Unmarshal([]byte(lineage[0]), &diagnostics); err != nil {
				t.Fatalf("decode stored diagnostics %s: %v", lineage[0], err)
			}
			var ignored []string
			for _, diagnostic := range diagnostics {
				if diagnostic.Code == "IGNORED_SEGMENT" {
					ignored = append(ignored, diagnostic.Severity+" "+diagnostic.Stage+" "+diagnostic.Path)
				}
			}
			if want := []string{"warning syntactic segments[3].NK1", "warning syntactic segments[5].IN1"}; strings.Join(ignored, ",") != strings.Join(want, ",") {
				t.Fatalf("stored IGNORED_SEGMENT diagnostics = %v, want %v (all: %s)", ignored, want, lineage[0])
			}

			eventType, payload, _ := strings.Cut(eventRows[0], " ")
			projection, err := fhirout.Project(events.EventType(eventType), json.RawMessage(payload))
			if err != nil {
				t.Fatalf("fhirout.Project(stored payload): %v", err)
			}
			bundle, err := fhirout.CreateConditionalTransactionBundle(projection)
			if err != nil {
				t.Fatalf("CreateConditionalTransactionBundle: %v", err)
			}
			encoded, err := json.Marshal(bundle)
			if err != nil {
				t.Fatalf("marshal bundle: %v", err)
			}
			assertNoIgnoredMLLPSentinel(t, "the FHIR delivery Bundle", string(encoded))
			if !strings.Contains(string(encoded), "MRN-123") {
				t.Fatalf("the Bundle lacks the PID identifier, so the scan proved nothing: %s", encoded)
			}
		})
	}
}

type ignoredMLLPHarness struct {
	address string
	source  mllp.SourceRevision
}

func newIgnoredMLLPHarness(t *testing.T, db *sql.DB, profileJSON string, mode mllp.AcknowledgementMode) ignoredMLLPHarness {
	t.Helper()
	ctx := t.Context()
	source, err := mllp.NewSourceRevision(mllp.SourceRevisionInput{
		ArtifactID: "mllp-source", RevisionID: "source-v1", SourceID: "hospital-a",
		ListenAddress: "127.0.0.1:2575", Encoding: "utf-8",
		Framing:  mllp.FramingPolicy{StartByte: mllp.StandardStartByte, EndByte: mllp.StandardEndByte, TrailerByte: mllp.StandardTrailerByte},
		Timeouts: mllp.TimeoutPolicy{ReadSeconds: 5, WriteSeconds: 5, IdleSeconds: 5, ProcessSeconds: 10},
		TLS:      mllp.TLSPolicy{Mode: mllp.TLSModeDisabled}, Clients: mllp.ClientPolicy{AllowedCIDRs: []string{"127.0.0.0/8"}},
		Acknowledgements: mllp.AcknowledgementPolicy{Mode: mode, IncludeErrorSegment: true},
		MaxMessageBytes:  8192, MaxConnections: 4,
	})
	if err != nil {
		t.Fatalf("NewSourceRevision: %v", err)
	}
	profileRef, err := processor.NewProfileRevisionReference("profile-adt", 1, []byte(profileJSON))
	if err != nil {
		t.Fatalf("NewProfileRevisionReference: %v", err)
	}
	workflowRef, err := processor.NewWorkflowRevisionReference("workflow-adt", "workflow-1", []byte(ignoredMLLPWorkflow))
	if err != nil {
		t.Fatalf("NewWorkflowRevisionReference: %v", err)
	}
	deployment := integration.IntegrationDeploymentPolicy{
		ConnectionValidation: integration.ConnectionValidationPolicy{TimeoutSeconds: 5, MaxAgeSeconds: 300},
		Schedule:             integration.SchedulePolicy{Mode: integration.ScheduleModeContinuous},
		Health:               integration.HealthPolicy{StartupGraceSeconds: 5, CheckIntervalSeconds: 10, TimeoutSeconds: 2, FailureThreshold: 3},
		Capacity:             integration.CapacityPolicy{MaxInFlight: 2, MaxQueued: 4, MaxMessagesPerSecond: 100},
	}
	revision, err := integration.NewIntegrationDefinitionRevision(integration.IntegrationDefinitionRevisionInput{
		DefinitionID: "integration-mllp", RevisionID: "definition-v1", TenantID: "tenant-a",
		Source: integration.SourceRevisionRef{ArtifactRevisionRef: source.Reference(), SourceID: source.SourceID},
		Format: events.FormatHL7v2, Profile: profileRef, Workflow: workflowRef,
		Destinations: []integration.DestinationRevisionRef{{
			ArtifactRevisionRef: integration.ArtifactRevisionRef{ArtifactID: "fhir-primary", RevisionID: "destination-v1", Digest: "sha256:" + strings.Repeat("d", 64)},
			Class:               integration.DestinationClassProduction,
		}},
		Policy:     integration.IntegrationPolicy{Classification: integration.DataClassificationPHI, RawRetention: integration.RawRetentionPolicy{Mode: integration.RawRetentionModeEphemeral}},
		Deployment: &deployment,
		Created: integration.AuditEnvelope{
			TenantID: "tenant-a", Principal: integration.Principal{ID: "engineer", Kind: integration.PrincipalKindHuman, AuthMethod: "oidc", Roles: []string{"integration:engineer"}},
			Reason: "ignored-segment MLLP proof", OccurredAt: time.Now().UTC(),
		},
	})
	if err != nil {
		t.Fatalf("NewIntegrationDefinitionRevision: %v", err)
	}
	definitionJSON, err := json.Marshal(revision)
	if err != nil {
		t.Fatalf("marshal revision: %v", err)
	}
	definitions, err := processor.NewDefinitionRevisionResolver("tenant-a", ignoredMLLPDefinitionLoader(definitionJSON))
	if err != nil {
		t.Fatalf("NewDefinitionRevisionResolver: %v", err)
	}
	artifacts, err := processor.NewRevisionResolver("tenant-a", ignoredMLLPArtifactLoader{profile: []byte(profileJSON), workflow: []byte(ignoredMLLPWorkflow)})
	if err != nil {
		t.Fatalf("NewRevisionResolver: %v", err)
	}
	store, err := processor.NewPostgresSubmissionStore(db, processor.PostgresSubmissionConfig{
		Authorize: func(context.Context, *sql.Tx, integration.ProcessRequest, integration.IntegrationDefinitionRevision) error {
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewPostgresSubmissionStore: %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	durable, err := processor.NewDurableMessageProcessor(definitions, artifacts, store)
	if err != nil {
		t.Fatalf("NewDurableMessageProcessor: %v", err)
	}
	binding := lifecycle.RunnableBinding{
		ReleaseID: "release-1", SnapshotVersion: 1, Health: integration.DeploymentHealthHealthy,
		IntegrationRevision: revision.Reference(), SourceRevision: source.Reference(), SourceID: source.SourceID,
		Format: events.FormatHL7v2, Classification: integration.DataClassificationPHI, Deployment: deployment,
	}
	server, err := mllp.NewServer(mllp.ServerConfig{Service: mllp.ServiceConfig{
		TenantID: "tenant-a", DefinitionID: revision.DefinitionID, PrincipalID: "mllp-listener",
		Source: source, Resolver: ignoredMLLPResolver(binding), Processor: durable,
	}})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	serveCtx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Serve(serveCtx, listener) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("serve: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("MLLP server did not stop")
		}
	})
	return ignoredMLLPHarness{address: listener.Addr().String(), source: source}
}

// roundTrip frames one payload, reads one acknowledgement, and returns
// MSA-1 and ERR-3.1.
func (h ignoredMLLPHarness) roundTrip(t *testing.T, payload []byte) (string, string) {
	t.Helper()
	connection, err := net.DialTimeout("tcp", h.address, 3*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer connection.Close()
	framed := append([]byte{mllp.StandardStartByte}, payload...)
	framed = append(framed, mllp.StandardEndByte, mllp.StandardTrailerByte)
	if _, err := connection.Write(framed); err != nil {
		t.Fatalf("write frame: %v", err)
	}
	_ = connection.SetReadDeadline(time.Now().Add(15 * time.Second))
	reader := bufio.NewReader(connection)
	if _, err := reader.ReadBytes(mllp.StandardStartByte); err != nil {
		t.Fatalf("read acknowledgement start: %v", err)
	}
	framedBody, err := reader.ReadBytes(mllp.StandardEndByte)
	if err != nil {
		t.Fatalf("read acknowledgement: %v", err)
	}
	body := string(bytes.TrimSuffix(framedBody, []byte{mllp.StandardEndByte}))
	assertNoIgnoredMLLPSentinel(t, "the acknowledgement", body)
	code, errorCode := "", ""
	for _, segment := range strings.Split(body, "\r") {
		fields := strings.Split(segment, "|")
		switch {
		case fields[0] == "MSA" && len(fields) > 1:
			code = fields[1]
		case fields[0] == "ERR" && len(fields) > 3:
			errorCode, _, _ = strings.Cut(fields[3], "^")
		}
	}
	if code == "" {
		t.Fatalf("acknowledgement has no MSA-1: %q", body)
	}
	return code, errorCode
}

type ignoredMLLPDefinitionLoader []byte

func (l ignoredMLLPDefinitionLoader) LoadDefinitionRevision(context.Context, string, string, string) ([]byte, error) {
	return append([]byte(nil), l...), nil
}

type ignoredMLLPArtifactLoader struct {
	profile  []byte
	workflow []byte
}

func (l ignoredMLLPArtifactLoader) LoadProfileRevision(context.Context, string, string) ([]byte, error) {
	return append([]byte(nil), l.profile...), nil
}

func (l ignoredMLLPArtifactLoader) LoadWorkflowRevision(context.Context, string, string) ([]byte, error) {
	return append([]byte(nil), l.workflow...), nil
}

type ignoredMLLPResolver lifecycle.RunnableBinding

func (r ignoredMLLPResolver) ResolveRunnable(context.Context, string, string) (lifecycle.RunnableBinding, error) {
	return lifecycle.RunnableBinding(r), nil
}

func ignoredMLLPDatabase(t *testing.T, dsn, schema string) *sql.DB {
	t.Helper()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := admin.Exec(`CREATE SCHEMA ` + pq.QuoteIdentifier(schema)); err != nil {
		_ = admin.Close()
		t.Fatalf("create schema: %v", err)
	}
	_ = admin.Close()
	t.Cleanup(func() {
		cleanup, err := sql.Open("postgres", dsn)
		if err == nil {
			defer cleanup.Close()
			_, _ = cleanup.Exec(`DROP SCHEMA ` + pq.QuoteIdentifier(schema) + ` CASCADE`)
		}
	})
	connection := dsn
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		parsed, err := pq.ParseURL(dsn)
		if err != nil {
			t.Fatalf("parse DSN: %v", err)
		}
		connection = parsed
	}
	db, err := sql.Open("postgres", connection+" search_path="+schema)
	if err != nil {
		t.Fatalf("open schema: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.PingContext(t.Context()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	return db
}

func ignoredMLLPRows(t *testing.T, db *sql.DB, query string) []string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	var values []string
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			t.Fatalf("scan: %v", err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return values
}

func assertNoIgnoredMLLPSentinel(t *testing.T, where, text string) {
	t.Helper()
	for _, sentinel := range ignoredMLLPSentinels {
		if strings.Contains(text, sentinel) {
			t.Fatalf("ignored segment content %q reached %s: %s", sentinel, where, text)
		}
	}
}
