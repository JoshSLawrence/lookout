package tenancy

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Why a team.rotation_defaults_cleared entry cleared a Team's default Key
// Vault (#336, D8): what the Team may use changed under it.
const (
	// ClearedByVaultUnshared: the Registered vault is no longer shared
	// with the Team.
	ClearedByVaultUnshared = "vault_unshared"
	// ClearedByVaultRemoved: the Registered vault was removed.
	ClearedByVaultRemoved = "vault_removed"
	// ClearedByVaultRegistered: a vault URI was registered as a Registered
	// vault that isn't shared with the Team, so the Team may no longer use
	// it.
	ClearedByVaultRegistered = "vault_registered"
	// ClearedByUnregisteredNotAllowed: the Organization stopped allowing
	// unregistered vaults, and the default was one.
	ClearedByUnregisteredNotAllowed = "unregistered_vaults_not_allowed"
)

// ChangedByVaultRegistered is the reason a team.rotation_defaults_changed
// entry gives when registering a vault made the Team's default Key Vault,
// its vault URI, that Registered vault.
const ChangedByVaultRegistered = "vault_registered"

// TeamDefaultVaultOf is a Team whose default Key Vault a Registered vault
// is, and whether the Team Locks it.
type TeamDefaultVaultOf struct {
	TeamID uuid.UUID
	Team   string
	Locked bool
}

// TeamDefaultsOfVault lists the Teams whose default Key Vault one of the
// Organization's Registered vaults is, by name, through q: unsharing the
// vault from one, or removing it, clears that.
func TeamDefaultsOfVault(ctx context.Context, q *dbq.Queries, orgID, vaultID uuid.UUID) ([]TeamDefaultVaultOf, error) {
	rows, err := q.ListRegisteredVaultTeamDefaults(ctx, dbq.ListRegisteredVaultTeamDefaultsParams{OrganizationID: orgID, RegisteredVaultID: &vaultID})
	if err != nil {
		return nil, fmt.Errorf("list the Teams whose default Key Vault it is: %w", err)
	}
	out := make([]TeamDefaultVaultOf, len(rows))
	for i, r := range rows {
		out[i] = TeamDefaultVaultOf{TeamID: r.TeamID, Team: r.TeamName, Locked: r.VaultLocked}
	}
	return out, nil
}

// KeepTeamDefaultVaults keeps every Team's default Key Vault to one the
// Team may create Rotation bindings on, after an Organization admin changes
// what that is, inside their transaction q, under the Organization's lock,
// which saving a Team's defaults takes too (D8). A Registered vault no
// longer shared with the Team, or removing, which is about to be removed,
// is cleared with its Lock; so is a vault URI where the Organization no
// longer allows unregistered vaults, or that's been registered as a vault
// not shared with the Team. A vault URI registered as one that is shared
// becomes that Registered vault: a binding created there would be on it.
// Each one cleared is audited, in the Team's Activity, with what it was, and
// each one changed with the Team's defaults before and after.
//
// The foreign key from team_rotation_defaults to registered_vaults has no
// ON DELETE action, as SET NULL would leave a Lock holding nothing, so
// removing a vault must call this first.
func KeepTeamDefaultVaults(ctx context.Context, q *dbq.Queries, m Membership, removing *uuid.UUID) error {
	rows, err := q.ListTeamDefaultVaults(ctx, m.OrgID)
	if err != nil {
		return fmt.Errorf("list the Teams' default Key Vaults: %w", err)
	}
	if len(rows) == 0 {
		return nil
	}
	set, err := q.GetKeyVaultSettings(ctx, m.OrgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("read the setting for unregistered vaults: %w", err)
	}
	unregisteredAllowed := set.UnregisteredVaults == "allowed"
	for _, r := range rows {
		var reason string
		switch {
		case r.RegisteredVaultID != nil && removing != nil && *r.RegisteredVaultID == *removing:
			reason = ClearedByVaultRemoved
		case r.RegisteredVaultID != nil && !r.RegisteredShared:
			reason = ClearedByVaultUnshared
		case r.RegisteredVaultID != nil:
			continue
		case r.UriVaultID != nil && r.UriVaultShared:
			if err := registerTeamDefaultVault(ctx, q, m, r.TeamID, *r.UriVaultID); err != nil {
				return err
			}
			continue
		case r.UriVaultID != nil:
			reason = ClearedByVaultRegistered
		case !unregisteredAllowed:
			reason = ClearedByUnregisteredNotAllowed
		default:
			continue
		}
		if _, err := q.ClearTeamDefaultVault(ctx, dbq.ClearTeamDefaultVaultParams{
			OrganizationID: m.OrgID, TeamID: r.TeamID, UpdatedBy: &m.AccountID,
		}); err != nil {
			return fmt.Errorf("clear the Team's default Key Vault: %w", err)
		}
		vault := TeamVault{}
		switch {
		case r.RegisteredVaultID != nil && r.RegisteredVaultName != nil && r.RegisteredVaultUri != nil:
			vault = TeamVault{RegisteredVault: &VaultName{ID: *r.RegisteredVaultID, Name: *r.RegisteredVaultName}, VaultURI: *r.RegisteredVaultUri}
		case r.VaultUri != nil:
			vault.VaultURI = *r.VaultUri
		}
		if err := recordTeam(ctx, q, m.OrgID, m.actor(), audit.TeamRotationDefaultsCleared, r.TeamID, map[string]any{
			"teamId": r.TeamID.String(), "team": r.TeamName, "reason": reason,
			"clearedVault": teamVaultJSON(&vault), "vaultLocked": r.VaultLocked,
		}); err != nil {
			return err
		}
	}
	return nil
}

// registerTeamDefaultVault makes a Team's default Key Vault, a vault URI,
// the Registered vault now registered there, and audits it as a change to
// the Team's defaults, before and after, so its Activity says who changed
// them last.
func registerTeamDefaultVault(ctx context.Context, q *dbq.Queries, m Membership, teamID, vaultID uuid.UUID) error {
	read := func() (dbq.GetTeamRotationDefaultsRow, error) {
		r, err := q.GetTeamRotationDefaults(ctx, dbq.GetTeamRotationDefaultsParams{OrganizationID: m.OrgID, TeamID: teamID})
		if err != nil {
			return r, fmt.Errorf("read the Team's defaults: %w", err)
		}
		return r, nil
	}
	before, err := read()
	if err != nil {
		return err
	}
	if _, err := q.SetTeamDefaultRegisteredVault(ctx, dbq.SetTeamDefaultRegisteredVaultParams{
		OrganizationID: m.OrgID, TeamID: teamID, RegisteredVaultID: &vaultID, UpdatedBy: &m.AccountID,
	}); err != nil {
		return fmt.Errorf("make the Team's default Key Vault the Registered vault at its URI: %w", err)
	}
	after, err := read()
	if err != nil {
		return err
	}
	return recordTeam(ctx, q, m.OrgID, m.actor(), audit.TeamRotationDefaultsChanged, teamID, map[string]any{
		"teamId": teamID.String(), "team": after.TeamName, "reason": ChangedByVaultRegistered,
		"from": teamValuesJSON(teamDefaultsOf(before), teamVaultOf(before), before.VaultLocked),
		"to":   teamValuesJSON(teamDefaultsOf(after), teamVaultOf(after), after.VaultLocked),
	})
}
