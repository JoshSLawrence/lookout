// Package auth holds the identity provider interface behind sign-in, and
// selects a real or fake implementation from config.
//
// The interface is empty for now. A later slice adds the Entra OIDC flow,
// whose callback is reserved at GET /api/v1/auth/callback.
package auth

import (
	"fmt"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

// IdentityProvider signs people in through the sign-in app registration.
type IdentityProvider interface{}

// FakeIdentityProvider is an in-memory IdentityProvider for development and
// tests.
type FakeIdentityProvider struct{}

// New returns the IdentityProvider for mode.
func New(mode config.AzureMode) (IdentityProvider, error) {
	switch mode {
	case config.AzureFake:
		return &FakeIdentityProvider{}, nil
	case config.AzureReal:
		return nil, fmt.Errorf("%s=%s isn't implemented yet for sign-in: set %s=%s", config.EnvAzure, mode, config.EnvAzure, config.AzureFake)
	default:
		return nil, fmt.Errorf("unknown %s mode %q: set it to %q or %q", config.EnvAzure, mode, config.AzureReal, config.AzureFake)
	}
}
