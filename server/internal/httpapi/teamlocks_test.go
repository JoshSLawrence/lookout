package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// Team Locks (#336, slice 3): a Team owner Locks a Team default, and every
// new Rotation binding of the Team uses it, as does an edit of that value.
// A binding that exists keeps its own, and an Organization Lock still wins.

// lockTeamDefaults saves a Team's own values and Locks over the version
// there is.
func (o *bindingsOrg) lockTeamDefaults(b *browser, teamID uuid.UUID, own api.TeamDefaultValues, locked api.TeamDefaultLocks) *response {
	o.h.t.Helper()
	return o.h.call(b, http.MethodPut, teamDefaultsPath(teamID),
		api.SetTeamRotationDefaultsRequest{Own: own, Locked: &locked, Version: o.h.teamDefaultsVersion(teamID)})
}

// TestTeamLocks covers a Team owner Locking a Team default: a Lock needs a
// value; saving one changes no Rotation binding, and clears and records
// nothing; a new binding of the Team, or one whose value is edited, must use
// it; the Team's other bindings still save; and unlocking changes nothing.
func TestTeamLocks(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	own := days{Rotation: new(20), HeadsUp: new(45)}.in(builtinSchedule())
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{Schedule: own})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res)

	// A Lock needs a value to hold.
	res = o.lockTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{}, api.TeamDefaultLocks{RotationThresholdDays: true})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if e := decode[api.ValidationError](t, res); len(e.Violations) != 1 || e.Violations[0].Field != "rotationThresholdDays" ||
		e.Violations[0].Rule != api.LockNeedsValue {
		t.Errorf("a Lock of nothing = %+v", e)
	}

	lock := func() *response {
		return o.lockTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21), HeadsUpOffsetDays: new(35)},
			api.TeamDefaultLocks{RotationThresholdDays: true})
	}
	res = lock()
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

	// The binding keeps its values, and says what a new one must use.
	b := o.binding(o.hr.Id, hr.Id)
	if x := b.Defaults.RotationThresholdDays; b.Schedule != own || x.Days != 21 || x.LockedBy == nil || *x.LockedBy != api.BindingDefaultLockedByTeam {
		t.Errorf("under the Lock, the binding = %+v, and a new one's rotation %+v", b.Schedule, x)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_changed' AND team_id = $1
		AND acting_role = 'team_owner' AND details->'to'->'locked' = '{"rotationThresholdDays": true}'`, o.payments.Id); n != 1 {
		t.Errorf("%d entries for the Lock", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.overrides_cleared' OR details ? 'clearedOverrides'`); n != 0 {
		t.Errorf("%d entries say the Lock cleared something", n)
	}

	refused := func(what string, res *response, message string) {
		t.Helper()
		wantStatus(t, res, http.StatusUnprocessableEntity)
		if e := decode[api.ValidationError](t, res); len(e.Violations) != 1 || e.Violations[0].Rule != api.Locked || e.Violations[0].Message != message {
			t.Errorf("%s = %+v, want %q", what, e, message)
		}
	}
	edit := func(d days) *response {
		return o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{VaultUri: new(testVault), Schedule: d.in(own)})
	}
	refused("a new binding with another value",
		o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true), Schedule: own}),
		"The Payments Team's defaults lock the rotation to 21 days before expiry. Leave it at 21 days, or ask a Team owner to unlock it.")
	refused("another value on an edit", edit(days{Rotation: new(25)}),
		"The Payments Team's defaults lock the rotation to 21 days before expiry. Choose 21 days, leave it at 20 days, or ask a Team owner to unlock it.")
	// Its other values save, and the Locked one does.
	wantStatus(t, edit(days{HeadsUp: new(50)}), http.StatusOK)
	res = edit(days{Rotation: new(21)})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.RotationBinding](t, res); got.Schedule.RotationThresholdDays != 21 {
		t.Errorf("edited to the Locked value = %+v", got.Schedule)
	}

	// Saving the Lock again changes and records nothing more.
	wantStatus(t, lock(), http.StatusOK)
	if v := h.teamDefaultsVersion(o.payments.Id); v != 1 {
		t.Errorf("saving the same Lock made version %d", v)
	}
	// Nor does unlocking change a binding.
	before := o.binding(o.hr.Id, hr.Id).Schedule
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(22)}), http.StatusOK)
	if got := o.binding(o.hr.Id, hr.Id).Schedule; got != before {
		t.Errorf("after unlocking, the binding = %+v, was %+v", got, before)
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
// another edits a binding's value of it, each waiting for the other's lock.
// A Lock first refuses the edit, which doesn't slip past it; an edit first
// is saved, and the Lock leaves it.
func TestTeamLockRacesBindingEdit(t *testing.T) {
	t.Parallel()
	for _, lockFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "the Lock first", false: "the edit first"}[lockFirst], func(t *testing.T) {
			parallel(t)
			o := newRacingBindingsOrg(t)
			res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
			wantStatus(t, res, http.StatusCreated)
			hr := decode[api.RotationBinding](t, res)
			lock := func() *response {
				return o.lockTeamDefaults(o.avery, o.payments.Id, api.TeamDefaultValues{RotationThresholdDays: new(21)},
					api.TeamDefaultLocks{RotationThresholdDays: true})
			}
			edit := func() *response {
				return o.putHR(o.blake, hr, api.UpdateRotationBindingRequest{VaultUri: new(testVault), Schedule: days{Rotation: new(25)}.in(hr.Schedule)})
			}
			if lockFirst {
				locked, edited := o.race(lock, edit)
				wantStatus(t, locked, http.StatusOK)
				wantStatus(t, edited, http.StatusUnprocessableEntity)
			} else {
				edited, locked := o.race(edit, lock)
				wantStatus(t, edited, http.StatusOK)
				wantStatus(t, locked, http.StatusOK)
			}
			want := map[bool]int{true: 30, false: 25}[lockFirst]
			if got := o.binding(o.hr.Id, hr.Id); got.Schedule.RotationThresholdDays != want || got.Defaults.RotationThresholdDays.Days != 21 {
				t.Errorf("the binding rotates %d days before expiry, want %d", got.Schedule.RotationThresholdDays, want)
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
