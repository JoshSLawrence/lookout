package tenancy

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/cursor"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/search"
)

// The Rotation bindings that differ from the current defaults
// (defaults-grandfathering.md §2): a binding keeps its five values when a
// default changes, so this is where they're found, to be updated many at a
// time (package bulk). Only who may edit a binding sees it here: an
// Organization admin every one, a Team owner those of their own Teams.

// Bounds on listing them, as every paged list has them (lists-at-scale.md
// §4.2).
const (
	// DefaultDifferingLimit is how many the API lists when the request
	// doesn't say.
	DefaultDifferingLimit = 25
	// MaxDifferingLimit is the most ListDifferingBindings returns at once.
	MaxDifferingLimit = 100
)

var (
	// ErrInvalidDifferingFilter means a DifferingFilter is out of bounds.
	ErrInvalidDifferingFilter = errors.New("invalid Rotation binding filter")
	// ErrInvalidDifferingCursor means a DifferingFilter's After isn't a
	// cursor ListDifferingBindings gave out for the same filter.
	ErrInvalidDifferingCursor = errors.New("invalid Rotation binding cursor")
)

// Differs is what a DifferingFilter keeps bindings by: one of the five
// values, by its rotationpolicy.Field, or one of these.
type Differs string

const (
	// DiffersAny keeps a binding any of whose values differs.
	DiffersAny Differs = "any"
	// DiffersOverLongest keeps one whose Lifetime differs and is over the
	// longest the Organization allows. A Locked Lifetime may be over it too,
	// and a binding that has that one is as a new one would be.
	DiffersOverLongest Differs = "lifetimeOverLongest"
)

func (d Differs) valid() bool {
	return d == DiffersAny || d == DiffersOverLongest || rotationpolicy.Field(d).Valid()
}

// DifferingFilter chooses which of the bindings that differ to return.
type DifferingFilter struct {
	// Query keeps the bindings whose Key Vault secret's name, vault, or app
	// registration's name or application (client) ID has every word of it,
	// by the one search's rules. The best matches come first.
	Query string
	// TeamID, if set, keeps only that Team's.
	TeamID *uuid.UUID
	// Differs is what differs; "" is DiffersAny.
	Differs Differs
	// Limit is the most to return, from 1 to MaxDifferingLimit.
	Limit int
	// After is the Next of the page before, for the same filter, or "" for
	// the first page.
	After string
}

// DifferingBinding is a Rotation binding with a value that differs from what
// a new binding of its Team would start with.
type DifferingBinding struct {
	ID, AppRegistrationID uuid.UUID
	AppRegistrationName   string
	TeamID                uuid.UUID
	TeamName              string
	VaultURI              string
	// RegisteredVaultID and RegisteredVaultName are nil on an unregistered
	// vault.
	RegisteredVaultID   *uuid.UUID
	RegisteredVaultName *string
	KeyVaultSecretName  string
	Schedule            rotationpolicy.Schedule
	Defaults            rotationpolicy.Values
	MaxLifetimeDays     int
	// RotatesStraightAway is whether updating the values the filter is about,
	// every one for DiffersAny, would make it rotate, when it won't now
	// (rotationState). CurrentEndAt is when its current client secret
	// expires, if it has one.
	RotatesStraightAway bool
	CurrentEndAt        *time.Time
}

// DifferingList is one page of them.
type DifferingList struct {
	Bindings []DifferingBinding
	// Total is how many match the filter, on every page. It's 0 with close
	// matches.
	Total int
	// Next is the cursor for the next page, or "" on the last one.
	Next string
	// CloseMatches is whether Bindings are those nearest to the search, as
	// nothing matches it: up to search.CloseMatchLimit, never paged.
	CloseMatches bool
}

// DifferingCount is how many of Total Rotation bindings differ from the
// current defaults.
type DifferingCount struct{ Differing, Total int }

// differingCursor is where a page ends: the last row's place in the list's
// order, and which list it's of.
type differingCursor struct {
	List   uint64    `json:"l"`
	Tier   int       `json:"t,omitempty"`
	Vault  string    `json:"v"`
	Secret string    `json:"s"`
	ID     uuid.UUID `json:"i"`
}

// maxDifferingCursorText is the longest vault or Key Vault secret name a
// cursor may hold, in bytes: well over a vault's 100 characters, or its
// host, or a Key Vault secret's 127.
const maxDifferingCursorText = 1000

func differingListKey(q search.Query, f DifferingFilter) uint64 {
	team := ""
	if f.TeamID != nil {
		team = f.TeamID.String()
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte("differing-bindings\x00" + string(f.Differs) + "\x00" + team + "\x00" + q.Text()))
	return h.Sum64()
}

// parse checks f, and returns it with its Differs filled in, and its search.
func (f DifferingFilter) parse() (DifferingFilter, search.Query, error) {
	if f.Differs == "" {
		f.Differs = DiffersAny
	}
	if !f.Differs.valid() {
		return f, search.Query{}, fmt.Errorf("%w: differs must be any, one of the five values or lifetimeOverLongest", ErrInvalidDifferingFilter)
	}
	q, err := search.Parse(f.Query)
	if err != nil {
		return f, search.Query{}, fmt.Errorf("%w: %w", ErrInvalidDifferingFilter, err)
	}
	return f, q, nil
}

// bindingEditor is whose bindings a member may edit: every one, or the
// Teams' they're a Team owner of.
type bindingEditor struct {
	org   uuid.UUID
	admin bool
	owned []uuid.UUID
}

// readBindingEditor is m's. It fails with ErrForbidden for someone who may
// edit none, or none of team's, if it's set: an empty list would say that
// nothing differs.
func readBindingEditor(ctx context.Context, q *dbq.Queries, m Membership, team *uuid.UUID) (bindingEditor, error) {
	e := bindingEditor{org: m.OrgID, admin: m.IsAdmin(), owned: []uuid.UUID{}}
	if e.admin {
		return e, nil
	}
	owned, err := q.ListOwnedTeamIDs(ctx, dbq.ListOwnedTeamIDsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return e, fmt.Errorf("list the Teams you own: %w", err)
	}
	if len(owned) == 0 || (team != nil && !slices.Contains(owned, *team)) {
		return e, ErrForbidden
	}
	e.owned = owned
	return e, nil
}

// ListDifferingBindings lists a page of the Rotation bindings m may edit that
// differ from the current defaults and match f: by vault then Key Vault
// secret name, or best match first with a search. With a search nothing
// matches, of search.CloseMatchMinLength characters or more, it lists the
// closest instead. Someone who may edit none of them gets ErrForbidden. It
// returns ErrInvalidDifferingFilter, wrapped with why, for a filter out of
// bounds, and ErrInvalidDifferingCursor for an After it didn't give out
// for f.
func (s *Service) ListDifferingBindings(ctx context.Context, m Membership, f DifferingFilter) (DifferingList, error) {
	f, q, err := f.parse()
	if err != nil {
		return DifferingList{}, err
	}
	list := differingListKey(q, f)
	after, err := pageAfter(f.Limit, MaxDifferingLimit, f.After, func(c differingCursor) bool {
		return c.ID != uuid.Nil && c.List == list && c.Tier >= search.TierExact && c.Tier <= search.TierOther &&
			cursor.Text(c.Vault, maxDifferingCursorText) && cursor.Text(c.Secret, maxDifferingCursorText)
	}, ErrInvalidDifferingFilter, ErrInvalidDifferingCursor)
	if err != nil {
		return DifferingList{}, err
	}
	var out DifferingList
	err = pgx.BeginTxFunc(ctx, s.pool, snapshot, func(tx pgx.Tx) error {
		e, err := readBindingEditor(ctx, s.q.WithTx(tx), m, f.TeamID)
		if err != nil {
			return err
		}
		p, err := readPage(ctx, tx, buildDiffering(e, q, f), keysetRead[differingRow, differingCursor]{
			what: "Rotation bindings that differ from the defaults", q: q, after: after, limit: f.Limit,
			next: func(r differingRow) differingCursor {
				return differingCursor{List: list, Tier: r.Tier, Vault: r.SortVault, Secret: r.SortSecret, ID: r.ID}
			},
		})
		if err != nil {
			return err
		}
		out = DifferingList{Total: p.Total, Next: p.Next, CloseMatches: p.CloseMatches, Bindings: make([]DifferingBinding, len(p.Rows))}
		for i, r := range p.Rows {
			if out.Bindings[i], err = r.binding(f.Differs.fields()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return DifferingList{}, err
	}
	return out, nil
}

// CountDifferingBindings counts the Rotation bindings m may edit, of Team
// team if it's set, and how many of them differ from the current defaults:
// as ListDifferingBindings totals them, and for the same people.
func (s *Service) CountDifferingBindings(ctx context.Context, m Membership, team *uuid.UUID) (DifferingCount, error) {
	e, err := readBindingEditor(ctx, s.q, m, team)
	if err != nil {
		return DifferingCount{}, err
	}
	lq := buildDiffering(e, search.Query{}, DifferingFilter{TeamID: team, Differs: DiffersAny})
	var out DifferingCount
	if err := s.pool.QueryRow(ctx, lq.bothCountsSQL(), lq.args).Scan(&out.Differing, &out.Total); err != nil {
		return DifferingCount{}, fmt.Errorf("count the Rotation bindings that differ from the defaults: %w", err)
	}
	return out, nil
}

// differingRow is one row of the page query. Saved, New and LockedBy are of
// the five values, in rotationpolicy.Fields' order.
type differingRow struct {
	ID                  uuid.UUID  `db:"id"`
	AppRegistrationID   uuid.UUID  `db:"app_registration_id"`
	AppRegistrationName string     `db:"app_registration_name"`
	TeamID              uuid.UUID  `db:"team_id"`
	TeamName            string     `db:"team_name"`
	VaultURI            string     `db:"vault_uri"`
	RegisteredVaultID   *uuid.UUID `db:"registered_vault_id"`
	RegisteredVaultName *string    `db:"registered_vault_name"`
	KeyVaultSecretName  string     `db:"key_vault_secret_name"`
	rotationState
	LockedBy        []string   `db:"locked_by"`
	MaxLifetimeDays int        `db:"max_lifetime_days"`
	CurrentEndAt    *time.Time `db:"current_end_at"`
	Tier            int        `db:"tier"`
	SortVault       string     `db:"sort_vault"`
	SortSecret      string     `db:"sort_secret"`
}

// binding is the row, with whether it rotates straight away if update is
// updated.
func (r differingRow) binding(update []rotationpolicy.Field) (DifferingBinding, error) {
	if err := r.check(); err != nil || len(r.LockedBy) != len(rotationpolicy.Fields) {
		return DifferingBinding{}, errNotFiveValues
	}
	b := DifferingBinding{
		ID: r.ID, AppRegistrationID: r.AppRegistrationID, AppRegistrationName: r.AppRegistrationName, TeamID: r.TeamID, TeamName: r.TeamName,
		VaultURI: r.VaultURI, RegisteredVaultID: r.RegisteredVaultID, RegisteredVaultName: r.RegisteredVaultName,
		KeyVaultSecretName: r.KeyVaultSecretName, MaxLifetimeDays: r.MaxLifetimeDays, Schedule: r.schedule(r.Saved),
		RotatesStraightAway: r.rotatesWith(update), CurrentEndAt: r.CurrentEndAt,
	}
	defaults := map[rotationpolicy.Field]rotationpolicy.Value{}
	for i, f := range rotationpolicy.Fields {
		defaults[f] = rotationpolicy.Value{Days: int(r.New[i]), LockedBy: rotationpolicy.LockedBy(r.LockedBy[i])}
	}
	b.Defaults = rotationpolicy.Values{
		Lifetime: defaults[rotationpolicy.FieldLifetime], RotationThreshold: defaults[rotationpolicy.FieldRotationThreshold],
		HeadsUpOffset:         defaults[rotationpolicy.FieldHeadsUpOffset],
		DeletionWarningOffset: defaults[rotationpolicy.FieldDeletionWarningOffset], GracePeriod: defaults[rotationpolicy.FieldGracePeriod],
	}
	return b, nil
}

// valueColumns are each value's column in rotation_bindings,
// team_rotation_defaults and organization_defaults alike, but for its _days
// or _locked.
var valueColumns = map[rotationpolicy.Field]string{
	rotationpolicy.FieldLifetime:              "lifetime",
	rotationpolicy.FieldHeadsUpOffset:         "heads_up_offset",
	rotationpolicy.FieldRotationThreshold:     "rotation_threshold",
	rotationpolicy.FieldDeletionWarningOffset: "deletion_warning_offset",
	rotationpolicy.FieldGracePeriod:           "grace_period",
}

// newDays is what a new binding of b's Team would start with, for f: the
// Team's own value, else the Organization's, else Lookout's. An
// Organization's Lock clears the Teams' own values of what it Locks, so it
// needs no rule here; a test holds this to rotationpolicy.ForTeam.
func newDays(f rotationpolicy.Field) string {
	return fmt.Sprintf("coalesce(td.%[1]s_days, od.%[1]s_days, @builtin_%[1]s::integer)", valueColumns[f])
}

func differs(f rotationpolicy.Field) string {
	return "b." + valueColumns[f] + "_days <> " + newDays(f)
}

const longestLifetime = "coalesce(od.max_lifetime_days, @builtin_max_lifetime::integer)"

// fields are the values d is about: every one for DiffersAny.
func (d Differs) fields() []rotationpolicy.Field {
	switch d {
	case DiffersAny:
		return rotationpolicy.Fields
	case DiffersOverLongest:
		return []rotationpolicy.Field{rotationpolicy.FieldLifetime}
	}
	return []rotationpolicy.Field{rotationpolicy.Field(d)}
}

// condition is what d keeps, in SQL.
func (d Differs) condition() string {
	switch d {
	case DiffersOverLongest:
		return "(b.lifetime_days > " + longestLifetime + " AND " + differs(rotationpolicy.FieldLifetime) + ")"
	case DiffersAny:
		each := make([]string, len(rotationpolicy.Fields))
		for i, f := range rotationpolicy.Fields {
			each[i] = differs(f)
		}
		return "(" + strings.Join(each, " OR ") + ")"
	}
	return differs(rotationpolicy.Field(d))
}

// fiveValues is an array of expr of each value, in rotationpolicy.Fields'
// order.
func fiveValues(expr func(rotationpolicy.Field) string) string {
	each := make([]string, len(rotationpolicy.Fields))
	for i, f := range rotationpolicy.Fields {
		each[i] = expr(f)
	}
	return "ARRAY[" + strings.Join(each, ", ") + "]"
}

// differingFrom is the FROM clause of every query here: each binding, with
// the Team that claims its app registration, which every binding has, that
// Team's defaults and the Organization's.
const differingFrom = `FROM rotation_bindings b
JOIN app_registrations a ON a.id = b.app_registration_id
JOIN claims c ON c.app_registration_id = b.app_registration_id AND c.organization_id = b.organization_id
JOIN teams t ON t.id = c.team_id
LEFT JOIN entra_tenants et ON et.tenant_id = a.entra_tenant_id AND et.organization_id = b.organization_id
LEFT JOIN registered_vaults v ON v.id = b.registered_vault_id
LEFT JOIN team_rotation_defaults td ON td.team_id = c.team_id AND td.organization_id = b.organization_id
LEFT JOIN organization_defaults od ON od.organization_id = b.organization_id
LEFT JOIN binding_client_secrets cs ON cs.binding_id = b.id AND cs.role = 'current'`

const (
	// vaultHost is the host of a binding's vault URI, which names an
	// unregistered vault.
	vaultHost = "split_part(b.vault_uri, '/', 3)"
	// vaultLabel is its Registered vault's name, or else its host.
	vaultLabel     = "coalesce(v.name, " + vaultHost + ")"
	differingOrder = "lower(" + vaultLabel + "), lower(b.key_vault_secret_name), b.id"
)

// differingSearchFrom is differingFrom for a search: what each binding is
// searched by, and its Key Vault secret's name, are each folded once a row,
// in the lateral subquery, whose OFFSET 0 keeps it a subquery.
const differingSearchFrom = differingFrom + `
CROSS JOIN LATERAL (
	SELECT search_fold(b.key_vault_secret_name) AS name,
		concat_ws(' ', search_fold(concat_ws(' ', b.key_vault_secret_name, v.name, ` + vaultHost + `)), a.search_text) AS search_text
	OFFSET 0
) f`

// differingQuery is a list's FROM and conditions, and its tier, with their
// arguments.
type differingQuery struct {
	from string
	// scope is the bindings the person may edit, of the Team asked for;
	// filter adds what differs, and where the search.
	scope, filter, where []string
	tier                 string
	ranked               bool
	args                 pgx.NamedArgs
}

// differingArgs are the arguments every query from differingFrom needs.
func differingArgs(org uuid.UUID) pgx.NamedArgs {
	builtin := rotationpolicy.Builtin()
	args := pgx.NamedArgs{"org": org, "builtin_max_lifetime": builtin.Lifetime.MaxDays}
	for _, f := range rotationpolicy.Fields {
		args["builtin_"+valueColumns[f]] = builtin.Schedule().Days(f)
	}
	return args
}

func buildDiffering(e bindingEditor, q search.Query, f DifferingFilter) *differingQuery {
	lq := &differingQuery{from: differingFrom, args: differingArgs(e.org)}
	lq.scope = []string{"b.organization_id = @org"}
	if !e.admin {
		lq.args["owned_teams"] = e.owned
		lq.scope = append(lq.scope, "c.team_id = ANY (@owned_teams::uuid[])")
	}
	if f.TeamID != nil {
		lq.args["team"] = *f.TeamID
		lq.scope = append(lq.scope, "c.team_id = @team")
	}
	lq.filter = append(slices.Clone(lq.scope), f.Differs.condition())
	lq.where = slices.Clone(lq.filter)
	if q.Empty() {
		return lq
	}
	lq.ranked = true
	lq.from = differingSearchFrom
	lq.where = append(lq.where, q.Match("f.search_text", "word", lq.args))
	lq.tier = q.Tier("f.name", "typed", lq.args)
	return lq
}

func (lq *differingQuery) namedArgs() pgx.NamedArgs { return lq.args }

func (lq *differingQuery) countSQL() string {
	return "SELECT count(*)\n" + lq.from + "\nWHERE " + strings.Join(lq.where, "\n  AND ")
}

// bothCountsSQL counts the bindings of the filter, and all of the scope.
func (lq *differingQuery) bothCountsSQL() string {
	return "SELECT count(*) FILTER (WHERE " + lq.filter[len(lq.filter)-1] + "), count(*)\n" + lq.from +
		"\nWHERE " + strings.Join(lq.scope, "\n  AND ")
}

// pageSQL selects the bindings of where, in order, up to @limit.
func (lq *differingQuery) pageSQL(where []string, tier, order string) string {
	return `SELECT b.id, b.app_registration_id, a.display_name AS app_registration_name, c.team_id, t.name AS team_name,
	b.vault_uri, b.registered_vault_id, v.name AS registered_vault_name, b.key_vault_secret_name,
	` + rotationStateSQL + `,
	` + fiveValues(func(f rotationpolicy.Field) string {
		return fmt.Sprintf("CASE WHEN od.%[1]s_locked THEN 'organization' WHEN td.%[1]s_locked AND td.%[1]s_days IS NOT NULL THEN 'team' ELSE '' END", valueColumns[f])
	}) + ` AS locked_by,
	` + longestLifetime + ` AS max_lifetime_days,
	CASE WHEN b.broken_at IS NULL THEN cs.end_at END AS current_end_at,
	` + tier + ` AS tier, lower(` + vaultLabel + `) AS sort_vault, lower(b.key_vault_secret_name) AS sort_secret
` + lq.from + `
WHERE ` + strings.Join(where, "\n  AND ") + `
ORDER BY ` + order + `
LIMIT @limit`
}

func (lq *differingQuery) pageQuery(after *differingCursor, limit int) string {
	where, order, tier := slices.Clone(lq.where), differingOrder, strconv.Itoa(search.TierOther)
	if lq.ranked {
		tier, order = lq.tier, "tier, "+order
	}
	if after != nil {
		lq.args["after_vault"], lq.args["after_secret"], lq.args["after_id"] = after.Vault, after.Secret, after.ID
		key, at := differingOrder, "@after_vault::text, @after_secret::text, @after_id::uuid"
		if lq.ranked {
			lq.args["after_tier"] = after.Tier
			key, at = lq.tier+", "+key, "@after_tier::integer, "+at
		}
		where = append(where, "("+key+") > ("+at+")")
	}
	lq.args["limit"] = limit
	return lq.pageSQL(where, tier, order)
}

func (lq *differingQuery) closeQuery(ctx context.Context, tx pgx.Tx, q search.Query) (string, error) {
	cond, near, err := q.CloseMatch(ctx, tx, "f.search_text", "close", lq.args)
	if err != nil {
		return "", err
	}
	lq.args["limit"] = search.CloseMatchLimit
	return lq.pageSQL(append(slices.Clone(lq.filter), cond), strconv.Itoa(search.TierOther), near+" DESC, "+differingOrder), nil
}

// DifferingSelection is which Rotation bindings a bulk action is of: IDs
// ticked by hand, or, with Filter, every one the list holds for it, less
// Except. Filter's Limit and After don't matter.
type DifferingSelection struct {
	IDs, Except []uuid.UUID
	Filter      *DifferingFilter
}

// DifferingMatchingSQL is a query of the bindings sel holds, for m, read
// through q: with Filter, exactly those the list totals, in its order, and
// failing as it does; by ID, those of the Organization, by vault and name.
// Each row is position, from 1 in that order; id; name, its vault's host and
// its Key Vault secret's name, as a Registered vault's name is only for
// those who may see it; team_name; editable, whether m may edit it; and
// differs, whether it differs from the current defaults at all. Close
// matches are never selected.
func DifferingMatchingSQL(ctx context.Context, q *dbq.Queries, m Membership, sel DifferingSelection) (string, pgx.NamedArgs, error) {
	var lq *differingQuery
	var where []string
	order, editable := differingOrder, "true"
	if sel.Filter != nil {
		f, sq, err := sel.Filter.parse()
		if err != nil {
			return "", nil, err
		}
		e, err := readBindingEditor(ctx, q, m, f.TeamID)
		if err != nil {
			return "", nil, err
		}
		lq = buildDiffering(e, sq, f)
		where = lq.where
		if lq.ranked {
			order = lq.tier + ", " + order
		}
	} else {
		// Every one of the Organization's: a row they may not edit is
		// skipped, with why, as any bulk action's is.
		lq = buildDiffering(bindingEditor{org: m.OrgID, admin: true}, search.Query{}, DifferingFilter{Differs: DiffersAny})
		lq.args["selected_ids"] = sel.IDs
		where = append(slices.Clone(lq.scope), "b.id = ANY (@selected_ids::uuid[])")
		if !m.IsAdmin() {
			lq.args["editor"] = m.AccountID
			editable = "EXISTS (SELECT 1 FROM team_members o WHERE o.team_id = c.team_id AND o.account_id = @editor::uuid AND o.role = 'owner')"
		}
	}
	if len(sel.Except) > 0 {
		lq.args["except_ids"] = sel.Except
		where = append(slices.Clone(where), "NOT (b.id = ANY (@except_ids::uuid[]))")
	}
	return `SELECT row_number() OVER (ORDER BY ` + order + `)::integer AS position, b.id,
	` + vaultHost + ` || ' / ' || b.key_vault_secret_name AS name, t.name AS team_name,
	` + editable + ` AS editable, ` + DiffersAny.condition() + ` AS differs
` + lq.from + `
WHERE ` + strings.Join(where, "\n  AND "), lq.args, nil
}
