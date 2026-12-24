package db_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy/policytest"
)

// policyScene is one Organization of TestBindingPolicyViewMatchesRotationpolicy:
// a Team with a Rotation binding laid out as a combination of the layers,
// and a second Team, which sets nothing, with a binding that sets nothing.
type policyScene struct {
	c                     policytest.Combination
	org                   uuid.UUID
	binding, otherBinding uuid.UUID
}

// TestBindingPolicyViewMatchesRotationpolicy holds binding_policy_view, the
// SQL every query reads a binding's values from, to rotationpolicy.Layer,
// in every combination of the layers the database can hold, Organization
// and Team Locks of different values among them: the same days,
// source and Lock for each value. One Team's defaults never reach another
// Team's bindings, or another Organization's. And the rotation scheduler's
// query finds a binding due by the threshold the view gives it.
func TestBindingPolicyViewMatchesRotationpolicy(t *testing.T) {
	d := dbtest.Migrated(t)
	ctx := t.Context()
	var account uuid.UUID
	if err := d.App.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Policy') RETURNING id`).Scan(&account); err != nil {
		t.Fatal(err)
	}
	var scenes []policyScene
	for i, c := range policytest.Combinations() {
		scenes = append(scenes, newPolicyScene(t, d.App, account, i, c))
	}
	// An Organization with nothing but a binding, beside all the others'
	// Team defaults.
	plain := newPolicyScene(t, d.App, account, len(scenes), policytest.Combination{Defaults: rotationpolicy.Builtin()})

	rows, err := d.App.Query(ctx, `SELECT binding_id, organization_id,
		lifetime_days, lifetime_source, lifetime_locked_by,
		rotation_threshold_days, rotation_threshold_source, rotation_threshold_locked_by,
		heads_up_offset_days, heads_up_offset_source, heads_up_offset_locked_by,
		deletion_warning_offset_days, deletion_warning_offset_source, deletion_warning_offset_locked_by,
		grace_period_days, grace_period_source, grace_period_locked_by
		FROM binding_policy_view`)
	if err != nil {
		t.Fatal(err)
	}
	type viewRow struct {
		org    uuid.UUID
		values rotationpolicy.Values
	}
	byBinding := map[uuid.UUID]viewRow{}
	builtin := rotationpolicy.Builtin()
	for rows.Next() {
		var id, org uuid.UUID
		var days [5]*int32
		var source [5]string
		var lockedBy [5]*string
		if err := rows.Scan(&id, &org, &days[0], &source[0], &lockedBy[0], &days[1], &source[1], &lockedBy[1],
			&days[2], &source[2], &lockedBy[2], &days[3], &source[3], &lockedBy[3],
			&days[4], &source[4], &lockedBy[4]); err != nil {
			t.Fatal(err)
		}
		// NULL days are Lookout's built-in default, which the callers pass.
		fallback := [5]int{builtin.Lifetime.Days, builtin.RotationThreshold.Days, builtin.HeadsUpOffset.Days, builtin.DeletionWarningOffset.Days, builtin.GracePeriod.Days}
		var v [5]rotationpolicy.Value
		for i := range v {
			v[i] = rotationpolicy.Value{Days: fallback[i], Source: rotationpolicy.Source(source[i])}
			if days[i] != nil {
				v[i].Days = int(*days[i])
			}
			if lockedBy[i] != nil {
				v[i].LockedBy = rotationpolicy.LockedBy(*lockedBy[i])
			}
		}
		byBinding[id] = viewRow{org: org, values: rotationpolicy.Values{Lifetime: v[0], RotationThreshold: v[1], HeadsUpOffset: v[2], DeletionWarningOffset: v[3], GracePeriod: v[4]}}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(byBinding) != 2*len(scenes)+2 {
		t.Fatalf("the view has %d bindings, want %d", len(byBinding), 2*len(scenes)+2)
	}

	for _, s := range scenes {
		t.Run(s.c.String(), func(t *testing.T) {
			got := byBinding[s.binding]
			if got.org != s.org {
				t.Errorf("the view puts the binding in Organization %s, not %s", got.org, s.org)
			}
			if want := s.c.Layer(); got.values != want {
				t.Errorf("view = %+v, Layer = %+v", got.values, want)
			}
			if want := s.c.Want(); got.values != want {
				t.Errorf("view = %+v, want %+v", got.values, want)
			}
			// The other Team's binding follows only the Organization.
			other := s.c
			other.TeamRow, other.TeamSet, other.TeamLocked, other.OwnSet = false, false, [5]bool{}, false
			other.Team, other.Overrides = rotationpolicy.TeamDefaults{}, rotationpolicy.Overrides{}
			if got, want := byBinding[s.otherBinding].values, other.Want(); got != want {
				t.Errorf("another Team's binding = %+v, want %+v", got, want)
			}
		})
	}
	if got, want := byBinding[plain.binding].values, plain.c.Want(); got != want {
		t.Errorf("another Organization's binding = %+v, want %+v", got, want)
	}

	// Each binding's current client secret expires an hour inside its
	// threshold, then an hour outside it: the scheduler's query, with the
	// built-in threshold it passes, finds it due only the first time.
	q := dbq.New(d.App)
	all := append(slices.Clone(scenes), plain)
	for _, inside := range []bool{true, false} {
		for _, s := range all {
			hours := 24*byBinding[s.binding].values.RotationThreshold.Days + 1
			if inside {
				hours -= 2
			}
			exec(ctx, t, d.App, `DELETE FROM binding_client_secrets WHERE binding_id = $1`, s.binding)
			exec(ctx, t, d.App, `INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at)
				SELECT id, app_registration_id, gen_random_uuid(), 'current', now() + make_interval(hours => $2)
				FROM rotation_bindings WHERE id = $1`, s.binding, hours)
		}
		due, err := bindings.DueBindings(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range all {
			if slices.Contains(due, s.binding) != inside {
				t.Errorf("%s: due %t with its client secret expiring an hour %s its threshold of %d days",
					s.c, !inside, map[bool]string{true: "inside", false: "outside"}[inside], byBinding[s.binding].values.RotationThreshold.Days)
			}
		}
	}

	// And each binding's superseded client secret expired an hour less than
	// its Grace period ago, then an hour more: cleanup finds it due only the
	// second time.
	for _, passed := range []bool{false, true} {
		for _, s := range all {
			hours := 24*byBinding[s.binding].values.GracePeriod.Days - 1
			if passed {
				hours += 2
			}
			exec(ctx, t, d.App, `DELETE FROM binding_client_secrets WHERE binding_id = $1`, s.binding)
			exec(ctx, t, d.App, `INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, superseded_at)
				SELECT id, app_registration_id, gen_random_uuid(), 'superseded', now() - make_interval(hours => $2), now() - interval '30 days'
				FROM rotation_bindings WHERE id = $1`, s.binding, hours)
		}
		due, err := bindings.DueCleanups(ctx, q, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range all {
			if slices.Contains(due, s.binding) != passed {
				t.Errorf("%s: due a cleanup %t, an hour %s its Grace period of %d days",
					s.c, !passed, map[bool]string{true: "after", false: "before"}[passed], byBinding[s.binding].values.GracePeriod.Days)
			}
		}
	}
}

// newPolicyScene writes Organization i, laid out as c.
func newPolicyScene(t *testing.T, pool *pgxpool.Pool, account uuid.UUID, i int, c policytest.Combination) policyScene {
	t.Helper()
	ctx := t.Context()
	s := policyScene{c: c}
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ($1, $1, $2) RETURNING id`,
		fmt.Sprintf("policy-%d", i), account).Scan(&s.org); err != nil {
		t.Fatal(err)
	}
	exec(ctx, t, pool, `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, s.org, account)
	var tenant uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext)
		VALUES (gen_random_uuid(), $1, 'Contoso', gen_random_uuid(), 1, '\x00') RETURNING tenant_id`, s.org).Scan(&tenant); err != nil {
		t.Fatal(err)
	}
	if c.OrgSaved {
		x := c.Defaults
		exec(ctx, t, pool, `INSERT INTO organization_defaults (organization_id, lifetime_days, lifetime_locked, max_lifetime_days,
			rotation_threshold_days, rotation_threshold_locked, heads_up_offset_days, heads_up_offset_locked,
			deletion_warning_offset_days, deletion_warning_offset_locked, grace_period_days, grace_period_locked, unmanaged_expiry_warning_offset_days)
			VALUES ($1, $2, $3, 730, $4, $5, $6, $7, $8, $9, $10, $11, '{30,14,7}')`,
			s.org, x.Lifetime.Days, x.Lifetime.Locked, x.RotationThreshold.Days, x.RotationThreshold.Locked,
			x.HeadsUpOffset.Days, x.HeadsUpOffset.Locked, x.DeletionWarningOffset.Days, x.DeletionWarningOffset.Locked,
			x.GracePeriod.Days, x.GracePeriod.Locked)
	}
	bind := func(team string, own rotationpolicy.Overrides, teamDefaults *rotationpolicy.TeamDefaults) uuid.UUID {
		t.Helper()
		var teamID, app, binding uuid.UUID
		// Every Team keeps a Team owner, from the start.
		if err := pool.QueryRow(ctx, `WITH t AS (
				INSERT INTO teams (organization_id, name, created_by) VALUES ($1, $2, $3) RETURNING id, organization_id
			), owner AS (
				INSERT INTO team_members (team_id, organization_id, account_id, role) SELECT id, organization_id, $3, 'owner' FROM t
			)
			SELECT id FROM t`, s.org, team, account).Scan(&teamID); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name)
			VALUES ($1, $2, gen_random_uuid(), gen_random_uuid(), $3) RETURNING id`, s.org, tenant, team+" app").Scan(&app); err != nil {
			t.Fatal(err)
		}
		exec(ctx, t, pool, `INSERT INTO claims (app_registration_id, organization_id, team_id, method) VALUES ($1, $2, $3, 'organization_admin')`, app, s.org, teamID)
		if teamDefaults != nil {
			x := *teamDefaults
			exec(ctx, t, pool, `INSERT INTO team_rotation_defaults (team_id, organization_id, lifetime_days, lifetime_locked,
				rotation_threshold_days, rotation_threshold_locked, heads_up_offset_days, heads_up_offset_locked,
				deletion_warning_offset_days, deletion_warning_offset_locked, grace_period_days, grace_period_locked)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`, teamID, s.org,
				x.LifetimeDays, x.Locked.LifetimeDays, x.RotationThresholdDays, x.Locked.RotationThresholdDays,
				x.HeadsUpOffsetDays, x.Locked.HeadsUpOffsetDays, x.DeletionWarningOffsetDays, x.Locked.DeletionWarningOffsetDays,
				x.GracePeriodDays, x.Locked.GracePeriodDays)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name,
			lifetime_days, rotation_threshold_days, heads_up_offset_days, deletion_warning_offset_days, grace_period_days)
			VALUES ($1, $2, 'https://contoso.vault.azure.net/', $3, $4, $5, $6, $7, $8) RETURNING id`,
			s.org, app, team, own.LifetimeDays, own.RotationThresholdDays, own.HeadsUpOffsetDays, own.DeletionWarningOffsetDays, own.GracePeriodDays).Scan(&binding); err != nil {
			t.Fatal(err)
		}
		return binding
	}
	var team *rotationpolicy.TeamDefaults
	if c.TeamRow {
		// A row of NULLs, where it sets nothing.
		team = &c.Team
	}
	s.binding = bind("payments", c.Overrides, team)
	s.otherBinding = bind("operations", rotationpolicy.Overrides{}, nil)
	return s
}

func exec(ctx context.Context, t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := pool.Exec(ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
}
