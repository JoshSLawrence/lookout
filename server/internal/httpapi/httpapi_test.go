package httpapi_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
)

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	h := httpapi.NewHandler(&httpapi.Server{
		Version:       "1.2.3",
		Log:           slog.New(slog.DiscardHandler),
		PublicBaseURL: "https://lookout.contoso.example",
	})
	srv := httptest.NewServer(apitest.Validate(t, h))
	t.Cleanup(srv.Close)
	return srv
}

func TestGetMetaReturnsVersionAndPublicBaseURL(t *testing.T) {
	srv := newServer(t)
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
	var meta api.Meta
	if err := json.NewDecoder(res.Body).Decode(&meta); err != nil {
		t.Fatal(err)
	}
	if meta.Version != "1.2.3" {
		t.Errorf("version = %q, want 1.2.3", meta.Version)
	}
	if meta.PublicBaseUrl != "https://lookout.contoso.example" {
		t.Errorf("publicBaseUrl = %q, want https://lookout.contoso.example", meta.PublicBaseUrl)
	}
}

// Methods the spec doesn't list get 405, before CSRF protection can answer
// 403. The request isn't in the spec, so it bypasses apitest.
func TestUnknownMethodsAreNotAllowed(t *testing.T) {
	h := httpapi.NewHandler(&httpapi.Server{Version: "1.2.3", Log: slog.New(slog.DiscardHandler)})
	for _, method := range []string{http.MethodTrace, http.MethodPost, http.MethodDelete} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, "/api/v1/meta", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s /api/v1/meta: status %d, want 405", method, rec.Code)
		}
	}
}
