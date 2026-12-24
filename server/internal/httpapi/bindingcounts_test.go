package httpapi_test

import (
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// The counts of Rotation bindings on each app registration of the master
// list.

// listed is the app registration as the master list has it to b.
func (o *bindingsOrg) listed(b *browser, id uuid.UUID) api.AppRegistration {
	o.h.t.Helper()
	for _, a := range o.h.appRegistrations(b, "contoso", "") {
		if a.Id == id {
			return a
		}
	}
	o.h.t.Fatalf("the master list has no app registration %s", id)
	return api.AppRegistration{}
}

// What a lease on a binding holds: a rotation's has an attempt, a cleanup's
// doesn't, and one that's older than any lease lasts is over.
const (
	rotationLease = `rotation_lease = gen_random_uuid(), rotation_started_at = now(),
		rotation_attempt_name = 'Lookout: x', rotation_attempt_end = now() + interval '180 days'`
	cleanupLease = `rotation_lease = gen_random_uuid(), rotation_started_at = now()`
	staleLease   = `rotation_lease = gen_random_uuid(), rotation_started_at = now() - interval '1 day',
		rotation_attempt_name = 'Lookout: x', rotation_attempt_end = now() + interval '180 days'`
)

// TestMasterListBindingCounts: each app registration on the master list
// counts its Rotation bindings, those that need attention (Broken, failing or
// paused) and those rotating now, as its page has them.
func TestMasterListBindingCounts(t *testing.T) {
	parallel(t)
	sc := newSummaryScene(t)
	o, h := sc.bindingsOrg, sc.h

	for _, tc := range []struct {
		name, set string
		want      api.AppRegistrationBindingCounts
	}{
		{"active", ``, api.AppRegistrationBindingCounts{Total: 1}},
		{"failing", `failing_since = now()`, api.AppRegistrationBindingCounts{Total: 1, NeedingAttention: 1}},
		{"Broken", `broken_at = now()`, api.AppRegistrationBindingCounts{Total: 1, NeedingAttention: 1}},
		{"paused", `paused_at = now()`, api.AppRegistrationBindingCounts{Total: 1, NeedingAttention: 1}},
		{"Broken, failing and paused at once", `broken_at = now(), failing_since = now(), paused_at = now()`,
			api.AppRegistrationBindingCounts{Total: 1, NeedingAttention: 1}},
		{"rotating", rotationLease, api.AppRegistrationBindingCounts{Total: 1, Rotating: 1}},
		{"failing, and rotating again", `failing_since = now(), ` + rotationLease,
			api.AppRegistrationBindingCounts{Total: 1, NeedingAttention: 1, Rotating: 1}},
		// A rotation that was asked for but hasn't started isn't in progress.
		{"queued", `rotation_requested_at = now()`, api.AppRegistrationBindingCounts{Total: 1}},
		// Nor is a cleanup, or a rotation whose lease has run out.
		{"cleaning up", cleanupLease, api.AppRegistrationBindingCounts{Total: 1}},
		{"interrupted", staleLease, api.AppRegistrationBindingCounts{Total: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.exec(`UPDATE rotation_bindings SET failing_since = NULL, broken_at = NULL, paused_at = NULL, rotation_requested_at = NULL,
				rotation_lease = NULL, rotation_started_at = NULL, rotation_attempt_name = NULL, rotation_attempt_end = NULL
				WHERE id = $1`, sc.binding.Id)
			if tc.set != "" {
				h.exec(`UPDATE rotation_bindings SET `+tc.set+` WHERE id = $1`, sc.binding.Id)
			}
			if got := o.listed(o.blake, o.hr.Id).RotationBindings; got != tc.want {
				t.Errorf("the master list counts %+v, want %+v", got, tc.want)
			}
			d := o.detail(o.hr.Id)
			if got := d.AppRegistration.RotationBindings; got != tc.want {
				t.Errorf("the app registration's page counts %+v, want %+v", got, tc.want)
			}
			// What the counts count is what the page shows.
			if got := (d.Bindings[0].Rotation != nil); got != (tc.want.Rotating == 1) {
				t.Errorf("the binding's rotation in progress: %t", got)
			}
			if got := d.Bindings[0].State != api.Active; got != (tc.want.NeedingAttention == 1) {
				t.Errorf("the binding is %s", d.Bindings[0].State)
			}
		})
	}
}

// TestMasterListBindingCountsAddUp: the counts of several are the app
// registration's own, zero for one with none, whether or not a Team claims
// it, and together what the Overview's card counts, for the Organization and
// for a Team.
func TestMasterListBindingCountsAddUp(t *testing.T) {
	parallel(t)
	sc := newSummaryScene(t)
	o, h := sc.bindingsOrg, sc.h
	sc.addBinding(o.hr.Id, "hr-portal-legacy", "broken_at")
	sc.addBinding(o.hr.Id, "hr-portal-batch", "failing_since")
	sc.addActiveBinding(o.hr.Id, "hr-portal-reports")
	h.exec(`UPDATE rotation_bindings SET `+rotationLease+` WHERE id = $1`, sc.binding.Id)
	sc.addBinding(o.payroll.Id, "payroll-api", "paused_at")

	want := map[uuid.UUID]api.AppRegistrationBindingCounts{
		o.hr.Id:      {Total: 4, NeedingAttention: 2, Rotating: 1},
		o.payroll.Id: {Total: 1, NeedingAttention: 1},
		// Payments claims Build Pipeline, and no Team Data Export; a
		// connection's app registration never has one.
		o.build.Id: {}, o.export.Id: {}, o.conn.Id: {},
	}
	for _, scope := range []struct {
		name, query string
		// attention are the app registrations with any that need attention.
		attention []uuid.UUID
	}{
		{"the Organization", "", []uuid.UUID{o.hr.Id, o.payroll.Id}},
		{"Payments", "teamId=" + o.payments.Id.String(), []uuid.UUID{o.hr.Id}},
	} {
		var sum api.AppRegistrationBindingCounts
		var attention []uuid.UUID
		for _, a := range h.appRegistrations(o.dana, "contoso", scope.query) {
			got := a.RotationBindings
			if w, ok := want[a.Id]; ok && got != w {
				t.Errorf("%s: %s counts %+v, want %+v", scope.name, a.DisplayName, got, w)
			}
			sum.Total += got.Total
			sum.NeedingAttention += got.NeedingAttention
			if got.NeedingAttention > 0 {
				attention = append(attention, a.Id)
			}
		}
		if s := sc.summary(o.dana, scope.query).RotationBindings; sum.Total != s.Total || sum.NeedingAttention != s.Broken+s.Failing+s.Paused {
			t.Errorf("%s: the list counts %+v, the summary %+v", scope.name, sum, s)
		}
		// Those the filter keeps, in the list's order.
		var kept []uuid.UUID
		for _, a := range h.appRegistrations(o.dana, "contoso", scope.query+"&bindingState=attention") {
			kept = append(kept, a.Id)
		}
		if !slices.Equal(attention, scope.attention) || !slices.Equal(kept, scope.attention) {
			t.Errorf("%s: %v count some needing attention, and the filter keeps %v, want %v", scope.name, attention, kept, scope.attention)
		}
	}
}

// TestMasterListBindingCountsDeletedInEntra: an app registration deleted in
// Entra, whose bindings the sync pauses, still counts them, all needing
// attention.
func TestMasterListBindingCountsDeletedInEntra(t *testing.T) {
	parallel(t)
	sc := newSummaryScene(t)
	o, h := sc.bindingsOrg, sc.h
	sc.addActiveBinding(o.hr.Id, "hr-portal-reports")
	if got, want := o.listed(o.blake, o.hr.Id).RotationBindings, (api.AppRegistrationBindingCounts{Total: 2}); got != want {
		t.Fatalf("before it's deleted: %+v, want %+v", got, want)
	}
	h.graph.RemoveApplication(o.contoso, o.hr.ObjectId)
	h.sync(o.contoso)
	a := o.listed(o.blake, o.hr.Id)
	if want := (api.AppRegistrationBindingCounts{Total: 2, NeedingAttention: 2}); a.DeletedInEntraAt == nil || a.RotationBindings != want {
		t.Errorf("deleted in Entra at %v: %+v, want %+v", a.DeletedInEntraAt, a.RotationBindings, want)
	}
	if got := o.detail(o.hr.Id).AppRegistration.RotationBindings; got != a.RotationBindings {
		t.Errorf("the page counts %+v, the list %+v", got, a.RotationBindings)
	}
	if s := sc.summary(o.blake, "").RotationBindings; s.Paused != 2 {
		t.Errorf("the summary counts %+v, want 2 paused", s)
	}
}

// TestMasterListBindingCountsRoles: any Organization member sees the counts,
// as any may see the bindings on the app registration's page, whatever the
// Team that claims it; nobody else sees either.
func TestMasterListBindingCountsRoles(t *testing.T) {
	parallel(t)
	sc := newSummaryScene(t)
	o, h := sc.bindingsOrg, sc.h
	sc.addBinding(o.hr.Id, "hr-portal-legacy", "broken_at")
	want := api.AppRegistrationBindingCounts{Total: 2, NeedingAttention: 1}

	// Avery is an Organization admin, Blake a Team owner of Payments, which
	// claims HR Portal, and Dana on another Team.
	for name, b := range map[string]*browser{"an Organization admin": o.avery, "a Team owner": o.blake, "a member on another Team": o.dana} {
		if got := o.listed(b, o.hr.Id).RotationBindings; got != want {
			t.Errorf("%s: the master list counts %+v, want %+v", name, got, want)
		}
		if got := h.appRegistration(b, "contoso", o.hr.Id); len(got.Bindings) != want.Total || got.AppRegistration.RotationBindings != want {
			t.Errorf("%s: the page has %d bindings and counts %+v, want %+v", name, len(got.Bindings), got.AppRegistration.RotationBindings, want)
		}
	}
	// Mallory, no longer a member, sees neither.
	mallory := h.join(o.avery, "contoso", "spoofer")
	if got := o.listed(mallory, o.hr.Id).RotationBindings; got != want {
		t.Errorf("a member of no Team: the master list counts %+v, want %+v", got, want)
	}
	wantStatus(t, h.call(o.avery, http.MethodDelete, "/api/v1/orgs/contoso/members/"+mallory.accountID.String(), nil), http.StatusNoContent)
	for _, path := range []string{"/api/v1/orgs/contoso/app-registrations", appPath(o.hr.Id)} {
		wantStatus(t, h.get(mallory.Client, path), http.StatusNotFound)
	}
}

// TestBindingCountsStayInTheOrganization: an Organization counts only its own
// Rotation bindings, even of another's app registrations by ID.
func TestBindingCountsStayInTheOrganization(t *testing.T) {
	parallel(t)
	sc := newSummaryScene(t)
	o, h := sc.bindingsOrg, sc.h
	sc.addBinding(o.hr.Id, "hr-portal-legacy", "broken_at")
	org := h.createOrg(o.avery, "Northwind", "northwind")
	tenant := h.registerFakeTenant(o.avery, "northwind", azure.FakeTenants[2], "Tailspin Toys")
	h.sync(tenant.TenantId)
	theirs := h.appRegistrations(o.avery, "northwind", "")
	if len(theirs) == 0 {
		t.Fatal("Northwind has no app registrations")
	}
	h.exec(`INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name, paused_at,
			lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		VALUES ($1, $2, 'https://northwind.vault.azure.net/', 'theirs', now(), 180, 40, 30, 15, 0)`, org.Id, theirs[0].Id)

	ids := []uuid.UUID{o.hr.Id, o.build.Id, theirs[0].Id}
	for slug, want := range map[string]map[uuid.UUID][3]int{
		"contoso":   {o.hr.Id: {2, 1, 0}},
		"northwind": {theirs[0].Id: {1, 1, 0}},
	} {
		counts, err := h.bindings.CountsWith(t.Context(), h.membership(slug, o.avery), func(dbq.DBTX) ([]uuid.UUID, error) { return ids, nil })
		if err != nil {
			t.Fatal(err)
		}
		got := map[uuid.UUID][3]int{}
		for id, c := range counts {
			got[id] = [3]int{c.Total, c.NeedingAttention, c.Rotating}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s counts %v, want %v", slug, got, want)
		}
	}
	for _, a := range h.appRegistrations(o.avery, "northwind", "") {
		want := api.AppRegistrationBindingCounts{}
		if a.Id == theirs[0].Id {
			want = api.AppRegistrationBindingCounts{Total: 1, NeedingAttention: 1}
		}
		if a.RotationBindings != want {
			t.Errorf("Northwind's %s counts %+v, want %+v", a.DisplayName, a.RotationBindings, want)
		}
	}
}
