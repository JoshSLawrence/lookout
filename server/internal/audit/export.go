package audit

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// AuditLogExported is an Organization admin downloading the Organization's
// audit log. details.format is csv or json, details.filters the filters
// the download used, as the API names them (Filter.Params), and
// details.entries how many entries it held. It targets the Organization.
const AuditLogExported Action = "audit_log.exported"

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
// for a download, through tx, which must be a REPEATABLE READ snapshot so
// that the count and the entries agree. It counts them first, and fails
// with ErrExportTooLarge if there are more than MaxExportEntries. Otherwise
// it calls start with the count, then each with each entry in turn, as
// Postgres returns them, so the download never sits in memory whole. An
// error from start or each stops it and is returned.
func Export(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, f Filter, start func(entries int) error, each func(Row) error) error {
	if err := f.validate(); err != nil {
		return err
	}
	// One more than the cap tells a full download from one that's too big.
	ids, args := f.idsSQL(orgID, 0, MaxExportEntries+1)
	var n int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM (\n    "+ids+"\n) ids", args).Scan(&n); err != nil {
		return fmt.Errorf("count the audit entries to export: %w", err)
	}
	if n > MaxExportEntries {
		return ErrExportTooLarge
	}
	if err := start(n); err != nil {
		return err
	}
	query, args := f.listSQL(orgID, 0, MaxExportEntries)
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
