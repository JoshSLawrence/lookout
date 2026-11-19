package digest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// Interval is how often the worker runs the Scheduler, so a digest goes out
// at most this long after its send time.
const Interval = 5 * time.Minute

// SettleDelay is how long after a send time the Scheduler waits before it
// closes the period. An event is timestamped when its transaction starts
// but only visible once it commits, so one that commits just after the send
// time still lands in the period it belongs to. Transactions that record
// events take well under this.
const SettleDelay = 2 * time.Minute

// RunRetention is how long digest periods are kept, except each target's
// last one, which the next period starts from.
const RunRetention = notify.RetentionPeriod

// Recorder records notification events in a transaction. *notify.Recorder
// implements it.
type Recorder interface {
	Record(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, e notify.Event) (uuid.UUID, error)
}

var _ Recorder = (*notify.Recorder)(nil)

// Scheduler sends the digests that are due.
type Scheduler struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	recorder Recorder
	baseURL  string
	log      *slog.Logger
	// Now is the clock; tests replace it.
	Now func() time.Time
}

// NewScheduler returns a Scheduler that sends digests through recorder.
// Emails link under publicBaseURL, LOOKOUT_PUBLIC_BASE_URL.
func NewScheduler(pool *pgxpool.Pool, recorder Recorder, publicBaseURL string, log *slog.Logger) *Scheduler {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Scheduler{pool: pool, q: dbq.New(pool), recorder: recorder, baseURL: publicBaseURL, log: log, Now: time.Now}
}

// target is one digest that may be due: a Team's Team digest, a member's
// Organization digest, or one version of the Organization digest for its
// extra addresses (extraVersion).
type target struct {
	orgID            uuid.UUID
	orgName, orgSlug string
	teamID           *uuid.UUID
	teamName         string
	accountID        *uuid.UUID
	address          string
	// admin is whether an Organization digest's member is an Organization
	// admin, so its links may point at the audit log, or whether it's the
	// extra addresses' Admin version.
	admin bool
	// extraVersion is the version of the Organization digest, for the
	// extra addresses that get it (notify.ExtraAddressMember or
	// notify.ExtraAddressAdmin), or empty for a Team's or a member's.
	// Each version is built once a period, for all of them.
	extraVersion      string
	settings          Settings
	timeZone          string
	periodStart       time.Time
	periodEnd, nextAt time.Time
	// describe names the digest in errors and logs.
	describe string
}

// Run sends every digest due by the Scheduler's clock that hasn't been
// sent, and returns how many it sent. A due digest with nothing to report,
// not even events it couldn't read, is recorded as run but not sent. It's safe to run concurrently and to
// repeat.
func (s *Scheduler) Run(ctx context.Context) (int, error) {
	now := s.Now()
	targets, err := s.due(ctx, now)
	if err != nil {
		return 0, err
	}
	sent := 0
	var errs []error
	for _, t := range targets {
		ok, err := s.send(ctx, t, now)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if ok {
			sent++
		}
	}
	if n, err := s.q.DeleteOldDigestRuns(ctx, now.Add(-RunRetention)); err != nil {
		errs = append(errs, fmt.Errorf("delete old digest periods: %w", err))
	} else if n > 0 {
		s.log.InfoContext(ctx, "deleted old digest periods", "periods", n)
	}
	if sent > 0 {
		s.log.InfoContext(ctx, "sent digests", "digests", sent)
	}
	return sent, errors.Join(errs...)
}

// due lists the digests that are due as of now (schedule).
func (s *Scheduler) due(ctx context.Context, now time.Time) ([]target, error) {
	var out []target
	teams, err := s.q.ListTeamDigestTargets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Team digests: %w", err)
	}
	for _, r := range teams {
		t := target{
			orgID: r.OrganizationID, orgName: r.OrganizationName, orgSlug: r.OrganizationSlug,
			teamID: &r.TeamID, teamName: r.TeamName,
			settings: settingsOf(r.Cadence, r.SendMinute, r.Weekday), timeZone: r.TimeZone, periodStart: r.PeriodStart,
			describe: "the Team digest of Team " + r.TeamID.String(),
		}
		if s.schedule(ctx, &t, now) {
			out = append(out, t)
		}
	}
	members, err := s.q.ListOrganizationDigestTargets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Organization digests: %w", err)
	}
	for _, r := range members {
		t := target{
			orgID: r.OrganizationID, orgName: r.OrganizationName, orgSlug: r.OrganizationSlug,
			accountID: &r.AccountID, address: r.Address, admin: r.Role == "admin",
			settings: settingsOf(r.Cadence, r.SendMinute, r.Weekday), timeZone: r.TimeZone, periodStart: r.PeriodStart,
			describe: "the Organization digest of Account " + r.AccountID.String(),
		}
		if s.schedule(ctx, &t, now) {
			out = append(out, t)
		}
	}
	extras, err := s.q.ListOrganizationDigestExtraTargets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the Organization digests to extra addresses: %w", err)
	}
	for _, r := range extras {
		t := extraTarget(r.OrganizationID, r.OrganizationName, r.OrganizationSlug, r.Version,
			r.Cadence, r.SendMinute, r.Weekday, r.TimeZone, r.PeriodStart)
		if s.schedule(ctx, &t, now) {
			out = append(out, t)
		}
	}
	return out, nil
}

// extraTarget is one version of the Organization digest for its extra
// addresses, as ListOrganizationDigestExtraTargets lists it. They share
// one schedule, in the Organization's time zone.
func extraTarget(orgID uuid.UUID, orgName, orgSlug, version, cadence string, minute, weekday int32, tz string,
	periodStart time.Time,
) target {
	return target{
		orgID: orgID, orgName: orgName, orgSlug: orgSlug,
		extraVersion: version, admin: version == notify.ExtraAddressAdmin,
		settings: settingsOf(cadence, minute, weekday), timeZone: tz, periodStart: periodStart,
		describe: "the " + version + " version of the Organization digest to extra addresses of Organization " + orgID.String(),
	}
}

// extraAddresses are the Organization digest's extra addresses that get t's
// version now (ListOrganizationDigestExtraRecipients).
func extraAddresses(ctx context.Context, q *dbq.Queries, t target) ([]string, error) {
	rows, err := q.ListOrganizationDigestExtraRecipients(ctx, dbq.ListOrganizationDigestExtraRecipientsParams{
		OrganizationID: t.orgID, Version: &t.extraVersion,
	})
	if err != nil {
		return nil, fmt.Errorf("list the extra addresses of %s: %w", t.describe, err)
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Address
	}
	return out, nil
}

// event is the notification event that sends t's digest, data: to the
// Team's members, the member, or the extra addresses that get its
// version (addresses).
func (t target) event(data notify.DigestData, addresses []string) notify.Event {
	switch {
	case t.teamID != nil:
		return notify.Event{Kind: notify.KindTeamDigest, TeamMembersOf: t.teamID, Data: data}
	case t.extraVersion != "":
		data.ToExtraAddresses = true
		return notify.Event{Kind: notify.KindOrganizationDigest, Addresses: addresses, Data: data}
	}
	return notify.Event{Kind: notify.KindOrganizationDigest, Addresses: []string{t.address}, Data: data}
}

// schedule sets t's period end and next send time, and reports whether
// it's due: whether its latest send time at least SettleDelay ago is after
// the start of its next period.
func (s *Scheduler) schedule(ctx context.Context, t *target, now time.Time) bool {
	loc, err := LoadTimeZone(t.timeZone)
	if err != nil {
		// The API only saves IANA names, so this is a time zone the
		// database had then and no longer has.
		s.log.WarnContext(ctx, "a digest's time zone isn't one Lookout knows, so it's scheduled in UTC: choose another time zone",
			"organization_id", t.orgID, "digest", t.describe, "time_zone", t.timeZone)
		loc, t.timeZone = time.UTC, DefaultTimeZone
	}
	sched := Schedule{Settings: t.settings, Location: loc}
	end, ok := sched.Last(now.Add(-SettleDelay))
	if !ok || !end.After(t.periodStart) {
		return false
	}
	next, ok := sched.Next(end)
	if !ok {
		return false
	}
	t.periodEnd, t.nextAt = end, next
	return true
}

// send records t's period and, unless it has nothing to report, the
// notification event that delivers it, in one transaction. It reports
// whether it sent it; not if the period has already run.
func (s *Scheduler) send(ctx context.Context, t target, now time.Time) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)

	var runID uuid.UUID
	switch {
	case t.teamID != nil:
		runID, err = q.ClaimTeamDigestRun(ctx, dbq.ClaimTeamDigestRunParams{
			OrganizationID: t.orgID, TeamID: t.teamID, PeriodStart: t.periodStart, PeriodEnd: t.periodEnd, NextAt: t.nextAt,
		})
	case t.extraVersion != "":
		runID, err = q.ClaimOrganizationDigestExtraRun(ctx, dbq.ClaimOrganizationDigestExtraRunParams{
			OrganizationID: t.orgID, ExtraVersion: &t.extraVersion, PeriodStart: t.periodStart, PeriodEnd: t.periodEnd, NextAt: t.nextAt,
		})
	default:
		runID, err = q.ClaimOrganizationDigestRun(ctx, dbq.ClaimOrganizationDigestRunParams{
			OrganizationID: t.orgID, AccountID: t.accountID, PeriodStart: t.periodStart, PeriodEnd: t.periodEnd, NextAt: t.nextAt,
		})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		// It has run already, perhaps just now on another worker.
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("record the period of %s: %w", t.describe, err)
	}

	var addresses []string
	if t.extraVersion != "" {
		// Read under the period's claim, so an address removed before it
		// gets nothing. A version no address gets has run, empty, so its
		// periods keep up with the schedule.
		if addresses, err = extraAddresses(ctx, q, t); err != nil {
			return false, err
		}
		if len(addresses) == 0 {
			if err := tx.Commit(ctx); err != nil {
				return false, fmt.Errorf("commit: %w", err)
			}
			return false, nil
		}
	}
	data, err := s.build(ctx, q, t, now)
	if err != nil {
		return false, fmt.Errorf("build %s: %w", t.describe, err)
	}
	if data.Since.Total == 0 && data.Upcoming.Total == 0 && data.Since.Skipped == 0 && !needsAttention(data) {
		// An empty digest isn't sent, but its period has run. One that
		// left out events it couldn't read is sent, so the count of them
		// isn't lost with the period, and so is one with nothing to count
		// but something that needs attention: a digest is a report, and a
		// Rotation binding that keeps failing keeps showing up.
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit: %w", err)
		}
		return false, nil
	}
	eventID, err := s.recorder.Record(ctx, tx, t.orgID, t.event(data, addresses))
	if err != nil {
		return false, err
	}
	if err := q.MarkDigestRunSent(ctx, dbq.MarkDigestRunSentParams{ID: runID, EventID: &eventID}); err != nil {
		return false, fmt.Errorf("record that %s was sent: %w", t.describe, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return true, nil
}

// builtinThresholdDays is the built-in rotation threshold, for
// Organizations that never saved their own defaults.
func builtinThresholdDays() (int32, error) {
	d := rotationpolicy.Builtin().RotationThreshold.Days
	if d < 1 || d > 3650 {
		return 0, fmt.Errorf("a built-in rotation threshold of %d days is out of range", d)
	}
	return int32(d), nil
}

// Args are the (empty) arguments of the periodic job that runs the
// Scheduler.
type Args struct{}

// Kind implements river.JobArgs.
func (Args) Kind() string { return "send_digests" }

// Worker is the River worker for Args.
type Worker struct {
	river.WorkerDefaults[Args]
	Scheduler *Scheduler
}

// Work implements river.Worker.
func (w *Worker) Work(ctx context.Context, _ *river.Job[Args]) error {
	_, err := w.Scheduler.Run(ctx)
	return err
}
