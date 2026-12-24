// Package bulk runs bulk actions (bulk-actions.md §8): one action a person
// applies to many rows of a list at once, such as cleaning up the expired
// client secrets of every app registration that matches a search.
//
// A bulk action is prepared, then started. Preparing works out the rows,
// checks each from the database as the person, and stores them, in one
// statement however many there are; nothing happens yet, and what's stored is
// exactly what runs. Starting it, with the phrase the dialog asks for, queues
// one job (RunArgs) on a queue of its own, which does each row as the person,
// through the single action's own code: its own permission check, under the
// Organization's lock, its own outcome and its own audit entry. A row that
// fails doesn't stop the others, and nothing is undone. Writes to Entra are
// paced by a budget for each Entra tenant (budget.go).
//
// Its actions are: app_registrations.clean_up_expired, which
// calls package bindings' Clean up expired (#400); app_registrations.claim,
// which calls package claims' Claim, checking a Team owner's Entra ownership
// against Lookout's mirror (ADR-0004's amendment) and so making no call to
// Entra; app_registrations.request, which calls package claims' Request,
// counting once against the Requests an Account may submit in an hour;
// requests.approve, requests.deny and requests.cancel, which decide or
// cancel claim requests and Membership requests from the Requests view, as
// packages claims and tenancy decide or cancel one; teams.delete, which
// deletes Teams from the Teams list, as package tenancy's Delete Team does;
// team_members.remove, members.remove, invitations.revoke and
// invitations.resend, which remove members from a Team or the
// Organization, and revoke or resend Invitations, as package tenancy does
// one (members.go); and rotation_bindings.update_to_defaults, which updates
// Rotation bindings to the current defaults, as an edit in package bindings
// saves one (bindings.go).
//
// A row's emails are held, and sent as one for each kind and recipients
// once the bulk action ends or stops (notify.Recorder.SendHeld, §8.7).
package bulk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Action is what a bulk action does, named for its list.
type Action string

// Actions.
const (
	// CleanUpExpired deletes each app registration's Expired client secrets,
	// as one app registration's own Clean up expired does.
	CleanUpExpired Action = "app_registrations.clean_up_expired"
	// Claim claims each app registration for one Team, as one Claim does,
	// but checks a Team owner's Entra ownership against Lookout's mirror,
	// while it's fresh, rather than reading Entra (bulk-actions.md §8.6).
	Claim Action = "app_registrations.claim"
	// Request submits a claim request for each app registration, for one
	// Team, with one justification, as one Request does, but counts once
	// against the Requests an Account may submit in an hour, as it starts,
	// and emails the Organization admins once (bulk-actions.md §8.7, D11,
	// D30).
	Request Action = "app_registrations.request"
	// Approve approves each request, a claim request or a Membership
	// request, as one Approve does, with one optional reason for all of
	// them (bulk-actions.md slice 6).
	Approve Action = "requests.approve"
	// Deny denies each request, as one Deny does, with one optional reason.
	Deny Action = "requests.deny"
	// Cancel withdraws each of the person's own pending requests, as one
	// Cancel does.
	Cancel Action = "requests.cancel"
	// DeleteTeams deletes each Team, as one Delete Team does, releasing its
	// claims and cancelling its pending requests (bulk-actions.md slice 7).
	DeleteTeams Action = "teams.delete"
	// RemoveTeamMembers removes each of a Team's members from it, as one
	// Remove does, but never the person running it, nor, as it names no
	// replacements, the Team's last Team owner (bulk-actions.md slice 8).
	RemoveTeamMembers Action = "team_members.remove"
	// RemoveMembers removes each member from the Organization, as one
	// Remove does, with the same exceptions.
	RemoveMembers Action = "members.remove"
	// RevokeInvitations revokes each pending Invitation, as one Revoke does.
	RevokeInvitations Action = "invitations.revoke"
	// ResendInvitations resends each pending Invitation, as one Resend does:
	// each is emailed on its own, as its row commits.
	ResendInvitations Action = "invitations.resend"
	// UpdateToDefaults updates the values chosen, of each Rotation binding,
	// to what a new binding of its Team would start with, as one edit does.
	UpdateToDefaults Action = "rotation_bindings.update_to_defaults"
)

// Valid reports whether a is an Action.
func (a Action) Valid() bool {
	switch a {
	case CleanUpExpired, Claim, Request, Approve, Deny, Cancel, DeleteTeams, UpdateToDefaults:
		return true
	}
	return a.onMembers()
}

// onMembers reports whether a is of a list of people or of Invitations,
// rather than of app registrations (members.go).
func (a Action) onMembers() bool {
	switch a {
	case RemoveTeamMembers, RemoveMembers, RevokeInvitations, ResendInvitations:
		return true
	}
	return false
}

// onTeams reports whether a is of the Teams list's rows, Teams, rather than
// app registrations.
func (a Action) onTeams() bool { return a == DeleteTeams }

// onBindings reports whether a is of Rotation bindings that differ from the
// current defaults (bindings.go).
func (a Action) onBindings() bool { return a == UpdateToDefaults }

// onRequests reports whether a is of the Requests view's rows, requests,
// rather than app registrations.
func (a Action) onRequests() bool { return a == Approve || a == Deny || a == Cancel }

// decides reports whether a decides requests, with a reason.
func (a Action) decides() bool { return a == Approve || a == Deny }

// requestTab is the Requests view's tab a's rows are on: To decide for an
// Approve or a Deny, Yours for a Cancel.
func (a Action) requestTab() tenancy.RequestTab {
	if a == Cancel {
		return tenancy.TabYours
	}
	return tenancy.TabDecide
}

// forTeam reports whether a is for one Team, chosen as it starts.
func (a Action) forTeam() bool { return a == Claim || a == Request }

// writesToEntra reports whether a's rows write to Entra, and so take from
// their Entra tenant's bulk write budget. A Claim writes nothing to Entra.
func (a Action) writesToEntra() bool { return a == CleanUpExpired }

// Status is a bulk action's status.
type Status string

// Statuses.
const (
	StatusPrepared Status = "prepared"
	StatusRunning  Status = "running"
	StatusStopped  Status = "stopped"
	StatusFinished Status = "finished"
)

// Valid reports whether s is a Status.
func (s Status) Valid() bool {
	switch s {
	case StatusPrepared, StatusRunning, StatusStopped, StatusFinished:
		return true
	}
	return false
}

// State is a row's state.
type State string

// States.
const (
	StateSkipped    State = "skipped"
	StateWaiting    State = "waiting"
	StateRunning    State = "running"
	StateDone       State = "done"
	StateFailed     State = "failed"
	StateNotStarted State = "not_started"
)

// Valid reports whether s is a State.
func (s State) Valid() bool {
	switch s {
	case StateSkipped, StateWaiting, StateRunning, StateDone, StateFailed, StateNotStarted:
		return true
	}
	return false
}

const (
	// PreparedFor is how long a prepared bulk action can be started: after
	// that the list may have changed, and the purge deletes it.
	PreparedFor = 15 * time.Minute
	// KeptFor is how long a bulk action and its rows are kept after it
	// ends. The audit entries are the lasting record.
	KeptFor = 30 * 24 * time.Hour
	// MaxRunning is how many bulk actions an Account may have running at
	// once.
	MaxRunning = 3
	// MaxListed is the most bulk actions List returns.
	MaxListed = 100
	// MaxIDs is the most rows a selection may name by ID, or leave out.
	MaxIDs = 25000
)

// Errors.
var (
	// ErrExpired: it was prepared more than PreparedFor ago.
	ErrExpired = errors.New("bulk action expired")
	// ErrNothingToDo: every row is skipped.
	ErrNothingToDo = errors.New("bulk action has nothing to do")
	// ErrNotStarted: stopping one that's only prepared.
	ErrNotStarted = errors.New("bulk action not started")
	// ErrNotPreparer: an Organization admin starting one someone else
	// prepared, which only that person may.
	ErrNotPreparer = errors.New("only the person who prepared a bulk action may start it")
	// ErrInvalidSelection: a selection that names no rows, or both IDs and a
	// query, or neither, or too many IDs.
	ErrInvalidSelection = errors.New("invalid selection")
	// ErrNoneFound: a selection by ID that names none of the Organization's
	// rows. One that names some has the others left out.
	ErrNoneFound = errors.New("none of the selected rows is the Organization's")
	// ErrTeamRequired: starting a Claim or a Request without its Team.
	ErrTeamRequired = errors.New("a Claim or a Request needs its Team")
	// ErrTeamNotWanted: starting an action that isn't for a Team, with one.
	ErrTeamNotWanted = errors.New("only a Claim and a Request are for a Team")
	// ErrJustificationNotWanted: starting an action other than a Request
	// with a justification. A Request without one is
	// claims.ErrInvalidJustification.
	ErrJustificationNotWanted = errors.New("only a Request takes a justification")
	// ErrPreparedTeamGone: starting a team_members.remove whose Team was
	// deleted after it was prepared. It is tenancy.ErrTeamNotFound.
	ErrPreparedTeamGone = fmt.Errorf("the Team whose members it removes was deleted: %w", tenancy.ErrTeamNotFound)
	// ErrReasonNotWanted: starting an action other than an Approve or a
	// Deny with a reason. One that's too long, or isn't text, is
	// tenancy.ErrInvalidRequestReason.
	ErrReasonNotWanted = errors.New("only an Approve or a Deny takes a reason")
	// ErrValuesRequired: starting an update to the defaults without one or
	// more of the five values to update.
	ErrValuesRequired = errors.New("an update to the defaults needs the values to update")
	// ErrValuesNotWanted: starting any other action with values.
	ErrValuesNotWanted = errors.New("only an update to the defaults takes values")
)

// TeamForbiddenError means starting a Claim or a Request for a Team the
// person can't manage: only its Team owners and Organization admins can
// claim or request for it.
type TeamForbiddenError struct {
	Team string
	// Verb is what the action does for a Team: "claim" or "request".
	Verb string
}

func (e *TeamForbiddenError) Error() string {
	return "Only the " + e.Team + " Team's Team owners and Organization admins can " + e.Verb + " for it. Choose one of your own Teams."
}

// ConfirmationError means start was sent without the bulk action's phrase.
type ConfirmationError struct {
	// Phrase is the phrase to type.
	Phrase string
}

func (e *ConfirmationError) Error() string {
	return "That isn’t the phrase for this action. Type “" + e.Phrase + "”."
}

// RunningLimitError means the Account already has MaxRunning bulk actions
// running.
type RunningLimitError struct{ Running int }

func (e *RunningLimitError) Error() string {
	return fmt.Sprintf("You have %d bulk actions running. Wait for one to finish, or stop one.", e.Running)
}

// Query is a list's search, filters and order, as its endpoint parses them.
type Query struct {
	Filter     entra.Filter
	Sort       entra.Sort
	Descending bool
	// Raw is the query as it was sent, kept with the bulk action for its
	// result page's line and its audit entry. Never a secret: a list's
	// parameters are names, IDs and yes-or-no filters.
	Raw json.RawMessage
}

// RequestQuery is the Requests view's tab, filters and search, as its list
// endpoint parses them.
type RequestQuery struct {
	Filter tenancy.RequestFilter
	// Raw is the query as it was sent, kept with the bulk action as Query's
	// is. Never a secret: a tab, a kind, a Team's ID and a search.
	Raw json.RawMessage
}

// TeamQuery is the Teams list's search and toggle, as its list endpoint
// parses them.
type TeamQuery struct {
	Filter tenancy.TeamFilter
	// Raw is the query as it was sent, kept with the bulk action as Query's
	// is. Never a secret: a search and a yes-or-no toggle.
	Raw json.RawMessage
}

// BindingQuery is the search and filters of the list of Rotation bindings
// that differ from the current defaults, as its list endpoint parses them.
type BindingQuery struct {
	Filter tenancy.DifferingFilter
	// Raw is the query as it was sent, kept with the bulk action as Query's
	// is. Never a secret: a search, a Team's ID and which value differs.
	Raw json.RawMessage
}

// SearchQuery is a list's search, as its endpoint parses it: the lists of
// people and of Invitations have a search and nothing else.
type SearchQuery struct {
	// Q is the search, or nil for every row.
	Q *string
	// Raw is the query as it was sent, kept with the bulk action as Query's
	// is. Never a secret: a search for a name or an address.
	Raw json.RawMessage
}

// Selection is which rows: IDs ticked by hand, or every row Query, for an
// app registration list, Requests, for the Requests view, Teams, for the
// Teams list, Bindings, for the Rotation bindings that differ from the
// defaults, or Members or Invitations, for a list of people or of
// Invitations, matches but Except.
type Selection struct {
	IDs      []uuid.UUID
	Query    *Query
	Requests *RequestQuery
	Teams    *TeamQuery
	Bindings *BindingQuery
	Except   []uuid.UUID
	// Members is a list of people's search: the member directory's, or a
	// Team's member list's, for a Remove.
	Members *SearchQuery
	// Invitations is the Invitations list's search, for a Revoke or a
	// Resend.
	Invitations *SearchQuery
	// Team is the Team whose members a team_members.remove is of, which
	// it needs, and no other action takes.
	Team *uuid.UUID
}

func (sel Selection) validate(action Action) error {
	given := 0
	for _, g := range []bool{len(sel.IDs) > 0, sel.Query != nil, sel.Requests != nil, sel.Teams != nil, sel.Bindings != nil} {
		if g {
			given++
		}
	}
	switch {
	case given != 1 && action.onRequests():
		return fmt.Errorf("%w: give either ids, with at least one, or requestQuery", ErrInvalidSelection)
	case given != 1 && action.onTeams():
		return fmt.Errorf("%w: give either ids, with at least one, or teamQuery", ErrInvalidSelection)
	case given != 1 && action.onBindings():
		return fmt.Errorf("%w: give either ids, with at least one, or bindingQuery", ErrInvalidSelection)
	case given != 1:
		return fmt.Errorf("%w: give either ids, with at least one, or query", ErrInvalidSelection)
	case len(sel.IDs) > 0 && len(sel.Except) > 0:
		return fmt.Errorf("%w: except goes with a query, not ids", ErrInvalidSelection)
	case len(sel.IDs) > MaxIDs || len(sel.Except) > MaxIDs:
		return fmt.Errorf("%w: at most %d IDs", ErrInvalidSelection, MaxIDs)
	case sel.Query != nil && action.onRequests():
		return fmt.Errorf("%w: %s selects requests, by ids or requestQuery, not an app registration list's query", ErrInvalidSelection, action)
	case sel.Query != nil && action.onTeams():
		return fmt.Errorf("%w: %s selects Teams, by ids or teamQuery, not an app registration list's query", ErrInvalidSelection, action)
	case sel.Query != nil && action.onBindings():
		return fmt.Errorf("%w: %s selects %s, not query", ErrInvalidSelection, action, action.selectsBy())
	case sel.Bindings != nil && !action.onBindings():
		return fmt.Errorf("%w: %s selects %s, not bindingQuery", ErrInvalidSelection, action, action.selectsBy())
	case sel.Requests != nil && !action.onRequests():
		return fmt.Errorf("%w: %s selects %s, not requestQuery", ErrInvalidSelection, action, action.selectsBy())
	case sel.Teams != nil && !action.onTeams():
		return fmt.Errorf("%w: %s selects %s, not teamQuery", ErrInvalidSelection, action, action.selectsBy())
	case sel.Requests != nil && sel.Requests.Filter.Tab != action.requestTab():
		return fmt.Errorf("%w: %s selects from the %s tab, so requestQuery's tab must be %s", ErrInvalidSelection, action,
			action.requestTab(), action.requestTab())
	}
	return nil
}

// selectionRecord is what's kept of a selection.
type selectionRecord struct {
	Kind   string          `json:"kind"`
	Query  json.RawMessage `json:"query,omitempty"`
	IDs    int             `json:"ids,omitempty"`
	Except int             `json:"except,omitempty"`
}

// selectsBy says what a's rows are and how they're chosen, as a refusal of
// another list's query says it.
func (a Action) selectsBy() string {
	switch {
	case a.onRequests():
		return "requests, by ids or requestQuery"
	case a.onTeams():
		return "Teams, by ids or teamQuery"
	case a.onBindings():
		return "Rotation bindings, by ids or bindingQuery"
	}
	return "app registrations, by ids or query"
}

func (sel Selection) record() selectionRecord {
	var raw json.RawMessage
	switch sq := sel.searchQuery(); {
	case sel.Teams != nil:
		raw = sel.Teams.Raw
	case sel.Requests != nil:
		raw = sel.Requests.Raw
	case sel.Bindings != nil:
		raw = sel.Bindings.Raw
	case sq != nil:
		raw = sq.Raw
	case sel.Query != nil:
		raw = sel.Query.Raw
	default:
		return selectionRecord{Kind: "ids", IDs: len(sel.IDs)}
	}
	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}
	return selectionRecord{Kind: "query", Query: raw, Except: len(sel.Except)}
}

// SelectionSummary is what a bulk action was prepared from.
type SelectionSummary struct {
	// Kind is "ids" or "query".
	Kind string
	// Query is the list's query as it was sent, for "query": an app
	// registration list's, or the action's own list's.
	Query json.RawMessage
	// IDs is how many IDs were sent, for "ids"; Except how many rows were
	// left out of a query's.
	IDs, Except int
}

// Counts are how many rows are in each state.
type Counts struct {
	Total, Skipped, Waiting, Running, Done, Failed, NotStarted int
}

// Skip is how many rows were skipped for one reason, and what it says, as
// it was prepared, or, with AsItRan, as it ran.
type Skip struct {
	Reason, Message string
	Count           int
	AsItRan         bool
}

// BulkAction is a bulk action as its progress line and result page read it.
type BulkAction struct {
	ID             uuid.UUID
	OrganizationID uuid.UUID
	Action         Action
	Status         Status
	// PreparedBy is the Account that prepared it, which it runs as, or nil
	// once that Account is gone.
	PreparedBy     *uuid.UUID
	PreparedByName *string
	PreparedAt     time.Time
	StartedAt      *time.Time
	StoppedAt      *time.Time
	StoppedByName  *string
	EndedAt        *time.Time
	Selection      SelectionSummary
	Counts         Counts
	Skipped        []Skip
	// ClientSecretsToDelete is how many Expired client secrets the rows
	// still waiting have, by the mirror as it was prepared;
	// ClientSecretsDeleted how many the rows deleted, each audited.
	ClientSecretsToDelete, ClientSecretsDeleted int
	// ConfirmPhrase is the phrase start asks for, while it's prepared and
	// acts on more than one row; "" if it needs none. A Claim's is followed,
	// as start checks it, by "for" and the name of the Team it's started
	// for: "claim 25 app registrations for Payments". A Delete of one Team
	// asks for the Team's name, typed exactly, as one Delete Team does.
	ConfirmPhrase string
	// Estimate is about how long the rows still waiting take at the pace of
	// the Entra tenants' bulk write budgets, the slowest one's.
	Estimate time.Duration
	// TeamID and TeamName are the Team a Claim claims for, or a Request
	// requests for, once it has started: TeamID is nil once the Team is
	// deleted, and TeamName stays.
	TeamID   *uuid.UUID
	TeamName *string
	// OwnersReadAt is, for a Team owner's Claim, when Lookout's last sync
	// read the Entra owners its waiting rows were checked against as it was
	// prepared: the oldest of their Entra tenants'. nil for an Organization
	// admin's, which checks nobody's.
	OwnersReadAt *time.Time
	// WaitingRequests is, for an action on requests, how many of its rows
	// still to do are of each kind, which its dialog says what becomes of.
	WaitingRequests *RequestKinds
	// TeamsTake is, for a Delete of Teams, what its rows still to do take
	// with them, summed, as they were prepared: what its dialog says goes.
	TeamsTake *TeamTakes
	// Rotations is, for a prepared update to the defaults, how many of its
	// rows to do would rotate straight away, by the values updated. Only
	// Prepare and Get read it.
	Rotations []tenancy.RotationCount
	// Values are, for an update to the defaults that was started, the values
	// it updates, by their fields.
	Values []string
}

// RequestKinds counts requests by kind.
type RequestKinds struct {
	Claim, Membership int
}

// TeamTakes is what deleting a Team takes with it (bulk-actions.md §7.3):
// its members, its claims, the Rotation bindings on the app registrations
// it claims, which releasing them deletes, and its pending requests, claim
// requests and Membership requests, which are cancelled.
type TeamTakes struct {
	Members  int `json:"members"`
	Claims   int `json:"claims"`
	Bindings int `json:"bindings"`
	Requests int `json:"requests"`
}

// StartOptions is what the dialog asked for, which start takes.
type StartOptions struct {
	// Confirm is the phrase the person typed.
	Confirm string
	// TeamID is the Team a Claim claims for, or a Request requests for; nil
	// for any other action.
	TeamID *uuid.UUID
	// Justification is a Request's, one for every row's claim request; ""
	// for any other action.
	Justification string
	// Reason is an Approve's or a Deny's, one for every row's decision, and
	// optional; "" for any other action.
	Reason string
	// Values are the values an update to the defaults updates, by their
	// rotationpolicy.Field; empty for any other action.
	Values []string
}

// ExpiresAt is until when a prepared bulk action can be started.
func (b BulkAction) ExpiresAt() time.Time { return b.PreparedAt.Add(PreparedFor) }

// Item is one row of a bulk action.
type Item struct {
	Position int
	ObjectID uuid.UUID
	// ObjectKind is a request's kind, "claim", "membership" or "transfer"
	// (always skipped); "" for an
	// app registration.
	ObjectKind      string
	Name            string
	State           State
	Reason, Message *string
	// DeletedKeyIDs are the client secrets a cleanup's row deleted.
	DeletedKeyIDs []uuid.UUID
	Attempts      int
	NextTryAt     *time.Time
	FinishedAt    *time.Time
	EntraTenantID *uuid.UUID
	// EntraTenantName is its Entra tenant's name, while the Organization
	// still has the tenant; nil for a row of no tenant.
	EntraTenantName *string
	// AppRegistrationID is a Rotation binding's app registration, which its
	// page is under, while the binding is there; nil for any other row.
	AppRegistrationID *uuid.UUID
	// Takes is, for a Team's row that was to do as it was prepared, what
	// deleting it takes with it, counted then, whatever the row's state
	// now; nil for a row skipped as it was prepared, and for every other
	// action's rows.
	Takes *TeamTakes
}

// Service prepares, starts, stops and reads bulk actions.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
	jobs *river.Client[pgx.Tx]
	// emails sends a stopped bulk action's held emails.
	emails *notify.Recorder
	log    *slog.Logger
	// Now is the clock; tests replace it.
	Now func() time.Time
}

// New returns a Service that queues bulk actions' jobs, and the emails a
// stopped one held, with jobs.
func New(pool *pgxpool.Pool, jobs *river.Client[pgx.Tx], log *slog.Logger) *Service {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{pool: pool, q: dbq.New(pool), jobs: jobs, emails: notify.NewRecorder(jobs), log: log, Now: time.Now}
}

// Prepare prepares a bulk action of action on sel, as m: it works out the
// rows, checks each from the database as m, and stores them, in one
// statement. Nothing happens to them yet. Any member may prepare one; a row
// they may not act on is skipped, with the reason.
func (s *Service) Prepare(ctx context.Context, m tenancy.Membership, action Action, sel Selection) (BulkAction, error) {
	if !action.Valid() {
		return BulkAction{}, fmt.Errorf("%w: unknown action %q", ErrInvalidSelection, action)
	}
	if action.onMembers() {
		if err := sel.validateMembers(action); err != nil {
			return BulkAction{}, err
		}
	} else if sel.Members != nil || sel.Invitations != nil || sel.Team != nil {
		return BulkAction{}, fmt.Errorf("%w: %s doesn't select by memberQuery, invitationQuery or teamId", ErrInvalidSelection, action)
	} else if err := sel.validate(action); err != nil {
		return BulkAction{}, err
	}
	record, err := json.Marshal(sel.record())
	if err != nil {
		return BulkAction{}, fmt.Errorf("record the selection: %w", err)
	}
	id := uuid.New()
	now := s.Now()
	// The rows count, and later ask for, only client secrets that expired
	// by this, which the person then confirms.
	expiredBefore := now.Add(-bindings.ExpiredCleanupMargin)
	err = inTx(ctx, s.pool, s.q, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := q.InsertBulkAction(ctx, dbq.InsertBulkActionParams{
			ID: id, OrganizationID: m.OrgID, AccountID: &m.AccountID, Action: string(action), Selection: record, ExpiredBefore: expiredBefore,
		}); err != nil {
			return fmt.Errorf("record the bulk action: %w", err)
		}
		var n int64
		switch {
		case action.onRequests():
			n, err = insertRequestItems(ctx, tx, q, id, action, m, sel)
		case action.onTeams():
			n, err = insertTeamItems(ctx, tx, id, m, sel)
		case action.onMembers():
			n, err = insertMemberItems(ctx, tx, q, id, action, m, sel)
		case action.onBindings():
			n, err = insertUpdateItems(ctx, tx, q, id, m, sel)
		default:
			n, err = insertItems(ctx, tx, id, action, m, sel, now, expiredBefore)
		}
		if err != nil {
			return err
		}
		if n == 0 && len(sel.IDs) > 0 {
			return ErrNoneFound
		}
		if action == Claim && !m.IsAdmin() {
			if err := q.SetBulkActionOwnersReadAt(ctx, id); err != nil {
				return fmt.Errorf("record when the Entra owners were read: %w", err)
			}
		}
		s.log.InfoContext(ctx, "prepared a bulk action", "organization_id", m.OrgID, "bulk_action_id", id, "action", action, "rows", n)
		return nil
	})
	if err != nil {
		return BulkAction{}, err
	}
	return s.readWithRotations(ctx, m.OrgID, id)
}

// readWithRotations is read, with Rotations.
func (s *Service) readWithRotations(ctx context.Context, orgID, id uuid.UUID) (BulkAction, error) {
	b, err := s.read(ctx, s.q, orgID, id)
	if err != nil || !b.Action.onBindings() || b.Status != StatusPrepared {
		return b, err
	}
	b.Rotations, err = tenancy.CountRotationsIfUpdated(ctx, s.pool, orgID, id)
	return b, err
}

// Get returns one of the Organization's bulk actions, which only the
// Account that prepared it and Organization admins may read: anyone else
// gets tenancy.ErrNotFound.
func (s *Service) Get(ctx context.Context, m tenancy.Membership, id uuid.UUID) (BulkAction, error) {
	b, err := s.readWithRotations(ctx, m.OrgID, id)
	if err != nil {
		return BulkAction{}, err
	}
	if !mayRead(m, b.PreparedBy) {
		return BulkAction{}, tenancy.ErrNotFound
	}
	return b, nil
}

// mayRead reports whether m may read a bulk action that preparedBy
// prepared.
func mayRead(m tenancy.Membership, preparedBy *uuid.UUID) bool {
	return m.IsAdmin() || (preparedBy != nil && *preparedBy == m.AccountID)
}

// List returns the Organization's bulk actions, newest first, at most
// MaxListed: m's own, or with all, everyone's, which only an Organization
// admin may list (tenancy.ErrForbidden); those with status, if it's set.
func (s *Service) List(ctx context.Context, m tenancy.Membership, all bool, status *Status) ([]BulkAction, error) {
	if all && !m.IsAdmin() {
		return nil, tenancy.ErrForbidden
	}
	p := dbq.ListBulkActionsParams{OrganizationID: m.OrgID, MaxRows: MaxListed}
	if !all {
		p.AccountID = &m.AccountID
	}
	if status != nil {
		p.Status = new(string(*status))
	}
	rows, err := s.q.ListBulkActions(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("list bulk actions: %w", err)
	}
	out := make([]BulkAction, 0, len(rows))
	for _, r := range rows {
		b, err := s.complete(ctx, s.q, dbq.GetBulkActionRow(r))
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// Reasons are the codes a row is skipped for, as it's prepared
// (cleanUpExpiredItems) or as it runs (run.go), which the rows endpoint
// filters by. A row that fails has none: its message says why.
var Reasons = []string{
	"nothing_expired", "exempt", "not_claimed", "forbidden", "no_write_access", "not_owner",
	"deleted_in_entra", "connection_app_registration", "nothing_to_clean_up",
	"already_claimed", "not_entra_owner", "owners_out_of_date", "request_pending",
	"not_pending", "own_request", "not_decider", "request_gone", "already_on_team", "not_requester", "transfer_request",
	"already_deleted",
	"self", "last_team_owner", "last_admin", "not_member", "answered",
	"nothing_to_update", "left_as_it_is",
}

// Items returns a page of a bulk action's rows, in the list's order, after
// position after, those in state and with reason, each if it's set, and the
// position to ask for the next page after, or 0 on the last. Who may read
// them is as for Get.
func (s *Service) Items(ctx context.Context, m tenancy.Membership, id uuid.UUID, state *State, reason *string, after, limit int) ([]Item, int, error) {
	if after < 0 || after > math.MaxInt32 || limit < 1 || limit > entra.MaxPageSize {
		return nil, 0, fmt.Errorf("%w: a page starts after a row's position, and holds 1 to %d rows", ErrInvalidSelection, entra.MaxPageSize)
	}
	if _, err := s.Get(ctx, m, id); err != nil {
		return nil, 0, err
	}
	p := dbq.ListBulkActionItemsParams{BulkActionID: id, After: int32(after), MaxRows: int32(limit) + 1, Reason: reason}
	if state != nil {
		p.State = new(string(*state))
	}
	rows, err := s.q.ListBulkActionItems(ctx, p)
	if err != nil {
		return nil, 0, fmt.Errorf("list the bulk action's rows: %w", err)
	}
	next := 0
	if len(rows) > limit {
		rows = rows[:limit]
		next = int(rows[len(rows)-1].Position)
	}
	out := make([]Item, len(rows))
	for i, r := range rows {
		done, err := deletedKeys(r.Outcomes)
		if err != nil {
			return nil, 0, err
		}
		deleted := slices.SortedFunc(maps.Keys(done), func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
		if deleted == nil {
			deleted = []uuid.UUID{}
		}
		out[i] = Item{
			Position: int(r.Position), ObjectID: r.ObjectID, ObjectKind: deref(r.ObjectKind), Name: r.Name, State: State(r.State),
			Reason: r.Reason, Message: r.Message,
			DeletedKeyIDs: deleted, Attempts: int(r.Attempts), FinishedAt: r.FinishedAt, EntraTenantID: r.EntraTenantID,
			EntraTenantName: r.EntraTenantName, AppRegistrationID: r.BindingAppRegistrationID,
		}
		if r.State == string(StateRunning) {
			out[i].NextTryAt = r.NotBefore
		}
		if len(r.Takes) > 0 {
			var takes TeamTakes
			if err := json.Unmarshal(r.Takes, &takes); err != nil {
				return nil, 0, fmt.Errorf("read what a Team's row takes with it: %w", err)
			}
			out[i].Takes = &takes
		}
	}
	return out, next, nil
}

// Start starts a prepared bulk action, as the Account that prepared it,
// which only it may: an Organization admin who didn't gets ErrNotPreparer,
// and anyone else tenancy.ErrNotFound. o.Confirm is the phrase the person
// typed, which must be its ConfirmPhrase (ConfirmationError) if it acts on
// more than one row, or for a Delete of one Team, that Team's name, exactly. A Claim and a Request need o.TeamID (ErrTeamRequired),
// a Team the person may claim or request for (tenancy.ErrTeamNotFound,
// *TeamForbiddenError), and no other action takes one (ErrTeamNotWanted). A
// Request needs o.Justification (claims.ErrInvalidJustification), which no
// other action takes (ErrJustificationNotWanted), and counts once against
// the Requests the person may submit in an hour, here, under the
// Organization's lock, so two at once can't both pass the limit
// (*tenancy.RequestRateLimitedError). An update to the defaults needs
// o.Values (ErrValuesRequired), which no other action takes
// (ErrValuesNotWanted). started is false if it had already
// started, when nothing more is started. It queues the one job that does
// its rows, and audits that it started.
func (s *Service) Start(ctx context.Context, m tenancy.Membership, id uuid.UUID, o StartOptions) (b BulkAction, started bool, err error) {
	err = inTx(ctx, s.pool, s.q, func(tx pgx.Tx, q *dbq.Queries) error {
		started = false
		role, err := tenancy.LockAsMember(ctx, q, m)
		if err != nil {
			return err
		}
		row, err := q.LockBulkAction(ctx, dbq.LockBulkActionParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotFound
		} else if err != nil {
			return fmt.Errorf("lock the bulk action: %w", err)
		}
		if row.AccountID == nil || *row.AccountID != m.AccountID {
			if role == tenancy.RoleAdmin {
				return ErrNotPreparer
			}
			return tenancy.ErrNotFound
		}
		if Status(row.Status) != StatusPrepared {
			return nil
		}
		// By the database's clock, which set prepared_at, not the app's.
		if row.Now.After(row.PreparedAt.Add(PreparedFor)) {
			return ErrExpired
		}
		action := Action(row.Action)
		if action == RemoveTeamMembers {
			// Its Team is the one it was prepared for. Deleted since, its
			// team_id is gone (ON DELETE SET NULL), and with it its members:
			// there's no one left to remove, and nothing to start.
			prepared, err := q.GetBulkAction(ctx, dbq.GetBulkActionParams{OrganizationID: m.OrgID, ID: id})
			if err != nil {
				return fmt.Errorf("read the bulk action: %w", err)
			}
			if prepared.TeamID == nil {
				return ErrPreparedTeamGone
			}
		}
		var teamID *uuid.UUID
		var teamName, justification, reason *string
		switch {
		case action.forTeam() && o.TeamID == nil:
			return ErrTeamRequired
		case !action.forTeam() && o.TeamID != nil:
			return ErrTeamNotWanted
		case action != Request && o.Justification != "":
			return ErrJustificationNotWanted
		case !action.decides() && o.Reason != "":
			return ErrReasonNotWanted
		case !action.onBindings() && len(o.Values) > 0:
			return ErrValuesNotWanted
		case o.TeamID != nil:
			// Under the Organization's lock LockAsMember took: each row checks
			// again, as it's claimed or requested.
			access, err := tenancy.LockTeam(ctx, q, m, *o.TeamID)
			if err != nil {
				return err
			}
			if !access.CanManage() {
				verb := "claim"
				if action == Request {
					verb = "request"
				}
				return &TeamForbiddenError{Team: access.TeamName(), Verb: verb}
			}
			teamID, teamName = new(access.TeamID()), new(access.TeamName())
		}
		if action == Request {
			j, err := claims.CleanJustification(o.Justification)
			if err != nil {
				return err
			}
			justification = &j
		}
		if action.decides() {
			// Optional, as one decision's is.
			why, err := tenancy.CleanRequestReason(o.Reason)
			if err != nil {
				return err
			}
			if why != "" {
				reason = &why
			}
		}
		var values []string
		if action.onBindings() {
			if values, err = updateValues(o.Values); err != nil {
				return err
			}
		}
		cur, err := s.complete(ctx, q, dbq.GetBulkActionRow{ID: id, Action: row.Action, Status: row.Status, PreparedAt: row.PreparedAt})
		if err != nil {
			return err
		}
		if cur.Counts.Waiting == 0 {
			return ErrNothingToDo
		}
		phrase := cur.ConfirmPhrase
		if phrase != "" && action == Claim {
			// A Claim's phrase names the Team it was started for, as sent.
			phrase += " for " + *teamName
		}
		switch {
		case action == DeleteTeams && cur.Counts.Waiting == 1:
			// One Team's name, typed exactly, as one Delete Team asks (§7.3).
			if o.Confirm != phrase {
				return &ConfirmationError{Phrase: phrase}
			}
		case phrase != "" && normalizePhrase(o.Confirm) != normalizePhrase(phrase):
			return &ConfirmationError{Phrase: phrase}
		}
		running, err := q.CountRunningBulkActions(ctx, dbq.CountRunningBulkActionsParams{OrganizationID: m.OrgID, AccountID: &m.AccountID})
		if err != nil {
			return fmt.Errorf("count the bulk actions running: %w", err)
		}
		if int(running) >= MaxRunning {
			return &RunningLimitError{Running: int(running)}
		}
		if action == Request {
			// It counts once, as it starts, however many rows it has (D11):
			// the Organization's lock holds the count until it has started.
			if err := tenancy.CheckRequestBudget(ctx, q, m); err != nil {
				return err
			}
		}
		if err := q.StartBulkAction(ctx, dbq.StartBulkActionParams{
			ID: id, TeamID: teamID, TeamName: teamName, Justification: justification, Reason: reason, UpdateValues: values,
		}); err != nil {
			return fmt.Errorf("start the bulk action: %w", err)
		}
		if _, err := s.jobs.InsertTx(ctx, tx, RunArgs{BulkActionID: id}, nil); err != nil {
			return fmt.Errorf("queue the bulk action's job: %w", err)
		}
		full, err := q.GetBulkAction(ctx, dbq.GetBulkActionParams{OrganizationID: m.OrgID, ID: id})
		if err != nil {
			return fmt.Errorf("read the bulk action: %w", err)
		}
		details := map[string]any{
			"action": row.Action, "rows": cur.Counts.Waiting, "skipped": cur.Counts.Skipped, "selection": json.RawMessage(full.Selection),
		}
		if Action(row.Action) == CleanUpExpired {
			details["clientSecrets"] = cur.ClientSecretsToDelete
		}
		if len(values) > 0 {
			details["values"] = values
		}
		if teamID != nil {
			details["teamId"], details["team"] = teamID.String(), *teamName
		} else if full.TeamID != nil && full.TeamName != nil {
			// A team_members.remove's Team, which it was prepared for.
			details["teamId"], details["team"] = full.TeamID.String(), *full.TeamName
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID, Actor: m.MemberActor(role), Action: audit.BulkActionStarted,
			TargetType: audit.TargetBulkAction, TargetID: id.String(), Details: details,
		}); err != nil {
			return err
		}
		started = true
		return nil
	})
	if err != nil {
		return BulkAction{}, false, err
	}
	if started {
		s.log.InfoContext(ctx, "started a bulk action", "organization_id", m.OrgID, "bulk_action_id", id)
	}
	b, err = s.read(ctx, s.q, m.OrgID, id)
	return b, started, err
}

// Stop stops a running bulk action at once: rows not started are marked
// so, rows done stay done, and the cleanups its rows asked for that no job
// holds or has decided to delete end, as stopped; those running finish what
// a job holds or has decided. The Account that
// started it and Organization admins may stop it; anyone else gets
// tenancy.ErrNotFound. One that has ended is returned as it is; one only
// prepared is ErrNotStarted. It audits that it stopped, as m.
func (s *Service) Stop(ctx context.Context, m tenancy.Membership, id uuid.UUID) (BulkAction, error) {
	err := inTx(ctx, s.pool, s.q, func(tx pgx.Tx, q *dbq.Queries) error {
		role, err := tenancy.LockAsMember(ctx, q, m)
		if err != nil {
			return err
		}
		row, err := q.LockBulkAction(ctx, dbq.LockBulkActionParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotFound
		} else if err != nil {
			return fmt.Errorf("lock the bulk action: %w", err)
		}
		if !mayRead(tenancy.Membership{AccountID: m.AccountID, Role: role}, row.AccountID) {
			return tenancy.ErrNotFound
		}
		switch Status(row.Status) {
		case StatusPrepared:
			return ErrNotStarted
		case StatusStopped, StatusFinished:
			return nil
		}
		if err := q.StopBulkAction(ctx, dbq.StopBulkActionParams{ID: id, StoppedBy: &m.AccountID}); err != nil {
			return fmt.Errorf("stop the bulk action: %w", err)
		}
		if _, err := q.MarkBulkItemsNotStarted(ctx, id); err != nil {
			return fmt.Errorf("mark the rows not started: %w", err)
		}
		// No row records an email once it has stopped: each checks, under
		// the lock this holds, that it still runs. So its emails go now.
		if err := s.emails.SendHeld(ctx, tx, m.OrgID, id); err != nil {
			return err
		}
		cur, err := s.read(ctx, q, m.OrgID, id)
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID, Actor: m.MemberActor(role), Action: audit.BulkActionStopped,
			TargetType: audit.TargetBulkAction, TargetID: id.String(), Details: countDetails(Action(row.Action), cur),
		})
	})
	if err != nil {
		return BulkAction{}, err
	}
	return s.read(ctx, s.q, m.OrgID, id)
}

// countDetails are an audit entry's counts of b's rows.
func countDetails(action Action, b BulkAction) map[string]any {
	d := map[string]any{
		"action": string(action), "done": b.Counts.Done, "failed": b.Counts.Failed, "skipped": b.Counts.Skipped,
		"notStarted": b.Counts.NotStarted, "running": b.Counts.Running,
	}
	if action == CleanUpExpired {
		d["clientSecretsDeleted"] = b.ClientSecretsDeleted
	}
	if b.TeamName != nil {
		d["team"] = *b.TeamName
	}
	if b.TeamID != nil {
		d["teamId"] = b.TeamID.String()
	}
	return d
}

// read reads one of the Organization's bulk actions, with its counts.
func (s *Service) read(ctx context.Context, q *dbq.Queries, orgID, id uuid.UUID) (BulkAction, error) {
	row, err := q.GetBulkAction(ctx, dbq.GetBulkActionParams{OrganizationID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return BulkAction{}, tenancy.ErrNotFound
	}
	if err != nil {
		return BulkAction{}, fmt.Errorf("read the bulk action: %w", err)
	}
	return s.complete(ctx, q, row)
}

// complete adds row's counts, phrase and estimate.
func (s *Service) complete(ctx context.Context, q *dbq.Queries, row dbq.GetBulkActionRow) (BulkAction, error) {
	b := BulkAction{
		ID: row.ID, OrganizationID: row.OrganizationID, Action: Action(row.Action), Status: Status(row.Status),
		PreparedBy: row.AccountID, PreparedByName: row.PreparedByName, PreparedAt: row.PreparedAt, StartedAt: row.StartedAt,
		StoppedAt: row.StoppedAt, StoppedByName: row.StoppedByName, EndedAt: row.EndedAt, Skipped: []Skip{},
		TeamID: row.TeamID, TeamName: row.TeamName, OwnersReadAt: row.OwnersReadAt, Values: row.UpdateValues,
	}
	if len(row.Selection) > 0 {
		var rec selectionRecord
		if err := json.Unmarshal(row.Selection, &rec); err != nil {
			return BulkAction{}, fmt.Errorf("read the bulk action's selection: %w", err)
		}
		b.Selection = SelectionSummary(rec)
	}
	states, err := q.CountBulkActionStates(ctx, row.ID)
	if err != nil {
		return BulkAction{}, fmt.Errorf("count the bulk action's rows: %w", err)
	}
	for _, st := range states {
		n := int(st.Rows)
		b.Counts.Total += n
		b.ClientSecretsDeleted += int(st.Deleted)
		switch State(st.State) {
		case StateSkipped:
			b.Counts.Skipped = n
		case StateWaiting:
			b.Counts.Waiting = n
			b.ClientSecretsToDelete = int(st.Writes)
		case StateRunning:
			b.Counts.Running = n
		case StateDone:
			b.Counts.Done = n
		case StateFailed:
			b.Counts.Failed = n
		case StateNotStarted:
			b.Counts.NotStarted = n
		}
	}
	if b.Counts.Skipped > 0 {
		skips, err := q.CountBulkActionSkips(ctx, row.ID)
		if err != nil {
			return BulkAction{}, fmt.Errorf("count the bulk action's skipped rows: %w", err)
		}
		for _, k := range skips {
			b.Skipped = append(b.Skipped, Skip{Reason: k.Reason, Message: k.Message, Count: int(k.Rows), AsItRan: k.AsItRan})
		}
	}
	if b.Status == StatusPrepared && b.Counts.Waiting >= 2 {
		b.ConfirmPhrase = confirmPhrase(b.Action, b.Counts.Waiting, b.ClientSecretsToDelete)
	}
	if b.Action.onRequests() {
		kinds, err := q.CountBulkActionWaitingKinds(ctx, row.ID)
		if err != nil {
			return BulkAction{}, fmt.Errorf("count the bulk action's requests by kind: %w", err)
		}
		b.WaitingRequests = &RequestKinds{Claim: int(kinds.Claim), Membership: int(kinds.Membership)}
	}
	if b.Action.onTeams() {
		if b.Status == StatusPrepared && b.Counts.Waiting == 1 {
			// A Delete of one Team asks for its name, as one Delete Team does.
			name, err := q.GetOnlyWaitingBulkItemName(ctx, row.ID)
			if err != nil {
				return BulkAction{}, fmt.Errorf("read the Team's name: %w", err)
			}
			b.ConfirmPhrase = name
		}
		takes, err := q.SumBulkTeamTakes(ctx, row.ID)
		if err != nil {
			return BulkAction{}, fmt.Errorf("count what the Teams take with them: %w", err)
		}
		b.TeamsTake = &TeamTakes{Members: int(takes.Members), Claims: int(takes.Claims), Bindings: int(takes.Bindings), Requests: int(takes.Requests)}
	}
	if b.Counts.Waiting > 0 && (b.Status == StatusPrepared || b.Status == StatusRunning) {
		writes, err := q.CountBulkActionTenantWrites(ctx, row.ID)
		if err != nil {
			return BulkAction{}, fmt.Errorf("count the bulk action's writes: %w", err)
		}
		most := 0
		for _, w := range writes {
			most = max(most, int(w.Writes))
		}
		b.Estimate = Estimate(most)
	}
	return b, nil
}

// confirmPhrase is the phrase start asks for: the verb, the count and the
// noun, in the dialog's own words (§7.3).
func confirmPhrase(action Action, rows, clientSecrets int) string {
	switch action {
	case CleanUpExpired:
		return "clean up " + groupDigits(clientSecrets) + " expired client secrets"
	case Claim:
		return "claim " + groupDigits(rows) + " app registrations"
	case Request:
		return "request " + groupDigits(rows) + " app registrations"
	case Approve:
		return "approve " + groupDigits(rows) + " requests"
	case Deny:
		return "deny " + groupDigits(rows) + " requests"
	case Cancel:
		return "cancel " + groupDigits(rows) + " requests"
	case DeleteTeams:
		return "delete " + groupDigits(rows) + " Teams"
	case RemoveTeamMembers, RemoveMembers:
		return "remove " + groupDigits(rows) + " members"
	case RevokeInvitations:
		return "revoke " + groupDigits(rows) + " Invitations"
	case ResendInvitations:
		return "resend " + groupDigits(rows) + " Invitations"
	case UpdateToDefaults:
		return "update " + groupDigits(rows) + " rotation bindings"
	}
	return fmt.Sprintf("%s %s rows", action, groupDigits(rows))
}

// groupDigits writes n with a comma between each group of three digits.
func groupDigits(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// normalizePhrase is a phrase as start compares it: capitals, commas and
// extra spaces don't matter.
func normalizePhrase(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.ReplaceAll(s, ",", ""))), " ")
}

// inTx runs fn in a transaction, committed if fn succeeds.
func inTx(ctx context.Context, pool *pgxpool.Pool, q *dbq.Queries, fn func(tx pgx.Tx, q *dbq.Queries) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(tx, q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
