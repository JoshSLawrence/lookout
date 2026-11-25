package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

// CSRF protection (httpapi.sessions): every request that isn't GET, HEAD
// or OPTIONS must carry X-Lookout-CSRF, and with a session, the header must
// be that session's own token.

var csrfTokenInvalid = outcome{status: http.StatusForbidden, code: "csrf_token_invalid"}

// unsafeOperations are the operations in openapi.yaml whose method isn't
// GET, HEAD or OPTIONS, as "METHOD /path/template".
func unsafeOperations(t *testing.T) []string {
	t.Helper()
	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for path, item := range spec.Paths.Map() {
		for method := range item.Operations() {
			if !slices.Contains([]string{http.MethodGet, http.MethodHead, http.MethodOptions}, method) {
				ops = append(ops, method+" "+path)
			}
		}
	}
	slices.Sort(ops)
	return ops
}

// csrfSender picks who sends op in the CSRF sweep: the most privileged
// persona roleMatrix allows it, so that the CSRF token is all that stops
// the refused requests, or the Organization admin if nobody is allowed it.
// It returns the persona and what that persona gets with a valid token.
func csrfSender(op string) (persona, matrixRow, outcome) {
	for _, row := range roleMatrix {
		if row.op != op {
			continue
		}
		for _, p := range slices.Backward(personas) {
			if o := row.expect[p]; p != asSignedOut && o.status == 0 && o.gap == "" {
				return p, row, o
			}
		}
		return asAdmin, row, row.expect[asAdmin]
	}
	return asAdmin, matrixRow{}, outcome{}
}

// sessionsState is every session's token hash and CSRF token.
func (h *harness) sessionsState(t *testing.T) string {
	t.Helper()
	var s string
	if err := h.pool.QueryRow(t.Context(), `SELECT coalesce(jsonb_agg(jsonb_build_object(
		'tokenHash', encode(token_hash, 'hex'), 'account', account_id, 'csrf', csrf_token, 'expiresAt', expires_at)
		ORDER BY token_hash), '[]')::text FROM sessions`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestEveryUnsafeOperationNeedsTheSessionsCSRFToken sends every unsafe
// operation in openapi.yaml, as a persona allowed it, with a valid request
// but without the session's own CSRF token: no header, an empty one, a
// forged one, another Account's session's token, and the token of another
// session of the same Account. Each must get 403 csrf_token_invalid and
// change nothing, sessions included. The same request with the session's
// own token then gets what roleMatrix says, so it was only the token that
// stopped it.
func TestEveryUnsafeOperationNeedsTheSessionsCSRFToken(t *testing.T) {
	parallel(t)
	s := newMatrixScene(t)
	h := s.h
	ops := unsafeOperations(t)
	if len(ops) < 40 {
		t.Fatalf("openapi.yaml has only %d unsafe operations; is the spec loading?", len(ops))
	}
	for _, op := range ops {
		t.Run(op, func(t *testing.T) {
			var (
				sender *browser
				req    opRequest
				want   outcome
			)
			if op == "POST /api/v1/auth/logout" {
				// Its own session, since the valid request ends it.
				sender = h.sessionFor(s.as[asAdmin].accountID)
				req = opRequest{method: http.MethodPost, path: "/api/v1/auth/logout"}
			} else {
				p, row, o := csrfSender(op)
				if row.op == "" {
					t.Fatalf("%s has no row in roleMatrix: add one", op)
				}
				build := row.build
				if build == nil {
					build = requestBuilders[op]
				}
				req = s.build(op, build, target{slug: s.alpha.slug, o: s.alpha, as: p})
				sender, want = s.as[p], o
			}
			// Another Account's live session, and another live session of the
			// sender's own Account.
			stranger := s.as[asNonMember]
			if stranger.accountID == sender.accountID {
				stranger = s.as[asAdmin]
			}
			twin := h.sessionFor(sender.accountID)
			if twin.csrf == sender.csrf || stranger.csrf == sender.csrf {
				t.Fatal("two sessions share a CSRF token")
			}

			var raw []byte
			if req.body != nil {
				var err error
				if raw, err = json.Marshal(req.body); err != nil {
					t.Fatal(err)
				}
			}
			before := s.state(t) + "\n" + h.sessionsState(t)
			for _, v := range []struct {
				name  string
				token *string
			}{
				{"no header", nil},
				{"an empty header", new("")},
				{"a forged token", new("forged")},
				{"another Account's session's token", &stranger.csrf},
				{"another session's token of the same Account", &twin.csrf},
				{"the token with a character changed", new(sender.csrf[:len(sender.csrf)-1] + flip(sender.csrf[len(sender.csrf)-1]))},
				{"the token with a character added", new(sender.csrf + "A")},
				{"the token cut short", new(sender.csrf[:len(sender.csrf)/2])},
			} {
				header := http.Header{}
				if v.token != nil {
					header[session.CSRFHeader] = []string{*v.token}
				}
				var body io.Reader
				if raw != nil {
					body = bytes.NewReader(raw)
					header.Set("Content-Type", "application/json")
				}
				res := h.send(sender.Client, req.method, req.path, header, body)
				if problem := csrfTokenInvalid.check(res); problem != "" {
					t.Errorf("%s %s with %s: %s", req.method, req.path, v.name, problem)
				}
			}
			if after := s.state(t) + "\n" + h.sessionsState(t); after != before {
				t.Errorf("%s %s without the session's CSRF token changed state:\nbefore %s\nafter  %s", req.method, req.path, before, after)
			}

			// With the session's own token, the request reaches its handler.
			res := h.call(sender, req.method, req.path, req.body)
			if op == "POST /api/v1/auth/logout" {
				wantStatus(t, res, http.StatusNoContent)
				return
			}
			if problem := want.check(res); problem != "" {
				t.Errorf("%s %s with the session's own CSRF token: %s", req.method, req.path, problem)
			}
		})
	}
}

// flip returns a different base64url character than c.
func flip(c byte) string {
	if c == 'A' {
		return "B"
	}
	return "A"
}

// TestCSRFTokenIsBoundToItsSession: every session gets its own CSRF token,
// even for the same Account, signing in again gives a new one, and a token
// works only with the session it was issued to.
func TestCSRFTokenIsBoundToItsSession(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	laptop, phone := h.signedIn("operator"), h.signedIn("operator")
	if laptop.accountID != phone.accountID {
		t.Fatal("the two sign-ins made two Accounts")
	}
	if laptop.csrf == phone.csrf {
		t.Fatal("two sessions of one Account share a CSRF token")
	}
	// refused checks a sign-out from b with token is refused, and leaves
	// b's session working.
	refused := func(t *testing.T, b *browser, token, why string) {
		t.Helper()
		res := h.do(b.Client, http.MethodPost, "/api/v1/auth/logout", http.Header{session.CSRFHeader: {token}})
		if problem := csrfTokenInvalid.check(res); problem != "" {
			t.Errorf("sign-out with %s: %s", why, problem)
		}
		if _, res := h.me(b.Client); res.StatusCode != http.StatusOK {
			t.Errorf("a refused sign-out with %s ended the session: GET /me %d", why, res.StatusCode)
		}
	}
	refused(t, laptop, phone.csrf, "the other session's token")
	refused(t, phone, laptop.csrf, "the other session's token")

	t.Run("signing in again in the same browser", func(t *testing.T) {
		old := laptop.csrf
		wantStatus(t, h.signIn(laptop.Client, "operator"), http.StatusFound)
		laptop.csrf = h.meOf(laptop).CsrfToken
		if laptop.csrf == old {
			t.Error("signing in again kept the CSRF token")
		}
		refused(t, laptop, old, "the replaced session's token")
	})

	t.Run("signing out and in again", func(t *testing.T) {
		old := phone.csrf
		wantStatus(t, h.call(phone, http.MethodPost, "/api/v1/auth/logout", nil), http.StatusNoContent)
		wantStatus(t, h.signIn(phone.Client, "operator"), http.StatusFound)
		phone.csrf = h.meOf(phone).CsrfToken
		if phone.csrf == old {
			t.Error("signing in after signing out reused the CSRF token")
		}
		refused(t, phone, old, "the signed-out session's token")
	})
}

// TestNoCORS: the API never answers a cross-origin request in a way a
// browser would let another origin read or preflight: no
// Access-Control-Allow-* header on any route, for a preflight or a real
// request, signed in or not.
func TestNoCORS(t *testing.T) {
	parallel(t)
	const evil = "https://evil.example"
	wantNoCORS := func(t *testing.T, what string, header http.Header) {
		t.Helper()
		for name := range header {
			if strings.HasPrefix(strings.ToLower(name), "access-control-") {
				t.Errorf("%s: answered with %s: %q, want no CORS headers", what, name, header.Values(name))
			}
		}
	}

	t.Run("preflights", func(t *testing.T) {
		// Not spec requests, so they bypass apitest.
		h := httpapi.NewHandler(&httpapi.Server{Version: "1.2.3", Log: slog.New(slog.DiscardHandler), PublicBaseURL: "https://lookout.contoso.example"})
		spec, err := apitest.Spec()
		if err != nil {
			t.Fatal(err)
		}
		for path, item := range spec.Paths.Map() {
			concrete := placeholder.ReplaceAllStringFunc(path, func(p string) string {
				if p == "{orgSlug}" {
					return "contoso"
				}
				return uuid.NewString()
			})
			for method := range item.Operations() {
				req := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, concrete, nil)
				req.Header.Set("Origin", evil)
				req.Header.Set("Access-Control-Request-Method", method)
				req.Header.Set("Access-Control-Request-Headers", "content-type, x-lookout-csrf")
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				what := fmt.Sprintf("OPTIONS %s preflighting %s", concrete, method)
				wantNoCORS(t, what, rec.Header())
				if rec.Code >= 200 && rec.Code <= 299 {
					t.Errorf("%s: status %d, want an error", what, rec.Code)
				}
			}
		}
	})

	t.Run("requests from another origin", func(t *testing.T) {
		h := newHarness(t, harnessOptions{})
		b := h.signedIn("operator")
		origin := http.Header{"Origin": {evil}}
		for _, res := range []*response{
			h.do(b.Client, http.MethodGet, "/api/v1/me", origin),
			h.do(h.client, http.MethodGet, "/api/v1/me", origin),
			h.do(h.client, http.MethodGet, "/api/v1/meta", origin),
			// Refused for want of a CSRF token.
			h.do(b.Client, http.MethodPost, "/api/v1/auth/logout", origin),
			h.do(h.client, http.MethodGet, "/api/v1/auth/login", origin),
		} {
			wantNoCORS(t, res.method+" "+res.path, res.Header)
		}
		if _, res := h.me(b.Client); res.StatusCode != http.StatusOK {
			t.Errorf("a cross-origin sign-out without a CSRF token ended the session: GET /me %d", res.StatusCode)
		}
	})
}
