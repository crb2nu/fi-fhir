# Browser gate (`test:ui-e2e`)

`run.sh` starts four `fi-fhir serve` stacks behind the production nginx
template and runs the Playwright projects in `ui/playwright.config.ts` against
them; `ci.sh` provisions the CI image and calls it; `docker.sh` (`make ui-e2e`)
runs `ci.sh` in the same image on a docker context. `check-report.mjs` fails
the job when a required check did not run and pass.

| project | UI | API | what differs |
|---|---|---|---|
| operator-bundle | :3000 | :18081 | the full operator bundle, sessions on, **plus the fixture below** |
| missing-operator-role | :3001 | :18082 | the bundle minus `integration.operator` |
| sessions-off | :3002 | :18083 | `FI_FHIR_INTEGRATION_SESSION_ENABLED` unset |
| preview-only | :3003 | :18084 | the hosted demo: `integration:preview`, no database, no control plane |
| visual | — | — | review PNGs of the operator-bundle (and preview-only) routes |

## The operator-bundle fixture (`fixture.sh`, lane E-0)

Before Playwright runs, `run.sh` calls `fixture.sh` against the
operator-bundle database (`fi_fhir_e2e_bundle`). Everything it writes goes
through the real code paths of the same binary:

1. **A deployed definition.** `fi-fhir lifecycle seed --validate skip
   --through deployed --validation-max-age 86400` puts `e2e-batch-adt/v1`
   through create_draft → validate_connection (`VALIDATION_SKIPPED`) → approve
   → publish → deploy. Inputs: `fixtures/batch-source-s3.json` (a copy of
   `testdata/golden/integration/adt-batch-s3/source-revision.json`),
   `fixtures/destination-fhir-primary.json` (a synthetic FHIR destination
   revision whose digest the seed verifies), and the preview registry's
   `adt-east` integration for the profile and workflow refs.
2. **Two dead-lettered admissions.** Side process A is a short-lived
   `fi-fhir serve` on :18095 with the durable HTTP ingress (`/v1/hl7v2`,
   bearer) and the delivery worker pointed at a Kafka broker that does not
   exist (`127.0.0.1:9`, `FI_FHIR_DELIVERY_MAX_ATTEMPTS=3`). `E2E-FIXTURE-001`
   (correlation `e2e-fixture-dead-letter`) and `E2E-FIXTURE-004` (correlation
   `e2e-fixture-resubmit`) are admitted; the worker claims each three times
   and dead-letters it with `KAFKA_PUBLISH_FAILED`: six audit rows each
   (`claimed`, `retry_scheduled` ×2, `dlq_entered`) and two open dead letters.
   A stops once both exist.
3. **Two queued admissions.** Side process B on :18096 runs the ingress
   alone; `E2E-FIXTURE-002` and `-003` are admitted and their attempts stay
   `queued`.

So the stack starts with **4 accepted receipts, 2 queued attempts, 2 open dead
letters and 1 deployed definition**; `fixture.sh` asserts those counts with
`psql` and writes them to `e2e-results/fixture.json`. Deliveries are never
asserted: nothing in the stack reaches a destination.

Why side processes: the ingress and worker run beside the bundle API, never
on it, so the bundle replica still mounts no adapter (check 8) and HL7
intake's "From connection…" is still honestly empty (check 9). A and B write
their own runtime-observation heartbeats and then stop, so the fleet views
(Engine tab, Home › Health) show three replicas, two of them going stale.

Every message is synthetic (`SYNTHETIC^PATIENT`, placeholder identifiers,
MSH-10 `E2E-FIXTURE-00n`); the bearer values are test strings. The ingress
refuses any request carrying an `Origin` header, so `fixture.sh` posts with
curl.

Checks that rely on the fixture: operator-bundle 2 (Messages lists the
receipts) and `E0-1`…`E0-6`. Only `E0-4` writes, and only to the
`e2e-fixture-resubmit` dead letter: after it, that dead letter is closed by
resubmit and one child attempt is `queued` (3 queued, 1 open dead letter). The
`e2e-fixture-dead-letter` attempt and its six audit rows never change, so a
later check (or lane) that needs an untouched dead letter uses that
correlation id. Later lanes may rely on the counts above, adjusted for E0-4
when they run after it.
`E2-1`…`E2-4` (lane E-2, Verification) read the fixture's admissions
(every `E2E-FIXTURE-00n`) and count the accepted receipts.

## E1-1's mount replica (`mount-replica.ts`)

STATIC validation contacts nothing: it passes only when a replica with a
fresh heartbeat mounts the exact source digest the draft names. E1-1 first
records STATIC against nothing mounted (`SOURCE_NOT_MOUNTED`, the draft stays
`draft`: the negative control), then starts one more `fi-fhir serve` on
:18097 that mounts the compiled MLLP revision of check 7 (its `revisionJson`,
byte for byte, as `FI_FHIR_MLLP_SOURCE_CONFIG_PATH`) for the definition being
authored, with the fixture's database environment. The check waits until the
bundle API reports a fresh MLLP observation with that digest whose replica id
ends in the child's pid, so the row is that process's own heartbeat and not a
seeded one. STATIC then records `SOURCE_MOUNTED` and the draft becomes
`validated`; SKIP is recorded once on the validated revision (its only UI
coverage) and STATIC once more, so approval rests on the mounted evidence. The
process is stopped in a `finally`; its log is `logs/api-e1-mount.log`, inside
`run.sh`'s panic scan.

It runs inside E1-1, after checks 8, 9 and 10, so the bundle API still mounts
no adapter and check 10 still sees "not mounted here". `run.sh` passes it
`E2E_API_BIN`, `E2E_REGISTRY_PATH`, `E2E_BUNDLE_DATABASE` and `E2E_PG_*`.
Its observation rows stay fresh for about three minutes after it stops; the
only later check that reads the fleet, `E0-6`, asserts at least three replicas
with this one first and fresh, which a fourth replica does not change.

## Lane checks

Each lane prefixes its check ids with the lane (`E0-1.`) and adds one line to
`laneChecks` in `check-report.mjs`.
