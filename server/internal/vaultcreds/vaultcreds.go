// Package vaultcreds decides which connection Lookout reaches a Rotation
// binding's vault with (ADR-0013): its Registered vault's connection, or,
// for an unregistered vault, the one recorded when it was created or moved,
// which is the Entra connection of the app registration's own Entra tenant
// unless an Organization admin chose another. A connection is an Entra
// connection or a Key Vault connection. Microsoft Graph is always reached with
// the Entra connection of the app registration's own Entra tenant.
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
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
)

// Kind is what kind of connection a vault is reached with.
type Kind string

// The kinds of connection.
const (
	// KindEntra is the Entra connection of one of the Organization's Entra
	// tenants.
	KindEntra Kind = "entra"
	// KindKeyVault is one of the Organization's Key Vault connections.
	KindKeyVault Kind = "key_vault"
)

// Ref says which connection of the Organization's one is. Two are the same
// connection only if their Refs are equal: a Key Vault connection can be in
// the same Entra tenant as an Entra connection, so neither's tenant ID says
// which it is.
type Ref struct {
	Kind Kind
	// ID is an Entra connection's Entra tenant's ID, or a Key Vault
	// connection's own.
	ID uuid.UUID
}

// EntraRef is the Entra connection of an Entra tenant.
func EntraRef(tenantID uuid.UUID) Ref { return Ref{Kind: KindEntra, ID: tenantID} }

// KeyVaultRef is a Key Vault connection.
func KeyVaultRef(id uuid.UUID) Ref { return Ref{Kind: KindKeyVault, ID: id} }

// RefOf is the connection that a row's two columns name, which are never both
// set, or nil if neither is.
func RefOf(entraTenantID, keyVaultConnectionID *uuid.UUID) *Ref {
	var r Ref
	switch {
	case keyVaultConnectionID != nil:
		r = KeyVaultRef(*keyVaultConnectionID)
	case entraTenantID != nil:
		r = EntraRef(*entraTenantID)
	default:
		return nil
	}
	return &r
}

// Columns are the two columns of a row that name the connection, as RefOf
// reads them.
func (r *Ref) Columns() (entraTenantID, keyVaultConnectionID *uuid.UUID) {
	switch {
	case r == nil:
		return nil, nil
	case r.Kind == KindKeyVault:
		return nil, &r.ID
	}
	return &r.ID, nil
}

// SameRef reports whether a and b name the same connection, or are both nil.
func SameRef(a, b *Ref) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// ErrNotFound means the Registered vault, or, for an unregistered vault, the
// connection that reaches it, is gone from the Organization.
var ErrNotFound = errors.New("the vault's connection is gone")

// Target is whose vault to reach: a binding's, or one about to be made.
type Target struct {
	OrganizationID uuid.UUID
	// EntraTenantID is the app registration's Entra tenant.
	EntraTenantID uuid.UUID
	// RegisteredVaultID is the binding's Registered vault, or nil for an
	// unregistered vault.
	RegisteredVaultID *uuid.UUID
	// Connection is the one recorded for an unregistered vault, or nil for the
	// Entra connection of the app registration's own Entra tenant.
	Connection *Ref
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

// Connection is a connection that reaches a vault, without its client secret.
type Connection struct {
	Ref
	// TenantID is the Entra tenant it signs in to, which needn't be one of the
	// Organization's for a Key Vault connection.
	TenantID uuid.UUID
	// DisplayName is a Key Vault connection's own, or an Entra connection's
	// Entra tenant's.
	DisplayName string
	ClientID    uuid.UUID
	// KeyVersion is the master key version its client secret is sealed
	// with.
	KeyVersion int32
}

// AdviceForAdmin says what's wrong with a vault reached with c, as e found,
// and what to do about it. It names c, so only Organization admins may see it.
func (c Connection) AdviceForAdmin(e *azure.KeyVaultError) string {
	if c.Kind == KindKeyVault {
		return e.AdviceForAdminOfKeyVaultConnection(c.DisplayName, c.TenantID.String(), c.ClientID.String())
	}
	return e.AdviceForAdmin(c.DisplayName, c.ClientID.String())
}

// Name names c, for Organization admins.
func (c Connection) Name() string {
	if c.Kind == KindKeyVault {
		return azure.KeyVaultConnectionName(c.DisplayName, c.ClientID.String())
	}
	return azure.EntraConnectionName(c.DisplayName, c.ClientID.String())
}

// UnreadableAdvice says, to Organization admins, that Lookout can't decrypt
// c's client secret, as openErr says, and what to do.
func (c Connection) UnreadableAdvice(keys *secretbox.Keyring, openErr error) string {
	if c.Kind == KindKeyVault {
		return kvconn.UnreadableAdvice(keys, c.KeyVersion, openErr)
	}
	return entra.UnreadableAdvice(keys, c.KeyVersion, openErr)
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
// secret opened. q mustn't be in a transaction (entra.OpenCredentials). All
// but Resolved.Credentials is set even if opening it fails, with
// entra.ErrConnectionUnavailable.
func For(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring, t Target) (Resolved, error) {
	if t.RegisteredVaultID == nil {
		ref := EntraRef(t.EntraTenantID)
		if t.Connection != nil {
			ref = *t.Connection
		}
		c, err := read(ctx, q, t.OrganizationID, ref)
		if err != nil {
			return Resolved{}, err
		}
		res := Resolved{Chosen: t.Connection != nil, Connection: c.Connection}
		res.Credentials, err = c.open(ctx, q, keys)
		return res, err
	}
	row, err := q.GetRegisteredVaultConnection(ctx, dbq.GetRegisteredVaultConnectionParams{OrganizationID: t.OrganizationID, ID: *t.RegisteredVaultID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Resolved{}, ErrNotFound
	}
	if err != nil {
		return Resolved{}, fmt.Errorf("read the Registered vault's connection: %w", err)
	}
	c := sealed{Connection: Connection{
		Ref: EntraRef(row.TenantID), TenantID: row.TenantID, DisplayName: row.DisplayName, ClientID: row.ClientID, KeyVersion: row.ClientSecretKeyVersion,
	}, ciphertext: row.ClientSecretCiphertext}
	if row.KeyVaultConnectionID != nil {
		c.Ref, c.unreadable = KeyVaultRef(*row.KeyVaultConnectionID), row.ClientSecretUnreadableAt != nil
	}
	res := Resolved{RegisteredVault: row.Name, Connection: c.Connection}
	res.Credentials, err = c.open(ctx, q, keys)
	return res, err
}

// sealed is a connection with its sealed client secret.
type sealed struct {
	Connection
	ciphertext []byte
	// unreadable means it's a Key Vault connection that the worker marked as
	// unreadable.
	unreadable bool
}

// Read reads one of the Organization's connections, without opening its client
// secret, or fails with ErrNotFound.
func Read(ctx context.Context, q *dbq.Queries, org uuid.UUID, ref Ref) (Connection, error) {
	c, err := read(ctx, q, org, ref)
	return c.Connection, err
}

func read(ctx context.Context, q *dbq.Queries, org uuid.UUID, ref Ref) (sealed, error) {
	if ref.Kind == KindKeyVault {
		row, err := q.GetKeyVaultConnection(ctx, dbq.GetKeyVaultConnectionParams{OrganizationID: org, ID: ref.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return sealed{}, ErrNotFound
		}
		if err != nil {
			return sealed{}, fmt.Errorf("read the Key Vault connection: %w", err)
		}
		return sealed{Connection: Connection{
			Ref: ref, TenantID: row.TenantID, DisplayName: row.DisplayName, ClientID: row.ClientID, KeyVersion: row.ClientSecretKeyVersion,
		}, ciphertext: row.ClientSecretCiphertext, unreadable: row.ClientSecretUnreadableAt != nil}, nil
	}
	row, err := q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: org, TenantID: ref.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return sealed{}, ErrNotFound
	}
	if err != nil {
		return sealed{}, fmt.Errorf("read the Entra tenant: %w", err)
	}
	return sealed{Connection: Connection{
		Ref: ref, TenantID: row.TenantID, DisplayName: row.DisplayName, ClientID: row.ClientID, KeyVersion: row.ClientSecretKeyVersion,
	}, ciphertext: row.ClientSecretCiphertext}, nil
}

// open opens the client secret, with its own kind's AAD. A Key Vault
// connection's that opens again has its unreadable mark cleared, as a sync
// clears an Entra connection's.
func (c sealed) open(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring) (azure.Credentials, error) {
	if c.Kind != KindKeyVault {
		return entra.OpenCredentials(q, keys, c.TenantID, c.ClientID, c.KeyVersion, c.ciphertext)
	}
	creds, err := kvconn.OpenCredentials(q, keys, c.ID, c.TenantID, c.ClientID, c.KeyVersion, c.ciphertext)
	if err == nil && c.unreadable {
		err = kvconn.ClearUnreadable(ctx, q, c.ID, c.KeyVersion, c.ciphertext)
	}
	return creds, err
}
