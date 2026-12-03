package httpapi_test

// Approve, Deny and Cancel, in bulk (bulk-actions.md slice 6):
// requests.approve and requests.deny decide each request on To decide, a
// claim request or a Membership request, as one Approve or Deny would, with
// one reason; requests.cancel withdraws each of the person's own, from
// Yours. Each Team's owners get one email about their Team's claim
// requests, and each person who asked to join, one about theirs, once it
// ends (§8.7).

import (
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/migrations"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// prepareDecide prepares, as b, a bulk action on requests of sel, and fails
// the test unless it's prepared.
func (h *harness) prepareDecide(b *browser, action bulk.Action, sel api.BulkSelection) api.BulkAction {
	h.t.Helper()
	res := h.call(b, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{Action: api.BulkActionName(action), Selection: sel})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.BulkAction](h.t, res)
}

// startDecide starts, as b, bulk action a with its own phrase and reason,
// if it's given one.
func (h *harness) startDecide(b *browser, a api.BulkAction, reason string) *response {
	h.t.Helper()
	req := api.StartBulkActionRequest{Confirm: a.ConfirmPhrase}
	if reason != "" {
		req.Reason = &reason
	}
	return h.call(b, http.MethodPost, bulkActionPath(a.Id)+"/start", req)
}

// tabQuery is the Requests view's tab, as a selection of all that match.
func tabQuery(tab api.RequestTab) api.BulkSelection {
	return api.BulkSelection{RequestQuery: &api.RequestListQuery{Tab: &tab}}
}

// requestID is the ID of the request just submitted.
func requestID(t *testing.T, res *response, kind string) uuid.UUID {
	t.Helper()
	wantStatus(t, res, http.StatusCreated)
	if kind == "membership" {
		return decode[api.MembershipRequest](t, res).Id
	}
	return decode[api.ClaimRequest](t, res).Id
}

// byRecipient groups messages by their lowercased recipient.
func byRecipient(msgs []mail.Message) map[string][]mail.Message {
	out := map[string][]mail.Message{}
	for _, m := range msgs {
		out[strings.ToLower(m.To)] = append(out[strings.ToLower(m.To)], m)
	}
	return out
}

// TestBulkApproveClaimRequests covers an Organization admin approving every
// claim request on To decide: each is approved as one Approve would be,
// claiming its app registration for its Team with the reason, audited with
// the bulk action's ID; a request another approval in the same bulk action
// denied first is skipped as it ran, saying so; and each Team's owners get
// one email for the approvals of their Team's requests, once it ends,
// naming neither another Team's requests nor its app registrations.
func TestBulkApproveClaimRequests(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	paymentsPayroll := requestID(t, h.requestClaim(o.blake, o.payroll.Id, o.payments.Id, "Payments runs payroll."), "claim")
	requestID(t, h.requestClaim(o.blake, o.hr.Id, o.payments.Id, "Payments runs HR."), "claim")
	requestID(t, h.requestClaim(o.dana, o.export.Id, o.ops.Id, "Operations runs exports."), "claim")
	requestID(t, h.requestClaim(o.dana, o.website.Id, o.ops.Id, "Operations runs the website."), "claim")
	opsPayroll := requestID(t, h.requestClaim(o.dana, o.payroll.Id, o.ops.Id, "Operations runs payroll too."), "claim")
	// A Membership request, which a claim requests' filter leaves out.
	wantStatus(t, h.askToJoin(o.gale, o.payments.Id, ""), http.StatusCreated)
	h.deliverAll()
	sent := len(h.mail.Sent())
	before := h.lastAuditID()

	kind := api.Claim
	tab := api.RequestTabDecide
	a := h.prepareDecide(o.avery, bulk.Approve, api.BulkSelection{RequestQuery: &api.RequestListQuery{Tab: &tab, Kind: &kind}})
	if a.Counts.Total != 5 || a.Counts.Waiting != 5 || a.Counts.Skipped != 0 || a.EstimatedSeconds != 0 {
		t.Fatalf("prepared %+v, want the 5 claim requests to decide", a.Counts)
	}
	if a.ConfirmPhrase == nil || *a.ConfirmPhrase != "approve 5 requests" {
		t.Errorf("confirmPhrase = %v, want approve 5 requests", a.ConfirmPhrase)
	}
	if a.WaitingRequests == nil || a.WaitingRequests.Claim != 5 || a.WaitingRequests.Membership != 0 {
		t.Errorf("waitingRequests = %+v, want 5 claim requests", a.WaitingRequests)
	}
	if a.Selection.RequestQuery == nil || a.Selection.RequestQuery.Kind == nil || *a.Selection.RequestQuery.Kind != api.Claim {
		t.Errorf("selection = %+v, want the requestQuery it came from", a.Selection)
	}
	names := []string{}
	for _, it := range h.bulkItems(o.avery, a.Id, "", 25) {
		names = append(names, it.Name)
		if it.ObjectKind == nil || *it.ObjectKind != api.Claim {
			t.Errorf("%s: objectKind %v, want claim", it.Name, it.ObjectKind)
		}
	}
	if !slices.Equal(names, []string{
		"Contoso Payroll API, for the Payments Team", "Contoso HR Portal, for the Payments Team",
		"Contoso Data Export, for the Operations Team", "Fabrikam Website, for the Operations Team",
		"Contoso Payroll API, for the Operations Team",
	}) {
		t.Errorf("rows %q, want To decide's, oldest first, each by its app registration and Team", names)
	}
	if h.count(`SELECT count(*) FROM audit_entries WHERE id > $1`, before) != 0 {
		t.Error("preparing wrote to the audit log, want nothing until it starts")
	}

	// The phrase; no Team.
	wantError(t, h.call(o.avery, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{
		Confirm: new("deny 5 requests"),
	}), http.StatusUnprocessableEntity, "confirmation_mismatch")
	wantError(t, h.call(o.avery, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{
		Confirm: a.ConfirmPhrase, TeamId: &o.payments.Id,
	}), http.StatusBadRequest, "bad_request")
	wantStatus(t, h.call(o.avery, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{
		Confirm: new("APPROVE  5 requests"), Reason: new("  Reviewed in the November ownership review.  "),
	}), http.StatusAccepted)

	r := h.bulkRunner()
	r.Parallel = 1
	r.BeforeRow = func(position int) {
		if position == 5 {
			if got := h.mailSince(sent, "Claim request"); len(got) != 0 {
				t.Errorf("emails went before the bulk Approve ended: %v", subjects(got))
			}
		}
	}
	h.runBulk(r, a.Id)
	got := h.bulkAction(o.avery, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusFinished) || got.Counts.Done != 4 || got.Counts.Skipped != 1 || got.Counts.Failed != 0 {
		t.Fatalf("after its run: %+v, want 4 approved and Operations' Payroll API request skipped", got.Counts)
	}
	h.wantDecidedMarked(a.Id, 4)
	row := h.rowOf(o.avery, a.Id, opsPayroll)
	if row.State != api.BulkActionItemState(bulk.StateSkipped) || row.Reason == nil || *row.Reason != "not_pending" || row.Message == nil ||
		*row.Message != "Already denied by Avery Operator. An Organization admin approved the Payments Team's claim request for this app registration." {
		t.Errorf("Operations' Payroll API row: %+v %v, want skipped as it ran, saying who decided it and why", row, row.Message)
	}
	if done := h.rowOf(o.avery, a.Id, paymentsPayroll); done.Message == nil || *done.Message != "Approved." {
		t.Errorf("Payments' Payroll API row says %v, want Approved.", done.Message)
	}
	for app, team := range map[uuid.UUID]string{o.payroll.Id: "Payments", o.hr.Id: "Payments", o.export.Id: "Operations", o.website.Id: "Operations"} {
		if by := o.claimedBy(app); by != team {
			t.Errorf("%s claimed by %q, want %s", app, by, team)
		}
	}
	// One Approve's audit entries, with the bulk action's ID and the reason.
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND details->>'bulkActionId' = $3
		AND details->>'reason' = 'Reviewed in the November ownership review.' AND NOT (details->>'automatic')::boolean`,
		before, audit.ClaimRequestApproved, a.Id.String()); n != 4 {
		t.Errorf("%d claim_request.approved entries with the bulk action's ID and its reason, want 4", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND details->>'bulkActionId' = $3`,
		before, audit.AppRegistrationClaimed, a.Id.String()); n != 4 {
		t.Errorf("%d app_registration.claimed entries with the bulk action's ID, want 4", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND details->>'bulkActionId' = $3
		AND (details->>'automatic')::boolean`, before, audit.ClaimRequestDenied, a.Id.String()); n != 1 {
		t.Errorf("%d claim requests denied automatically with the bulk action's ID, want 1", n)
	}
	// The Membership request wasn't selected.
	if n := h.count(`SELECT count(*) FROM membership_requests WHERE status = 'pending'`); n != 1 {
		t.Errorf("%d Membership requests pending, want Gale's still", n)
	}

	// Payments' owner gets one email for both approvals. Operations' owner
	// gets one for its two approvals, and one for its request that
	// Payments' approval denied, as they say different things (§8.11).
	emails := byRecipient(h.mailSince(sent, "Claim request"))
	if len(emails) != 2 || len(emails["blake@contoso.example"]) != 1 || len(emails["dana@fabrikam.example"]) != 2 {
		t.Fatalf("emailed %v, want one to Payments' owner and two to Operations'", emails)
	}
	payments := emails["blake@contoso.example"][0]
	if payments.Subject != "Claim requests approved: 2 app registrations for the Payments Team" {
		t.Errorf("Payments' subject %q", payments.Subject)
	}
	for _, want := range []string{"Contoso Payroll API", "Contoso HR Portal", "Avery Operator approved", "Reviewed in the November ownership review."} {
		if !strings.Contains(payments.Text, want) {
			t.Errorf("Payments' email doesn't say %q:\n%s", want, payments.Text)
		}
	}
	for _, leak := range []string{"Operations", "Contoso Data Export", "Fabrikam Website"} {
		if strings.Contains(payments.Text, leak) || strings.Contains(payments.HTML, leak) {
			t.Errorf("Payments' email names %q, which isn't its own", leak)
		}
	}
	var opsSubjects []string
	for _, m := range emails["dana@fabrikam.example"] {
		opsSubjects = append(opsSubjects, m.Subject)
		for _, leak := range []string{"Contoso HR Portal"} {
			if strings.Contains(m.Text, leak) || strings.Contains(m.HTML, leak) {
				t.Errorf("Operations' email %q names %q, which isn't its own", m.Subject, leak)
			}
		}
	}
	slices.Sort(opsSubjects)
	if !slices.Equal(opsSubjects, []string{
		"Claim request denied: Contoso Payroll API", "Claim requests approved: 2 app registrations for the Operations Team",
	}) {
		t.Errorf("Operations' subjects %q", opsSubjects)
	}
	// Ending again sends nothing more.
	h.exec(`UPDATE bulk_actions SET status = 'running', ended_at = NULL WHERE id = $1`, a.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	if got := h.mailSince(sent, "Claim request"); len(got) != 3 {
		t.Errorf("ending again emailed %v, want nothing more", subjects(got))
	}
}

// TestBulkDenyMembershipRequests covers a Team owner denying the
// Membership requests on their To decide, with one reason: each is denied
// as one Deny would be, and each person who asked gets one email about
// theirs, once it ends.
func TestBulkDenyMembershipRequests(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	hana := h.browserFor(h.seedAccount("contoso", "Hana Hopeful", "hana@contoso.example", ""))
	wantStatus(t, h.askToJoin(o.gale, o.payments.Id, "I'm on call for payroll."), http.StatusCreated)
	wantStatus(t, h.askToJoin(hana, o.payments.Id, ""), http.StatusCreated)
	// To join Operations, which Blake doesn't own, so isn't his to decide.
	wantStatus(t, h.askToJoin(hana, o.ops.Id, ""), http.StatusCreated)
	h.deliverAll()
	sent := len(h.mail.Sent())

	a := h.prepareDecide(o.blake, bulk.Deny, tabQuery(api.RequestTabDecide))
	if a.Counts.Total != 2 || a.Counts.Waiting != 2 || a.ConfirmPhrase == nil || *a.ConfirmPhrase != "deny 2 requests" {
		t.Fatalf("prepared %+v %v, want the 2 to join Payments", a.Counts, a.ConfirmPhrase)
	}
	if a.WaitingRequests == nil || a.WaitingRequests.Membership != 2 || a.WaitingRequests.Claim != 0 {
		t.Errorf("waitingRequests = %+v, want 2 Membership requests", a.WaitingRequests)
	}
	names := []string{}
	for _, it := range h.bulkItems(o.blake, a.Id, "", 25) {
		names = append(names, it.Name)
	}
	if !slices.Equal(names, []string{"Gale Nobody, to join the Payments Team", "Hana Hopeful, to join the Payments Team"}) {
		t.Errorf("rows %q, want each by who asked and the Team", names)
	}
	wantStatus(t, h.startDecide(o.blake, a, "The Payments Team is full this quarter."), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)
	if got := h.bulkAction(o.blake, a.Id); got.Counts.Done != 2 {
		t.Fatalf("after its run: %+v, want both denied", got.Counts)
	}
	h.wantDecidedMarked(a.Id, 2)
	if n := h.count(`SELECT count(*) FROM membership_requests WHERE status = 'denied' AND reason = 'The Payments Team is full this quarter.'`); n != 2 {
		t.Errorf("%d denied with the reason, want 2", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND details->>'bulkActionId' = $2`,
		audit.MembershipRequestDenied, a.Id.String()); n != 2 {
		t.Errorf("%d membership_request.denied entries with the bulk action's ID, want 2", n)
	}
	emails := byRecipient(h.mailSince(sent, "Your request to join"))
	if len(emails) != 2 || len(emails["gale@contoso.example"]) != 1 || len(emails["hana@contoso.example"]) != 1 {
		t.Fatalf("emailed %v, want one to each person who asked", emails)
	}
	if m := emails["hana@contoso.example"][0]; m.Subject != "Your request to join the Payments Team was denied" ||
		strings.Contains(m.Text, "Gale") || strings.Contains(m.Text, "Operations") {
		t.Errorf("Hana's email: %q\n%s", m.Subject, m.Text)
	}
	// Hana's request to join Operations is still pending.
	if n := h.count(`SELECT count(*) FROM membership_requests WHERE status = 'pending' AND team_name = 'Operations'`); n != 1 {
		t.Errorf("%d pending to join Operations, want Hana's", n)
	}
}

// TestBulkDecideSkipsWithReasons covers the rows preparing skips, each
// with the reason one decision by the person would give now, and a
// selection by ID never reaching a request they can't see.
func TestBulkDecideSkipsWithReasons(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	paymentsPayroll := requestID(t, h.requestClaim(o.blake, o.payroll.Id, o.payments.Id, "Payments runs payroll."), "claim")
	opsExport := requestID(t, h.requestClaim(o.dana, o.export.Id, o.ops.Id, "Operations runs exports."), "claim")
	galeJoin := requestID(t, h.askToJoin(o.gale, o.payments.Id, ""), "membership")
	galeOps := requestID(t, h.askToJoin(o.gale, o.ops.Id, ""), "membership")
	decided := h.seedRequest(seededRequest{org: o.orgID, team: &o.payments.Id, teamName: "Payments", by: &o.erin.accountID,
		status: "denied", at: time.Now().Add(-time.Hour), decidedBy: &o.avery.accountID, membership: true})

	// Blake, a Team owner who isn't an Organization admin, approving by ID:
	// Payments' claim request isn't his to decide; the decided one says
	// how it was decided; Gale's to join Payments waits. Operations'
	// requests, which he can't see, aren't selected at all.
	a := h.prepareDecide(o.blake, bulk.Approve, api.BulkSelection{Ids: &[]uuid.UUID{paymentsPayroll, opsExport, galeJoin, galeOps, decided}})
	if a.Counts.Total != 3 || a.Counts.Waiting != 1 || a.Counts.Skipped != 2 {
		t.Fatalf("prepared %+v, want 3 rows: Gale's to join Payments waiting, 2 skipped", a.Counts)
	}
	skips := skipsOf(a)
	if skips["not_decider: Only Organization admins can approve or deny claim requests."] != 1 ||
		skips["not_pending: Already denied by Avery Operator."] != 1 {
		t.Errorf("skipped %v", skips)
	}
	if a.ConfirmPhrase != nil {
		t.Errorf("one row asks for phrase %q, want none", *a.ConfirmPhrase)
	}
	for _, it := range h.bulkItems(o.blake, a.Id, "", 25) {
		if it.ObjectId == opsExport || it.ObjectId == galeOps || strings.Contains(it.Name, "Operations") {
			t.Errorf("a row names what Blake can't see: %+v", it)
		}
	}
	// Only what he can't see: 404, as for anything not his.
	wantError(t, h.call(o.blake, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{
		Action: api.RequestsApprove, Selection: api.BulkSelection{Ids: &[]uuid.UUID{opsExport, galeOps}},
	}), http.StatusNotFound, "not_found")

	// An Organization admin's own Membership request, from before they were
	// one, is someone else's to decide.
	h.exec(`UPDATE organization_members SET role = 'admin' WHERE account_id = $1`, o.gale.accountID)
	a = h.prepareDecide(o.gale, bulk.Approve, api.BulkSelection{Ids: &[]uuid.UUID{galeOps, opsExport}})
	if got := skipsOf(a); got["own_request: You asked to join, so one of the Team's Team owners or another Organization admin decides it."] != 1 ||
		a.Counts.Waiting != 1 {
		t.Errorf("Gale's own: %v %+v", got, a.Counts)
	}
	h.exec(`UPDATE organization_members SET role = 'member' WHERE account_id = $1`, o.gale.accountID)

	// Approving a claim request checks its app registration as one Approve
	// does; denying it doesn't.
	h.exec(`UPDATE app_registrations SET deleted_in_entra_at = now() WHERE id = $1`, o.export.Id)
	a = h.prepareDecide(o.avery, bulk.Approve, api.BulkSelection{Ids: &[]uuid.UUID{opsExport, paymentsPayroll}})
	if got := skipsOf(a); got["deleted_in_entra: Deleted in Entra."] != 1 || a.Counts.Waiting != 1 {
		t.Errorf("approving one deleted in Entra: %v %+v", got, a.Counts)
	}
	a = h.prepareDecide(o.avery, bulk.Deny, api.BulkSelection{Ids: &[]uuid.UUID{opsExport, paymentsPayroll}})
	if a.Counts.Waiting != 2 {
		t.Errorf("denying one deleted in Entra: %+v, want both waiting", a.Counts)
	}

	// Cancel: only the person's own. Avery, an Organization admin, sees
	// Blake's, and may not cancel it.
	averys := requestID(t, h.requestClaim(o.avery, o.build.Id, o.payments.Id, "Payments builds it."), "claim")
	a = h.prepareDecide(o.avery, bulk.Cancel, api.BulkSelection{Ids: &[]uuid.UUID{averys, paymentsPayroll, decided}})
	if got := skipsOf(a); got["not_requester: Only the person who asked can cancel it."] != 1 ||
		got["not_pending: Already denied by Avery Operator."] != 1 || a.Counts.Waiting != 1 {
		t.Errorf("Avery cancelling: %v %+v", got, a.Counts)
	}

	// A selection's own list: an Approve's is To decide, a Cancel's Yours.
	for action, tab := range map[api.BulkActionName]api.RequestTab{
		api.RequestsApprove: api.RequestTabYours, api.RequestsDeny: api.RequestTabDecided, api.RequestsCancel: api.RequestTabDecide,
	} {
		wantError(t, h.call(o.avery, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{
			Action: action, Selection: tabQuery(tab),
		}), http.StatusBadRequest, "bad_request")
	}
	// Nor an app registration list's query, or a Requests query for an app
	// registration action.
	wantError(t, h.call(o.avery, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{
		Action: api.RequestsApprove, Selection: api.BulkSelection{Query: &api.AppRegistrationListQuery{}},
	}), http.StatusBadRequest, "bad_request")
	wantError(t, h.call(o.avery, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{
		Action: api.AppRegistrationsClaim, Selection: tabQuery(api.RequestTabDecide),
	}), http.StatusBadRequest, "bad_request")
	// A reason is only an Approve's or a Deny's.
	c := h.prepareDecide(o.blake, bulk.Cancel, tabQuery(api.RequestTabYours))
	wantError(t, h.call(o.blake, http.MethodPost, bulkActionPath(c.Id)+"/start", api.StartBulkActionRequest{
		Confirm: c.ConfirmPhrase, Reason: new("Changed my mind."),
	}), http.StatusBadRequest, "bad_request")
}

// TestBulkRequestSelectionIsTheTab: a selection of all that match on a tab
// of the Requests view is exactly the tab's rows, in its order, for each
// viewer, filter and search, as GET requests pages them; except leaves rows
// out; and another Organization's requests are never selected.
func TestBulkRequestSelectionIsTheTab(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	at := time.Now().Add(-48 * time.Hour)
	seed := func(r seededRequest) uuid.UUID {
		r.org, at = o.orgID, at.Add(time.Minute)
		r.at = at
		return h.seedRequest(r)
	}
	for _, app := range []api.AppRegistration{o.payroll, o.hr, o.build} {
		seed(seededRequest{app: &app.Id, team: &o.payments.Id, teamName: "Payments", by: &o.blake.accountID})
	}
	for _, app := range []api.AppRegistration{o.export, o.website, o.payroll} {
		seed(seededRequest{app: &app.Id, team: &o.ops.Id, teamName: "Operations", by: &o.dana.accountID})
	}
	seed(seededRequest{app: &o.crm.Id, team: &o.payments.Id, teamName: "Payments", by: &o.avery.accountID})
	seed(seededRequest{team: &o.payments.Id, teamName: "Payments", by: &o.gale.accountID, membership: true})
	seed(seededRequest{team: &o.ops.Id, teamName: "Operations", by: &o.gale.accountID, membership: true})
	seed(seededRequest{team: &o.ops.Id, teamName: "Operations", by: &o.erin.accountID, membership: true})
	seed(seededRequest{app: &o.hr.Id, team: &o.ops.Id, teamName: "Operations", by: &o.dana.accountID, status: "denied",
		decidedBy: &o.avery.accountID})
	// Another Organization's, which no selection reaches.
	other := h.seedRequest(seededRequest{org: o.fabrikam, team: &o.fabrikamPayments, teamName: "Payments", by: &o.frank.accountID,
		membership: true, at: at})

	viewers := map[string]*browser{"avery": o.avery, "blake": o.blake, "dana": o.dana, "erin": o.erin, "gale": o.gale}
	queries := []string{"", "kind=claim", "kind=membership", "teamId=" + o.payments.Id.String(), "q=payroll", "q=gale", "q=operations+payroll"}
	for name, b := range viewers {
		for action, tab := range map[bulk.Action]api.RequestTab{bulk.Approve: api.RequestTabDecide, bulk.Cancel: api.RequestTabYours} {
			for _, q := range queries {
				query := "tab=" + string(tab) + "&limit=2"
				if q != "" {
					query += "&" + q
				}
				rows, total := h.allRequests(b, "contoso", query)
				var listed []string
				for _, r := range rows {
					listed = append(listed, requestKey(r))
				}
				rq := api.RequestListQuery{Tab: &tab}
				for _, part := range strings.Split(q, "&") {
					k, v, _ := strings.Cut(part, "=")
					switch k {
					case "kind":
						rq.Kind = new(api.RequestKind(v))
					case "teamId":
						rq.TeamId = new(uuid.MustParse(v))
					case "q":
						rq.Q = new(strings.ReplaceAll(v, "+", " "))
					}
				}
				a := h.prepareDecide(b, action, api.BulkSelection{RequestQuery: &rq})
				if a.Counts.Total != total {
					t.Errorf("%s %s %q: selected %d, the tab totals %d", name, action, q, a.Counts.Total, total)
				}
				var selected []string
				for i, it := range h.bulkItems(b, a.Id, "", 3) {
					if it.Position != i+1 {
						t.Errorf("%s %s %q: row %d has position %d", name, action, q, i+1, it.Position)
					}
					if it.ObjectKind == nil {
						t.Fatalf("%s %s %q: a row without its kind", name, action, q)
					}
					selected = append(selected, string(*it.ObjectKind)+":"+it.ObjectId.String())
					if it.ObjectId == other {
						t.Errorf("%s %s %q: selected another Organization's request", name, action, q)
					}
				}
				if !slices.Equal(selected, listed) {
					t.Errorf("%s %s %q: selected %v, want the tab's %v, in its order", name, action, q, selected, listed)
				}
			}
		}
	}

	// Except leaves rows out.
	all, total := h.allRequests(o.avery, "contoso", "tab=decide")
	first := all[0]
	firstID := first.ClaimRequest.Id
	a := h.prepareDecide(o.avery, bulk.Approve, api.BulkSelection{RequestQuery: tabQuery(api.RequestTabDecide).RequestQuery, Except: &[]uuid.UUID{firstID}})
	if a.Counts.Total != total-1 {
		t.Errorf("all but the first: %d rows, want %d", a.Counts.Total, total-1)
	}
	// By ID: only the Organization's.
	wantError(t, h.call(o.avery, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{
		Action: api.RequestsApprove, Selection: api.BulkSelection{Ids: &[]uuid.UUID{other, uuid.New()}},
	}), http.StatusNotFound, "not_found")
	a = h.prepareDecide(o.avery, bulk.Approve, api.BulkSelection{Ids: &[]uuid.UUID{other, firstID}})
	if items := h.bulkItems(o.avery, a.Id, "", 25); len(items) != 1 || items[0].ObjectId != firstID {
		t.Errorf("IDs of another Organization's and this one's: %v, want this one's only", items)
	}
}

// TestBulkDecideRowsRunAsThePersonNow: each row is decided as the person
// as they are when it's done. Someone no longer an Organization admin, or
// no longer the Team's Team owner, sees the rows left fail, saying why; and
// a request decided meanwhile is skipped as it ran, saying how.
func TestBulkDecideRowsRunAsThePersonNow(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	payroll := requestID(t, h.requestClaim(o.blake, o.payroll.Id, o.payments.Id, "Payments runs payroll."), "claim")
	hr := requestID(t, h.requestClaim(o.blake, o.hr.Id, o.payments.Id, "Payments runs HR."), "claim")
	a := h.prepareDecide(o.avery, bulk.Approve, api.BulkSelection{Ids: &[]uuid.UUID{payroll, hr}})
	wantStatus(t, h.startDecide(o.avery, a, ""), http.StatusAccepted)
	// Payroll is denied on its own meanwhile.
	wantStatus(t, h.call(o.avery, http.MethodPost, "/api/v1/orgs/contoso/claim-requests/"+payroll.String()+"/deny", api.DecideClaimRequestRequest{}),
		http.StatusOK)
	// And Avery is no longer an Organization admin by the time HR's turn
	// comes; Erin is, so the Organization keeps one.
	h.exec(`UPDATE organization_members SET role = 'admin' WHERE account_id = $1`, o.erin.accountID)
	r := h.bulkRunner()
	r.Parallel = 1
	r.BeforeRow = func(position int) {
		if position == 2 {
			h.exec(`UPDATE organization_members SET role = 'member' WHERE account_id = $1`, o.avery.accountID)
		}
	}
	h.runBulk(r, a.Id)
	if row := h.rowOf(o.avery, a.Id, payroll); row.State != api.BulkActionItemState(bulk.StateSkipped) || row.Message == nil ||
		*row.Message != "Already denied by Avery Operator." {
		t.Errorf("Payroll's row: %+v %v, want skipped as it ran", row, row.Message)
	}
	if row := h.rowOf(o.avery, a.Id, hr); row.State != api.BulkActionItemState(bulk.StateFailed) || row.Message == nil ||
		*row.Message != "The person who started this bulk action is no longer an Organization admin, so Lookout left it." {
		t.Errorf("HR's row: %+v %v, want failed, saying why", row, row.Message)
	}
	if n := h.count(`SELECT count(*) FROM claim_requests WHERE id = $1 AND status = 'pending'`, hr); n != 1 {
		t.Error("HR's request was decided by someone who no longer may")
	}

	// A Team owner who stops being one.
	wantStatus(t, h.askToJoin(o.gale, o.payments.Id, ""), http.StatusCreated)
	b := h.prepareDecide(o.blake, bulk.Approve, tabQuery(api.RequestTabDecide))
	wantStatus(t, h.startDecide(o.blake, b, ""), http.StatusAccepted)
	h.exec(`UPDATE team_members SET role = 'owner' WHERE team_id = $1 AND account_id = $2`, o.payments.Id, o.erin.accountID)
	h.exec(`UPDATE team_members SET role = 'member' WHERE team_id = $1 AND account_id = $2`, o.payments.Id, o.blake.accountID)
	h.runBulk(h.bulkRunner(), b.Id)
	items := h.bulkItems(o.blake, b.Id, "", 25)
	if len(items) != 1 || items[0].State != api.BulkActionItemState(bulk.StateFailed) || items[0].Message == nil ||
		*items[0].Message != "The person who started this bulk action is no longer a Team owner of its Team or an Organization admin, so Lookout left it." {
		t.Errorf("Blake's row: %+v", items)
	}
	if n := h.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND account_id = $2`, o.payments.Id, o.gale.accountID); n != 0 {
		t.Error("Gale joined Payments, approved by someone who no longer may")
	}
}

// TestBulkCancel covers a person cancelling their own pending requests of
// both kinds, from Yours: each is cancelled as one Cancel would be, emailing
// no one; Stop leaves the rest not started; and done rows are found done
// after a crash, not done twice.
func TestBulkCancel(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	payroll := requestID(t, h.requestClaim(o.blake, o.payroll.Id, o.payments.Id, "Payments runs payroll."), "claim")
	hr := requestID(t, h.requestClaim(o.blake, o.hr.Id, o.payments.Id, "Payments runs HR."), "claim")
	join := requestID(t, h.askToJoin(o.blake, o.ops.Id, ""), "membership")
	h.deliverAll()
	sent := len(h.mail.Sent())
	before := h.lastAuditID()

	a := h.prepareDecide(o.blake, bulk.Cancel, tabQuery(api.RequestTabYours))
	if a.Counts.Waiting != 3 || a.ConfirmPhrase == nil || *a.ConfirmPhrase != "cancel 3 requests" ||
		a.WaitingRequests == nil || a.WaitingRequests.Claim != 2 || a.WaitingRequests.Membership != 1 {
		t.Fatalf("prepared %+v %v %+v", a.Counts, a.ConfirmPhrase, a.WaitingRequests)
	}
	wantStatus(t, h.startDecide(o.blake, a, ""), http.StatusAccepted)
	// The first row's cancel commits, and its job dies before recording it.
	r := h.bulkRunner()
	r.Parallel = 1
	r.BeforeRow = func(position int) {
		if position == 2 {
			wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
		}
	}
	h.runBulk(r, a.Id)
	got := h.bulkAction(o.blake, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusStopped) || got.Counts.Done != 1 || got.Counts.NotStarted != 2 {
		t.Fatalf("after Stop: %+v, want 1 cancelled and 2 not started", got.Counts)
	}
	h.wantDecidedMarked(a.Id, 1)
	if n := h.count(`SELECT count(*) FROM claim_requests WHERE id = ANY ($1) AND status = 'cancelled'`, []uuid.UUID{payroll, hr}); n != 1 {
		t.Errorf("%d claim requests cancelled, want only the first", n)
	}
	if n := h.count(`SELECT count(*) FROM membership_requests WHERE id = $1 AND status = 'pending'`, join); n != 1 {
		t.Error("the request to join Operations was cancelled after Stop")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND details->>'bulkActionId' = $3`,
		before, audit.ClaimRequestCancelled, a.Id.String()); n != 1 {
		t.Errorf("%d claim_request.cancelled entries with the bulk action's ID, want 1", n)
	}
	if got := h.mailSince(sent, ""); len(got) != 0 {
		t.Errorf("cancelling emailed %v, want no one", subjects(got))
	}

	// Again, for those left: a row whose cancel committed and whose outcome
	// wasn't recorded is found done, not cancelled twice.
	b := h.prepareDecide(o.blake, bulk.Cancel, tabQuery(api.RequestTabYours))
	if b.Counts.Waiting != 2 {
		t.Fatalf("prepared again %+v, want the 2 left", b.Counts)
	}
	wantStatus(t, h.startDecide(o.blake, b, ""), http.StatusAccepted)
	h.exec(`UPDATE bulk_action_items SET asked_at = now() WHERE bulk_action_id = $1 AND position = 1`, b.Id)
	h.runBulk(h.bulkRunner(), b.Id)
	if got := h.bulkAction(o.blake, b.Id); got.Counts.Done != 2 {
		t.Errorf("after its run: %+v, want both done", got.Counts)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND details->>'bulkActionId' = $2 AND action LIKE '%cancelled'`,
		before, b.Id.String()); n != 1 {
		t.Errorf("%d cancellations audited for the second, want 1: the row found done wasn't done again", n)
	}
	if n := h.count(`SELECT count(*) FROM claim_requests WHERE requested_by = $1 AND status = 'pending'`, o.blake.accountID); n+
		h.count(`SELECT count(*) FROM membership_requests WHERE requested_by = $1 AND status = 'pending'`, o.blake.accountID) != 1 {
		t.Error("want the request the row found done still pending: it wasn't cancelled twice, nor by this run")
	}
}

// workerRunner is a runner of bulk actions' rows as the worker is: another
// process, with a pool of its own, so a row's transaction can be open while
// the API answers. It decides requests and deletes Teams only: it has no
// rotator.
func (h *harness) workerRunner() *bulk.Runner {
	h.t.Helper()
	pool := dbtest.OtherProcess(h.t, h.pool)
	claimer := claims.New(pool, nil, h.recorder, h.base, nil)
	teams := tenancy.New(pool, nil, slog.New(slog.DiscardHandler), tenancy.WithTeamReleaser(claimer),
		tenancy.WithMembershipRequestMailer(notify.MembershipRequestMailer{Recorder: h.recorder, PublicBaseURL: h.base}))
	return bulk.NewRunner(pool, nil, claimer, teams, h.recorder, nil)
}

// wantDecidedMarked fails the test unless bulk action id has n rows done,
// each marked as having decided its request (asked_at), in the decision's
// own transaction, so a job that died after it is found done.
func (h *harness) wantDecidedMarked(id uuid.UUID, n int) {
	h.t.Helper()
	if got := h.count(`SELECT count(*) FROM bulk_action_items WHERE bulk_action_id = $1 AND state = 'done' AND asked_at IS NOT NULL`, id); got != n {
		h.t.Errorf("%d done rows marked as having decided their request, want %d", got, n)
	}
	if got := h.count(`SELECT count(*) FROM bulk_action_items WHERE bulk_action_id = $1 AND state <> 'done' AND asked_at IS NOT NULL`, id); got != 0 {
		h.t.Errorf("%d rows not done marked as having decided their request, want none", got)
	}
}

// TestBulkDecideStopReachesTheDecision: a Stop that lands after the job's
// own look at the bulk action's status, and before the decision's
// transaction takes the Organization's lock, still stops the row, as the
// decision checks again under the lock: the request stays pending, and the
// row ends not started, not marked as having decided. For a claim request's
// Approve, and a Membership request's Cancel.
func TestBulkDecideStopReachesTheDecision(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	payroll := requestID(t, h.requestClaim(o.blake, o.payroll.Id, o.payments.Id, "Payments runs payroll."), "claim")
	hr := requestID(t, h.requestClaim(o.blake, o.hr.Id, o.payments.Id, "Payments runs HR."), "claim")
	toPayments := requestID(t, h.askToJoin(o.gale, o.payments.Id, ""), "membership")
	toOps := requestID(t, h.askToJoin(o.gale, o.ops.Id, ""), "membership")

	for _, c := range []struct {
		name     string
		by       *browser
		action   bulk.Action
		requests []uuid.UUID
		pending  string
	}{
		{"an Approve of claim requests", o.avery, bulk.Approve, []uuid.UUID{payroll, hr},
			`SELECT count(*) FROM claim_requests WHERE id = ANY ($1) AND status = 'pending'`},
		{"a Cancel of Membership requests", o.gale, bulk.Cancel, []uuid.UUID{toPayments, toOps},
			`SELECT count(*) FROM membership_requests WHERE id = ANY ($1) AND status = 'pending'`},
	} {
		a := h.prepareDecide(c.by, c.action, api.BulkSelection{Ids: &c.requests})
		wantStatus(t, h.startDecide(c.by, a, ""), http.StatusAccepted)
		// The worker is a process of its own, with connections of its own:
		// its row's transaction is open while the API stops the bulk action.
		r := h.workerRunner()
		r.Parallel = 1
		stopped := false
		r.BeforeDecide = func(int) {
			if !stopped {
				stopped = true
				wantStatus(t, h.call(c.by, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
			}
		}
		h.runBulk(r, a.Id)
		if !stopped {
			t.Fatalf("%s: no row came to its decision", c.name)
		}
		got := h.bulkAction(c.by, a.Id)
		if got.Status != api.BulkActionStatus(bulk.StatusStopped) || got.Counts.Done != 0 || got.Counts.NotStarted != 2 {
			t.Errorf("%s: after a Stop as its first row decided: %+v, want none done and both not started", c.name, got.Counts)
		}
		if n := h.count(c.pending, c.requests); n != 2 {
			t.Errorf("%s: %d of the 2 requests still pending, want both: the row decided after its bulk action stopped", c.name, n)
		}
		h.wantDecidedMarked(a.Id, 0)
	}
}

// TestBulkDecideSaysWhoIsGone: a pending Membership request whose
// requester's Account is gone can't be decided, and its row says so, as it's
// prepared and as it's decided. (A pending request always has its Team: a
// CHECK on each table holds it, so "Its Team is gone" is never reached.)
func TestBulkDecideSaysWhoIsGone(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	hana := h.browserFor(h.seedAccount("contoso", "Hana Hopeful", "hana@contoso.example", ""))
	gale := requestID(t, h.askToJoin(o.gale, o.payments.Id, ""), "membership")
	hanas := requestID(t, h.askToJoin(hana, o.payments.Id, ""), "membership")
	gone := func(id uuid.UUID) {
		h.exec(`UPDATE membership_requests SET requested_by = NULL WHERE id = $1`, id)
	}
	const line = "The person who asked to join is gone, so no one can decide it."

	// As it's prepared.
	gone(gale)
	a := h.prepareDecide(o.blake, bulk.Deny, api.BulkSelection{Ids: &[]uuid.UUID{gale, hanas}})
	if got := skipsOf(a); got["request_gone: "+line] != 1 || a.Counts.Waiting != 1 {
		t.Errorf("prepared %v %+v, want Gale's skipped, saying who's gone", got, a.Counts)
	}
	// As it's decided.
	wantStatus(t, h.startDecide(o.blake, a, ""), http.StatusAccepted)
	r := h.bulkRunner()
	r.BeforeRow = func(int) { gone(hanas) }
	h.runBulk(r, a.Id)
	row := h.rowOf(o.blake, a.Id, hanas)
	if row.State != api.BulkActionItemState(bulk.StateSkipped) || row.Reason == nil || *row.Reason != "request_gone" ||
		row.Message == nil || *row.Message != line {
		t.Errorf("Hana's row: %+v %v, want skipped as it ran, saying who's gone", row, row.Message)
	}
	if n := h.count(`SELECT count(*) FROM membership_requests WHERE id = ANY ($1) AND status = 'pending'`, []uuid.UUID{gale, hanas}); n != 2 {
		t.Errorf("%d still pending, want both: no one decided them", n)
	}
}

// TestBulkDecideMigrationGoesDownAndUp covers migration 00076 going down
// and up again on a database with a bulk Approve, Deny and Cancel, and a
// bulk Request: going down deletes the actions on requests, which earlier
// versions don't know, keeps the bulk Request, and keeps every decision
// they made.
func TestBulkDecideMigrationGoesDownAndUp(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	payroll := requestID(t, h.requestClaim(o.blake, o.payroll.Id, o.payments.Id, "Payments runs payroll."), "claim")
	requestID(t, h.requestClaim(o.blake, o.hr.Id, o.payments.Id, "Payments runs HR."), "claim")
	a := h.prepareDecide(o.avery, bulk.Approve, api.BulkSelection{Ids: &[]uuid.UUID{payroll}})
	wantStatus(t, h.startDecide(o.avery, a, "Reviewed."), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)
	// A Cancel still running, and a Deny only prepared.
	c := h.prepareDecide(o.blake, bulk.Cancel, tabQuery(api.RequestTabYours))
	wantStatus(t, h.startDecide(o.blake, c, ""), http.StatusAccepted)
	h.prepareDecide(o.avery, bulk.Deny, tabQuery(api.RequestTabDecide))
	req := h.prepareRequest(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id}})

	sqlDB := stdlib.OpenDBFromPool(h.db.Owner)
	defer func() { _ = sqlDB.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	prev := migrationBefore(t, 76)
	for _, step := range []func() error{
		func() error { _, err := p.DownTo(t.Context(), prev); return err },
		func() error { _, err := p.UpTo(t.Context(), 76); return err },
		func() error { _, err := p.DownTo(t.Context(), prev); return err },
		func() error { _, err := p.Up(t.Context()); return err },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	regrant(h)
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE action LIKE 'requests.%'`); n != 0 {
		t.Errorf("%d actions on requests kept across going down, want none", n)
	}
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE id = $1`, req.Id); n != 1 {
		t.Error("the bulk Request went with them, want it kept")
	}
	if n := h.count(`SELECT count(*) FROM claim_requests WHERE id = $1 AND status = 'approved'`, payroll); n != 1 {
		t.Error("the approval didn't stay: what a bulk action did stays")
	}
	// A bulk Deny works after going up again.
	d := h.prepareDecide(o.avery, bulk.Deny, tabQuery(api.RequestTabDecide))
	wantStatus(t, h.startDecide(o.avery, d, ""), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), d.Id)
	if got := h.bulkAction(o.avery, d.Id); got.Counts.Done != 1 {
		t.Errorf("after the migration: %+v", got.Counts)
	}
}

// regrant gives the app role its privileges again after a test migrates
// down and up, as db.Migrate does after every migration: a table a
// migration drops going down and creates again going up, such as
// transfer_requests (00081), comes back with none.
func regrant(h *harness) {
	h.t.Helper()
	if err := db.GrantAppRole(h.t.Context(), h.db.Owner, h.db.AppRole); err != nil {
		h.t.Fatal(err)
	}
}

// migrationBefore is the number of the last migration before n.
func migrationBefore(t *testing.T, n int64) int64 {
	t.Helper()
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`^(\d{5})_`)
	var most int64
	for _, e := range entries {
		m := name.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		v, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		if v < n && v > most {
			most = v
		}
	}
	return most
}
