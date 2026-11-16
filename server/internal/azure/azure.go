// Package azure holds the interfaces Lookout uses to reach Microsoft Graph and
// Key Vault, and selects a real or fake implementation from config.
//
// GraphClient talks to Microsoft Graph, and FakeGraph is a seeded in-memory
// stand-in that tests control. KeyVaultClient talks to Key Vault's data
// plane, and FakeKeyVault is an in-memory stand-in.
package azure

import (
	"fmt"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

// Clients are the Azure implementations a process uses.
type Clients struct {
	Graph    Graph
	KeyVault KeyVault
}

// New returns the Azure clients for mode. metrics, if set, counts Graph
// throttling.
func New(mode config.AzureMode, metrics *Metrics) (Clients, error) {
	switch mode {
	case config.AzureFake:
		g := NewFakeGraph()
		g.Metrics = metrics
		return Clients{Graph: g, KeyVault: NewFakeKeyVault()}, nil
	case config.AzureReal:
		return Clients{Graph: NewGraphClient(GraphOptions{Metrics: metrics}), KeyVault: NewKeyVaultClient(KeyVaultOptions{})}, nil
	default:
		return Clients{}, fmt.Errorf("unknown %s mode %q: set it to %q or %q", config.EnvAzure, mode, config.AzureReal, config.AzureFake)
	}
}
