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

names_changed "$repo" no-such-base
expect "a base that isn't there runs ($NAMES_WHY)" true "$NAMES_RUN"

log_step "names_decide"
# On a branch that changes only Go, which a pull request skips.
throwaway_git -C "$repo" checkout --quiet --force -B change base
printf '// changed\n' >>"$repo/server/internal/thing.go"
throwaway_git -C "$repo" commit --quiet --all --message change
names_decide pull_request "$repo" base
expect "a pull request goes by what it changed ($NAMES_WHY)" false "$NAMES_RUN"
names_decide "" "$repo" base
expect "outside CI, it goes by what changed too" false "$NAMES_RUN"
names_decide schedule "$repo" base
expect "the nightly run runs them whatever changed ($NAMES_WHY)" true "$NAMES_RUN"
names_decide workflow_dispatch "$repo" base
expect "a run started by hand runs them whatever changed" true "$NAMES_RUN"
names_decide schedule "$repo" no-such-base
expect "the nightly run needs no base" true "$NAMES_RUN"
throwaway_git -C "$repo" checkout --quiet --force base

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
