package notify_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/google/uuid"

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
// Team's email of the kinds in it, and gets every other kind. A Team owner
// always gets Needs attention, even with a row from when they were a Team
// member. Membership requests and claim request decisions to Team owners,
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

	// Blake, a Team owner, and Dana have rows for every group; Blake's
	// Needs attention row is from when he was a Team member.
	e.clearOptOuts()
	e.optOut(payments, blake, notify.Groups...)
	e.optOut(payments, dana, notify.Groups...)
	for k, g := range teamKinds {
		want := []string{"erin@contoso.example"}
		if g == notify.GroupAttention {
			want = withoutDana
		}
		if got := deliver(notify.Event{Kind: k, TeamMembersOf: &payments, Data: teamData{"Contoso", name}}); !slices.Equal(got, want) {
			t.Errorf("Blake and Dana opted out of everything: %s went to %v, want %v", k, got, want)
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
