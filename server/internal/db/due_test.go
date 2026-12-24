package db_test

import (
	"testing"
	"time"
	_ "time/tzdata" // The test's time zone, wherever it runs.

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// A rotation is due a whole number of 24-hour days before the current
// client secret expires, whatever the database's time zone: with a session
// time zone that has summer time, and a rotation threshold that spans a
// change to or from it, the due time doesn't move by an hour.
func TestDueForRotationIgnoresTheSessionTimeZone(t *testing.T) {
	const zone = "America/New_York"
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	// The threshold, in days, that first spans a change of UTC offset.
	now := time.Now()
	_, offset := now.In(loc).Zone()
	days := 1
	for ; days <= 400; days++ {
		if _, o := now.Add(time.Duration(days) * 24 * time.Hour).In(loc).Zone(); o != offset {
			break
		}
	}
	if days > 400 {
		t.Fatalf("%s doesn't change its UTC offset within 400 days", zone)
	}
	// A day later, so the wall time days on isn't one the change skips.
	days++
	threshold := time.Duration(days) * 24 * time.Hour

	d := dbtest.Migrated(t)
	ctx := t.Context()
	var app, org uuid.UUID
	if err := d.App.QueryRow(ctx, `
		WITH account AS (
			INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
			VALUES (gen_random_uuid(), gen_random_uuid(), 'Due') RETURNING id
		), org AS (
			INSERT INTO organizations (slug, name, created_by) SELECT 'contoso', 'Contoso', id FROM account RETURNING id
		), tenant AS (
			INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
			SELECT gen_random_uuid(), id, 'Contoso', gen_random_uuid(), 1, '\x00' FROM org RETURNING tenant_id, organization_id
		)
		INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name)
		SELECT organization_id, tenant_id, gen_random_uuid(), gen_random_uuid(), 'Payroll' FROM tenant
		RETURNING id, organization_id`).Scan(&app, &org); err != nil {
		t.Fatal(err)
	}
	// One binding's client secret expires half an hour inside the
	// threshold, and the other's half an hour outside it.
	binding := func(name string, endAt time.Time) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := d.App.QueryRow(ctx, `
			WITH b AS (
				INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name,
					lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
				VALUES ($1, $2, 'https://contoso.vault.azure.net/', $3, 730, $5, $5, 1, 0) RETURNING id, app_registration_id
			)
			INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at)
			SELECT id, app_registration_id, gen_random_uuid(), 'current', $4 FROM b
			RETURNING binding_id`, org, app, name, endAt, days).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	inside := binding("inside", now.Add(threshold-30*time.Minute))
	outside := binding("outside", now.Add(threshold+30*time.Minute))

	conn, err := d.App.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SET TIME ZONE '"+zone+"'"); err != nil {
		t.Fatal(err)
	}
	due, err := dbq.New(conn).ListBindingsDueForRotation(ctx, 3600)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0] != inside {
		t.Errorf("with a %d-day threshold across a change of UTC offset in %s, due = %v, want only %v, not %v", days, zone, due, inside, outside)
	}
}
