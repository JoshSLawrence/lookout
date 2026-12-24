package httpapi_test

import (
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// A Rotation binding keeps its own five numbers (ADR-0016): no change to a
// default, a Lock or the longest Lifetime, and no transfer, moves them or
// anything due by them.

// dueDates are when everything Lookout does for a binding by its schedule is
// due, as the queries that do it say.
type dueDates struct {
	schedule                                        api.RotationSchedule
	rotation, headsUp, deletionWarning, cleanup, at time.Time
}

// dueDatesOf reads them for a binding with one current client secret and one
// superseded one, the only ones there are.
func (o *bindingsOrg) dueDatesOf(b api.RotationBinding) dueDates {
	o.h.t.Helper()
	t, q := o.h.t, dbqOf(o.h)
	got := o.binding(b.AppRegistrationId, b.Id)
	out := dueDates{schedule: got.Schedule, at: *got.SupersededClientSecrets[0].CleanupAt}
	rotations, err := q.ListUpcomingRotations(t.Context(), dbq.ListUpcomingRotationsParams{OrganizationID: o.orgID, Until: time.Now().AddDate(10, 0, 0), MaxRows: 10})
	if err != nil || len(rotations) != 1 {
		t.Fatalf("%d upcoming rotations, %v", len(rotations), err)
	}
	cleanups, err := q.ListUpcomingCleanups(t.Context(), dbq.ListUpcomingCleanupsParams{OrganizationID: o.orgID, Until: time.Now().AddDate(10, 0, 0), MaxRows: 10})
	if err != nil || len(cleanups) != 1 {
		t.Fatalf("%d upcoming cleanups, %v", len(cleanups), err)
	}
	out.rotation, out.cleanup = rotations[0].DueAt, cleanups[0].CleanupAt
	// The last moment each email can go out.
	headsUps, err := q.ListDueHeadsUps(t.Context(), dbq.ListDueHeadsUpsParams{Now: out.rotation.Add(-time.Second), CatchUpSecs: math.MaxInt32, MaxRows: 10})
	if err != nil || len(headsUps) != 1 || !headsUps[0].RotatesAt.Equal(out.rotation) {
		t.Fatalf("due Heads-up emails: %+v, %v", headsUps, err)
	}
	warnings, err := q.ListDueDeletionWarnings(t.Context(), dbq.ListDueDeletionWarningsParams{
		Now: b.SupersededClientSecrets[0].EndAt.Add(-time.Second), CatchUpSecs: math.MaxInt32, MaxRows: 10,
	})
	if err != nil || len(warnings) != 1 || !warnings[0].DeletesAt.Equal(out.cleanup) {
		t.Fatalf("due Deletion warnings: %+v, %v", warnings, err)
	}
	out.headsUp, out.deletionWarning = headsUps[0].DueAt, warnings[0].DueAt
	return out
}

// TestDefaultsNeverChangeABinding covers every way a default can change once
// a binding exists: its Team's and the Organization's change and are Locked,
// the longest Lifetime goes under its own, and it's transferred to a Team
// with Locks of its own. Its five numbers and every due date stay.
func TestDefaultsNeverChangeABinding(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	own := api.RotationSchedule{LifetimeDays: 365, HeadsUpOffsetDays: 45, RotationThresholdDays: 25, DeletionWarningOffsetDays: 12, GracePeriodDays: 4}
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{Schedule: own})
	want := o.dueDatesOf(b)
	old := b.SupersededClientSecrets[0].EndAt
	if end := *b.CurrentClientSecret.EndAt; want.schedule != own || !want.rotation.Equal(end.Add(-25*day)) || !want.headsUp.Equal(end.Add(-45*day)) ||
		!want.deletionWarning.Equal(old.Add(-12*day)) || !want.cleanup.Equal(old.Add(4*day)) {
		t.Fatalf("a new binding: %+v", want)
	}
	stays := func(when string) {
		t.Helper()
		if got := o.dueDatesOf(b); got != want {
			t.Errorf("%s: %+v, was %+v", when, got, want)
		}
		if got := o.binding(o.hr.Id, b.Id); got.InvalidReason != nil || got.State != api.Active || got.RotationQueued || !got.UpdatedAt.Equal(b.UpdatedAt) {
			t.Errorf("%s: %s, queued %v, invalid %v", when, got.State, got.RotationQueued, got.InvalidReason)
		}
		if due, err := bindings.DueBindings(t.Context(), dbqOf(h)); err != nil || len(due) != 0 {
			t.Errorf("%s: due %v, %v", when, due, err)
		}
	}

	team := api.TeamDefaultValues{LifetimeDays: new(150), HeadsUpOffsetDays: new(60), RotationThresholdDays: new(50), DeletionWarningOffsetDays: new(20), GracePeriodDays: new(6)}
	all := api.TeamDefaultLocks{LifetimeDays: true, HeadsUpOffsetDays: true, RotationThresholdDays: true, DeletionWarningOffsetDays: true, GracePeriodDays: true}
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, team), http.StatusOK)
	stays("the Team's defaults changed")
	wantStatus(t, o.lockTeamDefaults(o.blake, o.payments.Id, team, all), http.StatusOK)
	stays("the Team Locked them")

	d := builtinDefaults()
	d.Lifetime = api.LifetimeDefault{Days: 90, MaxDays: 100}
	d.HeadsUpOffset.Days, d.RotationThreshold.Days, d.DeletionWarningOffset.Days, d.GracePeriod.Days = 70, 65, 30, 1
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	stays("the Organization's defaults changed, with a longest Lifetime of 100 days")
	d.Lifetime.Locked, d.HeadsUpOffset.Locked, d.RotationThreshold.Locked, d.DeletionWarningOffset.Locked, d.GracePeriod.Locked = true, true, true, true, true
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	stays("the Organization Locked them")
	unlocked := builtinDefaults()
	unlocked.Lifetime = api.LifetimeDefault{Days: 90, MaxDays: 100}
	wantStatus(t, h.setDefaults(o.avery, "contoso", unlocked), http.StatusOK)
	stays("the Organization unlocked them")

	team.LifetimeDays = new(90)
	wantStatus(t, o.lockTeamDefaults(o.dana, o.ops.Id, team, all), http.StatusOK)
	p := o.transferPreview(o.avery, o.hr.Id, o.ops.Id)
	wantStatus(t, o.transfer(o.avery, o.hr.Id, o.ops.Id, p.Fingerprint), http.StatusOK)
	stays("transferred to a Team that Locks its defaults")
	if got := o.binding(o.hr.Id, b.Id).Defaults; got.LifetimeDays.Days != 90 || got.LifetimeDays.LockedBy == nil || got.MaxLifetimeDays != 100 {
		t.Errorf("it says a new one uses %+v", got)
	}
}

// TestRotatesAboveTheLongestLifetime covers a binding whose Lifetime is over
// a longest Lifetime lowered since: it keeps rotating with its own, its
// other values save, and only changing its Lifetime must obey the limit.
func TestRotatesAboveTheLongestLifetime(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	own := days{Lifetime: new(365)}.in(builtinSchedule())
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{Schedule: own})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	d := builtinDefaults()
	d.Lifetime.MaxDays = 200
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)

	// Due by its own threshold, not asked for.
	o.expiresIn(b.Id, 20)
	if due, err := bindings.DueBindings(t.Context(), dbqOf(h)); err != nil || !slices.Contains(due, b.Id) {
		t.Fatalf("due: %v, %v", due, err)
	}
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("rotate: %s, %v", out, err)
	}
	got := o.binding(o.hr.Id, b.Id)
	if got.InvalidReason != nil || got.State != api.Active || got.CurrentClientSecret == nil || got.CurrentClientSecret.EndAt == nil ||
		got.CurrentClientSecret.EndAt.Sub(time.Now().UTC().AddDate(0, 0, 365)).Abs() > time.Minute {
		t.Errorf("after rotating: %s, invalid %v, current %+v, want one that expires in 365 days", got.State, got.InvalidReason, got.CurrentClientSecret)
	}

	edit := func(d days) *response {
		return o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: &b.VaultUri, Schedule: d.in(own)})
	}
	refused := func(lifetime int) {
		t.Helper()
		res := edit(days{Lifetime: &lifetime})
		wantStatus(t, res, http.StatusUnprocessableEntity)
		want := fmt.Sprintf("The Organization defaults don't allow a Lifetime of %d days. Choose 200 days or less.", lifetime)
		if e := decode[api.ValidationError](t, res); len(e.Violations) != 1 || e.Violations[0].Rule != api.LifetimeNotAllowed || e.Violations[0].Message != want {
			t.Errorf("a Lifetime of %d days: %+v", lifetime, e.Violations)
		}
	}
	wantStatus(t, edit(days{HeadsUp: new(50)}), http.StatusOK)
	refused(300)
	wantStatus(t, edit(days{Lifetime: new(200)}), http.StatusOK)
	refused(365)
	wantStatus(t, edit(days{Lifetime: new(150)}), http.StatusOK)
	// A new one can't have it either.
	res = o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{Schedule: own})
	wantStatus(t, res, http.StatusUnprocessableEntity)
}

// TestRotatesWithItsOwnLifetimeUnderALock covers a binding that comes due while
// a Lifetime that isn't its own is Locked, by the Organization or by its
// Team: the new client secret lasts the binding's own Lifetime.
func TestRotatesWithItsOwnLifetimeUnderALock(t *testing.T) {
	t.Parallel()
	for name, lock := range map[string]func(*bindingsOrg) *response{
		"the Organization's": func(o *bindingsOrg) *response {
			d := builtinDefaults()
			d.Lifetime.Days, d.Lifetime.Locked = 90, true
			return o.h.setDefaults(o.avery, "contoso", d)
		},
		"its Team's": func(o *bindingsOrg) *response {
			return o.lockTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(90)}, api.TeamDefaultLocks{LifetimeDays: true})
		},
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			own := days{Lifetime: new(365)}.in(builtinSchedule())
			res := o.onHR(o.blake, api.CreateRotationBindingRequest{Schedule: own})
			wantStatus(t, res, http.StatusCreated)
			b := decode[api.RotationBinding](t, res)
			wantStatus(t, lock(o), http.StatusOK)
			if now := o.binding(o.hr.Id, b.Id).Defaults.LifetimeDays; now.Days != 90 || now.LockedBy == nil {
				t.Fatalf("a new binding's Lifetime: %+v, want 90 days, Locked", now)
			}

			// Due by its own threshold, not asked for.
			o.expiresIn(b.Id, 20)
			if due, err := bindings.DueBindings(t.Context(), dbqOf(o.h)); err != nil || !slices.Contains(due, b.Id) {
				t.Fatalf("due: %v, %v", due, err)
			}
			if out, err := o.h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
				t.Fatalf("rotate: %s, %v", out, err)
			}
			got := o.binding(o.hr.Id, b.Id)
			if got.Schedule != own || got.InvalidReason != nil || got.CurrentClientSecret == nil || got.CurrentClientSecret.EndAt == nil ||
				got.CurrentClientSecret.EndAt.Sub(time.Now().UTC().AddDate(0, 0, 365)).Abs() > time.Minute {
				t.Errorf("after rotating: %+v, invalid %v, current %+v, want one that expires in 365 days", got.Schedule, got.InvalidReason, got.CurrentClientSecret)
			}
		})
	}
}

// TestLoweringTheLongestLifetimeLowersTeams covers an Organization admin
// lowering the longest Lifetime under a Team's default: that Team's becomes
// the limit, keeping its Lock and its other values, and no other Team
// changes. The Organization's entry lists it with what it was, and the Team
// gets one of its own.
func TestLoweringTheLongestLifetimeLowersTeams(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, o.lockTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(365), HeadsUpOffsetDays: new(250)},
		api.TeamDefaultLocks{LifetimeDays: true}), http.StatusOK)
	wantStatus(t, o.setTeamDefaults(o.dana, o.ops.Id, api.TeamDefaultValues{LifetimeDays: new(200)}), http.StatusOK)

	d := builtinDefaults()
	d.Lifetime.MaxDays = 365
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	if v := h.teamDefaultsVersion(o.payments.Id); v != 1 {
		t.Errorf("a longest Lifetime no Team is over made version %d", v)
	}
	d.Lifetime.MaxDays = 200
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	got := o.teamDefaults(o.blake, o.payments.Id)
	if got.Own.LifetimeDays == nil || *got.Own.LifetimeDays != 200 || !got.Locked.LifetimeDays || *got.Own.HeadsUpOffsetDays != 250 ||
		got.Version != 2 || got.UpdatedBy == nil || got.UpdatedBy.Id != o.avery.accountID {
		t.Errorf("Payments' defaults: %+v", got)
	}
	if got := o.teamDefaults(o.dana, o.ops.Id); *got.Own.LifetimeDays != 200 || got.Version != 1 {
		t.Errorf("Operations' defaults, at the limit already: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization_defaults.changed' AND NOT details ? 'clearedTeamDefaults'
		AND details->'loweredTeamDefaults' = jsonb_build_array(jsonb_build_object(
			'teamId', $1::text, 'team', 'Payments', 'field', 'lifetimeDays', 'old', 365, 'locked', true))`, o.payments.Id.String()); n != 1 {
		t.Errorf("%d Organization entries list the lowered Team default, want 1", n)
	}
	lowered := `SELECT count(*) FROM audit_entries WHERE action = 'team.rotation_defaults_changed' AND details->>'reason' = 'longest_lifetime_lowered'`
	if n := h.count(lowered+` AND team_id = $1 AND target_id = $1::text AND acting_role = 'organization_admin' AND details->>'team' = 'Payments'
		AND details->'from' = '{"lifetimeDays": 365}' AND details->'to' = '{"lifetimeDays": 200}'`, o.payments.Id); n != 1 {
		t.Errorf("%d entries of Payments' own, want 1", n)
	}
	if n := h.count(lowered); n != 1 {
		t.Errorf("%d Teams have an entry, want only Payments", n)
	}
	// Its Heads-up email, 250 days before, no longer fits, so a new binding
	// needs a number changed.
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if e := decode[api.ValidationError](t, res); len(e.Violations) != 1 || e.Violations[0].Rule != api.HeadsUpBelowLifetime {
		t.Errorf("a new binding with the Team's defaults: %+v", e.Violations)
	}

	// Locking the Lifetime while lowering it clears them instead.
	d.Lifetime = api.LifetimeDefault{Days: 100, MaxDays: 100, Locked: true}
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	if got := o.teamDefaults(o.blake, o.payments.Id); got.Own.LifetimeDays != nil {
		t.Errorf("under a Lock, Payments keeps a Lifetime of %d days", *got.Own.LifetimeDays)
	}
	if n := h.count(lowered); n != 1 {
		t.Errorf("%d entries say a Team's was lowered, want still 1", n)
	}
}

// bindingSchedulesMigration gives each Rotation binding its own numbers.
const bindingSchedulesMigration = 89

// layered is one Rotation binding before the migration: what its
// Organization's defaults, its Team's and itself set, in the order Lifetime,
// Heads-up email, rotation, Deletion warning and Grace period. A nil layer is
// one never saved, and a 0 one value it doesn't set.
type layered struct {
	name              string
	org, team, own    []int
	orgLock, teamLock int // The place of the value it Locks, from 1; 0 for none.
	maxLifetime       int // 0 for 730.
	want              api.RotationSchedule
}

// TestBindingSchedulesMigration covers migration 00089: a binding of each
// old precedence, going up, has the numbers it used before, and what's due
// is what was due, and again after going down and up. Two were stopped: one
// over the longest Lifetime, which can rotate now, and one whose values are
// out of order, which still can't.
func TestBindingSchedulesMigration(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	latest := schemaOf(t, h.db.Owner)
	h.migrateTo(bindingSchedulesMigration - 1)

	org, team, own := []int{200, 50, 35, 20, 3}, []int{150, 60, 28, 10, 5}, []int{120, 45, 22, 12, 7}
	schedule := func(v []int) api.RotationSchedule {
		return api.RotationSchedule{LifetimeDays: v[0], HeadsUpOffsetDays: v[1], RotationThresholdDays: v[2], DeletionWarningOffsetDays: v[3], GracePeriodDays: v[4]}
	}
	with := func(v []int, at, days int) []int {
		v = slices.Clone(v)
		v[at-1] = days
		return v
	}
	cases := []layered{
		{name: "nothing saved", want: builtinSchedule()},
		{name: "own-only", own: own, want: schedule(own)},
		{name: "team-only", team: team, want: schedule(team)},
		{name: "team-lock-only", team: team, teamLock: 3, own: own, want: schedule(with(own, 3, 28))},
		{name: "org", org: org, want: schedule(org)},
		{name: "org-team", org: org, team: team, want: schedule(team)},
		{name: "org-own", org: org, own: own, want: schedule(own)},
		{name: "org-team-own", org: org, team: team, own: own, want: schedule(own)},
		{name: "a-value-from-each", org: org, team: []int{0, 60, 28, 0, 0}, own: []int{120, 0, 22, 0, 0}, want: schedule([]int{120, 60, 22, 20, 3})},
		{name: "both-locks", org: org, orgLock: 3, team: team, teamLock: 3, own: own, want: schedule(with(own, 3, 35))},
		{name: "over-the-limit", org: org, maxLifetime: 200, own: []int{365, 0, 0, 0, 0}, want: schedule(with(org, 1, 365))},
		{name: "out-of-order", org: org, own: []int{0, 0, 55, 0, 0}, want: schedule(with(org, 3, 55))},
	}
	for i := 1; i <= 5; i++ {
		cases = append(cases,
			layered{name: fmt.Sprintf("org-lock-%d", i), org: org, orgLock: i, team: team, own: own, want: schedule(with(own, i, org[i-1]))},
			layered{name: fmt.Sprintf("org-lock-%d-alone", i), org: org, orgLock: i, want: schedule(org)},
			layered{name: fmt.Sprintf("team-lock-%d", i), org: org, team: team, teamLock: i, own: own, want: schedule(with(own, i, team[i-1]))})
	}
	ids := map[uuid.UUID]layered{}
	for i, c := range cases {
		ids[h.seedLayered(o.avery.accountID, i, c)] = c
	}
	before := h.dueBeforeSchedules()
	wantDue := func(when string, got map[int]string) {
		t.Helper()
		for day, want := range before {
			if got[day] != want {
				t.Errorf("%s, with client secrets that expire in %d days, due:\n%s\nwas:\n%s", when, day, got[day], want)
			}
		}
	}
	numbers := func(when, from string) {
		t.Helper()
		rows, err := h.db.Owner.Query(t.Context(), `SELECT * FROM (`+from+`) AS b (id, l, h, r, w, g)`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		n := 0
		for rows.Next() {
			var id uuid.UUID
			v := make([]int, 5)
			if err := rows.Scan(&id, &v[0], &v[1], &v[2], &v[3], &v[4]); err != nil {
				t.Fatal(err)
			}
			n++
			if got := schedule(v); got != ids[id].want {
				t.Errorf("%s, %s uses %+v, want %+v", when, ids[id].name, got, ids[id].want)
			}
		}
		if err := rows.Err(); err != nil || n != len(cases) {
			t.Fatalf("%d bindings, %v; want %d", n, err, len(cases))
		}
	}
	const layeredNumbers = `SELECT binding_id, coalesce(lifetime_days, 180), coalesce(heads_up_offset_days, 40), coalesce(rotation_threshold_days, 30),
		coalesce(deletion_warning_offset_days, 15), coalesce(grace_period_days, 0) FROM binding_policy_view`
	const ownNumbers = `SELECT id, lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days
		FROM rotation_bindings`

	numbers("before", layeredNumbers)
	h.migrateToLatest()
	numbers("up", ownNumbers)
	wantDue("up", h.dueBySchedules())
	for _, c := range cases {
		s := rotationpolicy.Schedule{
			LifetimeDays: c.want.LifetimeDays, HeadsUpOffsetDays: c.want.HeadsUpOffsetDays, RotationThresholdDays: c.want.RotationThresholdDays,
			DeletionWarningOffsetDays: c.want.DeletionWarningOffsetDays, GracePeriodDays: c.want.GracePeriodDays,
		}
		if err := s.Check(rotationpolicy.TenantPolicy{}); (err != nil) != (c.name == "out-of-order") {
			t.Errorf("up, whether %s can rotate: %v", c.name, err)
		}
	}
	h.migrateTo(bindingSchedulesMigration - 1)
	numbers("down", layeredNumbers)
	wantDue("down", h.dueBeforeSchedules())
	h.migrateToLatest()
	numbers("up again", ownNumbers)
	wantDue("up again", h.dueBySchedules())
	wantSameSchema(t, "up again", schemaOf(t, h.db.Owner), latest)
}

// seedLayered writes c's Rotation binding, in an Organization of its own,
// with a current and a superseded client secret.
func (h *harness) seedLayered(account uuid.UUID, i int, c layered) uuid.UUID {
	h.t.Helper()
	at := func(v []int, i int) *int {
		if v == nil || v[i] == 0 {
			return nil
		}
		return &v[i]
	}
	org, tenant, app, team, binding := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	slug := fmt.Sprintf("layered-%02d", i)
	h.exec(`INSERT INTO organizations (id, slug, name, created_by) VALUES ($1, $2, $2, $3)`, org, slug, account)
	h.exec(`INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, org, account)
	h.exec(`INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
		VALUES ($1, $2, $3, gen_random_uuid(), 1, '\x00')`, tenant, org, slug)
	h.exec(`INSERT INTO app_registrations (id, organization_id, entra_tenant_id, object_id, app_id, display_name)
		VALUES ($1, $2, $3, gen_random_uuid(), gen_random_uuid(), $4)`, app, org, tenant, c.name)
	h.exec(`WITH t AS (INSERT INTO teams (id, organization_id, name, created_by) VALUES ($1, $2, 'Team', $3))
		INSERT INTO team_members (team_id, organization_id, account_id, role) VALUES ($1, $2, $3, 'owner')`, team, org, account)
	h.exec(`INSERT INTO claims (app_registration_id, organization_id, team_id, method) VALUES ($1, $2, $3, 'organization_admin')`, app, org, team)
	if v := c.org; v != nil {
		longest := c.maxLifetime
		if longest == 0 {
			longest = 730
		}
		h.exec(`INSERT INTO organization_defaults (organization_id, lifetime_days, heads_up_offset_days, rotation_threshold_days,
				deletion_warning_offset_days, grace_period_days, max_lifetime_days, unmanaged_expiry_warning_offset_days, lifetime_locked,
				heads_up_offset_locked, rotation_threshold_locked, deletion_warning_offset_locked, grace_period_locked)
			VALUES ($1, $2, $3, $4, $5, $6, $7, '{30}', $8 = 1, $8 = 2, $8 = 3, $8 = 4, $8 = 5)`,
			org, v[0], v[1], v[2], v[3], v[4], longest, c.orgLock)
	}
	if v := c.team; v != nil {
		h.exec(`INSERT INTO team_rotation_defaults (team_id, organization_id, lifetime_days, heads_up_offset_days, rotation_threshold_days,
				deletion_warning_offset_days, grace_period_days, lifetime_locked, heads_up_offset_locked, rotation_threshold_locked,
				deletion_warning_offset_locked, grace_period_locked)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8 = 1, $8 = 2, $8 = 3, $8 = 4, $8 = 5)`,
			team, org, at(v, 0), at(v, 1), at(v, 2), at(v, 3), at(v, 4), c.teamLock)
	}
	h.exec(`INSERT INTO rotation_bindings (id, organization_id, app_registration_id, vault_uri, key_vault_secret_name,
			lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		VALUES ($1, $2, $3, 'https://example.vault.azure.net/', $4, $5, $6, $7, $8, $9)`,
		binding, org, app, slug, at(c.own, 0), at(c.own, 1), at(c.own, 2), at(c.own, 3), at(c.own, 4))
	h.exec(`INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, added_at, superseded_at)
		VALUES ($1, $2, gen_random_uuid(), 'current', now() - interval '2 years', NULL),
			($1, $2, gen_random_uuid(), 'superseded', now() - interval '2 years', now() - interval '1 year')`, binding, app)
	return binding
}

// everyExpiry sets every tracked client secret to expire in each of a range
// of days in turn, in the past for a cleanup, and returns what due says is
// due at each, by those days.
func (h *harness) everyExpiry(due func(now time.Time) string) map[int]string {
	h.t.Helper()
	out := map[int]string{}
	for day := -8; day <= 62; day++ {
		now := time.Now()
		h.exec(`UPDATE binding_client_secrets SET end_at = $1`, now.Add(time.Duration(day)*24*time.Hour-time.Hour))
		out[day] = due(now)
	}
	return out
}

// dueBeforeSchedules is what was due under the version before migration
// 00089, as its queries read binding_policy_view.
func (h *harness) dueBeforeSchedules() map[int]string {
	h.t.Helper()
	return h.everyExpiry(func(now time.Time) string {
		var out string
		if err := h.db.Owner.QueryRow(h.t.Context(), `
			WITH p AS (
				SELECT b.key_vault_secret_name AS name, c.role, c.end_at,
					24 * coalesce(v.rotation_threshold_days, 30) AS threshold, 24 * coalesce(v.heads_up_offset_days, 40) AS heads_up,
					24 * coalesce(v.deletion_warning_offset_days, 15) AS warning, 24 * coalesce(v.grace_period_days, 0) AS grace
				FROM rotation_bindings b JOIN binding_policy_view v ON v.binding_id = b.id JOIN binding_client_secrets c ON c.binding_id = b.id
			), due AS (
				SELECT 'rotation ' || name AS what FROM p WHERE role = 'current' AND end_at <= $1::timestamptz + make_interval(hours => threshold)
				UNION ALL SELECT 'heads-up ' || name FROM p WHERE role = 'current' AND end_at <= $1::timestamptz + make_interval(hours => heads_up)
					AND end_at > $1::timestamptz + make_interval(hours => threshold)
				UNION ALL SELECT 'deletion warning ' || name FROM p WHERE role = 'superseded' AND end_at <= $1::timestamptz + make_interval(hours => warning)
					AND end_at > $1::timestamptz
				UNION ALL SELECT 'cleanup ' || name FROM p WHERE role = 'superseded' AND end_at <= $1::timestamptz - make_interval(hours => grace)
			)
			SELECT coalesce(string_agg(what, E'\n' ORDER BY what COLLATE "C"), '') FROM due`, now).Scan(&out); err != nil {
			h.t.Fatal(err)
		}
		return out
	})
}

// dueBySchedules is what's due now, as the queries that rotate, email and clean up say.
func (h *harness) dueBySchedules() map[int]string {
	h.t.Helper()
	t, q := h.t, dbq.New(h.db.Owner)
	names := map[uuid.UUID]string{}
	rows, err := h.db.Owner.Query(t.Context(), `SELECT id, key_vault_secret_name FROM rotation_bindings`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		names[id] = name
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return h.everyExpiry(func(now time.Time) string {
		var out []string
		rotations, err := bindings.DueBindings(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range rotations {
			out = append(out, "rotation "+names[id])
		}
		headsUps, err := q.ListDueHeadsUps(t.Context(), dbq.ListDueHeadsUpsParams{Now: now, CatchUpSecs: 0, MaxRows: 1000})
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range headsUps {
			out = append(out, "heads-up "+names[x.BindingID])
		}
		warnings, err := q.ListDueDeletionWarnings(t.Context(), dbq.ListDueDeletionWarningsParams{Now: now, CatchUpSecs: 0, MaxRows: 1000})
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range warnings {
			out = append(out, "deletion warning "+names[x.BindingID])
		}
		cleanups, err := bindings.DueCleanups(t.Context(), q, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range cleanups {
			out = append(out, "cleanup "+names[id])
		}
		slices.Sort(out)
		return strings.Join(out, "\n")
	})
}
