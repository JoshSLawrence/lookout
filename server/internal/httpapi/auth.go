package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"regexp"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
)

// signInPagePath is the web app's sign-in page, which explains each
// signin.Reason.
const signInPagePath = "/sign-in"

// StartSignIn implements GET /api/v1/auth/login.
func (s *Server) StartSignIn(ctx context.Context, _ api.StartSignInRequestObject) (api.StartSignInResponseObject, error) {
	attempt, err := s.SignIn.Begin(ctx)
	if err != nil {
		return s.signInFailed(ctx, err), nil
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
		return s.signInFailed(ctx, &signin.Error{Reason: reason, Err: errors.New("the identity provider returned " + *p.Error + ": " + deref(p.ErrorDescription))}), nil
	}

	done, err := s.SignIn.Complete(ctx, deref(p.UnderscoreUnderscoreHostLookoutSignin), deref(p.State), deref(p.Code))
	if err != nil {
		return s.signInFailed(ctx, err), nil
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
		"platform_operator", done.Account.IsPlatformOperator)
	return redirect{
		location: s.PublicBaseURL + "/",
		cookies:  []*http.Cookie{clearAttemptCookie()},
		session:  &done.Session,
	}, nil
}

// signInFailed logs err and redirects to the sign-in page, which explains
// the failure's reason.
func (s *Server) signInFailed(ctx context.Context, err error) redirect {
	reason := signin.ReasonFailed
	var se *signin.Error
	if errors.As(err, &se) {
		reason = se.Reason
	}
	level := s.Log.WarnContext
	if reason == signin.ReasonTenantNotRegistered || reason == signin.ReasonPersonalAccount || reason == signin.ReasonCancelled {
		level = s.Log.InfoContext
	}
	level(ctx, "sign-in failed", "reason", reason, "error", err)
	return redirect{
		location: s.PublicBaseURL + signInPagePath + "?" + url.Values{"error": {string(reason)}}.Encode(),
		cookies:  []*http.Cookie{clearAttemptCookie()},
	}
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

// GetMe implements GET /api/v1/me.
func (s *Server) GetMe(ctx context.Context, _ api.GetMeRequestObject) (api.GetMeResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return api.GetMe401JSONResponse{UnauthorizedJSONResponse: notSignedIn}, nil
	}
	a := sess.Account
	return api.GetMe200JSONResponse{
		Account: api.Account{
			Id:            a.ID,
			EntraTenantId: a.EntraTenantID,
			EntraObjectId: a.EntraObjectID,
			DisplayName:   a.DisplayName,
			Email:         a.Email,
			Username:      a.Username,
			LastSignInAt:  a.LastSignInAt,
		},
		IsPlatformOperator: a.IsPlatformOperator,
		CsrfToken:          sess.CSRFToken,
	}, nil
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
