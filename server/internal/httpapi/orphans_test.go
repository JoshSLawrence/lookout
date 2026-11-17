package httpapi_test

import (
	"errors"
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
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

const orphanHandlingPath = "/api/v1/orgs/contoso/orphan-handling"

// setOrphanHandling sets the Organization's Orphan handling, as an
// Organization admin.
func (h *harness) setOrphanHandling(admin *browser, handling api.OrphanHandlingHandling) {
	h.t.Helper()
	wantStatus(h.t, h.call(admin, http.MethodPut, orphanHandlingPath, api.OrphanHandling{Handling: handling}), http.StatusOK)
}

// plantOrphan adds a client secret named name to the app registration in
// Entra, as a rotation whose answer was lost would, that started ago, and
// syncs, so the mirror has it too.
func (h *harness) plantOrphan(tenantID, objectID uuid.UUID, name string, ago time.Duration) azure.ClientSecret {
	h.t.Helper()
	s := h.graph.AddClientSecret(tenantID, objectID, azure.FakeCredential{DisplayName: name, Lifetime: 180 * 24 * time.Hour})
	h.graph.SetClientSecretStart(tenantID, objectID, s.KeyID, time.Now().Add(-ago))
	h.sync(tenantID)
	return s
}

// bindLongAgo makes the app registration's Rotation bindings look created
// days ago, so client secrets that started since count as theirs.
func (o *bindingsOrg) bindLongAgo(appID uuid.UUID) {
	o.h.t.Helper()
	o.h.exec(`UPDATE rotation_bindings SET created_at = now() - interval '3 days' WHERE app_registration_id = $1`, appID)
}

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
// handling Delete: an orphaned client secret, Lookout's by name, untracked
// and more than an hour old, is deleted from Entra, audited and listed in
// the next digest, and nobody is emailed. One younger than an hour, one
// Lookout tracks, one named otherwise and one older than the app
// registration's Rotation bindings are left alone.
func TestSweepDeletesOrphans(t *testing.T) {
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	o.bindLongAgo(o.hr.Id)
	name := "Lookout: contoso-hr-portal-client-secret 2026-11-14"
	orphan := h.plantOrphan(o.contoso, o.hr.ObjectId, name, 2*time.Hour)
	young := h.plantOrphan(o.contoso, o.hr.ObjectId, name, 30*time.Minute)
	manual := h.plantOrphan(o.contoso, o.hr.ObjectId, "hr-portal-manual", 2*time.Hour)
	// Older than any Rotation binding on it, such as one a binding released
	// long ago wrote to its Key Vault secret.
	before := h.plantOrphan(o.contoso, o.hr.ObjectId, name, 4*24*time.Hour)
	// The binding's own current client secret is Lookout's by name; make it
	// old enough to count, if Lookout didn't track it.
	current := sc.binding.CurrentClientSecret.KeyId
	h.graph.SetClientSecretStart(o.contoso, o.hr.ObjectId, current, time.Now().Add(-2*time.Hour))
	h.sync(o.contoso)
	h.deliverAll()
	sent := len(h.mail.Sent())

	h.reread(o.contoso)
	keys := o.inEntra(o.hr.ObjectId)
	if slices.Contains(keys, orphan.KeyID) {
		t.Fatal("the orphaned client secret is still in Entra")
	}
	for what, k := range map[string]uuid.UUID{"younger than an hour": young.KeyID, "named otherwise": manual.KeyID,
		"older than the binding": before.KeyID, "tracked as current": current} {
		if !slices.Contains(keys, k) {
			t.Errorf("the sweep deleted a client secret %s", what)
		}
	}
	if o.mirrored(o.hr.Id, orphan.KeyID) {
		t.Error("the mirror still has the deleted orphaned client secret")
	}
	if n := h.orphanAudits("client_secret.orphan_deleted", orphan.KeyID); n != 1 {
		t.Errorf("%d deletions audited, want 1", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action LIKE 'client_secret.orphan_%'`); n != 1 {
		t.Errorf("%d orphan audit entries, want only the deletion", n)
	}
	// Recorded for digests, with no delivery: nobody hears now.
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = 'orphan_deleted'`); n != 1 {
		t.Errorf("%d orphan_deleted events, want 1", n)
	}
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
	h.reread(o.contoso)
	if h.graph.PasswordsRemoved(o.contoso) != removed {
		t.Error("a second sweep deleted something more")
	}

	// Once the young one is older than an hour, it's orphaned too.
	h.graph.SetClientSecretStart(o.contoso, o.hr.ObjectId, young.KeyID, time.Now().Add(-61*time.Minute))
	h.reread(o.contoso)
	if slices.Contains(o.inEntra(o.hr.ObjectId), young.KeyID) {
		t.Error("an orphaned client secret just over an hour old wasn't deleted")
	}

	// The next Team digest lists each deletion.
	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("sent %d digests, want Payments'", n)
	}
	d := h.digestData(notify.KindTeamDigest)[0]
	if got := countsOf(d.Since)["Orphaned client secrets deleted"]; got != 2 {
		t.Errorf("the digest counts %d orphaned client secrets deleted, want 2: %+v", got, d.Since)
	}
	if !slices.Contains(itemsOf(d.Since), "Orphan deleted: Contoso HR Portal") {
		t.Errorf("since the last digest: %v", itemsOf(d.Since))
	}
}

// TestSweepReportsOrphans covers a cleanup run's sweep under Orphan
// handling Report only: the orphaned client secret stays in Entra, shows as
// orphaned, the master list finds it, its app registration's Recipients
// are emailed once however often it's found, and the next digest lists it.
// Switching to Delete deletes it on the next cleanup run.
func TestSweepReportsOrphans(t *testing.T) {
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	o.bindLongAgo(o.hr.Id)
	h.exec(`UPDATE rotation_bindings SET extra_recipients = '{oncall@contoso.example}' WHERE app_registration_id = $1`, o.hr.Id)
	h.setOrphanHandling(o.avery, api.ReportOnly)
	orphan := h.plantOrphan(o.contoso, o.hr.ObjectId, "Lookout: contoso-hr-portal-client-secret 2026-11-14", 2*time.Hour)
	const subject = "Orphaned client secret: Contoso HR Portal"

	for range 2 {
		h.reread(o.contoso)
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
	h.reread(o.contoso)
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
	if !slices.Contains(itemsOf(d.Since), "Orphaned client secret: Contoso HR Portal") || countsOf(d.Since)["Orphaned client secrets found"] != 1 {
		t.Errorf("since the last digest: %v, %v", itemsOf(d.Since), countsOf(d.Since))
	}

	// Switching to Delete deletes it on the next cleanup run, telling no one.
	h.deliverAll()
	sent := len(h.mail.Sent())
	h.setOrphanHandling(o.avery, api.Delete)
	h.reread(o.contoso)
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
	o := newBindingsOrg(t)
	h := o.h
	o.rotatedBinding(o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	o.bindLongAgo(o.hr.Id)
	orphan := h.plantOrphan(o.contoso, o.hr.ObjectId, "Lookout: contoso-hr-portal-client-secret 2026-11-14", 2*time.Hour)
	h.graph.SetWriteMode(o.contoso, azure.WriteModeReadOnly)
	h.exec(`UPDATE entra_tenants SET write_mode = 'read_only' WHERE tenant_id = $1`, o.contoso)

	h.reread(o.contoso)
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
		h.reread(o.contoso)
	}
	if got := h.mailTo(subject); !slices.Equal(got, []string{"blake@contoso.example"}) {
		t.Errorf("once Report only, it was emailed to %v", got)
	}
}

// TestRotationOrphansHonourHandling covers a rotation whose addPassword
// answer is lost, so Graph created a client secret Lookout never received
// the value of. Under Report only it stays in Entra and is reported once,
// rather than tracked or removed; under Delete it's removed, audited and
// listed for digests, as before.
func TestRotationOrphansHonourHandling(t *testing.T) {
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
// registration, which has no Rotation binding: it waits until the
// connection's self-rotation knows which client secret is the stored one,
// then reports an orphaned one to Organization admins under Report only,
// and deletes it under Delete, leaving the stored one.
func TestSweepConnectionApps(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	conn := connectionAppID(contoso)
	tenants, err := dbq.New(h.pool).ListEntraTenantsToReread(t.Context())
	if err != nil || !slices.Contains(tenants, contoso) || !slices.Contains(tenants, o.fabr) {
		t.Fatalf("cleanup runs re-read %v (%v), want every Entra tenant with a connection's app registration", tenants, err)
	}
	stored := clientSecretKeyIDs(h.fakeApp(contoso, conn))
	h.setOrphanHandling(o.avery, api.ReportOnly)
	orphan := h.plantOrphan(contoso, conn, "Lookout: self-rotation 2026-11-14", 2*time.Hour)
	const subject = "Orphaned client secret: " + azure.FakeConnectionAppName

	// Until self-rotation has matched the stored client secret, the sweep
	// can't tell it from an orphan.
	h.reread(contoso)
	if got := h.mailTo(subject); len(got) != 0 {
		t.Fatalf("swept a connection's app registration before its self-rotation knew the stored client secret: %v", got)
	}
	h.mustSelfRotate(h.entraSelfRotationID(contoso), false, selfrotation.OutcomeChecked)
	for range 2 {
		h.reread(contoso)
	}
	if got := h.mailTo(subject); !slices.Equal(got, []string{"avery@contoso.example"}) {
		t.Fatalf("the connection's orphaned client secret was emailed to %v, want the Organization admin once", got)
	}

	h.setOrphanHandling(o.avery, api.Delete)
	h.reread(contoso)
	got := clientSecretKeyIDs(h.fakeApp(contoso, conn))
	if slices.Contains(got, orphan.KeyID) || !slices.Equal(got, stored) {
		t.Fatalf("after sweeping under Delete: %v, want only the stored %v", got, stored)
	}
	if n := h.orphanAudits("client_secret.orphan_deleted", orphan.KeyID); n != 1 {
		t.Errorf("%d deletions audited", n)
	}
	// The connection still works.
	h.sync(contoso)
}
