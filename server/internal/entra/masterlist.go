package entra

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/cursor"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The master list: every app registration in an Organization's Entra
// tenants, filtered, sorted and paged in Postgres.
//
// Unlike the rest of Lookout's SQL, its page and count queries are built
// here rather than by sqlc, because which filters apply and which column it
// sorts by vary with each request. Only fixed SQL fragments are ever joined
// together; every value a person chose is a query parameter. It reads
// app_registration_view and client_secret_view, which define what's
// derived for each row, such as its Team and whether it's managed, in one
// place.

// Page sizes for the master list: a list's page, the same for every
// list that pages (lists-at-scale.md §4.2). The web asks for its table's
// rows at a time, 25, 50 or 100.
const (
	DefaultPageSize = 25
	MaxPageSize     = 100
)

// Bounds on the master list's filters.
const (
	MaxNameFilterLength = search.MaxLength
	MaxExpiryDays       = 3650
	MaxClientSecretsArg = 10000
)

// Errors in master list requests.
var (
	ErrInvalidCursor = errors.New("invalid cursor")
	ErrInvalidFilter = errors.New("invalid master list filter")
)

// Sort is what the master list is sorted by. Ties are broken by Lookout's
// ID, so every order is total and pages never skip or repeat a row. With
// none, it's by name, or best match first with a search
// (lists-at-scale.md §5.3): a sort the person chose wins over the ranking.
type Sort string

// Sorts.
const (
	// SortName is by display name, ignoring case.
	SortName Sort = "name"
	// SortNextExpiry is by when the app registration's next client secret
	// expires, ignoring those that already have. App registrations with
	// none to come are last either way.
	SortNextExpiry Sort = "nextExpiry"
	// SortClientSecretCount is by how many client secrets it has.
	SortClientSecretCount Sort = "clientSecretCount"
)

// Filter narrows the master list. Nil and empty fields don't filter.
type Filter struct {
	EntraTenantID *uuid.UUID
	// Name is the one search (package search): it keeps the app
	// registrations whose display name or application (client) ID has
	// every word of it, in any order, ignoring case and accents. Only
	// spaces is no search.
	Name string
	// TeamID keeps the app registrations that Team claims.
	TeamID *uuid.UUID
	// Claimed keeps those a Team claims (true) or that are unclaimed
	// (false).
	Claimed *bool
	// Managed keeps managed (true) or unmanaged (false) app registrations,
	// in app_registration_view's meaning: a Team claims it, or it's a
	// connection's with Self-rotation on.
	Managed *bool
	// Management keeps those with any of these statuses (ManagementOf).
	Management []Management
	// HasUnmanagedClientSecrets keeps those with (true) or without (false)
	// a client secret that countsAsUnmanaged: one that still works, on an
	// app registration still in Entra that isn't a connection's, that's
	// neither managed, superseded nor exempt. An exempt client secret
	// doesn't count. The summary's WithUnmanagedActive counts the same app
	// registrations.
	HasUnmanagedClientSecrets *bool
	// HasExemptClientSecrets keeps those with (true) or without (false) an
	// exempt client secret that counts towards their status
	// (countsAsExempt), as the summary's ExemptActive counts them.
	HasExemptClientSecrets *bool
	// HasClientSecretsWithoutExpiryWarnings keeps those with (true) or
	// without (false) a client secret that expires, expired ones included,
	// whose exemption turns expiry warnings off, on an app registration in
	// Entra that isn't a connection's: those a digest's Needs attention
	// leaves out (dbq.CountDigestSilenced), whenever they expire.
	HasClientSecretsWithoutExpiryWarnings *bool
	// MinClientSecrets and MaxClientSecrets bound the client secret count,
	// inclusive.
	MinClientSecrets, MaxClientSecrets *int
	// ExpiringWithinDays keeps those with a client secret that hasn't
	// expired yet but will within this many days. Superseded client
	// secrets don't count: they're expected to expire.
	ExpiringWithinDays *int
	// HasExpiredClientSecrets keeps those with (true) or without (false) a
	// client secret that has expired, other than a superseded one.
	HasExpiredClientSecrets *bool
	// HasOrphanedClientSecrets keeps those with (true) or without (false)
	// an orphaned client secret Lookout found and left in Entra.
	HasOrphanedClientSecrets *bool
	// HasExpiredUnmanagedClientSecrets keeps those with (true) or without
	// (false) an expired client secret: one attention_client_secret_view
	// holds, unmanaged and neither superseded nor orphaned, on an app
	// registration still in Entra that isn't a connection's, whose end_at
	// is at or before now. The summary's WithExpiredUnmanaged counts the
	// same app registrations.
	HasExpiredUnmanagedClientSecrets *bool
	// HasOrphanedAttentionClientSecrets keeps those with (true) or without
	// (false) an orphaned client secret attention_orphaned_client_secret_view
	// holds: still in Entra, on an app registration still in Entra that
	// isn't a connection's. Unlike HasOrphanedClientSecrets, it leaves out
	// those two, as the summary's WithOrphaned does.
	HasOrphanedAttentionClientSecrets *bool
	// UnmanagedExpiringWithinDays keeps those with a client secret
	// attention_client_secret_view holds whose end_at is after now and at
	// or before this many days on. The summary's WithExpiringUnmanaged
	// counts the same app registrations for the same days.
	UnmanagedExpiringWithinDays *int
	// HasSupersededClientSecrets keeps those with (true) or without (false)
	// a client secret a Rotation binding has replaced that still works: in
	// Entra, as its app registration is, and not expired. The summary's
	// WithSuperseded counts the same app registrations.
	HasSupersededClientSecrets *bool
	// RotatingWithinDays keeps those with a Rotation binding, neither
	// Broken nor paused, due to rotate within this many days, or overdue.
	// The summary's WithRotating counts the same app registrations for the
	// same days.
	RotatingWithinDays *int
	// BindingState keeps those with a Rotation binding in this state, or,
	// for BindingStateAttention, in any state that needs attention.
	BindingState BindingState
	// WriteAccess keeps those Lookout can (true) or can't (false) rotate
	// client secrets on. In an Owned-only Entra tenant that's whether
	// Lookout is one of its Entra owners.
	WriteAccess *bool

	// The rest are a Subscription's criteria (package subscriptions), which
	// count what a rule matches. Each keeps the app registrations that
	// match it; an empty one doesn't filter.

	// EntraTenantIDs keeps those in any of these Entra tenants.
	EntraTenantIDs []uuid.UUID
	// TeamIDs keeps those that any of these Teams claims.
	TeamIDs []uuid.UUID
	// TeamNamePattern keeps those whose claiming Team's name matches it,
	// ignoring case, where * matches any run of characters and nothing
	// else is a wildcard.
	TeamNamePattern string
	// AppRegistrationIDs keeps these app registrations.
	AppRegistrationIDs []uuid.UUID
	// NamePattern keeps those whose display name matches it, as for
	// TeamNamePattern.
	NamePattern string
	// ClientSecret keeps the app registration with this client secret, by
	// app registration and key ID.
	ClientSecret *ClientSecretRef
	// WithoutConnectionApps leaves out connection app registrations, an
	// Entra connection's, the Mail connection's or a Key Vault connection's:
	// Lookout rotates the first two's client secrets itself, and what's wrong
	// with any of them is for Organization admins, never for Subscriptions.
	WithoutConnectionApps bool
}

// BindingState is the master list's Rotation binding state filter.
type BindingState string

// Rotation binding states the master list filters by.
const (
	// BindingStateAttention is Broken, failing or paused: the states a
	// Digest's Needs attention lists and the summary counts.
	BindingStateAttention BindingState = "attention"
	BindingStateBroken    BindingState = "broken"
	BindingStateFailing   BindingState = "failing"
	BindingStatePaused    BindingState = "paused"
)

// bindingStates are the rotation_bindings states each BindingState keeps.
var bindingStates = map[BindingState][]string{
	BindingStateAttention: AttentionBindingStates(),
	BindingStateBroken:    {"broken"},
	BindingStateFailing:   {"failing"},
	BindingStatePaused:    {"paused"},
}

// AttentionBindingStates are the rotation_bindings states that need
// attention (GLOSSARY). The master list's filter and its counts, the
// Digest's Needs attention, and the summary's count of app registrations with
// any read it. Where each state is counted by itself it's named again:
// the summary's counts of Broken, failing and paused bindings, which the
// Overview's card adds up, and the order the Digest lists them in. So it is in
// needsAttention (web/src/bindings.ts), as the app registration's page counts
// them. TestMasterListBindingCountsAddUp and
// TestSummaryCountsWhatTheDigestNeedsAttentionFor tie the server's to each
// other, and "needs attention" in bindings.test.ts the web app's to the
// same states.
func AttentionBindingStates() []string {
	return []string{"broken", "failing", "paused"}
}

// ClientSecretRef names one client secret: its app registration's ID in
// Lookout, and its key ID.
type ClientSecretRef struct {
	AppRegistrationID, KeyID uuid.UUID
}

// ListOptions choose a page of the master list.
type ListOptions struct {
	Filter Filter
	// Sort is SortName when it's "", or best match first when the filter
	// has a search and Descending is false.
	Sort       Sort
	Descending bool
	// After is the previous page's Next, or "" for the first page.
	After string
	Size  int
}

// AppRegistration is an app registration as the master list shows it,
// with its client secrets and certificates.
type AppRegistration struct {
	dbq.AppRegistrationView
	ClientSecretCount int
	// NextExpiry is when its next client secret expires, or nil if none is
	// still to expire. Superseded client secrets don't count: they're
	// expected to expire, and are then cleaned up. Nor do those an
	// exemption turns expiry warnings off for.
	NextExpiry *time.Time
	// Management is its status, and UnmanagedClientSecrets and
	// ExemptClientSecrets how many of its client secrets that count are
	// unmanaged and exempt, as of the time it was read (ManagementOf).
	Management             Management
	UnmanagedClientSecrets int
	ExemptClientSecrets    int
	// Exemptions are those on it and its client secrets, its own first.
	// One on a client secret is in force only while the client secret's
	// Exempt says so.
	Exemptions    []dbq.ListExemptionsOfRow
	ClientSecrets []dbq.ClientSecretView
	// GracePeriods are how many days after each of its Rotation bindings'
	// superseded client secrets expires cleanup deletes it, by key ID.
	GracePeriods map[uuid.UUID]int
	Certificates []dbq.Certificate
}

// AppRegistrationPage is one page of the master list.
type AppRegistrationPage struct {
	Items []AppRegistration
	// Next is the cursor for the next page, or "" on the last one.
	Next string
	// Total is how many app registrations match the filter, on every page.
	// It's 0 with close matches.
	Total int
	// CloseMatches is whether Items are the app registrations nearest to
	// the search, as nothing matches it (§5.2): those the other filters
	// keep, up to search.CloseMatchLimit or the page's size, whichever is
	// less, never paged.
	CloseMatches bool
}

// listRow is one row of the page query.
type listRow struct {
	dbq.AppRegistrationView
	ClientSecretCount int        `db:"client_secret_count"`
	NextExpiry        *time.Time `db:"next_expiry"`
	// Tier is how well it matches the search, best first, when the list is
	// ranked, and search.TierOther otherwise.
	Tier int `db:"tier"`
}

// appRegistrationColumns are app_registration_view's columns, in
// dbq.AppRegistrationView's order.
const appRegistrationColumns = `a.id, a.organization_id, a.entra_tenant_id, a.object_id, a.app_id, a.display_name,
	a.sort_name, a.created_in_entra_at, a.owner_object_ids, a.deleted_in_entra_at, a.first_synced_at,
	a.last_synced_at, a.refreshed_at, a.team_id, a.managed, a.is_entra_connection, a.lookout_is_owner,
	a.write_access, a.team_name, a.claimed_at, a.is_mail_connection,
	a.is_key_vault_connection`

// notSuperseded is the condition that the client secret aliased %[1]s
// isn't a superseded one, which is expected to expire and so never counts
// towards an expiry. It's a flag stored on the mirror, which
// client_secrets_app_registration_end_at_idx covers, so the master list
// reads each client secret's expiry and flag from the index alone.
const notSuperseded = `NOT %[1]s.superseded`

// listFrom is the FROM clause of the page and count queries: each app
// registration with its client secret count and next expiry, which an
// index on client_secrets (app_registration_id, end_at), which includes
// superseded, answers per app registration. A client secret an exemption
// turns expiry warnings off for doesn't count towards the next expiry,
// read through client_secret_view only for the app registrations with
// such an exemption, of which there are few.
var listFrom = "FROM app_registration_view a\n" + listLaterals

// listLaterals are listFrom's client secret count and next expiry, of a.
var listLaterals = `CROSS JOIN LATERAL (
	SELECT count(*)::integer AS client_secret_count,
		min(c.end_at) FILTER (WHERE c.end_at > @now AND ` + fmt.Sprintf(notSuperseded, "c") + `) AS next_expiry
	FROM client_secrets c
	WHERE c.app_registration_id = a.id
) s0
CROSS JOIN LATERAL (
	SELECT s0.client_secret_count, CASE
		WHEN EXISTS (SELECT 1 FROM exemptions x WHERE x.app_registration_id = a.id AND NOT x.expiry_warnings)
		THEN (SELECT min(v.end_at) FROM client_secret_view v
			WHERE v.app_registration_id = a.id AND v.end_at > @now AND NOT v.superseded AND v.expiry_warnings)
		ELSE s0.next_expiry
	END AS next_expiry
) s`

// sortKeys are the SQL each Sort orders by, ascending and descending, and
// the cursor's matching value. App registrations with no next expiry sort
// last both ways.
var sortKeys = map[Sort]struct{ asc, desc, after string }{
	SortName:              {"a.sort_name", "a.sort_name", "@after_name::text"},
	SortNextExpiry:        {"coalesce(s.next_expiry, 'infinity')", "coalesce(s.next_expiry, '-infinity')", "coalesce(@after_expiry::timestamptz, '%s')"},
	SortClientSecretCount: {"s.client_secret_count", "s.client_secret_count", "@after_count::integer"},
}

// Valid reports whether s is a Sort.
func (s Sort) Valid() bool {
	_, ok := sortKeys[s]
	return ok
}

// sortRanked is best match first: by tier (§5.3), then by name and ID. It's
// what no sort is, with a search, and is never a Sort a request names.
const sortRanked Sort = "ranked"

// searchFrom joins each app registration, a, to its own row, r, for its
// search_text, its name and application ID folded, which the trigram index
// serves, and its search_name, its name alone folded, which its tier reads.
// The planner may start from either, so a search of 3 letters or more can
// use the index.
const searchFrom = "\nJOIN app_registrations r ON r.id = a.id"

// shortSearchFrom is searchFrom for a search whose words are all shorter
// than 3 letters, which the trigram index can't narrow: it would return
// every app registration in the deployment. So each of the Organization's
// own is read first, and then its own row by its key; OFFSET 0 keeps the
// planner from joining them any other way.
const shortSearchFrom = "\nCROSS JOIN LATERAL (SELECT r.search_text, r.search_name FROM app_registrations r WHERE r.id = a.id OFFSET 0) r"

// resolveSort is the order a list in sort is in: sort itself, unless it's
// "", which is best match first with a search, and by name otherwise. A
// list in descending order with no sort is by name, Z to A.
func (f Filter) resolveSort(sort Sort, desc bool) Sort {
	if sort != "" {
		return sort
	}
	if !desc && !f.query().Empty() {
		return sortRanked
	}
	return SortName
}

// query is the filter's search. validate has checked it parses.
func (f Filter) query() search.Query {
	q, _ := search.Parse(f.Name)
	return q
}

// listCursor is where a page ends: its sort, and the last row's sort key
// and ID.
type listCursor struct {
	Sort   Sort       `json:"s"`
	Desc   bool       `json:"d,omitempty"`
	Name   string     `json:"n,omitempty"`
	Expiry *time.Time `json:"e,omitempty"`
	Count  int        `json:"c,omitempty"`
	// Tier is the last row's tier, in a ranked list.
	Tier int `json:"r,omitempty"`
	// Search is a hash of the search (searchKey), or 0 with none, so a
	// cursor from another search is refused rather than read as a place
	// in this one, where it would skip or repeat rows.
	Search uint64    `json:"q,omitempty"`
	ID     uuid.UUID `json:"i"`
	// Now is the time the first page was read as of. Later pages use it
	// too, so which client secrets count as expired, and so the next
	// expiry each row sorts by, stay as they were on the first page.
	Now time.Time `json:"t"`
}

// searchKey identifies a search, for a cursor: 0 with none.
func searchKey(q search.Query) uint64 {
	if q.Empty() {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte("app-registrations\x00" + q.Text()))
	return h.Sum64()
}

func (c listCursor) encode() string { return cursor.Encode(c) }

func decodeListCursor(s string) (listCursor, error) {
	// The count and the tier are sent as integers (int4), so one out of its
	// range would fail in PostgreSQL rather than be refused.
	c, ok := cursor.Decode(s, func(c listCursor) bool {
		return c.ID != uuid.Nil && !c.Now.IsZero() && (c.Sort.Valid() || c.Sort == sortRanked) &&
			cursor.Text(c.Name, maxCursorName) && c.Count >= 0 && c.Count <= math.MaxInt32 && c.Tier >= search.TierExact && c.Tier <= search.TierOther
	})
	if !ok {
		return listCursor{}, ErrInvalidCursor
	}
	return c, nil
}

// maxCursorName is the longest sort name a cursor may hold, in bytes: well
// over an app registration's display name, lower-cased.
const maxCursorName = 1000

// listQuery is the page or count query for o, with its arguments.
type listQuery struct {
	where []string
	args  pgx.NamedArgs
	// search is the filter's search; match, its condition in where; and
	// tier, its tier for each row. match and tier read searchFrom's r, and
	// are "" without a search.
	search      search.Query
	match, tier string
	// counts is whether a condition reads each app registration's client
	// secret count, so the count query needs listFrom's lateral join.
	counts bool
}

// addAll adds each of conds, which take no arguments.
func (q *listQuery) addAll(conds []string) {
	q.where = append(q.where, conds...)
}

func (q *listQuery) add(cond string, args ...any) {
	q.where = append(q.where, cond)
	for i := 0; i+1 < len(args); i += 2 {
		q.args[args[i].(string)] = args[i+1]
	}
}

func (f Filter) validate() error {
	if _, err := search.Parse(f.Name); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidFilter, err)
	}
	switch {
	case utf8.RuneCountInString(f.NamePattern) > MaxNameFilterLength,
		utf8.RuneCountInString(f.TeamNamePattern) > MaxNameFilterLength:
		return fmt.Errorf("%w: a name or pattern is longer than %d characters", ErrInvalidFilter, MaxNameFilterLength)
	case f.MinClientSecrets != nil && (*f.MinClientSecrets < 0 || *f.MinClientSecrets > MaxClientSecretsArg),
		f.MaxClientSecrets != nil && (*f.MaxClientSecrets < 0 || *f.MaxClientSecrets > MaxClientSecretsArg):
		return fmt.Errorf("%w: client secret counts run from 0 to %d", ErrInvalidFilter, MaxClientSecretsArg)
	case f.ExpiringWithinDays != nil && (*f.ExpiringWithinDays < 1 || *f.ExpiringWithinDays > MaxExpiryDays),
		f.UnmanagedExpiringWithinDays != nil && (*f.UnmanagedExpiringWithinDays < 1 || *f.UnmanagedExpiringWithinDays > MaxExpiryDays),
		f.RotatingWithinDays != nil && (*f.RotatingWithinDays < 1 || *f.RotatingWithinDays > MaxExpiryDays):
		return fmt.Errorf("%w: expiring and rotating within run from 1 to %d days", ErrInvalidFilter, MaxExpiryDays)
	case f.BindingState != "" && bindingStates[f.BindingState] == nil:
		return fmt.Errorf("%w: binding state is attention, broken, failing or paused", ErrInvalidFilter)
	}
	for _, m := range f.Management {
		if !m.Valid() {
			return fmt.Errorf("%w: management is managed, partially_managed, exempt or unmanaged", ErrInvalidFilter)
		}
	}
	return nil
}

// build turns the filter into WHERE conditions on the Organization's app
// registrations, as of now.
func (f Filter) build(orgID uuid.UUID, now time.Time) *listQuery {
	q := &listQuery{args: pgx.NamedArgs{"organization_id": orgID, "now": now}}
	q.add("a.organization_id = @organization_id")
	if f.EntraTenantID != nil {
		q.add("a.entra_tenant_id = @entra_tenant_id", "entra_tenant_id", *f.EntraTenantID)
	}
	if q.search = f.query(); !q.search.Empty() {
		q.match = q.search.Match("r.search_text", "search", q.args)
		if q.search.Narrows() {
			// So the index's matches can be narrowed to the Organization's
			// before each is joined to its row of the view.
			q.match = "r.organization_id = @organization_id AND " + q.match
		}
		q.add(q.match)
		q.tier = q.search.Tier("r.search_name", "search_typed", q.args)
	}
	// Yes-or-no filters choose between two fixed conditions, rather than
	// comparing with a parameter, so the planner sees a plain (NOT) EXISTS
	// it can run per app registration through an index.
	if f.TeamID != nil {
		q.add("a.team_id = @team_id", "team_id", *f.TeamID)
	}
	if f.Claimed != nil {
		q.add(either(*f.Claimed, "", "NOT ") + "EXISTS (SELECT 1 FROM claims x WHERE x.app_registration_id = a.id)")
	}
	if f.Managed != nil {
		// Managed by a Team's claim or, for a connection's, by its
		// self-rotation: what a.managed says, but as EXISTS, which the
		// planner can estimate. As two NOT EXISTS conditions, unmanaged is
		// two anti-joins.
		if *f.Managed {
			q.add(managedSQL)
		} else {
			q.addAll(unmanagedSQL)
		}
	}
	if len(f.Management) > 0 {
		f.buildManagement(q)
	}
	if f.HasUnmanagedClientSecrets != nil {
		// A client secret that counts as unmanaged, as the summary's
		// UnmanagedActive counts them.
		q.add(either(*f.HasUnmanagedClientSecrets, "", "NOT ") + unmanagedClientSecretSQL)
	}
	if f.HasExemptClientSecrets != nil {
		q.add(either(*f.HasExemptClientSecrets, "", "NOT ") + exemptClientSecretSQL)
	}
	if f.HasClientSecretsWithoutExpiryWarnings != nil {
		q.add(either(*f.HasClientSecretsWithoutExpiryWarnings, "", "NOT ") + silencedClientSecretSQL)
	}
	if f.MinClientSecrets != nil {
		q.add("s.client_secret_count >= @min_client_secrets", "min_client_secrets", *f.MinClientSecrets)
		q.counts = true
	}
	if f.MaxClientSecrets != nil {
		q.add("s.client_secret_count <= @max_client_secrets", "max_client_secrets", *f.MaxClientSecrets)
		q.counts = true
	}
	if f.ExpiringWithinDays != nil {
		q.add(`EXISTS (SELECT 1 FROM client_secrets x WHERE x.app_registration_id = a.id
			AND x.end_at > @now AND x.end_at <= @expiring_before AND `+fmt.Sprintf(notSuperseded, "x")+`)`,
			"expiring_before", now.AddDate(0, 0, *f.ExpiringWithinDays))
	}
	if f.HasExpiredClientSecrets != nil {
		q.add(either(*f.HasExpiredClientSecrets, "", "NOT ") +
			"EXISTS (SELECT 1 FROM client_secrets x WHERE x.app_registration_id = a.id AND x.end_at <= @now AND " +
			fmt.Sprintf(notSuperseded, "x") + ")")
	}
	if f.HasOrphanedClientSecrets != nil {
		// Read through client_secret_view, which says whether each one found
		// orphaned still is: neither managed nor superseded since.
		q.add(either(*f.HasOrphanedClientSecrets, "", "NOT ") +
			"EXISTS (SELECT 1 FROM orphaned_client_secrets o JOIN client_secret_view x" +
			" ON x.app_registration_id = o.app_registration_id AND x.key_id = o.key_id" +
			" WHERE o.app_registration_id = a.id AND x.orphaned)")
	}
	// The unmanaged client secrets that need attention, read through the
	// view the summary and the Digest read too, with the same times, so
	// the list and their counts agree.
	if f.HasExpiredUnmanagedClientSecrets != nil {
		q.add(either(*f.HasExpiredUnmanagedClientSecrets, "", "NOT ") +
			"EXISTS (SELECT 1 FROM attention_client_secret_view x WHERE x.app_registration_id = a.id AND x.end_at <= @now)")
	}
	if f.UnmanagedExpiringWithinDays != nil {
		q.add(`EXISTS (SELECT 1 FROM attention_client_secret_view x WHERE x.app_registration_id = a.id
			AND x.end_at > @now AND x.end_at <= @unmanaged_expiring_before)`,
			"unmanaged_expiring_before", now.AddDate(0, 0, *f.UnmanagedExpiringWithinDays))
	}
	if f.HasOrphanedAttentionClientSecrets != nil {
		// OFFSET 0 keeps Postgres from turning the EXISTS into a join with
		// the whole view, whose rows it can't estimate (it matches client
		// secrets by app registration and key ID together), and so judges at
		// about one: it would then compare every app registration with
		// every orphaned client secret. As it is, it looks up each app
		// registration's orphaned client secrets through their primary key.
		q.add(either(*f.HasOrphanedAttentionClientSecrets, "", "NOT ") +
			"EXISTS (SELECT 1 FROM attention_orphaned_client_secret_view o WHERE o.app_registration_id = a.id OFFSET 0)")
	}
	// Superseded and rotating, as GetAppRegistrationSummary counts them.
	// OFFSET 0 is as for HasOrphanedAttentionClientSecrets, above.
	if f.HasSupersededClientSecrets != nil {
		q.add(either(*f.HasSupersededClientSecrets, "", "NOT ") +
			"(a.deleted_in_entra_at IS NULL AND EXISTS (SELECT 1 FROM binding_client_secrets m JOIN client_secrets x" +
			" ON x.app_registration_id = m.app_registration_id AND x.key_id = m.key_id" +
			" WHERE m.app_registration_id = a.id AND m.role = 'superseded' AND (x.end_at IS NULL OR x.end_at > @now) OFFSET 0))")
	}
	if f.RotatingWithinDays != nil {
		q.add(`EXISTS (SELECT 1 FROM rotation_bindings b
			JOIN binding_client_secrets m ON m.binding_id = b.id AND m.role = 'current'
			JOIN binding_policy_view p ON p.binding_id = b.id
			WHERE b.app_registration_id = a.id AND b.paused_at IS NULL AND b.broken_at IS NULL AND m.end_at IS NOT NULL
			AND m.end_at - make_interval(hours => 24 * coalesce(p.rotation_threshold_days, @builtin_threshold_days::integer))
				<= @rotating_before)`,
			"builtin_threshold_days", rotationpolicy.Builtin().RotationThreshold.Days,
			"rotating_before", now.AddDate(0, 0, *f.RotatingWithinDays))
	}
	if f.BindingState != "" {
		q.add("EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.app_registration_id = a.id AND b.state = ANY (@binding_states::text[]))",
			"binding_states", bindingStates[f.BindingState])
	}
	if f.WriteAccess != nil {
		q.add(either(*f.WriteAccess, "a.write_access", "NOT a.write_access"))
	}
	f.buildRule(q)
	return q
}

// The management statuses' conditions, as ManagementOf defines them.
const (
	claimedSQL     = "EXISTS (SELECT 1 FROM claims x WHERE x.app_registration_id = a.id)"
	selfRotatedSQL = "EXISTS (SELECT 1 FROM self_rotated_client_view x WHERE x.organization_id = a.organization_id AND x.client_id = a.app_id)"
	// managedSQL is a.managed: claimed, or a connection's that's
	// self-rotated.
	managedSQL = "(" + claimedSQL + " OR " + selfRotatedSQL + ")"
	// unmanagedClientSecretSQL is whether the app registration has a
	// client secret that countsAsUnmanaged: one that still works, on an
	// app registration in Entra that isn't a connection's, that's neither
	// managed, superseded nor exempt. The app registration's own
	// conditions are inside the EXISTS, so that NOT of it is still an
	// anti-join rather than a subquery run for every row, whose cost would
	// have Postgres compile the query (JIT), which takes longer than
	// running it.
	unmanagedClientSecretSQL = "EXISTS (SELECT 1 FROM client_secret_view u WHERE u.app_registration_id = a.id" +
		" AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection AND NOT a.is_key_vault_connection" +
		" AND NOT u.managed AND NOT u.superseded AND NOT u.exempt AND (u.end_at IS NULL OR u.end_at > @now))"
	// exemptClientSecretSQL is whether it has a client secret that
	// countsAsExempt.
	exemptClientSecretSQL = "EXISTS (SELECT 1 FROM client_secret_view u WHERE u.app_registration_id = a.id" +
		" AND a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection AND NOT a.is_key_vault_connection" +
		" AND u.exempt AND NOT u.superseded AND (u.end_at IS NULL OR u.end_at > @now))"
	// silencedClientSecretSQL is whether it has a client secret that
	// expires, expired or not, whose exemption turns expiry warnings off,
	// on an app registration in Entra that isn't a connection's, as
	// dbq.CountDigestSilenced counts them. A client secret's warnings are
	// off only under an exemption that turns them off, its own or its app
	// registration's, x, and few have one: so the client secrets are read
	// once, from the Organization's exemptions with warnings off, rather
	// than for every app registration. It restates client_secret_view's
	// exempt and expiry_warnings as joins, which Postgres can estimate,
	// where the view's columns are a subquery each for every client
	// secret: neither managed, superseded nor orphaned, and with no
	// exemption of its own, y, that keeps the warnings x turns off.
	// TestManagementAgrees holds it to the view.
	//
	// The inner OFFSET 0 keeps the client secrets a subquery for each
	// exemption, read through their index, rather than a join with all of
	// them; the outer one keeps the exemptions a list read once, rather
	// than a join run for every app registration.
	silencedClientSecretSQL = "(a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection" +
		" AND NOT a.is_key_vault_connection AND a.id IN (SELECT x.app_registration_id FROM exemptions x" +
		" WHERE x.organization_id = @organization_id AND NOT x.expiry_warnings AND EXISTS (SELECT 1 FROM client_secrets u" +
		" LEFT JOIN binding_client_secrets m ON m.app_registration_id = u.app_registration_id AND m.key_id = u.key_id" +
		" LEFT JOIN orphaned_client_secrets o ON o.app_registration_id = u.app_registration_id AND o.key_id = u.key_id" +
		" LEFT JOIN exemptions y ON y.app_registration_id = u.app_registration_id AND y.key_id = u.key_id" +
		" WHERE u.app_registration_id = x.app_registration_id AND (x.key_id IS NULL OR u.key_id = x.key_id)" +
		" AND u.end_at IS NOT NULL AND NOT u.superseded AND m.key_id IS NULL AND o.key_id IS NULL" +
		" AND (y.id IS NULL OR NOT y.expiry_warnings)" +
		" AND NOT EXISTS (SELECT 1 FROM rotation_pending_client_secrets p" +
		" WHERE p.app_registration_id = u.app_registration_id AND p.key_id = u.key_id) OFFSET 0) OFFSET 0))"
	// exemptionHoldsSQL is whether an exemption makes the app registration
	// Exempt, but for its unmanaged client secrets: it has no Rotation
	// binding, and has an exemption of its own or a client secret that
	// countsAsExempt. It's read from exemptions, which few app
	// registrations have: a client secret is exempt only under its own
	// exemption or its app registration's. An exemption needs a claim, so
	// it holds only on a claimed app registration.
	exemptionHoldsSQL = "EXISTS (SELECT 1 FROM exemptions x WHERE x.app_registration_id = a.id" +
		" AND NOT EXISTS (SELECT 1 FROM rotation_bindings b WHERE b.app_registration_id = a.id)" +
		" AND (x.key_id IS NULL OR (a.deleted_in_entra_at IS NULL AND NOT a.is_entra_connection AND NOT a.is_mail_connection" +
		" AND NOT a.is_key_vault_connection AND EXISTS (SELECT 1 FROM client_secret_view u" +
		" WHERE u.app_registration_id = x.app_registration_id AND u.key_id = x.key_id" +
		" AND u.exempt AND NOT u.superseded AND (u.end_at IS NULL OR u.end_at > @now)))))"
)

// unmanagedSQL is NOT a.managed, as two anti-joins.
var unmanagedSQL = []string{"NOT " + claimedSQL, "NOT " + selfRotatedSQL}

// managementSQL is the condition for each status, as conditions that all
// hold.
//
// Exempt is claimed, with no unmanaged client secret, where an exemption
// holds. Managed is managed with neither: a connection's that's
// self-rotated has no client secret that counts, and no exemption, since
// it can't be claimed.
var managementSQL = map[Management][]string{
	ManagementUnmanaged:        unmanagedSQL,
	ManagementPartiallyManaged: {claimedSQL, unmanagedClientSecretSQL},
	ManagementExempt:           {claimedSQL, "NOT " + unmanagedClientSecretSQL, exemptionHoldsSQL},
	ManagementManaged:          {managedSQL, "NOT " + unmanagedClientSecretSQL, "NOT " + exemptionHoldsSQL},
}

// buildManagement keeps the app registrations with any of the filter's
// statuses. Each app registration has exactly one, so several are the
// others' opposite, and all of them keep everything.
func (f Filter) buildManagement(q *listQuery) {
	keep := map[Management]bool{}
	for _, m := range f.Management {
		keep[m] = true
	}
	switch {
	case len(keep) == 1:
		for m := range keep {
			q.addAll(managementSQL[m])
		}
	case len(keep) < len(Managements()):
		for _, m := range Managements() {
			if !keep[m] {
				q.add("NOT (" + strings.Join(managementSQL[m], " AND ") + ")")
			}
		}
	}
}

// buildRule adds a Subscription's criteria. Patterns become LIKE patterns
// in Postgres (subscription_like_pattern), which escapes everything but *,
// so a person's pattern is only ever a parameter.
func (f Filter) buildRule(q *listQuery) {
	if len(f.EntraTenantIDs) > 0 {
		q.add("a.entra_tenant_id = ANY (@entra_tenant_ids::uuid[])", "entra_tenant_ids", f.EntraTenantIDs)
	}
	if len(f.TeamIDs) > 0 {
		q.add("a.team_id = ANY (@team_ids::uuid[])", "team_ids", f.TeamIDs)
	}
	if f.TeamNamePattern != "" {
		q.add(`lower(a.team_name) LIKE subscription_like_pattern(@team_name_pattern::text) ESCAPE '\'`,
			"team_name_pattern", f.TeamNamePattern)
	}
	if len(f.AppRegistrationIDs) > 0 {
		q.add("a.id = ANY (@app_registration_ids::uuid[])", "app_registration_ids", f.AppRegistrationIDs)
	}
	if f.NamePattern != "" {
		q.add(`a.sort_name LIKE subscription_like_pattern(@name_pattern::text) ESCAPE '\'`, "name_pattern", f.NamePattern)
	}
	if f.WithoutConnectionApps {
		q.add("NOT a.is_entra_connection AND NOT a.is_mail_connection AND NOT a.is_key_vault_connection")
	}
	if f.ClientSecret != nil {
		q.add(`a.id = @client_secret_app_registration_id AND EXISTS (SELECT 1 FROM client_secrets x
			WHERE x.app_registration_id = a.id AND x.key_id = @client_secret_key_id)`,
			"client_secret_app_registration_id", f.ClientSecret.AppRegistrationID, "client_secret_key_id", f.ClientSecret.KeyID)
	}
}

func either(b bool, ifTrue, ifFalse string) string {
	if b {
		return ifTrue
	}
	return ifFalse
}

// orderBy is what a list in sort orders by, ahead of the ID, which breaks
// ties, and in which direction.
func (q *listQuery) orderBy(sort Sort, desc bool) (expr, dir string) {
	if sort == sortRanked {
		return "(" + q.tier + "), a.sort_name", "ASC"
	}
	key := sortKeys[sort]
	if desc {
		return key.desc, "DESC"
	}
	return key.asc, "ASC"
}

// tierColumn is each row's tier in a list in sort.
func (q *listQuery) tierColumn(sort Sort) string {
	if sort == sortRanked {
		return "(" + q.tier + ")"
	}
	return strconv.Itoa(search.TierOther)
}

// from is the FROM clause of a list: listFrom with counts, which reads
// each row's client secret count and next expiry, or else the app
// registrations alone; and each one's own row, r, with a search.
func (q *listQuery) from(counts bool) string {
	from := "FROM app_registration_view a"
	if counts {
		from = listFrom
	}
	switch {
	case q.search.Empty():
	case q.search.Narrows():
		from += searchFrom
	default:
		from += shortSearchFrom
	}
	return from
}

// pageSQL is the page query: rows after the cursor, in order.
func (q *listQuery) pageSQL(sort Sort, desc bool, after *listCursor, limit int) string {
	expr, dir := q.orderBy(sort, desc)
	cmp, infinity := ">", "infinity"
	if desc {
		cmp, infinity = "<", "-infinity"
	}
	where := q.where
	if after != nil {
		var afterExpr string
		switch sort {
		case sortRanked:
			afterExpr = "@after_tier::integer, @after_name::text"
			q.args["after_tier"], q.args["after_name"] = after.Tier, after.Name
		case SortName:
			afterExpr = sortKeys[sort].after
			q.args["after_name"] = after.Name
		case SortNextExpiry:
			afterExpr = fmt.Sprintf(sortKeys[sort].after, infinity)
			q.args["after_expiry"] = after.Expiry
		case SortClientSecretCount:
			afterExpr = sortKeys[sort].after
			q.args["after_count"] = after.Count
		}
		where = append(where[:len(where):len(where)], fmt.Sprintf("(%s, a.id) %s (%s, @after_id::uuid)", expr, cmp, afterExpr))
		q.args["after_id"] = after.ID
	}
	q.args["limit"] = limit
	if sort == sortRanked && !q.counts {
		// Ranked first, from the app registrations alone, and only then
		// each row of the page's client secret count and next expiry: a
		// search of one letter can match every one.
		return fmt.Sprintf(`SELECT %s, s.client_secret_count, s.next_expiry, p.tier
FROM (
	SELECT a.id, a.sort_name, %s AS tier
	%s
	WHERE %s
	ORDER BY %s %s, a.id %s
	LIMIT @limit
) p
JOIN app_registration_view a ON a.id = p.id
%s
ORDER BY p.tier, p.sort_name, p.id`,
			appRegistrationColumns, q.tierColumn(sort), q.from(false), strings.Join(where, "\n\t  AND "), expr, dir, dir, listLaterals)
	}
	return fmt.Sprintf("SELECT %s, s.client_secret_count, s.next_expiry, %s AS tier\n%s\nWHERE %s\nORDER BY %s %s, a.id %s\nLIMIT @limit",
		appRegistrationColumns, q.tierColumn(sort), q.from(true), strings.Join(where, "\n  AND "), expr, dir, dir)
}

// closeSQL is the query of the app registrations nearest to the search,
// nearest first, of those the filter keeps but for the search: up to
// limit. It's to run in tx, whose close-match threshold it pins. The
// trigram index finds them, and r.organization_id keeps the Organization's.
func (q *listQuery) closeSQL(ctx context.Context, tx pgx.Tx, limit int) (string, error) {
	cond, near, err := q.search.CloseMatch(ctx, tx, "r.search_text", "close", q.args)
	if err != nil {
		return "", err
	}
	where := slices.DeleteFunc(slices.Clone(q.where), func(c string) bool { return c == q.match })
	where = append(where, "r.organization_id = @organization_id", cond)
	q.args["limit"] = limit
	return fmt.Sprintf(`SELECT %s, s.client_secret_count, s.next_expiry, %d AS tier
%s%s
WHERE %s
ORDER BY %s DESC, a.sort_name, a.id
LIMIT @limit`, appRegistrationColumns, search.TierOther, listFrom, searchFrom, strings.Join(where, "\n  AND "), near), nil
}

// countSQL counts every row the filter keeps. Unless a condition reads
// the client secret counts, it reads app registrations alone.
func (q *listQuery) countSQL() string {
	return fmt.Sprintf("SELECT count(*)\n%s\nWHERE %s", q.from(q.counts), strings.Join(q.where, "\n  AND "))
}

// MatchingSQL is every row of the master list that f keeps, as of now, in
// the order sort and desc give, as a query to embed in a statement, with
// its arguments: app_registration_view's columns, as a page has them, and
// position, each row's place in the list from 1. It's the list's own filter
// and order, best match first with a search and no sort, as the list
// ranks it, so what a bulk action selects as "all that match" is the
// list's rows by construction (bulk-actions.md §4.5). It never has close
// matches, which aren't the list's matches (§5.2). The caller's own
// arguments mustn't share a name with these, which are the filter's and
// organization_id and now.
func MatchingSQL(orgID uuid.UUID, f Filter, sort Sort, desc bool, now time.Time) (string, pgx.NamedArgs, error) {
	if sort != "" && !sort.Valid() {
		return "", nil, fmt.Errorf("%w: unknown sort %q", ErrInvalidFilter, sort)
	}
	if err := f.validate(); err != nil {
		return "", nil, err
	}
	sort = f.resolveSort(sort, desc)
	q := f.build(orgID, now)
	expr, dir := q.orderBy(sort, desc)
	// By name or best match, the client secret counts are needed only if
	// a filter reads them, as for the count query.
	counts := q.counts || (sort != SortName && sort != sortRanked)
	return fmt.Sprintf("SELECT %s, row_number() OVER (ORDER BY %s %s, a.id %s)::integer AS position\n%s\nWHERE %s",
		appRegistrationColumns, expr, dir, dir, q.from(counts), strings.Join(q.where, "\n  AND ")), q.args, nil
}

// CountAppRegistrations counts the Organization's app registrations that
// f keeps, as of now: the master list's total, without a page. Package
// subscriptions counts what each Subscription's rule matches with it.
func (s *Service) CountAppRegistrations(ctx context.Context, orgID uuid.UUID, f Filter) (int, error) {
	if err := f.validate(); err != nil {
		return 0, err
	}
	q := f.build(orgID, s.Now())
	var n int
	if err := s.pool.QueryRow(ctx, q.countSQL(), q.args).Scan(&n); err != nil {
		return 0, fmt.Errorf("count app registrations: %w", err)
	}
	return n, nil
}

// AppRegistrationsIn returns a page of the master list: the
// Organization's mirrored app registrations, including those deleted in
// Entra, filtered and sorted. With a search that nothing matches, of
// search.CloseMatchMinLength characters or more, it returns the closest
// instead (CloseMatches). Any Organization member can read them. It reads
// through db: for anything read with them, such as the page's Rotation
// bindings, a caller's REPEATABLE READ transaction, so that the page
// agrees with it (#273).
func (s *Service) AppRegistrationsIn(ctx context.Context, db dbq.DBTX, m tenancy.Membership, o ListOptions) (AppRegistrationPage, error) {
	if o.Size < 1 || o.Size > MaxPageSize {
		return AppRegistrationPage{}, fmt.Errorf("page size %d is outside 1 to %d", o.Size, MaxPageSize)
	}
	if o.Sort != "" && !o.Sort.Valid() {
		return AppRegistrationPage{}, fmt.Errorf("%w: unknown sort %q", ErrInvalidFilter, o.Sort)
	}
	if err := o.Filter.validate(); err != nil {
		return AppRegistrationPage{}, err
	}
	o.Sort = o.Filter.resolveSort(o.Sort, o.Descending)
	var after *listCursor
	if o.After != "" {
		c, err := decodeListCursor(o.After)
		if err != nil {
			return AppRegistrationPage{}, err
		}
		// A cursor only makes sense in the order, and with the search,
		// that made it.
		if c.Sort != o.Sort || c.Desc != o.Descending || c.Search != searchKey(o.Filter.query()) {
			return AppRegistrationPage{}, ErrInvalidCursor
		}
		after = &c
	}

	now := s.Now()
	if after != nil {
		now = after.Now
	}
	q := o.Filter.build(m.OrgID, now)
	var page AppRegistrationPage
	if err := db.QueryRow(ctx, q.countSQL(), q.args).Scan(&page.Total); err != nil {
		return AppRegistrationPage{}, fmt.Errorf("count app registrations: %w", err)
	}
	var items []listRow
	var err error
	if page.Total == 0 && after == nil && q.search.CloseMatches() {
		err = inListTx(ctx, db, func(tx pgx.Tx) error {
			sql, err := q.closeSQL(ctx, tx, min(o.Size, search.CloseMatchLimit))
			if err != nil {
				return err
			}
			items, err = collectListRows(tx.Query(ctx, sql, q.args))
			return err
		})
		if err != nil {
			return AppRegistrationPage{}, fmt.Errorf("list the app registrations close to the search: %w", err)
		}
		page.CloseMatches = len(items) > 0
	} else {
		items, err = collectListRows(db.Query(ctx, q.pageSQL(o.Sort, o.Descending, after, o.Size+1), q.args))
		if err != nil {
			return AppRegistrationPage{}, fmt.Errorf("list app registrations: %w", err)
		}
		if len(items) > o.Size {
			items = items[:o.Size]
			last := items[len(items)-1]
			page.Next = listCursor{
				Sort: o.Sort, Desc: o.Descending, Name: last.SortName, Expiry: last.NextExpiry, Count: last.ClientSecretCount,
				Tier: last.Tier, Search: searchKey(q.search), ID: last.ID, Now: now,
			}.encode()
		}
	}
	if len(items) == 0 {
		return page, nil
	}
	views := make([]dbq.AppRegistrationView, len(items))
	for i, r := range items {
		views[i] = r.AppRegistrationView
	}
	page.Items, err = withCredentials(ctx, dbq.New(db), views, now)
	if err != nil {
		return AppRegistrationPage{}, err
	}
	for i, r := range items {
		page.Items[i].ClientSecretCount, page.Items[i].NextExpiry = r.ClientSecretCount, r.NextExpiry
	}
	return page, nil
}

// collectListRows reads a page query's rows.
func collectListRows(rows pgx.Rows, err error) ([]listRow, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[listRow])
}

// inListTx runs fn in db, when it's a transaction, or else in one of its own,
// as the close-match threshold is pinned only until a transaction ends.
func inListTx(ctx context.Context, db dbq.DBTX, fn func(pgx.Tx) error) error {
	if tx, ok := db.(pgx.Tx); ok {
		return fn(tx)
	}
	b, ok := db.(interface {
		Begin(ctx context.Context) (pgx.Tx, error)
	})
	if !ok {
		return errors.New("close matches need a transaction: read the master list through a pgx.Tx or a pool")
	}
	return pgx.BeginFunc(ctx, b, fn)
}

// AppRegistrationIn returns one of the Organization's app registrations,
// or tenancy.ErrNotFound. It reads through db: for anything read with it,
// such as its Rotation bindings, a caller's REPEATABLE READ transaction,
// so that its client secrets agree with it (#273).
func (s *Service) AppRegistrationIn(ctx context.Context, db dbq.DBTX, m tenancy.Membership, id uuid.UUID) (AppRegistration, error) {
	q := dbq.New(db)
	row, err := q.GetAppRegistration(ctx, dbq.GetAppRegistrationParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return AppRegistration{}, tenancy.ErrNotFound
	}
	if err != nil {
		return AppRegistration{}, fmt.Errorf("read app registration: %w", err)
	}
	now := s.Now()
	items, err := withCredentials(ctx, q, []dbq.AppRegistrationView{row}, now)
	if err != nil {
		return AppRegistration{}, err
	}
	a := items[0]
	a.ClientSecretCount = len(a.ClientSecrets)
	for _, cs := range a.ClientSecrets {
		warns := cs.ExpiryWarnings == nil || *cs.ExpiryWarnings
		if cs.EndAt != nil && cs.EndAt.After(now) && !cs.Superseded && warns && (a.NextExpiry == nil || cs.EndAt.Before(*a.NextExpiry)) {
			a.NextExpiry = cs.EndAt
		}
	}
	return a, nil
}

// CleanupAt is when cleanup deletes one of the app registration's client
// secrets, if it's superseded: when it expires, or, for a Rotation
// binding's, its Grace period later. Nil for any other, and for one with no
// expiry.
func (a AppRegistration) CleanupAt(cs dbq.ClientSecretView) *time.Time {
	if !cs.Superseded || cs.EndAt == nil {
		return nil
	}
	at := rotationpolicy.CleanupAt(*cs.EndAt, a.GracePeriods[cs.KeyID])
	return &at
}

// withCredentials adds each app registration's client secrets and
// certificates, read through q, and its status as of now.
func withCredentials(ctx context.Context, q *dbq.Queries, rows []dbq.AppRegistrationView, now time.Time) ([]AppRegistration, error) {
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	secrets, err := q.ListClientSecretsOf(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list client secrets: %w", err)
	}
	gracePeriods, err := q.ListGracePeriodsOf(ctx, dbq.ListGracePeriodsOfParams{
		AppRegistrationIds: ids, BuiltinGracePeriodDays: rotationpolicy.BuiltinGracePeriodDays,
	})
	if err != nil {
		return nil, fmt.Errorf("list the Grace periods of superseded client secrets: %w", err)
	}
	exemptions, err := q.ListExemptionsOf(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list exemptions: %w", err)
	}
	boundIDs, err := q.ListBoundAppRegistrationsOf(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the app registrations with Rotation bindings: %w", err)
	}
	bound := map[uuid.UUID]bool{}
	for _, id := range boundIDs {
		bound[id] = true
	}
	byExemption := map[uuid.UUID][]dbq.ListExemptionsOfRow{}
	for _, x := range exemptions {
		byExemption[x.AppRegistrationID] = append(byExemption[x.AppRegistrationID], x)
	}
	certs, err := q.ListCertificatesOf(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list certificates: %w", err)
	}
	bySecret := map[uuid.UUID][]dbq.ClientSecretView{}
	for _, cs := range secrets {
		bySecret[cs.AppRegistrationID] = append(bySecret[cs.AppRegistrationID], cs)
	}
	byGracePeriod := map[uuid.UUID]map[uuid.UUID]int{}
	for _, g := range gracePeriods {
		if byGracePeriod[g.AppRegistrationID] == nil {
			byGracePeriod[g.AppRegistrationID] = map[uuid.UUID]int{}
		}
		byGracePeriod[g.AppRegistrationID][g.KeyID] = int(g.GracePeriodDays)
	}
	byCert := map[uuid.UUID][]dbq.Certificate{}
	for _, c := range certs {
		byCert[c.AppRegistrationID] = append(byCert[c.AppRegistrationID], c)
	}
	out := make([]AppRegistration, len(rows))
	for i, r := range rows {
		out[i] = AppRegistration{
			AppRegistrationView: r, ClientSecrets: bySecret[r.ID], GracePeriods: byGracePeriod[r.ID], Certificates: byCert[r.ID], Exemptions: byExemption[r.ID],
		}
		own := len(out[i].Exemptions) > 0 && out[i].Exemptions[0].KeyID == nil
		var n ManagementCounts
		out[i].Management, n = ManagementOf(r, out[i].ClientSecrets, Coverage{Exempt: own, Bound: bound[r.ID]}, now)
		out[i].UnmanagedClientSecrets, out[i].ExemptClientSecrets = n.Unmanaged, n.Exempt
	}
	return out, nil
}
