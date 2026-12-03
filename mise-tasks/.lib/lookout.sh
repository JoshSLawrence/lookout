#!/usr/bin/env bash
# Lookout-specific helpers for mise file tasks. Source it after common.sh;
# do not execute it.
#
# Targets bash 3.2+ (macOS system bash).

[[ -n "${_LOOKOUT_LIB_LOADED:-}" ]] && return 0
_LOOKOUT_LIB_LOADED=1

# shellcheck source=mise-tasks/.lib/limit.sh
source "${BASH_SOURCE[0]%/*}/limit.sh"

# load_env -> export the variables in .env, if it exists, then fill in the
# defaults the dev tasks need, which are a linked worktree's own for its ports
# and its Compose subnet. Values already in the environment win over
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
  use_worktree_ports_and_subnet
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
}

# use_worktree_ports_and_subnet -> export the host ports and the Compose
# network's subnet, LOOKOUT_COMPOSE_SUBNET, that aren't set yet. A linked git
# worktree gets its own, from its number, so its stack runs beside the others'.
# The main checkout and CI get the ports and subnet that are compose.yaml's
# defaults.
use_worktree_ports_and_subnet() {
  local number="" base name default offset derived=false
  for name in LOOKOUT_WEB_PORT LOOKOUT_POSTGRES_PORT LOOKOUT_API_PORT LOOKOUT_WORKER_PORT \
    LOOKOUT_MAILPIT_UI_PORT LOOKOUT_MAILPIT_SMTP_PORT LOOKOUT_COMPOSE_SUBNET; do
    [[ -z "${!name:-}" ]] || continue
    worktree_number number
    break
  done
  # Below the ports that systems hand out (from 32768 on Linux and 49152 on
  # macOS), and above those that services have by convention. 16 each, as the
  # component gallery's is 15 above web's (web/playwright.config.ts).
  [[ -z "$number" ]] || base="$((20000 + number * 16))"
  while read -r name default offset; do
    [[ -z "${!name:-}" ]] || continue
    if [[ -n "$number" ]]; then
      export "$name=$((base + offset))"
      derived=true
    else
      export "$name=$default"
    fi
  done <<'PORTS'
LOOKOUT_WEB_PORT 8080 0
LOOKOUT_POSTGRES_PORT 54329 1
LOOKOUT_API_PORT 8081 2
LOOKOUT_WORKER_PORT 8082 3
LOOKOUT_MAILPIT_UI_PORT 8025 4
LOOKOUT_MAILPIT_SMTP_PORT 1025 5
PORTS
  [[ -n "$number" ]] || return 0
  if [[ "$derived" == true ]]; then
    log_info "Using this worktree's ports: web $LOOKOUT_WEB_PORT, Postgres $LOOKOUT_POSTGRES_PORT, API $LOOKOUT_API_PORT, worker $LOOKOUT_WORKER_PORT, Mailpit $LOOKOUT_MAILPIT_UI_PORT and $LOOKOUT_MAILPIT_SMTP_PORT (SMTP)"
  fi
  if [[ -z "${LOOKOUT_COMPOSE_SUBNET:-}" ]]; then
    # 1 to 254, so 172.16.0.0/24 and 172.16.255.0/24, the scale demo's
    # (scale.sh), are never a worktree's.
    export LOOKOUT_COMPOSE_SUBNET="172.16.${number}.0/24"
    log_info "Using the Compose subnet ${LOOKOUT_COMPOSE_SUBNET}"
  fi
}

# worktree_number VARNAME -> assign to VARNAME a number from 1 to 254 that no
# other linked git worktree on this machine has, 123 aside, or nothing in the
# main checkout and in CI. A worktree keeps its number for as long as it
# exists: it's a file in what this machine's checkouts share (machine.pl). It
# starts from one that the directory's name gives.
worktree_number() {
  local root git_dir common_dir n own state=""
  [[ -z "${CI:-}" ]] || return 0
  root="$(project_root)"
  git_dir="$(git -C "$root" rev-parse --path-format=absolute --git-dir 2>/dev/null)" || return 0
  common_dir="$(git -C "$root" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" || return 0
  [[ "$git_dir" != "$common_dir" ]] || return 0
  n="$(basename "$root" | cksum | cut -d ' ' -f 1)"
  n=$((n % 254 + 1))
  # Without 123, whose subnet is compose.yaml's default, there are 253.
  [[ "$n" -le 123 ]] || n=$((n - 1))
  if machine_state_dir state worktrees && own="$(machine_pl number "$state" "$git_dir" 1 253 "$n")"; then
    n="$own"
  else
    log_warn "This worktree's ports and subnet may be another's too (see above for why). If they clash, set them in .env."
  fi
  [[ "$n" -lt 123 ]] || n=$((n + 1))
  printf -v "$1" '%s' "$n"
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
# `docker compose down` without -v is still reused. HINT, if given, replaces
# the advice on what to do about it.
require_own_compose_project() {
  local root containers project dir hint="${1:-}"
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
    [[ -n "$hint" ]] || hint="Unset COMPOSE_PROJECT_NAME, so each checkout uses its own directory's name, or set a name no other checkout uses. If that checkout no longer needs its stack, stop it there with 'docker compose down --remove-orphans', which stops the Go tests' Postgres too."
    die "The Compose project '$project' belongs to another checkout, $dir, not this one ($root). $hint"
  done < <(printf '%s\n' "$containers" | sort -u)
}

# require_free_port NAME [WHERE] -> die if something on this machine listens
# on the port that the variable NAME says. WHERE says where to set NAME: "in
# .env or the environment", unless given.
require_free_port() {
  local port="${!1}" where="${2:-in .env or the environment}" holder
  (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null || return 0
  holder="$(docker ps --filter "publish=$port" --format '{{.Names}}' 2>/dev/null | paste -sd ' ' -)" || holder=""
  if [[ -n "$holder" ]]; then
    holder="the container $holder"
  else
    holder="another program ('lsof -nP -iTCP:$port -sTCP:LISTEN' shows which)"
  fi
  die "Port $port, which is $1, is taken. Set $1 to a free port, $where. What has it is $holder: stop that only if it's yours."
}

# require_free_ports SERVICES... -> die if a port that compose.yaml's SERVICES,
# or all of them, would publish is taken, unless by this project's own.
require_free_ports() {
  local enabled service target name wanted=" $* "
  [[ "${COMPOSE_FILE:-}" != compose.go-test.yaml ]] || return 0
  enabled=" $(docker compose config --services | paste -sd ' ' -) " ||
    die "Couldn't read the Compose configuration (see the error above)."
  while read -r service target name; do
    [[ "$enabled" == *" $service "* ]] || continue
    [[ $# -eq 0 || "$wanted" == *" $service "* ]] || continue
    # Only the tests publish the API.
    [[ "$service" != api || "${COMPOSE_FILE:-}" == *compose.test.yaml* ]] || continue
    [[ "$(docker compose port "$service" "$target" 2>/dev/null </dev/null || true)" != *":${!name}" ]] || continue
    require_free_port "$name"
  done <<'PORTS'
web 8080 LOOKOUT_WEB_PORT
postgres 5432 LOOKOUT_POSTGRES_PORT
api 8081 LOOKOUT_API_PORT
mailpit 8025 LOOKOUT_MAILPIT_UI_PORT
mailpit 1025 LOOKOUT_MAILPIT_SMTP_PORT
PORTS
}

# compose_up ARGS... -> `docker compose up --detach --wait ARGS...`, after
# checking that the Compose project belongs to this checkout, and that its
# ports are free.
compose_up() {
  local arg
  local services=()
  require_cmd docker "Install Docker Desktop or Docker Engine with the Compose plugin."
  require_own_compose_project
  for arg in "$@"; do
    [[ "$arg" == -* ]] || services+=("$arg")
  done
  require_free_ports "${services[@]+"${services[@]}"}"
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

# The Playwright projects of the component gallery, an extended regex: they
# need no stack, as they run against a Vite dev server of their own
# (web/playwright.config.ts).
GALLERY_PROJECTS='components|components-visual'
# The Playwright projects that render in the pinned screenshot browser: the
# visual ones, and the scale test, which measures there.
SCREENSHOT_PROJECTS='.*visual|scale'

# A run's projects decide what it needs. They come from the arguments of a
# shard (shard_projects) or from the JSON list of the tests (listed_projects),
# never from Playwright's text output.

# shard_projects ARGS -> the projects a shard's Playwright arguments, in the
# file ARGS one a line, as `e2e-shards.ts plan` prints them, name, one a line.
shard_projects() {
  sed -n 's/^--project=//p' "$1"
}

# listed_projects LIST -> the projects of the tests in LIST, a JSON report
# that list_tests wrote, one a line. Run it from web/.
listed_projects() {
  node scripts/e2e-shards.ts projects "$1"
}

# gallery_projects_only PROJECTS -> whether PROJECTS, one a line, are all the
# component gallery's, so their tests need no stack. None isn't.
gallery_projects_only() {
  [[ -n "$1" ]] || return 1
  ! grep -qvE -- "^($GALLERY_PROJECTS)\$" <<<"$1"
}

# needs_screenshot_browser PROJECTS -> whether any of PROJECTS, one a line,
# renders in the pinned screenshot browser.
needs_screenshot_browser() {
  grep -qE -- "^($SCREENSHOT_PROJECTS)\$" <<<"$1"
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
