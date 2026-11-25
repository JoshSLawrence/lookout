package httpapi_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db"
)

// relatedRow is what an audit entry's related-object columns hold.
type relatedRow struct {
	action                 string
	app, team, entraTenant *uuid.UUID
}

func (h *harness) relatedColumns() map[int64]relatedRow {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT id, action, app_registration_id, team_id, entra_tenant_id FROM audit_entries`)
	if err != nil {
		h.t.Fatal(err)
	}
	out := map[int64]relatedRow{}
	for rows.Next() {
		var id int64
		var r relatedRow
		if err := rows.Scan(&id, &r.action, &r.app, &r.team, &r.entraTenant); err != nil {
			h.t.Fatal(err)
		}
		out[id] = r
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// TestAuditBackfill rolls the related-object columns back, as a database
// that predates them would be, and applies migration 00024 again: what it
// fills in agrees with what each write recorded, it recovers everything
// that an entry's target, details or still-existing binding or claim
// request names, and the audit log is append-only again afterwards.
func TestAuditBackfill(t *testing.T) {
	parallel(t)
	f := newAuditFixture(t)
	h := f.h
	live := h.relatedColumns()

	h.migrateTo(23)
	if n := h.count(`SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'audit_entries' AND column_name IN ('app_registration_id', 'team_id', 'entra_tenant_id')`); n != 0 {
		t.Fatalf("%d related-object columns left after migrating down", n)
	}
	// An entry from before, whose details name an app registration badly,
	// gets nothing rather than failing the migration.
	var orgID uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = 'contoso'`).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	var malformed int64
	if err := h.db.Owner.QueryRow(t.Context(), `INSERT INTO audit_entries (organization_id, acting_role, action, target_type, target_id, details)
		VALUES ($1, 'system', 'note.edited', 'client_secret', 'x', '{"appRegistrationId": "not-a-uuid", "teamId": 7}') RETURNING id`,
		orgID).Scan(&malformed); err != nil {
		t.Fatal(err)
	}
	h.migrateToLatest()
	backfilled := h.relatedColumns()

	// What each kind of entry names, so the backfill can recover it.
	recovers := map[string]audit.Relation{
		string(audit.TeamCreated):              audit.RelTeam,
		string(audit.TeamMemberAdded):          audit.RelTeam,
		string(audit.EntraTenantRegistered):    audit.RelEntraTenant,
		string(audit.AppRegistrationClaimed):   audit.RelAppRegistration | audit.RelTeam | audit.RelEntraTenant,
		string(audit.BindingCreated):           audit.RelAppRegistration | audit.RelTeam | audit.RelEntraTenant,
		string(audit.BindingRotated):           audit.RelAppRegistration | audit.RelTeam | audit.RelEntraTenant,
		string(audit.NoteEdited):               audit.RelAppRegistration | audit.RelEntraTenant,
		string(audit.SubscriptionCreated):      0,
		string(audit.OrganizationCreated):      0,
		string(audit.AppRegistrationDropped):   audit.RelAppRegistration | audit.RelEntraTenant,
		string(audit.ClaimRequestSubmitted):    audit.RelAppRegistration | audit.RelTeam | audit.RelEntraTenant,
		string(audit.AppRegistrationReleased):  audit.RelAppRegistration | audit.RelTeam | audit.RelEntraTenant,
		string(audit.MailConnectionCreated):    audit.RelEntraTenant,
		string(audit.TeamOwnershipTransferred): audit.RelTeam,
	}
	seen := map[string]bool{}
	for id, want := range live {
		got := backfilled[id]
		seen[want.action] = true
		for _, c := range []struct {
			rel       audit.Relation
			name      string
			got, want *uuid.UUID
		}{
			{audit.RelAppRegistration, "app_registration_id", got.app, want.app},
			{audit.RelTeam, "team_id", got.team, want.team},
			{audit.RelEntraTenant, "entra_tenant_id", got.entraTenant, want.entraTenant},
		} {
			if c.got != nil && (c.want == nil || *c.got != *c.want) {
				t.Errorf("entry %d %s: the backfill set %s to %s, but the write recorded %v", id, want.action, c.name, c.got, c.want)
			}
			if recovers[want.action]&c.rel != 0 && c.got == nil {
				t.Errorf("entry %d %s: the backfill left %s NULL, but the write recorded %v", id, want.action, c.name, c.want)
			}
		}
	}
	for _, a := range []audit.Action{audit.TeamCreated, audit.AppRegistrationClaimed, audit.BindingRotated, audit.NoteEdited, audit.SubscriptionCreated} {
		if !seen[string(a)] {
			t.Errorf("the fixture wrote no %s entry to backfill", a)
		}
	}
	if r := backfilled[malformed]; r.app != nil || r.team != nil || r.entraTenant != nil {
		t.Errorf("the entry with malformed IDs got %+v", r)
	}

	// The migration leaves the audit log append-only, and the app role
	// still unable to change it.
	if _, err := h.db.Owner.Exec(t.Context(), `UPDATE audit_entries SET team_id = NULL WHERE id = $1`, malformed); err == nil ||
		!strings.Contains(err.Error(), "append-only") {
		t.Errorf("updating an entry after the backfill: %v, want the append-only trigger to refuse it", err)
	}
	if err := db.CheckAppRole(t.Context(), h.db.App); err != nil {
		t.Errorf("CheckAppRole after the backfill: %v", err)
	}
	var disabled int
	if err := h.db.Owner.QueryRow(t.Context(), `SELECT count(*) FROM pg_trigger
		WHERE tgrelid = 'audit_entries'::regclass AND NOT tgisinternal AND tgenabled <> 'O'`).Scan(&disabled); err != nil {
		t.Fatal(err)
	}
	if disabled != 0 {
		t.Errorf("%d of the audit log's triggers are disabled after the backfill", disabled)
	}
}
