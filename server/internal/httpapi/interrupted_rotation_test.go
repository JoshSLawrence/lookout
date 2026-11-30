package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
)

// crashAt is when a worker dies in a rotation.
type crashAt string

const (
	// The client secret is in Entra, and Lookout hasn't recorded it.
	crashCreated crashAt = "once Graph created its client secret"
	crashWaiting crashAt = "during the propagation wait"
	// The last moment before the value is in Key Vault, and the first after.
	crashWriting crashAt = "as it wrote to Key Vault"
	crashWritten crashAt = "once it had written to Key Vault"
)

// crashedFor is how long ago the worker died, once the next rotation runs.
const crashedFor = 2 * time.Hour

// newWrittenOrg is a waitingOrg whose binding has rotated, and written to its
// Key Vault secret.
func newWrittenOrg(t *testing.T) *waitingOrg {
	t.Helper()
	o := newWaitingOrg(t)
	o.rotate(bindings.OutcomeRotated)
	o.waits = nil
	return o
}

// crash runs a rotation whose worker dies, and returns the client secret it
// created. Its lease is still held, as time hasn't passed (later).
func (o *waitingOrg) crash(at crashAt) uuid.UUID {
	h := o.h
	h.t.Helper()
	type died struct{}
	die := func() { panic(died{}) }
	switch at {
	case crashCreated:
		h.hooks.afterAddPassword = func(string) { die() }
	case crashWaiting:
		o.during = func(func() bool) bool { die(); return false }
	case crashWriting:
		h.hooks.beforeSetSecret = die
	case crashWritten:
		h.hooks.afterSetSecret = func() error { die(); return nil }
	}
	before := o.bindingsOrg.inEntra(o.hr.ObjectId)
	func() {
		defer func() {
			if r := recover(); r != any(died{}) {
				h.t.Fatalf("the rotation didn't die %s: %v", at, r)
			}
		}()
		out, err := h.rotator.Rotate(h.t.Context(), o.b.Id)
		h.t.Logf("rotation: %s, %v", out, err)
	}()
	h.hooks.afterAddPassword, h.hooks.beforeSetSecret, h.hooks.afterSetSecret, o.during = nil, nil, nil, nil
	var created []uuid.UUID
	for _, k := range o.bindingsOrg.inEntra(o.hr.ObjectId) {
		if !slices.Contains(before, k) {
			created = append(created, k)
		}
	}
	if len(created) != 1 {
		h.t.Fatalf("the rotation that died created %d client secrets", len(created))
	}
	return created[0]
}

// crashAfterWriteNow is crash, once it has written, after Avery asked for that
// during its wait.
func (o *waitingOrg) crashAfterWriteNow() uuid.UUID {
	o.h.t.Helper()
	o.during = func(poll func() bool) bool {
		wantStatus(o.h.t, o.writeNow(o.avery), http.StatusAccepted)
		return poll()
	}
	key := o.crash(crashWritten)
	if o.asked() == 0 {
		o.h.t.Fatal("nobody asked")
	}
	return key
}

// later makes everything a rotation goes by d older, as time passing would.
func (o *waitingOrg) later(d time.Duration) {
	o.h.t.Helper()
	o.h.exec(`UPDATE rotation_bindings SET rotation_started_at = rotation_started_at - make_interval(secs => $1),
		rotation_created_at = rotation_created_at - make_interval(secs => $1), rotation_writes_at = rotation_writes_at - make_interval(secs => $1),
		rotation_requested_at = rotation_requested_at - make_interval(secs => $1), rotation_write_now_at = rotation_write_now_at - make_interval(secs => $1),
		rotation_write_now_used_at = rotation_write_now_used_at - make_interval(secs => $1),
		vault_verified_at = vault_verified_at - make_interval(secs => $1), last_rotated_at = last_rotated_at - make_interval(secs => $1),
		last_attempt_at = last_attempt_at - make_interval(secs => $1), broken_at = broken_at - make_interval(secs => $1)`, d.Seconds())
	o.h.exec(`UPDATE rotation_pending_client_secrets SET created_at = created_at - make_interval(secs => $1),
		lease_started_at = lease_started_at - make_interval(secs => $1)`, d.Seconds())
	o.h.ageAttempts(d)
}

// crashed requests a rotation, which dies, and lets its lease expire.
func (o *waitingOrg) crashed(at crashAt) uuid.UUID {
	o.h.t.Helper()
	o.requestRotation()
	key := o.crash(at)
	o.later(crashedFor)
	return key
}

// next runs the next rotation's job, without asking for a rotation.
func (o *waitingOrg) next(want bindings.Outcome) {
	o.h.t.Helper()
	if out, err := o.h.rotator.Rotate(o.h.t.Context(), o.b.Id); out != want || err != nil {
		o.h.t.Fatalf("rotation: %s, %v; want %s", out, err, want)
	}
}

// nextFails runs the next rotation's job, which fails, and returns why.
func (o *waitingOrg) nextFails() error {
	o.h.t.Helper()
	out, err := o.h.rotator.Rotate(o.h.t.Context(), o.b.Id)
	if out != bindings.OutcomeFailed || err == nil {
		o.h.t.Fatalf("rotation: %s, %v; want it to fail", out, err)
	}
	return err
}

func (o *waitingOrg) pending() int {
	o.h.t.Helper()
	return o.h.count(`SELECT count(*) FROM rotation_pending_client_secrets`)
}

func (o *waitingOrg) added() int { return o.h.graph.PasswordsAdded(o.contoso) }

// supersedes reports whether key is one of the binding's superseded client
// secrets.
func (o *waitingOrg) supersedes(key uuid.UUID) bool {
	o.h.t.Helper()
	return slices.Contains(keysOf(o.binding().SupersededClientSecrets), key)
}

// marked are the binding's superseded client secrets that its answer says an
// interrupted rotation left (interruptedRotation), by key ID. Its current one
// never is.
func (o *waitingOrg) marked() []uuid.UUID {
	o.h.t.Helper()
	return markedOf(o.h.t, o.binding())
}

func markedOf(t *testing.T, b api.RotationBinding) []uuid.UUID {
	t.Helper()
	if c := b.CurrentClientSecret; c != nil && c.InterruptedRotation {
		t.Errorf("its current client secret %s is marked as left by an interrupted rotation", c.KeyId)
	}
	out := []uuid.UUID{}
	for _, s := range b.SupersededClientSecrets {
		if s.InterruptedRotation {
			out = append(out, s.KeyId)
		}
	}
	return out
}

func (o *waitingOrg) exists(key uuid.UUID) bool {
	o.h.t.Helper()
	return slices.Contains(o.bindingsOrg.inEntra(o.hr.ObjectId), key)
}

// recorded reports whether key was ever recorded as the binding's current
// client secret.
func (o *waitingOrg) recorded(key uuid.UUID) bool {
	o.h.t.Helper()
	return o.h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND details->>'newKeyId' = $2`, string(audit.BindingRotated), key.String()) > 0
}

// seed adds a version of the binding's Key Vault secret that Lookout's tags
// may be on, as something other than this deployment would.
func (o *waitingOrg) seed(tags map[string]string) {
	o.h.t.Helper()
	tags = mapsWith(tags, azure.TagAppID, o.hr.AppId.String())
	o.h.keyVault.SeedSecret(vaultURI(o.h.t, testVault), o.b.KeyVaultSecretName, tags)
}

func mapsWith(m map[string]string, k, v string) map[string]string {
	out := map[string]string{k: v}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// secretValues counts the values Key Vault was ever given.
func (o *waitingOrg) secretValues() int { return len(o.h.keyVault.AllValues()) }

// TestInterruptedRotationWroteItsClientSecret covers a worker that dies once
// it has written its client secret to Key Vault: the next rotation finds, by
// the Key Vault secret's tags, that it's the one written, and records it as a
// rotation that succeeds does, with no new client secret.
func TestInterruptedRotationWroteItsClientSecret(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	old := o.binding().CurrentClientSecret.KeyId
	// A rotation asked for, as by a person who wants it written at once.
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", api.ForceRotationRequest{WriteNow: new(true)}), http.StatusAccepted)
	key := o.crash(crashWritten)
	h.exec(`UPDATE rotation_bindings SET consecutive_failures = 2, last_error = 'before', failing_since = now()`)
	// Nothing changes until its lease expires.
	o.next(bindings.OutcomeSkipped)
	o.later(crashedFor)
	var createdAt time.Time
	if err := h.pool.QueryRow(t.Context(), `SELECT created_at FROM rotation_pending_client_secrets`).Scan(&createdAt); err != nil {
		t.Fatal(err)
	}
	added, versions, values, calls := o.added(), o.versions(), o.secretValues(), len(h.keyVault.Calls())
	audits := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, string(audit.BindingRotated))
	mails := len(h.mailTo("Contoso HR Portal"))
	events := h.count(`SELECT count(*) FROM notification_events WHERE kind = 'rotated'`)

	o.next(bindings.OutcomeRotated)
	if o.added() != added || h.graph.PasswordsRemoved(o.contoso) != 0 || o.versions() != versions || o.secretValues() != values {
		t.Errorf("%d client secrets created, %d removed, %d versions written", o.added()-added, h.graph.PasswordsRemoved(o.contoso), o.versions()-versions)
	}
	if got := h.keyVault.Calls()[calls:]; len(got) != 1 || got[0].Write {
		t.Errorf("Key Vault calls = %+v, want the tag check alone", got)
	}
	b := o.binding()
	if b.CurrentClientSecret == nil || b.CurrentClientSecret.KeyId != key || !o.supersedes(old) || o.supersedes(key) || o.leftover() != 0 {
		t.Errorf("current %+v, superseded %v, left over %d; want %s current and %s superseded", b.CurrentClientSecret, keysOf(b.SupersededClientSecrets), o.leftover(), key, old)
	}
	// Recorded as current, it was never left by an interrupted rotation, and
	// what it replaced was current.
	if m := markedOf(t, b); len(m) != 0 {
		t.Errorf("marked as left by an interrupted rotation: %v", m)
	}
	if b.State != api.Active || b.RotationQueued || b.ConsecutiveFailures != 0 || b.LastError != nil || b.LastRotatedAt == nil || !b.LastRotatedAt.Equal(createdAt) {
		t.Errorf("binding = %+v, want it active, and rotated when its client secret was created, %s", b, createdAt)
	}
	for _, s := range h.graph.Applications(o.contoso) {
		for _, c := range s.ClientSecrets {
			if c.KeyID == key && (b.CurrentClientSecret.EndAt == nil || !b.CurrentClientSecret.EndAt.Equal(*c.End)) {
				t.Errorf("it expires at %v, and in Entra at %s", b.CurrentClientSecret.EndAt, c.End)
			}
		}
	}
	if !o.mirrored(o.hr.Id, key) {
		t.Error("the mirror doesn't have it")
	}
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE vault_verified_at = $1`, createdAt); n != 1 {
		t.Error("the vault isn't verified as of the write")
	}
	if d := o.rotated(); d["newKeyId"] != key.String() || d["supersededKeyId"] != old.String() || d["forced"] != true || d["interrupted"] != true || d["waited"] != nil {
		t.Errorf("Rotated says %v", d)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, string(audit.BindingRotated)) - audits; n != 1 {
		t.Errorf("%d Rotated entries", n)
	}
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = 'rotated'`) - events; n != 1 {
		t.Errorf("%d Rotated events", n)
	}
	if len(h.mailTo("Contoso HR Portal")) <= mails {
		t.Error("nobody was emailed")
	}
	// Nothing is due.
	o.next(bindings.OutcomeSkipped)
	// The next rotation is as any other: without reading the app registration.
	h.hooks.beforeApplication = func() { t.Error("a rotation with nothing pending read the app registration") }
	checks := h.keyVault.Checks()
	o.rotate(bindings.OutcomeRotated)
	h.hooks.beforeApplication = nil
	if o.added() != added+1 || h.keyVault.Checks() != checks+2 || !o.supersedes(key) {
		t.Errorf("the next rotation created %d client secrets, with %d tag checks", o.added()-added, h.keyVault.Checks()-checks)
	}
	// Superseded in its turn, it's as any it replaced.
	if m := o.marked(); len(m) != 0 {
		t.Errorf("once superseded, marked as left by an interrupted rotation: %v", m)
	}
}

// TestInterruptedFirstRotation covers a worker that dies once it has written a
// binding's first client secret to Key Vault, where there's no earlier write
// to go by.
func TestInterruptedFirstRotation(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	key := o.crashed(crashWritten)
	added := o.added()
	o.next(bindings.OutcomeRotated)
	if b := o.binding(); o.added() != added || b.CurrentClientSecret.KeyId != key || b.Warning != nil || o.leftover() != 0 {
		t.Errorf("binding = %+v, left over %d", b, o.leftover())
	}
	// It has written to this Key Vault secret: an untagged version isn't its own.
	o.h.keyVault.SeedSecret(vaultURI(t, testVault), o.b.KeyVaultSecretName, nil)
	o.requestRotation()
	if err := o.nextFails(); !errors.Is(err, bindings.ErrVaultSecretUntagged) {
		t.Errorf("over an untagged version: %v", err)
	}
}

// TestInterruptedRotationNotInKeyVault covers an interrupted rotation's client
// secret that the Key Vault secret's latest version doesn't have, or that isn't
// surely in use there: the next rotation creates another and supersedes it, and
// it stays valid until it expires, as a late write of it can't be ruled out.
func TestInterruptedRotationNotInKeyVault(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what   string
		at     crashAt
		change func(o *waitingOrg)
		// sign is whether Lookout has a sign it reached a Key Vault secret,
		// so it isn't marked as left by an interrupted rotation: the rotation
		// that created it sent it to Key Vault, or was about to (crashWriting,
		// crashWritten), though something wrote over it since; the next
		// rotation's tag check finds it, though it doesn't record it; or the
		// binding moved since the rotation that created it began, which wrote,
		// if at all, where no check looks.
		sign bool
	}{
		{"Lookout never recorded it", crashCreated, nil, false},
		{"never written", crashWaiting, nil, false},
		// Recorded as sent to Key Vault just before the write it died at.
		{"never written, at the last moment", crashWriting, nil, true},
		{"a person wrote a version over it since", crashWritten, func(o *waitingOrg) { o.seed(nil) }, true},
		{"another deployment wrote a version over it since", crashWritten, func(o *waitingOrg) {
			o.seed(map[string]string{azure.TagKeyID: uuid.NewString()})
		}, true},
		{"the tag is missing", crashWaiting, func(o *waitingOrg) { o.seed(nil) }, false},
		{"the tag is empty", crashWaiting, func(o *waitingOrg) { o.seed(map[string]string{azure.TagKeyID: " "}) }, false},
		{"the tag isn't a key ID", crashWaiting, func(o *waitingOrg) { o.seed(map[string]string{azure.TagKeyID: "contoso"}) }, false},
		{"the tag is the nil key ID", crashWaiting, func(o *waitingOrg) { o.seed(map[string]string{azure.TagKeyID: uuid.Nil.String()}) }, false},
		{"the Key Vault secret was purged", crashWritten, func(o *waitingOrg) {
			v := vaultURI(o.h.t, testVault)
			o.h.keyVault.SoftDeleteSecret(v, o.b.KeyVaultSecretName)
			o.h.keyVault.PurgeSecret(v, o.b.KeyVaultSecretName)
		}, true},
		{"its version is disabled", crashWritten, func(o *waitingOrg) {
			o.h.keyVault.SetLatestDisabled(vaultURI(o.h.t, testVault), o.b.KeyVaultSecretName, true)
		}, true},
		{"it's so recent that it may be being removed", crashWritten, func(o *waitingOrg) {
			o.h.exec(`UPDATE rotation_pending_client_secrets SET created_at = now() - make_interval(secs => $1)`,
				(bindings.RotateTimeout(propagationWait) + time.Minute).Seconds())
		}, true},
		{"its binding moved, with its client secret written to the old one", crashWritten, func(o *waitingOrg) { o.move() }, true},
		{"its binding moved, to one that a copy of it is in", crashWritten, func(o *waitingOrg) {
			var key string
			if err := o.h.pool.QueryRow(o.h.t.Context(), `SELECT key_id::text FROM rotation_pending_client_secrets`).Scan(&key); err != nil {
				o.h.t.Fatal(err)
			}
			o.move()
			o.h.keyVault.SeedSecret(vaultURI(o.h.t, testVault), movedName, map[string]string{azure.TagAppID: o.hr.AppId.String(), azure.TagKeyID: key})
		}, true},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			old := o.binding().CurrentClientSecret.KeyId
			key := o.crashed(tc.at)
			if tc.change != nil {
				tc.change(o)
			}
			added := o.added()
			o.next(bindings.OutcomeRotated)
			if o.added() != added+1 || !o.supersedes(key) || !o.supersedes(old) || o.leftover() != 0 {
				t.Errorf("%d created, superseded %v, left over %d; want %s superseded", o.added()-added, keysOf(o.binding().SupersededClientSecrets), o.leftover(), key)
			}
			if o.recorded(key) {
				t.Error("it was recorded as current first")
			}
			// Marked as left by an interrupted rotation, unless Lookout has a
			// sign it reached Key Vault; what the rotation replaced never is.
			want := []uuid.UUID{key}
			if tc.sign {
				want = []uuid.UUID{}
			}
			if m := o.marked(); !slices.Equal(m, want) {
				t.Errorf("marked as left by an interrupted rotation: %v, want %v (old %s)", m, want, old)
			}
			o.h.rereadLater(o.contoso, sweepLater)
			if !o.exists(key) || o.h.count(`SELECT count(*) FROM orphaned_client_secrets`) != 0 {
				t.Error("it was handled as orphaned")
			}
		})
	}
}

// TestInterruptedRotationFoundByItsName covers the client secret of a rotation
// that died before Lookout recorded it, which the next rotation finds by its
// name and records as pending: its lease_started_at is NULL, as the lease it
// was created under is the one that died, not the one that found it. Its value
// went nowhere.
func TestInterruptedRotationFoundByItsName(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	key := o.crashed(crashCreated)
	if o.pending() != 0 {
		t.Fatal("the rotation that died recorded its client secret")
	}
	h.hooks.afterCheck = func() {
		h.hooks.afterCheck = nil
		if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets WHERE key_id = $1 AND lease_started_at IS NULL`, key); n != 1 {
			t.Errorf("%d pending client secrets that the rotation that found it recorded without a lease start", n)
		}
	}
	o.next(bindings.OutcomeRotated)
	if h.hooks.afterCheck != nil {
		t.Fatal("the rotation didn't check the Key Vault secret")
	}
	if !o.supersedes(key) || o.recorded(key) || o.leftover() != 0 {
		t.Errorf("superseded %v, recorded %v, left over %d", o.supersedes(key), o.recorded(key), o.leftover())
	}
	if m := o.marked(); !slices.Equal(m, []uuid.UUID{key}) {
		t.Errorf("marked as left by an interrupted rotation: %v, want %s", m, key)
	}
}

// TestInterruptedRotationEnabledVersion covers a disabled version under the
// enabled one that an interrupted rotation wrote, and one that's enabled again
// before the next rotation: it's recorded.
func TestInterruptedRotationEnabledVersion(t *testing.T) {
	t.Parallel()
	for what, change := range map[string]func(o *waitingOrg){
		"over a disabled one": func(o *waitingOrg) {
			o.h.keyVault.SetLatestDisabled(vaultURI(o.h.t, testVault), o.b.KeyVaultSecretName, true)
		},
		"enabled again": nil,
	} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			if change != nil {
				change(o)
			}
			key := o.crashed(crashWritten)
			if change == nil {
				for _, disabled := range []bool{true, false} {
					o.h.keyVault.SetLatestDisabled(vaultURI(t, testVault), o.b.KeyVaultSecretName, disabled)
				}
			}
			added := o.added()
			o.next(bindings.OutcomeRotated)
			if o.added() != added || o.binding().CurrentClientSecret.KeyId != key {
				t.Errorf("binding %+v, %d created", o.binding(), o.added()-added)
			}
		})
	}
}

// move moves the binding to another Key Vault secret, as a Team owner does.
func (o *waitingOrg) move() {
	o.h.t.Helper()
	wantStatus(o.h.t, o.h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, o.b.Id),
		api.UpdateRotationBindingRequest{VaultUri: new(testVault), KeyVaultSecretName: movedName}), http.StatusOK)
	o.h.exec(`UPDATE rotation_bindings SET rotation_started_at = now() - make_interval(secs => $1) WHERE rotation_started_at IS NOT NULL`, crashedFor.Seconds())
}

// TestInterruptedRotationVaultUnreadable covers a vault that doesn't answer,
// or refuses, the next rotation's read of its tags: it fails, creates nothing,
// and the interrupted one's client secret stays as it is, until the vault
// says.
func TestInterruptedRotationVaultUnreadable(t *testing.T) {
	t.Parallel()
	for _, problem := range []azure.KeyVaultProblem{azure.KeyVaultUnreachable, azure.KeyVaultForbidden, azure.KeyVaultFirewall, azure.KeyVaultTooManyVersions, azure.KeyVaultFailed} {
		t.Run(string(problem), func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			key := o.crashed(crashWritten)
			old, added := o.binding().CurrentClientSecret.KeyId, o.added()
			h.keyVault.FailVault(vaultURI(t, testVault).Name, problem)
			_ = o.nextFails()
			if o.added() != added || o.pending() != 1 || o.binding().CurrentClientSecret.KeyId != old || !o.exists(key) {
				t.Errorf("%d created, %d pending", o.added()-added, o.pending())
			}
			h.keyVault.FailVault(vaultURI(t, testVault).Name, "")
			o.next(bindings.OutcomeRotated)
			if o.added() != added || o.binding().CurrentClientSecret.KeyId != key {
				t.Error("once the vault answered, it wasn't recorded")
			}
		})
	}
	// Tagged as another app registration's, or untagged, the rotation is
	// refused as ever.
	for what, tags := range map[string]map[string]string{"another app registration's": {azure.TagAppID: uuid.NewString()}, "untagged": nil} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			key := o.crashed(crashWaiting)
			added := o.added()
			o.h.keyVault.SeedSecret(vaultURI(t, testVault), o.b.KeyVaultSecretName, tags)
			_ = o.nextFails()
			if o.added() != added || o.pending() != 1 || !o.exists(key) {
				t.Errorf("%d created, %d pending", o.added()-added, o.pending())
			}
		})
	}
	// Soft-deleted, it has no version to read, and refuses the write.
	t.Run("soft-deleted", func(t *testing.T) {
		parallel(t)
		o := newWrittenOrg(t)
		key := o.crashed(crashWritten)
		o.h.keyVault.SoftDeleteSecret(vaultURI(t, testVault), o.b.KeyVaultSecretName)
		_ = o.nextFails()
		if o.pending() != 1 || !o.exists(key) {
			t.Error("a client secret in a deleted Key Vault secret, which can be recovered, was given up")
		}
	})
}

// TestInterruptedRotationEntraUnreadable covers Graph not answering when the
// next rotation reads the client secret the vault has: it fails, rather than
// create another, and the one after records it.
func TestInterruptedRotationEntraUnreadable(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	key := o.crashed(crashWritten)
	added := o.added()
	h.graph.FailApplicationReads(o.contoso, o.hr.ObjectId, true)
	err := o.nextFails()
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "interrupted after it wrote its client secret") ||
		!strings.Contains(failure.Message, "record that client secret as current. "+azure.ProblemUnreachable.Advice()) {
		t.Errorf("rotation = %v", err)
	}
	if o.added() != added || o.pending() != 1 {
		t.Errorf("%d created, %d pending", o.added()-added, o.pending())
	}
	h.graph.FailApplicationReads(o.contoso, o.hr.ObjectId, false)
	o.next(bindings.OutcomeRotated)
	if o.added() != added || o.binding().CurrentClientSecret.KeyId != key || o.leftover() != 0 {
		t.Error("the next one didn't record it")
	}
}

// TestInterruptedRotationDeadClientSecret covers an interrupted rotation's
// client secret that the vault has, and that no longer works: it's never
// recorded as current, and another replaces it.
func TestInterruptedRotationDeadClientSecret(t *testing.T) {
	t.Parallel()
	for what, change := range map[string]func(o *waitingOrg, key uuid.UUID){
		"gone from Entra": func(o *waitingOrg, key uuid.UUID) {
			o.h.graph.RemoveClientSecretUnreported(o.contoso, o.hr.ObjectId, key)
		},
		"expired": func(o *waitingOrg, _ uuid.UUID) {
			o.h.rotator.Now = func() time.Time { return time.Now().AddDate(2, 0, 1) }
		},
	} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			key := o.crashed(crashWritten)
			change(o, key)
			added := o.added()
			o.next(bindings.OutcomeRotated)
			if o.added() != added+1 || o.binding().CurrentClientSecret.KeyId == key || o.leftover() != 0 {
				t.Errorf("%d created, current %s, left over %d", o.added()-added, o.binding().CurrentClientSecret.KeyId, o.leftover())
			}
			if o.recorded(key) {
				t.Error("it was recorded as current first")
			}
			// The tag check found it in the Key Vault secret, so it isn't
			// marked as left with no sign of reaching it.
			if m := o.marked(); len(m) != 0 {
				t.Errorf("marked as left by an interrupted rotation: %v", m)
			}
		})
	}
}

// TestInterruptedRotationForcedSince covers a rotation that someone asked for
// after the interrupted one created its client secret, which is then not what
// they asked for: it's recorded, and the rotation goes on to another, as they
// asked for it.
func TestInterruptedRotationForcedSince(t *testing.T) {
	t.Parallel()
	for _, writeNow := range []bool{false, true} {
		t.Run(map[bool]string{false: "waiting", true: "writing at once"}[writeNow], func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			old := o.binding().CurrentClientSecret.KeyId
			key := o.crashed(crashWritten)
			wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", api.ForceRotationRequest{WriteNow: &writeNow}), http.StatusAccepted)
			added, audits := o.added(), h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, string(audit.BindingRotated))
			o.waits = nil
			o.next(bindings.OutcomeRotated)
			b := o.binding()
			if o.added() != added+1 || b.CurrentClientSecret.KeyId == key || !o.supersedes(key) || !o.supersedes(old) || b.RotationQueued || o.leftover() != 0 {
				t.Errorf("%d created, binding %+v", o.added()-added, b)
			}
			if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, string(audit.BindingRotated)) - audits; n != 2 {
				t.Errorf("%d Rotated entries, want the interrupted one's and its own", n)
			}
			if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND details->>'interrupted' = 'true' AND details->>'newKeyId' = $2`,
				string(audit.BindingRotated), key.String()); n != 1 {
				t.Errorf("%d Rotated entries of the interrupted one", n)
			}
			// Forced with Write now after the interrupted one died, it's for
			// the rotation forced, which doesn't wait: whoever forces with
			// Write now wants it now.
			waits, by := 1, any(nil)
			if writeNow {
				waits, by = 0, o.blake.accountID.String()
			}
			if d := o.rotated(); d["forced"] != true || d["interrupted"] != nil || d["writeNowBy"] != by || len(o.waits) != waits {
				t.Errorf("Rotated says %v after waits of %v", d, o.waits)
			}
		})
	}
	// One that the scheduler, and nobody, started isn't forced, whoever has
	// asked since.
	t.Run("scheduled", func(t *testing.T) {
		parallel(t)
		o := newWrittenOrg(t)
		o.h.exec(`UPDATE binding_client_secrets SET end_at = now() + interval '1 day' WHERE role = 'current'`)
		key := o.crash(crashWritten)
		o.later(crashedFor)
		o.requestRotation()
		o.next(bindings.OutcomeRotated)
		if n := o.h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND details->>'newKeyId' = $2 AND details->>'forced' = 'false'`,
			string(audit.BindingRotated), key.String()); n != 1 {
			t.Errorf("%d entries saying it wasn't forced", n)
		}
	})
	// One pressed as the one that died waited, which then wrote: it's done, and
	// isn't for the one asked for since.
	for what, since := range map[string]bool{"Write now, for the one that died": false, "Write now, for the one that died, and another asked for since": true} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			o.requestRotation()
			key := o.crashAfterWriteNow()
			o.later(crashedFor)
			if since {
				o.forceRotation(o.hr.Id, o.b.Id)
			}
			o.waits = nil
			added := o.added()
			o.next(bindings.OutcomeRotated)
			want := 0
			if since {
				want = 1
			}
			if len(o.waits) != want || o.added() != added+want || !o.recorded(key) || o.leftover() != 0 {
				t.Errorf("waits %v, %d created, left over %d", o.waits, o.added()-added, o.leftover())
			}
		})
	}
	// A request to write at once, made for the one that died, ends with it.
	t.Run("a request to write at once, for the one that died", func(t *testing.T) {
		parallel(t)
		o := newWrittenOrg(t)
		wantStatus(t, o.h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", api.ForceRotationRequest{WriteNow: new(true)}), http.StatusAccepted)
		o.crash(crashWritten)
		o.later(crashedFor)
		o.requestRotation()
		o.waits = nil
		o.next(bindings.OutcomeRotated)
		if len(o.waits) != 1 || o.leftover() != 0 {
			t.Errorf("waits %v, left over %d", o.waits, o.leftover())
		}
	})
}

// TestInterruptedRotationOfABrokenBinding covers a binding whose current
// client secret is gone from Entra, while the vault has an interrupted
// rotation's: recording that repairs it.
func TestInterruptedRotationOfABrokenBinding(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	b := o.binding()
	o.requestRotation()
	key := o.crash(crashWritten)
	o.later(crashedFor)
	o.breakBinding(o.hr, b)
	if got := o.binding(); got.State != api.Broken {
		t.Fatalf("state = %s", got.State)
	}
	added := o.added()
	o.next(bindings.OutcomeSkipped)
	if o.pending() != 1 {
		t.Error("a broken binding, whose repair nobody asked for, changed")
	}
	o.requestRotation()
	o.next(bindings.OutcomeRotated)
	got := o.binding()
	if got.State != api.Active || o.added() != added+1 || !o.supersedes(key) || o.supersedes(b.CurrentClientSecret.KeyId) {
		t.Errorf("binding %+v, %d created", got, o.added()-added)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND details->>'newKeyId' = $2 AND details->>'repaired' = 'true'`,
		string(audit.BindingRotated), key.String()); n != 1 {
		t.Errorf("%d repairs", n)
	}
}

// TestInterruptedRotationOfAPausedOrDeletedBinding covers a binding that's
// paused, where nothing happens to an interrupted rotation's client secret
// until it resumes, or deleted.
func TestInterruptedRotationOfAPausedOrDeletedBinding(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	key := o.crashed(crashWritten)
	o.h.exec(`UPDATE rotation_bindings SET paused_at = now()`)
	o.next(bindings.OutcomeSkipped)
	if o.pending() != 1 {
		t.Error("a paused binding changed")
	}
	o.h.exec(`UPDATE rotation_bindings SET paused_at = NULL`)
	o.next(bindings.OutcomeRotated)
	if o.binding().CurrentClientSecret.KeyId != key {
		t.Error("it wasn't recorded once the binding resumed")
	}
	key = o.crashed(crashWritten)
	o.h.exec(`DELETE FROM rotation_bindings`)
	o.next(bindings.OutcomeSkipped)
	if o.pending() != 0 || !o.exists(key) {
		t.Error("a deleted binding's client secret was changed")
	}
}

// TestInterruptedRotationDiesAgain covers a worker that dies, or a database
// that fails, as an interrupted rotation's client secret is recorded: nothing
// is recorded twice, or half.
func TestInterruptedRotationDiesAgain(t *testing.T) {
	t.Parallel()
	for _, table := range []string{"binding_client_secrets", "audit_entries", "notification_events"} {
		t.Run(table, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			old := o.binding().CurrentClientSecret.KeyId
			key := o.crashed(crashWritten)
			added, events := o.added(), h.count(`SELECT count(*) FROM notification_events`)
			restore := failInserts(t, h, table)
			_ = o.nextFails()
			if o.pending() != 1 || o.binding().CurrentClientSecret.KeyId != old {
				t.Error("it's half recorded")
			}
			restore()
			o.later(crashedFor)
			o.next(bindings.OutcomeRotated)
			if o.added() != added || o.binding().CurrentClientSecret.KeyId != key || o.leftover() != 0 {
				t.Errorf("binding %+v", o.binding())
			}
			if n := h.count(`SELECT count(*) FROM notification_events`) - events; n != 1 {
				t.Errorf("%d events", n)
			}
		})
	}
}

// TestInterruptedRotationTwoWorkers covers a second worker while one records
// an interrupted rotation's client secret: it does nothing.
func TestInterruptedRotationTwoWorkers(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	key := o.crashed(crashWritten)
	added := o.added()
	ran := false
	h.hooks.beforeApplication = func() {
		h.hooks.beforeApplication, ran = nil, true
		o.next(bindings.OutcomeSkipped)
	}
	o.next(bindings.OutcomeRotated)
	if !ran || o.added() != added || o.binding().CurrentClientSecret.KeyId != key {
		t.Errorf("ran %v, %d created", ran, o.added()-added)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND details->>'newKeyId' = $2`, string(audit.BindingRotated), key.String()); n != 1 {
		t.Errorf("recorded %d times", n)
	}
}

// TestInterruptedRotationBeforeTheConnectionChanged covers a Registered vault
// whose connection changed since the interrupted rotation wrote to it: the
// write says nothing of the connection it has now.
func TestInterruptedRotationBeforeTheConnectionChanged(t *testing.T) {
	t.Parallel()
	for what, changed := range map[string]bool{"changed": true, "not changed": false} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			id := o.registerVault("HR production", testVault, o.contoso)
			h.exec(`UPDATE rotation_bindings SET registered_vault_id = $1`, id)
			key := o.crashed(crashWritten)
			if changed {
				h.exec(`UPDATE registered_vaults SET connection_changed_at = now() - interval '1 hour' WHERE id = $1`, id)
			}
			o.next(bindings.OutcomeRotated)
			if b := o.binding(); b.CurrentClientSecret.KeyId != key || (b.Warning != nil) != changed {
				t.Errorf("binding %+v, warning %v", b, b.Warning)
			}
		})
	}
}

// TestInterruptedRotationMovedBeforeItCreated covers a binding that moves to a
// Registered vault with the same vault URI and Key Vault secret name after a
// rotation took its lease, but before it created its client secret. That
// rotation skips the wait, as its current client secret expires within it,
// writes with the connection the binding had when it started, and dies. The
// next rotation doesn't record that write: the new connection hasn't written,
// and the move's rotation is still due, so it rotates again. That holds after
// a rotation that failed before it recorded anything, which ends the
// interrupted one's lease.
func TestInterruptedRotationMovedBeforeItCreated(t *testing.T) {
	t.Parallel()
	for what, failFirst := range map[string]bool{"at once": false, "after a rotation that failed": true} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			old := o.binding().CurrentClientSecret.KeyId
			h.exec(`UPDATE binding_client_secrets SET end_at = now() + interval '1 minute' WHERE role = 'current'`)
			vault := o.registerVault("HR production", testVault, o.contoso)
			o.share(vault, allTeams())
			o.requestRotation()
			h.hooks.afterAddPassword = func(string) {
				h.hooks.afterAddPassword = nil
				wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, o.b.Id),
					api.UpdateRotationBindingRequest{RegisteredVaultId: &vault, KeyVaultSecretName: o.b.KeyVaultSecretName}), http.StatusOK)
			}
			key := o.crash(crashWritten)
			if len(o.waits) != 0 {
				t.Fatalf("the rotation that died waited %v", o.waits)
			}
			if v := o.binding().RegisteredVault; v == nil || v.Id != vault {
				t.Fatal("the binding didn't move to the Registered vault")
			}
			o.later(crashedFor)
			added := o.added()
			if failFirst {
				h.keyVault.FailVault(vaultURI(t, testVault).Name, azure.KeyVaultUnreachable)
				_ = o.nextFails()
				h.keyVault.FailVault(vaultURI(t, testVault).Name, "")
				if o.h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_started_at IS NULL`) != 1 || o.added() != added {
					t.Fatal("the rotation that failed didn't end the lease, or created a client secret")
				}
			}
			o.next(bindings.OutcomeRotated)
			b := o.binding()
			if o.recorded(key) || o.added() != added+1 || b.CurrentClientSecret.KeyId == key || !o.supersedes(key) || !o.supersedes(old) || b.RotationQueued {
				t.Errorf("recorded %v, %d created, binding %+v: the move's rotation was dropped", o.recorded(key), o.added()-added, b)
			}
		})
	}
}

// TestInterruptedRotationForcedBeforeItCreated covers a rotation forced after
// another took its lease, but before it created its client secret, which then
// wrote and died. The forced rotation was asked for after that one began, so it
// isn't that one's: the next rotation records the write and still rotates for
// it, as a rotation that succeeds keeps every request made after its lease
// began.
func TestInterruptedRotationForcedBeforeItCreated(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	old := o.binding().CurrentClientSecret.KeyId
	o.requestRotation()
	h.hooks.afterAddPassword = func(string) {
		h.hooks.afterAddPassword = nil
		o.forceRotation(o.hr.Id, o.b.Id)
	}
	key := o.crash(crashWritten)
	o.later(crashedFor)
	added := o.added()
	o.next(bindings.OutcomeRotated)
	b := o.binding()
	if !o.recorded(key) || o.added() != added+1 || b.CurrentClientSecret.KeyId == key || !o.supersedes(key) || !o.supersedes(old) || b.RotationQueued || o.leftover() != 0 {
		t.Errorf("recorded %v, %d created, binding %+v: the rotation forced as the one that died began was dropped", o.recorded(key), o.added()-added, b)
	}
	if d := o.rotated(); d["forced"] != true || d["interrupted"] != nil {
		t.Errorf("the forced rotation's Rotated says %v", d)
	}
}

// TestForcedWithWriteNowAsAnInterruptedRotationIsRecorded covers Force
// rotation with Write now while a rotation records an interrupted one's write,
// creating nothing: the request is for the rotation forced, which follows at
// once and doesn't wait. That holds for a force whose transaction began before
// the recording rotation took its lease, and committed after.
func TestForcedWithWriteNowAsAnInterruptedRotationIsRecorded(t *testing.T) {
	t.Parallel()
	for what, early := range map[string]bool{"forced as it runs": false, "forced as it takes its lease": true} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			key := o.crashed(crashWritten)
			force := func() { o.forceWriteNow(o.blake) }
			if early {
				finish := o.callAsARotationTakesItsLease(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", api.ForceRotationRequest{WriteNow: new(true)})
				force = func() { wantStatus(t, finish(), http.StatusAccepted) }
			}
			h.hooks.afterCheck = func() {
				h.hooks.afterCheck = nil
				force()
			}
			added := o.added()
			o.waits = nil
			o.next(bindings.OutcomeRotated)
			if h.hooks.afterCheck != nil {
				t.Fatal("nobody forced a rotation")
			}
			if !o.recorded(key) || o.added() != added+1 || o.binding().RotationQueued || o.leftover() != 0 {
				t.Fatalf("recorded %v, %d created, left over %d", o.recorded(key), o.added()-added, o.leftover())
			}
			if d := o.rotated(); len(o.waits) != 0 || d["writeNowBy"] != o.blake.accountID.String() || d["forced"] != true {
				t.Errorf("the rotation forced with Write now waited %v; Rotated says %v", o.waits, d)
			}
		})
	}
}

// callAsARotationTakesItsLease starts b's call to the API, whose transaction
// begins and then waits for the Organization's lock, which the test holds,
// so that a rotation run meanwhile takes the binding's lease after the call's
// transaction began. finish lets the call go on, and returns its answer. The
// rotations run, and the test looks on, as other processes do: the API's pool
// has one connection, which the call holds as it waits.
func (o *waitingOrg) callAsARotationTakesItsLease(b *browser, method, path string, body any) (finish func() *response) {
	h := o.h
	t := h.t
	t.Helper()
	other := dbtest.OtherProcess(t, h.pool)
	h.rotator = o.rotatorOn(other, propagationWait)
	hold, err := other.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hold.Rollback(context.WithoutCancel(t.Context())) })
	if _, err := hold.Exec(t.Context(), `SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE`, o.orgID); err != nil {
		t.Fatal(err)
	}
	answered := make(chan *response, 1)
	go func() { answered <- h.call(b, method, path, body) }()
	// A transaction waiting for a row's lock holds that row's tuple lock.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var waiting bool
		if err := other.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_locks
			WHERE locktype = 'tuple' AND relation = 'organizations'::regclass
			  AND database = (SELECT oid FROM pg_database WHERE datname = current_database()))`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the %s never waited for the Organization's lock", method)
		}
	}
	return func() *response {
		if err := hold.Commit(t.Context()); err != nil {
			t.Error(err)
		}
		return <-answered
	}
}

// TestInterruptedRotationMovedAsItTookItsLease covers a move whose
// transaction began before an interrupted rotation took its lease, and that
// waited for the Organization's lock until after: the rotation read the
// binding as it was before the move, so the next one doesn't record its
// write, however their transactions' start times compare.
func TestInterruptedRotationMovedAsItTookItsLease(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	h.exec(`UPDATE binding_client_secrets SET end_at = now() + interval '1 minute' WHERE role = 'current'`)
	vault := o.registerVault("HR production", testVault, o.contoso)
	o.share(vault, allTeams())
	o.requestRotation()
	finish := o.callAsARotationTakesItsLease(o.blake, http.MethodPut, bindingPath(o.hr.Id, o.b.Id),
		api.UpdateRotationBindingRequest{RegisteredVaultId: &vault, KeyVaultSecretName: o.b.KeyVaultSecretName})
	h.hooks.afterAddPassword = func(string) {
		h.hooks.afterAddPassword = nil
		wantStatus(t, finish(), http.StatusOK)
	}
	key := o.crash(crashWritten)
	if v := o.binding().RegisteredVault; v == nil || v.Id != vault {
		t.Fatal("the binding didn't move to the Registered vault")
	}
	o.later(crashedFor)
	added := o.added()
	o.next(bindings.OutcomeRotated)
	if b := o.binding(); o.recorded(key) || o.added() != added+1 || b.RotationQueued {
		t.Errorf("recorded %v, %d created, queued %v: the move's rotation was dropped", o.recorded(key), o.added()-added, b.RotationQueued)
	}
}

// TestForcedAsARotationTookItsLease covers Force rotation, whose transaction
// began before a rotation took its lease, and that waited for the
// Organization's lock until after: that rotation read the binding as it was
// before, so the forced rotation is still asked for once it succeeds, however
// their transactions' start times compare.
func TestForcedAsARotationTookItsLease(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	o.requestRotation()
	finish := o.callAsARotationTakesItsLease(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", api.ForceRotationRequest{})
	h.hooks.afterAddPassword = func(string) {
		h.hooks.afterAddPassword = nil
		wantStatus(t, finish(), http.StatusAccepted)
	}
	o.next(bindings.OutcomeRotated)
	if h.hooks.afterAddPassword != nil {
		t.Fatal("the rotation created no client secret")
	}
	if !o.binding().RotationQueued {
		t.Fatal("the forced rotation was dropped by the one that took its lease as it was asked for")
	}
	added := o.added()
	o.next(bindings.OutcomeRotated)
	if d := o.rotated(); o.added() != added+1 || d["forced"] != true || o.binding().RotationQueued {
		t.Errorf("%d created; Rotated says %v", o.added()-added, d)
	}
}

// TestMigrationKeepsThePendingLeaseStart covers migration 00058 on a database
// with a client secret an interrupted rotation left pending: it keeps the
// start of the binding's lease if that began before the client secret was
// created, as the lease it was created under. One that began later, or none,
// leaves it to go by its creation.
func TestMigrationKeepsThePendingLeaseStart(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	o.crashed(crashWritten)
	for _, tc := range []struct {
		what    string
		started string
		kept    bool
	}{
		{"the lease it was created under", "p.created_at - interval '1 second'", true},
		{"a lease that began later", "p.created_at + interval '1 second'", false},
		{"no lease", "NULL", false},
	} {
		h.migrateTo(57)
		if n := h.count(`SELECT count(*) FROM information_schema.columns
			WHERE table_name = 'rotation_pending_client_secrets' AND column_name = 'lease_started_at'`); n != 0 {
			t.Fatal("the column is still there after migrating down")
		}
		h.exec(`UPDATE rotation_bindings b SET rotation_started_at = ` + tc.started + `,
			rotation_lease = CASE WHEN ` + tc.started + ` IS NULL THEN NULL ELSE b.rotation_lease END
			FROM rotation_pending_client_secrets p WHERE p.binding_id = b.id`)
		h.migrateToLatest()
		want := 0
		if tc.kept {
			want = 1
		}
		if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets p JOIN rotation_bindings b ON b.id = p.binding_id
			WHERE p.lease_started_at = b.rotation_started_at`); n != want {
			t.Errorf("%s: %d kept, want %d", tc.what, n, want)
		}
		if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets WHERE lease_started_at IS NULL`); n != 1-want {
			t.Errorf("%s: %d left to go by their creation, want %d", tc.what, n, 1-want)
		}
	}
}

// failQuery fails the first query called name, as a database that's away for a
// moment does, without ending the context it's made in.
type failQuery struct {
	queryHook
	failed bool
}

func (q *failQuery) TraceQueryStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if q.failed || !strings.HasPrefix(d.SQL, "-- name: "+q.name+" ") {
		return ctx
	}
	q.failed = true
	gone, cancel := context.WithCancel(ctx)
	cancel()
	return gone
}

// TestStoppedAsItReadsEntra covers a worker that's stopped, as for a deploy,
// while a rotation reads the client secret an interrupted one wrote: it counts
// as no failure, and a request to write without waiting stays, for the
// rotation forced with it.
func TestStoppedAsItReadsEntra(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	key := o.crashed(crashWritten)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", api.ForceRotationRequest{WriteNow: new(true)}), http.StatusAccepted)
	added := o.added()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h.hooks.beforeApplication = cancel
	h.graph.FailApplicationReads(o.contoso, o.hr.ObjectId, true)
	if out, err := h.rotator.Rotate(ctx, o.b.Id); out != bindings.OutcomeInterrupted || !errors.Is(err, bindings.ErrInterrupted) {
		t.Fatalf("rotation: %s, %v", out, err)
	}
	h.hooks.beforeApplication = nil
	h.graph.FailApplicationReads(o.contoso, o.hr.ObjectId, false)
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE consecutive_failures = 0 AND last_error IS NULL AND rotation_lease IS NULL
		AND rotation_requested_at IS NOT NULL AND rotation_write_now_at IS NOT NULL`); n != 1 || o.pending() != 1 || o.added() != added {
		t.Errorf("it isn't as it was, with %d pending", o.pending())
	}
	o.waits = nil
	o.next(bindings.OutcomeRotated)
	// The request, made after the interrupted one died, is for the rotation
	// forced, which doesn't wait.
	if !o.recorded(key) || o.added() != added+1 || len(o.waits) != 0 || o.rotated()["writeNowBy"] != o.blake.accountID.String() {
		t.Errorf("recorded %v, %d created, waits %v, Rotated says %v", o.recorded(key), o.added()-added, o.waits, o.rotated())
	}
}

// TestInterruptedRotationJobTime covers the rest of a job that recorded an
// interrupted rotation's client secret: it ends if the worker was stopped
// meanwhile, and otherwise the rotation it goes on to has all its time.
func TestInterruptedRotationJobTime(t *testing.T) {
	t.Parallel()
	t.Run("stopped", func(t *testing.T) {
		parallel(t)
		o := newWrittenOrg(t)
		h := o.h
		key := o.crashed(crashWritten)
		o.requestRotation()
		added := o.added()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		rotator, err := bindings.NewRotator(o.poolWith(&queryHook{name: "RecordRotationSucceeded", do: cancel}), bindings.RotatorOptions{
			Keys: h.keys, Graph: o.graph, KeyVault: h.keyVault, Recorder: h.recorder, PropagationWait: propagationWait,
		})
		if err != nil {
			t.Fatal(err)
		}
		if out, err := rotator.Rotate(ctx, o.b.Id); out != bindings.OutcomeRotated || err != nil {
			t.Errorf("rotation: %s, %v", out, err)
		}
		if b := o.binding(); b.CurrentClientSecret.KeyId != key || o.added() != added || !b.RotationQueued {
			t.Errorf("binding %+v, %d created", b, o.added()-added)
		}
	})
	t.Run("going on", func(t *testing.T) {
		parallel(t)
		o := newWrittenOrg(t)
		h := o.h
		o.crashed(crashWritten)
		o.requestRotation()
		var first, second time.Time
		h.hooks.beforeCheck = func(ctx context.Context) {
			end, _ := ctx.Deadline()
			if first.IsZero() {
				first = end
			}
			second = end
		}
		o.next(bindings.OutcomeRotated)
		if !second.After(first) {
			t.Errorf("the rotation it went on to has until %s, as the recording had", second)
		}
	})
	// The job ends both by RotateTimeout from its start, so that what runs
	// after that on contexts of their own fits in its timeout
	// (bindings.JobTimeout), and River doesn't rescue it as that runs.
	t.Run("in a job", func(t *testing.T) {
		parallel(t)
		o := newWrittenOrg(t)
		h := o.h
		o.crashed(crashWritten)
		o.requestRotation()
		added := o.added()
		var deadlines []time.Time
		h.hooks.beforeCheck = func(ctx context.Context) {
			end, _ := ctx.Deadline()
			deadlines = append(deadlines, end)
		}
		// River's own deadline for the job.
		start := time.Now()
		ctx, cancel := context.WithDeadline(t.Context(), start.Add(bindings.JobTimeout))
		defer cancel()
		if err := (&bindings.RotateWorker{Rotator: h.rotator}).Work(ctx, &river.Job[bindings.RotateArgs]{Args: bindings.RotateArgs{BindingID: o.b.Id}}); err != nil {
			t.Fatal(err)
		}
		if o.added() != added+1 {
			t.Errorf("the job created %d client secrets, want 1, in the rotation it went on to", o.added()-added)
		}
		if len(deadlines) < 2 {
			t.Fatalf("%d Key Vault checks, want one in each rotation", len(deadlines))
		}
		// Both have the job's deadline, which it set as it began.
		first := deadlines[0]
		if d := first.Sub(start) - bindings.RotateTimeout(propagationWait); d < 0 || d > time.Second {
			t.Errorf("the job's rotation has until %s after it began", first.Sub(start))
		}
		for _, end := range deadlines[1:] {
			if !end.Equal(first) {
				t.Errorf("a rotation in the job has until %s after it began, and the first %s", end.Sub(start), first.Sub(start))
			}
		}
	})
}

// TestInterruptedRotationsTwice covers workers that died in two rotations in a
// row, each leaving a client secret pending: the one the latest version has is
// recorded, and the other superseded, whether it was written or not. The
// second rotation began while the first's client secret was too recent to
// record, so it went on to create its own. The first is marked as left by an
// interrupted rotation only if it was never written: if it was, the second
// rotation's tag check found it in the Key Vault secret.
func TestInterruptedRotationsTwice(t *testing.T) {
	t.Parallel()
	for _, at := range []crashAt{crashWaiting, crashWritten} {
		t.Run(string(at), func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			first := o.crashed(at)
			o.h.exec(`UPDATE rotation_pending_client_secrets SET created_at = now()`)
			second := o.crashed(crashWritten)
			added := o.added()
			o.next(bindings.OutcomeRotated)
			if o.added() != added || o.binding().CurrentClientSecret.KeyId != second || !o.supersedes(first) || o.leftover() != 0 {
				t.Errorf("binding %+v, %d created", o.binding(), o.added()-added)
			}
			want := []uuid.UUID{first}
			if at == crashWritten {
				want = []uuid.UUID{}
			}
			if m := o.marked(); !slices.Equal(m, want) {
				t.Errorf("marked as left by an interrupted rotation: %v, want %v", m, want)
			}
		})
	}
	t.Run("none wrote, then one did", func(t *testing.T) {
		parallel(t)
		o := newWrittenOrg(t)
		first := o.crashed(crashWaiting)
		second := o.crashed(crashWritten)
		o.next(bindings.OutcomeRotated)
		if o.binding().CurrentClientSecret.KeyId != second || !o.supersedes(first) || o.leftover() != 0 {
			t.Errorf("binding %+v", o.binding())
		}
		if m := o.marked(); !slices.Equal(m, []uuid.UUID{first}) {
			t.Errorf("marked as left by an interrupted rotation: %v, want %s", m, first)
		}
	})
}

// TestInterruptedRotationLeaseLost covers a rotation whose own lease is taken
// over before it records an interrupted one's client secret: it records
// nothing.
func TestInterruptedRotationLeaseLost(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	old := o.binding().CurrentClientSecret.KeyId
	key := o.crashed(crashWritten)
	h.hooks.beforeApplication = func() {
		h.hooks.beforeApplication = nil
		h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now()`)
	}
	if out, err := h.rotator.Rotate(t.Context(), o.b.Id); err != nil {
		t.Errorf("rotation: %s, %v", out, err)
	}
	if o.pending() != 1 || o.binding().CurrentClientSecret.KeyId != old || o.recorded(key) || !o.exists(key) {
		t.Errorf("%d pending, binding %+v", o.pending(), o.binding())
	}
}

// stalled runs a rotation, whose job is the first, that stalls once Key Vault
// has its client secret until meanwhile has run. It then hears of it, or, with
// answer, that the write failed. It returns the client secret, and what the
// rotation returned.
func (o *waitingOrg) stalled(answer error, meanwhile func(key uuid.UUID)) (uuid.UUID, error) {
	h := o.h
	h.t.Helper()
	var key uuid.UUID
	h.hooks.afterSetSecret = func() error {
		h.hooks.afterSetSecret = nil
		if err := h.pool.QueryRow(h.t.Context(), `SELECT key_id FROM rotation_pending_client_secrets`).Scan(&key); err != nil {
			h.t.Fatal(err)
		}
		meanwhile(key)
		return answer
	}
	o.requestRotation()
	_, err := h.rotator.Rotate(h.t.Context(), o.b.Id)
	if key == uuid.Nil {
		h.t.Fatalf("the rotation wrote nothing: %v", err)
	}
	return key, err
}

// errAnswerLost is a write's failure that doesn't say whether it happened.
var errAnswerLost = &azure.KeyVaultError{Problem: azure.KeyVaultUnreachable, Err: errors.New("the answer was lost")}

// unlisted makes the binding's Key Vault secret list without its latest
// version, as if the write of it weren't listed yet, until listed.
func (o *waitingOrg) unlisted() {
	o.h.t.Helper()
	o.h.keyVault.LagListing(vaultURI(o.h.t, testVault), o.b.KeyVaultSecretName, o.versions()-1, -1)
}

// listed ends unlisted.
func (o *waitingOrg) listed() {
	o.h.keyVault.LagListing(vaultURI(o.h.t, testVault), o.b.KeyVaultSecretName, 0, 0)
}

// TestStalledRotationAfterAnotherRecordedIt covers a rotation that stalls once
// Key Vault has its client secret, as a suspended process does, until another
// has taken its lease over and recorded that as current. Once it goes on it
// records nothing twice, and never removes from Entra a client secret that
// another rotation recorded, or may be about to. A lost answer makes it read the
// Key Vault secret's tags, which have its client secret, unless the listing
// lags (unlisted): then it decides whether it may remove it.
func TestStalledRotationAfterAnotherRecordedIt(t *testing.T) {
	t.Parallel()
	takesOver := func(o *waitingOrg) {
		o.later(crashedFor)
		o.next(bindings.OutcomeRotated)
	}
	unlisted := func(meanwhile func(o *waitingOrg)) func(o *waitingOrg) {
		return func(o *waitingOrg) { meanwhile(o); o.unlisted() }
	}
	stillAtWork := func(o *waitingOrg) {
		o.h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now()`)
	}
	aboutToExpire := func(o *waitingOrg) { o.later(bindings.LeaseTimeout(propagationWait) - time.Minute) }
	held := func(o *waitingOrg) { o.later(bindings.LeaseTimeout(propagationWait) - 3*time.Minute) }
	deleted := func(o *waitingOrg) { o.h.exec(`DELETE FROM rotation_bindings`) }
	for _, tc := range []struct {
		what      string
		answer    error
		meanwhile func(o *waitingOrg)
		exists    bool
		current   bool
		// fails is whether the stalled rotation fails.
		fails bool
	}{
		{"it hears of the write", nil, takesOver, true, true, false},
		{"its answer is lost", errAnswerLost, takesOver, true, true, false},
		{"its answer is lost, and its write isn't listed", errAnswerLost, unlisted(takesOver), true, true, true},
		{"its answer is lost, with the other still at work", errAnswerLost, stillAtWork, true, false, false},
		{"its answer is lost, unlisted, with the other still at work", errAnswerLost, unlisted(stillAtWork), true, false, true},
		{"its answer is lost, with the other done and nothing current of it", errAnswerLost, func(o *waitingOrg) {
			o.seed(map[string]string{azure.TagKeyID: uuid.NewString()})
			takesOver(o)
		}, true, false, true},
		{"its answer is lost, and its lease is about to expire", errAnswerLost, aboutToExpire, true, true, false},
		{"its answer is lost, unlisted, and its lease is about to expire", errAnswerLost, unlisted(aboutToExpire), true, false, true},
		{"its answer is lost, and its lease isn't", errAnswerLost, held, true, true, false},
		{"its answer is lost, unlisted, and its lease isn't", errAnswerLost, unlisted(held), false, false, true},
		{"its answer is lost, and its binding was deleted", errAnswerLost, deleted, true, false, false},
		{"its answer is lost, unlisted, and its binding was deleted", errAnswerLost, unlisted(deleted), false, false, true},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			key, err := o.stalled(tc.answer, func(uuid.UUID) { tc.meanwhile(o) })
			o.listed()
			if (err != nil) != tc.fails {
				t.Errorf("the stalled rotation: %v", err)
			}
			if tc.exists && tc.fails && !strings.Contains(err.Error(), "left the client secret it had just created") {
				t.Errorf("the stalled rotation says %v", err)
			}
			if o.exists(key) != tc.exists || o.recorded(key) != tc.current {
				t.Errorf("in Entra: %v, recorded: %v", o.exists(key), o.recorded(key))
			}
			if !tc.current {
				return
			}
			if b := o.binding(); b.CurrentClientSecret.KeyId != key || b.State != api.Active || o.leftover() != 0 {
				t.Errorf("binding %+v, left over %d", b, o.leftover())
			}
			if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND details->>'newKeyId' = $2`, string(audit.BindingRotated), key.String()); n != 1 {
				t.Errorf("recorded %d times", n)
			}
			if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE consecutive_failures = 0`); n != 1 {
				t.Error("the stalled rotation counts as a failure")
			}
		})
	}
	t.Run("its answer is lost, and the database is away", func(t *testing.T) {
		parallel(t)
		o := newWrittenOrg(t)
		h := o.h
		fail := &failQuery{queryHook: queryHook{name: "MayRemoveWritten"}}
		rotator, err := bindings.NewRotator(o.poolWith(fail), bindings.RotatorOptions{
			Keys: h.keys, Graph: o.graph, KeyVault: hookKeyVault{KeyVault: h.keyVault, h: h.hooks}, Recorder: h.recorder,
		})
		if err != nil {
			t.Fatal(err)
		}
		h.rotator = rotator
		key, err := o.stalled(errAnswerLost, func(uuid.UUID) { o.unlisted() })
		if err == nil || !fail.failed || !o.exists(key) || o.pending() != 1 {
			t.Errorf("rotation = %v; in Entra: %v, %d pending", err, o.exists(key), o.pending())
		}
	})
}

// TestWrittenClientSecretThatCouldNotBeRemoved covers a write whose answer is
// lost, which Key Vault doesn't list in time, where Entra then doesn't answer
// the removal either, which may still
// happen: the rotation tried again at once creates another. Once the removal
// surely hasn't happened, a later one records it.
func TestWrittenClientSecretThatCouldNotBeRemoved(t *testing.T) {
	t.Parallel()
	for what, settled := range map[string]bool{"at once": false, "later": true} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			o.h.graph.FailNextRemovePasswords(o.contoso, 10)
			key, err := o.stalled(errAnswerLost, func(uuid.UUID) { o.unlisted() })
			o.listed()
			var failure *bindings.RotationError
			if !errors.As(err, &failure) || !strings.Contains(failure.Message, "a later rotation records it as current, if it's the one in Key Vault") {
				t.Errorf("rotation = %v", err)
			}
			o.h.graph.FailNextRemovePasswords(o.contoso, 0)
			if settled {
				o.later(bindings.RotateTimeout(propagationWait) + 3*time.Minute)
			}
			o.next(bindings.OutcomeRotated)
			if o.recorded(key) != settled || o.supersedes(key) == settled {
				t.Errorf("recorded: %v, superseded: %v", o.recorded(key), o.supersedes(key))
			}
			// Superseded at once, it's in the Key Vault secret's latest
			// version, as the tag check found, so it isn't marked.
			if m := o.marked(); len(m) != 0 {
				t.Errorf("marked as left by an interrupted rotation: %v", m)
			}
		})
	}
}

// TestLateWriteSeenOnlyByTheSecondCheck covers a stalled worker's late write of
// the client secret its interrupted rotation left, which lands as the next
// rotation creates its own, after its first check: the check just before that
// one's write finds it, though the database won't record it. The rotation
// goes by what its own checks found, so it doesn't mark it as left with no
// sign it reached Key Vault.
func TestLateWriteSeenOnlyByTheSecondCheck(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	key := o.crashed(crashWaiting)
	role := pgx.Identifier{h.db.AppRole}.Sanitize()
	grant := func(sql string) {
		t.Helper()
		if _, err := h.db.Owner.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	h.hooks.afterAddPassword = func(string) {
		h.hooks.afterAddPassword = nil
		o.seed(map[string]string{azure.TagKeyID: key.String()})
		// After the second check, which comes after the rotation records its
		// own client secret as sent: it may still lock the rows (FOR UPDATE),
		// which needs UPDATE on one column, but not record what it found.
		h.hooks.afterCheck = func() {
			h.hooks.afterCheck = nil
			grant("REVOKE UPDATE ON rotation_pending_client_secrets FROM " + role)
			grant("GRANT UPDATE (created_at) ON rotation_pending_client_secrets TO " + role)
		}
	}
	o.next(bindings.OutcomeRotated)
	grant("GRANT UPDATE ON rotation_pending_client_secrets TO " + role)
	grant("REVOKE UPDATE (created_at) ON rotation_pending_client_secrets FROM " + role)
	if h.hooks.afterAddPassword != nil || h.hooks.afterCheck != nil {
		t.Fatal("the rotation created no client secret, or didn't check again")
	}
	if !o.supersedes(key) || o.recorded(key) {
		t.Errorf("superseded %v, recorded %v", o.supersedes(key), o.recorded(key))
	}
	if m := o.marked(); len(m) != 0 {
		t.Errorf("marked as left by an interrupted rotation: %v", m)
	}
}

// TestLateWriteAfterTheMarkClearsIt covers a stalled worker's late write of
// the client secret its interrupted rotation left, which lands after the next
// rotation tracked it as superseded and marked it: the check of the rotation
// after that finds it in the Key Vault secret, and clears the mark, which the
// binding's answer then says.
func TestLateWriteAfterTheMarkClearsIt(t *testing.T) {
	parallel(t)
	o := newInterruptedOrg(t)
	if m := o.marked(); !slices.Equal(m, []uuid.UUID{o.left}) {
		t.Fatalf("marked %v, want %s", m, o.left)
	}
	o.seed(map[string]string{azure.TagKeyID: o.left.String()})
	o.rotate(bindings.OutcomeRotated)
	if !o.supersedes(o.left) {
		t.Error("the client secret the interrupted rotation left is no longer superseded")
	}
	if m := o.marked(); len(m) != 0 {
		t.Errorf("after a check found it in the Key Vault secret, marked %v", m)
	}
}

// TestStalledWriteThatLandsLate covers design §6's stalled worker: it passes
// its checks, stalls before its write until its lease expires, and another
// rotation succeeds meanwhile, tracking its client secret as superseded. Then
// its write lands, and Key Vault says so: the Key Vault secret's latest
// version has it. It recorded the client secret as sent before writing it, so
// it's never marked: not by the other rotation, nor when its record after
// the write fails. Its record after the write is a second line of defence,
// which clears a mark however it came to be.
func TestStalledWriteThatLandsLate(t *testing.T) {
	t.Parallel()
	for what, after := range map[string]func(o *waitingOrg, key uuid.UUID){
		"recorded after the write": nil,
		"not recorded after the write": func(o *waitingOrg, _ uuid.UUID) {
			o.withoutUpdate("rotation_pending_client_secrets", "binding_client_secrets")
		},
		"a mark, however it came to be, after the write": func(o *waitingOrg, key uuid.UUID) {
			o.h.exec(`UPDATE binding_client_secrets SET interrupted = true WHERE key_id = $1`, key)
		},
	} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			t.Cleanup(o.restoreUpdate)
			var key uuid.UUID
			var marked []uuid.UUID
			h.hooks.beforeSetSecret = func() {
				h.hooks.beforeSetSecret = nil
				if err := h.pool.QueryRow(t.Context(), `SELECT key_id FROM rotation_pending_client_secrets`).Scan(&key); err != nil {
					t.Fatal(err)
				}
				// It stalls here; its lease expires, and another rotation runs.
				o.later(crashedFor)
				o.next(bindings.OutcomeRotated)
				marked = o.marked()
				if after != nil {
					h.hooks.afterSetSecret = func() error {
						h.hooks.afterSetSecret = nil
						after(o, key)
						return nil
					}
				}
			}
			o.requestRotation()
			out, err := h.rotator.Rotate(t.Context(), o.b.Id)
			t.Logf("the stalled rotation: %s, %v", out, err)
			o.restoreUpdate()
			if len(marked) != 0 {
				t.Errorf("before the stalled write landed, marked %v", marked)
			}
			vs := h.keyVault.Versions(vaultURI(t, testVault), o.b.KeyVaultSecretName)
			if got := vs[len(vs)-1].Tags[azure.TagKeyID]; got != key.String() {
				t.Fatalf("the Key Vault secret's latest version is %s, want the stalled write's %s", got, key)
			}
			if !o.supersedes(key) {
				t.Error("the stalled rotation's client secret isn't superseded")
			}
			if m := o.marked(); len(m) != 0 {
				t.Errorf("Key Vault has it, as Lookout wrote it there, but it's marked: %v", m)
			}
		})
	}
}

// withoutUpdate takes UPDATE on tables from the app role, as a database that
// refuses the statements would, until restoreUpdate. Each keeps UPDATE on one
// column, which locking rows (FOR UPDATE) needs.
func (o *waitingOrg) withoutUpdate(tables ...string) {
	o.h.t.Helper()
	role := pgx.Identifier{o.h.db.AppRole}.Sanitize()
	for _, table := range tables {
		o.ownerExec("REVOKE UPDATE ON " + table + " FROM " + role)
		o.ownerExec("GRANT UPDATE (key_id) ON " + table + " TO " + role)
		o.revoked = append(o.revoked, table)
	}
}

// restoreUpdate undoes withoutUpdate.
func (o *waitingOrg) restoreUpdate() {
	o.h.t.Helper()
	role := pgx.Identifier{o.h.db.AppRole}.Sanitize()
	for _, table := range o.revoked {
		o.ownerExec("GRANT UPDATE ON " + table + " TO " + role)
		o.ownerExec("REVOKE UPDATE (key_id) ON " + table + " FROM " + role)
	}
	o.revoked = nil
}

func (o *waitingOrg) ownerExec(sql string) {
	o.h.t.Helper()
	if _, err := o.h.db.Owner.Exec(context.WithoutCancel(o.h.t.Context()), sql); err != nil {
		o.h.t.Fatal(err)
	}
}

// TestStalledBeforeTheRecordClearsTheMark covers a worker that passed its
// propagation wait and stalled before recording its client secret as sent to
// Key Vault: its lease expired, and another rotation succeeded meanwhile,
// tracking that client secret as superseded and marking it. Resumed, its
// pending row is gone, so its record before the write clears the mark, which
// stays cleared though its record after the write fails.
func TestStalledBeforeTheRecordClearsTheMark(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	t.Cleanup(o.restoreUpdate)
	var key uuid.UUID
	var marked []uuid.UUID
	h.rotator.BeforeSending = func() {
		h.rotator.BeforeSending = nil
		if err := h.pool.QueryRow(t.Context(), `SELECT key_id FROM rotation_pending_client_secrets`).Scan(&key); err != nil {
			t.Fatal(err)
		}
		// It stalls here; its lease expires, and another rotation runs.
		o.later(crashedFor)
		o.next(bindings.OutcomeRotated)
		marked = o.marked()
		h.hooks.afterSetSecret = func() error {
			h.hooks.afterSetSecret = nil
			o.withoutUpdate("rotation_pending_client_secrets", "binding_client_secrets")
			return nil
		}
	}
	o.requestRotation()
	out, err := h.rotator.Rotate(t.Context(), o.b.Id)
	t.Logf("the stalled rotation: %s, %v", out, err)
	o.restoreUpdate()
	if h.hooks.afterSetSecret != nil || key == uuid.Nil {
		t.Fatal("the stalled rotation didn't stall, or didn't write")
	}
	if !slices.Equal(marked, []uuid.UUID{key}) {
		t.Fatalf("while it stalled, marked %v, want %s", marked, key)
	}
	vs := h.keyVault.Versions(vaultURI(t, testVault), o.b.KeyVaultSecretName)
	if got := vs[len(vs)-1].Tags[azure.TagKeyID]; got != key.String() {
		t.Fatalf("the Key Vault secret's latest version is %s, want the stalled write's %s", got, key)
	}
	if !o.supersedes(key) {
		t.Error("the stalled rotation's client secret isn't superseded")
	}
	if m := o.marked(); len(m) != 0 {
		t.Errorf("Lookout wrote it to Key Vault, but it's marked: %v", m)
	}
}

// TestRecordBeforeTheWriteFails covers a rotation that can't record its client
// secret as sent to Key Vault: it doesn't write it, removes it from Entra, and
// says why.
func TestRecordBeforeTheWriteFails(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	t.Cleanup(o.restoreUpdate)
	before, versions, added := o.bindingsOrg.inEntra(o.hr.ObjectId), o.versions(), o.added()
	slices.SortFunc(before, uuidOrder)
	h.hooks.afterAddPassword = func(string) {
		h.hooks.afterAddPassword = nil
		o.withoutUpdate("rotation_pending_client_secrets")
	}
	o.requestRotation()
	err := o.nextFails()
	o.restoreUpdate()
	if h.hooks.afterAddPassword != nil || o.added() != added+1 {
		t.Fatalf("the rotation created %d client secrets", o.added()-added)
	}
	if o.versions() != versions {
		t.Errorf("%d versions written to Key Vault, want none", o.versions()-versions)
	}
	after := o.bindingsOrg.inEntra(o.hr.ObjectId)
	slices.SortFunc(after, uuidOrder)
	if !slices.Equal(after, before) {
		t.Errorf("in Entra %v, want %v: the client secret it created wasn't removed", after, before)
	}
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || !strings.Contains(failure.Message,
		"Lookout couldn't record in its database that it was about to write the new client secret to Key Vault, so it didn't write it.") {
		t.Errorf("rotation = %v", err)
	}
}

func uuidOrder(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) }

// TestStalledWriteThatAnotherRotationOverwrites covers the stalled worker of
// TestStalledWriteThatLandsLate, whose write lands while another
// rotation is about to write, which overwrites it: no check ever finds it, but
// its own write is a sighting, so the other rotation doesn't mark it, or has
// its mark cleared, as the stalled worker's record comes before or after it.
func TestStalledWriteThatAnotherRotationOverwrites(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	var key uuid.UUID
	stalled, wrote := make(chan struct{}), make(chan struct{})
	resume := make(chan struct{})
	var resumeOnce sync.Once
	resumeA := func() { resumeOnce.Do(func() { close(resume) }) }
	t.Cleanup(resumeA)
	h.hooks.beforeSetSecret = func() {
		// The stalled worker, A, before its write.
		if err := h.pool.QueryRow(t.Context(), `SELECT key_id FROM rotation_pending_client_secrets`).Scan(&key); err != nil {
			t.Error(err)
		}
		// The other rotation, B, just before its own write: A's lands first.
		h.hooks.beforeSetSecret = func() {
			h.hooks.beforeSetSecret = nil
			h.hooks.afterSetSecret = func() error {
				h.hooks.afterSetSecret = nil
				close(wrote)
				return nil
			}
			resumeA()
			select {
			case <-wrote:
			case <-t.Context().Done():
			case <-time.After(time.Minute):
				t.Error("the stalled worker's write didn't land")
			}
		}
		close(stalled)
		<-resume
	}
	o.requestRotation()
	done := make(chan struct{})
	go func() {
		defer close(done)
		out, err := h.rotator.Rotate(context.WithoutCancel(t.Context()), o.b.Id)
		t.Logf("the stalled rotation: %s, %v", out, err)
	}()
	select {
	case <-stalled:
	case <-done:
		t.Fatal("the stalled rotation ended before its write")
	}
	o.later(crashedFor)
	o.next(bindings.OutcomeRotated)
	<-done
	vs := h.keyVault.Versions(vaultURI(t, testVault), o.b.KeyVaultSecretName)
	if len(vs) < 2 || vs[len(vs)-2].Tags[azure.TagKeyID] != key.String() || vs[len(vs)-1].Tags[azure.TagKeyID] == key.String() {
		t.Fatal("the stalled write wasn't overwritten by the other rotation's")
	}
	if !o.supersedes(key) {
		t.Error("the stalled rotation's client secret isn't superseded")
	}
	if m := o.marked(); len(m) != 0 {
		t.Errorf("Lookout wrote it to Key Vault, but it's marked: %v", m)
	}
}

// TestOwnWriteReadsAreSightings covers a rotation whose write's answer is lost,
// which reads the Key Vault secret's tags to find out whether it happened
// (findOwnWrite): its first read finds a stalled worker's late write of the
// client secret an interrupted rotation left, which landed just before its
// own, and a later read its own. Each read is a sighting, so that client
// secret isn't marked.
func TestOwnWriteReadsAreSightings(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	left := o.crashed(crashWaiting)
	h.hooks.beforeSetSecret = func() {
		h.hooks.beforeSetSecret = nil
		o.seed(map[string]string{azure.TagKeyID: left.String()})
	}
	h.hooks.afterSetSecret = func() error {
		h.hooks.afterSetSecret = nil
		// The first read lists up to the late write, and the next one its own.
		h.keyVault.LagListing(vaultURI(t, testVault), o.b.KeyVaultSecretName, o.versions()-1, 1)
		return errAnswerLost
	}
	o.next(bindings.OutcomeRotated)
	if h.hooks.afterSetSecret != nil {
		t.Fatal("the rotation didn't write")
	}
	if !o.supersedes(left) || o.recorded(left) {
		t.Errorf("superseded %v, recorded %v", o.supersedes(left), o.recorded(left))
	}
	if m := o.marked(); len(m) != 0 {
		t.Errorf("a read found it in the Key Vault secret, but it's marked: %v", m)
	}
}

// TestOwnWriteReadsRecordWhatTheyFind covers a rotation whose write's answer
// is lost, and whose reads to find out whether it happened (findOwnWrite)
// find, first, a stalled worker's late write of the client secret an
// interrupted rotation left, which landed just before its own, and then a
// version someone wrote over both. It fails, so only the database keeps what
// its first read found: the rotation that succeeds next, with that client
// secret no longer the latest version, doesn't mark it.
func TestOwnWriteReadsRecordWhatTheyFind(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	left := o.crashed(crashWaiting)
	h.hooks.beforeSetSecret = func() {
		h.hooks.beforeSetSecret = nil
		o.seed(map[string]string{azure.TagKeyID: left.String()})
	}
	h.hooks.afterSetSecret = func() error {
		h.hooks.afterSetSecret = nil
		o.seed(nil)
		// The first read lists up to the late write, and the rest the
		// version written over both.
		h.keyVault.LagListing(vaultURI(t, testVault), o.b.KeyVaultSecretName, o.versions()-2, 1)
		return errAnswerLost
	}
	if err := o.nextFails(); err == nil {
		t.Fatal("the rotation that never found its own write succeeded")
	}
	if h.hooks.afterSetSecret != nil {
		t.Fatal("the rotation didn't write")
	}
	o.requestRotation()
	o.next(bindings.OutcomeRotated)
	if !o.supersedes(left) || o.recorded(left) {
		t.Errorf("superseded %v, recorded %v", o.supersedes(left), o.recorded(left))
	}
	if m := o.marked(); len(m) != 0 {
		t.Errorf("a read found it in the Key Vault secret, but it's marked: %v", m)
	}
}

// TestSightingDuringTheTrackingIsRead covers a sighting whose statement is
// under way as the rotation that succeeds tracks the client secret it names:
// that rotation's read of the pending client secrets waits for it (FOR
// UPDATE), and then reads it, so it doesn't mark that one.
func TestSightingDuringTheTrackingIsRead(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	left := o.crashed(crashWaiting)
	ctx := context.WithoutCancel(t.Context())
	// Another process's: the rotation's pool has one connection.
	other := dbtest.OtherProcess(t, h.pool)
	tx, err := other.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE rotation_pending_client_secrets SET seen_in_vault = true WHERE key_id = $1`, left); err != nil {
		t.Fatal(err)
	}
	var holder int32
	if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holder); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		// With the test's context, so it ends with the test.
		out, err := h.rotator.Rotate(t.Context(), o.b.Id)
		if err == nil && out != bindings.OutcomeRotated {
			err = fmt.Errorf("rotation: %s", out)
		}
		done <- err
	}()
	// Until the rotation waits for the row the sighting holds.
	deadline := time.Now().Add(time.Minute)
	waiting := func() bool {
		var n int
		if err := other.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND pg_blocking_pids(pid) @> ARRAY[$1]::integer[]`, holder).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	}
	for !waiting() {
		select {
		case err := <-done:
			t.Fatalf("the rotation ended without waiting for the sighting: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the rotation never waited for the sighting")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !o.supersedes(left) {
		t.Error("the client secret the interrupted rotation left isn't superseded")
	}
	if m := o.marked(); len(m) != 0 {
		t.Errorf("seen as the rotation tracked it, but it's marked: %v", m)
	}
}

// TestInterruptedRotationOfANeverWrittenBinding covers a binding that no
// rotation has written yet, whose first rotation died before it wrote. Retried
// as it was asked for, its client secret is marked as left by an interrupted
// rotation. Asked for again since, it isn't: until a binding's first write,
// Lookout can't tell a rotation asked for from a move, which findWritten
// treats the same way (movedSince), so it claims nothing.
func TestInterruptedRotationOfANeverWrittenBinding(t *testing.T) {
	t.Parallel()
	for what, askedSince := range map[string]bool{"retried": false, "asked for again": true} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWaitingOrg(t)
			key := o.crashed(crashWaiting)
			if askedSince {
				o.requestRotation()
			}
			o.next(bindings.OutcomeRotated)
			if !o.supersedes(key) || o.recorded(key) {
				t.Errorf("superseded %v, recorded %v", o.supersedes(key), o.recorded(key))
			}
			want := []uuid.UUID{key}
			if askedSince {
				want = []uuid.UUID{}
			}
			if m := o.marked(); !slices.Equal(m, want) {
				t.Errorf("marked as left by an interrupted rotation: %v, want %v", m, want)
			}
		})
	}
}

// TestWrittenClientSecretsSeenBeforeTheLastCheck covers writes whose answers
// are lost twice in a row, on a Key Vault that doesn't list them in time,
// while Entra refuses to remove them: each retry comes too soon to record the
// one before it, though its tag check finds it, and creates another. The
// rotation that succeeds at last finds only the latest in the Key Vault
// secret, yet neither is marked as left with no sign it reached Key Vault:
// each was seen there.
func TestWrittenClientSecretsSeenBeforeTheLastCheck(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	old := o.binding().CurrentClientSecret.KeyId
	h.graph.FailNextRemovePasswords(o.contoso, 100)
	left := []uuid.UUID{}
	stall := func() uuid.UUID {
		t.Helper()
		var key uuid.UUID
		h.hooks.afterSetSecret = func() error {
			h.hooks.afterSetSecret = nil
			if err := h.pool.QueryRow(t.Context(), `SELECT key_id FROM rotation_pending_client_secrets WHERE NOT key_id = ANY ($1)`, left).Scan(&key); err != nil {
				t.Fatal(err)
			}
			o.unlisted()
			return errAnswerLost
		}
		o.requestRotation()
		if _, err := h.rotator.Rotate(t.Context(), o.b.Id); err == nil {
			t.Fatal("the rotation whose answer was lost succeeded")
		}
		o.listed()
		left = append(left, key)
		return key
	}
	first := stall()
	second := stall()
	if o.pending() != 2 {
		t.Fatalf("%d pending client secrets, want both left in Entra", o.pending())
	}
	if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets WHERE seen_in_vault AND key_id = $1`, first); n != 1 {
		t.Error("the second rotation's tag check didn't record that it found the first's client secret")
	}
	h.graph.FailNextRemovePasswords(o.contoso, 0)
	o.next(bindings.OutcomeRotated)
	if o.recorded(first) || o.recorded(second) || !o.supersedes(first) || !o.supersedes(second) || !o.supersedes(old) || o.leftover() != 0 {
		t.Errorf("superseded %v, left over %d; want %s, %s and %s", keysOf(o.binding().SupersededClientSecrets), o.leftover(), first, second, old)
	}
	if m := o.marked(); len(m) != 0 {
		t.Errorf("marked as left by an interrupted rotation: %v", m)
	}
}

// TestInterruptedRotationAfterAMove covers a rotation interrupted before it
// wrote, after its binding moved: it began after the move, so it would have
// written where the next rotation looks, and its client secret is marked as
// left by an interrupted rotation, as any other is.
func TestInterruptedRotationAfterAMove(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	o.move()
	// The moved-to Key Vault secret exists, so the rotation waits, and dies
	// in its wait, before it sends anything to Key Vault.
	o.h.keyVault.SeedSecret(vaultURI(t, testVault), movedName, map[string]string{azure.TagAppID: o.hr.AppId.String()})
	key := o.crashed(crashWaiting)
	o.next(bindings.OutcomeRotated)
	if !o.supersedes(key) || o.recorded(key) {
		t.Errorf("superseded %v, recorded %v", o.supersedes(key), o.recorded(key))
	}
	if m := o.marked(); !slices.Equal(m, []uuid.UUID{key}) {
		t.Errorf("marked as left by an interrupted rotation: %v, want %s", m, key)
	}
}

// TestForcedWithWriteNowWhileOneWaits covers Force rotation with Write now
// while another request to write now waits with its rotation: that one stands,
// and isn't audited again.
func TestForcedWithWriteNowWhileOneWaits(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	var at time.Time
	o.during = func(poll func() bool) bool {
		wantStatus(t, o.writeNow(o.avery), http.StatusAccepted)
		if err := o.h.pool.QueryRow(t.Context(), `SELECT rotation_write_now_at FROM rotation_bindings`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		asked := o.asked()
		wantStatus(t, o.h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", api.ForceRotationRequest{WriteNow: new(true)}), http.StatusAccepted)
		if o.asked() != asked || o.h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_write_now_at = $1`, at) != 1 {
			t.Error("the waiting rotation's request was replaced")
		}
		return poll()
	}
	o.rotate(bindings.OutcomeRotated)
	if d := o.rotated(); d["writeNowBy"] != o.avery.accountID.String() {
		t.Errorf("Rotated says %v", d)
	}
}

// TestFrozenBetweenTheCheckAndTheRemoval covers a rotation whose write failed
// without saying whether it happened, which Key Vault didn't list in time, which
// stalls once it has checked that it
// may remove its client secret, with little of its lease left: the check
// renewed the lease, so no other rotation takes it over meanwhile, and the
// removal is of a client secret nothing records.
func TestFrozenBetweenTheCheckAndTheRemoval(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	old := o.binding().CurrentClientSecret.KeyId
	h.hooks.beforeRemovePassword = func(uuid.UUID) {
		h.hooks.beforeRemovePassword = nil
		o.listed()
		o.later(5 * time.Minute)
		o.next(bindings.OutcomeSkipped)
	}
	key, _ := o.stalled(errAnswerLost, func(uuid.UUID) { o.later(bindings.LeaseTimeout(propagationWait) - 3*time.Minute); o.unlisted() })
	if o.recorded(key) || o.exists(key) || o.binding().CurrentClientSecret.KeyId != old || o.leftover() != 0 {
		t.Errorf("recorded %v, in Entra %v, left over %d", o.recorded(key), o.exists(key), o.leftover())
	}
}

// TestFrozenBetweenTheCheckAndTheRemovalForALease documents what's left: a
// rotation whose write Key Vault didn't list in time, which stalls there for longer than a whole lease removes the client
// secret that another has recorded as current since, and the binding is
// Broken until it's repaired. Key Vault and Graph have no conditional write to
// close it with.
func TestFrozenBetweenTheCheckAndTheRemovalForALease(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	h.hooks.beforeRemovePassword = func(uuid.UUID) {
		h.hooks.beforeRemovePassword = nil
		o.listed()
		o.later(bindings.LeaseTimeout(propagationWait) + time.Minute)
		o.next(bindings.OutcomeRotated)
	}
	key, _ := o.stalled(errAnswerLost, func(uuid.UUID) { o.unlisted() })
	if !o.recorded(key) || o.binding().CurrentClientSecret.KeyId != key || o.exists(key) {
		t.Errorf("recorded %v, in Entra %v: the test no longer shows what's left, so update the docs that describe it", o.recorded(key), o.exists(key))
	}
}

// forceWriteNow forces a rotation, to be written without waiting, as b.
func (o *waitingOrg) forceWriteNow(b *browser) {
	o.h.t.Helper()
	wantStatus(o.h.t, o.h.call(b, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", api.ForceRotationRequest{WriteNow: new(true)}), http.StatusAccepted)
}

// TestForcedWithoutWriteNowWhileOneWaits covers a rotation forced without
// Write now while the one in progress waits, which someone asked to write now:
// that request still applies to it.
func TestForcedWithoutWriteNowWhileOneWaits(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	o.during = func(poll func() bool) bool {
		wantStatus(t, o.writeNow(o.avery), http.StatusAccepted)
		o.forceRotation(o.hr.Id, o.b.Id)
		if !poll() {
			t.Error("the waiting rotation's request to write now was withdrawn")
		}
		return true
	}
	o.rotate(bindings.OutcomeRotated)
	if d := o.rotated(); d["writeNowBy"] != o.avery.accountID.String() {
		t.Errorf("Rotated says %v", d)
	}
}

// TestScheduledWriteNowThenForcedWithout covers a scheduled rotation that
// Avery asked to write now as it waited, which wrote and died, and a rotation
// forced without Write now since: that one waits, as nobody asked for it not
// to.
func TestScheduledWriteNowThenForcedWithout(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	o.h.exec(`UPDATE binding_client_secrets SET end_at = now() + interval '1 day' WHERE role = 'current'`)
	key := o.crashAfterWriteNow()
	o.later(crashedFor)
	o.forceRotation(o.hr.Id, o.b.Id)
	o.waits = nil
	o.next(bindings.OutcomeRotated)
	if !o.recorded(key) {
		t.Fatal("not recorded")
	}
	if d := o.rotated(); len(o.waits) != 1 || d["writeNowBy"] != nil {
		t.Errorf("the forced rotation, which nobody asked to write now, waited %v; Rotated says %v", o.waits, d)
	}
}

// TestScheduledWriteNowThenForcedWith covers the same, with the rotation
// forced with Write now: Avery's request was for the interrupted one, which
// went by it, so Blake's is recorded, for the rotation forced, which doesn't
// wait. Whoever forces with Write now wants it now.
func TestScheduledWriteNowThenForcedWith(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	o.h.exec(`UPDATE binding_client_secrets SET end_at = now() + interval '1 day' WHERE role = 'current'`)
	key := o.crashAfterWriteNow()
	o.later(crashedFor)
	asked := o.asked()
	o.forceWriteNow(o.blake)
	if o.asked() != asked+1 {
		t.Errorf("Blake's request audited %d times, want once", o.asked()-asked)
	}
	o.waits = nil
	o.next(bindings.OutcomeRotated)
	if !o.recorded(key) || o.leftover() != 0 {
		t.Fatalf("recorded %v, left over %d", o.recorded(key), o.leftover())
	}
	if d := o.rotated(); len(o.waits) != 0 || d["writeNowBy"] != o.blake.accountID.String() || d["forced"] != true {
		t.Errorf("the rotation forced with Write now waited %v; Rotated says %v", o.waits, d)
	}
}

// TestWriteNowDuringAForcedRotationsWait covers Write now pressed as a forced
// rotation waits, after a scheduled rotation that Avery asked to write now
// wrote and died: the rotation that records that write goes on to the one
// forced, whose wait Blake's request cuts short, and its Rotated entry credits
// him.
func TestWriteNowDuringAForcedRotationsWait(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	o.h.exec(`UPDATE binding_client_secrets SET end_at = now() + interval '1 day' WHERE role = 'current'`)
	key := o.crashAfterWriteNow()
	o.later(crashedFor)
	o.forceRotation(o.hr.Id, o.b.Id)
	o.waits = nil
	o.during = func(poll func() bool) bool {
		if poll() {
			t.Error("the forced rotation didn't wait")
		}
		wantStatus(t, o.writeNow(o.blake), http.StatusAccepted)
		if r := o.binding().Rotation; r == nil || r.WriteNow == nil || r.WriteNow.By == nil || r.WriteNow.By.Id != o.blake.accountID {
			t.Errorf("the rotation waiting is %+v, want it hurried as Blake asked", r)
		}
		return poll()
	}
	o.next(bindings.OutcomeRotated)
	if !o.recorded(key) {
		t.Fatal("the write of the one that died wasn't recorded")
	}
	if d := o.rotated(); len(o.waits) != 1 || d["waited"] != true || d["writeNowBy"] != o.blake.accountID.String() || d["forced"] != true {
		t.Errorf("the forced rotation waited %v; Rotated says %v", o.waits, d)
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
}

// TestUnusedWriteNowAfterACrash covers a scheduled rotation that Avery asked
// to write now after it last looked for a request, which then wrote and died:
// the request went nowhere, and nobody has asked for a rotation since, so
// recording that write clears it, rather than leaving it for a scheduled
// rotation weeks later. That holds when the job ends as it records the write,
// so that no rotation follows to withdraw the request.
func TestUnusedWriteNowAfterACrash(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	h.exec(`UPDATE binding_client_secrets SET end_at = now() + interval '1 day' WHERE role = 'current'`)
	o.during = func(poll func() bool) bool {
		if poll() {
			t.Error("the wait ended early")
		}
		wantStatus(t, o.writeNow(o.avery), http.StatusAccepted)
		return false
	}
	key := o.crash(crashWritten)
	o.later(crashedFor)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rotator, err := bindings.NewRotator(o.poolWith(&queryHook{name: "RecordRotationSucceeded", do: cancel}), bindings.RotatorOptions{
		Keys: h.keys, Graph: o.graph, KeyVault: h.keyVault, Recorder: h.recorder, PropagationWait: propagationWait,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := rotator.Rotate(ctx, o.b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("rotation: %s, %v", out, err)
	}
	if !o.recorded(key) || o.leftover() != 0 {
		t.Errorf("recorded %v, left over %d: the request stays for a later rotation", o.recorded(key), o.leftover())
	}
}

// TestLateWriteNowDiesWithACrashedRotation covers Write now pressed after a
// rotation last looked for a request, which then wrote and died, and a
// rotation forced without Write now since: the request was for the one that
// died, so the rotation that records its write clears it, and the forced
// rotation waits.
func TestLateWriteNowDiesWithACrashedRotation(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	o.during = func(poll func() bool) bool {
		if poll() {
			t.Error("the wait ended early")
		}
		wantStatus(t, o.writeNow(o.avery), http.StatusAccepted)
		return false
	}
	o.requestRotation()
	key := o.crash(crashWritten)
	o.later(crashedFor)
	o.forceRotation(o.hr.Id, o.b.Id)
	o.waits = nil
	o.next(bindings.OutcomeRotated)
	if !o.recorded(key) {
		t.Fatal("the write of the one that died wasn't recorded")
	}
	if d := o.rotated(); len(o.waits) != 1 || d["writeNowBy"] != nil || d["forced"] != true {
		t.Errorf("forced without Write now, it waited %v; Rotated says %v", o.waits, d)
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
}

// TestForcedDuringTheWaitThenWriteNow covers a rotation forced without Write
// now while the one in progress waits, and Avery pressing Write now for that
// one, which wrote and died: the rotation forced waits.
func TestForcedDuringTheWaitThenWriteNow(t *testing.T) {
	t.Parallel()
	for what, forceFirst := range map[string]bool{"forced, then Write now": true, "Write now, then forced": false} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			o.requestRotation()
			o.during = func(poll func() bool) bool {
				if forceFirst {
					o.forceRotation(o.hr.Id, o.b.Id)
				}
				wantStatus(t, o.writeNow(o.avery), http.StatusAccepted)
				if !forceFirst {
					o.forceRotation(o.hr.Id, o.b.Id)
				}
				return poll()
			}
			key := o.crash(crashWritten)
			o.later(crashedFor)
			o.waits = nil
			o.next(bindings.OutcomeRotated)
			if !o.recorded(key) {
				t.Fatal("not recorded")
			}
			if d := o.rotated(); len(o.waits) != 1 || d["writeNowBy"] != nil {
				t.Errorf("the rotation forced without Write now waited %v; Rotated says %v", o.waits, d)
			}
		})
	}
}
