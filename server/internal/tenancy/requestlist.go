package tenancy

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// Requests (lists-at-scale.md §6.4): claim requests, Membership requests
// and Transfer requests in one list, by tab, a page at a time, by keyset
// cursor, with true counts. Who sees which request is exactly as the lists
// by kind have it (claims.Service.List, ListMembershipRequests): an
// Organization admin sees every one; anyone else the claim requests of the
// Teams they're on, the Transfer requests from or to them, the Membership
// requests to join the Teams they're a Team owner of, and their own. Who
// may decide one is as those lists say too: an Organization admin decides
// any pending request, a Team owner the requests to join their Team and
// the Transfer requests to it.

// Bounds on listing requests, as every paged list has them (§4.2).
const (
	// DefaultRequestLimit is how many requests the API lists when the
	// request doesn't say.
	DefaultRequestLimit = 25
	// MaxRequestLimit is the most requests ListRequests returns at once,
	// and the most the lists by kind return through the API.
	MaxRequestLimit = 100
)

// ErrInvalidRequestFilter means a RequestFilter is out of bounds.
var ErrInvalidRequestFilter = errors.New("invalid request filter")

// ErrInvalidRequestCursor means a RequestFilter's After isn't a cursor
// ListRequests gave out for the same tab, filters and search.
var ErrInvalidRequestCursor = errors.New("invalid request cursor")

// RequestTab is one of the Requests view's lists.
type RequestTab string

const (
	// TabDecide is the pending requests the Account may approve or deny,
	// oldest first.
	TabDecide RequestTab = "decide"
	// TabYours is the pending requests the Account submitted, which are
	// those it may cancel, oldest first.
	TabYours RequestTab = "yours"
	// TabTeams is the pending requests the Account sees but may neither
	// decide nor cancel: its Teams' others, oldest first.
	TabTeams RequestTab = "teams"
	// TabDecided is the approved, denied and cancelled requests the
	// Account sees, newest decision first.
	TabDecided RequestTab = "decided"
)

// RequestTabs are every tab, in the view's order.
var RequestTabs = []RequestTab{TabDecide, TabYours, TabTeams, TabDecided}

// tabSeen isn't a tab: it's every request the Account sees, pending or
// not, whichever tab it's on, in To decide's order, which a bulk action's
// selection by ID is of (RequestsMatchingSQL).
const tabSeen RequestTab = "seen"

func (t RequestTab) valid() bool {
	switch t {
	case TabDecide, TabYours, TabTeams, TabDecided:
		return true
	}
	return false
}

// RequestKind is what a request asks for.
type RequestKind string

const (
	// KindClaim is a Team's claim request for an app registration.
	KindClaim RequestKind = "claim"
	// KindMembership is a member's request to join a Team.
	KindMembership RequestKind = "membership"
	// KindTransfer is a Team's Transfer request, for another Team to take
	// an app registration it claims (#408).
	KindTransfer RequestKind = "transfer"
)

// requestKinds are every kind, in the order a tie in time is broken by.
var requestKinds = []RequestKind{KindClaim, KindMembership, KindTransfer}

// RequestFilter chooses which requests ListRequests and CountRequests
// return.
type RequestFilter struct {
	// Tab is the list. ListRequests needs one; CountRequests counts each.
	Tab RequestTab
	// Kind keeps only requests of that kind; "" keeps every kind.
	Kind RequestKind
	// TeamID, if set, keeps only requests for that Team, to join it, or to
	// transfer from it or to it.
	TeamID *uuid.UUID
	// Query keeps the requests whose requester's display name, Team name,
	// or app registration's name or application (client) ID has every word
	// of it, by the one search's rules: case and accents ignored, words in
	// any order. It narrows the tab's order rather than ranking it.
	Query string
	// Limit is the most requests to return, from 1 to MaxRequestLimit.
	Limit int
	// After is the Next of the page before, for the same tab, filters and
	// search, or "" for the first page.
	After string
	// CountOnly asks for the total alone: no requests, no close matches
	// and no next page.
	CountOnly bool
}

// ListedRequest is one request of a list: a claim request, a Membership
// request or a Transfer request, as the lists by kind give them, so the
// API answers each as it does there.
type ListedRequest struct {
	Kind RequestKind
	// Claim is set for a claim request. Its CanDecide is the Account's to
	// work out as the claim request list does: Organization admins only.
	Claim *dbq.ListClaimRequestsRow
	// Membership is set for a Membership request.
	Membership *MembershipRequest
	// Transfer is set for a Transfer request.
	Transfer *TransferRequest
}

// ID is the request's ID.
func (r ListedRequest) ID() uuid.UUID {
	switch {
	case r.Claim != nil:
		return r.Claim.ID
	case r.Transfer != nil:
		return r.Transfer.ID
	}
	return r.Membership.ID
}

// TransferRequest is a Transfer request as people see it (#408), with
// what the acting Account may do with it.
type TransferRequest struct {
	ID, AppRegistrationID, AppID, EntraTenantID uuid.UUID
	AppRegistrationName                         string
	// FromTeamID and ToTeamID are nil once their Team is deleted, and the
	// names keep what they were called.
	FromTeamID, ToTeamID     *uuid.UUID
	FromTeamName, ToTeamName string
	RequestedBy              *uuid.UUID
	RequestedByName          *string
	Note                     *string
	Status                   string
	CreatedAt                time.Time
	DecidedAt                *time.Time
	DecidedBy                *uuid.UUID
	DecidedByName            *string
	Reason                   *string
	Automatic                bool
	// CanDecide is whether the Account may accept or decline it now: a
	// Team owner of the receiving Team or an Organization admin, while
	// it's pending. CanCancel is whether it may cancel it now: its sender,
	// a Team owner of the giving Team or an Organization admin.
	CanDecide, CanCancel bool
}

// SetRights works out CanDecide and CanCancel for the member m, a Team
// owner of the Teams owned.
func (t *TransferRequest) SetRights(m Membership, owned []uuid.UUID) {
	sc := requestScope{account: m.AccountID, admin: m.IsAdmin(), owned: owned}
	t.CanDecide, t.CanCancel = sc.transferRights(t.Status == RequestPending, t.FromTeamID, t.ToTeamID, t.RequestedBy)
}

// transferRights is what the Account may do with a Transfer request:
// decide it, as a Team owner of the receiving Team or an Organization
// admin, and cancel it, as its sender, a Team owner of the giving Team or
// an Organization admin, while it's pending.
func (sc requestScope) transferRights(pending bool, from, to, requestedBy *uuid.UUID) (decide, cancel bool) {
	if !pending {
		return false, false
	}
	mine := requestedBy != nil && *requestedBy == sc.account
	return sc.admin || sc.ownsTeam(to), sc.admin || mine || sc.ownsTeam(from)
}

// RequestList is one page of requests.
type RequestList struct {
	Requests []ListedRequest
	// Total is how many requests on the tab match the filter, on every
	// page. It's 0 with close matches.
	Total int
	// Next is the cursor for the next page, or "" on the last one.
	Next string
	// CloseMatches is whether Requests are the requests nearest to the
	// search, as nothing matches it (§5.2): up to search.CloseMatchLimit,
	// never paged.
	CloseMatches bool
}

// RequestCounts is how many requests are on each tab.
type RequestCounts struct {
	ToDecide, Yours, Teams, Decided int
}

// requestCursor is where a page of requests ends: the last row's time (when
// it was submitted, or decided on Decided), its kind and its ID, and which
// list it's of, so a cursor from another tab, filter or search is refused
// rather than read as a place in this one.
type requestCursor struct {
	List uint64    `json:"l"`
	At   time.Time `json:"a"`
	Kind int       `json:"k,omitempty"`
	ID   uuid.UUID `json:"i"`
}

// requestCursorOf accepts a cursor the request list gave out for list.
func requestCursorOf(list uint64) func(requestCursor) bool {
	return func(c requestCursor) bool {
		return c.ID != uuid.Nil && c.List == list && !c.At.IsZero() && c.Kind >= 0 && c.Kind < len(requestKinds)
	}
}

// requestListKey identifies a request list: the tab, its filters and what
// was searched.
func requestListKey(f RequestFilter, q search.Query) uint64 {
	team := ""
	if f.TeamID != nil {
		team = f.TeamID.String()
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte("requests\x00" + string(f.Tab) + "\x00" + string(f.Kind) + "\x00" + team + "\x00" + q.Text()))
	return h.Sum64()
}

// checkRequestFilter checks what ListRequests and CountRequests share: the
// kind and the search.
func checkRequestFilter(f RequestFilter) (search.Query, error) {
	if f.Kind != "" && f.Kind != KindClaim && f.Kind != KindMembership && f.Kind != KindTransfer {
		return search.Query{}, fmt.Errorf("%w: kind must be claim, membership or transfer", ErrInvalidRequestFilter)
	}
	q, err := search.Parse(f.Query)
	if err != nil {
		return search.Query{}, fmt.Errorf("%w: %w", ErrInvalidRequestFilter, err)
	}
	return q, nil
}

// ListRequests lists a page of the requests on f's tab that the Account
// may see and that match f: pending ones oldest first, decided ones newest
// decision first. A search narrows that order rather than ranking it, as
// the tab's order is what it's for. With a search that nothing matches, of
// search.CloseMatchMinLength characters or more, it lists the closest
// requests on the tab instead. It returns ErrInvalidRequestFilter, wrapped
// with why, for a filter out of bounds, and ErrInvalidRequestCursor for an
// After it didn't give out for this tab, f's filters and its search.
func (s *Service) ListRequests(ctx context.Context, m Membership, f RequestFilter) (RequestList, error) {
	if !f.Tab.valid() {
		return RequestList{}, fmt.Errorf("%w: tab must be decide, yours, teams or decided", ErrInvalidRequestFilter)
	}
	q, err := checkRequestFilter(f)
	if err != nil {
		return RequestList{}, err
	}
	list := requestListKey(f, q)
	after, err := pageAfter(f.Limit, MaxRequestLimit, f.After, requestCursorOf(list), ErrInvalidRequestFilter, ErrInvalidRequestCursor)
	if err != nil {
		return RequestList{}, err
	}

	var out RequestList
	// One snapshot, so the Account's Teams, the total and the page agree.
	err = pgx.BeginTxFunc(ctx, s.pool, snapshot, func(tx pgx.Tx) error {
		sc, err := readRequestScope(ctx, s.q.WithTx(tx), m)
		if err != nil {
			return err
		}
		p, err := readPage(ctx, tx, buildRequestList(sc, f.Tab, f.Kind, f.TeamID, q), keysetRead[requestListRow, requestCursor]{
			what: "requests", q: q, after: after, limit: f.Limit, countOnly: f.CountOnly,
			next: func(r requestListRow) requestCursor {
				return requestCursor{List: list, At: r.SortAt, Kind: r.KindRank, ID: r.ID}
			},
		})
		if err != nil {
			return err
		}
		out = RequestList{Total: p.Total, Next: p.Next, CloseMatches: p.CloseMatches, Requests: make([]ListedRequest, len(p.Rows))}
		for i, r := range p.Rows {
			out.Requests[i] = r.listed(sc)
		}
		return nil
	})
	if err != nil {
		return RequestList{}, err
	}
	return out, nil
}

// CountRequests counts the requests on each tab that the Account may see
// and that match f's kind, Team and search, as ListRequests would total
// them: for the tabs, the sidebar, the Overview and a Team's join line.
// f's Tab, Limit, After and CountOnly are ignored. It returns
// ErrInvalidRequestFilter, wrapped with why, for a filter out of bounds.
func (s *Service) CountRequests(ctx context.Context, m Membership, f RequestFilter) (RequestCounts, error) {
	q, err := checkRequestFilter(f)
	if err != nil {
		return RequestCounts{}, err
	}
	var out RequestCounts
	err = pgx.BeginTxFunc(ctx, s.pool, snapshot, func(tx pgx.Tx) error {
		sc, err := readRequestScope(ctx, s.q.WithTx(tx), m)
		if err != nil {
			return err
		}
		for tab, n := range map[RequestTab]*int{TabDecide: &out.ToDecide, TabYours: &out.Yours, TabTeams: &out.Teams, TabDecided: &out.Decided} {
			lq := buildRequestList(sc, tab, f.Kind, f.TeamID, q)
			if err := tx.QueryRow(ctx, lq.countSQL(), lq.args).Scan(n); err != nil {
				return fmt.Errorf("count requests: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return RequestCounts{}, err
	}
	return out, nil
}

// requestScope is who's asking, as the lists by kind scope what they see:
// an Organization admin, or the Teams the Account is on, for claim
// requests, and those it's a Team owner of, for Membership requests.
type requestScope struct {
	org, account uuid.UUID
	admin        bool
	// teams are the Teams the Account is on, and owned those it's a Team
	// owner of. Neither is read for an Organization admin.
	teams, owned []uuid.UUID
}

func readRequestScope(ctx context.Context, q *dbq.Queries, m Membership) (requestScope, error) {
	sc := requestScope{org: m.OrgID, account: m.AccountID, admin: m.IsAdmin(), teams: []uuid.UUID{}, owned: []uuid.UUID{}}
	if sc.admin {
		return sc, nil
	}
	teams, err := q.ListAccountTeamIDs(ctx, dbq.ListAccountTeamIDsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return sc, fmt.Errorf("list your Teams: %w", err)
	}
	owned, err := q.ListOwnedTeamIDs(ctx, dbq.ListOwnedTeamIDsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return sc, fmt.Errorf("list the Teams you own: %w", err)
	}
	sc.teams = append(sc.teams, teams...)
	sc.owned = append(sc.owned, owned...)
	return sc, nil
}

// ownsTeam reports whether the Account is a Team owner of the Team.
func (sc requestScope) ownsTeam(team *uuid.UUID) bool {
	if team == nil {
		return false
	}
	for _, t := range sc.owned {
		if t == *team {
			return true
		}
	}
	return false
}

// requestListRow is one row of the page query: every kind's columns, those
// of the other kinds NULL. A Transfer request's Team is its receiving
// Team, and FromTeam its giving Team.
type requestListRow struct {
	Kind                string     `db:"kind"`
	KindRank            int        `db:"kind_rank"`
	SortAt              time.Time  `db:"sort_at"`
	ID                  uuid.UUID  `db:"id"`
	TeamID              *uuid.UUID `db:"team_id"`
	TeamName            string     `db:"team_name"`
	RequestedBy         *uuid.UUID `db:"requested_by"`
	Text                *string    `db:"text"`
	Status              string     `db:"status"`
	CreatedAt           time.Time  `db:"created_at"`
	DecidedAt           *time.Time `db:"decided_at"`
	DecidedBy           *uuid.UUID `db:"decided_by"`
	Reason              *string    `db:"reason"`
	Automatic           bool       `db:"automatic"`
	RequestedByName     *string    `db:"requested_by_name"`
	DecidedByName       *string    `db:"decided_by_name"`
	AppRegistrationID   *uuid.UUID `db:"app_registration_id"`
	AppRegistrationName *string    `db:"app_registration_name"`
	AppID               *uuid.UUID `db:"app_id"`
	EntraTenantID       *uuid.UUID `db:"entra_tenant_id"`
	FromTeamID          *uuid.UUID `db:"from_team_id"`
	FromTeamName        *string    `db:"from_team_name"`
}

// listed is the row as the lists by kind give it, with what the Account
// may do with a Membership request worked out as ListMembershipRequests
// does.
func (r requestListRow) listed(sc requestScope) ListedRequest {
	if RequestKind(r.Kind) == KindTransfer {
		t := &TransferRequest{
			ID: r.ID, FromTeamID: r.FromTeamID, ToTeamID: r.TeamID, ToTeamName: r.TeamName, RequestedBy: r.RequestedBy,
			RequestedByName: r.RequestedByName, Note: r.Text, Status: r.Status, CreatedAt: r.CreatedAt, DecidedAt: r.DecidedAt,
			DecidedBy: r.DecidedBy, DecidedByName: r.DecidedByName, Reason: r.Reason, Automatic: r.Automatic,
		}
		if r.FromTeamName != nil {
			t.FromTeamName = *r.FromTeamName
		}
		if r.AppRegistrationID != nil {
			t.AppRegistrationID = *r.AppRegistrationID
		}
		if r.AppRegistrationName != nil {
			t.AppRegistrationName = *r.AppRegistrationName
		}
		if r.AppID != nil {
			t.AppID = *r.AppID
		}
		if r.EntraTenantID != nil {
			t.EntraTenantID = *r.EntraTenantID
		}
		t.CanDecide, t.CanCancel = sc.transferRights(r.Status == RequestPending, t.FromTeamID, t.ToTeamID, t.RequestedBy)
		return ListedRequest{Kind: KindTransfer, Transfer: t}
	}
	if RequestKind(r.Kind) == KindClaim {
		c := &dbq.ListClaimRequestsRow{
			ID: r.ID, TeamID: r.TeamID, TeamName: r.TeamName, RequestedBy: r.RequestedBy, Status: r.Status,
			CreatedAt: r.CreatedAt, DecidedAt: r.DecidedAt, DecidedBy: r.DecidedBy, Reason: r.Reason, Automatic: r.Automatic,
			RequestedByName: r.RequestedByName, DecidedByName: r.DecidedByName,
		}
		if r.Text != nil {
			c.Justification = *r.Text
		}
		if r.AppRegistrationID != nil {
			c.AppRegistrationID = *r.AppRegistrationID
		}
		if r.AppRegistrationName != nil {
			c.AppRegistrationName = *r.AppRegistrationName
		}
		if r.AppID != nil {
			c.AppID = *r.AppID
		}
		if r.EntraTenantID != nil {
			c.EntraTenantID = *r.EntraTenantID
		}
		return ListedRequest{Kind: KindClaim, Claim: c}
	}
	pending := r.Status == RequestPending
	return ListedRequest{Kind: KindMembership, Membership: &MembershipRequest{
		ListMembershipRequestsRow: dbq.ListMembershipRequestsRow{
			ID: r.ID, TeamID: r.TeamID, TeamName: r.TeamName, RequestedBy: r.RequestedBy, Message: r.Text, Status: r.Status,
			CreatedAt: r.CreatedAt, DecidedAt: r.DecidedAt, DecidedBy: r.DecidedBy, Reason: r.Reason, Automatic: r.Automatic,
			RequestedByName: r.RequestedByName, DecidedByName: r.DecidedByName,
		},
		CanDecide: pending && (sc.admin || sc.ownsTeam(r.TeamID)),
		CanCancel: pending && r.RequestedBy != nil && *r.RequestedBy == sc.account,
	}}
}

// requestListQuery is a request list's branches, one a kind, its order and
// its arguments.
type requestListQuery struct {
	branches []requestBranch
	// decided is whether it's the Decided tab, newest decision first;
	// otherwise oldest submitted first.
	decided bool
	// searched is whether rows must match a search, on search_text.
	searched bool
	match    string
	args     pgx.NamedArgs
}

// requestBranch is one kind's part of a request list.
type requestBranch struct {
	kind RequestKind
	// where is its conditions: the Organization, the tab, and the Team.
	where []string
}

// The SQL each kind's branch reads, with the request as r. Each reads the
// Organization's own requests by their Organization's indexes, pending or
// decided, and each one's requester, decider and app registration by key.
// team is its Team and the Team's name, as team_id and team_name: a
// Transfer request's is its receiving Team; and teamMatch is its condition
// for being one Team's, with @team.
var requestBranchSQL = map[RequestKind]struct {
	from, team, columns, searchText, teamMatch string
}{
	KindClaim: {
		from: `FROM claim_requests r
		JOIN app_registrations a ON a.id = r.app_registration_id AND a.organization_id = r.organization_id
		LEFT JOIN accounts requester ON requester.id = r.requested_by
		LEFT JOIN accounts decider ON decider.id = r.decided_by`,
		team: "r.team_id, r.team_name",
		columns: `r.justification AS text,
		r.app_registration_id, a.display_name AS app_registration_name, a.app_id, a.entra_tenant_id,
		NULL::uuid AS from_team_id, NULL::text AS from_team_name`,
		teamMatch: "r.team_id = @team",
		// The requester's name, the Team's, and the app registration's name
		// and application ID, each folded: a word can't run across two, as
		// none has a space at either end.
		searchText: `concat_ws(' ', requester.search_name, search_fold(r.team_name), a.search_text)`,
	},
	KindMembership: {
		from: `FROM membership_requests r
		LEFT JOIN accounts requester ON requester.id = r.requested_by
		LEFT JOIN accounts decider ON decider.id = r.decided_by`,
		team: "r.team_id, r.team_name",
		columns: `r.message AS text,
		NULL::uuid AS app_registration_id, NULL::text AS app_registration_name, NULL::uuid AS app_id, NULL::uuid AS entra_tenant_id,
		NULL::uuid AS from_team_id, NULL::text AS from_team_name`,
		searchText: `concat_ws(' ', requester.search_name, search_fold(r.team_name))`,
		teamMatch:  "r.team_id = @team",
	},
	KindTransfer: {
		from: `FROM transfer_requests r
		JOIN app_registrations a ON a.id = r.app_registration_id AND a.organization_id = r.organization_id
		LEFT JOIN accounts requester ON requester.id = r.requested_by
		LEFT JOIN accounts decider ON decider.id = r.decided_by`,
		team: "r.to_team_id AS team_id, r.to_team_name AS team_name",
		columns: `r.note AS text,
		r.app_registration_id, a.display_name AS app_registration_name, a.app_id, a.entra_tenant_id,
		r.from_team_id, r.from_team_name`,
		searchText: `concat_ws(' ', requester.search_name, search_fold(r.from_team_name), search_fold(r.to_team_name), a.search_text)`,
		teamMatch:  "(r.from_team_id = @team OR r.to_team_id = @team)",
	},
}

// buildRequestList is the request list of one tab for sc, of one kind or
// both, for one Team or every one, and searched for q.
//
// Which requests are on a tab is the lists by kind's partition, as the
// Requests view had it before it paged: To decide is the pending ones the
// Account may decide; Yours the pending ones it submitted; Teams the
// pending ones it sees and may neither decide nor cancel; Decided the rest
// it sees. An Organization admin sees and decides every request. Anyone
// else sees the claim requests of the Teams they're on, and decides none;
// sees the Transfer requests from or to the Teams they're on, and decides
// those to the Teams they're a Team owner of; sees and decides the
// Membership requests to join the Teams they're a Team owner of; and sees
// their own.
func buildRequestList(sc requestScope, tab RequestTab, kind RequestKind, team *uuid.UUID, q search.Query) *requestListQuery {
	lq := &requestListQuery{decided: tab == TabDecided, args: pgx.NamedArgs{"org": sc.org, "me": sc.account}}
	mine := "coalesce(r.requested_by = @me, false)"
	for _, k := range requestKinds {
		if kind != "" && kind != k {
			continue
		}
		visible, decides := "true", "true"
		if !sc.admin {
			switch k {
			case KindClaim:
				lq.args["teams"] = sc.teams
				visible = "(coalesce(r.team_id = ANY (@teams::uuid[]), false) OR " + mine + ")"
				decides = "false"
			case KindMembership:
				lq.args["owned"] = sc.owned
				decides = "coalesce(r.team_id = ANY (@owned::uuid[]), false)"
				visible = "(" + decides + " OR " + mine + ")"
			case KindTransfer:
				lq.args["teams"], lq.args["owned"] = sc.teams, sc.owned
				decides = "coalesce(r.to_team_id = ANY (@owned::uuid[]), false)"
				visible = "(coalesce(r.from_team_id = ANY (@teams::uuid[]), false) OR coalesce(r.to_team_id = ANY (@teams::uuid[]), false) OR " +
					mine + ")"
			}
		}
		// The status is said as the Organization's partial indexes say it,
		// so the planner can read them.
		where := []string{"r.organization_id = @org"}
		switch tab {
		case TabDecide:
			where = append(where, "r.status = 'pending'", visible, decides)
		case TabYours:
			where = append(where, "r.status = 'pending'", visible, mine)
		case TabTeams:
			where = append(where, "r.status = 'pending'", visible, "NOT "+decides, "NOT "+mine)
		case TabDecided:
			where = append(where, "r.status <> 'pending'", visible)
		case tabSeen:
			where = append(where, visible)
		}
		if team != nil {
			lq.args["team"] = *team
			where = append(where, requestBranchSQL[k].teamMatch)
		}
		lq.branches = append(lq.branches, requestBranch{kind: k, where: where})
	}
	if !q.Empty() {
		lq.searched = true
		lq.match = q.Match("rq.search_text", "word", lq.args)
	}
	return lq
}

// sortAt is the time a tab orders by: when a request was decided, on
// Decided, else when it was submitted.
func (lq *requestListQuery) sortAt() string {
	if lq.decided {
		return "r.decided_at"
	}
	return "r.created_at"
}

// union is the branches as one subquery, rq, each selecting columns, which
// may name searchText's text as search_text, and sort_at, the tab's time.
func (lq *requestListQuery) union(columns func(k RequestKind) string) string {
	parts := make([]string, 0, len(lq.branches))
	for _, b := range lq.branches {
		cols := columns(b.kind)
		if lq.searched {
			cols += ", " + requestBranchSQL[b.kind].searchText + " AS search_text"
		}
		parts = append(parts, "SELECT "+cols+"\n\t\t"+requestBranchSQL[b.kind].from+
			"\n\t\tWHERE "+strings.Join(b.where, "\n\t\t  AND "))
	}
	return "(\n\t\t" + strings.Join(parts, "\n\t\tUNION ALL\n\t\t") + "\n\t) rq"
}

// countSQL counts the requests that match.
func (lq *requestListQuery) namedArgs() pgx.NamedArgs { return lq.args }

func (lq *requestListQuery) countSQL() string {
	sql := "SELECT count(*) FROM " + lq.union(func(RequestKind) string { return "1 AS one" })
	if lq.searched {
		sql += "\n\tWHERE " + lq.match
	}
	return sql
}

// rowColumns are what a page has of each request, as requestListRow
// reads them.
func (lq *requestListQuery) rowColumns(k RequestKind) string {
	rank := 0
	for i, kk := range requestKinds {
		if kk == k {
			rank = i
		}
	}
	return fmt.Sprintf(`'%s'::text AS kind, %d AS kind_rank, %s AS sort_at,
		r.id, %s, r.requested_by, r.status, r.created_at, r.decided_at, r.decided_by, r.reason, r.automatic,
		requester.display_name AS requested_by_name, decider.display_name AS decided_by_name,
		%s`, k, rank, lq.sortAt(), requestBranchSQL[k].team, requestBranchSQL[k].columns)
}

// requestListColumns are what a page query returns, as requestListRow
// reads them: every column of rq but its search_text.
const requestListColumns = `rq.kind, rq.kind_rank, rq.sort_at, rq.id, rq.team_id, rq.team_name, rq.requested_by, rq.text,
	rq.status, rq.created_at, rq.decided_at, rq.decided_by, rq.reason, rq.automatic, rq.requested_by_name, rq.decided_by_name,
	rq.app_registration_id, rq.app_registration_name, rq.app_id, rq.entra_tenant_id, rq.from_team_id, rq.from_team_name`

// order is the tab's order: by its time, then kind, then ID, which makes it
// total, oldest first, or newest first on Decided.
func (lq *requestListQuery) order() string {
	if lq.decided {
		return "rq.sort_at DESC, rq.kind_rank DESC, rq.id DESC"
	}
	return "rq.sort_at, rq.kind_rank, rq.id"
}

// pageQuery is the SQL of up to limit requests after the cursor, in the
// tab's order. It adds its arguments to lq.args.
func (lq *requestListQuery) pageQuery(after *requestCursor, limit int) string {
	var where []string
	if lq.searched {
		where = append(where, lq.match)
	}
	if after != nil {
		lq.args["after_at"], lq.args["after_kind"], lq.args["after_id"] = after.At, after.Kind, after.ID
		cmp := ">"
		if lq.decided {
			cmp = "<"
		}
		where = append(where, "(rq.sort_at, rq.kind_rank, rq.id) "+cmp+" (@after_at::timestamptz, @after_kind::integer, @after_id::uuid)")
	}
	lq.args["limit"] = limit
	sql := "SELECT " + requestListColumns + " FROM " + lq.union(lq.rowColumns)
	if len(where) > 0 {
		sql += "\n\tWHERE " + strings.Join(where, "\n\t  AND ")
	}
	return sql + "\n\tORDER BY " + lq.order() + "\n\tLIMIT @limit"
}

// closeQuery is the SQL of the requests on the tab nearest to q, nearest
// first: up to search.CloseMatchLimit. It's to run in tx, whose close-match
// threshold it pins, and adds its arguments to lq.args.
func (lq *requestListQuery) closeQuery(ctx context.Context, tx pgx.Tx, q search.Query) (string, error) {
	cond, near, err := q.CloseMatch(ctx, tx, "rq.search_text", "close", lq.args)
	if err != nil {
		return "", err
	}
	lq.args["limit"] = search.CloseMatchLimit
	return "SELECT " + requestListColumns + " FROM " + lq.union(lq.rowColumns) + `
	WHERE ` + cond + `
	ORDER BY ` + near + ` DESC, ` + lq.order() + `
	LIMIT @limit`, nil
}
