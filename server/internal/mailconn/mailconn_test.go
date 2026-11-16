package mailconn_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// newOrg creates an Organization whose admin is a new Account.
func newOrg(t *testing.T, pool *pgxpool.Pool, slug string) tenancy.Membership {
	t.Helper()
	ctx := t.Context()
	m := tenancy.Membership{Slug: slug, Name: slug, Role: tenancy.RoleAdmin}
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Admin of '||$1::text) RETURNING id`, slug).Scan(&m.AccountID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`, slug, m.AccountID).Scan(&m.OrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, m.OrgID, m.AccountID); err != nil {
		t.Fatal(err)
	}
	return m
}

var (
	tenantID = uuid.MustParse("11111111-1111-4111-8111-111111111111")
	clientID = uuid.MustParse("22222222-2222-4222-8222-222222222222")
)

func settings(secret string) mailconn.Settings {
	return mailconn.Settings{TenantID: tenantID, ClientID: clientID, SenderMailbox: "lookout@contoso.example", ClientSecret: logging.Secret(secret)}
}

func TestSetAndCredentials(t *testing.T) {
	pool := dbtest.Pool(t)
	svc := mailconn.New(pool, secretbox.Fake())
	ctx := t.Context()
	m := newOrg(t, pool, "contoso")

	if _, err := svc.Get(ctx, m); !errors.Is(err, mailconn.ErrNotConfigured) {
		t.Errorf("Get before Set: %v", err)
	}
	if _, err := svc.Credentials(ctx, m.OrgID); !errors.Is(err, mailconn.ErrNotConfigured) {
		t.Errorf("Credentials before Set: %v", err)
	}
	if _, err := svc.Set(ctx, m, settings("")); !errors.Is(err, mailconn.ErrClientSecretRequired) {
		t.Errorf("creating without a client secret: %v", err)
	}

	row, err := svc.Set(ctx, m, settings("  first-value  "))
	if err != nil {
		t.Fatal(err)
	}
	if row.TenantID != tenantID || row.ClientID != clientID || row.SenderMailbox != "lookout@contoso.example" || row.UpdatedByName != "Admin of contoso" || row.ClientSecretKeyVersion != 1 {
		t.Errorf("row = %+v", row)
	}
	firstSetAt := row.ClientSecretSetAt
	conn, err := svc.Credentials(ctx, m.OrgID)
	if err != nil {
		t.Fatal(err)
	}
	if conn.ClientSecret.Reveal() != "first-value" || conn.Sender != "lookout@contoso.example" || conn.TenantID != tenantID.String() {
		t.Errorf("Credentials = %+v (secret trimmed? %q)", conn, conn.ClientSecret.Reveal())
	}

	// Leaving the client secret empty keeps it.
	changed := settings("")
	changed.SenderMailbox = "alerts@contoso.example"
	row, err = svc.Set(ctx, m, changed)
	if err != nil {
		t.Fatal(err)
	}
	if row.SenderMailbox != "alerts@contoso.example" || !row.ClientSecretSetAt.Equal(firstSetAt) {
		t.Errorf("after changing the sender: %+v", row)
	}
	if conn, _ := svc.Credentials(ctx, m.OrgID); conn.ClientSecret.Reveal() != "first-value" {
		t.Error("changing the sender lost the client secret")
	}

	if _, err := svc.Set(ctx, m, settings("second-value")); err != nil {
		t.Fatal(err)
	}
	if conn, _ := svc.Credentials(ctx, m.OrgID); conn.ClientSecret.Reveal() != "second-value" {
		t.Error("the new client secret wasn't stored")
	}

	var actions []string
	rows, err := pool.Query(ctx, `SELECT action || ':' || (details->>'clientSecretChanged') FROM audit_entries WHERE organization_id = $1 ORDER BY id`, m.OrgID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, a)
	}
	if got := strings.Join(actions, ","); got != "mail_connection.created:true,mail_connection.updated:false,mail_connection.updated:true" {
		t.Errorf("audit = %s", got)
	}
	var leaked int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_entries WHERE details::text LIKE '%value%'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("the audit log holds a client secret (%d rows, %v)", leaked, err)
	}
}

func TestSetChecksRoleAndInput(t *testing.T) {
	pool := dbtest.Pool(t)
	svc := mailconn.New(pool, secretbox.Fake())
	ctx := t.Context()
	m := newOrg(t, pool, "contoso")

	member := m
	member.Role = tenancy.RoleMember
	if _, err := svc.Set(ctx, member, settings("x")); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("as a member: %v", err)
	}
	if _, err := svc.Get(ctx, member); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("Get as a member: %v", err)
	}
	// An admin demoted since the request was authorized.
	if _, err := pool.Exec(ctx, `UPDATE organization_members SET role = 'member' WHERE account_id = $1`, m.AccountID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Set(ctx, m, settings("x")); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("as a demoted admin: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE organization_members SET role = 'admin' WHERE account_id = $1`, m.AccountID); err != nil {
		t.Fatal(err)
	}

	for _, sender := range []string{"", "not an address", "Lookout <lookout@contoso.example>"} {
		s := settings("x")
		s.SenderMailbox = sender
		if _, err := svc.Set(ctx, m, s); !errors.Is(err, mailconn.ErrInvalidSender) {
			t.Errorf("sender %q: %v", sender, err)
		}
	}
	for _, secret := range []string{strings.Repeat("x", mailconn.MaxClientSecretLength+1), "two\nlines"} {
		if _, err := svc.Set(ctx, m, settings(secret)); !errors.Is(err, mailconn.ErrInvalidClientSecret) {
			t.Errorf("client secret of %d characters: %v", len(secret), err)
		}
	}
}

// A ciphertext copied to another Organization's row doesn't open there.
func TestClientSecretIsBoundToItsOrganization(t *testing.T) {
	pool := dbtest.Pool(t)
	svc := mailconn.New(pool, secretbox.Fake())
	ctx := t.Context()
	a, b := newOrg(t, pool, "alpha"), newOrg(t, pool, "bravo")
	if _, err := svc.Set(ctx, a, settings("alpha-value")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Set(ctx, b, settings("bravo-value")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE mail_connections SET client_secret_ciphertext =
		(SELECT client_secret_ciphertext FROM mail_connections WHERE organization_id = $1) WHERE organization_id = $2`, a.OrgID, b.OrgID); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Credentials(ctx, b.OrgID)
	if !errors.Is(err, secretbox.ErrOpen) {
		t.Fatalf("Credentials with another Organization's ciphertext: %v, want ErrOpen", err)
	}
	if strings.Contains(err.Error(), "alpha-value") {
		t.Errorf("the error leaks the client secret: %v", err)
	}

	// And another master key can't open it either.
	key := make([]byte, secretbox.KeySize)
	other, err := secretbox.New(secretbox.Key{Version: 1, Bytes: key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mailconn.New(pool, other).Credentials(ctx, a.OrgID); !errors.Is(err, secretbox.ErrOpen) {
		t.Errorf("Credentials under another master key: %v", err)
	}
}
