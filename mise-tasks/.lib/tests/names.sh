#!/usr/bin/env bash
# Tests names.sh, which decides whether CI's e2e-names job runs
# name-ellipsis.spec.ts, on a throwaway repository. `mise run test:shell`
# runs it.
set -euo pipefail

# shellcheck source=mise-tasks/.lib/common.sh
source "${MISE_PROJECT_ROOT:?run via 'mise run test:shell'}/mise-tasks/.lib/common.sh"
# shellcheck source=mise-tasks/.lib/tests/helpers.sh
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/tests/helpers.sh"
# shellcheck source=mise-tasks/.lib/names.sh
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/names.sh"
install_traps

root="$(project_root)"
work="" # pre-declare: shellcheck can't see assignments made by name
make_tmpdir work
failures=0

log_step "names_changed"
repo="$work/names"
throwaway_repository "$repo"
mkdir -p "$repo"/server/internal "$repo"/web/src/components/ui "$repo"/docs "$repo"/.github/workflows
printf 'package internal\n' >"$repo/server/internal/thing.go"
printf 'export {};\n' >"$repo/web/src/components/ui/Name.tsx"
printf 'export {};\n' >"$repo/web/src/components/ui/NameList.tsx"
printf ':root {}\n' >"$repo/web/src/index.css"
printf '# Docs\n' >"$repo/docs/readme.md"
printf 'name: CI\n' >"$repo/.github/workflows/ci.yml"
throwaway_git -C "$repo" add --all
throwaway_git -C "$repo" commit --quiet --message base
throwaway_git -C "$repo" branch base

# decide NAME WANT FILES... -> on a branch from base that changes FILES,
# check names_changed says WANT (true or false).
decide() {
  local name="$1" want="$2" file
  shift 2
  throwaway_git -C "$repo" checkout --quiet --force -B change base
  for file in "$@"; do printf '// changed\n' >>"$repo/$file"; done
  throwaway_git -C "$repo" commit --quiet --all --message change
  names_changed "$repo" base
  expect "$name ($NAMES_WHY)" "$want" "$NAMES_RUN"
}
decide "a pull request that changes only Go skips" false server/internal/thing.go
decide "one that changes only docs skips" false docs/readme.md
decide "one that changes Name.tsx runs" true web/src/components/ui/Name.tsx
decide "one that changes index.css runs" true web/src/index.css
decide "one that changes Go and index.css runs" true server/internal/thing.go web/src/index.css
decide "one that changes the workflow runs" true .github/workflows/ci.yml
decide "a file whose name only starts the same skips" false web/src/components/ui/NameList.tsx

throwaway_git -C "$repo" checkout --quiet --force -B change base
printf '// not committed\n' >>"$repo/web/src/components/ui/Name.tsx"
names_changed "$repo" base
expect "a change not committed yet runs" true "$NAMES_RUN"
throwaway_git -C "$repo" checkout --quiet --force base

# A file that moved counts where it was: Name.tsx renamed is a change to it.
throwaway_git -C "$repo" checkout --quiet --force -B change base
throwaway_git -C "$repo" mv web/src/components/ui/Name.tsx web/src/components/ui/Label.tsx
throwaway_git -C "$repo" commit --quiet --message rename
names_changed "$repo" base
expect "a pull request that renames Name.tsx runs ($NAMES_WHY)" true "$NAMES_RUN"
throwaway_git -C "$repo" checkout --quiet --force base

# A file not added to git yet counts too.
mkdir -p "$repo/web/e2e"
printf 'export {};\n' >"$repo/web/e2e/gallery.ts"
names_changed "$repo" base
expect "an untracked file the tests depend on runs ($NAMES_WHY)" true "$NAMES_RUN"
rm -r "$repo/web/e2e"

# Without the base, it runs, says why, and reports no error.
output="$(
  names_changed "$repo" no-such-base 2>&1
  echo "run=$NAMES_RUN"
)"
expect_match "a base that isn't there runs" "run=true" "$output"
expect_match "and says why" "\\[INFO\\].*no-such-base' isn't here" "$output"
if grep -q 'ERR' <<<"$output"; then
  log_error "a base that isn't there reported an error: $output"
  failures=$((failures + 1))
else
  log_ok "and reports no error"
fi

log_step "names_decide"
# On a branch that changes only Go, which a pull request skips.
throwaway_git -C "$repo" checkout --quiet --force -B change base
printf '// changed\n' >>"$repo/server/internal/thing.go"
throwaway_git -C "$repo" commit --quiet --all --message change
names_decide pull_request true "$repo" base
expect "a pull request goes by what it changed ($NAMES_WHY)" false "$NAMES_RUN"
names_decide "" "" "$repo" base
expect "outside CI, it goes by what changed too" false "$NAMES_RUN"
names_decide schedule true "$repo" base
expect "the nightly run runs them whatever changed ($NAMES_WHY)" true "$NAMES_RUN"
names_decide workflow_dispatch true "$repo" base
expect "a run started by hand runs them whatever changed" true "$NAMES_RUN"
names_decide schedule true "$repo" no-such-base
expect "the nightly run needs no base" true "$NAMES_RUN"
names_decide schedule false "$repo" base
expect "a night main didn't change skips them ($NAMES_WHY)" false "$NAMES_RUN"
names_decide pull_request false "$repo" base
expect "a docs-only pull request skips them" false "$NAMES_RUN"
throwaway_git -C "$repo" checkout --quiet --force -B change base
printf '// changed\n' >>"$repo/web/src/index.css"
throwaway_git -C "$repo" commit --quiet --all --message change
names_decide pull_request true "$repo" base
expect "a pull request that changes index.css runs them" true "$NAMES_RUN"
throwaway_git -C "$repo" checkout --quiet --force base

# The task always writes run= to the step's outputs, so the job never has
# to tell a missing answer from an answer.
log_step "ci:names-changed"
outputs="$work/github-output"
for want in true false; do
  : >"$outputs"
  if [[ "$want" == true ]]; then code=true; else code=false; fi
  MISE_PROJECT_ROOT="$root" GITHUB_OUTPUT="$outputs" GITHUB_EVENT_NAME=schedule CODE="$code" \
    bash "$root/mise-tasks/ci/names-changed" >/dev/null 2>&1
  expect "it writes run=$want" "run=$want" "$(cat "$outputs")"
done

# In the workflow, every step after the decision skips only on an explicit
# run=false, so a missing or failed answer runs the tests rather than
# passing without them. Each must say so in exactly these words: any other
# condition, as == 'true', or none, fails here.
log_step "e2e-names in .github/workflows/ci.yml"
# steps_after_decision WORKFLOW -> for each step of e2e-names after the one
# with id names, a line: its first line, a tab, and its if:, or "(no if)".
steps_after_decision() {
  awk '
    function flush() { if (after && step != "") print step "\t" (cond == "" ? "(no if)" : cond) }
    /^  e2e-names:/ { job = 1; next }
    job && /^  [a-z0-9-]+:$/ { flush(); job = 0; step = "" }
    !job { next }
    /^      - / { flush(); if (seen) after = 1; step = $0; cond = "" }
    /^ +if: / { cond = $0 }
    /^ +id: names$/ { seen = 1 }
    END { if (job) flush() }
  ' "$1"
}
# wrong_steps WORKFLOW -> the steps after the decision whose condition isn't
# the decision's, or a line saying there are none to check.
wrong_steps() {
  local steps
  steps="$(steps_after_decision "$1")"
  if [[ -z "$steps" ]]; then
    echo "no steps found after the one with id names"
    return 0
  fi
  grep -vF "steps.names.outputs.run != 'false'" <<<"$steps" || true
}
workflow="$root/.github/workflows/ci.yml"
wrong="$(wrong_steps "$workflow")"
if [[ -z "$wrong" ]]; then
  log_ok "all $(steps_after_decision "$workflow" | wc -l | tr -d ' ') steps after the decision run unless the answer is run=false"
else
  log_error "Steps of e2e-names that don't run unless the answer is exactly run=false, so a missing answer could skip the tests: $wrong. Give each the condition steps.names.outputs.run != 'false'."
  failures=$((failures + 1))
fi
# It catches any other spelling, and no if: at all: in a copy of the
# workflow, each on the step that runs the tests.
mutate() {
  local replacement="$1"
  awk -v r="$replacement" '
    /^      - name: Check names. ellipses$/ { on = 1 }
    on && /^        if: / { on = 0; if (r != "") print "        if: " r; next }
    { print }
  ' "$workflow" >"$work/ci.yml"
}
for spelling in "steps.names.outputs.run == 'true'" "steps.names.outputs.run=='true'" \
  "steps.names.outputs.run  !=  'false'" "steps.names.outputs.run != 'TRUE'" \
  "steps.names.outputs.run == 'TRUE'" ""; do
  mutate "$spelling"
  if cmp -s "$workflow" "$work/ci.yml"; then
    log_error "couldn't change the step that runs the tests to \"${spelling:-no if:}\": has it been renamed?"
    failures=$((failures + 1))
  elif [[ -n "$(wrong_steps "$work/ci.yml")" ]]; then
    log_ok "a step with \"${spelling:-no if:}\" is caught"
  else
    log_error "a step with \"${spelling:-no if:}\" isn't caught"
    failures=$((failures + 1))
  fi
done

# Every path in the list is one this repository has: a file that moved
# would otherwise leave the tests unrun for changes to it.
log_step "NAMES_PATHS against this repository"
tracked="$(git -C "$root" ls-files --cached --others --exclude-standard)"
for pattern in "${NAMES_PATHS[@]}"; do
  if grep -Eq -- "$pattern" <<<"$tracked"; then
    log_ok "$pattern matches a file"
  else
    log_error "$pattern matches no file in the repository. Point it at where the file moved, in mise-tasks/.lib/names.sh."
    failures=$((failures + 1))
  fi
done

[[ "$failures" -eq 0 ]] || die "$failures names.sh test(s) failed. See the errors above."
log_ok "names.sh tests passed"
