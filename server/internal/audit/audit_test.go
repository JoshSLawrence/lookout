package audit_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// The audit log is append-only in Postgres itself, whoever connects: even
// the owner role, which holds every privilege on the table, is refused by
// its trigger. (The app role, which api and worker connect as, holds no
// privilege to change it at all; see the db package's tests.)
func TestAuditLogIsAppendOnly(t *testing.T) {
	pool := dbtest.Migrated(t).Owner
	ctx := t.Context()
	q := dbq.New(pool)
	org := uuid.New()
	err := audit.Record(ctx, q, audit.Entry{
		Organization: &org,
		Actor:        audit.System(),
		Action:       audit.InvitationSent,
		TargetType:   audit.TargetInvitation,
		TargetID:     uuid.NewString(),
		Details:      map[string]any{"email": "someone@contoso.example"},
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	for _, stmt := range []string{
		`UPDATE audit_entries SET action = 'tampered'`,
		`DELETE FROM audit_entries`,
		`TRUNCATE audit_entries`,
	} {
		_, err := pool.Exec(ctx, stmt)
		if err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: err = %v, want the append-only trigger to refuse it", stmt, err)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_entries WHERE action = 'invitation.sent'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("%d entries left, want the 1 recorded", n)
	}
}

func TestRecordRejectsMismatchedActors(t *testing.T) {
	pool := dbtest.Pool(t)
	q := dbq.New(pool)
	id := uuid.New()
	for name, actor := range map[string]audit.Actor{
		"system with an Account":  {AccountID: &id, Role: audit.RoleSystem},
		"Account with no Account": {Role: audit.RoleOrganizationAdmin},
	} {
		err := audit.Record(t.Context(), q, audit.Entry{Actor: actor, Action: audit.MemberRemoved, TargetType: audit.TargetAccount, TargetID: id.String()})
		if err == nil {
			t.Errorf("%s: recorded, want an error", name)
		}
	}
}

// An entry that's one row of a bulk action names it in its details, as
// bulkActionId, without changing the caller's details.
func TestRecordNamesTheBulkAction(t *testing.T) {
	pool := dbtest.Migrated(t).Owner
	ctx := t.Context()
	q := dbq.New(pool)
	org, bulk, target := uuid.New(), uuid.New(), uuid.NewString()
	details := map[string]any{"email": "someone@contoso.example"}
	entry := audit.Entry{
		Organization: &org, Actor: audit.System(), Action: audit.InvitationRevoked,
		TargetType: audit.TargetInvitation, TargetID: target, Details: details, BulkAction: &bulk,
	}
	if err := audit.Record(ctx, q, entry); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if _, ok := details["bulkActionId"]; ok {
		t.Error("Record changed the caller's details")
	}
	var got, email string
	err := pool.QueryRow(ctx, `SELECT details->>'bulkActionId', details->>'email' FROM audit_entries WHERE target_id = $1`, target).Scan(&got, &email)
	if err != nil {
		t.Fatal(err)
	}
	if got != bulk.String() || email != "someone@contoso.example" {
		t.Errorf("details: bulkActionId %q, email %q; want %q and the caller's email", got, email, bulk)
	}

	// Naming it twice is a mistake, even the same one.
	entry.Details = map[string]any{"bulkActionId": bulk.String()}
	if err := audit.Record(ctx, q, entry); err == nil {
		t.Error("Record took a bulk action in both the details and BulkAction")
	}
}

func TestPagination(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := t.Context()
	q := dbq.New(pool)
	org, other := uuid.New(), uuid.New()
	for i := range 5 {
		o := org
		if i == 2 {
			o = other
		}
		if err := audit.Record(ctx, q, audit.Entry{Organization: &o, Actor: audit.System(), Action: audit.MemberRemoved, TargetType: audit.TargetAccount, TargetID: uuid.NewString()}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := audit.ListOrganization(ctx, pool, org, audit.Filter{}, 0, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Entries) != 3 || first.Next == 0 {
		t.Fatalf("first page: %d entries, next %d", len(first.Entries), first.Next)
	}
	second, err := audit.ListOrganization(ctx, pool, org, audit.Filter{}, first.Next, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Entries) != 1 || second.Next != 0 {
		t.Errorf("second page: %d entries, next %d; want the last 1 of the Organization's 4", len(second.Entries), second.Next)
	}
	for _, e := range append(first.Entries, second.Entries...) {
		if e.OrganizationID == nil || *e.OrganizationID != org {
			t.Errorf("entry %d belongs to %v, not the Organization asked for", e.ID, e.OrganizationID)
		}
	}
}
