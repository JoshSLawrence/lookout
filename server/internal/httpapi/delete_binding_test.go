package httpapi_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// Deleting one Rotation binding (#377). TestRoleMatrix covers who may,
// TestOrganizationIsolation that nobody reaches another Organization's, and
// TestEveryChangeIsAudited that it writes its entry.

func (o *bindingsOrg) deleteBinding(b *browser, appID, bindingID uuid.UUID) *response {
	o.h.t.Helper()
	return o.h.call(b, http.MethodDelete, bindingPath(appID, bindingID), nil)
}

// deletedEntry is the one rotation_binding.deleted entry after last, with
// its details. It fails the test unless there's exactly one, and nothing
// else was audited.
func (o *bindingsOrg) deletedEntry(last int64) (auditEntry, map[string]any) {
	o.h.t.Helper()
	entries := o.h.auditEntriesAfter(last)
	if len(entries) != 1 || entries[0].action != string(audit.BindingDeleted) {
		o.h.t.Fatalf("audited %v, want one %s", entries, audit.BindingDeleted)
	}
	return entries[0], auditDetails(o.h.t, entries[0])
}

// wantDeleted checks a delete succeeded, and returns what it says it left.
func (o *bindingsOrg) wantDeleted(res *response) api.DeletedRotationBinding {
	o.h.t.Helper()
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.DeletedRotationBinding](o.h.t, res)
}

// wantAgrees checks that what a delete answered agrees with its audit
// entry's details, d: how many client secrets it left in Entra.
func wantAgrees(t *testing.T, left api.DeletedRotationBinding, d map[string]any) {
	t.Helper()
	if n := keptInEntra(t, d); left.LeftInEntra != n {
		t.Errorf("the delete answered %d left in Entra, its audit entry %d", left.LeftInEntra, n)
	}
}

// keptKeys are the key IDs in one of the lists of a deleted entry's
// details.kept, and fails the test if it's missing.
func keptKeys(t *testing.T, d map[string]any, role string) []string {
	t.Helper()
	kept, _ := d["kept"].(map[string]any)
	list, ok := kept[role].([]any)
	if !ok {
		t.Fatalf("details.kept.%s is missing: %v", role, d["kept"])
	}
	out := []string{}
	for _, cs := range list {
		out = append(out, cs.(map[string]any)["keyId"].(string))
	}
	return out
}

// keptInEntra is how many of a deleted entry's details.kept stay in Entra.
func keptInEntra(t *testing.T, d map[string]any) int {
	t.Helper()
	n := 0
	kept, _ := d["kept"].(map[string]any)
	for _, role := range []string{"current", "superseded", "pending"} {
		list, _ := kept[role].([]any)
		for _, cs := range list {
			if in, ok := cs.(map[string]any)["inEntra"].(bool); !ok {
				t.Fatalf("details.kept.%s has no inEntra: %v", role, cs)
			} else if in {
				n++
			}
		}
	}
	return n
}

// TestDeleteBinding covers a Team owner deleting an Active binding with a
// current and a superseded client secret, a Note and an extra address: it's
// gone, with its Note, and nothing changes in Entra or Key Vault. Both
// client secrets stay, unmanaged, so the app registration is Partially
// managed. One audit entry lists them and its settings, and no email goes.
func TestDeleteBinding(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{
		ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
		Schedule:        days{Lifetime: new(90)}.in(builtinSchedule()),
	})
	current, superseded := b.CurrentClientSecret.KeyId, b.SupersededClientSecrets[0].KeyId
	wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id)+"/note", api.SetNoteRequest{Body: "Read by payroll", Version: 0}), http.StatusOK)
	added, removed := h.graph.PasswordsAdded(o.contoso), h.graph.PasswordsRemoved(o.contoso)
	versions := len(h.keyVault.Versions(vaultURI(t, testVault), b.KeyVaultSecretName))
	h.deliverAll()
	mailed := len(h.mail.Sent())

	// A Team member of the claiming Team can't, nor can the owner of
	// another Team.
	wantError(t, o.deleteBinding(o.dana, o.hr.Id, b.Id), http.StatusForbidden, "forbidden")
	last := h.lastAuditID()
	left := o.wantDeleted(o.deleteBinding(o.blake, o.hr.Id, b.Id))

	wantError(t, h.call(o.blake, http.MethodGet, bindingPath(o.hr.Id, b.Id), nil), http.StatusNotFound, "binding_not_found")
	wantError(t, o.deleteBinding(o.blake, o.hr.Id, b.Id), http.StatusNotFound, "binding_not_found")
	if n := h.count(`SELECT count(*) FROM notes WHERE binding_id = $1`, b.Id); n != 0 {
		t.Errorf("%d Notes of the binding are left", n)
	}

	// Nothing in Entra or Key Vault.
	if h.graph.PasswordsAdded(o.contoso) != added || h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("deleting the binding changed Entra")
	}
	if inEntra := o.inEntra(o.hr.ObjectId); !slices.Contains(inEntra, current) || !slices.Contains(inEntra, superseded) {
		t.Errorf("in Entra: %v, want %s and %s", inEntra, current, superseded)
	}
	if n := len(h.keyVault.Versions(vaultURI(t, testVault), b.KeyVaultSecretName)); n != versions {
		t.Errorf("the Key Vault secret has %d versions, had %d", n, versions)
	}

	// Both read unmanaged, not superseded, so it's Partially managed.
	d := o.detail(o.hr.Id)
	if len(d.Bindings) != 0 || d.AppRegistration.Management != api.ManagementPartiallyManaged {
		t.Errorf("after: %d bindings, %s", len(d.Bindings), d.AppRegistration.Management)
	}
	for _, s := range d.AppRegistration.ClientSecrets {
		if s.Managed || s.Superseded || s.Exemption != nil {
			t.Errorf("client secret %s: managed %v, superseded %v, exempt %v", s.KeyId, s.Managed, s.Superseded, s.Exemption != nil)
		}
	}

	// One entry, in the Rotation group, naming what it left and its settings.
	e, details := o.deletedEntry(last)
	wantAgrees(t, left, details)
	if left.LeftInEntra != 2 || left.Exempt {
		t.Errorf("the delete answered %+v", left)
	}
	if e.role != string(audit.RoleTeamOwner) || e.targetType != audit.TargetRotationBinding || e.targetID != b.Id.String() ||
		e.app == nil || *e.app != o.hr.Id || e.team == nil || *e.team != o.payments.Id {
		t.Errorf("the entry: %s", e)
	}
	if got := keptKeys(t, details, "current"); !slices.Equal(got, []string{current.String()}) {
		t.Errorf("kept.current = %v", got)
	}
	if got := keptKeys(t, details, "superseded"); !slices.Equal(got, []string{superseded.String()}) {
		t.Errorf("kept.superseded = %v", got)
	}
	if got := keptKeys(t, details, "pending"); len(got) != 0 {
		t.Errorf("kept.pending = %v", got)
	}
	if n := keptInEntra(t, details); n != 2 {
		t.Errorf("%d kept in Entra, want 2", n)
	}
	settings, _ := details["settings"].(map[string]any)
	schedule, _ := settings["schedule"].(map[string]any)
	if recipients, _ := json.Marshal(settings["extraRecipients"]); string(recipients) != `["oncall@contoso.example"]` || schedule["lifetimeDays"] != 90.0 || schedule["rotationThresholdDays"] != 30.0 {
		t.Errorf("details.settings = %v", settings)
	}
	for k, want := range map[string]any{
		"appRegistrationId": o.hr.Id.String(), "appRegistration": o.hr.DisplayName, "team": "Payments",
		"keyVaultSecretName": b.KeyVaultSecretName, "vaultUri": b.VaultUri, "state": "active",
		"keyVaultSecretWritten": true, "noteDeleted": true, "registeredVaultId": nil,
	} {
		if details[k] != want {
			t.Errorf("details.%s = %v, want %v", k, details[k], want)
		}
	}
	h.deliverAll()
	if n := len(h.mail.Sent()); n != mailed {
		t.Errorf("deleting the binding sent %d emails", n-mailed)
	}
}

// TestDeleteBindingInEveryState covers deleting a binding whatever its
// state, and whatever Lookout may do on its app registration, as a Team
// owner or an Organization admin: Failing, Broken, Paused, with no client
// secret yet, and in a Read-only Entra tenant, where editing it is refused.
func TestDeleteBindingInEveryState(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		state api.BindingState
		// set puts the binding in its state.
		set func(o *bindingsOrg, b api.RotationBinding)
		// fresh starts the binding with a new client secret, never rotated.
		fresh bool
		admin bool
		// kept is how many client secrets it tracked, and inEntra how many
		// of those stay in Entra.
		kept, inEntra int
		// unwritten says no recorded rotation wrote its current client
		// secret, though one wrote the binding's Key Vault secret before.
		unwritten bool
	}{
		{name: "failing", state: api.Failing, kept: 2, inEntra: 2, set: func(o *bindingsOrg, b api.RotationBinding) {
			o.h.exec(`UPDATE rotation_bindings SET failing_since = now(), consecutive_failures = 5 WHERE id = $1`, b.Id)
			// A Note written and then cleared isn't one that's deleted.
			path := bindingPath(o.hr.Id, b.Id) + "/note"
			wantStatus(o.h.t, o.h.call(o.blake, http.MethodPut, path, api.SetNoteRequest{Body: "Read by payroll", Version: 0}), http.StatusOK)
			wantStatus(o.h.t, o.h.call(o.blake, http.MethodPut, path, api.SetNoteRequest{Body: "", Version: 1}), http.StatusOK)
		}},
		// Its current client secret is gone from Entra already.
		{name: "Broken", state: api.Broken, kept: 2, inEntra: 1, admin: true, set: func(o *bindingsOrg, b api.RotationBinding) {
			o.breakBinding(o.hr, b)
		}},
		{name: "paused", state: api.Paused, kept: 2, inEntra: 2, set: func(o *bindingsOrg, _ api.RotationBinding) {
			o.h.graph.RemoveApplication(o.contoso, o.hr.ObjectId)
			o.h.sync(o.contoso)
		}},
		{name: "no client secret yet", state: api.Active, fresh: true, kept: 0},
		// Repaired by adopting another client secret, which Lookout never
		// wrote, though it wrote the one it replaced.
		{name: "repaired by adopting another client secret", state: api.Active, kept: 2, inEntra: 2, unwritten: true, set: func(o *bindingsOrg, b api.RotationBinding) {
			o.breakBinding(o.hr, b)
			o.h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: "set-by-hand", Lifetime: 90 * 24 * time.Hour})
			o.h.sync(o.contoso)
			spare := clientSecretNamed(o.h.t, o.detail(o.hr.Id).AppRegistration, "set-by-hand")
			wantStatus(o.h.t, o.h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/repair",
				api.RepairRotationBindingRequest{ClientSecretId: spare.Id}), http.StatusOK)
		}},
		// A sync that misses its current client secret, as one reading a
		// replica that lags Graph's write may, takes it out of the mirror,
		// but the binding isn't Broken until BrokenGrace has passed: it's
		// still in Entra, as the dialog says.
		{name: "current missing from the mirror, not Broken", state: api.Active, kept: 2, inEntra: 2, set: func(o *bindingsOrg, b api.RotationBinding) {
			o.h.graph.RemoveClientSecret(o.contoso, o.hr.ObjectId, b.CurrentClientSecret.KeyId)
			o.h.sync(o.contoso)
			if n := o.h.count(`SELECT count(*) FROM client_secrets WHERE key_id = $1`, b.CurrentClientSecret.KeyId); n != 0 {
				o.h.t.Fatal("the mirror still has the current client secret")
			}
		}},
		{name: "Read-only", state: api.Active, kept: 2, inEntra: 2, set: func(o *bindingsOrg, b api.RotationBinding) {
			o.h.exec(`UPDATE entra_tenants SET write_mode = 'read_only' WHERE tenant_id = $1`, o.contoso)
			wantError(o.h.t, o.h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id),
				api.UpdateRotationBindingRequest{VaultUri: new(b.VaultUri), KeyVaultSecretName: b.KeyVaultSecretName + "-moved", Schedule: b.Schedule}),
				http.StatusConflict, "no_write_access")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			var b api.RotationBinding
			if tc.fresh {
				res := o.createBinding(o.blake, o.hr, "", startFresh())
				wantStatus(t, res, http.StatusCreated)
				b = decode[api.RotationBinding](t, res)
			} else {
				b = o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
			}
			if tc.set != nil {
				tc.set(o, b)
			}
			got := o.binding(o.hr.Id, b.Id)
			if got.State != tc.state {
				t.Fatalf("the binding is %s, want %s", got.State, tc.state)
			}
			// As its audit entry records it, below.
			written := !tc.fresh && !tc.unwritten
			if got.KeyVaultSecretWritten != written || got.PendingClientSecrets != 0 {
				t.Errorf("the binding says written %v, %d pending", got.KeyVaultSecretWritten, got.PendingClientSecrets)
			}
			by, role := o.blake, audit.RoleTeamOwner
			if tc.admin {
				by, role = o.avery, audit.RoleOrganizationAdmin
			}
			added := h.graph.PasswordsAdded(o.contoso)
			last := h.lastAuditID()
			left := o.wantDeleted(o.deleteBinding(by, o.hr.Id, b.Id))
			e, d := o.deletedEntry(last)
			wantAgrees(t, left, d)
			if e.role != string(role) || d["state"] != string(tc.state) {
				t.Errorf("the entry: %s", e)
			}
			n := len(keptKeys(t, d, "current")) + len(keptKeys(t, d, "superseded")) + len(keptKeys(t, d, "pending"))
			if n != tc.kept || keptInEntra(t, d) != tc.inEntra || d["keyVaultSecretWritten"] != written || d["noteDeleted"] != false {
				t.Errorf("kept %d client secrets, %d in Entra, want %d and %d; written %v, Note deleted %v: %v",
					n, keptInEntra(t, d), tc.kept, tc.inEntra, d["keyVaultSecretWritten"], d["noteDeleted"], d["kept"])
			}
			if len(o.detail(o.hr.Id).Bindings) != 0 {
				t.Error("the binding is still there")
			}
			// Its first rotation, queued, does nothing now.
			if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeSkipped || err != nil {
				t.Errorf("rotating the deleted binding: %s, %v", out, err)
			}
			if h.graph.PasswordsAdded(o.contoso) != added {
				t.Error("a client secret was created for the deleted binding")
			}
		})
	}
}

// TestDeleteBindingWaitsForARotation covers deleting while a rotation or a
// cleanup holds the binding's lease, a rotation's wait to write included:
// refused, as releasing is, and nothing changes. A lease that ran out, an
// interrupted rotation's, doesn't stop it: what that rotation left pending is
// kept, and listed.
func TestDeleteBindingWaitsForARotation(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	refused := func(what string) {
		t.Helper()
		last := h.lastAuditID()
		res := o.deleteBinding(o.blake, o.hr.Id, b.Id)
		wantError(t, res, http.StatusConflict, "rotation_in_progress")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "nothing was deleted") || !strings.Contains(msg, "Try again once it's done") {
			t.Errorf("%s: message = %s", what, msg)
		}
		if len(o.detail(o.hr.Id).Bindings) != 1 || len(h.auditEntriesAfter(last)) != 0 {
			t.Errorf("%s: a refused delete changed something", what)
		}
	}

	// A rotation in progress, with its attempt.
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now(), rotation_lease_secs = $2,
		rotation_attempt_name = 'Lookout: contoso-hr-portal-client-secret', rotation_attempt_end = now() + interval '90 days' WHERE id = $1`,
		b.Id, bindings.LeaseSecs(0))
	refused("a rotation")
	// A cleanup, which takes the same lease, with no attempt.
	h.exec(`UPDATE rotation_bindings SET rotation_attempt_name = NULL, rotation_attempt_end = NULL WHERE id = $1`, b.Id)
	refused("a cleanup")

	// Once the lease ran out, it was interrupted, leaving a client secret
	// pending: the binding says so, and deleting it keeps it.
	left := h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: "Lookout: contoso-hr-portal-client-secret", Lifetime: 90 * 24 * time.Hour})
	h.sync(o.contoso)
	h.exec(`INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id, end_at, lease_started_at)
		SELECT id, app_registration_id, $2, $3, rotation_started_at FROM rotation_bindings WHERE id = $1`, b.Id, left.KeyID, *left.End)
	if got := o.binding(o.hr.Id, b.Id).InterruptedClientSecrets; got != 0 {
		t.Errorf("while the lease is held, %d interrupted client secrets", got)
	}
	h.exec(`UPDATE rotation_bindings SET rotation_started_at = now() - make_interval(secs => $2) WHERE id = $1`,
		b.Id, int((bindings.LeaseTimeout(0) + time.Minute).Seconds()))
	if got := o.binding(o.hr.Id, b.Id).InterruptedClientSecrets; got != 1 {
		t.Errorf("once interrupted, %d interrupted client secrets, want 1", got)
	}
	last := h.lastAuditID()
	answer := o.wantDeleted(o.deleteBinding(o.blake, o.hr.Id, b.Id))
	_, d := o.deletedEntry(last)
	wantAgrees(t, answer, d)
	if got := keptKeys(t, d, "pending"); !slices.Equal(got, []string{left.KeyID.String()}) || keptInEntra(t, d) != 3 {
		t.Errorf("kept.pending = %v, want %s; %d in Entra, want 3", got, left.KeyID, keptInEntra(t, d))
	}
	if !slices.Contains(o.inEntra(o.hr.ObjectId), left.KeyID) || h.graph.PasswordsRemoved(o.contoso) != 0 {
		t.Error("the interrupted rotation's client secret was removed")
	}
	if s := clientSecretWithKey(t, o.detail(o.hr.Id).AppRegistration, left.KeyID); s.Managed {
		t.Error("the interrupted rotation's client secret is still managed")
	}
}

// TestDeleteBindingWhileARotationWaits covers a delete during a rotation's
// propagation wait: refused, and the rotation goes on to write. Once it's
// done, the delete keeps both client secrets.
func TestDeleteBindingWhileARotationWaits(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	o.during = func(func() bool) bool {
		if o.binding().Rotation == nil || o.binding().Rotation.WritesAt == nil {
			t.Error("the rotation isn't waiting to write")
		}
		wantError(t, o.deleteBinding(o.blake, o.hr.Id, o.b.Id), http.StatusConflict, "rotation_in_progress")
		return false
	}
	o.rotate(bindings.OutcomeRotated)
	if o.versions() != 2 {
		t.Errorf("%d versions: the rotation didn't write", o.versions())
	}
	b := o.binding()
	last := h.lastAuditID()
	left := o.wantDeleted(o.deleteBinding(o.blake, o.hr.Id, o.b.Id))
	_, d := o.deletedEntry(last)
	wantAgrees(t, left, d)
	if got := keptKeys(t, d, "current"); !slices.Equal(got, []string{b.CurrentClientSecret.KeyId.String()}) {
		t.Errorf("kept.current = %v", got)
	}
	if got := keptKeys(t, d, "superseded"); len(got) != 1 {
		t.Errorf("kept.superseded = %v", got)
	}
}

// TestDeleteBindingRacesARotation covers a delete and a rotation starting at
// once, in both orders. A rotation that locked the binding first takes its
// lease, so the delete, waiting for the lock, is refused; a delete that
// locked it first deletes it, so the rotation, waiting for the lock, finds
// nothing and creates nothing.
func TestDeleteBindingRacesARotation(t *testing.T) {
	t.Parallel()
	t.Run("the rotation first", func(t *testing.T) {
		parallel(t)
		o := newBindingsOrg(t)
		h := o.h
		b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
		hook := &afterQuery{name: "LockBindingForRotation"}
		r := newRotators(t, h, hook)
		process := dbtest.OtherProcess(t, h.pool)
		deleted := make(chan *response, 1)
		hook.once(func() {
			// The rotation holds the binding's lock, and hasn't taken its
			// lease: the delete waits for it.
			go func() { deleted <- o.deleteBinding(o.blake, o.hr.Id, b.Id) }()
			if err := waitForWaiter(t.Context(), process); err != nil {
				t.Errorf("the delete never waited for the rotation's lock: %v", err)
			}
		})
		h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
		out, err := r.bindings.Rotate(t.Context(), b.Id)
		r.noDeadlock(t, h, err)
		if out != bindings.OutcomeRotated || err != nil {
			t.Fatalf("the rotation: %s, %v", out, err)
		}
		wantError(t, <-deleted, http.StatusConflict, "rotation_in_progress")
		if got := o.binding(o.hr.Id, b.Id); len(got.SupersededClientSecrets) != 2 {
			t.Errorf("after the rotation: %d superseded", len(got.SupersededClientSecrets))
		}
		o.wantDeleted(o.deleteBinding(o.blake, o.hr.Id, b.Id))
	})
	t.Run("the delete first", func(t *testing.T) {
		parallel(t)
		// The API's pool, traced, so the rotation starts while the delete
		// holds the binding's lock.
		hook := &afterQuery{name: "LockBindingForDelete"}
		cfg := dbtest.Migrated(t).App.Config()
		cfg.ConnConfig.Tracer = hook
		pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		o := newBindingsOrgWith(t, harnessOptions{pool: pool})
		h := o.h
		res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
		wantStatus(t, res, http.StatusCreated)
		b := decode[api.RotationBinding](t, res)
		h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
		process := dbtest.OtherProcess(t, h.pool)
		// A rotator of its own: the API's pool may have no connection to
		// spare while the delete holds one.
		r := newRotators(t, h, nil)
		type result struct {
			out bindings.Outcome
			err error
		}
		rotated := make(chan result, 1)
		hook.once(func() {
			go func() {
				out, err := r.bindings.Rotate(t.Context(), b.Id)
				rotated <- result{out, err}
			}()
			if err := waitForWaiter(t.Context(), process); err != nil {
				t.Errorf("the rotation never waited for the delete's lock: %v", err)
			}
		})
		added := h.graph.PasswordsAdded(o.contoso)
		o.wantDeleted(o.deleteBinding(o.blake, o.hr.Id, b.Id))
		if !hook.ran.Load() {
			t.Fatal("the delete never locked the binding")
		}
		got := <-rotated
		r.noDeadlock(t, h, got.err)
		if got.out != bindings.OutcomeSkipped || got.err != nil {
			t.Errorf("the rotation: %s, %v; want it skipped", got.out, got.err)
		}
		if h.graph.PasswordsAdded(o.contoso) != added {
			t.Error("the rotation created a client secret for the deleted binding")
		}
	})
}

// TestDeleteBindingCancelsItsJobs covers the binding's rotation and cleanup
// jobs that haven't started: cancelled, so none is left queued, and another
// binding's stay. Run anyway, as one that has started would, each does
// nothing.
func TestDeleteBindingCancelsItsJobs(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	wantStatus(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, b.SupersededClientSecrets[0].KeyId),
		api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}), http.StatusAccepted)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	other := o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{})
	wantStatus(t, other, http.StatusCreated)
	otherID := decode[api.RotationBinding](t, other).Id
	queued := `SELECT count(*) FROM river_job WHERE args->>'bindingId' = $1::text
		AND state IN ('available', 'pending', 'retryable', 'scheduled')`
	if n := h.count(queued, b.Id); n != 2 {
		t.Fatalf("%d of its jobs queued, want a rotation and a cleanup", n)
	}

	o.wantDeleted(o.deleteBinding(o.blake, o.hr.Id, b.Id))
	if n := h.count(queued, b.Id); n != 0 {
		t.Errorf("%d of the deleted binding's jobs are still queued", n)
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE args->>'bindingId' = $1::text AND state = 'cancelled'`, b.Id); n != 2 {
		t.Errorf("%d of its jobs cancelled, want 2", n)
	}
	if n := h.count(queued, otherID); n != 1 {
		t.Errorf("another binding's rotation: %d queued", n)
	}
	added, removed := h.graph.PasswordsAdded(o.contoso), h.graph.PasswordsRemoved(o.contoso)
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeSkipped || err != nil {
		t.Errorf("its rotation: %s, %v", out, err)
	}
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || res.Busy || res.Removed != 0 {
		t.Errorf("its cleanup: %+v, %v", res, err)
	}
	if h.graph.PasswordsAdded(o.contoso) != added || h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("the deleted binding's jobs changed Entra")
	}
}

// TestDeleteBindingAndExemptions covers the exemptions around a deleted
// binding. One it ended when it was created, on the client secret it started
// from, isn't restored. The app registration's own stays, and covers what it
// left: with no binding left, the app registration is Exempt.
func TestDeleteBindingAndExemptions(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	ci := secretID(t, o.build, "ci")
	wantStatus(t, o.exempt(o.blake, o.build.Id, &ci, "Rotated by hand"), http.StatusOK)
	res := o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)

	o.wantDeleted(o.deleteBinding(o.blake, o.build.Id, b.Id))
	a := o.detail(o.build.Id).AppRegistration
	if clientSecretNamed(t, a, "ci").Exemption != nil || h.count(`SELECT count(*) FROM exemptions`) != 0 {
		t.Error("the exemption the binding ended was restored")
	}
	if a.Management != api.ManagementPartiallyManaged {
		t.Errorf("with ci unmanaged: %s", a.Management)
	}

	// The app registration's own exemption, with expiry warnings off.
	wantStatus(t, h.call(o.blake, http.MethodPut, exemptionPath(o.build.Id),
		api.SetExemptionRequest{Reason: "A pipeline rotates them", ExpiryWarnings: false}), http.StatusOK)
	res = o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b = decode[api.RotationBinding](t, res)
	if a := o.detail(o.build.Id).AppRegistration; clientSecretNamed(t, a, "ci").Exemption != nil || a.Management != api.ManagementManaged {
		t.Fatalf("with a binding of ci: %s", a.Management)
	}
	last := h.lastAuditID()
	answer := o.wantDeleted(o.deleteBinding(o.blake, o.build.Id, b.Id))
	_, d := o.deletedEntry(last)
	wantAgrees(t, answer, d)
	if !answer.Exempt || answer.LeftInEntra != 1 {
		t.Errorf("the delete answered %+v, want 1 left, exempt", answer)
	}
	a = o.detail(o.build.Id).AppRegistration
	got := clientSecretNamed(t, a, "ci").Exemption
	if got == nil || !got.Inherited || got.ExpiryWarnings || a.Exemption == nil || a.Management != api.ManagementExempt {
		t.Errorf("after deleting: %s, ci's exemption %+v", a.Management, got)
	}
}

// TestDeleteBindingUpdatesTheCounts covers what the Overview and the master
// list read once a binding goes, as they're read live: its superseded client
// secret is no longer superseded, and its app registration is Partially
// managed.
func TestDeleteBindingUpdatesTheCounts(t *testing.T) {
	parallel(t)
	sc := newSummaryScene(t)
	o, h := sc.bindingsOrg, sc.h
	before := sc.summary(o.blake, "")
	partially := func() []string {
		var out []string
		for _, a := range h.appRegistrations(o.blake, "contoso", "management=partially_managed") {
			out = append(out, a.DisplayName)
		}
		return out
	}
	superseded := func() int { return len(h.appRegistrations(o.blake, "contoso", "hasSupersededClientSecrets=true")) }
	if slices.Contains(partially(), o.hr.DisplayName) || superseded() != 1 {
		t.Fatalf("before: Partially managed %v, %d with superseded", partially(), superseded())
	}

	o.wantDeleted(o.deleteBinding(o.blake, o.hr.Id, sc.binding.Id))
	after := sc.summary(o.blake, "")
	if after.ClientSecrets.Superseded != before.ClientSecrets.Superseded-1 ||
		after.AppRegistrations.PartiallyManaged != before.AppRegistrations.PartiallyManaged+1 ||
		after.AppRegistrations.WithSuperseded != before.AppRegistrations.WithSuperseded-1 ||
		after.RotationBindings.Total != before.RotationBindings.Total-1 {
		t.Errorf("summary before %+v, after %+v", before, after)
	}
	if !slices.Contains(partially(), o.hr.DisplayName) || superseded() != 0 {
		t.Errorf("after: Partially managed %v, %d with superseded", partially(), superseded())
	}
	team := sc.summary(o.blake, "teamId="+o.payments.Id.String())
	if team.RotationBindings.Total != 0 {
		t.Errorf("the Team's summary: %+v", team.RotationBindings)
	}
}

// clientSecretWithKey is the app registration's client secret with key ID key.
func clientSecretWithKey(t *testing.T, app api.AppRegistration, key uuid.UUID) api.ClientSecret {
	t.Helper()
	for _, s := range app.ClientSecrets {
		if s.KeyId == key {
			return s
		}
	}
	t.Fatalf("%s has no client secret %s", app.DisplayName, key)
	return api.ClientSecret{}
}

// TestDeleteBindingCountsAPendingClientSecretNotYetSynced covers a client
// secret an interrupted rotation left pending that Lookout's mirror doesn't
// have: a rotation records its client secret there only once it succeeds.
// It's in Entra, for the binding's count and for what deleting the binding
// says it leaves, until a sync that started more than BrokenGrace after it
// was created has succeeded without finding it: a Graph read lags its
// writes, and a sync that's running, or failed, proves nothing.
func TestDeleteBindingCountsAPendingClientSecretNotYetSynced(t *testing.T) {
	t.Parallel()
	grace := int(bindings.BrokenGrace.Seconds())
	for _, tc := range []struct {
		name string
		// started and succeeded are when the Entra tenant's latest sync
		// started and its last successful one ended, in seconds after the
		// client secret was created, unless sync runs a real sync after
		// the grace. mirrored puts it in Lookout's mirror, as a sync that
		// found it would.
		started, succeeded int
		sync, mirrored     bool
		inEntra            bool
	}{
		{name: "the latest sync started before it", started: -60, succeeded: -50, inEntra: true},
		{name: "a sync within the grace succeeded", started: grace - 60, succeeded: grace - 50, inEntra: true},
		{name: "a sync after the grace is running or failed", started: grace + 60, succeeded: -50, inEntra: true},
		{name: "a sync after the grace succeeded", started: grace + 60, succeeded: grace + 70, inEntra: false},
		{name: "a real sync after the grace didn't find it", sync: true, inEntra: false},
		{name: "mirrored, after a sync after the grace succeeded", mirrored: true, started: grace + 60, succeeded: grace + 70, inEntra: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
			// Created an hour ago, by a rotation whose lease has since run
			// out, and in the mirror only if mirrored.
			key := uuid.New()
			h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_lease_secs = $2,
				rotation_started_at = now() - interval '1 hour' WHERE id = $1`, b.Id, bindings.LeaseSecs(0))
			h.exec(`INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id, end_at, lease_started_at, created_at)
				SELECT id, app_registration_id, $2, now() + interval '90 days', rotation_started_at, now() - interval '1 hour'
				FROM rotation_bindings WHERE id = $1`, b.Id, key)
			if tc.sync {
				h.sync(o.contoso)
			} else {
				h.exec(`UPDATE entra_tenants SET
					last_sync_started_at = now() - interval '1 hour' + make_interval(secs => $2),
					last_sync_succeeded_at = now() - interval '1 hour' + make_interval(secs => $3)
					WHERE tenant_id = $1`, o.contoso, tc.started, tc.succeeded)
			}
			if tc.mirrored {
				h.exec(`INSERT INTO client_secrets (app_registration_id, key_id, display_name, end_at)
					VALUES ($1, $2, 'Lookout: contoso-hr-portal-client-secret', now() + interval '90 days')`, o.hr.Id, key)
			}
			if n := h.count(`SELECT count(*) FROM client_secrets WHERE key_id = $1`, key); (n != 0) != tc.mirrored {
				t.Fatalf("the mirror has the pending client secret %d times, want it mirrored: %v", n, tc.mirrored)
			}
			want := 0
			if tc.inEntra {
				want = 1
			}
			// Every pending one, gone or not, may have been written somewhere.
			if got := o.binding(o.hr.Id, b.Id); got.InterruptedClientSecrets != want || got.PendingClientSecrets != 1 || !got.KeyVaultSecretWritten {
				t.Errorf("%d interrupted client secrets, want %d; %d pending, want 1; written %v",
					got.InterruptedClientSecrets, want, got.PendingClientSecrets, got.KeyVaultSecretWritten)
			}
			last := h.lastAuditID()
			left := o.wantDeleted(o.deleteBinding(o.blake, o.hr.Id, b.Id))
			_, d := o.deletedEntry(last)
			wantAgrees(t, left, d)
			if got := keptKeys(t, d, "pending"); !slices.Equal(got, []string{key.String()}) {
				t.Errorf("kept.pending = %v, want %s", got, key)
			}
			// Its current and superseded client secrets, and it if it's there.
			if got := keptInEntra(t, d); got != 2+want {
				t.Errorf("%d kept in Entra, want %d: %v", got, 2+want, d["kept"])
			}
		})
	}
}

// TestDeleteBindingTellsOutsidersNothingOfItsVault covers what a deleted
// binding's audit entry, and the binding before it, say of its Key Vault
// secret's writes to someone who may not see which Registered vault it's
// on: whether it was written since it moved would tell that it moved onto
// one at the vault URI it had (ADR-0013), so they aren't told.
func TestDeleteBindingTellsOutsidersNothingOfItsVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id}), http.StatusOK)
	// Dana owns another Team, Operations: she's an outsider.
	seen := func(by *browser) api.RotationBinding {
		t.Helper()
		res := h.get(by.Client, appPath(o.hr.Id))
		wantStatus(t, res, http.StatusOK)
		return decode[api.AppRegistrationDetail](t, res).Bindings[0]
	}
	if got := seen(o.blake); got.KeyVaultSecretWritten {
		t.Error("moved onto the vault, its Team is told it's written there")
	}
	if got := seen(o.dana); !got.KeyVaultSecretWritten {
		t.Error("an outsider is told that it hasn't written since it moved, which tells the move")
	}
	o.wantDeleted(o.deleteBinding(o.blake, o.hr.Id, b.Id))
	// Released, and claimed by Dana's Operations Team, its Activity shows
	// her Payments' entries: a former Team's, without what's Payments' own.
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
	wantStatus(t, h.claim(o.avery, o.hr.Id, o.ops.Id), http.StatusOK)
	res := h.get(o.dana.Client, appPath(o.hr.Id)+"/activity?limit=50")
	wantStatus(t, res, http.StatusOK)
	for _, e := range decode[api.AuditPage](t, res).Entries {
		if e.Action != string(audit.BindingDeleted) {
			continue
		}
		for _, k := range []string{"keyVaultSecretWritten", "registeredVaultId", "registeredVault"} {
			if _, ok := e.Details[k]; ok {
				t.Errorf("an outsider is sent %s of the deleted binding: %v", k, e.Details)
			}
		}
		return
	}
	t.Error("an outsider doesn't see the deletion in the app registration's Activity")
}

// TestBindingClientSecretWrittenMigration covers migration 00066: a
// current client secret a recorded rotation made is written, and one
// adopted, as a binding was created or a Broken one repaired, isn't, going
// by the audit entry of the repair. Down and up again, it says the same.
func TestBindingClientSecretWrittenMigration(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	// Rotated from ci: its current client secret is one Lookout wrote.
	rotated := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{KeyVaultSecretName: "build-ci"})
	// Adopting ci-next, never rotated.
	res := o.createBinding(o.blake, o.build, "ci-next", api.CreateRotationBindingRequest{KeyVaultSecretName: "build-ci-next", AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	adopted := decode[api.RotationBinding](t, res)
	// Rotated, Broken, then repaired by adopting another.
	repaired := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	o.breakBinding(o.hr, repaired)
	h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: "set-by-hand", Lifetime: 90 * 24 * time.Hour})
	h.sync(o.contoso)
	spare := clientSecretNamed(t, o.detail(o.hr.Id).AppRegistration, "set-by-hand")
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, repaired.Id)+"/repair",
		api.RepairRotationBindingRequest{ClientSecretId: spare.Id}), http.StatusOK)

	written := func(when string) {
		t.Helper()
		for _, c := range []struct {
			name string
			id   uuid.UUID
			want bool
		}{{"rotated", rotated.Id, true}, {"adopted", adopted.Id, false}, {"repaired", repaired.Id, false}} {
			if n := h.count(`SELECT count(*) FROM binding_client_secrets WHERE binding_id = $1 AND role = 'current' AND written = $2`, c.id, c.want); n != 1 {
				t.Errorf("%s, the %s binding's current client secret isn't written %v", when, c.name, c.want)
			}
		}
	}
	written("as recorded")
	h.migrateTo(65)
	if n := h.count(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'binding_client_secrets' AND column_name = 'written'`); n != 0 {
		t.Error("down to 00065, binding_client_secrets still has written")
	}
	h.migrateToLatest()
	written("migrated up again")
}
