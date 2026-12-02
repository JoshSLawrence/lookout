package bindings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// Rotation timing.
const (
	// MaxFailures is how many rotations of a binding may fail in a row
	// before it becomes failing. Each rotation job tries this many times,
	// with River's backoff between them. Rotation failed's email says
	// which rule made a binding failing by it.
	MaxFailures = notify.FailingAfter
	// FailingWithin makes a binding failing at its first failed rotation
	// once its current client secret expires within it.
	FailingWithin = 3 * 24 * time.Hour
	// RetryFailingEvery is how often the scheduler tries a failing binding
	// again, unless someone asks for a rotation.
	RetryFailingEvery = time.Hour
	// ScheduleRotationsInterval is how often the scheduler looks for
	// bindings due a rotation.
	ScheduleRotationsInterval = time.Minute
	// maxErrorLength bounds the error a failed rotation records.
	maxErrorLength = 2000
)

// QueueRotations is the River queue that rotations run on, and RotationWorkers
// how many run at once: one that waits for Entra holds its worker for minutes,
// so on the default queue a few would hold up every other job.
const (
	QueueRotations  = "rotations"
	RotationWorkers = 25
)

// RotateArgs are the arguments of the job that rotates one binding: only
// its ID, never anything of a client secret.
type RotateArgs struct {
	BindingID uuid.UUID `json:"bindingId"`
}

// Kind implements river.JobArgs.
func (RotateArgs) Kind() string { return "rotate_binding" }

// InsertOpts implements river.JobArgsWithInsertOpts. There's at most one
// rotation of a binding queued or running at a time. A failed one is
// retried with River's backoff, MaxFailures times in all.
func (RotateArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue:       QueueRotations,
		MaxAttempts: MaxFailures,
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

// Recorder records notification events in a transaction. *notify.Recorder
// implements it.
type Recorder interface {
	Record(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, e notify.Event) (uuid.UUID, error)
}

var _ Recorder = (*notify.Recorder)(nil)

// Outcome is what a call to Rotate did.
type Outcome string

// Outcomes.
const (
	// OutcomeSkipped means no rotation was due, another was in progress,
	// or the binding is gone.
	OutcomeSkipped Outcome = "skipped"
	OutcomeRotated Outcome = "rotated"
	OutcomeFailed  Outcome = "failed"
	// OutcomeInterrupted means the rotation was stopped, as the worker
	// stopped or it ran out of time, and is no failure: try it again. It
	// left nothing behind, unless the stop cut off its Key Vault write: then
	// its client secret stays pending, for the next rotation to find.
	OutcomeInterrupted Outcome = "interrupted"
)

// RotationError is a failed rotation. Message says what failed and what to
// do; it's what the binding records and the Rotation failed email says.
type RotationError struct {
	Message string
	Err     error
	// Failing is whether the binding is failing after it.
	Failing bool
}

func (e *RotationError) Error() string { return e.Message + " (" + e.Err.Error() + ")" }

func (e *RotationError) Unwrap() error { return e.Err }

// Rotator is the worker's part of Rotation bindings: it rotates their
// client secrets (Rotate), cleans up their superseded ones (Cleanup), and
// reconciles their states with each sync (Reconcile).
type Rotator struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	keys     *secretbox.Keyring
	graph    azure.Graph
	keyVault azure.KeyVault
	recorder Recorder
	suffixes []string
	baseURL  string
	log      *slog.Logger
	outcomes *prometheus.CounterVec
	// jobs, if set, asks for health checks of Registered vaults.
	jobs *river.Client[pgx.Tx]
	// stopping, if set, ends once the worker is told to stop
	// (RotatorOptions.Stopping).
	stopping context.Context
	// propagationWait is how long a rotation waits before it writes to Key
	// Vault.
	propagationWait time.Duration
	// Wait is how a rotation waits. Tests replace it.
	Wait WaitFunc
	// Now is the clock; tests replace it.
	Now func() time.Time
	// BeforeSending, if set, runs just before a rotation records its client
	// secret as sent to Key Vault, after any propagation wait. Tests stall a
	// rotation there.
	BeforeSending func()
	// RemoveWait is how long to wait between reads looking for a lost
	// client secret, and between tries to remove one: by default
	// removeWait. Tests shorten it.
	RemoveWait time.Duration
	// OrphansFor is how long a look for a client secret that Graph may have
	// created without saying so may take, removing it included, and
	// OrphanRecordFor how much of that is kept for recording what came of
	// the removal (findOrphans): by default orphansTimeout and
	// orphanRecordTimeout. Tests shorten them.
	OrphansFor, OrphanRecordFor time.Duration
}

// RotatorOptions configure a Rotator.
type RotatorOptions struct {
	Keys     *secretbox.Keyring
	Graph    azure.Graph
	KeyVault azure.KeyVault
	// Recorder records Rotated, Rotation failed, Deleted, Broken binding
	// and Deleted in Entra events.
	Recorder Recorder
	// Jobs, if set, asks for a health check of a Registered vault that a
	// rotation finds working, or not, when its last one found otherwise.
	Jobs *river.Client[pgx.Tx]
	// ExtraSuffixes are the Key Vault DNS suffixes allowed besides
	// vault.azure.net.
	ExtraSuffixes []string
	// PublicBaseURL is LOOKOUT_PUBLIC_BASE_URL, which emails link under.
	PublicBaseURL string
	// PropagationWait is LOOKOUT_ROTATION_PROPAGATION_WAIT: how long a
	// rotation holds a new client secret's value before writing it to Key
	// Vault. 0 writes it at once.
	PropagationWait time.Duration
	// Metrics, if set, receives lookout_rotations_total.
	Metrics prometheus.Registerer
	// Stopping, if set, ends once the worker is told to stop, as a signal
	// ends `lookout worker`'s context, which is long before River cancels the
	// jobs still running (worker.SoftStopTimeout). From then on, a rotation in
	// its propagation wait gives up at once, and one that hasn't created its
	// client secret yet doesn't: each ends its lease and runs again on the next
	// worker. One that's past its wait writes to Key Vault, which the drain
	// leaves time for.
	Stopping context.Context
	Log      *slog.Logger
}

// PropagationWait is how long its rotations wait before they write to Key
// Vault: RotatorOptions.PropagationWait.
func (r *Rotator) PropagationWait() time.Duration { return r.propagationWait }

// NewRotator returns a Rotator.
func NewRotator(pool *pgxpool.Pool, o RotatorOptions) (*Rotator, error) {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	r := &Rotator{
		pool: pool, q: dbq.New(pool), keys: o.Keys, graph: o.Graph, keyVault: o.KeyVault, recorder: o.Recorder, jobs: o.Jobs,
		suffixes: o.ExtraSuffixes, baseURL: o.PublicBaseURL, log: o.Log, propagationWait: o.PropagationWait, stopping: o.Stopping,
		Wait: waitPolling, Now: time.Now, RemoveWait: removeWait,
	}
	if o.Metrics != nil {
		r.outcomes = prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lookout_rotations_total",
			Help: "Rotations of Rotation bindings' client secrets, by outcome (rotated or failed).",
		}, []string{"outcome"})
		if err := o.Metrics.Register(r.outcomes); err != nil {
			return nil, fmt.Errorf("register rotation metrics: %w", err)
		}
	}
	return r, nil
}

// Rotate rotates one binding's client secret, if a rotation is due: one
// was asked for, or its current client secret expires within its rotation
// threshold. Otherwise, or if another rotation of it is in progress, or
// it's gone, it does nothing, so a second worker or a retried job never
// rotates twice.
//
//  1. Under the binding's row lock, it checks a rotation is due and takes
//     the binding's rotation lease.
//  2. It reads the tags of the Key Vault secret's latest version, and
//     refuses to rotate if they name another app registration, as creating
//     or moving the binding checks, or, once the binding has written to
//     it, if they have no lookout-app-id tag (checkVaultSecret). If they name
//     a client secret that an earlier rotation, which was interrupted, created
//     (findWritten), that one wrote it: this records it as current, as step 6
//     does, and rotates no further unless a rotation is still due, such as one
//     asked for since.
//  3. It creates a client secret through Graph's addPassword, named
//     "Lookout: <Key Vault secret name> <date> · <attempt>", recording
//     the attempt first (orphans.DisplayName), and expiring after the
//     Lifetime. The value stays in memory.
//  4. It waits, so that Entra accepts the client secret everywhere before
//     anything reads it (propagation.go), unless the Key Vault secret has no
//     version yet, the application is failing or soon would be, or someone
//     asked for it to be written now. It then checks that the binding is
//     still the one the value is for.
//  5. It checks the tags again, then writes the value to the Key Vault
//     secret, expiring with the client secret, as text/plain, tagged with
//     the app ID, tenant ID and key ID.
//  6. It records the new client secret as current, and the old one as
//     superseded, and emits Rotated.
//
// If the Key Vault write fails, or the second tag check stops it, it
// removes the new client secret from Entra again (ADR-0002) and returns a
// *RotationError, so the job retries the whole rotation with backoff. If Key
// Vault doesn't say whether it wrote it (azure.SetSecretMayHaveWritten), as when
// its answer is lost, it first reads the tags again, for a few seconds
// (findOwnWrite): if the latest version has the new client secret, it records
// that as step 6 does; if Lookout can't read them, it leaves it in Entra,
// pending, for the next rotation to find (findWritten); only if they surely
// name another does it remove it. If the binding changed during the wait, it
// removes it too, but that's no failure: it skips.
//
// A stop is never a failure either: it returns ErrInterrupted, and the job runs
// again. Once the worker is told to stop (RotatorOptions.Stopping), a rotation
// that hasn't created its client secret ends its lease, and one in its wait
// removes the client secret it created and ends it. One that River cuts off as
// the worker stops (its context is cancelled) ends the same way, in whatever
// phase, except that a cut-off Key Vault write that the tags don't show leaves
// the client secret pending, as Key Vault may yet have it: the next rotation
// that succeeds tracks it as superseded, and one that runs once it's surely not
// being removed (findWritten) records it as current, if Key Vault has it. If
// Graph's answer to addPassword is lost, so Graph may have created a client
// secret Lookout never heard of, it finds it by the name and expiry it
// recorded with its lease: that's an orphaned client secret, which it
// removes, or under the Organization's Orphan handling Report only leaves
// and reports (package orphans). If a rotation is interrupted, the next one
// finds what it created the same way, and tracks it as superseded unless the
// Key Vault secret's latest version has it. After
// MaxFailures failures in a row, at the first once the current client
// secret expires within FailingWithin, or at once when the tag check
// refuses it, the binding becomes failing and Rotation failed goes to its
// recipients and every Organization admin.
func (r *Rotator) Rotate(ctx context.Context, bindingID uuid.UUID) (Outcome, error) {
	if r.stopRequested() {
		// Nothing begun, nothing to end: the next worker rotates it.
		return OutcomeInterrupted, ErrInterrupted
	}
	jobCtx := ctx
	lease := uuid.New()
	var row dbq.LockBindingForRotationRow
	var eff rotationpolicy.Effective
	var effErr error
	var attempt, interrupted *orphans.Attempt
	taken := false
	err := inTx(ctx, r.pool, r.q, func(_ pgx.Tx, q *dbq.Queries) error {
		var err error
		row, err = q.LockBindingForRotation(ctx, bindingID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock the Rotation binding: %w", err)
		}
		if row.LeaseActive {
			// Another rotation, or a cleanup, of it is in progress.
			return nil
		}
		if !mayRotate(pausedAt(row), row.BrokenAt, row.RotationRequestedAt) {
			return nil
		}
		now := r.Now().UTC()
		d, err := tenancy.LoadDefaults(ctx, q, row.OrganizationID)
		if err != nil {
			return err
		}
		team, err := tenancy.LoadTeamDefaults(ctx, q, row.OrganizationID, row.TeamID)
		if err != nil {
			return err
		}
		own := overridesOf(row.LifetimeDays, row.RotationThresholdDays, row.HeadsUpOffsetDays, row.DeletionWarningOffsetDays)
		// As ListBindingsDueForRotation finds it, by binding_policy_view.
		threshold := rotationpolicy.Layer(d.Defaults, team, own).RotationThreshold.Days
		due := row.RotationRequestedAt != nil || (row.CurrentEndAt != nil && !row.CurrentEndAt.After(now.AddDate(0, 0, threshold)))
		if !due {
			// A request to write without waiting was for a rotation, such as
			// one interrupted since, that isn't due any more.
			if row.RotationWriteNowAt != nil {
				if err := q.ClearWriteNow(ctx, row.ID); err != nil {
					return fmt.Errorf("withdraw the request to write without waiting: %w", err)
				}
			}
			return nil
		}
		// A lease that's expired, with an attempt recorded, is a rotation
		// that was interrupted: whatever it created is found again below.
		if row.RotationStartedAt != nil && row.RotationAttemptName != nil && row.RotationAttemptEnd != nil {
			a, err := q.FindAttempt(ctx, dbq.FindAttemptParams{
				AppRegistrationID: row.AppRegistrationID, DisplayName: *row.RotationAttemptName, EndAt: *row.RotationAttemptEnd,
			})
			switch {
			case err == nil && a.ResolvedAt == nil:
				i := orphans.AttemptOf(a)
				interrupted = &i
			case err != nil && !errors.Is(err, pgx.ErrNoRows):
				return fmt.Errorf("read the interrupted rotation's attempt: %w", err)
			}
		}
		policy := tenantPolicy(row.EntraTenantName, row.PasswordLifetimeStatus, row.PasswordLifetimeDays)
		eff, effErr = rotationpolicy.ResolveTeam(d.Defaults, team, own, policy)
		params := dbq.TakeRotationLeaseParams{ID: row.ID, Lease: &lease, LeaseSecs: LeaseSecs(r.propagationWait)}
		if effErr == nil {
			// Its display name names this one attempt. It's recorded just
			// before Graph is asked (recordAttempt).
			id := uuid.New()
			attempt = &orphans.Attempt{
				ID:          id,
				DisplayName: orphans.DisplayName(fmt.Sprintf("Lookout: %s %s", row.KeyVaultSecretName, now.Format(time.DateOnly)), id),
				End:         now.AddDate(0, 0, eff.LifetimeDays).Truncate(time.Second),
			}
			params.AttemptName, params.AttemptEnd = &attempt.DisplayName, &attempt.End
		}
		if err := q.TakeRotationLease(ctx, params); err != nil {
			return fmt.Errorf("take the rotation lease: %w", err)
		}
		taken = true
		return nil
	})
	if err != nil || !taken {
		return OutcomeSkipped, err
	}
	log := r.log.With("organization_id", row.OrganizationID, "binding_id", row.ID, "app_registration_id", row.AppRegistrationID)

	// The lease is ours. Everything from here records its outcome, which
	// ends the lease.
	if effErr != nil {
		return r.fail(ctx, log, row, lease, "This Rotation binding's values no longer meet the Organization defaults or the Entra tenant's policy: "+
			effErr.Error()+" Edit the binding so they do.", effErr)
	}
	if err := rotatableRow(row); err != nil {
		return r.fail(ctx, log, row, lease, describe(err), err)
	}
	vault, err := azure.ParseVaultURI(row.VaultUri, r.suffixes)
	if err != nil {
		return r.fail(ctx, log, row, lease, "Lookout no longer allows this vault URI: "+err.Error()+
			" Check "+"LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES"+", or edit the binding to use another vault.", err)
	}
	creds, err := entra.OpenCredentials(r.q, r.keys, row.EntraTenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	if err != nil {
		return r.fail(ctx, log, row, lease, r.describeMasterKey(), err)
	}

	ctx, cancel := context.WithTimeout(ctx, RotateTimeout(r.propagationWait))
	defer cancel()
	tg := r.graph.Tenant(creds)
	if interrupted != nil {
		// Its value may be in the vault already, so it stays valid: it's
		// tracked as superseded once this rotation succeeds.
		r.findOrphans(ctx, log, tg, row, *interrupted, 1, false)
	}
	// Microsoft Graph is reached as the app registration's Entra tenant; the
	// vault, with the connection vaultcreds says. An interrupted rotation's
	// client secret is tracked by now, even if this fails.
	conn, err := r.vaultConnection(ctx, row)
	if err != nil {
		return r.fail(ctx, log, row, lease, r.describeConnection(err, conn), err)
	}
	kv := r.keyVault.Tenant(conn.Credentials)
	// The overwrite-tag check, before anything is created or recorded, so a
	// refusal leaves nothing to remove.
	state, err := checkVaultSecret(ctx, kv, vault, row)
	if err != nil {
		r.vaultEvidence(ctx, log, row, err)
		return r.failCheck(ctx, log, row, lease, err, conn, "", nil)
	}
	// Before anything else, so that whatever this rotation does next, a
	// pending client secret the tag names is known to have reached Key Vault.
	// It's a second line of defence, as the record before each write is what
	// keeps a value that reached Key Vault from being marked, so a failure is
	// only logged; this rotation's own succeed goes by saw.
	saw := sawIn(nil, state)
	if err := r.recordSeen(ctx, row.ID, state); err != nil {
		log.WarnContext(ctx, "couldn't record that the Key Vault secret has a client secret of the binding's", "error", err)
	}
	written, message, err := r.findWritten(ctx, log, tg, row, state)
	if err != nil && ctx.Err() != nil {
		// Stopped, before it created anything.
		return r.stopped(ctx, log, row, lease, err)
	}
	if err != nil {
		return r.fail(ctx, log, row, lease, message, err)
	}
	if written != nil {
		out, err := r.succeed(ctx, log, row, lease, conn.Connection.Ref, written.secret, waited{}, written, saw)
		if err != nil || jobCtx.Err() != nil {
			return out, err
		}
		// Nothing is pending any more, so this ends here: at a rotation that's
		// still due, or none.
		if next, err := r.Rotate(jobCtx, bindingID); next != OutcomeSkipped || err != nil {
			return next, err
		}
		return out, nil
	}
	if r.stopRequested() {
		// The worker is stopping: a client secret created now would only be
		// removed again in the wait.
		return r.stopped(ctx, log, row, lease, nil)
	}
	// Recorded just before Graph is asked, so whatever it creates is known
	// to be this deployment's, even if its answer is lost, and no rotation
	// that stopped short of Graph leaves one.
	if _, err := r.q.RecordAttempt(ctx, dbq.RecordAttemptParams{
		ID: attempt.ID, AppRegistrationID: row.AppRegistrationID, OrganizationID: row.OrganizationID,
		DisplayName: attempt.DisplayName, EndAt: attempt.End,
	}); err != nil {
		return r.fail(ctx, log, row, lease, "Lookout couldn't record the rotation in its database before creating the client secret. It tries again.", err)
	}
	created, err := tg.AddPassword(ctx, row.ObjectID, attempt.DisplayName, attempt.End)
	if err != nil {
		message := describeGraph(err)
		if !mayHaveActed(err) {
			// Graph created nothing: nothing can be this attempt's.
			r.resolveAttempt(ctx, log, r.q, attempt.ID, nil)
		} else {
			// Graph may have created it and lost the answer. No value for it
			// went anywhere: it's orphaned.
			switch n, h := r.findOrphans(ctx, log, tg, row, *attempt, orphanReads, true); {
			case n > 0 && h == orphans.ReportOnly:
				message += fmt.Sprintf(" Graph had created %d client secret(s) anyway, without saying so. Lookout found them and, as the Organization's Orphan handling is Report only, "+
					"left them in Entra and reported them as orphaned: delete them in Entra, or set Orphan handling to Delete.", n)
			case n > 0:
				message += fmt.Sprintf(" Graph had created %d client secret(s) anyway, without saying so; Lookout found and removed them.", n)
			}
		}
		return r.fail(ctx, log, row, lease, message, err)
	}
	newSecret := created.ClientSecret
	// Record it as pending, in its own transaction, before its value goes
	// anywhere: if the rotation is interrupted from here on, the next one
	// finds it. Tracked, it resolves its attempt.
	wait, err := r.trackCreated(ctx, row, lease, *attempt, newSecret, r.mustWait(row, state.Exists))
	if errors.Is(err, errAttemptClaimed) {
		// A sweep took it for an orphan, and deletes it: its value goes
		// nowhere.
		created.Value = ""
		return r.fail(ctx, log, row, lease, "An orphan sweep took the client secret this rotation had just created for an orphan, so Lookout didn't write it to Key Vault. It tries again.", err)
	}
	if err != nil && ctx.Err() != nil {
		created.Value = ""
		return r.interrupt(ctx, log, tg, row, lease, newSecret.KeyID)
	}
	if err != nil {
		created.Value = ""
		_ = r.remove(ctx, log, tg, row, newSecret.KeyID)
		if errors.Is(err, errLeaseLost) || isForeignKeyViolation(err) {
			log.InfoContext(ctx, "the Rotation binding was deleted or taken over while it rotated; removed the client secret it had just created")
			return OutcomeSkipped, nil
		}
		return r.fail(ctx, log, row, lease, "Lookout couldn't record the rotation in its database, so it removed the client secret it had just created. It tries again.", err)
	}
	var how waited
	if at := wait.RotationWriteNowAt; at != nil {
		how.writeNow = &writeNow{at: *at, by: wait.RotationWriteNowBy}
	}
	if wait.RotationWritesAt != nil {
		// Minutes pass here, with the value held in memory alone.
		cur, w, err := r.propagate(ctx, log, row, lease, newSecret.KeyID)
		how = w
		var changed *changedError
		switch {
		case err == nil && ctx.Err() == nil:
		case ctx.Err() != nil, errors.Is(err, errStopping):
			created.Value = ""
			return r.interrupt(ctx, log, tg, row, lease, newSecret.KeyID)
		case errors.As(err, &changed):
			created.Value = ""
			r.abandon(ctx, log, tg, row, lease, newSecret.KeyID, changed.why, false)
			return OutcomeSkipped, nil
		case errors.Is(err, errLeaseLost):
			created.Value = ""
			r.abandon(ctx, log, tg, row, lease, newSecret.KeyID, "the Rotation binding was deleted or taken over", false)
			return OutcomeSkipped, nil
		default:
			created.Value = ""
			return r.failRemoving(ctx, log, tg, row, lease, newSecret.KeyID,
				"Lookout couldn't read the Rotation binding from its database before writing the new client secret to Key Vault.", err)
		}
		row = cur
		newGraph, newConn, message, err := r.reconnect(ctx, row)
		if err != nil {
			created.Value = ""
			if ctx.Err() != nil {
				return r.interrupt(ctx, log, tg, row, lease, newSecret.KeyID)
			}
			return r.failRemoving(ctx, log, tg, row, lease, newSecret.KeyID, message, err)
		}
		tg, conn = newGraph, newConn
		kv = r.keyVault.Tenant(conn.Credentials)
	}
	tags := map[string]string{
		azure.TagAppID:    row.AppID.String(),
		azure.TagTenantID: row.EntraTenantID.String(),
		azure.TagKeyID:    newSecret.KeyID.String(),
	}
	end := attempt.End
	if newSecret.End != nil {
		end = *newSecret.End
	}
	// Record it as sent to Key Vault before it can be: SetSecret is the only
	// way a client secret's value reaches Key Vault, so every value is
	// recorded before it might, and is never marked as left with no sign it
	// did (#272). If this can't be recorded, it isn't written. A crash after
	// this only leaves a mark off, which says less.
	if r.BeforeSending != nil {
		r.BeforeSending()
	}
	if err := r.recordSeenKey(ctx, row.ID, newSecret.KeyID); err != nil {
		created.Value = ""
		if ctx.Err() != nil {
			return r.interrupt(ctx, log, tg, row, lease, newSecret.KeyID)
		}
		return r.failRemoving(ctx, log, tg, row, lease, newSecret.KeyID,
			"Lookout couldn't record in its database that it was about to write the new client secret to Key Vault, so it didn't write it.", err)
	}
	// And again just before the write, in case the Key Vault secret changed
	// while Graph created the client secret. A refusal now removes that
	// client secret, whose value goes nowhere.
	//
	// Known risk: this narrows the race but can't close it. Key Vault has no
	// conditional write (no If-Match on a secret), and a version's created
	// time is only to the second, so a version written between this check
	// and SetSecret, one Key Vault call later, is still overwritten.
	again, err := checkVaultSecret(ctx, kv, vault, row)
	if err == nil {
		// A late write of a pending one, since the first check. This
		// rotation has a client secret to deal with now, so it goes on
		// whether or not this is recorded: its own succeed goes by saw.
		saw = sawIn(saw, again)
		if err := r.recordSeen(ctx, row.ID, again); err != nil {
			log.WarnContext(ctx, "couldn't record that the Key Vault secret has a pending client secret", "error", err)
		}
	}
	if err != nil {
		created.Value = ""
		if ctx.Err() != nil {
			// Stopped, rather than refused: the value went nowhere.
			return r.interrupt(ctx, log, tg, row, lease, newSecret.KeyID)
		}
		r.vaultEvidence(ctx, log, row, err)
		removed := " Lookout removed the client secret it had just created."
		removal := r.remove(ctx, log, tg, row, newSecret.KeyID)
		if removal != nil {
			removed = fmt.Sprintf(" Lookout couldn't remove the client secret it had just created (key ID %s): it stays valid until it expires, and a later rotation records it as current, if it's the one in Key Vault, or tracks it as superseded.", newSecret.KeyID)
		}
		return r.failCheck(ctx, log, row, lease, err, conn, removed, removal)
	}
	err = kv.SetSecret(ctx, vault, row.KeyVaultSecretName, created.Value, end, tags)
	// The value is in the vault, or the write failed: either way Lookout is
	// done with it.
	created.Value = ""
	r.vaultEvidence(ctx, log, row, err)
	if err == nil {
		// Recorded before the write already; again, as a second line of
		// defence, for a mark however it came to be.
		r.recordOwnWrite(ctx, log, row.ID, newSecret.KeyID)
	}
	if err != nil {
		if !azure.SetSecretMayHaveWritten(err) {
			// Key Vault refused it, or never had it: its value went nowhere.
			message := "Lookout couldn't write the new client secret to Key Vault. " + describeKeyVault(err, conn)
			if !r.mayRemoveWritten(ctx, log, row.ID, lease, newSecret.KeyID) {
				return r.fail(ctx, log, row, lease, message+fmt.Sprintf(" Lookout left the client secret it had just created (key ID %s) in Entra, "+
					"as it couldn't make sure that no other rotation of this binding tracks it: it stays valid until it expires, and a later rotation tracks it as superseded.", newSecret.KeyID), err)
			}
			return r.failRemoving(ctx, log, tg, row, lease, newSecret.KeyID, message, err)
		}
		message := "Key Vault didn't say whether it wrote the new client secret. " + describeKeyVault(err, conn)
		found, seen := r.findOwnWrite(ctx, log, kv, vault, row, newSecret.KeyID)
		saw = append(saw, seen...)
		switch found {
		case writeFound:
			// Recorded before the write, and by the read that found it, if
			// that worked; again, as after any write that succeeded.
			r.recordOwnWrite(ctx, log, row.ID, newSecret.KeyID)
			log.WarnContext(ctx, "Key Vault didn't say whether it wrote the new client secret, but the Key Vault secret's latest version has it, so it's current",
				"key_id", newSecret.KeyID, "error", err)
			return r.succeed(ctx, log, row, lease, conn.Connection.Ref, newSecret, how, nil, saw)
		case writeUnknown:
			return r.fail(ctx, log, row, lease, message+fmt.Sprintf(" Lookout couldn't read the Key Vault secret's tags to find out, so it left the client secret it had just created "+
				"(key ID %s) in Entra: a later rotation records it as current, if it's the one in Key Vault, or tracks it as superseded.", newSecret.KeyID), err)
		}
		if cutOff(ctx) {
			// Cut off by the worker's stop, the write may still be applied:
			// removing the client secret could leave Key Vault with one that
			// no longer exists. It stays pending, for the next rotation.
			log.InfoContext(ctx, "the worker's stop cut off a Key Vault write that the Key Vault secret's tags don't show; "+
				"its client secret stays pending: the next rotation that succeeds tracks it as superseded, and one that runs once it's surely not being removed records it as current, if Key Vault has it",
				"key_id", newSecret.KeyID, "error", err)
			return r.stopped(ctx, log, row, lease, err)
		}
		message += " Its latest version still didn't have it seconds later."
		if !r.mayRemoveWritten(ctx, log, row.ID, lease, newSecret.KeyID) {
			return r.fail(ctx, log, row, lease, message+fmt.Sprintf(" Lookout left the client secret it had just created (key ID %s) in Entra, as Key Vault may have it.", newSecret.KeyID), err)
		}
		return r.failRemoving(ctx, log, tg, row, lease, newSecret.KeyID, message, err)
	}
	return r.succeed(ctx, log, row, lease, conn.Connection.Ref, newSecret, how, nil, saw)
}

// vaultConnection is the connection the binding's vault is reached with now.
func (r *Rotator) vaultConnection(ctx context.Context, row dbq.LockBindingForRotationRow) (vaultcreds.Resolved, error) {
	return vaultcreds.For(ctx, r.q, r.keys, vaultcreds.Target{
		OrganizationID: row.OrganizationID, EntraTenantID: row.EntraTenantID, RegisteredVaultID: row.RegisteredVaultID,
		Connection: vaultcreds.RefOf(row.VaultEntraTenantID, row.VaultKeyVaultConnectionID),
	})
}

// vaultEvidence asks for a check of the binding's Registered vault, if a
// rotation's call to it, which failed with err, or worked if that's nil, says
// something its recorded health doesn't. The check, which is what's recorded,
// runs within seconds; whatever keeps it from being asked for is no reason for
// the rotation to fail.
func (r *Rotator) vaultEvidence(ctx context.Context, log *slog.Logger, row dbq.LockBindingForRotationRow, err error) {
	works, ok := vaulthealth.FromRotation(err)
	if !ok || row.RegisteredVaultID == nil || r.jobs == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), evidenceTimeout)
	defer cancel()
	v, err := r.q.GetRegisteredVaultHealth(ctx, dbq.GetRegisteredVaultHealthParams{OrganizationID: row.OrganizationID, ID: *row.RegisteredVaultID})
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err == nil {
		state := vaulthealth.OfRow(v.LastTestedAt, v.LastTestedClientID, v.ClientID, v.LastTestProblem, v.FirstFailureAt, v.FailingSince)
		if !state.Health(r.Now()).Disagrees(works) {
			return
		}
		_, err = r.jobs.Insert(ctx, vaulthealth.CheckVaultArgs{VaultID: *row.RegisteredVaultID}, nil)
	}
	if err != nil {
		log.WarnContext(ctx, "couldn't ask for a health check of a vault that a rotation found working, or not, when its last one found otherwise",
			"registered_vault_id", *row.RegisteredVaultID, "error", err)
	}
}

// failRemoving fails a rotation after it created the client secret keyID,
// whose value isn't in Key Vault, removing it from Entra again. message says
// what went wrong, and it adds what became of the client secret.
func (r *Rotator) failRemoving(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, row dbq.LockBindingForRotationRow, lease, keyID uuid.UUID, message string, cause error) (Outcome, error) {
	said := azure.GraphErrorOf(cause)
	if err := r.remove(ctx, log, tg, row, keyID); err == nil {
		message += " Lookout removed the client secret it had just created, and tries again."
	} else {
		message += fmt.Sprintf(" Lookout couldn't remove the client secret it had just created (key ID %s) either: it stays valid until it expires, and a later rotation records it as current, if it's the one in Key Vault, or tracks it as superseded.", keyID)
		if said == nil {
			said = azure.GraphErrorOf(err)
		}
	}
	return r.record(ctx, log, row, lease, message, cause, nil, said)
}

// ErrVaultSecretUntagged means the latest version of a binding's Key Vault
// secret has no lookout-app-id tag, though the binding has written to it
// before: every version Lookout writes has one, so something else wrote
// it.
var ErrVaultSecretUntagged = errors.New("the Key Vault secret's latest version has no lookout-app-id tag, so something other than Lookout wrote it")

// checkVaultSecret is the overwrite-tag check before a rotation writes to
// the binding's Key Vault secret. It reads the tags of the Key Vault
// secret's latest version, and returns:
//
//   - a *SecretInUseError if their lookout-app-id tag names another app
//     registration or isn't an application ID, as creating or moving the
//     binding checks (checkOwner);
//   - ErrVaultSecretUntagged if they have no lookout-app-id tag and the
//     binding has written to this Key Vault secret before
//     (vault_verified_at). Until that first write, a version without one is
//     what the person confirmed overwriting when they created or moved the
//     binding;
//   - the error, if Lookout couldn't read them.
//
// Otherwise it returns what it read.
func checkVaultSecret(ctx context.Context, kv azure.TenantKeyVault, vault azure.VaultURI, row dbq.LockBindingForRotationRow) (azure.SecretState, error) {
	state, err := kv.Check(ctx, vault, row.KeyVaultSecretName)
	if err != nil {
		return azure.SecretState{}, err
	}
	if inUse := checkOwner(state, row.AppID); inUse != nil {
		return azure.SecretState{}, inUse
	}
	if state.Exists && row.VaultVerifiedAt != nil && strings.TrimSpace(state.Tags[azure.TagAppID]) == "" {
		return azure.SecretState{}, ErrVaultSecretUntagged
	}
	return state, nil
}

// refusal is why the overwrite-tag check refused a rotation's write.
type refusal struct {
	// appID is the application ID the latest version's lookout-app-id tag
	// names, or "" if it has none or it isn't one. Anyone who may write to
	// the vault sets its tags, so only an ID goes into the binding's last
	// error, its emails and the audit log, never the tag's text.
	appID string
	// untagged means it has no lookout-app-id tag.
	untagged bool
}

// refusalOf is the refusal err is, or nil if it's another failure.
func refusalOf(err error) *refusal {
	if errors.Is(err, ErrVaultSecretUntagged) {
		return &refusal{untagged: true}
	}
	var inUse *SecretInUseError
	if !errors.As(err, &inUse) {
		return nil
	}
	return &refusal{appID: inUse.AppID}
}

// errVaultSecretInUse is the cause a refusal for another app
// registration's tag records, and what a *SecretInUseError naming one
// says.
var errVaultSecretInUse = errors.New("the Key Vault secret's latest version is tagged as another app registration's client secret")

// errVaultSecretTagNotAppID is the cause a refusal for a lookout-app-id tag
// that isn't an application ID records, and what a *SecretInUseError
// without an AppID says.
var errVaultSecretTagNotAppID = errors.New("the Key Vault secret's latest version has a lookout-app-id tag that isn't an application ID")

// cause is the error a refusal records as its cause. It names only a valid
// application ID, never the tag's text: RotationError.Error includes it,
// and that reaches the worker's log and River's job errors in Postgres.
func (ref *refusal) cause() error {
	switch {
	case ref.untagged:
		return ErrVaultSecretUntagged
	case ref.appID != "":
		return fmt.Errorf("%w: app %s", errVaultSecretInUse, ref.appID)
	}
	return errVaultSecretTagNotAppID
}

// failCheck records a rotation that checkVaultSecret stopped, on a vault
// reached with conn. removed says what became of the client secret the
// rotation had already created, or is "" if it hadn't created one; removal is
// why Lookout couldn't remove it, if it couldn't. A refusal makes the binding
// failing at once.
func (r *Rotator) failCheck(ctx context.Context, log *slog.Logger, row dbq.LockBindingForRotationRow, lease uuid.UUID, err error, conn vaultcreds.Resolved, removed string, removal error) (Outcome, error) {
	ref := refusalOf(err)
	if ref == nil {
		return r.record(ctx, log, row, lease, "Lookout couldn't read the Key Vault secret's tags before writing to it."+removed+" "+describeKeyVault(err, conn), err,
			nil, azure.GraphErrorOf(removal))
	}
	var message string
	switch {
	case ref.untagged:
		message = fmt.Sprintf("The latest version of the Key Vault secret has no %s tag, though every version this Rotation binding writes has one: "+
			"something other than Lookout wrote it since, so Lookout refused to write over it.%s ", azure.TagAppID, removed)
	case ref.appID != "":
		message = fmt.Sprintf("The latest version of the Key Vault secret is tagged (%s) as the client secret of another app registration, app %s, "+
			"so Lookout refused to write over it: something other than this Rotation binding wrote it.%s ", azure.TagAppID, ref.appID, removed)
	default:
		message = fmt.Sprintf("The latest version of the Key Vault secret has a %s tag that isn't an application ID, so Lookout can't tell "+
			"whose client secret it holds and refused to write over it: something other than this Rotation binding wrote it.%s ", azure.TagAppID, removed)
	}
	message += fmt.Sprintf("Point this binding at another Key Vault secret, or, once nothing else uses this one, "+
		"add a version tagged %s = %s; then force a rotation.", azure.TagAppID, row.AppID)
	return r.record(ctx, log, row, lease, message, ref.cause(), ref, azure.GraphErrorOf(removal))
}

// orphanReads is how often a rotation whose addPassword answer was lost
// reads the app registration looking for the client secret, RemoveWait
// apart: Graph's reads can lag its writes.
const orphanReads = 3

// mayHaveActed reports whether an addPassword failure leaves it unclear
// whether Graph created the client secret (azure.AddPasswordMayHaveActed).
func mayHaveActed(err error) bool { return azure.AddPasswordMayHaveActed(err) }

// errAttemptClaimed means an orphan sweep resolved the attempt first,
// claiming its client secret as an orphan to delete.
var errAttemptClaimed = errors.New("an orphan sweep claimed the attempt's client secret")

// trackPending records secret, which attempt created, as pending on the
// binding, and resolves attempt, in one transaction: so a client secret
// Lookout tracks is never one its attempt might still claim as an orphan.
// If a sweep resolved the attempt first, it records nothing and fails with
// errAttemptClaimed: the client secret's value must go nowhere. It locks the
// app registration first (inAppTx). It's for a client secret found by its
// name (findOrphans), whose value went nowhere, so it records no lease start:
// the lease it was created under may be an interrupted rotation's.
func (r *Rotator) trackPending(ctx context.Context, row dbq.LockBindingForRotationRow, attempt orphans.Attempt, secret azure.ClientSecret) error {
	return r.inAppTx(ctx, row.AppRegistrationID, func(_ pgx.Tx, q *dbq.Queries) error {
		return track(ctx, q, row, attempt, secret, false)
	})
}

// track is trackPending, inside q. underLease is whether the rotation that
// holds the binding's lease has just created secret, so that it records when
// that lease began.
func track(ctx context.Context, q *dbq.Queries, row dbq.LockBindingForRotationRow, attempt orphans.Attempt, secret azure.ClientSecret, underLease bool) error {
	if err := q.InsertPendingClientSecret(ctx, dbq.InsertPendingClientSecretParams{
		BindingID: row.ID, AppRegistrationID: row.AppRegistrationID, KeyID: secret.KeyID, EndAt: secret.End, CreatedUnderLease: underLease,
	}); err != nil {
		return err
	}
	key := secret.KeyID
	n, err := q.ResolveAttempt(ctx, dbq.ResolveAttemptParams{ID: attempt.ID, KeyID: &key})
	if err != nil {
		return fmt.Errorf("resolve the attempt: %w", err)
	}
	if n == 0 {
		return errAttemptClaimed
	}
	return nil
}

// resolveAttempt resolves an attempt, logging a failure: one left
// unresolved only means a sweep looks for its client secret.
func (r *Rotator) resolveAttempt(ctx context.Context, log *slog.Logger, q *dbq.Queries, id uuid.UUID, key *uuid.UUID) {
	if _, err := q.ResolveAttempt(ctx, dbq.ResolveAttemptParams{ID: id, KeyID: key}); err != nil {
		log.WarnContext(ctx, "couldn't resolve a rotation's attempt", "attempt_id", id, "error", err)
	}
}

// findOrphans looks, up to reads times, for the client secret on the app
// registration that attempt created: the one with its exact display name
// and about its expiry (orphans.Match) that no binding tracks, nor another
// attempt created. If several are, it can't tell which, and acts on none
// (orphans.Ambiguous). Without remove, for an interrupted rotation, it
// records the one it found as pending, so a successful rotation tracks it
// as superseded, and returns 1.
//
// With remove, it's an orphaned client secret, whose value Lookout never
// had, and the Organization's Orphan handling, which it returns, decides:
// under Delete it records it as pending, removes it from Entra, and records
// the deletion (orphans.Deleted), returning 1 if it removed it; under
// Report only it leaves it in Entra and reports it once (orphans.Found),
// returning 1 if it found it.
func (r *Rotator) findOrphans(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, row dbq.LockBindingForRotationRow,
	attempt orphans.Attempt, reads int, remove bool,
) (int, orphans.Handling) {
	look, record := r.orphansFor()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), look)
	defer cancel()
	// What it records once it has removed the client secret, or couldn't,
	// has the end of the look's time kept for it: the removal can't use it.
	recordCtx := ctx
	ctx, done := context.WithTimeout(recordCtx, look-record)
	defer done()
	handling := orphans.Delete
	if remove {
		h, err := orphans.HandlingOf(ctx, r.q, row.OrganizationID)
		if err != nil {
			log.WarnContext(ctx, "couldn't read the Orphan handling, so didn't look for a rotation's orphaned client secret", "error", err)
			return 0, ""
		}
		handling = h
	}
	excluded, err := orphans.Tracked(ctx, r.q, row.AppRegistrationID, attempt.ID)
	if err != nil {
		log.WarnContext(ctx, "couldn't list the tracked client secrets", "error", err)
		return 0, handling
	}
	var found []azure.ClientSecret
	for read := 1; read <= reads; read++ {
		app, err := tg.Application(ctx, row.ObjectID)
		if err != nil {
			log.WarnContext(ctx, "couldn't read the app registration to look for a rotation's client secret", "error", err)
			return 0, handling
		}
		if found = orphans.Match(attempt, app.ClientSecrets, excluded); len(found) > 0 || read == reads {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(r.RemoveWait):
		}
	}
	switch {
	case len(found) == 0:
		return 0, handling
	case len(found) > 1:
		log.WarnContext(ctx, "several client secrets have a rotation's display name, so Lookout can't tell which it created, and leaves them all", "client_secrets", len(found))
		if err := r.inOrgTx(ctx, row.OrganizationID, func(_ pgx.Tx, q *dbq.Queries) error {
			return orphans.Ambiguous(ctx, q, attempt.ID, r.orphan(row, found[0]), found)
		}); err != nil {
			log.WarnContext(ctx, "couldn't record an ambiguous attempt", "error", err)
		}
		return 0, handling
	}
	s := found[0]
	if remove && handling == orphans.ReportOnly {
		log.WarnContext(ctx, "found an orphaned client secret a rotation created without hearing of it; Orphan handling is Report only, so it stays in Entra",
			"key_id", s.KeyID)
		reported := false
		if err := r.inOrgTx(ctx, row.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
			ok, err := orphans.Still(ctx, q, row.AppRegistrationID, attempt.ID, s.KeyID)
			if err != nil || !ok {
				return err
			}
			reported = true
			return orphans.RecordFound(ctx, tx, q, r.recorder, attempt.ID, r.orphan(row, s), handling)
		}); err != nil {
			log.WarnContext(ctx, "couldn't report an orphaned client secret", "key_id", s.KeyID, "error", err)
			return 0, handling
		}
		if !reported {
			return 0, handling
		}
		return 1, handling
	}
	if err := r.trackPending(ctx, row, attempt, s); err != nil {
		log.WarnContext(ctx, "couldn't record a rotation's client secret as pending", "key_id", s.KeyID, "error", err)
		return 0, handling
	}
	log.WarnContext(ctx, "found a client secret a rotation created without hearing of it", "key_id", s.KeyID, "removing", remove)
	if !remove {
		return 1, handling
	}
	// Within the look's own time, not a minute more.
	if r.removeIn(ctx, log, tg, row, s.KeyID) != nil {
		return 0, handling
	}
	if err := r.inOrgTx(recordCtx, row.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
		return orphans.Deleted(recordCtx, tx, q, r.recorder, r.orphan(row, s))
	}); err != nil {
		log.WarnContext(ctx, "couldn't record the deletion of an orphaned client secret", "key_id", s.KeyID, "error", err)
	}
	return 1, handling
}

// orphansFor is OrphansFor and OrphanRecordFor, or their defaults.
func (r *Rotator) orphansFor() (look, record time.Duration) {
	look, record = orphansTimeout, orphanRecordTimeout
	if r.OrphansFor > 0 && r.OrphanRecordFor > 0 && r.OrphanRecordFor < r.OrphansFor {
		look, record = r.OrphansFor, r.OrphanRecordFor
	}
	return look, record
}

// orphan is s, an orphaned client secret on the binding's app registration,
// as package orphans records it: its Recipients are the binding's.
func (r *Rotator) orphan(row dbq.LockBindingForRotationRow, s azure.ClientSecret) orphans.Orphan {
	return orphans.Orphan{
		OrganizationID: row.OrganizationID, OrganizationName: row.OrganizationName,
		AppRegistrationID: row.AppRegistrationID, AppID: row.AppID, EntraTenantID: row.EntraTenantID,
		AppRegistrationName: row.AppRegistrationName, TeamID: row.TeamID, TeamName: deref(row.TeamName),
		ExtraRecipients: row.ExtraRecipients, Secret: s, AppRegistrationURL: r.appRegistrationURL(row),
		FoundBy: orphans.FoundByRotation,
	}
}

// removeAttempts is how often a failed rotation tries to remove the client
// secret it created, RemoveWait apart: Graph may not have seen a client
// secret it created moments ago.
const (
	removeAttempts = 4
	removeWait     = 3 * time.Second
)

// remove deletes a client secret a failed rotation created, and forgets it
// was pending. It fails with why, if Entra didn't remove it.
func (r *Rotator) remove(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, row dbq.LockBindingForRotationRow, keyID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeTimeout)
	defer cancel()
	return r.removeIn(ctx, log, tg, row, keyID)
}

// removeIn is remove, within ctx's deadline.
func (r *Rotator) removeIn(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, row dbq.LockBindingForRotationRow, keyID uuid.UUID) error {
	var err error
	for attempt := 1; ; attempt++ {
		if err = tg.RemovePassword(ctx, row.ObjectID, keyID); err == nil || attempt == removeAttempts || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(r.RemoveWait):
		}
	}
	if err != nil {
		log.WarnContext(ctx, "couldn't remove the client secret a failed rotation created; the next successful rotation tracks it as superseded",
			"key_id", keyID, "error", err)
		return err
	}
	if err := r.q.DeletePendingClientSecret(ctx, dbq.DeletePendingClientSecretParams{BindingID: row.ID, KeyID: keyID}); err != nil {
		log.WarnContext(ctx, "couldn't forget a removed client secret", "key_id", keyID, "error", err)
	}
	return nil
}

// lockOutcome locks the Organization for key share, then the binding,
// inside q, for recording a rotation's outcome. It reports false if the
// binding is gone, or no longer holds lease. The Organization comes first,
// as for every change that locks both, so the two never deadlock.
func (r *Rotator) lockOutcome(ctx context.Context, q *dbq.Queries, row dbq.LockBindingForRotationRow, lease uuid.UUID) (dbq.LockBindingForRotationRow, bool, error) {
	if err := q.LockOrganizationForKeyShare(ctx, row.OrganizationID); err != nil {
		return row, false, fmt.Errorf("lock the Organization: %w", err)
	}
	cur, err := q.LockBindingForRotation(ctx, row.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, false, nil
	}
	if err != nil {
		return row, false, fmt.Errorf("lock the Rotation binding: %w", err)
	}
	if cur.RotationLease == nil || *cur.RotationLease != lease {
		return row, false, nil
	}
	return cur, true, nil
}

// succeed records a rotation that wrote secret to Key Vault: it's now
// current, the old current client secret and any an interrupted rotation
// left pending are superseded, and Rotated goes out. wroteAs is the connection
// it wrote with, and how what it did about the propagation wait.
//
// interrupted, if set, is secret as an earlier rotation, which was
// interrupted after it wrote it, left it. Lookout knows neither which
// connection that wrote with nor how it waited.
//
// A pending client secret it supersedes is marked as left by an interrupted
// rotation only if Lookout has no sign its value reached a Key Vault secret
// (#272): it was never sent to Key Vault or seen there (seen_in_vault: the
// rotation that created it records it before its write, and a rotation's
// overwrite-tag checks and the reads after a lost answer record what they
// find; or saw, the key IDs this one's checks found, whether or not the
// database recorded them). The record before the write comes before the only
// write, so one never recorded as sent never reached Key Vault, wherever the
// binding was then.
func (r *Rotator) succeed(ctx context.Context, log *slog.Logger, row dbq.LockBindingForRotationRow, lease uuid.UUID, wroteAs vaultcreds.Ref, secret azure.ClientSecret,
	how waited, interrupted *left, saw []uuid.UUID,
) (Outcome, error) {
	var interruptedAt, interruptedLease *time.Time
	if interrupted != nil {
		interruptedAt, interruptedLease = &interrupted.createdAt, &interrupted.leaseStartedAt
	}
	// Record it even if the job's context ends now: the vault holds the new
	// value.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outcomeTimeout)
	defer cancel()
	err := inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
		cur, ok, err := r.lockOutcome(ctx, q, row, lease)
		if err != nil || !ok {
			if err == nil {
				log.InfoContext(ctx, "the Rotation binding was deleted or taken over while it rotated; the client secret it wrote stays in Entra",
					"key_id", secret.KeyID)
			}
			return err
		}
		superseded, err := retireCurrent(ctx, q, cur.ID, cur.AppRegistrationID, cur.CurrentKeyID, cur.BrokenAt != nil)
		if err != nil {
			return err
		}
		pending, err := q.ListPendingClientSecrets(ctx, cur.ID)
		if err != nil {
			return fmt.Errorf("list pending client secrets: %w", err)
		}
		for _, p := range pending {
			if p.KeyID != secret.KeyID {
				if err := q.TrackSupersededClientSecret(ctx, dbq.TrackSupersededClientSecretParams{
					BindingID: cur.ID, AppRegistrationID: cur.AppRegistrationID, KeyID: p.KeyID, EndAt: p.EndAt,
					Interrupted: !p.SeenInVault && !slices.Contains(saw, p.KeyID),
				}); err != nil {
					return fmt.Errorf("track an interrupted rotation's client secret: %w", err)
				}
			}
			if err := q.DeletePendingClientSecret(ctx, dbq.DeletePendingClientSecretParams{BindingID: cur.ID, KeyID: p.KeyID}); err != nil {
				return fmt.Errorf("forget a pending client secret: %w", err)
			}
		}
		if err := q.InsertBindingClientSecret(ctx, dbq.InsertBindingClientSecretParams{
			BindingID: cur.ID, AppRegistrationID: cur.AppRegistrationID, KeyID: secret.KeyID, Role: roleCurrent, EndAt: secret.End,
			// Its value is in the binding's Key Vault secret: this rotation wrote it.
			Written: true,
		}); err != nil {
			return fmt.Errorf("record the new current client secret: %w", err)
		}
		// Anything Lookout writes to Entra goes into the mirror at once.
		if err := q.UpsertClientSecret(ctx, dbq.UpsertClientSecretParams{
			AppRegistrationID: cur.AppRegistrationID, KeyID: secret.KeyID, DisplayName: secret.DisplayName, Hint: secret.Hint,
			StartAt: secret.Start, EndAt: secret.End,
		}); err != nil {
			return fmt.Errorf("mirror the new client secret: %w", err)
		}
		// The write was to the binding's vault and name, unless they, the
		// Registered vault it's on, or the connection recorded for an
		// unregistered one, changed while it rotated: each is a move. It proves
		// Lookout may write there, unless a Registered vault's connection
		// changed.
		wrote := cur.VaultUri == row.VaultUri && cur.KeyVaultSecretName == row.KeyVaultSecretName &&
			sameID(cur.RegisteredVaultID, row.RegisteredVaultID) &&
			sameID(cur.VaultEntraTenantID, row.VaultEntraTenantID) && sameID(cur.VaultKeyVaultConnectionID, row.VaultKeyVaultConnectionID)
		verified := wrote && reachedWith(cur) == wroteAs && interruptedAt == nil
		if err := q.RecordRotationSucceeded(ctx, dbq.RecordRotationSucceededParams{
			ID: cur.ID, Wrote: wrote, Verified: verified, InterruptedAt: interruptedAt, InterruptedLeaseStartedAt: interruptedLease,
		}); err != nil {
			return fmt.Errorf("record the rotation: %w", err)
		}
		forced := cur.RotationRequestedAt != nil && (interruptedAt == nil || !cur.RotationRequestedAt.After(*interruptedAt))
		// A binding created with a new client secret has none until now
		// (Binding.AwaitingFirst).
		first := cur.CurrentKeyID == nil && cur.BrokenAt == nil
		d := map[string]any{
			"appRegistrationId": cur.AppRegistrationID.String(), "appRegistration": cur.AppRegistrationName,
			"vaultUri": cur.VaultUri, "keyVaultSecretName": cur.KeyVaultSecretName,
			"newKeyId": secret.KeyID.String(), "expiresAt": secret.End, "forced": forced, "waited": how.waited,
		}
		vaultDetails(d, cur.RegisteredVaultID, cur.RegisteredVaultName)
		if interruptedAt != nil {
			delete(d, "waited")
			d["interrupted"] = true
		}
		if w := how.writeNow; w != nil {
			d["writeNowAt"] = w.at
			if w.by != nil {
				d["writeNowBy"] = w.by.String()
			}
		}
		if superseded {
			d["supersededKeyId"] = cur.CurrentKeyID.String()
		}
		if cur.BrokenAt != nil {
			// A rotation of a Broken binding repairs it.
			d["repaired"] = true
		}
		if first {
			d["first"] = true
		}
		if cur.TeamName != nil {
			d["team"] = *cur.TeamName
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &cur.OrganizationID, Actor: audit.System(), Action: audit.BindingRotated,
			TargetType: audit.TargetRotationBinding, TargetID: cur.ID.String(), Details: d,
			Related: rowRelated(cur),
		}); err != nil {
			return err
		}
		data := notify.RotatedData{
			OrganizationName: cur.OrganizationName, TeamName: deref(cur.TeamName), AppRegistrationName: cur.AppRegistrationName,
			VaultURI: cur.VaultUri, KeyVaultSecretName: cur.KeyVaultSecretName, NewKeyID: secret.KeyID.String(),
			Forced: forced, First: first, AppRegistrationURL: r.appRegistrationURL(cur), RotationBindingURL: r.bindingURL(cur),
		}
		if secret.End != nil {
			data.ExpiresAt = *secret.End
		}
		if superseded {
			data.SupersededKeyID = cur.CurrentKeyID.String()
			data.SupersededExpiresAt = cur.CurrentEndAt
			data.SupersededExpired = cur.CurrentEndAt != nil && !cur.CurrentEndAt.After(r.Now())
		}
		keys := []uuid.UUID{secret.KeyID}
		if superseded {
			keys = append(keys, keyIDs(cur.CurrentKeyID)...)
		}
		_, err = r.recorder.Record(ctx, tx, cur.OrganizationID, notify.Event{
			Kind: notify.KindRotated, Addresses: cur.ExtraRecipients, TeamMembersOf: cur.TeamID,
			AppRegistrationID: &cur.AppRegistrationID, KeyIDs: keys, Data: data,
		})
		return err
	})
	if err != nil {
		return OutcomeFailed, err
	}
	r.count(OutcomeRotated)
	log.InfoContext(ctx, "rotated a client secret", "key_id", secret.KeyID)
	return OutcomeRotated, nil
}

// reachedWith is the connection that the binding's vault is reached with, as
// it was when row was read.
func reachedWith(row dbq.LockBindingForRotationRow) vaultcreds.Ref {
	if id := row.VaultConnectionKeyVaultID; id != nil {
		return vaultcreds.KeyVaultRef(*id)
	}
	return vaultcreds.EntraRef(row.VaultConnectionEntraTenantID)
}

// fail records a failed rotation, ending its lease, and returns the
// *RotationError the job retries on. message must never hold a value.
func (r *Rotator) fail(ctx context.Context, log *slog.Logger, row dbq.LockBindingForRotationRow, lease uuid.UUID, message string, cause error) (Outcome, error) {
	return r.record(ctx, log, row, lease, message, cause, nil, azure.GraphErrorOf(cause))
}

// record records a failed rotation, as fail does. With ref, the
// overwrite-tag check refused it: the binding is failing at once, and the
// audit entry is RotationRefused, saying why. With said, Microsoft Graph
// refused a call the rotation made: the last error ends with what Graph
// said, wherever it's shown, and the audit entry has it too.
func (r *Rotator) record(ctx context.Context, log *slog.Logger, row dbq.LockBindingForRotationRow, lease uuid.UUID, message string, cause error,
	ref *refusal, said *azure.GraphError,
) (Outcome, error) {
	if cutOff(ctx) {
		// The worker's stop cut it off, whatever it then failed at: that's no
		// failure, and the next worker tries again.
		return r.stopped(ctx, log, row, lease, cause)
	}
	message = azure.EndWithSaid(message, said, maxErrorLength)
	failure := &RotationError{Message: message, Err: cause}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outcomeTimeout)
	defer cancel()
	err := inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
		cur, ok, err := r.lockOutcome(ctx, q, row, lease)
		if err != nil || !ok {
			return err
		}
		failures := cur.ConsecutiveFailures + 1
		failing := ref != nil || failures >= MaxFailures || (cur.CurrentEndAt != nil && cur.CurrentEndAt.Before(r.Now().Add(FailingWithin)))
		failure.Failing = failing || cur.FailingSince != nil
		updated, err := q.RecordRotationFailed(ctx, dbq.RecordRotationFailedParams{ID: cur.ID, LastError: &message, Failing: failing})
		if err != nil {
			return fmt.Errorf("record the failed rotation: %w", err)
		}
		d := map[string]any{
			"appRegistrationId": cur.AppRegistrationID.String(), "appRegistration": cur.AppRegistrationName,
			"vaultUri": cur.VaultUri, "keyVaultSecretName": cur.KeyVaultSecretName,
			"error": message, "failures": updated.ConsecutiveFailures, "failing": failing,
		}
		vaultDetails(d, cur.RegisteredVaultID, cur.RegisteredVaultName)
		audit.GraphDetails(d, said)
		action := audit.RotationFailed
		if ref != nil {
			action = audit.RotationRefused
			d["untagged"] = ref.untagged
			if ref.appID != "" {
				d["keyVaultSecretAppId"] = ref.appID
			}
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &cur.OrganizationID, Actor: audit.System(), Action: action,
			TargetType: audit.TargetRotationBinding, TargetID: cur.ID.String(), Details: d,
			Related: rowRelated(cur),
		}); err != nil {
			return err
		}
		if !failing || cur.FailingSince != nil {
			return nil
		}
		// It's become failing: tell its recipients and every Organization
		// admin, once.
		_, err = r.recorder.Record(ctx, tx, cur.OrganizationID, notify.Event{
			Kind: notify.KindRotationFailed, Addresses: cur.ExtraRecipients, TeamMembersOf: cur.TeamID, OrganizationAdmins: true,
			AppRegistrationID: &cur.AppRegistrationID, KeyIDs: keyIDs(cur.CurrentKeyID),
			Data: notify.RotationFailedData{
				OrganizationName: cur.OrganizationName, TeamName: deref(cur.TeamName), AppRegistrationName: cur.AppRegistrationName,
				VaultURI: cur.VaultUri, KeyVaultSecretName: cur.KeyVaultSecretName, Failures: int(updated.ConsecutiveFailures),
				Error: message, CurrentExpiresAt: cur.CurrentEndAt, AppRegistrationURL: r.appRegistrationURL(cur),
				RotationBindingURL: r.bindingURL(cur),
			},
		})
		return err
	})
	if err != nil {
		return OutcomeFailed, errors.Join(failure, err)
	}
	r.count(OutcomeFailed)
	if ref != nil {
		log.WarnContext(ctx, "refused a rotation: something other than this binding wrote the Key Vault secret's latest version",
			"vault", row.VaultUri, "secret_app_id", ref.appID, "untagged", ref.untagged, "error", failure)
	} else {
		log.WarnContext(ctx, "a rotation failed", "error", failure)
	}
	return OutcomeFailed, failure
}

// mayRotate reports whether a binding in its state may rotate at all: not
// while it's paused, and while it's broken only once a rotation has been
// asked for since it broke, as a repair.
func mayRotate(pausedAt, brokenAt, requestedAt *time.Time) bool {
	switch {
	case pausedAt != nil:
		return false
	case brokenAt != nil:
		return requestedAt != nil && requestedAt.After(*brokenAt)
	}
	return true
}

// pausedAt is when the binding was paused. An app registration that a sync
// has just found deleted in Entra pauses its bindings at once, before the
// sync's reconcile records it.
func pausedAt(row dbq.LockBindingForRotationRow) *time.Time {
	if row.PausedAt != nil {
		return row.PausedAt
	}
	return row.DeletedInEntraAt
}

// retireCurrent ends the turn of a binding's current client secret, for a
// rotation or a repair that replaces it: it's superseded, valid until it
// expires, unless the binding is broken and it's gone from the mirror,
// when it's forgotten. It reports whether it was superseded.
func retireCurrent(ctx context.Context, q *dbq.Queries, bindingID, appRegistrationID uuid.UUID, current *uuid.UUID, broken bool) (bool, error) {
	if current == nil {
		return false, nil
	}
	if broken {
		there, err := q.IsClientSecretMirrored(ctx, dbq.IsClientSecretMirroredParams{AppRegistrationID: appRegistrationID, KeyID: *current})
		if err != nil {
			return false, fmt.Errorf("look for the current client secret in the mirror: %w", err)
		}
		if !there {
			if _, err := q.DeleteCurrentClientSecret(ctx, bindingID); err != nil {
				return false, fmt.Errorf("forget the missing current client secret: %w", err)
			}
			return false, nil
		}
	}
	n, err := q.SupersedeCurrentClientSecret(ctx, bindingID)
	if err != nil {
		return false, fmt.Errorf("supersede the current client secret: %w", err)
	}
	return n > 0, nil
}

func (r *Rotator) count(o Outcome) {
	if r.outcomes != nil {
		r.outcomes.WithLabelValues(string(o)).Inc()
	}
}

// appRegistrationURL is the app registration's page, or "" if the worker
// doesn't know LOOKOUT_PUBLIC_BASE_URL.
func (r *Rotator) appRegistrationURL(row dbq.LockBindingForRotationRow) string {
	if r.baseURL == "" {
		return ""
	}
	return r.baseURL + "/o/" + row.OrganizationSlug + "/app-registrations/" + row.AppRegistrationID.String()
}

// bindingURL is the binding's page, or "" if the worker doesn't know
// LOOKOUT_PUBLIC_BASE_URL.
func (r *Rotator) bindingURL(row dbq.LockBindingForRotationRow) string {
	if r.baseURL == "" {
		return ""
	}
	return r.appRegistrationURL(row) + "/bindings/" + row.ID.String()
}

// rotatableRow is Rotatable for the rotation's view of the binding.
func rotatableRow(row dbq.LockBindingForRotationRow) error {
	switch {
	case row.IsEntraConnection || row.IsMailConnection || row.IsKeyVaultConnection:
		return ErrConnectionApp
	case row.TeamID == nil:
		return ErrNotClaimed
	case row.DeletedInEntraAt != nil:
		return ErrDeletedInEntra
	case !row.WriteAccess:
		mode := azure.WriteMode("")
		if row.WriteMode != nil {
			mode = azure.WriteMode(*row.WriteMode)
		}
		return &WriteModeError{Mode: mode}
	}
	return nil
}

// describe says, for a binding's last error and the Rotation failed email,
// why Lookout may not rotate it now.
func describe(err error) string {
	var wm *WriteModeError
	switch {
	case errors.As(err, &wm):
		return WriteModeAdvice(wm.Mode)
	case errors.Is(err, ErrDeletedInEntra):
		return "The app registration was deleted in Entra, so Lookout can't create a client secret on it. Restore it in Entra within 30 days of its deletion."
	case errors.Is(err, ErrConnectionApp):
		return "This is a connection's app registration, so Lookout doesn't rotate its client secrets into a Key Vault."
	case errors.Is(err, ErrNotClaimed):
		return "No Team claims the app registration any more."
	}
	return err.Error()
}

// WriteModeAdvice says why an Entra tenant's write mode stops Lookout
// creating client secrets on an app registration, and what to do.
func WriteModeAdvice(mode azure.WriteMode) string {
	switch mode {
	case azure.WriteModeOwnedOnly:
		return "This Entra tenant's connection is Owned-only, and Lookout isn't one of this app registration's Entra owners, so it can't create client secrets on it. Add the Entra connection's service principal as an owner of the app registration in Entra, refresh the app registration, then try again."
	case azure.WriteModeReadOnly:
		return "This Entra tenant's connection only has Application.Read.All, so Lookout can't create client secrets in it. Grant Application.ReadWrite.All (Tenant-wide), or Application.ReadWrite.OwnedBy (Owned-only), with admin consent, then ask an Organization admin to test the connection."
	case azure.WriteModeInsufficient:
		return "This Entra tenant's connection lacks the Microsoft Graph permissions Lookout needs. " + azure.ProblemConsentMissing.Advice()
	}
	return "Lookout hasn't detected this Entra tenant's write mode yet. Ask an Organization admin to test the Entra connection, then try again."
}

// describeGraph says why Graph wouldn't create the client secret.
func describeGraph(err error) string {
	if errors.Is(err, azure.ErrNotFound) {
		return "Microsoft Graph says the app registration is gone from Entra, so Lookout couldn't create a client secret on it."
	}
	var ce *azure.ConnectionError
	if errors.As(err, &ce) {
		if ce.Problem == azure.ProblemConsentMissing {
			return "Microsoft Graph refused to create a client secret on the app registration: the Entra connection may not write to it. Check the connection's write mode, and in Owned-only mode that it's one of the app registration's Entra owners."
		}
		return "Microsoft Graph didn't create the client secret. " + ce.Problem.Advice()
	}
	if azure.GraphErrorOf(err) != nil {
		// What Graph said follows (record).
		return "Microsoft Graph didn't create the client secret. Lookout tries again."
	}
	return "Microsoft Graph didn't create the client secret. Lookout tries again; if it keeps failing, check Lookout's logs."
}

// describeMasterKey says that Lookout can't open the Entra connection's client
// secret.
func (r *Rotator) describeMasterKey() string {
	return "Lookout can't open the Entra connection's client secret with its master key. Check that " + r.keys.Source() + " lists every key version in use."
}

// describeConnection says why Lookout couldn't get the vault's connection,
// conn, which it never names: Teams see it.
func (r *Rotator) describeConnection(err error, conn vaultcreds.Resolved) string {
	switch {
	case errors.Is(err, vaultcreds.ErrNotFound):
		return "The connection Lookout reaches this vault with is gone. Edit the binding to use another vault."
	case !errors.Is(err, entra.ErrConnectionUnavailable):
		return "Lookout couldn't read, from its database, which connection it reaches this vault with. It tries again."
	case conn.RegisteredVault != "":
		return fmt.Sprintf("Lookout can't open the client secret of the connection it reaches the Registered vault %q with, with its master key. Check that %s lists every key version in use.",
			conn.RegisteredVault, r.keys.Source())
	case conn.Chosen:
		return "Lookout can't open, with its master key, the client secret of the " + azure.ChosenThen + ". Check that " + r.keys.Source() + " lists every key version in use."
	}
	return r.describeMasterKey()
}

// describeKeyVault says why the Key Vault call failed, on a vault reached
// with conn.
func describeKeyVault(err error, conn vaultcreds.Resolved) string {
	var kv *azure.KeyVaultError
	if errors.As(err, &kv) {
		return conn.Advice(kv, true)
	}
	return "Lookout tries again; if it keeps failing, check Lookout's logs."
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// RotateWorker is the River worker for RotateArgs.
type RotateWorker struct {
	river.WorkerDefaults[RotateArgs]
	Rotator *Rotator
}

// Timeout implements river.Worker (JobTimeout).
func (w *RotateWorker) Timeout(*river.Job[RotateArgs]) time.Duration {
	return JobTimeout
}

// Work implements river.Worker. A failed rotation returns its error, so
// River retries it with backoff. An interrupted one is snoozed: it runs again
// soon, without counting as an attempt. So is one that succeeded while a
// rotation was forced, whose own job River dropped as this one ran (RotateArgs
// are unique): it runs again at once, rather than on the scheduler's next
// pass.
//
// Once the binding is failing, a job tries once: it isn't retried, and the
// scheduler tries again every RetryFailingEvery, or when someone asks.
func (w *RotateWorker) Work(ctx context.Context, job *river.Job[RotateArgs]) error {
	// From the job's start, so that what runs after it fits in the job's
	// timeout, though the rotation goes on to another.
	ctx, cancel := context.WithTimeout(ctx, RotateTimeout(w.Rotator.propagationWait))
	defer cancel()
	out, err := w.Rotator.Rotate(ctx, job.Args.BindingID)
	if errors.Is(err, ErrInterrupted) {
		return river.JobSnooze(interruptSnooze)
	}
	if err == nil && out == OutcomeRotated && w.Rotator.requestedAgain(ctx, job.Args.BindingID) {
		return river.JobSnooze(0)
	}
	var failure *RotationError
	if errors.As(err, &failure) && failure.Failing {
		return river.JobCancel(err)
	}
	return err
}

// requestedAgain reports whether a rotation of the binding is still asked for,
// once one has succeeded: one forced as it ran. If it can't tell, it says no,
// and the scheduler finds it.
func (r *Rotator) requestedAgain(ctx context.Context, bindingID uuid.UUID) bool {
	again, err := r.q.IsRotationRequested(ctx, bindingID)
	if err != nil && ctx.Err() != nil {
		// The job's time is up, or the worker is stopping.
		return false
	}
	if err != nil {
		r.log.WarnContext(ctx, "couldn't read whether a rotation is still asked for; the scheduler queues it if it is", "binding_id", bindingID, "error", err)
		return false
	}
	return again
}

// ScheduleRotationsArgs are the (empty) arguments of the periodic job that
// queues a rotation of each binding due one.
type ScheduleRotationsArgs struct{}

// Kind implements river.JobArgs.
func (ScheduleRotationsArgs) Kind() string { return "schedule_rotations" }

// ScheduleRotationsWorker queues a RotateArgs job for each binding due a
// rotation: one was asked for, or its current client secret expires
// within its rotation threshold. A binding whose rotation is still queued
// or running is skipped: the job is unique per binding.
type ScheduleRotationsWorker struct {
	river.WorkerDefaults[ScheduleRotationsArgs]
	Queries *dbq.Queries
	Log     *slog.Logger
}

// Work implements river.Worker.
func (w *ScheduleRotationsWorker) Work(ctx context.Context, _ *river.Job[ScheduleRotationsArgs]) error {
	ids, err := DueBindings(ctx, w.Queries)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	params := make([]river.InsertManyParams, len(ids))
	for i, id := range ids {
		params[i] = river.InsertManyParams{Args: RotateArgs{BindingID: id}}
	}
	if _, err := river.ClientFromContext[pgx.Tx](ctx).InsertMany(ctx, params); err != nil {
		return fmt.Errorf("queue rotations: %w", err)
	}
	w.Log.DebugContext(ctx, "queued rotations", "bindings", len(ids))
	return nil
}

// DueBindings lists the bindings a rotation is due for, as the scheduler
// queues them.
func DueBindings(ctx context.Context, q *dbq.Queries) ([]uuid.UUID, error) {
	builtin := rotationpolicy.Builtin().RotationThreshold.Days
	threshold := int32Ptr(&builtin)
	if threshold == nil {
		return nil, errors.New("the built-in rotation threshold is out of range")
	}
	ids, err := q.ListBindingsDueForRotation(ctx, dbq.ListBindingsDueForRotationParams{
		BuiltinThresholdDays: *threshold,
		RetryFailingSecs:     int32(RetryFailingEvery / time.Second),
	})
	if err != nil {
		return nil, fmt.Errorf("list Rotation bindings due a rotation: %w", err)
	}
	return ids, nil
}
