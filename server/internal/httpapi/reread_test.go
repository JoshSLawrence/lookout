package httpapi_test

import (
	"context"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// reread does what a cleanup run's re-read job does for one Entra tenant.
func (h *harness) reread(tenantID uuid.UUID) {
	h.t.Helper()
	if err := bindings.Reread(h.t.Context(), h.syncer, h.rotator, slog.New(slog.DiscardHandler), tenantID); err != nil {
		h.t.Fatalf("re-read %s: %v", tenantID, err)
	}
}

// age makes the app registration's managed client secrets, and its mirrored
// ones, older than the grace periods that protect a client secret just
// created, and syncs, as time passing would.
func (o *bindingsOrg) age(appID uuid.UUID) {
	o.h.t.Helper()
	o.h.exec(`UPDATE binding_client_secrets SET added_at = now() - make_interval(secs => $2) WHERE app_registration_id = $1`,
		appID, int((bindings.BrokenGrace + time.Minute).Seconds()))
	o.h.exec(`UPDATE client_secrets SET first_synced_at = now() - make_interval(secs => $2) WHERE app_registration_id = $1`,
		appID, int((entra.RereadGrace + time.Minute).Seconds()))
	o.h.sync(o.contoso)
}

// mirrored reports whether the mirror has the app registration's client
// secret.
func (o *bindingsOrg) mirrored(appID, keyID uuid.UUID) bool {
	o.h.t.Helper()
	return o.h.count(`SELECT count(*) FROM client_secrets WHERE app_registration_id = $1 AND key_id = $2`, appID, keyID) == 1
}

// TestRereadFindsBrokenBinding covers the case delta sync misses: a
// binding's current client secret is deleted in Entra and no delta query
// reports it. A cleanup run's re-read of the client secrets finds it gone,
// so the binding is broken and its recipients hear, once, however many
// syncs and re-reads follow.
func TestRereadFindsBrokenBinding(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"}})
	missing := b.CurrentClientSecret.KeyId
	o.age(o.hr.Id)

	h.graph.RemoveClientSecretUnreported(o.contoso, o.hr.ObjectId, missing)
	h.sync(o.contoso)
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Active || !o.mirrored(o.hr.Id, missing) {
		t.Fatalf("delta sync saw the deletion, so this test proves nothing: %+v", got)
	}

	h.reread(o.contoso)
	got := o.binding(o.hr.Id, b.Id)
	if got.State != api.Broken || got.BrokenAt == nil || got.CurrentClientSecret == nil || got.CurrentClientSecret.KeyId != missing ||
		got.CurrentClientSecret.ClientSecretId != nil {
		t.Fatalf("after the re-read: %+v", got)
	}
	if o.mirrored(o.hr.Id, missing) {
		t.Error("the mirror still has the deleted client secret")
	}
	want := []string{"blake@contoso.example", "dana@fabrikam.example", "oncall@contoso.example"}
	if to := h.mailTo("Broken binding: Contoso HR Portal"); !slices.Equal(to, want) {
		t.Errorf("Broken binding went to %v", to)
	}

	// Re-reads, delta syncs and the nightly full sync change nothing more,
	// and tell no one again.
	h.reread(o.contoso)
	h.sync(o.contoso)
	h.exec(`UPDATE entra_tenants SET last_full_sync_at = NULL WHERE tenant_id = $1`, o.contoso)
	if res := h.sync(o.contoso); res.Kind != entra.KindFull {
		t.Fatalf("a %s sync, want a full one", res.Kind)
	}
	h.reread(o.contoso)
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Broken {
		t.Errorf("after syncing and re-reading again: %+v", got)
	}
	if to := h.mailTo("Broken binding:"); !slices.Equal(to, want) {
		t.Errorf("Broken binding went to %v after syncing and re-reading again", to)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.broken' AND acting_role = 'system'
		AND details->>'missingKeyId' = $1`, missing.String()); n != 1 {
		t.Errorf("%d Broken bindings audited", n)
	}
}

// TestRereadFindsBrokenBindingWhileSyncsFail covers an Entra tenant whose
// syncs all fail, because Graph won't read one app registration that every
// delta sync must: a successful re-read of an app registration still counts
// for Broken detection, BrokenGrace after the binding began to manage its
// current client secret. Graph, read live, still confirms each one first.
func TestRereadFindsBrokenBindingWhileSyncsFail(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	hr := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	build := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{})
	o.age(o.hr.Id)
	o.age(o.build.Id)

	flaky := h.graph.AddApplication(o.contoso, azure.FakeApp{DisplayName: "Flaky"})
	h.graph.FailApplicationReads(o.contoso, flaky.ObjectID, true)
	syncFails := func() {
		t.Helper()
		if _, err := h.syncer.Sync(t.Context(), o.contoso); err == nil {
			t.Fatal("the sync succeeded, so this test proves nothing")
		}
	}
	syncFails()

	// HR Portal's current client secret is deleted in Entra. Build
	// Pipeline's is still there, but the mirror lost it, as a lagging
	// read could make it.
	hrKey, buildKey := hr.CurrentClientSecret.KeyId, build.CurrentClientSecret.KeyId
	h.graph.RemoveClientSecretUnreported(o.contoso, o.hr.ObjectId, hrKey)
	h.exec(`DELETE FROM client_secrets WHERE app_registration_id = $1 AND key_id = $2`, o.build.Id, buildKey)

	h.reread(o.contoso)
	if got := o.binding(o.hr.Id, hr.Id); got.State != api.Broken || got.BrokenAt == nil {
		t.Fatalf("HR Portal's binding, after a re-read while syncs fail: %+v", got)
	}
	if to := h.mailTo("Broken binding: Contoso HR Portal"); len(to) != 1 {
		t.Errorf("Broken binding went to %v, want HR Portal's Team owner", to)
	}
	if got := o.binding(o.build.Id, build.Id); got.State != api.Active || !o.mirrored(o.build.Id, buildKey) {
		t.Errorf("Build Pipeline's binding, whose client secret Graph still has: %+v, mirrored %t",
			got, o.mirrored(o.build.Id, buildKey))
	}

	// A client secret the binding began to manage within BrokenGrace of the
	// re-read doesn't count yet, since the read may lag its creation; once
	// a re-read starts BrokenGrace after it, it does.
	h.exec(`UPDATE binding_client_secrets SET added_at = now() WHERE binding_id = $1 AND key_id = $2`, build.Id, buildKey)
	h.graph.RemoveClientSecretUnreported(o.contoso, o.build.ObjectId, buildKey)
	h.exec(`DELETE FROM client_secrets WHERE app_registration_id = $1 AND key_id = $2`, o.build.Id, buildKey)
	h.reread(o.contoso)
	if got := o.binding(o.build.Id, build.Id); got.State != api.Active {
		t.Errorf("Build Pipeline's binding, re-read within BrokenGrace: %+v", got)
	}
	h.exec(`UPDATE binding_client_secrets SET added_at = now() - make_interval(secs => $3) WHERE binding_id = $1 AND key_id = $2`,
		build.Id, buildKey, int((bindings.BrokenGrace + time.Minute).Seconds()))
	h.reread(o.contoso)
	if got := o.binding(o.build.Id, build.Id); got.State != api.Broken {
		t.Errorf("Build Pipeline's binding, re-read after BrokenGrace: %+v", got)
	}

	// Syncs still fail; more re-reads tell no one again.
	syncFails()
	h.reread(o.contoso)
	if n := len(h.mailTo("Broken binding:")); n != 2 {
		t.Errorf("%d Broken binding emails, want one for each binding", n)
	}
}

// TestRereadIsolatesFailures covers a re-read that Graph fails for one app
// registration: the others are still read and their bindings broken, and
// the next re-read catches up. A client secret first mirrored within
// RereadGrace is never dropped, since the live read may lag its creation.
func TestRereadIsolatesFailures(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	hr := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	build := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{})
	o.age(o.hr.Id)
	o.age(o.build.Id)
	fresh := h.graph.AddClientSecret(o.contoso, o.build.ObjectId, azure.FakeCredential{DisplayName: "fresh", Lifetime: 100 * 24 * time.Hour})
	h.sync(o.contoso)
	for _, id := range []struct{ app, obj, key uuid.UUID }{
		{o.hr.Id, o.hr.ObjectId, hr.CurrentClientSecret.KeyId},
		{o.build.Id, o.build.ObjectId, build.CurrentClientSecret.KeyId},
		{o.build.Id, o.build.ObjectId, fresh.KeyID},
	} {
		h.graph.RemoveClientSecretUnreported(o.contoso, id.obj, id.key)
	}
	h.graph.FailApplicationReads(o.contoso, o.hr.ObjectId, true)

	res, err := h.syncer.RereadClientSecrets(t.Context(), o.contoso)
	if err != nil || res.Read != 1 || res.Failed != 1 || res.Removed != 1 || res.NotFound != 0 {
		t.Fatalf("the re-read: %+v, %v", res, err)
	}
	if err := h.rotator.Reconcile(t.Context(), o.contoso); err != nil {
		t.Fatal(err)
	}
	if got := o.binding(o.build.Id, build.Id); got.State != api.Broken {
		t.Errorf("Build Pipeline's binding, read: %+v", got)
	}
	if got := o.binding(o.hr.Id, hr.Id); got.State != api.Active || !o.mirrored(o.hr.Id, hr.CurrentClientSecret.KeyId) {
		t.Errorf("HR Portal's binding, which Graph failed to read: %+v", got)
	}
	if !o.mirrored(o.build.Id, fresh.KeyID) {
		t.Error("a client secret first mirrored within RereadGrace was dropped")
	}

	h.graph.FailApplicationReads(o.contoso, o.hr.ObjectId, false)
	o.age(o.build.Id)
	h.reread(o.contoso)
	if got := o.binding(o.hr.Id, hr.Id); got.State != api.Broken {
		t.Errorf("HR Portal's binding, read the next time: %+v", got)
	}
	if o.mirrored(o.build.Id, fresh.KeyID) {
		t.Error("a client secret gone from Entra, mirrored long ago, wasn't dropped")
	}
	if n := len(h.mailTo("Broken binding:")); n != 2 {
		t.Errorf("%d Broken binding emails, want one for each binding's Team owner", n)
	}

	// An Entra connection that Entra refuses fails every read alike, so the
	// re-read stops and says why.
	h.graph.SetClientSecret(o.contoso, "not-the-connection-client-secret")
	res, err = h.syncer.RereadClientSecrets(t.Context(), o.contoso)
	if azure.ProblemOf(err) != azure.ProblemInvalidSecret || res.Read != 0 || res.Failed == 0 {
		t.Errorf("the re-read through a refused connection: %+v, %v", res, err)
	}
}

// TestRereadWaitsForSync covers a re-read racing a sync of the same Entra
// tenant: it writes nothing while the sync runs, since the sync may have
// read Entra before it and write after it, and writes once the sync has
// finished. A sync that started long ago and never finished has died, and
// doesn't hold it up.
func TestRereadWaitsForSync(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	missing := b.CurrentClientSecret.KeyId
	o.age(o.hr.Id)
	h.graph.RemoveClientSecretUnreported(o.contoso, o.hr.ObjectId, missing)

	syncing := func(startedAgo time.Duration) {
		h.exec(`UPDATE entra_tenants SET last_sync_started_at = now() - make_interval(secs => $2),
			last_sync_finished_at = now() - make_interval(secs => $2 + 60) WHERE tenant_id = $1`,
			o.contoso, int(startedAgo.Seconds()))
	}
	syncing(0)
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if _, err := h.syncer.RereadClientSecrets(ctx, o.contoso); err == nil {
		t.Error("a re-read wrote while a sync ran")
	}
	if !o.mirrored(o.hr.Id, missing) {
		t.Fatal("a re-read dropped a client secret while a sync ran")
	}
	// A sync that runs throughout the wait stops the re-read, which isn't a
	// failure: the sync reconciles, and the next cleanup run re-reads.
	h.syncer.RereadSyncWait = 300 * time.Millisecond
	if res, err := h.syncer.RereadClientSecrets(t.Context(), o.contoso); err != nil || !res.SyncBusy || res.Removed != 0 {
		t.Errorf("a re-read through a sync that ran on: %+v, %v", res, err)
	}
	h.reread(o.contoso)
	if !o.mirrored(o.hr.Id, missing) {
		t.Fatal("a re-read dropped a client secret while a sync ran on")
	}
	h.syncer.RereadSyncWait = 0

	done := make(chan error, 1)
	var res entra.RereadResult
	go func() {
		var err error
		res, err = h.syncer.RereadClientSecrets(t.Context(), o.contoso)
		done <- err
	}()
	time.Sleep(300 * time.Millisecond)
	h.exec(`UPDATE entra_tenants SET last_sync_finished_at = now() WHERE tenant_id = $1`, o.contoso)
	if err := <-done; err != nil || res.Removed != 1 {
		t.Fatalf("the re-read once the sync finished: %+v, %v", res, err)
	}
	if o.mirrored(o.hr.Id, missing) {
		t.Error("the re-read didn't drop the client secret once the sync finished")
	}

	build := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{})
	o.age(o.build.Id)
	h.graph.RemoveClientSecretUnreported(o.contoso, o.build.ObjectId, build.CurrentClientSecret.KeyId)
	syncing(entra.SyncTimeout + time.Minute)
	if res, err := h.syncer.RereadClientSecrets(t.Context(), o.contoso); err != nil || res.Removed != 1 {
		t.Fatalf("the re-read past a sync that died: %+v, %v", res, err)
	}
}

// TestRereadLeavesNotFoundToSync covers a re-read that Graph answers 404
// for an app registration with a Rotation binding, as a lagging replica
// might: it's counted and read again next time, but not marked deleted in
// Entra, so its binding isn't paused and no one hears. A sync, which delta
// queries tell of a real deletion, does that.
func TestRereadLeavesNotFoundToSync(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	h.graph.RemoveApplication(o.contoso, o.hr.ObjectId)

	res, err := h.syncer.RereadClientSecrets(t.Context(), o.contoso)
	if err != nil || res.NotFound != 1 || res.Read != 0 || res.Removed != 0 {
		t.Fatalf("the re-read: %+v, %v", res, err)
	}
	h.reread(o.contoso)
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Active || got.PausedAt != nil {
		t.Errorf("after a re-read Graph answered 404 for: %+v", got)
	}
	if a := h.appRegistration(o.blake, "contoso", o.hr.Id).AppRegistration; a.DeletedInEntraAt != nil {
		t.Error("a re-read marked the app registration deleted in Entra")
	}
	if n := len(h.mailTo("Deleted in Entra:")); n != 0 {
		t.Errorf("%d Deleted in Entra emails after re-reading", n)
	}

	h.sync(o.contoso)
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Paused {
		t.Errorf("after the sync: %+v", got)
	}
	if n := len(h.mailTo("Deleted in Entra: Contoso HR Portal")); n != 1 {
		t.Errorf("%d Deleted in Entra emails after the sync", n)
	}
}

// TestWorkerRereadsOnCleanupRuns runs the real River worker: its cleanup
// run queues a re-read of each Entra tenant with a Rotation binding, which
// finds a binding broken that delta sync never would.
func TestWorkerRereadsOnCleanupRuns(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	o.age(o.hr.Id)
	h.graph.RemoveClientSecretUnreported(o.contoso, o.hr.ObjectId, b.CurrentClientSecret.KeyId)
	h.sync(o.contoso)

	log := slog.New(slog.DiscardHandler)
	client, err := worker.New(h.pool, log, prometheus.NewRegistry(), h.deliverer, h.syncer, h.rotator, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	completed, cancel := client.Subscribe(river.EventKindJobCompleted)
	defer cancel()
	if err := client.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.Stop(stopCtx); err != nil {
			t.Errorf("stop worker: %v", err)
		}
	})
	deadline := time.After(30 * time.Second)
	for reread := false; !reread; {
		select {
		case ev := <-completed:
			reread = ev.Job.Kind == (bindings.RereadArgs{}).Kind()
		case <-deadline:
			t.Fatal("no re-read of client secrets completed within 30s of starting the worker")
		}
	}
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Broken {
		t.Errorf("after the worker's re-read: %+v", got)
	}
}
