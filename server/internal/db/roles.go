package db

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Lookout connects to Postgres as two roles. The owner role owns the schema
// and runs `lookout migrate`, and nothing else. The app role, which api and
// worker connect as, owns nothing: migrate grants it DML on every table and
// SELECT on every view, except that it may only insert into and read the
// audit log, and only read the migration bookkeeping tables. It also holds
// MAINTAIN on River's jobs table, for River's nightly reindex. Since it doesn't own audit_entries, it can't
// ALTER TABLE ... DISABLE TRIGGER to get around the audit log's append-only
// trigger.

// rolesDoc and upgradeDoc point to where the self-hosting guide explains the
// roles, and how to move a deployment that predates them onto them.
const (
	upgradeDoc = `see "Upgrading to separate database roles" in docs/self-hosting/upgrading.md`
	rolesDoc   = `see docs/self-hosting/database.md, and "Upgrading to separate database roles" in docs/self-hosting/upgrading.md if this deployment predates them`
)

// ErrAppRoleTooPrivileged means api or worker connected as a role that could
// change the schema or the audit log.
var ErrAppRoleTooPrivileged = errors.New("the database role has more privileges than api and worker need")

// grantLockID is the advisory lock GrantAppRole holds: "lookoutg" in ASCII.
const grantLockID int64 = 0x6c6f6f6b6f757467

// readOnlyTables are the tables the app role may only read and insert into:
// the append-only audit log, the master key check values (ADR-0011), which
// are written once each, and the migration bookkeeping, which only migrate
// writes. A missing table is skipped.
var readOnlyTables = []struct{ name, revoke string }{
	{"audit_entries", "UPDATE, DELETE"},
	{"master_key_checks", "UPDATE, DELETE"},
	{"goose_db_version", "INSERT, UPDATE, DELETE"},
	{"river_migration", "INSERT, UPDATE, DELETE"},
}

// GrantAppRole gives the app role exactly the privileges api and worker
// need, on every table and sequence in the schema migrate creates. It
// revokes everything first, so it converges whatever the role held before,
// and runs in one transaction, so a running api never sees the gap.
func GrantAppRole(ctx context.Context, pool *pgxpool.Pool, role string) error {
	var exists, isSelf bool
	err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1), $1 = current_user`, role).Scan(&exists, &isSelf)
	if err != nil {
		return fmt.Errorf("look up the app role: %w", err)
	}
	if !exists {
		return fmt.Errorf("the app role %q doesn't exist: create it, or set LOOKOUT_DATABASE_APP_ROLE to its name; %s", role, rolesDoc)
	}
	if isSelf {
		return fmt.Errorf("LOOKOUT_DATABASE_APP_ROLE is %q, the role migrate connects as: migrate must connect as the owner role, through LOOKOUT_MIGRATE_DATABASE_URL, and api and worker as a separate app role; %s", role, rolesDoc)
	}

	// Check first for what the grants can't fix, such as the app role
	// owning a table, which also makes them fail.
	problems, _, moveOwnership, err := roleProblems(ctx, pool, role)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return refuseAppRole(role, problems, moveOwnership)
	}

	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// Concurrent GRANTs on one table can fail with "tuple concurrently
		// updated", so concurrent migrate runs take turns.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", grantLockID); err != nil {
			return err
		}
		var schema string
		if err := tx.QueryRow(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
			return err
		}
		s, r := pgx.Identifier{schema}.Sanitize(), pgx.Identifier{role}.Sanitize()
		// Writes go to tables only: a view runs with its owner's
		// privileges, so writing through one would bypass these grants.
		var tables *string
		if err := tx.QueryRow(ctx, `
			SELECT string_agg(c.oid::regclass::text, ', ')
			FROM pg_class c
			WHERE c.relnamespace = $1::regnamespace AND c.relkind IN ('r', 'p')`, s).Scan(&tables); err != nil {
			return err
		}
		stmts := []string{
			// ALL TABLES includes views.
			"REVOKE ALL ON ALL TABLES IN SCHEMA " + s + " FROM " + r,
			"REVOKE ALL ON ALL SEQUENCES IN SCHEMA " + s + " FROM " + r,
			"GRANT SELECT ON ALL TABLES IN SCHEMA " + s + " TO " + r,
			// Inserting rows into River's jobs table takes the next value of
			// its id sequence.
			"GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA " + s + " TO " + r,
		}
		if tables != nil {
			stmts = append(stmts, "GRANT INSERT, UPDATE, DELETE ON "+*tables+" TO "+r)
		}
		// River's worker reindexes its jobs table's indexes each night,
		// which takes MAINTAIN (Postgres 17 and later): it allows VACUUM,
		// ANALYZE, REINDEX and LOCK, but no ALTER.
		var riverJobs bool
		if err := tx.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", pgx.Identifier{schema, "river_job"}.Sanitize()).Scan(&riverJobs); err != nil {
			return err
		}
		if riverJobs {
			stmts = append(stmts, "GRANT MAINTAIN ON "+pgx.Identifier{schema, "river_job"}.Sanitize()+" TO "+r)
		}
		for _, t := range readOnlyTables {
			var found bool
			if err := tx.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", pgx.Identifier{schema, t.name}.Sanitize()).Scan(&found); err != nil {
				return err
			}
			if found {
				stmts = append(stmts, "REVOKE "+t.revoke+" ON "+pgx.Identifier{schema, t.name}.Sanitize()+" FROM "+r)
			}
		}
		for _, stmt := range stmts {
			if _, err := tx.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("%s: %w", stmt, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("grant the app role %q its privileges: check that migrate connects as the role that owns Lookout's tables; %s: %w", role, rolesDoc, err)
	}

	// Then check that the grants left nothing behind.
	problems, revocable, moveOwnership, err := roleProblems(ctx, pool, role)
	if err != nil {
		return err
	}
	if problems = append(problems, revocable...); len(problems) > 0 {
		return refuseAppRole(role, problems, moveOwnership)
	}
	return nil
}

// refuseAppRole says why migrate refuses role as the app role, and what to
// do about it.
func refuseAppRole(role string, problems []string, moveOwnership bool) error {
	if moveOwnership {
		return fmt.Errorf("LOOKOUT_DATABASE_APP_ROLE is %q, which %s: as an administrator, move the database's and the schema's ownership off it (ALTER DATABASE ... OWNER TO, ALTER SCHEMA ... OWNER TO), for example to the administrator; %s",
			role, strings.Join(problems, ", and "), rolesDoc)
	}
	return fmt.Errorf("LOOKOUT_DATABASE_APP_ROLE is %q, which %s: name a new role, created as the guide describes, that owns nothing, may create nothing, and is neither a superuser nor a member of the owner role; %s",
		role, strings.Join(problems, ", and "), rolesDoc)
}

// CheckAppRole checks that the role pool connects as can't change the
// schema or the audit log: that it isn't a superuser, owns no table, schema
// or database, may create nothing in the schema, and can't alter, update,
// delete or add triggers to audit_entries. api and worker run it at
// start, so a deployment that connects them as the owner role, or as a
// superuser, refuses to start rather than leaving the audit log open.
func CheckAppRole(ctx context.Context, pool *pgxpool.Pool) error {
	var role string
	if err := pool.QueryRow(ctx, "SELECT current_user").Scan(&role); err != nil {
		return fmt.Errorf("check the database role: %w", err)
	}
	problems, revocable, _, err := roleProblems(ctx, pool, role)
	if err != nil {
		return err
	}
	if problems = append(problems, revocable...); len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("%w: LOOKOUT_DATABASE_URL connects as %q, which %s. Connect api and worker as the app role, which owns nothing and holds only what `lookout migrate` grants it; %s",
		ErrAppRoleTooPrivileged, role, strings.Join(problems, ", and "), rolesDoc)
}

// roleProblems lists what role can do that the app role mustn't. A role
// that owns a table, or is a member of its owner, can alter it, so the
// ownership check also covers being able to disable audit_entries'
// triggers; superusers count as members of every role. Owning the schema
// lets a role drop any table in it, and owning the database makes a role
// the owner of public (through pg_database_owner, in Postgres 15 and later),
// so both count too, as does being able to create objects in the schema.
// Owning a function counts as much as owning a table: dropping the audit
// log's trigger function drops its triggers.
//
// revocable lists the problems that are table privileges, which
// GrantAppRole revokes, and problems the rest. moveOwnership reports that
// the role owns the database or the schema, which only an administrator can
// undo, and is no superuser, so moving their ownership off it is enough.
func roleProblems(ctx context.Context, pool *pgxpool.Pool, role string) (problems, revocable []string, moveOwnership bool, err error) {
	var (
		super, ownsAudit, writesAudit, ownsSchema, ownsDB, createsInSchema bool
		schema                                                             string
		owned                                                              int
		example                                                            *string
	)
	err = pool.QueryRow(ctx, `
		SELECT r.rolsuper,
		       a.oid IS NOT NULL AND pg_has_role(r.oid, a.relowner, 'MEMBER'),
		       a.oid IS NOT NULL AND has_table_privilege(r.oid, a.oid, 'UPDATE, DELETE, TRUNCATE, TRIGGER, MAINTAIN'),
		       ns.nspname,
		       pg_has_role(r.oid, ns.nspowner, 'MEMBER'),
		       pg_has_role(r.oid, d.datdba, 'MEMBER'),
		       has_schema_privilege(r.oid, ns.oid, 'CREATE'),
		       o.n, o.example
		FROM pg_roles r
		LEFT JOIN pg_class a ON a.oid = to_regclass('audit_entries')
		-- The schema Lookout's tables are in: audit_entries', or before
		-- migrate has run, the one it would create them in.
		JOIN pg_namespace ns ON ns.oid = coalesce(a.relnamespace, (SELECT oid FROM pg_namespace WHERE nspname = current_schema()))
		JOIN pg_database d ON d.datname = current_database()
		CROSS JOIN LATERAL (
		    SELECT count(*)::int AS n, min(descr) AS example
		    FROM (
		        -- Every object in this database that the role, or a role
		        -- it's a member of, owns: tables, functions, types,
		        -- schemas and the rest. Postgres records ownership here
		        -- for every role but the bootstrap superuser...
		        SELECT pg_describe_object(s.classid, s.objid, s.objsubid) AS descr
		        FROM pg_shdepend s
		        WHERE s.dbid = d.oid AND s.deptype = 'o'
		          AND s.refclassid = 'pg_authid'::regclass
		          AND pg_has_role(r.oid, s.refobjid, 'MEMBER')
		        UNION
		        -- ...whose tables, outside the system schemas, count too.
		        SELECT pg_describe_object('pg_class'::regclass, c.oid, 0)
		        FROM pg_class c
		        JOIN pg_namespace cns ON cns.oid = c.relnamespace
		        WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
		          AND cns.nspname <> 'information_schema'
		          AND cns.nspname NOT LIKE 'pg\_%'
		          AND pg_has_role(r.oid, c.relowner, 'MEMBER')
		    ) owned
		) o
		WHERE r.rolname = $1`, role).Scan(&super, &ownsAudit, &writesAudit, &schema, &ownsSchema, &ownsDB, &createsInSchema, &owned, &example)
	if err != nil {
		return nil, nil, false, fmt.Errorf("check the privileges of database role %q: %w", role, err)
	}
	if super {
		problems = append(problems, "is a superuser")
	}
	if ownsAudit {
		problems = append(problems, "can alter audit_entries, and so disable the audit log's append-only trigger, because it owns the table or is a member of its owner")
	}
	if writesAudit {
		revocable = append(revocable, "holds UPDATE, DELETE, TRUNCATE, TRIGGER or MAINTAIN on audit_entries")
	}
	if ownsSchema {
		problems = append(problems, fmt.Sprintf("owns schema %q, or is a member of its owner, and so could drop the audit log", schema))
	}
	if ownsDB {
		problems = append(problems, "owns the database, or is a member of its owner, and so owns schema public and could drop the audit log")
	}
	if createsInSchema {
		problems = append(problems, fmt.Sprintf("may create objects in schema %q", schema))
	}
	switch {
	case example == nil:
	case owned == 1:
		problems = append(problems, fmt.Sprintf("owns 1 database object, %s, or is a member of its owner", *example))
	case owned > 1:
		problems = append(problems, fmt.Sprintf("owns %d database objects, such as %s, or is a member of their owner", owned, *example))
	}
	return problems, revocable, (ownsSchema || ownsDB) && !super, nil
}
