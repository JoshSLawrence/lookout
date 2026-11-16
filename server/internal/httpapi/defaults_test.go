package httpapi_test

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

func builtinDefaults() api.OrganizationDefaults {
	return api.OrganizationDefaults{
		Lifetime:                      api.LifetimeDefault{Days: 180, AllowedDays: []api.LifetimeDays{90, 180, 365, 545, 730}},
		RotationThreshold:             api.DaysDefault{Days: 30},
		HeadsUpOffset:                 api.DaysDefault{Days: 40},
		DeletionWarningOffset:         api.DaysDefault{Days: 15},
		UnmanagedExpiryWarningOffsets: api.OffsetsDefault{Days: []int{30, 14, 7}},
	}
}

func (h *harness) defaults(b *browser, slug string) api.OrganizationDefaults {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/"+slug+"/defaults")
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.OrganizationDefaults](h.t, res)
}

func (h *harness) setDefaults(b *browser, slug string, d api.OrganizationDefaults) *response {
	h.t.Helper()
	return h.call(b, http.MethodPut, "/api/v1/orgs/"+slug+"/defaults", d)
}

func sameDefaults(a, b api.OrganizationDefaults) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestOrganizationDefaults(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")

	// An Organization starts with the built-in defaults.
	if got := h.defaults(avery, "contoso"); !sameDefaults(got, builtinDefaults()) {
		t.Fatalf("new Organization's defaults = %+v, want the built-in ones", got)
	}

	// An Organization admin changes them, locks some, and narrows the
	// Lifetimes. Lists come back in order: allowed Lifetimes ascending,
	// Expiry warning offsets descending.
	want := builtinDefaults()
	want.Lifetime = api.LifetimeDefault{Days: 90, AllowedDays: []api.LifetimeDays{180, 90}}
	want.RotationThreshold = api.DaysDefault{Days: 20, Locked: true}
	want.HeadsUpOffset = api.DaysDefault{Days: 45}
	want.DeletionWarningOffset = api.DaysDefault{Days: 10, Locked: true}
	want.UnmanagedExpiryWarningOffsets = api.OffsetsDefault{Days: []int{7, 60, 30}}
	res := h.setDefaults(avery, "contoso", want)
	wantStatus(t, res, http.StatusOK)
	want.Lifetime.AllowedDays = []api.LifetimeDays{90, 180}
	want.UnmanagedExpiryWarningOffsets.Days = []int{60, 30, 7}
	if got := decode[api.OrganizationDefaults](t, res); !sameDefaults(got, want) {
		t.Errorf("PUT returned %+v, want %+v", got, want)
	}
	if got := h.defaults(avery, "contoso"); !sameDefaults(got, want) {
		t.Errorf("GET after PUT = %+v, want %+v", got, want)
	}

	// The change is audited with the old and new defaults.
	if got := h.auditActions(org.Id); !slices.Equal(got, []string{"organization.created", "organization_defaults.changed"}) {
		t.Fatalf("audit = %v", got)
	}
	var details struct {
		From, To api.OrganizationDefaults
	}
	var raw []byte
	var role, actor string
	if err := h.pool.QueryRow(t.Context(), `SELECT details, acting_role, actor_account_id::text FROM audit_entries
		WHERE organization_id = $1 AND action = 'organization_defaults.changed'`, org.Id).Scan(&raw, &role, &actor); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &details); err != nil {
		t.Fatal(err)
	}
	if !sameDefaults(details.From, builtinDefaults()) || !sameDefaults(details.To, want) {
		t.Errorf("audit details = %s, want from the built-in defaults to the new ones", raw)
	}
	if role != "organization_admin" || actor != avery.accountID.String() {
		t.Errorf("audit actor = %s as %s, want the admin as organization_admin", actor, role)
	}

	// Saving the same defaults again, in another order, changes nothing and
	// records nothing.
	again := want
	again.UnmanagedExpiryWarningOffsets.Days = []int{7, 30, 60}
	wantStatus(t, h.setDefaults(avery, "contoso", again), http.StatusOK)
	if n := len(h.auditActions(org.Id)); n != 2 {
		t.Errorf("saving unchanged defaults wrote an audit entry: %v", h.auditActions(org.Id))
	}

	// Any member reads them, for creating Rotation bindings; only
	// Organization admins change them.
	blake := h.join(avery, "contoso", "member")
	if got := h.defaults(blake, "contoso"); !sameDefaults(got, want) {
		t.Errorf("a member reads %+v, want %+v", got, want)
	}
	wantError(t, h.setDefaults(blake, "contoso", builtinDefaults()), http.StatusForbidden, "organization_admin_required")
	if got := h.defaults(avery, "contoso"); !sameDefaults(got, want) {
		t.Errorf("a member changed the defaults: %+v", got)
	}
}

func TestOrganizationDefaultsValidation(t *testing.T) {
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")

	type violation struct{ field, rule string }
	for _, tc := range []struct {
		name   string
		change func(*api.OrganizationDefaults)
		want   []violation
	}{
		{"threshold not below Lifetime", func(d *api.OrganizationDefaults) {
			d.Lifetime.Days = 90
			d.RotationThreshold.Days = 90
			d.HeadsUpOffset.Days = 89
		}, []violation{{"rotationThreshold.days", "threshold_below_lifetime"}, {"headsUpOffset.days", "heads_up_above_threshold"}}},
		{"heads-up not below Lifetime", func(d *api.OrganizationDefaults) {
			d.Lifetime.Days = 90
			d.HeadsUpOffset.Days = 90
		}, []violation{{"headsUpOffset.days", "heads_up_below_lifetime"}}},
		{"deletion warning not below threshold", func(d *api.OrganizationDefaults) {
			d.DeletionWarningOffset.Days = 30
		}, []violation{{"deletionWarningOffset.days", "deletion_warning_below_threshold"}}},
		// The spec forbids these values, but the API mustn't rely on that.
		{"Lifetime over 730 days", func(d *api.OrganizationDefaults) {
			d.Lifetime.Days = 800
			d.Lifetime.AllowedDays = append(d.Lifetime.AllowedDays, 800)
		}, []violation{{"lifetime.days", "lifetime_max"}, {"lifetime.allowedDays", "allowed_lifetimes_invalid"}}},
		{"duplicate Expiry warning offsets", func(d *api.OrganizationDefaults) {
			d.UnmanagedExpiryWarningOffsets.Days = []int{30, 30}
		}, []violation{{"unmanagedExpiryWarningOffsets.days", "unmanaged_offset_duplicate"}}},
		{"allowed Lifetimes without the default", func(d *api.OrganizationDefaults) {
			d.Lifetime.AllowedDays = []api.LifetimeDays{90}
		}, []violation{{"lifetime.allowedDays", "allowed_lifetimes_exclude_default"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := builtinDefaults()
			tc.change(&d)
			res := h.setDefaults(avery, "contoso", d)
			wantStatus(t, res, http.StatusUnprocessableEntity)
			body := decode[api.ValidationError](t, res)
			if body.Code != "invalid_organization_defaults" {
				t.Errorf("code = %q", body.Code)
			}
			var got []violation
			for _, v := range body.Violations {
				if v.Message == "" {
					t.Errorf("%s %s has no message", v.Field, v.Rule)
				}
				got = append(got, violation{v.Field, string(v.Rule)})
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("violations = %v, want %v", got, tc.want)
			}
		})
	}
	if got := h.defaults(avery, "contoso"); !sameDefaults(got, builtinDefaults()) {
		t.Errorf("refused defaults were saved: %+v", got)
	}
	if got := h.auditActions(org.Id); !slices.Equal(got, []string{"organization.created"}) {
		t.Errorf("refused defaults were audited: %v", got)
	}
}

// TestLockedDefaultsCantBeOverridden proves that a default an Organization
// admin Locks through the API refuses a Rotation binding's override, even
// for a Locked Lifetime that allows every Lifetime, and that only
// Organization admins can unlock it.
func TestLockedDefaultsCantBeOverridden(t *testing.T) {
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	blake := h.join(avery, "contoso", "member")

	d := builtinDefaults()
	d.Lifetime.Locked = true
	d.RotationThreshold.Locked = true
	wantStatus(t, h.setDefaults(avery, "contoso", d), http.StatusOK)

	// A member sees the locks, but can't unlock them.
	if got := h.defaults(blake, "contoso"); !got.Lifetime.Locked || !got.RotationThreshold.Locked {
		t.Errorf("a member reads %+v, want the Lifetime and rotation threshold Locked", got)
	}
	wantStatus(t, h.setDefaults(blake, "contoso", builtinDefaults()), http.StatusForbidden)

	// What Rotation bindings resolve against: the defaults as saved.
	svc := tenancy.New(h.pool, nil, slog.New(slog.DiscardHandler))
	m, err := svc.Membership(t.Context(), avery.accountID, "contoso")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := svc.Defaults(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		o    rotationpolicy.Overrides
		rule rotationpolicy.Rule
	}{
		{"Locked rotation threshold", rotationpolicy.Overrides{RotationThresholdDays: ptr(60)}, rotationpolicy.RuleLocked},
		{"Locked Lifetime, to a longer one", rotationpolicy.Overrides{LifetimeDays: ptr(730)}, rotationpolicy.RuleLocked},
		{"Locked Lifetime, to a shorter one", rotationpolicy.Overrides{LifetimeDays: ptr(90)}, rotationpolicy.RuleLocked},
	} {
		_, err := rotationpolicy.Resolve(saved, tc.o, rotationpolicy.TenantPolicy{})
		var v rotationpolicy.Violations
		if !errors.As(err, &v) || len(v) != 1 || v[0].Rule != tc.rule {
			t.Errorf("%s: Resolve = %v, want one %s violation", tc.name, err, tc.rule)
		}
	}
	if e, err := rotationpolicy.Resolve(saved, rotationpolicy.Overrides{LifetimeDays: ptr(180), HeadsUpOffsetDays: ptr(50)}, rotationpolicy.TenantPolicy{}); err != nil || e.LifetimeDays != 180 || e.HeadsUpOffsetDays != 50 {
		t.Errorf("the Locked Lifetime itself and an unlocked offset: Resolve = %+v, %v", e, err)
	}
}

func ptr[T any](v T) *T { return &v }
