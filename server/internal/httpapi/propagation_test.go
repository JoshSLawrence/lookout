package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/migrations"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rescue"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// propagationWait is the propagation wait these tests' rotations have. None
// of them waits for it: they replace Rotator.Wait.
const propagationWait = 10 * time.Minute

// waitingOrg is a bindingsOrg whose rotations have a propagation wait, and
// whose Payments Team has a binding of HR Portal's client secret to a Key
// Vault secret that has a version.
type waitingOrg struct {
	*bindingsOrg
	// graph records the value of each client secret it creates.
	graph *selfRotationGraph
	// waits are the waits so far.
	waits []time.Duration
	// during, if set, is what happens in a wait, which may poll as a rotation
	// does, and is stopped if it says so. Either way the wait is then over.
	during func(poll func() bool) (stopped bool)
	// outlast makes a wait end as if its context hadn't: they end together.
	outlast bool
	// failPolls makes polls fail, as they do while the database is away.
	failPolls bool
	// revoked are the tables withoutUpdate took UPDATE on.
	revoked []string
	// stopping is closed once the context of the wait in progress ends.
	stopping <-chan struct{}
	// vaultSecrets are the client secrets of the connections the rotator
	// opened Key Vault with.
	vaultSecrets []string
	b            api.RotationBinding
}

// credsVault records the connections Key Vault is opened with.
type credsVault struct {
	azure.KeyVault
	opened func(azure.Credentials)
}

func (v credsVault) Tenant(c azure.Credentials) azure.TenantKeyVault {
	v.opened(c)
	return v.KeyVault.Tenant(c)
}

func newWaitingOrg(t *testing.T) *waitingOrg {
	t.Helper()
	o := &waitingOrg{bindingsOrg: newBindingsOrg(t)}
	h := o.h
	o.graph = &selfRotationGraph{Graph: h.graph}
	h.rotator = o.rotatorWith(propagationWait)
	h.bindings.PropagationWait = propagationWait
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	o.b = decode[api.RotationBinding](t, res)
	if got := o.detail(o.hr.Id).RotationPropagationWaitSeconds; got != int(propagationWait.Seconds()) {
		t.Errorf("the app registration says rotations wait %d seconds", got)
	}
	h.keyVault.SeedSecret(vaultURI(t, testVault), o.b.KeyVaultSecretName, map[string]string{azure.TagAppID: o.hr.AppId.String()})
	return o
}

// rotatorWith is a Rotator with the propagation wait d, whose waits are o's.
func (o *waitingOrg) rotatorWith(d time.Duration) *bindings.Rotator {
	o.h.t.Helper()
	return o.rotatorOn(o.h.pool, d)
}

// rotatorOn is rotatorWith, connecting with pool.
func (o *waitingOrg) rotatorOn(pool *pgxpool.Pool, d time.Duration) *bindings.Rotator {
	o.h.t.Helper()
	return o.rotatorStopping(pool, d, nil)
}

// rotatorStopping is rotatorOn, whose rotations stop once stopping ends, as a
// worker's do once it's told to stop (bindings.RotatorOptions.Stopping).
func (o *waitingOrg) rotatorStopping(pool *pgxpool.Pool, d time.Duration, stopping context.Context) *bindings.Rotator {
	h := o.h
	h.t.Helper()
	r, err := bindings.NewRotator(pool, bindings.RotatorOptions{
		Keys: h.keys, Graph: hookGraph{Graph: o.graph, h: h.hooks}, KeyVault: credsVault{
			KeyVault: hookKeyVault{KeyVault: h.keyVault, h: h.hooks},
			opened:   func(c azure.Credentials) { o.vaultSecrets = append(o.vaultSecrets, c.ClientSecret.Reveal()) },
		},
		Recorder: h.recorder, PublicBaseURL: h.base, PropagationWait: d, Stopping: stopping, Log: logging.New(h.logs, slog.LevelDebug),
	})
	if err != nil {
		h.t.Fatal(err)
	}
	r.RemoveWait = time.Millisecond
	r.Wait = func(ctx context.Context, d time.Duration, poll func(context.Context) bool) (bool, error) {
		o.waits, o.stopping = append(o.waits, d), ctx.Done()
		if end, ok := ctx.Deadline(); !ok || time.Until(end) <= d {
			h.t.Errorf("the rotation has until %s, which leaves no time for a wait of %s", end, d)
		}
		stopped := false
		if o.during != nil {
			stopped = o.during(func() bool {
				if !o.failPolls {
					return poll(ctx)
				}
				away, cancel := context.WithCancel(ctx)
				cancel()
				return poll(away)
			})
		}
		if o.outlast {
			return stopped, nil
		}
		return stopped, ctx.Err()
	}
	return r
}

// requestRotation makes a rotation due, without the API.
func (o *waitingOrg) requestRotation() {
	o.h.t.Helper()
	o.h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, o.b.Id)
}

// rotate makes a rotation due, runs it, and checks what came of it.
func (o *waitingOrg) rotate(want bindings.Outcome) {
	o.h.t.Helper()
	o.requestRotation()
	if out, err := o.h.rotator.Rotate(o.h.t.Context(), o.b.Id); out != want || (err != nil) != (want == bindings.OutcomeFailed || want == bindings.OutcomeInterrupted) {
		o.h.t.Fatalf("rotation: %s, %v; want %s", out, err, want)
	}
}

func (o *waitingOrg) versions() int {
	o.h.t.Helper()
	return len(o.h.keyVault.Versions(vaultURI(o.h.t, testVault), o.b.KeyVaultSecretName))
}

// inEntra counts HR Portal's client secrets in Entra.
func (o *waitingOrg) inEntra() int {
	for _, a := range o.h.graph.Applications(o.contoso) {
		if a.ObjectID == o.hr.ObjectId {
			return len(a.ClientSecrets)
		}
	}
	return -1
}

func (o *waitingOrg) binding() api.RotationBinding {
	o.h.t.Helper()
	return o.detail(o.hr.Id).Bindings[0]
}

func (o *waitingOrg) writeNow(b *browser) *response {
	o.h.t.Helper()
	return o.h.call(b, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/write-now", nil)
}

// rotated is the details of the last Rotated audit entry.
func (o *waitingOrg) rotated() map[string]any {
	t := o.h.t
	t.Helper()
	var raw []byte
	if err := o.h.pool.QueryRow(t.Context(), `SELECT details FROM audit_entries WHERE action = $1 AND target_id = $2 ORDER BY id DESC LIMIT 1`,
		string(audit.BindingRotated), o.b.Id.String()).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// asked counts the audit entries of requests to write without waiting.
func (o *waitingOrg) asked() int {
	o.h.t.Helper()
	return o.h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, string(audit.WriteNowRequested))
}

// leftover counts what a rotation that ended leaves if it doesn't clean up
// after itself: its lease, what it said of its wait and a request to write
// without waiting, and, unless it's kept, a pending client secret.
func (o *waitingOrg) leftover() int {
	o.h.t.Helper()
	return o.h.count(`SELECT (SELECT count(*) FROM rotation_bindings WHERE rotation_lease IS NOT NULL OR rotation_started_at IS NOT NULL
			OR rotation_created_at IS NOT NULL OR rotation_writes_at IS NOT NULL OR rotation_write_now_at IS NOT NULL OR rotation_write_now_by IS NOT NULL
			OR rotation_write_now_used_at IS NOT NULL OR rotation_write_now_used_by IS NOT NULL)
		+ (SELECT count(*) FROM rotation_pending_client_secrets)`)
}

// untold checks that a rotation that ended without an outcome counted as
// neither success nor failure, and told nobody.
func (o *waitingOrg) untold() {
	t := o.h.t
	t.Helper()
	if n := o.h.count(`SELECT count(*) FROM rotation_bindings WHERE consecutive_failures <> 0 OR last_error IS NOT NULL
		OR failing_since IS NOT NULL OR last_attempt_at IS NOT NULL OR last_rotated_at IS NOT NULL`); n != 0 {
		t.Error("the binding counts it as a failure, or a success")
	}
	if n := o.h.count(`SELECT count(*) FROM notification_events WHERE kind IN ('rotated', 'rotation_failed')`); n != 0 {
		t.Errorf("%d notification events", n)
	}
	if n := o.h.count(`SELECT count(*) FROM audit_entries WHERE action IN ($1, $2, $3)`,
		string(audit.BindingRotated), string(audit.RotationFailed), string(audit.RotationRefused)); n != 0 {
		t.Errorf("%d audit entries", n)
	}
}

// TestRotationWaitsBeforeWriting covers a rotation's propagation wait: it
// creates the client secret, and writes nothing to Key Vault until the wait is
// over. Meanwhile the API says so, no database connection is held, and the
// value is nowhere: in no row of any table, job, log line, response or email.
func TestRotationWaitsBeforeWriting(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	before := o.inEntra()
	sw := newLeakSweep(h)
	o.during = func(poll func() bool) bool {
		if n := h.pool.Stat().AcquiredConns(); n != 0 {
			t.Errorf("%d database connections held during the wait", n)
		}
		if poll() {
			t.Error("the wait ended early, though nobody asked for it")
		}
		if o.versions() != 1 || o.inEntra() != before+1 {
			t.Errorf("during the wait: %d versions in Key Vault, %d client secrets in Entra; want 1 and %d", o.versions(), o.inEntra(), before+1)
		}
		r := o.binding().Rotation
		switch {
		case r == nil || r.CreatedAt == nil || r.WritesAt == nil:
			t.Fatalf("rotation = %+v, want one that's waiting", r)
		case r.CreatedAt.Before(r.StartedAt), !r.WritesAt.Equal(r.CreatedAt.Add(propagationWait)), r.WriteNow != nil:
			t.Errorf("rotation = %+v, want it to write %s after it created the client secret, and nobody to have asked", r, propagationWait)
		}
		if c := o.binding().CurrentClientSecret; c == nil || c.KeyId != o.b.CurrentClientSecret.KeyId {
			t.Errorf("current client secret during the wait = %+v, want it unchanged", c)
		}
		for _, path := range []string{appPath(o.hr.Id), "/api/v1/orgs/contoso/audit", "/api/v1/orgs/contoso/app-registrations", appPath(o.hr.Id) + "/activity"} {
			sw.keep(h.get(o.avery.Client, path))
		}
		values := generated(o.graph)
		if len(values) != 1 {
			t.Fatalf("%d values created", len(values))
		}
		h.deliverAll()
		sw.check(values)
		return false
	}
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()

	if len(o.waits) != 1 || o.waits[0] != propagationWait {
		t.Errorf("waits = %v, want one of %s", o.waits, propagationWait)
	}
	if o.versions() != 2 {
		t.Errorf("%d versions in Key Vault after the wait, want 2", o.versions())
	}
	if b := o.binding(); b.Rotation != nil || b.RotationQueued || len(b.SupersededClientSecrets) != 1 {
		t.Errorf("after the rotation: %+v", b)
	}
	d := o.rotated()
	if d["waited"] != true || d["writeNowAt"] != nil || d["writeNowBy"] != nil {
		t.Errorf("Rotated says %v", d)
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
	// And once it's written, only Key Vault has it.
	h.deliverAll()
	sw.keep(h.get(o.avery.Client, appPath(o.hr.Id)))
	sw.check(generated(o.graph))
}

// TestRotationSkipsTheWait covers when a rotation writes at once: nothing can
// be reading the Key Vault secret, or the application is failing or would be
// by the end of the wait, or the wait is off. Each is its own rotation.
func TestRotationSkipsTheWait(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	expires := func(in time.Duration) func() {
		return func() {
			h.exec(`UPDATE binding_client_secrets SET end_at = now() + make_interval(secs => $1) WHERE role = 'current'`, in.Seconds())
		}
	}
	for _, tc := range []struct {
		what  string
		setUp func()
		wait  time.Duration
		waits bool
	}{
		{"the current client secret expires long after", expires(48 * time.Hour), propagationWait, true},
		{"it expires just after the wait and its margin", expires(propagationWait + time.Minute + 30*time.Second), propagationWait, true},
		{"it expires within the margin of the wait", expires(propagationWait + 30*time.Second), propagationWait, false},
		{"it expires during the wait", expires(time.Minute), propagationWait, false},
		{"it has expired", expires(-time.Hour), propagationWait, false},
		{"it never expires", func() { h.exec(`UPDATE binding_client_secrets SET end_at = NULL WHERE role = 'current'`) }, propagationWait, true},
		{"the binding is broken", func() { h.exec(`UPDATE rotation_bindings SET broken_at = now() - interval '1 minute'`) }, propagationWait, false},
		{"the wait is off", func() {}, 0, false},
		{"the Key Vault secret has no version", func() {
			h.exec(`UPDATE rotation_bindings SET key_vault_secret_name = 'brand-new', vault_verified_at = NULL`)
		}, propagationWait, false},
	} {
		o.waits = nil
		h.rotator = o.rotatorWith(tc.wait)
		tc.setUp()
		o.rotate(bindings.OutcomeRotated)
		if got := len(o.waits) == 1; got != tc.waits {
			t.Errorf("%s: waited %v, want %v", tc.what, got, tc.waits)
		}
		if d := o.rotated(); d["waited"] != tc.waits {
			t.Errorf("%s: Rotated says waited: %v", tc.what, d["waited"])
		}
	}
}

// TestInterruptedWait covers a rotation stopped while it waits, or as the wait
// ends, as the worker shuts down: it removes the client secret it created,
// counts as no failure, tells nobody, and is snoozed. A request to write
// without waiting stays, for the rotation that takes its place.
func TestInterruptedWait(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what string
		stop func(o *waitingOrg, cancel context.CancelFunc)
	}{
		{"while it waits", func(o *waitingOrg, cancel context.CancelFunc) {
			o.during = func(func() bool) bool {
				cancel()
				return false
			}
		}},
		{"as the wait ends", func(o *waitingOrg, cancel context.CancelFunc) {
			o.outlast = true
			o.during = func(func() bool) bool {
				cancel()
				return false
			}
		}},
		{"after the wait, before the write", func(o *waitingOrg, cancel context.CancelFunc) {
			o.during = func(func() bool) bool {
				o.h.hooks.beforeCheck = func(context.Context) { cancel() }
				return false
			}
		}},
		{"as it records the client secret", func(o *waitingOrg, cancel context.CancelFunc) {
			o.h.hooks.afterAddPassword = func(string) { cancel() }
		}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newWaitingOrg(t)
			h := o.h
			before := o.inEntra()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			tc.stop(o, cancel)
			o.requestRotation()
			err := (&bindings.RotateWorker{Rotator: h.rotator}).Work(ctx, &river.Job[bindings.RotateArgs]{
				JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: bindings.MaxFailures}, Args: bindings.RotateArgs{BindingID: o.b.Id},
			})
			var snooze *rivertype.JobSnoozeError
			if !errors.As(err, &snooze) || snooze.Duration <= 0 || snooze.Duration > time.Minute {
				t.Fatalf("the job returned %v, want a short snooze", err)
			}
			if o.inEntra() != before || h.graph.PasswordsRemoved(o.contoso) != 1 || o.versions() != 1 {
				t.Errorf("%d client secrets in Entra, want %d; %d removed; %d versions", o.inEntra(), before, h.graph.PasswordsRemoved(o.contoso), o.versions())
			}
			if n := o.leftover(); n != 0 {
				t.Errorf("%d left over", n)
			}
			o.untold()
			if b := o.binding(); b.Rotation != nil || !b.RotationQueued || b.State != api.Active {
				t.Errorf("after the interruption: %+v", b)
			}

			// It's due again, and rotates.
			o.during, o.outlast, h.hooks.beforeCheck, h.hooks.afterAddPassword = nil, false, nil, nil
			o.rotate(bindings.OutcomeRotated)
			if n := len(o.binding().SupersededClientSecrets); n != 1 {
				t.Errorf("%d superseded client secrets, want only the one that was current", n)
			}
		})
	}
}

// TestInterruptedWaitKeepsWriteNow covers a request to write without waiting
// that's made just before the rotation is interrupted: the rotation that takes
// its place honours it, and only that one.
func TestInterruptedWaitKeepsWriteNow(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	o.during = func(func() bool) bool {
		wantStatus(t, o.writeNow(o.blake), http.StatusAccepted)
		cancel()
		return false
	}
	o.requestRotation()
	if out, err := o.h.rotator.Rotate(ctx, o.b.Id); out != bindings.OutcomeInterrupted || !errors.Is(err, bindings.ErrInterrupted) {
		t.Fatalf("%s, %v", out, err)
	}
	o.during, o.waits = nil, nil
	o.rotate(bindings.OutcomeRotated)
	if len(o.waits) != 0 {
		t.Error("the rotation that took its place waited")
	}
	if d := o.rotated(); d["waited"] != false || d["writeNowBy"] != o.blake.accountID.String() {
		t.Errorf("Rotated says %v", d)
	}
	o.rotate(bindings.OutcomeRotated)
	if len(o.waits) != 1 {
		t.Error("the request leaked to a later rotation")
	}

	// One that's no longer due when its job runs again drops the request, so
	// it can't reach a rotation months later.
	o.h.exec(`UPDATE rotation_bindings SET rotation_write_now_at = now(), rotation_requested_at = NULL`)
	if out, err := o.h.rotator.Rotate(t.Context(), o.b.Id); out != bindings.OutcomeSkipped || err != nil {
		t.Fatalf("%s, %v", out, err)
	}
	if n := o.leftover(); n != 0 {
		t.Error("a request with no rotation to apply to stays")
	}
}

// TestInterruptedWaitThatCannotRemove covers a rotation interrupted while
// Entra refuses to remove its client secret: it stays tracked as pending, its
// lease ends, and the next rotation that succeeds tracks it as superseded.
func TestInterruptedWaitThatCannotRemove(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	o.during = func(func() bool) bool {
		o.h.graph.FailNextRemovePasswords(o.contoso, 10)
		cancel()
		return false
	}
	o.requestRotation()
	if out, _ := o.h.rotator.Rotate(ctx, o.b.Id); out != bindings.OutcomeInterrupted {
		t.Fatal(out)
	}
	if n := o.h.count(`SELECT count(*) FROM rotation_pending_client_secrets`); n != 1 {
		t.Fatalf("%d pending client secrets, want the one Entra wouldn't remove", n)
	}
	var left uuid.UUID
	if err := o.h.pool.QueryRow(t.Context(), `SELECT key_id FROM rotation_pending_client_secrets`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	o.untold()
	o.h.graph.FailNextRemovePasswords(o.contoso, 0)
	o.during = nil
	old := o.binding().CurrentClientSecret.KeyId
	o.rotate(bindings.OutcomeRotated)
	if n := len(o.binding().SupersededClientSecrets); n != 2 || o.leftover() != 0 {
		t.Errorf("%d superseded client secrets, want the old current one and the one left in Entra; %d left over", n, o.leftover())
	}
	// The one left in Entra is marked as left by an interrupted rotation: it
	// was interrupted in its wait, before it was sent to Key Vault. The one it
	// replaced was current, so it isn't.
	if m := markedOf(t, o.binding()); !slices.Equal(m, []uuid.UUID{left}) {
		t.Errorf("marked as left by an interrupted rotation: %v, of %v; want only %s, left in Entra (%s was current)",
			m, keysOf(o.binding().SupersededClientSecrets), left, old)
	}
}

// TestWorkerShutdownDuringTheWait covers a worker told to stop, as a signal
// stops `lookout worker`, while a rotation waits: with the worker's own soft stop
// timeout, the wait ends at once, rather than when River cancels the jobs still
// running, so the worker stops within seconds. The client secret is gone from
// Entra, nothing counts as a failure, and River has the job scheduled again,
// with no attempt counted. The next worker's rotation then goes through.
func TestWorkerShutdownDuringTheWait(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	before := o.inEntra()
	waiting := make(chan struct{})
	o.during = func(func() bool) bool {
		close(waiting)
		<-o.stopping
		return false
	}
	w := o.startWorker(worker.SoftStopTimeout)
	o.rotateOnWorker()
	select {
	case <-waiting:
	case <-time.After(20 * time.Second):
		t.Fatal("the rotation never waited")
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = 'rotate_binding' AND queue = 'rotations' AND state = 'running'`); n != 1 {
		t.Errorf("%d rotations running on their queue", n)
	}
	// Well within the soft stop timeout: it's the signal that ends the wait.
	if took := w.stop(); took > 15*time.Second {
		t.Errorf("the worker took %s to stop: the wait didn't end when it was told to stop", took)
	}
	if o.inEntra() != before || o.versions() != 1 {
		t.Errorf("%d client secrets in Entra, want %d; %d versions in Key Vault", o.inEntra(), before, o.versions())
	}
	if state, again := o.rotationJob(); !again {
		t.Errorf("the job is %s, not waiting to run again soon with no attempt counted", state)
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
	o.untold()
	o.during = nil
	o.nextWorker()
	if o.versions() != 2 || o.leftover() != 0 || o.failures() != 0 {
		t.Errorf("after the next worker: %d versions, %d left over, %d failures; want it rotated", o.versions(), o.leftover(), o.failures())
	}
}

// TestWriteNow covers someone asking for a waiting rotation to write its value
// now: it does, once, saying who asked. Asking twice, by two people, is one
// request.
func TestWriteNow(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	o.during = func(poll func() bool) bool {
		res := o.writeNow(o.blake)
		wantStatus(t, res, http.StatusAccepted)
		r := decode[api.RotationBinding](t, res).Rotation
		if r == nil || r.WriteNow == nil || r.WriteNow.By == nil || r.WriteNow.By.Id != o.blake.accountID || r.WriteNow.By.DisplayName == "" {
			t.Fatalf("rotation = %+v, want Blake to have asked", r)
		}
		wantStatus(t, o.writeNow(o.avery), http.StatusAccepted)
		if r := o.binding().Rotation; r.WriteNow.By.Id != o.blake.accountID {
			t.Errorf("the second request replaced the first: %+v", r.WriteNow)
		}
		return poll()
	}
	o.rotate(bindings.OutcomeRotated)
	if o.versions() != 2 || o.asked() != 1 {
		t.Errorf("%d versions, %d audited requests; want 2 and 1", o.versions(), o.asked())
	}
	d := o.rotated()
	if d["waited"] != true || d["writeNowBy"] != o.blake.accountID.String() || d["writeNowAt"] == nil {
		t.Errorf("Rotated says %v", d)
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
	var details string
	if err := o.h.pool.QueryRow(t.Context(), `SELECT details::text FROM audit_entries WHERE action = $1 AND acting_role = 'team_owner'`, string(audit.WriteNowRequested)).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, `"waiting": true`) || !strings.Contains(details, o.b.KeyVaultSecretName) {
		t.Errorf("the request's details = %s", details)
	}
	// Nothing to hurry any more, and the next rotation waits.
	wantError(t, o.writeNow(o.blake), http.StatusConflict, "not_waiting")
	o.during, o.waits = nil, nil
	o.rotate(bindings.OutcomeRotated)
	if len(o.waits) != 1 {
		t.Error("the request leaked to the next rotation")
	}
}

// TestWriteNowWhenNothingWaits covers asking with nothing to hurry, at each
// moment of a rotation but its wait.
func TestWriteNowWhenNothingWaits(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	refused := func(when string) {
		t.Helper()
		res := o.writeNow(o.blake)
		if res.StatusCode != http.StatusConflict || decode[api.Error](t, res).Code != "not_waiting" {
			t.Errorf("%s: %d %s", when, res.StatusCode, res.Body)
		}
	}
	refused("with no rotation")
	o.requestRotation()
	refused("with one queued")

	checks := 0
	h.hooks.afterCheck = func() {
		if checks++; checks == 1 {
			refused("before it has created a client secret")
			if r := o.binding().Rotation; r == nil || r.CreatedAt != nil || r.WritesAt != nil {
				t.Errorf("rotation = %+v, want it to have created nothing", r)
			}
		}
	}
	h.hooks.afterAddPassword = func(string) { refused("before it has recorded one") }
	h.hooks.beforeSetSecret = func() {
		refused("as it writes")
		if r := o.binding().Rotation; r == nil || r.CreatedAt == nil || r.WritesAt != nil {
			t.Errorf("rotation = %+v, want it to be writing", r)
		}
	}
	o.rotate(bindings.OutcomeRotated)
	h.hooks.afterCheck, h.hooks.afterAddPassword, h.hooks.beforeSetSecret = nil, nil, nil
	refused("after it")

	// A cleanup holds the same lease, and an interrupted rotation's is only
	// left behind.
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now()`)
	refused("during a cleanup")
	if r := o.binding().Rotation; r != nil {
		t.Errorf("a cleanup shows as a rotation: %+v", r)
	}
	h.exec(`UPDATE rotation_bindings SET rotation_attempt_name = 'x', rotation_attempt_end = now(), rotation_created_at = now(), rotation_writes_at = now(),
		rotation_started_at = now() - make_interval(secs => $1), rotation_lease_secs = $2`,
		(bindings.LeaseTimeout(propagationWait) + time.Minute).Seconds(), bindings.LeaseSecs(propagationWait))
	refused("once a crashed rotation's lease has expired")
	if n := o.asked(); n != 0 {
		t.Errorf("%d refused requests audited", n)
	}
}

// TestWriteNowAsTheWaitEnds covers a request made after the rotation last
// looked for one, as the wait ends by itself: it came too late to hurry the
// rotation, which waited its whole wait, so neither the binding, as it
// writes, nor its Rotated entry says that the write was hurried as Blake
// asked, and there's nothing left to hurry (#346). The value is written once,
// and the request goes no further.
func TestWriteNowAsTheWaitEnds(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	o.during = func(poll func() bool) bool {
		if poll() {
			t.Error("the wait ended early")
		}
		wantStatus(t, o.writeNow(o.blake), http.StatusAccepted)
		return false
	}
	o.h.hooks.beforeSetSecret = func() {
		if r := o.binding().Rotation; r == nil || r.CreatedAt == nil || r.WritesAt != nil || r.WriteNow != nil {
			t.Errorf("the rotation writing is %+v, want it to say that nobody hurried it", r)
		}
		res := o.writeNow(o.blake)
		wantStatus(t, res, http.StatusConflict)
		if e := decode[api.Error](t, res); e.Code != "not_waiting" || !strings.Contains(e.Message, "it's writing the client secret now") {
			t.Errorf("Write now as it writes: %s %q, want not_waiting, saying it's writing", e.Code, e.Message)
		}
	}
	o.rotate(bindings.OutcomeRotated)
	o.h.hooks.beforeSetSecret = nil
	if o.versions() != 2 || o.leftover() != 0 || o.asked() != 1 {
		t.Errorf("%d versions, %d left over, %d asked", o.versions(), o.leftover(), o.asked())
	}
	if d := o.rotated(); d["waited"] != true || d["writeNowAt"] != nil || d["writeNowBy"] != nil {
		t.Errorf("Rotated says %v", d)
	}
	o.during, o.waits = nil, nil
	o.rotate(bindings.OutcomeRotated)
	if len(o.waits) != 1 {
		t.Error("the request leaked to the next rotation")
	}
}

// TestLateWriteNowThenInterrupted covers Write now pressed after the rotation
// last looked for a request, which is then interrupted before it writes: the
// request was for it, so the rotation that takes its place honours it, and
// says so.
func TestLateWriteNowThenInterrupted(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	o.during = func(poll func() bool) bool {
		if poll() {
			t.Error("the wait ended early")
		}
		wantStatus(t, o.writeNow(o.blake), http.StatusAccepted)
		o.h.hooks.beforeCheck = func(context.Context) { cancel() }
		return false
	}
	o.requestRotation()
	if out, err := o.h.rotator.Rotate(ctx, o.b.Id); out != bindings.OutcomeInterrupted || !errors.Is(err, bindings.ErrInterrupted) {
		t.Fatalf("%s, %v", out, err)
	}
	o.during, o.waits, o.h.hooks.beforeCheck = nil, nil, nil
	o.rotate(bindings.OutcomeRotated)
	if d := o.rotated(); len(o.waits) != 0 || d["waited"] != false || d["writeNowBy"] != o.blake.accountID.String() {
		t.Errorf("the rotation that took its place waited %v; Rotated says %v", o.waits, d)
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
}

// TestForcedWithWriteNowAfterALateWriteNow covers Force rotation with Write
// now while a rotation writes for no request, though Avery pressed Write now
// after it last looked for one: Avery's came too late, and was for the
// rotation writing, so Blake's is recorded, for the rotation forced, which
// doesn't wait.
func TestForcedWithWriteNowAfterALateWriteNow(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	o.during = func(poll func() bool) bool {
		if poll() {
			t.Error("the wait ended early")
		}
		wantStatus(t, o.writeNow(o.avery), http.StatusAccepted)
		return false
	}
	asked := o.asked()
	o.h.hooks.beforeSetSecret = func() {
		o.h.hooks.beforeSetSecret = nil
		o.forceWriteNow(o.blake)
	}
	o.rotate(bindings.OutcomeRotated)
	if n := o.asked() - asked; n != 2 {
		t.Errorf("%d requests audited, want Avery's and Blake's", n)
	}
	if d := o.rotated(); len(o.waits) != 1 || d["writeNowBy"] != nil {
		t.Errorf("the rotation that wrote waited %v; Rotated says %v", o.waits, d)
	}
	o.during, o.waits = nil, nil
	o.next(bindings.OutcomeRotated)
	if d := o.rotated(); len(o.waits) != 0 || d["writeNowBy"] != o.blake.accountID.String() || d["forced"] != true {
		t.Errorf("the forced rotation waited %v; Rotated says %v", o.waits, d)
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
}

// TestWriteNowAfterAMoveIsForTheRotationWriting covers a binding moved while
// a rotation that Avery hurried writes, which withdraws her request, and Blake
// pressing Write now then: the rotation writing still says it's hurried, so
// his request is accepted, but it's no Force rotation with Write now
// (rotation_write_now_forced), so it ends with that rotation, and the rotation
// the move asked for waits.
func TestWriteNowAfterAMoveIsForTheRotationWriting(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	// Something reads the Key Vault secret it moves to, so its rotation waits.
	o.h.keyVault.SeedSecret(vaultURI(t, testVault), movedName, map[string]string{azure.TagAppID: o.hr.AppId.String()})
	o.during = func(poll func() bool) bool {
		wantStatus(t, o.writeNow(o.avery), http.StatusAccepted)
		return poll()
	}
	o.h.hooks.beforeSetSecret = func() {
		o.h.hooks.beforeSetSecret = nil
		wantStatus(t, o.h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, o.b.Id),
			api.UpdateRotationBindingRequest{VaultUri: new(testVault), KeyVaultSecretName: movedName, Schedule: o.b.Schedule}), http.StatusOK)
		if n := o.h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_write_now_at IS NULL`); n != 1 {
			t.Error("the move didn't withdraw Avery's request")
		}
		wantStatus(t, o.writeNow(o.blake), http.StatusAccepted)
		if n := o.h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_write_now_by = $1 AND NOT rotation_write_now_forced`, o.blake.accountID); n != 1 {
			t.Error("Blake's request isn't recorded as Write now")
		}
	}
	o.rotate(bindings.OutcomeRotated)
	if o.h.hooks.beforeSetSecret != nil {
		t.Fatal("it didn't write")
	}
	if d := o.rotated(); d["writeNowBy"] != o.avery.accountID.String() {
		t.Errorf("Rotated says %v", d)
	}
	if !o.binding().RotationQueued {
		t.Fatal("the rotation the move asked for isn't")
	}
	o.during, o.waits = nil, nil
	o.next(bindings.OutcomeRotated)
	if d := o.rotated(); len(o.waits) != 1 || d["writeNowBy"] != nil || d["keyVaultSecretName"] != movedName {
		t.Errorf("the rotation the move asked for waited %v; Rotated says %v", o.waits, d)
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
}

// TestLateWriteNowIsNotForAPlainForce covers a rotation forced without Write
// now while another waits, and Write now pressed after that one last looked
// for a request, as its wait ends by itself: the request was for the one
// waiting, which wrote, and the forced rotation, which nobody asked to hurry,
// waits.
func TestLateWriteNowIsNotForAPlainForce(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	o.during = func(poll func() bool) bool {
		if poll() {
			t.Error("the wait ended early")
		}
		o.forceRotation(o.hr.Id, o.b.Id)
		wantStatus(t, o.writeNow(o.avery), http.StatusAccepted)
		return false
	}
	o.rotate(bindings.OutcomeRotated)
	o.during, o.waits = nil, nil
	o.next(bindings.OutcomeRotated)
	if d := o.rotated(); len(o.waits) != 1 || d["writeNowBy"] != nil || d["forced"] != true {
		t.Errorf("forced without Write now, it waited %v; Rotated says %v", o.waits, d)
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
}

// TestForcedWithWriteNowAsTheWaitEnds covers Force rotation with Write now
// after the rotation last looked for a request, as its wait ends by itself:
// that rotation went by none, and the forced one, which the request is for,
// doesn't wait.
func TestForcedWithWriteNowAsTheWaitEnds(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	o.during = func(poll func() bool) bool {
		if poll() {
			t.Error("the wait ended early")
		}
		o.forceWriteNow(o.blake)
		return false
	}
	o.h.hooks.beforeSetSecret = func() {
		o.h.hooks.beforeSetSecret = nil
		if r := o.binding().Rotation; r == nil || r.WriteNow != nil {
			t.Errorf("the rotation writing is %+v, want it to have gone by no request", r)
		}
	}
	o.rotate(bindings.OutcomeRotated)
	if d := o.rotated(); len(o.waits) != 1 || d["writeNowBy"] != nil {
		t.Errorf("the rotation waited %v; Rotated says %v", o.waits, d)
	}
	if !o.binding().RotationQueued {
		t.Fatal("the forced rotation isn't still asked for")
	}
	o.during, o.waits = nil, nil
	o.next(bindings.OutcomeRotated)
	if d := o.rotated(); len(o.waits) != 0 || d["writeNowBy"] != o.blake.accountID.String() || d["forced"] != true {
		t.Errorf("the forced rotation waited %v; Rotated says %v", o.waits, d)
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
}

// TestForceRotationWriteNow covers forcing a rotation that must not wait: it
// doesn't, and that's audited once with the forced rotation. No body, or false,
// waits.
func TestForceRotationWriteNow(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	force := func(body any) api.RotationBinding {
		t.Helper()
		res := o.h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", body)
		wantStatus(t, res, http.StatusAccepted)
		return decode[api.RotationBinding](t, res)
	}
	if b := force(api.ForceRotationRequest{WriteNow: new(true)}); !b.RotationQueued || b.Rotation != nil {
		t.Errorf("binding = %+v, want a rotation queued and none in progress", b)
	}
	force(api.ForceRotationRequest{WriteNow: new(true)})
	if n := o.asked(); n != 1 {
		t.Errorf("%d requests audited, want 1", n)
	}
	o.mustRotate()
	if d := o.rotated(); len(o.waits) != 0 || d["waited"] != false || d["writeNowBy"] != o.blake.accountID.String() || d["forced"] != true {
		t.Errorf("waits %v; Rotated says %v", o.waits, d)
	}
	if n := o.leftover(); n != 0 {
		t.Errorf("%d left over", n)
	}
	var waiting bool
	if err := o.h.pool.QueryRow(t.Context(), `SELECT (details->>'waiting')::boolean FROM audit_entries WHERE action = $1`, string(audit.WriteNowRequested)).Scan(&waiting); err != nil || waiting {
		t.Errorf("waiting = %v, %v", waiting, err)
	}
	for i, body := range []any{nil, api.ForceRotationRequest{}, api.ForceRotationRequest{WriteNow: new(false)}} {
		o.waits = nil
		force(body)
		o.mustRotate()
		if len(o.waits) != 1 {
			t.Errorf("body %d: it didn't wait", i)
		}
	}
	// Forced while a rotation waits, it applies to that one.
	o.waits = nil
	o.during = func(poll func() bool) bool {
		force(api.ForceRotationRequest{WriteNow: new(true)})
		o.during = nil
		return poll()
	}
	o.rotate(bindings.OutcomeRotated)
	if n := o.h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_write_now_at IS NULL AND rotation_requested_at IS NOT NULL`); n != 1 {
		t.Error("the rotation asked for meanwhile isn't still asked for, or kept the request")
	}
}

// TestForceRotationWriteNowWhileOneWrites covers Force rotation with Write now
// while another rotation writes to Key Vault, its wait over or skipped: that
// one ends with the request it went by, if any, which is still the one the
// binding says it's writing for, and the forced one, which Blake's request is
// for, doesn't wait. That holds if the write fails. Write now on the one that
// writes for no request answers 409 not_waiting.
func TestForceRotationWriteNowWhileOneWrites(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what  string
		avery bool
		waits int
		fail  bool
	}{
		{"after a full wait", false, 1, false},
		{"after Avery's Write now", true, 1, false},
		{"without a wait", false, 0, false},
		{"after a full wait, when the write fails", false, 1, true},
		{"after Avery's Write now, when the write fails", true, 1, true},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			if tc.waits == 0 {
				o.h.exec(`UPDATE binding_client_secrets SET end_at = now() + interval '1 minute' WHERE role = 'current'`)
			}
			o.requestRotation()
			if tc.avery {
				o.during = func(poll func() bool) bool {
					wantStatus(t, o.writeNow(o.avery), http.StatusAccepted)
					return poll()
				}
			}
			asked := o.asked()
			o.h.hooks.beforeSetSecret = func() {
				o.h.hooks.beforeSetSecret = nil
				o.forceWriteNow(o.blake)
				r := o.binding().Rotation
				switch {
				case r == nil:
					t.Error("no rotation is in progress")
				case !tc.avery && r.WriteNow != nil:
					t.Errorf("the rotation writing says it's for a request to write now, by %+v", r.WriteNow.By)
				case tc.avery && (r.WriteNow == nil || r.WriteNow.By == nil || r.WriteNow.By.Id != o.avery.accountID):
					t.Errorf("the rotation writing says it's for %+v, want Avery's request", r.WriteNow)
				}
				if !tc.avery {
					// It's writing, for no request: Blake's is the forced
					// rotation's, so there's nothing to hurry.
					wantError(t, o.writeNow(o.avery), http.StatusConflict, "not_waiting")
				}
				if tc.fail {
					o.h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultFailed)
				}
			}
			if tc.fail {
				_ = o.nextFails()
				o.h.keyVault.FailWrites(vaultURI(t, testVault).Name, "")
			} else {
				o.next(bindings.OutcomeRotated)
			}
			if o.h.hooks.beforeSetSecret != nil {
				t.Fatal("it didn't write")
			}
			if len(o.waits) != tc.waits {
				t.Errorf("the rotation that wrote waited %v", o.waits)
			}
			if !tc.fail {
				var want any
				if tc.avery {
					want = o.avery.accountID.String()
				}
				if d := o.rotated(); d["writeNowBy"] != want {
					t.Errorf("Rotated says %v", d)
				}
			}
			if n, want := o.asked()-asked, map[bool]int{false: 1, true: 2}[tc.avery]; n != want {
				t.Errorf("%d requests audited, want %d", n, want)
			}
			if b := o.binding(); !b.RotationQueued {
				t.Error("the forced rotation isn't still asked for")
			}
			o.during, o.waits = nil, nil
			o.next(bindings.OutcomeRotated)
			if d := o.rotated(); len(o.waits) != 0 || d["writeNowBy"] != o.blake.accountID.String() || d["forced"] != true {
				t.Errorf("the forced rotation waited %v; Rotated says %v", o.waits, d)
			}
			if n := o.leftover(); n != 0 {
				t.Errorf("%d left over", n)
			}
		})
	}
}

// TestMigrationRecordsTheWriteNowUsed covers migration 00057 on a database
// with a rotation in progress: one past its wait, or that skipped it, went by
// the request there is, as rotations did before, so its outcome still clears
// it; one that hasn't created its client secret, or still waits, hasn't gone
// by one yet.
func TestMigrationRecordsTheWriteNowUsed(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	for _, tc := range []struct {
		what    string
		created bool
		waiting bool
		used    bool
	}{
		{"writing", true, false, true},
		{"waiting", true, true, false},
		{"before it created its client secret", false, false, false},
	} {
		h.migrateTo(56)
		if n := h.count(`SELECT count(*) FROM information_schema.columns
			WHERE table_name = 'rotation_bindings' AND column_name IN ('rotation_write_now_used_at', 'rotation_write_now_used_by')`); n != 0 {
			t.Fatal("the columns are still there after migrating down")
		}
		h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now(),
			rotation_created_at = CASE WHEN $1 THEN now() END, rotation_writes_at = CASE WHEN $2 THEN now() + interval '10 minutes' END,
			rotation_write_now_at = now() - interval '1 minute', rotation_write_now_by = $3`, tc.created, tc.waiting, o.avery.accountID)
		h.migrateToLatest()
		want := 0
		if tc.used {
			want = 1
		}
		if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_write_now_used_at = rotation_write_now_at
			AND rotation_write_now_used_by = rotation_write_now_by`); n != want {
			t.Errorf("%s: %d rotations went by the request, want %d", tc.what, n, want)
		}
		if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_write_now_used_at IS NULL AND rotation_write_now_used_by IS NULL`); n != 1-want {
			t.Errorf("%s: %d rotations went by none, want %d", tc.what, n, 1-want)
		}
	}
}

// TestMigrationRecordsForcedWriteNow covers migration 00060 on a database
// with a rotation in progress: a request that a rotation past its wait didn't
// go by was made since, which only Force rotation with Write now does, so it's
// forced; any other is taken for Write now, for the rotation in progress.
func TestMigrationRecordsForcedWriteNow(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	for _, tc := range []struct {
		what    string
		created bool
		waiting bool
		used    bool
		forced  bool
	}{
		{"writing, for another request", true, false, false, true},
		{"writing, for this request", true, false, true, false},
		{"waiting", true, true, false, false},
		{"before it created its client secret", false, false, false, false},
	} {
		h.migrateTo(58)
		if n := h.count(`SELECT count(*) FROM information_schema.columns
			WHERE table_name = 'rotation_bindings' AND column_name = 'rotation_write_now_forced'`); n != 0 {
			t.Fatal("the column is still there after migrating down")
		}
		h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now(),
			rotation_created_at = CASE WHEN $1 THEN now() END, rotation_writes_at = CASE WHEN $2 THEN now() + interval '10 minutes' END,
			rotation_write_now_at = now() - interval '1 minute', rotation_write_now_by = $3,
			rotation_write_now_used_at = CASE WHEN $4 THEN now() - interval '1 minute' END,
			rotation_write_now_used_by = CASE WHEN $4 THEN $3::uuid END`, tc.created, tc.waiting, o.avery.accountID, tc.used)
		h.migrateToLatest()
		if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_write_now_forced = $1`, tc.forced); n != 1 {
			t.Errorf("%s: the request isn't recorded as forced = %v", tc.what, tc.forced)
		}
	}
}

// TestFailedRotationClearsWriteNow covers a rotation asked to write at once
// that then fails: its retry waits, unless asked again.
func TestFailedRotationClearsWriteNow(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	before := o.inEntra()
	wantStatus(t, o.h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", api.ForceRotationRequest{WriteNow: new(true)}), http.StatusAccepted)
	o.h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultFailed)
	o.rotate(bindings.OutcomeFailed)
	if o.leftover() != 0 || o.inEntra() != before {
		t.Errorf("%d left over, %d client secrets in Entra, want %d", o.leftover(), o.inEntra(), before)
	}
	// A write that fails after the wait is as before: removed, and retried.
	o.rotate(bindings.OutcomeFailed)
	if len(o.waits) != 1 || o.inEntra() != before || o.leftover() != 0 {
		t.Errorf("waits %v, %d client secrets in Entra, want %d", o.waits, o.inEntra(), before)
	}
	if b := o.binding(); b.ConsecutiveFailures != 2 || b.LastError == nil || !strings.Contains(*b.LastError, "removed the client secret it had just created") {
		t.Errorf("binding = %+v", b)
	}
}

// TestForcedWriteNowOutlastsAFailureBeforeTheClientSecret covers a rotation
// forced with Write now that fails before it creates its client secret: it
// went by no request, so its retry, which is the rotation forced, writes
// without waiting, as Blake asked, and nobody has to ask again (#342).
func TestForcedWriteNowOutlastsAFailureBeforeTheClientSecret(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what       string
		fail, heal func(o *waitingOrg)
	}{
		{"the tag check fails", func(o *waitingOrg) {
			o.h.keyVault.FailVault(vaultURI(o.h.t, testVault).Name, azure.KeyVaultFailed)
		}, func(o *waitingOrg) { o.h.keyVault.FailVault(vaultURI(o.h.t, testVault).Name, "") }},
		{"Graph doesn't create it", func(o *waitingOrg) { o.h.graph.FailNextAddPasswords(o.contoso, 1) }, func(*waitingOrg) {}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newWrittenOrg(t)
			added := o.added()
			o.forceWriteNow(o.blake)
			tc.fail(o)
			_ = o.nextFails()
			tc.heal(o)
			if o.added() != added || o.pending() != 0 {
				t.Fatalf("the rotation that failed created %d client secrets, %d pending; want it to have failed before it created one", o.added()-added, o.pending())
			}
			if n := o.h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_write_now_by = $1 AND rotation_requested_at IS NOT NULL`, o.blake.accountID); n != 1 {
				t.Fatal("Blake's request to write now didn't outlast the failure")
			}
			o.waits = nil
			o.next(bindings.OutcomeRotated)
			if d := o.rotated(); len(o.waits) != 0 || d["waited"] != false || d["writeNowBy"] != o.blake.accountID.String() || d["forced"] != true {
				t.Errorf("the retry waited %v; Rotated says %v", o.waits, d)
			}
			if n := o.leftover(); n != 0 {
				t.Errorf("%d left over", n)
			}
			// It was for that rotation only.
			o.rotate(bindings.OutcomeRotated)
			if len(o.waits) != 1 {
				t.Error("the request leaked to a later rotation")
			}
		})
	}
}

// TestWriteNowRefusals covers who may ask, and when: whoever may force a
// rotation, of a binding that isn't paused.
func TestWriteNowRefusals(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	wait := func(then func()) {
		t.Helper()
		o.during = func(func() bool) bool {
			then()
			return false
		}
		o.rotate(bindings.OutcomeRotated)
	}
	wait(func() {
		wantError(t, o.writeNow(o.dana), http.StatusForbidden, "forbidden")
		o.addDana()
		wantError(t, o.writeNow(o.dana), http.StatusForbidden, "forbidden")
		wantError(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, uuid.New())+"/write-now", nil), http.StatusNotFound, "binding_not_found")
		wantError(t, h.call(o.blake, http.MethodPost, bindingPath(o.build.Id, o.b.Id)+"/write-now", nil), http.StatusNotFound, "binding_not_found")
		h.exec(`UPDATE rotation_bindings SET paused_at = now()`)
		wantError(t, o.writeNow(o.blake), http.StatusConflict, "binding_paused")
		h.exec(`UPDATE rotation_bindings SET paused_at = NULL`)
		h.exec(`UPDATE app_registrations SET deleted_in_entra_at = now() WHERE id = $1`, o.hr.Id)
		wantError(t, o.writeNow(o.blake), http.StatusConflict, "deleted_in_entra")
		h.exec(`UPDATE app_registrations SET deleted_in_entra_at = NULL WHERE id = $1`, o.hr.Id)
		if o.asked() != 0 {
			t.Error("a refused request was audited")
		}
		wantStatus(t, o.writeNow(o.avery), http.StatusAccepted)
	})
}

// TestBindingChangedDuringTheWait covers what may change in the minutes a
// rotation waits. If the value is no longer for the binding, or the lease isn't
// the rotation's any more, nothing is written, the client secret goes, and
// it's no failure.
func TestBindingChangedDuringTheWait(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what   string
		change func(o *waitingOrg)
		// early is whether the rotation notices before the wait is over.
		early bool
		// gone is whether the binding, or its lease, is gone.
		gone bool
	}{
		{"paused", func(o *waitingOrg) { o.h.exec(`UPDATE rotation_bindings SET paused_at = now()`) }, true, false},
		{"deleted in Entra, not yet paused", func(o *waitingOrg) {
			o.h.exec(`UPDATE app_registrations SET deleted_in_entra_at = now() WHERE id = $1`, o.hr.Id)
		}, false, false},
		{"moved to another Key Vault secret", func(o *waitingOrg) {
			wantStatus(o.h.t, o.h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, o.b.Id),
				api.UpdateRotationBindingRequest{VaultUri: new(testVault), KeyVaultSecretName: movedName, Schedule: o.b.Schedule}), http.StatusOK)
		}, true, false},
		{"moved to another vault", func(o *waitingOrg) {
			wantStatus(o.h.t, o.h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, o.b.Id),
				api.UpdateRotationBindingRequest{VaultUri: new("https://contoso-other.vault.azure.net/"), KeyVaultSecretName: o.b.KeyVaultSecretName, Schedule: o.b.Schedule}), http.StatusOK)
		}, true, false},
		{"moved onto a Registered vault at the same vault URI", func(o *waitingOrg) {
			v := o.registerOn("Payments production", testVault, entraRef(o.contoso))
			o.h.exec(`UPDATE rotation_bindings SET registered_vault_id = $1`, v.Id)
		}, true, false},
		{"moved to another Entra connection", func(o *waitingOrg) {
			o.h.exec(`UPDATE rotation_bindings SET vault_entra_tenant_id = $1`, o.fabr)
		}, true, false},
		{"moved to a Key Vault connection", func(o *waitingOrg) {
			o.h.exec(`UPDATE rotation_bindings SET vault_key_vault_connection_id = $1`, o.writer(o.contoso).Id)
		}, true, false},
		{"its app registration became the Mail connection's", func(o *waitingOrg) {
			o.h.exec(`UPDATE mail_connections SET client_id = $1`, o.hr.AppId)
		}, false, false},
		{"its app registration became a Key Vault connection's", func(o *waitingOrg) {
			o.h.exec(`UPDATE key_vault_connections SET client_id = $2 WHERE id = $1`, o.writer(o.contoso).Id, o.hr.AppId)
		}, false, false},
		{"its app registration became an Entra connection's", func(o *waitingOrg) {
			o.h.exec(`UPDATE entra_tenants SET client_id = $2 WHERE tenant_id = $1`, o.contoso, o.hr.AppId)
		}, false, false},
		{"claimed by another Team", func(o *waitingOrg) {
			o.h.exec(`UPDATE claims SET team_id = $2 WHERE app_registration_id = $1`, o.hr.Id, o.ops.Id)
		}, false, false},
		{"its claim ended", func(o *waitingOrg) {
			o.h.exec(`DELETE FROM claims WHERE app_registration_id = $1`, o.hr.Id)
		}, false, false},
		{"its client secret is no longer tracked", func(o *waitingOrg) {
			o.h.exec(`DELETE FROM rotation_pending_client_secrets`)
		}, false, false},
		{"deleted", func(o *waitingOrg) { o.h.exec(`DELETE FROM rotation_bindings`) }, true, true},
		{"its lease taken over", func(o *waitingOrg) {
			o.h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid()`)
		}, true, true},
		{"its lease expired", func(o *waitingOrg) {
			o.h.exec(`UPDATE rotation_bindings SET rotation_started_at = now() - make_interval(secs => $1)`,
				(bindings.LeaseTimeout(propagationWait) + time.Second).Seconds())
		}, false, true},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newWaitingOrg(t)
			h := o.h
			before := o.inEntra()
			o.during = func(poll func() bool) bool {
				// Whoever asks, the request dies with the rotation.
				wantStatus(t, o.writeNow(o.blake), http.StatusAccepted)
				h.exec(`UPDATE rotation_bindings SET rotation_write_now_at = NULL, rotation_write_now_by = NULL`)
				tc.change(o)
				if early := poll(); early != tc.early {
					t.Errorf("the rotation noticed early: %v, want %v", early, tc.early)
				}
				if !tc.gone {
					h.exec(`UPDATE rotation_bindings SET rotation_write_now_at = now(), rotation_write_now_by = $1`, o.blake.accountID)
				}
				return false
			}
			o.rotate(bindings.OutcomeSkipped)
			if len(h.keyVault.AllValues()) != 0 {
				t.Error("it wrote to Key Vault")
			}
			if o.inEntra() != before {
				t.Errorf("%d client secrets in Entra, want %d", o.inEntra(), before)
			}
			o.untold()
			if n := o.leftover(); !tc.gone && n != 0 {
				t.Errorf("%d left over", n)
			}
			if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets`); n != 0 {
				t.Errorf("%d pending client secrets left", n)
			}
		})
	}
}

// TestRotationAfterTheWaitUsesWhatChanged covers changes in the wait that
// don't stop the write: the Entra connection's client secret, such as one it
// rotated itself to, its write access, and a tag something else wrote, which
// stops the rotation as it always does.
func TestRotationAfterTheWaitUsesWhatChanged(t *testing.T) {
	t.Parallel()
	t.Run("the Entra connection's client secret", func(t *testing.T) {
		parallel(t)
		o := newWaitingOrg(t)
		h := o.h
		o.during = func(func() bool) bool {
			h.graph.SetClientSecret(o.contoso, "another-connection-secret")
			wantStatus(t, h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(),
				api.UpdateEntraTenantRequest{ClientSecret: new("another-connection-secret")}), http.StatusOK)
			return false
		}
		o.rotate(bindings.OutcomeRotated)
		if n := len(o.vaultSecrets); n != 2 || o.vaultSecrets[1] != "another-connection-secret" {
			t.Errorf("opened Key Vault %d times, the last not with the client secret the connection has after the wait", n)
		}
	})
	t.Run("the Registered vault's connection", func(t *testing.T) {
		parallel(t)
		o := newWaitingOrg(t)
		h := o.h
		c := o.writer(o.contoso)
		v := o.registerOn("Payments production", testVault, entraRef(o.contoso))
		h.exec(`UPDATE rotation_bindings SET registered_vault_id = $1, vault_entra_tenant_id = NULL, vault_key_vault_connection_id = NULL`, v.Id)
		o.during = func(func() bool) bool {
			wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: keyVaultRef(c.Id)}), http.StatusOK)
			return false
		}
		o.rotate(bindings.OutcomeRotated)
		calls := h.keyVault.Calls()
		if last := calls[len(calls)-1]; !last.Write || last.ClientID != c.ClientId {
			t.Errorf("the last call was %+v, want a write by the connection the vault has after the wait", last)
		}
		if b := o.binding(); b.Warning != nil {
			t.Errorf("the write didn't verify the vault: %s", *b.Warning)
		}
	})
	t.Run("a tag", func(t *testing.T) {
		parallel(t)
		o := newWaitingOrg(t)
		before := o.inEntra()
		o.during = func(func() bool) bool {
			o.h.keyVault.SeedSecret(vaultURI(t, testVault), o.b.KeyVaultSecretName, o.exportTags())
			return false
		}
		o.requestRotation()
		_, err := o.h.rotator.Rotate(t.Context(), o.b.Id)
		o.wantRefused(err, o.b, 2)
		if o.inEntra() != before || o.leftover() != 0 {
			t.Errorf("%d client secrets in Entra, want %d; %d left over", o.inEntra(), before, o.leftover())
		}
	})
	t.Run("write access", func(t *testing.T) {
		parallel(t)
		o := newWaitingOrg(t)
		o.during = func(func() bool) bool {
			o.h.exec(`UPDATE entra_tenants SET write_mode = 'read_only' WHERE tenant_id = $1`, o.contoso)
			return false
		}
		// It couldn't remove the client secret it created, so it writes it.
		o.rotate(bindings.OutcomeRotated)
		if o.versions() != 2 {
			t.Errorf("%d versions", o.versions())
		}
	})
}

// TestMoveWithdrawsWriteNow covers a binding moved while a forced rotation that
// was to write at once is queued: the request was for the vault it had.
func TestMoveWithdrawsWriteNow(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	wantStatus(t, o.h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", api.ForceRotationRequest{WriteNow: new(true)}), http.StatusAccepted)
	wantStatus(t, o.h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, o.b.Id),
		api.UpdateRotationBindingRequest{VaultUri: new(testVault), KeyVaultSecretName: movedName, Schedule: o.b.Schedule}), http.StatusOK)
	if n := o.leftover(); n != 0 {
		t.Error("the request outlived the move")
	}
	// An edit that isn't a move doesn't withdraw it.
	wantStatus(t, o.h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, o.b.Id)+"/rotate", api.ForceRotationRequest{WriteNow: new(true)}), http.StatusAccepted)
	wantStatus(t, o.h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, o.b.Id),
		api.UpdateRotationBindingRequest{VaultUri: new(testVault), KeyVaultSecretName: movedName, Schedule: days{Lifetime: new(90)}.in(o.b.Schedule)}), http.StatusOK)
	if n := o.h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_write_now_at IS NOT NULL`); n != 1 {
		t.Error("an edit that moves nothing withdrew the request")
	}
}

// TestRotationTimeouts covers how long a rotation, its lease and its job may
// last, which the propagation wait decides, and its queue.
func TestRotationTimeouts(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	for _, wait := range []time.Duration{0, 30 * time.Second, propagationWait, 30 * time.Minute} {
		rotate, lease := bindings.RotateTimeout(wait), bindings.LeaseTimeout(wait)
		// Every worker's job has the same timeout, whatever its wait, as
		// River rescues jobs by the leader's: long enough for the longest
		// wait. What the job does ends before its rotation's lease does, by
		// the wait of the worker that ran it, which the lease is taken for:
		// no other takes the lease over meanwhile, whatever its own wait.
		job := (&bindings.RotateWorker{Rotator: o.rotatorWith(wait)}).Timeout(nil)
		if rotate != wait+5*time.Minute || lease != 2*rotate || job != bindings.JobTimeout || job < rotate+bindings.RotateTail+rescue.Margin ||
			rotate+bindings.RotateTail >= lease {
			t.Errorf("wait %s: rotation %s, lease %s, job %s", wait, rotate, lease, job)
		}
	}
	if want := bindings.RotateTimeout(config.MaxPropagationWait) + bindings.RotateTail + rescue.Margin; bindings.JobTimeout != want {
		t.Errorf("a rotation's job may run for %s, want %s", bindings.JobTimeout, want)
	}
	if got := bindings.JobTimeout.String(); got != "39m20s" {
		t.Errorf("a rotation's job may run for %s, want 39m20s", got)
	}
	// What a rotation does after its own deadline, at most: asking for a
	// vault's check, looking for its write, making sure it may remove its
	// client secret, removing it and recording the failure.
	if bindings.RotateTail != 3*time.Minute+20*time.Second {
		t.Errorf("a rotation may go on for %s after its deadline", bindings.RotateTail)
	}
	if q := (bindings.RotateArgs{}).InsertOpts().Queue; q != bindings.QueueRotations || q == river.QueueDefault {
		t.Errorf("rotations run on the queue %q", q)
	}

	// A lease this old was an interrupted rotation's before rotations waited.
	o.h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now() - interval '25 minutes', rotation_lease_secs = $1`,
		bindings.LeaseSecs(propagationWait))
	wantError(t, o.h.release(o.blake, o.hr.Id), http.StatusConflict, "rotation_in_progress")
	o.requestRotation()
	if out, err := o.h.rotator.Rotate(t.Context(), o.b.Id); out != bindings.OutcomeSkipped || err != nil || o.h.graph.PasswordsAdded(o.contoso) != 0 {
		t.Errorf("a second rotation ran while one held its lease: %s, %v", out, err)
	}
	o.h.exec(`UPDATE rotation_bindings SET rotation_started_at = now() - interval '31 minutes'`)
	if out, err := o.h.rotator.Rotate(t.Context(), o.b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Errorf("once the lease expired: %s, %v", out, err)
	}
}

// TestRotationResumesAfterACrashInTheWait covers a worker that stops dead while
// a rotation waits, with a request to write without waiting: once its lease
// expires, the next rotation tracks the client secret as superseded, and
// honours the request.
func TestRotationResumesAfterACrashInTheWait(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	const crash = "crash"
	o.during = func(func() bool) bool {
		wantStatus(t, o.writeNow(o.blake), http.StatusAccepted)
		panic(crash)
	}
	o.requestRotation()
	func() {
		defer func() {
			if r := recover(); r != any(crash) {
				panic(r)
			}
		}()
		_, _ = h.rotator.Rotate(t.Context(), o.b.Id)
	}()
	if b := o.binding(); b.Rotation == nil {
		t.Fatal("the crash left no lease, so the test didn't reach it")
	}
	h.exec(`UPDATE rotation_bindings SET rotation_started_at = now() - make_interval(secs => $1)`, (bindings.LeaseTimeout(propagationWait) + time.Second).Seconds())
	if b := o.binding(); b.Rotation != nil {
		t.Errorf("a crashed rotation still shows: %+v", b.Rotation)
	}
	o.during, o.waits = nil, nil
	o.rotate(bindings.OutcomeRotated)
	b := o.binding()
	if len(o.waits) != 0 || len(b.SupersededClientSecrets) != 2 || o.leftover() != 0 {
		t.Errorf("waits %v, superseded %d, left over %d", o.waits, len(b.SupersededClientSecrets), o.leftover())
	}
}

// TestPollFailuresDoNotEndTheWait covers the database being away for a moment
// while a rotation waits: it waits on, and writes.
func TestPollFailuresDoNotEndTheWait(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	o.failPolls = true
	o.during = func(poll func() bool) bool {
		if poll() {
			t.Error("a poll that failed ended the wait")
		}
		return false
	}
	o.rotate(bindings.OutcomeRotated)
	if o.versions() != 2 {
		t.Errorf("%d versions", o.versions())
	}
}

// TestPropagationWaitPollsCheaply covers what a rotation asks of the database
// while it waits: one read of one row a poll.
func TestPropagationWaitPollsCheaply(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	const polls = 5
	o.during = func(poll func() bool) bool {
		before := o.h.pool.Stat().AcquireCount()
		for range polls {
			poll()
		}
		if n := o.h.pool.Stat().AcquireCount() - before; n != polls {
			t.Errorf("%d polls took %d database connections", polls, n)
		}
		return false
	}
	o.rotate(bindings.OutcomeRotated)
}

// TestShutdownAsItReconnects covers a rotation stopped after its wait, as it
// opens the connections it writes with again: it's interrupted, not failed.
func TestShutdownAsItReconnects(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	before := o.inEntra()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	hook := &queryHook{name: "GetEntraTenant"}
	rotator, err := bindings.NewRotator(o.poolWith(hook), bindings.RotatorOptions{
		Keys: o.h.keys, Graph: o.graph, KeyVault: o.h.keyVault, Recorder: o.h.recorder, PropagationWait: propagationWait,
	})
	if err != nil {
		t.Fatal(err)
	}
	rotator.Wait = func(context.Context, time.Duration, func(context.Context) bool) (bool, error) {
		hook.do = cancel
		return false, nil
	}
	o.requestRotation()
	if out, err := rotator.Rotate(ctx, o.b.Id); out != bindings.OutcomeInterrupted || !errors.Is(err, bindings.ErrInterrupted) {
		t.Errorf("%s, %v", out, err)
	}
	if hook.do != nil {
		t.Fatal("it never read the connection again, so the test didn't reach it")
	}
	if o.inEntra() != before || o.leftover() != 0 || o.versions() != 1 {
		t.Errorf("%d client secrets in Entra, want %d; %d left over", o.inEntra(), before, o.leftover())
	}
	o.untold()
}

// TestRemovalAfterTheWaitUsesTheConnectionAsItIs covers the Entra connection's
// client secret replaced while a rotation waits, whose Key Vault write then
// fails: it removes its client secret from Entra with the new one, as Entra no
// longer accepts the old.
func TestRemovalAfterTheWaitUsesTheConnectionAsItIs(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	before := o.inEntra()
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultFailed)
	o.during = func(func() bool) bool {
		h.graph.SetClientSecret(o.contoso, "another-connection-secret")
		wantStatus(t, h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(),
			api.UpdateEntraTenantRequest{ClientSecret: new("another-connection-secret")}), http.StatusOK)
		return false
	}
	o.rotate(bindings.OutcomeFailed)
	if o.inEntra() != before || o.leftover() != 0 {
		t.Errorf("%d client secrets in Entra, want %d; %d left over", o.inEntra(), before, o.leftover())
	}
}

// TestLeaseTakenOver covers another rotation taking a binding's lease just
// before this one records its client secret, and while it waits: either way it
// removes its client secret, and leaves the other's lease, and what it says of
// its own rotation, alone.
func TestLeaseTakenOver(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what string
		when func(o *waitingOrg, take func())
	}{
		{"before it records its client secret", func(o *waitingOrg, take func()) { o.h.hooks.afterAddPassword = func(string) { take() } }},
		{"while it waits", func(o *waitingOrg, take func()) {
			o.during = func(func() bool) bool { take(); return false }
		}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			parallel(t)
			o := newWaitingOrg(t)
			before, taker := o.inEntra(), uuid.New()
			tc.when(o, func() {
				o.h.exec(`UPDATE rotation_bindings SET rotation_lease = $1, rotation_started_at = now(), rotation_created_at = NULL, rotation_writes_at = NULL`, taker)
			})
			o.rotate(bindings.OutcomeSkipped)
			if n := o.h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_lease = $1 AND rotation_started_at IS NOT NULL
				AND rotation_created_at IS NULL AND rotation_writes_at IS NULL`, taker); n != 1 {
				t.Error("it touched the other rotation's lease")
			}
			if o.inEntra() != before || len(o.h.keyVault.AllValues()) != 0 {
				t.Errorf("%d client secrets in Entra, want %d", o.inEntra(), before)
			}
		})
	}
}

// TestLeaseOutlastsTheWait covers a lease older than rotations took before they
// waited, and younger than they may take now: everything that asks whether a
// binding is rotating says it is. Releasing and rotating are in
// TestRotationTimeouts.
func TestLeaseOutlastsTheWait(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	if old := bindings.LeaseTimeout(0); old >= 25*time.Minute {
		t.Fatalf("a lease of a rotation that doesn't wait lasts %s, so 25 minutes tells nothing", old)
	}
	const aged = `rotation_lease = gen_random_uuid(), rotation_started_at = now() - interval '25 minutes'`
	const free = `rotation_lease = NULL, rotation_started_at = NULL, rotation_attempt_name = NULL, rotation_attempt_end = NULL`
	set := func(columns string) {
		t.Helper()
		h.exec(`UPDATE rotation_bindings SET ` + columns)
	}

	// A rotation whose own lease has got that old still writes.
	o.during = func(func() bool) bool {
		h.exec(`UPDATE rotation_bindings SET rotation_started_at = now() - interval '25 minutes'`)
		return false
	}
	o.rotate(bindings.OutcomeRotated)
	o.during = nil
	b := o.binding()

	// The API shows it.
	set(aged + `, rotation_attempt_name = 'x', rotation_attempt_end = now()`)
	if o.binding().Rotation == nil {
		t.Error("the API doesn't show the rotation")
	}

	// A cleanup waits for it.
	set(free)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/client-secrets/"+b.SupersededClientSecrets[0].KeyId.String()+"/cleanup",
		api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}), http.StatusAccepted)
	set(aged)
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || !res.Busy {
		t.Errorf("cleanup: %+v, %v", res, err)
	}

	// A repair is refused.
	set(`broken_at = now()`)
	wantError(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/repair",
		api.RepairRotationBindingRequest{ClientSecretId: uuid.New()}), http.StatusConflict, "rotation_in_progress")
	set(`broken_at = NULL`)

	// A sync that finds its current client secret gone doesn't break it, nor
	// ask Graph about it; nor if it starts to rotate as Graph is asked.
	set(free)
	o.age(o.hr.Id)
	h.graph.RemoveClientSecretUnreported(o.contoso, o.hr.ObjectId, b.CurrentClientSecret.KeyId)
	h.exec(`DELETE FROM client_secrets WHERE key_id = $1`, b.CurrentClientSecret.KeyId)
	reconcile := func(want api.BindingState, reads int) {
		t.Helper()
		got := 0
		hook := h.hooks.beforeApplication
		h.hooks.beforeApplication = func() {
			got++
			if hook != nil {
				hook()
			}
		}
		if err := h.rotator.Reconcile(t.Context(), o.contoso); err != nil {
			t.Fatal(err)
		}
		h.hooks.beforeApplication = nil
		if state := o.binding().State; state != want || got != reads {
			t.Errorf("the binding is %s after %d reads of Graph, want %s after %d", state, got, want, reads)
		}
	}
	set(aged)
	reconcile(api.Active, 0)
	set(free)
	h.hooks.beforeApplication = func() { set(aged) }
	reconcile(api.Active, 1)
	set(free)
	reconcile(api.Broken, 1)
}

// TestLeaseJudgedByItsOwnLength covers two workers on different waits, as
// while LOOKOUT_ROTATION_PROPAGATION_WAIT changes worker by worker: a rotation
// that waits has its lease for its own wait, and one on a worker with no wait,
// whose own leases are shorter, never takes it over while it's held, nor does
// a cleanup there, and an API with no wait still shows it.
func TestLeaseJudgedByItsOwnLength(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	short := o.rotatorWith(0)
	// Older than a lease of a rotation that doesn't wait, and well within one
	// that does.
	aged := bindings.LeaseTimeout(0) + time.Minute
	if aged >= bindings.LeaseTimeout(propagationWait)-time.Minute {
		t.Fatalf("a lease of %s is as long as one of %s, so this tells nothing", bindings.LeaseTimeout(0), bindings.LeaseTimeout(propagationWait))
	}
	b := o.binding()
	wantStatus(t, h.call(o.blake, http.MethodPost, cleanupPath(o.hr.Id, b.Id, b.SupersededClientSecrets[0].KeyId),
		api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}), http.StatusAccepted)
	added := o.added()
	o.during = func(func() bool) bool {
		if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_lease_secs = $1`, bindings.LeaseSecs(propagationWait)); n != 1 {
			t.Errorf("the lease isn't recorded as lasting %s", bindings.LeaseTimeout(propagationWait))
		}
		h.exec(`UPDATE rotation_bindings SET rotation_started_at = now() - make_interval(secs => $1)`, aged.Seconds())
		if out, err := short.Rotate(t.Context(), o.b.Id); out != bindings.OutcomeSkipped || err != nil {
			t.Errorf("the worker with no wait: %s, %v; want it to leave the lease alone", out, err)
		}
		if res, err := short.Cleanup(t.Context(), o.b.Id); err != nil || !res.Busy {
			t.Errorf("the worker with no wait's cleanup: %+v, %v; want it to wait for the rotation", res, err)
		}
		h.bindings.PropagationWait = 0
		if o.binding().Rotation == nil {
			t.Error("an API with no wait doesn't show the rotation")
		}
		h.bindings.PropagationWait = propagationWait
		return false
	}
	o.rotate(bindings.OutcomeRotated)
	if n := o.added() - added; n != 1 || o.versions() != 3 || o.leftover() != 0 {
		t.Errorf("%d client secrets created, %d versions, %d left over; want only the rotation that waited", n, o.versions(), o.leftover())
	}
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_lease_secs = $1`, bindings.LeaseSecs(config.MaxPropagationWait)); n != 1 {
		t.Error("the lease's length outlived it")
	}
}

// TestMigrationKeepsLeasesForTheLongest covers the migration that records a
// lease's length (00065_rotation_lease_secs.sql) on a database with a lease
// held, whose length nothing recorded: it lasts as long as a lease can, for
// any wait.
func TestMigrationKeepsLeasesForTheLongest(t *testing.T) {
	parallel(t)
	o := newWaitingOrg(t)
	h := o.h
	h.migrateTo(versionBefore(t, "rotation_lease_secs"))
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now() - make_interval(secs => $1)`,
		(bindings.LeaseTimeout(propagationWait) + time.Minute).Seconds())
	h.migrateToLatest()
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_lease_secs = $1`, bindings.LeaseSecs(config.MaxPropagationWait)); n != 1 {
		t.Fatalf("the lease doesn't last %s", bindings.LeaseTimeout(config.MaxPropagationWait))
	}
	o.requestRotation()
	if out, err := h.rotator.Rotate(t.Context(), o.b.Id); out != bindings.OutcomeSkipped || err != nil {
		t.Errorf("a rotation took over a lease older than its own: %s, %v", out, err)
	}
}

// TestWaitOutlastsARefusedClientSecret covers the Entra connection rotating its
// own client secret while a binding's rotation waits, to one that Entra doesn't
// accept everywhere yet: the rotation goes on with the previous one
// (ADR-0014), for the vault it writes to and for Graph, where it removes the
// client secret it created if the write fails.
func TestWaitOutlastsARefusedClientSecret(t *testing.T) {
	t.Parallel()
	for name, writeFails := range map[string]bool{"it writes": false, "its write fails, so it removes the client secret": true} {
		t.Run(name, func(t *testing.T) {
			parallel(t)
			o := newWaitingOrg(t)
			h := o.h
			id := h.entraSelfRotationID(o.contoso)
			h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
			_, before := h.entraConnection(o.contoso)
			o.during = func(func() bool) bool {
				h.mustSelfRotate(id, true, selfrotation.OutcomeRotated)
				_, switched := h.entraConnection(o.contoso)
				h.graph.RefuseSecret(o.contoso, switched.ClientSecret, true)
				h.keyVault.RefuseSecret(switched.ClientSecret, true)
				return false
			}
			want := bindings.OutcomeRotated
			if writeFails {
				want = bindings.OutcomeFailed
				h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultFailed)
			}
			o.rotate(want)
			_, after := h.entraConnection(o.contoso)
			if n := len(o.vaultSecrets); after.ClientSecret == before.ClientSecret || n != 2 || o.vaultSecrets[1] != after.ClientSecret.Reveal() {
				t.Fatal("the vault wasn't opened again with the new client secret, so this proves nothing")
			}
			if writeFails {
				if o.leftover() != 0 || o.versions() != 1 {
					t.Errorf("%d client secrets left over, %d versions", o.leftover(), o.versions())
				}
				return
			}
			if o.versions() != 2 {
				t.Errorf("%d versions", o.versions())
			}
		})
	}
}

// versionBefore is the version of the migration before the one named name
// (NNNNN_name.sql), so that a test of that migration needn't change when it's
// renumbered.
func versionBefore(t *testing.T, name string) int64 {
	t.Helper()
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	var versions []int64
	this := int64(-1)
	for _, f := range files {
		number, rest, ok := strings.Cut(f, "_")
		v, err := strconv.ParseInt(number, 10, 64)
		if !ok || err != nil {
			t.Fatalf("migration %s isn't numbered", f)
		}
		versions = append(versions, v)
		if rest == name+".sql" {
			this = v
		}
	}
	if this < 0 {
		t.Fatalf("no migration is named %s", name)
	}
	before := int64(0)
	for _, v := range versions {
		if v < this && v > before {
			before = v
		}
	}
	return before
}
