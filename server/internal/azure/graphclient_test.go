package azure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"golang.org/x/oauth2"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

var (
	testTenant = uuid.MustParse("11111111-aaaa-4aaa-8aaa-111111111111")
	testClient = uuid.MustParse("22222222-bbbb-4bbb-8bbb-222222222222")
	graphSPID  = uuid.MustParse("33333333-cccc-4ccc-8ccc-333333333333")
	ownSPID    = uuid.MustParse("44444444-dddd-4ddd-8ddd-444444444444")
	roleRead   = uuid.MustParse("9a5d68dd-52b0-4cc2-bd40-abcf44ac3a30")
	roleRWAll  = uuid.MustParse("1bfefb4e-e0b5-418b-a88f-73c46d2cc8e9")
	roleRWMine = uuid.MustParse("18a4783c-866b-4cc7-a460-3d5e5662c884")
	roleOther  = uuid.MustParse("55555555-eeee-4eee-8eee-555555555555")
)

// fakeMicrosoft serves Entra's token endpoint and the parts of Microsoft
// Graph the client uses. Each test sets the Graph routes it needs.
type fakeMicrosoft struct {
	t      *testing.T
	srv    *httptest.Server
	mu     sync.Mutex
	routes map[string]func(w http.ResponseWriter, r *http.Request)
	// tokenError, if set, is the token endpoint's error response, with
	// tokenStatus, or else 400.
	tokenError  string
	tokenStatus int
	tokens      int
	graphCalls  []string
}

func newFakeMicrosoft(t *testing.T) *fakeMicrosoft {
	f := &fakeMicrosoft{t: t, routes: map[string]func(http.ResponseWriter, *http.Request){}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMicrosoft) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/"+testTenant.String()+"/oauth2/v2.0/token" {
		if err := r.ParseForm(); err != nil {
			f.t.Error(err)
		}
		if got := r.PostForm.Get("scope"); got != "http://"+r.Host+"/.default" {
			f.t.Errorf("token scope = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		if f.tokenError != "" {
			status := f.tokenStatus
			if status == 0 {
				status = http.StatusBadRequest
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(f.tokenError))
			return
		}
		f.tokens++
		_, _ = fmt.Fprintf(w, `{"access_token":"token-%d","token_type":"Bearer","expires_in":3600}`, f.tokens)
		return
	}
	if r.Header.Get("Authorization") == "" {
		f.t.Errorf("%s without a token", r.URL)
	}
	key := strings.TrimPrefix(r.URL.Path, "/v1.0")
	if r.URL.RawQuery != "" {
		q, _ := url.QueryUnescape(r.URL.RawQuery)
		key += "?" + q
	}
	f.graphCalls = append(f.graphCalls, key)
	h, ok := f.routes[key]
	if !ok {
		f.t.Errorf("unexpected Graph request %s", key)
		w.WriteHeader(http.StatusNotFound)
		return
	}
	h(w, r)
}

func (f *fakeMicrosoft) route(key string, h func(w http.ResponseWriter, r *http.Request)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[key] = h
}

func (f *fakeMicrosoft) json(key string, status int, body string) {
	f.route(key, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(strings.ReplaceAll(body, "{base}", f.srv.URL+"/v1.0")))
	})
}

func (f *fakeMicrosoft) client(t *testing.T, opts GraphOptions) (TenantGraph, *[]time.Duration) {
	var slept []time.Duration
	opts.AuthorityURL = f.srv.URL
	opts.GraphURL = f.srv.URL + "/v1.0"
	opts.sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}
	g := NewGraphClient(opts)
	return g.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: logging.Secret("s3cret")}), &slept
}

func TestTokenErrorsBecomeConnectionProblems(t *testing.T) {
	for code, want := range map[string]ConnectionProblem{
		"7000215": ProblemInvalidSecret,
		"7000222": ProblemSecretExpired,
		"90002":   ProblemTenantNotFound,
		"900023":  ProblemTenantNotFound,
		"90072":   ProblemTenantNotFound,
		"700016":  ProblemAppNotFound,
		"65001":   ProblemConsentMissing,
		"500011":  ProblemConsentMissing,
		"7000112": ProblemConsentMissing,
		"9999999": ProblemFailed,
	} {
		t.Run(code, func(t *testing.T) {
			f := newFakeMicrosoft(t)
			f.tokenError = `{"error":"invalid_client","error_description":"AADSTS` + code + `: something about tenant ` + testTenant.String() + `.","error_codes":[` + code + `]}`
			tg, _ := f.client(t, GraphOptions{})
			err := tg.CheckToken(t.Context())
			if got := ProblemOf(err); got != want {
				t.Errorf("problem = %q, want %q (%v)", got, want, err)
			}
			if strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), testTenant.String()) {
				t.Errorf("the error leaks the secret or the tenant ID: %v", err)
			}
		})
	}

	t.Run("unreachable", func(t *testing.T) {
		g := NewGraphClient(GraphOptions{AuthorityURL: "http://127.0.0.1:1", GraphURL: "http://127.0.0.1:1/v1.0"})
		err := g.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: "x"}).CheckToken(t.Context())
		if ProblemOf(err) != ProblemUnreachable {
			t.Errorf("problem = %q, want unreachable (%v)", ProblemOf(err), err)
		}
	})
}

func TestTokensAreCachedPerConnection(t *testing.T) {
	f := newFakeMicrosoft(t)
	f.json("/policies/defaultAppManagementPolicy", 200, `{"isEnabled":false}`)
	g := NewGraphClient(GraphOptions{AuthorityURL: f.srv.URL, GraphURL: f.srv.URL + "/v1.0"})
	c := Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: "one"}
	for range 3 {
		if _, err := g.Tenant(c).PasswordLifetime(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	c.ClientSecret = "two"
	if _, err := g.Tenant(c).PasswordLifetime(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.tokens != 2 {
		t.Errorf("token requests = %d, want 2: one per connection", f.tokens)
	}
}

// CheckToken proves the connection works now, so it never uses the cached
// token, which it replaces (TestCheckTokenReplacesTheCachedToken), and gives
// up when its context does.
func TestCheckTokenAsksForANewToken(t *testing.T) {
	f := newFakeMicrosoft(t)
	f.json("/policies/defaultAppManagementPolicy", 200, `{"isEnabled":false}`)
	g := NewGraphClient(GraphOptions{AuthorityURL: f.srv.URL, GraphURL: f.srv.URL + "/v1.0"})
	tg := g.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: "one"})
	if _, err := tg.PasswordLifetime(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := tg.CheckToken(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if f.tokens != 3 {
		t.Errorf("token requests = %d, want 3: the cached one, then one per CheckToken", f.tokens)
	}
	// The next call uses the last one.
	if _, err := tg.PasswordLifetime(t.Context()); err != nil || f.tokens != 3 {
		t.Errorf("after CheckToken: %d token requests, want the 3 there were, %v", f.tokens, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := tg.CheckToken(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("CheckToken with a cancelled context: %v", err)
	}
}

func TestAllOwners(t *testing.T) {
	f := newFakeMicrosoft(t)
	small, big, gone := uuid.NewString(), uuid.NewString(), uuid.NewString()
	owner := func(id string) string { return `{"id":"` + id + `"}` }
	many := make([]string, expandedOwnersLimit)
	for i := range many {
		many[i] = owner(uuid.NewString())
	}
	f.json("/applications?$select=id&$expand=owners($select=id)&$top=999", 200,
		`{"value":[{"id":"`+small+`","owners":[`+owner(uuid.NewString())+`]},{"id":"`+big+`","owners":[`+strings.Join(many, ",")+`]}],
		  "@odata.nextLink":"{base}/applications?$skiptoken=2"}`)
	f.json("/applications?$skiptoken=2", 200, `{"value":[{"id":"`+gone+`","owners":[`+strings.Join(many, ",")+`]}]}`)
	// Those with as many owners as $expand returns are read in full.
	all := append(slices.Clone(many), owner(uuid.NewString()))
	f.json("/applications/"+big+"/owners?$select=id&$top=999", 200, `{"value":[`+strings.Join(all, ",")+`]}`)
	f.json("/applications/"+gone+"/owners?$select=id&$top=999", 404, `{"error":{"code":"Request_ResourceNotFound","message":"gone"}}`)

	tg, _ := f.client(t, GraphOptions{})
	got, err := tg.AllOwners(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[uuid.MustParse(small)]) != 1 || len(got[uuid.MustParse(big)]) != expandedOwnersLimit+1 {
		t.Errorf("owners = %d apps, %d and %d owners", len(got), len(got[uuid.MustParse(small)]), len(got[uuid.MustParse(big)]))
	}
}

const appSelect = "?$select=id,appId,displayName,createdDateTime,passwordCredentials,keyCredentials"

func TestApplicationsDeltaPagesAndRemovals(t *testing.T) {
	f := newFakeMicrosoft(t)
	app := func(id, name string) string {
		return `{"id":"` + id + `","appId":"` + uuid.NewString() + `","displayName":"` + name + `","createdDateTime":"2026-01-02T03:04:05Z",
			"passwordCredentials":[{"keyId":"` + uuid.NewString() + `","displayName":"s","hint":"abc","secretText":null,
				"startDateTime":"2026-01-02T03:04:05.123Z","endDateTime":"2027-01-02T03:04:05Z"}],
			"keyCredentials":[{"keyId":"` + uuid.NewString() + `","displayName":"CN=x","endDateTime":"2027-06-01T00:00:00Z"}]}`
	}
	a1, a2, a3 := uuid.NewString(), uuid.NewString(), uuid.NewString()
	f.json("/applications/delta"+appSelect, 200,
		`{"value":[`+app(a1, "One")+`,`+app(a2, "Two")+`],"@odata.nextLink":"{base}/applications/delta?$skiptoken=page2"}`)
	f.json("/applications/delta?$skiptoken=page2", 200,
		`{"value":[`+app(a3, "Three")+`],"@odata.deltaLink":"{base}/applications/delta?$deltatoken=d1"}`)
	f.json("/applications/delta?$deltatoken=d1", 200,
		`{"value":[{"id":"`+a2+`","@removed":{"reason":"changed"}},{"id":"`+a1+`","displayName":"One renamed"}],
		  "@odata.deltaLink":"{base}/applications/delta?$deltatoken=d2"}`)
	f.json("/applications/delta?$deltatoken=old", 410, `{"error":{"code":"syncStateNotFound","message":"gone"}}`)

	tg, _ := f.client(t, GraphOptions{})
	full, err := tg.ApplicationsDelta(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Changed) != 3 || len(full.Removed) != 0 {
		t.Fatalf("full: %d changed, %d removed, want 3 and 0", len(full.Changed), len(full.Removed))
	}
	one := full.Changed[0]
	if one.DisplayName != "One" || len(one.ClientSecrets) != 1 || len(one.Certificates) != 1 || one.CreatedAt == nil {
		t.Errorf("first app = %+v", one)
	}
	if s := one.ClientSecrets[0]; *s.Hint != "abc" || s.Start == nil || s.End == nil || s.End.Year() != 2027 {
		t.Errorf("client secret = %+v", s)
	}
	if full.DeltaLink != f.srv.URL+"/v1.0/applications/delta?$deltatoken=d1" {
		t.Errorf("delta link = %q", full.DeltaLink)
	}

	changes, err := tg.ApplicationsDelta(t.Context(), full.DeltaLink)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes.Removed) != 1 || changes.Removed[0].String() != a2 {
		t.Errorf("removed = %v, want [%s]", changes.Removed, a2)
	}
	if len(changes.Changed) != 1 || changes.Changed[0].DisplayName != "One renamed" {
		t.Errorf("changed = %+v", changes.Changed)
	}

	_, err = tg.ApplicationsDelta(t.Context(), f.srv.URL+"/v1.0/applications/delta?$deltatoken=old")
	if !errors.Is(err, ErrDeltaExpired) {
		t.Errorf("expired delta link: err = %v, want ErrDeltaExpired", err)
	}

	// A link to anywhere else never gets the token.
	_, err = tg.ApplicationsDelta(t.Context(), "https://evil.example/applications/delta?$deltatoken=x")
	if err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Errorf("foreign delta link: err = %v", err)
	}
}

func TestThrottlingWaitsForRetryAfter(t *testing.T) {
	f := newFakeMicrosoft(t)
	calls := 0
	id := uuid.NewString()
	f.route("/applications/"+id+appSelect, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		switch calls {
		case 1:
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "appId": uuid.NewString(), "displayName": "App"})
		}
	})
	reg := prometheus.NewRegistry()
	m, err := NewMetrics(reg)
	if err != nil {
		t.Fatal(err)
	}
	tg, slept := f.client(t, GraphOptions{Metrics: m})
	a, err := tg.Application(t.Context(), uuid.MustParse(id))
	if err != nil {
		t.Fatal(err)
	}
	if a.DisplayName != "App" {
		t.Errorf("app = %+v", a)
	}
	if len(*slept) != 2 || (*slept)[0] != 7*time.Second || (*slept)[1] != 2*time.Second {
		t.Errorf("waits = %v, want [7s 2s]: Retry-After, then backoff", *slept)
	}
	if got := testutil.ToFloat64(m.throttles.WithLabelValues(testTenant.String())); got != 1 {
		t.Errorf("throttled = %v, want 1 (the 503 without Retry-After isn't throttling)", got)
	}
	if got := testutil.ToFloat64(m.waited.WithLabelValues(testTenant.String())); got != 7 {
		t.Errorf("waited = %v, want 7", got)
	}

	// It gives up after MaxRetries.
	f.route("/applications/"+id+appSelect, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	tg, _ = f.client(t, GraphOptions{MaxRetries: 2})
	if _, err := tg.Application(t.Context(), uuid.MustParse(id)); err == nil {
		t.Error("no error after retries ran out")
	}
}

func TestRetryAfter(t *testing.T) {
	if got := retryAfter("120", 0, time.Minute); got != time.Minute {
		t.Errorf("capped wait = %v", got)
	}
	if got := retryAfter("", 3, time.Minute); got != 8*time.Second {
		t.Errorf("backoff = %v", got)
	}
	at := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	if got := retryAfter(at, 0, time.Minute); got < 25*time.Second || got > 30*time.Second {
		t.Errorf("HTTP-date wait = %v", got)
	}
}

func TestApplicationAndOwners(t *testing.T) {
	f := newFakeMicrosoft(t)
	id, missing := uuid.NewString(), uuid.NewString()
	o1, o2 := uuid.NewString(), uuid.NewString()
	f.json("/applications/"+missing+appSelect, 404, `{"error":{"code":"Request_ResourceNotFound","message":"gone"}}`)
	f.json("/applications/"+id+"/owners?$select=id&$top=999", 200, `{"value":[{"id":"`+o1+`"}],"@odata.nextLink":"{base}/applications/`+id+`/owners?$skiptoken=2"}`)
	f.json("/applications/"+id+"/owners?$skiptoken=2", 200, `{"value":[{"id":"`+o2+`"}]}`)
	tg, _ := f.client(t, GraphOptions{})
	if _, err := tg.Application(t.Context(), uuid.MustParse(missing)); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing app: err = %v, want ErrNotFound", err)
	}
	owners, err := tg.Owners(t.Context(), uuid.MustParse(id))
	if err != nil {
		t.Fatal(err)
	}
	if len(owners) != 2 || owners[0].String() != o1 || owners[1].String() != o2 {
		t.Errorf("owners = %v", owners)
	}
}

func TestPermissionsDetectWriteMode(t *testing.T) {
	graphSP := `{"id":"` + graphSPID.String() + `","appRoles":[
		{"id":"` + roleRead.String() + `","value":"Application.Read.All"},
		{"id":"` + roleRWAll.String() + `","value":"Application.ReadWrite.All"},
		{"id":"` + roleRWMine.String() + `","value":"Application.ReadWrite.OwnedBy"},
		{"id":"` + roleOther.String() + `","value":"User.Read.All"}]}`
	assignment := func(role uuid.UUID, resource uuid.UUID) string {
		return `{"appRoleId":"` + role.String() + `","resourceId":"` + resource.String() + `"}`
	}
	otherResource := uuid.New()
	for _, tc := range []struct {
		name        string
		assignments []string
		want        WriteMode
		wantGranted string
	}{
		{"tenant-wide", []string{assignment(roleRWAll, graphSPID)}, WriteModeTenantWide, "Application.ReadWrite.All"},
		{"owned-only", []string{assignment(roleRWMine, graphSPID), assignment(roleRead, graphSPID), assignment(roleOther, graphSPID)},
			WriteModeOwnedOnly, "Application.Read.All,Application.ReadWrite.OwnedBy,User.Read.All"},
		{"read-only", []string{assignment(roleRead, graphSPID)}, WriteModeReadOnly, "Application.Read.All"},
		// The same role ID on another resource isn't a Graph permission.
		{"other resource", []string{assignment(roleRWAll, otherResource)}, WriteModeInsufficient, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeMicrosoft(t)
			f.json("/servicePrincipals(appId='00000003-0000-0000-c000-000000000000')?$select=id,appRoles", 200, graphSP)
			f.json("/servicePrincipals(appId='"+testClient.String()+"')?$select=id,appOwnerOrganizationId", 200, `{"id":"`+ownSPID.String()+`","appOwnerOrganizationId":"`+testTenant.String()+`"}`)
			f.json("/servicePrincipals/"+ownSPID.String()+"/appRoleAssignments?$top=999", 200, `{"value":[`+strings.Join(tc.assignments, ",")+`]}`)
			tg, _ := f.client(t, GraphOptions{})
			p, err := tg.Permissions(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if p.WriteMode != tc.want || strings.Join(p.Granted, ",") != tc.wantGranted || p.ServicePrincipalID != ownSPID || p.AppOwnerTenantID != testTenant {
				t.Errorf("permissions = %+v, want %s with %q", p, tc.want, tc.wantGranted)
			}
		})
	}

	t.Run("forbidden", func(t *testing.T) {
		f := newFakeMicrosoft(t)
		f.json("/servicePrincipals(appId='00000003-0000-0000-c000-000000000000')?$select=id,appRoles", 403,
			`{"error":{"code":"Authorization_RequestDenied","message":"Insufficient privileges to complete the operation."}}`)
		tg, _ := f.client(t, GraphOptions{})
		_, err := tg.Permissions(t.Context())
		if ProblemOf(err) != ProblemConsentMissing {
			t.Errorf("problem = %q, want consent_missing (%v)", ProblemOf(err), err)
		}
	})
}

func TestHasServicePrincipal(t *testing.T) {
	app := uuid.MustParse("66666666-ffff-4fff-8fff-666666666666")
	key := "/servicePrincipals(appId='" + app.String() + "')?$select=id"
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		want    bool
		problem ConnectionProblem
	}{
		{"exists", 200, `{"id":"` + ownSPID.String() + `"}`, true, ""},
		{"missing", 404, `{"error":{"code":"Request_ResourceNotFound","message":"no"}}`, false, ""},
		{"forbidden", 403, `{"error":{"code":"Authorization_RequestDenied","message":"Insufficient privileges to complete the operation."}}`, false, ProblemConsentMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeMicrosoft(t)
			f.json(key, tc.status, tc.body)
			tg, _ := f.client(t, GraphOptions{})
			got, err := tg.HasServicePrincipal(t.Context(), app)
			if tc.problem != "" {
				if ProblemOf(err) != tc.problem {
					t.Errorf("problem = %q, want %q (%v)", ProblemOf(err), tc.problem, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("HasServicePrincipal = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestPasswordLifetime(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   PasswordLifetime
	}{
		{"forbidden", 403, `{"error":{"code":"Authorization_RequestDenied","message":"no"}}`, PasswordLifetime{Status: PasswordLifetimeUnreadable}},
		// As an Azure AD B2C tenant may answer: the sync goes on without it.
		{"refused", 400, `{"error":{"code":"Request_BadRequest","message":"not supported"}}`, PasswordLifetime{Status: PasswordLifetimeUnsupported}},
		{"unauthorized", 401, `{"error":{"code":"InvalidAuthenticationToken","message":"no"}}`, PasswordLifetime{Status: PasswordLifetimeUnreadable}},
		{"disabled policy", 200, `{"isEnabled":false,"applicationRestrictions":{"passwordCredentials":[{"restrictionType":"passwordLifetime","maxLifetime":"P90D"}]}}`, PasswordLifetime{Status: PasswordLifetimeNotSet}},
		{"other restrictions", 200, `{"isEnabled":true,"applicationRestrictions":{"passwordCredentials":[{"restrictionType":"passwordAddition","maxLifetime":null}]}}`, PasswordLifetime{Status: PasswordLifetimeNotSet}},
		{"set", 200, `{"isEnabled":true,"applicationRestrictions":{"passwordCredentials":[{"restrictionType":"passwordLifetime","state":"enabled","maxLifetime":"P90D"}]}}`, PasswordLifetime{Status: PasswordLifetimeSet, MaxLifetime: "P90D", Days: 90}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeMicrosoft(t)
			f.json("/policies/defaultAppManagementPolicy", tc.status, tc.body)
			tg, _ := f.client(t, GraphOptions{})
			got, err := tg.PasswordLifetime(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A failure of the app management policy that may pass still fails the read,
// so the sync that made it tries again.
func TestPasswordLifetimeFailsWhatMayPass(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusTooManyRequests, http.StatusRequestTimeout} {
		f := newFakeMicrosoft(t)
		f.json("/policies/defaultAppManagementPolicy", status, `{"error":{"code":"x","message":"try later"}}`)
		tg, _ := f.client(t, GraphOptions{MaxRetries: 1})
		if got, err := tg.PasswordLifetime(t.Context()); err == nil {
			t.Errorf("%d: got %+v, want an error", status, got)
		}
	}
}

// A list sync reads every app registration, in pages of 999.
func TestApplicationsList(t *testing.T) {
	f := newFakeMicrosoft(t)
	a1, a2 := uuid.NewString(), uuid.NewString()
	f.json("/applications?$select="+applicationSelect+"&$top=999", 200,
		`{"value":[{"id":"`+a1+`","appId":"`+uuid.NewString()+`","displayName":"One",
			"passwordCredentials":[{"keyId":"`+uuid.NewString()+`","displayName":"s","hint":"abc","endDateTime":"2027-01-02T03:04:05Z"}]}],
		  "@odata.nextLink":"{base}/applications?$skiptoken=page2"}`)
	f.json("/applications?$skiptoken=page2", 200, `{"value":[{"id":"`+a2+`","appId":"`+uuid.NewString()+`","displayName":"Two"}]}`)
	tg, _ := f.client(t, GraphOptions{})
	apps, err := tg.Applications(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(apps) != 2 || apps[0].ObjectID.String() != a1 || apps[1].ObjectID.String() != a2 ||
		len(apps[0].ClientSecrets) != 1 || *apps[0].ClientSecrets[0].Hint != "abc" {
		t.Errorf("apps = %+v", apps)
	}

	f.json("/applications?$skiptoken=page2", 503, `{"error":{"code":"serviceUnavailable","message":"later"}}`)
	tg, _ = f.client(t, GraphOptions{MaxRetries: 1})
	if apps, err := tg.Applications(t.Context()); err == nil {
		t.Errorf("a page that failed: got %d apps, want an error", len(apps))
	}
}

// Only a 400 with the code Request_UnsupportedQuery, on the first request of a
// delta query from the start, is ErrDeltaUnsupported. The same refusal of a
// delta link, or of a later page, is an ordinary failure. (The sync switches a
// tenant to list sync on ErrDeltaUnsupported only if it has never had a delta
// link: TestADeltaTenantNeverSwitchesByAccident.)
func TestApplicationsDeltaUnsupported(t *testing.T) {
	const refusal = `{"error":{"code":"Request_UnsupportedQuery","message":"Change enumeration is not supported for requested tenant."}}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{"unsupported", 400, refusal, true},
		{"another 400", 400, `{"error":{"code":"Request_BadRequest","message":"Change enumeration is not supported for requested tenant."}}`, false},
		{"a 5xx with the code", 500, refusal, false},
		{"a 429 with the code", 429, refusal, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeMicrosoft(t)
			f.json("/applications/delta"+appSelect, tc.status, tc.body)
			f.json("/applications/delta?$deltatoken=d1", tc.status, tc.body)
			tg, _ := f.client(t, GraphOptions{MaxRetries: 1})
			_, err := tg.ApplicationsDelta(t.Context(), "")
			if err == nil {
				t.Fatal("no error")
			}
			if errors.Is(err, ErrDeltaUnsupported) != tc.want {
				t.Errorf("from the start: err = %v, want ErrDeltaUnsupported %v", err, tc.want)
			}
			if tc.want && !strings.Contains(err.Error(), "Request_UnsupportedQuery") {
				t.Errorf("err = %v, want Graph's answer in it", err)
			}
			// A stored delta link: never.
			_, err = tg.ApplicationsDelta(t.Context(), f.srv.URL+"/v1.0/applications/delta?$deltatoken=d1")
			if err == nil || errors.Is(err, ErrDeltaUnsupported) {
				t.Errorf("from a delta link: err = %v, want a failure that isn't ErrDeltaUnsupported", err)
			}
		})
	}

	t.Run("a later page", func(t *testing.T) {
		f := newFakeMicrosoft(t)
		f.json("/applications/delta"+appSelect, 200, `{"value":[],"@odata.nextLink":"{base}/applications/delta?$skiptoken=page2"}`)
		f.json("/applications/delta?$skiptoken=page2", 400, refusal)
		tg, _ := f.client(t, GraphOptions{})
		if _, err := tg.ApplicationsDelta(t.Context(), ""); err == nil || errors.Is(err, ErrDeltaUnsupported) {
			t.Errorf("a refused second page: err = %v, want a failure that isn't ErrDeltaUnsupported", err)
		}
	})
}

// ProbeDelta sends one request, the first of a delta query from the start,
// with the sync's own $select, and follows no next link. Only a 400 Request_UnsupportedQuery
// is ErrDeltaUnsupported; every other failure is itself.
func TestProbeDelta(t *testing.T) {
	const refusal = `{"error":{"code":"Request_UnsupportedQuery","message":"Change enumeration is not supported for requested tenant."}}`
	for _, tc := range []struct {
		name        string
		status      int
		body        string
		ok, refused bool
	}{
		{"answered", 200, `{"value":[{"id":"00000000-0000-4000-8000-000000000001"}],"@odata.nextLink":"{base}/applications/delta?$skiptoken=page2"}`, true, false},
		{"unsupported", 400, refusal, false, true},
		{"another 400", 400, `{"error":{"code":"Request_BadRequest","message":"Change enumeration is not supported for requested tenant."}}`, false, false},
		{"a 5xx with the code", 503, refusal, false, false},
		{"forbidden", 403, `{"error":{"code":"Authorization_RequestDenied","message":"Insufficient privileges to complete the operation."}}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeMicrosoft(t)
			f.json("/applications/delta"+appSelect, tc.status, tc.body)
			tg, _ := f.client(t, GraphOptions{MaxRetries: 1})
			err := tg.ProbeDelta(t.Context())
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok %v", err, tc.ok)
			}
			if errors.Is(err, ErrDeltaUnsupported) != tc.refused {
				t.Errorf("err = %v, want ErrDeltaUnsupported %v", err, tc.refused)
			}
			for _, call := range f.graphCalls {
				if call != "/applications/delta"+appSelect {
					t.Errorf("Graph request %s, want only the first page of a delta query", call)
				}
			}
		})
	}
}

func TestDurationDays(t *testing.T) {
	for in, want := range map[string]int{"P90D": 90, "P1Y": 365, "P2W": 14, "P1M": 30, "P1DT23H": 1, "PT48H": 2, "P1Y2M3DT4H": 428} {
		if got, err := DurationDays(in); err != nil || got != want {
			t.Errorf("DurationDays(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "P", "90D", "PT", "P1.5D"} {
		if _, err := DurationDays(bad); err == nil {
			t.Errorf("DurationDays(%q) succeeded", bad)
		}
	}
}

func TestDetectWriteMode(t *testing.T) {
	for _, tc := range []struct {
		granted []string
		want    WriteMode
	}{
		{[]string{"Application.ReadWrite.All"}, WriteModeTenantWide},
		{[]string{"Application.ReadWrite.All", "Application.Read.All"}, WriteModeTenantWide},
		{[]string{"Application.Read.All", "Application.ReadWrite.OwnedBy"}, WriteModeOwnedOnly},
		{[]string{"Application.Read.All"}, WriteModeReadOnly},
		{[]string{"Application.ReadWrite.OwnedBy"}, WriteModeInsufficient},
		{nil, WriteModeInsufficient},
	} {
		if got := DetectWriteMode(tc.granted); got != tc.want {
			t.Errorf("DetectWriteMode(%v) = %s, want %s", tc.granted, got, tc.want)
		}
	}
}

// TestTemporary covers telling a failure that may pass on its own from a
// definite answer, as Graph's answers become errors.
func TestTemporary(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"not found", fmt.Errorf("read: %w", ErrNotFound), false},
		{"400", graphError(http.StatusBadRequest, nil, ""), false},
		{"401", graphError(http.StatusUnauthorized, nil, ""), false},
		{"403", graphError(http.StatusForbidden, nil, ""), false},
		{"expired client secret", &ConnectionError{Problem: ProblemSecretExpired, Err: errors.New("AADSTS7000222")}, false},
		{"408", graphError(http.StatusRequestTimeout, nil, ""), true},
		{"429", graphError(http.StatusTooManyRequests, nil, ""), true},
		{"500", graphError(http.StatusInternalServerError, nil, ""), true},
		{"503", graphError(http.StatusServiceUnavailable, nil, ""), true},
		{"unreachable", &ConnectionError{Problem: ProblemUnreachable, Err: errors.New("dial tcp: i/o timeout")}, true},
		{"unknown token refusal, 400", &ConnectionError{Problem: ProblemFailed, Err: errors.New("AADSTS53003"), Status: http.StatusBadRequest}, false},
		{"unknown token refusal, 401", &ConnectionError{Problem: ProblemFailed, Err: errors.New("AADSTS7000229"), Status: http.StatusUnauthorized}, false},
		{"unknown token refusal, 429", &ConnectionError{Problem: ProblemFailed, Err: errors.New("AADSTS50196"), Status: http.StatusTooManyRequests}, true},
		{"unknown token failure, no answer", &ConnectionError{Problem: ProblemFailed, Err: errors.New("AADSTS9999999")}, true},
		{"timeout", fmt.Errorf("read: %w", context.DeadlineExceeded), true},
		{"canceled", context.Canceled, true},
	} {
		if got := Temporary(tc.err); got != tc.want {
			t.Errorf("%s: Temporary(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}
	// Token failures Microsoft documents as transient, answered with a 400.
	refusal := func(errorCode, description string) error {
		return tokenError(&oauth2.RetrieveError{
			Response: &http.Response{StatusCode: http.StatusBadRequest}, ErrorCode: errorCode, ErrorDescription: description,
		})
	}
	for _, code := range []string{"50033", "50196", "90006", "90024", "90033", "90055", "90090"} {
		if _, ok := retryableTokenCodes[code]; !ok {
			t.Errorf("AADSTS%s isn't in retryableTokenCodes", code)
		}
		err := refusal("invalid_request", "AADSTS"+code+": try again later.")
		if !Temporary(err) {
			t.Errorf("AADSTS%s with a 400: Temporary(%v) = false, want true", code, err)
		}
		if got := Advice(err); got != throttledAdvice {
			t.Errorf("AADSTS%s: Advice = %q, want the throttling advice", code, got)
		}
	}
	if err := refusal("temporarily_unavailable", "The server is temporarily unavailable."); !Temporary(err) {
		t.Errorf("temporarily_unavailable with a 400: Temporary(%v) = false, want true", err)
	}
	if err := refusal("invalid_grant", "AADSTS53003: Access has been blocked by Conditional Access policies."); Temporary(err) {
		t.Errorf("AADSTS53003 with a 400: Temporary(%v) = true, want false", err)
	}
}

// TestAdvice covers what Lookout says to do about a failure: throttling
// gets advice of its own.
func TestAdvice(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"Graph throttled", fmt.Errorf("read: %w", graphError(http.StatusTooManyRequests, nil, "")), throttledAdvice},
		{"token throttled", &ConnectionError{Problem: ProblemFailed, Err: errors.New("AADSTS50196"), Status: http.StatusTooManyRequests}, throttledAdvice},
		{"unreachable", graphError(http.StatusServiceUnavailable, nil, ""), ProblemUnreachable.Advice()},
		{"consent missing", graphError(http.StatusForbidden, nil, ""), ProblemConsentMissing.Advice()},
		{"timeout", context.DeadlineExceeded, ProblemFailed.Advice()},
	} {
		if got := Advice(tc.err); got != tc.want {
			t.Errorf("%s: Advice = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestTokenRefusalsAreDefiniteUnlessTheyMayPass covers token requests
// Entra refuses for a reason Lookout doesn't know, such as Conditional
// Access blocking the connection: a 400 or 401 is definite, while a 429 or
// a server error may pass.
func TestTokenRefusalsAreDefiniteUnlessTheyMayPass(t *testing.T) {
	for status, want := range map[int]bool{
		http.StatusBadRequest:          false,
		http.StatusUnauthorized:        false,
		http.StatusTooManyRequests:     true,
		http.StatusServiceUnavailable:  true,
		http.StatusInternalServerError: true,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f := newFakeMicrosoft(t)
			f.tokenError = `{"error":"invalid_grant","error_description":"AADSTS53003: Access has been blocked by Conditional Access policies.","error_codes":[53003]}`
			f.tokenStatus = status
			tg, _ := f.client(t, GraphOptions{})
			err := tg.CheckToken(t.Context())
			if err == nil {
				t.Fatal("no error")
			}
			if got := Temporary(err); got != want {
				t.Errorf("Temporary = %v, want %v (%v)", got, want, err)
			}
		})
	}
}
