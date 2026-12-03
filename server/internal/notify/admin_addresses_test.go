package notify_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// adminAddress adds address to Organization admin email's extra addresses,
// getting the groups that are on. It's written straight to the table, so
// it skips the checks package extraaddress makes when one is added, as an
// address saved before its owner joined would.
func (e *env) adminAddress(address string, routine, attention, claimRequests bool) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `INSERT INTO organization_admin_extra_addresses
		(organization_id, address, address_key, receives_routine, receives_attention, receives_claim_requests)
		VALUES ($1, $2, lower($2), $3, $4, $5)`,
		e.admin.OrgID, address, routine, attention, claimRequests); err != nil {
		e.t.Fatal(err)
	}
}

// deliverAll returns a function that records an event, delivers it through
// every resolver, and returns its deliveries' reasons (env.reasons).
func (e *env) deliverAll(d *notify.Deliverer) func(notify.Event) map[string]string {
	return func(ev notify.Event) map[string]string {
		e.t.Helper()
		id := e.record(ev)
		if err := d.Deliver(e.t.Context(), id, false); err != nil {
			e.t.Fatal(err)
		}
		return e.reasons(id)
	}
}

// TestRecordRefusesAdminKindWithoutGroup: an event of a kind in no group of
// Organization admin email can't go to Organization admins, so no admin
// email is one its extra addresses can never get.
func TestRecordRefusesAdminKindWithoutGroup(t *testing.T) {
	e := newEnv(t)
	tx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	_, err = e.records.Record(t.Context(), tx, e.admin.OrgID, notify.Event{
		Kind: notify.KindRotated, OrganizationAdmins: true, Data: teamData{"Contoso", "Payments"},
	})
	if err == nil || !strings.Contains(err.Error(), "adminGroups") {
		t.Errorf("recording Rotated for Organization admins: %v, want it refused", err)
	}
}

// TestOrganizationAdminExtraAddressGroups: an Organization admin email
// extra address gets each kind recorded for Organization admins whose group
// is switched on for it, with its own reason and no Team, and nothing of an
// event that doesn't go to Organization admins, even of a kind in one of
// its groups, such as Rotation failed to a Team alone.
func TestOrganizationAdminExtraAddressGroups(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	blake := e.account(org, "member", "blake@contoso.example", "")
	payments := e.team(org, blake)
	e.adminAddress("Routine@contoso.example", true, false, false)
	e.adminAddress("attention@contoso.example", false, true, false)
	e.adminAddress("claims@contoso.example", false, false, true)
	e.adminAddress("paused@contoso.example", false, false, false)
	e.adminAddress("everything@contoso.example", true, true, true)
	byGroup := map[notify.Group]string{
		notify.GroupRoutine: "routine@contoso.example", notify.GroupAttention: "attention@contoso.example",
		notify.GroupClaimRequests: "claims@contoso.example",
	}
	deliver := e.deliverAll(e.deliverer(notify.Resolvers(e.pool)...))

	for k, g := range adminKinds {
		want := map[string]string{byGroup[g]: "organization_admin_address", "everything@contoso.example": "organization_admin_address"}
		if got := deliver(notify.Event{Kind: k, OrganizationAdmins: true, Data: teamData{"Contoso", ""}}); !maps.Equal(got, want) {
			t.Errorf("%s (%s) went to %v, want %v", k, g, got, want)
		}
	}
	want := map[string]string{"blake@contoso.example": "team_member/" + e.teamName(payments)}
	if got := deliver(notify.Event{Kind: notify.KindRotationFailed, TeamMembersOf: &payments, Data: teamData{"Contoso", e.teamName(payments)}}); !maps.Equal(got, want) {
		t.Errorf("Rotation failed to the Team alone went to %v, want %v", got, want)
	}
}

// TestOrganizationAdminExtraAddressBlocked: an Organization admin email
// extra address outside the Allowed domains gets nothing, its first notice
// included; one that is now an Organization admin's email or UPN, ignoring
// case, gets it only as that admin; one that is now a plain member's keeps
// getting it as an extra address, as the Organization digest's does.
func TestOrganizationAdminExtraAddressBlocked(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	e.account(org, "admin", "erin@contoso.example", "Erin.UPN@contoso.example")
	e.account(org, "member", "blake@contoso.example", "")
	e.adminAddress("ops@fabrikam.example", true, true, true)
	e.adminAddress("erin.upn@CONTOSO.example", true, true, true)
	e.adminAddress("Blake@contoso.example", true, true, true)
	e.adminAddress("it-admins@contoso.example", true, true, true)
	deliver := e.deliverAll(e.deliverer(notify.Resolvers(e.pool)...))

	failing := notify.Event{Kind: notify.KindCheckFailing, OrganizationAdmins: true, Data: teamData{"Contoso", ""}}
	want := map[string]string{
		"erin@contoso.example":      "organization_admin",
		"blake@contoso.example":     "organization_admin_address",
		"it-admins@contoso.example": "organization_admin_address",
	}
	if got := deliver(failing); !maps.Equal(got, want) {
		t.Errorf("a failing check went to %v, want %v", got, want)
	}
	notice := func(address string) notify.Event {
		return notify.Event{Kind: notify.KindExtraAddressAdded, Addresses: []string{address}, Data: notify.ExtraAddressAddedData{
			List: notify.ExtraAddressListOrganizationAdmins, OrganizationName: "Contoso", Address: address, Attention: true,
		}}
	}
	if got := deliver(notice("ops@fabrikam.example")); len(got) != 0 {
		t.Errorf("the first notice outside the Allowed domains went to %v", got)
	}
	if got, want := deliver(notice("it-admins@contoso.example")), map[string]string{"it-admins@contoso.example": "organization_admin_address"}; !maps.Equal(got, want) {
		t.Errorf("the first notice: %v, want %v", got, want)
	}

	e.setAllowed(false, "fabrikam.example", "contoso.example")
	want["ops@fabrikam.example"] = "organization_admin_address"
	if got := deliver(failing); !maps.Equal(got, want) {
		t.Errorf("a failing check, allowing fabrikam.example: %v, want %v", got, want)
	}
}

// TestMailboxOnTwoLists: a mailbox that is one of a Team's extra addresses
// and one of Organization admin email's gets one email for an event, with
// the first path's reason: the Team's, since Organization admin email's
// extra addresses resolve last (docs/design/proposals/admin-email.md
// §12.1). Addresses match ignoring case and the spaces around them, but a
// +tag makes another address. Each list's switches decide only its own
// path.
func TestMailboxOnTwoLists(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	blake := e.account(org, "member", "blake@contoso.example", "")
	payments := e.team(org, blake)
	name := e.teamName(payments)
	deliver := e.deliverAll(e.deliverer(notify.Resolvers(e.pool)...))
	clear := func() {
		t.Helper()
		for _, table := range []string{"team_extra_addresses", "organization_admin_extra_addresses"} {
			if _, err := e.pool.Exec(t.Context(), `DELETE FROM `+table); err != nil {
				t.Fatal(err)
			}
		}
	}
	rotationFailed := func(addresses ...string) notify.Event {
		return notify.Event{
			Kind: notify.KindRotationFailed, TeamMembersOf: &payments, OrganizationAdmins: true, Addresses: addresses,
			Data: notify.RotationFailedData{OrganizationName: "Contoso", TeamName: name, AppRegistrationName: "Payroll API", Failures: 5, Error: "x"},
		}
	}
	blakeAsMember := "team_member/" + name

	for _, c := range []struct {
		name    string
		team    string
		teamOn  bool
		admin   string
		binding []string
		ev      func() notify.Event
		want    map[string]string
	}{
		{name: "the same address on both lists", team: "ops@contoso.example", teamOn: true, admin: "ops@contoso.example",
			want: map[string]string{"ops@contoso.example": "team_address/" + name}},
		{name: "in a different case on each", team: "Ops@Contoso.example", teamOn: true, admin: "ops@contoso.EXAMPLE",
			want: map[string]string{"ops@contoso.example": "team_address/" + name}},
		{name: "a +tag on one list", team: "ops+lookout@contoso.example", teamOn: true, admin: "ops@contoso.example",
			want: map[string]string{"ops+lookout@contoso.example": "team_address/" + name, "ops@contoso.example": "organization_admin_address"}},
		{name: "Needs attention off on the Team's", team: "ops@contoso.example", teamOn: false, admin: "ops@contoso.example",
			want: map[string]string{"ops@contoso.example": "organization_admin_address"}},
		{name: "on the Rotation binding too", team: "ops@contoso.example", teamOn: true, admin: "ops@contoso.example",
			binding: []string{"OPS@contoso.example"},
			want:    map[string]string{"ops@contoso.example": "team_recipient/" + name}},
		{name: "a failing check, which no Team gets", team: "ops@contoso.example", teamOn: true, admin: "ops@contoso.example",
			ev: func() notify.Event {
				return notify.Event{Kind: notify.KindCheckFailing, OrganizationAdmins: true, Data: teamData{"Contoso", ""}}
			},
			want: map[string]string{"ops@contoso.example": "organization_admin_address"}},
	} {
		clear()
		e.extraAddress(payments, c.team, true, true, c.teamOn)
		e.adminAddress(c.admin, false, true, false)
		ev := rotationFailed(c.binding...)
		want := maps.Clone(c.want)
		if c.ev != nil {
			ev = c.ev()
		} else {
			want["blake@contoso.example"] = blakeAsMember
		}
		if got := deliver(ev); !maps.Equal(got, want) {
			t.Errorf("%s: went to %v, want %v", c.name, got, want)
		}
	}
}

// TestOrganizationAdminExtraAddressFooter: what the Deliverer sends an
// Organization admin email extra address: its own footer, which says an
// Organization admin added it and whom to ask, links only to Open Lookout,
// and has a List-Unsubscribe header to the Notification contact only while
// there is one. A Rotation failed email tells it the error, which may name
// the Registered vault: an Organization admin chose it to read what
// Organization admins read.
func TestOrganizationAdminExtraAddressFooter(t *testing.T) {
	const secret = "The Registered vault Payments production refused Lookout."
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	blake := e.account(org, "member", "blake@contoso.example", "")
	payments := e.team(org, blake)
	name := e.teamName(payments)
	e.adminAddress("it-admins@contoso.example", false, true, false)
	d := e.deliverer(notify.Resolvers(e.pool)...)
	d.PublicBaseURL = "https://lookout.contoso.example"
	unsubscribe := "List-Unsubscribe: <mailto:lookout-admins@contoso.example?subject=Remove%20it-admins%40contoso.example%20from%20" +
		"Contoso%27s%20Organization%20admin%20notifications>\r\n"

	send := func() mail.Sent {
		t.Helper()
		before := len(e.mailer.Sent())
		id := e.record(notify.Event{Kind: notify.KindRotationFailed, TeamMembersOf: &payments, OrganizationAdmins: true,
			Data: notify.RotationFailedData{OrganizationName: "Contoso", TeamName: name, AppRegistrationName: "Payroll API", Failures: 5, Error: secret}})
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		for _, s := range e.mailer.Sent()[before:] {
			if strings.EqualFold(s.Message.To, "it-admins@contoso.example") {
				return s
			}
		}
		t.Fatal("the extra address got nothing")
		return mail.Sent{}
	}

	e.setContact("lookout-admins@contoso.example")
	it := send()
	if got := flat(it.Message.Text); !strings.Contains(got, "because an Organization admin of Contoso added this address to the Organization admins’ notifications. "+
		"To stop these emails, ask an Organization admin of Contoso to remove it, or write to lookout-admins@contoso.example.") ||
		strings.Contains(got, "Manage your notifications") || strings.Contains(got, "notifications?") {
		t.Errorf("the extra address's footer:\n%s", it.Message.Text)
	}
	if !strings.Contains(string(it.MIME), "\r\n"+unsubscribe) {
		t.Errorf("the extra address's MIME lacks %q:\n%s", unsubscribe, it.MIME)
	}
	if !strings.Contains(flat(it.Message.Text), secret) {
		t.Errorf("the extra address isn't told why the rotation failed:\n%s", it.Message.Text)
	}

	e.setContact("")
	it = send()
	if got := flat(it.Message.Text); !strings.Contains(got, "ask an Organization admin of Contoso to remove it.") {
		t.Errorf("the extra address's footer without a contact:\n%s", it.Message.Text)
	}
	if strings.Contains(string(it.MIME), "List-Unsubscribe") {
		t.Error("the extra address got a List-Unsubscribe header without a contact")
	}
}
