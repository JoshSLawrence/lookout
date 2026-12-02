package httpapi_test

// Delete Teams, in bulk (bulk-actions.md slice 7): teams.delete deletes each
// Team from the Teams list as one Delete Team would, as the person, now: it
// ends every membership of it, releases every app registration it claims,
// deleting their Rotation bindings, and cancels its pending requests. Its
// dialog shows what each Team takes with it, and its phrase is "delete 3
// Teams", or for one Team, the Team's name, as one Delete Team asks.

import (
	"net/http"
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
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/migrations"
)

// deleteTeamsOrg is a bindingsOrg whose Payments Team, which Blake owns and
// Dana is a Team member of, claims HR Portal, with a Rotation binding, and
// Build Pipeline, has a pending claim request for Payroll API, and one
// pending Membership request, Gale's. Dana's Operations claims Data Export.
// Blake also owns Sandbox, with no one else on it and nothing claimed.
type deleteTeamsOrg struct {
	*bindingsOrg
	gale    *browser
	sandbox api.Team
	binding api.RotationBinding
}

func newDeleteTeamsOrg(t *testing.T) *deleteTeamsOrg {
	t.Helper()
	o := &deleteTeamsOrg{bindingsOrg: newBindingsOrg(t)}
	h := o.h
	o.addDana()
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	o.binding = decode[api.RotationBinding](t, res)
	wantStatus(t, h.requestClaim(o.blake, o.payroll.Id, o.payments.Id, "Payments runs payroll."), http.StatusCreated)
	o.gale = h.browserFor(h.seedAccount("contoso", "Gale Guest", "gale@contoso.example", ""))
	wantStatus(t, h.askToJoin(o.gale, o.payments.Id, ""), http.StatusCreated)
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	o.sandbox = h.createTeam(o.blake, "contoso", "Sandbox")
	return o
}

// prepareDelete prepares, as b, a Delete of the Teams sel holds, and fails
// the test unless it's prepared.
func (h *harness) prepareDelete(b *browser, sel api.BulkSelection) api.BulkAction {
	h.t.Helper()
	res := h.call(b, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{Action: api.BulkActionName(bulk.DeleteTeams), Selection: sel})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.BulkAction](h.t, res)
}

// startDelete starts, as b, bulk action a with its own phrase.
func (h *harness) startDelete(b *browser, a api.BulkAction) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{Confirm: a.ConfirmPhrase})
}

// teamsQuery is the Teams list, searched for q if it isn't "", as a
// selection of all that match.
func teamsQuery(q string, mine bool) api.BulkSelection {
	tq := api.TeamListQuery{Mine: &mine}
	if q != "" {
		tq.Q = &q
	}
	return api.BulkSelection{TeamQuery: &tq}
}

// teamExists reports whether the Team is still there.
func (h *harness) teamExists(id uuid.UUID) bool {
	h.t.Helper()
	return h.count(`SELECT count(*) FROM teams WHERE id = $1`, id) == 1
}

// wantActedMarked fails the test unless bulk action id has n rows done,
// each marked as having done its one thing (asked_at), in the transaction
// that did it, so a job that died after it is found done; and no row that
// isn't done is marked.
func (h *harness) wantActedMarked(id uuid.UUID, n int) {
	h.t.Helper()
	if got := h.count(`SELECT count(*) FROM bulk_action_items WHERE bulk_action_id = $1 AND state = 'done' AND asked_at IS NOT NULL`, id); got != n {
		h.t.Errorf("%d done rows marked as having deleted their Team, want %d", got, n)
	}
	if got := h.count(`SELECT count(*) FROM bulk_action_items WHERE bulk_action_id = $1 AND state <> 'done' AND asked_at IS NOT NULL`, id); got != 0 {
		h.t.Errorf("%d rows not done marked as having deleted their Team, want none", got)
	}
}

// TestBulkDeleteTeams covers an Organization admin deleting every Team that
// matches a search, from the Teams list: the dialog's counts, what each Team
// takes with it and what they take in all, and the phrase; then each Team is
// deleted as one Delete Team would delete it, releasing its claims, deleting
// their Rotation bindings and cancelling its pending requests, each audit
// entry naming the bulk action, every done row marked as having deleted;
// and no one is emailed, as one Delete Team emails no one.
func TestBulkDeleteTeams(t *testing.T) {
	parallel(t)
	o := newDeleteTeamsOrg(t)
	h := o.h
	h.deliverAll()
	sent := len(h.mail.Sent())
	before := h.lastAuditID()

	// Payments and Operations, not Sandbox: "a" is in both their names.
	a := h.prepareDelete(o.avery, teamsQuery("a", false))
	if a.Counts.Total != 3 || a.Counts.Waiting != 3 || a.ConfirmPhrase == nil || *a.ConfirmPhrase != "delete 3 Teams" {
		t.Fatalf("prepared %+v %v, want all 3 Teams to do, and their phrase", a.Counts, a.ConfirmPhrase)
	}
	a = h.prepareDelete(o.avery, teamsQuery("p", false))
	if a.Counts.Total != 2 || a.ConfirmPhrase == nil || *a.ConfirmPhrase != "delete 2 Teams" {
		t.Fatalf("prepared %+v %v, want Payments and Operations", a.Counts, a.ConfirmPhrase)
	}
	if a.TeamsTake == nil || *a.TeamsTake != (api.BulkActionTeamTakes{Members: 3, Claims: 3, Bindings: 1, Requests: 2}) {
		t.Errorf("what they take, summed: %+v, want 3 members, 3 claims, 1 Rotation binding and 2 pending requests", a.TeamsTake)
	}
	if a.Selection.TeamQuery == nil || a.Selection.TeamQuery.Q == nil || *a.Selection.TeamQuery.Q != "p" {
		t.Errorf("the selection it came from: %+v", a.Selection)
	}
	takes := map[string]api.BulkActionTeamTakes{}
	for _, it := range h.bulkItems(o.avery, a.Id, "", 25) {
		if it.Takes == nil {
			t.Fatalf("%s's row to do without what it takes", it.Name)
		}
		takes[it.Name] = *it.Takes
	}
	want := map[string]api.BulkActionTeamTakes{
		"Payments":   {Members: 2, Claims: 2, Bindings: 1, Requests: 2},
		"Operations": {Members: 1, Claims: 1},
	}
	if len(takes) != len(want) || takes["Payments"] != want["Payments"] || takes["Operations"] != want["Operations"] {
		t.Errorf("what each Team takes: %+v, want %+v", takes, want)
	}

	// The phrase, forgiving of capitals, spaces and commas, but not of the
	// number.
	wantError(t, h.call(o.avery, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{Confirm: new("delete 3 Teams")}),
		http.StatusUnprocessableEntity, "confirmation_mismatch")
	wantStatus(t, h.call(o.avery, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{Confirm: new("  DELETE 2   teams ")}),
		http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)

	got := h.bulkAction(o.avery, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusFinished) || got.Counts.Done != 2 {
		t.Fatalf("after its run: %s %+v, want both done", got.Status, got.Counts)
	}
	h.wantActedMarked(a.Id, 2)
	for _, it := range h.bulkItems(o.avery, a.Id, "", 25) {
		if it.Message == nil || *it.Message != "Deleted." {
			t.Errorf("%s's row: %v, want Deleted.", it.Name, it.Message)
		}
	}
	if h.teamExists(o.payments.Id) || h.teamExists(o.ops.Id) || !h.teamExists(o.sandbox.Id) {
		t.Error("want Payments and Operations deleted, and Sandbox, which didn't match, kept")
	}
	for _, app := range []api.AppRegistration{o.hr, o.build, o.export} {
		if d := h.appRegistration(o.avery, "contoso", app.Id); d.AppRegistration.TeamId != nil || len(d.Bindings) != 0 {
			t.Errorf("%s after its Team was deleted: claimed by %v, %d Rotation bindings", app.DisplayName, d.AppRegistration.TeamId, len(d.Bindings))
		}
	}
	if n := h.count(`SELECT count(*) FROM claim_requests WHERE team_name = 'Payments' AND status = 'cancelled' AND automatic`); n != 1 {
		t.Errorf("%d of Payments' claim requests cancelled, want its 1", n)
	}
	if n := h.count(`SELECT count(*) FROM membership_requests WHERE requested_by = $1 AND status = 'cancelled' AND automatic`, o.gale.accountID); n != 1 {
		t.Errorf("%d of Gale's Membership requests cancelled, want 1", n)
	}

	// Every entry is one Delete Team's, naming the bulk action.
	for action, n := range map[audit.Action]int{
		audit.TeamDeleted: 2, audit.AppRegistrationReleased: 3, audit.ClaimRequestCancelled: 1, audit.MembershipRequestCancelled: 1,
	} {
		if got := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND details->>'bulkActionId' = $3
			AND actor_account_id = $4 AND acting_role = 'organization_admin'`, before, action, a.Id.String(), o.avery.accountID); got != n {
			t.Errorf("%d %s entries as Avery, naming the bulk action, want %d", got, action, n)
		}
	}
	for action, n := range map[audit.Action]int{audit.BulkActionStarted: 1, audit.BulkActionFinished: 1} {
		if got := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND target_id = $3
			AND details->>'action' = 'teams.delete'`, before, action, a.Id.String()); got != n {
			t.Errorf("%d %s entries, want %d", got, action, n)
		}
	}

	// No one is emailed, now or held for later.
	h.deliverAll()
	if got := h.mailSince(sent, ""); len(got) != 0 {
		t.Errorf("deleting Teams emailed %v, want no one", subjects(got))
	}
	if n := h.count(`SELECT count(*) FROM notification_events WHERE bulk_action_id = $1`, a.Id); n != 0 {
		t.Errorf("%d notification events of the bulk action, want none", n)
	}
}

// TestBulkDeleteOneTeamAsksItsName: a Delete of one Team asks what one
// Delete Team asks, the Team's name, exactly; and from two Teams, the
// phrase with the count.
func TestBulkDeleteOneTeamAsksItsName(t *testing.T) {
	parallel(t)
	o := newDeleteTeamsOrg(t)
	h := o.h
	a := h.prepareDelete(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.sandbox.Id}})
	if a.ConfirmPhrase == nil || *a.ConfirmPhrase != "Sandbox" {
		t.Fatalf("one Team's phrase: %v, want its name", a.ConfirmPhrase)
	}
	if a.TeamsTake == nil || *a.TeamsTake != (api.BulkActionTeamTakes{Members: 1}) {
		t.Errorf("what Sandbox takes: %+v, want its 1 member", a.TeamsTake)
	}
	for _, typed := range []string{"", "sandbox", " Sandbox", "delete 1 Teams"} {
		wantError(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{Confirm: new(typed)}),
			http.StatusUnprocessableEntity, "confirmation_mismatch")
	}
	wantStatus(t, h.startDelete(o.blake, a), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)
	if h.teamExists(o.sandbox.Id) {
		t.Error("Sandbox wasn't deleted")
	}
}

// TestBulkDeleteTeamsSkipsWithReasons covers each reason a Team is
// skipped: as it's prepared, a Team the person isn't a Team owner of, which
// only its Team owners and Organization admins may delete; as it runs, one
// someone else deleted first. Each reason written is one the rows endpoint
// knows.
func TestBulkDeleteTeamsSkipsWithReasons(t *testing.T) {
	parallel(t)
	o := newDeleteTeamsOrg(t)
	h := o.h
	// Blake owns Payments and Sandbox; Dana owns Operations.
	a := h.prepareDelete(o.blake, teamsQuery("", false))
	const forbidden = "Only its Team owners and Organization admins can delete it."
	if got := skipsOf(a); a.Counts.Waiting != 2 || len(got) != 1 || got["forbidden: "+forbidden] != 1 {
		t.Fatalf("prepared %+v, skipped %v, want Operations skipped as Blake isn't its Team owner", a.Counts, got)
	}
	if row := h.rowOf(o.blake, a.Id, o.ops.Id); row.Takes != nil {
		t.Errorf("a skipped row says what it takes: %+v", row.Takes)
	}
	// Dana, a Team member of Payments, may delete none of Blake's.
	d := h.prepareDelete(o.dana, api.BulkSelection{Ids: &[]uuid.UUID{o.payments.Id, o.sandbox.Id}})
	if d.Counts.Waiting != 0 || skipsOf(d)["forbidden: "+forbidden] != 2 {
		t.Errorf("Dana's: %+v %v, want both skipped", d.Counts, skipsOf(d))
	}
	wantError(t, h.startDelete(o.dana, d), http.StatusConflict, "nothing_to_do")

	// As it runs, Payments is deleted on its own first.
	wantStatus(t, h.startDelete(o.blake, a), http.StatusAccepted)
	r := h.bulkRunner()
	r.Parallel = 1
	r.BeforeRow = func(int) {
		if h.teamExists(o.payments.Id) {
			wantStatus(t, h.call(o.avery, http.MethodPost, teamPath("contoso", o.payments.Id)+"/delete",
				api.DeleteTeamRequest{ConfirmName: "Payments"}), http.StatusNoContent)
		}
	}
	h.runBulk(r, a.Id)
	row := h.rowOf(o.blake, a.Id, o.payments.Id)
	if row.State != api.BulkActionItemState(bulk.StateSkipped) || row.Reason == nil || *row.Reason != "already_deleted" ||
		row.Message == nil || *row.Message != "Already deleted." {
		t.Errorf("Payments' row: %+v %v, want skipped as it ran", row, row.Message)
	}
	got := h.bulkAction(o.blake, a.Id)
	if got.Counts.Done != 1 || h.teamExists(o.sandbox.Id) || !h.teamExists(o.ops.Id) {
		t.Errorf("after its run: %+v, want Sandbox deleted and Operations kept", got.Counts)
	}
	ranSkipped := false
	for _, k := range got.Skipped {
		ranSkipped = ranSkipped || (k.Reason == "already_deleted" && k.AsItRan && k.Count == 1)
	}
	if !ranSkipped {
		t.Errorf("skipped: %+v, want Payments' as it ran", got.Skipped)
	}
	// The rows endpoint takes each reason.
	for _, reason := range []string{"forbidden", "already_deleted"} {
		res := h.get(o.blake.Client, bulkActionPath(a.Id)+"/items?outcome=skipped&reason="+reason)
		wantStatus(t, res, http.StatusOK)
		if p := decode[api.BulkActionItemPage](t, res); len(p.Items) != 1 {
			t.Errorf("rows skipped for %s: %d, want 1", reason, len(p.Items))
		}
	}
	// Every reason a Delete wrote is one the rows endpoint filters by.
	rows, err := h.pool.Query(t.Context(), `SELECT DISTINCT i.reason FROM bulk_action_items i JOIN bulk_actions b ON b.id = i.bulk_action_id
		WHERE b.action = 'teams.delete' AND i.reason IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var reason string
		if err := rows.Scan(&reason); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(bulk.Reasons, reason) {
			t.Errorf("a Delete wrote the reason %q, which bulk.Reasons doesn't know", reason)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// TestBulkTeamSelectionIsTheList covers that "all that match" is the Teams
// list's own rows, in its order, row for row, for its searches and toggle,
// for an Organization admin, a Team owner and a Team member, less except;
// and that IDs ticked by hand are only the Organization's, so another
// Organization's Team is never selected.
func TestBulkTeamSelectionIsTheList(t *testing.T) {
	parallel(t)
	o := newDeleteTeamsOrg(t)
	h := o.h
	for _, name := range []string{"Payroll Ops", "Platform", "Ops Payments EU", "Data", "Paris", "Apollo"} {
		h.createTeam(o.blake, "contoso", name)
	}
	// Another Organization's Team, named like this one's.
	h.createOrg(o.avery, "Northwind", "northwind")
	other := h.createTeam(o.avery, "northwind", "Payments")

	listed := func(b *browser, query string) ([]uuid.UUID, int) {
		var ids []uuid.UUID
		total := -1
		cursor := ""
		for range 100 {
			target := "/api/v1/orgs/contoso/teams?limit=2" + query
			if cursor != "" {
				target += "&cursor=" + cursor
			}
			res := h.get(b.Client, target)
			wantStatus(t, res, http.StatusOK)
			page := decode[api.TeamList](t, res)
			if total < 0 {
				total = page.Total
			}
			for _, tm := range page.Teams {
				ids = append(ids, tm.Id)
			}
			if page.NextCursor == nil {
				return ids, total
			}
			cursor = *page.NextCursor
		}
		t.Fatal("the Teams list's pages never end")
		return nil, 0
	}
	for name, b := range map[string]*browser{"avery": o.avery, "blake": o.blake, "dana": o.dana} {
		for _, c := range []struct {
			q    string
			mine bool
		}{{"", false}, {"", true}, {"pay", false}, {"ops", false}, {"ops pay", false}, {"pa", true}, {"a", false}} {
			query := "&mine=" + strconv.FormatBool(c.mine)
			if c.q != "" {
				query += "&q=" + strings.ReplaceAll(c.q, " ", "+")
			}
			want, total := listed(b, query)
			a := h.prepareDelete(b, teamsQuery(c.q, c.mine))
			if a.Counts.Total != total {
				t.Errorf("%s %q mine=%v: selected %d, the list totals %d", name, c.q, c.mine, a.Counts.Total, total)
			}
			var selected []uuid.UUID
			for i, it := range h.bulkItems(b, a.Id, "", 3) {
				if it.Position != i+1 {
					t.Errorf("%s %q: row %d has position %d", name, c.q, i+1, it.Position)
				}
				selected = append(selected, it.ObjectId)
			}
			if !slices.Equal(selected, want) {
				t.Errorf("%s %q mine=%v: selected %v, want the list's %v, in its order", name, c.q, c.mine, selected, want)
			}
			if slices.Contains(selected, other.Id) {
				t.Errorf("%s %q: selected another Organization's Team", name, c.q)
			}
		}
	}
	// A search the list would close-match selects none: the list's total is 0.
	if a := h.prepareDelete(o.avery, teamsQuery("paymnets", false)); a.Counts.Total != 0 {
		t.Errorf("a search nothing matches selected %d", a.Counts.Total)
	}
	// Except leaves rows out.
	all, total := listed(o.avery, "")
	a := h.prepareDelete(o.avery, api.BulkSelection{TeamQuery: teamsQuery("", false).TeamQuery, Except: &[]uuid.UUID{all[0]}})
	if a.Counts.Total != total-1 || slices.ContainsFunc(h.bulkItems(o.avery, a.Id, "", 25), func(it api.BulkActionItem) bool { return it.ObjectId == all[0] }) {
		t.Errorf("all but the first: %d rows, want %d without it", a.Counts.Total, total-1)
	}
	// By ID: only the Organization's.
	wantError(t, h.call(o.avery, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.DeleteTeams), Selection: api.BulkSelection{Ids: &[]uuid.UUID{other.Id, uuid.New()}},
	}), http.StatusNotFound, "not_found")
	a = h.prepareDelete(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{other.Id, o.sandbox.Id}})
	if items := h.bulkItems(o.avery, a.Id, "", 25); len(items) != 1 || items[0].ObjectId != o.sandbox.Id {
		t.Errorf("IDs of another Organization's Team and this one's: %+v, want this one's only", items)
	}
	// A selection of the wrong list's kind is refused.
	for _, sel := range []api.BulkSelection{
		{Query: &api.AppRegistrationListQuery{}},
		{Ids: &[]uuid.UUID{o.sandbox.Id}, TeamQuery: &api.TeamListQuery{}},
	} {
		wantError(t, h.call(o.avery, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{
			Action: api.BulkActionName(bulk.DeleteTeams), Selection: sel,
		}), http.StatusBadRequest, "bad_request")
	}
	wantError(t, h.call(o.avery, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.Claim), Selection: teamsQuery("", false),
	}), http.StatusBadRequest, "bad_request")
}

// TestBulkDeleteTeamsRunAsThePersonNow: each Team is deleted as the person
// as they are when its row is done. Someone no longer its Team owner, and
// no longer an Organization admin, sees the rows left fail, saying why, and
// the Teams stay.
func TestBulkDeleteTeamsRunAsThePersonNow(t *testing.T) {
	parallel(t)
	o := newDeleteTeamsOrg(t)
	h := o.h
	// Blake owns Payments and Sandbox, and stops owning Sandbox, Dana taking
	// over, before Sandbox's turn comes.
	a := h.prepareDelete(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payments.Id, o.sandbox.Id}})
	wantStatus(t, h.startDelete(o.blake, a), http.StatusAccepted)
	r := h.bulkRunner()
	r.Parallel = 1
	r.BeforeRow = func(position int) {
		if position == 2 {
			wantStatus(t, h.addTeamMember(o.blake, "contoso", o.sandbox.Id, o.dana.accountID, api.TeamRoleOwner), http.StatusCreated)
			h.exec(`UPDATE team_members SET role = 'member' WHERE team_id = $1 AND account_id = $2`, o.sandbox.Id, o.blake.accountID)
		}
	}
	h.runBulk(r, a.Id)
	row := h.rowOf(o.blake, a.Id, o.sandbox.Id)
	if row.State != api.BulkActionItemState(bulk.StateFailed) || row.Message == nil ||
		*row.Message != "The person who started this bulk action is no longer a Team owner of the Sandbox Team or an Organization admin, so Lookout left it." {
		t.Errorf("Sandbox's row: %+v %v, want failed, saying why", row, row.Message)
	}
	if h.teamExists(o.payments.Id) || !h.teamExists(o.sandbox.Id) {
		t.Error("want Payments deleted, and Sandbox, which Blake no longer owns, kept")
	}
	h.wantActedMarked(a.Id, 1)

	// An Organization admin who stops being one, with Erin made one so the
	// Organization keeps one.
	erin := h.browserFor(h.seedAccount("contoso", "Erin Admin", "erin@contoso.example", ""))
	h.exec(`UPDATE organization_members SET role = 'admin' WHERE account_id = $1`, erin.accountID)
	b := h.prepareDelete(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{o.ops.Id}})
	wantStatus(t, h.startDelete(o.avery, b), http.StatusAccepted)
	h.exec(`UPDATE organization_members SET role = 'member' WHERE account_id = $1`, o.avery.accountID)
	h.runBulk(h.bulkRunner(), b.Id)
	if items := h.bulkItems(erin, b.Id, "", 25); len(items) != 1 || items[0].State != api.BulkActionItemState(bulk.StateFailed) {
		t.Errorf("Avery's row: %+v, want failed", items)
	}
	if !h.teamExists(o.ops.Id) {
		t.Error("Operations was deleted by someone who no longer may")
	}
}

// TestBulkDeleteTeamsStopReachesTheDelete: a Stop that lands after the
// job's own look at the bulk action's status, and before the delete's
// transaction takes the Organization's lock, still stops the row, as the
// delete checks again under the lock: the Team stays, and the row ends not
// started, not marked as having deleted.
func TestBulkDeleteTeamsStopReachesTheDelete(t *testing.T) {
	parallel(t)
	o := newDeleteTeamsOrg(t)
	h := o.h
	a := h.prepareDelete(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payments.Id, o.sandbox.Id}})
	wantStatus(t, h.startDelete(o.blake, a), http.StatusAccepted)
	// The worker is a process of its own, with connections of its own: its
	// row's transaction is open while the API stops the bulk action.
	r := h.workerRunner()
	r.Parallel = 1
	stopped := false
	r.BeforeDelete = func(int) {
		if !stopped {
			stopped = true
			wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
		}
	}
	h.runBulk(r, a.Id)
	if !stopped {
		t.Fatal("no row came to its delete")
	}
	got := h.bulkAction(o.blake, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusStopped) || got.Counts.Done != 0 || got.Counts.NotStarted != 2 {
		t.Errorf("after a Stop as its first row deleted: %+v, want none done and both not started", got.Counts)
	}
	if !h.teamExists(o.payments.Id) || !h.teamExists(o.sandbox.Id) {
		t.Error("a Team was deleted after its bulk action stopped")
	}
	h.wantActedMarked(a.Id, 0)
}

// TestBulkDeleteTeamsDoesEachOnce covers Stop between rows, which leaves
// the row done done and the rest not started; and a row whose delete
// committed and whose outcome wasn't recorded, as when its job died: taken
// again, it's found done, and nothing is deleted twice or audited twice.
func TestBulkDeleteTeamsDoesEachOnce(t *testing.T) {
	parallel(t)
	o := newDeleteTeamsOrg(t)
	h := o.h
	before := h.lastAuditID()
	a := h.prepareDelete(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payments.Id, o.sandbox.Id}})
	wantStatus(t, h.startDelete(o.blake, a), http.StatusAccepted)
	r := h.bulkRunner()
	r.Parallel = 1
	r.BeforeRow = func(position int) {
		if position == 2 {
			wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
		}
	}
	h.runBulk(r, a.Id)
	got := h.bulkAction(o.blake, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusStopped) || got.Counts.Done != 1 || got.Counts.NotStarted != 1 {
		t.Fatalf("after Stop: %+v, want 1 deleted and 1 not started", got.Counts)
	}
	h.wantActedMarked(a.Id, 1)
	if h.teamExists(o.payments.Id) || !h.teamExists(o.sandbox.Id) {
		t.Error("want Payments deleted and Sandbox, after Stop, kept")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = 'bulk_action.stopped' AND target_id = $2`, before, a.Id.String()); n != 1 {
		t.Errorf("%d bulk_action.stopped entries, want 1", n)
	}

	// Sandbox again, whose row is found to have deleted already: it's done,
	// and Sandbox isn't deleted by this run.
	b := h.prepareDelete(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.sandbox.Id}})
	wantStatus(t, h.startDelete(o.blake, b), http.StatusAccepted)
	h.exec(`UPDATE bulk_action_items SET asked_at = now() WHERE bulk_action_id = $1 AND position = 1`, b.Id)
	h.runBulk(h.bulkRunner(), b.Id)
	if got := h.bulkAction(o.blake, b.Id); got.Counts.Done != 1 {
		t.Errorf("after its run: %+v, want it done", got.Counts)
	}
	if !h.teamExists(o.sandbox.Id) {
		t.Error("the row found done deleted its Team again")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = 'team.deleted' AND details->>'bulkActionId' = $2`,
		before, b.Id.String()); n != 0 {
		t.Errorf("%d team.deleted entries for the row found done, want none", n)
	}
}

// TestBulkDeleteTeamsWaitsForARotation: a rotation holding the lease of a
// Rotation binding the Team's release would delete holds the row up, as it
// refuses one Delete Team: the row waits and tries again after 1, 5 and 15
// minutes, saying why, and is deleted once the rotation is done; or, if
// it's still going after the third, fails, saying so, and the Team stays.
func TestBulkDeleteTeamsWaitsForARotation(t *testing.T) {
	parallel(t)
	o := newDeleteTeamsOrg(t)
	h := o.h
	rotating := func() {
		h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now(), rotation_lease_secs = $2 WHERE id = $1`,
			o.binding.Id, bindings.LeaseSecs(0))
	}
	done := func() {
		h.exec(`UPDATE rotation_bindings SET rotation_lease = NULL, rotation_started_at = NULL WHERE id = $1`, o.binding.Id)
	}
	rotating()
	a := h.prepareDelete(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payments.Id}})
	wantStatus(t, h.startDelete(o.blake, a), http.StatusAccepted)
	if wait := h.runBulk(h.bulkRunner(), a.Id); wait < 30*time.Second {
		t.Errorf("waits %s, want about a minute", wait)
	}
	row := h.rowOf(o.blake, a.Id, o.payments.Id)
	if row.State != api.BulkActionItemState(bulk.StateRunning) || row.NextTryAt == nil || row.Message == nil ||
		!strings.Contains(*row.Message, "Lookout is rotating the client secret") {
		t.Fatalf("Payments' row while a rotation runs: %+v %v", row, row.Message)
	}
	if !h.teamExists(o.payments.Id) {
		t.Fatal("Payments was deleted mid-rotation")
	}
	done()
	h.due(a.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	if h.teamExists(o.payments.Id) || h.bulkAction(o.blake, a.Id).Counts.Done != 1 {
		t.Error("Payments wasn't deleted once the rotation was done")
	}

	// Still rotating after its last try: it fails, and the Team stays.
	// Operations' Data Export gets a binding of its own.
	res := o.createBinding(o.dana, o.export, "", api.CreateRotationBindingRequest{
		ClientSecretId: &o.export.ClientSecrets[0].Id, AdoptCurrentValue: new(true),
	})
	wantStatus(t, res, http.StatusCreated)
	o.binding = decode[api.RotationBinding](t, res)
	rotating()
	b := h.prepareDelete(o.dana, api.BulkSelection{Ids: &[]uuid.UUID{o.ops.Id}})
	wantStatus(t, h.startDelete(o.dana, b), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), b.Id)
	h.exec(`UPDATE bulk_action_items SET retries = $2 WHERE bulk_action_id = $1`, b.Id, bulk.MaxRetries)
	h.due(b.Id)
	h.runBulk(h.bulkRunner(), b.Id)
	row = h.rowOf(o.dana, b.Id, o.ops.Id)
	if row.State != api.BulkActionItemState(bulk.StateFailed) || row.Message == nil ||
		!strings.Contains(*row.Message, "each time it tried, so it left it. Delete it once the rotation is done.") {
		t.Errorf("Operations' row after its last try: %+v %v", row, row.Message)
	}
	if !h.teamExists(o.ops.Id) {
		t.Error("Operations was deleted mid-rotation")
	}
}

// TestBulkDeleteTeamsWaitsForACleanup: a job holding an expired client
// secret of an app registration the Team claims holds the row up, as it
// refuses one Delete Team: the row waits and tries again, naming the app
// registration, and the Team stays; if the job still holds it after the
// third try, the row fails, saying so, and the Team stays. Once the job
// lets go, a new Delete deletes it.
func TestBulkDeleteTeamsWaitsForACleanup(t *testing.T) {
	parallel(t)
	o := newDeleteTeamsOrg(t)
	h := o.h
	key := o.addExpired(o.build.ObjectId, "old", 24*time.Hour)
	h.sync(o.contoso)
	wantStatus(t, h.cleanUpExpired(o.blake, o.build.Id, key), http.StatusAccepted)
	h.exec(`UPDATE expired_client_secret_cleanups SET lease = gen_random_uuid(), lease_until = now() + interval '5 minutes' WHERE key_id = $1`, key)

	a := h.prepareDelete(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payments.Id}})
	wantStatus(t, h.startDelete(o.blake, a), http.StatusAccepted)
	if wait := h.runBulk(h.bulkRunner(), a.Id); wait < 30*time.Second {
		t.Errorf("waits %s, want about a minute", wait)
	}
	row := h.rowOf(o.blake, a.Id, o.payments.Id)
	waiting := "Lookout is cleaning up an expired client secret of " + o.build.DisplayName + ", and will try again once it's done."
	if row.State != api.BulkActionItemState(bulk.StateRunning) || row.NextTryAt == nil || row.Message == nil || *row.Message != waiting {
		t.Fatalf("Payments' row while a cleanup holds a client secret: %+v %v, want waiting, saying why", row, row.Message)
	}
	if !h.teamExists(o.payments.Id) {
		t.Fatal("Payments was deleted while a cleanup held one of its app registrations' client secrets")
	}

	// Still held after its last try: it fails, and the Team stays.
	h.exec(`UPDATE bulk_action_items SET retries = $2 WHERE bulk_action_id = $1`, a.Id, bulk.MaxRetries)
	h.due(a.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	row = h.rowOf(o.blake, a.Id, o.payments.Id)
	gaveUp := "Lookout was cleaning up an expired client secret of " + o.build.DisplayName +
		" each time it tried, so it left it. Delete it once that's done."
	if row.State != api.BulkActionItemState(bulk.StateFailed) || row.Message == nil || *row.Message != gaveUp {
		t.Errorf("Payments' row after its last try: %+v %v, want failed, saying why", row, row.Message)
	}
	if !h.teamExists(o.payments.Id) {
		t.Error("Payments was deleted while a cleanup held one of its app registrations' client secrets")
	}

	// Once the job lets go, a new Delete deletes it.
	h.exec(`UPDATE expired_client_secret_cleanups SET lease = NULL, lease_until = NULL WHERE key_id = $1`, key)
	b := h.prepareDelete(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payments.Id}})
	wantStatus(t, h.startDelete(o.blake, b), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), b.Id)
	if h.teamExists(o.payments.Id) || h.bulkAction(o.blake, b.Id).Counts.Done != 1 {
		t.Error("Payments wasn't deleted once the cleanup let go")
	}
}

// startOwnBulkDelete starts, as the persona, a bulk Delete of a fresh Team
// that they prepared, with its name typed: its Team owner may, and an
// Organization admin; anyone else's row is skipped, so it has nothing to do.
func startOwnBulkDelete(tg target) opRequest {
	b, ok := tg.o.members[tg.as]
	if !ok {
		b = tg.o.s.browserFor(tg.o.memberID)
	}
	h := tg.o.s.h
	h.exec(`UPDATE bulk_actions SET status = 'finished', ended_at = now() WHERE account_id = $1 AND status = 'running'`, b.accountID)
	team := tg.o.freshTeam()
	res := h.call(b, http.MethodPost, tg.o.path("/bulk-actions"), api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.DeleteTeams), Selection: api.BulkSelection{Ids: &[]uuid.UUID{team.Id}},
	})
	wantStatus(h.t, res, http.StatusCreated)
	a := decode[api.BulkAction](h.t, res)
	return tg.at(http.MethodPost, "/bulk-actions/"+a.Id.String()+"/start", api.StartBulkActionRequest{Confirm: &team.Name})
}

// TestBulkDeleteTeamsMigrationGoesDownAndUp covers migration 00077 going
// down and up again on a database with a bulk Delete that ran, one running
// and one only prepared, and a bulk Claim: going down deletes the Deletes,
// which earlier versions don't know, keeps the Claim, and keeps the Teams
// deleted.
func TestBulkDeleteTeamsMigrationGoesDownAndUp(t *testing.T) {
	parallel(t)
	o := newDeleteTeamsOrg(t)
	h := o.h
	a := h.prepareDelete(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.sandbox.Id}})
	wantStatus(t, h.startDelete(o.blake, a), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)
	running := h.prepareDelete(o.dana, api.BulkSelection{Ids: &[]uuid.UUID{o.ops.Id}})
	wantStatus(t, h.startDelete(o.dana, running), http.StatusAccepted)
	h.prepareDelete(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payments.Id}})
	claim := h.prepareClaim(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{o.crm.Id}})

	sqlDB := stdlib.OpenDBFromPool(h.db.Owner)
	defer func() { _ = sqlDB.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	prev := migrationBefore(t, 77)
	for _, step := range []func() error{
		func() error { _, err := p.DownTo(t.Context(), prev); return err },
		func() error { _, err := p.UpTo(t.Context(), 77); return err },
		func() error { _, err := p.DownTo(t.Context(), prev); return err },
		func() error { _, err := p.Up(t.Context()); return err },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE action = 'teams.delete'`); n != 0 {
		t.Errorf("%d Deletes kept across going down, want none", n)
	}
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE id = $1`, claim.Id); n != 1 {
		t.Error("the bulk Claim went with them, want it kept")
	}
	if h.teamExists(o.sandbox.Id) {
		t.Error("Sandbox came back: what a bulk action did stays")
	}
	// A Delete works after going up again.
	d := h.prepareDelete(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.payments.Id}})
	if d.TeamsTake == nil || d.TeamsTake.Claims != 2 {
		t.Errorf("after the migration, what Payments takes: %+v", d.TeamsTake)
	}
	wantStatus(t, h.startDelete(o.blake, d), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), d.Id)
	if h.teamExists(o.payments.Id) {
		t.Error("after the migration, Payments wasn't deleted")
	}
}
