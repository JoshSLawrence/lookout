#!/usr/bin/env bash
# Helpers for the scale demo's tasks, mise-tasks/demo/scale. Source it after
# common.sh and lookout.sh; do not execute it.
#
# The scale demo is compose.yaml's stack with compose.scale.yaml, in fake
# mode, under a Compose project, ports and subnet of its own, filled by
# server/internal/scaledemo's SQL. See "See the UI at scale" in
# CONTRIBUTING.md.
#
# Targets bash 3.2+ (macOS system bash).

[[ -n "${_LOOKOUT_SCALE_LOADED:-}" ]] && return 0
_LOOKOUT_SCALE_LOADED=1

# Where the seed's SQL lives, from the repository's root.
SCALE_SQL_DIR="server/internal/scaledemo"

# use_scale_env -> point this shell's `docker compose` at the scale demo, and
# only at it. Run it from the repository's root. It sets:
#
#   SCALE_PROJECT  the Compose project, LOOKOUT_SCALE_PROJECT or lookout-scale
#   SCALE_STATE    the file of the stack's generated passwords and key
#   SCALE_URL      where the web UI is
#
# It unsets every variable that compose.yaml or compose.scale.yaml reads, so
# that neither .env nor this shell's settings, such as a real mode's
# credentials, reach the stack, and then sets the scale demo's own.
use_scale_env() {
  local name state_dir
  SCALE_PROJECT="${LOOKOUT_SCALE_PROJECT:-lookout-scale}"
  # Only names no other stack has, so the tasks, which stop and remove
  # their project, can't be pointed at another stack, such as lookout-demo.
  [[ "$SCALE_PROJECT" =~ ^lookout-scale([-_][a-z0-9_-]+)?$ ]] ||
    die "LOOKOUT_SCALE_PROJECT is '$SCALE_PROJECT', but the scale demo's tasks only run Compose projects named lookout-scale or lookout-scale-<name>, so they can never stop or remove another stack. Set it to a name such as lookout-scale-2, in lowercase letters, digits, '-' and '_', or unset it for lookout-scale."
  local web="${LOOKOUT_SCALE_WEB_PORT:-18600}" postgres="${LOOKOUT_SCALE_POSTGRES_PORT:-54600}"
  local mailpit="${LOOKOUT_SCALE_MAILPIT_UI_PORT:-18625}" smtp="${LOOKOUT_SCALE_MAILPIT_SMTP_PORT:-18626}"
  # Never a worktree's: they get 172.16.N.0/24 for N from 1 to 254
  # (use_worktree_ports_and_subnet, in lookout.sh).
  local subnet="${LOOKOUT_SCALE_SUBNET:-172.16.255.0/24}"
  local value
  for name in LOOKOUT_SCALE_WEB_PORT LOOKOUT_SCALE_POSTGRES_PORT LOOKOUT_SCALE_MAILPIT_UI_PORT LOOKOUT_SCALE_MAILPIT_SMTP_PORT; do
    value="${!name:-}"
    # No leading zero, which bash's arithmetic reads as octal.
    [[ -z "$value" || ("$value" =~ ^[1-9][0-9]{0,4}$ && "$value" -le 65535) ]] ||
      die "$name is '$value', which isn't a port. Set it to a number from 1 to 65535, or unset it for the default."
  done
  local octet='(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])'
  [[ "$subnet" =~ ^$octet\.$octet\.$octet\.$octet/(1[6-9]|2[0-9])$ ]] ||
    die "LOOKOUT_SCALE_SUBNET is '$subnet', which isn't an IPv4 subnet from /16 to /29. Set it to one no other Docker network overlaps, such as 172.16.0.0/24, which no worktree gets, or unset it for 172.16.255.0/24."

  while IFS= read -r name; do
    unset "$name"
  done < <(grep -ohE '\$\{[A-Za-z_][A-Za-z0-9_]*' compose.yaml compose.scale.yaml | cut -c 3- | sort -u)
  unset COMPOSE_FILE COMPOSE_PROFILES COMPOSE_ENV_FILES COMPOSE_PATH_SEPARATOR COMPOSE_PROJECT_NAME

  state_dir="${XDG_STATE_HOME:-${HOME:?}/.local/state}/lookout/scale-demo"
  SCALE_STATE="$state_dir/$SCALE_PROJECT.env"
  SCALE_URL="http://localhost:$web"

  export COMPOSE_PROJECT_NAME="$SCALE_PROJECT"
  export COMPOSE_FILE="compose.yaml:compose.scale.yaml"
  # The stack's own env file instead of .env, which Compose would read
  # otherwise. use_scale_secrets writes it; until then, an empty one.
  if [[ -s "$SCALE_STATE" ]]; then
    export COMPOSE_ENV_FILES="$SCALE_STATE"
  else
    export COMPOSE_ENV_FILES=/dev/null
  fi
  export LOOKOUT_AZURE=fake
  export LOOKOUT_WEB_PORT="$web" LOOKOUT_POSTGRES_PORT="$postgres"
  export LOOKOUT_MAILPIT_UI_PORT="$mailpit" LOOKOUT_MAILPIT_SMTP_PORT="$smtp"
  export LOOKOUT_COMPOSE_SUBNET="$subnet"
  # Images of its own, so building them changes no other stack's.
  export LOOKOUT_IMAGE_TAG="$SCALE_PROJECT"
}

# require_own_scale_project -> die unless the scale demo's Compose project
# is this checkout's scale demo, or doesn't exist yet: if another checkout
# started it, or any of its containers came from Compose files without
# compose.scale.yaml. use_scale_env's name check is the other guard; both
# hold before any task stops or removes the project.
require_own_scale_project() {
  local others="set LOOKOUT_SCALE_PROJECT to another lookout-scale-<name>, and LOOKOUT_SCALE_WEB_PORT, LOOKOUT_SCALE_POSTGRES_PORT, LOOKOUT_SCALE_MAILPIT_UI_PORT, LOOKOUT_SCALE_MAILPIT_SMTP_PORT and LOOKOUT_SCALE_SUBNET to free ones"
  local containers name files
  require_own_compose_project "Run the scale demo's tasks in that checkout, or run another beside it: $others."
  # Every container with the project's label, whichever files declared it.
  containers="$(docker ps --all --filter "label=com.docker.compose.project=$SCALE_PROJECT" \
    --format '{{.Names}}{{"\t"}}{{.Label "com.docker.compose.project.config_files"}}')" ||
    die "Couldn't list the Compose project $SCALE_PROJECT's containers (see the error above). Check that Docker is running."
  while IFS=$'\t' read -r name files; do
    [[ -n "$name" ]] || continue
    [[ ",$files," =~ [,/]compose\.scale\.yaml, ]] && continue
    [[ -n "$files" ]] || files="no Compose files it names"
    die "The Compose project $SCALE_PROJECT has a container, $name, that Compose started from $files, without compose.scale.yaml, so it isn't a scale demo, and the scale demo's tasks won't change or remove it. To run the scale demo, $others."
  done <<<"$containers"
}

# scale_down WHY -> remove the scale demo's containers, network and volume,
# and its passwords, after checking again that it's this checkout's scale
# demo. Every task that removes it does so here.
scale_down() {
  require_own_scale_project
  log_step "Removing the scale demo $SCALE_PROJECT$1"
  run docker compose down --volumes --remove-orphans
  rm -f "$SCALE_STATE" "$SCALE_STATE.tmp"
}

# use_scale_secrets -> write the stack's database passwords and master key
# to SCALE_STATE, readable only by this user, unless it's there already.
# They're made here, never committed, and only for this stack. Postgres
# takes its passwords when its volume is made, so they last as long as it.
use_scale_secrets() {
  export COMPOSE_ENV_FILES="$SCALE_STATE"
  [[ -s "$SCALE_STATE" ]] && return 0
  require_cmd openssl "Install OpenSSL; it makes the scale demo's passwords."
  (
    umask 077
    mkdir -p "${SCALE_STATE%/*}"
    {
      printf '# The scale demo %s'"'"'s passwords and master key, made by mise run demo:scale.\n' "$SCALE_PROJECT"
      printf '# mise run demo:scale:down removes them with the stack.\n'
      printf 'POSTGRES_PASSWORD=%s\n' "$(openssl rand -hex 24)"
      printf 'POSTGRES_OWNER_PASSWORD=%s\n' "$(openssl rand -hex 24)"
      printf 'POSTGRES_APP_PASSWORD=%s\n' "$(openssl rand -hex 24)"
      printf 'LOOKOUT_MASTER_KEY=%s\n' "$(openssl rand -base64 32)"
    } >"$SCALE_STATE.tmp"
    mv "$SCALE_STATE.tmp" "$SCALE_STATE"
  )
  log_info "Made the stack's passwords and master key, in $SCALE_STATE"
}

# scale_compose_up ARGS... -> compose_up, after checking the scale demo's
# ports under the names they're set by, LOOKOUT_SCALE_*, rather than the
# LOOKOUT_* ones compose_up would name, which the scale demo ignores.
scale_compose_up() {
  local service target name setting
  while read -r service target name setting; do
    # Its own, already published.
    [[ "$(docker compose port "$service" "$target" 2>/dev/null </dev/null || true)" != *":${!name}" ]] || continue
    # require_free_port reads the port from the variable it names.
    printf -v "$setting" '%s' "${!name}"
    require_free_port "$setting" "in the environment"
  done <<'PORTS'
web 8080 LOOKOUT_WEB_PORT LOOKOUT_SCALE_WEB_PORT
postgres 5432 LOOKOUT_POSTGRES_PORT LOOKOUT_SCALE_POSTGRES_PORT
mailpit 8025 LOOKOUT_MAILPIT_UI_PORT LOOKOUT_SCALE_MAILPIT_UI_PORT
mailpit 1025 LOOKOUT_MAILPIT_SMTP_PORT LOOKOUT_SCALE_MAILPIT_SMTP_PORT
PORTS
  compose_up "$@"
}

# scale_has_containers -> whether the scale demo's Compose project has any
# containers, running or not.
scale_has_containers() {
  [[ -n "$(docker compose ps --all --quiet 2>/dev/null)" ]]
}

# scale_has_volume -> whether the scale demo's Postgres volume exists.
scale_has_volume() {
  docker volume inspect "${SCALE_PROJECT}_postgres-data" >/dev/null 2>&1
}

# scale_running -> whether the scale demo's web, api and Postgres run.
scale_running() {
  local running
  running=" $(docker compose ps --status running --format '{{.Service}}' 2>/dev/null | paste -sd ' ' -) "
  [[ "$running" == *" web "* && "$running" == *" api "* && "$running" == *" postgres "* ]]
}

# scale_psql ARGS... -> psql in the scale demo's Postgres container, as the
# owner role, which owns the schema, as migrate does. Over the container's
# socket, which needs no password.
scale_psql() {
  docker compose exec -T postgres psql --no-psqlrc --quiet -v ON_ERROR_STOP=1 \
    --username lookout_owner --dbname lookout "$@"
}

# scale_run_sql FILE -> run one of SCALE_SQL_DIR's files in the scale demo.
scale_run_sql() {
  log_step "Running $SCALE_SQL_DIR/$1"
  scale_psql <"$SCALE_SQL_DIR/$1"
}

# scale_seed_state -> print whether the scale demo's database holds a
# finished seed: seeded, unfinished or unknown. seed.sql commits all of it or
# nothing, and the bootstrap before it makes no Teams, so Teams mean a seed
# that finished. It's unknown when the query fails, as after a migration
# changed what it reads, and when there are no Teams but SCALE_STATE says a
# seed finished (scale_mark_seeded): only an unfinished one may be removed.
scale_seed_state() {
  local teams
  if ! teams="$(scale_psql --tuples-only --no-align -c "SELECT count(*) FROM teams")" || [[ ! "$teams" =~ ^[0-9]+$ ]]; then
    echo unknown
  elif [[ "$teams" -gt 0 ]]; then
    echo seeded
  elif grep -q '^# seeded' "$SCALE_STATE" 2>/dev/null; then
    echo unknown
  else
    echo unfinished
  fi
}

# scale_mark_seeded -> record in SCALE_STATE that the seed finished.
scale_mark_seeded() {
  [[ -s "$SCALE_STATE" ]] || die "The passwords file $SCALE_STATE is gone, so the finished seed can't be recorded in it. If XDG_STATE_HOME changed during the run, set it back and run 'mise run demo:scale'; otherwise, run 'mise run demo:scale --reseed'."
  printf '# seeded %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >>"$SCALE_STATE"
}

# scale_unmark_seeded -> remove any record of a finished seed from
# SCALE_STATE, keeping its passwords, readable only by this user.
scale_unmark_seeded() {
  [[ -f "$SCALE_STATE" ]] || return 0
  (
    umask 077
    rm -f "$SCALE_STATE.tmp"
    # grep finds no other line: 1. It can't read the file: 2, which stops here.
    { grep -v '^# seeded' "$SCALE_STATE" || [[ $? -eq 1 ]]; } >"$SCALE_STATE.tmp"
    mv "$SCALE_STATE.tmp" "$SCALE_STATE"
  )
}

# scale_sign_in JAR IDENTITY -> sign in to the scale demo as IDENTITY, a key
# on the fake sign-in page (operator, member or invitee), keeping the session
# in the cookie file JAR. Prints the session's CSRF token.
scale_sign_in() {
  local jar="$1" key="$2" page link me token
  page="$(curl --silent --show-error --fail --location --cookie-jar "$jar" --cookie "$jar" "$SCALE_URL/api/v1/auth/login")" ||
    die "Couldn't open the fake sign-in page at $SCALE_URL/api/v1/auth/login (see the error above). Check 'docker compose -p $SCALE_PROJECT logs api'."
  # sed, not ${link//&amp;/&}: in bash 5.2, & there stands for what matched.
  # One sed, which, unlike grep, doesn't fail when nothing matches.
  link="$(printf '%s\n' "$page" | sed -n "/data-identity=\"$key\"/{s/.*href=\"\([^\"]*\)\".*/\1/;s/&amp;/\&/g;p;q;}")"
  [[ -n "$link" ]] || die "The fake sign-in page has no identity '$key'. If the fake identities changed (server/internal/auth/fake.go), update mise-tasks/.lib/scale.sh."
  curl --silent --show-error --fail --cookie-jar "$jar" --cookie "$jar" --output /dev/null "$link" ||
    die "Signing in as '$key' failed (see the error above). Check 'docker compose -p $SCALE_PROJECT logs api'."
  me="$(curl --silent --show-error --fail --cookie "$jar" "$SCALE_URL/api/v1/me")" ||
    die "The fake identity '$key' signed in, but Lookout didn't let them in: /api/v1/me refused. The seed may no longer make them an Organization member; check $SCALE_SQL_DIR/seed.sql."
  token="$(printf '%s' "$me" | jq -r '.csrfToken // empty')"
  [[ -n "$token" ]] || die "/api/v1/me answered with no csrfToken for '$key'. If the API changed, update mise-tasks/.lib/scale.sh."
  printf '%s\n' "$token"
}

# scale_api JAR TOKEN METHOD PATH [JSON] -> call the scale demo's API in the
# session in JAR. A 409, which says it exists already, counts as done.
scale_api() {
  local jar="$1" token="$2" method="$3" path="$4" body="${5:-}" out code
  make_tmpdir out
  code="$(curl --silent --show-error --cookie "$jar" --request "$method" \
    --header "X-Lookout-CSRF: $token" --header 'Content-Type: application/json' \
    ${body:+--data "$body"} --output "$out/body" --write-out '%{http_code}' "$SCALE_URL$path")" ||
    die "$method $path failed (see the error above). Check 'docker compose -p $SCALE_PROJECT logs api'."
  if [[ "$code" != 2* && "$code" != 409 ]]; then
    die "$method $path answered $code: $(cat "$out/body"). If the API changed, update the bootstrap in mise-tasks/.lib/scale.sh, and the test's copy of it in $SCALE_SQL_DIR/scaledemo_test.go."
  fi
  log_debug "$method $path -> $code"
}

# scale_bootstrap -> make, through the API as the fake Platform operator,
# what the seed needs and only the API can make, as it encrypts their client
# secrets: the Organizations, the fake Entra tenants, Key Vault connections
# and the Mail connection. The client secrets are the fake Graph's public
# ones (server/internal/azure/fakegraph.go). TestSeedApplies makes the same
# by hand: keep the two in step.
scale_bootstrap() {
  local work jar token
  make_tmpdir work
  jar="$work/cookies"
  log_step "Making the Organizations and connections through the API, as Avery Operator"
  token="$(scale_sign_in "$jar" operator)"
  api() { scale_api "$jar" "$token" "$@"; }

  api POST /api/v1/platform/organizations '{"name":"Contoso","slug":"contoso"}'
  api POST /api/v1/platform/organizations '{"name":"Fabrikam Partners","slug":"fabrikam-partners"}'
  api POST /api/v1/platform/organizations '{"name":"Northwind Labs","slug":"northwind-labs"}'

  local tenant id name client secret sign_in
  while IFS='|' read -r id name client secret sign_in; do
    tenant="$(jq -nc --arg id "$id" --arg name "$name" --arg client "$client" --arg secret "$secret" --argjson signIn "$sign_in" \
      '{tenantId: $id, displayName: $name, clientId: $client, clientSecret: $secret, usersMaySignIn: $signIn}')"
    api POST /api/v1/orgs/contoso/entra-tenants "$tenant"
  done <<'TENANTS'
ec843c53-e1e9-48c9-92cf-65c23f43a754|Contoso|5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2|fake-contoso-connection-secret|true
2f6a9c1e-5b7d-4e3a-8c0f-9d1b2a3c4e5f|Fabrikam|6c1d2e3f-4051-4b62-9c73-d8e9f0a1b2c3|fake-fabrikam-connection-secret|false
7c3e5a9d-2b4f-4d6e-a1c8-3f5b7d9e1a2c|Tailspin Toys|7d2e3f40-5162-4c73-8d84-e9f0a1b2c3d4|fake-tailspin-connection-secret|false
4e8b2d6f-9a1c-4f3e-b7d5-0c2a6e8f1b3d|Contoso Customers (B2C)|8e3f4051-6273-4d84-9e95-f0a1b2c3d4e5|fake-contoso-customers-connection-secret|false
TENANTS

  # The fake Key Vault accepts any connection.
  local n=0
  while IFS= read -r name; do
    n=$((n + 1))
    api POST /api/v1/orgs/contoso/key-vault-connections "$(jq -nc --arg name "$name" --arg n "$(printf '%012d' "$n")" \
      '{displayName: $name, tenantId: "0a1b2c3d-0000-4000-8000-\($n)", clientId: "1a1b2c3d-0000-4000-8000-\($n)", clientSecret: "fake-kv-connection-secret"}')"
  done <<'VAULTS'
Platform vault writer
Payments production vaults
Northwind subsidiary Key Vault writer for the EMEA data platform migration
Identity team
Legacy CRM vaults
Data platform (West Europe)
VAULTS

  api PUT /api/v1/orgs/contoso/mail-connection \
    '{"tenantId":"ec843c53-e1e9-48c9-92cf-65c23f43a754","clientId":"2a1b2c3d-0000-4000-8000-000000000001","senderMailbox":"lookout@contoso.example","clientSecret":"fake-mail-connection-secret"}'
  log_ok "Made 3 Organizations, 4 Entra tenants, 6 Key Vault connections and a Mail connection"
}

# scale_check_personas -> sign in as each persona, and fail if Lookout
# doesn't let one in.
scale_check_personas() {
  local work key
  make_tmpdir work
  log_step "Checking that each persona can sign in"
  for key in operator member invitee; do
    scale_sign_in "$work/$key" "$key" >/dev/null
  done
  log_ok "Avery, Blake and Dana can sign in"
}

# scale_summary -> say where the scale demo is and how to sign in.
scale_summary() {
  local postgres="${LOOKOUT_POSTGRES_PORT:-}" mailpit="${LOOKOUT_MAILPIT_UI_PORT:-}" with
  # The overrides this run had, so the commands below run the same stack.
  with="$(env | grep -E '^LOOKOUT_SCALE_[A-Z_]+=' | sort | sed 's/$/ /' | tr -d '\n')" || with=""
  # Without its passwords file, it has no passwords to show, and can't be rebuilt.
  local passwords="" rebuild=""
  if [[ -s "$SCALE_STATE" ]]; then
    passwords=", passwords in $SCALE_STATE"
    rebuild="'${with}mise run demo:scale --build' to rebuild it from this checkout, keeping its data,
"
  fi
  cat >&2 <<EOF

${C_BOLD}The scale demo is on $SCALE_URL${C_RESET} (Compose project $SCALE_PROJECT, fake mode, worker off)

Open it and pick an identity on the fake sign-in page:
  Avery Operator  Platform operator and Contoso's Organization admin: the
                  whole Organization, ~10,000 members, 5,000 app registrations
  Blake Member    Team owner: Payments Platform (~500 members, 420 app
                  registrations) and one more; a member of two other Teams
  Dana Invitee    A member of three Teams, from Fabrikam; in two
                  Organizations, so she has the Organization switcher
Robin and Mallory are turned away unless invited, and Casey always is.
To switch persona, open $SCALE_URL/api/v1/auth/login.

Mailpit: http://localhost:$mailpit. Postgres: 127.0.0.1:$postgres$passwords.
Run '${with}mise run demo:scale' again to re-date its syncs and rotations in progress,
$rebuild'${with}mise run demo:scale --reseed' to start over, and
'${with}mise run demo:scale:down' to remove it.
EOF
}
