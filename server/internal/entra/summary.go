package entra

import (
	"context"
	"fmt"
	"time"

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

// ConnectionCounts is what's wrong with an Organization's Entra
// connections and Mail connection now: the problems an Organization
// admin's Organization digest lists (dbq.ListConnectionAttention defines
// them), as of now, so a client secret that only expires soon isn't one.
type ConnectionCounts struct {
	// Total is the connections there are: an Entra connection for each
	// Entra tenant, and the Mail connection if there is one.
	Total int
	// WithProblems is how many of them have at least one problem.
	WithProblems int
	// MailHasProblems is whether the Mail connection is one of them.
	MailHasProblems bool
	// First is the most severe problem, and of those the longest-standing,
	// as the digest ranks them; nil if there's none.
	First *ConnectionProblem
}

// ConnectionProblem is one problem with a connection.
type ConnectionProblem struct {
	// Connection is "entra" or "mail".
	Connection string
	// Name is the Entra tenant's display name for an Entra connection, and
	// empty for the Mail connection.
	Name string
	// Problem is ListConnectionAttention's: sync_failed,
	// write_insufficient, client_secret_unreadable, self_rotation_failing,
	// client_secret_expired or orphaned_client_secret.
	Problem string
	// At is since when, or when the client secret expired.
	At time.Time
}

// Connections is what's wrong with the Organization's connections now,
// for the Overview. Only its Organization admins may see it; anyone else
// is tenancy.ErrForbidden.
func (s *Service) Connections(ctx context.Context, m tenancy.Membership) (ConnectionCounts, error) {
	if !m.IsAdmin() {
		return ConnectionCounts{}, tenancy.ErrForbidden
	}
	now := s.Now()
	// Until now: what's wrong already, not what will be.
	rows, err := s.q.ListConnectionAttention(ctx, dbq.ListConnectionAttentionParams{OrganizationID: m.OrgID, Now: now, Until: now})
	if err != nil {
		return ConnectionCounts{}, fmt.Errorf("list connection problems: %w", err)
	}
	total, err := s.q.CountConnections(ctx, m.OrgID)
	if err != nil {
		return ConnectionCounts{}, fmt.Errorf("count connections: %w", err)
	}
	out := ConnectionCounts{Total: int(total)}
	// Each Entra connection is its Entra tenant's; there's one Mail
	// connection.
	seen := map[string]bool{}
	for _, r := range rows {
		key := r.Connection
		if r.Connection == "entra" && r.TenantID != nil {
			key += ":" + r.TenantID.String()
		}
		if !seen[key] {
			seen[key] = true
			out.WithProblems++
		}
		out.MailHasProblems = out.MailHasProblems || r.Connection == "mail"
	}
	// The rows come most severe first, then longest-standing.
	if len(rows) > 0 {
		r := rows[0]
		out.First = &ConnectionProblem{Connection: r.Connection, Name: r.Name, Problem: r.Problem, At: r.At}
		if r.Connection == "mail" {
			out.First.Name = ""
		}
	}
	return out, nil
}
