package mailconn_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"log/slog"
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

// testKeys returns a keyring with a fixed master key, so every call can
// open what another sealed.
func testKeys(t *testing.T) *secretbox.Keyring {
	t.Helper()
	keys, err := secretbox.Parse(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), secretbox.KeySize)))
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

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
	svc := mailconn.New(pool, testKeys(t))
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
	svc := mailconn.New(pool, testKeys(t))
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
	svc := mailconn.New(pool, testKeys(t))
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
	other, err := secretbox.Parse(base64.StdEncoding.EncodeToString(make([]byte, secretbox.KeySize)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mailconn.New(pool, other).Credentials(ctx, a.OrgID); !errors.Is(err, secretbox.ErrOpen) {
		t.Errorf("Credentials under another master key: %v", err)
	}
}

// Mail connection client secrets sealed with an old master key are
// resealed with the current one, so the old one can be retired.
func TestResealSecretsRetiresOldMasterKeys(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)
	oldKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("o"), secretbox.KeySize))
	newKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("n"), secretbox.KeySize))
	keyring := func(raw string) *secretbox.Keyring {
		t.Helper()
		k, err := secretbox.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	old, rotated, onlyNew := keyring(oldKey), keyring("2:"+newKey+",1:"+oldKey), keyring("2:"+newKey)

	a, b := newOrg(t, pool, "alpha"), newOrg(t, pool, "bravo")
	for _, m := range []tenancy.Membership{a, b} {
		if _, err := mailconn.New(pool, old).Set(ctx, m, settings(m.Slug+"-value")); err != nil {
			t.Fatal(err)
		}
	}
	before, err := mailconn.New(pool, old).Get(ctx, a)
	if err != nil {
		t.Fatal(err)
	}

	n, err := mailconn.ResealSecrets(ctx, pool, rotated, log)
	if err != nil || n != 2 {
		t.Fatalf("ResealSecrets = %d, %v; want 2", n, err)
	}
	if n, err := mailconn.ResealSecrets(ctx, pool, rotated, log); err != nil || n != 0 {
		t.Errorf("a second run resealed %d, %v", n, err)
	}
	// With the old key dropped, the client secrets still open, and the Mail
	// connection itself is unchanged.
	for _, m := range []tenancy.Membership{a, b} {
		conn, err := mailconn.New(pool, onlyNew).Credentials(ctx, m.OrgID)
		if err != nil || conn.ClientSecret.Reveal() != m.Slug+"-value" {
			t.Errorf("%s: Credentials with only the new master key: %v", m.Slug, err)
		}
	}
	after, err := mailconn.New(pool, onlyNew).Get(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if after.ClientSecretKeyVersion != 2 || !after.ClientSecretSetAt.Equal(before.ClientSecretSetAt) || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("after resealing: %+v, before: %+v", after, before)
	}

	// A value sealed with a key that's no longer configured is the
	// keyring's fault, not the Mail connection's: resealing fails and says
	// which version it needs.
	if _, err := pool.Exec(ctx, `UPDATE mail_connections SET client_secret_key_version = 7 WHERE organization_id = $1`, a.OrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := mailconn.ResealSecrets(ctx, pool, onlyNew, log); err == nil || !strings.Contains(err.Error(), "version 7") {
		t.Errorf("reseal without the key: %v", err)
	}

	// One that was tampered with is skipped, and the Mail connection is
	// marked unreadable, saying what to do.
	if _, err := pool.Exec(ctx, `UPDATE mail_connections SET client_secret_key_version = 2,
		client_secret_ciphertext = set_byte(client_secret_ciphertext, 0, get_byte(client_secret_ciphertext, 0) # 1)
		WHERE organization_id = $1`, a.OrgID); err != nil {
		t.Fatal(err)
	}
	if n, err := mailconn.ResealSecrets(ctx, pool, onlyNew, log); err != nil || n != 0 {
		t.Errorf("reseal of a tampered client secret = %d, %v; want 0 and no error", n, err)
	}
	marked, err := mailconn.New(pool, onlyNew).Get(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if marked.ClientSecretUnreadableAt == nil || marked.ClientSecretUnreadableReason == nil ||
		!strings.Contains(*marked.ClientSecretUnreadableReason, "tampered with") ||
		!strings.Contains(*marked.ClientSecretUnreadableReason, "Enter the Mail connection's client secret again") {
		t.Errorf("Mail connection after resealing a tampered client secret: unreadable since %v, %v; want marked, saying what to do",
			marked.ClientSecretUnreadableAt, marked.ClientSecretUnreadableReason)
	}
	// Entering the client secret again clears the mark.
	if _, err := mailconn.New(pool, onlyNew).Set(ctx, a, settings(a.Slug+"-new-value")); err != nil {
		t.Fatal(err)
	}
	if again, err := mailconn.New(pool, onlyNew).Get(ctx, a); err != nil || again.ClientSecretUnreadableAt != nil || again.ClientSecretUnreadableReason != nil {
		t.Errorf("after entering the client secret again: %+v, %v; want the mark cleared", again, err)
	}
}
