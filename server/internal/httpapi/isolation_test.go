package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
)

// isolationEndpoints lists every endpoint that reaches into an
// Organization, for TestOrganizationIsolation. When you add an endpoint
// under /api/v1/orgs/, add it here too: TestIsolationCoversEveryEndpoint
// fails until you do.
//
// Most endpoints need only orgScoped. Give an endpoint its own attacks
// function when it names an Organization or its objects some other way,
// such as in the request body or under /api/v1/me/.
var isolationEndpoints = []isolationEndpoint{
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/members", nil),
	orgScoped(http.MethodPut, "/api/v1/orgs/{orgSlug}/members/{accountId}/role", func(*orgFixture) any {
		return api.SetMemberRoleRequest{Role: api.RoleAdmin}
	}),
	orgScoped(http.MethodDelete, "/api/v1/orgs/{orgSlug}/members/{accountId}", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/invitations", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/invitations", func(*orgFixture) any {
		return api.CreateInvitationRequest{Email: "attacker-" + uuid.NewString()[:8] + "@contoso.example"}
	}),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/invitations/{invitationId}/resend", nil),
	orgScoped(http.MethodPost, "/api/v1/orgs/{orgSlug}/invitations/{invitationId}/revoke", nil),
	orgScoped(http.MethodGet, "/api/v1/orgs/{orgSlug}/audit", nil),
	{
		method: http.MethodPut, path: "/api/v1/me/default-organization",
		attacks: func(_, to *orgFixture) []attack {
			return []attack{{path: "/api/v1/me/default-organization", body: api.SetDefaultOrganizationRequest{Slug: to.slug}, want: []int{http.StatusNotFound}}}
		},
	},
	{
		method: http.MethodGet, path: "/api/v1/me/invitations",
		attacks: func(_, _ *orgFixture) []attack {
			return []attack{{path: "/api/v1/me/invitations"}}
		},
	},
	{
		method: http.MethodPost, path: "/api/v1/me/invitations/{invitationId}/accept",
		attacks: func(_, to *orgFixture) []attack {
			return []attack{{path: "/api/v1/me/invitations/" + to.invitationID.String() + "/accept", want: []int{http.StatusNotFound}}}
		},
	},
	{
		method: http.MethodPost, path: "/api/v1/me/invitations/{invitationId}/decline",
		attacks: func(_, to *orgFixture) []attack {
			return []attack{{path: "/api/v1/me/invitations/" + to.invitationID.String() + "/decline", want: []int{http.StatusNotFound}}}
		},
	},
}

type isolationEndpoint struct {
	method, path string
	// attacks are the requests an Account in from sends to try to reach to.
	attacks func(from, to *orgFixture) []attack
}

// attack is one request. If want is empty, any status is fine; the test
// still checks the response leaks nothing of the target Organization.
type attack struct {
	path string
	body any
	want []int
}

// orgScoped is an endpoint under /api/v1/orgs/{orgSlug}. It's attacked
// twice: with the target Organization's slug, which must answer 404 as if
// it didn't exist; and with the attacker's own slug but the target's IDs,
// which mustn't find them.
func orgScoped(method, path string, body func(to *orgFixture) any) isolationEndpoint {
	fill := func(slug string, to *orgFixture) string {
		return strings.NewReplacer(
			"{orgSlug}", slug,
			"{accountId}", to.memberID.String(),
			"{invitationId}", to.invitationID.String(),
		).Replace(path)
	}
	hasIDs := strings.Contains(path, "{accountId}") || strings.Contains(path, "{invitationId}")
	return isolationEndpoint{method: method, path: path, attacks: func(from, to *orgFixture) []attack {
		var b any
		if body != nil {
			b = body(to)
		}
		own := attack{path: fill(from.slug, to), body: b}
		if hasIDs {
			own.want = []int{http.StatusNotFound, http.StatusForbidden}
		}
		return []attack{
			{path: fill(to.slug, to), body: b, want: []int{http.StatusNotFound}},
			own,
		}
	}}
}

// orgFixture is one Organization in the isolation test, with an Organization
// admin, a member who isn't, and a pending Invitation.
type orgFixture struct {
	id, memberID, invitationID uuid.UUID
	slug, name, inviteEmail    string
	admin, member              *browser
}

// secrets are the things that no response to anyone outside the
// Organization may contain.
func (f *orgFixture) secrets() []string {
	return []string{f.id.String(), f.memberID.String(), f.invitationID.String(), f.inviteEmail, f.name}
}

// TestOrganizationIsolation proves that an Account in one Organization can't
// read or change another through any endpoint, whatever its role there and
// even as a Platform operator.
func TestOrganizationIsolation(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")

	// Alpha: Avery (Platform operator) is its Organization admin, Blake a
	// member.
	h.createOrg(avery, "Alpha Widgets", "alpha")
	blake := h.join(avery, "alpha", "member")
	alpha := &orgFixture{slug: "alpha", name: "Alpha Widgets", admin: avery, member: blake, memberID: blake.accountID, inviteEmail: "pending-alpha@contoso.example"}
	alpha.invitationID = h.invite(avery, "alpha", alpha.inviteEmail).Id

	// Bravo: Avery creates it, hands it to Dana and leaves, so Avery is a
	// Platform operator who isn't a member. Its plain member, Erin, never
	// signs in.
	h.createOrg(avery, "Bravo Gadgets", "bravo")
	dana := h.join(avery, "bravo", "invitee")
	wantStatus(t, h.setRole(avery, "bravo", dana.accountID, api.RoleAdmin), http.StatusOK)
	wantStatus(t, h.call(avery, http.MethodDelete, "/api/v1/orgs/bravo/members/"+avery.accountID.String(), nil), http.StatusNoContent)
	bravo := &orgFixture{slug: "bravo", name: "Bravo Gadgets", admin: dana, inviteEmail: "pending-bravo@fabrikam.example"}
	bravo.invitationID = h.invite(dana, "bravo", bravo.inviteEmail).Id
	bravo.memberID = h.seedMember(t, "bravo", "Erin Member")

	for _, f := range []*orgFixture{alpha, bravo} {
		if err := h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = $1`, f.slug).Scan(&f.id); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name     string
		attacker *browser
		from, to *orgFixture
	}{
		{"Organization admin and Platform operator", avery, alpha, bravo},
		{"member", blake, alpha, bravo},
		{"Organization admin the other way", dana, bravo, alpha},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := h.orgState(t, tc.to.id)
			for _, ep := range isolationEndpoints {
				for _, a := range ep.attacks(tc.from, tc.to) {
					res := h.call(tc.attacker, ep.method, a.path, a.body)
					if len(a.want) > 0 && !slices.Contains(a.want, res.StatusCode) {
						t.Errorf("%s %s: status %d, want one of %v\n%s", ep.method, a.path, res.StatusCode, a.want, res.Body)
					}
					for _, s := range tc.to.secrets() {
						if strings.Contains(string(res.Body), s) {
							t.Errorf("%s %s leaks %q of the other Organization:\n%s", ep.method, a.path, s, res.Body)
						}
					}
				}
			}
			if after := h.orgState(t, tc.to.id); after != before {
				t.Errorf("the other Organization changed:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

// TestIsolationCoversEveryEndpoint fails when an Organization-scoped
// endpoint in openapi.yaml is missing from isolationEndpoints.
func TestIsolationCoversEveryEndpoint(t *testing.T) {
	spec, err := api.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{}
	for _, ep := range isolationEndpoints {
		covered[ep.method+" "+ep.path] = true
	}
	for path, item := range spec.Paths.Map() {
		if !strings.HasPrefix(path, httpapi.OrgPrefix) {
			continue
		}
		for method := range item.Operations() {
			if !covered[method+" "+path] {
				t.Errorf("%s %s isn't in isolationEndpoints: add it, so the isolation test covers it", method, path)
			}
		}
	}
	// And every route open to plain members is a real route.
	for pattern := range httpapi.OrgMemberRoutes {
		method, path, _ := strings.Cut(pattern, " ")
		if spec.Paths.Find(path) == nil || spec.Paths.Find(path).GetOperation(method) == nil {
			t.Errorf("OrgMemberRoutes lists %q, which isn't in openapi.yaml", pattern)
		}
	}
}

// seedMember adds an Account that has never signed in to an Organization as
// a plain member, and returns its ID.
func (h *harness) seedMember(t *testing.T, slug, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := h.pool.QueryRow(t.Context(), `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES ($1, $2, $3) RETURNING id`, uuid.New(), uuid.New(), name).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	h.exec(`INSERT INTO organization_members (organization_id, account_id, role)
		SELECT id, $2, 'member' FROM organizations WHERE slug = $1`, slug, id)
	return id
}

// orgState is everything about an Organization, as one string to compare.
func (h *harness) orgState(t *testing.T, orgID uuid.UUID) string {
	t.Helper()
	var s string
	err := h.pool.QueryRow(t.Context(), `SELECT jsonb_build_object(
		'organization', (SELECT to_jsonb(o) FROM organizations o WHERE o.id = $1),
		'members', (SELECT jsonb_agg(m ORDER BY m.account_id) FROM organization_members m WHERE m.organization_id = $1),
		'invitations', (SELECT jsonb_agg(i ORDER BY i.id) FROM invitations i WHERE i.organization_id = $1),
		'audit', (SELECT count(*) FROM audit_entries a WHERE a.organization_id = $1),
		'defaults', (SELECT jsonb_agg(a.id ORDER BY a.id) FROM accounts a WHERE a.default_organization_id = $1)
	)::text`, orgID).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
