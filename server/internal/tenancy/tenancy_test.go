package tenancy_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// fixture is an Organization with an Organization admin (A, a Platform
// operator), a second Organization admin (B), a member (C) and a pending
// Invitation.
type fixture struct {
	pool         *pgxpool.Pool
	svc          *tenancy.Service
	a, b, c      uuid.UUID
	orgID        uuid.UUID
	invitationID uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := t.Context()
	pool := dbtest.Pool(t)
	f := &fixture{pool: pool, svc: tenancy.New(pool, nil, slog.New(slog.DiscardHandler))}
	for _, acct := range []struct {
		id       *uuid.UUID
		name     string
		operator bool
	}{{&f.a, "A", true}, {&f.b, "B", false}, {&f.c, "C", false}} {
		err := pool.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, is_config_platform_operator)
			VALUES ($1, $2, $3, $4) RETURNING id`, uuid.New(), uuid.New(), acct.name, acct.operator).Scan(acct.id)
		if err != nil {
			t.Fatal(err)
		}
	}
	org, err := f.svc.CreateOrganization(ctx, f.a, "Contoso", "contoso")
	if err != nil {
		t.Fatal(err)
	}
	f.orgID = org.ID
	f.exec(t, `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin'), ($1, $3, 'member')`, f.orgID, f.b, f.c)
	inv, err := f.svc.Invite(ctx, f.membership(t, f.a), "A", "someone@contoso.example", tenancy.RoleMember)
	if err != nil {
		t.Fatal(err)
	}
	f.invitationID = inv.ID
	return f
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) membership(t *testing.T, accountID uuid.UUID) tenancy.Membership {
	t.Helper()
	m, err := f.svc.Membership(t.Context(), accountID, "contoso")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

type action struct {
	name string
	do   func(context.Context) error
}

// adminActions are everything an Organization admin can change, done with
// membership m, in an order that lets each succeed for a current admin.
func (f *fixture) adminActions(m tenancy.Membership) []action {
	return []action{
		{"promote a member", func(ctx context.Context) error {
			_, err := f.svc.SetMemberRole(ctx, m, f.c, tenancy.RoleAdmin)
			return err
		}},
		{"invite", func(ctx context.Context) error {
			_, err := f.svc.Invite(ctx, m, "B", "another@contoso.example", tenancy.RoleMember)
			return err
		}},
		{"resend an Invitation", func(ctx context.Context) error {
			_, err := f.svc.ResendInvitation(ctx, m, "B", f.invitationID)
			return err
		}},
		{"change an Invitation's role", func(ctx context.Context) error {
			_, err := f.svc.SetInvitationRole(ctx, m, f.invitationID, tenancy.RoleAdmin)
			return err
		}},
		{"revoke an Invitation", func(ctx context.Context) error {
			_, err := f.svc.RevokeInvitation(ctx, m, f.invitationID)
			return err
		}},
		{"remove a member", func(ctx context.Context) error { return f.svc.RemoveMember(ctx, m, f.c, nil) }},
	}
}

func (f *fixture) state(t *testing.T) string {
	t.Helper()
	var s string
	err := f.pool.QueryRow(t.Context(), `SELECT jsonb_build_object(
		'members', (SELECT jsonb_agg(m ORDER BY m.account_id) FROM organization_members m WHERE m.organization_id = $1),
		'invitations', (SELECT jsonb_agg(i ORDER BY i.id) FROM invitations i WHERE i.organization_id = $1)
	)::text`, f.orgID).Scan(&s)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The authorization layer reads the caller's role before the transaction
// starts. An Organization admin demoted or removed after that must not get
// the in-flight request through: each change reads the role again under
// the Organization's lock.
func TestStaleAdminMembershipIsRejected(t *testing.T) {
	for name, revoke := range map[string]string{
		"demoted": `UPDATE organization_members SET role = 'member' WHERE organization_id = $1 AND account_id = $2`,
		"removed": `DELETE FROM organization_members WHERE organization_id = $1 AND account_id = $2`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			stale := f.membership(t, f.b)
			if !stale.IsAdmin() {
				t.Fatal("B should start as an Organization admin")
			}
			f.exec(t, revoke, f.orgID, f.b)
			before := f.state(t)
			for _, a := range f.adminActions(stale) {
				if err := a.do(t.Context()); !errors.Is(err, tenancy.ErrForbidden) {
					t.Errorf("%s with a stale admin membership: err = %v, want ErrForbidden", a.name, err)
				}
			}
			if after := f.state(t); after != before {
				t.Errorf("the Organization changed:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

// The race itself: B's request reaches the database while A's transaction
// demoting B holds the Organization's lock. B's request waits for it, then
// sees the demotion.
func TestDemotionRacingAnAdminRequest(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	stale := f.membership(t, f.b)

	tx, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `SELECT id FROM organizations WHERE id = $1 FOR UPDATE`, f.orgID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE organization_members SET role = 'member' WHERE organization_id = $1 AND account_id = $2`, f.orgID, f.b); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- f.svc.RemoveMember(ctx, stale, f.c, nil) }()
	select {
	case err := <-done:
		t.Fatalf("RemoveMember didn't wait for the Organization's lock: err = %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, tenancy.ErrForbidden) {
			t.Errorf("RemoveMember by the just-demoted B: err = %v, want ErrForbidden", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RemoveMember never finished")
	}
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM organization_members WHERE organization_id = $1 AND account_id = $2`, f.orgID, f.c).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Error("the demoted admin removed C")
	}
}

// A current admin still can.
func TestCurrentAdminActionsSucceed(t *testing.T) {
	f := newFixture(t)
	for _, a := range f.adminActions(f.membership(t, f.b)) {
		if err := a.do(t.Context()); err != nil {
			t.Errorf("%s: %v", a.name, err)
		}
	}
}

// TestMemberListIsForOrganizationAdmins keeps the member directory for
// Organization admins in the service, whatever the router checks first
// (ADR-0012): a member who isn't one is refused, before the filter is
// read, so a bad one tells them nothing.
func TestMemberListIsForOrganizationAdmins(t *testing.T) {
	f := newFixture(t)
	for _, filter := range []tenancy.MemberFilter{
		{Limit: tenancy.DefaultMemberLimit},
		{Query: "a", Limit: tenancy.DefaultMemberLimit},
		{Limit: tenancy.DefaultMemberLimit, CountOnly: true},
		{Limit: 0, After: "not a cursor"},
	} {
		if _, err := f.svc.ListMembers(t.Context(), f.membership(t, f.c), filter); !errors.Is(err, tenancy.ErrForbidden) {
			t.Errorf("a member listed members with %+v: %v, want ErrForbidden", filter, err)
		}
	}
	list, err := f.svc.ListMembers(t.Context(), f.membership(t, f.b), tenancy.MemberFilter{Limit: tenancy.DefaultMemberLimit})
	if err != nil || list.Total != 3 || len(list.Members) != 3 {
		t.Errorf("an Organization admin listed %+v, %v; want A, B and C", list, err)
	}
}
