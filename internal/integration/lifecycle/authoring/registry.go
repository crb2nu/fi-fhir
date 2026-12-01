package authoring

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/processor"
	"gitlab.flexinfer.ai/libs/fi-fhir/internal/integration/registry"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/events"
	"gitlab.flexinfer.ai/libs/fi-fhir/pkg/integration"
)

// ErrRegistryUnavailable means no static integration registry is loaded, so
// no profile or workflow ref can be proven.
var ErrRegistryUnavailable = errors.New("static integration registry unavailable")

// ErrUnknownIntegration means the registry has no entry with that ID.
var ErrUnknownIntegration = errors.New("integration is not in the integration registry")

// OmissionReason is the bounded code that says why a registry entry is not
// offered. It is chosen by error identity, never from error text, because
// resolver errors can carry file paths and must not leave the server.
type OmissionReason string

// The closed set of omission reasons.
const (
	// OmissionEntryUnknown: the registry lists the entry but cannot look it up.
	OmissionEntryUnknown OmissionReason = "ENTRY_UNKNOWN"
	// OmissionEntryInvalid: the entry's definition does not load or decode.
	OmissionEntryInvalid OmissionReason = "ENTRY_INVALID"
	// OmissionFormatUnsupported: the entry is not HL7v2, which every durable
	// adapter requires.
	OmissionFormatUnsupported OmissionReason = "FORMAT_UNSUPPORTED"
	// OmissionDigestMismatch: a profile or workflow does not match its digest.
	OmissionDigestMismatch OmissionReason = "DIGEST_MISMATCH"
	// OmissionPairUnresolved: the profile/workflow pair does not resolve as
	// the runtime resolves it.
	OmissionPairUnresolved OmissionReason = "PAIR_UNRESOLVED"
	// OmissionUnknown: any failure the codes above do not name.
	OmissionUnknown OmissionReason = "UNKNOWN"
)

// OmissionReasons lists the closed set, for callers and tests that check it.
var OmissionReasons = []OmissionReason{
	OmissionEntryUnknown, OmissionEntryInvalid, OmissionFormatUnsupported,
	OmissionDigestMismatch, OmissionPairUnresolved, OmissionUnknown,
}

// RegistryOmission is one registry entry Artifacts does not offer, and why.
type RegistryOmission struct {
	IntegrationID string
	Reason        OmissionReason
}

// unresolvedError carries an Artifact failure's reason code alongside the
// detailed error, which stays server-side.
type unresolvedError struct {
	reason OmissionReason
	err    error
}

func (e *unresolvedError) Error() string { return e.err.Error() }
func (e *unresolvedError) Unwrap() error { return e.err }

func unresolved(reason OmissionReason, format string, args ...any) error {
	return &unresolvedError{reason: reason, err: fmt.Errorf(format, args...)}
}

func omissionReasonOf(err error) OmissionReason {
	var typed *unresolvedError
	if errors.As(err, &typed) {
		return typed.reason
	}
	return OmissionUnknown
}

// RegistryArtifact is one static-registry integration's profile and workflow
// refs, proven with the runtime's own resolver. It is the honest source of
// refs a definition may bind until resolution moves onto the catalog
// (.loom/39, .loom/41).
type RegistryArtifact struct {
	IntegrationID string
	Profile       integration.ArtifactRevisionRef
	Workflow      integration.ArtifactRevisionRef
	SourceID      string
	Format        events.SourceFormat
	// WorkflowYAML is the exact resolved workflow, for the planner rule. It
	// never leaves the server.
	WorkflowYAML []byte
}

// Registry proves profile and workflow refs against one static registry with
// the processor.RevisionResolver `serve` and the batch runner use.
type Registry struct {
	tenantID string
	static   *registry.StaticRegistry
	resolver *processor.RevisionResolver
}

// NewRegistry binds a static registry to the deployment tenant.
func NewRegistry(tenantID string, static *registry.StaticRegistry) (*Registry, error) {
	if static == nil {
		return nil, ErrRegistryUnavailable
	}
	if static.DeploymentTenantID() != tenantID {
		return nil, fmt.Errorf("integration registry tenant does not match deployment tenant %q", tenantID)
	}
	resolver, err := processor.NewRevisionResolver(tenantID, static)
	if err != nil {
		return nil, fmt.Errorf("configure artifact resolver: %w", err)
	}
	return &Registry{tenantID: tenantID, static: static, resolver: resolver}, nil
}

// Artifact returns one registry entry's refs after resolving them exactly as
// the runtime does. Only HL7v2 entries are offered: every durable adapter
// admits only HL7v2.
func (r *Registry) Artifact(ctx context.Context, integrationID string) (RegistryArtifact, error) {
	if r == nil || r.static == nil {
		return RegistryArtifact{}, ErrRegistryUnavailable
	}
	binding, err := r.static.LookupPreviewBinding(ctx, r.tenantID, integrationID)
	if err != nil {
		return RegistryArtifact{}, unresolved(OmissionEntryUnknown, "%w: %q", ErrUnknownIntegration, integrationID)
	}
	raw, err := r.static.LoadDefinitionRevision(
		ctx, r.tenantID, binding.IntegrationRevision.ArtifactID, binding.IntegrationRevision.RevisionID,
	)
	if err != nil {
		return RegistryArtifact{}, unresolved(OmissionEntryInvalid, "load registry definition for %q: %w", integrationID, err)
	}
	entry, err := integration.DecodeIntegrationDefinitionRevision(bytes.NewReader(raw))
	if err != nil {
		return RegistryArtifact{}, unresolved(OmissionEntryInvalid, "decode registry definition for %q: %w", integrationID, err)
	}
	if entry.Format != events.FormatHL7v2 {
		return RegistryArtifact{}, unresolved(OmissionFormatUnsupported, "integration %q is format %q; the durable adapters admit only %q", integrationID, entry.Format, events.FormatHL7v2)
	}
	resolved, err := r.resolver.Resolve(ctx, r.tenantID, entry.Profile, entry.Workflow)
	if err != nil {
		reason := OmissionPairUnresolved
		if errors.Is(err, processor.ErrArtifactDigestMismatch) {
			reason = OmissionDigestMismatch
		}
		return RegistryArtifact{}, unresolved(reason, "registry artifacts for %q do not resolve as the runtime resolves them: %w", integrationID, err)
	}
	return RegistryArtifact{
		IntegrationID: integrationID,
		Profile:       resolved.ProfileReference(),
		Workflow:      resolved.WorkflowReference(),
		SourceID:      entry.Source.SourceID,
		Format:        entry.Format,
		WorkflowYAML:  resolved.WorkflowYAML(),
	}, nil
}

// Artifacts lists every registry entry that resolves, in integration-ID
// order. An entry that does not resolve is omitted, because a definition
// could never bind it; Omissions reports those entries.
func (r *Registry) Artifacts(ctx context.Context) ([]RegistryArtifact, error) {
	artifacts, _, err := r.walk(ctx)
	return artifacts, err
}

// Omissions lists every registry entry Artifacts omits, in integration-ID
// order, each with a reason from the closed OmissionReasons set.
func (r *Registry) Omissions(ctx context.Context) ([]RegistryOmission, error) {
	_, omissions, err := r.walk(ctx)
	return omissions, err
}

// walk resolves every registry entry once, splitting them into the entries
// a definition may bind and the ones it never could.
func (r *Registry) walk(ctx context.Context) ([]RegistryArtifact, []RegistryOmission, error) {
	if r == nil || r.static == nil {
		return nil, nil, ErrRegistryUnavailable
	}
	artifacts := make([]RegistryArtifact, 0)
	omissions := make([]RegistryOmission, 0)
	for _, summary := range r.static.Integrations() {
		artifact, err := r.Artifact(ctx, summary.IntegrationID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			omissions = append(omissions, RegistryOmission{
				IntegrationID: summary.IntegrationID, Reason: omissionReasonOf(err),
			})
			continue
		}
		artifacts = append(artifacts, artifact)
	}
	return artifacts, omissions, nil
}

// ErrMixedPair means the profile and workflow refs do not come from one
// registry entry, as the seed always takes them.
var ErrMixedPair = errors.New("profile and workflow refs are not one registry entry's pair")

// Resolve proves one profile/workflow pair — both refs from the same registry
// entry, resolved as the runtime resolves them — and returns the workflow bytes.
func (r *Registry) Resolve(
	ctx context.Context,
	profile, workflowRef integration.ArtifactRevisionRef,
) ([]byte, error) {
	if r == nil || r.resolver == nil {
		return nil, ErrRegistryUnavailable
	}
	for _, summary := range r.static.Integrations() {
		artifact, err := r.Artifact(ctx, summary.IntegrationID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		if artifact.Profile == profile && artifact.Workflow == workflowRef {
			return artifact.WorkflowYAML, nil
		}
	}
	return nil, ErrMixedPair
}
