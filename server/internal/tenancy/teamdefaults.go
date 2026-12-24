package tenancy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// ErrTeamDefaultsChanged means someone saved the Team's defaults since the
// version a change started from.
var ErrTeamDefaultsChanged = errors.New("the Team's defaults changed since they were read")

// TeamRotationDefaults are a Team's defaults for its Rotation bindings, as
// the Team's Defaults tab shows them. A Team that has never saved any sets
// nothing, at Version 0.
type TeamRotationDefaults struct {
	TeamID uuid.UUID
	// TeamDefaults are the Team's own values and Locks. Name is the Team's
	// name.
	rotationpolicy.TeamDefaults
	// Vault is the Team's default Key Vault, where a new Rotation binding
	// of the Team starts, or nil. VaultLocked means every new or moved
	// binding of the Team must use it.
	Vault       *TeamVault
	VaultLocked bool
	// Version counts the Team's saves: a change names the version it
	// started from.
	Version int
	// UpdatedAt and UpdatedBy are when, and by whom, they last changed, or
	// nil if they never have. UpdatedBy is also nil if the Account is gone.
	UpdatedAt *time.Time
	UpdatedBy *AccountName
	// Effective are what each of the Team's Rotation bindings uses unless
	// it sets its own, and where each comes from: the Organization or the
	// Team.
	Effective rotationpolicy.Values
	// CanManage is whether the Account may change them: a Team owner of
	// the Team, or an Organization admin.
	CanManage bool
}

// TeamRotationDefaults returns a Team's defaults for its Rotation bindings.
// Its Team members and Organization admins may read them; anyone else gets
// ErrTeamMemberRequired, and ErrTeamNotFound if there's no such Team.
func (s *Service) TeamRotationDefaults(ctx context.Context, m Membership, teamID uuid.UUID) (TeamRotationDefaults, error) {
	var out TeamRotationDefaults
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTeamNotFound
		}
		if err != nil {
			return fmt.Errorf("read Team: %w", err)
		}
		if team.MyRole == nil && !m.IsAdmin() {
			return ErrTeamMemberRequired
		}
		out, err = readTeamDefaults(ctx, q, m.OrgID, team)
		if err != nil {
			return err
		}
		out.CanManage = (team.MyRole != nil && TeamRole(*team.MyRole) == TeamRoleOwner) || m.IsAdmin()
		return nil
	})
	return out, err
}

// TeamVault is a Team's default Key Vault: a Registered vault, or an
// unregistered vault by its URI.
type TeamVault struct {
	// RegisteredVault is the Registered vault, or nil for an unregistered
	// one.
	RegisteredVault *VaultName
	// VaultURI is the vault's URI: a Registered vault's own.
	VaultURI string
}

// VaultName names a Registered vault.
type VaultName struct {
	ID   uuid.UUID
	Name string
}

// Same reports whether v and w are the same vault.
func (v *TeamVault) Same(w *TeamVault) bool {
	switch {
	case v == nil || w == nil:
		return v == w
	case v.RegisteredVault != nil || w.RegisteredVault != nil:
		return v.RegisteredVault != nil && w.RegisteredVault != nil && v.RegisteredVault.ID == w.RegisteredVault.ID
	}
	return v.VaultURI == w.VaultURI
}

// VaultCheck resolves the vault a Team owner names as the Team's default,
// inside the save's transaction q, under the Organization's lock, for the
// Team teamID, called team: one it may create Rotation bindings on, as package
// bindings checks a binding's. Its errors are package bindings'.
type VaultCheck func(ctx context.Context, q *dbq.Queries, teamID uuid.UUID, team string) (TeamVault, error)

// TeamDefaultsChange is what a Team owner saves of a Team's defaults: its
// own values, nil to follow the Organization default, and which of them it
// Locks; and its default Key Vault, which Vault resolves, nil for none, and
// whether it Locks that.
type TeamDefaultsChange struct {
	Own         rotationpolicy.Overrides
	Locked      rotationpolicy.TeamLocks
	Vault       VaultCheck
	VaultLocked bool
}

// FieldVault is the default Key Vault's field, as violations name it.
const FieldVault = "vault"

// SetTeamRotationDefaults replaces a Team's own values for its Rotation
// bindings, and its Locks of them, over version, the version the change
// started from: 0 for a Team that has never saved any. Team owners of the
// Team and Organization admins can; anyone else gets ErrForbidden. A
// version that's no longer the current one fails with
// ErrTeamDefaultsChanged.
//
// A value of a default the Organization Locks fails with
// *rotationpolicy.TeamLockedByOrganizationError, unless it equals the
// Organization's, when it isn't kept, nor is a Lock of it. The rest must
// meet the rules Organization defaults do, with the Organization's values
// where the Team sets none, and a Lock needs a value to hold, or it fails
// with rotationpolicy.Violations; a changed Lifetime must also be within
// the passwordLifetime policy of the Entra tenant of every app
// registration the Team claims. Either way nothing changes.
//
// The default Key Vault must be one the Team may create Rotation bindings
// on, or the check's error is returned; a Lock of it needs one, or it fails
// with rotationpolicy.Violations. It changes no binding: a Locked one holds
// only new and moved bindings.
//
// A Team Lock of one of the four values holds it for every binding of the
// Team, so saving clears every override of a value the Team Locks from the
// Team's bindings, after listing them for the audit log: the change's entry lists
// each, and each app registration whose binding lost one gets an entry of
// its own. Otherwise a binding's own values stay, and one that no longer
// meets the rules shows why, as when the Organization defaults change. A
// change is audited with the old and new values; saving the same ones
// again changes and records nothing.
func (s *Service) SetTeamRotationDefaults(ctx context.Context, m Membership, teamID uuid.UUID, c TeamDefaultsChange, version int) (TeamRotationDefaults, error) {
	own := c.Own
	var out TeamRotationDefaults
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		a, err := lockTeamToManage(ctx, q, m, teamID)
		if err != nil {
			return err
		}
		old, err := readTeamDefaults(ctx, q, m.OrgID, a.team)
		if err != nil {
			return err
		}
		if old.Version != version {
			return ErrTeamDefaultsChanged
		}
		d, err := loadDefaults(ctx, q, m.OrgID)
		if err != nil {
			return err
		}
		next := rotationpolicy.TeamDefaults{Name: a.team.Name, Overrides: own, Locked: c.Locked}
		// As for the Organization defaults, the policies apply only to a
		// changed Lifetime.
		var policies []rotationpolicy.TenantPolicy
		if own.LifetimeDays != nil && !samePtr(own.LifetimeDays, old.LifetimeDays) {
			if policies, err = teamTenantPolicies(ctx, q, m.OrgID, teamID); err != nil {
				return err
			}
		}
		var vs rotationpolicy.Violations
		if err := rotationpolicy.ValidateTeamDefaults(d.Defaults, next, policies); err != nil {
			v, ok := errors.AsType[rotationpolicy.Violations](err)
			if !ok {
				return err
			}
			vs = v
		}
		if c.VaultLocked && c.Vault == nil {
			vs = append(vs, rotationpolicy.Violation{Field: FieldVault, Rule: rotationpolicy.RuleLockNeedsValue,
				Message: "A Lock holds the Key Vault every new or moved Rotation binding of the Team uses, so choose one to Lock it, or leave it unlocked for whoever creates a binding to choose."})
		}
		if len(vs) > 0 {
			return vs
		}
		var vault *TeamVault
		if c.Vault != nil {
			v, err := c.Vault(ctx, q, teamID, a.team.Name)
			if err != nil {
				return err
			}
			vault = &v
		}
		next = next.WithoutOrganizationLocked(d.Defaults)
		if sameOverrides(next.Overrides, old.Overrides) && next.Locked == old.Locked &&
			vault.Same(old.Vault) && c.VaultLocked == old.VaultLocked {
			out = old
			return nil
		}
		if err := saveTeamDefaults(ctx, q, m, teamID, next, vault, c.VaultLocked, version); err != nil {
			return err
		}
		cleared, err := clearTeamLockedOverrides(ctx, q, m.OrgID, teamID, next.Locked)
		if err != nil {
			return err
		}
		details := map[string]any{
			"teamId": teamID.String(), "team": a.team.Name,
			"from": teamValuesJSON(old.TeamDefaults, old.Vault, old.VaultLocked), "to": teamValuesJSON(next, vault, c.VaultLocked),
		}
		if len(cleared) > 0 {
			details["clearedOverrides"] = clearedJSON(cleared)
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID, Actor: a.managerActor(), Action: audit.TeamRotationDefaultsChanged,
			TargetType: audit.TargetTeam, TargetID: teamID.String(), Related: audit.ForTeam(teamID),
			Details: details,
		}); err != nil {
			return err
		}
		if err := auditClearedOverrides(ctx, q, m.OrgID, a.managerActor(), cleared, &lockingTeam{id: teamID, name: a.team.Name}); err != nil {
			return err
		}
		out, err = readTeamDefaults(ctx, q, m.OrgID, a.team)
		return err
	})
	if err != nil {
		return TeamRotationDefaults{}, err
	}
	out.CanManage = true
	return out, nil
}

// LoadTeamVault reads a Team's default Key Vault, and whether it Locks it,
// through q, which may be the caller's transaction: package bindings holds
// a new or moved binding to a Locked one under the Organization's lock. A
// Team that has none has a nil vault.
func LoadTeamVault(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID) (*TeamVault, bool, error) {
	r, err := q.GetTeamRotationDefaults(ctx, dbq.GetTeamRotationDefaultsParams{OrganizationID: orgID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read the Team's default Key Vault: %w", err)
	}
	return teamVaultOf(r), r.VaultLocked, nil
}

// LoadTeamDefaults reads a Team's defaults for its Rotation bindings
// through q, which may be the caller's transaction: package bindings
// resolves a binding's values against them, under the Organization's lock
// when it changes one. A nil teamID, or a Team that has never saved any,
// sets nothing.
func LoadTeamDefaults(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, teamID *uuid.UUID) (rotationpolicy.TeamDefaults, error) {
	if teamID == nil {
		return rotationpolicy.TeamDefaults{}, nil
	}
	r, err := q.GetTeamRotationDefaults(ctx, dbq.GetTeamRotationDefaultsParams{OrganizationID: orgID, TeamID: *teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return rotationpolicy.TeamDefaults{}, nil
	}
	if err != nil {
		return rotationpolicy.TeamDefaults{}, fmt.Errorf("read the Team's defaults: %w", err)
	}
	return teamDefaultsOf(r), nil
}

// readTeamDefaults reads a Team's defaults, with what they put in force
// under the Organization defaults as they are now.
func readTeamDefaults(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, team dbq.GetTeamRow) (TeamRotationDefaults, error) {
	out := TeamRotationDefaults{TeamID: team.ID, TeamDefaults: rotationpolicy.TeamDefaults{Name: team.Name}}
	r, err := q.GetTeamRotationDefaults(ctx, dbq.GetTeamRotationDefaultsParams{OrganizationID: orgID, TeamID: team.ID})
	switch {
	case err == nil:
		out.TeamDefaults = teamDefaultsOf(r)
		out.Vault, out.VaultLocked = teamVaultOf(r), r.VaultLocked
		out.Version = int(r.Version)
		at := r.UpdatedAt
		out.UpdatedAt = &at
		if r.UpdatedBy != nil && r.UpdatedByName != nil {
			out.UpdatedBy = &AccountName{ID: *r.UpdatedBy, DisplayName: *r.UpdatedByName}
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return TeamRotationDefaults{}, fmt.Errorf("read the Team's defaults: %w", err)
	}
	d, err := loadDefaults(ctx, q, orgID)
	if err != nil {
		return TeamRotationDefaults{}, err
	}
	out.Effective = rotationpolicy.ForTeam(d.Defaults, out.TeamDefaults)
	return out, nil
}

func teamVaultOf(r dbq.GetTeamRotationDefaultsRow) *TeamVault {
	switch {
	case r.RegisteredVaultID != nil && r.RegisteredVaultName != nil && r.RegisteredVaultUri != nil:
		return &TeamVault{RegisteredVault: &VaultName{ID: *r.RegisteredVaultID, Name: *r.RegisteredVaultName}, VaultURI: *r.RegisteredVaultUri}
	case r.VaultUri != nil:
		return &TeamVault{VaultURI: *r.VaultUri}
	}
	return nil
}

func teamDefaultsOf(r dbq.GetTeamRotationDefaultsRow) rotationpolicy.TeamDefaults {
	return rotationpolicy.TeamDefaults{
		Name: r.TeamName,
		Overrides: rotationpolicy.Overrides{
			LifetimeDays: intPtr(r.LifetimeDays), RotationThresholdDays: intPtr(r.RotationThresholdDays),
			HeadsUpOffsetDays: intPtr(r.HeadsUpOffsetDays), DeletionWarningOffsetDays: intPtr(r.DeletionWarningOffsetDays),
			GracePeriodDays: intPtr(r.GracePeriodDays),
		},
		Locked: rotationpolicy.TeamLocks{
			LifetimeDays: r.LifetimeLocked, RotationThresholdDays: r.RotationThresholdLocked,
			HeadsUpOffsetDays: r.HeadsUpOffsetLocked, DeletionWarningOffsetDays: r.DeletionWarningOffsetLocked,
			GracePeriodDays: r.GracePeriodLocked,
		},
	}
}

// saveTeamDefaults writes t, and the default Key Vault, over version, or
// fails with ErrTeamDefaultsChanged if that's no longer the current one.
func saveTeamDefaults(ctx context.Context, q *dbq.Queries, m Membership, teamID uuid.UUID, t rotationpolicy.TeamDefaults,
	vault *TeamVault, vaultLocked bool, version int) error {
	days, err := int32Ptrs(t.LifetimeDays, t.RotationThresholdDays, t.HeadsUpOffsetDays, t.DeletionWarningOffsetDays, t.GracePeriodDays)
	if err != nil {
		return err
	}
	var registered *uuid.UUID
	var uri *string
	switch {
	case vault == nil:
	case vault.RegisteredVault != nil:
		registered = &vault.RegisteredVault.ID
	default:
		uri = &vault.VaultURI
	}
	if version == 0 {
		_, err = q.InsertTeamRotationDefaults(ctx, dbq.InsertTeamRotationDefaultsParams{
			TeamID: teamID, OrganizationID: m.OrgID,
			LifetimeDays: days[0], LifetimeLocked: t.Locked.LifetimeDays,
			RotationThresholdDays: days[1], RotationThresholdLocked: t.Locked.RotationThresholdDays,
			HeadsUpOffsetDays: days[2], HeadsUpOffsetLocked: t.Locked.HeadsUpOffsetDays,
			DeletionWarningOffsetDays: days[3], DeletionWarningOffsetLocked: t.Locked.DeletionWarningOffsetDays,
			GracePeriodDays: days[4], GracePeriodLocked: t.Locked.GracePeriodDays,
			RegisteredVaultID: registered, VaultUri: uri, VaultLocked: vaultLocked,
			UpdatedBy: &m.AccountID,
		})
	} else {
		v32, verr := int32s([]int{version})
		if verr != nil {
			return verr
		}
		_, err = q.UpdateTeamRotationDefaults(ctx, dbq.UpdateTeamRotationDefaultsParams{
			OrganizationID: m.OrgID, TeamID: teamID, Version: v32[0],
			LifetimeDays: days[0], LifetimeLocked: t.Locked.LifetimeDays,
			RotationThresholdDays: days[1], RotationThresholdLocked: t.Locked.RotationThresholdDays,
			HeadsUpOffsetDays: days[2], HeadsUpOffsetLocked: t.Locked.HeadsUpOffsetDays,
			DeletionWarningOffsetDays: days[3], DeletionWarningOffsetLocked: t.Locked.DeletionWarningOffsetDays,
			GracePeriodDays: days[4], GracePeriodLocked: t.Locked.GracePeriodDays,
			RegisteredVaultID: registered, VaultUri: uri, VaultLocked: vaultLocked,
			UpdatedBy: &m.AccountID,
		})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTeamDefaultsChanged
	}
	if err != nil {
		return fmt.Errorf("save the Team's defaults: %w", err)
	}
	return nil
}

// teamTenantPolicies are the passwordLifetime limits Lookout knows of the
// Entra tenants of the Team's claimed app registrations, each named by its
// display name.
func teamTenantPolicies(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID) ([]rotationpolicy.TenantPolicy, error) {
	rows, err := q.ListTeamPasswordLifetimes(ctx, dbq.ListTeamPasswordLifetimesParams{OrganizationID: orgID, TeamID: teamID})
	if err != nil {
		return nil, fmt.Errorf("read the passwordLifetime policies of the Team's Entra tenants: %w", err)
	}
	policies := make([]rotationpolicy.TenantPolicy, len(rows))
	for i, r := range rows {
		days := int(r.PasswordLifetimeDays)
		policies[i] = rotationpolicy.TenantPolicy{EntraTenant: r.DisplayName, MaxPasswordLifetimeDays: &days}
	}
	return policies, nil
}

// TeamBindingVault is a vault the Rotation bindings of a Team are on, and
// how many.
type TeamBindingVault struct {
	// RegisteredVaultID is the Registered vault's, or nil for an
	// unregistered one.
	RegisteredVaultID *uuid.UUID
	VaultURI          string
	Bindings          int
}

// TeamOverridesView is what a Team's Locks would clear, and what a Lock of
// its default Key Vault would leave where it is.
type TeamOverridesView struct {
	// Overrides are every value the Team's bindings set for themselves.
	Overrides []RotationOverride
	// Vaults are the vaults the Team's bindings are on, most first.
	Vaults []TeamBindingVault
}

// TeamOverrides lists every override that the Rotation bindings of a
// Team's claimed app registrations keep, so that the Team's Defaults tab
// can say what locking a value would clear, and the vaults they're on, so
// that it can count those a Lock of the default Key Vault leaves where they
// are. Team owners of the Team and Organization admins can; anyone else
// gets ErrForbidden, and ErrTeamNotFound if there's no such Team.
func (s *Service) TeamOverrides(ctx context.Context, m Membership, teamID uuid.UUID) (TeamOverridesView, error) {
	var out TeamOverridesView
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTeamNotFound
		}
		if err != nil {
			return fmt.Errorf("read Team: %w", err)
		}
		if !m.IsAdmin() && (team.MyRole == nil || TeamRole(*team.MyRole) != TeamRoleOwner) {
			return ErrForbidden
		}
		if out.Overrides, err = listTeamOverrides(ctx, q, m.OrgID, teamID); err != nil {
			return err
		}
		rows, err := q.ListTeamBindingVaults(ctx, dbq.ListTeamBindingVaultsParams{OrganizationID: m.OrgID, TeamID: teamID})
		if err != nil {
			return fmt.Errorf("list the vaults of the Team's Rotation bindings: %w", err)
		}
		out.Vaults = make([]TeamBindingVault, len(rows))
		for i, r := range rows {
			out.Vaults[i] = TeamBindingVault{RegisteredVaultID: r.RegisteredVaultID, VaultURI: r.VaultUri, Bindings: int(r.Bindings)}
		}
		return nil
	})
	return out, err
}

func listTeamOverrides(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID) ([]RotationOverride, error) {
	rows, err := q.ListTeamBindingOverrides(ctx, dbq.ListTeamBindingOverridesParams{OrganizationID: orgID, TeamID: &teamID})
	if err != nil {
		return nil, fmt.Errorf("list the overrides of the Team's Rotation bindings: %w", err)
	}
	out := make([]RotationOverride, len(rows))
	team := teamID
	for i, r := range rows {
		out[i] = RotationOverride{
			Kind: OverrideOfBinding, ID: r.ID, AppRegistrationID: r.AppRegistrationID, AppRegistration: r.AppRegistrationName,
			KeyVaultSecretName: r.KeyVaultSecretName, Field: r.Field, Days: int(r.Days),
			VaultURI: r.VaultUri, RegisteredVaultID: r.RegisteredVaultID, RegisteredVault: r.RegisteredVaultName,
			team: &team, entraTenant: r.EntraTenantID,
		}
	}
	return out, nil
}

// clearTeamLockedOverrides clears every override of a value l Locks from
// the Rotation bindings of the Team's claimed app registrations, and
// returns what it cleared. A Locked value is what every binding of the Team
// uses, so Lookout keeps no override of one. The caller holds the
// Organization's lock, which saving a binding takes too, so nothing
// changes between listing the overrides and clearing them.
func clearTeamLockedOverrides(ctx context.Context, q *dbq.Queries, orgID, teamID uuid.UUID, l rotationpolicy.TeamLocks) ([]RotationOverride, error) {
	if l == (rotationpolicy.TeamLocks{}) {
		return nil, nil
	}
	all, err := listTeamOverrides(ctx, q, orgID, teamID)
	if err != nil {
		return nil, err
	}
	var cleared []RotationOverride
	for _, o := range all {
		if teamLocks(l, o.Field) {
			cleared = append(cleared, o)
		}
	}
	if len(cleared) == 0 {
		return nil, nil
	}
	if _, err := q.ClearTeamLockedBindingOverrides(ctx, dbq.ClearTeamLockedBindingOverridesParams{
		OrganizationID: orgID, TeamID: teamID,
		LifetimeLocked: l.LifetimeDays, RotationThresholdLocked: l.RotationThresholdDays,
		HeadsUpOffsetLocked: l.HeadsUpOffsetDays, DeletionWarningOffsetLocked: l.DeletionWarningOffsetDays,
		GracePeriodLocked: l.GracePeriodDays,
	}); err != nil {
		return nil, fmt.Errorf("clear the Team's Rotation bindings' overrides of its Locked defaults: %w", err)
	}
	return cleared, nil
}

// teamLocks reports whether l Locks the value that field overrides.
func teamLocks(l rotationpolicy.TeamLocks, field string) bool {
	switch field {
	case FieldLifetime:
		return l.LifetimeDays
	case FieldThreshold:
		return l.RotationThresholdDays
	case FieldHeadsUp:
		return l.HeadsUpOffsetDays
	case FieldDeletionWarning:
		return l.DeletionWarningOffsetDays
	case FieldGracePeriod:
		return l.GracePeriodDays
	}
	return false
}

// teamValues is how the audit log records a Team's own values: each one,
// or null where the Team follows the Organization default, and which it
// Locks; and its default Key Vault, if it has one, and whether it Locks
// that.
type teamValues struct {
	LifetimeDays              *int                     `json:"lifetimeDays"`
	RotationThresholdDays     *int                     `json:"rotationThresholdDays"`
	HeadsUpOffsetDays         *int                     `json:"headsUpOffsetDays"`
	DeletionWarningOffsetDays *int                     `json:"deletionWarningOffsetDays"`
	GracePeriodDays           *int                     `json:"gracePeriodDays"`
	Locked                    rotationpolicy.TeamLocks `json:"locked"`
	Vault                     *teamVaultValue          `json:"vault,omitempty"`
	VaultLocked               bool                     `json:"vaultLocked,omitempty"`
}

// teamVaultValue is how the audit log records a Team's default Key Vault.
type teamVaultValue struct {
	RegisteredVaultID *uuid.UUID `json:"registeredVaultId,omitempty"`
	Name              string     `json:"name,omitempty"`
	VaultURI          string     `json:"vaultUri"`
}

func teamVaultJSON(v *TeamVault) *teamVaultValue {
	if v == nil {
		return nil
	}
	out := &teamVaultValue{VaultURI: v.VaultURI}
	if r := v.RegisteredVault; r != nil {
		out.RegisteredVaultID, out.Name = &r.ID, r.Name
	}
	return out
}

func teamValuesJSON(t rotationpolicy.TeamDefaults, vault *TeamVault, vaultLocked bool) teamValues {
	return teamValues{
		LifetimeDays: t.LifetimeDays, RotationThresholdDays: t.RotationThresholdDays,
		HeadsUpOffsetDays: t.HeadsUpOffsetDays, DeletionWarningOffsetDays: t.DeletionWarningOffsetDays,
		GracePeriodDays: t.GracePeriodDays,
		Locked:          t.Locked, Vault: teamVaultJSON(vault), VaultLocked: vaultLocked,
	}
}

// sameOverrides reports whether a and b set the same values.
func sameOverrides(a, b rotationpolicy.Overrides) bool {
	return samePtr(a.LifetimeDays, b.LifetimeDays) && samePtr(a.RotationThresholdDays, b.RotationThresholdDays) &&
		samePtr(a.HeadsUpOffsetDays, b.HeadsUpOffsetDays) && samePtr(a.DeletionWarningOffsetDays, b.DeletionWarningOffsetDays) &&
		samePtr(a.GracePeriodDays, b.GracePeriodDays)
}

func samePtr(a, b *int) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func intPtr(p *int32) *int {
	if p == nil {
		return nil
	}
	v := int(*p)
	return &v
}

// int32Ptrs converts days for the database, as int32s does, keeping nil.
func int32Ptrs(xs ...*int) ([]*int32, error) {
	out := make([]*int32, len(xs))
	for i, x := range xs {
		if x == nil {
			continue
		}
		v, err := int32s([]int{*x})
		if err != nil {
			return nil, err
		}
		out[i] = &v[0]
	}
	return out, nil
}
