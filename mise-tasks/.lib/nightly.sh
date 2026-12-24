# shellcheck shell=bash
# Whether CI's scheduled run on main has anything to test: it runs every job
# only on a night a commit landed on main, so a quiet night costs a minute or
# two, for the vulnerability checks, which run every night whatever this says.
# The changes job asks it (mise run ci:main-changed).

# main_decide EVENT ROOT HOURS [ATTEMPT] -> decide, for a run started by
# EVENT, GitHub's event name, whether the run tests the code: a schedule
# run's first attempt only if the repository at ROOT has a commit from the
# last HOURS hours on HEAD, main, by its committer date, which a squash merge
# sets; anything else whatever changed. ATTEMPT is GITHUB_RUN_ATTEMPT: a
# re-run keeps the schedule event and the commit but is measured from when
# it's re-run, so a night that failed and is re-run the next evening would
# skip everything and pass; a re-run always tests. HOURS has a margin over a
# day, so a merge just before the last night's run isn't missed. A schedule
# GitHub delays by more than that margin can miss a merge, which is
# accepted: that pull request's CI tested its tree. When git can't say, it
# runs. Sets MAIN_RUN to true or false, and MAIN_WHY to a line saying why.
main_decide() {
  local event="$1" root="$2" hours="$3" attempt="${4:-1}" recent=""
  MAIN_RUN=true
  if [[ "$event" != schedule ]]; then
    MAIN_WHY="a ${event:-local} run tests everything"
    return 0
  fi
  if [[ "$attempt" != 1 ]]; then
    MAIN_WHY="attempt $attempt re-runs a night's run, and a re-run tests everything"
    return 0
  fi
  # A failure here is an answer, run: the ERR trap, which a command
  # substitution inherits, is dropped, and || takes its status.
  if ! recent="$(
    trap - ERR
    git -C "$root" log -1 --format='%h %cI' --since="$hours hours ago" HEAD 2>/dev/null
  )"; then
    MAIN_WHY="git couldn't read main's history, so it tests everything"
    log_info "$MAIN_WHY."
    return 0
  fi
  if [[ -n "$recent" ]]; then
    MAIN_WHY="main has a commit from the last $hours hours, ${recent}"
  else
    MAIN_RUN=false
    MAIN_WHY="no commit has landed on main in the last $hours hours"
  fi
}
