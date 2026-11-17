package httpapi_test

import (
	"context"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

var fakeSignInClientID = uuid.MustParse(config.FakeSignInClientID)

// wantApproval checks an Entra tenant's sign-in approval, as an
// Organization admin sees it.
func wantApproval(t *testing.T, got api.EntraTenant, want api.SignInApprovalStatus, checked bool) {
	t.Helper()
	a := got.SignInApproval
	if a == nil {
		t.Fatalf("%s: no sign-in approval for an Organization admin", got.DisplayName)
	}
	if a.Status != want || (a.CheckedAt != nil) != checked {
		t.Errorf("%s: sign-in approval = %s, checked at %v; want %s, checked %v", got.DisplayName, a.Status, a.CheckedAt, want, checked)
	}
}

// Acceptance (#54): each Entra tenant shows Organization admins whether it
// has approved the sign-in app registration, as its Entra connection finds
// it during the sync, and the admin-consent link that approves it.
func TestSignInApproval(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	clock := h.useSyncClock()
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	tailspin := azure.FakeTenants[2]
	for _, seed := range []azure.FakeTenantSeed{contosoSeed, fabrikamSeed, tailspin} {
		got := h.registerFakeTenant(avery, "contoso", seed, seed.DisplayName)
		// Unknown until the worker checks.
		wantApproval(t, got, api.SignInApprovalStatusUnknown, false)
		a := got.SignInApproval
		if a.SignInClientId != fakeSignInClientID {
			t.Errorf("signInClientId = %s, want the deployment's, %s", a.SignInClientId, fakeSignInClientID)
		}
		link, err := url.Parse(a.AdminConsentUrl)
		if err != nil {
			t.Fatal(err)
		}
		q := link.Query()
		if link.Scheme != "https" || link.Host != "login.microsoftonline.com" || link.Path != "/"+seed.TenantID.String()+"/v2.0/adminconsent" ||
			q.Get("client_id") != fakeSignInClientID.String() || q.Get("scope") != "openid profile email" ||
			q.Get("redirect_uri") != h.base+"/api/v1/auth/callback" || len(q) != 3 {
			t.Errorf("%s: adminConsentUrl = %s", seed.DisplayName, a.AdminConsentUrl)
		}
	}

	// The sync checks through each connection: the fake Contoso has
	// approved the sign-in app registration, Tailspin hasn't, and
	// Fabrikam's connection can't read service principals.
	for _, tc := range []struct {
		seed azure.FakeTenantSeed
		want api.SignInApprovalStatus
	}{
		{contosoSeed, api.SignInApprovalStatusApproved},
		{tailspin, api.SignInApprovalStatusNotApproved},
		{fabrikamSeed, api.SignInApprovalStatusUnknown},
	} {
		h.sync(tc.seed.TenantID)
		wantApproval(t, h.entraTenant(avery, "contoso", tc.seed.TenantID), tc.want, true)
	}
	res := h.get(avery.Client, "/api/v1/orgs/contoso/entra-tenants")
	wantStatus(t, res, http.StatusOK)
	for _, et := range decode[api.EntraTenantList](t, res).EntraTenants {
		if et.SignInApproval == nil {
			t.Errorf("the list shows an Organization admin no sign-in approval for %s", et.DisplayName)
		}
	}

	// Other members never see it.
	blake := h.join(avery, "contoso", "member")
	if got := h.entraTenant(blake, "contoso", contosoSeed.TenantID); got.SignInApproval != nil {
		t.Errorf("a member sees the sign-in approval: %+v", got.SignInApproval)
	}
	res = h.get(blake.Client, "/api/v1/orgs/contoso/entra-tenants")
	wantStatus(t, res, http.StatusOK)
	for _, et := range decode[api.EntraTenantList](t, res).EntraTenants {
		if et.SignInApproval != nil {
			t.Errorf("a member sees the sign-in approval of %s", et.DisplayName)
		}
	}

	// Approving it in Tailspin shows at the sync that next checks the
	// connection's permissions.
	h.graph.SetServicePrincipal(tailspin.TenantID, fakeSignInClientID, true)
	h.sync(tailspin.TenantID)
	wantApproval(t, h.entraTenant(avery, "contoso", tailspin.TenantID), api.SignInApprovalStatusNotApproved, true)
	clock.Set(clock.Now().Add(entra.WriteModeRecheck + time.Minute))
	h.sync(tailspin.TenantID)
	wantApproval(t, h.entraTenant(avery, "contoso", tailspin.TenantID), api.SignInApprovalStatusApproved, true)

	// Once Fabrikam's connection may read service principals, it knows.
	h.graph.DenyServicePrincipalReads(fabrikamSeed.TenantID, false)
	clock.Set(clock.Now().Add(entra.WriteModeRecheck + time.Minute))
	h.sync(fabrikamSeed.TenantID)
	wantApproval(t, h.entraTenant(avery, "contoso", fabrikamSeed.TenantID), api.SignInApprovalStatusNotApproved, true)

	// What the worker found for another sign-in app registration, as
	// before the deployment changed its own, is unknown.
	h.exec(`UPDATE entra_tenants SET sign_in_approval_client_id = $1 WHERE tenant_id = $2`, uuid.New(), contosoSeed.TenantID)
	wantApproval(t, h.entraTenant(avery, "contoso", contosoSeed.TenantID), api.SignInApprovalStatusUnknown, true)

	// A new connection starts again from unknown.
	res = h.call(avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+tailspin.TenantID.String(),
		api.UpdateEntraTenantRequest{ClientSecret: new(tailspin.ClientSecret)})
	wantStatus(t, res, http.StatusOK)
	wantApproval(t, decode[api.EntraTenant](t, res), api.SignInApprovalStatusUnknown, false)

	h.sync(tailspin.TenantID)
	wantApproval(t, h.entraTenant(avery, "contoso", tailspin.TenantID), api.SignInApprovalStatusApproved, true)

	// Losing Application.Read.All makes it unknown, as the sync fails.
	h.graph.SetWriteMode(tailspin.TenantID, azure.WriteModeInsufficient)
	clock.Set(clock.Now().Add(entra.WriteModeRecheck + time.Minute))
	if _, err := h.syncer.Sync(t.Context(), tailspin.TenantID); azure.ProblemOf(err) != azure.ProblemConsentMissing {
		t.Errorf("sync without consent: err = %v", err)
	}
	wantApproval(t, h.entraTenant(avery, "contoso", tailspin.TenantID), api.SignInApprovalStatusUnknown, true)
}

// flakySPGraph is the fake Graph, except that reading a service principal
// fails as if Graph were unavailable while fail is set.
type flakySPGraph struct {
	azure.Graph
	fail *atomic.Bool
}

func (g flakySPGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return flakySPTenant{TenantGraph: g.Graph.Tenant(c), fail: g.fail}
}

type flakySPTenant struct {
	azure.TenantGraph
	fail *atomic.Bool
}

func (t flakySPTenant) HasServicePrincipal(ctx context.Context, appID uuid.UUID) (bool, error) {
	if t.fail.Load() {
		return false, &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: &azure.GraphError{Status: 503, Code: "serviceUnavailable"}}
	}
	return t.TenantGraph.HasServicePrincipal(ctx, appID)
}

// A check of the sign-in approval that fails in a way that may pass keeps
// what Lookout knew, and doesn't fail the sync.
func TestSignInApprovalSurvivesAFailedCheck(t *testing.T) {
	fail := &atomic.Bool{}
	h := newHarness(t, harnessOptions{liveGraph: flakySPGraph{Graph: azure.NewFakeGraph(), fail: fail}})
	clock := h.useSyncClock()
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.sync(contosoSeed.TenantID)
	before := h.entraTenant(avery, "contoso", contosoSeed.TenantID)
	wantApproval(t, before, api.SignInApprovalStatusApproved, true)

	fail.Store(true)
	clock.Set(clock.Now().Add(entra.WriteModeRecheck + time.Minute))
	h.sync(contosoSeed.TenantID)
	after := h.entraTenant(avery, "contoso", contosoSeed.TenantID)
	wantApproval(t, after, api.SignInApprovalStatusApproved, true)
	if !after.SignInApproval.CheckedAt.Equal(*before.SignInApproval.CheckedAt) {
		t.Errorf("checkedAt moved from %v to %v after a failed check", before.SignInApproval.CheckedAt, after.SignInApproval.CheckedAt)
	}
}

// A worker that isn't told the sign-in client ID records every Entra
// tenant's sign-in approval as unknown.
func TestSignInApprovalUnknownWithoutTheSignInClientID(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	h.syncer.SignInClientID = uuid.Nil
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.sync(contosoSeed.TenantID)
	wantApproval(t, h.entraTenant(avery, "contoso", contosoSeed.TenantID), api.SignInApprovalStatusUnknown, true)
}

// Entra returns to the sign-in redirect URI from an admin-consent link:
// nobody signs in, and the sign-in page says the approval went through.
func TestCallbackFromAdminConsent(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	res := h.get(h.client, "/api/v1/auth/callback?admin_consent=True&tenant="+contosoSeed.TenantID.String()+"&scope=openid+profile+email")
	wantStatus(t, res, http.StatusFound)
	if got, want := res.Header.Get("Location"), h.base+"/sign-in?notice=sign_in_approved"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
	if c := findCookie(res, session.CookieName); c != nil && c.MaxAge >= 0 {
		t.Error("returning from admin consent set a session cookie")
	}

	// An admin who declines comes back with an error, as from sign-in.
	res = h.get(h.client, "/api/v1/auth/callback?error=access_denied&error_description=declined")
	wantStatus(t, res, http.StatusFound)
	if got := res.Header.Get("Location"); got != h.base+"/sign-in?error=cancelled" {
		t.Errorf("Location after declining = %q", got)
	}
}
