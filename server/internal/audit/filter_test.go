package audit_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// seeded is an entry as TestListOrganizationFilters wrote it.
type seeded struct {
	id                     int64
	org                    uuid.UUID
	actor                  *uuid.UUID
	action                 audit.Action
	team, app, entraTenant *uuid.UUID
	// kvConnection is the Key Vault connection it targets, if it targets one.
	kvConnection *uuid.UUID
	at           time.Time
}

func (s seeded) keeps(f audit.Filter) bool {
	eq := func(want, got *uuid.UUID) bool { return want == nil || (got != nil && *got == *want) }
	return (f.From == nil || !s.at.Before(*f.From)) &&
		(f.To == nil || s.at.Before(*f.To)) &&
		(f.Actor == nil || (s.actor != nil && *s.actor == *f.Actor)) &&
		(!f.System || s.actor == nil) &&
		(f.Action == "" || s.action == f.Action) &&
		(f.Group == "" || audit.GroupOf(s.action) == f.Group) &&
		eq(f.Team, s.team) && eq(f.AppRegistration, s.app) && eq(f.EntraTenant, s.entraTenant) &&
		eq(f.KeyVaultConnection, s.kvConnection)
}

// seedEntries writes n entries across org and other, which share Teams,
// app registrations, Entra tenants and Key Vault connections by ID, an hour
// apart from base. Some target a Key Vault connection; the rest a test
// object.
func seedEntries(t *testing.T, pool *pgxpool.Pool, org, other uuid.UUID, base time.Time, n int) []seeded {
	t.Helper()
	accounts := []uuid.UUID{uuid.New(), uuid.New()}
	teams := []uuid.UUID{uuid.New(), uuid.New()}
	apps := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	tenants := []uuid.UUID{uuid.New(), uuid.New()}
	kvConnections := []uuid.UUID{uuid.New(), uuid.New()}
	actions := []audit.Action{
		audit.BindingRotated, audit.AppRegistrationClaimed, audit.TeamMemberAdded, audit.CleanupFailed,
		audit.InvitationSent, audit.RotationFailed, audit.NoteEdited,
	}
	var out []seeded
	for i := range n {
		s := seeded{org: org, action: actions[i%len(actions)], at: base.Add(time.Duration(i) * time.Hour)}
		if i%5 == 0 {
			s.org = other
		}
		if i%3 != 0 {
			s.actor = &accounts[i%2]
		}
		if i%4 != 0 {
			s.team = &teams[i%2]
		}
		if i%7 != 3 {
			s.app = &apps[i%3]
			s.entraTenant = &tenants[i%3%2]
		}
		targetType, targetID := "test", "x"
		if i%6 == 1 {
			s.kvConnection = &kvConnections[i%4/2]
			targetType, targetID = audit.TargetKeyVaultConnection, s.kvConnection.String()
		}
		role := "system"
		if s.actor != nil {
			role = "organization_admin"
		}
		if err := pool.QueryRow(t.Context(), `INSERT INTO audit_entries
			(organization_id, actor_account_id, acting_role, action, target_type, target_id, created_at,
			 team_id, app_registration_id, entra_tenant_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
			s.org, s.actor, role, string(s.action), targetType, targetID, s.at, s.team, s.app, s.entraTenant).Scan(&s.id); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

// TestListOrganizationFilters checks every filter, alone and combined,
// against what was written, a page of 3 at a time, so the cursor carries
// each filter across pages. Another Organization's entries, which relate to
// the same objects, never appear.
func TestListOrganizationFilters(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := t.Context()
	org, other := uuid.New(), uuid.New()
	base := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	entries := seedEntries(t, pool, org, other, base, 120)
	pick := func(i int) seeded { return entries[i] }
	from, to := base.Add(20*time.Hour), base.Add(90*time.Hour)
	filters := map[string]audit.Filter{
		"none":                             {},
		"from":                             {From: &from},
		"to":                               {To: &to},
		"date range":                       {From: &from, To: &to},
		"system":                           {System: true},
		"an Account":                       {Actor: pick(1).actor},
		"action":                           {Action: audit.BindingRotated},
		"group":                            {Group: audit.GroupRotation},
		"Team":                             {Team: pick(1).team},
		"app registration":                 {AppRegistration: pick(1).app},
		"Entra tenant":                     {EntraTenant: pick(1).entraTenant},
		"Key Vault connection":             {KeyVaultConnection: pick(1).kvConnection},
		"another Key Vault connection":     {KeyVaultConnection: pick(7).kvConnection},
		"Key Vault connection from a date": {KeyVaultConnection: pick(1).kvConnection, From: &from},
		"Team and group":                   {Team: pick(1).team, Group: audit.GroupRotation},
		"everything": {
			From: &from, To: &to, Actor: pick(1).actor, Group: audit.GroupClaims, Team: pick(1).team,
			AppRegistration: pick(1).app, EntraTenant: pick(1).entraTenant,
		},
		"system, app registration and date": {System: true, AppRegistration: pick(6).app, From: &from},
		"no such Team":                      {Team: new(uuid.New())},
		"action and its group":              {Action: audit.BindingRotated, Group: audit.GroupRotation},
		// Nothing matches an action outside the group chosen, rather than
		// the group being ignored.
		"action outside the group": {Action: audit.BindingRotated, Group: audit.GroupClaims},
	}
	for name, f := range filters {
		t.Run(name, func(t *testing.T) {
			var want []int64
			for _, s := range slices.Backward(entries) {
				if s.org == org && s.keeps(f) {
					want = append(want, s.id)
				}
			}
			var got []int64
			var before int64
			for pages := 0; ; pages++ {
				if pages > 100 {
					t.Fatal("pagination doesn't end")
				}
				page, err := audit.ListOrganization(ctx, pool, org, f, before, 3)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range page.Entries {
					if e.OrganizationID == nil || *e.OrganizationID != org {
						t.Fatalf("entry %d belongs to %v, not the Organization asked for", e.ID, e.OrganizationID)
					}
					got = append(got, e.ID)
				}
				if page.Next == 0 {
					break
				}
				before = page.Next
			}
			if !slices.Equal(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
			if name != "no such Team" && name != "everything" && name != "action outside the group" && len(want) == 0 {
				t.Errorf("the seed has nothing this filter keeps, so it tests nothing")
			}
		})
	}
}

func TestListOrganizationRejectsInvalidFilters(t *testing.T) {
	pool := dbtest.Pool(t)
	now := time.Now()
	for name, f := range map[string]audit.Filter{
		"empty date range":   {From: &now, To: &now},
		"Account and system": {Actor: new(uuid.New()), System: true},
		"unknown action":     {Action: "nothing.happened"},
		"unknown group":      {Group: "nonsense"},
		"malformed actor":    malformedActor(),
	} {
		if _, err := audit.ListOrganization(t.Context(), pool, uuid.New(), f, 0, 10); !errors.Is(err, audit.ErrInvalidFilter) {
			t.Errorf("%s: %v, want ErrInvalidFilter", name, err)
		}
	}
}

func malformedActor() audit.Filter {
	var f audit.Filter
	f.SetActor("nobody")
	return f
}

func TestSetActor(t *testing.T) {
	id := uuid.New()
	var f audit.Filter
	f.SetActor(audit.SystemActor)
	if !f.System || f.Actor != nil {
		t.Errorf("SetActor(system) = %+v, want the system", f)
	}
	f.SetActor(id.String())
	if f.System || f.Actor == nil || *f.Actor != id {
		t.Errorf("SetActor(%s) = %+v, want that Account alone", id, f)
	}
}
