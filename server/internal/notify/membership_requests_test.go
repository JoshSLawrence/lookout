package notify_test

import (
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// A new Membership request goes to the Team's Team owners, each once and
// not the Organization admins, unless the Team has no Team owner, when it
// goes to the Organization admins instead. Its outcome goes to the
// requester's address.
func TestMembershipRequestMailer(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	ctx := t.Context()
	if _, err := e.pool.Exec(ctx, `UPDATE accounts SET email = 'avery@contoso.example' WHERE id = $1`, e.admin.AccountID); err != nil {
		t.Fatal(err)
	}
	blake := e.account(e.admin.OrgID, "member", "blake@contoso.example", "")
	erin := e.account(e.admin.OrgID, "member", "", "erin@contoso.example")
	team := e.team(e.admin.OrgID, blake, erin)

	mailer := notify.MembershipRequestMailer{Recorder: e.records, PublicBaseURL: "https://lookout.contoso.example"}
	d := e.deliverer(notify.Resolvers(e.pool)...)
	send := func(record func(tx pgx.Tx) error) []string {
		t.Helper()
		tx, err := e.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(t.Context()) }()
		if err := record(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		var id uuid.UUID
		if err := e.pool.QueryRow(t.Context(), `SELECT id FROM notification_events ORDER BY created_at DESC, id DESC LIMIT 1`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
		return e.recipients(id)
	}
	submitted := tenancy.MembershipRequestSubmittedEmail{
		OrganizationID: e.admin.OrgID, OrganizationSlug: "contoso", OrganizationName: "Contoso",
		TeamID: team, TeamName: "Payments", RequestedBy: "Dana Invitee",
	}

	if got := send(func(tx pgx.Tx) error { return mailer.MembershipRequestSubmitted(ctx, tx, submitted) }); !slices.Equal(got,
		[]string{"blake@contoso.example", "erin@contoso.example"}) {
		t.Errorf("a new request went to %v, want the Team's owners", got)
	}
	submitted.ToOrganizationAdmins = true
	if got := send(func(tx pgx.Tx) error { return mailer.MembershipRequestSubmitted(ctx, tx, submitted) }); !slices.Equal(got,
		[]string{"avery@contoso.example"}) {
		t.Errorf("a new request to a Team with no owner went to %v, want the Organization admins", got)
	}
	decided := tenancy.MembershipRequestDecidedEmail{
		OrganizationID: e.admin.OrgID, OrganizationSlug: "contoso", OrganizationName: "Contoso",
		TeamID: team, TeamName: "Payments", To: "dana@fabrikam.example", Approved: true, DecidedBy: "Blake Member",
	}
	if got := send(func(tx pgx.Tx) error { return mailer.MembershipRequestDecided(ctx, tx, decided) }); !slices.Equal(got,
		[]string{"dana@fabrikam.example"}) {
		t.Errorf("the outcome went to %v, want the requester", got)
	}
}
