package tenancy

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// A Team's members (lists-at-scale.md §6.2): a page at a time, by keyset
// cursor, Team owners first and then by name (D7), searched and ranked by
// the one search (internal/search), with close matches when nothing
// matches. Only the Team's own members and Organization admins see it
// (ADR-0012); anyone else sees its Team owners, in the Team.

// Bounds on listing a Team's members, as every paged list has them (§4.2).
const (
	// DefaultTeamMemberLimit is how many Team members the API lists when
	// the request doesn't say.
	DefaultTeamMemberLimit = 25
	// MaxTeamMemberLimit is the most Team members ListTeamMembers returns
	// at once.
	MaxTeamMemberLimit = 100
)

// ErrInvalidTeamMemberFilter means a TeamMemberFilter is out of bounds.
var ErrInvalidTeamMemberFilter = errors.New("invalid Team member filter")

// ErrInvalidTeamMemberCursor means a TeamMemberFilter's After isn't a
// cursor ListTeamMembers gave out for the same Team and search.
var ErrInvalidTeamMemberCursor = errors.New("invalid Team member cursor")

// TeamMemberFilter chooses which of a Team's members ListTeamMembers
// returns.
type TeamMemberFilter struct {
	// Query keeps the Team members whose display name, email or username
	// has every word of it, by the one search's rules: case and accents
	// ignored, words in any order. The best matches come first (§5.3), and
	// among each tier's, Team owners.
	// Empty keeps every Team member: Team owners, then the rest, by name.
	Query string
	// Limit is the most Team members to return, from 1 to
	// MaxTeamMemberLimit.
	Limit int
	// After is the Next of the page before, for the same Team and search,
	// or "" for the first page.
	After string
	// CountOnly asks for the total alone: no members, no close matches and
	// no next page.
	CountOnly bool
}

// TeamMemberList is one page of a Team's members.
type TeamMemberList struct {
	Members []dbq.GetTeamMemberRow
	// Total is how many Team members match the filter, on every page. It's
	// 0 with close matches.
	Total int
	// Next is the cursor for the next page, or "" on the last one.
	Next string
	// CloseMatches is whether Members are the Team members nearest to the
	// search, as nothing matches it (§5.2): up to search.CloseMatchLimit,
	// never paged.
	CloseMatches bool
}

// teamMemberListKey identifies a Team's member list: the Team, and what
// was searched.
func teamMemberListKey(team uuid.UUID, q search.Query) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("team-members\x00" + team.String() + "\x00" + q.Text()))
	return h.Sum64()
}

// teamMemberListRow is one row of the page query.
type teamMemberListRow struct {
	ID           uuid.UUID `db:"id"`
	DisplayName  string    `db:"display_name"`
	Email        *string   `db:"email"`
	Username     *string   `db:"username"`
	LastSignInAt time.Time `db:"last_sign_in_at"`
	Role         string    `db:"role"`
	AddedAt      time.Time `db:"added_at"`
	Tier         int       `db:"tier"`
	RoleRank     int       `db:"role_rank"`
	SortName     string    `db:"sort_name"`
}

// ListTeamMembers lists a page of a Team's members that match f: Team
// owners first, then everyone, each by folded display name; or, when f has
// a search, best match first, then Team owners first within each tier
// (§5.3, D7). With a search that nothing matches, of
// search.CloseMatchMinLength characters or more, it lists the closest Team
// members instead. Only the Team's own members and Organization admins
// may: anyone else gets ErrTeamMemberRequired, and a Team that isn't the
// Organization's ErrTeamNotFound, before f is looked at (ADR-0012). It
// returns ErrInvalidTeamMemberFilter, wrapped with why, for a filter out of
// bounds, and ErrInvalidTeamMemberCursor for an After it didn't give out
// for this Team and f's search.
func (s *Service) ListTeamMembers(ctx context.Context, m Membership, teamID uuid.UUID, f TeamMemberFilter) (TeamMemberList, error) {
	team, err := s.GetTeam(ctx, m, teamID)
	if err != nil {
		return TeamMemberList{}, err
	}
	if team.MyRole == "" && !m.IsAdmin() {
		return TeamMemberList{}, ErrTeamMemberRequired
	}
	q, err := search.Parse(f.Query)
	if err != nil {
		return TeamMemberList{}, fmt.Errorf("%w: %w", ErrInvalidTeamMemberFilter, err)
	}
	list := teamMemberListKey(teamID, q)
	after, err := pageAfter(f.Limit, MaxTeamMemberLimit, f.After, listCursorOf(list, roleRankMember, maxMemberCursorName),
		ErrInvalidTeamMemberFilter, ErrInvalidTeamMemberCursor)
	if err != nil {
		return TeamMemberList{}, err
	}

	var out TeamMemberList
	err = pgx.BeginTxFunc(ctx, s.pool, snapshot, func(tx pgx.Tx) error {
		p, err := readPage(ctx, tx, buildTeamMemberList(m.OrgID, teamID, q), keysetRead[teamMemberListRow, listCursor]{
			what: "Team members", q: q, after: after, limit: f.Limit, countOnly: f.CountOnly,
			next: func(r teamMemberListRow) listCursor {
				return listCursor{List: list, Tier: r.Tier, Role: r.RoleRank, Name: r.SortName, ID: r.ID}
			},
		})
		if err != nil {
			return err
		}
		out = TeamMemberList{Total: p.Total, Next: p.Next, CloseMatches: p.CloseMatches, Members: make([]dbq.GetTeamMemberRow, len(p.Rows))}
		for i, r := range p.Rows {
			out.Members[i] = dbq.GetTeamMemberRow{
				ID: r.ID, DisplayName: r.DisplayName, Email: r.Email, Username: r.Username,
				LastSignInAt: r.LastSignInAt, Role: r.Role, AddedAt: r.AddedAt,
			}
		}
		return nil
	})
	if err != nil {
		return TeamMemberList{}, err
	}
	return out, nil
}

// The ranks of the Team roles, in the list's order: Team owners first (D7).
const (
	roleRankOwner  = 0
	roleRankMember = 1
)

// teamMemberRoleRank is a Team member's rank, with their membership as tm.
var teamMemberRoleRank = fmt.Sprintf("(CASE tm.role WHEN 'owner' THEN %d ELSE %d END)", roleRankOwner, roleRankMember)

// teamMemberListColumns are what a page of Team members has of each, with
// the Account as a and its Team membership as tm.
const teamMemberListColumns = `a.id, a.display_name, a.email, a.username, a.last_sign_in_at, tm.role, tm.added_at`

// teamMemberListFrom is the FROM and WHERE of every Team member list
// query. It reads the Team's memberships, by the primary key, then each
// one's Account by its key, so it never reads more Accounts than the Team
// has members, whatever the Organization or the deployment has, with a
// search or without. A Team is at most its Organization, and the trigram
// index, which narrows by the term and not by the Team, would read every
// Organization's matching Accounts. The lateral subquery's OFFSET 0 keeps
// it from being joined any other way (lists-at-scale.md, "As built:
// slice 4").
const teamMemberListFrom = `FROM team_members tm
	CROSS JOIN LATERAL (
		SELECT a.id, a.display_name, a.email, a.username, a.last_sign_in_at, a.search_text, a.search_name
		FROM accounts a WHERE a.id = tm.account_id
		OFFSET 0
	) a
	WHERE tm.team_id = @team AND tm.organization_id = @org`

// teamMemberListQuery is a Team member list's conditions, its tier, and
// their arguments.
type teamMemberListQuery struct {
	where []string
	tier  string
	// ranked is whether the list is ordered by tier, as with a search.
	ranked bool
	args   pgx.NamedArgs
}

func buildTeamMemberList(org, team uuid.UUID, q search.Query) *teamMemberListQuery {
	lq := &teamMemberListQuery{args: pgx.NamedArgs{"org": org, "team": team}}
	if q.Empty() {
		return lq
	}
	lq.ranked = true
	// An Account's search_text is its name, email and username; the tier
	// reads search_name, its name alone, folded (migration 00070).
	lq.where = []string{q.Match("a.search_text", "word", lq.args)}
	lq.tier = q.Tier("a.search_name", "typed", lq.args)
	return lq
}

func (lq *teamMemberListQuery) namedArgs() pgx.NamedArgs { return lq.args }

// countSQL counts the Team members that match. With no search, it's the
// Team's memberships alone.
func (lq *teamMemberListQuery) countSQL() string {
	if !lq.ranked {
		return "SELECT count(*) FROM team_members tm WHERE tm.team_id = @team AND tm.organization_id = @org"
	}
	return "SELECT count(*)\n\t" + teamMemberListFrom + andWhere(lq.where)
}

// pageQuery is the SQL of up to limit Team members after the cursor, in
// order: by tier with a search, then Team owners first, then by folded
// display name, then by ID, which makes the order total. It adds its
// arguments to lq.args.
func (lq *teamMemberListQuery) pageQuery(after *listCursor, limit int) string {
	where := lq.where[:len(lq.where):len(lq.where)]
	tier := strconv.Itoa(search.TierOther)
	order := teamMemberRoleRank + ", a.search_name, a.id"
	if lq.ranked {
		tier = lq.tier
		order = "tier, " + order
	}
	if after != nil {
		lq.args["after_role"], lq.args["after_name"], lq.args["after_id"] = after.Role, after.Name, after.ID
		key := "(" + teamMemberRoleRank + ", a.search_name, a.id)"
		at := "(@after_role::integer, @after_name::text, @after_id::uuid)"
		if lq.ranked {
			lq.args["after_tier"] = after.Tier
			key = "(" + tier + ", " + teamMemberRoleRank + ", a.search_name, a.id)"
			at = "(@after_tier::integer, @after_role::integer, @after_name::text, @after_id::uuid)"
		}
		where = append(where, key+" > "+at)
	}
	lq.args["limit"] = limit
	return `SELECT ` + teamMemberListColumns + `, ` + tier + ` AS tier, ` + teamMemberRoleRank + ` AS role_rank, a.search_name AS sort_name
	` + teamMemberListFrom + andWhere(where) + `
	ORDER BY ` + order + `
	LIMIT @limit`
}

// closeQuery is the SQL of the Team members nearest to q, nearest first:
// up to search.CloseMatchLimit. It's to run in tx, whose close-match
// threshold it pins, and adds its arguments to lq.args.
func (lq *teamMemberListQuery) closeQuery(ctx context.Context, tx pgx.Tx, q search.Query) (string, error) {
	cond, near, err := q.CloseMatch(ctx, tx, "a.search_text", "close", lq.args)
	if err != nil {
		return "", err
	}
	lq.args["limit"] = search.CloseMatchLimit
	return `SELECT ` + teamMemberListColumns + `, ` + strconv.Itoa(search.TierOther) + ` AS tier, ` + teamMemberRoleRank + ` AS role_rank, a.search_name AS sort_name
	` + teamMemberListFrom + `
	  AND ` + cond + `
	ORDER BY ` + near + ` DESC, a.search_name, a.id
	LIMIT @limit`, nil
}
