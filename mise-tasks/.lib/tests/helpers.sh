#!/usr/bin/env bash
# What the tests of the shell helpers share. Source it after common.sh; do not
# execute it.

# Run from a Git hook, a throwaway repository's git would use the hook's.
while IFS= read -r name; do unset "$name"; done < <(git rev-parse --local-env-vars)
# What this machine or its CI sets is nothing to these tests: a test that
# needs one of these, such as GITHUB_RUN_ATTEMPT, sets it itself.
for prefix in LOOKOUT_ GITHUB_ RUNNER_; do
  while IFS= read -r name; do unset "$name"; done < <(compgen -A export "$prefix" || true)
done
unset CI

failures=0

# expect NAME WANT GOT -> check that they're the same.
expect() {
  if [[ "$2" == "$3" ]]; then
    log_ok "$1"
  else
    log_error "$1: got '$3', want '$2'"
    failures=$((failures + 1))
  fi
}

# expect_match NAME PATTERN GOT -> check that GOT matches an extended regex.
expect_match() {
  if grep -Eq "$2" <<<"$3"; then
    log_ok "$1"
  else
    log_error "$1: '$3' doesn't match /$2/"
    failures=$((failures + 1))
  fi
}

# throwaway_git ARGS... -> git in a throwaway repository, with nothing of the
# user's: no identity, signing or hooks. Name the directory with -C.
throwaway_git() {
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -c user.name=test -c user.email=test@example.com \
    -c commit.gpgsign=false -c core.hooksPath=/dev/null -c init.defaultBranch=main "$@"
}

# throwaway_repository DIR -> make one, with a commit.
throwaway_repository() {
  mkdir -p "$1"
  throwaway_git init --quiet "$1"
  [[ "$(git -C "$1" rev-parse --absolute-git-dir)" == "$(cd "$1" && pwd -P)/.git" ]] ||
    die "The throwaway repository $1 isn't one. Check that no GIT_ variable points git at another."
  throwaway_git -C "$1" commit --quiet --allow-empty --message first
}
