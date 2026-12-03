package tenancy

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/cursor"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// The Teams list (lists-at-scale.md §6.3): a page at a time, by keyset
// cursor, searched and ranked by the one search (internal/search), with
// close matches when nothing matches.

// Bounds on listing Teams, as every paged list has them (§4.2).
const (
	// DefaultTeamLimit is how many Teams the API lists when the request
	// doesn't say.
	DefaultTeamLimit = 25
	// MaxTeamLimit is the most Teams ListTeams returns at once.
	MaxTeamLimit = 100
)

// ErrInvalidTeamFilter means a TeamFilter is out of bounds.
var ErrInvalidTeamFilter = errors.New("invalid Team filter")

// ErrInvalidTeamCursor means a TeamFilter's After isn't a cursor ListTeams
// gave out for the same filter.
var ErrInvalidTeamCursor = errors.New("invalid Team cursor")

// TeamFilter chooses which of the Organization's Teams ListTeams returns.
type TeamFilter struct {
	// Query keeps the Teams whose name has every word of it, by the one
	// search's rules: case and accents ignored, words in any order. The
	// best matches come first (§5.3). Empty keeps every Team, by name.
	Query string
	// Mine keeps only the Teams the asking Account is on.
	Mine bool
	// Limit is the most Teams to return, from 1 to MaxTeamLimit.
	Limit int
	// After is the Next of the page before, for the same filter, or ""
	// for the first page.
	After string
	// CountOnly asks for the total alone: no Teams, no close matches and
	// no next page, as a toggle's count needs.
	CountOnly bool
}

// TeamList is one page of Teams.
type TeamList struct {
	Teams []Team
	// Total is how many Teams match the filter, on every page. It's 0
	// with close matches.
	Total int
	// Next is the cursor for the next page, or "" on the last one.
	Next string
	// CloseMatches is whether Teams are the Teams nearest to the search,
	// as nothing matches it (§5.2): up to search.CloseMatchLimit, never
	// paged.
	CloseMatches bool
}

// listCursor is where a page of a paged list ends: the last row's tier,
// role rank, folded name and ID, and which list it's of, so a cursor from
// another list, search or toggle is refused rather than read as a place in
// this one. The Teams list, the Members list and a Team's members all page
// by it; only a Team's members have a role rank, Team owners first.
type listCursor struct {
	List uint64    `json:"l"`
	Tier int       `json:"t,omitempty"`
	Role int       `json:"r,omitempty"`
	Name string    `json:"n"`
	ID   uuid.UUID `json:"i"`
}

// listKey identifies a Teams list: what was searched, and which Teams.
func listKey(q search.Query, f TeamFilter) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("teams\x00" + q.Text() + "\x00" + strconv.FormatBool(f.Mine)))
	return h.Sum64()
}

// listCursorOf accepts a cursor given out for list, whose role rank is at
// most maxRole, and whose name has at most maxName bytes.
func listCursorOf(list uint64, maxRole, maxName int) func(listCursor) bool {
	return func(c listCursor) bool {
		return c.ID != uuid.Nil && c.List == list && c.Tier >= search.TierExact && c.Tier <= search.TierOther &&
			c.Role >= 0 && c.Role <= maxRole && cursor.Text(c.Name, maxName)
	}
}

// maxTeamCursorName is the longest name a Teams list cursor may hold, in
// bytes: well over a Team name's 100 characters, lower-cased.
const maxTeamCursorName = 1000

// teamListRow is one row of the page query.
type teamListRow struct {
	ID          uuid.UUID `db:"id"`
	Name        string    `db:"name"`
	CreatedAt   time.Time `db:"created_at"`
	MemberCount int64     `db:"member_count"`
	MyRole      *string   `db:"my_role"`
	Tier        int       `db:"tier"`
	SortName    string    `db:"sort_name"`
}

// ListTeams lists a page of the Organization's Teams that match f: by
// name, or best match first when f has a search (§5.3). With a search that
// nothing matches, of search.CloseMatchMinLength characters or more, it
// lists the closest Teams instead. It returns
// ErrInvalidTeamFilter, wrapped with why, for a filter out of bounds, and
// ErrInvalidTeamCursor for an After it didn't give out for f.
func (s *Service) ListTeams(ctx context.Context, m Membership, f TeamFilter) (TeamList, error) {
	q, err := search.Parse(f.Query)
	if err != nil {
		return TeamList{}, fmt.Errorf("%w: %w", ErrInvalidTeamFilter, err)
	}
	list := listKey(q, f)
	after, err := pageAfter(f.Limit, MaxTeamLimit, f.After, listCursorOf(list, 0, maxTeamCursorName), ErrInvalidTeamFilter, ErrInvalidTeamCursor)
	if err != nil {
		return TeamList{}, err
	}

	var out TeamList
	// One snapshot, so the total, the page and what's read with it agree.
	err = pgx.BeginTxFunc(ctx, s.pool, snapshot, func(tx pgx.Tx) error {
		p, err := readPage(ctx, tx, buildTeamList(m, q, f), keysetRead[teamListRow, listCursor]{
			what: "Teams", q: q, after: after, limit: f.Limit, countOnly: f.CountOnly,
			next: func(r teamListRow) listCursor {
				return listCursor{List: list, Tier: r.Tier, Name: r.SortName, ID: r.ID}
			},
		})
		if err != nil {
			return err
		}
		out = TeamList{Total: p.Total, Next: p.Next, CloseMatches: p.CloseMatches, Teams: make([]Team, len(p.Rows))}
		if f.CountOnly {
			return nil
		}
		for i, r := range p.Rows {
			out.Teams[i] = teamFromRow(m, dbq.GetTeamRow{
				ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt, MemberCount: r.MemberCount, MyRole: r.MyRole,
			})
		}
		qtx := s.q.WithTx(tx)
		if err := addOwners(ctx, qtx, m.OrgID, out.Teams); err != nil {
			return err
		}
		return addMyRequests(ctx, qtx, m, out.Teams)
	})
	if err != nil {
		return TeamList{}, err
	}
	return out, nil
}

// teamListQuery is a Teams list's conditions and its tier, with their
// arguments.
type teamListQuery struct {
	// filter is the conditions but for the search's, and where all of them.
	filter, where []string
	tier          string
	// ranked is whether the list is ordered by tier, as with a search.
	ranked bool
	args   pgx.NamedArgs
}

// teamListFrom is the FROM clause of every Teams list query: each Team,
// with the asking Account's membership of it, if any.
const teamListFrom = `FROM teams t
LEFT JOIN team_members mine ON mine.team_id = t.id AND mine.account_id = @account_id`

func buildTeamList(m Membership, q search.Query, f TeamFilter) *teamListQuery {
	lq := &teamListQuery{args: pgx.NamedArgs{"org": m.OrgID, "account_id": m.AccountID}}
	lq.filter = []string{"t.organization_id = @org"}
	if f.Mine {
		lq.filter = append(lq.filter, "mine.account_id IS NOT NULL")
	}
	lq.where = lq.filter[:len(lq.filter):len(lq.filter)]
	if q.Empty() {
		return lq
	}
	lq.ranked = true
	// A Team's search_text is its name, folded, so it's the tier's too.
	lq.where = append(lq.where, q.Match("t.search_text", "word", lq.args))
	lq.tier = q.Tier("t.search_text", "typed", lq.args)
	return lq
}

func (lq *teamListQuery) namedArgs() pgx.NamedArgs { return lq.args }

func (lq *teamListQuery) countSQL() string {
	return "SELECT count(*)\n" + teamListFrom + "\nWHERE " + strings.Join(lq.where, "\n  AND ")
}

// pageSQL selects the rows of where, ordered by order, and then counts the
// members of only those it returns.
func pageSQL(where []string, columns, order string) string {
	return `SELECT p.id, p.name, p.created_at, p.my_role, p.tier, p.sort_name,
	(SELECT count(*) FROM team_members tm WHERE tm.team_id = p.id)::bigint AS member_count
FROM (
	SELECT t.id, t.name, t.created_at, mine.role::text AS my_role, ` + columns + `
	` + teamListFrom + `
	WHERE ` + strings.Join(where, "\n\t  AND ") + `
	ORDER BY ` + order + `
	LIMIT @limit
) p
ORDER BY ` + strings.ReplaceAll(order, "t.", "p.")
}

// pageQuery is the SQL of up to limit Teams after the cursor, in order: by
// tier with a search, then by name, then by ID. A Team's lower-case name is
// unique in its Organization, so the name orders them; the ID makes the
// order total whatever the collation. It adds its arguments to lq.args.
func (lq *teamListQuery) pageQuery(after *listCursor, limit int) string {
	where := lq.where[:len(lq.where):len(lq.where)]
	tier := strconv.Itoa(search.TierOther)
	order := "lower(t.name), t.id"
	if lq.ranked {
		tier = lq.tier
		order = "tier, " + order
	}
	if after != nil {
		lq.args["after_name"], lq.args["after_id"] = after.Name, after.ID
		key, at := "(lower(t.name), t.id)", "(@after_name::text, @after_id::uuid)"
		if lq.ranked {
			lq.args["after_tier"] = after.Tier
			key, at = "("+tier+", lower(t.name), t.id)", "(@after_tier::integer, @after_name::text, @after_id::uuid)"
		}
		where = append(where, key+" > "+at)
	}
	lq.args["limit"] = limit
	return pageSQL(where, tier+" AS tier, lower(t.name) AS sort_name", order)
}

// closeQuery is the SQL of the Teams nearest to q, nearest first: up to
// search.CloseMatchLimit, of those the filter keeps but for the search. It's
// to run in tx, whose close-match threshold it pins, and adds its arguments
// to lq.args.
func (lq *teamListQuery) closeQuery(ctx context.Context, tx pgx.Tx, q search.Query) (string, error) {
	cond, near, err := q.CloseMatch(ctx, tx, "t.search_text", "close", lq.args)
	if err != nil {
		return "", err
	}
	// The filter's own conditions, in place of the search's.
	where := append(lq.filter[:len(lq.filter):len(lq.filter)], cond)
	lq.args["limit"] = search.CloseMatchLimit
	return pageSQL(where, strconv.Itoa(search.TierOther)+" AS tier, lower(t.name) AS sort_name, "+near+" AS nearness",
		"nearness DESC, lower(t.name), t.id"), nil
}

// TeamSelection is which of the Organization's Teams a bulk action is of
// (bulk-actions.md §4): IDs ticked by hand, or, with Filter, every Team the
// Teams list holds for its search and toggle. Filter's Limit, After and
// CountOnly don't matter.
type TeamSelection struct {
	IDs    []uuid.UUID
	Filter *TeamFilter
}

// TeamsMatchingSQL is a query of the Teams sel holds, as the Teams list
// has them for m (ListTeams): with Filter, by the list's own conditions and
// in its own order, best match first with a search, then by name; by ID,
// those of m's Organization, by name. Each row is position, id and name,
// position counting from 1 in that order. Close matches, which the list
// shows when nothing matches a search, are never selected: all that match
// such a search is none. It fails with ErrInvalidTeamFilter, wrapped with
// why, for a search the list would refuse.
func TeamsMatchingSQL(m Membership, sel TeamSelection) (string, pgx.NamedArgs, error) {
	f := TeamFilter{}
	if sel.Filter != nil {
		f = *sel.Filter
	}
	q, err := search.Parse(f.Query)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", ErrInvalidTeamFilter, err)
	}
	lq := buildTeamList(m, q, f)
	where := lq.where[:len(lq.where):len(lq.where)]
	if sel.Filter == nil {
		lq.args["selected_ids"] = sel.IDs
		where = append(where, "t.id = ANY (@selected_ids::uuid[])")
	}
	order := "lower(t.name), t.id"
	if lq.ranked {
		order = lq.tier + ", " + order
	}
	return `SELECT row_number() OVER (ORDER BY ` + order + `)::integer AS position, t.id, t.name
` + teamListFrom + `
WHERE ` + strings.Join(where, "\n  AND "), lq.args, nil
}
