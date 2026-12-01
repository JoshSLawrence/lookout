#!/usr/bin/env bash
# Tests the e2e job's check that CI's e2e shards ran every test between
# them, as .github/workflows/ci.yml runs it, for as many shards as its
# matrix has, and gallery_shard (lookout.sh), which spares a shard of only
# the gallery's tests the stack. `mise run test:shell` runs it.
set -euo pipefail

# shellcheck source=mise-tasks/.lib/common.sh
source "${MISE_PROJECT_ROOT:?run via 'mise run test:shell'}/mise-tasks/.lib/common.sh"
# shellcheck source=mise-tasks/.lib/tests/helpers.sh
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/tests/helpers.sh"
# shellcheck source=mise-tasks/.lib/lookout.sh
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/lookout.sh"
install_traps

root="$(project_root)"
workflow="$root/.github/workflows/ci.yml"
work="" # pre-declare: shellcheck can't see assignments made by name
make_tmpdir work
failures=0

log_step "e2e-shard's matrix and the e2e job's check"
# The shards e2e-shard's matrix lists, as "1 2 3 4".
shards="$(awk '
  /^  e2e-shard:/ { job = 1; next }
  job && /^  [a-z0-9-]+:$/ { job = 0 }
  job && /^ +shard: \[/ { gsub(/.*\[|\].*/, ""); gsub(/,/, ""); print; exit }
' "$workflow")"
expect "e2e-shard runs four shards" "1 2 3 4" "$shards"
# The commands of the step that checks the shards, as the e2e job runs them.
check="$(awk '
  /^      - name: Check that the shards ran every test$/ { on = 1; next }
  on && /^      - / { on = 0 }
  on && /^          / { sub(/^          /, ""); print }
' "$workflow")"
expect_match "the e2e job checks every shard's results" "e2e-results-\\[0-9\\]\\*" "$check"

# report FILE PROJECT STATUS TITLES... -> a Playwright JSON report of one
# file, a.spec.ts, whose tests have TITLES and ended in STATUS.
report() {
  local file="$1" project="$2" status="$3" specs="" title
  shift 3
  for title in "$@"; do
    specs+="${specs:+,}{\"title\": \"$title\", \"file\": \"a.spec.ts\", \"tests\": [{\"projectName\": \"$project\", \"status\": \"$status\", \"results\": [{\"duration\": 1000}]}]}"
  done
  printf '{"suites": [{"title": "a.spec.ts", "file": "a.spec.ts", "specs": [%s]}]}\n' "$specs" >"$file"
}

# own N -> the titles of the tests the Nth shard runs: of tests 1 to 12,
# every one whose place, counted from 0, is N - 1 more than a multiple of
# the number of shards.
own() {
  local count i
  count="$(wc -w <<<"$shards")"
  for i in $(seq 0 11); do
    [[ $((i % count)) -eq $(($1 - 1)) ]] && echo "test $((i + 1))"
  done
  return 0
}

# results -> e2e-results-N for each shard, each listing every test and
# running its own share, and the email samples', as the jobs upload them.
results() {
  local shard titles=() i title mine
  mkdir -p "$work/e2e-results"
  find "$work/e2e-results" -mindepth 1 -delete
  for i in $(seq 1 12); do titles+=("test $i"); done
  for shard in $shards; do
    mkdir -p "$work/e2e-results/e2e-results-$shard"
    report "$work/e2e-results/e2e-results-$shard/list.json" chromium skipped "${titles[@]}"
    mine=()
    while IFS= read -r title; do mine+=("$title"); done < <(own "$shard")
    report "$work/e2e-results/e2e-results-$shard/run.json" chromium expected "${mine[@]}"
  done
  mkdir -p "$work/e2e-results/e2e-results-emails"
  report "$work/e2e-results/e2e-results-emails/list.json" emails skipped sample
  report "$work/e2e-results/e2e-results-emails/run.json" emails expected sample
}

# run_check -> run the check's commands as the e2e job does: in
# e2e-results, beside the repository's web. Its failing is an answer, not
# an error: so each call drops the ERR trap, which bash 3.2 runs in a
# command substitution even where its status is tested.
run_check() {
  (cd "$work/e2e-results" && bash -euo pipefail -c "$check" 2>&1)
}
ln -s "$root/web" "$work/web"

results
if output="$(
  trap - ERR
  run_check
)"; then
  expect_match "with every shard's results, it passes" "12 tests listed; 12 ran in 4 shard" "$output"
else
  log_error "with every shard's results, it failed: $output"
  failures=$((failures + 1))
fi
for shard in $shards; do
  results
  find "$work/e2e-results/e2e-results-$shard" -delete
  if output="$(
    trap - ERR
    run_check
  )"; then
    log_error "without shard $shard's results, it passed: $output"
    failures=$((failures + 1))
  else
    expect_match "without shard $shard's results, it fails and names its tests" "ran in no shard: \\[chromium\\] › a.spec.ts › test $shard" "$output"
  fi
done
# The second shard runs test 1 too, which is the first's.
results
mine=()
while IFS= read -r title; do mine+=("$title"); done < <(own 2)
report "$work/e2e-results/e2e-results-2/run.json" chromium expected "${mine[@]}" "test 1"
if output="$(
  trap - ERR
  run_check
)"; then
  log_error "with a test run in two shards, it passed: $output"
  failures=$((failures + 1))
else
  expect_match "with a test run in two shards, it fails" "ran in e2e-results-1 and e2e-results-2: \\[chromium\\] › a.spec.ts › test 1" "$output"
fi

# A shard whose arguments name only the gallery's projects needs no stack;
# one with any other project does.
log_step "gallery_shard"
# shard_args NAME WANT ARGS... -> write ARGS, one a line, as `e2e-shards.ts
# plan` prints a shard's, and check gallery_shard says WANT (yes or no).
shard_args() {
  local name="$1" want="$2" got=no
  shift 2
  printf '%s\n' "$@" >"$work/args"
  if gallery_shard "$work/args"; then got=yes; fi
  expect "$name" "$want" "$got"
}
shard_args "components.spec.ts's shard, components and components-visual, needs no stack" yes \
  --project=components --project=components-visual '/components\.spec\.ts$'
shard_args "the densities and engines need none either" yes \
  --project=components-2x --project=components-1.1x --project=engines-webkit --project=engines-firefox '/a\.spec\.ts$'
shard_args "a shard with chromium too needs the stack" no \
  --project=components --project=chromium '/a\.spec\.ts$'
shard_args "so does one with visual, or scale" no --project=visual --project=scale '/a\.spec\.ts$'
shard_args "a project whose name only ends like the gallery's needs it" no --project=xcomponents
shard_args "and so does one with more after a gallery project's name" no --project=engines-webkit2
shard_args "arguments with no project need the stack" no '/a\.spec\.ts$'

[[ "$failures" -eq 0 ]] || die "$failures e2e check test(s) failed. See the errors above."
log_ok "e2e check tests passed"
