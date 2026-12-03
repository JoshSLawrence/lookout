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

// The Organization's Invitations (lists-at-scale.md §5.7, §9, slice 9): a
// page at a time, newest first, by keyset cursor, searched by email address
// by the one search (internal/search), with close matches when nothing
// matches. Only Organization admins see them.

// Bounds on listing Invitations, as every paged list has them (§4.2).
const (
	// DefaultInvitationLimit is how many Invitations the API lists when the
	// request doesn't say.
	DefaultInvitationLimit = 25
	// MaxInvitationLimit is the most Invitations ListInvitations returns at
	// once.
	MaxInvitationLimit = 100
)

// ErrInvalidInvitationFilter means an InvitationFilter is out of bounds.
var ErrInvalidInvitationFilter = errors.New("invalid Invitation filter")

// ErrInvalidInvitationCursor means an InvitationFilter's After isn't a
// cursor ListInvitations gave out for the same search.
var ErrInvalidInvitationCursor = errors.New("invalid Invitation cursor")

// InvitationFilter chooses which of the Organization's Invitations
// ListInvitations returns.
type InvitationFilter struct {
	// Query keeps the Invitations whose email address has every word of
	// it, by the one search's rules: case and accents ignored, words in any
	// order. The best matches come first (§5.3), each tier newest first.
	// Empty keeps every Invitation, newest first.
	Query string
	// Limit is the most Invitations to return, from 1 to
	// MaxInvitationLimit.
	Limit int
	// After is the Next of the page before, for the same search, or "" for
	// the first page.
	After string
	// CountOnly asks for the counts alone: no Invitations, no close
	// matches and no next page.
	CountOnly bool
}

// InvitationList is one page of Invitations.
type InvitationList struct {
	Invitations []dbq.GetInvitationRow
	// Total is how many Invitations match the filter, on every page. It's
	// 0 with close matches.
	Total int
	// Pending is how many of the Organization's Invitations are pending
	// and not yet expired, whatever the search: the Invitations tab's
	// count.
	Pending int
	// Next is the cursor for the next page, or "" on the last one.
	Next string
	// CloseMatches is whether Invitations are those nearest to the search,
	// as nothing matches it (§5.2): up to search.CloseMatchLimit, never
	// paged.
	CloseMatches bool
}

// invitationCursor is where a page of Invitations ends: the last row's
// tier, when it was sent first, and its ID, and which list it's of, so a
// cursor from another list or search is refused.
type invitationCursor struct {
	List uint64    `json:"l"`
	Tier int       `json:"t,omitempty"`
	At   time.Time `json:"a"`
	ID   uuid.UUID `json:"i"`
}

// invitationCursorOf accepts a cursor the Invitation list gave out for
// list.
func invitationCursorOf(list uint64) func(invitationCursor) bool {
	return func(c invitationCursor) bool {
		return c.ID != uuid.Nil && c.List == list && !c.At.IsZero() && c.Tier >= search.TierExact && c.Tier <= search.TierOther
	}
}

// invitationListKey identifies an Invitation list: what was searched.
func invitationListKey(q search.Query) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("invitations\x00" + q.Text()))
	return h.Sum64()
}

// invitationListRow is one row of the page query.
type invitationListRow struct {
	ID             uuid.UUID  `db:"id"`
	OrganizationID uuid.UUID  `db:"organization_id"`
	Email          string     `db:"email"`
	Status         string     `db:"status"`
	InvitedBy      uuid.UUID  `db:"invited_by"`
	CreatedAt      time.Time  `db:"created_at"`
	SentAt         time.Time  `db:"sent_at"`
	ExpiresAt      time.Time  `db:"expires_at"`
	RespondedAt    *time.Time `db:"responded_at"`
	RespondedBy    *uuid.UUID `db:"responded_by"`
	InvitedByName  string     `db:"invited_by_name"`
	Tier           int        `db:"tier"`
}

// ListInvitations lists a page of the Organization's Invitations that match
// f: newest first, or best match first when f has a search (§5.3). With a
// search that nothing matches, of search.CloseMatchMinLength characters or
// more, it lists the closest Invitations instead. Only Organization admins
// may: anyone else gets ErrForbidden, before f is looked at. It returns
// ErrInvalidInvitationFilter, wrapped with why, for a filter out of bounds,
// and ErrInvalidInvitationCursor for an After it didn't give out for f's
// search.
func (s *Service) ListInvitations(ctx context.Context, m Membership, f InvitationFilter) (InvitationList, error) {
	if !m.IsAdmin() {
		return InvitationList{}, ErrForbidden
	}
	q, err := search.Parse(f.Query)
	if err != nil {
		return InvitationList{}, fmt.Errorf("%w: %w", ErrInvalidInvitationFilter, err)
	}
	list := invitationListKey(q)
	after, err := pageAfter(f.Limit, MaxInvitationLimit, f.After, invitationCursorOf(list), ErrInvalidInvitationFilter, ErrInvalidInvitationCursor)
	if err != nil {
		return InvitationList{}, err
	}

	var out InvitationList
	// One snapshot, so the counts and the page agree.
	err = pgx.BeginTxFunc(ctx, s.pool, snapshot, func(tx pgx.Tx) error {
		lq := buildInvitationList(m.OrgID, q)
		var pending int
		if err := tx.QueryRow(ctx, invitationsPendingSQL, lq.args).Scan(&pending); err != nil {
			return fmt.Errorf("count pending Invitations: %w", err)
		}
		p, err := readPage(ctx, tx, lq, keysetRead[invitationListRow, invitationCursor]{
			what: "Invitations", q: q, after: after, limit: f.Limit, countOnly: f.CountOnly,
			next: func(r invitationListRow) invitationCursor {
				return invitationCursor{List: list, Tier: r.Tier, At: r.CreatedAt, ID: r.ID}
			},
		})
		if err != nil {
			return err
		}
		out = InvitationList{
			Total: p.Total, Pending: pending, Next: p.Next, CloseMatches: p.CloseMatches,
			Invitations: make([]dbq.GetInvitationRow, len(p.Rows)),
		}
		for i, r := range p.Rows {
			out.Invitations[i] = dbq.GetInvitationRow{
				ID: r.ID, OrganizationID: r.OrganizationID, Email: r.Email, Status: r.Status, InvitedBy: r.InvitedBy,
				CreatedAt: r.CreatedAt, SentAt: r.SentAt, ExpiresAt: r.ExpiresAt, RespondedAt: r.RespondedAt,
				RespondedBy: r.RespondedBy, InvitedByName: r.InvitedByName,
			}
		}
		return nil
	})
	if err != nil {
		return InvitationList{}, err
	}
	return out, nil
}

// invitationsPendingSQL counts the Organization's pending Invitations that
// haven't expired, by the partial index of its pending ones.
const invitationsPendingSQL = `SELECT count(*) FROM invitations i
	WHERE i.organization_id = @org AND i.status = 'pending' AND i.expires_at > now()`

// invitationListColumns are what a page of Invitations has of each, with
// the Invitation as i and who sent it as inviter.
const invitationListColumns = `i.id, i.organization_id, i.email, i.status, i.invited_by, i.created_at, i.sent_at,
	i.expires_at, i.responded_at, i.responded_by, inviter.display_name AS invited_by_name`

// invitationListFrom is the FROM and WHERE of an Invitation list: the
// Organization's own, by the index on its Invitations, newest first
// (migration 00075), each with who sent it, by key.
const invitationListFrom = `FROM invitations i
	JOIN accounts inviter ON inviter.id = i.invited_by
	WHERE i.organization_id = @org`

// invitationSearchFrom is invitationListFrom for a search: each
// Invitation's address is folded once a row, in the lateral subquery, whose
// OFFSET 0 keeps it a subquery. A search compares the Organization's
// Invitations one by one, as there's no trigram index on them, so it never
// reads another Organization's.
const invitationSearchFrom = `FROM invitations i
	JOIN accounts inviter ON inviter.id = i.invited_by
	CROSS JOIN LATERAL (SELECT search_fold(i.email) AS search_text OFFSET 0) f
	WHERE i.organization_id = @org`

// invitationListQuery is an Invitation list's FROM and conditions, its
// tier, and their arguments.
type invitationListQuery struct {
	from  string
	where []string
	tier  string
	// ranked is whether the list is ordered by tier, as with a search.
	ranked bool
	args   pgx.NamedArgs
}

func buildInvitationList(org uuid.UUID, q search.Query) *invitationListQuery {
	lq := &invitationListQuery{from: invitationListFrom, args: pgx.NamedArgs{"org": org}}
	if q.Empty() {
		return lq
	}
	lq.ranked = true
	lq.from = invitationSearchFrom
	lq.where = []string{q.Match("f.search_text", "word", lq.args)}
	lq.tier = q.Tier("f.search_text", "typed", lq.args)
	return lq
}

func (lq *invitationListQuery) namedArgs() pgx.NamedArgs { return lq.args }

// countSQL counts the Invitations that match. With no search, it's the
// Organization's Invitations alone, by the index.
func (lq *invitationListQuery) countSQL() string {
	if !lq.ranked {
		return "SELECT count(*) FROM invitations i WHERE i.organization_id = @org"
	}
	return "SELECT count(*)\n\t" + lq.from + andWhere(lq.where)
}

// pageQuery is the SQL of up to limit Invitations after the cursor, in
// order: by tier with a search, then newest first, then by ID, newest
// first too, which makes the order total. It adds its arguments to lq.args.
func (lq *invitationListQuery) pageQuery(after *invitationCursor, limit int) string {
	where := lq.where[:len(lq.where):len(lq.where)]
	tier := strconv.Itoa(search.TierOther)
	order := "i.created_at DESC, i.id DESC"
	if lq.ranked {
		tier = lq.tier
		order = "tier, " + order
	}
	if after != nil {
		lq.args["after_at"], lq.args["after_id"] = after.At, after.ID
		older := "(i.created_at, i.id) < (@after_at::timestamptz, @after_id::uuid)"
		if lq.ranked {
			lq.args["after_tier"] = after.Tier
			older = "(" + tier + " > @after_tier::integer OR (" + tier + " = @after_tier::integer AND " + older + "))"
		}
		where = append(where, older)
	}
	lq.args["limit"] = limit
	return `SELECT ` + invitationListColumns + `, ` + tier + ` AS tier
	` + lq.from + andWhere(where) + `
	ORDER BY ` + order + `
	LIMIT @limit`
}

// closeQuery is the SQL of the Invitations nearest to q, nearest first: up
// to search.CloseMatchLimit. It's to run in tx, whose close-match threshold
// it pins, and adds its arguments to lq.args.
func (lq *invitationListQuery) closeQuery(ctx context.Context, tx pgx.Tx, q search.Query) (string, error) {
	cond, near, err := q.CloseMatch(ctx, tx, "f.search_text", "close", lq.args)
	if err != nil {
		return "", err
	}
	lq.args["limit"] = search.CloseMatchLimit
	return `SELECT ` + invitationListColumns + `, ` + strconv.Itoa(search.TierOther) + ` AS tier
	` + invitationSearchFrom + `
	  AND ` + cond + `
	ORDER BY ` + near + ` DESC, i.created_at DESC, i.id DESC
	LIMIT @limit`, nil
}
