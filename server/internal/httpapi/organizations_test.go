package httpapi_test

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

func TestPlatformOperatorCreatesAnOrganization(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	if me := h.meOf(avery); len(me.Organizations) != 0 || me.DefaultOrganizationSlug != nil {
		t.Fatalf("a new Platform operator has Organizations: %+v", me)
	}

	org := h.createOrg(avery, "  Contoso  ", "contoso")
	if org.Name != "Contoso" || org.Slug != "contoso" {
		t.Errorf("created %+v, want the name trimmed", org)
	}

	// The creator is its first Organization admin, and it's their Default
	// Organization, where sign-in now lands.
	me := h.meOf(avery)
	want := []api.MyOrganization{{Id: org.Id, Slug: "contoso", Name: "Contoso", Role: api.RoleAdmin}}
	if !slices.Equal(me.Organizations, want) {
		t.Errorf("organizations = %+v, want %+v", me.Organizations, want)
	}
	if me.DefaultOrganizationSlug == nil || *me.DefaultOrganizationSlug != "contoso" {
		t.Errorf("defaultOrganizationSlug = %v, want contoso", me.DefaultOrganizationSlug)
	}
	cb := h.signIn(newBrowser(t, h.srv), "operator")
	if got := cb.Header.Get("Location"); got != h.base+"/o/contoso" {
		t.Errorf("sign-in lands on %q, want the Default Organization", got)
	}

	// A second Organization doesn't change the default.
	h.createOrg(avery, "Contoso Test", "contoso-test")
	if me := h.meOf(avery); *me.DefaultOrganizationSlug != "contoso" || len(me.Organizations) != 2 {
		t.Errorf("after a second Organization: %+v", me)
	}

	list := decode[api.OrganizationList](t, h.get(avery.Client, "/api/v1/platform/organizations"))
	if len(list.Organizations) != 2 {
		t.Errorf("platform lists %d Organizations, want 2", len(list.Organizations))
	}

	wantError(t, h.call(avery, http.MethodPost, "/api/v1/platform/organizations", api.CreateOrganizationRequest{Name: "Again", Slug: "contoso"}),
		http.StatusConflict, "slug_taken")
	if got := h.auditActions(org.Id); !slices.Equal(got, []string{"organization.created"}) {
		t.Errorf("audit = %v, want organization.created", got)
	}
	var role, actor string
	if err := h.pool.QueryRow(t.Context(), `SELECT acting_role, actor_account_id::text FROM audit_entries WHERE organization_id = $1`, org.Id).Scan(&role, &actor); err != nil {
		t.Fatal(err)
	}
	if role != "platform_operator" || actor != avery.accountID.String() {
		t.Errorf("audit actor = %s as %s, want the operator as platform_operator", actor, role)
	}
}

func TestCreateOrganizationValidatesNameAndSlug(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	for _, tc := range []struct {
		name, slug, code string
	}{
		{"   ", "blank-name", "invalid_name"},
		{"Bad slug", "Not-Lowercase", "invalid_slug"},
		{"Bad slug", "trailing-", "invalid_slug"},
		{"Bad slug", "double--hyphen", "invalid_slug"},
	} {
		wantError(t, h.call(avery, http.MethodPost, "/api/v1/platform/organizations", api.CreateOrganizationRequest{Name: tc.name, Slug: tc.slug}),
			http.StatusBadRequest, tc.code)
	}
	if n := h.count(`SELECT count(*) FROM organizations`); n != 0 {
		t.Errorf("%d Organizations created from invalid requests", n)
	}
}

func TestOnlyPlatformOperatorsUseTheConsole(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	dana := h.join(avery, "contoso", "invitee")

	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/platform/organizations"},
		{http.MethodGet, "/api/v1/platform/operators"},
		{http.MethodGet, "/api/v1/platform/audit"},
	} {
		wantError(t, h.call(dana, r.method, r.path, nil), http.StatusForbidden, "platform_operator_required")
	}
	wantError(t, h.call(dana, http.MethodPost, "/api/v1/platform/organizations", api.CreateOrganizationRequest{Name: "Mine", Slug: "mine"}),
		http.StatusForbidden, "platform_operator_required")
	wantError(t, h.call(dana, http.MethodPost, "/api/v1/platform/operators", api.GrantPlatformOperatorRequest{Upn: invitee.UPN}),
		http.StatusForbidden, "platform_operator_required")

	anon := newBrowser(t, h.srv)
	wantStatus(t, h.get(anon, "/api/v1/platform/organizations"), http.StatusUnauthorized)
	wantStatus(t, h.get(anon, "/api/v1/orgs/contoso"), http.StatusUnauthorized)
}

// Being a Platform operator grants nothing inside an Organization the
// Account isn't a member of.
func TestPlatformOperatorsGetNoAccessToOtherOrganizations(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	dana := h.join(avery, "contoso", "invitee")
	wantStatus(t, h.setRole(avery, "contoso", dana.accountID, api.RoleAdmin), http.StatusOK)
	wantStatus(t, h.call(avery, http.MethodDelete, "/api/v1/orgs/contoso/members/"+avery.accountID.String(), nil), http.StatusNoContent)

	wantError(t, h.call(avery, http.MethodGet, "/api/v1/orgs/contoso", nil), http.StatusNotFound, "organization_not_found")
	wantError(t, h.call(avery, http.MethodGet, "/api/v1/orgs/contoso/members", nil), http.StatusNotFound, "organization_not_found")
	// The same 404 as for an Organization that doesn't exist.
	wantError(t, h.call(avery, http.MethodGet, "/api/v1/orgs/no-such-org", nil), http.StatusNotFound, "organization_not_found")
	if me := h.meOf(avery); len(me.Organizations) != 0 || me.DefaultOrganizationSlug != nil {
		t.Errorf("after leaving: %+v", me)
	}
}

func TestMembersRolesAndTheLastAdmin(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	dana := h.join(avery, "contoso", "invitee")

	// The Organization admin sees the member list, with last sign-in.
	// Members neither see it (ADR-0012) nor change it.
	members := h.members(avery, "contoso")
	if len(members) != 2 {
		t.Fatalf("%d members, want 2", len(members))
	}
	for _, m := range members {
		if time.Since(m.LastSignInAt) > time.Minute {
			t.Errorf("member %s last signed in %v, want about now", m.Account.DisplayName, m.LastSignInAt)
		}
	}
	wantError(t, h.get(dana.Client, "/api/v1/orgs/contoso/members"), http.StatusForbidden, "organization_admin_required")
	wantError(t, h.setRole(dana, "contoso", dana.accountID, api.RoleAdmin), http.StatusForbidden, "organization_admin_required")
	wantError(t, h.call(dana, http.MethodDelete, "/api/v1/orgs/contoso/members/"+avery.accountID.String(), nil), http.StatusForbidden, "organization_admin_required")

	// The only Organization admin can't demote or remove themselves.
	wantError(t, h.setRole(avery, "contoso", avery.accountID, api.RoleMember), http.StatusConflict, "last_organization_admin")
	wantError(t, h.call(avery, http.MethodDelete, "/api/v1/orgs/contoso/members/"+avery.accountID.String(), nil), http.StatusConflict, "last_organization_admin")

	// Promote Dana, then Avery can step down.
	res := h.setRole(avery, "contoso", dana.accountID, api.RoleAdmin)
	wantStatus(t, res, http.StatusOK)
	if m := decode[api.Member](t, res); m.Role != api.RoleAdmin || m.Account.Id != dana.accountID {
		t.Errorf("promoted member = %+v", m)
	}
	wantStatus(t, h.setRole(dana, "contoso", avery.accountID, api.RoleMember), http.StatusOK)
	// Setting the role it already has changes nothing, and isn't audited.
	wantStatus(t, h.setRole(dana, "contoso", avery.accountID, api.RoleMember), http.StatusOK)
	wantError(t, h.setRole(dana, "contoso", dana.accountID, api.RoleMember), http.StatusConflict, "last_organization_admin")

	// Removing a member forgets the Organization as their default.
	wantStatus(t, h.call(dana, http.MethodDelete, "/api/v1/orgs/contoso/members/"+avery.accountID.String(), nil), http.StatusNoContent)
	if me := h.meOf(avery); len(me.Organizations) != 0 || me.DefaultOrganizationSlug != nil {
		t.Errorf("removed member still has the Organization: %+v", me)
	}
	if n := h.count(`SELECT count(*) FROM accounts WHERE id = $1 AND default_organization_id IS NOT NULL`, avery.accountID); n != 0 {
		t.Error("the removed member's Default Organization wasn't cleared")
	}
	wantError(t, h.call(dana, http.MethodDelete, "/api/v1/orgs/contoso/members/"+avery.accountID.String(), nil), http.StatusNotFound, "not_found")

	want := []string{"organization.created", "invitation.sent", "invitation.accepted", "member.role_changed", "member.role_changed", "member.removed"}
	if got := h.auditActions(org.Id); !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
}

func TestDefaultOrganization(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.createOrg(avery, "Fabrikam", "fabrikam")

	wantStatus(t, h.call(avery, http.MethodPut, "/api/v1/me/default-organization", api.SetDefaultOrganizationRequest{Slug: "fabrikam"}), http.StatusNoContent)
	if me := h.meOf(avery); *me.DefaultOrganizationSlug != "fabrikam" {
		t.Errorf("default = %v, want fabrikam", *me.DefaultOrganizationSlug)
	}
	cb := h.signIn(newBrowser(t, h.srv), "operator")
	if got := cb.Header.Get("Location"); got != h.base+"/o/fabrikam" {
		t.Errorf("sign-in lands on %q, want /o/fabrikam", got)
	}
	wantError(t, h.call(avery, http.MethodPut, "/api/v1/me/default-organization", api.SetDefaultOrganizationRequest{Slug: "no-such-org"}),
		http.StatusNotFound, "not_found")
}

func TestPlatformOperatorGrants(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")

	// Dana must have an Account first.
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/platform/operators", api.GrantPlatformOperatorRequest{Upn: invitee.UPN}),
		http.StatusNotFound, "not_found")
	dana := h.join(avery, "contoso", "invitee")
	if h.meOf(dana).IsPlatformOperator {
		t.Fatal("Dana is a Platform operator before any grant")
	}

	// Grant by username, ignoring case.
	res := h.call(avery, http.MethodPost, "/api/v1/platform/operators", api.GrantPlatformOperatorRequest{Upn: "  DANA@fabrikam.EXAMPLE "})
	wantStatus(t, res, http.StatusCreated)
	op := decode[api.PlatformOperator](t, res)
	if op.Account.Id != dana.accountID || op.FromConfig || op.Grant == nil || op.Grant.GrantedBy.Id != avery.accountID {
		t.Errorf("granted %+v", op)
	}
	// It takes effect on the existing session.
	if !h.meOf(dana).IsPlatformOperator {
		t.Error("Dana isn't a Platform operator after the grant")
	}
	wantStatus(t, h.get(dana.Client, "/api/v1/platform/operators"), http.StatusOK)
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/platform/operators", api.GrantPlatformOperatorRequest{Upn: invitee.UPN}),
		http.StatusConflict, "already_platform_operator")
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/platform/operators", api.GrantPlatformOperatorRequest{Upn: operator.UPN}),
		http.StatusConflict, "already_platform_operator")

	ops := decode[api.PlatformOperatorList](t, h.get(avery.Client, "/api/v1/platform/operators")).Operators
	byID := map[string]api.PlatformOperator{}
	for _, o := range ops {
		byID[o.Account.Id.String()] = o
	}
	if a := byID[avery.accountID.String()]; !a.FromConfig || a.Grant != nil {
		t.Errorf("Avery = %+v, want from config with no grant", a)
	}
	if d := byID[dana.accountID.String()]; d.FromConfig || d.Grant == nil {
		t.Errorf("Dana = %+v, want a grant, not config", d)
	}

	// Config-listed operators can't be revoked in the app, and nobody can
	// revoke themselves.
	wantError(t, h.call(dana, http.MethodDelete, "/api/v1/platform/operators/"+avery.accountID.String(), nil), http.StatusConflict, "platform_operator_from_config")
	wantError(t, h.call(dana, http.MethodDelete, "/api/v1/platform/operators/"+dana.accountID.String(), nil), http.StatusConflict, "cannot_revoke_self")

	wantStatus(t, h.call(avery, http.MethodDelete, "/api/v1/platform/operators/"+dana.accountID.String(), nil), http.StatusNoContent)
	if h.meOf(dana).IsPlatformOperator {
		t.Error("Dana is still a Platform operator after revocation")
	}
	wantStatus(t, h.get(dana.Client, "/api/v1/platform/operators"), http.StatusForbidden)
	wantError(t, h.call(avery, http.MethodDelete, "/api/v1/platform/operators/"+dana.accountID.String(), nil), http.StatusNotFound, "not_found")

	page := decode[api.AuditPage](t, h.get(avery.Client, "/api/v1/platform/audit"))
	var actions []string
	for _, e := range page.Entries {
		actions = append(actions, e.Action)
		if e.Action == "platform_operator.granted" && (e.OrganizationId != nil || e.Target.Id != dana.accountID.String() || e.ActingRole != "platform_operator") {
			t.Errorf("grant entry = %+v", e)
		}
	}
	if want := []string{"platform_operator.revoked", "platform_operator.granted", "organization.created"}; !slices.Equal(actions, want) {
		t.Errorf("platform audit = %v, want %v", actions, want)
	}
}

func TestAuditLogPagination(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	for i := range 4 {
		h.invite(avery, "contoso", "someone"+string(rune('a'+i))+"@contoso.example")
	}
	// 5 entries: the creation and 4 Invitations.
	var all []api.AuditEntry
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("pagination doesn't end")
		}
		path := "/api/v1/orgs/contoso/audit?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		page := decode[api.AuditPage](t, h.get(avery.Client, path))
		all = append(all, page.Entries...)
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if len(all) != 5 || all[0].Action != "invitation.sent" || all[4].Action != "organization.created" {
		t.Errorf("paged through %d entries, newest first: %+v", len(all), all)
	}
	if all[0].Details["email"] != "someoned@contoso.example" || all[0].Actor.Account == nil || all[0].Actor.Account.DisplayName != operator.DisplayName {
		t.Errorf("newest entry = %+v", all[0])
	}

	h2 := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	b := h2.signedIn("operator")
	for _, q := range []string{"limit=0", "limit=101", "cursor=abc", "cursor=0"} {
		wantStatus(t, h2.get(b.Client, "/api/v1/orgs/contoso/audit?"+q), http.StatusBadRequest)
	}
}
