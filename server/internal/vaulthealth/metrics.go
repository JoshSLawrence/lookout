package vaulthealth

import (
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

// The kinds of thing that are checked, as lookout_vault_checks_total names them.
const (
	KindVault      = "vault"
	KindConnection = "connection"
	// KindEntraConnection is an Entra connection's Key Vault token.
	KindEntraConnection = "entra_connection"
)

// Metrics count checks. A nil *Metrics counts nothing.
type Metrics struct {
	checks *prometheus.CounterVec
}

// NewMetrics registers the metrics of checks with reg.
func NewMetrics(reg prometheus.Registerer) (*Metrics, error) {
	m := &Metrics{checks: prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "lookout_vault_checks_total",
		Help: "Health checks of Registered vaults, Key Vault connections and Entra connections' Key Vault tokens, scheduled or asked for, by kind (vault, connection or entra_connection) and outcome (passed or failed).",
	}, []string{"kind", "outcome"})}
	if err := reg.Register(m.checks); err != nil {
		already, ok := errors.AsType[prometheus.AlreadyRegisteredError](err)
		if !ok {
			return nil, fmt.Errorf("register the metrics of vault checks: %w", err)
		}
		if c, ok := already.ExistingCollector.(*prometheus.CounterVec); ok {
			m.checks = c
		}
	}
	return m, nil
}

// Count counts a check of a kind.
func (m *Metrics) Count(kind string, o Outcome) {
	if m == nil {
		return
	}
	outcome := "passed"
	if o.Problem != "" {
		outcome = "failed"
	}
	m.checks.WithLabelValues(kind, outcome).Inc()
}
