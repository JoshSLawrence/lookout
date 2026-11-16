// Package azure holds the interfaces Lookout uses to reach Microsoft Graph and
// Key Vault, and selects a real or fake implementation from config.
//
// The interfaces are empty for now. Later slices add methods to them and to
// both implementations.
package azure

import (
	"fmt"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

// Graph reads and writes app registrations and client secrets in an Entra
// tenant through Microsoft Graph.
type Graph interface{}

// KeyVault writes Key Vault secrets.
type KeyVault interface{}

// FakeGraph is an in-memory Graph for development and tests.
type FakeGraph struct{}

// FakeKeyVault is an in-memory KeyVault for development and tests.
type FakeKeyVault struct{}

// Clients are the Azure implementations a process uses.
type Clients struct {
	Graph    Graph
	KeyVault KeyVault
}

// New returns the Azure clients for mode.
func New(mode config.AzureMode) (Clients, error) {
	switch mode {
	case config.AzureFake:
		return Clients{Graph: &FakeGraph{}, KeyVault: &FakeKeyVault{}}, nil
	case config.AzureReal:
		return Clients{}, fmt.Errorf("%s=%s isn't implemented yet: set %s=%s", config.EnvAzure, mode, config.EnvAzure, config.AzureFake)
	default:
		return Clients{}, fmt.Errorf("unknown %s mode %q: set it to %q or %q", config.EnvAzure, mode, config.AzureReal, config.AzureFake)
	}
}
