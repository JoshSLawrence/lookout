package azure

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// leakCanary stands in for a connection's client secret, or a value
// Graph generated. No error below may contain it.
const leakCanary = "canary-3b9d-azure-client-secret-value"

// noCanaryIn fails the test if err, formatted any way a caller or the log
// might, contains the canary in any of the forms it was sent or echoed in.
func noCanaryIn(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: no error", what)
	}
	var buf bytes.Buffer
	logging.New(&buf, slog.LevelDebug).Debug("failed", "error", err)
	for _, out := range []string{err.Error(), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err), buf.String()} {
		if strings.Contains(out, leakCanary) || strings.Contains(out, url.QueryEscape("="+leakCanary)) {
			t.Errorf("%s: the error holds the client secret: %s", what, out)
		}
	}
}

// TestTokenErrorsNeverEchoTheRequest covers a token endpoint whose error
// answer echoes the form Lookout posted, client_secret included, in every
// part of the answer Lookout might read: the error description, an error
// URI, or a plain-text or HTML body. Neither the error CheckToken returns,
// for Graph or Key Vault, nor the one a Graph or vault call returns after its
// token request fails holds the client secret.
func TestTokenErrorsNeverEchoTheRequest(t *testing.T) {
	answers := map[string]func(w http.ResponseWriter, form string){
		"a known AADSTS code": func(w http.ResponseWriter, form string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprintf(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided. Request: %s","error_codes":[7000215]}`, form)
		},
		"an unknown AADSTS code and an error URI": func(w http.ResponseWriter, form string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":"invalid_request","error_description":"AADSTS9999999: %s","error_uri":"https://login.example/error?%s"}`, form, form)
		},
		"a retryable code": func(w http.ResponseWriter, form string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":"temporarily_unavailable","error_description":"AADSTS50196: %s"}`, form)
		},
		"an HTML server error": func(w http.ResponseWriter, form string) {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprintf(w, `<html><body>upstream failed for %s</body></html>`, form)
		},
		"a form-encoded error": func(w http.ResponseWriter, form string) {
			w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, "error=invalid_client&error_description=%s", url.QueryEscape(form))
		},
		"a success that isn't a token": func(w http.ResponseWriter, form string) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = fmt.Fprintf(w, "echo %s", form)
		},
	}
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			// The answer echoes the form as Lookout sent it, once the
			// request shows it did send the client secret.
			form := url.Values{"grant_type": {"client_credentials"}, "client_id": {testClient.String()}, "client_secret": {leakCanary}}.Encode()
			var echoed atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Error(err)
				}
				if r.PostForm.Get("client_secret") != leakCanary {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				echoed.Store(true)
				answer(w, form)
			}))
			t.Cleanup(srv.Close)
			g := NewGraphClient(GraphOptions{AuthorityURL: srv.URL, GraphURL: srv.URL + "/v1.0", MaxRetries: 1,
				sleep: func(context.Context, time.Duration) error { return nil }})
			tg := g.Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: logging.Secret(leakCanary)})
			noCanaryIn(t, "CheckToken", tg.CheckToken(t.Context()))
			_, err := tg.AddPassword(t.Context(), uuid.New(), "Lookout", time.Now().Add(time.Hour))
			noCanaryIn(t, "AddPassword", err)
			if !echoed.Load() {
				t.Fatal("the token endpoint never saw the client secret, so nothing was echoed")
			}
			// A Key Vault connection's token, or an Entra connection's for a
			// vault.
			echoed.Store(false)
			kv := NewKeyVaultClient(KeyVaultOptions{AuthorityURL: srv.URL}).
				Tenant(Credentials{TenantID: testTenant, ClientID: testClient, ClientSecret: logging.Secret(leakCanary)})
			noCanaryIn(t, "Key Vault CheckToken", kv.CheckToken(t.Context()))
			_, err = kv.Check(t.Context(), testVaultURI, "contoso-secret")
			noCanaryIn(t, "Key Vault Check", err)
			if !echoed.Load() {
				t.Fatal("the token endpoint never saw the client secret for a Key Vault token")
			}
		})
	}
}

// TestAddPasswordAnswersNeverReachErrors covers addPassword answers that
// hold a generated value but can't be used: malformed, truncated, or
// missing a field. The error says what went wrong without the value, so
// it can't reach the log, the job queue or a binding's last error.
func TestAddPasswordAnswersNeverReachErrors(t *testing.T) {
	app := uuid.New()
	for name, body := range map[string]string{
		"truncated":           `{"keyId":"` + uuid.NewString() + `","secretText":"` + leakCanary,
		"a bad key ID":        `{"keyId":"` + leakCanary + `","secretText":"` + leakCanary + `"}`,
		"no key ID":           `{"secretText":"` + leakCanary + `","displayName":"Lookout"}`,
		"a mistyped field":    `{"secretText":"` + leakCanary + `","hint":7,"keyId":"` + uuid.NewString() + `"}`,
		"a mistyped expiry":   `{"secretText":"` + leakCanary + `","endDateTime":"tomorrow","keyId":"` + uuid.NewString() + `"}`,
		"trailing garbage":    `{"secretText":"` + leakCanary + `","keyId":"` + uuid.NewString() + `"} ` + leakCanary,
		"not an object":       `["` + leakCanary + `"]`,
		"a value as the hint": `{"secretText":"` + leakCanary + `","hint":{"v":"` + leakCanary + `"},"keyId":"` + uuid.NewString() + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeMicrosoft(t)
			f.json("/applications/"+app.String()+"/addPassword", http.StatusOK, body)
			tg, _ := f.client(t, GraphOptions{})
			_, err := tg.AddPassword(t.Context(), app, "Lookout", time.Now().Add(time.Hour))
			noCanaryIn(t, "AddPassword", err)
		})
	}
}
