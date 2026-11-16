package entra_test

import (
	"crypto/rand"
	"encoding/base64"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Opting in to the live test, and the real Entra connection it uses: a
// test tenant whose connection has Application.ReadWrite.All and which
// holds the app registrations lookout-test-01 to lookout-test-12, each with
// at least one client secret.
const (
	EnvLiveGraph          = "LOOKOUT_TEST_LIVE_GRAPH"
	EnvLiveTenantID       = "LOOKOUT_DEV_TENANT_ID"
	EnvLiveClientID       = "LOOKOUT_DEV_CONN_CLIENT_ID"
	liveTestAppPrefix     = "lookout-test-"
	liveTestAppRegistered = 12
)

// TestLiveSync registers a real Entra tenant, tests its connection and runs
// a full sync and then a delta sync against Microsoft Graph. It changes
// nothing in Entra.
func TestLiveSync(t *testing.T) {
	if os.Getenv(EnvLiveGraph) == "" {
		t.Skip(EnvLiveGraph + " is not set: set it to 1, with " + EnvLiveTenantID + ", " + EnvLiveClientID +
			" and LOOKOUT_DEV_CONN_CLIENT_SECRET, to sync a real Entra tenant")
	}
	tenantID, err1 := uuid.Parse(os.Getenv(EnvLiveTenantID))
	clientID, err2 := uuid.Parse(os.Getenv(EnvLiveClientID))
	secret := os.Getenv("LOOKOUT_DEV_CONN_CLIENT_SECRET")
	if err1 != nil || err2 != nil || secret == "" {
		t.Fatalf("set %s and %s to GUIDs, and LOOKOUT_DEV_CONN_CLIENT_SECRET to the connection's client secret", EnvLiveTenantID, EnvLiveClientID)
	}

	pool := dbtest.Pool(t)
	ctx := t.Context()
	log := slog.New(slog.DiscardHandler)
	key := make([]byte, secretbox.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	keys, err := secretbox.Parse(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	graph := azure.NewGraphClient(azure.GraphOptions{})
	tg := graph.Tenant(azure.Credentials{TenantID: tenantID, ClientID: clientID, ClientSecret: logging.Secret(secret)})

	var accountID, orgID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES ($1, $2, 'Live test') RETURNING id`, uuid.New(), uuid.New()).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ('live', 'Live', $1) RETURNING id`,
		accountID).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, orgID, accountID); err != nil {
		t.Fatal(err)
	}
	m := tenancy.Membership{AccountID: accountID, OrgID: orgID, Slug: "live", Role: tenancy.RoleAdmin}
	svc := entra.New(pool, keys, graph, log)
	if _, err := svc.Register(ctx, m, entra.Registration{
		TenantID: tenantID, DisplayName: "Live test tenant", ClientID: clientID, ClientSecret: logging.Secret(secret),
	}); err != nil {
		t.Fatal(err)
	}

	res, err := svc.Test(ctx, m, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.WriteMode == nil || *res.WriteMode != azure.WriteModeTenantWide {
		t.Fatalf("Test connection: ok %v, problem %q, write mode %v: %s", res.OK, res.Problem, res.WriteMode, res.Message)
	}

	syncer := entra.NewSyncer(pool, keys, graph, nil, log)
	full, err := syncer.Sync(ctx, tenantID)
	if err != nil {
		t.Fatalf("full sync: %v", err)
	}
	if full.Kind != entra.KindFull {
		t.Errorf("first sync was %s, want full", full.Kind)
	}
	t.Logf("full sync: %d app registrations", full.Upserted)
	checkMirror(t, svc, m, tg, tenantID)

	delta, err := syncer.Sync(ctx, tenantID)
	if err != nil {
		t.Fatalf("delta sync: %v", err)
	}
	if delta.Kind != entra.KindDelta || delta.Deleted != 0 {
		t.Errorf("second sync = %+v, want a delta sync that deletes nothing", delta)
	}
	t.Logf("delta sync: %d app registrations changed", delta.Upserted)
	checkMirror(t, svc, m, tg, tenantID)

	tenant, err := svc.Get(ctx, m, tenantID)
	if err != nil {
		t.Fatal(err)
	}
	if tenant.WriteMode == nil || *tenant.WriteMode != string(azure.WriteModeTenantWide) || tenant.LastSyncError != nil ||
		tenant.DeltaLink == nil || tenant.PasswordLifetimeStatus == "unknown" {
		t.Errorf("after syncing: write mode %v, error %v, delta link set %v, password lifetime %s",
			tenant.WriteMode, tenant.LastSyncError, tenant.DeltaLink != nil, tenant.PasswordLifetimeStatus)
	}
	t.Logf("password lifetime: %s", tenant.PasswordLifetimeStatus)
}

// checkMirror asserts the lookout-test-* app registrations are mirrored,
// each with exactly the client secrets Graph reports for it now, and the
// connection's own app registration is flagged.
func checkMirror(t *testing.T, svc *entra.Service, m tenancy.Membership, tg azure.TenantGraph, tenantID uuid.UUID) {
	t.Helper()
	page, err := svc.AppRegistrations(t.Context(), m, &tenantID, "", entra.MaxPageSize)
	if err != nil {
		t.Fatal(err)
	}
	test, connections, secrets := 0, 0, 0
	for _, a := range page.Items {
		if a.IsEntraConnection {
			connections++
		}
		if !strings.HasPrefix(a.DisplayName, liveTestAppPrefix) {
			continue
		}
		test++
		if a.DeletedInEntraAt != nil {
			t.Errorf("%s is marked deleted in Entra", a.DisplayName)
		}
		live, err := tg.Application(t.Context(), a.ObjectID)
		if err != nil {
			t.Fatalf("read %s from Graph: %v", a.DisplayName, err)
		}
		var want, got []string
		for _, s := range live.ClientSecrets {
			want = append(want, s.KeyID.String())
		}
		for _, s := range a.ClientSecrets {
			got = append(got, s.KeyID.String())
			if s.EndAt == nil || s.Hint == nil {
				t.Errorf("%s: client secret %s has no end date or hint", a.DisplayName, s.KeyID)
			}
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: mirrored client secrets %v, Graph has %v", a.DisplayName, got, want)
		}
		secrets += len(got)
	}
	t.Logf("%d %s* app registrations with %d client secrets in all", test, liveTestAppPrefix, secrets)
	if test != liveTestAppRegistered {
		t.Errorf("mirrored %d %s* app registrations, want %d", test, liveTestAppPrefix, liveTestAppRegistered)
	}
	if connections != 1 {
		t.Errorf("%d app registrations are flagged as the Entra connection, want 1", connections)
	}
}
