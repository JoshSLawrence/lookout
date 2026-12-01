package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
)

// TestMembersUseOnlyMemberRoutes sends a plain Organization member to
// every Organization-scoped endpoint of their own Organization: the routes
// in OrgMemberRoutes, TeamRoutes, NoteRoutes, ClaimRoutes,
// MembershipRequestRoutes, BindingRoutes, SubscriptionRoutes,
// DigestRoutes, ActivityRoutes and TeamEmailRoutes get past the
// authorization layer, and
// every other one answers 403 organization_admin_required before its
// handler runs. (Package tenancy then authorizes each of TeamRoutes, as
// teams_test.go covers, and of MembershipRequestRoutes, as
// membership_requests_test.go covers, package notes each of NoteRoutes, as TestNotes
// covers, package claims each of ClaimRoutes, as claims_test.go covers,
// package bindings each of BindingRoutes, as bindings_test.go covers,
// package subscriptions each of SubscriptionRoutes, as
// subscriptions_test.go covers, package digest each of DigestRoutes, as
// digests_test.go covers, package tenancy each of ActivityRoutes, as
// activity_test.go covers, package optout each of TeamEmailRoutes, as
// teamemail_test.go covers, and package bulk each of BulkActionRoutes, as
// bulk_actions_test.go covers.)
func TestMembersUseOnlyMemberRoutes(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	blake := h.join(avery, "contoso", "member")
	own := &orgFixture{slug: "contoso", admin: avery, memberID: avery.accountID, memberName: fakeIdentity("operator").DisplayName, teamName: "Contoso Payments"}
	own.invitationID = h.invite(avery, "contoso", "pending@contoso.example").Id
	own.teamID = h.createTeam(avery, "contoso", own.teamName).Id
	// An Entra tenant to name in requests, so they're valid.
	own.tenantID, own.tenantName = contosoSeed.TenantID, "Contoso"
	own.connectionClientID, own.connectionSecret = contosoSeed.ClientID, contosoSeed.ClientSecret
	// And a Registered vault, and a Key Vault connection.
	own.vaultID, own.vaultName = uuid.New(), "Payments production"
	own.keyVaultConnectionID, own.keyVaultConnectionName = uuid.New(), "Vault writer"

	if !httpapi.OrgMemberRoutes["GET /api/v1/orgs/{orgSlug}/defaults"] {
		t.Error("OrgMemberRoutes is missing GET /api/v1/orgs/{orgSlug}/defaults: Team owners need the Organization defaults")
	}
	if httpapi.OrgMemberRoutes["PUT /api/v1/orgs/{orgSlug}/defaults"] || httpapi.TeamRoutes["PUT /api/v1/orgs/{orgSlug}/defaults"] {
		t.Error("members may change the Organization defaults")
	}
	// Only Organization admins decide claim requests, change the
	// Organization's time zone and Orphan handling, read and download its
	// whole audit log, browse the member directory (ADR-0012), and see
	// Registered vaults, their connections and Key Vault connections
	// (ADR-0013).
	for _, route := range []string{
		"GET /api/v1/orgs/{orgSlug}/audit",
		"GET /api/v1/orgs/{orgSlug}/audit/export",
		"POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/approve",
		"POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/deny",
		"PUT /api/v1/orgs/{orgSlug}/time-zone",
		"PUT /api/v1/orgs/{orgSlug}/orphan-handling",
		"GET /api/v1/orgs/{orgSlug}/members",
		"GET /api/v1/orgs/{orgSlug}/members/{accountId}",
		"GET /api/v1/orgs/{orgSlug}/key-vaults",
		"GET /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}",
		"GET /api/v1/orgs/{orgSlug}/key-vaults/{vaultId}/bindings",
		"GET /api/v1/orgs/{orgSlug}/key-vault-connections",
		"GET /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}",
		"POST /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/test",
		"PUT /api/v1/orgs/{orgSlug}/key-vault-connections/{connectionId}/self-rotation",
	} {
		if httpapi.OrgMemberRoutes[route] || httpapi.TeamRoutes[route] || httpapi.NoteRoutes[route] || httpapi.ClaimRoutes[route] ||
			httpapi.MembershipRequestRoutes[route] || httpapi.BindingRoutes[route] || httpapi.SubscriptionRoutes[route] ||
			httpapi.DigestRoutes[route] || httpapi.ActivityRoutes[route] || httpapi.TeamEmailRoutes[route] || httpapi.BulkActionRoutes[route] {
			t.Errorf("members may reach %s", route)
		}
	}

	for _, ep := range isolationEndpoints {
		if !strings.HasPrefix(ep.path, httpapi.OrgPrefix) {
			continue
		}
		route := ep.method + " " + ep.path
		open := httpapi.OrgMemberRoutes[route] || httpapi.TeamRoutes[route] || httpapi.NoteRoutes[route] || httpapi.ClaimRoutes[route] ||
			httpapi.MembershipRequestRoutes[route] || httpapi.BindingRoutes[route] || httpapi.SubscriptionRoutes[route] ||
			httpapi.DigestRoutes[route] || httpapi.ActivityRoutes[route] || httpapi.TeamEmailRoutes[route] || httpapi.BulkActionRoutes[route]
		// The second attack is the one on the attacker's own Organization.
		a := ep.attacks(own, own)[1]
		res := h.call(blake, ep.method, a.path, a.body)
		denied := res.StatusCode == http.StatusForbidden && decode[api.Error](t, res).Code == "organization_admin_required"
		switch {
		case open && denied:
			t.Errorf("%s %s: the authorization layer refused a member a route open to members\n%s", ep.method, a.path, res.Body)
		case !open && !denied:
			t.Errorf("%s %s: status %d for a member, want 403 organization_admin_required\n%s", ep.method, a.path, res.StatusCode, res.Body)
		}
	}

	// The member reads the Organization defaults, sync interval included,
	// but their attempts above changed none of them.
	if got := h.defaults(blake, "contoso"); !sameDefaults(got, builtinDefaults()) {
		t.Errorf("a member changed the Organization defaults or sync interval: %+v", got)
	}
}
