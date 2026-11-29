package azure

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure/graphtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// bearerEchoServer is Entra's token endpoint, which issues token, and a vault and
// Microsoft Graph, which answer every request with echo of the bearer token it
// carried.
func bearerEchoServer(t *testing.T, token string, echo graphtest.EchoAnswer) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":3600}`, token)
			return
		}
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || bearer != token {
			t.Errorf("%s %s carried %.40q, not the token", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		echo.Answer(w, url.Values{"client_secret": {bearer}}.Encode())
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Whatever a vault or Microsoft Graph, or a proxy before either, answers with
// echoes of the bearer token a request carried, in an error's codes or message,
// whole or in part, the error holds none of it: not for a read, which sends
// nothing else, nor for a write.
func TestBearerEchoesNeverLeak(t *testing.T) {
	token := graphtest.BearerToken(t)
	secrets := []string{token}
	for _, part := range graphtest.BearerParts(token) {
		secrets = append(secrets, part)
	}
	creds := Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: "x"}
	for _, echo := range graphtest.BearerEchoAnswers(t) {
		t.Run(echo.Name, func(t *testing.T) {
			srv := bearerEchoServer(t, token, echo)
			kv := NewKeyVaultClient(KeyVaultOptions{AuthorityURL: srv.URL, rewrite: srv.URL}).Tenant(creds)
			_, err := kv.Check(t.Context(), testVaultURI, "x")
			wantNoEcho(t, "a vault read's error", err, secrets...)
			err = kv.SetSecret(t.Context(), testVaultURI, "x", logging.Secret("v"), time.Now().Add(time.Hour), nil)
			wantNoEcho(t, "a vault write's error", err, secrets...)

			tg := NewGraphClient(GraphOptions{AuthorityURL: srv.URL, GraphURL: srv.URL + "/v1.0", MaxRetryWait: time.Millisecond}).Tenant(creds)
			_, err = tg.Application(t.Context(), graphtest.Other)
			wantNoEcho(t, "a Graph read's error", err, secrets...)
			err = tg.RemovePassword(t.Context(), graphtest.Other, uuid.New())
			wantNoEcho(t, "removePassword's error", err, secrets...)
			_, err = tg.AddPassword(t.Context(), graphtest.Other, "Lookout", time.Now().Add(time.Hour))
			wantNoEcho(t, "addPassword's error", err, secrets...)
		})
	}
}

// A read's error keeps the codes and message of an answer that doesn't echo its
// token, bounded, and its problem is read from the answer as it came, echo or not.
func TestReadErrorsKeepWhatDoesntEchoTheToken(t *testing.T) {
	token := graphtest.BearerToken(t)
	creds := Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: "x"}
	answer := func(status int, body string) graphtest.EchoAnswer {
		return graphtest.EchoAnswer{Name: body, Answer: func(w http.ResponseWriter, form string) {
			form, _ = url.QueryUnescape(form)
			_, bearer, _ := strings.Cut(form, "client_secret=")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = fmt.Fprint(w, strings.ReplaceAll(body, "TOKEN", bearer[len(bearer)-20:]))
		}}
	}
	for _, tc := range []struct {
		status        int
		body          string
		problem       KeyVaultProblem
		says, notSays string
	}{
		{403, `{"error":{"code":"Forbidden","message":"Caller is not authorized to perform action on resource.","innererror":{"code":"ForbiddenByRbac"}}}`,
			KeyVaultForbidden, "403 Forbidden/ForbiddenByRbac: Caller is not authorized to perform action on resource.", ""},
		{403, `{"error":{"code":"Forbidden","message":"Client address is not authorized and caller is not a trusted service.","innererror":{"code":"ForbiddenByFirewall"}}}`,
			KeyVaultFirewall, "403 Forbidden/ForbiddenByFirewall: Client address is not authorized", ""},
		{401, `{"error":{"code":"Unauthorized","message":"AKV10032: Invalid issuer. Expected one of https://sts.windows.net/x/."}}`,
			KeyVaultWrongTenant, "401 Unauthorized/: AKV10032: Invalid issuer.", ""},
		// The problem is still read from an echo's message, which isn't kept.
		{401, `{"error":{"code":"Unauthorized","message":"AKV10032: Invalid issuer, for TOKEN."}}`,
			KeyVaultWrongTenant, "401 Unauthorized/", "AKV10032"},
		// Bounded to maxVaultMessage bytes, which is more than MaxCause.
		{404, `{"error":{"code":"VaultNotFound","message":"` + strings.Repeat("long ", 400) + `"}}`,
			KeyVaultUnreachable, "404 VaultNotFound/: " + strings.Repeat("long ", 70), strings.Repeat("long ", maxVaultMessage/len("long ")+1)},
	} {
		t.Run(tc.body[:min(len(tc.body), 60)], func(t *testing.T) {
			srv := bearerEchoServer(t, token, answer(tc.status, tc.body))
			_, err := NewKeyVaultClient(KeyVaultOptions{AuthorityURL: srv.URL, rewrite: srv.URL}).Tenant(creds).Check(t.Context(), testVaultURI, "x")
			var ke *KeyVaultError
			if !errors.As(err, &ke) || ke.Problem != tc.problem || !strings.Contains(err.Error(), tc.says) ||
				tc.notSays != "" && strings.Contains(err.Error(), tc.notSays) {
				t.Errorf("%v, want %s saying %q and not %q", err, tc.problem, tc.says, tc.notSays)
			}
		})
	}
	for _, tc := range []struct {
		status        int
		body          string
		problem       ConnectionProblem
		says, notSays string
	}{
		{403, `{"error":{"code":"Authorization_RequestDenied","message":"Insufficient privileges to complete the operation."}}`,
			ProblemConsentMissing, "403 Authorization_RequestDenied: Insufficient privileges to complete the operation.", ""},
		{401, `{"error":{"code":"InvalidAuthenticationToken","message":"Access token validation failure for TOKEN."}}`,
			ProblemConsentMissing, "401 InvalidAuthenticationToken", "validation failure"},
		{400, `{"error":{"code":"Request_BadRequest","message":"` + strings.Repeat("long ", 200) + `"}}`,
			ProblemFailed, "400 Request_BadRequest: long long", strings.Repeat("long ", 70)},
	} {
		t.Run(tc.body[:min(len(tc.body), 60)], func(t *testing.T) {
			srv := bearerEchoServer(t, token, answer(tc.status, tc.body))
			_, err := NewGraphClient(GraphOptions{AuthorityURL: srv.URL, GraphURL: srv.URL + "/v1.0"}).Tenant(creds).Application(t.Context(), graphtest.Other)
			if err == nil || ProblemOf(err) != tc.problem || !strings.Contains(err.Error(), tc.says) ||
				tc.notSays != "" && strings.Contains(err.Error(), tc.notSays) {
				t.Errorf("%v (%s), want %s saying %q and not %q", err, ProblemOf(err), tc.problem, tc.says, tc.notSays)
			}
		})
	}
}

// A delta query Graph refuses for a B2C tenant, or a delta link it no longer
// takes, is told by its code however the token reads: what's kept of a code is
// never dropped for having a few characters of the token by chance.
func TestDeltaCodesWhateverTheToken(t *testing.T) {
	creds := Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: "x"}
	refusal := graphtest.EchoAnswer{Name: "B2C", Answer: func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"error":{"code":"Request_UnsupportedQuery","message":"Change enumeration is not supported for requested tenant."}}`)
	}}
	expired := graphtest.EchoAnswer{Name: "expired", Answer: func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"error":{"code":"Directory_ExpiredPageToken","message":"The page token has expired."}}`)
	}}
	for range 300 {
		token := graphtest.BearerToken(t)
		srv := bearerEchoServer(t, token, refusal)
		g := NewGraphClient(GraphOptions{AuthorityURL: srv.URL, GraphURL: srv.URL + "/v1.0"}).Tenant(creds)
		if _, err := g.ApplicationsDelta(t.Context(), ""); !errors.Is(err, ErrDeltaUnsupported) {
			t.Fatalf("%v isn't taken for a B2C tenant's refusal", err)
		}
		srv.Close()
		srv = bearerEchoServer(t, token, expired)
		g = NewGraphClient(GraphOptions{AuthorityURL: srv.URL, GraphURL: srv.URL + "/v1.0"}).Tenant(creds)
		if _, err := g.ApplicationsDelta(t.Context(), srv.URL+"/v1.0/applications/delta?$deltatoken=x"); !errors.Is(err, ErrDeltaExpired) {
			t.Fatalf("%v isn't taken for an expired delta link", err)
		}
		srv.Close()
	}
}
