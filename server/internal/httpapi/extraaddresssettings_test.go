package httpapi_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
)

const extraAddressSettingsPath = "/api/v1/orgs/contoso/extra-address-settings"

// extraSettings is the Organization's settings for its extra addresses, as
// b sees them.
func (h *harness) extraSettings(b *browser) api.ExtraAddressSettings {
	h.t.Helper()
	res := h.call(b, http.MethodGet, extraAddressSettingsPath, nil)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.ExtraAddressSettings](h.t, res)
}

// setExtraSettings changes the Organization's settings for its extra
// addresses as b, from the version they're at now.
func (h *harness) setExtraSettings(b *browser, req api.SetExtraAddressSettingsRequest) *response {
	h.t.Helper()
	req.Version = h.count(`SELECT extra_address_settings_version FROM organizations WHERE slug = 'contoso'`)
	return h.call(b, http.MethodPut, extraAddressSettingsPath, req)
}

// settingsEntries are the Organization's extra address settings audit
// entries, oldest first, as "from → to, blocked n".
func (h *harness) settingsEntries(orgID uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT details->'from'->>'domains', details->'to'->>'domains', details->>'blocked', acting_role
		FROM audit_entries WHERE action = 'organization.extra_address_settings_changed' AND organization_id = $1
		  AND target_type = 'organization' AND target_id = $2 AND team_id IS NULL ORDER BY id`, orgID, orgID.String())
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var from, to, blocked, role string
		if err := rows.Scan(&from, &to, &blocked, &role); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s → %s, blocked %s, %s", from, to, blocked, role))
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// setAddresses gives an Account a known email address and UPN.
func (h *harness) setAddresses(b *browser, email, upn string) {
	h.t.Helper()
	h.exec(`UPDATE accounts SET email = $2, upn = $3 WHERE id = $1`, b.accountID, email, upn)
}

// TestExtraAddressSettings: an Organization's Allowed domains start as its
// Mail connection's sender domain, and an Organization admin replaces
// them, choosing from the domains its members use or Any domain, and sets
// a Notification contact. A dry run says how many extra addresses, on
// Teams, the Organization digest and Rotation bindings, a change would
// block, and saves nothing; a save is audited, with what it blocked, and
// saving the same again records nothing. Blocked addresses stay listed,
// marked, and adding is checked against the new domains: exactly, ignoring
// case, with no subdomains, and none at all when there are no domains.
func TestExtraAddressSettings(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	h.setAddresses(o.avery, "avery@contoso.example", "avery@contoso.onmicrosoft.example")
	h.setAddresses(o.blake, "Blake@Fabrikam.example", "blake@contoso.onmicrosoft.example")
	h.setAddresses(o.dana, "dana@contoso.example", "dana_gmail.example#EXT#@contoso.onmicrosoft.example")

	s := h.extraSettings(o.avery)
	wantSuggestions := []api.ExtraAddressDomainSuggestion{
		{Domain: "contoso.onmicrosoft.example", Members: 3}, {Domain: "contoso.example", Members: 2}, {Domain: "fabrikam.example", Members: 1},
	}
	if s.AnyDomain || !slices.Equal(s.Domains, []string{"contoso.example"}) || s.NotificationContact != nil ||
		s.SenderDomain == nil || *s.SenderDomain != "contoso.example" || !slices.Equal(s.Suggestions, wantSuggestions) {
		t.Fatalf("to start: %+v", s)
	}

	// One extra address on a Team, one on the Organization digest and one
	// on a Rotation binding, each in the sender's domain.
	wantStatus(t, h.addExtraAddress(o.blake, o.payments.Id, "it@contoso.example", nil), http.StatusCreated)
	wantStatus(t, h.addOrgExtraAddress(o.avery, "leadership@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		AdoptCurrentValue: new(true), ExtraRecipients: &api.ExtraRecipients{"vendor@contoso.example"},
	})
	wantStatus(t, res, http.StatusCreated)
	binding := decode[api.RotationBinding](t, res)
	if len(binding.BlockedExtraRecipients) != 0 {
		t.Errorf("blocked to start: %v", binding.BlockedExtraRecipients)
	}

	// What Lookout refuses, saving nothing.
	tooMany := make([]string, extraaddress.MaxAllowedDomains+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("d%d.example", i)
	}
	contact := func(s string) *string { return &s }
	for _, c := range []struct {
		name string
		req  api.SetExtraAddressSettingsRequest
		code string
	}{
		{"not a domain", api.SetExtraAddressSettingsRequest{Domains: []string{"contoso example"}}, "invalid_domain"},
		{"an address", api.SetExtraAddressSettingsRequest{Domains: []string{"ops@contoso.example"}}, "invalid_domain"},
		{"a wildcard", api.SetExtraAddressSettingsRequest{Domains: []string{"*.contoso.example"}}, "invalid_domain"},
		{"an empty label", api.SetExtraAddressSettingsRequest{Domains: []string{"contoso..example"}}, "invalid_domain"},
		{"a hyphen at the end of a label", api.SetExtraAddressSettingsRequest{Domains: []string{"contoso-.example"}}, "invalid_domain"},
		{"more than 50", api.SetExtraAddressSettingsRequest{Domains: tooMany}, "too_many_domains"},
		{"two contacts", api.SetExtraAddressSettingsRequest{Domains: []string{"contoso.example"}, NotificationContact: contact("a@contoso.example, b@contoso.example")}, "invalid_address"},
		{"a contact with a name", api.SetExtraAddressSettingsRequest{Domains: []string{"contoso.example"}, NotificationContact: contact("Admins <a@contoso.example>")}, "invalid_address"},
		{"a contact with a zero-width space", api.SetExtraAddressSettingsRequest{Domains: []string{"contoso.example"}, NotificationContact: contact("ad\u200bmins@contoso.example")}, "invalid_address"},
		// Unicode case-folding and IDNA disagree on \u0130: only ASCII will do.
		{"a dotted capital I", api.SetExtraAddressSettingsRequest{Domains: []string{"fabr\u0130kam.example"}}, "invalid_domain"},
		{"an umlaut", api.SetExtraAddressSettingsRequest{Domains: []string{"b\u00fccher.example"}}, "invalid_domain"},
		{"a full-width @", api.SetExtraAddressSettingsRequest{Domains: []string{"\uff20fabrikam.example"}}, "invalid_domain"},
		{"a contact with a full-width @", api.SetExtraAddressSettingsRequest{Domains: []string{"contoso.example"}, NotificationContact: contact("admins\uff20contoso.example")}, "invalid_address"},
		{"a contact in a domain not in ASCII", api.SetExtraAddressSettingsRequest{Domains: []string{"contoso.example"}, NotificationContact: contact("admins@fabr\u0130kam.example")}, "invalid_address"},
	} {
		t.Run(c.name, func(t *testing.T) { wantError(t, h.setExtraSettings(o.avery, c.req), http.StatusBadRequest, c.code) })
	}

	// A dry run says what allowing only fabrikam.example would block, and
	// saves nothing.
	res = h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{Domains: []string{"fabrikam.example"}, DryRun: new(true)})
	wantStatus(t, res, http.StatusOK)
	if c := decode[api.ExtraAddressSettingsChange](t, res); c.WouldBlock != 3 || !slices.Equal(c.Domains, []string{"fabrikam.example"}) {
		t.Errorf("the dry run: %+v, want 3 blocked", c)
	}
	if s := h.extraSettings(o.avery); !slices.Equal(s.Domains, []string{"contoso.example"}) {
		t.Errorf("the dry run saved %v", s.Domains)
	}
	if got := h.settingsEntries(o.orgID); len(got) != 0 {
		t.Errorf("the dry run was audited: %v", got)
	}

	// Saved, lower-cased, without a leading @ or repeats, and with a
	// Notification contact as typed, which needn't be in an Allowed domain.
	res = h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{
		Domains: []string{"@Fabrikam.Example", "fabrikam.example", " eu.contoso.example "}, NotificationContact: contact(" Lookout-Admins@tailspin.example "),
	})
	wantStatus(t, res, http.StatusOK)
	c := decode[api.ExtraAddressSettingsChange](t, res)
	if c.WouldBlock != 3 || c.AnyDomain || !slices.Equal(c.Domains, []string{"fabrikam.example", "eu.contoso.example"}) ||
		c.NotificationContact == nil || *c.NotificationContact != "Lookout-Admins@tailspin.example" {
		t.Errorf("saved: %+v", c)
	}
	s = h.extraSettings(o.avery)
	if !slices.Equal(s.Domains, []string{"fabrikam.example", "eu.contoso.example"}) || s.NotificationContact == nil ||
		*s.NotificationContact != "Lookout-Admins@tailspin.example" {
		t.Errorf("read back: %+v", s)
	}
	want := []string{`["contoso.example"] → ["fabrikam.example", "eu.contoso.example"], blocked 3, organization_admin`}
	if got := h.settingsEntries(o.orgID); !slices.Equal(got, want) {
		t.Errorf("audit entries: %q, want %q", got, want)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization.extra_address_settings_changed'
		AND details->'to'->>'notificationContact' = 'Lookout-Admins@tailspin.example' AND details->'from'->'notificationContact' = 'null'::jsonb`); n != 1 {
		t.Errorf("%d entries record the Notification contact's change, want 1", n)
	}
	// Saving the same again records nothing.
	wantStatus(t, h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{
		Domains: []string{"fabrikam.example", "eu.contoso.example"}, NotificationContact: contact("Lookout-Admins@tailspin.example"),
	}), http.StatusOK)
	if got := h.settingsEntries(o.orgID); len(got) != 1 {
		t.Errorf("saving the same again was audited: %q", got)
	}

	// Each existing address stays, marked blocked.
	if x := h.extraAddresses(o.blake, o.payments.Id); len(x) != 1 || x[0].Blocked == nil || *x[0].Blocked != api.TeamExtraAddressBlockedDomain {
		t.Errorf("the Team's: %+v", x)
	}
	if x := h.orgExtra(o.avery); len(x.Addresses) != 1 || x.Addresses[0].Blocked == nil ||
		*x.Addresses[0].Blocked != api.OrganizationDigestExtraAddressBlockedDomain ||
		!slices.Equal(x.AllowedDomains.Domains, []string{"fabrikam.example", "eu.contoso.example"}) {
		t.Errorf("the Organization digest's: %+v", x)
	}
	b := o.binding(o.hr.Id, binding.Id)
	if !slices.Equal(b.ExtraRecipients, []string{"vendor@contoso.example"}) || !slices.Equal(b.BlockedExtraRecipients, []string{"vendor@contoso.example"}) {
		t.Errorf("the binding's: %v, blocked %v", b.ExtraRecipients, b.BlockedExtraRecipients)
	}

	// Adding is checked against the new domains: exactly, ignoring case,
	// so the parent of a subdomain isn't allowed.
	res = h.addExtraAddress(o.blake, o.payments.Id, "ops@contoso.example", nil)
	wantError(t, res, http.StatusBadRequest, "domain_not_allowed")
	if msg := decode[api.Error](t, res).Message; msg != "contoso.example isn't an allowed domain for Contoso. Ask an Organization admin to add it under Administration › Email." {
		t.Errorf("message: %s", msg)
	}
	wantError(t, h.addExtraAddress(o.blake, o.payments.Id, "ops@west.eu.contoso.example", nil), http.StatusBadRequest, "domain_not_allowed")
	wantStatus(t, h.addExtraAddress(o.blake, o.payments.Id, "ops@EU.contoso.example", nil), http.StatusCreated)
	wantStatus(t, h.addExtraAddress(o.blake, o.payments.Id, "ops@fabrikam.example", nil), http.StatusCreated)
	// A member's address, ignoring a +tag, is still refused in an allowed
	// domain.
	wantError(t, h.addExtraAddress(o.blake, o.payments.Id, "blake+ops@fabrikam.example", nil), http.StatusConflict, "is_organization_member")
	// A domain that folds to an allowed one, but isn't in ASCII, is
	// refused, saying what to use instead; so is a full-width @.
	for _, a := range []string{"it@fabrİkam.example", "it@FABRİKAM.example", "it@bücher.example"} {
		res = h.addExtraAddress(o.blake, o.payments.Id, a, nil)
		wantError(t, res, http.StatusBadRequest, "invalid_address")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Use the domain's ASCII form, such as xn--bcher-kva.example") {
			t.Errorf("%s: message %s", a, msg)
		}
		wantError(t, h.addOrgExtraAddress(o.avery, a, api.OrganizationDigestExtraVersionMember), http.StatusBadRequest, "invalid_address")
	}
	wantError(t, h.addExtraAddress(o.blake, o.payments.Id, "it＠fabrikam.example", nil), http.StatusBadRequest, "invalid_address")
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = 'extra_address_added' AND addresses::text ~ '[^ -~]'`); n != 0 {
		t.Errorf("%d first notices to an address not in ASCII", n)
	}

	// Narrowing them counts only what they let through until now: the
	// three at contoso.example are blocked already, so allowing only
	// eu.contoso.example blocks ops@fabrikam.example alone.
	res = h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{Domains: []string{"eu.contoso.example"}, DryRun: new(true)})
	wantStatus(t, res, http.StatusOK)
	if c := decode[api.ExtraAddressSettingsChange](t, res); c.WouldBlock != 1 {
		t.Errorf("narrowing while some are blocked would block %d, want 1", c.WouldBlock)
	}

	// Any domain lets everything through, blocking nothing.
	res = h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{AnyDomain: true, Domains: []string{"fabrikam.example"}})
	wantStatus(t, res, http.StatusOK)
	if c := decode[api.ExtraAddressSettingsChange](t, res); c.WouldBlock != 0 || !c.AnyDomain {
		t.Errorf("Any domain: %+v", c)
	}
	wantStatus(t, h.addOrgExtraAddress(o.avery, "board@tailspin.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	for _, a := range h.extraAddresses(o.blake, o.payments.Id) {
		if a.Blocked != nil {
			t.Errorf("with Any domain, %s is blocked", a.Address)
		}
	}

	// With no domains and not Any domain, every one is blocked, and none
	// may be added. The contact is cleared with an empty one.
	res = h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{Domains: []string{}, NotificationContact: contact("")})
	wantStatus(t, res, http.StatusOK)
	if c := decode[api.ExtraAddressSettingsChange](t, res); c.WouldBlock != 6 || c.NotificationContact != nil {
		t.Errorf("no domains: %+v, want 6 blocked", c)
	}
	wantError(t, h.addExtraAddress(o.blake, o.payments.Id, "list@fabrikam.example", nil), http.StatusConflict, "no_allowed_domains")
	if s := h.extraSettings(o.avery); s.NotificationContact != nil || len(s.Domains) != 0 || s.AnyDomain {
		t.Errorf("cleared: %+v", s)
	}
}

// TestExtraAddressSettingsAreForAdmins: only Organization admins read or
// change the Allowed domains and the Notification contact.
func TestExtraAddressSettingsAreForAdmins(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	for _, b := range []*browser{o.blake, o.dana} {
		wantError(t, h.call(b, http.MethodGet, extraAddressSettingsPath, nil), http.StatusForbidden, "organization_admin_required")
		wantError(t, h.setExtraSettings(b, api.SetExtraAddressSettingsRequest{AnyDomain: true, Domains: []string{}}), http.StatusForbidden, "organization_admin_required")
		wantError(t, h.setExtraSettings(b, api.SetExtraAddressSettingsRequest{Domains: []string{}, DryRun: new(true)}), http.StatusForbidden, "organization_admin_required")
	}
	if s := h.extraSettings(o.avery); s.AnyDomain || !slices.Equal(s.Domains, []string{"contoso.example"}) {
		t.Errorf("after members tried: %+v", s)
	}
}

// TestFirstMailConnectionSeedsAllowedDomains: an Organization with no Mail
// connection has no Allowed domains, so no extra address may be added;
// saving its first Mail connection allows the sender mailbox's domain,
// unless an Organization admin chose the Allowed domains already, and
// changing it later allows nothing new.
func TestFirstMailConnectionSeedsAllowedDomains(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		name   string
		before *api.SetExtraAddressSettingsRequest
		want   []string
		any    bool
	}{
		{"none chosen", nil, []string{"contoso.example"}, false},
		{"some chosen", &api.SetExtraAddressSettingsRequest{Domains: []string{"fabrikam.example"}}, []string{"fabrikam.example"}, false},
		{"Any domain chosen", &api.SetExtraAddressSettingsRequest{AnyDomain: true, Domains: []string{}}, []string{}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := newMasterListOrg(t)
			h := o.h
			s := h.extraSettings(o.avery)
			if s.AnyDomain || len(s.Domains) != 0 || s.SenderDomain != nil {
				t.Fatalf("with no Mail connection: %+v", s)
			}
			team := h.createTeam(o.blake, "contoso", "Payments")
			wantError(t, h.addExtraAddress(o.blake, team.Id, "it@contoso.example", nil), http.StatusConflict, "no_allowed_domains")
			if c.before != nil {
				wantStatus(t, h.setExtraSettings(o.avery, *c.before), http.StatusOK)
			}
			secret := mailSecret
			wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(&secret)), http.StatusOK)
			s = h.extraSettings(o.avery)
			if s.AnyDomain != c.any || !slices.Equal(s.Domains, c.want) || s.SenderDomain == nil || *s.SenderDomain != "contoso.example" {
				t.Errorf("after the first Mail connection: %+v, want %v", s, c.want)
			}
			seeded := c.before == nil
			if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'mail_connection.created'
				AND (details->>'allowedDomainAdded')::boolean = $1`, seeded); n != 1 {
				t.Errorf("%d Mail connection entries say allowedDomainAdded %v, want 1", n, seeded)
			}

			// Changing it, or saving it again, allows nothing new.
			wantStatus(t, h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{Domains: []string{}}), http.StatusOK)
			moved := mailSettings(nil)
			moved.SenderMailbox = "lookout@fabrikam.example"
			wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", moved), http.StatusOK)
			if s := h.extraSettings(o.avery); len(s.Domains) != 0 {
				t.Errorf("a later save allowed %v", s.Domains)
			}
		})
	}
}

// TestBindingExtraAddressGuardrails: a Rotation binding's extra addresses
// are under a Team's guardrails, checked for the addresses each save adds:
// one bare address, in an Allowed domain, not an Organization member's,
// ignoring a +tag, and within the Account's additions for the hour, shared
// with Teams and the Organization digest. Each addition is audited, and
// the address gets one first notice unless it had one in the last day. An
// address saved before its domain was removed stays, blocked, and the
// binding can still be saved. An app registration default refuses what a
// binding would.
func TestBindingExtraAddressGuardrails(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	h.setAddresses(o.dana, "dana@contoso.example", "dana.upn@contoso.example")
	create := func(recipients ...string) *response {
		t.Helper()
		return o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
			AdoptCurrentValue: new(true), ExtraRecipients: &recipients,
		})
	}

	for _, c := range []struct {
		name, address string
		status        int
		code          string
	}{
		{"with a name", "Vendor <vendor@contoso.example>", http.StatusBadRequest, "invalid_extra_recipients"},
		{"with a zero-width space", "ven\u200bdor@contoso.example", http.StatusBadRequest, "invalid_extra_recipients"},
		{"with a domain not in ASCII", "vendor@cont\u0130so.example", http.StatusBadRequest, "invalid_extra_recipients"},
		{"with a full-width @", "vendor\uff20contoso.example", http.StatusBadRequest, "invalid_extra_recipients"},
		{"outside the Allowed domains", "vendor@fabrikam.example", http.StatusBadRequest, "domain_not_allowed"},
		{"a member's email", "Dana@contoso.example", http.StatusConflict, "is_organization_member"},
		{"a member's UPN with a +tag", "dana.upn+payroll@contoso.example", http.StatusConflict, "is_organization_member"},
	} {
		t.Run(c.name, func(t *testing.T) { wantError(t, create("ok@contoso.example", c.address), c.status, c.code) })
	}
	if n := h.count(`SELECT count(*) FROM rotation_bindings`); n != 0 {
		t.Fatalf("%d bindings saved by refused requests", n)
	}

	// Two addresses, both noticed and audited.
	res := create("vendor@contoso.example", "Payroll-Team@contoso.example")
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.deliverAll()
	notices := func(address string) int {
		t.Helper()
		return h.count(`SELECT count(*) FROM notification_events e WHERE e.kind = 'extra_address_added'
			AND e.data->>'list' = 'rotation_binding' AND $1 = ANY (e.addresses)`, address)
	}
	if notices("vendor@contoso.example") != 1 || notices("Payroll-Team@contoso.example") != 1 {
		t.Errorf("first notices: %d and %d, want 1 each", notices("vendor@contoso.example"), notices("Payroll-Team@contoso.example"))
	}
	text := ""
	for _, s := range h.mail.Sent() {
		if s.Message.To == "vendor@contoso.example" {
			text = strings.Join(strings.Fields(s.Message.Text), " ")
		}
	}
	if !strings.Contains(text, "A Team owner of the Payments Team at Contoso added vendor@contoso.example to the Rotation binding") {
		t.Errorf("the first notice says:\n%s", text)
	}
	entries := func() []string {
		t.Helper()
		rows, err := h.pool.Query(t.Context(), `SELECT details->>'address', details->>'noticeSent', acting_role FROM audit_entries
			WHERE action = 'rotation_binding.extra_address_added' AND target_type = 'rotation_binding' AND target_id = $1
			  AND app_registration_id = $2 AND team_id = $3 ORDER BY id`, b.Id.String(), o.hr.Id, o.payments.Id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var address, sent, role string
			if err := rows.Scan(&address, &sent, &role); err != nil {
				t.Fatal(err)
			}
			out = append(out, address+" "+sent+" "+role)
		}
		return out
	}
	want := []string{"vendor@contoso.example true team_owner", "Payroll-Team@contoso.example true team_owner"}
	if got := entries(); !slices.Equal(got, want) {
		t.Errorf("audit entries: %q, want %q", got, want)
	}

	// Its domain removed, the address stays, blocked; saving the binding
	// again keeps it, and checks and notices only the new one, which got a
	// notice from a Team within the day.
	wantStatus(t, h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{Domains: []string{"eu.contoso.example"}}), http.StatusOK)
	wantStatus(t, h.addExtraAddress(o.blake, o.payments.Id, "eu-ops@eu.contoso.example", nil), http.StatusCreated)
	update := func(recipients ...string) *response {
		t.Helper()
		return h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
			VaultUri: new(b.VaultUri), KeyVaultSecretName: b.KeyVaultSecretName, ExtraRecipients: &recipients,
		})
	}
	wantError(t, update("vendor@contoso.example", "new@contoso.example"), http.StatusBadRequest, "domain_not_allowed")
	res = update("VENDOR@contoso.example", "eu-ops@eu.contoso.example")
	wantStatus(t, res, http.StatusOK)
	b = decode[api.RotationBinding](t, res)
	if !slices.Equal(b.ExtraRecipients, []string{"VENDOR@contoso.example", "eu-ops@eu.contoso.example"}) ||
		!slices.Equal(b.BlockedExtraRecipients, []string{"VENDOR@contoso.example"}) {
		t.Errorf("saved: %v, blocked %v", b.ExtraRecipients, b.BlockedExtraRecipients)
	}
	want = append(want, "eu-ops@eu.contoso.example false team_owner")
	if got := entries(); !slices.Equal(got, want) {
		t.Errorf("audit entries: %q, want %q", got, want)
	}
	if n := notices("eu-ops@eu.contoso.example"); n != 0 {
		t.Errorf("%d binding notices to an address a Team noticed today", n)
	}

	// An app registration default refuses what a binding would, and keeps
	// what it had.
	setDefault := func(recipients ...string) *response {
		t.Helper()
		return h.call(o.blake, http.MethodPut, appPath(o.build.Id)+"/rotation-default", api.SetAppRegistrationDefaultRequest{ExtraRecipients: &recipients})
	}
	wantError(t, setDefault("vendor@fabrikam.example"), http.StatusBadRequest, "domain_not_allowed")
	wantError(t, setDefault("dana+x@eu.contoso.example", "dana@contoso.example"), http.StatusBadRequest, "domain_not_allowed")
	h.setAddresses(o.dana, "dana@eu.contoso.example", "dana.upn@contoso.example")
	wantError(t, setDefault("dana+x@eu.contoso.example"), http.StatusConflict, "is_organization_member")
	wantStatus(t, setDefault("team@eu.contoso.example"), http.StatusOK)
	wantStatus(t, h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{Domains: []string{"fabrikam.example"}}), http.StatusOK)
	wantStatus(t, setDefault("team@eu.contoso.example"), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = 'extra_address_added' AND 'team@eu.contoso.example' = ANY (addresses)`); n != 0 {
		t.Errorf("an app registration default sent %d notices", n)
	}
}

// TestBindingExtraAddressRateLimit: additions to Rotation bindings count
// towards an Account's 20 an hour with its additions to Teams and the
// Organization digest; a save that would pass it is refused whole.
func TestBindingExtraAddressRateLimit(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	for i := range extraaddress.AdditionsPerWindow - 2 {
		wantStatus(t, h.addExtraAddress(o.avery, o.payments.Id, fmt.Sprintf("list-%d@contoso.example", i), nil), http.StatusCreated)
	}
	three := api.ExtraRecipients{"a@contoso.example", "b@contoso.example", "c@contoso.example"}
	res := o.createBinding(o.avery, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true), ExtraRecipients: &three})
	wantError(t, res, http.StatusTooManyRequests, "rate_limited")
	if ra := res.Header.Get("Retry-After"); ra == "" || ra == "0" {
		t.Errorf("Retry-After = %q", ra)
	}
	two := three[:2]
	res = o.createBinding(o.avery, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true), ExtraRecipients: &two})
	wantStatus(t, res, http.StatusCreated)
	wantError(t, h.addOrgExtraAddress(o.avery, "one-more@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusTooManyRequests, "rate_limited")
	// Blake's additions are his own.
	wantStatus(t, h.addExtraAddress(o.blake, o.payments.Id, "blake-list@contoso.example", nil), http.StatusCreated)
}
