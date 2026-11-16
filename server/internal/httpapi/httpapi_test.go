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
		Version: "1.2.3",
		Log:     slog.New(slog.DiscardHandler),
	})
	srv := httptest.NewServer(apitest.Validate(t, h))
	t.Cleanup(srv.Close)
	return srv
}

func TestGetMetaReturnsVersion(t *testing.T) {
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
}
