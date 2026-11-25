package httpapi_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// loginReturningTo is GET /auth/login with returnTo as its query value.
func loginReturningTo(returnTo string) string {
	return "/api/v1/auth/login?" + url.Values{"returnTo": {returnTo}}.Encode()
}

// Sign-in started from a page of the web app returns there, query and all,
// rather than to the Default Organization. The page is stored with the
// attempt on the server, never in a cookie or the identity provider's
// state.
func TestSignInReturnsToThePageItStartedFrom(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	h.createOrg(h.signedIn("operator"), "Contoso", "contoso")
	const page = "/o/contoso/app-registrations?status=expiring&q=a%2Fb"

	c := newBrowser(t, h.srv)
	callback := h.startSignInAt(c, loginReturningTo(page), "operator")
	var stored *string
	if err := h.pool.QueryRow(t.Context(), "SELECT return_to FROM sign_in_attempts").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == nil || *stored != page {
		t.Errorf("the attempt stored return_to %v, want %q", stored, page)
	}
	for _, leak := range []string{h.lastLogin.Header.Get("Location"), callback} {
		if strings.Contains(leak, "app-registrations") {
			t.Errorf("the return-to page reached the identity provider in %q", leak)
		}
	}
	for _, ck := range h.lastLogin.cookies {
		if strings.Contains(ck.Value, "app-registrations") {
			t.Errorf("the return-to page is in cookie %s", ck.Name)
		}
	}

	cb := h.get(c, callback)
	wantStatus(t, cb, http.StatusFound)
	if got, want := cb.Header.Get("Location"), h.base+page; got != want {
		t.Errorf("sign-in lands on %q, want %q", got, want)
	}

	// The next sign-in, without one, lands in the Default Organization.
	if got := h.signIn(newBrowser(t, h.srv), "operator").Header.Get("Location"); got != h.base+"/o/contoso" {
		t.Errorf("a later sign-in lands on %q, want the Default Organization", got)
	}
}

// The redirect to the public base URL keeps returnTo, so sign-in started at
// another address still returns to the page.
func TestSignInKeepsReturnToThroughTheMoveToThePublicHost(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	h.createOrg(h.signedIn("operator"), "Contoso", "contoso")
	const page = "/o/contoso/teams"

	moved := loginVia(t, h, "lookout-web:8080", loginReturningTo(page)).Header().Get("Location")
	if want := h.base + "/api/v1/auth/login?moved=1&returnTo=%2Fo%2Fcontoso%2Fteams"; moved != want {
		t.Fatalf("Location = %q, want %q", moved, want)
	}
	c := newBrowser(t, h.srv)
	cb := h.get(c, h.startSignInAt(c, strings.TrimPrefix(moved, h.base), "operator"))
	wantStatus(t, cb, http.StatusFound)
	if got, want := cb.Header.Get("Location"), h.base+page; got != want {
		t.Errorf("sign-in lands on %q, want %q", got, want)
	}
}

// A returnTo that isn't a safe page of the web app is ignored, not stored,
// and sign-in lands in the Default Organization. TestReturnToRejectsAnythingElse in
// package signin covers every rule; these go through the API's query
// decoding.
func TestSignInIgnoresUnsafeReturnTo(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	h.createOrg(h.signedIn("operator"), "Contoso", "contoso")

	for _, tc := range []struct{ name, rawQuery string }{
		{"absolute URL", "returnTo=https://evil.example/"},
		{"scheme-relative", "returnTo=//evil.example"},
		{"scheme-relative, encoded", "returnTo=%2F%2Fevil.example"},
		{"slash then encoded slash", "returnTo=/%2F/evil.example"},
		{"encoded slashes in the path", "returnTo=" + url.QueryEscape("/%2F%2Fevil.example")},
		{"slash backslash, encoded", "returnTo=%2F%5Cevil.example"},
		{"encoded backslash in the path", "returnTo=" + url.QueryEscape("/%5Cevil.example")},
		{"division slash", "returnTo=%2F%E2%88%95evil.example"},
		{"fullwidth solidus", "returnTo=%2F%EF%BC%8Fevil.example"},
		{"tab before slashes", "returnTo=%2F%09%2Fevil.example"},
		{"CRLF", "returnTo=%2Fo%2Fcontoso%0D%0ALocation:%20https://evil.example"},
		{"the API", "returnTo=%2Fapi%2Fv1%2Fauth%2Flogout"},
		{"dot segments to the API", "returnTo=%2Fo%2F..%2Fapi%2Fv1%2Fme"},
		{"the sign-in page", "returnTo=%2Fsign-in"},
		{"too long", "returnTo=%2F" + strings.Repeat("a", 2048)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newBrowser(t, h.srv)
			callback := h.startSignInAt(c, "/api/v1/auth/login?"+tc.rawQuery, "operator")
			if n := h.count("SELECT count(*) FROM sign_in_attempts WHERE return_to IS NOT NULL"); n != 0 {
				t.Errorf("%d sign-in attempts stored a return-to path, want 0", n)
			}
			cb := h.get(c, callback)
			wantStatus(t, cb, http.StatusFound)
			if got := cb.Header.Get("Location"); got != h.base+"/o/contoso" {
				t.Errorf("sign-in lands on %q, want the Default Organization", got)
			}
		})
	}
	if !strings.Contains(h.logs.String(), "ignored a return-to path") || strings.Contains(h.logs.String(), "evil.example") {
		t.Errorf("the API should log that it ignored a return-to path, without the path:\n%s", h.logs)
	}
}

// The stored page is checked again when it's used, so even a bad value in
// the database never becomes the redirect.
func TestSignInChecksReturnToAgainWhenItsUsed(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	h.createOrg(h.signedIn("operator"), "Contoso", "contoso")

	for _, stored := range []string{"//evil.example", "/\\evil.example", "/api/v1/auth/logout", "/%2F%2Fevil.example"} {
		t.Run(stored, func(t *testing.T) {
			c := newBrowser(t, h.srv)
			callback := h.startSignInAt(c, loginReturningTo("/o/contoso/teams"), "operator")
			if _, err := h.pool.Exec(t.Context(), "UPDATE sign_in_attempts SET return_to = $1", stored); err != nil {
				t.Fatal(err)
			}
			cb := h.get(c, callback)
			wantStatus(t, cb, http.StatusFound)
			if got := cb.Header.Get("Location"); got != h.base+"/o/contoso" {
				t.Errorf("sign-in lands on %q, want the Default Organization", got)
			}
		})
	}
}

// A page in an Organization the person isn't a member of is still where
// sign-in returns: the API then answers 404 for it, the same as for one
// that doesn't exist, and the web app shows its usual not-found page.
func TestSignInReturnsToAnotherOrganizationAsNotFound(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.createOrg(avery, "Fabrikam", "fabrikam")
	h.join(avery, "contoso", "invitee")

	c := newBrowser(t, h.srv)
	cb := h.get(c, h.startSignInAt(c, loginReturningTo("/o/fabrikam/teams"), "invitee"))
	wantStatus(t, cb, http.StatusFound)
	if got, want := cb.Header.Get("Location"), h.base+"/o/fabrikam/teams"; got != want {
		t.Errorf("sign-in lands on %q, want %q", got, want)
	}
	for _, slug := range []string{"fabrikam", "no-such-org"} {
		wantError(t, h.get(c, "/api/v1/orgs/"+slug), http.StatusNotFound, "organization_not_found")
	}
	wantStatus(t, h.get(c, "/api/v1/orgs/contoso"), http.StatusOK)
}
