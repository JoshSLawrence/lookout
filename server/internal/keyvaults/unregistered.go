package keyvaults

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Unregistered vaults: whether an Organization's Rotation bindings may be
// created on one, or moved to one, the connection Lookout then reaches it
// with, and the ones in use. Package bindings applies the setting, and
// records the connection on each binding, so no change to it changes one.

// ErrSettingsChanged means the setting changed since the version the change
// was made from.
var ErrSettingsChanged = errors.New("the setting for unregistered vaults changed meanwhile")

// MaxUnregistered is how many unregistered vaults Unregistered lists.
const MaxUnregistered = 200

// What organizations.unregistered_vaults holds.
const (
	unregisteredAllowed = "allowed"
	registeredOnly      = "registered_only"
)

// SettingsConnection is the Entra connection of one of the Organization's
// Entra tenants. Only Organization admins may see it.
type SettingsConnection struct {
	EntraTenantID uuid.UUID
	// DisplayName is the Entra tenant's.
	DisplayName string
}

// Settings are the Organization's setting for unregistered vaults.
type Settings struct {
	// UnregisteredAllowed is whether a Rotation binding may be created on an
	// unregistered vault, or moved to one.
	UnregisteredAllowed bool
	// Connection reaches the vault of one that is, or, if nil, the Entra
	// connection of its app registration's own Entra tenant does. It's kept,
	// with no effect, while they aren't allowed.
	Connection *SettingsConnection
	// Version counts the changes to them.
	Version int
}

// ReadSettings reads the Organization's setting for unregistered vaults, for
// package bindings. It doesn't check who may see it: only Organization
// admins may see its connection.
func ReadSettings(ctx context.Context, q *dbq.Queries, m tenancy.Membership) (Settings, error) {
	row, err := q.GetKeyVaultSettings(ctx, m.OrgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Settings{}, tenancy.ErrNotFound
	}
	if err != nil {
		return Settings{}, fmt.Errorf("read the setting for unregistered vaults: %w", err)
	}
	out := Settings{UnregisteredAllowed: row.UnregisteredVaults == unregisteredAllowed, Version: int(row.UnregisteredVaultsVersion)}
	if row.UnregisteredVaultEntraTenantID != nil {
		out.Connection = &SettingsConnection{EntraTenantID: *row.UnregisteredVaultEntraTenantID}
		if row.EntraTenantName != nil {
			// The foreign key keeps it there.
			out.Connection.DisplayName = *row.EntraTenantName
		}
	}
	return out, nil
}

// SettingsView is the Settings as Organization admins see them.
type SettingsView struct {
	Settings
	// Bindings counts the Rotation bindings on unregistered vaults, which
	// changing the setting doesn't change.
	Bindings int64
}

// Settings returns the Organization's setting for unregistered vaults. Only
// Organization admins may read it.
func (s *Service) Settings(ctx context.Context, m tenancy.Membership) (SettingsView, error) {
	if !m.IsAdmin() {
		return SettingsView{}, tenancy.ErrForbidden
	}
	var out SettingsView
	err := s.inSnapshot(ctx, func(q *dbq.Queries) error {
		var err error
		out, err = settingsView(ctx, q, m)
		return err
	})
	return out, err
}

func settingsView(ctx context.Context, q *dbq.Queries, m tenancy.Membership) (SettingsView, error) {
	set, err := ReadSettings(ctx, q, m)
	if err != nil {
		return SettingsView{}, err
	}
	n, err := q.CountUnregisteredBindings(ctx, m.OrgID)
	if err != nil {
		return SettingsView{}, fmt.Errorf("count the Rotation bindings on unregistered vaults: %w", err)
	}
	return SettingsView{Settings: set, Bindings: n}, nil
}

// SettingsUpdate replaces the Organization's setting for unregistered vaults.
type SettingsUpdate struct {
	// Version is the setting's as the change was made from. If it has
	// another, nothing changes (ErrSettingsChanged).
	Version             int
	UnregisteredAllowed bool
	// EntraTenantID is the Entra tenant whose Entra connection it names, or
	// nil for each app registration's own.
	EntraTenantID *uuid.UUID
}

// UpdateSettings changes the Organization's setting for unregistered vaults.
// Only Organization admins can. It changes no Rotation binding. The
// connection must be one of the Organization's Entra tenants'
// (ErrConnectionNotFound). A change is audited; saving the same again
// records nothing.
func (s *Service) UpdateSettings(ctx context.Context, m tenancy.Membership, u SettingsUpdate) (SettingsView, error) {
	if !m.IsAdmin() {
		return SettingsView{}, tenancy.ErrForbidden
	}
	var out SettingsView
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		before, err := ReadSettings(ctx, q, m)
		if err != nil {
			return err
		}
		if before.Version != u.Version {
			return ErrSettingsChanged
		}
		after := Settings{UnregisteredAllowed: u.UnregisteredAllowed}
		if u.EntraTenantID != nil {
			// Removing an Entra tenant takes the same lock, so it's still there
			// when this commits.
			t, err := q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: *u.EntraTenantID})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrConnectionNotFound
			}
			if err != nil {
				return fmt.Errorf("read the Entra connection: %w", err)
			}
			after.Connection = &SettingsConnection{EntraTenantID: t.TenantID, DisplayName: t.DisplayName}
		}
		if !sameSettings(before, after) {
			params := dbq.SetKeyVaultSettingsParams{OrganizationID: m.OrgID, UnregisteredVaults: after.setting()}
			if after.Connection != nil {
				params.UnregisteredVaultEntraTenantID = &after.Connection.EntraTenantID
			}
			if err := q.SetKeyVaultSettings(ctx, params); err != nil {
				return fmt.Errorf("save the setting for unregistered vaults: %w", err)
			}
			if err := audit.Record(ctx, q, audit.Entry{
				Organization: &m.OrgID, Actor: m.Actor(), Action: audit.KeyVaultSettingsUpdated,
				TargetType: audit.TargetOrganization, TargetID: m.OrgID.String(),
				Details: map[string]any{"from": before.details(), "to": after.details()},
			}); err != nil {
				return err
			}
		}
		out, err = settingsView(ctx, q, m)
		return err
	})
	if err != nil {
		return SettingsView{}, err
	}
	return out, nil
}

func (set Settings) setting() string {
	if set.UnregisteredAllowed {
		return unregisteredAllowed
	}
	return registeredOnly
}

// sameSettings reports whether a and b are the same setting, whatever their
// versions.
func sameSettings(a, b Settings) bool {
	if a.UnregisteredAllowed != b.UnregisteredAllowed || (a.Connection == nil) != (b.Connection == nil) {
		return false
	}
	return a.Connection == nil || a.Connection.EntraTenantID == b.Connection.EntraTenantID
}

// details is set as the audit log records it, with its connection's name, so
// the entry is never related to a Team.
func (set Settings) details() map[string]any {
	d := map[string]any{"unregisteredVaults": set.setting(), "connection": nil, "entraTenantId": nil}
	if set.Connection != nil {
		d["connection"], d["entraTenantId"] = set.Connection.DisplayName, set.Connection.EntraTenantID.String()
	}
	return d
}

// UnregisteredVault is a vault URI that Rotation bindings write to as an
// unregistered vault.
type UnregisteredVault struct {
	VaultURI string
	// Registered is the Registered vault at that URI, which they aren't on,
	// or nil.
	Registered *RegisteredName
	// Connections are those they reach it with, and Teams whose they are,
	// each by name.
	Connections []SettingsConnection
	Teams       []Team
	Bindings    int64
}

// RegisteredName names a Registered vault.
type RegisteredName struct {
	ID   uuid.UUID
	Name string
}

// UnregisteredVaults are the unregistered vaults in use.
type UnregisteredVaults struct {
	// Vaults are up to MaxUnregistered of them, the most used first.
	Vaults []UnregisteredVault
	// Total counts them all, and TotalBindings the Rotation bindings on
	// them.
	Total, TotalBindings int64
}

// Unregistered returns the unregistered vaults that the Organization's
// Rotation bindings write to. Only Organization admins may list them.
func (s *Service) Unregistered(ctx context.Context, m tenancy.Membership) (UnregisteredVaults, error) {
	if !m.IsAdmin() {
		return UnregisteredVaults{}, tenancy.ErrForbidden
	}
	var out UnregisteredVaults
	err := s.inSnapshot(ctx, func(q *dbq.Queries) error {
		rows, err := q.ListUnregisteredVaults(ctx, dbq.ListUnregisteredVaultsParams{OrganizationID: m.OrgID, PageSize: MaxUnregistered})
		if err != nil {
			return fmt.Errorf("list the unregistered vaults in use: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		out.Vaults, out.Total, out.TotalBindings = make([]UnregisteredVault, len(rows)), rows[0].Total, rows[0].TotalBindings
		uris := make([]string, len(rows))
		at := make(map[string]*UnregisteredVault, len(rows))
		for i, r := range rows {
			uris[i] = r.VaultUri
			out.Vaults[i] = UnregisteredVault{VaultURI: r.VaultUri, Bindings: r.Bindings}
			if r.RegisteredVaultID != nil && r.RegisteredVaultName != nil {
				out.Vaults[i].Registered = &RegisteredName{ID: *r.RegisteredVaultID, Name: *r.RegisteredVaultName}
			}
			at[r.VaultUri] = &out.Vaults[i]
		}
		conns, err := q.ListUnregisteredVaultConnections(ctx, dbq.ListUnregisteredVaultConnectionsParams{OrganizationID: m.OrgID, VaultUris: uris})
		if err != nil {
			return fmt.Errorf("list the unregistered vaults' connections: %w", err)
		}
		for _, c := range conns {
			v := at[c.VaultUri]
			v.Connections = append(v.Connections, SettingsConnection{EntraTenantID: c.TenantID, DisplayName: c.DisplayName})
		}
		teams, err := q.ListUnregisteredVaultTeams(ctx, dbq.ListUnregisteredVaultTeamsParams{OrganizationID: m.OrgID, VaultUris: uris})
		if err != nil {
			return fmt.Errorf("list the unregistered vaults' Teams: %w", err)
		}
		for _, t := range teams {
			v := at[t.VaultUri]
			v.Teams = append(v.Teams, Team{ID: t.ID, Name: t.Name})
		}
		return nil
	})
	return out, err
}
