// Package prevsecret finds the client secret a connection had before its last
// self-rotation, for the Azure clients to fall back to while Entra refuses the
// new one (ADR-0014). Package selfrotation keeps it, for an hour.
//
// The database decides whether it may still be used, by its own clock, each
// time one is needed: neither process's clock matters, and nothing depends on
// the worker having deleted it.
package prevsecret

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// Opener opens a client secret sealed for a connection.
type Opener func(version int32, ciphertext []byte) (logging.Secret, error)

// ForEntra is the fallback of the Entra tenant's Entra connection. q mustn't
// be in a transaction: a call made long after it may need the fallback.
func ForEntra(q *dbq.Queries, tenantID uuid.UUID, open Opener) *azure.Fallback {
	return &azure.Fallback{Connection: azure.ConnectionEntra, ID: tenantID.String(), Find: func(ctx context.Context) (*azure.PreviousSecret, error) {
		row, err := q.GetPreviousEntraClientSecret(ctx, tenantID)
		return found(row, err, open)
	}}
}

// ForMail is the fallback of the Organization's Mail connection, as ForEntra.
func ForMail(q *dbq.Queries, orgID uuid.UUID, open Opener) *azure.Fallback {
	return &azure.Fallback{Connection: azure.ConnectionMail, ID: orgID.String(), Find: func(ctx context.Context) (*azure.PreviousSecret, error) {
		row, err := q.GetPreviousMailClientSecret(ctx, orgID)
		return found(dbq.GetPreviousEntraClientSecretRow(row), err, open)
	}}
}

// ForKeyVault is the fallback of the Key Vault connection, as ForEntra.
func ForKeyVault(q *dbq.Queries, id uuid.UUID, open Opener) *azure.Fallback {
	return &azure.Fallback{Connection: azure.ConnectionKeyVault, ID: id.String(), Find: func(ctx context.Context) (*azure.PreviousSecret, error) {
		row, err := q.GetPreviousKeyVaultClientSecret(ctx, id)
		return found(dbq.GetPreviousEntraClientSecretRow(row), err, open)
	}}
}

// found is what a query answered, as azure.Fallback's Find returns it.
func found(row dbq.GetPreviousEntraClientSecretRow, err error, open Opener) (*azure.PreviousSecret, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the connection's previous client secret: %w", err)
	}
	p := &azure.PreviousSecret{UsableFor: time.Duration(row.UsableMicros) * time.Microsecond}
	if p.UsableFor <= 0 {
		// The hour ended as the query ran.
		return nil, nil
	}
	p.ClientSecret, err = open(row.KeyVersion, row.Ciphertext)
	if err != nil {
		return p, fmt.Errorf("open the connection's previous client secret: %w", err)
	}
	return p, nil
}
