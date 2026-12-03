package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/digest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// nowMicro is now, to the microsecond that Postgres keeps, so times the
// tests set compare equal with what the database gives back.
func nowMicro() time.Time { return time.Now().Truncate(time.Microsecond) }

// useDigestClock drives the digest scheduler and the digest settings from
// c, until the test ends.
func (h *harness) useDigestClock(c *testClock) {
	h.t.Helper()
	h.digests.Now, h.digestSettings.Now, h.extraAddressService.Now = c.Now, c.Now, c.Now
	h.t.Cleanup(func() { h.digests.Now, h.digestSettings.Now, h.extraAddressService.Now = time.Now, time.Now, time.Now })
}

// sendDigests runs the digest scheduler, as the worker's periodic job does,
// and returns how many digests it sent.
func (h *harness) sendDigests(s *digest.Scheduler) int {
	h.t.Helper()
	n, err := s.Run(h.t.Context())
	if err != nil {
		h.t.Fatalf("run the digest scheduler: %v", err)
	}
	return n
}

// restartedDigests is a fresh digest Scheduler on c, as a restarted or
// second worker builds it.
func (h *harness) restartedDigests(c *testClock) *digest.Scheduler {
	s := digest.NewScheduler(h.pool, h.recorder, h.base, nil)
	s.Now = c.Now
	return s
}

// recordEvent records a notification event in the Organization, as domain
// code does, and returns its ID.
func (h *harness) recordEvent(orgID uuid.UUID, e notify.Event) uuid.UUID {
	h.t.Helper()
	tx, err := h.pool.Begin(h.t.Context())
	if err != nil {
		h.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(h.t.Context()) }()
	id, err := h.recorder.Record(h.t.Context(), tx, orgID, e)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := tx.Commit(h.t.Context()); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// eventAt moves a notification event to when it was recorded.
func (h *harness) eventAt(id uuid.UUID, at time.Time) {
	h.t.Helper()
	h.exec(`UPDATE notification_events SET created_at = $2 WHERE id = $1`, id, at)
}

// digestData is what the digest events of kind say, oldest first.
func (h *harness) digestData(kind notify.Kind) []notify.DigestData {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT data FROM notification_events WHERE kind = $1 ORDER BY created_at, id`, string(kind))
	if err != nil {
		h.t.Fatal(err)
	}
	raws, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		h.t.Fatal(err)
	}
	out := make([]notify.DigestData, len(raws))
	for i, raw := range raws {
		if err := json.Unmarshal(raw, &out[i]); err != nil {
			h.t.Fatal(err)
		}
	}
	return out
}

// digestRuns are a Team's digest periods, as "start → end status", in UTC.
func (h *harness) digestRuns(teamID uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT period_start, period_end, status FROM digest_runs WHERE team_id = $1 ORDER BY period_end`, teamID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var start, end time.Time
		var status string
		if err := rows.Scan(&start, &end, &status); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, start.UTC().Format(time.RFC3339)+" → "+end.UTC().Format(time.RFC3339)+" "+status)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// attentionOf names what a digest's Needs attention lists, as "What:
// app registration (detail)", in order.
func attentionOf(d notify.DigestData) []string {
	if d.Attention == nil {
		return nil
	}
	out := make([]string, len(d.Attention.Items))
	for i, it := range d.Attention.Items {
		out[i] = it.What + ": " + it.Name + " (" + it.Detail + ")"
	}
	return out
}

// periodQuery is the filters a digest's count of action links to: the
// action, and the digest's period, its start rounded down to the
// millisecond and its end up.
func periodQuery(d notify.DigestData, action string) string {
	const ms = "2006-01-02T15:04:05.000Z07:00"
	end := d.PeriodEnd.UTC()
	if down := end.Truncate(time.Millisecond); down.Before(end) {
		end = down.Add(time.Millisecond)
	}
	return url.Values{
		"action": {action},
		"since":  {d.PeriodStart.UTC().Truncate(time.Millisecond).Format(ms)},
		"until":  {end.Format(ms)},
	}.Encode()
}

// teamActivity is a Team's Activity, where a Team digest links.
func (h *harness) teamActivity(teamID uuid.UUID) string {
	return h.base + "/o/contoso/teams/" + teamID.String() + "?tab=activity"
}

func countsOf(s notify.DigestSection) map[string]int {
	out := map[string]int{}
	for _, c := range s.Counts {
		out[c.Label] = c.Count
	}
	return out
}

func teamDigestPath(teamID uuid.UUID) string {
	return "/api/v1/orgs/contoso/teams/" + teamID.String() + "/digest"
}

// atMinute is t's time of day, as the API takes it.
func atMinute(t time.Time) string { return t.UTC().Format("15:04") }

// inThreeHours is the time of day, as the API takes it, of a daily digest
// next due about three hours from now. A test that sends a digest now and
// wants it to list something due within the hour sets it: the default,
// Monday at 08:00, is next due within the hour from 07:00 on a Monday, and
// a digest lists only what's due before the next one.
func inThreeHours() string { return atMinute(time.Now().Add(3 * time.Hour)) }

// TestTeamDigestSettings covers the Team digest settings: any member reads
// them, with the default of weekly on Monday at 08:00 in the Organization's
// time zone; only the Team's Team owners and Organization admins change
// them, audited once per change. And the Organization's time zone, which
// any member reads and only Organization admins change.
func TestTeamDigestSettings(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h

	// Dana isn't on Payments: she reads its settings but can't change them.
	res := h.call(o.dana, http.MethodGet, teamDigestPath(o.payments.Id), nil)
	wantStatus(t, res, http.StatusOK)
	d := decode[api.TeamDigest](t, res)
	if d.Cadence != api.Weekly || d.Time != "08:00" || d.Weekday != api.Monday || d.TimeZone != "UTC" || d.CanManage || d.NextDigestAt == nil {
		t.Errorf("the default Team digest: %+v", d)
	}
	if d.NextDigestAt.Weekday() != time.Monday || d.NextDigestAt.UTC().Format("15:04") != "08:00" || !d.NextDigestAt.After(nowMicro()) {
		t.Errorf("the next default Team digest is %s, want a coming Monday at 08:00 UTC", d.NextDigestAt)
	}
	daily := api.SetTeamDigestRequest{Cadence: api.Daily, Time: "17:45", Weekday: api.Friday, MonthDay: 1}
	wantError(t, h.call(o.dana, http.MethodPut, teamDigestPath(o.payments.Id), daily), http.StatusForbidden, "forbidden")

	// Blake owns Payments; Avery is an Organization admin.
	before := len(h.auditActions(o.orgID))
	res = h.call(o.blake, http.MethodPut, teamDigestPath(o.payments.Id), daily)
	wantStatus(t, res, http.StatusOK)
	d = decode[api.TeamDigest](t, res)
	if d.Cadence != api.Daily || d.Time != "17:45" || !d.CanManage || d.NextDigestAt == nil || d.NextDigestAt.UTC().Format("15:04") != "17:45" {
		t.Errorf("after Blake's change: %+v", d)
	}
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(o.payments.Id), daily), http.StatusOK)
	off := api.SetTeamDigestRequest{Cadence: api.Off, Time: "08:00", Weekday: api.Monday, MonthDay: 1}
	res = h.call(o.avery, http.MethodPut, teamDigestPath(o.ops.Id), off)
	wantStatus(t, res, http.StatusOK)
	if d := decode[api.TeamDigest](t, res); d.Cadence != api.Off || d.NextDigestAt != nil {
		t.Errorf("Operations, turned off: %+v", d)
	}
	if got := h.auditActions(o.orgID)[before:]; !slices.Equal(got, []string{"team.digest_changed", "team.digest_changed"}) {
		t.Errorf("audited %v, want one entry per change", got)
	}
	var details string
	if err := h.pool.QueryRow(t.Context(), `SELECT details::text FROM audit_entries WHERE action = 'team.digest_changed' AND target_id = $1`,
		o.payments.Id.String()).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, `"cadence": "daily"`) || !strings.Contains(details, `"cadence": "weekly"`) {
		t.Errorf("the audit entry doesn't record the old and new settings: %s", details)
	}

	// A Team in another Organization, or none, isn't found.
	wantStatus(t, h.call(o.blake, http.MethodGet, teamDigestPath(uuid.New()), nil), http.StatusNotFound)

	// The Organization's time zone.
	res = h.call(o.blake, http.MethodGet, "/api/v1/orgs/contoso/time-zone", nil)
	wantStatus(t, res, http.StatusOK)
	if tz := decode[api.OrganizationTimeZone](t, res); tz.TimeZone != "UTC" {
		t.Errorf("the default time zone is %q", tz.TimeZone)
	}
	london := api.OrganizationTimeZone{TimeZone: "Europe/London"}
	wantError(t, h.call(o.blake, http.MethodPut, "/api/v1/orgs/contoso/time-zone", london), http.StatusForbidden, "organization_admin_required")
	for _, bad := range []string{"Mars/Olympus_Mons", "Local", "europe/nowhere"} {
		wantError(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/time-zone", api.OrganizationTimeZone{TimeZone: bad}),
			http.StatusBadRequest, "invalid_time_zone")
	}
	before = len(h.auditActions(o.orgID))
	for range 2 {
		res = h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/time-zone", london)
		wantStatus(t, res, http.StatusOK)
	}
	if got := h.auditActions(o.orgID)[before:]; !slices.Equal(got, []string{"organization.time_zone_changed"}) {
		t.Errorf("audited %v, want one time zone change", got)
	}
	// Team digests are scheduled in it now.
	res = h.call(o.dana, http.MethodGet, teamDigestPath(o.payments.Id), nil)
	wantStatus(t, res, http.StatusOK)
	d = decode[api.TeamDigest](t, res)
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	if d.TimeZone != "Europe/London" || d.NextDigestAt.In(loc).Format("15:04") != "17:45" {
		t.Errorf("after the time zone change: %+v", d)
	}
}

// TestOrganizationDigestSettings covers each member's own Organization
// digest: off until they opt in, with their own cadence, time and time
// zone, audited, and never anyone else's.
func TestOrganizationDigestSettings(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	const path = "/api/v1/orgs/contoso/organization-digest"

	res := h.call(o.blake, http.MethodGet, path, nil)
	wantStatus(t, res, http.StatusOK)
	if d := decode[api.OrganizationDigest](t, res); d.Cadence != api.Off || d.NextDigestAt != nil || d.TimeZone != "UTC" {
		t.Errorf("before opting in: %+v", d)
	}
	before := len(h.auditActions(o.orgID))
	// Opting out without having opted in changes nothing.
	wantStatus(t, h.call(o.blake, http.MethodPut, path, api.SetOrganizationDigestRequest{
		Cadence: api.Off, Time: "08:00", Weekday: api.Monday, MonthDay: 1, TimeZone: "UTC",
	}), http.StatusOK)
	wantError(t, h.call(o.blake, http.MethodPut, path, api.SetOrganizationDigestRequest{
		Cadence: api.Weekly, Time: "07:30", Weekday: api.Tuesday, MonthDay: 1, TimeZone: "Nowhere/Special",
	}), http.StatusBadRequest, "invalid_time_zone")
	optIn := api.SetOrganizationDigestRequest{Cadence: api.Weekly, Time: "07:30", Weekday: api.Tuesday, MonthDay: 1, TimeZone: "America/New_York"}
	for range 2 {
		res = h.call(o.blake, http.MethodPut, path, optIn)
		wantStatus(t, res, http.StatusOK)
	}
	d := decode[api.OrganizationDigest](t, res)
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	if d.Cadence != api.Weekly || d.TimeZone != "America/New_York" || d.NextDigestAt == nil ||
		d.NextDigestAt.In(ny).Weekday() != time.Tuesday || d.NextDigestAt.In(ny).Format("15:04") != "07:30" {
		t.Errorf("after opting in: %+v", d)
	}
	if got := h.auditActions(o.orgID)[before:]; !slices.Equal(got, []string{"organization_digest.changed"}) {
		t.Errorf("audited %v, want one change", got)
	}
	// Each change is audited in the Organization role its member holds.
	wantStatus(t, h.call(o.avery, http.MethodPut, path, optIn), http.StatusOK)
	for who, want := range map[uuid.UUID]string{o.blake.accountID: "organization_member", o.avery.accountID: "organization_admin"} {
		if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization_digest.changed'
			AND actor_account_id = $1 AND acting_role = $2`, who, want); n != 1 {
			t.Errorf("%d organization_digest.changed entries by %s as %s, want 1", n, who, want)
		}
	}
	// Dana's is her own, still off.
	res = h.call(o.dana, http.MethodGet, path, nil)
	wantStatus(t, res, http.StatusOK)
	if d := decode[api.OrganizationDigest](t, res); d.Cadence != api.Off {
		t.Errorf("Blake's opt-in changed Dana's: %+v", d)
	}
	// Saving the same settings twice kept one row.
	if n := h.count(`SELECT count(*) FROM organization_digest_settings WHERE account_id = $1`, o.blake.accountID); n != 1 {
		t.Fatalf("%d rows for Blake", n)
	}
}

// TestMonthlyDigestSettings covers a monthly digest: a Team digest, a
// member's Organization digest and the extra addresses' schedule each go
// out on their day of the month, or on the month's last day in a month
// without it; the day is audited with the rest; and a day that isn't
// 1 to 31 is refused.
func TestMonthlyDigestSettings(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h

	// The 15th, then the 31st, which some months don't have.
	for _, day := range []int{15, 31} {
		monthly := api.SetTeamDigestRequest{Cadence: api.Monthly, Time: "08:00", Weekday: api.Monday, MonthDay: day}
		res := h.call(o.blake, http.MethodPut, teamDigestPath(o.payments.Id), monthly)
		wantStatus(t, res, http.StatusOK)
		d := decode[api.TeamDigest](t, res)
		if d.Cadence != api.Monthly || d.MonthDay != day || d.NextDigestAt == nil || !d.NextDigestAt.After(nowMicro()) {
			t.Fatalf("monthly on day %d: %+v", day, d)
		}
		next := d.NextDigestAt.UTC()
		last := time.Date(next.Year(), next.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
		if next.Day() != min(day, last) || next.Format("15:04") != "08:00" {
			t.Errorf("monthly on day %d: next at %s", day, next)
		}
		// Anyone reads it.
		res = h.call(o.dana, http.MethodGet, teamDigestPath(o.payments.Id), nil)
		wantStatus(t, res, http.StatusOK)
		if d := decode[api.TeamDigest](t, res); d.Cadence != api.Monthly || d.MonthDay != day {
			t.Errorf("Dana reads %+v", d)
		}
	}
	var details string
	if err := h.pool.QueryRow(t.Context(), `SELECT details::text FROM audit_entries WHERE action = 'team.digest_changed' AND target_id = $1
		ORDER BY created_at DESC, id DESC LIMIT 1`, o.payments.Id.String()).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, `"cadence": "monthly"`) || !strings.Contains(details, `"monthDay": 15`) || !strings.Contains(details, `"monthDay": 31`) {
		t.Errorf("the audit entry doesn't record the old and new days of the month: %s", details)
	}
	// The spec refuses a day that isn't one, so only a harness that allows
	// invalid requests sends one, and the API refuses it too.
	loose := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	blake := loose.signedIn("member")
	for _, bad := range []int{0, 32, -1} {
		wantError(t, loose.call(blake, http.MethodPut, teamDigestPath(o.payments.Id),
			api.SetTeamDigestRequest{Cadence: api.Monthly, Time: "08:00", Weekday: api.Monday, MonthDay: bad}),
			http.StatusBadRequest, "invalid_digest_settings")
	}

	// A member's own Organization digest.
	const path = "/api/v1/orgs/contoso/organization-digest"
	res := h.call(o.dana, http.MethodPut, path, api.SetOrganizationDigestRequest{
		Cadence: api.Monthly, Time: "07:30", Weekday: api.Monday, MonthDay: 29, TimeZone: "America/New_York",
	})
	wantStatus(t, res, http.StatusOK)
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	if d := decode[api.OrganizationDigest](t, res); d.Cadence != api.Monthly || d.MonthDay != 29 || d.NextDigestAt == nil ||
		d.NextDigestAt.In(ny).Format("15:04") != "07:30" {
		t.Errorf("Dana's monthly Organization digest: %+v", d)
	} else if next := d.NextDigestAt.In(ny); next.Day() != min(29, time.Date(next.Year(), next.Month()+1, 0, 12, 0, 0, 0, ny).Day()) {
		t.Errorf("Dana's next Organization digest is %s, want the 29th or its month's last day", next)
	}

	// The extra addresses' schedule.
	res = h.call(o.avery, http.MethodPut, orgExtraSchedulePath, api.SetTeamDigestRequest{
		Cadence: api.Monthly, Time: "08:00", Weekday: api.Monday, MonthDay: 1,
	})
	wantStatus(t, res, http.StatusOK)
	if s := decode[api.OrganizationDigestExtraSchedule](t, res); s.Cadence != api.Monthly || s.MonthDay != 1 {
		t.Errorf("the extra addresses' schedule: %+v", s)
	}
	if x := h.orgExtra(o.avery); x.Schedule.Cadence != api.Monthly || x.Schedule.MonthDay != 1 {
		t.Errorf("the extra addresses' schedule, read back: %+v", x.Schedule)
	}
}

// digestScene is a Rotation binding of Payments' HR Portal, rotated, so
// it has a current and a superseded client secret, and Payments' Build
// Pipeline with its unmanaged client secret ci, in an Organization whose
// Payments Team digest goes out daily at a time just after now.
type digestScene struct {
	*bindingsOrg
	binding         api.RotationBinding
	clock           *testClock
	sendAt          time.Time
	threshold       int
	ciKey, otherKey uuid.UUID
}

func newDigestScene(t *testing.T) *digestScene {
	t.Helper()
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	sc := &digestScene{bindingsOrg: o}
	sc.binding = o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	sc.threshold = sc.binding.Effective.RotationThresholdDays
	sc.ciKey = keyOf(t, o.build, "ci")
	sc.otherKey = keyOf(t, o.build, "ci-next")

	// Daily, at the next whole minute an hour from now.
	sc.sendAt = nowMicro().Add(time.Hour).Truncate(time.Minute)
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(o.payments.Id), api.SetTeamDigestRequest{
		Cadence: api.Daily, Time: atMinute(sc.sendAt), Weekday: api.Monday, MonthDay: 1,
	}), http.StatusOK)
	// Operations' digest is off, so only Payments' is due.
	wantStatus(t, h.call(o.dana, http.MethodPut, teamDigestPath(o.ops.Id), api.SetTeamDigestRequest{
		Cadence: api.Off, Time: "08:00", Weekday: api.Monday, MonthDay: 1,
	}), http.StatusOK)
	sc.clock = &testClock{now: nowMicro()}
	h.useDigestClock(sc.clock)
	return sc
}

// TestTeamDigestContents walks a Team digest through three days by a
// controllable clock. Each digest lists exactly the period's events, once
// each, and what's due before the next digest, only for the Team's claimed
// app registrations, and never a client secret's value. It goes to the
// Team's members once per period, however often and wherever the scheduler
// runs, and an empty one isn't sent.
func TestTeamDigestContents(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	x := sc.sendAt

	// Before the send time, nothing is due, nor until its period has
	// settled, so events committing late still land in it.
	for _, at := range []time.Duration{-time.Minute, time.Minute} {
		sc.clock.Set(x.Add(at))
		if n := h.sendDigests(h.digests); n != 0 {
			t.Fatalf("%d digests at the send time %+v", n, at)
		}
	}

	// The period's events, besides the rotation the binding made: a
	// binding that failed to rotate, twice, which is one item; a cleanup,
	// a Broken binding, an expired unmanaged client secret and an app
	// registration deleted in Entra.
	payments, ops := o.payments.Id, o.ops.Id
	hrID, buildID, payrollID := o.hr.Id, o.build.Id, o.payroll.Id
	appURL := func(id uuid.UUID) string { return h.base + "/o/contoso/app-registrations/" + id.String() }
	// Operations claims Payroll API.
	wantStatus(t, h.claim(o.avery, o.payroll.Id, ops), http.StatusOK)
	failed := notify.RotationFailedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, VaultURI: testVault,
		KeyVaultSecretName: "hr-portal-client-secret", Failures: 5, Error: "Key Vault refused the write: grant Lookout Key Vault Secrets Officer",
		AppRegistrationURL: appURL(o.hr.Id),
	}
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotationFailed, AppRegistrationID: &hrID, Data: failed})
	failed.Failures = 6
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotationFailed, AppRegistrationID: &hrID, Data: failed})
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindDeleted, AppRegistrationID: &hrID, Data: notify.DeletedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, VaultURI: testVault,
		KeyVaultSecretName: "hr-portal-client-secret", KeyID: uuid.NewString(), DisplayName: "hr-portal-old", AppRegistrationURL: appURL(o.hr.Id),
	}})
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindBrokenBinding, AppRegistrationID: &hrID, Data: notify.BrokenBindingData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, VaultURI: testVault,
		KeyVaultSecretName: "hr-portal-client-secret", MissingKeyID: uuid.NewString(), AppRegistrationURL: appURL(o.hr.Id),
	}})
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindExpired, AppRegistrationID: &buildID, Data: notify.UnmanagedClientSecretData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.build.DisplayName, KeyID: sc.otherKey.String(),
		DisplayName: "ci-next", ExpiresAt: nowMicro(), AppRegistrationURL: appURL(o.build.Id),
	}})
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindDeletedInEntra, AppRegistrationID: &buildID, Data: notify.DeletedInEntraData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.build.DisplayName,
		Bindings: []string{"ci-client-secret in " + testVault}, RestoreBy: nowMicro().Add(30 * day), AppRegistrationURL: appURL(o.build.Id),
	}})
	// Not in the digest: another Team's event, an event before the digest
	// was enabled (when the Team was created), one after the send time,
	// and events digests don't list.
	opsKey, earlyKey, lateKey, headsUpKey := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &payrollID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Operations", AppRegistrationName: o.payroll.DisplayName, NewKeyID: opsKey,
	}})
	early := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: earlyKey,
	}})
	h.eventAt(early, o.payments.CreatedAt.Add(-time.Hour))
	late := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: lateKey,
	}})
	h.eventAt(late, x.Add(day+time.Hour))
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindHeadsUp, AppRegistrationID: &hrID, Data: notify.ManagedClientSecretData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, KeyID: headsUpKey,
	}})

	// Coming up before the next digest, a day later: the binding's
	// rotation, its superseded client secret's cleanup, and ci's expiry.
	// Operations' Payroll API's client secret expires then too, but it
	// isn't Payments'.
	cur, sup := sc.binding.CurrentClientSecret.KeyId, sc.binding.SupersededClientSecrets[0].KeyId
	h.exec(`UPDATE binding_client_secrets SET end_at = $2 WHERE key_id = $1`, cur, x.Add(time.Duration(sc.threshold)*day+6*time.Hour))
	h.exec(`UPDATE binding_client_secrets SET end_at = $2 WHERE key_id = $1`, sup, x.Add(18*time.Hour))
	h.exec(`UPDATE client_secrets SET end_at = $2 WHERE key_id = $1`, sc.ciKey, x.Add(12*time.Hour))
	h.exec(`UPDATE client_secrets SET end_at = $2 WHERE key_id = $1`, keyOf(t, o.payroll, "payroll-prod"), x.Add(12*time.Hour))
	h.deliverAll()

	// Day one: due, once, however often and wherever the scheduler runs.
	sc.clock.Set(x.Add(3 * time.Minute))
	sent := len(h.mail.Sent())
	total := h.sendDigests(h.digests) + h.sendDigests(h.digests) + h.sendDigests(h.restartedDigests(sc.clock))
	var wg sync.WaitGroup
	var mu sync.Mutex
	for range 3 {
		wg.Go(func() {
			n, err := h.restartedDigests(sc.clock).Run(t.Context())
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			total += n
			mu.Unlock()
		})
	}
	wg.Wait()
	if total != 1 {
		t.Fatalf("sent %d digests for one period, want 1", total)
	}
	digests := h.digestData(notify.KindTeamDigest)
	if len(digests) != 1 {
		t.Fatalf("%d Team digest events", len(digests))
	}
	d := digests[0]
	if !d.PeriodStart.Equal(o.payments.CreatedAt) || !d.PeriodEnd.Equal(x) || !d.NextDigestAt.Equal(x.Add(day)) {
		t.Errorf("period %s to %s, next %s; want from the Team's creation, %s, to %s, next %s",
			d.PeriodStart, d.PeriodEnd, d.NextDigestAt, o.payments.CreatedAt, x, x.Add(day))
	}
	// Each kind once, however many events there were about the same
	// thing: the binding failed to rotate twice, which is one.
	wantSince := map[string]int{
		"Broken bindings": 1, "Cleanups": 1, "Deleted in Entra": 1, "Expired client secrets": 1, "Rotations": 1, "Rotation failures": 1,
	}
	if got := countsOf(d.Since); d.Since.Total != 6 || !mapsEqual(got, wantSince) {
		t.Errorf("since the last digest: total %d, counts %v, want %v", d.Since.Total, got, wantSince)
	}
	if want := map[string]int{"Scheduled rotations": 1, "Cleanups": 1, "Unmanaged client secrets expiring": 1}; !mapsEqual(countsOf(d.Upcoming), want) {
		t.Errorf("coming up counts %v, want %v", countsOf(d.Upcoming), want)
	}
	// Each count links to where it's listed: the Team's Activity, or, for
	// expiries, which the audit log doesn't record, the Team's app
	// registrations with expired client secrets; coming up, the Team's
	// app registrations filtered to match.
	activity := h.teamActivity(payments)
	actions := map[string]string{
		"Rotations": "rotation_binding.rotated", "Cleanups": "rotation_binding.cleaned_up", "Rotation failures": "rotation_binding.rotation_failed",
		"Broken bindings": "rotation_binding.broken", "Deleted in Entra": "rotation_binding.paused",
	}
	for _, c := range d.Since.Counts {
		want := activity + "&" + periodQuery(d, actions[c.Label])
		if c.Label == "Expired client secrets" {
			want = h.base + "/o/contoso/app-registrations?hasExpiredUnmanagedClientSecrets=true&sort=nextExpiry&teamId=" + payments.String()
		}
		if c.URL != want {
			t.Errorf("%s links to %q, want %q", c.Label, c.URL, want)
		}
	}
	// Coming up, scheduled rotations and cleanups link to the Team's
	// managed app registrations with a client secret expiring by the last
	// of them, and unmanaged client secrets expiring to those with one
	// such client secret, ci, which expires within a day.
	for _, c := range d.Upcoming.Counts {
		u, err := url.Parse(c.URL)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		ok := q.Get("teamId") == payments.String() && q.Get("sort") == "nextExpiry"
		if c.Label == "Unmanaged client secrets expiring" {
			ok = ok && q.Get("unmanagedExpiringWithinDays") == "1" && len(q) == 3
		} else {
			ok = ok && q.Get("expiringWithinDays") != "" && q.Get("claimed") == "true" && len(q) == 4
		}
		if !ok {
			t.Errorf("%s links to %q", c.Label, c.URL)
		}
	}
	if d.Since.ListURL != activity || d.Since.ListLabel != "See the Payments Team’s Activity" ||
		!strings.Contains(d.Upcoming.ListURL, "teamId="+payments.String()) || !strings.Contains(d.Upcoming.ListURL, "expiringWithinDays=") {
		t.Errorf("see everything: %q, %q", d.Since.ListURL, d.Upcoming.ListURL)
	}
	// Needs attention: ci expires before the next digest, and no binding
	// manages it. Operations' Payroll API's doesn't show.
	if got := attentionOf(d); !slices.Contains(got, "Client secret expiring: Contoso Build Pipeline (ci, unmanaged)") {
		t.Errorf("needs attention: %v", got)
	}

	// It goes to Payments' members, Blake and Dana, and says what it lists.
	msgs := h.mailSince(sent, "Daily Team digest for Payments")
	if got := recipients(msgs); !slices.Equal(got, []string{"blake@contoso.example", "dana@fabrikam.example"}) {
		t.Fatalf("the Team digest went to %v", got)
	}
	m := msgs[0]
	if m.Subject != "Daily Team digest for Payments: 1 needs attention" {
		t.Errorf("subject %q", m.Subject)
	}
	wantMentions(t, m, "Needs attention", "Contoso Build Pipeline", "Since the last digest", "Rotation failures 1", "Broken bindings 1",
		"Deleted in Entra 1", "Scheduled rotations 1", "See the Payments Team’s Activity")
	for _, never := range []string{opsKey, earlyKey, lateKey, headsUpKey, "Contoso Payroll API"} {
		if strings.Contains(m.Text, never) || strings.Contains(m.HTML, never) {
			t.Errorf("the Team digest mentions %q", never)
		}
	}
	noSecretValues(t, h, msgs)

	// Day two: nothing happened, the binding's rotation and cleanup are no
	// longer coming up, and ci, renewed, no longer needs attention, so the
	// digest is empty and isn't sent, but its period has run.
	h.exec(`UPDATE binding_client_secrets SET end_at = $2 WHERE key_id = ANY($1)`, []uuid.UUID{cur, sup}, x.Add(300*day))
	h.exec(`UPDATE client_secrets SET end_at = $2 WHERE key_id = $1`, sc.ciKey, x.Add(300*day))
	sc.clock.Set(x.Add(day + 3*time.Minute))
	sent = len(h.mail.Sent())
	if n := h.sendDigests(h.digests); n != 0 {
		t.Errorf("sent %d empty digests", n)
	}
	if got := h.mailSince(sent, "Daily Team digest"); len(got) != 0 {
		t.Errorf("an empty digest went out: %v", got)
	}

	// Day three: the event from then, alone.
	sc.clock.Set(x.Add(2*day + 3*time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("day three: sent %d digests", n)
	}
	digests = h.digestData(notify.KindTeamDigest)
	if got := digests[len(digests)-1].Since; got.Total != 1 || countsOf(got)["Rotations"] != 1 {
		t.Errorf("day three: %+v", got)
	}
	start := o.payments.CreatedAt.UTC().Format(time.RFC3339)
	want := []string{
		start + " → " + x.UTC().Format(time.RFC3339) + " sent",
		x.UTC().Format(time.RFC3339) + " → " + x.Add(day).UTC().Format(time.RFC3339) + " empty",
		x.Add(day).UTC().Format(time.RFC3339) + " → " + x.Add(2*day).UTC().Format(time.RFC3339) + " sent",
	}
	if got := h.digestRuns(payments); !slices.Equal(got, want) {
		t.Errorf("digest periods:\n got %v\nwant %v", got, want)
	}
}

func mapsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// noSecretValues checks that no email says a value Lookout wrote to Key
// Vault.
func noSecretValues(t *testing.T, h *harness, msgs []mail.Message) {
	t.Helper()
	values := h.keyVault.AllValues()
	if len(values) == 0 {
		t.Fatal("no Key Vault values to look for")
	}
	for _, m := range msgs {
		for _, secret := range values {
			v := secret.Reveal()
			if strings.Contains(m.Text, v) || strings.Contains(m.HTML, v) || strings.Contains(m.Subject, v) {
				t.Errorf("%q includes a client secret value", m.Subject)
			}
		}
	}
}

// TestTeamDigestFirstCoversFromEnabling turns a Team digest off and on
// again: the first digest after covers from when it was turned on, not
// what happened while it was off.
func TestTeamDigestFirstCoversFromEnabling(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	payments, hrID := o.payments.Id, o.hr.Id
	off := api.SetTeamDigestRequest{Cadence: api.Off, Time: atMinute(sc.sendAt), Weekday: api.Monday, MonthDay: 1}
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(payments), off), http.StatusOK)
	// The rotation the scene made happened while it was on; this one
	// while it's off.
	offKey, afterKey := uuid.NewString(), uuid.NewString()
	whileOff := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: offKey,
	}})
	enabled := nowMicro().Add(time.Minute)
	sc.clock.Set(enabled)
	h.eventAt(whileOff, enabled.Add(-time.Second))
	on := api.SetTeamDigestRequest{Cadence: api.Daily, Time: atMinute(sc.sendAt), Weekday: api.Monday, MonthDay: 1}
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(payments), on), http.StatusOK)
	after := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: afterKey,
	}})
	h.eventAt(after, enabled.Add(time.Second))

	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("sent %d digests", n)
	}
	d := h.digestData(notify.KindTeamDigest)[0]
	if !d.PeriodStart.Equal(enabled) {
		t.Errorf("the first period starts %s, want when it was turned on, %s", d.PeriodStart, enabled)
	}
	// Only the rotation after: the scene's, and the one while it was off,
	// were before.
	if got := countsOf(d.Since); d.Since.Total != 1 || got["Rotations"] != 1 {
		t.Errorf("since the last digest: %+v", d.Since)
	}
}

// TestTeamDigestAcrossClockChanges runs Team digests in an Organization in
// New York through the nights clocks change, by a clock that steps every
// ten minutes: each day has exactly one period, at its time of day, and
// the periods follow on from each other, so no period is sent twice or
// skipped, even at a time the change skips or repeats.
func TestTeamDigestAcrossClockChanges(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// The time zone and each Team digest are set before the days they run,
	// as a change moves a digest's send times only from when it's made.
	clock := &testClock{now: time.Date(2026, 3, 1, 0, 0, 0, 0, ny)}
	h.useDigestClock(clock)
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/time-zone", api.OrganizationTimeZone{TimeZone: "America/New_York"}),
		http.StatusOK)

	for _, tc := range []struct {
		name, at string
		from     time.Time
		want     []string
	}{
		{"the skipped hour", "02:30", time.Date(2026, 3, 7, 0, 0, 0, 0, ny), []string{
			"2026-03-07 02:30 EST", "2026-03-08 03:30 EDT", "2026-03-09 02:30 EDT",
		}},
		{"the repeated hour", "01:30", time.Date(2026, 10, 31, 0, 0, 0, 0, ny), []string{
			"2026-10-31 01:30 EDT", "2026-11-01 01:30 EDT", "2026-11-02 01:30 EST",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			team := h.createTeam(o.blake, "contoso", "Night Shift "+tc.at[:2])
			clock.Set(tc.from.Add(-time.Hour))
			wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(team.Id), api.SetTeamDigestRequest{
				Cadence: api.Daily, Time: tc.at, Weekday: api.Monday, MonthDay: 1,
			}), http.StatusOK)
			// Enabled just before the first day.
			h.exec(`UPDATE team_digest_settings SET enabled_at = $2 WHERE team_id = $1`, team.Id, tc.from.Add(-time.Hour))
			for now := tc.from; now.Before(tc.from.Add(3 * day)); now = now.Add(10 * time.Minute) {
				clock.Set(now)
				h.sendDigests(h.digests)
			}
			rows, err := h.pool.Query(t.Context(), `SELECT period_start, period_end FROM digest_runs WHERE team_id = $1 ORDER BY period_end`, team.Id)
			if err != nil {
				t.Fatal(err)
			}
			type period struct{ start, end time.Time }
			periods, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (period, error) {
				var p period
				return p, r.Scan(&p.start, &p.end)
			})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for i, p := range periods {
				got = append(got, p.end.In(ny).Format("2006-01-02 15:04 MST"))
				if i > 0 && !p.start.Equal(periods[i-1].end) {
					t.Errorf("period %d starts %s, not where the last ended, %s", i, p.start, periods[i-1].end)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("periods ended\n got %v\nwant %v", got, tc.want)
			}
		})
	}
}

// TestMonthlyDigestsAcrossMonths runs the digest scheduler a day at a time
// from January to April 2027, a year without 29 February, for a monthly
// Team digest, a member's monthly Organization digest and the extra
// addresses' monthly schedule, each on the 31st at 08:00: each sends
// exactly one digest a month, on the 31st or, in February, on the 28th,
// each period starting where the last ended.
func TestMonthlyDigestsAcrossMonths(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	from := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	clock := &testClock{now: from}
	h.useDigestClock(clock)

	monthly := api.SetTeamDigestRequest{Cadence: api.Monthly, Time: "08:00", Weekday: api.Monday, MonthDay: 31}
	team := h.createTeam(o.blake, "contoso", "Month End")
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(team.Id), monthly), http.StatusOK)
	wantStatus(t, h.call(o.dana, http.MethodPut, organizationDigestPath, api.SetOrganizationDigestRequest{
		Cadence: monthly.Cadence, Time: monthly.Time, Weekday: monthly.Weekday, MonthDay: monthly.MonthDay, TimeZone: "UTC",
	}), http.StatusOK)
	wantStatus(t, h.addOrgExtraAddress(o.avery, "month-end@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	wantStatus(t, h.call(o.avery, http.MethodPut, orgExtraSchedulePath, monthly), http.StatusOK)
	// Each enabled an hour before the clock starts, whenever its row says.
	enabled := from.Add(-time.Hour)
	h.exec(`UPDATE team_digest_settings SET enabled_at = $2 WHERE team_id = $1`, team.Id, enabled)
	h.exec(`UPDATE organization_digest_settings SET enabled_at = $2 WHERE organization_id = $1 AND account_id = $3`,
		o.orgID, enabled, o.dana.accountID)
	h.exec(`UPDATE organization_digest_extra_schedule SET enabled_at = $2 WHERE organization_id = $1`, o.orgID, enabled)

	for now := from; now.Before(time.Date(2027, 4, 5, 0, 0, 0, 0, time.UTC)); now = now.Add(day) {
		clock.Set(now)
		h.sendDigests(h.digests)
	}

	want := []string{"2027-01-31 08:00", "2027-02-28 08:00", "2027-03-31 08:00"}
	for _, tc := range []struct {
		name, where string
		arg         any
	}{
		{"Team digest", "team_id = $1", team.Id},
		{"Organization digest", "account_id = $1", o.dana.accountID},
		{"extra addresses' Member version", "organization_id = $1 AND extra_version = 'member'", o.orgID},
		{"extra addresses' Admin version", "organization_id = $1 AND extra_version = 'admin'", o.orgID},
	} {
		rows, err := h.pool.Query(t.Context(), `SELECT period_start, period_end, next_at FROM digest_runs WHERE `+tc.where+` ORDER BY period_end`, tc.arg)
		if err != nil {
			t.Fatal(err)
		}
		type period struct{ start, end, next time.Time }
		periods, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (period, error) {
			var p period
			return p, r.Scan(&p.start, &p.end, &p.next)
		})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for i, p := range periods {
			got = append(got, p.end.UTC().Format("2006-01-02 15:04"))
			if start := enabled; i > 0 {
				start = periods[i-1].end
				if !p.start.Equal(start) {
					t.Errorf("%s: period %d starts %s, not where the last ended, %s", tc.name, i, p.start, start)
				}
			} else if !p.start.Equal(start) {
				t.Errorf("%s: the first period starts %s, not when it was enabled, %s", tc.name, p.start, start)
			}
			if i+1 < len(periods) && !p.next.Equal(periods[i+1].end) {
				t.Errorf("%s: period %d says the next is due %s, but it was %s", tc.name, i, p.next, periods[i+1].end)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: periods ended\n got %v\nwant %v", tc.name, got, want)
		}
	}
}

// digestPeriods are the digest periods digest_runs holds where a condition
// on it holds, as "start → end" in UTC, in order.
func (h *harness) digestPeriods(where string, arg any) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT period_start, period_end FROM digest_runs WHERE `+where+` ORDER BY period_end`, arg)
	if err != nil {
		h.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
		var start, end time.Time
		err := r.Scan(&start, &end)
		return start.UTC().Format("2006-01-02 15:04") + " → " + end.UTC().Format("2006-01-02 15:04"), err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

// runDigestsBetween runs the digest scheduler by c at every step from from
// to to, inclusive, as the worker's periodic job does.
func (h *harness) runDigestsBetween(c *testClock, from, to time.Time, step time.Duration) {
	h.t.Helper()
	for now := from; !now.After(to); now = now.Add(step) {
		c.Set(now)
		h.sendDigests(h.digests)
	}
}

// wantNextDigest checks when a digest says it's next due.
func wantNextDigest(t *testing.T, what string, got *time.Time, want time.Time) {
	t.Helper()
	if got == nil || !got.Equal(want) {
		t.Errorf("%s says the next digest is due %v, want %s", what, got, want)
	}
}

// TestTeamDigestScheduleChangeSendsNoCatchUp: changing when a Team digest
// goes out never sends one straight away for a send time that has already
// passed under its new schedule. The next goes out at the first send time
// after the change, and its period starts where the last one ended, so it
// covers the time in between too. A save that doesn't move its send times
// doesn't hold up a digest that's due, and a change just before a send time
// still sends at it.
func TestTeamDigestScheduleChangeSendsNoCatchUp(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	clock := &testClock{now: nowMicro()}
	h.useDigestClock(clock)
	weekly := api.SetTeamDigestRequest{Cadence: api.Weekly, Time: "08:00", Weekday: api.Monday, MonthDay: 1}
	// newTeam is a Team whose digest has these settings, saved, and is on
	// since since.
	newTeam := func(name string, st api.SetTeamDigestRequest, since time.Time) uuid.UUID {
		t.Helper()
		clock.Set(since)
		team := h.createTeam(o.blake, "contoso", name)
		wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(team.Id), st), http.StatusOK)
		h.exec(`UPDATE team_digest_settings SET enabled_at = $2 WHERE team_id = $1`, team.Id, since)
		return team.Id
	}
	change := func(team uuid.UUID, st api.SetTeamDigestRequest) api.TeamDigest {
		t.Helper()
		res := h.call(o.blake, http.MethodPut, teamDigestPath(team), st)
		wantStatus(t, res, http.StatusOK)
		return decode[api.TeamDigest](t, res)
	}
	at := func(month time.Month, d, hour, minute int) time.Time {
		return time.Date(2026, month, d, hour, minute, 0, 0, time.UTC)
	}

	t.Run("weekly, then monthly on a day that has passed", func(t *testing.T) {
		// Sent on Monday 30 November, then made monthly on the 1st on
		// Thursday 3 December.
		team := newTeam("Weekly Then Monthly", weekly, at(11, 29, 12, 0))
		h.runDigestsBetween(clock, at(11, 29, 12, 0), at(12, 3, 10, 0), time.Hour)
		monthly := weekly
		monthly.Cadence = api.Monthly
		next := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
		wantNextDigest(t, "the change", change(team, monthly).NextDigestAt, next)

		h.runDigestsBetween(clock, at(12, 3, 10, 1), at(12, 3, 11, 0), 5*time.Minute)
		first := "2026-11-29 12:00 → 2026-11-30 08:00"
		if got := h.digestPeriods("team_id = $1", team); !slices.Equal(got, []string{first}) {
			t.Fatalf("periods after the change %v, want only the one before it: none for 1 December", got)
		}
		h.runDigestsBetween(clock, at(12, 3, 11, 0), next.Add(4*time.Hour), 6*time.Hour)
		want := []string{first, "2026-11-30 08:00 → 2027-01-01 08:00"}
		if got := h.digestPeriods("team_id = $1", team); !slices.Equal(got, want) {
			t.Errorf("periods\n got %v\nwant %v", got, want)
		}
	})

	t.Run("a later time on the day it was sent", func(t *testing.T) {
		// Sent at 08:00 on Monday 7 December, then moved to 09:00 at 10:00.
		team := newTeam("Moved Later", weekly, at(12, 6, 12, 0))
		h.runDigestsBetween(clock, at(12, 6, 12, 0), at(12, 7, 10, 0), 10*time.Minute)
		later := weekly
		later.Time = "09:00"
		next := at(12, 14, 9, 0)
		wantNextDigest(t, "the change", change(team, later).NextDigestAt, next)

		h.runDigestsBetween(clock, at(12, 7, 10, 0), at(12, 8, 12, 0), 10*time.Minute)
		first := "2026-12-06 12:00 → 2026-12-07 08:00"
		if got := h.digestPeriods("team_id = $1", team); !slices.Equal(got, []string{first}) {
			t.Fatalf("periods after the change %v, want only the one at 08:00: not a second that day", got)
		}
		h.runDigestsBetween(clock, at(12, 8, 12, 0), next.Add(time.Hour), time.Hour)
		want := []string{first, "2026-12-07 08:00 → 2026-12-14 09:00"}
		if got := h.digestPeriods("team_id = $1", team); !slices.Equal(got, want) {
			t.Errorf("periods\n got %v\nwant %v", got, want)
		}
	})

	t.Run("a save that doesn't move its send times", func(t *testing.T) {
		// Saved again, the same and then with a day of the month a weekly
		// digest doesn't use, after 08:00 on Monday 14 December but before
		// the worker sent its digest.
		team := newTeam("Saved Again", weekly, at(12, 13, 12, 0))
		h.runDigestsBetween(clock, at(12, 13, 12, 0), at(12, 14, 7, 50), 10*time.Minute)
		clock.Set(at(12, 14, 8, 1))
		change(team, weekly)
		sameTimes := weekly
		sameTimes.MonthDay = 15
		change(team, sameTimes)

		h.runDigestsBetween(clock, at(12, 14, 8, 5), at(12, 14, 8, 5), time.Minute)
		want := []string{"2026-12-13 12:00 → 2026-12-14 08:00"}
		if got := h.digestPeriods("team_id = $1", team); !slices.Equal(got, want) {
			t.Errorf("periods\n got %v\nwant %v", got, want)
		}
	})

	t.Run("a change just before a send time", func(t *testing.T) {
		// Made daily at 08:00 at 07:59 on Monday 21 December.
		team := newTeam("Changed Just Before", weekly, at(12, 20, 12, 0))
		h.runDigestsBetween(clock, at(12, 20, 12, 0), at(12, 21, 7, 50), 10*time.Minute)
		clock.Set(at(12, 21, 7, 59))
		daily := weekly
		daily.Cadence = api.Daily
		wantNextDigest(t, "the change", change(team, daily).NextDigestAt, at(12, 21, 8, 0))

		h.runDigestsBetween(clock, at(12, 21, 8, 0), at(12, 22, 8, 10), 5*time.Minute)
		want := []string{"2026-12-20 12:00 → 2026-12-21 08:00", "2026-12-21 08:00 → 2026-12-22 08:00"}
		if got := h.digestPeriods("team_id = $1", team); !slices.Equal(got, want) {
			t.Errorf("periods\n got %v\nwant %v", got, want)
		}
	})

	t.Run("saves after one that moved send times", func(t *testing.T) {
		// Sent at 08:00 on Monday 28 December and moved to 09:00 at 10:00.
		// Then saved with a day of the month a weekly digest doesn't use at
		// 10:30, and made daily at 09:00, which keeps the latest send time,
		// at 10:40: the move still counts from 10:00.
		team := newTeam("Moved Then Saved", weekly, at(12, 27, 12, 0))
		h.runDigestsBetween(clock, at(12, 27, 12, 0), at(12, 28, 10, 0), 10*time.Minute)
		later := weekly
		later.Time = "09:00"
		change(team, later)
		clock.Set(at(12, 28, 10, 30))
		sameTimes := later
		sameTimes.MonthDay = 15
		wantNextDigest(t, "the save", change(team, sameTimes).NextDigestAt, time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC))
		h.runDigestsBetween(clock, at(12, 28, 10, 35), at(12, 28, 10, 35), time.Minute)
		clock.Set(at(12, 28, 10, 40))
		daily := later
		daily.Cadence = api.Daily
		change(team, daily)

		h.runDigestsBetween(clock, at(12, 28, 10, 45), at(12, 29, 8, 0), 10*time.Minute)
		first := "2026-12-27 12:00 → 2026-12-28 08:00"
		if got := h.digestPeriods("team_id = $1", team); !slices.Equal(got, []string{first}) {
			t.Errorf("periods %v, want only the one at 08:00: not a second that day", got)
		}
		h.runDigestsBetween(clock, at(12, 29, 8, 0), at(12, 29, 12, 0), 10*time.Minute)
		want := []string{first, "2026-12-28 08:00 → 2026-12-29 09:00"}
		if got := h.digestPeriods("team_id = $1", team); !slices.Equal(got, want) {
			t.Errorf("periods\n got %v\nwant %v", got, want)
		}
	})
}

// TestDigestScheduleChangeKeepingTheLatestSendTime: a change that moves a
// digest's send times but keeps its latest one, made after it but before
// the worker sent its digest, still sends that digest, once: a Team digest
// and the extra addresses' made daily from weekly at the same time, and a
// member's Organization digest moved from UTC to Europe/London in winter,
// each at 08:03 on the Monday. As is a Team digest made weekly from daily
// at 08:03 on the Tuesday, after its 08:00 digest was sent.
func TestDigestScheduleChangeKeepingTheLatestSendTime(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	at := func(d, hour, minute int) time.Time { return time.Date(2026, 12, d, hour, minute, 0, 0, time.UTC) }
	// Weekly on Monday at 08:00 UTC, and Blake's Organization digest daily
	// at 08:00 UTC, from Sunday 13 December, 12:00.
	since := at(13, 12, 0)
	clock := &testClock{now: since}
	h.useDigestClock(clock)
	weekly := api.SetTeamDigestRequest{Cadence: api.Weekly, Time: "08:00", Weekday: api.Monday, MonthDay: 1}
	team := h.createTeam(o.blake, "contoso", "Made Daily")
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(team.Id), weekly), http.StatusOK)
	h.exec(`UPDATE team_digest_settings SET enabled_at = $2 WHERE team_id = $1`, team.Id, since)
	org := api.SetOrganizationDigestRequest{Cadence: api.Daily, Time: "08:00", Weekday: api.Monday, MonthDay: 1, TimeZone: "UTC"}
	wantStatus(t, h.call(o.blake, http.MethodPut, organizationDigestPath, org), http.StatusOK)
	wantStatus(t, h.addOrgExtraAddress(o.avery, "weekly@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	wantStatus(t, h.call(o.avery, http.MethodPut, orgExtraSchedulePath, weekly), http.StatusOK)
	h.runDigestsBetween(clock, since, at(14, 7, 50), 10*time.Minute)

	clock.Set(at(14, 8, 3))
	daily := weekly
	daily.Cadence = api.Daily
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(team.Id), daily), http.StatusOK)
	wantStatus(t, h.call(o.avery, http.MethodPut, orgExtraSchedulePath, daily), http.StatusOK)
	london := org
	london.TimeZone = "Europe/London"
	wantStatus(t, h.call(o.blake, http.MethodPut, organizationDigestPath, london), http.StatusOK)
	h.runDigestsBetween(clock, at(14, 8, 5), at(15, 8, 0), 5*time.Minute)

	// At 08:03 on Tuesday, after its 08:00 digest went out at 08:02, the
	// Team digest is made weekly on Tuesday at 08:00.
	h.runDigestsBetween(clock, at(15, 8, 2), at(15, 8, 2), time.Minute)
	if got := h.digestPeriods("team_id = $1", team.Id); len(got) != 2 {
		t.Errorf("periods before Tuesday's change %v, want Monday's and Tuesday's", got)
	}
	clock.Set(at(15, 8, 3))
	tuesdays := weekly
	tuesdays.Weekday = api.Tuesday
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(team.Id), tuesdays), http.StatusOK)
	h.runDigestsBetween(clock, at(15, 8, 5), at(15, 12, 0), 5*time.Minute)

	want := []string{"2026-12-13 12:00 → 2026-12-14 08:00", "2026-12-14 08:00 → 2026-12-15 08:00"}
	for _, tc := range []struct {
		name, where string
		arg         any
	}{
		{"Team digest", "team_id = $1", team.Id},
		{"Blake's Organization digest", "account_id = $1", o.blake.accountID},
		{"extra addresses' Member version", "organization_id = $1 AND extra_version = 'member'", o.orgID},
		{"extra addresses' Admin version", "organization_id = $1 AND extra_version = 'admin'", o.orgID},
	} {
		if got := h.digestPeriods(tc.where, tc.arg); !slices.Equal(got, want) {
			t.Errorf("%s: periods\n got %v\nwant %v", tc.name, got, want)
		}
	}
}

// TestOrganizationDigestScheduleChangeSendsNoCatchUp: as for a Team digest
// (TestTeamDigestScheduleChangeSendsNoCatchUp), a member's Organization
// digest whose time zone changes, the extra addresses' schedule when it
// changes, and the Team digests and extra addresses' schedule when the
// Organization's time zone changes, each go out next at the first send
// time after the change, not straight away for one that has passed.
func TestOrganizationDigestScheduleChangeSendsNoCatchUp(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	at := func(d, hour, minute int) time.Time { return time.Date(2026, 12, d, hour, minute, 0, 0, time.UTC) }
	// Daily at 08:00 UTC from Sunday 6 December, 12:00.
	since := at(6, 12, 0)
	clock := &testClock{now: since}
	h.useDigestClock(clock)
	daily := api.SetTeamDigestRequest{Cadence: api.Daily, Time: "08:00", Weekday: api.Monday, MonthDay: 1}
	team := h.createTeam(o.blake, "contoso", "Daily")
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(team.Id), daily), http.StatusOK)
	h.exec(`UPDATE team_digest_settings SET enabled_at = $2 WHERE team_id = $1`, team.Id, since)
	org := api.SetOrganizationDigestRequest{Cadence: daily.Cadence, Time: daily.Time, Weekday: daily.Weekday, MonthDay: daily.MonthDay, TimeZone: "UTC"}
	wantStatus(t, h.call(o.dana, http.MethodPut, organizationDigestPath, org), http.StatusOK)
	wantStatus(t, h.addOrgExtraAddress(o.avery, "daily@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	wantStatus(t, h.call(o.avery, http.MethodPut, orgExtraSchedulePath, daily), http.StatusOK)
	h.runDigestsBetween(clock, since, at(7, 10, 0), 10*time.Minute)

	// At 10:00 on Monday 7 December, Dana's Organization digest moves to
	// Cape Verde (UTC-1), where 08:00 was 09:00 UTC, and the extra
	// addresses' to 09:00.
	capeVerde := org
	capeVerde.TimeZone = "Atlantic/Cape_Verde"
	res := h.call(o.dana, http.MethodPut, organizationDigestPath, capeVerde)
	wantStatus(t, res, http.StatusOK)
	wantNextDigest(t, "Dana's Organization digest", decode[api.OrganizationDigest](t, res).NextDigestAt, at(8, 9, 0))
	nine := daily
	nine.Time = "09:00"
	res = h.call(o.avery, http.MethodPut, orgExtraSchedulePath, nine)
	wantStatus(t, res, http.StatusOK)
	wantNextDigest(t, "The extra addresses' schedule", decode[api.OrganizationDigestExtraSchedule](t, res).NextDigestAt, at(8, 9, 0))
	h.runDigestsBetween(clock, at(7, 10, 0), at(7, 12, 0), 10*time.Minute)

	// At noon the Organization moves to Cape Verde too, where the Team
	// digest's 08:00 was 09:00 UTC, and the extra addresses' 09:00 10:00
	// UTC.
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/time-zone", api.OrganizationTimeZone{TimeZone: "Atlantic/Cape_Verde"}),
		http.StatusOK)
	wantNextDigest(t, "The Team digest", decode[api.TeamDigest](t, h.call(o.blake, http.MethodGet, teamDigestPath(team.Id), nil)).NextDigestAt,
		at(8, 9, 0))
	wantNextDigest(t, "The extra addresses' schedule",
		decode[api.OrganizationDigestExtra](t, h.call(o.avery, http.MethodGet, orgExtraPath, nil)).Schedule.NextDigestAt, at(8, 10, 0))
	h.runDigestsBetween(clock, at(7, 12, 0), at(8, 12, 0), 10*time.Minute)

	first := "2026-12-06 12:00 → 2026-12-07 08:00"
	for _, tc := range []struct {
		name, where string
		arg         any
		want        []string
	}{
		{"Team digest", "team_id = $1", team.Id, []string{first, "2026-12-07 08:00 → 2026-12-08 09:00"}},
		{"Dana's Organization digest", "account_id = $1", o.dana.accountID, []string{first, "2026-12-07 08:00 → 2026-12-08 09:00"}},
		{"extra addresses' Member version", "organization_id = $1 AND extra_version = 'member'", o.orgID,
			[]string{first, "2026-12-07 08:00 → 2026-12-08 10:00"}},
		{"extra addresses' Admin version", "organization_id = $1 AND extra_version = 'admin'", o.orgID,
			[]string{first, "2026-12-07 08:00 → 2026-12-08 10:00"}},
	} {
		if got := h.digestPeriods(tc.where, tc.arg); !slices.Equal(got, tc.want) {
			t.Errorf("%s: periods\n got %v\nwant %v", tc.name, got, tc.want)
		}
	}
}

// TestOrganizationDigestContents covers an Organization digest: it covers
// every Team's app registrations and unclaimed ones, from when the member
// opted in, goes to that member alone, and never includes another
// Organization's.
func TestOrganizationDigestContents(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	hrID, payrollID, exportID := o.hr.Id, o.payroll.Id, o.export.Id
	wantStatus(t, h.claim(o.avery, o.payroll.Id, o.ops.Id), http.StatusOK)

	// Another Organization, whose events and client secrets mustn't show.
	h.createOrg(o.avery, "Northwind", "northwind")
	var northwind uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = 'northwind'`).Scan(&northwind); err != nil {
		t.Fatal(err)
	}
	// Northwind's Entra connection has an orphaned client secret, which
	// its own Organization admins hear about and Contoso's never do.
	tailspin := azure.FakeTenants[2]
	h.registerFakeTenant(o.avery, "northwind", tailspin, "Tailspin Toys")
	h.sync(tailspin.TenantID)
	northwindOrphan := uuid.New()
	h.exec(`INSERT INTO client_secrets (app_registration_id, key_id, display_name, end_at)
		SELECT id, $3, 'Lookout: northwind-connection', now() + interval '180 days'
		FROM app_registrations WHERE organization_id = $1 AND app_id = $2`, northwind, tailspin.ClientID, northwindOrphan)
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id)
		SELECT app_registration_id, $1, key_id FROM client_secrets WHERE key_id = $2`, northwind, northwindOrphan)

	beforeKey := uuid.NewString()
	before := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: beforeKey,
	}})
	optedIn := nowMicro().Add(time.Minute)
	h.eventAt(before, optedIn.Add(-time.Second))
	sc.clock.Set(optedIn)
	tokyo, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Fatal(err)
	}
	// Dana's goes out at the same moment as Payments' Team digest.
	wantStatus(t, h.call(o.dana, http.MethodPut, "/api/v1/orgs/contoso/organization-digest", api.SetOrganizationDigestRequest{
		Cadence: api.Daily, Time: sc.sendAt.In(tokyo).Format("15:04"), Weekday: api.Monday, MonthDay: 1, TimeZone: "Asia/Tokyo",
	}), http.StatusOK)
	for _, e := range []struct {
		org uuid.UUID
		app *uuid.UUID
	}{
		{o.orgID, &hrID},      // Payments'
		{o.orgID, &payrollID}, // Operations'
		{o.orgID, &exportID},  // unclaimed
		{northwind, nil},
	} {
		id := h.recordEvent(e.org, notify.Event{Kind: notify.KindExpired, AppRegistrationID: e.app, Data: notify.UnmanagedClientSecretData{
			OrganizationName: "Contoso", AppRegistrationName: "Northwind Secret App", KeyID: uuid.NewString(), ExpiresAt: optedIn,
		}})
		h.eventAt(id, optedIn.Add(time.Second))
	}
	// Coming up: an unclaimed app registration's client secret.
	h.exec(`UPDATE client_secrets SET end_at = $2 WHERE key_id = $1`, keyOf(t, o.export, "export"), sc.sendAt.Add(6*time.Hour))
	h.deliverAll()

	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))
	sent := len(h.mail.Sent())
	// The Payments Team digest and Dana's Organization digest.
	if n := h.sendDigests(h.digests); n != 2 {
		t.Fatalf("sent %d digests, want 2", n)
	}
	if n := h.sendDigests(h.restartedDigests(sc.clock)); n != 0 {
		t.Fatalf("sent %d digests again", n)
	}
	digests := h.digestData(notify.KindOrganizationDigest)
	if len(digests) != 1 {
		t.Fatalf("%d Organization digests", len(digests))
	}
	d := digests[0]
	if d.TeamName != "" || d.TimeZone != "Asia/Tokyo" || !d.PeriodStart.Equal(optedIn) {
		t.Errorf("the Organization digest: %+v", d)
	}
	// Payments', Operations' and the unclaimed app registration's, once
	// each, and not Northwind's.
	if got := countsOf(d.Since); d.Since.Total != 3 || !mapsEqual(got, map[string]int{"Expired client secrets": 3}) {
		t.Errorf("since the last digest: total %d, counts %v", d.Since.Total, got)
	}
	// Only expiries, across Teams and none: the master list of app
	// registrations with expired client secrets, for any Team.
	if u := d.Since.ListURL; !strings.Contains(u, "hasExpiredUnmanagedClientSecrets=true") || strings.Contains(u, "teamId") {
		t.Errorf("since the last digest links to %q", u)
	}
	// The unclaimed Data Export's client secret expires before the next
	// digest: counted, and listed as needing attention.
	if countsOf(d.Upcoming)["Unmanaged client secrets expiring"] < 1 {
		t.Errorf("coming up: %v, want the unclaimed Data Export's client secret", d.Upcoming.Counts)
	}
	if got := attentionOf(d); !slices.Contains(got, "Client secret expiring: Contoso Data Export (export, unmanaged)") {
		t.Errorf("needs attention: %v", got)
	}
	msgs := h.mailSince(sent, "Daily Organization digest for Contoso")
	if got := recipients(msgs); !slices.Equal(got, []string{"dana@fabrikam.example"}) {
		t.Fatalf("the Organization digest went to %v", got)
	}
	for _, never := range []string{"Northwind", beforeKey} {
		if strings.Contains(msgs[0].Text, never) || strings.Contains(msgs[0].HTML, never) {
			t.Errorf("the Organization digest mentions %q", never)
		}
	}
	wantMentions(t, msgs[0], "Asia/Tokyo", "JST", "Contoso Data Export")
	// Avery, an Organization admin of both, hears of the connection
	// problems only of the Organization whose digest it is.
	wantStatus(t, h.sendOrganizationDigest(o.avery, api.Self), http.StatusOK)
	if got := attentionOf(h.lastDigest(notify.KindOrganizationDigest)); slices.ContainsFunc(got, func(s string) bool {
		return strings.Contains(s, "Tailspin") || strings.Contains(s, "northwind")
	}) {
		t.Errorf("Avery's Organization digest for Contoso needs attention for Northwind's connection: %v", got)
	}
	wantStatus(t, h.call(o.avery, http.MethodPost, "/api/v1/orgs/northwind/organization-digest/send", api.SendDigestRequest{To: api.Self}),
		http.StatusOK)
	if got := attentionOf(h.lastDigest(notify.KindOrganizationDigest)); !slices.Contains(got,
		"Orphaned client secret: Tailspin Toys (Entra connection, Lookout: northwind-connection, still in Entra)") {
		t.Errorf("Avery's Organization digest for Northwind needs attention for %v, want its connection's orphan", got)
	}
	// And the Team digest still counts only Payments' events, and needs
	// attention only for its app registrations.
	for _, td := range h.digestData(notify.KindTeamDigest) {
		if got := countsOf(td.Since)["Expired client secrets"]; got != 1 {
			t.Errorf("Payments' Team digest counts %d expiries, want its own", got)
		}
		for _, it := range td.Attention.Items {
			if it.Name == o.payroll.DisplayName || it.Name == o.export.DisplayName {
				t.Errorf("Payments' Team digest needs attention for %q", it.Name)
			}
		}
	}
}

// TestDigestSummarisesBusyPeriods fills a digest with more than it can
// list: it counts every event and everything coming up, and lists only
// the MaxAttentionItems that need attention most, most severe first, then
// soonest, linking to the rest.
func TestDigestSummarisesBusyPeriods(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	payments, buildID := o.payments.Id, o.build.Id
	for i := range 30 {
		id := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindExpired, AppRegistrationID: &buildID, Data: notify.UnmanagedClientSecretData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.build.DisplayName, KeyID: uuid.NewString(),
		}})
		h.eventAt(id, nowMicro().Add(time.Duration(i)*time.Second))
	}
	// 30 unmanaged client secrets of Build Pipeline expire before the next
	// digest, the first 2 hours from now.
	for i := range 30 {
		h.graph.AddClientSecret(o.contoso, o.build.ObjectId, azure.FakeCredential{
			DisplayName: fmt.Sprintf("soon-%02d", i), Lifetime: 2*time.Hour + time.Duration(i)*time.Minute,
		})
	}
	h.sync(o.contoso)
	// And the binding is Broken, the most severe of all.
	h.exec(`UPDATE rotation_bindings SET broken_at = now() WHERE id = $1`, sc.binding.Id)

	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("sent %d digests", n)
	}
	d := h.digestData(notify.KindTeamDigest)[0]
	// 30 expired, and the binding's rotation.
	if d.Since.Total != 31 || countsOf(d.Since)["Expired client secrets"] != 30 {
		t.Errorf("since the last digest: total %d, counts %v", d.Since.Total, d.Since.Counts)
	}
	if up := d.Upcoming; countsOf(up)["Unmanaged client secrets expiring"] < 30 {
		t.Errorf("coming up: total %d, counts %v", up.Total, up.Counts)
	}
	a := d.Attention
	got := attentionOf(d)
	if len(a.Items) != notify.MaxAttentionItems || a.More < 26 {
		t.Fatalf("needs attention: %d listed, %d more: %v", len(a.Items), a.More, got)
	}
	if !strings.HasPrefix(got[0], "Broken binding: Contoso HR Portal") {
		t.Errorf("the most severe isn't first: %v", got)
	}
	var soon []string
	for _, g := range got {
		if strings.Contains(g, "soon-") {
			soon = append(soon, g)
		}
	}
	for i, g := range soon {
		if !strings.Contains(g, fmt.Sprintf("soon-%02d", i)) {
			t.Errorf("what expires isn't soonest first: %v", soon)
			break
		}
	}
	if want := h.base + "/o/contoso/app-registrations?sort=nextExpiry&teamId=" + payments.String(); a.MoreURL != want ||
		a.MoreLabel != "Open the Payments Team’s app registrations" {
		t.Errorf("the rest link to %q, %q; want %q", a.MoreURL, a.MoreLabel, want)
	}
	msgs := h.mailSince(0, "Daily Team digest")
	if len(msgs) == 0 {
		t.Fatal("no digest email")
	}
	wantMentions(t, msgs[0], fmt.Sprintf("And %d more.", a.More), "Expired client secrets 30", "Open the Payments Team’s app registrations",
		"teamId="+payments.String(), "expiringWithinDays=")
	if strings.Contains(msgs[0].Text, "soon-29") {
		t.Error("the digest lists everything that expires")
	}
}

// TestDigestSizeDoesNotGrowWithEvents: a Team digest of a period with 500
// events is about the size of one with 5, since it counts them rather than
// listing them.
func TestDigestSizeDoesNotGrowWithEvents(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	hrID := o.hr.Id
	record := func(n int) {
		for range n {
			h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
				OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: uuid.NewString(),
				VaultURI: testVault, KeyVaultSecretName: "hr-portal-client-secret",
			}})
		}
	}
	size := func(n int) int {
		t.Helper()
		record(n)
		sc.clock.Set(nowMicro().Add(time.Minute))
		sent := len(h.mail.Sent())
		wantStatus(t, h.sendTeamDigest(o.blake, o.payments.Id, api.Self), http.StatusOK)
		msgs := h.mailSince(sent, "Daily Team digest for Payments")
		if len(msgs) != 1 {
			t.Fatalf("%d digests", len(msgs))
		}
		return len(msgs[0].HTML) + len(msgs[0].Text)
	}
	small := size(5)
	big := size(495)
	if d := h.lastDigest(notify.KindTeamDigest); countsOf(d.Since)["Rotations"] < 500 {
		t.Fatalf("the second digest counts %v, want at least 500 rotations", d.Since.Counts)
	}
	t.Logf("5 events: %d bytes; 500: %d bytes", small, big)
	if big > small+small/20 {
		t.Errorf("a digest of 500 events is %d bytes, more than 5%% over one of 5, %d bytes", big, small)
	}
}

// TestTeamDigestFollowsClaims releases an app registration from one Team
// and claims it for another, for real: each Team's digest lists what
// happened to it while that Team had it, and only that.
func TestTeamDigestFollowsClaims(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	// Operations' digest goes out with Payments'.
	wantStatus(t, h.call(o.dana, http.MethodPut, teamDigestPath(o.ops.Id), api.SetTeamDigestRequest{
		Cadence: api.Daily, Time: atMinute(sc.sendAt), Weekday: api.Monday, MonthDay: 1,
	}), http.StatusOK)

	// The scene rotated HR Portal for Payments. Payments releases it, and
	// Operations claims it and binds and rotates it too.
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
	wantStatus(t, h.claim(o.avery, o.hr.Id, o.ops.Id), http.StatusOK)
	// A Key Vault secret of Operations' own: Payments' still exists.
	opsVaultName := "hr-portal-operations"
	res := o.createBinding(o.dana, o.detail(o.hr.Id).AppRegistration, "hr-portal", api.CreateRotationBindingRequest{
		KeyVaultSecretName: opsVaultName,
	})
	wantStatus(t, res, http.StatusCreated)
	o.mustRotate()

	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))
	if n := h.sendDigests(h.digests); n != 2 {
		t.Fatalf("sent %d digests, want Payments' and Operations'", n)
	}
	byTeam := map[string]notify.DigestData{}
	for _, d := range h.digestData(notify.KindTeamDigest) {
		byTeam[d.TeamName] = d
	}
	for team, secret := range map[string]string{"Payments": "contoso-hr-portal-client-secret", "Operations": opsVaultName} {
		// One rotation each: its own, while it had HR Portal.
		d := byTeam[team]
		if got := countsOf(d.Since); d.Since.Total != 1 || got["Rotations"] != 1 {
			t.Errorf("%s's digest (%s): %+v", team, secret, d.Since)
		}
	}
	// Each links to its own Team's Activity.
	ops := byTeam["Operations"].Since
	if activity := h.teamActivity(o.ops.Id); ops.ListURL != activity || len(ops.Counts) != 1 ||
		ops.Counts[0].URL != activity+"&"+periodQuery(byTeam["Operations"], "rotation_binding.rotated") {
		t.Errorf("Operations' digest links to %q, %+v", ops.ListURL, ops.Counts)
	}
}

// TestDigestCatchesUpAfterMissedSendTimes stops the worker over three send
// times: when it's back, it sends one digest covering them all, with every
// event of the time it was down, and skips an event it can't read rather
// than holding up the digest.
func TestDigestCatchesUpAfterMissedSendTimes(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	x, hrID := sc.sendAt, o.hr.Id
	var keys []string
	for _, at := range []time.Duration{time.Hour, day + time.Hour, 2*day + time.Hour} {
		key := uuid.NewString()
		keys = append(keys, key)
		id := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: key,
		}})
		h.eventAt(id, x.Add(at))
	}
	// An event whose data Lookout can't read.
	h.exec(`INSERT INTO notification_events (organization_id, kind, data, app_registration_id, team_id, created_at)
		VALUES ($1, 'rotated', '{"newKeyId": 42}', $2, $3, $4)`, o.orgID, hrID, o.payments.Id, x.Add(2*time.Hour))

	sc.clock.Set(x.Add(3*day + 3*time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("sent %d digests, want one catch-up", n)
	}
	d := h.digestData(notify.KindTeamDigest)[0]
	if !d.PeriodEnd.Equal(x.Add(3*day)) || !d.NextDigestAt.Equal(x.Add(4*day)) {
		t.Errorf("period ends %s, next %s", d.PeriodEnd, d.NextDigestAt)
	}
	// Every rotation of the time it was down, and the scene's, from
	// before the first missed send time.
	if got := countsOf(d.Since)["Rotations"]; got != len(keys)+1 {
		t.Errorf("the catch-up digest counts %d rotations, want %d", got, len(keys)+1)
	}
	if d.Since.Skipped != 1 {
		t.Errorf("skipped %d events, want the one it can't read", d.Since.Skipped)
	}
	if got := h.digestRuns(o.payments.Id); len(got) != 1 {
		t.Errorf("digest periods %v, want one", got)
	}
	if !strings.Contains(h.logs.String(), "a digest leaves out a notification event it can't read") {
		t.Error("the unreadable event wasn't logged")
	}
}

// TestDigestOfOnlyUnreadableEvents: a period whose only event Lookout
// can't read still sends its digests, so the count isn't lost. Each points
// to where its recipient can see what happened: a Team digest to the
// Team's Activity, which all its Team members can open, and an
// Organization admin's Organization digest to the audit log. A member who
// isn't an Organization admin can open neither, so theirs points nowhere.
func TestDigestOfOnlyUnreadableEvents(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	// The first period has the scene's rotation; the second only the
	// unreadable event.
	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("sent %d digests, want the first Team digest", n)
	}
	for _, who := range []*browser{o.avery, o.dana} {
		wantStatus(t, h.call(who, http.MethodPut, "/api/v1/orgs/contoso/organization-digest", api.SetOrganizationDigestRequest{
			Cadence: api.Daily, Time: sc.sendAt.UTC().Format("15:04"), Weekday: api.Monday, MonthDay: 1, TimeZone: "UTC",
		}), http.StatusOK)
	}
	h.exec(`INSERT INTO notification_events (organization_id, kind, data, app_registration_id, team_id, created_at)
		VALUES ($1, 'rotated', '{"newKeyId": 42}', $2, $3, $4)`, o.orgID, o.hr.Id, o.payments.Id, sc.sendAt.Add(time.Hour))
	before := len(h.mailSince(0, ""))

	sc.clock.Set(sc.sendAt.Add(day + 3*time.Minute))
	if n := h.sendDigests(h.digests); n != 3 {
		t.Fatalf("sent %d digests, want 3: the Team digest and two Organization digests", n)
	}
	team := h.digestData(notify.KindTeamDigest)
	if len(team) != 2 || team[1].Since.Skipped != 1 || team[1].Since.Total != 0 {
		t.Fatalf("Team digests %+v, want a second with only the unreadable event", team)
	}
	activity := h.base + "/o/contoso/teams/" + o.payments.Id.String() + "?tab=activity"
	if got := team[1].Since.SkippedURL; got != activity {
		t.Errorf("the Team digest points to %q, want the Team's Activity, %q", got, activity)
	}
	var urls []string
	for _, d := range h.digestData(notify.KindOrganizationDigest) {
		urls = append(urls, d.Since.SkippedURL)
	}
	slices.Sort(urls)
	if want := []string{"", h.base + "/o/contoso/audit"}; !slices.Equal(urls, want) {
		t.Errorf("the Organization digests point to %q, want the audit log for the admin only, %q", urls, want)
	}

	msgs := h.mailSince(before, "Daily Team digest")
	if len(msgs) == 0 {
		t.Fatal("no Team digest email")
	}
	wantMentions(t, msgs[0], "Nothing to report.", "Lookout couldn’t read 1 more event, so it’s left out.", "Check the Payments Team’s Activity")
	if !strings.Contains(flatText(msgs[0].Text), activity) {
		t.Errorf("the Team digest doesn't link to the Team's Activity:\n%s", msgs[0].Text)
	}
	var averys string
	if err := h.pool.QueryRow(t.Context(), `SELECT coalesce(email, upn) FROM accounts WHERE id = $1`, o.avery.accountID).Scan(&averys); err != nil {
		t.Fatal(err)
	}
	orgDigests := h.mailSince(before, "Daily Organization digest")
	if len(orgDigests) != 2 {
		t.Fatalf("%d Organization digest emails, want 2", len(orgDigests))
	}
	for _, m := range orgDigests {
		admin := strings.EqualFold(m.To, averys)
		if got := strings.Contains(flatText(m.Text), "Check the audit log"); got != admin {
			t.Errorf("the Organization digest to %s points to the audit log: %t, want %t", m.To, got, admin)
		}
	}
}

// TestDigestNeedsAttention: Needs attention is the state as the digest is
// built, not events: a failing Rotation binding, then the same binding
// paused once its app registration is deleted in Entra. It's scoped as the
// rest of the digest is, to the Team's claimed app registrations, and
// only an Organization admin's Organization digest has the Organization's
// connection problems.
func TestDigestNeedsAttention(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	payments, ops := o.payments.Id, o.ops.Id
	secret := sc.binding.KeyVaultSecretName
	_, averyAddr := h.accountOf(o.avery)
	_, danaAddr := h.accountOf(o.dana)
	teamAttention := func(teamID uuid.UUID, b *browser) []string {
		t.Helper()
		wantStatus(t, h.sendTeamDigest(b, teamID, api.Self), http.StatusOK)
		return attentionOf(h.lastDigest(notify.KindTeamDigest))
	}

	h.exec(`UPDATE rotation_bindings SET failing_since = now() - interval '1 hour' WHERE id = $1`, sc.binding.Id)
	if got := teamAttention(payments, o.blake); !slices.Contains(got, "Rotation failing: Contoso HR Portal (Key Vault secret "+secret+")") {
		t.Errorf("Payments needs attention: %v", got)
	}
	// A row about a binding opens the app registration's page on that
	// binding: a digest lists several things, so it lands on the list.
	bindingRow := h.base + "/o/contoso/app-registrations/" + o.hr.Id.String() + "?binding=" + sc.binding.Id.String()
	wantBindingRow := func(what string) {
		t.Helper()
		for _, it := range h.lastDigest(notify.KindTeamDigest).Attention.Items {
			if it.What == what {
				if it.URL != bindingRow {
					t.Errorf("%s links to %q, want %q", what, it.URL, bindingRow)
				}
				// Each is in the danger colour, as its email's pill.
				if !it.Danger {
					t.Errorf("%s isn't in the danger colour", what)
				}
				return
			}
		}
		t.Errorf("no %s row", what)
	}
	wantBindingRow("Rotation failing")
	// Operations claims none of it.
	if got := teamAttention(ops, o.dana); slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "HR Portal") }) {
		t.Errorf("Operations needs attention for Payments' binding: %v", got)
	}
	h.exec(`UPDATE rotation_bindings SET paused_at = now() WHERE id = $1`, sc.binding.Id)
	got := teamAttention(payments, o.blake)
	if !slices.Contains(got, "Deleted in Entra: Contoso HR Portal (Key Vault secret "+secret+", paused)") ||
		slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "Rotation failing") }) {
		t.Errorf("Payments needs attention: %v, want the binding paused", got)
	}
	wantBindingRow("Deleted in Entra")

	// The Entra tenant's syncs are failing: Avery's Organization digest
	// says so first; Dana's, and the Team digest, don't.
	h.exec(`UPDATE entra_tenants SET last_sync_error = 'Entra refused the token', last_sync_error_at = now(), last_sync_problem = 'invalid_secret',
		first_sync_failure_at = now(), sync_failing_since = now() WHERE organization_id = $1`, o.orgID)
	for _, b := range []*browser{o.avery, o.dana} {
		wantStatus(t, h.call(b, http.MethodPut, organizationDigestPath, api.SetOrganizationDigestRequest{
			Cadence: api.Daily, Time: atMinute(sc.sendAt), Weekday: api.Monday, MonthDay: 1, TimeZone: "UTC",
		}), http.StatusOK)
	}
	wantStatus(t, h.sendOrganizationDigest(o.avery, api.Recipients), http.StatusOK)
	byAddress := map[string]notify.DigestData{}
	rows, err := h.pool.Query(t.Context(), `SELECT addresses[1], data FROM notification_events WHERE kind = $1`, string(notify.KindOrganizationDigest))
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var addr string
		var raw []byte
		if err := rows.Scan(&addr, &raw); err != nil {
			t.Fatal(err)
		}
		var d notify.DigestData
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		byAddress[strings.ToLower(addr)] = d
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	admin, member := byAddress[averyAddr], byAddress[danaAddr]
	if a := admin.Attention; a == nil || len(a.Items) == 0 || a.Items[0].What != "Sync failing" || a.Items[0].Detail != "Entra connection" {
		t.Errorf("Avery's Organization digest needs attention: %v", attentionOf(admin))
	} else {
		// Its row opens the Entra tenant's page, its Entra connection's.
		var tenant uuid.UUID
		if err := h.pool.QueryRow(t.Context(), `SELECT tenant_id FROM entra_tenants WHERE organization_id = $1 AND display_name = $2`,
			o.orgID, a.Items[0].Name).Scan(&tenant); err != nil {
			t.Fatal(err)
		}
		if want := h.base + "/o/contoso/entra-tenants/" + tenant.String(); a.Items[0].URL != want {
			t.Errorf("the Entra connection's row links to %s, want %s", a.Items[0].URL, want)
		}
	}
	for _, d := range []notify.DigestData{member, h.lastDigest(notify.KindTeamDigest)} {
		if slices.ContainsFunc(attentionOf(d), func(s string) bool { return strings.HasPrefix(s, "Sync failing") }) {
			t.Errorf("a digest for someone who isn't an Organization admin has the connection problem: %v", attentionOf(d))
		}
	}
	// Both have the paused binding, with its Team.
	for _, d := range []notify.DigestData{admin, member} {
		found := false
		for _, it := range d.Attention.Items {
			found = found || (it.What == "Deleted in Entra" && it.TeamName == "Payments")
		}
		if !found {
			t.Errorf("an Organization digest doesn't need attention for the paused binding: %v", attentionOf(d))
		}
	}
}

// TestScheduledDigestOfOnlyAttention: a scheduled digest with nothing to
// count is still sent while something needs attention, since a digest is
// a report and a binding that keeps failing must keep showing up; once
// nothing needs attention either, it isn't sent, though its period runs.
func TestScheduledDigestOfOnlyAttention(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	x, payments := sc.sendAt, o.payments.Id
	// Nothing coming up, nor needing attention but what the test sets.
	cur, sup := sc.binding.CurrentClientSecret.KeyId, sc.binding.SupersededClientSecrets[0].KeyId
	h.exec(`UPDATE binding_client_secrets SET end_at = $2 WHERE key_id = ANY($1)`, []uuid.UUID{cur, sup}, x.Add(300*day))
	h.exec(`UPDATE client_secrets SET end_at = $2 WHERE key_id = $1`, sc.ciKey, x.Add(300*day))

	// Day one counts the scene's rotation.
	sc.clock.Set(x.Add(3 * time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("day one: sent %d digests", n)
	}
	h.deliverAll()

	// Day two: nothing happened, but the binding is failing.
	h.exec(`UPDATE rotation_bindings SET failing_since = $2 WHERE id = $1`, sc.binding.Id, x.Add(time.Hour))
	sc.clock.Set(x.Add(day + 3*time.Minute))
	sent := len(h.mail.Sent())
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("day two: sent %d digests, want the one whose binding is failing", n)
	}
	d := h.lastDigest(notify.KindTeamDigest)
	if d.Since.Total != 0 || d.Upcoming.Total != 0 || !slices.ContainsFunc(attentionOf(d), func(s string) bool {
		return strings.HasPrefix(s, "Rotation failing: Contoso HR Portal")
	}) {
		t.Errorf("day two: since %d, coming up %d, needs attention %v", d.Since.Total, d.Upcoming.Total, attentionOf(d))
	}
	msgs := h.mailSince(sent, "Daily Team digest for Payments")
	if len(msgs) != 2 {
		t.Fatalf("day two went to %d people, want Payments' 2 members", len(msgs))
	}
	wantMentions(t, msgs[0], "Rotation failing", "Contoso HR Portal", "Nothing to report.")

	// Day three: it's fixed, and nothing else needs attention.
	h.exec(`UPDATE rotation_bindings SET failing_since = NULL WHERE id = $1`, sc.binding.Id)
	sc.clock.Set(x.Add(2*day + 3*time.Minute))
	if n := h.sendDigests(h.digests); n != 0 {
		t.Errorf("day three: sent %d digests of nothing: %v", n, attentionOf(h.lastDigest(notify.KindTeamDigest)))
	}
	if got := h.digestRuns(payments); len(got) != 3 || !strings.HasSuffix(got[1], " sent") || !strings.HasSuffix(got[2], " empty") {
		t.Errorf("digest periods: %v", got)
	}
}

// TestDigestAttentionRanksConnections: connection problems rank with the
// rest on one scale, so a Broken binding outranks a connection client
// secret that only expires soon, and expired client secrets do too; what
// doesn't fit is counted, and "And N more" points to the master list and
// to the Entra tenants page for the connection problem left out.
func TestDigestAttentionRanksConnections(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	wantStatus(t, h.call(o.avery, http.MethodPut, organizationDigestPath, api.SetOrganizationDigestRequest{
		Cadence: api.Daily, Time: atMinute(sc.sendAt), Weekday: api.Monday, MonthDay: 1, TimeZone: "UTC",
	}), http.StatusOK)
	// Six unmanaged client secrets of Build Pipeline have expired, as has
	// Payroll API's payroll-old already.
	for i := range 6 {
		h.graph.AddClientSecret(o.contoso, o.build.ObjectId, azure.FakeCredential{DisplayName: fmt.Sprintf("old-%02d", i), Lifetime: time.Hour})
	}
	h.sync(o.contoso)
	h.exec(`UPDATE client_secrets SET end_at = now() - interval '1 day' WHERE display_name LIKE 'old-%'`)
	// After the sync, which would find the binding's client secret and
	// mend it.
	h.exec(`UPDATE rotation_bindings SET broken_at = now() WHERE id = $1`, sc.binding.Id)
	// The Entra connection's client secret expires before the next digest.
	h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, end_at)
		SELECT organization_id, 'entra', tenant_id, now() + interval '20 minutes' FROM entra_tenants WHERE organization_id = $1
		ON CONFLICT (entra_tenant_id) WHERE connection = 'entra' DO UPDATE SET end_at = EXCLUDED.end_at`, o.orgID)

	wantStatus(t, h.sendOrganizationDigest(o.avery, api.Self), http.StatusOK)
	d := h.lastDigest(notify.KindOrganizationDigest)
	a, got := d.Attention, attentionOf(d)
	if len(a.Items) != notify.MaxAttentionItems {
		t.Fatalf("listed %d, want %d: %v", len(a.Items), notify.MaxAttentionItems, got)
	}
	if !strings.HasPrefix(got[0], "Broken binding: Contoso HR Portal") {
		t.Errorf("the Broken binding isn't first: %v", got)
	}
	for _, g := range got[1:] {
		if !strings.HasPrefix(g, "Client secret expired: ") {
			t.Errorf("an expired client secret doesn't follow the Broken binding: %v", got)
			break
		}
	}
	// The Broken binding's row opens the app registration's page on the
	// binding; a client secret's, the app registration's page alone.
	appURL := map[string]string{}
	for _, app := range []api.AppRegistration{o.payroll, o.hr, o.build} {
		appURL[app.DisplayName] = h.base + "/o/contoso/app-registrations/" + app.Id.String()
	}
	for i, it := range a.Items {
		want := appURL[it.Name]
		if i == 0 {
			want += "?binding=" + sc.binding.Id.String()
		}
		if it.URL != want {
			t.Errorf("%s: %s links to %q, want %q", it.What, it.Name, it.URL, want)
		}
	}
	// The rest: two expired client secrets, the connections', and
	// whatever else expires before the next digest.
	if a.More < 3 {
		t.Errorf("%d more, want at least 3", a.More)
	}
	if a.MoreURL != h.base+"/o/contoso/app-registrations?sort=nextExpiry" || a.AlsoURL != h.base+"/o/contoso/entra-tenants" {
		t.Errorf("the rest link to %q and %q", a.MoreURL, a.AlsoURL)
	}

	// Left out, a Key Vault connection's link there, the Entra connections'
	// first.
	c := h.addKeyVaultConnection(o.avery, "Vault writer", uuid.New(), uuid.New(), "writer")
	h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id, end_at)
		VALUES ($1, 'key_vault', $2, now() + interval '20 minutes')`, o.orgID, c.Id)
	wantStatus(t, h.sendOrganizationDigest(o.avery, api.Self), http.StatusOK)
	if a := h.lastDigest(notify.KindOrganizationDigest).Attention; a.AlsoURL != h.base+"/o/contoso/entra-tenants" {
		t.Errorf("with both left out, the rest link to %q", a.AlsoURL)
	}
	h.exec(`DELETE FROM connection_self_rotations WHERE connection = 'entra'`)
	wantStatus(t, h.sendOrganizationDigest(o.avery, api.Self), http.StatusOK)
	if a := h.lastDigest(notify.KindOrganizationDigest).Attention; a.AlsoURL != h.base+"/o/contoso/key-vaults/connections" ||
		a.AlsoLabel != "the Key Vault connections, for their problems" {
		t.Errorf("with only a Key Vault connection's left out, the rest link to %q (%s)", a.AlsoURL, a.AlsoLabel)
	}
	h.exec(`DELETE FROM connection_self_rotations`)
	h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, end_at)
		SELECT organization_id, 'entra', tenant_id, now() + interval '20 minutes' FROM entra_tenants WHERE organization_id = $1`, o.orgID)

	// Once the binding is repaired and the client secrets deleted, the
	// connections' client secrets are listed after the expired one, ahead
	// of other client secrets that only expire too, not as failures.
	h.exec(`UPDATE rotation_bindings SET broken_at = NULL WHERE id = $1`, sc.binding.Id)
	h.exec(`DELETE FROM client_secrets WHERE display_name LIKE 'old-%'`)
	wantStatus(t, h.sendOrganizationDigest(o.avery, api.Self), http.StatusOK)
	d = h.lastDigest(notify.KindOrganizationDigest)
	items := d.Attention.Items
	if len(items) < 2 || items[0].What != "Client secret expired" || items[1].Detail != "Entra connection" {
		t.Fatalf("needs attention: %v", attentionOf(d))
	}
	for _, it := range items[1:] {
		if it.Detail != "Entra connection" {
			break
		}
		// Its row opens its Entra tenant's page, its Entra connection's.
		var tenant uuid.UUID
		if err := h.pool.QueryRow(t.Context(), `SELECT tenant_id FROM entra_tenants WHERE organization_id = $1 AND display_name = $2`,
			o.orgID, it.Name).Scan(&tenant); err != nil {
			t.Fatal(err)
		}
		if it.What != "Client secret expiring" || it.Danger || it.URL != h.base+"/o/contoso/entra-tenants/"+tenant.String() {
			t.Errorf("a connection's client secret expiring: %+v", it)
		}
	}
}

// TestTeamDigestCountLinksOpenFilteredActivity follows a Team digest's
// Rotations count to the Team's Activity, as the page asks the API for it:
// the count's action, and exactly the digest's period. It lists that
// count's entries, the rotation in the period, and only them.
func TestTeamDigestCountLinksOpenFilteredActivity(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("sent %d digests", n)
	}
	d := h.lastDigest(notify.KindTeamDigest)
	// A rotation of the Team's after the period: the next digest's, which
	// the link's period leaves out.
	h.exec(`INSERT INTO audit_entries (organization_id, actor_account_id, acting_role, action, target_type, target_id,
			app_registration_id, team_id, entra_tenant_id, details, created_at)
		SELECT organization_id, NULL, 'system', 'rotation_binding.rotated', 'rotation_binding', $2::text,
			app_registration_id, team_id, entra_tenant_id, details, $3
		FROM audit_entries WHERE action = 'rotation_binding.rotated' AND team_id = $1 LIMIT 1`,
		o.payments.Id, uuid.NewString(), d.PeriodEnd.Add(time.Hour))
	var link string
	for _, c := range d.Since.Counts {
		if c.Label == "Rotations" {
			link = c.URL
		}
	}
	u, err := url.Parse(link)
	if err != nil || link == "" {
		t.Fatalf("the Rotations count links to %q: %v", link, err)
	}
	if u.Path != "/o/contoso/teams/"+o.payments.Id.String() || u.Query().Get("tab") != "activity" {
		t.Fatalf("the Rotations count links to %q, want the Team's Activity", link)
	}
	// The page asks for since and until as the API's from and to.
	q := u.Query()
	filters := url.Values{}
	for param, query := range map[string]string{"action": "action", "since": "from", "until": "to"} {
		if v := q.Get(param); v != "" {
			filters.Set(query, v)
		}
	}
	res := h.call(o.blake, http.MethodGet, "/api/v1/orgs/contoso/teams/"+o.payments.Id.String()+"/activity?"+filters.Encode(), nil)
	wantStatus(t, res, http.StatusOK)
	page := decode[apiAuditPage](t, res)
	if len(page.Entries) == 0 {
		t.Fatal("the filtered Activity is empty, want the period's rotation")
	}
	for _, e := range page.Entries {
		if e.Action != "rotation_binding.rotated" || e.At.Before(d.PeriodStart) || !e.At.Before(d.PeriodEnd) {
			t.Errorf("the filtered Activity lists %s at %s, outside the count", e.Action, e.At)
		}
	}
	// Without the filters, it lists more than the rotations, the one after
	// the period among them.
	res = h.call(o.blake, http.MethodGet, "/api/v1/orgs/contoso/teams/"+o.payments.Id.String()+"/activity", nil)
	wantStatus(t, res, http.StatusOK)
	all := decode[apiAuditPage](t, res)
	if len(all.Entries) <= len(page.Entries) {
		t.Errorf("the unfiltered Activity has %d entries, the filtered %d", len(all.Entries), len(page.Entries))
	}
	after := 0
	for _, e := range all.Entries {
		if e.Action == "rotation_binding.rotated" && !e.At.Before(d.PeriodEnd) {
			after++
		}
	}
	if after != 1 {
		t.Errorf("the unfiltered Activity has %d rotations after the period, want the one", after)
	}
}

// apiAuditPage is the audit log's or an Activity's page of entries, as far
// as these tests read it.
type apiAuditPage struct {
	Entries []struct {
		Action string    `json:"action"`
		At     time.Time `json:"at"`
	} `json:"entries"`
}
