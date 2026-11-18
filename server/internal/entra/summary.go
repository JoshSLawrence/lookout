package entra

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// DefaultSummaryExpiryDays is how far ahead Summary looks for expiring
// client secrets unless asked otherwise.
const DefaultSummaryExpiryDays = 30

// Summary is what the Overview counts in an Organization, or in one Team's
// claimed app registrations (dbq.GetAppRegistrationSummary defines each
// count). Its expired and expiring client secrets, and its Broken, failing
// and paused Rotation bindings and orphaned client secrets, are what a
// Digest's Needs attention lists for the same scope, instant and horizon.
type Summary struct {
	ClientSecrets    ClientSecretCounts
	AppRegistrations AppRegistrationCounts
	RotationBindings RotationBindingCounts
	EntraTenants     int
}

// ClientSecretCounts counts client secrets.
type ClientSecretCounts struct {
	Total, ExpiredUnmanaged, ExpiringUnmanaged, UnmanagedActive, Orphaned int
}

// AppRegistrationCounts counts app registrations.
type AppRegistrationCounts struct {
	Total, Unmanaged, WithExpiredUnmanaged, WithExpiringUnmanaged, WithOrphaned int
	// WithBindingAttention is those with a Broken, failing or paused
	// Rotation binding.
	WithBindingAttention int
}

// RotationBindingCounts counts Rotation bindings.
type RotationBindingCounts struct {
	Total, Broken, Failing, Paused int
}

// Summary counts the Organization's app registrations, client secrets and
// Rotation bindings as of now, or, when teamID isn't nil, those of the app
// registrations that Team claims, as the master list's Team filter keeps
// them. Client secrets expiring within expiringWithinDays days count as
// expiring. Any Organization member can read it, for any of its Teams; a
// Team of another Organization, or none, is tenancy.ErrTeamNotFound.
func (s *Service) Summary(ctx context.Context, m tenancy.Membership, teamID *uuid.UUID, expiringWithinDays int) (Summary, error) {
	if expiringWithinDays < 1 || expiringWithinDays > MaxExpiryDays {
		return Summary{}, fmt.Errorf("%w: expiring within runs from 1 to %d days", ErrInvalidFilter, MaxExpiryDays)
	}
	now := s.Now()
	r, err := s.q.GetAppRegistrationSummary(ctx, dbq.GetAppRegistrationSummaryParams{
		OrganizationID: m.OrgID, TeamID: teamID, Now: now, Until: now.AddDate(0, 0, expiringWithinDays),
	})
	if err != nil {
		return Summary{}, fmt.Errorf("summarise app registrations: %w", err)
	}
	if !r.TeamFound {
		return Summary{}, tenancy.ErrTeamNotFound
	}
	return Summary{
		ClientSecrets: ClientSecretCounts{
			Total: int(r.ClientSecrets), ExpiredUnmanaged: int(r.ExpiredUnmanaged), ExpiringUnmanaged: int(r.ExpiringUnmanaged),
			UnmanagedActive: int(r.UnmanagedActive), Orphaned: int(r.Orphaned),
		},
		AppRegistrations: AppRegistrationCounts{
			Total: int(r.AppRegistrations), Unmanaged: int(r.UnmanagedAppRegistrations),
			WithExpiredUnmanaged: int(r.WithExpiredUnmanaged), WithExpiringUnmanaged: int(r.WithExpiringUnmanaged),
			WithOrphaned: int(r.WithOrphaned), WithBindingAttention: int(r.WithBindingAttention),
		},
		RotationBindings: RotationBindingCounts{
			Total: int(r.RotationBindings), Broken: int(r.Broken), Failing: int(r.Failing), Paused: int(r.Paused),
		},
		EntraTenants: int(r.EntraTenants),
	}, nil
}
