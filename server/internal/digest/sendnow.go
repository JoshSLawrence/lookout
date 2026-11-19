package digest

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Sending a digest now. Someone may send a digest on demand rather than
// wait for its schedule: to everyone the scheduled one goes to (its
// recipients), or only to themselves. A Team digest's Team owners and
// Organization admins may send it either way; any Organization member may
// send the Organization digest to themselves, and Organization admins to
// everyone who receives it, each their own.
//
// It says what the next scheduled digest would say if it were due now:
// what happened from the start of the scheduled digest's next period until
// now, and what's due before its next send time. It's built as the
// scheduled one is (Scheduler.build), but it records no period, so the
// next scheduled digest still goes out on time and covers its whole
// period. A digest whose schedule is off says so, names no cadence, and
// lists what's due in the next week rather than before a next digest; it
// covers at most the week since its time of day and weekday last came
// round. It's sent even when it has nothing to report, and its footer says
// who sent it on demand (notify.DigestOnDemand).
//
// Each send is audited, and the audit log is also its rate limit: each
// Account may send SendsPerAccount digests in an Organization per
// SendWindow, and anyone together SendsToRecipients of one digest to all
// its recipients.

// Audience is who a digest sent on demand goes to.
type Audience string

// Audiences.
const (
	// ToRecipients is everyone the scheduled digest goes to.
	ToRecipients Audience = notify.DigestToRecipients
	// ToSelf is only the person sending it.
	ToSelf Audience = notify.DigestToSelf
)

// The rate limit of sending digests on demand.
const (
	SendWindow = time.Hour
	// SendsPerAccount is how many digests an Account may send on demand
	// in an Organization per SendWindow, of any digest, to anyone.
	SendsPerAccount = 10
	// SendsToRecipients is how many times one digest may be sent on
	// demand to all its recipients per SendWindow, by anyone.
	SendsToRecipients = 3
)

// Errors from sending a digest on demand.
var (
	// ErrInvalidAudience means an audience that isn't one.
	ErrInvalidAudience = errors.New("invalid audience")
	// ErrNoAddress means the Account sending a digest to itself has no
	// email address or UPN to send it to.
	ErrNoAddress = errors.New("your Account has no email address")
	// ErrNoRecipients means the digest has no one to send it to.
	ErrNoRecipients = errors.New("the digest has no recipients")
)

// SendRateLimitedError means the Account, or everyone together for one
// digest's recipients (PerDigest), has sent as many digests on demand as
// the rate limit allows. Another may be sent after RetryAfter.
type SendRateLimitedError struct {
	RetryAfter time.Duration
	PerDigest  bool
}

func (e *SendRateLimitedError) Error() string {
	if e.PerDigest {
		return fmt.Sprintf("the digest was sent to its recipients %d times in %s", SendsToRecipients, SendWindow)
	}
	return fmt.Sprintf("more than %d digests sent in %s", SendsPerAccount, SendWindow)
}

// Sent is what sending a digest on demand did: who it went to, and how
// many people that is.
type Sent struct {
	To         Audience
	Recipients int
}

// sendActions are the audit actions of sending digests on demand, which
// SendsPerAccount counts together.
var sendActions = []string{string(audit.TeamDigestSent), string(audit.OrganizationDigestSent)}

// checkSendBudget fails with *SendRateLimitedError if m's Account has sent
// SendsPerAccount digests in the Organization in the last SendWindow, or,
// sending to recipients, the digest (action on target) has been sent to
// its recipients SendsToRecipients times. The caller holds the
// Organization's lock.
func checkSendBudget(ctx context.Context, q *dbq.Queries, m tenancy.Membership, to Audience, action audit.Action, targetType, targetID string) error {
	recent, err := q.GetRecentDigestSends(ctx, dbq.GetRecentDigestSendsParams{
		OrganizationID: m.OrgID, AccountID: m.AccountID, Actions: sendActions, WindowSecs: int32(SendWindow / time.Second),
		Action: string(action), TargetType: targetType, TargetID: targetID,
	})
	if err != nil {
		return fmt.Errorf("count the digests sent recently: %w", err)
	}
	if recent.ByAccount >= SendsPerAccount {
		return &SendRateLimitedError{RetryAfter: time.Duration(recent.AccountRetryAfterSeconds) * time.Second}
	}
	if to == ToRecipients && recent.ToRecipients >= SendsToRecipients {
		return &SendRateLimitedError{RetryAfter: time.Duration(recent.DigestRetryAfterSeconds) * time.Second, PerDigest: true}
	}
	return nil
}

// onDemand sets t's period as if it were due now: from the start of its
// next scheduled period until now, with what's due before its next send
// time.
//
// A send time that has passed but whose digest the worker hasn't sent
// yet (it waits SettleDelay, then runs every Interval) doesn't end the
// window: that pending digest's own "coming up" runs to the send time
// after it, which is Next(now) too, so this says what it will.
//
// A digest whose schedule is off has no next send time, so it says what's
// due in the next notify.OffScheduleHorizon, and keeps its cadence off so
// the email names none. Its period starts no earlier than the last time
// its time of day and weekday came round, as if it were weekly, the
// default, so it covers about a week.
func (s *Scheduler) onDemand(ctx context.Context, t *target, now time.Time) {
	loc, err := LoadTimeZone(t.timeZone)
	if err != nil {
		s.log.WarnContext(ctx, "a digest's time zone isn't one Lookout knows, so it's sent in UTC: choose another time zone",
			"organization_id", t.orgID, "digest", t.describe, "time_zone", t.timeZone)
		loc, t.timeZone = time.UTC, DefaultTimeZone
	}
	off := t.settings.Cadence == CadenceOff
	if off {
		weekly := t.settings
		weekly.Cadence = CadenceWeekly
		if last, ok := (Schedule{Settings: weekly, Location: loc}).Last(now); ok && last.After(t.periodStart) {
			t.periodStart = last
		}
	}
	if t.periodStart.After(now) {
		t.periodStart = now
	}
	t.periodEnd = now
	next, ok := Schedule{Settings: t.settings, Location: loc}.Next(now)
	if off || !ok {
		next = now.Add(notify.OffScheduleHorizon)
	}
	t.nextAt = next
}

// sendNow builds t's digest as of now and records the notification event
// that sends it, in q's transaction, to the Team's members, t.address (to)
// or, for the extra addresses' version, addresses, saying that sentBy sent
// it on demand, as sentAs (notify.DigestOnDemand).
func (s *Scheduler) sendNow(ctx context.Context, tx pgx.Tx, q *dbq.Queries, t target, now time.Time, to Audience, sentBy, sentAs string,
	addresses []string,
) error {
	s.onDemand(ctx, &t, now)
	data, err := s.build(ctx, q, t, now)
	if err != nil {
		return fmt.Errorf("build %s: %w", t.describe, err)
	}
	data.OnDemand = &notify.DigestOnDemand{SentBy: sentBy, SentAs: sentAs, To: string(to)}
	e := t.event(data, addresses)
	if t.teamID != nil && to == ToSelf {
		e = notify.Event{Kind: notify.KindTeamDigest, Addresses: []string{t.address}, Data: data}
	}
	if _, err := s.recorder.Record(ctx, tx, t.orgID, e); err != nil {
		return fmt.Errorf("send %s: %w", t.describe, err)
	}
	return nil
}

// address is where Lookout emails the Account, failing with ErrNoAddress
// if it has nowhere.
func address(ctx context.Context, q *dbq.Queries, accountID uuid.UUID) (string, error) {
	addr, err := q.GetAccountAddress(ctx, accountID)
	if err != nil {
		return "", fmt.Errorf("read your email address: %w", err)
	}
	if addr == nil || *addr == "" {
		return "", ErrNoAddress
	}
	return *addr, nil
}

// SendTeamDigest sends a Team's Team digest now, to its Team members or
// only to the sender, sentBy, the Account in m. Only the Team's Team
// owners and Organization admins can. It's audited, and rate-limited
// (*SendRateLimitedError).
func (s *Service) SendTeamDigest(ctx context.Context, m tenancy.Membership, teamID uuid.UUID, to Audience, sentBy string) (Sent, error) {
	if to != ToRecipients && to != ToSelf {
		return Sent{}, ErrInvalidAudience
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Sent{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)

	access, err := tenancy.LockTeam(ctx, q, m, teamID)
	if err != nil {
		return Sent{}, err
	}
	if !access.CanManage() {
		return Sent{}, tenancy.ErrForbidden
	}
	if err := checkSendBudget(ctx, q, m, to, audit.TeamDigestSent, audit.TargetTeam, teamID.String()); err != nil {
		return Sent{}, err
	}
	row, err := q.GetTeamDigestTarget(ctx, dbq.GetTeamDigestTargetParams{OrganizationID: m.OrgID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Sent{}, tenancy.ErrTeamNotFound
	}
	if err != nil {
		return Sent{}, fmt.Errorf("read the Team digest: %w", err)
	}
	t := target{
		orgID: row.OrganizationID, orgName: row.OrganizationName, orgSlug: row.OrganizationSlug,
		teamID: &row.TeamID, teamName: row.TeamName,
		settings: settingsOf(row.Cadence, row.SendMinute, row.Weekday), timeZone: row.TimeZone, periodStart: row.PeriodStart,
		describe: "the Team digest of Team " + row.TeamID.String(),
	}
	out := Sent{To: to, Recipients: 1}
	members, extra := 1, 0
	if to == ToSelf {
		if t.address, err = address(ctx, q, m.AccountID); err != nil {
			return Sent{}, err
		}
	} else {
		n, err := q.CountTeamDigestRecipients(ctx, dbq.CountTeamDigestRecipientsParams{OrganizationID: m.OrgID, TeamID: teamID})
		if err != nil {
			return Sent{}, fmt.Errorf("count the Team digest's recipients: %w", err)
		}
		// Only Team owners and Organization admins send it to everyone,
		// and they see its extra addresses.
		var total int
		_, members, extra, total = recipients(n, true)
		if total == 0 {
			return Sent{}, ErrNoRecipients
		}
		out.Recipients = total
	}
	// An extra address's footer names the sender by this role alone.
	sentAs := notify.SentAsTeamOwner
	if access.TeamRole() != tenancy.TeamRoleOwner {
		sentAs = notify.SentAsOrganizationAdmin
	}
	if err := s.sender.sendNow(ctx, tx, q, t, s.Now(), to, sentBy, sentAs, nil); err != nil {
		return Sent{}, err
	}
	if err := audit.Record(ctx, q, audit.Entry{
		Organization: &m.OrgID,
		Actor:        access.ManagerActor(),
		Action:       audit.TeamDigestSent,
		TargetType:   audit.TargetTeam,
		TargetID:     teamID.String(),
		Related:      audit.ForTeam(teamID),
		// Team members see the entry, but not how many extra addresses
		// it went to (audit.TeamManagerDetails).
		Details: map[string]any{"team": access.TeamName(), "to": to, "recipients": members, "extraAddresses": extra},
	}); err != nil {
		return Sent{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Sent{}, fmt.Errorf("commit: %w", err)
	}
	return out, nil
}

// SendOrganizationDigest sends the Organization digest now: to the sender
// alone, the Account in m, whether or not they receive it, which any
// Organization member can; or to everyone who receives it, which only
// Organization admins can: each member their own, as it would be due for
// them now, and each extra address the version it gets, for their shared
// schedule's period. sentBy is the sender's name. It's audited, and
// rate-limited (*SendRateLimitedError).
func (s *Service) SendOrganizationDigest(ctx context.Context, m tenancy.Membership, to Audience, sentBy string) (Sent, error) {
	if to != ToRecipients && to != ToSelf {
		return Sent{}, ErrInvalidAudience
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Sent{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)

	role, err := tenancy.LockAsMember(ctx, q, m)
	if err != nil {
		return Sent{}, err
	}
	actor := m.MemberActor(role)
	if to == ToRecipients {
		if role != tenancy.RoleAdmin {
			return Sent{}, tenancy.ErrForbidden
		}
		actor = m.Actor()
	}
	if err := checkSendBudget(ctx, q, m, to, audit.OrganizationDigestSent, audit.TargetOrganization, m.OrgID.String()); err != nil {
		return Sent{}, err
	}
	var targets []target
	var extras map[string][]string
	extraCount := 0
	if to == ToSelf {
		r, err := q.GetOrganizationDigestTarget(ctx, dbq.GetOrganizationDigestTargetParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
		if errors.Is(err, pgx.ErrNoRows) {
			return Sent{}, tenancy.ErrForbidden
		}
		if err != nil {
			return Sent{}, fmt.Errorf("read your Organization digest: %w", err)
		}
		if r.Address == nil || *r.Address == "" {
			return Sent{}, ErrNoAddress
		}
		targets = append(targets, organizationTarget(r.OrganizationID, r.AccountID, r.OrganizationName, r.OrganizationSlug,
			*r.Address, r.Role, r.Cadence, r.SendMinute, r.Weekday, r.TimeZone, r.PeriodStart))
	} else {
		rows, err := q.ListOrganizationDigestRecipients(ctx, m.OrgID)
		if err != nil {
			return Sent{}, fmt.Errorf("list the Organization digest's recipients: %w", err)
		}
		for _, r := range rows {
			targets = append(targets, organizationTarget(r.OrganizationID, r.AccountID, r.OrganizationName, r.OrganizationSlug,
				r.Address, r.Role, r.Cadence, r.SendMinute, r.Weekday, r.TimeZone, r.PeriodStart))
		}
		if extras, extraCount, err = extraRecipients(ctx, q, m.OrgID); err != nil {
			return Sent{}, err
		}
		if len(targets)+extraCount == 0 {
			return Sent{}, ErrNoRecipients
		}
	}
	now := s.Now()
	// The sender's role, as for a Team digest: an Organization admin's,
	// or none for a member sending it to themselves.
	sentAs := ""
	if role == tenancy.RoleAdmin {
		sentAs = notify.SentAsOrganizationAdmin
	}
	for _, t := range targets {
		if err := s.sender.sendNow(ctx, tx, q, t, now, to, sentBy, sentAs, nil); err != nil {
			return Sent{}, err
		}
	}
	for _, v := range extraVersions {
		if len(extras[v]) == 0 {
			continue
		}
		r, err := q.GetOrganizationDigestExtraTarget(ctx, dbq.GetOrganizationDigestExtraTargetParams{OrganizationID: m.OrgID, Version: v})
		if err != nil {
			return Sent{}, fmt.Errorf("read the extra addresses' Organization digest: %w", err)
		}
		t := extraTarget(r.OrganizationID, r.OrganizationName, r.OrganizationSlug, v, r.Cadence, r.SendMinute, r.Weekday, r.TimeZone, r.PeriodStart)
		if err := s.sender.sendNow(ctx, tx, q, t, now, to, sentBy, sentAs, extras[v]); err != nil {
			return Sent{}, err
		}
	}
	out := Sent{To: to, Recipients: len(targets) + extraCount}
	details := map[string]any{"to": to, "recipients": len(targets)}
	if to == ToRecipients {
		details["extraAddresses"] = extraCount
	}
	if err := audit.Record(ctx, q, audit.Entry{
		Organization: &m.OrgID,
		Actor:        actor,
		Action:       audit.OrganizationDigestSent,
		TargetType:   audit.TargetOrganization,
		TargetID:     m.OrgID.String(),
		Details:      details,
	}); err != nil {
		return Sent{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Sent{}, fmt.Errorf("commit: %w", err)
	}
	return out, nil
}

// organizationTarget is a member's Organization digest, as
// ListOrganizationDigestTargets lists it.
func organizationTarget(orgID, accountID uuid.UUID, orgName, orgSlug, addr, role, cadence string,
	minute, weekday int32, tz string, periodStart time.Time,
) target {
	return target{
		orgID: orgID, orgName: orgName, orgSlug: orgSlug,
		accountID: &accountID, address: addr, admin: role == string(tenancy.RoleAdmin),
		settings: settingsOf(cadence, minute, weekday), timeZone: tz, periodStart: periodStart,
		describe: "the Organization digest of Account " + accountID.String(),
	}
}
