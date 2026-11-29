package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// appDefaultsMigration is the migration that retires app registration
// defaults (#336, slice 5).
const appDefaultsMigration = 62

// seedAppDefault plants an app registration default, as an older Lookout
// saved one, on a database migrated to before appDefaultsMigration.
func (o *bindingsOrg) seedAppDefault(app uuid.UUID, vault *string, lifetime, threshold *int, recipients []string) {
	o.h.t.Helper()
	if recipients == nil {
		recipients = []string{}
	}
	o.h.exec(`INSERT INTO app_registration_rotation_defaults (app_registration_id, organization_id, vault_uri, lifetime_days,
		rotation_threshold_days, extra_recipients) SELECT id, organization_id, $2, $3, $4, $5 FROM app_registrations WHERE id = $1`,
		app, vault, lifetime, threshold, recipients)
}

// teamVaultRow is a Team's default Key Vault as the database has it: the
// Registered vault's ID or the vault URI, whether it's Locked, and the
// version, or all zero if the Team has no row.
func (o *bindingsOrg) teamVaultRow(team uuid.UUID) (registered *uuid.UUID, uri *string, locked bool, version int) {
	o.h.t.Helper()
	_ = o.h.pool.QueryRow(o.h.t.Context(), `SELECT registered_vault_id, vault_uri, vault_locked, version
		FROM team_rotation_defaults WHERE team_id = $1`, team).Scan(&registered, &uri, &locked, &version)
	return registered, uri, locked, version
}

// TestAppRegistrationDefaultsMigration covers migration 00062 on app
// registration defaults an older Lookout saved (D5). A Team whose defaults
// agree on a vault gets it as its default Key Vault, unlocked: the
// Registered vault shared with it, or a vault URI where the Organization
// allows those. One whose defaults disagree, or that has a default Key
// Vault already, or none it may use, gets nothing. No day value moves, as
// that would change existing bindings. Each default removed is audited,
// as the system, with all it held; the Organization's entry lists them,
// and one with none gets no entry. Migrating down leaves the schema of a
// database that never had it, and up again the same as before.
func TestAppRegistrationDefaultsMigration(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	identity := h.createTeam(o.blake, "contoso", "Identity")
	wantStatus(t, h.claim(o.avery, o.payroll.Id, o.ops.Id), http.StatusOK)
	wantStatus(t, h.claim(o.avery, o.crm.Id, o.ops.Id), http.StatusOK)
	wantStatus(t, h.claim(o.avery, o.export.Id, identity.Id), http.StatusOK)
	// Identity has its own default Key Vault, and Operations its own
	// threshold, already.
	kept := "https://contoso-kept.vault.azure.net/"
	wantStatus(t, o.setTeamVault(o.blake, identity.Id, byURI(kept), false), http.StatusOK)
	wantStatus(t, o.setTeamDefaults(o.dana, o.ops.Id, api.TeamDefaultValues{RotationThresholdDays: new(21)}), http.StatusOK)
	_, _, _, opsVersion := o.teamVaultRow(o.ops.Id)
	latest := schemaOf(t, h.db.Owner)

	// Round one: Payments' agree, Operations' disagree, Identity's name
	// another vault than its own, and the defaults set days and extra
	// addresses too.
	h.migrateTo(appDefaultsMigration - 1)
	never := dbtest.New(t)
	(&harness{t: t, db: never}).migrateTo(appDefaultsMigration - 1)
	wantSameSchema(t, "migrated down", schemaOf(t, h.db.Owner), schemaOf(t, never.Owner))
	o.seedAppDefault(o.hr.Id, new(testVault), new(365), nil, nil)
	o.seedAppDefault(o.build.Id, new(testVault), nil, nil, []string{"oncall@contoso.example"})
	o.seedAppDefault(o.payroll.Id, new(otherVault), nil, nil, nil)
	o.seedAppDefault(o.crm.Id, new("https://contoso-third.vault.azure.net/"), nil, new(25), nil)
	o.seedAppDefault(o.export.Id, new("https://contoso-identity.vault.azure.net/"), nil, nil, nil)
	h.migrateToLatest()
	wantSameSchema(t, "migrated up again", schemaOf(t, h.db.Owner), latest)

	if n := h.count(`SELECT count(*) FROM pg_class WHERE relname = 'app_registration_rotation_defaults'`); n != 0 {
		t.Error("the app registration defaults' table is still there")
	}
	registered, uri, locked, version := o.teamVaultRow(o.payments.Id)
	if registered == nil || *registered != v.Id || uri != nil || locked || version != 1 {
		t.Errorf("Payments' default Key Vault = %v, %v, Locked %t, version %d; want Payments production, unlocked", registered, uri, locked, version)
	}
	if registered, uri, _, version := o.teamVaultRow(o.ops.Id); registered != nil || uri != nil || version != opsVersion {
		t.Errorf("Operations, whose defaults disagree, has %v, %v, version %d", registered, uri, version)
	}
	if registered, uri, _, _ := o.teamVaultRow(identity.Id); registered != nil || uri == nil || *uri != kept {
		t.Errorf("Identity's own default Key Vault became %v, %v", registered, uri)
	}
	// No day value moved: Payments' defaults set none, and Operations keep
	// their own threshold.
	got := o.teamDefaults(o.blake, o.payments.Id)
	if got.Own != (api.TeamDefaultValues{}) || got.Locked != (api.TeamDefaultLocks{}) {
		t.Errorf("Payments' own values after the upgrade = %+v, %+v", got.Own, got.Locked)
	}
	if got := o.teamDefaults(o.dana, o.ops.Id).Own; got.RotationThresholdDays == nil || *got.RotationThresholdDays != 21 {
		t.Errorf("Operations' threshold after the upgrade = %v", got.RotationThresholdDays)
	}

	// Each one removed is audited, as the system, with all it held.
	for _, c := range []struct {
		app      api.AppRegistration
		team     uuid.UUID
		became   bool
		holds    string
		vaultURI string
	}{
		{o.hr, o.payments.Id, true, `{"lifetimeDays": 365, "extraRecipients": []}`, testVault},
		{o.build, o.payments.Id, true, `{"lifetimeDays": null, "extraRecipients": ["oncall@contoso.example"]}`, testVault},
		{o.payroll, o.ops.Id, false, `{"rotationThresholdDays": null}`, otherVault},
		{o.crm, o.ops.Id, false, `{"rotationThresholdDays": 25}`, "https://contoso-third.vault.azure.net/"},
		{o.export, identity.Id, false, `{"headsUpOffsetDays": null, "deletionWarningOffsetDays": null}`, "https://contoso-identity.vault.azure.net/"},
	} {
		if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.rotation_default_removed'
			AND acting_role = 'system' AND actor_account_id IS NULL AND target_type = 'app_registration' AND target_id = $1::uuid::text
			AND app_registration_id = $1::uuid AND team_id = $2::uuid AND entra_tenant_id IS NOT NULL
			AND details @> $3::jsonb AND details->>'vaultUri' = $4 AND details->'vaultBecameTeamDefault' = to_jsonb($5::boolean)
			AND details->>'appRegistration' = $6 AND details->>'teamId' = $2::uuid::text`,
			c.app.Id, c.team, c.holds, c.vaultURI, c.became, c.app.DisplayName); n != 1 {
			t.Errorf("%d entries record %s's removed default", n, c.app.DisplayName)
		}
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization_defaults.app_registration_defaults_removed'
		AND acting_role = 'system' AND organization_id = $1 AND jsonb_array_length(details->'removedAppRegistrationDefaults') = 5
		AND details->'removedAppRegistrationDefaults'->0->>'appRegistration' = 'Contoso Build Pipeline'`, o.orgID); n != 1 {
		t.Errorf("%d Organization entries list the removed defaults", n)
	}
	// An Organization that had none gets no entry.
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization_defaults.app_registration_defaults_removed'`); n != 1 {
		t.Errorf("%d Organization entries, want only Contoso's", n)
	}
	// The app registration's Activity, and the Team's, show them.
	res := h.get(o.blake.Client, appPath(o.hr.Id)+"/activity")
	wantStatus(t, res, http.StatusOK)
	if !activityHas(t, res, "app_registration.rotation_default_removed") {
		t.Error("HR Portal's Activity doesn't show its removed default")
	}
	res = h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/activity")
	wantStatus(t, res, http.StatusOK)
	if !activityHas(t, res, "app_registration.rotation_default_removed") {
		t.Error("Payments' Activity doesn't show its removed defaults")
	}

	// Round two: a vault URI, where the Organization allows unregistered
	// vaults, stays a vault URI.
	h.migrateTo(appDefaultsMigration - 1)
	o.seedAppDefault(o.payroll.Id, new(otherVault), nil, nil, nil)
	h.migrateToLatest()
	if registered, uri, locked, _ := o.teamVaultRow(o.ops.Id); registered != nil || uri == nil || *uri != otherVault || locked {
		t.Errorf("Operations' default Key Vault = %v, %v, Locked %t; want %s, unlocked", registered, uri, locked, otherVault)
	}

	// Round three: where the Organization allows only Registered vaults, a
	// vault URI it may not use is dropped.
	platform := h.createTeam(o.blake, "contoso", "Platform")
	wantStatus(t, h.release(o.avery, o.crm.Id), http.StatusOK)
	wantStatus(t, h.claim(o.avery, o.crm.Id, platform.Id), http.StatusOK)
	h.migrateTo(appDefaultsMigration - 1)
	h.exec(`UPDATE organizations SET unregistered_vaults = 'registered_only' WHERE id = $1`, o.orgID)
	o.seedAppDefault(o.crm.Id, new("https://contoso-platform.vault.azure.net/"), nil, nil, nil)
	h.migrateToLatest()
	if registered, uri, _, version := o.teamVaultRow(platform.Id); registered != nil || uri != nil || version != 0 {
		t.Errorf("Platform got %v, %v (version %d), a vault the Organization doesn't allow", registered, uri, version)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.rotation_default_removed'
		AND app_registration_id = $1 AND team_id = $2 AND details->'vaultBecameTeamDefault' = 'false'`, o.crm.Id, platform.Id); n != 1 {
		t.Errorf("%d entries record Platform's dropped default", n)
	}
}

// activityHas reports whether an Activity page res has an entry of action.
func activityHas(t *testing.T, res *response, action string) bool {
	t.Helper()
	for _, e := range decode[api.AuditPage](t, res).Entries {
		if e.Action == action {
			return true
		}
	}
	return false
}
