package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// maxLifetimeMigration is the migration that replaces the list of Lifetimes
// a Team or a Rotation binding may choose with the longest of them.
const maxLifetimeMigration = 87

// TestMaxLifetimeMigration covers migration 00087: a list of 90 and 365
// days becomes a longest of 365, and no Lifetime in use changes, up or
// down. Down, the longest becomes each of the five Lifetimes up to it.
func TestMaxLifetimeMigration(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	d := builtinDefaults()
	d.Lifetime = api.LifetimeDefault{Days: 90, MaxDays: 365}
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	wantStatus(t, o.setTeamDefaults(o.blake, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(365)}), http.StatusOK)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{Overrides: &api.BindingOverrides{LifetimeDays: new(180)}})
	wantStatus(t, res, http.StatusCreated)
	latest := schemaOf(t, h.db.Owner)

	lifetimes := func(when string) {
		t.Helper()
		var organization, team, binding int
		if err := h.db.Owner.QueryRow(t.Context(), `SELECT (SELECT lifetime_days FROM organization_defaults),
			(SELECT lifetime_days FROM team_rotation_defaults), (SELECT lifetime_days FROM rotation_bindings)`).
			Scan(&organization, &team, &binding); err != nil {
			t.Fatal(err)
		}
		if organization != 90 || team != 365 || binding != 180 {
			t.Errorf("%s, the Lifetimes are %d, %d and %d days; want 90, 365 and 180", when, organization, team, binding)
		}
	}
	list := func(when, want string) {
		t.Helper()
		var got string
		if err := h.db.Owner.QueryRow(t.Context(), `SELECT allowed_lifetime_days::text FROM organization_defaults`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s, the list is %s, want %s", when, got, want)
		}
	}

	h.migrateTo(maxLifetimeMigration - 1)
	list("migrated down from a longest of 365", "{90,180,365}")
	lifetimes("migrated down")

	h.exec(`UPDATE organization_defaults SET allowed_lifetime_days = '{90,365}'`)
	h.migrateToLatest()
	wantSameSchema(t, "migrated up again", schemaOf(t, h.db.Owner), latest)
	if got := h.defaults(o.avery, "contoso"); !sameDefaults(got, d) {
		t.Errorf("a list of 90 and 365 became %+v, want a longest of 365 and nothing else changed", got.Lifetime)
	}
	lifetimes("migrated up")

	// A longest below every one of the five still leaves the earlier
	// version a list.
	h.exec(`UPDATE organization_defaults SET lifetime_days = 60, max_lifetime_days = 60`)
	h.migrateTo(maxLifetimeMigration - 1)
	list("migrated down from a longest of 60", "{90}")
}
