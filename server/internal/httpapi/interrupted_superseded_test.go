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

// TestBindingClientSecretInterruptedMigration covers migration 00067. It
// marks no existing client secret as left by an interrupted rotation, not
// even one inserted already superseded, as only TrackSupersededClientSecret
// does: what the checks before it found wasn't kept, so Lookout can't say it
// found no sign one reached Key Vault. A pending one that exists then counts
// as seen in the Key Vault secret, as what an older worker saw isn't known,
// so it's never marked. Down, both columns go; up again, it says the same.
func TestBindingClientSecretInterruptedMigration(t *testing.T) {
	parallel(t)
	o := newInterruptedOrg(t)
	h := o.h
	if m := o.marked(); !slices.Equal(m, []uuid.UUID{o.left}) {
		t.Fatalf("as tracked, marked %v, want %s", m, o.left)
	}
	// Build Pipeline's binding, rotated: what it replaced was current.
	b := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{KeyVaultSecretName: "build-ci"})
	tracked := h.graph.AddClientSecret(o.contoso, o.build.ObjectId, azure.FakeCredential{DisplayName: "Lookout: interrupted", Lifetime: 90 * 24 * time.Hour})
	pending := h.graph.AddClientSecret(o.contoso, o.build.ObjectId, azure.FakeCredential{DisplayName: "Lookout: pending", Lifetime: 90 * 24 * time.Hour})

	h.migrateTo(66)
	if n := h.count(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'binding_client_secrets' AND column_name = 'interrupted'`); n != 0 {
		t.Error("down to 00066, binding_client_secrets still has interrupted")
	}
	if n := h.count(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'rotation_pending_client_secrets' AND column_name = 'seen_in_vault'`); n != 0 {
		t.Error("down to 00066, rotation_pending_client_secrets still has seen_in_vault")
	}
	// As a worker from before 00067 would leave them: one tracked already
	// superseded, as an interrupted rotation's is, in one statement, and one
	// a rotation left pending.
	h.exec(`INSERT INTO binding_client_secrets (binding_id, app_registration_id, key_id, role, end_at, superseded_at)
		VALUES ($1, $2, $3, 'superseded', now() + interval '90 days', now())`, b.Id, o.build.Id, tracked.KeyID)
	h.exec(`INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id, end_at)
		VALUES ($1, $2, $3, now() + interval '90 days')`, b.Id, o.build.Id, pending.KeyID)

	same := func(when string) {
		t.Helper()
		if n := h.count(`SELECT count(*) FROM binding_client_secrets WHERE interrupted`); n != 0 {
			t.Errorf("%s, %d client secrets are marked as left by an interrupted rotation, want none", when, n)
		}
		if m := o.marked(); len(m) != 0 {
			t.Errorf("%s, HR Portal's binding marks %v", when, m)
		}
		if m := markedOf(t, o.bindingsOrg.binding(o.build.Id, b.Id)); len(m) != 0 {
			t.Errorf("%s, Build Pipeline's binding marks %v", when, m)
		}
		if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets WHERE key_id = $1 AND seen_in_vault`, pending.KeyID); n != 1 {
			t.Errorf("%s, the pending client secret from before 00067 doesn't count as seen in the Key Vault secret", when)
		}
	}
	h.migrateToLatest()
	h.sync(o.contoso)
	same("migrated up")
	h.migrateTo(66)
	h.migrateToLatest()
	same("down and up again")
}
