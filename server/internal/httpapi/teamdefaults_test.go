package httpapi_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
)

// Team defaults (#336): a layer between the Organization defaults and each
// Rotation binding's own values, inherited live.

func teamDefaultsPath(teamID uuid.UUID) string {
	return teamPath("contoso", teamID) + "/rotation-defaults"
}

// teamDefaultsVersion is the version of a Team's defaults there is now, as
// a change must name it: 0 if it has never saved any.
func (h *harness) teamDefaultsVersion(teamID uuid.UUID) int {
	h.t.Helper()
	var v int
	if err := h.pool.QueryRow(h.t.Context(),
		`SELECT coalesce((SELECT version FROM team_rotation_defaults WHERE team_id = $1), 0)`, teamID).Scan(&v); err != nil {
		h.t.Fatal(err)
	}
	return v
}

func (o *bindingsOrg) teamDefaults(b *browser, teamID uuid.UUID) api.TeamRotationDefaults {
	o.h.t.Helper()
	res := o.h.get(b.Client, teamDefaultsPath(teamID))
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.TeamRotationDefaults](o.h.t, res)
}

// setTeamDefaults saves a Team's own values over the version there is.
func (o *bindingsOrg) setTeamDefaults(b *browser, teamID uuid.UUID, own api.TeamDefaultValues) *response {
	o.h.t.Helper()
	return o.h.call(b, http.MethodPut, teamDefaultsPath(teamID),
		api.SetTeamRotationDefaultsRequest{Own: own, Version: o.h.teamDefaultsVersion(teamID)})
}

func value(days int, source api.RotationValueSource, lockedBy ...api.RotationValueLockedBy) api.RotationValue {
	v := api.RotationValue{Days: days, Source: source}
	if len(lockedBy) > 0 {
		v.LockedBy = &lockedBy[0]
	}
	return v
}

func sameValue(a, b api.RotationValue) bool {
	return a.Days == b.Days && a.Source == b.Source && (a.LockedBy == nil) == (b.LockedBy == nil) &&
		(a.LockedBy == nil || *a.LockedBy == *b.LockedBy)
}

func wantValues(t *testing.T, what string, got, want api.RotationValues) {
	t.Helper()
	for _, x := range []struct {
		name      string
		got, want api.RotationValue
	}{
		{"lifetimeDays", got.LifetimeDays, want.LifetimeDays},
		{"rotationThresholdDays", got.RotationThresholdDays, want.RotationThresholdDays},
		{"headsUpOffsetDays", got.HeadsUpOffsetDays, want.HeadsUpOffsetDays},
		{"deletionWarningOffsetDays", got.DeletionWarningOffsetDays, want.DeletionWarningOffsetDays},
		{"gracePeriodDays", got.GracePeriodDays, want.GracePeriodDays},
	} {
		if !sameValue(x.got, x.want) {
			t.Errorf("%s %s = %s, want %s", what, x.name, valueString(x.got), valueString(x.want))
		}
	}
}

func valueString(v api.RotationValue) string {
	by := "nobody"
	if v.LockedBy != nil {
		by = string(*v.LockedBy)
	}
	return fmt.Sprintf("%d from %s, Locked by %s", v.Days, v.Source, by)
}

// organizationValues are what a binding uses where nothing below the
// Organization sets anything, under the built-in defaults.
func organizationValues() api.RotationValues {
	return api.RotationValues{
		LifetimeDays:              value(180, api.SourceOrganization),
		RotationThresholdDays:     value(30, api.SourceOrganization),
		HeadsUpOffsetDays:         value(40, api.SourceOrganization),
		DeletionWarningOffsetDays: value(15, api.SourceOrganization),
		GracePeriodDays:           value(0, api.SourceOrganization),
	}
}

// TestTeamRotationDefaults covers reading and changing a Team's defaults:
// its Team members read them, its Team owners and Organization admins
// change them, over the version they read; each change is audited, in the
// Team's Activity, and saving the same values again records nothing.
func TestTeamRotationDefaults(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	path := teamDefaultsPath(o.payments.Id)

	// Dana isn't on Payments yet.
	wantError(t, h.get(o.dana.Client, path), http.StatusForbidden, "team_member_required")
	wantError(t, h.get(o.blake.Client, teamDefaultsPath(uuid.New())), http.StatusNotFound, "team_not_found")

	got := o.teamDefaults(o.blake, o.payments.Id)
	if got.TeamId != o.payments.Id || got.Version != 0 || got.UpdatedAt != nil || got.UpdatedBy != nil || !got.CanManage ||
		got.Own != (api.TeamDefaultValues{}) {
		t.Errorf("a Team that never saved any = %+v", got)
	}
	wantValues(t, "never saved", got.Effective, organizationValues())

	res := o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21), LifetimeDays: new(365)})
	wantStatus(t, res, http.StatusOK)
	got = decode[api.TeamRotationDefaults](t, res)
	if got.Version != 1 || got.UpdatedBy == nil || got.UpdatedBy.Id != o.blake.accountID || got.UpdatedAt == nil ||
		*got.Own.RotationThresholdDays != 21 || *got.Own.LifetimeDays != 365 || got.Own.HeadsUpOffsetDays != nil {
		t.Errorf("saved = %+v", got)
	}
	want := organizationValues()
	want.LifetimeDays = value(365, api.SourceTeam)
	want.RotationThresholdDays = value(21, api.SourceTeam)
	wantValues(t, "saved", got.Effective, want)

	// A Team member reads them, but may not change them.
	o.addDana()
	if got := o.teamDefaults(o.dana, o.payments.Id); got.CanManage || got.Version != 1 {
		t.Errorf("as a Team member = %+v", got)
	}
	wantError(t, o.setTeamDefaults(o.dana, o.payments.Id, api.TeamDefaultValues{}), http.StatusForbidden, "forbidden")

	// A save from before someone else's is refused.
	wantError(t, h.call(o.blake, http.MethodPut, path, api.SetTeamRotationDefaultsRequest{
		Own: api.TeamDefaultValues{RotationThresholdDays: new(22)}, Version: 0,
	}), http.StatusConflict, "version_conflict")

	// The same values again change and record nothing.
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21), LifetimeDays: new(365)}), http.StatusOK)
	if v := h.teamDefaultsVersion(o.payments.Id); v != 1 {
		t.Errorf("saving the same values made version %d", v)
	}

	// An Organization admin on no Team changes them as one.
	wantStatus(t, o.setTeamDefaults(o.avery, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21), HeadsUpOffsetDays: new(35)}), http.StatusOK)

	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_changed' AND team_id = $1
		AND target_type = 'team' AND target_id = $1::text`, o.payments.Id); n != 2 {
		t.Errorf("%d audit entries for the changes, want 2", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_changed'
		AND acting_role = 'team_owner' AND actor_account_id = $1
		AND details->'from' = '{"lifetimeDays": null, "rotationThresholdDays": null, "headsUpOffsetDays": null, "deletionWarningOffsetDays": null, "gracePeriodDays": null, "locked": {}}'
		AND details->'to' @> '{"lifetimeDays": 365, "rotationThresholdDays": 21, "headsUpOffsetDays": null}'
		AND details->>'team' = 'Payments'`, o.blake.accountID); n != 1 {
		t.Errorf("%d entries record the Team owner's change, from nothing", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_changed'
		AND acting_role = 'organization_admin' AND details->'from' @> '{"lifetimeDays": 365}' AND details->'to' @> '{"lifetimeDays": null, "headsUpOffsetDays": 35}'`); n != 1 {
		t.Errorf("%d entries record the Organization admin's change", n)
	}
	res = h.get(o.dana.Client, teamPath("contoso", o.payments.Id)+"/activity")
	wantStatus(t, res, http.StatusOK)
	shown := 0
	for _, e := range decode[api.AuditPage](t, res).Entries {
		if e.Action == "team.rotation_defaults_changed" {
			shown++
		}
	}
	if shown != 2 {
		t.Errorf("the Team's Activity shows %d changes, want 2", shown)
	}

	// Values that break a rule with the Organization's where the Team sets
	// none are refused, and nothing changes.
	res = o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(45)})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if e := decode[api.ValidationError](t, res); e.Code != "invalid_team_defaults" || len(e.Violations) != 1 ||
		e.Violations[0].Field != "headsUpOffsetDays" || e.Violations[0].Rule != api.HeadsUpAboveThreshold {
		t.Errorf("422 = %+v", e)
	}
	longest := builtinDefaults()
	longest.Lifetime.MaxDays = 200
	wantStatus(t, h.setDefaults(o.avery, "contoso", longest), http.StatusOK)
	res = o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(201)})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if e := decode[api.ValidationError](t, res); len(e.Violations) != 1 || e.Violations[0].Rule != api.LifetimeNotAllowed ||
		!strings.Contains(e.Violations[0].Message, "Choose 200 days or less.") {
		t.Errorf("422 = %+v", e)
	}
	if v := h.teamDefaultsVersion(o.payments.Id); v != 2 {
		t.Errorf("a refused save made version %d", v)
	}

	// Saving nothing keeps the row, so its version goes on counting.
	res = o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.TeamRotationDefaults](t, res); got.Version != 3 || got.Own != (api.TeamDefaultValues{}) {
		t.Errorf("cleared = %+v", got)
	} else {
		wantValues(t, "cleared", got.Effective, organizationValues())
	}
	if n := h.count(`SELECT count(*) FROM team_rotation_defaults WHERE team_id = $1`, o.payments.Id); n != 1 {
		t.Errorf("%d rows for the Team after clearing", n)
	}
	// A Team's defaults never touch another Team's.
	if got := o.teamDefaults(o.dana, o.ops.Id); got.Version != 0 || got.Own != (api.TeamDefaultValues{}) {
		t.Errorf("Operations' defaults = %+v", got)
	}
}

// TestBindingsFollowTeamDefaults covers Rotation bindings inheriting their
// Team's defaults live: a binding that sets nothing follows them as they
// change, one with its own value keeps it, the binding says where each
// value comes from, and another Team's bindings never follow them.
func TestBindingsFollowTeamDefaults(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res)
	wantValues(t, "a new binding", hr.Sources, organizationValues())
	res = o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{
		Overrides: &api.BindingOverrides{RotationThresholdDays: new(25), HeadsUpOffsetDays: new(100)}, AdoptCurrentValue: new(true),
	})
	wantStatus(t, res, http.StatusCreated)
	build := decode[api.RotationBinding](t, res)
	res = o.createBinding(o.dana, o.export, "export", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	export := decode[api.RotationBinding](t, res)

	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(365), RotationThresholdDays: new(21)}), http.StatusOK)

	binding := func(app api.AppRegistration, id uuid.UUID) api.RotationBinding {
		t.Helper()
		res := h.get(o.blake.Client, bindingPath(app.Id, id))
		wantStatus(t, res, http.StatusOK)
		return decode[api.RotationBinding](t, res)
	}
	got := binding(o.hr, hr.Id)
	want := organizationValues()
	want.LifetimeDays = value(365, api.SourceTeam)
	want.RotationThresholdDays = value(21, api.SourceTeam)
	wantValues(t, "HR Portal's binding", got.Sources, want)
	if got.Effective == nil || got.Effective.RotationThresholdDays != 21 || got.Effective.LifetimeDays != 365 || got.Overrides.RotationThresholdDays != nil {
		t.Errorf("HR Portal's binding follows the Team: effective %+v, overrides %+v", got.Effective, got.Overrides)
	}
	got = binding(o.build, build.Id)
	want.RotationThresholdDays = value(25, api.SourceBinding)
	want.HeadsUpOffsetDays = value(100, api.SourceBinding)
	wantValues(t, "Build Pipeline's binding", got.Sources, want)
	if got.Effective == nil || got.Effective.RotationThresholdDays != 25 || got.Effective.LifetimeDays != 365 {
		t.Errorf("Build Pipeline's binding keeps its own threshold: %+v", got.Effective)
	}
	// Another Team's binding follows the Organization.
	res = h.get(o.dana.Client, bindingPath(o.export.Id, export.Id))
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.RotationBinding](t, res); got.Effective == nil || got.Effective.RotationThresholdDays != 30 {
		t.Errorf("Operations' binding = %+v", got.Effective)
	} else {
		wantValues(t, "Operations' binding", got.Sources, organizationValues())
	}

	// A change to the Team default reaches the bindings that follow it.
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(365), RotationThresholdDays: new(20)}), http.StatusOK)
	if got := binding(o.hr, hr.Id); got.Effective == nil || got.Effective.RotationThresholdDays != 20 {
		t.Errorf("after the change, HR Portal's binding = %+v", got.Effective)
	}
	// The app registration's page lists them the same way.
	if d := o.detail(o.hr.Id); len(d.Bindings) != 1 || !sameValue(d.Bindings[0].Sources.RotationThresholdDays, value(20, api.SourceTeam)) {
		t.Errorf("the app registration's bindings = %+v", d.Bindings)
	}

	// A Team default that a binding's own values no longer fit leaves the
	// binding as it is, and says why, as an Organization default does.
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(90)}), http.StatusOK)
	got = binding(o.build, build.Id)
	if got.Effective != nil || got.InvalidReason == nil || !strings.Contains(*got.InvalidReason, "The Heads-up email must go out after the client secret is created: fewer than 90 days before expiry") ||
		got.Overrides.HeadsUpOffsetDays == nil || *got.Overrides.HeadsUpOffsetDays != 100 {
		t.Errorf("Build Pipeline's binding under a 90-day Lifetime: effective %+v, invalid %v", got.Effective, got.InvalidReason)
	}
	if !sameValue(got.Sources.LifetimeDays, value(90, api.SourceTeam)) {
		t.Errorf("its Lifetime = %s", valueString(got.Sources.LifetimeDays))
	}
	// And a binding's values are checked against the Team's when it's saved.
	res = h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, hr.Id), api.UpdateRotationBindingRequest{
		VaultUri: new(hr.VaultUri), KeyVaultSecretName: hr.KeyVaultSecretName,
		Overrides: &api.BindingOverrides{HeadsUpOffsetDays: new(100)},
	})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if e := decode[api.ValidationError](t, res); !slices.ContainsFunc(e.Violations, func(v api.Violation) bool {
		return v.Field == "headsUpOffsetDays" && v.Rule == api.HeadsUpBelowLifetime
	}) {
		t.Errorf("422 = %+v", e)
	}

	if n := h.count(`SELECT count(*) FROM team_rotation_defaults WHERE team_id = $1`, o.ops.Id); n != 0 {
		t.Errorf("Operations has %d rows of defaults", n)
	}
}

// TestOrganizationLockClearsTeamDefaults covers an Organization admin
// locking a default that Teams set their own values of: nothing below a
// Locked Organization default keeps a value of it, so each Team's goes,
// its other values stay, and each Team gets an audit entry in its
// Activity. Afterwards a Team can't set its own, though a value equal to
// the Organization's is accepted and not kept.
func TestOrganizationLockClearsTeamDefaults(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21), HeadsUpOffsetDays: new(35)}), http.StatusOK)
	wantStatus(t, o.setTeamDefaults(o.dana, o.ops.Id, api.TeamDefaultValues{RotationThresholdDays: new(25)}), http.StatusOK)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res)

	// The Defaults page lists what a Lock would clear.
	res = h.get(o.avery.Client, "/api/v1/orgs/contoso/defaults/overrides")
	wantStatus(t, res, http.StatusOK)
	var lines []string
	for _, x := range decode[api.RotationOverrides](t, res).TeamDefaults {
		lines = append(lines, fmt.Sprintf("%s %s %d %t", x.Team, x.Field, x.Days, x.Locked))
	}
	if want := []string{"Operations rotationThresholdDays 25 false", "Payments rotationThresholdDays 21 false", "Payments headsUpOffsetDays 35 false"}; !slices.Equal(lines, want) {
		t.Errorf("the Teams' defaults listed = %q, want %q", lines, want)
	}
	wantError(t, h.get(o.blake.Client, "/api/v1/orgs/contoso/defaults/overrides"), http.StatusForbidden, "organization_admin_required")

	d := builtinDefaults()
	d.RotationThreshold = api.DaysDefault{Days: 30, Locked: true}
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)

	got := o.teamDefaults(o.blake, o.payments.Id)
	if got.Own.RotationThresholdDays != nil || got.Own.HeadsUpOffsetDays == nil || *got.Own.HeadsUpOffsetDays != 35 || got.Version != 2 {
		t.Errorf("Payments' defaults after the Lock = %+v", got)
	}
	if !sameValue(got.Effective.RotationThresholdDays, value(30, api.SourceOrganization, api.LockedByOrganization)) {
		t.Errorf("Payments' threshold = %s", valueString(got.Effective.RotationThresholdDays))
	}
	if got := o.teamDefaults(o.dana, o.ops.Id); got.Own.RotationThresholdDays != nil {
		t.Errorf("Operations' defaults after the Lock = %+v", got.Own)
	}
	res = h.get(o.blake.Client, bindingPath(o.hr.Id, hr.Id))
	wantStatus(t, res, http.StatusOK)
	if b := decode[api.RotationBinding](t, res); !sameValue(b.Sources.RotationThresholdDays, value(30, api.SourceOrganization, api.LockedByOrganization)) ||
		!sameValue(b.Sources.HeadsUpOffsetDays, value(35, api.SourceTeam)) {
		t.Errorf("HR Portal's binding = %s, %s", valueString(b.Sources.RotationThresholdDays), valueString(b.Sources.HeadsUpOffsetDays))
	}

	// The Organization's entry lists each Team's value it cleared...
	want := fmt.Sprintf(`[
		{"teamId": %q, "team": "Operations", "field": "rotationThresholdDays", "old": 25, "locked": false},
		{"teamId": %q, "team": "Payments", "field": "rotationThresholdDays", "old": 21, "locked": false}
	]`, o.ops.Id, o.payments.Id)
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization_defaults.changed'
		AND details->'clearedTeamDefaults' = $1::jsonb AND NOT details ? 'clearedOverrides'`, want); n != 1 {
		t.Errorf("%d Organization entries list the cleared Team defaults", n)
	}
	// ...and each Team gets one of its own, which its Activity shows.
	for _, team := range []api.Team{o.payments, o.ops} {
		if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_cleared'
			AND acting_role = 'organization_admin' AND team_id = $1 AND target_type = 'team' AND target_id = $1::text
			AND details->>'reason' = 'organization_lock' AND jsonb_array_length(details->'cleared') = 1`, team.Id); n != 1 {
			t.Errorf("%d entries for %s's cleared default", n, team.Name)
		}
	}
	res = h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/activity")
	wantStatus(t, res, http.StatusOK)
	if !slices.ContainsFunc(decode[api.AuditPage](t, res).Entries, func(e api.AuditEntry) bool { return e.Action == "team.rotation_defaults_cleared" }) {
		t.Error("Payments' Activity doesn't show its cleared default")
	}

	// A Team can't set its own value of a Locked default; one equal to it
	// is accepted, and not kept.
	res = o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21), HeadsUpOffsetDays: new(35)})
	wantError(t, res, http.StatusConflict, "locked_by_organization")
	res = o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(30), HeadsUpOffsetDays: new(35)})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.TeamRotationDefaults](t, res); got.Own.RotationThresholdDays != nil || got.Version != 2 {
		t.Errorf("a value equal to the Locked one = %+v", got)
	}

	// Unlocking restores nothing.
	d.RotationThreshold.Locked = false
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	if got := o.teamDefaults(o.blake, o.payments.Id); got.Own.RotationThresholdDays != nil {
		t.Errorf("after unlocking, Payments' threshold = %v", *got.Own.RotationThresholdDays)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_cleared'`); n != 2 {
		t.Errorf("%d entries for cleared Team defaults, want only the Lock's 2", n)
	}
}

// TestTeamLifetimeMeetsItsEntraTenants covers a Team's Lifetime against
// the passwordLifetime policies of the Entra tenants its claimed app
// registrations are in, and only those: another Entra tenant's policy
// doesn't stop it, as it would an Organization default.
func TestTeamLifetimeMeetsItsEntraTenants(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	// Payments claims app registrations of the Contoso Entra tenant only.
	h.exec(`UPDATE entra_tenants SET password_lifetime_status = 'set', password_lifetime_days = 90 WHERE tenant_id = $1`, o.fabr)
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(365)}), http.StatusOK)

	h.exec(`UPDATE entra_tenants SET password_lifetime_status = 'set', password_lifetime_days = 180 WHERE tenant_id = $1`, o.contoso)
	res := o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(545)})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	e := decode[api.ValidationError](t, res)
	if len(e.Violations) != 1 || e.Violations[0].Rule != api.LifetimePolicyCap || !strings.Contains(e.Violations[0].Message, `"Contoso"`) {
		t.Errorf("422 = %+v", e)
	}
	// A saved Lifetime the policy has since tightened below doesn't block
	// changing anything else.
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(365), RotationThresholdDays: new(21)}), http.StatusOK)
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(180)}), http.StatusOK)
}

// adoptHRPortal binds HR Portal's client secret, adopting it as current,
// so nothing rotates yet, and returns the binding.
func (o *bindingsOrg) adoptHRPortal() api.RotationBinding {
	o.h.t.Helper()
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(o.h.t, res, http.StatusCreated)
	return decode[api.RotationBinding](o.h.t, res)
}

// expiresIn moves a binding's current client secret's expiry, as Lookout
// tracks it, to days from now.
func (o *bindingsOrg) expiresIn(bindingID uuid.UUID, days int) {
	o.h.t.Helper()
	o.h.exec(`UPDATE binding_client_secrets SET end_at = now() + make_interval(days => $2)
		WHERE binding_id = $1 AND role = 'current'`, bindingID, days)
}

// TestRotatorFollowsTheTeamThreshold covers the rotation itself, not only
// the scheduler's query, deciding a binding is due by its Team's rotation
// threshold: with the Organization's 30 days, a client secret 40 days from
// expiry isn't due; with the Team's 45, it is, and Rotate rotates it.
func TestRotatorFollowsTheTeamThreshold(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.adoptHRPortal()
	o.expiresIn(b.Id, 40)

	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeSkipped || err != nil {
		t.Fatalf("under the Organization's threshold of 30 days: %s, %v", out, err)
	}
	if due, err := bindings.DueBindings(t.Context(), dbqOf(h)); err != nil || slices.Contains(due, b.Id) {
		t.Fatalf("due under the Organization's threshold: %v, %v", due, err)
	}

	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{
		RotationThresholdDays: new(45), HeadsUpOffsetDays: new(50),
	}), http.StatusOK)
	if due, err := bindings.DueBindings(t.Context(), dbqOf(h)); err != nil || !slices.Contains(due, b.Id) {
		t.Fatalf("not due under the Team's threshold: %v, %v", due, err)
	}
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("under the Team's threshold of 45 days: %s, %v", out, err)
	}
	if got := o.binding(o.hr.Id, b.Id).CurrentClientSecret; got == nil || got.KeyId == b.CurrentClientSecret.KeyId {
		t.Errorf("the current client secret is still %v", got)
	}
}

// TestLifecycleFollowsTeamDefaults covers the Heads-up and the Deletion
// warning going out at the Team's offsets, 50 and 10 days, not the
// Organization's 40 and 15.
func TestLifecycleFollowsTeamDefaults(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{
		HeadsUpOffsetDays: new(50), DeletionWarningOffsetDays: new(10),
	}), http.StatusOK)
	b := o.adoptHRPortal()
	key, end := b.CurrentClientSecret.KeyId, *b.CurrentClientSecret.EndAt
	clock := h.useClock()

	// A day before the Team's heads-up offset: nothing.
	clock.Set(end.Add(-51 * day))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); len(got) != 0 {
		t.Fatalf("51 days before expiry: %v", got)
	}
	// At the Team's heads-up offset, 10 days before the Organization's.
	clock.Set(end.Add(-50*day + time.Hour))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); !slices.Equal(got, []string{"heads_up:50"}) {
		t.Fatalf("at the Team's heads-up offset: %v", got)
	}

	// The Organization's rotation threshold, which the Team keeps, trips.
	clock.Set(end.Add(-30*day + time.Hour))
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("rotate: %s, %v", out, err)
	}
	// The Organization's deletion-warning offset passes, and nothing goes
	// out; the Team's comes, and the Deletion warning does.
	clock.Set(end.Add(-11 * day))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); !slices.Equal(got, []string{"heads_up:50"}) {
		t.Fatalf("11 days before expiry: %v", got)
	}
	clock.Set(end.Add(-10*day + time.Hour))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); !slices.Equal(got, []string{"deletion_warning:10", "heads_up:50"}) {
		t.Fatalf("at the Team's deletion-warning offset: %v", got)
	}
}

// TestRotatingFilterFollowsTeamThreshold covers the master list's "rotating
// within" filter by the Team's rotation threshold: a client secret 40 days
// from expiry rotates in 10 days under the Organization's 30, and is due
// already under the Team's 45.
func TestRotatingFilterFollowsTeamThreshold(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.adoptHRPortal()
	o.expiresIn(b.Id, 40)
	rotating := func() []string {
		t.Helper()
		var names []string
		for _, a := range h.appRegistrations(o.avery, "contoso", "rotatingWithinDays=5") {
			names = append(names, a.DisplayName)
		}
		return names
	}
	if got := rotating(); len(got) != 0 {
		t.Fatalf("rotating within 5 days under the Organization's threshold: %v", got)
	}
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{
		RotationThresholdDays: new(45), HeadsUpOffsetDays: new(50),
	}), http.StatusOK)
	if got := rotating(); !slices.Equal(got, []string{"Contoso HR Portal"}) {
		t.Errorf("rotating within 5 days under the Team's threshold: %v", got)
	}
}
