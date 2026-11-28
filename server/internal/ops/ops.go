// Package ops serves the operational endpoints every Lookout process
// exposes: /healthz, /readyz and the Prometheus /metrics.
package ops

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/JoshSLawrence/lookout-v3/server/internal/version"
)

// ReadyFunc reports whether the process can serve traffic.
type ReadyFunc func(ctx context.Context) error

// ErrStopping is what UnlessStopping's ReadyFunc returns once the process has
// been told to stop.
var ErrStopping = errors.New("stopping")

// UnlessStopping is ready, until stopping is done: from then on the process is
// stopping, so it isn't ready, whatever ready says.
func UnlessStopping(stopping context.Context, ready ReadyFunc) ReadyFunc {
	return func(ctx context.Context) error {
		if stopping.Err() != nil {
			return ErrStopping
		}
		return ready(ctx)
	}
}

// NewRegistry returns a Prometheus registry with the Go runtime, process and
// lookout_build_info collectors registered.
func NewRegistry(component string) *prometheus.Registry {
	reg := prometheus.NewRegistry()
	buildInfo := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "lookout_build_info",
		Help: "Always 1. Labelled with the version and component of this process.",
	}, []string{"version", "component"})
	buildInfo.WithLabelValues(version.Version, component).Set(1)
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		buildInfo,
	)
	return reg
}

// Register adds GET /healthz, GET /readyz and GET /metrics to mux.
//
// /healthz answers as long as the process is running. /readyz runs ready and
// answers 503 if it fails: "stopping" for ErrStopping, and "not ready" for
// anything else.
func Register(mux *http.ServeMux, reg *prometheus.Registry, ready ReadyFunc, log *slog.Logger) {
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeText(w, http.StatusOK, "ok")
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		err := ready(ctx)
		if errors.Is(err, ErrStopping) {
			writeText(w, http.StatusServiceUnavailable, "stopping")
			return
		}
		if err != nil {
			log.WarnContext(ctx, "not ready", "error", err)
			writeText(w, http.StatusServiceUnavailable, "not ready")
			return
		}
		writeText(w, http.StatusOK, "ready")
	})
	mux.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg}))
}

func writeText(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body + "\n"))
}
