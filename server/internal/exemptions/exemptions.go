// Package exemptions records Exemptions (#339, GLOSSARY): a Team's
// decision, with a required reason, that Lookout won't manage one client
// secret, or any client secret of a whole app registration that no
// Rotation binding has, including those added later. An exempt client
// secret stops counting as unmanaged, so its app registration can read
// Managed or Exempt rather than Partially managed (entra.ManagementOf).
//
//   - Who: Team owners of the Team that claims the app registration, and
//     Organization admins (D4), as for Rotation bindings and releases. It
//     doesn't depend on whether Lookout can write to the app registration:
//     exempting matters most where it can't.
//   - What: only a claimed app registration (D8), never a connection's, and
//     on a client secret only an unmanaged one: one that no Rotation binding
//     tracks, as current, superseded or pending, and that isn't orphaned,
//     since nothing holds an orphan's value.
//   - When it ends: when someone removes it; when the app registration is
//     released (D9, EndAll), which its claim's foreign key would do anyway;
//     when a Rotation binding starts from the client secret or is repaired
//     with it (EndForBinding); and with the client secret, when it leaves
//     Entra. There's no review or expiry date (D5).
//
// Every change locks the Organization (tenancy.LockTeam) and the app
// registration, checks the Account's role and the app registration's
// state again inside its transaction, and is audited there.
package exemptions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/expiredcleanup"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// MaxReasonLength is the longest a reason may be, in characters.
const MaxReasonLength = 500

// Errors. tenancy.ErrNotFound and tenancy.ErrForbidden mean what they mean
// there.
var (
	// ErrNotClaimed means no Team claims the app registration, or not the
	// one the caller saw.
	ErrNotClaimed = errors.New("the app registration isn't claimed")
	// ErrConnectionApp means it's a connection's app registration, whose
	// client secret Lookout keeps for itself.
	ErrConnectionApp = errors.New("connection app registrations can't be exempt")
	// ErrClientSecretManaged means a Rotation binding tracks the client
	// secret, as current, superseded or pending, or it's superseded.
	ErrClientSecretManaged = errors.New("the client secret is managed")
	// ErrClientSecretOrphaned means the client secret is orphaned.
	ErrClientSecretOrphaned = errors.New("the client secret is orphaned")
	// ErrInvalidReason means the reason is empty, too long, or isn't text.
	ErrInvalidReason = errors.New("invalid reason")
	// ErrNotExempt means there's no such exemption to remove.
	ErrNotExempt = errors.New("there's no such exemption")
)

// Target is what an exemption is on: an app registration, or one of its
// client secrets by Lookout's ID.
type Target struct {
	AppRegistrationID uuid.UUID
	ClientSecretID    *uuid.UUID
}

// Settings are what a person sets on an exemption.
type Settings struct {
	Reason string
	// ExpiryWarnings is whether Lookout still warns before the client
	// secret expires, and once it has.
	ExpiryWarnings bool
}

// Service sets and removes exemptions.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
	log  *slog.Logger
}

// New returns a Service.
func New(pool *pgxpool.Pool, log *slog.Logger) *Service {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{pool: pool, q: dbq.New(pool), log: log}
}

// CleanReason trims a reason and checks it.
func CleanReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	switch {
	case !utf8.ValidString(reason), strings.ContainsRune(reason, 0):
		return "", fmt.Errorf("%w: it isn't valid UTF-8 text", ErrInvalidReason)
	case reason == "":
		return "", fmt.Errorf("%w: it's empty", ErrInvalidReason)
	case utf8.RuneCountInString(reason) > MaxReasonLength:
		return "", fmt.Errorf("%w: it's longer than %d characters", ErrInvalidReason, MaxReasonLength)
	}
	return reason, nil
}

// CanExempt reports whether the member may set and remove the exemptions
// on one of the Organization's app registrations and its client secrets:
// whether a Team claims it, it isn't a connection's, and the member is a
// Team owner of that Team or an Organization admin.
func (s *Service) CanExempt(ctx context.Context, m tenancy.Membership, appRegistrationID uuid.UUID) (bool, error) {
	t, err := s.q.GetExemptionTarget(ctx, dbq.GetExemptionTargetParams{OrganizationID: m.OrgID, AppRegistrationID: appRegistrationID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the app registration: %w", err)
	}
	if t.TeamID == nil || isConnection(t) {
		return false, nil
	}
	if m.IsAdmin() {
		return true, nil
	}
	team, err := s.q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: *t.TeamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the claiming Team: %w", err)
	}
	return team.MyRole != nil && tenancy.TeamRole(*team.MyRole) == tenancy.TeamRoleOwner, nil
}

// EditorName is the display name of the Account that set an exemption.
func (s *Service) EditorName(ctx context.Context, accountID uuid.UUID) (string, error) {
	name, err := s.q.GetEditorName(ctx, accountID)
	if err != nil {
		return "", fmt.Errorf("read who set the exemption: %w", err)
	}
	return name, nil
}

// Set exempts the target, or changes its exemption's settings. It reports
// whether it created the exemption. Saving the settings it has changes
// nothing, and audits nothing.
func (s *Service) Set(ctx context.Context, m tenancy.Membership, t Target, set Settings) (dbq.Exemption, bool, error) {
	reason, err := CleanReason(set.Reason)
	if err != nil {
		return dbq.Exemption{}, false, err
	}
	set.Reason = reason
	var saved dbq.Exemption
	created := false
	err = s.change(ctx, m, t, true, func(q *dbq.Queries, c change) error {
		old, err := q.GetExemptionForUpdate(ctx, dbq.GetExemptionForUpdateParams{
			OrganizationID: m.OrgID, AppRegistrationID: t.AppRegistrationID, KeyID: c.target.KeyID,
		})
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read the exemption: %w", err)
		}
		if exists && old.Reason == set.Reason && old.ExpiryWarnings == set.ExpiryWarnings {
			saved = old
			return nil
		}
		d := c.details()
		action := audit.ExemptionSet
		if exists {
			action = audit.ExemptionChanged
			saved, err = q.UpdateExemption(ctx, dbq.UpdateExemptionParams{
				ID: old.ID, Reason: set.Reason, ExpiryWarnings: set.ExpiryWarnings, AccountID: &m.AccountID,
			})
			d["from"] = settingsDetails(old.Reason, old.ExpiryWarnings)
			d["to"] = settingsDetails(set.Reason, set.ExpiryWarnings)
		} else {
			// Exempt, it's no Expired client secret to clean up (D16), and
			// an exemption on the app registration covers all of them.
			if err := expiredcleanup.Yield(ctx, q, t.AppRegistrationID, c.target.KeyID); err != nil {
				return err
			}
			created = true
			saved, err = q.InsertExemption(ctx, dbq.InsertExemptionParams{
				OrganizationID: m.OrgID, AppRegistrationID: t.AppRegistrationID, KeyID: c.target.KeyID, TeamID: *c.target.TeamID,
				Reason: set.Reason, ExpiryWarnings: set.ExpiryWarnings, AccountID: &m.AccountID,
			})
			d["reason"], d["expiryWarnings"] = set.Reason, set.ExpiryWarnings
		}
		if err != nil {
			return fmt.Errorf("save the exemption: %w", err)
		}
		return c.record(ctx, q, action, d)
	})
	if err != nil {
		return dbq.Exemption{}, false, err
	}
	s.log.InfoContext(ctx, "set an exemption", "organization_id", m.OrgID, "app_registration_id", t.AppRegistrationID,
		"client_secret_id", t.ClientSecretID, "created", created)
	return saved, created, nil
}

// Remove removes the target's own exemption: ErrNotExempt if it has none.
// A client secret whose exemption is its app registration's has none of
// its own.
func (s *Service) Remove(ctx context.Context, m tenancy.Membership, t Target) error {
	err := s.change(ctx, m, t, false, func(q *dbq.Queries, c change) error {
		old, err := q.GetExemptionForUpdate(ctx, dbq.GetExemptionForUpdateParams{
			OrganizationID: m.OrgID, AppRegistrationID: t.AppRegistrationID, KeyID: c.target.KeyID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotExempt
		}
		if err != nil {
			return fmt.Errorf("read the exemption: %w", err)
		}
		if _, err := q.DeleteExemption(ctx, old.ID); err != nil {
			return fmt.Errorf("remove the exemption: %w", err)
		}
		d := c.details()
		d["reason"], d["expiryWarnings"] = old.Reason, old.ExpiryWarnings
		return c.record(ctx, q, audit.ExemptionRemoved, d)
	})
	if err != nil {
		return err
	}
	s.log.InfoContext(ctx, "removed an exemption", "organization_id", m.OrgID, "app_registration_id", t.AppRegistrationID,
		"client_secret_id", t.ClientSecretID)
	return nil
}

// change is what an exemption's change is on, read under the locks, and
// who makes it.
type change struct {
	orgID  uuid.UUID
	t      Target
	target dbq.GetExemptionTargetRow
	actor  audit.Actor
}

// details are the app registration, its Team, and the client secret, in
// an entry's details.
func (c change) details() map[string]any {
	d := map[string]any{
		"appRegistrationId": c.target.ID.String(),
		"appRegistration":   c.target.DisplayName,
		"entraTenantId":     c.target.EntraTenantID.String(),
		"teamId":            c.target.TeamID.String(),
		"scope":             "app_registration",
	}
	if c.target.TeamName != nil {
		d["team"] = *c.target.TeamName
	}
	if c.t.ClientSecretID != nil {
		d["scope"] = "client_secret"
		d["clientSecretId"] = c.t.ClientSecretID.String()
		d["clientSecretKeyId"] = c.target.KeyID.String()
		if c.target.ClientSecretName != nil {
			d["clientSecret"] = *c.target.ClientSecretName
		}
	}
	return d
}

func (c change) record(ctx context.Context, q *dbq.Queries, action audit.Action, d map[string]any) error {
	e := audit.Entry{
		Organization: &c.orgID, Actor: c.actor, Action: action,
		TargetType: audit.TargetAppRegistration, TargetID: c.target.ID.String(),
		Related: audit.ForAppRegistration(c.target.ID, c.target.EntraTenantID, c.target.TeamID), Details: d,
	}
	if c.t.ClientSecretID != nil {
		e.TargetType, e.TargetID = audit.TargetClientSecret, c.t.ClientSecretID.String()
	}
	return audit.Record(ctx, q, e)
}

func settingsDetails(reason string, expiryWarnings bool) map[string]any {
	return map[string]any{"reason": reason, "expiryWarnings": expiryWarnings}
}

// change runs fn in a transaction, once it has locked the Organization and
// the app registration and checked that the Account manages the Team that
// claims it, which still does. setting says whether fn exempts: only an
// unmanaged client secret may be, but any may have its own exemption
// removed.
func (s *Service) change(ctx context.Context, m tenancy.Membership, t Target, setting bool, fn func(q *dbq.Queries, c change) error) error {
	// Read first, without locks, for the Team to lock.
	first, err := s.target(ctx, s.q, m, t)
	if err != nil {
		return err
	}
	if err := eligible(first, t, false); err != nil {
		return err
	}
	return s.inTx(ctx, func(q *dbq.Queries) error {
		access, err := tenancy.LockTeam(ctx, q, m, *first.TeamID)
		if errors.Is(err, tenancy.ErrTeamNotFound) {
			// Deleted meanwhile, releasing its claims.
			return ErrNotClaimed
		}
		if err != nil {
			return err
		}
		if !access.CanManage() {
			return tenancy.ErrForbidden
		}
		if _, err := q.LockAppRegistrationForClaim(ctx, dbq.LockAppRegistrationForClaimParams{OrganizationID: m.OrgID, ID: t.AppRegistrationID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return tenancy.ErrNotFound
			}
			return fmt.Errorf("lock the app registration: %w", err)
		}
		target, err := s.target(ctx, q, m, t)
		if err != nil {
			return err
		}
		if target.TeamID == nil || *target.TeamID != *first.TeamID {
			// Released, and maybe claimed again, meanwhile.
			return ErrNotClaimed
		}
		if err := eligible(target, t, setting); err != nil {
			return err
		}
		return fn(q, change{orgID: m.OrgID, t: t, target: target, actor: access.ManagerActor()})
	})
}

func (s *Service) target(ctx context.Context, q *dbq.Queries, m tenancy.Membership, t Target) (dbq.GetExemptionTargetRow, error) {
	row, err := q.GetExemptionTarget(ctx, dbq.GetExemptionTargetParams{
		OrganizationID: m.OrgID, AppRegistrationID: t.AppRegistrationID, ClientSecretID: t.ClientSecretID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.GetExemptionTargetRow{}, tenancy.ErrNotFound
	}
	if err != nil {
		return dbq.GetExemptionTargetRow{}, fmt.Errorf("read what the exemption is on: %w", err)
	}
	return row, nil
}

// eligible fails unless the target may have an exemption: a claimed app
// registration that isn't a connection's and, when setting one on a
// client secret, an unmanaged client secret.
func eligible(row dbq.GetExemptionTargetRow, t Target, setting bool) error {
	switch {
	case isConnection(row):
		return ErrConnectionApp
	case row.TeamID == nil:
		return ErrNotClaimed
	case !setting || t.ClientSecretID == nil:
		return nil
	case (row.Managed != nil && *row.Managed) || (row.Superseded != nil && *row.Superseded):
		return ErrClientSecretManaged
	case row.Orphaned != nil && *row.Orphaned:
		return ErrClientSecretOrphaned
	}
	return nil
}

func isConnection(row dbq.GetExemptionTargetRow) bool {
	return row.IsEntraConnection || row.IsMailConnection || row.IsKeyVaultConnection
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

// EndAll ends every exemption on an app registration and its client
// secrets, under the caller's locks, as releasing it does (D9), and
// returns them as its audit entry lists them, in details.exemptionsEnded.
func EndAll(ctx context.Context, q *dbq.Queries, orgID, appRegistrationID uuid.UUID) ([]map[string]any, error) {
	rows, err := q.DeleteExemptionsOfApp(ctx, dbq.DeleteExemptionsOfAppParams{OrganizationID: orgID, AppRegistrationID: appRegistrationID})
	if err != nil {
		return nil, fmt.Errorf("end the app registration's exemptions: %w", err)
	}
	out := make([]map[string]any, len(rows))
	for i, r := range rows {
		d := settingsDetails(r.Reason, r.ExpiryWarnings)
		d["scope"] = "app_registration"
		if r.KeyID != nil {
			d["scope"], d["clientSecretKeyId"] = "client_secret", r.KeyID.String()
			if r.ClientSecretName != nil {
				d["clientSecret"] = *r.ClientSecretName
			}
		}
		out[i] = d
	}
	return out, nil
}

// EndForBinding ends a client secret's own exemption, under the caller's
// locks, as a Rotation binding that starts from it, or is repaired with
// it, does: a binding manages it from now on. It returns what the
// binding's audit entry records of it, in details.exemptionEnded, or nil
// if it had none. Its app registration's exemption, if any, stays, for
// the client secrets no binding has.
func EndForBinding(ctx context.Context, q *dbq.Queries, orgID, appRegistrationID, keyID uuid.UUID) (map[string]any, error) {
	rows, err := q.DeleteClientSecretExemption(ctx, dbq.DeleteClientSecretExemptionParams{
		OrganizationID: orgID, AppRegistrationID: appRegistrationID, KeyID: &keyID,
	})
	if err != nil {
		return nil, fmt.Errorf("end the client secret's exemption: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return settingsDetails(rows[0].Reason, rows[0].ExpiryWarnings), nil
}
