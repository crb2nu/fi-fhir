#!/usr/bin/env bash
# Regression guard for validated_tree_skip.sh (the `.pre` decision) and
# validated_tree_gate.sh (the line each skippable job sources). Pure git +
# bash, no network: throwaway repositories with a bare `origin`, and a fake
# curl on PATH that plays the GitLab commits API. Runs in lint:docs.
set -euo pipefail

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SCRIPT="${DIR}/validated_tree_skip.sh"
GATE="${DIR}/validated_tree_gate.sh"
# Every case runs with these as token values; none may ever be printed.
SECRET="tok-SECRET-do-not-print"
JOBSECRET="job-SECRET-do-not-print"
fail() {
	echo "FAIL: $*" >&2
	exit 1
}
pass() { echo "ok: $*"; }
said() {
	grep -qF -- "$1" <<<"$LAST_OUT" || fail "$LAST_NAME: expected a line containing '$1', got: $LAST_OUT"
}

TMPROOT="$(mktemp -d)"
trap 'rm -rf "$TMPROOT"' EXIT

# decide NAME EXPECT(skip|full) [ENV=VAL ...] — run the decision script in the
# cwd repo; skip means the dotenv file names the expected proof.
decide() {
	local name="$1" expect="$2" envfile out
	shift 2
	envfile="$TMPROOT/out.env"
	rm -f "$envfile"
	out="$(env -i PATH="$PATH" HOME="$HOME" FAKE_HDR_LOG="$FAKE_HDR_LOG" CI_COMMIT_SHA="$(git rev-parse HEAD 2>/dev/null)" "$@" \
		bash "$SCRIPT" "$envfile" 2>&1)" || fail "$name: script exited non-zero: $out"
	LAST_OUT="$out"
	LAST_NAME="$name"
	case "$out" in *"$SECRET"* | *"$JOBSECRET"*) fail "$name: printed a token value: $out" ;; esac
	[ "$(grep -c '' <<<"$out")" = "1" ] || fail "$name: expected exactly one line, got: $out"
	case "$expect" in
	skip)
		grep -q '^validated-tree skip:' <<<"$out" || fail "$name: expected skip line, got: $out"
		[ -s "$envfile" ] || fail "$name: no dotenv written"
		grep -qx 'VALIDATED_TREE_PIPELINE=4242' "$envfile" || fail "$name: dotenv lacks the pipeline: $(cat "$envfile")"
		;;
	full)
		grep -q '; running the pipeline in full$' <<<"$out" || fail "$name: expected a run-in-full line, got: $out"
		[ ! -e "$envfile" ] || fail "$name: wrote a dotenv on a decline: $(cat "$envfile")"
		;;
	esac
	pass "$name"
}

mkrepo() {
	local dir
	dir="$(mktemp -d "$TMPROOT/repo.XXXXXX")"
	cd "$dir"
	git init -q -b main
	git config user.email ci@test
	git config user.name ci
	git config commit.gpgsign false
	echo a >a
	git add a
	git commit -qm A
}

# Fake curl: answers GET .../repository/commits/<FAKE_SHA> with FAKE_BODY,
# 404s (exit 22, like --fail) for anything else, and times out (exit 28) when
# FAKE_CURL_DOWN=1. It records which auth header kind it was given.
shim="$TMPROOT/shim"
mkdir -p "$shim"
cat >"$shim/curl" <<'SHIM'
#!/usr/bin/env bash
url="${@: -1}"
for a in "$@"; do
	case "$a" in
	PRIVATE-TOKEN:*) echo private >"$FAKE_HDR_LOG" ;;
	JOB-TOKEN:*) echo job >"$FAKE_HDR_LOG" ;;
	esac
done
[ "${FAKE_CURL_DOWN:-0}" = "1" ] && exit 28
case "$url" in
*"/repository/commits/${FAKE_SHA:-none}") printf '%s' "$FAKE_BODY" ;;
*) exit 22 ;;
esac
SHIM
chmod +x "$shim/curl"
export FAKE_HDR_LOG="$TMPROOT/hdr"

# body SHA REF STATUS SOURCE — a commits API answer with a last_pipeline.
body() {
	printf '{"id":"%s","short_id":"x","title":"Merge, with a comma","status":"%s","last_pipeline":{"id":4242,"iid":7,"project_id":19,"sha":"%s","ref":"%s","status":"%s","source":"%s","created_at":"2026-12-03T06:37:13.411Z","web_url":"https://gitlab.example/p/-/pipelines/4242"},"project_id":19}' \
		"$1" "$3" "$1" "$2" "$3" "$4"
}

# ---------------------------------------------------------------------------
# Fixture: a three-way merge on main (GitLab's message, naming !77) whose tree
# equals a commit on that MR's mills-mq/train-* ref at origin. The train commit
# lives only in the remote, so the script has to fetch it by name.
mkrepo
work="$PWD"
remote="$(mktemp -d "$TMPROOT/remote.XXXXXX")/origin.git"
git clone -q --bare . "$remote"
git remote add origin "$remote"
git checkout -qb feat
echo b >b && git add b && git commit -qm B
git checkout -q main
echo c >c && git add c && git commit -qm C
git merge -q --no-ff -m "$(printf "Merge branch 'feat' into 'main'\n\nfeat: B\n\nSee merge request libs/fi-fhir!77")" feat
merge_tree="$(git rev-parse 'HEAD^{tree}')"
builder="$(mktemp -d "$TMPROOT/builder.XXXXXX")"
git clone -q "$remote" "$builder/repo"
git -C "$builder/repo" config user.email ci@test
git -C "$builder/repo" config user.name ci
git -C "$builder/repo" fetch -q "$work" main
train="$(git -C "$builder/repo" commit-tree "$merge_tree" -p "$(git rev-parse HEAD^1)" -p "$(git rev-parse HEAD^2)" -m train)"
tref="mills-mq/train-libs-fi-fhir-77-${train:0:8}"
git -C "$builder/repo" push -q origin "$train:refs/heads/$tref" 2>/dev/null
git cat-file -e "${train}^{commit}" 2>/dev/null && fail "fixture: train commit already local"
# A decoy ref of the same MR with a different tree.
decoy="$(git -C "$builder/repo" commit-tree "$(git rev-parse 'HEAD^2^{tree}')" -p "$(git rev-parse HEAD^2)" -m decoy)"
git -C "$builder/repo" push -q origin "$decoy:refs/heads/mills-mq/train-libs-fi-fhir-77-dec0de00" 2>/dev/null
# Another MR's ref carrying the merge tree and a green pipeline: the iid
# narrowing must never consider it.
other="$(git -C "$builder/repo" commit-tree "$merge_tree" -p "$(git rev-parse HEAD^1)" -m other)"
git -C "$builder/repo" push -q origin "$other:refs/heads/mills-mq/train-libs-fi-fhir-78-0ff1ce00" 2>/dev/null
cd "$work"

main=(CI_COMMIT_BRANCH=main CI_DEFAULT_BRANCH=main CI_PIPELINE_SOURCE=push CI_API_V4_URL=http://fake/api/v4 CI_PROJECT_ID=19 CI_JOB_TOKEN="$JOBSECRET")
ok_body="$(body "$train" "$tref" success api)"
P="$shim:$PATH"

PATH="$P" decide "green api proof on the train ref skips" skip "${main[@]}" FAKE_SHA="$train" FAKE_BODY="$ok_body"
said "identical to merge-train commit ${train:0:12} (${tref}, pipeline #4242, source api, success)"
grep -qx job "$FAKE_HDR_LOG" || fail "default credential is not the job token"
grep -qx "VALIDATED_TREE_REF=${tref}" "$TMPROOT/out.env" || fail "dotenv lacks the ref"
grep -qx "VALIDATED_TREE_COMMIT=${train}" "$TMPROOT/out.env" || fail "dotenv lacks the commit"
PATH="$P" decide "VALIDATED_TREE_TOKEN is preferred when set" skip "${main[@]}" VALIDATED_TREE_TOKEN="$SECRET" FAKE_SHA="$train" FAKE_BODY="$ok_body"
grep -qx private "$FAKE_HDR_LOG" || fail "VALIDATED_TREE_TOKEN was not used"

for st in failed canceled running pending manual skipped; do
	PATH="$P" decide "proof pipeline ${st} runs in full" full "${main[@]}" FAKE_SHA="$train" FAKE_BODY="$(body "$train" "$tref" "$st" api)"
	said "pipeline #4242 is ${st} (source api), not a successful api proof"
done
PATH="$P" decide "push-source pipeline on the train ref runs in full" full "${main[@]}" FAKE_SHA="$train" FAKE_BODY="$(body "$train" "$tref" success push)"
said "is success (source push), not a successful api proof"
PATH="$P" decide "proof recorded on a non-train ref runs in full" full "${main[@]}" FAKE_SHA="$train" FAKE_BODY="$(body "$train" feat success api)"
said "is #4242 on feat, not this train ref"
PATH="$P" decide "API error runs in full" full "${main[@]}" FAKE_SHA=none FAKE_BODY="$ok_body"
said "no pipeline readable for ${train:0:12}"
PATH="$P" decide "API timeout runs in full" full "${main[@]}" FAKE_CURL_DOWN=1 FAKE_SHA="$train" FAKE_BODY="$ok_body"
said "no pipeline readable"
PATH="$P" decide "malformed answer runs in full" full "${main[@]}" FAKE_SHA="$train" FAKE_BODY='<html>502 Bad Gateway</html>'
PATH="$P" decide "commit with no pipeline runs in full" full "${main[@]}" FAKE_SHA="$train" FAKE_BODY="{\"id\":\"$train\",\"last_pipeline\":null}"
PATH="$P" decide "no credential runs in full" full CI_COMMIT_BRANCH=main CI_DEFAULT_BRANCH=main CI_PIPELINE_SOURCE=push CI_API_V4_URL=http://fake/api/v4 CI_PROJECT_ID=19 FAKE_SHA="$train" FAKE_BODY="$ok_body"
said "neither VALIDATED_TREE_TOKEN nor CI_JOB_TOKEN is set"

# Pipelines that must never skip, even with a perfect proof.
PATH="$P" decide "kill switch runs in full" full "${main[@]}" CI_VALIDATED_TREE_SKIP=false FAKE_SHA="$train" FAKE_BODY="$ok_body"
said "disabled by CI_VALIDATED_TREE_SKIP=false"
PATH="$P" decide "tag pipeline runs in full" full CI_COMMIT_TAG=v0.1.9 CI_DEFAULT_BRANCH=main CI_PIPELINE_SOURCE=push CI_API_V4_URL=http://fake/api/v4 CI_PROJECT_ID=19 CI_JOB_TOKEN="$JOBSECRET" FAKE_SHA="$train" FAKE_BODY="$ok_body"
for src in schedule web api trigger merge_request_event; do
	PATH="$P" decide "${src} pipeline on main runs in full" full CI_COMMIT_BRANCH=main CI_DEFAULT_BRANCH=main CI_PIPELINE_SOURCE="$src" CI_API_V4_URL=http://fake/api/v4 CI_PROJECT_ID=19 CI_JOB_TOKEN="$JOBSECRET" FAKE_SHA="$train" FAKE_BODY="$ok_body"
done
PATH="$P" decide "push to another branch runs in full" full CI_COMMIT_BRANCH=feat CI_DEFAULT_BRANCH=main CI_PIPELINE_SOURCE=push CI_API_V4_URL=http://fake/api/v4 CI_PROJECT_ID=19 CI_JOB_TOKEN="$JOBSECRET" FAKE_SHA="$train" FAKE_BODY="$ok_body"

# Shapes that are not a proven train merge.
noiid="$(git commit-tree "$merge_tree" -p "$(git rev-parse HEAD^1)" -p "$(git rev-parse HEAD^2)" -m "Merge branch 'feat' into 'main'")"
PATH="$P" decide "merge naming no MR runs in full" full "${main[@]}" CI_COMMIT_SHA="$noiid" FAKE_SHA="$train" FAKE_BODY="$ok_body"
said "names no 'See merge request"
single="$(git commit-tree "$merge_tree" -p "$(git rev-parse HEAD^1)" -m "direct push")"
PATH="$P" decide "single-parent commit runs in full" full "${main[@]}" CI_COMMIT_SHA="$single" FAKE_SHA="$train" FAKE_BODY="$ok_body"
said "is not a two-parent merge commit"
git push -q origin --delete "$tref" 2>/dev/null
PATH="$P" decide "decoy train ref with another tree runs in full" full "${main[@]}" FAKE_SHA="$decoy" FAKE_BODY="$(body "$decoy" mills-mq/train-libs-fi-fhir-77-dec0de00 success api)"
said "mills-mq/train-libs-fi-fhir-77-dec0de00: tree"
said "differs from merge tree ${merge_tree:0:12}"
git push -q origin --delete mills-mq/train-libs-fi-fhir-77-dec0de00 2>/dev/null
PATH="$P" decide "another MR's ref is not a candidate (swept ref) runs in full" full "${main[@]}" FAKE_SHA="$other" FAKE_BODY="$(body "$other" mills-mq/train-libs-fi-fhir-78-0ff1ce00 success api)"
said "no train ref mills-mq/train-*-77-* on origin for !77"
git remote set-url origin "$TMPROOT/does-not-exist.git"
PATH="$P" decide "unreachable origin runs in full" full "${main[@]}" FAKE_SHA="$train" FAKE_BODY="$ok_body"
said "cannot list mills-mq/train-* refs on origin for !77"

cd "$(mktemp -d "$TMPROOT/empty.XXXXXX")"
PATH="$P" decide "no work tree runs in full" full "${main[@]}" CI_COMMIT_SHA=deadbeef FAKE_SHA="$train" FAKE_BODY="$ok_body"

# ---------------------------------------------------------------------------
# The gate each skippable job sources, under POSIX sh.
gate() {
	local name="$1" expect="$2" out
	shift 2
	out="$(env -i PATH="$PATH" "$@" sh -c '. "$0"; echo CONTINUED' "$GATE" 2>&1)" || fail "gate $name: exited non-zero: $out"
	case "$expect" in
	skip)
		grep -q '^validated-tree skip: test:unit — this tree already passed merge-train pipeline #4242' <<<"$out" || fail "gate $name: no skip line: $out"
		grep -q CONTINUED <<<"$out" && fail "gate $name: job continued after a skip: $out"
		;;
	full)
		[ "$out" = "CONTINUED" ] || fail "gate $name: expected silent continue, got: $out"
		;;
	esac
	pass "gate: $name"
}
proof=(VALIDATED_TREE_PIPELINE=4242 VALIDATED_TREE_REF=mills-mq/train-libs-fi-fhir-77-abc12345 VALIDATED_TREE_COMMIT=abc123)
gmain=(CI_JOB_NAME=test:unit CI_COMMIT_BRANCH=main CI_DEFAULT_BRANCH=main CI_PIPELINE_SOURCE=push)
gate "proof on main push skips" skip "${gmain[@]}" "${proof[@]}"
gate "no proof continues" full "${gmain[@]}"
gate "kill switch continues" full "${gmain[@]}" "${proof[@]}" CI_VALIDATED_TREE_SKIP=false
gate "web pipeline (forced full run) continues" full CI_JOB_NAME=test:unit CI_COMMIT_BRANCH=main CI_DEFAULT_BRANCH=main CI_PIPELINE_SOURCE=web "${proof[@]}"
gate "schedule continues" full CI_JOB_NAME=test:unit CI_COMMIT_BRANCH=main CI_DEFAULT_BRANCH=main CI_PIPELINE_SOURCE=schedule "${proof[@]}"
gate "tag continues" full CI_JOB_NAME=test:unit CI_COMMIT_TAG=v0.1.9 CI_DEFAULT_BRANCH=main CI_PIPELINE_SOURCE=push "${proof[@]}"
gate "other branch continues" full CI_JOB_NAME=test:unit CI_COMMIT_BRANCH=feat CI_DEFAULT_BRANCH=main CI_PIPELINE_SOURCE=push "${proof[@]}"

# ---------------------------------------------------------------------------
# The wiring in this repository's CI files. One line per job that sources the
# gate: name<TAB>has-own-needs<TAB>needs-ci:validated-tree.
ROOT="$(cd "${DIR}/../.." && pwd)"
wiring="$(cd "$ROOT" && awk '
	function flush() { if (job != "" && gate) print job "\t" needs "\t" vt }
	/^[A-Za-z][^ #]*:[[:space:]]*$/ { flush(); job = $0; sub(/:[[:space:]]*$/, "", job); gate = 0; needs = 0; vt = 0; next }
	/^[^ #]/ { flush(); job = ""; next }
	/^  needs:/ { needs = 1 }
	/^    - job: ci:validated-tree[[:space:]]*$/ { vt = 1 }
	/^ *- \. scripts\/ci\/validated_tree_gate\.sh[[:space:]]*$/ { gate = 1 }
	END { flush() }
' .gitlab-ci.yml ci/*.yml)"
[ -n "$wiring" ] || fail "wiring: no job sources validated_tree_gate.sh"
# Jobs the train does not run, or whose output ships, must never skip.
for never in build:docker build:docker-ui security:trivy-image security:trivy-ui-image deploy:docker deploy:docker-ui \
	mirror:github radar-scan test:benchmark test:benchmark-durable test:performance-profile \
	release:binaries release:docker release:docker-ui release:gitlab release:helm release:npm ci:validated-tree; do
	if cut -f1 <<<"$wiring" | grep -qxF -- "$never"; then fail "wiring: ${never} sources the gate but must never skip"; fi
done
# Security scans always run on main (Cody, 2026-12-03): trivy, govulncheck
# and npm audit read advisory databases that change daily, so "same tree" does
# not mean "same result". The rule is the whole security: prefix, so a scan
# added later is covered without editing this list.
gated_security="$(cut -f1 <<<"$wiring" | grep '^security:' || true)"
[ -z "$gated_security" ] || fail "wiring: security jobs must never skip on main, but these source the gate: ${gated_security//$'\n'/ }"
pass "wiring: no never-skip job sources the gate ($(grep -c '' <<<"$wiring") jobs do)"
# A job with its own needs: list only sees the dotenv of jobs it needs.
blind="$(awk -F'\t' '$2 == 1 && $3 == 0 { print $1 }' <<<"$wiring")"
[ -z "$blind" ] || fail "wiring: these jobs source the gate but do not need ci:validated-tree: ${blind}"
pass "wiring: every gated job with needs: also needs ci:validated-tree"

echo "validated_tree_skip: all cases passed"
