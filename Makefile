.PHONY: build test clean run lint lint-fix test-e2e test-integration fmt setup-hooks dev-setup check-deps docs-mermaid \
	vet lint-gqlgen lint-ui test-ui test-race \
	security-vulncheck security-gosec security-npm-audit \
	build-release docker-build-ui \
	ci-lint ci-test ci-security ci-build ci-full ci-quick \
	docker-push docker-push-ui docker-push-all \
	deploy deploy-ui deploy-all deploy-status deploy-logs deploy-delete deploy-forward \
	docs-status docs-status-quick docs-validate docs-all \
	worklog worklog-new worklog-recent \
	contract-check contract-check-strict contract-matrix \
	smoke-test smoke-test-local check-runtime-config \
	dev dev-down dev-ui dev-ui-down

# Proof targets: ONE LINE PER LANE, appended at the end, never extending
# another lane's line. Four of Sprint 4's five lanes appended to a shared line
# and every one of them conflicted with a sibling. Same fix as .loom/worklog/
# and as ci/: give each author their own line to touch.
#
# Format: `.PHONY: <targets>   # <slice> — <lane>`
.PHONY: golden-path-001 mllp-runtime delivery-reliability batch-ingestion integration-session
.PHONY: operator-control-plane delivery-identity                       # 4.1a/4.1c-a
.PHONY: phi-audit                                                      # 4.1d C1 — S4-D
.PHONY: observability-replicas                                         # 4.3    — S3-A
.PHONY: migration-compatibility                                        # 4.4a   — S4-C
.PHONY: phi-retention-purge                                            # 4.1e   — S4-B
.PHONY: transport-gate transport-gate-negative-control                 # 4.2    — S4-E
.PHONY: destination-transport                                          # 4.1c-b — S4-A
.PHONY: fhir-conformance fhir-conformance-negative-control             # 5.1a   — S5-E
.PHONY: lint-edi lint-edi-fixtures                                     # edilint dogfood
.PHONY: mllp-rate-quota                                                # 4.4e   — S5-D
.PHONY: phi-retention-throughput phi-retention-throughput-negative-control # D1 — S5-F
.PHONY: structured-logging structured-logging-negative-control          # 4.4d   — S5-C
.PHONY: validate-k8s-schema chaos-recovery e2e-live                   # 4.4c   — S5-B
.PHONY: bench-durable bench-durable-calibrate                          # 4.4b   — S5-A
.PHONY: fhir-destination fhir-destination-negative-control             # 4.1c-c — S6-A
.PHONY: fhir-structural fhir-structural-negative-control               # 5.1b   — S6-D
.PHONY: event-backends
.PHONY: fhir-official fhir-official-negative-control              # 5.1c   — S7-B
.PHONY: ui-e2e                                                         # IDE repair — R-D
.PHONY: connection-catalog                                             # .loom/38 — C-0
.PHONY: connection-capture                                             # .loom/38 — C-2
.PHONY: wasm wasm-deps-check wasm-size-check wasm-smoke                # .loom/40 — D-0
.PHONY: lifecycle-seed                                                 # lifecycle seed CLI
.PHONY: verification-reads                                             # .loom/42 — E-2
.PHONY: definition-authoring                                           # .loom/42 — E-1
.PHONY: docs-diagrams                                                  # README diagram refresh
.PHONY: capture-redactor capture-redactor-negative-control             # capture redactor default deny — L13

# Tool versions (update these when upgrading)
GOLANGCI_LINT_VERSION := v2.12.2
GOVULNCHECK_VERSION := v1.6.0
GOSEC_VERSION := v2.27.1
GO_MIN_VERSION := 1.26.9
NPM_VERSION := 10.9.3

# Build the CLI
build:
	go build -o bin/fi-fhir ./cmd/fi-fhir

# Run all tests
test:
	go test ./...

# Run tests with verbose output
test-v:
	go test -v ./...

# Run tests with coverage
test-cover:
	go test -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html

# Coverage with GOCOVERDIR (Go 1.20+) — avoids lib/pq goroutine leak issue
test-cover-unit:
	@rm -rf coverage/unit && mkdir -p coverage/unit
	go test ./... -cover -args -test.gocoverdir=$(CURDIR)/coverage/unit
	@go tool covdata percent -i=coverage/unit

test-cover-integration:
	@rm -rf coverage/integration && mkdir -p coverage/integration
	go test -tags=integration ./cmd/fi-fhir/... ./pkg/terminology/db/... ./pkg/eventsourcing/... -cover -timeout=300s \
		-args -test.gocoverdir=$(CURDIR)/coverage/integration
	@go tool covdata percent -i=coverage/integration

test-cover-all: test-cover-unit test-cover-integration
	@mkdir -p coverage/merged
	go tool covdata merge -i=coverage/unit,coverage/integration -o=coverage/merged
	go tool covdata percent -i=coverage/merged
	go tool covdata textfmt -i=coverage/merged -o=coverage.out
	@echo "Coverage report: coverage.out"

test-cover-html: test-cover-all
	go tool cover -html=coverage.out -o coverage.html
	@echo "HTML report: coverage.html"

# Run E2E tests (no external deps required). CI job test:e2e-legacy runs this.
test-e2e: build
	go test -tags=e2e -v ./test/e2e/...

# Run integration tests. Needs PostgreSQL, an HTTP echo destination, HAPI FHIR
# and a running `fi-fhir serve`; see test/e2e/README.md for setup, and set FI_FHIR_E2E_REQUIRED_SERVICES so a missing one fails rather
# than skips.
test-integration: build
	go test -tags=e2e,integration -v ./test/e2e/...

# e2e-up / e2e-down / test-e2e-full and test/e2e/docker-compose.yaml were
# retired by slice S6-C. The Compose file stood up PostgreSQL, HAPI FHIR,
# Kafka, Redis and an echo server and NO fi-fhir, which is why
# TestObservabilityEndpoints skipped even with the whole stack running
# (ci/s5b-chaos-dr.yml:128-130); the CI runner has no Docker socket, so no job
# could have used it either. test-golden went with the golden-file machinery:
# test/e2e/golden/ never existed and `parse` stamps a fresh UUID and timestamps
# into every event, so the comparison could not have passed if it had.

# Golden Path 001: authenticated HL7v2 -> durable PostgreSQL admission -> IDE parity.
# Uses self-owned Compose locally and POSTGRES_TEST_URL in CI.
golden-path-001:
	bash scripts/golden-path-001.sh

# Slice 2.2/4.1b2: real TCP MLLP -> verified certificate identity ->
# lifecycle-gated durable PostgreSQL admission.
# Requires POSTGRES_TEST_URL and fails rather than skipping in CI.
mllp-runtime:
	go test -tags=integration -race -count=1 -timeout=240s \
		-run '^TestPostgresMLLPRuntime_(DurableACKPauseRestart|CertificateIdentityAuthorization)$$' \
		./internal/integration/mllp
	$(MAKE) adt-ignored-segments
	$(MAKE) adt-ignored-segments-negative-control

# ADT admission widening (L14): a source profile's
# hl7v2.tolerance.ignored_segments names segments the strict A01 kernel admits,
# records as IGNORED_SEGMENT diagnostics and drops before mapping. The proof
# covers compile-time validation, the unchanged default refusal, the named
# list at the parser and processor, the pre-change profile digests, and one
# real MLLP listener over PostgreSQL in both acknowledgment modes
# (AR/CR refused, AA/CA admitted). test:mllp-runtime runs it through
# `make mllp-runtime`. The arity guard is here because a renamed test would
# make `-run` match fewer names and this target greener, not redder.
ADT_IGNORED_SEGMENT_PACKAGES := ./internal/parser/hl7v2 ./internal/integration/processor
ADT_IGNORED_SEGMENT_TESTS := ^(TestStrictValidationRefusesNK1AndIN1WithoutAnIgnoredList|TestStrictValidationIgnoresOnlyNamedSegments|TestStrictValidationIgnoredSegmentsLeaveTheEventUnchanged|TestNonStrictParsingIgnoresTheIgnoredSegmentList|TestStrictValidationNeverDropsKernelSegments|TestMessageProcessorRefusesNK1AndIN1UnderTheDefaultProfile|TestMessageProcessorAdmitsOnlyNamedIgnoredSegments|TestMessageProcessorIgnoredSegmentsNeverReachEventOrDelivery|TestCompileSourceProfileValidatesIgnoredSegments|TestStoredProfilesWithoutIgnoredSegmentsKeepDigestAndCompilation|TestIgnoredSegmentsMLLPAdmission)$$
# The assertions the leak twin must turn red: each plants synthetic values in
# the ignored segments and scans the parse result, the process result or the
# FHIR Bundle for them.
ADT_IGNORED_SEGMENT_CONTENT_TESTS := ^(TestStrictValidationIgnoresOnlyNamedSegments|TestStrictValidationIgnoredSegmentsLeaveTheEventUnchanged|TestMessageProcessorAdmitsOnlyNamedIgnoredSegments|TestMessageProcessorIgnoredSegmentsNeverReachEventOrDelivery)$$
ADT_IGNORED_SEGMENT_CONTENT_WANT := TestMessageProcessorAdmitsOnlyNamedIgnoredSegments TestMessageProcessorIgnoredSegmentsNeverReachEventOrDelivery TestStrictValidationIgnoredSegmentsLeaveTheEventUnchanged TestStrictValidationIgnoresOnlyNamedSegments

.PHONY: adt-ignored-segments adt-ignored-segments-negative-control
adt-ignored-segments:
	@test -n "$$POSTGRES_TEST_URL" || { echo "adt-ignored-segments requires POSTGRES_TEST_URL"; exit 1; }
	@count=$$(go test -tags=integration -list '$(ADT_IGNORED_SEGMENT_TESTS)' $(ADT_IGNORED_SEGMENT_PACKAGES) | grep -c '^Test'); \
	if [ "$$count" != "11" ]; then \
		echo "expected 11 ignored-segment proof tests, found $$count"; \
		go test -tags=integration -list '$(ADT_IGNORED_SEGMENT_TESTS)' $(ADT_IGNORED_SEGMENT_PACKAGES); \
		exit 1; \
	fi
	go test -tags=integration -race -count=1 -timeout=240s \
		-run '$(ADT_IGNORED_SEGMENT_TESTS)' $(ADT_IGNORED_SEGMENT_PACKAGES)

# Negative control for the above. The ignoredsegmentleak tag swaps in
# internal/parser/hl7v2/ignored_segments_leak.go, which keeps ignored segments
# in the message the mappers read and writes their fields into the
# IGNORED_SEGMENT warning. Every content assertion must then fail, and fail on
# the planted content: a control that passes means the scans stopped
# measuring anything, and one that fails for another reason (a compile error,
# a renamed test) is not evidence. The -list guard comes first because an
# inverted target would read a tagged build that does not compile as success.
adt-ignored-segments-negative-control:
	@count=$$(go test -tags=ignoredsegmentleak -list '$(ADT_IGNORED_SEGMENT_CONTENT_TESTS)' $(ADT_IGNORED_SEGMENT_PACKAGES) | grep -c '^Test'); \
	if [ "$$count" != "4" ]; then \
		echo "expected 4 ignored-segment content assertions under ignoredsegmentleak, found $$count"; \
		exit 1; \
	fi
	@output=$$(go test -tags=ignoredsegmentleak -count=1 -timeout=180s -v \
		-run '$(ADT_IGNORED_SEGMENT_CONTENT_TESTS)' $(ADT_IGNORED_SEGMENT_PACKAGES) 2>&1); \
	if [ $$? -eq 0 ]; then \
		echo "negative control FAILED: the content assertions still pass with the leak twin"; \
		exit 1; \
	fi; \
	failed=$$(printf '%s\n' "$$output" | sed -n 's/^--- FAIL: \(Test[A-Za-z0-9_]*\).*/\1/p' | sort -u | tr '\n' ' ' | sed 's/ $$//'); \
	if [ "$$failed" != "$(ADT_IGNORED_SEGMENT_CONTENT_WANT)" ]; then \
		echo "negative control failed on the WRONG tests: [$$failed], want [$(ADT_IGNORED_SEGMENT_CONTENT_WANT)]"; \
		printf '%s\n' "$$output" | tail -40; \
		exit 1; \
	fi; \
	assertions=$$(printf '%s\n' "$$output" | grep -cE '^ +[a-z_]+_test\.go:[0-9]+:'); \
	leaks=$$(printf '%s\n' "$$output" | grep -cE '^ +[a-z_]+_test\.go:[0-9]+: ignored segment content "[A-Za-z0-9]+" reached '); \
	if [ "$$assertions" = "0" ] || [ "$$assertions" != "$$leaks" ]; then \
		echo "negative control: $$leaks of $$assertions failures name planted content; every failure under the tag must be the leak"; \
		printf '%s\n' "$$output" | grep -E '_test\.go:[0-9]+:' | cut -c1-200; \
		exit 1; \
	fi; \
	echo "negative control OK: the 4 content assertions fail on planted content under ignoredsegmentleak ($$leaks failures)"

# Slice 2.3: PostgreSQL leases/retry/DLQ/recovery -> acknowledged Kafka records.
# Requires POSTGRES_TEST_URL and KAFKA_TEST_BROKERS in CI; uses containers locally.
delivery-reliability:
	go test -tags=integration -race -count=1 -timeout=240s \
		-run '^TestDeliveryReliability_PostgresKafkaFailureReplay$$' \
		./internal/integration/delivery

# Slice 2.4/4.1b3: lifecycle-gated S3/SFTP -> checkpoint/resume -> verified
# archive, plus bound workload identity and trusted receipt provenance.
# Requires PostgreSQL and MinIO settings in CI; SFTP is a real in-process SSH server.
batch-ingestion:
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^TestBatchIngestion_PostgresS3SFTP(KillResumeArchive|WorkloadIdentityProvenance)$$' \
		./internal/integration/batch

# Slices 3.1 and 3.3: restart-safe PostgreSQL Integration Session workspace and
# exact-revision workflow simulation over durable run events.
# Uses testcontainers locally and POSTGRES_TEST_URL in CI.
integration-session:
	go test -tags=integration -race -count=1 -timeout=180s \
		-run '^TestPostgresSession(Workspace_RestartExactProfilesAndRawPolicy|Summaries)$$' \
		./internal/integration/session

# Slice 4.1c-a: destination-scoped delivery identity. Proves the durable path
# contacts no destination, and that the integration.deliver decision runs on that
# path with real durable consequences: per-destination identity provenance, a
# dead-lettered crossed digest, a DELIVERY_FORBIDDEN orphan, and no secret leak.
# Requires POSTGRES_TEST_URL and KAFKA_TEST_BROKERS in CI; uses containers locally.
delivery-identity:
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^(TestDeliveryIdentity_PostgresKafkaScopedDispatch|TestDeliveryDispatch_ContactsNoDestination)$$' \
		./internal/integration/delivery

# Slice 4.2a operator control-plane kill-test (PostgreSQL 16 required), and the
# Slice 4.2c proof that the trace shows the FHIR delivery from the destination
# provenance ledger. The arity guard is here rather than only in CI because a
# renamed 4.2c test would make `-run` match only the 4.2a one and this target
# greener rather than redder.
operator-control-plane:
	@count=$$(go test -tags=integration -list '^TestOperatorControlPlane_' ./internal/api/graphql \
		| grep -cx 'TestOperatorControlPlane_FailureReplayAndAuditGoldenJourneys\|TestOperatorControlPlane_TraceShowsTheFHIRDelivery'); \
	if [ "$$count" != "2" ]; then \
		echo "expected 2 TestOperatorControlPlane proofs, found $$count"; \
		exit 1; \
	fi
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^TestOperatorControlPlane_(FailureReplayAndAuditGoldenJourneys|TraceShowsTheFHIRDelivery)$$' \
		./internal/api/graphql

# .loom/42 E-2: the Verification reads (ci/test-verification-reads.yml). Over
# the real submission schema, operatorCanonicalEvents filters, pages and joins
# canonical events to their receipts and lineage, hides tombstoned rows unless
# asked, and never returns a payload value or another tenant's row; and
# operatorAdmissionStatistics counts the same rows over a half-open UTC window
# from one snapshot, with totals equal to the sum of the series. Requires
# POSTGRES_TEST_URL; the proof skips without it outside CI, which is why the CI
# job asserts the name exists first.
verification-reads:
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^TestVerificationReads_BrowseAndStatisticsOverDurableAdmissions$$' \
		./internal/integration/operator

# Slice 4.1d C1 PHI audit immutability and export attribution kill-test
# (PostgreSQL 16 required). Also runs the retention-posture gate that keeps
# docs/operations/PHI-RETENTION.md honest.
phi-audit:
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^TestPhiAudit_PostgresImmutableRecordsAndAttributedExport$$' \
		./internal/integration/session
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^TestPhiRetentionPosture_ProductionRejectsRetainedRawAndCanonicalEventsCarryNoPolicy$$' \
		./internal/integration/processor

# Slice 4.1e retention purge kill-tests (PostgreSQL 16 required).
#
# The structural gate proves a purge can be neither a DELETE nor a free
# redaction UPDATE; the purge proof runs two purge components concurrently and
# asserts one tombstone and one audit row per record, the delivery interlock, and
# that every other mutation still raises. Both carry their own negative controls.
# See docs/operations/PHI-RETENTION.md and .loom/40-decisions.md.
phi-retention-purge:
	go test -tags=integration -race -count=1 -timeout=600s \
		-run '^(TestPhiRetention_PurgeIsStructurallyBlockedToday|TestPhiRetention_PostgresExpiryPurgeAndAuditedTombstone)$$' \
		./internal/integration/retention

# Lane S5-F retention throughput and role-posture proofs (PostgreSQL 16 required).
#
# Found defect D1: before Sprint 5 the purge removed one batch per class per
# tick — 200 records/class/hour at the shipped defaults — with no catch-up and
# no gauge, on the table internal/integration/retention/store.go:31-33 calls
# "the busiest table in the system". These are the proofs of the repair:
#
#   * TenThousandRecordBacklogDrainsWithinTheDocumentedTickBound — the
#     acceptance criterion, asserted rather than reasoned about, including that
#     the backlog gauge tracks the drain to zero and that the 4.1e exemption is
#     still exactly as narrow afterwards.
#   * OnePoisonedClassDoesNotStopTheOthers — the S3 repair. One class failing no
#     longer skips every remaining class for the pass.
#   * BacklogExceedsOneBatchPerTick — the day-1 gate, landed red and promoted.
#   * ApplicationRoleCanDropItsOwnGuardToday — the characterization test for the
#     deferred role-separation slice. It documents what an ordinary application
#     role can do to its own immutability guards TODAY, and every assertion in
#     it inverts when that slice lands.
#
# See docs/operations/PHI-RETENTION.md and .loom/40-decisions.md.
phi-retention-throughput:
	go test -tags=integration -race -count=1 -timeout=900s \
		-run '^(TestPurgeThroughput_TenThousandRecordBacklogDrainsWithinTheDocumentedTickBound|TestPurgeThroughput_OnePoisonedClassDoesNotStopTheOthers|TestPurgeThroughput_BacklogExceedsOneBatchPerTick|TestPurgeRoleSeparation_ApplicationRoleCanDropItsOwnGuardToday)$$' \
		./internal/integration/retention

# Negative control for the above. The retentionnodrain tag restores the
# pre-Sprint-5 single-pass-per-tick loop, so every drain assertion must FAIL at
# the batch boundary. This target therefore inverts: a zero exit status means
# the kill-test is not measuring the drain and D1 has no proof behind it.
phi-retention-throughput-negative-control:
	@if go test -tags 'integration retentionnodrain' -count=1 -timeout=900s \
		-run '^TestPurgeThroughput_(TenThousandRecordBacklogDrainsWithinTheDocumentedTickBound|BacklogExceedsOneBatchPerTick)$$' \
		./internal/integration/retention >/dev/null 2>&1; then \
		echo "negative control FAILED: the drain kill-test still passes with the single-pass loop restored"; \
		exit 1; \
	else \
		echo "negative control OK: the drain kill-test fails at one batch per tick with the single-pass loop restored"; \
	fi

# Slice 4.3 observability kill-test: two `fi-fhir serve` replicas against one
# PostgreSQL, started from the documented environment block, plus the legacy
# negative control that must fail assertions 1-4.
# Requires POSTGRES_TEST_URL and fails rather than skipping in CI.
observability-replicas:
	go test -tags=integration -race -count=1 -timeout=600s \
		-run '^TestServeObservability_TwoReplicasUnderDocumentedConfiguration$$' \
		./internal/observability

# Slice 4.4e kill-test: the deployment-wide MLLP rate quota. Two replicas of one
# deployment declaring 100 msg/s must admit at most 100 in aggregate, where
# before this slice they admitted 200.
#
# Proof and negative control run in one invocation, and the control is a
# configuration rather than a build tag: TwoReplicasAdmitTwiceTheDeclaredRateToday
# drives the identical shape with no quota bound and asserts ~200. A change that
# quietly stopped consulting the quota turns the proof red and leaves the control
# green. DurableRateStateLivesInExactlyOneLedger is the tripwire against a second
# rate table or a per-frame counter appearing beside the lease.
#
# Requires POSTGRES_TEST_URL. The store proofs are the parts that need it; the
# two in-memory tests run either way.
mllp-rate-quota:
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^(TestMLLPCapacity_(DeploymentWideRateIsBoundedAcrossReplicas|TwoReplicasAdmitTwiceTheDeclaredRateToday|DurableRateStateLivesInExactlyOneLedger)|TestMLLPQuotaStore_(ConcurrentClaimsCannotOverGrant|RejectsAnOverGrant)|TestQuotaBoundsTheDeploymentRateAcrossTwoReplicas)$$' \
		./internal/integration/mllp

# Slice 4.4a migration compatibility kill-test: concurrent replica startup
# across all seven forward-only ledgers, one-version rollback safety, and a
# pg_dump/restore round-trip that must preserve every durable row, every audit
# immutability trigger, the NOT VALID provenance CHECK, and resumable delivery
# work. Runs the two proofs AND their negative controls in one invocation: a
# control that passes means the proof stopped exercising its mechanism.
#
# Slice 4.4c adds TestChaosRecovery_RestoreProofAssertionsAreTriggerAttributed,
# the round-trip's fourth member and its attribution control. It drops every
# non-internal trigger on the restored copy and requires every guarded mutation
# to then succeed. Three of them did not, which is why it exists: a mutation a
# foreign key refuses anyway keeps its assertion green with the guard gone.
# Set FI_FHIR_RECOVERY_REPORT to a path to archive the measured RTO as JSON.
#
# The round-trip shells out to scripts/pgdump-roundtrip.sh, which needs client
# tools whose MAJOR version matches the server. pg_dump 17+ writes
# `SET transaction_timeout = 0` and PostgreSQL 16 rejects it, so a newer client
# silently produces an unrestorable dump. Set FI_FHIR_PG_BIN_DIR when the
# default PATH has the wrong major (macOS: brew install postgresql@16).
#
# Requires POSTGRES_TEST_URL and fails rather than skipping in CI.
# Four proofs include multiple full dump/restore passes. CI job 263481 reached
# the final attribution control after eight minutes and hit the aggregate ten-
# minute cap; allow the suite to finish without changing its recovery measures.
migration-compatibility:
	go test -tags=integration -race -count=1 -timeout=1200s -v \
		-run '^(TestMigrationCompatibility_(ConcurrentReplicaMigrationRollbackAndRestore|ExportInsertShapeSurvivesOneVersionRollback|NegativeControls)|TestChaosRecovery_RestoreProofAssertionsAreTriggerAttributed)$$' \
		./internal/integration/migrationcompat

# Slice 4.4d structured-logging kill-test (Lane S5-C). Two halves in one
# invocation: a real `fi-fhir serve` against PostgreSQL emits only JSON lines,
# every one tenant-stamped, PHI-sentinel-free, and drawn from the bounded field
# allowlist; and the shipped `fi-fhir workflow run` surface with the `log` queue
# driver records sizes rather than the payload.
#
# This is the day-1 gate inverted. The gate
# (TestStructuredLogging_ServeEmitsNoStructuredLogAndTheQueueDriverPrintsPayloads)
# PASSED on pre-slice main asserting the opposite of both halves; the two cannot
# both pass. Requires POSTGRES_TEST_URL for the serve half; the queue half needs
# no database.
structured-logging:
	go test -tags=integration -race -count=1 -timeout=600s \
		-run '^TestStructuredLogging_CorrelatedAndPHIFree$$' \
		./internal/observability

# Negative control for the above. The structuredloggingleak tag restores the
# pre-slice payload print in the `log` queue driver (queue_publish_leak.go), so
# the PHI assertion must FAIL. Require its sentinel failure text as well as a
# non-zero exit, so build, infrastructure, or anti-vacuity failures cannot pass
# the control. A zero exit means the sentinel scan stopped detecting the leak.
#
# The other control runs inside the proof itself
# (negative_control_allowlist_scanner_detects_an_unlisted_key), because a field
# the handler drops never reaches the stream and so cannot be planted from
# outside.
structured-logging-negative-control:
	@out=$$(mktemp) || exit 1; trap 'rm -f "$$out"' EXIT; \
	if go test -v -tags "integration structuredloggingleak" -count=1 -timeout=600s \
		-run '^TestStructuredLogging_CorrelatedAndPHIFree$$' ./internal/observability >"$$out" 2>&1; then \
		echo "negative control FAILED: kill-test still passes with the payload print restored"; \
		tail -n 40 "$$out"; \
		exit 1; \
	elif grep -Fq "the log queue driver still prints" "$$out"; then \
		echo "negative control OK: kill-test fails with the payload print restored"; \
	else \
		echo "negative control FAILED: tagged run failed for the wrong reason"; \
		tail -n 40 "$$out"; \
		exit 1; \
	fi

# Collector-side negative control for the serve half. The tracingleak tag
# restores the raw caller X-Correlation-ID on the serve span
# (cmd/fi-fhir/serve_tracing_correlation_leak.go); the proof submits its message
# under a sentinel header, so the span PHI assertion must FAIL. Only the serve
# subtest runs. Require the span sentinel failure text as well as a non-zero
# exit, so missing spans, failed joins, or infrastructure failures cannot pass
# the control. A zero exit means the scan stopped detecting the leak. Requires
# POSTGRES_TEST_URL — without it the subtest skips, passes, and would read as a
# failed control, so the target refuses to run.
tracing-negative-control:
	@test -n "$$POSTGRES_TEST_URL" || { echo "tracing-negative-control requires POSTGRES_TEST_URL"; exit 1; }
	@out=$$(mktemp) || exit 1; trap 'rm -f "$$out"' EXIT; \
	if go test -v -tags "integration tracingleak" -count=1 -timeout=600s \
		-run '^TestStructuredLogging_CorrelatedAndPHIFree$$/^serve_emits_structured_phi_free_lines$$' \
		./internal/observability >"$$out" 2>&1; then \
		echo "negative control FAILED: the span PHI scan still passes with the raw correlation header restored"; \
		tail -n 40 "$$out"; \
		exit 1; \
	elif grep -Fq "the raw caller correlation header reached exported span" "$$out"; then \
		echo "negative control OK: the span PHI scan fails with the raw correlation header restored"; \
	else \
		echo "negative control FAILED: tagged run failed for the wrong reason"; \
		tail -n 40 "$$out"; \
		exit 1; \
	fi

# Lane S4-E transport-gate kill-test: the real GraphQL handler with real 4.1a
# OIDC tokens, one case per role combination, plus exhaustiveness of the
# per-root-field role map against the schema the server executes. No database:
# the gate refuses or admits before any resolver touches storage.
# Slice 4.4c: the live-server end-to-end assertion. Builds nothing itself —
# point TEST_FIFHIR_URL and TEST_FIFHIR_METRICS_URL at a running fi-fhir and it
# asserts /health, /ready component aggregation, and the metrics exposition.
# FI_FHIR_E2E_REQUIRED_SERVICES turns a declared-but-unreachable dependency into
# a failure instead of a skip; CI job test:e2e sets it.
#
# The rest of ./test/e2e/... is run by test:e2e-legacy (ci/test-e2e-legacy.yml),
# blocking, since slice S6-C repaired it. `make test-e2e` and `make
# test-integration` are the whole tree; this target stays the narrow
# live-server assertion slice 4.4c made blocking.
e2e-live:
	FI_FHIR_E2E_REQUIRED_SERVICES=fi-fhir,fi-fhir-metrics \
	go test -tags=e2e,integration -count=1 -timeout=300s -v \
		-run '^TestObservabilityEndpoints$$' \
		./test/e2e/...

# Slice 4.4c budget 4: destination recovery under an injected fault. An in-test
# TCP proxy severs the connection to a live TLS destination, the per-destination
# circuit opens, and every queued attempt then resumes exactly once on repair
# with no operator intervention. No broker: every destination is https-class, so
# the dispatcher never reaches the publisher.
#
# Requires POSTGRES_TEST_URL and fails rather than skipping in CI.
chaos-recovery:
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^TestChaosRecovery_DestinationOutageOpensTheCircuitAndResumesOnRepair$$' \
		./internal/integration/delivery

# Slice 4.4c deployment-artifact gate: render the Helm chart (default values and
# the reference profile), the Kustomize base, and the production overlay, then
# validate every rendered resource against the pinned Kubernetes minor
# (docs/operations/SUPPORTED-1.0.md:24). Carries its own negative control.
# Skips locally without kubeconform; fails in CI. Runs in lint:helm.
validate-k8s-schema:
	bash scripts/validate-k8s-schema.sh

transport-gate:
	go test -race -count=1 -timeout=120s \
		-run '^TestTransportGate' \
		./internal/api/graphql

# Negative control for the above. The transportgateblanket tag restores the
# pre-Sprint-4 blanket allow, so every least-privilege refusal must FAIL OPEN.
# This target therefore inverts: a zero exit status means the kill-test is not
# measuring the narrowing and the gate has no proof behind it.
transport-gate-negative-control:
	@if go test -tags transportgateblanket -count=1 -timeout=120s \
		-run '^TestTransportGate' ./internal/api/graphql >/dev/null 2>&1; then \
		echo "negative control FAILED: kill-test still passes with the blanket allow restored"; \
		exit 1; \
	else \
		echo "negative control OK: kill-test fails open with the blanket allow restored"; \
	fi

# Lane S5-E Slice 5.1a: the FHIR conformance proof.
#
# Two assertions, both of which must now PASS. The first was a day-1 gate that
# FAILED on unmodified `main` behind the `fhirday1gate` tag (MR !168); the
# reconciliation in this slice flips it, the tag is gone, and it is an ordinary
# test again under its original name.
#
#  1. TestFHIRDestination_DurableEngineDeliversFHIRResource — Slice 4.1c-c's
#     deliberate inversion of the 5.1a gate
#     (TestFHIRConformance_DurableEngineProducesNoFHIRResource, which PASSED on
#     main from 2026-08-09 to 2026-09-08 asserting the opposite): the durable
#     engine delivers a conditional transaction Bundle of a US Core Patient and
#     Encounter at application/fhir+json, the transport vocabulary is
#     {fhir, https, kafka}, and internal/integration/fhirout is the only
#     non-test importer of pkg/fhir under internal/integration. Every resource
#     in the delivered bundle validates at us-core --strict with zero issues.
#
#  2. TestFHIRConformance_* in pkg/fhir — every one of the 26 Map* entry points
#     is driven with a representative event and every resource it produces is
#     marshalled and fed back through ValidateJSON at --mode us-core --strict
#     with zero issues. The mapper's own output validates under the mapper's own
#     checker. Plus the closed mode set, the profile-version policy, the Patient
#     MRN backfill, and the lab-code dedupe.
#
# Both are ordinary tests and also run in `go test ./...`; this target exists so
# the proof is addressable by name and pairs with its negative control.
fhir-conformance:
	go test -race -count=1 -timeout=120s \
		-run '^TestFHIRDestination_DurableEngineDeliversFHIRResource$$' \
		./internal/integration/delivery
	go test -race -count=1 -timeout=120s \
		-run '^TestFHIRConformance' ./pkg/fhir

# Negative control for the above. The fhirdrnoteonly tag restores the pre-5.1a
# DiagnosticReport accepted set (`-note` only) and changes nothing else, so the
# conformance table must fail on EXACTLY the MapLabResult row. This target
# therefore inverts, and additionally requires that the set of failing rows is
# exactly {MapLabResult}: a control that passes, or that fails everywhere, means
# the table is not round-tripping the mapper's own bytes and the proof above it
# is vacuous.
fhir-conformance-negative-control:
	@output=$$(go test -tags fhirdrnoteonly -count=1 -timeout=120s \
		-run '^TestFHIRConformance_MapperOutputValidatesUnderItsOwnChecker$$' \
		-v ./pkg/fhir 2>&1); \
	if [ $$? -eq 0 ]; then \
		echo "negative control FAILED: the conformance table still passes with the"; \
		echo "pre-5.1a DiagnosticReport accepted set restored"; \
		exit 1; \
	fi; \
	rows=$$(printf '%s\n' "$$output" \
		| sed -n 's|^ *--- FAIL: TestFHIRConformance_MapperOutputValidatesUnderItsOwnChecker/\([A-Za-z]*\).*|\1|p' \
		| sort -u | tr '\n' ' ' | sed 's/ $$//'); \
	if [ "$$rows" != "MapLabResult" ]; then \
		echo "negative control failed on the WRONG rows: [$$rows], want [MapLabResult]"; \
		printf '%s\n' "$$output" | grep -- '--- FAIL' || true; \
		exit 1; \
	fi; \
	echo "negative control OK: restoring the -note-only set fails exactly the MapLabResult row"

# Lane S6-A Slice 4.1c-c: the FHIR destination class proofs.
#
#  1. TestFHIRDestination_DurableEngineDeliversFHIRResource — the inverted 5.1a
#     gate (see fhir-conformance above).
#  2. TestFHIRDestination_RedeliveryIsIdempotent — the sprint's riskiest
#     assumption, second half: the stored payload delivered twice under one
#     attempt id through the real fhir transport leaves ONE Patient and ONE
#     Encounter in an identifier-keyed FHIR server. The day-1 form of this
#     test recorded 2 and 2 on main.
#  3. TestFHIRDestination_DurablePayloadRoundTripsToMapperInput — the first
#     half: the outbox payload decodes into the exact mapper input.
#  4. TestRevisionDigest_DeployedTransportsArePinned — the fhir policy moved no
#     deployed kafka or https digest.
#  5. internal/integration/fhirout's own proofs, and the PostgreSQL 16 ledger
#     proof for destination migration 0003 (requires POSTGRES_TEST_URL; the
#     ledger proof skips without it and CI's existence guard is what keeps that
#     honest).
fhir-destination:
	go test -race -count=1 -timeout=300s \
		-run '^(TestFHIRDestination_DurableEngineDeliversFHIRResource|TestFHIRDestination_RedeliveryIsIdempotent)$$' \
		./internal/integration/delivery
	go test -race -count=1 -timeout=300s \
		-run '^TestFHIRDestination_DurablePayloadRoundTripsToMapperInput$$' \
		./pkg/integration
	go test -race -count=1 -timeout=120s \
		-run '^TestRevisionDigest_DeployedTransportsArePinned$$' \
		./internal/integration/destination
	go test -race -count=1 -timeout=120s ./internal/integration/fhirout
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^TestFHIRDestination_ProvenanceLedgerRecordsFHIRDeliveries$$' \
		./internal/integration/destination

# Negative control for the above. The fhirpostbundle tag restores the
# pre-4.1c-c `POST <Type>` entry builder in internal/integration/fhirout and
# changes nothing else, so the idempotency proof must FAIL on exactly
# `want 1 Patient, got 2`. This target therefore inverts, and additionally
# requires that sentence: a control that passes means the in-test server is not
# keyed on identifier and the count proves nothing; a control that fails for
# another reason means the proof stopped measuring the request method.
fhir-destination-negative-control:
	@output=$$(go test -tags fhirpostbundle -count=1 -timeout=120s \
		-run '^TestFHIRDestination_RedeliveryIsIdempotent$$' \
		./internal/integration/delivery 2>&1); \
	if [ $$? -eq 0 ]; then \
		echo "negative control FAILED: the idempotency proof still passes with the"; \
		echo "pre-4.1c-c POST entry builder restored"; \
		exit 1; \
	fi; \
	if ! printf '%s\n' "$$output" | grep -q 'want 1 Patient, got 2'; then \
		echo "negative control failed for the WRONG reason (want 'want 1 Patient, got 2'):"; \
		printf '%s\n' "$$output" | tail -20; \
		exit 1; \
	fi; \
	echo "negative control OK: the POST builder duplicates the Patient on redelivery (want 1, got 2)"

# Clean build artifacts
clean:
	rm -rf bin/ coverage.out coverage.html

# Run the CLI (example)
run:
	./bin/fi-fhir parse --pretty testdata/adt_a01_sample.hl7

# Tidy dependencies
tidy:
	go mod tidy

# Run linter using 'go run' for reliability (no PATH issues)
lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run ./cmd/... ./internal/... ./pkg/... ./scripts/... ./sdk/...

# Run linter with auto-fix
lint-fix:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run --fix ./cmd/... ./internal/... ./pkg/... ./scripts/... ./sdk/...

# Lint the X12 fixtures with edilint, as CI does (lint:edi)
EDILINT_VERSION ?= v0.5.0
lint-edi:
	go run github.com/crb2nu/edilint/cmd/edilint@$(EDILINT_VERSION) -v testdata/edi/*.edi

# Lint the X12 fixtures against the committed config, as CI does
# (lint:edi-fixtures). Separate from lint-edi on purpose: that target runs
# edilint's stock rules, this one runs the rule set the repo declares in
# testdata/edi/.edilint.yml. --config is passed explicitly because edilint
# discovers a config only in the working directory, so a run from the repo
# root would otherwise never find it.
EDILINT_FIXTURES_VERSION ?= v0.5.0
lint-edi-fixtures:
	go run github.com/crb2nu/edilint/cmd/edilint@$(EDILINT_FIXTURES_VERSION) -v --config testdata/edi/.edilint.yml testdata/edi/*.edi

# Install linter to $GOPATH/bin (for IDE integration)
install-lint:
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	@echo "Installed golangci-lint $(GOLANGCI_LINT_VERSION) to $$(go env GOPATH)/bin"
	@echo "Make sure $$(go env GOPATH)/bin is in your PATH for IDE integration"

# Build Docker image
docker-build:
	docker build -t fi-fhir:latest .

# Run benchmarks across all packages
bench:
	go test -bench=. -benchmem -run=^$$ -count=1 ./internal/workflow/... ./pkg/terminology/... ./pkg/validate/...

# Run benchmarks and validate against the thresholds calibrated for this CPU.
# Thresholds are per-CPU-model (see internal/workflow/benchmark_util.go); a
# machine with no calibrated profile falls back to the most permissive one and
# says so.
bench-check:
	@go test -bench=. -benchmem -run=^$$ -count=1 ./internal/workflow/... ./pkg/terminology/... ./pkg/validate/... > benchmark.txt 2>&1; status=$$?; cat benchmark.txt; exit $$status
	go run ./cmd/bench-check -confirm=3 benchmark.txt

# Print calibrated CPUProfile entries from downloaded benchmark.txt artifacts.
# Usage: make bench-calibrate ARTIFACTS="path/to/*.txt"
bench-calibrate:
	go run ./cmd/bench-check -suggest $(ARTIFACTS)

# Benchmark the durable integration accept path and gate its allocations.
#
# Separate from `bench` on purpose. These need a real PostgreSQL and carry
# //go:build integration, and only allocs/op is gated: wall-clock and throughput
# on a shared runner are not evidence for any budget (see .loom/40-decisions.md,
# 2026-08-09, and docs/operations/SUPPORTED-1.0.md).
#
# -benchtime is pinned rather than time-based. With a time budget a fast runner
# completes more iterations than a slow one and amortizes connection setup
# differently, so identical code reports a different allocs/op per machine —
# which would reintroduce exactly the hardware dependence this signal avoids.
#
# Usage: POSTGRES_TEST_URL=postgres://... make bench-durable
bench-durable:
	@test -n "$$POSTGRES_TEST_URL" || { echo 'POSTGRES_TEST_URL is required (a PostgreSQL 16 DSN)'; exit 1; }
	@go test -tags=integration -bench=. -benchmem -run=^$$ -count=1 -benchtime=300x ./internal/integration/perf/... > benchmark-durable.txt 2>&1; status=$$?; cat benchmark-durable.txt; exit $$status
	go run ./cmd/bench-check -set=durable benchmark-durable.txt

# Print calibrated durable allocation ceilings from downloaded artifacts.
# Usage: make bench-durable-calibrate ARTIFACTS="path/to/*.txt"
bench-durable-calibrate:
	go run ./cmd/bench-check -set=durable -suggest $(ARTIFACTS)

# Format Go code
fmt:
	go fmt ./...

# Check formatting without modifying files
fmt-check:
	@echo "Checking formatting..."
	@unformatted=$$(gofmt -l cmd internal pkg sdk 2>/dev/null); \
	if [ -n "$$unformatted" ]; then \
		echo "The following files need formatting:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	@echo "All files are properly formatted."

# Setup git hooks for pre-commit checks
setup-hooks:
	git config core.hooksPath .githooks
	@echo "Git hooks configured to use .githooks directory"

# Build and test
all: build test lint

# =============================================================================
# Development Setup
# =============================================================================

# Full development environment setup
dev-setup: check-deps setup-hooks tidy
	@echo ""
	@echo "✅ Development environment ready!"
	@echo ""
	@echo "Quick reference:"
	@echo "  make build         - Build CLI binary"
	@echo "  make test          - Run all tests"
	@echo "  make lint          - Run linter"
	@echo "  make check         - Run lint + test"
	@echo ""
	@echo "CI simulation:"
	@echo "  make ci-quick      - Quick CI (fmt, vet, lint, test)"
	@echo "  make ci-lint       - Full lint stage (fmt, vet, lint, gqlgen, ui)"
	@echo "  make ci-test       - Full test stage (race, coverage, ui tests)"
	@echo "  make ci-security   - Security scans (govulncheck, gosec, npm audit)"
	@echo "  make ci-build      - Build binaries + Docker images"
	@echo "  make ci-full       - Run entire CI pipeline locally"
	@echo ""
	@echo "For IDE integration, also run: make install-lint"
	@echo ""

# Check development dependencies
check-deps:
	@echo "Checking Go version..."
	@go env GOVERSION | grep -Eq '^go1\.(26\.(9|[1-9][0-9]+)|2[7-9](\.|$$)|[3-9][0-9](\.|$$))' || { \
		echo "❌ Go $(GO_MIN_VERSION)+ required. Current: $$(go version)"; \
		exit 1; \
	}
	@echo "✓ Go version OK"
	@echo ""
	@echo "Checking required tools..."
	@command -v git >/dev/null 2>&1 || { echo "❌ git not found"; exit 1; }
	@echo "✓ git"
	@command -v docker >/dev/null 2>&1 && echo "✓ docker (optional, for e2e tests)" || echo "⚠ docker not found (optional, needed for e2e tests)"
	@echo ""

# Install lint/format tools locally
install-tools:
	@echo "Installing golangci-lint..."
	@GOBIN=$(shell go env GOPATH)/bin go install github.com/golangci/golangci-lint/cmd/golangci-lint@v1.61.0
	@echo "Installing staticcheck..."
	@GOBIN=$(shell go env GOPATH)/bin go install honnef.co/go/tools/cmd/staticcheck@latest
	@echo "Installing gci (import formatter)..."
	@GOBIN=$(shell go env GOPATH)/bin go install github.com/daixiang0/gci@latest
	@echo "Tools installed."

# Quick check: lint and test in one command
check: lint test
	@echo "✅ All checks passed!"

# Contract check: compare canonical event types against GraphQL and OpenAPI
contract-check:
	go run ./scripts/check_event_contracts.go --root .

# Strict contract check: fails on any drift
contract-check-strict:
	go run ./scripts/check_event_contracts.go --root . --strict

# Generate markdown matrix report for planning/docs
contract-matrix:
	go run ./scripts/check_event_contracts.go --root . --report docs/planning/API-CONTRACT-MATRIX.md

# Smoke test: verify core endpoint reachability (/health, /graphql, /graphql/ws)
smoke-test:
	bash scripts/smoke-test.sh

# Smoke test against local full-stack (docker-compose up first)
smoke-test-local:
	BASE_URL=http://localhost:8080 bash scripts/smoke-test.sh

# Runtime config validation: check env var coverage and proxy assumptions
check-runtime-config:
	bash scripts/check-runtime-config.sh

# Verify CI will pass locally
ci: fmt-check lint test
	@echo "✅ CI checks passed locally!"

# =============================================================================
# CI Simulation (mimics GitLab CI pipeline locally)
# =============================================================================

# Version for build info
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
SHA ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "unknown")

# Run go vet (matches lint:vet in CI)
vet:
	go vet ./...

# Regenerate and check gqlgen (matches lint:gqlgen in CI)
lint-gqlgen:
	@echo "Checking GraphQL codegen..."
	cd internal/api/graphql && go run github.com/99designs/gqlgen generate --config gqlgen.yml
	@if ! git diff --quiet -- internal/api/graphql/; then \
		echo "❌ GraphQL generated code is out of sync. Run 'make lint-gqlgen' and commit."; \
		git diff -- internal/api/graphql/; \
		exit 1; \
	fi
	@echo "✓ GraphQL codegen is up to date"

# Run UI lint and checks (matches lint:ui in CI)
lint-ui:
	@echo "Running UI lint and type checks..."
	cd ui && npm install --no-audit --no-fund
	cd ui && npm run lint
	cd ui && npm run codegen:check
	cd ui && npm run check
	cd ui && npm run typecheck
	@echo "✓ UI lint passed"

# Run UI tests
test-ui:
	@echo "Running UI tests..."
	cd ui && npm install --no-audit --no-fund
	cd ui && npm test
	@echo "✓ UI tests passed"

# Run unit tests with race detection and coverage (matches test:unit in CI)
test-race:
	CGO_ENABLED=1 go test -race -coverprofile=coverage.out -covermode=atomic ./...
	go tool cover -func=coverage.out

# Security: govulncheck (matches security:govulncheck in CI)
security-vulncheck:
	@echo "Running govulncheck..."
	GOFLAGS=-mod=readonly go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./cmd/... ./internal/... ./pkg/... ./scripts/...
	@echo "✓ No known vulnerabilities found"

# Security: gosec (matches security:gosec in CI)
security-gosec:
	@echo "Running gosec..."
	GOFLAGS=-mod=readonly go run github.com/securego/gosec/v2/cmd/gosec@$(GOSEC_VERSION) -quiet -fmt text -severity high -confidence high -exclude-generated -exclude=G104,G201,G304,G301,G302,G306,G115,G404,G101,G602,G703,G704 ./cmd/... ./internal/... ./pkg/... ./sdk/...
	@echo "✓ No unwaived high-confidence/high-severity gosec findings"

# Security: npm audit (matches security:npm-audit in CI)
security-npm-audit:
	@echo "Running UI and TypeScript SDK npm audits..."
	cd ui && npx --yes npm@$(NPM_VERSION) audit --audit-level=high
	cd sdk/typescript && npx --yes npm@$(NPM_VERSION) audit --audit-level=high
	@echo "✓ No high or critical npm vulnerabilities found"

# Build with version info (matches build:binary in CI)
build-release:
	go build -ldflags="-s -w -X main.version=$(VERSION)" -o bin/fi-fhir ./cmd/fi-fhir
	./bin/fi-fhir version

# Build UI Docker image (matches build:docker-ui in CI)
docker-build-ui:
	docker build \
		--build-arg VITE_BUILD_SHA=$(SHA) \
		--build-arg VITE_BUILD_TAG=local-$(VERSION) \
		--build-arg VITE_BUILD_TIME=$(shell date -u +"%Y-%m-%dT%H:%M:%SZ") \
		-t fi-fhir-ui:latest \
		./ui

# Full lint stage (matches CI lint stage)
ci-lint: fmt-check vet lint lint-gqlgen lint-ui
	@echo ""
	@echo "✅ All lint checks passed!"

# Full test stage (matches CI test stage)
ci-test: test-race test-ui
	@echo ""
	@echo "✅ All tests passed!"

# Full security stage (matches CI security stage)
ci-security: security-vulncheck security-gosec security-npm-audit
	@echo ""
	@echo "✅ Security scans complete!"

# Full build stage (matches CI build stage)
ci-build: build-release docker-build docker-build-ui
	@echo ""
	@echo "✅ All builds complete!"
	@echo "  - bin/fi-fhir (CLI binary)"
	@echo "  - fi-fhir:latest (Docker image)"
	@echo "  - fi-fhir-ui:latest (UI Docker image)"

# Run full CI pipeline locally (all stages)
ci-full: ci-lint ci-test ci-security ci-build
	@echo ""
	@echo "════════════════════════════════════════════════════════════════"
	@echo "✅ Full CI pipeline passed locally!"
	@echo "════════════════════════════════════════════════════════════════"

# Quick CI check (lint + test only, skip security scans and docker builds)
ci-quick: fmt-check vet lint test
	@echo ""
	@echo "✅ Quick CI checks passed!"

# =============================================================================
# Deployment (K3s via Harbor)
# =============================================================================

# Harbor registry configuration
HARBOR_REGISTRY ?= registry.harbor.lan
HARBOR_PROJECT ?= library
KUBECONFIG ?= $(HOME)/workspace/platform/gitops/.kube/k3s.yaml
NAMESPACE ?= fi-fhir
RELEASE_NAME ?= fi-fhir

# Build and push backend image to Harbor
docker-push:
	@echo "Building and pushing fi-fhir backend to Harbor..."
	docker build -t $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir:$(SHA) .
	docker tag $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir:$(SHA) $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir:dev
	docker push $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir:$(SHA)
	docker push $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir:dev
	@echo "✓ Backend pushed: $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir:$(SHA)"

# Build and push UI image to Harbor
docker-push-ui:
	@echo "Building and pushing fi-fhir-ui to Harbor..."
	docker build \
		--build-arg VITE_BUILD_SHA=$(SHA) \
		--build-arg VITE_BUILD_TAG=dev-$(SHA) \
		--build-arg VITE_BUILD_TIME=$(shell date -u +"%Y-%m-%dT%H:%M:%SZ") \
		-t $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir-ui:$(SHA) \
		./ui
	docker tag $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir-ui:$(SHA) $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir-ui:dev
	docker push $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir-ui:$(SHA)
	docker push $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir-ui:dev
	@echo "✓ UI pushed: $(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir-ui:$(SHA)"

# Build and push all images
docker-push-all: docker-push docker-push-ui
	@echo ""
	@echo "✅ All images pushed to Harbor"

# Deploy to K3s using Helm
deploy:
	@echo "Deploying fi-fhir to K3s namespace $(NAMESPACE)..."
	KUBECONFIG=$(KUBECONFIG) kubectl create namespace $(NAMESPACE) --dry-run=client -o yaml | KUBECONFIG=$(KUBECONFIG) kubectl apply -f -
	KUBECONFIG=$(KUBECONFIG) helm upgrade --install $(RELEASE_NAME) ./deploy/helm/fi-fhir \
		--namespace $(NAMESPACE) \
		--set image.repository=$(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir \
		--set image.tag=$(SHA) \
		--set replicaCount=1 \
		--set config.database.enabled=true \
		--set config.database.existingSecret=fi-fhir-postgres \
		--wait --timeout 5m
	@echo "✓ Backend deployed"

# Deploy UI to K3s (requires separate UI Helm chart or Kubernetes manifests)
deploy-ui:
	@echo "Deploying fi-fhir-ui to K3s namespace $(NAMESPACE)..."
	KUBECONFIG=$(KUBECONFIG) kubectl create namespace $(NAMESPACE) --dry-run=client -o yaml | KUBECONFIG=$(KUBECONFIG) kubectl apply -f -
	@if [ -f deploy/kubernetes/ui-deployment.yaml ]; then \
		KUBECONFIG=$(KUBECONFIG) kubectl apply -f deploy/kubernetes/ui-deployment.yaml -n $(NAMESPACE); \
	else \
		echo "Creating UI deployment..."; \
		KUBECONFIG=$(KUBECONFIG) kubectl create deployment fi-fhir-ui \
			--image=$(HARBOR_REGISTRY)/$(HARBOR_PROJECT)/fi-fhir-ui:$(SHA) \
			--port=3000 \
			--replicas=1 \
			-n $(NAMESPACE) --dry-run=client -o yaml | KUBECONFIG=$(KUBECONFIG) kubectl apply -f -; \
		KUBECONFIG=$(KUBECONFIG) kubectl expose deployment fi-fhir-ui --port=80 --target-port=3000 -n $(NAMESPACE) --dry-run=client -o yaml | KUBECONFIG=$(KUBECONFIG) kubectl apply -f -; \
	fi
	@echo "✓ UI deployed"

# Full deployment: build, push, deploy
deploy-all: docker-push-all deploy deploy-ui
	@echo ""
	@echo "════════════════════════════════════════════════════════════════"
	@echo "✅ Full deployment complete!"
	@echo "════════════════════════════════════════════════════════════════"
	@echo ""
	KUBECONFIG=$(KUBECONFIG) kubectl get pods -n $(NAMESPACE)

# Check deployment status
deploy-status:
	@echo "fi-fhir deployment status in namespace $(NAMESPACE):"
	@echo ""
	KUBECONFIG=$(KUBECONFIG) kubectl get pods -n $(NAMESPACE) -o wide
	@echo ""
	KUBECONFIG=$(KUBECONFIG) kubectl get svc -n $(NAMESPACE)

# View logs
deploy-logs:
	KUBECONFIG=$(KUBECONFIG) kubectl logs -n $(NAMESPACE) -l app.kubernetes.io/name=fi-fhir --tail=100 -f

# Delete deployment
deploy-delete:
	@echo "Deleting fi-fhir deployment from namespace $(NAMESPACE)..."
	KUBECONFIG=$(KUBECONFIG) helm uninstall $(RELEASE_NAME) -n $(NAMESPACE) || true
	KUBECONFIG=$(KUBECONFIG) kubectl delete deployment fi-fhir-ui -n $(NAMESPACE) || true
	KUBECONFIG=$(KUBECONFIG) kubectl delete svc fi-fhir-ui -n $(NAMESPACE) || true
	@echo "✓ Deployment deleted"

# Port forward for local testing
deploy-forward:
	@echo "Port forwarding fi-fhir services..."
	@echo "Backend: http://localhost:8080"
	@echo "UI: http://localhost:3000"
	@echo ""
	@echo "Press Ctrl+C to stop"
	KUBECONFIG=$(KUBECONFIG) kubectl port-forward -n $(NAMESPACE) svc/$(RELEASE_NAME) 8080:80 &
	KUBECONFIG=$(KUBECONFIG) kubectl port-forward -n $(NAMESPACE) svc/fi-fhir-ui 3000:80

# =============================================================================
# Documentation
# =============================================================================

# Shared workspace renderers; pre-rendered SVGs work on GitLab and GitHub.
DIAGRAM_LIBS ?= $(HOME)/workspace/libs
docs-diagrams:
	uv run scripts/generate-diagrams.py --libs "$(DIAGRAM_LIBS)"

docs-mermaid:
	uv run scripts/generate-diagrams.py --libs "$(DIAGRAM_LIBS)" --only mermaid

# Generate status data from coverage + git (re-runs tests for fresh coverage)
# Uses merged unit + integration coverage (see test-cover-all) so components
# like Terminology DB reflect testcontainers-backed integration tests in CI.
docs-status: test-cover-all
	@echo "Generating component status data..."
	bash scripts/docs-status.sh
	@echo ""
	@echo "✓ Status data generated. Review and update docs/STATUS.md as needed."

# Generate status data using existing coverage.out (no test re-run)
docs-status-quick:
	@if [ ! -f coverage.out ]; then \
		echo "❌ coverage.out not found. Run 'make test-cover' first, or use 'make docs-status'."; \
		exit 1; \
	fi
	@echo "Generating component status data (using existing coverage.out)..."
	bash scripts/docs-status.sh --check-stale
	@echo ""
	@echo "✓ Status data generated."

# Check STATUS.md coverage drift against computed values (CI gate).
# Uses existing coverage.out — fails if coverage percentages drift > threshold.
docs-status-check:
	@if [ ! -f coverage.out ]; then \
		echo "❌ coverage.out not found. Run 'make test-cover' first."; \
		exit 1; \
	fi
	@echo "Checking STATUS.md coverage drift..."
	bash scripts/docs-status.sh --check-drift
	@echo ""
	@echo "✓ STATUS.md drift check complete."

# Check documentation consistency
docs-validate:
	@echo "Validating documentation..."
	bash scripts/validate-docs.sh
	bash scripts/worklog.sh check
	bash scripts/decisions.sh check

# Start a worklog entry. Entries are one file per entry under .loom/worklog/ so
# that parallel branches never conflict on a shared append-only file. They are
# local notes since 2026-11-16: .gitignore keeps them out of the repository.
# Usage: make worklog-new TITLE="Short title of what you did"
worklog-new:
	@test -n "$(TITLE)" || { echo 'Usage: make worklog-new TITLE="Short title"'; exit 1; }
	@bash scripts/worklog.sh new "$(TITLE)"

# Read the whole worklog (concatenated on the fly; nothing is committed)
worklog:
	@bash scripts/worklog.sh render

worklog-recent:
	@bash scripts/worklog.sh render --newest

# Record a decision. Entries are one file per decision under .loom/decisions/
# for the same reason worklog entries are: the single append-only journal
# re-conflicted every open merge request each time a sibling merged.
# Usage: make decisions-new TITLE="Short title of the decision"
decisions-new:
	@test -n "$(TITLE)" || { echo 'Usage: make decisions-new TITLE="Short title"'; exit 1; }
	@bash scripts/decisions.sh new "$(TITLE)"

# Read the whole decision journal (concatenated on the fly; nothing is committed)
decisions:
	@bash scripts/decisions.sh render

decisions-recent:
	@bash scripts/decisions.sh render --newest

# Full documentation maintenance (all diagrams + status + validation)
docs-all: docs-diagrams docs-status docs-validate
	@echo ""
	@echo "✅ Full documentation maintenance complete!"

# ── Local development with persistence ──────────────────────────

# Start postgres + qdrant + fi-fhir serve with persistent storage.
# Ctrl-C stops the server; docker services keep running until `make dev-down`.
dev: build
	@test -n "$$FI_FHIR_GRAPHQL_BEARER_TOKEN" || { echo "FI_FHIR_GRAPHQL_BEARER_TOKEN is required; generate one with: export FI_FHIR_GRAPHQL_BEARER_TOKEN=\$$(openssl rand -hex 32)" >&2; exit 1; }
	docker-compose up -d postgres qdrant
	@echo "Waiting for postgres..."
	@until docker-compose exec -T postgres pg_isready -U fi_fhir -d fi_fhir 2>/dev/null; do sleep 1; done
	@echo "PostgreSQL ready."
	FI_FHIR_DATABASE_HOST=localhost \
	FI_FHIR_DATABASE_PORT=5432 \
	FI_FHIR_DATABASE_NAME=fi_fhir \
	FI_FHIR_DATABASE_USERNAME=fi_fhir \
	FI_FHIR_DATABASE_PASSWORD=fi_fhir_dev \
	FI_FHIR_DATABASE_SSL_MODE=disable \
	FI_FHIR_DEPLOYMENT_TENANT_ID=tenant-a \
	FI_FHIR_GRAPHQL_BEARER_TOKEN="$$FI_FHIR_GRAPHQL_BEARER_TOKEN" \
	FI_FHIR_GRAPHQL_PRINCIPAL_ID=local-operator \
	FI_FHIR_GRAPHQL_ROLES=integration:preview \
	FI_FHIR_GRAPHQL_ALLOWED_ORIGINS=http://localhost:5173 \
	FI_FHIR_INTEGRATION_REGISTRY_PATH="$(CURDIR)/testdata/golden/integration/adt-http/preview-registry.json" \
	QDRANT_URL=http://localhost:6333 \
	./bin/fi-fhir serve --no-playground --no-introspection $(ARGS)

# Stop docker-compose services started by `make dev`.
dev-down:
	docker-compose down

# Start full stack: postgres + qdrant + backend + UI.
# Visit http://localhost:3001 for UI, http://localhost:8080 for API.
dev-ui: build
	docker-compose up -d postgres qdrant
	@echo "Waiting for postgres..."
	@until docker-compose exec -T postgres pg_isready -U fi_fhir -d fi_fhir 2>/dev/null; do sleep 1; done
	@echo "PostgreSQL ready."
	docker-compose up -d fi-fhir fi-fhir-ui
	@echo ""
	@echo "✅ Full stack running:"
	@echo "  UI:  http://localhost:3001"
	@echo "  API: http://localhost:8080"
	@echo "  Use 'make dev-ui-down' to stop."

# Stop full-stack services.
dev-ui-down:
	docker-compose down

# Slice 4.1c-b: the first durable HTTPS destination consumer.
#
# The kill-test contacts two identity-bound https destinations exactly once each
# under their own credentials, retries a 503 through the existing circuit,
# dead-letters a 403 and a 302 without following the redirect, and publishes a
# kafka-class destination in the same run — then runs its own negative control
# against a router that owns nothing.
#
# The day-1 gate is the recorded pre-slice behaviour: an https destination with a
# live TLS endpoint got zero connections while Kafka got exactly one command.
# Requires POSTGRES_TEST_URL and KAFKA_TEST_BROKERS in CI; uses containers locally.
destination-transport:
	go test -tags=integration -race -count=1 -timeout=600s \
		-run '^(TestDeliveryTransport_HTTPSClassContactedExactlyOnceUnderScopedIdentity|TestDeliveryTransport_HTTPSDestinationPublishesToBrokerToday)$$' \
		./internal/integration/delivery

# ---------------------------------------------------------------------------
# Sprint 6 lane targets. Each block below is a fail-loud placeholder that the
# named lane REPLACES IN PLACE (.loom/34-sprint6-execution-specs.md, "Lane S6-0").
# Pre-registering the blocks means no two lanes append at the same end-of-file
# position, which is what re-conflicted every Sprint 5 implementation MR.
# A placeholder that is run by mistake exits 1 and says which lane owns it.
# ---------------------------------------------------------------------------

# Lane S6-D Slice 5.1b: the structural conformance proof over the pinned
# offline IG packages, hl7.fhir.r4.core#4.0.1 and hl7.fhir.us.core#9.0.0.
#
# Ten assertions in pkg/fhir, all of which must PASS:
#
#  1. The two archives under testdata/fhir/packages/ have the sha256 sums
#     recorded in SHA256SUMS *and* in the PinnedPackage constants — three
#     records that must agree, so neither can rot behind the other.
#  2. They load, declare their own name and version, and still hold the
#     StructureDefinition counts the README documents. A loader filter that
#     stopped matching would otherwise make every resolution below vacuous.
#  3. Slice 5.1a's profile-version policy executed against real packages: a bare
#     canonical resolves, `|9.0.0` resolves, `|8.0.0` is REJECTED. Under 5.1a's
#     suffix-stripping tolerance the last one passed.
#  4. All 32 US Core profile constants resolve to a real 9.0.0 profile.
#  5. Every US Core resource profile's baseDefinition chain terminates at its R4
#     base — which is what the 12.8 MB R4 archive is for, since
#     us-core-observation-lab and us-core-heart-rate reach R4 only through
#     another US Core profile.
#  6. Every mapper fixture's structural errors EXACTLY equal the recorded
#     ledger in recordedCardinalityGaps(): all 25 clean, the ledger empty since
#     Slice 5.1c-α closed the last seven cardinality violations 5.1b measured.
#     Exact equality, so a violation that reappears fails the build and the
#     ledger can only change deliberately.
#  7. Removing a required element from a clean fixture fails, once per
#     required-element type Slice 5.1a counted.
#  8. Bundle entries are validated and located by entry index — the fixture set
#     is all bare resources, so nothing else covers that path.
#  9. validate.go's 17 hand-written required-element checks agree with the
#     pinned profiles — 15 exactly, two deliberately stricter (Patient.gender,
#     Patient.birthDate).
# 10. Must-support reporting only ever adds information-severity issues.
#
# All ten are ordinary tests and also run in `go test ./...`; this target
# exists so the proof is addressable by name and pairs with its negative
# control. The arity guard is here rather than only in CI because a renamed or
# deleted assertion would make `-run` match nothing and this target greener
# rather than redder.
fhir-structural:
	@count=$$(go test -list '^TestFHIRStructural' ./pkg/fhir | grep -c '^TestFHIRStructural'); \
	if [ "$$count" != "10" ]; then \
		echo "expected 10 TestFHIRStructural assertions, found $$count"; \
		go test -list '^TestFHIRStructural' ./pkg/fhir; \
		exit 1; \
	fi
	go test -race -count=1 -timeout=180s -run '^TestFHIRStructural' ./pkg/fhir

# Negative control for the above. The fhirstructuralnegative tag removes
# Patient.name — 1..* in us-core-patient — from patient.json before the gate
# sees it, and changes nothing else. patient.json is one of the 25 fixtures
# recorded clean, so the ledger assertion must fail on EXACTLY that fixture,
# naming that element.
#
# Three requirements, not one. A control that passes means the gate is not
# reading the fixtures at all. A control that fails everywhere means the ledger
# is not per-fixture. A control that fails for an unrelated reason — a missing
# archive, a loader error — is not evidence that a cardinality rule is enforced,
# so the failure text must name Patient.name.
fhir-structural-negative-control:
	@output=$$(go test -tags fhirstructuralnegative -count=1 -timeout=180s \
		-run '^TestFHIRStructural_MapperFixturesMatchTheirRecordedCardinalityGaps$$' \
		-v ./pkg/fhir 2>&1); \
	if [ $$? -eq 0 ]; then \
		echo "negative control FAILED: the structural gate still passes with"; \
		echo "Patient.name removed from patient.json"; \
		exit 1; \
	fi; \
	rows=$$(printf '%s\n' "$$output" \
		| sed -n 's|^ *--- FAIL: TestFHIRStructural_MapperFixturesMatchTheirRecordedCardinalityGaps/\([^ ]*\).*|\1|p' \
		| sort -u | tr '\n' ' ' | sed 's/ $$//'); \
	if [ "$$rows" != "patient.json" ]; then \
		echo "negative control failed on the WRONG fixtures: [$$rows], want [patient.json]"; \
		printf '%s\n' "$$output" | grep -- '--- FAIL' || true; \
		exit 1; \
	fi; \
	if ! printf '%s\n' "$$output" | grep -q 'Patient.name is required'; then \
		echo "negative control failed without naming Patient.name, so it is not"; \
		echo "evidence that cardinality is enforced"; \
		printf '%s\n' "$$output" | tail -20; \
		exit 1; \
	fi; \
	echo "negative control OK: the structural gate fails on exactly patient.json"

# Slice 5.1c-β: the HL7 FHIR validator (validator_cli.jar 6.10.4, Option A)
# run OFFLINE over the 25 mapper fixtures and the transaction Bundle the
# durable `fhir` transport delivers for every supported event type, against R4
# 4.0.1 + hl7.fhir.us.core#9.0.0 with `-tx n/a`, resolving every package from
# the 23 archives pinned under testdata/fhir/packages/. The findings must EQUAL
# testdata/fhir/official/findings.ledger.txt: a new finding and a fixed one
# both fail. CI splits this in two (ci/test-fhir-official.yml): a Go job
# captures the bundles, a JRE job validates them.
#
# The bundles are captured first by TestDeliveredBundlesForEverySupportedEventType
# (FI_FHIR_FHIR_CAPTURE_DIR). The validator needs a JRE; with none locally,
# run the JRE half in a --network none container on a docker context:
#
#   FHIR_OFFICIAL_DOCKER_CONTEXT=7900xtx make fhir-official
#   FHIR_OFFICIAL_DOCKER_CONTEXT=7900xtx make fhir-official-negative-control
#   FHIR_OFFICIAL_DOCKER_CONTEXT=7900xtx make fhir-official FHIR_OFFICIAL_UPDATE=1   # regenerate the ledger
#
# The jar is downloaded by version and verified against the sha256 pinned in
# scripts/fhir-official-validate.sh; it never enters the checkout.
FHIR_OFFICIAL_BUNDLES_DIR ?= $(CURDIR)/.cache/fhir-official/bundles

fhir-official:
	rm -rf "$(FHIR_OFFICIAL_BUNDLES_DIR)" && mkdir -p "$(FHIR_OFFICIAL_BUNDLES_DIR)"
	FI_FHIR_FHIR_CAPTURE_DIR="$(FHIR_OFFICIAL_BUNDLES_DIR)" go test -count=1 \
		-run '^TestDeliveredBundlesForEverySupportedEventType$$' ./internal/integration/fhirout
	FHIR_OFFICIAL_BUNDLES_DIR="$(FHIR_OFFICIAL_BUNDLES_DIR)" \
		scripts/fhir-official-validate.sh $(if $(FHIR_OFFICIAL_UPDATE),update,gate)

# Negative control for the above: Patient.name — 1..* in us-core-patient — is
# removed from a COPY of patient.json (the fixture is untouched). The script
# passes only if the ledger diff is confined to exactly mapper/patient.json and
# carries an error naming Patient.name; a diff anywhere else means the ledger is
# not per-file, and no diff means the gate is not reading the fixtures.
fhir-official-negative-control:
	rm -rf "$(FHIR_OFFICIAL_BUNDLES_DIR)" && mkdir -p "$(FHIR_OFFICIAL_BUNDLES_DIR)"
	FI_FHIR_FHIR_CAPTURE_DIR="$(FHIR_OFFICIAL_BUNDLES_DIR)" go test -count=1 \
		-run '^TestDeliveredBundlesForEverySupportedEventType$$' ./internal/integration/fhirout
	FHIR_OFFICIAL_BUNDLES_DIR="$(FHIR_OFFICIAL_BUNDLES_DIR)" \
		scripts/fhir-official-validate.sh negative-control

# Kafka and Redis live-service proof plus all three protocol contract tests.
event-backends:
	@test -n "$(EVENTBUS_KAFKA_BROKERS)" -a -n "$(EVENTBUS_REDIS_URL)"
	go test -tags=integration -race -count=1 -timeout=180s ./pkg/eventbus

# IDE repair Lane R-D: the browser smoke gate (ci/test-ui-e2e.yml). Playwright
# (Chromium) against the BUILT UI served by its nginx template and four real
# `fi-fhir serve` stacks — on PostgreSQL 16 the operator bundle with streaming
# on and two negative controls (no integration.operator; sessions off), and
# with no database the hosted demo's preview-only identity (.loom/40 D-3). This
# runs ui/e2e/ci.sh, the job's whole script, in the job's image on a docker
# context with PostgreSQL sharing its network namespace, so nothing but docker
# and go is needed here. Results land in ui/e2e-results/. A fifth project,
# `visual` (.loom/37 U-4), captures every route at 1440x900 into
# ui/e2e-results/visual/ and asserts the copy register.
#
#   make ui-e2e                                      # all five projects
#   make ui-e2e UI_E2E_ARGS="--project preview-only" # the demo identity only
#   make ui-e2e UI_E2E_ARGS="--project sessions-off" # one project, no existence guard
#   make ui-e2e UI_E2E_ARGS="--project visual"       # just the review screenshots
#   UI_E2E_DOCKER_CONTEXT=other make ui-e2e          # another docker host
ui-e2e:
	NPM_VERSION=$(NPM_VERSION) bash ui/e2e/docker.sh $(UI_E2E_ARGS)

# .loom/38 Lane C-0: the connection catalog's PostgreSQL proofs
# (ci/test-connection-catalog.yml). Two replicas migrate the seventh ledger
# concurrently; create -> stale update refused -> compile, and the stored bytes
# decode with the kind's existing Decode function to the stored digest; a
# lifecycle definition draft naming that digest appears in references; a
# restart preserves every row; the schema refuses an UPDATE on a revision; a
# create or update carrying secret material, an unknown key, or a malformed
# binding reference is refused and writes nothing; a cross-tenant read is not
# found; a write or validate without integration.deployment.operator is
# forbidden; racing compiles claim one revision, and a compile racing an
# archive reports archived; a runtime observation (.loom/39 step 1) upserts in
# place per replica and moves observed_at only when the digest changes.
# Requires POSTGRES_TEST_URL; every proof skips without it, which is why the CI
# job asserts the names exist first.
connection-catalog:
	go test -tags=integration -race -count=1 -timeout=300s \
		-run 'TestConnectionCatalog_' ./internal/integration/connection/...

# .loom/38 Lane C-2: sample intake (ci/test-connection-capture.yml). Over a real
# MLLP listener and the durable PostgreSQL processor, a capture armed for
# adt-east at maxMessages 2 turns three admitted frames into exactly two
# capture-redacted session samples, sealed at rest, while every receipt and ACK
# is what an unarmed run produces; a capture armed for another source captures
# nothing (the negative control); a closed session store changes no ACK or
# receipt and counts fi_fhir_connection_capture_tap_errors_total; a 1 s TTL
# expires; two frames racing for the last slot leave exactly maxMessages
# samples, a retried slot is one sample, and a failed count fails the capture
# with its sample counted; a source the tap cannot see is refused. Over MinIO,
# a batch peek reads redacted samples with the batch tables and the bucket
# byte-identical before and after, and the runner then ingests the object as it
# would have. Requires POSTGRES_TEST_URL, plus BATCH_S3_* for the peek; every
# proof skips without them, which is why the CI job asserts the names exist
# first.
connection-capture:
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^(TestConnectionCapture_(TapCapturesRedactedSamplesWithoutTouchingAdmission|OtherSourceCapturesNothing|TapFailureNeverChangesTheAck|ExpiresByTTL|RacingFramesNeverExceedMaxMessages|StartRefusesASourceTheTapCannotSee)|TestConnectionPeek_ReadsWithoutLeaseCheckpointOrArchive)$$' \
		./internal/integration/connection

# `fi-fhir lifecycle seed` (ci/test-lifecycle-seed.yml). Against a fresh
# PostgreSQL database per proof and an in-process SSH/SFTP server with a pinned
# host key: seed stops at published and is not runnable; --through deployed
# resumes to deployed, ResolveRunnable matches the source, and the batch runtime
# serve builds ingests and archives a two-message file; a changed source under
# the same revision ID is refused with nothing written; a host-key mismatch
# stays draft with SOURCE_CONNECT_FAILED and resumes once fixed. Requires
# POSTGRES_TEST_URL; the proofs skip without it outside CI, which is why the CI
# job asserts the names exist first.
lifecycle-seed:
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^TestLifecycleSeedPostgres_(PublishesThenResumesToDeployedAndTheRunnerIngests|RefusesAChangedSourceUnderTheSameRevision|FailedValidationStaysDraftAndResumesAfterTheFix)$$' \
		./cmd/fi-fhir

# .loom/42 E-1: definition authoring (ci/test-definition-authoring.yml). The
# catalog serve builds hosts SKIP and STATIC validation in process; compiled
# connections plus a registry entry become a draft through authoring.Service,
# which refuses what the runtime could not ingest, and the draft is validated,
# approved, and published. Requires POSTGRES_TEST_URL; the proofs skip without
# it outside CI, which is why the CI job asserts the names exist first.
definition-authoring:
	go test -tags=integration -race -count=1 -timeout=300s \
		-run '^TestDefinitionAuthoringPostgres_(ServeCatalogHostsSkipAndStaticValidation|EditorAuthorsValidatesApprovesAndPublishes)$$' \
		./internal/integration/lifecycle/authoring

# .loom/40 Lane D-0: the browser kernel (cmd/fi-fhir-wasm, ci/test-wasm.yml).
# `make wasm` writes dist/wasm/fi-fhir.wasm and the Go runtime's wasm_exec.js
# (lib/wasm since Go 1.24, misc/wasm before). The module links the production
# profile compiler, HL7v2 parser, and FHIR projection, but not the workflow
# planner: internal/integration/processor/workflow_plan.go is `!js`, and
# wasm-deps-check fails if cel-go, lib/pq, prometheus, otel, redis, or
# internal/workflow reach the js dependency closure again. wasm-size-check
# holds the gzip -9 size under the 2.5 MiB budget (.loom/40). wasm-smoke loads
# the module in Node 20+ and asserts the JavaScript contract on every built-in
# sample and profile; flexinfer-site's release fetcher re-runs the same script.
WASM_DIR := dist/wasm
WASM_VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//')
WASM_COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null)
WASM_BUILT_AT ?= $(shell git log -1 --format=%cI 2>/dev/null)
WASM_GZIP_BUDGET := 2621440
WASM_FORBIDDEN_DEPS := ^github\.com/google/cel-go|^github\.com/lib/pq|^github\.com/prometheus/|^go\.opentelemetry\.io/|^github\.com/redis/|/internal/workflow$$

wasm:
	mkdir -p $(WASM_DIR)
	GOOS=js GOARCH=wasm CGO_ENABLED=0 go build -trimpath \
		-ldflags "-s -w -X main.version=$(WASM_VERSION) -X main.commit=$(WASM_COMMIT) -X main.builtAt=$(WASM_BUILT_AT)" \
		-o $(WASM_DIR)/fi-fhir.wasm ./cmd/fi-fhir-wasm
	@shim="$$(go env GOROOT)/lib/wasm/wasm_exec.js"; \
	[ -f "$$shim" ] || shim="$$(go env GOROOT)/misc/wasm/wasm_exec.js"; \
	cp "$$shim" $(WASM_DIR)/wasm_exec.js
	@ls -la $(WASM_DIR)

wasm-deps-check:
	@deps="$$(GOOS=js GOARCH=wasm go list -deps ./cmd/fi-fhir-wasm)"; \
	leaked="$$(printf '%s\n' "$$deps" | grep -E '$(WASM_FORBIDDEN_DEPS)' || true)"; \
	if [ -n "$$leaked" ]; then \
		echo "wasm-deps-check: the browser kernel links server-only packages:"; \
		printf '  %s\n' $$leaked; \
		exit 1; \
	fi; \
	echo "wasm-deps-check: ok ($$(printf '%s\n' "$$deps" | wc -l | tr -d ' ') packages, none server-only)"

wasm-size-check: wasm
	@raw=$$(wc -c < $(WASM_DIR)/fi-fhir.wasm | tr -d ' '); \
	gz=$$(gzip -9 -c $(WASM_DIR)/fi-fhir.wasm | wc -c | tr -d ' '); \
	echo "wasm-size-check: raw $$raw bytes, gzip -9 $$gz bytes, budget $(WASM_GZIP_BUDGET)"; \
	[ "$$gz" -le $(WASM_GZIP_BUDGET) ] || { echo "wasm-size-check: over the 2.5 MiB gzip budget"; exit 1; }

wasm-smoke: wasm-deps-check wasm-size-check
	node scripts/wasm-smoke.mjs $(WASM_DIR)

# The capture redactor's proof (ci/test-capture-redactor.yml): the field table
# matches docs/operations/PHI-RETENTION.md, every table field is masked and
# every other field survives, pass-through segments are untouched, default deny
# masks every field of every other segment, a redacted A01 still runs in
# Preview, and the redactor stays a superset of the pasted-sample redactor. No
# services: the redactor is a pure function over a string.
capture-redactor:
	go test -count=1 -timeout=120s \
		-run '^(TestCaptureRedactedFieldsMatchesThePublishedTable|TestRedactCapturedHL7v2_.*|TestRedactHL7v2_BehaviourPin|TestAddSample_CaptureRedaction)$$' \
		./internal/integration/session

# Negative control for the above. The capturedenyleak tag turns default deny
# off (internal/integration/session/redact_capture_deny_leak.go), so a
# Z-segment and every other segment outside the table pass through unmasked
# and the default-deny proof must FAIL on its sentinel. Require that failure
# text as well as a non-zero exit, so a build failure under the tag cannot pass
# the control. A zero exit means the proof stopped detecting the leak.
capture-redactor-negative-control:
	@if out="$$(go test -v -tags capturedenyleak -count=1 -timeout=120s \
		-run '^TestRedactCapturedHL7v2_DefaultDenyMasksEveryUnlistedSegment$$' ./internal/integration/session 2>&1)"; then \
		echo "negative control FAILED: the default-deny proof still passes with default deny turned off"; \
		printf '%s\n' "$$out" | tail -n 40; \
		exit 1; \
	elif printf '%s\n' "$$out" | grep -Fq "default deny let a sentinel through"; then \
		printf '%s\n' "$$out" | grep -F -m 1 "default deny let a sentinel through"; \
		echo "negative control OK: the default-deny proof fails with default deny turned off"; \
	else \
		echo "negative control FAILED: tagged run failed for the wrong reason"; \
		printf '%s\n' "$$out" | tail -n 40; \
		exit 1; \
	fi
