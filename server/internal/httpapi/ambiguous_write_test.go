package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
)

// The answers of a write that don't say whether Key Vault made it
// (azure.SetSecretMayHaveWritten), besides errAnswerLost.
var (
	errWriteTimedOut  = context.DeadlineExceeded
	errVaultTimedOut  = &azure.KeyVaultError{Problem: azure.KeyVaultFailed, Status: http.StatusRequestTimeout, Err: errors.New("the vault answered 408")}
	errVaultBroke     = &azure.KeyVaultError{Problem: azure.KeyVaultFailed, Status: http.StatusInternalServerError, Err: errors.New("the vault answered 500")}
	errVaultBusy      = &azure.KeyVaultError{Problem: azure.KeyVaultFailed, Status: http.StatusServiceUnavailable, Err: errors.New("the vault answered 503")}
	ambiguousAnswers  = map[string]error{"lost": errAnswerLost, "timed out": errWriteTimedOut, "408": errVaultTimedOut, "500": errVaultBroke, "503": errVaultBusy}
	errVaultForbidden = &azure.KeyVaultError{Problem: azure.KeyVaultForbidden, Status: http.StatusForbidden, Err: errors.New("the vault answered 403")}
)

// failedWrite is what a rotation whose write failed did.
type failedWrite struct {
	key uuid.UUID
	out bindings.Outcome
	err error
	// checks counts the Key Vault checks it made once the write failed.
	checks int
}

// message is the failure's message, or "".
func (f failedWrite) message() string {
	var failure *bindings.RotationError
	if errors.As(f.err, &failure) {
		return failure.Message
	}
	return ""
}

// failingWrite runs a rotation, whose job is the first, whose write fails with
// answer: once Key Vault made it, if applied, or before it could. meanwhile, if
// set, runs as it fails.
func (o *waitingOrg) failingWrite(answer error, applied bool, meanwhile func()) failedWrite {
	o.h.t.Helper()
	return o.failingWriteOf(answer, applied, meanwhile, false)
}

// failingWriteOf is failingWrite, whose job is stopped as it fails, if stops.
func (o *waitingOrg) failingWriteOf(answer error, applied bool, meanwhile func(), stops bool) failedWrite {
	h := o.h
	h.t.Helper()
	ctx, stop := context.WithCancel(h.t.Context())
	defer stop()
	var f failedWrite
	var checks int
	fail := func() error {
		if err := h.pool.QueryRow(h.t.Context(), `SELECT key_id FROM rotation_pending_client_secrets`).Scan(&f.key); err != nil {
			h.t.Fatal(err)
		}
		checks = h.keyVault.Checks()
		if stops {
			stop()
		}
		if meanwhile != nil {
			meanwhile()
		}
		return answer
	}
	if applied {
		h.hooks.afterSetSecret = func() error { h.hooks.afterSetSecret = nil; return fail() }
	} else {
		h.hooks.failSetSecret = func() error { h.hooks.failSetSecret = nil; return fail() }
	}
	o.requestRotation()
	f.out, f.err = h.rotator.Rotate(ctx, o.b.Id)
	if f.key == uuid.Nil {
		h.t.Fatalf("the rotation never wrote: %s, %v", f.out, f.err)
	}
	f.checks = h.keyVault.Checks() - checks
	return f
}

// noValues checks that no client secret value Lookout created is in the
// rotation's logs or s.
func (o *waitingOrg) noValues(s string) {
	o.h.t.Helper()
	o.graph.mu.Lock()
	defer o.graph.mu.Unlock()
	for _, v := range o.graph.values {
		if strings.Contains(s, v) || strings.Contains(o.h.logs.String(), v) {
			o.h.t.Error("a client secret's value was logged or said")
		}
	}
}

// failures counts the binding's failed rotations, as audited.
func (o *waitingOrg) failures() int {
	o.h.t.Helper()
	return o.h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, string(audit.RotationFailed))
}

// TestAmbiguousWriteThatHappened covers a write that Key Vault made, whose
// answer doesn't say so: lost, timed out, or a 408 or 5xx. The rotation finds
// its client secret in the Key Vault secret's latest version, by its tags, and
// records it as current, as a rotation that heard of its write does.
func TestAmbiguousWriteThatHappened(t *testing.T) {
	t.Parallel()
	for name, answer := range ambiguousAnswers {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			old := o.binding().CurrentClientSecret.KeyId
			versions := o.versions()
			f := o.failingWrite(answer, true, nil)
			if f.out != bindings.OutcomeRotated || f.err != nil {
				t.Fatalf("rotation: %s, %v", f.out, f.err)
			}
			b := o.binding()
			if b.CurrentClientSecret.KeyId != f.key || b.State != api.Active || !o.supersedes(old) || !o.exists(f.key) || o.leftover() != 0 {
				t.Errorf("binding %+v, left over %d", b, o.leftover())
			}
			if o.versions() != versions+1 || f.checks != 1 {
				t.Errorf("%d versions written, %d checks once it failed", o.versions()-versions, f.checks)
			}
			if d := o.rotated(); d["newKeyId"] != f.key.String() || d["waited"] != true || d["interrupted"] != nil || d["supersededKeyId"] != old.String() {
				t.Errorf("Rotated says %v", d)
			}
			if o.failures() != 0 || o.h.count(`SELECT count(*) FROM rotation_bindings WHERE consecutive_failures = 0 AND last_error IS NULL AND vault_verified_at IS NOT NULL`) != 1 {
				t.Error("the rotation counts as a failure")
			}
			o.noValues("")
		})
	}
}

// TestAmbiguousWriteThatDidNotHappen covers a write that Key Vault didn't make,
// whose answer doesn't say so. The rotation reads the tags for a few seconds,
// as a write may not be listed at once, and once they surely name another
// client secret, removes its own as for a refused write.
func TestAmbiguousWriteThatDidNotHappen(t *testing.T) {
	t.Parallel()
	for name, answer := range ambiguousAnswers {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			old := o.binding().CurrentClientSecret.KeyId
			f := o.failingWrite(answer, false, nil)
			m := f.message()
			if f.out != bindings.OutcomeFailed || !strings.Contains(m, "Key Vault didn't say whether it wrote the new client secret.") ||
				!strings.Contains(m, "Its latest version still didn't have it seconds later.") || !strings.Contains(m, "Lookout removed the client secret it had just created, and tries again.") {
				t.Fatalf("rotation: %s, %v", f.out, f.err)
			}
			if o.exists(f.key) || o.pending() != 0 || o.binding().CurrentClientSecret.KeyId != old || f.checks != bindings.WrittenReads {
				t.Errorf("in Entra: %v, %d pending, %d checks once it failed", o.exists(f.key), o.pending(), f.checks)
			}
			if o.failures() != 1 {
				t.Errorf("%d failures audited", o.failures())
			}
			o.noValues(f.err.Error())
		})
	}
}

// TestAmbiguousWriteOverwritten covers an ambiguous write after which the Key
// Vault secret's latest version is another application's: its client secret
// isn't the one in use, so the rotation removes it.
func TestAmbiguousWriteOverwritten(t *testing.T) {
	t.Parallel()
	for what, applied := range map[string]bool{"made": true, "not made": false} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			f := o.failingWrite(errAnswerLost, applied, func() {
				o.h.keyVault.SeedSecret(vaultURI(t, testVault), o.b.KeyVaultSecretName, map[string]string{azure.TagAppID: uuid.NewString()})
			})
			if f.err == nil || o.exists(f.key) || o.pending() != 0 || f.checks != bindings.WrittenReads ||
				!strings.Contains(f.message(), "Lookout removed the client secret it had just created") {
				t.Errorf("rotation: %v; in Entra: %v, %d pending, %d checks", f.err, o.exists(f.key), o.pending(), f.checks)
			}
		})
	}
}

// TestDefiniteRefusalRemovesAtOnce covers a write that Key Vault refused, or
// that never reached it: the rotation removes its client secret at once,
// without reading the tags again.
func TestDefiniteRefusalRemovesAtOnce(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]error{
		"403": errVaultForbidden,
		"400": &azure.KeyVaultError{Problem: azure.KeyVaultFailed, Status: http.StatusBadRequest, Err: errors.New("the vault answered 400")},
		"409": &azure.KeyVaultError{Problem: azure.KeyVaultDeletedSecret, Status: http.StatusConflict, Err: errors.New("the vault answered 409")},
		"429": &azure.KeyVaultError{Problem: azure.KeyVaultFailed, Status: http.StatusTooManyRequests, Err: errors.New("the vault answered 429")},
		"401": &azure.KeyVaultError{Problem: azure.KeyVaultConnection, Status: http.StatusUnauthorized, Err: errors.New("the vault answered 401")},
		"no token": &azure.KeyVaultError{Problem: azure.KeyVaultConnection, Connection: azure.ProblemInvalidSecret, Unsent: true,
			Err: errors.New("no token")},
		"unresolvable": &azure.KeyVaultError{Problem: azure.KeyVaultUnreachable, Unsent: true, Err: errors.New("DNS failure")},
		"the fake's":   nil,
	} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			old := o.binding().CurrentClientSecret.KeyId
			if answer == nil {
				vault := vaultURI(t, testVault).Name
				o.h.hooks.beforeSetSecret = func() { o.h.hooks.beforeSetSecret = nil; o.h.keyVault.FailWrites(vault, azure.KeyVaultForbidden) }
				defer o.h.keyVault.FailWrites(vault, "")
			}
			f := o.failingWrite(answer, false, nil)
			m := f.message()
			if f.out != bindings.OutcomeFailed || !strings.HasPrefix(m, "Lookout couldn't write the new client secret to Key Vault.") ||
				!strings.Contains(m, "Lookout removed the client secret it had just created, and tries again.") || strings.Contains(m, "didn't say whether") {
				t.Fatalf("rotation: %s, %v", f.out, f.err)
			}
			if o.exists(f.key) || o.pending() != 0 || o.binding().CurrentClientSecret.KeyId != old || f.checks != 0 {
				t.Errorf("in Entra: %v, %d pending, %d checks once it failed", o.exists(f.key), o.pending(), f.checks)
			}
		})
	}
}

// TestDefiniteRefusalAfterAnotherTookOver covers a refused write whose rotation
// lost its lease meanwhile: it leaves its client secret, which the other
// rotation tracks, and says so truly.
func TestDefiniteRefusalAfterAnotherTookOver(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	f := o.failingWrite(errVaultForbidden, false, func() {
		o.h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now()`)
	})
	if !o.exists(f.key) || o.pending() != 1 || f.checks != 0 ||
		!strings.Contains(f.err.Error(), "as it couldn't make sure that no other rotation of this binding tracks it") || strings.Contains(f.err.Error(), "Key Vault may have it") {
		t.Errorf("in Entra: %v, %d pending; rotation: %v", o.exists(f.key), o.pending(), f.err)
	}
}

// TestAmbiguousWriteTagsUnreadable covers an ambiguous write after which
// Lookout can't read the tags: it leaves its client secret in Entra, pending,
// so that the next rotation records it as current if Key Vault has it, once it
// surely isn't being removed, or tracks it as superseded.
func TestAmbiguousWriteTagsUnreadable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what    string
		applied bool
		// later is whether the next rotation runs once the failed one
		// surely ended, rather than as its retry does.
		later bool
	}{
		{"made, and the retry", true, false},
		{"made, and a later rotation", true, true},
		{"not made, and the retry", false, false},
		{"not made, and a later rotation", false, true},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			old := o.binding().CurrentClientSecret.KeyId
			vault := vaultURI(t, testVault).Name
			f := o.failingWrite(errAnswerLost, tc.applied, func() { h.keyVault.FailVault(vault, azure.KeyVaultUnreachable) })
			h.keyVault.FailVault(vault, "")
			m := f.message()
			if f.out != bindings.OutcomeFailed || !strings.Contains(m, "Lookout couldn't read the Key Vault secret's tags to find out") ||
				!strings.Contains(m, "left the client secret it had just created (key ID "+f.key.String()+") in Entra") || strings.Contains(m, "removed") {
				t.Fatalf("rotation: %s, %v", f.out, f.err)
			}
			if !o.exists(f.key) || o.pending() != 1 || o.recorded(f.key) || o.binding().CurrentClientSecret.KeyId != old || f.checks != bindings.WrittenReads {
				t.Fatalf("in Entra: %v, %d pending, recorded: %v, %d checks", o.exists(f.key), o.pending(), o.recorded(f.key), f.checks)
			}
			o.noValues(f.err.Error())
			if tc.later {
				o.later(crashedFor)
			}
			added := o.added()
			o.next(bindings.OutcomeRotated)
			b := o.binding()
			current := tc.applied && tc.later
			if o.recorded(f.key) != current || o.supersedes(f.key) == current || (o.added() == added) != current || !o.exists(f.key) || o.pending() != 0 {
				t.Errorf("recorded: %v, superseded: %v, %d created, binding %+v", o.recorded(f.key), o.supersedes(f.key), o.added()-added, b)
			}
			if !o.supersedes(old) || b.State != api.Active || o.leftover() != 0 {
				t.Errorf("binding %+v, left over %d", b, o.leftover())
			}
		})
	}
}

// TestAmbiguousWriteListedLate covers a write that Key Vault made, and lists
// only some reads later: the rotation finds it while it reads, and records it.
// Listed later than that, it's removed as unwritten, and applications that read
// the Key Vault secret meanwhile are refused until the next rotation, which
// follows at once, replaces it: that's what's left, as Key Vault can't be asked
// whether a write is still to be listed.
func TestAmbiguousWriteListedLate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what  string
		lag   int
		found bool
	}{
		{"on the last read", bindings.WrittenReads - 1, true},
		{"after every read", bindings.WrittenReads, false},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			f := o.failingWrite(errAnswerLost, true, func() {
				o.h.keyVault.LagListing(vaultURI(t, testVault), o.b.KeyVaultSecretName, o.versions()-1, tc.lag)
			})
			if (f.err == nil) != tc.found || o.recorded(f.key) != tc.found || o.exists(f.key) != tc.found || f.checks != bindings.WrittenReads {
				t.Fatalf("rotation: %s, %v; recorded: %v, in Entra: %v, %d checks", f.out, f.err, o.recorded(f.key), o.exists(f.key), f.checks)
			}
			if tc.found {
				return
			}
			o.next(bindings.OutcomeRotated)
			if b := o.binding(); b.CurrentClientSecret.KeyId == f.key || b.State != api.Active || !o.exists(b.CurrentClientSecret.KeyId) {
				t.Errorf("binding %+v", b)
			}
		})
	}
}

// TestAmbiguousWriteTwoWorkers covers another worker's job for the binding
// while a rotation reads the tags after an ambiguous write: it skips, as the
// lease is held, unless the rotation stalls past its lease. Then the other
// records the client secret, and the stalled rotation records nothing twice.
func TestAmbiguousWriteTwoWorkers(t *testing.T) {
	t.Parallel()
	for what, stalls := range map[string]bool{"while it reads": false, "once it stalls past its lease": true} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			f := o.failingWrite(errAnswerLost, true, func() {
				h.hooks.afterCheck = func() {
					h.hooks.afterCheck = nil
					want := bindings.OutcomeSkipped
					if stalls {
						o.later(bindings.LeaseTimeout(propagationWait) + time.Minute)
						want = bindings.OutcomeRotated
					}
					if out, err := h.rotator.Rotate(t.Context(), o.b.Id); out != want || err != nil {
						t.Errorf("the other worker's rotation: %s, %v; want %s", out, err, want)
					}
				}
			})
			if f.out != bindings.OutcomeRotated || f.err != nil || o.binding().CurrentClientSecret.KeyId != f.key || !o.exists(f.key) || o.leftover() != 0 {
				t.Errorf("rotation: %s, %v; binding %+v, left over %d", f.out, f.err, o.binding(), o.leftover())
			}
			if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND details->>'newKeyId' = $2`, string(audit.BindingRotated), f.key.String()); n != 1 {
				t.Errorf("recorded %d times", n)
			}
		})
	}
}

// TestAmbiguousWriteCrash covers a worker that dies as it reads the tags after
// an ambiguous write: the client secret stays pending, and the next rotation
// records it as current if Key Vault has it, or tracks it as superseded.
func TestAmbiguousWriteCrash(t *testing.T) {
	t.Parallel()
	for what, applied := range map[string]bool{"made": true, "not made": false} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			type died struct{}
			var key uuid.UUID
			func() {
				defer func() {
					if r := recover(); r != any(died{}) {
						t.Fatalf("the rotation didn't die: %v", r)
					}
				}()
				o.failingWrite(errAnswerLost, applied, func() {
					_ = h.pool.QueryRow(t.Context(), `SELECT key_id FROM rotation_pending_client_secrets`).Scan(&key)
					h.hooks.beforeCheck = func(context.Context) { h.hooks.beforeCheck = nil; panic(died{}) }
				})
			}()
			if !o.exists(key) || o.pending() != 1 {
				t.Fatalf("in Entra: %v, %d pending", o.exists(key), o.pending())
			}
			o.later(crashedFor)
			added := o.added()
			o.next(bindings.OutcomeRotated)
			if o.recorded(key) != applied || o.supersedes(key) == applied || (o.added() == added) != applied || o.leftover() != 0 {
				t.Errorf("recorded: %v, superseded: %v, %d created, left over %d", o.recorded(key), o.supersedes(key), o.added()-added, o.leftover())
			}
		})
	}
}

// TestAmbiguousWriteWithWriteNow covers an ambiguous write of a rotation that
// someone asked to write without waiting: found, it's recorded with who asked,
// as any rotation is. Not found and kept pending, the request was for it, so
// the next rotation waits.
func TestAmbiguousWriteWithWriteNow(t *testing.T) {
	t.Parallel()
	asks := func(o *waitingOrg) {
		o.during = func(poll func() bool) bool {
			wantStatus(o.h.t, o.writeNow(o.avery), http.StatusAccepted)
			return poll()
		}
	}
	t.Run("found", func(t *testing.T) {
		parallel(t)
		o := newWrittenOrg(t)
		asks(o)
		f := o.failingWrite(errAnswerLost, true, nil)
		if f.err != nil || !o.recorded(f.key) || o.leftover() != 0 {
			t.Fatalf("rotation: %v, left over %d", f.err, o.leftover())
		}
		if d := o.rotated(); d["writeNowBy"] != o.avery.accountID.String() || d["writeNowAt"] == nil {
			t.Errorf("Rotated says %v", d)
		}
	})
	t.Run("kept pending", func(t *testing.T) {
		parallel(t)
		o := newWrittenOrg(t)
		asks(o)
		vault := vaultURI(t, testVault).Name
		f := o.failingWrite(errAnswerLost, false, func() { o.h.keyVault.FailVault(vault, azure.KeyVaultUnreachable) })
		o.h.keyVault.FailVault(vault, "")
		if f.err == nil || o.pending() != 1 || o.leftover() != 1 {
			t.Fatalf("rotation: %v, %d pending, left over %d", f.err, o.pending(), o.leftover())
		}
		o.during, o.waits = nil, nil
		o.later(crashedFor)
		o.next(bindings.OutcomeRotated)
		if len(o.waits) != 1 || o.waits[0] != propagationWait || o.rotated()["waited"] != true {
			t.Errorf("the next rotation waited %v; Rotated says %v", o.waits, o.rotated())
		}
	})
}

// TestAmbiguousWriteLastReadDecides covers reads after an ambiguous write that
// disagree: the last one decides, as the one that says the most.
func TestAmbiguousWriteLastReadDecides(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what string
		// failsFirst is whether the reads fail but the last, rather than the
		// last alone.
		failsFirst bool
	}{
		{"missing, then unreadable", false},
		{"unreadable, then missing", true},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			h := o.h
			vault := vaultURI(t, testVault).Name
			f := o.failingWrite(errAnswerLost, false, func() {
				reads := 0
				if tc.failsFirst {
					h.keyVault.FailVault(vault, azure.KeyVaultUnreachable)
				}
				h.hooks.beforeCheck = func(context.Context) {
					if reads++; reads < bindings.WrittenReads {
						return
					}
					h.hooks.beforeCheck = nil
					if tc.failsFirst {
						h.keyVault.FailVault(vault, "")
					} else {
						h.keyVault.FailVault(vault, azure.KeyVaultUnreachable)
					}
				}
			})
			h.keyVault.FailVault(vault, "")
			if f.err == nil || f.checks != bindings.WrittenReads || o.exists(f.key) == tc.failsFirst || o.pending() == 1 == tc.failsFirst ||
				strings.Contains(f.message(), "couldn't read the Key Vault secret's tags") == tc.failsFirst {
				t.Errorf("rotation: %v; in Entra: %v, %d pending, %d checks", f.err, o.exists(f.key), o.pending(), f.checks)
			}
		})
	}
}

// TestAmbiguousWriteAsTheJobStops covers a job that's stopped as it writes:
// the reads go on regardless, so a write Key Vault made is recorded. One the
// reads don't find may still be applied, so its client secret stays in Entra,
// pending, and the rotation is interrupted rather than failed: the next one
// records it as current if Key Vault has it, or tracks it as superseded.
func TestAmbiguousWriteAsTheJobStops(t *testing.T) {
	t.Parallel()
	for what, applied := range map[string]bool{"made": true, "not made": false} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			f := o.failingWriteOf(context.Canceled, applied, nil, true)
			if (f.err == nil) != applied || o.recorded(f.key) != applied || !o.exists(f.key) || o.pending() != map[bool]int{false: 1}[applied] ||
				f.checks != map[bool]int{true: 1, false: bindings.WrittenReads}[applied] {
				t.Errorf("rotation: %s, %v; recorded: %v, in Entra: %v, %d pending, %d checks", f.out, f.err, o.recorded(f.key), o.exists(f.key), o.pending(), f.checks)
			}
			if !applied && (f.out != bindings.OutcomeInterrupted || !errors.Is(f.err, bindings.ErrInterrupted) || o.failures() != 0) {
				t.Errorf("rotation: %s, %v, %d failures audited; want it interrupted, with none", f.out, f.err, o.failures())
			}
		})
	}
}

// TestAmbiguousWriteReadsApart covers a write that Key Vault lists only a while
// after it made it: the reads, RemoveWait apart, find it.
func TestAmbiguousWriteReadsApart(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	gap := 100 * time.Millisecond
	o.h.rotator.RemoveWait = gap
	f := o.failingWrite(errAnswerLost, true, func() {
		o.h.keyVault.LagListingFor(vaultURI(t, testVault), o.b.KeyVaultSecretName, o.versions()-1, time.Duration(bindings.WrittenReads-2)*gap)
	})
	if f.err != nil || !o.recorded(f.key) || f.checks < 2 {
		t.Errorf("rotation: %s, %v; recorded: %v, %d checks", f.out, f.err, o.recorded(f.key), f.checks)
	}
}
