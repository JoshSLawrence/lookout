// Package providers wires up the external services a Lookout process talks
// to (Graph, Key Vault, mail and sign-in), picking real or fake
// implementations from LOOKOUT_AZURE.
package providers

import (
	"errors"
	"log/slog"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// Set is every external service a process uses.
type Set struct {
	Azure    azure.Clients
	Mail     mail.Mailer
	Identity auth.IdentityProvider
}

// New builds the Set that cfg selects, reporting every service it can't
// build. reg, if set, receives the Azure metrics, and log, if set, records
// falling back to a connection's previous client secret.
func New(cfg config.Config, reg prometheus.Registerer, log *slog.Logger) (Set, error) {
	var metrics *azure.Metrics
	var metricsErr error
	if reg != nil {
		metrics, metricsErr = azure.NewMetrics(reg)
	}
	az, azErr := azure.New(cfg.Azure, metrics, log)
	m, mailErr := mail.New(cfg, metrics, log)
	id, idErr := auth.New(cfg)
	if err := errors.Join(metricsErr, azErr, mailErr, idErr); err != nil {
		return Set{}, err
	}
	return Set{Azure: az, Mail: m, Identity: id}, nil
}
