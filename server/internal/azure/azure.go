// Package azure holds the interfaces Lookout uses to reach Microsoft Graph and
// Key Vault, and selects a real or fake implementation from config.
//
// Graph is implemented: GraphClient talks to Microsoft Graph, and FakeGraph
// is a seeded in-memory stand-in that tests control. KeyVault is still
// empty; a later slice adds it.
package azure

import (
	"fmt"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

// KeyVault writes Key Vault secrets.
type KeyVault interface{}

// FakeKeyVault is an in-memory KeyVault for development and tests.
type FakeKeyVault struct{}

// Clients are the Azure implementations a process uses.
type Clients struct {
	Graph Graph
	// KeyVault is nil in real mode until Key Vault is implemented.
	KeyVault KeyVault
}

// New returns the Azure clients for mode. metrics, if set, counts Graph
// throttling.
func New(mode config.AzureMode, metrics *Metrics) (Clients, error) {
	switch mode {
	case config.AzureFake:
		g := NewFakeGraph()
		g.Metrics = metrics
		return Clients{Graph: g, KeyVault: &FakeKeyVault{}}, nil
	case config.AzureReal:
		return Clients{Graph: NewGraphClient(GraphOptions{Metrics: metrics})}, nil
	default:
		return Clients{}, fmt.Errorf("unknown %s mode %q: set it to %q or %q", config.EnvAzure, mode, config.AzureReal, config.AzureFake)
	}
}
