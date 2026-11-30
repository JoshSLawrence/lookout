package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
)

// interruptedOrg is a binding that has rotated, then had a rotation die
// before its write, and then rotated again: it tracks two superseded client
// secrets, the one the interrupted rotation left and the one the rotation
// really replaced.
type interruptedOrg struct {
	*waitingOrg
	// left is the client secret the interrupted rotation left, and replaced
	// the one that was current before the rotation that succeeded.
	left, replaced uuid.UUID
}

func newInterruptedOrg(t *testing.T) *interruptedOrg {
	t.Helper()
	o := newWrittenOrg(t)
	replaced := o.binding().CurrentClientSecret.KeyId
	left := o.crashed(crashWaiting)
	o.next(bindings.OutcomeRotated)
	return &interruptedOrg{waitingOrg: o, left: left, replaced: replaced}
}

// TestInterruptedSupersededClientSecret covers the binding's answer: the
// client secret an interrupted rotation left says so (interruptedRotation),
// the one the rotation replaced and the current one don't, to the Team and
// to an Organization member outside it alike, as it says nothing of the
// vault (ADR-0013). Each response is checked against openapi.yaml.
func TestInterruptedSupersededClientSecret(t *testing.T) {
	parallel(t)
	o := newInterruptedOrg(t)
	if !o.supersedes(o.left) || !o.supersedes(o.replaced) {
		t.Fatalf("superseded %v, want %s and %s", keysOf(o.binding().SupersededClientSecrets), o.left, o.replaced)
	}
	for who, br := range map[string]*browser{"an Organization admin": o.avery, "a Team owner": o.blake, "an outsider": o.dana} {
		b := o.h.appRegistration(br, "contoso", o.hr.Id).Bindings[0]
		if m := markedOf(t, b); !slices.Equal(m, []uuid.UUID{o.left}) {
			t.Errorf("%s is told %v was left by an interrupted rotation, want %s", who, m, o.left)
		}
	}
	// In the database too, with nothing else marked.
	if n := o.h.count(`SELECT count(*) FROM binding_client_secrets WHERE interrupted`); n != 1 {
		t.Errorf("%d client secrets marked, want 1", n)
	}
}

// TestInterruptedOnlySuperseded covers the constraint: a current client
// secret is never marked as left by an interrupted rotation, which only a
// superseded one can be.
func TestInterruptedOnlySuperseded(t *testing.T) {
	parallel(t)
	o := newInterruptedOrg(t)
	h := o.h
	_, err := h.pool.Exec(t.Context(), `UPDATE binding_client_secrets SET interrupted = true WHERE role = 'current'`)
	if err == nil || !strings.Contains(err.Error(), "binding_client_secrets_interrupted_superseded") {
		t.Errorf("marking the current client secret: %v", err)
	}
	// Nor can a marked one become current.
	_, err = h.pool.Exec(t.Context(), `UPDATE binding_client_secrets SET role = 'current', superseded_at = NULL WHERE key_id = $1`, o.left)
	if err == nil || !strings.Contains(err.Error(), "binding_client_secrets_interrupted_superseded") {
		t.Errorf("making the marked one current: %v", err)
	}
}

// TestInterruptedSupersededRepairAndRotation covers the writers that
// supersede a current client secret, which never mark it: a repair that
// adopts another, and the rotation after the one that tracked the
// interrupted rotation's, which leaves that one marked.
func TestInterruptedSupersededRepairAndRotation(t *testing.T) {
	parallel(t)
	o := newInterruptedOrg(t)
	h := o.h
	current := o.binding().CurrentClientSecret.KeyId
	o.rotate(bindings.OutcomeRotated)
	if !o.supersedes(current) {
		t.Fatal("the next rotation didn't supersede the current client secret")
	}
	if m := o.marked(); !slices.Equal(m, []uuid.UUID{o.left}) {
		t.Errorf("after another rotation, marked %v, want %s", m, o.left)
	}
	// Broken, and repaired by adopting another: the one it supersedes, if
	// it's still in Entra, isn't marked.
	b := o.binding()
	o.breakBinding(o.hr, b)
	h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: "set-by-hand", Lifetime: 90 * 24 * time.Hour})
	h.sync(o.contoso)
	spare := clientSecretNamed(t, o.detail(o.hr.Id).AppRegistration, "set-by-hand")
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/repair",
		api.RepairRotationBindingRequest{ClientSecretId: spare.Id}), http.StatusOK)
	if m := o.marked(); !slices.Equal(m, []uuid.UUID{o.left}) {
		t.Errorf("after a repair, marked %v, want %s", m, o.left)
	}
}

// TestCleanupOfAnInterruptedRotationsClientSecret covers Clean up of the
// client secret an interrupted rotation left: it's as any superseded one's,
// deleted from Entra and no longer tracked, and the one the rotation
// replaced stays.
func TestCleanupOfAnInterruptedRotationsClientSecret(t *testing.T) {
	parallel(t)
	o := newInterruptedOrg(t)
	h := o.h
	confirm := api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}
	res := h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, o.b.Id, o.left), confirm)
	wantStatus(t, res, http.StatusAccepted)
	for _, s := range decode[api.RotationBinding](t, res).SupersededClientSecrets {
		if s.KeyId == o.left && (!s.CleanupQueued || !s.InterruptedRotation) {
			t.Errorf("queued for cleanup: %+v", s)
		}
	}
	for id, out := range h.cleanAll() {
		if out.err != nil || out.Removed != 1 {
			t.Fatalf("cleanup of %s: %+v, %v", id, out.CleanupResult, out.err)
		}
	}
	if o.exists(o.left) || o.supersedes(o.left) {
		t.Error("the client secret an interrupted rotation left wasn't cleaned up")
	}
	if !o.exists(o.replaced) || !o.supersedes(o.replaced) || len(o.marked()) != 0 {
		t.Errorf("the one the rotation replaced: in Entra %v, superseded %v; marked %v", o.exists(o.replaced), o.supersedes(o.replaced), o.marked())
	}
}

// TestBindingClientSecretInterruptedMigration covers migration 00067: a
// superseded client secret inserted already superseded, as only
// TrackSupersededClientSecret does, is marked as left by an interrupted
// rotation, and one inserted as current and superseded in a later
// transaction isn't, nor is a current one. Down, it's gone; up again, it
// says the same.
func TestBindingClientSecretInterruptedMigration(t *testing.T) {
	parallel(t)
	o := newInterruptedOrg(t)
	h := o.h
	current := o.binding().CurrentClientSecret.KeyId
	want := func(when string, marked ...uuid.UUID) {
		t.Helper()
		if m := o.marked(); !slices.Equal(m, marked) {
			t.Errorf("%s, marked %v, want %v", when, m, marked)
		}
		if n := h.count(`SELECT count(*) FROM binding_client_secrets WHERE interrupted AND binding_id = $1`, o.b.Id); n != len(marked) {
			t.Errorf("%s, %d of the binding's marked in the database, want %d", when, n, len(marked))
		}
	}
	want("as tracked", o.left)
	// Build Pipeline's binding, rotated: what it replaced was current.
	b := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{KeyVaultSecretName: "build-ci"})
	ciReplaced := b.SupersededClientSecrets[0].KeyId
	tracked := h.graph.AddClientSecret(o.contoso, o.build.ObjectId, azure.FakeCredential{DisplayName: "Lookout: interrupted", Lifetime: 90 * 24 * time.Hour})
	later := h.graph.AddClientSecret(o.contoso, o.build.ObjectId, azure.FakeCredential{DisplayName: "Lookout: replaced", Lifetime: 90 * 24 * time.Hour})

	h.migrateTo(66)
	if n := h.count(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'binding_client_secrets' AND column_name = 'interrupted'`); n != 0 {
		t.Error("down to 00066, binding_client_secrets still has interrupted")
	}
	if n := h.count(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'rotation_pending_client_secrets' AND column_name = 'seen_in_vault'`); n != 0 {
		t.Error("down to 00066, rotation_pending_client_secrets still has seen_in_vault")
	}
	// As a worker from before 00067 would leave them: one tracked already
	// superseded, as an interrupted rotation's is, in one statement, and one
	// inserted as current a day before it was superseded.
	h.exec(`INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, superseded_at)
		VALUES ($1, $2, $3, 'superseded', now() + interval '90 days', now())`, b.Id, o.build.Id, tracked.KeyID)
	h.exec(`INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, added_at, superseded_at)
		VALUES ($1, $2, $3, 'superseded', now() + interval '90 days', now() - interval '1 day', now())`, b.Id, o.build.Id, later.KeyID)

	h.migrateToLatest()
	h.sync(o.contoso)
	want("migrated up", o.left)
	ci := func(when string) {
		t.Helper()
		b := o.bindingsOrg.binding(o.build.Id, b.Id)
		m := markedOf(t, b)
		if !slices.Equal(m, []uuid.UUID{tracked.KeyID}) {
			t.Errorf("%s, Build Pipeline's binding marks %v, want %s, not %s or %s", when, m, tracked.KeyID, later.KeyID, ciReplaced)
		}
	}
	ci("migrated up")
	if n := h.count(`SELECT count(*) FROM binding_client_secrets WHERE interrupted AND key_id = ANY ($1)`, []uuid.UUID{current, o.replaced, ciReplaced, later.KeyID}); n != 0 {
		t.Errorf("%d client secrets that were current are marked", n)
	}

	h.migrateTo(66)
	h.migrateToLatest()
	want("down and up again", o.left)
	ci("down and up again")
	if n := h.count(`SELECT count(*) FROM binding_client_secrets WHERE interrupted`); n != 2 {
		t.Errorf("down and up again, %d marked, want 2", n)
	}
}
