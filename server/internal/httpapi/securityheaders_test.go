package httpapi_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

// wantAPISecurityHeaders are the headers every API response carries.
var wantAPISecurityHeaders = map[string]string{
	"Content-Security-Policy":      "default-src 'none'; frame-ancestors 'none'",
	"X-Content-Type-Options":       "nosniff",
	"Referrer-Policy":              "no-referrer",
	"Cross-Origin-Resource-Policy": "same-origin",
	"Cache-Control":                "no-store",
}

func checkAPISecurityHeaders(t *testing.T, what string, status int, header http.Header, except ...string) {
	t.Helper()
	skip := map[string]bool{}
	for _, name := range except {
		skip[name] = true
	}
	for name, want := range wantAPISecurityHeaders {
		if skip[name] {
			continue
		}
		if got := header.Values(name); len(got) != 1 || got[0] != want {
			t.Errorf("%s (%d): %s = %q, want exactly %q", what, status, name, got, want)
		}
	}
}

// TestEveryAPIResponseCarriesTheSecurityHeaders: successes, errors and
// redirects alike, signed in or not, carry the API's security headers, so
// no response can be sniffed, framed, leak a referrer, be read by another
// origin's page as a resource, or be cached.
func TestEveryAPIResponseCarriesTheSecurityHeaders(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	for _, res := range []*response{
		h.get(h.client, "/api/v1/meta"),
		h.get(h.client, "/api/v1/me"),
		h.get(avery.Client, "/api/v1/me"),
		h.get(avery.Client, "/api/v1/orgs/fabrikam"),
		h.call(avery, http.MethodPost, "/api/v1/platform/organizations", map[string]string{"name": "Contoso", "slug": "contoso"}),
		h.call(avery, http.MethodPost, "/api/v1/platform/organizations", map[string]string{"name": "Contoso", "slug": "contoso"}),
		h.get(avery.Client, "/api/v1/orgs/contoso/audit"),
		h.do(avery.Client, http.MethodPost, "/api/v1/auth/logout", nil),
		h.get(h.client, "/api/v1/auth/login"),
		h.get(h.client, "/api/v1/auth/callback?error=access_denied"),
		h.call(avery, http.MethodPost, "/api/v1/auth/logout", nil),
	} {
		checkAPISecurityHeaders(t, res.method+" "+res.path, res.StatusCode, res.Header)
	}
}

// Requests the router or validator refuses before any handler runs, and
// the fake sign-in page, which keeps its own, stricter page CSP.
func TestAPISecurityHeadersOnRefusedRequests(t *testing.T) {
	parallel(t)
	handler := httpapi.NewHandler(&httpapi.Server{Version: "1.2.3", Log: slog.New(slog.DiscardHandler), PublicBaseURL: "https://lookout.contoso.example"})
	for _, tc := range []struct {
		method, target string
		header         http.Header
		status         int
	}{
		{http.MethodGet, "/api/v1/does-not-exist", nil, http.StatusNotFound},
		{http.MethodTrace, "/api/v1/meta", nil, http.StatusMethodNotAllowed},
		{http.MethodOptions, "/api/v1/meta", http.Header{"Origin": {"https://evil.example"}}, http.StatusMethodNotAllowed},
		{http.MethodPost, "/api/v1/auth/logout", nil, http.StatusForbidden},
		{http.MethodGet, "/api/v1/auth/login", nil, http.StatusFound},
		{http.MethodGet, "/api/v1/orgs/contoso/teams/not-a-uuid", http.Header{session.CSRFHeader: {"x"}}, http.StatusBadRequest},
	} {
		req := httptest.NewRequestWithContext(t.Context(), tc.method, tc.target, nil)
		req.Header = tc.header
		if req.Header == nil {
			req.Header = http.Header{}
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		what := tc.method + " " + tc.target
		if rec.Code != tc.status {
			t.Errorf("%s: status %d, want %d\n%s", what, rec.Code, tc.status, rec.Body)
		}
		checkAPISecurityHeaders(t, what, rec.Code, rec.Header())
	}

	h := newHarness(t, harnessOptions{})
	page := h.get(h.client, "/api/v1/auth/fake/authorize?state=s&nonce=n&code_challenge_method=S256&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM")
	wantStatus(t, page, http.StatusOK)
	checkAPISecurityHeaders(t, "the fake sign-in page", page.StatusCode, page.Header, "Content-Security-Policy")
	if got := page.Header.Values("Content-Security-Policy"); len(got) != 1 || got[0] == wantAPISecurityHeaders["Content-Security-Policy"] {
		t.Errorf("the fake sign-in page's CSP = %q, want its own page CSP, once", got)
	}
}
