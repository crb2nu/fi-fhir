# validated_tree_gate.sh — SOURCE this (POSIX sh) as the first `script` line
# of a proof job that the Mills merge train already ran:
#
#     script:
#       - . scripts/ci/validated_tree_gate.sh
#
# On main's push pipeline, when the `.pre` job `ci:validated-tree`
# (scripts/ci/validated_tree_skip.sh) found a green merge-train proof for this
# exact tree, it handed VALIDATED_TREE_PIPELINE/_REF/_COMMIT to this job as
# dotenv variables. Then this prints one `validated-tree skip:` line and ends
# the job successfully (`exit 0` ends the JOB because the file is sourced).
# Otherwise it returns and the job runs in full.
#
# Never source this from a job the train does not run (deploy:*, mirror:github,
# radar-scan, test:benchmark*, test:performance-profile) or from a job whose
# output ships (build:docker, build:docker-ui and their trivy image scans): the
# image Flux deploys is built and scanned by this pipeline. Never source it
# from a security:* job either: the scans read advisory databases that change
# daily, so they run on every main pipeline. A job with its own
# `needs:` list must also need `ci:validated-tree` (optional: true), or it
# never sees the variables and runs in full.
#
# Kill switch: CI_VALIDATED_TREE_SKIP=false (project or pipeline variable).
# Test: scripts/ci/validated_tree_skip_test.sh.

if [ "${CI_VALIDATED_TREE_SKIP:-true}" = "true" ] &&
	[ "${CI_PIPELINE_SOURCE:-}" = "push" ] &&
	[ -n "${CI_COMMIT_BRANCH:-}" ] &&
	[ "${CI_COMMIT_BRANCH}" = "${CI_DEFAULT_BRANCH:-main}" ] &&
	[ -n "${VALIDATED_TREE_PIPELINE:-}" ] &&
	[ -n "${VALIDATED_TREE_REF:-}" ]; then
	echo "validated-tree skip: ${CI_JOB_NAME:-job} — this tree already passed merge-train pipeline #${VALIDATED_TREE_PIPELINE} (${VALIDATED_TREE_REF}, commit ${VALIDATED_TREE_COMMIT:-?}); see job ci:validated-tree. Force a full run: new pipeline on main, or CI_VALIDATED_TREE_SKIP=false"
	exit 0
fi
