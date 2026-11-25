package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
)

var (
	operator = auth.FakeIdentities[0]
	member   = auth.FakeIdentities[1]
)

func checkCookieFlags(t *testing.T, c *http.Cookie, maxAge time.Duration) {
	t.Helper()
	if c == nil {
		t.Fatal("cookie not set")
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" {
		t.Errorf("cookie %s: HttpOnly=%v Secure=%v SameSite=%v Path=%q Domain=%q, want HttpOnly, Secure, SameSite=Lax, Path=/ and no Domain",
			c.Name, c.HttpOnly, c.Secure, c.SameSite, c.Path, c.Domain)
	}
	if c.MaxAge != int(maxAge/time.Second) {
		t.Errorf("cookie %s: Max-Age = %d, want %d", c.Name, c.MaxAge, int(maxAge/time.Second))
	}
}

func TestSignInAsPlatformOperator(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})

	callbackURL := h.startSignIn(h.client, "operator")
	checkCookieFlags(t, findCookie(h.lastLogin, signin.AttemptCookieName), signin.AttemptLifetime)
	if n := h.count("SELECT count(*) FROM sign_in_attempts"); n != 1 {
		t.Errorf("%d sign-in attempts stored, want 1", n)
	}

	cb := h.get(h.client, callbackURL)
	wantStatus(t, cb, http.StatusFound)
	if got := cb.Header.Get("Location"); got != h.base+"/" {
		t.Errorf("callback redirects to %q, want the app", got)
	}
	sc := findCookie(cb, session.CookieName)
	checkCookieFlags(t, sc, session.Lifetime)
	if c := findCookie(cb, signin.AttemptCookieName); c == nil || c.MaxAge >= 0 {
		t.Error("the callback didn't clear the sign-in attempt cookie")
	}
	if n := h.count("SELECT count(*) FROM sign_in_attempts"); n != 0 {
		t.Errorf("%d sign-in attempts left after use, want 0", n)
	}
	// Postgres holds only the token's hash.
	if n := h.count("SELECT count(*) FROM sessions WHERE token_hash = $1", session.Hash(sc.Value)); n != 1 {
		t.Errorf("%d sessions stored under the token's hash, want 1", n)
	}

	me, res := h.me(h.client)
	wantStatus(t, res, http.StatusOK)
	a := me.Account
	if a.EntraTenantId != operator.TenantID || a.EntraObjectId != operator.ObjectID || a.DisplayName != operator.DisplayName {
		t.Errorf("account = %+v, want %+v", a, operator)
	}
	if a.Email == nil || *a.Email != operator.Email || a.Username == nil || *a.Username != operator.Username {
		t.Errorf("email, username = %v, %v", a.Email, a.Username)
	}
	if time.Since(a.LastSignInAt) > time.Minute {
		t.Errorf("lastSignInAt = %v, want about now", a.LastSignInAt)
	}
	if !me.IsPlatformOperator {
		t.Error("isPlatformOperator = false for an Account in LOOKOUT_PLATFORM_OPERATORS")
	}
	if me.CsrfToken == "" {
		t.Error("csrfToken is empty")
	}
}

func TestSignInGateRejectsUnregisteredTenant(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	wantSignInError(t, h, h.signIn(h.client, "member"), signin.ReasonTenantNotRegistered)
	if n := h.count("SELECT count(*) FROM accounts"); n != 0 {
		t.Errorf("%d Accounts created by a rejected sign-in, want 0", n)
	}
	if _, res := h.me(h.client); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /me after a rejected sign-in: %d, want 401", res.StatusCode)
	}
}

func TestSignInRejectsPersonalAccounts(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	wantSignInError(t, h, h.signIn(h.client, "personal"), signin.ReasonPersonalAccount)
	if n := h.count("SELECT count(*) FROM accounts"); n != 0 {
		t.Errorf("%d Accounts created, want 0", n)
	}
}

type allowTenant uuid.UUID

func (a allowTenant) AllowsSignIn(_ context.Context, tid uuid.UUID) (bool, error) {
	return tid == uuid.UUID(a), nil
}

func TestSignInGateAdmitsAllowedTenant(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{tenants: allowTenant(member.TenantID)})
	wantStatus(t, h.signIn(h.client, "member"), http.StatusFound)
	me, res := h.me(h.client)
	wantStatus(t, res, http.StatusOK)
	if me.Account.EntraObjectId != member.ObjectID || me.IsPlatformOperator {
		t.Errorf("me = %+v, want the member, not a Platform operator", me)
	}
}

// LOOKOUT_PLATFORM_OPERATORS is authoritative: taking an Account out of it
// revokes the role at that Account's next sign-in, and ends the sessions it
// started as a Platform operator.
func TestRemovingPlatformOperatorFromConfigRevokesTheRole(t *testing.T) {
	parallel(t)
	listed := []config.EntraIdentity{{TenantID: member.TenantID, ObjectID: member.ObjectID}}
	delisted := []config.EntraIdentity{}

	// signInAsOperator signs the member in while listed, and returns the
	// session cookie.
	signInAsOperator := func(t *testing.T, pool *pgxpool.Pool) *http.Cookie {
		t.Helper()
		h := newHarness(t, harnessOptions{pool: pool, operators: listed})
		cb := h.signIn(h.client, "member")
		wantStatus(t, cb, http.StatusFound)
		if me, _ := h.me(h.client); !me.IsPlatformOperator {
			t.Fatal("a listed Account isn't a Platform operator")
		}
		return findCookie(cb, session.CookieName)
	}
	// wantSessionEnded checks that an old session cookie no longer works.
	wantSessionEnded := func(t *testing.T, h *harness, old *http.Cookie) {
		t.Helper()
		b := newBrowser(t, h.srv)
		b.Jar.SetCookies(mustURL(t, h.base), []*http.Cookie{session.Cookie(old.Name, old.Value, time.Hour)})
		if _, res := h.me(b); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("the session started as a Platform operator still works: GET /me %d", res.StatusCode)
		}
	}
	isOperatorInDB := func(t *testing.T, h *harness) bool {
		t.Helper()
		return h.count(`SELECT count(*) FROM accounts WHERE entra_object_id = $1 AND is_config_platform_operator`, member.ObjectID) == 1
	}

	t.Run("and the tenant still lets them in", func(t *testing.T) {
		pool := dbtest.Pool(t)
		old := signInAsOperator(t, pool)

		h := newHarness(t, harnessOptions{pool: pool, operators: delisted, tenants: allowTenant(member.TenantID)})
		wantStatus(t, h.signIn(h.client, "member"), http.StatusFound)
		me, res := h.me(h.client)
		wantStatus(t, res, http.StatusOK)
		if me.IsPlatformOperator {
			t.Error("isPlatformOperator = true after the Account was removed from LOOKOUT_PLATFORM_OPERATORS")
		}
		wantSessionEnded(t, h, old)
		if n := h.count(`SELECT count(*) FROM sessions`); n != 1 {
			t.Errorf("%d sessions, want only the new one", n)
		}
	})

	t.Run("and the gate then rejects them", func(t *testing.T) {
		pool := dbtest.Pool(t)
		old := signInAsOperator(t, pool)

		h := newHarness(t, harnessOptions{pool: pool, operators: delisted})
		wantSignInError(t, h, h.signIn(h.client, "member"), signin.ReasonTenantNotRegistered)
		if isOperatorInDB(t, h) {
			t.Error("a rejected sign-in left the Platform operator role in place")
		}
		wantSessionEnded(t, h, old)
	})

	t.Run("listed Accounts keep it", func(t *testing.T) {
		pool := dbtest.Pool(t)
		old := signInAsOperator(t, pool)

		h := newHarness(t, harnessOptions{pool: pool, operators: listed})
		wantStatus(t, h.signIn(h.client, "member"), http.StatusFound)
		if !isOperatorInDB(t, h) {
			t.Error("signing in again took the role away from a listed Account")
		}
		b := newBrowser(t, h.srv)
		b.Jar.SetCookies(mustURL(t, h.base), []*http.Cookie{session.Cookie(old.Name, old.Value, time.Hour)})
		if _, res := h.me(b); res.StatusCode != http.StatusOK {
			t.Errorf("signing in again ended a listed Account's other session: GET /me %d", res.StatusCode)
		}
	})
}

func TestSignInAgainUpdatesAccountAndReplacesSession(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	wantStatus(t, h.signIn(h.client, "operator"), http.StatusFound)
	first, _ := h.me(h.client)
	h.exec(`UPDATE accounts SET last_sign_in_at = now() - interval '1 day', display_name = 'Stale'`)

	wantStatus(t, h.signIn(h.client, "operator"), http.StatusFound)
	second, res := h.me(h.client)
	wantStatus(t, res, http.StatusOK)
	if second.Account.Id != first.Account.Id {
		t.Errorf("second sign-in created Account %s, want the same Account %s", second.Account.Id, first.Account.Id)
	}
	if second.Account.DisplayName != operator.DisplayName || time.Since(second.Account.LastSignInAt) > time.Minute {
		t.Errorf("Account wasn't refreshed: %+v", second.Account)
	}
	if n := h.count("SELECT count(*) FROM sessions"); n != 1 {
		t.Errorf("%d sessions after signing in twice in one browser, want 1", n)
	}
}

func TestSignInRejectsTamperedOrStaleAttempts(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})

	t.Run("state mismatch", func(t *testing.T) {
		u, _ := url.Parse(h.startSignIn(h.client, "operator"))
		q := u.Query()
		q.Set("state", "forged")
		u.RawQuery = q.Encode()
		wantSignInError(t, h, h.get(h.client, u.String()), signin.ReasonExpired)
	})

	t.Run("callback in another browser", func(t *testing.T) {
		// Login CSRF: an attacker's callback URL must not sign a victim in.
		// The victim's browser has no attempt cookie, as when sign-in
		// started at another address.
		target := h.startSignIn(h.client, "operator")
		victim := newBrowser(t, h.srv)
		wantSignInError(t, h, h.get(victim, target), signin.ReasonAttemptCookieMissing)
		if !strings.Contains(h.logs.String(), "no sign-in attempt cookie") {
			t.Errorf("the API didn't log the missing attempt cookie:\n%s", h.logs)
		}
	})

	t.Run("reused attempt", func(t *testing.T) {
		target := h.startSignIn(h.client, "operator")
		cookie := findAttemptCookie(t, h)
		wantStatus(t, h.get(h.client, target), http.StatusFound)
		replay := newBrowser(t, h.srv)
		replay.Jar.SetCookies(mustURL(t, h.base), []*http.Cookie{cookie})
		wantSignInError(t, h, h.get(replay, target), signin.ReasonExpired)
	})

	t.Run("expired attempt", func(t *testing.T) {
		target := h.startSignIn(h.client, "operator")
		h.exec(`UPDATE sign_in_attempts SET expires_at = now() - interval '1 second'`)
		wantSignInError(t, h, h.get(h.client, target), signin.ReasonExpired)
	})

	t.Run("cancelled at the identity provider", func(t *testing.T) {
		h.get(h.client, "/api/v1/auth/login")
		res := h.get(h.client, "/api/v1/auth/callback?error=access_denied&error_description=The+user+cancelled")
		wantSignInError(t, h, res, signin.ReasonCancelled)
	})

	t.Run("no code", func(t *testing.T) {
		u, _ := url.Parse(h.startSignIn(h.client, "operator"))
		q := u.Query()
		q.Del("code")
		u.RawQuery = q.Encode()
		wantSignInError(t, h, h.get(h.client, u.String()), signin.ReasonFailed)
	})
}

func findAttemptCookie(t *testing.T, h *harness) *http.Cookie {
	t.Helper()
	for _, c := range h.client.Jar.Cookies(mustURL(t, h.base)) {
		if c.Name == signin.AttemptCookieName {
			return session.Cookie(c.Name, c.Value, time.Hour)
		}
	}
	t.Fatal("no sign-in attempt cookie in the jar")
	return nil
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// unavailableIDP fails like Entra does when it can't be reached.
type unavailableIDP struct{}

func (unavailableIDP) AuthCodeURL(context.Context, auth.AuthRequest) (string, error) {
	return "", fmt.Errorf("%w: test", auth.ErrUnavailable)
}

func (unavailableIDP) Exchange(context.Context, string, string, string) (auth.Identity, error) {
	return auth.Identity{}, errors.New("unreachable")
}

// guestIDP sends the browser straight back with a code, and then finds the
// ID token is a guest's.
type guestIDP struct{ callback string }

func (g guestIDP) AuthCodeURL(_ context.Context, req auth.AuthRequest) (string, error) {
	return g.callback + "?" + url.Values{"code": {"guest-code"}, "state": {req.State}}.Encode(), nil
}

func (guestIDP) Exchange(context.Context, string, string, string) (auth.Identity, error) {
	return auth.Identity{}, fmt.Errorf("%w: test", auth.ErrGuestAccount)
}

func TestSignInRejectsGuestTokens(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{identity: func(cfg config.Config) auth.IdentityProvider {
		return guestIDP{callback: cfg.SignInRedirectURI()}
	}})
	login := h.get(h.client, "/api/v1/auth/login")
	wantStatus(t, login, http.StatusFound)
	wantSignInError(t, h, h.get(h.client, login.Header.Get("Location")), signin.ReasonGuestAccount)
	if n := h.count("SELECT count(*) FROM accounts"); n != 0 {
		t.Errorf("%d Accounts created from a guest token, want 0", n)
	}
}

func TestSignInWhenEntraIsUnreachable(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{identity: func(config.Config) auth.IdentityProvider { return unavailableIDP{} }})
	wantSignInError(t, h, h.get(h.client, "/api/v1/auth/login"), signin.ReasonUnavailable)
}

func TestFakeSignInPageOnlyInFakeMode(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{identity: func(config.Config) auth.IdentityProvider { return unavailableIDP{} }})
	res := h.get(h.client, "/api/v1/auth/fake/authorize?state=s&nonce=n&code_challenge_method=S256&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM")
	wantStatus(t, res, http.StatusNotFound)
}

func TestFakeSignInPageValidatesTheRequest(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	for _, query := range []string{
		"state=s&nonce=n&code_challenge_method=plain&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
		"state=s&nonce=n&code_challenge_method=S256&code_challenge=short",
		"nonce=n&code_challenge_method=S256&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
	} {
		wantStatus(t, h.get(h.client, "/api/v1/auth/fake/authorize?"+query), http.StatusBadRequest)
	}
	page := h.get(h.client, "/api/v1/auth/fake/authorize?state=s&nonce=n&code_challenge_method=S256&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM")
	wantStatus(t, page, http.StatusOK)
	if csp := page.Header.Get("Content-Security-Policy"); csp == "" {
		t.Error("the fake sign-in page has no Content-Security-Policy")
	}
}

// Sign-in must start on the public base URL's host, or the attempt cookie
// is on a host the callback never reaches. Whatever the Host header says,
// GET /auth/login elsewhere redirects only to the configured public base
// URL, keeping just the query, and marks it moved=1.
func TestSignInMovesToThePublicHost(t *testing.T) {
	t.Parallel()
	const public = "https://lookout.contoso.example"
	h := httpapi.NewHandler(&httpapi.Server{
		Version:       "1.2.3",
		Log:           slog.New(slog.DiscardHandler),
		PublicBaseURL: public,
	})
	for _, tc := range []struct {
		name, host, target, wantQuery string
		header                        http.Header
	}{
		{name: "loopback address", host: "127.0.0.1:8080"},
		{name: "localhost", host: "localhost"},
		{name: "another host", host: "evil.example"},
		{name: "public host as a prefix", host: "lookout.contoso.example.evil.example"},
		{name: "public host as a suffix", host: "evil-lookout.contoso.example"},
		{name: "public host as userinfo", host: "lookout.contoso.example@evil.example"},
		{name: "public host after a slash", host: "evil.example/lookout.contoso.example"},
		{name: "public host after a fragment", host: "evil.example#lookout.contoso.example"},
		{name: "public host with a trailing dot", host: "lookout.contoso.example."},
		{name: "no host", host: ""},
		{
			name: "forwarded headers naming the public host", host: "evil.example",
			header: http.Header{"X-Forwarded-Host": {"lookout.contoso.example"}, "Forwarded": {"host=lookout.contoso.example"}},
		},
		{name: "keeps the query", host: "127.0.0.1", target: "/api/v1/auth/login?returnTo=%2Fo%2Fcontoso", wantQuery: "moved=1&returnTo=%2Fo%2Fcontoso"},
		{name: "keeps an absolute URL only as a query value", host: "127.0.0.1", target: "/api/v1/auth/login?returnTo=https://evil.example/", wantQuery: "moved=1&returnTo=https%3A%2F%2Fevil.example%2F"},
		{name: "a marker other than 1 still moves", host: "evil.example", target: "/api/v1/auth/login?moved=true", wantQuery: "moved=1"},
		{name: "an empty marker still moves", host: "evil.example", target: "/api/v1/auth/login?moved=", wantQuery: "moved=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := tc.target
			if target == "" {
				target = "/api/v1/auth/login"
			}
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
			req.Host = tc.host
			maps.Copy(req.Header, tc.header)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusFound {
				t.Fatalf("status %d, want 302\n%s", rec.Code, rec.Body)
			}
			wantQuery := tc.wantQuery
			if wantQuery == "" {
				wantQuery = "moved=1"
			}
			want := public + "/api/v1/auth/login?" + wantQuery
			if got := rec.Header().Get("Location"); got != want {
				t.Errorf("Location = %q, want %q", got, want)
			}
			if c := rec.Result().Cookies(); len(c) != 0 {
				t.Errorf("the redirect set cookies %v, want none: sign-in starts on the public host", c)
			}
		})
	}
}

// Only GET /auth/login moves. Other routes, such as GET /meta, which other
// services may call by any name, answer on every host.
func TestOnlySignInMovesToThePublicHost(t *testing.T) {
	t.Parallel()
	h := httpapi.NewHandler(&httpapi.Server{
		Version:       "1.2.3",
		Log:           slog.New(slog.DiscardHandler),
		PublicBaseURL: "https://lookout.contoso.example",
	})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/meta", nil)
	req.Host = "api:8081"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("GET /api/v1/meta on host api:8081: status %d, want 200", rec.Code)
	}
}

// On the public host, sign-in starts whatever the port or letter case, since
// cookies ignore the port, and a proxy in front may drop it.
func TestSignInStartsOnThePublicHostOnAnyPort(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	for _, host := range []string{"127.0.0.1", "127.0.0.1:1"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, h.base+"/api/v1/auth/login", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		res, err := h.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusFound {
			t.Fatalf("Host %s: status %d, want 302", host, res.StatusCode)
		}
		if loc := res.Header.Get("Location"); !strings.Contains(loc, "/api/v1/auth/fake/authorize?") {
			t.Errorf("Host %s: Location = %q, want the fake sign-in page", host, loc)
		}
		var attempt bool
		for _, c := range res.Cookies() {
			attempt = attempt || c.Name == signin.AttemptCookieName
		}
		if !attempt {
			t.Errorf("Host %s: no sign-in attempt cookie", host)
		}
	}
}

// loginVia sends GET target to the harness's API with the given Host, as a
// proxy in front of it would, and returns the 302.
func loginVia(t *testing.T, h *harness, host, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	req.Host = host
	req.Header.Set("X-Forwarded-Host", "evil.example")
	rec := httptest.NewRecorder()
	h.srv.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("Host %q, GET %s: status %d, want 302\n%s", host, target, rec.Code, rec.Body)
	}
	return rec
}

// Behind a proxy that rewrites Host, the redirect to the public base URL
// arrives on the wrong host again. The moved=1 marker stops it looping:
// sign-in starts anyway, and the API warns about the proxy.
func TestSignInBehindAHostRewritingProxyDoesNotLoop(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	// The proxy always sends this Host, whatever the browser asked for.
	const proxied = "lookout-web:8080"

	moved := loginVia(t, h, proxied, "/api/v1/auth/login").Header().Get("Location")
	if want := h.base + "/api/v1/auth/login?moved=1"; moved != want {
		t.Fatalf("Location = %q, want %q", moved, want)
	}

	second := loginVia(t, h, proxied, strings.TrimPrefix(moved, h.base))
	if loc := second.Header().Get("Location"); !strings.HasPrefix(loc, h.base+"/api/v1/auth/fake/authorize?") {
		t.Errorf("Location = %q, want the fake sign-in page: sign-in should start rather than loop", loc)
	}
	var attempt bool
	for _, c := range second.Result().Cookies() {
		attempt = attempt || c.Name == signin.AttemptCookieName
	}
	if !attempt {
		t.Error("no sign-in attempt cookie: sign-in didn't start")
	}
	if logs := h.logs.String(); !strings.Contains(logs, "rewriting the Host header") || !strings.Contains(logs, proxied) {
		t.Errorf("the API didn't warn about the Host-rewriting proxy, naming the Host:\n%s", logs)
	}
}

// Anyone can add the marker, but it only skips the redirect: sign-in then
// goes to the identity provider, under the public base URL, and never to
// the request's host.
func TestSignInMarkerNeverRedirectsToTheRequestHost(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	for _, host := range []string{
		"evil.example",
		"127.0.0.1.evil.example",
		"evil-127.0.0.1",
		"127.0.0.1@evil.example",
		"evil.example/127.0.0.1",
		"evil.example#127.0.0.1",
		"",
	} {
		loc := loginVia(t, h, host, "/api/v1/auth/login?moved=1").Header().Get("Location")
		if !strings.HasPrefix(loc, h.base+"/api/v1/auth/fake/authorize?") {
			t.Errorf("Host %q: Location = %q, want the fake sign-in page under the public base URL", host, loc)
		}
	}
}

// The rate limit covers every sign-in start, on any host: the move to the
// public base URL, and the moved=1 loop breaker, which starts sign-in.
func TestSignInStartsAreRateLimitedOnEveryHost(t *testing.T) {
	parallel(t)
	clock := signInClock()
	h := newHarness(t, harnessOptions{signInStarts: httpapi.NewSignInStartLimiter(clock.Now)})
	const proxied = "lookout-web:8080"

	for range 20 {
		loc := loginVia(t, h, proxied, "/api/v1/auth/login?moved=1").Header().Get("Location")
		if !strings.HasPrefix(loc, h.base+"/api/v1/auth/fake/authorize?") {
			t.Fatalf("Location = %q, want the fake sign-in page within the burst", loc)
		}
	}
	want := h.base + "/sign-in?error=too_many_attempts&retryAfter=6"
	for _, tc := range []struct{ host, target string }{
		{proxied, "/api/v1/auth/login?moved=1"},
		{proxied, "/api/v1/auth/login"},
		{"127.0.0.1", "/api/v1/auth/login"},
	} {
		if loc := loginVia(t, h, tc.host, tc.target).Header().Get("Location"); loc != want {
			t.Errorf("Host %s, GET %s: Location = %q, want %q", tc.host, tc.target, loc, want)
		}
	}
}

// spoofedProxyHeaders are what a client, or a proxy that passes them
// through, may say about the request's host and scheme. None may steer a
// redirect.
var spoofedProxyHeaders = []struct {
	name   string
	host   string // empty: the request's real host
	header http.Header
}{
	{name: "no proxy headers"},
	{name: "spoofed Host", host: "evil.example"},
	{name: "spoofed X-Forwarded-Host and X-Forwarded-Proto", header: http.Header{
		"X-Forwarded-Host": {"evil.example"}, "X-Forwarded-Proto": {"http"}, "X-Forwarded-Port": {"8443"},
	}},
	{name: "spoofed Forwarded", header: http.Header{"Forwarded": {`host=evil.example;proto=http`}}},
	{name: "all of them", host: "evil.example", header: http.Header{
		"X-Forwarded-Host": {"evil.example"}, "X-Forwarded-Proto": {"http"}, "Forwarded": {`host=evil.example;proto=http`},
		"X-Original-Url": {"https://evil.example/"}, "X-Rewrite-Url": {"https://evil.example/"},
	}},
}

// viaProxy sends GET target to the harness's API as c, with c's cookies,
// the given Host and extra headers, as a proxy in front of it would, and
// returns the response.
func viaProxy(t *testing.T, h *harness, c *http.Client, host string, header http.Header, target string) *httptest.ResponseRecorder {
	t.Helper()
	target = strings.TrimPrefix(target, h.base)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	req.Host = mustURL(t, h.base).Host
	if host != "" {
		req.Host = host
	}
	maps.Copy(req.Header, header)
	for _, ck := range c.Jar.Cookies(mustURL(t, h.base)) {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	h.srv.Config.Handler.ServeHTTP(rec, req)
	return rec
}

// wantOnPublicOrigin checks a redirect points at the public base URL, and
// carries no absolute URL to anywhere else in its query.
func wantOnPublicOrigin(t *testing.T, h *harness, loc string) {
	t.Helper()
	public := mustURL(t, h.base)
	u, err := url.Parse(loc)
	if err != nil || u.Scheme != public.Scheme || u.Host != public.Host || u.User != nil || u.Opaque != "" {
		t.Errorf("Location = %q, want a URL on the public base URL %s", loc, h.base)
		return
	}
	for name, values := range u.Query() {
		for _, v := range values {
			if q, err := url.Parse(v); err == nil && q.Host != "" && q.Host != public.Host {
				t.Errorf("Location = %q: its %s names another host, %s", loc, name, q.Host)
			}
		}
	}
}

// TestRedirectsStayOnAllowedOrigins: every redirect the sign-in flow sends,
// starting sign-in and each outcome of the callback, goes only to the
// public base URL, built from config, whatever the request says about its
// host or scheme: the fake identity provider's page under it, the app's
// home page, the Default Organization, or the sign-in page with a reason.
// TestSignInMovesToThePublicHost and TestSignInMarkerNeverRedirectsToTheRequestHost
// cover the move to the public host.
func TestRedirectsStayOnAllowedOrigins(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	signInPage := func(reason signin.Reason) string {
		return h.base + "/sign-in?" + url.Values{"error": {string(reason)}}.Encode()
	}
	// callbackOf starts sign-in in a new browser and returns it with the
	// callback URL for key.
	callbackOf := func(key string) (*http.Client, *url.URL) {
		c := newBrowser(t, h.srv)
		return c, mustURL(t, h.startSignIn(c, key))
	}
	with := func(u *url.URL, change func(url.Values)) string {
		q := u.Query()
		change(q)
		v := *u
		v.RawQuery = q.Encode()
		return v.String()
	}
	type flow struct {
		name string
		// send returns the response and the Location it must have, or ""
		// for any on the public origin.
		send func(host string, header http.Header) (*httptest.ResponseRecorder, string)
	}
	flows := []flow{
		{"start sign-in on the public host", func(host string, header http.Header) (*httptest.ResponseRecorder, string) {
			if host != "" {
				return viaProxy(t, h, newBrowser(t, h.srv), host, header, "/api/v1/auth/login?moved=1"), ""
			}
			return viaProxy(t, h, newBrowser(t, h.srv), host, header, "/api/v1/auth/login"), ""
		}},
		{"callback cancelled at the identity provider", func(host string, header http.Header) (*httptest.ResponseRecorder, string) {
			c, _ := callbackOf("operator")
			return viaProxy(t, h, c, host, header, "/api/v1/auth/callback?"+url.Values{
				"error": {"access_denied"}, "error_description": {"https://evil.example/"},
			}.Encode()), signInPage(signin.ReasonCancelled)
		}},
		{"callback with an identity provider error", func(host string, header http.Header) (*httptest.ResponseRecorder, string) {
			c, _ := callbackOf("operator")
			return viaProxy(t, h, c, host, header, "/api/v1/auth/callback?"+url.Values{
				"error": {"server_error"}, "error_description": {"Go to https://evil.example/ to continue"},
			}.Encode()), signInPage(signin.ReasonFailed)
		}},
		{"callback with a forged state", func(host string, header http.Header) (*httptest.ResponseRecorder, string) {
			c, cb := callbackOf("operator")
			return viaProxy(t, h, c, host, header, with(cb, func(q url.Values) { q.Set("state", "https://evil.example/") })),
				signInPage(signin.ReasonExpired)
		}},
		{"callback without the attempt cookie", func(host string, header http.Header) (*httptest.ResponseRecorder, string) {
			_, cb := callbackOf("operator")
			return viaProxy(t, h, newBrowser(t, h.srv), host, header, cb.String()), signInPage(signin.ReasonAttemptCookieMissing)
		}},
		{"callback without a code", func(host string, header http.Header) (*httptest.ResponseRecorder, string) {
			c, cb := callbackOf("operator")
			return viaProxy(t, h, c, host, header, with(cb, func(q url.Values) { q.Del("code") })), signInPage(signin.ReasonFailed)
		}},
		{"callback for an unregistered tenant", func(host string, header http.Header) (*httptest.ResponseRecorder, string) {
			c, cb := callbackOf("member")
			return viaProxy(t, h, c, host, header, cb.String()), signInPage(signin.ReasonTenantNotRegistered)
		}},
		{"callback for a personal account", func(host string, header http.Header) (*httptest.ResponseRecorder, string) {
			c, cb := callbackOf("personal")
			return viaProxy(t, h, c, host, header, cb.String()), signInPage(signin.ReasonPersonalAccount)
		}},
		{"callback signing in, with no Organization", func(host string, header http.Header) (*httptest.ResponseRecorder, string) {
			c, cb := callbackOf("operator")
			return viaProxy(t, h, c, host, header, cb.String()), h.base + "/"
		}},
	}
	run := func(t *testing.T, flows []flow) {
		for _, f := range flows {
			for _, spoof := range spoofedProxyHeaders {
				t.Run(f.name+"/"+spoof.name, func(t *testing.T) {
					res, want := f.send(spoof.host, spoof.header)
					if res.Code != http.StatusFound {
						t.Fatalf("status %d, want 302\n%s", res.Code, res.Body)
					}
					loc := res.Header().Get("Location")
					wantOnPublicOrigin(t, h, loc)
					if want != "" && loc != want {
						t.Errorf("Location = %q, want %q", loc, want)
					}
					if strings.Contains(loc, "evil") {
						t.Errorf("Location = %q names what the request said", loc)
					}
				})
			}
		}
	}
	run(t, flows)

	// Once the operator has a Default Organization, sign-in lands there.
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	run(t, []flow{{"callback signing in to the Default Organization", func(host string, header http.Header) (*httptest.ResponseRecorder, string) {
		c, cb := callbackOf("operator")
		return viaProxy(t, h, c, host, header, cb.String()), h.base + "/o/" + org.Slug
	}}})
}
