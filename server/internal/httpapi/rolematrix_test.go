package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
)

// outcome is what a persona must get from an operation: any 2xx when it's
// allowed, or the status and error code of the refusal.
type outcome struct {
	status int
	code   string
	// gap, if set, marks an outcome the code doesn't give yet: a known
	// authorization gap, with the issue that tracks it. The cell is
	// skipped while the gap reproduces, and fails once it doesn't, so the
	// marker comes out with the fix.
	gap string
	// refreshesFirst marks a refusal that comes after refreshing the app
	// registration from Entra, as the documented check does: a claim reads
	// the Entra owners live, within the refresh budgets. The refusal may
	// change that bookkeeping (refreshBookkeeping), and nothing else.
	refreshesFirst bool
}

// refreshBookkeeping matches what refreshing an app registration from
// Entra writes: the refresh budgets, and when the mirror was refreshed.
var refreshBookkeeping = regexp.MustCompile(`"refreshBudgets": (\[[^\]]*\]|null)|"(refreshed_at|last_synced_at)": ("[^"]*"|null)`)

var (
	allowed          = outcome{}
	unauthorized     = outcome{status: http.StatusUnauthorized, code: "unauthorized"}
	orgNotFound      = outcome{status: http.StatusNotFound, code: "organization_not_found"}
	adminRequired    = outcome{status: http.StatusForbidden, code: "organization_admin_required"}
	forbidden        = outcome{status: http.StatusForbidden, code: "forbidden"}
	operatorRequired = outcome{status: http.StatusForbidden, code: "platform_operator_required"}
	notFound         = outcome{status: http.StatusNotFound, code: "not_found"}
)

func (o outcome) String() string {
	if o.status == 0 {
		return "2xx"
	}
	return fmt.Sprintf("%d %s", o.status, o.code)
}

// expect is the outcome for each persona.
type expect map[persona]outcome

// with returns a copy of e with p's outcome replaced.
func (e expect) with(p persona, o outcome) expect {
	out := maps.Clone(e)
	out[p] = o
	return out
}

// inOrg is the expectation for an operation under /api/v1/orgs/{orgSlug},
// given what each role in the Organization gets. Signed out, it's 401;
// for a non-member, the Platform operator included, the Organization
// doesn't exist; the member of two Organizations is a plain member of
// this one, whatever they are in the other; and the owner of another Team
// is on none of the Teams the requests name, so gets what a plain member
// gets, unless a row says otherwise with expect.with.
func inOrg(member, teamMember, teamOwner, admin outcome) expect {
	return expect{
		asSignedOut: unauthorized, asNonMember: orgNotFound, asOperator: orgNotFound,
		asMember: member, asDual: member, asOtherOwner: member,
		asTeamMember: teamMember, asTeamOwner: teamOwner, asAdmin: admin,
	}
}

var (
	anyMember   = inOrg(allowed, allowed, allowed, allowed)
	adminOnly   = inOrg(adminRequired, adminRequired, adminRequired, allowed)
	teamOwners  = inOrg(forbidden, forbidden, allowed, allowed)
	teamMembers = inOrg(forbidden, allowed, allowed, allowed)
	// anyAccount is every signed-in Account.
	anyAccount = expect{
		asSignedOut: unauthorized, asNonMember: allowed, asOperator: allowed,
		asMember: allowed, asDual: allowed, asOtherOwner: allowed, asTeamMember: allowed, asTeamOwner: allowed, asAdmin: allowed,
	}
	operatorsOnly = expect{
		asSignedOut: unauthorized, asNonMember: operatorRequired, asOperator: allowed,
		asMember: operatorRequired, asDual: operatorRequired, asOtherOwner: operatorRequired,
		asTeamMember: operatorRequired, asTeamOwner: operatorRequired, asAdmin: operatorRequired,
	}
)

// matrixRow is one operation's expectations. An operation with more than
// one row names each request with variant and builds it with build;
// otherwise the row sends requestBuilders[op].
type matrixRow struct {
	op      string
	variant string
	build   requestBuilder
	expect  expect
}

func (r matrixRow) name() string {
	if r.variant == "" {
		return r.op
	}
	return r.op + " (" + r.variant + ")"
}

// roleMatrix is who may do what: every operation in openapi.yaml, but the
// sign-in flow, and what each persona gets from it, sent to the
// Organization under test with that Organization's objects.
//
// The authorization layer (authz.go) refuses non-members and, on routes
// not open to members, plain members; packages tenancy, notes, claims,
// bindings, subscriptions and digest then decide by Team role. Adding an
// operation to openapi.yaml fails TestRoleMatrixCoversEveryOperation until
// it has a row here and a request in requestBuilders.
var roleMatrix = []matrixRow{
	{op: "GET /api/v1/meta", expect: anyAccount.with(asSignedOut, allowed)},

	{op: "GET /api/v1/me", expect: anyAccount},
	{op: "PUT /api/v1/me/default-organization", expect: anyAccount.with(asNonMember, notFound).with(asOperator, notFound)},
	{op: "GET /api/v1/me/invitations", expect: anyAccount},
	{op: "GET /api/v1/me/teams", expect: anyAccount},
	// Nobody may answer an Invitation to someone else.
	{op: "POST /api/v1/me/invitations/{invitationId}/accept", variant: "someone else's", expect: everyAccountGets(notFound)},
	{op: "POST /api/v1/me/invitations/{invitationId}/decline", variant: "someone else's", expect: everyAccountGets(notFound)},

	{op: "GET /api/v1/orgs/{orgSlug}", expect: anyMember},
	// The member directory is for Organization admins (ADR-0012); every
	// member may search for someone by name, which says only who they are,
	// rate-limited unless they're an admin.
	{op: "GET /api/v1/orgs/{orgSlug}/members", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/members/{accountId}", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/member-search", expect: anyMember},
	{op: "DELETE /api/v1/orgs/{orgSlug}/members/{accountId}", expect: adminOnly},
	{op: "PUT /api/v1/orgs/{orgSlug}/members/{accountId}/role", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/members/{accountId}/ownership-transfer", expect: adminOnly},

	{op: "GET /api/v1/orgs/{orgSlug}/teams", expect: anyMember},
	{op: "POST /api/v1/orgs/{orgSlug}/teams", expect: anyMember},
	{op: "GET /api/v1/orgs/{orgSlug}/teams/{teamId}", expect: anyMember},
	{op: "POST /api/v1/orgs/{orgSlug}/teams/{teamId}/delete", expect: teamOwners},
	// A Team's roster is for its Team members and Organization admins.
	{op: "GET /api/v1/orgs/{orgSlug}/teams/{teamId}/members", expect: inOrg(teamMemberRequired, allowed, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/teams/{teamId}/members", expect: teamOwners},
	{op: "DELETE /api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}", variant: "another Team member", expect: teamOwners},
	{op: "PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/members/{accountId}/role", expect: teamOwners},
	// A Team's Activity is for its Team members and Organization admins.
	{op: "GET /api/v1/orgs/{orgSlug}/teams/{teamId}/activity", expect: inOrg(activityNotFound, allowed, allowed, allowed)},
	{op: "GET /api/v1/orgs/{orgSlug}/teams/{teamId}/digest", expect: anyMember},
	{op: "PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/digest", expect: teamOwners},
	// Sending the Team digest now to its recipients is for those who
	// manage it (#177); to the sender alone, for its Team members too.
	{op: "POST /api/v1/orgs/{orgSlug}/teams/{teamId}/digest/send", variant: "to self", expect: teamMembers},
	{op: "POST /api/v1/orgs/{orgSlug}/teams/{teamId}/digest/send", variant: "to its recipients", build: sendTeamDigestTo(api.Recipients),
		expect: teamOwners},
	// Opt-outs. Each member lists their own Teams' email; who gets a
	// Team's email is for its Team members and Organization admins, and
	// only Team owners and Organization admins see each member's choices
	// (TestTeamEmailChoicesAreForManagers). Only a Team's own members
	// choose, each for themselves, and a Team owner can't turn Needs
	// attention off.
	{op: "GET /api/v1/orgs/{orgSlug}/team-email", expect: anyMember},
	{op: "GET /api/v1/orgs/{orgSlug}/teams/{teamId}/email", expect: inOrg(teamMemberRequired, allowed, allowed, allowed)},
	// The Registered vaults shared with a Team, without their connections,
	// are for its Team members and Organization admins (ADR-0013).
	{op: "GET /api/v1/orgs/{orgSlug}/teams/{teamId}/key-vaults", expect: inOrg(teamMemberRequired, allowed, allowed, allowed)},
	// A Team's defaults: its Team members read them, and its Team owners
	// and Organization admins change them (#336, D7).
	{op: "GET /api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults", expect: inOrg(teamMemberRequired, allowed, allowed, allowed)},
	{op: "PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/rotation-defaults", expect: teamOwners},
	// What a Team Lock would clear, for those who may Lock (#336, slice 3).
	{op: "PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/email/me", variant: "Team digest off", expect: inOrg(notTeamMember, allowed, allowed, notTeamMember)},
	{op: "PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/email/me", variant: "Needs attention off",
		build:  setMyTeamEmail(api.TeamEmailReceives{Digest: true, Routine: true, Attention: false}),
		expect: inOrg(notTeamMember, allowed, allowed, notTeamMember)},
	// A Team's extra addresses: only its Team owners and Organization
	// admins add, switch and remove them, and only they see them
	// (TestTeamExtraAddressesAreForManagers).
	{op: "POST /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses", expect: teamOwners},
	{op: "PATCH /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}", expect: teamOwners},
	{op: "DELETE /api/v1/orgs/{orgSlug}/teams/{teamId}/email/addresses/{addressId}", expect: teamOwners},

	{op: "GET /api/v1/orgs/{orgSlug}/invitations", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/invitations", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/invitations/{invitationId}/resend", expect: adminOnly},
	{op: "PUT /api/v1/orgs/{orgSlug}/invitations/{invitationId}/role", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/invitations/{invitationId}/revoke", expect: adminOnly},

	{op: "GET /api/v1/orgs/{orgSlug}/audit", expect: adminOnly},
	// The audit log export is the whole audit log, so for admins alone too.
	{op: "GET /api/v1/orgs/{orgSlug}/audit/export", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/audit/actions", expect: anyMember},
	{op: "GET /api/v1/orgs/{orgSlug}/defaults", expect: anyMember},
	{op: "PUT /api/v1/orgs/{orgSlug}/defaults", expect: adminOnly},
	// Which overrides a Lock would clear: Organization admins only (#131).
	{op: "GET /api/v1/orgs/{orgSlug}/defaults/overrides", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/time-zone", expect: anyMember},
	{op: "PUT /api/v1/orgs/{orgSlug}/time-zone", expect: adminOnly},
	// Any member reads the Orphan handling; only admins change it (#95).
	{op: "GET /api/v1/orgs/{orgSlug}/orphan-handling", expect: anyMember},
	{op: "PUT /api/v1/orgs/{orgSlug}/orphan-handling", expect: adminOnly},
	// Each member's own.
	{op: "GET /api/v1/orgs/{orgSlug}/organization-digest", expect: anyMember},
	{op: "PUT /api/v1/orgs/{orgSlug}/organization-digest", expect: anyMember},
	// Any member sends the Organization digest now to themselves; only
	// Organization admins to everyone who receives it (#177).
	{op: "POST /api/v1/orgs/{orgSlug}/organization-digest/send", variant: "to self", expect: anyMember},
	{op: "POST /api/v1/orgs/{orgSlug}/organization-digest/send", variant: "to its recipients",
		build:  orgStatic(http.MethodPost, "/organization-digest/send", func(*matrixOrg) any { return api.SendDigestRequest{To: api.Recipients} }),
		expect: inOrg(forbidden, forbidden, forbidden, allowed)},
	// The Organization digest's extra addresses and their schedule: only
	// Organization admins see or change them
	// (TestOrganizationDigestExtraAddressesAreForAdmins).
	{op: "GET /api/v1/orgs/{orgSlug}/organization-digest/extra", expect: adminOnly},
	{op: "PUT /api/v1/orgs/{orgSlug}/organization-digest/extra/schedule", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses", expect: adminOnly},
	{op: "PATCH /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}", expect: adminOnly},
	{op: "DELETE /api/v1/orgs/{orgSlug}/organization-digest/extra/addresses/{addressId}", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/organization-admin-email", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/organization-admin-email/choices", expect: adminOnly},
	// An Organization admin's own Opt-outs: nobody else has any.
	{op: "GET /api/v1/orgs/{orgSlug}/organization-admin-email/me", expect: adminOnly},
	{op: "PUT /api/v1/orgs/{orgSlug}/organization-admin-email/me", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/organization-admin-email/addresses", expect: adminOnly},
	{op: "PATCH /api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}", expect: adminOnly},
	{op: "DELETE /api/v1/orgs/{orgSlug}/organization-admin-email/addresses/{addressId}", expect: adminOnly},
	// The Allowed domains and the Notification contact: only Organization
	// admins see or change them (TestExtraAddressSettingsAreForAdmins).
	{op: "GET /api/v1/orgs/{orgSlug}/extra-address-settings", expect: adminOnly},
	{op: "PUT /api/v1/orgs/{orgSlug}/extra-address-settings", expect: adminOnly},

	{op: "GET /api/v1/orgs/{orgSlug}/entra-tenants", expect: anyMember},
	{op: "POST /api/v1/orgs/{orgSlug}/entra-tenants", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", expect: anyMember},
	{op: "PATCH /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", expect: adminOnly},
	{op: "DELETE /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/test", expect: adminOnly},
	{op: "PUT /api/v1/orgs/{orgSlug}/entra-tenants/{tenantId}/self-rotation", expect: adminOnly},

	// Registered vaults, and their connections, are for Organization admins
	// alone (ADR-0013).
	{op: "GET /api/v1/orgs/{orgSlug}/key-vault-settings", expect: adminOnly},
	{op: "PATCH /api/v1/orgs/{orgSlug}/key-vault-settings", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/unregistered-vaults", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/key-vault-connections", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/key-vault-connections", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", expect: adminOnly},
	{op: "PATCH /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", variant: "a new name", expect: adminOnly},
	{op: "PATCH /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", variant: "a new client secret", expect: adminOnly,
		build: patchKeyVaultConnection(api.UpdateKeyVaultConnectionRequest{ClientSecret: new("another-secret")})},
	{op: "DELETE /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/test", expect: adminOnly},
	{op: "PUT /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/self-rotation", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/key-vaults", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/key-vaults", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/bindings", expect: adminOnly},
	{op: "PATCH /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", variant: "a new name", expect: adminOnly},
	{op: "PATCH /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", variant: "another connection", expect: adminOnly,
		build: patchVault(func(o *matrixOrg) api.UpdateRegisteredVaultRequest {
			return api.UpdateRegisteredVaultRequest{Connection: entraRef(o.freshTenant().TenantId)}
		})},
	{op: "PATCH /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", variant: "shared with a Team", expect: adminOnly,
		build: patchVault(func(o *matrixOrg) api.UpdateRegisteredVaultRequest {
			return api.UpdateRegisteredVaultRequest{Sharing: &api.SetRegisteredVaultSharing{TeamIds: &[]uuid.UUID{o.team.Id}}}
		})},
	{op: "DELETE /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/test", expect: adminOnly},

	{op: "GET /api/v1/orgs/{orgSlug}/app-registrations", expect: anyMember},
	{op: "GET /api/v1/orgs/{orgSlug}/app-registration-summary", expect: anyMember},
	{op: "GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}", expect: anyMember},
	// An app registration's Activity follows the claim: the claiming
	// Team's members and Organization admins.
	{op: "GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/activity", expect: inOrg(activityNotFound, allowed, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/refresh", expect: anyMember},
	// Notes on the Team's app registrations, their client secrets and
	// their Rotation bindings.
	{op: "PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/note", expect: teamMembers},
	{op: "PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/note", expect: teamMembers},
	{op: "PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/note", expect: teamMembers},
	// The Team owner is an Entra owner of the app registration, so claims
	// it directly.
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim", variant: "Team owner is an Entra owner", expect: teamOwners},
	// A Team owner who isn't an Entra owner must ask instead; an
	// Organization admin needn't be one.
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim", variant: "Team owner isn't an Entra owner",
		build: func(tg target) opRequest {
			return tg.at(http.MethodPost, appPathOf(tg.o.freshAppOwnedBy(nil))+"/claim", api.ClaimAppRegistrationRequest{TeamId: tg.o.team.Id})
		},
		expect: inOrg(forbidden, forbidden, notEntraOwner, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/release", expect: teamOwners},
	// A transfer to another Team the Team owner owns: it needs both Teams'
	// Team owner, or an Organization admin.
	{op: "GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer-preview", expect: teamOwners},
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer", expect: teamOwners},
	// A Transfer request from another Team's owner to the Team (#408):
	// its Team owners and Organization admins accept or decline it, and
	// its Team members see it but can't; to anyone on neither Team it
	// doesn't exist. Its sender, the other Team's owners and Organization
	// admins cancel it: not the receiving Team.
	{op: "GET /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/preview",
		expect: inOrg(transferRequestNotFound, forbidden, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/accept",
		expect: inOrg(transferRequestNotFound, forbidden, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/decline",
		expect: inOrg(transferRequestNotFound, forbidden, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/cancel",
		expect: inOrg(transferRequestNotFound, forbidden, forbidden, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim-requests", expect: teamOwners},
	// Exemptions, set and removed by the claiming Team's owners (D4).
	{op: "PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption", expect: teamOwners},
	{op: "DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/exemption", expect: teamOwners},
	{op: "PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption", expect: teamOwners},
	{op: "DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/{clientSecretId}/exemption", expect: teamOwners},
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings", variant: "an unregistered vault", expect: teamOwners},
	// A Registered vault must be shared with the Team: Organization admins
	// have no way round it (ADR-0013).
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings", variant: "a vault shared with the Team",
		build: createBindingOn(true), expect: teamOwners},
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings", variant: "a vault not shared with the Team",
		build: createBindingOn(false), expect: inOrg(forbidden, forbidden, vaultNotAvailable, vaultNotAvailable)},
	// Every member reads a binding, as they do the app registration that
	// lists it; what they see of its vault, TestWhoSeesABindingsRegisteredVault
	// covers.
	{op: "GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}", expect: anyMember},
	{op: "PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}", variant: "a new Key Vault secret name", expect: teamOwners},
	{op: "PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}", variant: "a vault shared with the Team",
		build: moveBindingTo(true), expect: teamOwners},
	{op: "PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}", variant: "a vault not shared with the Team",
		build: moveBindingTo(false), expect: inOrg(forbidden, forbidden, vaultNotAvailable, vaultNotAvailable)},
	{op: "DELETE /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}", expect: teamOwners},
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate", expect: teamOwners},
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate", variant: "writing at once", build: rotateWritingAtOnce, expect: teamOwners},
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/write-now", expect: teamOwners},
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/client-secrets/{keyId}/cleanup", expect: teamOwners},
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/repair", expect: teamOwners},
	// Only on a claimed app registration, by the same people (#400, D18).
	{op: "POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/client-secrets/clean-up-expired", expect: teamOwners},

	// Bulk actions (bulk-actions.md §6, §8.2). Any member prepares one, each
	// row checked as them, and reads, starts and stops their own; starting
	// one with nothing they may do refuses. An Organization admin reads and
	// stops anyone's, but starts only their own, which runs as them. To
	// anyone else, another's doesn't exist.
	{op: "GET /api/v1/orgs/{orgSlug}/bulk-actions", expect: anyMember},
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions", expect: anyMember},
	{op: "GET /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}", variant: "own", build: ownBulkAction(""), expect: anyMember},
	{op: "GET /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}", variant: "someone else's", build: othersBulkAction(""),
		expect: inOrg(notFound, notFound, notFound, allowed)},
	{op: "GET /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/items", variant: "own", build: ownBulkAction("/items"), expect: anyMember},
	{op: "GET /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/items", variant: "someone else's", build: othersBulkAction("/items"),
		expect: inOrg(notFound, notFound, notFound, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start", variant: "own", build: startOwnBulkAction,
		expect: inOrg(nothingToDo, nothingToDo, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start", variant: "someone else's", build: othersBulkAction("/start"),
		expect: inOrg(notFound, notFound, notFound, forbidden)},
	// A bulk Claim claims for a Team the person may claim for, as one Claim
	// does: its Team owners, by the mirror, and Organization admins.
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start", variant: "own Claim, for the Team", build: startOwnBulkClaim,
		expect: teamOwners},
	// A bulk Request requests for a Team the person may request for, as one
	// Request does: its Team owners and Organization admins.
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start", variant: "own Request, for the Team", build: startOwnBulkRequest,
		expect: teamOwners},
	// A bulk Delete deletes a Team the person may delete, as one Delete Team
	// does: its Team owners and Organization admins. Anyone else's row is
	// skipped, so it has nothing to do.
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start", variant: "own Delete of a Team", build: startOwnBulkDelete,
		expect: inOrg(nothingToDo, nothingToDo, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/stop", variant: "the Team owner's, running", build: stopTeamOwnersBulkAction,
		expect: inOrg(notFound, notFound, allowed, allowed)},
	// Members and Invitations in bulk select from their own list, which only
	// those who may see it may (bulk-actions.md slice 8): a Team's members
	// and Organization admins for a Team's; Organization admins for the
	// directory and the Invitations.
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions", variant: "a Team's members", build: prepareBulkTeamMembers,
		expect: inOrg(teamMemberRequired, allowed, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions", variant: "the member directory", build: prepareBulkMembers,
		expect: inOrg(forbidden, forbidden, forbidden, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions", variant: "the Invitations", build: prepareBulkInvitations,
		expect: inOrg(forbidden, forbidden, forbidden, allowed)},
	// The Rotation bindings that differ from the current defaults, and a
	// bulk action of them, are for those who may edit one
	// (defaults-grandfathering.md §4). One binding by its ID is anyone's to
	// prepare, as any object is, and only an editor's to start.
	{op: "GET /api/v1/orgs/{orgSlug}/rotation-bindings", variant: "the Team's", build: ofTheTeams(""), expect: teamOwners},
	{op: "GET /api/v1/orgs/{orgSlug}/rotation-bindings/counts", variant: "the Team's", build: ofTheTeams("/counts"), expect: teamOwners},
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions", variant: "a Team's bindings that differ", build: prepareBulkUpdate, expect: teamOwners},
	{op: "POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start", variant: "own update of a binding", build: startOwnBulkUpdate,
		expect: inOrg(nothingToDo, nothingToDo, allowed, allowed)},

	// Members see their own Teams' claim requests; admins every one.
	{op: "GET /api/v1/orgs/{orgSlug}/claim-requests", expect: anyMember},
	{op: "POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/approve", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/deny", expect: adminOnly},
	// Only whoever submitted it, the Team owner, cancels a claim request;
	// others who can see it are refused, and to the rest it doesn't exist.
	// Organization admins deny instead.
	{op: "POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/cancel", variant: "the Team owner's",
		expect: inOrg(claimRequestNotFound, forbidden, allowed, forbidden)},

	// Membership requests. Any member not on the Team may ask to join it;
	// Organization admins add themselves instead. Only the Team's owners
	// and admins decide, never the requester; only the requester cancels;
	// to members who can't see a request, it doesn't exist. Each request
	// is to join a fresh Team, which the Team owner and Team member
	// personas are on.
	{op: "POST /api/v1/orgs/{orgSlug}/teams/{teamId}/membership-requests",
		expect: inOrg(allowed, alreadyTeamMember, alreadyTeamMember, adminCanJoinDirectly)},
	{op: "GET /api/v1/orgs/{orgSlug}/membership-requests", expect: anyMember},
	{op: "GET /api/v1/orgs/{orgSlug}/requests", expect: anyMember},
	{op: "GET /api/v1/orgs/{orgSlug}/requests/counts", expect: anyMember},
	{op: "POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/approve", variant: "a member's",
		expect: inOrg(membershipRequestNotFound, membershipRequestNotFound, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/approve", variant: "own, where the persona may ask",
		build: decideOwn("approve"), expect: inOrg(ownRequest, membershipRequestNotFound, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/deny", variant: "a member's",
		expect: inOrg(membershipRequestNotFound, membershipRequestNotFound, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/deny", variant: "own, where the persona may ask",
		build: decideOwn("deny"), expect: inOrg(ownRequest, membershipRequestNotFound, allowed, allowed)},
	{op: "POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/cancel", variant: "own, where the persona may ask",
		expect: inOrg(allowed, membershipRequestNotFound, notRequester, notRequester)},
	{op: "POST /api/v1/orgs/{orgSlug}/membership-requests/{membershipRequestId}/cancel", variant: "a member's",
		build: func(tg target) opRequest {
			return tg.at(http.MethodPost, "/membership-requests/"+tg.o.membersRequest().Id.String()+"/cancel", nil)
		},
		expect: inOrg(membershipRequestNotFound, membershipRequestNotFound, notRequester, notRequester)},

	{op: "GET /api/v1/orgs/{orgSlug}/mail-connection", expect: adminOnly},
	{op: "PUT /api/v1/orgs/{orgSlug}/mail-connection", expect: adminOnly},
	{op: "PUT /api/v1/orgs/{orgSlug}/mail-connection/self-rotation", expect: adminOnly},
	{op: "POST /api/v1/orgs/{orgSlug}/mail-connection/test", expect: adminOnly},
	{op: "GET /api/v1/orgs/{orgSlug}/notification-deliveries", expect: adminOnly},

	// Every member manages their own Subscriptions, and only their own:
	// not even an Organization admin reaches another member's.
	{op: "GET /api/v1/orgs/{orgSlug}/subscriptions", expect: anyMember},
	{op: "POST /api/v1/orgs/{orgSlug}/subscriptions", expect: anyMember},
	{op: "PUT /api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}", variant: "own", expect: anyMember},
	{op: "PUT /api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}", variant: "another member's", build: othersSubscription(http.MethodPut),
		expect: inOrg(subscriptionNotFound, subscriptionNotFound, subscriptionNotFound, subscriptionNotFound)},
	{op: "DELETE /api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}", variant: "own", expect: anyMember},
	{op: "DELETE /api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}", variant: "another member's", build: othersSubscription(http.MethodDelete),
		expect: inOrg(subscriptionNotFound, subscriptionNotFound, subscriptionNotFound, subscriptionNotFound)},
	{op: "POST /api/v1/orgs/{orgSlug}/subscription-preview", expect: anyMember},

	{op: "GET /api/v1/platform/organizations", expect: operatorsOnly},
	{op: "POST /api/v1/platform/organizations", expect: operatorsOnly},
	{op: "GET /api/v1/platform/operators", expect: operatorsOnly},
	{op: "POST /api/v1/platform/operators", expect: operatorsOnly},
	{op: "DELETE /api/v1/platform/operators/{accountId}", expect: operatorsOnly},
	{op: "GET /api/v1/platform/audit", expect: operatorsOnly},
}

var (
	claimRequestNotFound    = outcome{status: http.StatusNotFound, code: "claim_request_not_found"}
	transferRequestNotFound = outcome{status: http.StatusNotFound, code: "transfer_request_not_found"}
	subscriptionNotFound    = outcome{status: http.StatusNotFound, code: "subscription_not_found"}

	membershipRequestNotFound = outcome{status: http.StatusNotFound, code: "membership_request_not_found"}
	alreadyTeamMember         = outcome{status: http.StatusConflict, code: "already_team_member"}
	adminCanJoinDirectly      = outcome{status: http.StatusConflict, code: "admin_can_join_directly"}
	ownRequest                = outcome{status: http.StatusForbidden, code: "own_request"}
	notRequester              = outcome{status: http.StatusForbidden, code: "not_requester"}
	activityNotFound          = outcome{status: http.StatusNotFound, code: "activity_not_found"}
	vaultNotAvailable         = outcome{status: http.StatusForbidden, code: "vault_not_available"}
	nothingToDo               = outcome{status: http.StatusConflict, code: "nothing_to_do"}
	teamMemberRequired        = outcome{status: http.StatusForbidden, code: "team_member_required"}
	notTeamMember             = outcome{status: http.StatusForbidden, code: "not_team_member"}
	notEntraOwner             = outcome{status: http.StatusForbidden, code: "not_entra_owner", refreshesFirst: true}
)

// setMyTeamEmail chooses, as the persona, which of a fresh Team's email it
// gets. The Team owner persona owns the Team and the Team member persona is
// on it, so each allowed request changes something.
func setMyTeamEmail(body api.TeamEmailReceives) requestBuilder {
	return func(tg target) opRequest {
		return tg.at(http.MethodPut, "/teams/"+tg.o.freshTeam().Id.String()+"/email/me", body)
	}
}

// rotateWritingAtOnce forces a rotation of a fresh binding that writes to Key
// Vault without the propagation wait.
func rotateWritingAtOnce(tg target) opRequest {
	app, b := tg.o.freshBinding()
	return tg.at(http.MethodPost, bindingPathOf(app, b)+"/rotate", api.ForceRotationRequest{WriteNow: new(true)})
}

// decideOwn approves or denies the persona's own Membership request, if it
// may ask to join a Team; otherwise a fresh member's.
func decideOwn(action string) requestBuilder {
	return func(tg target) opRequest {
		return tg.at(http.MethodPost, "/membership-requests/"+tg.ownRequest().Id.String()+"/"+action, api.DecideMembershipRequestRequest{})
	}
}

// everyAccountGets is o for every signed-in Account, and 401 signed out.
func everyAccountGets(o outcome) expect {
	e := expect{asSignedOut: unauthorized}
	for _, p := range personas[1:] {
		e[p] = o
	}
	return e
}

// sendTeamDigestTo sends the Team digest of the scene's Team now, to.
func sendTeamDigestTo(to api.DigestAudience) requestBuilder {
	return func(tg target) opRequest {
		return tg.at(http.MethodPost, "/teams/"+tg.o.team.Id.String()+"/digest/send", api.SendDigestRequest{To: to})
	}
}

// othersSubscription is a request on the personal Subscription of the
// Organization's plain member, who is none of the personas.
func othersSubscription(method string) requestBuilder {
	return func(tg target) opRequest {
		path := "/subscriptions/" + tg.o.memberSubscriptionID.String()
		if method == http.MethodDelete {
			return tg.at(method, path, nil)
		}
		return tg.at(method, path, tg.o.subscriptionRequest())
	}
}

// send sends a request as a persona.
func (s *matrixScene) send(p persona, r opRequest) *response {
	s.h.t.Helper()
	return s.h.call(s.as[p], r.method, r.path, r.body)
}

// state is everything a refused request mustn't change: both
// Organizations, the platform's Organizations, Platform operators and
// audit log, queued jobs, sent email, and calls that change Entra or Key
// Vault.
func (s *matrixScene) state(t *testing.T) string {
	t.Helper()
	h := s.h
	var platform string
	if err := h.pool.QueryRow(t.Context(), `SELECT jsonb_build_object(
		'organizations', (SELECT jsonb_agg(o.id ORDER BY o.id) FROM organizations o),
		'operatorGrants', (SELECT jsonb_agg(g.account_id ORDER BY g.account_id) FROM platform_operator_grants g),
		'platformAudit', (SELECT count(*) FROM audit_entries WHERE organization_id IS NULL),
		'refreshBudgets', (SELECT jsonb_agg(r ORDER BY r.scope, r.subject_id) FROM refresh_budgets r),
		'jobs', (SELECT jsonb_object_agg(kind, n) FROM (SELECT kind, count(*) AS n FROM river_job GROUP BY kind) j)
	)::text`).Scan(&platform); err != nil {
		t.Fatal(err)
	}
	effects := fmt.Sprintf("mail=%d keyVaultChecks=%d keyVaultWrites=%d", len(h.mail.Sent()), h.keyVault.Checks(), len(h.keyVault.AllValues()))
	for _, o := range []*matrixOrg{s.alpha, s.bravo} {
		effects += fmt.Sprintf(" %s: addPassword=%d removePassword=%d", o.slug,
			h.graph.PasswordsAdded(o.tenant.TenantID), h.graph.PasswordsRemoved(o.tenant.TenantID))
	}
	return h.orgState(t, s.alpha.id) + "\n" + h.orgState(t, s.bravo.id) + "\n" + platform + "\n" + effects
}

// check returns what's wrong with res, if it isn't the outcome.
func (o outcome) check(res *response) string {
	if res.StatusCode == http.StatusBadRequest {
		return fmt.Sprintf("400, so the handler never ran: give the operation a valid request\n%s", res.Body)
	}
	if o.status == 0 {
		if res.StatusCode < 200 || res.StatusCode > 299 {
			return fmt.Sprintf("got %d, want 2xx\n%s", res.StatusCode, res.Body)
		}
		return ""
	}
	if res.StatusCode != o.status {
		return fmt.Sprintf("got %d, want %s\n%s", res.StatusCode, o, res.Body)
	}
	var e api.Error
	if err := json.Unmarshal(res.Body, &e); err != nil || e.Code != o.code {
		return fmt.Sprintf("got %d %q, want %s\n%s", res.StatusCode, e.Code, o, res.Body)
	}
	return ""
}

// auditPageOps are the operations that answer a page of audit entries,
// with the objects it names that the reader may open (api.AuditPage).
var auditPageOps = []string{
	"GET /api/v1/orgs/{orgSlug}/audit",
	"GET /api/v1/orgs/{orgSlug}/teams/{teamId}/activity",
	"GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/activity",
	"GET /api/v1/platform/audit",
}

// memberObjectTypes are the kinds of object an audit page may offer anyone
// but an Organization admin: those whose pages any member may open, and
// those offered by the reader's part in each (audit.MemberObjectTypes),
// which package audit's tests check one by one.
var memberObjectTypes = []api.AuditObjectType{
	api.AuditObjectTypeAppRegistration, api.AuditObjectTypeRotationBinding, api.AuditObjectTypeTeam,
	api.AuditObjectTypeClientSecret, api.AuditObjectTypeClaimRequest, api.AuditObjectTypeMembershipRequest,
	api.AuditObjectTypeTeamSettings, api.AuditObjectTypeExtraAddress, api.AuditObjectTypeSubscription,
	api.AuditObjectTypeBulkAction,
}

// auditObjectsProblem says what's wrong with the objects of a page of audit
// entries that p got from op: one p may not open, or any at all in the
// platform audit log, which links nothing.
func auditObjectsProblem(op string, p persona, res *response) string {
	if !slices.Contains(auditPageOps, op) {
		return ""
	}
	var page api.AuditPage
	if err := json.Unmarshal(res.Body, &page); err != nil {
		return fmt.Sprintf("decode the audit page: %v\n%s", err, res.Body)
	}
	if page.Objects == nil {
		return fmt.Sprintf("the audit page has no objects list\n%s", res.Body)
	}
	for _, o := range page.Objects {
		switch {
		case strings.HasPrefix(op, "GET /api/v1/platform/"):
			return fmt.Sprintf("the platform audit log offers %s %s, but links nothing", o.Type, o.Id)
		case !isAdmin(p) && !slices.Contains(memberObjectTypes, o.Type):
			return fmt.Sprintf("offers %s %s, whose page is Organization admins'", o.Type, o.Id)
		}
	}
	return ""
}

// matrixScenes is how many scenes TestRoleMatrix spreads the rows of the role
// matrix over, which it goes through at once.
const matrixScenes = 4

// TestRoleMatrix sends every operation as every persona, to the
// Organization under test and naming its objects, and checks each gets
// the outcome roleMatrix documents. A refused request must change nothing
// (state); an allowed one must succeed. Each scene takes the same rows every
// time, one after the other, as state must see no other request's changes.
func TestRoleMatrix(t *testing.T) {
	t.Parallel()
	holdHarnesses(t, matrixScenes)
	var wg sync.WaitGroup
	for i := range matrixScenes {
		wg.Go(func() {
			s := newMatrixScene(t)
			for j := i; j < len(roleMatrix); j += matrixScenes {
				s.checkRow(t, roleMatrix[j])
			}
		})
	}
	wg.Wait()
}

// checkRow checks a row of the role matrix, with a subtest for each persona.
func (s *matrixScene) checkRow(t *testing.T, row matrixRow) {
	build := row.build
	if build == nil {
		build = requestBuilders[row.op]
	}
	s.freshRequestBudgets()
	for _, p := range personas {
		want := row.expect[p]
		t.Run(row.name()+"/"+string(p), func(t *testing.T) {
			req := s.build(row.op, build, target{slug: s.alpha.slug, o: s.alpha, as: p})
			before := s.state(t)
			res := s.send(p, req)
			problem := want.check(res)
			if problem == "" && want.status == 0 {
				problem = auditObjectsProblem(row.op, p, res)
			}
			if problem == "" && want.status != 0 {
				after := s.state(t)
				if want.refreshesFirst {
					before, after = refreshBookkeeping.ReplaceAllString(before, ""), refreshBookkeeping.ReplaceAllString(after, "")
				}
				if after != before {
					problem = fmt.Sprintf("refused, but changed state:\nbefore %s\nafter  %s", before, after)
				}
			}
			switch {
			case want.gap != "" && problem == "":
				t.Errorf("%s %s as %s: the known gap (%s) no longer reproduces: remove its gap marker", req.method, req.path, p, want.gap)
			case want.gap != "":
				t.Skipf("known gap (%s): %s %s as %s: %s", want.gap, req.method, req.path, p, problem)
			case problem != "":
				t.Errorf("%s %s as %s: %s", req.method, req.path, p, problem)
			}
		})
	}
}

// TestRoleMatrixCoversEveryOperation fails when an operation in
// openapi.yaml has no row in roleMatrix or no request in requestBuilders,
// or a row leaves out a persona.
func TestRoleMatrixCoversEveryOperation(t *testing.T) {
	t.Parallel()
	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	inSpec := map[string]bool{}
	for path, item := range spec.Paths.Map() {
		for method := range item.Operations() {
			inSpec[method+" "+path] = true
		}
	}
	rows := map[string]int{}
	names := map[string]bool{}
	for _, row := range roleMatrix {
		rows[row.op]++
		if names[row.name()] {
			t.Errorf("roleMatrix has %s twice: give each row of an operation its own variant", row.name())
		}
		names[row.name()] = true
		if !inSpec[row.op] {
			t.Errorf("roleMatrix has a row for %s, which isn't in openapi.yaml", row.op)
		}
		for _, p := range personas {
			if _, ok := row.expect[p]; !ok {
				t.Errorf("roleMatrix's row for %s has no outcome for %s: add one", row.name(), p)
			}
		}
	}
	for _, op := range slices.Sorted(maps.Keys(inSpec)) {
		_, flow := signInFlow[op]
		switch {
		case flow && (requestBuilders[op] != nil || rows[op] > 0):
			t.Errorf("%s is in signInFlow, so needs no request or roleMatrix row", op)
		case flow:
		case requestBuilders[op] == nil:
			t.Errorf("%s has no request in requestBuilders: add one that can succeed for a role that's allowed it", op)
		case rows[op] == 0:
			t.Errorf("%s has no row in roleMatrix: add one, with every persona's outcome", op)
		}
		if _, p, _ := strings.Cut(op, " "); flow && !strings.HasPrefix(p, "/api/v1/auth/") {
			t.Errorf("%s isn't part of signing in, so it can't be in signInFlow", op)
		}
	}
	for op := range requestBuilders {
		if !inSpec[op] {
			t.Errorf("requestBuilders has %s, which isn't in openapi.yaml", op)
		}
	}
	for op := range signInFlow {
		if !inSpec[op] {
			t.Errorf("signInFlow has %s, which isn't in openapi.yaml", op)
		}
	}
	// Every route the authorization layer opens to plain members has a row
	// that a plain member isn't refused at that layer.
	for _, routes := range memberRouteLists(t) {
		for route := range routes {
			for _, row := range roleMatrix {
				if row.op == route && row.expect[asMember] == adminRequired {
					t.Errorf("%s is open to members in authz.go, but roleMatrix says a member gets %s", row.name(), adminRequired)
				}
			}
		}
	}
}

// memberRouteLists are the route lists in authz.go that open routes to
// plain members: httpapi.MemberRouteLists, which authorize reads. It reads
// authz.go for every package-level map whose name ends in Routes, and fails
// the test if one isn't there, so a new list can't escape the guard.
func memberRouteLists(t *testing.T) map[string]map[string]bool {
	t.Helper()
	lists := httpapi.MemberRouteLists
	file, err := parser.ParseFile(token.NewFileSet(), "authz.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			for _, name := range spec.(*ast.ValueSpec).Names {
				if strings.HasSuffix(name.Name, "Routes") {
					found[name.Name] = true
					if lists[name.Name] == nil {
						t.Errorf("authz.go declares %s, which MemberRouteLists doesn't have: add it there, or authorize won't open its routes", name.Name)
					}
				}
			}
		}
	}
	for name := range lists {
		if !found[name] {
			t.Errorf("MemberRouteLists has %s, which authz.go no longer declares: remove it", name)
		}
	}
	return lists
}

// publicOperations are the operations anyone may use signed out.
var publicOperations = map[string]bool{
	"GET /api/v1/meta":                true,
	"GET /api/v1/auth/login":          true,
	"GET /api/v1/auth/callback":       true,
	"GET /api/v1/auth/fake/authorize": true,
}

// TestEverySignedOutRequestIsUnauthorized sends every operation in
// openapi.yaml but the public ones signed out: each answers 401, with or
// without a CSRF header, or 403 csrf_token_invalid for an unsafe method
// without one, and changes nothing.
func TestEverySignedOutRequestIsUnauthorized(t *testing.T) {
	parallel(t)
	s := newMatrixScene(t)
	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for path, item := range spec.Paths.Map() {
		for method := range item.Operations() {
			ops = append(ops, method+" "+path)
		}
	}
	slices.Sort(ops)
	noSession := newBrowser(t, s.h.srv)
	for _, op := range ops {
		if publicOperations[op] {
			continue
		}
		t.Run(op, func(t *testing.T) {
			var req opRequest
			if op == "POST /api/v1/auth/logout" {
				req = opRequest{method: http.MethodPost, path: "/api/v1/auth/logout"}
			} else {
				req = s.requestFor(op, asSignedOut)
			}
			before := s.state(t)
			// With a CSRF header, the request reaches the session check.
			if problem := unauthorized.check(s.send(asSignedOut, req)); problem != "" {
				t.Errorf("%s %s with a CSRF header: %s", req.method, req.path, problem)
			}
			// Without one, an unsafe method may be stopped sooner.
			var body io.Reader
			header := http.Header{}
			if req.body != nil {
				raw, err := json.Marshal(req.body)
				if err != nil {
					t.Fatal(err)
				}
				body = bytes.NewReader(raw)
				header.Set("Content-Type", "application/json")
			}
			res := s.h.send(noSession, req.method, req.path, header, body)
			want := unauthorized
			if req.method != http.MethodGet && res.StatusCode == http.StatusForbidden {
				want = outcome{status: http.StatusForbidden, code: "csrf_token_invalid"}
			}
			if problem := want.check(res); problem != "" {
				t.Errorf("%s %s without a CSRF header: %s", req.method, req.path, problem)
			}
			if after := s.state(t); after != before {
				t.Errorf("%s %s signed out changed state:\nbefore %s\nafter  %s", req.method, req.path, before, after)
			}
		})
	}
}

// secrets are the Organization's objects that no response through
// another Organization's URL may name.
func (o *matrixOrg) secrets() []string {
	return []string{
		o.id.String(), o.name, o.memberID.String(), o.team.Id.String(), o.team.Name,
		o.tenant.TenantID.String(), o.tenantName, o.app.Id.String(), o.app.DisplayName,
		o.binding.Id.String(), o.binding.KeyVaultSecretName, o.vaultURI, o.mail.SenderMailbox,
		o.memberSubscriptionID.String(),
	}
}

// TestMemberOfTwoOrganizationsCannotMixThem is the slug-confusion test.
// An Account in two Organizations, a plain member of one and an
// Organization admin and Team owner of the other, sends every operation
// that names objects by ID with one Organization's slug and the other's
// objects, both ways. None may succeed on those objects: authorization
// follows the Organization the slug names, and every object must belong
// to it. Nothing changes, and no response names the other Organization's
// objects.
func TestMemberOfTwoOrganizationsCannotMixThem(t *testing.T) {
	parallel(t)
	s := newMatrixScene(t)
	ops := slices.Sorted(maps.Keys(requestBuilders))
	attacked := map[string]bool{}
	for _, dir := range []struct {
		name      string
		slug      *matrixOrg
		objectsOf *matrixOrg
	}{
		{"admin's slug, other Organization's objects", s.bravo, s.alpha},
		{"member's slug, other Organization's objects", s.alpha, s.bravo},
	} {
		t.Run(dir.name, func(t *testing.T) {
			for _, op := range ops {
				if _, p, _ := strings.Cut(op, " "); !strings.HasPrefix(p, httpapi.OrgPrefix) {
					continue
				}
				s.freshRequestBudgets()
				req := s.build(op, requestBuilders[op], target{slug: dir.slug.slug, o: dir.objectsOf, as: asDual})
				if !req.namesObjects() {
					continue
				}
				attacked[op] = true
				before := s.state(t)
				res := s.send(asDual, req)
				switch {
				case res.StatusCode == http.StatusBadRequest:
					t.Errorf("%s %s: 400, so the handler never ran: give the operation a valid request\n%s", req.method, req.path, res.Body)
				case !slices.Contains([]int{http.StatusForbidden, http.StatusNotFound, http.StatusConflict}, res.StatusCode):
					t.Errorf("%s %s: status %d, want 403, 404 or 409: it reached the other Organization's objects\n%s", req.method, req.path, res.StatusCode, res.Body)
				}
				for _, secret := range dir.objectsOf.secrets() {
					if strings.Contains(string(res.Body), secret) {
						t.Errorf("%s %s names %q of the other Organization:\n%s", req.method, req.path, secret, res.Body)
					}
				}
				if after := s.state(t); after != before {
					t.Errorf("%s %s changed state:\nbefore %s\nafter  %s", req.method, req.path, before, after)
				}
			}
		})
	}
	// Every operation that names an object in its path was attacked.
	for _, op := range ops {
		if strings.Count(op, "{") > 1 && !attacked[op] {
			t.Errorf("%s names objects in its path, but its request doesn't: build it with IDs", op)
		}
	}
}

// TestPromotedAdminCannotDecideOwnMembershipRequest: a member asks to join
// a Team, then becomes an Organization admin. They still can't approve or
// deny their own request, which stays pending; they may cancel it.
func TestPromotedAdminCannotDecideOwnMembershipRequest(t *testing.T) {
	parallel(t)
	s := newMatrixScene(t)
	h, o := s.h, s.alpha
	id := o.freshMember()
	b := h.sessionFor(id)
	r := o.freshMembershipRequest(b)
	wantStatus(t, h.setRole(o.admin, o.slug, id, api.RoleAdmin), http.StatusOK)
	before := s.state(t)
	for _, action := range []string{"approve", "deny"} {
		wantError(t, h.call(b, http.MethodPost, o.path("/membership-requests/"+r.Id.String()+"/"+action), api.DecideMembershipRequestRequest{}),
			http.StatusForbidden, "own_request")
	}
	if after := s.state(t); after != before {
		t.Errorf("refusing to let an admin decide their own request changed state:\nbefore %s\nafter  %s", before, after)
	}
	wantStatus(t, h.call(b, http.MethodPost, o.path("/membership-requests/"+r.Id.String()+"/cancel"), nil), http.StatusOK)
}

// TestRoleChangesApplyToLiveSessions demotes or removes an Account while
// its session is live: its very next request is refused, on a route of
// each kind. The authorization layer and the packages read roles afresh
// for each request, never from the session.
func TestRoleChangesApplyToLiveSessions(t *testing.T) {
	parallel(t)
	s := newMatrixScene(t)
	h, o := s.h, s.alpha
	teamDigest := o.path("/teams/" + o.team.Id.String() + "/digest")
	digest := api.SetTeamDigestRequest{Cadence: api.Daily, Time: "06:15", Weekday: api.Friday, MonthDay: 1}

	t.Run("Organization admin demoted", func(t *testing.T) {
		id := o.freshMember()
		wantStatus(t, h.setRole(o.admin, o.slug, id, api.RoleAdmin), http.StatusOK)
		b := h.sessionFor(id)
		wantStatus(t, h.call(b, http.MethodGet, o.path("/audit"), nil), http.StatusOK)
		wantStatus(t, h.setRole(o.admin, o.slug, id, api.RoleMember), http.StatusOK)
		wantError(t, h.call(b, http.MethodGet, o.path("/audit"), nil), http.StatusForbidden, "organization_admin_required")
		// Nor can they act as owner of every Team any more.
		wantError(t, h.call(b, http.MethodPut, teamDigest, digest), http.StatusForbidden, "forbidden")
	})
	t.Run("Organization member removed", func(t *testing.T) {
		id := o.freshMember()
		b := h.sessionFor(id)
		wantStatus(t, h.call(b, http.MethodGet, o.path(""), nil), http.StatusOK)
		wantStatus(t, h.call(o.admin, http.MethodDelete, o.path("/members/"+id.String()), nil), http.StatusNoContent)
		wantError(t, h.call(b, http.MethodGet, o.path(""), nil), http.StatusNotFound, "organization_not_found")
		wantError(t, h.call(b, http.MethodPost, o.path("/subscriptions"), o.subscriptionRequest()), http.StatusNotFound, "organization_not_found")
	})
	t.Run("Team owner demoted", func(t *testing.T) {
		b := o.freshTeamOwnerOfTeam()
		wantStatus(t, h.call(b, http.MethodPut, teamDigest, digest), http.StatusOK)
		wantStatus(t, h.setTeamRole(o.admin, o.slug, o.team.Id, b.accountID, api.TeamRoleMember, nil), http.StatusOK)
		wantError(t, h.call(b, http.MethodPut, teamDigest, digest), http.StatusForbidden, "forbidden")
		app, binding := o.freshBinding()
		wantError(t, h.call(b, http.MethodPost, o.path(bindingPathOf(app, binding)+"/rotate"), nil), http.StatusForbidden, "forbidden")
	})
	t.Run("Team owner removed from the Team", func(t *testing.T) {
		b := o.freshTeamOwnerOfTeam()
		wantStatus(t, h.call(b, http.MethodPut, teamDigest, digest), http.StatusOK)
		wantStatus(t, h.removeTeamMember(o.admin, o.slug, o.team.Id, b.accountID, nil), http.StatusNoContent)
		wantError(t, h.call(b, http.MethodPut, teamDigest, digest), http.StatusForbidden, "forbidden")
		app := o.freshClaimedApp()
		wantError(t, h.call(b, http.MethodPut, o.path(appPathOf(app)+"/note"), api.SetNoteRequest{Body: "Stale", Version: 0}),
			http.StatusForbidden, "forbidden")
	})
}
