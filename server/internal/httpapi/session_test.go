package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

func TestGetMeWithoutSessionIsUnauthorized(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	res := h.get(h.client, "/api/v1/me")
	wantStatus(t, res, http.StatusUnauthorized)
	var e api.Error
	if err := json.Unmarshal(res.Body, &e); err != nil {
		t.Fatal(err)
	}
	if e.Code != "unauthorized" {
		t.Errorf("error code = %q, want unauthorized", e.Code)
	}
}

// The running version is for signed-in Accounts only; GET /api/v1/meta,
// which anyone may call, leaves it out.
func TestGetMeReportsTheVersion(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	wantStatus(t, h.signIn(h.client, "operator"), http.StatusFound)
	me, res := h.me(h.client)
	wantStatus(t, res, http.StatusOK)
	if me.LookoutVersion != "1.2.3" {
		t.Errorf("lookoutVersion = %q, want 1.2.3", me.LookoutVersion)
	}
}

func TestSignOutRequiresTheCSRFToken(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	wantStatus(t, h.signIn(h.client, "operator"), http.StatusFound)
	me, _ := h.me(h.client)

	for name, header := range map[string]http.Header{
		"no header":    nil,
		"wrong header": {session.CSRFHeader: {"forged"}},
	} {
		t.Run(name, func(t *testing.T) {
			res := h.do(h.client, http.MethodPost, "/api/v1/auth/logout", header)
			wantStatus(t, res, http.StatusForbidden)
			if _, res := h.me(h.client); res.StatusCode != http.StatusOK {
				t.Errorf("a rejected sign-out ended the session: GET /me %d", res.StatusCode)
			}
		})
	}

	res := h.do(h.client, http.MethodPost, "/api/v1/auth/logout", http.Header{session.CSRFHeader: {me.CsrfToken}})
	wantStatus(t, res, http.StatusNoContent)
	if c := findCookie(res, session.CookieName); c == nil || c.MaxAge >= 0 {
		t.Error("sign-out didn't clear the session cookie")
	}
	if n := h.count("SELECT count(*) FROM sessions"); n != 0 {
		t.Errorf("%d sessions left after signing out, want 0", n)
	}
	if _, res := h.me(h.client); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /me after signing out: %d, want 401", res.StatusCode)
	}
}

func TestSignedOutSessionCookieStopsWorking(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	cb := h.signIn(h.client, "operator")
	wantStatus(t, cb, http.StatusFound)
	stolen := findCookie(cb, session.CookieName)
	me, _ := h.me(h.client)
	wantStatus(t, h.do(h.client, http.MethodPost, "/api/v1/auth/logout", http.Header{session.CSRFHeader: {me.CsrfToken}}), http.StatusNoContent)

	// A copy of the cookie taken before sign-out is useless after it.
	other := newBrowser(t, h.srv)
	other.Jar.SetCookies(mustURL(t, h.base), []*http.Cookie{session.Cookie(stolen.Name, stolen.Value, time.Hour)})
	_, res := h.me(other)
	wantStatus(t, res, http.StatusUnauthorized)
	if c := findCookie(res, session.CookieName); c == nil || c.MaxAge >= 0 {
		t.Error("a dead session cookie wasn't cleared")
	}
}

func TestSignOutWithoutSession(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	wantStatus(t, h.do(h.client, http.MethodPost, "/api/v1/auth/logout", nil), http.StatusForbidden)
	wantStatus(t, h.do(h.client, http.MethodPost, "/api/v1/auth/logout", http.Header{session.CSRFHeader: {"anything"}}), http.StatusUnauthorized)
}

func TestSessionRevocation(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	wantStatus(t, h.signIn(h.client, "operator"), http.StatusFound)
	laptop := newBrowser(t, h.srv)
	wantStatus(t, h.signIn(laptop, "operator"), http.StatusFound)
	me, _ := h.me(h.client)

	n, err := h.sessions.RevokeAccount(t.Context(), me.Account.Id)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("revoked %d sessions, want 2", n)
	}
	for _, c := range []*http.Client{h.client, laptop} {
		if _, res := h.me(c); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET /me after revocation: %d, want 401", res.StatusCode)
		}
	}
}

func TestSessionExpiry(t *testing.T) {
	parallel(t)
	for name, update := range map[string]string{
		"absolute lifetime": `UPDATE sessions SET expires_at = now() - interval '1 second'`,
		"idle timeout":      `UPDATE sessions SET last_seen_at = now() - interval '2 hours 1 second'`,
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, harnessOptions{})
			wantStatus(t, h.signIn(h.client, "operator"), http.StatusFound)
			_, res := h.me(h.client)
			wantStatus(t, res, http.StatusOK)
			h.exec(update)
			_, res = h.me(h.client)
			wantStatus(t, res, http.StatusUnauthorized)
		})
	}
}

func TestSessionUseIsRecorded(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	wantStatus(t, h.signIn(h.client, "operator"), http.StatusFound)
	h.exec(`UPDATE sessions SET last_seen_at = now() - interval '1 hour'`)
	_, res := h.me(h.client)
	wantStatus(t, res, http.StatusOK)
	if n := h.count(`SELECT count(*) FROM sessions WHERE last_seen_at > now() - interval '1 minute'`); n != 1 {
		t.Error("using the session didn't update last_seen_at")
	}
}

func TestAPIResponsesAreNotCached(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	if got := h.get(h.client, "/api/v1/meta").Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

// checkClearedCookie checks that a Set-Cookie clearing a __Host- cookie
// still meets the prefix's rules: Secure, Path=/ and no Domain. A browser
// ignores one that doesn't, so the cookie would outlive sign-out.
func checkClearedCookie(t *testing.T, c *http.Cookie, what string) {
	t.Helper()
	if c == nil {
		t.Fatalf("%s didn't clear the session cookie", what)
	}
	if c.MaxAge >= 0 || c.Value != "" || !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("%s cleared the session cookie with Max-Age=%d Value=%q Secure=%v HttpOnly=%v Path=%q Domain=%q SameSite=%v, want Max-Age<0, no value, Secure, HttpOnly, Path=/, no Domain and SameSite=Lax",
			what, c.MaxAge, c.Value, c.Secure, c.HttpOnly, c.Path, c.Domain, c.SameSite)
	}
}

// Clearing the session cookie, at sign-out or when it no longer works,
// meets the __Host- prefix's rules, or browsers would keep it.
func TestSessionCookieClearsMeetTheHostPrefixRules(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	if !strings.HasPrefix(session.CookieName, "__Host-") {
		t.Fatalf("the session cookie is %q, want the __Host- prefix", session.CookieName)
	}
	b := h.signedIn("operator")
	stolen := newBrowser(t, h.srv)
	stolen.Jar.SetCookies(mustURL(t, h.base), b.Jar.Cookies(mustURL(t, h.base)))

	res := h.call(b, http.MethodPost, "/api/v1/auth/logout", nil)
	wantStatus(t, res, http.StatusNoContent)
	checkClearedCookie(t, findCookie(res, session.CookieName), "sign-out")

	_, res = h.me(stolen)
	wantStatus(t, res, http.StatusUnauthorized)
	checkClearedCookie(t, findCookie(res, session.CookieName), "a request with a dead session")
}

// Session fixation: a session cookie planted in the browser before sign-in,
// such as the attacker's own, never becomes the signed-in session. Signing
// in sets a new session token and ends the planted session.
func TestSignInNeverKeepsAPlantedSession(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{tenants: allowTenant(member.TenantID)})
	attacker := newBrowser(t, h.srv)
	cb := h.signIn(attacker, "member")
	wantStatus(t, cb, http.StatusFound)
	planted := findCookie(cb, session.CookieName)

	victim := newBrowser(t, h.srv)
	victim.Jar.SetCookies(mustURL(t, h.base), []*http.Cookie{session.Cookie(planted.Name, planted.Value, time.Hour)})
	cb = h.signIn(victim, "operator")
	wantStatus(t, cb, http.StatusFound)
	issued := findCookie(cb, session.CookieName)
	checkCookieFlags(t, issued, session.Lifetime)
	if issued.Value == planted.Value {
		t.Fatal("sign-in kept the planted session token")
	}
	me, _ := h.me(victim)
	if me.Account.EntraObjectId != operator.ObjectID {
		t.Errorf("the victim's browser is signed in as %s, want the operator", me.Account.DisplayName)
	}
	// The planted session is gone, so its holder can't follow the victim.
	if _, res := h.me(attacker); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("the planted session still works after the victim signed in over it: GET /me %d", res.StatusCode)
	}
	if n := h.count("SELECT count(*) FROM sessions WHERE token_hash = $1", session.Hash(planted.Value)); n != 0 {
		t.Errorf("the planted session is still stored")
	}
}

// Using a session moves its idle timeout, never its absolute lifetime, and
// requests never re-issue the cookie with a later expiry.
func TestUsingASessionNeverExtendsItsLifetime(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	cb := h.signIn(h.client, "operator")
	wantStatus(t, cb, http.StatusFound)
	token := findCookie(cb, session.CookieName).Value
	expiry := func() time.Time {
		t.Helper()
		var at time.Time
		if err := h.pool.QueryRow(t.Context(), "SELECT expires_at FROM sessions WHERE token_hash = $1", session.Hash(token)).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	before := expiry()
	if lifetime := time.Until(before); lifetime > session.Lifetime || lifetime < session.Lifetime-time.Minute {
		t.Errorf("the session expires in %v, want %v", lifetime, session.Lifetime)
	}
	h.exec(`UPDATE sessions SET last_seen_at = now() - interval '1 hour'`)
	_, res := h.me(h.client)
	wantStatus(t, res, http.StatusOK)
	if c := findCookie(res, session.CookieName); c != nil {
		t.Errorf("GET /me re-issued the session cookie: %v", c)
	}
	if after := expiry(); !after.Equal(before) {
		t.Errorf("using the session moved its absolute expiry from %v to %v", before, after)
	}
}
