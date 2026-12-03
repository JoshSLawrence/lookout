package httpapi_test

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/optout"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Organization admin email's extra addresses: mailboxes with no Account
// that Organization admins add to the email Lookout sends every
// Organization admin, each getting the groups of it switched on for it.

const (
	adminEmailPath          = "/api/v1/orgs/contoso/organization-admin-email"
	adminEmailAddressesPath = adminEmailPath + "/addresses"
)

func adminEmailAddressPath(id uuid.UUID) string { return adminEmailAddressesPath + "/" + id.String() }

func (h *harness) addAdminEmailAddress(b *browser, address string, receives *api.OrganizationAdminEmailReceives) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, adminEmailAddressesPath, api.AddOrganizationAdminExtraAddressRequest{Address: address, Receives: receives})
}

// adminEmail is who gets Organization admin email, as b sees it.
func (h *harness) adminEmail(b *browser) api.OrganizationAdminEmail {
	h.t.Helper()
	res := h.call(b, http.MethodGet, adminEmailPath, nil)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.OrganizationAdminEmail](h.t, res)
}

// adminEmailEntries are Organization admin email's extra address audit
// entries, oldest first, as "action address role details".
func (h *harness) adminEmailEntries(orgID uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT action, details->>'address', acting_role,
			coalesce(details->>'receives', (details->'from')::text || ' → ' || (details->'to')::text)
		FROM audit_entries
		WHERE action LIKE 'organization.admin_extra_address_%' AND organization_id = $1 AND target_type = 'organization' AND target_id = $2
		  AND team_id IS NULL ORDER BY id`, orgID, orgID.String())
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var action, address, role, details string
		if err := rows.Scan(&action, &address, &role, &details); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, action+" "+address+" "+role+" "+details)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// TestOrganizationAdminExtraAddresses: an Organization admin adds an extra
// address to Organization admin email, getting only Needs attention unless
// they choose otherwise, and it gets one first notice saying what it gets
// and who can remove it, naming no one; they switch its groups and remove
// it. Each change is audited, against the Organization and no Team, and
// saving the same switches again records nothing. Lookout refuses what a
// Team's extra addresses refuse, in the same order, and a 21st; a notice
// from another list in the last day means none from this one; and an
// address that is now an Organization admin's own is Blocked.
func TestOrganizationAdminExtraAddresses(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h

	x := h.adminEmail(o.avery)
	if len(x.ExtraAddresses) != 0 || x.ExtraAddressLimit != extraaddress.MaxPerOrganizationAdmins || x.AllowedDomains.AnyDomain ||
		!slices.Equal(x.AllowedDomains.Domains, []string{"contoso.example"}) {
		t.Fatalf("before any: %+v", x)
	}

	res := h.addAdminEmailAddress(o.avery, "  Lookout-Admins@contoso.example ", nil)
	wantStatus(t, res, http.StatusCreated)
	added := decode[api.OrganizationAdminExtraAddressAdded](t, res)
	a := added.ExtraAddress
	if a.Address != "Lookout-Admins@contoso.example" || a.Receives != (api.OrganizationAdminEmailReceives{Attention: true}) ||
		!added.NoticeSent || a.Blocked != nil || a.LastDelivery != nil {
		t.Fatalf("added %+v", added)
	}
	if x = h.adminEmail(o.avery); len(x.ExtraAddresses) != 1 || x.ExtraAddresses[0].Id != a.Id {
		t.Fatalf("after adding: %+v", x)
	}

	// The notice says an Organization admin added it, what it gets and who
	// can remove it, and never who added it by name.
	msgs := h.messagesTo(0, a.Address)
	if len(msgs) != 1 || msgs[0].Subject != "This address now gets Contoso's Organization admin email from Lookout" {
		t.Fatalf("notices: %+v", msgs)
	}
	for _, want := range []string{
		"An Organization admin of Contoso added Lookout-Admins@contoso.example to the email Lookout sends to every Organization admin of Contoso.",
		"Routine updates Off", "Needs attention On", "Claim requests Off",
		"because an Organization admin of Contoso added this address to Contoso’s Organization admin email.",
		"To stop these emails, ask an Organization admin of Contoso to remove it.",
	} {
		if !strings.Contains(flatText(msgs[0].Text), want) {
			t.Errorf("the notice doesn't say %q:\n%s", want, msgs[0].Text)
		}
	}
	avery, _ := h.accountOf(o.avery)
	if strings.Contains(msgs[0].Text, avery) || strings.Contains(msgs[0].HTML, avery) {
		t.Errorf("the notice names %s", avery)
	}
	if got := h.adminEmail(o.avery).ExtraAddresses[0].LastDelivery; got == nil || got.Status != api.ExtraAddressDeliveryStatusSent {
		t.Errorf("last delivery: %+v, want the notice, sent", got)
	}

	for _, tc := range []struct {
		name, address string
		status        int
		code          string
	}{
		{"not an address", "lookout-admins", http.StatusBadRequest, "invalid_address"},
		{"a display name", "Admins <admins@contoso.example>", http.StatusBadRequest, "invalid_address"},
		{"a zero-width space", "lookout\u200b-admins@contoso.example", http.StatusBadRequest, "invalid_address"},
		{"already listed, in other case", "lookout-admins@CONTOSO.example", http.StatusConflict, "already_listed"},
		{"a member's email", "Blake@contoso.example", http.StatusConflict, "is_organization_member"},
		{"a member's email with a +tag", "blake+admins@contoso.example", http.StatusConflict, "is_organization_member"},
		// The domain first, as for a Team's.
		{"a member's address outside the domain", "dana@fabrikam.example", http.StatusBadRequest, "domain_not_allowed"},
		{"outside the sender's domain", "ops@fabrikam.example", http.StatusBadRequest, "domain_not_allowed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, h.addAdminEmailAddress(o.avery, tc.address, nil), tc.status, tc.code)
		})
	}

	// The refusal says why they should be an Organization admin instead.
	res = h.addAdminEmailAddress(o.avery, "Blake@contoso.example", nil)
	if msg, want := decode[api.Error](t, res).Message,
		"Blake@contoso.example is an Organization member. Make them an Organization admin instead, so they choose what they get for themselves."; msg != want {
		t.Errorf("is_organization_member says %q, want %q", msg, want)
	}

	// Every group, then the same again. A body that leaves one out is
	// refused, as TestRequestBodiesNeedEveryRequiredBoolean checks.
	every := api.OrganizationAdminEmailReceives{Routine: true, Attention: true, ClaimRequests: true}
	res = h.call(o.avery, http.MethodPatch, adminEmailAddressPath(a.Id), every)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.OrganizationAdminExtraAddress](t, res); got.Receives != every || got.Id != a.Id {
		t.Errorf("after changing: %+v", got)
	}
	wantStatus(t, h.call(o.avery, http.MethodPatch, adminEmailAddressPath(a.Id), every), http.StatusOK)
	wantError(t, h.call(o.avery, http.MethodPatch, adminEmailAddressPath(uuid.New()), every), http.StatusNotFound, "extra_address_not_found")

	wantStatus(t, h.call(o.avery, http.MethodDelete, adminEmailAddressPath(a.Id), nil), http.StatusNoContent)
	wantError(t, h.call(o.avery, http.MethodDelete, adminEmailAddressPath(a.Id), nil), http.StatusNotFound, "extra_address_not_found")
	if x = h.adminEmail(o.avery); len(x.ExtraAddresses) != 0 {
		t.Errorf("after removing it: %+v", x)
	}

	// Added again the same day, with its groups chosen, it isn't told
	// twice; nor is an address the Organization digest told today.
	claims := api.OrganizationAdminEmailReceives{ClaimRequests: true}
	res = h.addAdminEmailAddress(o.avery, "lookout-admins@contoso.example", &claims)
	wantStatus(t, res, http.StatusCreated)
	if again := decode[api.OrganizationAdminExtraAddressAdded](t, res); again.NoticeSent || again.ExtraAddress.Receives != claims {
		t.Errorf("added again: %+v", again)
	}
	wantStatus(t, h.addOrgExtraAddress(o.avery, "service-desk@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	res = h.addAdminEmailAddress(o.avery, "Service-Desk@contoso.example", nil)
	wantStatus(t, res, http.StatusCreated)
	if fromDigest := decode[api.OrganizationAdminExtraAddressAdded](t, res); fromDigest.NoticeSent {
		t.Errorf("an address the Organization digest told today is told again: %+v", fromDigest)
	}
	if n := h.notices("lookout-admins@contoso.example") + h.notices("service-desk@contoso.example"); n != 2 {
		t.Errorf("%d first notices, want 2", n)
	}

	const (
		attentionOnly = `{"routine": false, "attention": true, "claimRequests": false}`
		everything    = `{"routine": true, "attention": true, "claimRequests": true}`
		claimsOnly    = `{"routine": false, "attention": false, "claimRequests": true}`
	)
	if got, want := h.adminEmailEntries(o.orgID), []string{
		"organization.admin_extra_address_added Lookout-Admins@contoso.example organization_admin " + attentionOnly,
		"organization.admin_extra_address_changed Lookout-Admins@contoso.example organization_admin " + attentionOnly + " → " + everything,
		"organization.admin_extra_address_removed Lookout-Admins@contoso.example organization_admin " + everything,
		"organization.admin_extra_address_added lookout-admins@contoso.example organization_admin " + claimsOnly,
		"organization.admin_extra_address_added Service-Desk@contoso.example organization_admin " + attentionOnly,
	}; !slices.Equal(got, want) {
		t.Errorf("audit:\n%q\nwant\n%q", got, want)
	}

	// An address that is now an Organization admin's own is Blocked: the
	// admin path reaches them, under their own choices.
	h.exec(`WITH a AS (INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email)
			VALUES (gen_random_uuid(), gen_random_uuid(), 'Service Desk', 'service-desk@contoso.example') RETURNING id)
		INSERT INTO organization_members (organization_id, account_id, role) SELECT $1, id, 'admin' FROM a`, o.orgID)
	for _, a := range h.adminEmail(o.avery).ExtraAddresses {
		blocked := a.Blocked != nil && *a.Blocked == api.OrganizationAdminExtraAddressBlockedOrganizationAdmin
		if blocked != strings.EqualFold(a.Address, "service-desk@contoso.example") {
			t.Errorf("%s: blocked %+v", a.Address, a.Blocked)
		}
	}

	// At most 20.
	for i := len(h.adminEmail(o.avery).ExtraAddresses); i < extraaddress.MaxPerOrganizationAdmins; i++ {
		h.exec(`INSERT INTO organization_admin_extra_addresses (organization_id, address, address_key) VALUES ($1, $2, $2)`,
			o.orgID, fmt.Sprintf("list-%d@contoso.example", i))
	}
	res = h.addAdminEmailAddress(o.avery, "one-more@contoso.example", nil)
	wantError(t, res, http.StatusConflict, "limit_reached")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Organization admin email can have 20 extra addresses") {
		t.Errorf("message: %s", msg)
	}

	// Narrowing the Allowed domains counts them among those it would
	// block, and with none, every one is blocked and none may be added.
	before := decode[api.ExtraAddressSettingsChange](t, h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{
		Domains: []string{"contoso.example"}, DryRun: new(true),
	}))
	res = h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{Domains: []string{"fabrikam.example"}, DryRun: new(true)})
	wantStatus(t, res, http.StatusOK)
	onLists := h.count(`SELECT (SELECT count(*) FROM team_extra_addresses WHERE organization_id = $1)
		+ (SELECT count(*) FROM organization_digest_extra_addresses WHERE organization_id = $1)
		+ (SELECT count(*) FROM organization_admin_extra_addresses WHERE organization_id = $1)
		+ (SELECT count(*) FROM rotation_bindings b, unnest(b.extra_recipients) r WHERE b.organization_id = $1)`, o.orgID)
	if c := decode[api.ExtraAddressSettingsChange](t, res); before.WouldBlock != 0 || c.WouldBlock != onLists || onLists < extraaddress.MaxPerOrganizationAdmins {
		t.Errorf("allowing only fabrikam.example would block %d, want every one of the %d on lists", c.WouldBlock, onLists)
	}
	h.exec(`DELETE FROM organization_admin_extra_addresses WHERE address LIKE 'list-%'`)
	h.exec(`UPDATE organizations SET extra_address_domains = '{}' WHERE id = $1`, o.orgID)
	wantError(t, h.addAdminEmailAddress(o.avery, "ops@contoso.example", nil), http.StatusConflict, "no_allowed_domains")
	for _, a := range h.adminEmail(o.avery).ExtraAddresses {
		if a.Blocked == nil {
			t.Errorf("with no Allowed domains, %s isn't blocked: %+v", a.Address, a)
		}
	}
}

// TestOrganizationAdminExtraAddressesAreForAdmins: nobody but an
// Organization admin sees Organization admin email's extra addresses, or
// changes them: not a Team owner, not a member.
func TestOrganizationAdminExtraAddressesAreForAdmins(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.addAdminEmailAddress(o.avery, "lookout-admins@contoso.example", nil), http.StatusCreated)
	x := h.adminEmail(o.avery).ExtraAddresses[0]
	every := api.OrganizationAdminEmailReceives{Routine: true, Attention: true, ClaimRequests: true}

	for _, b := range []*browser{o.blake, o.dana} {
		wantError(t, h.call(b, http.MethodGet, adminEmailPath, nil), http.StatusForbidden, "organization_admin_required")
		wantError(t, h.addAdminEmailAddress(b, "list@contoso.example", nil), http.StatusForbidden, "organization_admin_required")
		wantError(t, h.call(b, http.MethodPatch, adminEmailAddressPath(x.Id), every), http.StatusForbidden, "organization_admin_required")
		wantError(t, h.call(b, http.MethodDelete, adminEmailAddressPath(x.Id), nil), http.StatusForbidden, "organization_admin_required")
		for _, path := range []string{organizationDigestPath, teamEmailOf(o.payments.Id), teamPath("contoso", o.payments.Id) + "/activity"} {
			if body := string(h.call(b, http.MethodGet, path, nil).Body); strings.Contains(body, "lookout-admins") {
				t.Errorf("%s names the extra address to a member: %s", path, body)
			}
		}
	}
	// The services refuse members themselves, whatever the router lets
	// through.
	m := tenancy.Membership{AccountID: o.blake.accountID, OrgID: o.orgID, Slug: "contoso", Name: "Contoso", Role: tenancy.RoleMember}
	service := extraaddress.New(h.pool, h.recorder)
	if _, err := service.OrganizationAdminEmail(t.Context(), m); !errors.Is(err, tenancy.ErrForbidden) {
		t.Error("the service lets a member list Organization admin email's extra addresses")
	}
	if _, err := service.AddToOrganizationAdminEmail(t.Context(), m, "list@contoso.example", optout.AdminReceives{Attention: true}); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("the service lets a member add an extra address to Organization admin email: %v", err)
	}
	if _, err := service.ChangeOrganizationAdminAddress(t.Context(), m, x.Id, optout.AdminReceives{}); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("the service lets a member change one: %v", err)
	}
	if err := service.RemoveFromOrganizationAdminEmail(t.Context(), m, x.Id); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("the service lets a member remove one: %v", err)
	}
}
