package tenancy_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// claimedApp adds an Entra tenant with one app registration to the
// fixture's Organization, claimed by team, and returns the app
// registration's ID.
func (f *fixture) claimedApp(t *testing.T, team uuid.UUID) uuid.UUID {
	t.Helper()
	tenant := uuid.New()
	f.exec(t, `INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
		VALUES ($1, $2, 'Contoso', gen_random_uuid(), 1, '\x00')`, tenant, f.orgID)
	var app uuid.UUID
	if err := f.pool.QueryRow(t.Context(), `INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name)
		VALUES ($1, $2, gen_random_uuid(), gen_random_uuid(), 'Payroll') RETURNING id`, f.orgID, tenant).Scan(&app); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO claims (app_registration_id, organization_id, team_id, method) VALUES ($1, $2, $3, 'organization_admin')`,
		app, f.orgID, team)
	return app
}

func (f *fixture) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// failingReleaser releases a Team's claims, then fails, as a release that
// went wrong halfway would.
type failingReleaser struct{}

var errReleaseFailed = errors.New("release failed")

func (failingReleaser) ReleaseTeam(ctx context.Context, _ pgx.Tx, q *dbq.Queries, m tenancy.Membership, _ audit.Actor, teamID uuid.UUID, _ *uuid.UUID) error {
	orgID := m.OrgID
	ids, err := q.ListTeamClaimsForUpdate(ctx, dbq.ListTeamClaimsForUpdateParams{OrganizationID: orgID, TeamID: teamID})
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := q.DeleteClaim(ctx, dbq.DeleteClaimParams{OrganizationID: orgID, AppRegistrationID: id}); err != nil {
			return err
		}
	}
	return errReleaseFailed
}

// Deleting a Team and releasing what it holds happen in one transaction:
// if the release fails, the Team and its claims are as they were. And
// without a TeamReleaser, the database refuses to delete a Team that still
// claims an app registration or has a pending claim request.
func TestDeleteTeamReleasesAtomically(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	team := f.ownedTeam(t, "Payments", f.c)
	app := f.claimedApp(t, team)

	failing := tenancy.New(f.pool, nil, slog.New(slog.DiscardHandler), tenancy.WithTeamReleaser(failingReleaser{}))
	if err := failing.DeleteTeam(ctx, f.membership(t, f.c), team, "Payments"); !errors.Is(err, errReleaseFailed) {
		t.Fatalf("DeleteTeam with a failing release = %v", err)
	}
	if n := f.count(t, `SELECT count(*) FROM claims WHERE app_registration_id = $1 AND team_id = $2`, app, team); n != 1 {
		t.Error("a failed release still released the claim")
	}
	if n := f.count(t, `SELECT count(*) FROM teams WHERE id = $1`, team); n != 1 {
		t.Error("a failed release still deleted the Team")
	}

	// f.svc has no TeamReleaser.
	if err := f.svc.DeleteTeam(ctx, f.membership(t, f.c), team, "Payments"); err == nil {
		t.Error("deleted a Team that still claims an app registration, without releasing it")
	}
	f.exec(t, `DELETE FROM claims`)
	f.exec(t, `INSERT INTO claim_requests (organization_id, app_registration_id, team_id, team_name, justification)
		VALUES ($1, $2, $3, 'Payments', 'Ours')`, f.orgID, app, team)
	if err := f.svc.DeleteTeam(ctx, f.membership(t, f.c), team, "Payments"); err == nil {
		t.Error("deleted a Team with a pending claim request, without cancelling it")
	}
	f.exec(t, `UPDATE claim_requests SET status = 'cancelled', decided_at = now()`)
	if err := f.svc.DeleteTeam(ctx, f.membership(t, f.c), team, "Payments"); err != nil {
		t.Fatalf("DeleteTeam with nothing left to release = %v", err)
	}
	// The decided request outlives its Team, by name.
	if n := f.count(t, `SELECT count(*) FROM claim_requests WHERE team_id IS NULL AND team_name = 'Payments'`); n != 1 {
		t.Error("the Team's decided claim request didn't outlive it")
	}
}
