package tenancy

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// LockAsAdmin locks the Organization in m against membership changes, then
// checks again, inside the caller's transaction q, that the acting Account
// is still an Organization admin. It fails with ErrForbidden if it isn't,
// and ErrNotFound if the Organization is gone. Packages that let
// Organization admins change an Organization's data call it first, as this
// package does.
func LockAsAdmin(ctx context.Context, q *dbq.Queries, m Membership) error {
	return lockAsAdmin(ctx, q, m)
}

// Actor is the audit actor for a change the member makes as Organization
// admin.
func (m Membership) Actor() audit.Actor { return m.actor() }

// MemberActor is the audit actor for a change any Organization member may
// make, in role, the Organization role the member holds now, as
// LockAsMember read it. An Organization admin is recorded as one, not as a
// plain Organization member.
func (m Membership) MemberActor(role Role) audit.Actor {
	if role == RoleAdmin {
		return audit.Account(m.AccountID, audit.RoleOrganizationAdmin)
	}
	return audit.Account(m.AccountID, audit.RoleOrganizationMember)
}

// LockAsMember locks the Organization in m against membership changes,
// including every change to its Teams, then reads the acting Account's
// Organization role again inside the caller's transaction q. It fails with
// ErrForbidden if the Account is no longer a member, and ErrNotFound if the
// Organization is gone.
func LockAsMember(ctx context.Context, q *dbq.Queries, m Membership) (Role, error) {
	return lockAsMember(ctx, q, m)
}

// TeamAccess is what the acting Account may do to a Team, as LockTeam read
// it under the Organization's lock.
type TeamAccess struct {
	a teamAccess
}

// TeamID is the Team's ID.
func (t TeamAccess) TeamID() uuid.UUID { return t.a.team.ID }

// TeamName is the Team's name.
func (t TeamAccess) TeamName() string { return t.a.team.Name }

// OrgRole is the acting Account's Organization role.
func (t TeamAccess) OrgRole() Role { return t.a.orgRole }

// TeamRole is the acting Account's role in the Team, or "" if it isn't on
// it.
func (t TeamAccess) TeamRole() TeamRole { return t.a.teamRole }

// CanManage reports whether the acting Account is a Team owner of the Team
// or an Organization admin.
func (t TeamAccess) CanManage() bool { return t.a.canManage() }

// ManagerActor is the audit actor for a change that needs a Team owner:
// the Account as Team owner if it is one, otherwise as the Organization
// admin acting as one.
func (t TeamAccess) ManagerActor() audit.Actor { return t.a.managerActor() }

// LockTeam locks the Organization in m, then reads one of its Teams and the
// acting Account's current Organization role and Team role, inside the
// caller's transaction q. It fails with ErrTeamNotFound if the
// Organization has no such Team. Packages that let Team owners change what
// their Team holds, such as its claims, call it first.
func LockTeam(ctx context.Context, q *dbq.Queries, m Membership, teamID uuid.UUID) (TeamAccess, error) {
	a, err := lockTeam(ctx, q, m, teamID)
	if err != nil {
		return TeamAccess{}, err
	}
	return TeamAccess{a: a}, nil
}

// LockTeamManager is LockTeam, failing with ErrForbidden unless the acting
// Account is one of the Team's owners or an Organization admin: for a
// change only they may make.
func LockTeamManager(ctx context.Context, q *dbq.Queries, m Membership, teamID uuid.UUID) (TeamAccess, error) {
	a, err := lockTeamToManage(ctx, q, m, teamID)
	if err != nil {
		return TeamAccess{}, err
	}
	return TeamAccess{a: a}, nil
}

// TeamReleaser lets go of everything a Team holds, inside the transaction
// that deletes it, tx, under the Organization's lock: package claims
// releases its claimed app registrations and cancels its pending claim
// requests and the pending Transfer requests from it or to it, emailing
// the other Team's Team owners. m is who's deleting the Team, as actor;
// bulkActionID, for a bulk Delete's row, the bulk action, which each audit
// entry names.
type TeamReleaser interface {
	ReleaseTeam(ctx context.Context, tx pgx.Tx, q *dbq.Queries, m Membership, actor audit.Actor, teamID uuid.UUID, bulkActionID *uuid.UUID) error
}

// Option configures a Service.
type Option func(*Service)

// WithTeamReleaser makes DeleteTeam release what each Team holds through r
// before deleting it. Without one, a Team that still claims an app
// registration can't be deleted: the database refuses.
func WithTeamReleaser(r TeamReleaser) Option {
	return func(s *Service) { s.releaser = r }
}
