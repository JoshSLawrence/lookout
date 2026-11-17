package tenancy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// CreateOrganization creates an Organization. Only Platform operators can.
// The operator becomes its first Organization admin and, if they have no
// Default Organization yet, it becomes theirs.
func (s *Service) CreateOrganization(ctx context.Context, operatorID uuid.UUID, name, slug string) (dbq.Organization, error) {
	if err := s.requireOperator(ctx, operatorID); err != nil {
		return dbq.Organization{}, err
	}
	name, err := cleanName(name)
	if err != nil {
		return dbq.Organization{}, err
	}
	if !ValidSlug(slug) {
		return dbq.Organization{}, ErrInvalidSlug
	}

	var org dbq.Organization
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		var err error
		org, err = q.CreateOrganization(ctx, dbq.CreateOrganizationParams{Slug: slug, Name: name, CreatedBy: operatorID})
		if isUniqueViolation(err, "organizations_slug_key") {
			return ErrSlugTaken
		}
		if err != nil {
			return fmt.Errorf("create Organization: %w", err)
		}
		if _, err := q.AddMember(ctx, dbq.AddMemberParams{OrganizationID: org.ID, AccountID: operatorID, Role: string(RoleAdmin)}); err != nil {
			return fmt.Errorf("make the Platform operator the first Organization admin: %w", err)
		}
		if err := q.SetDefaultOrganizationIfUnset(ctx, dbq.SetDefaultOrganizationIfUnsetParams{ID: operatorID, OrganizationID: org.ID}); err != nil {
			return fmt.Errorf("set the Default Organization: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &org.ID,
			Actor:        audit.Account(operatorID, audit.RolePlatformOperator),
			Action:       audit.OrganizationCreated,
			TargetType:   audit.TargetOrganization,
			TargetID:     org.ID.String(),
			Details:      map[string]any{"name": org.Name, "slug": org.Slug},
		})
	})
	if err != nil {
		return dbq.Organization{}, err
	}
	return org, nil
}

// ListOrganizations lists every Organization, for the Platform operator
// console. It returns nothing from inside them.
func (s *Service) ListOrganizations(ctx context.Context, operatorID uuid.UUID) ([]dbq.ListOrganizationsRow, error) {
	if err := s.requireOperator(ctx, operatorID); err != nil {
		return nil, err
	}
	rows, err := s.q.ListOrganizations(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Organizations: %w", err)
	}
	return rows, nil
}

// Members lists the Organization's members: the member directory, which
// only Organization admins see (ADR-0012). Other members use SearchMembers.
func (s *Service) Members(ctx context.Context, m Membership) ([]dbq.ListMembersRow, error) {
	if !m.IsAdmin() {
		return nil, ErrForbidden
	}
	rows, err := s.q.ListMembers(ctx, m.OrgID)
	if err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	return rows, nil
}

// Member search limits.
const (
	MinMemberSearchLength = 2
	MaxMemberSearchLength = 100
	MaxMemberSearchLimit  = 20
)

// ErrInvalidMemberSearch means a member search's query, not counting spaces
// at either end, is shorter than MinMemberSearchLength or longer than
// MaxMemberSearchLength characters, or its limit isn't between 1 and
// MaxMemberSearchLimit.
var ErrInvalidMemberSearch = errors.New("invalid member search")

// SearchMembers finds the Organization's members whose display name, email
// or username contains query, ignoring case: at most limit of them, and only
// who they are. Any member may, to pick people such as for a Team, without
// seeing the member directory (ADR-0012).
func (s *Service) SearchMembers(ctx context.Context, m Membership, query string, limit int) ([]dbq.SearchMembersRow, error) {
	query = strings.TrimSpace(query)
	if n := utf8.RuneCountInString(query); n < MinMemberSearchLength || n > MaxMemberSearchLength ||
		limit < 1 || limit > MaxMemberSearchLimit {
		return nil, ErrInvalidMemberSearch
	}
	rows, err := s.q.SearchMembers(ctx, dbq.SearchMembersParams{OrganizationID: m.OrgID, Query: query, MaxResults: int32(limit)})
	if err != nil {
		return nil, fmt.Errorf("search members: %w", err)
	}
	return rows, nil
}

// SetMemberRole promotes or demotes a member. Only Organization admins can,
// and the Organization must keep at least one Organization admin.
func (s *Service) SetMemberRole(ctx context.Context, m Membership, accountID uuid.UUID, role Role) (dbq.GetMemberRow, error) {
	if !m.IsAdmin() {
		return dbq.GetMemberRow{}, ErrForbidden
	}
	if !role.Valid() {
		return dbq.GetMemberRow{}, fmt.Errorf("unknown role %q", role)
	}
	var member dbq.GetMemberRow
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		target, err := s.lockedMember(ctx, q, m, accountID)
		if err != nil {
			return err
		}
		member = target
		if Role(target.Role) == role {
			return nil
		}
		if Role(target.Role) == RoleAdmin {
			if err := lastAdminCheck(ctx, q, m.OrgID); err != nil {
				return err
			}
		}
		if _, err := q.SetMemberRole(ctx, dbq.SetMemberRoleParams{OrganizationID: m.OrgID, AccountID: accountID, Role: string(role)}); err != nil {
			return fmt.Errorf("set member role: %w", err)
		}
		member.Role = string(role)
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.actor(),
			Action:       audit.MemberRoleChanged,
			TargetType:   audit.TargetAccount,
			TargetID:     accountID.String(),
			Details:      map[string]any{"displayName": target.DisplayName, "from": target.Role, "to": string(role)},
		})
	})
	if err != nil {
		return dbq.GetMemberRow{}, err
	}
	return member, nil
}

// RemoveMember removes a member from the Organization, and so from every
// Team they're on. Only Organization admins can, and the Organization must
// keep at least one Organization admin.
//
// Every Team keeps at least one Team owner, so replacements must name, by
// Team ID, who becomes a Team owner of each Team where the member is the
// last one; otherwise it fails with a *TeamsNeedOwnerError. The
// replacements and the removal happen in one transaction, which also
// cancels the member's pending Membership requests.
func (s *Service) RemoveMember(ctx context.Context, m Membership, accountID uuid.UUID, replacements map[uuid.UUID]uuid.UUID) error {
	if !m.IsAdmin() {
		return ErrForbidden
	}
	return s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		target, err := s.lockedMember(ctx, q, m, accountID)
		if err != nil {
			return err
		}
		if Role(target.Role) == RoleAdmin {
			if err := lastAdminCheck(ctx, q, m.OrgID); err != nil {
				return err
			}
		}
		if err := s.cancelMemberRequests(ctx, tx, q, m, m.actor(), accountID); err != nil {
			return err
		}
		teams, err := leaveTeams(ctx, q, m, target, replacements)
		if err != nil {
			return err
		}
		// A replacement may have joined a Team to take over.
		if err := s.approveJoined(ctx, tx, q, m, m.actor()); err != nil {
			return err
		}
		if _, err := q.RemoveMember(ctx, dbq.RemoveMemberParams{OrganizationID: m.OrgID, AccountID: accountID}); err != nil {
			return fmt.Errorf("remove member: %w", err)
		}
		if err := q.ClearDefaultOrganization(ctx, dbq.ClearDefaultOrganizationParams{ID: accountID, OrganizationID: m.OrgID}); err != nil {
			return fmt.Errorf("clear the removed member's Default Organization: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.actor(),
			Action:       audit.MemberRemoved,
			TargetType:   audit.TargetAccount,
			TargetID:     accountID.String(),
			Details:      map[string]any{"displayName": target.DisplayName, "role": target.Role, "teams": teams},
		})
	})
}

// lockAsAdmin locks the Organization against other membership changes, then
// reads the acting Account's own role again, and fails with ErrForbidden
// unless it's still an Organization admin. The authorization layer read the
// role before the transaction began, so an admin demoted or removed since
// then mustn't still get their in-flight request through. Every change an
// Organization admin makes calls this first.
func lockAsAdmin(ctx context.Context, q *dbq.Queries, m Membership) error {
	role, err := lockAsMember(ctx, q, m)
	if err != nil {
		return err
	}
	if role != RoleAdmin {
		return ErrForbidden
	}
	return nil
}

// lockAsMember locks the Organization against other membership changes,
// including every change to its Teams, then reads the acting Account's own
// role again. It fails with ErrForbidden if the Account is no longer a
// member. Locking the Organization, not just a Team, serializes changes
// that span Teams, such as removing a member from the Organization or
// transferring Team ownership, with every change to one Team.
func lockAsMember(ctx context.Context, q *dbq.Queries, m Membership) (Role, error) {
	if _, err := q.LockOrganization(ctx, m.OrgID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("lock Organization: %w", err)
	}
	role, err := q.GetActorRoleForShare(ctx, dbq.GetActorRoleForShareParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrForbidden
	}
	if err != nil {
		return "", fmt.Errorf("read your role: %w", err)
	}
	return Role(role), nil
}

// lockedMember runs lockAsAdmin, then returns one of the Organization's
// members.
func (s *Service) lockedMember(ctx context.Context, q *dbq.Queries, m Membership, accountID uuid.UUID) (dbq.GetMemberRow, error) {
	if err := lockAsAdmin(ctx, q, m); err != nil {
		return dbq.GetMemberRow{}, err
	}
	member, err := q.GetMember(ctx, dbq.GetMemberParams{OrganizationID: m.OrgID, AccountID: accountID})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.GetMemberRow{}, ErrNotFound
	}
	if err != nil {
		return dbq.GetMemberRow{}, fmt.Errorf("read member: %w", err)
	}
	return member, nil
}

// lastAdminCheck fails with ErrLastAdmin if the Organization, which the
// caller has locked, has only one Organization admin left.
func lastAdminCheck(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) error {
	n, err := q.CountAdmins(ctx, orgID)
	if err != nil {
		return fmt.Errorf("count Organization admins: %w", err)
	}
	if n <= 1 {
		return ErrLastAdmin
	}
	return nil
}

// OrganizationAudit returns a page of the Organization's audit log that f
// keeps. Only Organization admins can read it.
func (s *Service) OrganizationAudit(ctx context.Context, m Membership, f audit.Filter, before int64, size int32) (audit.Page, error) {
	if !m.IsAdmin() {
		return audit.Page{}, ErrForbidden
	}
	return audit.ListOrganization(ctx, s.pool, m.OrgID, f, before, size)
}

// ExportOrganizationAudit reads every entry of the Organization's audit log
// that f keeps, newest first, for a download in format (csv or json), as
// audit.Export does: start gets the number of entries, then each gets each
// entry. Only Organization admins can download it. It fails with
// audit.ErrExportTooLarge, before calling start, if f keeps more than
// audit.MaxExportEntries.
//
// The whole download uses one database connection, in one REPEATABLE READ
// transaction, so concurrent downloads can't hold some connections while
// waiting for more: the count, the Account's role, the download's own audit
// entry and the entries all go through it. The role is read again in the
// snapshot the entries come from, without a lock, so a download doesn't
// hold up membership changes while it streams. The audit entry is written
// before start is called, and committed even if writing the download fails
// partway, such as when the client goes away: whatever left is recorded.
// The download doesn't hold its own record (audit.Export).
func (s *Service) ExportOrganizationAudit(ctx context.Context, m Membership, f audit.Filter, format string,
	start func(entries int) error, each func(audit.Row) error,
) error {
	if !m.IsAdmin() {
		return ErrForbidden
	}
	// A client that goes away mustn't cancel the commit of the record. A
	// download is at most audit.MaxExportEntries entries, so it ends soon
	// regardless.
	dbCtx := context.WithoutCancel(ctx)
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(dbCtx) }()
	q := s.q.WithTx(tx)

	// sendErr is the first error writing the download, as opposed to
	// reading it.
	var sendErr error
	send := func(err error) error {
		sendErr = err
		return err
	}
	err = audit.Export(dbCtx, tx, m.OrgID, f, func(entries int) error {
		me, err := q.GetMembership(dbCtx, dbq.GetMembershipParams{ID: m.OrgID, AccountID: m.AccountID})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && Role(me.Role) != RoleAdmin {
			return ErrForbidden
		}
		if err != nil {
			return fmt.Errorf("read your role: %w", err)
		}
		// The entry relates to nothing but the Organization. Its filters'
		// IDs are recorded only in details, as the admin gave them, as
		// the audit log takes any ID and finds nothing for one that isn't
		// the Organization's. An ID here may be another Organization's,
		// so it never goes in Entry.Related, which would file the entry
		// under that object, such as in a Team's Activity.
		err = audit.Record(dbCtx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.AuditLogExported,
			TargetType:   audit.TargetOrganization,
			TargetID:     m.OrgID.String(),
			Details:      map[string]any{"format": format, "filters": f.Params(), "entries": entries},
		})
		if err != nil {
			return err
		}
		if err := start(entries); err != nil {
			return send(err)
		}
		return nil
	}, func(r audit.Row) error {
		if err := each(r); err != nil {
			return send(err)
		}
		return nil
	})
	if err != nil && sendErr == nil {
		return err
	}
	if err := tx.Commit(dbCtx); err != nil {
		return fmt.Errorf("commit the download's audit entry: %w", err)
	}
	return sendErr
}
