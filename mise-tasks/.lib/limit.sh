#!/usr/bin/env bash
# Keeps the test suites that run at once on this machine, from any checkout,
# from taking more of it than there is. Source it after common.sh; do not
# execute it.
#
# The heavy suites take a slot each, and wait while there's none. How many
# tests a suite runs at once depends on how many suites there are when it
# starts, so one with the machine to itself gets all of it. A suite's slot is
# free again once its task ends, however that happens (machine.pl).
#
# Never in CI, which has each machine to itself.
#   LOOKOUT_TEST_LIMIT=off  neither waits nor shares
#   LOOKOUT_TEST_SUITES     how many heavy suites run at once (default 2, or
#                           more on a machine with 18 cores or more)
#   LOOKOUT_TEST_JOBS       the cores a suite may use, whatever else runs
#   LOOKOUT_TEST_WAIT       seconds to wait for a slot (default 3600)
#   LOOKOUT_TEST_STATE_DIR  where the locks are (default ~/.cache/lookout)
#
# Targets bash 3.2+ (macOS system bash).

[[ -n "${_LOOKOUT_LIMIT_LOADED:-}" ]] && return 0
_LOOKOUT_LIMIT_LOADED=1
_LOOKOUT_MACHINE_PL="$(cd "${BASH_SOURCE[0]%/*}" && pwd)/machine.pl"

# How many cores this task's tests may use, or empty for no limit. limit_tests
# sets it.
TEST_JOBS=""

# limit_tests WHAT [--no-wait] -> for a heavy suite, WHAT, wait for a slot and
# hold it until the task ends, and set TEST_JOBS. With --no-wait, for a lighter
# one, only set TEST_JOBS. Call it in the task's own shell, not a subshell.
limit_tests() {
  local what="$1" cores suites running=""
  TEST_JOBS=""
  [[ -z "${CI:-}" ]] || return 0
  whole_number LOOKOUT_TEST_JOBS "the number of cores a test suite may use, or unset it"
  TEST_JOBS="${LOOKOUT_TEST_JOBS:-}"
  case "${LOOKOUT_TEST_LIMIT:-on}" in
  on) ;;
  off) return 0 ;;
  *) die "LOOKOUT_TEST_LIMIT is '$LOOKOUT_TEST_LIMIT'. Set it to off, for no limit on how many test suites run at once on this machine, or unset it." ;;
  esac
  whole_number LOOKOUT_TEST_SUITES "how many heavy test suites may run at once on this machine, set LOOKOUT_TEST_LIMIT=off for no limit, or unset it"
  whole_number LOOKOUT_TEST_WAIT "how many seconds to wait for another suite to end, or unset it"
  # This task runs as part of one that holds a slot, such as test:emails in
  # test:e2e.
  [[ -z "${LOOKOUT_TEST_SLOT_HELD:-}" ]] || return 0

  cores="$(getconf _NPROCESSORS_ONLN)"
  suites=$((cores / 6))
  [[ "$suites" -ge 2 ]] || suites=2
  suites="${LOOKOUT_TEST_SUITES:-$suites}"
  if [[ "${2:-}" == "--no-wait" ]]; then
    count_suites running
  else
    hold_slot running "$suites" "$what"
  fi
  # A suite that started alone keeps what it has.
  if [[ -z "$TEST_JOBS" && -n "$running" && "$running" -gt 1 ]]; then
    TEST_JOBS=$((cores / running))
    [[ "$TEST_JOBS" -ge 2 ]] || TEST_JOBS=2
  fi
  if [[ -n "$TEST_JOBS" ]]; then
    log_info "Using $TEST_JOBS of this machine's $cores cores${LOOKOUT_TEST_JOBS:+, as LOOKOUT_TEST_JOBS says}${running:+. Test suites on it: $running}"
  fi
}

# light_go_packages ARGS... -> whether go test's ARGS, its packages and then any
# flags, name only packages that are quick together: not httpapi, at most 8, and
# at most one whose tests use Postgres (dbtest). What can't be told isn't. Run it
# in the module's directory.
light_go_packages() {
  local packages=() list
  while [[ $# -gt 0 && "$1" != -* ]]; do
    packages+=("$1")
    shift
  done
  [[ ${#packages[@]} -gt 0 ]] || return 1
  list="$(go list -test -f '{{.ImportPath}}{{"\t"}}{{join .Deps "\t"}}' "${packages[@]}" 2>/dev/null)" || return 1
  awk -F '\t' '
    $1 ~ / / { next }
    !sub(/\.test$/, "", $1) { packages++; next }
    {
      if ($1 ~ /\/httpapi$/) heavy = 1
      for (i = 2; i <= NF; i++) if ($i ~ /\/dbtest( |$)/) { postgres++; break }
    }
    END { exit heavy || packages > 8 || postgres > 1 || packages == 0 }' <<<"$list"
}

# use_job_limit VARNAME -> unless the variable says how many Playwright workers
# to run, or TEST_JOBS sets no limit, set it to half of TEST_JOBS, as Playwright
# takes half of the cores.
use_job_limit() {
  local half
  [[ -z "${!1}" && -n "$TEST_JOBS" ]] || return 0
  half=$((TEST_JOBS / 2))
  [[ "$half" -ge 1 ]] || half=1
  printf -v "$1" '%s' "$half"
}

# whole_number NAME WHAT -> die unless the variable NAME is unset, empty, or a
# whole number above 0. WHAT says what to set it to.
whole_number() {
  [[ "${!1:-}" =~ ^([1-9][0-9]{0,5})?$ ]] ||
    die "$1 is '${!1}', which isn't a whole number above 0. Set it to $2."
}

# machine_state_dir VARNAME NAME -> make the directory NAME of what this
# machine's checkouts share, and assign its path to VARNAME. Fails, having said
# why, if that can't be done.
machine_state_dir() {
  local base="${LOOKOUT_TEST_STATE_DIR:-${XDG_CACHE_HOME:-${HOME:-}/.cache}/lookout}"
  if ! command -v perl >/dev/null 2>&1; then
    log_warn "perl isn't installed, so this checkout can't coordinate with the others on this machine. Install it."
    return 1
  fi
  if ! mkdir -p "$base/$2" 2>/dev/null; then
    log_warn "Couldn't make $base/$2, so this checkout can't coordinate with the others on this machine. Make $base writable, or set LOOKOUT_TEST_STATE_DIR."
    return 1
  fi
  printf -v "$1" '%s' "$base/$2"
}

machine_pl() {
  perl "$_LOOKOUT_MACHINE_PL" "$@"
}

# count_suites VARNAME -> assign to VARNAME how many suites run, this one
# included, or nothing if that can't be told.
count_suites() {
  local state="" others
  machine_state_dir state test-slots || return 0
  others="$(machine_pl running "$state")" || return 0
  printf -v "$1" '%s' "$((others + 1))"
}

# hold_slot VARNAME SLOTS WHAT -> wait for one of SLOTS, hold it until this
# task ends, and assign to VARNAME how many are held. Without the means to,
# warn and go on.
hold_slot() {
  local state="" slots="$2" what="$3" line rest wait="${LOOKOUT_TEST_WAIT:-3600}"
  machine_state_dir state test-slots || return 0
  # The process that holds the lock ends when this one does. Once it has the
  # lock, it keeps none of the task's pipes open.
  exec 8< <(exec perl "$_LOOKOUT_MACHINE_PL" hold "$state" "$slots" "$wait" "$$" \
    "$what in $(project_root), process $$," </dev/null)
  while IFS= read -r line <&8; do
    rest="${line#*$'\t'}"
    case "$line" in
    wait*)
      log_info "Waiting for another test suite to end, as ${slots} may run at once on this machine (${rest%%$'\t'*}s so far). Running: $(slot_holders "$rest"). To run now instead, set LOOKOUT_TEST_LIMIT=off."
      ;;
    timeout*)
      exec 8<&-
      die "Waited ${rest%%$'\t'*}s for another test suite to end, and none did. Running: $(slot_holders "$rest"). Try again later, wait longer with LOOKOUT_TEST_WAIT, or run now with LOOKOUT_TEST_LIMIT=off."
      ;;
    held*)
      exec 8<&-
      printf -v "$1" '%s' "${rest%%$'\t'*}"
      # It would notice that this task ended, but not at once.
      on_exit "kill ${rest#*$'\t'} 2>/dev/null || true"
      export LOOKOUT_TEST_SLOT_HELD="$$"
      return 0
      ;;
    esac
  done
  exec 8<&-
  log_warn "Couldn't take a test slot (see the error above), so this suite doesn't wait for the others on this machine."
}

# slot_holders FIELDS -> print who holds the slots, from a line's tab-separated
# fields, the first of which is how long this task has waited.
slot_holders() {
  local fields="$1" names=""
  while [[ "$fields" == *$'\t'* ]]; do
    fields="${fields#*$'\t'}"
    names="${names:+$names; }${fields%%$'\t'*}"
  done
  printf '%s\n' "${names:-one that just ended}"
}
