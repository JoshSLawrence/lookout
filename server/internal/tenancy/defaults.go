package tenancy

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

// The sync interval's bounds, in seconds. The database refuses anything
// under MinSyncIntervalSeconds too.
const (
	// DefaultSyncIntervalSeconds is the sync interval an Organization
	// starts with.
	DefaultSyncIntervalSeconds = 60
	// MinSyncIntervalSeconds is the platform minimum.
	MinSyncIntervalSeconds = 30
	// MaxSyncIntervalSeconds is an hour. The nightly full sync runs
	// whatever the interval.
	MaxSyncIntervalSeconds = 3600
)

// ErrInvalidSyncInterval means a sync interval outside
// MinSyncIntervalSeconds to MaxSyncIntervalSeconds.
var ErrInvalidSyncInterval = errors.New("sync interval out of range")

// OrganizationDefaults are the Organization defaults for rotation and
// notification timing, and the Organization's sync interval: everything an
// Organization admin sets on the Defaults page. The JSON form, which the
// audit log records, is the API's.
type OrganizationDefaults struct {
	rotationpolicy.Defaults
	// SyncIntervalSeconds is how often the worker runs a delta sync of each
	// of the Organization's Entra tenants.
	SyncIntervalSeconds int `json:"syncIntervalSeconds"`
}

// Normalized returns d with its lists in a canonical order, as
// rotationpolicy.Defaults.Normalized does.
func (d OrganizationDefaults) Normalized() OrganizationDefaults {
	d.Defaults = d.Defaults.Normalized()
	return d
}

// Equal reports whether d and o are the same, ignoring the order of their
// lists.
func (d OrganizationDefaults) Equal(o OrganizationDefaults) bool {
	return d.Defaults.Equal(o.Defaults) && d.SyncIntervalSeconds == o.SyncIntervalSeconds
}

// Defaults returns the Organization defaults for rotation and notification
// timing, and the sync interval. Any Organization member can read them:
// Team owners need them to create Rotation bindings.
func (s *Service) Defaults(ctx context.Context, m Membership) (OrganizationDefaults, error) {
	return loadDefaults(ctx, s.q, m.OrgID)
}

// SetDefaults replaces the Organization defaults and the sync interval.
// Only Organization admins can. A sync interval out of range fails with
// ErrInvalidSyncInterval. Defaults that break a rule, including a changed
// Lifetime whose days or allowed Lifetimes are longer than the
// passwordLifetime policy of any of the Organization's Entra tenants that
// Lookout knows, fail with
// rotationpolicy.Violations. Either way nothing changes. A change is
// audited with the old and new values; saving the same ones again changes
// and records nothing. Locking a default clears the Rotation bindings'
// and app registration defaults' overrides of it.
func (s *Service) SetDefaults(ctx context.Context, m Membership, d OrganizationDefaults) (OrganizationDefaults, error) {
	if !m.IsAdmin() {
		return OrganizationDefaults{}, ErrForbidden
	}
	if d.SyncIntervalSeconds < MinSyncIntervalSeconds || d.SyncIntervalSeconds > MaxSyncIntervalSeconds {
		return OrganizationDefaults{}, ErrInvalidSyncInterval
	}
	d = d.Normalized()
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		if err := lockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		old, err := loadDefaults(ctx, q, m.OrgID)
		if err != nil {
			return err
		}
		// The Entra tenants' policies, as they are now, apply only to a
		// change of Lifetime. Saved Lifetimes that a policy has since
		// tightened below don't block saving anything else: the Defaults
		// page warns about them, and each Rotation binding is held to its
		// own Entra tenant's policy.
		var policies []rotationpolicy.TenantPolicy
		if !old.Lifetime.Equal(d.Lifetime) {
			if policies, err = tenantPolicies(ctx, q, m.OrgID); err != nil {
				return err
			}
		}
		if err := rotationpolicy.ValidateDefaults(d.Defaults, policies); err != nil {
			return err
		}
		if old.Equal(d) {
			return nil
		}
		var cleared clearedOverrides
		if !old.Defaults.Equal(d.Defaults) {
			row, err := defaultsRow(m.OrgID, d.Defaults)
			if err != nil {
				return err
			}
			if err := q.UpsertOrganizationDefaults(ctx, row); err != nil {
				return fmt.Errorf("save the Organization defaults: %w", err)
			}
			if cleared, err = clearLockedOverrides(ctx, q, m.OrgID, d.Defaults); err != nil {
				return err
			}
		}
		if old.SyncIntervalSeconds != d.SyncIntervalSeconds {
			seconds, err := int32s([]int{d.SyncIntervalSeconds})
			if err != nil {
				return err
			}
			if err := q.SetOrganizationSyncInterval(ctx, dbq.SetOrganizationSyncIntervalParams{
				OrganizationID: m.OrgID, SyncIntervalSeconds: seconds[0],
			}); err != nil {
				return fmt.Errorf("save the sync interval: %w", err)
			}
		}
		details := map[string]any{"from": old, "to": d}
		if cleared != (clearedOverrides{}) {
			details["clearedOverrides"] = cleared
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.actor(),
			Action:       audit.OrganizationDefaultsChanged,
			TargetType:   audit.TargetOrganization,
			TargetID:     m.OrgID.String(),
			Details:      details,
		})
	})
	if err != nil {
		return OrganizationDefaults{}, err
	}
	return d, nil
}

// clearedOverrides counts the overrides of Locked defaults that
// saving the Organization defaults cleared, for the audit log.
type clearedOverrides struct {
	RotationBindings        int64 `json:"rotationBindings"`
	AppRegistrationDefaults int64 `json:"appRegistrationDefaults"`
}

// clearLockedOverrides clears every override of a default d Locks, from
// the Organization's Rotation bindings and app registration defaults,
// and deletes the app registration defaults left setting nothing. A
// Locked default is what every binding uses, so Lookout keeps no override
// of one, and rotationpolicy.Resolve never meets a stale one. The caller
// holds the Organization's lock, which saving a binding or app
// registration default takes too.
func clearLockedOverrides(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, d rotationpolicy.Defaults) (clearedOverrides, error) {
	var out clearedOverrides
	if !d.Lifetime.Locked && !d.RotationThreshold.Locked && !d.HeadsUpOffset.Locked && !d.DeletionWarningOffset.Locked {
		return out, nil
	}
	n, err := q.ClearLockedBindingOverrides(ctx, dbq.ClearLockedBindingOverridesParams{
		OrganizationID: orgID, LifetimeLocked: d.Lifetime.Locked, RotationThresholdLocked: d.RotationThreshold.Locked,
		HeadsUpOffsetLocked: d.HeadsUpOffset.Locked, DeletionWarningOffsetLocked: d.DeletionWarningOffset.Locked,
	})
	if err != nil {
		return out, fmt.Errorf("clear the Rotation bindings' overrides of Locked defaults: %w", err)
	}
	out.RotationBindings = n
	if n, err = q.ClearLockedAppRegistrationDefaultOverrides(ctx, dbq.ClearLockedAppRegistrationDefaultOverridesParams{
		OrganizationID: orgID, LifetimeLocked: d.Lifetime.Locked, RotationThresholdLocked: d.RotationThreshold.Locked,
		HeadsUpOffsetLocked: d.HeadsUpOffset.Locked, DeletionWarningOffsetLocked: d.DeletionWarningOffset.Locked,
	}); err != nil {
		return out, fmt.Errorf("clear the app registration defaults' overrides of Locked defaults: %w", err)
	}
	out.AppRegistrationDefaults = n
	if _, err := q.DeleteEmptyAppRegistrationRotationDefaults(ctx, orgID); err != nil {
		return out, fmt.Errorf("delete the app registration defaults left empty: %w", err)
	}
	return out, nil
}

// tenantPolicies are the passwordLifetime limits Lookout knows of the
// Organization's Entra tenants, each named by its display name.
func tenantPolicies(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) ([]rotationpolicy.TenantPolicy, error) {
	rows, err := q.ListEntraTenantPasswordLifetimes(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("read the Entra tenants' passwordLifetime policies: %w", err)
	}
	policies := make([]rotationpolicy.TenantPolicy, len(rows))
	for i, r := range rows {
		days := int(r.PasswordLifetimeDays)
		policies[i] = rotationpolicy.TenantPolicy{EntraTenant: r.DisplayName, MaxPasswordLifetimeDays: &days}
	}
	return policies, nil
}

// LoadDefaults reads the Organization's defaults through q, which may be
// the caller's transaction: package bindings resolves a Rotation binding's
// values against them under the Organization's lock.
func LoadDefaults(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) (OrganizationDefaults, error) {
	return loadDefaults(ctx, q, orgID)
}

// loadDefaults reads the Organization's defaults, its saved ones or the
// built-in ones if it has never saved any, and its sync interval.
func loadDefaults(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) (OrganizationDefaults, error) {
	interval, err := q.GetOrganizationSyncInterval(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return OrganizationDefaults{}, ErrNotFound
	}
	if err != nil {
		return OrganizationDefaults{}, fmt.Errorf("read the sync interval: %w", err)
	}
	d := OrganizationDefaults{Defaults: rotationpolicy.Builtin(), SyncIntervalSeconds: int(interval)}
	r, err := q.GetOrganizationDefaults(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, nil
	}
	if err != nil {
		return OrganizationDefaults{}, fmt.Errorf("read the Organization defaults: %w", err)
	}
	d.Defaults = rotationpolicy.Defaults{
		Lifetime: rotationpolicy.LifetimeDefault{
			Days: int(r.LifetimeDays), Locked: r.LifetimeLocked, AllowedDays: ints(r.AllowedLifetimeDays),
		},
		RotationThreshold:             rotationpolicy.DaysDefault{Days: int(r.RotationThresholdDays), Locked: r.RotationThresholdLocked},
		HeadsUpOffset:                 rotationpolicy.DaysDefault{Days: int(r.HeadsUpOffsetDays), Locked: r.HeadsUpOffsetLocked},
		DeletionWarningOffset:         rotationpolicy.DaysDefault{Days: int(r.DeletionWarningOffsetDays), Locked: r.DeletionWarningOffsetLocked},
		UnmanagedExpiryWarningOffsets: rotationpolicy.OffsetsDefault{Days: ints(r.UnmanagedExpiryWarningOffsetDays)},
	}
	return d, nil
}

// defaultsRow is d as a row, for defaults that have passed validation.
func defaultsRow(orgID uuid.UUID, d rotationpolicy.Defaults) (dbq.UpsertOrganizationDefaultsParams, error) {
	days := []int{d.Lifetime.Days, d.RotationThreshold.Days, d.HeadsUpOffset.Days, d.DeletionWarningOffset.Days}
	days32, err := int32s(days)
	if err != nil {
		return dbq.UpsertOrganizationDefaultsParams{}, err
	}
	allowed, err := int32s(d.Lifetime.AllowedDays)
	if err != nil {
		return dbq.UpsertOrganizationDefaultsParams{}, err
	}
	offsets, err := int32s(d.UnmanagedExpiryWarningOffsets.Days)
	if err != nil {
		return dbq.UpsertOrganizationDefaultsParams{}, err
	}
	return dbq.UpsertOrganizationDefaultsParams{
		OrganizationID:                   orgID,
		LifetimeDays:                     days32[0],
		LifetimeLocked:                   d.Lifetime.Locked,
		AllowedLifetimeDays:              allowed,
		RotationThresholdDays:            days32[1],
		RotationThresholdLocked:          d.RotationThreshold.Locked,
		HeadsUpOffsetDays:                days32[2],
		HeadsUpOffsetLocked:              d.HeadsUpOffset.Locked,
		DeletionWarningOffsetDays:        days32[3],
		DeletionWarningOffsetLocked:      d.DeletionWarningOffset.Locked,
		UnmanagedExpiryWarningOffsetDays: offsets,
	}, nil
}

func ints(xs []int32) []int {
	out := make([]int, len(xs))
	for i, x := range xs {
		out[i] = int(x)
	}
	return out
}

// int32s converts days for the database. Validation keeps every value far
// inside int32; this guards against a caller that skipped it.
func int32s(xs []int) ([]int32, error) {
	out := make([]int32, len(xs))
	for i, x := range xs {
		if x < math.MinInt32 || x > math.MaxInt32 {
			return nil, fmt.Errorf("%d days is out of range: validate the Organization defaults before saving them", x)
		}
		out[i] = int32(x)
	}
	return out, nil
}
