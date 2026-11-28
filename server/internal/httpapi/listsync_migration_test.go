package httpapi_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// TestListSyncIntervalMigration rolls migration 00056 back and applies it
// again over Entra tenants as a database from before it would have them: a
// tenant on list sync dates its switch from the latest audit entry that
// records one, one with no such entry from the migration, and one with delta
// queries has none, whatever the audit log says. Every Organization gets the
// 5-minute list sync interval.
func TestListSyncIntervalMigration(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.registerFakeTenant(avery, "contoso", fabrikamSeed, "Fabrikam")
	h.registerFakeTenant(avery, "contoso", azure.FakeTenants[2], "Tailspin Toys")
	twoSwitches, noEntry, delta := contosoSeed.TenantID, fabrikamSeed.TenantID, azure.FakeTenants[2].TenantID

	h.migrateTo(55)
	if n := h.count(`SELECT count(*) FROM information_schema.columns
		WHERE (table_name = 'entra_tenants' AND column_name = 'sync_mode_changed_at')
		   OR (table_name = 'organizations' AND column_name = 'list_sync_interval_seconds')`); n != 0 {
		t.Fatalf("%d of migration 00056's columns left after migrating down", n)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := h.db.Owner.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE entra_tenants SET sync_mode = 'list', delta_link = NULL WHERE tenant_id = ANY($1)`, []uuid.UUID{twoSwitches, noEntry})
	switched := func(tenantID uuid.UUID, at time.Time) {
		t.Helper()
		exec(`INSERT INTO audit_entries (organization_id, acting_role, action, target_type, target_id, details, created_at)
			VALUES ($1, 'system', $2, $3, $4, '{}', $5)`,
			org.Id, string(audit.EntraTenantSwitchedToListSync), audit.TargetEntraTenant, tenantID.String(), at)
	}
	older := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
	latest := time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC)
	switched(twoSwitches, latest)
	switched(twoSwitches, older)
	// The delta tenant switched once, and was saved back to delta since.
	switched(delta, older)
	// Another action on the tenant without one dates nothing.
	exec(`INSERT INTO audit_entries (organization_id, acting_role, action, target_type, target_id, details, created_at)
		VALUES ($1, 'system', 'entra_tenant.updated', $2, $3, '{}', $4)`, org.Id, audit.TargetEntraTenant, noEntry.String(), latest)

	var before time.Time
	if err := h.db.Owner.QueryRow(t.Context(), `SELECT now()`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	h.migrateToLatest()

	changedAt := func(tenantID uuid.UUID) *time.Time {
		t.Helper()
		var at *time.Time
		if err := h.pool.QueryRow(t.Context(), `SELECT sync_mode_changed_at FROM entra_tenants WHERE tenant_id = $1`, tenantID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if at := changedAt(twoSwitches); at == nil || !at.Equal(latest) {
		t.Errorf("a list sync tenant with two switch entries: switched at %v, want the latest, %v", at, latest)
	}
	if at := changedAt(noEntry); at == nil || at.Before(before) {
		t.Errorf("a list sync tenant with no switch entry: switched at %v, want the migration's time, after %v", at, before)
	}
	if at := changedAt(delta); at != nil {
		t.Errorf("a delta tenant: switched at %v, want never", at)
	}
	if got := h.defaults(avery, "contoso").ListSyncIntervalSeconds; got != 300 {
		t.Errorf("list sync interval after the migration = %d, want 300", got)
	}
}
