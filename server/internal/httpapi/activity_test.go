package httpapi_test

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
)

// activityFixture is the audit fixture with two more people: Dana, an
// Organization admin on no Team, and Mallory, a member on Billing but not
// Payments, which claims the app registration.
type activityFixture struct {
	*auditFixture
	dana, mallory *browser
}

func newActivityFixture(t *testing.T) *activityFixture {
	f := &activityFixture{auditFixture: newAuditFixture(t)}
	h := f.h
	f.dana = h.join(f.avery, "contoso", "invitee")
	wantStatus(t, h.setRole(f.avery, "contoso", f.dana.accountID, api.RoleAdmin), http.StatusOK)
	f.mallory = h.join(f.avery, "contoso", "spoofer")
	wantStatus(t, h.addTeamMember(f.avery, "contoso", f.billing, f.mallory.accountID, api.TeamRoleMember), http.StatusCreated)
	return f
}

// activity reads every page of an Activity, as b, limit entries a page.
func (f *activityFixture) activity(t *testing.T, b *browser, path string, query url.Values, limit int) []api.AuditEntry {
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
		res := f.h.get(b.Client, path+"?"+q.Encode())
		wantStatus(t, res, http.StatusOK)
		page := decode[api.AuditPage](t, res)
		all = append(all, page.Entries...)
		if page.NextCursor == nil {
			return all
		}
		q.Set("cursor", *page.NextCursor)
	}
}

// orgAudit is the Organization audit log under query, as its admin reads it.
func (f *activityFixture) orgAudit(t *testing.T, query url.Values) []api.AuditEntry {
	t.Helper()
	return f.list(t, query, audit.MaxPageSize)
}

// with is query with more filters.
func with(query url.Values, kv ...string) url.Values {
	out := url.Values{}
	for k, v := range query {
		out[k] = slices.Clone(v)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out.Set(kv[i], kv[i+1])
	}
	return out
}

func TestTeamActivity(t *testing.T) {
	parallel(t)
	f := newActivityFixture(t)
	path := "/api/v1/orgs/contoso/teams/" + f.payments.String() + "/activity"
	team := url.Values{"teamId": {f.payments.String()}}
	all := f.orgAudit(t, team)
	for _, a := range []string{"team.created", "app_registration.claimed", "rotation_binding.rotated", "team.member_added", "note.edited"} {
		if !slices.Contains(actionsOf(all), a) {
			t.Fatalf("the fixture's Team has no %s: %v", a, actionsOf(all))
		}
	}

	// Its Team members and Organization admins, on the Team or not, read
	// the Team's entries, the same as the audit log filtered by the Team,
	// under the same filters, a page at a time.
	for _, tc := range []struct {
		name  string
		query url.Values
	}{
		{"no filter", nil},
		{"action group", url.Values{"group": {"claims"}}},
		{"action", url.Values{"action": {"team.member_added"}}},
		{"the system", url.Values{"actor": {"system"}}},
		{"an Account", url.Values{"actor": {f.avery.accountID.String()}}},
		{"app registration", url.Values{"appRegistrationId": {f.appID.String()}}},
		{"Entra tenant", url.Values{"entraTenantId": {f.tenantID.String()}}},
		{"combined", url.Values{"group": {"rotation"}, "actor": {"system"}, "appRegistrationId": {f.appID.String()}}},
		{"another Team's app registration", url.Values{"appRegistrationId": {uuid.NewString()}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := idsOf(f.orgAudit(t, with(team, flatten(tc.query)...)))
			for _, b := range []*browser{f.blake, f.avery, f.dana} {
				for _, limit := range []int{audit.MaxPageSize, 1} {
					if got := idsOf(f.activity(t, b, path, tc.query, limit)); !slices.Equal(got, want) {
						t.Errorf("limit %d: got %v, want %v", limit, got, want)
					}
				}
			}
		})
	}

	// Mallory, on another Team, can't read it, and the Team being visible
	// to her doesn't change that. Her own Team's she can.
	wantError(t, f.h.get(f.mallory.Client, path), http.StatusNotFound, "activity_not_found")
	wantError(t, f.h.get(f.mallory.Client, path+"?group=claims"), http.StatusNotFound, "activity_not_found")
	wantStatus(t, f.h.get(f.mallory.Client, "/api/v1/orgs/contoso/teams/"+f.billing.String()), http.StatusOK)
	billing := f.activity(t, f.mallory, "/api/v1/orgs/contoso/teams/"+f.billing.String()+"/activity", nil, audit.MaxPageSize)
	if want := idsOf(f.orgAudit(t, url.Values{"teamId": {f.billing.String()}})); !slices.Equal(idsOf(billing), want) {
		t.Errorf("Billing's Activity is %v, want %v", actionsOf(billing), want)
	}
	for _, e := range billing {
		if e.TeamId == nil || *e.TeamId != f.billing {
			t.Errorf("Billing's Activity has %s %s, related to Team %v", e.Id, e.Action, e.TeamId)
		}
	}

	// A Team that doesn't exist, and filters that can't be applied.
	wantError(t, f.h.get(f.dana.Client, "/api/v1/orgs/contoso/teams/"+uuid.NewString()+"/activity"), http.StatusNotFound, "team_not_found")
	wantError(t, f.h.get(f.blake.Client, path+"?group=nonsense"), http.StatusBadRequest, "bad_request")

	// Leaving the Team takes Blake's access with it.
	wantStatus(t, f.h.call(f.avery, http.MethodDelete, teamPath("contoso", f.payments)+"/members/"+f.blake.accountID.String(), nil), http.StatusNoContent)
	wantError(t, f.h.get(f.blake.Client, path), http.StatusNotFound, "activity_not_found")

	// The Organization's whole audit log stays with its Organization admins.
	wantStatus(t, f.h.get(f.mallory.Client, "/api/v1/orgs/contoso/audit"), http.StatusForbidden)
}

func TestAppRegistrationActivity(t *testing.T) {
	parallel(t)
	f := newActivityFixture(t)
	app := "/api/v1/orgs/contoso/app-registrations/" + f.appID.String()
	path := app + "/activity"
	byApp := url.Values{"appRegistrationId": {f.appID.String()}}
	canSee := func(b *browser) bool {
		t.Helper()
		return f.h.appRegistration(b, "contoso", f.appID).CanSeeActivity
	}
	// readers checks who may read the Activity, as the app registration
	// says and as the Activity answers, and that each reader sees the app
	// registration's whole history.
	readers := func(t *testing.T, may, mayNot []*browser) {
		t.Helper()
		want := idsOf(f.orgAudit(t, byApp))
		for _, b := range may {
			if !canSee(b) {
				t.Errorf("%s may read the Activity, but the app registration says not", b.accountID)
			}
			if got := idsOf(f.activity(t, b, path, nil, 1)); !slices.Equal(got, want) {
				t.Errorf("%s reads %v, want %v", b.accountID, got, want)
			}
		}
		for _, b := range mayNot {
			if canSee(b) {
				t.Errorf("%s may not read the Activity, but the app registration says so", b.accountID)
			}
			wantError(t, f.h.get(b.Client, path), http.StatusNotFound, "activity_not_found")
		}
	}

	// Claimed by Payments: Blake, on it, and the Organization admins.
	readers(t, []*browser{f.blake, f.avery, f.dana}, []*browser{f.mallory})
	paymentsEra := f.orgAudit(t, byApp)
	for _, a := range []string{"app_registration.claimed", "rotation_binding.created", "rotation_binding.rotated"} {
		if !slices.Contains(actionsOf(paymentsEra), a) {
			t.Fatalf("the fixture's app registration has no %s: %v", a, actionsOf(paymentsEra))
		}
	}

	// The same filters as the audit log, less the app registration.
	for _, q := range []url.Values{
		{"group": {"rotation"}},
		{"action": {"app_registration.claimed"}},
		{"actor": {"system"}},
		{"teamId": {f.payments.String()}},
		{"teamId": {f.billing.String()}},
	} {
		want := idsOf(f.orgAudit(t, with(byApp, flatten(q)...)))
		if got := idsOf(f.activity(t, f.blake, path, q, 1)); !slices.Equal(got, want) {
			t.Errorf("%v: got %v, want %v", q, got, want)
		}
	}

	// Billing takes it over: access follows the claim, and Mallory reads
	// its whole history, Payments' time included.
	wantStatus(t, f.h.call(f.avery, http.MethodPost, app+"/release", nil), http.StatusOK)
	wantStatus(t, f.h.call(f.avery, http.MethodPost, app+"/claim", api.ClaimAppRegistrationRequest{TeamId: f.billing}), http.StatusOK)
	readers(t, []*browser{f.mallory, f.avery, f.dana}, []*browser{f.blake})
	got := f.activity(t, f.mallory, path, url.Values{"teamId": {f.payments.String()}}, audit.MaxPageSize)
	for _, e := range paymentsEra {
		if e.TeamId != nil && *e.TeamId == f.payments && !slices.Contains(idsOf(got), e.Id) {
			t.Errorf("Mallory doesn't see %s %s from before Billing's claim", e.Id, e.Action)
		}
	}

	// Unclaimed: only the Organization admins.
	wantStatus(t, f.h.call(f.avery, http.MethodPost, app+"/release", nil), http.StatusOK)
	readers(t, []*browser{f.avery, f.dana}, []*browser{f.blake, f.mallory})

	// An app registration that doesn't exist, and filters that can't be
	// applied.
	wantError(t, f.h.get(f.dana.Client, "/api/v1/orgs/contoso/app-registrations/"+uuid.NewString()+"/activity"), http.StatusNotFound, "not_found")
	wantError(t, f.h.get(f.dana.Client, path+"?action=nothing.happened"), http.StatusBadRequest, "bad_request")
}

// A member sees in an app registration's Activity only the claim requests
// they'd see anywhere else: their own Teams' and their own, not another
// Team's request for the same app registration, with its justification and
// denial. Organization admins see every one.
func TestAppRegistrationActivityHidesOtherTeamsClaimRequests(t *testing.T) {
	parallel(t)
	f := newActivityFixture(t)
	h := f.h
	portal := findApp(h.appRegistrations(f.avery, "contoso", ""), "Contoso HR Portal")
	if portal == nil {
		t.Fatal("the Entra tenant didn't sync Contoso HR Portal")
	}
	path := appPath(portal.Id) + "/activity"

	// Mallory, a Team owner of Billing, and Avery, for Payments, both ask
	// for it. Billing's is denied, and Payments' approved.
	wantStatus(t, h.call(f.avery, http.MethodPut, teamPath("contoso", f.billing)+"/members/"+f.mallory.accountID.String()+"/role",
		api.SetTeamMemberRoleRequest{Role: api.TeamRoleOwner}), http.StatusOK)
	const billingWhy, denial = "Billing reconciles HR Portal exports.", "Payroll owns the HR Portal."
	res := h.requestClaim(f.mallory, portal.Id, f.billing, billingWhy)
	wantStatus(t, res, http.StatusCreated)
	billingRequest := decode[api.ClaimRequest](t, res).Id
	res = h.requestClaim(f.avery, portal.Id, f.payments, "Payments runs the payroll exports.")
	wantStatus(t, res, http.StatusCreated)
	paymentsRequest := decode[api.ClaimRequest](t, res).Id
	wantStatus(t, h.decideClaimRequest(f.avery, billingRequest, "deny", denial), http.StatusOK)
	wantStatus(t, h.decideClaimRequest(f.avery, paymentsRequest, "approve", ""), http.StatusOK)

	// Organization admins see both requests.
	all := f.activity(t, f.dana, path, nil, audit.MaxPageSize)
	ofRequest := func(e api.AuditEntry, id uuid.UUID) bool {
		return e.Target.Type == audit.TargetClaimRequest && e.Target.Id == id.String()
	}
	wantActions := func(t *testing.T, entries []api.AuditEntry, id uuid.UUID, want ...string) {
		t.Helper()
		var got []string
		for _, e := range entries {
			if ofRequest(e, id) {
				got = append(got, e.Action)
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("claim request %s: %v, want %v", id, got, want)
		}
	}
	wantActions(t, all, billingRequest, "claim_request.submitted", "claim_request.denied")
	wantActions(t, all, paymentsRequest, "claim_request.submitted", "claim_request.approved")

	// Blake, on Payments, sees everything else, a page at a time, but
	// nothing of Billing's request.
	var others []string
	for _, e := range all {
		if !ofRequest(e, billingRequest) {
			others = append(others, e.Id)
		}
	}
	for _, limit := range []int{audit.MaxPageSize, 1} {
		if got := idsOf(f.activity(t, f.blake, path, nil, limit)); !slices.Equal(got, others) {
			t.Errorf("limit %d: Blake reads %v, want %v", limit, got, others)
		}
	}
	for _, q := range []string{"", "?group=claims", "?action=claim_request.denied", "?teamId=" + f.billing.String()} {
		body := string(h.get(f.blake.Client, path+q).Body)
		for _, secret := range []string{billingRequest.String(), billingWhy, denial} {
			if strings.Contains(body, secret) {
				t.Errorf("%s%s shows Blake %q of Billing's claim request", path, q, secret)
			}
		}
	}

	// Mallory leaves Billing for Payments: she still sees her own request,
	// which she submitted, but not its denial, which she didn't write, now
	// that Billing isn't her Team.
	wantStatus(t, h.addTeamMember(f.avery, "contoso", f.payments, f.mallory.accountID, api.TeamRoleMember), http.StatusCreated)
	wantStatus(t, h.call(f.avery, http.MethodDelete, teamPath("contoso", f.billing)+"/members/"+f.mallory.accountID.String(), nil),
		http.StatusNoContent)
	wantActions(t, f.activity(t, f.mallory, path, nil, audit.MaxPageSize), billingRequest, "claim_request.submitted")

	// The Team's own Activity shows each Team its own requests.
	billingActivity := f.activity(t, f.dana, teamPath("contoso", f.billing)+"/activity", nil, audit.MaxPageSize)
	wantActions(t, billingActivity, billingRequest, "claim_request.submitted", "claim_request.denied")
	wantActions(t, billingActivity, paymentsRequest)
}

// flatten turns query into key, value pairs for with. Each key has one
// value.
func flatten(query url.Values) []string {
	var out []string
	for k, v := range query {
		out = append(out, k, v[0])
	}
	return out
}

// TestAuditAccessComesBeforeTheFilter checks that a malformed actor is a
// 400 only for someone who may read the audit log or Activity asked for:
// anyone else gets the 403 or 404 they get without it.
func TestAuditAccessComesBeforeTheFilter(t *testing.T) {
	parallel(t)
	f := newActivityFixture(t)
	// The spec forbids a malformed actor, so only a harness that allows
	// invalid requests sends one.
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: f.h.pool})
	avery, blake, mallory := h.signedIn("operator"), h.signedIn("member"), h.signedIn("spoofer")
	orgAudit := "/api/v1/orgs/contoso/audit"
	teamActivity := "/api/v1/orgs/contoso/teams/" + f.payments.String() + "/activity"
	appActivity := "/api/v1/orgs/contoso/app-registrations/" + f.appID.String() + "/activity"
	const bad = "?actor=nobody"

	wantError(t, h.get(blake.Client, orgAudit+bad), http.StatusForbidden, "organization_admin_required")
	wantError(t, h.get(mallory.Client, teamActivity+bad), http.StatusNotFound, "activity_not_found")
	wantError(t, h.get(mallory.Client, appActivity+bad), http.StatusNotFound, "activity_not_found")
	for _, path := range []string{orgAudit, teamActivity, appActivity} {
		wantError(t, h.get(avery.Client, path+bad), http.StatusBadRequest, "bad_request")
	}
	wantError(t, h.get(blake.Client, teamActivity+bad), http.StatusBadRequest, "bad_request")
}
