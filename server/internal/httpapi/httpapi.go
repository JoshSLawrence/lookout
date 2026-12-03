// Package httpapi implements the HTTP API that openapi.yaml describes.
//
// The routes and request and response types are generated into package api.
// This package supplies the handlers, the session and CSRF middleware in
// front of them, and mounts them on a ServeMux.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/clientip"
	"github.com/JoshSLawrence/lookout-v3/server/internal/digest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/exemptions"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notes"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/optout"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
	"github.com/JoshSLawrence/lookout-v3/server/internal/ratelimit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
	"github.com/JoshSLawrence/lookout-v3/server/internal/subscriptions"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Server implements api.StrictServerInterface.
type Server struct {
	// Version is the running Lookout version, which GET /api/v1/me reports
	// to signed-in Accounts. GET /api/v1/meta never reports it.
	Version string
	// ProjectLinks is whether the web app shows links to the Lookout
	// project, which GET /api/v1/meta reports.
	ProjectLinks bool
	// Log receives errors the generated handlers can't return to the client.
	Log *slog.Logger
	// PublicBaseURL is where redirects back into the web app point.
	PublicBaseURL string
	// SignInClientID is the client ID of the deployment's sign-in app
	// registration, which each Entra tenant's admin-consent link names.
	// Without it, Entra tenants show Organization admins no sign-in
	// approval.
	SignInClientID uuid.UUID
	// Identity is the identity provider. The fake sign-in page is served
	// only when it's an *auth.FakeIdentityProvider.
	Identity auth.IdentityProvider
	// SignIn runs sign-in.
	SignIn *signin.Service
	// Sessions holds sessions.
	Sessions *session.Store
	// Tenancy manages Organizations, their members and Invitations, and the
	// Platform operator role.
	Tenancy *tenancy.Service
	// MailConnections manages each Organization's Mail connection.
	MailConnections *mailconn.Service
	// Notifications sends test emails and lists deliveries.
	Notifications *notify.Service
	// Entra manages Entra tenants and their Entra connections, and reads
	// the mirror of their app registrations.
	Entra *entra.Service
	// KeyVaults manages Registered vaults.
	KeyVaults *keyvaults.Service
	// KeyVaultConnections manages Key Vault connections.
	KeyVaultConnections *kvconn.Service
	// Notes reads and edits Notes on app registrations and client secrets.
	Notes *notes.Service
	// Exemptions sets and removes exemptions on app registrations and
	// client secrets.
	Exemptions *exemptions.Service
	// Claims manages claims, claim requests and releases.
	Claims *claims.Service
	// Bindings manages Rotation bindings.
	Bindings *bindings.Service
	// SelfRotation reads and turns on or off the self-rotation of
	// connection client secrets.
	SelfRotation *selfrotation.Service
	// Digests reads and changes Team digest and Organization digest
	// settings, and the Organization's time zone.
	Digests *digest.Service
	// Subscriptions manages Accounts' and Teams' Subscriptions.
	Subscriptions *subscriptions.Service
	// OptOuts reads and changes Team members' Opt-outs of their Teams'
	// email.
	OptOuts *optout.Service
	// ExtraAddresses reads and changes Teams' extra addresses.
	ExtraAddresses *extraaddress.Service
	// Orphans reads and changes the Organization's Orphan handling.
	Orphans *orphans.Service
	// Bulk prepares, starts, stops and reads bulk actions.
	Bulk *bulk.Service
	// SignInStarts, if set, rate-limits sign-in starts per client IP; see
	// NewSignInStartLimiter.
	SignInStarts *ratelimit.Keyed
	// MemberSearches, if set, rate-limits member searches per Account, for
	// members who aren't Organization admins; see NewMemberSearchLimiter.
	MemberSearches *ratelimit.Keyed
	// AuditExports caps the audit log downloads streaming at once; see
	// NewAuditExportLimiter. If nil, one streams at a time.
	AuditExports *AuditExportLimiter
	// ClientIP finds each request's client IP. The zero value trusts no
	// proxy.
	ClientIP clientip.Resolver
}

var _ api.StrictServerInterface = (*Server)(nil)

// GetMeta implements GET /api/v1/meta. Anyone may call it, signed in or
// not, so it leaves out the version: that would help someone looking for
// deployments of a vulnerable release.
func (s *Server) GetMeta(context.Context, api.GetMetaRequestObject) (api.GetMetaResponseObject, error) {
	return api.GetMeta200JSONResponse{PublicBaseUrl: s.PublicBaseURL, ProjectLinks: s.ProjectLinks}, nil
}

// Register mounts every API route on mux, behind the session and CSRF
// middleware and the authorization layer. It first reads the request body
// schemas from the embedded openapi.yaml, which every write is checked
// against, and fails if it can't, so a bad copy stops the server starting
// rather than refusing each request.
func Register(mux *http.ServeMux, s *Server) error {
	if _, err := bodySchemas(); err != nil {
		return fmt.Errorf("read the request body schemas: %w", err)
	}
	// The last middleware runs first: every sign-in start counts against
	// the rate limit, including the move to the public base URL and its
	// moved=1 loop breaker.
	strict := api.NewStrictHandlerWithOptions(s, []api.StrictMiddlewareFunc{s.signInOnPublicHost, s.limitSignInStarts}, api.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  s.badRequest,
		ResponseErrorHandlerFunc: s.internalError,
	})
	routes := http.NewServeMux()
	api.HandlerWithOptions(strict, api.StdHTTPServerOptions{
		BaseRouter:       routes,
		ErrorHandlerFunc: s.badRequest,
		// Runs after routing, so it sees each route's pattern and path
		// values.
		Middlewares: []api.MiddlewareFunc{s.authorize},
	})
	mux.Handle("/api/", securityHeaders(s.limitBody(s.validText(routes, s.sessions(routes)))))
	return nil
}

// apiSecurityHeaders are the headers on every API response, errors and
// redirects included. The API serves JSON, never a page, so its CSP lets a
// response load nothing and be framed nowhere. The web container's nginx
// adds these only where a response lacks them, so the API's always win.
var apiSecurityHeaders = map[string]string{
	"Content-Security-Policy":      "default-src 'none'; frame-ancestors 'none'",
	"X-Content-Type-Options":       "nosniff",
	"Referrer-Policy":              "no-referrer",
	"Cross-Origin-Resource-Policy": "same-origin",
	// Responses are per session, and some carry the CSRF token.
	"Cache-Control": "no-store",
}

// securityHeaders sets apiSecurityHeaders on every response. A handler may
// replace one with a stricter or more specific value, as the fake sign-in
// page does its CSP.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		for name, value := range apiSecurityHeaders {
			h.Set(name, value)
		}
		next.ServeHTTP(w, r)
	})
}

// NewHandler returns a handler serving only the API routes, for tests. It
// panics if Register fails, which only a bad embedded openapi.yaml makes it
// do: run `mise run gen` to refresh it.
func NewHandler(s *Server) http.Handler {
	mux := http.NewServeMux()
	if err := Register(mux, s); err != nil {
		panic(err)
	}
	return mux
}

func (s *Server) badRequest(w http.ResponseWriter, r *http.Request, err error) {
	if tooLarge(err) {
		s.payloadTooLarge(w, r)
		return
	}
	s.Log.InfoContext(r.Context(), "bad request", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("The request doesn't match the Lookout API: %v. Check it against openapi.yaml.", err))
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.Log.ErrorContext(r.Context(), "handler failed", "method", r.Method, "path", r.URL.Path, "error", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(api.Error{Code: code, Message: message})
}

// sessions attaches the request's session, if it has one, to the context,
// and enforces CSRF protection on every state-changing request.
//
// CSRF protection: a request that isn't GET, HEAD or OPTIONS must carry the
// X-Lookout-CSRF header and, when it has a session, the header must equal
// that session's CSRF token, which only GET /api/v1/me returns. A cross-site
// page can't read that response, and can't send a custom header at all
// without a CORS preflight, which Lookout never allows. SameSite=Lax on the
// session cookie is another layer.
func (s *Server) sessions(routes *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Unknown paths and methods get their 404 or 405 first.
		if _, pattern := routes.Handler(r); pattern == "" {
			routes.ServeHTTP(w, r)
			return
		}
		ctx := r.Context()

		sess, found, err := s.lookupSession(w, r)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if found {
			ctx = session.WithSession(ctx, sess)
		}

		if !safeMethod(r.Method) {
			header := r.Header.Get(session.CSRFHeader)
			ok := header != ""
			if found {
				ok = constantTimeEqual(header, sess.CSRFToken)
			}
			if !ok {
				s.Log.InfoContext(ctx, "rejected request without a valid CSRF token", "method", r.Method, "path", r.URL.Path)
				writeError(w, http.StatusForbidden, "csrf_token_invalid",
					"This request didn't include a valid "+session.CSRFHeader+" header. Reload the page and try again.")
				return
			}
		}
		routes.ServeHTTP(w, r.WithContext(ctx))
	})
}

// lookupSession returns the request's active session. If the request has a
// session cookie that no longer works, it clears it.
func (s *Server) lookupSession(w http.ResponseWriter, r *http.Request) (session.Session, bool, error) {
	token := cookieValue(r, session.CookieName)
	if token == "" || s.Sessions == nil {
		return session.Session{}, false, nil
	}
	sess, err := s.Sessions.Lookup(r.Context(), token)
	switch {
	case errors.Is(err, session.ErrNotFound):
		session.ClearCookie(w)
		return session.Session{}, false, nil
	case err != nil:
		// Keep the cookies: the session may be fine once the database
		// answers again.
		return session.Session{}, false, err
	}
	return sess, true, nil
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}
