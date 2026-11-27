package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

// claimsOrg is a masterListOrg with Dana, whose home Entra tenant is
// Fabrikam, as a plain member too, a Team each for Blake (Payments) and
// Dana (Operations), and a Mail connection, so claim request emails go
// out. In the fake Contoso tenant, Avery is an Entra owner of Payroll API
// and Build Pipeline, Blake of HR Portal, Build Pipeline and Legacy CRM,
// and nobody of Data Export.
type claimsOrg struct {
	*masterListOrg
	dana                *browser
	payments, ops       api.Team
	orgID               uuid.UUID
	payroll, hr, build  api.AppRegistration
	export, crm, conn   api.AppRegistration
	fabrOrders, website api.AppRegistration
}

func newClaimsOrg(t *testing.T) *claimsOrg {
	t.Helper()
	return newClaimsOrgWith(t, harnessOptions{})
}

// newClaimsOrgWith is newClaimsOrg, on a harness made with opts.
func newClaimsOrgWith(t *testing.T, opts harnessOptions) *claimsOrg {
	t.Helper()
	o := &claimsOrg{masterListOrg: newMasterListOrgWith(t, opts)}
	h := o.h
	o.dana = h.join(o.avery, "contoso", "invitee")
	o.payments = h.createTeam(o.blake, "contoso", "Payments")
	o.ops = h.createTeam(o.dana, "contoso", "Operations")
	secret := mailSecret
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(&secret)), http.StatusOK)
	if err := h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = 'contoso'`).Scan(&o.orgID); err != nil {
		t.Fatal(err)
	}
	for name, dst := range map[string]*api.AppRegistration{
		"contoso/Contoso Payroll API": &o.payroll, "contoso/Contoso HR Portal": &o.hr, "contoso/Contoso Build Pipeline": &o.build,
		"contoso/Contoso Data Export": &o.export, "contoso/Contoso Legacy CRM": &o.crm, "contoso/" + azure.FakeConnectionAppName: &o.conn,
		"fabrikam/Fabrikam Orders": &o.fabrOrders, "fabrikam/Fabrikam Website": &o.website,
	} {
		found := false
		for _, a := range o.apps {
			if o.label(a) == name {
				*dst, found = a, true
			}
		}
		if !found {
			t.Fatalf("the fake tenants have no %s", name)
		}
	}
	return o
}

func appPath(id uuid.UUID) string {
	return "/api/v1/orgs/contoso/app-registrations/" + id.String()
}

func (h *harness) claim(b *browser, appID, teamID uuid.UUID) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, appPath(appID)+"/claim", api.ClaimAppRegistrationRequest{TeamId: teamID})
}

func (h *harness) requestClaim(b *browser, appID, teamID uuid.UUID, justification string) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, appPath(appID)+"/claim-requests", api.CreateClaimRequestRequest{TeamId: teamID, Justification: justification})
}

func (h *harness) release(b *browser, appID uuid.UUID) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, appPath(appID)+"/release", nil)
}

// decideClaimRequest approves, denies or cancels a claim request.
func (h *harness) decideClaimRequest(b *browser, id uuid.UUID, action, reason string) *response {
	h.t.Helper()
	var body any
	if action != "cancel" {
		r := api.DecideClaimRequestRequest{}
		if reason != "" {
			r.Reason = &reason
		}
		body = r
	}
	return h.call(b, http.MethodPost, "/api/v1/orgs/contoso/claim-requests/"+id.String()+"/"+action, body)
}

func (h *harness) claimRequests(b *browser, query string) []api.ClaimRequest {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/contoso/claim-requests?"+query)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.ClaimRequestList](h.t, res).ClaimRequests
}

// mailTo returns the addresses, lowercased and sorted, that emails whose
// subject contains subject went to, after delivering every queued event.
func (h *harness) mailTo(subject string) []string {
	h.t.Helper()
	h.deliverAll()
	var out []string
	for _, s := range h.mail.Sent() {
		if strings.Contains(s.Message.Subject, subject) {
			out = append(out, strings.ToLower(s.Message.To))
		}
	}
	slices.Sort(out)
	return out
}

// TestClaimAsEntraOwner covers a Team owner claiming directly as one of
// the app registration's Entra owners, read live from Entra.
func TestClaimAsEntraOwner(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h

	res := h.claim(o.blake, o.hr.Id, o.payments.Id)
	wantStatus(t, res, http.StatusOK)
	got := decode[api.ClaimResult](t, res)
	if got.Method != api.ClaimMethodEntraOwner || got.OwnerCheck.Source != api.Live || got.OwnerCheck.Message != nil {
		t.Errorf("claim result: %+v", got)
	}
	a := got.AppRegistration.AppRegistration
	if a.TeamId == nil || *a.TeamId != o.payments.Id || a.TeamName == nil || *a.TeamName != "Payments" || a.ClaimedAt == nil {
		t.Errorf("claimed app registration: %+v", a)
	}
	// The live check spent a refresh, from the same budgets as Refresh.
	if a.RefreshedAt == nil {
		t.Error("the live ownership check didn't count as a refresh")
	}

	// It's claimed for everyone, and only once.
	if d := h.appRegistration(o.dana, "contoso", o.hr.Id); d.AppRegistration.TeamId == nil || *d.AppRegistration.TeamId != o.payments.Id {
		t.Errorf("Dana's view: %+v", d.AppRegistration)
	}
	wantError(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusConflict, "already_claimed")
	wantError(t, h.claim(o.avery, o.hr.Id, o.ops.Id), http.StatusConflict, "already_claimed")
	wantError(t, h.requestClaim(o.dana, o.hr.Id, o.ops.Id, "We run it now."), http.StatusConflict, "already_claimed")

	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.claimed' AND target_id = $1
		AND acting_role = 'team_owner' AND details->>'method' = 'entra_owner' AND details->>'ownerCheck' = 'live'
		AND details->>'team' = 'Payments'`, o.hr.Id.String()); n != 1 {
		t.Errorf("%d audit entries for the claim, want 1", n)
	}
}

// The ownership check reads the Entra owners live, so a change in Entra
// counts at once, whatever the mirror says.
func TestClaimChecksOwnersLive(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	blake := fakeIdentity("member").ObjectID

	// Removed as an Entra owner since the last sync: refused.
	h.graph.SetOwners(o.contoso, o.crm.ObjectId, nil)
	res := h.claim(o.blake, o.crm.Id, o.payments.Id)
	wantError(t, res, http.StatusForbidden, "not_entra_owner")
	if strings.Contains(decode[api.Error](t, res).Message, "mirrored") {
		t.Errorf("a live check says it used the mirror: %s", res.Body)
	}
	// ...and the mirror now knows.
	if d := h.appRegistration(o.blake, "contoso", o.crm.Id); len(d.AppRegistration.OwnerObjectIds) != 0 {
		t.Errorf("mirrored owners after the live check: %v", d.AppRegistration.OwnerObjectIds)
	}

	// Made an Entra owner since the last sync: claimed.
	h.graph.SetOwners(o.contoso, o.export.ObjectId, []uuid.UUID{blake})
	wantStatus(t, h.claim(o.blake, o.export.Id, o.payments.Id), http.StatusOK)
}

// When the app registration itself was refreshed moments ago, the
// ownership check uses the mirrored Entra owners, if they're fresh, and
// says so.
func TestClaimFallsBackToFreshMirroredOwners(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h

	// Blake refreshes Build Pipeline, so its own budget is spent for 10
	// seconds; meanwhile he stops being one of its Entra owners in Entra.
	// The sync read every owner moments ago, so the mirror is fresh.
	wantStatus(t, h.call(o.blake, http.MethodPost, appPath(o.build.Id)+"/refresh", nil), http.StatusOK)
	h.graph.SetOwners(o.contoso, o.build.ObjectId, []uuid.UUID{fakeIdentity("operator").ObjectID})
	res := h.claim(o.blake, o.build.Id, o.payments.Id)
	wantStatus(t, res, http.StatusOK)
	got := decode[api.ClaimResult](t, res)
	if got.OwnerCheck.Source != api.Mirrored || got.OwnerCheck.Message == nil ||
		!strings.Contains(*got.OwnerCheck.Message, "refreshed from Entra in the last few seconds") ||
		!strings.Contains(*got.OwnerCheck.Message, "own copy") {
		t.Errorf("owner check: %+v", got.OwnerCheck)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.claimed'
		AND details->>'ownerCheck' = 'mirrored'`); n != 1 {
		t.Errorf("%d audit entries for a mirrored-owner claim, want 1", n)
	}

	// Not an owner of Data Export, even in the fresh mirror: refused,
	// saying the mirror was checked.
	wantStatus(t, h.call(o.blake, http.MethodPost, appPath(o.export.Id)+"/refresh", nil), http.StatusOK)
	res = h.claim(o.blake, o.export.Id, o.payments.Id)
	wantError(t, res, http.StatusForbidden, "not_entra_owner")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "own copy") {
		t.Errorf("message: %s", msg)
	}
}

// Past the Account's or the Entra tenant's refresh budget, a claim is
// refused with 429 rather than checked against the mirror, so spending a
// budget can't force a claim against stale owners.
func TestClaimPastAnAccountOrTenantBudgetIsRefused(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	// A budget a minute from full has none left.
	spend := func(scope string, subject uuid.UUID) {
		h.exec(`INSERT INTO refresh_budgets (scope, subject_id, full_at) VALUES ($1, $2, now() + interval '1 minute')
			ON CONFLICT (scope, subject_id) DO UPDATE SET full_at = now() + interval '1 minute'`, scope, subject)
	}
	for _, tc := range []struct {
		name, scope string
		subject     uuid.UUID
		says        string
	}{
		{"Account", "account", o.blake.accountID, "you've checked or refreshed 10"},
		{"Entra tenant", "entra_tenant", o.contoso, "this Entra tenant has had its 30"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spend(tc.scope, tc.subject)
			// Blake is an Entra owner of HR Portal, in Entra and the mirror.
			res := h.claim(o.blake, o.hr.Id, o.payments.Id)
			wantError(t, res, http.StatusTooManyRequests, "rate_limited")
			if res.Header.Get("Retry-After") == "" {
				t.Error("no Retry-After")
			}
			if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, tc.says) || !strings.Contains(msg, "Try again in") {
				t.Errorf("message: %s", msg)
			}
			if a := h.appRegistration(o.blake, "contoso", o.hr.Id).AppRegistration; a.TeamId != nil {
				t.Error("claimed past the budget")
			}
			h.exec(`DELETE FROM refresh_budgets`)
		})
	}
}

// When the app registration was refreshed moments ago but the mirror isn't
// fresh, a claim is refused with 429 and an actionable message, not
// checked against stale owners.
func TestClaimAgainstAStaleMirrorIsRefused(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	for _, tc := range []struct {
		name  string
		stale string
		says  string
	}{
		{"owners read 30 days ago", `UPDATE entra_tenants SET owners_refreshed_at = now() - interval '30 days'`, "a sync last read its Entra owners 720h0m0s ago"},
		{"owners never read", `UPDATE entra_tenants SET owners_refreshed_at = NULL`, "no sync has read its Entra owners yet"},
		{"the last sync failed", `UPDATE entra_tenants SET last_sync_error = 'Graph throttled', last_sync_error_at = now()`, "the last sync of its Entra tenant failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.sync(o.contoso)
			h.exec(tc.stale)
			// HR Portal was refreshed moments ago; Blake is one of its
			// Entra owners in the mirror, but no longer in Entra.
			h.exec(`UPDATE app_registrations SET refreshed_at = now() WHERE id = $1`, o.hr.Id)
			h.graph.SetOwners(o.contoso, o.hr.ObjectId, nil)
			res := h.claim(o.blake, o.hr.Id, o.payments.Id)
			wantError(t, res, http.StatusTooManyRequests, "owner_check_unavailable")
			if res.Header.Get("Retry-After") == "" {
				t.Error("no Retry-After")
			}
			if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, tc.says) || !strings.Contains(msg, "Try again in") {
				t.Errorf("message: %s", msg)
			}
			if a := h.appRegistration(o.blake, "contoso", o.hr.Id).AppRegistration; a.TeamId != nil {
				t.Error("claimed against a stale mirror")
			}
			h.graph.SetOwners(o.contoso, o.hr.ObjectId, []uuid.UUID{fakeIdentity("member").ObjectID})
		})
	}
}

// Changing an Entra connection to the client ID of an app registration a
// Team claims is refused: a connection's app registration can't be
// claimed.
func TestEntraConnectionCantUseAClaimedAppRegistration(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.avery, o.payroll.Id, o.payments.Id), http.StatusOK)
	// In the fake Graph, Contoso's connection becomes Payroll API's client
	// ID, so the new connection works, as if an admin had chosen to reuse
	// that app registration.
	const reused = "fake-contoso-payroll-connection-value"
	h.graph.AddTenant(azure.FakeTenantSeed{
		TenantID: o.contoso, DisplayName: "Contoso", ClientID: o.payroll.AppId, ClientSecret: reused, WriteMode: azure.WriteModeTenantWide,
	})
	path := "/api/v1/orgs/contoso/entra-tenants/" + o.contoso.String()
	before := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'entra_tenant.updated'`)
	res := h.call(o.avery, http.MethodPatch, path, api.UpdateEntraTenantRequest{ClientId: &o.payroll.AppId, ClientSecret: new(reused)})
	wantError(t, res, http.StatusConflict, "app_registration_claimed")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Contoso Payroll API") ||
		!strings.Contains(msg, "Payments") || !strings.Contains(msg, "release it first") || !strings.Contains(msg, "Entra connection") {
		t.Errorf("message: %s", msg)
	}
	if n := h.count(`SELECT count(*) FROM entra_tenants WHERE client_id = $1`, o.payroll.AppId); n != 0 {
		t.Error("the Entra connection was changed to a claimed app registration's client ID")
	}
	if after := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'entra_tenant.updated'`); after != before {
		t.Error("a refused Entra connection change was audited")
	}
}

// Each Account submits at most 10 claim requests an hour in an
// Organization (a budget Membership requests share: see
// TestMembershipRequestBudget), and a Team submitting again for the same app registration
// within the hour emails the Organization admins only once.
func TestClaimRequestBudget(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h

	// Blake requests Data Export, cancels, and requests it again.
	first := decode[api.ClaimRequest](t, h.requestClaim(o.blake, o.export.Id, o.payments.Id, "Ours"))
	wantStatus(t, h.decideClaimRequest(o.blake, first.Id, "cancel", ""), http.StatusOK)
	wantStatus(t, h.requestClaim(o.blake, o.export.Id, o.payments.Id, "Ours, really"), http.StatusCreated)
	if got := h.mailTo("Claim request: the Payments Team wants Contoso Data Export"); len(got) != 1 {
		t.Errorf("a resubmission within the hour emailed again: %v", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'claim_request.submitted'
		AND details->>'adminsEmailed' = 'false'`); n != 1 {
		t.Errorf("%d submissions audited as not emailed, want 1", n)
	}
	// Another Team's request for it emails them.
	wantStatus(t, h.requestClaim(o.dana, o.export.Id, o.ops.Id, "Ours too"), http.StatusCreated)
	if got := h.mailTo("Claim request: the Operations Team wants Contoso Data Export"); len(got) != 1 {
		t.Errorf("another Team's request emailed %v", got)
	}

	// Blake has submitted 2; 8 more reach the limit, across app
	// registrations and Teams.
	h.exec(`INSERT INTO claim_requests (organization_id, app_registration_id, team_id, team_name, requested_by, justification, status, decided_at)
		SELECT $1, $2, $3, 'Payments', $4, 'Earlier', 'cancelled', now() FROM generate_series(1, 8)`,
		o.orgID, o.payroll.Id, o.payments.Id, o.blake.accountID)
	res := h.requestClaim(o.blake, o.crm.Id, o.payments.Id, "One too many")
	wantError(t, res, http.StatusTooManyRequests, "claim_requests_rate_limited")
	if res.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	// Dana's budget is her own.
	wantStatus(t, h.requestClaim(o.dana, o.crm.Id, o.ops.Id, "Ours"), http.StatusCreated)
	// An hour on, Blake may submit again.
	h.exec(`UPDATE claim_requests SET created_at = created_at - interval '61 minutes' WHERE requested_by = $1`, o.blake.accountID)
	wantStatus(t, h.requestClaim(o.blake, o.crm.Id, o.payments.Id, "Now"), http.StatusCreated)
}

// An Organization admin claims directly for any Team, with no ownership
// check and no Graph call.
func TestOrganizationAdminsClaimForAnyTeam(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	res := h.claim(o.avery, o.export.Id, o.ops.Id)
	wantStatus(t, res, http.StatusOK)
	got := decode[api.ClaimResult](t, res)
	if got.Method != api.ClaimMethodOrganizationAdmin || got.OwnerCheck.Source != api.NotNeeded ||
		*got.AppRegistration.AppRegistration.TeamId != o.ops.Id || got.AppRegistration.AppRegistration.RefreshedAt != nil {
		t.Errorf("claim result: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.claimed' AND target_id = $1
		AND acting_role = 'organization_admin' AND details->>'method' = 'organization_admin'`, o.export.Id.String()); n != 1 {
		t.Errorf("%d audit entries for the admin's claim, want 1", n)
	}
}

// Only a Team owner of the claiming Team, or an Organization admin, may
// claim, request or release.
func TestClaimAuthorization(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	// Dana is a Team member of Payments, not a Team owner.
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)

	wantError(t, h.claim(o.dana, o.hr.Id, o.payments.Id), http.StatusForbidden, "forbidden")
	wantError(t, h.requestClaim(o.dana, o.export.Id, o.payments.Id, "Please"), http.StatusForbidden, "forbidden")
	wantError(t, h.claim(o.blake, o.hr.Id, uuid.New()), http.StatusNotFound, "team_not_found")
	wantError(t, h.claim(o.blake, uuid.New(), o.payments.Id), http.StatusNotFound, "not_found")
	// Dana doesn't own Payments, though Blake does, and refusing her spent
	// no refresh budget.
	if a := h.appRegistration(o.blake, "contoso", o.hr.Id).AppRegistration; a.TeamId != nil || a.RefreshedAt != nil {
		t.Errorf("after refused claims: %+v", a)
	}

	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)
	wantError(t, h.release(o.dana, o.hr.Id), http.StatusForbidden, "forbidden")
	// Blake, a Team owner of Payments, isn't one of Operations.
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	wantError(t, h.release(o.blake, o.export.Id), http.StatusForbidden, "forbidden")
	// An Organization admin can release any Team's.
	wantStatus(t, h.release(o.avery, o.hr.Id), http.StatusOK)
}

// Connection app registrations, Entra connections' and the Mail
// connection's, can never be claimed or requested, even by an
// Organization admin.
func TestConnectionAppRegistrationsCantBeClaimed(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	if !o.conn.IsEntraConnection || o.conn.IsMailConnection {
		t.Fatalf("the Entra connection's app registration: %+v", o.conn)
	}
	wantError(t, h.claim(o.avery, o.conn.Id, o.ops.Id), http.StatusConflict, "connection_app_registration")
	wantError(t, h.requestClaim(o.blake, o.conn.Id, o.payments.Id, "Ours"), http.StatusConflict, "connection_app_registration")

	// Point the Mail connection at Fabrikam Website's client ID: now it's
	// a connection app registration too.
	mail := mailSettings(nil)
	mail.ClientId = o.website.AppId
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mail), http.StatusOK)
	website := h.appRegistration(o.blake, "contoso", o.website.Id).AppRegistration
	if !website.IsMailConnection || website.IsEntraConnection {
		t.Errorf("the Mail connection's app registration: %+v", website)
	}
	wantError(t, h.claim(o.avery, o.website.Id, o.ops.Id), http.StatusConflict, "connection_app_registration")
	wantError(t, h.requestClaim(o.dana, o.website.Id, o.ops.Id, "Ours"), http.StatusConflict, "connection_app_registration")
	if n := h.count(`SELECT count(*) FROM claims`) + h.count(`SELECT count(*) FROM claim_requests`); n != 0 {
		t.Errorf("%d claims and claim requests of connection app registrations", n)
	}
}

// A Team owner who isn't an Entra owner submits a claim request; every
// Organization admin is emailed; approving one denies the others; the
// requesting Teams' owners are emailed the outcome.
func TestClaimRequests(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	// Erin is a second Organization admin, so both are emailed.
	erin := h.seedMember(t, "contoso", "Erin Admin")
	h.exec(`UPDATE accounts SET email = 'erin@contoso.example' WHERE id = $1`, erin)
	h.exec(`UPDATE organization_members SET role = 'admin' WHERE account_id = $1`, erin)

	wantError(t, h.claim(o.blake, o.export.Id, o.payments.Id), http.StatusForbidden, "not_entra_owner")
	res := h.requestClaim(o.blake, o.export.Id, o.payments.Id, "  Payments runs the nightly export.  ")
	wantStatus(t, res, http.StatusCreated)
	blakes := decode[api.ClaimRequest](t, res)
	if blakes.Status != api.ClaimRequestStatusPending || blakes.Justification != "Payments runs the nightly export." ||
		blakes.Team.Name != "Payments" || blakes.RequestedBy == nil || blakes.RequestedBy.Id != o.blake.accountID ||
		blakes.AppRegistration.DisplayName != "Contoso Data Export" || blakes.DecidedAt != nil {
		t.Errorf("claim request: %+v", blakes)
	}
	if got := h.mailTo("Claim request: the Payments Team wants Contoso Data Export"); !slices.Equal(got, []string{"avery@contoso.example", "erin@contoso.example"}) {
		t.Errorf("the claim request emailed %v, want every Organization admin", got)
	}
	wantError(t, h.requestClaim(o.blake, o.export.Id, o.payments.Id, "Again"), http.StatusConflict, "claim_request_pending")

	// Several Teams may have pending requests for the same app
	// registration.
	res = h.requestClaim(o.dana, o.export.Id, o.ops.Id, "Operations needs it.")
	wantStatus(t, res, http.StatusCreated)
	danas := decode[api.ClaimRequest](t, res)

	// Admins see both; each member only their own Team's.
	if got := h.claimRequests(o.avery, "status=pending"); len(got) != 2 || got[0].Id != blakes.Id || got[1].Id != danas.Id {
		t.Errorf("Avery's pending requests: %+v", got)
	}
	if got := h.claimRequests(o.blake, ""); len(got) != 1 || got[0].Id != blakes.Id {
		t.Errorf("Blake's pending requests: %+v", got)
	}
	if d := h.appRegistration(o.dana, "contoso", o.export.Id); len(d.ClaimRequests) != 1 || d.ClaimRequests[0].Id != danas.Id {
		t.Errorf("Dana's view of the app registration's requests: %+v", d.ClaimRequests)
	}
	// Only Organization admins approve or deny.
	wantError(t, h.decideClaimRequest(o.blake, blakes.Id, "approve", ""), http.StatusForbidden, "organization_admin_required")

	res = h.decideClaimRequest(o.avery, blakes.Id, "approve", "Payments owns the export job.")
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.ClaimRequest](t, res); got.Status != api.ClaimRequestStatusApproved || got.DecidedBy == nil ||
		got.DecidedBy.Id != o.avery.accountID || got.Reason == nil || *got.Reason != "Payments owns the export job." || got.Automatic {
		t.Errorf("approved: %+v", got)
	}
	if a := h.appRegistration(o.blake, "contoso", o.export.Id).AppRegistration; a.TeamId == nil || *a.TeamId != o.payments.Id {
		t.Errorf("after approval: %+v", a)
	}
	// Approving one denied the rest, automatically.
	decided := h.claimRequests(o.avery, "status=decided")
	if len(decided) != 2 {
		t.Fatalf("decided requests: %+v", decided)
	}
	for _, r := range decided {
		if r.Id == danas.Id && (r.Status != api.ClaimRequestStatusDenied || !r.Automatic || r.Reason == nil || !strings.Contains(*r.Reason, "Payments")) {
			t.Errorf("Operations' request after Payments' was approved: %+v", r)
		}
	}
	if got := h.mailTo("Claim request approved: Contoso Data Export"); !slices.Equal(got, []string{"blake@contoso.example"}) {
		t.Errorf("approval emailed %v, want Payments' Team owner", got)
	}
	if got := h.mailTo("Claim request denied: Contoso Data Export"); !slices.Equal(got, []string{"dana@fabrikam.example"}) {
		t.Errorf("the automatic denial emailed %v, want Operations' Team owner", got)
	}
	for _, s := range h.mail.Sent() {
		if strings.Contains(s.Message.Subject, "approved") && !strings.Contains(flatText(s.Message.Text), "Payments owns the export job.") {
			t.Errorf("the approval email doesn't give the reason:\n%s", s.Message.Text)
		}
	}
	wantError(t, h.decideClaimRequest(o.avery, danas.Id, "approve", ""), http.StatusConflict, "claim_request_decided")
	wantError(t, h.decideClaimRequest(o.avery, uuid.New(), "deny", ""), http.StatusNotFound, "claim_request_not_found")

	// Denying, with a reason, emails the reason.
	res = h.requestClaim(o.dana, o.payroll.Id, o.ops.Id, "We use it.")
	wantStatus(t, res, http.StatusCreated)
	denied := decode[api.ClaimRequest](t, h.decideClaimRequest(o.avery, decode[api.ClaimRequest](t, res).Id, "deny", "Payroll belongs to HR."))
	if denied.Status != api.ClaimRequestStatusDenied || denied.Automatic || *denied.Reason != "Payroll belongs to HR." {
		t.Errorf("denied: %+v", denied)
	}
	h.deliverAll()
	found := false
	for _, s := range h.mail.Sent() {
		if s.Message.Subject == "Claim request denied: Contoso Payroll API" {
			found = strings.EqualFold(s.Message.To, "dana@fabrikam.example") && strings.Contains(flatText(s.Message.Text), "Payroll belongs to HR.")
		}
	}
	if !found {
		t.Error("the denial wasn't emailed to Operations' Team owner with its reason")
	}

	for action, n := range map[string]int{
		"claim_request.submitted": 3, "claim_request.approved": 1, "claim_request.denied": 2, "app_registration.claimed": 1,
	} {
		if got := h.count(`SELECT count(*) FROM audit_entries WHERE organization_id = $1 AND action = $2`, o.orgID, action); got != n {
			t.Errorf("%d %s audit entries, want %d", got, action, n)
		}
	}
}

// A claim decides the app registration's pending requests, whoever makes
// it: the claiming Team's own is cancelled and every other Team's denied.
func TestDirectClaimDecidesPendingRequests(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	mine := decode[api.ClaimRequest](t, h.requestClaim(o.blake, o.crm.Id, o.payments.Id, "Mine"))
	theirs := decode[api.ClaimRequest](t, h.requestClaim(o.dana, o.crm.Id, o.ops.Id, "Ours"))
	// Blake is one of Legacy CRM's Entra owners after all.
	wantStatus(t, h.claim(o.blake, o.crm.Id, o.payments.Id), http.StatusOK)
	byID := map[uuid.UUID]api.ClaimRequest{}
	for _, r := range h.claimRequests(o.avery, "status=decided") {
		byID[r.Id] = r
	}
	if r := byID[mine.Id]; r.Status != api.ClaimRequestStatusCancelled || !r.Automatic {
		t.Errorf("the claiming Team's own request: %+v", r)
	}
	if r := byID[theirs.Id]; r.Status != api.ClaimRequestStatusDenied || !r.Automatic {
		t.Errorf("the other Team's request: %+v", r)
	}
	if got := h.mailTo("Claim request denied: Contoso Legacy CRM"); !slices.Equal(got, []string{"dana@fabrikam.example"}) {
		t.Errorf("the automatic denial emailed %v", got)
	}
}

// The acceptance criterion's guest identity: an Account whose home Entra
// tenant isn't the app registration's can't claim it directly, even with
// a matching object ID, so the Team falls back to a claim request.
func TestGuestIdentityFallsBackToARequest(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	dana := fakeIdentity("invitee")
	// Dana's home tenant is Fabrikam. As a guest in Contoso she has
	// another object ID; even her home one listed as an owner there
	// doesn't make her one.
	h.graph.SetOwners(o.contoso, o.export.ObjectId, []uuid.UUID{dana.ObjectID, uuid.New()})
	h.sync(o.contoso)
	wantError(t, h.claim(o.dana, o.export.Id, o.ops.Id), http.StatusForbidden, "not_entra_owner")
	res := h.requestClaim(o.dana, o.export.Id, o.ops.Id, "I'm a guest owner of it in Contoso.")
	wantStatus(t, res, http.StatusCreated)
	if r := decode[api.ClaimRequest](t, res); r.Status != api.ClaimRequestStatusPending {
		t.Errorf("request: %+v", r)
	}
}

func TestCancelClaimRequest(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	// Dana is a Team member of Payments, so she sees its request.
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)
	r := decode[api.ClaimRequest](t, h.requestClaim(o.blake, o.export.Id, o.payments.Id, "Mine"))

	// Only the requester cancels it.
	wantError(t, h.decideClaimRequest(o.dana, r.Id, "cancel", ""), http.StatusForbidden, "forbidden")
	wantError(t, h.decideClaimRequest(o.avery, r.Id, "cancel", ""), http.StatusForbidden, "forbidden")
	res := h.decideClaimRequest(o.blake, r.Id, "cancel", "")
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.ClaimRequest](t, res); got.Status != api.ClaimRequestStatusCancelled || got.Automatic ||
		got.DecidedBy == nil || got.DecidedBy.Id != o.blake.accountID {
		t.Errorf("cancelled: %+v", got)
	}
	wantError(t, h.decideClaimRequest(o.blake, r.Id, "cancel", ""), http.StatusConflict, "claim_request_decided")
	wantError(t, h.decideClaimRequest(o.avery, r.Id, "approve", ""), http.StatusConflict, "claim_request_decided")
	// Nobody was emailed about a cancellation.
	if got := h.mailTo("Claim request denied"); len(got) != 0 {
		t.Errorf("a cancellation emailed %v", got)
	}

	// Someone who can't see another Team's request gets 404 for it.
	other := decode[api.ClaimRequest](t, h.requestClaim(o.avery, o.payroll.Id, o.ops.Id, "Admin asks for Operations"))
	wantError(t, h.decideClaimRequest(o.blake, other.Id, "cancel", ""), http.StatusNotFound, "claim_request_not_found")
	// A new request can follow a cancelled one.
	wantStatus(t, h.requestClaim(o.blake, o.export.Id, o.payments.Id, "Mine, again"), http.StatusCreated)

	// Each cancellation is audited in its requester's Organization role:
	// Blake as a plain member, Avery, cancelling her own, as admin.
	wantStatus(t, h.decideClaimRequest(o.avery, other.Id, "cancel", ""), http.StatusOK)
	for id, want := range map[uuid.UUID]string{r.Id: "organization_member", other.Id: "organization_admin"} {
		if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'claim_request.cancelled'
			AND target_id = $1 AND acting_role = $2`, id.String(), want); n != 1 {
			t.Errorf("%d claim_request.cancelled entries for %s as %s, want 1", n, id, want)
		}
	}
}

func TestClaimRequestValidation(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	blake := h.signedIn("member")
	avery := h.signedIn("operator")
	path := appPath(o.export.Id) + "/claim-requests"
	wantError(t, h.call(blake, http.MethodPost, path, api.CreateClaimRequestRequest{TeamId: o.payments.Id, Justification: "   "}),
		http.StatusBadRequest, "bad_request")
	wantError(t, h.call(blake, http.MethodPost, path, api.CreateClaimRequestRequest{TeamId: o.payments.Id, Justification: strings.Repeat("é", 2001)}),
		http.StatusBadRequest, "bad_request")
	r := decode[api.ClaimRequest](t, h.call(blake, http.MethodPost, path, api.CreateClaimRequestRequest{TeamId: o.payments.Id, Justification: strings.Repeat("é", 2000)}))
	long := strings.Repeat("x", 2001)
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/claim-requests/"+r.Id.String()+"/deny", api.DecideClaimRequestRequest{Reason: &long}),
		http.StatusBadRequest, "bad_request")
	for _, q := range []string{"status=open", "limit=0", "limit=501"} {
		if res := h.get(avery.Client, "/api/v1/orgs/contoso/claim-requests?"+q); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", q, res.StatusCode)
		}
	}
}

// Claiming an app registration deleted in Entra is refused, and so is a
// claim whose live check finds it gone, which flags it.
func TestDeletedInEntraCantBeClaimed(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	h.graph.RemoveApplication(o.contoso, o.hr.ObjectId)
	wantError(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusConflict, "deleted_in_entra")
	if a := h.appRegistration(o.blake, "contoso", o.hr.Id).AppRegistration; a.DeletedInEntraAt == nil {
		t.Error("the live check didn't flag the app registration deleted in Entra")
	}
	wantError(t, h.claim(o.avery, o.hr.Id, o.payments.Id), http.StatusConflict, "deleted_in_entra")
	wantError(t, h.requestClaim(o.blake, o.hr.Id, o.payments.Id, "Restore it"), http.StatusConflict, "deleted_in_entra")
}

// A Mail connection's app registration can never be claimed, so the Mail
// connection can't be pointed at an app registration a Team claims until
// it's released.
func TestMailConnectionCantUseAClaimedAppRegistration(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)
	before := h.count(`SELECT count(*) FROM audit_entries WHERE action LIKE 'mail_connection.%'`)

	mail := mailSettings(nil)
	mail.ClientId = o.hr.AppId
	res := h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mail)
	wantError(t, res, http.StatusConflict, "app_registration_claimed")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Contoso HR Portal") ||
		!strings.Contains(msg, "Payments") || !strings.Contains(msg, "release it first") {
		t.Errorf("message: %s", msg)
	}
	if n := h.count(`SELECT count(*) FROM mail_connections WHERE client_id = $1`, o.hr.AppId); n != 0 {
		t.Error("the Mail connection was saved with a claimed app registration's client ID")
	}
	if after := h.count(`SELECT count(*) FROM audit_entries WHERE action LIKE 'mail_connection.%'`); after != before {
		t.Error("a refused Mail connection change was audited")
	}
	// Another Organization's claims don't count, nor do the same client
	// ID's unclaimed app registrations: released, it can be used.
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mail), http.StatusOK)
	if a := h.appRegistration(o.blake, "contoso", o.hr.Id).AppRegistration; !a.IsMailConnection {
		t.Errorf("after the change: %+v", a)
	}
	wantError(t, h.claim(o.avery, o.hr.Id, o.payments.Id), http.StatusConflict, "connection_app_registration")
}

// Releasing ends the claim, deletes no Notes, and is audited.
func TestRelease(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)
	wantStatus(t, h.setNote(o.blake, "contoso", o.hr.Id, nil, "Rotated by hand each spring.", 0), http.StatusOK)

	res := h.release(o.blake, o.hr.Id)
	wantStatus(t, res, http.StatusOK)
	got := decode[api.ReleaseResult](t, res)
	if got.AppRegistration.AppRegistration.TeamId != nil || got.AppRegistration.AppRegistration.TeamName != nil ||
		got.AppRegistration.AppRegistration.Managed || len(got.DeletedBindings) != 0 {
		t.Errorf("release result: %+v", got)
	}
	if got.AppRegistration.Note.Body != "Rotated by hand each spring." {
		t.Errorf("the Note didn't stay with the app registration: %+v", got.AppRegistration.Note)
	}
	wantError(t, h.release(o.blake, o.hr.Id), http.StatusConflict, "not_claimed")
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.released' AND target_id = $1
		AND acting_role = 'team_owner' AND details->>'team' = 'Payments' AND details->'bindingsDeleted' = '[]'::jsonb`,
		o.hr.Id.String()); n != 1 {
		t.Errorf("%d audit entries for the release, want 1", n)
	}
	// Released, it can be claimed again, by anyone allowed to.
	wantStatus(t, h.claim(o.avery, o.hr.Id, o.ops.Id), http.StatusOK)
}

// Deleting a Team releases everything it claimed and cancels its pending
// claim requests, in the same transaction.
func TestDeleteTeamReleasesItsClaims(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)
	wantStatus(t, h.claim(o.avery, o.export.Id, o.payments.Id), http.StatusOK)
	pending := decode[api.ClaimRequest](t, h.requestClaim(o.blake, o.payroll.Id, o.payments.Id, "Ours"))
	wantStatus(t, h.setNote(o.blake, "contoso", o.hr.Id, nil, "Keep me", 0), http.StatusOK)

	wantStatus(t, h.call(o.blake, http.MethodPost, teamPath("contoso", o.payments.Id)+"/delete",
		api.DeleteTeamRequest{ConfirmName: "Payments"}), http.StatusNoContent)
	for _, id := range []uuid.UUID{o.hr.Id, o.export.Id} {
		if a := h.appRegistration(o.avery, "contoso", id).AppRegistration; a.TeamId != nil {
			t.Errorf("%s is still claimed by the deleted Team", a.DisplayName)
		}
	}
	if d := h.appRegistration(o.avery, "contoso", o.hr.Id); d.Note.Body != "Keep me" {
		t.Errorf("the Note went with the Team: %+v", d.Note)
	}
	decided := h.claimRequests(o.avery, "status=decided")
	if len(decided) != 1 || decided[0].Id != pending.Id || decided[0].Status != api.ClaimRequestStatusCancelled ||
		!decided[0].Automatic || decided[0].Team.Id != nil || decided[0].Team.Name != "Payments" {
		t.Errorf("the Team's request after it was deleted: %+v", decided)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE organization_id = $1 AND acting_role = 'team_owner'
		AND ((action = 'app_registration.released' AND details->>'reason' = 'The Team was deleted.')
		  OR (action = 'claim_request.cancelled' AND details->>'automatic' = 'true'))`, o.orgID); n != 3 {
		t.Errorf("%d audit entries for the Team's releases and cancellation, want 3", n)
	}
}

// Team members, not only Team owners, edit the Notes on their Team's app
// registrations and client secrets; nobody else but Organization admins
// does.
func TestTeamMembersEditTheirTeamsNotes(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)
	secret := o.hr.ClientSecrets[0].Id

	// Unclaimed, only Organization admins can.
	wantError(t, h.setNote(o.dana, "contoso", o.hr.Id, nil, "Not yet", 0), http.StatusForbidden, "forbidden")
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)

	if d := h.appRegistration(o.dana, "contoso", o.hr.Id); !d.CanEditNotes {
		t.Error("a Team member of the claiming Team can't edit its Notes")
	}
	wantStatus(t, h.setNote(o.dana, "contoso", o.hr.Id, nil, "Dana's note", 0), http.StatusOK)
	wantStatus(t, h.setNote(o.dana, "contoso", o.hr.Id, &secret, "Dana's client secret note", 0), http.StatusOK)
	wantStatus(t, h.setNote(o.blake, "contoso", o.hr.Id, nil, "Blake's note", 1), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'note.edited' AND acting_role = 'team_member'`); n != 2 {
		t.Errorf("%d note.edited entries as team_member, want 2", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'note.edited' AND acting_role = 'team_owner'`); n != 1 {
		t.Errorf("%d note.edited entries as team_owner, want 1", n)
	}

	// Another Team's app registration isn't theirs.
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	wantError(t, h.setNote(o.blake, "contoso", o.export.Id, nil, "Not mine", 0), http.StatusForbidden, "forbidden")
	if d := h.appRegistration(o.blake, "contoso", o.export.Id); d.CanEditNotes {
		t.Error("a Team owner of another Team can edit the Notes")
	}

	// Released, it's no longer theirs either.
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
	wantError(t, h.setNote(o.dana, "contoso", o.hr.Id, nil, "Gone", 2), http.StatusForbidden, "forbidden")
}

// The master list's Team and claimed filters, and the Team column.
func TestMasterListTeamFilters(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)
	wantStatus(t, h.claim(o.avery, o.export.Id, o.payments.Id), http.StatusOK)
	wantStatus(t, h.claim(o.avery, o.fabrOrders.Id, o.ops.Id), http.StatusOK)
	const (
		hr     = "contoso/Contoso HR Portal"
		export = "contoso/Contoso Data Export"
		orders = "fabrikam/Fabrikam Orders"
		// The Entra connections', self-rotated.
		conn     = "contoso/" + azure.FakeConnectionAppName
		fabrConn = "fabrikam/" + azure.FakeConnectionAppName
	)
	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"Payments' Team view", "teamId=" + o.payments.Id.String(), []string{hr, export}},
		{"Operations' Team view", "teamId=" + o.ops.Id.String(), []string{orders}},
		{"a Team that claims nothing", "teamId=" + h.createTeam(o.blake, "contoso", "Idle").Id.String(), nil},
		{"a Team of no Organization", "teamId=" + uuid.NewString(), nil},
		{"claimed", "claimed=true", []string{hr, export, orders}},
		{"unclaimed", "claimed=false", o.except(hr, export, orders)},
		{"a Team's, filtered further", "teamId=" + o.payments.Id.String() + "&name=portal", []string{hr}},
		{"claimed in one Entra tenant", "claimed=true&entraTenantId=" + o.fabr.String(), []string{orders}},
		// A managed app registration is one a Team claims, or a connection's
		// with its self-rotation on.
		{"managed", "managed=true", []string{hr, export, orders, conn, fabrConn}},
		{"unmanaged", "managed=false", o.except(hr, export, orders, conn, fabrConn)},
		{"managed in one Entra tenant", "managed=true&entraTenantId=" + o.contoso.String(), []string{hr, export, conn}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sorted(o.names(t, tc.query)); !slices.Equal(got, sorted(tc.want)) {
				t.Errorf("%s: %v, want %v", tc.query, got, sorted(tc.want))
			}
		})
	}
	for _, a := range h.appRegistrations(o.blake, "contoso", "claimed=true") {
		if a.TeamName == nil || a.ClaimedAt == nil || !a.Managed || (o.label(a) == orders) != (*a.TeamName == "Operations") {
			t.Errorf("%s: Team %v, managed %v", o.label(a), a.TeamName, a.Managed)
		}
		for _, s := range a.ClientSecrets {
			if s.Managed {
				t.Errorf("%s: client secret %s is managed with no Rotation binding", o.label(a), s.Id)
			}
		}
	}
	for _, a := range h.appRegistrations(o.blake, "contoso", "claimed=false") {
		if a.Managed != a.IsEntraConnection {
			t.Errorf("%s: unclaimed, and managed: %v", o.label(a), a.Managed)
		}
	}
}

// No race lets two Teams hold the same app registration: concurrent claims
// for many Teams claim it exactly once, and the database refuses a second
// claim even from transactions that skip the service's checks.
func TestConcurrentClaimsClaimOnce(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	const n = 12
	teams := make([]uuid.UUID, n)
	for i := range teams {
		teams[i] = h.createTeam(o.avery, "contoso", "Racer "+string(rune('A'+i))).Id
	}

	statuses := make([]int, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			<-start
			statuses[i] = rawPost(t.Context(), h, o.avery, appPath(o.payroll.Id)+"/claim", api.ClaimAppRegistrationRequest{TeamId: teams[i]})
		})
	}
	close(start)
	wg.Wait()
	ok, conflict := 0, 0
	for _, s := range statuses {
		switch s {
		case http.StatusOK:
			ok++
		case http.StatusConflict:
			conflict++
		}
	}
	if ok != 1 || conflict != n-1 {
		t.Errorf("concurrent claims answered %v: want one 200 and %d 409s", statuses, n-1)
	}
	if c := h.count(`SELECT count(*) FROM claims WHERE app_registration_id = $1`, o.payroll.Id); c != 1 {
		t.Errorf("%d claims of one app registration", c)
	}
	if c := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.claimed' AND target_id = $1`, o.payroll.Id.String()); c != 1 {
		t.Errorf("%d claim audit entries", c)
	}

	// Concurrent approvals of two Teams' requests approve exactly one.
	a := decode[api.ClaimRequest](t, h.requestClaim(o.blake, o.export.Id, o.payments.Id, "A"))
	b := decode[api.ClaimRequest](t, h.requestClaim(o.dana, o.export.Id, o.ops.Id, "B"))
	statuses = make([]int, 2)
	start = make(chan struct{})
	for i, id := range []uuid.UUID{a.Id, b.Id} {
		wg.Go(func() {
			<-start
			statuses[i] = rawPost(t.Context(), h, o.avery, "/api/v1/orgs/contoso/claim-requests/"+id.String()+"/approve", api.DecideClaimRequestRequest{})
		})
	}
	close(start)
	wg.Wait()
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{http.StatusOK, http.StatusConflict}) {
		t.Errorf("concurrent approvals answered %v, want one 200 and one 409", statuses)
	}
	if c := h.count(`SELECT count(*) FROM claim_requests WHERE app_registration_id = $1 AND status = 'approved'`, o.export.Id); c != 1 {
		t.Errorf("%d approved requests for one app registration", c)
	}

	// Below the service: two transactions that both insert a claim of
	// Build Pipeline. The second waits for the first, then fails on the
	// primary key.
	ctx := t.Context()
	tx1, err := h.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx1.Rollback(ctx) }()
	insert := `INSERT INTO claims (app_registration_id, organization_id, team_id, method) VALUES ($1, $2, $3, 'organization_admin')`
	if _, err := tx1.Exec(ctx, insert, o.build.Id, o.orgID, teams[0]); err != nil {
		t.Fatal(err)
	}
	second := make(chan error, 1)
	go func() {
		_, err := h.pool.Exec(ctx, insert, o.build.Id, o.orgID, teams[1])
		second <- err
	}()
	if err := tx1.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var pgErr *pgconn.PgError
	if err := <-second; !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "claims_pkey" {
		t.Errorf("the second claim's insert = %v, want a unique violation of claims_pkey", err)
	}
}

// rawPost sends a JSON POST as b without the test helpers, which can't
// fail the test from another goroutine, and returns its status, or 0 if
// it couldn't be sent.
func rawPost(ctx context.Context, h *harness, b *browser, path string, body any) int {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.base+path, bytes.NewReader(raw))
	if err != nil {
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(session.CSRFHeader, b.csrf)
	res, err := b.Do(req)
	if err != nil {
		return 0
	}
	_ = res.Body.Close()
	return res.StatusCode
}
