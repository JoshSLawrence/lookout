// Package digest sends Digests: scheduled summary emails, separate from
// Subscriptions and complete rather than deduplicated against the emails
// people were already sent about the same events.
//
//   - A Team digest covers one Team's claimed app registrations and goes to
//     the Team's members who haven't opted out of it. Team owners, and Organization admins, set it off,
//     daily, weekly or monthly, at a time of day (and weekday, or day of
//     the month) in the Organization's time zone. The default is weekly, on
//     Monday at 08:00. A monthly digest whose day a month doesn't have goes
//     out on that month's last day.
//   - An Organization digest covers the whole Organization. It's off until
//     an Organization member opts in, with their own cadence, time and IANA
//     time zone, and goes to that member alone. Organization admins may add
//     extra addresses to it, which share one schedule and each get the
//     Member or the Admin version (extra.go).
//
// A digest summarises, so it's the same size however busy the period was.
// "Needs attention" comes first: what needs someone now, as the state is
// when the digest is built rather than as events: Broken, failing and
// paused Rotation bindings, unmanaged client secrets that have expired or
// expire by the next digest, orphaned client secrets still in Entra
// (left there under Report only, or that Lookout couldn't delete under
// Delete), and, in an Organization admin's Organization digest,
// problems with its connections. It lists notify.MaxAttentionItems, most
// severe first, then soonest, and links to the rest; or says nothing
// does. "Since the last digest" counts the period's rotations, cleanups,
// rotation failures, client secrets that expired, Broken bindings, app
// registrations deleted in Entra, and orphaned client secrets found and
// left in Entra or deleted from it, from the recorded notification events,
// once each however many events there were about the same thing. Each
// count links to where they're listed: the Team's Activity in a Team
// digest, or the audit log in an Organization admin's Organization digest,
// filtered to the count's action and exactly the period (since and until,
// in UTC), and otherwise the master list, filtered as near as it can be. "Coming up before the next digest" counts
// the scheduled rotations (a current client secret crossing its rotation
// threshold), cleanups (a superseded client secret expiring) and expiries
// of unmanaged client secrets due before the next digest, each linking to
// the master list filtered to match. A scheduled digest with nothing in
// either count section and nothing that needs attention isn't sent, unless
// it left out events it couldn't read: then it's sent to say so. One with
// nothing to count but something that needs attention is sent, so what
// stays wrong keeps showing up.
//
// Periods. A digest is due at each send time of its Schedule. Its period
// runs from the end of its last period, or from when it was enabled if
// that's later, to the send time, so the first digest after a digest is
// turned on covers from then, not all history, and a worker that was down
// over several send times sends one digest covering them all rather than
// skipping any events, unless the digest's schedule changed meanwhile and
// the change didn't keep that send time: then that digest waits for the
// next send time. A change to when a digest
// goes out (its cadence, time of day, weekday, day of the month or time
// zone, the Organization's for a Team digest and the extra addresses)
// moves its send times only from then: it's next due at its first send
// time after the change, never straight away for one that had already
// passed, and that period still starts where the last one ended, so it
// covers the time in between (Scheduler.schedule). A send time the old and
// new schedules share still sends its digest, once (scheduleChangedAt),
// but not after a change to the Organization's time zone. The Scheduler records each period in digest_runs,
// in the same transaction as the notification event that delivers it, and
// the table's unique key on target and period refuses a second, from a
// later run, a restarted worker or a concurrent one alike. Changes of
// clocks are safe: see Schedule. A period closes only SettleDelay after its
// send time, so an event whose transaction commits just after it still
// lands in it.
//
// Team digests are scoped to a Team by each event's team_id: the Team that
// claimed the app registration when the event was recorded. So an app
// registration released and claimed by another Team counts for each Team
// while it had it. Events are identified, deduplicated and linked by their
// app_registration_id. An event a digest can't read is logged and left
// out, rather than holding up every digest after it; the digest counts it,
// and points those who can open it to where they can see what happened:
// the Team's Activity for a Team digest, the audit log for an Organization
// admin's Organization digest.
//
// A digest can also be sent on demand, mid-period, without moving its
// schedule: see sendnow.go.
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

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// DefaultTimeZone is an Organization's time zone until an Organization
// admin changes it.
const DefaultTimeZone = "UTC"

// Service reads and changes digest settings and the Organization's time
// zone, and sends digests on demand, for the HTTP API.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
	log  *slog.Logger
	// sender builds and sends digests on demand, as the Scheduler builds
	// scheduled ones.
	sender *Scheduler
	// Now is the clock; tests replace it.
	Now func() time.Time
}

// New returns a Service that sends digests on demand through recorder.
// Emails link under publicBaseURL, LOOKOUT_PUBLIC_BASE_URL.
func New(pool *pgxpool.Pool, recorder Recorder, publicBaseURL string, log *slog.Logger) *Service {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{
		pool: pool, q: dbq.New(pool), log: log, Now: time.Now,
		sender: NewScheduler(pool, recorder, publicBaseURL, log),
	}
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(s.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// TimeZone returns the Organization's time zone. Any Organization member
// can read it.
func (s *Service) TimeZone(ctx context.Context, m tenancy.Membership) (string, error) {
	tz, err := s.q.GetOrganizationTimeZone(ctx, m.OrgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", tenancy.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read the Organization's time zone: %w", err)
	}
	return tz, nil
}

// SetTimeZone changes the Organization's time zone to the IANA time zone
// called name, failing with ErrInvalidTimeZone if it isn't one. Only
// Organization admins can. The digests in it, Team digests and the extra
// addresses' Organization digest, go out at their time of day in the new
// one from their first send time after the change (Scheduler.schedule). A
// change is audited; saving the same one again records nothing.
func (s *Service) SetTimeZone(ctx context.Context, m tenancy.Membership, name string) (string, error) {
	if !m.IsAdmin() {
		return "", tenancy.ErrForbidden
	}
	if _, err := LoadTimeZone(name); err != nil {
		return "", err
	}
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		old, err := q.GetOrganizationTimeZone(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("read the Organization's time zone: %w", err)
		}
		if old == name {
			return nil
		}
		changedAt := s.Now()
		if err := q.SetOrganizationTimeZone(ctx, dbq.SetOrganizationTimeZoneParams{
			OrganizationID: m.OrgID, TimeZone: name, ChangedAt: &changedAt,
		}); err != nil {
			return fmt.Errorf("save the Organization's time zone: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.OrganizationTimeZoneChanged,
			TargetType:   audit.TargetOrganization,
			TargetID:     m.OrgID.String(),
			Details:      map[string]any{"from": old, "to": name},
		})
	})
	if err != nil {
		return "", err
	}
	return name, nil
}

// TeamDigest is a Team's Team digest settings, as an Organization member
// sees them.
type TeamDigest struct {
	Settings
	// TimeZone is the Organization's, which the digest is scheduled in.
	TimeZone string
	// NextAt is when the next digest is due, unless it's off.
	NextAt *time.Time
	// CanManage is whether the member can change them, and send the
	// digest on demand to all its recipients: a Team owner of the Team or
	// an Organization admin.
	CanManage bool
	// CanSendToSelf is whether the member can send it on demand to
	// themselves: any Team member of the Team, and anyone who CanManage.
	CanSendToSelf bool
	// SendsToRecipientsLeft, for someone who CanManage, is how many more
	// times they may send it on demand to all its recipients this
	// SendWindow (sendsToRecipientsLeft). It's nil for anyone else.
	SendsToRecipientsLeft *int
	// Recipients is how many recipients it goes to: MembersReceiving and,
	// for a Team owner or Organization admin, ExtraAddresses.
	Recipients int
	// Members counts the Team's members Lookout can email: those with an
	// email address or UPN.
	Members int
	// MembersReceiving counts those of them who haven't opted out of it
	// (package optout).
	MembersReceiving int
	// ExtraAddresses counts the Team's extra addresses that get it (package
	// extraaddress), which only its Team owners and Organization admins
	// see: for anyone else it's 0, and Recipients leaves them out.
	ExtraAddresses int

	counts dbq.CountTeamDigestRecipientsRow
}

// recipients is who the Team digest goes to, as the Deliverer resolves
// them, counting extra addresses only for someone who can see them.
func recipients(n dbq.CountTeamDigestRecipientsRow, canManage bool) (members, membersReceiving, extra, total int) {
	members, membersReceiving = int(n.Members), int(n.MembersReceiving)
	if canManage {
		extra = int(n.ExtraAddresses)
	}
	return members, membersReceiving, extra, membersReceiving + extra
}

// withRecipients sets d's counts from what it counted, and whether the reader can
// manage the Team, which decides whether it counts extra addresses.
func (d *TeamDigest) withRecipients(canManage bool) {
	d.CanManage = canManage
	d.Members, d.MembersReceiving, d.ExtraAddresses, d.Recipients = recipients(d.counts, canManage)
}

// TeamDigest returns one of the Organization's Teams' Team digest
// settings, or tenancy.ErrTeamNotFound. Any Organization member can read
// them.
func (s *Service) TeamDigest(ctx context.Context, m tenancy.Membership, teamID uuid.UUID) (TeamDigest, error) {
	team, err := s.q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return TeamDigest{}, tenancy.ErrTeamNotFound
	}
	if err != nil {
		return TeamDigest{}, fmt.Errorf("read Team: %w", err)
	}
	d, err := s.teamDigest(ctx, s.q, m.OrgID, teamID)
	if err != nil {
		return TeamDigest{}, err
	}
	canManage := m.IsAdmin() || (team.MyRole != nil && tenancy.TeamRole(*team.MyRole) == tenancy.TeamRoleOwner)
	d.withRecipients(canManage)
	d.CanSendToSelf = canManage || team.MyRole != nil
	if err := d.withSendsLeft(ctx, s.q, m, teamID); err != nil {
		return TeamDigest{}, err
	}
	return d, nil
}

// withSendsLeft sets SendsToRecipientsLeft, for someone who can manage the
// Team.
func (d *TeamDigest) withSendsLeft(ctx context.Context, q *dbq.Queries, m tenancy.Membership, teamID uuid.UUID) error {
	if !d.CanManage {
		return nil
	}
	left, err := sendsToRecipientsLeft(ctx, q, m, audit.TeamDigestSent, audit.TargetTeam, teamID.String())
	if err != nil {
		return err
	}
	d.SendsToRecipientsLeft = &left
	return nil
}

func (s *Service) teamDigest(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID) (TeamDigest, error) {
	row, err := q.GetTeamDigestSettings(ctx, dbq.GetTeamDigestSettingsParams{OrganizationID: orgID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return TeamDigest{}, tenancy.ErrTeamNotFound
	}
	if err != nil {
		return TeamDigest{}, fmt.Errorf("read the Team digest settings: %w", err)
	}
	tz, err := q.GetOrganizationTimeZone(ctx, orgID)
	if err != nil {
		return TeamDigest{}, fmt.Errorf("read the Organization's time zone: %w", err)
	}
	n, err := q.CountTeamDigestRecipients(ctx, dbq.CountTeamDigestRecipientsParams{OrganizationID: orgID, TeamID: teamID})
	if err != nil {
		return TeamDigest{}, fmt.Errorf("count the Team digest's recipients: %w", err)
	}
	d := TeamDigest{Settings: settingsOf(row.Cadence, row.SendMinute, row.Weekday, row.MonthDay), TimeZone: tz, counts: n}
	d.NextAt = s.nextAt(d.Settings, tz)
	return d, nil
}

// nextAt is when a digest with these settings is next due after now, or
// nil if it's off or its time zone can't be loaded.
func (s *Service) nextAt(st Settings, tz string) *time.Time {
	loc, err := LoadTimeZone(tz)
	if err != nil {
		return nil
	}
	next, ok := Schedule{Settings: st, Location: loc}.Next(s.Now())
	if !ok {
		return nil
	}
	return &next
}

// SetTeamDigest changes a Team's Team digest settings. Only the Team's
// Team owners and Organization admins can. Settings that aren't valid fail
// with ErrInvalidSettings. Turning the digest on, from off, starts its next
// period now, so its first digest doesn't cover what happened while it was
// off. A change that moves its send times takes effect from the first send
// time after it: one that has passed already doesn't send a digest now,
// unless the old and new settings share it (scheduleChangedAt). A change
// is audited, with the old and new settings; saving the same ones again
// records nothing.
func (s *Service) SetTeamDigest(ctx context.Context, m tenancy.Membership, teamID uuid.UUID, st Settings) (TeamDigest, error) {
	if err := st.Validate(); err != nil {
		return TeamDigest{}, err
	}
	var out TeamDigest
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		access, err := tenancy.LockTeamManager(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		row, err := q.GetTeamDigestSettings(ctx, dbq.GetTeamDigestSettingsParams{OrganizationID: m.OrgID, TeamID: teamID})
		if err != nil {
			return fmt.Errorf("read the Team digest settings: %w", err)
		}
		old := settingsOf(row.Cadence, row.SendMinute, row.Weekday, row.MonthDay)
		if old != st || !row.Saved {
			now := s.Now()
			enabledAt := row.EnabledAt
			if old.Cadence == CadenceOff && st.Cadence != CadenceOff {
				enabledAt = now
			}
			params, err := upsertTeam(m.OrgID, teamID, st, enabledAt, m.AccountID)
			if err != nil {
				return err
			}
			tz, err := q.GetOrganizationTimeZone(ctx, m.OrgID)
			if err != nil {
				return fmt.Errorf("read the Organization's time zone: %w", err)
			}
			params.ScheduleChangedAt = scheduleChangedAt(old, tz, st, tz, now)
			if err := q.UpsertTeamDigestSettings(ctx, params); err != nil {
				return fmt.Errorf("save the Team digest settings: %w", err)
			}
		}
		if old != st {
			if err := audit.Record(ctx, q, audit.Entry{
				Organization: &m.OrgID,
				Actor:        access.ManagerActor(),
				Action:       audit.TeamDigestChanged,
				TargetType:   audit.TargetTeam,
				TargetID:     teamID.String(),
				Related:      audit.ForTeam(teamID),
				Details:      map[string]any{"team": access.TeamName(), "from": old, "to": st},
			}); err != nil {
				return err
			}
		}
		if out, err = s.teamDigest(ctx, q, m.OrgID, teamID); err != nil {
			return err
		}
		out.withRecipients(true)
		out.CanSendToSelf = true
		return out.withSendsLeft(ctx, q, m, teamID)
	})
	if err != nil {
		return TeamDigest{}, err
	}
	return out, nil
}

func upsertTeam(orgID, teamID uuid.UUID, st Settings, enabledAt time.Time, by uuid.UUID) (dbq.UpsertTeamDigestSettingsParams, error) {
	minute, weekday, monthDay, err := settingsRow(st)
	if err != nil {
		return dbq.UpsertTeamDigestSettingsParams{}, err
	}
	return dbq.UpsertTeamDigestSettingsParams{
		TeamID: teamID, OrganizationID: orgID, Cadence: string(st.Cadence), SendMinute: minute, Weekday: weekday, MonthDay: monthDay,
		EnabledAt: enabledAt, UpdatedBy: &by,
	}, nil
}

// OrganizationDigest is an Organization member's own Organization digest
// settings.
type OrganizationDigest struct {
	Settings
	// TimeZone is the member's own choice. Until they opt in, it's the
	// Organization's.
	TimeZone string
	// NextAt is when the next digest is due, unless it's off.
	NextAt *time.Time
	// Recipients, for an Organization admin, who can send the digest on
	// demand to all of them, is how many recipients receive it: the
	// members who opted in, and ExtraAddresses. It's nil for anyone else.
	Recipients *int
	// ExtraAddresses, for an Organization admin only, is how many of its
	// extra addresses get it: those in the Organization's Allowed
	// domains, while their schedule is on.
	ExtraAddresses *int
	// SendsToRecipientsLeft, for an Organization admin only, is how many
	// more times they may send it on demand to all its recipients this
	// SendWindow (sendsToRecipientsLeft).
	SendsToRecipientsLeft *int
}

// OrganizationDigest returns the member's own Organization digest
// settings. Until they opt in, it's off.
func (s *Service) OrganizationDigest(ctx context.Context, m tenancy.Membership) (OrganizationDigest, error) {
	return s.organizationDigest(ctx, s.q, m)
}

func (s *Service) organizationDigest(ctx context.Context, q *dbq.Queries, m tenancy.Membership) (OrganizationDigest, error) {
	d, err := s.ownOrganizationDigest(ctx, q, m)
	if err != nil || !m.IsAdmin() {
		return d, err
	}
	n, err := q.CountOrganizationDigestRecipients(ctx, m.OrgID)
	if err != nil {
		return OrganizationDigest{}, fmt.Errorf("count the Organization digest's recipients: %w", err)
	}
	_, extra, err := extraRecipients(ctx, q, m.OrgID)
	if err != nil {
		return OrganizationDigest{}, err
	}
	left, err := sendsToRecipientsLeft(ctx, q, m, audit.OrganizationDigestSent, audit.TargetOrganization, m.OrgID.String())
	if err != nil {
		return OrganizationDigest{}, err
	}
	recipients := int(n) + extra
	d.Recipients, d.ExtraAddresses, d.SendsToRecipientsLeft = &recipients, &extra, &left
	return d, nil
}

func (s *Service) ownOrganizationDigest(ctx context.Context, q *dbq.Queries, m tenancy.Membership) (OrganizationDigest, error) {
	row, err := q.GetOrganizationDigestSettings(ctx, dbq.GetOrganizationDigestSettingsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if errors.Is(err, pgx.ErrNoRows) {
		tz, err := q.GetOrganizationTimeZone(ctx, m.OrgID)
		if errors.Is(err, pgx.ErrNoRows) {
			return OrganizationDigest{}, tenancy.ErrNotFound
		}
		if err != nil {
			return OrganizationDigest{}, fmt.Errorf("read the Organization's time zone: %w", err)
		}
		st := DefaultTeamSettings
		st.Cadence = CadenceOff
		return OrganizationDigest{Settings: st, TimeZone: tz}, nil
	}
	if err != nil {
		return OrganizationDigest{}, fmt.Errorf("read your Organization digest settings: %w", err)
	}
	st := settingsOf(row.Cadence, row.SendMinute, row.Weekday, row.MonthDay)
	return OrganizationDigest{Settings: st, TimeZone: row.TimeZone, NextAt: s.nextAt(st, row.TimeZone)}, nil
}

// organizationDigestAudit is how the audit log records Organization digest
// settings.
type organizationDigestAudit struct {
	Settings
	TimeZone string `json:"timeZone"`
}

// SetOrganizationDigest changes the member's own Organization digest
// settings, opting in or out. Any Organization member can, for themselves
// only. Settings that aren't valid fail with ErrInvalidSettings, and a time
// zone that isn't an IANA one with ErrInvalidTimeZone. Turning the digest
// on, from off, starts its next period now. A change that moves its send
// times, its time zone included, takes effect from the first send time
// after it, as for a Team digest. A change is audited; saving the same
// settings again records nothing.
func (s *Service) SetOrganizationDigest(ctx context.Context, m tenancy.Membership, st Settings, tz string) (OrganizationDigest, error) {
	if err := st.Validate(); err != nil {
		return OrganizationDigest{}, err
	}
	if _, err := LoadTimeZone(tz); err != nil {
		return OrganizationDigest{}, err
	}
	var out OrganizationDigest
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		role, err := tenancy.LockAsMember(ctx, q, m)
		if err != nil {
			return err
		}
		var from *organizationDigestAudit
		now := s.Now()
		enabledAt := now
		row, err := q.GetOrganizationDigestSettings(ctx, dbq.GetOrganizationDigestSettingsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return fmt.Errorf("read your Organization digest settings: %w", err)
		default:
			old := organizationDigestAudit{Settings: settingsOf(row.Cadence, row.SendMinute, row.Weekday, row.MonthDay), TimeZone: row.TimeZone}
			from = &old
			if old.Cadence != CadenceOff {
				enabledAt = row.EnabledAt
			}
		}
		to := organizationDigestAudit{Settings: st, TimeZone: tz}
		if from != nil && *from == to {
			out, err = s.organizationDigest(ctx, q, m)
			return err
		}
		if from == nil && st.Cadence == CadenceOff {
			// Opting out without having opted in changes nothing.
			out, err = s.organizationDigest(ctx, q, m)
			return err
		}
		minute, weekday, monthDay, err := settingsRow(st)
		if err != nil {
			return err
		}
		changedAt := &now
		if from != nil {
			changedAt = scheduleChangedAt(from.Settings, from.TimeZone, st, tz, now)
		}
		if err := q.UpsertOrganizationDigestSettings(ctx, dbq.UpsertOrganizationDigestSettingsParams{
			OrganizationID: m.OrgID, AccountID: m.AccountID, Cadence: string(st.Cadence), SendMinute: minute, Weekday: weekday, MonthDay: monthDay,
			TimeZone: tz, EnabledAt: enabledAt, ScheduleChangedAt: changedAt,
		}); err != nil {
			return fmt.Errorf("save your Organization digest settings: %w", err)
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.MemberActor(role),
			Action:       audit.OrganizationDigestChanged,
			TargetType:   audit.TargetAccount,
			TargetID:     m.AccountID.String(),
			Details:      map[string]any{"from": from, "to": to},
		}); err != nil {
			return err
		}
		out, err = s.organizationDigest(ctx, q, m)
		return err
	})
	if err != nil {
		return OrganizationDigest{}, err
	}
	return out, nil
}

// settingsOf is a settings row's Settings.
func settingsOf(cadence string, minute, weekday, monthDay int32) Settings {
	return Settings{Cadence: Cadence(cadence), Minute: int(minute), Weekday: time.Weekday(weekday), MonthDay: int(monthDay)}
}

// settingsRow is st's time of day, weekday and day of the month as the
// database stores them. Validate keeps them in range; this guards against
// a caller that skipped it.
func settingsRow(st Settings) (minute, weekday, monthDay int32, err error) {
	m, w, md := st.Minute, int(st.Weekday), st.MonthDay
	if err := st.Validate(); err != nil || m < 0 || m >= 24*60 || w < 0 || w > 6 || md < 1 || md > 31 {
		return 0, 0, 0, ErrInvalidSettings
	}
	return int32(m), int32(w), int32(md), nil
}
