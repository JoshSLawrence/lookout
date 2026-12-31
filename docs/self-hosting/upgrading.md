# Upgrading

1. Read the release notes.
2. [Back up](operations.md#backups) Postgres.
3. Run the new release's `migrate` to completion.
4. Roll out the new `api`, `worker` and `web`, letting the old ones
   [stop in their own time](operations.md#stopping-and-restarting).

With the Helm chart, `helm upgrade` does steps 3 and 4, in order.

0.1.0 was the first release. If you ran a
build of `main` from before 0.1.0, read
[From a build before 0.1.0](#from-a-build-before-010) first.

Migrations are strictly ordered and only move forward. Each release's
`migrate` holds every migration up to that release, numbered, and applies the
ones the database hasn't had, in order, under a Postgres advisory lock, so
skipping releases is fine and two runs at once are safe. It refuses to run if
the database lacks a migration older than the newest one it has had, which
means the database was migrated by a build with a different history, such as
an unreleased branch. There are no down migrations in normal operation:
don't run an older release against a database a newer one has migrated. To go
back, restore the backup from step 2.

The old `api` and `worker` keep running while `migrate` runs, unless a
release's notes, or a section below, say to stop them first. `api` and
`worker` refuse to start until `migrate` has run. Signed in, the Help menu at the top right shows the
running version, with `LOOKOUT_PROJECT_LINKS` on or off; each command also
logs it as it starts. It isn't shown to
anyone who isn't signed in.

## From a build before 0.1.0

Skip this if your deployment began with 0.1.0 or later: its database has had
all of these from the start. Otherwise, each section says what one change
asks of a deployment that predates it. Read those for the migrations your
database hasn't had, before you run the new `migrate`. The one most likely to
stop you is [the search extensions](#upgrading-to-the-search-extensions),
which need a command run once, as the database superuser.

### Upgrading to key check values

The first `api` or `worker` to start on a release with key check values
(ADR-0011) records one for each master key version in its keyring, and
trusts the keyring it's given to do so, with one safeguard: if client
secrets are already stored under a version, at least one of them must
decrypt with that version's key. Start it with the keyring you've been
running, unchanged.

### Upgrading to the filterable audit log

Migration 00024 records, for each audit log entry, the app registration,
Team and Entra tenant it relates to, so the audit log can be filtered by
them, and fills them in for the entries already there. Upgrade to it with
`api` and `worker` stopped:

1. [Back up](operations.md#backups) Postgres.
2. Stop `api` and `worker`.
3. Run the new release's `migrate` to completion.
4. Start the new `api`, `worker` and `web`.

An old `api` or `worker` that's still running doesn't know the new columns,
so every entry it writes between `migrate` finishing and its own restart
keeps no related objects for good: the backfill has already run, and the
audit log is append-only. Those entries are still in the audit log, but
filtering by app registration, Team or Entra tenant leaves them out.

00024 fills in the existing entries and builds 8 indexes in one
transaction, holding an ACCESS EXCLUSIVE lock on the audit log until it
commits. Nothing can read or write the audit log meanwhile, so every change
that writes an audit entry waits for it. It takes longer the more entries the
audit log has; plan the downtime accordingly.

### Upgrading to the setting for unregistered vaults

Migration 00044 adds an Organization setting: whether a Rotation binding may
be created on a vault that isn't registered, or moved to one, and the
connection Lookout reaches it with
([Unregistered vaults](../setup/key-vault.md#unregistered-vaults)). Organizations
that exist, and their bindings, are unchanged: unregistered vaults stay
allowed, with the Entra connection of each app registration's own Entra
tenant. An Organization created from now on starts with Registered vaults
only.

Don't change the setting, or rely on it, until no old `api` or `worker` is
running. Neither knows it: an old `api` still lets bindings use unregistered
vaults whatever the setting says, records no connection on them, and creates
Organizations that allow them, and an old `worker` reaches every unregistered
vault with the app registration's own Entra tenant's connection.

### Upgrading to Key Vault connections

Migration 00045 adds Key Vault connections
([Key Vault connections](../setup/key-vault.md#key-vault-connections)). It
changes nothing that exists.

What the API takes changes. Registering a Registered vault, changing one
(`PATCH`), and the setting for unregistered vaults name the connection as an
object, `{"kind": "entra", "id": "<Entra tenant's ID>"}` or `{"kind":
"key_vault", "id": "<Key Vault connection's ID>"}`. It's `connection` on a
vault, in place of `entraTenantId`, and `unregisteredVaultConnection` in the
setting, where `id` is in place of `entraTenantId`. A script that still sends the old fields gets 400 and changes nothing,
as does a browser tab that was open before the upgrade: change the script, and
reload the tab. A vault's connection, as the API returns it, gains `id`.

Don't add one until no old `api` or `worker` is running. Neither knows them:
an old `worker` fails the rotations of bindings on a Registered vault that's
reached with one, and reaches the unregistered vault of a binding that
recorded one with the Entra connection of its app registration's own Entra
tenant instead; an old `api` can't show such a vault, and lets a Team claim
the connection's app registration. For the same reasons, migrating down past
it is refused while one is in use.

### Upgrading to Key Vault connections' self-rotation

Migration 00046 lets Lookout rotate Key Vault connections' client secrets
itself ([Its client secret's rotation](../setup/key-vault.md#its-client-secrets-rotation)).
It's on for each one you already have: once the new `worker` runs, it rotates
those whose Entra tenant is registered in the same Organization, when they're
due and the Entra connection may write to the app registration. For the rest,
it starts to email Organization admins that it can't, with Expiry warnings or
weekly reminders. Turn self-rotation off on a connection's card, or on a Key
Vault connection's page, to keep
replacing its client secret by hand.

Once `migrate` has run, the connections' app registrations count as managed,
though nothing rotates until the new `worker` runs: an old `worker` creates no
self-rotation for a Key Vault connection. If one has a self-rotation, because
the new `worker` created it, or someone turned it off or on through the new
`api`, an old `worker` queues looks at it too, and fails those it picks up,
with `unknown connection "key_vault"`, changing nothing; they're tried again,
and work once the new `worker` picks one up. Don't change the master
key until no old `worker` is running: one that starts while a Key Vault
connection's new client secret is pending under another key refuses to start,
with the same message, until a new one finishes it. A client secret entered
through an old `api` is kept, even in the middle of a rotation: at its next
look, within 15 minutes, the new `worker` drops a new client secret that was
pending, and starts afresh with the one entered. Until then the card shows the
old one's expiry.

### Upgrading to the propagation wait

Migration 00047 only adds columns. From then on, a rotation of a Rotation
binding waits 12 minutes before it writes to Key Vault
([Rotations and the propagation wait](configuration.md#rotations-and-the-propagation-wait)):
set `LOOKOUT_ROTATION_PROPAGATION_WAIT` for `api` and `worker` first to choose
another time. The new `api` and `worker` queue rotations on the `rotations`
queue, which an old `worker` doesn't run: they run once the new `worker` does.

A deployment built from `main` that already runs with the default wait has it
rise from 10 to 12 minutes: set `LOOKOUT_ROTATION_PROPAGATION_WAIT=10m` for
`api` and `worker` to keep the old one.

If you go back to an older release, restore the backup, as
[above](#upgrading): that takes the jobs with it. If you run an older release
against the upgraded database instead, which isn't supported, it never runs the
jobs left on the `rotations` queue, and those stop it queueing other rotations
of the same bindings. Move them to the queue it runs, with both `worker`s
stopped, as the app role:

```sql
UPDATE river_job SET queue = 'default'
WHERE queue = 'rotations' AND state IN ('available', 'pending', 'retryable', 'running', 'scheduled');
```

`running` takes in those a `worker` was killed in the middle of, which are
rescued into the queue they were on, by the older release about an hour after
they began. The new
release runs the jobs of both queues, so moving them back isn't needed.

### Upgrading to the fallback to a connection's previous client secret

Migration 00048 lets Lookout keep a connection's previous client secret,
encrypted, for an hour after a self-rotation, and use it while Entra doesn't
accept the new one everywhere
([ADR-0014](../adr/0014-previous-connection-client-secret-kept-for-an-hour.md)).
There's nothing to do. Until the new `api` and `worker` run, a self-rotation
keeps none, and calls from an old one don't fall back. A client secret entered
through an old `api` ends the fallback, as through a new one.

### Upgrading to Team default Key Vaults

Migration 00062 retires app registration defaults: a new Rotation binding
starts from its Team's defaults instead. For each Team whose app
registration defaults all name the same vault, that vault becomes the Team's
default Key Vault, unlocked, unless the Team has one already; the rest is
dropped, and the audit log records each one removed, with all it held, as
the system. No Rotation binding changes, and none rotates at another time.

The migration drops the table an old `api` reads, so upgrade with `api`
stopped:

1. [Back up](operations.md#backups) Postgres.
2. Stop `api`.
3. Run the new release's `migrate` to completion.
4. Start the new `api`, `worker` and `web`.

An old `api` that's still running fails to show an app registration's page,
to list what locking an Organization default would clear or Lock one, and to
release an app registration, from `migrate` finishing to its own restart.
`worker` doesn't read the table, so it may keep running.

With the Helm chart, `migrate` is a `pre-upgrade` hook, which runs while the
old `api` pods still serve. Scale `api` to none first, then run `helm upgrade`
with the same arguments as ever: it sets the chart's own replicas again, which
brings the new `api` up once `migrate` is done.

```sh
kubectl scale deployment <release>-api --replicas=0 -n <namespace>
```

If the `migrate` hook fails, the upgrade stops there and `api` stays at none:
scale it back up to the replicas you run, with
`kubectl scale deployment <release>-api --replicas=<n> -n <namespace>`, or
roll back with `helm rollback`, once you've seen why.

Or upgrade as usual, and expect those errors from the old `api` pods until
they're rolled.

### Upgrading to Rotation bindings that keep their numbers

A Rotation binding now has its own Lifetime, Rotation, Grace period and email
timings, and no change to a default, a Lock or the longest Lifetime changes
one that exists
([ADR-0016](../adr/0016-bindings-keep-their-rotation-schedule.md)). Migration
00089 gives each one the values it uses that day, so none rotates at another
time. The exception is a binding that a lowered longest Lifetime had stopped:
it rotates again, with its own Lifetime.

The migration drops what an old `api` and `worker` read those values from.
From `migrate` finishing to their own restart, an old `api` fails to list app
registrations and to save some Rotation bindings, defaults and Transfers, and
an old `worker` starts no due rotation, email or clean-up; the new one does
them. A rotation already in progress can fail at its last step, with its
client secret written to Key Vault: the new `worker` finds it there and
records it. So upgrade as usual, and expect those errors until both are
replaced, or stop `api` and `worker` before step 3 of [Upgrading](#upgrading).

The API changes in ways its clients have to follow: a Rotation binding has
`schedule` and `defaults` in place of `overrides`, `effective` and `sources`,
and creating or changing one takes all five values, in `schedule`.

To move the bindings that exist to a new default, or to hold them to a Lock or
a lower longest Lifetime, open **Defaults** and press **Review them** under the
Organization defaults. Filter the list to the value, select all that match, and
**Update to current defaults…** with that value alone. The ones that become due
rotate as any due one does: they wait in the same queue, and each `worker`
rotates 25 at a time. The dialog says how many that is before you start.
Migration 00090 adds this action. Migrating back down past it deletes the
records of those it has done, not what they changed.

### Upgrading to separate database roles

A deployment set up before Lookout split its
[database roles](database.md) connects everything as one role, which
owns the tables: with Compose, the superuser `lookout`. Once upgraded,
`migrate` refuses to run until the app role exists, and `api` and `worker`
refuse to start as a role that owns tables. Upgrade once, with `api` and
`worker` stopped.

**With Docker Compose:**

1. [Back up](operations.md#backups) Postgres, and check out the new release.
2. Add `POSTGRES_OWNER_PASSWORD` and `POSTGRES_APP_PASSWORD` to `.env`: two
   new long random passwords, such as `openssl rand -hex 32` prints.
3. Stop `api` and `worker`, and recreate Postgres with the new settings. Its
   volume, and your data, stay.

   ```sh
   docker compose stop api worker
   docker compose up -d --wait --no-deps postgres
   ```

4. Create the roles, with the script a new volume runs, then hand the owner
   role Lookout's tables with the SQL below:

   ```sh
   docker compose exec postgres /docker-entrypoint-initdb.d/10-lookout-roles.sh
   docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U lookout -d lookout <<'SQL'
   <the SQL below>
   SQL
   ```

5. Start everything, with the same `docker compose up -d` you normally use.
   `migrate` now connects as `lookout_owner` and grants `lookout_app` its
   privileges, and `api` and `worker` connect as `lookout_app`.

A development stack whose data you don't need can start afresh instead:
`docker compose down --volumes`.

**With your own Postgres**, such as a managed one, where the role Lookout
used until now (`lookout_legacy` below) owns the database and its tables:

1. [Back up](operations.md#backups) Postgres, and stop `api` and `worker`.
2. Connect to Lookout's database with `psql` as an administrator that may
   create roles and databases and holds ADMIN OPTION on the legacy role. On
   Postgres 16 and later, that normally means the administrator that created
   the legacy role. Run everything below in that one session. First, act for
   the legacy role, which owns the database and its tables:

   ```sql
   -- The role Lookout connected as until now.
   \set legacy lookout_legacy
   GRANT :"legacy" TO CURRENT_USER;
   ```

   If Postgres refuses that, you lack ADMIN OPTION on the legacy role.
   Nothing has changed yet: connect as an administrator that has it, or a
   superuser, and start this step again.

3. Create the new roles, and act for the owner role too:

   ```sql
   CREATE ROLE lookout_owner LOGIN;
   CREATE ROLE lookout_app LOGIN;
   \password lookout_owner
   \password lookout_app
   -- Act for the owner role too, to hand it the tables.
   GRANT lookout_owner TO CURRENT_USER;
   REVOKE CREATE ON SCHEMA public FROM PUBLIC;
   GRANT USAGE, CREATE ON SCHEMA public TO lookout_owner;
   GRANT USAGE ON SCHEMA public TO lookout_app;
   ```

4. Run the SQL below, which hands the tables to `lookout_owner`.
5. Take the database from the legacy role too, since its owner owns schema
   `public` and could drop the audit log, and drop the legacy role:

   ```sql
   ALTER DATABASE :"DBNAME" OWNER TO CURRENT_USER;
   REVOKE :"legacy", lookout_owner FROM CURRENT_USER;
   -- Refused, changing nothing, if the role still owns anything.
   DROP ROLE :"legacy";
   ```

6. Set `LOOKOUT_MIGRATE_DATABASE_URL` for `migrate` and
   `LOOKOUT_DATABASE_URL` for `api` and `worker` to the new roles' URLs, run
   `migrate`, and start `api` and `worker`.

If Lookout connected as the administrator itself, skip the `GRANT` in step
2, leave `:"legacy",` out of the `REVOKE`, and skip the `ALTER DATABASE` and
`DROP ROLE`.

The SQL hands every table, view, sequence, function and type in the `public`
schema to `lookout_owner`:

```sql
DO $$
DECLARE
  o record;
BEGIN
  FOR o IN
    SELECT format('ALTER %s %s OWNER TO lookout_owner',
                  CASE c.relkind WHEN 'v' THEN 'VIEW' WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END,
                  c.oid::regclass) AS stmt
    FROM pg_class c
    WHERE c.relnamespace = 'public'::regnamespace
      AND c.relkind IN ('r', 'p', 'v', 'S')
      -- Sequences that belong to a column move with their table.
      AND NOT EXISTS (SELECT 1 FROM pg_depend d
                      WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype IN ('a', 'i'))
    UNION ALL
    SELECT format('ALTER ROUTINE %s OWNER TO lookout_owner', p.oid::regprocedure)
    FROM pg_proc p WHERE p.pronamespace = 'public'::regnamespace
    UNION ALL
    SELECT format('ALTER TYPE %s OWNER TO lookout_owner', t.oid::regtype)
    FROM pg_type t WHERE t.typnamespace = 'public'::regnamespace AND t.typtype IN ('e', 'd')
  LOOP
    EXECUTE o.stmt;
  END LOOP;
END $$;
```

### Upgrading to leases that keep their length

Migration 00065 records, with each rotation's hold on its binding (its lease),
how long the hold lasts, from the wait of the `worker` that took it. From then
on, a `worker` with a shorter `LOOKOUT_ROTATION_PROPAGATION_WAIT` never takes
over a rotation that waits longer, and `api` shows it as rotating for as long
as it may run. A hold from before the migration lasts as long as one can, 70
minutes.

**Don't change `LOOKOUT_ROTATION_PROPAGATION_WAIT` in the rollout that applies
this migration.** An old `worker` doesn't record how long its holds last, so
while old and new ones run together, a new one may judge an old one's hold by
a shorter length. Upgrade first, then change the wait in a rollout of its own.

### Upgrading to the search extensions

Migration 00069 adds search, which needs two extensions that ship with
PostgreSQL: `pg_trgm` and `unaccent`. `migrate` connects as the owner role,
which may not create an extension, so each setup's bootstrap creates them as
the database superuser, beside the roles. A new install needs no extra step.
**An install whose bootstrap has already run needs them created once, by
hand, before upgrading.** If they're missing, the new release's `migrate`
stops before changing anything, and prints what to run. What happens then
depends on the setup:

- **With Docker Compose, Lookout is down until you fix it.** `docker compose
  up -d` recreates `api` and `worker` for the new release, and they wait for
  `migrate` to succeed, so they never start. So run the command first.
- **With the Helm chart, the old release keeps running.** `migrate` is a
  hook that runs before anything rolls out, so `helm upgrade` fails and
  changes nothing else.

| Your setup | What to do |
| --- | --- |
| Docker Compose, with the `postgres-data` volume you already have | Run [the Compose command](#search-extensions-with-docker-compose) once |
| Helm, with `database.roleSetup.enabled: true` | Nothing: the role setup Job creates them before `migrate`, on the upgrade. Its password Secrets must still hold the roles' current passwords, as it sets them again. On a managed PostgreSQL, allow both extensions first |
| Helm, with role setup off, its default | Run [the SQL](#search-extensions-on-your-own-or-a-managed-postgresql) once, or turn role setup on for this one upgrade, with the roles' current passwords |
| Your own PostgreSQL, set up from [Database roles](database.md) | Run [the SQL](#search-extensions-on-your-own-or-a-managed-postgresql) once |
| A managed PostgreSQL, such as Azure Database for PostgreSQL | Allow both extensions, then run [the SQL](#search-extensions-on-your-own-or-a-managed-postgresql) once |
| A new install of any of these | Nothing |

Both are safe to run twice, and the release you're running now ignores the
extensions, so run them before you upgrade, while it's still running.

00069 adds a column to `accounts`, `teams` and `app_registrations`, which
rewrites each table, and builds an index on each, in one transaction. It
holds an ACCESS EXCLUSIVE lock on all three until it commits, so nothing can
read or write members, Teams or app registrations meanwhile: sign-in, the
pages that list them and the sync all wait for it. It takes longer the more
rows they have, a few seconds at 200,000; plan the downtime accordingly.
00070 adds one more column to `accounts`, each member's name folded, which
rewrites that table the same way, under the same lock, and rebuilds the
indexes it already has, the trigram index among them; it builds no new one.
00074 does the same to `app_registrations`, each one's name folded: it
rewrites the table and rebuilds its indexes, the trigram index among them,
under an ACCESS EXCLUSIVE lock, so the sync and the pages that list app
registrations wait for it.

The extensions must be in schema `public`. If either is in another, as a
database administrator may have put it, `migrate` stops and says so; move it,
as a superuser, with `ALTER EXTENSION unaccent SET SCHEMA public;` (or
`pg_trgm`), and run `migrate` again.

#### Search extensions with Docker Compose

On the host that runs Compose, in the directory with `compose.yaml`, with
Postgres running (`docker compose up -d --wait --no-deps postgres` starts it
on its own, if it isn't):

```sh
docker compose exec -T postgres psql -U lookout -d lookout -c 'CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public; CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;'
```

This runs `psql` inside the `postgres` container, as `lookout`, the
superuser that Compose's `POSTGRES_USER` names, connected to Lookout's
database, `lookout` (`POSTGRES_DB`). Both are set in `compose.yaml`, not
`.env`; if you edited them there, use yours. It prints `CREATE EXTENSION`
twice, and if they were there already, a notice that each is. Then upgrade as
usual.

#### Search extensions on your own or a managed PostgreSQL

Connect to Lookout's database, the one in `LOOKOUT_MIGRATE_DATABASE_URL`,
with `psql` as a superuser, or as the administrator that owns the database:
the one that ran the [Database roles](database.md) SQL. Not as
`lookout_owner` or `lookout_app`, which may not create extensions. Run:

```sql
CREATE EXTENSION IF NOT EXISTS pg_trgm SCHEMA public;
CREATE EXTENSION IF NOT EXISTS unaccent SCHEMA public;
```

On a managed PostgreSQL, allow both extensions first, as the service asks.
On Azure Database for PostgreSQL, add `pg_trgm` and `unaccent` to the
`azure.extensions` server parameter, keeping the extensions already in it;
its administrator login then runs the SQL. Other services have their own
way: see their documentation.

**With the Helm chart and role setup off**, you can instead set
`database.roleSetup.enabled: true` for this one `helm upgrade`, as
[Running on Kubernetes](kubernetes.md) describes: the Job creates
the extensions as the administrator before `migrate` runs. **It also sets
both roles' passwords again**, from its two Secrets, so they must hold the
roles' current passwords, the ones in `secrets.migrateDatabaseUrl` and
`secrets.databaseUrl`; any other password locks `api`, `worker` and
`migrate` out. If you deleted those Secrets after the install, create them
again with those passwords. Turn role setup off again afterwards, and
delete the Secrets.

#### If `migrate` stopped for the search extensions

It changed nothing. Run the command it printed, then run `migrate` again:
with Compose, the same `docker compose up -d` as before, which also starts
`api` and `worker`, down until then; with the Helm chart, the same `helm
upgrade`.
