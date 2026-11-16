package notify_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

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
