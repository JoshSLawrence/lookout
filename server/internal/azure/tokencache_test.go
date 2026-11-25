package azure

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/oauth2"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure/graphtest"
)

// testClock is a clock that stands still until tests move it on.
type testClock struct {
	start time.Time
	ahead atomic.Int64
}

func (c *testClock) now() time.Time { return c.start.Add(time.Duration(c.ahead.Load())) }

func (c *testClock) pass(d time.Duration) { c.ahead.Add(int64(d)) }

// tokenRig is a GraphClient of its own, as each process has, on s.
type tokenRig struct {
	clock *testClock
	tg    TenantGraph
	slept *[]time.Duration
}

func newTokenRig(s *graphtest.Server) tokenRig {
	clock := &testClock{start: time.Now()}
	var slept []time.Duration
	g := NewGraphClient(GraphOptions{
		AuthorityURL: s.URL, GraphURL: s.URL + "/v1.0", MaxRetries: 2, Now: clock.now,
		sleep: func(_ context.Context, d time.Duration) error {
			slept = append(slept, d)
			return nil
		},
	})
	return tokenRig{clock: clock, slept: &slept,
		tg: g.Tenant(Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: "s3cret"})}
}

func (r tokenRig) addPassword(ctx context.Context) error {
	_, err := r.tg.AddPassword(ctx, graphtest.Other, "Lookout: x", time.Now().Add(time.Hour))
	return err
}

// prime gets the cached token, with a read.
func (r tokenRig) prime(t *testing.T) {
	t.Helper()
	if _, err := r.tg.Application(t.Context(), graphtest.Other); err != nil {
		t.Fatal(err)
	}
}

// await receives from ch, failing the test rather than blocking for ever.
func await[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("still waiting for %s", what)
		panic("unreachable")
	}
}

// gate is a channel that's closed by open, and by the test's end if not
// before, so a handler waiting on it never blocks the server's shutdown.
func gate(t *testing.T) (ch <-chan struct{}, open func()) {
	c := make(chan struct{})
	var once sync.Once
	open = func() { once.Do(func() { close(c) }) }
	t.Cleanup(open)
	return c, open
}

// requireRefused fails the test unless err is Graph's refusal, as Lookout
// reports it.
func requireRefused(t *testing.T, err error, status int) {
	t.Helper()
	var ge *GraphError
	if ProblemOf(err) != ProblemConsentMissing || !errors.As(err, &ge) || ge.Status != status {
		t.Fatalf("err = %v, want consent_missing for Graph's %d", err, status)
	}
}

func requireCounts(t *testing.T, s *graphtest.Server, tokens, graph int) {
	t.Helper()
	if s.TokenRequests() != tokens || len(s.Requests()) != graph {
		t.Fatalf("%d token requests and %d Graph requests, want %d and %d: %+v", s.TokenRequests(), len(s.Requests()), tokens, graph, s.Requests())
	}
}

// A connection that goes from Owned-only to Tenant-wide rotates the client
// secrets of an app registration it doesn't own, in api and in worker, each
// with a cached token from before, and neither restarted. AddPassword, which
// is retried, creates one client secret.
func TestWidenedGrantLetsTheNextRotationWork(t *testing.T) {
	s := graphtest.New(t, graphtest.ReadAll, graphtest.ReadWriteMine)
	processes := []tokenRig{newTokenRig(s), newTokenRig(s)}
	for _, p := range processes {
		requireRefused(t, p.addPassword(t.Context()), http.StatusForbidden)
	}
	s.Grant(graphtest.ReadWriteAll)
	for i, p := range processes {
		p.clock.pass(renewRefusedAfter + time.Nanosecond)
		if err := p.addPassword(t.Context()); err != nil {
			t.Fatalf("process %d, after the grant: %v", i, err)
		}
		if s.Passwords() != i+1 {
			t.Fatalf("process %d: addPassword acted %d times in all, want %d", i, s.Passwords(), i+1)
		}
		if err := p.tg.RemovePassword(t.Context(), graphtest.Other, graphtest.Other); err != nil {
			t.Fatal(err)
		}
		if len(*p.slept) != 0 {
			t.Errorf("process %d waited %v before it retried", i, *p.slept)
		}
	}
	// Each: refused, refused again, retried with a new token, and the
	// removal with that one.
	requireCounts(t, s, 4, 8)
}

// A connection that goes from no permissions to some recovers in every call,
// with one retry each.
func TestGrantReachesEveryCall(t *testing.T) {
	for name, call := range map[string]func(ctx context.Context, tg TenantGraph) error{
		"Permissions": func(ctx context.Context, tg TenantGraph) error {
			p, err := tg.Permissions(ctx)
			if err == nil && p.WriteMode != WriteModeTenantWide {
				return fmt.Errorf("write mode = %s", p.WriteMode)
			}
			return err
		},
		"ApplicationsDelta, full": func(ctx context.Context, tg TenantGraph) error {
			d, err := tg.ApplicationsDelta(ctx, "")
			if err == nil && len(d.Changed) != 2 {
				return fmt.Errorf("%d app registrations", len(d.Changed))
			}
			return err
		},
		"ApplicationsDelta, from a delta link": func(ctx context.Context, tg TenantGraph) error {
			base := tg.(*graphTenant).g.opts.GraphURL
			d, err := tg.ApplicationsDelta(ctx, base+"/applications/delta?$deltatoken=1")
			if err == nil && (len(d.Changed) != 1 || d.DeltaLink == "") {
				return fmt.Errorf("delta = %+v", d)
			}
			return err
		},
		"Application": func(ctx context.Context, tg TenantGraph) error {
			_, err := tg.Application(ctx, graphtest.Other)
			return err
		},
		"ApplicationByAppID": func(ctx context.Context, tg TenantGraph) error {
			_, err := tg.ApplicationByAppID(ctx, graphtest.Other)
			return err
		},
		"Owners": func(ctx context.Context, tg TenantGraph) error {
			_, err := tg.Owners(ctx, graphtest.Owned)
			return err
		},
		"AllOwners": func(ctx context.Context, tg TenantGraph) error {
			_, err := tg.AllOwners(ctx)
			return err
		},
		"HasServicePrincipal": func(ctx context.Context, tg TenantGraph) error {
			_, err := tg.HasServicePrincipal(ctx, graphtest.ClientID)
			return err
		},
		"PasswordLifetime": func(ctx context.Context, tg TenantGraph) error {
			pl, err := tg.PasswordLifetime(ctx)
			if err == nil && pl.Status != PasswordLifetimeSet {
				// It reports a refusal as a policy it can't read.
				return &ConnectionError{Problem: ProblemConsentMissing}
			}
			return err
		},
		"AddPassword": func(ctx context.Context, tg TenantGraph) error {
			_, err := tg.AddPassword(ctx, graphtest.Other, "Lookout: x", time.Now().Add(time.Hour))
			return err
		},
		"RemovePassword": func(ctx context.Context, tg TenantGraph) error {
			return tg.RemovePassword(ctx, graphtest.Other, graphtest.Other)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := graphtest.New(t)
			r := newTokenRig(s)
			if err := call(t.Context(), r.tg); ProblemOf(err) != ProblemConsentMissing {
				t.Fatalf("without permissions: %v", err)
			}
			requireCounts(t, s, 1, 1)
			s.Grant(graphtest.ReadWriteAll, graphtest.ReadPolicy)
			r.clock.pass(2 * time.Minute)
			if err := call(t.Context(), r.tg); err != nil {
				t.Fatalf("after the grant: %v", err)
			}
			if s.TokenRequests() != 2 {
				t.Errorf("token requests = %d, want 2", s.TokenRequests())
			}
			for i, q := range s.Requests() {
				wantToken, wantRefused := 2, false
				if i < 2 {
					wantToken, wantRefused = 1, true
				}
				if q.Token != wantToken || refused(q.Status) != wantRefused {
					t.Errorf("request %d = %+v, want token %d, refused %v", i, q, wantToken, wantRefused)
				}
			}
			if first, second := s.Requests()[1], s.Requests()[2]; first.Method != second.Method || first.Path != second.Path {
				t.Errorf("retried %+v as %+v", first, second)
			}
		})
	}
}

// A token Graph stops accepting partway through a paged query is renewed
// there: the page is asked for again, and those before it aren't.
func TestTokenRenewedBetweenPages(t *testing.T) {
	s := graphtest.New(t, graphtest.ReadAll)
	r := newTokenRig(s)
	s.OnGraph(func(_ http.ResponseWriter, q *http.Request) bool {
		if strings.Contains(q.URL.RawQuery, "$skiptoken") && s.TokenRequests() == 1 {
			s.Revoke()
			r.clock.pass(2 * time.Minute)
		}
		return false
	})
	d, err := r.tg.ApplicationsDelta(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Changed) != 2 || d.Changed[0].ObjectID != graphtest.Owned || d.Changed[1].ObjectID != graphtest.Other {
		t.Errorf("app registrations = %+v, want each once", d.Changed)
	}
	requireCounts(t, s, 2, 3)
	if q := s.Requests()[1]; q.Status != http.StatusUnauthorized {
		t.Errorf("the second page's first answer = %+v, want 401", q)
	}
}

// A refused token is renewed only once it's more than a minute old, so a
// permanent refusal costs at most a token request a minute.
func TestRefusedTokenIsRenewedOnlyWhenOld(t *testing.T) {
	for _, tc := range []struct {
		age           time.Duration
		tokens, graph int
	}{
		{0, 1, 2},
		{59 * time.Second, 1, 2},
		{time.Minute, 1, 2},
		{time.Minute + time.Nanosecond, 2, 3},
		{30 * time.Minute, 2, 3},
	} {
		t.Run(tc.age.String(), func(t *testing.T) {
			s := graphtest.New(t, graphtest.ReadAll, graphtest.ReadWriteMine)
			r := newTokenRig(s)
			requireRefused(t, r.addPassword(t.Context()), http.StatusForbidden)
			requireCounts(t, s, 1, 1)
			r.clock.pass(tc.age)
			requireRefused(t, r.addPassword(t.Context()), http.StatusForbidden)
			requireCounts(t, s, tc.tokens, tc.graph)
		})
	}
}

// A token's age counts from when Lookout got it, not from its first use or
// its last.
func TestTokenAgeCountsFromWhenItWasFetched(t *testing.T) {
	s := graphtest.New(t, graphtest.ReadAll, graphtest.ReadWriteMine)
	r := newTokenRig(s)
	for range 3 {
		if _, err := r.tg.Application(t.Context(), graphtest.Other); err != nil {
			t.Fatal(err)
		}
		r.clock.pass(25 * time.Second)
	}
	requireRefused(t, r.addPassword(t.Context()), http.StatusForbidden)
	requireCounts(t, s, 2, 5)
}

// A refusal that a new token doesn't end is reported as ever, after one
// retry, and the new token is kept: another refusal within a minute costs
// nothing more.
func TestPersistentRefusalIsRetriedOnce(t *testing.T) {
	t.Run("403", func(t *testing.T) {
		s := graphtest.New(t, graphtest.ReadAll, graphtest.ReadWriteMine)
		r := newTokenRig(s)
		requireRefused(t, r.addPassword(t.Context()), http.StatusForbidden)
		for i := range 2 {
			r.clock.pass(2 * time.Minute)
			err := r.addPassword(t.Context())
			requireRefused(t, err, http.StatusForbidden)
			if Temporary(err) || AddPasswordMayHaveActed(err) {
				t.Errorf("err = %v counts as temporary or unclear", err)
			}
			requireCounts(t, s, 2+i, 3+3*i)
			requireRefused(t, r.addPassword(t.Context()), http.StatusForbidden)
			requireCounts(t, s, 2+i, 4+3*i)
		}
		if s.Passwords() != 0 {
			t.Errorf("addPassword acted %d times", s.Passwords())
		}
	})
	t.Run("401", func(t *testing.T) {
		s := graphtest.New(t, graphtest.ReadAll)
		r := newTokenRig(s)
		s.OnGraph(func(http.ResponseWriter, *http.Request) bool { s.Revoke(); return false })
		for i, pass := range []time.Duration{0, 2 * time.Minute} {
			r.clock.pass(pass)
			_, err := r.tg.Application(t.Context(), graphtest.Other)
			requireRefused(t, err, http.StatusUnauthorized)
			requireCounts(t, s, 1+i, 1+2*i)
		}
	})
	// However long the retry itself takes, it isn't retried again.
	for name, call := range map[string]func(r tokenRig) error{
		"POST": func(r tokenRig) error { return r.addPassword(t.Context()) },
		"GET": func(r tokenRig) error {
			_, err := r.tg.Application(t.Context(), graphtest.Other)
			return err
		},
	} {
		t.Run("the new token grows old too, "+name, func(t *testing.T) {
			s := graphtest.New(t)
			r := newTokenRig(s)
			s.OnGraph(func(w http.ResponseWriter, _ *http.Request) bool {
				r.clock.pass(2 * time.Minute)
				if len(s.Requests()) < 2 {
					return false
				}
				// End a loop, rather than hang the test.
				w.WriteHeader(http.StatusBadRequest)
				return true
			})
			requireRefused(t, call(r), http.StatusForbidden)
			requireCounts(t, s, 2, 2)
		})
	}
}

// Throttling retries stay as they are around a renewed token: the renewal
// isn't one of them, waits for nothing and lengthens no backoff.
func TestRenewedTokenLeavesThrottlingRetriesAlone(t *testing.T) {
	for name, call := range map[string]func(r tokenRig) error{
		"POST": func(r tokenRig) error { return r.addPassword(t.Context()) },
		"GET": func(r tokenRig) error {
			_, err := r.tg.Application(t.Context(), graphtest.Other)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := graphtest.New(t, graphtest.ReadAll)
			r := newTokenRig(s)
			r.prime(t)
			s.Grant(graphtest.ReadWriteAll)
			s.Revoke()
			r.clock.pass(2 * time.Minute)
			var calls atomic.Int32
			s.OnGraph(func(w http.ResponseWriter, _ *http.Request) bool {
				if calls.Add(1) == 1 {
					return false
				}
				w.WriteHeader(http.StatusTooManyRequests)
				return true
			})
			err := call(r)
			var ge *GraphError
			if !errors.As(err, &ge) || ge.Status != http.StatusTooManyRequests {
				t.Fatalf("err = %v, want Graph's 429", err)
			}
			// Refused, then MaxRetries retries after the first throttled try.
			if calls.Load() != 4 || len(*r.slept) != 2 || (*r.slept)[0] != time.Second || (*r.slept)[1] != 2*time.Second {
				t.Errorf("%d requests, waits %v; want 4 and [1s 2s]", calls.Load(), *r.slept)
			}
			if s.TokenRequests() != 2 {
				t.Errorf("token requests = %d, want 2", s.TokenRequests())
			}
		})
	}
}

// Calls that Graph refuses at the same time, all with one token, share one
// new one.
func TestConcurrentRefusalsShareOneTokenRequest(t *testing.T) {
	const calls = 20
	s := graphtest.New(t, graphtest.ReadAll)
	r := newTokenRig(s)
	r.prime(t)
	s.Grant(graphtest.ReadWriteAll)
	r.clock.pass(2 * time.Minute)
	// None is refused until all have asked with the old token.
	var old atomic.Int32
	all := make(chan struct{})
	s.OnGraph(func(_ http.ResponseWriter, q *http.Request) bool {
		if q.Header.Get("Authorization") == "Bearer token-1" {
			if old.Add(1) == calls {
				close(all)
			}
			<-all
		}
		return false
	})
	var wg sync.WaitGroup
	errs := make([]error, calls)
	for i := range calls {
		wg.Go(func() { errs[i] = r.addPassword(t.Context()) })
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("call %d: %v", i, err)
		}
	}
	if s.Passwords() != calls {
		t.Errorf("addPassword acted %d times, want once for each of %d calls", s.Passwords(), calls)
	}
	requireCounts(t, s, 2, 1+2*calls)
}

// A call refused with an old token, after another call or Test connection
// already got a newer one, uses that one, and never drops it.
func TestLateRefusalKeepsTheNewerToken(t *testing.T) {
	for name, renew := range map[string]func(r tokenRig) error{
		"another call":    func(r tokenRig) error { return r.addPassword(t.Context()) },
		"Test connection": func(r tokenRig) error { return r.tg.CheckToken(t.Context()) },
	} {
		t.Run(name, func(t *testing.T) {
			s := graphtest.New(t, graphtest.ReadAll, graphtest.ReadWriteMine)
			r := newTokenRig(s)
			r.prime(t)
			s.Grant(graphtest.ReadWriteAll)
			r.clock.pass(2 * time.Minute)
			arrived := make(chan struct{})
			release, open := gate(t)
			s.OnGraph(func(_ http.ResponseWriter, q *http.Request) bool {
				if strings.HasSuffix(q.URL.Path, "/removePassword") && q.Header.Get("Authorization") == "Bearer token-1" {
					close(arrived)
					<-release
				}
				return false
			})
			late := make(chan error, 1)
			go func() { late <- r.tg.RemovePassword(t.Context(), graphtest.Other, graphtest.Other) }()
			await(t, "the late call's request", arrived)
			if err := renew(r); err != nil {
				t.Fatal(err)
			}
			open()
			if err := await(t, "the late call", late); err != nil {
				t.Fatalf("the late call: %v", err)
			}
			if err := r.addPassword(t.Context()); err != nil {
				t.Fatal(err)
			}
			if s.TokenRequests() != 2 {
				t.Errorf("token requests = %d, want 2: the newer token was dropped", s.TokenRequests())
			}
		})
	}
}

// Test connection's token replaces the cached one at once, whatever its age,
// so the permissions it reads, and the calls after it, use that token.
func TestCheckTokenReplacesTheCachedToken(t *testing.T) {
	s := graphtest.New(t)
	r := newTokenRig(s)
	if _, err := r.tg.Permissions(t.Context()); ProblemOf(err) != ProblemConsentMissing {
		t.Fatalf("without permissions: %v", err)
	}
	s.Grant(graphtest.ReadWriteAll)
	if err := r.tg.CheckToken(t.Context()); err != nil {
		t.Fatal(err)
	}
	p, err := r.tg.Permissions(t.Context())
	if err != nil || p.WriteMode != WriteModeTenantWide {
		t.Fatalf("after the grant: %s, %v", p.WriteMode, err)
	}
	if err := r.addPassword(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s.TokenRequests() != 2 {
		t.Errorf("token requests = %d, want 2", s.TokenRequests())
	}

	// A failed check leaves the cached token.
	s.OnToken(refuseToken)
	if err := r.tg.CheckToken(t.Context()); ProblemOf(err) != ProblemSecretExpired {
		t.Errorf("CheckToken = %v", err)
	}
	if err := r.addPassword(t.Context()); err != nil {
		t.Errorf("after a failed check: %v", err)
	}
}

// refuseToken answers a token request as Entra does when the client secret
// has expired.
func refuseToken(w http.ResponseWriter, _ *http.Request) bool {
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"AADSTS7000222: expired"}`))
	return true
}

// CheckToken asks Entra itself while another call waits for a token, rather
// than share that one, and the older token doesn't replace CheckToken's when
// it arrives.
func TestCheckTokenNeverSharesATokenRequest(t *testing.T) {
	s := graphtest.New(t, graphtest.ReadAll)
	r := newTokenRig(s)
	asked := make(chan struct{})
	release, open := gate(t)
	var first atomic.Bool
	first.Store(true)
	s.OnToken(func(http.ResponseWriter, *http.Request) bool {
		if first.Swap(false) {
			close(asked)
			<-release
		}
		return false
	})
	got := make(chan error, 1)
	go func() {
		_, err := r.tg.Application(t.Context(), graphtest.Other)
		got <- err
	}()
	await(t, "the call's token request", asked)
	if err := r.tg.CheckToken(t.Context()); err != nil {
		t.Fatal(err)
	}
	open()
	if err := await(t, "the call", got); err != nil {
		t.Fatal(err)
	}
	if _, err := r.tg.Application(t.Context(), graphtest.Other); err != nil {
		t.Fatal(err)
	}
	// The second token request was answered first, as token 1.
	if q := s.Requests(); len(q) != 2 || q[1].Token != 1 {
		t.Errorf("requests = %+v, want the last with CheckToken's token", q)
	}
	if s.TokenRequests() != 2 {
		t.Errorf("token requests = %d, want 2", s.TokenRequests())
	}
}

// When Entra refuses the new token, the call fails with Entra's answer, and
// Graph isn't asked again. The next call asks Entra again.
func TestRenewalThatEntraRefuses(t *testing.T) {
	s := graphtest.New(t, graphtest.ReadAll, graphtest.ReadWriteMine)
	r := newTokenRig(s)
	requireRefused(t, r.addPassword(t.Context()), http.StatusForbidden)
	s.Grant(graphtest.ReadWriteAll)
	r.clock.pass(2 * time.Minute)
	s.OnToken(refuseToken)
	err := r.addPassword(t.Context())
	if ProblemOf(err) != ProblemSecretExpired || AddPasswordMayHaveActed(err) {
		t.Fatalf("err = %v, want secret_expired, which didn't act", err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Errorf("the error leaks the client secret: %v", err)
	}
	requireCounts(t, s, 2, 2)
	s.OnToken(nil)
	if err := r.addPassword(t.Context()); err != nil {
		t.Fatalf("once Entra issues tokens again: %v", err)
	}
	requireCounts(t, s, 3, 3)
}

// A token request that fails for a passing reason, or that Entra never
// answers, means addPassword didn't act: Graph was never asked, or it refused
// the old token. It's still temporary, as the next try may work.
func TestTokenFailureMeansAddPasswordDidntAct(t *testing.T) {
	for name, fail := range map[string]func(w http.ResponseWriter, r *http.Request) bool{
		"503": func(w http.ResponseWriter, _ *http.Request) bool {
			w.WriteHeader(http.StatusServiceUnavailable)
			return true
		},
		"throttled": func(w http.ResponseWriter, _ *http.Request) bool {
			w.WriteHeader(http.StatusTooManyRequests)
			return true
		},
		"retry later": func(w http.ResponseWriter, _ *http.Request) bool {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"temporarily_unavailable","error_description":"AADSTS90033: later"}`))
			return true
		},
		"no answer": func(http.ResponseWriter, *http.Request) bool { panic(http.ErrAbortHandler) },
	} {
		for _, refusedFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, refused first %v", name, refusedFirst), func(t *testing.T) {
				s := graphtest.New(t, graphtest.ReadAll, graphtest.ReadWriteMine)
				r := newTokenRig(s)
				graph := 0
				if refusedFirst {
					r.prime(t)
					r.clock.pass(2 * time.Minute)
					graph = 2
				}
				s.OnToken(fail)
				err := r.addPassword(t.Context())
				if err == nil || AddPasswordMayHaveActed(err) || !Temporary(err) {
					t.Errorf("err = %v: may have acted %v, temporary %v; want false, true", err, AddPasswordMayHaveActed(err), Temporary(err))
				}
				if len(s.Requests()) != graph {
					t.Errorf("Graph requests = %+v, want %d", s.Requests(), graph)
				}
			})
		}
	}
	// A POST that Graph itself left unanswered, or failed, may have acted.
	for name, fail := range map[string]func(w http.ResponseWriter, r *http.Request) bool{
		"503": func(w http.ResponseWriter, _ *http.Request) bool {
			w.WriteHeader(http.StatusServiceUnavailable)
			return true
		},
		"no answer": func(http.ResponseWriter, *http.Request) bool { panic(http.ErrAbortHandler) },
	} {
		t.Run("Graph "+name, func(t *testing.T) {
			s := graphtest.New(t, graphtest.ReadWriteAll)
			s.OnGraph(fail)
			if err := newTokenRig(s).addPassword(t.Context()); !AddPasswordMayHaveActed(err) {
				t.Errorf("err = %v can't have acted", err)
			}
		})
	}
}

// A token request nobody waits for any more, which ends all the same, is
// never shared with the calls after it, and doesn't end the sharing of theirs.
func TestAbandonedTokenRequestIsNeverShared(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var release []chan struct{}
		tokens := &tokenCache{now: time.Now}
		fetch := func(context.Context) (*IssuedToken, error) {
			// It ignores its context, as one already answered does.
			n := len(release)
			release = append(release, make(chan struct{}))
			<-release[n]
			return nil, &ConnectionError{Problem: ProblemUnreachable, Err: fmt.Errorf("request %d", n+1)}
		}
		get := func(ctx context.Context) <-chan error {
			out := make(chan error, 1)
			go func() {
				_, err := tokens.get(ctx, fetch)
				out <- err
			}()
			synctest.Wait()
			return out
		}
		ctx, cancel := context.WithCancel(t.Context())
		a := get(ctx)
		cancel()
		if err := <-a; !errors.Is(err, context.Canceled) {
			t.Fatalf("A = %v, want context.Canceled", err)
		}
		b := get(t.Context())
		if len(release) != 2 {
			t.Fatalf("B shares the abandoned request: %d requests, want 2", len(release))
		}
		close(release[0])
		synctest.Wait()
		c := get(t.Context())
		if len(release) != 2 {
			t.Errorf("C doesn't share B's request: %d requests, want 2", len(release))
		}
		for _, r := range release[1:] {
			close(r)
		}
		for name, ch := range map[string]<-chan error{"B": b, "C": c} {
			if err := <-ch; err == nil || !strings.Contains(err.Error(), "request 2") {
				t.Errorf("%s = %v, want the second request's failure", name, err)
			}
		}
	})
}

// A token Entra gives no expiry isn't used again.
func TestTokenWithoutAnExpiryIsNotReused(t *testing.T) {
	asked := 0
	tokens := &tokenCache{now: time.Now}
	fetch := func(context.Context) (*IssuedToken, error) {
		asked++
		return &IssuedToken{Token: &oauth2.Token{AccessToken: "token"}}, nil
	}
	for range 2 {
		if tok, err := tokens.get(t.Context(), fetch); err != nil || tok.accessToken != "token" {
			t.Fatal(tok, err)
		}
	}
	if asked != 2 {
		t.Errorf("token requests = %d, want 2", asked)
	}
}

// Calls that share a token request stop waiting when their own contexts end,
// without failing the others.
func TestTokenRequestOutlivesOneCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		asked := 0
		tokens := &tokenCache{now: time.Now}
		fetch := func(ctx context.Context) (*IssuedToken, error) {
			asked++
			select {
			case <-release:
				return &IssuedToken{Token: &oauth2.Token{AccessToken: "token"}}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		get := func(ctx context.Context) <-chan error {
			out := make(chan error, 1)
			go func() {
				_, err := tokens.get(ctx, fetch)
				out <- err
			}()
			synctest.Wait()
			return out
		}
		first, second := get(ctx), get(t.Context())
		cancel()
		synctest.Wait()
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Errorf("the cancelled call: %v, want context.Canceled", err)
		}
		close(release)
		if err := <-second; err != nil {
			t.Errorf("the other call: %v", err)
		}
		if asked != 1 {
			t.Errorf("token requests = %d, want 1", asked)
		}
	})
}

// Calls that share a token request share its failure too.
func TestConcurrentRefusalsShareOneFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		asked := 0
		tokens := &tokenCache{now: time.Now}
		fetch := func(context.Context) (*IssuedToken, error) {
			asked++
			<-release
			return nil, &ConnectionError{Problem: ProblemUnreachable}
		}
		old := &cachedToken{fetchedAt: time.Now().Add(-time.Hour)}
		tokens.cached = old
		errs := make(chan error)
		for range 5 {
			go func() {
				if !tokens.refuse(old) {
					t.Error("an old token isn't worth renewing")
				}
				_, err := tokens.get(t.Context(), fetch)
				errs <- err
			}()
		}
		synctest.Wait()
		close(release)
		for range 5 {
			if err := <-errs; ProblemOf(err) != ProblemUnreachable {
				t.Errorf("err = %v, want unreachable", err)
			}
		}
		if asked != 1 {
			t.Errorf("token requests = %d, want 1", asked)
		}
	})
}

// A token request nobody waits for any more is stopped, and the next call
// makes its own. A cancelled call makes none.
func TestAbandonedTokenRequestIsStopped(t *testing.T) {
	s := graphtest.New(t, graphtest.ReadAll)
	r := newTokenRig(s)
	asked, stopped := make(chan struct{}), make(chan struct{})
	end, _ := gate(t)
	s.OnToken(func(_ http.ResponseWriter, q *http.Request) bool {
		close(asked)
		select {
		case <-q.Context().Done():
			close(stopped)
		case <-end:
		}
		return true
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	got := make(chan error, 1)
	go func() {
		_, err := r.tg.Application(ctx, graphtest.Other)
		got <- err
	}()
	await(t, "the token request", asked)
	cancel()
	if err := await(t, "the cancelled call", got); !errors.Is(err, context.Canceled) {
		t.Errorf("the cancelled call: %v, want context.Canceled", err)
	}
	await(t, "the token request to stop", stopped)
	s.OnToken(nil)
	if _, err := r.tg.Application(ctx, graphtest.Other); !errors.Is(err, context.Canceled) {
		t.Errorf("a call with a context already cancelled: %v", err)
	}
	requireCounts(t, s, 1, 0)
	if _, err := r.tg.Application(t.Context(), graphtest.Other); err != nil {
		t.Fatalf("the next call: %v", err)
	}
	requireCounts(t, s, 2, 1)
}

// A token is renewed shortly before it expires, with no refusal.
func TestTokenIsRenewedBeforeItExpires(t *testing.T) {
	s := graphtest.New(t, graphtest.ReadAll)
	r := newTokenRig(s)
	for _, tc := range []struct {
		pass   time.Duration
		tokens int
	}{{0, 1}, {59 * time.Minute, 1}, {55 * time.Second, 2}} {
		r.clock.pass(tc.pass)
		if _, err := r.tg.Application(t.Context(), graphtest.Other); err != nil {
			t.Fatal(err)
		}
		if s.TokenRequests() != tc.tokens {
			t.Errorf("token requests = %d, want %d", s.TokenRequests(), tc.tokens)
		}
	}
	for _, q := range s.Requests() {
		if q.Status != http.StatusOK {
			t.Errorf("request = %+v", q)
		}
	}
}
