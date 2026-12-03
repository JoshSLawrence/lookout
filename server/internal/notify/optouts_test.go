package notify_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// optOut records that account opted out of group for team.
func (e *env) optOut(team, account uuid.UUID, groups ...notify.Group) {
	e.t.Helper()
	for _, g := range groups {
		if _, err := e.pool.Exec(e.t.Context(), `INSERT INTO team_email_opt_outs (team_id, account_id, organization_id, email_group)
			SELECT $1, $2, organization_id, $3 FROM teams WHERE id = $1`, team, account, string(g)); err != nil {
			e.t.Fatal(err)
		}
	}
}

// clearOptOuts deletes every Opt-out.
func (e *env) clearOptOuts() {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `DELETE FROM team_email_opt_outs`); err != nil {
		e.t.Fatal(err)
	}
}

// teamData is data any Team email renders from.
type teamData struct {
	OrganizationName string `json:"organizationName"`
	TeamName         string `json:"teamName"`
}

// TestOptOutGroups: a Team member who opted out of a group doesn't get the
// Team's email of the kinds in it, and gets every other kind. A Team owner's
// Opt-outs apply as a Team member's do, Needs attention included, and so
// does a row from when they were a Team member. Membership requests and
// claim request decisions to Team owners,
// and kinds in no group, go whatever anyone opted out of.
func TestOptOutGroups(t *testing.T) {
	e := newEnv(t)
	org := e.admin.OrgID
	blake := e.account(org, "member", "blake@contoso.example", "")
	dana := e.account(org, "member", "dana@contoso.example", "")
	erin := e.account(org, "member", "erin@contoso.example", "")
	payments := e.team(org, blake)
	e.member(payments, dana)
	e.member(payments, erin)
	name := e.teamName(payments)
	d := e.deliverer(notify.Resolvers(e.pool)...)
	deliver := func(ev notify.Event) []string {
		t.Helper()
		id := e.record(ev)
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		return e.recipients(id)
	}
	everyone := []string{"blake@contoso.example", "dana@contoso.example", "erin@contoso.example"}
	withoutDana := []string{"blake@contoso.example", "erin@contoso.example"}

	// No Opt-outs: everyone gets every kind.
	for k := range teamKinds {
		if got := deliver(notify.Event{Kind: k, TeamMembersOf: &payments, Data: teamData{"Contoso", name}}); !slices.Equal(got, everyone) {
			t.Errorf("%s with no Opt-outs went to %v, want %v", k, got, everyone)
		}
	}

	// Dana opts out of one group at a time.
	for _, g := range notify.Groups {
		e.clearOptOuts()
		e.optOut(payments, dana, g)
		for k, kg := range teamKinds {
			want := everyone
			if kg == g {
				want = withoutDana
			}
			if got := deliver(notify.Event{Kind: k, TeamMembersOf: &payments, Data: teamData{"Contoso", name}}); !slices.Equal(got, want) {
				t.Errorf("Dana opted out of %s: %s went to %v, want %v", g, k, got, want)
			}
		}
	}

	// Blake, a Team owner, opts out of one group at a time, Needs
	// attention included.
	withoutBlake := []string{"dana@contoso.example", "erin@contoso.example"}
	for _, g := range notify.Groups {
		e.clearOptOuts()
		e.optOut(payments, blake, g)
		for k, kg := range teamKinds {
			want := everyone
			if kg == g {
				want = withoutBlake
			}
			if got := deliver(notify.Event{Kind: k, TeamMembersOf: &payments, Data: teamData{"Contoso", name}}); !slices.Equal(got, want) {
				t.Errorf("Blake, a Team owner, opted out of %s: %s went to %v, want %v", g, k, got, want)
			}
		}
	}

	// Blake and Dana have rows for every group: neither gets any of the
	// Team's email.
	e.clearOptOuts()
	e.optOut(payments, blake, notify.Groups...)
	e.optOut(payments, dana, notify.Groups...)
	for k := range teamKinds {
		if got := deliver(notify.Event{Kind: k, TeamMembersOf: &payments, Data: teamData{"Contoso", name}}); !slices.Equal(got, []string{"erin@contoso.example"}) {
			t.Errorf("Blake and Dana opted out of everything: %s went to %v, want only Erin", k, got)
		}
	}

	// What no Opt-out stops: requests that wait for a Team owner's
	// decision, and a kind in no group, even sent to the Team's members.
	for _, c := range []struct {
		name string
		ev   notify.Event
		want []string
	}{
		{"Membership request to Team owners", notify.Event{
			Kind: notify.KindMembershipRequestSubmitted, TeamOwnersOf: &payments,
			Data: notify.MembershipRequestSubmittedData{OrganizationName: "Contoso", TeamName: name, RequestedBy: "Sam"},
		}, []string{"blake@contoso.example"}},
		{"claim request decision to Team owners", notify.Event{
			Kind: notify.KindClaimRequestDecided, TeamOwnersOf: &payments,
			Data: notify.ClaimRequestDecidedData{OrganizationName: "Contoso", TeamName: name, AppRegistrationName: "Payroll API", Approved: true},
		}, []string{"blake@contoso.example"}},
		{"a kind in no group, to the Team's members", notify.Event{
			Kind: notify.KindMembershipRequestSubmitted, TeamOwnersOf: &payments, TeamMembersOf: &payments,
			Data: notify.MembershipRequestSubmittedData{OrganizationName: "Contoso", TeamName: name, RequestedBy: "Sam"},
		}, everyone},
	} {
		if got := deliver(c.ev); !slices.Equal(got, c.want) {
			t.Errorf("%s went to %v, want %v", c.name, got, c.want)
		}
	}
}

// TestOptOutKeepsOtherPaths: an Opt-out removes the opted-out member from
// the Team's paths before Dedupe, so every other path to them still
// reaches them, once, with its own reason: their own Subscription, the
// Organization admin path, a Team digest they send themselves, and another
// Team's email. The Team's paths include a Rotation binding's extra
// address that is the member's own email or UPN, which a Team owner can't
// use to override the member's choice; other extra addresses still get it.
// Dropping them after Dedupe instead fails this test: Dedupe keeps the
// Team's path to a person who also has a Subscription, so dropping it then
// would drop the email their Subscription asked for.
func TestOptOutKeepsOtherPaths(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	ctx := t.Context()
	org := e.admin.OrgID
	if _, err := e.pool.Exec(ctx, `UPDATE accounts SET email = 'avery@contoso.example' WHERE id = $1`, e.admin.AccountID); err != nil {
		t.Fatal(err)
	}
	blake := e.account(org, "member", "blake@contoso.example", "")
	dana := e.account(org, "member", "dana@contoso.example", "")
	frank := e.account(org, "member", "frank@contoso.example", "frank.upn@contoso.example")
	payments := e.team(org, blake)
	e.member(payments, dana)
	e.member(payments, frank)
	e.member(payments, e.admin.AccountID)
	ledger := e.team(org, blake)
	e.member(ledger, dana)
	paymentsName, ledgerName := e.teamName(payments), e.teamName(ledger)

	// Payroll API, which Payments claims, and which Dana's own
	// Subscription matches.
	tenant := uuid.New()
	if _, err := e.pool.Exec(ctx, `INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
		VALUES ($1, $2, 'Contoso', gen_random_uuid(), 1, '\x00')`, tenant, org); err != nil {
		t.Fatal(err)
	}
	var app uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name)
		VALUES ($1, $2, gen_random_uuid(), gen_random_uuid(), 'Payroll API') RETURNING id`, org, tenant).Scan(&app); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO claims (app_registration_id, organization_id, team_id, method) VALUES ($1, $2, $3, 'organization_admin')`,
		app, org, payments); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO subscriptions (organization_id, account_id, event_kinds, app_registration_name_pattern)
		VALUES ($1, $2, ARRAY['rotation_failed', 'rotated'], 'Payroll*')`, org, dana); err != nil {
		t.Fatal(err)
	}

	// Dana, Frank and Avery, an Organization admin, opt out of everything
	// Payments sends.
	e.optOut(payments, dana, notify.Groups...)
	e.optOut(payments, frank, notify.Groups...)
	e.optOut(payments, e.admin.AccountID, notify.Groups...)

	d := e.deliverer(notify.Resolvers(e.pool)...)
	deliver := func(ev notify.Event) map[string]string {
		t.Helper()
		id := e.record(ev)
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		return e.reasons(id)
	}
	failed := notify.RotationFailedData{OrganizationName: "Contoso", TeamName: paymentsName, AppRegistrationName: "Payroll API", Failures: 5, Error: "x"}
	rotated := notify.RotatedData{OrganizationName: "Contoso", TeamName: paymentsName, AppRegistrationName: "Payroll API", NewKeyID: uuid.NewString()}

	for _, c := range []struct {
		name string
		ev   notify.Event
		want map[string]string
	}{
		{
			// Dana's Subscription still reaches her, once. Avery still gets
			// it as an Organization admin. Dana's and Frank's own addresses
			// on the Rotation binding, by email and by UPN, ignoring case,
			// are dropped with them; the service desk's isn't.
			"Rotation failed", notify.Event{
				Kind: notify.KindRotationFailed, TeamMembersOf: &payments, AppRegistrationID: &app, OrganizationAdmins: true,
				Addresses: []string{"Dana@Contoso.example", "FRANK.UPN@contoso.example", "service-desk@contoso.example"}, Data: failed,
			}, map[string]string{
				"blake@contoso.example":        "team_member/" + paymentsName,
				"dana@contoso.example":         "subscription",
				"avery@contoso.example":        "organization_admin",
				"service-desk@contoso.example": "team_recipient/" + paymentsName,
			},
		},
		{
			"Rotated", notify.Event{
				Kind: notify.KindRotated, TeamMembersOf: &payments, AppRegistrationID: &app,
				Addresses: []string{"frank@contoso.example"}, Data: rotated,
			}, map[string]string{
				"blake@contoso.example": "team_member/" + paymentsName,
				"dana@contoso.example":  "subscription",
			},
		},
		{
			// A Team digest Dana sends herself goes by address alone.
			"a Team digest sent to yourself", notify.Event{
				Kind: notify.KindTeamDigest, Addresses: []string{"dana@contoso.example"},
				Data: notify.DigestData{OrganizationName: "Contoso", TeamName: paymentsName, Cadence: "daily", TimeZone: "UTC"},
			}, map[string]string{"dana@contoso.example": ""},
		},
		{
			"the Team digest", notify.Event{
				Kind: notify.KindTeamDigest, TeamMembersOf: &payments,
				Data: notify.DigestData{OrganizationName: "Contoso", TeamName: paymentsName, Cadence: "daily", TimeZone: "UTC"},
			}, map[string]string{"blake@contoso.example": "team_member/" + paymentsName},
		},
		{
			// Dana opted out of Payments' email, not Ledger's.
			"another Team's", notify.Event{
				Kind: notify.KindTeamDigest, TeamMembersOf: &ledger,
				Data: notify.DigestData{OrganizationName: "Contoso", TeamName: ledgerName, Cadence: "daily", TimeZone: "UTC"},
			}, map[string]string{"blake@contoso.example": "team_member/" + ledgerName, "dana@contoso.example": "team_member/" + ledgerName},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := deliver(c.ev); !maps.Equal(got, c.want) {
				t.Errorf("reasons = %v, want %v", got, c.want)
			}
		})
	}
}

// TestRotationFailedErrorByEntitlement: who a Rotation failed email tells
// the error, which may name the Registered vault, is who may see it, not the
// path that reached them. A person gets one email, by their first path, so
// one who opted out of the Team's email, or whose Team extra address comes
// after, is reached by their own Subscription and is still told.
func TestRotationFailedErrorByEntitlement(t *testing.T) {
	const secret = "The Registered vault Payments production refused Lookout."
	e := newEnv(t)
	e.setMailConnection()
	e.setAllowed(false, "contoso.example")
	ctx := t.Context()
	org := e.admin.OrgID
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE accounts SET email = 'avery@contoso.example' WHERE id = $1`, e.admin.AccountID)
	blake := e.account(org, "member", "blake@contoso.example", "")
	dana := e.account(org, "member", "dana@contoso.example", "")
	// Frank's email isn't the UPN that the binding lists.
	frank := e.account(org, "member", "frank@contoso.example", "frank.upn@contoso.example")
	outsider := e.account(org, "member", "outsider@contoso.example", "")
	// Members whose address is one of the Team's extra addresses: one that
	// gets Needs attention, one that doesn't, and one outside the Allowed
	// domains, which gets nothing of the Team's.
	listed := e.account(org, "member", "listed@contoso.example", "")
	digestOnly := e.account(org, "member", "digest-only@contoso.example", "")
	blocked := e.account(org, "member", "blocked@fabrikam.example", "")
	payments := e.team(org, blake)
	e.member(payments, dana)
	e.member(payments, frank)
	e.member(payments, e.admin.AccountID)
	// Another Team's owner, and member, is an outsider.
	e.member(e.team(org, outsider), listed)
	e.extraAddress(payments, "LISTED@contoso.example", false, false, true)
	e.extraAddress(payments, "digest-only@contoso.example", true, true, false)
	e.extraAddress(payments, "blocked@fabrikam.example", true, true, true)
	e.extraAddress(payments, "vendor@contoso.example", true, true, true)
	for _, a := range []uuid.UUID{dana, frank, e.admin.AccountID} {
		e.optOut(payments, a, notify.Groups...)
	}

	tenant, app := uuid.New(), uuid.New()
	exec(`INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
		VALUES ($1, $2, 'Contoso', gen_random_uuid(), 1, '\x00')`, tenant, org)
	exec(`INSERT INTO app_registrations (id, organization_id, entra_tenant_id, object_id, app_id, display_name)
		VALUES ($1, $2, $3, gen_random_uuid(), gen_random_uuid(), 'Payroll API')`, app, org, tenant)
	exec(`INSERT INTO claims (app_registration_id, organization_id, team_id, method) VALUES ($1, $2, $3, 'organization_admin')`, app, org, payments)
	for _, a := range []uuid.UUID{dana, frank, outsider, listed, digestOnly, blocked} {
		exec(`INSERT INTO subscriptions (organization_id, account_id, event_kinds, app_registration_name_pattern)
			VALUES ($1, $2, ARRAY['rotation_failed'], 'Payroll*')`, org, a)
	}

	name := e.teamName(payments)
	id := e.record(notify.Event{
		Kind: notify.KindRotationFailed, TeamMembersOf: &payments, AppRegistrationID: &app, OrganizationAdmins: true,
		Addresses: []string{"service-desk@contoso.example", "FRANK.UPN@contoso.example"},
		Data:      notify.RotationFailedData{OrganizationName: "Contoso", TeamName: name, AppRegistrationName: "Payroll API", Failures: 5, Error: secret},
	})
	if err := e.deliverer(notify.Resolvers(e.pool)...).Deliver(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	reasons := e.reasons(id)
	for address, want := range map[string]struct {
		reason string
		told   bool
	}{
		"avery@contoso.example":        {"organization_admin", true},
		"blake@contoso.example":        {"team_member/" + name, true},
		"dana@contoso.example":         {"subscription", true},
		"frank@contoso.example":        {"subscription", true},
		"listed@contoso.example":       {"subscription", true},
		"vendor@contoso.example":       {"team_address/" + name, true},
		"service-desk@contoso.example": {"team_recipient/" + name, true},
		"outsider@contoso.example":     {"subscription", false},
		"digest-only@contoso.example":  {"subscription", false},
		"blocked@fabrikam.example":     {"subscription", false},
	} {
		if reasons[address] != want.reason {
			t.Errorf("%s got it for %q, want %q", address, reasons[address], want.reason)
		}
		delete(reasons, address)
		sent := 0
		for _, m := range e.mailer.Sent() {
			if !strings.EqualFold(m.Message.To, address) {
				continue
			}
			sent++
			for what, body := range map[string]string{"text": m.Message.Text, "HTML": m.Message.HTML} {
				body = strings.Join(strings.Fields(body), " ")
				if strings.Contains(body, secret) != want.told {
					t.Errorf("%s's %s tells the error: %v, want %v", address, what, !want.told, want.told)
				}
				if strings.Contains(body, "Its Team members and Organization admins can see why") == want.told {
					t.Errorf("%s's %s says who knows: %v", address, what, want.told)
				}
			}
		}
		if sent != 1 {
			t.Errorf("%s got %d emails", address, sent)
		}
	}
	if len(reasons) != 0 {
		t.Errorf("it also went to %v", reasons)
	}
}

// TestRotationFailedErrorIsDecidedAsItSends: an email tried again after its
// recipient left the Team doesn't tell them the error.
func TestRotationFailedErrorIsDecidedAsItSends(t *testing.T) {
	const secret = "The Registered vault Payments production refused Lookout."
	e := newEnv(t)
	e.setMailConnection()
	org := e.admin.OrgID
	blake := e.account(org, "member", "blake@contoso.example", "")
	dana := e.account(org, "member", "dana@contoso.example", "")
	payments := e.team(org, blake)
	e.member(payments, dana)
	id := e.record(notify.Event{
		Kind: notify.KindRotationFailed, TeamMembersOf: &payments,
		Data: notify.RotationFailedData{OrganizationName: "Contoso", TeamName: e.teamName(payments), AppRegistrationName: "Payroll API", Failures: 5, Error: secret},
	})
	e.mailer.Fail = func(mail.Connection, mail.Message) error { return errors.New("Graph answered HTTP 503") }
	d := e.deliverer(notify.Resolvers(e.pool)...)
	if err := d.Deliver(t.Context(), id, false); !errors.Is(err, notify.ErrRetry) {
		t.Fatalf("Deliver: %v", err)
	}
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM team_members WHERE account_id = $1`, dana); err != nil {
		t.Fatal(err)
	}
	e.mailer.Fail = nil
	if err := d.Deliver(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	for _, m := range e.mailer.Sent() {
		told := strings.Contains(strings.Join(strings.Fields(m.Message.Text), " "), secret)
		if want := strings.HasPrefix(m.Message.To, "blake@"); told != want {
			t.Errorf("%s is told the error: %v, want %v", m.Message.To, told, want)
		}
	}
	if n := len(e.mailer.Sent()); n != 2 {
		t.Errorf("%d emails", n)
	}
}
