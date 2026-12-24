package audit

import (
	"fmt"
	"slices"
)

// Group is a set of related actions that the audit log can be filtered by,
// such as everything about claims.
type Group string

// Action groups, in the order the filter lists them. Every action belongs to
// exactly one.
const (
	GroupOrganization      Group = "organization"
	GroupPlatformOperators Group = "platform_operators"
	GroupMembership        Group = "membership"
	GroupTeams             Group = "teams"
	// GroupMembershipRequests is Membership requests: people asking to
	// join Teams.
	GroupMembershipRequests Group = "membership_requests"
	GroupConnections        Group = "connections"
	// GroupKeyVaults is Registered vaults and who they're shared with, and
	// the setting for unregistered ones.
	GroupKeyVaults        Group = "key_vaults"
	GroupSettings         Group = "settings"
	GroupNotifications    Group = "notifications"
	GroupAppRegistrations Group = "app_registrations"
	GroupClaims           Group = "claims"
	GroupRotation         Group = "rotation"
	GroupCleanup          Group = "cleanup"
	// GroupBulkActions is bulk actions starting, stopping and finishing:
	// each object they change has its own entry, in its own group.
	GroupBulkActions Group = "bulk_actions"
	// GroupAuditLog is what's done with the audit log itself, such as
	// downloading it.
	GroupAuditLog Group = "audit_log"
)

// Relation is a related object that an entry for an action must name:
// Record refuses an entry that leaves out one its action requires.
type Relation uint8

// Relations. An action that doesn't require one may still name it, when the
// write knows it: a rotation names its Team when its app registration has
// one.
const (
	RelAppRegistration Relation = 1 << iota
	RelTeam
	RelEntraTenant
)

// relApp is an app registration, which always sits in one Entra tenant.
const relApp = RelAppRegistration | RelEntraTenant

// spec is what the audit log knows about an action.
type spec struct {
	action   Action
	group    Group
	requires Relation
}

// specs lists every action, in its group, with the related objects its
// entries must name. Adding an action means adding it here; a test checks
// that every Action constant in this package is listed.
var specs = []spec{
	{OrganizationCreated, GroupOrganization, 0},

	{PlatformOperatorGranted, GroupPlatformOperators, 0},
	{PlatformOperatorRevoked, GroupPlatformOperators, 0},
	{PlatformOperatorConfigRevoked, GroupPlatformOperators, 0},

	{MemberRoleChanged, GroupMembership, 0},
	// It names each Team the member left in details.teams, rather than
	// one Team.
	{MemberRemoved, GroupMembership, 0},
	{InvitationSent, GroupMembership, 0},
	{InvitationResent, GroupMembership, 0},
	{InvitationRoleChanged, GroupMembership, 0},
	{InvitationRevoked, GroupMembership, 0},
	{InvitationAccepted, GroupMembership, 0},
	{InvitationDeclined, GroupMembership, 0},
	{TeamMemberAdded, GroupMembership, RelTeam},
	{TeamMemberRoleChanged, GroupMembership, RelTeam},
	{TeamMemberRemoved, GroupMembership, RelTeam},
	{TeamOwnershipTransferred, GroupMembership, RelTeam},

	{TeamCreated, GroupTeams, RelTeam},
	{TeamDeleted, GroupTeams, RelTeam},

	// A Membership request is pending only while its Team exists, so every
	// decision names it too.
	{MembershipRequestSubmitted, GroupMembershipRequests, RelTeam},
	{MembershipRequestApproved, GroupMembershipRequests, RelTeam},
	{MembershipRequestDenied, GroupMembershipRequests, RelTeam},
	{MembershipRequestCancelled, GroupMembershipRequests, RelTeam},

	{EntraTenantRegistered, GroupConnections, RelEntraTenant},
	{EntraTenantUpdated, GroupConnections, RelEntraTenant},
	{EntraTenantRemoved, GroupConnections, RelEntraTenant},
	{EntraTenantSwitchedToListSync, GroupConnections, RelEntraTenant},
	{EntraTenantSwitchedToDeltaSync, GroupConnections, RelEntraTenant},
	// A Mail connection's Entra tenant is the one its app registration is
	// in, whether or not it's registered to the Organization.
	{MailConnectionCreated, GroupConnections, RelEntraTenant},
	{MailConnectionUpdated, GroupConnections, RelEntraTenant},
	{SelfRotationChanged, GroupConnections, RelEntraTenant},
	{ConnectionRotated, GroupConnections, RelEntraTenant},
	{ConnectionRotationFailed, GroupConnections, RelEntraTenant},
	{ConnectionCleanedUp, GroupConnections, RelEntraTenant},
	// A Key Vault connection's Entra tenant is the one it signs in to,
	// whether or not it's registered to the Organization.
	{KeyVaultConnectionCreated, GroupConnections, RelEntraTenant},
	{KeyVaultConnectionUpdated, GroupConnections, RelEntraTenant},
	{KeyVaultConnectionRenewed, GroupConnections, RelEntraTenant},
	{KeyVaultConnectionRemoved, GroupConnections, RelEntraTenant},

	{KeyVaultRegistered, GroupKeyVaults, RelEntraTenant},
	{KeyVaultUpdated, GroupKeyVaults, 0},
	{KeyVaultConnectionChanged, GroupKeyVaults, RelEntraTenant},
	// Sharing with one Team names it, so it's in its Activity; sharing
	// with All Teams names none.
	{KeyVaultShared, GroupKeyVaults, 0},
	{KeyVaultUnshared, GroupKeyVaults, 0},
	{KeyVaultRemoved, GroupKeyVaults, 0},
	{KeyVaultSettingsUpdated, GroupKeyVaults, 0},

	{OrganizationDefaultsChanged, GroupSettings, 0},
	{OrganizationOverridesCleared, GroupSettings, 0},
	{OrganizationAppRegistrationDefaultsRemoved, GroupSettings, 0},
	{OrganizationTimeZoneChanged, GroupSettings, 0},
	{OrphanHandlingChanged, GroupSettings, 0},

	// One from when Teams had Subscriptions may name its Team.
	{SubscriptionCreated, GroupNotifications, 0},
	{SubscriptionUpdated, GroupNotifications, 0},
	{SubscriptionDeleted, GroupNotifications, 0},
	{TeamDigestChanged, GroupNotifications, RelTeam},
	{OrganizationDigestChanged, GroupNotifications, 0},
	{TeamDigestSent, GroupNotifications, RelTeam},
	{OrganizationDigestSent, GroupNotifications, 0},
	{TeamEmailOptOutChanged, GroupNotifications, RelTeam},
	{TeamExtraAddressAdded, GroupNotifications, RelTeam},
	{TeamExtraAddressChanged, GroupNotifications, RelTeam},
	{TeamExtraAddressRemoved, GroupNotifications, RelTeam},
	{OrganizationDigestExtraAddressAdded, GroupNotifications, 0},
	{OrganizationDigestExtraAddressChanged, GroupNotifications, 0},
	{OrganizationDigestExtraAddressRemoved, GroupNotifications, 0},
	{OrganizationDigestExtraScheduleChanged, GroupNotifications, 0},
	{OrganizationAdminExtraAddressAdded, GroupNotifications, 0},
	{OrganizationAdminExtraAddressChanged, GroupNotifications, 0},
	{OrganizationAdminExtraAddressRemoved, GroupNotifications, 0},
	{OrganizationAdminEmailOptOutChanged, GroupNotifications, 0},
	{OrganizationExtraAddressSettingsChanged, GroupNotifications, 0},

	{AppRegistrationDropped, GroupAppRegistrations, relApp},
	{NoteEdited, GroupAppRegistrations, relApp},

	{AppRegistrationClaimed, GroupClaims, relApp | RelTeam},
	{AppRegistrationReleased, GroupClaims, relApp | RelTeam},
	{AppRegistrationTransferred, GroupClaims, relApp | RelTeam},
	// A claim request's Team may since have been deleted.
	{ClaimRequestSubmitted, GroupClaims, relApp | RelTeam},
	{ClaimRequestApproved, GroupClaims, relApp},
	{ClaimRequestDenied, GroupClaims, relApp},
	{ClaimRequestCancelled, GroupClaims, relApp},
	// A Transfer request's entries name both its Teams, recorded before
	// either is deleted.
	{TransferRequestSubmitted, GroupClaims, relApp | RelTeam},
	{TransferRequestAccepted, GroupClaims, relApp | RelTeam},
	{TransferRequestDeclined, GroupClaims, relApp | RelTeam},
	{TransferRequestCancelled, GroupClaims, relApp | RelTeam},
	{ExemptionSet, GroupClaims, relApp | RelTeam},
	{ExemptionChanged, GroupClaims, relApp | RelTeam},
	{ExemptionRemoved, GroupClaims, relApp | RelTeam},

	{BindingCreated, GroupRotation, relApp | RelTeam},
	{BindingUpdated, GroupRotation, relApp},
	{BindingDeleted, GroupRotation, relApp | RelTeam},
	{BindingExtraAddressAdded, GroupRotation, relApp | RelTeam},
	{RotationForced, GroupRotation, relApp},
	{WriteNowRequested, GroupRotation, relApp},
	{BindingRotated, GroupRotation, relApp},
	{RotationFailed, GroupRotation, relApp},
	{RotationRefused, GroupRotation, relApp},
	{BindingBroken, GroupRotation, relApp},
	{BindingRecovered, GroupRotation, relApp},
	{BindingRepaired, GroupRotation, relApp},
	{BindingPaused, GroupRotation, relApp},
	{BindingResumed, GroupRotation, relApp},
	{AppRegistrationDefaultChanged, GroupRotation, relApp},
	{AppRegistrationDefaultRemoved, GroupRotation, relApp},
	{AppRegistrationOverridesCleared, GroupRotation, relApp},
	{TeamRotationDefaultsChanged, GroupRotation, RelTeam},
	{TeamRotationDefaultsCleared, GroupRotation, RelTeam},

	{CleanupForced, GroupCleanup, relApp},
	{ClientSecretCleanedUp, GroupCleanup, relApp},
	{CleanupFailed, GroupCleanup, relApp},
	{OrphanDeleted, GroupCleanup, relApp},
	{OrphanReported, GroupCleanup, relApp},
	{OrphanAmbiguous, GroupCleanup, relApp},
	// Only on a claimed app registration: they name the Team that claimed
	// it as Lookout checked, which a change made while Lookout called Entra
	// may have released.
	{ExpiredCleanedUp, GroupCleanup, relApp},
	{ExpiredCleanupUnconfirmed, GroupCleanup, relApp},

	{BulkActionStarted, GroupBulkActions, 0},
	{BulkActionStopped, GroupBulkActions, 0},
	{BulkActionFinished, GroupBulkActions, 0},

	{AuditLogExported, GroupAuditLog, 0},
}

var specByAction = func() map[Action]spec {
	m := make(map[Action]spec, len(specs))
	for _, s := range specs {
		if _, dup := m[s.action]; dup {
			panic(fmt.Sprintf("audit: action %s is listed twice", s.action))
		}
		m[s.action] = s
	}
	return m
}()

// groupOrder is every group, in the order the filter lists them.
var groupOrder = []Group{
	GroupOrganization, GroupPlatformOperators, GroupMembership, GroupTeams, GroupMembershipRequests, GroupConnections, GroupKeyVaults, GroupSettings,
	GroupNotifications, GroupAppRegistrations, GroupClaims, GroupRotation, GroupCleanup, GroupBulkActions, GroupAuditLog,
}

// GroupActions is an action group and its actions.
type GroupActions struct {
	Group   Group
	Actions []Action
}

// Groups returns every action group with its actions, in order, for a
// filter to offer. platform says whether to include the groups whose
// actions only the platform audit log holds, with no Organization.
func Groups(platform bool) []GroupActions {
	out := make([]GroupActions, 0, len(groupOrder))
	for _, g := range groupOrder {
		if !platform && g == GroupPlatformOperators {
			continue
		}
		out = append(out, GroupActions{Group: g, Actions: ActionsIn(g)})
	}
	return out
}

// ActionsIn returns the actions in g, or none if g isn't a group.
func ActionsIn(g Group) []Action {
	var out []Action
	for _, s := range specs {
		if s.group == g {
			out = append(out, s.action)
		}
	}
	return out
}

// KnownGroup reports whether g is an action group.
func KnownGroup(g Group) bool { return slices.Contains(groupOrder, g) }

// Known reports whether a is an action the audit log records.
func Known(a Action) bool {
	_, ok := specByAction[a]
	return ok
}

// GroupOf returns a's group, or "" if a isn't known.
func GroupOf(a Action) Group { return specByAction[a].group }

// Requires returns the related objects that a's entries must name.
func Requires(a Action) Relation { return specByAction[a].requires }

// check reports what e leaves out that its action requires.
func (r Related) check(a Action) error {
	s, ok := specByAction[a]
	if !ok {
		return fmt.Errorf("audit %s: not a known action: list it, with its group and related objects, in package audit's specs", a)
	}
	for _, need := range []struct {
		rel  Relation
		set  bool
		name string
	}{
		{RelAppRegistration, r.AppRegistration != nil, "app registration"},
		{RelTeam, r.Team != nil, "Team"},
		{RelEntraTenant, r.EntraTenant != nil, "Entra tenant"},
	} {
		if s.requires&need.rel != 0 && !need.set {
			return fmt.Errorf("audit %s: the entry must name its %s in Entry.Related", a, need.name)
		}
	}
	return nil
}
