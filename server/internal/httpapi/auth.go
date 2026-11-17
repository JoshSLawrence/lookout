package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// signInPagePath is the web app's sign-in page, which explains each
// signin.Reason.
const signInPagePath = "/sign-in"

// signInApprovedNotice is the notice the sign-in page shows after Entra
// returns from an Entra tenant's admin-consent link.
const signInApprovedNotice = "sign_in_approved"

// signInPath is GET /api/v1/auth/login, which starts signing in.
const signInPath = "/api/v1/auth/login"

// signInOnPublicHost makes sign-in start on the public base URL's host.
// Entra always returns to the redirect URI there, and the sign-in attempt
// cookie is set only on the host the flow starts on, so a sign-in started
// at any other address, such as http://127.0.0.1:8080, would arrive back
// without its cookie. GET /api/v1/auth/login on another host redirects to
// the same request on the public base URL instead.
//
// Only the host name is compared: cookies ignore the port, and a proxy in
// front may drop it from the Host header. The redirect goes to the
// configured public base URL and never to anything taken from the request
// except its query, so a spoofed Host header can't make it an open
// redirect. Every other route is unaffected.
//
// The redirect adds movedParam, so it happens at most once. A request that
// already carries it and still names another host has come through a
// proxy that rewrites Host: redirecting again would loop forever, so
// sign-in starts anyway, as it did before this redirect existed, and the
// API warns about the proxy. Anyone can add the marker, but all it does is
// skip the redirect: sign-in then redirects only to the identity provider,
// whose redirect URI is the public base URL's, and never to the request's
// host.
func (s *Server) signInOnPublicHost(f api.StrictHandlerFunc, operationID string) api.StrictHandlerFunc {
	if operationID != "StartSignIn" {
		return f
	}
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
		public, err := url.Parse(s.PublicBaseURL)
		if err != nil || public.Host == "" {
			return nil, fmt.Errorf("the public base URL %q isn't a URL: check %s", s.PublicBaseURL, config.EnvPublicBaseURL)
		}
		host := (&url.URL{Host: r.Host}).Hostname()
		if strings.EqualFold(host, public.Hostname()) {
			return f(ctx, w, r, req)
		}
		query := r.URL.Query()
		if query.Get(movedParam) == "1" {
			s.Log.WarnContext(ctx, "sign-in reached a host other than the public base URL's even after a redirect there: a proxy in front of Lookout is probably rewriting the Host header, so sign-in may fail. Make it pass the browser's Host header through unchanged",
				"host", r.Host, "public_base_url", s.PublicBaseURL)
			return f(ctx, w, r, req)
		}
		query.Set(movedParam, "1")
		target := url.URL{Scheme: public.Scheme, Host: public.Host, Path: signInPath, RawQuery: query.Encode()}
		s.Log.InfoContext(ctx, "moved sign-in to the public base URL", "host", r.Host, "public_base_url", s.PublicBaseURL)
		return redirect{location: target.String()}, nil
	}
}

// movedParam marks a sign-in that signInOnPublicHost has already moved.
const movedParam = "moved"

// StartSignIn implements GET /api/v1/auth/login.
func (s *Server) StartSignIn(ctx context.Context, req api.StartSignInRequestObject) (api.StartSignInResponseObject, error) {
	returnTo := deref(req.Params.ReturnTo)
	attempt, err := s.SignIn.Begin(ctx, returnTo)
	if err != nil {
		return s.signInFailed(ctx, err, returnTo), nil
	}
	return redirect{
		location: attempt.RedirectURL,
		cookies:  []*http.Cookie{session.Cookie(signin.AttemptCookieName, attempt.Token, signin.AttemptLifetime)},
	}, nil
}

// CompleteSignIn implements GET /api/v1/auth/callback.
func (s *Server) CompleteSignIn(ctx context.Context, req api.CompleteSignInRequestObject) (api.CompleteSignInResponseObject, error) {
	p := req.Params
	if p.Error != nil {
		reason := signin.ReasonFailed
		if *p.Error == "access_denied" {
			reason = signin.ReasonCancelled
		}
		returnTo := s.SignIn.Abandon(ctx, deref(p.UnderscoreUnderscoreHostLookoutSignin))
		return s.signInFailed(ctx, &signin.Error{Reason: reason, Err: errors.New("the identity provider returned " + *p.Error + ": " + deref(p.ErrorDescription))}, returnTo), nil
	}
	// Entra returns here from an Entra tenant's admin-consent link, too,
	// with no code: nobody signs in, and the sign-in page says the approval
	// went through. Anyone can open this URL, so it changes nothing else.
	// Entra sends admin_consent=True; any other value takes the normal path.
	if p.AdminConsent != nil && strings.EqualFold(*p.AdminConsent, "True") && p.Code == nil {
		s.Log.InfoContext(ctx, "returned from Entra's admin-consent endpoint")
		return redirect{location: s.PublicBaseURL + signInPagePath + "?" + url.Values{"notice": {signInApprovedNotice}}.Encode()}, nil
	}

	done, err := s.SignIn.Complete(ctx, deref(p.UnderscoreUnderscoreHostLookoutSignin), deref(p.State), deref(p.Code))
	if err != nil {
		return s.signInFailed(ctx, err, ""), nil
	}
	// A new sign-in replaces any session this browser already had, so a
	// session token planted before sign-in can't survive it.
	if old, ok := session.FromContext(ctx); ok {
		if err := s.Sessions.Delete(ctx, old); err != nil {
			s.Log.WarnContext(ctx, "delete the session that sign-in replaced", "error", err)
		}
	}
	s.Log.InfoContext(ctx, "signed in",
		"account_id", done.Account.ID,
		"entra_tenant_id", done.Account.EntraTenantID,
		"config_platform_operator", done.Account.IsConfigPlatformOperator)

	return redirect{
		location: s.PublicBaseURL + s.landing(ctx, done),
		cookies:  []*http.Cookie{clearAttemptCookie()},
		session:  &done.Session,
	}, nil
}

// landing is the path of the web app to send someone who just signed in
// to: the page they started from, or else their Default Organization, if
// they have one. The page was checked when sign-in started, and is checked
// again here, so only a path on the public base URL is ever used. If it
// names an Organization they aren't a member of, the web app says it
// wasn't found, as it would if they'd opened it signed in.
func (s *Server) landing(ctx context.Context, done signin.Completed) string {
	if returnTo := signin.ReturnTo(done.ReturnTo); returnTo != "" {
		return returnTo
	}
	memberships, err := s.Tenancy.Memberships(ctx, done.Account.ID)
	if err != nil {
		s.Log.WarnContext(ctx, "read the Default Organization to land in after sign-in", "error", err)
		return "/"
	}
	if slug := tenancy.DefaultSlug(done.Account, memberships); slug != "" {
		return "/o/" + url.PathEscape(slug)
	}
	return "/"
}

// signInFailed logs err and redirects to the sign-in page, which explains
// the failure's reason. The page keeps the page to return to, from
// returnTo or err, if signin.ReturnTo accepts it, so signing in again from
// there still returns to it.
func (s *Server) signInFailed(ctx context.Context, err error, returnTo string) redirect {
	reason := signin.ReasonFailed
	var se *signin.Error
	if errors.As(err, &se) {
		reason = se.Reason
		if returnTo == "" {
			returnTo = se.ReturnTo
		}
	}
	level := s.Log.WarnContext
	if reason == signin.ReasonTenantNotRegistered || reason == signin.ReasonPersonalAccount || reason == signin.ReasonGuestAccount || reason == signin.ReasonCancelled {
		level = s.Log.InfoContext
	}
	level(ctx, "sign-in failed", "reason", reason, "error", err)
	return redirect{
		location: s.PublicBaseURL + signInPageURL(url.Values{"error": {string(reason)}}, returnTo),
		cookies:  []*http.Cookie{clearAttemptCookie()},
	}
}

// signInPageURL is the sign-in page's path with query, plus returnTo if
// signin.ReturnTo accepts it.
func signInPageURL(query url.Values, returnTo string) string {
	if page := signin.ReturnTo(returnTo); page != "" {
		query.Set("returnTo", page)
	}
	return signInPagePath + "?" + query.Encode()
}

func clearAttemptCookie() *http.Cookie {
	return session.Cookie(signin.AttemptCookieName, "", -1)
}

// SignOut implements POST /api/v1/auth/logout. The middleware has already
// checked its CSRF token.
func (s *Server) SignOut(ctx context.Context, _ api.SignOutRequestObject) (api.SignOutResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return api.SignOut401JSONResponse{UnauthorizedJSONResponse: notSignedIn}, nil
	}
	if err := s.Sessions.Delete(ctx, sess); err != nil {
		return nil, err
	}
	s.Log.InfoContext(ctx, "signed out", "account_id", sess.Account.ID)
	return signedOut{}, nil
}

var notSignedIn = api.UnauthorizedJSONResponse{
	Code:    "unauthorized",
	Message: "You're not signed in, or your session has ended. Sign in and try again.",
}

var codeChallengePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// ShowFakeSignInPage implements GET /api/v1/auth/fake/authorize.
func (s *Server) ShowFakeSignInPage(_ context.Context, req api.ShowFakeSignInPageRequestObject) (api.ShowFakeSignInPageResponseObject, error) {
	fake, ok := s.Identity.(*auth.FakeIdentityProvider)
	if !ok {
		return api.ShowFakeSignInPage404JSONResponse{NotFoundJSONResponse: api.NotFoundJSONResponse{
			Code:    "not_found",
			Message: "The fake sign-in page exists only in fake mode (LOOKOUT_AZURE=fake).",
		}}, nil
	}
	p := req.Params
	if p.State == "" || p.Nonce == "" || p.CodeChallengeMethod != "S256" || !codeChallengePattern.MatchString(p.CodeChallenge) {
		return api.ShowFakeSignInPage400JSONResponse{BadRequestJSONResponse: api.BadRequestJSONResponse{
			Code:    "bad_request",
			Message: "The authorization request needs a state, a nonce and a PKCE S256 code challenge. Start again from GET /api/v1/auth/login.",
		}}, nil
	}
	page, err := fake.SignInPage(p.State, p.Nonce, p.CodeChallenge)
	if err != nil {
		return nil, err
	}
	return htmlPage(page), nil
}

// redirect is a 302 that also sets cookies, which the generated response
// types can't express.
type redirect struct {
	location string
	cookies  []*http.Cookie
	session  *session.New
}

func (r redirect) visit(w http.ResponseWriter) error {
	for _, c := range r.cookies {
		http.SetCookie(w, c)
	}
	if r.session != nil {
		session.SetCookie(w, *r.session)
	}
	w.Header().Set("Location", r.location)
	w.WriteHeader(http.StatusFound)
	return nil
}

func (r redirect) VisitStartSignInResponse(w http.ResponseWriter) error    { return r.visit(w) }
func (r redirect) VisitCompleteSignInResponse(w http.ResponseWriter) error { return r.visit(w) }

type signedOut struct{}

func (signedOut) VisitSignOutResponse(w http.ResponseWriter) error {
	session.ClearCookie(w)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// htmlPage is a self-contained HTML page with a strict Content Security
// Policy: no scripts, and no requests except the links it contains.
type htmlPage []byte

func (p htmlPage) VisitShowFakeSignInPageResponse(w http.ResponseWriter) error {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)
	_, err := w.Write(p)
	return err
}

func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
