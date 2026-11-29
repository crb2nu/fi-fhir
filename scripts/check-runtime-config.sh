#!/usr/bin/env bash
# check-runtime-config.sh — Validate proxy/runtime config assumptions.
#
# Checks:
#   1. .env.example covers all FI_FHIR_* env vars referenced in Go source.
#   2. Docker Compose forwards HTTP ingress OAuth, MLLP listener, and batch
#      source settings.
#   3. Proxy config assumptions are documented.
#
# Usage:
#   bash scripts/check-runtime-config.sh

set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ENV_EXAMPLE="${ROOT}/.env.example"
NGINX_CONF="${ROOT}/ui/nginx/default.conf.template"
VITE_CONF="${ROOT}/ui/vite.config.ts"
COMPOSE_FILE="${ROOT}/docker-compose.yaml"
passed=0
warned=0
failed=0

check() {
  local name="$1"
  shift
  echo -n "  [$name] ... "
  if "$@"; then
    echo "✓"
    ((passed++))
  else
    echo "⚠"
    ((warned++))
  fi
}

check_required() {
  local name="$1"
  shift
  echo -n "  [$name] ... "
  if "$@"; then
    echo "✓"
    ((passed++))
  else
    echo "✗"
    ((failed++))
  fi
}

echo ""
echo "fi-fhir Runtime Config Check"
echo "════════════════════════════"
echo ""

# --------------------------------------------------------------------------
# 1. Enumerate FI_FHIR_* vars used in Go source (exclude test files)
# --------------------------------------------------------------------------
echo "─── Env Var Coverage ───"

# Keep filenames in the grep output (-o without -h) so the test-file filter has
# something to match on, then strip the path off the surviving lines. An earlier
# version used `grep -roh ... | grep -v '_test.go'`, but -h suppresses filenames,
# so the filter saw bare tokens, never matched, and reported every test-only var
# as missing from .env.example.
#
# --include/--exclude would read better but are GNU/BSD extensions that busybox
# grep ignores, silently yielding an empty var list on the alpine CI image --
# which would make the compose check_required gates below pass vacuously.
go_vars=$(grep -ro 'FI_FHIR_[A-Z_]*' "${ROOT}/cmd/" "${ROOT}/internal/" "${ROOT}/pkg/" 2>/dev/null \
  | grep '\.go:' | grep -v '_test\.go:' | sed 's/.*://' | sort -u || true)

if [ -f "$ENV_EXAMPLE" ]; then
  example_contents=$(cat "$ENV_EXAMPLE")
  missing=""
  for var in $go_vars; do
    if ! echo "$example_contents" | grep -q "$var"; then
      missing="$missing $var"
    fi
  done

  check ".env.example covers Go vars" bash -c "
    if [ -n '$missing' ]; then
      echo 'Missing:$missing'
      exit 1
    fi
  "
else
  echo "  [.env.example] ... ⚠ file not found"
  ((warned++))
fi

# --------------------------------------------------------------------------
# 2. Docker Compose: production ingress environment forwarding
# --------------------------------------------------------------------------
echo ""
echo "─── Compose Config ───"

oauth_ingress_vars=$(printf '%s\n' "$go_vars" | grep '^FI_FHIR_HTTP_INGRESS_OAUTH_' || true)
mllp_vars=$(printf '%s\n' "$go_vars" | grep '^FI_FHIR_MLLP_' || true)
batch_vars=$(printf '%s\n' "$go_vars" | grep '^FI_FHIR_BATCH_' || true)
missing_compose=""
missing_mllp=""
missing_batch=""
if [ -f "$COMPOSE_FILE" ]; then
  for var in $oauth_ingress_vars; do
    if ! grep -q "$var" "$COMPOSE_FILE"; then
      missing_compose="$missing_compose $var"
    fi
  done
  check_required "Compose forwards ingress OAuth vars" bash -c "
    if [ -n '$missing_compose' ]; then
      echo 'Missing:$missing_compose'
      exit 1
    fi
  "
  for var in $mllp_vars; do
    if ! grep -q "$var" "$COMPOSE_FILE"; then
      missing_mllp="$missing_mllp $var"
    fi
  done
  check_required "Compose forwards MLLP listener vars" bash -c "
    if [ -n '$missing_mllp' ]; then
      echo 'Missing:$missing_mllp'
      exit 1
    fi
  "
  for var in $batch_vars; do
    if ! grep -q "$var" "$COMPOSE_FILE"; then
      missing_batch="$missing_batch $var"
    fi
  done
  check_required "Compose forwards batch source vars" bash -c "
    if [ -n '$missing_batch' ]; then
      echo 'Missing:$missing_batch'
      exit 1
    fi
  "
  # graphql:operator is only the transport grant. The operator control plane
  # re-checks its own roles, so an IDE holding the grant without them gets a
  # forbidden operator page (production, 2026-09-05..25). Require the bundle.
  check_required "Compose local IDE has preview, compatibility, and operator roles" bash -c '
    file="'"$COMPOSE_FILE"'"
    roles=$(grep -E "^[[:space:]]*FI_FHIR_GRAPHQL_ROLES:" "$file" | head -1 | cut -d: -f2- | tr -d "\\\"[:space:]" )
    case ",$roles," in
      *,integration:preview,*) ;;
      *) echo "local IDE is missing integration:preview"; exit 1 ;;
    esac
    case ",$roles," in
      *,graphql:operator,*) ;;
      *) echo "local IDE is missing graphql:operator"; exit 1 ;;
    esac
    case ",$roles," in
      *,integration.operator,*) ;;
      *) echo "local IDE is missing integration.operator"; exit 1 ;;
    esac
    case ",$roles," in
      *,integration.delivery.operator,*) ;;
      *) echo "local IDE is missing integration.delivery.operator"; exit 1 ;;
    esac
    case ",$roles," in
      *,integration.deployment.operator,*) ;;
      *) echo "local IDE is missing integration.deployment.operator"; exit 1 ;;
    esac
  '
else
  echo "  [docker-compose.yaml] ... ⚠ file not found"
  ((warned++))
fi

check_required ".env.example local IDE has preview, compatibility, and operator roles" bash -c '
  file="'"$ENV_EXAMPLE"'"
  roles=$(grep -E "^[[:space:]]*FI_FHIR_GRAPHQL_ROLES=" "$file" | head -1 | cut -d= -f2- | tr -d "\\\"[:space:]" )
  case ",$roles," in
    *,integration:preview,*) ;;
    *) echo ".env.example is missing integration:preview"; exit 1 ;;
  esac
  case ",$roles," in
    *,graphql:operator,*) ;;
    *) echo ".env.example is missing graphql:operator"; exit 1 ;;
  esac
  case ",$roles," in
    *,integration.operator,*) ;;
    *) echo ".env.example is missing integration.operator"; exit 1 ;;
  esac
  case ",$roles," in
    *,integration.delivery.operator,*) ;;
    *) echo ".env.example is missing integration.delivery.operator"; exit 1 ;;
  esac
  case ",$roles," in
    *,integration.deployment.operator,*) ;;
    *) echo ".env.example is missing integration.deployment.operator"; exit 1 ;;
  esac
'

# --------------------------------------------------------------------------
# 3. Proxy config: nginx template references
# --------------------------------------------------------------------------
echo ""
echo "─── Proxy Config ───"

if [ -f "$NGINX_CONF" ]; then
  check "nginx proxies /graphql" grep -q '/graphql' "$NGINX_CONF"
  check "nginx proxies /health"  grep -q '/health'  "$NGINX_CONF"
  check "nginx disables WebSocket" grep -q 'location = /graphql/ws' "$NGINX_CONF"
  check "nginx avoids request buffering" grep -q 'proxy_request_buffering off' "$NGINX_CONF"
  check "nginx does not forward upgrades" bash -c "! grep -q 'proxy_set_header Upgrade' '$NGINX_CONF'"
  check "nginx proxies trusted-network auth status" grep -Fq 'location = /api/auth/status {' "$NGINX_CONF"
  check "nginx does not proxy general legacy /api" bash -c "! grep -q 'location /api' '$NGINX_CONF'"
  check "nginx rejects legacy /api root" grep -Fq 'location = /api {' "$NGINX_CONF"
  check "nginx rejects legacy /api subtree" grep -Fq 'location ^~ /api/ {' "$NGINX_CONF"
else
  echo "  [nginx conf] ... ⚠ $NGINX_CONF not found"
  ((warned++))
fi

if [ -f "$VITE_CONF" ]; then
  check "Vite does not proxy legacy /api" bash -c "! grep -q \"'/api'\" '$VITE_CONF'"
  check "Vite does not enable WebSocket proxying" bash -c "! grep -q 'ws: true' '$VITE_CONF'"
fi

# --------------------------------------------------------------------------
# 3. Observability truth (Slice 4.3)
# --------------------------------------------------------------------------
#
# Before Slice 4.3 a complete observability façade shipped around endpoints that
# did not exist: pod annotations, a named metrics containerPort, two Services, a
# Prometheus scrape job, a Grafana dashboard, and 32 alert rules, all pointing at
# nothing. These checks are what stop it regrowing.
echo ""
echo "─── Observability Truth ───"

K8S_DEPLOYMENT="${ROOT}/deploy/kubernetes/base/deployment.yaml"
HELM_DEPLOYMENT="${ROOT}/deploy/helm/fi-fhir/templates/deployment.yaml"

check_required "Kubernetes probes address the served endpoints" bash -c '
  file="'"$K8S_DEPLOYMENT"'"
  [ -f "$file" ] || { echo "deployment manifest not found"; exit 1; }
  if grep -q "command: \[\"/fi-fhir\", \"version\"\]" "$file"; then
    echo "probes still exec /fi-fhir version, which proves only that a subprocess can print a version string"
    exit 1
  fi
  grep -q "path: /health" "$file" || { echo "no liveness probe on /health"; exit 1; }
  grep -q "path: /ready" "$file" || { echo "no readiness probe on /ready"; exit 1; }
'

check_required "Helm readiness probe is distinct from liveness" bash -c '
  file="'"$HELM_DEPLOYMENT"'"
  [ -f "$file" ] || { echo "helm deployment template not found"; exit 1; }
  grep -q "path: /ready" "$file" || {
    echo "readiness probe still hits /health, so readiness can never fail"
    exit 1
  }
'

check_required ".env.example documents the observability surface" bash -c '
  file="'"$ENV_EXAMPLE"'"
  for var in FI_FHIR_METRICS_ENABLED FI_FHIR_METRICS_PORT FI_FHIR_METRICS_ENDPOINT FI_FHIR_OBSERVABILITY_MODE; do
    grep -q "$var" "$file" || { echo "missing $var"; exit 1; }
  done
'

check_required "no deployment artifact selects the legacy observability mode" bash -c '
  root="'"$ROOT"'"
  if grep -rn "FI_FHIR_OBSERVABILITY_MODE" "$root/deploy" "$root/docker-compose.yaml" 2>/dev/null | grep -q "legacy"; then
    echo "a deployment artifact sets FI_FHIR_OBSERVABILITY_MODE=legacy, which disables /ready, metrics, and the multi-replica fixes"
    exit 1
  fi
'

check_required "OTLP tracing is opt-in in deployment defaults" bash -c '
  root="'"$ROOT"'"
  grep -q "tracingEnabled: false" "$root/deploy/helm/fi-fhir/values.yaml" &&
  grep -q "FI_FHIR_TRACING_ENABLED=false" "$root/configs/full-stack.env" &&
  grep -q "FI_FHIR_TRACING_ENABLED:-false" "$root/docker-compose.yaml" &&
  grep -A1 "name: FI_FHIR_TRACING_ENABLED" "$root/deploy/kubernetes/base/deployment.yaml" | grep -q "false"
'

check_tracing_defaults() {
  grep -Eq '^[[:space:]]*tracing_enabled:[[:space:]]*false[[:space:]]*$' "$ROOT/deploy/kubernetes/base/configmap.yaml" || return 1
  grep -Eq '^#[[:space:]]*FI_FHIR_TRACING_ENABLED=false[[:space:]]*$' "$ENV_EXAMPLE" || return 1
  if grep -Eq '^[[:space:]]*FI_FHIR_TRACING_ENABLED=' "$ENV_EXAMPLE"; then
    echo ".env.example must keep tracing enablement commented"
    return 1
  fi
  python3 - "$ROOT" <<'PYSCAN'
import pathlib
import re
import sys

root = pathlib.Path(sys.argv[1])
paths = [root / "docker-compose.yaml", root / ".env.example"]
for directory in ("deploy", "configs"):
    paths.extend(p for p in (root / directory).rglob("*") if p.is_file())
truth = r"""["']?(?:true|1)["']?"""
direct = re.compile(
    r"(?:tracing_enabled|tracingEnabled)\s*:\s*" + truth + r"(?=\s|$)"
    r"|FI_FHIR_TRACING_ENABLED\s*[=:]\s*" + truth + r"(?=\s|$)"
    r"|FI_FHIR_TRACING_ENABLED\s*:-\s*" + truth + r"(?=\s|}|$)",
    re.IGNORECASE,
)
env_name = re.compile(r"""\bname\s*:\s*["']?FI_FHIR_TRACING_ENABLED["']?\s*$""")
env_value = re.compile(r"\bvalue\s*:\s*" + truth + r"(?=\s|$)", re.IGNORECASE)
failures = []
for path in sorted(paths):
    pending = False
    for number, raw in enumerate(path.read_text().splitlines(), 1):
        line = raw.split("#", 1)[0].strip()
        if not line:
            continue
        if direct.search(line) or (pending and env_value.search(line)):
            failures.append(f"{path.relative_to(root)}:{number}: {raw.strip()}")
        pending = bool(env_name.search(line))
if failures:
    print("Deployment defaults enable tracing:\n" + "\n".join(failures))
    sys.exit(1)
PYSCAN
}

check_required "all deployment tracing settings remain opt-in" check_tracing_defaults

check_required "Helm tracing has endpoint and sampler wiring" bash -c '
  root="'"$ROOT"'"
  grep -q "name: FI_FHIR_TRACING_ENDPOINT" "$root/deploy/helm/fi-fhir/templates/deployment.yaml" &&
  grep -q "name: FI_FHIR_TRACING_SAMPLER" "$root/deploy/helm/fi-fhir/templates/deployment.yaml" &&
  grep -q "tracingEndpoint is required" "$root/deploy/helm/fi-fhir/templates/deployment.yaml"
'

check_correlation_key_secret_ref() {
  local file
  for file in "$ROOT/deploy/helm/fi-fhir/templates/deployment.yaml" "$ROOT/deploy/kubernetes/base/deployment.yaml"; do
    if ! grep -A3 "name: FI_FHIR_TELEMETRY_CORRELATION_KEY\$" "$file" | grep -q "secretKeyRef:"; then
      echo "${file#"$ROOT"/} does not read FI_FHIR_TELEMETRY_CORRELATION_KEY from a secretKeyRef"
      return 1
    fi
  done
  python3 - "$ROOT" <<'PYSCAN'
import pathlib
import re
import sys

root = pathlib.Path(sys.argv[1])
env_name = re.compile(r"""\bname\s*:\s*["']?FI_FHIR_TELEMETRY_CORRELATION_KEY\b["']?\s*$""")
direct = re.compile(r"""FI_FHIR_TELEMETRY_CORRELATION_KEY\b["']?\s*[=:]\s*\S""")
env_value = re.compile(r"\bvalue\s*:")
inline = re.compile(r"FI_FHIR_TELEMETRY_CORRELATION_KEY\b.*\bvalue\s*:")
failures = []
for path in sorted(p for p in (root / "deploy").rglob("*") if p.is_file()):
    pending = False
    for number, raw in enumerate(path.read_text(errors="replace").splitlines(), 1):
        line = raw.split("#", 1)[0].strip()
        if not line:
            continue
        named = bool(env_name.search(line))
        literal = (not named and direct.search(line)) or inline.search(line)
        if literal or (pending and env_value.search(line)):
            failures.append(f"{path.relative_to(root)}:{number}: {raw.strip()}")
        pending = named
if failures:
    print("FI_FHIR_TELEMETRY_CORRELATION_KEY has a literal value:\n" + "\n".join(failures))
    sys.exit(1)
PYSCAN
}

check_required "telemetry correlation key comes only from a secretKeyRef" check_correlation_key_secret_ref

check_required "batch worker identity is not a shared literal" bash -c '
  file="'"$ENV_EXAMPLE"'"
  value=$(grep -E "^[[:space:]]*FI_FHIR_BATCH_WORKER_ID=" "$file" | head -1 | cut -d= -f2- | tr -d "\"'"'"' ")
  if [ -n "$value" ]; then
    echo "publishes FI_FHIR_BATCH_WORKER_ID=$value; two replicas sharing a lease owner process the same object concurrently"
    exit 1
  fi
'

# --------------------------------------------------------------------------
# 4. Key runtime vars documented
# --------------------------------------------------------------------------
echo ""
echo "─── Key Variables ───"
echo ""
echo "  The following env vars control proxy/runtime behavior:"
echo ""
echo "  FI_FHIR_ADDR            Listen address for serve command (default :8080)"
echo "  FI_FHIR_UI_API_ORIGIN   Backend origin for UI reverse proxy"
echo "  VITE_FI_FHIR_PREVIEW_INTEGRATION_ID Public preview registry alias"
echo "  FI_FHIR_DEPLOYMENT_TENANT_ID Preview deployment tenant"
echo "  FI_FHIR_GRAPHQL_BEARER_TOKEN or _FILE  Preview credential source"
echo "  FI_FHIR_GRAPHQL_ALLOWED_ORIGINS Exact browser origins"
echo "  FI_FHIR_INTEGRATION_REGISTRY_PATH Immutable preview registry"
echo "  FI_FHIR_DATABASE_URL    PostgreSQL connection string"
echo "  FI_FHIR_DATABASE_HOST   PostgreSQL host (alternative to URL)"
echo "  FI_FHIR_DATABASE_NAME   PostgreSQL database name"
echo "  FI_FHIR_DATABASE_USER   PostgreSQL username"
echo "  FI_FHIR_DATABASE_SSL_MODE  SSL mode (default: disable in-cluster)"
echo "  FI_FHIR_TERMINOLOGY_DB_URL Terminology database connection"
echo ""

# --------------------------------------------------------------------------
# Summary
# --------------------------------------------------------------------------
echo ""
echo "Results: $passed passed, $warned warnings, $failed failures"
echo ""

if [ "$failed" -gt 0 ]; then
  echo "❌ Required runtime config checks failed"
  exit 1
fi

if [ "$warned" -gt 0 ]; then
  echo "⚠ Some config checks had warnings (non-blocking)"
fi

echo "✅ Runtime config check complete"
exit 0
