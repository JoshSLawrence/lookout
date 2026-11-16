package httpapi_test

import (
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// Opting in to the live test, as for package entra's: a test tenant whose
// connection has Application.ReadWrite.All and which holds the app
// registrations lookout-test-01 to lookout-test-12.
const (
	envLiveGraph    = "LOOKOUT_TEST_LIVE_GRAPH"
	envLiveTenantID = "LOOKOUT_DEV_TENANT_ID"
	envLiveClientID = "LOOKOUT_DEV_CONN_CLIENT_ID"
	liveTestApps    = 12
)

// TestLiveMasterList registers a real Entra tenant through the API, syncs
// it from Microsoft Graph, and checks the master list's expiry filters and
// refresh through the API. It changes nothing in Entra, and logs no client
// secret values or hints.
func TestLiveMasterList(t *testing.T) {
	if os.Getenv(envLiveGraph) == "" {
		t.Skip(envLiveGraph + " is not set: set it to 1, with " + envLiveTenantID + ", " + envLiveClientID +
			" and LOOKOUT_DEV_CONN_CLIENT_SECRET, to test the master list against a real Entra tenant")
	}
	tenantID, err1 := uuid.Parse(os.Getenv(envLiveTenantID))
	clientID, err2 := uuid.Parse(os.Getenv(envLiveClientID))
	secret := os.Getenv("LOOKOUT_DEV_CONN_CLIENT_SECRET")
	if err1 != nil || err2 != nil || secret == "" {
		t.Fatalf("set %s and %s to GUIDs, and LOOKOUT_DEV_CONN_CLIENT_SECRET to the connection's client secret", envLiveTenantID, envLiveClientID)
	}

	h := newHarness(t, harnessOptions{liveGraph: azure.NewGraphClient(azure.GraphOptions{})})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Live", "live")
	wantStatus(t, h.call(avery, http.MethodPost, "/api/v1/orgs/live/entra-tenants", api.RegisterEntraTenantRequest{
		TenantId: tenantID, DisplayName: "Live test tenant", ClientId: clientID, ClientSecret: &secret,
	}), http.StatusCreated)
	res := h.sync(tenantID)
	t.Logf("%s sync: %d app registrations", res.Kind, res.Upserted)

	all := h.appRegistrations(avery, "live", "")
	if n := len(slices.DeleteFunc(slices.Clone(all), func(a api.AppRegistration) bool { return !a.IsEntraConnection })); n != 1 {
		t.Errorf("%d app registrations have the Entra connection badge, want 1", n)
	}
	test := h.appRegistrations(avery, "live", "name=lookout-test-")
	if len(test) != liveTestApps {
		t.Fatalf("the master list has %d lookout-test-* app registrations, want %d", len(test), liveTestApps)
	}
	now := time.Now()
	for _, a := range test {
		var ends []string
		for _, s := range a.ClientSecrets {
			if s.EndAt != nil {
				ends = append(ends, s.EndAt.Format(time.DateOnly))
			}
		}
		next := "none"
		if a.NextExpiryAt != nil {
			next = a.NextExpiryAt.Format(time.DateOnly)
		}
		t.Logf("%s: %d client secrets ending %v, next expiry %s, write access %v", a.DisplayName, a.ClientSecretCount, ends, next, a.WriteAccess)
	}

	// Each filter keeps exactly the app registrations whose client secrets,
	// as the master list shows them, say it should.
	expect := func(keep func(end time.Time) bool) []string {
		var out []string
		for _, a := range test {
			if slices.ContainsFunc(a.ClientSecrets, func(s api.ClientSecret) bool { return s.EndAt != nil && keep(*s.EndAt) }) {
				out = append(out, a.DisplayName)
			}
		}
		slices.Sort(out)
		return out
	}
	names := func(query string) []string {
		var out []string
		for _, a := range h.appRegistrations(avery, "live", "name=lookout-test-&"+query) {
			out = append(out, a.DisplayName)
		}
		slices.Sort(out)
		return out
	}
	for _, days := range []int{7, 30, 90, 180, 365, 730} {
		got := names("expiringWithinDays=" + strconv.Itoa(days))
		want := expect(func(end time.Time) bool { return end.After(now) && !end.After(now.AddDate(0, 0, days)) })
		if !slices.Equal(got, want) {
			t.Errorf("expiring within %d days: %v, want %v", days, got, want)
		}
		t.Logf("expiring within %d days: %d [%s]", days, len(got), strings.Join(got, ", "))
	}
	got := names("hasExpiredClientSecrets=true")
	if want := expect(func(end time.Time) bool { return !end.After(now) }); !slices.Equal(got, want) {
		t.Errorf("with expired client secrets: %v, want %v", got, want)
	}
	t.Logf("with expired client secrets: %d [%s]", len(got), strings.Join(got, ", "))

	// Refresh one live, once.
	first := test[0]
	refresh := "/api/v1/orgs/live/app-registrations/" + first.Id.String() + "/refresh"
	r := h.call(avery, http.MethodPost, refresh, nil)
	wantStatus(t, r, http.StatusOK)
	d := decode[api.AppRegistrationDetail](t, r).AppRegistration
	if d.RefreshedAt == nil || d.ClientSecretCount != first.ClientSecretCount || d.DeletedInEntraAt != nil {
		t.Errorf("after refreshing %s: %+v", first.DisplayName, d)
	}
	t.Logf("refreshed %s: %d client secrets, %d Entra owners", d.DisplayName, d.ClientSecretCount, len(d.OwnerObjectIds))
	r = h.call(avery, http.MethodPost, refresh, nil)
	wantError(t, r, http.StatusTooManyRequests, "rate_limited")
	t.Logf("refreshing again at once: 429, Retry-After %s", r.Header.Get("Retry-After"))
}
