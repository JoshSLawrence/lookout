package notify_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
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

// setSender changes the Mail connection's sender mailbox.
func (e *env) setSender(sender string) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `UPDATE mail_connections SET sender_mailbox = $1`, sender); err != nil {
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
// domain again as it sends: one outside the Mail connection's sender
// domain, ignoring case, gets nothing, the first notice included; a new
// sender mailbox moves which addresses get the email at once; and with no
// Mail connection none does. Other paths aren't affected.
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
		t.Errorf("sending as lookout@contoso.example: %v, want %v", got, want)
	}
	if got := deliver(notice); len(got) != 0 {
		t.Errorf("the first notice outside the domain went to %v", got)
	}
	e.setSender("Lookout@Fabrikam.example")
	if got, want := deliver(digest), []string{"blake@contoso.example", "ops@fabrikam.example"}; !slices.Equal(got, want) {
		t.Errorf("sending as Lookout@Fabrikam.example: %v, want %v", got, want)
	}
	if got, want := deliver(notice), []string{"ops@fabrikam.example"}; !slices.Equal(got, want) {
		t.Errorf("the first notice inside the domain went to %v, want %v", got, want)
	}
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM mail_connections`); err != nil {
		t.Fatal(err)
	}
	if got, want := deliver(digest), []string{"blake@contoso.example"}; !slices.Equal(got, want) {
		t.Errorf("with no Mail connection: %v, want %v", got, want)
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
// on, in the sender's domain, that aren't a member's own.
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

	n, err := dbq.New(e.pool).CountTeamDigestRecipients(t.Context(), dbq.CountTeamDigestRecipientsParams{OrganizationID: org, TeamID: payments})
	if err != nil {
		t.Fatal(err)
	}
	if n.Members != 2 || n.MembersReceiving != 1 || n.ExtraAddresses != 1 {
		t.Errorf("counts: %+v, want 2 members, 1 receiving and 1 extra address", n)
	}
	d := e.deliverer(notify.Resolvers(e.pool)...)
	id := e.record(notify.Event{Kind: notify.KindTeamDigest, TeamMembersOf: &payments, Data: teamData{"Contoso", name}})
	if err := d.Deliver(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	got := e.recipients(id)
	if want := []string{"blake@contoso.example", "it@contoso.example"}; !slices.Equal(got, want) {
		t.Errorf("went to %v, want %v", got, want)
	}
	if int(n.MembersReceiving+n.ExtraAddresses) != len(got) {
		t.Errorf("counted %d recipients, delivered to %d", n.MembersReceiving+n.ExtraAddresses, len(got))
	}
}
