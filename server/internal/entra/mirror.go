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

// RefreshAppOwners reads one of the Organization's mirrored app
// registrations' Entra owners live from Graph, stores them and returns them
// sorted. Syncs only read every app registration's owners every
// OwnersRefreshInterval, because delta queries don't report owner changes,
// so a single-app-registration refresh and the ownership check when a Team
// claims one use this to see them now. It fails with tenancy.ErrNotFound if
// the Organization doesn't mirror the app registration, or it's gone from
// Entra.
func (s *Service) RefreshAppOwners(ctx context.Context, m tenancy.Membership, tenantID, objectID uuid.UUID) ([]uuid.UUID, error) {
	row, err := s.q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: tenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read Entra tenant: %w", err)
	}
	creds, err := OpenCredentials(s.q, s.keys, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	if err != nil {
		return nil, err
	}
	owners, err := s.graph.Tenant(creds).Owners(ctx, objectID)
	if errors.Is(err, azure.ErrNotFound) {
		return nil, tenancy.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read the Entra owners of app registration %s: %w", objectID, err)
	}
	owners = sortedOwners(owners)
	n, err := s.q.SetAppRegistrationOwners(ctx, dbq.SetAppRegistrationOwnersParams{
		OrganizationID: m.OrgID, EntraTenantID: tenantID, ObjectID: objectID, Owners: owners,
	})
	if err != nil {
		return nil, fmt.Errorf("store Entra owners: %w", err)
	}
	if n == 0 {
		return nil, tenancy.ErrNotFound
	}
	return owners, nil
}
