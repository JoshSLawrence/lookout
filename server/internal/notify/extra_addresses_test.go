package notify_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// extraAddress adds address to team's extra addresses, getting the groups
// that are on. It's written straight to the table, so it skips the checks
// package extraaddress makes when one is added, as an address saved before
// the Mail connection's domain changed would.
func (e *env) extraAddress(team uuid.UUID, address string, digest, routine, attention bool) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `INSERT INTO team_extra_addresses
		(organization_id, team_id, address, address_key, receives_digest, receives_routine, receives_attention)
		SELECT organization_id, id, $2, lower($2), $3, $4, $5 FROM teams WHERE id = $1`,
		team, address, digest, routine, attention); err != nil {
		e.t.Fatal(err)
	}
}

// setAllowed sets every Organization's Allowed domains.
func (e *env) setAllowed(anyDomain bool, domains ...string) {
	e.t.Helper()
	if domains == nil {
		domains = []string{}
	}
	if _, err := e.pool.Exec(e.t.Context(), `UPDATE organizations SET extra_address_any_domain = $1, extra_address_domains = $2`,
		anyDomain, domains); err != nil {
		e.t.Fatal(err)
	}
}

// TestTeamExtraAddressGroups: a Team's extra address gets the Team's email
// of the groups switched on for it, with its own reason, and nothing of a
// kind in no group: not Membership requests or claim request decisions to
// Team owners, even when the event also goes to the Team's members.
func TestTeamExtraAddressGroups(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	blake := e.account(org, "member", "blake@contoso.example", "")
	payments := e.team(org, blake)
	name := e.teamName(payments)
	e.extraAddress(payments, "Digest@contoso.example", true, false, false)
	e.extraAddress(payments, "routine@contoso.example", false, true, false)
	e.extraAddress(payments, "attention@contoso.example", false, false, true)
	e.extraAddress(payments, "paused@contoso.example", false, false, false)
	byGroup := map[notify.Group]string{
		notify.GroupDigest: "digest@contoso.example", notify.GroupRoutine: "routine@contoso.example", notify.GroupAttention: "attention@contoso.example",
	}
	d := e.deliverer(notify.Resolvers(e.pool)...)
	deliver := func(ev notify.Event) map[string]string {
		t.Helper()
		id := e.record(ev)
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		return e.reasons(id)
	}

	for k, g := range teamKinds {
		want := map[string]string{"blake@contoso.example": "team_member/" + name, byGroup[g]: "team_address/" + name}
		if got := deliver(notify.Event{Kind: k, TeamMembersOf: &payments, Data: teamData{"Contoso", name}}); !maps.Equal(got, want) {
			t.Errorf("%s (%s) went to %v, want %v", k, g, got, want)
		}
	}
	for _, c := range []struct {
		name string
		ev   notify.Event
	}{
		{"Membership request to Team owners", notify.Event{
			Kind: notify.KindMembershipRequestSubmitted, TeamOwnersOf: &payments,
			Data: notify.MembershipRequestSubmittedData{OrganizationName: "Contoso", TeamName: name, RequestedBy: "Sam"},
		}},
		{"claim request decision to Team owners", notify.Event{
			Kind: notify.KindClaimRequestDecided, TeamOwnersOf: &payments,
			Data: notify.ClaimRequestDecidedData{OrganizationName: "Contoso", TeamName: name, AppRegistrationName: "Payroll API", Approved: true},
		}},
		{"a kind in no group, to the Team's members", notify.Event{
			Kind: notify.KindMembershipRequestSubmitted, TeamOwnersOf: &payments, TeamMembersOf: &payments,
			Data: notify.MembershipRequestSubmittedData{OrganizationName: "Contoso", TeamName: name, RequestedBy: "Sam"},
		}},
	} {
		want := map[string]string{"blake@contoso.example": "team_owner/" + name}
		if got := deliver(c.ev); !maps.Equal(got, want) {
			t.Errorf("%s went to %v, want %v", c.name, got, want)
		}
	}
	// Another Team's email doesn't reach them.
	ledger := e.team(org, blake)
	want := map[string]string{"blake@contoso.example": "team_member/" + e.teamName(ledger)}
	if got := deliver(notify.Event{Kind: notify.KindTeamDigest, TeamMembersOf: &ledger, Data: teamData{"Contoso", e.teamName(ledger)}}); !maps.Equal(got, want) {
		t.Errorf("another Team's digest went to %v, want %v", got, want)
	}
}

// TestTeamExtraAddressDomainAtSend: Lookout checks an extra address's
// domain again as it sends, against the Allowed domains, which start as
// the Mail connection's sender domain: one outside them, ignoring case,
// gets nothing, the first notice included, and a subdomain is a domain of
// its own; a change to them moves which addresses get the email at once;
// Any domain lets every one through; and with none, none does. Other paths
// aren't affected.
func TestTeamExtraAddressDomainAtSend(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	blake := e.account(org, "member", "blake@contoso.example", "")
	payments := e.team(org, blake)
	name := e.teamName(payments)
	e.extraAddress(payments, "it@CONTOSO.example", true, true, true)
	e.extraAddress(payments, "ops@fabrikam.example", true, true, true)
	e.extraAddress(payments, "eu@eu.contoso.example", true, true, true)
	d := e.deliverer(notify.Resolvers(e.pool)...)
	deliver := func(ev notify.Event) []string {
		t.Helper()
		id := e.record(ev)
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		return e.recipients(id)
	}
	digest := notify.Event{Kind: notify.KindTeamDigest, TeamMembersOf: &payments, Data: teamData{"Contoso", name}}
	notice := notify.Event{Kind: notify.KindExtraAddressAdded, Addresses: []string{"ops@fabrikam.example"},
		Data: notify.ExtraAddressAddedData{OrganizationName: "Contoso", TeamName: name, Address: "ops@fabrikam.example", Digest: true}}

	if got, want := deliver(digest), []string{"blake@contoso.example", "it@contoso.example"}; !slices.Equal(got, want) {
		t.Errorf("allowing contoso.example, the sender's: %v, want %v", got, want)
	}
	if got := deliver(notice); len(got) != 0 {
		t.Errorf("the first notice outside the Allowed domains went to %v", got)
	}
	e.setAllowed(false, "fabrikam.example", "eu.contoso.example")
	if got, want := deliver(digest), []string{"blake@contoso.example", "eu@eu.contoso.example", "ops@fabrikam.example"}; !slices.Equal(got, want) {
		t.Errorf("allowing fabrikam.example and eu.contoso.example: %v, want %v", got, want)
	}
	if got, want := deliver(notice), []string{"ops@fabrikam.example"}; !slices.Equal(got, want) {
		t.Errorf("the first notice inside the Allowed domains went to %v, want %v", got, want)
	}
	e.setAllowed(true)
	if got, want := deliver(digest), []string{"blake@contoso.example", "eu@eu.contoso.example", "it@contoso.example", "ops@fabrikam.example"}; !slices.Equal(got, want) {
		t.Errorf("allowing any domain: %v, want %v", got, want)
	}
	e.setAllowed(false)
	if got, want := deliver(digest), []string{"blake@contoso.example"}; !slices.Equal(got, want) {
		t.Errorf("with no Allowed domains: %v, want %v", got, want)
	}
}

// TestBindingExtraAddressDomainAtSend: a Rotation binding's extra
// addresses, and their first notices, are checked against the Allowed
// domains as Lookout sends, as a Team's and the Organization digest's are,
// before Dedupe: a blocked address that is also a Team member's still gets
// the email as a Team member.
func TestBindingExtraAddressDomainAtSend(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	blake := e.account(org, "member", "blake@fabrikam.example", "")
	payments := e.team(org, blake)
	name := e.teamName(payments)
	d := e.deliverer(notify.Resolvers(e.pool)...)
	deliver := func(ev notify.Event) map[string]string {
		t.Helper()
		id := e.record(ev)
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		return e.reasons(id)
	}
	rotated := notify.Event{
		Kind: notify.KindRotated, TeamMembersOf: &payments,
		Addresses: []string{"vendor@contoso.example", "ops@fabrikam.example", "Blake@fabrikam.example"},
		Data:      notify.RotatedData{OrganizationName: "Contoso", TeamName: name, AppRegistrationName: "Payroll API", NewKeyID: uuid.NewString()},
	}
	want := map[string]string{"vendor@contoso.example": "team_recipient/" + name, "blake@fabrikam.example": "team_member/" + name}
	if got := deliver(rotated); !maps.Equal(got, want) {
		t.Errorf("Rotated: %v, want %v", got, want)
	}
	orphan := notify.Event{
		Kind: notify.KindOrphanReported, TeamMembersOf: &payments, Addresses: []string{"vendor@contoso.example", "ops@fabrikam.example"},
		Data: notify.OrphanData{OrganizationName: "Contoso", TeamName: name, AppRegistrationName: "Payroll API", KeyID: uuid.NewString()},
	}
	want = map[string]string{"vendor@contoso.example": "team_recipient/" + name, "blake@fabrikam.example": "team_member/" + name}
	if got := deliver(orphan); !maps.Equal(got, want) {
		t.Errorf("an orphaned client secret reported: %v, want %v", got, want)
	}
	notice := func(address string) notify.Event {
		return notify.Event{Kind: notify.KindExtraAddressAdded, Addresses: []string{address}, Data: notify.ExtraAddressAddedData{
			List: notify.ExtraAddressListRotationBinding, OrganizationName: "Contoso", TeamName: name, Address: address,
			AppRegistrationName: "Payroll API", KeyVaultSecretName: "payroll-client-secret",
		}}
	}
	if got := deliver(notice("ops@fabrikam.example")); len(got) != 0 {
		t.Errorf("the first notice outside the Allowed domains went to %v", got)
	}
	if got, want := deliver(notice("vendor@contoso.example")), map[string]string{"vendor@contoso.example": "team_recipient/" + name}; !maps.Equal(got, want) {
		t.Errorf("the first notice inside them: %v, want %v", got, want)
	}

	e.setAllowed(false, "fabrikam.example")
	want = map[string]string{"ops@fabrikam.example": "team_recipient/" + name, "blake@fabrikam.example": "team_recipient/" + name}
	if got := deliver(rotated); !maps.Equal(got, want) {
		t.Errorf("Rotated, allowing fabrikam.example: %v, want %v", got, want)
	}
}

// TestTeamExtraAddressDedupe: an extra address resolves last, so a path
// with an Account, or a Rotation binding's extra address, that reaches the
// same address keeps its own reason, and the email goes once. A binding's
// extra address gets the binding's events even when the Team's switch for
// that group is off. An extra address that is a Team member's email or
// UPN is left to the member path, whose Opt-outs decide: a Team owner
// can't override a member's choice by listing their address.
func TestTeamExtraAddressDedupe(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	blake := e.account(org, "member", "blake@contoso.example", "")
	dana := e.account(org, "member", "dana@contoso.example", "")
	frank := e.account(org, "member", "frank@contoso.example", "frank.upn@contoso.example")
	payments := e.team(org, blake)
	e.member(payments, dana)
	e.member(payments, frank)
	name := e.teamName(payments)
	e.extraAddress(payments, "vendor@contoso.example", true, false, false)
	e.extraAddress(payments, "DANA@contoso.example", true, true, true)
	e.extraAddress(payments, "frank.upn@contoso.example", true, true, true)
	d := e.deliverer(notify.Resolvers(e.pool)...)
	deliver := func(ev notify.Event) map[string]string {
		t.Helper()
		id := e.record(ev)
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		return e.reasons(id)
	}
	rotated := notify.Event{
		Kind: notify.KindRotated, TeamMembersOf: &payments, Addresses: []string{"Vendor@contoso.example"},
		Data: notify.RotatedData{OrganizationName: "Contoso", TeamName: name, AppRegistrationName: "Payroll API", NewKeyID: uuid.NewString()},
	}
	members := map[string]string{
		"blake@contoso.example": "team_member/" + name,
		"dana@contoso.example":  "team_member/" + name,
		"frank@contoso.example": "team_member/" + name,
	}
	want := maps.Clone(members)
	want["vendor@contoso.example"] = "team_recipient/" + name
	if got := deliver(rotated); !maps.Equal(got, want) {
		t.Errorf("Rotated: %v, want %v", got, want)
	}
	digest := notify.Event{Kind: notify.KindTeamDigest, TeamMembersOf: &payments, Data: teamData{"Contoso", name}}
	want = maps.Clone(members)
	want["vendor@contoso.example"] = "team_address/" + name
	if got := deliver(digest); !maps.Equal(got, want) {
		t.Errorf("the Team digest: %v, want %v", got, want)
	}

	// Dana and Frank turn off the Team digest: their addresses on the
	// Team's list don't bring it back.
	e.optOut(payments, dana, notify.GroupDigest)
	e.optOut(payments, frank, notify.GroupDigest)
	want = map[string]string{"blake@contoso.example": "team_member/" + name, "vendor@contoso.example": "team_address/" + name}
	if got := deliver(digest); !maps.Equal(got, want) {
		t.Errorf("the Team digest, with Dana and Frank opted out: %v, want %v", got, want)
	}
}

// TestTeamDigestCountsMatchDeliveries: the Team digest's count of who it
// goes to, which Send now shows and checks, is who the Deliverer sends it
// to: Team members who haven't turned it off, and extra addresses with it
// on, in the Allowed domains, that aren't a member's own, whichever
// domains those are: the sender's, another, any or none.
func TestTeamDigestCountsMatchDeliveries(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	blake := e.account(org, "member", "blake@contoso.example", "")
	dana := e.account(org, "member", "dana@contoso.example", "")
	noAddress := e.account(org, "member", "", "")
	payments := e.team(org, blake)
	e.member(payments, dana)
	e.member(payments, noAddress)
	name := e.teamName(payments)
	e.optOut(payments, dana, notify.GroupDigest)
	e.extraAddress(payments, "it@contoso.example", true, false, false)
	e.extraAddress(payments, "oncall@contoso.example", false, true, true)
	e.extraAddress(payments, "ops@fabrikam.example", true, false, false)
	e.extraAddress(payments, "dana@contoso.example", true, false, false)
	e.extraAddress(payments, "Blake@Contoso.example", true, false, false)

	d := e.deliverer(notify.Resolvers(e.pool)...)
	for _, c := range []struct {
		name      string
		anyDomain bool
		domains   []string
		want      []string
	}{
		{"the sender's domain", false, []string{"contoso.example"}, []string{"blake@contoso.example", "it@contoso.example"}},
		{"another domain", false, []string{"fabrikam.example"}, []string{"blake@contoso.example", "ops@fabrikam.example"}},
		{"any domain", true, nil, []string{"blake@contoso.example", "it@contoso.example", "ops@fabrikam.example"}},
		{"none", false, nil, []string{"blake@contoso.example"}},
	} {
		e.setAllowed(c.anyDomain, c.domains...)
		n, err := dbq.New(e.pool).CountTeamDigestRecipients(t.Context(), dbq.CountTeamDigestRecipientsParams{OrganizationID: org, TeamID: payments})
		if err != nil {
			t.Fatal(err)
		}
		if n.Members != 2 || n.MembersReceiving != 1 || int(n.ExtraAddresses) != len(c.want)-1 {
			t.Errorf("%s: counts %+v, want 2 members, 1 receiving and %d extra addresses", c.name, n, len(c.want)-1)
		}
		id := e.record(notify.Event{Kind: notify.KindTeamDigest, TeamMembersOf: &payments, Data: teamData{"Contoso", name}})
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		got := e.recipients(id)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: went to %v, want %v", c.name, got, c.want)
		}
		if int(n.MembersReceiving+n.ExtraAddresses) != len(got) {
			t.Errorf("%s: counted %d recipients, delivered to %d", c.name, n.MembersReceiving+n.ExtraAddresses, len(got))
		}
	}
}

// setContact sets the Organization's Notification contact, or clears it.
func (e *env) setContact(contact string) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `UPDATE organizations SET notification_contact = nullif($1, '') WHERE id = $2`,
		contact, e.admin.OrgID); err != nil {
		e.t.Fatal(err)
	}
}

// TestDeliveredFooters: the footers the Deliverer sends, as the database
// says when it sends: a Team member's Needs attention links to stop it for
// that Team, a Team owner's says they're one and links to stop it too, and
// a Team's extra address is told whom to ask, and to write to the
// Notification contact, with a List-Unsubscribe header to it, only while
// there is one.
func TestDeliveredFooters(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	// Blake's address is mixed case, as Entra may give it, and Dana owns
	// another Team: whether the footer says they're a Team owner is asked
	// of this email's Team, ignoring case.
	blake := e.account(org, "member", "Blake@Contoso.example", "")
	dana := e.account(org, "member", "Dana@Contoso.example", "")
	payments := e.team(org, blake)
	e.member(payments, dana)
	e.team(org, dana)
	name := e.teamName(payments)
	e.extraAddress(payments, "it@contoso.example", true, true, true)
	d := e.deliverer(notify.Resolvers(e.pool)...)
	d.PublicBaseURL = "https://lookout.contoso.example"
	stop := "https://lookout.contoso.example/o/contoso/notifications?team=" + payments.String() + "&stop=attention"
	unsubscribe := "List-Unsubscribe: <mailto:lookout-admins@contoso.example?subject=Remove%20it%40contoso.example%20from%20the%20" +
		strings.ReplaceAll(name, " ", "%20") + "%20Team%27s%20notifications>\r\n"

	send := func() map[string]mail.Sent {
		t.Helper()
		before := len(e.mailer.Sent())
		id := e.record(notify.Event{Kind: notify.KindRotationFailed, TeamMembersOf: &payments, Data: notify.RotationFailedData{
			OrganizationName: "Contoso", TeamName: name, AppRegistrationName: "Payroll API", Failures: 1, Error: "Forbidden",
		}})
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		out := map[string]mail.Sent{}
		for _, s := range e.mailer.Sent()[before:] {
			out[strings.ToLower(s.Message.To)] = s
		}
		return out
	}

	e.setContact("lookout-admins@contoso.example")
	sent := send()
	if got := sent["blake@contoso.example"].Message.Text; !strings.Contains(flat(got), "because you’re a Team owner of the "+name+" Team.") ||
		!strings.Contains(got, "Stop Needs attention emails from the "+name+" Team:\n"+stop+"\n") ||
		strings.Contains(got, "always get") {
		t.Errorf("the Team owner's footer, want they're a Team owner and a link to %s:\n%s", stop, got)
	}
	if got := sent["dana@contoso.example"].Message.Text; !strings.Contains(flat(got), "because you’re a member of the "+name+" Team.") {
		t.Errorf("the Team member's footer, want they're a member:\n%s", got)
	}
	if got := sent["dana@contoso.example"].Message.Text; !strings.Contains(got, "Stop Needs attention emails from the "+name+" Team:\n"+stop+"\n") {
		t.Errorf("the Team member's footer, want a link to %s:\n%s", stop, got)
	}
	for _, who := range []string{"blake@contoso.example", "dana@contoso.example"} {
		if strings.Contains(string(sent[who].MIME), "List-Unsubscribe") {
			t.Errorf("%s, a Team member, got a List-Unsubscribe header", who)
		}
	}
	it := sent["it@contoso.example"]
	if got := flat(it.Message.Text); !strings.Contains(got, "ask a Team owner of the "+name+" Team to remove it, or write to lookout-admins@contoso.example.") ||
		strings.Contains(got, "Manage your notifications") {
		t.Errorf("the extra address's footer:\n%s", it.Message.Text)
	}
	if !strings.Contains(string(it.MIME), "\r\n"+unsubscribe) {
		t.Errorf("the extra address's MIME lacks %q:\n%s", unsubscribe, it.MIME)
	}

	e.setContact("")
	it = send()["it@contoso.example"]
	if got := flat(it.Message.Text); !strings.Contains(got, "ask a Team owner of the "+name+" Team or an Organization admin of Contoso to remove it.") {
		t.Errorf("the extra address's footer without a contact:\n%s", it.Message.Text)
	}
	if strings.Contains(string(it.MIME), "List-Unsubscribe") {
		t.Error("the extra address got a List-Unsubscribe header without a contact")
	}
}

// flat is s with each run of white space one space.
func flat(s string) string { return strings.Join(strings.Fields(s), " ") }
