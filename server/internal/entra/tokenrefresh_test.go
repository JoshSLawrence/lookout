package entra_test

import (
	"crypto/rand"
	"encoding/base64"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure/graphtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Test connection, in api, and a sync, in worker, recover once permissions
// are granted to a connection that had none, though each process holds a
// token from before. Then they follow the grants made, or taken away, while
// the tokens they hold stay as they were.
func TestChangedPermissionsReachTestConnectionAndSync(t *testing.T) {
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
	var accountID, orgID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES ($1, $2, 'Admin') RETURNING id`, uuid.New(), uuid.New()).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ('contoso', 'Contoso', $1) RETURNING id`,
		accountID).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, orgID, accountID); err != nil {
		t.Fatal(err)
	}
	m := tenancy.Membership{AccountID: accountID, OrgID: orgID, Slug: "contoso", Role: tenancy.RoleAdmin}

	// Both processes share one clock, which the test moves on.
	now := time.Now()
	clock := func() time.Time { return now }
	ms := graphtest.New(t, graphtest.ReadAll)
	// process is a GraphClient of its own: a process that has just started.
	process := func() azure.Graph {
		return azure.NewGraphClient(azure.GraphOptions{AuthorityURL: ms.URL, GraphURL: ms.URL + "/v1.0", Now: clock})
	}
	if _, err := entra.New(pool, keys, process(), log).Register(ctx, m, entra.Registration{
		TenantID: graphtest.TenantID, DisplayName: "Contoso", ClientID: graphtest.ClientID, ClientSecret: "s3cret",
	}); err != nil {
		t.Fatal(err)
	}

	ms.Grant()
	api := entra.New(pool, keys, process(), log)
	api.Now = clock
	worker := entra.NewSyncer(pool, keys, process(), nil, log)
	worker.Now = clock
	tested := func() entra.TestResult {
		t.Helper()
		res, err := api.Test(ctx, m, graphtest.TenantID)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := tested(); res.OK || res.Problem != azure.ProblemConsentMissing {
		t.Fatalf("Test connection without permissions = %+v", res)
	}
	if _, err := worker.Sync(ctx, graphtest.TenantID); azure.ProblemOf(err) != azure.ProblemConsentMissing {
		t.Fatalf("sync without permissions: %v", err)
	}

	// Test connection works at once, as it gets a new token itself.
	ms.Grant(graphtest.ReadAll, graphtest.ReadWriteMine)
	now = now.Add(15 * time.Second)
	if res := tested(); !res.OK || *res.WriteMode != azure.WriteModeOwnedOnly {
		t.Fatalf("Test connection once granted = %+v", res)
	}
	// The worker's token is renewed once it's a minute old.
	now = now.Add(time.Minute)
	synced, err := worker.Sync(ctx, graphtest.TenantID)
	if err != nil || synced.Upserted != 2 {
		t.Fatalf("sync once granted = %+v, %v", synced, err)
	}

	// Owned-only to Tenant-wide, and back to reading alone: both tell from
	// the grants, whatever their tokens carry.
	for _, tc := range []struct {
		granted []string
		want    azure.WriteMode
	}{
		{[]string{graphtest.ReadWriteAll}, azure.WriteModeTenantWide},
		{[]string{graphtest.ReadAll}, azure.WriteModeReadOnly},
	} {
		ms.Grant(tc.granted...)
		now = now.Add(entra.WriteModeRecheck + time.Second)
		if _, err := worker.Sync(ctx, graphtest.TenantID); err != nil {
			t.Fatal(err)
		}
		tenant, err := api.Get(ctx, m, graphtest.TenantID)
		if err != nil || tenant.WriteMode == nil || *tenant.WriteMode != string(tc.want) {
			t.Errorf("after a sync, write mode %v, %v; want %s", tenant.WriteMode, err, tc.want)
		}
		if res := tested(); !res.OK || *res.WriteMode != tc.want {
			t.Errorf("Test connection = %+v, want %s", res, tc.want)
		}
	}
}
