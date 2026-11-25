#!/usr/bin/env bash
# Tests what this machine's checkouts share: their ports, and how many test
# suites run at once (lookout.sh, limit.sh and machine.pl).
# `mise run test:shell` runs it.
set -euo pipefail

# shellcheck source=mise-tasks/.lib/common.sh
source "${MISE_PROJECT_ROOT:?run via 'mise run test:shell'}/mise-tasks/.lib/common.sh"
# shellcheck source=mise-tasks/.lib/lookout.sh
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/lookout.sh"
# shellcheck source=mise-tasks/.lib/tests/helpers.sh
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/tests/helpers.sh"
install_traps

root="$(project_root)"
work="" # pre-declare: shellcheck can't see assignments made by name
make_tmpdir work

log_step "worktree_number, and the ports"
number() { perl "$root/mise-tasks/.lib/machine.pl" number "$@"; }
mkdir -p "$work/numbers" "$work/keys"
# Many at once, all wanting the same one: 253 worktrees get 253 numbers.
pids=()
for i in $(seq 1 253); do
  mkdir "$work/keys/$i"
  if ((i <= 40)); then
    number "$work/numbers" "$work/keys/$i" 1 253 250 >"$work/keys/$i/got" &
    pids+=($!)
  else
    number "$work/numbers" "$work/keys/$i" 1 253 "$((i * 7 % 253 + 1))" >"$work/keys/$i/got"
  fi
done
wait "${pids[@]}"
all_numbers="$(seq 1 253)"
expect "253 worktrees get 253 numbers" "$all_numbers" "$(cat "$work"/keys/*/got | sort -n)"
expect "a worktree keeps its number" "$all_numbers" \
  "$(for i in $(seq 1 253); do number "$work/numbers" "$work/keys/$i" 1 253 9; done | sort -n)"
got=0
mkdir "$work/keys/one-more"
output="$(number "$work/numbers" "$work/keys/one-more" 1 253 5 2>&1)" || got=$?
expect_match "no number left: says so" "all 253 numbers are taken.*git worktree remove" "$output"
expect "no number left: fails" true "$([[ "$got" != 0 ]] && echo true || echo false)"
freed="$(cat "$work/keys/17/got")"
rm -r "$work/keys/17"
expect "a removed worktree's number is free" "$freed" "$(number "$work/numbers" "$work/keys/one-more" 1 253 5)"

main="$work/repo/main"
throwaway_repository "$main"
cat >"$work/settings" <<'SETTINGS'
set -euo pipefail
source "$ROOT/mise-tasks/.lib/common.sh"
source "$ROOT/mise-tasks/.lib/lookout.sh"
load_env 2>/dev/null
echo "$LOOKOUT_WEB_PORT" "$LOOKOUT_POSTGRES_PORT" "$LOOKOUT_API_PORT" "$LOOKOUT_WORKER_PORT" \
  "$LOOKOUT_MAILPIT_UI_PORT" "$LOOKOUT_MAILPIT_SMTP_PORT" "${LOOKOUT_COMPOSE_SUBNET:-none}" "$LOOKOUT_PUBLIC_BASE_URL"
SETTINGS
# settings DIR [NAME=VALUE...] -> the ports, subnet and URL that load_env gives
# the checkout.
settings() {
  local dir="$1"
  shift
  env LOOKOUT_TEST_STATE_DIR="$work/state" "$@" ROOT="$root" MISE_PROJECT_ROOT="$dir" bash "$work/settings"
}
defaults="8080 54329 8081 8082 8025 1025 none http://localhost:8080"
expect "the main checkout" "$defaults" "$(settings "$main")"
expect "no Git repository" "$defaults" "$(settings "$work/keys")"
: >"$work/all-ports"
: >"$work/subnets"
for i in $(seq 1 30); do
  # Two directories have each name.
  tree="$work/trees/$((i % 2))/tree-$((i / 2))"
  throwaway_git -C "$main" worktree add --quiet --detach "$tree"
  line="$(settings "$tree")"
  [[ "$line" == "$(settings "$tree")" ]] || expect "$tree's ports stay the same" "$line" "$(settings "$tree")"
  read -r web postgres api worker ui smtp subnet _ <<<"$line"
  printf '%s\n' "$web" "$postgres" "$api" "$worker" "$ui" "$smtp" "$((web + 15))" >>"$work/all-ports"
  echo "$subnet" >>"$work/subnets"
done
expect "30 worktrees' ports: every one different" 210 "$(sort -u "$work/all-ports" | grep -c .)"
expect "ports: from 20016 to 24079" "" "$(awk '$1 < 20016 || $1 > 24079' "$work/all-ports")"
expect "subnets: every one different, and not the main checkout's" 30 \
  "$(grep -v '^172\.16\.123\.' "$work/subnets" | grep -E '^172\.16\.[0-9]+\.0/24$' | sort -u | grep -c .)"
tree="$work/trees/1/tree-0"
read -r web postgres _ <<<"$(settings "$tree")"
expect "CI" "$defaults" "$(settings "$tree" CI=true)"
expect_match "the environment wins" "^18000 $postgres .* http://localhost:18000$" "$(settings "$tree" LOOKOUT_WEB_PORT=18000)"
printf 'LOOKOUT_POSTGRES_PORT=18001\nLOOKOUT_COMPOSE_SUBNET=172.16.250.0/24\n' >"$tree/.env"
expect_match ".env wins" "^$web 18001 .* 172\.16\.250\.0/24 http://localhost:$web$" "$(settings "$tree")"
expect_match "the environment wins over .env" "^$web 18002 " "$(settings "$tree" LOOKOUT_POSTGRES_PORT=18002)"
rm "$tree/.env"
expect_match "nowhere to keep numbers: still ports of its own" "^2[0-4][0-9]{3} " \
  "$(settings "$tree" LOOKOUT_TEST_STATE_DIR=/dev/null/none)"
# A state directory that's there but can't be written, as in a sandbox.
mkdir -p "$work/unwritable/worktrees/lock"
line="$(settings "$tree" LOOKOUT_TEST_STATE_DIR=/dev/null/none)"
expect "numbers can't be written: the same ports as with nowhere to keep them" "$line" \
  "$(settings "$tree" LOOKOUT_TEST_STATE_DIR="$work/unwritable")"
set_all=(LOOKOUT_WEB_PORT=1 LOOKOUT_POSTGRES_PORT=2 LOOKOUT_API_PORT=3 LOOKOUT_WORKER_PORT=4
  LOOKOUT_MAILPIT_UI_PORT=5 LOOKOUT_MAILPIT_SMTP_PORT=6 LOOKOUT_COMPOSE_SUBNET=172.16.9.0/24)
expect "everything is set" "1 2 3 4 5 6 172.16.9.0/24 http://localhost:1" \
  "$(settings "$tree" "${set_all[@]}" LOOKOUT_TEST_STATE_DIR="$work/unused")"
expect "everything is set: no number is taken" false "$([[ -e "$work/unused" ]] && echo true || echo false)"
throwaway_git -C "$main" worktree move "$tree" "$work/trees/moved"
expect_match "a worktree that moves keeps its ports" "^$web $postgres " "$(settings "$work/trees/moved")"

log_step "require_free_ports"
# A port that something listens on, and one that nothing does.
cat >"$work/listen.pl" <<'PERL'
use strict;
use warnings;
use IO::Socket::INET;
my ($used, $free) = map { IO::Socket::INET->new(Listen => 5, LocalAddr => '127.0.0.1') or die $@ } 1, 2;
my $port = $free->sockport;
close $free;
open my $file, '>', "$ARGV[0].new" or die $!;
print {$file} $used->sockport, " $port\n";
close $file;
rename "$ARGV[0].new", $ARGV[0];
sleep 600;
PERL
perl "$work/listen.pl" "$work/listening" >/dev/null 2>&1 &
listener=$!
on_exit "kill $listener 2>/dev/null || true"
for ((i = 0; i < 100; i++)); do
  if [[ -s "$work/listening" ]]; then break; fi
  sleep 0.1
done
read -r used free <"$work/listening"
mkdir "$work/bin"
export PATH="$work/bin:$PATH"
cat >"$work/bin/docker" <<'FAKE'
#!/usr/bin/env bash
case "$*" in
"compose config --services") tr ' ' '\n' <<<"${FAKE_SERVICES:-web postgres api worker migrate mailpit}" ;;
"compose port "*) if [[ -n "${FAKE_OWN_PORT:-}" ]]; then echo "127.0.0.1:$FAKE_OWN_PORT"; else exit 1; fi ;;
"ps --filter publish="*) echo "${FAKE_HOLDER:-}" ;;
*) exit 64 ;;
esac
FAKE
chmod +x "$work/bin/docker"
cat >"$work/ports" <<'PORTS'
set -euo pipefail
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/common.sh"
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/lookout.sh"
require_free_ports "$@"
PORTS
# ports NAME WANT_STATUS PATTERN SERVICE SETTINGS... -> check what
# require_free_ports does for a service, or all of them, with those settings.
ports() {
  local name="$1" want="$2" pattern="$3" services=() got=0 output
  [[ -z "$4" ]] || services=("$4")
  shift 4
  output="$(env LOOKOUT_WEB_PORT="$free" LOOKOUT_POSTGRES_PORT="$free" LOOKOUT_API_PORT="$free" \
    LOOKOUT_MAILPIT_UI_PORT="$free" LOOKOUT_MAILPIT_SMTP_PORT="$free" "$@" \
    bash "$work/ports" "${services[@]+"${services[@]}"}" 2>&1)" || got=$?
  expect "$name: exit status" "$want" "$got"
  [[ -z "$pattern" ]] || expect_match "$name: message" "$pattern" "$output"
}
ports "free ports" 0 "" ""
ports "a port taken by a program" 1 "Port $used, which is LOOKOUT_WEB_PORT, is taken\. Set LOOKOUT_WEB_PORT to a free port.*another program.*lsof.*stop that only if it's yours" \
  "" LOOKOUT_WEB_PORT="$used"
ports "a port taken by a container" 1 "is taken\. Set LOOKOUT_MAILPIT_SMTP_PORT to a free port.*the container other-web-1: stop that only if it's yours" "" LOOKOUT_MAILPIT_SMTP_PORT="$used" FAKE_HOLDER=other-web-1
ports "the port of this checkout's own stack" 0 "" "" LOOKOUT_WEB_PORT="$used" FAKE_OWN_PORT="$used"
ports "the port of a service that isn't starting" 0 "" postgres LOOKOUT_WEB_PORT="$used"
ports "the port of a service that the stack doesn't have" 0 "" "" LOOKOUT_MAILPIT_UI_PORT="$used" FAKE_SERVICES="web postgres"
ports "the API's port, which only the tests publish" 0 "" "" LOOKOUT_API_PORT="$used"
ports "the API's port in the tests" 1 "LOOKOUT_API_PORT" "" LOOKOUT_API_PORT="$used" COMPOSE_FILE=compose.yaml:compose.test.yaml
ports "the Go tests' Postgres" 0 "" go-test-postgres LOOKOUT_POSTGRES_PORT="$used" COMPOSE_FILE=compose.go-test.yaml
kill "$listener"

log_step "limit_tests"
cores="$(getconf _NPROCESSORS_ONLN)"
# A task that says in LOG when it runs, and with how many jobs, and runs for so
# many seconds, or until there's a file LOG.stop-NAME.
cat >"$work/suite" <<'SUITE'
set -euo pipefail
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/common.sh"
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/limit.sh"
install_traps
limit_tests "suite $1" ${3:-}
echo "+ $1 ${TEST_JOBS:-all}" >>"$LOG"
for ((i = 0; i < $2 * 10; i++)); do
  if [[ -e "$LOG.stop-$1" ]]; then break; fi
  sleep 0.1
done
echo "- $1" >>"$LOG"
SUITE
export LOOKOUT_TEST_STATE_DIR="$work/limits" LOG="$work/log"
# logged NAME PATTERN SECONDS -> check that the log has such a line by then.
logged() {
  local i
  for ((i = 0; i <= $3 * 10; i++)); do
    if grep -Eq "$2" "$LOG" 2>/dev/null; then
      log_ok "$1"
      return 0
    fi
    sleep 0.1
  done
  log_error "$1: no line of the log matches /$2/ after $3 s: $(tr '\n' ';' <"$LOG")"
  failures=$((failures + 1))
}
# suite ARGS... -> run the task, without its output.
suite() { bash "$work/suite" "$@" >/dev/null 2>&1; }

: >"$LOG"
seconds=$SECONDS
output="$(bash "$work/suite" alone 0 2>&1)"
expect "alone: no limit, and no message" "+ alone all;- alone;/" "$(tr '\n' ';' <"$LOG")/$output"
expect "alone: nothing that it started keeps its output open" true "$([[ $((SECONDS - seconds)) -le 3 ]] && echo true || echo false)"

: >"$LOG"
pids=()
for i in 1 2 3 4 5 6; do
  LOOKOUT_TEST_SUITES=2 suite "$i" 1 &
  pids+=($!)
done
wait "${pids[@]}"
expect "six suites at once: all ran" 6 "$(grep -c '^- ' "$LOG")"
expect "six suites at once: two at a time" 2 \
  "$(awk '/^\+/ { if (++n > most) most = n } /^-/ { n-- } END { print most }' "$LOG")"

# The second shares the machine. A light one doesn't wait, but shares too.
: >"$LOG"
export LOOKOUT_TEST_SUITES=2
bash "$work/suite" a 60 >/dev/null 2>&1 &
a=$!
logged "the first has no limit" "^\+ a all$" 10
bash "$work/suite" b 60 >/dev/null 2>&1 &
b=$!
half=$((cores / 2 > 2 ? cores / 2 : 2))
third=$((cores / 3 > 2 ? cores / 3 : 2))
logged "the second has half of the cores" "^\+ b $half$" 10
suite light 0 --no-wait
logged "a light one has a third, at once" "^\+ light $third$" 1
LOOKOUT_TEST_JOBS=5 suite five 0 --no-wait
logged "LOOKOUT_TEST_JOBS wins" "^\+ five 5$" 1

# Both slots are held, so another waits, and gives up in time.
got=0
output="$(LOOKOUT_TEST_WAIT=1 bash "$work/suite" late 0 2>&1)" || got=$?
output="$(tr '\n' ' ' <<<"$output")"
expect "a suite that waits too long: fails" 1 "$got"
expect_match "a suite that waits: says for whom" \
  "Waiting for another test suite.*suite a in $root, process [0-9]+, since [0-9:]+; suite b in .*LOOKOUT_TEST_LIMIT=off" "$output"
expect_match "a suite that waits too long: says what to do" \
  "Waited [0-9]+s for another test suite.*LOOKOUT_TEST_WAIT.*LOOKOUT_TEST_LIMIT=off" "$output"
expect "a suite that waits too long: doesn't run" 0 "$(grep -c '^+ late' "$LOG" || true)"
LOOKOUT_TEST_LIMIT=off suite off 0
logged "LOOKOUT_TEST_LIMIT=off neither waits nor shares" "^\+ off all$" 1
CI=true LOOKOUT_TEST_JOBS=1 suite ci 0
logged "CI neither waits nor shares" "^\+ ci all$" 1
LOOKOUT_TEST_SLOT_HELD=1 suite inner 0
logged "a suite that's part of one doesn't wait" "^\+ inner all$" 1

# A task killed outright has no slot any more. Until it's killed, it does.
bash "$work/suite" next 0 >/dev/null 2>&1 &
next=$!
sleep 2
expect "a suite waits while both slots are held" 0 "$(grep -c '^+ next' "$LOG" || true)"
kill -KILL "$a"
wait "$a" 2>/dev/null || true
logged "a killed task's slot is free" "^\+ next " 10
wait "$next"
LOOKOUT_TEST_SUITES=1 bash "$work/suite" c 60 >/dev/null 2>&1 &
c=$!
sleep 1
kill -KILL "$c"
wait "$c" 2>/dev/null || true
touch "$LOG.stop-b"
wait "$b"
LOOKOUT_TEST_SUITES=1 LOOKOUT_TEST_WAIT=10 suite d 0
logged "a task killed while it waited isn't in the way" "^\+ d all$" 1
printf 'suite gone, process 1\n' | tee "$work/limits/test-slots/slot-1" >"$work/limits/test-slots/slot-2"
LOOKOUT_TEST_WAIT=1 suite after 0
logged "files left behind aren't locks" "^\+ after all$" 1
unset LOOKOUT_TEST_SUITES

# Without the means to share, a suite says so and runs.
output="$(LOOKOUT_TEST_STATE_DIR=/dev/null/none bash "$work/suite" nowhere 0 2>&1)"
expect_match "nowhere to keep locks: says so" "Couldn't make /dev/null/none.*LOOKOUT_TEST_STATE_DIR" "$output"
logged "nowhere to keep locks: runs" "^\+ nowhere all$" 1
mkdir "$work/no-perl"
for name in bash cat getconf mkdir rm sleep tr; do ln -s "$(command -v "$name")" "$work/no-perl/$name"; done
output="$(PATH="$work/no-perl" bash "$work/suite" no-perl 0 2>&1)"
expect_match "no perl: says so" "perl isn't installed" "$output"
logged "no perl: runs" "^\+ no-perl all$" 1
rm "$work/limits/test-slots/queue"
mkdir "$work/limits/test-slots/queue"
output="$(bash "$work/suite" broken 0 2>&1)"
expect_match "a lock that can't be opened: says so" "Couldn't take a test slot" "$output"
logged "a lock that can't be opened: runs" "^\+ broken all$" 1
for setting in LOOKOUT_TEST_LIMIT=no LOOKOUT_TEST_SUITES=0 LOOKOUT_TEST_JOBS=-1 LOOKOUT_TEST_WAIT=soon; do
  got=0
  output="$(env "$setting" bash "$work/suite" bad 0 2>&1)" || got=$?
  expect_match "$setting: says so" "${setting%=*} is '${setting#*=}'" "$output"
  expect "$setting: fails" 1 "$got"
done
unset LOOKOUT_TEST_STATE_DIR
TEST_JOBS=7
workers=""
use_job_limit workers
expect "Playwright gets half" 3 "$workers"
workers=5
use_job_limit workers
expect "Playwright gets what it's told" 5 "$workers"
TEST_JOBS=1
workers=""
use_job_limit workers
expect "Playwright gets one" 1 "$workers"
TEST_JOBS=""
workers=""
use_job_limit workers
expect "Playwright decides when there's no limit" "" "$workers"

[[ "$failures" -eq 0 ]] || die "$failures test(s) failed. See the errors above."
