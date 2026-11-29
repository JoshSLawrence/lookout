package httpapi_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
)

// inEntra returns the key IDs of an app registration's client secrets in
// the fake Graph.
func (o *bindingsOrg) inEntra(objectID uuid.UUID) []uuid.UUID {
	o.h.t.Helper()
	for _, a := range o.h.graph.Applications(o.contoso) {
		if a.ObjectID == objectID {
			var out []uuid.UUID
			for _, s := range a.ClientSecrets {
				out = append(out, s.KeyID)
			}
			return out
		}
	}
	return nil
}

// rotatedBinding binds the app registration's client secret called
// secretName, rotating at once, and returns the binding once the worker
// has rotated it: the selected client secret is superseded.
func (o *bindingsOrg) rotatedBinding(app api.AppRegistration, secretName string, req api.CreateRotationBindingRequest) api.RotationBinding {
	o.h.t.Helper()
	res := o.createBinding(o.blake, app, secretName, req)
	wantStatus(o.h.t, res, http.StatusCreated)
	id := decode[api.RotationBinding](o.h.t, res).Id
	o.mustRotate()
	for _, b := range o.detail(app.Id).Bindings {
		if b.Id == id {
			if len(b.SupersededClientSecrets) != 1 || b.CurrentClientSecret == nil {
				o.h.t.Fatalf("after rotating: %+v", b)
			}
			return b
		}
	}
	o.h.t.Fatalf("binding %s is gone", id)
	return api.RotationBinding{}
}

func (o *bindingsOrg) binding(appID, id uuid.UUID) api.RotationBinding {
	o.h.t.Helper()
	for _, b := range o.detail(appID).Bindings {
		if b.Id == id {
			return b
		}
	}
	o.h.t.Fatalf("binding %s is gone", id)
	return api.RotationBinding{}
}

// keyOf is the key ID of the app registration's client secret called name.
func keyOf(t *testing.T, app api.AppRegistration, name string) uuid.UUID {
	t.Helper()
	for _, s := range app.ClientSecrets {
		if s.DisplayName != nil && *s.DisplayName == name {
			return s.KeyId
		}
	}
	t.Fatalf("%s has no client secret %q", app.DisplayName, name)
	return uuid.Nil
}

func cleanupPath(appID, bindingID, keyID uuid.UUID) string {
	return bindingPath(appID, bindingID) + "/client-secrets/" + keyID.String() + "/cleanup"
}

// at sets the rotator's clock to now plus d, until the test ends.
func (h *harness) at(d time.Duration) {
	h.t.Helper()
	h.rotator.Now = func() time.Time { return time.Now().Add(d) }
	h.t.Cleanup(func() { h.rotator.Now = time.Now })
}

// TestCleanupTouchesOnlySupersededExpiredClientSecrets covers the cleanup
// job: once a superseded client secret has expired, by a controllable
// clock, it's deleted from Entra and the mirror, no longer tracked,
// audited as the system and announced with Deleted. The binding's current
// client secret, one a rotation has created and not recorded (pending),
// and unmanaged ones are never touched, even when they've expired too.
func TestCleanupTouchesOnlySupersededExpiredClientSecrets(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	// Build Pipeline's ci expires in 6 days, ci-next, unmanaged, in 90.
	b := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"}})
	ci := b.SupersededClientSecrets[0]
	current := b.CurrentClientSecret.KeyId
	ciNext := keyOf(t, o.build, "ci-next")
	// A rotation's client secret it never recorded, expired already.
	pending := h.graph.AddClientSecret(o.contoso, o.build.ObjectId, azure.FakeCredential{DisplayName: "Lookout: interrupted", Lifetime: -time.Hour})
	h.exec(`INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id, end_at) VALUES ($1, $2, $3, $4)`,
		b.Id, o.build.Id, pending.KeyID, *pending.End)
	removed := h.graph.PasswordsRemoved(o.contoso)

	// Nothing has expired yet: nothing is due, and a cleanup does nothing.
	if ids, err := bindings.DueCleanups(t.Context(), dbqOf(h), time.Now()); err != nil || len(ids) != 0 {
		t.Fatalf("due now: %v, %v", ids, err)
	}
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || res.Removed != 0 {
		t.Fatalf("cleanup before anything expired: %+v, %v", res, err)
	}

	// 200 days on, everything has expired: the superseded ci, the current
	// client secret, ci-next and the pending one.
	h.at(200 * 24 * time.Hour)
	ids, err := bindings.DueCleanups(t.Context(), dbqOf(h), h.rotator.Now())
	if err != nil || !slices.Equal(ids, []uuid.UUID{b.Id}) {
		t.Fatalf("due in 200 days: %v, %v", ids, err)
	}
	res, err := h.rotator.Cleanup(t.Context(), b.Id)
	if err != nil || res.Removed != 1 || res.Failed != 0 {
		t.Fatalf("cleanup: %+v, %v", res, err)
	}
	left := o.inEntra(o.build.ObjectId)
	if slices.Contains(left, ci.KeyId) {
		t.Error("the superseded client secret is still in Entra")
	}
	for name, key := range map[string]uuid.UUID{"current": current, "unmanaged ci-next": ciNext, "pending": pending.KeyID} {
		if !slices.Contains(left, key) {
			t.Errorf("the cleanup deleted the %s client secret", name)
		}
	}
	if n := h.graph.PasswordsRemoved(o.contoso) - removed; n != 1 {
		t.Errorf("%d removePassword calls, want 1", n)
	}
	got := o.binding(o.build.Id, b.Id)
	if len(got.SupersededClientSecrets) != 0 || got.CurrentClientSecret.KeyId != current || got.State != api.Active {
		t.Errorf("after the cleanup: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM client_secrets WHERE key_id = $1`, ci.KeyId); n != 0 {
		t.Error("the mirror still has the deleted client secret")
	}
	if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets WHERE key_id = $1`, pending.KeyID); n != 1 {
		t.Error("the pending client secret is no longer pending")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.cleaned_up' AND acting_role = 'system'
		AND actor_account_id IS NULL AND details->>'keyId' = $1 AND details->>'forced' = 'false' AND details->>'alreadyGone' = 'false'`,
		ci.KeyId.String()); n != 1 {
		t.Errorf("%d cleanup audit entries as the system", n)
	}
	if to := h.mailTo("Deleted: a superseded client secret of Contoso Build Pipeline"); !slices.Equal(to, []string{
		"blake@contoso.example", "dana@fabrikam.example", "oncall@contoso.example",
	}) {
		t.Errorf("Deleted went to %v", to)
	}
	body := lastMail(h, "Deleted:")
	for _, want := range []string{ci.KeyId.String(), "ci", "now that it has expired", b.KeyVaultSecretName} {
		if !strings.Contains(flatText(body), want) {
			t.Errorf("the Deleted email doesn't say %q:\n%s", want, body)
		}
	}

	// It's idempotent: nothing more is due, and running again does
	// nothing.
	if ids, _ := bindings.DueCleanups(t.Context(), dbqOf(h), h.rotator.Now()); len(ids) != 0 {
		t.Errorf("still due: %v", ids)
	}
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || res.Removed != 0 || h.graph.PasswordsRemoved(o.contoso)-removed != 1 {
		t.Errorf("cleaning up again: %+v, %v", res, err)
	}
}

// lastMail is the text of the last email whose subject contains subject.
func lastMail(h *harness, subject string) string {
	h.t.Helper()
	h.deliverAll()
	sent := h.mail.Sent()
	for i := len(sent) - 1; i >= 0; i-- {
		if strings.Contains(sent[i].Message.Subject, subject) {
			return sent[i].Message.Text
		}
	}
	h.t.Fatalf("no email about %q", subject)
	return ""
}

// TestCleanupRespectsLeasesAndFailures covers a cleanup meeting a rotation
// of the same binding, which holds its lease; a client secret already gone
// from Entra, which counts as deleted; and Graph failing, which leaves it
// tracked with why, retried by the scheduler hourly or when forced.
func TestCleanupRespectsLeasesAndFailures(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{})
	ci := b.SupersededClientSecrets[0].KeyId
	force := func() {
		t.Helper()
		wantStatus(t, h.call(o.blake, http.MethodPost, cleanupPath(o.build.Id, b.Id, ci),
			api.ForceCleanupRequest{ConfirmAppRegistrationName: o.build.DisplayName}), http.StatusAccepted)
	}
	force()

	// A rotation holds the lease, for as long as the rotator's own: the
	// cleanup waits, and its job snoozes.
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now(), rotation_lease_secs = $2,
		rotation_attempt_name = 'Lookout: x', rotation_attempt_end = now() WHERE id = $1`, b.Id, bindings.LeaseSecs(h.rotator.PropagationWait()))
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || !res.Busy || res.Removed != 0 {
		t.Fatalf("cleanup during a rotation: %+v, %v", res, err)
	}
	worker := &bindings.CleanupWorker{Rotator: h.rotator}
	job := &river.Job[bindings.CleanupArgs]{JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: bindings.CleanupAttempts}, Args: bindings.CleanupArgs{BindingID: b.Id}}
	var snooze *rivertype.JobSnoozeError
	if err := worker.Work(t.Context(), job); !errors.As(err, &snooze) {
		t.Errorf("the job during a rotation = %v, want it snoozed", err)
	}
	// It gives up after a bounded number of snoozes; the scheduler queues
	// it again.
	job.Metadata = []byte(`{"snoozes": 10}`)
	var cancelled *rivertype.JobCancelError
	if err := worker.Work(t.Context(), job); !errors.As(err, &cancelled) {
		t.Errorf("the job after 10 snoozes = %v, want it cancelled", err)
	}
	// An interrupted rotation's expired lease still holds it back: the
	// next rotation recovers what it created first.
	h.exec(`UPDATE rotation_bindings SET rotation_started_at = now() - interval '1 hour' WHERE id = $1`, b.Id)
	if res, _ := h.rotator.Cleanup(t.Context(), b.Id); !res.Busy {
		t.Error("an interrupted rotation's lease didn't hold the cleanup back")
	}
	// Unless there's nothing to clean up: a paused binding isn't busy, nor
	// a broken one with nothing forced.
	h.exec(`UPDATE rotation_bindings SET paused_at = now() WHERE id = $1`, b.Id)
	if res, _ := h.rotator.Cleanup(t.Context(), b.Id); res.Busy {
		t.Error("a paused binding's cleanup waits for a rotation")
	}
	h.exec(`UPDATE rotation_bindings SET paused_at = NULL, broken_at = now() WHERE id = $1`, b.Id)
	h.exec(`UPDATE binding_client_secrets SET cleanup_requested_at = NULL WHERE binding_id = $1`, b.Id)
	if res, _ := h.rotator.Cleanup(t.Context(), b.Id); res.Busy {
		t.Error("a broken binding with nothing forced waits for a rotation")
	}
	h.exec(`UPDATE rotation_bindings SET broken_at = NULL WHERE id = $1`, b.Id)
	force()
	// An interrupted cleanup's doesn't.
	h.exec(`UPDATE rotation_bindings SET rotation_attempt_name = NULL, rotation_attempt_end = NULL WHERE id = $1`, b.Id)

	// Graph fails: the client secret stays tracked, with why.
	h.graph.FailNextRemovePasswords(o.contoso, 1)
	res, err := h.rotator.Cleanup(t.Context(), b.Id)
	var failure *bindings.CleanupError
	if !errors.As(err, &failure) || res.Failed != 1 || res.Removed != 0 {
		t.Fatalf("cleanup with Graph failing: %+v, %v", res, err)
	}
	got := o.binding(o.build.Id, b.Id).SupersededClientSecrets
	if len(got) != 1 || got[0].CleanupError == nil || !strings.Contains(*got[0].CleanupError, "Microsoft Graph didn't delete the client secret") {
		t.Fatalf("superseded after a failed cleanup: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND rotation_lease IS NULL`, b.Id); n != 1 {
		t.Error("the failed cleanup didn't end its lease")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.cleanup_failed' AND acting_role = 'system'`); n != 1 {
		t.Errorf("%d failed cleanups audited", n)
	}
	// The scheduler tries again after RetryCleanupEvery, not before,
	// unless someone forces it again.
	if ids, _ := bindings.DueCleanups(t.Context(), dbqOf(h), time.Now()); slices.Contains(ids, b.Id) {
		t.Error("a cleanup that just failed is due again at once")
	}
	if ids, _ := bindings.DueCleanups(t.Context(), dbqOf(h), time.Now().Add(bindings.RetryCleanupEvery+time.Minute)); !slices.Contains(ids, b.Id) {
		t.Error("a failed cleanup isn't retried after RetryCleanupEvery")
	}
	force()
	if ids, _ := bindings.DueCleanups(t.Context(), dbqOf(h), time.Now()); !slices.Contains(ids, b.Id) {
		t.Error("a failed cleanup forced again isn't due")
	}

	// Something outside Lookout removed it meanwhile: it counts as deleted,
	// as it was superseded long enough ago that Graph's reads have it.
	h.graph.RemoveClientSecret(o.contoso, o.build.ObjectId, ci)
	h.exec(`UPDATE binding_client_secrets SET superseded_at = now() - interval '1 hour' WHERE key_id = $1`, ci)
	removed := h.graph.PasswordsRemoved(o.contoso)
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || res.Removed != 1 {
		t.Fatalf("cleanup of a client secret already gone: %+v, %v", res, err)
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed || len(o.binding(o.build.Id, b.Id).SupersededClientSecrets) != 0 {
		t.Error("a client secret already gone wasn't simply forgotten")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.cleaned_up' AND details->>'alreadyGone' = 'true'`); n != 1 {
		t.Errorf("%d cleanups of client secrets already gone audited", n)
	}
	if body := lastMail(h, "Deleted:"); !strings.Contains(body, "already") {
		t.Errorf("the Deleted email doesn't say it was already gone:\n%s", body)
	}
}

// TestForcedCleanup covers who may force a cleanup, which client secrets
// they may, and the typed confirmation: only a superseded one, never the
// current or a pending one, and only with the app registration's name.
func TestForcedCleanup(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	old := b.SupersededClientSecrets[0]
	confirm := api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}
	pending := h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: "Lookout: interrupted", Lifetime: time.Hour})
	h.exec(`INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id, end_at) VALUES ($1, $2, $3, $4)`,
		b.Id, o.hr.Id, pending.KeyID, *pending.End)

	// A Team member who isn't a Team owner can't.
	wantError(t, h.call(o.dana, http.MethodPost, cleanupPath(o.hr.Id, b.Id, old.KeyId), confirm), http.StatusForbidden, "forbidden")
	// Never the current client secret, nor a pending one, confirmed or not.
	res := h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, b.CurrentClientSecret.KeyId), confirm)
	wantError(t, res, http.StatusConflict, "client_secret_current")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Force a rotation first") {
		t.Errorf("message = %s", msg)
	}
	wantError(t, h.call(o.avery, http.MethodPost, cleanupPath(o.hr.Id, b.Id, b.CurrentClientSecret.KeyId), confirm), http.StatusConflict, "client_secret_current")
	wantError(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, pending.KeyID), confirm), http.StatusConflict, "client_secret_pending")
	// Nor an unmanaged one, or one that doesn't exist.
	ciNextKey := keyOf(t, o.build, "ci-next")
	wantError(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, ciNextKey), confirm), http.StatusNotFound, "client_secret_not_found")
	wantError(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, uuid.New()), confirm), http.StatusNotFound, "client_secret_not_found")
	wantError(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, uuid.New(), old.KeyId), confirm), http.StatusNotFound, "binding_not_found")
	// The name must be typed exactly.
	for _, typed := range []string{"contoso hr portal", "Contoso HR Portal ", "Contoso Build Pipeline"} {
		wantError(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, old.KeyId), api.ForceCleanupRequest{ConfirmAppRegistrationName: typed}),
			http.StatusBadRequest, "app_registration_name_mismatch")
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = 'cleanup_binding'`); n != 0 {
		t.Fatalf("a refused request queued %d cleanups", n)
	}

	// A Team owner, typing it right, queues it.
	res = h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, old.KeyId), confirm)
	wantStatus(t, res, http.StatusAccepted)
	if got := decode[api.RotationBinding](t, res); len(got.SupersededClientSecrets) != 1 || !got.SupersededClientSecrets[0].CleanupQueued {
		t.Errorf("after forcing: %+v", got.SupersededClientSecrets)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.cleanup_forced' AND acting_role = 'team_owner'
		AND details->>'keyId' = $1 AND details->>'clientSecret' = 'hr-portal'`, old.KeyId.String()); n != 1 {
		t.Errorf("%d forced cleanups audited", n)
	}
	// The worker deletes it, though it hasn't expired.
	removed := h.graph.PasswordsRemoved(o.contoso)
	for id, out := range h.cleanAll() {
		if out.err != nil || out.Removed != 1 {
			t.Fatalf("cleanup of %s: %+v, %v", id, out.CleanupResult, out.err)
		}
	}
	if h.graph.PasswordsRemoved(o.contoso) != removed+1 || slices.Contains(o.inEntra(o.hr.ObjectId), old.KeyId) {
		t.Error("the forced cleanup didn't delete the client secret from Entra")
	}
	left := o.inEntra(o.hr.ObjectId)
	if !slices.Contains(left, b.CurrentClientSecret.KeyId) || !slices.Contains(left, pending.KeyID) {
		t.Error("the forced cleanup deleted another client secret")
	}
	if got := o.binding(o.hr.Id, b.Id); len(got.SupersededClientSecrets) != 0 {
		t.Errorf("still superseded: %+v", got.SupersededClientSecrets)
	}
	body := lastMail(h, "Deleted: a superseded client secret of Contoso HR Portal")
	for _, want := range []string{"Someone forced a cleanup", old.KeyId.String(), "hr-portal"} {
		if !strings.Contains(flatText(body), want) {
			t.Errorf("the Deleted email doesn't say %q:\n%s", want, body)
		}
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.cleaned_up' AND acting_role = 'system'
		AND details->>'forced' = 'true'`); n != 1 {
		t.Errorf("%d forced cleanups done audited", n)
	}
	// It's gone now.
	wantError(t, h.call(o.avery, http.MethodPost, cleanupPath(o.hr.Id, b.Id, old.KeyId), confirm), http.StatusNotFound, "client_secret_not_found")
}

// breakBinding removes a binding's current client secret from Entra, as
// something outside Lookout might, and syncs once it's past BrokenGrace.
func (o *bindingsOrg) breakBinding(app api.AppRegistration, b api.RotationBinding) {
	o.h.t.Helper()
	o.h.graph.RemoveClientSecret(o.contoso, app.ObjectId, b.CurrentClientSecret.KeyId)
	o.h.exec(`UPDATE binding_client_secrets SET added_at = now() - make_interval(secs => $2) WHERE binding_id = $1`,
		b.Id, int((bindings.BrokenGrace + time.Minute).Seconds()))
	o.h.sync(o.contoso)
}

// TestBrokenBinding covers a binding whose current client secret has gone
// from Entra: a sync finds it and makes it broken, after a grace period
// that a sync racing a rotation can't trip; it stops rotating and cleaning
// up on schedule and its recipients hear; and a Team owner repairs it by
// adopting another client secret, or by rotating now.
func TestBrokenBinding(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"}})
	missing := b.CurrentClientSecret.KeyId

	// Just after the rotation, a sync missing its client secret, as one
	// racing it would, doesn't break it.
	h.graph.RemoveClientSecret(o.contoso, o.hr.ObjectId, missing)
	h.sync(o.contoso)
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Active || got.BrokenAt != nil {
		t.Fatalf("a client secret missing within the grace period broke the binding: %+v", got)
	}
	o.breakBinding(o.hr, b)
	got := o.binding(o.hr.Id, b.Id)
	if got.State != api.Broken || got.BrokenAt == nil || got.CurrentClientSecret == nil || got.CurrentClientSecret.KeyId != missing ||
		got.CurrentClientSecret.ClientSecretId != nil {
		t.Fatalf("after the current client secret went: %+v", got)
	}
	if to := h.mailTo("Broken binding: Contoso HR Portal"); !slices.Equal(to, []string{
		"blake@contoso.example", "dana@fabrikam.example", "oncall@contoso.example",
	}) {
		t.Errorf("Broken binding went to %v", to)
	}
	if body := lastMail(h, "Broken binding:"); !strings.Contains(body, missing.String()) || !strings.Contains(body, "repairs it") ||
		!strings.Contains(body, "Open the Rotation binding:\n"+h.base+"/o/contoso/app-registrations/"+o.hr.Id.String()+"/bindings/"+b.Id.String()) {
		t.Errorf("the Broken binding email:\n%s", body)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.broken' AND acting_role = 'system'
		AND details->>'missingKeyId' = $1`, missing.String()); n != 1 {
		t.Errorf("%d Broken bindings audited", n)
	}
	// Another sync changes nothing, and tells no one again.
	h.sync(o.contoso)
	if n := len(h.mailTo("Broken binding:")); n != 3 {
		t.Errorf("%d Broken binding emails after syncing again", n)
	}

	// Broken, it doesn't rotate or clean up on schedule, though its
	// current client secret is due and its superseded one expired.
	h.exec(`UPDATE binding_client_secrets SET end_at = now() + interval '1 day' WHERE binding_id = $1 AND role = 'current'`, b.Id)
	if ids, _ := bindings.DueBindings(t.Context(), dbqOf(h)); slices.Contains(ids, b.Id) {
		t.Error("a broken binding is due a scheduled rotation")
	}
	added := h.graph.PasswordsAdded(o.contoso)
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeSkipped || err != nil || h.graph.PasswordsAdded(o.contoso) != added {
		t.Errorf("a broken binding's scheduled rotation: %s, %v", out, err)
	}
	h.at(300 * 24 * time.Hour)
	if ids, _ := bindings.DueCleanups(t.Context(), dbqOf(h), h.rotator.Now()); slices.Contains(ids, b.Id) {
		t.Error("a broken binding is due a scheduled cleanup")
	}
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || res.Removed != 0 {
		t.Errorf("a broken binding's scheduled cleanup: %+v, %v", res, err)
	}
	h.rotator.Now = time.Now

	// Repairing by adopting: not as a Team member; not a client secret of
	// another app registration, nor one another binding manages.
	h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: "set-by-hand", Lifetime: 100 * 24 * time.Hour})
	adoptee := h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: "restored-by-hand", Lifetime: 100 * 24 * time.Hour})
	h.sync(o.contoso)
	hr := o.detail(o.hr.Id).AppRegistration
	adopt := api.RepairRotationBindingRequest{ClientSecretId: secretID(t, hr, "restored-by-hand")}
	repair := bindingPath(o.hr.Id, b.Id) + "/repair"
	wantError(t, h.call(o.dana, http.MethodPost, repair, adopt), http.StatusForbidden, "forbidden")
	wantError(t, h.call(o.blake, http.MethodPost, repair, api.RepairRotationBindingRequest{ClientSecretId: secretID(t, o.build, "ci")}),
		http.StatusNotFound, "client_secret_not_found")
	wantStatus(t, o.createBinding(o.blake, hr, "set-by-hand", api.CreateRotationBindingRequest{
		KeyVaultSecretName: "hand-binding", AdoptCurrentValue: new(true),
	}), http.StatusCreated)
	wantError(t, h.call(o.blake, http.MethodPost, repair, api.RepairRotationBindingRequest{ClientSecretId: secretID(t, hr, "set-by-hand")}),
		http.StatusConflict, "client_secret_managed")
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Broken || got.CurrentClientSecret.KeyId != missing {
		t.Fatalf("a refused repair changed the binding: %+v", got)
	}

	res := h.call(o.blake, http.MethodPost, repair, adopt)
	wantStatus(t, res, http.StatusOK)
	got = decode[api.RotationBinding](t, res)
	if got.State != api.Active || got.BrokenAt != nil || got.CurrentClientSecret.KeyId != adoptee.KeyID || len(got.SupersededClientSecrets) != 1 {
		t.Fatalf("after repairing by adopting: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM binding_client_secrets WHERE key_id = $1`, missing); n != 0 {
		t.Error("the missing client secret is still tracked")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.repaired' AND acting_role = 'team_owner'
		AND details->>'missingKeyId' = $1 AND details->>'clientSecretKeyId' = $2`, missing.String(), adoptee.KeyID.String()); n != 1 {
		t.Errorf("%d repairs audited", n)
	}
	wantError(t, h.call(o.blake, http.MethodPost, repair, adopt), http.StatusConflict, "binding_not_broken")

	// Repairing by rotating: an Organization admin forces a rotation, and
	// once it succeeds the binding is no longer broken. The missing client
	// secret isn't superseded: it's forgotten.
	b = o.binding(o.hr.Id, b.Id)
	missing = b.CurrentClientSecret.KeyId
	o.breakBinding(o.hr, b)
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Broken {
		t.Fatalf("not broken again: %+v", got)
	}
	wantStatus(t, h.call(o.avery, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	if ids, _ := bindings.DueBindings(t.Context(), dbqOf(h)); !slices.Contains(ids, b.Id) {
		t.Error("a broken binding with a forced rotation isn't due one")
	}
	o.mustRotate()
	got = o.binding(o.hr.Id, b.Id)
	if got.State != api.Active || got.BrokenAt != nil || got.CurrentClientSecret.KeyId == missing || got.CurrentClientSecret.ClientSecretId == nil {
		t.Fatalf("after repairing by rotating: %+v", got)
	}
	for _, s := range got.SupersededClientSecrets {
		if s.KeyId == missing {
			t.Error("the missing client secret was superseded")
		}
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.rotated' AND details->>'repaired' = 'true'`); n != 1 {
		t.Errorf("%d repairing rotations audited", n)
	}
}

// TestDeletedInEntraPausesBindings covers an app registration deleted in
// Entra: a sync pauses its bindings and its recipients hear once; nothing
// rotates or is cleaned up, on schedule or forced; if it's restored, the
// bindings resume; and 30 days after its deletion it's dropped, with its
// bindings and everything they tracked.
func TestDeletedInEntraPausesBindings(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"}})
	old := b.SupersededClientSecrets[0]

	h.graph.RemoveApplication(o.contoso, o.hr.ObjectId)
	h.sync(o.contoso)
	got := o.binding(o.hr.Id, b.Id)
	if got.State != api.Paused || got.PausedAt == nil {
		t.Fatalf("after the app registration was deleted in Entra: %+v", got)
	}
	if to := h.mailTo("Deleted in Entra: Contoso HR Portal"); !slices.Equal(to, []string{
		"blake@contoso.example", "dana@fabrikam.example", "oncall@contoso.example",
	}) {
		t.Errorf("Deleted in Entra went to %v", to)
	}
	if body := lastMail(h, "Deleted in Entra:"); !strings.Contains(body, b.KeyVaultSecretName) || !strings.Contains(body, "Restore the app registration in Entra") {
		t.Errorf("the Deleted in Entra email:\n%s", body)
	}
	h.sync(o.contoso)
	if n := len(h.mailTo("Deleted in Entra:")); n != 3 {
		t.Errorf("%d Deleted in Entra emails after syncing again", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.paused' AND acting_role = 'system'`); n != 1 {
		t.Errorf("%d pauses audited", n)
	}

	// Nothing rotates or is cleaned up, even asked for or due.
	wantError(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusConflict, "deleted_in_entra")
	wantError(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, old.KeyId),
		api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}), http.StatusConflict, "deleted_in_entra")
	h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
	h.exec(`UPDATE binding_client_secrets SET cleanup_requested_at = now() WHERE binding_id = $1 AND role = 'superseded'`, b.Id)
	if ids, _ := bindings.DueBindings(t.Context(), dbqOf(h)); slices.Contains(ids, b.Id) {
		t.Error("a paused binding is due a rotation")
	}
	h.at(300 * 24 * time.Hour)
	if ids, _ := bindings.DueCleanups(t.Context(), dbqOf(h), h.rotator.Now()); slices.Contains(ids, b.Id) {
		t.Error("a paused binding is due a cleanup")
	}
	added, removed := h.graph.PasswordsAdded(o.contoso), h.graph.PasswordsRemoved(o.contoso)
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeSkipped || err != nil {
		t.Errorf("rotating a paused binding: %s, %v", out, err)
	}
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || res.Removed+res.Failed != 0 {
		t.Errorf("cleaning up a paused binding: %+v, %v", res, err)
	}
	h.rotator.Now = time.Now
	if h.graph.PasswordsAdded(o.contoso) != added || h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("a paused binding reached Entra")
	}

	// Restored: it resumes, and what was asked for while it was paused
	// happens.
	h.graph.RestoreApplication(o.contoso, o.hr.ObjectId)
	h.sync(o.contoso)
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Active || got.PausedAt != nil {
		t.Fatalf("after the app registration was restored: %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.resumed' AND acting_role = 'system'`); n != 1 {
		t.Errorf("%d resumes audited", n)
	}
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Errorf("rotating once resumed: %s, %v", out, err)
	}
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || res.Removed != 1 || slices.Contains(o.inEntra(o.hr.ObjectId), old.KeyId) {
		t.Errorf("cleaning up once resumed: %+v, %v", res, err)
	}

	// Deleted again, and not restored within 30 days: it's dropped, with
	// its binding, everything that tracked, and the binding's Note.
	wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id)+"/note", api.SetNoteRequest{Body: "note", Version: 0}), http.StatusOK)
	h.exec(`INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id) VALUES ($1, $2, gen_random_uuid())`, b.Id, o.hr.Id)
	h.graph.RemoveApplication(o.contoso, o.hr.ObjectId)
	h.sync(o.contoso)
	h.syncer.Now = func() time.Time { return time.Now().Add(entra.DeletedRetention + time.Hour) }
	defer func() { h.syncer.Now = time.Now }()
	if n, err := h.syncer.DropDeleted(t.Context()); err != nil || n != 1 {
		t.Fatalf("drop: %d, %v", n, err)
	}
	for table, n := range map[string]int{
		"rotation_bindings":               h.count(`SELECT count(*) FROM rotation_bindings`),
		"binding_client_secrets":          h.count(`SELECT count(*) FROM binding_client_secrets`),
		"rotation_pending_client_secrets": h.count(`SELECT count(*) FROM rotation_pending_client_secrets`),
		"notes on bindings":               h.count(`SELECT count(*) FROM notes WHERE binding_id IS NOT NULL`),
	} {
		if n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
	var details []byte
	if err := h.pool.QueryRow(t.Context(), `SELECT details FROM audit_entries WHERE action = 'app_registration.dropped'
		AND target_id = $1`, o.hr.Id.String()).Scan(&details); err != nil {
		t.Fatal(err)
	}
	var dropped struct {
		BindingsDeleted []struct {
			ID                 uuid.UUID `json:"id"`
			KeyVaultSecretName string    `json:"keyVaultSecretName"`
		} `json:"bindingsDeleted"`
	}
	if err := json.Unmarshal(details, &dropped); err != nil || len(dropped.BindingsDeleted) != 1 || dropped.BindingsDeleted[0].ID != b.Id ||
		dropped.BindingsDeleted[0].KeyVaultSecretName != b.KeyVaultSecretName {
		t.Errorf("the drop's audit entry: %s", details)
	}
}

// TestCleanupDoesNotTrustALaggingRead covers forcing the cleanup of a client
// secret superseded moments ago, as an interrupted rotation's is once the next
// rotation succeeds, when Graph fails the removal once and the read that
// follows comes from a replica that doesn't have it yet: it isn't recorded as
// already gone, it stays tracked, and the cleanup fails, so that it's tried
// again, and then removes it (#306).
func TestCleanupDoesNotTrustALaggingRead(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{})
	ci := b.SupersededClientSecrets[0].KeyId
	wantStatus(t, h.call(o.blake, http.MethodPost, cleanupPath(o.build.Id, b.Id, ci),
		api.ForceCleanupRequest{ConfirmAppRegistrationName: o.build.DisplayName}), http.StatusAccepted)
	h.graph.FailNextRemovePasswords(o.contoso, 1)
	h.lagging(ci)
	worker := &bindings.CleanupWorker{Rotator: h.rotator}
	job := &river.Job[bindings.CleanupArgs]{JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: bindings.CleanupAttempts}, Args: bindings.CleanupArgs{BindingID: b.Id}}
	var failure *bindings.CleanupError
	if err := worker.Work(t.Context(), job); !errors.As(err, &failure) || failure.Failed != 1 {
		t.Fatalf("the cleanup = %v, want it to fail, so that River tries it again", err)
	}
	if !slices.Contains(o.inEntra(o.build.ObjectId), ci) {
		t.Fatal("the client secret is gone from Entra, so this proves nothing")
	}
	got := o.binding(o.build.Id, b.Id).SupersededClientSecrets
	if len(got) != 1 || got[0].KeyId != ci || got[0].CleanupError == nil {
		t.Errorf("superseded after the failed removal: %+v, want it still tracked, with why", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.cleaned_up'`); n != 0 {
		t.Errorf("%d cleanups audited", n)
	}
	// River tries again, and Graph removes it.
	if err := worker.Work(t.Context(), job); err != nil {
		t.Fatalf("the cleanup tried again: %v", err)
	}
	if slices.Contains(o.inEntra(o.build.ObjectId), ci) || len(o.binding(o.build.Id, b.Id).SupersededClientSecrets) != 0 {
		t.Error("the cleanup tried again didn't remove it")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.cleaned_up' AND details->>'alreadyGone' = 'false'`); n != 1 {
		t.Errorf("%d cleanups audited as removed", n)
	}
}
