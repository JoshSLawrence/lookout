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

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// The member directory (lists-at-scale.md §6.1): the Organization's
// members, a page at a time, by keyset cursor, searched and ranked by the
// one search (internal/search), with close matches when nothing matches.
// Only Organization admins see it (ADR-0012); anyone else finds people with
// SearchMembers.

// Bounds on listing members, as every paged list has them (§4.2).
const (
	// DefaultMemberLimit is how many members the API lists when the
	// request doesn't say.
	DefaultMemberLimit = 25
	// MaxMemberLimit is the most members ListMembers returns at once.
	MaxMemberLimit = 100
)

// maxMemberCursorName is the longest name a member list cursor may hold, in
// bytes. A display name comes from Entra, which keeps 256 characters, and
// folding can lengthen it, so it's well over what one can be.
const maxMemberCursorName = 4096

// ErrInvalidMemberFilter means a MemberFilter is out of bounds.
var ErrInvalidMemberFilter = errors.New("invalid member filter")

// ErrInvalidMemberCursor means a MemberFilter's After isn't a cursor
// ListMembers gave out for the same search.
var ErrInvalidMemberCursor = errors.New("invalid member cursor")

// MemberFilter chooses which of the Organization's members ListMembers
// returns.
type MemberFilter struct {
	// Query keeps the members whose display name, email or username has
	// every word of it, by the one search's rules: case and accents
	// ignored, words in any order. The best matches come first (§5.3).
	// Empty keeps every member, by name.
	Query string
	// Limit is the most members to return, from 1 to MaxMemberLimit.
	Limit int
	// After is the Next of the page before, for the same search, or "" for
	// the first page.
	After string
	// CountOnly asks for the total alone: no members, no close matches and
	// no next page.
	CountOnly bool
}

// MemberList is one page of members.
type MemberList struct {
	Members []dbq.GetMemberRow
	// Total is how many members match the filter, on every page. It's 0
	// with close matches.
	Total int
	// Next is the cursor for the next page, or "" on the last one.
	Next string
	// CloseMatches is whether Members are the members nearest to the
	// search, as nothing matches it (§5.2): up to search.CloseMatchLimit,
	// never paged.
	CloseMatches bool
}

// memberListKey identifies a member list: what was searched.
func memberListKey(q search.Query) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("members\x00" + q.Text()))
	return h.Sum64()
}

// memberListRow is one row of the page query.
type memberListRow struct {
	ID           uuid.UUID `db:"id"`
	DisplayName  string    `db:"display_name"`
	Email        *string   `db:"email"`
	Username     *string   `db:"username"`
	LastSignInAt time.Time `db:"last_sign_in_at"`
	Role         string    `db:"role"`
	JoinedAt     time.Time `db:"joined_at"`
	Tier         int       `db:"tier"`
	SortName     string    `db:"sort_name"`
}

// ListMembers lists a page of the Organization's members that match f: by
// folded display name, or best match first when f has a search (§5.3).
// With a search that nothing matches, of search.CloseMatchMinLength
// characters or more, it lists the closest members instead. Only
// Organization admins may (ADR-0012): anyone else gets ErrForbidden, before
// f is looked at. It returns ErrInvalidMemberFilter, wrapped with why, for a
// filter out of bounds, and ErrInvalidMemberCursor for an After it didn't
// give out for f's search.
func (s *Service) ListMembers(ctx context.Context, m Membership, f MemberFilter) (MemberList, error) {
	if !m.IsAdmin() {
		return MemberList{}, ErrForbidden
	}
	q, err := search.Parse(f.Query)
	if err != nil {
		return MemberList{}, fmt.Errorf("%w: %w", ErrInvalidMemberFilter, err)
	}
	if f.Limit < 1 || f.Limit > MaxMemberLimit {
		return MemberList{}, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalidMemberFilter, MaxMemberLimit)
	}
	list := memberListKey(q)
	var after *listCursor
	if f.After != "" {
		c, ok := decodeListCursor(f.After, list, search.TierOther, 0, maxMemberCursorName)
		if !ok {
			return MemberList{}, ErrInvalidMemberCursor
		}
		after = &c
	}

	var out MemberList
	// One snapshot, so the total and the page agree.
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		lq := buildMemberList(m.OrgID, q)
		if err := tx.QueryRow(ctx, lq.countSQL(), lq.args).Scan(&out.Total); err != nil {
			return fmt.Errorf("count members: %w", err)
		}
		out.Members = []dbq.GetMemberRow{}
		if f.CountOnly {
			return nil
		}
		var sql string
		if out.Total == 0 && after == nil && q.CloseMatches() {
			out.CloseMatches = true
			sql, err = lq.closeQuery(ctx, tx, q)
			if err != nil {
				return err
			}
		} else {
			sql = lq.pageQuery(after, f.Limit+1)
		}
		rows, err := tx.Query(ctx, sql, lq.args)
		if err != nil {
			return fmt.Errorf("list members: %w", err)
		}
		found, err := pgx.CollectRows(rows, pgx.RowToStructByName[memberListRow])
		if err != nil {
			return fmt.Errorf("list members: %w", err)
		}
		if !out.CloseMatches && len(found) > f.Limit {
			found = found[:f.Limit]
			last := found[len(found)-1]
			out.Next = listCursor{List: list, Tier: last.Tier, Name: last.SortName, ID: last.ID}.encode()
		}
		out.CloseMatches = out.CloseMatches && len(found) > 0
		out.Members = make([]dbq.GetMemberRow, len(found))
		for i, r := range found {
			out.Members[i] = dbq.GetMemberRow{
				ID: r.ID, DisplayName: r.DisplayName, Email: r.Email, Username: r.Username,
				LastSignInAt: r.LastSignInAt, Role: r.Role, JoinedAt: r.JoinedAt,
			}
		}
		return nil
	})
	if err != nil {
		return MemberList{}, err
	}
	return out, nil
}

// memberListColumns are what a page of members has of each, with the
// Account as a and its membership as om.
const memberListColumns = `a.id, a.display_name, a.email, a.username, a.last_sign_in_at, om.role, om.joined_at`

// memberListByIndex is the FROM and WHERE of a member list query that the
// trigram index narrows, as a word of the search has 3 characters or more:
// the Organization's members' Accounts, which the planner may find by the
// index, among every Organization's.
const memberListByIndex = `FROM organization_members om
	JOIN accounts a ON a.id = om.account_id
	WHERE om.organization_id = @org`

// memberListByMembers is the FROM and WHERE of a member list query that
// the trigram index can't narrow: with no search, or one whose words are
// all shorter than 3 characters. It reads the Organization's members, then
// each one's Account by its key, so it never reads more Accounts than the
// Organization has members, whatever the deployment has. The lateral
// subquery's OFFSET 0 keeps it from being joined any other way, such as by
// walking every Account in name order (lists-at-scale.md, "As built:
// slice 4").
const memberListByMembers = `FROM organization_members om
	CROSS JOIN LATERAL (
		SELECT a.id, a.display_name, a.email, a.username, a.last_sign_in_at, a.search_text, a.search_name
		FROM accounts a WHERE a.id = om.account_id
		OFFSET 0
	) a
	WHERE om.organization_id = @org`

// memberListQuery is a member list's FROM and conditions, its tier, and
// their arguments.
type memberListQuery struct {
	from  string
	where []string
	tier  string
	// ranked is whether the list is ordered by tier, as with a search.
	ranked bool
	args   pgx.NamedArgs
}

func buildMemberList(org uuid.UUID, q search.Query) *memberListQuery {
	lq := &memberListQuery{from: memberListByMembers, args: pgx.NamedArgs{"org": org}}
	if q.Empty() {
		return lq
	}
	lq.ranked = true
	if q.Narrows() {
		lq.from = memberListByIndex
	}
	// An Account's search_text is its name, email and username; the tier
	// reads search_name, its name alone, folded (migration 00070).
	lq.where = []string{q.Match("a.search_text", "word", lq.args)}
	lq.tier = q.Tier("a.search_name", "typed", lq.args)
	return lq
}

func (lq *memberListQuery) whereSQL(where []string) string {
	if len(where) == 0 {
		return ""
	}
	return "\n\t  AND " + strings.Join(where, "\n\t  AND ")
}

// countSQL counts the members that match. With no search, it's the
// Organization's memberships alone.
func (lq *memberListQuery) countSQL() string {
	if !lq.ranked {
		return "SELECT count(*) FROM organization_members om WHERE om.organization_id = @org"
	}
	return "SELECT count(*)\n\t" + lq.from + lq.whereSQL(lq.where)
}

// pageQuery is the SQL of up to limit members after the cursor, in order:
// by tier with a search, then by folded display name, then by ID, which
// makes the order total. It adds its arguments to lq.args.
func (lq *memberListQuery) pageQuery(after *listCursor, limit int) string {
	where := lq.where[:len(lq.where):len(lq.where)]
	tier := strconv.Itoa(search.TierOther)
	order := "a.search_name, a.id"
	if lq.ranked {
		tier = lq.tier
		order = "tier, " + order
	}
	if after != nil {
		lq.args["after_name"], lq.args["after_id"] = after.Name, after.ID
		key, at := "(a.search_name, a.id)", "(@after_name::text, @after_id::uuid)"
		if lq.ranked {
			lq.args["after_tier"] = after.Tier
			key, at = "("+tier+", a.search_name, a.id)", "(@after_tier::integer, @after_name::text, @after_id::uuid)"
		}
		where = append(where, key+" > "+at)
	}
	lq.args["limit"] = limit
	return `SELECT ` + memberListColumns + `, ` + tier + ` AS tier, a.search_name AS sort_name
	` + lq.from + lq.whereSQL(where) + `
	ORDER BY ` + order + `
	LIMIT @limit`
}

// closeQuery is the SQL of the members nearest to q, nearest first: up to
// search.CloseMatchLimit. It's to run in tx, whose close-match threshold it
// pins, and adds its arguments to lq.args.
func (lq *memberListQuery) closeQuery(ctx context.Context, tx pgx.Tx, q search.Query) (string, error) {
	cond, near, err := q.CloseMatch(ctx, tx, "a.search_text", "close", lq.args)
	if err != nil {
		return "", err
	}
	lq.args["limit"] = search.CloseMatchLimit
	return `SELECT ` + memberListColumns + `, ` + strconv.Itoa(search.TierOther) + ` AS tier, a.search_name AS sort_name
	` + memberListByIndex + `
	  AND ` + cond + `
	ORDER BY ` + near + ` DESC, a.search_name, a.id
	LIMIT @limit`, nil
}
