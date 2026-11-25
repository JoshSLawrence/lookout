package azure

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// groupVault serves Entra's token endpoint and a vault that a role on an Entra
// group gives access to. A token says whether the connection was in the group
// when it was issued, as Entra's do, and a role on the connection itself
// counts whatever the token says, as a vault checks it itself.
type groupVault struct {
	srv *httptest.Server

	mu       sync.Mutex
	inGroup  bool
	assigned bool
	// issued is whether the connection was in the group as each token was
	// issued: token n's at n-1.
	issued []bool
	// asked is the token requests, by scope.
	asked map[string]int
	// requests and bodies are the vault's, oldest first: the status answered
	// and the token used.
	requests []vaultRequest
	versions []string
	onToken  func(w http.ResponseWriter, r *http.Request) bool
	onVault  func(w http.ResponseWriter, r *http.Request) bool
}

type vaultRequest struct {
	method string
	token  int
	status int
	body   string
}

func newGroupVault(t *testing.T) *groupVault {
	v := &groupVault{asked: map[string]int{}}
	v.srv = httptest.NewServer(http.HandlerFunc(v.serve))
	t.Cleanup(v.srv.Close)
	return v
}

func (v *groupVault) set(f func()) {
	v.mu.Lock()
	defer v.mu.Unlock()
	f()
}

func (v *groupVault) tokenRequests() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	n := 0
	for _, asked := range v.asked {
		n += asked
	}
	return n
}

func (v *groupVault) serve(w http.ResponseWriter, r *http.Request) {
	isToken := strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token")
	w.Header().Set("Content-Type", "application/json")
	var body []byte
	if isToken {
		_ = r.ParseForm()
	} else {
		body, _ = io.ReadAll(r.Body)
	}
	v.mu.Lock()
	hook := v.onVault
	if isToken {
		v.asked[r.PostForm.Get("scope")]++
		hook = v.onToken
	}
	v.mu.Unlock()
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	answered := hook != nil && hook(rec, r)
	v.mu.Lock()
	defer v.mu.Unlock()
	if isToken {
		if !answered {
			v.issued = append(v.issued, v.inGroup)
			_, _ = fmt.Fprintf(w, `{"access_token":"token-%d","token_type":"Bearer","expires_in":3600}`, len(v.issued))
		}
		return
	}
	req := vaultRequest{method: r.Method, body: string(body)}
	_, _ = fmt.Sscanf(r.Header.Get("Authorization"), "Bearer token-%d", &req.token)
	switch {
	case answered:
	case req.token < 1 || req.token > len(v.issued):
		kvError(http.StatusUnauthorized, "Unauthorized", "")(rec, r)
	case !v.assigned && !v.issued[req.token-1]:
		kvError(http.StatusForbidden, "Forbidden", "ForbiddenByRbac")(rec, r)
	case r.Method == http.MethodPut:
		v.versions = append(v.versions, req.body)
		_, _ = rec.Write([]byte(`{}`))
	default:
		_, _ = rec.Write([]byte(`{"value":[{"attributes":{"created":1},"tags":{"lookout-app-id":"a"}}]}`))
	}
	req.status = rec.status
	v.requests = append(v.requests, req)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

// vaultRig is a KeyVaultClient of its own, as each process has, on v.
type vaultRig struct {
	v     *groupVault
	clock *testClock
	k     *KeyVaultClient
	kv    TenantKeyVault
}

func newVaultRig(v *groupVault) vaultRig {
	clock := &testClock{start: time.Now()}
	k := NewKeyVaultClient(KeyVaultOptions{AuthorityURL: v.srv.URL, rewrite: v.srv.URL, Now: clock.now})
	return vaultRig{v: v, clock: clock, k: k, kv: k.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: "s3cret"})}
}

const vaultValue = "generated-value-123"

func (r vaultRig) setSecret(ctx context.Context) error {
	return r.kv.SetSecret(ctx, testVaultURI, "contoso-secret", vaultValue, time.Now().Add(time.Hour), map[string]string{TagAppID: "a"})
}

func (r vaultRig) check(ctx context.Context) error {
	state, err := r.kv.Check(ctx, testVaultURI, "contoso-secret")
	if err == nil && (!state.Exists || state.Tags[TagAppID] != "a") {
		return fmt.Errorf("state = %+v", state)
	}
	return err
}

func (r vaultRig) requireCounts(t *testing.T, tokens, vault int) {
	t.Helper()
	asked := r.v.tokenRequests()
	r.v.mu.Lock()
	defer r.v.mu.Unlock()
	if asked != tokens || len(r.v.requests) != vault {
		t.Fatalf("%d token requests and %d vault requests, want %d and %d: %+v", asked, len(r.v.requests), tokens, vault, r.v.requests)
	}
}

// vaultCalls are the calls a vault can refuse.
var vaultCalls = map[string]func(r vaultRig, ctx context.Context) error{
	"Check":     vaultRig.check,
	"SetSecret": vaultRig.setSecret,
}

// A connection added to an Entra group that has a role on the vault reaches
// it with no restart: a new token carries the membership. The set writes one
// version, with the whole body.
func TestVaultAccessThroughAGroupNeedsNoRestart(t *testing.T) {
	for name, call := range vaultCalls {
		t.Run(name, func(t *testing.T) {
			v := newGroupVault(t)
			r := newVaultRig(v)
			if err := call(r, t.Context()); KeyVaultProblemOf(err) != KeyVaultForbidden {
				t.Fatalf("before: %v", err)
			}
			v.set(func() { v.inGroup = true })
			r.clock.pass(2 * time.Minute)
			if err := call(r, t.Context()); err != nil {
				t.Fatalf("once in the group: %v", err)
			}
			r.requireCounts(t, 2, 3)
			refusedReq, retried := v.requests[1], v.requests[2]
			if refusedReq.token != 1 || refusedReq.status != http.StatusForbidden || retried.token != 2 || retried.status != http.StatusOK {
				t.Errorf("requests = %+v", v.requests)
			}
			if retried.method != refusedReq.method || retried.body != refusedReq.body {
				t.Errorf("retried %+v as %+v", refusedReq, retried)
			}
			if name == "SetSecret" && (len(v.versions) != 1 || !strings.Contains(v.versions[0], vaultValue)) {
				t.Errorf("versions = %q, want one with the value", v.versions)
			}
		})
	}
}

// A role on the connection itself needs no new token: the vault checks it on
// each request.
func TestVaultRoleOnTheConnectionNeedsNoNewToken(t *testing.T) {
	v := newGroupVault(t)
	r := newVaultRig(v)
	if err := r.check(t.Context()); KeyVaultProblemOf(err) != KeyVaultForbidden {
		t.Fatalf("before: %v", err)
	}
	v.set(func() { v.assigned = true })
	r.clock.pass(2 * time.Minute)
	if err := r.check(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.requireCounts(t, 1, 2)
}

// A vault's refusal gets a new token only once the old one is over a minute
// old, so a permanent one costs at most a token request a minute. Refused
// again, it's reported as ever, after one retry.
func TestVaultRefusalIsRetriedOnceAndOnlyWhenOld(t *testing.T) {
	for _, tc := range []struct {
		age           time.Duration
		tokens, vault int
	}{
		{0, 1, 2}, {time.Minute, 1, 2}, {time.Minute + time.Nanosecond, 2, 3}, {30 * time.Minute, 2, 3},
	} {
		for name, call := range vaultCalls {
			t.Run(fmt.Sprintf("%s, %s", name, tc.age), func(t *testing.T) {
				v := newGroupVault(t)
				r := newVaultRig(v)
				for _, pass := range []time.Duration{0, tc.age} {
					r.clock.pass(pass)
					err := call(r, t.Context())
					if KeyVaultProblemOf(err) != KeyVaultForbidden || strings.Contains(err.Error(), vaultValue) {
						t.Fatalf("err = %v, want forbidden, without the value", err)
					}
				}
				r.requireCounts(t, tc.tokens, tc.vault)
				if len(v.versions) != 0 {
					t.Errorf("versions = %q", v.versions)
				}
			})
		}
	}
}

// However long the retry itself takes, it isn't retried again.
func TestVaultRetryIsNotRetriedOnceItsTokenIsOld(t *testing.T) {
	v := newGroupVault(t)
	r := newVaultRig(v)
	v.onVault = func(http.ResponseWriter, *http.Request) bool { r.clock.pass(2 * time.Minute); return false }
	if err := r.setSecret(t.Context()); KeyVaultProblemOf(err) != KeyVaultForbidden {
		t.Fatal(err)
	}
	r.requireCounts(t, 2, 2)
}

// A vault's token is renewed a minute before it expires, with no refusal.
func TestVaultTokenIsRenewedBeforeItExpires(t *testing.T) {
	v := newGroupVault(t)
	v.assigned = true
	r := newVaultRig(v)
	for i, tc := range []struct {
		pass   time.Duration
		tokens int
	}{{0, 1}, {58 * time.Minute, 1}, {90 * time.Second, 2}} {
		r.clock.pass(tc.pass)
		if err := r.check(t.Context()); err != nil {
			t.Fatal(err)
		}
		r.requireCounts(t, tc.tokens, i+1)
	}
}

// The value's only copy is zeroed once it's written, the refused try's and
// the retry's alike.
func TestSetSecretZeroesTheBody(t *testing.T) {
	clock := &testClock{start: time.Now()}
	var bodies [][]byte
	k := NewKeyVaultClient(KeyVaultOptions{
		Now: clock.now,
		TokenHTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))}, nil
		})},
		HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			// The body writes itself in one piece: the slice it reads, not a
			// copy.
			if _, err := r.Body.(io.WriterTo).WriteTo(writerFunc(func(p []byte) { bodies = append(bodies, p) })); err != nil {
				return nil, err
			}
			if !strings.Contains(string(bodies[len(bodies)-1]), vaultValue) {
				t.Errorf("try %d sent %q, want the value", len(bodies), bodies[len(bodies)-1])
			}
			clock.pass(2 * time.Minute)
			return &http.Response{StatusCode: http.StatusForbidden, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		})},
	})
	r := vaultRig{kv: k.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: "s3cret"})}
	if err := r.setSecret(t.Context()); KeyVaultProblemOf(err) != KeyVaultForbidden || len(bodies) != 2 {
		t.Fatalf("%d tries, %v; want 2, forbidden", len(bodies), err)
	}
	for i, b := range bodies {
		if strings.Trim(string(b), "\x00") != "" {
			t.Errorf("try %d's body wasn't zeroed", i+1)
		}
	}
}

type writerFunc func(p []byte)

func (f writerFunc) Write(p []byte) (int, error) { f(p); return len(p), nil }

// Only a refusal a new token may change gets one: never the network rules',
// another Entra tenant's vault's, or an answer that isn't a refusal.
func TestVaultRenewsOnlyWhatANewTokenMayChange(t *testing.T) {
	challenge := func(tenant, inner string) func(w http.ResponseWriter, r *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/`+tenant+`", resource="https://vault.azure.net"`)
			kvError(http.StatusUnauthorized, "Unauthorized", inner)(w, r)
		}
	}
	for name, tc := range map[string]struct {
		answer  func(w http.ResponseWriter, r *http.Request)
		want    KeyVaultProblem
		renewed bool
	}{
		"firewall":       {kvError(403, "Forbidden", "ForbiddenByFirewall"), KeyVaultFirewall, false},
		"connection":     {kvError(403, "Forbidden", "ForbiddenByConnection"), KeyVaultFirewall, false},
		"network ACL":    {kvError(403, "Forbidden", "ForbiddenByNetworkAcl"), KeyVaultFirewall, false},
		"private link":   {kvError(403, "Forbidden", "ForbiddenByPrivateLink"), KeyVaultFirewall, false},
		"another tenant": {challenge("99999999-9999-4999-8999-999999999999", ""), KeyVaultWrongTenant, false},
		"another tenant, AKV10032": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"Unauthorized","message":"AKV10032: Invalid issuer."}}`))
		}, KeyVaultWrongTenant, false},
		"throttled":       {kvError(429, "Throttled", ""), KeyVaultFailed, false},
		"conflict":        {kvError(409, "Conflict", ""), KeyVaultFailed, false},
		"server error":    {kvError(500, "InternalServerError", ""), KeyVaultFailed, false},
		"RBAC":            {kvError(403, "Forbidden", "ForbiddenByRbac"), KeyVaultForbidden, true},
		"access policy":   {kvError(403, "Forbidden", "ForbiddenByPolicy"), KeyVaultForbidden, true},
		"token":           {challenge(testTenant.String(), ""), KeyVaultConnection, true},
		"token, no reply": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }, KeyVaultConnection, true},
	} {
		for callName, call := range vaultCalls {
			t.Run(name+", "+callName, func(t *testing.T) {
				v := newGroupVault(t)
				v.assigned = true
				r := newVaultRig(v)
				if err := r.check(t.Context()); err != nil {
					t.Fatal(err)
				}
				r.clock.pass(2 * time.Minute)
				v.set(func() { v.onVault = func(w http.ResponseWriter, q *http.Request) bool { tc.answer(w, q); return true } })
				if err := call(r, t.Context()); KeyVaultProblemOf(err) != tc.want {
					t.Errorf("err = %v, want %s", err, tc.want)
				}
				if tc.renewed {
					r.requireCounts(t, 2, 3)
				} else {
					r.requireCounts(t, 1, 2)
				}
			})
		}
	}
}

// Writes the vault refuses at the same time, all with one token, share one
// new one, and write one version each.
func TestConcurrentVaultRefusalsShareOneTokenRequest(t *testing.T) {
	const calls = 20
	v := newGroupVault(t)
	r := newVaultRig(v)
	if err := r.check(t.Context()); err == nil {
		t.Fatal("no refusal")
	}
	v.set(func() { v.inGroup = true })
	r.clock.pass(2 * time.Minute)
	var old atomic.Int32
	all := make(chan struct{})
	v.set(func() {
		v.onVault = func(_ http.ResponseWriter, q *http.Request) bool {
			if q.Header.Get("Authorization") == "Bearer token-1" {
				if old.Add(1) == calls {
					close(all)
				}
				<-all
			}
			return false
		}
	})
	var wg sync.WaitGroup
	for range calls {
		wg.Go(func() {
			if err := r.setSecret(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	r.requireCounts(t, 2, 1+2*calls)
	if len(v.versions) != calls {
		t.Errorf("%d versions, want one for each of %d calls", len(v.versions), calls)
	}
}

// When Entra fails the new token's request, the call fails with that, and
// the vault isn't asked again. Nothing was written.
func TestVaultRenewalThatEntraFails(t *testing.T) {
	v := newGroupVault(t)
	r := newVaultRig(v)
	if err := r.setSecret(t.Context()); KeyVaultProblemOf(err) != KeyVaultForbidden {
		t.Fatal(err)
	}
	r.clock.pass(2 * time.Minute)
	v.set(func() {
		v.inGroup = true
		v.onToken = func(w http.ResponseWriter, _ *http.Request) bool {
			w.WriteHeader(http.StatusServiceUnavailable)
			return true
		}
	})
	err := r.setSecret(t.Context())
	var ke *KeyVaultError
	var ce *ConnectionError
	if !errors.As(err, &ke) || ke.Problem != KeyVaultConnection || ke.Connection != ProblemUnreachable || !errors.As(err, &ce) || !ce.TokenRequest {
		t.Fatalf("err = %v, want the token request's failure", err)
	}
	if strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), vaultValue) || len(v.versions) != 0 {
		t.Errorf("err = %v, %d versions", err, len(v.versions))
	}
	r.requireCounts(t, 2, 2)
	v.set(func() { v.onToken = nil })
	if err := r.setSecret(t.Context()); err != nil {
		t.Fatalf("once Entra issues tokens again: %v", err)
	}
	r.requireCounts(t, 3, 3)
}

// Tokens are kept per connection and vault cloud: renewing one leaves the
// others.
func TestVaultTokensAreKeptPerConnectionAndCloud(t *testing.T) {
	v := newGroupVault(t)
	v.assigned = true
	r := newVaultRig(v)
	other := r.k.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: "another"})
	china := VaultURI{Name: "contoso-prod", Suffix: "vault.azure.cn"}
	all := func() {
		t.Helper()
		for _, err := range []error{
			r.check(t.Context()),
			func() error { _, err := r.kv.Check(t.Context(), china, "x"); return err }(),
			func() error { _, err := other.Check(t.Context(), testVaultURI, "x"); return err }(),
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	all()
	all()
	r.requireCounts(t, 3, 6)
	if v.asked["https://vault.azure.net/.default"] != 2 || v.asked["https://vault.azure.cn/.default"] != 1 {
		t.Errorf("token requests by scope = %v", v.asked)
	}
	// One more minute, and the global cloud's is renewed.
	r.clock.pass(2 * time.Minute)
	var once sync.Once
	v.set(func() {
		v.onVault = func(w http.ResponseWriter, q *http.Request) (answered bool) {
			once.Do(func() { kvError(403, "Forbidden", "ForbiddenByRbac")(w, q); answered = true })
			return answered
		}
	})
	all()
	r.requireCounts(t, 4, 10)
	all()
	r.requireCounts(t, 4, 13)

	// The cache starts afresh rather than grow for ever.
	r.k.mu.Lock()
	for n := range maxCachedConnections {
		r.k.tokens[[32]byte{byte(n), byte(n >> 8), 1}] = &tokenCache{}
	}
	r.k.mu.Unlock()
	third := r.k.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: "third"})
	if _, err := third.Check(t.Context(), testVaultURI, "x"); err != nil || len(r.k.tokens) != 1 {
		t.Errorf("%d tokens cached, %v; want 1", len(r.k.tokens), err)
	}
}

// Test connection's token replaces the cached one at once, though it's only
// a minute old.
func TestVaultCheckTokenReplacesTheCachedToken(t *testing.T) {
	v := newGroupVault(t)
	r := newVaultRig(v)
	if err := r.check(t.Context()); err == nil {
		t.Fatal("no refusal")
	}
	v.set(func() { v.inGroup = true })
	for range 2 {
		if err := r.kv.CheckToken(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.check(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.requireCounts(t, 3, 2)
	if q := v.requests[1]; q.token != 3 {
		t.Errorf("request = %+v, want the last CheckToken's token", q)
	}
}

// A call that waits for a token gives up with its context.
func TestVaultTokenRequestEndsWithItsCaller(t *testing.T) {
	v := newGroupVault(t)
	r := newVaultRig(v)
	asked := make(chan struct{})
	end, _ := gate(t)
	v.set(func() {
		v.onToken = func(_ http.ResponseWriter, q *http.Request) bool {
			close(asked)
			select {
			case <-q.Context().Done():
			case <-end:
			}
			return true
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	got := make(chan error, 1)
	go func() { got <- r.setSecret(ctx) }()
	await(t, "the token request", asked)
	cancel()
	if err := await(t, "the cancelled call", got); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	r.requireCounts(t, 1, 0)
}
