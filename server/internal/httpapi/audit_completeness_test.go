package httpapi_test

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// Audit completeness: every change that succeeds writes the audit entries
// it should, in the Organization it changed, naming the Account that made
// it, the role that Account acted in and the objects it changed, and
// nothing else (issue #42, and package audit's specs from issue #61). The
// requests come from the role matrix's builder (requestfor_test.go), sent
// as every persona the matrix allows.

// The matrix's Team owner creates the scene's Teams, so the matrix's
// Organization admin acts on them as an Organization admin, not their
// Team owner. asAdminOnNoTeam is an Organization admin on no Team, whose
// requests the sweep sends too wherever a rule gives it another role.
const asAdminOnNoTeam persona = "Organization admin on no Team"

// actingRule is the acting role an entry must record for a persona.
type actingRule func(p persona) audit.Role

// ownsTheTeam reports whether a persona is a Team owner of the scene's
// Teams: only the Team owner, who creates them (matrixOrg.freshTeam).
func ownsTheTeam(p persona) bool { return p == asTeamOwner }

func isAdmin(p persona) bool { return p == asAdmin || p == asAdminOnNoTeam }

var (
	// actsAsAdmin: changes only an Organization admin may make.
	actsAsAdmin actingRule = func(persona) audit.Role { return audit.RoleOrganizationAdmin }
	// actsAsMember: changes any member may make, recorded in the
	// Organization role the member holds (tenancy.Membership.MemberActor).
	actsAsMember actingRule = func(p persona) audit.Role {
		if isAdmin(p) {
			return audit.RoleOrganizationAdmin
		}
		return audit.RoleOrganizationMember
	}
	// actsAsTeamManager: changes that need a Team owner, recorded as Team
	// owner when the Account is one, and otherwise as the Organization
	// admin acting as one (tenancy.TeamAccess.ManagerActor).
	actsAsTeamManager actingRule = func(p persona) audit.Role {
		if ownsTheTeam(p) {
			return audit.RoleTeamOwner
		}
		return audit.RoleOrganizationAdmin
	}
	// actsAsTeamManagerOrMember: what a Team member may do too, recorded
	// as actsAsTeamManager for one who manages the Team, and otherwise as
	// the Team member (digest.Service.SendTeamDigest to self).
	actsAsTeamManagerOrMember actingRule = func(p persona) audit.Role {
		switch {
		case ownsTheTeam(p):
			return audit.RoleTeamOwner
		case isAdmin(p):
			return audit.RoleOrganizationAdmin
		}
		return audit.RoleTeamMember
	}
	// actsAsNoteEditor: notes record the Organization admin role first,
	// then the Team role (notes.authorizeEdit).
	actsAsNoteEditor actingRule = func(p persona) audit.Role {
		switch {
		case isAdmin(p):
			return audit.RoleOrganizationAdmin
		case p == asTeamOwner:
			return audit.RoleTeamOwner
		}
		return audit.RoleTeamMember
	}
	// actsAsClaimer: an Organization admin claims as one; a Team owner as
	// an Entra owner of the app registration (claims.Claim).
	actsAsClaimer actingRule = func(p persona) audit.Role {
		if isAdmin(p) {
			return audit.RoleOrganizationAdmin
		}
		return audit.RoleTeamOwner
	}
	// actsInTeamRole: a member's own choices on a Team they're on,
	// recorded in their Team role (optout.SetMine).
	actsInTeamRole actingRule = func(p persona) audit.Role {
		if ownsTheTeam(p) {
			return audit.RoleTeamOwner
		}
		return audit.RoleTeamMember
	}
	actsAsOperator actingRule = func(persona) audit.Role { return audit.RolePlatformOperator }
)

// auditRule is what a successful request for one roleMatrix row must add to
// the audit log.
type auditRule struct {
	// actions are the entries it writes, in order.
	actions []audit.Action
	role    actingRule
	// platform says the entries are platform-level: in no Organization,
	// or, for a new Organization, in that one.
	platform bool
	// none, if set, says why the request changes nothing the audit log
	// records in the role matrix's scene.
	none string
	// elsewhere are the entries it can write in a state the role matrix's
	// scene doesn't set up. Each is in auditedElsewhere, with the test that
	// covers it.
	elsewhere []audit.Action
}

func writes(role actingRule, actions ...audit.Action) auditRule {
	return auditRule{actions: actions, role: role}
}

func writesNothing(why string) auditRule { return auditRule{none: why} }

// canWrite is for a request that writes nothing in the role matrix's
// scene, but can write actions in a state the scene doesn't set up: why
// says when.
func canWrite(why string, actions ...audit.Action) auditRule {
	return auditRule{none: why, elsewhere: actions}
}

// auditRules maps every roleMatrix row of an unsafe method that some persona
// is allowed to its audit entries, and the GETs that are audited. TestAuditRulesCoverEveryChange fails
// when a row has no rule, or an action is written by no rule and isn't
// listed in auditedElsewhere.
var auditRules = map[string]auditRule{
	"PUT /api/v1/me/default-organization": writesNothing("a personal preference: which Organization opens first"),

	"DELETE /api/v1/orgs/{orgSlug}/members/{accountId}":                                      writes(actsAsAdmin, audit.MemberRemoved),
	"PUT /api/v1/orgs/{orgSlug}/members/{accountId}/role":                                    writes(actsAsAdmin, audit.MemberRoleChanged),
	"POST /api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer":                     writes(actsAsAdmin, audit.TeamOwnershipTransferred),
	"POST /api/v1/orgs/{orgSlug}/teams":                                                      writes(actsAsMember, audit.TeamCreated),
	"POST /api/v1/orgs/{orgSlug}/teams/{teamId}/delete":                                      writes(actsAsTeamManager, audit.TeamDeleted),
	"POST /api/v1/orgs/{orgSlug}/teams/{teamId}/members":                                     writes(actsAsTeamManager, audit.TeamMemberAdded),
	"DELETE /api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId} (another Team member)": writes(actsAsTeamManager, audit.TeamMemberRemoved),
	"PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}/role":                     writes(actsAsTeamManager, audit.TeamMemberRoleChanged),
	"PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/digest":                                       writes(actsAsTeamManager, audit.TeamDigestChanged),
	"PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults":                            writes(actsAsTeamManager, audit.TeamRotationDefaultsChanged),
	"POST /api/v1/orgs/{orgSlug}/teams/{teamId}/digest/send (to self)":                       writes(actsAsTeamManagerOrMember, audit.TeamDigestSent),
	"POST /api/v1/orgs/{orgSlug}/teams/{teamId}/digest/send (to its recipients)":             writes(actsAsTeamManager, audit.TeamDigestSent),
	// One entry for each group that changes.
	"PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/email/me (Team digest off)":     writes(actsInTeamRole, audit.TeamEmailOptOutChanged),
	"PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/email/me (Needs attention off)": writes(actsInTeamRole, audit.TeamEmailOptOutChanged),
	"POST /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses":               writes(actsAsTeamManager, audit.TeamExtraAddressAdded),
	"PATCH /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}":  writes(actsAsTeamManager, audit.TeamExtraAddressChanged),
	"DELETE /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}": writes(actsAsTeamManager, audit.TeamExtraAddressRemoved),

	"POST /api/v1/orgs/{orgSlug}/invitations":                       writes(actsAsAdmin, audit.InvitationSent),
	"POST /api/v1/orgs/{orgSlug}/invitations/{invitationId}/resend": writes(actsAsAdmin, audit.InvitationResent),
	"PUT /api/v1/orgs/{orgSlug}/invitations/{invitationId}/role":    writes(actsAsAdmin, audit.InvitationRoleChanged),
	"POST /api/v1/orgs/{orgSlug}/invitations/{invitationId}/revoke": writes(actsAsAdmin, audit.InvitationRevoked),
	"PUT /api/v1/orgs/{orgSlug}/defaults":                           writes(actsAsAdmin, audit.OrganizationDefaultsChanged),
	"PUT /api/v1/orgs/{orgSlug}/time-zone":                          writes(actsAsAdmin, audit.OrganizationTimeZoneChanged),
	"PUT /api/v1/orgs/{orgSlug}/orphan-handling":                    writes(actsAsAdmin, audit.OrphanHandlingChanged),
	// The one read that's audited: a download of the audit log (#148).
	"GET /api/v1/orgs/{orgSlug}/audit/export":                         writes(actsAsAdmin, audit.AuditLogExported),
	"PUT /api/v1/orgs/{orgSlug}/organization-digest":                  writes(actsAsMember, audit.OrganizationDigestChanged),
	"PUT /api/v1/orgs/{orgSlug}/organization-digest/extra/schedule":   writes(actsAsAdmin, audit.OrganizationDigestExtraScheduleChanged),
	"POST /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses": writes(actsAsAdmin, audit.OrganizationDigestExtraAddressAdded),
	"PATCH /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}": writes(actsAsAdmin,
		audit.OrganizationDigestExtraAddressChanged),
	"DELETE /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}": writes(actsAsAdmin,
		audit.OrganizationDigestExtraAddressRemoved),
	"PUT /api/v1/orgs/{orgSlug}/extra-address-settings":              writes(actsAsAdmin, audit.OrganizationExtraAddressSettingsChanged),
	"POST /api/v1/orgs/{orgSlug}/organization-admin-email/addresses": writes(actsAsAdmin, audit.OrganizationAdminExtraAddressAdded),
	"PUT /api/v1/orgs/{orgSlug}/organization-admin-email/me":         writes(actsAsAdmin, audit.OrganizationAdminEmailOptOutChanged),
	"PATCH /api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}": writes(actsAsAdmin,
		audit.OrganizationAdminExtraAddressChanged),
	"DELETE /api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}": writes(actsAsAdmin,
		audit.OrganizationAdminExtraAddressRemoved),
	"POST /api/v1/orgs/{orgSlug}/organization-digest/send (to self)": writes(actsAsMember, audit.OrganizationDigestSent),
	// Only an Organization admin sends it to everyone who receives it.
	"POST /api/v1/orgs/{orgSlug}/organization-digest/send (to its recipients)": writes(actsAsAdmin, audit.OrganizationDigestSent),
	"POST /api/v1/orgs/{orgSlug}/entra-tenants":                                writes(actsAsAdmin, audit.EntraTenantRegistered),
	"PATCH /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}":                    writes(actsAsAdmin, audit.EntraTenantUpdated),
	"DELETE /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}":                   writes(actsAsAdmin, audit.EntraTenantRemoved),
	"POST /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/test":                canWrite("tests the connection: it reads Entra and changes nothing, unless a tenant with list syncs gets delta queries again", audit.EntraTenantSwitchedToDeltaSync),
	"PUT /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/self-rotation":        writes(actsAsAdmin, audit.SelfRotationChanged),

	"PATCH /api/v1/orgs/{orgSlug}/key-vault-settings":                                         writes(actsAsAdmin, audit.KeyVaultSettingsUpdated),
	"POST /api/v1/orgs/{orgSlug}/key-vault-connections":                                       writes(actsAsAdmin, audit.KeyVaultConnectionCreated),
	"PATCH /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId} (a new name)":          writes(actsAsAdmin, audit.KeyVaultConnectionUpdated),
	"PATCH /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId} (a new client secret)": writes(actsAsAdmin, audit.KeyVaultConnectionRenewed),
	"DELETE /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}":                      writes(actsAsAdmin, audit.KeyVaultConnectionRemoved),
	"POST /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/test":                   writesNothing("gets a token and stores nothing"),
	"PUT /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/self-rotation":           writes(actsAsAdmin, audit.SelfRotationChanged),
	"POST /api/v1/orgs/{orgSlug}/key-vaults":                                                  writes(actsAsAdmin, audit.KeyVaultRegistered),
	"PATCH /api/v1/orgs/{orgSlug}/key-vaults/{vaultId} (a new name)":                          writes(actsAsAdmin, audit.KeyVaultUpdated),
	"PATCH /api/v1/orgs/{orgSlug}/key-vaults/{vaultId} (another connection)":                  writes(actsAsAdmin, audit.KeyVaultConnectionChanged),
	"PATCH /api/v1/orgs/{orgSlug}/key-vaults/{vaultId} (shared with a Team)":                  writes(actsAsAdmin, audit.KeyVaultShared),
	"DELETE /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}":                                      writes(actsAsAdmin, audit.KeyVaultRemoved),
	"POST /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/test":                                   writesNothing("tests the vault: it records only when, and what it found"),

	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/refresh": writesNothing(
		"re-reads one app registration from Entra into the mirror; the sync's own changes (drops, broken bindings) are audited as the system"),
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/note":                                     writes(actsAsNoteEditor, audit.NoteEdited),
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/note":     writes(actsAsNoteEditor, audit.NoteEdited),
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/note":                writes(actsAsNoteEditor, audit.NoteEdited),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim (Team owner is an Entra owner)":    writes(actsAsClaimer, audit.AppRegistrationClaimed),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim (Team owner isn't an Entra owner)": writes(actsAsClaimer, audit.AppRegistrationClaimed),

	// Membership requests (#109): any member asks, as their Organization
	// role; a Team owner, or an Organization admin as one, decides; the
	// requester cancels. Approving adds the requester to the Team first.
	"POST /api/v1/orgs/{orgSlug}/teams/{teamId}/membership-requests": writes(actsAsMember, audit.MembershipRequestSubmitted),
	"POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/approve (a member's)": writes(actsAsTeamManager,
		audit.TeamMemberAdded, audit.MembershipRequestApproved),
	"POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/approve (own, where the persona may ask)": writes(actsAsTeamManager,
		audit.TeamMemberAdded, audit.MembershipRequestApproved),
	"POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/deny (a member's)":                       writes(actsAsTeamManager, audit.MembershipRequestDenied),
	"POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/deny (own, where the persona may ask)":   writes(actsAsTeamManager, audit.MembershipRequestDenied),
	"POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/cancel (own, where the persona may ask)": writes(actsAsMember, audit.MembershipRequestCancelled),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/release":                                     writes(actsAsTeamManager, audit.AppRegistrationReleased),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer":                                    writes(actsAsTeamManager, audit.AppRegistrationTransferred),
	// A Transfer request's receiving Team's owners, or an Organization
	// admin as one, accept or decline it; accepting transfers it too. An
	// Organization admin cancels it as one of the giving Team's.
	"POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/accept": writes(actsAsTeamManager,
		audit.TransferRequestAccepted, audit.AppRegistrationTransferred),
	"POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/decline":                                             writes(actsAsTeamManager, audit.TransferRequestDeclined),
	"POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/cancel":                                              writes(actsAsTeamManager, audit.TransferRequestCancelled),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim-requests":                                      writes(actsAsTeamManager, audit.ClaimRequestSubmitted),
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption":                                            writes(actsAsTeamManager, audit.ExemptionSet),
	"DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption":                                         writes(actsAsTeamManager, audit.ExemptionRemoved),
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption":            writes(actsAsTeamManager, audit.ExemptionSet),
	"DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption":         writes(actsAsTeamManager, audit.ExemptionRemoved),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings (an unregistered vault)":                    writes(actsAsTeamManager, audit.BindingCreated),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings (a vault shared with the Team)":             writes(actsAsTeamManager, audit.BindingCreated),
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId} (a new Key Vault secret name)":   writes(actsAsTeamManager, audit.BindingUpdated),
	"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId} (a vault shared with the Team)":  writes(actsAsTeamManager, audit.BindingUpdated),
	"DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}":                              writes(actsAsTeamManager, audit.BindingDeleted),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate":                         writes(actsAsTeamManager, audit.RotationForced),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate (writing at once)":       writes(actsAsTeamManager, audit.RotationForced, audit.WriteNowRequested),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/write-now":                      writes(actsAsTeamManager, audit.WriteNowRequested),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/client-secrets/{keyId}/cleanup": writes(actsAsTeamManager, audit.CleanupForced),
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/repair":                         writes(actsAsTeamManager, audit.BindingRepaired),
	// It deletes as it answers, and audits each client secret, as the
	// person (#400, §10.9).
	"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/clean-up-expired": writes(actsAsTeamManager, audit.ExpiredCleanedUp),

	// Preparing a bulk action changes nothing; starting and stopping one are
	// audited, in the Organization role of whoever did it (§8.8). Each row's
	// own change is audited by the worker, as the person.
	"POST /api/v1/orgs/{orgSlug}/bulk-actions": writesNothing(
		"prepares a bulk action, storing its rows: nothing happens, and nothing is audited, until it starts"),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions (a Team's members)": writesNothing(
		"prepares a bulk Remove of a Team's members, storing its rows: nothing happens, and nothing is audited, until it starts"),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions (the member directory)": writesNothing(
		"prepares a bulk Remove from the Organization, storing its rows: nothing happens, and nothing is audited, until it starts"),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions (the Invitations)": writesNothing(
		"prepares a bulk Resend of Invitations, storing its rows: nothing happens, and nothing is audited, until it starts"),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions (a Team's bindings that differ)": writesNothing(
		"prepares a bulk update of Rotation bindings, storing its rows: nothing happens, and nothing is audited, until it starts"),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start (own)":                       writes(actsAsMember, audit.BulkActionStarted),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start (own Claim, for the Team)":   writes(actsAsMember, audit.BulkActionStarted),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start (own Request, for the Team)": writes(actsAsMember, audit.BulkActionStarted),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start (own Delete of a Team)":      writes(actsAsMember, audit.BulkActionStarted),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start (own update of a binding)":   writes(actsAsMember, audit.BulkActionStarted),
	"POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/stop (the Team owner's, running)":  writes(actsAsMember, audit.BulkActionStopped),

	// Approving claims the app registration for the request's Team.
	"POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/approve": writes(actsAsAdmin, audit.AppRegistrationClaimed, audit.ClaimRequestApproved),
	"POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/deny":    writes(actsAsAdmin, audit.ClaimRequestDenied),
	// Whoever submitted a claim request may cancel it, as a member, Team
	// owner or not.
	"POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/cancel (the Team owner's)": writes(actsAsMember, audit.ClaimRequestCancelled),

	// The scene's Organizations already have a Mail connection, so this
	// updates it; auditExtras creates one.
	"PUT /api/v1/orgs/{orgSlug}/mail-connection":               writes(actsAsAdmin, audit.MailConnectionUpdated),
	"PUT /api/v1/orgs/{orgSlug}/mail-connection/self-rotation": writes(actsAsAdmin, audit.SelfRotationChanged),
	"POST /api/v1/orgs/{orgSlug}/mail-connection/test":         writesNothing("sends one test email and records no delivery or setting"),

	"POST /api/v1/orgs/{orgSlug}/subscriptions":                          writes(actsAsMember, audit.SubscriptionCreated),
	"PUT /api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId} (own)":    writes(actsAsMember, audit.SubscriptionUpdated),
	"DELETE /api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId} (own)": writes(actsAsMember, audit.SubscriptionDeleted),
	"POST /api/v1/orgs/{orgSlug}/subscription-preview":                   writesNothing("previews which app registrations a rule matches, and saves nothing"),

	"POST /api/v1/platform/organizations":           {actions: []audit.Action{audit.OrganizationCreated}, role: actsAsOperator, platform: true},
	"POST /api/v1/platform/operators":               {actions: []audit.Action{audit.PlatformOperatorGranted}, role: actsAsOperator, platform: true},
	"DELETE /api/v1/platform/operators/{accountId}": {actions: []audit.Action{audit.PlatformOperatorRevoked}, role: actsAsOperator, platform: true},
}

// auditedElsewhere are the actions no request in auditRules writes: the
// worker's, those of flows the role matrix has no allowed request for, and
// those a canWrite rule names, which its request writes only in a state the
// role matrix's scene doesn't set up. TestEveryWorkerChangeIsAudited and
// auditExtras check the ones marked here; the rest name the test that
// asserts their entries.
var auditedElsewhere = map[audit.Action]string{
	// The role matrix's transfers are by someone who manages both Teams;
	// a Transfer request's sender can't manage the receiving Team.
	audit.TransferRequestSubmitted: "TestTransferRequest",
	audit.InvitationAccepted:       "auditExtras",
	// The role matrix sets each exemption afresh; changing one needs one.
	audit.ExemptionChanged: "TestExemptions",
	// The role matrix's bindings have no extra addresses.
	audit.BindingExtraAddressAdded: "TestBindingExtraAddressGuardrails",
	audit.InvitationDeclined:       "auditExtras",
	// It names the Team the vault was shared with, which its request doesn't.
	audit.KeyVaultUnshared:       "TestRegisteredVaultSharing",
	audit.MailConnectionCreated:  "auditExtras",
	audit.BindingRotated:         "TestEveryWorkerChangeIsAudited",
	audit.ClientSecretCleanedUp:  "TestEveryWorkerChangeIsAudited",
	audit.BindingBroken:          "TestEveryWorkerChangeIsAudited",
	audit.AppRegistrationDropped: "TestEveryWorkerChangeIsAudited",
	audit.ConnectionRotated:      "TestEveryWorkerChangeIsAudited",
	// The system's, when Graph refuses delta queries for an Entra tenant (#299).
	audit.EntraTenantSwitchedToListSync: "TestEveryWorkerChangeIsAudited",
	// Test the connection's, only for a tenant with list syncs, which the
	// sweep's tenants aren't.
	audit.EntraTenantSwitchedToDeltaSync: "TestTestConnectionRetriesDeltaQueries",
	audit.ConnectionCleanedUp:            "TestEntraConnectionSelfRotation",
	audit.RotationFailed:                 "TestEveryWorkerChangeIsAudited",
	audit.ConnectionRotationFailed:       "TestEveryWorkerChangeIsAudited",
	audit.PlatformOperatorConfigRevoked:  "signin.TestRevokeDelistedOperatorsKeepsGrants",
	audit.CleanupFailed:                  "TestCleanupRespectsLeasesAndFailures",
	// The worker's, as the system, once a bulk action has no rows left.
	audit.BulkActionFinished: "TestBulkCleanUpExpired",
	// Nothing writes it since Clean up expired became synchronous; older
	// entries keep it.
	audit.ExpiredCleanupUnconfirmed: "TestOldUnconfirmedEntriesStillRead",
	audit.BindingRecovered:          "TestFalseBrokenClearsItself",
	audit.BindingPaused:             "TestDeletedInEntraPausesBindings",
	audit.BindingResumed:            "TestDeletedInEntraPausesBindings",
	// Nothing writes AppRegistrationOverridesCleared since a Rotation binding
	// keeps its own values (ADR-0016); older entries keep it, as do
	// migration 00029's of the overrides a Lock had already overridden.
	audit.AppRegistrationOverridesCleared: "TestOldClearedOverridesNameTheirVault",
	audit.OrganizationOverridesCleared:    "TestMigrationClearsLockedOverrides",
	// An Organization Lock clears the Teams' own values of it too (#336).
	audit.TeamRotationDefaultsCleared: "TestOrganizationLockClearsTeamDefaults",
	// App registration defaults are gone (#336, slice 5): nothing writes
	// AppRegistrationDefaultChanged now, though older entries keep it, and
	// migration 00062 wrote the entries of their removal.
	audit.AppRegistrationDefaultChanged:              "TestAppRegistrationDefaultsMigration",
	audit.AppRegistrationDefaultRemoved:              "TestAppRegistrationDefaultsMigration",
	audit.OrganizationAppRegistrationDefaultsRemoved: "TestAppRegistrationDefaultsMigration",
	// The system's, when it finds an orphaned client secret (#95).
	audit.OrphanDeleted:   "TestSweepDeletesOrphans",
	audit.OrphanReported:  "TestSweepReportsOrphans",
	audit.OrphanAmbiguous: "TestSweepActsOnNoAmbiguousMatch",
	// The system's, when the overwrite-tag check refuses a rotation (#127).
	audit.RotationRefused: "TestRotationRefusesAnotherAppsKeyVaultSecret",
}

// auditBuilders replace the matrix's request where it would change nothing
// the second time it's sent, so every allowed persona's request is a real
// change.
var auditBuilders = map[string]requestBuilder{
	"PATCH /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}": func(tg target) opRequest {
		name := tg.o.unique(tg.o.name + " tenant renamed")
		return tg.at(http.MethodPatch, "/entra-tenants/"+tg.o.tenant.TenantID.String(), api.UpdateEntraTenantRequest{DisplayName: &name})
	},
	"PUT /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/self-rotation": func(tg target) opRequest {
		return tg.at(http.MethodPut, "/entra-tenants/"+tg.o.freshTenant().TenantId.String()+"/self-rotation", api.SetSelfRotationRequest{Enabled: false})
	},
	"PUT /api/v1/orgs/{orgSlug}/mail-connection/self-rotation": func(tg target) opRequest {
		return tg.at(http.MethodPut, "/mail-connection/self-rotation", api.SetSelfRotationRequest{Enabled: false})
	},
	"PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/digest": func(tg target) opRequest {
		tg.o.s.n++
		return tg.at(http.MethodPut, "/teams/"+tg.o.team.Id.String()+"/digest",
			api.SetTeamDigestRequest{Cadence: api.Daily, Time: fmt.Sprintf("06:%02d", tg.o.s.n%60), Weekday: api.Friday, MonthDay: 1})
	},
}

// auditEntry is one audit_entries row.
type auditEntry struct {
	id                                 int64
	org, actor, app, team, tenant      *uuid.UUID
	role, action, targetType, targetID string
	details                            []byte
}

func (e auditEntry) String() string {
	return fmt.Sprintf("#%d %s by %v as %s on %s %s (org %v, app %v, team %v, tenant %v) %s",
		e.id, e.action, e.actor, e.role, e.targetType, e.targetID, e.org, e.app, e.team, e.tenant, e.details)
}

func (h *harness) lastAuditID() int64 {
	h.t.Helper()
	var id int64
	if err := h.pool.QueryRow(h.t.Context(), `SELECT coalesce(max(id), 0) FROM audit_entries`).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// auditEntriesAfter returns the entries written after id, oldest first.
func (h *harness) auditEntriesAfter(id int64) []auditEntry {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT id, organization_id, actor_account_id, app_registration_id, team_id, entra_tenant_id,
		acting_role, action, target_type, target_id, details FROM audit_entries WHERE id > $1 ORDER BY id`, id)
	if err != nil {
		h.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (auditEntry, error) {
		var e auditEntry
		err := r.Scan(&e.id, &e.org, &e.actor, &e.app, &e.team, &e.tenant, &e.role, &e.action, &e.targetType, &e.targetID, &e.details)
		return e, err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

// auditCase is one request whose entries a sweep checks.
type auditCase struct {
	req opRequest
	res *response
	// org is the Organization the entries must be in; nil for none.
	org   *uuid.UUID
	actor *uuid.UUID
	role  audit.Role
	// known are IDs the entries may name besides those in the request and
	// response: the Organization's own Team and Entra tenant, say.
	known []uuid.UUID
}

// check returns what's wrong with the entries a request wrote.
func (c auditCase) check(entries []auditEntry, want []audit.Action) []string {
	var problems []string
	got := make([]audit.Action, len(entries))
	for i, e := range entries {
		got[i] = audit.Action(e.action)
	}
	if !slices.Equal(got, want) {
		problems = append(problems, fmt.Sprintf("wrote %v, want %v", got, want))
	}
	named := c.named()
	for _, e := range entries {
		switch {
		case !sameID(e.org, c.org):
			problems = append(problems, fmt.Sprintf("in Organization %v, want %v: %s", e.org, c.org, e))
		case !sameID(e.actor, c.actor):
			problems = append(problems, fmt.Sprintf("actor %v, want %v: %s", e.actor, c.actor, e))
		case e.role != string(c.role):
			problems = append(problems, fmt.Sprintf("acting role %s, want %s: %s", e.role, c.role, e))
		}
		// Every object it names is one the request named, made, or acted
		// on: never another Organization's.
		for name, id := range map[string]*uuid.UUID{"app registration": e.app, "Team": e.team, "Entra tenant": e.tenant} {
			if id != nil && !named[*id] {
				problems = append(problems, fmt.Sprintf("names %s %s, which the request didn't: %s", name, id, e))
			}
		}
		if id, err := uuid.Parse(e.targetID); err == nil && !named[id] {
			problems = append(problems, fmt.Sprintf("targets %s, which the request didn't name: %s", id, e))
		}
	}
	if len(entries) == 0 {
		return problems
	}
	// It names what the request acted on: the last ID in its path, or the
	// object it made.
	if ids := uuidPattern.FindAllString(c.req.path, -1); len(ids) > 0 {
		last := ids[len(ids)-1]
		found := false
		for _, e := range entries {
			for _, id := range []*uuid.UUID{e.app, e.team, e.tenant} {
				found = found || (id != nil && id.String() == last)
			}
			found = found || e.targetID == last || strings.Contains(string(e.details), last)
		}
		if !found {
			problems = append(problems, fmt.Sprintf("no entry names %s, which the request acted on: %v", last, entries))
		}
	}
	if c.res.StatusCode == http.StatusCreated {
		var made struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(c.res.Body, &made) == nil && made.ID != "" && entries[0].targetID != made.ID {
			problems = append(problems, fmt.Sprintf("targets %s, want the %s it made: %s", entries[0].targetID, made.ID, entries[0]))
		}
	}
	return problems
}

// named is every ID in the request, its response and the case's known IDs.
func (c auditCase) named() map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	raw, _ := json.Marshal(c.req.body)
	for _, s := range [][]byte{[]byte(c.req.path), raw, c.res.Body} {
		for _, m := range uuidPattern.FindAll(s, -1) {
			out[uuid.MustParse(string(m))] = true
		}
	}
	for _, id := range c.known {
		out[id] = true
	}
	// The actor's own Account: their Organization digest, say.
	if c.actor != nil {
		out[*c.actor] = true
	}
	if c.org != nil {
		out[*c.org] = true
	}
	return out
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// TestEveryChangeIsAudited sends every operation as every persona the role
// matrix allows, and checks each writes exactly the audit entries
// auditRules gives it: in the Organization it changed, by the persona's
// Account, in the role the persona acted in, naming only objects the
// request named or made. Reads write nothing. Then it checks every entry
// in the log, the setup's included, holds no secret and names only its
// own Organization's objects, and that the platform audit log shows only
// platform actions.
func TestEveryChangeIsAudited(t *testing.T) {
	parallel(t)
	s := newMatrixScene(t)
	h, o := s.h, s.alpha
	adminOnNoTeam := o.freshMember()
	wantStatus(t, h.setRole(o.admin, o.slug, adminOnNoTeam, api.RoleAdmin), http.StatusOK)
	s.as[asAdminOnNoTeam] = s.browserFor(adminOnNoTeam)

	for _, row := range roleMatrix {
		method, _, _ := strings.Cut(row.op, " ")
		rule, mapped := auditRules[row.name()]
		build := row.build
		if build == nil {
			build = requestBuilders[row.op]
		}
		if b, ok := auditBuilders[row.name()]; ok {
			build = b
		}
		senders := slices.Clone(personas)
		// The Organization admin on no Team acts on Team-scoped objects as
		// one; everywhere else it's the same as the matrix's.
		if row.expect[asAdmin] == allowed && rule.role != nil && rule.role(asAdminOnNoTeam) != rule.role(asAdmin) {
			senders = append(senders, asAdminOnNoTeam)
		}
		for _, p := range senders {
			builtAs := p
			if p == asAdminOnNoTeam {
				builtAs = asAdmin
			}
			if row.expect[builtAs] != allowed {
				continue
			}
			t.Run(row.name()+"/"+string(p), func(t *testing.T) {
				if method != http.MethodGet && !mapped {
					t.Skip("no audit rule: TestAuditRulesCoverEveryChange fails")
				}
				req := s.build(row.op, build, target{slug: o.slug, o: o, as: builtAs})
				last := h.lastAuditID()
				res := s.send(p, req)
				if res.StatusCode < 200 || res.StatusCode > 299 {
					t.Fatalf("%s %s as %s: %d, want 2xx\n%s", req.method, req.path, p, res.StatusCode, res.Body)
				}
				entries := h.auditEntriesAfter(last)
				// A GET writes nothing, unless its rule says what it audits.
				if (method == http.MethodGet && !mapped) || rule.none != "" {
					if len(entries) > 0 {
						t.Errorf("%s %s as %s wrote %v, want nothing", req.method, req.path, p, entries)
					}
					return
				}
				c := auditCase{
					req: req, res: res, org: &o.id, actor: &s.as[p].accountID, role: rule.role(p),
					known: []uuid.UUID{o.team.Id, o.tenant.TenantID, o.mail.TenantId},
				}
				if rule.platform {
					c.org = nil
					var made struct {
						ID *uuid.UUID `json:"id"`
					}
					if row.op == "POST /api/v1/platform/organizations" && json.Unmarshal(res.Body, &made) == nil {
						c.org = made.ID
					}
				}
				for _, problem := range c.check(entries, rule.actions) {
					t.Errorf("%s %s as %s: %s", req.method, req.path, p, problem)
				}
			})
		}
	}

	t.Run("extras", func(t *testing.T) { auditExtras(t, s) })
	t.Run("no secrets in details", func(t *testing.T) { checkAuditDetailsHoldNoSecrets(t, s) })
	t.Run("every entry names only its Organization's objects", func(t *testing.T) { checkAuditEntriesStayInTheirOrganization(t, h) })
	t.Run("the platform audit log shows only platform actions", func(t *testing.T) { checkPlatformAuditScope(t, s) })
}

// auditExtras checks the changes the role matrix allows no persona: an
// invitee answering their own Invitation, and a first Mail connection.
func auditExtras(t *testing.T, s *matrixScene) {
	h, o := s.h, s.alpha
	for _, answer := range []struct {
		verb   string
		action audit.Action
	}{{"accept", audit.InvitationAccepted}, {"decline", audit.InvitationDeclined}} {
		id := s.account("Invitee to "+answer.verb, uuid.New(), uuid.New())
		var upn string
		if err := h.pool.QueryRow(t.Context(), `SELECT upn FROM accounts WHERE id = $1`, id).Scan(&upn); err != nil {
			t.Fatal(err)
		}
		inv := h.invite(o.admin, o.slug, upn)
		b := s.browserFor(id)
		req := opRequest{method: http.MethodPost, path: "/api/v1/me/invitations/" + inv.Id.String() + "/" + answer.verb}
		last := h.lastAuditID()
		res := h.call(b, req.method, req.path, nil)
		if res.StatusCode < 200 || res.StatusCode > 299 {
			t.Fatalf("%s %s: %d, want 2xx\n%s", req.method, req.path, res.StatusCode, res.Body)
		}
		c := auditCase{req: req, res: res, org: &o.id, actor: &id, role: audit.RoleInvitee}
		for _, problem := range c.check(h.auditEntriesAfter(last), []audit.Action{answer.action}) {
			t.Errorf("%s an Invitation: %s", answer.verb, problem)
		}
	}

	// A first Mail connection, in a new Organization.
	avery := s.as[asOperator]
	org := h.createOrg(avery, "Tailspin Mail", "tailspin-mail")
	secret := "mail-client-secret-of-" + org.Slug
	body := api.SetMailConnectionRequest{TenantId: uuid.New(), ClientId: uuid.New(), SenderMailbox: "lookout@tailspin.example", ClientSecret: &secret}
	req := opRequest{method: http.MethodPut, path: "/api/v1/orgs/tailspin-mail/mail-connection", body: body}
	last := h.lastAuditID()
	res := h.call(avery, req.method, req.path, req.body)
	wantStatus(t, res, http.StatusOK)
	c := auditCase{req: req, res: res, org: &org.Id, actor: &avery.accountID, role: audit.RoleOrganizationAdmin}
	for _, problem := range c.check(h.auditEntriesAfter(last), []audit.Action{audit.MailConnectionCreated}) {
		t.Errorf("first Mail connection: %s", problem)
	}
}

// TestEveryWorkerChangeIsAudited runs the worker's changes, and checks each
// writes its entry as the system, with no Account, in the Organization it
// changed and naming the objects it changed.
func TestEveryWorkerChangeIsAudited(t *testing.T) {
	parallel(t)
	s := newMatrixScene(t)
	h, o := s.h, s.alpha
	system := func(t *testing.T, entries []auditEntry, want []audit.Action, app api.AppRegistration, team *uuid.UUID, target string) {
		t.Helper()
		var got []audit.Action
		for _, e := range entries {
			got = append(got, audit.Action(e.action))
			switch {
			case e.role != string(audit.RoleSystem) || e.actor != nil:
				t.Errorf("acted as %s, Account %v, want the system: %s", e.role, e.actor, e)
			case !sameID(e.org, &o.id):
				t.Errorf("in Organization %v, want %s: %s", e.org, o.id, e)
			case !sameID(e.app, &app.Id) || !sameID(e.tenant, &o.tenant.TenantID) || !sameID(e.team, team):
				t.Errorf("names app %v, tenant %v, Team %v; want %s, %s, %v: %s", e.app, e.tenant, e.team, app.Id, o.tenant.TenantID, team, e)
			case e.targetID != target:
				t.Errorf("targets %s, want %s: %s", e.targetID, target, e)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("wrote %v, want %v", got, want)
		}
	}

	t.Run("rotation and cleanup", func(t *testing.T) {
		app, b := o.freshBinding()
		last := h.lastAuditID()
		for id, err := range h.rotateAll() {
			if err != nil {
				t.Fatalf("rotate %s: %v", id, err)
			}
		}
		system(t, h.auditEntriesAfter(last), []audit.Action{audit.BindingRotated}, app, &o.team.Id, b.Id.String())

		b = o.bindingOf(app.Id, b.Id)
		wantStatus(t, h.call(o.admin, http.MethodPost, o.path(bindingPathOf(app, b)+"/client-secrets/"+b.SupersededClientSecrets[0].KeyId.String()+"/cleanup"),
			api.ForceCleanupRequest{ConfirmAppRegistrationName: app.DisplayName}), http.StatusAccepted)
		last = h.lastAuditID()
		h.cleanAll()
		system(t, h.auditEntriesAfter(last), []audit.Action{audit.ClientSecretCleanedUp}, app, &o.team.Id, b.Id.String())
	})

	t.Run("rotation failed", func(t *testing.T) {
		app, b := o.freshBinding()
		vault := strings.TrimSuffix(strings.TrimPrefix(b.VaultUri, "https://"), ".vault.azure.net/")
		h.keyVault.FailWrites(vault, azure.KeyVaultFailed)
		defer h.keyVault.FailWrites(vault, "")
		last := h.lastAuditID()
		if err := h.rotateAll()[b.Id]; err == nil {
			t.Fatal("the rotation succeeded, want it to fail on the Key Vault write")
		}
		system(t, h.auditEntriesAfter(last), []audit.Action{audit.RotationFailed}, app, &o.team.Id, b.Id.String())
	})

	t.Run("broken", func(t *testing.T) {
		last := h.lastAuditID()
		app, b := o.freshBrokenBinding()
		var broken []auditEntry
		for _, e := range h.auditEntriesAfter(last) {
			if e.role == string(audit.RoleSystem) {
				broken = append(broken, e)
			}
		}
		// Rotating it once before it broke is the system's too.
		system(t, broken, []audit.Action{audit.BindingRotated, audit.BindingBroken}, app, &o.team.Id, b.Id.String())
	})

	t.Run("dropped", func(t *testing.T) {
		app := o.freshApp()
		h.graph.RemoveApplication(o.tenant.TenantID, app.ObjectId)
		h.sync(o.tenant.TenantID)
		h.syncer.Now = func() time.Time { return time.Now().Add(31 * 24 * time.Hour) }
		defer func() { h.syncer.Now = time.Now }()
		last := h.lastAuditID()
		if n, err := h.syncer.DropDeleted(t.Context()); err != nil || n != 1 {
			t.Fatalf("DropDeleted = %d, %v; want 1", n, err)
		}
		system(t, h.auditEntriesAfter(last), []audit.Action{audit.AppRegistrationDropped}, app, nil, app.Id.String())
	})

	connection := func(t *testing.T, entries []auditEntry, want ...audit.Action) {
		t.Helper()
		var got []audit.Action
		for _, e := range entries {
			got = append(got, audit.Action(e.action))
			if e.role != string(audit.RoleSystem) || e.actor != nil || !sameID(e.org, &o.id) || !sameID(e.tenant, &o.tenant.TenantID) ||
				e.targetID != o.tenant.TenantID.String() {
				t.Errorf("want the system, in %s, on Entra tenant %s: %s", o.id, o.tenant.TenantID, e)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("wrote %v, want %v", got, want)
		}
	}
	t.Run("connection self-rotation", func(t *testing.T) {
		id := h.entraSelfRotationID(o.tenant.TenantID)
		last := h.lastAuditID()
		if _, err := h.selfRotate(id, true); err != nil {
			t.Fatalf("self-rotate: %v", err)
		}
		connection(t, h.auditEntriesAfter(last), audit.ConnectionRotated)

		h.graph.RejectNewClientSecrets(o.tenant.TenantID, true)
		defer h.graph.RejectNewClientSecrets(o.tenant.TenantID, false)
		last = h.lastAuditID()
		if _, err := h.selfRotate(id, true); err == nil {
			t.Fatal("the self-rotation succeeded, want it to fail")
		}
		connection(t, h.auditEntriesAfter(last), audit.ConnectionRotationFailed)
	})
	t.Run("Key Vault connection self-rotation", func(t *testing.T) {
		app := h.graph.AddApplication(o.tenant.TenantID, azure.FakeApp{DisplayName: "Audited writer"})
		_, creds := h.entraConnection(o.tenant.TenantID)
		created, err := h.graph.Tenant(creds).AddPassword(t.Context(), app.ObjectID, "first", time.Now().AddDate(0, 0, 90))
		if err != nil {
			t.Fatal(err)
		}
		req := o.keyVaultConnectionRequest()
		req.TenantId, req.ClientId, req.ClientSecret = o.tenant.TenantID, app.AppID, ptr(created.Value.Reveal())
		res := h.call(o.admin, http.MethodPost, o.path("/key-vault-connections"), req)
		wantStatus(t, res, http.StatusCreated)
		c := decode[api.KeyVaultConnection](t, res)
		h.sync(o.tenant.TenantID)
		id := h.keyVaultSelfRotationID(c.Id)
		for _, want := range []audit.Action{audit.ConnectionRotated, audit.ConnectionRotationFailed} {
			if want == audit.ConnectionRotationFailed {
				h.keyVault.RejectConnection(c.ClientId, azure.ProblemInvalidSecret)
			}
			last := h.lastAuditID()
			if _, err := h.selfRotate(id, true); (err != nil) != (want == audit.ConnectionRotationFailed) {
				t.Fatalf("self-rotate: %v", err)
			}
			entries := h.auditEntriesAfter(last)
			if len(entries) != 1 || audit.Action(entries[0].action) != want || entries[0].role != string(audit.RoleSystem) || entries[0].actor != nil ||
				!sameID(entries[0].org, &o.id) || !sameID(entries[0].tenant, &o.tenant.TenantID) || entries[0].targetID != c.Id.String() {
				t.Errorf("want only %s, by the system, in %s, on %s: %v", want, o.id, c.Id, entries)
			}
		}
	})
	// Last: the Entra tenant has list syncs from then on.
	t.Run("switched to list sync", func(t *testing.T) {
		h.graph.SetDeltaUnsupported(o.tenant.TenantID, true)
		// As an Entra tenant that never had delta queries has no delta link.
		h.exec(`UPDATE entra_tenants SET delta_link = NULL WHERE tenant_id = $1`, o.tenant.TenantID)
		last := h.lastAuditID()
		h.sync(o.tenant.TenantID)
		connection(t, h.auditEntriesAfter(last), audit.EntraTenantSwitchedToListSync)
	})
	checkAuditEntriesStayInTheirOrganization(t, h)
}

// checkAuditDetailIDsArePlaced checks that every key in any audit entry's
// details, at any depth, that ends in "Id" is either one whose object a
// page of the audit log resolves (audit.ObjectIDKeys) or one listed as not
// resolved (audit.NotObjectIDKeys), so a new ID is linked, or not, on
// purpose. Every harness runs it as the test that made it ends, over every
// entry that test wrote: so every action this package's tests write,
// those of auditedElsewhere and of the migrations among them. Of the
// actions only other packages' tests write, platform_operator.config_revoked
// (package signin) has no ID in its details.
func checkAuditDetailIDsArePlaced(t *testing.T, h *harness) {
	t.Helper()
	// It runs as a cleanup, once the test's own context is cancelled.
	rows, err := h.pool.Query(context.Background(), `SELECT action, details FROM audit_entries`)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Action  string
		Details []byte
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		t.Fatal(err)
	}
	unplaced := map[string][]string{}
	var walk func(action string, v any)
	walk = func(action string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				_, object := audit.ObjectIDKeys[k]
				_, other := audit.NotObjectIDKeys[k]
				if strings.HasSuffix(k, "Id") && !object && !other && !slices.Contains(unplaced[k], action) {
					unplaced[k] = append(unplaced[k], action)
				}
				walk(action, x)
			}
		case []any:
			for _, x := range v {
				walk(action, x)
			}
		}
	}
	for _, r := range all {
		var details any
		if err := json.Unmarshal(r.Details, &details); err != nil {
			t.Fatal(err)
		}
		walk(r.Action, details)
	}
	for k, actions := range unplaced {
		t.Errorf("details key %q, in %v, is in neither audit.ObjectIDKeys nor audit.NotObjectIDKeys: "+
			"add it to ObjectIDKeys if it holds the ID of an object with a page, else to NotObjectIDKeys with why", k, actions)
	}
}

// vaultActionsSeen are the actions that checkRegisteredVaultsAreTeamDetails
// has seen record a Rotation binding's Registered vault, in any test of this
// package's run, so checkEveryVaultTeamDetailSeen can tell which it checked.
var vaultActionsSeen sync.Map

// checkRegisteredVaultsAreTeamDetails checks that wherever an audit entry
// that an app registration's Activity can show records a Registered vault,
// by name or ID (registeredVault, registeredVaultId), at any depth,
// audit.TeamDetails leaves it out for those outside the Team (ADR-0013,
// #398): in the entry's details, a change's from and to, or each item of a
// list, such as the overrides a Lock cleared, which TeamDetails names as
// "cleared.key". Like checkAuditDetailIDsArePlaced, every harness runs it as
// the test that made it ends, over every entry that test wrote: so it
// covers what this package's tests write, and an action they write that
// records a vault without leaving it out fails here. Entries related to no
// app registration are left out of no one's: only its Activity reads them
// for those outside a Team (Filter.TeamDetailsSeenBy).
func checkRegisteredVaultsAreTeamDetails(t *testing.T, h *harness) {
	t.Helper()
	// It runs as a cleanup, once the test's own context is cancelled.
	rows, err := h.pool.Query(context.Background(),
		`SELECT action, details FROM audit_entries WHERE app_registration_id IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Action  string
		Details []byte
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		t.Fatal(err)
	}
	missing := map[string]bool{}
	var walk func(action, path string, v any)
	walk = func(action, path string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				key := k
				if path != "" {
					key = path + "." + k
				}
				if k == "registeredVault" || k == "registeredVaultId" {
					if slices.Contains(audit.TeamDetails[audit.Action(action)], key) {
						vaultActionsSeen.Store(audit.Action(action), true)
					} else {
						missing[action+" "+key] = true
					}
				}
				walk(action, key, x)
			}
		case []any:
			// withoutKeys reaches each item of a list by the list's own key.
			for _, x := range v {
				walk(action, path, x)
			}
		}
	}
	for _, r := range all {
		var details any
		if err := json.Unmarshal(r.Details, &details); err != nil {
			t.Fatal(err)
		}
		walk(r.Action, "", details)
	}
	vaultChecksRun.Add(1)
	for m := range missing {
		t.Errorf("%s records a Registered vault, which audit.TeamDetails doesn't leave out: "+
			"add it to TeamDetails for that action, so an app registration's later Team isn't told it", m)
	}
}

// checkBindingEntriesNameTeamAndVault checks that every audit entry that
// names a Rotation binding, by targeting it or by its bindingId, records
// what audit.BindingDetails gives it: its Registered vault, or nil for an
// unregistered vault (registeredVaultId, registeredVault), and its Team's
// name (team) wherever the entry relates to a Team. Like
// checkRegisteredVaultsAreTeamDetails, it runs as each harness's test ends,
// over every entry that test wrote, and checkEveryVaultTeamDetailSeen fails
// a full run in which a binding action was never written.
func checkBindingEntriesNameTeamAndVault(t *testing.T, h *harness) {
	t.Helper()
	// It runs as a cleanup, once the test's own context is cancelled.
	rows, err := h.pool.Query(context.Background(), `SELECT action, team_id IS NOT NULL, details FROM audit_entries
		WHERE target_type = 'rotation_binding' OR details ? 'bindingId'`)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Action  string
		HasTeam bool
		Details []byte
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		t.Fatal(err)
	}
	missing := map[string]bool{}
	for _, r := range all {
		var d map[string]any
		if err := json.Unmarshal(r.Details, &d); err != nil {
			t.Fatal(err)
		}
		want := []string{"registeredVaultId", "registeredVault"}
		if r.HasTeam {
			want = append(want, "team")
		}
		for _, k := range want {
			if _, ok := d[k]; !ok {
				missing[r.Action+" "+k] = true
			}
		}
	}
	for _, m := range slices.Sorted(maps.Keys(missing)) {
		t.Errorf("%s is missing from an entry that names a Rotation binding: build its details with audit.BindingDetails", m)
	}
}

// vaultChecksRun counts the harnesses whose entries
// checkRegisteredVaultsAreTeamDetails has checked, in this package's run.
var vaultChecksRun atomic.Int64

// checkEveryVaultTeamDetailSeen fails a whole run of this package's tests in
// which an action that audit.TeamDetails leaves a Registered vault out of
// was never seen recording one (checkRegisteredVaultsAreTeamDetails), so
// removing the test that writes it can't leave its protection unchecked.
//
// It says nothing unless every test ran: none did where no harness was ever
// checked, whatever flags did that, such as -list, which
// internal/testshard runs to split the package between CI's shards; and
// some only, with -run or -skip, as those shards and iterating do, or with
// -short, which a test may skip under. -count and -shuffle run every test
// still, so it checks those runs.
func checkEveryVaultTeamDetailSeen() error {
	if vaultChecksRun.Load() == 0 {
		return nil
	}
	for _, name := range []string{"test.list", "test.run", "test.skip"} {
		if f := flag.Lookup(name); f != nil && f.Value.String() != "" {
			return nil
		}
	}
	if f := flag.Lookup("test.short"); f != nil && f.Value.String() == "true" {
		return nil
	}
	var unseen []string
	for action, keys := range audit.TeamDetails {
		records := slices.ContainsFunc(keys, func(k string) bool {
			return strings.HasSuffix(k, "registeredVault") || strings.HasSuffix(k, "registeredVaultId")
		})
		if _, seen := vaultActionsSeen.Load(action); records && !seen {
			unseen = append(unseen, string(action))
		}
	}
	if len(unseen) > 0 {
		slices.Sort(unseen)
		return fmt.Errorf("no test of package httpapi writes %v recording a Registered vault, "+
			"so nothing checks that audit.TeamDetails leaves it out: write one in a test", unseen)
	}
	return nil
}

// TestAuditRulesCoverEveryChange fails when an operation that changes
// something has no audit rule, a rule names no roleMatrix row, or an
// action in package audit's specs is written by no rule and not listed in
// auditedElsewhere.
func TestAuditRulesCoverEveryChange(t *testing.T) {
	t.Parallel()
	rows := map[string]bool{}
	for _, row := range roleMatrix {
		rows[row.name()] = true
		method, _, _ := strings.Cut(row.op, " ")
		if method == http.MethodGet {
			continue
		}
		anyAllowed := false
		for _, p := range personas {
			anyAllowed = anyAllowed || row.expect[p] == allowed
		}
		rule, ok := auditRules[row.name()]
		switch {
		case anyAllowed && !ok:
			t.Errorf("%s changes something, but has no audit rule: add one to auditRules, or writesNothing with why", row.name())
		case ok && rule.none == "" && (len(rule.actions) == 0 || rule.role == nil):
			t.Errorf("%s's audit rule needs actions and an acting role, or writesNothing with why", row.name())
		}
	}
	written := map[audit.Action]bool{}
	// canWritten are the actions canWrite rules name, and the rule that names each.
	canWritten := map[audit.Action]string{}
	for name, rule := range auditRules {
		if !rows[name] {
			t.Errorf("auditRules has %s, which isn't a roleMatrix row", name)
		}
		for _, a := range rule.actions {
			written[a] = true
		}
		for _, a := range rule.elsewhere {
			canWritten[a] = name
		}
	}
	// One that another rule writes is checked there, by the role matrix, and
	// so isn't in auditedElsewhere.
	for a, name := range canWritten {
		if _, ok := auditedElsewhere[a]; !ok && !written[a] {
			t.Errorf("%s can write %s, which no audit rule writes and isn't in auditedElsewhere: add it there with the test that covers it", name, a)
		}
	}
	for name := range auditBuilders {
		if _, ok := auditRules[name]; !ok {
			t.Errorf("auditBuilders has %s, which has no audit rule", name)
		}
	}
	for _, g := range audit.Groups(true) {
		for _, a := range g.Actions {
			_, elsewhere := auditedElsewhere[a]
			switch {
			case written[a] && elsewhere:
				t.Errorf("%s is written by an audit rule, so drop it from auditedElsewhere", a)
			case !written[a] && !elsewhere:
				t.Errorf("no audit rule writes %s: add the request that does to auditRules, or say where it's tested in auditedElsewhere", a)
			}
		}
	}
	for a := range auditedElsewhere {
		if !audit.Known(a) {
			t.Errorf("auditedElsewhere has %s, which package audit doesn't list", a)
		}
	}
}

// checkAuditDetailsHoldNoSecrets scans every entry's details for the
// secret values the scene used or made, and for keys the log redactor
// treats as sensitive. Details must never hold secrets.
func checkAuditDetailsHoldNoSecrets(t *testing.T, s *matrixScene) {
	h := s.h
	// The scene's Entra connections' and Mail connections' client secrets
	// all hold one of these.
	markers := []string{h.masterKey, "connection-secret", "mail-client-secret"}
	for _, o := range []*matrixOrg{s.alpha, s.bravo} {
		markers = append(markers, o.tenant.ClientSecret)
	}
	for _, v := range h.keyVault.AllValues() {
		markers = append(markers, v.Reveal())
	}
	for _, b := range s.as {
		markers = append(markers, b.csrf)
		for _, c := range b.Jar.Cookies(mustURL(t, h.base)) {
			markers = append(markers, c.Value)
		}
	}
	rows, err := h.pool.Query(t.Context(), `SELECT id, action, details::text FROM audit_entries ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		ID      int64
		Action  string
		Details string
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 100 {
		t.Fatalf("only %d audit entries: the sweep should have written many more", len(all))
	}
	for _, r := range all {
		for _, m := range markers {
			if len(m) >= 8 && strings.Contains(r.Details, m) {
				t.Errorf("audit entry #%d (%s) holds a secret value in its details", r.ID, r.Action)
			}
		}
		var details any
		if err := json.Unmarshal([]byte(r.Details), &details); err != nil {
			t.Fatal(err)
		}
		for _, f := range jsonFields(details) {
			if !logging.IsSensitiveKey(f.key) {
				continue
			}
			if allowed, ok := sensitiveLookingDetails[f.key]; !ok || !allowed.ok(t, h, f.value) {
				t.Errorf("audit entry #%d (%s) has the sensitive key %q in its details: %s", r.ID, r.Action, f.key, r.Details)
			}
		}
	}
}

// sensitiveLookingDetails are details keys the log redactor would treat as
// secret, and the values they may hold instead.
var sensitiveLookingDetails = map[string]struct {
	why string
	ok  func(t *testing.T, h *harness, value any) bool
}{
	// Renaming it would leave the entries already written, which can't
	// change, under the old name, and the web app's labels read it.
	"clientSecret": {
		why: "a client secret's display name, as Entra shows it (bindings, notes, cleanup); " +
			`"replaced" in an Entra connection's changes; or a Subscription rule's {appRegistrationId, keyId}: never a value`,
		ok: func(t *testing.T, h *harness, value any) bool {
			switch v := value.(type) {
			case nil:
				return true
			case string:
				return v == "replaced" || h.count(`SELECT count(*) FROM client_secrets WHERE display_name = $1`, v) > 0
			case map[string]any:
				for k := range v {
					if k != "appRegistrationId" && k != "keyId" {
						return false
					}
				}
				return true
			}
			return false
		},
	},
}

type jsonField struct {
	key   string
	value any
}

// jsonFields returns every object field in v, at any depth.
func jsonFields(v any) []jsonField {
	var out []jsonField
	switch v := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(v)) {
			out = append(out, jsonField{k, v[k]})
			out = append(out, jsonFields(v[k])...)
		}
	case []any:
		for _, e := range v {
			out = append(out, jsonFields(e)...)
		}
	}
	return out
}

// checkAuditEntriesStayInTheirOrganization checks every entry in the log:
// only platform actions are in no Organization; the system acts with no
// Account; and the app registration, Team and Entra tenant an entry names
// belong to its own Organization.
func checkAuditEntriesStayInTheirOrganization(t *testing.T, h *harness) {
	platform := make([]string, len(audit.PlatformActions))
	for i, a := range audit.PlatformActions {
		platform[i] = string(a)
	}
	rows, err := h.pool.Query(t.Context(), `
		SELECT format('#%s %s: %s', e.id, e.action, p.problem)
		FROM audit_entries e
		CROSS JOIN LATERAL (VALUES
			(CASE WHEN e.organization_id IS NULL AND e.action <> ALL ($1::text[]) THEN 'an Organization action in no Organization' END),
			(CASE WHEN e.organization_id IS NULL AND e.action = 'organization.created' THEN 'an Organization created in no Organization' END),
			(CASE WHEN e.organization_id IS NOT NULL AND e.action = ANY ($1::text[]) AND e.action <> 'organization.created'
				THEN 'a platform action in an Organization' END),
			(CASE WHEN e.app_registration_id IS NOT NULL AND NOT EXISTS (
				SELECT 1 FROM app_registrations r WHERE r.id = e.app_registration_id AND r.organization_id = e.organization_id)
				AND NOT EXISTS (SELECT 1 FROM audit_entries d WHERE d.action = 'app_registration.dropped'
					AND d.organization_id = e.organization_id AND d.target_id = e.app_registration_id::text)
				THEN 'names another Organization''s app registration' END),
			(CASE WHEN e.team_id IS NOT NULL AND NOT EXISTS (
				SELECT 1 FROM audit_entries c WHERE c.action = 'team.created'
					AND c.organization_id = e.organization_id AND c.team_id = e.team_id)
				THEN 'names a Team its Organization never created' END),
			(CASE WHEN e.entra_tenant_id IS NOT NULL AND NOT EXISTS (
				SELECT 1 FROM audit_entries c WHERE c.action IN ('entra_tenant.registered', 'mail_connection.created', 'key_vault_connection.created')
					AND c.organization_id = e.organization_id AND c.entra_tenant_id = e.entra_tenant_id)
				AND NOT EXISTS (SELECT 1 FROM mail_connections m WHERE m.organization_id = e.organization_id AND m.tenant_id = e.entra_tenant_id)
				THEN 'names an Entra tenant its Organization never registered' END)
		) p(problem)
		WHERE p.problem IS NOT NULL
		ORDER BY e.id`, platform)
	if err != nil {
		t.Fatal(err)
	}
	problems, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Error(p)
	}
}

// checkPlatformAuditScope reads the whole platform audit log through the
// API: it holds every platform action's entry, and nothing else.
func checkPlatformAuditScope(t *testing.T, s *matrixScene) {
	h := s.h
	var got []string
	q := url.Values{"limit": {"100"}}
	for pages := 0; ; pages++ {
		if pages > 100 {
			t.Fatal("pagination doesn't end")
		}
		res := h.call(s.as[asOperator], http.MethodGet, "/api/v1/platform/audit?"+q.Encode(), nil)
		wantStatus(t, res, http.StatusOK)
		page := decode[api.AuditPage](t, res)
		for _, e := range page.Entries {
			got = append(got, e.Id)
			if !slices.Contains(audit.PlatformActions, audit.Action(e.Action)) {
				t.Errorf("the platform audit log shows %s, an Organization's action: %+v", e.Action, e)
			}
			if (e.OrganizationId == nil) == (e.Action == string(audit.OrganizationCreated)) {
				t.Errorf("the platform audit log shows %s in Organization %v", e.Action, e.OrganizationId)
			}
		}
		if page.NextCursor == nil {
			break
		}
		q.Set("cursor", *page.NextCursor)
	}
	platform := make([]string, len(audit.PlatformActions))
	for i, a := range audit.PlatformActions {
		platform[i] = string(a)
	}
	rows, err := h.pool.Query(t.Context(), `SELECT e.id::text FROM audit_entries e WHERE e.action = ANY ($1::text[]) ORDER BY e.id DESC`, platform)
	if err != nil {
		t.Fatal(err)
	}
	want, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(want) < 3 || !slices.Equal(got, want) {
		t.Errorf("the platform audit log shows entries %v, want %v", got, want)
	}
}
