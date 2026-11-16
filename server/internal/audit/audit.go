// Package audit writes and reads the audit log: an append-only record of who
// did what, in which role, to what, and when.
//
// Postgres enforces the append-only part: a trigger on audit_entries rejects
// every UPDATE, DELETE and TRUNCATE. Write entries in the same transaction
// as the change they record, so one never lands without the other.
package audit

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"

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
	// defaults, in details.from and details.to.
	OrganizationDefaultsChanged Action = "organization_defaults.changed"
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

// Entry is one audit log entry.
type Entry struct {
	// Organization is nil for platform-level actions.
	Organization *uuid.UUID
	Actor        Actor
	Action       Action
	TargetType   string
	TargetID     string
	// Details must never hold secrets.
	Details map[string]any
}

// Record appends e to the audit log, through q, which is normally the
// transaction that makes the change e records.
func Record(ctx context.Context, q *dbq.Queries, e Entry) error {
	if (e.Actor.Role == RoleSystem) != (e.Actor.AccountID == nil) {
		return fmt.Errorf("audit %s: the system acts with no Account, and an Account never acts as the system", e.Action)
	}
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("audit %s: encode details: %w", e.Action, err)
	}
	err = q.InsertAuditEntry(ctx, dbq.InsertAuditEntryParams{
		OrganizationID: e.Organization,
		ActorAccountID: e.Actor.AccountID,
		ActingRole:     string(e.Actor.Role),
		Action:         string(e.Action),
		TargetType:     e.TargetType,
		TargetID:       e.TargetID,
		Details:        raw,
	})
	if err != nil {
		return fmt.Errorf("audit %s: %w", e.Action, err)
	}
	return nil
}

// DefaultPageSize and MaxPageSize bound a page of the audit log.
const (
	DefaultPageSize = 50
	MaxPageSize     = 100
)

// Page is one page of audit entries, newest first.
type Page struct {
	Entries []dbq.ListOrganizationAuditEntriesRow
	// Next is the cursor for the next, older page, or 0 on the last page.
	Next int64
}

// ListOrganization returns a page of an Organization's audit log: the
// entries older than before (or the newest, if before is 0).
func ListOrganization(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, before int64, size int32) (Page, error) {
	rows, err := q.ListOrganizationAuditEntries(ctx, dbq.ListOrganizationAuditEntriesParams{
		OrganizationID: orgID,
		Before:         cursor(before),
		PageSize:       size + 1,
	})
	if err != nil {
		return Page{}, fmt.Errorf("read the audit log: %w", err)
	}
	return page(rows, size), nil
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
	entries := make([]dbq.ListOrganizationAuditEntriesRow, len(rows))
	for i, r := range rows {
		entries[i] = dbq.ListOrganizationAuditEntriesRow(r)
	}
	return page(entries, size), nil
}

func cursor(before int64) int64 {
	if before <= 0 {
		return 1<<63 - 1
	}
	return before
}

// page trims the one extra row fetched to learn whether another page
// follows.
func page(rows []dbq.ListOrganizationAuditEntriesRow, size int32) Page {
	var p Page
	if len(rows) > int(size) {
		rows = rows[:size]
		p.Next = rows[len(rows)-1].ID
	}
	p.Entries = rows
	return p
}
