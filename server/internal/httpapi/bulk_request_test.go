package httpapi_test

// Request, in bulk (bulk-actions.md slice 5): app_registrations.request
// submits a claim request for each app registration, for one Team, with one
// justification, as one Request would. It counts once against the 10
// Requests an Account may submit in an hour (D11), as it starts, and the
// Organization admins get one email for it (D12, §8.7). A bulk Claim emails
// each Team whose pending requests it decided once.

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/migrations"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// prepareRequest prepares, as b, a bulk Request of sel, and fails the test
// unless it's prepared.
func (h *harness) prepareRequest(b *browser, sel api.BulkSelection) api.BulkAction {
	h.t.Helper()
	res := h.call(b, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{Action: api.BulkActionName(bulk.Request), Selection: sel})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.BulkAction](h.t, res)
}

// startRequest starts, as b, bulk Request a for team with justification,
// and its own phrase, which doesn't name the Team.
func (h *harness) startRequest(b *browser, a api.BulkAction, team *api.Team, justification string) *response {
	h.t.Helper()
	req := api.StartBulkActionRequest{Confirm: a.ConfirmPhrase}
	if team != nil {
		req.TeamId = &team.Id
	}
	if justification != "" {
		req.Justification = &justification
	}
	return h.call(b, http.MethodPost, bulkActionPath(a.Id)+"/start", req)
}

// requestsCounted is how many Requests the Account has submitted in the
// Organization in the last hour, as the budget counts them.
func (h *harness) requestsCounted(orgID, accountID uuid.UUID) int {
	h.t.Helper()
	got, err := dbq.New(h.pool).GetRecentRequestsBy(h.t.Context(), dbq.GetRecentRequestsByParams{
		OrganizationID: orgID, RequestedBy: accountID, WindowSecs: 3600,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return int(got.Submitted)
}

// spendRequests records n Requests the Account submitted in the
// Organization a moment ago, as cancelled claim requests, so the budget
// counts them and nothing is pending.
func (o *claimsOrg) spendRequests(b *browser, n int) {
	o.h.t.Helper()
	o.h.exec(`INSERT INTO claim_requests (organization_id, app_registration_id, team_id, team_name, requested_by, justification, status, decided_at)
		SELECT $1, $2, $3, 'Payments', $4, 'Spent.', 'cancelled', now() FROM generate_series(1, $5::integer)`,
		o.orgID, o.crm.Id, o.payments.Id, b.accountID, n)
}

// TestBulkRequest covers a Team owner requesting in bulk: the rows that may
// be requested wait, and the rest are skipped with the reason; the start
// asks for a Team they may request for, a justification and the phrase,
// which doesn't name the Team; each row submits a claim request with the
// justification, audited as one Request's with the bulk action's ID; a row
// the Team already asked for, or claimed meanwhile, is skipped as it ran;
// the Organization admins get one email, with the count, once it ends; and
// it counts once against the hour's Requests.
func TestBulkRequest(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	erin := h.seedMember(t, "contoso", "Erin Admin")
	h.exec(`UPDATE accounts SET email = 'erin@contoso.example' WHERE id = $1`, erin)
	h.exec(`UPDATE organization_members SET role = 'admin' WHERE account_id = $1`, erin)
	// The Payments Team already asks for Fabrikam Website, on its own.
	wantStatus(t, h.requestClaim(o.blake, o.website.Id, o.payments.Id, "Payments runs the storefront."), http.StatusCreated)
	h.deliverAll()
	sent := len(h.mail.Sent())
	before := h.lastAuditID()

	a := h.prepareRequest(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payroll.Id, o.hr.Id, o.export.Id, o.website.Id, o.conn.Id}})
	if a.Counts.Total != 5 || a.Counts.Waiting != 4 || a.Counts.Skipped != 1 || a.EstimatedSeconds != 0 {
		t.Fatalf("prepared %+v, want 4 waiting and the connection's skipped", a.Counts)
	}
	if got := skipsOf(a); got["connection_app_registration: A connection's app registration can't be claimed."] != 1 {
		t.Errorf("skipped %v, want the connection's", got)
	}
	if a.ConfirmPhrase == nil || *a.ConfirmPhrase != "request 4 app registrations" {
		t.Errorf("confirmPhrase = %v, want request 4 app registrations", a.ConfirmPhrase)
	}
	if h.count(`SELECT count(*) FROM audit_entries WHERE id > $1`, before) != 0 {
		t.Error("preparing a bulk Request wrote to the audit log, want nothing until it starts")
	}

	// The Team, one they may request for; the justification; the phrase.
	why := "  Payments runs the nightly reconciliation that signs in with these.  "
	wantError(t, h.startRequest(o.blake, a, nil, why), http.StatusBadRequest, "bad_request")
	wantError(t, h.startRequest(o.blake, a, &o.ops, why), http.StatusForbidden, "forbidden")
	wantError(t, h.startRequest(o.blake, a, &o.payments, ""), http.StatusBadRequest, "bad_request")
	wantError(t, h.startRequest(o.blake, a, &o.payments, "   "), http.StatusBadRequest, "bad_request")
	wantError(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{
		TeamId: &o.payments.Id, Justification: &why, Confirm: new("request 4 app registrations for Payments"),
	}), http.StatusUnprocessableEntity, "confirmation_mismatch")
	// A Claim takes no justification.
	c := h.prepareClaim(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id}})
	wantError(t, h.call(o.avery, http.MethodPost, bulkActionPath(c.Id)+"/start", api.StartBulkActionRequest{
		TeamId: &o.payments.Id, Justification: &why,
	}), http.StatusBadRequest, "bad_request")
	if h.requestsCounted(o.orgID, o.blake.accountID) != 1 {
		t.Error("refused starts counted against the hour's Requests")
	}

	wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{
		TeamId: &o.payments.Id, Justification: &why, Confirm: new("REQUEST  4 app registrations"),
	}), http.StatusAccepted)
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND details->>'team' = 'Payments'
		AND details->>'action' = $3 AND (details->>'rows')::integer = 4`, before, audit.BulkActionStarted, string(bulk.Request)); n != 1 {
		t.Errorf("%d bulk_action.started entries naming the Team and its 4 rows, want 1", n)
	}
	// Contoso Data Export is claimed meanwhile.
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	h.runBulk(h.bulkRunner(), a.Id)

	got := h.bulkAction(o.blake, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusFinished) || got.Counts.Done != 2 || got.Counts.Failed != 0 {
		t.Fatalf("after its run: %+v, want 2 rows done", got.Counts)
	}
	if got.TeamName == nil || *got.TeamName != "Payments" {
		t.Errorf("teamName = %v, want Payments", got.TeamName)
	}
	for app, want := range map[uuid.UUID][2]string{
		o.website.Id: {"request_pending", "The Payments Team already has a pending request for it."},
		o.export.Id:  {"already_claimed", "Already claimed by Operations."},
	} {
		row := h.rowOf(o.blake, a.Id, app)
		if row.State != api.BulkActionItemState(bulk.StateSkipped) || deref(row.Reason) != want[0] || deref(row.Message) != want[1] {
			t.Errorf("%s's row: %+v, want skipped, %s", row.Name, row, want[1])
		}
	}
	for _, k := range got.Skipped {
		if (k.Reason == "request_pending" || k.Reason == "already_claimed") && !k.AsItRan {
			t.Errorf("skip %+v isn't as it ran", k)
		}
	}
	if n := h.count(`SELECT count(*) FROM claim_requests WHERE bulk_action_id = $1 AND status = 'pending' AND team_id = $2
		AND requested_by = $3 AND justification = 'Payments runs the nightly reconciliation that signs in with these.'
		AND app_registration_id IN ($4, $5)`, a.Id, o.payments.Id, o.blake.accountID, o.payroll.Id, o.hr.Id); n != 2 {
		t.Errorf("%d pending claim requests from the bulk Request, with its justification, want Payroll API's and HR Portal's", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND acting_role = 'team_owner'
		AND details->>'bulkActionId' = $3 AND (details->>'adminsEmailed')::boolean`, before, audit.ClaimRequestSubmitted, a.Id.String()); n != 2 {
		t.Errorf("%d claim_request.submitted entries as Team owner naming the bulk action, want 2", n)
	}

	// One email to each Organization admin, with the count, and none for a
	// row alone.
	requests := h.mailSince(sent, "Claim request")
	if got := recipients(requests); !slices.Equal(got, []string{"avery@contoso.example", "erin@contoso.example"}) {
		t.Fatalf("the bulk Request emailed %v, want each Organization admin once", got)
	}
	for _, m := range requests {
		if m.Subject != "Claim requests: the Payments Team wants 2 app registrations" {
			t.Errorf("subject %q, want the bulk Request's one email", m.Subject)
		}
		for _, name := range []string{"Contoso Payroll API", "Contoso HR Portal", "Payments runs the nightly reconciliation"} {
			if !strings.Contains(m.Text, name) {
				t.Errorf("the email to %s doesn't say %q:\n%s", m.To, name, m.Text)
			}
		}
		for _, name := range []string{"Contoso Data Export", "Fabrikam Website"} {
			if strings.Contains(m.Text, name) {
				t.Errorf("the email to %s names %s, which the bulk Request didn't request", m.To, name)
			}
		}
	}

	// It counted once: the single Request and the bulk one are 2.
	if n := h.requestsCounted(o.orgID, o.blake.accountID); n != 2 {
		t.Fatalf("the hour's Requests count %d, want 2: Fabrikam Website's, and the bulk Request once", n)
	}
	o.spendRequests(o.blake, 7)
	wantStatus(t, h.requestClaim(o.blake, o.build.Id, o.payments.Id, "The tenth."), http.StatusCreated)
	wantError(t, h.requestClaim(o.blake, o.crm.Id, o.payments.Id, "The eleventh."), http.StatusTooManyRequests, "claim_requests_rate_limited")
}

// TestBulkRequestCountsOnceAtomically covers the hour's budget as two bulk
// Requests start at once: with one Request left, exactly one starts, and
// the other is refused with when to try again, and starts nothing.
func TestBulkRequestCountsOnceAtomically(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	o.spendRequests(o.blake, 9)
	a := h.prepareRequest(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payroll.Id, o.hr.Id}})
	b := h.prepareRequest(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.export.Id, o.website.Id}})
	var wg sync.WaitGroup
	res := make([]*response, 2)
	for i, x := range []api.BulkAction{a, b} {
		wg.Go(func() { res[i] = h.startRequest(o.blake, x, &o.payments, "Payments runs them.") })
	}
	wg.Wait()
	statuses := []int{res[0].StatusCode, res[1].StatusCode}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{http.StatusAccepted, http.StatusTooManyRequests}) {
		t.Fatalf("two bulk Requests at once with one Request left answered %v, want one started and one refused", statuses)
	}
	for _, r := range res {
		if r.StatusCode == http.StatusTooManyRequests {
			wantError(t, r, http.StatusTooManyRequests, "claim_requests_rate_limited")
			if r.Header.Get("Retry-After") == "" {
				t.Error("no Retry-After")
			}
		}
	}
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE account_id = $1 AND action = $2 AND status = 'running'`,
		o.blake.accountID, string(bulk.Request)); n != 1 {
		t.Errorf("%d bulk Requests running, want 1", n)
	}
	if n := h.requestsCounted(o.orgID, o.blake.accountID); n != 10 {
		t.Errorf("the hour's Requests count %d, want 10", n)
	}
}

// TestBulkRequestAtTwoThousandRows covers a bulk Request with no row limit
// (D30): 2,000 claim requests, one email to the Organization admin, which
// names the first 20 and counts the rest, and one Request from the hour's
// budget (§14).
func TestBulkRequestAtTwoThousandRows(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	team := h.createTeam(avery, "contoso", "Payments")
	secret := mailSecret
	wantStatus(t, h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(&secret)), http.StatusOK)
	tenant := uuid.New()
	for _, q := range []string{
		`INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version,
			client_secret_ciphertext, write_mode, service_principal_id)
		SELECT @tenant, id, 'Contoso', gen_random_uuid(), 1, '\x00', 'tenant_wide', gen_random_uuid() FROM organizations WHERE slug = 'contoso'`,
		`INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name)
		SELECT t.organization_id, t.tenant_id, gen_random_uuid(), gen_random_uuid(), 'app ' || lpad(i::text, 4, '0')
		FROM entra_tenants t, generate_series(1, 2000) AS i WHERE t.tenant_id = @tenant`,
	} {
		if _, err := h.pool.Exec(t.Context(), q, pgx.NamedArgs{"tenant": tenant}); err != nil {
			t.Fatal(err)
		}
	}
	res := h.call(avery, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.Request), Selection: api.BulkSelection{Query: &api.AppRegistrationListQuery{}},
	})
	wantStatus(t, res, http.StatusCreated)
	a := decode[api.BulkAction](t, res)
	if a.Counts.Waiting != 2000 || a.ConfirmPhrase == nil || *a.ConfirmPhrase != "request 2,000 app registrations" {
		t.Fatalf("prepared %+v, phrase %v, want 2,000 waiting", a.Counts, a.ConfirmPhrase)
	}
	wantStatus(t, h.call(avery, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{
		TeamId: &team.Id, Justification: new("Payments runs them all."), Confirm: new("request 2000 app registrations"),
	}), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)
	if got := h.bulkAction(avery, a.Id); got.Counts.Done != 2000 {
		t.Fatalf("after its run: %+v, want 2,000 done", got.Counts)
	}
	if n := h.count(`SELECT count(*) FROM claim_requests WHERE bulk_action_id = $1 AND status = 'pending'`, a.Id); n != 2000 {
		t.Errorf("%d claim requests, want 2,000", n)
	}
	emails := h.mailSince(0, "Claim request")
	if len(emails) != 1 || emails[0].Subject != "Claim requests: the Payments Team wants 2,000 app registrations" {
		t.Fatalf("emails %v, want one to the Organization admin, about 2,000", subjects(emails))
	}
	if !strings.Contains(emails[0].Text, "app 0020") || strings.Contains(emails[0].Text, "app 0021") ||
		!strings.Contains(emails[0].Text, "\n…and 1,980 more\n") {
		t.Errorf("the email lists:\n%s\nwant the first 20, then …and 1,980 more under them", emails[0].Text)
	}
	m := membershipOf(t, h, avery)
	if n := h.requestsCounted(m.OrgID, avery.accountID); n != 1 {
		t.Errorf("the hour's Requests count %d, want the bulk Request once", n)
	}
}

// subjects are the subjects of msgs.
func subjects(msgs []mail.Message) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.Subject
	}
	return out
}

// TestBulkRequestRowsRunAsThePersonNow covers each row being requested as
// the person is as it's done: a Team owner who stops being one while it
// runs sees the rows left fail, saying so; and a Stop sends the email for
// what was requested by then, at once, and requests nothing more.
func TestBulkRequestRowsRunAsThePersonNow(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	// Dana is a Team owner too, so the Team keeps one.
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.dana.accountID, api.TeamRoleOwner), http.StatusCreated)
	a := h.prepareRequest(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payroll.Id, o.hr.Id, o.export.Id}})
	wantStatus(t, h.startRequest(o.blake, a, &o.payments, "Payments runs them."), http.StatusAccepted)
	r := h.bulkRunner()
	r.Parallel = 1
	var once sync.Once
	r.BeforeRow = func(position int) {
		if position > 1 {
			once.Do(func() {
				h.exec(`UPDATE team_members SET role = 'member' WHERE team_id = $1 AND account_id = $2`, o.payments.Id, o.blake.accountID)
			})
		}
	}
	h.runBulk(r, a.Id)
	got := h.bulkAction(o.blake, a.Id)
	if got.Counts.Done != 1 || got.Counts.Failed != 2 {
		t.Fatalf("after Blake stopped being a Team owner midway: %+v, want 1 row done and 2 failed", got.Counts)
	}
	for _, it := range h.bulkItems(o.blake, a.Id, "failed", 25) {
		if !strings.Contains(deref(it.Message), "no longer a Team owner of the Payments Team") {
			t.Errorf("%s's row says %q, want that the person is no longer a Team owner", it.Name, deref(it.Message))
		}
	}

	// Stopped after its first row: the email for that one goes as Stop
	// does, alone, and the rest request nothing.
	h.exec(`UPDATE team_members SET role = 'owner' WHERE team_id = $1 AND account_id = $2`, o.payments.Id, o.blake.accountID)
	h.deliverAll()
	sent := len(h.mail.Sent())
	b := h.prepareRequest(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id, o.crm.Id, o.website.Id}})
	wantStatus(t, h.startRequest(o.blake, b, &o.payments, "Payments runs them."), http.StatusAccepted)
	r = h.bulkRunner()
	r.Parallel = 1
	r.BeforeRow = func(position int) {
		if position == 2 {
			wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(b.Id)+"/stop", nil), http.StatusOK)
		}
	}
	h.runBulk(r, b.Id)
	got = h.bulkAction(o.blake, b.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusStopped) || got.Counts.Done != 1 || got.Counts.NotStarted != 2 {
		t.Fatalf("stopped after its first row: %+v, want 1 done and 2 not started", got.Counts)
	}
	emails := h.mailSince(sent, "Claim request")
	if got := subjects(emails); !slices.Equal(got, []string{"Claim request: the Payments Team wants Contoso Build Pipeline"}) {
		t.Errorf("the stopped bulk Request emailed %v, want the one row it requested", got)
	}
	if n := h.count(`SELECT count(*) FROM claim_requests WHERE bulk_action_id = $1`, b.Id); n != 1 {
		t.Errorf("%d claim requests from the stopped bulk Request, want 1", n)
	}
}

// TestBulkClaimEmailsEachTeamOnce covers a bulk Claim's emails (§8.7): it
// emails each Team whose pending requests it decided once, however many of
// theirs it decided, naming only that Team's own; one it decided one of
// gets the email one Claim sends; and nothing goes until it ends.
func TestBulkClaimEmailsEachTeamOnce(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	platform := h.createTeam(o.avery, "contoso", "Platform")
	for _, app := range []uuid.UUID{o.payroll.Id, o.export.Id, o.website.Id} {
		wantStatus(t, h.requestClaim(o.dana, app, o.ops.Id, "Operations runs it."), http.StatusCreated)
	}
	wantStatus(t, h.requestClaim(o.blake, o.hr.Id, o.payments.Id, "Payments runs it."), http.StatusCreated)
	h.deliverAll()
	sent := len(h.mail.Sent())

	a := h.prepareClaim(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{o.payroll.Id, o.export.Id, o.website.Id, o.hr.Id}})
	wantStatus(t, h.startClaim(o.avery, a, &platform), http.StatusAccepted)
	r := h.bulkRunner()
	r.Parallel = 1
	r.BeforeRow = func(position int) {
		if position == 4 {
			// Three rows in, none of their emails has gone.
			if got := h.mailSince(sent, "Claim request"); len(got) != 0 {
				t.Errorf("emails went before the bulk Claim ended: %v", subjects(got))
			}
		}
	}
	h.runBulk(r, a.Id)
	if got := h.bulkAction(o.avery, a.Id); got.Counts.Done != 4 {
		t.Fatalf("after its run: %+v, want 4 claimed", got.Counts)
	}
	emails := h.mailSince(sent, "Claim request")
	byTo := map[string][]mail.Message{}
	for _, m := range emails {
		byTo[strings.ToLower(m.To)] = append(byTo[strings.ToLower(m.To)], m)
	}
	if len(emails) != 2 || len(byTo["dana@fabrikam.example"]) != 1 || len(byTo["blake@contoso.example"]) != 1 {
		t.Fatalf("the bulk Claim emailed %v, want one email to each Team's owner", subjects(emails))
	}
	ops := byTo["dana@fabrikam.example"][0]
	if ops.Subject != "Claim requests denied: 3 app registrations for the Operations Team" {
		t.Errorf("Operations' subject %q", ops.Subject)
	}
	for _, want := range []string{"Contoso Payroll API", "Contoso Data Export", "Fabrikam Website", "The Platform Team claimed these 3 app registrations"} {
		if !strings.Contains(ops.Text, want) {
			t.Errorf("Operations' email doesn't say %q:\n%s", want, ops.Text)
		}
	}
	payments := byTo["blake@contoso.example"][0]
	if payments.Subject != "Claim request denied: Contoso HR Portal" {
		t.Errorf("Payments' subject %q, want one Claim's", payments.Subject)
	}
	// Neither names the other Team, nor what only the other Team asked for.
	for _, leak := range []string{"Payments", "Contoso HR Portal"} {
		if strings.Contains(ops.Text, leak) || strings.Contains(ops.HTML, leak) {
			t.Errorf("Operations' email names %q", leak)
		}
	}
	for _, leak := range []string{"Operations", "Contoso Payroll API", "Contoso Data Export", "Fabrikam Website"} {
		if strings.Contains(payments.Text, leak) || strings.Contains(payments.HTML, leak) {
			t.Errorf("Payments' email names %q", leak)
		}
	}
	// Each decision is audited on its own, as one Claim's are.
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND (details->>'automatic')::boolean`, audit.ClaimRequestDenied); n != 4 {
		t.Errorf("%d claim requests denied automatically, want 4", n)
	}
	// Ending again sends nothing more.
	h.exec(`UPDATE bulk_actions SET status = 'running', ended_at = NULL WHERE id = $1`, a.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	if got := h.mailSince(sent, "Claim request"); len(got) != 2 {
		t.Errorf("ending again emailed %v, want nothing more", subjects(got))
	}
}

// TestBulkRequestMigrationGoesDownAndUp covers migration 00073 going down
// and up again on a database with a bulk Request, a bulk Claim, the claim
// requests the Request submitted and an email a bulk action holds: going
// down deletes the Request, which earlier versions don't know, and keeps
// the Claim and the claim requests.
func TestBulkRequestMigrationGoesDownAndUp(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	a := h.prepareRequest(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payroll.Id, o.hr.Id}})
	wantStatus(t, h.startRequest(o.blake, a, &o.payments, "Payments runs them."), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)
	wantStatus(t, h.requestClaim(o.dana, o.export.Id, o.ops.Id, "Operations runs it."), http.StatusCreated)
	c := h.prepareClaim(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{o.export.Id, o.website.Id}})
	wantStatus(t, h.startClaim(o.avery, c, &o.payments), http.StatusAccepted)
	// The Claim, still running, holds an email.
	h.exec(`INSERT INTO notification_events (organization_id, kind, data, to_team_owners_of, bulk_action_id, held)
		VALUES ($1, 'claim_request_decided', '{}', $2, $3, true)`, o.orgID, o.ops.Id, c.Id)
	sqlDB := stdlib.OpenDBFromPool(h.db.Owner)
	defer func() { _ = sqlDB.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []func() error{
		func() error { _, err := p.DownTo(t.Context(), 72); return err },
		func() error { _, err := p.UpTo(t.Context(), 73); return err },
		func() error { _, err := p.DownTo(t.Context(), 72); return err },
		func() error { _, err := p.Up(t.Context()); return err },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	regrant(h)
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE action = $1`, string(bulk.Request)); n != 0 {
		t.Errorf("%d bulk Requests kept across going down, want none", n)
	}
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE action = $1`, string(bulk.Claim)); n != 1 {
		t.Errorf("%d bulk Claims kept across the migration, want 1", n)
	}
	if n := h.count(`SELECT count(*) FROM claim_requests WHERE app_registration_id IN ($1, $2) AND status = 'pending'`,
		o.payroll.Id, o.hr.Id); n != 2 {
		t.Errorf("%d of the bulk Request's claim requests kept, want 2: what it did stays", n)
	}
	// A bulk Request works after going up again.
	b := h.prepareRequest(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id}})
	wantStatus(t, h.startRequest(o.blake, b, &o.payments, "Payments runs it."), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), b.Id)
	if got := h.bulkAction(o.blake, b.Id); got.Counts.Done != 1 {
		t.Errorf("after the migration: %+v", got.Counts)
	}
}
