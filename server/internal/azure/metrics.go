package azure

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
)

// Metrics count how often Microsoft Graph throttles Lookout, and how often
// Lookout falls back to a connection's previous client secret. A nil *Metrics
// counts nothing.
type Metrics struct {
	throttles *prometheus.CounterVec
	waited    *prometheus.CounterVec
	fallbacks *prometheus.CounterVec
}

// NewMetrics registers Lookout's Azure metrics with reg.
func NewMetrics(reg prometheus.Registerer) (*Metrics, error) {
	m := &Metrics{
		throttles: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lookout_graph_throttled_total",
			Help: "Microsoft Graph requests that were throttled (429, or 503 with Retry-After) and retried, by Entra tenant.",
		}, []string{"tenant_id"}),
		waited: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lookout_graph_throttle_wait_seconds_total",
			Help: "Time spent waiting before retrying throttled Microsoft Graph requests, by Entra tenant.",
		}, []string{"tenant_id"}),
		fallbacks: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lookout_connection_secret_fallbacks_total",
			Help: "Tokens got with a connection's previous client secret, because Entra refused the one a self-rotation had just switched to, by connection (entra, mail or key_vault).",
		}, []string{"connection"}),
	}
	for _, c := range []prometheus.Collector{m.throttles, m.waited, m.fallbacks} {
		if err := reg.Register(c); err != nil {
			var already prometheus.AlreadyRegisteredError
			if !errors.As(err, &already) {
				return nil, fmt.Errorf("register Azure metrics: %w", err)
			}
		}
	}
	return m, nil
}

func (m *Metrics) throttled(tenantID uuid.UUID, wait time.Duration) {
	if m == nil {
		return
	}
	m.throttles.WithLabelValues(tenantID.String()).Inc()
	m.waited.WithLabelValues(tenantID.String()).Add(wait.Seconds())
}

func (m *Metrics) fellBack(connection string) {
	if m == nil {
		return
	}
	m.fallbacks.WithLabelValues(connection).Inc()
}
