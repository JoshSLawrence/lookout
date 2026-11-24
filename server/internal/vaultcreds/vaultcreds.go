// Package vaultcreds decides which connection Lookout reaches a Rotation
// binding's vault with (ADR-0013): its Registered vault's connection, or,
// for an unregistered vault, the one recorded when it was created or moved,
// which is the Entra connection of the app registration's own Entra tenant
// unless an Organization admin chose another. Microsoft Graph is always
// reached with the app registration's own Entra tenant's.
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
// Entra tenant whose Entra connection reaches it, is gone from the
// Organization.
var ErrNotFound = errors.New("the vault's connection is gone")

// Target is whose vault to reach: a binding's, or one about to be made.
type Target struct {
	OrganizationID uuid.UUID
	// EntraTenantID is the app registration's Entra tenant.
	EntraTenantID uuid.UUID
	// RegisteredVaultID is the binding's Registered vault, or nil for an
	// unregistered vault.
	RegisteredVaultID *uuid.UUID
	// VaultEntraTenantID is the Entra tenant whose Entra connection is
	// recorded for an unregistered vault, or nil for the app registration's
	// own.
	VaultEntraTenantID *uuid.UUID
}

// Resolved is the connection a vault is reached with.
type Resolved struct {
	Credentials azure.Credentials
	// RegisteredVault is the Registered vault's name, or "" for an
	// unregistered vault.
	RegisteredVault string
	// Chosen means it's an unregistered vault whose connection an
	// Organization admin chose, rather than the app registration's own
	// Entra tenant's.
	Chosen bool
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

// Advice says what's wrong with the vault, as e found, and what to do about
// it: for a vault being chosen, or, if bound, for a Rotation binding that's
// on it. Teams see it, so it never names the connection, unless it's the
// app registration's own Entra tenant's.
func (r Resolved) Advice(e *azure.KeyVaultError, bound bool) string {
	switch {
	case r.Chosen:
		return e.AdviceForChosen(bound)
	case r.RegisteredVault == "" && bound:
		return e.AdviceForBound()
	}
	return e.AdviceFor(r.RegisteredVault)
}

// For returns the connection to reach t's vault with, with its client
// secret opened. All but Resolved.Credentials is set even if opening it
// fails.
func For(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring, t Target) (Resolved, error) {
	if t.RegisteredVaultID == nil {
		tenant, chosen := t.EntraTenantID, t.VaultEntraTenantID != nil
		if chosen {
			tenant = *t.VaultEntraTenantID
		}
		row, err := q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: t.OrganizationID, TenantID: tenant})
		if errors.Is(err, pgx.ErrNoRows) {
			return Resolved{}, ErrNotFound
		}
		if err != nil {
			return Resolved{}, fmt.Errorf("read the Entra tenant: %w", err)
		}
		creds, err := entra.OpenCredentials(keys, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
		return Resolved{Credentials: creds, Chosen: chosen, Connection: Connection{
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
