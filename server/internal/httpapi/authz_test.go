package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
)

// TestMembersUseOnlyMemberRoutes sends a plain Organization member to
// every Organization-scoped endpoint of their own Organization: the
// routes in OrgMemberRoutes let them through, and every other one answers
// 403 organization_admin_required before its handler runs.
func TestMembersUseOnlyMemberRoutes(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	blake := h.join(avery, "contoso", "member")
	own := &orgFixture{slug: "contoso", memberID: avery.accountID}
	own.invitationID = h.invite(avery, "contoso", "pending@contoso.example").Id

	for _, want := range []string{"GET /api/v1/orgs/{orgSlug}/defaults"} {
		if !httpapi.OrgMemberRoutes[want] {
			t.Errorf("OrgMemberRoutes is missing %s", want)
		}
	}
	if httpapi.OrgMemberRoutes["PUT /api/v1/orgs/{orgSlug}/defaults"] {
		t.Error("members may change the Organization defaults")
	}

	for _, ep := range isolationEndpoints {
		if !strings.HasPrefix(ep.path, httpapi.OrgPrefix) {
			continue
		}
		member := httpapi.OrgMemberRoutes[ep.method+" "+ep.path]
		// The second attack is the one on the attacker's own Organization.
		a := ep.attacks(own, own)[1]
		res := h.call(blake, ep.method, a.path, a.body)
		denied := res.StatusCode == http.StatusForbidden && decode[api.Error](t, res).Code == "organization_admin_required"
		switch {
		case member && denied:
			t.Errorf("%s %s: a member was refused a member route\n%s", ep.method, a.path, res.Body)
		case !member && !denied:
			t.Errorf("%s %s: status %d for a member, want 403 organization_admin_required\n%s", ep.method, a.path, res.StatusCode, res.Body)
		}
	}
}
