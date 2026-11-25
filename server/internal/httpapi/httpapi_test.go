package httpapi_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
)

func newServer(t *testing.T, projectLinks bool) *httptest.Server {
	t.Helper()
	h := httpapi.NewHandler(&httpapi.Server{
		Version:       "1.2.3",
		ProjectLinks:  projectLinks,
		Log:           slog.New(slog.DiscardHandler),
		PublicBaseURL: "https://lookout.contoso.example",
	})
	srv := httptest.NewServer(apitest.Validate(t, h))
	t.Cleanup(srv.Close)
	return srv
}

// GET /api/v1/meta answers anyone, signed in or not, so it never says which
// version is running: that would help someone looking for deployments of a
// vulnerable release. Signed-in Accounts get it from GET /api/v1/me.
func TestGetMetaLeavesOutTheVersion(t *testing.T) {
	t.Parallel()
	for _, projectLinks := range []bool{true, false} {
		t.Run(fmt.Sprintf("projectLinks=%t", projectLinks), func(t *testing.T) {
			srv := newServer(t, projectLinks)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/api/v1/meta", nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", res.StatusCode)
			}
			body, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatal(err)
			}

			var fields map[string]json.RawMessage
			if err := json.Unmarshal(body, &fields); err != nil {
				t.Fatal(err)
			}
			if _, ok := fields["version"]; ok {
				t.Errorf("GET /api/v1/meta has a version, which it mustn't tell anyone who isn't signed in: %s", body)
			}
			if bytes.Contains(body, []byte("1.2.3")) {
				t.Errorf("GET /api/v1/meta mentions the running version: %s", body)
			}

			var meta api.Meta
			if err := json.Unmarshal(body, &meta); err != nil {
				t.Fatal(err)
			}
			if meta.PublicBaseUrl != "https://lookout.contoso.example" {
				t.Errorf("publicBaseUrl = %q, want https://lookout.contoso.example", meta.PublicBaseUrl)
			}
			if meta.ProjectLinks != projectLinks {
				t.Errorf("projectLinks = %t, want %t", meta.ProjectLinks, projectLinks)
			}
		})
	}
}

// Methods the spec doesn't list get 405, before CSRF protection can answer
// 403. The request isn't in the spec, so it bypasses apitest.
func TestUnknownMethodsAreNotAllowed(t *testing.T) {
	t.Parallel()
	h := httpapi.NewHandler(&httpapi.Server{Version: "1.2.3", Log: slog.New(slog.DiscardHandler)})
	for _, method := range []string{http.MethodTrace, http.MethodPost, http.MethodDelete} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, "/api/v1/meta", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s /api/v1/meta: status %d, want 405", method, rec.Code)
		}
	}
}
