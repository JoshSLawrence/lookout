package httpapi_test

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/optout"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Organization admins' Opt-outs of Organization admin email: each admin
// chooses which of its three groups they get, and every admin sees
// everyone's, by name, a page at a time.

const (
	myAdminEmailPath      = adminEmailPath + "/me"
	adminEmailChoicesPath = adminEmailPath + "/choices"
)

// adminEmailOrg is Contoso with Avery and Blake as its Organization admins,
// and Dana as a plain member.
type adminEmailOrg struct {
	h                  *harness
	orgID              uuid.UUID
	avery, blake, dana *browser
}

func newAdminEmailOrg(t *testing.T) *adminEmailOrg {
	t.Helper()
	h := newHarness(t, harnessOptions{})
	o := &adminEmailOrg{h: h, avery: h.signedIn("operator")}
	o.orgID = h.createOrg(o.avery, "Contoso", "contoso").Id
	o.blake = h.join(o.avery, "contoso", "member")
	o.dana = h.join(o.avery, "contoso", "invitee")
	wantStatus(t, h.setRole(o.avery, "contoso", o.blake.accountID, api.RoleAdmin), http.StatusOK)
	return o
}

// myAdminEmail is what b gets of Organization admin email.
func (h *harness) myAdminEmail(b *browser) api.OrganizationAdminEmailReceives {
	h.t.Helper()
	res := h.call(b, http.MethodGet, myAdminEmailPath, nil)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.MyOrganizationAdminEmail](h.t, res).Receives
}

// adminOptOutEntries are the organization.admin_email_opt_out_changed
// entries of the Organization, oldest first, as "role group receiving".
func (h *harness) adminOptOutEntries(orgID uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT acting_role, details->>'group', details->>'receiving'
		FROM audit_entries
		WHERE action = 'organization.admin_email_opt_out_changed' AND organization_id = $1
		  AND target_type = 'organization' AND target_id = $2 AND team_id IS NULL
		ORDER BY id`, orgID, orgID.String())
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var role, group, receiving string
		if err := rows.Scan(&role, &group, &receiving); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, role+" "+group+" "+receiving)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// TestOrganizationAdminEmailOptOut: an Organization admin starts with
// every group of Organization admin email on, turns one off, and back on.
// Each group that changes is audited against the Organization, as the
// admin; saving the same choices again records nothing. The counts follow,
// and every admin sees each admin's choices, by name.
func TestOrganizationAdminEmailOptOut(t *testing.T) {
	parallel(t)
	o := newAdminEmailOrg(t)
	h := o.h
	every := api.OrganizationAdminEmailReceives{Routine: true, Attention: true, ClaimRequests: true}
	if got := h.myAdminEmail(o.avery); got != every {
		t.Fatalf("before choosing: %+v, want every group", got)
	}
	x := h.adminEmail(o.avery)
	if x.Admins != 2 || x.Receiving != (api.OrganizationAdminEmailCounts{Routine: 2, Attention: 2, ClaimRequests: 2}) {
		t.Fatalf("before choosing: %d admins, %+v", x.Admins, x.Receiving)
	}

	noAttention := api.OrganizationAdminEmailReceives{Routine: true, ClaimRequests: true}
	res := h.call(o.avery, http.MethodPut, myAdminEmailPath, noAttention)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.MyOrganizationAdminEmail](t, res).Receives; got != noAttention {
		t.Errorf("after turning Needs attention off: %+v", got)
	}
	wantStatus(t, h.call(o.avery, http.MethodPut, myAdminEmailPath, noAttention), http.StatusOK)
	if got := h.myAdminEmail(o.avery); got != noAttention {
		t.Errorf("read back: %+v", got)
	}
	// Blake's are his own.
	if got := h.myAdminEmail(o.blake); got != every {
		t.Errorf("Blake's, after Avery's change: %+v", got)
	}
	x = h.adminEmail(o.blake)
	if x.Admins != 2 || x.Receiving != (api.OrganizationAdminEmailCounts{Routine: 2, Attention: 1, ClaimRequests: 2}) {
		t.Errorf("after Avery's Opt-out: %d admins, %+v", x.Admins, x.Receiving)
	}

	// Blake sees both, by name.
	res = h.call(o.blake, http.MethodGet, adminEmailChoicesPath, nil)
	wantStatus(t, res, http.StatusOK)
	list := decode[api.OrganizationAdminEmailChoiceList](t, res)
	want := []api.OrganizationAdminEmailChoice{
		{Account: api.AccountName{Id: o.avery.accountID, DisplayName: "Avery Operator"}, Receives: noAttention},
		{Account: api.AccountName{Id: o.blake.accountID, DisplayName: "Blake Member"}, Receives: every},
	}
	if !slices.Equal(list.Choices, want) || list.Total != 2 || list.NextCursor != nil {
		t.Errorf("choices: %+v", list)
	}

	// Everything off, which nothing refuses, then everything on.
	wantStatus(t, h.call(o.avery, http.MethodPut, myAdminEmailPath, api.OrganizationAdminEmailReceives{}), http.StatusOK)
	wantStatus(t, h.call(o.avery, http.MethodPut, myAdminEmailPath, every), http.StatusOK)
	if got := h.myAdminEmail(o.avery); got != every {
		t.Errorf("after turning everything on: %+v", got)
	}
	if got, want := h.adminOptOutEntries(o.orgID), []string{
		"organization_admin attention false",
		"organization_admin routine false",
		"organization_admin claim_requests false",
		"organization_admin routine true",
		"organization_admin attention true",
		"organization_admin claim_requests true",
	}; !slices.Equal(got, want) {
		t.Errorf("audit:\n%q\nwant\n%q", got, want)
	}
	if n := h.count(`SELECT count(*) FROM organization_admin_email_opt_outs`); n != 0 {
		t.Errorf("%d Opt-outs left after turning everything on", n)
	}
}

// TestOrganizationAdminEmailOptOutIsForAdmins: a member has no Opt-outs of
// Organization admin email, and can't read anyone's: the router refuses
// them, and so does the service, whatever the router lets through.
func TestOrganizationAdminEmailOptOutIsForAdmins(t *testing.T) {
	parallel(t)
	o := newAdminEmailOrg(t)
	h := o.h
	wantError(t, h.call(o.dana, http.MethodGet, myAdminEmailPath, nil), http.StatusForbidden, "organization_admin_required")
	wantError(t, h.call(o.dana, http.MethodPut, myAdminEmailPath, api.OrganizationAdminEmailReceives{}), http.StatusForbidden,
		"organization_admin_required")
	wantError(t, h.call(o.dana, http.MethodGet, adminEmailChoicesPath, nil), http.StatusForbidden, "organization_admin_required")

	m := tenancy.Membership{AccountID: o.dana.accountID, OrgID: o.orgID, Slug: "contoso", Name: "Contoso", Role: tenancy.RoleMember}
	service := optout.New(h.pool)
	if _, err := service.AdminMine(t.Context(), m); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("the service reads a member's: %v", err)
	}
	if _, err := service.AdminReceiving(t.Context(), m); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("the service counts for a member: %v", err)
	}
	if _, err := service.AdminChoices(t.Context(), m, optout.AdminChoiceFilter{Limit: 25}); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("the service lists the choices for a member: %v", err)
	}
	// A membership read as an admin's, of someone who isn't one any more:
	// the service checks again under the Organization's lock.
	m.Role = tenancy.RoleAdmin
	if _, err := service.SetAdminMine(t.Context(), m, optout.AdminReceives{}); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("the service saves an Opt-out for a member: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM organization_admin_email_opt_outs`); n != 0 {
		t.Errorf("%d Opt-outs saved for a member", n)
	}
}

// TestOrganizationAdminEmailOptOutsEndWithTheRole: an Organization admin
// made a member loses their Opt-outs, which the role change's audit entry
// lists, and made an admin again starts with every group on. A role
// change with none to end says nothing of them. Leaving the Organization
// ends them too.
func TestOrganizationAdminEmailOptOutsEndWithTheRole(t *testing.T) {
	parallel(t)
	o := newAdminEmailOrg(t)
	h := o.h
	wantStatus(t, h.call(o.blake, http.MethodPut, myAdminEmailPath, api.OrganizationAdminEmailReceives{Routine: true}), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM organization_admin_email_opt_outs WHERE account_id = $1`, o.blake.accountID); n != 2 {
		t.Fatalf("%d Opt-outs, want 2", n)
	}

	ended := func() []string {
		t.Helper()
		var out []string
		if err := h.pool.QueryRow(t.Context(), `SELECT coalesce(array(SELECT jsonb_array_elements_text(details->'adminEmailOptOutsEnded')), '{}')
			FROM audit_entries WHERE action = 'member.role_changed' AND target_id = $1 ORDER BY id DESC LIMIT 1`,
			o.blake.accountID.String()).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	hasKey := func() bool {
		t.Helper()
		return h.count(`SELECT count(*) FROM (SELECT details FROM audit_entries WHERE action = 'member.role_changed' AND target_id = $1
			ORDER BY id DESC LIMIT 1) e WHERE e.details ? 'adminEmailOptOutsEnded'`, o.blake.accountID.String()) == 1
	}

	wantStatus(t, h.setRole(o.avery, "contoso", o.blake.accountID, api.RoleMember), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM organization_admin_email_opt_outs WHERE account_id = $1`, o.blake.accountID); n != 0 {
		t.Errorf("%d Opt-outs left after being made a member", n)
	}
	if got, want := ended(), []string{"attention", "claim_requests"}; !slices.Equal(got, want) {
		t.Errorf("the role change lists %q, want %q", got, want)
	}

	wantStatus(t, h.setRole(o.avery, "contoso", o.blake.accountID, api.RoleAdmin), http.StatusOK)
	if hasKey() {
		t.Error("being made an admin says Opt-outs ended")
	}
	every := api.OrganizationAdminEmailReceives{Routine: true, Attention: true, ClaimRequests: true}
	if got := h.myAdminEmail(o.blake); got != every {
		t.Errorf("made an admin again: %+v, want every group", got)
	}
	// With none to end, a role change says nothing of them.
	wantStatus(t, h.setRole(o.avery, "contoso", o.blake.accountID, api.RoleMember), http.StatusOK)
	if hasKey() {
		t.Error("a role change with no Opt-outs to end lists some")
	}

	// Leaving the Organization ends them, by the table's foreign key.
	wantStatus(t, h.call(o.avery, http.MethodPut, myAdminEmailPath, api.OrganizationAdminEmailReceives{}), http.StatusOK)
	wantStatus(t, h.setRole(o.avery, "contoso", o.blake.accountID, api.RoleAdmin), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodDelete, "/api/v1/orgs/contoso/members/"+o.avery.accountID.String(), nil), http.StatusNoContent)
	if n := h.count(`SELECT count(*) FROM organization_admin_email_opt_outs`); n != 0 {
		t.Errorf("%d Opt-outs left after leaving the Organization", n)
	}
}

// TestOrganizationAdminEmailChoicesPage: the choices come a page at a
// time, by name, with every Organization admin counted, those with no
// address included; a plain member isn't one of them. A limit out of
// bounds, or a cursor Lookout didn't give out, is refused.
func TestOrganizationAdminEmailChoicesPage(t *testing.T) {
	parallel(t)
	o := newAdminEmailOrg(t)
	h := o.h
	// Five more admins, one with no address, named to sort among Avery and
	// Blake, ignoring case and accents.
	for _, name := range []string{"ángela Ríos", "Bea Nobody", "carmen Ortiz", "Zoë Quinn", "aaron Ng"} {
		email := any(nil)
		if name != "Bea Nobody" {
			email = fmt.Sprintf("%s@contoso.example", uuid.NewString())
		}
		h.exec(`WITH a AS (INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email)
				VALUES (gen_random_uuid(), gen_random_uuid(), $2, $3) RETURNING id)
			INSERT INTO organization_members (organization_id, account_id, role) SELECT $1, id, 'admin' FROM a`, o.orgID, name, email)
	}
	var names []string
	cursor := ""
	for page := 0; ; page++ {
		path := adminEmailChoicesPath + "?limit=3"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		res := h.call(o.avery, http.MethodGet, path, nil)
		wantStatus(t, res, http.StatusOK)
		list := decode[api.OrganizationAdminEmailChoiceList](t, res)
		if list.Total != 7 {
			t.Errorf("page %d: total %d, want 7", page, list.Total)
		}
		for _, c := range list.Choices {
			names = append(names, c.Account.DisplayName)
		}
		if list.NextCursor == nil {
			break
		}
		if page > 3 {
			t.Fatal("too many pages")
		}
		cursor = *list.NextCursor
	}
	if want := []string{"aaron Ng", "ángela Ríos", "Avery Operator", "Bea Nobody", "Blake Member", "carmen Ortiz", "Zoë Quinn"}; !slices.Equal(names, want) {
		t.Errorf("choices by name: %q, want %q", names, want)
	}
	// Every one of the 7 is counted, but Lookout can email only 6 of them.
	if x := h.adminEmail(o.avery); x.Admins != 6 || x.Receiving.Attention != 6 {
		t.Errorf("counts: %d admins, %+v", x.Admins, x.Receiving)
	}

	// Requests the spec refuses, from a harness that sends them.
	raw := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	b := raw.browserFor(o.avery.accountID)
	for _, q := range []string{"limit=0", "limit=101", "limit=ten"} {
		wantError(t, raw.get(b.Client, adminEmailChoicesPath+"?"+q), http.StatusBadRequest, "bad_request")
	}
	wantError(t, raw.get(b.Client, adminEmailChoicesPath+"?cursor=bm90LWEtY3Vyc29y"), http.StatusBadRequest, "invalid_cursor")
}
