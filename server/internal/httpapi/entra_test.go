package httpapi_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river/rivertest"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
)

var (
	contosoSeed  = azure.FakeTenants[0]
	fabrikamSeed = azure.FakeTenants[1]
)

func register(seed azure.FakeTenantSeed, name string) api.RegisterEntraTenantRequest {
	return api.RegisterEntraTenantRequest{
		TenantId: seed.TenantID, DisplayName: name, ClientId: seed.ClientID, ClientSecret: new(seed.ClientSecret),
	}
}

// registerFakeTenant registers one of the fake Graph's Entra tenants to the
// Organization, with its working connection.
func (h *harness) registerFakeTenant(b *browser, slug string, seed azure.FakeTenantSeed, name string) api.EntraTenant {
	h.t.Helper()
	res := h.call(b, http.MethodPost, "/api/v1/orgs/"+slug+"/entra-tenants", register(seed, name))
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.EntraTenant](h.t, res)
}

// syncClockStart is when useSyncClock's clock starts: midday UTC, so
// moving it on by minutes never reaches entra.NightlyFullSyncHour, whatever
// the real time.
var syncClockStart = time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)

// useSyncClock drives the syncer from a testClock that starts at
// syncClockStart, until the test ends.
func (h *harness) useSyncClock() *testClock {
	h.t.Helper()
	c := &testClock{now: syncClockStart}
	h.syncer.Now = c.Now
	h.t.Cleanup(func() { h.syncer.Now = time.Now })
	return c
}

// sync syncs an Entra tenant from the fake Graph, as the worker does.
func (h *harness) sync(tenantID uuid.UUID) entra.SyncResult {
	h.t.Helper()
	// In a River job's context, as the worker's sync job runs, so what
	// runs after a sync can queue jobs.
	res, err := h.syncer.Sync(rivertest.WorkContext(h.t.Context(), h.jobs), tenantID)
	if err != nil {
		h.t.Fatalf("sync %s: %v", tenantID, err)
	}
	return res
}

func (h *harness) entraTenant(b *browser, slug string, tenantID uuid.UUID) api.EntraTenant {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/"+slug+"/entra-tenants/"+tenantID.String())
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.EntraTenant](h.t, res)
}

// appRegistrations returns every page of the Organization's mirrored app
// registrations, with query added to each request.
func (h *harness) appRegistrations(b *browser, slug, query string) []api.AppRegistration {
	h.t.Helper()
	var out []api.AppRegistration
	cursor := ""
	for {
		q := url.Values{}
		if query != "" {
			var err error
			if q, err = url.ParseQuery(query); err != nil {
				h.t.Fatal(err)
			}
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		res := h.get(b.Client, "/api/v1/orgs/"+slug+"/app-registrations?"+q.Encode())
		wantStatus(h.t, res, http.StatusOK)
		page := decode[api.AppRegistrationPage](h.t, res)
		out = append(out, page.AppRegistrations...)
		if page.NextCursor == nil {
			return out
		}
		cursor = *page.NextCursor
	}
}

func findApp(apps []api.AppRegistration, name string) *api.AppRegistration {
	for i := range apps {
		if apps[i].DisplayName == name {
			return &apps[i]
		}
	}
	return nil
}

func (h *harness) testConnection(b *browser, slug string, tenantID uuid.UUID) api.ConnectionTest {
	h.t.Helper()
	res := h.call(b, http.MethodPost, "/api/v1/orgs/"+slug+"/entra-tenants/"+tenantID.String()+"/test", nil)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.ConnectionTest](h.t, res)
}

func TestEntraTenantLifecycle(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	base := "/api/v1/orgs/contoso/entra-tenants"

	res := h.call(avery, http.MethodPost, base, register(contosoSeed, "  Contoso production  "))
	wantStatus(t, res, http.StatusCreated)
	if strings.Contains(string(res.Body), contosoSeed.ClientSecret) {
		t.Fatal("the response contains the client secret")
	}
	created := decode[api.EntraTenant](t, res)
	if created.DisplayName != "Contoso production" || created.UsersMaySignIn || created.Connection.ClientId != contosoSeed.ClientID {
		t.Errorf("registered = %+v", created)
	}
	if created.WriteMode.Mode != nil || created.Sync.LastSucceededAt != nil || created.PasswordLifetime.Status != "unknown" {
		t.Errorf("a new Entra tenant already has a write mode or sync: %+v", created)
	}

	// The client secret is sealed, bound to the Entra tenant.
	var version int
	var ciphertext []byte
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_key_version, client_secret_ciphertext FROM entra_tenants WHERE tenant_id = $1`,
		contosoSeed.TenantID).Scan(&version, &ciphertext); err != nil {
		t.Fatal(err)
	}
	if version != 1 || len(ciphertext) == 0 || strings.Contains(string(ciphertext), contosoSeed.ClientSecret) {
		t.Errorf("stored client secret: version %d, %d bytes, plaintext found: %v", version, len(ciphertext), strings.Contains(string(ciphertext), contosoSeed.ClientSecret))
	}

	// Test connection reports Tenant-wide and stores it.
	tested := h.testConnection(avery, "contoso", contosoSeed.TenantID)
	if !tested.Ok || tested.Problem != nil || tested.WriteMode == nil || *tested.WriteMode != "tenant_wide" ||
		!slices.Equal(tested.GrantedPermissions, []string{"Application.ReadWrite.All"}) {
		t.Errorf("test = %+v", tested)
	}
	got := h.entraTenant(avery, "contoso", contosoSeed.TenantID)
	if got.WriteMode.Mode == nil || *got.WriteMode.Mode != "tenant_wide" || got.WriteMode.CheckedAt == nil {
		t.Errorf("write mode after the test = %+v", got.WriteMode)
	}

	// Rename and allow sign-in; a new client ID needs its client secret.
	res = h.call(avery, http.MethodPatch, base+"/"+contosoSeed.TenantID.String(),
		api.UpdateEntraTenantRequest{DisplayName: new("Contoso prod"), UsersMaySignIn: new(true)})
	wantStatus(t, res, http.StatusOK)
	if u := decode[api.EntraTenant](t, res); u.DisplayName != "Contoso prod" || !u.UsersMaySignIn || u.WriteMode.Mode == nil {
		t.Errorf("updated = %+v", u)
	}
	wantError(t, h.call(avery, http.MethodPatch, base+"/"+contosoSeed.TenantID.String(),
		api.UpdateEntraTenantRequest{ClientId: new(uuid.New())}), http.StatusBadRequest, "client_secret_required")

	// A new client secret replaces the connection: the write mode is
	// checked again.
	res = h.call(avery, http.MethodPatch, base+"/"+contosoSeed.TenantID.String(),
		api.UpdateEntraTenantRequest{ClientSecret: new(contosoSeed.ClientSecret)})
	wantStatus(t, res, http.StatusOK)
	if u := decode[api.EntraTenant](t, res); u.WriteMode.Mode != nil || !u.Connection.ClientSecretSetAt.After(created.Connection.ClientSecretSetAt) {
		t.Errorf("after a new client secret: %+v", u)
	}

	// Removing it needs its display name, typed exactly.
	wantError(t, h.call(avery, http.MethodDelete, base+"/"+contosoSeed.TenantID.String()+"?confirm=contoso+prod", nil),
		http.StatusBadRequest, "confirmation_mismatch")
	h.sync(contosoSeed.TenantID)
	if n := h.count(`SELECT count(*) FROM app_registrations WHERE entra_tenant_id = $1`, contosoSeed.TenantID); n == 0 {
		t.Fatal("nothing synced")
	}
	wantStatus(t, h.call(avery, http.MethodDelete, base+"/"+contosoSeed.TenantID.String()+"?confirm="+url.QueryEscape("Contoso prod"), nil),
		http.StatusNoContent)
	wantError(t, h.get(avery.Client, base+"/"+contosoSeed.TenantID.String()), http.StatusNotFound, "not_found")
	if n := h.count(`SELECT count(*) FROM app_registrations WHERE entra_tenant_id = $1`, contosoSeed.TenantID); n != 0 {
		t.Errorf("%d mirrored app registrations survived removing the Entra tenant", n)
	}
	// Syncing a removed Entra tenant does nothing.
	h.sync(contosoSeed.TenantID)

	want := []string{"organization.created", "entra_tenant.registered", "entra_tenant.updated", "entra_tenant.updated", "entra_tenant.removed"}
	if got := h.auditActions(org.Id); !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
	var details string
	if err := h.pool.QueryRow(t.Context(), `SELECT string_agg(details::text, ' ') FROM audit_entries`).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(details, contosoSeed.ClientSecret) {
		t.Error("the audit log holds the client secret")
	}
}

func TestEntraTenantValidation(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	base := "/api/v1/orgs/contoso/entra-tenants"
	for name, tc := range map[string]struct {
		body api.RegisterEntraTenantRequest
		code string
	}{
		"blank name":   {api.RegisterEntraTenantRequest{TenantId: uuid.New(), DisplayName: "   ", ClientId: uuid.New(), ClientSecret: new("x")}, "invalid_display_name"},
		"nil tenant":   {api.RegisterEntraTenantRequest{TenantId: uuid.Nil, DisplayName: "A", ClientId: uuid.New(), ClientSecret: new("x")}, "invalid_tenant_id"},
		"nil client":   {api.RegisterEntraTenantRequest{TenantId: uuid.New(), DisplayName: "A", ClientId: uuid.Nil, ClientSecret: new("x")}, "invalid_client_id"},
		"blank secret": {api.RegisterEntraTenantRequest{TenantId: uuid.New(), DisplayName: "A", ClientId: uuid.New(), ClientSecret: new("  ")}, "invalid_client_secret"},
		// Left out, it's refused before the handler sees it.
		"missing secret": {api.RegisterEntraTenantRequest{TenantId: uuid.New(), DisplayName: "A", ClientId: uuid.New()}, "bad_request"},
	} {
		t.Run(name, func(t *testing.T) {
			wantError(t, h.call(avery, http.MethodPost, base, tc.body), http.StatusBadRequest, tc.code)
		})
	}
	wantStatus(t, h.get(avery.Client, "/api/v1/orgs/contoso/app-registrations?cursor=bm90LWpzb24"), http.StatusBadRequest)
}

func TestEntraTenantBelongsToOneOrganization(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.createOrg(avery, "Fabrikam", "fabrikam")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")

	// Even with a working connection, another Organization can't have it,
	// and isn't told that one does.
	res := h.call(avery, http.MethodPost, "/api/v1/orgs/fabrikam/entra-tenants", register(contosoSeed, "Contoso again"))
	wantError(t, res, http.StatusConflict, "entra_tenant_unavailable")
	if msg := decode[api.Error](t, res).Message; strings.Contains(msg, "Organization") || strings.Contains(msg, "registered") {
		t.Errorf("the refusal reveals another Organization has the tenant: %q", msg)
	}
	// The Organization that has it is told plainly.
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/entra-tenants", register(contosoSeed, "Contoso again")),
		http.StatusConflict, "entra_tenant_registered")
}

// Registering an Entra tenant needs a connection that gets a token there:
// its public tenant ID alone can't claim it, and opening sign-in to its
// users takes a credential in it.
func TestRegisteringNeedsAWorkingConnection(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.createOrg(avery, "Fabrikam", "fabrikam")
	base := "/api/v1/orgs/contoso/entra-tenants"
	for _, tc := range []struct {
		name string
		req  api.RegisterEntraTenantRequest
	}{
		{"wrong secret", api.RegisterEntraTenantRequest{TenantId: contosoSeed.TenantID, DisplayName: "A", ClientId: contosoSeed.ClientID, ClientSecret: new("wrong")}},
		{"another tenant's connection", api.RegisterEntraTenantRequest{TenantId: contosoSeed.TenantID, DisplayName: "B", ClientId: fabrikamSeed.ClientID, ClientSecret: new(fabrikamSeed.ClientSecret)}},
		{"wrong client ID", api.RegisterEntraTenantRequest{TenantId: fabrikamSeed.TenantID, DisplayName: "C", ClientId: uuid.New(), ClientSecret: new("x")}},
		{"unknown tenant", api.RegisterEntraTenantRequest{TenantId: uuid.New(), DisplayName: "D", ClientId: uuid.New(), ClientSecret: new("x")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.req.UsersMaySignIn = new(true)
			res := h.call(avery, http.MethodPost, base, tc.req)
			wantError(t, res, http.StatusBadRequest, "connection_failed")
		})
	}
	if n := h.count(`SELECT count(*) FROM entra_tenants`); n != 0 {
		t.Fatalf("%d Entra tenants registered without a working connection", n)
	}
	// So nobody from them can sign in.
	wantSignInError(t, h, h.signIn(newBrowser(t, h.srv), "member"), signin.ReasonTenantNotRegistered)

	// Without a working connection, a tenant another Organization has looks
	// the same as one nobody has.
	h.registerFakeTenant(avery, "fabrikam", contosoSeed, "Contoso")
	wantError(t, h.call(avery, http.MethodPost, base, api.RegisterEntraTenantRequest{
		TenantId: contosoSeed.TenantID, DisplayName: "A", ClientId: contosoSeed.ClientID, ClientSecret: new("wrong"),
	}), http.StatusBadRequest, "connection_failed")

	// Changing the connection is checked the same way, and a refused one
	// leaves the stored one alone.
	one := "/api/v1/orgs/fabrikam/entra-tenants/" + contosoSeed.TenantID.String()
	before := h.entraTenant(avery, "fabrikam", contosoSeed.TenantID)
	wantError(t, h.call(avery, http.MethodPatch, one, api.UpdateEntraTenantRequest{ClientSecret: new("wrong")}),
		http.StatusBadRequest, "connection_failed")
	wantError(t, h.call(avery, http.MethodPatch, one, api.UpdateEntraTenantRequest{ClientId: new(fabrikamSeed.ClientID), ClientSecret: new(fabrikamSeed.ClientSecret)}),
		http.StatusBadRequest, "connection_failed")
	if after := h.entraTenant(avery, "fabrikam", contosoSeed.TenantID); !after.Connection.ClientSecretSetAt.Equal(before.Connection.ClientSecretSetAt) {
		t.Error("a refused connection replaced the stored one")
	}
	// Renaming or opening sign-in needs no new check.
	wantStatus(t, h.call(avery, http.MethodPatch, one, api.UpdateEntraTenantRequest{DisplayName: new("Renamed"), UsersMaySignIn: new(true)}), http.StatusOK)
}

// A token alone isn't proof of control: a multi-tenant app from anywhere
// gets one once a user consents to it. Registering also needs an
// admin-granted Graph role that reads app registrations, and an app
// registration homed in the tenant.
func TestRegisteringNeedsTenantControl(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	base := "/api/v1/orgs/contoso/entra-tenants"
	tailspin := azure.FakeTenants[2]

	// Signed in, but no tenant admin granted a Graph application role.
	h.graph.SetWriteMode(tailspin.TenantID, azure.WriteModeInsufficient)
	res := h.call(avery, http.MethodPost, base, register(tailspin, "Tailspin"))
	wantError(t, res, http.StatusBadRequest, "connection_not_consented")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "admin consent") {
		t.Errorf("message = %q, want it to say what to grant", msg)
	}

	// A multi-tenant app registration homed in another tenant, with a role
	// granted here.
	h.graph.SetAppOwnerTenant(contosoSeed.TenantID, uuid.New())
	res = h.call(avery, http.MethodPost, base, register(contosoSeed, "Contoso"))
	wantError(t, res, http.StatusBadRequest, "connection_not_in_tenant")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "single-tenant app registration in this tenant") {
		t.Errorf("message = %q, want it to say what to do", msg)
	}
	if n := h.count(`SELECT count(*) FROM entra_tenants`); n != 0 {
		t.Fatalf("%d Entra tenants registered without proof of control", n)
	}

	// The same checks apply when the connection changes.
	h.graph.SetAppOwnerTenant(contosoSeed.TenantID, contosoSeed.TenantID)
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	one := base + "/" + contosoSeed.TenantID.String()
	h.graph.SetAppOwnerTenant(contosoSeed.TenantID, uuid.New())
	wantError(t, h.call(avery, http.MethodPatch, one, api.UpdateEntraTenantRequest{ClientSecret: new(contosoSeed.ClientSecret)}),
		http.StatusBadRequest, "connection_not_in_tenant")
	h.graph.SetAppOwnerTenant(contosoSeed.TenantID, contosoSeed.TenantID)
	h.graph.SetWriteMode(contosoSeed.TenantID, azure.WriteModeInsufficient)
	wantError(t, h.call(avery, http.MethodPatch, one, api.UpdateEntraTenantRequest{ClientSecret: new(contosoSeed.ClientSecret)}),
		http.StatusBadRequest, "connection_not_consented")
}

func TestTestConnectionIsRateLimited(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.registerFakeTenant(avery, "contoso", fabrikamSeed, "Fabrikam")
	now := time.Now()
	h.entra.Now = func() time.Time { return now }

	path := "/api/v1/orgs/contoso/entra-tenants/" + contosoSeed.TenantID.String() + "/test"
	h.testConnection(avery, "contoso", contosoSeed.TenantID)
	wantError(t, h.call(avery, http.MethodPost, path, nil), http.StatusTooManyRequests, "rate_limited")
	// Per Entra tenant.
	h.testConnection(avery, "contoso", fabrikamSeed.TenantID)
	now = now.Add(entra.TestInterval)
	h.testConnection(avery, "contoso", contosoSeed.TenantID)
}

func TestOnlyAdminsManageEntraTenants(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.sync(contosoSeed.TenantID)
	blake := h.join(avery, "contoso", "member")

	base := "/api/v1/orgs/contoso/entra-tenants"
	one := base + "/" + contosoSeed.TenantID.String()
	wantStatus(t, h.get(blake.Client, base), http.StatusOK)
	wantStatus(t, h.get(blake.Client, one), http.StatusOK)
	if apps := h.appRegistrations(blake, "contoso", ""); len(apps) == 0 {
		t.Error("a member sees no app registrations")
	}
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, base, register(fabrikamSeed, "Fabrikam")},
		{http.MethodPatch, one, api.UpdateEntraTenantRequest{DisplayName: new("Mine")}},
		{http.MethodDelete, one + "?confirm=Contoso", nil},
		{http.MethodPost, one + "/test", nil},
	} {
		wantError(t, h.call(blake, r.method, r.path, r.body), http.StatusForbidden, "organization_admin_required")
	}
	if n := h.count(`SELECT count(*) FROM entra_tenants WHERE display_name = 'Contoso'`); n != 1 {
		t.Error("a member changed the Entra tenant")
	}
}

func TestConnectionTestReportsProblems(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")

	// The client secret was rotated outside Lookout after registering.
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.graph.SetClientSecret(contosoSeed.TenantID, "rotated elsewhere")
	got := h.testConnection(avery, "contoso", contosoSeed.TenantID)
	if got.Ok || got.Problem == nil || *got.Problem != "invalid_secret" || got.Message == "" {
		t.Errorf("test with a stale client secret = %+v", got)
	}

	// Registering already says why a connection is refused.
	res := h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/entra-tenants", api.RegisterEntraTenantRequest{
		TenantId: uuid.New(), DisplayName: "C", ClientId: uuid.New(), ClientSecret: new("x"),
	})
	wantError(t, res, http.StatusBadRequest, "connection_failed")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, azure.ProblemTenantNotFound.Advice()) {
		t.Errorf("message = %q, want the tenant-not-found advice", msg)
	}

	// Signed in, but the permissions Lookout needs were taken away after
	// registering.
	tailspin := azure.FakeTenants[2]
	h.registerFakeTenant(avery, "contoso", tailspin, "Tailspin")
	h.graph.SetWriteMode(tailspin.TenantID, azure.WriteModeInsufficient)
	got = h.testConnection(avery, "contoso", tailspin.TenantID)
	if got.Ok || got.Problem == nil || *got.Problem != "consent_missing" || !strings.Contains(got.Message, "Application.ReadWrite.All") {
		t.Errorf("test without consent = %+v", got)
	}
	if w := h.entraTenant(avery, "contoso", tailspin.TenantID).WriteMode.Mode; w == nil || *w != "insufficient" {
		t.Errorf("write mode = %v, want insufficient", w)
	}
}

// Acceptance: write mode is detected correctly for both permission sets,
// and re-checked during sync.
func TestWriteModeDetected(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	clock := h.useSyncClock()
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	tailspin := azure.FakeTenants[2]
	for _, tc := range []struct {
		seed    azure.FakeTenantSeed
		want    string
		granted []string
	}{
		{contosoSeed, "tenant_wide", []string{"Application.ReadWrite.All"}},
		{fabrikamSeed, "owned_only", []string{"Application.Read.All", "Application.ReadWrite.OwnedBy"}},
		{tailspin, "read_only", []string{"Application.Read.All"}},
	} {
		h.registerFakeTenant(avery, "contoso", tc.seed, tc.seed.DisplayName)
		if got := h.testConnection(avery, "contoso", tc.seed.TenantID); !got.Ok || *got.WriteMode != api.WriteMode(tc.want) {
			t.Errorf("%s: test = %+v, want %s", tc.seed.DisplayName, got, tc.want)
		}
		h.exec(`UPDATE entra_tenants SET write_mode = NULL, write_mode_checked_at = NULL WHERE tenant_id = $1`, tc.seed.TenantID)
		h.sync(tc.seed.TenantID)
		w := h.entraTenant(avery, "contoso", tc.seed.TenantID).WriteMode
		if w.Mode == nil || string(*w.Mode) != tc.want || !slices.Equal(w.GrantedPermissions, tc.granted) {
			t.Errorf("%s: after sync, write mode = %+v, want %s %v", tc.seed.DisplayName, w, tc.want, tc.granted)
		}
	}

	// In Owned-only mode, each app registration says whether Lookout owns
	// it, and the connection's own app registration is flagged.
	apps := h.appRegistrations(avery, "contoso", "entraTenantId="+fabrikamSeed.TenantID.String())
	if a := findApp(apps, "Fabrikam Orders"); a == nil || !a.LookoutIsOwner || a.IsEntraConnection {
		t.Errorf("Fabrikam Orders = %+v, want owned by Lookout", a)
	}
	if a := findApp(apps, "Fabrikam Website"); a == nil || a.LookoutIsOwner {
		t.Errorf("Fabrikam Website = %+v, want not owned by Lookout", a)
	}
	if a := findApp(apps, azure.FakeConnectionAppName); a == nil || !a.IsEntraConnection || !a.LookoutIsOwner {
		t.Errorf("the connection's app registration = %+v, want flagged", a)
	}

	// A permission change shows up at the next check during sync.
	h.graph.SetWriteMode(fabrikamSeed.TenantID, azure.WriteModeTenantWide)
	clock.Set(clock.Now().Add(entra.WriteModeRecheck + time.Minute))
	h.sync(fabrikamSeed.TenantID)
	if w := h.entraTenant(avery, "contoso", fabrikamSeed.TenantID).WriteMode.Mode; w == nil || *w != "tenant_wide" {
		t.Errorf("after granting Application.ReadWrite.All, write mode = %v", w)
	}
	// Losing Application.Read.All stops the sync, and says why.
	h.graph.SetWriteMode(fabrikamSeed.TenantID, azure.WriteModeInsufficient)
	clock.Set(clock.Now().Add(entra.WriteModeRecheck + time.Minute))
	if _, err := h.syncer.Sync(t.Context(), fabrikamSeed.TenantID); azure.ProblemOf(err) != azure.ProblemConsentMissing {
		t.Errorf("sync without consent: err = %v", err)
	}
	got := h.entraTenant(avery, "contoso", fabrikamSeed.TenantID)
	if got.WriteMode.Mode == nil || *got.WriteMode.Mode != "insufficient" || got.Sync.LastError == nil ||
		!strings.Contains(*got.Sync.LastError, "Application.Read.All") {
		t.Errorf("after losing consent: %+v", got)
	}
}

// An Entra tenant says since when its syncs have been failing, as the
// Overview counts them: not after one that failed, and only once the worker
// has recorded them as failing (docs/setup/entra-connection.md).
func TestEntraTenantSaysSinceWhenItsSyncsFail(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	clock := h.useSyncClock()
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID
	h.sync(tid)
	if got := h.entraTenant(avery, "contoso", tid); got.Sync.FailingSince != nil {
		t.Errorf("after a sync that passed: failingSince = %v, want none", got.Sync.FailingSince)
	}

	// One failed sync isn't failing.
	h.graph.SetWriteMode(tid, azure.WriteModeInsufficient)
	clock.Set(clock.Now().Add(entra.WriteModeRecheck + time.Minute))
	if _, err := h.syncer.Sync(t.Context(), tid); err == nil {
		t.Fatal("sync without consent passed")
	}
	if got := h.entraTenant(avery, "contoso", tid); got.Sync.LastError == nil || got.Sync.FailingSince != nil {
		t.Errorf("after one failed sync: lastError = %v, failingSince = %v; want an error and not failing",
			got.Sync.LastError, got.Sync.FailingSince)
	}

	// Once the worker records its syncs as failing, the page and the list say since when.
	since := time.Date(2026, 11, 24, 21, 40, 0, 0, time.UTC)
	if _, err := h.pool.Exec(t.Context(), `UPDATE entra_tenants SET sync_failing_since = $1 WHERE tenant_id = $2`, since, tid); err != nil {
		t.Fatal(err)
	}
	if got := h.entraTenant(avery, "contoso", tid); got.Sync.FailingSince == nil || !got.Sync.FailingSince.Equal(since) {
		t.Errorf("failing: failingSince = %v, want %v", got.Sync.FailingSince, since)
	}
	res := h.get(avery.Client, "/api/v1/orgs/contoso/entra-tenants")
	wantStatus(t, res, http.StatusOK)
	list := decode[api.EntraTenantList](t, res)
	if len(list.EntraTenants) != 1 || list.EntraTenants[0].Sync.FailingSince == nil ||
		!list.EntraTenants[0].Sync.FailingSince.Equal(since) {
		t.Errorf("list = %+v, want failingSince %v", list.EntraTenants, since)
	}
}

// Acceptance: against the fake, an app registration added between sync
// cycles appears within one cycle, and a deleted one is detected.
func TestSyncMirrorsEntraTenant(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	clock := h.useSyncClock()
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	tid := contosoSeed.TenantID

	first := h.sync(tid)
	if first.Kind != entra.KindFull {
		t.Errorf("first sync was %s, want full", first.Kind)
	}
	apps := h.appRegistrations(avery, "contoso", "")
	if len(apps) != len(h.graph.Applications(tid)) {
		t.Fatalf("mirrored %d app registrations, want %d", len(apps), len(h.graph.Applications(tid)))
	}
	payroll := findApp(apps, "Contoso Payroll API")
	if payroll == nil || len(payroll.ClientSecrets) != 2 || len(payroll.Certificates) != 0 ||
		len(payroll.OwnerObjectIds) != 1 || payroll.DeletedInEntraAt != nil || payroll.IsEntraConnection {
		t.Fatalf("Contoso Payroll API = %+v", payroll)
	}
	s := payroll.ClientSecrets[0]
	if s.DisplayName == nil || s.Hint == nil || s.StartAt == nil || s.EndAt == nil {
		t.Errorf("client secret = %+v", s)
	}
	if hr := findApp(apps, "Contoso HR Portal"); hr == nil || len(hr.Certificates) != 1 || hr.Certificates[0].EndAt == nil {
		t.Errorf("Contoso HR Portal = %+v, want its certificate", hr)
	}
	if conn := findApp(apps, azure.FakeConnectionAppName); conn == nil || !conn.IsEntraConnection {
		t.Errorf("connection app registration = %+v, want flagged", conn)
	}
	tenant := h.entraTenant(avery, "contoso", tid)
	if tenant.Sync.LastSucceededAt == nil || tenant.Sync.LastFullSyncAt == nil || tenant.Sync.LagSeconds == nil ||
		tenant.Sync.LastError != nil || tenant.Sync.InProgress || tenant.AppRegistrationCount != len(apps) {
		t.Errorf("sync status = %+v, count %d", tenant.Sync, tenant.AppRegistrationCount)
	}
	if p := tenant.PasswordLifetime; p.Status != "set" || p.Days == nil || *p.Days != 365 || p.MaxLifetime == nil || *p.MaxLifetime != "P365D" {
		t.Errorf("password lifetime = %+v", p)
	}

	// Changes between cycles arrive in the next delta sync.
	added := h.graph.AddApplication(tid, azure.FakeApp{
		DisplayName: "Contoso New Service", Owners: []uuid.UUID{uuid.New()},
		ClientSecrets: []azure.FakeCredential{{DisplayName: "new", Lifetime: 30 * 24 * time.Hour}},
	})
	h.graph.RemoveApplication(tid, payroll.ObjectId)
	hr := findApp(apps, "Contoso HR Portal")
	newSecret := h.graph.AddClientSecret(tid, hr.ObjectId, azure.FakeCredential{DisplayName: "rotated", Lifetime: 90 * 24 * time.Hour})
	h.graph.RemoveClientSecret(tid, hr.ObjectId, hr.ClientSecrets[0].KeyId)
	owner := uuid.New()
	h.graph.SetOwners(tid, hr.ObjectId, []uuid.UUID{owner})

	if res := h.sync(tid); res.Kind != entra.KindDelta || res.Upserted != 2 || res.Deleted != 1 {
		t.Errorf("delta sync = %+v, want 2 upserted and 1 deleted", res)
	}
	apps = h.appRegistrations(avery, "contoso", "")
	if a := findApp(apps, "Contoso New Service"); a == nil || len(a.ClientSecrets) != 1 || a.ObjectId != added.ObjectID {
		t.Errorf("added app registration = %+v", a)
	}
	if a := findApp(apps, "Contoso Payroll API"); a == nil || a.DeletedInEntraAt == nil {
		t.Errorf("deleted app registration = %+v, want deletedInEntraAt", a)
	}
	got := findApp(apps, "Contoso HR Portal")
	if got == nil || len(got.ClientSecrets) != 1 || got.ClientSecrets[0].KeyId != newSecret.KeyID ||
		!slices.Equal(got.OwnerObjectIds, []uuid.UUID{owner}) {
		t.Errorf("HR Portal after changes = %+v", got)
	}
	if n := h.entraTenant(avery, "contoso", tid).AppRegistrationCount; n != len(apps)-1 {
		t.Errorf("appRegistrationCount = %d, want %d: deleted ones don't count", n, len(apps)-1)
	}

	// Delta queries don't report owner changes, so a delta sync reads every
	// app registration's owners only every OwnersRefreshInterval.
	export := findApp(apps, "Contoso Data Export")
	ownersOf := func(name string) []uuid.UUID {
		t.Helper()
		a := findApp(h.appRegistrations(avery, "contoso", ""), name)
		if a == nil {
			t.Fatalf("no %s", name)
		}
		return a.OwnerObjectIds
	}
	ownerA, ownerB := uuid.New(), uuid.New()
	h.graph.SetOwners(tid, export.ObjectId, []uuid.UUID{ownerA})
	if res := h.sync(tid); res.Kind != entra.KindDelta || res.Upserted != 0 || res.OwnersChanged != 0 {
		t.Errorf("delta sync within the owners refresh interval = %+v, want no owner changes", res)
	}
	if got := ownersOf("Contoso Data Export"); slices.Contains(got, ownerA) {
		t.Errorf("a delta sync read all owners within the refresh interval: %v", got)
	}

	// RefreshAppOwners reads one app registration's owners at once, as a
	// refresh or a claim does.
	m := h.membership("contoso", avery)
	if got, err := h.entra.RefreshAppOwners(t.Context(), m, tid, export.ObjectId); err != nil || !slices.Equal(got, []uuid.UUID{ownerA}) {
		t.Errorf("RefreshAppOwners = %v, %v", got, err)
	}
	if got := ownersOf("Contoso Data Export"); !slices.Equal(got, []uuid.UUID{ownerA}) {
		t.Errorf("after RefreshAppOwners, owners = %v", got)
	}

	// Once the interval has passed, a delta sync reads them all.
	h.graph.SetOwners(tid, export.ObjectId, []uuid.UUID{ownerB})
	clock.Set(clock.Now().Add(entra.OwnersRefreshInterval + time.Minute))
	if res := h.sync(tid); res.OwnersChanged != 1 {
		t.Errorf("sync after the owners refresh interval = %+v, want 1 owner change", res)
	}
	if got := ownersOf("Contoso Data Export"); !slices.Equal(got, []uuid.UUID{ownerB}) {
		t.Errorf("after the owners refresh, owners = %v", got)
	}

	// Restored within 30 days, it's back.
	h.graph.RestoreApplication(tid, payroll.ObjectId)
	h.sync(tid)
	if a := findApp(h.appRegistrations(avery, "contoso", ""), "Contoso Payroll API"); a == nil || a.DeletedInEntraAt != nil {
		t.Errorf("restored app registration = %+v", a)
	}

	// An expired delta link falls back to a full sync, which also finds
	// deletions the delta never reported.
	h.exec(`UPDATE app_registrations SET deleted_in_entra_at = NULL WHERE object_id = $1`, payroll.ObjectId)
	h.graph.RemoveApplication(tid, payroll.ObjectId)
	h.graph.ExpireDeltaLinks(tid)
	if res := h.sync(tid); res.Kind != entra.KindFull || res.Deleted != 1 {
		t.Errorf("after the delta link expired: %+v, want a full sync that deletes 1", res)
	}

	// The nightly full sync.
	h.exec(`UPDATE entra_tenants SET last_full_sync_at = $2 WHERE tenant_id = $1`, tid, clock.Now().Add(-2*day))
	if res := h.sync(tid); res.Kind != entra.KindFull {
		t.Errorf("a day after the last full sync, sync was %s", res.Kind)
	}

	// A failure is recorded on the Entra tenant, with what to do.
	h.graph.SetClientSecret(tid, "rotated elsewhere")
	if _, err := h.syncer.Sync(t.Context(), tid); azure.ProblemOf(err) != azure.ProblemInvalidSecret {
		t.Errorf("sync with a stale client secret: err = %v", err)
	}
	failed := h.entraTenant(avery, "contoso", tid)
	if failed.Sync.LastError == nil || !strings.Contains(*failed.Sync.LastError, "client secret") ||
		failed.Sync.LastErrorAt == nil || failed.Sync.LastSucceededAt == nil {
		t.Errorf("after a failed sync: %+v", failed.Sync)
	}
}

func TestSyncSchedule(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")

	due := func() []uuid.UUID {
		ids, err := h.syncer.DueTenants(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if got := due(); !slices.Equal(got, []uuid.UUID{contosoSeed.TenantID}) {
		t.Fatalf("due before the first sync = %v", got)
	}
	h.sync(contosoSeed.TenantID)
	if got := due(); len(got) != 0 {
		t.Errorf("due right after a sync = %v", got)
	}
	// The Organization's interval, 60 seconds by default, decides.
	h.exec(`UPDATE entra_tenants SET last_sync_finished_at = now() - interval '61 seconds'`)
	if got := due(); len(got) != 1 {
		t.Errorf("due 61s after a sync = %v", got)
	}
	h.exec(`UPDATE organizations SET sync_interval_seconds = 120 WHERE id = $1`, org.Id)
	if got := due(); len(got) != 0 {
		t.Errorf("due 61s after a sync with a 120s interval = %v", got)
	}
	// 30 seconds is the platform minimum.
	if _, err := h.pool.Exec(t.Context(), `UPDATE organizations SET sync_interval_seconds = 29 WHERE id = $1`, org.Id); err == nil {
		t.Error("a 29-second sync interval was accepted")
	}

	if got := entra.LastNightly(time.Date(2026, 3, 4, 1, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 3, 3, entra.NightlyFullSyncHour, 0, 0, 0, time.UTC)) {
		t.Errorf("LastNightly before the hour = %v", got)
	}
	if got := entra.LastNightly(time.Date(2026, 3, 4, 5, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 3, 4, entra.NightlyFullSyncHour, 0, 0, 0, time.UTC)) {
		t.Errorf("LastNightly after the hour = %v", got)
	}
}

func TestAppRegistrationPages(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.registerFakeTenant(avery, "contoso", fabrikamSeed, "Fabrikam")
	h.sync(contosoSeed.TenantID)
	h.sync(fabrikamSeed.TenantID)

	all := h.appRegistrations(avery, "contoso", "")
	paged := h.appRegistrations(avery, "contoso", "limit=2")
	if len(all) != len(paged) || len(all) < 5 {
		t.Fatalf("%d app registrations in one page, %d in pages of 2", len(all), len(paged))
	}
	for i := range all {
		if all[i].Id != paged[i].Id {
			t.Fatalf("page order differs at %d", i)
		}
		if i > 0 && strings.ToLower(all[i-1].DisplayName) > strings.ToLower(all[i].DisplayName) {
			t.Errorf("not by display name: %q before %q", all[i-1].DisplayName, all[i].DisplayName)
		}
	}
	fabrikam := h.appRegistrations(avery, "contoso", "entraTenantId="+fabrikamSeed.TenantID.String())
	if len(fabrikam) != len(h.graph.Applications(fabrikamSeed.TenantID)) {
		t.Errorf("filtered to Fabrikam: %d", len(fabrikam))
	}
	for _, a := range fabrikam {
		if a.EntraTenantId != fabrikamSeed.TenantID {
			t.Errorf("filter let through %s", a.DisplayName)
		}
	}
}

// The sign-in gate admits people whose home Entra tenant is registered with
// "users may sign in".
func TestSignInGateAdmitsRegisteredEntraTenants(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	wantSignInError(t, h, h.signIn(newBrowser(t, h.srv), "member"), signin.ReasonTenantNotRegistered)

	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	wantSignInError(t, h, h.signIn(newBrowser(t, h.srv), "member"), signin.ReasonTenantNotRegistered)

	wantStatus(t, h.call(avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+contosoSeed.TenantID.String(),
		api.UpdateEntraTenantRequest{UsersMaySignIn: new(true)}), http.StatusOK)
	blake := h.signedIn("member")
	if me := h.meOf(blake); len(me.Organizations) != 0 {
		t.Errorf("signing in joined Blake to %v: membership still needs an Invitation", me.Organizations)
	}
	// Other tenants still need an Invitation.
	wantSignInError(t, h, h.signIn(newBrowser(t, h.srv), "invitee"), signin.ReasonTenantNotRegistered)
}
