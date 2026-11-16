package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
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
		target := h.startSignIn(h.client, "operator")
		victim := newBrowser(t, h.srv)
		wantSignInError(t, h, h.get(victim, target), signin.ReasonExpired)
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
	h := newHarness(t, harnessOptions{identity: func(config.Config) auth.IdentityProvider { return unavailableIDP{} }})
	wantSignInError(t, h, h.get(h.client, "/api/v1/auth/login"), signin.ReasonUnavailable)
}

func TestFakeSignInPageOnlyInFakeMode(t *testing.T) {
	h := newHarness(t, harnessOptions{identity: func(config.Config) auth.IdentityProvider { return unavailableIDP{} }})
	res := h.get(h.client, "/api/v1/auth/fake/authorize?state=s&nonce=n&code_challenge_method=S256&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM")
	wantStatus(t, res, http.StatusNotFound)
}

func TestFakeSignInPageValidatesTheRequest(t *testing.T) {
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
