package notify_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// account adds an Account with an email address, or only a UPN, to an
// Organization in role, and returns its ID.
func (e *env) account(orgID uuid.UUID, role, email, upn string) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(e.t.Context(), `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email, upn)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Someone', nullif($1, ''), nullif($2, '')) RETURNING id`, email, upn).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.t.Context(), `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, $3)`,
		orgID, id, role); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// team adds a Team to an Organization with the given Team owners, and
// returns its ID.
func (e *env) team(orgID uuid.UUID, owners ...uuid.UUID) uuid.UUID {
	e.t.Helper()
	ctx := e.t.Context()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO teams (organization_id, name, created_by) VALUES ($1, $2, $3) RETURNING id`,
		orgID, "Team "+uuid.NewString()[:8], owners[0]).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	for _, o := range owners {
		if _, err := tx.Exec(ctx, `INSERT INTO team_members (team_id, organization_id, account_id, role) VALUES ($1, $2, $3, 'owner')`,
			id, orgID, o); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) recipients(id uuid.UUID) []string {
	e.t.Helper()
	var out []string
	for _, d := range e.deliveries(id) {
		out = append(out, strings.ToLower(d.Recipient))
	}
	slices.Sort(out)
	return out
}

// The Organization admins and Team owners resolvers reach only the event's
// own Organization, as it is when the event is delivered, and a person on
// several paths gets one email.
func TestOrganizationAdminAndTeamOwnerRecipients(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	ctx := t.Context()
	if _, err := e.pool.Exec(ctx, `UPDATE accounts SET email = 'avery@contoso.example' WHERE id = $1`, e.admin.AccountID); err != nil {
		t.Fatal(err)
	}
	e.account(e.admin.OrgID, "admin", "", "erin@contoso.example")
	member := e.account(e.admin.OrgID, "member", "blake@contoso.example", "")
	team := e.team(e.admin.OrgID, member, e.admin.AccountID)

	// Another Organization, with its own admin and Team.
	var other uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ('fabrikam', 'Fabrikam', $1) RETURNING id`,
		e.admin.AccountID).Scan(&other); err != nil {
		t.Fatal(err)
	}
	otherAdmin := e.account(other, "admin", "dana@fabrikam.example", "")
	otherTeam := e.team(other, otherAdmin)

	d := e.deliverer(notify.Resolvers(e.pool)...)
	deliver := func(ev notify.Event) []string {
		t.Helper()
		ev.Kind, ev.Data = notify.KindMailConnectionTest, notify.TestData{}
		if ev.OrganizationAdmins {
			// Only a kind in a group of Organization admin email may go
			// to Organization admins.
			ev.Kind, ev.Data = notify.KindClaimRequestSubmitted, notify.ClaimRequestSubmittedData{OrganizationName: "Contoso"}
		}
		id := e.record(ev)
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		return e.recipients(id)
	}

	if got := deliver(notify.Event{OrganizationAdmins: true}); !slices.Equal(got, []string{"avery@contoso.example", "erin@contoso.example"}) {
		t.Errorf("Organization admins: %v", got)
	}
	if got := deliver(notify.Event{TeamOwnersOf: &team}); !slices.Equal(got, []string{"avery@contoso.example", "blake@contoso.example"}) {
		t.Errorf("Team owners: %v", got)
	}
	// Avery is an Organization admin and a Team owner, and named too: one
	// email.
	if got := deliver(notify.Event{OrganizationAdmins: true, TeamOwnersOf: &team, Addresses: []string{"AVERY@contoso.example"}}); !slices.Equal(got,
		[]string{"avery@contoso.example", "blake@contoso.example", "erin@contoso.example"}) {
		t.Errorf("every path: %v", got)
	}
	// Another Organization's Team reaches nobody.
	if got := deliver(notify.Event{TeamOwnersOf: &otherTeam}); len(got) != 0 {
		t.Errorf("another Organization's Team owners: %v", got)
	}
	// Neither resolver adds anyone to an event that doesn't ask.
	if got := deliver(notify.Event{Addresses: []string{"x@contoso.example"}}); !slices.Equal(got, []string{"x@contoso.example"}) {
		t.Errorf("explicit only: %v", got)
	}
}

// member adds account to team as a Team member.
func (e *env) member(team, account uuid.UUID) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `INSERT INTO team_members (team_id, organization_id, account_id, role) VALUES ($1, $2, $3, 'member')`,
		team, e.admin.OrgID, account); err != nil {
		e.t.Fatal(err)
	}
}

// teamName is a Team's name.
func (e *env) teamName(team uuid.UUID) string {
	e.t.Helper()
	var name string
	if err := e.pool.QueryRow(e.t.Context(), `SELECT name FROM teams WHERE id = $1`, team).Scan(&name); err != nil {
		e.t.Fatal(err)
	}
	return name
}

// reasons are an event's deliveries' reasons, by recipient: the reason,
// and "/" and its Team, if it names one.
func (e *env) reasons(id uuid.UUID) map[string]string {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT lower(recipient), coalesce(reason, ''), coalesce('/' || reason_team, '')
		FROM notification_deliveries WHERE event_id = $1`, id)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var to, reason, team string
		if err := rows.Scan(&to, &reason, &team); err != nil {
			e.t.Fatal(err)
		}
		out[to] = reason + team
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// TestRecipientReasons: each recipient path records why it reached the
// person, and a person reached by several gets the first path's reason, in
// Resolvers' order: explicit addresses, Organization admins, Team owners,
// Team members, then Subscribers. The email's footer says it, in both
// parts, and never what a Subscription matches. A Team has no
// Subscriptions, so being on a Team reaches nobody beyond the Team the
// event names.
func TestRecipientReasons(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	ctx := t.Context()
	org := e.admin.OrgID
	if _, err := e.pool.Exec(ctx, `UPDATE accounts SET email = 'avery@contoso.example' WHERE id = $1`, e.admin.AccountID); err != nil {
		t.Fatal(err)
	}
	blake := e.account(org, "member", "blake@contoso.example", "")
	dana := e.account(org, "member", "dana@contoso.example", "")
	frank := e.account(org, "member", "frank@contoso.example", "")
	gina := e.account(org, "member", "gina@contoso.example", "")
	payments := e.team(org, blake)
	e.member(payments, dana)
	ledger := e.team(org, frank)
	e.member(ledger, gina)
	paymentsName := e.teamName(payments)

	// An app registration Payments claims, which Dana's and Gina's own
	// Subscriptions match.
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
	for _, account := range []uuid.UUID{dana, gina} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO subscriptions (organization_id, account_id, event_kinds, app_registration_name_pattern)
			VALUES ($1, $2, ARRAY['rotation_failed'], 'Payroll*')`, org, account); err != nil {
			t.Fatal(err)
		}
	}

	// Erin, a Rotation binding's extra address, is in an Allowed domain.
	e.setAllowed(false, "contoso.example", "fabrikam.example")

	d := e.deliverer(notify.Resolvers(e.pool)...)
	deliver := func(ev notify.Event) map[string]string {
		t.Helper()
		id := e.record(ev)
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		return e.reasons(id)
	}

	// Every path at once. Blake is a named address and a Team member: the
	// address comes first. Dana is a Team member with a Subscription; Gina
	// is on another Team, Ledger, with a Subscription of her own; Frank,
	// Ledger's Team owner, has none, so nothing reaches him.
	got := deliver(notify.Event{
		Kind: notify.KindRotationFailed, Addresses: []string{"erin@fabrikam.example", "BLAKE@contoso.example"},
		OrganizationAdmins: true, TeamMembersOf: &payments, AppRegistrationID: &app,
		Data: notify.RotationFailedData{OrganizationName: "Contoso", TeamName: paymentsName, AppRegistrationName: "Payroll API", Failures: 5, Error: "x"},
	})
	want := map[string]string{
		"erin@fabrikam.example": "team_recipient/" + paymentsName,
		"blake@contoso.example": "team_recipient/" + paymentsName,
		"avery@contoso.example": "organization_admin",
		"dana@contoso.example":  "team_member/" + paymentsName,
		"gina@contoso.example":  "subscription",
	}
	if !maps.Equal(got, want) {
		t.Errorf("reasons = %v, want %v", got, want)
	}

	// The footers say each recipient's reason, in both parts, and never
	// what a Subscription matches.
	footers := map[string]string{}
	for _, s := range e.mailer.Sent() {
		text := strings.Join(strings.Fields(s.Message.Text), " ")
		_, footer, ok := strings.Cut(text, " -- ")
		if !ok {
			t.Fatalf("the email to %s has no footer:\n%s", s.Message.To, s.Message.Text)
		}
		footers[strings.ToLower(s.Message.To)] = footer
		sentence, _, _ := strings.Cut(footer, " Manage your")
		if !strings.Contains(strings.Join(strings.Fields(s.Message.HTML), " "), sentence) {
			t.Errorf("the HTML footer to %s doesn't say what the text's does: %q", s.Message.To, sentence)
		}
		if strings.Contains(footer, "Payroll") {
			t.Errorf("the footer to %s says what a Subscription matches: %q", s.Message.To, footer)
		}
	}
	for to, says := range map[string]string{
		"dana@contoso.example": "because you’re a member of the " + paymentsName + " Team.",
		"gina@contoso.example": "because one of your Subscriptions matched it.",
		"erin@fabrikam.example": "because a Team owner of the " + paymentsName + " Team added this address to this app registration’s Rotation binding. " +
			"To stop these emails, ask a Team owner of the " + paymentsName + " Team or an Organization admin of Contoso to remove it.",
		"avery@contoso.example": "because you’re an Organization admin of Contoso.",
	} {
		if !strings.Contains(footers[to], says) {
			t.Errorf("the footer to %s = %q, want it to say %q", to, footers[to], says)
		}
	}

	// The paths that only some kinds take.
	for _, c := range []struct {
		name string
		ev   notify.Event
		want map[string]string
	}{
		{"Team owners", notify.Event{
			Kind: notify.KindMembershipRequestSubmitted, TeamOwnersOf: &payments, TeamMembersOf: &payments,
			Data: notify.MembershipRequestSubmittedData{OrganizationName: "Contoso", TeamName: paymentsName, RequestedBy: "Sam"},
		}, map[string]string{"blake@contoso.example": "team_owner/" + paymentsName, "dana@contoso.example": "team_member/" + paymentsName}},
		{"invitee", notify.Event{
			Kind: notify.KindInvitation, Addresses: []string{"ines@fabrikam.example"}, Data: notify.InvitationData{OrganizationName: "Contoso"},
		}, map[string]string{"ines@fabrikam.example": "invitee"}},
		{"requester", notify.Event{
			Kind: notify.KindMembershipRequestDecided, Addresses: []string{"dana@contoso.example"},
			Data: notify.MembershipRequestDecidedData{OrganizationName: "Contoso", TeamName: paymentsName, Approved: true},
		}, map[string]string{"dana@contoso.example": "requester/" + paymentsName}},
		{"test", notify.Event{
			Kind: notify.KindMailConnectionTest, Addresses: []string{"avery@contoso.example"}, Data: notify.TestData{OrganizationName: "Contoso"},
		}, map[string]string{"avery@contoso.example": "test"}},
		{"Organization digest", notify.Event{
			Kind: notify.KindOrganizationDigest, Addresses: []string{"gina@contoso.example"},
			Data: notify.DigestData{OrganizationName: "Contoso", Cadence: "daily", TimeZone: "UTC"},
		}, map[string]string{"gina@contoso.example": "organization_digest"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := deliver(c.ev); !maps.Equal(got, c.want) {
				t.Errorf("reasons = %v, want %v", got, c.want)
			}
		})
	}
}

// TestSubscribersOnceEach: an Account two of whose Subscriptions match an
// event is one recipient of the Subscribers path, not one per Subscription,
// before Dedupe or the deliveries' unique key ever see it.
func TestSubscribersOnceEach(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	org := e.admin.OrgID
	dana := e.account(org, "member", "dana@contoso.example", "")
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
	for _, pattern := range []string{"Payroll*", "*API"} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO subscriptions (organization_id, account_id, event_kinds, app_registration_name_pattern)
			VALUES ($1, $2, ARRAY['rotation_failed'], $3)`, org, dana, pattern); err != nil {
			t.Fatal(err)
		}
	}
	id := e.record(notify.Event{
		Kind: notify.KindRotationFailed, AppRegistrationID: &app,
		Data: notify.RotationFailedData{OrganizationName: "Contoso", AppRegistrationName: "Payroll API", Failures: 1, Error: "x"},
	})
	q := dbq.New(e.pool)
	ev, err := q.GetNotificationEvent(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	got, err := notify.Subscribers{Q: q}.Resolve(ctx, ev)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].AccountID == nil || *got[0].AccountID != dana || got[0].Reason.Kind != notify.ReasonSubscription {
		t.Errorf("Subscribers = %+v, want Dana once, for her Subscriptions", got)
	}
}
