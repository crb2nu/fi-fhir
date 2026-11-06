package observability

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Outcome is a bounded metric label value.
//
// Every counter in this package is labelled by an Outcome drawn from the
// constants below and nothing else. That is the cardinality contract: a new
// outcome is a code change and a review, not a runtime surprise, and no
// message-derived string can ever reach a label.
type Outcome string

const (
	// OutcomeAccepted is a message the engine durably admitted.
	OutcomeAccepted Outcome = "accepted"
	// OutcomeRejected is a message the engine refused on policy or validation.
	OutcomeRejected Outcome = "rejected"
	// OutcomeError is an infrastructure failure, not a caller error.
	OutcomeError Outcome = "error"
	// OutcomeDelivered is a successful outbound delivery or notification.
	OutcomeDelivered Outcome = "delivered"
	// OutcomeRetried is an attempt scheduled for another try.
	OutcomeRetried Outcome = "retried"
	// OutcomeFailed is a terminal failure of one unit of work.
	OutcomeFailed Outcome = "failed"
	// OutcomeIdle is a poll that found no work.
	OutcomeIdle Outcome = "idle"
	// OutcomeProcessed is a unit of work completed.
	OutcomeProcessed Outcome = "processed"
	// OutcomePublished is a stream event written to the durable log.
	OutcomePublished Outcome = "published"
	// OutcomeDropped is work discarded by a bounded buffer.
	OutcomeDropped Outcome = "dropped"
	// OutcomeReplayed is a stream event delivered from the durable log.
	OutcomeReplayed Outcome = "replayed"
	// OutcomeQueued is a notification accepted onto the dispatch queue.
	OutcomeQueued Outcome = "queued"
	// OutcomeSkipped is work another replica had already claimed.
	OutcomeSkipped Outcome = "skipped"
	// OutcomePurged is a retained record removed or tombstoned by retention policy.
	OutcomePurged Outcome = "purged"
	// OutcomeDegraded is a component still serving, but on a documented
	// fallback rather than its authoritative state. Slice 4.4e's MLLP rate
	// quota is the first: a replica that cannot renew its share admits at a
	// conservative fraction of the declared rate rather than stopping or
	// admitting at the full rate. None of the other outcomes names that — the
	// work neither failed nor completed normally, and an operator needs to
	// alert on it.
	OutcomeDegraded Outcome = "degraded"
)

// allOutcomes is the complete label allowlist. The PHI-label test asserts that
// every observed label value is a member, so an accidental
// `WithLabelValues(correlationID)` fails the build rather than shipping.
var allOutcomes = map[string]struct{}{
	string(OutcomeAccepted): {}, string(OutcomeRejected): {}, string(OutcomeError): {},
	string(OutcomeDelivered): {}, string(OutcomeRetried): {}, string(OutcomeFailed): {},
	string(OutcomeIdle): {}, string(OutcomeProcessed): {}, string(OutcomePublished): {},
	string(OutcomeDropped): {}, string(OutcomeReplayed): {}, string(OutcomeQueued): {},
	string(OutcomeSkipped): {}, string(OutcomePurged): {}, string(OutcomeDegraded): {},
}

// KnownOutcome reports whether a label value is in the allowlist.
func KnownOutcome(value string) bool {
	_, ok := allOutcomes[value]
	return ok
}

// deliveryOutcomes is the closed set a delivery dispatch cycle is recorded
// with: cmd/fi-fhir's deliveryObservationOutcome maps every dispatcher result
// onto one of these six, and a test there pins that it never maps outside them.
var deliveryOutcomes = []Outcome{
	OutcomeDelivered, OutcomeRetried, OutcomeFailed, OutcomeRejected, OutcomeError, OutcomeIdle,
}

// DeliveryOutcomes returns the outcomes fi_fhir_delivery_attempts_total is
// published with, in a fresh slice the caller may keep.
func DeliveryOutcomes() []Outcome {
	return append([]Outcome(nil), deliveryOutcomes...)
}

// Component names. These are the only values that appear in a `component`
// label and are the same names runServe's background component table uses.
const (
	ComponentGraphQL          = "graphql"
	ComponentMetrics          = "metrics"
	ComponentMLLP             = "mllp"
	ComponentDelivery         = "delivery"
	ComponentBatch            = "batch"
	ComponentAutorouteSweep   = "autoroute_sweep"
	ComponentAutorouteNotify  = "autoroute_notify"
	ComponentSessionStream    = "session_stream"
	ComponentSubmissionDB     = "submission_db"
	ComponentTerminologyDB    = "terminology_db"
	ComponentSessionStore     = "session_store"
	ComponentProfileStore     = "profile_store"
	ComponentWorkflowStore    = "workflow_lifecycle_store"
	ComponentEventStore       = "event_store"
	ComponentMappingStore     = "mapping_store"
	ComponentProcessLiveness  = "process"
	ComponentLifecycleCatalog = "lifecycle_catalog"
	ComponentRetentionPurge   = "retention_purge"
	ComponentMLLPRateQuota    = "mllp_rate_quota"
)

// Schema ledger names. These are the only values that appear in a `ledger`
// label, and they are the seven forward-only migration ledgers that together
// define this repository's compatibility boundary (slice 4.4a, task 1; the
// connection catalog's ledger is the seventh, .loom/38 C-0).
const (
	SchemaLedgerSubmission  = "submission"
	SchemaLedgerSession     = "session"
	SchemaLedgerLifecycle   = "lifecycle"
	SchemaLedgerBatch       = "batch"
	SchemaLedgerDestination = "destination"
	SchemaLedgerTerminology = "terminology"
	SchemaLedgerConnection  = "connection"
)

// allSchemaLedgers bounds the `ledger` label the same way allOutcomes bounds
// `outcome`: a name outside this set is a programming error, not a runtime
// surprise, and must never reach an exposition.
var allSchemaLedgers = map[string]struct{}{
	SchemaLedgerSubmission: {}, SchemaLedgerSession: {}, SchemaLedgerLifecycle: {},
	SchemaLedgerBatch: {}, SchemaLedgerDestination: {}, SchemaLedgerTerminology: {},
	SchemaLedgerConnection: {},
}

// KnownSchemaLedger reports whether a ledger label value is in the allowlist.
func KnownSchemaLedger(value string) bool {
	_, ok := allSchemaLedgers[value]
	return ok
}

// Retention record classes. These are the only values that appear in a
// `record_class` label, and they are the same four names the durable purge
// audit writes into integration_retention_purge_audit.record_class
// (internal/integration/processor/migrations/0005_retention_expiry.sql).
const (
	RetentionClassCanonicalEvent = "canonical_event"
	RetentionClassSessionSample  = "session_sample"
	RetentionClassSessionExport  = "session_export"
	RetentionClassStreamEvent    = "stream_event"
)

// allRetentionClasses bounds the `record_class` label the same way allOutcomes
// bounds `outcome`. The set is closed by construction: a fifth retained class
// is a migration and a review, never a runtime string.
var allRetentionClasses = map[string]struct{}{
	RetentionClassCanonicalEvent: {}, RetentionClassSessionSample: {},
	RetentionClassSessionExport: {}, RetentionClassStreamEvent: {},
}

// KnownRetentionClass reports whether a record-class label value is in the
// allowlist.
func KnownRetentionClass(value string) bool {
	_, ok := allRetentionClasses[value]
	return ok
}

// Connection sample intake (.loom/38 C-2). CaptureMode* are the only values of
// the `mode` label and CaptureTapError* the only values of the `reason` label;
// they mirror internal/integration/connection's CaptureMode and TapFailure,
// which cmd/ pins equal, because this package imports no integration package.
const (
	CaptureModePeek   = "peek"
	CaptureModeStream = "stream"

	CaptureTapErrorLedger       = "ledger"
	CaptureTapErrorSessionStore = "session_store"
	CaptureTapErrorRefresh      = "refresh"
	CaptureTapErrorPanic        = "panic"
)

var allCaptureModes = map[string]struct{}{CaptureModePeek: {}, CaptureModeStream: {}}

var allCaptureTapErrors = map[string]struct{}{
	CaptureTapErrorLedger: {}, CaptureTapErrorSessionStore: {}, CaptureTapErrorRefresh: {}, CaptureTapErrorPanic: {},
}

// KnownCaptureMode reports whether a `mode` label value is in the allowlist.
func KnownCaptureMode(value string) bool {
	_, ok := allCaptureModes[value]
	return ok
}

// KnownCaptureTapError reports whether a `reason` label value is in the
// allowlist.
func KnownCaptureTapError(value string) bool {
	_, ok := allCaptureTapErrors[value]
	return ok
}

// Metrics owns the one Prometheus registry the serve process exposes.
//
// It deliberately does not reuse internal/workflow's Prometheus adapter: that
// adapter's metric names are `workflow_*` and its interface is shaped for the
// legacy engine the durable integration path never executes. Emitting
// `workflow_*` names from integration-engine code would be a naming lie of the
// same class this slice exists to remove. See `.loom/40-decisions.md`
// (2026-08-08), rejected option C.
type Metrics struct {
	registry *prometheus.Registry

	buildInfo     *prometheus.GaugeVec
	schemaLedgers *prometheus.GaugeVec
	componentUp   *prometheus.GaugeVec
	readinessUp   *prometheus.GaugeVec

	ingressSubmissions     *prometheus.CounterVec
	mllpMessages           *prometheus.CounterVec
	mllpRateClaims         *prometheus.CounterVec
	deliveryAttempts       *prometheus.CounterVec
	batchObjects           *prometheus.CounterVec
	sessionStreamEvents    *prometheus.CounterVec
	autorouteSweeps        *prometheus.CounterVec
	autorouteExpired       prometheus.Counter
	autorouteNotifications *prometheus.CounterVec
	retentionPurges        *prometheus.CounterVec
	retentionRecordsPurged *prometheus.CounterVec
	retentionBacklog       *prometheus.GaugeVec
	captureMessages        *prometheus.CounterVec
	captureTapErrors       *prometheus.CounterVec
	workflowDebugActive    prometheus.Gauge
	workflowDebugSessions  *prometheus.CounterVec

	mu sync.Mutex
}

// NewMetrics builds the registry with the process collectors plus this
// program's own metrics. Go and process collectors are included because a
// replica's goroutine count and RSS are the first two questions asked during a
// multi-replica incident.
func NewMetrics(version string) *Metrics {
	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	m := &Metrics{
		registry: registry,
		buildInfo: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fi_fhir_build_info",
			Help: "Build information for the running fi-fhir process; always 1.",
		}, []string{"version"}),
		schemaLedgers: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fi_fhir_schema_ledger_version",
			Help: "Migration ledger version this process expects, per forward-only ledger. Two replicas mid-rolling-upgrade differ here.",
		}, []string{"ledger"}),
		componentUp: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fi_fhir_component_up",
			Help: "1 when a background component is running, 0 when configured but stopped. Absent when not configured.",
		}, []string{"component"}),
		readinessUp: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fi_fhir_readiness_up",
			Help: "1 when a readiness component reported healthy or not configured, 0 when it reported unhealthy.",
		}, []string{"component"}),
		ingressSubmissions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_http_ingress_submissions_total",
			Help: "Authenticated HL7v2 HTTP ingress submissions by outcome.",
		}, []string{"outcome"}),
		mllpMessages: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_mllp_messages_total",
			Help: "MLLP frames handled by the listener, by outcome.",
		}, []string{"outcome"}),
		mllpRateClaims: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_mllp_rate_claims_total",
			Help: "Deployment-wide MLLP rate-share claim attempts by outcome. " +
				"Never incremented on the admission path: one per claim interval per replica.",
		}, []string{"outcome"}),
		deliveryAttempts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_delivery_attempts_total",
			Help: "Durable delivery dispatch cycles by outcome.",
		}, []string{"outcome"}),
		batchObjects: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_batch_objects_total",
			Help: "Batch ingestion object cycles by outcome.",
		}, []string{"outcome"}),
		sessionStreamEvents: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_session_stream_events_total",
			Help: "Integration Session stream events by outcome.",
		}, []string{"outcome"}),
		autorouteSweeps: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_autoroute_sweeps_total",
			Help: "Pending autoroute expiry sweeps by outcome.",
		}, []string{"outcome"}),
		autorouteExpired: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "fi_fhir_autoroute_expired_total",
			Help: "Pending autoroute rows transitioned to expired by the sweeper.",
		}),
		autorouteNotifications: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_autoroute_notifications_total",
			Help: "Pending autoroute review notifications by outcome.",
		}, []string{"outcome"}),
		retentionPurges: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_retention_purges_total",
			Help: "Retention purge passes by outcome.",
		}, []string{"outcome"}),
		retentionRecordsPurged: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_retention_records_purged_total",
			Help: "Records tombstoned, deleted, or pruned by the retention purge, by outcome.",
		}, []string{"outcome"}),
		retentionBacklog: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "fi_fhir_retention_backlog_records",
			Help: "Records past their retention deadline and not yet purged, by record class.",
		}, []string{"record_class"}),
		captureMessages: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_connection_capture_messages_total",
			Help: "Messages a batch peek or a stream capture added to an Integration Session, by mode.",
		}, []string{"mode"}),
		captureTapErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_connection_capture_tap_errors_total",
			Help: "Failures the capture tap and its armed-capture cache swallowed, by reason. " +
				"None of them changed an admission result, an ACK, or a receipt.",
		}, []string{"reason"}),
		workflowDebugActive: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "fi_fhir_workflow_debug_sessions",
			Help: "Interactive workflow debugger sessions this process holds (bounded by FI_FHIR_WORKFLOW_DEBUG_MAX_SESSIONS).",
		}),
		workflowDebugSessions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "fi_fhir_workflow_debug_sessions_total",
			Help: "Workflow debugger session transitions by outcome: accepted (started), rejected (at capacity), " +
				"processed (ended by the caller), dropped (expired by FI_FHIR_WORKFLOW_DEBUG_SESSION_TTL).",
		}, []string{"outcome"}),
	}

	registry.MustRegister(
		m.buildInfo, m.schemaLedgers, m.componentUp, m.readinessUp,
		m.ingressSubmissions, m.mllpMessages, m.deliveryAttempts, m.batchObjects,
		m.mllpRateClaims,
		m.sessionStreamEvents, m.autorouteSweeps, m.autorouteExpired, m.autorouteNotifications,
		m.retentionPurges, m.retentionRecordsPurged, m.retentionBacklog,
		m.captureMessages, m.captureTapErrors,
		m.workflowDebugActive, m.workflowDebugSessions,
	)
	m.buildInfo.WithLabelValues(version).Set(1)
	// Publish every delivery outcome at zero from the first scrape. A counter
	// series that first appears already at 1 hands increase() no earlier sample
	// to diff against, so that first delivery after each restart would vanish
	// from the 7-day success ratio the fi-fhir climb reads (.loom/climb.yaml,
	// summit `delivery`). On a deployment that delivers a handful of messages
	// between image bumps, that is most of them. It also makes the family exist
	// before any traffic, so "no deliveries" and "not scraped" stay distinct.
	for _, outcome := range deliveryOutcomes {
		m.deliveryAttempts.WithLabelValues(string(outcome))
	}
	return m
}

// Registry exposes the registry for tests and for a caller that needs to
// gather without an HTTP round trip.
func (m *Metrics) Registry() *prometheus.Registry {
	if m == nil {
		return nil
	}
	return m.registry
}

// Handler serves the Prometheus exposition.
func (m *Metrics) Handler() http.Handler {
	if m == nil {
		return http.NotFoundHandler()
	}
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{
		// Scrape errors belong in the scrape result, not in the process log.
		ErrorHandling: promhttp.ContinueOnError,
	})
}

// SetComponentState publishes a background component's lifecycle state.
// A component that is not configured is omitted entirely rather than reported
// as 0, so "absent" and "broken" are distinguishable in a query.
func (m *Metrics) SetComponentState(component string, state ComponentState) {
	if m == nil {
		return
	}
	switch state {
	case ComponentRunning:
		m.componentUp.WithLabelValues(component).Set(1)
	case ComponentStopped:
		m.componentUp.WithLabelValues(component).Set(0)
	default:
		m.componentUp.DeleteLabelValues(component)
	}
}

// SetSchemaLedgerVersion publishes the migration ledger version this binary
// expects for one ledger.
//
// The build stamp on fi_fhir_build_info cannot answer "can these two replicas
// share a database" — there are no git tags and the stamp is a commit SHA. The
// ledger versions can, and they move independently, which is why this is its
// own gauge rather than six more labels on an info metric.
//
// An unknown ledger name is dropped rather than emitted: the `ledger` label is
// bounded by allSchemaLedgers for the same reason `outcome` is bounded by
// allOutcomes.
func (m *Metrics) SetSchemaLedgerVersion(ledger string, version int) {
	if m == nil || !KnownSchemaLedger(ledger) {
		return
	}
	m.schemaLedgers.WithLabelValues(ledger).Set(float64(version))
}

// ObserveReadiness publishes the latest readiness report.
func (m *Metrics) ObserveReadiness(report Report) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, component := range report.Components {
		value := 1.0
		if component.Status == StatusUnhealthy {
			value = 0
		}
		m.readinessUp.WithLabelValues(component.Name).Set(value)
	}
}

// RecordIngressSubmission counts one authenticated HTTP ingress submission.
func (m *Metrics) RecordIngressSubmission(outcome Outcome) { inc(m, m.ingressSubmissions, outcome) }

// RecordMLLPMessage counts one MLLP frame.
func (m *Metrics) RecordMLLPMessage(outcome Outcome) { inc(m, m.mllpMessages, outcome) }

// RecordMLLPRateClaim reports one deployment-wide rate-share claim attempt.
//
// Claim-interval cardinality, not frame cardinality: this counter rising in
// step with fi_fhir_mllp_messages_total would mean admission had started taking
// a database round trip, which is the design slice 4.4e rejected.
func (m *Metrics) RecordMLLPRateClaim(outcome Outcome) { inc(m, m.mllpRateClaims, outcome) }

// RecordDeliveryAttempt counts one delivery dispatch cycle.
func (m *Metrics) RecordDeliveryAttempt(outcome Outcome) { inc(m, m.deliveryAttempts, outcome) }

// RecordBatchObject counts one batch object cycle.
func (m *Metrics) RecordBatchObject(outcome Outcome) { inc(m, m.batchObjects, outcome) }

// RecordSessionStreamEvent counts one Integration Session stream event.
func (m *Metrics) RecordSessionStreamEvent(outcome Outcome) { inc(m, m.sessionStreamEvents, outcome) }

// RecordAutorouteSweep counts one expiry sweep and the rows it expired.
func (m *Metrics) RecordAutorouteSweep(outcome Outcome, expired int) {
	inc(m, m.autorouteSweeps, outcome)
	if m != nil && expired > 0 {
		m.autorouteExpired.Add(float64(expired))
	}
}

// RecordAutorouteNotification counts one review notification transition.
func (m *Metrics) RecordAutorouteNotification(outcome Outcome) {
	inc(m, m.autorouteNotifications, outcome)
}

// RecordRetentionPurge counts one retention purge pass and the records it
// removed.
//
// Only the pass outcome and the record total are published. The record
// identifiers the purge acts on are durable identifiers, not clinical content,
// but they are unbounded, so they stay in the durable audit row and out of every
// metric label.
func (m *Metrics) RecordRetentionPurge(outcome Outcome, purged int64) {
	inc(m, m.retentionPurges, outcome)
	if m == nil || purged <= 0 {
		return
	}
	if !KnownOutcome(string(OutcomePurged)) {
		return
	}
	m.retentionRecordsPurged.WithLabelValues(string(OutcomePurged)).Add(float64(purged))
}

// SetRetentionBacklog publishes how many records of one class are past their
// retention deadline and not yet purged.
//
// This is a GAUGE and it is the metric that would have made D1 visible. Until
// Sprint 5 retention published counters only — passes and records purged — so a
// purge removing 200 records an hour against a tenant producing 2,000 looked
// identical to one that was keeping up: both counters climb. A backlog that
// only ever grows is the difference, and only a gauge can show it.
//
// An unknown class is dropped rather than emitted, for the same reason an
// unknown `outcome` is: the label set is closed by construction.
func (m *Metrics) SetRetentionBacklog(recordClass string, records int64) {
	if m == nil || m.retentionBacklog == nil || !KnownRetentionClass(recordClass) {
		return
	}
	m.retentionBacklog.WithLabelValues(recordClass).Set(float64(records))
}

// RecordConnectionCaptureMessages counts messages a peek or a capture added to
// a session. An unknown mode is dropped rather than emitted.
func (m *Metrics) RecordConnectionCaptureMessages(mode string, messages int) {
	if m == nil || m.captureMessages == nil || messages <= 0 || !KnownCaptureMode(mode) {
		return
	}
	m.captureMessages.WithLabelValues(mode).Add(float64(messages))
}

// RecordConnectionCaptureTapError counts one failure the capture tap or its
// cache swallowed. An unknown reason is dropped rather than emitted.
func (m *Metrics) RecordConnectionCaptureTapError(reason string) {
	if m == nil || m.captureTapErrors == nil || !KnownCaptureTapError(reason) {
		return
	}
	m.captureTapErrors.WithLabelValues(reason).Inc()
}

// SetWorkflowDebugSessions publishes how many workflow debugger sessions the
// process holds.
func (m *Metrics) SetWorkflowDebugSessions(active int) {
	if m == nil || m.workflowDebugActive == nil {
		return
	}
	m.workflowDebugActive.Set(float64(active))
}

// RecordWorkflowDebugSession counts one debugger session transition.
func (m *Metrics) RecordWorkflowDebugSession(outcome Outcome) {
	if m == nil {
		return
	}
	inc(m, m.workflowDebugSessions, outcome)
}

func inc(m *Metrics, vec *prometheus.CounterVec, outcome Outcome) {
	if m == nil || vec == nil {
		return
	}
	if !KnownOutcome(string(outcome)) {
		// Refuse an unbounded label rather than emitting it. An unknown outcome
		// is a programming error; charging it to "error" keeps cardinality
		// bounded and still shows up in a dashboard.
		outcome = OutcomeError
	}
	vec.WithLabelValues(string(outcome)).Inc()
}

// IngressMiddleware counts authenticated HL7v2 HTTP ingress submissions by
// response class.
//
// It wraps the handler in runServe rather than reaching into
// internal/integration/ingress, so the ingress package keeps no metrics
// dependency and this lane touches no file another lane owns.
func (m *Metrics) IngressMiddleware(next http.Handler) http.Handler {
	if m == nil || next == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		m.RecordIngressSubmission(outcomeForStatus(recorder.status))
	})
}

func outcomeForStatus(status int) Outcome {
	switch {
	case status >= 500:
		return OutcomeError
	case status >= 400:
		return OutcomeRejected
	default:
		return OutcomeAccepted
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status  int
	written bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if !r.written {
		r.status = status
		r.written = true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	r.written = true
	return r.ResponseWriter.Write(b)
}

// MetricPrefix namespaces every metric this program authors.
const MetricPrefix = "fi_fhir_"

// GatheredLabelValues returns every label value this program authors.
//
// The PHI-label proof uses it to assert that nothing outside the declared
// allowlists ever reaches an exposition. Families outside MetricPrefix — the Go
// and process collectors — are excluded because this program does not choose
// their labels; `go_info{version="go1.26.5"}` is not a cardinality decision
// anyone here made.
func GatheredLabelValues(registry *prometheus.Registry) ([]string, error) {
	if registry == nil {
		return nil, fmt.Errorf("registry is required")
	}
	families, err := registry.Gather()
	if err != nil {
		return nil, fmt.Errorf("gather metrics: %w", err)
	}
	values := make([]string, 0, len(families))
	for _, family := range families {
		if !strings.HasPrefix(family.GetName(), MetricPrefix) {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				values = append(values, label.GetValue())
			}
		}
	}
	return values, nil
}

// StartReadinessRefresh keeps fi_fhir_readiness_up current without waiting for
// a probe, so a scrape of a replica nothing is probing still tells the truth.
//
// The underlying readiness result is cached for one second by the health
// service, so a short interval here costs a map copy rather than a dependency
// round trip.
func StartReadinessRefresh(ctx context.Context, reporter Reporter, metrics *Metrics, interval time.Duration) {
	if ctx == nil || reporter == nil || metrics == nil {
		return
	}
	if interval <= 0 {
		interval = 15 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		metrics.ObserveReadiness(reporter.Ready(ctx))
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				metrics.ObserveReadiness(reporter.Ready(ctx))
			}
		}
	}()
}
