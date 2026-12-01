package tenancy

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// Member search (lists-at-scale.md §5.2, §6.5): the picker every form uses
// to find an Organization member, and the audit log's Actor filter. It
// matches by the one search's rules (internal/search), ranks the matches,
// and fills what's left of its few rows with close matches.

// Member search limits. A search's words are counted with one space
// between each, as search.Query.Text has them.
const (
	MinMemberSearchLength = 2
	MaxMemberSearchLength = search.MaxLength
	MaxMemberSearchLimit  = 20
)

// ErrInvalidMemberSearch means a member search's query, its words with one
// space between each, is shorter than MinMemberSearchLength or longer than
// MaxMemberSearchLength characters, or its limit isn't between 1 and
// MaxMemberSearchLimit.
var ErrInvalidMemberSearch = errors.New("invalid member search")

// FoundMember is who a member search found: only who they are (ADR-0012).
type FoundMember struct {
	ID          uuid.UUID `db:"id"`
	DisplayName string    `db:"display_name"`
	Email       *string   `db:"email"`
	Username    *string   `db:"username"`
}

// MemberSearchResult is what a member search found.
type MemberSearchResult struct {
	// Matches are the members that match the search, best first (§5.3).
	Matches []FoundMember
	// CloseMatches don't match it but are near it, nearest first: they
	// fill what's left of the limit (§5.2, "Pickers pad instead").
	CloseMatches []FoundMember
}

// SearchMembers finds the Organization's members whose display name, email
// or username has every word of query, ignoring case and accents, in any
// order: at most limit of them, and only who they are. Those whose name is
// what was typed come first, then those whose name starts with it, has a
// word that starts with it, or contains it, then the rest, each by name.
// When fewer than limit match and query has search.CloseMatchMinLength
// characters or more, it fills what's left with the members nearest to it.
// Any member may search, to pick people such as for a Team, without seeing
// the member directory (ADR-0012).
func (s *Service) SearchMembers(ctx context.Context, m Membership, query string, limit int) (MemberSearchResult, error) {
	q, err := search.Parse(query)
	if err != nil {
		return MemberSearchResult{}, ErrInvalidMemberSearch
	}
	if n := utf8.RuneCountInString(q.Text()); n < MinMemberSearchLength || n > MaxMemberSearchLength ||
		limit < 1 || limit > MaxMemberSearchLimit {
		return MemberSearchResult{}, ErrInvalidMemberSearch
	}
	var out MemberSearchResult
	// One snapshot, so a member is never both a match and a close match.
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		sql, args := memberSearchQuery(m.OrgID, q, limit)
		rows, err := tx.Query(ctx, sql, args)
		if err != nil {
			return fmt.Errorf("search members: %w", err)
		}
		out.Matches, err = pgx.CollectRows(rows, pgx.RowToStructByNameLax[FoundMember])
		if err != nil {
			return fmt.Errorf("search members: %w", err)
		}
		if len(out.Matches) >= limit || !q.CloseMatches() {
			return nil
		}
		found := make([]uuid.UUID, len(out.Matches))
		for i, r := range out.Matches {
			found[i] = r.ID
		}
		sql, args, err = closeMemberQuery(ctx, tx, m.OrgID, q, found, limit-len(out.Matches))
		if err != nil {
			return err
		}
		rows, err = tx.Query(ctx, sql, args)
		if err != nil {
			return fmt.Errorf("find the members close to the search: %w", err)
		}
		out.CloseMatches, err = pgx.CollectRows(rows, pgx.RowToStructByNameLax[FoundMember])
		if err != nil {
			return fmt.Errorf("find the members close to the search: %w", err)
		}
		return nil
	})
	if err != nil {
		return MemberSearchResult{}, err
	}
	return out, nil
}

// memberSearchFrom is the FROM and WHERE of a member search query that the
// trigram index narrows: the Organization's members' Accounts, which the
// planner may find by the index, among every Organization's.
const memberSearchFrom = `FROM organization_members om
	JOIN accounts a ON a.id = om.account_id
	WHERE om.organization_id = @org`

// memberSearchFromMembers is the FROM and WHERE of a member search query
// that the trigram index can't narrow, as no word has 3 characters: it
// reads the Organization's members, then each one's Account by its key.
// The index would return every Account of every Organization, so a search
// for "an" in an Organization of 20 would read a deployment's 20,000. The
// lateral subquery's OFFSET 0 keeps it from being joined any other way.
const memberSearchFromMembers = `FROM organization_members om
	CROSS JOIN LATERAL (
		SELECT a.id, a.display_name, a.email, a.username, a.search_text, a.search_name
		FROM accounts a WHERE a.id = om.account_id
		OFFSET 0
	) a
	WHERE om.organization_id = @org`

// memberSearchQuery is the SQL of up to limit of the Organization's
// members that match q, best first, then by folded name and ID. An
// Account's search_text is its name, email and username, so the tier reads
// its search_name, the name alone, folded (migration 00070).
func memberSearchQuery(org uuid.UUID, q search.Query, limit int) (string, pgx.NamedArgs) {
	args := pgx.NamedArgs{"org": org, "limit": limit}
	match := q.Match("a.search_text", "word", args)
	tier := q.Tier("a.search_name", "typed", args)
	from := memberSearchFromMembers
	if q.Narrows() {
		from = memberSearchFrom
	}
	return `SELECT a.id, a.display_name, a.email, a.username
	` + from + `
	  AND ` + match + `
	ORDER BY ` + tier + `, a.search_name, a.id
	LIMIT @limit`, args
}

// closeMemberQuery is the SQL of up to limit of the Organization's members
// nearest to q, nearest first, but for those in found. It's to run in tx,
// whose close-match threshold it pins.
func closeMemberQuery(ctx context.Context, tx pgx.Tx, org uuid.UUID, q search.Query, found []uuid.UUID, limit int) (string, pgx.NamedArgs, error) {
	args := pgx.NamedArgs{"org": org, "limit": limit, "found": found}
	cond, near, err := q.CloseMatch(ctx, tx, "a.search_text", "close", args)
	if err != nil {
		return "", nil, err
	}
	return `SELECT a.id, a.display_name, a.email, a.username
	` + memberSearchFrom + `
	  AND ` + cond + `
	  AND NOT (a.id = ANY(@found::uuid[]))
	ORDER BY ` + near + ` DESC, a.search_name, a.id
	LIMIT @limit`, args, nil
}
