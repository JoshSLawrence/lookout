package scaledemo_test

import (
	"fmt"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/scaledemo"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// TestSeedApplies runs the scale demo's SQL on a freshly migrated database,
// as `mise run demo:scale` does, with what the task's bootstrap makes
// through the API made here instead. A migration that breaks the seed fails
// it.
func TestSeedApplies(t *testing.T) {
	ctx := t.Context()
	d := dbtest.Migrated(t)

	exec(t, d.Owner, "prepare.sql", scaledemo.Prepare)
	bootstrap(t, d)
	exec(t, d.Owner, "seed.sql", scaledemo.Seed)

	counts := map[string]struct {
		query string
		min   int
	}{
		// Avery, Blake, Dana and 9,996 more.
		"accounts": {"SELECT count(*) FROM accounts", 9999},
		"Contoso members": {`SELECT count(*) FROM organization_members m JOIN organizations o ON o.id = m.organization_id
			WHERE o.slug = 'contoso'`, 9999},
		"Teams":                {"SELECT count(*) FROM teams", 300},
		"app registrations":    {"SELECT count(*) FROM app_registrations", 5000},
		"client secrets":       {"SELECT count(*) FROM client_secrets", 10000},
		"claims":               {"SELECT count(*) FROM claims", 3000},
		"Rotation bindings":    {"SELECT count(*) FROM rotation_bindings", 100},
		"pending secrets":      {"SELECT count(*) FROM rotation_pending_client_secrets", 12},
		"Registered vaults":    {"SELECT count(*) FROM registered_vaults", 30},
		"claim requests":       {"SELECT count(*) FROM claim_requests", 200},
		"Membership requests":  {"SELECT count(*) FROM membership_requests", 100},
		"Invitations":          {"SELECT count(*) FROM invitations", 160},
		"Subscriptions":        {"SELECT count(*) FROM subscriptions", 100},
		"audit entries":        {"SELECT count(*) FROM audit_entries", 20000},
		"Blake's memberships":  {personaMemberships("33d3e7a2-3aad-40d7-9375-f3ef56845c59"), 1},
		"Dana's memberships":   {personaMemberships("6b0e4f21-8d3c-4a7e-b1f5-2c9d8e7a6f40"), 2},
		"Avery's memberships":  {personaMemberships("54ae1db5-e59a-4ec6-99ae-cf4eff2d9df0"), 3},
		"Blake's owned Teams":  {personaOwnedTeams("33d3e7a2-3aad-40d7-9375-f3ef56845c59"), 2},
		"Avery's owned Teams":  {personaOwnedTeams("54ae1db5-e59a-4ec6-99ae-cf4eff2d9df0"), 2},
		"Dana's Team requests": {personaPendingRequests("6b0e4f21-8d3c-4a7e-b1f5-2c9d8e7a6f40"), 1},
	}
	for name, c := range counts {
		var n int
		if err := d.Owner.QueryRow(ctx, c.query).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", name, err)
		}
		if n < c.min {
			t.Errorf("seeded %d %s, want at least %d", n, name, c.min)
		}
	}

	// The audit log lists entries by ID, so their dates must rise with it,
	// the bootstrap's entries, which the API wrote, last.
	var outOfOrder int
	if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM (
		SELECT created_at < lag(created_at) OVER (ORDER BY id) AS earlier FROM audit_entries) x WHERE earlier`).Scan(&outOfOrder); err != nil {
		t.Fatal(err)
	}
	if outOfOrder > 0 {
		t.Errorf("%d audit entries are dated before the entry with the ID below theirs, so the audit log isn't in date order", outOfOrder)
	}

	rotating := func() int {
		t.Helper()
		var ids []uuid.UUID
		rows, err := d.App.Query(ctx, "SELECT id FROM rotation_bindings WHERE rotation_lease IS NOT NULL")
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		in, err := dbq.New(d.App).ListRotationsInProgress(ctx, ids)
		if err != nil {
			t.Fatal(err)
		}
		return len(in)
	}
	if got := rotating(); got != 12 {
		t.Errorf("%d rotations show as in progress after the seed, want 12", got)
	}

	// An hour and a half later, the leases have run out, until the refresh.
	exec(t, d.Owner, "age", `UPDATE rotation_bindings SET rotation_started_at = rotation_started_at - interval '90 minutes'
		WHERE rotation_lease IS NOT NULL`)
	if got := rotating(); got != 0 {
		t.Errorf("%d rotations show as in progress once their leases ran out, want 0", got)
	}
	exec(t, d.Owner, "refresh.sql", scaledemo.Refresh)
	if got := rotating(); got != 12 {
		t.Errorf("%d rotations show as in progress after the refresh, want 12", got)
	}
}

// bootstrap makes what the task's bootstrap makes through the API
// (bootstrap_scale_demo in mise-tasks/.lib/scale.sh): the Organizations,
// through the same code, and the Entra tenants, Key Vault connections and
// Mail connection, whose client secrets here are placeholders, which the
// seed never decrypts. Keep the two in step.
func bootstrap(t *testing.T, d *dbtest.DB) {
	t.Helper()
	ctx := t.Context()
	avery := auth.FakeIdentities[0].Identity
	if auth.FakeIdentities[0].Key != "operator" {
		t.Fatalf("the fake sign-in page's first identity is %q, not the Platform operator the bootstrap signs in as", auth.FakeIdentities[0].Key)
	}
	q := dbq.New(d.Owner)
	account, err := q.UpsertAccountOnSignIn(ctx, dbq.UpsertAccountOnSignInParams{
		EntraTenantID: avery.TenantID, EntraObjectID: avery.ObjectID, DisplayName: avery.DisplayName,
		Email: &avery.Email, Username: &avery.Username, Upn: &avery.UPN, IsConfigPlatformOperator: true,
	})
	if err != nil {
		t.Fatalf("sign Avery in: %v", err)
	}

	svc := tenancy.New(d.App, nil, slog.New(slog.DiscardHandler))
	var contoso uuid.UUID
	for _, o := range []struct{ name, slug string }{
		{"Contoso", "contoso"}, {"Fabrikam Partners", "fabrikam-partners"}, {"Northwind Labs", "northwind-labs"},
	} {
		org, err := svc.CreateOrganization(ctx, account.ID, o.name, o.slug)
		if err != nil {
			t.Fatalf("create the Organization %s: %v", o.name, err)
		}
		if o.slug == "contoso" {
			contoso = org.ID
		}
	}

	placeholder := []byte("placeholder ciphertext, which the seed only copies")
	for _, tenant := range []struct{ id, name, clientID string }{
		{"ec843c53-e1e9-48c9-92cf-65c23f43a754", "Contoso", "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2"},
		{"2f6a9c1e-5b7d-4e3a-8c0f-9d1b2a3c4e5f", "Fabrikam", "6c1d2e3f-4051-4b62-9c73-d8e9f0a1b2c3"},
		{"7c3e5a9d-2b4f-4d6e-a1c8-3f5b7d9e1a2c", "Tailspin Toys", "7d2e3f40-5162-4c73-8d84-e9f0a1b2c3d4"},
		{"4e8b2d6f-9a1c-4f3e-b7d5-0c2a6e8f1b3d", "Contoso Customers (B2C)", "8e3f4051-6273-4d84-9e95-f0a1b2c3d4e5"},
	} {
		if _, err := q.CreateEntraTenant(ctx, dbq.CreateEntraTenantParams{
			TenantID: uuid.MustParse(tenant.id), OrganizationID: contoso, DisplayName: tenant.name,
			UsersMaySignIn: tenant.name == "Contoso", ClientID: uuid.MustParse(tenant.clientID),
			ClientSecretKeyVersion: 1, ClientSecretCiphertext: placeholder, CreatedBy: &account.ID,
		}); err != nil {
			t.Fatalf("register the Entra tenant %s: %v", tenant.name, err)
		}
	}
	for i, name := range []string{"Platform vault writer", "Payments production vaults",
		"Northwind subsidiary Key Vault writer for the EMEA data platform migration", "Identity team",
		"Legacy CRM vaults", "Data platform (West Europe)"} {
		tenantID := uuid.MustParse(fmt.Sprintf("0a1b2c3d-0000-4000-8000-%012d", i+1))
		clientID := uuid.MustParse(fmt.Sprintf("1a1b2c3d-0000-4000-8000-%012d", i+1))
		if err := q.InsertKeyVaultConnection(ctx, dbq.InsertKeyVaultConnectionParams{
			ID: uuid.New(), OrganizationID: contoso, DisplayName: name, TenantID: tenantID, ClientID: clientID,
			ClientSecretKeyVersion: 1, ClientSecretCiphertext: placeholder, CreatedBy: &account.ID,
		}); err != nil {
			t.Fatalf("make the Key Vault connection %s: %v", name, err)
		}
	}
	if err := q.CreateMailConnection(ctx, dbq.CreateMailConnectionParams{
		OrganizationID: contoso, TenantID: uuid.MustParse("ec843c53-e1e9-48c9-92cf-65c23f43a754"),
		ClientID: uuid.MustParse("2a1b2c3d-0000-4000-8000-000000000001"), SenderMailbox: "lookout@contoso.example",
		ClientSecretCiphertext: placeholder, ClientSecretKeyVersion: 1, UpdatedBy: account.ID,
	}); err != nil {
		t.Fatalf("make the Mail connection: %v", err)
	}
}

// exec runs sql, which may hold many statements, as one simple query, as
// psql runs a file.
func exec(t *testing.T, pool *pgxpool.Pool, name, sql string) {
	t.Helper()
	conn, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if err := conn.Conn().PgConn().Exec(t.Context(), sql).Close(); err != nil {
		t.Fatalf("run %s: %v", name, err)
	}
}

func personaMemberships(objectID string) string {
	return `SELECT count(*) FROM team_members m JOIN accounts a ON a.id = m.account_id WHERE a.entra_object_id = '` + objectID + `'`
}

func personaOwnedTeams(objectID string) string {
	return personaMemberships(objectID) + ` AND m.role = 'owner'`
}

func personaPendingRequests(objectID string) string {
	return `SELECT count(*) FROM membership_requests r JOIN accounts a ON a.id = r.requested_by
		WHERE a.entra_object_id = '` + objectID + `' AND r.status = 'pending'`
}
