package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

func TestGetMeWithoutSessionIsUnauthorized(t *testing.T) {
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

func TestSignOutRequiresTheCSRFToken(t *testing.T) {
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
	h := newHarness(t, harnessOptions{})
	wantStatus(t, h.do(h.client, http.MethodPost, "/api/v1/auth/logout", nil), http.StatusForbidden)
	wantStatus(t, h.do(h.client, http.MethodPost, "/api/v1/auth/logout", http.Header{session.CSRFHeader: {"anything"}}), http.StatusUnauthorized)
}

func TestSessionRevocation(t *testing.T) {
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
	h := newHarness(t, harnessOptions{})
	if got := h.get(h.client, "/api/v1/meta").Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}
