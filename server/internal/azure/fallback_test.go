package azure

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"golang.org/x/oauth2"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure/graphtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tokenerr"
)

// The client secrets of a connection a self-rotation has just switched: no
// error, log line or cache below may hold either.
const (
	newValue = "canary-7c1e-new-connection-value"
	oldValue = "canary-7c1e-old-connection-value"
)

func noSecretIn(t *testing.T, what, text string) {
	t.Helper()
	for _, s := range []string{newValue, oldValue} {
		if strings.Contains(text, s) {
			t.Errorf("%s holds a client secret: %s", what, text)
		}
	}
}

// switchedEntra is Entra's token endpoint for a connection that a
// self-rotation has switched: which of its client secrets it accepts, and what
// was asked.
type switchedEntra struct {
	mu sync.Mutex
	// refused are the AADSTS codes of the client secrets it refuses.
	refused map[string]string
	asked   []string
}

func (e *switchedEntra) refuse(secret, code string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.refused == nil {
		e.refused = map[string]string{}
	}
	e.refused[secret] = code
}

// take returns what was asked since the last take, as "new" and "old".
func (e *switchedEntra) take() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := strings.Join(e.asked, " ")
	e.asked = nil
	return out
}

// answer answers a token request it refuses, echoing what was sent.
func (e *switchedEntra) answer(w http.ResponseWriter, r *http.Request) bool {
	_ = r.ParseForm()
	which, value := "", ""
	switch r.PostForm.Get("client_secret") {
	case newValue:
		which, value = "new", newValue
	case oldValue:
		which, value = "old", oldValue
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asked = append(e.asked, which)
	code := e.refused[value]
	if code == "" {
		return false
	}
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = fmt.Fprintf(w, `{"error":"invalid_client","error_description":"AADSTS%s: Invalid client secret provided. client_secret=%s"}`, code, value)
	return true
}

// previousRow is the row a connection's previous client secret is in.
type previousRow struct {
	mu    sync.Mutex
	prev  *PreviousSecret
	err   error
	finds int
}

func (p *previousRow) fallback(connection string) *Fallback {
	return &Fallback{Connection: connection, ID: "conn-1", Find: func(context.Context) (*PreviousSecret, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.finds++
		return p.prev, p.err
	}}
}

func (p *previousRow) set(prev *PreviousSecret, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prev, p.err = prev, err
}

// fallbackRig is a client of its own, as each process has, for a switched
// connection.
type fallbackRig struct {
	entra      *switchedEntra
	clock      *testClock
	row        *previousRow
	metrics    *Metrics
	logs       *strings.Builder
	connection string
	// call makes a call with the connection, and check its CheckToken.
	call, check func(ctx context.Context) error
	// callWith makes a call with credentials.
	callWith func(ctx context.Context, c Credentials) error
	// refuse makes Graph or the vault refuse the calls to come with the
	// tokens issued so far.
	revoke func()
	caches func() reflect.Value
}

func (r *fallbackRig) fellBack() float64 {
	return testutil.ToFloat64(r.metrics.fallbacks.WithLabelValues(r.connection))
}

// eachFallbackClient runs test against a Graph client and a Key Vault client.
func eachFallbackClient(t *testing.T, test func(t *testing.T, r *fallbackRig)) {
	newRig := func(t *testing.T, connection string) (*fallbackRig, *Metrics, *slog.Logger, Credentials) {
		r := &fallbackRig{
			entra: &switchedEntra{}, clock: &testClock{start: time.Now()},
			row:  &previousRow{prev: &PreviousSecret{ClientSecret: oldValue, UsableFor: 50 * time.Minute}},
			logs: &strings.Builder{}, connection: connection,
		}
		m, err := NewMetrics(prometheus.NewRegistry())
		if err != nil {
			t.Fatal(err)
		}
		r.metrics = m
		t.Cleanup(func() { noSecretIn(t, "the log", r.logs.String()) })
		return r, m, logging.New(&syncWriter{b: r.logs}, slog.LevelDebug),
			Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: newValue, Fallback: r.row.fallback(connection)}
	}
	t.Run("Graph", func(t *testing.T) {
		r, m, log, creds := newRig(t, ConnectionEntra)
		s := graphtest.New(t, graphtest.ReadAll)
		s.OnToken(r.entra.answer)
		g := NewGraphClient(GraphOptions{AuthorityURL: s.URL, GraphURL: s.URL + "/v1.0", Now: r.clock.now, Metrics: m, Log: log})
		r.callWith = func(ctx context.Context, c Credentials) error {
			_, err := g.Tenant(c).Application(ctx, graphtest.Other)
			return err
		}
		r.call = func(ctx context.Context) error { return r.callWith(ctx, creds) }
		r.check = func(ctx context.Context) error { return g.Tenant(creds).CheckToken(ctx) }
		r.revoke = s.Revoke
		r.caches = func() reflect.Value { return reflect.ValueOf(g.tenants) }
		test(t, r)
	})
	t.Run("Key Vault", func(t *testing.T) {
		r, m, log, creds := newRig(t, ConnectionKeyVault)
		v := newGroupVault(t)
		v.assigned = true
		v.onToken = r.entra.answer
		k := NewKeyVaultClient(KeyVaultOptions{AuthorityURL: v.srv.URL, rewrite: v.srv.URL, Now: r.clock.now, Metrics: m, Log: log})
		r.callWith = func(ctx context.Context, c Credentials) error {
			_, err := k.Tenant(c).Check(ctx, testVaultURI, "x")
			return err
		}
		r.call = func(ctx context.Context) error { return r.callWith(ctx, creds) }
		r.check = func(ctx context.Context) error { return k.Tenant(creds).CheckToken(ctx) }
		var revoked int
		v.set(func() {
			v.onVault = func(w http.ResponseWriter, req *http.Request) bool {
				var n int
				_, _ = fmt.Sscanf(req.Header.Get("Authorization"), "Bearer token-%d", &n)
				if n > revoked {
					return false
				}
				kvError(http.StatusUnauthorized, "Unauthorized", "")(w, req)
				return true
			}
		})
		r.revoke = func() { revoked = len(v.issued) }
		r.caches = func() reflect.Value { return reflect.ValueOf(k.tokens) }
		test(t, r)
	})
}

// syncWriter is a log's writer that several goroutines share.
type syncWriter struct {
	mu sync.Mutex
	b  *strings.Builder
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

// wantProblem fails the test unless err is a failed token request with this
// problem, which holds no client secret.
func wantProblem(t *testing.T, err error, p ConnectionProblem) {
	t.Helper()
	_ = problemOf(t, err, p)
}

// problemOf is wantProblem, and returns the failed token request.
func problemOf(t *testing.T, err error, p ConnectionProblem) *ConnectionError {
	t.Helper()
	var ce *ConnectionError
	if !errors.As(err, &ce) || ce.Problem != p || !ce.TokenRequest {
		t.Fatalf("err = %v, want a token request's %s", err, p)
	}
	noSecretIn(t, "the error", fmt.Sprintf("%v %+v %#v", err, err, ce))
	return ce
}

// While Entra refuses the new client secret, calls go on with a token got with
// the previous one. Nothing fails, and it's counted and logged.
func TestFallsBackToThePreviousClientSecret(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		r.entra.refuse(newValue, "7000215")
		for range 3 {
			if err := r.call(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		// One token, shared by the calls after.
		if got := r.entra.take(); got != "new old" {
			t.Errorf("asked with %q, want new then old", got)
		}
		if r.fellBack() != 1 {
			t.Errorf("counted %v fallbacks, want 1", r.fellBack())
		}
		if log := r.logs.String(); !strings.Contains(log, "got a token with the previous one") || !strings.Contains(log, r.connection) || !strings.Contains(log, "conn-1") {
			t.Errorf("the log doesn't say it fell back: %s", log)
		}
		// What Entra answered, without advice that's wrong here.
		if log := r.logs.String(); !strings.Contains(log, "invalid_client: AADSTS7000215") || strings.Contains(log, "save it again") {
			t.Errorf("the log's error: %s", log)
		}
		if holds(r.caches(), "", newValue, map[uintptr]bool{}) || holds(r.caches(), "", oldValue, map[uintptr]bool{}) {
			t.Error("the cache holds a client secret, or a function that may")
		}
	})
}

// The previous client secret is never looked for unless it's needed.
func TestAcceptedClientSecretNeverFallsBack(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		if err := r.call(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := r.check(t.Context()); err != nil {
			t.Fatal(err)
		}
		if r.entra.take() != "new new" || r.row.finds != 0 || r.fellBack() != 0 {
			t.Error("looked for the previous client secret")
		}
	})
}

// A token got with the previous client secret is used for FallbackTokenFor,
// then the new one is tried first again: Lookout converges on it by itself.
func TestFallbackTokenIsKeptBriefly(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		r.entra.refuse(newValue, "7000215")
		if err := r.call(t.Context()); err != nil {
			t.Fatal(err)
		}
		r.entra.take()
		r.clock.pass(FallbackTokenFor - time.Second)
		if err := r.call(t.Context()); err != nil || r.entra.take() != "" {
			t.Fatalf("the token isn't kept for FallbackTokenFor: %v", err)
		}
		r.clock.pass(time.Second)
		if err := r.call(t.Context()); err != nil || r.entra.take() != "new old" {
			t.Fatalf("after FallbackTokenFor the new client secret isn't tried again: %v", err)
		}
		r.entra.refuse(newValue, "")
		r.clock.pass(FallbackTokenFor)
		if err := r.call(t.Context()); err != nil || r.entra.take() != "new" {
			t.Fatalf("Lookout isn't back on the new client secret: %v", err)
		}
		// Its token lasts as long as any.
		r.clock.pass(40 * time.Minute)
		if err := r.call(t.Context()); err != nil || r.entra.take() != "" {
			t.Fatalf("the new client secret's token isn't kept: %v", err)
		}
	})
}

// A client secret that never works shows as soon as the hour is over, whatever
// token a fallback just before it got.
func TestPermanentlyRefusedSecretShowsOnceTheFallbackEnds(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		r.entra.refuse(newValue, "7000215")
		r.row.set(&PreviousSecret{ClientSecret: oldValue, UsableFor: time.Minute}, nil)
		if err := r.call(t.Context()); err != nil {
			t.Fatal(err)
		}
		r.clock.pass(time.Minute - time.Second)
		if err := r.call(t.Context()); err != nil {
			t.Fatal(err)
		}
		r.row.set(nil, nil)
		r.clock.pass(time.Second)
		ce := problemOf(t, r.call(t.Context()), ProblemInvalidSecret)
		if ce.Retryable || Temporary(ce) {
			t.Error("invalid_secret counts as temporary")
		}
		if r.entra.take() != "new old new" {
			t.Error("the previous client secret was tried again, or the fallback's token was kept")
		}
	})
}

// With no previous client secret, as after an admin saved one, the refusal is
// reported as ever. So it is for credentials being saved.
func TestNoFallbackReportsTheRefusal(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		r.entra.refuse(newValue, "7000215")
		r.row.set(nil, nil)
		wantProblem(t, r.call(t.Context()), ProblemInvalidSecret)
		wantProblem(t, r.check(t.Context()), ProblemInvalidSecret)
		if err := r.callWith(t.Context(), Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: newValue}); ProblemOf(err) != ProblemInvalidSecret {
			t.Fatalf("without a fallback: %v", err)
		}
		if r.entra.take() != "new new new" {
			t.Error("tried the previous client secret")
		}
	})
}

// A token a fallback got never serves credentials that have none: those are
// about to be saved or switched to.
func TestFallbackTokenNeverServesCredentialsWithoutOne(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		r.entra.refuse(newValue, "7000215")
		if err := r.call(t.Context()); err != nil {
			t.Fatal(err)
		}
		err := r.callWith(t.Context(), Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: newValue})
		if ProblemOf(err) != ProblemInvalidSecret {
			t.Fatalf("err = %v, want Entra's refusal", err)
		}
	})
}

// Both refused: secret_propagating, which may pass, never invalid_secret and
// its advice to save the client secret again. Whatever the previous one fails
// with, such as having expired, or being gone from Entra.
func TestBothClientSecretsRefused(t *testing.T) {
	for name, code := range map[string]string{"invalid": "7000215", "expired": "7000222", "app gone": "700016", "throttled": "90055"} {
		t.Run(name, func(t *testing.T) {
			eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
				r.entra.refuse(newValue, "7000215")
				r.entra.refuse(oldValue, code)
				ce := problemOf(t, r.call(t.Context()), ProblemSecretPropagating)
				if !ce.Retryable || !Temporary(ce) || AddPasswordMayHaveActed(ce) {
					t.Errorf("%+v", ce)
				}
				if advice := Advice(ce); advice != ProblemSecretPropagating.Advice() || strings.Contains(advice, "save it again") ||
					ProblemSecretPropagating.KeyVaultAdvice() != advice {
					t.Errorf("advice = %q", advice)
				}
				if got := r.entra.take(); got != "new old" {
					t.Errorf("asked with %q", got)
				}
				if log := r.logs.String(); !strings.Contains(log, "AADSTS7000215") || !strings.Contains(log, `"previous_error":"token request: invalid_client: AADSTS`+code) || strings.Contains(log, "save it") {
					t.Errorf("the log's errors: %s", log)
				}
				if r.fellBack() != 0 || !strings.Contains(r.logs.String(), "no token with the previous one either") {
					t.Errorf("counted %v fallbacks; log: %s", r.fellBack(), r.logs)
				}
			})
		})
	}
}

// Only Entra not knowing the client secret falls back: another refusal says
// nothing about propagation.
func TestOtherRefusalsDontFallBack(t *testing.T) {
	for code, p := range map[string]ConnectionProblem{
		"7000222": ProblemSecretExpired, "90002": ProblemTenantNotFound, "700016": ProblemAppNotFound,
		"65001": ProblemConsentMissing, "53003": ProblemFailed, "90055": ProblemFailed,
	} {
		t.Run(code, func(t *testing.T) {
			eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
				r.entra.refuse(newValue, code)
				wantProblem(t, r.call(t.Context()), p)
				wantProblem(t, r.check(t.Context()), p)
				if r.row.finds != 0 {
					t.Error("looked for the previous client secret")
				}
			})
		})
	}
}

// CheckToken tests the current client secret, and only that, even while calls
// are working with the previous one: self-rotation and Test connection depend
// on it. It says the client secret is propagating if it was switched to
// recently.
func TestCheckTokenNeverFallsBack(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		r.entra.refuse(newValue, "7000215")
		if err := r.call(t.Context()); err != nil {
			t.Fatal(err)
		}
		r.entra.take()
		wantProblem(t, r.check(t.Context()), ProblemSecretPropagating)
		if got := r.entra.take(); got != "new" {
			t.Fatalf("CheckToken asked with %q, want the current client secret only", got)
		}
		// Its failure takes nothing from the calls.
		if err := r.call(t.Context()); err != nil || r.entra.take() != "" {
			t.Fatalf("the fallback's token was dropped: %v", err)
		}
		// Its success replaces the fallback's token.
		r.entra.refuse(newValue, "")
		if err := r.check(t.Context()); err != nil {
			t.Fatal(err)
		}
		r.entra.take()
		r.clock.pass(FallbackTokenFor + time.Minute)
		if err := r.call(t.Context()); err != nil || r.entra.take() != "" {
			t.Fatalf("CheckToken's token isn't the one calls use: %v", err)
		}
	})
}

// A refresh because Graph or a vault refused an old token (tokenCache.refuse)
// falls back too, when Entra refuses the new client secret meanwhile.
func TestTokenRefreshFallsBack(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		if err := r.call(t.Context()); err != nil {
			t.Fatal(err)
		}
		r.entra.refuse(newValue, "7000215")
		r.revoke()
		r.clock.pass(renewRefusedAfter + time.Second)
		if err := r.call(t.Context()); err != nil {
			t.Fatalf("the refresh didn't fall back: %v", err)
		}
		if got := r.entra.take(); got != "new new old" {
			t.Errorf("asked with %q", got)
		}
		if r.fellBack() != 1 {
			t.Errorf("counted %v fallbacks, want 1", r.fellBack())
		}
	})
}

// A process whose credentials are from before the next switch has that
// switch's previous client secret as its current one: there's nothing to fall
// back to.
func TestPreviousThatIsTheCurrentIsntAskedTwice(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		r.entra.refuse(newValue, "7000215")
		r.row.set(&PreviousSecret{ClientSecret: newValue, UsableFor: time.Minute}, nil)
		wantProblem(t, r.call(t.Context()), ProblemSecretPropagating)
		if got := r.entra.take(); got != "new" {
			t.Errorf("asked with %q", got)
		}
	})
}

// One that can't be opened can't be used, but the connection was switched all
// the same. If Lookout can't tell whether there is one, it says neither that
// the client secret is wrong nor that it's propagating, and tries again.
func TestPreviousThatCantBeRead(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		r.entra.refuse(newValue, "7000215")
		r.row.set(&PreviousSecret{}, errors.New("can't decrypt"))
		wantProblem(t, r.call(t.Context()), ProblemSecretPropagating)
		if !strings.Contains(r.logs.String(), "can't decrypt") {
			t.Error("not logged")
		}
		wantProblem(t, r.check(t.Context()), ProblemSecretPropagating)
		r.row.set(nil, errors.New("the database is down"))
		for _, call := range []func(context.Context) error{r.call, r.check} {
			ce := problemOf(t, call(t.Context()), ProblemFailed)
			if !Temporary(ce) || AddPasswordMayHaveActed(ce) {
				t.Errorf("%+v", ce)
			}
		}
		if got := r.entra.take(); got != "new new new new" {
			t.Errorf("asked with %q", got)
		}
	})
}

// Callers at the same time share one token request for each client secret.
func TestConcurrentCallersFallBackOnce(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		r.entra.refuse(newValue, "7000215")
		var failed atomic.Int32
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() {
				if r.call(t.Context()) != nil {
					failed.Add(1)
				}
			})
		}
		wg.Wait()
		if failed.Load() != 0 || r.entra.take() != "new old" || r.fellBack() != 1 {
			t.Errorf("%d of 20 calls failed, %v fallbacks", failed.Load(), r.fellBack())
		}
	})
}

// A caller that gives up while falling back gets its own context's error.
func TestCancelledFallback(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		r.entra.refuse(newValue, "7000215")
		ctx, cancel := context.WithCancel(t.Context())
		finding := r.row.fallback(r.connection)
		creds := Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: newValue, Fallback: &Fallback{
			Connection: r.connection, Find: func(ctx context.Context) (*PreviousSecret, error) {
				cancel()
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}}
		if err := r.callWith(ctx, creds); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
		creds.Fallback = finding
		if err := r.callWith(t.Context(), creds); err != nil {
			t.Fatalf("the next call: %v", err)
		}
	})
}

// With random refusals, as propagation is, nothing fails.
func TestRandomRefusalsNeverShow(t *testing.T) {
	eachFallbackClient(t, func(t *testing.T, r *fallbackRig) {
		for i := range 100 {
			code := ""
			if i%3 != 0 {
				code = "7000215"
			}
			r.entra.refuse(newValue, code)
			if err := r.call(t.Context()); err != nil {
				t.Fatal(err)
			}
			// Past any token's use.
			r.clock.pass(2 * time.Hour)
		}
		if r.fellBack() != 66 {
			t.Errorf("%v fallbacks, want 66", r.fellBack())
		}
	})
}

// Organization admins are told that Lookout rotated the connection's client
// secret; Teams only that Entra doesn't accept it everywhere yet, unless it's
// their own Entra tenant's connection.
func TestPropagatingAdvice(t *testing.T) {
	e := &KeyVaultError{Problem: KeyVaultConnection, Connection: ProblemSecretPropagating}
	const told = "Lookout rotated to less than an hour ago"
	if got := ProblemSecretPropagating.Advice(); got != "Entra refused the client secret Lookout rotated to less than an hour ago. A new client secret can take a few minutes to be accepted everywhere; "+
		"Lookout keeps trying, with the previous one as well. If this is still shown after an hour, test the connection." || ProblemSecretPropagating.KeyVaultAdvice() != got {
		t.Errorf("advice = %q", got)
	}
	for who, advice := range map[string]string{
		"admins, of an Entra connection":     e.AdviceForAdmin("Contoso", "client"),
		"admins, of a Key Vault connection":  e.AdviceForAdminOfKeyVaultConnection("Writer", "tenant", "client"),
		"a Team, of its own Entra tenant's":  e.Advice(),
		"a Team, bound, of its own tenant's": e.AdviceForBound(),
	} {
		if !strings.Contains(advice, told) {
			t.Errorf("%s: %s", who, advice)
		}
	}
	for who, advice := range map[string]string{
		"a Team, of a Registered vault":    e.AdviceFor("Payments"),
		"a Team, of a chosen connection":   e.AdviceForChosen(false),
		"a Team, bound, of a chosen one's": e.AdviceForChosen(true),
	} {
		if strings.Contains(advice, "rotated") || strings.Contains(advice, "save it again") || !strings.Contains(advice, "everywhere yet") ||
			!strings.Contains(advice, "Ask an Organization admin to test that connection.") {
			t.Errorf("%s: %s", who, advice)
		}
	}
}

// Whatever a token endpoint, or a proxy, answers with the request it was sent,
// asking with either client secret, the log, at every level, and the errors hold
// neither, in any form, and are short.
func TestEchoedRequestsNeverLeak(t *testing.T) {
	const current, previous = "canary.cur~a+b/c=d&e%f<g", "canary.prv~a+b/c=d&e%f<g"
	for _, echo := range graphtest.EchoAnswers(t) {
		// The previous one is asked with only once the current one is refused.
		for _, which := range []string{current, previous} {
			t.Run(echo.Name+", of "+which[:10], func(t *testing.T) {
				echoed := 0
				answer := func(w http.ResponseWriter, r *http.Request) bool {
					_ = r.ParseForm()
					secret := r.PostForm.Get("client_secret")
					if which == previous && secret == current {
						w.WriteHeader(http.StatusUnauthorized)
						_, _ = fmt.Fprint(w, `{"error":"invalid_client","error_description":"AADSTS7000215: no"}`)
						return true
					}
					echoed++
					echo.Answer(w, url.Values{"client_id": {"x"}, "client_secret": {which}}.Encode())
					return true
				}
				s := graphtest.New(t, graphtest.ReadAll)
				s.OnToken(answer)
				logs := &syncWriter{b: &strings.Builder{}}
				// A logger that redacts nothing, unlike Lookout's.
				log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug - 100}))
				for connection, call := range map[string]func(c Credentials) []error{
					ConnectionEntra: func(c Credentials) []error {
						tg := NewGraphClient(GraphOptions{AuthorityURL: s.URL, GraphURL: s.URL + "/v1.0", Log: log}).Tenant(c)
						_, err := tg.Application(t.Context(), graphtest.Other)
						return []error{err, tg.CheckToken(t.Context())}
					},
					ConnectionKeyVault: func(c Credentials) []error {
						kv := NewKeyVaultClient(KeyVaultOptions{AuthorityURL: s.URL, TokenHTTPClient: &http.Client{}, Log: log}).Tenant(c)
						_, err := kv.Check(t.Context(), testVaultURI, "x")
						return []error{err, kv.CheckToken(t.Context())}
					},
				} {
					row := &previousRow{prev: &PreviousSecret{ClientSecret: previous, UsableFor: time.Hour}}
					for _, err := range call(Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: current, Fallback: row.fallback(connection)}) {
						if err == nil {
							t.Fatalf("%s: no error", connection)
						}
						log.Error("failed", "error", err)
						text := fmt.Sprintf("%v %+v %#v", err, err, err)
						for e := err; e != nil; e = errors.Unwrap(e) {
							text += fmt.Sprintf(" %v %+v", e, e)
						}
						noEcho(t, connection+"'s error", text, current, previous)
						if len(err.Error()) > 1500 {
							t.Errorf("%s's error is %d bytes", connection, len(err.Error()))
						}
					}
				}
				logs.mu.Lock()
				defer logs.mu.Unlock()
				noEcho(t, "the log", logs.b.String(), current, previous)
				if logs.b.Len() > 16<<10 {
					t.Errorf("the log is %d bytes", logs.b.Len())
				}
				if echoed == 0 {
					t.Error("nothing was echoed")
				}
			})
		}
	}
}

func noEcho(t *testing.T, what, text string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if form := graphtest.Leaked(text, s); form != "" {
			t.Errorf("%s holds a client secret, %s: %.300s", what, form, text)
		}
	}
}

// A lookup of the previous client secret that hangs is given up on, so it never
// holds a token request, and those that share it, for long.
func TestFindIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := TokenRequest{
			Current: newValue, Now: time.Now,
			fake: func(logging.Secret) (*oauth2.Token, error) {
				return nil, &ConnectionError{Problem: ProblemInvalidSecret}
			},
			Fallback: &Fallback{Connection: ConnectionEntra, Find: func(ctx context.Context) (*PreviousSecret, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}},
		}
		start := time.Now()
		_, err := r.Token(t.Context())
		if ProblemOf(err) != ProblemFailed || time.Since(start) != findTimeout {
			t.Errorf("%v after %s", err, time.Since(start))
		}
	})
}

// When a fallback's token stops being used is by the wall clock: the monotonic
// one stops while the host is suspended.
func TestFallbackTokensUseEndsByTheWallClock(t *testing.T) {
	row := &previousRow{prev: &PreviousSecret{ClientSecret: oldValue, UsableFor: time.Hour}}
	tok, err := TokenRequest{
		Current: newValue, Now: time.Now, Fallback: row.fallback(ConnectionEntra),
		fake: func(secret logging.Secret) (*oauth2.Token, error) {
			if secret == newValue {
				return nil, &ConnectionError{Problem: ProblemInvalidSecret}
			}
			return &oauth2.Token{}, nil
		},
	}.Token(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if tok.UseBefore.IsZero() || strings.Contains(tok.UseBefore.String(), "m=") {
		t.Errorf("UseBefore = %s", tok.UseBefore)
	}
}

// Graph's answers never take a call, or its token, anywhere else: not to another
// host, nor to another port of the same one, which Go would send the token to.
func TestGraphRedirectsArentFollowed(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("a redirect was followed: %s %s, with a token: %t", r.Method, r.URL, r.Header.Get("Authorization") != "")
	}))
	t.Cleanup(elsewhere.Close)
	for _, status := range []int{301, 302, 303, 307, 308} {
		s := graphtest.New(t, graphtest.ReadWriteAll)
		s.OnGraph(func(w http.ResponseWriter, r *http.Request) bool {
			http.Redirect(w, r, elsewhere.URL+"/canary", status)
			return true
		})
		tg := NewGraphClient(GraphOptions{AuthorityURL: s.URL, GraphURL: s.URL + "/v1.0"}).Tenant(Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: "x"})
		_, err := tg.Application(t.Context(), graphtest.Other)
		_, postErr := tg.AddPassword(t.Context(), graphtest.Other, "Lookout", time.Now().Add(time.Hour))
		for _, err := range []error{err, postErr} {
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("a redirect (HTTP %d)", status)) || strings.Contains(err.Error(), "canary") {
				t.Errorf("%d: %v", status, err)
			}
		}
	}
}

// wantNoEcho fails the test if err, printed any way a caller or a log might, or
// what it wraps, holds a client secret, or is long.
func wantNoEcho(t *testing.T, what string, err error, secrets ...string) {
	t.Helper()
	if err == nil {
		return
	}
	var logs strings.Builder
	slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug - 100})).Error("failed", "error", err)
	text := fmt.Sprintf("%v %+v %#v %q %s", err, err, err, err, logs.String())
	for e := err; e != nil; e = errors.Unwrap(e) {
		text += fmt.Sprintf(" %v %+v %#v", e, e, e)
	}
	noEcho(t, what, text, secrets...)
	if len(err.Error()) > 1500 {
		t.Errorf("%s is %d bytes", what, len(err.Error()))
	}
}

// Whatever a vault, or a proxy before it, answers a set with, its error holds
// nothing of the generated client secret that was set, and the problem is as it
// was. That's so of a value with characters that need escaping, and of one
// shaped like an error code, which Entra's aren't, but Lookout mustn't rely on.
func TestVaultEchoesNeverLeak(t *testing.T) {
	for shape, value := range map[string]string{"escaped": "canary.gen~a+b/c=d&e%f<g", "like a code": "canaryVaultEcho_Value123456"} {
		if (tokenerr.SafeCode(value) != "") != (shape == "like a code") {
			t.Fatalf("%q isn't %s", value, shape)
		}
		for _, echo := range graphtest.VaultEchoAnswers(t) {
			t.Run(shape+"/"+echo.Name, func(t *testing.T) {
				f := newFakeVaultServer(t)
				f.handle = func(w http.ResponseWriter, _ *http.Request) {
					echo.Answer(w, url.Values{"client_secret": {value}}.Encode())
				}
				kv := f.client(KeyVaultOptions{})
				wantNoEcho(t, "the error", kv.SetSecret(t.Context(), testVaultURI, "x", logging.Secret(value), time.Now().Add(time.Hour), nil), value)
				if len(f.bodies) == 0 || graphtest.Leaked(f.bodies[0], value) == "" {
					t.Error("the vault never saw the value")
				}
				// A read sends no value, only its token: no answer that isn't one
				// reaches its error either.
				for _, p := range []string{"a malformed", "a redirect", "a 307", "an answer"} {
					if strings.HasPrefix(echo.Name, p) {
						_, err := kv.Check(t.Context(), testVaultURI, "x")
						wantNoEcho(t, "a read's error", err, value)
					}
				}
			})
		}
	}
}

// A set's failures keep their problem, and the codes that say why.
func TestVaultSetKeepsDiagnostics(t *testing.T) {
	for name, tc := range map[string]struct {
		handle  http.HandlerFunc
		problem KeyVaultProblem
		says    string
	}{
		"RBAC":     {kvError(403, "Forbidden", "ForbiddenByRbac"), KeyVaultForbidden, "403 Forbidden/ForbiddenByRbac"},
		"firewall": {kvError(403, "Forbidden", "ForbiddenByFirewall"), KeyVaultFirewall, "403 Forbidden/ForbiddenByFirewall"},
		"token":    {kvError(401, "Unauthorized", "AKV10022"), KeyVaultConnection, "401 Unauthorized/AKV10022"},
		"deleted":  {kvError(409, "ObjectIsDeletedButRecoverable", ""), KeyVaultDeletedSecret, "409 ObjectIsDeletedButRecoverable/"},
		"server":   {kvError(500, "InternalServerError", ""), KeyVaultFailed, "500 InternalServerError/"},
		"another tenant's, by its message": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"Unauthorized","message":"AKV10032: Invalid issuer."}}`))
		}, KeyVaultWrongTenant, "401 Unauthorized/"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeVaultServer(t)
			f.handle = tc.handle
			err := f.client(KeyVaultOptions{}).SetSecret(t.Context(), testVaultURI, "x", "v", time.Now().Add(time.Hour), nil)
			var kv *KeyVaultError
			if !errors.As(err, &kv) || kv.Problem != tc.problem || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("%v, want %s saying %q", err, tc.problem, tc.says)
			}
		})
	}
}

// Whatever Microsoft Graph, or a proxy before it, answers addPassword with, its
// error holds nothing of the client secret it generated.
func TestAddPasswordEchoesNeverLeak(t *testing.T) {
	const value = "canary.gen~a+b/c=d&e%f<g"
	answers := graphtest.VaultEchoAnswers(t)
	for _, body := range []string{
		`{"keyId":"SECRET","secretText":"SECRET"}`, `{"keyId":"urn:SECRET","secretText":"SECRET"}`,
		`{"secretText":"SECRET","endDateTime":"SECRET"}`, `{"secretText":"SECRET","startDateTime":"SECRET"}`,
		`{"secretText":"SECRET","hint":{"v":"SECRET"}}`, `{"secretText":["SECRET"]}`, `{"secretText":"SECRET"`, `SECRET`,
	} {
		answers = append(answers, graphtest.EchoAnswer{Name: "a 200 of " + body, Answer: func(w http.ResponseWriter, form string) {
			form, _ = url.QueryUnescape(form)
			_, secret, _ := strings.Cut(form, "client_secret=")
			_, _ = fmt.Fprint(w, strings.ReplaceAll(body, "SECRET", secret))
		}})
	}
	for _, echo := range answers {
		t.Run(echo.Name, func(t *testing.T) {
			s := graphtest.New(t, graphtest.ReadWriteAll)
			s.OnGraph(func(w http.ResponseWriter, _ *http.Request) bool {
				echo.Answer(w, url.Values{"client_secret": {value}}.Encode())
				return true
			})
			g := NewGraphClient(GraphOptions{AuthorityURL: s.URL, GraphURL: s.URL + "/v1.0", sleep: func(context.Context, time.Duration) error { return nil }})
			_, err := g.Tenant(Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: "x"}).
				AddPassword(t.Context(), graphtest.Other, "Lookout", time.Now().Add(time.Hour))
			if err == nil {
				t.Fatal("no error")
			}
			wantNoEcho(t, "the error", err, value)
		})
	}
}
