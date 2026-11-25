package httpapi_test

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// TestExtraAddressSettingsVersion: a change names the version of the
// settings it was made from, and is refused, changing nothing, once
// another change has been saved since, so a stale page can't bring back a
// domain another Organization admin removed. A dry run checks it too.
func TestExtraAddressSettingsVersion(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	s := h.extraSettings(o.avery)
	// Its first Mail connection allowed the sender's domain: one change.
	if s.Version != 1 {
		t.Fatalf("version after the first Mail connection: %d, want 1", s.Version)
	}
	put := func(req api.SetExtraAddressSettingsRequest) *response {
		t.Helper()
		return h.call(o.avery, http.MethodPut, extraAddressSettingsPath, req)
	}
	// One admin removes contoso.example...
	res := put(api.SetExtraAddressSettingsRequest{Domains: []string{"fabrikam.example"}, Version: s.Version})
	wantStatus(t, res, http.StatusOK)
	if c := decode[api.ExtraAddressSettingsChange](t, res); c.Version != 2 {
		t.Errorf("version after a change: %d, want 2", c.Version)
	}
	// ...and a page loaded before it can't put it back, even on a dry run.
	for _, dry := range []bool{true, false} {
		res = put(api.SetExtraAddressSettingsRequest{Domains: []string{"contoso.example", "tailspin.example"}, Version: s.Version, DryRun: &dry})
		wantError(t, res, http.StatusConflict, "settings_changed")
		if msg := decode[api.Error](t, res).Message; msg != "Another Organization admin changed these settings. Reload to see their changes, then try again." {
			t.Errorf("message: %s", msg)
		}
	}
	if s := h.extraSettings(o.avery); !slices.Equal(s.Domains, []string{"fabrikam.example"}) || s.Version != 2 {
		t.Errorf("after the stale change: %+v", s)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization.extra_address_settings_changed'`); n != 1 {
		t.Errorf("%d settings changes audited, want 1", n)
	}
	// Saving the same again changes nothing, and keeps the version.
	res = put(api.SetExtraAddressSettingsRequest{Domains: []string{"fabrikam.example"}, Version: 2})
	wantStatus(t, res, http.StatusOK)
	if c := decode[api.ExtraAddressSettingsChange](t, res); c.Version != 2 {
		t.Errorf("version after saving the same: %d, want 2", c.Version)
	}
}

// TestDigestCountsFollowAllowedDomains: the Team digest's and the
// Organization digest's counts of extra addresses, which Send now shows
// and checks, follow the Allowed domains, as the Deliverer does: an
// address in an allowed domain other than the sender's is counted and
// emailed, and counted no more once its domain is removed.
func TestDigestCountsFollowAllowedDomains(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	payments := o.payments.Id
	wantStatus(t, h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{Domains: []string{"contoso.example", "fabrikam.example"}}),
		http.StatusOK)
	wantStatus(t, h.addExtraAddress(o.blake, payments, "ops@fabrikam.example", nil), http.StatusCreated)
	wantStatus(t, h.addOrgExtraAddress(o.avery, "leaders@fabrikam.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	h.deliverAll()

	team := decode[api.TeamDigest](t, h.call(o.blake, http.MethodGet, teamDigestPath(payments), nil))
	if team.ExtraAddresses != 1 || team.Recipients != team.MembersReceiving+1 {
		t.Fatalf("the Team digest: %+v", team)
	}
	res := h.sendTeamDigest(o.blake, payments, api.Recipients)
	wantStatus(t, res, http.StatusOK)
	if sent := decode[api.DigestSent](t, res); sent.Recipients != team.Recipients {
		t.Errorf("the Team digest went to %d recipients, counted %d", sent.Recipients, team.Recipients)
	}
	h.deliverAll()
	var teamEvent uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `SELECT id FROM notification_events WHERE kind = 'team_digest' ORDER BY created_at DESC LIMIT 1`).
		Scan(&teamEvent); err != nil {
		t.Fatal(err)
	}
	if n := h.count(`SELECT count(*) FROM notification_deliveries WHERE event_id = $1`, teamEvent); n != team.Recipients {
		t.Errorf("%d Team digest deliveries, counted %d", n, team.Recipients)
	}
	if n := h.count(`SELECT count(*) FROM notification_deliveries WHERE event_id = $1 AND recipient = 'ops@fabrikam.example'
		AND reason = 'team_address'`, teamEvent); n != 1 {
		t.Errorf("%d Team digest deliveries to ops@fabrikam.example, want 1", n)
	}

	org := decode[api.OrganizationDigest](t, h.call(o.avery, http.MethodGet, organizationDigestPath, nil))
	if *org.ExtraAddresses != 1 || *org.Recipients != 1 {
		t.Fatalf("the Organization digest: recipients %d, extra addresses %d", *org.Recipients, *org.ExtraAddresses)
	}
	res = h.sendOrganizationDigest(o.avery, api.Recipients)
	wantStatus(t, res, http.StatusOK)
	if sent := decode[api.DigestSent](t, res); sent.Recipients != 1 {
		t.Errorf("the Organization digest went to %d recipients, counted 1", sent.Recipients)
	}
	h.deliverAll()
	if n := h.count(`SELECT count(*) FROM notification_deliveries d JOIN notification_events e ON e.id = d.event_id
		WHERE e.kind = 'organization_digest' AND d.recipient = 'leaders@fabrikam.example' AND d.reason = 'organization_digest_address'`); n != 1 {
		t.Errorf("%d Organization digest deliveries to leaders@fabrikam.example, want 1", n)
	}

	// fabrikam.example removed, neither is counted.
	wantStatus(t, h.setExtraSettings(o.avery, api.SetExtraAddressSettingsRequest{Domains: []string{"contoso.example"}}), http.StatusOK)
	if team := decode[api.TeamDigest](t, h.call(o.blake, http.MethodGet, teamDigestPath(payments), nil)); team.ExtraAddresses != 0 {
		t.Errorf("the Team digest after removing the domain: %+v", team)
	}
	org = decode[api.OrganizationDigest](t, h.call(o.avery, http.MethodGet, organizationDigestPath, nil))
	if *org.ExtraAddresses != 0 || *org.Recipients != 0 {
		t.Errorf("the Organization digest after removing the domain: recipients %d, extra addresses %d", *org.Recipients, *org.ExtraAddresses)
	}
}

// TestScheduledOrganizationDigestReachesAllowedDomain: the extra
// addresses' scheduled Organization digest goes to an address in an
// allowed domain that isn't the sender's, and, with Any domain, to one in
// a domain that isn't listed at all.
func TestScheduledOrganizationDigestReachesAllowedDomain(t *testing.T) {
	parallel(t)
	for _, c := range []struct {
		name    string
		allowed api.SetExtraAddressSettingsRequest
		address string
	}{
		{"another allowed domain", api.SetExtraAddressSettingsRequest{Domains: []string{"contoso.example", "fabrikam.example"}}, "leaders@fabrikam.example"},
		{"any domain", api.SetExtraAddressSettingsRequest{AnyDomain: true, Domains: []string{"contoso.example"}}, "board@tailspin.example"},
	} {
		t.Run(c.name, func(t *testing.T) {
			sc := newExtraScene(t)
			o, h := sc.bindingsOrg, sc.h
			wantStatus(t, h.setExtraSettings(o.avery, c.allowed), http.StatusOK)
			wantStatus(t, h.addOrgExtraAddress(o.avery, c.address, api.OrganizationDigestExtraVersionMember), http.StatusCreated)
			hrID := o.hr.Id
			id := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
				OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: uuid.NewString(),
			}})
			h.eventAt(id, sc.sendAt.Add(-time.Minute))
			h.deliverAll() // the first notice
			sent := len(h.mail.Sent())
			if n := sc.runAt(3 * time.Minute); n != 1 {
				t.Fatalf("sent %d, want 1", n)
			}
			if _, to := h.extraDigests(); len(to) != 1 || !slices.Equal(to[0], []string{c.address}) {
				t.Errorf("the digest went to %v", to)
			}
			if got := h.messagesTo(sent, c.address); len(got) != 1 {
				t.Errorf("%s got %d emails, want 1", c.address, len(got))
			}
		})
	}
}

// TestBindingExtraAddressRetryAfter: a binding save refused for the rate
// limit says to wait until enough of the Account's additions leave the
// hour for all its new addresses, not just until the oldest one does.
func TestBindingExtraAddressRetryAfter(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	for i := range extraaddress.AdditionsPerWindow - 1 {
		wantStatus(t, h.addExtraAddress(o.avery, o.payments.Id, fmt.Sprintf("list-%d@contoso.example", i), nil), http.StatusCreated)
	}
	// The oldest 55 minutes ago, the other 18 five minutes ago. The audit
	// log is append-only, so only its owner, with the trigger off, can move
	// them back.
	tx, err := h.db.Owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	for _, stmt := range []string{
		`ALTER TABLE audit_entries DISABLE TRIGGER audit_entries_no_update_or_delete`,
		`UPDATE audit_entries SET created_at = now() - interval '5 minutes' WHERE action = 'team.extra_address_added'`,
		`UPDATE audit_entries SET created_at = now() - interval '55 minutes'
			WHERE id = (SELECT min(id) FROM audit_entries WHERE action = 'team.extra_address_added')`,
		`ALTER TABLE audit_entries ENABLE TRIGGER audit_entries_no_update_or_delete`,
	} {
		if _, err := tx.Exec(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	retry := func(recipients ...string) int {
		t.Helper()
		res := o.createBinding(o.avery, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true), ExtraRecipients: &recipients})
		wantError(t, res, http.StatusTooManyRequests, "rate_limited")
		n, err := strconv.Atoi(res.Header.Get("Retry-After"))
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Two need one more slot: the oldest leaves in 5 minutes.
	if n := retry("a@contoso.example", "b@contoso.example"); n < 240 || n > 360 {
		t.Errorf("Retry-After for two = %d, want about 300", n)
	}
	// Three need two: the second oldest leaves in 55 minutes.
	if n := retry("a@contoso.example", "b@contoso.example", "c@contoso.example"); n < 3240 || n > 3360 {
		t.Errorf("Retry-After for three = %d, want about 3300", n)
	}
}
