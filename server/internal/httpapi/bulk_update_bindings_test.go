package httpapi_test

// Rotation bindings updated to the current defaults, in bulk
// (defaults-grandfathering.md §2, "Update many"):
// rotation_bindings.update_to_defaults updates the values ticked, of each
// binding, to its own Team's current defaults, by the rules of an edit of
// that binding, as the person who started it.

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// prepareUpdate prepares, as b, an update of the bindings sel holds, and
// fails the test unless it's prepared.
func (h *harness) prepareUpdate(b *browser, sel api.BulkSelection) api.BulkAction {
	h.t.Helper()
	res := h.call(b, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{Action: api.BulkActionName(bulk.UpdateToDefaults), Selection: sel})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.BulkAction](h.t, res)
}

// startUpdate starts, as b, update a of the values.
func (h *harness) startUpdate(b *browser, a api.BulkAction, values ...api.RotationValueField) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, bulkActionPath(a.Id)+"/start", api.StartBulkActionRequest{Confirm: a.ConfirmPhrase, Values: &values})
}

// update prepares, starts and runs an update of the bindings ids, as b, and
// returns its rows, by their Key Vault secret's name.
func (o *differingOrg) update(b *browser, ids []uuid.UUID, values ...api.RotationValueField) (api.BulkAction, map[string]api.BulkActionItem) {
	o.h.t.Helper()
	a := o.h.prepareUpdate(b, api.BulkSelection{Ids: &ids})
	wantStatus(o.h.t, o.h.startUpdate(b, a, values...), http.StatusAccepted)
	o.h.runBulk(o.h.bulkRunner(), a.Id)
	return o.h.bulkAction(b, a.Id), o.rows(b, a.Id)
}

// rows is a bulk action's rows, by their Key Vault secret's name.
func (o *differingOrg) rows(b *browser, id uuid.UUID) map[string]api.BulkActionItem {
	o.h.t.Helper()
	out := map[string]api.BulkActionItem{}
	for name, it := range o.h.rowsByName(b, id) {
		_, secret, _ := strings.Cut(name, " / ")
		out[secret] = it
	}
	return out
}

// has fails the test unless binding id's schedule is want.
func (o *differingOrg) has(what string, id uuid.UUID, want schedule5) {
	o.h.t.Helper()
	var got schedule5
	if err := o.h.pool.QueryRow(o.h.t.Context(), `SELECT lifetime_days, heads_up_offset_days, rotation_threshold_days,
		deletion_warning_offset_days, grace_period_days FROM rotation_bindings WHERE id = $1`, id).Scan(&got[0], &got[1], &got[2], &got[3], &got[4]); err != nil {
		o.h.t.Fatal(err)
	}
	if got != want {
		o.h.t.Errorf("%s's schedule: %v, want %v", what, got, want)
	}
}

// TestBulkUpdateToDefaults covers enforcing a Locked Lifetime on every
// binding whose own differs: each takes its own Team's current default, and
// keeps every other value; one whose values wouldn't fit together, and one
// whose Entra tenant would refuse them, are left as they are, saying why;
// each edit is audited as one of that binding, by the person who started it,
// naming the bulk action; and the list then holds only those left.
func TestBulkUpdateToDefaults(t *testing.T) {
	parallel(t)
	o := newDifferingOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.avery, o.fabrOrders.Id, o.payments.Id), http.StatusOK)
	h.exec(`UPDATE entra_tenants SET password_lifetime_status = 'set', password_lifetime_days = 60 WHERE tenant_id = $1`, o.fabr)
	pays := o.bind(o.hr, "pays", schedule5{180, 50, 30, 20, 3}, 100)
	export := o.bind(o.export, "export", schedule5{90, 60, 45, 15, 1}, 100)
	misfit := o.bind(o.build, "misfit", schedule5{180, 120, 100, 15, 0}, 150)
	refused := o.bind(o.fabrOrders, "refused", schedule5{180, 60, 45, 15, 0}, 150)
	rotation := o.bind(o.hr, "rotation-only", schedule5{90, 60, 30, 15, 0}, 80)
	before := h.lastAuditID()

	a := h.prepareUpdate(o.avery, api.BulkSelection{BindingQuery: &api.DifferingBindingListQuery{Differs: new(api.BindingDiffersLifetime)}})
	if a.Counts.Total != 4 || a.Counts.Waiting != 4 || a.ConfirmPhrase == nil || *a.ConfirmPhrase != "update 4 rotation bindings" {
		t.Fatalf("prepared %+v, %v", a.Counts, a.ConfirmPhrase)
	}
	if q := a.Selection.BindingQuery; q == nil || q.Differs == nil || *q.Differs != api.BindingDiffersLifetime {
		t.Errorf("the selection it came from: %+v", a.Selection)
	}

	// Which values is chosen as it starts, and it must be some.
	path := bulkActionPath(a.Id) + "/start"
	wantError(t, h.call(o.avery, http.MethodPost, path, api.StartBulkActionRequest{Confirm: a.ConfirmPhrase}), http.StatusBadRequest, "bad_request")
	loose := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	wantError(t, loose.startUpdate(o.avery, a, []api.RotationValueField{}...), http.StatusBadRequest, "bad_request")
	wantError(t, loose.startUpdate(o.avery, a, "vaultUri"), http.StatusBadRequest, "bad_request")
	wantError(t, h.call(o.avery, http.MethodPost, path, api.StartBulkActionRequest{
		Confirm: new("update 3 rotation bindings"), Values: &[]api.RotationValueField{api.RotationValueLifetime},
	}), http.StatusUnprocessableEntity, "confirmation_mismatch")
	wantStatus(t, h.startUpdate(o.avery, a, api.RotationValueLifetime), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)

	got := h.bulkAction(o.avery, a.Id)
	if got.Status != api.BulkActionStatus(bulk.StatusFinished) || got.Counts.Done != 2 || got.Counts.Skipped != 2 {
		t.Fatalf("after its run: %s %+v, want 2 updated and 2 left as they are", got.Status, got.Counts)
	}
	// It says which values, so that trying the failed ones again updates the same.
	if a.Values != nil || got.Values == nil || !slices.Equal(*got.Values, []api.RotationValueField{api.RotationValueLifetime}) {
		t.Errorf("its values: %v as prepared, %v once run", a.Values, got.Values)
	}
	rows := o.rows(o.avery, a.Id)
	wantRow(t, "pays", rows["pays"], bulk.StateDone, "", "Updated Lifetime from 180 to 90 days.")
	wantRow(t, "export", rows["export"], bulk.StateDone, "", "Updated Lifetime from 90 to 150 days.")
	wantRow(t, "misfit", rows["misfit"], bulk.StateSkipped, "left_as_it_is", "Left as it is. The rotation must come after the client secret is created: fewer than 90 days before expiry, its Lifetime. "+
		"Rotate later or choose a longer Lifetime. The Heads-up email must go out after the client secret is created: fewer than 90 days before expiry, its Lifetime. "+
		"Send the Heads-up email later or choose a longer Lifetime.")
	wantRow(t, "refused", rows["refused"], bulk.StateSkipped, "left_as_it_is", "Left as it is. The app management policy of Entra tenant \"Fabrikam\" limits "+
		"client secrets to 60 days (passwordLifetime), so a Lifetime of 90 days would be refused. Choose a Lifetime of 60 days or less or ask an Entra admin to relax the policy.")
	if it := rows["pays"]; it.Name != "contoso-payments.vault.azure.net / pays" || it.ObjectId != pays || it.AppRegistrationId == nil || *it.AppRegistrationId != o.hr.Id {
		t.Errorf("pays's row: %+v", it)
	}
	o.has("pays", pays, schedule5{90, 50, 30, 20, 3})
	o.has("export", export, schedule5{150, 60, 45, 15, 1})
	o.has("misfit", misfit, schedule5{180, 120, 100, 15, 0})
	o.has("refused", refused, schedule5{180, 60, 45, 15, 0})
	o.has("rotation-only", rotation, schedule5{90, 60, 30, 15, 0})
	h.wantActedMarked(a.Id, 2)
	if got := secretNames(o.differing(o.avery, "differs=lifetimeDays")); !slices.Equal(got, []string{"misfit", "refused"}) {
		t.Errorf("a Lifetime still differs on %v, want only those left", got)
	}

	// Each is an edit of its binding, by Avery, naming the bulk action.
	entries := h.auditEntriesOf(before, audit.BindingUpdated)
	if len(entries) != 2 {
		t.Fatalf("%d edits audited, want 2", len(entries))
	}
	for _, e := range entries {
		var d struct {
			BulkActionID   uuid.UUID
			From, To       struct{ Schedule api.RotationSchedule }
			RotationQueued bool
		}
		if err := json.Unmarshal(e.details, &d); err != nil {
			t.Fatal(err)
		}
		if e.actor == nil || *e.actor != o.avery.accountID || e.role != "organization_admin" || d.BulkActionID != a.Id || d.RotationQueued {
			t.Errorf("audited %s", e)
		}
		if e.targetID == pays.String() && (d.From.Schedule != schedule5{180, 50, 30, 20, 3}.api() || d.To.Schedule != schedule5{90, 50, 30, 20, 3}.api()) {
			t.Errorf("pays's edit: %s", e.details)
		}
	}
	for _, action := range []audit.Action{audit.BulkActionStarted, audit.BulkActionFinished} {
		if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND target_id = $3
			AND details->>'action' = 'rotation_bindings.update_to_defaults'`, before, action, a.Id.String()); n != 1 {
			t.Errorf("%d %s entries, want 1", n, action)
		}
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE id > $1 AND action = $2 AND details->'values' = '["lifetimeDays"]'`,
		before, audit.BulkActionStarted); n != 1 {
		t.Error("starting it doesn't say which values it updates")
	}

	// Every value, of a few by ID, one of which has nothing to update.
	same := o.bind(o.hr, "same", schedule5{90, 60, 45, 15, 0}, 80)
	all := []api.RotationValueField{api.RotationValueGracePeriod, api.RotationValueRotationThreshold, api.RotationValueLifetime,
		api.RotationValueHeadsUpOffset, api.RotationValueDeletionWarningOffset}
	_, rows = o.update(o.avery, []uuid.UUID{pays, misfit, same}, all...)
	wantRow(t, "pays", rows["pays"], bulk.StateDone, "",
		"Updated Heads-up email from 50 to 60 days, Rotation from 30 to 45 days, Deletion warning email from 20 to 15 days and Grace period from 3 to 0 days.")
	wantRow(t, "misfit", rows["misfit"], bulk.StateDone, "", "Updated Lifetime from 180 to 90 days, Heads-up email from 120 to 60 days and Rotation from 100 to 45 days.")
	wantRow(t, "same", rows["same"], bulk.StateSkipped, "nothing_to_update", "Nothing to update.")
	o.has("pays", pays, schedule5{90, 60, 45, 15, 0})
	o.has("misfit", misfit, schedule5{90, 60, 45, 15, 0})

	// One that differs, but not in the values ticked.
	_, rows = o.update(o.avery, []uuid.UUID{rotation}, api.RotationValueLifetime)
	wantRow(t, "rotation-only", rows["rotation-only"], bulk.StateSkipped, "nothing_to_update", "Nothing to update.")
}

// TestBulkUpdateSelections covers what an update may be of: a Team owner's
// own Teams' bindings, with anyone else's skipped by ID; and what the
// endpoints refuse.
func TestBulkUpdateSelections(t *testing.T) {
	parallel(t)
	o := newDifferingOrg(t)
	h := o.h
	mine := o.bind(o.hr, "mine", schedule5{180, 60, 45, 15, 0}, 80)
	theirs := o.bind(o.export, "theirs", schedule5{90, 60, 45, 15, 0}, 80)

	a := h.prepareUpdate(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{mine, theirs}})
	if a.Counts.Waiting != 1 || a.Counts.Skipped != 1 || a.ConfirmPhrase != nil {
		t.Errorf("prepared %+v, %v", a.Counts, a.ConfirmPhrase)
	}
	wantRow(t, "theirs", o.rows(o.blake, a.Id)["theirs"], bulk.StateSkipped, "forbidden",
		"Only the Operations Team's Team owners and Organization admins can update it.")
	prepare := func(b *browser, action bulk.Action, sel api.BulkSelection) *response {
		return h.call(b, http.MethodPost, bulkActionsPath, api.PrepareBulkActionRequest{Action: api.BulkActionName(action), Selection: sel})
	}
	every := api.BulkSelection{BindingQuery: &api.DifferingBindingListQuery{}}
	wantError(t, prepare(o.blake, bulk.UpdateToDefaults, api.BulkSelection{BindingQuery: &api.DifferingBindingListQuery{TeamId: &o.ops.Id}}),
		http.StatusForbidden, "forbidden")
	if a := h.prepareUpdate(o.blake, every); a.Counts.Total != 1 {
		t.Errorf("Blake's update of every one that differs has %d, want only their own Team's", a.Counts.Total)
	}
	if a := h.prepareUpdate(o.avery, api.BulkSelection{BindingQuery: &api.DifferingBindingListQuery{}, Except: &[]uuid.UUID{mine}}); a.Counts.Total != 1 {
		t.Errorf("all but one of the 2 has %d", a.Counts.Total)
	}
	wantStatus(t, prepare(o.avery, bulk.DeleteTeams, every), http.StatusBadRequest)
	wantStatus(t, prepare(o.avery, bulk.RemoveMembers, every), http.StatusBadRequest)
	wantStatus(t, prepare(o.avery, bulk.UpdateToDefaults, teamsQuery("", false)), http.StatusBadRequest)
	del := h.prepareDelete(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{o.ops.Id}})
	wantStatus(t, h.startUpdate(o.avery, del, api.RotationValueLifetime), http.StatusBadRequest)
}

// updateWorkerRunner is a runner of bulk updates' rows as the worker is:
// another process, with a pool of its own, so a row's transaction can be
// open while the API answers.
func (h *harness) updateWorkerRunner() *bulk.Runner {
	h.t.Helper()
	pool := dbtest.OtherProcess(h.t, h.pool)
	rotator, err := bindings.NewRotator(pool, bindings.RotatorOptions{Graph: h.graph, KeyVault: h.keyVault, Recorder: h.recorder})
	if err != nil {
		h.t.Fatal(err)
	}
	return bulk.NewRunner(pool, rotator, h.claims, h.teams, h.recorder, nil)
}

// TestBulkUpdateChecksEachRowAsItRuns covers what changes after a bulk
// update started, up to the moment before a row's transaction takes the
// Organization's lock: the row updates the binding as it is by then, to the
// defaults as they are by then, so it undoes no one's edit; and someone who
// has lost the right to edit it changes nothing.
func TestBulkUpdateChecksEachRowAsItRuns(t *testing.T) {
	parallel(t)
	o := newDifferingOrg(t)
	h := o.h
	edited := o.bind(o.hr, "edited", schedule5{180, 60, 45, 15, 0}, 100)
	a := h.prepareUpdate(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{edited}})
	wantStatus(t, h.startUpdate(o.blake, a, api.RotationValueLifetime), http.StatusAccepted)
	r := h.updateWorkerRunner()
	r.BeforeAct = func(int) {
		wantStatus(t, h.call(o.avery, http.MethodPut, bindingPath(o.hr.Id, edited), api.UpdateRotationBindingRequest{
			VaultUri: new("https://contoso-moved.vault.azure.net/"), KeyVaultSecretName: "renamed",
			Schedule: schedule5{170, 50, 40, 20, 2}.api(), ExtraRecipients: &api.ExtraRecipients{"new@contoso.example"},
		}), http.StatusOK)
		wantStatus(t, o.setTeamDefaults(o.avery, o.payments.Id, api.TeamDefaultValues{LifetimeDays: new(120)}), http.StatusOK)
	}
	h.runBulk(r, a.Id)
	if got := h.bulkItems(o.blake, a.Id, "", 25)[0]; got.Message == nil || *got.Message != "Updated Lifetime from 170 to 120 days." {
		t.Errorf("the row: %v", got.Message)
	}
	o.has("edited", edited, schedule5{120, 50, 40, 20, 2})
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND vault_uri = 'https://contoso-moved.vault.azure.net/'
		AND key_vault_secret_name = 'renamed' AND extra_recipients = '{new@contoso.example}' AND rotation_requested_at IS NOT NULL`, edited); n != 1 {
		t.Error("the row undid the edit made after it was prepared")
	}

	// Blake stops being a Team owner of Payments as the second row acts.
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.dana.accountID, api.TeamRoleOwner), http.StatusCreated)
	first := o.bind(o.hr, "a-first", schedule5{180, 60, 45, 15, 0}, 100)
	second := o.bind(o.hr, "b-second", schedule5{180, 60, 45, 15, 0}, 100)
	third := o.bind(o.hr, "c-third", schedule5{180, 60, 45, 15, 0}, 100)
	a = h.prepareUpdate(o.blake, api.BulkSelection{Ids: &[]uuid.UUID{first, second, third}})
	wantStatus(t, h.startUpdate(o.blake, a, api.RotationValueLifetime), http.StatusAccepted)
	r = h.updateWorkerRunner()
	r.Parallel = 1
	r.BeforeAct = func(position int) {
		if position == 2 {
			wantStatus(t, h.setTeamRole(o.dana, "contoso", o.payments.Id, o.blake.accountID, api.TeamRoleMember, nil), http.StatusOK)
		}
	}
	h.runBulk(r, a.Id)
	o.has("a-first", first, schedule5{120, 60, 45, 15, 0})
	o.has("b-second", second, schedule5{180, 60, 45, 15, 0})
	o.has("c-third", third, schedule5{180, 60, 45, 15, 0})
	rows := o.rows(o.blake, a.Id)
	for _, name := range []string{"b-second", "c-third"} {
		wantRow(t, name, rows[name], bulk.StateFailed, "",
			"The person who started this bulk action is no longer a Team owner of its Team or an Organization admin, so Lookout left it.")
	}
	h.wantActedMarked(a.Id, 1)

	// One deleted since is skipped.
	a = h.prepareUpdate(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{second}})
	wantStatus(t, h.startUpdate(o.avery, a, api.RotationValueLifetime), http.StatusAccepted)
	h.exec(`DELETE FROM rotation_bindings WHERE id = $1`, second)
	h.runBulk(h.bulkRunner(), a.Id)
	wantRow(t, "b-second", o.rows(o.avery, a.Id)["b-second"], bulk.StateSkipped, "already_deleted", "Already deleted.")
}

// TestBulkUpdateStops: a Stop that lands after the job's own look at the
// bulk action's status, and before the row's transaction takes the
// Organization's lock, still stops the row. And a row whose edit committed
// and whose outcome wasn't recorded, as when its job died, is found done,
// not done again.
func TestBulkUpdateStops(t *testing.T) {
	parallel(t)
	o := newDifferingOrg(t)
	h := o.h
	ids := []uuid.UUID{
		o.bind(o.hr, "a", schedule5{180, 60, 45, 15, 0}, 100), o.bind(o.hr, "b", schedule5{180, 60, 45, 15, 0}, 100),
		o.bind(o.hr, "c", schedule5{180, 60, 45, 15, 0}, 100),
	}
	a := h.prepareUpdate(o.avery, api.BulkSelection{Ids: &ids})
	wantStatus(t, h.startUpdate(o.avery, a, api.RotationValueLifetime), http.StatusAccepted)
	r := h.updateWorkerRunner()
	r.Parallel = 1
	r.BeforeAct = func(position int) {
		if position == 2 {
			wantStatus(t, h.call(o.avery, http.MethodPost, bulkActionPath(a.Id)+"/stop", nil), http.StatusOK)
		}
	}
	h.runBulk(r, a.Id)
	if got := h.bulkAction(o.avery, a.Id); got.Status != api.BulkActionStatus(bulk.StatusStopped) || got.Counts.Done != 1 || got.Counts.NotStarted != 2 {
		t.Errorf("after a Stop as its second row acted: %s %+v, want 1 done and 2 not started", got.Status, got.Counts)
	}
	h.wantActedMarked(a.Id, 1)
	o.has("a", ids[0], schedule5{90, 60, 45, 15, 0})
	o.has("b", ids[1], schedule5{180, 60, 45, 15, 0})
	o.has("c", ids[2], schedule5{180, 60, 45, 15, 0})

	before := h.lastAuditID()
	rest := ids[1:]
	a = h.prepareUpdate(o.avery, api.BulkSelection{Ids: &rest})
	wantStatus(t, h.startUpdate(o.avery, a, api.RotationValueLifetime), http.StatusAccepted)
	h.exec(`UPDATE bulk_action_items SET asked_at = now() WHERE bulk_action_id = $1 AND position = 1`, a.Id)
	h.runBulk(h.bulkRunner(), a.Id)
	rows := o.rows(o.avery, a.Id)
	wantRow(t, "b", rows["b"], bulk.StateDone, "", "Updated.")
	wantRow(t, "c", rows["c"], bulk.StateDone, "", "Updated Lifetime from 180 to 90 days.")
	if n := len(h.auditEntriesOf(before, audit.BindingUpdated)); n != 1 {
		t.Errorf("%d edits audited, want 1: the row found done wasn't done again", n)
	}
}

// TestBulkUpdateCountsRotations covers how many bindings a bulk update says
// would rotate straight away, for each choice of values: only those the
// scheduler would then rotate, which it wouldn't now. So not one that's
// paused, Broken with no repair asked for, rotating, already due, or whose
// values wouldn't fit, but one whose repair was asked for since it broke and
// which its values stopped. The list says the same of each.
func TestBulkUpdateCountsRotations(t *testing.T) {
	parallel(t)
	o := newDifferingOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.avery, o.fabrOrders.Id, o.payments.Id), http.StatusOK)
	h.exec(`UPDATE entra_tenants SET password_lifetime_status = 'set', password_lifetime_days = 120 WHERE tenant_id = $1`, o.fabr)
	// Due with a new binding's 45 days, not with their own 30.
	late := schedule5{180, 60, 30, 15, 0}
	rotates := o.bind(o.hr, "rotates", late, 40)
	o.bind(o.hr, "later", late, 100)
	o.bind(o.hr, "already-due", late, 20)
	paused := o.bind(o.hr, "paused", late, 40)
	h.exec(`UPDATE rotation_bindings SET paused_at = now() WHERE id = $1`, paused)
	broken := o.bind(o.hr, "broken", late, 40)
	h.exec(`UPDATE rotation_bindings SET broken_at = now() WHERE id = $1`, broken)
	rotating := o.bind(o.hr, "rotating", late, 40)
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now(), rotation_lease_secs = 4200 WHERE id = $1`, rotating)
	// Overdue, but its Lifetime is over what its Entra tenant accepts, so it
	// can't rotate until the Lifetime is updated.
	stopped := o.bind(o.fabrOrders, "stopped", schedule5{180, 60, 45, 15, 0}, 20)
	repair := o.bind(o.fabrOrders, "repair", schedule5{180, 60, 45, 15, 0}, 100)
	h.exec(`UPDATE rotation_bindings SET broken_at = now() - interval '1 hour', rotation_requested_at = now() WHERE id = $1`, repair)
	// Its Rotation and Lifetime wouldn't fit without its Heads-up email too.
	misfit := o.bind(o.build, "misfit", schedule5{180, 40, 30, 15, 0}, 40)

	due := func() map[uuid.UUID]bool {
		t.Helper()
		ids, err := bindings.DueBindings(t.Context(), dbqOf(h))
		if err != nil {
			t.Fatal(err)
		}
		out := map[uuid.UUID]bool{}
		for _, id := range ids {
			out[id] = true
		}
		return out
	}
	count := func(a api.BulkAction, values ...api.RotationValueField) int {
		if a.Rotations != nil {
			for _, r := range *a.Rotations {
				if slices.Equal(r.Values, values) {
					return r.Count
				}
			}
		}
		return 0
	}
	const life, headsUp, rotation = api.RotationValueLifetime, api.RotationValueHeadsUpOffset, api.RotationValueRotationThreshold
	a := h.prepareUpdate(o.avery, api.BulkSelection{BindingQuery: &api.DifferingBindingListQuery{}})
	for _, tc := range []struct {
		values []api.RotationValueField
		want   int
	}{
		{[]api.RotationValueField{headsUp}, 0},
		{[]api.RotationValueField{rotation}, 1},                // rotates
		{[]api.RotationValueField{life}, 2},                    // stopped, repair
		{[]api.RotationValueField{life, rotation}, 3},          // those three
		{[]api.RotationValueField{headsUp, rotation}, 2},       // rotates, misfit
		{[]api.RotationValueField{life, headsUp, rotation}, 4}, // all four
	} {
		if got := count(a, tc.values...); got != tc.want {
			t.Errorf("updating %v: %d would rotate, want %d", tc.values, got, tc.want)
		}
	}
	straightAway := func(query string) (out []string) {
		for _, b := range o.differing(o.avery, query+"&limit=100").Bindings {
			if b.RotatesStraightAway {
				out = append(out, b.KeyVaultSecretName)
			}
		}
		return out
	}
	if got := straightAway("differs=any"); !slices.Equal(got, []string{"misfit", "repair", "rotates", "stopped"}) {
		t.Errorf("with every value, the list says %v would rotate straight away", got)
	}
	if got := straightAway("differs=lifetimeDays"); !slices.Equal(got, []string{"repair", "stopped"}) {
		t.Errorf("with the Lifetime, the list says %v would rotate straight away", got)
	}
	if got := straightAway("differs=rotationThresholdDays"); !slices.Equal(got, []string{"rotates"}) {
		t.Errorf("with the Rotation, the list says %v would rotate straight away", got)
	}

	// A Broken one's current client secret is gone, whenever it would expire.
	for _, b := range o.differing(o.avery, "differs=lifetimeDays").Bindings {
		if gone := b.CurrentEndsAt == nil; gone != (b.Id == repair || b.Id == broken) {
			t.Errorf("%s's current client secret expires %v", b.KeyVaultSecretName, b.CurrentEndsAt)
		}
	}

	// It does what it said: the scheduler finds those due, and those already
	// due as before, and nothing else but the one rotating, whose job does
	// nothing while it is.
	before := due()
	if before[rotates] || before[misfit] || !before[stopped] || !before[repair] {
		t.Fatalf("due before: %v", before)
	}
	wantStatus(t, h.startUpdate(o.avery, a, life, headsUp, rotation), http.StatusAccepted)
	h.runBulk(h.bulkRunner(), a.Id)
	after := due()
	if !after[rotates] || !after[misfit] || !after[stopped] || !after[repair] || after[paused] || after[broken] || !after[rotating] || len(after) != len(before)+3 {
		t.Errorf("due after: %v, before: %v", after, before)
	}
	for _, id := range []uuid.UUID{stopped, repair} {
		o.has("one its Entra tenant stopped", id, schedule5{90, 60, 45, 15, 0})
	}
	// Once started, there's nothing left to choose.
	if got := h.bulkAction(o.avery, a.Id); got.Rotations != nil {
		t.Errorf("after it ran it still says %+v", *got.Rotations)
	}
}

// prepareBulkUpdate prepares an update of every Rotation binding of the role
// matrix's Team that differs from the current defaults.
func prepareBulkUpdate(tg target) opRequest {
	return tg.at(http.MethodPost, "/bulk-actions", api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.UpdateToDefaults), Selection: api.BulkSelection{BindingQuery: &api.DifferingBindingListQuery{TeamId: &tg.o.team.Id}},
	})
}

// startOwnBulkUpdate starts, as the persona, an update that they prepared of
// a fresh Rotation binding, which differs from the current defaults.
func startOwnBulkUpdate(tg target) opRequest {
	b, ok := tg.o.members[tg.as]
	if !ok {
		b = tg.o.s.browserFor(tg.o.memberID)
	}
	h := tg.o.s.h
	h.exec(`UPDATE bulk_actions SET status = 'finished', ended_at = now() WHERE account_id = $1 AND status = 'running'`, b.accountID)
	_, binding := tg.o.freshBinding()
	h.exec(`UPDATE rotation_bindings SET lifetime_days = 200 WHERE id = $1`, binding.Id)
	res := h.call(b, http.MethodPost, tg.o.path("/bulk-actions"), api.PrepareBulkActionRequest{
		Action: api.BulkActionName(bulk.UpdateToDefaults), Selection: api.BulkSelection{Ids: &[]uuid.UUID{binding.Id}},
	})
	wantStatus(h.t, res, http.StatusCreated)
	return tg.at(http.MethodPost, "/bulk-actions/"+decode[api.BulkAction](h.t, res).Id.String()+"/start",
		api.StartBulkActionRequest{Values: &[]api.RotationValueField{api.RotationValueLifetime}})
}

// TestBulkUpdateMigrationGoesDownAndUp covers migration 00090 going down and
// up again on a database with an update done, one running and one prepared,
// and a bulk Claim: going down deletes the updates, which earlier versions
// don't know, keeps the Claim, and keeps what the update did.
func TestBulkUpdateMigrationGoesDownAndUp(t *testing.T) {
	parallel(t)
	o := newDifferingOrg(t)
	h := o.h
	done := o.bind(o.hr, "done", schedule5{180, 60, 45, 15, 0}, 100)
	left := o.bind(o.hr, "left", schedule5{180, 60, 45, 15, 0}, 100)
	claim := h.prepareClaim(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{o.crm.Id}})
	o.update(o.avery, []uuid.UUID{done}, api.RotationValueLifetime)
	running := h.prepareUpdate(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{left}})
	wantStatus(t, h.startUpdate(o.avery, running, api.RotationValueLifetime), http.StatusAccepted)
	h.prepareUpdate(o.avery, api.BulkSelection{Ids: &[]uuid.UUID{left}})

	h.migrateTo(89)
	h.migrateTo(90)
	h.migrateTo(89)
	h.migrateToLatest()
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE action = 'rotation_bindings.update_to_defaults'`); n != 0 {
		t.Errorf("%d updates kept across going down, want none", n)
	}
	if n := h.count(`SELECT count(*) FROM bulk_actions WHERE id = $1`, claim.Id); n != 1 {
		t.Error("the bulk Claim went with them, want it kept")
	}
	o.has("done", done, schedule5{90, 60, 45, 15, 0})
	o.update(o.avery, []uuid.UUID{left}, api.RotationValueLifetime)
	o.has("left", left, schedule5{90, 60, 45, 15, 0})
}
