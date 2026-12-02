package httpapi_test

// Bulk actions on the server (bulk-actions.md §8, slice 2): preparing,
// starting, stopping and reading one, and the job that does its rows, with
// its one action, app_registrations.clean_up_expired.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/migrations"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

const bulkActionsPath = "/api/v1/orgs/contoso/bulk-actions"

func bulkActionPath(id uuid.UUID) string { return bulkActionsPath + "/" + id.String() }

// prepareBulk prepares, as b, Clean up expired on sel.
func (h *harness) prepareBulk(b *browser, sel api.BulkSelection) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.CleanUpExpired), Selection: sel,
	})
}

// mustPrepareBulk prepares, as b, Clean up expired on sel, and fails the
// test unless it's prepared.
func (h *harness) mustPrepareBulk(b *browser, sel api.BulkSelection) api.BulkAction {
	h.t.Helper()
	res := h.prepareBulk(b, sel)
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.BulkAction](h.t, res)
}

// startBulk starts, as b, bulk action id with the phrase confirm.
func (h *harness) startBulk(b *browser, id uuid.UUID, confirm string) *response {
	h.t.Helper()
	req := api.StartBulkActionRequest{}
	if confirm != "" {
		req.Confirm = &confirm
	}
	return h.call(b, http.MethodPost, bulkActionPath(id)+"/start", req)
}

// mustStartBulk starts, as b, bulk action b with its own phrase.
func (h *harness) mustStartBulk(b *browser, a api.BulkAction) {
	h.t.Helper()
	phrase := ""
	if a.ConfirmPhrase != nil {
		phrase = *a.ConfirmPhrase
	}
	wantStatus(h.t, h.startBulk(b, a.Id, phrase), http.StatusAccepted)
}

func (h *harness) bulkAction(b *browser, id uuid.UUID) api.BulkAction {
	h.t.Helper()
	res := h.get(b.Client, bulkActionPath(id))
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.BulkAction](h.t, res)
}

// bulkItems walks every page of a bulk action's rows, limit at a time,
// those with outcome if it isn't "".
func (h *harness) bulkItems(b *browser, id uuid.UUID, outcome string, limit int) []api.BulkActionItem {
	h.t.Helper()
	var out []api.BulkActionItem
	cursor := ""
	for page := 0; ; page++ {
		if page > 100000 {
			h.t.Fatal("the rows' pages never end")
		}
		q := fmt.Sprintf("?limit=%d", limit)
		if outcome != "" {
			q += "&outcome=" + outcome
		}
		if cursor != "" {
			q += "&cursor=" + cursor
		}
		res := h.get(b.Client, bulkActionPath(id)+"/items"+q)
		wantStatus(h.t, res, http.StatusOK)
		p := decode[api.BulkActionItemPage](h.t, res)
		out = append(out, p.Items...)
		if p.NextCursor == nil {
			return out
		}
		cursor = *p.NextCursor
	}
}

// bulkRunner is the worker's runner of bulk actions' rows, as the harness's
// rotator cleans up.
func (h *harness) bulkRunner() *bulk.Runner {
	return bulk.NewRunner(h.pool, h.rotator, h.claims, h.teams, h.recorder, nil)
}

// runBulk runs the job of bulk action id with r until it ends, or it
// waits for something only the test can change, and returns what the last
// run said to wait.
func (h *harness) runBulk(r *bulk.Runner, id uuid.UUID) time.Duration {
	h.t.Helper()
	var wait time.Duration
	for range 50 {
		var err error
		wait, err = r.Run(h.t.Context(), id)
		if err != nil {
			h.t.Fatalf("run bulk action %s: %v", id, err)
		}
		if wait == 0 || wait > time.Second {
			return wait
		}
	}
	h.t.Fatalf("bulk action %s still has rows to do after 50 runs", id)
	return 0
}

// skipsOf is a bulk action's skipped rows, as "reason: message" with their
// count.
func skipsOf(a api.BulkAction) map[string]int {
	out := map[string]int{}
	for _, k := range a.Skipped {
		out[k.Reason+": "+k.Message] = k.Count
	}
	return out
}

// bulkOrg is a bindingsOrg whose Payments Team, which Blake owns, claims
// HR Portal, with two Expired client secrets, and Build Pipeline, with one;
// Payroll API, which no Team claims, and Data Export, which Dana's
// Operations claims, have one each; and Legacy CRM, which Payments claims,
// has one that's exempt.
type bulkOrg struct {
	*bindingsOrg
	hrKeys    []uuid.UUID
	buildKey  uuid.UUID
	crmExempt uuid.UUID
}

func newBulkOrg(t *testing.T) *bulkOrg {
	t.Helper()
	o := &bulkOrg{bindingsOrg: newBindingsOrg(t)}
	h := o.h
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	wantStatus(t, h.claim(o.avery, o.crm.Id, o.payments.Id), http.StatusOK)
	o.hrKeys = []uuid.UUID{
		o.addExpired(o.hr.ObjectId, "old-deploy", 40*24*time.Hour),
		o.addExpired(o.hr.ObjectId, "old-ci", 3*24*time.Hour),
	}
	o.buildKey = o.addExpired(o.build.ObjectId, "old-build", 10*24*time.Hour)
	o.addExpired(o.payroll.ObjectId, "old-payroll", 24*time.Hour)
	o.addExpired(o.export.ObjectId, "old-export", 24*time.Hour)
	o.crmExempt = o.addExpired(o.crm.ObjectId, "vendor", 24*time.Hour)
	h.sync(o.contoso)
	crm := o.detail(o.crm.Id).AppRegistration
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.crm.Id)+"/client-secrets/"+secretID(t, crm, "vendor").String()+"/exemption",
		api.SetExemptionRequest{Reason: "The vendor rotates it.", ExpiryWarnings: true}), http.StatusOK)
	return o
}

// everything selects every row of the master list, in Contoso.
func everything() api.BulkSelection {
	return api.BulkSelection{Query: &api.AppRegistrationListQuery{}}
}

// TestBulkCleanUpExpired covers a Team owner cleaning up expired client
// secrets in bulk, from the list's every row: preparing checks each row as
// them and skips, with the reason, every one they can't act on; starting
// asks for the phrase with the count; the job deletes exactly the Expired
// client secrets of the rows that wait, as them, each with its audit entry
// naming the bulk action; and the bulk action's own entries record that it
// started and finished.
func TestBulkCleanUpExpired(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	before := h.lastAuditID()
	removed := h.graph.PasswordsRemoved(o.contoso)

	a := h.mustPrepareBulk(o.blake, everything())
	if a.Status != api.BulkActionStatus(bulk.StatusPrepared) || a.Counts.Total != len(o.apps) || a.Counts.Waiting != 2 ||
		a.Counts.Skipped != len(o.apps)-2 || a.ClientSecretsToDelete != 3 {
		t.Fatalf("prepared %+v, want %d rows: 2 waiting, with 3 client secrets, and the rest skipped", a, len(o.apps))
	}
	if a.ConfirmPhrase == nil || *a.ConfirmPhrase != "clean up 3 expired client secrets" {
		t.Errorf("confirmPhrase = %v, want clean up 3 expired client secrets", a.ConfirmPhrase)
	}
	if a.EstimatedSeconds != 1 {
		t.Errorf("estimatedSeconds = %d, want 1: 3 writes at 300 a minute", a.EstimatedSeconds)
	}
	skips := skipsOf(a)
	for want, n := range map[string]int{
		"not_claimed: Not claimed by a Team. Claim it first.":                                                        1,
		"forbidden: Claimed by Operations. Only its Team owners and Organization admins can clean it up.":            1,
		"exempt: Its expired client secret is exempt.":                                                               1,
		"connection_app_registration: A connection's app registration: Lookout cleans up its client secrets itself.": 2,
	} {
		if skips[want] != n {
			t.Errorf("skipped %q: %d rows, want %d (all: %v)", want, skips[want], n, skips)
		}
	}
	// Each count's rows, by its reason, for the dialog to name them.
	res := h.get(o.blake.Client, bulkActionPath(a.Id)+"/items?outcome=skipped&reason=connection_app_registration&limit=1")
	wantStatus(t, res, http.StatusOK)
	first := decode[api.BulkActionItemPage](t, res)
	if len(first.Items) != 1 || first.NextCursor == nil || first.Items[0].Reason == nil || *first.Items[0].Reason != "connection_app_registration" {
		t.Fatalf("the first page of connections' rows: %+v, want 1 of 2, with its reason", first)
	}
	res = h.get(o.blake.Client, bulkActionPath(a.Id)+"/items?outcome=skipped&reason=connection_app_registration&limit=1&cursor="+*first.NextCursor)
	wantStatus(t, res, http.StatusOK)
	if second := decode[api.BulkActionItemPage](t, res); len(second.Items) != 1 || second.NextCursor != nil ||
		second.Items[0].ObjectId == first.Items[0].ObjectId || *second.Items[0].Reason != "connection_app_registration" {
		t.Errorf("the second page of connections' rows: %+v, want the other one, and no more", second)
	}
	// A real reason no row has: none. One that isn't a reason, or is too
	// long to be one, is refused, saying which there are.
	res = h.get(o.blake.Client, bulkActionPath(a.Id)+"/items?reason=deleted_in_entra")
	wantStatus(t, res, http.StatusOK)
	if none := decode[api.BulkActionItemPage](t, res); len(none.Items) != 0 {
		t.Errorf("rows for a reason no row has: %+v, want none", none)
	}
	loose := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	b := loose.browserFor(o.blake.accountID)
	for _, reason := range []string{"no_such_reason", "Not_Claimed", strings.Repeat("x", 65)} {
		res := loose.get(b.Client, bulkActionPath(a.Id)+"/items?reason="+reason)
		wantStatus(t, res, http.StatusBadRequest)
		if e := decode[api.Error](t, res); e.Code != "bad_request" || !strings.Contains(e.Message, "not_claimed") {
			t.Errorf("reason=%s: %+v, want bad_request saying the reasons there are", reason, e)
		}
	}
	if h.count(`SELECT count(*) FROM audit_entries WHERE id > $1`, before) != 0 {
		t.Error("preparing a bulk action wrote to the audit log, want nothing until it starts")
	}

	// The phrase, forgivingly typed.
	for _, wrong := range []string{"", "clean up 2 expired client secrets", "delete 3 expired client secrets"} {
		res := h.startBulk(o.blake, a.Id, wrong)
		wantStatus(t, res, http.StatusUnprocessableEntity)
		if e := decode[api.Error](t, res); e.Code != "confirmation_mismatch" || !strings.Contains(e.Message, "Type “clean up 3 expired client secrets”.") {
			t.Errorf("start with %q: %+v, want confirmation_mismatch naming the phrase", wrong, e)
		}
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = $1`, bulk.RunArgs{}.Kind()); n != 0 {
		t.Fatalf("%d jobs queued by starts refused, want none", n)
	}
	wantStatus(t, h.startBulk(o.blake, a.Id, "  Clean UP 3   Expired, client secrets "), http.StatusAccepted)
	again := h.startBulk(o.blake, a.Id, "clean up 3 expired client secrets")
	wantStatus(t, again, http.StatusOK)
	if got := decode[api.BulkAction](t, again); got.Status != api.BulkActionStatus(bulk.StatusRunning) {
		t.Errorf("starting it again answered status %s, want running", got.Status)
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = $1 AND args->>'bulkActionId' = $2`, bulk.RunArgs{}.Kind(), a.Id.String()); n != 1 {
		t.Fatalf("%d jobs queued for the bulk action, want exactly 1", n)
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = $1 AND queue = $2`, bulk.RunArgs{}.Kind(), bulk.Queue); n != 1 {
		t.Errorf("%d bulk jobs on the %s queue, want it there, apart from rotations and syncs", n, bulk.Queue)
	}

	if wait := h.runBulk(h.bulkRunner(), a.Id); wait != 0 {
		t.Fatalf("the job asked to wait %s, want it to finish", wait)
	}
	done := h.bulkAction(o.blake, a.Id)
	if done.Status != api.BulkActionStatus(bulk.StatusFinished) || done.EndedAt == nil || done.Counts.Done != 2 || done.Counts.Failed != 0 ||
		done.ClientSecretsDeleted != 3 {
		t.Fatalf("after the job: %+v, want finished, 2 rows done, 3 client secrets deleted", done)
	}
	if got := h.graph.PasswordsRemoved(o.contoso) - removed; got != 3 {
		t.Errorf("Graph's removePassword called %d times, want 3", got)
	}
	rows := h.bulkItems(o.blake, a.Id, "done", 25)
	byName := map[string]api.BulkActionItem{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	if hr := byName[o.hr.DisplayName]; hr.Message == nil || *hr.Message != "Deleted 2 client secrets." || !sameKeys(hr.DeletedKeyIds, o.hrKeys) {
		t.Errorf("HR Portal's row: %+v, want Deleted 2 client secrets with its two key IDs", hr)
	}
	if b := byName[o.build.DisplayName]; b.Message == nil || *b.Message != "Deleted 1 client secret." || !sameKeys(b.DeletedKeyIds, []uuid.UUID{o.buildKey}) {
		t.Errorf("Build Pipeline's row: %+v, want Deleted 1 client secret", b)
	}
	// The exempt one, another Team's and an unclaimed one's are still in
	// Entra.
	for _, kept := range []uuid.UUID{o.crmExempt} {
		if !slices.ContainsFunc(h.graph.Applications(o.contoso), func(app azure.Application) bool {
			return slices.ContainsFunc(app.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == kept })
		}) {
			t.Errorf("client secret %s was deleted, want it left", kept)
		}
	}

	// One entry for each client secret, as Blake, the Team owner, naming
	// the bulk action; and the bulk action's own two.
	cleaned, started, finished := 0, 0, 0
	for _, e := range h.auditEntriesAfter(before) {
		var d map[string]any
		_ = json.Unmarshal(e.details, &d)
		switch audit.Action(e.action) {
		case audit.ExpiredCleanedUp:
			cleaned++
			if !sameID(e.actor, &o.blake.accountID) || e.role != string(audit.RoleTeamOwner) || d["bulkActionId"] != a.Id.String() {
				t.Errorf("cleanup entry %s: want Blake as Team owner, naming the bulk action", e)
			}
		case audit.BulkActionStarted:
			started++
			if !sameID(e.actor, &o.blake.accountID) || e.targetType != audit.TargetBulkAction || e.targetID != a.Id.String() ||
				d["rows"] != float64(2) || d["clientSecrets"] != float64(3) || d["skipped"] != float64(len(o.apps)-2) {
				t.Errorf("started entry %s: want Blake, the bulk action, 2 rows, 3 client secrets", e)
			}
			if sel, ok := d["selection"].(map[string]any); !ok || sel["kind"] != "query" {
				t.Errorf("started entry %s: want the selection's query", e)
			}
		case audit.BulkActionFinished:
			finished++
			if e.role != string(audit.RoleSystem) || d["done"] != float64(2) || d["clientSecretsDeleted"] != float64(3) {
				t.Errorf("finished entry %s: want the system's, with the counts", e)
			}
		}
	}
	if cleaned != 3 || started != 1 || finished != 1 {
		t.Errorf("audit: %d cleanups, %d started, %d finished; want 3, 1, 1", cleaned, started, finished)
	}
}

func sameKeys(got, want []uuid.UUID) bool {
	g, w := slices.Clone(got), slices.Clone(want)
	slices.SortFunc(g, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	slices.SortFunc(w, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return slices.Equal(g, w)
}

// TestBulkActionAccess covers who may do what with a bulk action: only the
// Account that prepared it starts it, and only it and Organization admins
// read it, list it and stop it; anyone else gets 404, as for anything that
// isn't theirs.
func TestBulkActionAccess(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, everything())

	// Dana, a Team owner of another Team, sees nothing of it.
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, bulkActionPath(a.Id)}, {http.MethodGet, bulkActionPath(a.Id) + "/items"},
		{http.MethodPost, bulkActionPath(a.Id) + "/stop"}, {http.MethodPost, bulkActionPath(a.Id) + "/start"},
	} {
		var body any
		if strings.HasSuffix(r.path, "/start") {
			body = api.StartBulkActionRequest{Confirm: a.ConfirmPhrase}
		}
		res := h.call(o.dana, r.method, r.path, body)
		wantStatus(t, res, http.StatusNotFound)
	}
	// Avery, an Organization admin, reads it, but can't start it: it runs as
	// Blake.
	h.bulkAction(o.avery, a.Id)
	res := h.startBulk(o.avery, a.Id, *a.ConfirmPhrase)
	wantStatus(t, res, http.StatusForbidden)
	if e := decode[api.Error](t, res); e.Code != "forbidden" {
		t.Errorf("an admin starting another's: %+v, want forbidden", e)
	}
	// Stopping one that hasn't started stops nothing.
	wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusConflict)

	// Listing: one's own; everyone's only for an admin.
	list := func(b *browser, q string) []uuid.UUID {
		res := h.get(b.Client, bulkActionsPath+q)
		wantStatus(t, res, http.StatusOK)
		var ids []uuid.UUID
		for _, x := range decode[api.BulkActionList](t, res).BulkActions {
			ids = append(ids, x.Id)
		}
		return ids
	}
	if got := list(o.blake, ""); !slices.Equal(got, []uuid.UUID{a.Id}) {
		t.Errorf("Blake's list: %v, want his one", got)
	}
	if got := list(o.dana, ""); len(got) != 0 {
		t.Errorf("Dana's list: %v, want none", got)
	}
	if got := list(o.avery, "?mine=false"); !slices.Equal(got, []uuid.UUID{a.Id}) {
		t.Errorf("an admin's list of everyone's: %v, want Blake's", got)
	}
	wantStatus(t, h.get(o.blake.Client, bulkActionsPath+"?mine=false"), http.StatusForbidden)
	if got := list(o.blake, "?status=running"); len(got) != 0 {
		t.Errorf("Blake's running: %v, want none yet", got)
	}

	h.mustStartBulk(o.blake, a)
	if got := list(o.blake, "?status=running"); !slices.Equal(got, []uuid.UUID{a.Id}) {
		t.Errorf("Blake's running: %v, want the one started", got)
	}
	// An admin may stop anyone's.
	before := h.lastAuditID()
	res = h.call(o.avery, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil)
	wantStatus(t, res, http.StatusOK)
	stopped := decode[api.BulkAction](t, res)
	if stopped.Status != api.BulkActionStatus(bulk.StatusStopped) || stopped.Counts.NotStarted != 2 || stopped.Counts.Waiting != 0 ||
		stopped.StoppedByName == nil {
		t.Errorf("stopped: %+v, want stopped, its 2 rows not started, saying who stopped it", stopped)
	}
	entries := h.auditEntriesAfter(before)
	if len(entries) != 1 || entries[0].action != string(audit.BulkActionStopped) || !sameID(entries[0].actor, &o.avery.accountID) ||
		entries[0].role != string(audit.RoleOrganizationAdmin) {
		t.Errorf("stopping wrote %v, want one bulk_action.stopped as Avery", entries)
	}
	// Stopping again changes nothing.
	wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
	if n := len(h.auditEntriesAfter(before)); n != 1 {
		t.Errorf("stopping twice wrote %d entries, want 1", n)
	}
	// The job ends it, doing nothing.
	removed := h.graph.PasswordsRemoved(o.contoso)
	h.runBulk(h.bulkRunner(), a.Id)
	if got := h.bulkAction(o.blake, a.Id); got.EndedAt == nil || got.Counts.Done != 0 || got.Status != api.BulkActionStatus(bulk.StatusStopped) {
		t.Errorf("after the job: %+v, want it ended, stopped, with nothing done", got)
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("a stopped bulk action deleted client secrets")
	}
}

// TestBulkStartRefusals covers what start refuses: one prepared more than 15
// minutes ago, one with nothing to do, and a fourth running at once for one
// Account; and that one acting on one row needs no phrase.
func TestBulkStartRefusals(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	code := func(res *response, status int, want string) {
		t.Helper()
		wantStatus(t, res, status)
		if e := decode[api.Error](t, res); e.Code != want {
			t.Errorf("code %q, want %q", e.Code, want)
		}
	}

	stale := h.mustPrepareBulk(o.blake, everything())
	h.exec(`UPDATE bulk_actions SET prepared_at = now() - interval '16 minutes' WHERE id = $1`, stale.Id)
	code(h.startBulk(o.blake, stale.Id, *stale.ConfirmPhrase), http.StatusConflict, "bulk_action_expired")

	// Nothing Dana may clean up but Data Export: one row, and no phrase.
	one := h.mustPrepareBulk(o.dana, everything())
	if one.Counts.Waiting != 1 || one.ConfirmPhrase != nil {
		t.Fatalf("Dana's: %+v, want 1 row waiting and no phrase", one)
	}
	nothing := h.mustPrepareBulk(o.dana, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id, o.build.Id}})
	code(h.startBulk(o.dana, nothing.Id, ""), http.StatusConflict, "nothing_to_do")
	wantStatus(t, h.startBulk(o.dana, one.Id, ""), http.StatusAccepted)

	// Three running at once for Blake, and no fourth.
	for _, app := range []uuid.UUID{o.hr.Id, o.build.Id, o.hr.Id} {
		a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{app}})
		h.mustStartBulk(o.blake, a)
	}
	fourth := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id}})
	code(h.startBulk(o.blake, fourth.Id, ""), http.StatusTooManyRequests, "bulk_actions_running")

	// A selection that names no row, or both kinds, isn't one.
	for _, bad := range []api.BulkSelection{
		{}, {Ids: &[]uuid.UUID{}}, {Ids: &[]uuid.UUID{o.hr.Id}, Query: &api.AppRegistrationListQuery{}},
		{Ids: &[]uuid.UUID{o.hr.Id}, Except: &[]uuid.UUID{o.hr.Id}},
	} {
		res := h.call(o.blake, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{Action: "app_registrations.clean_up_expired", Selection: bad})
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("preparing %+v: %d, want 400", bad, res.StatusCode)
		}
	}
}

// TestBulkSelectionIsTheList covers that "all that match" is the list's own
// rows, in its order, row for row, for the list's searches, filters and
// sorts, less except; that IDs ticked by hand are only the Organization's;
// and that walking the result's pages gives each row once.
func TestBulkSelectionIsTheList(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	// Another Organization's app registration, which no selection reaches.
	h.createOrg(o.avery, "Northwind", "northwind")
	var other uuid.UUID
	northwind := uuid.New()
	h.exec(`INSERT INTO entra_tenants (tenant_id, organization_id, display_name, client_id, client_secret_key_version, client_secret_ciphertext, write_mode)
		SELECT $1, id, 'Northwind', gen_random_uuid(), 1, '\x00', 'tenant_wide' FROM organizations WHERE slug = 'northwind'`, northwind)
	if err := h.pool.QueryRow(t.Context(), `INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name)
		SELECT organization_id, tenant_id, gen_random_uuid(), gen_random_uuid(), 'Contoso Lookalike'
		FROM entra_tenants WHERE tenant_id = $1 RETURNING id`, northwind).Scan(&other); err != nil {
		t.Fatal(err)
	}
	h.exec(`INSERT INTO client_secrets (app_registration_id, key_id, display_name, end_at) VALUES ($1, gen_random_uuid(), 'old', now() - interval '2 days')`, other)

	for _, q := range []string{
		"", "?sort=name&order=desc", "?sort=clientSecretCount&order=desc", "?sort=nextExpiry", "?claimed=true",
		"?name=contoso&sort=clientSecretCount", "?hasExpiredUnmanagedClientSecrets=true", "?management=unmanaged&management=partially_managed",
		// A search with no sort is best match first, of a word or two, by
		// name and application ID, short words included.
		"?name=con", "?name=po", "?name=o&claimed=false", "?name=portal%20contoso", "?name=po&order=desc",
		"?entraTenantId=" + o.fabr.String(), "?teamId=" + o.payments.Id.String() + "&order=desc",
	} {
		var listed []uuid.UUID
		cursor := ""
		for {
			sep := "?"
			if q != "" {
				sep = "&"
			}
			target := "/api/v1/orgs/contoso/app-registrations" + q + sep + "limit=2"
			if cursor != "" {
				target += "&cursor=" + cursor
			}
			res := h.get(o.blake.Client, target)
			wantStatus(t, res, http.StatusOK)
			page := decode[api.AppRegistrationPage](t, res)
			for _, a := range page.AppRegistrations {
				listed = append(listed, a.Id)
			}
			if page.NextCursor == nil {
				break
			}
			cursor = *page.NextCursor
		}
		var query api.AppRegistrationListQuery
		if q != "" {
			query = queryFromString(t, q)
		}
		a := h.mustPrepareBulk(o.blake, api.BulkSelection{Query: &query})
		var selected []uuid.UUID
		for i, it := range h.bulkItems(o.blake, a.Id, "", 3) {
			if it.Position != i+1 {
				t.Errorf("%q: row %d has position %d", q, i+1, it.Position)
			}
			selected = append(selected, it.ObjectId)
		}
		if !slices.Equal(selected, listed) {
			t.Errorf("%q: selected %v, want the list's %v, in its order", q, selected, listed)
		}
		if slices.Contains(selected, other) {
			t.Errorf("%q: selected another Organization's app registration", q)
		}
	}

	// Except leaves rows out.
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Query: &api.AppRegistrationListQuery{}, Except: &[]uuid.UUID{o.hr.Id}})
	if a.Counts.Total != len(o.apps)-1 || a.Counts.Waiting != 1 || a.ClientSecretsToDelete != 1 {
		t.Errorf("all but HR Portal: %+v, want every other row, with Build Pipeline's 1 to do", a.Counts)
	}
	// IDs: only the Organization's, by name.
	a = h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{other, o.hr.Id, uuid.New()}})
	items := h.bulkItems(o.blake, a.Id, "", 25)
	if len(items) != 1 || items[0].ObjectId != o.hr.Id {
		t.Errorf("IDs of another Organization's and nobody's, and HR Portal: %v, want HR Portal only", items)
	}
}

// queryFromString is a list's query string as an AppRegistrationListQuery,
// as the web app will send a selection.
func queryFromString(t *testing.T, q string) api.AppRegistrationListQuery {
	t.Helper()
	m := map[string]any{}
	for kv := range strings.SplitSeq(strings.TrimPrefix(q, "?"), "&") {
		k, v, _ := strings.Cut(kv, "=")
		v, err := url.QueryUnescape(v)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case k == "management":
			list, _ := m[k].([]string)
			m[k] = append(list, v)
		case v == "true" || v == "false":
			m[k] = v == "true"
		default:
			m[k] = v
		}
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var out api.AppRegistrationListQuery
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestBulkRowsRunAsThePersonNow covers each row being authorized as the
// person as the job does it: a Team owner who stops being one while their
// bulk action runs sees the rows left fail with that reason, and nothing
// more deleted.
func TestBulkRowsRunAsThePersonNow(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	// Dana co-owns Payments, so Blake can stop being a Team owner.
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.dana.accountID, api.TeamRoleOwner), http.StatusCreated)
	a := h.mustPrepareBulk(o.blake, everything())
	h.mustStartBulk(o.blake, a)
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
	if got.Counts.Done != 1 || got.Counts.Failed != 1 {
		t.Fatalf("after Blake stopped being a Team owner midway: %+v, want 1 row done and 1 failed", got.Counts)
	}
	failed := h.bulkItems(o.blake, a.Id, "failed", 25)
	if len(failed) != 1 || failed[0].Message == nil || !strings.Contains(*failed[0].Message, "no longer a Team owner") || len(failed[0].DeletedKeyIds) != 0 {
		t.Errorf("the row left: %+v, want it failed, saying the person is no longer a Team owner", failed)
	}
}

// TestBulkRecoversFromACrash covers a job that died partway through a row,
// in each place it could, and the job after it: nothing is deleted twice,
// every deletion is audited once, and the row reads what was done.
func TestBulkRecoversFromACrash(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id, o.build.Id}})
	h.mustStartBulk(o.blake, a)
	h.runBulk(h.bulkRunner(), a.Id)
	removed := h.graph.PasswordsRemoved(o.contoso)
	audited := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, audit.ExpiredCleanedUp)

	// As if the job had died after the cleanups were recorded, and before
	// it recorded the row's outcome: its lease runs out, and the next job
	// takes it again.
	h.exec(`UPDATE bulk_actions SET status = 'running', ended_at = NULL WHERE id = $1`, a.Id)
	h.exec(`UPDATE bulk_action_items SET state = 'running', message = NULL, finished_at = NULL, lease_until = now() - interval '1 second'
		WHERE bulk_action_id = $1`, a.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	got := h.bulkAction(o.blake, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusFinished) || got.Counts.Done != 2 || got.ClientSecretsDeleted != 3 {
		t.Errorf("after the crash: %+v, want both rows done, with 3 client secrets", got)
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed || h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, audit.ExpiredCleanedUp) != audited {
		t.Error("the job after a crash deleted or audited again")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND target_id = $2`, audit.BulkActionFinished, a.Id.String()); n != 2 {
		t.Errorf("%d finished entries: want one for each time it ended", n)
	}
	for _, it := range h.bulkItems(o.blake, a.Id, "", 25) {
		if it.Attempts != 2 {
			t.Errorf("row %s taken %d times, want twice: once, and again after the crash", it.Name, it.Attempts)
		}
	}

	// As if the job had died after asking for the cleanups and before doing
	// them: the next job does them, once.
	keys := []uuid.UUID{o.addExpired(o.hr.ObjectId, "later", 24*time.Hour)}
	h.sync(o.contoso)
	b := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	h.mustStartBulk(o.blake, b)
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.hr.Id, b.Id, keys); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE bulk_action_items SET state = 'running', attempts = 1, lease_until = now() - interval '1 second' WHERE bulk_action_id = $1`, b.Id)
	removed = h.graph.PasswordsRemoved(o.contoso)
	h.runBulk(h.bulkRunner(), b.Id)
	items := h.bulkItems(o.blake, b.Id, "", 25)
	if len(items) != 1 || items[0].State != api.BulkActionItemState(bulk.StateDone) || !sameKeys(items[0].DeletedKeyIds, keys) {
		t.Errorf("after a crash between asking and doing: %+v, want it done, with the one client secret", items)
	}
	if h.graph.PasswordsRemoved(o.contoso)-removed != 1 {
		t.Errorf("removePassword called %d times, want once", h.graph.PasswordsRemoved(o.contoso)-removed)
	}
}

// TestBulkFailedDeletesSayWhy covers a row whose deletes Graph refuses: it
// fails, saying how many it deleted and why not the rest, and nothing is
// claimed that didn't happen.
func TestBulkFailedDeletesSayWhy(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	h.mustStartBulk(o.blake, a)
	h.graph.RefuseNextRemovePasswords(o.contoso, 1, &azure.GraphError{Status: http.StatusForbidden, Code: "Authorization_RequestDenied", Message: "fake: no"})
	h.runBulk(h.bulkRunner(), a.Id)
	items := h.bulkItems(o.blake, a.Id, "", 25)
	if len(items) != 1 || items[0].State != api.BulkActionItemState(bulk.StateFailed) || len(items[0].DeletedKeyIds) != 1 ||
		items[0].Message == nil || !strings.HasPrefix(*items[0].Message, "Deleted 1 of 2 client secrets. ") {
		t.Fatalf("HR Portal's row: %+v, want failed, Deleted 1 of 2 and why", items)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND details->>'bulkActionId' = $2`, audit.ExpiredCleanedUp, a.Id.String()); n != 1 {
		t.Errorf("%d cleanup entries, want 1: only what was deleted", n)
	}
	if got := h.bulkAction(o.blake, a.Id); got.ClientSecretsDeleted != 1 || got.Counts.Failed != 1 {
		t.Errorf("counts: %+v, want 1 deleted, the row failed", got)
	}
}

// TestBulkWriteBudget covers each Entra tenant's bulk write budget, by a
// fixed clock: a row whose tenant's budget is spent waits, and doesn't
// fail, while rows of another tenant go on; and a throttled answer from
// Entra pauses its tenant's budget for as long as Retry-After says.
func TestBulkWriteBudget(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	// Fabrikam Orders is Payments' too, in a Tenant-wide Fabrikam, with an
	// Expired client secret.
	h.graph.SetWriteMode(o.fabr, azure.WriteModeTenantWide)
	h.exec(`UPDATE entra_tenants SET write_mode = 'tenant_wide' WHERE tenant_id = $1`, o.fabr)
	wantStatus(t, h.claim(o.avery, o.fabrOrders.Id, o.payments.Id), http.StatusOK)
	h.graph.AddClientSecret(o.fabr, o.fabrOrders.ObjectId, azure.FakeCredential{DisplayName: "old-orders", Lifetime: -48 * time.Hour})
	h.sync(o.fabr)

	var mu sync.Mutex
	clock := time.Now().Add(time.Hour)
	first := clock
	now := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return clock
	}
	r := h.bulkRunner()
	r.BudgetAt = now
	// Contoso's budget is spent: it has none for 30 seconds more.
	refill := bulk.Budget.Every * time.Duration(bulk.Budget.Burst)
	h.exec(`INSERT INTO bulk_write_budgets (entra_tenant_id, full_at) VALUES ($1, $2)`, o.contoso, clock.Add(refill+30*time.Second))

	a := h.mustPrepareBulk(o.blake, everything())
	if a.Counts.Waiting != 3 {
		t.Fatalf("prepared %+v, want 3 rows waiting", a.Counts)
	}
	h.mustStartBulk(o.blake, a)
	wait := h.runBulk(r, a.Id)
	got := h.bulkAction(o.blake, a.Id)
	if got.Counts.Done != 1 || got.Counts.Waiting != 2 || got.Counts.Failed != 0 {
		t.Fatalf("with Contoso's budget spent: %+v, want Fabrikam's row done and Contoso's 2 waiting", got.Counts)
	}
	if wait < 29*time.Second || wait > 31*time.Second {
		t.Errorf("the job asked to wait %s, want 30s and a little: until Contoso's budget has HR Portal's 2 writes", wait)
	}

	// Its budget comes back; the first delete is throttled for 40 seconds.
	mu.Lock()
	clock = clock.Add(2 * time.Minute)
	throttledAt := clock
	mu.Unlock()
	h.graph.ThrottleRemoves(o.contoso, 1, 40*time.Second)
	// The pause is there as soon as Entra has throttled the delete, while its
	// row is still running: its tenant's other rows wait from then.
	var pausedWhileRunning time.Time
	var seen sync.Mutex
	h.hooks.removePassword = func(ctx context.Context, remove func(context.Context) error) error {
		err := remove(ctx)
		seen.Lock()
		defer seen.Unlock()
		if pausedWhileRunning.IsZero() {
			_ = h.pool.QueryRow(ctx, `SELECT full_at FROM bulk_write_budgets WHERE entra_tenant_id = $1`, o.contoso).Scan(&pausedWhileRunning)
		}
		return err
	}
	defer func() { h.hooks.removePassword = nil }()
	if wait := h.runBulk(r, a.Id); wait != 0 {
		t.Fatalf("the job asked to wait %s, want it finished", wait)
	}
	if got := h.bulkAction(o.blake, a.Id); got.Counts.Done != 3 {
		t.Fatalf("after Contoso's budget came back: %+v, want every row done", got.Counts)
	}
	fullAt := func(tenant uuid.UUID) time.Time {
		var at time.Time
		if err := h.pool.QueryRow(t.Context(), `SELECT full_at FROM bulk_write_budgets WHERE entra_tenant_id = $1`, tenant).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	// At the database's precision, as the pause is stored: the clock as pgx
	// sends a time, truncated to the microsecond, then make_interval's
	// seconds, which Postgres rounds to the microsecond, half to even.
	want := throttledAt.Truncate(time.Microsecond).Add(
		time.Duration(math.RoundToEven(((40*time.Second).Seconds()+refill.Seconds())*1e6)) * time.Microsecond)
	if at := fullAt(o.contoso); at.Before(want) {
		t.Errorf("Contoso's budget is full at %s, want at least %s: empty for Retry-After's 40s, then its refill", at, want)
	}
	if pausedWhileRunning.Before(want) {
		t.Errorf("as the throttled row ran, Contoso's budget was full at %s, want at least %s: paused at once", pausedWhileRunning, want)
	}
	if at := fullAt(o.fabr); at.After(first.Add(time.Second)) {
		t.Errorf("Fabrikam's budget is full at %s, want by %s: Contoso's throttling mustn't pause it", at, first.Add(time.Second))
	}
}

// TestBulkTakesTurns covers the job working for its window, then queuing
// itself again with rows left, so another bulk action gets a turn.
func TestBulkTakesTurns(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	first := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id, o.build.Id}})
	h.mustStartBulk(o.blake, first)
	second := h.mustPrepareBulk(o.dana, api.BulkSelection{Ids: &[]uuid.UUID{o.export.Id}})
	h.mustStartBulk(o.dana, second)

	r := h.bulkRunner()
	r.Parallel = 1
	// The first row takes the whole window.
	start := time.Now()
	var mu sync.Mutex
	spent := false
	r.Now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		if spent {
			return start.Add(time.Hour)
		}
		return start
	}
	r.BeforeRow = func(int) {
		mu.Lock()
		defer mu.Unlock()
		spent = true
	}
	wait, err := r.Run(t.Context(), first.Id)
	if err != nil {
		t.Fatal(err)
	}
	if got := h.bulkAction(o.blake, first.Id); wait != time.Second || got.Counts.Done != 1 || got.Counts.Waiting != 1 {
		t.Fatalf("after one window: wait %s, %+v; want it queued again at once with a row left", wait, got.Counts)
	}
	// The other bulk action has its turn meanwhile, and then the first goes
	// on.
	h.runBulk(h.bulkRunner(), second.Id)
	h.runBulk(h.bulkRunner(), first.Id)
	if a, b := h.bulkAction(o.blake, first.Id), h.bulkAction(o.dana, second.Id); a.Counts.Done != 2 || b.Counts.Done != 1 {
		t.Errorf("first %+v, second %+v; want both done", a.Counts, b.Counts)
	}
}

// TestBulkSweep covers the sweep: a prepared bulk action never started goes
// 15 minutes on, and one that ended goes 30 days after, with its rows; a
// running one stays, and gets a job if it has none.
func TestBulkSweep(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	sel := api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id, o.build.Id}}
	fresh, stale := h.mustPrepareBulk(o.blake, sel), h.mustPrepareBulk(o.blake, sel)
	old, recent, running := h.mustPrepareBulk(o.blake, sel), h.mustPrepareBulk(o.blake, sel), h.mustPrepareBulk(o.blake, sel)
	h.exec(`UPDATE bulk_actions SET prepared_at = now() - interval '16 minutes' WHERE id = $1`, stale.Id)
	h.exec(`UPDATE bulk_actions SET status = 'finished', started_at = now() - interval '31 days', ended_at = now() - interval '31 days'
		WHERE id = $1`, old.Id)
	h.exec(`UPDATE bulk_actions SET status = 'finished', started_at = now() - interval '29 days', ended_at = now() - interval '29 days'
		WHERE id = $1`, recent.Id)
	h.exec(`UPDATE bulk_actions SET status = 'running', started_at = now() - interval '40 days' WHERE id = $1`, running.Id)

	n, err := bulk.Purge(t.Context(), dbqOf(h), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("purged %d, want 2", n)
	}
	for id, want := range map[uuid.UUID]int{fresh.Id: 1, stale.Id: 0, old.Id: 0, recent.Id: 1, running.Id: 1} {
		if got := h.count(`SELECT count(*) FROM bulk_actions WHERE id = $1`, id); got != want {
			t.Errorf("bulk action %s: %d left, want %d", id, got, want)
		}
	}
	if n := h.count(`SELECT count(*) FROM bulk_action_items WHERE bulk_action_id = ANY ($1)`, []uuid.UUID{stale.Id, old.Id}); n != 0 {
		t.Errorf("%d rows of purged bulk actions left", n)
	}
}

// membershipOf is b's membership of Contoso, as the job loads it.
func membershipOf(t *testing.T, h *harness, b *browser) tenancy.Membership {
	t.Helper()
	m := tenancy.Membership{AccountID: b.accountID}
	var role string
	if err := h.pool.QueryRow(t.Context(), `SELECT o.id, m.role FROM organizations o JOIN organization_members m ON m.organization_id = o.id
		WHERE o.slug = 'contoso' AND m.account_id = $1`, b.accountID).Scan(&m.OrgID, &role); err != nil {
		t.Fatal(err)
	}
	m.Role = tenancy.Role(role)
	return m
}

// TestBulkSelectionQueryIsChecked covers a selection's query being checked
// as the list's parameters are, by the same code, though the spec forbids
// what's sent: Lookout's API has no validator in front of it.
func TestBulkSelectionQueryIsChecked(t *testing.T) {
	parallel(t)
	o := &bulkOrg{bindingsOrg: newBindingsOrgWith(t, harnessOptions{invalidRequests: true})}
	h := o.h
	for _, bad := range []api.AppRegistrationListQuery{
		{Sort: new(api.AppRegistrationListQuerySort("sideways"))},
		{Order: new(api.AppRegistrationListQueryOrder("upwards"))},
		{ExpiringWithinDays: new(0)},
		{Name: new(strings.Repeat("n", 201))},
		{Management: &[]api.Management{"half"}},
	} {
		res := h.prepareBulk(o.blake, api.BulkSelection{Query: &bad})
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("preparing with %+v: %d, want 400", bad, res.StatusCode)
		}
		// The list says the same of the same parameters.
		raw, _ := json.Marshal(bad)
		var params map[string]any
		_ = json.Unmarshal(raw, &params)
		q := url.Values{}
		for k, v := range params {
			switch x := v.(type) {
			case []any:
				for _, e := range x {
					q.Add(k, fmt.Sprint(e))
				}
			default:
				q.Set(k, fmt.Sprint(x))
			}
		}
		if res := h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?"+q.Encode()); res.StatusCode != http.StatusBadRequest {
			t.Errorf("listing with %s: %d, want 400", q.Encode(), res.StatusCode)
		}
	}
}

// due lets every row of a bulk action waiting for its next try be taken
// now, as if the time had passed.
func (h *harness) due(id uuid.UUID) {
	h.t.Helper()
	h.exec(`UPDATE bulk_action_items SET not_before = NULL WHERE bulk_action_id = $1`, id)
}

// rowOf is the bulk action's row of an app registration.
func (h *harness) rowOf(b *browser, id, appID uuid.UUID) api.BulkActionItem {
	h.t.Helper()
	for _, it := range h.bulkItems(b, id, "", 100) {
		if it.ObjectId == appID {
			return it
		}
	}
	h.t.Fatalf("bulk action %s has no row of %s", id, appID)
	return api.BulkActionItem{}
}

// TestBulkDeletesOnlyWhatWasConfirmed covers a row asking only for the
// client secrets its bulk action counted as it was prepared, which the
// person confirmed: one that qualifies only since is left, however long the
// action runs, whether it expired since or was in Entra unseen.
func TestBulkDeletesOnlyWhatWasConfirmed(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	if a.ClientSecretsToDelete != 2 {
		t.Fatalf("prepared %d to delete, want HR Portal's 2", a.ClientSecretsToDelete)
	}
	h.mustStartBulk(o.blake, a)
	later := o.addExpired(o.hr.ObjectId, "found-later", 48*time.Hour)
	h.sync(o.contoso)
	removed := h.graph.PasswordsRemoved(o.contoso)
	h.runBulk(h.bulkRunner(), a.Id)
	row := h.rowOf(o.blake, a.Id, o.hr.Id)
	if row.State != api.BulkActionItemState(bulk.StateDone) || !sameKeys(row.DeletedKeyIds, o.hrKeys) ||
		h.graph.PasswordsRemoved(o.contoso)-removed != 2 {
		t.Errorf("HR Portal's row: %+v, %d deleted; want only the 2 counted as it was prepared",
			row, h.graph.PasswordsRemoved(o.contoso)-removed)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1`, later); n != 0 {
		t.Error("the row asked for a client secret it didn't count")
	}
}

// TestBulkLeavesWhatBecameEligibleAfterPrepare covers a client secret that
// was exempt as the bulk action was prepared, so wasn't counted or
// confirmed, and whose exemption is removed before its row asks: it's left
// (the reviewer's probe of round 2, SF1).
func TestBulkLeavesWhatBecameEligibleAfterPrepare(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	hr := o.detail(o.hr.Id).AppRegistration
	keyPath := appPath(o.hr.Id) + "/client-secrets/" + secretID(t, hr, "old-ci").String() + "/exemption"
	wantStatus(t, h.call(o.blake, http.MethodPut, keyPath, api.SetExemptionRequest{Reason: "Vendor.", ExpiryWarnings: true}), http.StatusOK)
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id, o.build.Id}})
	if a.ClientSecretsToDelete != 2 {
		t.Fatalf("prepared %d to delete, want 2: HR Portal's unexempt one and Build Pipeline's", a.ClientSecretsToDelete)
	}
	h.mustStartBulk(o.blake, a)
	wantStatus(t, h.call(o.blake, http.MethodDelete, keyPath, nil), http.StatusNoContent)
	removed := h.graph.PasswordsRemoved(o.contoso)
	h.runBulk(h.bulkRunner(), a.Id)
	got := h.bulkAction(o.blake, a.Id)
	if n := h.graph.PasswordsRemoved(o.contoso) - removed; n != 2 || got.ClientSecretsDeleted != 2 {
		t.Errorf("deleted %d (%d by the counts), want the 2 confirmed", n, got.ClientSecretsDeleted)
	}
	if row := h.rowOf(o.blake, a.Id, o.hr.Id); !sameKeys(row.DeletedKeyIds, o.hrKeys[:1]) {
		t.Errorf("HR Portal's row deleted %v, want only %v", row.DeletedKeyIds, o.hrKeys[:1])
	}
}

// TestBulkStopReachesRowsThatHaventAsked covers Stop finishing a row a job
// took and that never asked for anything, such as one whose job died first,
// as not started, so no job asks for it after (the reviewer's probe, SF2);
// and a row a job is about to ask for finding its bulk action stopped.
func TestBulkStopReachesRowsThatHaventAsked(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id, o.hr.Id}})
	h.mustStartBulk(o.blake, a)
	h.exec(`UPDATE bulk_action_items SET state = 'running', attempts = 1, retries = 1, lease_until = NULL, not_before = now() - interval '1 second'
		WHERE bulk_action_id = $1 AND object_id = $2`, a.Id, o.build.Id)
	wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
	if row := h.rowOf(o.blake, a.Id, o.build.Id); row.State != api.BulkActionItemState(bulk.StateNotStarted) {
		t.Errorf("after Stop, the row that never asked is %s, want not_started", row.State)
	}
	removed := h.graph.PasswordsRemoved(o.contoso)
	h.runBulk(h.bulkRunner(), a.Id)
	if n := h.graph.PasswordsRemoved(o.contoso) - removed; n != 0 {
		t.Errorf("after Stop, %d client secrets deleted, want none", n)
	}

	// A job that took a row as the bulk action stopped finds it so as it
	// asks, under the bulk action's lock, and asks for nothing.
	b := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	h.mustStartBulk(o.blake, b)
	h.exec(`UPDATE bulk_actions SET status = 'stopped', stopped_at = now() WHERE id = $1`, b.Id)
	_, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.hr.Id, b.Id, o.hrKeys)
	if !errors.Is(err, bindings.ErrBulkActionStopped) {
		t.Errorf("asking for a stopped bulk action: %v, want ErrBulkActionStopped", err)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE bulk_action_id = $1`, b.Id); n != 0 {
		t.Errorf("%d cleanups queued for a stopped bulk action", n)
	}

	// And a row taken after Stop, before its job asked, isn't started.
	c := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	h.mustStartBulk(o.blake, c)
	r := h.bulkRunner()
	r.BeforeRow = func(int) {
		h.exec(`UPDATE bulk_actions SET status = 'stopped', stopped_at = now() WHERE id = $1`, c.Id)
	}
	h.runBulk(r, c.Id)
	if row := h.rowOf(o.blake, c.Id, o.hr.Id); row.State != api.BulkActionItemState(bulk.StateNotStarted) ||
		h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Errorf("a row taken as its bulk action stopped: %+v, want not started, nothing deleted", row)
	}
}

// failTakes makes every job's take of an app registration's queued
// cleanups fail as a whole, as a database that hiccups would, while
// anything else may change them, until the test ends or it's undone.
func (h *harness) failTakes(appID uuid.UUID) (undo func()) {
	h.t.Helper()
	name := "bulk_fail_" + strings.ReplaceAll(appID.String(), "-", "")
	for _, q := range []string{
		`CREATE FUNCTION ` + name + `() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'the database hiccups'; END $$`,
		`CREATE TRIGGER ` + name + ` BEFORE UPDATE ON expired_client_secret_cleanups
			FOR EACH ROW WHEN (OLD.app_registration_id = '` + appID.String() + `' AND NEW.lease IS NOT NULL AND NEW.lease IS DISTINCT FROM OLD.lease)
			EXECUTE FUNCTION ` + name + `()`,
	} {
		if _, err := h.db.Owner.Exec(h.t.Context(), q); err != nil {
			h.t.Fatal(err)
		}
	}
	return func() {
		if _, err := h.db.Owner.Exec(h.t.Context(), `DROP TRIGGER `+name+` ON expired_client_secret_cleanups`); err != nil {
			h.t.Fatal(err)
		}
	}
}

// TestBulkFailedRowLetsGoOfItsCleanups covers a row that fails in a way
// that may pass every time it's tried: it ends, as failed with why, what it
// asked for and that nothing holds or has decided to delete, so nothing is
// deleted after it says it failed, or after its bulk action is audited as
// finished; the app registration's page keeps them, saying why; and the row
// says what came of each (the reviewer's probes, SF3 and SF-A).
func TestBulkFailedRowLetsGoOfItsCleanups(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	h.mustStartBulk(o.blake, a)
	undo := h.failTakes(o.hr.Id)
	r := h.bulkRunner()
	for range bulk.MaxRetries + 2 {
		h.runBulk(r, a.Id)
		h.due(a.Id)
	}
	row := h.rowOf(o.blake, a.Id, o.hr.Id)
	want := "2 weren't deleted: Lookout hit an error it didn't expect each time it tried, so it stopped. Check Lookout's logs."
	if row.State != api.BulkActionItemState(bulk.StateFailed) || deref(row.Message) != want {
		t.Fatalf("the row: %s %q, want failed, %q", row.State, deref(row.Message), want)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE bulk_action_id = $1 AND requested_at IS NULL
		AND cleanup_error = 'The bulk action that asked for this cleanup hit an error Lookout didn''t expect each time it tried, so Lookout stopped trying to clean it up. Check Lookout''s logs, then ask again.'`, a.Id); n != 2 {
		t.Errorf("%d of its cleanups ended as failed, saying why, want both, kept for the page", n)
	}
	undo()
	ids, err := dbqOf(h).ListAppRegistrationsWithExpiredCleanups(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(ids, o.hr.Id) {
		t.Error("the cleanup scheduler would delete what the failed row asked for")
	}
	if got := h.bulkAction(o.blake, a.Id); got.Status != api.BulkActionStatus(bulk.StatusFinished) || got.Counts.Failed != 1 {
		t.Errorf("the bulk action: %+v, want it finished, its row failed", got.Counts)
	}
}

// TestBulkGivingUpWaitsOnWhatsDecided covers a row that gives up while one
// of its client secrets is decided, as Lookout couldn't tell whether an
// earlier try deleted it, and another isn't: the one not decided ends,
// failed, and is recorded so; the row waits for the decided one; and its
// result counts both (the reviewer's probe, SF-A).
func TestBulkGivingUpWaitsOnWhatsDecided(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	h.mustStartBulk(o.blake, a)
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.hr.Id, a.Id, o.hrKeys); err != nil {
		t.Fatal(err)
	}
	decided, other := o.hrKeys[0], o.hrKeys[1]
	h.exec(`UPDATE expired_client_secret_cleanups SET deleting_at = now(), deleting_role = 'team_owner' WHERE key_id = $1`, decided)
	h.exec(`UPDATE bulk_action_items SET state = 'running', attempts = 1, retries = $2, lease_until = now() - interval '1 second'
		WHERE bulk_action_id = $1`, a.Id, bulk.MaxRetries)
	undo := h.failTakes(o.hr.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	if row := h.rowOf(o.blake, a.Id, o.hr.Id); row.State != api.BulkActionItemState(bulk.StateRunning) {
		t.Fatalf("after giving up with one decided: %s %q, want it waiting for it", row.State, deref(row.Message))
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND requested_at IS NULL`, other); n != 1 {
		t.Error("the one not decided wasn't ended")
	}
	undo()
	h.due(a.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	row := h.rowOf(o.blake, a.Id, o.hr.Id)
	want := "Deleted 1 of 2 client secrets. Lookout hit an error it didn't expect each time it tried, so it stopped. Check Lookout's logs."
	if row.State != api.BulkActionItemState(bulk.StateFailed) || deref(row.Message) != want || !sameKeys(row.DeletedKeyIds, []uuid.UUID{decided}) {
		t.Errorf("the row: %s %q %v, want failed, %q", row.State, deref(row.Message), row.DeletedKeyIds, want)
	}
}

// TestBulkGivingUpWaitsOnWhatsHeld covers a row that gives up while
// another job holds one of its cleanups: the one no job holds ends, failed;
// the held one is left to that job; and the row waits for it.
func TestBulkGivingUpWaitsOnWhatsHeld(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	h.mustStartBulk(o.blake, a)
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.hr.Id, a.Id, o.hrKeys); err != nil {
		t.Fatal(err)
	}
	held, other := o.hrKeys[0], o.hrKeys[1]
	h.exec(`UPDATE expired_client_secret_cleanups SET lease = gen_random_uuid(), lease_until = now() + interval '5 minutes' WHERE key_id = $1`, held)
	h.exec(`UPDATE bulk_action_items SET state = 'running', attempts = 1, retries = $2, lease_until = now() - interval '1 second'
		WHERE bulk_action_id = $1`, a.Id, bulk.MaxRetries)
	// Taking the one no job holds fails as a whole, and the row's retries
	// are spent.
	h.failTakes(o.hr.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND requested_at IS NOT NULL`, held); n != 1 {
		t.Error("a cleanup another job holds was ended")
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND requested_at IS NULL`, other); n != 1 {
		t.Error("the cleanup no job holds wasn't ended")
	}
	if row := h.rowOf(o.blake, a.Id, o.hr.Id); row.State != api.BulkActionItemState(bulk.StateRunning) {
		t.Errorf("the row: %s %q, want it waiting for the job that holds its cleanup", row.State, deref(row.Message))
	}
}

// TestBulkStopEndsWhatsAskedAndNotDecided covers Stop when rows have asked
// and wait, as Entra can't be read: what they asked for and nothing has
// decided to delete ends, as stopped, and the app registration's page keeps
// it, so nothing more is deleted once Entra answers again, but for what was
// decided, which settles; and each row says so (the reviewer's probe,
// SF-B).
func TestBulkStopEndsWhatsAskedAndNotDecided(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id, o.build.Id}})
	h.mustStartBulk(o.blake, a)
	h.graph.FailApplicationReads(o.contoso, o.hr.ObjectId, true)
	h.graph.FailApplicationReads(o.contoso, o.build.ObjectId, true)
	h.runBulk(h.bulkRunner(), a.Id)
	for _, id := range []uuid.UUID{o.hr.Id, o.build.Id} {
		if row := h.rowOf(o.blake, a.Id, id); row.State != api.BulkActionItemState(bulk.StateRunning) || row.NextTryAt == nil {
			t.Fatalf("%s before Stop: %s, want it waiting to try again", row.Name, row.State)
		}
	}
	// One of HR Portal's is decided, as Lookout couldn't tell whether an
	// earlier try deleted it.
	decided := o.hrKeys[0]
	h.exec(`UPDATE expired_client_secret_cleanups SET deleting_at = now(), deleting_role = 'team_owner' WHERE key_id = $1`, decided)
	wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE bulk_action_id = $1 AND requested_at IS NULL
		AND cleanup_error LIKE 'The bulk action that asked for this cleanup was stopped%'`, a.Id); n != 2 {
		t.Errorf("Stop ended %d of the queued cleanups, saying why, want the 2 not decided", n)
	}
	h.graph.FailApplicationReads(o.contoso, o.hr.ObjectId, false)
	h.graph.FailApplicationReads(o.contoso, o.build.ObjectId, false)
	removed := h.graph.PasswordsRemoved(o.contoso)
	r := h.bulkRunner()
	for range 3 {
		h.due(a.Id)
		h.runBulk(r, a.Id)
	}
	if n := h.graph.PasswordsRemoved(o.contoso) - removed; n != 1 {
		t.Errorf("%d client secrets deleted after Stop, want only the 1 decided", n)
	}
	for _, c := range []struct {
		id    uuid.UUID
		state bulk.State
		want  string
	}{
		{o.hr.Id, bulk.StateDone, "Deleted 1 of 2 client secrets. Stopped before Lookout deleted the other one."},
		{o.build.Id, bulk.StateNotStarted, "Stopped before Lookout deleted its expired client secret."},
	} {
		if row := h.rowOf(o.blake, a.Id, c.id); row.State != api.BulkActionItemState(c.state) || deref(row.Message) != c.want {
			t.Errorf("%s: %s %q, want %s, %q", row.Name, row.State, deref(row.Message), c.state, c.want)
		}
	}
	got := h.bulkAction(o.blake, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusStopped) || got.EndedAt == nil {
		t.Errorf("the bulk action: %+v, want it stopped and ended", got)
	}
	if wait, err := r.Run(t.Context(), a.Id); err != nil || wait != 0 {
		t.Errorf("running it once it has ended: wait %s, %v; want nothing to do", wait, err)
	}
}

// TestBulkRowHearsItWasAskedForAgain covers a client secret a bulk action's
// row asked for, which its person then asks for on its own: their request
// takes it over, keeping the tries it has had, and the row says who asked
// again rather than waiting on it or claiming it.
func TestBulkRowHearsItWasAskedForAgain(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	h.mustStartBulk(o.blake, a)
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.hr.Id, a.Id, o.hrKeys); err != nil {
		t.Fatal(err)
	}
	// Asking twice for one row is refused: it asks once.
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.hr.Id, a.Id, o.hrKeys); err == nil {
		t.Error("a row asked twice")
	}
	h.exec(`UPDATE expired_client_secret_cleanups SET tries = 1 WHERE key_id = $1`, o.hrKeys[1])
	wantStatus(t, h.cleanUpExpired(o.dana, o.hr.Id, o.hrKeys[1]), http.StatusForbidden)
	wantStatus(t, h.cleanUpExpired(o.avery, o.hr.Id, o.hrKeys[1]), http.StatusAccepted)
	if n := h.count(`SELECT tries FROM expired_client_secret_cleanups WHERE key_id = $1 AND bulk_action_id IS NULL`, o.hrKeys[1]); n != 1 {
		t.Errorf("asked for again, it has %d tries, want the 1 it had", n)
	}
	h.exec(`UPDATE bulk_action_items SET state = 'running', attempts = 1, lease_until = now() - interval '1 second' WHERE bulk_action_id = $1`, a.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	row := h.rowOf(o.blake, a.Id, o.hr.Id)
	avery := fakeIdentity("operator").DisplayName
	want := "Deleted 1 of 2 client secrets. " + avery +
		" asked for the other one to be cleaned up again, so Lookout cleans it up for them. Reload the app registration to see how it went."
	if row.State != api.BulkActionItemState(bulk.StateDone) || deref(row.Message) != want || !sameKeys(row.DeletedKeyIds, o.hrKeys[:1]) {
		t.Errorf("HR Portal's row: %s %q %v, want done, %q", row.State, deref(row.Message), row.DeletedKeyIds, want)
	}

	// A row whose every client secret is asked for again ends skipped, as
	// asked_again, saying who.
	b := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id}})
	h.mustStartBulk(o.blake, b)
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.build.Id, b.Id, []uuid.UUID{o.buildKey}); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, h.cleanUpExpired(o.avery, o.build.Id, o.buildKey), http.StatusAccepted)
	h.exec(`UPDATE bulk_action_items SET state = 'running', attempts = 1, lease_until = now() - interval '1 second' WHERE bulk_action_id = $1`, b.Id)
	h.runBulk(h.bulkRunner(), b.Id)
	row = h.rowOf(o.blake, b.Id, o.build.Id)
	want = avery + " asked for its expired client secret to be cleaned up again, so Lookout cleans it up for them. Reload the app registration to see how it went."
	if row.State != api.BulkActionItemState(bulk.StateSkipped) || deref(row.Reason) != "asked_again" || deref(row.Message) != want {
		t.Errorf("Build Pipeline's row: %s %s %q, want skipped, asked_again, %q", row.State, deref(row.Reason), deref(row.Message), want)
	}
}

// TestBulkMigrationGoesDownAndUp covers migration 00071 going down and up
// again on a database with bulk actions, budgets, and cleanups that name a
// bulk action.
func TestBulkMigrationGoesDownAndUp(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id, o.build.Id}})
	h.mustStartBulk(o.blake, a)
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.hr.Id, a.Id, o.hrKeys); err != nil {
		t.Fatal(err)
	}
	h.exec(`INSERT INTO bulk_write_budgets (entra_tenant_id, full_at) VALUES ($1, now())`, o.contoso)
	sqlDB := stdlib.OpenDBFromPool(h.db.Owner)
	defer func() { _ = sqlDB.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []func() error{
		func() error { _, err := p.DownTo(t.Context(), 70); return err },
		func() error { _, err := p.UpTo(t.Context(), 71); return err },
		func() error { _, err := p.DownTo(t.Context(), 70); return err },
		func() error { _, err := p.Up(t.Context()); return err },
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE app_registration_id = $1`, o.hr.Id); n != 2 {
		t.Errorf("%d of HR Portal's queued cleanups kept across the migration, want 2", n)
	}
}

// TestBulkRefusalStaysFinal covers a client secret Graph refuses to delete:
// the row asks only once, so taking it again, as after a crash, neither asks
// for it again nor calls Graph again.
func TestBulkRefusalStaysFinal(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id}})
	h.mustStartBulk(o.blake, a)
	h.graph.RefuseNextRemovePasswords(o.contoso, 1, &azure.GraphError{Status: http.StatusForbidden, Code: "Authorization_RequestDenied", Message: "fake: no"})
	h.runBulk(h.bulkRunner(), a.Id)
	removed := h.graph.PasswordsRemoved(o.contoso)
	row := h.rowOf(o.blake, a.Id, o.build.Id)
	if row.State != api.BulkActionItemState(bulk.StateFailed) || len(row.DeletedKeyIds) != 0 {
		t.Fatalf("Build Pipeline's row: %+v, want it failed, nothing deleted", row)
	}
	// Taken again, as after a crash.
	h.exec(`UPDATE bulk_actions SET status = 'running', ended_at = NULL WHERE id = $1`, a.Id)
	h.exec(`UPDATE bulk_action_items SET state = 'running', finished_at = NULL, lease_until = now() - interval '1 second' WHERE bulk_action_id = $1`, a.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	if n := h.graph.PasswordsRemoved(o.contoso) - removed; n != 0 {
		t.Errorf("removePassword called %d more times, want none: a refusal is final", n)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND requested_at IS NOT NULL`, o.buildKey); n != 0 {
		t.Error("the refused client secret was queued again")
	}
	if row := h.rowOf(o.blake, a.Id, o.build.Id); row.State != api.BulkActionItemState(bulk.StateFailed) {
		t.Errorf("after it was taken again: %+v, want it still failed", row)
	}
}

// TestBulkStopAsksForNothingMore covers a row waiting to try again when its
// bulk action is stopped: it finishes what it asked for, and asks for
// nothing more, such as a client secret that expired since.
func TestBulkStopAsksForNothingMore(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id, o.hr.Id}})
	h.mustStartBulk(o.blake, a)
	h.graph.FailNextRemovePasswords(o.contoso, 1)
	r := h.bulkRunner()
	r.Parallel = 1
	h.runBulk(r, a.Id)
	if row := h.rowOf(o.blake, a.Id, o.build.Id); row.State != api.BulkActionItemState(bulk.StateRunning) || row.NextTryAt == nil {
		t.Fatalf("Build Pipeline's row: %+v, want it waiting to try again", row)
	}
	wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
	later := o.addExpired(o.build.ObjectId, "later", 48*time.Hour)
	h.sync(o.contoso)
	h.due(a.Id)
	h.runBulk(r, a.Id)
	row := h.rowOf(o.blake, a.Id, o.build.Id)
	if row.State != api.BulkActionItemState(bulk.StateDone) || !sameKeys(row.DeletedKeyIds, []uuid.UUID{o.buildKey}) {
		t.Errorf("Build Pipeline's row after Stop: %+v, want it done with what it asked for", row)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1`, later); n != 0 {
		t.Error("after Stop, the row asked for a client secret it hadn't")
	}
	if got := h.bulkAction(o.blake, a.Id); got.Status != api.BulkActionStatus(bulk.StatusStopped) || got.EndedAt == nil {
		t.Errorf("after its last row: %+v, want it stopped and ended", got)
	}
}

// TestBulkRowSaysWhatItLeft covers a row's result counting each client
// secret once, by what came of it last, and saying why any wasn't deleted:
// one exempted since the bulk action was prepared is left and named, never
// silently; and a delete tried again isn't counted twice, nor does the
// result read as still trying.
func TestBulkRowSaysWhatItLeft(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id, o.build.Id}})
	// One of HR Portal's is exempted since.
	hr := o.detail(o.hr.Id).AppRegistration
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.hr.Id)+"/client-secrets/"+secretID(t, hr, "old-ci").String()+"/exemption",
		api.SetExemptionRequest{Reason: "Still in use by the vendor.", ExpiryWarnings: true}), http.StatusOK)
	h.mustStartBulk(o.blake, a)
	// Build Pipeline's delete fails once, in a way that may pass.
	h.graph.FailNextRemovePasswords(o.contoso, 1)
	r := h.bulkRunner()
	r.Parallel = 1
	h.runBulk(r, a.Id)
	h.due(a.Id)
	h.runBulk(r, a.Id)

	row := h.rowOf(o.blake, a.Id, o.hr.Id)
	if row.State != api.BulkActionItemState(bulk.StateDone) || len(row.DeletedKeyIds) != 1 || row.Message == nil ||
		*row.Message != "Deleted 1 of 2 client secrets. The other one is exempt: remove the exemption, then ask again." {
		t.Errorf("HR Portal's row: %+v (%s), want it done, saying the other is exempt", row, deref(row.Message))
	}
	row = h.rowOf(o.blake, a.Id, o.build.Id)
	if row.State != api.BulkActionItemState(bulk.StateDone) || row.Message == nil || *row.Message != "Deleted 1 client secret." || row.Attempts != 2 {
		t.Errorf("Build Pipeline's row: %+v (%s), want it done, Deleted 1 client secret, after two tries", row, deref(row.Message))
	}
	if got := h.bulkAction(o.blake, a.Id); got.ClientSecretsDeleted != 2 || got.Counts.Done != 2 {
		t.Errorf("counts: %+v, %d deleted; want both rows done, 2 deleted", got.Counts, got.ClientSecretsDeleted)
	}
}

// TestBulkRowWaitsOnlyAsCleanupAllows covers a row whose client secret
// can't be deleted for a reason that may pass: it waits while Clean up
// expired tries again, as its own 3 tries bound, then fails, saying why.
func TestBulkRowWaitsOnlyAsCleanupAllows(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id}})
	h.mustStartBulk(o.blake, a)
	h.graph.FailApplicationReads(o.contoso, o.build.ObjectId, true)
	r := h.bulkRunner()
	for i := range 6 {
		h.runBulk(r, a.Id)
		if row := h.rowOf(o.blake, a.Id, o.build.Id); row.State != api.BulkActionItemState(bulk.StateRunning) {
			if i+1 != bindings.ExpiredCleanupTries {
				t.Errorf("the row ended after %d tries, want %d, Clean up expired's own", i+1, bindings.ExpiredCleanupTries)
			}
			if row.State != api.BulkActionItemState(bulk.StateFailed) || row.Message == nil || strings.Contains(*row.Message, "try again.") {
				t.Errorf("the row: %+v (%s), want it failed, saying why", row, deref(row.Message))
			}
			return
		}
		h.due(a.Id)
	}
	t.Fatal("the row never ended")
}

// TestCleanupSchedulerLeavesBulkCleanups covers the cleanup scheduler
// leaving a live bulk action's queued cleanups to its own job, which paces
// them by the Entra tenant's bulk write budget, and taking them once the
// bulk action has ended.
func TestCleanupSchedulerLeavesBulkCleanups(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	h.mustStartBulk(o.blake, a)
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.hr.Id, a.Id, o.hrKeys); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE expired_client_secret_cleanups SET requested_at = now() - interval '10 minutes' WHERE bulk_action_id = $1`, a.Id)
	due := func() []uuid.UUID {
		ids, err := dbqOf(h).ListAppRegistrationsWithExpiredCleanups(t.Context(), 60)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if slices.Contains(due(), o.hr.Id) {
		t.Error("the cleanup scheduler takes a running bulk action's cleanups")
	}
	h.exec(`UPDATE bulk_actions SET status = 'finished', ended_at = now() WHERE id = $1`, a.Id)
	if !slices.Contains(due(), o.hr.Id) {
		t.Error("the cleanup scheduler leaves an ended bulk action's cleanups queued forever")
	}
}

// TestBulkStopEndsWhatsQueuedAgain covers a cleanup a job held, having
// decided to delete it, when Stop came: Stop leaves it to that job, whose
// try then fails in a way that may pass and queues it again, undecided. The
// row ends it, as Stop would have, and nothing is deleted after Stop.
func TestBulkStopEndsWhatsQueuedAgain(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id}})
	h.mustStartBulk(o.blake, a)
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.build.Id, a.Id, []uuid.UUID{o.buildKey}); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE bulk_action_items SET state = 'running', attempts = 1, lease_until = now() + interval '5 minutes' WHERE bulk_action_id = $1`, a.Id)
	// A job holds it, and has decided to delete it.
	h.exec(`UPDATE expired_client_secret_cleanups SET lease = gen_random_uuid(), lease_until = now() + interval '5 minutes',
		deleting_at = now(), deleting_role = 'team_owner' WHERE key_id = $1`, o.buildKey)
	wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND requested_at IS NOT NULL`, o.buildKey); n != 1 {
		t.Fatal("Stop ended a cleanup a job held and had decided")
	}
	// That job's read of Entra fails, and it queues the cleanup again for
	// another try (FailExpiredCleanup, again), and lets go of the row.
	h.exec(`UPDATE expired_client_secret_cleanups SET lease = NULL, lease_until = NULL, deleting_at = NULL, deleting_role = NULL,
		tries = tries + 1, cleanup_error = 'Microsoft Graph failed', failed_at = now() WHERE key_id = $1`, o.buildKey)
	h.exec(`UPDATE bulk_action_items SET lease_until = NULL, not_before = NULL WHERE bulk_action_id = $1`, a.Id)
	removed := h.graph.PasswordsRemoved(o.contoso)
	h.runBulk(h.bulkRunner(), a.Id)
	if n := h.graph.PasswordsRemoved(o.contoso) - removed; n != 0 {
		t.Errorf("%d client secrets deleted after Stop, from a cleanup queued again after it", n)
	}
	row := h.rowOf(o.blake, a.Id, o.build.Id)
	if want := "Stopped before Lookout deleted its expired client secret."; row.State != api.BulkActionItemState(bulk.StateNotStarted) || deref(row.Message) != want {
		t.Errorf("the row: %s %q, want not_started, %q", row.State, deref(row.Message), want)
	}
}

// TestBulkTakeoverDoesntRewriteAnEndedCleanup covers a bulk action ending a
// cleanup, as its row gives up, while another asks for the same client
// secret: whichever goes first, the row that ended it keeps saying it
// failed, rather than that someone asked for it again.
func TestBulkTakeoverDoesntRewriteAnEndedCleanup(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id}})
	h.mustStartBulk(o.blake, a)
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.build.Id, a.Id, []uuid.UUID{o.buildKey}); err != nil {
		t.Fatal(err)
	}
	b := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id}})
	h.mustStartBulk(o.blake, b)

	// The first ends it, as its row gives up, from a worker of its own, and
	// hasn't committed yet.
	other := dbtest.OtherProcess(t, h.pool)
	tx, err := other.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	q := dbqOf(h).WithTx(tx)
	why := "Lookout hit an error it didn't expect each time it tried, so it stopped. Check Lookout's logs."
	ended, err := q.FailBulkCleanups(t.Context(), dbq.FailBulkCleanupsParams{BulkActionID: &a.Id, CleanupError: &why})
	if err != nil || len(ended) != 1 {
		t.Fatalf("ended %v, %v; want the one", ended, err)
	}
	if err := bindings.RecordBulkOutcome(t.Context(), q, o.build.Id, a.Id, o.buildKey, bindings.BulkKeyOutcome{State: bindings.BulkKeyFailed, Message: why}); err != nil {
		t.Fatal(err)
	}
	// The second asks meanwhile, and waits for it.
	asked := make(chan error, 1)
	m := membershipOf(t, h, o.blake)
	go func() {
		_, err := h.rotator.RequestExpiredForBulk(context.WithoutCancel(t.Context()), m, o.build.Id, b.Id, []uuid.UUID{o.buildKey})
		asked <- err
	}()
	for deadline := time.Now().Add(10 * time.Second); ; {
		var waiting int
		if err := other.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the second ask never waited for the first")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-asked; err != nil {
		t.Fatal(err)
	}
	var outcome string
	if err := h.pool.QueryRow(t.Context(), `SELECT outcomes->$2->>'state' FROM bulk_action_items WHERE bulk_action_id = $1`, a.Id, o.buildKey.String()).Scan(&outcome); err != nil {
		t.Fatal(err)
	}
	if outcome != bindings.BulkKeyFailed {
		t.Errorf("the first row says its client secret %s, want still failed: it ended it before the second asked", outcome)
	}
}

// TestBulkStoppedCleanupsArentTakenByAnyJob covers a cleanup a job held, and
// had decided to delete, when Stop came, and that the job's failed try then
// queued again: any job that takes the app registration's cleanups, such as
// a single ask's (CleanUpExpiredWorker), ends it under the Organization's
// lock rather than deleting it, and the stopped row is told (the reviewer's
// probe, round 5).
func TestBulkStoppedCleanupsArentTakenByAnyJob(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.build.Id}})
	h.mustStartBulk(o.blake, a)
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.build.Id, a.Id, []uuid.UUID{o.buildKey}); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE bulk_action_items SET state = 'running', attempts = 1, lease_until = now() + interval '5 minutes' WHERE bulk_action_id = $1`, a.Id)
	h.exec(`UPDATE expired_client_secret_cleanups SET lease = gen_random_uuid(), lease_until = now() + interval '5 minutes',
		deleting_at = now(), deleting_role = 'team_owner' WHERE key_id = $1`, o.buildKey)
	wantStatus(t, h.call(o.blake, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
	h.exec(`UPDATE expired_client_secret_cleanups SET lease = NULL, lease_until = NULL, deleting_at = NULL, deleting_role = NULL,
		tries = tries + 1, cleanup_error = 'Microsoft Graph failed', failed_at = now() WHERE key_id = $1`, o.buildKey)
	removed := h.graph.PasswordsRemoved(o.contoso)
	// The job that held it runs again, as River retries it.
	if _, err := h.rotator.CleanUpExpired(t.Context(), o.build.Id); err != nil {
		t.Fatal(err)
	}
	if n := h.graph.PasswordsRemoved(o.contoso) - removed; n != 0 {
		t.Errorf("%d client secrets deleted after Stop by a cleanup job's take", n)
	}
	var state, reason string
	if err := h.pool.QueryRow(t.Context(), `SELECT outcomes->$2->>'state', outcomes->$2->>'reason' FROM bulk_action_items WHERE bulk_action_id = $1`,
		a.Id, o.buildKey.String()).Scan(&state, &reason); err != nil {
		t.Fatal(err)
	}
	if state != bindings.BulkKeySkipped || reason != bindings.BulkReasonStopped {
		t.Errorf("the stopped row records its client secret as %s (%s), want skipped, stopped", state, reason)
	}
	if n := h.count(`SELECT count(*) FROM expired_client_secret_cleanups WHERE key_id = $1 AND requested_at IS NULL AND cleanup_error = $2`,
		o.buildKey, bindings.BulkStoppedCleanup); n != 1 {
		t.Error("the cleanup isn't ended, saying the bulk action stopped, on the app registration's page")
	}
}

// TestBulkAskLocksInKeyOrder covers an ask naming client secrets out of key
// ID order while a bulk action ends the same cleanups, which it locks in key
// ID order: neither deadlocks, as the ask locks them in that order too.
func TestBulkAskLocksInKeyOrder(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	a := h.mustPrepareBulk(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{o.hr.Id}})
	h.mustStartBulk(o.blake, a)
	if _, err := h.rotator.RequestExpiredForBulk(t.Context(), membershipOf(t, h, o.blake), o.hr.Id, a.Id, o.hrKeys); err != nil {
		t.Fatal(err)
	}
	keys := slices.Clone(o.hrKeys)
	slices.SortFunc(keys, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
	first, second := keys[0], keys[1]
	// A bulk action ends them, holding the first, in key ID order.
	other := dbtest.OtherProcess(t, h.pool)
	tx, err := other.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM expired_client_secret_cleanups WHERE key_id = $1 FOR UPDATE`, first); err != nil {
		t.Fatal(err)
	}
	// Someone asks for both, the second first, and waits for the first.
	asked := make(chan error, 1)
	go func() {
		asked <- h.cleanUpExpiredRaw(o.avery, o.hr.Id, second, first)
	}()
	waitForLockWait(t, other)
	// The bulk action then locks the second: had the ask locked it first,
	// this would deadlock, and Postgres would end one of them.
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM expired_client_secret_cleanups WHERE key_id = $1 FOR UPDATE NOWAIT`, second); err != nil {
		t.Fatalf("the second cleanup was already locked by the ask, out of key ID order: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-asked; err != nil {
		t.Fatal(err)
	}
}

// waitForLockWait waits until a query on the test's database waits for a
// lock, looking through pool.
func waitForLockWait(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; {
		var waiting int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing waited for the lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// cleanUpExpiredRaw asks, as b, for keys to be cleaned up, without failing
// the test from another goroutine: it returns an error unless it's queued.
func (h *harness) cleanUpExpiredRaw(b *browser, appID uuid.UUID, keys ...uuid.UUID) error {
	raw, err := json.Marshal(api.CleanUpExpiredRequest{KeyIds: keys})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(context.WithoutCancel(h.t.Context()), http.MethodPost, h.base+cleanUpExpiredPath(appID), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(session.CSRFHeader, b.csrf)
	res, err := b.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusAccepted {
		return fmt.Errorf("asking answered %d", res.StatusCode)
	}
	return nil
}

// TestBulkRowsSayTheirEntraTenant: two app registrations of one name in two
// Entra tenants are told apart on a bulk action's rows by their tenant's
// name, which a row no longer has once its tenant is removed (#468).
func TestBulkRowsSayTheirEntraTenant(t *testing.T) {
	parallel(t)
	o := newBulkOrg(t)
	h := o.h
	h.exec(`UPDATE app_registrations SET display_name = $2 WHERE id = $1`, o.fabrOrders.Id, o.hr.DisplayName)
	a := h.mustPrepareBulk(o.avery, everything())

	tenants := func() map[uuid.UUID]string {
		t.Helper()
		out := map[uuid.UUID]string{}
		for _, it := range h.bulkItems(o.avery, a.Id, "", 25) {
			if it.Name != o.hr.DisplayName {
				continue
			}
			name := ""
			if it.EntraTenantName != nil {
				name = *it.EntraTenantName
			}
			out[it.ObjectId] = name
		}
		return out
	}
	want := map[uuid.UUID]string{o.hr.Id: o.tenantName(o.contoso), o.fabrOrders.Id: o.tenantName(o.fabr)}
	if got := tenants(); !maps.Equal(got, want) || want[o.hr.Id] == want[o.fabrOrders.Id] {
		t.Errorf("the two rows named %q say tenants %v, want %v", o.hr.DisplayName, got, want)
	}

	wantStatus(t, o.removeTenant(o.fabr), http.StatusNoContent)
	want[o.fabrOrders.Id] = ""
	if got := tenants(); !maps.Equal(got, want) {
		t.Errorf("once Fabrikam is removed, the rows say tenants %v, want %v", got, want)
	}
}
