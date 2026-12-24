package httpapi_test

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// auditFixture is an Organization whose audit log has entries for Teams,
// an Entra tenant, a claim, a Rotation binding and its first rotation, by
// its Organization admin and by the system.
type auditFixture struct {
	h                   *harness
	avery, blake        *browser
	payments, billing   uuid.UUID
	tenantID, appID     uuid.UUID
	beforeAll, afterAll time.Time
	appName             string
}

func newAuditFixture(t *testing.T) *auditFixture {
	h := newHarness(t, harnessOptions{})
	f := &auditFixture{h: h, appName: "Contoso Payroll API"}
	f.beforeAll = time.Now().Add(-time.Second)
	f.avery = h.signedIn("operator")
	h.createOrg(f.avery, "Contoso", "contoso")
	f.blake = h.join(f.avery, "contoso", "member")
	f.payments = h.createTeam(f.avery, "contoso", "Payments").Id
	f.billing = h.createTeam(f.avery, "contoso", "Billing").Id
	seed := azure.FakeTenants[0]
	f.tenantID = seed.TenantID
	h.registerFakeTenant(f.avery, "contoso", seed, "Contoso")
	h.sync(f.tenantID)
	app := findApp(h.appRegistrations(f.avery, "contoso", ""), f.appName)
	if app == nil || len(app.ClientSecrets) == 0 {
		t.Fatalf("the Entra tenant didn't sync %q with its client secrets", f.appName)
	}
	f.appID = app.Id
	base := "/api/v1/orgs/contoso/app-registrations/" + app.Id.String()
	wantStatus(t, h.call(f.avery, http.MethodPost, base+"/claim", api.ClaimAppRegistrationRequest{TeamId: f.payments}), http.StatusOK)
	h.allowUnregisteredVaults(f.avery, "contoso")
	res := h.call(f.avery, http.MethodPost, base+"/bindings", api.CreateRotationBindingRequest{
		ClientSecretId: new(app.ClientSecrets[0].Id), VaultUri: new("https://contoso-audit.vault.azure.net/"), KeyVaultSecretName: "payroll-api",
		Schedule: builtinSchedule(),
	})
	wantStatus(t, res, http.StatusCreated)
	for id, err := range h.rotateAll() {
		if err != nil {
			t.Fatalf("rotate binding %s: %v", id, err)
		}
	}
	// Blake joins the Team, edits the app registration's Note and
	// subscribes himself to it.
	wantStatus(t, h.addTeamMember(f.avery, "contoso", f.payments, f.blake.accountID, api.TeamRoleMember), http.StatusCreated)
	wantStatus(t, h.setNote(f.blake, "contoso", app.Id, nil, "Owned by payroll.", 0), http.StatusOK)
	wantStatus(t, h.call(f.blake, http.MethodPost, "/api/v1/orgs/contoso/subscriptions", api.SubscriptionRequest{
		EventKinds: []api.SubscriptionEventKind{api.SubscriptionEventKind(notify.KindExpired)},
		Rule:       api.SubscriptionRule{AppRegistrationIds: &[]uuid.UUID{app.Id}},
	}), http.StatusCreated)
	f.afterAll = time.Now().Add(time.Second)
	return f
}

// list reads every page of the audit log that query keeps, limit entries a
// page.
func (f *auditFixture) list(t *testing.T, query url.Values, limit int) []api.AuditEntry {
	t.Helper()
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("limit", strconv.Itoa(limit))
	var all []api.AuditEntry
	for pages := 0; ; pages++ {
		if pages > 100 {
			t.Fatal("pagination doesn't end")
		}
		page := decode[api.AuditPage](t, f.h.get(f.avery.Client, "/api/v1/orgs/contoso/audit?"+q.Encode()))
		all = append(all, page.Entries...)
		if page.NextCursor == nil {
			return all
		}
		q.Set("cursor", *page.NextCursor)
	}
}

func actionsOf(entries []api.AuditEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Action
	}
	return out
}

func TestAuditLogFilters(t *testing.T) {
	parallel(t)
	f := newAuditFixture(t)
	all := f.list(t, nil, audit.MaxPageSize)
	if len(all) < 8 {
		t.Fatalf("the fixture wrote %d audit entries: %v", len(all), actionsOf(all))
	}
	system, averyID := "system", f.avery.accountID.String()
	for _, tc := range []struct {
		name  string
		query url.Values
		// keep is which of all the filter must return, in order.
		keep func(api.AuditEntry) bool
		// want are actions that must be among them.
		want []string
	}{
		{"Team", url.Values{"teamId": {f.payments.String()}},
			func(e api.AuditEntry) bool { return e.TeamId != nil && *e.TeamId == f.payments },
			[]string{"team.created", "app_registration.claimed", "rotation_binding.created", "rotation_binding.rotated", "team.member_added", "note.edited"}},
		{"app registration", url.Values{"appRegistrationId": {f.appID.String()}},
			func(e api.AuditEntry) bool { return e.AppRegistrationId != nil && *e.AppRegistrationId == f.appID },
			[]string{"app_registration.claimed", "rotation_binding.created", "rotation_binding.rotated"}},
		{"Entra tenant", url.Values{"entraTenantId": {f.tenantID.String()}},
			func(e api.AuditEntry) bool { return e.EntraTenantId != nil && *e.EntraTenantId == f.tenantID },
			[]string{"entra_tenant.registered", "app_registration.claimed", "rotation_binding.rotated"}},
		{"the system", url.Values{"actor": {system}},
			func(e api.AuditEntry) bool { return e.Actor.Type == api.AuditActorTypeSystem },
			[]string{"rotation_binding.rotated"}},
		{"an Account", url.Values{"actor": {averyID}},
			func(e api.AuditEntry) bool { return e.Actor.Account != nil && e.Actor.Account.Id == f.avery.accountID },
			[]string{"organization.created", "team.created", "rotation_binding.created"}},
		{"action", url.Values{"action": {"team.created"}},
			func(e api.AuditEntry) bool { return e.Action == "team.created" },
			[]string{"team.created"}},
		{"action group", url.Values{"group": {"claims"}},
			func(e api.AuditEntry) bool { return audit.GroupOf(audit.Action(e.Action)) == audit.GroupClaims },
			[]string{"app_registration.claimed"}},
		{"date range around everything", url.Values{"from": {f.beforeAll.Format(time.RFC3339Nano)}, "to": {f.afterAll.Format(time.RFC3339Nano)}},
			func(api.AuditEntry) bool { return true }, nil},
		{"date range after everything", url.Values{"from": {f.afterAll.Format(time.RFC3339Nano)}},
			func(api.AuditEntry) bool { return false }, nil},
		{"date range before everything", url.Values{"to": {f.beforeAll.Format(time.RFC3339Nano)}},
			func(api.AuditEntry) bool { return false }, nil},
		{"combined", url.Values{"group": {"rotation"}, "teamId": {f.payments.String()}, "actor": {system}},
			func(e api.AuditEntry) bool {
				return audit.GroupOf(audit.Action(e.Action)) == audit.GroupRotation && e.TeamId != nil && *e.TeamId == f.payments &&
					e.Actor.Type == api.AuditActorTypeSystem
			},
			[]string{"rotation_binding.rotated"}},
		{"action outside its group", url.Values{"group": {"rotation"}, "action": {"team.created"}},
			func(api.AuditEntry) bool { return false }, nil},
		{"another Team", url.Values{"teamId": {f.billing.String()}, "group": {"claims"}},
			func(api.AuditEntry) bool { return false }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var want []api.AuditEntry
			for _, e := range all {
				if tc.keep(e) {
					want = append(want, e)
				}
			}
			// One entry a page, so the cursor is used under the filter at
			// every step.
			for _, limit := range []int{audit.MaxPageSize, 1} {
				got := f.list(t, tc.query, limit)
				if !slices.Equal(idsOf(got), idsOf(want)) {
					t.Errorf("limit %d: got %v, want %v", limit, actionsOf(got), actionsOf(want))
				}
			}
			for _, a := range tc.want {
				if !slices.Contains(actionsOf(want), a) {
					t.Errorf("no %s among %v", a, actionsOf(want))
				}
			}
		})
	}
}

func idsOf(entries []api.AuditEntry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Id
	}
	return out
}

// Every entry names the related objects its details name, so the filters
// and the backfill (migration 00024), which reads details, agree.
func TestAuditEntriesNameTheirRelatedObjects(t *testing.T) {
	parallel(t)
	f := newAuditFixture(t)
	for _, e := range f.list(t, nil, audit.MaxPageSize) {
		for _, c := range []struct {
			key, target string
			got         *uuid.UUID
		}{
			{"appRegistrationId", "app_registration", e.AppRegistrationId},
			{"teamId", "team", e.TeamId},
			{"entraTenantId", "entra_tenant", e.EntraTenantId},
		} {
			want, _ := e.Details[c.key].(string)
			if e.Target.Type == c.target {
				want = e.Target.Id
			}
			if want != "" && (c.got == nil || c.got.String() != want) {
				t.Errorf("%s %s: %s is %v, want %s", e.Id, e.Action, c.key, c.got, want)
			}
		}
		required := audit.Requires(audit.Action(e.Action))
		for _, r := range []struct {
			rel audit.Relation
			got *uuid.UUID
		}{{audit.RelAppRegistration, e.AppRegistrationId}, {audit.RelTeam, e.TeamId}, {audit.RelEntraTenant, e.EntraTenantId}} {
			if required&r.rel != 0 && r.got == nil {
				t.Errorf("%s %s leaves out a related object it requires", e.Id, e.Action)
			}
		}
	}
}

func TestAuditLogFilterErrors(t *testing.T) {
	parallel(t)
	f := newAuditFixture(t)
	from := f.afterAll.Format(time.RFC3339Nano)
	for _, q := range []string{
		"group=nonsense",
		"action=nothing.happened",
		"from=" + url.QueryEscape(from) + "&to=" + url.QueryEscape(f.beforeAll.Format(time.RFC3339Nano)),
		"from=" + url.QueryEscape(from) + "&to=" + url.QueryEscape(from),
	} {
		wantError(t, f.h.get(f.avery.Client, "/api/v1/orgs/contoso/audit?"+q), http.StatusBadRequest, "bad_request")
	}
	h2 := newHarness(t, harnessOptions{invalidRequests: true, pool: f.h.pool})
	b := h2.signedIn("operator")
	for _, q := range []string{"actor=nobody", "teamId=not-a-uuid", "from=yesterday"} {
		wantStatus(t, h2.get(b.Client, "/api/v1/orgs/contoso/audit?"+q), http.StatusBadRequest)
	}

	// The audit log stays with Organization admins, filters or not.
	wantStatus(t, f.h.get(f.blake.Client, "/api/v1/orgs/contoso/audit?teamId="+f.payments.String()), http.StatusForbidden)
}

func TestAuditActions(t *testing.T) {
	parallel(t)
	f := newAuditFixture(t)
	// Any member may list them, for the filter.
	for _, b := range []*browser{f.avery, f.blake} {
		got := decode[api.AuditActions](t, f.h.get(b.Client, "/api/v1/orgs/contoso/audit/actions"))
		want := audit.Groups(false)
		if len(got.Groups) != len(want) {
			t.Fatalf("%d groups, want %d", len(got.Groups), len(want))
		}
		for i, g := range want {
			actions := make([]string, len(g.Actions))
			for j, a := range g.Actions {
				actions[j] = string(a)
			}
			if got.Groups[i].Group != string(g.Group) || !slices.Equal(got.Groups[i].Actions, actions) {
				t.Errorf("group %d = %+v, want %s %v", i, got.Groups[i], g.Group, actions)
			}
		}
		for _, g := range got.Groups {
			if g.Group == string(audit.GroupPlatformOperators) {
				t.Errorf("lists %s, which no Organization's audit log holds", g.Group)
			}
		}
	}
}
