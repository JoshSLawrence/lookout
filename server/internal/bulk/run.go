package bulk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/expiredcleanup"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rescue"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Queue is the River queue bulk actions' jobs run on, and Workers how many
// run at once: a bulk action of 10,000 rows mustn't hold up a rotation, which
// has its own queue, or a sync, on the default one (§8.4).
const (
	Queue   = "bulk"
	Workers = 4
)

const (
	// Window is how long a job works a bulk action's rows before it queues
	// itself again at the back, so several long ones take turns, a restart
	// loses nothing, and no job runs for hours (§8.4).
	Window = 2 * time.Minute
	// Parallel is how many of a bulk action's rows a job works at once.
	Parallel = 4
	// RowTimeout bounds one row's work: a cleanup's calls to Entra and
	// recording what they did (bindings.ExpiredCleanupTimeout, and a
	// minute).
	RowTimeout = bindings.ExpiredCleanupTimeout + time.Minute
	// RecordTimeout bounds recording a row's outcome, after its work.
	RecordTimeout = time.Minute
	// Lease is how long a job holds a row it took: longer than the row may
	// take, its work and its record, so only a job that died lets go of one
	// this way, and a row it left running is taken again after about 5
	// minutes (§8.5).
	Lease = RowTimeout + RecordTimeout + time.Minute
	// JobTimeout is a job's: its window, then the rows it took last, which
	// it lets finish and records, with rescue.Margin.
	JobTimeout = Window + RowTimeout + RecordTimeout + rescue.Margin
	// MaxRetries is how many times a row that failed in a way that may pass
	// is tried again, before it fails (§8.5). Waiting on the cleanups it
	// asked for isn't a retry: package bindings bounds those, by its own
	// tries, recoveries and unclear tries.
	MaxRetries = 3
)

// retryWaits are how long a row waits before it's tried again, by its
// retry: 1, 5, then 15 minutes (§8.5).
var retryWaits = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

func retryWait(retry int) time.Duration {
	return retryWaits[min(max(retry, 1), len(retryWaits))-1]
}

// RunArgs are the arguments of the job that does a bulk action's rows:
// only its ID.
type RunArgs struct {
	BulkActionID uuid.UUID `json:"bulkActionId"`
}

// Kind implements river.JobArgs.
func (RunArgs) Kind() string { return "bulk_action_run" }

// InsertOpts implements river.JobArgsWithInsertOpts: on the bulk queue, and
// at most one for a bulk action queued or running, as a cleanup job is for
// its binding.
func (RunArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: Queue,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
				rivertype.JobStateRetryable, rivertype.JobStateScheduled,
			},
		},
	}
}

// Runner does bulk actions' rows.
type Runner struct {
	pool    *pgxpool.Pool
	q       *dbq.Queries
	rotator *bindings.Rotator
	claims  *claims.Service
	// teams decides and cancels Membership requests, removes members, and
	// revokes and resends Invitations.
	teams *tenancy.Service
	// emails sends what a bulk action's rows held, once it ends.
	emails *notify.Recorder
	log    *slog.Logger
	// Now is the clock; tests replace it.
	Now func() time.Time
	// Window, Parallel and Lease are as the package's constants; tests
	// shorten them.
	Window   time.Duration
	Parallel int
	Lease    time.Duration
	// BudgetAt, if set, is the clock the write budgets go by, rather than
	// Postgres's; tests fix it.
	BudgetAt func() time.Time
	// BeforeRow, if set, runs as a job starts a row it took, with its
	// position. Tests change things there.
	BeforeRow func(position int)
	// BeforeDecide, if set, runs as a row of an Approve, a Deny or a Cancel
	// is about to decide its request, inside the decision's transaction,
	// after the job's own look at the bulk action's status and before the
	// check under the Organization's lock (tenancy.WithBeforeBulkDecide),
	// with its position. Tests stop the bulk action there.
	BeforeDecide func(position int)
	// BeforeDelete, if set, runs as a row of a Delete of Teams is about to
	// delete its Team, inside the delete's transaction, after the job's own
	// look at the bulk action's status and before the check under the
	// Organization's lock (tenancy.WithBeforeBulkDelete), with its position.
	// Tests stop the bulk action there.
	BeforeDelete func(position int)
	// BeforeAct, if set, runs as a row of a Remove, a Revoke or a Resend is
	// about to act, inside its own transaction, after the job's own look at
	// the bulk action's status and before the check under the
	// Organization's lock (tenancy.WithBeforeBulkAct), with its position.
	// Tests stop the bulk action there.
	BeforeAct func(position int)
}

// NewRunner returns a Runner that cleans up Expired client secrets with
// rotator, claims and requests app registrations, and decides and cancels
// claim requests, with claimer, decides and cancels Membership requests,
// deletes Teams, removes members and revokes and resends Invitations, with
// teams, and sends the emails a bulk action's rows held, once it ends, with
// emails.
func NewRunner(pool *pgxpool.Pool, rotator *bindings.Rotator, claimer *claims.Service, teams *tenancy.Service, emails *notify.Recorder,
	log *slog.Logger,
) *Runner {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Runner{
		pool: pool, q: dbq.New(pool), rotator: rotator, claims: claimer, teams: teams, emails: emails, log: log, Now: time.Now,
		Window: Window, Parallel: Parallel, Lease: Lease,
	}
}

// RunWorker is the River worker for RunArgs.
type RunWorker struct {
	river.WorkerDefaults[RunArgs]
	Runner *Runner
}

// Timeout implements river.Worker.
func (w *RunWorker) Timeout(*river.Job[RunArgs]) time.Duration { return JobTimeout }

// Work implements river.Worker. It works the rows for a window, then queues
// itself again, at the back, or for when the next row may be taken, until
// none is left.
func (w *RunWorker) Work(ctx context.Context, job *river.Job[RunArgs]) error {
	again, err := w.Runner.Run(ctx, job.Args.BulkActionID)
	if err != nil {
		return err
	}
	if again > 0 {
		return river.JobSnooze(again)
	}
	return nil
}

// budgetAt is the clock the write budgets go by: BudgetAt's, or zero for
// Postgres's.
func (r *Runner) budgetAt() time.Time {
	if r.BudgetAt != nil {
		return r.BudgetAt()
	}
	return time.Time{}
}

// row is a row a job took.
type row struct {
	dbq.NextBulkItemRow
	attempts int32
}

// Run works a bulk action's rows for r.Window, Parallel at a time, and
// returns how long to wait before working it again, or 0 if it has ended.
// Each row is done as the Account that started it, as it is now.
func (r *Runner) Run(ctx context.Context, id uuid.UUID) (time.Duration, error) {
	action, err := r.q.GetBulkActionToRun(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		// Purged, with its rows.
		return 0, nil
	} else if err != nil {
		return 0, fmt.Errorf("read the bulk action: %w", err)
	}
	if Status(action.Status) == StatusPrepared || Status(action.Status) == StatusFinished || action.EndedAt != nil {
		// Nothing to do, or nothing left.
		return 0, nil
	}
	deadline := r.Now().Add(r.Window)
	var mu sync.Mutex
	spent := map[uuid.UUID]time.Duration{}
	var failures []error
	var wg sync.WaitGroup
	for range max(r.Parallel, 1) {
		wg.Go(func() {
			for ctx.Err() == nil && r.Now().Before(deadline) {
				it, err := r.take(ctx, id, &mu, spent)
				if err != nil {
					mu.Lock()
					failures = append(failures, err)
					mu.Unlock()
					return
				}
				if it == nil {
					return
				}
				r.do(ctx, action, *it)
			}
		})
	}
	wg.Wait()
	if err := errors.Join(failures...); err != nil {
		return 0, err
	}
	ended, err := r.end(ctx, id)
	if err != nil || ended {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		// The worker is stopping: River runs the job again on the next one,
		// which takes the rows left.
		return 0, err
	}
	if !r.Now().Before(deadline) {
		// Its window is over: at the back of the queue.
		return time.Second, nil
	}
	// Nothing can be taken now: wait for the soonest a row may be, or a
	// spent budget has its writes, whichever is first, and at least a
	// second.
	blocked := make([]uuid.UUID, 0, len(spent))
	var wait time.Duration
	for t, w := range spent {
		blocked = append(blocked, t)
		if wait == 0 || w < wait {
			wait = w
		}
	}
	work, err := r.q.BulkActionWork(ctx, dbq.BulkActionWorkParams{BulkActionID: id, ActionRunning: true, SpentTenants: blocked})
	if err != nil {
		return 0, fmt.Errorf("look at what's left of the bulk action: %w", err)
	}
	if work.LeftRows > 0 {
		if soonest := work.Soonest.Sub(r.Now()); wait == 0 || soonest < wait {
			wait = soonest
		}
	}
	return max(wait, time.Second), nil
}

// take takes the next row a job may do, in the list's order, whose Entra
// tenant's budget has its writes, taking them; or nil if there's none now.
// spent, under mu, are the tenants found spent so far, and how long until
// their budgets come back. Each candidate is tried in a savepoint, so one
// whose tenant is spent lets go of the row and the budget it locked before
// the next is tried: no two budgets are ever held at once.
func (r *Runner) take(ctx context.Context, id uuid.UUID, mu *sync.Mutex, spent map[uuid.UUID]time.Duration) (*row, error) {
	secs := r.Lease / time.Second
	if secs < 1 || secs > math.MaxInt32 {
		return nil, fmt.Errorf("a row's lease of %s is out of range", r.Lease)
	}
	lease := int32(secs)
	var out *row
	err := inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
		out = nil
		action, err := q.GetBulkActionToRun(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return fmt.Errorf("read the bulk action: %w", err)
		}
		for {
			mu.Lock()
			skip := make([]uuid.UUID, 0, len(spent))
			for t := range spent {
				skip = append(skip, t)
			}
			mu.Unlock()
			sp, err := tx.Begin(ctx)
			if err != nil {
				return fmt.Errorf("take the next row: %w", err)
			}
			sq := q.WithTx(sp)
			next, err := sq.NextBulkItem(ctx, dbq.NextBulkItemParams{
				BulkActionID: id, ActionRunning: Status(action.Status) == StatusRunning, SpentTenants: skip,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return sp.Rollback(ctx)
			} else if err != nil {
				return fmt.Errorf("take the next row: %w", err)
			}
			if next.EntraTenantID != nil && Action(action.Action).writesToEntra() {
				writes := max(int(next.Writes)-int(next.Settled), 1)
				wait, err := takeBudget(ctx, sq, *next.EntraTenantID, writes, r.budgetAt())
				if err != nil {
					return err
				}
				if wait > 0 {
					// Lets go of the row and the tenant's budget.
					if err := sp.Rollback(ctx); err != nil {
						return fmt.Errorf("let go of the row: %w", err)
					}
					mu.Lock()
					spent[*next.EntraTenantID] = wait
					mu.Unlock()
					continue
				}
			}
			if err := sq.TakeBulkItem(ctx, dbq.TakeBulkItemParams{
				BulkActionID: id, Position: next.Position, LeaseSecs: lease,
			}); err != nil {
				return fmt.Errorf("take the row: %w", err)
			}
			if err := sp.Commit(ctx); err != nil {
				return fmt.Errorf("take the row: %w", err)
			}
			out = &row{NextBulkItemRow: next, attempts: next.Attempts + 1}
			return nil
		}
	})
	return out, err
}

// outcome is what came of a row: finished in state, with reason and
// message, or, with retry, to be taken again after retry.
type outcome struct {
	state   State
	reason  string
	message string
	retry   time.Duration
	// countRetry says the wait is a retry of a failure that may pass, which
	// MaxRetries bounds, rather than waiting on the cleanups it asked for.
	countRetry bool
	// giveUp says the row has failed in a way that may pass every time it
	// was tried: it lets go of what it asked for and fails, with message.
	giveUp bool
}

// do does one row, as the Account that started the bulk action, and
// records what came of it. A throttled answer from Entra pauses its Entra
// tenant's budget at once, so the tenant's other rows wait from then.
func (r *Runner) do(ctx context.Context, action dbq.GetBulkActionToRunRow, it row) {
	log := r.log.With("organization_id", action.OrganizationID, "bulk_action_id", action.ID, "position", it.Position, "object_id", it.ObjectID)
	throttled := func(wait time.Duration) {
		if it.EntraTenantID == nil {
			return
		}
		pause, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := pauseBudget(pause, r.q, *it.EntraTenantID, r.budgetAt(), max(wait, time.Second)); err != nil {
			log.WarnContext(pause, "couldn't pause the Entra tenant's bulk write budget after Entra throttled Lookout", "error", err)
		}
	}
	rowCtx, cancel := context.WithTimeout(azure.OnThrottled(ctx, throttled), RowTimeout)
	defer cancel()
	if r.BeforeRow != nil {
		r.BeforeRow(int(it.Position))
	}
	var out outcome
	switch Action(action.Action) {
	case CleanUpExpired:
		out = r.cleanUpExpired(rowCtx, log, action, it)
	case Claim:
		out = r.claim(rowCtx, log, action, it)
	case Request:
		out = r.request(rowCtx, log, action, it)
	case Approve, Deny, Cancel:
		out = r.decide(rowCtx, log, action, it)
	case DeleteTeams:
		out = r.deleteTeam(rowCtx, log, action, it)
	case RemoveTeamMembers, RemoveMembers, RevokeInvitations, ResendInvitations:
		out = r.members(rowCtx, log, action, it)
	default:
		out = outcome{state: StateFailed, message: "Lookout doesn't know this action. Choose it again from the list."}
	}
	// Recorded even if the job's context ends now: the row's work is done.
	rec, stop := context.WithTimeout(context.WithoutCancel(ctx), RecordTimeout)
	defer stop()
	if err := r.record(rec, action.ID, it, out); err != nil {
		// The lease runs out, and a job takes it again.
		log.ErrorContext(rec, "couldn't record a bulk action's row", "error", err)
	}
}

// record records what came of a row, if the job still holds it.
func (r *Runner) record(ctx context.Context, id uuid.UUID, it row, out outcome) error {
	if out.giveUp {
		return r.giveUp(ctx, id, it, out.message)
	}
	var message *string
	if out.message != "" {
		message = new(cutRunes(out.message, maxMessage))
	}
	if out.retry > 0 {
		_, err := r.q.RetryBulkItem(ctx, dbq.RetryBulkItemParams{
			BulkActionID: id, Position: it.Position, Attempts: it.attempts, NotBefore: new(r.Now().Add(out.retry)), Message: message,
			Retry: out.countRetry,
		})
		return err
	}
	var reason *string
	if out.reason != "" {
		reason = &out.reason
	}
	_, err := r.q.FinishBulkItem(ctx, dbq.FinishBulkItemParams{
		BulkActionID: id, Position: it.Position, Attempts: it.attempts, State: string(out.state), Reason: reason, Message: message,
	})
	return err
}

// giveUp fails a row that failed in a way that may pass every time it was
// tried, in one transaction: it ends, as failed with why, the cleanups it
// asked for that are still queued and that no job holds or has decided to
// delete, so none is done after the row says it failed, and records each on
// the row. One a job holds or has decided to delete must be settled and
// recorded, so while any is, the row waits for it, as package bindings'
// leases and recoveries bound. Its result is then what came of each client
// secret, or why it stopped, if it never asked for any.
func (r *Runner) giveUp(ctx context.Context, id uuid.UUID, it row, why string) error {
	return inTx(ctx, r.pool, r.q, func(_ pgx.Tx, q *dbq.Queries) error {
		if err := failCleanups(ctx, q, id, &it.ObjectID, gaveUpCleanup, why); err != nil {
			return err
		}
		queued, err := q.BulkCleanupsQueued(ctx, dbq.BulkCleanupsQueuedParams{BulkActionID: &id, AppRegistrationID: it.ObjectID})
		if err != nil {
			return fmt.Errorf("look for the row's queued cleanups: %w", err)
		}
		if queued.Queued > 0 {
			_, err := q.RetryBulkItem(ctx, dbq.RetryBulkItemParams{
				BulkActionID: id, Position: it.Position, Attempts: it.attempts, NotBefore: new(r.Now().Add(time.Minute)),
				Message: new("Lookout is finding out whether it deleted some of its expired client secrets, and will look again."),
			})
			return err
		}
		cur, err := q.GetBulkItem(ctx, dbq.GetBulkItemParams{BulkActionID: id, Position: it.Position})
		if err != nil {
			return fmt.Errorf("read the row: %w", err)
		}
		var outcomes map[string]bindings.BulkKeyOutcome
		if err := json.Unmarshal(cur.Outcomes, &outcomes); err != nil {
			return fmt.Errorf("read what came of the row's client secrets: %w", err)
		}
		message := why
		if len(outcomes) > 0 {
			sum := summarize(outcomes)
			message = sum.message
			if sum.state != StateFailed {
				// None of its own failed: it was the row that did.
				message += " " + why
			}
		}
		_, err = q.FinishBulkItem(ctx, dbq.FinishBulkItemParams{
			BulkActionID: id, Position: it.Position, Attempts: it.attempts, State: string(StateFailed),
			Message: new(cutRunes(message, maxMessage)),
		})
		return err
	})
}

// What the app registration's page says of a cleanup a bulk action asked
// for and then ended before deleting it, as its row gave up or it stopped.
const (
	gaveUpCleanup  = "The bulk action that asked for this cleanup hit an error Lookout didn't expect each time it tried, so Lookout stopped trying to clean it up. Check Lookout's logs, then ask again."
	stoppedCleanup = bindings.BulkStoppedCleanup
)

// failCleanups ends, in q's transaction, as failed, the cleanups bulk
// action id asked for, of appRegistrationID's client secrets, or with it nil
// of every one's, that are still queued and that no job holds or has
// decided to delete, saying page on the app registration's page, and records
// each on its row as not deleted, with why: failed, or with why
// StoppedOutcome, as stopped.
func failCleanups(ctx context.Context, q *dbq.Queries, id uuid.UUID, appRegistrationID *uuid.UUID, page, why string) error {
	ended, err := q.FailBulkCleanups(ctx, dbq.FailBulkCleanupsParams{BulkActionID: &id, AppRegistrationID: appRegistrationID, CleanupError: &page})
	if err != nil {
		return fmt.Errorf("end the queued cleanups: %w", err)
	}
	for _, c := range ended {
		o := bindings.BulkKeyOutcome{State: bindings.BulkKeyFailed, Message: why}
		if why == StoppedOutcome {
			o = bindings.BulkKeyOutcome{State: bindings.BulkKeySkipped, Reason: bindings.BulkReasonStopped, Message: why}
		}
		if err := bindings.RecordBulkOutcome(ctx, q, c.AppRegistrationID, id, c.KeyID, o); err != nil {
			return err
		}
	}
	return nil
}

// StoppedOutcome is what a row records of a client secret it asked for and
// that its bulk action was stopped before Lookout deleted.
const StoppedOutcome = bindings.BulkStoppedOutcome

// maxMessage is the longest message a row keeps, in characters.
const maxMessage = 2000

func cutRunes(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit])
	}
	return s
}

// end ends the bulk action if no row is left to do, sending the emails its
// rows held (§8.7), and auditing, as Lookout, that a running one finished.
// A stopped one's entry was its Stop's, which sent what was held by then.
func (r *Runner) end(ctx context.Context, id uuid.UUID) (bool, error) {
	ended := false
	err := inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
		ended = false
		row, err := q.EndBulkAction(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return fmt.Errorf("end the bulk action: %w", err)
		}
		ended = true
		if err := r.emails.SendHeld(ctx, tx, row.OrganizationID, id); err != nil {
			return err
		}
		if Status(row.Status) != StatusFinished {
			return nil
		}
		s := Service{q: q}
		b, err := s.read(ctx, q, row.OrganizationID, id)
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &row.OrganizationID, Actor: audit.System(), Action: audit.BulkActionFinished,
			TargetType: audit.TargetBulkAction, TargetID: id.String(), Details: countDetails(Action(row.Action), b),
		})
	})
	if ended {
		r.log.InfoContext(ctx, "a bulk action ended", "bulk_action_id", id)
	}
	return ended, err
}

// notStarted is the outcome of a row that never asked for anything, as its
// bulk action had stopped.
var notStarted = outcome{state: StateNotStarted, message: "Stopped before Lookout started on it."}

// cleanUpExpired cleans up one app registration's Expired client secrets,
// as the person. The first time the row is taken, it asks, as them, now,
// for each client secret the mirror says expired by the bound the bulk
// action's count was confirmed by, checked as one asked for on its own
// (bindings.Rotator.RequestExpiredForBulk), which records on the row that
// it asked, and what it left and why. It never asks again: so it deletes no
// more than was confirmed, a refusal stays final, and a row taken again,
// after a Stop or a crash, only does what it asked for. Each take then does
// what's queued at once, rather than by a job of its own, so it's paced by
// the budget the row took from (bindings.Rotator.CleanUpExpired), which
// checks the person's rights again under the Organization's lock. What came
// of each client secret is recorded on the row in the transaction that
// audits it, so the row's outcome is read from there: it never claims a
// deletion that wasn't recorded.
func (r *Runner) cleanUpExpired(ctx context.Context, log *slog.Logger, action dbq.GetBulkActionToRunRow, it row) outcome {
	if it.AskedAt == nil {
		// Never asks once its bulk action has stopped: it hasn't started.
		// The ask checks again, under the bulk action's lock.
		if cur, err := r.q.GetBulkActionToRun(ctx, action.ID); err == nil && Status(cur.Status) != StatusRunning {
			return notStarted
		}
		m, failed := r.member(ctx, log, action, it)
		if failed != nil {
			return *failed
		}
		_, err := r.rotator.RequestExpiredForBulk(ctx, m, it.ObjectID, action.ID, it.KeyIds)
		switch {
		case errors.Is(err, bindings.ErrBulkActionStopped):
			return notStarted
		case errors.As(err, new(*bindings.NothingToCleanUpError)):
			// What it left, and why, is on the row.
		case err != nil:
			if message, ok := bindings.ExpiredRefusal(err); ok {
				return outcome{state: StateFailed, message: message}
			}
			return r.unexpected(ctx, log, it, err)
		}
	}
	// Its take never takes what a stopped bulk action asked for: it ends
	// those first, under the Organization's lock (bindings.CleanUpExpired).
	if _, err := r.rotator.CleanUpExpired(ctx, it.ObjectID); err != nil && !errors.As(err, new(*bindings.CleanupError)) {
		// It failed as a whole, before or after Entra, and what it took
		// stays queued for the next try. A failure of one client secret
		// (CleanupError) is recorded with it.
		return r.unexpected(ctx, log, it, err)
	}
	return r.settled(ctx, log, action.ID, it)
}

// member is the person who started the bulk action, as their membership is
// now, or, if there's none, the row's outcome.
func (r *Runner) member(ctx context.Context, log *slog.Logger, action dbq.GetBulkActionToRunRow, it row) (tenancy.Membership, *outcome) {
	if action.AccountID == nil {
		return tenancy.Membership{}, &outcome{state: StateFailed, message: "The Account that started this bulk action no longer exists, so Lookout left it."}
	}
	mem, err := r.q.GetMembership(ctx, dbq.GetMembershipParams{ID: action.OrganizationID, AccountID: *action.AccountID})
	if errors.Is(err, pgx.ErrNoRows) {
		return tenancy.Membership{}, &outcome{state: StateFailed,
			message: "The person who started this bulk action is no longer a member of the Organization, so Lookout left it."}
	} else if err != nil {
		out := r.unexpected(ctx, log, it, fmt.Errorf("read the person's membership: %w", err))
		return tenancy.Membership{}, &out
	}
	return tenancy.Membership{AccountID: *action.AccountID, OrgID: action.OrganizationID, Slug: mem.Slug, Name: mem.Name, Role: tenancy.Role(mem.Role)}, nil
}

// What a Claim's row says when it's skipped, as it's prepared (claimItems)
// or as it's claimed: the same words, by reason, but for already_claimed,
// which names the Team (claimedBy).
var claimSkips = map[string]string{
	"connection_app_registration": "A connection's app registration can't be claimed.",
	"deleted_in_entra":            "Deleted in Entra.",
	"owners_out_of_date":          "Lookout's copy of its Entra owners is out of date. Try again after the next sync.",
	"not_entra_owner":             "You aren't one of its Entra owners, as of the last sync. Request it instead.",
}

// claimedBy is what a Claim's row says when Team already claims it, as a
// format with one %s, for Go's fmt and Postgres's format alike.
const claimedBy = "Already claimed by %s."

// alreadyClaimed is a row skipped as a Team already claims its app
// registration, named when err says which (claims.ClaimedByError). A plain
// claims.ErrAlreadyClaimed doesn't, as when two claims race.
func alreadyClaimed(err error) outcome {
	team := "another Team"
	if by := (*claims.ClaimedByError)(nil); errors.As(err, &by) {
		team = by.Team
	}
	return outcome{state: StateSkipped, reason: "already_claimed", message: fmt.Sprintf(claimedBy, team)}
}

// claim claims one app registration for the Claim's Team, as the person, now
// (claims.Service.ClaimForBulk): the same checks as one Claim, but a Team
// owner's Entra ownership is checked against Lookout's mirror, while it's
// fresh, and Entra isn't called. It claims only while its bulk action runs,
// checked under the bulk action's lock, and records on its row that it
// claimed, in the claim's transaction: so a row taken again, after a crash,
// knows it claimed, and a Stop that came first leaves it not started. A row
// it can't claim for one of §6.3's reasons is skipped, with that reason, as
// it would have been as it was prepared; one it may no longer claim at all,
// as the person lost their Team owner role or the Team is gone, fails, with
// why.
func (r *Runner) claim(ctx context.Context, log *slog.Logger, action dbq.GetBulkActionToRunRow, it row) outcome {
	team := "its"
	if action.TeamName != nil {
		team = "the " + *action.TeamName
	}
	claimed := outcome{state: StateDone, message: fmt.Sprintf("Claimed for %s Team.", team)}
	if it.AskedAt != nil {
		// It claimed in a take whose outcome wasn't recorded, as when its job
		// died.
		return claimed
	}
	if cur, err := r.q.GetBulkActionToRun(ctx, action.ID); err == nil && Status(cur.Status) != StatusRunning {
		return notStarted
	}
	if action.TeamID == nil {
		return outcome{state: StateFailed, message: fmt.Sprintf("%s Team was deleted, so Lookout left it.", capitalize(team))}
	}
	if r.claims == nil {
		return r.unexpected(ctx, log, it, errors.New("the worker was started without claims (worker.WithClaims), so it can't claim"))
	}
	m, failed := r.member(ctx, log, action, it)
	if failed != nil {
		return *failed
	}
	_, err := r.claims.ClaimForBulk(ctx, m, it.ObjectID, *action.TeamID, action.ID)
	skipped := func(reason string) outcome {
		return outcome{state: StateSkipped, reason: reason, message: claimSkips[reason]}
	}
	switch {
	case err == nil:
		return claimed
	case errors.Is(err, claims.ErrBulkActionStopped):
		return notStarted
	case errors.Is(err, claims.ErrAlreadyClaimed):
		return alreadyClaimed(err)
	case errors.Is(err, claims.ErrConnectionApp):
		return skipped("connection_app_registration")
	case errors.Is(err, entra.ErrDeletedInEntra):
		return skipped("deleted_in_entra")
	case errors.As(err, new(*entra.MirrorStaleError)):
		return skipped("owners_out_of_date")
	case errors.As(err, new(*claims.NotEntraOwnerError)):
		return skipped("not_entra_owner")
	case errors.Is(err, tenancy.ErrTeamNotFound):
		return outcome{state: StateFailed, message: fmt.Sprintf("%s Team was deleted, so Lookout left it.", capitalize(team))}
	case errors.Is(err, tenancy.ErrForbidden):
		return outcome{state: StateFailed, message: fmt.Sprintf(
			"The person who started this bulk action is no longer a Team owner of %s Team or an Organization admin, so Lookout left it.", team)}
	case errors.Is(err, tenancy.ErrNotFound):
		return outcome{state: StateFailed, message: "Lookout no longer has this app registration: its Entra tenant may have been removed."}
	}
	return r.unexpected(ctx, log, it, err)
}

// request submits a claim request for one app registration, for the
// Request's Team, with its justification, as the person, now
// (claims.Service.RequestForBulk): the same checks as one Request, but for
// the hour's budget, which the bulk Request took from once as it started.
// It requests only while its bulk action runs, checked under the bulk
// action's lock, and records on its row that it did, in the request's
// transaction: so a row taken again, after a crash, knows, and a Stop that
// came first leaves it not started. A row it can't request for one of §6.3's
// reasons is skipped, with that reason; one it may no longer request at all,
// as the person lost their Team owner role or the Team is gone, fails, with
// why. Its email to the Organization admins is held, and sent with the rest
// as one once the bulk action ends.
func (r *Runner) request(ctx context.Context, log *slog.Logger, action dbq.GetBulkActionToRunRow, it row) outcome {
	team := "its"
	if action.TeamName != nil {
		team = "the " + *action.TeamName
	}
	requested := outcome{state: StateDone, message: fmt.Sprintf("Requested for %s Team.", team)}
	if it.AskedAt != nil {
		// It requested in a take whose outcome wasn't recorded, as when its
		// job died.
		return requested
	}
	if cur, err := r.q.GetBulkActionToRun(ctx, action.ID); err == nil && Status(cur.Status) != StatusRunning {
		return notStarted
	}
	if action.TeamID == nil {
		return outcome{state: StateFailed, message: fmt.Sprintf("%s Team was deleted, so Lookout left it.", capitalize(team))}
	}
	if r.claims == nil {
		return r.unexpected(ctx, log, it, errors.New("the worker was started without claims (worker.WithClaims), so it can't request"))
	}
	if action.Justification == nil {
		return r.unexpected(ctx, log, it, errors.New("the bulk Request has no justification"))
	}
	m, failed := r.member(ctx, log, action, it)
	if failed != nil {
		return *failed
	}
	err := r.claims.RequestForBulk(ctx, m, it.ObjectID, *action.TeamID, action.ID, *action.Justification)
	skipped := func(reason string) outcome {
		return outcome{state: StateSkipped, reason: reason, message: claimSkips[reason]}
	}
	switch {
	case err == nil:
		return requested
	case errors.Is(err, claims.ErrBulkActionStopped):
		return notStarted
	case errors.Is(err, claims.ErrAlreadyClaimed):
		return alreadyClaimed(err)
	case errors.Is(err, claims.ErrConnectionApp):
		return skipped("connection_app_registration")
	case errors.Is(err, entra.ErrDeletedInEntra):
		return skipped("deleted_in_entra")
	case errors.Is(err, claims.ErrRequestPending):
		return outcome{state: StateSkipped, reason: "request_pending", message: fmt.Sprintf("%s Team already has a pending request for it.", capitalize(team))}
	case errors.Is(err, tenancy.ErrTeamNotFound):
		return outcome{state: StateFailed, message: fmt.Sprintf("%s Team was deleted, so Lookout left it.", capitalize(team))}
	case errors.Is(err, tenancy.ErrForbidden):
		return outcome{state: StateFailed, message: fmt.Sprintf(
			"The person who started this bulk action is no longer a Team owner of %s Team or an Organization admin, so Lookout left it.", team)}
	case errors.Is(err, tenancy.ErrNotFound):
		return outcome{state: StateFailed, message: "Lookout no longer has this app registration: its Entra tenant may have been removed."}
	}
	return r.unexpected(ctx, log, it, err)
}

// decided is what a request's row says once it's done, by action.
var decided = map[Action]string{Approve: "Approved.", Deny: "Denied.", Cancel: "Cancelled."}

// decide approves, denies or cancels one request, a claim request or a
// Membership request, as the person, now, through the single decision's or
// Cancel's own code (claims.Service.DecideForBulk, CancelForBulk;
// tenancy.Service.DecideMembershipRequestForBulk,
// CancelMembershipRequestForBulk): a row is decided only if one decision by
// them would be, at that moment. It decides only while its bulk action
// runs, checked under the bulk action's lock, and records on its row that it
// did, in the decision's transaction: so a row taken again, after a crash,
// knows, and a Stop that came first leaves it not started. A row it can't
// decide for one of §6.3's reasons is skipped, in the words it was
// prepared with (requestSkips); one the person may no longer decide at all,
// as they're no longer an Organization admin or the Team's Team owner, fails,
// with why. Its emails are held, and sent as one for each Team once the bulk
// action ends.
func (r *Runner) decide(ctx context.Context, log *slog.Logger, action dbq.GetBulkActionToRunRow, it row) outcome {
	a := Action(action.Action)
	done := outcome{state: StateDone, message: decided[a]}
	if it.AskedAt != nil {
		// It decided in a take whose outcome wasn't recorded, as when its job
		// died.
		return done
	}
	if cur, err := r.q.GetBulkActionToRun(ctx, action.ID); err == nil && Status(cur.Status) != StatusRunning {
		return notStarted
	}
	kind := tenancy.RequestKind(deref(it.ObjectKind))
	if kind != tenancy.KindClaim && kind != tenancy.KindMembership {
		return r.unexpected(ctx, log, it, fmt.Errorf("a request's row of kind %q", kind))
	}
	if r.claims == nil || r.teams == nil {
		return r.unexpected(ctx, log, it, errors.New("the worker was started without claims and Teams (worker.WithClaims), so it can't decide requests"))
	}
	m, failed := r.member(ctx, log, action, it)
	if failed != nil {
		return *failed
	}
	reason := deref(action.Reason)
	if r.BeforeDecide != nil {
		ctx = tenancy.WithBeforeBulkDecide(ctx, func() { r.BeforeDecide(int(it.Position)) })
	}
	var err error
	switch {
	case a == Cancel && kind == tenancy.KindClaim:
		err = r.claims.CancelForBulk(ctx, m, it.ObjectID, action.ID)
	case a == Cancel:
		err = r.teams.CancelMembershipRequestForBulk(ctx, m, it.ObjectID, action.ID)
	case kind == tenancy.KindClaim:
		status := claims.StatusApproved
		if a == Deny {
			status = claims.StatusDenied
		}
		err = r.claims.DecideForBulk(ctx, m, it.ObjectID, status, reason, action.ID)
	default:
		status := tenancy.RequestApproved
		if a == Deny {
			status = tenancy.RequestDenied
		}
		err = r.teams.DecideMembershipRequestForBulk(ctx, m, it.ObjectID, status, reason, action.ID)
	}
	skipped := func(reason string) outcome {
		return outcome{state: StateSkipped, reason: reason, message: requestSkips[reason]}
	}
	decidedAlready, gone := (*tenancy.RequestDecidedError)(nil), (*tenancy.RequestGoneError)(nil)
	switch {
	case err == nil:
		return done
	case errors.Is(err, tenancy.ErrBulkActionStopped):
		return notStarted
	case errors.As(err, &decidedAlready):
		return outcome{state: StateSkipped, reason: "not_pending", message: decidedAlready.Message()}
	case errors.As(err, &gone):
		// Pending, but its Team, or who asked to join, is gone.
		return outcome{state: StateSkipped, reason: "request_gone", message: gone.Message()}
	case errors.Is(err, claims.ErrAlreadyClaimed):
		return alreadyClaimed(err)
	case errors.Is(err, claims.ErrConnectionApp):
		return skipped("connection_app_registration")
	case errors.Is(err, entra.ErrDeletedInEntra):
		return skipped("deleted_in_entra")
	case errors.Is(err, tenancy.ErrAlreadyTeamMember):
		return skipped("already_on_team")
	case errors.Is(err, tenancy.ErrOwnMembershipRequest):
		return skipped("own_request")
	case errors.Is(err, tenancy.ErrNotRequester), a == Cancel && errors.Is(err, tenancy.ErrForbidden):
		return skipped("not_requester")
	case errors.Is(err, tenancy.ErrForbidden):
		return outcome{state: StateFailed, message: "The person who started this bulk action is no longer an Organization admin, so Lookout left it."}
	case a != Cancel && errors.Is(err, tenancy.ErrMembershipRequestNotFound):
		// Its Team owners and Organization admins see a Membership request;
		// anyone else who may not decide it can't.
		return outcome{state: StateFailed, message: "The person who started this bulk action is no longer a Team owner of its Team or an Organization admin, so Lookout left it."}
	case errors.Is(err, claims.ErrRequestNotFound), errors.Is(err, tenancy.ErrMembershipRequestNotFound):
		return outcome{state: StateFailed, message: "Lookout no longer has this request, or the person who started this bulk action can no longer see it, so Lookout left it."}
	case errors.Is(err, tenancy.ErrNotFound):
		return outcome{state: StateFailed, message: "Lookout no longer has its app registration: its Entra tenant may have been removed."}
	}
	return r.unexpected(ctx, log, it, err)
}

// deleteTeam deletes one Team, as the person, now, through one Delete
// Team's own code (tenancy.Service.DeleteTeamForBulk): it releases the
// app registrations the Team claims, deleting their Rotation bindings,
// cancels its pending requests and ends every membership of it, only if one
// Delete Team by them would, at that moment. It deletes only while its bulk
// action runs, checked under the bulk action's lock, and records on its row
// that it did, in the delete's transaction: so a row taken again, after a
// crash, knows, and a Stop that came first leaves it not started. A Team
// someone else deleted first is skipped; one the person may no longer
// delete, as they're no longer its Team owner or an Organization admin,
// fails, with why. A rotation, or a cleanup of an expired client secret,
// running on one of its app registrations holds it up: the row tries again
// after 1, 5 and 15 minutes, then fails, saying so. Deleting a Team emails
// no one, as one Delete Team doesn't.
func (r *Runner) deleteTeam(ctx context.Context, log *slog.Logger, action dbq.GetBulkActionToRunRow, it row) outcome {
	done := outcome{state: StateDone, message: "Deleted."}
	if it.AskedAt != nil {
		// It deleted in a take whose outcome wasn't recorded, as when its job
		// died.
		return done
	}
	if cur, err := r.q.GetBulkActionToRun(ctx, action.ID); err == nil && Status(cur.Status) != StatusRunning {
		return notStarted
	}
	if r.teams == nil {
		return r.unexpected(ctx, log, it, errors.New("the worker was started without Teams (worker.WithClaims), so it can't delete Teams"))
	}
	m, failed := r.member(ctx, log, action, it)
	if failed != nil {
		return *failed
	}
	if r.BeforeDelete != nil {
		ctx = tenancy.WithBeforeBulkDelete(ctx, func() { r.BeforeDelete(int(it.Position)) })
	}
	err := r.teams.DeleteTeamForBulk(ctx, m, it.ObjectID, action.ID)
	switch running := (*expiredcleanup.RunningError)(nil); {
	case err == nil:
		return done
	case errors.Is(err, tenancy.ErrBulkActionStopped):
		return notStarted
	case errors.Is(err, tenancy.ErrTeamNotFound):
		return outcome{state: StateSkipped, reason: "already_deleted", message: teamAlreadyDeleted}
	case errors.Is(err, tenancy.ErrForbidden):
		return outcome{state: StateFailed, message: fmt.Sprintf(
			"The person who started this bulk action is no longer a Team owner of the %s Team or an Organization admin, so Lookout left it.", it.Name)}
	case errors.Is(err, claims.ErrRotationInProgress):
		return r.heldUp(it, "Lookout is rotating the client secret of one of its app registrations' Rotation bindings, and will try again once it's done.",
			"Lookout was rotating the client secret of one of its app registrations' Rotation bindings each time it tried, so it left it. Delete it once the rotation is done.")
	case errors.As(err, &running):
		return r.heldUp(it, fmt.Sprintf("Lookout is cleaning up an expired client secret of %s, and will try again once it's done.", running.AppRegistration),
			fmt.Sprintf("Lookout was cleaning up an expired client secret of %s each time it tried, so it left it. Delete it once that's done.", running.AppRegistration))
	}
	return r.unexpected(ctx, log, it, err)
}

// heldUp is the outcome of a row that something else, which finishes on its
// own, holds up: tried again after 1, 5 and 15 minutes, saying waiting,
// then failed, saying gaveUp.
func (r *Runner) heldUp(it row, waiting, gaveUp string) outcome {
	if int(it.Retries) >= MaxRetries {
		return outcome{giveUp: true, message: gaveUp}
	}
	return outcome{retry: retryWait(int(it.Retries) + 1), countRetry: true, message: waiting}
}

// capitalize is s with its first letter a capital.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// settled is the row's outcome from what's recorded of its client secrets.
// While any it asked for is still queued, such as one that failed in a way
// that may pass or one Lookout can't tell was deleted yet, it waits, as
// package bindings' own tries and recoveries bound that: a minute, or by the
// cleanup's tries, 1, 5 or 15 minutes. Otherwise it's done if none failed,
// failed if any did, or skipped if none was deleted only because each was
// left, saying in each case how many were deleted and why not the others.
func (r *Runner) settled(ctx context.Context, log *slog.Logger, id uuid.UUID, it row) outcome {
	queued, err := r.q.BulkCleanupsQueued(ctx, dbq.BulkCleanupsQueuedParams{BulkActionID: &id, AppRegistrationID: it.ObjectID})
	if err != nil {
		return r.unexpected(ctx, log, it, fmt.Errorf("look for the row's queued cleanups: %w", err))
	}
	if queued.Queued > 0 {
		wait := time.Minute
		if queued.Decided == 0 && queued.Tries > 0 {
			wait = retryWait(int(queued.Tries))
		}
		return outcome{retry: wait, message: "Lookout is still cleaning up some of its expired client secrets, and will try again."}
	}
	cur, err := r.q.GetBulkItem(ctx, dbq.GetBulkItemParams{BulkActionID: id, Position: it.Position})
	if err != nil {
		return r.unexpected(ctx, log, it, fmt.Errorf("read the row: %w", err))
	}
	var outcomes map[string]bindings.BulkKeyOutcome
	if err := json.Unmarshal(cur.Outcomes, &outcomes); err != nil {
		return r.unexpected(ctx, log, it, fmt.Errorf("read what came of the row's client secrets: %w", err))
	}
	return summarize(outcomes)
}

// summarize is a row's outcome from what came of each of its client
// secrets, by key ID: each counted once, as its latest outcome says. It's
// done if any was deleted and none failed; failed if any failed; not started
// if the bulk action stopped before any was deleted; and otherwise skipped,
// as someone asked for each again (asked_again) or each was left
// (nothing_to_clean_up). Its message says how many were deleted and why not
// the others, each a sentence.
func summarize(outcomes map[string]bindings.BulkKeyOutcome) outcome {
	var deleted, stopped int
	var skipped []bindings.ExpiredSkipped
	var notDeleted []string
	// askedAgain counts, by who, those someone asked for again, in the order
	// first seen.
	askedAgain := map[string]int{}
	var askers []string
	for _, k := range slices.Sorted(maps.Keys(outcomes)) {
		o := outcomes[k]
		switch {
		case o.State == bindings.BulkKeyDeleted:
			deleted++
		case o.State == bindings.BulkKeySkipped && o.Reason == bindings.BulkReasonAskedAgain:
			who := o.By
			if who == "" {
				who = "Someone"
			}
			if askedAgain[who] == 0 {
				askers = append(askers, who)
			}
			askedAgain[who]++
		case o.State == bindings.BulkKeySkipped && o.Reason == bindings.BulkReasonStopped:
			stopped++
		case o.State == bindings.BulkKeySkipped:
			id, _ := uuid.Parse(k)
			skipped = append(skipped, bindings.ExpiredSkipped{KeyID: id, Reason: bindings.ExpiredSkip(o.Reason)})
		default:
			notDeleted = append(notDeleted, o.Message)
		}
	}
	total := len(outcomes)
	switch {
	case total == 0:
		return outcome{state: StateSkipped, reason: "nothing_to_clean_up",
			message: "Lookout deleted none of its expired client secrets: none was left to clean up, or each changed before it could, such as by an exemption or a Rotation binding. Reload the app registration."}
	case deleted == total:
		return outcome{state: StateDone, message: deletedCount(deleted)}
	case deleted == 0 && len(notDeleted) == 0 && len(askers) == 0 && stopped == 0:
		return outcome{state: StateSkipped, reason: "nothing_to_clean_up", message: (&bindings.NothingToCleanUpError{Skipped: skipped}).Message()}
	}
	// "the other one", "one of them", "2 of them", or every one of its own.
	rest := total - deleted
	which := func(n int) (string, string) {
		switch {
		case n == total && n == 1:
			return "its expired client secret", "it"
		case n == total:
			return fmt.Sprintf("its %d expired client secrets", n), "them"
		case n == 1 && rest == 1:
			return "the other one", "it"
		case n == 1:
			return "one of them", "it"
		}
		return fmt.Sprintf("%d of them", n), "them"
	}
	var parts []string
	if deleted > 0 {
		parts = append(parts, fmt.Sprintf("Deleted %d of %d client secrets.", deleted, total))
	}
	if len(skipped) > 0 {
		if deleted > 0 && rest == len(skipped) {
			parts = append(parts, bindings.QueuedSkippedSummary(skipped))
		} else {
			parts = append(parts, bindings.SkippedSummary(skipped))
		}
	}
	for _, who := range askers {
		what, it := which(askedAgain[who])
		parts = append(parts, fmt.Sprintf("%s asked for %s to be cleaned up again, so Lookout cleans %s up for them.", who, what, it))
	}
	if len(askers) > 0 {
		parts = append(parts, "Reload the app registration to see how it went.")
	}
	if stopped > 0 {
		what, _ := which(stopped)
		parts = append(parts, fmt.Sprintf("Stopped before Lookout deleted %s.", what))
	}
	parts = append(parts, counted(notDeleted, "weren't deleted: ")...)
	out := outcome{message: strings.Join(parts, " ")}
	switch {
	case len(notDeleted) > 0:
		out.state = StateFailed
	case deleted > 0:
		out.state = StateDone
	case stopped > 0:
		out.state = StateNotStarted
	case len(skipped) == 0:
		// Every one was asked for again: their requests do them.
		out.state, out.reason = StateSkipped, bindings.BulkReasonAskedAgain
	default:
		out.state, out.reason = StateSkipped, "nothing_to_clean_up"
	}
	return out
}

// counted is each of sentences once, in order, after "N " and many if it
// was said N times.
func counted(sentences []string, many string) []string {
	counts := map[string]int{}
	var distinct []string
	for _, m := range sentences {
		if counts[m] == 0 {
			distinct = append(distinct, m)
		}
		counts[m]++
	}
	out := make([]string, len(distinct))
	for i, m := range distinct {
		out[i] = m
		if counts[m] > 1 {
			out[i] = fmt.Sprintf("%d %s%s", counts[m], many, m)
		}
	}
	return out
}

// deletedCount says how many client secrets a row deleted.
func deletedCount(n int) string {
	if n == 1 {
		return "Deleted 1 client secret."
	}
	return fmt.Sprintf("Deleted %d client secrets.", n)
}

// unexpected is the outcome of an error no case covers: tried again after
// 1, 5 and 15 minutes, then failed (§8.5).
func (r *Runner) unexpected(ctx context.Context, log *slog.Logger, it row, err error) outcome {
	log.ErrorContext(ctx, "a bulk action's row hit an error Lookout didn't expect", "retries", it.Retries, "error", err)
	if int(it.Retries) >= MaxRetries {
		return outcome{giveUp: true, message: "Lookout hit an error it didn't expect each time it tried, so it stopped. Check Lookout's logs."}
	}
	return outcome{retry: retryWait(int(it.Retries) + 1), countRetry: true, message: "Lookout hit an error it didn't expect, and will try again."}
}
