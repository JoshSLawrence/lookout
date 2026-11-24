// Package vaultcreds decides which connection Lookout reaches a Rotation
// binding's vault with (ADR-0013): its Registered vault's connection, or,
// for an unregistered vault, the Entra connection of the app registration's
// own Entra tenant. Microsoft Graph is always reached with the latter.
package vaultcreds

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
)

// ErrNotFound means the Registered vault, or, for an unregistered vault, the
// app registration's Entra tenant, is gone from the Organization.
var ErrNotFound = errors.New("the vault's connection is gone")

// Target is whose vault to reach: a binding's, or one about to be made.
type Target struct {
	OrganizationID uuid.UUID
	// EntraTenantID is the app registration's Entra tenant.
	EntraTenantID uuid.UUID
	// RegisteredVaultID is the binding's Registered vault, or nil for an
	// unregistered vault.
	RegisteredVaultID *uuid.UUID
}

// Resolved is the connection a vault is reached with.
type Resolved struct {
	Credentials azure.Credentials
	// RegisteredVault is the Registered vault's name, or "" for an
	// unregistered vault. It's what azure.KeyVaultError.AdviceFor takes.
	RegisteredVault string
	// Connection says which connection it is. Only Organization admins may
	// see it.
	Connection Connection
}

// Connection is an Entra connection, without its client secret.
type Connection struct {
	EntraTenantID uuid.UUID
	// DisplayName is the Entra tenant's.
	DisplayName string
	ClientID    uuid.UUID
	// KeyVersion is the master key version its client secret is sealed
	// with.
	KeyVersion int32
}

// For returns the connection to reach t's vault with, with its client
// secret opened. Resolved.RegisteredVault and Resolved.Connection are set
// even if opening it fails.
func For(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring, t Target) (Resolved, error) {
	if t.RegisteredVaultID == nil {
		row, err := q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: t.OrganizationID, TenantID: t.EntraTenantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return Resolved{}, ErrNotFound
		}
		if err != nil {
			return Resolved{}, fmt.Errorf("read the Entra tenant: %w", err)
		}
		creds, err := entra.OpenCredentials(keys, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
		return Resolved{Credentials: creds, Connection: Connection{
			EntraTenantID: row.TenantID, DisplayName: row.DisplayName, ClientID: row.ClientID, KeyVersion: row.ClientSecretKeyVersion,
		}}, err
	}
	row, err := q.GetRegisteredVaultConnection(ctx, dbq.GetRegisteredVaultConnectionParams{OrganizationID: t.OrganizationID, ID: *t.RegisteredVaultID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Resolved{}, ErrNotFound
	}
	if err != nil {
		return Resolved{}, fmt.Errorf("read the Registered vault's connection: %w", err)
	}
	creds, err := entra.OpenCredentials(keys, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	return Resolved{Credentials: creds, RegisteredVault: row.Name, Connection: Connection{
		EntraTenantID: row.TenantID, DisplayName: row.DisplayName, ClientID: row.ClientID, KeyVersion: row.ClientSecretKeyVersion,
	}}, err
}
