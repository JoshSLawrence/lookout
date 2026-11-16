package entra

import (
	"context"
	"errors"
	"fmt"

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
	// OwnersMirrored means a refresh budget was spent, so they're the
	// owners Lookout last mirrored.
	OwnersMirrored OwnerSource = "mirrored"
)

// ClaimOwners are an app registration's Entra owners, as a claim's
// ownership check read them.
type ClaimOwners struct {
	Owners []uuid.UUID
	Source OwnerSource
	// Limited, when Source is OwnersMirrored, is the refresh budget that
	// was spent.
	Limited *RefreshLimitedError
}

// OwnersForClaim reads one of the Organization's app registrations' Entra
// owners live from Graph, and mirrors them, for the ownership check when a
// Team claims it (ADR-0001, ADR-0004): a mirrored owner can be up to 15
// minutes old.
//
// It takes from the same refresh budgets as Refresh, so claim attempts
// can't fan out into Graph traffic either. If one is spent, it returns the
// mirrored owners instead, with Source OwnersMirrored and the budget in
// Limited. When it's the app registration's own budget that's spent, the
// mirror is at most RefreshInterval old.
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
		s.log.InfoContext(ctx, "a claim's ownership check used the mirrored Entra owners: a refresh budget is spent",
			"organization_id", m.OrgID, "app_registration_id", id, "limit", limited.Limit)
		return ClaimOwners{Owners: row.OwnerObjectIds, Source: OwnersMirrored, Limited: limited}, nil
	}
	if err != nil {
		return ClaimOwners{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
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
