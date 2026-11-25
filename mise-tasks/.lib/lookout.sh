#!/usr/bin/env bash
# Lookout-specific helpers for mise file tasks. Source it after common.sh;
# do not execute it.
#
# Targets bash 3.2+ (macOS system bash).

[[ -n "${_LOOKOUT_LIB_LOADED:-}" ]] && return 0
_LOOKOUT_LIB_LOADED=1

# load_env -> export the variables in .env, if it exists, then fill in the
# defaults the dev tasks need. Values already in the environment win over
# .env, so CI and one-off overrides work.
load_env() {
  local root env_file line name value
  root="$(project_root)"
  env_file="$root/.env"
  if [[ -f "$env_file" ]]; then
    log_debug "Loading $env_file"
    while IFS= read -r line || [[ -n "$line" ]]; do
      [[ "$line" =~ ^[[:space:]]*(#|$) ]] && continue
      name="${line%%=*}"
      [[ "$line" == *=* && "$name" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] ||
        die "Can't parse a line in $env_file. Use NAME=value lines, as in .env.example."
      [[ -n "${!name+x}" ]] && continue
      value="${line#*=}"
      # Strip one pair of matching surrounding quotes, as Compose does.
      if [[ "$value" =~ ^\"(.*)\"$ || "$value" =~ ^\'(.*)\'$ ]]; then
        value="${BASH_REMATCH[1]}"
      fi
      export "$name=$value"
    done <"$env_file"
  fi

  export POSTGRES_PASSWORD="${POSTGRES_PASSWORD:-lookout}"
  export POSTGRES_OWNER_PASSWORD="${POSTGRES_OWNER_PASSWORD:-lookout}"
  export POSTGRES_APP_PASSWORD="${POSTGRES_APP_PASSWORD:-lookout}"
  export LOOKOUT_POSTGRES_PORT="${LOOKOUT_POSTGRES_PORT:-54329}"
  export LOOKOUT_WEB_PORT="${LOOKOUT_WEB_PORT:-8080}"
  export LOOKOUT_API_PORT="${LOOKOUT_API_PORT:-8081}"
  export LOOKOUT_MAILPIT_UI_PORT="${LOOKOUT_MAILPIT_UI_PORT:-8025}"
  export LOOKOUT_MAILPIT_SMTP_PORT="${LOOKOUT_MAILPIT_SMTP_PORT:-1025}"
  export LOOKOUT_FAKE_MAIL_SMTP_ADDR="${LOOKOUT_FAKE_MAIL_SMTP_ADDR:-localhost:${LOOKOUT_MAILPIT_SMTP_PORT}}"
  export LOOKOUT_AZURE="${LOOKOUT_AZURE:-fake}"
  export LOOKOUT_PUBLIC_BASE_URL="${LOOKOUT_PUBLIC_BASE_URL:-http://localhost:${LOOKOUT_WEB_PORT}}"
  # The roles Compose's init script creates: migrate connects as the owner
  # role, and api and worker as the app role. A _FILE variant replaces its
  # default.
  local db="localhost:${LOOKOUT_POSTGRES_PORT}/lookout?sslmode=disable"
  if [[ -z "${LOOKOUT_DATABASE_URL_FILE:-}" ]]; then
    export LOOKOUT_DATABASE_URL="${LOOKOUT_DATABASE_URL:-postgres://lookout_app:${POSTGRES_APP_PASSWORD}@${db}}"
  fi
  if [[ -z "${LOOKOUT_MIGRATE_DATABASE_URL_FILE:-}" ]]; then
    export LOOKOUT_MIGRATE_DATABASE_URL="${LOOKOUT_MIGRATE_DATABASE_URL:-postgres://lookout_owner:${POSTGRES_OWNER_PASSWORD}@${db}}"
  fi
  use_worktree_compose_subnet
}

# use_worktree_compose_subnet -> in a linked git worktree, export
# LOOKOUT_COMPOSE_SUBNET as 172.16.<n>.0/24, with n taken from the checkout
# directory's name, unless it's already set, so Compose stacks in parallel
# worktrees don't claim the same subnet. The main checkout and CI keep
# compose.yaml's default, 172.16.123.0/24.
use_worktree_compose_subnet() {
  local root git_dir common_dir n
  if [[ -n "${LOOKOUT_COMPOSE_SUBNET:-}" || -n "${CI:-}" ]]; then
    return 0
  fi
  root="$(project_root)"
  git_dir="$(git -C "$root" rev-parse --path-format=absolute --git-dir 2>/dev/null)" || return 0
  common_dir="$(git -C "$root" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" || return 0
  [[ "$git_dir" != "$common_dir" ]] || return 0
  n="$(basename "$root" | cksum | cut -d ' ' -f 1)"
  n=$((n % 254 + 1))
  [[ "$n" -ne 123 ]] || n=124
  export LOOKOUT_COMPOSE_SUBNET="172.16.${n}.0/24"
  log_info "Using the Compose subnet ${LOOKOUT_COMPOSE_SUBNET}"
}

# use_worktree_image_tag -> export LOOKOUT_IMAGE_TAG as dev-<checkout
# directory>, unless it's already set, so tasks in parallel worktrees build
# and run their own images instead of overwriting each other's :dev ones.
# CI keeps :dev, which its build-images action builds before `--no-build`.
use_worktree_image_tag() {
  local name
  if [[ -n "${LOOKOUT_IMAGE_TAG:-}" || -n "${CI:-}" ]]; then
    return 0
  fi
  name="$(basename "$(project_root)")"
  name="$(printf '%s' "$name" | tr '[:upper:]' '[:lower:]' | tr -c 'a-z0-9_.-' '-')"
  export LOOKOUT_IMAGE_TAG="dev-${name:0:100}"
  log_info "Using images tagged ${LOOKOUT_IMAGE_TAG}"
}

# require_own_compose_project -> die if the Compose project this checkout
# resolves to, from COMPOSE_PROJECT_NAME or the directory name, already has
# containers that another checkout started. That happens when worktrees
# share a COMPOSE_PROJECT_NAME. `docker compose up` would then recreate the
# other checkout's containers from this one and reuse its volumes, so both
# would run against one database. Containers from a directory that no
# longer exists, such as a worktree that was moved, count as this
# checkout's. It checks only containers: a volume left by
# `docker compose down` without -v is still reused.
require_own_compose_project() {
  local root containers project dir
  root="$(cd "$(project_root)" && pwd -P)"
  if ! containers="$(docker compose ps --all --format '{{.Project}}{{"\t"}}{{.Label "com.docker.compose.project.working_dir"}}')"; then
    die "Couldn't list the Compose project's containers to check which checkout started them (see the error above). Check that Docker is running and that 'docker compose version' is v2 or later."
  fi
  while IFS=$'\t' read -r project dir; do
    [[ -n "$dir" ]] || continue
    if [[ ! -d "$dir" ]]; then
      log_warn "The Compose project '$project' has containers from $dir, which no longer exists, so they count as this checkout's."
      continue
    fi
    [[ "$(cd "$dir" && pwd -P)" == "$root" ]] && continue
    die "The Compose project '$project' belongs to another checkout, $dir, not this one ($root). Unset COMPOSE_PROJECT_NAME, so each checkout uses its own directory's name, or set a name no other checkout uses. If that checkout no longer needs its stack, stop it there with 'docker compose down --remove-orphans', which stops the Go tests' Postgres too."
  done < <(printf '%s\n' "$containers" | sort -u)
}

# compose_up ARGS... -> `docker compose up --detach --wait ARGS...`, after
# checking that the Compose project belongs to this checkout.
compose_up() {
  require_cmd docker "Install Docker Desktop or Docker Engine with the Compose plugin."
  require_own_compose_project
  run docker compose up --detach --wait "$@"
}

# wait_for_url URL [TIMEOUT_SECONDS] -> poll until URL answers 2xx.
wait_for_url() {
  local url="$1" timeout="${2:-120}" waited=0
  log_info "Waiting up to ${timeout}s for $url"
  until curl --silent --fail --output /dev/null "$url"; do
    if ((waited >= timeout)); then
      die "$url didn't answer within ${timeout}s. Check 'docker compose ps' and 'docker compose logs'."
    fi
    sleep 2
    waited=$((waited + 2))
  done
  log_ok "$url is up"
}

# The Playwright image the screenshot tests' browser runs in, locally and in
# CI, so the baselines in web/e2e/__screenshots__ match wherever they run.
# Pinned by its index digest. Its version must be @playwright/test's in
# web/package.json: bump both together, then run
# 'mise run test:e2e:update-snapshots'.
LOOKOUT_PLAYWRIGHT_IMAGE="mcr.microsoft.com/playwright:v1.65.1-noble@sha256:1507cbfc550a63a6b7396791ca4f00df17beb56342d2447b3f106c306f525579"

# pull_screenshot_browser -> start pulling LOOKOUT_PLAYWRIGHT_IMAGE in the
# background, unless it's there already, so that start_screenshot_browser,
# which waits for it, needn't. It's large; a task has other work to do while
# it downloads. A failed pull isn't reported here: start_screenshot_browser's
# `docker run` pulls again.
pull_screenshot_browser() {
  require_cmd docker "Install Docker Desktop or Docker Engine."
  if docker image inspect "$LOOKOUT_PLAYWRIGHT_IMAGE" >/dev/null 2>&1; then
    return 0
  fi
  log_info "Pulling $LOOKOUT_PLAYWRIGHT_IMAGE in the background"
  (docker pull --quiet --platform linux/amd64 "$LOOKOUT_PLAYWRIGHT_IMAGE" >/dev/null 2>&1 || true) &
  _SCREENSHOT_BROWSER_PULL=$!
}

# start_screenshot_browser -> run the browser server from
# LOOKOUT_PLAYWRIGHT_IMAGE in a container, removed when the task exits, and
# export LOOKOUT_E2E_BROWSER_WS, its WebSocket endpoint, for
# web/playwright.config.ts. Run it from web/, once its dependencies are
# installed: the server is web/node_modules' own Playwright.
#
# It always runs as linux/amd64, as GitHub's ubuntu runners do, because
# Chromium draws text slightly differently on arm64; an Apple silicon Mac
# emulates amd64. Its port is one Docker picks, so parallel worktrees don't
# collide.
start_screenshot_browser() {
  local want have name endpoint waited=0
  require_cmd docker "Install Docker Desktop or Docker Engine."
  want="${LOOKOUT_PLAYWRIGHT_IMAGE#*:v}"
  want="${want%%-*}"
  have="$(pnpm exec playwright --version)"
  have="${have#Version }"
  if [[ "$have" != "$want" ]]; then
    die "@playwright/test is $have, but LOOKOUT_PLAYWRIGHT_IMAGE in mise-tasks/.lib/lookout.sh is for $want. Pin the image for $have, by its tag and the index digest that 'docker buildx imagetools inspect mcr.microsoft.com/playwright:v$have-noble' shows, then run 'mise run test:e2e:update-snapshots'."
  fi

  if [[ -n "${_SCREENSHOT_BROWSER_PULL:-}" ]]; then
    wait "$_SCREENSHOT_BROWSER_PULL" || true
    _SCREENSHOT_BROWSER_PULL=""
  fi

  name="lookout-e2e-browser-$$-$RANDOM"
  log_step "Starting the screenshot browser in $LOOKOUT_PLAYWRIGHT_IMAGE"
  on_exit "docker rm --force $(printf '%q' "$name") >/dev/null 2>&1"
  run docker run --detach --rm --init --ipc=host --platform linux/amd64 \
    --name "$name" --user pwuser --publish 127.0.0.1::3000 \
    --volume "$PWD/node_modules:/work/node_modules:ro" \
    "$LOOKOUT_PLAYWRIGHT_IMAGE" \
    node /work/node_modules/@playwright/test/cli.js run-server --host 0.0.0.0 --port 3000 >/dev/null
  until docker logs "$name" 2>&1 | grep -q '^Listening on'; do
    if ((waited >= 120)); then
      docker logs "$name" >&2 || true
      die "The screenshot browser didn't start within 120s (its log is above). Check that Docker can run linux/amd64 images: on Apple silicon, turn on Rosetta in Docker Desktop's settings."
    fi
    sleep 1
    waited=$((waited + 1))
  done
  endpoint="$(docker port "$name" 3000/tcp | head -n 1)"
  export LOOKOUT_E2E_BROWSER_WS="ws://127.0.0.1:${endpoint##*:}/"
  log_ok "The screenshot browser is listening on $LOOKOUT_E2E_BROWSER_WS"
}

# playwright_results DIR ARGS... -> have the Playwright run that follows write
# its results to DIR, for e2e-shards.ts (web/scripts) to check: list.json,
# every test that `playwright test ARGS...` lists, and run.json, those it ran.
# Adds what makes it do so to the caller's array playwright_args. Run it from
# web/.
playwright_results() {
  local dir="$1"
  shift
  mkdir -p "$dir"
  dir="$(cd "$dir" && pwd)"
  # Results of an earlier run must never pass for this one's.
  rm -f "$dir/list.json" "$dir/run.json"
  list_tests "$dir/list.json" "$@"
  export PLAYWRIGHT_JSON_OUTPUT_FILE="$dir/run.json"
  playwright_args+=(--add-reporter json)
}

# list_tests FILE ARGS... -> write the tests `playwright test ARGS...` would
# run to FILE, as a JSON report. Run it from web/.
list_tests() {
  local file="$1"
  shift
  PLAYWRIGHT_JSON_OUTPUT_FILE="$file" pnpm exec playwright test --list --reporter json "$@"
}

# stack_up [--no-build] -> start the Compose stack and wait until the web
# container proxies the API. --no-build uses images that already exist, as CI
# does after building them with a layer cache.
stack_up() {
  local build_flag="--build"
  [[ "${1:-}" == "--no-build" ]] && build_flag="--no-build"
  log_step "Starting the Compose stack (LOOKOUT_AZURE=${LOOKOUT_AZURE})"
  compose_up "$build_flag"
  wait_for_url "http://localhost:${LOOKOUT_WEB_PORT}/api/v1/meta"
}
