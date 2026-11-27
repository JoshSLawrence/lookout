package bindings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// Cleanup timing.
const (
	// CleanupTimeout bounds one cleanup of a binding.
	CleanupTimeout = 2 * time.Minute
	// CleanupAttempts is how many times a cleanup job tries, with River's
	// backoff between them.
	CleanupAttempts = 3
	// RetryCleanupEvery is how often the scheduler tries a failed cleanup
	// again, unless someone forces it.
	RetryCleanupEvery = time.Hour
	// ScheduleCleanupsInterval is how often the scheduler looks for
	// superseded client secrets that have expired.
	ScheduleCleanupsInterval = 10 * time.Minute
	// cleanupBusyWait is how long a cleanup job waits for a rotation of the
	// same binding to finish before it tries again.
	cleanupBusyWait = time.Minute
	// cleanupSyncWait is how long a cleanup waits for a running sync of the
	// binding's Entra tenant to finish before it records what it deleted,
	// trying every cleanupSyncPoll. A delta or list sync takes seconds; a
	// full sync of a large tenant may run on, and then the cleanup gives up
	// for now (Busy), and its job tries again.
	cleanupSyncWait = 2 * time.Minute
	cleanupSyncPoll = 2 * time.Second
)

// errSyncing means a sync of the binding's Entra tenant is running.
var errSyncing = errors.New("a sync of the Entra tenant is running")

// CleanupResult is what a call to Cleanup did.
type CleanupResult struct {
	// Removed counts the superseded client secrets deleted from Entra, or
	// found already gone, and no longer tracked.
	Removed int
	// Failed counts those Entra wouldn't delete.
	Failed int
	// Busy means a rotation of the binding held its lease, so nothing was
	// done, or a sync of its Entra tenant ran throughout cleanupSyncWait, so
	// what was deleted wasn't recorded yet: try again shortly. A client
	// secret deleted then is found already gone from Entra next time.
	Busy bool
}

// CleanupError is a cleanup that left at least one superseded client
// secret in Entra. Each one's cleanupError says why.
type CleanupError struct {
	Failed int
	Err    error
}

func (e *CleanupError) Error() string {
	return fmt.Sprintf("%d superseded client secret(s) couldn't be deleted from Entra: %v", e.Failed, e.Err)
}

func (e *CleanupError) Unwrap() error { return e.Err }

// cleanupTarget is a superseded client secret a cleanup deletes, and what
// came of it.
type cleanupTarget struct {
	dbq.ListSupersededClientSecretsRow
	forced      bool
	alreadyGone bool
	err         error
}

// Cleanup deletes from Entra, through Graph's removePassword, each of a
// binding's superseded client secrets that's due: expired by r.Now, or
// forced by someone. It then stops tracking each one deleted, drops it from
// the mirror, writes an audit entry as the system and emits Deleted.
//
// It touches nothing else: never a current client secret, nor one a
// rotation has created and not yet recorded (pending), nor an unmanaged
// one, since it only reads the binding's superseded ones. It does nothing
// while the binding is paused, and, while it's broken, cleans up only those
// someone forced. It holds the binding's lease while it calls Entra, so it
// never runs while a rotation of the binding does (Busy), and it's
// idempotent: a client secret that Graph no longer has counts as deleted.
func (r *Rotator) Cleanup(ctx context.Context, bindingID uuid.UUID) (CleanupResult, error) {
	lease := uuid.New()
	now := r.Now().UTC()
	var row dbq.LockBindingForRotationRow
	var targets []*cleanupTarget
	busy := false
	err := inTx(ctx, r.pool, r.q, func(_ pgx.Tx, q *dbq.Queries) error {
		var err error
		row, err = q.LockBindingForRotation(ctx, dbq.LockBindingForRotationParams{ID: bindingID, LeaseSecs: LeaseSecs(r.propagationWait)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock the Rotation binding: %w", err)
		}
		// A paused binding cleans up nothing, and a broken one only what
		// someone forced: see what's due before waiting for a rotation.
		if pausedAt(row) != nil {
			return nil
		}
		superseded, err := q.ListSupersededClientSecrets(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("list superseded client secrets: %w", err)
		}
		for _, s := range superseded {
			forced := s.CleanupRequestedAt != nil
			expired := row.BrokenAt == nil && s.EndAt != nil && !s.EndAt.After(now)
			if forced || expired {
				targets = append(targets, &cleanupTarget{ListSupersededClientSecretsRow: s, forced: forced})
			}
		}
		if len(targets) == 0 {
			return nil
		}
		// A rotation in progress, or one that was interrupted, which the
		// next rotation recovers from what its lease recorded.
		if row.LeaseActive || (row.RotationStartedAt != nil && row.RotationAttemptName != nil) {
			busy, targets = true, nil
			return nil
		}
		if err := q.TakeCleanupLease(ctx, dbq.TakeCleanupLeaseParams{ID: row.ID, Lease: &lease}); err != nil {
			return fmt.Errorf("take the binding's lease: %w", err)
		}
		return nil
	})
	if err != nil {
		return CleanupResult{}, err
	}
	if busy {
		return CleanupResult{Busy: true}, nil
	}
	if len(targets) == 0 {
		return CleanupResult{}, nil
	}
	log := r.log.With("organization_id", row.OrganizationID, "binding_id", row.ID, "app_registration_id", row.AppRegistrationID)

	// The lease is ours. Everything from here records the outcome, which
	// ends it.
	ctx, cancel := context.WithTimeout(ctx, CleanupTimeout)
	defer cancel()
	// Lookout may delete client secrets where it may create them.
	cause := rotatableRow(row)
	var tg azure.TenantGraph
	if cause == nil {
		creds, err := entra.OpenCredentials(r.q, r.keys, row.EntraTenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
		if err != nil {
			cause = fmt.Errorf("%w: %w", errMasterKey, err)
		} else {
			tg = r.graph.Tenant(creds)
		}
	}
	for _, t := range targets {
		if cause != nil {
			t.err = cause
			continue
		}
		t.alreadyGone, t.err = removeSuperseded(ctx, tg, row.ObjectID, t.KeyID)
	}
	return r.recordCleanup(ctx, log, row, lease, targets)
}

// errMasterKey means the Entra connection's client secret can't be opened.
var errMasterKey = errors.New("the Entra connection's client secret can't be opened")

// removeSuperseded deletes one client secret from the app registration. If
// Graph refuses because it no longer has it, which a client secret deleted
// outside Lookout, or by an earlier attempt whose answer was lost, would
// cause, it reads the app registration to make sure, and reports it as
// already gone. A superseded client secret is old enough that Graph's reads
// have long caught up with its creation.
func removeSuperseded(ctx context.Context, tg azure.TenantGraph, objectID, keyID uuid.UUID) (alreadyGone bool, err error) {
	err = tg.RemovePassword(ctx, objectID, keyID)
	if err == nil {
		return false, nil
	}
	app, readErr := tg.Application(ctx, objectID)
	if readErr != nil {
		return false, err
	}
	if !slices.ContainsFunc(app.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == keyID }) {
		return true, nil
	}
	return false, err
}

// recordCleanup records what a cleanup did and ends its lease: each
// superseded client secret deleted is forgotten, audited and announced
// with Deleted; each one that wasn't records why.
//
// It records only while no sync of the binding's Entra tenant is running,
// with the tenant's row locked, as a re-read of client secrets writes: a sync
// that read Entra before removePassword, and wrote after the cleanup, would
// put the deleted client secret back in the mirror with no binding to track
// it, an unmanaged client secret that has expired, which the lifecycle
// scheduler would announce as Expired. It waits up to cleanupSyncWait; if the
// sync runs on, it ends its lease, records nothing, and is Busy. Locking the
// tenant first, and giving up at once while a sync runs, never holds a lock a
// sync's transaction is waiting for while waiting for one it holds.
func (r *Rotator) recordCleanup(ctx context.Context, log *slog.Logger, row dbq.LockBindingForRotationRow, lease uuid.UUID, targets []*cleanupTarget) (CleanupResult, error) {
	// Record it even if the job's context ends now: Entra has changed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.cleanupSyncWait()+time.Minute)
	defer cancel()
	giveUp := time.After(r.cleanupSyncWait())
	for {
		res, err := r.recordCleanupOnce(ctx, log, row, lease, targets)
		if !errors.Is(err, errSyncing) {
			return res, err
		}
		select {
		case <-ctx.Done():
			return CleanupResult{}, ctx.Err()
		case <-giveUp:
			log.InfoContext(ctx, "a sync of the Entra tenant ran throughout a cleanup's wait: it tries again shortly", "wait", r.cleanupSyncWait())
			if err := r.q.EndCleanupLease(ctx, dbq.EndCleanupLeaseParams{ID: row.ID, Lease: &lease}); err != nil {
				return CleanupResult{}, fmt.Errorf("end the binding's lease: %w", err)
			}
			return CleanupResult{Busy: true}, nil
		case <-time.After(cleanupSyncPoll):
		}
	}
}

// cleanupSyncWait is how long a cleanup waits for a running sync.
func (r *Rotator) cleanupSyncWait() time.Duration {
	if r.CleanupSyncWait > 0 {
		return r.CleanupSyncWait
	}
	return cleanupSyncWait
}

// recordCleanupOnce is recordCleanup's transaction. It fails with errSyncing,
// having changed nothing, while a sync of the Entra tenant is running.
func (r *Rotator) recordCleanupOnce(ctx context.Context, log *slog.Logger, row dbq.LockBindingForRotationRow, lease uuid.UUID, targets []*cleanupTarget) (CleanupResult, error) {
	var res CleanupResult
	var failure error
	err := inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
		res, failure = CleanupResult{}, nil
		syncing, err := q.LockEntraTenantForReread(ctx, dbq.LockEntraTenantForRereadParams{
			TenantID: row.EntraTenantID, StaleSecs: int32(entra.SyncTimeout / time.Second),
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// The Entra tenant was removed: there's no sync to wait for.
		case err != nil:
			return fmt.Errorf("lock the Entra tenant: %w", err)
		case syncing:
			return errSyncing
		}
		cur, ok, err := r.lockOutcome(ctx, q, row, lease)
		if err != nil {
			return err
		}
		if !ok {
			// Released, dropped or taken over meanwhile. What Entra deleted
			// is still audited, against the app registration, and dropped
			// from the mirror and, if the binding is still there, from its
			// tracking; there's no binding to tell anyone through.
			log.InfoContext(ctx, "the Rotation binding was deleted or taken over while its superseded client secrets were cleaned up")
			for _, t := range targets {
				if t.err != nil {
					continue
				}
				if _, err := q.DeleteSupersededClientSecret(ctx, dbq.DeleteSupersededClientSecretParams{BindingID: row.ID, KeyID: t.KeyID}); err != nil {
					return fmt.Errorf("forget the deleted client secret: %w", err)
				}
				if err := q.DeleteMirroredClientSecret(ctx, dbq.DeleteMirroredClientSecretParams{AppRegistrationID: row.AppRegistrationID, KeyID: t.KeyID}); err != nil {
					return fmt.Errorf("drop the deleted client secret from the mirror: %w", err)
				}
				res.Removed++
				d := map[string]any{
					"appRegistrationId": row.AppRegistrationID.String(), "appRegistration": row.AppRegistrationName,
					"bindingId": row.ID.String(), "vaultUri": row.VaultUri, "keyVaultSecretName": row.KeyVaultSecretName,
					"keyId": t.KeyID.String(), "forced": t.forced, "expiresAt": t.EndAt, "alreadyGone": t.alreadyGone,
					"bindingGone": true,
				}
				if t.DisplayName != nil {
					d["clientSecret"] = *t.DisplayName
				}
				if err := audit.Record(ctx, q, audit.Entry{
					Organization: &row.OrganizationID, Actor: audit.System(), Action: audit.ClientSecretCleanedUp,
					TargetType: audit.TargetAppRegistration, TargetID: row.AppRegistrationID.String(), Details: d,
					Related: rowRelated(row),
				}); err != nil {
					return err
				}
			}
			return nil
		}
		for _, t := range targets {
			d := map[string]any{
				"appRegistrationId": cur.AppRegistrationID.String(), "appRegistration": cur.AppRegistrationName,
				"vaultUri": cur.VaultUri, "keyVaultSecretName": cur.KeyVaultSecretName,
				"keyId": t.KeyID.String(), "forced": t.forced, "expiresAt": t.EndAt,
			}
			if t.DisplayName != nil {
				d["clientSecret"] = *t.DisplayName
			}
			if cur.TeamName != nil {
				d["team"] = *cur.TeamName
			}
			if t.err != nil {
				res.Failed++
				failure = errors.Join(failure, t.err)
				message := describeCleanup(t.err, r.keys.Source())
				if err := q.RecordCleanupFailed(ctx, dbq.RecordCleanupFailedParams{BindingID: cur.ID, KeyID: t.KeyID, CleanupError: &message}); err != nil {
					return fmt.Errorf("record the failed cleanup: %w", err)
				}
				d["error"] = message
				if err := audit.Record(ctx, q, audit.Entry{
					Organization: &cur.OrganizationID, Actor: audit.System(), Action: audit.CleanupFailed,
					TargetType: audit.TargetRotationBinding, TargetID: cur.ID.String(), Details: d,
					Related: rowRelated(cur),
				}); err != nil {
					return err
				}
				continue
			}
			n, err := q.DeleteSupersededClientSecret(ctx, dbq.DeleteSupersededClientSecretParams{BindingID: cur.ID, KeyID: t.KeyID})
			if err != nil {
				return fmt.Errorf("forget the deleted client secret: %w", err)
			}
			if n == 0 {
				// A repair adopted it as current meanwhile: it was never
				// current or pending when this cleanup chose it, but it's
				// gone from Entra now, so the binding is broken again, as
				// the next sync will find.
				log.WarnContext(ctx, "a superseded client secret became current while it was cleaned up", "key_id", t.KeyID)
			}
			// Anything Lookout writes to Entra goes into the mirror at once.
			if err := q.DeleteMirroredClientSecret(ctx, dbq.DeleteMirroredClientSecretParams{AppRegistrationID: cur.AppRegistrationID, KeyID: t.KeyID}); err != nil {
				return fmt.Errorf("drop the deleted client secret from the mirror: %w", err)
			}
			res.Removed++
			d["alreadyGone"] = t.alreadyGone
			if err := audit.Record(ctx, q, audit.Entry{
				Organization: &cur.OrganizationID, Actor: audit.System(), Action: audit.ClientSecretCleanedUp,
				TargetType: audit.TargetRotationBinding, TargetID: cur.ID.String(), Details: d,
				Related: rowRelated(cur),
			}); err != nil {
				return err
			}
			data := notify.DeletedData{
				OrganizationName: cur.OrganizationName, TeamName: deref(cur.TeamName), AppRegistrationName: cur.AppRegistrationName,
				VaultURI: cur.VaultUri, KeyVaultSecretName: cur.KeyVaultSecretName, KeyID: t.KeyID.String(),
				DisplayName: deref(t.DisplayName), Hint: deref(t.Hint), ExpiresAt: t.EndAt,
				Forced: t.forced, AlreadyGone: t.alreadyGone, AppRegistrationURL: r.appRegistrationURL(cur),
				RotationBindingURL: r.bindingURL(cur),
			}
			if _, err := r.recorder.Record(ctx, tx, cur.OrganizationID, notify.Event{
				Kind: notify.KindDeleted, Addresses: cur.ExtraRecipients, TeamMembersOf: cur.TeamID,
				AppRegistrationID: &cur.AppRegistrationID, KeyIDs: []uuid.UUID{t.KeyID}, Data: data,
			}); err != nil {
				return err
			}
		}
		if err := q.EndCleanupLease(ctx, dbq.EndCleanupLeaseParams{ID: cur.ID, Lease: &lease}); err != nil {
			return fmt.Errorf("end the binding's lease: %w", err)
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	if res.Removed > 0 {
		log.InfoContext(ctx, "cleaned up superseded client secrets", "removed", res.Removed)
	}
	if res.Failed > 0 {
		log.WarnContext(ctx, "couldn't clean up superseded client secrets", "failed", res.Failed, "error", failure)
		return res, &CleanupError{Failed: res.Failed, Err: failure}
	}
	return res, nil
}

// describeCleanup says, for the client secret's cleanupError, why Entra
// wouldn't delete it and what to do. It never holds a value.
func describeCleanup(err error, keySource string) string {
	var message string
	var ce *azure.ConnectionError
	switch {
	case errors.Is(err, errMasterKey):
		message = "Lookout can't open the Entra connection's client secret with its master key. Check that " + keySource + " lists every key version in use."
	case errors.Is(err, ErrDeletedInEntra), errors.Is(err, ErrConnectionApp), errors.Is(err, ErrNotClaimed):
		message = describe(err)
	case errors.As(err, new(*WriteModeError)):
		message = describe(err)
	case errors.As(err, &ce) && ce.Problem == azure.ProblemConsentMissing:
		message = "Microsoft Graph refused to delete the client secret: the Entra connection may not write to this app registration. Check the connection's write mode, and in Owned-only mode that it's one of the app registration's Entra owners."
	case errors.As(err, &ce):
		message = "Microsoft Graph didn't delete the client secret. " + ce.Problem.Advice()
	default:
		message = "Microsoft Graph didn't delete the client secret. Lookout tries again; if it keeps failing, check Lookout's logs."
	}
	message = strings.TrimSpace(message)
	if utf8.RuneCountInString(message) > maxErrorLength {
		message = string([]rune(message)[:maxErrorLength])
	}
	return message
}

// CleanupArgs are the arguments of the job that cleans up one binding's
// superseded client secrets: only its ID.
type CleanupArgs struct {
	BindingID uuid.UUID `json:"bindingId"`
}

// Kind implements river.JobArgs.
func (CleanupArgs) Kind() string { return "cleanup_binding" }

// InsertOpts implements river.JobArgsWithInsertOpts. There's at most one
// cleanup of a binding queued or running at a time.
func (CleanupArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: CleanupAttempts,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable,
				rivertype.JobStatePending,
				rivertype.JobStateRunning,
				rivertype.JobStateRetryable,
				rivertype.JobStateScheduled,
			},
		},
	}
}

// CleanupWorker is the River worker for CleanupArgs.
type CleanupWorker struct {
	river.WorkerDefaults[CleanupArgs]
	Rotator *Rotator
}

// Timeout implements river.Worker: the cleanup, then recording it, which may
// wait for a sync of the Entra tenant.
func (w *CleanupWorker) Timeout(*river.Job[CleanupArgs]) time.Duration {
	return CleanupTimeout + w.Rotator.cleanupSyncWait() + time.Minute
}

// Work implements river.Worker. While a rotation of the binding holds its
// lease, or a sync of its Entra tenant runs on past cleanupSyncWait (Busy), it
// waits and tries again, up to maxCleanupSnoozes times; then it
// gives up, and the scheduler queues it again, since what's due stays due.
// A cleanup that failed returns its error, so River retries it with
// backoff.
func (w *CleanupWorker) Work(ctx context.Context, job *river.Job[CleanupArgs]) error {
	res, err := w.Rotator.Cleanup(ctx, job.Args.BindingID)
	if err != nil || !res.Busy {
		return err
	}
	if snoozes(job.Metadata) >= maxCleanupSnoozes {
		return river.JobCancel(fmt.Errorf("a rotation of Rotation binding %s held its lease, or a sync of its Entra tenant ran, through %d tries: the cleanup scheduler queues it again",
			job.Args.BindingID, maxCleanupSnoozes))
	}
	return river.JobSnooze(cleanupBusyWait)
}

// maxCleanupSnoozes is how many times a cleanup job waits for a rotation of
// the same binding before it gives up.
const maxCleanupSnoozes = 10

// snoozes is how many times River has snoozed a job, from its metadata.
func snoozes(metadata []byte) int {
	var m struct {
		Snoozes int `json:"snoozes"`
	}
	if len(metadata) == 0 || json.Unmarshal(metadata, &m) != nil {
		return 0
	}
	return m.Snoozes
}

// ScheduleCleanupsArgs are the (empty) arguments of the periodic job that
// queues a cleanup of each binding with superseded client secrets due one.
type ScheduleCleanupsArgs struct{}

// Kind implements river.JobArgs.
func (ScheduleCleanupsArgs) Kind() string { return "schedule_cleanups" }

// ScheduleCleanupsWorker queues a CleanupArgs job for each binding with a
// superseded client secret that has expired, or that someone forced. With
// Reread, it also queues a RereadArgs job for each Entra tenant with a
// Rotation binding or an addPassword attempt that never resolved, so every
// cleanup run re-reads their client secrets and sweeps for orphaned ones.
type ScheduleCleanupsWorker struct {
	river.WorkerDefaults[ScheduleCleanupsArgs]
	Queries *dbq.Queries
	Log     *slog.Logger
	Reread  bool
}

// Work implements river.Worker.
func (w *ScheduleCleanupsWorker) Work(ctx context.Context, _ *river.Job[ScheduleCleanupsArgs]) error {
	ids, err := DueCleanups(ctx, w.Queries, time.Now())
	if err != nil {
		return err
	}
	params := make([]river.InsertManyParams, 0, len(ids))
	for _, id := range ids {
		params = append(params, river.InsertManyParams{Args: CleanupArgs{BindingID: id}})
	}
	var tenants []uuid.UUID
	if w.Reread {
		if tenants, err = w.Queries.ListEntraTenantsToReread(ctx); err != nil {
			return fmt.Errorf("list the Entra tenants to re-read: %w", err)
		}
		for _, id := range tenants {
			params = append(params, river.InsertManyParams{Args: RereadArgs{TenantID: id}})
		}
	}
	if len(params) == 0 {
		return nil
	}
	// A re-read of an Entra tenant that's still queued or running is
	// skipped: the job is unique per tenant until it finishes.
	if _, err := river.ClientFromContext[pgx.Tx](ctx).InsertMany(ctx, params); err != nil {
		return fmt.Errorf("queue cleanups: %w", err)
	}
	w.Log.DebugContext(ctx, "queued cleanups", "bindings", len(ids), "rereads", len(tenants))
	return nil
}

// DueCleanups lists the bindings with superseded client secrets to clean up
// as of now, as the scheduler queues them.
func DueCleanups(ctx context.Context, q *dbq.Queries, now time.Time) ([]uuid.UUID, error) {
	ids, err := q.ListBindingsDueForCleanup(ctx, dbq.ListBindingsDueForCleanupParams{
		Now: now, RetrySecs: int32(RetryCleanupEvery / time.Second),
	})
	if err != nil {
		return nil, fmt.Errorf("list Rotation bindings due a cleanup: %w", err)
	}
	return ids, nil
}
