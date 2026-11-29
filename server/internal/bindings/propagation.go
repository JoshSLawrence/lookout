package bindings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rescue"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
)

// The propagation wait (ADR-0002). Entra accepts a new client secret at some
// of its sign-in nodes minutes before others, so a rotation holds the value in
// memory for a while before it writes it to Key Vault. Nothing but this
// process's memory ever holds it meanwhile: the database knows only that a
// rotation is waiting, and until when.

// Propagation wait timing.
const (
	// rotateWork is how long a rotation may take besides the wait.
	rotateWork = 5 * time.Minute
	// deadlineMargin is how long before the current client secret expires
	// the value must be written: a rotation that would wait past that
	// doesn't wait.
	deadlineMargin = time.Minute
	// writeNowPoll is how often a rotation that's waiting looks for a
	// request to write without waiting, at most: more often in a short wait
	// (pollEvery).
	writeNowPoll = 5 * time.Second
	// interruptTimeout bounds removing an interrupted rotation's client
	// secret and recording that: within the 30 seconds a stopping worker gives
	// the jobs it has cancelled to return (worker.TidyUpTimeout).
	interruptTimeout = 15 * time.Second
	// interruptSnooze is how long the job of an interrupted rotation waits
	// before it's due again, which leaves the worker time to stop.
	interruptSnooze = 15 * time.Second
)

// Errors of a rotation that ended without succeeding or failing.
var (
	// ErrInterrupted means the rotation was stopped, as the worker stopped or
	// it ran out of time, and is no failure: try it again (OutcomeInterrupted).
	ErrInterrupted = errors.New("the rotation was interrupted before it finished")
	// errStopping means the worker was told to stop during the propagation
	// wait (RotatorOptions.Stopping), which ended it.
	errStopping = errors.New("the worker is stopping")
	// errLeaseLost means the rotation no longer holds the binding's lease:
	// the binding is gone, or another rotation took it over.
	errLeaseLost = errors.New("the rotation no longer holds the Rotation binding's lease")
)

// stopRequested reports whether the worker has been told to stop
// (RotatorOptions.Stopping).
func (r *Rotator) stopRequested() bool {
	return r.stopping != nil && r.stopping.Err() != nil
}

// untilStopping is ctx, ended as well, with the cause errStopping, once the
// worker is told to stop.
func (r *Rotator) untilStopping(ctx context.Context) (context.Context, context.CancelFunc) {
	if r.stopping == nil {
		return context.WithCancel(ctx)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(r.stopping, func() { cancel(errStopping) })
	if r.stopRequested() {
		// AfterFunc calls it in a goroutine of its own: it's ended before
		// anything waits on it.
		cancel(errStopping)
	}
	return ctx, func() {
		stop()
		cancel(nil)
	}
}

// cutOff reports whether the worker's stop cut a rotation off: River cancels a
// job's context as the worker stops, and otherwise only when someone cancels
// the job (river.ErrJobCancelledRemotely), which isn't a stop. A rotation's own
// timeouts end it with DeadlineExceeded.
func cutOff(ctx context.Context) bool {
	return errors.Is(ctx.Err(), context.Canceled) && !errors.Is(context.Cause(ctx), river.ErrJobCancelledRemotely)
}

// stopped ends a rotation that the worker's stop interrupted, which counts as
// neither success nor failure and tells nobody: it ends its lease, so that the
// next worker's rotation can start at once. Whatever it created is gone from
// Entra by now, or pending, for the next rotation to find. A request to write
// without waiting stays, for that rotation. why is what the stop cut off, if
// anything.
func (r *Rotator) stopped(ctx context.Context, log *slog.Logger, row dbq.LockBindingForRotationRow, lease uuid.UUID, why error) (Outcome, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), interruptTimeout)
	defer cancel()
	r.endAbandoned(ctx, log, row, lease, true)
	log.InfoContext(ctx, "stopped a rotation as the worker stops: it runs again on the next worker", "error", why)
	return OutcomeInterrupted, ErrInterrupted
}

// RotateTimeout bounds one rotation that may wait for wait before it writes
// to Key Vault.
func RotateTimeout(wait time.Duration) time.Duration { return wait + rotateWork }

// How long each step that a rotation may go on with after its own deadline, on
// a context of its own, may take: so that what it did is recorded, and a
// client secret it created whose value went nowhere is removed.
const (
	// evidenceTimeout bounds asking for a check of the binding's Registered
	// vault (vaultEvidence).
	evidenceTimeout = 10 * time.Second
	// mayRemoveTimeout bounds making sure that a rotation may remove a client
	// secret that Key Vault may have (mayRemoveWritten).
	mayRemoveTimeout = 10 * time.Second
	// ownWriteTimeout bounds looking for a write that Key Vault didn't say it
	// made (findOwnWrite).
	ownWriteTimeout = time.Minute
	// removeTimeout bounds removing a client secret from Entra (remove).
	removeTimeout = time.Minute
	// outcomeTimeout bounds recording a rotation's outcome (succeed, record).
	outcomeTimeout = time.Minute
	// orphansTimeout bounds finding, and removing, a client secret that
	// Graph may have created without saying so, and recording that
	// (findOrphans).
	orphansTimeout = time.Minute
	// orphanRecordTimeout is the part of orphansTimeout kept for recording
	// what came of the removal, which the removal can't use.
	orphanRecordTimeout = 10 * time.Second
)

// RotateTail is the longest a rotation may go on after its own deadline. That's
// a rotation whose time runs out as it writes, so that Key Vault doesn't say
// whether it wrote: it asks for a check of the vault, looks for the write,
// makes sure it may remove the client secret, removes it and records the
// failure, each on a context of its own. Every other way a rotation ends, such
// as finding orphaned client secrets and removing them (findOrphans,
// orphansTimeout in all) and recording the failure, takes less, and fits
// within it.
const RotateTail = evidenceTimeout + ownWriteTimeout + mayRemoveTimeout + removeTimeout + outcomeTimeout

// JobTimeout is the timeout of a rotation's job. The job bounds its rotation,
// and the one that rotation may go on to once it has recorded an interrupted
// rotation's write (Rotate), by RotateTimeout of its worker's wait from the
// job's start; what they do after that takes up to RotateTail, and
// rescue.Margin is the rest. So River doesn't rescue a rotation that's still
// running (worker.RescueStuckJobsAfter).
//
// It's for config.MaxPropagationWait, not the worker's own wait: River rescues
// jobs by the timeout of the worker that leads, which may have a shorter wait
// than the one running the rotation, as while the setting changes worker by
// worker. What a job does ends within RotateTimeout and RotateTail of its
// start, before its rotation's lease expires (LeaseTimeout). So no other
// rotation of the binding takes the lease over while it still records: a
// lease is judged by the length it was taken for, whatever the wait of the
// worker that asks.
const JobTimeout = config.MaxPropagationWait + rotateWork + RotateTail + rescue.Margin

// LeaseTimeout is how long the lease of a rotation that may wait for wait
// lasts: a rotation that started longer ago than this was interrupted, so
// another may start. A worker takes a lease for its own wait, and the binding
// records how long it lasts (rotation_lease_secs), which everything that asks
// whether it's still held goes by: a worker with a shorter wait never takes
// over a lease that's still held.
func LeaseTimeout(wait time.Duration) time.Duration { return 2 * RotateTimeout(wait) }

// LeaseSecs is LeaseTimeout as queries take it.
func LeaseSecs(wait time.Duration) int32 {
	return int32(min(max(LeaseTimeout(wait)/time.Second, 0), math.MaxInt32))
}

// WaitFunc waits for d, or until poll, which it calls every so often, says to
// stop. It reports whether poll stopped it, and fails once ctx is done.
type WaitFunc func(ctx context.Context, d time.Duration, poll func(context.Context) bool) (stopped bool, err error)

// pollEvery is how often a rotation that waits for d looks for a request to
// write without waiting: every writeNowPoll, or thirty times in a wait too short
// for that.
func pollEvery(d time.Duration) time.Duration {
	return max(min(writeNowPoll, d/30), time.Millisecond)
}

// waitPolling is the WaitFunc rotations use: it polls every pollEvery. It
// holds nothing, such as a database connection, between polls.
func waitPolling(ctx context.Context, d time.Duration, poll func(context.Context) bool) (bool, error) {
	done := time.NewTimer(d)
	defer done.Stop()
	tick := time.NewTicker(pollEvery(d))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-done.C:
			return false, nil
		case <-tick.C:
			if poll(ctx) {
				return true, nil
			}
		}
	}
}

// writeNow is a request to write without waiting that a rotation acted on.
type writeNow struct {
	at time.Time
	by *uuid.UUID
}

// waited is what a rotation did about the propagation wait, for its audit
// entry.
type waited struct {
	// waited is whether it waited at all.
	waited bool
	// writeNow is the request that kept it from waiting, or cut the wait
	// short, if one did.
	writeNow *writeNow
}

// mustWait reports whether a rotation of row waits before it writes to Key
// Vault. It writes at once if the wait is off, if its Key Vault secret has no
// version, so nothing can be reading it, or if the application is failing, or
// would be by the end of the wait: its current client secret is gone
// (broken), has expired, or expires too soon.
func (r *Rotator) mustWait(row dbq.LockBindingForRotationRow, exists bool) bool {
	switch {
	case r.propagationWait <= 0, !exists, row.BrokenAt != nil:
		return false
	case row.CurrentEndAt != nil && row.CurrentEndAt.Before(r.Now().Add(r.propagationWait+deadlineMargin)):
		return false
	}
	return true
}

// trackCreated records the client secret a rotation that holds lease has just
// created, as trackPending does, with when that lease began, and, in the same
// transaction, until when it waits: not at all without wait, or if someone
// asked for it to be written without waiting. If the rotation no longer holds
// the lease, it records nothing and fails with errLeaseLost. Like
// trackPending, it locks the app registration first (inAppTx).
func (r *Rotator) trackCreated(ctx context.Context, row dbq.LockBindingForRotationRow, lease uuid.UUID, attempt orphans.Attempt, secret azure.ClientSecret, wait bool) (dbq.StartPropagationWaitRow, error) {
	secs := 0.0
	if wait {
		secs = r.propagationWait.Seconds()
	}
	var started dbq.StartPropagationWaitRow
	err := r.inAppTx(ctx, row.AppRegistrationID, func(_ pgx.Tx, q *dbq.Queries) error {
		var err error
		started, err = q.StartPropagationWait(ctx, dbq.StartPropagationWaitParams{ID: row.ID, Lease: &lease, WaitSecs: secs})
		if errors.Is(err, pgx.ErrNoRows) {
			return errLeaseLost
		}
		if err != nil {
			return fmt.Errorf("record the rotation's client secret: %w", err)
		}
		return track(ctx, q, row, attempt, secret, true)
	})
	return started, err
}

// propagate waits until the client secret keyID, which the rotation that holds
// lease created, may be written. It returns the binding as it is after that,
// and what the wait was. It fails with the error from r.Wait if ctx ended,
// with errStopping if the worker was told to stop meanwhile, with errLeaseLost if the rotation no longer holds the lease, and with a
// *changedError if the binding changed so that the value must not be written.
func (r *Rotator) propagate(ctx context.Context, log *slog.Logger, row dbq.LockBindingForRotationRow, lease, keyID uuid.UUID) (dbq.LockBindingForRotationRow, waited, error) {
	out := waited{waited: true}
	log.InfoContext(ctx, "waiting for Entra to accept a new client secret everywhere before writing it to Key Vault",
		"key_id", keyID, "wait", r.propagationWait.String())
	// A stop ends the wait at once: waiting it out could hold the worker for
	// half an hour, and the value is in memory only, so it can't be kept for
	// the next worker (ADR-0002).
	waitCtx, stopWaiting := r.untilStopping(ctx)
	defer stopWaiting()
	if _, err := r.Wait(waitCtx, r.propagationWait, func(ctx context.Context) bool {
		p, err := r.q.PollPropagationWait(ctx, dbq.PollPropagationWaitParams{ID: row.ID, Lease: &lease})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return true
		case err != nil:
			// It waits on: the check after the wait decides.
			if ctx.Err() == nil {
				log.WarnContext(ctx, "couldn't look for a request to write without waiting", "error", err)
			}
			return false
		}
		if p.RotationWriteNowAt != nil {
			out.writeNow = &writeNow{at: *p.RotationWriteNowAt, by: p.RotationWriteNowBy}
			return true
		}
		return p.PausedAt != nil || p.VaultUri != row.VaultUri || p.KeyVaultSecretName != row.KeyVaultSecretName ||
			!sameID(p.RegisteredVaultID, row.RegisteredVaultID) || !sameID(p.VaultEntraTenantID, row.VaultEntraTenantID) ||
			!sameID(p.VaultKeyVaultConnectionID, row.VaultKeyVaultConnectionID)
	}); err != nil {
		if ctx.Err() == nil && errors.Is(context.Cause(waitCtx), errStopping) {
			err = fmt.Errorf("%w: %w", errStopping, err)
		}
		return row, out, err
	}
	cur, err := r.recheck(ctx, row, lease, keyID, out.writeNow)
	return cur, out, err
}

// changedError means a binding changed during the propagation wait, so that
// its rotation must not write the value.
type changedError struct {
	// why is what changed, for the log.
	why string
}

func (e *changedError) Error() string {
	return "the Rotation binding changed during the wait: " + e.why
}

// recheck reads the binding again after the wait, under its row lock, and
// ends the wait, after which there's nothing to hurry. Minutes have passed, so
// it checks that the rotation still holds its lease, that the client secret is
// still pending, and that the binding is still the one the value is for. seen
// is the request to write without waiting that ended the wait, if one did:
// the rotation goes by that one only. A request made after its last poll came
// too late to hurry it (EndPropagationWait).
func (r *Rotator) recheck(ctx context.Context, row dbq.LockBindingForRotationRow, lease, keyID uuid.UUID, seen *writeNow) (dbq.LockBindingForRotationRow, error) {
	var cur dbq.LockBindingForRotationRow
	err := inTx(ctx, r.pool, r.q, func(_ pgx.Tx, q *dbq.Queries) error {
		var err error
		cur, err = q.LockBindingForRotation(ctx, row.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errLeaseLost
		}
		if err != nil {
			return fmt.Errorf("lock the Rotation binding: %w", err)
		}
		// An expired lease is as good as lost: another rotation may take it at
		// any moment.
		if cur.RotationLease == nil || *cur.RotationLease != lease || !cur.LeaseActive {
			return errLeaseLost
		}
		if err := sameTarget(row, cur); err != nil {
			return err
		}
		pending, err := q.IsPendingClientSecret(ctx, dbq.IsPendingClientSecretParams{BindingID: row.ID, KeyID: keyID})
		if err != nil {
			return fmt.Errorf("look for the pending client secret: %w", err)
		}
		if !pending {
			return &changedError{why: "its new client secret is no longer tracked"}
		}
		end := dbq.EndPropagationWaitParams{ID: row.ID, Lease: &lease}
		if seen != nil {
			end.UsedAt, end.UsedBy = &seen.at, seen.by
		}
		if err := q.EndPropagationWait(ctx, end); err != nil {
			return fmt.Errorf("end the wait: %w", err)
		}
		return nil
	})
	return cur, err
}

// sameTarget reports, as a *changedError, why a value created for the binding
// as row says it was must not be written for it as cur says it is. Losing
// write access in Entra isn't one: the client secret is there, and couldn't be
// removed. Nor is the connection of the Registered vault it's on changing:
// the write goes to the same vault, with the connection it has now.
func sameTarget(row, cur dbq.LockBindingForRotationRow) error {
	why := ""
	switch {
	case pausedAt(cur) != nil:
		why = "its app registration was deleted in Entra"
	case cur.TeamID == nil || row.TeamID == nil || *cur.TeamID != *row.TeamID:
		why = "the Team's claim of its app registration ended"
	case cur.IsEntraConnection || cur.IsMailConnection || cur.IsKeyVaultConnection:
		why = "its app registration became a connection's"
	case cur.VaultUri != row.VaultUri || cur.KeyVaultSecretName != row.KeyVaultSecretName || !sameID(cur.RegisteredVaultID, row.RegisteredVaultID) ||
		!sameID(cur.VaultEntraTenantID, row.VaultEntraTenantID) || !sameID(cur.VaultKeyVaultConnectionID, row.VaultKeyVaultConnectionID):
		why = "it moved to another vault or Key Vault secret"
	}
	if why == "" {
		return nil
	}
	return &changedError{why: why}
}

// reconnect opens the connections a rotation writes with again, as they're
// stored after the wait: their client secrets may have changed meanwhile. It
// fails with what went wrong, for people, and why.
func (r *Rotator) reconnect(ctx context.Context, row dbq.LockBindingForRotationRow) (azure.TenantGraph, vaultcreds.Resolved, string, error) {
	creds, err := entra.OpenCredentials(r.q, r.keys, row.EntraTenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	if err != nil {
		return nil, vaultcreds.Resolved{}, r.describeMasterKey(), err
	}
	conn, err := r.vaultConnection(ctx, row)
	if err != nil {
		return nil, conn, r.describeConnection(err, conn), err
	}
	return r.graph.Tenant(creds), conn, "", nil
}

// abandon ends a rotation that wrote nothing and neither succeeded nor failed,
// so it counts as neither and tells nobody: it removes the client secret it
// created, whose value went nowhere, and ends its lease. A client secret it
// can't remove stays pending, and the next successful rotation tracks it as
// superseded: its value went nowhere.
func (r *Rotator) abandon(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, row dbq.LockBindingForRotationRow, lease, keyID uuid.UUID, why string, keepWriteNow bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), interruptTimeout)
	defer cancel()
	// Leave time to end the lease, whatever Entra says.
	removing, done := context.WithTimeout(ctx, interruptTimeout-3*time.Second)
	removed := r.removeIn(removing, log, tg, row, keyID) == nil
	done()
	r.endAbandoned(ctx, log, row, lease, keepWriteNow)
	log.InfoContext(ctx, "abandoned a rotation before it wrote to Key Vault", "why", why, "key_id", keyID, "removed", removed)
}

// endAbandoned ends the lease of a rotation that neither succeeded nor failed.
func (r *Rotator) endAbandoned(ctx context.Context, log *slog.Logger, row dbq.LockBindingForRotationRow, lease uuid.UUID, keepWriteNow bool) {
	if _, err := r.q.AbandonRotation(ctx, dbq.AbandonRotationParams{ID: row.ID, Lease: &lease, KeepWriteNow: keepWriteNow}); err != nil {
		log.WarnContext(ctx, "couldn't end an abandoned rotation's lease; it expires by itself", "error", err)
	}
}

// interrupt abandons a rotation that was stopped, as the worker shuts down or
// it ran out of time, so that its job runs again. A request to write without
// waiting stays, for that.
func (r *Rotator) interrupt(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, row dbq.LockBindingForRotationRow, lease, keyID uuid.UUID) (Outcome, error) {
	r.abandon(ctx, log, tg, row, lease, keyID, "it was interrupted", true)
	return OutcomeInterrupted, ErrInterrupted
}
