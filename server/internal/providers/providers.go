// Package providers wires up the external services a Lookout process talks
// to (Graph, Key Vault, mail and sign-in), picking real or fake
// implementations from LOOKOUT_AZURE.
package providers

import (
	"errors"

	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// Set is every external service a process uses.
type Set struct {
	Azure    azure.Clients
	Mail     mail.Sender
	Identity auth.IdentityProvider
}

// New builds the Set for mode, reporting every service it can't build.
func New(mode config.AzureMode) (Set, error) {
	az, azErr := azure.New(mode)
	m, mailErr := mail.New(mode)
	id, idErr := auth.New(mode)
	if err := errors.Join(azErr, mailErr, idErr); err != nil {
		return Set{}, err
	}
	return Set{Azure: az, Mail: m, Identity: id}, nil
}
