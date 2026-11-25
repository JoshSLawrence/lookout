#!/usr/bin/env bash
# Tests affected.sh on a throwaway Go module and repository.
# `mise run test:shell` runs it.
set -euo pipefail

# shellcheck source=mise-tasks/.lib/common.sh
source "${MISE_PROJECT_ROOT:?run via 'mise run test:shell'}/mise-tasks/.lib/common.sh"
# shellcheck source=mise-tasks/.lib/tests/helpers.sh
source "$MISE_PROJECT_ROOT/mise-tasks/.lib/tests/helpers.sh"
install_traps

root="$(project_root)"
work="" # pre-declare: shellcheck can't see assignments made by name
make_tmpdir work

cat >"$work/print-affected" <<'PRINT'
set -euo pipefail
source "$ROOT/mise-tasks/.lib/common.sh"
source "$ROOT/mise-tasks/.lib/affected.sh"
install_traps
affected_go_packages "$1"
if [[ "$AFFECTED_ALL" == true ]]; then
  echo all
else
  for package in "${AFFECTED_PACKAGES[@]+"${AFFECTED_PACKAGES[@]}"}"; do printf '%s ' "${package##*/}"; done
fi
PRINT

log_step "affected_go_packages"
repo="$work/affected"
throwaway_repository "$repo"
mkdir -p "$repo"/server/{base,middle,top,alone,outside,helper,embeds/migrations,embeds/testdata} "$repo"/{docs,web}
# package DIR FILE IMPORTS... -> write a Go file of the package in DIR.
package() {
  local dir="$1" file="$2" import
  shift 2
  {
    printf 'package %s\n\n' "${dir##*/}"
    for import in "$@"; do printf 'import _ "%s"\n' "$import"; done
  } >"$repo/server/$dir/$file"
}
# change FILE... -> add a line to each.
change() {
  local file
  for file in "$@"; do
    mkdir -p "$(dirname "$repo/$file")"
    echo '// x' >>"$repo/$file"
  done
}
printf 'module example.com/m\n\ngo 1.24\n' >"$repo/server/go.mod"
package base base.go
package base base_test.go testing
package middle middle.go example.com/m/base
package middle middle_test.go testing
# top's tests use middle, though top doesn't.
package top top.go
package top top_test.go testing example.com/m/middle
package alone alone.go
package alone alone_test.go testing
package outside outside.go
package outside outside_test.go testing
printf 'const guide = "../../docs/guide.md"\n' >>"$repo/server/outside/outside_test.go"
printf 'package embeds\n\nimport "embed"\n\n//go:embed migrations/*.sql\nvar files embed.FS\n' >"$repo/server/embeds/embeds.go"
package embeds embeds_test.go testing
echo 'select 1;' >"$repo/server/embeds/migrations/1.sql"
echo golden >"$repo/server/embeds/testdata/golden.txt"
package helper helper.go example.com/m/embeds
package helper helper_test.go testing
echo '.DS_Store' >"$repo/.gitignore"
change openapi.yaml docs/guide.md web/app.ts mise.toml README.md server/Dockerfile
throwaway_git -C "$repo" add --all
throwaway_git -C "$repo" commit --quiet --message second
throwaway_git -C "$repo" update-ref refs/remotes/origin/main HEAD

# affected NAME WANT [BASE] -> check which packages the change that's been made
# in the repository affects, by the last parts of their paths, or "all". Then
# undo the change.
affected() {
  local name="$1" want="$2" base="${3:-origin/main}" got
  got="$(ROOT="$root" MISE_PROJECT_ROOT="$repo" bash "$work/print-affected" "$base" 2>"$work/affected.log")" ||
    got="failed: $(cat "$work/affected.log")"
  expect "$name" "$want" "${got% }"
  throwaway_git -C "$repo" reset --quiet --hard origin/main
  throwaway_git -C "$repo" clean --quiet -fdx
}
affected "nothing changed" ""
change server/base/base_test.go
affected "only a test file" "base outside"
change server/base/base.go
affected "a file that others are built from" "base middle outside top"
change server/middle/middle.go
affected "a file that only others' tests are built from" "middle outside top"
change server/alone/alone.go
throwaway_git -C "$repo" commit --quiet --all --message change
affected "a committed change" "alone outside"
change server/alone/alone.go
throwaway_git -C "$repo" add --all
affected "a staged change" "alone outside"
change server/embeds/migrations/1.sql
affected "a migration, which is embedded" "embeds helper outside"
change server/embeds/migrations/2.sql
affected "a new migration, untracked" "embeds helper outside"
change server/embeds/migrations/2.sql
rm "$repo/server/embeds/migrations/1.sql"
affected "a deleted embedded file" "all"
change server/embeds/testdata/golden.txt
affected "a file in testdata" "embeds outside"
rm "$repo/server/embeds/testdata/golden.txt"
affected "a deleted file in testdata" "embeds outside"
package alone new.go
affected "an untracked file" "alone outside"
package alone 'with spaces_test.go'
affected "an untracked file with spaces" "alone outside"
package alone new_test.go testing example.com/m/base
change server/base/base.go
affected "an untracked test file that uses what changed" "alone base middle outside top"
mkdir "$repo/server/fresh"
package fresh fresh.go
affected "an untracked package" "fresh outside"
rm "$repo/server/alone/alone_test.go"
affected "a deleted test file" "alone outside"
package base more.go
throwaway_git -C "$repo" add --all
throwaway_git -C "$repo" commit --quiet --message more
throwaway_git -C "$repo" update-ref refs/remotes/origin/more HEAD
rm "$repo/server/base/more.go"
affected "a deleted file that others are built from" "base middle outside top" origin/more
package base moved_test.go testing
rm "$repo/server/alone/alone_test.go"
affected "a moved file counts in both places" "alone base outside"
rm -r "$repo/server/alone"
affected "a deleted package" "all"
rm -r "$repo/server/base"
affected "a deleted package that others need" "all"
echo 'not Go' >"$repo/server/alone/alone.go"
affected "Go that go can't list" "all"
change docs/guide.md
affected "a file that only tests that read outside their directory may read" "outside"
change web/app.ts
affected "a web file" "outside"
change README.md
affected "a Markdown file" "outside"
echo '// "../x"' >>"$repo/server/base/base.go"
throwaway_git -C "$repo" commit --quiet --all --message reads
throwaway_git -C "$repo" update-ref refs/remotes/origin/reads HEAD
change web/app.ts
affected "code, not only tests, that reads outside its directory" "base middle outside top" origin/reads
echo 'var up = join("a", "..")' >>"$repo/server/base/base.go"
throwaway_git -C "$repo" commit --quiet --all --message joins
throwaway_git -C "$repo" update-ref refs/remotes/origin/joins HEAD
change web/app.ts
affected "code with a path to the directory above" "base middle outside top" origin/joins
throwaway_git -C "$repo" checkout --quiet -B compares origin/main
echo 'var up = "a" == ".."' >>"$repo/server/base/base.go"
throwaway_git -C "$repo" commit --quiet --all --message compares
throwaway_git -C "$repo" update-ref refs/remotes/origin/main HEAD
change server/alone/alone.go
affected "code that only compares with .. is no such path" "alone outside"
for file in server/go.mod server/go.sum server/Dockerfile openapi.yaml mise.toml unknown compose/init.sh server/alone/x.txt server/alone/x.s; do
  change "$file"
  affected "$file" "all"
done
change server/.DS_Store
affected "an ignored file that go doesn't read" ""
echo '*_gen.go' >>"$repo/.git/info/exclude"
package alone x_gen.go
affected "an ignored Go file" "alone outside"
change server/alone/alone.go
affected "a base that isn't there" "all" origin/gone
expect_match "a base that isn't there: says what to do" "'origin/gone' isn't here.*git fetch origin" "$(cat "$work/affected.log")"
throwaway_git -C "$repo" checkout --quiet --orphan unrelated
throwaway_git -C "$repo" commit --quiet --message unrelated
affected "a base with nothing in common" "all"

[[ "$failures" -eq 0 ]] || die "$failures test(s) failed. See the errors above."
