package httpapi_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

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

// TestListSyncChangedAtMigration rolls migration 00059 back, takes a switch
// time from Entra tenants on list sync, as an edit by hand might, and applies
// it again: a tenant on list sync with no time is dated from the latest audit
// entry that records its switch, or else from the migration. Only an entry of
// this registration counts: none from before it was registered, nor from
// another Organization. One with a time keeps it, and one with delta queries
// keeps none. From then on the database refuses a tenant on list sync with no
// time, and migrating down lifts that.
func TestListSyncChangedAtMigration(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	other := h.createOrg(avery, "Fabrikam", "fabrikam")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.registerFakeTenant(avery, "contoso", fabrikamSeed, "Fabrikam")
	h.registerFakeTenant(avery, "contoso", azure.FakeTenants[2], "Tailspin Toys")
	h.registerFakeTenant(avery, "contoso", azure.FakeTenants[3], "Contoso Customers")
	withEntry, noEntry, dated, delta := contosoSeed.TenantID, fabrikamSeed.TenantID, azure.FakeTenants[2].TenantID, azure.FakeTenants[3].TenantID

	exec := func(sql string, args ...any) error {
		t.Helper()
		_, err := h.db.Owner.Exec(t.Context(), sql, args...)
		return err
	}
	must := func(sql string, args ...any) {
		t.Helper()
		if err := exec(sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	h.migrateTo(58)
	if n := h.count(`SELECT count(*) FROM pg_constraint WHERE conname = 'entra_tenants_list_sync_changed_at'`); n != 0 {
		t.Fatal("migration 00059's constraint is left after migrating down")
	}
	// Registered a day ago, so the entries since are in the past.
	must(`UPDATE entra_tenants SET created_at = created_at - interval '1 day' WHERE organization_id = $1`, org.Id)
	createdAt := func(tenantID uuid.UUID) time.Time {
		t.Helper()
		var at time.Time
		if err := h.db.Owner.QueryRow(t.Context(), `SELECT created_at FROM entra_tenants WHERE tenant_id = $1`, tenantID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	datedAt := createdAt(dated).Add(3 * time.Hour)
	must(`UPDATE entra_tenants SET sync_mode = 'list', delta_link = NULL, sync_mode_changed_at = NULL WHERE tenant_id = ANY($1)`,
		[]uuid.UUID{withEntry, noEntry})
	must(`UPDATE entra_tenants SET sync_mode = 'list', delta_link = NULL, sync_mode_changed_at = $2 WHERE tenant_id = $1`, dated, datedAt)
	switchedIn := func(orgID, tenantID uuid.UUID, at time.Time) {
		t.Helper()
		must(`INSERT INTO audit_entries (organization_id, acting_role, action, target_type, target_id, details, created_at)
			VALUES ($1, 'system', $2, $3, $4, '{}', $5)`,
			orgID, string(audit.EntraTenantSwitchedToListSync), audit.TargetEntraTenant, tenantID.String(), at)
	}
	switched := func(tenantID uuid.UUID, at time.Time) { t.Helper(); switchedIn(org.Id, tenantID, at) }
	older := createdAt(withEntry).Add(time.Hour)
	latest := createdAt(withEntry).Add(2 * time.Hour)
	switched(withEntry, latest)
	switched(withEntry, older)
	// Neither counts, though each is later than the latest of its own.
	switchedIn(other.Id, withEntry, latest.Add(time.Hour))
	// The tenant with no entry of its own has one from before it was
	// registered, as from an earlier registration, and one in another
	// Organization: neither dates it.
	switched(noEntry, createdAt(noEntry).Add(-time.Hour))
	switchedIn(other.Id, noEntry, createdAt(noEntry).Add(time.Hour))
	switched(dated, latest)
	switched(delta, older)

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
	if at := changedAt(withEntry); at == nil || !at.Equal(latest) {
		t.Errorf("a list sync tenant with no time and two switch entries: switched at %v, want the latest, %v", at, latest)
	}
	if at := changedAt(noEntry); at == nil || at.Before(before) {
		t.Errorf("a list sync tenant with no time and no switch entry: switched at %v, want the migration's time, after %v", at, before)
	}
	if at := changedAt(dated); at == nil || !at.Equal(datedAt) {
		t.Errorf("a list sync tenant with a time: switched at %v, want it kept, %v", at, datedAt)
	}
	if at := changedAt(delta); at != nil {
		t.Errorf("a delta tenant: switched at %v, want never", at)
	}

	noTime := `UPDATE entra_tenants SET sync_mode_changed_at = NULL WHERE tenant_id = $1`
	err := exec(noTime, withEntry)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.ConstraintName != "entra_tenants_list_sync_changed_at" {
		t.Errorf("a list sync tenant with no time: %v, want entra_tenants_list_sync_changed_at to refuse it", err)
	}
	err = exec(`UPDATE entra_tenants SET sync_mode = 'list' WHERE tenant_id = $1`, delta)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.ConstraintName != "entra_tenants_list_sync_changed_at" {
		t.Errorf("a switch to list sync with no time: %v, want entra_tenants_list_sync_changed_at to refuse it", err)
	}
	if err := exec(`UPDATE entra_tenants SET sync_mode = 'delta', sync_mode_changed_at = NULL WHERE tenant_id = $1`, dated); err != nil {
		t.Errorf("a delta tenant with no time: %v, want it allowed", err)
	}

	h.migrateTo(58)
	if err := exec(noTime, withEntry); err != nil {
		t.Errorf("after migrating down, a list sync tenant with no time: %v, want it allowed", err)
	}
	if at := changedAt(noEntry); at == nil {
		t.Error("migrating down took the time the migration dated")
	}
	h.migrateToLatest()
	if at := changedAt(withEntry); at == nil || !at.Equal(latest) {
		t.Errorf("migrating up again: switched at %v, want %v", at, latest)
	}
}
