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

// The Organization digest's extra addresses. An Organization admin may add
// extra addresses to the Organization digest, for mailboxes with no
// Account, such as a distribution list (package extraaddress). A member's
// Organization digest is their own, on their own schedule; an extra
// address can't choose, so they all share one schedule, in the
// Organization's time zone, which only Organization admins see and set,
// off, daily, weekly or monthly as any digest: weekly, on Monday at 08:00,
// from when the first one is added. Each
// address gets the Member or the Admin version, which is the digest an
// Organization admin gets: it adds the problems with the Organization's
// connections, and links to the audit log.
//
// Each version is built once a period, for all the addresses that get it,
// and has its own periods in digest_runs (extra_version), so one version
// failing to send never moves the other's. Each version runs every period
// while the Organization has any extra address, even when none gets it,
// so an address that switches version later doesn't get a digest
// covering from before.

// ExtraSchedule is the schedule the Organization digest's extra addresses
// share.
type ExtraSchedule struct {
	Settings
	// TimeZone is the Organization's, which the schedule is in.
	TimeZone string
	// NextAt is when the next digest to them is due, unless the schedule
	// is off or there are no extra addresses.
	NextAt *time.Time
}

// ExtraSchedule returns the schedule the Organization digest's extra
// addresses share. Only Organization admins can read it: anyone else gets
// tenancy.ErrForbidden.
func (s *Service) ExtraSchedule(ctx context.Context, m tenancy.Membership) (ExtraSchedule, error) {
	if !m.IsAdmin() {
		return ExtraSchedule{}, tenancy.ErrForbidden
	}
	return s.extraSchedule(ctx, s.q, m.OrgID)
}

func (s *Service) extraSchedule(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) (ExtraSchedule, error) {
	row, err := q.GetOrganizationDigestExtraSchedule(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExtraSchedule{}, tenancy.ErrNotFound
	}
	if err != nil {
		return ExtraSchedule{}, fmt.Errorf("read the extra addresses' schedule: %w", err)
	}
	n, err := q.CountOrganizationDigestExtraAddresses(ctx, orgID)
	if err != nil {
		return ExtraSchedule{}, fmt.Errorf("count the Organization digest's extra addresses: %w", err)
	}
	out := ExtraSchedule{Settings: settingsOf(row.Cadence, row.SendMinute, row.Weekday, row.MonthDay), TimeZone: row.TimeZone}
	if n > 0 {
		out.NextAt = s.nextAt(out.Settings, row.TimeZone)
	}
	return out, nil
}

// SetExtraSchedule changes the schedule the Organization digest's extra
// addresses share. Only Organization admins can. Settings that aren't
// valid fail with ErrInvalidSettings. Turning it on, from off, starts its
// next periods now, and a change that moves its send times takes effect
// from the first send time after it, as for a Team digest. A change is
// audited; saving the same again records nothing.
func (s *Service) SetExtraSchedule(ctx context.Context, m tenancy.Membership, st Settings) (ExtraSchedule, error) {
	if !m.IsAdmin() {
		return ExtraSchedule{}, tenancy.ErrForbidden
	}
	if err := st.Validate(); err != nil {
		return ExtraSchedule{}, err
	}
	var out ExtraSchedule
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		row, err := q.GetOrganizationDigestExtraSchedule(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("read the extra addresses' schedule: %w", err)
		}
		old := settingsOf(row.Cadence, row.SendMinute, row.Weekday, row.MonthDay)
		if old != st || !row.Saved {
			now := s.Now()
			enabledAt := row.EnabledAt
			if !row.Saved || (old.Cadence == CadenceOff && st.Cadence != CadenceOff) {
				enabledAt = now
			}
			var changedAt *time.Time
			if !old.sameSendTimes(st) {
				changedAt = &now
			}
			minute, weekday, monthDay, err := settingsRow(st)
			if err != nil {
				return err
			}
			if err := q.UpsertOrganizationDigestExtraSchedule(ctx, dbq.UpsertOrganizationDigestExtraScheduleParams{
				OrganizationID: m.OrgID, Cadence: string(st.Cadence), SendMinute: minute, Weekday: weekday, MonthDay: monthDay,
				EnabledAt: enabledAt, UpdatedBy: &m.AccountID, ScheduleChangedAt: changedAt,
			}); err != nil {
				return fmt.Errorf("save the extra addresses' schedule: %w", err)
			}
		}
		if old != st {
			if err := audit.Record(ctx, q, audit.Entry{
				Organization: &m.OrgID,
				Actor:        m.Actor(),
				Action:       audit.OrganizationDigestExtraScheduleChanged,
				TargetType:   audit.TargetOrganization,
				TargetID:     m.OrgID.String(),
				Details:      map[string]any{"from": old, "to": st},
			}); err != nil {
				return err
			}
		}
		out, err = s.extraSchedule(ctx, q, m.OrgID)
		return err
	})
	if err != nil {
		return ExtraSchedule{}, err
	}
	return out, nil
}

// extraRecipients are the Organization digest's extra addresses that get
// it now, by version: those in the Organization's Allowed domains, while
// their schedule is on (ListOrganizationDigestExtraRecipients).
func extraRecipients(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) (map[string][]string, int, error) {
	rows, err := q.ListOrganizationDigestExtraRecipients(ctx, dbq.ListOrganizationDigestExtraRecipientsParams{OrganizationID: orgID})
	if err != nil {
		return nil, 0, fmt.Errorf("list the Organization digest's extra addresses: %w", err)
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.Version] = append(out[r.Version], r.Address)
	}
	return out, len(rows), nil
}

// extraVersions are the versions of the Organization digest an extra
// address gets, in the order they're sent.
var extraVersions = []string{notify.ExtraAddressMember, notify.ExtraAddressAdmin}
