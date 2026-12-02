// Package worker runs Lookout's background jobs on River.
//
// Its jobs:
//   - a no-op heartbeat that proves the worker is running: it runs on start
//     and then every minute, and counts itself in
//     lookout_worker_heartbeats_total;
//   - a purge of expired sign-in attempts, every 15 minutes;
//   - delivering notification events (package notify), which domain code
//     queues in the transaction that records them;
//   - notification maintenance, every hour: deliveries left claimed by an
//     interrupted attempt become unknown, events and deliveries older than
//     90 days are deleted, and so are the old scheduled-event occurrences of
//     client secrets Lookout no longer mirrors, and addPassword attempts
//     a week after the last of their kind (orphans.PurgeAttempts);
//   - every ScheduleEntraSyncsInterval, a job that queues a sync of each
//     Entra tenant whose Organization's sync interval has passed, and the
//     sync jobs themselves (entrasync.go);
//   - every hour, dropping app registrations deleted in Entra more than 30
//     days ago (dropdeleted.go);
//   - every bindings.ScheduleRotationsInterval, a job that queues a
//     rotation of each Rotation binding that's due one, and the rotation
//     jobs themselves (package bindings), which the API also queues, on a
//     queue of their own, bindings.QueueRotations, since each may wait for
//     minutes before it writes to Key Vault;
//   - every bindings.ScheduleCleanupsInterval, a job that queues a cleanup
//     of each Rotation binding with superseded client secrets that have
//     expired, and the cleanup jobs themselves, which forced cleanup also
//     queues, and the jobs that clean up the Expired client secrets a Team
//     owner or an Organization admin asked for (bindings.CleanUpExpiredWorker),
//     which the API queues and the same job queues again for any they
//     missed; with a syncer, the same job queues a re-read of each Entra
//     tenant's app registrations that have a Rotation binding, which reads
//     their client secrets live, drops those gone from Entra from the
//     mirror and reconciles the bindings, so a Broken binding is found
//     within a cleanup run even when delta sync misses the deletion, and
//     then sweeps the Entra tenant for orphaned client secrets, those of
//     this deployment's addPassword attempts that never resolved, as the
//     Organization's Orphan handling says (bindings.RereadWorker, package
//     orphans);
//   - after each sync of an Entra tenant, reconciling its Rotation
//     bindings' states with the mirror: Broken bindings, and pausing and
//     resuming those whose app registration is deleted in Entra or
//     restored (bindings.Rotator.Reconcile, wired as the syncer's
//     OnSynced);
//   - every selfrotation.ScheduleInterval, a job that queues a look at each
//     connection's client secret that's due one, and those jobs
//     themselves, which rotate it (package selfrotation);
//   - after each sync of an Entra tenant, queuing a look at its
//     connections' client secrets that the sync may have changed, such as
//     those waiting for its first sync (selfrotation.QueueAfterSync);
//   - every lifecycle.Interval, firing the scheduled notification events
//     that are due: Heads-up, Deletion warning, Expiry warning and Expired
//     (package lifecycle);
//   - every vaulthealth.ScheduleInterval, a job that queues a check of each
//     Registered vault and Key Vault connection that's due one, and those
//     checks themselves (vaultchecks.go), which a rotation, a connection that
//     works again and a vault that gets no token also queue, on a queue of
//     their own, vaulthealth.Queue, since a vault may not answer;
//   - every digest.Interval, sending the Team digests and Organization
//     digests that are due (package digest);
//   - with a rotator, the jobs that do bulk actions' rows (bulk.RunWorker),
//     which the API queues as one starts, on a queue of their own,
//     bulk.Queue, so a bulk action of thousands of rows never holds up a
//     rotation or a sync; and every bulk.SweepInterval, a job that deletes
//     bulk actions prepared and never started, and those that ended 30 days
//     ago, and queues a job for any running one that has none.
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/digest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/lifecycle"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// RescueStuckJobsAfter is how long a job may stay running before River takes
// its worker to have died and rescues it: it runs again if it has attempts
// left, and is discarded if not, so another of its kind can be queued.
//
// River can't tell a job whose worker died from one that's still at work, so
// it rescues no job within its own timeout either: a job whose timeout is
// longer is rescued only after that. Those jobs, the rotations, looks at
// connections' client secrets, syncs and re-reads, bound what they do from the
// job's start, and their timeouts outlast that, with the steps that run after
// it on contexts of their own, by rescue.Margin (bindings.JobTimeout,
// selfrotation.JobTimeout). The other jobs' timeouts, at which River ends
// their contexts, leave them the rest of RescueStuckJobsAfter, with
// rescue.Margin, for what they record after that: a notification delivery,
// each write within notify.RecordTimeout, and a Rotation binding's cleanup,
// what it removed within a minute of its own (bindings.CleanupWorker), so up
// to a minute past its timeout.
//
// So a crashed worker's health checks can be queued again about 5 minutes
// after they began, its syncs after their own timeout, about 32 minutes, and
// its rotations' jobs after theirs, about 40 minutes (bindings.JobTimeout);
// their bindings rotate again then, or once the rotation's lease expires, if
// that's later. Without it, River waits an hour for each job.
const RescueStuckJobsAfter = 5 * time.Minute

// SoftStopTimeout is how long a stopping worker lets the jobs it's running
// finish: it takes no new ones from the moment it's told to stop. After that,
// River cancels the jobs' contexts, and each has TidyUpTimeout to return. A job
// whose context is cancelled as the worker stops, and that returns its
// context's error, runs again on the next worker, without counting an attempt.
//
// It's long enough for a delta or list sync, an email, a health check and a
// rotation's Key Vault write and its record, and short enough not to hold up an
// upgrade (docs/design/proposals/graceful-shutdown.md).
const SoftStopTimeout = 60 * time.Second

// TidyUpTimeout is how long the jobs that are still running at SoftStopTimeout
// have, once River has cancelled their contexts, to undo what they began and
// return.
const TidyUpTimeout = 30 * time.Second

// StopTimeout is the longest a worker waits for its jobs as it stops:
// SoftStopTimeout, then TidyUpTimeout. compose.yaml and the Helm chart give
// the worker longer to stop than this.
const StopTimeout = SoftStopTimeout + TidyUpTimeout

// An Option changes how New's client runs.
type Option func(*options)

type options struct {
	softStopTimeout time.Duration
	claims          *claims.Service
	teams           *tenancy.Service
	emails          *notify.Recorder
}

// WithClaims lets bulk actions claim and request app registrations, and
// decide and cancel claim requests, with c, decide and cancel Membership
// requests, delete Teams, remove members and revoke and resend Invitations
// with teams, and send the emails their rows held, once each ends, with
// emails (bulk-actions.md §8.7). Without it, a bulk Claim's, Request's,
// Approve's, Deny's, Cancel's, Delete's, Remove's, Revoke's or Resend's
// rows fail, saying the worker can't.
func WithClaims(c *claims.Service, teams *tenancy.Service, emails *notify.Recorder) Option {
	return func(o *options) { o.claims, o.teams, o.emails = c, teams, emails }
}

// WithSoftStopTimeout gives running jobs d, rather than SoftStopTimeout, to
// finish as the client stops. It's for tests.
func WithSoftStopTimeout(d time.Duration) Option {
	return func(o *options) { o.softStopTimeout = d }
}

// HeartbeatInterval is how often the heartbeat job runs.
const HeartbeatInterval = time.Minute

// HeartbeatArgs are the (empty) arguments of the heartbeat job.
type HeartbeatArgs struct{}

// Kind implements river.JobArgs.
func (HeartbeatArgs) Kind() string { return "heartbeat" }

// HeartbeatWorker runs the heartbeat job.
type HeartbeatWorker struct {
	river.WorkerDefaults[HeartbeatArgs]
	beats prometheus.Counter
	log   *slog.Logger
}

// Work implements river.Worker.
func (w *HeartbeatWorker) Work(ctx context.Context, _ *river.Job[HeartbeatArgs]) error {
	w.beats.Inc()
	w.log.DebugContext(ctx, "heartbeat")
	return nil
}

// AfterSync is what runs after each sync of an Entra tenant that
// succeeds, as the syncer's OnSynced: with rotator, reconciling its
// Rotation bindings' states with the mirror; with selfRotator, queuing a
// look at each of its connections' self-rotations the sync may have
// changed (selfrotation.QueueAfterSync). One failing doesn't stop the
// other.
func AfterSync(pool *pgxpool.Pool, rotator *bindings.Rotator, selfRotator *selfrotation.Rotator) func(ctx context.Context, tenantID uuid.UUID) error {
	var after []func(ctx context.Context, tenantID uuid.UUID) error
	if rotator != nil {
		after = append(after, rotator.Reconcile)
	}
	if selfRotator != nil {
		after = append(after, selfrotation.QueueAfterSync(dbq.New(pool)))
	}
	return func(ctx context.Context, tenantID uuid.UUID) error {
		var errs []error
		for _, f := range after {
			errs = append(errs, f(ctx, tenantID))
		}
		return errors.Join(errs...)
	}
}

// New returns a River client that runs every Lookout job, delivering
// notifications with deliverer. Start it with Start and stop it with Stop, or
// by cancelling the context it was started with: either way it takes no new
// jobs, lets those running finish for SoftStopTimeout, then cancels them.
// syncer syncs Entra tenants, rotator rotates Rotation bindings and cleans
// up their superseded client secrets, selfRotator rotates connection
// client secrets, scheduler fires the scheduled notification events,
// digests sends digests, and checks makes the health checks; with nil, they
// don't. With syncer and rotator,
// each sync reconciles the Entra tenant's bindings' states, and with
// syncer and selfRotator, it queues looks at its connections' client
// secrets that it may have changed (AfterSync).
func New(pool *pgxpool.Pool, log *slog.Logger, reg prometheus.Registerer, deliverer *notify.Deliverer, syncer *entra.Syncer,
	rotator *bindings.Rotator, selfRotator *selfrotation.Rotator, scheduler *lifecycle.Scheduler, digests *digest.Scheduler, checks *VaultChecks,
	opts ...Option,
) (*river.Client[pgx.Tx], error) {
	o := options{softStopTimeout: SoftStopTimeout}
	for _, opt := range opts {
		opt(&o)
	}
	beats := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "lookout_worker_heartbeats_total",
		Help: "Heartbeat jobs the worker has run. It rises once a minute while the worker is healthy.",
	})
	if err := reg.Register(beats); err != nil {
		return nil, fmt.Errorf("register worker metrics: %w", err)
	}

	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, &HeartbeatWorker{beats: beats, log: log}); err != nil {
		return nil, fmt.Errorf("register heartbeat worker: %w", err)
	}
	if err := river.AddWorkerSafely(workers, &PurgeSignInAttemptsWorker{Queries: dbq.New(pool), Log: log}); err != nil {
		return nil, fmt.Errorf("register sign-in attempt purge worker: %w", err)
	}
	if err := river.AddWorkerSafely(workers, &notify.Worker{Deliverer: deliverer}); err != nil {
		return nil, fmt.Errorf("register notification worker: %w", err)
	}
	if err := river.AddWorkerSafely(workers, &PurgeNotificationsWorker{Queries: dbq.New(pool), Log: log}); err != nil {
		return nil, fmt.Errorf("register notification purge worker: %w", err)
	}
	periodic := []*river.PeriodicJob{
		river.NewPeriodicJob(
			river.PeriodicInterval(HeartbeatInterval),
			func() (river.JobArgs, *river.InsertOpts) { return HeartbeatArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(PurgeSignInAttemptsInterval),
			func() (river.JobArgs, *river.InsertOpts) { return PurgeSignInAttemptsArgs{}, nil },
			nil,
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(PurgeNotificationsInterval),
			func() (river.JobArgs, *river.InsertOpts) { return PurgeNotificationsArgs{}, nil },
			nil,
		),
	}
	if syncer != nil {
		if err := river.AddWorkerSafely(workers, &ScheduleEntraSyncsWorker{Syncer: syncer, Log: log}); err != nil {
			return nil, fmt.Errorf("register Entra sync scheduler: %w", err)
		}
		if err := river.AddWorkerSafely(workers, &SyncEntraTenantWorker{Syncer: syncer, Log: log}); err != nil {
			return nil, fmt.Errorf("register Entra tenant sync worker: %w", err)
		}
		if err := river.AddWorkerSafely(workers, &DropDeletedWorker{Syncer: syncer, Log: log}); err != nil {
			return nil, fmt.Errorf("register worker that drops deleted app registrations: %w", err)
		}
		periodic = append(periodic,
			river.NewPeriodicJob(
				river.PeriodicInterval(ScheduleEntraSyncsInterval),
				func() (river.JobArgs, *river.InsertOpts) { return ScheduleEntraSyncsArgs{}, nil },
				&river.PeriodicJobOpts{RunOnStart: true},
			),
			river.NewPeriodicJob(
				river.PeriodicInterval(DropDeletedInterval),
				func() (river.JobArgs, *river.InsertOpts) { return DropDeletedArgs{}, nil },
				&river.PeriodicJobOpts{RunOnStart: true},
			),
		)
	}

	if syncer != nil {
		syncer.OnSynced = AfterSync(pool, rotator, selfRotator)
	}
	if rotator != nil {
		if err := river.AddWorkerSafely(workers, &bindings.RotateWorker{Rotator: rotator}); err != nil {
			return nil, fmt.Errorf("register rotation worker: %w", err)
		}
		if err := river.AddWorkerSafely(workers, &bindings.ScheduleRotationsWorker{Queries: dbq.New(pool), Log: log}); err != nil {
			return nil, fmt.Errorf("register rotation scheduler: %w", err)
		}
		if err := river.AddWorkerSafely(workers, &bindings.CleanupWorker{Rotator: rotator}); err != nil {
			return nil, fmt.Errorf("register cleanup worker: %w", err)
		}
		if err := river.AddWorkerSafely(workers, &bindings.CleanUpExpiredWorker{Rotator: rotator}); err != nil {
			return nil, fmt.Errorf("register the cleanup worker for expired client secrets: %w", err)
		}
		if err := river.AddWorkerSafely(workers, &bulk.RunWorker{Runner: bulk.NewRunner(pool, rotator, o.claims, o.teams, o.emails, log)}); err != nil {
			return nil, fmt.Errorf("register the bulk action worker: %w", err)
		}
		if err := river.AddWorkerSafely(workers, &bulk.SweepWorker{Queries: dbq.New(pool), Log: log}); err != nil {
			return nil, fmt.Errorf("register the bulk action sweep: %w", err)
		}
		periodic = append(periodic, river.NewPeriodicJob(
			river.PeriodicInterval(bulk.SweepInterval),
			func() (river.JobArgs, *river.InsertOpts) { return bulk.SweepArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		))
		if err := river.AddWorkerSafely(workers, &bindings.ScheduleCleanupsWorker{Queries: dbq.New(pool), Log: log, Reread: syncer != nil}); err != nil {
			return nil, fmt.Errorf("register cleanup scheduler: %w", err)
		}
		if syncer != nil {
			if err := river.AddWorkerSafely(workers, &bindings.RereadWorker{Syncer: syncer, Rotator: rotator, Log: log}); err != nil {
				return nil, fmt.Errorf("register client secret re-read worker: %w", err)
			}
		}
		periodic = append(periodic,
			river.NewPeriodicJob(
				river.PeriodicInterval(bindings.ScheduleRotationsInterval),
				func() (river.JobArgs, *river.InsertOpts) { return bindings.ScheduleRotationsArgs{}, nil },
				&river.PeriodicJobOpts{RunOnStart: true},
			),
			river.NewPeriodicJob(
				river.PeriodicInterval(bindings.ScheduleCleanupsInterval),
				func() (river.JobArgs, *river.InsertOpts) { return bindings.ScheduleCleanupsArgs{}, nil },
				&river.PeriodicJobOpts{RunOnStart: true},
			),
		)
	}

	if selfRotator != nil {
		if err := river.AddWorkerSafely(workers, &selfrotation.CheckWorker{Rotator: selfRotator}); err != nil {
			return nil, fmt.Errorf("register self-rotation worker: %w", err)
		}
		if err := river.AddWorkerSafely(workers, &selfrotation.ScheduleWorker{Queries: dbq.New(pool), Log: log}); err != nil {
			return nil, fmt.Errorf("register self-rotation scheduler: %w", err)
		}
		periodic = append(periodic, river.NewPeriodicJob(
			river.PeriodicInterval(selfrotation.ScheduleInterval),
			func() (river.JobArgs, *river.InsertOpts) { return selfrotation.ScheduleArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		))
	}

	if scheduler != nil {
		if err := river.AddWorkerSafely(workers, &lifecycle.Worker{Scheduler: scheduler}); err != nil {
			return nil, fmt.Errorf("register scheduled notification worker: %w", err)
		}
		periodic = append(periodic, river.NewPeriodicJob(
			river.PeriodicInterval(lifecycle.Interval),
			func() (river.JobArgs, *river.InsertOpts) { return lifecycle.Args{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		))
	}

	if digests != nil {
		if err := river.AddWorkerSafely(workers, &digest.Worker{Scheduler: digests}); err != nil {
			return nil, fmt.Errorf("register digest worker: %w", err)
		}
		periodic = append(periodic, river.NewPeriodicJob(
			river.PeriodicInterval(digest.Interval),
			func() (river.JobArgs, *river.InsertOpts) { return digest.Args{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		))
	}

	if checks != nil {
		if err := river.AddWorkerSafely(workers, &ScheduleVaultChecksWorker{Checks: *checks, Log: log}); err != nil {
			return nil, fmt.Errorf("register health check scheduler: %w", err)
		}
		if err := river.AddWorkerSafely(workers, &CheckVaultWorker{Checks: *checks}); err != nil {
			return nil, fmt.Errorf("register Registered vault check worker: %w", err)
		}
		if err := river.AddWorkerSafely(workers, &CheckConnectionWorker{Checks: *checks}); err != nil {
			return nil, fmt.Errorf("register Key Vault connection check worker: %w", err)
		}
		if err := river.AddWorkerSafely(workers, &CheckEntraConnectionWorker{Checks: *checks}); err != nil {
			return nil, fmt.Errorf("register Entra connection check worker: %w", err)
		}
		periodic = append(periodic, river.NewPeriodicJob(
			VaultCheckSchedule,
			func() (river.JobArgs, *river.InsertOpts) { return ScheduleVaultChecksArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		))
	}

	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Logger: log,
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 10},
			// A rotation waits for minutes, so rotations have workers of their
			// own.
			bindings.QueueRotations: {MaxWorkers: bindings.RotationWorkers},
			// A vault that doesn't answer holds its worker, and mustn't hold up
			// other jobs.
			vaulthealth.Queue: {MaxWorkers: vaulthealth.Workers},
			// A bulk action of thousands of rows mustn't hold up a rotation or
			// a sync, so bulk actions have workers of their own.
			bulk.Queue: {MaxWorkers: bulk.Workers},
		},
		Workers:              workers,
		PeriodicJobs:         periodic,
		RescueStuckJobsAfter: RescueStuckJobsAfter,
		SoftStopTimeout:      o.softStopTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("create River client: %w", err)
	}
	return client, nil
}
