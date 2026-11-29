package entra

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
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
	Total, ExpiredUnmanaged, ExpiringUnmanaged, Active, UnmanagedActive, Orphaned int
	// Superseded is those a Rotation binding has replaced that still work,
	// which Total and the rest leave out.
	Superseded int
	// ExemptActive is the active ones an exemption is in force on, which
	// UnmanagedActive leaves out, and ExemptWithoutWarnings those of them
	// it turns expiry warnings off for.
	ExemptActive, ExemptWithoutWarnings int
}

// AppRegistrationCounts counts app registrations.
type AppRegistrationCounts struct {
	Total, Unmanaged, WithExpiredUnmanaged, WithExpiringUnmanaged, WithOrphaned int
	// PartiallyManaged and Exempt are those whose status is
	// ManagementPartiallyManaged and ManagementExempt.
	PartiallyManaged, Exempt int
	// WithUnmanagedActive is those with a client secret UnmanagedActive
	// counts, so not an exempt one.
	WithUnmanagedActive int
	// WithBindingAttention is those with a Broken, failing or paused
	// Rotation binding.
	WithBindingAttention int
	// WithSuperseded is those with a client secret Superseded counts, and
	// WithRotating those with a Rotation binding Rotating counts.
	WithSuperseded, WithRotating int
}

// RotationBindingCounts counts Rotation bindings.
type RotationBindingCounts struct {
	Total, Broken, Failing, Paused int
	// Rotating is those due to rotate by the horizon, or overdue, as a
	// Digest's scheduled rotations count them.
	Rotating int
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
	threshold, err := builtinThresholdDays()
	if err != nil {
		return Summary{}, err
	}
	now := s.Now()
	r, err := s.q.GetAppRegistrationSummary(ctx, dbq.GetAppRegistrationSummaryParams{
		OrganizationID: m.OrgID, TeamID: teamID, Now: now, Until: now.AddDate(0, 0, expiringWithinDays),
		BuiltinThresholdDays: threshold, AttentionStates: AttentionBindingStates(),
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
			Active: int(r.Active), UnmanagedActive: int(r.UnmanagedActive), Orphaned: int(r.Orphaned),
			Superseded: int(r.Superseded), ExemptActive: int(r.ExemptActive), ExemptWithoutWarnings: int(r.ExemptWithoutWarnings),
		},
		AppRegistrations: AppRegistrationCounts{
			Total: int(r.AppRegistrations), Unmanaged: int(r.UnmanagedAppRegistrations),
			PartiallyManaged: int(r.PartiallyManagedAppRegistrations), Exempt: int(r.ExemptAppRegistrations),
			WithUnmanagedActive:  int(r.WithUnmanagedActive),
			WithExpiredUnmanaged: int(r.WithExpiredUnmanaged), WithExpiringUnmanaged: int(r.WithExpiringUnmanaged),
			WithOrphaned: int(r.WithOrphaned), WithBindingAttention: int(r.WithBindingAttention),
			WithSuperseded: int(r.WithSuperseded), WithRotating: int(r.WithRotating),
		},
		RotationBindings: RotationBindingCounts{
			Total: int(r.RotationBindings), Broken: int(r.Broken), Failing: int(r.Failing), Paused: int(r.Paused),
			Rotating: int(r.Rotating),
		},
		EntraTenants: int(r.EntraTenants),
	}, nil
}

// builtinThresholdDays is the rotation threshold of a binding that neither
// sets one nor has an Organization default.
func builtinThresholdDays() (int32, error) {
	d := rotationpolicy.Builtin().RotationThreshold.Days
	if d < 1 || d > MaxExpiryDays {
		return 0, fmt.Errorf("a built-in rotation threshold of %d days is out of range", d)
	}
	return int32(d), nil
}

// StopperSeverity is dbq.ListConnectionAttention's severity for a problem
// that stops a connection: it can't sync, write, be read or authenticate,
// or its self-rotation is failing.
const StopperSeverity = 1

// ConnectionCounts is what stops an Organization's Entra connections, Mail
// connection, Key Vault connections and Registered vaults now: the problems an Organization admin's Organization
// digest lists (dbq.ListConnectionAttention defines them) with
// StopperSeverity, as of now. An orphaned client secret on a connection's
// app registration, which the digest lists as no danger, isn't one, nor is
// a client secret that only expires soon.
type ConnectionCounts struct {
	// Total is the connections there are: an Entra connection for each
	// Entra tenant, the Mail connection if there is one, and the Key Vault
	// connections; and the Registered vaults.
	Total int
	// WithProblems is how many of them have at least one problem.
	WithProblems int
	// MailHasProblems is whether the Mail connection is one of them.
	MailHasProblems bool
	// KeyVaultWithProblems is how many of them are Key Vault connections.
	KeyVaultWithProblems int
	// VaultsWithProblems is how many of them are Registered vaults.
	VaultsWithProblems int
	// First is the most severe problem, and of those the longest-standing,
	// as the digest ranks them; nil if there's none.
	First *ConnectionProblem
	// Objects is each connection and vault with a problem once, by its
	// most severe problem, ranked as First is, so First is Objects[0]: the
	// Overview links to each one's page.
	Objects []ConnectionProblem
}

// ConnectionProblem is one problem with a connection or a Registered vault.
type ConnectionProblem struct {
	// Connection is "entra", "mail" or "key_vault", or "vault" for a
	// Registered vault.
	Connection string
	// Name is the Entra tenant's display name for an Entra connection, a Key
	// Vault connection's or a Registered vault's own, and empty for the Mail
	// connection.
	Name string
	// TenantID is the Entra tenant's ID for an Entra connection, and nil
	// for the others.
	TenantID *uuid.UUID
	// KeyVaultConnectionID is a Key Vault connection's ID, and nil for the
	// others.
	KeyVaultConnectionID *uuid.UUID
	// RegisteredVaultID is a Registered vault's ID, and nil for the others.
	RegisteredVaultID *uuid.UUID
	// Problem is ListConnectionAttention's: sync_failed,
	// write_insufficient, client_secret_unreadable, self_rotation_failing,
	// client_secret_expired or check_failing.
	Problem string
	// CheckProblem is what the check found, for check_failing.
	CheckProblem *string
	// Vaults is how many Registered vaults a Key Vault connection whose checks
	// are failing reaches.
	Vaults int
	// At is since when, or when the client secret expired.
	At time.Time
}

// Connections is what stops the Organization's connections and vaults now, for
// the Overview. Only its Organization admins may see it; anyone else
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
	// Each Entra connection is its Entra tenant's, and each Key Vault
	// connection and Registered vault its own; there's one Mail connection.
	seen := map[string]bool{}
	for _, r := range rows {
		if r.Severity != StopperSeverity {
			continue
		}
		key := r.Connection
		switch {
		case r.TenantID != nil:
			key += ":" + r.TenantID.String()
		case r.KeyVaultConnectionID != nil:
			key += ":" + r.KeyVaultConnectionID.String()
		case r.RegisteredVaultID != nil:
			key += ":" + r.RegisteredVaultID.String()
		}
		if !seen[key] {
			seen[key] = true
			out.WithProblems++
			switch r.Connection {
			case "key_vault":
				out.KeyVaultWithProblems++
			case "vault":
				out.VaultsWithProblems++
			}
			// The rows come most severe first, then longest-standing, so
			// an object's first row is its most severe problem.
			p := ConnectionProblem{
				Connection: r.Connection, Name: r.Name, TenantID: r.TenantID, KeyVaultConnectionID: r.KeyVaultConnectionID,
				RegisteredVaultID: r.RegisteredVaultID, Problem: r.Problem, CheckProblem: r.CheckProblem, Vaults: int(r.Vaults), At: r.At,
			}
			if r.Connection == "mail" {
				p.Name = ""
			}
			out.Objects = append(out.Objects, p)
		}
		out.MailHasProblems = out.MailHasProblems || r.Connection == "mail"
	}
	if len(out.Objects) > 0 {
		out.First = &out.Objects[0]
	}
	return out, nil
}
