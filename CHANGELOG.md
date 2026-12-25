# Changelog

All notable changes to fi-fhir will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.4.0] - 2026-12-25

### Added

- The six golden journeys named by the 1.0 gate are now defined in a tracked page, with one evidence row per journey.
  - The tests that exercise it, the CI jobs that run them, the steps no test covers, and a status.
  - All six are `partly covered`, and none is claimed on Kubernetes 1.36 (`docs/operations/GOLDEN-JOURNEYS.md`, linked from `docs/operations/README.md`).

### Fixed

- 835 claim payments now take `PatientResponsibility` from CLP05 when the payer states it.
  - When CLP05 is missing or malformed, the fallback sum counts `PR` adjustments at both the claim and service-line levels, so remits that report deductible or coinsurance only on service lines are no longer understated.
  - The ExplanationOfBenefit patient-responsibility total now uses that event value instead of re-summing claim-level `PR` adjustments (`internal/parser/edi/mapper.go`, `pkg/fhir/mapper.go`).

- The LLM chat and embedding clients honor a `Retry-After` header on HTTP 503 as well as 429.
  - Waiting that long (capped at the retryer's maximum delay) before the next attempt; other 5xx statuses keep backoff only and a 503 still does not match `ErrRateLimited`.
  - Where: `pkg/llm/errors.go`, `docs/user-guide/llm-features.md`.

- The 1.0 baseline docs now agree with the repository.
  - The Go toolchain is stated as 1.26.12 to match `go.mod`, `docs/STATUS.md` no longer claims seven pinned FHIR structural violations, and budget rows 4 and 5 describe what slice 4.4c delivered — RTO measured on the CI fixture with `recovery-rto.json`, RPO an operator responsibility rather than a product claim.
  - Where: the ledger in `pkg/fhir/structural_gaps_test.go` is empty; `README.md`, `docs/STATUS.md`, `docs/operations/SUPPORTED-1.0.md`.

- Install docs no longer point at an image registry host that does not exist or at an npm package that is not on npmjs.org.
  - The README and getting-started guide now build the image and the TypeScript SDK from a clone, and say that `go install` needs access to the private GitLab host.
  - Where: `README.md`, `docs/user-guide/getting-started.md`, `docs/operations/PRODUCTION-HARDENING.md`.

- The workflow OAuth client reads at most 1 MiB of a token endpoint response and returns an error naming that limit when the body is larger.
  - On both the success and the error path, instead of reading the whole body into memory with `io.ReadAll`; an error response is now quoted only up to 4 KiB, ending `...(truncated)` when longer.
  - Where: `internal/workflow/oauth.go`.

- The ExplanationOfBenefit patient-responsibility total is no longer dropped for 835 reversals (CLP02 `22`).
  - A negative `PatientResponsibility` now maps to a negative total, as the benefit total already did.
  - A zero amount is still omitted (`pkg/fhir/mapper.go`).

### Security

- Workflow webhook, FHIR and Athena actions read at most 4 KiB of an upstream error response body, and quote at most that much in the returned error.
  - Ends `...(truncated)` when the body was longer.
  - Where: `internal/workflow/actions.go`, `internal/workflow/actions_athena.go`.
  - Before this they read the whole body into memory with `io.ReadAll`.
  - Short error bodies are quoted exactly as before.

- The TypeScript SDK lockfile takes Vite 8.4.4 (from 8.3.5), which clears GHSA-p4f5-76q4-ffq7 (critical; the Vite development server, affected 8.3.0 to 8.3.6).
  - Vite is a development-only dependency pulled in by vitest, so the published SDK is unchanged (`sdk/typescript/package-lock.json`).

- The UI lockfile takes domutils 4.1.2 (from 3.2.2) and htmlparser2 12.0.0 (from 8.0.2) under `postcss-html` through a nested `overrides` entry.
  - Clears GHSA-42h4-gpjh-8xhf and GHSA-67qx-9g9r-35qr (high; domutils, affected up to 4.0.2) and lets `npm audit --audit-level=high` pass in `ui/` again.
  - `postcss-html` is a development-only dependency, the stylelint custom syntax for `.svelte` files, so the shipped UI bundle is unchanged and the `color-no-hex` guardrail still reports a planted raw hex (`ui/package.json`, `ui/package-lock.json`).

## [0.3.0] - 2026-12-16

### Added

- A source profile can now admit a real ADT^A01 feed that carries segments outside the kernel's MSH/EVN/PID/PV1/NTE set by naming them.
  - In `hl7v2.tolerance.ignored_segments`.
  - Naming them in `hl7v2.tolerance.ignored_segments` — for example `[NK1, IN1, GT1, ZPI]`.
  - It is opt-in per profile: without the list a frame with any other segment is refused exactly as before (`AR`, `CR` in commit-acknowledgment mode, HTTP 422, batch quarantine), and a segment that is neither admitted nor listed is still refused.
  - Each ignored segment is removed before mapping, so its content never reaches the canonical event or the FHIR delivery, and is recorded as one `IGNORED_SEGMENT` diagnostic at `segments[<position>].<ID>` (name and position, never content).
  - The compiler refuses malformed names, duplicates, more than 32 names, and the segments the kernel itself reads (MSH, EVN, PID, PV1, NTE); the blanket `unknown_segments` switch stays refused.
  - Existing stored profiles keep their digests.
  - `make adt-ignored-segments` and its negative control (`ignoredsegmentleak` tag) run in `test:mllp-runtime`.
  - See `docs/user-guide/source-profiles.md#segments-the-kernel-ignores`.

- Deployment artifacts can now source `FI_FHIR_TELEMETRY_CORRELATION_KEY` from a Secret.
  - The Helm chart gains `config.observability.correlationKeySecret`, which renders a `secretKeyRef` only when `name` is set.
  - Where: `deploy/helm/fi-fhir/values.yaml`, `templates/deployment.yaml`.
  - The Kubernetes base reads `fi-fhir-telemetry`/`correlation-key` through an optional `secretKeyRef` (`deploy/kubernetes/base/deployment.yaml`).
  - `scripts/check-runtime-config.sh` adds a required check that both use `secretKeyRef` and that no file under `deploy/` gives the variable a literal value.
  - `docs/operations/PRODUCTION-HARDENING.md` documents how to create the Secret.

- 271 dependents now map to a real `Coverage.relationship`.
  - `EligibilityResponseEvent` gains `DependentRelationshipCode` (JSON `dependent_relationship_code`), set from the 2100D INS02 by the EDI mapper, and `mapCoverageRelationship` maps X12 `01`/`19`/`G8` to subscriber-relationship `spouse`/`child`/`other`.
  - Where: `internal/parser/edi/mapper.go`; `pkg/fhir/mapper.go`.
  - Unmapped or missing codes remain data-absent `unknown`; the self case is unchanged.

- `TestIntegration_ETLMinIOSink` drives `sink.MinIOSink` against the MinIO service `test:integration` already starts.
  - Building the sink both through `NewMinIOSink` and `NewMinIOSinkFromProvider`.
  - Where: `cmd/fi-fhir/etl_minio_sink_integration_test.go`.
  - It covers `Validate`, `Write` (read back byte-for-byte through `Provider()`), `Exists` for written and missing keys, `List` under a random per-run prefix, and `Delete`, then empties the prefix in `t.Cleanup` so `-count=2` proves isolation.
  - Without `FI_FHIR_MINIO_ENDPOINT` or `MINIO_ENDPOINT` it skips.
  - Refs #18; the ETL source half stays open because `pkg/etl/source` has no MinIO source.

- Definition authoring now reports the static-registry entries it cannot offer instead of dropping them silently.
  - `(*Registry).Omissions` and `(*Service).RegistryOmissions` return each omitted integration id with a bounded reason code chosen by error identity, never error text.
  - Bounded reason code — `ENTRY_UNKNOWN`, `ENTRY_INVALID`, `FORMAT_UNSUPPORTED`, `DIGEST_MISMATCH`, `PAIR_UNRESOLVED`, `UNKNOWN`.
  - Where: `internal/integration/lifecycle/authoring`, same `ReadRole` check as `RegistryArtifacts`.
  - GraphQL gains the `operatorRead` field `integrationRegistryOmissions: [IntegrationRegistryOmission!]!`, and the Definitions tab's new-definition form shows "n registry entries could not be resolved" under the registry pair picker, with each id and code in a disclosure.
  - `integrationRegistryArtifacts` is unchanged.

- `TestIntegration_StorageProvider_MinIO` exercises `Put`, `Open`, `Stat`, `List`, `ListRecursive`.
  - `Exists` and `Delete` on `storage.MinIOProvider` against the `test:integration` MinIO service, for both `s3://bucket/key` and default-bucket paths, under a per-run prefix emptied in `t.Cleanup`.
  - It skips naming `FI_FHIR_MINIO_ENDPOINT`/`MINIO_ENDPOINT` when no endpoint is set (`cmd/fi-fhir/storage_provider_integration_test.go`, `minioStorageConfig` in `cmd/fi-fhir/integration_helpers_test.go`; refs #18).

- `fi_fhir_delivery_attempts_total` now publishes all six delivery outcomes at zero from startup.
  - Before this, the first delivery after each restart was lost to `increase()`, and the family was missing until traffic arrived.
  - The fi-fhir climb (`.loom/climb.yaml`) gains a `delivery` summit: the 7-day delivery attempt success ratio built from those counters, with a target of 0.99.
  - A test fails if that summit names a series the registry does not expose.

- Lab results carry the report time.
  - `LabResultEvent.ReportedAt` (JSON `reported_at`, omitted when unset) is OBR-22 in an ORU^R01, else MSH-7, parsed with the strict HL7 date/time grammar and required to the minute; an OBR-22 or MSH-7 without an offset takes the message's explicit offset, else the profile's default zone, and an invalid OBR-22 is an `INVALID_DTM` warning.
  - Where: `internal/parser/hl7v2/datetime.go` `extractLabReportTime`.
  - `MapLabResult` sets `DiagnosticReport.issued` from it and from nothing else, which closes the two `us-core-9` errors in the official-validator ledger (114 findings, 1 error left: the default example MRN system).
  - The value is source-derived, so replays of a message produce the same Bundle.
  - Compatibility: the stored canonical payload gains an optional field, and `DecodeCanonicalEventPayload` rejects unknown fields, so a binary older than this change cannot decode a lab payload written by a newer one (relevant to a rollback with lab results still queued for delivery); payloads written before the change decode unchanged.

### Changed

- Planning notes under `.loom/` (execution specs, the worklog and the decision journal) are no longer tracked; `.gitignore` keeps them out.
  - The repository mirrors to a public host. Code comments and docs that cite a note by name keep the citation.
  - `scripts/worklog.sh check` and `scripts/decisions.sh check` pass on a clone that has no entries.

- **The default MRN identifier system is now the source namespace.** An `MR` identifier with no assigning authority.
  - The `Patient.MRN` field the mapper backfills as one, are emitted under `urn:fi-fhir:source:<source>` instead of the example URL `http://hospital.example.org/mrn`; with no source the identifier has no system, like every other bare identifier, and `NewUSCoreMapper` no longer configures `MR` at all.
  - Where: a `pkg/fhir` caller that sets no `USCoreMapper.Source`, or a legacy workflow event with no `source`; `pkg/fhir/mapper.go`.
  - The HL7 validator ledger loses its last error: 113 findings, 0 errors.
  - **The Patient conditional-update key does not change:** the durable `fhir` transport never keyed on the example URL, because `fhirout` already qualified a bare MRN as `urn:fi-fhir:source:<source>|<mrn>`, and since the mapper used a different system every delivered Patient with a bare MRN carried the MRN twice, once under the example URL and once under the key.
  - It now carries it once, under the key, so a server that already holds such patients matches and updates them rather than creating new ones; because the update replaces the whole Patient, the `http://hospital.example.org/mrn` identifier disappears from each patient the next time it is delivered, and a client that searches `identifier=http://hospital.example.org/mrn|<mrn>` stops finding them.
  - To give MRNs a real system, send the assigning authority (PID-3 CX.4) and map it in the profile's `identifiers.assigning_authority_map` (that does change the key, so patients already on a server are written again under the new key); a `pkg/fhir` caller can set `IdentifierSystemMap["MR"]`.
  - No setting brings the example URL back.
  - No automatic migration ships because no FHIR server fed by fi-fhir holds real data today; to drop the leftover example identifiers without waiting for redelivery, remove them on the server or reload it.

- `fi-fhir serve` now loads the batch source's REAL-check credentials for definition authoring only on a replica that composes authoring.
  - `newDefinitionAuthoringRuntime` reads no credentials, `bind` loads them and builds the REAL validator, and a REAL check before `bind` is refused as `ErrModeUnavailable`.
  - Builds the REAL validator — a credential error still fails startup with "configure definition authoring real validation"
  - Where: `cmd/fi-fhir/definition_authoring_runtime.go`, `cmd/fi-fhir/main.go`.

- `test:ui-e2e`: the operator-bundle stack now composes a terminology mapping store.
  - `ui/e2e/run.sh` runs `fi-fhir terminology init` on the bundle database and exports `FI_FHIR_TERMINOLOGY_DB_URL` for that stack only.
  - `ui/e2e/fixture.sh` seeds two synthetic mappings with `terminology mapping upload`.
  - Capture V7 (`ui/e2e/visual.spec.ts`) must now reach Browse instead of accepting the "not configured" preflight, and `ui/docs/DESIGN.md` is updated to match.

- `test:ui-e2e` capture V7 (`terminology-browse.png`) now requires the Mappings table with the seeded `E2E-GLU` row instead of accepting "No mappings" or…
  - `test:ui-e2e` capture V7 (`terminology-browse.png`) now requires the Mappings table with the seeded `E2E-GLU` row instead of accepting "No mappings" or "Mappings could not be loaded", so an empty or unreachable terminology store fails the job.
  - Where: `ui/e2e/visual.spec.ts`.

- CI: `test:capture-redactor` sources `scripts/ci/validated_tree_gate.sh`.
  - So on a `main` push pipeline it ends green without re-running when the merge train already proved the same tree, like the other test jobs.
  - It ran in full on `main` until now only because its branch was cut before the gate existed.

- CI: every `security:*` job runs again on every `main` push pipeline.
  - *` job — `security:trivy`, `security:govulncheck`, `security:gosec`, `security:npm-audit-ui`, `security:npm-audit-sdk`, `security:license-check`.
  - They no longer source `scripts/ci/validated_tree_gate.sh`, so they do not skip when the merge train already proved the same tree: the vulnerability scans read advisory databases that change daily.
  - `scripts/ci/validated_tree_skip_test.sh` now fails if any `security:*` job sources the gate.
  - Tests, lints and `build:binary` still skip.
  - Decision: Cody, 2026-12-03.

- CI: `main`'s push pipeline no longer re-runs the proofs the Mills merge train already ran on the same tree.
  - A new `.pre` job, `ci:validated-tree` (`ci/validated-tree.yml`, `scripts/ci/validated_tree_skip.sh`, ported from loom-core), compares the merge commit's tree with the MR's `mills-mq/train-*` commit and asks the API whether that commit's last pipeline is a successful `api` pipeline on that ref; on that proof the 61 jobs the train runs end green with one `validated-tree skip:` line naming the proving pipeline.
  - Image builds, image scans, `deploy:*`, `mirror:github`, `radar-scan`, the benchmarks and tags, schedules and manual runs never skip, and any doubt runs the pipeline in full.
  - Kill switch: `CI_VALIDATED_TREE_SKIP=false`.
  - Decision: Cody, 2026-12-03.

- The browser gate's E1-1 journey now proves STATIC validation end to end (`ui/e2e/operator-bundle.spec.ts`).
  - After its `SOURCE_NOT_MOUNTED` negative control, it starts a short-lived `fi-fhir serve` that mounts the compiled MLLP revision (`ui/e2e/mount-replica.ts`).
  - It waits until the bundle API reports that replica's fresh heartbeat with the revision digest, and the replica id must end in the child's pid.
  - It then asserts `SOURCE_MOUNTED` and the draft reaching `validated` through STATIC.
  - SKIP is still recorded once through the UI, and approval rests on STATIC evidence.
  - `ui/e2e/run.sh` passes the binary, registry and PostgreSQL settings to Playwright.
  - The replica logs to `logs/api-e1-mount.log`, which the panic scan covers.

- The capture redactor now masks every segment a real ADT feed carries before a sample is stored.
  - Capture redactor — `session.RedactCapturedHL7v2`, used for captured and peeked samples only.
  - Its field table grows from seven segments to twenty (MSH, EVN, PD1, ROL, PV2, DB1, OBX, AL1, DG1, DRG, PR1, ACC and NTE added; PV1 extended to its clinicians, patient locations and care dates; PID-33 and IN2-12 added), every field past a table segment's HL7 v2.5.1 field count is masked, and every other segment — Z-segments, ORC, OBR, IN3, UB1, UB2, PDA, IAM, CON and anything a vendor invents — is denied by default: each non-empty field becomes `REDACTED` and empty fields stay empty.
  - `SFT` is the one pass-through segment.
  - A redacted A01 still parses, classifies, and runs in Preview.
  - The pasted-sample redactor is unchanged.
  - Where: `internal/integration/session/redact_capture.go`, the published table in `docs/operations/PHI-RETENTION.md` ("Captured and peeked samples"), which a test now reads and holds equal to the code; `make capture-redactor`, `make capture-redactor-negative-control` and CI job `test:capture-redactor` (`ci/test-capture-redactor.yml`), whose negative control turns default deny off under the `capturedenyleak` build tag and requires the default-deny proof to fail.

- The browser smoke gate's session Preview run budget drops from 60 s to 15 s.
  - After measuring both Preview waits in the HTML reports of all 31 `test:ui-e2e` jobs from 2026-11-16 to 2026-11-30: the run took a median of 48 ms and at most 420 ms, the stream open a median of 89 ms and at most 370 ms.
  - 2026-11-16 to 2026-11-30 — 62 samples each, three runners, no failure.
  - Where: `PREVIEW_RUN_TIMEOUT` in `ui/e2e/support.ts`.
  - The stream-open budget (`PREVIEW_STREAM_OPEN_TIMEOUT`) stays at 10 s because the client gives the stream 5 s to open after its two mutations, and the test must not fail a stream the client would accept.
  - A Preview run that hangs now fails the gate after 15 s, not 60 s.

### Deprecated

- GraphQL `Query.events`, `Query.patientTimeline` and `Query.eventStatistics` are now marked `@deprecated`.
  - They read the legacy projection store that `serve` no longer writes; use the operator canonical-event queries instead.
  - No field is removed and behaviour is unchanged (`internal/api/graphql/schema.graphql`, regenerated `ui/src/lib/gen/graphql.ts`, `docs/planning/GRAPHQL-API.md`).
  - `internal/api/graphql/generated.go` embeds the schema, so introspection reports the deprecation without regenerated Go.

### Removed

- **Breaking schema change:** GraphQL queries `activeEncounters`, `activeEncounter(id:)`, `activeEncounterByPatient(mrn:)` and `projectionStatus` are removed.
  - Together with the `ActiveEncounter` and `ProjectionStatus` types.
  - They never returned data in any deployment: the GraphQL service built its active-encounters projection without an event store and nothing ever fed it an event, so the encounter queries always answered an empty list or `null`, and `projectionStatus` reported that projection as `running` with zero positions.
  - There is no replacement field that returns current encounter state.
  - The durable admission record is readable through `operatorCanonicalEvents` (filter by `eventType`, `integration.operator` role), but nothing in the API derives a census from it.
  - The `internal/api/graphql/projections` package is deleted; `pkg/eventsourcing/projections` and the CLI's `fi-fhir projection run|rebuild|status|list` commands, which run the active-encounters projection over a Postgres event store, are unchanged.
  - The `clinical:read` role now covers `event`, `patient` and `patients`.

- GraphQL `Subscription.eventStream` and its `EventFilter` input are removed.
  - It was the last legacy read path over the pre-durable event store, which `serve` no longer writes, and the SSE transport refused it by design, so on `serve` it never streamed.
  - In the IDE, HL7 intake loses its Live events tab (it only ever showed the streaming-unavailable notice on `serve`), and the Runtime Output panel now follows `workflowEvents` for the named workflow draft only: with no draft named it idles instead of tailing all events, and where `workflowEvents` cannot stream it shows the same unavailable notice as before.
  - `workflowEvents`, `patientEvents` and `event(id:)` are unchanged.

- GraphQL `Query.events`, `Query.patientTimeline` and `Query.eventStatistics` are removed, along with the types only they returned.
  - Types only they returned — `EventConnection`, `EventEdge`, `EventOrderBy`, `EventOrderField`, `OrderDirection`, `PatientTimeline`, `TimelineEvent`, `EventStatistics`, `EventTypeCount`, `SourceCount`.
  - They were deprecated in !326 because they read the legacy projection store that `serve` no longer writes; use the operator canonical-event queries (`operatorCanonicalEvents`, `operatorAdmissionStatistics`) instead.
  - The `eventStream` subscription and `event(id:)` are unchanged.
  - The clinical-read capability reported by `/api/auth/status` is now evaluated against `patients`, which carries the same `clinical:read` requirement.

- GraphQL `projectionStatus` now reports only `active_encounters`, the one projection the GraphQL service runs.
  - The `patient_timeline` and `event_statistics` projections had no reader in the GraphQL API since `patientTimeline` and `eventStatistics` were removed, so the service no longer builds, registers or feeds them, and it no longer reports them with placeholder values.
  - The CLI's `fi-fhir projection run|rebuild|status|list` commands still run both, and `pkg/eventsourcing/projections` is unchanged.
  - Internally, `QueryEvents` is removed from the GraphQL event store (in-memory and Postgres) together with the Go types only it used (`EventConnection`, `EventEdge`, `EventOrderBy`, `EventOrderField`, `OrderDirection`); nothing in the schema reached it.

### Fixed

- X12 DTP dates sent as a range now map to the correct start and end through a new helper, `parseEDIDateRange` in `internal/parser/edi/mapper.go`.
  - Sent as a range — `RD8`, `CCYYMMDD-CCYYMMDD`.
  - Before this fix, the 276 DTP*472 end date was always zero.
  - The 837 service-line DTP*472 date was also zero; it now takes the range start.
  - The 271 plan period `DTP*291` was ignored; it now fills plan begin and end when `346`/`347` are absent (a single-date `291` fills plan begin only), and explicit `346`/`347` still take precedence whatever order the segments arrive in.
  - If one half of a range is malformed, only that half comes back as zero.
  - When DTP02 is missing, a value containing `-` is read as a range.
  - Tests are in `internal/parser/edi/mapper_test.go`.

- The Definitions tab no longer drops a tenant's 501st definition revision.
  - `(*PostgresCatalog).ListDefinitions` now takes a `(definition_id, revision_id)` keyset cursor that the snapshot primary key serves.
  - Where: `internal/integration/lifecycle/definitions.go`.
  - It still refuses a per-call limit above 500, an invalid tenant id, and now a half-empty or invalid cursor with `ErrInvalidCommand`.
  - `(*Service).List` (`internal/integration/lifecycle/authoring/service.go`) reads pages of 500 until a short page and returns every revision in order.
  - A tenant holding more than `MaxListedDefinitions` (5000) gets `ErrTooManyDefinitions`, which wraps `ErrInvalidRequest`, so GraphQL refuses it instead of returning a truncated list.

- `pkg/llm` now retries HTTP 429 on both the chat and the embeddings path.
  - Before returned it at once although `(*APIError).IsRetryable` called it retryable.
  - A `Retry-After` header (delta-seconds or HTTP date) lengthens the wait up to `RetryConfig.MaxDelay` and never beyond it (`RetryableError.RetryAfter`, `pkg/llm/retry.go`, `pkg/llm/errors.go`).
  - The previously unused sentinels are now returned: an exhausted 429 satisfies `errors.Is(err, llm.ErrRateLimited)` and still yields the `*APIError`, a client timeout or context deadline satisfies `llm.ErrTimeout` and `context.DeadlineExceeded`, and a canceled context satisfies `llm.ErrContextCanceled` and `context.Canceled` and is not retried.
  - Callers that relied on a 429 failing fast now wait up to `MaxRetries` backoffs.
  - `docs/user-guide/llm-features.md` gains a "Timeouts and retries" section.
  - Refs #10.

- `storage.MinIOProvider.Open` (`pkg/storage/minio.go`) now fails at `Open` when the object is missing, the credentials are rejected or the context is canceled.
  - minio-go's `GetObject` does not contact the server until the first `Read` or `Stat`, so `Open` could hand back a reader whose first `Read` failed, far from the call site (`cmd/fi-fhir/storage.go`, `pkg/etl/sink/postgres.go`, `pkg/terminology/db/loader.go`).
  - `Open` now calls `Stat` on the returned object (one HEAD request ahead of the GET the first `Read` makes), closes it on failure, reports a missing key as `object not found: s3://bucket/key` (the shape `Stat` already uses) and wraps every other error.
  - New `TestIntegration_StorageProvider_MinIOFailures` (`cmd/fi-fhir/storage_provider_failure_integration_test.go`) pins the failure paths against the real MinIO service in `test:integration`: missing objects (plain and `.gz`), a wrong secret key that must never read as "object absent", a bucket that was never created, and a canceled context.
  - It logs what `Open` returned before asserting, so the behaviour is recorded rather than assumed.
  - Refs #18.

- A failed dead-letter push in the workflow engine is no longer a bare stdout line.
  - `(*Engine).sendToDLQ` (`internal/workflow/engine.go`) now calls the new `Metrics.DLQPushFailed` and emits one `log/slog` warning carrying `route_name`, `action_type`, `error_type` and the bounded error text, never the event.
  - `InMemoryMetrics` counts it as `dlq_push_failed` (snapshot `DLQPushFailed`) and `PrometheusMetrics` exports `fi_fhir_workflow_dlq_push_failures_total`; neither changes the DLQ depth (`internal/workflow/metrics.go`, `internal/workflow/metrics_prometheus.go`).
  - Custom `Metrics` implementations must add the method.
  - Documented in `docs/planning/WORKFLOW-DSL.md` and `dashboards/alerting/README.md`.

- Slice 5.1c-γ: the HL7 official validator ledger (`testdata/fhir/official/findings.ledger.txt`) drops from 157 findings with 28 errors to 116 with 3.
  - Mapper fixes in `pkg/fhir/mapper.go`: the lab `DiagnosticReport.category` is `v2-0074#LAB` (US Core's LaboratorySlice) instead of a code `observation-category` does not define; the lab report's `effectiveDateTime` falls back to the earliest stated observation time; bare source-assigned ids on Location, Organization, Practitioner, PractitionerRole and RelatedPerson are qualified under `urn:fi-fhir:source:<source>` instead of `urn:ietf:rfc:3986`; a `PractitionerRole.code` or `CarePlan.category` the bound code system does not define is carried as text; `Goal.achievementStatus` uses the `terminology.hl7.org` code system.
  - Thirteen errors were test-input defects (a toy OID, NPIs failing the Luhn check, an example-domain URL, a missing prescriber, contact and observation time) and the inputs were corrected.
  - Three errors remain and are left visible: `issued` on the lab report (twice; the event does not carry the report time) and the mapper's default example MRN system (`docs/planning/FHIR-CONFORMANCE-MATRIX.md` §5.2).
  - Identity note: a consumer that matched Location, Organization, Practitioner, PractitionerRole or RelatedPerson resources on `urn:ietf:rfc:3986|<id>` must match on the source system (or on the bare value when the mapper has no source); the durable `fhir` transport delivers none of these resource types, so its conditional-update keys are unchanged.

- The Mapping Studio no longer drops `hl7v2.tolerance.ignored_segments` from a source profile.
  - GraphQL `ToleranceConfig` gains `ignoredSegments: [String!]!` (empty when the profile names none) and `ToleranceConfigInput` an optional `ignoredSegments`; `updateProfile` keeps the stored list when the field is omitted and clears it on an explicit empty list.
  - The Studio carries the list unchanged and in order through load, form edits of other fields, save, the YAML view and the executable session profile.
  - There is no editor control for it yet, and names are still validated when the profile compiles, not on save.

### Security

- Go 1.26.11 in the module, CI and the container build, and `github.com/moby/go-archive` 0.3.0.
  - govulncheck reports GO-2026-6859 as reachable under Go 1.26.10: an HTTP/1 server crash from a `MaxBytesReader` header race in `net/http`; fixed in 1.26.11.
  - trivy flagged `github.com/moby/go-archive` 0.1.0 with CVE-2026-17106 (high); 0.3.0 carries the fix. It is an indirect, test-only dependency of testcontainers-go, as are the `moby/patternmatcher`, `moby/sys` and `logrus` patch moves that follow it.
  - `github.com/docker/docker` v28.5.1 (CVE-2026-41567, CVE-2026-42306) stays: that module path has no fixed release, and it is reached only from the testcontainers integration tests.

- Go 1.26.12 in the module, CI and the container build (`go.mod`, `.gitlab-ci.yml` `GO_VERSION`, `Dockerfile` `GO_IMAGE`), and `golang.org/x/net` 0.64.0.
  - govulncheck reports GO-2026-7037 and GO-2026-7049 (`net/http`) and GO-2026-7039 (`mime/multipart`) under Go 1.26.11; all three are fixed in 1.26.12.
  - GO-2026-7051 and GO-2026-7052 affect both `net/http` in Go 1.26.11 and `golang.org/x/net` 0.62.0; they are fixed in Go 1.26.12 and x/net 0.64.0.
  - x/net 0.64.0 requires `golang.org/x/crypto` 0.60.0, `x/sys` 0.50.0, `x/term` 0.48.0 and `x/text` 0.44.0, so those move with it, as do `x/mod` 0.42.0, `x/sync` 0.25.0 and `x/tools` 0.52.0 through `go get`'s version selection. No other dependency changes.

- UI moves to SvelteKit 3.4, which clears the HIGH GHSA-3r8g-jcqq-3p5j that failed `security:npm-audit-ui`.
  - Moves to SvelteKit 3.4 — Vite 8, vite-plugin-svelte 7, Svelte 5.59, TypeScript 6.0, adapter-static 4, vitest 4.1.
  - Kit config moves from the removed `ui/svelte.config.js` into `ui/vite.config.ts`, `ui/tsconfig.json` extends `$app/tsconfig`, the `cookie` override is dropped because kit 3 ships cookie 2, and `+layout.svelte` and `IDEShell.svelte` read `$app/state` instead of the removed `$app/stores`.

- The UI lockfile moves the transitive development dependency `cross-spawn` from 7.0.6 to 7.1.2 for GHSA-ghv9-86vm-4v8m (critical).
  - `security:npm-audit-ui` began reporting on 2026-12-01.
  - Lockfile only; no manifest or shipped code changes.

## [0.2.2] - 2026-11-08

### Fixed

- Main-branch images are tagged `v<released major.minor>.<pipeline id>` on Harbor (`v0.2.38400`) instead of a fixed `v0.1.<pipeline id>`.
  - Read from the newest `## [x.y.z]` heading in `CHANGELOG.md`.
  - Release tags now land in the same repository and the same Flux semver range, and a `v0.2.2` above every `v0.1.N` would have pinned the cluster to that release until the next one; with the minor tracked, the next main build outranks it again.

- The tag pipeline's release jobs publish where the cluster and the SDK look.
  - `release:docker` and `release:docker-ui` push the scanned images to Harbor as `library/fi-fhir:<tag>` and `library/fi-fhir-ui:<tag>` with crane (they logged in to a GitLab container registry this instance does not have, so every tag pipeline from v0.1.0 to v0.2.1 was red); `release:helm` pushes the chart to `oci://registry.harbor.lan/library/charts` instead of swallowing a failed push to an empty registry URL; `release:binaries` checksums its own binaries (test:wasm's `dist/wasm/` directory broke `sha256sum *`); `release:npm` creates the gitignored `bin/` directories and stamps every package with the tag's version instead of asserting one the cut never bumps.

## [0.2.1] - 2026-11-08

### Fixed

- The tag pipeline's `release:gitlab` job attaches the binaries, the checksums and the Helm chart to the GitLab Release.
  - That `loom release cut` already created instead of creating a second one, which release-cli refuses.
  - A tag pushed without a cut still gets a Release named after the tag.
  - Each asset link is added on its own and a link the Release already has counts as attached, so a retried job passes; the image is pinned to `release-cli:v0.24.0`.

### Security

- Bump `github.com/klauspost/compress` to v1.20.2 and `golang.org/x/net` to v0.62.0.
  - The two findings that failed the v0.2.0 tag pipeline's `security:govulncheck` and `security:trivy-image` gates and left its six release jobs skipped.
  - Bump `github.com/klauspost/compress` to v1.20.2 — GO-2026-6865, a panic on two-block frames reached from the Kafka backend through `kgo.NewClient`.
  - Where: CVE-2026-78661, a denial of service in `x/net/html`.

## [0.2.0] - 2026-11-07

### End-to-end demo guide (2026-09-28)

- **Documentation** — `docs/user-guide/demo-end-to-end.md`: the operator's script for the LAN demo environment (`platform/gitops/k3s/fi-fhir/demo/`: SFTP drop, S3 bucket, single-node Kafka, HAPI "St. Elsewhere" hospital), with a synthetic ADT^A01 batch, the drop recipes, the Connections-page values that reproduce the mounted source digests, and the honest state of ingestion: the deployed API polls as definition `sftp-test-demo`, which nothing outside tests can create yet. Records the two ways to close that (a `lifecycle seed` command mirroring `deployBatchRevision` in the batch proof, or the definition editor).

### Changed

- `fi-fhir serve` reads the telemetry correlation key from `FI_FHIR_TELEMETRY_CORRELATION_KEY` or `FI_FHIR_TELEMETRY_CORRELATION_KEY_FILE` and now requires it.
  - To be the hex or base64 (standard or URL alphabet, padded or not) encoding of at least 32 random bytes.
  - `FI_FHIR_TELEMETRY_CORRELATION_KEY` or `FI_FHIR_TELEMETRY_CORRELATION_KEY_FILE` — exactly one, through the shared serve secret loader.
  - A raw 32-character passphrase is refused at startup with an error that names the format and never echoes the value (`cmd/fi-fhir/serve_tracing.go`, `cmd/fi-fhir/engine_runtime.go`, `cmd/fi-fhir/main.go`, `.env.example`).

- Extend the structured logging proof to require successful TLS webhook delivery and retried Kafka dispatch spans, joined to admission and durable attempts.
  - In `internal/observability/structured_logging_gate_integration_test.go` and `internal/observability/tracing_gate_integration_test.go`; describe both outcomes in `ci/test-structured-logging.yml`.

- CI: `lint:edi` moves from edilint v0.3.0 to v0.5.0 and `lint:edi-fixtures` from v0.1.0 to v0.5.0, the release tagged 2026-11-01.
  - Where: `ci/lint-edi.yml`, `Makefile` `EDILINT_VERSION`; `ci/lint-edi-fixtures.yml`, `Makefile` `EDILINT_FIXTURES_VERSION`.
  - Both jobs' command lines, run locally with the v0.5.0 binary, report the seven-file `testdata/edi` corpus clean (stock rules: `7 files checked, no findings`; the committed `testdata/edi/.edilint.yml`: JUnit `tests="7" failures="0"`), so no finding changes.
  - No job is added, renamed or re-ruled.

- Updated `ui/e2e/operator-bundle.spec.ts` check 3 to use `previewOnSessionStream` alongside `expectPreviewComplete` from `ui/e2e/support.ts`.
  - Preserving stream assertions and timing budgets.

### Removed

- Workflows Inventory no longer offers **Run event**.
  - It called `triggerWorkflow`, which shipped builds refuse (`legacyUnsafeExecution`), so the action could only fail on `serve`.
  - Where: `ui/src/lib/features/workflows/components/WorkflowList.svelte`; `.loom/42` E-5.
  - The Event JSON field, its run result and toasts go with it; "View runs" still opens the monitor.
  - The Problems store's draft liveness (`ui/src/lib/ui/ide/panels/workflowProblemsStore.ts`) no longer reads the never-set "builder opened" flag; the flag, `markWorkflowBuilderOpened`, and its reset hook are retired from `ui/src/lib/features/workflows/workflowStore.ts`, and the `markWorkflowBuilderOpened` tests in `workflowProblemsStore.test.ts` and `BottomPanel.test.ts` are gone.
  - `EventLineagePanel.svelte` gains a component test (`EventLineagePanel.test.ts`: lineage rows, empty state, no network).

- IDE dead affordances: the split-workspace placeholder pane and its Cmd+\ shortcut; the status bar's `activeProfile` / `parserStatus` items, which nothing fed.
  - The `/hl7` Cmd+K re-dispatch to a second palette; the legacy `$lib/ui/{Button,Badge,EmptyState,IconButton,Input,Panel,Select,Tabs,TextArea,Tooltip,FilterChip,ConfidenceBadge,JsonViewer,StatusPill,Skeleton}.svelte` and `$lib/ui/types.ts`; the unmounted `features/collaboration/**` module and `lib/platform/fileClaimsManager.ts`; `features/observability/{LogViewer,MetricsPanel}.svelte`.
  - Its Cmd+\ shortcut — `toggleWorkspaceSplit`, `setWorkspaceSplit`, `splitDocument`, `setSecondaryDocument`.
  - Skeleton}.svelte` and `$lib/ui/types.ts` — no product imports; `ConfirmModal` now renders on `Dialog`.
  - MetricsPanel}.svelte` — the alert source `observabilityStore` and `AlertBadge` stay: the status bar and Home › Alerts use them.
  - Where: `.loom/42` E-4.

### Fixed

- Keep the HL7 editor and results readable as the explorer and session panels change the available space.
  - The split preserves its preferred width, stacks on narrow screens, and opens compact session details in a drawer.
  - The current session name remains visible with both side panels closed, and resizing preserves open export/archive forms.

- Operator deep links (`?receipt=`, `?attempt=`, `?definition=&revision=`) now wait for the capability pre-flight before they apply.
  - A link opened in a fresh bearer tab is held until the `/api/auth/status` probe answers (new `accessProbePending` in `ui/src/lib/graphql/accessCapabilities.ts`).
  - It is then applied once, or it gives way to the forbidden / not-configured pre-flight; it no longer selects a record the page cannot show.
  - An older server that stays `unknown` still applies the link once its probe has answered (`OperatorPage.svelte`).
  - The attempt inspector now links a resubmitted attempt's children ("Resubmitted as") as well as its parent.
  - The attempt type exposes only `parentAttemptId`, so the inspector reads the children from the receipt's trace (`AttemptInspector.svelte`, `resubmitChain.childAttempts`); on a receipt whose trace is at its 100-attempt cap it says so instead of "Not resubmitted".

- Fix shared-runner flakes in `internal/workflow/benchmark_util_test.go` by checking QuickBenchmark's positive finite rate, duration.
  - Event processing while leaving throughput floors to the calibrated benchmark job.

- IDE shell accessibility nits from the E-4 review.
  - `Dialog.svelte` moves focus to its own surface when nothing inside can take it.
  - It also swallows an Escape pressed before focus has entered, so a keypress during the open transition no longer closes the dialog or reaches the page.
  - The close buttons in `Tabs.svelte` are aria-hidden pointer affordances, so the tablist exposes only tabs; closable tabs advertise Delete through `aria-keyshortcuts`.
  - A new `TabItem.description` sets `aria-description`.
  - In `BottomPanel.svelte`, a dimmed Copilot tab gives the reason in its `title` and `aria-description`: "No LLM is configured for this deployment", or the LLM capability warning when the provider is unavailable.

- IDE tabs no longer keep stale capabilities until they are reloaded.
  - `accessCapabilities.ts` gains `refresh()`, which re-reads `/api/auth/status` with the current credential, and `refreshSoon()`, which runs at most one re-read per 2 s.
  - The credential gate (`GraphQLCredentialGate.svelte`) calls `refresh()` once a bearer validates.
  - `graphqlFetch` (`client.ts`) and `describeConnectionFailure` (`connectionsErrors.ts`, which also handles intake refusals) call `refreshSoon()` on a `legacy integration execution is unavailable` refusal.
  - After a rollback of the session flip, intake, connections and Copilot re-derive from the new status.
  - `docs/operations/INTEGRATION-SESSIONS.md` no longer tells operators to reload the tab.

- Telemetry docs now describe the keyed correlation digest.
  - `docs/operations/README.md` § Logging explains the HMAC-SHA256 under `FI_FHIR_TELEMETRY_CORRELATION_KEY`, the unkeyed `sha256:` fallback and its startup WARN, `docs/user-guide/cli-reference.md` lists the key, and `docs/operations/SECURITY.md` gains a "Tracing and correlation" section and a residual-risk entry for the unkeyed digest.

- Require the specific leak assertion in both negative controls in `Makefile`, report captured output for unexpected results.
  - Clarify the sentinel checks in `ci/test-structured-logging.yml`.

- Build: the image build retries `go mod download` up to three times with a 5 s then 10 s backoff instead of failing the whole build.
  - On one transient proxy.golang.org HTTP/2 stream reset, which cost two Mills merge trains and one merge-request pipeline on 2026-11-03.
  - Image build — `Dockerfile`, `build:docker`.
  - Proxy.golang.org HTTP/2 stream reset — `stream error: stream ID N; INTERNAL_ERROR; received from peer`.
  - Modules that finished before the reset stay in the module cache, so a retry only fetches what was cut off; the trace prints the attempt counter so the retry path is visible when it fires.

- CI: `.gitlab-ci.yml` gains a `workflow:` block whose first rule refuses push pipelines on queue-owned `mills-mq/` refs and whose last rule is `when: always`.
  - So every other source behaves as before.
  - Queue-owned `mills-mq/` refs — `$CI_PIPELINE_SOURCE == "push" && $CI_COMMIT_BRANCH =~ /^mills-mq\//`, `when: never`, the rule loom-core carries.
  - The Mills merged-result train adopts any green pipeline on a row's `mills-mq/train-*` ref; on 2026-10-29/30 the first four train rows (!283, !285, !286, !282) were "proven" by push pipelines 35918, 35921, 35971 and 36007 that each ran only `lint:helm`, because that job's last rule is a bare `changes:` and a push that creates a branch makes every `changes:` true, so the `$MILLS_MERGE_QUEUE == "1"` arm from !280 never executed.
  - With the push pipeline refused, the queue's own API pipeline (which carries the variable and runs the gating set) is the only one it can adopt.
  - No job is added, renamed or re-ruled.

- Closing an editor with Delete keeps keyboard focus on the neighboring tab without changing an unrelated active page.
  - Cancelling a draft warning or a failed navigation retains the original tab; closing the final editor returns focus to Home.

- Restore saved editor tabs and record links before writing workspace preferences, including reloads outside Home.
  - Opening the explorer focuses its filter and highlights the current session.
  - Switching intake sessions now loads the selected session's runs and results without replacing edited message text; late responses from the previous session cannot overwrite the new context.
  - Home avoids duplicate entries for sessions already open in a tab.

- Reduce shared-runner flakes in `internal/workflow/exec_action_test.go` by giving the allowed-command test a 30-second exec timeout.
  - And 60-second context deadline while preserving its behavioral checks.

- Prove asynchronous delivery joins admission by durable receipt, lineage.
  - Ledger attempt IDs on a separate OTel trace with matching logs in `internal/observability/{tracing_gate,structured_logging_gate,replicas}_integration_test.go`; document the retry proof in `docs/operations/PRODUCTION-HARDENING.md`.

- Prove default-off serve tracing exports nothing while retaining PHI-safe lineage logs in cmd/fi-fhir/serve_tracing_test.go.
  - Share serve tracing configuration through cmd/fi-fhir/serve_tracing.go and main.go, and reject tracing-enabled deployment defaults in scripts/check-runtime-config.sh.

- The workflow builder no longer turns nested action config into `"[object Object]"` when it loads a version (`yamlToDraft`).
  - Its unsaved-change baseline no longer hides that loss.
  - Opening `/workflows` no longer puts the untouched default draft's errors in the Problems badge.
  - HL7 paths in dash notation with a field repetition (`PID-3[0].1`, used by the event lineage panel) now resolve.
  - The debug panel's mock-data scaffold is gone, and its breakpoint and Play preconditions are disabled controls with reasons instead of toasts.

- Serve spans carry a closed attribute set narrower than the log allowlist — no `source_message_id`, `error` or `reason`.
  - And report anything refused as `dropped_attributes`.
  - The structured-logging proof submits its message under a sentinel `X-Correlation-ID`, requires only its digest (keyed `hmac-sha256:` under `FI_FHIR_TELEMETRY_CORRELATION_KEY`, unkeyed `sha256:` when the key is unset) on the admission span and log line, and `make tracing-negative-control` proves the collector-side scan fails when a `tracingleak` build restores the raw header (2026-10-27 review of !279, W1 and W2).

- Upgrade the OpenTelemetry SDK and core API modules from v1.44.0 to v1.45.0 to address GO-2026-6505.
  - Concerns exporter configuration appearing in verbose internal diagnostic logs.

- Updated Busboy and DOMPurify to patched releases, constrained SvelteKit's cookie dependency to 0.7.2.
  - Backported the proposed braces nesting-depth fix into a documented private fork.
  - The dependency audit passes without suppressing findings; regression tests verify the installed fork and cookie validation.

- Mapping Studio remembers linked sessions and records when returning through editor tabs, the activity bar, or navigation commands.
  - Cmd/Ctrl+K works while typing in inputs and editors, preserves editor content, and returns focus on Escape.
  - Phone-width stage navigation keeps the Commands and Theme controls visible.

- Protect connection forms, profile YAML and managed workflow edits across workspace navigation.
  - Cancelled or failed navigation keeps the active tab and draft; closing asks once before leaving.
  - Track independent editors without clearing other unsaved work, preserve Workflow Design across its internal views, and resume Back/Forward without replacing history.

- The Explorer now opens real source and destination records.
  - Connection, definition, receipt and attempt links stay aligned with the visible record during same-page navigation and browser history.
  - Connection edits and unfinished definition forms survive record browsing; archived and unavailable targets have explicit states.

### Security

- **JavaScript tooling security** — update the SDK to Vitest 4.1.11, refresh
  vulnerable UI/SDK transitive dependencies, and pin patched GraphQL utilities for
  local schema code generation without changing generated API types.
- **Go security baseline** — require Go 1.26.9 in the module, CI, and Docker
  builds and update `golang.org/x/net` to v0.60.0 to address the October 8
  standard-library and HTTP/2 advisories found by the blocking vulnerability gate.

- Bump `github.com/go-jose/go-jose/v4` from v4.1.4 to v4.1.6 to fix CVE-2026-116587.
  - Was failing the `security:trivy-image` job on every merge request pipeline.
  - V4.1.4 to v4.1.6 — `go.mod`, `go.sum`.
  - V4.1.6 to fix CVE-2026-116587 — HIGH, DoS when parsing JWKs containing RSA keys.

- Serve now renders the caller `X-Correlation-ID` on spans and log lines as a keyed `hmac-sha256:<32 hex>` digest under the new…
  - Serve now renders the caller `X-Correlation-ID` on spans and log lines as a keyed `hmac-sha256:<32 hex>` digest under the new `FI_FHIR_TELEMETRY_CORRELATION_KEY` serve secret, instead of a dictionary-reversible unkeyed SHA-256.
  - Unset keeps the `sha256:` digest with a startup WARN; a key under 32 bytes refuses to start.
  - `fi-fhir` runtime property output reports the key only as set or unset (`cmd/fi-fhir/engine_runtime.go`, `cmd/fi-fhir/serve_tracing_correlation.go`, `cmd/fi-fhir/serve_tracing.go`, `cmd/fi-fhir/main.go`, `.env.example`, `docs/operations/PRODUCTION-HARDENING.md`, `docs/operations/PHI-RETENTION.md`).

- Go 1.26.10 in the module, CI and the container build, and DOMPurify 3.4.17 in the UI lockfile (a transitive dependency).
  - On 2026-10-27 govulncheck refused Go 1.26.9 with GO-2026-6809 and trivy flagged DOMPurify 3.4.16 with GHSA-cg2g-xh64-v4q7.
  - DOMPurify 3.4.16 with GHSA-cg2g-xh64-v4q7 — `SAFE_FOR_TEMPLATES` bypass, critical.
  - Where: `crypto/x509` distrusts compromised intermediate certificates; fixed in 1.26.10.
  - Both scans run on every merge request against a moving database, so no merge request could go green without this; it rides the merge-train CI change.

- UI and TypeScript SDK lockfiles.
  - Vite moves to 7.3.7 (UI) and, through Vitest's current 4.x, to the patched 8.x line (SDK) for the launch-editor advisories npm audit started failing on 2026-10-27 and Vite's own GHSA-9jrq-w75r-8gcw and GHSA-rq7h-c2jc-7f22; `security:npm-audit-ui` and `security:npm-audit-sdk` gate on high severity.
  - Started failing on 2026-10-27 — GHSA-r825-w8mm-5pxw arbitrary command execution, GHSA-698v-4r3x-3vcv, GHSA-587h-7wmj-h5pm.
  - Lockfile-only updates (`npm install --package-lock-only`); the remaining low and moderate findings are below the gate.

### Added

- `fi-fhir lifecycle seed` (`cmd/fi-fhir/lifecycle_seed.go`): the supported way to create a batch integration definition in the PostgreSQL lifecycle catalog outside tests. It builds the revision from the mounted batch source revision (`--source`), the profile and workflow refs of one static-registry entry (`--integration`; the batch runner loads those bytes from the static registry, so the seed resolves them with the runtime's own `processor.RevisionResolver` first), and destination revisions (`--destination`), then runs CreateDraft → ValidateConnection → Approve → Publish (`--through deployed` adds Deploy) at the expected snapshot version under `--principal` and `--reason`. `--validate real` lists one object of the input location through the provider `serve` builds from `FI_FHIR_BATCH_*` (codes `SOURCE_REACHABLE`, `HOST_KEY_VERIFIED`, `AUTH_OK`, `INPUT_LISTED`, or `SOURCE_CONNECT_FAILED`/`INPUT_LIST_FAILED`); `--validate skip` records `VALIDATION_SKIPPED`. Re-runs resume from the stored state and refresh stale evidence; different content under the same revision ID is refused, never overwritten; a workflow that delivers to a destination the definition lacks is refused. `--dry-run` prints the revision and refs without a database; `--destination-registry-out` emits the delivery worker's `fi-fhir/destination-registry/v1` document for the definition. Blocking CI proof `test:lifecycle-seed` (`ci/test-lifecycle-seed.yml`, `make lifecycle-seed`): seeded through published, resumed to deployed, and ingested by the batch runtime `serve` builds, against PostgreSQL 16 and an in-process SFTP server. `batch.SourceRevision.SecretBindingNames` is now exported.

- Add blocking runtime configuration checks with `ci/lint-runtime-config.yml`, wired through `.gitlab-ci.yml` and recorded in `ci/job-inventory.txt`.
  - To keep deployment tracing opt-in.

- Add the per-replica runtime heartbeat table in `internal/integration/connection/migrations/0003_runtime_observations.sql`.
  - Storing mounted document digests and heartbeat times for connection catalog observations.

- Per-replica observed runtime status (.loom/39 "Convergence" step 1).
  - Connection ledger migration `0003_runtime_observations.sql` adds `integration_runtime_observations`, an upsert-only heartbeat table keyed by `(tenant_id, replica_id, adapter)`, and raises the connection `SchemaVersion` to 3 (`internal/integration/connection/postgres.go`).
  - Every `serve` replica with the durable database writes one row per adapter and per delivery-registry destination, keyed by `hostname-pid`, on the one-minute health-report timer (`cmd/fi-fhir/serve_observability.go`).
  - GraphQL gains `EngineRuntime.observations` (`stale` once a heartbeat is older than three report intervals) and `ConnectionRuntimeState.observedReplicas` / `totalReplicas` (`internal/api/graphql/schema.graphql`, `ui/src/lib/gen/graphql.ts`).
  - Documented in `docs/operations/CONNECTION-CATALOG.md` § Runtime observations.

- Connection catalog rows and the details pane's Usage tab now say "mounted on n of m" from `ConnectionRuntimeState.observedReplicas` / `totalReplicas`.
  - The connection fragment now selects.
  - Where: `ui/src/lib/graphql/connections.graphql`, regenerated `ui/src/lib/gen/graphql.ts`.
  - `replicaCountText` in `ui/src/lib/features/connections/connectionStatus.ts` builds the wording for both `ConnectionCatalog.svelte` and `ConnectionUsage.svelte`.
  - When the counts are absent or no replica reports a fresh heartbeat, both show "—" instead of "0 of 0".

- GraphQL `ConnectionRuntimeState` gains nullable `revisionId` and `digest`, filled for the MLLP listener.
  - Batch runner and delivery registry and null for the HTTP ingress, which is bound by definition id.
  - Where: `internal/integration/connection/runtime.go`, `internal/api/graphql/schema.graphql`.
  - The `/connections` status reads `revisionId` and falls back to parsing `detail` only when it is null; the Usage tab shows the mounted revision and truncated digest (`ui/src/lib/features/connections/`).
  - The C-2 sample-intake schema comment now points at `docs/operations/PHI-RETENTION.md` instead of listing a partial set of redacted segments.

- Add deterministic edilint v0.5.0 clean 837P and 835 fixtures and envelope defect fixtures in `testdata/edi/`.
  - Corpus and diagnostic tests in `internal/parser/edi/fixtures_test.go`; update the corpus count comment in `ci/lint-edi-fixtures.yml`.

- `serve --help` now documents `FI_FHIR_TRACING_ENABLED`, `FI_FHIR_TRACING_ENDPOINT`, `FI_FHIR_TRACING_SAMPLER`, `FI_FHIR_DELIVERY_LEASE_DURATION`.
  - `FI_FHIR_DELIVERY_POLL_INTERVAL` and `FI_FHIR_DELIVERY_PUBLISH_TIMEOUT`, and the Engine tab allowlist (`serveProperties()`) reports them as plain values with defaults taken from `config.Default().Observability` and `delivery.DefaultConfig()`, so a replica's tracing state is visible.
  - Where: `cmd/fi-fhir/main.go`, `cmd/fi-fhir/engine_runtime.go`, `docs/operations/CONNECTION-CATALOG.md`.

- `FI_FHIR_FHIR_SERVER_URL` is now read as a deprecated alias of `FI_FHIR_FHIR_BASE_URL` when the canonical key is unset.
  - Canonical key is unset — the production manifest sets the alias, which was previously ignored.
  - `serve` logs one WARN naming the canonical key while the alias is set, and refuses to start when both are set to different values; `Config.Validate` reports the same conflict.
  - `serve --help`, `config env` and the Engine tab list the alias.
  - (`pkg/config/config.go`, `cmd/fi-fhir/main.go`, `cmd/fi-fhir/engine_runtime.go`)

- `/api/auth/status` reports `capabilities.terminologyStore`, true when `serve` composed the terminology mapping store.
  - Where: `internal/api/graphql/capabilities.go`, `server.go`, `resolvers/resolver.go`.
  - The Terminology page reads it through `terminologyStoreCapability` (`ui/src/lib/graphql/accessCapabilities.ts`) and, when it is false, renders "not configured on this deployment" before any GraphQL query instead of a "GraphQL request failed" toast (`ui/src/lib/features/terminology/TerminologyPage.svelte`).
  - Documented in `docs/planning/GRAPHQL-API.md` and `docs/operations/CONNECTION-CATALOG.md`.

- CI: every job that runs on a merge-request pipeline also runs when the Mills merge queue mints a proof pipeline (`$MILLS_MERGE_QUEUE == "1"`).
  - On a queue-owned `mills-mq/train-*` ref, so the queue's merged-result merge train can prove the exact tree that lands on `main` without rebasing or writing to the source branch.
  - Where: loom-core `docs/MILLS_MERGE_TRAIN_DESIGN.md`.
  - The arm sits first in `.go-mr-rules` and before every automatic merge-request arm in `.gitlab-ci.yml`, `ci/s5b-chaos-dr.yml`, `ci/test-e2e-legacy.yml`, `ci/test-ui-e2e.yml` and `ci/test-wasm.yml`; the three manual jobs (`test:benchmark`, `test:performance-profile`, `test:performance-report`) are deliberately left out, and jobs that run only on `main` or a tag (image build, deploy, release, mirror) are unchanged.
  - No job is added or renamed.

- Add the [Browser Playground](docs/user-guide/playground.md) guide and the [Mapping Studio (IDE)](docs/user-guide/ide.md) guide.
  - Replaces the January `ui/docs/USER-GUIDE.md` (now a pointer) so the docs site publishes it.
  - [Browser Playground](docs/user-guide/playground.md) guide — what the WebAssembly kernel runs in the tab, the built-in synthetic samples and profiles with their outcomes, the six-global JSON contract and its limits, what needs the IDE instead, and the hosted demo.
  - [Mapping Studio (IDE)](docs/user-guide/ide.md) guide — sign-in, the shell, every route with what it needs and the honest state it shows without it, Copilot.
  - The root README and the user-guide index list Connections, engine properties, sample intake, the playground, and the hosted demo.

- `serve --help` and the `engineRuntime` property allowlist (Engine tab) now cover `FI_FHIR_INTEGRATION_SESSION_ENABLED`.
  - `FI_FHIR_INTEGRATION_SESSION_RETENTION_KEY_FILE`, `FI_FHIR_DELIVERY_IDENTITY_{MODE,REGISTRY_PATH,COMPATIBILITY_SUBJECT,SECRET_DIR}`, `FI_FHIR_BATCH_SFTP_PRIVATE_KEY_PASSPHRASE[_FILE]`, and the `FI_FHIR_CONNECTION_SECRET_*` family.
  - The family is the allowlist's one prefix rule: one row per set member, and each value renders only as `set`/`unset`.
  - The credential paths are secret.
  - (`cmd/fi-fhir/main.go`, `cmd/fi-fhir/engine_runtime.go`, `docs/operations/CONNECTION-CATALOG.md`)

- Deepen the Operator page over data the engine already keeps.
  - Per-deployment lifecycle history with release ids and a Validation badge that shows current or expired evidence and its expiry; a Delivery › Attempts search across receipts with an attempt inspector that pages its own audit trail and renders each record's detail; a trace that shows the resubmit chain, schedule and completion, the outbox lease, the full destination-ledger row and retention tombstones; a received-at window on Messages; opt-in 15 s auto-refresh on Messages and Delivery; a control-plane pre-flight that says "not configured" before a missing role on Operator and Home; per-replica fleet heartbeats on Connections › Engine and Home › Health; and deep links in and out.
  - Evidence and its expiry — new server-evaluated `OperatorDeployment.validationCurrent`; Deploy and Resume say why they are disabled when it is not current, and the lifecycle's "validation required" and "active deployment" refusals now arrive as named errors.
  - Attempts search across receipts — status, destination, receipt, route, recorded-at window, paged.
  - Row and retention tombstones — new `OperatorEvent.purgeAfter`/`purgedAt`.
  - Deep links in — `/operator?receipt=`, `?attempt=`, `?definition=&revision=`.
  - Links in and out — `/connections?connection=`, `/events?receipt=`.

- The browser gate's operator-bundle stack now starts with durable data written by the real admission path.
  - A deployed lifecycle definition, one admission dead-lettered by the delivery worker, and two queued.
  - Where: `ui/e2e/fixture.sh`.

- Definition editor and lifecycle authoring (`.loom/42` E-1).
  - New package `internal/integration/lifecycle/authoring` builds, checks and validates integration definition revisions for both `fi-fhir lifecycle seed` (refactored onto it) and the API; a kill-test proves a definition assembled from compiled connection documents has the same digest and canonical JSON as the seed's for the same inputs.
  - GraphQL gains `integrationDefinitions`, `integrationDefinition`, `integrationRegistryArtifacts`, `validateIntegrationDefinitionDraft`, `createIntegrationDefinitionDraft`, `validateIntegrationDefinition` (REAL for the batch source the replica mounts, STATIC with code `VALIDATION_STATIC`, SKIP with a 16-byte reason), `approveIntegrationDefinition` and `publishIntegrationDefinition`, plus `ConnectionRevision.sourceId`, `destinationClass` and `secretBindingNames`; Secret references are checked with the connection catalog's rules (no key material, no whitespace, bounded count) before an append-only revision is written, and creating an identical revision is idempotent.
  - `/api/auth/status` gains the deployment fact `capabilities.definitionAuthoring` and `missingRoles.definitionAuthoring`; `serve` hosts the validators on its lifecycle catalog and reads `FI_FHIR_LIFECYCLE_VALIDATION_MAX_AGE` (default 300 s).
  - The Studio's `/connections` page gains a Definitions tab (table, Overview/Validation/Release/History, New definition, Validate/Approve/Publish through the reason dialog, a link to Operator to deploy, `?definition=&revision=` deep links).
  - New CI proof `test:definition-authoring`.
  - Documented in `docs/user-guide/connections.md` § Definitions and `docs/operations/CONNECTION-CATALOG.md` § Definition authoring.

- Verification now reads the durable admissions instead of the legacy event store, which `serve` never writes.
  - **Admissions** browses canonical events joined to their receipts, filters by event type, definition, receipt, MSH-10, correlation and recorded-at window, pages by cursor, and links each row to its Operator trace and to Connections; **Statistics** counts receipts, events and delivery attempts over a last-hour / 24-hour / 7-day / custom window with a per-bucket bar series and a "delivered" ratio from attempts; **Retention** shows tombstoned and scheduled events and whether the purge runs.
  - Joined to their receipts — event type, MSH-10, receipt and status, definition and source revisions, retention marks, payload structure but never a value.
  - Where: `/events`, journey stage 5.
  - New GraphQL reads `operatorCanonicalEvents` and `operatorAdmissionStatistics` (role `integration.operator`), processor migration `0006_verification_reads` (two canonical-event indexes; submission ledger version 6), and the PostgreSQL proof `test:verification-reads`.
  - The page pre-flights the control plane and the read role before any query; `/events?receipt=<id>` opens filtered to that receipt.
  - The Live Stream and Patient Timeline tabs are gone, and the page says why.

- Integration Sessions are resumable work in HL7 intake (.loom/42 E-3).
  - `/hl7?session=<id>` reopens a session and shows its newest run, and the page writes that address as soon as it has a session; Home › Recent session rows open it.
  - A session sidebar reads the session back: runs (`sessionRuns`) with each run's diagnostics (`sessionDiagnostics`), **Show in results** (`sessionRun`), the per-run stream (`sessionRunEvents`) while a run is live, publications, simulations, samples and drafts.
  - **Accept fix** records `acceptDiagnosticFix` from the sidebar and from each Warnings row that came from a session diagnostic (WarningList's `onAcceptFix`; session runs now carry `diagnosticId`/`fixAccepted` on their warnings).
  - **Export…** downloads `exportIntegrationBundle` as `fi-fhir-session-<id>-<UTC time>.json` after a required reason, which the API records with the caller on the append-only export row; the file carries no raw sample text and no parsed patient fields (runs keep status, stages, diagnostics, lineage and event envelopes), and raw sample payloads are offered only when the new `capabilities.phiExport` is reported true (`integration.phi.export`), otherwise the dialog names the missing role or says the grant was not reported.
  - **Archive…** takes a session off Recent and asks for no reason, because the mutation records none.

- `/api/auth/status` reports `capabilities.phiExport` and `missingRoles.phiExport`.
  - `integrationSession(id)` answers `null` (instead of "GraphQL request failed") for an id the tenant's store does not hold.

- IDE shell honesty (`.loom/42` E-4).
  - **Journey from evidence**: `ui/src/lib/ui/ide/journeyState.ts` reads each stage's evidence once per shell mount and on every route change — Source Intake = an integration session with a run, Normalization = a published profile, Translation = a mapping or an approved autoroute, Delivery = a workflow with a published version, Verification = an accepted receipt — pre-flighting each read from `/api/auth/status` (not configured, then missing role) so a stage the identity cannot read is `unknown` with the reason in its title and issues no query; a stage is never complete by position.
  - The header stage control, the status bar's `Next:` (the earliest stage whose evidence is missing) and the sidebar's `n/5` badge read it; background reads never toast.
  - **One command palette**: `commandRegistry.ts` (sources with priority, groups, shortcut labels, `when` predicates) behind one `Dialog`-based palette opened by Cmd/Ctrl+K and the header button on every route, including `/hl7`, whose editor commands register into the same registry (the interim `<CommandPalette>` shim was deleted when HL7 intake registered directly, `.loom/42` E-3).
  - **Primitives**: a `Dialog` primitive (focus trap, Escape, labelled and described, focus returned, `dismissible`); `TabItem.badge`, `dirty` and `title`, and `Tabs` `onselect`/`onclose`; `BottomPanel` and `EditorTabs` are `Tabs`.
  - **Unsaved changes**: `ideStore.markDirty(tabId)` / `clearDirty(tabId)` put a dot on the tab and closing it asks first; the source-profile draft marks Profiles.
  - Document titles for `/hl7`, `/profiles` and `/workflows`.
  - e2e checks E4-1..E4-3 in `ui/e2e/shell.spec.ts`.

- Workflow authoring honesty in the IDE (`.loom/42` E-5).
  - The builder validates the draft beside each field with one summary line, and every precondition that used to be a toast after a click (17 of the 33 builder toasts, `.loom/22` B1/B2) is now a disabled Save, Publish, Create or Compare with its reason written next to it; a dialog replaces `window.confirm` for publish and for discarding unsaved changes.
  - Loaded versions keep every key the YAML carried: nested action config and keys the form has no control for are listed as "YAML-only fields" and saved as written, and unsaved-change detection sees them.
  - The inventory renames, re-describes, archives (behind a confirmation) and restores workflow definitions (`updateWorkflowDefinition`, `archiveWorkflowDefinition`) with an Active/Archived/All filter.
  - Verification opens a run's recorded trace (`workflowRunTrace`) in the Trace panel, which names the run and explains a run with no spans.
  - `WarningList` is rebuilt on the primitives and takes an optional `onAcceptFix(diagnosticId)` callback that shows "Accept fix" beside a fix suggestion.
  - The `test:ui-e2e` operator-bundle project gains checks E5-1..E5-3 (`ui/e2e/operator-bundle.workflows.spec.ts`).

- `fi-fhir serve` can export OpenTelemetry spans over OTLP/HTTP.
  - Tracing is opt-in and off by default: `FI_FHIR_TRACING_ENABLED` turns it on, `FI_FHIR_TRACING_ENDPOINT` names the HTTP(S) collector (required when enabled) and `FI_FHIR_TRACING_SAMPLER` sets the root sampling ratio (default `0.1`).
  - Admission, workflow-plan and delivery operations become spans whose attributes are limited to `PermittedSpanAttributes()`, and operation logs carry the trace/span IDs (MR !279; `internal/observability/tracing.go`, `cmd/fi-fhir/serve_tracing.go`, `docs/user-guide/cli-reference.md`).

- Home and the Explorer can search and page through saved sessions, including archived work.
  - Session lists and journey evidence now use bounded metadata queries instead of expanding every session and its runs.

- The IDE has a collapsible left explorer with Build and Operate navigation, filtering, and recent intake sessions.
  - Its desktop and section choices persist; narrow screens use a keyboard-accessible drawer that closes after navigation.

## [0.1.0] - 2026-09-28

### IDE design uplift — a calm, dense, precise Mapping Studio (2026-09-26)

- **Evidence and direction (spec `.loom/37`, MR !232)** — 1440×900 screenshots of every production route showed four navigation layers above the content (the credential strip, a five-stage journey band with a "NEXT UP" card, an H1 hero with subtitle, and numbered stepper pills), marketing copy ("Build the interface from source to destination", "Mission control", "Recommended move"), simulated alerts labelled "Demo data" on the home page, and gradients, glows, pill badges and large cards where records belonged. The direction: neutral dark greys and one accent, 13 px UI type, 28 px controls, 36 px toolbars, tables for records, a page is a toolbar and its content, no simulated data.
- **U-0 (MR !233)** — design tokens rewritten dark-first with the legacy token names kept, a `[data-theme="light"]` set, and primitives in `ui/src/lib/ui/primitives/` (Button, IconButton, Tabs, Badge, Panel, Toolbar, Table/Th/Td/Tr, Field/Input/Select/Textarea, EmptyState, KeyValue, Popover, Icon) on `@lucide/svelte` 1.48.0; a dev-only `/design` gallery and `ui/docs/DESIGN.md`.
- **U-1 (MR !235)** — the shell: a 40 px header with the five-stage `StageControl` (one tab stop, arrow keys), a breadcrumb, Commands and the theme toggle; the status bar carries connection state, the access chip (Trusted network, Cloudflare Access · name, or Bearer, with "Clear access" for bearer sessions only) and "Next"; the signed-in credential strip is gone (the sign-in is still announced to assistive tech) and the bearer entry is a centred dialog; `JourneyProgress`, `DocumentHost` and the editor-less document types are deleted and saved layouts drop them; Home and Operator are named the same in every place; a layout saved on Operator restores (`operator` was missing from the valid views); the document region pads 12 px unless the route renders a `Toolbar`.
- **U-2 (MR !236)** — Home is Recent (open documents and the tenant's integration sessions), Integrations (deployments, behind the same operator pre-flight as `/operator`), Health (backend, GraphQL and the shell poll as table rows) and Alerts; `observabilityStore` has no generators, and `alertSource` (`unconfigured`, `live`, `unavailable`) says why a list is empty; Events and Operator are toolbars over tables with details panes; a slow message-trace answer can no longer overwrite a newer selection; `StreamingUnavailable` keeps its gate contract under a new contract test.
- **U-3 (MR !234)** — HL7 intake is editor-first (the editor takes most of the page) with pipeline chips that show only what a run used, one status line and dense results tables; workflows, profiles and terminology are toolbars over tables with details panes; `AuthoringFlowRail` and `LifecycleTrace` are deleted. Fixed on the way: several reactivity bugs (workflow readiness and publish enablement, terminology and sample bulk selection), a terminology upload that never refreshed the list, Inspector field clicks that did nothing, a failed preview that showed no error while the session engine was on, and editor text overwritten by unrelated sample-list updates.
- **U-4 (MR !237)** — `test:ui-e2e` gains a `visual` project that captures 1440×900 PNGs of every route, the bottom panel and the command palette as job artifacts, and fails if any retired marketing phrase reappears; no golden images are committed.
- **Production** — UI `v0.1.29328` verified from the LAN at 1440×900 on every route, including an HL7 Preview on the session engine.

### IDE repair — honest surfaces, the operator bundle, production streaming (2026-09-25 → 2026-09-26)

- **Root causes (spec `.loom/36`, MRs !223 and !224)** — measured from the LAN against the live deployment, none of them in the trusted-network path: the operator plane was forbidden for every identity because the deployment granted only the transport grant `graphql:operator` and never the service roles `integration.operator`, `integration.delivery.operator` and `integration.deployment.operator` (fixed in platform/gitops MR 805 with no code change; decision "Grant the operator bundle rather than alias the transport grant"); SSE streaming answered 404 because the Integration Session workspace was never enabled in production; the Copilot was gated on an unset loom platform endpoint; the Problems badge counted the diagnostics of the empty default draft; `/api/auth/status` said nothing about roles.
- **R-A (MR !225)** — `/api/auth/status` reports `principal`, `roles`, derived `capabilities` (`operatorRead`, `operatorDelivery`, `operatorDeployment`, `clinicalRead`, `integrationSessions`, `streaming`, `subscriptions`, `llm.configured`) and `missingRoles`, evaluated through the same root-field role table the transport gate uses and checked in tests against the real operator service; the route and the probe share one authenticator, so a bearer presented from the LAN now reports `bearer`; `serve` logs one WARN per configured identity that holds the grant without `integration.operator`; `scripts/check-runtime-config.sh`, `.env.example` and `docker-compose.yaml` require the bundle for the local IDE.
- **R-B (MR !226)** — the IDE reads that contract: the operator page pre-flights on `capabilities.operatorRead` and names the missing roles instead of issuing a query the service will refuse; every streaming surface is keyed per subscription root (`streaming-unavailable` with `data-stream` and `data-reason`), and the four legacy panels (`eventStream`, `workflowEvents`, `debugStepEvent`, Runtime Output) render the honest state and never subscribe, because the SSE allowlist admits only `integrationSessionEvents` and `sessionRunEvents` by design; the session engine runs only when the build flag is on **and** `capabilities.integrationSessions` is true; the Copilot runs on the backend `llmCapability` (`copilot-llm-state`) and the loom platform chrome is hidden unless `PUBLIC_LOOM_ENDPOINT` is set; the Problems badge counts only a live draft; the `/health` poller keeps one request in flight and pauses while the tab is hidden.
- **R-C (MR !228)** — `ui/Dockerfile` builds with `VITE_FI_FHIR_INTEGRATION_SESSION_ENABLED=true` (the API decides at runtime); `INTEGRATION-SESSIONS.md` gains the production section (the one env entry, the database it migrates, verification, rollback) and `RUNBOOK.md` the "Live streaming is unavailable" section; the SSE client keeps each in-stream error's `extensions.code` (`GraphQLStreamError.codes`) and the classifier keys on `FORBIDDEN`, because the server's catalog-safe presenter rewrites every forbidden message to "GraphQL operation forbidden"; `buildOnApiOff.test.ts` proves "build flag on, API sessions off" end to end through the real gate, store, pages and clients with only `fetch` faked.
- **R-D (MR !227)** — blocking `test:ui-e2e`: Playwright (Chromium) against the built UI served by the production nginx template in front of three real `fi-fhir serve` stacks on PostgreSQL 16 (the operator bundle with sessions on; the bundle minus `integration.operator`; sessions off), asserting the status contract, the operator list with no pre-flight and no "forbidden", an `integrationSessionEvents` stream answering 200 `text/event-stream` while Live Stream shows the honest state, the Copilot's LLM state, the absent Problems badge and Platform indicator, and both negative controls; `check-report.mjs` fails the job if any check did not run and pass; `make ui-e2e` mirrors it on the docker host. First CI run: 7/7 in 249 s.
- **Production (platform/gitops MRs 805 and 811)** — every IDE identity (static bearer, trusted network, both Access principals) holds the operator bundle, and `FI_FHIR_INTEGRATION_SESSION_ENABLED=true` on `fi-fhir-api` turned the Integration Session workspace on: the store migrated itself into the durable PostgreSQL already open for the operator control plane; no retention key is mounted, so raw retention stays refused; signed publication stays off. Verified from the LAN: `integrationSessionEvents` answers `200 text/event-stream`, and `eventStream` answers the `FORBIDDEN` event by design.
- **R-E (MR !229, from R-D's finding)** — HL7 intake sends CR-terminated segments on every path (stateless preview, Integration Session run, process/submit) whatever the editor holds: CodeMirror joins lines with LF and pasted files carry LF or CRLF, and the preview kernel's strict validation accepts only CR. The editor text is left as typed; the manual "Normalize newlines" action stays. The built-in sample was never executable — literal `\r` characters for separators, a doubled backslash in the MSH-2 encoding characters, and no EVN segment — and is now a CR-terminated four-segment ADT^A01. `internal/parser/hl7v2` already split segments tolerantly; a table test now pins identical parses across CR, LF and CRLF so that stays true. The strict line-ending gate is deliberately unchanged.
- **Close-out** — this roadmap and changelog, the decision entry, and `ci/test-ui-e2e.yml` now runs when its own definition changes (`test:binary` with it, through the runtime-verification anchor).

### Sprint 7 — FHIR conformance, operator trace, harness truth (2026-09-24 → 2026-09-25)

- **Slice 5.1c-α (MR !216)** — the seven US Core cardinality violations recorded by the structural validator are closed in the mapper: `CareTeam.participant` is projected from the event (no members → no CareTeam), `Coverage.relationship` is `self` or `unknown`, a `DocumentReference` with no attachment is no longer emitted (and `content` can no longer serialise as JSON `null`), `Encounter.identifier.system` is qualified under the deployment-owned `urn:fi-fhir:source:<source>` via the new `USCoreMapper.Source`, `Encounter.type` derives from PV1-2 through the pinned US Core binding (SNOMED CT for inpatient and emergency, HL7 table 0004 otherwise), and vital-sign `effective[x]` is the event timestamp. Missing data becomes US Core's `unknown` data-absent reason, never an invented value. `recordedCardinalityGaps()` is empty; all 25 fixtures validate clean; the negative control still turns red on exactly `patient.json`.
- **Slice 5.1c-β (MR !219)** — the HL7 official validator (`validator_cli.jar` 6.10.4, sha256-pinned, never vendored) runs **offline** in the new blocking `test:fhir-official` job (with `test:fhir-official-capture` emitting the 11 delivered Bundles as artifacts) against R4 4.0.1 and US Core 9.0.0. The validator demands 23 archives, not 2: its own terminology and extensions defaults plus US Core's transitive closure. All 21 additional archives are pinned under `testdata/fhir/packages/` with digests reproduced against the registry; an online run with an empty cache produced the identical package summary and identical findings. Findings (157 over 36 inputs: 28 errors, 86 warnings, 43 information) are held by exact equality in `testdata/fhir/official/findings.ledger.txt`; a new or vanished row fails the build. `make fhir-official` and `make fhir-official-negative-control` mirror the job. Matrix §5 row 2 is ratified in full; `SUPPORTED-1.0.md` states what the evidence establishes.
- **Slice 4.2c (MR !217)** — `OperatorDeliveryAttempt.deliveries: [OperatorDestinationDelivery!]!` projects `integration_destination_deliveries` into the operator control plane: transport, destination revision and class, verified digest, outcome, failure code, HTTP status class, endpoint and served-certificate advisories, completion time, and the `fhir` facts (resource types, entry count, OperationOutcome issue codes). Newest first, tenant-scoped, bounded (5 per attempt on lists, 25 on a single attempt). `operator` reads it through a `DestinationDeliveryReader` seam; `cmd/fi-fhir` applies the existing provenance ledger migrations; no new migration and no new root field, so the transport gate is unchanged. The message trace renders it per attempt and the delivery console exposes it on demand; both show ledger fields only. Day-1 gate proved main exposed nothing from the ledger; inverted at ship.
- **Performance harness (MR !215)** — `scripts/performance-report.sh` set `certified: true` whenever `FI_FHIR_PERF_RUNNER` was `1`, comparing no measurement to any budget. It now requires budget 1's p95/p99 to be met on a runner reporting the `fi-fhir-perf` tag in a non-regression build; the benchmarks report p50/p95/p99; a `-tags perfregress` negative control (test files only) sleeps 300 ms per measured accept and must fail budget 1 (exit 3 otherwise); report schema 2 records `negative_control` and `runner_id`; budget 3 reads `not_measured`. A unit test runs the real script and fails against the old one. **No budget is certified**: runner 8's 11 GiB pod cannot schedule on its pinned node today.
- **CI (MR !218)** — quay.io and Docker Hub withdrew `minio/minio`; `test:integration` and `test:batch-ingestion` now pull both pinned MinIO releases from the internal registry by digest, mirrored byte-for-byte.
- **Close-out** — `events.EventMeta` gains a promoted `Meta()` accessor and `fhirout.mapEvent` sets `USCoreMapper.Source` from it, so the legacy workflow `fhir` action's raw Encounter identifier is qualified under `urn:fi-fhir:source:<source>` exactly as the durable path's `ensureIdentifier` already made it; a typed-nil event still yields the invalid-payload error rather than a panic. Delivered Bundles and the official-validator ledger are unchanged.

### FHIR delivery

- Deliver condition, procedure, immunization, vital sign, medication request, and allergy intolerance events through the shared workflow and durable FHIR projector.
- Honor workflow resource selection and resolve transaction references; unsupported JSON events now fail instead of silently producing only a Patient (issue #20).
- Preserve medication substitution `allowedBoolean: false` in JSON and require live HAPI FHIR read-back in the legacy E2E CI gate.

### Added

- CI job `lint:edi-fixtures` (`ci/lint-edi-fixtures.yml`) runs edilint, pinned to `v0.1.0`, over `testdata/edi/*.edi` against the committed `testdata/edi/.edilint.yml` on every merge request, and publishes `edilint-report.xml` as a JUnit report so envelope defects show up in the MR test panel. It runs beside the existing `lint:edi`, which is unchanged and still checks the same corpus on edilint's stock rules with no config file. `testdata/edi/.edilint.yml` waives EL3009 (duplicate interchange control number): the fixtures are independent interchanges and control-number uniqueness across the corpus is not an invariant the suite maintains. `TestFixtureTrailerCountsMatchTheirTransactionSets` pins every fixture's SE01 against the segments it actually contains in `go test ./internal/parser/edi/...`, without needing the network — the three miscounts edilint originally found were already repaired on `main` in `df45f683`, and nothing until now kept them repaired. `make lint-edi-fixtures` mirrors the job locally at the same pin and config, beside `make lint-edi`, which still mirrors `lint:edi`.
- Kafka, Redis Streams, and Google Cloud Pub/Sub event backends with acknowledgment-aware consumers, workflow queue drivers, `workflow consume`, shared handlers, and an event-sourcing outbox adapter.
- GraphQL callers can be authenticated by the identity Cloudflare Access verified at the edge: with `FI_FHIR_GRAPHQL_ACCESS_TEAM_DOMAIN`, `_AUDIENCE`, and `_PRINCIPALS` set, the runtime verifies the `Cf-Access-Jwt-Assertion` token (or the `CF_Authorization` cookie) against the team domain's keys and exact application audience, and grants each listed email exactly the roles the deployment maps to it. Works beside either bearer mode; an `Authorization` header keeps precedence. `/api/auth/status` reports `authVia: "cloudflare-access"` with the principal, and the IDE's credential gate steps aside for it, so a Google sign-in through Access carries straight into the IDE without a pasted token.
#### Integration Runtime Foundation
- Public `pkg/integration` contracts for content-addressed integration revisions, tenant/actor identity, typed secret references, PHI/raw-retention policy, production/preview requests, and stable processing results
- Golden Path 001 revision fixture with strict decoding, deterministic semantic digest validation, non-serializable raw payload bytes, and preview side-effect invariants
- Immutable Source Profile revision pointers plus exact profile/workflow artifact resolution with domain-separated content digests and single-deployment tenant enforcement
- Required PostgreSQL CI proof that pinned profile/workflow v1 artifacts survive v2 publication, process reconstruction, owner checks, and digest verification
- Internal preview-only `MessageProcessor` that resolves a server-owned integration revision and exact immutable artifacts, then produces deterministic, raw-free ADT A01 events, route plans, diagnostics, and suppressed deliveries
- Strict published-workflow DSL v1 parser and pure CEL route planner with bounded YAML resources, closed action types, safe diagnostics, stable action identity, and no execution-capable dependencies
- Strict executable Source Profile compiler plus one-message HL7v2 validation, standards-correct DTM offsets and precision, source-time precedence, and deterministic event identity
- Blocking PostgreSQL preview-kernel proof that reconstructs fresh stores after v2 publication while preserving byte-identical v1 behavior and exact v2 semantics
- PostgreSQL-only production admission on the same `MessageProcessor` semantics,
  atomically committing the durable receipt, sanitized canonical event, exact
  lineage, initial delivery attempts, and pending transactional outbox rows
- Deterministic tenant-scoped idempotency with explicit-key precedence,
  source/MSH-10/revision derivation, request-fingerprint conflicts, and
  commit-unknown recovery through the first durable result
- Blocking PostgreSQL 16 race gate that injects every transaction-boundary fault,
  restarts all handles, and collapses 64 concurrent submissions to one durable
  admission unit without persisting raw source bytes
- Authenticated, bounded `POST /v1/hl7v2` production ingress with bearer or
  domain-separated HMAC-SHA256 credentials, service-principal attribution,
  server-owned integration/source identity, structured retry semantics, and a
  PHI-free receipt/event/warning/provenance/delivery response
- `make golden-path-001` Compose/CI gate with PostgreSQL 16 migrations, valid
  duplicate and idempotency-conflict probes, real process restart, strict versus
  tolerant profile proof, production/IDE semantic parity, durable cardinality,
  JUnit/JSON/SQL evidence, and raw/credential leakage scans
- One typed `previewIntegrationMessage` adapter backed by a strict server-owned
  integration registry and the canonical `MessageProcessor`, plus a Mapping
  Studio credential gate that keeps the [REDACTED] raw samples in tab memory
- Supported 1.0 target matrix with a pinned Kubernetes 1.36 minor and explicit phase release gates
- Backward-compatible integration deployment policy for connection-validation
  freshness, continuous/cron schedules, health thresholds, and capacity limits
- PostgreSQL versioned integration lifecycle with optimistic commands, auditable
  failed validation, immutable releases/history, pause/resume/retire, health
  projection, and exact revision resolution only while deployed
- Blocking PostgreSQL 16 lifecycle gate covering the full state journey,
  32-caller concurrency, immutable-row rejection, restart reconstruction, and
  raw/secret leakage scans
- Content-addressed UTF-8 MLLP source revisions with bounded framing, timeouts,
  TLS 1.3 mutual authentication, canonical client CIDRs, capacity, and
  application/commit acknowledgement policy
- Optional `serve` MLLP runtime that resolves only the lifecycle catalog's exact
  deployed release and serializes pause/retire authorization inside the durable
  PostgreSQL admission transaction before a positive ACK
- PostgreSQL delivery leases, bounded exponential retry, destination-revision
  circuit state, durable DLQ, append-only audit, and idempotent replay/resubmit
- Optional `serve` Kafka outbox worker with stable attempt keys, sanitized
  canonical-event commands, all-ISR acknowledgement, TLS 1.3, and TLS-required
  SASL credentials
- Authenticated PostgreSQL operator commands for audited `delivery replay` and
  `delivery resubmit`, plus a blocking PostgreSQL 16/Kafka failure-recovery gate
- Content-addressed S3/SFTP batch sources with exact deployed-release binding,
  bounded concatenated-HL7v2 streaming, PostgreSQL leases/checkpoints, and
  deterministic crash-safe durable admission identity
- Optional `serve` batch worker with TLS-protected S3 credentials, mandatory
  SFTP `known_hosts`, symlink rejection, and verified SHA-256-addressed
  archive-before-delete semantics with S3 version IDs and an immutable SFTP
  drop contract plus immediate pre-delete digest verification
- Blocking PostgreSQL 16/MinIO/SSH-SFTP gate covering replica exclusion, lease
  reclaim, the admission/checkpoint kill window, source mutation, host-key
  rejection, archive integrity, exact durable cardinality, and raw-PHI exclusion
- Slice 2.4 evidence: MR `!108` pipeline `19331` passed 35/35, required batch job
  `186259` passed, merge commit `ed32915f` repeated the change on main, and main
  pipeline `19344` passed 38/38 with independent batch job `186476`
- Opt-in PostgreSQL Integration Session workspace with stable create/list/reopen/
  archive routes, redacted samples by default, AES-256-GCM explicit retention,
  append-only artifact revisions, immutable terminal runs, durable accepted
  decisions/exports, and exact profile revision/digest preview provenance
- Required PostgreSQL 16 restart gate that reconstructs the workspace service,
  compares strict/tolerant profile outcomes, and proves no raw-PHI sentinel is
  persisted in session records
- Slice 3.1 evidence: MR `!111` pipeline `19409` passed 37/37, required session
  job `187425` passed, merge commit `15746ccd` repeated the change on main, and
  main pipeline `19424` passed 40/40 with independent session job `187618`
- Feature-gated authenticated GraphQL SSE for Integration Session run/stage/
  diagnostic snapshots while WebSocket remains closed, with a transport-level
  session-subscription allowlist and durable terminal-run reconciliation
- Mapping Studio live server progression, deduplicated Problems diagnostics,
  and canonical HL7 inspector lineage navigation including repeated OBX fields;
  raw retained samples and persisted lineage value previews stay server-side
- Slice 3.2 evidence: MR `!115` pipeline `19464` passed 34/34, required session
  job `187950` and benchmark job `187953` passed, merge commit `36f2bb8c`
  repeated the change on main, and main pipeline `19482` passed 37/37 with
  independent session job `188135`
- Durable Workflow Builder simulation against explicit immutable Integration
  Session runs and one exact append-only workflow revision, with production-pure
  route planning, configuration-free event/route/transform/action traces,
  deterministic prior-run deltas, restart-safe PostgreSQL storage, and no
  browser-supplied event payloads or action execution
- Append-only, versioned Integration Session publication with PHI-minimal
  fixture/expectation manifests, domain-separated digests, detached Ed25519
  signatures, exact session-to-production content verification, trust-root-gated
  approval/deployment through the existing lifecycle catalog, and safe resume
  from an already-published release
- Source Profile review now compares the loaded immutable baseline with the
  edited draft using aligned line diffs and stores a required authenticated
  change summary with each immutable revision
- Integration Session exports now preserve arbitrary artifact content as opaque
  bytes, allowing YAML workflow revisions to round-trip safely alongside JSON
  profiles
- Slice 3.3 evidence: MR `!122` pipeline `19872` passed 37/37 with required
  session job `191685` and benchmark job `191688`, merge commit `d42f7233`
  repeated the change on main, and main pipeline `19878` passed 40/40 with
  independent session job `191786` and benchmark job `191789`
- Blocking PostgreSQL 16/TCP MLLP gate covering pre-commit ACK exclusion,
  concurrent pause serialization, 32 reconnecting duplicates, resume,
  retirement, restart, durable cardinality, and raw-message leakage
- Slice 2.2 evidence: MR `!104` pipeline `19175` passed 33/33, required MLLP job
  `184996` passed, merge commit `6205fa39` repeated the proof in main job
  `185093`, and main pipeline `19193` passed 36/36
- Verified MLLP client-certificate service identity: an optional
  `clients.identities` allowlist in the immutable source revision maps an
  authority-scoped URI SAN and/or SPKI SHA-256 pin to one canonical service
  subject and its grants, resolved per connection immediately after the TLS
  handshake and before any frame is read
- CA-valid MLLP certificates that map to zero or to multiple configured
  identities are closed without an acknowledgement, before artifact loading and
  before any durable record exists
- Mapped MLLP identities flow into the same fail-closed `integration.submit`
  decision as the HTTP ingress, over the exact tenant, integration revision, and
  registry-owned source, so an identity without a recognized submit grant
  authenticates but never admits
- `FI_FHIR_MLLP_REQUIRE_CLIENT_IDENTITY` refuses to start a listener in
  certificate-identity compatibility mode; omitting the identity map preserves
  the existing deployment-fixed principal, server-issued `integration:mllp`
  grant, and exact source-revision digests
- Batch (S3/SFTP) workload identity: an optional `workload` block in the
  immutable source revision names one canonical service subject and its grants,
  and nothing observed on the remote side — object keys, remote metadata, or MSH
  content — can select or influence it
- The batch connector evaluates the shared fail-closed `integration.submit`
  decision before listing, leasing, opening, reading, artifact loading, or any
  durable write, so an ungranted subject leaves no lease or checkpoint state to
  poison a later retry
- `FI_FHIR_BATCH_REQUIRE_WORKLOAD_IDENTITY` refuses to start a batch source in
  compatibility mode; omitting the `workload` block preserves the existing
  deployment-fixed principal, server-issued `integration:batch` grant, and exact
  source-revision digests
- Per-root-field GraphQL transport-gate roles over all 131 schema root fields
  with default-deny, a compile-time exhaustiveness test against the schema the
  server executes, and a `transportgateblanket` build tag that restores the old
  blanket allow as the kill-test's negative control
- `test:transport-gate` CI job and `make transport-gate` /
  `make transport-gate-negative-control`
- FHIR conformance proof (Slice 5.1a): every one of the mapper's 26 `Map*` entry
  points is driven with a representative event and every resource it produces is
  fed back through `ValidateJSON` at `--mode us-core --strict` with zero issues,
  bound to the type by reflection so a new entry point without a row turns it
  red. Generated golden fixtures under `testdata/fhir/mapper/` hold the mapper's
  exact bytes for all 21 checked resource types, plus
  `testdata/fhir/diagnosticreport_uscore_lab.json` in the curated set.
  `make fhir-conformance` and `make fhir-conformance-negative-control`, the
  latter restoring the pre-slice DiagnosticReport accepted set and requiring
  exactly the `MapLabResult` row to fail
- `TestFHIRConformance_DurableEngineProducesNoFHIRResource`: the durable engine
  delivers a Kafka delivery-command envelope at `application/json`, the
  destination transport vocabulary is `{kafka, https}` with no FHIR class, and no
  package under `internal/integration` imports `pkg/fhir`. Executes the kill-test
  `.loom/28-spec-fhir-ig-bulk-smart.md` defined for the moment Slice 4.1c-b
  merged; its answer is that Slice 5.1 remains blocked on a FHIR destination
  class (4.1c-c) that does not yet exist
- `fhir.ParseValidationMode`, `fhir.ValidationModes`, `fhir.ProfileCanonical`,
  and `fhir.USCoreDiagnosticReportLabProfile`

- Add the [Connections guide](docs/user-guide/connections.md) and [Connection catalog operations](docs/operations/CONNECTION-CATALOG.md).
  - Add the [Connections guide](docs/user-guide/connections.md) — define, validate, compile, export or reference, mount in GitOps, see it mounted, sample from a connection, and what is and is not live-reloaded.
  - [Connection catalog operations](docs/operations/CONNECTION-CATALOG.md) — the seventh ledger, tables and their immutability rules, roles and capabilities, error strings, the capture audit, the `engineRuntime` allowlist, the peek secret allow-list, metrics, and CI proofs.

- Add truthful, unauthenticated FHIR R4 `GET /metadata` capability discovery derived from the US Core mapper surface in `pkg/fhir` and `internal/api/graphql`.

- CI job `lint:edi-fixtures` runs edilint pinned to `v0.1.0` over `testdata/edi/*.edi` against the committed `testdata/edi/.edilint.yml` on every merge request.
  - Publishes `edilint-report.xml` as a JUnit report so X12 envelope defects show up in the MR test panel.
  - Where: `ci/lint-edi-fixtures.yml`, wired from `.gitlab-ci.yml` and `ci/job-inventory.txt`.
  - It is added beside the existing `lint:edi` job, which is left exactly as it was and still checks the same corpus on edilint's stock rules with no config file.
  - `testdata/edi/.edilint.yml` waives EL3009 (duplicate interchange control number), because the fixtures are independent interchanges and control-number uniqueness across the corpus is not an invariant the suite maintains.
  - `internal/parser/edi/fixtures_test.go` pins every fixture's SE01 against the segments it actually contains, so `go test ./internal/parser/edi/...` catches a miscounted trailer without needing the network; the three miscounts edilint originally found were repaired on `main` in `df45f683`, and this is the first thing that keeps them repaired.
  - `make lint-edi-fixtures` mirrors the job locally at the same pin and config, beside `make lint-edi`, which still mirrors `lint:edi`.

- Add the connection catalog.
  - Editable source and destination connection drafts that compile, with the existing MLLP, batch, and destination constructors and a new content-addressed HTTP source document, into immutable revisions whose exact bytes `serve` mounts, exposed over GraphQL beside a read-only `engineRuntime` description of what the replica composed, with `/api/auth/status` reporting `connectionsRead`, `connectionsWrite`, `controlPlane`, and `connectionCatalog`.
  - Exposed over GraphQL — `connections`, `connection`, `connectionRevisions`, `connectionRevision`, `createConnection`, `updateConnection`, `archiveConnection`, `compileConnection`, `validateConnectionSpec`.
  - Where: `internal/integration/connection`, the seventh forward-only ledger.

- Add the `/connections` page to the Mapping Studio.
  - Sources and Destinations tables with each connection's honest status, a settings form generated from the kind's spec with server-checked problems on their fields, secret bindings that never show a value, reason-required save, compile and archive, revisions whose Download is the exact `revisionJson`, and an Engine tab that shows what the replica composed at startup with the environment variable behind each property.
  - Each connection's honest status — Draft, Compiled rN, Referenced, Deployed, Mounted here.

- Add sample intake from connections.
  - `peekBatchConnection` lists a compiled batch connection's source and reads the first messages of one object into an Integration Session with no lease, checkpoint, archive, or delete, and `startConnectionCapture` / `cancelConnectionCapture` / `connectionCaptures` arm an admission-time tap on the MLLP listener and HTTP ingress that copies a source's next frames into a session without changing any result, ACK, or receipt — every sample masked by the new capture redactor, every peek and capture an audited row, and both counted by `fi_fhir_connection_capture_messages_total{mode}` and `fi_fhir_connection_capture_tap_errors_total{reason}`.
  - Where: `session.RedactCapturedHL7v2`, the Safe Harbor field table in `docs/operations/PHI-RETENTION.md`.

- Add **From connection…** to the HL7 intake Samples panel (session engine on).
  - A dialog lists this replica's mounted MLLP, HTTP and batch sources and the catalog's source connections with their honest state, arms a stream capture (messages, expiry, reason) whose row polls `connectionCaptures` every 2.5 s while armed and stops when none is, or browses a compiled batch connection's objects and reads one with an audited peek; captured and peeked samples join the tab-memory inbox with their session sample id and provenance, open in the editor from `redactedPayload`, and Preview runs an unchanged one by `sampleId` instead of adding it again.
  - 2.5 s while armed — "2 / 5 captured · expires in 4:12 · Cancel"
  - The entry is absent without the session engine and disabled when the catalog is not configured.

- Add the browser kernel `cmd/fi-fhir-wasm`.
  - The production Source Profile compiler, HL7v2 parser, and conditional FHIR transaction Bundle projection compiled to WebAssembly (2.24 MB gzip), exposed as `fiFhirVersion`, `fiFhirProfiles`, `fiFhirSamples`, `fiFhirPreview`, and `fiFhirValidateProfile` with no filesystem or network access.
  - `internal/integration/processor/workflow_plan.go` is now `!js` so the compile path links without the workflow planner; `TestWASMKernelMatchesSessionRunner` holds the kernel's events and diagnostics byte-identical to the Integration Session runner on the IDE's six demo samples; `make wasm` / `make wasm-smoke` build and smoke-test it; `test:wasm` gates the dependency closure, the 2.5 MiB gzip budget, and the contract; and `.github/workflows/wasm-release.yml` publishes `fi_fhir_<version>_wasm.tar.gz` with `checksums.txt` on `v*` tags of the GitHub mirror.
  - Contract: `cmd/fi-fhir-wasm/README.md`.

- Add the `preview-only` browser e2e stack — the hosted demo's identity — and a spec that walks every IDE route.
  - HL7 Preview of the built-in sample works, and every other route shows its honest state.
  - Hosted demo's identity — `integration:preview` only, principal `fi-fhir-demo-visitor`, no database, no control plane, no sessions, no LLM.
  - Events, Profiles, Terminology, Workflows, HL7's Profile draft and Process now pre-flight the role they need (`clinical:read` or `graphql:operator`) and issue nothing, instead of an error toast and "GraphQL operation forbidden"; the Copilot reads `llm.configured` from `/api/auth/status` instead of probing.
  - Every e2e stack now runs `serve --no-introspection`, as production does.

- `FI_FHIR_GRAPHQL_TRUSTED_CIDRS` refuses a prefix of length 0 at startup unless `FI_FHIR_GRAPHQL_TRUSTED_CIDRS_ALLOW_ANY=true`.
  - Logs a WARN naming the principal and the roles every caller receives; the opt-in is reported by the Engine tab and rejected in OIDC mode.
  - Where: `0.0.0.0/0`, `::/0`.

#### Core Functionality
- HL7v2 message parsing (ADT A01-A04, A08, ORU R01, SIU S12-S15, S26)
- CSV/flatfile parsing with schema inference
- EDI X12 parsing (837P claims, 835 remittance, 270/271 eligibility, 276/277 status)
- Canonical semantic event model (`pkg/events/`)
- Source Profile system for per-interface configuration
#### Workflow Engine
- YAML-based workflow DSL for event routing
- CEL (Common Expression Language) filter conditions
- Transform pipeline (set_field, map_terminology, redact)
- Action types: log, webhook, fhir, database, queue
- Dry-run mode for testing workflows
#### FHIR Integration
- FHIR R4 resource generation (Patient, Encounter, Observation, DiagnosticReport)
- US Core profile mapper
- OAuth2 client credentials flow with token caching
- Automatic 401 retry with token refresh
#### Reliability Features
- Retry with exponential backoff for HTTP actions
- Circuit breaker pattern for failing external services
- Dead letter queue (DLQ) for failed events
- Rate limiting for high-volume event streams
- Event replay from DLQ or recordings
#### Observability
- Prometheus metrics (`workflow_events_processed_total`, etc.)
- OpenTelemetry distributed tracing
- Structured JSON logging with trace correlation
- Grafana dashboard templates
- Prometheus alerting rules
#### CLI
- `parse` - Parse messages (HL7v2, CSV, EDI)
- `workflow run` - Process events through workflow
- `workflow validate` - Validate workflow configuration
- `config show/validate/env/init` - Configuration management
- `version` - Version information
#### Deployment
- Multi-stage Dockerfile with distroless base
- Docker Compose for local development
- Kubernetes manifests with Kustomize overlays
- Helm chart with full templating
- GitLab CI/CD pipeline (lint, test, security, build, release)
#### SDK
- TypeScript SDK with CLI wrapper
- Type definitions for events and workflow
#### Validation
- NPI (National Provider Identifier) validation with Luhn check
- MBI (Medicare Beneficiary Identifier) validation
- SSN format validation
- DEA number validation

### Changed

- The decision journal is one file per entry under `.loom/decisions/` (`make decisions-new TITLE=...`, `make decisions`), and `.loom/40-decisions.md` is a pointer page, mirroring the August worklog split. `scripts/decisions.sh check` runs in `lint:docs` and rejects a dated entry appended to the pointer page or a second heading in an entry file. The single append-only journal had re-conflicted every open Sprint 5 merge request on each sibling merge.
- `build:docker` and `build:docker-ui` pass `--network=host` to `docker build`. Inside the Docker-in-Docker service the default per-build bridge network intermittently blackholed Alpine package fetches (`RUN apk ...` hung until the one-hour job timeout four times on 2026-09-02, while image pulls through the daemon and the same build on another runner slot succeeded); host networking routes RUN steps through the daemon's own egress.
- `test:benchmark` is non-blocking on merge-request pipelines (`allow_failure: true` on the manual rule). It stays manual so it can be played for performance-sensitive changes, and stays blocking on tags and the default branch. Previously the unplayed manual job held every Go-touching MR pipeline at status `manual`, so merge-when-pipeline-succeeds never fired and MRs could not merge without a human playing the job.
- Batch receipt provenance no longer trusts remote object modification time. The
  authoritative `received_at` is now the server-owned custody timestamp recorded
  when an exact object version is first durably admitted, stable across lease
  reclaim, worker restart, and checkpoint resume
- Batch content provenance is now a SHA-256 digest computed over the exact bytes
  streamed during admission, resumed across checkpoints from marshaled hash state
  and cross-checked against a full re-read before archive; a disagreement
  quarantines the object with `DIGEST_MISMATCH` instead of archiving it
- S3 batch objects now pin the entity tag alongside the exact version ID and
  re-verify both at every read, archive, and delete
- `integration_batch_objects.object_modified_at` is renamed
  `remote_modified_at_advisory` and joined by `object_version`, `object_etag`,
  and `digest_state` (migration `0002_batch_provenance`). The provenance CHECK is
  `NOT VALID` so rows admitted before this revision stay visibly distinguishable
  rather than being given invented provenance
- Operator control-plane GraphQL API over the existing durable delivery and
  lifecycle records: tenant-scoped, keyset-paginated browsing of receipts,
  canonical events, receipt-to-delivery lineage, delivery attempts, dead
  letters, destination circuits, delivery audit, and deployment inventory
- Policy-aware semantic payload rendering that returns a canonical event's
  field coordinates, JSON kinds, and repetition flags while never returning a
  stored value, a value length, or a caller-influenced map key
- Reason-required, role-gated, idempotent operator mutations for delivery
  replay, resubmit, and dead-letter discard, plus lifecycle pause, resume,
  retire, and deploy with expected-version optimistic concurrency, all
  delegating to the existing operation ledger and append-only audit trail
- Durable `discard` recovery decision with a dead-letter resolution column, so a
  closed dead letter records whether it was replayed, resubmitted, or abandoned
- Blocking PostgreSQL 16 operator gate that completes the failure/replay and
  operator-audit golden journeys over the real GraphQL handler with a verified
  OIDC operator identity, proves duplicate control actions do not double-execute,
  proves unprivileged and cross-tenant callers reach no data and change no state,
  and proves a planted raw-PHI sentinel never leaves the process
- Operator control-plane workspace at `/operator` in the IDE: durable message
  browser with server-owned filters and cursor paging, receipt-to-delivery trace
  drill-down, dead-letter and destination-circuit console, and deployment
  controls, with one reason-required dialog fronting every mutating action
- Operator actions the engine would refuse are disabled with an explanatory
  reason instead of failing after the click, and optimistic-concurrency
  conflicts reload the durable record and ask the operator to re-decide rather
  than retrying silently
#### Format Adapters
- CDA/CCDA clinical document parser with namespace-aware XML handling (`internal/parser/cda/`)
- CDA section handlers for structured data extraction (`internal/parser/cda/sections/`)
- CDA-to-canonical event mapper (`internal/parser/cda/mapper.go`)
- FHIR R4 resource parser for inbound FHIR ingestion (`internal/parser/fhir/`)
- HL7v2 MDM messages (T01–T11) — Medical Document Management with TXA/OBX support
- HL7v2 DFT messages (P03, P11) — Detail Financial Transactions with FT1/DG1/PR1/IN1
- HL7v2 VXU immunization messages
- HL7v2 RDE pharmacy messages
- EDI X12 270/271 eligibility inquiry and response transactions
- EDI X12 276/277 claim status inquiry and response transactions
- EDI companion guide framework with built-in payer guides (`internal/parser/edi/companion/`)
- Built-in companion guides: Medicare, BlueCross, United Healthcare (`companion/builtin/`)
- Companion guide validator and path-based field resolution
#### Event Sourcing / CQRS
- Event store interface with append-only semantics (`pkg/eventsourcing/store.go`)
- In-memory event store for testing (`pkg/eventsourcing/memory_store.go`)
- PostgreSQL event store for production (`pkg/eventsourcing/postgres_store.go`)
- Projection framework with checkpointing (`pkg/eventsourcing/projection.go`)
- Snapshot store interface with memory and PostgreSQL implementations
- Healthcare projections: patient timeline, event statistics, active encounters (`pkg/eventsourcing/projections/`)
- Event replay tooling with ProjectionRebuilder (progress, dry-run, snapshot-aware)
- Time range queries for point-in-time recovery (`pkg/eventsourcing/time_range.go`)
- Event archival and HIPAA-aware retention policies (`pkg/eventsourcing/archive.go`)
- Event stream compaction with aggregate snapshots (`pkg/eventsourcing/compaction.go`)
- Saga orchestration for multi-step transactions with compensation (`pkg/eventsourcing/saga.go`)
- Outbox pattern for reliable event publishing (`pkg/eventsourcing/outbox.go`)
- CLI commands: `eventstore init|stats|streams|read|append`, `projection list|status|run|rebuild`
#### FHIR Resources
- US Core Patient, Encounter, Observation, DiagnosticReport (enhanced)
- US Core Condition, Procedure, Immunization, MedicationRequest
- US Core AllergyIntolerance, CarePlan, Goal, CareTeam, ServiceRequest
- US Core DocumentReference, DiagnosticReport (clinical notes), Provenance
- US Core Location, Organization, Practitioner, PractitionerRole, RelatedPerson
- Observation (Vital Signs) with 8 specific US Core profiles
- Da Vinci PAS Claim resource (837P → FHIR)
- PDex ExplanationOfBenefit resource (835 → FHIR)
- CoverageEligibilityResponse resource (271 → FHIR)
- FHIR Coverage resource (US Core)
- FHIR resource validation with configurable failure policy (warn vs error per profile)
- FHIR validation golden fixtures for high-volume resources
#### GraphQL API
- GraphQL schema with queries, mutations, and subscriptions (`internal/api/graphql/schema.graphql`)
- GraphQL schema retains legacy query, mutation, and subscription types; the
  deployed preview-role configuration authorizes only authenticated POST
  health/preview and leaves WebSocket unmounted
- Resolver implementations: event queries, workflow triggers, FHIR subscription CRUD
- Batch event submission endpoint (`submitBatch` mutation with parallel/sequential modes)
- DataLoaders for N+1 query prevention (`internal/api/graphql/dataloaders/`)
- Projection resolvers wired to event sourcing service layer
- GraphQL codegen with gqlgen and CI validation (`lint:gqlgen`)
#### Terminology System
- LOINC file loader with panel expansion (`pkg/terminology/loinc.go`)
- ICD-10-CM loader with ETL pipeline integration (`pkg/terminology/db/icd10.go`)
- RxNorm loader and cross-walk queries (`pkg/terminology/db/rxnorm.go`)
- UMLS API integration with rate limiting, caching, ticket auth (`pkg/terminology/umls.go`)
- Cross-walk queries: ICD-10 ↔ SNOMED, RxNorm ↔ NDC
- Fuzzy terminology matching with confidence scoring (`pkg/terminology/fuzzy.go`)
- Terminology version pinning and registry/index (`fi-fhir terminology status|use`)
- Version-aware validation modes: pass / warn / error
- Semantic search engine (`pkg/terminology/semantic/`)
- Suggestion engine with feedback loop (`pkg/terminology/suggest/`)
- Full-text terminology indexing (`pkg/terminology/index/`)
- Mapping file upload pipeline (`pkg/terminology/upload/`)
- Automatic terminology routing engine (`internal/terminology/autoroute/`)
- Temporal workflow activities for terminology operations (`internal/terminology/workflow/`)
#### LLM Features
- Multi-provider LLM client with retry and rate limiting (`pkg/llm/`)
- Embedding generation for semantic search (`pkg/llm/embeddings.go`)
- Natural language explanation generation (`internal/llm/explain/`)
- Structured data extraction from documents (`internal/llm/extract/`)
- Data quality analysis with scoring (`internal/llm/quality/`)
- CEL-based copilot actions (`pkg/llm/copilot/`)
- LLM-integrated workflow actions (`internal/workflow/actions_llm.go`)
#### Patient Matching
- Deterministic matching rules: SSN, MBI, MRN exact match (`pkg/matching/deterministic.go`)
- Probabilistic scoring: Jaro-Winkler, Soundex, Levenshtein (`pkg/matching/similarity.go`)
- Combined matcher with configurable thresholds (`pkg/matching/matcher.go`)
- Master Patient Index (MPI) interface with in-memory implementation (`pkg/matching/mpi.go`)
- Batch matching with blocking keys for performance
#### UI / Mapping Studio
- SvelteKit 5 frontend with feature-based architecture (`ui/src/`)
- HL7 Inspector with segment/field viewer (`ui/src/lib/features/hl7/`)
- Profile Selector and Profile Draft Panel
- Sample Inbox for test message management
- Terminology Editor with mapping browser and uploader
- Autoroute Resolver and Pending Review List
- Workflow Builder with visual route/action/transform editors
- Workflow Monitor and Dry Run Panel
- Event Stream Panel for real-time event viewing
- System Status Panel
- LLM Extraction Panel
- Generate-from-description (natural language → workflow)
- Reusable UI component library: Badge, Button, Toast, Tooltip, Tabs, etc.
- Authenticated GraphQL HTTP preview client; subscription consumers fail locally
  while production WebSocket transport is disabled
- OpenAPI-generated type-safe API client
#### Source Profiles
- `fi-fhir profile infer` — generate profile skeleton from sample messages
- `fi-fhir profile lint` — schema validation + opinionated warnings
- Vendor profile templates: Epic, Cerner, Meditech, Allscripts
- Template selection guide and feed-specific fork workflow
- Inference fixtures and golden outputs
#### Workflow Engine
- Email action (SMTP/SES; templated subject/body; retries + circuit breaker)
- File action (templated paths; atomic writes; rotation/retention)
- Exec action (allowlist + timeouts for custom scripts)
- LLM action for AI-powered workflow steps
- Event replay and simulation tooling (`internal/workflow/replay.go`, `simulation.go`)
- Performance benchmarking (`internal/workflow/benchmark_test.go`)
- Load testing utilities (`internal/workflow/loadtest.go`)
#### ETL Pipeline
- Source/sink framework with provider abstraction (`pkg/etl/source/`, `pkg/etl/sink/`)
- CLI commands: `etl fetch`, `etl load`, `etl validate`
- Storage provider abstraction (file, S3, MinIO) (`pkg/storage/`)
#### Observability
- Prometheus metrics adapter (`internal/workflow/metrics_prometheus.go`)
- OpenTelemetry distributed tracing adapter (`internal/workflow/tracing_otel.go`)
- Structured JSON logging with trace correlation (trace_id, span_id)
- Grafana dashboard templates (`dashboards/grafana/`)
- Prometheus alerting rules: standalone + Kubernetes PrometheusRule CRD (`dashboards/alerting/`)
- Health check endpoints: /health, /ready (`internal/workflow/health.go`)
- Log correlation with trace IDs (`internal/workflow/logging.go`)
#### Reliability
- Retry with exponential backoff for HTTP actions (`internal/workflow/retry.go`)
- Circuit breaker pattern for failing external services (`internal/workflow/circuit_breaker.go`)
- Dead letter queue for failed events (`internal/workflow/dlq.go`)
- Rate limiting (token bucket) for high-volume streams (`internal/workflow/ratelimit.go`)
- Configuration validation (`internal/workflow/validate.go`)
#### Testing
- End-to-end test framework with Docker Compose integration (`test/e2e/`)
- PostgreSQL integration tests with testcontainers
- CLI offline stubs + live tests (`-tags=live`)
- Performance benchmarks for workflow engine
- Load testing runner with event generators
- FHIR validation golden fixtures
#### Deployment
- Multi-stage Dockerfile with distroless base (enhanced)
- Kubernetes manifests with Kustomize overlays
- Helm chart with full templating: HPA, PDB, ServiceMonitor (`deploy/helm/fi-fhir/`)
- GitLab CI/CD pipeline with blocking lint, test, benchmark, security, build,
  image-scan, and API/UI publish gates
- Harbor container registry integration with automated pushes
- UI Docker image with Nginx serving
- Coordinated Kubernetes rollout of matching API/UI images behind suspended
  Flux automation, with live auth, origin, containment, provenance, and
  PHI-leakage probes before a reviewed automation resume
- Cross-platform release binaries (linux/darwin/windows × amd64/arm64)
- Helm OCI + npm registry publishing on tags
#### SDK
- TypeScript SDK with CLI wrapper (`sdk/typescript/`)
- Type definitions for events, workflow, and profiles
- Platform-specific optional dependency packaging (darwin/linux/windows)
- npm publish pipeline in CI
#### Documentation
- OpenAPI 3.1 specification for REST API (`api/openapi.yaml`)
- Production hardening guide for HIPAA compliance (`docs/operations/PRODUCTION-HARDENING.md`)
- Operations runbook with troubleshooting procedures (`docs/operations/RUNBOOK.md`)
- User guide: getting started, core concepts, CLI reference, playground tutorial
- Developer guide: architecture, setup, testing, adding parsers
- Mermaid architecture diagrams (overview, parsing phases, CLI flow, UI mapping)
- Planning documents for all major features (14 design docs)
- Component status matrix (`docs/STATUS.md`)
- Documentation conventions (`docs/DOCUMENTATION-CONVENTIONS.md`)
- CI `test:integration` promoted from `allow_failure: true` to a blocking merge
  gate (24/24 green on `main`, pipelines 18521..22333). It now protects the
  terminology DB store and the Lane C1 autoroute expiry-sweep kill-test on every
  merge request.
- CI `lint:docs` promoted to a blocking merge gate (33/33 green on `main`). Run
  `make docs-validate` before pushing.
- CI `test:docs-status` deliberately remains advisory; promotion criteria are
  documented inline in `.gitlab-ci.yml` and in `.loom/40-decisions.md`.

### Fixed

- The X12 fixtures declare the segment count they actually contain.
  `271_rejected.edi` said 13 where it had 12, `271_response.edi` said 23 where it
  had 22, and `277_denied.edi` said 18 where it had 19 — trailers a receiving
  trading partner rejects, repaired in the corpus by `df45f683` and never
  recorded here. The parser recomputes `SegmentCount` from the segments it
  reads and never compares it with the declared SE01, so nothing caught the
  drift; `TestFixtureTrailerCountsMatchTheirTransactionSets` and the
  `lint:edi-fixtures` CI job now both do.
- `workflow validate`, `workflow run`, and `workflow dry-run` reject invalid CEL,
  transform, and built-in action configuration before reading events. Validation
  diagnostics include severity, code, and path; warnings remain non-blocking (#21).
- FHIR validation no longer fails open on the mode string. `ValidationOptions.Mode`
  was compared byte-exactly against `us-core`, so any other value — including
  `US-Core`, `uscore`, and `""` — silently disabled both the required-element and
  the profile-presence checks and reported a non-conformant resource as clean;
  `fi-fhir fhir validate --mode US-Core` printed "FHIR validation passed" and
  exited 0 on bytes that `--mode us-core` rejects. The mode is now a closed,
  case-insensitive, whitespace-trimmed set (`none`, `us-core`) and anything
  outside it is `ErrUnknownValidationMode`. **Breaking for callers that relied on
  an unrecognised or empty mode meaning "validate structurally"** — pass `none`
  explicitly. The CLI rejects the flag before reading input
- The shipped FHIR validator no longer rejects the shipped FHIR mapper's own
  output. `MapLabResult` stamps `us-core-diagnosticreport-lab` (correct: US Core
  defines separate `-lab` and `-note` DiagnosticReport profiles and this package
  produces both), but `-lab` was a bare literal that was never declared as a
  constant and the checker accepted only `-note`
- A version-pinned profile canonical (`…/us-core-patient|9.0.0`) no longer fails
  the profile-presence check. Policy: the mapper asserts bare canonicals, the
  checker accepts either form
- `Patient.MRN` is no longer dropped. The mapper read identifiers only from
  `Patient.Identifiers`, so an MRN-only patient produced zero identifiers and a
  hard `Patient.identifier is required (US Core)` error. It is backfilled as an
  `MR`-typed identifier, value-deduplicated against identifiers already present
- `DiagnosticReport.code.coding` no longer repeats a `(system, code)` pair when a
  parser populates both `LabTest.LOINCCode` and `LabTest.Code.Coding`
- CI `test:integration` MinIO service container never started: `minio/minio`
  ships `CMD ["minio"]`, which prints usage and exits, so the service never
  listened on `minio:9000`. `setupTestInfra()` responded with `t.Skipf`, silently
  skipping **30 integration tests** (event store, projections, terminology
  init/status, storage, mapping-decision CLI) behind a green job. The service now
  runs `server /data`. Verified by coverage delta: 73.2% degraded vs 75.9% live.
- `TestIntegration_TerminologyMappingDecisionCLI` asserted an untruncated
  23-character source code appeared in a decisions-table column rendered through
  `truncate(decision.SourceCode, 12)`. The fixture now fits the column width.
- README action templates now use the JSON key paths the workflow engine
  actually evaluates (`{{.patient.family_name}}`), replacing Go struct field
  paths (`{{.Patient.Name.Family}}`) that silently rendered `<no value>`.
- README dry-run example now calls the `fi-fhir workflow dry-run` subcommand;
  `fi-fhir workflow run` has no `--dry-run` flag.
- README Prometheus metric names corrected to the emitted `fi_fhir_workflow_*`
  namespace, replacing names that matched no registered metric.
- README project structure, format tables, semantic event names, and Helm
  install flag corrected against the current code.
- README FHIR output bullet corrected from a four-resource description
  (Patient, Encounter, Observation, DiagnosticReport) to the 26 exported
  `Map*` methods on the US Core R4 mapper in `pkg/fhir/mapper.go`. README
  Observability bullet no longer claims OpenTelemetry tracing is shipped; it
  is scaffolded at the workflow layer but not wired into `serve` (see the
  Tracing section).
- Mermaid diagram sources regenerated to reflect the integration engine,
  deployment lifecycle, and IDE journey added in phases 1 through 3.
- Concurrent durable receipt insertion now arbitrates both the deterministic
  receipt primary key and tenant/idempotency key before the authoritative stored-
  result lookup and request-fingerprint validation, preventing valid duplicate
  callers from surfacing a primary-key error.
- Runtime verification CI now requires the fi-fhir binary for UI, TypeScript
  SDK, and smoke consumers; waits for the configured server port; runs the
  complete SvelteKit/Vitest suite; aggregates every smoke assertion safely
  under strict shell mode; and proves the production handler rejects GraphQL
  WebSocket upgrades and legacy routes. npm 10.9.3 is the canonical UI package
  manager and the stale pnpm lock has been removed.
- Workflow benchmarks now replace terminal log actions with a benchmark-only
  no-op handler, parse `events/sec`, and fail when a thresholded result is
  missing; benchmark test failures now propagate through the artifact-capture
  step, and shared-x86 latency ceilings are calibrated from default-branch
  evidence so the gate measures engine performance instead of console I/O or
  silently skipped records. The calibrated benchmark job is now blocking.

- Prevent admitted MLLP messages from exhausting their processing timeout while queued, and report the ERR-3 diagnostic in concurrent duplicate ACK failures.
  - Where: `internal/integration/mllp/service.go`, `internal/integration/mllp/service_test.go`, `internal/integration/mllp/server_integration_test.go`.

### Security

- Add the `clinical:read` GraphQL transport role for the ten PHI-reading event, patient, and projection queries while preserving the `graphql:operator` compatibility grant.
- UI image runs `apk upgrade` in the nginx stage so libssl3/libcrypto3 carry the fix for CVE-2026-14456 (HIGH, `security:trivy-ui-image`). `npm audit fix` in `ui/` moved browserslist past GHSA-c83g-rgw3-j3cx / GHSA-73wf-gq98-2v4g and postcss-selector-parser past GHSA-w9m9-85wc-3x92 (`security:npm-audit-ui` high gate); three low-severity `cookie` advisories remain behind the SvelteKit major and are below the gate.
- golang.org/x/crypto bumped v0.53.0 → v0.55.0 for CVE-2026-56854 (x/crypto/ssh authentication bypass via unenforced source-address restrictions; used by the SFTP batch provider). Pulled x/mod, x/net, x/sync, x/sys, x/text and x/tools forward one minor each via `go mod tidy`. Surfaced by `security:trivy` on the first MR pipeline after the advisory published.
- golang.org/x/crypto bumped v0.53.0 → v0.55.0 for CVE-2026-56854 (x/crypto/ssh authentication bypass via unenforced source-address restrictions; used by the SFTP batch provider). Pulled x/mod, x/net, x/sync, x/sys, x/text and x/tools forward one minor each via `go mod tidy`. Surfaced by `security:trivy` on the first MR pipeline after the advisory published. Same MR: google.golang.org/grpc v1.82.1 → v1.83.1 for CVE-2026-84304 (HIGH), surfaced by `security:trivy-image` on the built binary.
- GraphQL now fails startup closed without a deployment tenant, principal,
  preview role, exact HTTP origins, one canonical [REDACTED], and a matching
  immutable integration registry. HTTP accepts only bounded JSON POST requests;
  WebSocket transport is unmounted and UI subscription consumers fail locally.
- GraphQL rejects duplicate, case-aliased, malformed, wrongly typed, or trailing
  JSON before gqlgen and presents catalog-safe errors without reflecting raw
  request/query content. nginx and Kubernetes ingress stream bounded request
  bodies without proxy temp-file buffering.
- The `integration:preview` role can invoke only `health` and
  `previewIntegrationMessage`. Legacy submit, batch, workflow-trigger, parse,
  session execution/raw retention, export, and live-parse paths are unavailable
  by default. Profile-YAML and unauthenticated generic-ingest HTTP bypasses are
  no longer mounted by `serve`; canonical UI and cluster proxies expose no
  legacy `/api` fallback.
- The GraphQL transport gate no longer allows every operation to any
  `graphql:operator` holder. It enumerates all 131 root fields and refuses any
  it has no role for. The sixteen operator control-plane fields require the same
  roles as the service behind them — `integration.operator` for the nine reads,
  plus `integration.delivery.operator` for replay/resubmit/discard and
  `integration.deployment.operator` for pause/resume/retire/deploy — so a
  control-plane operator can be issued a token that reaches nothing else.
  `graphql:operator` is retained as a named, deprecated compatibility grant that
  expands to the full set, so every existing operator token is unaffected; the
  remaining 115 root fields are still reachable only through it and each carries
  a `TODO` naming the slice that should narrow it. `serve` prints the mapping's
  shape at startup. `integration:preview` and the SSE stream-context allowlist
  are unchanged, and every service-layer authorization check is unchanged: this
  is defence in depth, not a relocation.
- Mapping Studio preview now compiles its public registry alias through the
  Vite environment namespace, validates complete tenant/provenance/correlation
  lineage, keeps raw samples and filename-derived labels in tab memory, and
  purges their two legacy localStorage keys during startup.
- Security evidence is now enforced: govulncheck, high-confidence/high-severity
  gosec, Trivy filesystem critical/secret checks, UI and TypeScript SDK npm
  audits, pinned go-licenses policy checks, and both runtime image scans are
  required merge-request jobs with their reports retained as artifacts.
- Refreshed the UI dependency lock within declared ranges, pinned the patched
  same-major Lodash resolution required by the current GraphQL Codegen
  toolchain, moved the UI to the compatible Vite 7/Svelte plugin 6 pair, and
  upgraded the TypeScript SDK to Vitest 4.1.10; both frozen npm 10.9.3 trees now
  contain no HIGH or CRITICAL audit findings.
- Replaced the mutable full nginx UI runtime base with a digest-pinned nginx
  Alpine slim image that removes the four vulnerable unused packages; backend
  and UI images are now built and scanned before merge and reject every
  CRITICAL plus every fixed HIGH finding. Main deploys wait for those scans,
  and tagged releases retag the exact scanned artifacts instead of rebuilding
  mutable inputs. The backend Docker context now excludes UI dependencies and
  local build/tool scratch data.
- Upgraded the Go build/runtime baseline to 1.26.5 and the Go-1.26-compatible
  golangci-lint baseline to 2.12.2; govulncheck and gosec versions are now pinned.
- Event-store and database workflow actions now reject configuration-controlled
  SQL identifiers outside lowercase PostgreSQL identifiers (`[a-z_][a-z0-9_]*`,
  maximum 63 characters) and quote identifiers at direct query boundaries.
- Public PostgreSQL event, checkpoint, projection-snapshot, and stream-snapshot
  stores now quote raw unqualified table and derived index names internally;
  embedded NUL bytes and names over PostgreSQL's 63-byte limit receive a
  deterministic hash suffix.
- Non-root container execution
- Read-only root filesystem
- Secret provider interface (env, file, Vault, AWS SSM, K8s secrets)
- TLS 1.3 support
- Pod security standards (restricted)
- Network policy templates
- govulncheck + gosec in CI pipeline
- Trivy filesystem and image scanning
- Required npm audits for UI and TypeScript SDK dependencies
- Required pinned license compliance checking (go-licenses)

- Close SEC-2026-09-27-1: the workflow debugger (`startDebugSession`) no longer executes actions from caller-supplied YAML.
  - Every action is a recording no-op unless named in `FI_FHIR_WORKFLOW_DEBUG_ACTIONS`, and `exec` never runs there; each paused action step carries `action.stubbed` and redacted, bounded `action.inputs`.
  - Debug sessions are bounded per process (`FI_FHIR_WORKFLOW_DEBUG_MAX_SESSIONS`, default 8; `FI_FHIR_WORKFLOW_DEBUG_SESSION_TTL`, default 15m) with `fi_fhir_workflow_debug_sessions` and `fi_fhir_workflow_debug_sessions_total{outcome}`.

- **Behaviour change:** the `exec` action now also requires the command in the deployment-owned `FI_FHIR_WORKFLOW_EXEC_ALLOWLIST`.
  - The workflow YAML `allowlist` can only narrow it.
  - Deployment-owned `FI_FHIR_WORKFLOW_EXEC_ALLOWLIST` — empty by default, which refuses every command.

- Close SEC-2026-09-27-2: `createFhirSubscription` and the other subscription mutations contact only https hosts listed.
  - In `FI_FHIR_FHIR_SUBSCRIPTION_ALLOWED_HOSTS`, re-check every redirect, and keep at most `FI_FHIR_FHIR_SUBSCRIPTION_MAX_CLIENTS` (default 32) clients in an LRU.
  - Hosts listed in `FI_FHIR_FHIR_SUBSCRIPTION_ALLOWED_HOSTS` — exact or `*.suffix`; empty by default refuses all with "FHIR subscription destination not allowed"
  - See `docs/operations/SECURITY.md`.

- Add the `clinical:read` GraphQL transport role for the ten PHI-reading event, patient, and projection queries in `internal/api/graphql`.
  - Policy documentation in `docs/planning/GRAPHQL-API.md`.

- Non-root container execution
- Read-only root filesystem
- Secret provider interface (env, file, Vault, AWS SSM, K8s secrets)
- TLS 1.3 support
- Pod security standards (restricted)
- Network policy templates

## Types of Changes

- `Added` for new features
- `Changed` for changes in existing functionality
- `Deprecated` for soon-to-be removed features
- `Removed` for now removed features
- `Fixed` for any bug fixes
- `Security` for vulnerability fixes

[Unreleased]: https://gitlab.flexinfer.ai/libs/fi-fhir/-/compare/v0.1.0...main
[0.1.0]: https://gitlab.flexinfer.ai/libs/fi-fhir/-/releases/v0.1.0
