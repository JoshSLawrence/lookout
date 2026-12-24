package httpapi_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// Team Locks (#336, slice 3): a Team owner Locks a Team default, and every
// Rotation binding of the Team uses it. Locking clears the overrides of it,
// as an Organization Lock does, and an Organization Lock still wins.

func teamOverridesPath(teamID uuid.UUID) string {
	return teamDefaultsPath(teamID) + "/overrides"
}

// lockTeamDefaults saves a Team's own values and Locks over the version
// there is.
func (o *bindingsOrg) lockTeamDefaults(b *browser, teamID uuid.UUID, own api.TeamDefaultValues, locked api.TeamDefaultLocks) *response {
	o.h.t.Helper()
	return o.h.call(b, http.MethodPut, teamDefaultsPath(teamID),
		api.SetTeamRotationDefaultsRequest{Own: own, Locked: &locked, Version: o.h.teamDefaultsVersion(teamID)})
}

// teamOverrides lists what a Lock of the Team's defaults would clear, as
// "app registration, Key Vault secret name, field, days".
func (o *bindingsOrg) teamOverrides(b *browser, teamID uuid.UUID) []string {
	o.h.t.Helper()
	res := o.h.get(b.Client, teamOverridesPath(teamID))
	wantStatus(o.h.t, res, http.StatusOK)
	var out []string
	for _, x := range decode[api.TeamRotationOverrides](o.h.t, res).Overrides {
		if x.Kind != api.OverrideOfRotationBinding || x.KeyVaultSecretName == nil {
			o.h.t.Errorf("a Team's override that isn't a Rotation binding's: %+v", x)
			continue
		}
		out = append(out, fmt.Sprintf("%s %s %s %d", x.AppRegistration, *x.KeyVaultSecretName, x.Field, x.Days))
	}
	return out
}

// withOverrides binds hr-portal and ci, each with its own rotation
// threshold and heads-up offset, and Operations' Payroll with its own
// threshold. Payroll is Operations': nothing Payments does reaches it.
func (o *bindingsOrg) withOverrides() (hr, ci, payroll api.RotationBinding) {
	o.h.t.Helper()
	t := o.h.t
	create := func(b *browser, app api.AppRegistration, secret string, own api.BindingOverrides) api.RotationBinding {
		t.Helper()
		res := o.createBinding(b, app, secret, api.CreateRotationBindingRequest{AdoptCurrentValue: new(true), Overrides: &own})
		wantStatus(t, res, http.StatusCreated)
		return decode[api.RotationBinding](t, res)
	}
	hr = create(o.blake, o.hr, "hr-portal", api.BindingOverrides{RotationThresholdDays: new(20), HeadsUpOffsetDays: new(45)})
	ci = create(o.blake, o.build, "ci", api.BindingOverrides{RotationThresholdDays: new(25)})
	wantStatus(t, o.h.claim(o.avery, o.payroll.Id, o.ops.Id), http.StatusOK)
	payroll = create(o.dana, o.payroll, "payroll-prod", api.BindingOverrides{RotationThresholdDays: new(22)})
	return hr, ci, payroll
}

// TestTeamLocks covers a Team owner Locking a Team default: the Defaults
// tab first lists the overrides it clears, for Team owners and Organization
// admins; saving clears them from the Team's bindings, and only the
// Team's, which then use the Locked value; each is audited, in the Team's
// and the app registration's Activity; a binding can't set another value
// of it; a Lock needs a value; and unlocking restores nothing.
func TestTeamLocks(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	hr, ci, payroll := o.withOverrides()

	want := []string{
		"Contoso Build Pipeline contoso-build-pipeline-client-secret rotationThresholdDays 25",
		"Contoso HR Portal contoso-hr-portal-client-secret rotationThresholdDays 20",
		"Contoso HR Portal contoso-hr-portal-client-secret headsUpOffsetDays 45",
	}
	if got := o.teamOverrides(o.blake, o.payments.Id); !slices.Equal(got, want) {
		t.Errorf("Payments' overrides = %q, want %q", got, want)
	}
	if got := o.teamOverrides(o.avery, o.payments.Id); !slices.Equal(got, want) {
		t.Errorf("Payments' overrides, as an Organization admin = %q", got)
	}
	o.addDana()
	wantError(t, h.get(o.dana.Client, teamOverridesPath(o.payments.Id)), http.StatusForbidden, "forbidden")
	wantError(t, h.get(o.blake.Client, teamOverridesPath(uuid.New())), http.StatusNotFound, "team_not_found")

	// A Lock needs a value to hold.
	res := o.lockTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{}, api.TeamDefaultLocks{RotationThresholdDays: true})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if e := decode[api.ValidationError](t, res); len(e.Violations) != 1 || e.Violations[0].Field != "rotationThresholdDays" ||
		e.Violations[0].Rule != api.LockNeedsValue {
		t.Errorf("a Lock of nothing = %+v", e)
	}

	res = o.lockTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21), HeadsUpOffsetDays: new(35)},
		api.TeamDefaultLocks{RotationThresholdDays: true})
	wantStatus(t, res, http.StatusOK)
	got := decode[api.TeamRotationDefaults](t, res)
	if got.Locked != (api.TeamDefaultLocks{RotationThresholdDays: true}) || got.Version != 1 {
		t.Errorf("saved = %+v", got)
	}
	if !sameValue(got.Effective.RotationThresholdDays, value(21, api.SourceTeam, api.LockedByTeam)) ||
		!sameValue(got.Effective.HeadsUpOffsetDays, value(35, api.SourceTeam)) {
		t.Errorf("in force = %s, %s", valueString(got.Effective.RotationThresholdDays), valueString(got.Effective.HeadsUpOffsetDays))
	}
	if got := o.teamDefaults(o.blake, o.payments.Id); got.Locked != (api.TeamDefaultLocks{RotationThresholdDays: true}) {
		t.Errorf("read back, the Locks = %+v", got.Locked)
	}

	// The Lock cleared the Team's overrides of it, and only those.
	if got, want := o.teamOverrides(o.blake, o.payments.Id), []string{"Contoso HR Portal contoso-hr-portal-client-secret headsUpOffsetDays 45"}; !slices.Equal(got, want) {
		t.Errorf("after the Lock, Payments' overrides = %q, want %q", got, want)
	}
	for _, b := range []api.RotationBinding{hr, ci} {
		got := o.binding(b.AppRegistrationId, b.Id)
		if got.Overrides.RotationThresholdDays != nil || !sameValue(got.Sources.RotationThresholdDays, value(21, api.SourceTeam, api.LockedByTeam)) {
			t.Errorf("%s after the Lock: own %v, %s", b.KeyVaultSecretName, got.Overrides.RotationThresholdDays, valueString(got.Sources.RotationThresholdDays))
		}
	}
	if got := o.binding(hr.AppRegistrationId, hr.Id); got.Overrides.HeadsUpOffsetDays == nil || *got.Overrides.HeadsUpOffsetDays != 45 {
		t.Errorf("hr-portal's own heads-up offset after the Lock = %v", got.Overrides.HeadsUpOffsetDays)
	}
	if got := o.binding(payroll.AppRegistrationId, payroll.Id); got.Overrides.RotationThresholdDays == nil || *got.Overrides.RotationThresholdDays != 22 {
		t.Errorf("Operations' binding lost its override to Payments' Lock: %v", got.Overrides.RotationThresholdDays)
	}

	// The change's entry lists each override it cleared...
	cleared := fmt.Sprintf(`[
		{"kind": "rotation_binding", "id": %q, "appRegistrationId": %q, "appRegistration": "Contoso Build Pipeline", "keyVaultSecretName": "contoso-build-pipeline-client-secret", "vaultUri": "https://contoso-payments.vault.azure.net/", "registeredVaultId": null, "registeredVault": null, "field": "rotationThresholdDays", "old": 25},
		{"kind": "rotation_binding", "id": %q, "appRegistrationId": %q, "appRegistration": "Contoso HR Portal", "keyVaultSecretName": "contoso-hr-portal-client-secret", "vaultUri": "https://contoso-payments.vault.azure.net/", "registeredVaultId": null, "registeredVault": null, "field": "rotationThresholdDays", "old": 20}
	]`, ci.Id, o.build.Id, hr.Id, o.hr.Id)
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_changed' AND team_id = $1
		AND acting_role = 'team_owner' AND details->'clearedOverrides' = $2::jsonb
		AND details->'to'->'locked' = '{"rotationThresholdDays": true}'`, o.payments.Id, cleared); n != 1 {
		t.Errorf("%d entries for the Lock list what it cleared", n)
	}
	// ...and each app registration gets one, which its Activity and the
	// Team's show.
	for _, app := range []api.AppRegistration{o.hr, o.build} {
		if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.overrides_cleared'
			AND app_registration_id = $1 AND team_id = $2 AND acting_role = 'team_owner'
			AND details->>'lockedBy' = 'team' AND details->>'team' = 'Payments' AND details->>'teamId' = $2::text
			AND jsonb_array_length(details->'cleared') = 1`, app.Id, o.payments.Id); n != 1 {
			t.Errorf("%d entries for %s's cleared override", n, app.DisplayName)
		}
		res := h.get(o.blake.Client, appPath(app.Id)+"/activity")
		wantStatus(t, res, http.StatusOK)
		if !slices.ContainsFunc(decode[api.AuditPage](t, res).Entries, func(e api.AuditEntry) bool { return e.Action == "app_registration.overrides_cleared" }) {
			t.Errorf("%s's Activity doesn't show its cleared override", app.DisplayName)
		}
	}
	res = h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/activity")
	wantStatus(t, res, http.StatusOK)
	if n := len(slices.DeleteFunc(decode[api.AuditPage](t, res).Entries, func(e api.AuditEntry) bool {
		return e.Action != "app_registration.overrides_cleared"
	})); n != 2 {
		t.Errorf("the Team's Activity shows %d cleared overrides, want 2", n)
	}

	// A binding of the Team can't set another value of it, naming the
	// Team; one equal to it is accepted and not kept.
	res = o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{VaultUri: new(testVault), Overrides: &api.BindingOverrides{RotationThresholdDays: new(20)}})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if e := decode[api.ValidationError](t, res); len(e.Violations) != 1 || e.Violations[0].Rule != api.Locked ||
		e.Violations[0].Message != "The Payments Team's defaults lock the rotation to 21 days before expiry. Leave it at 21 days, or ask a Team owner to unlock it." {
		t.Errorf("an override of the Team's Lock = %+v", e)
	}
	res = o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{VaultUri: new(testVault), Overrides: &api.BindingOverrides{RotationThresholdDays: new(21)}})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.RotationBinding](t, res); got.Overrides.RotationThresholdDays != nil {
		t.Errorf("an override equal to the Lock was kept: %v", *got.Overrides.RotationThresholdDays)
	}

	// Saving the Lock again clears and records nothing more.
	wantStatus(t, o.lockTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21), HeadsUpOffsetDays: new(35)},
		api.TeamDefaultLocks{RotationThresholdDays: true}), http.StatusOK)
	if v := h.teamDefaultsVersion(o.payments.Id); v != 1 {
		t.Errorf("saving the same Lock made version %d", v)
	}

	// Unlocking restores nothing: the audit log has what it cleared.
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21)}), http.StatusOK)
	if got := o.binding(ci.AppRegistrationId, ci.Id); got.Overrides.RotationThresholdDays != nil ||
		!sameValue(got.Sources.RotationThresholdDays, value(21, api.SourceTeam)) {
		t.Errorf("ci after unlocking: %s", valueString(got.Sources.RotationThresholdDays))
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.overrides_cleared'`); n != 2 {
		t.Errorf("%d entries for cleared overrides, want only the Lock's 2", n)
	}
}

// TestOrganizationLockClearsTeamLocks covers an Organization Lock of a
// value a Team Locks: it wins, the Team's value and Lock of it go, with the
// Team's other Locks staying, and the Team's entry records the Lock it
// cleared. The Team can't Lock it again, and a Lock equal to the
// Organization's is accepted and not kept.
func TestOrganizationLockClearsTeamLocks(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, o.lockTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21), HeadsUpOffsetDays: new(35)},
		api.TeamDefaultLocks{RotationThresholdDays: true, HeadsUpOffsetDays: true}), http.StatusOK)

	d := builtinDefaults()
	d.RotationThreshold = api.DaysDefault{Days: 30, Locked: true}
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	got := o.teamDefaults(o.blake, o.payments.Id)
	if got.Own.RotationThresholdDays != nil || got.Locked != (api.TeamDefaultLocks{HeadsUpOffsetDays: true}) {
		t.Errorf("after the Organization's Lock: own %+v, Locked %+v", got.Own, got.Locked)
	}
	if !sameValue(got.Effective.RotationThresholdDays, value(30, api.SourceOrganization, api.LockedByOrganization)) ||
		!sameValue(got.Effective.HeadsUpOffsetDays, value(35, api.SourceTeam, api.LockedByTeam)) {
		t.Errorf("in force = %s, %s", valueString(got.Effective.RotationThresholdDays), valueString(got.Effective.HeadsUpOffsetDays))
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_cleared' AND team_id = $1
		AND details->'cleared' = '[{"teamId": "`+o.payments.Id.String()+`", "team": "Payments", "field": "rotationThresholdDays", "old": 21, "locked": true}]'`,
		o.payments.Id); n != 1 {
		t.Errorf("%d entries record the Team Lock the Organization's cleared", n)
	}

	res := o.lockTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21), HeadsUpOffsetDays: new(35)},
		api.TeamDefaultLocks{RotationThresholdDays: true, HeadsUpOffsetDays: true})
	wantError(t, res, http.StatusConflict, "locked_by_organization")
	res = o.lockTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(30), HeadsUpOffsetDays: new(35)},
		api.TeamDefaultLocks{RotationThresholdDays: true, HeadsUpOffsetDays: true})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.TeamRotationDefaults](t, res); got.Own.RotationThresholdDays != nil || got.Locked.RotationThresholdDays {
		t.Errorf("a Lock equal to the Organization's was kept: %+v, %+v", got.Own, got.Locked)
	}
}

// holdOrganization takes the Organization's lock, as a change does, in
// another process, until release.
func (o *bindingsOrg) holdOrganization() (other *pgxpool.Pool, release func()) {
	o.h.t.Helper()
	t := o.h.t
	other = dbtest.OtherProcess(t, o.h.pool)
	tx, err := other.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(t.Context()) })
	if _, err := tx.Exec(t.Context(), `SELECT id FROM organizations WHERE id = $1 FOR UPDATE`, o.orgID); err != nil {
		t.Fatal(err)
	}
	return other, func() {
		t.Helper()
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// waitForLocks waits until n queries are waiting for a lock.
func (o *bindingsOrg) waitForLocks(other *pgxpool.Pool, n int) {
	o.h.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting int
		if err := other.QueryRow(o.h.t.Context(), `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			o.h.t.Fatal(err)
		}
		if waiting >= n {
			return
		}
		if time.Now().After(deadline) {
			o.h.t.Fatalf("%d queries waited for a lock, want %d", waiting, n)
		}
	}
}

// newRacingBindingsOrg is a bindingsOrg whose API has connections enough
// for two requests to wait for the Organization's lock at once.
func newRacingBindingsOrg(t *testing.T) *bindingsOrg {
	t.Helper()
	return newBindingsOrgWith(t, harnessOptions{pool: tracedPool(t, nil)})
}

// race runs first and then second, each waiting for the Organization's
// lock behind the one before it, and returns their responses once both
// have the lock in turn.
func (o *bindingsOrg) race(first, second func() *response) (*response, *response) {
	o.h.t.Helper()
	other, release := o.holdOrganization()
	a, b := make(chan *response, 1), make(chan *response, 1)
	go func() { a <- first() }()
	o.waitForLocks(other, 1)
	go func() { b <- second() }()
	o.waitForLocks(other, 2)
	release()
	return <-a, <-b
}

// TestTeamLockRacesBindingEdit covers a Team owner Locking a value while
// another edits a binding's own value of it, each waiting for the other's
// lock. Whichever goes first, no binding keeps an override of a Locked
// value: a Lock first refuses the edit, and an edit first is cleared by the
// Lock, and audited.
func TestTeamLockRacesBindingEdit(t *testing.T) {
	t.Parallel()
	for _, lockFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "the Lock first", false: "the edit first"}[lockFirst], func(t *testing.T) {
			parallel(t)
			o := newRacingBindingsOrg(t)
			h := o.h
			res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
			wantStatus(t, res, http.StatusCreated)
			hr := decode[api.RotationBinding](t, res)
			lock := func() *response {
				return o.lockTeamDefaults(o.avery, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21)},
					api.TeamDefaultLocks{RotationThresholdDays: true})
			}
			edit := func() *response {
				return o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{VaultUri: new(testVault), Overrides: &api.BindingOverrides{RotationThresholdDays: new(25)}})
			}
			if lockFirst {
				locked, edited := o.race(lock, edit)
				wantStatus(t, locked, http.StatusOK)
				wantStatus(t, edited, http.StatusUnprocessableEntity)
			} else {
				edited, locked := o.race(edit, lock)
				wantStatus(t, edited, http.StatusOK)
				wantStatus(t, locked, http.StatusOK)
				if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.overrides_cleared'
					AND app_registration_id = $1 AND details->>'lockedBy' = 'team'`, o.hr.Id); n != 1 {
					t.Errorf("%d entries record the override the Lock cleared", n)
				}
			}
			if got := o.binding(o.hr.Id, hr.Id); got.Overrides.RotationThresholdDays != nil ||
				!sameValue(got.Sources.RotationThresholdDays, value(21, api.SourceTeam, api.LockedByTeam)) {
				t.Errorf("the binding keeps %v under the Lock: %s", got.Overrides.RotationThresholdDays, valueString(got.Sources.RotationThresholdDays))
			}
		})
	}
}

// TestOrganizationLockRacesTeamLock covers an Organization admin Locking a
// value while a Team owner Locks the Team's own value of it. Whichever goes
// first, the Organization's Lock wins and the Team keeps neither value nor
// Lock of it: an Organization Lock first refuses the Team's, and a Team
// Lock first is cleared by the Organization's, and audited.
func TestOrganizationLockRacesTeamLock(t *testing.T) {
	t.Parallel()
	for _, orgFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "the Organization first", false: "the Team first"}[orgFirst], func(t *testing.T) {
			parallel(t)
			o := newRacingBindingsOrg(t)
			h := o.h
			d := builtinDefaults()
			d.RotationThreshold = api.DaysDefault{Days: 30, Locked: true}
			orgLock := func() *response { return h.setDefaults(o.avery, "contoso", d) }
			teamLock := func() *response {
				return o.lockTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21)},
					api.TeamDefaultLocks{RotationThresholdDays: true})
			}
			if orgFirst {
				org, team := o.race(orgLock, teamLock)
				wantStatus(t, org, http.StatusOK)
				wantError(t, team, http.StatusConflict, "locked_by_organization")
			} else {
				team, org := o.race(teamLock, orgLock)
				wantStatus(t, team, http.StatusOK)
				wantStatus(t, org, http.StatusOK)
				if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_cleared' AND team_id = $1
					AND details->'cleared'->0->>'locked' = 'true'`, o.payments.Id); n != 1 {
					t.Errorf("%d entries record the Team Lock the Organization's cleared", n)
				}
			}
			got := o.teamDefaults(o.blake, o.payments.Id)
			if got.Own.RotationThresholdDays != nil || got.Locked.RotationThresholdDays ||
				!sameValue(got.Effective.RotationThresholdDays, value(30, api.SourceOrganization, api.LockedByOrganization)) {
				t.Errorf("the Team keeps %+v, Locked %+v, under the Organization's Lock", got.Own, got.Locked)
			}
		})
	}
}
