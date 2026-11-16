#!/usr/bin/env bash
# Creates Lookout's two database roles in the Compose Postgres. The postgres
# image runs it once, when it initializes an empty data volume, as the
# superuser POSTGRES_USER; an existing volume never runs it again (see
# "Upgrading to separate database roles" in docs/self-hosting.md).
#
# - lookout_owner owns the schema. Only `lookout migrate` connects as it.
# - lookout_app is what api and worker connect as. It may use the schema but
#   not create anything in it; migrate grants it the DML it needs.
#
# This is the same SQL as "Database roles" in docs/self-hosting.md: keep the
# two in step.
set -euo pipefail

: "${POSTGRES_OWNER_PASSWORD:?set POSTGRES_OWNER_PASSWORD for the postgres service}"
: "${POSTGRES_APP_PASSWORD:?set POSTGRES_APP_PASSWORD for the postgres service}"

# psql substitutes :'name' with the variable's value as a quoted literal, so
# the passwords need no escaping here.
psql --no-psqlrc -v ON_ERROR_STOP=1 \
  --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
  -v owner_password="$POSTGRES_OWNER_PASSWORD" \
  -v app_password="$POSTGRES_APP_PASSWORD" <<'SQL'
CREATE ROLE lookout_owner LOGIN PASSWORD :'owner_password';
CREATE ROLE lookout_app LOGIN PASSWORD :'app_password';
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA public TO lookout_owner;
GRANT USAGE ON SCHEMA public TO lookout_app;
SQL
