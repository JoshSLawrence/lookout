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

// Team defaults (#336): what a new Rotation binding of a Team starts with,
// over the Organization defaults (ADR-0016).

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

// organizationValues are a Team's defaults where it sets none, under the
// built-in defaults.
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

// TestTeamDefaultsLeaveBindingsAlone covers what a Team's defaults do for
// its Rotation bindings: a change to them moves none that exists, one that
// takes them starts with them, each says what a new one would use, and
// another Team's bindings have nothing to do with them.
func TestTeamDefaultsLeaveBindingsAlone(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	hr := o.adoptHRPortal()
	res := o.createBinding(o.dana, o.export, "export", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	export := decode[api.RotationBinding](t, res)

	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(365), RotationThresholdDays: new(21)}), http.StatusOK)
	got := o.binding(o.hr.Id, hr.Id)
	if got.Schedule != builtinSchedule() || got.InvalidReason != nil || !got.UpdatedAt.Equal(hr.UpdatedAt) {
		t.Errorf("HR Portal's binding changed with its Team's defaults: %+v", got.Schedule)
	}
	want := api.BindingDefaults{
		LifetimeDays: api.BindingDefault{Days: 365}, RotationThresholdDays: api.BindingDefault{Days: 21},
		HeadsUpOffsetDays: api.BindingDefault{Days: 40}, DeletionWarningOffsetDays: api.BindingDefault{Days: 15},
		GracePeriodDays: api.BindingDefault{Days: 0}, MaxLifetimeDays: 730,
	}
	if got.Defaults != want {
		t.Errorf("HR Portal's binding says a new one uses %+v, want %+v", got.Defaults, want)
	}
	// The app registration's page lists it the same way.
	if d := o.detail(o.hr.Id); len(d.Bindings) != 1 || d.Bindings[0].Schedule != got.Schedule || d.Bindings[0].Defaults != want {
		t.Errorf("the app registration's bindings = %+v", d.Bindings)
	}
	// Another Team's says what the Organization's defaults are.
	if got := o.binding(o.export.Id, export.Id); got.Schedule != builtinSchedule() || got.Defaults.RotationThresholdDays.Days != 30 {
		t.Errorf("Operations' binding = %+v, and a new one %+v", got.Schedule, got.Defaults)
	}

	// One created now starts with them, and keeps them.
	res = o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	ci := decode[api.RotationBinding](t, res)
	if ci.Schedule != (days{Lifetime: new(365), Rotation: new(21)}.in(builtinSchedule())) {
		t.Errorf("a new binding = %+v, want the Team's defaults", ci.Schedule)
	}
	// Even defaults it couldn't be created with now, which refuse only a
	// new one.
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(30), RotationThresholdDays: new(10),
		HeadsUpOffsetDays: new(20), DeletionWarningOffsetDays: new(5)}), http.StatusOK)
	if got := o.binding(o.build.Id, ci.Id); got.Schedule != ci.Schedule || got.InvalidReason != nil {
		t.Errorf("under a 30-day default Lifetime, the binding = %+v, invalid %v", got.Schedule, got.InvalidReason)
	}
	// A binding's values must fit each other, whatever the defaults.
	res = o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{VaultUri: &hr.VaultUri, Schedule: days{HeadsUp: new(180)}.in(hr.Schedule)})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if e := decode[api.ValidationError](t, res); len(e.Violations) != 1 || e.Violations[0].Field != "headsUpOffsetDays" || e.Violations[0].Rule != api.HeadsUpBelowLifetime {
		t.Errorf("422 = %+v", e)
	}

	if n := h.count(`SELECT count(*) FROM team_rotation_defaults WHERE team_id = $1`, o.ops.Id); n != 0 {
		t.Errorf("Operations has %d rows of defaults", n)
	}
}

// TestOrganizationLockClearsTeamDefaults covers an Organization admin
// locking a default that Teams set their own values of: nothing below a
// Locked Organization default keeps a default of it, so each Team's goes,
// its other values stay, and each Team gets an audit entry in its
// Activity. A Rotation binding keeps its values. Afterwards a Team can't set
// its own, though a value equal to the Organization's is accepted and not
// kept.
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
	if b := decode[api.RotationBinding](t, res); b.Schedule != hr.Schedule || b.Schedule.RotationThresholdDays != 21 || b.Schedule.HeadsUpOffsetDays != 35 {
		t.Errorf("HR Portal's binding = %+v, want the Team's defaults it was created with", b.Schedule)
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

// editSchedule changes hr-portal's binding's schedule, and nothing else.
func (o *bindingsOrg) editSchedule(b api.RotationBinding, d days) api.RotationBinding {
	o.h.t.Helper()
	res := o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: &b.VaultUri, Schedule: d.in(b.Schedule)})
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.RotationBinding](o.h.t, res)
}

// TestRotatorFollowsTheBindingsThreshold covers the rotation itself, not
// only the scheduler's query, deciding a binding is due by its own rotation
// threshold: a client secret 40 days from expiry isn't due with its 30 days,
// whatever its Team's default becomes; with 45 of its own, it is, and Rotate
// rotates it.
func TestRotatorFollowsTheBindingsThreshold(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.adoptHRPortal()
	o.expiresIn(b.Id, 40)
	notDue := func(when string) {
		t.Helper()
		if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeSkipped || err != nil {
			t.Fatalf("%s: %s, %v", when, out, err)
		}
		if due, err := bindings.DueBindings(t.Context(), dbqOf(h)); err != nil || slices.Contains(due, b.Id) {
			t.Fatalf("due %s: %v, %v", when, due, err)
		}
	}
	notDue("with its threshold of 30 days")
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{
		RotationThresholdDays: new(45), HeadsUpOffsetDays: new(50),
	}), http.StatusOK)
	notDue("once the Team's default is 45 days")

	o.editSchedule(b, days{Rotation: new(45), HeadsUp: new(50)})
	if due, err := bindings.DueBindings(t.Context(), dbqOf(h)); err != nil || !slices.Contains(due, b.Id) {
		t.Fatalf("not due with its threshold of 45 days: %v, %v", due, err)
	}
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("with its threshold of 45 days: %s, %v", out, err)
	}
	if got := o.binding(o.hr.Id, b.Id).CurrentClientSecret; got == nil || got.KeyId == b.CurrentClientSecret.KeyId {
		t.Errorf("the current client secret is still %v", got)
	}
}

// TestLifecycleFollowsTheBinding covers the Heads-up and the Deletion
// warning going out at the offsets a binding was created with, its Team's
// 50 and 10 days then, not the Organization's 40 and 15, nor its Team's
// since.
func TestLifecycleFollowsTheBinding(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{
		HeadsUpOffsetDays: new(50), DeletionWarningOffsetDays: new(10),
	}), http.StatusOK)
	b := o.adoptHRPortal()
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{
		HeadsUpOffsetDays: new(60), DeletionWarningOffsetDays: new(20),
	}), http.StatusOK)
	key, end := b.CurrentClientSecret.KeyId, *b.CurrentClientSecret.EndAt
	clock := h.useClock()

	// A day before its heads-up offset: nothing.
	clock.Set(end.Add(-51 * day))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); len(got) != 0 {
		t.Fatalf("51 days before expiry: %v", got)
	}
	// At its heads-up offset, 10 days before the Organization's.
	clock.Set(end.Add(-50*day + time.Hour))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); !slices.Equal(got, []string{"heads_up:50"}) {
		t.Fatalf("at its heads-up offset: %v", got)
	}

	// Its rotation threshold, the Organization's, trips.
	clock.Set(end.Add(-30*day + time.Hour))
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("rotate: %s, %v", out, err)
	}
	// The Team's deletion-warning offset now and the Organization's pass, and
	// nothing goes out; its own comes, and the Deletion warning does.
	clock.Set(end.Add(-11 * day))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); !slices.Equal(got, []string{"heads_up:50"}) {
		t.Fatalf("11 days before expiry: %v", got)
	}
	clock.Set(end.Add(-10*day + time.Hour))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); !slices.Equal(got, []string{"deletion_warning:10", "heads_up:50"}) {
		t.Fatalf("at its deletion-warning offset: %v", got)
	}
}

// TestRotatingFilterFollowsTheBinding covers the master list's "rotating
// within" filter by each binding's own rotation threshold: a client secret 40
// days from expiry rotates in 10 days with its 30, whatever its Team's
// default becomes, and is due already with 45 of its own.
func TestRotatingFilterFollowsTheBinding(t *testing.T) {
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
		t.Fatalf("rotating within 5 days with a threshold of 30: %v", got)
	}
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{
		RotationThresholdDays: new(45), HeadsUpOffsetDays: new(50),
	}), http.StatusOK)
	if got := rotating(); len(got) != 0 {
		t.Errorf("rotating within 5 days once the Team's default is 45: %v", got)
	}
	o.editSchedule(b, days{Rotation: new(45), HeadsUp: new(50)})
	if got := rotating(); !slices.Equal(got, []string{"Contoso HR Portal"}) {
		t.Errorf("rotating within 5 days with a threshold of 45: %v", got)
	}
}
