package tenancy_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// addMember adds a new Account to the fixture's Organization as a plain
// member.
func (f *fixture) addMember(t *testing.T, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := f.pool.QueryRow(t.Context(), `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES ($1, $2, $3) RETURNING id`, uuid.New(), uuid.New(), name).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'member')`, f.orgID, id)
	return id
}

// ownedTeam creates a Team that owner creates, with the others as more
// Team owners.
func (f *fixture) ownedTeam(t *testing.T, name string, owner uuid.UUID, others ...uuid.UUID) uuid.UUID {
	t.Helper()
	team, err := f.svc.CreateTeam(t.Context(), f.membership(t, owner), name)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range others {
		if _, err := f.svc.AddTeamMember(t.Context(), f.membership(t, owner), team.ID, o, tenancy.TeamRoleOwner); err != nil {
			t.Fatal(err)
		}
	}
	return team.ID
}

func (f *fixture) owners(t *testing.T, teamID uuid.UUID) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM team_members WHERE team_id = $1 AND role = 'owner'`, teamID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// teamActions are everything a Team owner can change about a Team, done
// with membership m.
func (f *fixture) teamActions(m tenancy.Membership, team, member uuid.UUID) []action {
	return []action{
		{"add a Team member", func(ctx context.Context) error {
			_, err := f.svc.AddTeamMember(ctx, m, team, f.a, tenancy.TeamRoleMember)
			return err
		}},
		{"change a Team role", func(ctx context.Context) error {
			_, err := f.svc.SetTeamMemberRole(ctx, m, team, member, tenancy.TeamRoleOwner, nil)
			return err
		}},
		{"remove a Team member", func(ctx context.Context) error { return f.svc.RemoveTeamMember(ctx, m, team, member, nil) }},
		{"delete the Team", func(ctx context.Context) error { return f.svc.DeleteTeam(ctx, m, team, "Payments") }},
	}
}

func (f *fixture) teamState(t *testing.T, team uuid.UUID) string {
	t.Helper()
	var s string
	err := f.pool.QueryRow(t.Context(), `SELECT jsonb_build_object(
		'team', (SELECT to_jsonb(t) FROM teams t WHERE t.id = $1),
		'members', (SELECT jsonb_agg(m ORDER BY m.account_id) FROM team_members m WHERE m.team_id = $1)
	)::text`, team).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The Team role is read inside the transaction, so a Team owner demoted
// after their request began, or an Organization admin acting as a Team
// owner who has since been demoted, can't get a Team change through.
func TestStaleTeamAuthorityIsRejected(t *testing.T) {
	for name, tc := range map[string]struct {
		actor  func(f *fixture) uuid.UUID
		revoke string
	}{
		"Team owner demoted": {
			actor:  func(f *fixture) uuid.UUID { return f.c },
			revoke: `UPDATE team_members SET role = 'member' WHERE account_id = $2 AND organization_id = $1`,
		},
		"Organization admin demoted": {
			actor:  func(f *fixture) uuid.UUID { return f.b },
			revoke: `UPDATE organization_members SET role = 'member' WHERE organization_id = $1 AND account_id = $2`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			d := f.addMember(t, "D")
			team := f.ownedTeam(t, "Payments", d, f.c)
			actor := tc.actor(f)
			stale := f.membership(t, actor)
			for _, a := range f.teamActions(stale, team, d) {
				f.exec(t, tc.revoke, f.orgID, actor)
				before := f.teamState(t, team)
				if err := a.do(t.Context()); !errors.Is(err, tenancy.ErrForbidden) {
					t.Errorf("%s: err = %v, want ErrForbidden", a.name, err)
				}
				if after := f.teamState(t, team); after != before {
					t.Errorf("%s changed the Team:\nbefore %s\nafter  %s", a.name, before, after)
				}
			}
		})
	}
}

// A Team change waits for the Organization's lock, then sees what the
// transaction holding it did.
func TestTeamChangeWaitsForTheOrganizationLock(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	d := f.addMember(t, "D")
	team := f.ownedTeam(t, "Payments", d, f.c)
	m := f.membership(t, f.c)

	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `SELECT id FROM organizations WHERE id = $1 FOR UPDATE`, f.orgID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE team_members SET role = 'member' WHERE team_id = $1 AND account_id = $2`, team, f.c); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- f.svc.RemoveTeamMember(ctx, m, team, d, nil) }()
	select {
	case err := <-done:
		t.Fatalf("RemoveTeamMember didn't wait for the Organization's lock: err = %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, tenancy.ErrForbidden) {
			t.Errorf("RemoveTeamMember by the just-demoted C: err = %v, want ErrForbidden", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RemoveTeamMember never finished")
	}
	if f.owners(t, team) != 1 {
		t.Error("the demoted Team owner removed the last one")
	}
}

// race runs both functions at once, many times over, each time on a fresh
// Team with two Team owners, C and D. Exactly one of each pair must
// succeed, and the Team must always keep a Team owner.
func race(t *testing.T, name string, do func(r raceRound) (func() error, func() error)) {
	t.Run(name, func(t *testing.T) {
		f := newFixture(t)
		d := f.addMember(t, "D")
		r := raceRound{
			ctx: t.Context(), svc: f.svc, c: f.c, d: d,
			ma: f.membership(t, f.a), mb: f.membership(t, f.b), mc: f.membership(t, f.c), md: f.membership(t, d),
		}
		for i := range 15 {
			r.team = f.ownedTeam(t, fmt.Sprintf("Team %d", i), f.c, d)
			first, second := do(r)
			var wg sync.WaitGroup
			start := make(chan struct{})
			errs := make([]error, 2)
			for j, fn := range []func() error{first, second} {
				wg.Go(func() {
					<-start
					errs[j] = fn()
				})
			}
			close(start)
			wg.Wait()

			failed := 0
			for _, err := range errs {
				switch {
				case err == nil:
				case errors.Is(err, tenancy.ErrLastTeamOwner), errors.Is(err, tenancy.ErrForbidden):
					failed++
				default:
					t.Fatalf("round %d: unexpected error %v", i, err)
				}
			}
			if failed != 1 {
				t.Fatalf("round %d: %d of 2 failed (%v), want exactly 1", i, failed, errs)
			}
			if n := f.owners(t, r.team); n != 1 {
				t.Fatalf("round %d: the Team has %d Team owners, want 1", i, n)
			}
			// Start the next round afresh: without this Team, which may
			// have D as its last Team owner, and with D in the
			// Organization.
			f.exec(t, `DELETE FROM teams WHERE id = $1`, r.team)
			f.exec(t, `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'member') ON CONFLICT DO NOTHING`, f.orgID, d)
		}
	})
}

// raceRound is one round of race: a Team with Team owners C and D, in an
// Organization where A and B are Organization admins.
type raceRound struct {
	ctx            context.Context
	svc            *tenancy.Service
	team, c, d     uuid.UUID
	ma, mb, mc, md tenancy.Membership
}

// The last-owner rule holds under concurrency: two changes that would each
// leave one Team owner can't both succeed and leave none.
func TestLastTeamOwnerUnderConcurrency(t *testing.T) {
	race(t, "each demotes the other", func(r raceRound) (func() error, func() error) {
		return func() error {
				_, err := r.svc.SetTeamMemberRole(r.ctx, r.mc, r.team, r.d, tenancy.TeamRoleMember, nil)
				return err
			}, func() error {
				_, err := r.svc.SetTeamMemberRole(r.ctx, r.md, r.team, r.c, tenancy.TeamRoleMember, nil)
				return err
			}
	})
	race(t, "both leave", func(r raceRound) (func() error, func() error) {
		return func() error { return r.svc.RemoveTeamMember(r.ctx, r.mc, r.team, r.c, nil) },
			func() error { return r.svc.RemoveTeamMember(r.ctx, r.md, r.team, r.d, nil) }
	})
	race(t, "an admin removes each", func(r raceRound) (func() error, func() error) {
		return func() error { return r.svc.RemoveTeamMember(r.ctx, r.ma, r.team, r.c, nil) },
			func() error { return r.svc.RemoveTeamMember(r.ctx, r.mb, r.team, r.d, nil) }
	})
	race(t, "one leaves as the other is removed from the Organization", func(r raceRound) (func() error, func() error) {
		return func() error { return r.svc.RemoveTeamMember(r.ctx, r.mc, r.team, r.c, nil) },
			func() error { return r.svc.RemoveMember(r.ctx, r.ma, r.d, nil) }
	})
}

// Postgres refuses a Team with no Team owner, whatever the application
// does: the second line behind the lock.
func TestTheDatabaseKeepsATeamOwner(t *testing.T) {
	f := newFixture(t)
	team := f.ownedTeam(t, "Payments", f.c)
	ctx := t.Context()
	for name, sql := range map[string]string{
		"demote": `UPDATE team_members SET role = 'member' WHERE team_id = $1`,
		"remove": `DELETE FROM team_members WHERE team_id = $1`,
	} {
		if _, err := f.pool.Exec(ctx, sql, team); err == nil {
			t.Errorf("%s the last Team owner: no error", name)
		}
	}
	if f.owners(t, team) != 1 {
		t.Error("the Team lost its Team owner")
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO teams (organization_id, name, created_by) VALUES ($1, 'Ownerless', $2)`, f.orgID, f.a); err == nil {
		t.Error("created a Team with no Team owner")
	}
	// Deleting the Team takes its Team owners with it.
	if _, err := f.pool.Exec(ctx, `DELETE FROM teams WHERE id = $1`, team); err != nil {
		t.Errorf("delete the Team: %v", err)
	}
}

// A Team member can't join a Team in another Organization, even by writing
// to the database directly.
func TestTeamMembersBelongToTheTeamsOrganization(t *testing.T) {
	f := newFixture(t)
	team := f.ownedTeam(t, "Payments", f.c)
	other, err := f.svc.CreateOrganization(t.Context(), f.a, "Fabrikam", "fabrikam")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), `INSERT INTO team_members (team_id, organization_id, account_id, role) VALUES ($1, $2, $3, 'member')`,
		team, other.ID, f.a); err == nil {
		t.Error("joined a Team through another Organization")
	}
	var outsider uuid.UUID
	if err := f.pool.QueryRow(t.Context(), `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES ($1, $2, 'Outsider') RETURNING id`, uuid.New(), uuid.New()).Scan(&outsider); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), `INSERT INTO team_members (team_id, organization_id, account_id, role) VALUES ($1, $2, $3, 'member')`,
		team, f.orgID, outsider); err == nil {
		t.Error("an Account outside the Organization joined its Team")
	}
}
