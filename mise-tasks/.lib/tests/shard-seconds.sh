#!/usr/bin/env bash
# Tests mise-tasks/ci/shard-seconds, with a fake gh. `mise run test:shell`
# runs it.
set -euo pipefail

# shellcheck source=mise-tasks/.lib/common.sh
source "${MISE_PROJECT_ROOT:?run via 'mise run test:shell'}/mise-tasks/.lib/common.sh"
# shellcheck source=mise-tasks/.lib/tests/helpers.sh
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/tests/helpers.sh"
install_traps

root="$(project_root)"
work="" # pre-declare: shellcheck can't see assignments made by name
make_tmpdir work
failures=0
mkdir -p "$work/bin"

# The fake gh "downloads" a run's results: one shard whose run.json has
# smoke.spec.ts take as many seconds as the run's ID, mail.spec.ts 1.5s (in
# run 9, with a second test of 7.5s), and a.spec.ts, which web/e2e doesn't
# have, 1s.
cat >"$work/bin/gh" <<'FAKE'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1 $2" == "run download" ]] || { echo "fake gh: unexpected: gh $*" >&2; exit 64; }
id="$3" dir=""
shift 3
while [[ $# -gt 0 ]]; do
  case "$1" in
  --dir) dir="$2" && shift 2 ;;
  *) shift ;;
  esac
done
[[ "$id" != 404 ]] || { echo "fake gh: no such run" >&2; exit 1; }
mkdir -p "$dir/e2e-results-1"
cat >"$dir/e2e-results-1/run.json" <<JSON
{"suites": [
  {"title": "smoke.spec.ts", "file": "smoke.spec.ts", "specs": [{"title": "t", "file": "smoke.spec.ts",
    "tests": [{"projectName": "chromium", "status": "expected", "results": [{"duration": ${id}000}]}]}]},
  {"title": "mail.spec.ts", "file": "mail.spec.ts", "specs": [{"title": "t", "file": "mail.spec.ts",
    "tests": [{"projectName": "chromium", "status": "expected", "results": [{"duration": 1500}]}]}$(
  if [[ "$id" == 9 ]]; then
    printf '%s' ', {"title": "u", "file": "mail.spec.ts", "tests": [{"projectName": "chromium", "status": "expected", "results": [{"duration": 7500}]}]}'
  fi
)]},
  {"title": "a.spec.ts", "file": "a.spec.ts", "specs": [{"title": "t", "file": "a.spec.ts",
    "tests": [{"projectName": "chromium", "status": "expected", "results": [{"duration": 1000}]}]}]}
]}
JSON
FAKE
chmod +x "$work/bin/gh"

# shard_seconds RUNS... -> run the task with the fake gh, writing to
# $work/out.json; prints its output.
shard_seconds() {
  PATH="$work/bin:$PATH" usage_runs="$*" usage_out="$work/out.json" \
    bash "$root/mise-tasks/ci/shard-seconds" 2>&1
}

log_step "ci:shard-seconds"
shard_seconds 10 20 >/dev/null
expect "a file is timed as the newest run, the highest ID, took it" 20 "$(node -e 'console.log(require(process.argv[1])["smoke.spec.ts"])' "$work/out.json")"
expect "a file's seconds are rounded" 2 "$(node -e 'console.log(require(process.argv[1])["mail.spec.ts"])' "$work/out.json")"
expect "a file no run ran keeps its estimate" \
  "$(node -e 'console.log(require(process.argv[1])["bindings.spec.ts"])' "$root/web/e2e/shard-seconds.json")" \
  "$(node -e 'console.log(require(process.argv[1])["bindings.spec.ts"])' "$work/out.json")"
expect "a file that isn't in web/e2e is left out" undefined "$(node -e 'console.log(require(process.argv[1])["a.spec.ts"])' "$work/out.json")"
# The task sorts the runs, newest first, by ID: so whatever order they're
# named in, run 20 is the newest, and mail.spec.ts takes its one test's
# 1.5s, rounded, not run 9's two tests' 9s.
shard_seconds 9 10 20 >/dev/null
expect "the newest run is the highest ID, named last" 2 "$(node -e 'console.log(require(process.argv[1])["mail.spec.ts"])' "$work/out.json")"
cp "$work/out.json" "$work/out-9-10-20.json"
shard_seconds 20 10 9 >/dev/null
expect "or named first" 2 "$(node -e 'console.log(require(process.argv[1])["mail.spec.ts"])' "$work/out.json")"
if cmp -s "$work/out-9-10-20.json" "$work/out.json"; then
  log_ok "the order the runs are named in doesn't change the estimates"
else
  log_error "naming the runs 9 10 20 and 20 10 9 gave different estimates: $(diff "$work/out-9-10-20.json" "$work/out.json" || true)"
  failures=$((failures + 1))
fi
expect_match "a run that can't be downloaded fails, and says why" "kept for a day" "$(shard_seconds 10 404 || true)"
expect_match "something that isn't a run ID fails, and says why" "isn't a run ID" "$(shard_seconds abc || true)"

[[ "$failures" -eq 0 ]] || die "$failures ci:shard-seconds test(s) failed. See the errors above."
log_ok "ci:shard-seconds tests passed"
