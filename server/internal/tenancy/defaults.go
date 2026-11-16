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

// Defaults returns the Organization defaults for rotation and notification
// timing. Only Organization admins can read them here.
func (s *Service) Defaults(ctx context.Context, m Membership) (rotationpolicy.Defaults, error) {
	if !m.IsAdmin() {
		return rotationpolicy.Defaults{}, ErrForbidden
	}
	return loadDefaults(ctx, s.q, m.OrgID)
}

// SetDefaults replaces the Organization defaults. Only Organization admins
// can. Defaults that break a rule fail with rotationpolicy.Violations and
// change nothing. A change is audited with the old and new defaults; saving
// the same defaults again changes and records nothing.
//
// The Entra tenants' passwordLifetime policies don't apply here yet: each
// Entra tenant has its own, and Resolve checks a Rotation binding's
// effective Lifetime against its Entra tenant's policy.
func (s *Service) SetDefaults(ctx context.Context, m Membership, d rotationpolicy.Defaults) (rotationpolicy.Defaults, error) {
	if !m.IsAdmin() {
		return rotationpolicy.Defaults{}, ErrForbidden
	}
	if err := rotationpolicy.ValidateDefaults(d, rotationpolicy.TenantPolicy{}); err != nil {
		return rotationpolicy.Defaults{}, err
	}
	d = d.Normalized()
	row, err := defaultsRow(m.OrgID, d)
	if err != nil {
		return rotationpolicy.Defaults{}, err
	}
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		if err := lockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		old, err := loadDefaults(ctx, q, m.OrgID)
		if err != nil {
			return err
		}
		if old.Equal(d) {
			return nil
		}
		if err := q.UpsertOrganizationDefaults(ctx, row); err != nil {
			return fmt.Errorf("save the Organization defaults: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.actor(),
			Action:       audit.OrganizationDefaultsChanged,
			TargetType:   audit.TargetOrganization,
			TargetID:     m.OrgID.String(),
			Details:      map[string]any{"from": old, "to": d},
		})
	})
	if err != nil {
		return rotationpolicy.Defaults{}, err
	}
	return d, nil
}

// loadDefaults reads the Organization's defaults: its saved ones, or the
// built-in ones if it has never saved any.
func loadDefaults(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) (rotationpolicy.Defaults, error) {
	r, err := q.GetOrganizationDefaults(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return rotationpolicy.Builtin(), nil
	}
	if err != nil {
		return rotationpolicy.Defaults{}, fmt.Errorf("read the Organization defaults: %w", err)
	}
	return rotationpolicy.Defaults{
		Lifetime: rotationpolicy.LifetimeDefault{
			Days: int(r.LifetimeDays), Locked: r.LifetimeLocked, AllowedDays: ints(r.AllowedLifetimeDays),
		},
		RotationThreshold:     rotationpolicy.DaysDefault{Days: int(r.RotationThresholdDays), Locked: r.RotationThresholdLocked},
		HeadsUpOffset:         rotationpolicy.DaysDefault{Days: int(r.HeadsUpOffsetDays), Locked: r.HeadsUpOffsetLocked},
		DeletionWarningOffset: rotationpolicy.DaysDefault{Days: int(r.DeletionWarningOffsetDays), Locked: r.DeletionWarningOffsetLocked},
		UnmanagedExpiryWarningOffsets: rotationpolicy.OffsetsDefault{
			Days: ints(r.UnmanagedExpiryWarningOffsetDays), Locked: r.UnmanagedExpiryWarningOffsetsLocked,
		},
	}, nil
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
		OrganizationID:                      orgID,
		LifetimeDays:                        days32[0],
		LifetimeLocked:                      d.Lifetime.Locked,
		AllowedLifetimeDays:                 allowed,
		RotationThresholdDays:               days32[1],
		RotationThresholdLocked:             d.RotationThreshold.Locked,
		HeadsUpOffsetDays:                   days32[2],
		HeadsUpOffsetLocked:                 d.HeadsUpOffset.Locked,
		DeletionWarningOffsetDays:           days32[3],
		DeletionWarningOffsetLocked:         d.DeletionWarningOffset.Locked,
		UnmanagedExpiryWarningOffsetDays:    offsets,
		UnmanagedExpiryWarningOffsetsLocked: d.UnmanagedExpiryWarningOffsets.Locked,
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
