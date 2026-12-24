#!/usr/bin/env bash
# Tests nightly.sh, which decides whether CI's scheduled run on main tests
# anything, on a throwaway repository, and the conditions in the workflow of
# secret-scan, which a quiet night skips, and of the vulnerability checks,
# which it doesn't. `mise run test:shell` runs it.
set -euo pipefail

# shellcheck source=mise-tasks/.lib/common.sh
source "${MISE_PROJECT_ROOT:?run via 'mise run test:shell'}/mise-tasks/.lib/common.sh"
# shellcheck source=mise-tasks/.lib/tests/helpers.sh
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/tests/helpers.sh"
# shellcheck source=mise-tasks/.lib/nightly.sh
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/nightly.sh"
install_traps

root="$(project_root)"
work="" # pre-declare: shellcheck can't see assignments made by name
make_tmpdir work
failures=0

# commit_at REPO HOURS -> a commit on main committed HOURS hours ago.
commit_at() {
  local when
  when="$(($(date +%s) - $2 * 3600)) +0000"
  GIT_COMMITTER_DATE="$when" GIT_AUTHOR_DATE="$when" throwaway_git -C "$1" commit --quiet --allow-empty --message "$2 hours ago"
}

# history REPO HOURS... -> a repository whose main has a commit for each of
# HOURS, oldest first, as main's history is: none from now but those.
history() {
  local repo="$1" hours
  shift
  mkdir -p "$repo"
  throwaway_git init --quiet "$repo"
  [[ "$(git -C "$repo" rev-parse --absolute-git-dir)" == "$(cd "$repo" && pwd -P)/.git" ]] ||
    die "The throwaway repository $repo isn't one. Check that no GIT_ variable points git at another."
  for hours in "$@"; do commit_at "$repo" "$hours"; done
}

log_step "main_decide"
quiet="$work/quiet"
history "$quiet" 72 48
busy="$work/busy"
history "$busy" 72 2
edge="$work/edge"
history "$edge" 48 24

main_decide schedule "$busy" 25
expect "a night after a merge runs ($MAIN_WHY)" true "$MAIN_RUN"
main_decide schedule "$quiet" 25
expect "a quiet night skips ($MAIN_WHY)" false "$MAIN_RUN"
main_decide schedule "$edge" 25
expect "a merge just before the last night's run counts" true "$MAIN_RUN"
main_decide schedule "$quiet" 25 1
expect "a quiet night's first attempt skips" false "$MAIN_RUN"
main_decide schedule "$quiet" 25 2
expect "re-running a night's run, with an old HEAD, runs ($MAIN_WHY)" true "$MAIN_RUN"
main_decide schedule "$quiet" 25 3
expect "and so does a third attempt" true "$MAIN_RUN"
main_decide workflow_dispatch "$quiet" 25
expect "a run started by hand runs, whatever changed ($MAIN_WHY)" true "$MAIN_RUN"
main_decide push "$quiet" 25
expect "a release's tag runs, whatever changed ($MAIN_WHY)" true "$MAIN_RUN"
main_decide schedule "$work/not-a-repository" 25
expect "a history that can't be read runs ($MAIN_WHY)" true "$MAIN_RUN"

# The task always writes run= to the step's outputs. It reads the checkout
# it's run from, this one: by hand it runs; on a schedule, with a window of
# no hours, no commit is in it, so it skips, unless it's a re-run. Each case
# sets every variable the task reads, so a CI job's own, such as a re-run's
# GITHUB_RUN_ATTEMPT, can't change its answer.
log_step "ci:main-changed"
outputs="$work/github-output"
: >"$outputs"
MISE_PROJECT_ROOT="$root" GITHUB_OUTPUT="$outputs" GITHUB_EVENT_NAME=workflow_dispatch MAIN_CHANGED_HOURS=0 GITHUB_RUN_ATTEMPT=1 \
  bash "$root/mise-tasks/ci/main-changed" >/dev/null 2>&1
expect "a run started by hand writes run=true" "run=true" "$(cat "$outputs")"
: >"$outputs"
MISE_PROJECT_ROOT="$root" GITHUB_OUTPUT="$outputs" GITHUB_EVENT_NAME=schedule MAIN_CHANGED_HOURS=0 GITHUB_RUN_ATTEMPT=1 \
  bash "$root/mise-tasks/ci/main-changed" >/dev/null 2>&1
expect "a quiet night writes run=false" "run=false" "$(cat "$outputs")"
: >"$outputs"
MISE_PROJECT_ROOT="$root" GITHUB_OUTPUT="$outputs" GITHUB_EVENT_NAME=schedule MAIN_CHANGED_HOURS=0 GITHUB_RUN_ATTEMPT=2 \
  bash "$root/mise-tasks/ci/main-changed" >/dev/null 2>&1
expect "its re-run writes run=true" "run=true" "$(cat "$outputs")"

# secret-scan skips only a quiet night's run: it scans every pull request, a
# docs-only one too, every run started by hand, and scans if the changes job
# fails. Its condition is read exactly, so any change to it fails here, to
# be looked at and this updated with it.
log_step "secret-scan in .github/workflows/ci.yml"
scan_want="    needs: changes
    if: \${{ !cancelled() && !(github.event_name == 'schedule' && needs.changes.result == 'success' && needs.changes.outputs.code == 'false') }}"
# job_condition WORKFLOW JOB -> JOB's needs: and if: lines.
job_condition() {
  awk -v job="$2" '
    $0 == "  " job ":" { on = 1; next }
    on && /^  [a-z0-9-]+:$/ { on = 0 }
    on && /^    (needs|if): / { print }
  ' "$1"
}
workflow="$root/.github/workflows/ci.yml"
if [[ "$(job_condition "$workflow" secret-scan)" == "$scan_want" ]]; then
  log_ok "it skips only a quiet night, and scans if the changes job fails"
else
  log_error "secret-scan's needs: and if: aren't what this test expects: $(job_condition "$workflow" secret-scan). It must scan every pull request and every run but a quiet night's, and when the changes job fails. If the change is meant, update this test with it."
  failures=$((failures + 1))
fi

# The vulnerability checks run every night, a quiet one too, in every run
# started by hand, and if the changes job gives no answer. They're steps of
# lint, a required check, so that what they find blocks a merge. Read exactly,
# as secret-scan's condition is.
log_step "The vulnerability checks in .github/workflows/ci.yml"
# step_condition WORKFLOW RUN -> the if: of lint's step that runs RUN.
step_condition() {
  awk -v run="run: $2" '
    $0 == "  lint:" { on = 1; next }
    on && /^  [a-z0-9-]+:$/ { on = 0 }
    on && /^      - / { condition = "none" }
    on && /^        if: / { condition = substr($0, 13) }
    on && substr($0, length($0) - length(run) + 1) == run { print condition }
  ' "$1"
}
expect "lint runs for either the linters or the checks, and if the changes job fails" \
  "    needs: changes
    if: \${{ !cancelled() && (needs.changes.outputs.code == 'true' || needs.changes.outputs.audits != 'false') }}" \
  "$(job_condition "$workflow" lint)"
expect "only an explicit false, on a pull request, skips the checks" \
  "      audits: \${{ github.event_name != 'pull_request' || steps.audits.outputs.audits != 'false' }}" \
  "$(grep -E '^      audits: ' "$workflow")"
expect "lint's step for zizmor's online audits runs whenever the checks do" \
  "needs.changes.outputs.audits != 'false'" "$(step_condition "$workflow" "mise run --force lint:workflows")"
for task in audit:go audit:web; do
  expect "lint's step for $task runs whenever the checks do, and if a step before it failed" \
    "\${{ !cancelled() && needs.changes.outputs.audits != 'false' }}" "$(step_condition "$workflow" "mise run $task")"
done
for task in lint test:shell test:compose; do
  expect "lint's step for $task runs only when the code jobs do" \
    "needs.changes.outputs.code == 'true'" "$(step_condition "$workflow" "mise run $task")"
done

[[ "$failures" -eq 0 ]] || die "$failures nightly.sh test(s) failed. See the errors above."
log_ok "nightly.sh tests passed"
