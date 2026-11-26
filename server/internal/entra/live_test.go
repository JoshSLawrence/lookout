package entra_test

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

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
	// The deployment's sign-in app registration, if given, whose approval
	// the sync checks.
	signInClientID, _ := uuid.Parse(os.Getenv("LOOKOUT_SIGNIN_CLIENT_ID"))
	syncer.SignInClientID = signInClientID
	full, err := syncer.Sync(ctx, tenantID)
	if err != nil {
		t.Fatalf("full sync: %v", err)
	}
	if full.Kind != entra.KindFull {
		t.Errorf("first sync was %s, want full", full.Kind)
	}
	t.Logf("full sync: %d app registrations", full.Upserted)
	checkMirror(t, svc, pool, m, tg, tenantID)

	delta, err := syncer.Sync(ctx, tenantID)
	if err != nil {
		t.Fatalf("delta sync: %v", err)
	}
	if delta.Kind != entra.KindDelta || delta.Deleted != 0 {
		t.Errorf("second sync = %+v, want a delta sync that deletes nothing", delta)
	}
	t.Logf("delta sync: %d app registrations changed", delta.Upserted)
	checkMirror(t, svc, pool, m, tg, tenantID)
	checkExpiryFilters(t, svc, pool, m, tg, tenantID)
	checkRefresh(t, svc, pool, m, tenantID)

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

	// The connection reads service principals: its own app registration
	// has one, and a client ID nobody uses has none.
	if ok, err := tg.HasServicePrincipal(ctx, clientID); err != nil || !ok {
		t.Errorf("the connection's own service principal: %v, %v; want one", ok, err)
	}
	if ok, err := tg.HasServicePrincipal(ctx, uuid.New()); err != nil || ok {
		t.Errorf("a made-up client ID's service principal: %v, %v; want none", ok, err)
	}
	if signInClientID != uuid.Nil {
		if tenant.SignInApproval == string(entra.SignInApprovalUnknown) || tenant.SignInApprovalClientID == nil ||
			*tenant.SignInApprovalClientID != signInClientID || tenant.SignInApprovalCheckedAt == nil {
			t.Errorf("sign-in approval %s for %v, checked at %v; want it checked for the sign-in client ID",
				tenant.SignInApproval, tenant.SignInApprovalClientID, tenant.SignInApprovalCheckedAt)
		}
		t.Logf("sign-in approval: %s", tenant.SignInApproval)
	}
}

// checkMirror asserts the lookout-test-* app registrations are mirrored,
// each with exactly the client secrets Graph reports for it now, and the
// connection's own app registration is flagged.
func checkMirror(t *testing.T, svc *entra.Service, pool *pgxpool.Pool, m tenancy.Membership, tg azure.TenantGraph, tenantID uuid.UUID) {
	t.Helper()
	page, err := svc.AppRegistrationsIn(t.Context(), pool, m, entra.ListOptions{
		Filter: entra.Filter{EntraTenantID: &tenantID}, Size: entra.MaxPageSize,
	})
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

// liveTestApps lists the master list's lookout-test-* app registrations
// that match f, by display name.
func liveTestApps(t *testing.T, svc *entra.Service, pool *pgxpool.Pool, m tenancy.Membership, f entra.Filter) []entra.AppRegistration {
	t.Helper()
	f.Name = liveTestAppPrefix
	page, err := svc.AppRegistrationsIn(t.Context(), pool, m, entra.ListOptions{Filter: f, Size: entra.MaxPageSize})
	if err != nil {
		t.Fatal(err)
	}
	return page.Items
}

// checkExpiryFilters asserts the master list's expiry filters keep exactly
// the lookout-test-* app registrations that Graph's client secrets say
// they should.
func checkExpiryFilters(t *testing.T, svc *entra.Service, pool *pgxpool.Pool, m tenancy.Membership, tg azure.TenantGraph, tenantID uuid.UUID) {
	t.Helper()
	now := time.Now()
	live := map[string]azure.Application{}
	for _, a := range liveTestApps(t, svc, pool, m, entra.Filter{EntraTenantID: &tenantID}) {
		app, err := tg.Application(t.Context(), a.ObjectID)
		if err != nil {
			t.Fatalf("read %s from Graph: %v", a.DisplayName, err)
		}
		live[a.DisplayName] = app
	}
	names := func(apps []entra.AppRegistration) []string {
		var out []string
		for _, a := range apps {
			out = append(out, a.DisplayName)
		}
		slices.Sort(out)
		return out
	}
	expect := func(keep func(end time.Time) bool) []string {
		var out []string
		for name, app := range live {
			if slices.ContainsFunc(app.ClientSecrets, func(s azure.ClientSecret) bool { return s.End != nil && keep(*s.End) }) {
				out = append(out, name)
			}
		}
		slices.Sort(out)
		return out
	}
	for _, days := range []int{7, 30, 90, 365, 730} {
		got := names(liveTestApps(t, svc, pool, m, entra.Filter{EntraTenantID: &tenantID, ExpiringWithinDays: &days}))
		want := expect(func(end time.Time) bool { return end.After(now) && !end.After(now.AddDate(0, 0, days)) })
		if !slices.Equal(got, want) {
			t.Errorf("expiring within %d days: %v, Graph says %v", days, got, want)
		}
		t.Logf("expiring within %d days: %d of %d", days, len(got), len(live))
	}
	expired := true
	got := names(liveTestApps(t, svc, pool, m, entra.Filter{EntraTenantID: &tenantID, HasExpiredClientSecrets: &expired}))
	if want := expect(func(end time.Time) bool { return !end.After(now) }); !slices.Equal(got, want) {
		t.Errorf("with expired client secrets: %v, Graph says %v", got, want)
	}
	t.Logf("with expired client secrets: %d of %d", len(got), len(live))
}

// checkRefresh refreshes one lookout-test-* app registration live, and
// asserts a second refresh at once is refused.
func checkRefresh(t *testing.T, svc *entra.Service, pool *pgxpool.Pool, m tenancy.Membership, tenantID uuid.UUID) {
	t.Helper()
	apps := liveTestApps(t, svc, pool, m, entra.Filter{EntraTenantID: &tenantID})
	if len(apps) == 0 {
		t.Fatal("no app registration to refresh")
	}
	if err := svc.Refresh(t.Context(), m, apps[0].ID); err != nil {
		t.Fatalf("refresh %s: %v", apps[0].DisplayName, err)
	}
	got, err := svc.AppRegistrationIn(t.Context(), pool, m, apps[0].ID)
	if err != nil || got.RefreshedAt == nil || got.ClientSecretCount != len(apps[0].ClientSecrets) {
		t.Errorf("after refreshing %s: %+v, %v", apps[0].DisplayName, got, err)
	}
	if _, ok := errors.AsType[*entra.RefreshLimitedError](svc.Refresh(t.Context(), m, apps[0].ID)); !ok {
		t.Error("a second refresh at once wasn't refused")
	}
}
