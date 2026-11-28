package ops_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/ops"
)

func serve(t *testing.T, ready ops.ReadyFunc) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	ops.Register(mux, ops.NewRegistry("test"), ready, slog.New(slog.DiscardHandler))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(b)
}

func TestEndpoints(t *testing.T) {
	ok := func(context.Context) error { return nil }
	down := func(context.Context) error { return errors.New("postgres is down") }

	srv := serve(t, ok)
	if code, _ := get(t, srv.URL+"/healthz"); code != http.StatusOK {
		t.Errorf("/healthz = %d, want 200", code)
	}
	if code, _ := get(t, srv.URL+"/readyz"); code != http.StatusOK {
		t.Errorf("/readyz = %d, want 200", code)
	}
	code, body := get(t, srv.URL+"/metrics")
	if code != http.StatusOK || !strings.Contains(body, `lookout_build_info{component="test"`) {
		t.Errorf("/metrics = %d without lookout_build_info:\n%s", code, body)
	}

	srv = serve(t, down)
	if code, _ := get(t, srv.URL+"/healthz"); code != http.StatusOK {
		t.Errorf("/healthz while not ready = %d, want 200", code)
	}
	if code, body := get(t, srv.URL+"/readyz"); code != http.StatusServiceUnavailable || strings.Contains(body, "postgres") {
		t.Errorf("/readyz while not ready = %d %q, want 503 without internal detail", code, body)
	}
}

// Once the process is told to stop, /readyz says so, whatever else is true,
// and /healthz still answers: a stopping process is alive.
func TestReadyzWhileStopping(t *testing.T) {
	t.Parallel()
	stopping, stop := context.WithCancel(t.Context())
	srv := serve(t, ops.UnlessStopping(stopping, func(context.Context) error { return nil }))
	if code, body := get(t, srv.URL+"/readyz"); code != http.StatusOK || body != "ready\n" {
		t.Errorf("/readyz before stopping = %d %q, want 200 ready", code, body)
	}
	stop()
	if code, body := get(t, srv.URL+"/readyz"); code != http.StatusServiceUnavailable || body != "stopping\n" {
		t.Errorf("/readyz while stopping = %d %q, want 503 stopping", code, body)
	}
	if code, _ := get(t, srv.URL+"/healthz"); code != http.StatusOK {
		t.Errorf("/healthz while stopping = %d, want 200", code)
	}
}
