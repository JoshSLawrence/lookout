package httpapi_test

import (
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// envLiveOwner is the home Entra identity, as <tenant ID>:<object ID>, of a
// user in the live test tenant who is an Entra owner of the odd-numbered
// lookout-test-* app registrations and not of the even-numbered ones.
// Without it, the test uses the first of LOOKOUT_PLATFORM_OPERATORS.
const envLiveOwner = "LOOKOUT_TEST_LIVE_OWNER"

// TestLiveClaim exercises the claim service's ownership check against the
// real Entra owners of the live test tenant's app registrations: the
// owner claims an odd-numbered lookout-test-* app registration directly,
// read live from Microsoft Graph, and is refused an even-numbered one, for
// which the Team then submits a claim request. Nothing in Entra changes;
// the claim, request and release are Lookout's own.
func TestLiveClaim(t *testing.T) {
	if os.Getenv(envLiveGraph) == "" {
		t.Skip(envLiveGraph + " is not set: set it to 1, with " + envLiveTenantID + ", " + envLiveClientID +
			", LOOKOUT_DEV_CONN_CLIENT_SECRET and " + envLiveOwner + " or " + config.EnvPlatformOperators +
			", to test claims against a real Entra tenant")
	}
	tenantID, err1 := uuid.Parse(os.Getenv(envLiveTenantID))
	clientID, err2 := uuid.Parse(os.Getenv(envLiveClientID))
	secret := os.Getenv("LOOKOUT_DEV_CONN_CLIENT_SECRET")
	if err1 != nil || err2 != nil || secret == "" {
		t.Fatalf("set %s and %s to GUIDs, and LOOKOUT_DEV_CONN_CLIENT_SECRET to the connection's client secret", envLiveTenantID, envLiveClientID)
	}
	owner := liveOwner(t, tenantID)

	h := newHarness(t, harnessOptions{liveGraph: azure.NewGraphClient(azure.GraphOptions{})})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Live", "live")
	wantStatus(t, h.call(avery, http.MethodPost, "/api/v1/orgs/live/entra-tenants", api.RegisterEntraTenantRequest{
		TenantId: tenantID, DisplayName: "Live test tenant", ClientId: clientID, ClientSecret: &secret,
	}), http.StatusCreated)
	h.sync(tenantID)

	// The owner, as an Account that has signed in from the live tenant, is
	// a plain member and the Team owner of Platform.
	ownerID := h.seedMember(t, "live", "Live owner")
	h.exec(`UPDATE accounts SET entra_tenant_id = $2, entra_object_id = $3 WHERE id = $1`, ownerID, owner.TenantID, owner.ObjectID)
	team := h.createTeam(avery, "live", "Platform")
	wantStatus(t, h.addTeamMember(avery, "live", team.Id, ownerID, api.TeamRoleOwner), http.StatusCreated)
	m, err := tenancy.New(h.pool, nil, slog.New(slog.DiscardHandler)).Membership(t.Context(), ownerID, "live")
	if err != nil {
		t.Fatal(err)
	}

	apps := map[string]api.AppRegistration{}
	for _, a := range h.appRegistrations(avery, "live", "name=lookout-test-") {
		apps[a.DisplayName] = a
	}
	odd, even := apps["lookout-test-01"], apps["lookout-test-02"]
	if odd.Id == uuid.Nil || even.Id == uuid.Nil {
		t.Fatalf("the live tenant has no lookout-test-01 and lookout-test-02: %v", slices.Sorted(maps.Keys(apps)))
	}
	t.Logf("mirrored Entra owners: lookout-test-01 %d (owner among them: %v), lookout-test-02 %d (owner among them: %v)",
		len(odd.OwnerObjectIds), slices.Contains(odd.OwnerObjectIds, owner.ObjectID),
		len(even.OwnerObjectIds), slices.Contains(even.OwnerObjectIds, owner.ObjectID))

	// An Entra owner claims directly, checked live.
	claimed, err := h.claims.Claim(t.Context(), m, odd.Id, team.Id)
	if err != nil {
		t.Fatalf("claim lookout-test-01 as one of its Entra owners: %v", err)
	}
	if claimed.Method != claims.MethodEntraOwner || claimed.Owners == nil || claimed.Owners.Source != entra.OwnersLive {
		t.Errorf("claimed lookout-test-01: %+v", claimed)
	}
	t.Logf("claimed lookout-test-01 directly, with its %d Entra owners read %s", len(claimed.Owners.Owners), claimed.Owners.Source)

	// Not one of its Entra owners: refused, checked live, so the Team
	// requests it instead.
	_, err = h.claims.Claim(t.Context(), m, even.Id, team.Id)
	notOwner, ok := errors.AsType[*claims.NotEntraOwnerError](err)
	if !ok || notOwner.Owners.Source != entra.OwnersLive {
		t.Fatalf("claim lookout-test-02 as someone who isn't one of its Entra owners = %v", err)
	}
	t.Logf("refused lookout-test-02 directly, with its %d Entra owners read %s", len(notOwner.Owners.Owners), notOwner.Owners.Source)
	r, err := h.claims.Request(t.Context(), m, even.Id, team.Id, "Live test: Platform runs lookout-test-02.")
	if err != nil || r.Status != claims.StatusPending {
		t.Fatalf("request lookout-test-02 = %+v, %v", r, err)
	}

	// Release, and cancel the request, so nothing is left claimed.
	if _, err := h.claims.Release(t.Context(), m, odd.Id); err != nil {
		t.Errorf("release lookout-test-01: %v", err)
	}
	if _, err := h.claims.Cancel(t.Context(), m, r.ID); err != nil {
		t.Errorf("cancel the request for lookout-test-02: %v", err)
	}
}

// liveOwner reads the live owner's home Entra identity from envLiveOwner,
// or else the first of LOOKOUT_PLATFORM_OPERATORS in the live tenant.
func liveOwner(t *testing.T, tenantID uuid.UUID) config.EntraIdentity {
	t.Helper()
	raw := os.Getenv(envLiveOwner)
	if raw == "" {
		for entry := range strings.SplitSeq(os.Getenv(config.EnvPlatformOperators), ",") {
			if tid, _, ok := strings.Cut(strings.TrimSpace(entry), ":"); ok && strings.EqualFold(tid, tenantID.String()) {
				raw = strings.TrimSpace(entry)
				break
			}
		}
	}
	tid, oid, ok := strings.Cut(raw, ":")
	tenant, err1 := uuid.Parse(tid)
	object, err2 := uuid.Parse(oid)
	if !ok || err1 != nil || err2 != nil {
		t.Fatalf("set %s, or %s, to <tenant ID>:<object ID> of a user in the live tenant who is an Entra owner of the odd-numbered lookout-test-* app registrations",
			envLiveOwner, config.EnvPlatformOperators)
	}
	return config.EntraIdentity{TenantID: tenant, ObjectID: object}
}
