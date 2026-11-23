// Package subscriptions manages Subscriptions (GLOSSARY.md): saved rules
// that choose notification events for their Subscriber, an Account in one
// Organization. Teams have no Subscriptions: a Team takes on app
// registrations by claiming them.
//
// A rule is an AND of optional criteria: Entra tenants; the claiming Team,
// by ID or by a name pattern; the app registration, by ID or by a display
// name pattern; whether the app registration is managed; and one client
// secret. A pattern ignores case, and * is its only wildcard. A Subscription
// also names the event kinds it wants, from notify.SubscribableKinds.
//
// Lookout never expands a rule ahead of time. Package notify matches every
// Subscription against each event as it's delivered (notify.Subscribers),
// so an app registration that starts matching later, such as one newly
// synced whose name fits a pattern, is covered without editing anything,
// and each person still gets one email per event, however many paths reach
// them. A Team name pattern matches the name, as it is at delivery, of the
// Team that claimed the app registration when the event was recorded: a
// Team renamed in between is matched by its new name. Connection app
// registrations match no rule, and the rule's match count leaves them out.
//
// Every Organization member manages their own Account's Subscriptions in
// that Organization, and nobody else's. Admins get the same page.
//
// The HTTP API's authorization layer only checks that the Account is an
// Organization member. Every change here locks the Organization and reads
// the Account's membership again inside its transaction, and is audited
// there. Every ID a rule names must belong to the
// Organization, so a rule never reaches into another one.
package subscriptions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Bounds on a Subscription.
const (
	// MaxPerSubscriber is how many Subscriptions an Account may have in
	// one Organization.
	MaxPerSubscriber = 50
	// MaxEntraTenants, MaxTeams and MaxAppRegistrations bound how many of
	// each a rule names.
	MaxEntraTenants     = 50
	MaxTeams            = 50
	MaxAppRegistrations = 100
	// MaxTeamNamePattern and MaxAppRegistrationNamePattern bound the
	// patterns' length, in characters.
	MaxTeamNamePattern            = 100
	MaxAppRegistrationNamePattern = 200
	// MaxWildcards is how many * a pattern may have.
	MaxWildcards = 10
)

// Errors.
var (
	// ErrNotFound means the Subscriber has no Subscription with the ID.
	ErrNotFound = errors.New("subscription not found")
	// ErrTooMany means the Subscriber has MaxPerSubscriber already.
	ErrTooMany = errors.New("too many Subscriptions")
	// ErrInvalid is what every *InvalidError is.
	ErrInvalid = errors.New("invalid Subscription")
)

// InvalidError is a Subscription that breaks a rule: Field, as the API
// names it, and a Message that says how to fix it.
type InvalidError struct {
	Field, Message string
	// Missing means the rule names an Entra tenant, Team, app registration
	// or client secret that the Organization doesn't have, which may be
	// another Organization's.
	Missing bool
}

func (e *InvalidError) Error() string { return "invalid Subscription: " + e.Field + ": " + e.Message }

// Is makes errors.Is(err, ErrInvalid) true.
func (e *InvalidError) Is(target error) bool { return target == ErrInvalid }

func invalid(field, format string, args ...any) error {
	return &InvalidError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// Rule chooses events by what they're about. Empty criteria match
// anything.
type Rule struct {
	EntraTenantIDs []uuid.UUID
	// TeamIDs, or TeamNamePattern, but not both: the Team that claims the
	// app registration.
	TeamIDs         []uuid.UUID
	TeamNamePattern string
	// AppRegistrationIDs, or AppRegistrationNamePattern, but not both.
	AppRegistrationIDs         []uuid.UUID
	AppRegistrationNamePattern string
	// Managed chooses managed, so claimed, (true) or unmanaged (false) app
	// registrations: whether a Team claims it.
	Managed *bool
	// ClientSecret chooses events about this one client secret.
	ClientSecret *entra.ClientSecretRef
}

// Input is what a person sets on a Subscription.
type Input struct {
	EventKinds []notify.Kind
	Rule       Rule
}

// Matches is what a rule matches now: how many app registrations, or, for
// a rule on one client secret, client secrets (0 or 1).
type Matches struct {
	Count         int
	ClientSecrets bool
}

// Subscription is a saved Subscription, with what it matches now.
type Subscription struct {
	ID         uuid.UUID
	EventKinds []notify.Kind
	Rule       Rule
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Matches    Matches
	// Names are the display names of the Entra tenants, Teams, app
	// registrations and client secret (by key ID) the rule names, that
	// the Organization still has.
	Names map[uuid.UUID]string
}

// Counter counts the app registrations a master list filter keeps.
// *entra.Service implements it.
type Counter interface {
	CountAppRegistrations(ctx context.Context, orgID uuid.UUID, f entra.Filter) (int, error)
}

var _ Counter = (*entra.Service)(nil)

// Service manages Subscriptions.
type Service struct {
	pool    *pgxpool.Pool
	q       *dbq.Queries
	counter Counter
}

// New returns a Service that counts matches through counter.
func New(pool *pgxpool.Pool, counter Counter) *Service {
	return &Service{pool: pool, q: dbq.New(pool), counter: counter}
}

// Mine returns the acting Account's Subscriptions in its Organization,
// oldest first.
func (s *Service) Mine(ctx context.Context, m tenancy.Membership) ([]Subscription, error) {
	rows, err := s.q.ListAccountSubscriptions(ctx, dbq.ListAccountSubscriptionsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
	if err != nil {
		return nil, fmt.Errorf("list Subscriptions: %w", err)
	}
	return s.withMatches(ctx, m.OrgID, rows)
}

// Preview returns what a rule would match now, without saving it. Any
// Organization member can.
func (s *Service) Preview(ctx context.Context, m tenancy.Membership, rule Rule) (Matches, error) {
	in, err := clean(Input{EventKinds: []notify.Kind{notify.KindExpired}, Rule: rule})
	if err != nil {
		return Matches{}, err
	}
	if err := checkIDs(ctx, s.q, m.OrgID, in.Rule, nil); err != nil {
		return Matches{}, err
	}
	return s.matches(ctx, m.OrgID, in.Rule)
}

// lockMe locks the Organization, checks the acting Account is still a
// member, and returns it as the actor of the change.
func lockMe(ctx context.Context, q *dbq.Queries, m tenancy.Membership) (audit.Actor, error) {
	role, err := tenancy.LockAsMember(ctx, q, m)
	if err != nil {
		return audit.Actor{}, err
	}
	return m.MemberActor(role), nil
}

// CreateMine saves a Subscription for the acting Account.
func (s *Service) CreateMine(ctx context.Context, m tenancy.Membership, in Input) (Subscription, error) {
	in, err := clean(in)
	if err != nil {
		return Subscription{}, err
	}
	var row dbq.Subscription
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		actor, err := lockMe(ctx, q, m)
		if err != nil {
			return err
		}
		n, err := q.CountAccountSubscriptions(ctx, dbq.CountAccountSubscriptionsParams{OrganizationID: m.OrgID, AccountID: m.AccountID})
		if err != nil {
			return fmt.Errorf("count Subscriptions: %w", err)
		}
		if n >= MaxPerSubscriber {
			return ErrTooMany
		}
		if err := checkIDs(ctx, q, m.OrgID, in.Rule, nil); err != nil {
			return err
		}
		p := params(in)
		row, err = q.InsertSubscription(ctx, dbq.InsertSubscriptionParams{
			OrganizationID: m.OrgID, AccountID: m.AccountID, CreatedBy: &m.AccountID,
			EventKinds: p.EventKinds, EntraTenantIds: p.EntraTenantIds, TeamIds: p.TeamIds, TeamNamePattern: p.TeamNamePattern,
			AppRegistrationIds: p.AppRegistrationIds, AppRegistrationNamePattern: p.AppRegistrationNamePattern, Managed: p.Managed,
			ClientSecretAppRegistrationID: p.ClientSecretAppRegistrationID, ClientSecretKeyID: p.ClientSecretKeyID,
		})
		if err != nil {
			return fmt.Errorf("save the Subscription: %w", err)
		}
		return record(ctx, q, m.OrgID, actor, audit.SubscriptionCreated, row.ID, map[string]any{"to": details(in)})
	})
	if err != nil {
		return Subscription{}, err
	}
	return s.one(ctx, m.OrgID, row)
}

// UpdateMine replaces one of the acting Account's Subscriptions.
func (s *Service) UpdateMine(ctx context.Context, m tenancy.Membership, id uuid.UUID, in Input) (Subscription, error) {
	in, err := clean(in)
	if err != nil {
		return Subscription{}, err
	}
	var row dbq.Subscription
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		actor, err := lockMe(ctx, q, m)
		if err != nil {
			return err
		}
		old, err := get(ctx, q, m, id)
		if err != nil {
			return err
		}
		before := fromRow(old)
		if err := checkIDs(ctx, q, m.OrgID, in.Rule, &before.Rule); err != nil {
			return err
		}
		p := params(in)
		p.ID, p.OrganizationID = id, m.OrgID
		row, err = q.UpdateSubscription(ctx, p)
		if err != nil {
			return fmt.Errorf("save the Subscription: %w", err)
		}
		return record(ctx, q, m.OrgID, actor, audit.SubscriptionUpdated, id, map[string]any{
			"from": details(Input{EventKinds: before.EventKinds, Rule: before.Rule}), "to": details(in),
		})
	})
	if err != nil {
		return Subscription{}, err
	}
	return s.one(ctx, m.OrgID, row)
}

// DeleteMine deletes one of the acting Account's Subscriptions.
func (s *Service) DeleteMine(ctx context.Context, m tenancy.Membership, id uuid.UUID) error {
	return s.inTx(ctx, func(q *dbq.Queries) error {
		actor, err := lockMe(ctx, q, m)
		if err != nil {
			return err
		}
		old, err := get(ctx, q, m, id)
		if err != nil {
			return err
		}
		if _, err := q.DeleteSubscription(ctx, dbq.DeleteSubscriptionParams{ID: id, OrganizationID: m.OrgID}); err != nil {
			return fmt.Errorf("delete the Subscription: %w", err)
		}
		before := fromRow(old)
		return record(ctx, q, m.OrgID, actor, audit.SubscriptionDeleted, id, map[string]any{
			"from": details(Input{EventKinds: before.EventKinds, Rule: before.Rule}),
		})
	})
}

// get reads and locks one of the acting Account's Subscriptions. Another
// Account's, or another Organization's, is ErrNotFound.
func get(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id uuid.UUID) (dbq.Subscription, error) {
	row, err := q.GetAccountSubscription(ctx, dbq.GetAccountSubscriptionParams{ID: id, OrganizationID: m.OrgID, AccountID: m.AccountID})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.Subscription{}, ErrNotFound
	}
	if err != nil {
		return dbq.Subscription{}, fmt.Errorf("read the Subscription: %w", err)
	}
	return row, nil
}

func record(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, actor audit.Actor, action audit.Action, id uuid.UUID, d map[string]any) error {
	return audit.Record(ctx, q, audit.Entry{
		Organization: &orgID, Actor: actor, Action: action,
		TargetType: audit.TargetSubscription, TargetID: id.String(), Details: d,
	})
}

// details is a Subscription in an audit entry.
func details(in Input) map[string]any {
	r := in.Rule
	d := map[string]any{"eventKinds": in.EventKinds}
	if len(r.EntraTenantIDs) > 0 {
		d["entraTenantIds"] = r.EntraTenantIDs
	}
	if len(r.TeamIDs) > 0 {
		d["teamIds"] = r.TeamIDs
	}
	if r.TeamNamePattern != "" {
		d["teamNamePattern"] = r.TeamNamePattern
	}
	if len(r.AppRegistrationIDs) > 0 {
		d["appRegistrationIds"] = r.AppRegistrationIDs
	}
	if r.AppRegistrationNamePattern != "" {
		d["appRegistrationNamePattern"] = r.AppRegistrationNamePattern
	}
	if r.Managed != nil {
		d["managed"] = *r.Managed
	}
	if r.ClientSecret != nil {
		d["clientSecret"] = map[string]any{"appRegistrationId": r.ClientSecret.AppRegistrationID, "keyId": r.ClientSecret.KeyID}
	}
	return d
}

// clean checks an Input and returns it in canonical form: patterns
// trimmed, with runs of * as one, and IDs and event kinds without
// repeats, in a stable order.
func clean(in Input) (Input, error) {
	kinds := make([]notify.Kind, 0, len(in.EventKinds))
	for _, k := range in.EventKinds {
		if !slices.Contains(notify.SubscribableKinds, k) {
			return Input{}, invalid("eventKinds", "%q isn't an event kind a Subscription can choose.", k)
		}
	}
	// In SubscribableKinds' order, once each.
	for _, k := range notify.SubscribableKinds {
		if slices.Contains(in.EventKinds, k) {
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 0 {
		return Input{}, invalid("eventKinds", "Choose at least one event kind.")
	}
	r := in.Rule
	out := Rule{Managed: r.Managed}
	var err error
	if out.EntraTenantIDs, err = ids("rule.entraTenantIds", "Entra tenants", r.EntraTenantIDs, MaxEntraTenants); err != nil {
		return Input{}, err
	}
	if out.TeamIDs, err = ids("rule.teamIds", "Teams", r.TeamIDs, MaxTeams); err != nil {
		return Input{}, err
	}
	if out.AppRegistrationIDs, err = ids("rule.appRegistrationIds", "app registrations", r.AppRegistrationIDs, MaxAppRegistrations); err != nil {
		return Input{}, err
	}
	if out.TeamNamePattern, err = Pattern("rule.teamNamePattern", r.TeamNamePattern, MaxTeamNamePattern); err != nil {
		return Input{}, err
	}
	if out.AppRegistrationNamePattern, err = Pattern("rule.appRegistrationNamePattern", r.AppRegistrationNamePattern, MaxAppRegistrationNamePattern); err != nil {
		return Input{}, err
	}
	if len(out.TeamIDs) > 0 && out.TeamNamePattern != "" {
		return Input{}, invalid("rule.teamNamePattern", "Choose Teams either by name pattern or from the list, not both.")
	}
	if len(out.AppRegistrationIDs) > 0 && out.AppRegistrationNamePattern != "" {
		return Input{}, invalid("rule.appRegistrationNamePattern", "Choose app registrations either by name pattern or from the list, not both.")
	}
	if r.ClientSecret != nil {
		if r.ClientSecret.AppRegistrationID == uuid.Nil || r.ClientSecret.KeyID == uuid.Nil {
			return Input{}, invalid("rule.clientSecret", "Name the client secret by its app registration and key ID.")
		}
		cs := *r.ClientSecret
		out.ClientSecret = &cs
	}
	return Input{EventKinds: kinds, Rule: out}, nil
}

// ids returns in without repeats, in order, and at most max of them.
func ids(field, what string, in []uuid.UUID, max int) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for _, id := range in {
		if id == uuid.Nil {
			return nil, invalid(field, "%s are named by ID, and the nil UUID isn't one.", what)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if len(out) > max {
		return nil, invalid(field, "Name at most %d %s.", max, what)
	}
	return out, nil
}

// Pattern checks a name pattern and returns it trimmed, with each run of *
// as one *, or "" for a blank one. It may be at most max characters long,
// with at most MaxWildcards *, and no control characters. * is its only
// wildcard: subscription_like_pattern, in Postgres, escapes everything
// else, % and _ included.
func Pattern(field, p string, max int) (string, error) {
	p = strings.TrimSpace(p)
	for strings.Contains(p, "**") {
		p = strings.ReplaceAll(p, "**", "*")
	}
	switch {
	case p == "":
		return "", nil
	case utf8.RuneCountInString(p) > max:
		return "", invalid(field, "Use a pattern of at most %d characters.", max)
	case strings.Count(p, "*") > MaxWildcards:
		return "", invalid(field, "Use at most %d * wildcards in a pattern.", MaxWildcards)
	case strings.IndexFunc(p, unicode.IsControl) >= 0:
		return "", invalid(field, "A pattern can't contain control characters such as tabs or line breaks.")
	}
	return p, nil
}

// checkIDs checks that every ID the rule names belongs to the
// Organization: its Entra tenants, Teams and app registrations, and a
// client secret Lookout mirrors. On an update, old is the rule before, and
// IDs it already named may since have gone.
func checkIDs(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, r Rule, old *Rule) error {
	var was Rule
	if old != nil {
		was = *old
	}
	fresh := func(now, before []uuid.UUID) []uuid.UUID {
		var out []uuid.UUID
		for _, id := range now {
			if !slices.Contains(before, id) {
				out = append(out, id)
			}
		}
		return out
	}
	for _, c := range []struct {
		field, message string
		ids            []uuid.UUID
		count          func(context.Context, []uuid.UUID) (int64, error)
	}{
		{"rule.entraTenantIds", "This Organization has no Entra tenant with one of these IDs. Reload the list of Entra tenants and choose again.",
			fresh(r.EntraTenantIDs, was.EntraTenantIDs), func(ctx context.Context, ids []uuid.UUID) (int64, error) {
				return q.CountEntraTenantsIn(ctx, dbq.CountEntraTenantsInParams{OrganizationID: orgID, Ids: ids})
			}},
		{"rule.teamIds", "This Organization has no Team with one of these IDs. Reload the list of Teams and choose again.",
			fresh(r.TeamIDs, was.TeamIDs), func(ctx context.Context, ids []uuid.UUID) (int64, error) {
				return q.CountTeamsIn(ctx, dbq.CountTeamsInParams{OrganizationID: orgID, Ids: ids})
			}},
		{"rule.appRegistrationIds", "This Organization has no app registration with one of these IDs. Reload the master list and choose again.",
			fresh(r.AppRegistrationIDs, was.AppRegistrationIDs), func(ctx context.Context, ids []uuid.UUID) (int64, error) {
				return q.CountAppRegistrationsIn(ctx, dbq.CountAppRegistrationsInParams{OrganizationID: orgID, Ids: ids})
			}},
	} {
		if len(c.ids) == 0 {
			continue
		}
		n, err := c.count(ctx, c.ids)
		if err != nil {
			return fmt.Errorf("check %s: %w", c.field, err)
		}
		if int(n) != len(c.ids) {
			return &InvalidError{Field: c.field, Message: c.message, Missing: true}
		}
	}
	if cs := r.ClientSecret; cs != nil && (was.ClientSecret == nil || *was.ClientSecret != *cs) {
		ok, err := q.ClientSecretExists(ctx, dbq.ClientSecretExistsParams{OrganizationID: orgID, ID: cs.AppRegistrationID, KeyID: cs.KeyID})
		if err != nil {
			return fmt.Errorf("check rule.clientSecret: %w", err)
		}
		if !ok {
			return &InvalidError{Field: "rule.clientSecret", Missing: true, Message: "This Organization has no app registration with this client secret. Reload the app registration and choose again."}
		}
	}
	return nil
}

func params(in Input) dbq.UpdateSubscriptionParams {
	r := in.Rule
	p := dbq.UpdateSubscriptionParams{
		EventKinds:         make([]string, len(in.EventKinds)),
		EntraTenantIds:     orEmpty(r.EntraTenantIDs),
		TeamIds:            orEmpty(r.TeamIDs),
		AppRegistrationIds: orEmpty(r.AppRegistrationIDs),
		Managed:            r.Managed,
	}
	for i, k := range in.EventKinds {
		p.EventKinds[i] = string(k)
	}
	if r.TeamNamePattern != "" {
		p.TeamNamePattern = &r.TeamNamePattern
	}
	if r.AppRegistrationNamePattern != "" {
		p.AppRegistrationNamePattern = &r.AppRegistrationNamePattern
	}
	if r.ClientSecret != nil {
		p.ClientSecretAppRegistrationID, p.ClientSecretKeyID = &r.ClientSecret.AppRegistrationID, &r.ClientSecret.KeyID
	}
	return p
}

func orEmpty(ids []uuid.UUID) []uuid.UUID {
	if ids == nil {
		return []uuid.UUID{}
	}
	return ids
}

func fromRow(row dbq.Subscription) Subscription {
	out := Subscription{
		ID: row.ID, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		Rule: Rule{
			EntraTenantIDs: row.EntraTenantIds, TeamIDs: row.TeamIds, AppRegistrationIDs: row.AppRegistrationIds,
			Managed: row.Managed,
		},
	}
	for _, k := range row.EventKinds {
		out.EventKinds = append(out.EventKinds, notify.Kind(k))
	}
	if row.TeamNamePattern != nil {
		out.Rule.TeamNamePattern = *row.TeamNamePattern
	}
	if row.AppRegistrationNamePattern != nil {
		out.Rule.AppRegistrationNamePattern = *row.AppRegistrationNamePattern
	}
	if row.ClientSecretAppRegistrationID != nil && row.ClientSecretKeyID != nil {
		out.Rule.ClientSecret = &entra.ClientSecretRef{AppRegistrationID: *row.ClientSecretAppRegistrationID, KeyID: *row.ClientSecretKeyID}
	}
	return out
}

// Filter is the master list filter that keeps what a rule matches.
func (r Rule) Filter() entra.Filter {
	return entra.Filter{
		EntraTenantIDs: r.EntraTenantIDs, TeamIDs: r.TeamIDs, TeamNamePattern: r.TeamNamePattern,
		AppRegistrationIDs: r.AppRegistrationIDs, NamePattern: r.AppRegistrationNamePattern,
		Managed: r.Managed, ClientSecret: r.ClientSecret, WithoutConnectionApps: true,
	}
}

// matches counts what a rule matches now, through the master list's own
// query.
func (s *Service) matches(ctx context.Context, orgID uuid.UUID, r Rule) (Matches, error) {
	n, err := s.counter.CountAppRegistrations(ctx, orgID, r.Filter())
	if err != nil {
		return Matches{}, fmt.Errorf("count what the rule matches: %w", err)
	}
	return Matches{Count: n, ClientSecrets: r.ClientSecret != nil}, nil
}

func (s *Service) one(ctx context.Context, orgID uuid.UUID, row dbq.Subscription) (Subscription, error) {
	out, err := s.withMatches(ctx, orgID, []dbq.Subscription{row})
	if err != nil {
		return Subscription{}, err
	}
	return out[0], nil
}

// withMatches adds what each Subscription matches now, and the names of
// what its rule names.
func (s *Service) withMatches(ctx context.Context, orgID uuid.UUID, rows []dbq.Subscription) ([]Subscription, error) {
	out := make([]Subscription, len(rows))
	var named, keys []uuid.UUID
	for i, row := range rows {
		sub := fromRow(row)
		m, err := s.matches(ctx, orgID, sub.Rule)
		if err != nil {
			return nil, err
		}
		sub.Matches = m
		out[i] = sub
		r := sub.Rule
		named = append(named, r.EntraTenantIDs...)
		named = append(named, r.TeamIDs...)
		named = append(named, r.AppRegistrationIDs...)
		if r.ClientSecret != nil {
			named = append(named, r.ClientSecret.AppRegistrationID)
			keys = append(keys, r.ClientSecret.KeyID)
		}
	}
	names := map[uuid.UUID]string{}
	if len(named) > 0 {
		rows, err := s.q.ListSubscriptionNames(ctx, dbq.ListSubscriptionNamesParams{OrganizationID: orgID, Ids: named, KeyIds: orEmpty(keys)})
		if err != nil {
			return nil, fmt.Errorf("read the names in Subscriptions: %w", err)
		}
		for _, r := range rows {
			names[r.ID] = r.Name
		}
	}
	for i := range out {
		out[i].Names = map[uuid.UUID]string{}
		r := out[i].Rule
		all := slices.Concat(r.EntraTenantIDs, r.TeamIDs, r.AppRegistrationIDs)
		if r.ClientSecret != nil {
			all = append(all, r.ClientSecret.AppRegistrationID, r.ClientSecret.KeyID)
		}
		for _, id := range all {
			if n, ok := names[id]; ok {
				out[i].Names[id] = n
			}
		}
	}
	return out, nil
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(s.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
