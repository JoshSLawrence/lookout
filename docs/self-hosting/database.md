# Database roles

Lookout connects to Postgres as two roles, so that the running app can't
change its own schema, or switch off the trigger that keeps the audit log
append-only:

| Role           | Default name    | Connects as it                                            | What it may do |
| -------------- | --------------- | --------------------------------------------------------- | -------------- |
| The owner role | `lookout_owner` | `migrate`, through `LOOKOUT_MIGRATE_DATABASE_URL`         | Owns every table, and creates and changes them. |
| The app role   | `lookout_app`   | `api` and `worker`, through `LOOKOUT_DATABASE_URL`        | Reads and writes rows. On the audit log it may only insert and read. It owns nothing, so it can't alter or drop a table, function or trigger. |

Neither is a superuser. Lookout never creates roles, so it never needs
administrator credentials: you create the two roles once, and each `migrate`
run grants the app role its privileges on every table, revoking anything else
it holds on them. If the app role isn't called `lookout_app`, name it in
`LOOKOUT_DATABASE_APP_ROLE`. As they start, `api` and `worker` check the role
they connect as, and refuse to start if it is a superuser, owns a table, the
schema or the database, may create objects in the schema, or could change the
audit log.

Lookout's search needs two extensions that ship with PostgreSQL, `pg_trgm`
and `unaccent`. Neither role may create an extension, so whoever creates the
roles creates them too, in Lookout's database, as below; `migrate` stops
before changing anything if they're missing, and says what to run.

River, the job queue, reindexes its jobs table every night from `worker`.
`migrate` grants the app role the `MAINTAIN` privilege (Postgres 17 and
later) on that table alone for it, which allows reindexing, vacuuming and
locking it, but not altering it. If `worker` stops mid-reindex, it leaves
behind an invalid index ending `_ccnew` or `_ccold` that only the owner role
may drop, and River skips reindexing while it's there. Each `migrate` run
drops it.

**With Docker Compose**, `compose.yaml`'s Postgres creates both roles and the
extensions itself, with the passwords in `POSTGRES_OWNER_PASSWORD` and
`POSTGRES_APP_PASSWORD`, when it first creates its data volume. A volume
created before the roles existed needs
[upgrading](upgrading.md#upgrading-to-separate-database-roles), and one created before
the extensions did needs [them added](upgrading.md#upgrading-to-the-search-extensions).

**With your own Postgres**, such as a managed one, connect to Lookout's
database with `psql` as an administrator (`CREATE DATABASE lookout;` first if
it doesn't exist) and run the SQL below. `\password` prompts for each role's
password without echoing it, so it stays out of your shell history; generate
passwords with `openssl rand -hex 32`.

```sql
CREATE ROLE lookout_owner LOGIN;
CREATE ROLE lookout_app LOGIN;
\password lookout_owner
\password lookout_app
-- Only the owner role may create objects in the schema. (Postgres 15 and
-- later already deny it to everyone else.)
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE, CREATE ON SCHEMA public TO lookout_owner;
GRANT USAGE ON SCHEMA public TO lookout_app;
-- Search's extensions, which neither role may create.
CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public;
CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;
```

Run it as the database's owner, such as the administrator that created it;
if Postgres warns `no privileges were granted`, you aren't. On a managed
PostgreSQL, allow both extensions first, as the service asks: on Azure
Database for PostgreSQL, add `pg_trgm` and `unaccent` to the
`azure.extensions` server parameter, keeping what's already in it. Don't make either
role the database's owner: the owner of the database owns schema `public`,
so it could drop the audit log, and `api` and `worker` refuse to start as it.

Then give `migrate` the owner role's URL and `api` and `worker` the app
role's, and run `migrate` before starting them.

**With the Helm chart**, its optional role setup Job can run this SQL for
you, extensions included, on the first install: see
[Running on Kubernetes](kubernetes.md).
