package tenancy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Teams. Any Organization member can see every Team in the Organization,
// with its Team owners, and create one, becoming its first Team owner. A
// Team's full member list is for its own Team members and Organization
// admins (ADR-0012). Team owners manage their Team's membership, and
// Organization admins can act as a Team owner of any Team.
//
// The HTTP API's authorization layer only checks that the Account is an
// Organization member. Every change here then locks the Organization
// (lockAsMember) and reads the acting Account's Organization role and Team
// role again inside the transaction, so a Team owner or Organization admin
// demoted or removed since the request began can't still get it through,
// and concurrent changes can't take away a Team's last Team owner.

// TeamRole is a Team member's role in the Team.
type TeamRole string

// Team roles.
const (
	TeamRoleMember TeamRole = "member"
	TeamRoleOwner  TeamRole = "owner"
)

// Valid reports whether r is a Team role.
func (r TeamRole) Valid() bool { return r == TeamRoleMember || r == TeamRoleOwner }

// Team errors.
var (
	ErrTeamNotFound      = errors.New("team not found")
	ErrInvalidTeamName   = errors.New("invalid Team name")
	ErrTeamNameTaken     = errors.New("team name already used in this Organization")
	ErrTeamNameMismatch  = errors.New("confirmation doesn't match the Team name")
	ErrAlreadyTeamMember = errors.New("already a Team member")
	// ErrTeamMemberRequired means only the Team's own Team members, and
	// Organization admins, may see this, such as the Team's member list.
	ErrTeamMemberRequired = errors.New("only the Team's members and Organization admins")
	// ErrLastTeamOwner means the change would leave a Team with no Team
	// owner, and no replacement was named.
	ErrLastTeamOwner = errors.New("last Team owner")
	// ErrReplacementIsSame means the Account named to take over as Team
	// owner is the one handing over.
	ErrReplacementIsSame = errors.New("replacement Team owner is the same Account")
	// ErrReplacementNotMember means the Account named to take over as Team
	// owner isn't a member of the Organization.
	ErrReplacementNotMember = errors.New("replacement Team owner isn't an Organization member")
	// ErrReplacementNotNeeded means a replacement was named for someone who
	// isn't a Team owner of that Team, or for a change that isn't demoting
	// or removing one.
	ErrReplacementNotNeeded = errors.New("replacement Team owner named where none applies")
)

// TeamsNeedOwnerError is removing someone from the Organization who is the
// last Team owner of Teams, without naming a replacement for each. It
// matches ErrLastTeamOwner.
type TeamsNeedOwnerError struct {
	// Teams are the names of the Teams that need a replacement.
	Teams []string
}

func (e *TeamsNeedOwnerError) Error() string {
	return "last Team owner of " + strings.Join(e.Teams, ", ")
}

// Is makes errors.Is(err, ErrLastTeamOwner) true.
func (e *TeamsNeedOwnerError) Is(target error) bool { return target == ErrLastTeamOwner }

// AccountName names an Account.
type AccountName struct {
	ID          uuid.UUID
	DisplayName string
}

// Team is a Team, as the Account that asked sees it.
type Team struct {
	ID          uuid.UUID
	Name        string
	CreatedAt   time.Time
	MemberCount int64
	// Owners are the Team owners, by name.
	Owners []AccountName
	// MyRole is the asking Account's role in the Team, or "" if it isn't
	// on it.
	MyRole TeamRole
	// CanManage is whether the asking Account can manage the Team, as a
	// Team owner or an Organization admin.
	CanManage bool
	// MyMembershipRequest is the asking Account's pending request to join
	// the Team, if it has one.
	MyMembershipRequest *PendingMembershipRequest
}

// MemberTeam is a Team an Organization member is on.
type MemberTeam struct {
	ID   uuid.UUID
	Name string
	Role TeamRole
	// LastOwner is whether they're its only Team owner.
	LastOwner bool
}

// Bounds on listing Teams.
const (
	// DefaultTeamLimit is how many Teams the API lists when the request
	// doesn't say.
	DefaultTeamLimit = 200
	// MaxTeamLimit is the most Teams ListTeams returns at once.
	MaxTeamLimit = 500
	// MaxTeamQueryLength is the longest name search, in characters.
	MaxTeamQueryLength = 100
)

// ErrInvalidTeamFilter means a TeamFilter is out of bounds.
var ErrInvalidTeamFilter = errors.New("invalid Team filter")

// TeamFilter chooses which of the Organization's Teams ListTeams returns.
type TeamFilter struct {
	// Query keeps the Teams whose name contains it, ignoring case. Empty
	// keeps every Team.
	Query string
	// Fuzzy also keeps the Teams whose name has Query's letters, spaces
	// left out, in that order, and lists the best matches first: the name
	// is Query, starts with it, has a word that starts with it, contains it
	// elsewhere, or only has its letters in order, each by name.
	Fuzzy bool
	// Mine keeps only the Teams the asking Account is on.
	Mine bool
	// Limit is the most Teams to return, from 1 to MaxTeamLimit.
	Limit int
}

// TeamList is one bounded list of Teams.
type TeamList struct {
	Teams []Team
	// Total is how many Teams match the filter, which is more than
	// len(Teams) when the limit cut the list short.
	Total int
}

// ListTeams lists the Organization's Teams that match f, by name, or best
// match first when f is Fuzzy. It returns ErrInvalidTeamFilter, wrapped with why, for a filter out of
// bounds.
func (s *Service) ListTeams(ctx context.Context, m Membership, f TeamFilter) (TeamList, error) {
	query, limit := strings.TrimSpace(f.Query), f.Limit
	switch {
	case utf8.RuneCountInString(query) > MaxTeamQueryLength:
		return TeamList{}, fmt.Errorf("%w: q is longer than %d characters; shorten the search", ErrInvalidTeamFilter, MaxTeamQueryLength)
	case limit < 1 || limit > MaxTeamLimit:
		return TeamList{}, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalidTeamFilter, MaxTeamLimit)
	}
	rows, err := s.q.ListTeams(ctx, dbq.ListTeamsParams{
		OrganizationID: m.OrgID,
		AccountID:      m.AccountID,
		NameContains:   query,
		Fuzzy:          f.Fuzzy,
		NameLetters:    lettersInOrder(query),
		OnlyMine:       f.Mine,
		RowLimit:       int32(limit),
	})
	if err != nil {
		return TeamList{}, fmt.Errorf("list Teams: %w", err)
	}
	out := TeamList{Teams: make([]Team, len(rows))}
	for i, r := range rows {
		out.Teams[i] = teamFromRow(m, dbq.GetTeamRow{
			ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt, MemberCount: r.MemberCount, MyRole: r.MyRole,
		})
		out.Total = int(r.Total)
	}
	if err := s.addOwners(ctx, m.OrgID, out.Teams); err != nil {
		return TeamList{}, err
	}
	if err := s.addMyRequests(ctx, m, out.Teams); err != nil {
		return TeamList{}, err
	}
	return out, nil
}

// lettersInOrder is a LIKE pattern, escaped with \, that matches text
// with q's characters, spaces left out, in that order, and anything around
// and between them: "pay" is %p%a%y%.
func lettersInOrder(q string) string {
	var b strings.Builder
	b.WriteByte('%')
	for _, r := range q {
		if unicode.IsSpace(r) {
			continue
		}
		if r == '\\' || r == '%' || r == '_' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
		b.WriteByte('%')
	}
	return b.String()
}

// GetTeam returns one of the Organization's Teams, or ErrTeamNotFound.
func (s *Service) GetTeam(ctx context.Context, m Membership, teamID uuid.UUID) (Team, error) {
	row, err := s.q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Team{}, ErrTeamNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("read Team: %w", err)
	}
	teams := []Team{teamFromRow(m, row)}
	if err := s.addOwners(ctx, m.OrgID, teams); err != nil {
		return Team{}, err
	}
	if err := s.addMyRequests(ctx, m, teams); err != nil {
		return Team{}, err
	}
	return teams[0], nil
}

func teamFromRow(m Membership, r dbq.GetTeamRow) Team {
	t := Team{ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt, MemberCount: r.MemberCount, Owners: []AccountName{}}
	if r.MyRole != nil {
		t.MyRole = TeamRole(*r.MyRole)
	}
	t.CanManage = t.MyRole == TeamRoleOwner || m.IsAdmin()
	return t
}

func (s *Service) addOwners(ctx context.Context, orgID uuid.UUID, teams []Team) error {
	if len(teams) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(teams))
	index := make(map[uuid.UUID]int, len(teams))
	for i, t := range teams {
		ids[i] = t.ID
		index[t.ID] = i
	}
	owners, err := s.q.ListTeamOwners(ctx, dbq.ListTeamOwnersParams{OrganizationID: orgID, TeamIds: ids})
	if err != nil {
		return fmt.Errorf("list Team owners: %w", err)
	}
	for _, o := range owners {
		t := &teams[index[o.TeamID]]
		t.Owners = append(t.Owners, AccountName{ID: o.ID, DisplayName: o.DisplayName})
	}
	return nil
}

// TeamMembers lists a Team's members, by name. Only its own Team members
// and Organization admins may: anyone else gets ErrTeamMemberRequired, and
// sees only the Team's owners, in the Team (ADR-0012).
func (s *Service) TeamMembers(ctx context.Context, m Membership, teamID uuid.UUID) ([]dbq.GetTeamMemberRow, error) {
	team, err := s.GetTeam(ctx, m, teamID)
	if err != nil {
		return nil, err
	}
	if team.MyRole == "" && !m.IsAdmin() {
		return nil, ErrTeamMemberRequired
	}
	rows, err := s.q.ListTeamMembers(ctx, dbq.ListTeamMembersParams{OrganizationID: m.OrgID, TeamID: teamID})
	if err != nil {
		return nil, fmt.Errorf("list Team members: %w", err)
	}
	out := make([]dbq.GetTeamMemberRow, len(rows))
	for i, r := range rows {
		out[i] = dbq.GetTeamMemberRow(r)
	}
	return out, nil
}

// MemberTeams returns an Organization member and the Teams they're on. Only
// Organization admins may see it (ADR-0012).
func (s *Service) MemberTeams(ctx context.Context, m Membership, accountID uuid.UUID) (dbq.GetMemberRow, []MemberTeam, error) {
	if !m.IsAdmin() {
		return dbq.GetMemberRow{}, nil, ErrForbidden
	}
	member, err := s.q.GetMember(ctx, dbq.GetMemberParams{OrganizationID: m.OrgID, AccountID: accountID})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.GetMemberRow{}, nil, ErrNotFound
	}
	if err != nil {
		return dbq.GetMemberRow{}, nil, fmt.Errorf("read member: %w", err)
	}
	teams, err := accountTeams(ctx, s.q, m.OrgID, accountID)
	if err != nil {
		return dbq.GetMemberRow{}, nil, err
	}
	return member, teams, nil
}

// MyTeam is a Team an Account is on, in one of its Organizations.
type MyTeam struct {
	OrganizationSlug string
	ID               uuid.UUID
	Name             string
	Role             TeamRole
}

// MyTeams returns the Teams an Account is on in every Organization it's a
// member of, by Organization slug and then Team name.
func (s *Service) MyTeams(ctx context.Context, accountID uuid.UUID) ([]MyTeam, error) {
	rows, err := s.q.ListAccountTeamsEverywhere(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("list your Teams: %w", err)
	}
	out := make([]MyTeam, len(rows))
	for i, r := range rows {
		out[i] = MyTeam{OrganizationSlug: r.OrganizationSlug, ID: r.ID, Name: r.Name, Role: TeamRole(r.Role)}
	}
	return out, nil
}

func accountTeams(ctx context.Context, q *dbq.Queries, orgID, accountID uuid.UUID) ([]MemberTeam, error) {
	rows, err := q.ListAccountTeams(ctx, dbq.ListAccountTeamsParams{OrganizationID: orgID, AccountID: accountID})
	if err != nil {
		return nil, fmt.Errorf("list the member's Teams: %w", err)
	}
	teams := make([]MemberTeam, len(rows))
	for i, r := range rows {
		role := TeamRole(r.Role)
		teams[i] = MemberTeam{ID: r.ID, Name: r.Name, Role: role, LastOwner: role == TeamRoleOwner && r.OwnerCount == 1}
	}
	return teams, nil
}

// CreateTeam creates a Team. Any Organization member can, and becomes its
// first Team owner.
func (s *Service) CreateTeam(ctx context.Context, m Membership, name string) (Team, error) {
	name, err := cleanTeamName(name)
	if err != nil {
		return Team{}, err
	}
	var teamID uuid.UUID
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		role, err := lockAsMember(ctx, q, m)
		if err != nil {
			return err
		}
		team, err := q.CreateTeam(ctx, dbq.CreateTeamParams{OrganizationID: m.OrgID, Name: name, CreatedBy: m.AccountID})
		if isUniqueViolation(err, "teams_organization_lower_name_key") {
			return ErrTeamNameTaken
		}
		if err != nil {
			return fmt.Errorf("create Team: %w", err)
		}
		teamID = team.ID
		if _, err := q.AddTeamMember(ctx, dbq.AddTeamMemberParams{
			TeamID: team.ID, OrganizationID: m.OrgID, AccountID: m.AccountID, Role: string(TeamRoleOwner),
		}); err != nil {
			return fmt.Errorf("make the creator the first Team owner: %w", err)
		}
		return recordTeam(ctx, q, m.OrgID, m.MemberActor(role), audit.TeamCreated,
			team.ID, map[string]any{"team": team.Name})
	})
	if err != nil {
		return Team{}, err
	}
	return s.GetTeam(ctx, m, teamID)
}

func cleanTeamName(name string) (string, error) {
	name, err := cleanName(name)
	if err != nil {
		return "", ErrInvalidTeamName
	}
	return name, nil
}

// teamAccess is what the acting Account may do to a Team, read inside the
// transaction after lockAsMember.
type teamAccess struct {
	account  uuid.UUID
	team     dbq.GetTeamRow
	orgRole  Role
	teamRole TeamRole
}

func (a teamAccess) canManage() bool { return a.teamRole == TeamRoleOwner || a.orgRole == RoleAdmin }

// managerActor is the actor for a change to the Team that needs a Team
// owner: the Account as Team owner if it is one, otherwise as the
// Organization admin acting as one.
func (a teamAccess) managerActor() audit.Actor {
	if a.teamRole == TeamRoleOwner {
		return audit.Account(a.account, audit.RoleTeamOwner)
	}
	return audit.Account(a.account, audit.RoleOrganizationAdmin)
}

// lockTeam locks the Organization, then reads the Team and the acting
// Account's current Organization role and Team role.
func lockTeam(ctx context.Context, q *dbq.Queries, m Membership, teamID uuid.UUID) (teamAccess, error) {
	role, err := lockAsMember(ctx, q, m)
	if err != nil {
		return teamAccess{}, err
	}
	team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return teamAccess{}, ErrTeamNotFound
	}
	if err != nil {
		return teamAccess{}, fmt.Errorf("read Team: %w", err)
	}
	a := teamAccess{account: m.AccountID, team: team, orgRole: role}
	if team.MyRole != nil {
		a.teamRole = TeamRole(*team.MyRole)
	}
	return a, nil
}

// lockTeamToManage is lockTeam, failing with ErrForbidden unless the acting
// Account can manage the Team.
func lockTeamToManage(ctx context.Context, q *dbq.Queries, m Membership, teamID uuid.UUID) (teamAccess, error) {
	a, err := lockTeam(ctx, q, m, teamID)
	if err != nil {
		return teamAccess{}, err
	}
	if !a.canManage() {
		return teamAccess{}, ErrForbidden
	}
	return a, nil
}

// AddTeamMember adds an Organization member to a Team as a Team member or
// Team owner. Team owners and Organization admins can. If the member had
// asked to join, their Membership request is approved automatically, and
// they're emailed.
func (s *Service) AddTeamMember(ctx context.Context, m Membership, teamID, accountID uuid.UUID, role TeamRole) (dbq.GetTeamMemberRow, error) {
	if !role.Valid() {
		return dbq.GetTeamMemberRow{}, fmt.Errorf("unknown Team role %q", role)
	}
	var added dbq.GetTeamMemberRow
	err := s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		a, err := lockTeamToManage(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		member, err := q.GetMember(ctx, dbq.GetMemberParams{OrganizationID: m.OrgID, AccountID: accountID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read member: %w", err)
		}
		n, err := q.AddTeamMember(ctx, dbq.AddTeamMemberParams{TeamID: teamID, OrganizationID: m.OrgID, AccountID: accountID, Role: string(role)})
		if err != nil {
			return fmt.Errorf("add Team member: %w", err)
		}
		if n == 0 {
			return ErrAlreadyTeamMember
		}
		if added, err = teamMember(ctx, q, m.OrgID, teamID, accountID); err != nil {
			return err
		}
		if err := recordTeam(ctx, q, m.OrgID, a.managerActor(), audit.TeamMemberAdded, teamID, map[string]any{
			"team": a.team.Name, "accountId": accountID, "displayName": member.DisplayName, "role": string(role),
		}); err != nil {
			return err
		}
		return s.approveJoined(ctx, tx, q, m, a.managerActor())
	})
	if err != nil {
		return dbq.GetTeamMemberRow{}, err
	}
	return added, nil
}

// SetTeamMemberRole makes a Team member a Team owner or Team member. Team
// owners and Organization admins can. Demoting the last Team owner fails
// with ErrLastTeamOwner unless replacement names who becomes a Team owner
// in their place.
func (s *Service) SetTeamMemberRole(ctx context.Context, m Membership, teamID, accountID uuid.UUID, role TeamRole, replacement *uuid.UUID) (dbq.GetTeamMemberRow, error) {
	if !role.Valid() {
		return dbq.GetTeamMemberRow{}, fmt.Errorf("unknown Team role %q", role)
	}
	var member dbq.GetTeamMemberRow
	err := s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		a, err := lockTeamToManage(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		target, err := teamMember(ctx, q, m.OrgID, teamID, accountID)
		if err != nil {
			return err
		}
		member = target
		from := TeamRole(target.Role)
		if replacement != nil {
			if from != TeamRoleOwner || role != TeamRoleMember {
				return ErrReplacementNotNeeded
			}
			if err := replaceOwner(ctx, q, m.OrgID, a, target, *replacement); err != nil {
				return err
			}
			// The replacement may have joined the Team to take over.
			if err := s.approveJoined(ctx, tx, q, m, a.managerActor()); err != nil {
				return err
			}
		}
		if from == role {
			return nil
		}
		if from == TeamRoleOwner {
			if err := lastTeamOwnerCheck(ctx, q, m.OrgID, teamID, accountID); err != nil {
				return err
			}
		}
		if _, err := q.SetTeamMemberRole(ctx, dbq.SetTeamMemberRoleParams{OrganizationID: m.OrgID, TeamID: teamID, AccountID: accountID, Role: string(role)}); err != nil {
			return fmt.Errorf("set Team role: %w", err)
		}
		member.Role = string(role)
		return recordTeam(ctx, q, m.OrgID, a.managerActor(), audit.TeamMemberRoleChanged, teamID, map[string]any{
			"team": a.team.Name, "accountId": accountID, "displayName": target.DisplayName, "from": string(from), "to": string(role),
		})
	})
	if err != nil {
		return dbq.GetTeamMemberRow{}, err
	}
	return member, nil
}

// RemoveTeamMember removes someone from a Team. Team owners and
// Organization admins can remove anyone, and any Team member can remove
// themselves, leaving the Team. Removing the last Team owner fails with
// ErrLastTeamOwner unless replacement names who becomes a Team owner in
// their place.
func (s *Service) RemoveTeamMember(ctx context.Context, m Membership, teamID, accountID uuid.UUID, replacement *uuid.UUID) error {
	return s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		a, err := lockTeam(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		leaving := accountID == m.AccountID
		if !leaving && !a.canManage() {
			return ErrForbidden
		}
		target, err := teamMember(ctx, q, m.OrgID, teamID, accountID)
		if err != nil {
			return err
		}
		role := TeamRole(target.Role)
		actor := a.managerActor()
		if leaving {
			actor = audit.Account(m.AccountID, audit.RoleTeamMember)
			if role == TeamRoleOwner {
				actor = audit.Account(m.AccountID, audit.RoleTeamOwner)
			}
		}
		if replacement != nil {
			if role != TeamRoleOwner {
				return ErrReplacementNotNeeded
			}
			if err := replaceOwner(ctx, q, m.OrgID, a, target, *replacement); err != nil {
				return err
			}
			// The replacement may have joined the Team to take over.
			if err := s.approveJoined(ctx, tx, q, m, a.managerActor()); err != nil {
				return err
			}
		}
		if role == TeamRoleOwner {
			if err := lastTeamOwnerCheck(ctx, q, m.OrgID, teamID, accountID); err != nil {
				return err
			}
		}
		if _, err := q.RemoveTeamMember(ctx, dbq.RemoveTeamMemberParams{OrganizationID: m.OrgID, TeamID: teamID, AccountID: accountID}); err != nil {
			return fmt.Errorf("remove Team member: %w", err)
		}
		return recordTeam(ctx, q, m.OrgID, actor, audit.TeamMemberRemoved, teamID, map[string]any{
			"team": a.team.Name, "accountId": accountID, "displayName": target.DisplayName, "role": string(role), "left": leaving,
		})
	})
}

// DeleteTeam deletes a Team and every membership of it. Team owners and
// Organization admins can, and confirmName must be the Team's name. First,
// in the same transaction, the TeamReleaser releases every app
// registration the Team claims and cancels its pending claim requests, and
// its pending Membership requests are cancelled.
func (s *Service) DeleteTeam(ctx context.Context, m Membership, teamID uuid.UUID, confirmName string) error {
	return s.inTxWith(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		a, err := lockTeamToManage(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		if confirmName != a.team.Name {
			return ErrTeamNameMismatch
		}
		if err := s.cancelTeamRequests(ctx, tx, q, m, a.managerActor(), teamID); err != nil {
			return err
		}
		if s.releaser != nil {
			if err := s.releaser.ReleaseTeam(ctx, q, a.managerActor(), m.OrgID, teamID); err != nil {
				return err
			}
		}
		if _, err := q.DeleteTeam(ctx, dbq.DeleteTeamParams{OrganizationID: m.OrgID, ID: teamID}); err != nil {
			return fmt.Errorf("delete Team: %w", err)
		}
		return recordTeam(ctx, q, m.OrgID, a.managerActor(), audit.TeamDeleted, teamID, map[string]any{
			"team": a.team.Name, "memberCount": a.team.MemberCount,
		})
	})
}

func teamMember(ctx context.Context, q *dbq.Queries, orgID, teamID, accountID uuid.UUID) (dbq.GetTeamMemberRow, error) {
	row, err := q.GetTeamMember(ctx, dbq.GetTeamMemberParams{OrganizationID: orgID, TeamID: teamID, AccountID: accountID})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.GetTeamMemberRow{}, ErrNotFound
	}
	if err != nil {
		return dbq.GetTeamMemberRow{}, fmt.Errorf("read Team member: %w", err)
	}
	return row, nil
}

// lastTeamOwnerCheck fails with ErrLastTeamOwner if the Team, whose
// Organization the caller has locked, has no Team owner but accountID.
func lastTeamOwnerCheck(ctx context.Context, q *dbq.Queries, orgID, teamID, accountID uuid.UUID) error {
	n, err := q.CountOtherTeamOwners(ctx, dbq.CountOtherTeamOwnersParams{OrganizationID: orgID, TeamID: teamID, AccountID: accountID})
	if err != nil {
		return fmt.Errorf("count Team owners: %w", err)
	}
	if n == 0 {
		return ErrLastTeamOwner
	}
	return nil
}

// replaceOwner makes replacement a Team owner of the locked Team in place
// of outgoing, and audits it.
func replaceOwner(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, a teamAccess, outgoing dbq.GetTeamMemberRow, replacement uuid.UUID) error {
	if replacement == outgoing.ID {
		return ErrReplacementIsSame
	}
	change, name, err := makeOwner(ctx, q, orgID, a.team.ID, replacement)
	if err != nil {
		return err
	}
	return recordOwnerChange(ctx, q, orgID, a.managerActor(), a.team.ID, a.team.Name, change, replacement, name,
		map[string]any{"replacing": map[string]any{"accountId": outgoing.ID, "displayName": outgoing.DisplayName}})
}

// OwnerChange is what making someone a Team owner changed.
type OwnerChange string

// Owner changes.
const (
	OwnerAdded     OwnerChange = "added"
	OwnerPromoted  OwnerChange = "promoted"
	OwnerUnchanged OwnerChange = "unchanged"
)

// makeOwner makes an Organization member a Team owner of a Team whose
// Organization the caller has locked, adding them to it if they aren't on
// it. It returns what changed and their display name. It writes no audit
// entry: the caller does.
func makeOwner(ctx context.Context, q *dbq.Queries, orgID, teamID, accountID uuid.UUID) (OwnerChange, string, error) {
	change, name, err := ownerChange(ctx, q, orgID, teamID, accountID)
	if err != nil {
		return "", "", err
	}
	switch change {
	case OwnerAdded:
		_, err = q.AddTeamMember(ctx, dbq.AddTeamMemberParams{TeamID: teamID, OrganizationID: orgID, AccountID: accountID, Role: string(TeamRoleOwner)})
	case OwnerPromoted:
		_, err = q.SetTeamMemberRole(ctx, dbq.SetTeamMemberRoleParams{OrganizationID: orgID, TeamID: teamID, AccountID: accountID, Role: string(TeamRoleOwner)})
	}
	if err != nil {
		return "", "", fmt.Errorf("make %s a Team owner: %w", name, err)
	}
	return change, name, nil
}

// ownerChange says what making an Organization member a Team owner of a
// Team would change, without changing it.
func ownerChange(ctx context.Context, q *dbq.Queries, orgID, teamID, accountID uuid.UUID) (OwnerChange, string, error) {
	current, err := teamMember(ctx, q, orgID, teamID, accountID)
	switch {
	case errors.Is(err, ErrNotFound):
		member, err := q.GetMember(ctx, dbq.GetMemberParams{OrganizationID: orgID, AccountID: accountID})
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", ErrReplacementNotMember
		}
		if err != nil {
			return "", "", fmt.Errorf("read member: %w", err)
		}
		return OwnerAdded, member.DisplayName, nil
	case err != nil:
		return "", "", err
	case TeamRole(current.Role) == TeamRoleOwner:
		return OwnerUnchanged, current.DisplayName, nil
	default:
		return OwnerPromoted, current.DisplayName, nil
	}
}

// recordOwnerChange audits makeOwner's change, if it made one.
func recordOwnerChange(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, actor audit.Actor, teamID uuid.UUID, teamName string,
	change OwnerChange, accountID uuid.UUID, displayName string, extra map[string]any,
) error {
	details := map[string]any{"team": teamName, "accountId": accountID, "displayName": displayName}
	for k, v := range extra {
		details[k] = v
	}
	switch change {
	case OwnerAdded:
		details["role"] = string(TeamRoleOwner)
		return recordTeam(ctx, q, orgID, actor, audit.TeamMemberAdded, teamID, details)
	case OwnerPromoted:
		details["from"], details["to"] = string(TeamRoleMember), string(TeamRoleOwner)
		return recordTeam(ctx, q, orgID, actor, audit.TeamMemberRoleChanged, teamID, details)
	}
	return nil
}

// auditTeam is a Team in an audit entry's details.
type auditTeam struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Role TeamRole  `json:"role"`
}

// leaveTeams takes an Organization member, whom RemoveMember is removing,
// off every Team, under RemoveMember's lock. First it makes each
// replacement a Team owner of its Team, by Team ID; every Team where the
// member is the last Team owner needs one. It returns the Teams they left.
func leaveTeams(ctx context.Context, q *dbq.Queries, m Membership, member dbq.GetMemberRow, replacements map[uuid.UUID]uuid.UUID) ([]auditTeam, error) {
	teams, err := accountTeams(ctx, q, m.OrgID, member.ID)
	if err != nil {
		return nil, err
	}
	owned := map[uuid.UUID]bool{}
	var needOwner []string
	for _, t := range teams {
		if t.Role == TeamRoleOwner {
			owned[t.ID] = true
			if _, ok := replacements[t.ID]; !ok && t.LastOwner {
				needOwner = append(needOwner, t.Name)
			}
		}
	}
	for teamID, replacement := range replacements {
		if !owned[teamID] {
			return nil, ErrReplacementNotNeeded
		}
		if replacement == member.ID {
			return nil, ErrReplacementIsSame
		}
	}
	if len(needOwner) > 0 {
		return nil, &TeamsNeedOwnerError{Teams: needOwner}
	}

	left := make([]auditTeam, len(teams))
	for i, t := range teams {
		left[i] = auditTeam{ID: t.ID, Name: t.Name, Role: t.Role}
		if replacement, ok := replacements[t.ID]; ok {
			change, name, err := makeOwner(ctx, q, m.OrgID, t.ID, replacement)
			if err != nil {
				return nil, err
			}
			err = recordOwnerChange(ctx, q, m.OrgID, m.actor(), t.ID, t.Name, change, replacement, name,
				map[string]any{"replacing": map[string]any{"accountId": member.ID, "displayName": member.DisplayName}})
			if err != nil {
				return nil, err
			}
		}
		err := recordTeam(ctx, q, m.OrgID, m.actor(), audit.TeamMemberRemoved, t.ID, map[string]any{
			"team": t.Name, "accountId": member.ID, "displayName": member.DisplayName, "role": string(t.Role),
			"left": false, "removedFromOrganization": true,
		})
		if err != nil {
			return nil, err
		}
	}
	if _, err := q.RemoveAccountFromTeams(ctx, dbq.RemoveAccountFromTeamsParams{OrganizationID: m.OrgID, AccountID: member.ID}); err != nil {
		return nil, fmt.Errorf("remove the member from their Teams: %w", err)
	}
	return left, nil
}

func recordTeam(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, actor audit.Actor, action audit.Action, teamID uuid.UUID, details map[string]any) error {
	return audit.Record(ctx, q, audit.Entry{
		Organization: &orgID,
		Actor:        actor,
		Action:       action,
		TargetType:   audit.TargetTeam,
		TargetID:     teamID.String(),
		Related:      audit.ForTeam(teamID),
		Details:      details,
	})
}
