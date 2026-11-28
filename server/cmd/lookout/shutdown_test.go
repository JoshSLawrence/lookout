package main

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/JoshSLawrence/lookout-v3/server/internal/ops"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// repo is the repository, from this package.
var repo = os.DirFS("../../..")

// compose.yaml and the Helm chart give api and worker longer to stop than
// they take, and the same, so that neither is killed while it's still letting
// a request or a job finish.
func TestGracePeriodsOutlastTheStop(t *testing.T) {
	// For the process to exit once it has stopped.
	const spare = 5 * time.Second
	if apiDrainTimeout <= writeTimeout {
		t.Errorf("api drains for %s, no longer than the write timeout, %s: a request in flight could be cut off", apiDrainTimeout, writeTimeout)
	}
	if worker.StopTimeout != worker.SoftStopTimeout+worker.TidyUpTimeout || workerStopTimeout < worker.StopTimeout+opsDrainTimeout {
		t.Errorf("worker stops within %s, less than it may wait for its jobs and its ops server", workerStopTimeout)
	}
	compose := read(t, "compose.yaml")
	for service, needs := range map[string]time.Duration{"api": apiDrainTimeout, "worker": workerStopTimeout} {
		block := regexp.MustCompile(`(?m)^  ` + service + `:\n((?:(?:    .*)?\n)*)`).FindStringSubmatch(compose)
		if block == nil {
			t.Fatalf("compose.yaml has no %s service", service)
		}
		m := regexp.MustCompile(`(?m)^    stop_grace_period: (\S+)$`).FindStringSubmatch(block[1])
		if m == nil {
			t.Errorf("compose.yaml gives %s no stop_grace_period: Docker allows 10s; give it at least %s", service, needs+spare)
			continue
		}
		inCompose, err := time.ParseDuration(m[1])
		if err != nil {
			t.Errorf("compose.yaml: %s's stop_grace_period: %v", service, err)
		}
		if inCompose < needs+spare {
			t.Errorf("compose.yaml gives %s %s to stop, but it may take %s: make stop_grace_period at least %s", service, inCompose, needs, needs+spare)
		}

		path := "charts/lookout/templates/" + service + ".yaml"
		m = regexp.MustCompile(`(?m)^      terminationGracePeriodSeconds: (\d+)$`).FindStringSubmatch(read(t, path))
		if m == nil {
			t.Errorf("%s sets no terminationGracePeriodSeconds: Kubernetes allows 30s; give it %s, as compose.yaml does", path, inCompose)
			continue
		}
		secs, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatal(err)
		}
		if inChart := time.Duration(secs) * time.Second; inChart != inCompose {
			t.Errorf("%s gives %s %s to stop, and compose.yaml %s: make them the same", path, service, inChart, inCompose)
		}
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := fs.ReadFile(repo, path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// stoppingServer runs serveOn with h and beforeShutdown, as api and worker
// do, until the returned function is called, as a signal would; the error
// serveOn returned comes on the channel.
func stoppingServer(t *testing.T, h func(*http.ServeMux), beforeShutdown func()) (string, func(), <-chan error) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, signal := context.WithCancel(t.Context())
	t.Cleanup(signal)
	mux := http.NewServeMux()
	ops.Register(mux, prometheus.NewRegistry(), ops.UnlessStopping(ctx, func(context.Context) error { return nil }), slog.New(slog.DiscardHandler))
	h(mux)
	errc := make(chan error, 1)
	go func() { errc <- serveOn(ctx, ln, mux, slog.New(slog.DiscardHandler), 10*time.Second, beforeShutdown) }()
	return "http://" + ln.Addr().String(), signal, errc
}

func fetch(t *testing.T, url string) (int, string, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	return res.StatusCode, string(b), err
}

// A request that api is answering when it's told to stop gets its answer.
func TestServeLetsRequestsFinish(t *testing.T) {
	t.Parallel()
	started, finish := make(chan struct{}), make(chan struct{})
	url, signal, errc := stoppingServer(t, func(mux *http.ServeMux) {
		mux.HandleFunc("GET /slow", func(w http.ResponseWriter, _ *http.Request) {
			close(started)
			<-finish
			_, _ = io.WriteString(w, "done")
		})
	}, nil)
	type result struct {
		code int
		body string
		err  error
	}
	got := make(chan result, 1)
	go func() {
		code, body, err := fetch(t, url+"/slow")
		got <- result{code, body, err}
	}()
	<-started
	signal()
	// Shutdown has begun once the server takes no new connections.
	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, _, err := fetch(t, url+"/healthz"); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server still took new connections 5s after it was told to stop")
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(finish)
	if r := <-got; r.err != nil || r.code != http.StatusOK || r.body != "done" {
		t.Errorf("the request in flight got %d %q, %v; want 200 done", r.code, r.body, r.err)
	}
	if err := <-errc; err != nil {
		t.Errorf("serve: %v", err)
	}
}

// While worker waits for its jobs to stop, its ops server still answers, and
// /readyz says it's stopping.
func TestServeAnswersUntilJobsStop(t *testing.T) {
	t.Parallel()
	stopping, stopped := make(chan struct{}), make(chan struct{})
	url, signal, errc := stoppingServer(t, func(*http.ServeMux) {}, func() {
		close(stopping)
		<-stopped
	})
	if code, _, err := fetch(t, url+"/readyz"); err != nil || code != http.StatusOK {
		t.Fatalf("/readyz before stopping = %d, %v; want 200", code, err)
	}
	signal()
	<-stopping
	if code, body, err := fetch(t, url+"/readyz"); err != nil || code != http.StatusServiceUnavailable || body != "stopping\n" {
		t.Errorf("/readyz while the jobs stop = %d %q, %v; want 503 stopping", code, body, err)
	}
	if code, _, err := fetch(t, url+"/healthz"); err != nil || code != http.StatusOK {
		t.Errorf("/healthz while the jobs stop = %d, %v; want 200", code, err)
	}
	if code, _, err := fetch(t, url+"/metrics"); err != nil || code != http.StatusOK {
		t.Errorf("/metrics while the jobs stop = %d, %v; want 200", code, err)
	}
	close(stopped)
	if err := <-errc; err != nil {
		t.Errorf("serve: %v", err)
	}
	if _, _, err := fetch(t, url+"/healthz"); err == nil {
		t.Error("the ops server still answers once the jobs have stopped and it has shut down")
	}
}
