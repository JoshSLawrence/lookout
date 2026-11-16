package httpapi_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/reseal"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// masterKeys are the harness's master key, version 1, rotated to a new
// version 2 alongside it, and then on its own once version 1 is dropped.
func masterKeys(h *harness) (rotated, onlyNew *secretbox.Keyring) {
	h.t.Helper()
	newKey := testMasterKey(h.t)
	var err error
	if rotated, err = secretbox.Parse("2:" + newKey + ",1:" + h.masterKey); err != nil {
		h.t.Fatal(err)
	}
	if onlyNew, err = secretbox.Parse("2:" + newKey); err != nil {
		h.t.Fatal(err)
	}
	return rotated, onlyNew
}

// selfRotatorWithKeys is the worker's self-rotator, with its own master keys.
func (h *harness) selfRotatorWithKeys(keys *secretbox.Keyring) *selfrotation.Rotator {
	h.t.Helper()
	r, err := selfrotation.NewRotator(h.pool, selfrotation.RotatorOptions{
		Keys: keys, Graph: h.graph, Recorder: h.recorder, PublicBaseURL: h.base, Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		h.t.Fatal(err)
	}
	r.VerifyFor, r.VerifyEvery, r.VerifySpacing, r.RemoveWait = h.selfRotator.VerifyFor, h.selfRotator.VerifyEvery, h.selfRotator.VerifySpacing, h.selfRotator.RemoveWait
	return r
}

// interruptEntraSelfRotation leaves the Entra connection's self-rotation
// as a worker under the harness's master key does if it stops mid-rotation:
// a new client secret created in Entra and stored, sealed, as pending, under
// a lease that has expired. It returns the new client secret's value.
func (h *harness) interruptEntraSelfRotation(id, tenantID uuid.UUID) logging.Secret {
	h.t.Helper()
	ctx := h.t.Context()
	_, creds := h.entraConnection(tenantID)
	end := time.Now().AddDate(0, 0, 180).Truncate(time.Second)
	name := "Lookout: self-rotation " + time.Now().Format(time.DateOnly)
	created, err := h.graph.Tenant(creds).AddPassword(ctx, connectionAppID(tenantID), name, end)
	if err != nil {
		h.t.Fatal(err)
	}
	version, ciphertext, err := entra.SealClientSecret(h.keys, tenantID, created.Value)
	if err != nil {
		h.t.Fatal(err)
	}
	h.exec(`UPDATE connection_self_rotations
		SET pending_key_id = $2, pending_end_at = $3, pending_key_version = $4, pending_ciphertext = $5,
		    lease = gen_random_uuid(), started_at = now() - interval '1 day', attempt_name = $6, attempt_end = $3
		WHERE id = $1`, id, created.KeyID, end, version, ciphertext, name)
	return created.Value
}

// wantEntraConnectionOpens checks that the Entra connection's client
// secret is value, sealed under master key version 2, that keys open it,
// and that Entra issues a token for it.
func (h *harness) wantEntraConnectionOpens(tenantID uuid.UUID, keys *secretbox.Keyring, value logging.Secret) {
	h.t.Helper()
	row, err := dbq.New(h.pool).GetEntraConnection(h.t.Context(), tenantID)
	if err != nil {
		h.t.Fatal(err)
	}
	if row.ClientSecretKeyVersion != 2 {
		h.t.Errorf("the Entra connection's client secret is sealed under master key version %d, want 2", row.ClientSecretKeyVersion)
	}
	creds, err := entra.OpenCredentials(keys, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	if err != nil {
		h.t.Fatalf("the Entra connection doesn't open with only the new master key: %v", err)
	}
	if creds.ClientSecret != value {
		h.t.Error("the Entra connection isn't on the client secret its self-rotation created")
	}
	if err := h.graph.Tenant(creds).CheckToken(h.t.Context()); err != nil {
		h.t.Errorf("Entra refuses the Entra connection's client secret: %v", err)
	}
}

// TestMasterKeyRotatedDuringPendingSelfRotation covers retiring a master
// key while a self-rotation is pending: the worker's start-up reseal reseals
// the pending client secrets too, of Entra connections and Mail connections,
// so once the old master key is dropped the rotation still finishes and the
// connection still works.
func TestMasterKeyRotatedDuringPendingSelfRotation(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	ctx := t.Context()
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	rotated, onlyNew := masterKeys(h)

	value := h.interruptEntraSelfRotation(id, contoso)
	mailID := h.mailSelfRotationID(o.orgID)
	mailValue := logging.Secret("pending mail value")
	mailVersion, mailCiphertext, err := mailconn.SealClientSecret(h.keys, o.orgID, mailValue)
	if err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE connection_self_rotations SET pending_key_id = $2, pending_end_at = now() + interval '90 days',
		pending_key_version = $3, pending_ciphertext = $4 WHERE id = $1`, mailID, uuid.New(), mailVersion, mailCiphertext)

	// The worker starts with the new master key alongside the old one.
	log := slog.New(slog.DiscardHandler)
	if err := reseal.Secrets(ctx, h.pool, rotated, log); err != nil {
		t.Fatalf("reseal: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE pending_key_version = 2`); n != 2 {
		t.Fatalf("%d pending client secrets resealed under master key version 2, want 2", n)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND lease IS NOT NULL`, id); n != 1 {
		t.Fatal("resealing changed the pending self-rotation's lease")
	}

	// Then without the old one: the Mail connection's pending client secret
	// opens, and the Entra connection's rotation finishes.
	if got, err := mailconn.OpenClientSecret(onlyNew, o.orgID, 2, h.pendingCiphertext(mailID)); err != nil || got != mailValue {
		t.Fatalf("the Mail connection's pending client secret with only the new master key: %v", err)
	}
	if got, err := h.selfRotatorWithKeys(onlyNew).Check(ctx, id, false); err != nil || got != selfrotation.OutcomeRotated {
		t.Fatalf("the interrupted rotation with only the new master key: %s, %v; want rotated", got, err)
	}
	h.wantEntraConnectionOpens(contoso, onlyNew, value)
}

// TestSelfRotationSwitchResealsUnderCurrentKey covers a pending client
// secret sealed under an older master key than the rotation finishing it
// has, as a worker that hasn't restarted with the new key yet leaves it: the
// connection switches to it sealed under the current key, so dropping the
// old one doesn't lock the connection out.
func TestSelfRotationSwitchResealsUnderCurrentKey(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	rotated, onlyNew := masterKeys(h)

	value := h.interruptEntraSelfRotation(id, contoso)
	if got, err := h.selfRotatorWithKeys(rotated).Check(t.Context(), id, false); err != nil || got != selfrotation.OutcomeRotated {
		t.Fatalf("the interrupted rotation with the rotated master key: %s, %v; want rotated", got, err)
	}
	h.wantEntraConnectionOpens(contoso, onlyNew, value)
}

func (h *harness) pendingCiphertext(id uuid.UUID) []byte {
	h.t.Helper()
	row, err := dbq.New(h.pool).GetSelfRotation(h.t.Context(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return row.PendingCiphertext
}
