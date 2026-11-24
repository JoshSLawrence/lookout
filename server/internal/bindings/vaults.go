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
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Which vault a Rotation binding may be created on, or moved to
// (ADR-0013). A Registered vault must be shared with the Team that claims
// the app registration. It's checked for that Team, so Organization admins
// have no way round it, and only then: never when a binding is edited
// without moving, or rotates.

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

// ErrVaultNotAllowed means a Registered vault's URI is under a DNS suffix
// the deployment no longer allows.
var ErrVaultNotAllowed = errors.New("the deployment no longer allows this vault URI")

// ErrVaultChanged means the vault was registered, or its registration
// removed, while Lookout checked it, so it would be reached with a
// connection nothing checked.
var ErrVaultChanged = errors.New("the vault's registration changed while it was checked")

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
}

func (v resolvedVault) id() *uuid.UUID {
	if v.registered == nil {
		return nil
	}
	return &v.registered.ID
}

// same reports whether v and w, which one choice resolved to at two
// moments, are reached as the same Registered vault, or both as an
// unregistered one. Their vault URIs are then the same: a Registered vault's
// never changes, and an unregistered one's is the choice's.
func (v resolvedVault) same(w resolvedVault) bool { return sameVault(v.id(), w.id()) }

// moves reports whether c moves a binding: to another vault, onto a
// Registered vault at the vault URI it has, or to another Key Vault secret
// name. A vault URI that's the binding's own leaves it where it is, on a
// Registered vault or not.
func (c cleaned) moves(b dbq.RotationBinding) bool {
	if !strings.EqualFold(b.KeyVaultSecretName, c.name) {
		return true
	}
	if c.vault.registered != nil {
		return !sameVault(b.RegisteredVaultID, c.vault.registered)
	}
	return b.VaultUri != c.vault.uri.String()
}

// resolveVault is the vault that a binding of app, created on choice or
// moved to it, writes to, or a *VaultNotAvailableError. A vault URI that's
// registered in the Organization is always its Registered vault, so typing
// it is no way round the vault's sharing. Under the Organization's lock,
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
	case errors.Is(err, pgx.ErrNoRows) && choice.registered == nil:
		return resolvedVault{uri: choice.uri}, nil
	case errors.Is(err, pgx.ErrNoRows):
		return resolvedVault{}, notAvailable(app)
	case err != nil:
		return resolvedVault{}, fmt.Errorf("read the Registered vault: %w", err)
	case !row.Shared:
		return resolvedVault{}, notAvailable(app)
	}
	// Parsed again on every use, as the deployment's suffixes may change.
	uri, err := azure.ParseVaultURI(row.VaultUri, s.suffixes)
	if err != nil {
		return resolvedVault{}, fmt.Errorf("%w: %w", ErrVaultNotAllowed, err)
	}
	return resolvedVault{uri: uri, registered: &RegisteredVault{ID: row.ID, Name: row.Name}}, nil
}
