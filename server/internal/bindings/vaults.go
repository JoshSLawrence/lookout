package bindings

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
)

// Which vault a Rotation binding may be created on, or moved to
// (ADR-0013). A Registered vault must be shared with the Team that claims
// the app registration. It's checked for that Team, so Organization admins
// have no way round it, and only then: never when a binding is edited
// without moving, or rotates. An unregistered vault must be one the
// Organization allows, checked at the same moments, and the binding records
// the connection it's reached with, so it keeps it.

// VaultNotAvailableError means the Team can't bind to the vault: it's a
// Registered vault not shared with the Team, whether named by its ID or its
// vault URI, or one the Organization doesn't have. It deliberately doesn't
// say which, or which vault.
type VaultNotAvailableError struct {
	// Team is the name of the Team that claims the app registration.
	Team string
}

func (e *VaultNotAvailableError) Error() string {
	return fmt.Sprintf("the vault isn't available to the Team %q", e.Team)
}

func notAvailable(app dbq.AppRegistrationView) error {
	return &VaultNotAvailableError{Team: deref(app.TeamName)}
}

// UnregisteredNotAllowedError means the Organization allows only Registered
// vaults, and the vault URI isn't that of one shared with the Team. It
// deliberately doesn't say whether it's a Registered vault's.
type UnregisteredNotAllowedError struct {
	// Organization is the Organization's name, and Team the name of the Team
	// that claims the app registration.
	Organization, Team string
}

func (e *UnregisteredNotAllowedError) Error() string {
	return fmt.Sprintf("the Organization %q allows only Registered vaults shared with the Team %q", e.Organization, e.Team)
}

// ErrVaultNotAllowed means a Registered vault's URI is under a DNS suffix
// the deployment no longer allows.
var ErrVaultNotAllowed = errors.New("the deployment no longer allows this vault URI")

// ErrVaultChanged means the vault was registered, its registration removed,
// or the connection for unregistered vaults changed, while Lookout checked
// it, so it would be reached with a connection nothing checked.
var ErrVaultChanged = errors.New("how the vault is reached changed while it was checked")

// vaultChoice is the vault a person names: a Registered vault or, if
// registered is nil, a vault URI.
type vaultChoice struct {
	registered *uuid.UUID
	uri        azure.VaultURI
}

// resolvedVault is the vault a binding would write to.
type resolvedVault struct {
	uri azure.VaultURI
	// registered is the Registered vault, or nil for an unregistered one.
	registered *RegisteredVault
	// connection is the one the binding records for an unregistered vault, or
	// nil for the Entra connection of the app registration's own Entra tenant.
	connection *vaultcreds.Ref
}

func (v resolvedVault) id() *uuid.UUID {
	if v.registered == nil {
		return nil
	}
	return &v.registered.ID
}

// same reports whether v and w, which one choice resolved to at two
// moments, are reached as the same Registered vault, or both as an
// unregistered one with the same connection. Their vault URIs are then the
// same: a Registered vault's never changes, and an unregistered one's is the
// choice's.
func (v resolvedVault) same(w resolvedVault) bool {
	return sameID(v.id(), w.id()) && vaultcreds.SameRef(v.connection, w.connection)
}

// moves reports whether c moves a binding: to another vault, onto a
// Registered vault at the vault URI it has, or to another Key Vault secret
// name. A vault URI that's the binding's own leaves it where it is, on a
// Registered vault or not.
func (c cleaned) moves(b dbq.RotationBinding) bool {
	if !strings.EqualFold(b.KeyVaultSecretName, c.name) {
		return true
	}
	if c.vault.registered != nil {
		return !sameID(b.RegisteredVaultID, c.vault.registered)
	}
	return b.VaultUri != c.vault.uri.String()
}

// resolveVault is the vault that a binding of app, created on choice or
// moved to it, writes to, or a *VaultNotAvailableError or
// *UnregisteredNotAllowedError. A vault URI that's registered in the
// Organization is always its Registered vault, so typing it is no way round
// the vault's sharing. Where only Registered vaults are allowed, one that
// isn't shared with the Team is refused the same whether or not it's
// registered, so typing it doesn't find out. Under the Organization's lock,
// what it answers holds until the caller's transaction ends.
func (s *Service) resolveVault(ctx context.Context, q *dbq.Queries, m tenancy.Membership, app dbq.AppRegistrationView, choice vaultChoice) (resolvedVault, error) {
	if app.TeamID == nil {
		return resolvedVault{}, ErrNotClaimed
	}
	params := dbq.GetVaultForTeamParams{OrganizationID: m.OrgID, TeamID: *app.TeamID, ID: choice.registered}
	if choice.registered == nil {
		uri := choice.uri.String()
		params.VaultUri = &uri
	}
	row, err := q.GetVaultForTeam(ctx, params)
	switch {
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return resolvedVault{}, fmt.Errorf("read the Registered vault: %w", err)
	case choice.registered != nil && (err != nil || !row.Shared):
		return resolvedVault{}, notAvailable(app)
	case err != nil || !row.Shared:
		return unregisteredVault(ctx, q, m, app, choice.uri, err == nil)
	}
	// Parsed again on every use, as the deployment's suffixes may change.
	uri, err := azure.ParseVaultURI(row.VaultUri, s.suffixes)
	if err != nil {
		return resolvedVault{}, fmt.Errorf("%w: %w", ErrVaultNotAllowed, err)
	}
	return resolvedVault{uri: uri, registered: &RegisteredVault{ID: row.ID, Name: row.Name}}, nil
}

// unregisteredVault is the unregistered vault at uri, or why a binding of app
// can't be created on it or moved to it. registered is whether it's a
// Registered vault not shared with the Team that claims app, which is never
// used as an unregistered one.
func unregisteredVault(ctx context.Context, q *dbq.Queries, m tenancy.Membership, app dbq.AppRegistrationView, uri azure.VaultURI, registered bool) (resolvedVault, error) {
	set, err := keyvaults.ReadSettings(ctx, q, m)
	switch {
	case err != nil:
		return resolvedVault{}, err
	case !set.UnregisteredAllowed:
		return resolvedVault{}, &UnregisteredNotAllowedError{Organization: m.Name, Team: deref(app.TeamName)}
	case registered:
		return resolvedVault{}, notAvailable(app)
	}
	v := resolvedVault{uri: uri}
	// The Entra connection of the app registration's own Entra tenant is never
	// recorded: nil means it. A Key Vault connection always is, in that Entra
	// tenant too.
	if ref := set.Ref(); ref != nil && *ref != vaultcreds.EntraRef(app.EntraTenantID) {
		v.connection = ref
	}
	return v, nil
}
