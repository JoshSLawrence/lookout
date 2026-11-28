package httpapi_test

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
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
		SyncIntervalSeconds:           60,
		ListSyncIntervalSeconds:       300,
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
	parallel(t)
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
	want.SyncIntervalSeconds = 120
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
	parallel(t)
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
	parallel(t)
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
		_, err := rotationpolicy.Resolve(saved.Defaults, tc.o, rotationpolicy.TenantPolicy{})
		var v rotationpolicy.Violations
		if !errors.As(err, &v) || len(v) != 1 || v[0].Rule != tc.rule {
			t.Errorf("%s: Resolve = %v, want one %s violation", tc.name, err, tc.rule)
		}
	}
	if e, err := rotationpolicy.Resolve(saved.Defaults, rotationpolicy.Overrides{LifetimeDays: ptr(180), HeadsUpOffsetDays: ptr(50)}, rotationpolicy.TenantPolicy{}); err != nil || e.LifetimeDays != 180 || e.HeadsUpOffsetDays != 50 {
		t.Errorf("the Locked Lifetime itself and an unlocked offset: Resolve = %+v, %v", e, err)
	}
}

// TestSyncInterval covers the sync interval: its bounds, who can change
// it, its audit entry, and that the worker's schedule follows it.
func TestSyncInterval(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	if got := h.defaults(avery, "contoso").SyncIntervalSeconds; got != 60 {
		t.Fatalf("a new Organization's sync interval = %d, want 60", got)
	}

	// 30 seconds is the platform minimum and an hour the maximum. The spec
	// forbids anything else, but the API mustn't rely on that.
	for _, seconds := range []int{-1, 0, 29, 3601, 86400} {
		d := builtinDefaults()
		d.SyncIntervalSeconds = seconds
		wantError(t, h.setDefaults(avery, "contoso", d), http.StatusBadRequest, "invalid_sync_interval")
	}
	if got := h.auditActions(org.Id); !slices.Equal(got, []string{"organization.created"}) {
		t.Fatalf("refused sync intervals were audited: %v", got)
	}
	// The database refuses them too.
	for _, seconds := range []int{29, 3601} {
		if _, err := h.pool.Exec(t.Context(), `UPDATE organizations SET sync_interval_seconds = $2 WHERE id = $1`, org.Id, seconds); err == nil {
			t.Errorf("the database accepted a %d-second sync interval", seconds)
		}
	}
	for _, seconds := range []int{30, 3600} {
		d := builtinDefaults()
		d.SyncIntervalSeconds = seconds
		wantStatus(t, h.setDefaults(avery, "contoso", d), http.StatusOK)
		if got := h.defaults(avery, "contoso").SyncIntervalSeconds; got != seconds {
			t.Errorf("sync interval = %d after saving %d", got, seconds)
		}
	}

	// Each change is audited with the old and new interval, and the
	// rotation defaults it left alone stay unsaved.
	if got := h.syncIntervalChanges(org.Id); !slices.Equal(got, [][2]int{{60, 30}, {30, 3600}}) {
		t.Errorf("audited sync interval changes = %v, want 60 to 30 to 3600", got)
	}
	var saved bool
	if err := h.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM organization_defaults WHERE organization_id = $1)`, org.Id).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if saved {
		t.Error("changing only the sync interval saved the rotation defaults too")
	}

	// A member reads the interval but can't change it.
	blake := h.join(avery, "contoso", "member")
	if got := h.defaults(blake, "contoso").SyncIntervalSeconds; got != 3600 {
		t.Errorf("a member reads a sync interval of %d, want 3600", got)
	}
	d := builtinDefaults()
	d.SyncIntervalSeconds = 45
	wantError(t, h.setDefaults(blake, "contoso", d), http.StatusForbidden, "organization_admin_required")
	if got := h.defaults(avery, "contoso").SyncIntervalSeconds; got != 3600 {
		t.Errorf("a member changed the sync interval to %d", got)
	}

	// The worker's schedule follows the interval saved through the API.
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.sync(contosoSeed.TenantID)
	h.exec(`UPDATE entra_tenants SET last_sync_finished_at = now() - interval '45 seconds'`)
	due := func() []uuid.UUID {
		ids, err := h.syncer.DueTenants(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if got := due(); len(got) != 0 {
		t.Errorf("due 45s after a sync with an hour's interval = %v", got)
	}
	d.SyncIntervalSeconds = 30
	d.Lifetime.AllowedDays = []api.LifetimeDays{90, 180, 365} // Contoso's policy allows 365 days.
	wantStatus(t, h.setDefaults(avery, "contoso", d), http.StatusOK)
	if got := due(); !slices.Equal(got, []uuid.UUID{contosoSeed.TenantID}) {
		t.Errorf("due 45s after a sync with a 30s interval = %v", got)
	}
}

// syncIntervalChanges are the old and new sync interval of each audited
// change to the Organization defaults, oldest first.
func (h *harness) syncIntervalChanges(orgID uuid.UUID) [][2]int {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT details FROM audit_entries
		WHERE organization_id = $1 AND action = 'organization_defaults.changed' ORDER BY id`, orgID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out [][2]int
	for rows.Next() {
		var details struct{ From, To api.OrganizationDefaults }
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			h.t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &details); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, [2]int{details.From.SyncIntervalSeconds, details.To.SyncIntervalSeconds})
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// TestOrganizationDefaultsMeetEntraTenantPolicies proves that PUT
// /defaults checks a changed Lifetime, and its allowed Lifetimes while it
// isn't Locked, against the passwordLifetime policy of each of the
// Organization's Entra tenants that Lookout knows, naming the Entra
// tenant, and against no other Organization's; and that a saved Lifetime
// a policy has since tightened below blocks no other change.
func TestOrganizationDefaultsMeetEntraTenantPolicies(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")

	// Contoso's policy limits client secrets to 365 days. Lookout can't
	// read Fabrikam's, and Tailspin Toys sets none, for now.
	tailspinSeed := azure.FakeTenants[2]
	for _, reg := range []struct {
		seed azure.FakeTenantSeed
		name string
	}{{contosoSeed, "Contoso production"}, {fabrikamSeed, "Fabrikam"}, {tailspinSeed, "Tailspin Toys"}} {
		h.registerFakeTenant(avery, "contoso", reg.seed, reg.name)
		h.sync(reg.seed.TenantID)
	}
	for id, want := range map[uuid.UUID]string{contosoSeed.TenantID: "set", fabrikamSeed.TenantID: "unreadable", tailspinSeed.TenantID: "not_set"} {
		if got := h.entraTenant(avery, "contoso", id).PasswordLifetime.Status; string(got) != want {
			t.Fatalf("Entra tenant %s's passwordLifetime status = %s, want %s", id, got, want)
		}
	}

	type violation struct{ field, rule, tenant string }
	check := func(d api.OrganizationDefaults, want ...violation) {
		t.Helper()
		res := h.setDefaults(avery, "contoso", d)
		if len(want) == 0 {
			wantStatus(t, res, http.StatusOK)
			return
		}
		wantStatus(t, res, http.StatusUnprocessableEntity)
		body := decode[api.ValidationError](t, res)
		if body.Code != "invalid_organization_defaults" || len(body.Violations) != len(want) {
			t.Fatalf("%s: violations = %+v, want %v", body.Code, body.Violations, want)
		}
		for i, v := range body.Violations {
			w := want[i]
			if v.Field != w.field || string(v.Rule) != w.rule || !strings.Contains(v.Message, `Entra tenant "`+w.tenant+`"`) {
				t.Errorf("violation %d = %s %s %q, want %s %s naming %s", i, v.Field, v.Rule, v.Message, w.field, w.rule, w.tenant)
			}
			if !strings.Contains(v.Message, "ask an Entra admin to relax the policy") {
				t.Errorf("violation %d doesn't say what to do: %q", i, v.Message)
			}
		}
	}

	// The saved built-in defaults allow 545 and 730 days, over Contoso's
	// policy. That doesn't block saving anything but the Lifetime: here,
	// the sync interval.
	d := builtinDefaults()
	d.SyncIntervalSeconds = 90
	check(d)
	// Changing the Lifetime does, until it meets the policy.
	d.Lifetime.AllowedDays = []api.LifetimeDays{90, 180, 365, 545}
	check(d, violation{"lifetime.allowedDays", "allowed_lifetimes_policy_cap", "Contoso production"})
	d.Lifetime.AllowedDays = []api.LifetimeDays{90, 180, 365}
	check(d)
	// A Locked Lifetime ignores the allowed Lifetimes, but must meet the
	// policy itself.
	d.Lifetime = api.LifetimeDefault{Days: 365, Locked: true, AllowedDays: []api.LifetimeDays{90, 180, 365, 545, 730}}
	check(d)
	d.Lifetime.Days = 545
	check(d, violation{"lifetime.days", "lifetime_policy_cap", "Contoso production"})

	// Tailspin Toys sets a 90-day policy, below the saved 365 days.
	h.exec(`UPDATE entra_tenants SET password_lifetime_status = 'set', password_max_lifetime = 'P90D', password_lifetime_days = 90
		WHERE tenant_id = $1`, tailspinSeed.TenantID)
	saved := d
	saved.Lifetime.Days = 365
	audited := len(h.syncIntervalChanges(org.Id))
	// Saving the same defaults again still works and records nothing.
	check(saved)
	if got := len(h.syncIntervalChanges(org.Id)); got != audited {
		t.Errorf("saving unchanged defaults audited %d changes", got-audited)
	}
	// So does changing something other than the Lifetime.
	saved.RotationThreshold.Days = 35
	check(saved)
	// But a new Lifetime must meet every policy, and the fix suggested
	// meets the strictest of them.
	d = saved
	d.Lifetime = api.LifetimeDefault{Days: 545, AllowedDays: []api.LifetimeDays{90, 180, 365, 545}}
	check(d,
		violation{"lifetime.days", "lifetime_policy_cap", "Contoso production"},
		violation{"lifetime.days", "lifetime_policy_cap", "Tailspin Toys"},
		violation{"lifetime.allowedDays", "allowed_lifetimes_policy_cap", "Contoso production"},
		violation{"lifetime.allowedDays", "allowed_lifetimes_policy_cap", "Tailspin Toys"})
	body := strings.ToLower(string(h.setDefaults(avery, "contoso", d).Body))
	if strings.Count(body, "choose a lifetime of 90 days or less") != 4 || strings.Count(body, "allow only lifetimes of 90 days or less") != 4 ||
		strings.Contains(body, "365 days or less") {
		t.Errorf("the fixes don't all suggest Lifetimes within the strictest, 90-day policy: %s", body)
	}
	d.Lifetime = api.LifetimeDefault{Days: 90, AllowedDays: []api.LifetimeDays{90}}
	check(d)
	if got := h.defaults(avery, "contoso"); !sameDefaults(got, d) {
		t.Errorf("defaults = %+v, want %+v", got, d)
	}
	// The sync interval, the two narrowed Lifetimes, the rotation
	// threshold and the 90-day Lifetime.
	if got := h.syncIntervalChanges(org.Id); len(got) != 5 {
		t.Errorf("%d changes audited, want the 5 saved", len(got))
	}

	// Another Organization isn't held to Contoso's Entra tenants.
	h.createOrg(avery, "Fabrikam", "fabrikam")
	other := builtinDefaults()
	other.Lifetime.Days = 730
	wantStatus(t, h.setDefaults(avery, "fabrikam", other), http.StatusOK)
}
