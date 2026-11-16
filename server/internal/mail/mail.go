// Package mail holds the interface Lookout sends notification email through,
// and selects a real or fake implementation from config.
//
// The interface is empty for now. A later slice adds sending through each
// Organization's Mail connection.
package mail

import (
	"fmt"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

// Sender sends notification email.
type Sender interface{}

// FakeSender is an in-memory Sender for development and tests.
type FakeSender struct{}

// New returns the Sender for mode.
func New(mode config.AzureMode) (Sender, error) {
	switch mode {
	case config.AzureFake:
		return &FakeSender{}, nil
	case config.AzureReal:
		return nil, fmt.Errorf("%s=%s isn't implemented yet for mail: set %s=%s", config.EnvAzure, mode, config.EnvAzure, config.AzureFake)
	default:
		return nil, fmt.Errorf("unknown %s mode %q: set it to %q or %q", config.EnvAzure, mode, config.AzureReal, config.AzureFake)
	}
}
