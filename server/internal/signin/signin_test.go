package signin_test

import (
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
)

func TestRevokeDelistedOperatorsAtStartup(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := t.Context()
	sessions := session.NewStore(pool)

	// newAccount creates an Account with one session, and returns its ID and
	// session token.
	newAccount := func(operator bool) (config.EntraIdentity, uuid.UUID, string) {
		t.Helper()
		id := config.EntraIdentity{TenantID: uuid.New(), ObjectID: uuid.New()}
		var accountID uuid.UUID
		err := pool.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, is_config_platform_operator)
			VALUES ($1, $2, 'Someone', $3) RETURNING id`, id.TenantID, id.ObjectID, operator).Scan(&accountID)
		if err != nil {
			t.Fatal(err)
		}
		s, err := sessions.Create(ctx, accountID)
		if err != nil {
			t.Fatal(err)
		}
		return id, accountID, s.Token
	}
	listed, listedID, listedToken := newAccount(true)
	// Same tenant as a listed operator, but a different object ID.
	_, delistedID, delistedToken := newAccount(true)
	_, memberID, memberToken := newAccount(false)
	sameTenant := config.EntraIdentity{TenantID: listed.TenantID, ObjectID: uuid.New()}
	if _, err := pool.Exec(ctx, `UPDATE accounts SET entra_tenant_id = $1 WHERE id = $2`, sameTenant.TenantID, delistedID); err != nil {
		t.Fatal(err)
	}

	svc := signin.New(signin.Options{
		Pool:              pool,
		Sessions:          sessions,
		PlatformOperators: []config.EntraIdentity{listed, sameTenant},
		Log:               slog.New(slog.DiscardHandler),
	})
	// sameTenant is listed but has no Account; the delisted Account shares
	// its tenant ID, not its object ID, so it still loses the role.
	if err := svc.RevokeDelistedOperators(ctx); err != nil {
		t.Fatalf("RevokeDelistedOperators: %v", err)
	}

	for _, tc := range []struct {
		name         string
		accountID    uuid.UUID
		token        string
		wantOperator bool
		wantSession  bool
	}{
		{"listed operator", listedID, listedToken, true, true},
		{"delisted operator", delistedID, delistedToken, false, false},
		{"non-operator", memberID, memberToken, false, true},
	} {
		var operator bool
		if err := pool.QueryRow(ctx, `SELECT is_config_platform_operator FROM accounts WHERE id = $1`, tc.accountID).Scan(&operator); err != nil {
			t.Fatal(err)
		}
		if operator != tc.wantOperator {
			t.Errorf("%s: is_config_platform_operator = %v, want %v", tc.name, operator, tc.wantOperator)
		}
		_, err := sessions.Lookup(ctx, tc.token)
		if gotSession := err == nil; gotSession != tc.wantSession {
			t.Errorf("%s: session active = %v, want %v (err %v)", tc.name, gotSession, tc.wantSession, err)
		}
	}

	// With no Platform operators configured, everyone loses the role.
	none := signin.New(signin.Options{Pool: pool, Sessions: sessions, Log: slog.New(slog.DiscardHandler)})
	if err := none.RevokeDelistedOperators(ctx); err != nil {
		t.Fatalf("RevokeDelistedOperators: %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM accounts WHERE is_config_platform_operator`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d Platform operators left with none configured, want 0", n)
	}
}

// Start-up revocation clears only the config-derived part of the role: an
// Account with a grant made in the app stays a Platform operator. Each
// revocation is audited as the system.
func TestRevokeDelistedOperatorsKeepsGrants(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := t.Context()
	sessions := session.NewStore(pool)

	var granted, configOnly uuid.UUID
	for _, id := range []*uuid.UUID{&granted, &configOnly} {
		err := pool.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, is_config_platform_operator)
			VALUES ($1, $2, 'Someone', true) RETURNING id`, uuid.New(), uuid.New()).Scan(id)
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO platform_operator_grants (account_id, granted_by) VALUES ($1, $2)`, granted, configOnly); err != nil {
		t.Fatal(err)
	}

	svc := signin.New(signin.Options{Pool: pool, Sessions: sessions, Log: slog.New(slog.DiscardHandler)})
	if err := svc.RevokeDelistedOperators(ctx); err != nil {
		t.Fatalf("RevokeDelistedOperators: %v", err)
	}

	for _, tc := range []struct {
		name         string
		id           uuid.UUID
		wantOperator bool
	}{
		{"with a grant", granted, true},
		{"config only", configOnly, false},
	} {
		s, err := sessions.Create(ctx, tc.id)
		if err != nil {
			t.Fatal(err)
		}
		got, err := sessions.Lookup(ctx, s.Token)
		if err != nil {
			t.Fatal(err)
		}
		if got.Account.IsConfigPlatformOperator {
			t.Errorf("%s: the config-derived role survived", tc.name)
		}
		if got.IsPlatformOperator != tc.wantOperator {
			t.Errorf("%s: Platform operator = %v, want %v", tc.name, got.IsPlatformOperator, tc.wantOperator)
		}
	}

	var n int
	err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_entries
		WHERE action = 'platform_operator.config_revoked' AND acting_role = 'system' AND actor_account_id IS NULL AND organization_id IS NULL`).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("%d config revocations audited, want 2", n)
	}
}
