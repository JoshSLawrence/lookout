package httpapi_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
)

// wantSignInErrorReturningTo checks that res redirects to the sign-in page
// with reason, keeping returnTo, so signing in again from there returns to
// it.
func wantSignInErrorReturningTo(t *testing.T, h *harness, res *response, reason signin.Reason, returnTo string) {
	t.Helper()
	wantStatus(t, res, http.StatusFound)
	want := h.base + "/sign-in?" + url.Values{"error": {string(reason)}, "returnTo": {returnTo}}.Encode()
	if got := res.Header.Get("Location"); got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
}

// A failed sign-in's error page keeps the page to return to, checked the
// same way, so the person's next try still lands there.
func TestFailedSignInKeepsReturnTo(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	const page = "/o/contoso/teams?tab=1"

	t.Run("rejected by the sign-in gate", func(t *testing.T) {
		c := newBrowser(t, h.srv)
		cb := h.get(c, h.startSignInAt(c, loginReturningTo(page), "member"))
		wantSignInErrorReturningTo(t, h, cb, signin.ReasonTenantNotRegistered, page)
	})

	t.Run("state mismatch", func(t *testing.T) {
		c := newBrowser(t, h.srv)
		u := mustURL(t, h.startSignInAt(c, loginReturningTo(page), "operator"))
		q := u.Query()
		q.Set("state", "forged")
		u.RawQuery = q.Encode()
		wantSignInErrorReturningTo(t, h, h.get(c, u.String()), signin.ReasonExpired, page)
	})

	t.Run("cancelled at the identity provider", func(t *testing.T) {
		c := newBrowser(t, h.srv)
		h.startSignInAt(c, loginReturningTo(page), "operator")
		cb := h.get(c, "/api/v1/auth/callback?error=access_denied&error_description=cancelled")
		wantSignInErrorReturningTo(t, h, cb, signin.ReasonCancelled, page)
		// The abandoned attempt is gone.
		if n := h.count("SELECT count(*) FROM sign_in_attempts"); n != 0 {
			t.Errorf("%d sign-in attempts left after cancelling, want 0", n)
		}
	})

	t.Run("an unsafe stored page is dropped", func(t *testing.T) {
		c := newBrowser(t, h.srv)
		callback := h.startSignInAt(c, loginReturningTo(page), "member")
		if _, err := h.pool.Exec(t.Context(), "UPDATE sign_in_attempts SET return_to = '//evil.example'"); err != nil {
			t.Fatal(err)
		}
		wantSignInError(t, h, h.get(c, callback), signin.ReasonTenantNotRegistered)
	})

	t.Run("without a page", func(t *testing.T) {
		wantSignInError(t, h, h.signIn(newBrowser(t, h.srv), "member"), signin.ReasonTenantNotRegistered)
	})
}

// Failing to start sign-in keeps the page too, and drops an unsafe one.
func TestFailedSignInStartKeepsReturnTo(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{identity: func(config.Config) auth.IdentityProvider { return unavailableIDP{} }})
	wantSignInErrorReturningTo(t, h, h.get(h.client, loginReturningTo("/account")), signin.ReasonUnavailable, "/account")
	wantSignInError(t, h, h.get(h.client, loginReturningTo("//evil.example")), signin.ReasonUnavailable)

	limited := newHarness(t, harnessOptions{signInStarts: httpapi.NewSignInStartLimiter(signInClock().Now)})
	for range 20 {
		wantStatus(t, limited.get(limited.client, "/api/v1/auth/login"), http.StatusFound)
	}
	res := limited.get(limited.client, loginReturningTo("/account"))
	wantStatus(t, res, http.StatusFound)
	if got, want := res.Header.Get("Location"), limited.base+"/sign-in?error=too_many_attempts&retryAfter=6&returnTo=%2Faccount"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
	res = limited.get(limited.client, loginReturningTo("//evil.example"))
	if got, want := res.Header.Get("Location"), limited.base+"/sign-in?error=too_many_attempts&retryAfter=6"; got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
}
