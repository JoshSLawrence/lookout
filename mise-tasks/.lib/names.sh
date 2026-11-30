# shellcheck shell=bash
# What web/e2e/name-ellipsis.spec.ts depends on: the only changes that can
# move where the browser cuts a Name and draws its ellipsis, or change how
# the tests measure it. CI's e2e-names job runs those tests only for a pull
# request that changes one of these (mise run ci:names-changed); its
# nightly run on main, on a night anything landed there, and a run started by
# hand, run them whatever changed.
# If you change something else that could move a name's width, run them with
# `mise run test:e2e name-ellipsis.spec.ts`, and add it here.

# Extended regexes, each matched against a changed file's path from the
# repository's root.
NAMES_PATHS=(
  # The component, and the class helpers and link styles its samples use.
  '^web/src/components/ui/Name\.tsx$'
  '^web/src/components/ui/styles\.ts$'
  # Tailwind and the design tokens, which Name's classes resolve to, and the
  # colour schemes' tokens.
  '^web/src/index\.css$'
  '^web/src/palettes(\.ts$|/)'
  # Imports the font, Inter, and index.css.
  '^web/src/main\.tsx$'
  # The page the gallery is served in: its viewport, and where main.tsx is
  # loaded.
  '^web/index\.html$'
  # Serves the gallery, at /dev/components, in development.
  '^web/src/router\.tsx$'
  # The gallery page, and its Names section, which the tests measure.
  '^web/src/dev/ComponentGallery\.tsx$'
  # Builds the gallery's CSS, with Tailwind's plugin.
  '^web/vite\.config\.ts$'
  # The versions of the font, Tailwind, React, Playwright and its browsers.
  '^web/package\.json$'
  '^web/pnpm-lock\.yaml$'
  # The tests, their helpers, and the projects that run them: the densities,
  # and WebKit and Firefox.
  '^web/e2e/name-ellipsis\.spec\.ts$'
  '^web/e2e/gallery\.ts$'
  '^web/e2e/helpers\.ts$'
  '^web/playwright\.config\.ts$'
  # Pins the Playwright container, whose WebKit and Firefox run them, and
  # starts it; and the task that runs them.
  '^mise-tasks/\.lib/lookout\.sh$'
  '^mise-tasks/test/e2e$'
  # This list and what reads it, and the job.
  '^mise-tasks/\.lib/names\.sh$'
  '^mise-tasks/ci/names-changed$'
  '^\.github/workflows/ci\.yml$'
)

# names_decide EVENT CODE ROOT BASE -> decide whether CI's e2e-names job runs
# the tests. CODE is the changes job's answer: false when there's no code to
# check at all, for a docs-only pull request or a night when main didn't
# change, and then it doesn't. Otherwise, for a run started by EVENT,
# GitHub's event name: a pull_request by what it changed (names_changed);
# anything else, as the nightly schedule and workflow_dispatch, whatever
# changed. An empty EVENT or CODE, as outside CI, counts as a pull request
# with code. Sets NAMES_RUN and NAMES_WHY, as names_changed.
names_decide() {
  local event="$1" code="$2" root="$3" base="$4"
  if [[ "$code" == false ]]; then
    NAMES_RUN=false
    NAMES_WHY="no code changed, so there's nothing for them to check"
    return 0
  fi
  if [[ -n "$event" && "$event" != pull_request ]]; then
    NAMES_RUN=true
    NAMES_WHY="a $event run runs them whatever changed"
    return 0
  fi
  names_changed "$root" "$base"
}

# names_changed ROOT BASE -> decide whether the change from BASE to HEAD in
# the repository at ROOT, and anything uncommitted, touches NAMES_PATHS.
# Sets NAMES_RUN to true or false, and NAMES_WHY to a line saying why. When
# it can't tell, it says run, and says why with log_info.
names_changed() {
  local root="$1" base="$2" from="" file pattern changed
  NAMES_RUN=true
  # A failure here is an answer, run, not an error: so the ERR trap, which
  # a command substitution inherits, is dropped in each, and || takes its
  # status.
  if ! git -C "$root" rev-parse --verify --quiet "$base^{commit}" >/dev/null; then
    NAMES_WHY="'$base' isn't here, so there's no telling what changed"
    log_info "$NAMES_WHY: fetch it, with 'git fetch origin', to compare with it."
    return 0
  fi
  from="$(
    trap - ERR
    git -C "$root" merge-base "$base" HEAD 2>/dev/null
  )" || from=""
  if [[ -z "$from" ]]; then
    NAMES_WHY="'$base' has no commit in common with HEAD, so there's no telling what changed"
    log_info "$NAMES_WHY."
    return 0
  fi
  # Without renames, a file that moved counts in both places.
  if ! changed="$(
    trap - ERR
    git -C "$root" diff --name-only --no-renames --no-ext-diff "$from" -- &&
      git -C "$root" ls-files --others --exclude-standard
  )"; then
    NAMES_WHY="git couldn't list what changed"
    log_info "$NAMES_WHY."
    return 0
  fi
  while IFS= read -r file; do
    [[ -n "$file" ]] || continue
    for pattern in "${NAMES_PATHS[@]}"; do
      if [[ "$file" =~ $pattern ]]; then
        NAMES_WHY="$file changed"
        return 0
      fi
    done
  done <<<"$changed"
  NAMES_RUN=false
  NAMES_WHY="nothing a name's ellipsis depends on changed since $base"
}
