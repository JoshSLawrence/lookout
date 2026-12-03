package audit

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// AuditLogExported is an Organization admin downloading the Organization's
// audit log. details.format is csv or json, details.filters the filters
// the download used, as the API names them (Filter.Params), and
// details.entries how many entries it held, with any ID that isn't the
// Organization's recorded as UnknownID (RecordedParams). It targets the
// Organization, and relates to nothing else.
const AuditLogExported Action = "audit_log.exported"

// UnknownID stands in, in a download's recorded filters, for an ID that
// isn't one of the Organization's objects, such as another Organization's
// Team. The audit log takes any ID, and finds nothing for such a one.
const UnknownID = "unknown"

// ownedQueries tell, for each ID filter by its name in Filter.Params,
// whether the ID is one of the Organization's objects: one it has now, or
// one its audit log relates to, such as a Team since deleted.
var ownedQueries = map[string]func(ctx context.Context, q *dbq.Queries, orgID, id uuid.UUID) (bool, error){
	"teamId": func(ctx context.Context, q *dbq.Queries, orgID, id uuid.UUID) (bool, error) {
		return q.AuditFilterOwnedTeam(ctx, dbq.AuditFilterOwnedTeamParams{OrganizationID: orgID, ID: id})
	},
	"appRegistrationId": func(ctx context.Context, q *dbq.Queries, orgID, id uuid.UUID) (bool, error) {
		return q.AuditFilterOwnedAppRegistration(ctx, dbq.AuditFilterOwnedAppRegistrationParams{OrganizationID: orgID, ID: id})
	},
	"entraTenantId": func(ctx context.Context, q *dbq.Queries, orgID, id uuid.UUID) (bool, error) {
		return q.AuditFilterOwnedEntraTenant(ctx, dbq.AuditFilterOwnedEntraTenantParams{OrganizationID: orgID, ID: id})
	},
	"actor": func(ctx context.Context, q *dbq.Queries, orgID, id uuid.UUID) (bool, error) {
		return q.AuditFilterOwnedActor(ctx, dbq.AuditFilterOwnedActorParams{OrganizationID: orgID, ID: id})
	},
}

// RecordedParams is f.Params for the audit entry of a download of orgID's
// audit log, read through db: each ID filter that isn't one of orgID's
// objects is UnknownID, so the entry never names another Organization's.
func (f Filter) RecordedParams(ctx context.Context, db pgx.Tx, orgID uuid.UUID) (map[string]any, error) {
	params := f.Params()
	q := dbq.New(db)
	for name, owns := range ownedQueries {
		v, ok := params[name].(string)
		if !ok || v == SystemActor {
			continue
		}
		id, err := uuid.Parse(v)
		if err != nil {
			return nil, fmt.Errorf("check the %s filter is the Organization's: %w", name, err)
		}
		owned, err := owns(ctx, q, orgID, id)
		if err != nil {
			return nil, fmt.Errorf("check the %s filter is the Organization's: %w", name, err)
		}
		if !owned {
			params[name] = UnknownID
		}
	}
	return params, nil
}

// MaxExportEntries is the most entries one download of the audit log holds.
const MaxExportEntries = 10_000

// ErrExportTooLarge means the filters keep more than MaxExportEntries
// entries, so the download would be cut short.
var ErrExportTooLarge = fmt.Errorf("the filters keep more than %d audit entries, the most one download holds", MaxExportEntries)

// Params is f as the audit log API's query parameters name its filters,
// with only those that are set, for recording in an audit entry.
func (f Filter) Params() map[string]any {
	out := map[string]any{}
	if f.From != nil {
		out["from"] = f.From.UTC().Format(time.RFC3339Nano)
	}
	if f.To != nil {
		out["to"] = f.To.UTC().Format(time.RFC3339Nano)
	}
	if f.Actor != nil {
		out["actor"] = f.Actor.String()
	}
	if f.System {
		out["actor"] = string(RoleSystem)
	}
	if f.Group != "" {
		out["group"] = string(f.Group)
	}
	if f.Action != "" {
		out["action"] = string(f.Action)
	}
	for name, id := range map[string]*uuid.UUID{
		"teamId": f.Team, "appRegistrationId": f.AppRegistration, "entraTenantId": f.EntraTenant,
	} {
		if id != nil {
			out[name] = id.String()
		}
	}
	return out
}

// Export reads every entry of orgID's audit log that f keeps, newest first,
// with all its details: unlike ListOrganization, it leaves nothing out of one
// (TeamDetails, AdminDetails, Filter.WithoutDetails). So its caller must be an
// Organization admin, who may see them all.
//
// It's for a download, through tx, a REPEATABLE READ transaction that hasn't run
// a statement yet, so that the count and the entries come from one
// snapshot. It counts them first, and fails with ErrExportTooLarge if there
// are more than MaxExportEntries. Otherwise it calls start with the count,
// then each with each entry in turn, as Postgres returns them, so the
// download never sits in memory whole. An error from start or each stops it
// and is returned.
//
// start may write to tx, such as the download's own audit entry: the
// entries are read only up to the newest one in the snapshot, which leaves
// out whatever tx writes after it.
func Export(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, f Filter, start func(entries int) error, each func(Row) error) error {
	if err := f.validate(); err != nil {
		return err
	}
	// One more than the cap tells a full download from one that's too big.
	ids, args := f.idsSQL(orgID, 0, MaxExportEntries+1)
	var n int
	// newest is the newest entry, of any Organization, in the snapshot that
	// this first statement takes. tx's own writes come later, so they get
	// higher IDs.
	var newest int64
	err := tx.QueryRow(ctx, "SELECT (SELECT count(*) FROM (\n    "+ids+"\n) ids), (SELECT coalesce(max(id), 0) FROM audit_entries)",
		args).Scan(&n, &newest)
	if err != nil {
		return fmt.Errorf("count the audit entries to export: %w", err)
	}
	if n > MaxExportEntries {
		return ErrExportTooLarge
	}
	if err := start(n); err != nil {
		return err
	}
	// With no entries at all, newest is 0, and the cursor 1 keeps none.
	query, args := f.listSQL(orgID, newest+1, MaxExportEntries)
	rows, err := tx.Query(ctx, query, args)
	if err != nil {
		return fmt.Errorf("read the audit entries to export: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		r, err := pgx.RowToStructByName[Row](rows)
		if err != nil {
			return fmt.Errorf("read an audit entry to export: %w", err)
		}
		if err := each(r); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read the audit entries to export: %w", err)
	}
	return nil
}
