package entra

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// ErrDeletedInEntra means the app registration is gone from Entra: a sync
// or a live read found it deleted.
var ErrDeletedInEntra = errors.New("the app registration was deleted in Entra")

// OwnerSource is where a claim's ownership check read the app
// registration's Entra owners from.
type OwnerSource string

// Owner sources.
const (
	// OwnersLive means they were read from Microsoft Graph just now.
	OwnersLive OwnerSource = "live"
	// OwnersMirrored means they're the owners Lookout mirrored, which are
	// fresh (MirroredOwnersFresh): for a single claim, because the app
	// registration was refreshed from Entra within RefreshInterval (see
	// OwnersForClaim); for a bulk Claim, always.
	OwnersMirrored OwnerSource = "mirrored"
)

// MirroredOwnersMaxAge is how long ago the last sync may have read every
// Entra owner of an Entra tenant for a claim to rely on the mirror:
// OwnersRefreshInterval, plus a margin for a sync that's due but hasn't run
// yet.
const MirroredOwnersMaxAge = OwnersRefreshInterval + 2*time.Minute

// MirroredOwnersFresh reports whether an Entra tenant's mirrored Entra
// owners are fresh enough for a claim to go by, at now: its last sync
// succeeded, lastSyncError being nil, and read every owner within
// MirroredOwnersMaxAge, at ownersRefreshedAt. A single claim goes by them
// only when it can't read Entra live; a bulk Claim always does (ADR-0004's
// amendment), and the SQL that prepares one says the same.
func MirroredOwnersFresh(lastSyncError *string, ownersRefreshedAt *time.Time, now time.Time) bool {
	return lastSyncError == nil && ownersRefreshedAt != nil && now.Sub(*ownersRefreshedAt) <= MirroredOwnersMaxAge
}

// ClaimOwners are an app registration's Entra owners, as a claim's
// ownership check read them.
type ClaimOwners struct {
	Owners []uuid.UUID
	Source OwnerSource
	// MirroredAt, when Source is OwnersMirrored, is when a sync last read
	// every Entra owner in the app registration's Entra tenant.
	MirroredAt *time.Time
}

// MirrorStaleError means a claim's ownership check couldn't read the app
// registration's Entra owners live, because the app registration was
// refreshed from Entra less than RefreshInterval ago, and the mirrored
// owners aren't fresh enough to rely on instead: the Entra tenant's last
// sync failed, or none has read its owners within MirroredOwnersMaxAge.
// Trying again after RetryAfter reads them live.
type MirrorStaleError struct {
	RetryAfter time.Duration
	// SyncFailed is whether the Entra tenant's last sync failed;
	// otherwise MirroredAt is when its owners were last read, or nil if
	// never.
	SyncFailed bool
	MirroredAt *time.Time
}

func (e *MirrorStaleError) Error() string {
	return "the app registration's mirrored Entra owners are too old to check a claim against"
}

// OwnersForClaim reads one of the Organization's app registrations' Entra
// owners live from Graph, and mirrors them, for the ownership check when a
// Team claims it (ADR-0001, ADR-0004): a mirrored owner can be up to 15
// minutes old.
//
// It takes from the same refresh budgets as Refresh, so claim attempts
// can't fan out into Graph traffic either:
//
//   - Past the Entra tenant's or the Account's budget, it fails with that
//     *RefreshLimitedError. It never falls back to the mirror then, so
//     nobody can spend a budget to force a claim against stale owners.
//   - Past the app registration's own budget, someone refreshed it from
//     Entra within RefreshInterval. Then it returns the mirrored owners,
//     with Source OwnersMirrored, but only if they're fresh: the Entra
//     tenant's last sync succeeded and read every owner within
//     MirroredOwnersMaxAge. Otherwise it fails with *MirrorStaleError.
//
// It fails with tenancy.ErrNotFound if the Organization has no such app
// registration, with ErrDeletedInEntra (flagging it) if Entra says it's
// gone, and with *RefreshFailedError if Graph doesn't answer.
func (s *Service) OwnersForClaim(ctx context.Context, m tenancy.Membership, id uuid.UUID) (ClaimOwners, error) {
	row, err := s.q.GetAppRegistration(ctx, dbq.GetAppRegistrationParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return ClaimOwners{}, tenancy.ErrNotFound
	}
	if err != nil {
		return ClaimOwners{}, fmt.Errorf("read app registration: %w", err)
	}
	err = s.claimRefresh(ctx, m, row)
	if limited, ok := errors.AsType[*RefreshLimitedError](err); ok {
		if limited.Limit != LimitAppRegistration {
			return ClaimOwners{}, limited
		}
		return s.mirroredOwners(ctx, m, row, limited)
	}
	if err != nil {
		return ClaimOwners{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, RefreshTimeout)
	defer cancel()
	owners, err := s.RefreshAppOwners(ctx, m, row.EntraTenantID, row.ObjectID)
	if errors.Is(err, tenancy.ErrNotFound) {
		// The row exists, so it's Entra that no longer has it.
		if err := s.markDeleted(ctx, row); err != nil {
			return ClaimOwners{}, err
		}
		return ClaimOwners{}, ErrDeletedInEntra
	}
	if err != nil {
		return ClaimOwners{}, &RefreshFailedError{Problem: azure.ProblemOf(err), Err: err}
	}
	return ClaimOwners{Owners: owners, Source: OwnersLive}, nil
}

// mirroredOwners returns the app registration's mirrored Entra owners if
// they're fresh enough for a claim, or *MirrorStaleError.
func (s *Service) mirroredOwners(ctx context.Context, m tenancy.Membership, row dbq.AppRegistrationView, limited *RefreshLimitedError) (ClaimOwners, error) {
	tenant, err := s.q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: row.EntraTenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ClaimOwners{}, tenancy.ErrNotFound
	}
	if err != nil {
		return ClaimOwners{}, fmt.Errorf("read Entra tenant: %w", err)
	}
	stale := &MirrorStaleError{RetryAfter: limited.RetryAfter, SyncFailed: tenant.LastSyncError != nil, MirroredAt: tenant.OwnersRefreshedAt}
	if !MirroredOwnersFresh(tenant.LastSyncError, tenant.OwnersRefreshedAt, s.Now()) {
		s.log.InfoContext(ctx, "refused a claim's ownership check: it can't read Entra now and the mirrored owners are stale",
			"organization_id", m.OrgID, "app_registration_id", row.ID, "sync_failed", stale.SyncFailed)
		return ClaimOwners{}, stale
	}
	s.log.InfoContext(ctx, "a claim's ownership check used the mirrored Entra owners: the app registration was refreshed moments ago",
		"organization_id", m.OrgID, "app_registration_id", row.ID)
	return ClaimOwners{Owners: row.OwnerObjectIds, Source: OwnersMirrored, MirroredAt: tenant.OwnersRefreshedAt}, nil
}
