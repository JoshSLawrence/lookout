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
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
)

// Unregistered vaults: whether an Organization's Rotation bindings may be
// created on one, or moved to one, the connection Lookout then reaches it
// with, and the ones in use. Package bindings applies the setting, and
// records the connection on each binding, so no change to it changes one.

// ErrSettingsChanged means the setting changed since the version the change
// was made from.
var ErrSettingsChanged = errors.New("the setting for unregistered vaults changed meanwhile")

// What organizations.unregistered_vaults holds.
const (
	unregisteredAllowed = "allowed"
	registeredOnly      = "registered_only"
)

// SettingsConnection is one of the Organization's connections. Only
// Organization admins may see it.
type SettingsConnection struct {
	vaultcreds.Ref
	// TenantID and DisplayName are vaultcreds.Connection's.
	TenantID    uuid.UUID
	DisplayName string
}

// Settings are the Organization's setting for unregistered vaults.
type Settings struct {
	// UnregisteredAllowed is whether a Rotation binding may be created on an
	// unregistered vault, or moved to one.
	UnregisteredAllowed bool
	// Connection reaches the vault of one that is, or, if nil, the Entra
	// connection of its app registration's own Entra tenant does. A Key Vault
	// connection in that Entra tenant is still another connection. It's kept,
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
	// The foreign keys keep each connection there.
	ref := vaultcreds.RefOf(row.UnregisteredVaultEntraTenantID, row.UnregisteredVaultKeyVaultConnectionID)
	switch {
	case ref == nil:
	case ref.Kind == vaultcreds.KindKeyVault && row.KeyVaultConnectionName != nil && row.KeyVaultConnectionTenantID != nil:
		out.Connection = &SettingsConnection{Ref: *ref, TenantID: *row.KeyVaultConnectionTenantID, DisplayName: *row.KeyVaultConnectionName}
	case ref.Kind == vaultcreds.KindEntra && row.EntraTenantName != nil:
		out.Connection = &SettingsConnection{Ref: *ref, TenantID: ref.ID, DisplayName: *row.EntraTenantName}
	default:
		return Settings{}, errors.New("read the setting for unregistered vaults: its connection is gone")
	}
	return out, nil
}

// SettingsView is the Settings as Organization admins see them.
type SettingsView struct {
	Settings
	// Bindings counts the Rotation bindings on unregistered vaults, which
	// changing the setting doesn't change.
	Bindings int64
	// TeamDefaults are the Teams whose default Key Vault is an unregistered
	// vault, by name, which allowing only Registered vaults clears.
	TeamDefaults []TeamDefaultVaultURI
}

// TeamDefaultVaultURI is a Team whose default Key Vault is an unregistered
// vault, and whether it Locks it.
type TeamDefaultVaultURI struct {
	TeamID   uuid.UUID
	Team     string
	VaultURI string
	Locked   bool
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
	rows, err := q.ListTeamDefaultVaultURIs(ctx, m.OrgID)
	if err != nil {
		return SettingsView{}, fmt.Errorf("list the Teams whose default Key Vault is unregistered: %w", err)
	}
	out := SettingsView{Settings: set, Bindings: n, TeamDefaults: make([]TeamDefaultVaultURI, len(rows))}
	for i, r := range rows {
		out.TeamDefaults[i] = TeamDefaultVaultURI{TeamID: r.TeamID, Team: r.TeamName, VaultURI: r.VaultUri, Locked: r.VaultLocked}
	}
	return out, nil
}

// SettingsUpdate replaces the Organization's setting for unregistered vaults.
type SettingsUpdate struct {
	// Version is the setting's as the change was made from. If it has
	// another, nothing changes (ErrSettingsChanged).
	Version             int
	UnregisteredAllowed bool
	// Connection is the one it names, or nil for the Entra connection of each
	// app registration's own Entra tenant.
	Connection *vaultcreds.Ref
}

// UpdateSettings changes the Organization's setting for unregistered vaults.
// Only Organization admins can. It changes no Rotation binding. The
// connection must be one of the Organization's (ErrConnectionNotFound). A change is audited; saving the same again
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
		if u.Connection != nil {
			// Removing a connection takes the same lock, so it's still there when
			// this commits.
			c, err := vaultcreds.Read(ctx, q, m.OrgID, *u.Connection)
			if errors.Is(err, vaultcreds.ErrNotFound) {
				return ErrConnectionNotFound
			}
			if err != nil {
				return err
			}
			after.Connection = &SettingsConnection{Ref: c.Ref, TenantID: c.TenantID, DisplayName: c.DisplayName}
		}
		if !sameSettings(before, after) {
			params := dbq.SetKeyVaultSettingsParams{OrganizationID: m.OrgID, UnregisteredVaults: after.setting()}
			params.UnregisteredVaultEntraTenantID, params.UnregisteredVaultKeyVaultConnectionID = after.Ref().Columns()
			if err := q.SetKeyVaultSettings(ctx, params); err != nil {
				return fmt.Errorf("save the setting for unregistered vaults: %w", err)
			}
			// A Team default that's an unregistered vault goes, if they're
			// no longer allowed.
			if err := tenancy.KeepTeamDefaultVaults(ctx, q, m, nil); err != nil {
				return err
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

// Ref is the connection set names, or nil for the Entra connection of each app
// registration's own Entra tenant.
func (set Settings) Ref() *vaultcreds.Ref {
	if set.Connection == nil {
		return nil
	}
	return &set.Connection.Ref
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
	return a.UnregisteredAllowed == b.UnregisteredAllowed && vaultcreds.SameRef(a.Ref(), b.Ref())
}

// details is set as the audit log records it, with its connection's name, so
// the entry is never related to a Team. Only a Key Vault connection has a
// keyVaultConnectionId.
func (set Settings) details() map[string]any {
	d := map[string]any{"unregisteredVaults": set.setting(), "connection": nil, "entraTenantId": nil}
	if c := set.Connection; c != nil {
		d["connection"], d["entraTenantId"] = c.DisplayName, c.TenantID.String()
		if c.Kind == vaultcreds.KindKeyVault {
			d["keyVaultConnectionId"] = c.ID.String()
		}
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

// UnregisteredVaults is a page of the unregistered vaults in use.
type UnregisteredVaults struct {
	// Vaults are a page of them, the most used first, then by vault URI.
	Vaults []UnregisteredVault
	// Total counts them all, on every page, and TotalBindings the Rotation
	// bindings on them.
	Total, TotalBindings int64
	// Next is the cursor for the next page, or "" on the last one.
	Next string
}

// Unregistered returns a page of the unregistered vaults that the
// Organization's Rotation bindings write to. Only Organization admins may
// list them: anyone else gets tenancy.ErrForbidden, before p is looked at.
// It returns ErrInvalidLimit for a limit out of bounds, and
// ErrInvalidCursor for an After it didn't give out.
func (s *Service) Unregistered(ctx context.Context, m tenancy.Membership, p Page) (UnregisteredVaults, error) {
	if !m.IsAdmin() {
		return UnregisteredVaults{}, tenancy.ErrForbidden
	}
	size, err := p.size()
	if err != nil {
		return UnregisteredVaults{}, err
	}
	params := dbq.ListUnregisteredVaultsParams{OrganizationID: m.OrgID, PageSize: size}
	if p.After != "" {
		c, ok := decodeCursor[unregisteredCursor](p.After, unregisteredListKey(m.OrgID))
		if !ok || c.URI == "" {
			return UnregisteredVaults{}, ErrInvalidCursor
		}
		params.AfterUri, params.AfterBindings = &c.URI, &c.Bindings
	}
	var out UnregisteredVaults
	err = s.inSnapshot(ctx, func(q *dbq.Queries) error {
		counts, err := q.CountUnregisteredVaults(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("count the unregistered vaults in use: %w", err)
		}
		out.Total, out.TotalBindings = counts.Vaults, counts.Bindings
		rows, err := q.ListUnregisteredVaults(ctx, params)
		if err != nil {
			return fmt.Errorf("list the unregistered vaults in use: %w", err)
		}
		if len(rows) > p.Limit {
			rows = rows[:p.Limit]
			last := rows[len(rows)-1]
			out.Next = encodeCursor(unregisteredCursor{List: unregisteredListKey(m.OrgID), Bindings: last.Bindings, URI: last.VaultUri})
		}
		out.Vaults = make([]UnregisteredVault, len(rows))
		if len(rows) == 0 {
			return nil
		}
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
			ref := vaultcreds.EntraRef(c.ConnectionTenantID)
			if c.KeyVaultConnectionID != nil {
				ref = vaultcreds.KeyVaultRef(*c.KeyVaultConnectionID)
			}
			v.Connections = append(v.Connections, SettingsConnection{Ref: ref, TenantID: c.ConnectionTenantID, DisplayName: c.DisplayName})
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
	if err != nil {
		return UnregisteredVaults{}, err
	}
	return out, nil
}
