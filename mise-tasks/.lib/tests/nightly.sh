#!/usr/bin/env bash
# Tests nightly.sh, which decides whether CI's scheduled run on main tests
# anything, on a throwaway repository. `mise run test:shell` runs it.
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
main_decide schedule "$work/not-a-repository" 25
expect "a history that can't be read runs ($MAIN_WHY)" true "$MAIN_RUN"

# The task always writes run= to the step's outputs. It reads the checkout
# it's run from, this one: by hand it runs; on a schedule, with a window of
# no hours, no commit is in it, so it skips, unless it's a re-run.
log_step "ci:main-changed"
outputs="$work/github-output"
: >"$outputs"
MISE_PROJECT_ROOT="$root" GITHUB_OUTPUT="$outputs" GITHUB_EVENT_NAME=workflow_dispatch \
  bash "$root/mise-tasks/ci/main-changed" >/dev/null 2>&1
expect "a run started by hand writes run=true" "run=true" "$(cat "$outputs")"
: >"$outputs"
MISE_PROJECT_ROOT="$root" GITHUB_OUTPUT="$outputs" GITHUB_EVENT_NAME=schedule MAIN_CHANGED_HOURS=0 \
  bash "$root/mise-tasks/ci/main-changed" >/dev/null 2>&1
expect "a quiet night writes run=false" "run=false" "$(cat "$outputs")"
: >"$outputs"
MISE_PROJECT_ROOT="$root" GITHUB_OUTPUT="$outputs" GITHUB_EVENT_NAME=schedule MAIN_CHANGED_HOURS=0 GITHUB_RUN_ATTEMPT=2 \
  bash "$root/mise-tasks/ci/main-changed" >/dev/null 2>&1
expect "its re-run writes run=true" "run=true" "$(cat "$outputs")"

[[ "$failures" -eq 0 ]] || die "$failures nightly.sh test(s) failed. See the errors above."
log_ok "nightly.sh tests passed"
