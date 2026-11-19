// Package optout manages Opt-outs (GLOSSARY.md): each Team member's choice
// not to receive one group of a Team's email, its Team digest, its Routine
// updates or its Needs attention emails (notify.GroupOf), for each Team
// they're on.
//
// Every group starts on, and on is the absence of a row, so a new Team or
// Team member needs no setup. Leaving the Team, or the Organization,
// deletes the member's choices (the table's foreign key), so rejoining
// starts with every group on. A Team owner can't turn Needs attention off:
// only Team owners configure rotation, so a problem always reaches someone
// who can act on it. A Team member who turned it off and is then made a
// Team owner gets it while they're one; their row is kept, and applies
// again if they go back to Team member.
//
// An Opt-out removes the member from the Team's paths only: its members,
// and any extra address on one of its Rotation bindings that is the
// member's own address. Package notify applies it, before it deduplicates
// recipients, so it never stops the member's own Subscriptions, the
// Organization admin path, Membership requests and claim request
// decisions to Team owners, or a Team digest someone sends themselves.
//
// Each member reads and changes only their own choices. A Team's Team
// owners and Organization admins see every member's, by name, read-only;
// its other members see only how many receive each group. Each change is
// audited, in the Team's Activity.
package optout

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/digest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Errors.
var (
	// ErrNotOnTeam means the Account isn't a member of the Team whose
	// email it tried to choose: only a Team's own members choose what of
	// its email they get.
	ErrNotOnTeam = errors.New("not a member of the Team")
	// ErrTeamOwnerAlwaysReceives means a Team owner tried to turn Needs
	// attention off.
	ErrTeamOwnerAlwaysReceives = errors.New("Team owners always receive Needs attention emails")
)

// Receives is which groups of a Team's email a member gets.
type Receives struct {
	Digest, Routine, Attention bool
}

// Of reports whether r includes group g.
func (r Receives) Of(g notify.Group) bool {
	switch g {
	case notify.GroupDigest:
		return r.Digest
	case notify.GroupRoutine:
		return r.Routine
	case notify.GroupAttention:
		return r.Attention
	}
	return false
}

// effective is what a member in role gets, given the groups they have
// Opt-outs of: a Team owner always gets Needs attention.
func effective(role tenancy.TeamRole, digestOff, routineOff, attentionOff bool) Receives {
	return Receives{
		Digest:    !digestOff,
		Routine:   !routineOff,
		Attention: !attentionOff || role == tenancy.TeamRoleOwner,
	}
}

// locked are the groups a member in role can't turn off.
func locked(role tenancy.TeamRole) []notify.Group {
	if role == tenancy.TeamRoleOwner {
		return []notify.Group{notify.GroupAttention}
	}
	return []notify.Group{}
}

// Service reads and changes Opt-outs for the HTTP API.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
}

// New returns a Service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, q: dbq.New(pool)}
}

// MyTeam is a Team the member is on, and what they get of its email.
type MyTeam struct {
	TeamID   uuid.UUID
	TeamName string
	Role     tenancy.TeamRole
	// Digest is when the Team digest goes out, in the Organization's time
	// zone.
	Digest   digest.Settings
	Receives Receives
	// Locked are the groups they can't turn off.
	Locked []notify.Group
}

// MyTeams are the member's Teams, by name, and the Organization's time
// zone, which their Team digests go out in.
type MyTeams struct {
	TimeZone string
	Teams    []MyTeam
}

// Mine returns the Teams the member in m is on, each with what they get of
// its email.
func (s *Service) Mine(ctx context.Context, m tenancy.Membership) (MyTeams, error) {
	tz, err := s.q.GetOrganizationTimeZone(ctx, m.OrgID)
	if err != nil {
		return MyTeams{}, fmt.Errorf("read the Organization's time zone: %w", err)
	}
	rows, err := s.q.ListMyTeamEmail(ctx, dbq.ListMyTeamEmailParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return MyTeams{}, fmt.Errorf("list your Teams' email: %w", err)
	}
	out := MyTeams{TimeZone: tz, Teams: make([]MyTeam, len(rows))}
	for i, r := range rows {
		out.Teams[i] = myTeam(r)
	}
	return out, nil
}

func myTeam(r dbq.ListMyTeamEmailRow) MyTeam {
	role := tenancy.TeamRole(r.Role)
	return MyTeam{
		TeamID: r.TeamID, TeamName: r.TeamName, Role: role,
		Digest:   digest.Settings{Cadence: digest.Cadence(r.Cadence), Minute: int(r.SendMinute), Weekday: time.Weekday(r.Weekday)},
		Receives: effective(role, r.DigestOff, r.RoutineOff, r.AttentionOff),
		Locked:   locked(role),
	}
}

// SetMine changes which groups of a Team's email the member in m gets. Only
// the Team's own members can, each for themselves: anyone else gets
// ErrNotOnTeam. A Team owner who turns Needs attention off gets
// ErrTeamOwnerAlwaysReceives, and nothing changes; their attention: true
// leaves Needs attention alone. Each group that changes is audited; saving
// the same choices again records nothing.
func (s *Service) SetMine(ctx context.Context, m tenancy.Membership, teamID uuid.UUID, want Receives) (MyTeam, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MyTeam{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)

	access, err := tenancy.LockTeam(ctx, q, m, teamID)
	if err != nil {
		return MyTeam{}, err
	}
	role := access.TeamRole()
	if role == "" {
		return MyTeam{}, ErrNotOnTeam
	}
	if role == tenancy.TeamRoleOwner && !want.Attention {
		return MyTeam{}, ErrTeamOwnerAlwaysReceives
	}
	before, err := s.mineIn(ctx, q, m, teamID)
	if err != nil {
		return MyTeam{}, err
	}
	stored := Receives{Digest: !before.DigestOff, Routine: !before.RoutineOff, Attention: !before.AttentionOff}
	actor := audit.Account(m.AccountID, audit.RoleTeamMember)
	if role == tenancy.TeamRoleOwner {
		actor = audit.Account(m.AccountID, audit.RoleTeamOwner)
	}
	for _, g := range notify.Groups {
		// A Team owner's Needs attention is locked on, so their
		// attention: true changes nothing: a row from when they were a
		// Team member stays, and applies again if they go back to one.
		if g == notify.GroupAttention && role == tenancy.TeamRoleOwner {
			continue
		}
		receiving := want.Of(g)
		if stored.Of(g) == receiving {
			continue
		}
		if receiving {
			err = q.DeleteTeamEmailOptOut(ctx, dbq.DeleteTeamEmailOptOutParams{
				OrganizationID: m.OrgID, TeamID: teamID, AccountID: m.AccountID, EmailGroup: string(g),
			})
		} else {
			err = q.AddTeamEmailOptOut(ctx, dbq.AddTeamEmailOptOutParams{
				OrganizationID: m.OrgID, TeamID: teamID, AccountID: m.AccountID, EmailGroup: string(g),
			})
		}
		if err != nil {
			return MyTeam{}, fmt.Errorf("save your choice for the Team's email: %w", err)
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        actor,
			Action:       audit.TeamEmailOptOutChanged,
			TargetType:   audit.TargetTeam,
			TargetID:     teamID.String(),
			Related:      audit.ForTeam(teamID),
			Details:      map[string]any{"team": access.TeamName(), "group": string(g), "receiving": receiving},
		}); err != nil {
			return MyTeam{}, err
		}
	}
	after, err := s.mineIn(ctx, q, m, teamID)
	if err != nil {
		return MyTeam{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return MyTeam{}, fmt.Errorf("commit: %w", err)
	}
	return myTeam(after), nil
}

// mineIn is the member's row for one Team, read through q.
func (s *Service) mineIn(ctx context.Context, q *dbq.Queries, m tenancy.Membership, teamID uuid.UUID) (dbq.ListMyTeamEmailRow, error) {
	rows, err := q.ListMyTeamEmail(ctx, dbq.ListMyTeamEmailParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return dbq.ListMyTeamEmailRow{}, fmt.Errorf("read your choices for the Team's email: %w", err)
	}
	for _, r := range rows {
		if r.TeamID == teamID {
			return r, nil
		}
	}
	return dbq.ListMyTeamEmailRow{}, ErrNotOnTeam
}

// Choice is one Team member's choices, as a Team's Team owners and
// Organization admins see them.
type Choice struct {
	AccountID   uuid.UUID
	DisplayName string
	Role        tenancy.TeamRole
	Receives    Receives
	Locked      []notify.Group
}

// Team is who gets a Team's email.
type Team struct {
	// Members counts the Team members Lookout can email: those with an
	// email address or UPN.
	Members int
	// Receiving counts, for each group, those of them who get it.
	Receiving Counts
	// CanManage is whether the member reading it is a Team owner of the
	// Team or an Organization admin. Only then is Choices set.
	CanManage bool
	// Choices is every Team member's choices, by name, with or without
	// an address.
	Choices []Choice
}

// Counts are a number for each group.
type Counts struct {
	Digest, Routine, Attention int
}

// Team returns who gets a Team's email. Its Team members and Organization
// admins can read it, and anyone else gets tenancy.ErrTeamMemberRequired.
// Only its Team owners and Organization admins see each member's choices,
// by name.
func (s *Service) Team(ctx context.Context, m tenancy.Membership, teamID uuid.UUID) (Team, error) {
	team, err := s.q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
	if err != nil {
		return Team{}, teamErr(err)
	}
	var role tenancy.TeamRole
	if team.MyRole != nil {
		role = tenancy.TeamRole(*team.MyRole)
	}
	if role == "" && !m.IsAdmin() {
		return Team{}, tenancy.ErrTeamMemberRequired
	}
	rows, err := s.q.ListTeamEmailChoices(ctx, dbq.ListTeamEmailChoicesParams{OrganizationID: m.OrgID, TeamID: teamID})
	if err != nil {
		return Team{}, fmt.Errorf("list the Team's members' choices: %w", err)
	}
	out := Team{CanManage: role == tenancy.TeamRoleOwner || m.IsAdmin()}
	for _, r := range rows {
		memberRole := tenancy.TeamRole(r.Role)
		receives := effective(memberRole, r.DigestOff, r.RoutineOff, r.AttentionOff)
		if r.HasAddress {
			out.Members++
			out.Receiving.Digest += count(receives.Digest)
			out.Receiving.Routine += count(receives.Routine)
			out.Receiving.Attention += count(receives.Attention)
		}
		if out.CanManage {
			out.Choices = append(out.Choices, Choice{
				AccountID: r.ID, DisplayName: r.DisplayName, Role: memberRole, Receives: receives, Locked: locked(memberRole),
			})
		}
	}
	return out, nil
}

// count is 1 if b, else 0.
func count(b bool) int {
	if b {
		return 1
	}
	return 0
}

// teamErr is ErrTeamNotFound for a Team the Organization doesn't have.
func teamErr(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return tenancy.ErrTeamNotFound
	}
	return fmt.Errorf("read Team: %w", err)
}
