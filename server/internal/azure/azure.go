// Package azure holds the interfaces Lookout uses to reach Microsoft Graph and
// Key Vault, and selects a real or fake implementation from config.
//
// GraphClient talks to Microsoft Graph, and FakeGraph is a seeded in-memory
// stand-in that tests control. KeyVaultClient talks to Key Vault's data
// plane, and FakeKeyVault is an in-memory stand-in.
package azure

import (
	"fmt"
	"log/slog"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

// Clients are the Azure implementations a process uses.
type Clients struct {
	Graph    Graph
	KeyVault KeyVault
}

// New returns the Azure clients for mode. metrics, if set, counts Graph
// throttling, and falling back to a connection's previous client secret, which
// log, if set, records too.
func New(mode config.AzureMode, metrics *Metrics, log *slog.Logger) (Clients, error) {
	switch mode {
	case config.AzureFake:
		g := NewFakeGraph()
		g.Metrics, g.Log = metrics, log
		k := NewFakeKeyVault()
		k.Metrics, k.Log = metrics, log
		return Clients{Graph: g, KeyVault: k}, nil
	case config.AzureReal:
		return Clients{
			Graph:    NewGraphClient(GraphOptions{Metrics: metrics, Log: log}),
			KeyVault: NewKeyVaultClient(KeyVaultOptions{Metrics: metrics, Log: log}),
		}, nil
	default:
		return Clients{}, fmt.Errorf("unknown %s mode %q: set it to %q or %q", config.EnvAzure, mode, config.AzureReal, config.AzureFake)
	}
}
