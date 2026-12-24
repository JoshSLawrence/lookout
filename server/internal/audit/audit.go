// Package audit writes and reads the audit log: an append-only record of who
// did what, in which role, to what, and when.
//
// Postgres enforces the append-only part: a trigger on audit_entries rejects
// every UPDATE, DELETE and TRUNCATE. Write entries in the same transaction
// as the change they record, so one never lands without the other.
package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Role is the role an actor acted in.
type Role string

// Acting roles.
const (
	RolePlatformOperator  Role = "platform_operator"
	RoleOrganizationAdmin Role = "organization_admin"
	// RoleOrganizationMember is any Organization member, such as one
	// creating a Team.
	RoleOrganizationMember Role = "organization_member"
	RoleTeamOwner          Role = "team_owner"
	// RoleTeamMember is a Team member acting on their own membership, such
	// as leaving the Team.
	RoleTeamMember Role = "team_member"
	// RoleInvitee is an Account answering an Invitation addressed to it.
	RoleInvitee Role = "invitee"
	// RoleSystem is Lookout itself, with no Account behind it.
	RoleSystem Role = "system"
)

// Action is what happened.
type Action string

// Actions.
const (
	OrganizationCreated     Action = "organization.created"
	PlatformOperatorGranted Action = "platform_operator.granted"
	PlatformOperatorRevoked Action = "platform_operator.revoked"
	// PlatformOperatorConfigRevoked is the system taking away the
	// config-derived Platform operator role from an Account no longer in
	// LOOKOUT_PLATFORM_OPERATORS.
	PlatformOperatorConfigRevoked Action = "platform_operator.config_revoked"
	MemberRoleChanged             Action = "member.role_changed"
	MemberRemoved                 Action = "member.removed"
	InvitationSent                Action = "invitation.sent"
	InvitationResent              Action = "invitation.resent"
	InvitationRoleChanged         Action = "invitation.role_changed"
	InvitationRevoked             Action = "invitation.revoked"
	InvitationAccepted            Action = "invitation.accepted"
	InvitationDeclined            Action = "invitation.declined"
	MailConnectionCreated         Action = "mail_connection.created"
	MailConnectionUpdated         Action = "mail_connection.updated"
	TeamCreated                   Action = "team.created"
	TeamDeleted                   Action = "team.deleted"
	TeamMemberAdded               Action = "team.member_added"
	TeamMemberRoleChanged         Action = "team.member_role_changed"
	TeamMemberRemoved             Action = "team.member_removed"
	// TeamOwnershipTransferred is one Team's part of a Team ownership
	// transfer. A transfer writes one per Team it changes, so each Team's
	// history is complete on its own.
	TeamOwnershipTransferred Action = "team.ownership_transferred"
	// OrganizationDefaultsChanged records the old and new Organization
	// defaults, in details.from and details.to, and the Teams' own values that
	// locking a default cleared (details.clearedTeamDefaults) and that a lower
	// longest Lifetime lowered (details.loweredTeamDefaults). An entry from
	// when bindings followed the defaults (ADR-0015) may list the bindings'
	// own values a Lock cleared, in details.clearedOverrides.
	OrganizationDefaultsChanged Action = "organization_defaults.changed"
	// OrganizationOverridesCleared is migration 00029 clearing, as the
	// system, the overrides of Locked defaults that Lookout kept before
	// locking cleared them, listed in details.clearedOverrides as
	// OrganizationDefaultsChanged lists those a Lock clears.
	OrganizationOverridesCleared Action = "organization_defaults.overrides_cleared"
	// OrganizationAppRegistrationDefaultsRemoved is migration 00062
	// removing, as the system, the Organization's app registration
	// defaults, listed in details.removedAppRegistrationDefaults as each
	// app registration's own AppRegistrationDefaultRemoved entry has it.
	OrganizationAppRegistrationDefaultsRemoved Action = "organization_defaults.app_registration_defaults_removed"
)

// PlatformActions are the actions the platform audit view shows Platform
// operators.
var PlatformActions = []Action{
	OrganizationCreated,
	PlatformOperatorGranted,
	PlatformOperatorRevoked,
	PlatformOperatorConfigRevoked,
}

// Target types.
const (
	TargetOrganization = "organization"
	TargetAccount      = "account"
	TargetInvitation   = "invitation"
	// TargetMailConnection's ID is the Organization's, since each
	// Organization has at most one.
	TargetMailConnection = "mail_connection"
	TargetTeam           = "team"
)

// Actor is who acted, and in what role.
type Actor struct {
	// AccountID is nil when the system acted.
	AccountID *uuid.UUID
	Role      Role
}

// System is Lookout acting on its own.
func System() Actor { return Actor{Role: RoleSystem} }

// Account is an Account acting in a role.
func Account(id uuid.UUID, role Role) Actor { return Actor{AccountID: &id, Role: role} }

// Related names the objects an entry relates to besides its target, which
// the audit log can be filtered by. Each action's entries must name the
// ones it requires (specs), and should name any other that applies.
type Related struct {
	AppRegistration *uuid.UUID
	Team            *uuid.UUID
	// OtherTeam is a second Team the entry belongs to, besides Team, which
	// it needs: a transfer's is the Team that gave the app registration,
	// while Team is the one that received it. A Team's Activity keeps the
	// entries related to it either way (Filter.Team).
	OtherTeam *uuid.UUID
	// EntraTenant is the Entra tenant's tenant ID.
	EntraTenant *uuid.UUID
}

// ForAppRegistration relates an entry to an app registration, its Entra
// tenant and, if team isn't nil, the Team that claims it.
func ForAppRegistration(id, entraTenant uuid.UUID, team *uuid.UUID) Related {
	r := Related{AppRegistration: &id, EntraTenant: &entraTenant}
	if team != nil {
		t := *team
		r.Team = &t
	}
	return r
}

// ForTeam relates an entry to a Team.
func ForTeam(id uuid.UUID) Related { return Related{Team: &id} }

// ForEntraTenant relates an entry to an Entra tenant, by its tenant ID.
func ForEntraTenant(tenantID uuid.UUID) Related { return Related{EntraTenant: &tenantID} }

// Entry is one audit log entry.
type Entry struct {
	// Organization is nil for platform-level actions.
	Organization *uuid.UUID
	Actor        Actor
	Action       Action
	TargetType   string
	TargetID     string
	// Related is what else the entry relates to.
	Related Related
	// Details must never hold secrets.
	Details map[string]any
	// BulkAction is the bulk action the entry is one row of, if any:
	// Record adds it to Details as bulkActionId.
	BulkAction *uuid.UUID
}

// Record appends e to the audit log, through q, which is normally the
// transaction that makes the change e records. It refuses an action that
// specs doesn't list, and an entry that leaves out a related object its
// action requires.
func Record(ctx context.Context, q *dbq.Queries, e Entry) error {
	if (e.Actor.Role == RoleSystem) != (e.Actor.AccountID == nil) {
		return fmt.Errorf("audit %s: the system acts with no Account, and an Account never acts as the system", e.Action)
	}
	if err := e.Related.check(e.Action); err != nil {
		return err
	}
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	if e.BulkAction != nil {
		if _, ok := details["bulkActionId"]; ok {
			return fmt.Errorf("audit %s: the details name a bulk action as well as BulkAction: set only BulkAction", e.Action)
		}
		// A copy: the caller may record the same details again.
		details = maps.Clone(details)
		details["bulkActionId"] = e.BulkAction.String()
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("audit %s: encode details: %w", e.Action, err)
	}
	err = q.InsertAuditEntry(ctx, dbq.InsertAuditEntryParams{
		OrganizationID:    e.Organization,
		ActorAccountID:    e.Actor.AccountID,
		ActingRole:        string(e.Actor.Role),
		Action:            string(e.Action),
		TargetType:        e.TargetType,
		TargetID:          e.TargetID,
		Details:           raw,
		AppRegistrationID: e.Related.AppRegistration,
		TeamID:            e.Related.Team,
		OtherTeamID:       e.Related.OtherTeam,
		EntraTenantID:     e.Related.EntraTenant,
	})
	if err != nil {
		return fmt.Errorf("audit %s: %w", e.Action, err)
	}
	return nil
}

// DefaultPageSize and MaxPageSize bound a page of the audit log: a list's
// page, the same for every list that pages (lists-at-scale.md §4.2).
const (
	DefaultPageSize = 25
	MaxPageSize     = 100
)

// Row is one audit entry as the audit log reads it, with its actor's
// display name.
type Row = dbq.ListPlatformAuditEntriesRow

// Page is one page of audit entries, newest first.
type Page struct {
	Entries []Row
	// Next is the cursor for the next, older page, or 0 on the last page.
	Next int64
	// Objects are the objects the entries name that exist now and that the
	// reader may open (objectsOf), by type then ID. The platform audit log
	// has none.
	Objects []Object
}

// ErrInvalidFilter means a Filter can't be applied, such as one naming an
// action Lookout doesn't record.
var ErrInvalidFilter = errors.New("invalid audit log filter")

// Filter narrows an Organization's audit log. An entry is kept only if it
// matches every field set; the zero Filter keeps every entry. There's no
// search inside details.
type Filter struct {
	// From and To bound when the entry was written: from From, inclusive,
	// to To, exclusive.
	From, To *time.Time
	// Actor keeps the entries an Account wrote; System, those the system
	// wrote. Set at most one.
	Actor  *uuid.UUID
	System bool
	// Action keeps one action's entries; Group, its group's. Both may be
	// set, and both must then match.
	Action Action
	Group  Group
	// Team, AppRegistration and EntraTenant keep the entries related to
	// them (Entry.Related): Team, those related to it as either of their
	// Teams (Related.OtherTeam). EntraTenant is a tenant ID.
	Team, AppRegistration, EntraTenant *uuid.UUID
	// KeyVaultConnection keeps the entries about a Key Vault connection,
	// those it's the target of (TargetKeyVaultConnection), by Lookout's ID
	// for it: its page's Activity.
	KeyVaultConnection *uuid.UUID
	// ClaimRequestsSeenBy, if set, leaves out the entries of claim
	// requests and Transfer requests that this member may not see. Other
	// entries stay.
	ClaimRequestsSeenBy *Viewer
	// Without leaves out these actions' entries, which the reader may not
	// see, such as a Team's extra addresses for a Team member who isn't
	// one of its Team owners (TeamManagerActions). Other entries stay.
	Without []Action
	// WithoutDetails leaves out these details of each action's entries,
	// which the reader may not see (TeamManagerDetails). The entries stay.
	WithoutDetails map[Action][]string
	// TeamDetailsSeenBy, if set, leaves out of each entry what only the
	// members of the Team it's related to may see (TeamDetails), unless this
	// member is one of them. The entries stay.
	TeamDetailsSeenBy *Viewer
	// AdminDetails is whether the reader is an Organization admin. For anyone
	// else, what only they may see is left out of each entry (AdminDetails),
	// and the page's Objects are only those any member may open
	// (MemberObjectTypes). The entries stay.
	AdminDetails bool
	// Reader is the reader's Account, by which the page's objects that
	// depend on who reads them are offered: their own Subscriptions, and
	// their Teams' requests and settings (MemberObjectTypes).
	Reader uuid.UUID

	// badActor is an actor SetActor couldn't read.
	badActor bool
}

// SystemActor is how the actor filter names the system, as SetActor reads
// it.
const SystemActor = string(RoleSystem)

// SetActor sets f's actor from the form the API takes it in: an Account's
// ID, or SystemActor for the entries the system wrote. Anything else makes
// f invalid, which ListOrganization reports as ErrInvalidFilter. Reading the
// filter doesn't fail on its own, so callers check who may read the audit
// log first, and a member who may not learns that, not that the actor is
// malformed.
func (f *Filter) SetActor(actor string) {
	f.Actor, f.System, f.badActor = nil, false, false
	if actor == SystemActor {
		f.System = true
		return
	}
	id, err := uuid.Parse(actor)
	if err != nil {
		f.badActor = true
		return
	}
	f.Actor = &id
}

// Viewer is a member who isn't an Organization admin, as the claim
// requests they may see depend on it: those of their own Teams, and those
// they acted on themselves, such as submitting one before leaving its
// Team, as package claims shows them.
type Viewer struct {
	Account uuid.UUID
	Teams   []uuid.UUID
}

// ForTeamActivity is f for a Team's Activity, which keeps only the entries
// related to the Team, whatever Team f names.
func (f Filter) ForTeamActivity(team uuid.UUID) Filter {
	f.Team = &team
	return f
}

// ForAppRegistrationActivity is f for an app registration's Activity,
// which keeps only the entries related to the app registration, whatever
// app registration f names. It leaves out f's Entra tenant, which the app
// registration fixes.
func (f Filter) ForAppRegistrationActivity(app uuid.UUID) Filter {
	f.AppRegistration, f.EntraTenant = &app, nil
	return f
}

func (f Filter) validate() error {
	switch {
	case f.badActor:
		return fmt.Errorf("%w: actor must be an Account's ID, or %s for entries the system wrote", ErrInvalidFilter, SystemActor)
	case f.From != nil && f.To != nil && !f.From.Before(*f.To):
		return fmt.Errorf("%w: from must be before to", ErrInvalidFilter)
	case f.Actor != nil && f.System:
		return fmt.Errorf("%w: the actor is either an Account or the system, not both", ErrInvalidFilter)
	case f.Action != "" && !Known(f.Action):
		return fmt.Errorf("%w: %q isn't an action Lookout records; the audit actions endpoint lists them", ErrInvalidFilter, f.Action)
	case f.Group != "" && !KnownGroup(f.Group):
		return fmt.Errorf("%w: %q isn't an action group; the audit actions endpoint lists them", ErrInvalidFilter, f.Group)
	}
	return nil
}

// listSQL is the query for a page of orgID's audit log: up to limit entries
// older than before that f keeps, newest first.
//
// Each filter is a plain condition on one column, and migration 00024 gives
// each an index that leads with the Organization and is in ID order once
// the filter's value is fixed, so Postgres reads only this Organization's
// entries, newest first, and stops after a page. The conditions are built
// per filter, rather than written once with "IS NULL OR", so that a cached
// generic plan can't fall back to scanning the whole log.
//
// Postgres would otherwise often rather walk the primary key newest first,
// expecting this Organization's entries to be spread evenly among the
// others', and so skip every other Organization's newer entries, however
// many, to find a page of an Organization that's been quiet. Three things
// keep it on the Organization's indexes:
//
//   - It finds the page's IDs first, from the indexes alone where it can,
//     and only then reads their rows.
//   - It sorts the IDs by Organization, then ID, and names the
//     Organization as "= ANY" of a one-element array, which Postgres
//     doesn't treat as fixing it to one value. Only an index that leads
//     with the Organization yields that order; the primary key can't.
//   - An action group's actions each get their own branch, read from the
//     action index in ID order and merged, since one index scan for several
//     actions returns them action by action.
//
// TestAuditLogPerformance checks the plans.
func (f Filter) listSQL(orgID uuid.UUID, before int64, limit int32) (string, pgx.NamedArgs) {
	ids, args := f.idsSQL(orgID, before, limit)
	return `SELECT a.*, actor.display_name AS actor_name
FROM (
    ` + ids + `
) page
JOIN audit_entries a ON a.id = page.id
LEFT JOIN accounts actor ON actor.id = a.actor_account_id
ORDER BY a.id DESC`, args
}

// idsSQL is the query for the IDs of the entries listSQL reads, newest
// first.
func (f Filter) idsSQL(orgID uuid.UUID, before int64, limit int32) (string, pgx.NamedArgs) {
	where := []string{"e.organization_id = ANY (@organization_ids::uuid[])", "e.id < @before"}
	args := pgx.NamedArgs{"organization_ids": []uuid.UUID{orgID}, "before": cursor(before), "limit": limit}
	add := func(cond, name string, v any) {
		where = append(where, cond)
		if name != "" {
			args[name] = v
		}
	}
	if f.From != nil {
		add("e.created_at >= @from", "from", *f.From)
	}
	if f.To != nil {
		add("e.created_at < @to", "to", *f.To)
	}
	if f.Actor != nil {
		add("e.actor_account_id = @actor", "actor", *f.Actor)
	}
	if f.System {
		add("e.actor_account_id IS NULL", "", nil)
	}
	// An entry relates to a Team as its Team or its other Team, each read
	// from its own index, so a Team's entries are those two branches,
	// merged, as an action group's actions are. No entry is in both: its
	// two Teams differ (migration 00080).
	teamConds := []string{""}
	if f.Team != nil {
		teamConds = []string{"e.team_id = @team_id", "e.other_team_id = @team_id"}
		args["team_id"] = *f.Team
	}
	if f.AppRegistration != nil {
		add("e.app_registration_id = @app_registration_id", "app_registration_id", *f.AppRegistration)
	}
	if f.EntraTenant != nil {
		add("e.entra_tenant_id = @entra_tenant_id", "entra_tenant_id", *f.EntraTenant)
	}
	if f.KeyVaultConnection != nil {
		// Migration 00052's index is for exactly this condition.
		add("e.target_type = '"+TargetKeyVaultConnection+"' AND e.target_id = @key_vault_connection_id",
			"key_vault_connection_id", f.KeyVaultConnection.String())
	}
	if v := f.ClaimRequestsSeenBy; v != nil {
		// Unlike the filters above, this one only removes entries, so it
		// needs no index of its own: the entries are already one app
		// registration's or Team's.
		claimRequests := make([]string, len(ClaimRequestActions))
		for i, a := range ClaimRequestActions {
			claimRequests[i] = string(a)
		}
		add("(e.action <> ALL (@claim_request_actions::text[]) OR e.team_id = ANY (@viewer_teams::uuid[]) "+
			"OR e.actor_account_id = @viewer)", "claim_request_actions", claimRequests)
		args["viewer_teams"] = append([]uuid.UUID{}, v.Teams...)
		args["viewer"] = v.Account
		// A Transfer request is seen by both its Teams' members.
		transferRequests := make([]string, len(TransferRequestActions))
		for i, a := range TransferRequestActions {
			transferRequests[i] = string(a)
		}
		add("(e.action <> ALL (@transfer_request_actions::text[]) OR e.team_id = ANY (@viewer_teams::uuid[]) "+
			"OR e.other_team_id = ANY (@viewer_teams::uuid[]) OR e.actor_account_id = @viewer)", "transfer_request_actions", transferRequests)
	}
	if len(f.Without) > 0 {
		// It only removes entries too.
		without := make([]string, len(f.Without))
		for i, a := range f.Without {
			without[i] = string(a)
		}
		add("e.action <> ALL (@without_actions::text[])", "without_actions", without)
	}

	var actions []Action
	switch {
	case f.Action != "" && (f.Group == "" || GroupOf(f.Action) == f.Group):
		actions = []Action{f.Action}
	case f.Action != "":
		// An action outside the group: nothing matches.
		add("false", "", nil)
	case f.Group != "":
		actions = ActionsIn(f.Group)
	}
	pageIDs := func(more ...string) string {
		var conds []string
		for _, c := range more {
			if c != "" {
				conds = append(conds, c)
			}
		}
		return "SELECT e.id FROM audit_entries e\n    WHERE " + strings.Join(append(slices.Clip(where), conds...), "\n      AND ") +
			"\n    ORDER BY e.organization_id, e.id DESC\n    LIMIT @limit"
	}
	actionConds := []string{""}
	switch len(actions) {
	case 0:
	case 1:
		args["action"] = string(actions[0])
		actionConds = []string{"e.action = @action"}
	default:
		actionConds = make([]string, len(actions))
		for i, a := range actions {
			name := fmt.Sprintf("action_%d", i)
			args[name] = string(a)
			actionConds[i] = "e.action = @" + name
		}
	}
	var branches []string
	for _, t := range teamConds {
		for _, a := range actionConds {
			branches = append(branches, pageIDs(t, a))
		}
	}
	if len(branches) == 1 {
		return branches[0], args
	}
	for i, b := range branches {
		branches[i] = "(" + b + ")"
	}
	return "SELECT id FROM (\n    " + strings.Join(branches, "\n    UNION ALL\n    ") + "\n    ) branches\n    ORDER BY id DESC\n    LIMIT @limit", args
}

// ListOrganization returns a page of an Organization's audit log that f
// keeps, without what its reader may not see: the entries older than before
// (or the newest, if before is 0), through db, with the objects they name
// that the reader may open. A page's cursor works with the same filter for
// the next page.
func ListOrganization(ctx context.Context, db dbq.DBTX, orgID uuid.UUID, f Filter, before int64, size int32) (Page, error) {
	if err := f.validate(); err != nil {
		return Page{}, err
	}
	query, args := f.listSQL(orgID, before, size+1)
	rows, err := db.Query(ctx, query, args)
	if err != nil {
		return Page{}, fmt.Errorf("read the audit log: %w", err)
	}
	entries, err := pgx.CollectRows(rows, pgx.RowToStructByName[Row])
	if err != nil {
		return Page{}, fmt.Errorf("read the audit log: %w", err)
	}
	for i, e := range entries {
		keys := f.WithoutDetails[Action(e.Action)]
		if v := f.TeamDetailsSeenBy; v != nil && !seenByTeam(v, e.TeamID) && !seenByTeam(v, e.OtherTeamID) {
			keys = append(slices.Clip(keys), TeamDetails[Action(e.Action)]...)
		}
		if !f.AdminDetails {
			keys = append(slices.Clip(keys), AdminDetails[Action(e.Action)]...)
		}
		if len(keys) == 0 {
			continue
		}
		if entries[i].Details, err = withoutKeys(e.Details, keys); err != nil {
			return Page{}, fmt.Errorf("read audit entry %d: %w", e.ID, err)
		}
	}
	p := page(entries, size)
	if p.Objects, err = objectsOf(ctx, db, orgID, f.Reader, p.Entries, f.AdminDetails); err != nil {
		return Page{}, err
	}
	return p, nil
}

// seenByTeam reports whether team is one of v's Teams.
func seenByTeam(v *Viewer, team *uuid.UUID) bool {
	return team != nil && slices.Contains(v.Teams, *team)
}

// withoutKeys is the JSON object details without keys. A key such as
// "from.vaultUri" is one of an object's inside it, or of each object in a
// list inside it, such as "cleared.registeredVault".
func withoutKeys(details []byte, keys []string) ([]byte, error) {
	trimmed := bytes.TrimSpace(details)
	if len(trimmed) > 0 && trimmed[0] != '{' && trimmed[0] != '[' {
		// Not an object: there's nothing inside to leave out.
		return details, nil
	}
	var list []json.RawMessage
	if len(trimmed) > 0 && trimmed[0] == '[' {
		if err := json.Unmarshal(details, &list); err != nil {
			return nil, err
		}
		for i, x := range list {
			var err error
			if list[i], err = withoutKeys(x, keys); err != nil {
				return nil, err
			}
		}
		return json.Marshal(list)
	}
	var d map[string]json.RawMessage
	if err := json.Unmarshal(details, &d); err != nil {
		return nil, err
	}
	for _, k := range keys {
		outer, inner, nested := strings.Cut(k, ".")
		value, ok := d[outer]
		switch {
		case !ok:
		case !nested:
			delete(d, outer)
		default:
			var err error
			if d[outer], err = withoutKeys(value, []string{inner}); err != nil {
				return nil, err
			}
		}
	}
	return json.Marshal(d)
}

// ListPlatform returns a page of the platform audit log: the entries for
// PlatformActions.
func ListPlatform(ctx context.Context, q *dbq.Queries, before int64, size int32) (Page, error) {
	actions := make([]string, len(PlatformActions))
	for i, a := range PlatformActions {
		actions[i] = string(a)
	}
	rows, err := q.ListPlatformAuditEntries(ctx, dbq.ListPlatformAuditEntriesParams{
		Actions:  actions,
		Before:   cursor(before),
		PageSize: size + 1,
	})
	if err != nil {
		return Page{}, fmt.Errorf("read the platform audit log: %w", err)
	}
	return page(rows, size), nil
}

func cursor(before int64) int64 {
	if before <= 0 {
		return 1<<63 - 1
	}
	return before
}

// page trims the one extra row fetched to learn whether another page
// follows.
func page(rows []Row, size int32) Page {
	var p Page
	if len(rows) > int(size) {
		rows = rows[:size]
		p.Next = rows[len(rows)-1].ID
	}
	p.Entries = rows
	return p
}
