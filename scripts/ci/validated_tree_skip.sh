#!/usr/bin/env bash
# validated_tree_skip.sh — decide whether main's push pipeline may skip the
# proofs the Mills merge train already ran on the same tree. Run (not sourced)
# by the `ci:validated-tree` job in the `.pre` stage:
#
#     bash scripts/ci/validated_tree_skip.sh validated-tree.env
#
# On positive proof it writes VALIDATED_TREE_PIPELINE, VALIDATED_TREE_REF and
# VALIDATED_TREE_COMMIT to the dotenv file named by $1 and prints one
# `validated-tree skip:` line. Every other outcome writes nothing and prints
# one `validated-tree: … running the pipeline in full` line saying why. It
# always exits 0: the decision can only ever turn skipping off.
#
# The skippable jobs read those variables through
# scripts/ci/validated_tree_gate.sh, sourced as their first script line.
#
# Ported from services/loom-core scripts/ci/validated_tree_skip.sh (its
# merge-train arm). Decision: Cody, 2026-12-03, "if we've proved the train out,
# the hash compare is sufficient so skip main after". Differences from
# loom-core, each forced by this repository:
#   * Only the merge-train arm. loom-core also skips when the merge tree equals
#     the MR head's tree on project policy alone; here only a green train
#     proof counts.
#   * The proof must be the queue's own API pipeline on that train ref:
#     ROADMAP.md "Mills posture (2026-10-31)" refused this dedup until the
#     train minted real API proofs (true since 2026-11-03) and the check read
#     the pipeline source.
#   * One decision job instead of a sourced bash script in every job: most
#     jobs here run golang:*-alpine, which has no git, bash or curl.
#   * The API read is GET /projects/:id/repository/commits/:sha, whose
#     `last_pipeline` carries id, sha, ref, status and source, and which
#     CI_JOB_TOKEN may call. loom-core lists pipelines with a read_api token
#     (VALIDATED_TREE_TOKEN); CI_JOB_TOKEN cannot list pipelines. If
#     VALIDATED_TREE_TOKEN is ever set on this project it is used instead.
#
# Why the skip is sound: a tree is the complete content of the checkout. The
# queue proves a commit on mills-mq/train-<project>-<iid>-<sha8> whose parents
# are main's tip and the MR head, then merges the MR; GitLab's merge commit
# then has exactly the train commit's tree. When the trees are equal and that
# commit's pipeline is the queue's green API proof on that ref, main's tests
# would re-run on bytes that passed them minutes earlier.
#
# Where the train commit comes from: the queue keeps a merged row's train ref
# until the train commit is 6 h old by committed date (loom-core
# trainOrphanAge; the commit is the MR's merge-ref, so its date is when the MR
# pipeline started). It is normally there when this job starts a few minutes
# after the merge. If it is gone, the pipeline runs in full.
#
# Fail open: only branch pushes to the default branch qualify; an API error,
# a timeout, a missing token, a missing ref, a fetch failure, a different
# tree, or a proof that is not (api, success, this ref, this sha) runs the
# pipeline in full. Kill switch: CI_VALIDATED_TREE_SKIP=false.
#
# Test: scripts/ci/validated_tree_skip_test.sh (no network).

set -u

OUT="${1:-validated-tree.env}"

run_full() {
	echo "validated-tree: $*; running the pipeline in full"
	exit 0
}

# api_last_pipeline SHA — print the flat `last_pipeline` object of commit SHA,
# or fail. The token value is never printed.
api_last_pipeline() {
	local url="${CI_API_V4_URL}/projects/${CI_PROJECT_ID}/repository/commits/$1" body
	if [ -n "${VALIDATED_TREE_TOKEN:-}" ]; then
		body="$(curl -sS --fail --max-time 20 -H "PRIVATE-TOKEN: ${VALIDATED_TREE_TOKEN}" "$url" 2>/dev/null)" || return 1
	else
		body="$(curl -sS --fail --max-time 20 -H "JOB-TOKEN: ${CI_JOB_TOKEN}" "$url" 2>/dev/null)" || return 1
	fi
	printf '%s' "$body" | tr -d '\n' | sed -n 's/.*"last_pipeline":{\([^{}]*\)}.*/\1/p'
}

# field OBJECT KEY — a string or number value from a flat JSON object.
field() {
	printf '%s' "$1" | tr ',' '\n' | sed -n "s/^[[:space:]]*\"$2\":[[:space:]]*\"\{0,1\}\([^\"]*\)\"\{0,1\}[[:space:]]*$/\1/p" | head -n 1
}

if [ "${CI_VALIDATED_TREE_SKIP:-true}" != "true" ]; then
	run_full "disabled by CI_VALIDATED_TREE_SKIP=${CI_VALIDATED_TREE_SKIP}"
fi
[ -n "${CI_COMMIT_BRANCH:-}" ] || run_full "not a branch pipeline (tag ${CI_COMMIT_TAG:-none}, source ${CI_PIPELINE_SOURCE:-unset})"
[ "${CI_COMMIT_BRANCH}" = "${CI_DEFAULT_BRANCH:-main}" ] || run_full "branch ${CI_COMMIT_BRANCH} is not ${CI_DEFAULT_BRANCH:-main}"
[ "${CI_PIPELINE_SOURCE:-}" = "push" ] || run_full "source ${CI_PIPELINE_SOURCE:-unset} is not push"
git rev-parse --is-inside-work-tree >/dev/null 2>&1 || run_full "no git work tree"
if [ -z "${CI_API_V4_URL:-}" ] || [ -z "${CI_PROJECT_ID:-}" ]; then
	run_full "CI_API_V4_URL or CI_PROJECT_ID is not set"
fi
if [ -z "${VALIDATED_TREE_TOKEN:-}" ] && [ -z "${CI_JOB_TOKEN:-}" ]; then
	run_full "neither VALIDATED_TREE_TOKEN nor CI_JOB_TOKEN is set"
fi

head="${CI_COMMIT_SHA:-HEAD}"
parents="$(git rev-list --parents -n 1 "$head" 2>/dev/null | wc -w | tr -d ' ')"
# rev-list prints the commit followed by its parents: a merge has 3 words.
[ "$parents" = "3" ] || run_full "${head:0:12} is not a two-parent merge commit"
head_tree="$(git rev-parse "${head}^{tree}" 2>/dev/null)" || run_full "cannot read the tree of ${head:0:12}"

iid="$(git log -1 --format=%B "$head" 2>/dev/null |
	sed -n 's/^See merge request [^[:space:]]*!\([0-9][0-9]*\)[[:space:]]*$/\1/p' | tail -n 1)"
[ -n "$iid" ] || run_full "merge ${head:0:12} names no 'See merge request …!<iid>'"

listed="$(git ls-remote --heads origin "mills-mq/train-*-${iid}-*" 2>/dev/null)" ||
	run_full "cannot list mills-mq/train-* refs on origin for !${iid}"
# The glob is loose (`*` spans hyphens); keep exactly <prefix>-<iid>-<hex>.
refs=""
while read -r sha ref; do
	[ -n "${ref:-}" ] || continue
	name="${ref#refs/heads/}"
	[[ "$name" =~ ^mills-mq/train-.+-${iid}-[0-9a-f]+$ ]] && refs+="${sha} ${ref}"$'\n'
done <<<"$listed"
[ -n "$refs" ] || run_full "no train ref mills-mq/train-*-${iid}-* on origin for !${iid} (swept, or not merged by the train)"

why=""
while read -r sha ref; do
	[ -n "${sha:-}" ] || continue
	name="${ref#refs/heads/}"
	# The checkout only has the ref it was asked for; fetch the candidate by
	# name (never by bare SHA, which GitLab may refuse).
	if ! git cat-file -e "${sha}^{commit}" 2>/dev/null; then
		if ! git fetch -q --no-tags origin "+${ref}:refs/remotes/mq-train/${name#mills-mq/}" 2>/dev/null; then
			why+="${why:+; }${name}: fetch failed"
			continue
		fi
	fi
	if ! tree="$(git rev-parse "${sha}^{tree}" 2>/dev/null)"; then
		why+="${why:+; }${name}: commit ${sha:0:12} unreadable"
		continue
	fi
	if [ "$tree" != "$head_tree" ]; then
		why+="${why:+; }${name}: tree ${tree:0:12} differs from merge tree ${head_tree:0:12}"
		continue
	fi
	if ! lp="$(api_last_pipeline "$sha")" || [ -z "$lp" ]; then
		why+="${why:+; }${name}: no pipeline readable for ${sha:0:12} (API error, refused token, or no pipeline)"
		continue
	fi
	p_id="$(field "$lp" id)"
	p_sha="$(field "$lp" sha)"
	p_ref="$(field "$lp" ref)"
	p_status="$(field "$lp" status)"
	p_source="$(field "$lp" source)"
	if ! [[ "$p_id" =~ ^[0-9]+$ ]] || [ "$p_sha" != "$sha" ] || [ "$p_ref" != "$name" ]; then
		why+="${why:+; }${name}: last pipeline of ${sha:0:12} is #${p_id:-?} on ${p_ref:-?}, not this train ref"
		continue
	fi
	if [ "$p_source" != "api" ] || [ "$p_status" != "success" ]; then
		why+="${why:+; }${name}: pipeline #${p_id} is ${p_status:-?} (source ${p_source:-?}), not a successful api proof"
		continue
	fi
	if ! {
		echo "VALIDATED_TREE_PIPELINE=${p_id}"
		echo "VALIDATED_TREE_REF=${name}"
		echo "VALIDATED_TREE_COMMIT=${sha}"
	} >"$OUT"; then
		run_full "cannot write ${OUT}"
	fi
	echo "validated-tree skip: merge ${head:0:12} has tree ${head_tree:0:12}, identical to merge-train commit ${sha:0:12} (${name}, pipeline #${p_id}, source api, success); jobs that source scripts/ci/validated_tree_gate.sh end green without re-running"
	exit 0
done <<<"$refs"
run_full "train arm declined for !${iid}: ${why}"
