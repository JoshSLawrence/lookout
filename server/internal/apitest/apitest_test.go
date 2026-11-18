package apitest_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
)

// recorder is an apitest.TB that collects failures instead of failing.
type recorder struct{ errs []string }

func (*recorder) Helper() {}
func (r *recorder) Errorf(format string, args ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

func respond(status int, contentType, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
}

func run(t *testing.T, h http.Handler, method, path string) *recorder {
	t.Helper()
	rec := &recorder{}
	req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
	apitest.Validate(rec, h).ServeHTTP(httptest.NewRecorder(), req)
	return rec
}

func TestValidResponsePasses(t *testing.T) {
	rec := run(t, respond(http.StatusOK, "application/json", `{"publicBaseUrl":"https://lookout.contoso.example","projectLinks":true}`), http.MethodGet, "/api/v1/meta")
	if len(rec.errs) != 0 {
		t.Fatalf("valid response was rejected: %v", rec.errs)
	}
}

func TestWrongResponsesFail(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		contentType string
		body        string
		want        string
	}{
		{"wrong type", http.StatusOK, "application/json", `{"publicBaseUrl":"https://lookout.contoso.example","projectLinks":"yes"}`, "response 200"},
		{"missing required field", http.StatusOK, "application/json", `{}`, "response 200"},
		{"undocumented field", http.StatusOK, "application/json", `{"version":"1","publicBaseUrl":"https://lookout.contoso.example","projectLinks":true}`, "response 200"},
		{"empty public base URL", http.StatusOK, "application/json", `{"publicBaseUrl":"","projectLinks":true}`, "response 200"},
		{"undocumented status", http.StatusCreated, "application/json", `{"publicBaseUrl":"https://lookout.contoso.example","projectLinks":true}`, "response 201"},
		{"wrong content type", http.StatusOK, "text/plain", `version 1`, "response 200"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := run(t, respond(tc.status, tc.contentType, tc.body), http.MethodGet, "/api/v1/meta")
			if len(rec.errs) == 0 {
				t.Fatalf("response %d %s %q passed validation, want a failure", tc.status, tc.contentType, tc.body)
			}
			if !strings.Contains(rec.errs[0], tc.want) {
				t.Errorf("failure %q doesn't mention %q", rec.errs[0], tc.want)
			}
		})
	}
}

func TestAllowInvalidRequestsStillValidatesResponses(t *testing.T) {
	rec := &recorder{}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/auth/fake/authorize?state=s", nil)
	h := respond(http.StatusOK, "application/json", `{"unexpected":true}`)
	apitest.Validate(rec, h, apitest.AllowInvalidRequests()).ServeHTTP(httptest.NewRecorder(), req)
	if len(rec.errs) != 1 || !strings.Contains(rec.errs[0], "response 200") {
		t.Errorf("failures = %v, want exactly the invalid response", rec.errs)
	}
}

func TestHTMLResponsesAreValidated(t *testing.T) {
	const query = "?state=s&nonce=n&code_challenge_method=S256&code_challenge=E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if rec := run(t, respond(http.StatusOK, "text/html; charset=utf-8", "<!doctype html>"), http.MethodGet, "/api/v1/auth/fake/authorize"+query); len(rec.errs) != 0 {
		t.Errorf("a valid HTML page was rejected: %v", rec.errs)
	}
}

func TestUndocumentedRequestFails(t *testing.T) {
	ok := respond(http.StatusOK, "application/json", `{"publicBaseUrl":"https://lookout.contoso.example","projectLinks":true}`)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/nope"},
		{http.MethodPost, "/api/v1/meta"},
	} {
		if rec := run(t, ok, tc.method, tc.path); len(rec.errs) == 0 {
			t.Errorf("%s %s passed validation, want a failure", tc.method, tc.path)
		}
	}
}
