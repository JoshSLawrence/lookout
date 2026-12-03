package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// A Team's extra addresses: mailboxes with no Account that its Team owners
// and Organization admins add to its email.

func extraAddressesOf(teamID uuid.UUID) string { return teamEmailOf(teamID) + "/addresses" }

func extraAddressOf(teamID, id uuid.UUID) string { return extraAddressesOf(teamID) + "/" + id.String() }

func (h *harness) addExtraAddress(b *browser, teamID uuid.UUID, address string, r *api.TeamEmailReceives) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, extraAddressesOf(teamID), api.AddTeamExtraAddressRequest{Address: address, Receives: r})
}

// extraAddresses is the Team's extra addresses, as b sees them.
func (h *harness) extraAddresses(b *browser, teamID uuid.UUID) []api.TeamExtraAddress {
	h.t.Helper()
	e := decode[api.TeamEmail](h.t, h.call(b, http.MethodGet, teamEmailOf(teamID), nil))
	if e.ExtraAddresses == nil {
		h.t.Fatalf("%s sees no extra addresses on Team %s: %+v", b.accountID, teamID, e)
	}
	return *e.ExtraAddresses
}

// extraAddressEntries are the team's extra address audit entries, oldest
// first, as "action address role".
func (h *harness) extraAddressEntries(team uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT action, details->>'address', acting_role FROM audit_entries
		WHERE action LIKE 'team.extra_address_%' AND target_type = 'team' AND target_id = $1 AND team_id = $2 ORDER BY id`, team.String(), team)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var action, address, role string
		if err := rows.Scan(&action, &address, &role); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, action+" "+address+" "+role)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// notices counts the first notices the Organization recorded for address.
func (h *harness) notices(address string) int {
	h.t.Helper()
	return h.count(`SELECT count(*) FROM notification_events WHERE kind = 'extra_address_added' AND lower(addresses[1]) = lower($1)`, address)
}

// TestTeamExtraAddresses: a Team owner adds an extra address, which starts
// with only the Team digest and gets one first notice; switches it, with
// Needs attention off allowed; and removes it. Each change is audited in
// the Team's Activity, and saving the same switches again records nothing.
// Lookout refuses what isn't one address, an address already listed,
// ignoring case, an Organization member's email or UPN, one outside the
// Allowed domains, which start as the Mail connection's sender domain, any
// while there are none, and a 21st. Adding it again within a day sends no second notice.
func TestTeamExtraAddresses(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	payments := o.payments.Id

	res := h.addExtraAddress(o.blake, payments, "  IT-Stakeholders@contoso.example ", nil)
	wantStatus(t, res, http.StatusCreated)
	added := decode[api.TeamExtraAddressAdded](t, res)
	x := added.ExtraAddress
	if x.Address != "IT-Stakeholders@contoso.example" || x.Receives != receives(true, false, false) || !added.NoticeSent ||
		x.Blocked != nil || x.LastDelivery != nil {
		t.Fatalf("added %+v", added)
	}
	e := decode[api.TeamEmail](t, h.call(o.blake, http.MethodGet, teamEmailOf(payments), nil))
	if e.ExtraAddresses == nil || len(*e.ExtraAddresses) != 1 || (*e.ExtraAddresses)[0].Id != x.Id ||
		e.ExtraAddressLimit == nil || *e.ExtraAddressLimit != extraaddress.MaxPerTeam ||
		e.AllowedDomains == nil || e.AllowedDomains.AnyDomain || !slices.Equal(e.AllowedDomains.Domains, []string{"contoso.example"}) {
		t.Fatalf("the Team's email: %+v", e)
	}

	// The first notice says who added it, by role, and what it gets.
	h.deliverAll()
	var notice []string
	for _, s := range h.mail.Sent() {
		if s.Message.To == x.Address {
			notice = append(notice, s.Message.Subject)
			text := strings.Join(strings.Fields(s.Message.Text), " ")
			for _, want := range []string{
				"A Team owner of the Payments Team at Contoso added IT-Stakeholders@contoso.example",
				"Team digest Weekly, on Mondays at 08:00 (UTC)",
				"because a Team owner of the Payments Team added this address to the Team’s notifications.",
				"To stop these emails, ask a Team owner of the Payments Team or an Organization admin of Contoso to remove it.",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("the notice doesn't say %q:\n%s", want, text)
				}
			}
			if strings.Contains(text, "Blake") {
				t.Errorf("the notice names who added it:\n%s", text)
			}
		}
	}
	if want := []string{"This address now gets the Payments Team's email from Lookout"}; !slices.Equal(notice, want) {
		t.Errorf("notices sent: %q, want %q", notice, want)
	}
	if got := h.extraAddresses(o.blake, payments)[0].LastDelivery; got == nil || got.Status != api.ExtraAddressDeliveryStatusSent {
		t.Errorf("last delivery: %+v, want the notice, sent", got)
	}

	for _, tc := range []struct {
		name, address string
		receives      *api.TeamEmailReceives
		status        int
		code          string
	}{
		{"not an address", "it-stakeholders", nil, http.StatusBadRequest, "invalid_address"},
		{"a display name", "IT <it@contoso.example>", nil, http.StatusBadRequest, "invalid_address"},
		{"two addresses", "a@contoso.example, b@contoso.example", nil, http.StatusBadRequest, "invalid_address"},
		{"too long", strings.Repeat("a", 250) + "@contoso.example", nil, http.StatusBadRequest, "invalid_address"},
		{"already listed, in other case", "it-stakeholders@CONTOSO.example", nil, http.StatusConflict, "already_listed"},
		{"a member's email", "Blake@contoso.example", nil, http.StatusConflict, "is_organization_member"},
		{"a member's email with a +tag", "blake+lists@contoso.example", nil, http.StatusConflict, "is_organization_member"},
		// The domain comes first, so the answer says nothing of whether an
		// address outside it is a member's.
		{"a member's UPN outside the domain", "dana@fabrikam.example", nil, http.StatusBadRequest, "domain_not_allowed"},
		{"a zero-width space", "it\u200b-stakeholders@contoso.example", nil, http.StatusBadRequest, "invalid_address"},
		{"a right-to-left override", "\u202elpmaxe@contoso.example", nil, http.StatusBadRequest, "invalid_address"},
		{"a Cyrillic letter", "\u0430dmin@contoso.example", nil, http.StatusBadRequest, "invalid_address"},
		{"outside the sender's domain", "ops@fabrikam.example", nil, http.StatusBadRequest, "domain_not_allowed"},
		{"a subdomain", "ops@eu.contoso.example", nil, http.StatusBadRequest, "domain_not_allowed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, h.addExtraAddress(o.blake, payments, tc.address, tc.receives), tc.status, tc.code)
		})
	}
	// Switches: Needs attention may be off, unlike a Team owner's.
	res = h.call(o.blake, http.MethodPatch, extraAddressOf(payments, x.Id), receives(false, true, false))
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.TeamExtraAddress](t, res); got.Receives != receives(false, true, false) || got.Id != x.Id {
		t.Errorf("after switching: %+v", got)
	}
	wantStatus(t, h.call(o.blake, http.MethodPatch, extraAddressOf(payments, x.Id), receives(false, true, false)), http.StatusOK)
	wantError(t, h.call(o.blake, http.MethodPatch, extraAddressOf(payments, uuid.New()), receives(true, true, true)),
		http.StatusNotFound, "extra_address_not_found")
	// Another Team's address isn't reachable through this Team.
	wantError(t, h.call(o.dana, http.MethodPatch, extraAddressOf(o.ops.Id, x.Id), receives(true, true, true)),
		http.StatusNotFound, "extra_address_not_found")

	wantStatus(t, h.call(o.blake, http.MethodDelete, extraAddressOf(payments, x.Id), nil), http.StatusNoContent)
	wantError(t, h.call(o.blake, http.MethodDelete, extraAddressOf(payments, x.Id), nil), http.StatusNotFound, "extra_address_not_found")
	if got := h.extraAddresses(o.blake, payments); len(got) != 0 {
		t.Errorf("after removing it: %+v", got)
	}

	// Added again the same day, it isn't told twice.
	res = h.addExtraAddress(o.blake, payments, "it-stakeholders@contoso.example", &api.TeamEmailReceives{Digest: true, Routine: true, Attention: true})
	wantStatus(t, res, http.StatusCreated)
	if again := decode[api.TeamExtraAddressAdded](t, res); again.NoticeSent || again.ExtraAddress.Receives != receives(true, true, true) {
		t.Errorf("added again: %+v", again)
	}
	if n := h.notices("it-stakeholders@contoso.example"); n != 1 {
		t.Errorf("%d first notices, want 1", n)
	}

	want := []string{
		"team.extra_address_added IT-Stakeholders@contoso.example team_owner",
		"team.extra_address_changed IT-Stakeholders@contoso.example team_owner",
		"team.extra_address_removed IT-Stakeholders@contoso.example team_owner",
		"team.extra_address_added it-stakeholders@contoso.example team_owner",
	}
	if got := h.extraAddressEntries(payments); !slices.Equal(got, want) {
		t.Errorf("audit:\n%q\nwant\n%q", got, want)
	}
	activity := decode[api.AuditPage](t, h.call(o.blake, http.MethodGet, teamPath("contoso", payments)+"/activity?action=team.extra_address_added", nil))
	if len(activity.Entries) != 2 {
		t.Errorf("Payments' Activity has %d additions, want 2", len(activity.Entries))
	}

	// A Team has at most 20.
	for i := len(h.extraAddresses(o.blake, payments)); i < extraaddress.MaxPerTeam; i++ {
		h.exec(`INSERT INTO team_extra_addresses (organization_id, team_id, address, address_key) VALUES ($1, $2, $3, $3)`,
			o.orgID, payments, fmt.Sprintf("list-%d@contoso.example", i))
	}
	wantError(t, h.addExtraAddress(o.blake, payments, "one-more@contoso.example", nil), http.StatusConflict, "limit_reached")

	// With no Allowed domains, none may be added, and every address is
	// blocked.
	h.exec(`UPDATE organizations SET extra_address_domains = '{}' WHERE id = $1`, o.orgID)
	res = h.addExtraAddress(o.dana, o.ops.Id, "ops@contoso.example", nil)
	wantError(t, res, http.StatusConflict, "no_allowed_domains")
	if msg := decode[api.Error](t, res).Message; msg != "Contoso has no allowed domains yet. Ask an Organization admin to set them under Administration › Email." {
		t.Errorf("message: %s", msg)
	}
	for _, a := range h.extraAddresses(o.blake, payments) {
		if a.Blocked == nil || *a.Blocked != api.TeamExtraAddressBlockedDomain {
			t.Errorf("with no Allowed domains, %s isn't blocked: %+v", a.Address, a)
		}
	}
}

// TestExtraAddressBodiesNameEveryGroup: adding with a receives, or
// switching, that leaves out a group is refused, naming what's missing,
// rather than turning it off. Adding with no receives at all gets the Team
// digest only.
func TestExtraAddressBodiesNameEveryGroup(t *testing.T) {
	parallel(t)
	// The bodies don't match openapi.yaml, so the harness mustn't refuse
	// them first.
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	secret := mailSecret
	wantStatus(t, h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(&secret)), http.StatusOK)
	payments := h.createTeam(avery, "contoso", "Payments").Id
	for body, missing := range map[string]string{
		`{"address": "a@contoso.example", "receives": {"digest": true}}`:                                     "routine, attention",
		`{"address": "a@contoso.example", "receives": {}}`:                                                   "digest, routine, attention",
		`{"address": "a@contoso.example", "receives": {"digest": true, "routine": null, "attention": true}}`: "routine",
	} {
		res := h.call(avery, http.MethodPost, extraAddressesOf(payments), json.RawMessage(body))
		wantError(t, res, http.StatusBadRequest, "bad_request")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "leaves out "+missing+": send each of digest, routine, attention, as true or false") {
			t.Errorf("%s: message %q doesn't name %s", body, msg, missing)
		}
	}
	if n := h.count(`SELECT count(*) FROM team_extra_addresses`); n != 0 {
		t.Fatalf("a refused body added %d extra addresses", n)
	}
	// receives may be left out, but not sent as null, which openapi.yaml
	// doesn't allow.
	res := h.call(avery, http.MethodPost, extraAddressesOf(payments), json.RawMessage(`{"address": "a@contoso.example", "receives": null}`))
	wantError(t, res, http.StatusBadRequest, "bad_request")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "the body sends receives as null") {
		t.Errorf("a null receives: message %q doesn't say it's null", msg)
	}
	res = h.call(avery, http.MethodPost, extraAddressesOf(payments), json.RawMessage(`{"address": "a@contoso.example"}`))
	wantStatus(t, res, http.StatusCreated)
	x := decode[api.TeamExtraAddressAdded](t, res).ExtraAddress
	if x.Receives != receives(true, false, false) {
		t.Errorf("added with no receives: %+v", x)
	}
	res = h.call(avery, http.MethodPatch, extraAddressOf(payments, x.Id), json.RawMessage(`{"routine": true}`))
	wantError(t, res, http.StatusBadRequest, "bad_request")
	if got := h.extraAddresses(avery, payments)[0].Receives; got != receives(true, false, false) {
		t.Errorf("after a refused switch: %+v", got)
	}
}

// TestTeamExtraAddressesAreForManagers: only a Team's Team owners and
// Organization admins see its extra addresses, or count them, and change
// them. An Organization admin who isn't on the Team acts as one, and its
// first notice says an Organization admin added it.
func TestTeamExtraAddressesAreForManagers(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	payments := o.payments.Id
	mallory := h.join(o.avery, "contoso", "spoofer")

	wantStatus(t, h.addExtraAddress(o.blake, payments, "service-desk@contoso.example", nil), http.StatusCreated)

	// Dana, a Team member, sees the members' counts, and nothing of extra
	// addresses; Mallory, on no Team, sees nothing.
	e := decode[api.TeamEmail](t, h.call(o.dana, http.MethodGet, teamEmailOf(payments), nil))
	if e.CanManage || e.ExtraAddresses != nil || e.ExtraAddressLimit != nil || e.AllowedDomains != nil || e.Choices != nil {
		t.Errorf("a Team member sees %+v", e)
	}
	res := h.call(o.dana, http.MethodGet, teamEmailOf(payments), nil)
	if strings.Contains(string(res.Body), "service-desk") {
		t.Errorf("a Team member's response names the extra address: %s", res.Body)
	}
	wantError(t, h.call(mallory, http.MethodGet, teamEmailOf(payments), nil), http.StatusForbidden, "team_member_required")
	for _, b := range []*browser{o.dana, mallory} {
		wantError(t, h.addExtraAddress(b, payments, "dana-list@contoso.example", nil), http.StatusForbidden, "forbidden")
		d := decode[api.TeamDigest](t, h.call(b, http.MethodGet, teamDigestPath(payments), nil))
		if d.ExtraAddresses != 0 || d.Recipients != d.MembersReceiving || d.Members != 2 {
			t.Errorf("the Team digest, as %s: %+v, want no extra addresses counted", b.accountID, d)
		}
	}
	// Blake, its Team owner, counts it.
	if d := decode[api.TeamDigest](t, h.call(o.blake, http.MethodGet, teamDigestPath(payments), nil)); d.ExtraAddresses != 1 || d.Recipients != 3 ||
		d.Members != 2 || d.MembersReceiving != 2 {
		t.Errorf("the Team digest, as its Team owner: %+v", d)
	}

	// Avery, an Organization admin who isn't on Payments, sees and adds.
	if got := h.extraAddresses(o.avery, payments); len(got) != 1 || got[0].Address != "service-desk@contoso.example" {
		t.Errorf("Avery sees %+v", got)
	}
	wantStatus(t, h.addExtraAddress(o.avery, payments, "payments-oncall@contoso.example", nil), http.StatusCreated)
	if got := h.extraAddressEntries(payments); !slices.Equal(got, []string{
		"team.extra_address_added service-desk@contoso.example team_owner",
		"team.extra_address_added payments-oncall@contoso.example organization_admin",
	}) {
		t.Errorf("audit: %q", got)
	}
	// The Team's Activity names them only to its Team owners and
	// Organization admins.
	activity := func(b *browser, query string) []api.AuditEntry {
		t.Helper()
		return decode[api.AuditPage](t, h.call(b, http.MethodGet, teamPath("contoso", payments)+"/activity"+query, nil)).Entries
	}
	for _, b := range []*browser{o.blake, o.avery} {
		if got := activity(b, "?action=team.extra_address_added"); len(got) != 2 {
			t.Errorf("%s sees %d additions in the Activity, want 2", b.accountID, len(got))
		}
	}
	for _, q := range []string{"", "?action=team.extra_address_added", "?group=notifications"} {
		for _, e := range activity(o.dana, q) {
			if strings.HasPrefix(e.Action, "team.extra_address_") {
				t.Errorf("a Team member sees %s in the Activity (%s)", e.Action, q)
			}
		}
	}
	res = h.call(o.dana, http.MethodGet, teamPath("contoso", payments)+"/activity", nil)
	if strings.Contains(string(res.Body), "service-desk") || strings.Contains(string(res.Body), "payments-oncall") {
		t.Errorf("a Team member's Activity names an extra address: %s", res.Body)
	}

	h.deliverAll()
	for _, s := range h.mail.Sent() {
		if s.Message.To == "payments-oncall@contoso.example" && !strings.Contains(strings.Join(strings.Fields(s.Message.Text), " "),
			"An Organization admin of Contoso added payments-oncall@contoso.example to the Payments Team’s email") {
			t.Errorf("the notice doesn't say an Organization admin added it:\n%s", s.Message.Text)
		}
	}
}

// TestExtraAddressRateLimit: an Account adds at most 20 extra addresses an
// hour in an Organization, across its Teams; the 21st gets 429 with
// Retry-After. Another Account isn't limited by them.
func TestExtraAddressRateLimit(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	ledger := h.createTeam(o.blake, "contoso", "Ledger").Id
	for i := range extraaddress.AdditionsPerWindow {
		team := o.payments.Id
		if i%2 == 1 {
			team = ledger
		}
		wantStatus(t, h.addExtraAddress(o.blake, team, fmt.Sprintf("list-%d@contoso.example", i), nil), http.StatusCreated)
	}
	res := h.addExtraAddress(o.blake, ledger, "list-21@contoso.example", nil)
	wantError(t, res, http.StatusTooManyRequests, "rate_limited")
	if ra := res.Header.Get("Retry-After"); ra == "" || ra == "0" {
		t.Errorf("Retry-After = %q", ra)
	}
	if e := decode[api.Error](t, res); !strings.Contains(e.Message, "You've added 20 extra addresses in the last hour. Try again in 60 minutes.") {
		t.Errorf("message: %s", e.Message)
	}
	wantStatus(t, h.addExtraAddress(o.dana, o.ops.Id, "list-21@contoso.example", nil), http.StatusCreated)
	// Removing one doesn't give the addition back.
	x := h.extraAddresses(o.blake, ledger)[0]
	wantStatus(t, h.call(o.blake, http.MethodDelete, extraAddressOf(ledger, x.Id), nil), http.StatusNoContent)
	wantError(t, h.addExtraAddress(o.blake, ledger, "list-22@contoso.example", nil), http.StatusTooManyRequests, "rate_limited")
}

// TestSendTeamDigestNowToExtraAddresses: sending the Team digest now to
// everyone who receives it reaches the Team members who haven't turned it
// off and the extra addresses with it on, in the sender's domain, that
// aren't a member's own; the count, the response and the deliveries agree.
func TestSendTeamDigestNowToExtraAddresses(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	payments := o.payments.Id
	wantStatus(t, h.setMyTeamEmail(o.dana, payments, false, true, true), http.StatusOK)
	wantStatus(t, h.addExtraAddress(o.blake, payments, "it-stakeholders@contoso.example", nil), http.StatusCreated)
	wantStatus(t, h.addExtraAddress(o.blake, payments, "payments-oncall@contoso.example", &api.TeamEmailReceives{Routine: true, Attention: true}), http.StatusCreated)
	// Saved before the Mail connection's domain changed: listed, blocked.
	h.exec(`INSERT INTO team_extra_addresses (organization_id, team_id, address, address_key) VALUES ($1, $2, 'ops@fabrikam.example', 'ops@fabrikam.example')`,
		o.orgID, payments)
	h.deliverAll()

	d := decode[api.TeamDigest](t, h.call(o.blake, http.MethodGet, teamDigestPath(payments), nil))
	if d.Members != 2 || d.MembersReceiving != 1 || d.ExtraAddresses != 1 || d.Recipients != 2 {
		t.Fatalf("the Team digest: %+v", d)
	}
	var blocked []string
	for _, a := range h.extraAddresses(o.blake, payments) {
		if a.Blocked != nil {
			blocked = append(blocked, a.Address+" "+string(*a.Blocked))
		}
	}
	if !slices.Equal(blocked, []string{"ops@fabrikam.example domain"}) {
		t.Errorf("blocked: %q", blocked)
	}

	res := h.sendTeamDigest(o.blake, payments, api.Recipients)
	wantStatus(t, res, http.StatusOK)
	if sent := decode[api.DigestSent](t, res); sent.Recipients != 2 {
		t.Errorf("sent to %d recipients, want 2", sent.Recipients)
	}
	h.deliverAll()
	var eventID uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `SELECT id FROM notification_events WHERE kind = $1 ORDER BY created_at DESC LIMIT 1`,
		string(notify.KindTeamDigest)).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	got := h.count(`SELECT count(*) FROM notification_deliveries WHERE event_id = $1`, eventID)
	if got != 2 {
		t.Errorf("%d deliveries, want 2", got)
	}
	if n := h.count(`SELECT count(*) FROM notification_deliveries WHERE event_id = $1 AND recipient = 'it-stakeholders@contoso.example'
		AND reason = 'team_address' AND reason_team = 'Payments' AND status = 'sent'`, eventID); n != 1 {
		t.Errorf("the extra address's delivery: %d", n)
	}
	// The audit entry counts the extra addresses apart, and the Team's
	// Activity gives that count only to its Team owners and Organization
	// admins.
	sentDetails := func(b *browser) map[string]any {
		t.Helper()
		page := decode[api.AuditPage](t, h.call(b, http.MethodGet, teamPath("contoso", payments)+"/activity?action=team.digest_sent", nil))
		if len(page.Entries) != 1 {
			t.Fatalf("%d team.digest_sent entries", len(page.Entries))
		}
		return page.Entries[0].Details
	}
	if d := sentDetails(o.blake); d["recipients"] != float64(1) || d["extraAddresses"] != float64(1) {
		t.Errorf("the Team owner's Activity: %v", d)
	}
	if d := sentDetails(o.dana); d["recipients"] != float64(1) || d["extraAddresses"] != nil {
		t.Errorf("a Team member's Activity: %v, want no extraAddresses", d)
	}
	if last := h.extraAddresses(o.blake, payments); last[0].Address != "it-stakeholders@contoso.example" || last[0].LastDelivery == nil {
		t.Errorf("last delivery: %+v", last[0])
	}
}
