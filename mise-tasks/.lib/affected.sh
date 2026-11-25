#!/usr/bin/env bash
# Works out which Go packages' tests a change could affect, for
# `mise run test:go --changed`. Source it after common.sh; do not execute it.
#
# It's for iterating, and errs towards testing too much: whatever it can't
# place for certain affects every package.
#
# Targets bash 3.2+ (macOS system bash).

[[ -n "${_LOOKOUT_AFFECTED_LOADED:-}" ]] && return 0
_LOOKOUT_AFFECTED_LOADED=1

# What affected_go_packages found: every package, if AFFECTED_ALL is true, or
# else AFFECTED_PACKAGES, by their import paths.
AFFECTED_ALL=false
AFFECTED_PACKAGES=()

# affected_go_packages BASE -> find the packages in server/ whose tests could
# be affected by what's different here, committed or not, from where this
# branch left BASE.
affected_go_packages() {
  local base="$1" root work="" from file line
  AFFECTED_ALL=false
  AFFECTED_PACKAGES=()
  root="$(project_root)"
  make_tmpdir work

  if ! from="$(git -C "$root" merge-base "$base" HEAD 2>/dev/null)" || [[ -z "$from" ]]; then
    all_affected "there's no telling what changed, as '$base' isn't here or has no commit in common with HEAD. Fetch it with 'git fetch origin', or name another with --base"
    return 0
  fi
  # Without renames, a file that moved counts in both places.
  if ! git -C "$root" diff --name-only --no-renames --no-ext-diff -z "$from" -- >"$work/changed" ||
    ! git -C "$root" ls-files --others --exclude-standard -z >>"$work/changed" ||
    ! git -C "$root" ls-files --others --ignored --exclude-standard -z -- server >"$work/ignored"; then
    all_affected "git couldn't list what changed (see the error above)"
    return 0
  fi
  if [[ ! -s "$work/changed" && ! -s "$work/ignored" ]]; then return 0; fi

  if ! (cd "$root/server" && list_go_packages "$work"); then
    all_affected "go couldn't list the packages (see the error above)"
    return 0
  fi

  # The packages that changed, by import path: in their own right, which
  # changes whatever is built from them, or only in their tests.
  : >"$work/packages"
  : >"$work/tests"
  while IFS= read -r -d '' file; do
    place_change "$file" "$work"
    [[ "$AFFECTED_ALL" == false ]] || return 0
  done <"$work/changed"
  while IFS= read -r -d '' file; do
    # Go doesn't know what Git ignores. The rest of it is what tools leave.
    if [[ "$file" == *.go ]] || [[ -n "$(embedder "$file" "$work")" ]]; then
      place_change "$file" "$work"
      [[ "$AFFECTED_ALL" == false ]] || return 0
    fi
  done <"$work/ignored"
  if [[ ! -s "$work/changed" && ! -s "$work/packages" && ! -s "$work/tests" ]]; then return 0; fi

  # What's read through paths that leave a package's directory, that are made
  # absolute, or through other programs, is anyone's guess. So any change could
  # affect the packages with code that does so, and what's built from them.
  # A ".." on its own counts unless it's only compared with something, and the
  # Azure CLI reads nothing here.
  if ! find "$root/server" -name '*.go' -exec awk '
    /["\140\/]\.\.\// ||
      /\/\.\.["\140]/ ||
      /(^|[^=!])[=(,+{][ \t]*["\140]\.\.["\140]/ ||
      /^[ \t]*["\140]\.\.["\140]/ ||
      /(os\.(Getwd|Chdir|Executable|StartProcess)|\.Chdir|filepath\.(Abs|EvalSymlinks)|runtime\.Caller|packages\.Load|build\.Import(Dir)?)\(/ ||
      (/exec\.(Command|CommandContext)/ && !/exec\.Command(Context)?\([^"]*"az",/) { printf "%s%c", FILENAME, 0 }
    ' {} + >"$work/outsiders"; then
    all_affected "the Go code couldn't be searched (see the error above)"
    return 0
  fi
  while IFS= read -r -d '' file; do
    place_change "${file#"$root/"}" "$work"
    [[ "$AFFECTED_ALL" == false ]] || return 0
  done <"$work/outsiders"

  awk 'FILENAME == ARGV[1] { changed[$1]; next } $2 in changed { print $1 }' \
    "$work/packages" "$work/builds" >"$work/dependents"
  sort -u "$work/packages" "$work/tests" "$work/dependents" >"$work/affected"
  while IFS= read -r line; do
    AFFECTED_PACKAGES+=("$line")
  done <"$work/affected"
}

# all_affected WHY -> every package is affected, for a reason to log.
all_affected() {
  AFFECTED_ALL=true
  log_warn "Every package counts as affected: $1."
}

# list_go_packages WORK -> write to WORK what go says of the module in this
# directory. dirs: each package's directory, in the repository, and import path.
# embeds: each embedded file, the package it's in, and "packages", or "tests" if
# only the package's tests embed it. builds: each package, and each one that its
# test binary is built from.
list_go_packages() {
  local work="$1" dir flag
  dir="$(go list -m -f '{{.Dir}}')" || return 1
  go list -f '{{.Dir}}{{"\t"}}{{.ImportPath}}' ./... >"$work/go-dirs" || return 1
  go list -f 'packages{{"\t"}}{{.ImportPath}}{{"\t"}}{{.Dir}}{{"\t"}}{{join .EmbedFiles "\t"}}
tests{{"\t"}}{{.ImportPath}}{{"\t"}}{{.Dir}}{{"\t"}}{{join .TestEmbedFiles "\t"}}
tests{{"\t"}}{{.ImportPath}}{{"\t"}}{{.Dir}}{{"\t"}}{{join .XTestEmbedFiles "\t"}}' ./... >"$work/go-embeds" || return 1
  : >"$work/go-builds"
  # The race detector's build tag can choose other files.
  for flag in -race=true -race=false; do
    go list "$flag" -test -f '{{.ImportPath}}{{"\t"}}{{join .Deps "\t"}}' ./... >>"$work/go-builds" || return 1
  done

  DIR="$dir" awk 'index($0, ENVIRON["DIR"]) == 1 { print "server" substr($0, length(ENVIRON["DIR"]) + 1) }' \
    "$work/go-dirs" >"$work/dirs"
  DIR="$dir" awk -F '\t' '{
    in_repository = "server" substr($3, length(ENVIRON["DIR"]) + 1)
    for (i = 4; i <= NF; i++) if ($i != "") print in_repository "/" $i "\t" $2 "\t" $1
  }' "$work/go-embeds" >"$work/embeds"
  # A test binary's import path is its package's with .test after it. What it's
  # built from can be packages as built for it, with its path after a space.
  awk -F '\t' 'sub(/\.test$/, "", $1) {
    for (i = 2; i <= NF; i++) { sub(/ .*/, "", $i); print $1, $i }
  }' "$work/go-builds" | sort -u >"$work/builds"
  [[ -s "$work/dirs" && -s "$work/builds" ]]
}

# package_in DIR WORK -> print the import path of the package in DIR, if any.
package_in() {
  DIR="$1" awk -F '\t' '$1 == ENVIRON["DIR"] { print $2; exit }' "$2/dirs"
}

# embedder FILE WORK -> print the package that embeds FILE, if any, and whether
# it's "packages" or "tests", as lines of "IMPORT PATH<tab>WHICH".
embedder() {
  FILE="$1" awk -F '\t' '$1 == ENVIRON["FILE"] { print $2 "\t" $3 }' "$2/embeds"
}

# place_change FILE WORK -> add the packages that FILE, by its path in the
# repository, is part of to WORK's packages or tests.
place_change() {
  local file="$1" work="$2" package which embeds dir
  case "$file" in
  server/*)
    embeds="$(embedder "$file" "$work")"
    if [[ -n "$embeds" ]]; then
      while IFS=$'\t' read -r package which; do
        printf '%s\n' "$package" >>"$work/$which"
      done <<<"$embeds"
    fi
    package=""
    dir="${file%/*}"
    case "$file" in
    */testdata/*)
      dir="${file%%/testdata/*}"
      package="$(package_in "$dir" "$work")"
      which=tests
      ;;
    *.go)
      package="$(package_in "$dir" "$work")"
      which=packages
      [[ "$file" != *_test.go ]] || which=tests
      ;;
    esac
    if [[ -n "$package" ]]; then
      printf '%s\n' "$package" >>"$work/$which"
    elif [[ -z "$embeds" ]]; then
      all_affected "$file changed, which isn't part of one package"
      return 0
    fi
    # Nothing in a path shows that a package in a directory above reads it, or
    # embedded it before it was deleted.
    while [[ "$dir" == */* ]]; do
      if [[ ! -e "$(project_root)/$file" ]] && embeds_below "$dir" "$file" "$work"; then
        all_affected "$file was deleted, which a package that embeds files in $dir may have embedded"
        return 0
      fi
      dir="${dir%/*}"
      package_in "$dir" "$work" >>"$work/tests"
    done
    ;;
  # Only tests that read it, which affected_go_packages looks for.
  web/* | docs/* | charts/* | assets/* | .github/*) ;;
  */*) all_affected "$file changed, which any test could rely on" ;;
  *.md) ;;
  *) all_affected "$file changed, which any test could rely on" ;;
  esac
}

# embeds_below DIR FILE WORK -> whether the package in DIR embeds files from a
# directory below DIR, and FILE is in one.
embeds_below() {
  [[ "${2#"$1/"}" == */* ]] || return 1
  DIR="$1" awk -F '\t' '
    FILENAME == ARGV[1] { if ($1 == ENVIRON["DIR"]) package = $2; next }
    package != "" && $2 == package { found = 1 }
    END { exit !found }' "$3/dirs" "$3/embeds"
}
