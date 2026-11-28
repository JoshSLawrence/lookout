package httpapi_test

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

const orphanHandlingPath = "/api/v1/orgs/contoso/orphan-handling"

// setOrphanHandling sets the Organization's Orphan handling, as an
// Organization admin.
func (h *harness) setOrphanHandling(admin *browser, handling api.OrphanHandlingHandling) {
	h.t.Helper()
	wantStatus(h.t, h.call(admin, http.MethodPut, orphanHandlingPath, api.OrphanHandling{Handling: handling}), http.StatusOK)
}

// recordAttempt records an addPassword attempt on the app registration, as
// a rotation does before it calls Graph, made at, and returns its ID.
func (h *harness) recordAttempt(appID uuid.UUID, name string, end, at time.Time) uuid.UUID {
	h.t.Helper()
	return h.recordAttemptAs(uuid.New(), appID, name, end, at)
}

// recordAttemptAs records attempt id, as recordAttempt does.
func (h *harness) recordAttemptAs(id, appID uuid.UUID, name string, end, at time.Time) uuid.UUID {
	h.t.Helper()
	h.exec(`INSERT INTO client_secret_attempts (id, app_registration_id, organization_id, display_name, end_at, created_at)
		SELECT $5, id, organization_id, $2, $3, $4 FROM app_registrations WHERE id = $1`, appID, name, end, at, id)
	return id
}

// plantOrphan leaves what a rotation whose addPassword answer was lost, or
// that was interrupted before it tracked what it created, leaves: an
// attempt, and the client secret Graph created for it now, named base and
// the attempt's own part of its ID (orphans.DisplayName). It syncs, so the
// mirror has it too.
func (h *harness) plantOrphan(tenantID, objectID, appID uuid.UUID, base string) azure.ClientSecret {
	h.t.Helper()
	id := uuid.New()
	name := orphans.DisplayName(base, id)
	s := h.plantLookalike(tenantID, objectID, name, 0)
	h.recordAttemptAs(id, appID, name, *s.End, *s.Start)
	return s
}

// plantLookalike adds a client secret named name, started ago, with no
// attempt of this deployment: another deployment's, or a person's, named
// as Lookout names them.
func (h *harness) plantLookalike(tenantID, objectID uuid.UUID, name string, ago time.Duration) azure.ClientSecret {
	h.t.Helper()
	s := h.graph.AddClientSecret(tenantID, objectID, azure.FakeCredential{DisplayName: name, Lifetime: 180 * 24 * time.Hour})
	start := time.Now().Add(-ago)
	h.graph.SetClientSecretStart(tenantID, objectID, s.KeyID, start)
	s.Start = &start
	h.sync(tenantID)
	return s
}

// rereadLater does what a cleanup run does for the Entra tenant, once every
// attempt so far is later older.
func (h *harness) rereadLater(tenantID uuid.UUID, later time.Duration) {
	h.t.Helper()
	h.ageAttempts(later)
	h.reread(tenantID)
}

// ageAttempts makes every attempt so far d older, as time passing would:
// the sweep goes by the database's clock.
func (h *harness) ageAttempts(d time.Duration) {
	h.t.Helper()
	h.exec(`UPDATE client_secret_attempts SET created_at = created_at - make_interval(secs => $1)`, d.Seconds())
}

// unresolveAttempts makes every attempt look as if it never resolved, as
// if Lookout had lost track of what each created: the sweep must still
// never touch a client secret Lookout tracks.
func (h *harness) unresolveAttempts() {
	h.t.Helper()
	h.exec(`UPDATE client_secret_attempts SET resolved_at = NULL, key_id = NULL`)
}

// sweepLater is a cleanup run's sweep, as of later than now.
const sweepLater = 2 * time.Hour

// clientSecretView is the app registration's client secret with keyID, as
// the API shows it.
func (o *bindingsOrg) clientSecretView(appID, keyID uuid.UUID) (api.ClientSecret, bool) {
	o.h.t.Helper()
	for _, s := range o.detail(appID).AppRegistration.ClientSecrets {
		if s.KeyId == keyID {
			return s, true
		}
	}
	return api.ClientSecret{}, false
}

// orphanAudits counts the audit entries of action about the client secret
// with keyID.
func (h *harness) orphanAudits(action string, keyID uuid.UUID) int {
	h.t.Helper()
	return h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND acting_role = 'system' AND details->>'keyId' = $2`,
		action, keyID.String())
}

// TestOrphanHandlingSetting covers the Organization's Orphan handling: it
// starts as Delete, any member reads it, only Organization admins change
// it, and each change is audited once.
func TestOrphanHandlingSetting(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	get := func(b *browser) api.OrphanHandlingHandling {
		res := h.call(b, http.MethodGet, orphanHandlingPath, nil)
		wantStatus(t, res, http.StatusOK)
		return decode[api.OrphanHandling](t, res).Handling
	}
	if got := get(o.blake); got != api.Delete {
		t.Fatalf("a new Organization's Orphan handling is %q, want delete", got)
	}
	wantError(t, h.call(o.blake, http.MethodPut, orphanHandlingPath, api.OrphanHandling{Handling: api.ReportOnly}),
		http.StatusForbidden, "organization_admin_required")
	for range 2 {
		h.setOrphanHandling(o.avery, api.ReportOnly)
	}
	if got := get(o.blake); got != api.ReportOnly {
		t.Errorf("after an Organization admin chose Report only: %q", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization.orphan_handling_changed'
		AND details->>'from' = 'delete' AND details->>'to' = 'report_only' AND acting_role = 'organization_admin'`); n != 1 {
		t.Errorf("%d changes audited, want 1: saving the same handling again records nothing", n)
	}
}

// TestSweepDeletesOrphans covers a cleanup run's sweep under Orphan
// handling Delete. A real orphan, from an addPassword answer lost while the
// rotation couldn't read the app registration to find it, is deleted from
// Entra once its attempt is more than an hour old, audited and listed in
// the next digest, and nobody is emailed. A client secret named as Lookout
// names them, with no attempt of this deployment, such as another
// deployment's, is never deleted.
func TestSweepDeletesOrphans(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	lookalike := h.plantLookalike(o.contoso, o.hr.ObjectId, "Lookout: contoso-hr-portal-client-secret "+time.Now().UTC().Format(time.DateOnly), 3*time.Hour)

	// The answer is lost, and the rotation can't read the app registration
	// to find what Graph created.
	before := o.inEntra(o.hr.ObjectId)
	h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
	h.graph.FailApplicationReads(o.contoso, o.hr.ObjectId, true)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, sc.binding.Id)+"/rotate", nil), http.StatusAccepted)
	if err := h.rotateAll()[sc.binding.Id]; err == nil {
		t.Fatal("a rotation whose answer was lost succeeded")
	}
	h.graph.FailApplicationReads(o.contoso, o.hr.ObjectId, false)
	var orphan uuid.UUID
	for _, k := range o.inEntra(o.hr.ObjectId) {
		if !slices.Contains(before, k) {
			orphan = k
		}
	}
	if orphan == uuid.Nil {
		t.Fatal("Graph created nothing")
	}
	h.sync(o.contoso)
	h.deliverAll()
	sent := len(h.mail.Sent())

	// Within the hour, it might still be tracked: the sweep waits.
	h.reread(o.contoso)
	if !slices.Contains(o.inEntra(o.hr.ObjectId), orphan) {
		t.Fatal("the sweep deleted a client secret whose attempt is less than an hour old")
	}

	h.rereadLater(o.contoso, sweepLater)
	keys := o.inEntra(o.hr.ObjectId)
	if slices.Contains(keys, orphan) {
		t.Fatal("the orphaned client secret is still in Entra")
	}
	for what, k := range map[string]uuid.UUID{"with no attempt of this deployment": lookalike.KeyID,
		"current": sc.binding.CurrentClientSecret.KeyId, "superseded": sc.binding.SupersededClientSecrets[0].KeyId} {
		if !slices.Contains(keys, k) {
			t.Errorf("the sweep deleted the client secret %s", what)
		}
	}
	if o.mirrored(o.hr.Id, orphan) {
		t.Error("the mirror still has the deleted orphaned client secret")
	}
	// It leaves a tombstone, so no sync puts it back (#299).
	if n := h.count(`SELECT count(*) FROM removed_client_secrets WHERE app_registration_id = $1 AND key_id = $2`, o.hr.Id, orphan); n != 1 {
		t.Errorf("%d tombstones of the deleted orphan, want 1", n)
	}
	if n := h.orphanAudits("client_secret.orphan_deleted", orphan); n != 1 {
		t.Errorf("%d deletions audited, want 1", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action LIKE 'client_secret.orphan_%'`); n != 1 {
		t.Errorf("%d orphan audit entries, want only the deletion", n)
	}
	if n := h.count(`SELECT count(*) FROM client_secret_attempts WHERE resolved_at IS NULL`); n != 0 {
		t.Errorf("%d attempts unresolved after the sweep deleted their orphans", n)
	}
	// Recorded for digests, with no delivery: nobody hears now.
	if n := h.count(`SELECT count(*) FROM river_job j JOIN notification_events e ON e.id = (j.args->>'eventId')::uuid
		WHERE j.kind = $1 AND e.kind = 'orphan_deleted'`, notify.DeliverArgs{}.Kind()); n != 0 {
		t.Errorf("%d deliveries queued for a deleted orphan", n)
	}
	h.deliverAll()
	if got := len(h.mail.Sent()); got != sent {
		t.Errorf("%d emails sent about a deleted orphan, want none", got-sent)
	}

	// Sweeping again changes nothing more.
	removed := h.graph.PasswordsRemoved(o.contoso)
	h.rereadLater(o.contoso, sweepLater)
	if h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("a second sweep deleted something more")
	}

	// The next Team digest lists the deletion.
	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("sent %d digests, want Payments'", n)
	}
	d := h.digestData(notify.KindTeamDigest)[0]
	if got := countsOf(d.Since)["Orphaned client secrets deleted"]; got != 1 {
		t.Errorf("the digest counts %d orphaned client secrets deleted, want 1: %+v", got, d.Since)
	}
	// Deleted, so nothing about it needs attention.
	for _, a := range attentionOf(d) {
		if strings.HasPrefix(a, "Orphaned client secret:") {
			t.Errorf("a deleted orphan needs attention: %v", attentionOf(d))
		}
	}
}

// TestSweepNeverTouchesTrackedClientSecrets covers the client secrets
// Lookout tracks, even were each one's attempt never resolved: a Rotation
// binding's current, superseded and pending client secrets are never
// swept, nor is one named as Lookout names them that no attempt of this
// deployment made.
func TestSweepNeverTouchesTrackedClientSecrets(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	// A second rotation, so a client secret Lookout created is superseded.
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()
	b = o.binding(o.hr.Id, b.Id)
	name := "Lookout: contoso-hr-portal-client-secret " + time.Now().UTC().Format(time.DateOnly)
	// One a rotation created and recorded as pending, before it was
	// interrupted.
	pending := h.plantOrphan(o.contoso, o.hr.ObjectId, o.hr.Id, name)
	h.exec(`INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id, end_at) VALUES ($1, $2, $3, $4)`,
		b.Id, o.hr.Id, pending.KeyID, *pending.End)
	lookalike := h.plantLookalike(o.contoso, o.hr.ObjectId, name, 3*time.Hour)
	h.unresolveAttempts()
	before := o.inEntra(o.hr.ObjectId)

	h.setOrphanHandling(o.avery, api.Delete)
	h.rereadLater(o.contoso, sweepLater)
	if got := o.inEntra(o.hr.ObjectId); !slices.Equal(got, before) {
		t.Fatalf("the sweep deleted a tracked client secret: %v, was %v", got, before)
	}
	for _, k := range append([]uuid.UUID{b.CurrentClientSecret.KeyId, pending.KeyID, lookalike.KeyID}, keysOf(b.SupersededClientSecrets)...) {
		if !slices.Contains(before, k) {
			t.Fatalf("the test lost a client secret: %s", k)
		}
	}
	h.setOrphanHandling(o.avery, api.ReportOnly)
	h.rereadLater(o.contoso, sweepLater)
	if n := h.count(`SELECT count(*) FROM orphaned_client_secrets`); n != 0 {
		t.Errorf("%d tracked client secrets reported as orphaned", n)
	}
}

func keysOf(secrets []api.ManagedClientSecret) []uuid.UUID {
	out := make([]uuid.UUID, len(secrets))
	for i, s := range secrets {
		out[i] = s.KeyId
	}
	return out
}

// TestSweepAfterRelease covers a Team releasing an app registration in the
// middle of a cleanup run, between the re-read's Graph read and the sweep,
// and claiming it again: the released bindings' client secrets, whose values
// are still in their Key Vault secrets, were tracked, so their attempts
// resolved, and the sweep never deletes them.
func TestSweepAfterRelease(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	current := b.CurrentClientSecret.KeyId
	// An attempt of the same day that never resolved, made as the current
	// client secret started, as a lost answer that created nothing leaves:
	// the current client secret is still its own, resolved, attempt's.
	cs, ok := o.clientSecretView(o.hr.Id, current)
	if !ok || cs.DisplayName == nil || cs.EndAt == nil || cs.StartAt == nil {
		t.Fatalf("the current client secret: %+v", cs)
	}
	h.recordAttempt(o.hr.Id, *cs.DisplayName, *cs.EndAt, *cs.StartAt)
	res, err := h.syncer.RereadClientSecrets(t.Context(), o.contoso)
	if err != nil {
		t.Fatal(err)
	}
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
	h.ageAttempts(sweepLater)
	if sw, err := h.rotator.SweepOrphans(t.Context(), o.contoso, res.Live); err != nil || sw.Deleted != 0 || sw.Reported != 0 {
		t.Fatalf("the sweep after a release: %+v, %v", sw, err)
	}
	if !slices.Contains(o.inEntra(o.hr.ObjectId), current) {
		t.Fatal("the released binding's current client secret was deleted")
	}

	// Claimed again, with a new binding rotated at once: still nothing of
	// the old binding's goes.
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)
	hr := o.detail(o.hr.Id).AppRegistration
	o.rotatedBinding(hr, "hr-portal", api.CreateRotationBindingRequest{KeyVaultSecretName: b.KeyVaultSecretName + "-2"})
	h.rereadLater(o.contoso, sweepLater)
	if !slices.Contains(o.inEntra(o.hr.ObjectId), current) {
		t.Fatal("re-claiming let the sweep delete the released binding's current client secret")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action LIKE 'client_secret.orphan_%'`); n != 0 {
		t.Errorf("%d orphan audit entries after a release and a re-claim", n)
	}
}

// TestSweepReportsOrphans covers a cleanup run's sweep under Orphan
// handling Report only: the orphaned client secret stays in Entra, shows as
// orphaned, the master list finds it, its app registration's Recipients
// are emailed once however often it's found, and the next digest lists it.
// Switching to Delete deletes it on the next cleanup run.
func TestSweepReportsOrphans(t *testing.T) {
	parallel(t)
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	h.exec(`UPDATE rotation_bindings SET extra_recipients = '{oncall@contoso.example}' WHERE app_registration_id = $1`, o.hr.Id)
	h.setOrphanHandling(o.avery, api.ReportOnly)
	orphan := h.plantOrphan(o.contoso, o.hr.ObjectId, o.hr.Id, "Lookout: contoso-hr-portal-client-secret 2026-11-14")
	const subject = "Orphaned client secret: Contoso HR Portal"

	for range 2 {
		h.rereadLater(o.contoso, sweepLater)
	}
	if !slices.Contains(o.inEntra(o.hr.ObjectId), orphan.KeyID) {
		t.Fatal("Report only deleted the orphaned client secret")
	}
	s, ok := o.clientSecretView(o.hr.Id, orphan.KeyID)
	if !ok || !s.Orphaned || s.Managed {
		t.Errorf("the orphaned client secret, as the API shows it: %+v", s)
	}
	for _, other := range o.detail(o.hr.Id).AppRegistration.ClientSecrets {
		if other.KeyId != orphan.KeyID && other.Orphaned {
			t.Errorf("another client secret shows as orphaned: %+v", other)
		}
	}
	if got := o.names(t, "hasOrphanedClientSecrets=true"); !slices.Equal(got, []string{"contoso/Contoso HR Portal"}) {
		t.Errorf("the master list of app registrations with orphaned client secrets: %v", got)
	}
	if got := o.names(t, "hasOrphanedClientSecrets=false"); slices.Contains(got, "contoso/Contoso HR Portal") || len(got) == 0 {
		t.Errorf("the master list of app registrations without orphaned client secrets: %v", got)
	}

	want := []string{"blake@contoso.example", "dana@fabrikam.example", "oncall@contoso.example"}
	if got := h.mailTo(subject); !slices.Equal(got, want) {
		t.Fatalf("the orphaned client secret was emailed to %v, want %v", got, want)
	}
	for _, m := range h.mail.Sent() {
		if strings.Contains(m.Message.Subject, subject) &&
			(!strings.Contains(m.Message.Text, orphan.KeyID.String()) || !strings.Contains(m.Message.Text, "az ad app credential delete")) {
			t.Errorf("the email doesn't say which client secret, or how to delete it:\n%s", m.Message.Text)
		}
	}
	h.rereadLater(o.contoso, sweepLater)
	if got := h.mailTo(subject); len(got) != len(want) {
		t.Errorf("finding it again emailed again: %v", got)
	}
	if n := h.orphanAudits("client_secret.orphan_reported", orphan.KeyID); n != 1 {
		t.Errorf("%d reports audited, want 1", n)
	}

	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("sent %d digests, want Payments'", n)
	}
	d := h.digestData(notify.KindTeamDigest)[0]
	if countsOf(d.Since)["Orphaned client secrets found"] != 1 {
		t.Errorf("since the last digest: %v", countsOf(d.Since))
	}
	// Left in Entra under Report only, it needs attention until someone
	// deletes it.
	found := false
	for _, a := range attentionOf(d) {
		found = found || (strings.HasPrefix(a, "Orphaned client secret: Contoso HR Portal (") && strings.HasSuffix(a, ", still in Entra)"))
	}
	if !found {
		t.Errorf("needs attention: %v, want the orphan left in Entra", attentionOf(d))
	}

	// Switching to Delete deletes it on the next cleanup run, telling no one.
	h.deliverAll()
	sent := len(h.mail.Sent())
	h.setOrphanHandling(o.avery, api.Delete)
	h.rereadLater(o.contoso, sweepLater)
	if slices.Contains(o.inEntra(o.hr.ObjectId), orphan.KeyID) {
		t.Fatal("the reported orphan wasn't deleted once Orphan handling was Delete")
	}
	if _, ok := o.clientSecretView(o.hr.Id, orphan.KeyID); ok {
		t.Error("the API still shows the deleted orphaned client secret")
	}
	if got := o.names(t, "hasOrphanedClientSecrets=true"); len(got) != 0 {
		t.Errorf("the master list still finds orphaned client secrets: %v", got)
	}
	if n := h.orphanAudits("client_secret.orphan_deleted", orphan.KeyID); n != 1 {
		t.Errorf("%d deletions audited, want 1", n)
	}
	h.deliverAll()
	if got := len(h.mail.Sent()); got != sent {
		t.Errorf("%d emails about the deletion, want none", got-sent)
	}
}

// TestSweepLeavesOrphansEntraWontDelete covers Delete when Lookout may no
// longer write to the app registration: the orphaned client secret is
// recorded, so it shows as orphaned, but nobody is emailed until the
// Organization chooses Report only, and then only once.
func TestSweepLeavesOrphansEntraWontDelete(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	orphan := h.plantOrphan(o.contoso, o.hr.ObjectId, o.hr.Id, "Lookout: contoso-hr-portal-client-secret 2026-11-14")
	h.graph.SetWriteMode(o.contoso, azure.WriteModeReadOnly)
	h.exec(`UPDATE entra_tenants SET write_mode = 'read_only' WHERE tenant_id = $1`, o.contoso)

	h.rereadLater(o.contoso, sweepLater)
	if !slices.Contains(o.inEntra(o.hr.ObjectId), orphan.KeyID) {
		t.Fatal("a Read-only connection deleted a client secret")
	}
	if s, _ := o.clientSecretView(o.hr.Id, orphan.KeyID); !s.Orphaned {
		t.Errorf("an orphaned client secret Entra won't delete isn't shown as orphaned: %+v", s)
	}
	const subject = "Orphaned client secret: Contoso HR Portal"
	if got := h.mailTo(subject); len(got) != 0 {
		t.Errorf("Delete emailed %v", got)
	}
	h.setOrphanHandling(o.avery, api.ReportOnly)
	for range 2 {
		h.rereadLater(o.contoso, sweepLater)
	}
	if got := h.mailTo(subject); !slices.Equal(got, []string{"blake@contoso.example"}) {
		t.Errorf("once Report only, it was emailed to %v", got)
	}
}

// TestSweepSkipsOrphansGoneMeanwhile covers an orphaned client secret
// that's deleted outside Lookout between the sweep's read and its delete:
// it's neither recorded nor emailed about.
func TestSweepSkipsOrphansGoneMeanwhile(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	orphan := h.plantOrphan(o.contoso, o.hr.ObjectId, o.hr.Id, "Lookout: contoso-hr-portal-client-secret 2026-11-14")
	res, err := h.syncer.RereadClientSecrets(t.Context(), o.contoso)
	if err != nil {
		t.Fatal(err)
	}
	h.graph.RemoveClientSecretUnreported(o.contoso, o.hr.ObjectId, orphan.KeyID)
	h.ageAttempts(sweepLater)
	if sw, err := h.rotator.SweepOrphans(t.Context(), o.contoso, res.Live); err != nil || sw.Deleted != 0 || sw.Reported != 0 {
		t.Errorf("the sweep of an orphan gone meanwhile: %+v, %v", sw, err)
	}
	if n := h.count(`SELECT count(*) FROM orphaned_client_secrets`) + h.count(`SELECT count(*) FROM audit_entries WHERE action LIKE 'client_secret.orphan_%'`); n != 0 {
		t.Errorf("an orphan gone meanwhile was recorded or audited (%d rows)", n)
	}
}

// TestRotationOrphansHonourHandling covers a rotation whose addPassword
// answer is lost, so Graph created a client secret Lookout never received
// the value of. Under Report only it stays in Entra and is reported once,
// rather than tracked or removed; under Delete it's removed, audited and
// listed for digests, as before.
func TestRotationOrphansHonourHandling(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	h.setOrphanHandling(o.avery, api.ReportOnly)
	start := o.inEntra(o.hr.ObjectId)
	removed := h.graph.PasswordsRemoved(o.contoso)

	h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	err := h.rotateAll()[b.Id]
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "reported them as orphaned") {
		t.Fatalf("rotation = %v, want a failure that reported the orphaned client secret", err)
	}
	now := o.inEntra(o.hr.ObjectId)
	if len(now) != len(start)+1 || h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Fatalf("Report only removed the orphaned client secret: %v, was %v", now, start)
	}
	var orphan uuid.UUID
	for _, k := range now {
		if !slices.Contains(start, k) {
			orphan = k
		}
	}
	if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets`); n != 0 {
		t.Errorf("%d pending client secrets: an orphan isn't tracked", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.orphan_reported' AND details->>'foundBy' = 'rotation'
		AND details->>'keyId' = $1`, orphan.String()); n != 1 {
		t.Errorf("%d reports audited", n)
	}
	if got := h.mailTo("Orphaned client secret: Contoso HR Portal"); !slices.Equal(got, []string{"blake@contoso.example"}) {
		t.Errorf("the orphaned client secret was emailed to %v", got)
	}

	// The next rotation succeeds, and leaves the orphan untracked, and shown
	// as one.
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()
	h.sync(o.contoso)
	if s, ok := o.clientSecretView(o.hr.Id, orphan); !ok || !s.Orphaned || s.Managed || s.Superseded {
		t.Errorf("after a successful rotation, the orphan is %+v", s)
	}

	// Under Delete, the next lost answer's orphan is removed, and only that
	// one: the reported orphan is left to the sweep.
	h.setOrphanHandling(o.avery, api.Delete)
	before := o.inEntra(o.hr.ObjectId)
	removed = h.graph.PasswordsRemoved(o.contoso)
	h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	err = h.rotateAll()[b.Id]
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "found and removed them") {
		t.Fatalf("rotation under Delete = %v", err)
	}
	if got := o.inEntra(o.hr.ObjectId); !slices.Equal(got, before) || h.graph.PasswordsRemoved(o.contoso) != removed+1 {
		t.Errorf("under Delete: %v, was %v; removed %d", got, before, h.graph.PasswordsRemoved(o.contoso)-removed)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.orphan_deleted' AND details->>'foundBy' = 'rotation'`); n != 1 {
		t.Errorf("%d deletions audited", n)
	}
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = 'orphan_deleted'`); n != 1 {
		t.Errorf("%d orphan_deleted events for digests", n)
	}
}

// TestSelfRotationOrphansHonourHandling covers a self-rotation whose
// addPassword answer is lost: under Report only the orphaned client secret
// stays on the connection's app registration and Organization admins are
// told, once.
func TestSelfRotationOrphansHonourHandling(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	h.setOrphanHandling(o.avery, api.ReportOnly)
	keys := clientSecretKeyIDs(h.fakeApp(contoso, connectionAppID(contoso)))

	h.graph.LoseNextAddPasswordAnswers(contoso, 1)
	_, err := h.selfRotate(id, true)
	var failure *selfrotation.RotationError
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "reported them as orphaned") {
		t.Fatalf("rotation whose answer was lost: %v", err)
	}
	if got := clientSecretKeyIDs(h.fakeApp(contoso, connectionAppID(contoso))); len(got) != len(keys)+1 {
		t.Fatalf("Report only removed the orphaned client secret: %v, was %v", got, keys)
	}
	if got := h.mailTo("Orphaned client secret: " + azure.FakeConnectionAppName); !slices.Equal(got, []string{"avery@contoso.example"}) {
		t.Errorf("the orphaned client secret was emailed to %v, want the Organization admin", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.orphan_reported' AND details->>'foundBy' = 'self_rotation'`); n != 1 {
		t.Errorf("%d reports audited", n)
	}
}

// TestSweepConnectionApps covers the sweep of a connection's own app
// registration, which has no Rotation binding. Its stored, pending and
// superseded client secrets are never swept, even were their attempts
// never resolved, nor is one another deployment's self-rotation made with
// the same name. A real orphan, from a self-rotation whose addPassword
// answer was lost while it couldn't read the app registration, is reported
// to Organization admins once under Report only, and deleted under Delete.
func TestSweepConnectionApps(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	conn := connectionAppID(contoso)
	id := h.entraSelfRotationID(contoso)
	var connID uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `SELECT id FROM app_registrations WHERE entra_tenant_id = $1 AND object_id = $2`, contoso, conn).Scan(&connID); err != nil {
		t.Fatal(err)
	}
	// A self-rotation that succeeds: the seeded client secret is superseded,
	// and the new one stored.
	h.mustSelfRotate(id, true, selfrotation.OutcomeRotated)
	name := "Lookout: self-rotation " + time.Now().UTC().Format(time.DateOnly)
	// One a self-rotation stored as pending, before it was interrupted.
	pending := h.plantOrphan(contoso, conn, connID, name)
	h.exec(`UPDATE connection_self_rotations SET pending_key_id = $2, pending_end_at = $3, pending_key_version = 1, pending_ciphertext = '\x00'
		WHERE id = $1`, id, pending.KeyID, *pending.End)
	lookalike := h.plantLookalike(contoso, conn, name, 3*time.Hour)
	h.unresolveAttempts()
	stored := clientSecretKeyIDs(h.fakeApp(contoso, conn))
	if len(stored) != 4 {
		t.Fatalf("the connection's app registration has %v, want the superseded, stored, pending and lookalike client secrets", stored)
	}
	h.setOrphanHandling(o.avery, api.Delete)
	h.rereadLater(contoso, sweepLater)
	if got := clientSecretKeyIDs(h.fakeApp(contoso, conn)); !slices.Equal(got, stored) {
		t.Fatalf("the sweep deleted one of the connection's own client secrets: %v, was %v", got, stored)
	}
	if !slices.Contains(stored, lookalike.KeyID) {
		t.Fatal("the test lost the lookalike")
	}
	h.exec(`UPDATE connection_self_rotations SET pending_key_id = NULL, pending_end_at = NULL, pending_key_version = NULL, pending_ciphertext = NULL WHERE id = $1`, id)
	h.graph.RemoveClientSecret(contoso, conn, pending.KeyID)
	h.exec(`DELETE FROM client_secret_attempts`)
	h.sync(contoso)

	// A lost answer the self-rotation couldn't look for.
	h.setOrphanHandling(o.avery, api.ReportOnly)
	before := clientSecretKeyIDs(h.fakeApp(contoso, conn))
	h.graph.LoseNextAddPasswordAnswers(contoso, 1)
	h.graph.FailApplicationReads(contoso, conn, true)
	if _, err := h.selfRotate(id, true); err == nil {
		t.Fatal("a self-rotation whose answer was lost succeeded")
	}
	h.graph.FailApplicationReads(contoso, conn, false)
	var orphan uuid.UUID
	for _, k := range clientSecretKeyIDs(h.fakeApp(contoso, conn)) {
		if !slices.Contains(before, k) {
			orphan = k
		}
	}
	if orphan == uuid.Nil {
		t.Fatal("Graph created nothing")
	}
	h.sync(contoso)
	tenants, err := dbq.New(h.pool).ListEntraTenantsToReread(t.Context())
	if err != nil || !slices.Contains(tenants, contoso) {
		t.Fatalf("cleanup runs re-read %v (%v), want the Entra tenant with an attempt that never resolved", tenants, err)
	}
	const subject = "Orphaned client secret: " + azure.FakeConnectionAppName
	for range 2 {
		h.rereadLater(contoso, sweepLater)
	}
	if got := h.mailTo(subject); !slices.Equal(got, []string{"avery@contoso.example"}) {
		t.Fatalf("the connection's orphaned client secret was emailed to %v, want the Organization admin once", got)
	}

	h.setOrphanHandling(o.avery, api.Delete)
	h.rereadLater(contoso, sweepLater)
	got := clientSecretKeyIDs(h.fakeApp(contoso, conn))
	if slices.Contains(got, orphan) || !slices.Equal(got, before) {
		t.Fatalf("after sweeping under Delete: %v, want %v", got, before)
	}
	if n := h.orphanAudits("client_secret.orphan_deleted", orphan); n != 1 {
		t.Errorf("%d deletions audited", n)
	}
	// The connection still works.
	h.sync(contoso)
}

// TestPurgeAttempts covers the retention of addPassword attempts: they go
// a week after the last one of their app registration and display name,
// together, so an unresolved one never outlives the resolved one that
// tells its client secret apart; one whose orphan is still recorded stays.
func TestPurgeAttempts(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	old := time.Now().Add(-orphans.AttemptRetention - time.Hour)
	end := time.Now().AddDate(0, 6, 0)
	gone := h.recordAttempt(o.hr.Id, "Lookout: a 2026-11-01", end, old)
	keptByNewer := h.recordAttempt(o.hr.Id, "Lookout: b 2026-11-01", end, old)
	h.recordAttempt(o.hr.Id, "Lookout: b 2026-11-01", end, time.Now())
	orphan := h.recordAttempt(o.hr.Id, "Lookout: c 2026-11-01", end, old)
	key := uuid.New()
	h.exec(`UPDATE client_secret_attempts SET key_id = $2 WHERE id = $1`, orphan, key)
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id)
		SELECT id, organization_id, $2 FROM app_registrations WHERE id = $1`, o.hr.Id, key)

	n, err := orphans.PurgeAttempts(t.Context(), dbq.New(h.pool), time.Now())
	if err != nil || n != 1 {
		t.Fatalf("purged %d (%v), want 1", n, err)
	}
	for id, want := range map[uuid.UUID]int{gone: 0, keptByNewer: 1, orphan: 1} {
		if got := h.count(`SELECT count(*) FROM client_secret_attempts WHERE id = $1`, id); got != want {
			t.Errorf("attempt %s: %d rows, want %d", id, got, want)
		}
	}
}

// TestSweepLeavesForeignLookalikes covers client secrets another
// deployment, or another Organization of this one, made on the same app
// registration with the same Key Vault secret name, lifetime and moment as
// one of this deployment's attempts that created nothing: none has the
// attempt's own display name, so none is touched.
func TestSweepLeavesForeignLookalikes(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	base := "Lookout: contoso-hr-portal-client-secret " + time.Now().UTC().Format(time.DateOnly)
	foreign := h.plantLookalike(o.contoso, o.hr.ObjectId, orphans.DisplayName(base, uuid.New()), 0)
	older := h.plantLookalike(o.contoso, o.hr.ObjectId, base, 0)
	// Our attempt, made 10 minutes before them, with the same expiry: Graph
	// created nothing for it.
	id := uuid.New()
	h.recordAttemptAs(id, o.hr.Id, orphans.DisplayName(base, id), *foreign.End, foreign.Start.Add(-10*time.Minute))
	for _, handling := range []api.OrphanHandlingHandling{api.Delete, api.ReportOnly} {
		h.setOrphanHandling(o.avery, handling)
		h.rereadLater(o.contoso, sweepLater)
		for _, k := range []uuid.UUID{foreign.KeyID, older.KeyID} {
			if !slices.Contains(o.inEntra(o.hr.ObjectId), k) {
				t.Fatalf("under %s, a lookalike with no attempt of this deployment was deleted", handling)
			}
		}
		if n := h.count(`SELECT count(*) FROM orphaned_client_secrets`); n != 0 {
			t.Fatalf("under %s, %d lookalikes recorded as orphaned", handling, n)
		}
	}
}

// TestSweepPicksTheRealOrphan covers a real orphan beside lookalikes made
// at the same moment: only the real one, with its attempt's own display
// name, is deleted.
func TestSweepPicksTheRealOrphan(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	base := "Lookout: contoso-hr-portal-client-secret " + time.Now().UTC().Format(time.DateOnly)
	foreign := h.plantLookalike(o.contoso, o.hr.ObjectId, orphans.DisplayName(base, uuid.New()), 0)
	orphan := h.plantOrphan(o.contoso, o.hr.ObjectId, o.hr.Id, base)
	h.rereadLater(o.contoso, sweepLater)
	in := o.inEntra(o.hr.ObjectId)
	if !slices.Contains(in, foreign.KeyID) || slices.Contains(in, orphan.KeyID) {
		t.Errorf("foreign kept: %v, real orphan kept: %v; want the foreign kept and the real orphan deleted",
			slices.Contains(in, foreign.KeyID), slices.Contains(in, orphan.KeyID))
	}
}

// TestSweepActsOnNoAmbiguousMatch covers two client secrets with one
// attempt's display name: Lookout can't tell which it created, so it
// deletes and reports neither, audits it once, and leaves the attempt open.
func TestSweepActsOnNoAmbiguousMatch(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	orphan := h.plantOrphan(o.contoso, o.hr.ObjectId, o.hr.Id, "Lookout: contoso-hr-portal-client-secret 2026-11-14")
	twin := h.plantLookalike(o.contoso, o.hr.ObjectId, *orphan.DisplayName, 0)
	for _, handling := range []api.OrphanHandlingHandling{api.Delete, api.ReportOnly} {
		h.setOrphanHandling(o.avery, handling)
		h.rereadLater(o.contoso, sweepLater)
		in := o.inEntra(o.hr.ObjectId)
		if !slices.Contains(in, orphan.KeyID) || !slices.Contains(in, twin.KeyID) {
			t.Fatalf("under %s, the sweep acted on an ambiguous match", handling)
		}
	}
	if n := h.count(`SELECT count(*) FROM orphaned_client_secrets`); n != 0 {
		t.Errorf("%d ambiguous client secrets reported", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.orphan_ambiguous' AND details->'keyIds' ? $1 AND details->'keyIds' ? $2`,
		orphan.KeyID.String(), twin.KeyID.String()); n != 1 {
		t.Errorf("%d ambiguous matches audited, want 1", n)
	}
	if n := h.count(`SELECT count(*) FROM client_secret_attempts WHERE resolved_at IS NULL AND ambiguous_at IS NOT NULL`); n != 1 {
		t.Errorf("%d attempts left open and marked ambiguous, want 1", n)
	}
	if got := h.mailTo("Orphaned client secret:"); len(got) != 0 {
		t.Errorf("an ambiguous match was emailed to %v", got)
	}
}

// TestAmbiguousMatchIsMarkedOnlyWithItsAuditEntry covers a sweep that finds
// an ambiguous match but can't write its audit entry (#319). The attempt is
// marked ambiguous in the same transaction, so it isn't marked either, and
// the next sweep records both. Marked on its own, it was never audited: the
// next sweep found it marked already.
func TestAmbiguousMatchIsMarkedOnlyWithItsAuditEntry(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	orphan := h.plantOrphan(o.contoso, o.hr.ObjectId, o.hr.Id, "Lookout: contoso-hr-portal-client-secret 2026-11-14")
	h.plantLookalike(o.contoso, o.hr.ObjectId, *orphan.DisplayName, 0)
	// Only the owner role may add a trigger.
	if _, err := h.db.Owner.Exec(t.Context(), `
		CREATE FUNCTION fail_ambiguous_audit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.action = 'client_secret.orphan_ambiguous' THEN
				RAISE EXCEPTION 'fake: the audit entry failed';
			END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER fail_ambiguous_audit BEFORE INSERT ON audit_entries
			FOR EACH ROW EXECUTE FUNCTION fail_ambiguous_audit();`); err != nil {
		t.Fatal(err)
	}
	h.ageAttempts(sweepLater)
	// The sweep goes on past what it couldn't record, and says so.
	_ = bindings.Reread(t.Context(), h.syncer, h.rotator, slog.New(slog.DiscardHandler), o.contoso)
	ambiguous := func() (marked, audited int) {
		return h.count(`SELECT count(*) FROM client_secret_attempts WHERE ambiguous_at IS NOT NULL`),
			h.count(`SELECT count(*) FROM audit_entries WHERE action = 'client_secret.orphan_ambiguous'`)
	}
	if marked, audited := ambiguous(); marked != 0 || audited != 0 {
		t.Fatalf("with its audit entry failing: %d attempts marked ambiguous, %d audited; want neither", marked, audited)
	}

	if _, err := h.db.Owner.Exec(t.Context(), `DROP TRIGGER fail_ambiguous_audit ON audit_entries`); err != nil {
		t.Fatal(err)
	}
	h.reread(o.contoso)
	if marked, audited := ambiguous(); marked != 1 || audited != 1 {
		t.Errorf("the next sweep: %d attempts marked ambiguous, %d audited; want 1 of each", marked, audited)
	}
}

// TestRotationStoppedShortOfGraphLeavesNoAttempt covers a rotation that
// fails before it calls Graph, here because Lookout may no longer write to
// the app registration: it records no attempt, so nothing can ever match
// one.
func TestRotationStoppedShortOfGraphLeavesNoAttempt(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	before := h.count(`SELECT count(*) FROM client_secret_attempts`)
	// Asked for before the connection became Read-only.
	h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
	h.exec(`UPDATE entra_tenants SET write_mode = 'read_only' WHERE tenant_id = $1`, o.contoso)
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeFailed || err == nil {
		t.Fatalf("a rotation through a Read-only connection: %s, %v", out, err)
	}
	if n := h.count(`SELECT count(*) FROM client_secret_attempts`); n != before {
		t.Errorf("a rotation that never reached Graph recorded %d attempts", n-before)
	}
}

// TestRotationYieldsToASweepsClaim covers a sweep claiming a rotation's
// attempt between Graph creating the client secret and the rotation
// tracking it: the rotation tracks nothing and never writes the value to
// Key Vault.
func TestRotationYieldsToASweepsClaim(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	b := o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	wrote := false
	h.hooks.afterAddPassword = func(name string) {
		h.exec(`UPDATE client_secret_attempts SET resolved_at = now() WHERE display_name = $1`, name)
	}
	h.hooks.beforeSetSecret = func() { wrote = true }
	defer func() { h.hooks.afterAddPassword, h.hooks.beforeSetSecret = nil, nil }()
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	err := h.rotateAll()[b.Id]
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "orphan sweep took") {
		t.Fatalf("rotation = %v, want a failure saying a sweep claimed its client secret", err)
	}
	if wrote {
		t.Error("the rotation wrote a client secret a sweep had claimed to Key Vault")
	}
	if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets`); n != 0 {
		t.Errorf("%d pending client secrets: a claimed one was tracked", n)
	}
}

// TestSelfRotationYieldsToASweepsClaim covers a sweep claiming a
// self-rotation's attempt between Graph creating the client secret and the
// self-rotation storing it: the self-rotation stores nothing and never
// switches to it.
func TestSelfRotationYieldsToASweepsClaim(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	id := h.entraSelfRotationID(o.contoso)
	claimed := ""
	h.hooks.afterAddPassword = func(name string) {
		claimed = name
		h.exec(`UPDATE client_secret_attempts SET resolved_at = now() WHERE display_name = $1`, name)
	}
	defer func() { h.hooks.afterAddPassword = nil }()
	_, err := h.selfRotate(id, true)
	if claimed == "" {
		t.Fatal("the self-rotation never created a client secret")
	}
	var failure *selfrotation.RotationError
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "orphan sweep took") {
		t.Fatalf("self-rotation = %v, want a failure saying a sweep claimed its client secret", err)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE pending_key_id IS NOT NULL`); n != 0 {
		t.Errorf("%d pending client secrets stored after a sweep claimed it", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'connection.rotated'`); n != 0 {
		t.Errorf("the self-rotation switched to a claimed client secret (%d rotations audited)", n)
	}
}
