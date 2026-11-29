package tenancy

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// ErrNoActivityAccess means the Team or app registration exists, but the
// acting Account may not read its Activity. The HTTP API answers 404, as
// for anything else a member can't reach.
var ErrNoActivityAccess = errors.New("may not read this Activity")

// A Team's or an app registration's Activity is the part of the
// Organization's audit log related to it. Organization admins read the
// whole audit log (OrganizationAudit); Team members read only these.

// TeamActivity returns a page of a Team's Activity that f keeps: the audit
// entries related to the Team. Its Team members and Organization admins
// can read it, under f, whatever Team f names (audit.ForTeamActivity).
// Only its Team owners and Organization admins see the entries that name
// its extra addresses (audit.TeamManagerActions), or count them
// (audit.TeamManagerDetails).
//
// It fails with ErrTeamNotFound if the Organization has no such Team, and
// ErrNoActivityAccess if the acting Account isn't on it and isn't an
// Organization admin.
func (s *Service) TeamActivity(ctx context.Context, m Membership, teamID uuid.UUID, f audit.Filter, before int64, size int32) (audit.Page, error) {
	// Every claim request of the Team's is one its Team members may see.
	return s.activity(ctx, m, f.ForTeamActivity(teamID), before, size, func(q *dbq.Queries, f *audit.Filter) error {
		team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTeamNotFound
		}
		if err != nil {
			return fmt.Errorf("read Team: %w", err)
		}
		if team.MyRole == nil && !m.IsAdmin() {
			return ErrNoActivityAccess
		}
		if !m.IsAdmin() && TeamRole(*team.MyRole) != TeamRoleOwner {
			f.Without, f.WithoutDetails = audit.TeamManagerActions, audit.TeamManagerDetails
		}
		return nil
	})
}

// AppRegistrationActivity returns a page of an app registration's Activity
// that f keeps: every audit entry related to it, over its whole history,
// including those from before the Team that claims it now claimed it.
// Team members of that Team and Organization admins can read it, so access
// follows the claim. f applies as audit.ForAppRegistrationActivity says.
// A member who isn't an Organization admin sees only the claim requests
// they would see elsewhere: those of their own Teams and their own, not
// another Team's request for the same app registration; and of a former
// Team's Rotation bindings, not which Registered vault they were on
// (audit.TeamDetails).
//
// It fails with ErrNotFound if the Organization has no such app
// registration, and ErrNoActivityAccess if the acting Account isn't on the
// Team that claims it now and isn't an Organization admin.
func (s *Service) AppRegistrationActivity(ctx context.Context, m Membership, appRegistrationID uuid.UUID, f audit.Filter, before int64, size int32) (audit.Page, error) {
	return s.activity(ctx, m, f.ForAppRegistrationActivity(appRegistrationID), before, size, func(q *dbq.Queries, f *audit.Filter) error {
		if err := canSeeAppRegistrationActivity(ctx, q, m, appRegistrationID); err != nil {
			return err
		}
		if m.IsAdmin() {
			return nil
		}
		teams, err := q.ListAccountTeamIDs(ctx, dbq.ListAccountTeamIDsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
		if err != nil {
			return fmt.Errorf("list your Teams: %w", err)
		}
		f.ClaimRequestsSeenBy = &audit.Viewer{Account: m.AccountID, Teams: teams}
		f.TeamDetailsSeenBy = f.ClaimRequestsSeenBy
		return nil
	})
}

// CanSeeAppRegistrationActivity reports whether the acting Account may
// read the app registration's Activity, so the UI can offer it. It fails
// with ErrNotFound if the Organization has no such app registration.
func (s *Service) CanSeeAppRegistrationActivity(ctx context.Context, m Membership, appRegistrationID uuid.UUID) (bool, error) {
	err := canSeeAppRegistrationActivity(ctx, s.q, m, appRegistrationID)
	if errors.Is(err, ErrNoActivityAccess) {
		return false, nil
	}
	return err == nil, err
}

func canSeeAppRegistrationActivity(ctx context.Context, q *dbq.Queries, m Membership, appRegistrationID uuid.UUID) error {
	onTeam, err := q.GetAppRegistrationActivityAccess(ctx, dbq.GetAppRegistrationActivityAccessParams{
		AccountID: m.AccountID, OrganizationID: m.OrgID, AppRegistrationID: appRegistrationID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read who may see the app registration's Activity: %w", err)
	}
	if !onTeam && !m.IsAdmin() {
		return ErrNoActivityAccess
	}
	return nil
}

// activity checks access, and narrows f to what the Account may see, then
// reads the page, in one read-only snapshot, so the page is one the
// Account could read at that moment: a claim released or a Team member
// removed meanwhile doesn't let a page through.
func (s *Service) activity(ctx context.Context, m Membership, f audit.Filter, before int64, size int32,
	check func(q *dbq.Queries, f *audit.Filter) error,
) (audit.Page, error) {
	var page audit.Page
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := check(s.q.WithTx(tx), &f); err != nil {
			return err
		}
		f.AdminDetails, f.Reader = m.IsAdmin(), m.AccountID
		var err error
		page, err = audit.ListOrganization(ctx, tx, m.OrgID, f, before, size)
		return err
	})
	if err != nil {
		return audit.Page{}, err
	}
	return page, nil
}
