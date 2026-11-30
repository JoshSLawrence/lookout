# shellcheck shell=bash
# Whether CI's scheduled run on main has anything to test: it runs every job
# only on a night a commit landed on main, so a quiet night costs seconds.
# The changes job asks it (mise run ci:main-changed).

# main_decide EVENT ROOT HOURS -> decide, for a run started by EVENT,
# GitHub's event name, whether the run tests the code: a schedule run only if
# the repository at ROOT has a commit from the last HOURS hours on HEAD,
# main, by its committer date, which a squash merge sets; anything else
# whatever changed. HOURS has a margin over a day, so a merge just before
# the last night's run isn't missed. When git can't say, it runs. Sets
# MAIN_RUN to true or false, and MAIN_WHY to a line saying why.
main_decide() {
  local event="$1" root="$2" hours="$3" recent=""
  MAIN_RUN=true
  if [[ "$event" != schedule ]]; then
    MAIN_WHY="a ${event:-local} run tests everything"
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
