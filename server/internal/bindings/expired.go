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
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Cleaning up Expired client secrets (#400): deleting from Entra, when a
// Team owner of the claiming Team or an Organization admin asks, an app
// registration's unmanaged client secrets that have expired. It's the
// Cleanup that GLOSSARY widens to Expired client secrets, but it shares
// nothing else with a binding's: what qualifies, who may, how it deletes
// (removeExpired) and what's recorded are its own.
const (
	// ExpiredCleanupMargin is how long ago a client secret must have
	// expired, by Entra's own date, for Lookout to delete it, allowing for
	// clocks: one that expired less than this ago isn't asked for, or, if
	// Entra's date says so, deleted.
	ExpiredCleanupMargin = 5 * time.Minute
	// ExpiredCleanupTimeout bounds one cleanup's calls to Entra, as
	// CleanupTimeout does a binding's.
	ExpiredCleanupTimeout = 2 * time.Minute
	// ExpiredCleanupTries is how many times a client secret is tried, when
	// it surely fails in a way that may pass, such as Entra unreadable
	// before any delete, before it's no longer queued; how many unclear
	// answers to removePassword a decision may have before it ends; and how
	// many times River tries the job.
	ExpiredCleanupTries = 3
	// expiredCleanupLease is how long a job holds the client secrets it
	// took: longer than the job may run, its calls to Entra
	// (ExpiredCleanupTimeout) and then a minute to record what they did, by
	// a margin, so that only one that died lets go of them this way.
	expiredCleanupLease = ExpiredCleanupTimeout + expiredRecordTimeout + expiredLeaseMargin
	// expiredRecordTimeout bounds recording what a cleanup did, its tries
	// included.
	expiredRecordTimeout = time.Minute
	// expiredLeaseMargin is how much longer than a job a lease lasts.
	expiredLeaseMargin = 2 * time.Minute
	// expiredCleanupSettle is how long a queued cleanup that no job holds
	// waits before the cleanup scheduler queues a job for it: its own job
	// is queued with it, and this one is for those whose job was taken
	// while another ran, or died.
	expiredCleanupSettle = time.Minute
	// MaxExpiredCleanupKeys is the most client secrets one request may name.
	MaxExpiredCleanupKeys = 200
)

// ExpiredSkip is why Clean up expired leaves a client secret it was asked
// for: it isn't an Expired client secret Lookout may delete now.
type ExpiredSkip string

// Reasons a client secret isn't cleaned up.
const (
	// SkipGone: the mirror no longer has it.
	SkipGone ExpiredSkip = "not_found"
	// SkipNoExpiry: it never expires.
	SkipNoExpiry ExpiredSkip = "no_expiry"
	// SkipNotExpired: it still works.
	SkipNotExpired ExpiredSkip = "not_expired"
	// SkipExpiredRecently: it expired less than ExpiredCleanupMargin ago.
	SkipExpiredRecently ExpiredSkip = "expired_recently"
	// SkipManaged: a Rotation binding tracks it, as current or superseded,
	// a rotation has it pending, or it's superseded.
	SkipManaged ExpiredSkip = "managed"
	// SkipOrphaned: it's orphaned, which Orphan handling looks after.
	SkipOrphaned ExpiredSkip = "orphaned"
	// SkipExempt: an exemption is in force on it, its own or its app
	// registration's.
	SkipExempt ExpiredSkip = "exempt"
	// SkipAttempted: it has the name of an addPassword attempt that hasn't
	// resolved, so it may be a rotation's, which that rotation settles.
	SkipAttempted ExpiredSkip = "attempted"
	// SkipRunning: a cleanup job is deleting it already.
	SkipRunning ExpiredSkip = "running"
)

// Message says why, for the person who asked.
func (s ExpiredSkip) Message() string {
	switch s {
	case SkipGone:
		return "It's no longer in Entra, as of Lookout's last read. Reload the app registration."
	case SkipNoExpiry:
		return "It never expires, so it may still be in use."
	case SkipNotExpired:
		return "It hasn't expired, so it may still be in use. Lookout cleans up only expired client secrets."
	case SkipExpiredRecently:
		return "It expired less than 5 minutes ago. Try again in a few minutes."
	case SkipManaged:
		return "A Rotation binding manages it, so Clean up expired leaves it to the binding."
	case SkipOrphaned:
		return "It's an orphaned client secret, which the Organization's Orphan handling looks after."
	case SkipExempt:
		return "It's exempt, so it stays. Remove the exemption, then ask again."
	case SkipRunning:
		return "It's already being cleaned up. Reload the app registration in a minute to see how it went."
	case SkipAttempted:
		return "A rotation that hasn't finished may have created it, so Lookout leaves it to that rotation. Try again once the rotation is done."
	}
	return "Lookout can't clean it up."
}

// Rechecked says why, for one that was asked for and then changed before
// the job took it.
func (s ExpiredSkip) Rechecked() string {
	switch s {
	case SkipManaged:
		return "A Rotation binding manages it now, so Lookout left it to the binding."
	case SkipOrphaned:
		return "It's an orphaned client secret now, which the Organization's Orphan handling looks after, so Lookout left it."
	case SkipExempt:
		return "It's exempt now, so Lookout left it. Remove the exemption, then ask again."
	case SkipAttempted:
		return "A rotation that hasn't finished may have created it, so Lookout left it to that rotation. Ask again once the rotation is done."
	}
	return s.Message()
}

// because is why, for one an earlier job decided to delete and may have
// deleted already, which changed before the job took it: a clause, to end
// "so Lookout stopped" (stopReason).
func (s ExpiredSkip) because() string {
	switch s {
	case SkipManaged:
		return "A Rotation binding manages it now"
	case SkipOrphaned:
		return "It's an orphaned client secret now, which the Organization's Orphan handling looks after"
	case SkipExempt:
		return "It's exempt now"
	case SkipAttempted:
		return "A rotation that hasn't finished may have created it"
	case SkipGone:
		return "Lookout's last sync no longer lists it"
	}
	return "Lookout can't clean it up any more"
}

// skipOf is why c isn't an Expired client secret Lookout may delete as of
// now, or "" if it is. Only the mirror's view: the job checks Entra's too.
func skipOf(c dbq.ListExpiredCleanupCandidatesRow, now time.Time) ExpiredSkip {
	if why := unmanagedSkip(c); why != "" {
		return why
	}
	return expirySkip(c.EndAt, now)
}

// unmanagedSkip is why c isn't one Clean up expired may touch, whenever it
// expires, or "" if it is: unmanaged, not orphaned, not exempt, and not an
// unresolved attempt's.
func unmanagedSkip(c dbq.ListExpiredCleanupCandidatesRow) ExpiredSkip {
	switch {
	case c.Tracked, c.Pending, c.Superseded:
		return SkipManaged
	case c.Orphaned:
		return SkipOrphaned
	case c.Exempt:
		return SkipExempt
	case c.Attempted:
		return SkipAttempted
	}
	return ""
}

// expirySkip is why a client secret that expires at end isn't expired
// enough, by now, to delete, or "" if it is.
func expirySkip(end *time.Time, now time.Time) ExpiredSkip {
	switch {
	case end == nil:
		return SkipNoExpiry
	case end.After(now):
		return SkipNotExpired
	case end.After(now.Add(-ExpiredCleanupMargin)):
		return SkipExpiredRecently
	}
	return ""
}

// ExpiredSkipped is a client secret Clean up expired was asked for and
// left, and why.
type ExpiredSkipped struct {
	KeyID  uuid.UUID
	Reason ExpiredSkip
}

// ExpiredCleanupQueued is what asking to clean up Expired client secrets
// did: the key IDs queued, in the order asked, and those left.
type ExpiredCleanupQueued struct {
	Queued  []uuid.UUID
	Skipped []ExpiredSkipped
}

// NothingToCleanUpError means none of the client secrets asked for is an
// Expired client secret Lookout may delete now. Skipped says why each was
// left.
type NothingToCleanUpError struct {
	Skipped []ExpiredSkipped
}

func (e *NothingToCleanUpError) Error() string {
	return fmt.Sprintf("none of the %d client secrets can be cleaned up", len(e.Skipped))
}

// Message says why, for the person who asked: one client secret's reason
// whole, or how many were left for each reason, the most first, each with
// what to do about it, if anything.
func (e *NothingToCleanUpError) Message() string {
	switch len(e.Skipped) {
	case 0:
		return "None of these can be cleaned up now."
	case 1:
		return "This client secret can't be cleaned up. " + e.Skipped[0].Reason.Message()
	}
	return "None of these can be cleaned up now. " + SkippedSummary(e.Skipped)
}

// SkippedSummary says why client secrets were left: how many for each
// reason, the most first, each with what to do about it, if anything; ""
// if none were.
func SkippedSummary(skipped []ExpiredSkipped) string {
	return skippedSummary(skipped, false)
}

// QueuedSkippedSummary is SkippedSummary after what a request queued, and
// after "Reload the app registration in a minute": "The other one …" if one
// was left, "Of the others, …" if more were, and "" if none were. One
// already being cleaned up needs no reload of its own.
func QueuedSkippedSummary(skipped []ExpiredSkipped) string {
	switch len(skipped) {
	case 0:
		return ""
	case 1:
		return "The other one " + skipped[0].Reason.are(1, true)
	}
	return "Of the others, " + skippedSummary(skipped, true)
}

func skippedSummary(skipped []ExpiredSkipped, queued bool) string {
	counts := map[ExpiredSkip]int{}
	var reasons []ExpiredSkip
	for _, k := range skipped {
		if counts[k.Reason] == 0 {
			reasons = append(reasons, k.Reason)
		}
		counts[k.Reason]++
	}
	slices.SortFunc(reasons, func(a, b ExpiredSkip) int {
		if n := counts[b] - counts[a]; n != 0 {
			return n
		}
		return slices.Index(skipOrder, a) - slices.Index(skipOrder, b)
	})
	parts := make([]string, len(reasons))
	for i, r := range reasons {
		parts[i] = fmt.Sprintf("%d %s", counts[r], r.are(counts[r], queued))
	}
	return strings.Join(parts, " ")
}

// skipOrder is the order reasons left as many client secrets are listed in.
var skipOrder = []ExpiredSkip{
	SkipExempt, SkipManaged, SkipOrphaned, SkipAttempted, SkipRunning,
	SkipNotExpired, SkipNoExpiry, SkipExpiredRecently, SkipGone,
}

// are says, after their count, what n client secrets left for s are, and
// what to do about it, if anything, as a sentence: Message's next step,
// cut to fit. With queued, after a request that queued some, one already
// being cleaned up has no step of its own.
func (s ExpiredSkip) are(n int, queued bool) string {
	pick := func(one, many string) string {
		if n == 1 {
			return one
		}
		return many
	}
	switch s {
	case SkipGone:
		return pick("is", "are") + " no longer in Entra, as of Lookout's last read."
	case SkipNoExpiry:
		return pick("never expires, so it", "never expire, so they") + " may still be in use."
	case SkipNotExpired:
		return pick("hasn't expired, so it", "haven't expired, so they") + " may still be in use."
	case SkipExpiredRecently:
		return "expired less than 5 minutes ago: try again in a few minutes."
	case SkipManaged:
		return pick("is managed by a Rotation binding, which looks after it.", "are managed by Rotation bindings, which look after them.")
	case SkipOrphaned:
		return pick("is an orphaned client secret", "are orphaned client secrets") + ", which Orphan handling looks after."
	case SkipExempt:
		return pick("is exempt: remove the exemption", "are exempt: remove their exemptions") + ", then ask again."
	case SkipAttempted:
		return pick("may belong to an unfinished rotation: try again once it's done.", "may belong to unfinished rotations: try again once they're done.")
	case SkipRunning:
		if queued {
			return pick("is", "are") + " already being cleaned up."
		}
		return pick("is", "are") + " already being cleaned up: reload the app registration in a minute."
	}
	return "can't be cleaned up."
}

// CleanUpExpired asks for some of an app registration's Expired client
// secrets, by key ID, to be deleted from Entra, and queues the job that
// does it (CleanUpExpiredWorker): unmanaged ones that have expired, at
// least ExpiredCleanupMargin ago, and that aren't exempt (D15-D17). Any
// other is left, and Skipped says why. Only on a claimed app registration,
// that isn't a connection's and that its Entra tenant's write mode lets
// Lookout write to, as for rotating (Rotatable, D18, D19); and only Team
// owners of the claiming Team and Organization admins can. Asking again
// for one already queued queues nothing more, but the latest asker takes it
// over: the job checks their rights, and deletes as them. Nothing is
// audited until the job deletes it, with the person as its actor.
func (s *Service) CleanUpExpired(ctx context.Context, m tenancy.Membership, appRegistrationID uuid.UUID, keyIDs []uuid.UUID) (ExpiredCleanupQueued, error) {
	out, err := requestExpired(ctx, s.pool, s.q, s.jobs, m, appRegistrationID, keyIDs, nil)
	if err != nil {
		return ExpiredCleanupQueued{}, err
	}
	s.log.InfoContext(ctx, "queued a cleanup of expired client secrets", "organization_id", m.OrgID,
		"app_registration_id", appRegistrationID, "queued", len(out.Queued), "skipped", len(out.Skipped))
	return out, nil
}

// ErrBulkActionStopped means a bulk action's row was about to ask for its
// cleanups when the bulk action had stopped: it asked for nothing.
var ErrBulkActionStopped = errors.New("the bulk action has stopped")

// RequestExpiredForBulk asks, for a bulk action (package bulk), for keyIDs,
// the client secrets its row counted as it was prepared, which the person
// confirmed, to be cleaned up, as m, now: each is checked and queued as
// CleanUpExpired does one asked for on its own, with the same refusals and
// reasons, but no job is queued. The bulk action's job does it, by calling
// CleanUpExpired, at the pace of its write budget. In the same transaction
// it checks that the bulk action is still running, under a lock its Stop
// waits for (ErrBulkActionStopped if not), and records on its row that it
// asked, and each client secret it left, with why: a row asks only once.
// The audit entry of each it deletes names bulkActionID, and what came of
// each is recorded on the row too.
func (r *Rotator) RequestExpiredForBulk(ctx context.Context, m tenancy.Membership, appRegistrationID, bulkActionID uuid.UUID, keyIDs []uuid.UUID) (ExpiredCleanupQueued, error) {
	return requestExpired(ctx, r.pool, r.q, nil, m, appRegistrationID, keyIDs, &bulkActionID)
}

// requestExpired checks and queues the cleanups of keyIDs, as
// Service.CleanUpExpired says, for bulkActionID, if it isn't nil, and
// queues the job that does them if jobs isn't nil.
func requestExpired(ctx context.Context, pool *pgxpool.Pool, q0 *dbq.Queries, jobs *river.Client[pgx.Tx], m tenancy.Membership,
	appRegistrationID uuid.UUID, keyIDs []uuid.UUID, bulkActionID *uuid.UUID,
) (ExpiredCleanupQueued, error) {
	app, err := checkManageable(ctx, q0, m, appRegistrationID)
	if err != nil {
		return ExpiredCleanupQueued{}, err
	}
	var out ExpiredCleanupQueued
	err = inTx(ctx, pool, q0, func(tx pgx.Tx, q *dbq.Queries) error {
		out = ExpiredCleanupQueued{Queued: []uuid.UUID{}, Skipped: []ExpiredSkipped{}}
		_, locked, err := lockManageable(ctx, q, m, appRegistrationID, *app.TeamID)
		if err != nil {
			return err
		}
		if bulkActionID != nil {
			// After the Organization's lock, as Stop takes them in that order.
			status, err := q.LockBulkActionStatus(ctx, *bulkActionID)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != "running") {
				return ErrBulkActionStopped
			} else if err != nil {
				return fmt.Errorf("read the bulk action: %w", err)
			}
		}
		// Their cleanups, in key ID order, as everything else that ends or
		// takes them locks them, whatever order they were asked in.
		if err := q.LockExpiredCleanups(ctx, dbq.LockExpiredCleanupsParams{AppRegistrationID: appRegistrationID, KeyIds: keyIDs}); err != nil {
			return fmt.Errorf("lock the queued cleanups: %w", err)
		}
		candidates, err := q.ListExpiredCleanupCandidates(ctx, dbq.ListExpiredCleanupCandidatesParams{
			AppRegistrationID: appRegistrationID, KeyIds: keyIDs,
		})
		if err != nil {
			return fmt.Errorf("read the client secrets: %w", err)
		}
		byKey := make(map[uuid.UUID]dbq.ListExpiredCleanupCandidatesRow, len(candidates))
		for _, c := range candidates {
			byKey[c.KeyID] = c
		}
		now := time.Now()
		for _, k := range keyIDs {
			if slices.Contains(out.Queued, k) || slices.ContainsFunc(out.Skipped, func(s ExpiredSkipped) bool { return s.KeyID == k }) {
				continue
			}
			c, ok := byKey[k]
			if !ok {
				out.Skipped = append(out.Skipped, ExpiredSkipped{KeyID: k, Reason: SkipGone})
				continue
			}
			if why := skipOf(c, now); why != "" {
				out.Skipped = append(out.Skipped, ExpiredSkipped{KeyID: k, Reason: why})
				continue
			}
			// Whose it is now, if anyone's: asking takes it over.
			was, err := q.GetQueuedExpiredCleanup(ctx, dbq.GetQueuedExpiredCleanupParams{AppRegistrationID: appRegistrationID, KeyID: k})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("read the queued cleanup: %w", err)
			}
			n, err := q.RequestExpiredCleanup(ctx, dbq.RequestExpiredCleanupParams{
				AppRegistrationID: appRegistrationID, KeyID: k, OrganizationID: m.OrgID, RequestedBy: &m.AccountID,
				TeamID: locked.TeamID, BulkActionID: bulkActionID,
			})
			if err != nil {
				return fmt.Errorf("queue the cleanup: %w", err)
			}
			if n > 0 && was != nil && (bulkActionID == nil || *was != *bulkActionID) {
				// Another bulk action asked for it, and this takes it over: its
				// row says so, as it won't hear what came of it.
				if err := takenOver(ctx, q, appRegistrationID, *was, k, m.AccountID); err != nil {
					return err
				}
			}
			if n == 0 {
				// A job holds it, or has decided to delete it: it's that
				// job's, and nothing more is queued.
				out.Skipped = append(out.Skipped, ExpiredSkipped{KeyID: k, Reason: SkipRunning})
				continue
			}
			out.Queued = append(out.Queued, k)
		}
		if bulkActionID != nil {
			if err := markBulkAsked(ctx, q, appRegistrationID, *bulkActionID, out.Skipped); err != nil {
				return err
			}
		}
		if len(out.Queued) == 0 || jobs == nil {
			return nil
		}
		// One job for the app registration, queued or running, takes every
		// client secret queued for it.
		if _, err := jobs.InsertTx(ctx, tx, ExpiredCleanupArgs{AppRegistrationID: appRegistrationID}, nil); err != nil {
			return fmt.Errorf("queue the cleanup job: %w", err)
		}
		return nil
	})
	if err != nil {
		return ExpiredCleanupQueued{}, err
	}
	if len(out.Queued) == 0 {
		// Nothing was queued; for a bulk action, what it left is recorded.
		return ExpiredCleanupQueued{}, &NothingToCleanUpError{Skipped: out.Skipped}
	}
	return out, nil
}

// What came of a client secret of a bulk action's row (package bulk), as
// its outcomes record it.
const (
	BulkKeyDeleted     = "deleted"
	BulkKeyFailed      = "failed"
	BulkKeyUnconfirmed = "unconfirmed"
	BulkKeySkipped     = "skipped"
)

// BulkKeyOutcome is what came of a client secret of a bulk action's row:
// its state, for one skipped why as an ExpiredSkip, and what to tell the
// person, for one not deleted.
type BulkKeyOutcome struct {
	State   string `json:"state"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
	// By is who asked for it again, for one BulkReasonAskedAgain.
	By string `json:"by,omitempty"`
}

// RecordBulkOutcome records, in q's transaction, what came of keyID on the
// row of bulkActionID, replacing what was recorded of it before.
func RecordBulkOutcome(ctx context.Context, q *dbq.Queries, appRegistrationID, bulkActionID, keyID uuid.UUID, o BulkKeyOutcome) error {
	return recordBulkOutcome(ctx, q, appRegistrationID, &bulkActionID, keyID, o)
}

// recordBulkOutcome records, in q's transaction, what came of keyID on the
// row of the bulk action that asked for it, if one did, replacing what was
// recorded of it before.
func recordBulkOutcome(ctx context.Context, q *dbq.Queries, appRegistrationID uuid.UUID, bulkActionID *uuid.UUID, keyID uuid.UUID, o BulkKeyOutcome) error {
	if bulkActionID == nil {
		return nil
	}
	raw, err := json.Marshal(o)
	if err != nil {
		return fmt.Errorf("record what came of the client secret on its bulk action: %w", err)
	}
	if err := q.RecordBulkItemOutcome(ctx, dbq.RecordBulkItemOutcomeParams{
		BulkActionID: *bulkActionID, AppRegistrationID: appRegistrationID, KeyID: keyID.String(), Outcome: raw,
	}); err != nil {
		return fmt.Errorf("record what came of the client secret on its bulk action: %w", err)
	}
	return nil
}

// Why a client secret a bulk action's row asked for wasn't deleted by it,
// though nothing went wrong: someone asked for it again, and their request
// does it (BulkReasonAskedAgain); or the bulk action was stopped before
// Lookout deleted it (BulkReasonStopped).
const (
	BulkReasonAskedAgain = "asked_again"
	BulkReasonStopped    = "stopped"
)

// takenOver records, in q's transaction, on the row of the bulk action that
// had keyID's cleanup queued, that accountID has asked for it again, so
// their request does it from now on.
func takenOver(ctx context.Context, q *dbq.Queries, appRegistrationID, bulkActionID, keyID, accountID uuid.UUID) error {
	who := "Someone"
	if name, err := q.GetAccountDisplayName(ctx, accountID); err == nil && name != "" {
		who = name
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read who asked again: %w", err)
	}
	return recordBulkOutcome(ctx, q, appRegistrationID, &bulkActionID, keyID, BulkKeyOutcome{
		State: BulkKeySkipped, Reason: BulkReasonAskedAgain, By: who,
		Message: who + " asked for it to be cleaned up again, so Lookout cleans it up for them. Reload the app registration to see how it went.",
	})
}

// What a bulk action that stopped says of a cleanup it asked for and that
// it ended before Lookout deleted it: on the app registration's page
// (BulkStoppedCleanup), and on its row (BulkStoppedOutcome).
const (
	BulkStoppedCleanup = "The bulk action that asked for this cleanup was stopped before Lookout deleted it. Ask again if it should go."
	BulkStoppedOutcome = "Stopped before Lookout deleted it."
)

// endStoppedBulkCleanups ends, in q's transaction, under the Organization's
// lock, the app registration's queued cleanups that a bulk action no longer
// running asked for, and that no job holds or has decided to delete, and
// records each on its row as stopped.
func endStoppedBulkCleanups(ctx context.Context, q *dbq.Queries, appRegistrationID uuid.UUID) error {
	page := BulkStoppedCleanup
	ended, err := q.FailStoppedBulkCleanups(ctx, dbq.FailStoppedBulkCleanupsParams{AppRegistrationID: appRegistrationID, CleanupError: &page})
	if err != nil {
		return fmt.Errorf("end the cleanups of stopped bulk actions: %w", err)
	}
	for _, c := range ended {
		if err := recordBulkOutcome(ctx, q, appRegistrationID, &c.BulkActionID, c.KeyID, BulkKeyOutcome{
			State: BulkKeySkipped, Reason: BulkReasonStopped, Message: BulkStoppedOutcome,
		}); err != nil {
			return err
		}
	}
	return nil
}

// markBulkAsked records, in q's transaction, that a bulk action's row has
// asked for its app registration's cleanups, and each client secret it
// left, with why.
func markBulkAsked(ctx context.Context, q *dbq.Queries, appRegistrationID, bulkActionID uuid.UUID, skipped []ExpiredSkipped) error {
	out := make(map[string]BulkKeyOutcome, len(skipped))
	for _, k := range skipped {
		out[k.KeyID.String()] = BulkKeyOutcome{State: BulkKeySkipped, Reason: string(k.Reason), Message: k.Reason.Rechecked()}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return fmt.Errorf("record what the bulk action's row asked for: %w", err)
	}
	n, err := q.MarkBulkItemAsked(ctx, dbq.MarkBulkItemAskedParams{
		BulkActionID: bulkActionID, AppRegistrationID: appRegistrationID, Skipped: raw,
	})
	if err != nil {
		return fmt.Errorf("record what the bulk action's row asked for: %w", err)
	}
	if n != 1 {
		// A row asks once: another job's ask got there first.
		return fmt.Errorf("record what the bulk action's row asked for: it has asked already")
	}
	return nil
}

// ExpiredCleanup is a queued or failed cleanup of one of an app
// registration's Expired client secrets, as its page shows it.
type ExpiredCleanup struct {
	KeyID  uuid.UUID
	Queued bool
	// Error is why the last try failed, if it did, or, while Uncertain, why
	// Lookout can't tell yet whether it was deleted.
	Error *string
	// Uncertain means a job decided to delete it and Lookout can't tell yet
	// what came of it: a later job looks again. It isn't a failure.
	Uncertain bool
}

// ExpiredCleanupsOf lists the app registration's cleanups of Expired client
// secrets that are queued or failed. Any Organization member may read them.
func ExpiredCleanupsOf(ctx context.Context, db dbq.DBTX, orgID, appRegistrationID uuid.UUID) ([]ExpiredCleanup, error) {
	rows, err := dbq.New(db).ListExpiredCleanupsOf(ctx, dbq.ListExpiredCleanupsOfParams{OrganizationID: orgID, AppRegistrationID: appRegistrationID})
	if err != nil {
		return nil, fmt.Errorf("list the cleanups of expired client secrets: %w", err)
	}
	out := make([]ExpiredCleanup, len(rows))
	for i, r := range rows {
		out[i] = ExpiredCleanup{KeyID: r.KeyID, Queued: r.Queued, Error: r.CleanupError, Uncertain: r.Uncertain}
	}
	return out, nil
}

// ExpiredCleanupResult is what a call to Rotator.CleanUpExpired did.
type ExpiredCleanupResult struct {
	// Deleted counts the Expired client secrets deleted from Entra, or found
	// gone, each audited.
	Deleted int
	// Failed counts those Lookout surely didn't delete, each with why.
	Failed int
	// Kept counts those Lookout can't tell were deleted or not, each
	// keeping its decision, for a later job to read Entra again.
	Kept int
	// Unconfirmed counts those Lookout couldn't tell about after its last
	// recovery, or after its last unclear try when one of them was a 400:
	// each is audited as one that may have been deleted, and let go.
	Unconfirmed int
	// Again means some failed in a way that may pass, and are queued for
	// another try.
	Again bool
	// Waiting means more are queued for the app registration than this
	// call took: asked for while it ran.
	Waiting bool
}

// expiredTarget is one queued cleanup a job took, and what came of it.
type expiredTarget struct {
	dbq.TakeExpiredCleanupsRow
	actor audit.Actor
	// decided means a job before this one decided to delete it, and never
	// recorded what came of it: it may have deleted it.
	decided bool
	// recheck is why a decided one fails the checks now: it's deleted no
	// more, only recorded if Entra no longer lists it.
	recheck     error
	liveEnd     *time.Time
	alreadyGone bool
	// err is why it wasn't deleted; again whether that may pass. unsure
	// means Lookout can't tell that it wasn't, as Entra couldn't be read,
	// which counts a recovery; unclear means removePassword failed in a way
	// that may have deleted it all the same, though a read, perhaps stale,
	// still lists it, which counts a try.
	err     error
	again   bool
	unsure  bool
	unclear bool
	// removeErr is what removePassword answered, if it failed, apart from
	// the reads; readErr is the read after it failing too, which makes it
	// unsure.
	removeErr error
	readErr   error
	// answerLost means removePassword failed, and a read showed the client
	// secret gone after: it was most likely this job that deleted it.
	answerLost bool
	// exhausted means removePassword's answer stayed unclear for its last
	// unclear try, with Entra still listing it: an ordinary failure now.
	exhausted bool
	// wasUnclear means the decision is let go after its last unclear try,
	// one of whose answers was a 400: it may have been deleted.
	wasUnclear bool
	// stopped means a check or a refusal ends a decision an earlier try
	// may already have carried out: it may have been deleted.
	stopped bool
	// last means Lookout gives up telling what came of it, and audits that
	// it may have been deleted; badRequestSaid is what Graph said, if
	// removePassword answered 400 (settle).
	last           bool
	badRequestSaid *string
}

// errLeftAlone wraps why the job left a client secret it was asked to
// delete, which won't change by trying again: the whole message, and why
// alone, as a clause, for one an earlier try may have deleted (stopReason).
type errLeftAlone struct{ message, why string }

func (e *errLeftAlone) Error() string { return e.message }

func leftAlone(message, why string) error { return &errLeftAlone{message: message, why: why} }

// Why the job stops, for describeExpired and stopReason.
const (
	whyForbidden  = "The person who asked is no longer a Team owner of the Team that claims it, or an Organization admin"
	whyNotClaimed = "No Team claims the app registration any more"
	whyRefused    = "Microsoft Graph refused to delete the client secret"
	// whyUnexpected is a failure no case covers, before any removePassword:
	// TestEveryCheckSaysWhy keeps the checks' own errors from it.
	whyUnexpected = "The cleanup hit an error Lookout didn't expect, before it asked Microsoft Graph to delete the client secret"
)

// What Clean up expired says of an app registration that's a connection's,
// or deleted in Entra, when it's asked for and when the job checks again.
const (
	ExpiredConnectionAppMessage  = "This is the app registration of an Entra connection, the Mail connection or a Key Vault connection. Lookout cleans up its client secrets itself."
	ExpiredDeletedInEntraMessage = "This app registration was deleted in Entra, so Lookout can't delete its client secrets. If it's restored in Entra, clean them up then."
)

// checkFailure is what the row says, and why, as a clause for stopReason,
// when one of the job's checks fails with err: every error checkExpired,
// lockManageable and Rotatable return, and none that Graph does.
func checkFailure(err error) (message, why string, ok bool) {
	var left *errLeftAlone
	var wm *WriteModeError
	switch {
	case errors.As(err, &left):
		return left.message, left.why, true
	case errors.Is(err, tenancy.ErrForbidden):
		return whyForbidden + ", so Lookout left it. Ask one of them.", whyForbidden, true
	case errors.Is(err, ErrNotClaimed):
		return whyNotClaimed + ", so Lookout left it. Lookout cleans up expired client secrets once a Team has claimed the app registration.", whyNotClaimed, true
	case errors.As(err, &wm):
		return ExpiredWriteModeAdvice(wm.Mode), "The Entra connection's write mode no longer lets Lookout delete client secrets in this app registration", true
	case errors.Is(err, ErrConnectionApp):
		return ExpiredConnectionAppMessage, "It's now the app registration of an Entra connection, the Mail connection or a Key Vault connection", true
	case errors.Is(err, ErrDeletedInEntra):
		return ExpiredDeletedInEntraMessage, "Lookout's last sync found the app registration deleted in Entra", true
	case errors.Is(err, tenancy.ErrNotFound):
		return "The app registration is no longer in Lookout, so Lookout left it.", "The app registration is no longer in Lookout", true
	}
	return "", "", false
}

// ExpiredRefusal is what a row of a bulk Clean up expired says, and true,
// when asking for its cleanup as the person, now, fails with one of the
// checks' errors (RequestExpiredForBulk): the person may no longer, no Team
// claims it, Lookout may not write to it, it's a connection's, or it's gone.
// It says false for any other error.
func ExpiredRefusal(err error) (string, bool) {
	message, _, ok := checkFailure(err)
	return message, ok
}

// ExpiredMaxRecoveries is how many jobs may find they can't tell whether a
// client secret was deleted before the last of them gives up, and audits
// that it may have been.
const ExpiredMaxRecoveries = 5

// CleanUpExpired does the queued cleanups of one app registration's
// Expired client secrets, as the people who asked (§10.4):
//
//  1. Under the Organization's lock and the app registration's, it takes
//     those no other job holds, and checks again for each person that the
//     Team that claimed it when they asked still does, that they're a Team
//     owner of it or an Organization admin, and that Lookout may write to
//     it; and that each client secret is still unmanaged, not orphaned, not
//     exempt and not an unresolved attempt's. It records its decision to
//     delete each that passes, before it calls Graph.
//  2. It reads the app registration live from Entra, since the mirror may
//     be minutes old, and deletes, through Graph's removePassword, only
//     those Entra says expired at least ExpiredCleanupMargin ago and
//     before the person asked. One that Entra no longer lists counts as
//     deleted. Graph's client already retries a throttled write.
//  3. It records, in one transaction, each one deleted: dropped from the
//     mirror at once, with its Note, and one audit entry for each, with
//     the person as actor; and a digest-only event, so the next digests
//     count it and nobody is emailed (D22). Each one that surely wasn't
//     records why, and is queued again only if that may pass.
//
// A decision an earlier job recorded and never settled, it treats as its
// own, checking it again: one that passes is deleted as now; one that
// doesn't is only recorded, if Entra no longer lists it, as the earlier
// job's deletion, and otherwise fails, and Graph isn't called. While
// Lookout can't tell whether one was deleted, because it can't read Entra
// or removePassword's answer is unclear, its decision stays, for a later
// job, until ExpiredMaxRecoveries jobs couldn't read Entra, or
// ExpiredCleanupTries answers were unclear.
//
// Partly done is fine: those deleted stay deleted, and asking again takes
// the rest.
func (r *Rotator) CleanUpExpired(ctx context.Context, appRegistrationID uuid.UUID) (ExpiredCleanupResult, error) {
	lease := uuid.New()
	var app dbq.GetExpiredCleanupAppRow
	var targets []*expiredTarget
	err := inTx(ctx, r.pool, r.q, func(_ pgx.Tx, q *dbq.Queries) error {
		targets = nil
		// Its Organization, to lock first, as every change that checks a
		// person's role does, and every change that would stop a client
		// secret qualifying (package expiredcleanup); then the app
		// registration and its claim again, under the lock.
		first, err := q.GetExpiredCleanupApp(ctx, appRegistrationID)
		if errors.Is(err, pgx.ErrNoRows) {
			// Dropped, with its client secrets and what was queued for them.
			return nil
		} else if err != nil {
			return fmt.Errorf("read the app registration: %w", err)
		}
		if _, err := q.LockOrganization(ctx, first.OrganizationID); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return fmt.Errorf("lock the Organization: %w", err)
		}
		if app, err = q.GetExpiredCleanupApp(ctx, appRegistrationID); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return fmt.Errorf("read the app registration: %w", err)
		}
		// Never one a stopped bulk action asked for: under the
		// Organization's lock, which Stop holds as it stops, what a bulk
		// action no longer running asked for and nothing holds or has decided
		// ends here, and its row is told.
		if err := endStoppedBulkCleanups(ctx, q, appRegistrationID); err != nil {
			return err
		}
		taken, err := q.TakeExpiredCleanups(ctx, dbq.TakeExpiredCleanupsParams{
			AppRegistrationID: appRegistrationID, Lease: &lease, LeaseSecs: int32(expiredCleanupLease / time.Second),
		})
		if err != nil {
			return fmt.Errorf("take the queued cleanups: %w", err)
		}
		if len(taken) == 0 {
			return nil
		}
		keys := make([]uuid.UUID, len(taken))
		for i, t := range taken {
			target := &expiredTarget{TakeExpiredCleanupsRow: t, decided: t.DeletingAt != nil && t.DeletingRole != nil}
			if target.decided {
				// As the earlier job decided, should Entra no longer list it.
				target.actor = audit.System()
				if t.RequestedBy != nil {
					target.actor = audit.Account(*t.RequestedBy, audit.Role(*t.DeletingRole))
				}
			}
			targets = append(targets, target)
			keys[i] = t.KeyID
		}
		// Each person who asked, as they are now, and each client secret,
		// by the mirror: the same checks for a decision an earlier job left.
		candidates, err := q.ListExpiredCleanupCandidates(ctx, dbq.ListExpiredCleanupCandidatesParams{AppRegistrationID: appRegistrationID, KeyIds: keys})
		if err != nil {
			return fmt.Errorf("read the client secrets: %w", err)
		}
		access := map[uuid.UUID]error{}
		actors := map[uuid.UUID]audit.Actor{}
		for _, t := range targets {
			actor, err := checkExpired(ctx, q, app, t, candidates, access, actors)
			switch {
			case err != nil && t.decided:
				t.recheck = err
			case err != nil:
				t.err = err
			default:
				t.actor = actor
			}
		}
		// The decision, under this lock, before any call to Graph: from
		// here until it's recorded, no change may undo what was checked
		// (package expiredcleanup), and while Lookout can't tell what came
		// of it, it stays for the next job.
		for _, t := range targets {
			if t.err != nil || t.recheck != nil {
				continue
			}
			if err := q.DecideExpiredDeletion(ctx, dbq.DecideExpiredDeletionParams{
				AppRegistrationID: appRegistrationID, KeyID: t.KeyID, Lease: &lease, Role: new(string(t.actor.Role)),
			}); err != nil {
				return fmt.Errorf("record the decision to delete: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return ExpiredCleanupResult{}, err
	}
	if len(targets) == 0 {
		return ExpiredCleanupResult{}, nil
	}
	log := r.log.With("organization_id", app.OrganizationID, "app_registration_id", app.ID)

	// The leases are ours. Everything from here records the outcome, which
	// ends them.
	ctx, cancel := context.WithTimeout(ctx, ExpiredCleanupTimeout)
	defer cancel()
	var cause error
	if slices.ContainsFunc(targets, func(t *expiredTarget) bool { return t.err == nil }) {
		cause = r.deleteExpired(ctx, app, targets)
	}
	for _, t := range targets {
		if t.err == nil && cause != nil {
			// Entra couldn't be read: Lookout can't tell whether an earlier
			// job deleted one it had decided to, though this job didn't.
			t.err, t.unsure = cause, t.decided
		}
		if t.err != nil && !t.unsure && !t.unclear && !errors.As(t.err, new(*errLeftAlone)) {
			t.again = mayPass(t.err) && int(t.Tries)+1 < ExpiredCleanupTries
		}
	}
	return r.recordExpiredCleanup(ctx, log, app, lease, targets)
}

// checkExpired checks t, under the Organization's lock, as the job takes
// it: that the Team that claimed the app registration when it was asked
// for still does, that the person who asked may still have it deleted, by
// access and actors, the checks so far by person, and that the mirror's
// client secret, among candidates, is still one Clean up expired may touch.
// It returns the actor to delete it as.
func checkExpired(ctx context.Context, q *dbq.Queries, app dbq.GetExpiredCleanupAppRow, t *expiredTarget,
	candidates []dbq.ListExpiredCleanupCandidatesRow, access map[uuid.UUID]error, actors map[uuid.UUID]audit.Actor,
) (audit.Actor, error) {
	switch {
	case t.RequestedBy == nil:
		return audit.Actor{}, leftAlone("The Account that asked for it to be cleaned up no longer exists, so Lookout left it. Ask again.",
			"The Account that asked for it to be cleaned up no longer exists")
	case app.TeamID == nil:
		return audit.Actor{}, ErrNotClaimed
	case t.TeamID == nil || *t.TeamID != *app.TeamID:
		return audit.Actor{}, leftAlone("The app registration is now claimed by another Team, so Lookout left it. A Team owner of that Team, or an Organization admin, can ask again.",
			"The app registration is now claimed by another Team")
	}
	who := *t.RequestedBy
	if _, done := access[who]; !done {
		a, _, err := lockManageable(ctx, q, tenancy.Membership{AccountID: who, OrgID: app.OrganizationID}, app.ID, *app.TeamID)
		if err == nil {
			actors[who] = a.ManagerActor()
		}
		access[who] = err
	}
	if err := access[who]; err != nil {
		return audit.Actor{}, err
	}
	i := slices.IndexFunc(candidates, func(c dbq.ListExpiredCleanupCandidatesRow) bool { return c.KeyID == t.KeyID })
	if i < 0 {
		// The mirror no longer has it: a sync found it gone, or never
		// mirrored it again. Not one to delete on its word.
		return audit.Actor{}, leftAlone(SkipGone.Message(), SkipGone.because())
	}
	// Only what may have changed since it was asked for: its expiry is
	// Entra's to say, as the job reads it.
	if why := unmanagedSkip(candidates[i]); why != "" {
		return audit.Actor{}, leftAlone(why.Rechecked(), why.because())
	}
	return actors[who], nil
}

// deleteExpired reads the app registration live from Entra and deletes
// each target still to do that Entra says expired long enough ago, and
// before it was asked for, setting what came of each. A decided one that
// failed its checks again isn't deleted: it's only found gone, or failed.
// It returns an error that stops them all, before any is deleted: the
// connection's client secret can't be opened, or the read failed.
func (r *Rotator) deleteExpired(ctx context.Context, app dbq.GetExpiredCleanupAppRow, targets []*expiredTarget) error {
	creds, err := entra.OpenCredentials(r.q, r.keys, app.EntraTenantID, app.ClientID, app.ClientSecretKeyVersion, app.ClientSecretCiphertext)
	if err != nil {
		return fmt.Errorf("%w: %w", errMasterKey, err)
	}
	tg := r.graph.Tenant(creds)
	live, err := tg.Application(ctx, app.ObjectID)
	if errors.Is(err, azure.ErrNotFound) {
		// Graph says the app registration itself is gone, with its client
		// secrets: one an earlier job decided to delete is gone, as far as
		// anyone can tell, and one this job just decided is left.
		for _, t := range targets {
			switch {
			case t.err != nil:
			case t.decided:
				t.alreadyGone = true
			default:
				t.err = leftAlone("Microsoft Graph says the app registration is gone from Entra, so Lookout couldn't delete its client secrets. If it's restored in Entra, clean them up then.",
					"Microsoft Graph says the app registration is gone from Entra")
			}
		}
		return nil
	}
	if err != nil {
		return &readError{err: err}
	}
	now := r.Now()
	for _, t := range targets {
		if t.err != nil {
			continue
		}
		i := slices.IndexFunc(live.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == t.KeyID })
		if i < 0 {
			// Deleted by an earlier job, or a try whose answer was lost, or
			// outside Lookout.
			t.alreadyGone = true
			continue
		}
		if t.recheck != nil {
			// Still there, and no longer one to delete: the earlier job's
			// decision ends here, and Graph isn't called.
			t.err = t.recheck
			continue
		}
		t.liveEnd = live.ClientSecrets[i].End
		// By Entra's date: expired long enough ago, and before they asked,
		// which is what they agreed to.
		switch expirySkip(t.liveEnd, now) {
		case SkipNoExpiry:
			t.err = leftAlone("Entra says it never expires, so Lookout left it.", "Entra says it never expires")
			continue
		case SkipNotExpired:
			t.err = leftAlone("Entra says it hasn't expired, so it may still be in use, and Lookout left it.", "Entra says it hasn't expired")
			continue
		case SkipExpiredRecently:
			t.err = leftAlone("Entra says it expired less than 5 minutes ago, so Lookout left it. Try again in a few minutes.",
				"Entra says it expired less than 5 minutes ago")
			continue
		}
		if t.liveEnd.After(t.RequestedAt) {
			t.err = leftAlone("Entra says it hadn't expired yet when you asked, so Lookout left it. Ask again if it should go.",
				"Entra says it hadn't expired yet when it was asked for")
			continue
		}
		var out removeOutcome
		out, t.err = removeExpired(ctx, tg, app.ObjectID, t.KeyID)
		t.alreadyGone, t.answerLost, t.unsure, t.unclear = out.gone, out.answerLost, out.unsure, out.unclear
		t.removeErr, t.readErr = t.err, out.readErr
	}
	return nil
}

// readError is the read of the app registration, before any delete,
// failing: Lookout didn't call removePassword.
type readError struct{ err error }

func (e *readError) Error() string { return "read the app registration: " + e.err.Error() }

func (e *readError) Unwrap() error { return e.err }

// removeOutcome is what a removePassword that answered with an error came
// to, by the read after it.
type removeOutcome struct {
	// gone: the read shows the client secret gone, with its app
	// registration, or by another's hand or an earlier try's, as Graph
	// refused this call, or answered 400, not knowing the key ID.
	gone bool
	// answerLost: the read shows it gone, and Graph didn't refuse this
	// call, which most likely deleted it.
	answerLost bool
	// unsure: the read failed too, with readErr.
	unsure  bool
	readErr error
	// unclear: the read still lists it, but Graph didn't refuse this call,
	// which may have deleted it all the same, the read being stale.
	unclear bool
}

// removeExpired deletes one client secret from the app registration. If
// Graph answers with an error, it reads the app registration to see what
// came of it (removeOutcome). The error stands unless the client secret is
// gone.
func removeExpired(ctx context.Context, tg azure.TenantGraph, objectID, keyID uuid.UUID) (removeOutcome, error) {
	err := tg.RemovePassword(ctx, objectID, keyID)
	if err == nil {
		return removeOutcome{}, nil
	}
	app, readErr := tg.Application(ctx, objectID)
	switch {
	case errors.Is(readErr, azure.ErrNotFound):
		// The app registration itself, with its client secrets.
		return removeOutcome{gone: true}, nil
	case readErr != nil:
		return removeOutcome{unsure: true, readErr: readErr}, err
	case !slices.ContainsFunc(app.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == keyID }):
		if refused(err) || badRequest(err) {
			return removeOutcome{gone: true}, nil
		}
		return removeOutcome{answerLost: true}, nil
	}
	return removeOutcome{unclear: !refused(err)}, err
}

// refused reports whether Graph refused a removePassword outright, so it
// surely didn't delete the client secret: the connection may not, or Graph
// refused the request itself with a 4xx. Not a 400: we assume, without
// Microsoft documenting it, that Graph answers 400 for a key ID it doesn't
// know, as it would to a try whose earlier answer was lost. Nor a 409 that
// the Graph client's retries didn't clear, throttling, a timeout, a
// server's error, or no answer at all. A 404 doesn't come here from the
// Graph client, which answers it as done, the app registration being
// gone, so the client secret is recorded as deleted.
func refused(err error) bool {
	var ce *azure.ConnectionError
	if errors.As(err, &ce) && ce.Problem == azure.ProblemConsentMissing {
		return true
	}
	g := azure.GraphErrorOf(err)
	if g == nil || g.Status < 400 || g.Status >= 500 {
		return false
	}
	switch g.Status {
	case 400, 404, 408, 409, 429:
		return false
	}
	return true
}

// mayPass reports whether a failure to delete a client secret may pass on
// its own, so it's worth trying again: not a refusal of the connection's
// rights, nor anything Lookout itself can't do.
func mayPass(err error) bool {
	var ce *azure.ConnectionError
	switch {
	case errors.Is(err, errMasterKey), errors.Is(err, tenancy.ErrForbidden), errors.Is(err, ErrNotClaimed),
		errors.Is(err, ErrConnectionApp), errors.Is(err, ErrDeletedInEntra), errors.As(err, new(*WriteModeError)):
		return false
	case errors.As(err, &ce) && ce.Problem == azure.ProblemConsentMissing:
		return false
	}
	// Graph refusing the request itself, rather than throttling it or
	// timing out, refuses it again.
	if g := azure.GraphErrorOf(err); g != nil && g.Status >= 400 && g.Status < 500 && g.Status != 408 && g.Status != 429 {
		return false
	}
	return true
}

// recordExpiredCleanup records what a cleanup of Expired client secrets did
// and lets go of what it took: each one deleted is dropped from the mirror,
// audited with the person who asked as actor, and recorded for the next
// digests; each one that surely wasn't records why; and each one Lookout
// can't tell about keeps its decision for the next job, unless this was the
// last recovery, when it's audited as one that may have been deleted.
func (r *Rotator) recordExpiredCleanup(ctx context.Context, log *slog.Logger, app dbq.GetExpiredCleanupAppRow, lease uuid.UUID, targets []*expiredTarget) (ExpiredCleanupResult, error) {
	// Record it even if the job's context ends now: Entra has changed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), expiredRecordTimeout)
	defer cancel()
	var res ExpiredCleanupResult
	var failure error
	var gaveUp []uuid.UUID
	// What each comes to, settled once: recording may be tried again, and
	// must record the same.
	for _, t := range targets {
		t.settle()
	}
	err := retryRecord(ctx, func() error {
		return inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
			res, failure, gaveUp = ExpiredCleanupResult{}, nil, nil
			for _, t := range targets {
				last, badRequestSaid := t.last, t.badRequestSaid
				switch {
				case (t.unsure || t.unclear) && !last:
					res.Kept++
					failure = errors.Join(failure, t.err)
					message := cantTell(t, r.keys.Source(), "Lookout will look again in a few minutes and finish the cleanup if it can.")
					n, err := q.KeepExpiredDecision(ctx, dbq.KeepExpiredDecisionParams{
						AppRegistrationID: app.ID, KeyID: t.KeyID, Lease: &lease, CleanupError: &message, Recovery: t.unsure,
						BadRequestSaid: badRequestSaid,
					})
					if err := held(n, err, "keep the decision to delete"); err != nil {
						return err
					}
					continue
				case t.unsure:
					// The last recovery, or the last unclear try after a
					// 400: say what Lookout knows, and let go.
					res.Unconfirmed++
					failure = errors.Join(failure, t.err)
					gaveUp = append(gaveUp, t.KeyID)
					n, err := q.ForgetExpiredCleanup(ctx, dbq.ForgetExpiredCleanupParams{AppRegistrationID: app.ID, KeyID: t.KeyID, Lease: &lease})
					if err := held(n, err, "forget the cleanup"); err != nil {
						return err
					}
					d := expiredDetails(app, t)
					d["error"] = cantTell(t, r.keys.Source(), "")
					if err := r.auditExpired(ctx, q, app, t, audit.ExpiredCleanupUnconfirmed, d); err != nil {
						return err
					}
					if err := recordBulkOutcome(ctx, q, app.ID, t.BulkActionID, t.KeyID,
						BulkKeyOutcome{State: BulkKeyUnconfirmed, Message: d["error"].(string)}); err != nil {
						return err
					}
					continue
				case t.err != nil:
					res.Failed++
					failure = errors.Join(failure, t.err)
					message := describeExpired(t, r.keys.Source())
					n, err := q.FailExpiredCleanup(ctx, dbq.FailExpiredCleanupParams{
						AppRegistrationID: app.ID, KeyID: t.KeyID, Lease: &lease, CleanupError: &message, Again: t.again,
					})
					if err := held(n, err, "record the failed cleanup"); err != nil {
						return err
					}
					res.Again = res.Again || t.again
					if !t.again {
						if err := recordBulkOutcome(ctx, q, app.ID, t.BulkActionID, t.KeyID,
							BulkKeyOutcome{State: BulkKeyFailed, Message: message}); err != nil {
							return err
						}
					}
					continue
				}
				// Anything Lookout writes to Entra goes into the mirror at once,
				// and its Note and its exemption go with it.
				if err := q.DeleteMirroredClientSecret(ctx, dbq.DeleteMirroredClientSecretParams{AppRegistrationID: app.ID, KeyID: t.KeyID}); err != nil {
					return fmt.Errorf("drop the deleted client secret from the mirror: %w", err)
				}
				n, err := q.ForgetExpiredCleanup(ctx, dbq.ForgetExpiredCleanupParams{AppRegistrationID: app.ID, KeyID: t.KeyID, Lease: &lease})
				if err := held(n, err, "forget the done cleanup"); err != nil {
					return err
				}
				res.Deleted++
				d := expiredDetails(app, t)
				d["alreadyGone"] = t.alreadyGone
				if t.answerLost {
					d["answerLost"] = true
				}
				if t.decided {
					// A decision an earlier job left, settled now.
					d["recovered"] = true
				}
				if err := r.auditExpired(ctx, q, app, t, audit.ExpiredCleanedUp, d); err != nil {
					return err
				}
				if err := recordBulkOutcome(ctx, q, app.ID, t.BulkActionID, t.KeyID, BulkKeyOutcome{State: BulkKeyDeleted}); err != nil {
					return err
				}
				data := notify.UnmanagedClientSecretData{
					OrganizationName: app.OrganizationName, AppRegistrationName: app.DisplayName, TeamName: deref(app.TeamName),
					KeyID: t.KeyID.String(), DisplayName: deref(t.DisplayName), Hint: deref(t.Hint),
					AppRegistrationURL: r.appURL(app.OrganizationSlug, app.ID),
				}
				if end := cmpEnd(t.liveEnd, t.EndAt); end != nil {
					data.ExpiresAt = *end
				}
				if _, err := r.recorder.Record(ctx, tx, app.OrganizationID, notify.Event{
					Kind: notify.KindExpiredCleanedUp, AppRegistrationID: &app.ID, KeyIDs: []uuid.UUID{t.KeyID},
					Data: data, DigestOnly: true,
				}); err != nil {
					return err
				}
			}
			if !res.Again && res.Kept == 0 {
				waiting, err := q.HasWaitingExpiredCleanups(ctx, app.ID)
				if err != nil {
					return fmt.Errorf("look for more queued cleanups: %w", err)
				}
				res.Waiting = waiting
			}
			return nil
		})
	})
	if err != nil {
		// Each decision to delete stays, so the next job records it.
		return res, &recordError{err: err}
	}
	if res.Deleted > 0 {
		log.InfoContext(ctx, "cleaned up expired client secrets", "deleted", res.Deleted)
	}
	if res.Failed > 0 {
		log.WarnContext(ctx, "couldn't clean up expired client secrets", "failed", res.Failed, "again", res.Again, "error", failure)
	}
	if res.Kept > 0 {
		log.WarnContext(ctx, "couldn't tell whether expired client secrets were deleted: a later job looks again",
			"kept", res.Kept, "error", failure)
	}
	if len(gaveUp) > 0 {
		log.ErrorContext(ctx, "gave up telling whether expired client secrets were deleted, and audited that they may have been",
			"key_ids", gaveUp, "recoveries", ExpiredMaxRecoveries, "error", failure)
	}
	if res.Again {
		return res, &CleanupError{Failed: res.Failed, Err: failure}
	}
	return res, nil
}

// settle works out what t comes to, from what this job found and what
// earlier jobs counted: whether this is the last recovery or unclear try,
// or a decision an earlier try may have carried out that a check or Graph
// ends now, and what Graph said to a 400 from removePassword.
func (t *expiredTarget) settle() {
	// The decision stays, for a later job, while Lookout can't tell what
	// came of it, until its last recovery or try.
	t.last = t.unsure && int(t.Recoveries)+1 >= ExpiredMaxRecoveries
	// A 400 from removePassword, whatever the read after it showed; never
	// a read's.
	if badRequest(t.removeErr) {
		said := azure.GraphErrorOf(t.removeErr).Said()
		t.badRequestSaid = &said
	}
	if t.unclear && int(t.UnclearTries)+1 >= ExpiredCleanupTries {
		if t.BadRequestSaid != nil || t.badRequestSaid != nil {
			// A 400 may have been Graph not knowing the key ID, as after an
			// earlier try deleted it, and Entra listing it a stale read: it
			// may have been deleted.
			t.unclear, t.unsure, t.wasUnclear, t.last = false, true, true, true
		} else {
			// Graph kept answering otherwise, and Entra still lists it: an
			// ordinary failure, with what Graph said, not tried again.
			t.unclear, t.exhausted, t.again = false, true, false
		}
	}
	if t.err != nil && !t.unsure && !t.unclear && !t.exhausted && t.mayHaveDeleted() {
		// A check that fails now, or Graph refusing now, ends a decision an
		// earlier try may have carried out, whose answer it never
		// confirmed: Lookout can't say it left it.
		t.unsure, t.stopped, t.last = true, true, true
	}
}

// held fails unless a query on a cleanup this job holds touched its row,
// as one whose lease ran out, and that another job took, isn't this job's
// to record: the transaction rolls back, and the decisions stay.
func held(rows int64, err error, what string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if rows == 0 {
		return fmt.Errorf("%s: the job no longer holds it: its lease ran out", what)
	}
	return nil
}

// cantTell says why Lookout can't tell whether t was deleted, for its row
// and audit entry: what failed, never that it wasn't deleted, then what
// Graph said, if it answered. Giving up, with then "", it quotes an
// earlier 400 too.
func cantTell(t *expiredTarget, keySource, then string) string {
	if t.stopped {
		return endWithSaid(stopReason(t)+", so Lookout stopped. It may already have deleted it.", t.graphSaid(true), maxErrorLength)
	}
	var cause string
	switch {
	case t.readErr != nil:
		cause = "Microsoft Graph didn't confirm that it deleted it, and then " + readFailure(t.readErr).after
	case t.unclear || t.wasUnclear:
		cause = "Microsoft Graph didn't confirm that it deleted it, and Entra may not show it yet"
	case errors.Is(t.err, errMasterKey):
		cause = "Lookout couldn't open the Entra connection's client secret with its master key, to read the app registration. Check that " +
			keySource + " lists every key version in use"
	default:
		cause = readFailure(t.err).what
	}
	message := "Lookout couldn't tell whether this was deleted: " + cause + "."
	if then != "" {
		message += " " + then
	}
	return endWithSaid(message, t.graphSaid(then == ""), maxErrorLength)
}

// mayHaveDeleted reports whether an earlier job may have deleted t: it
// decided to, and never recorded what came of it. A job records its
// decision before it calls removePassword, so any decision it left may have
// been carried out, whatever followed.
func (t *expiredTarget) mayHaveDeleted() bool {
	return t.decided
}

// stopReason is why a check or Graph ended t's decision, as a clause:
// describeExpired's reason, without saying Lookout left it. It names
// Microsoft Graph only when removePassword answered.
func stopReason(t *expiredTarget) string {
	if _, why, ok := checkFailure(t.err); ok {
		return why
	}
	var ce *azure.ConnectionError
	switch {
	case t.removeErr == nil:
		return whyUnexpected
	case errors.As(t.err, &ce) && ce.Problem == azure.ProblemConsentMissing:
		return whyRefused + ": the Entra connection may not write to this app registration"
	case azure.GraphErrorOf(t.err) != nil && refused(t.err):
		return whyRefused
	}
	return "Microsoft Graph didn't delete the client secret"
}

// graphSaid is what Graph said to each call that failed, in order: an
// earlier removePassword's 400, if withEarlier and this one's wasn't one,
// this removePassword, and the read after it, or else the read before
// any. Where it quotes the earlier 400, or the read after a
// removePassword, or more than one call, each names its call, so no quote
// seems to answer a call that never reached Graph.
func (t *expiredTarget) graphSaid(withEarlier bool) []string {
	type said struct{ label, text string }
	var all []said
	earlier := withEarlier && t.BadRequestSaid != nil && !badRequest(t.removeErr)
	if earlier {
		all = append(all, said{"Earlier, when Lookout tried to delete it, ", *t.BadRequestSaid})
	}
	if t.removeErr != nil {
		label := "When Lookout tried to delete it, "
		if len(all) > 0 {
			label = "The last time Lookout tried to delete it, "
		}
		if g := azure.GraphErrorOf(t.removeErr); g != nil {
			all = append(all, said{label, g.Said()})
		}
		if g := azure.GraphErrorOf(t.readErr); g != nil {
			all = append(all, said{"When Lookout then read the app registration, ", g.Said()})
		}
	} else if g := azure.GraphErrorOf(t.err); g != nil {
		all = append(all, said{"When Lookout read the app registration, ", g.Said()})
	}
	labelled := earlier || len(all) > 1 || t.readErr != nil
	out := make([]string, len(all))
	for i, s := range all {
		out[i] = s.text
		if labelled {
			out[i] = s.label + s.text
		}
	}
	return out
}

// endWithSaid is azure.EndWithSaid for what Graph said to several calls,
// each a sentence of its own: Lookout's words are cut, if they must be,
// never Graph's.
func endWithSaid(message string, said []string, limit int) string {
	if len(said) == 0 {
		return cutRunes(message, limit)
	}
	for i, s := range said[:len(said)-1] {
		if !strings.HasSuffix(s, ".") {
			said[i] = s + "."
		}
	}
	graph := strings.Join(said, " ")
	room := limit - utf8.RuneCountInString(graph) - 1
	if room <= 0 {
		return cutRunes(graph, limit)
	}
	return strings.TrimSpace(cutRunes(message, room)) + " " + graph
}

// cutRunes is s, cut to limit characters.
func cutRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) > limit {
		return string([]rune(s)[:limit])
	}
	return s
}

// recordError means recording what a cleanup did failed, every try: the
// decisions to delete stay, under the job's lease, for the next job.
type recordError struct{ err error }

func (e *recordError) Error() string {
	return "record the cleanup of expired client secrets: " + e.err.Error()
}

func (e *recordError) Unwrap() error { return e.err }

// expiredDetails are an audit entry's details of a cleanup of t.
func expiredDetails(app dbq.GetExpiredCleanupAppRow, t *expiredTarget) map[string]any {
	d := map[string]any{
		"appRegistrationId": app.ID.String(), "appRegistration": app.DisplayName,
		"keyId": t.KeyID.String(), "expiresAt": cmpEnd(t.liveEnd, t.EndAt), "expired": true,
	}
	if t.DisplayName != nil {
		d["clientSecret"] = *t.DisplayName
	}
	if t.Hint != nil {
		d["hint"] = *t.Hint
	}
	if app.TeamName != nil {
		d["team"] = *app.TeamName
	}
	if t.BulkActionID != nil {
		d["bulkActionId"] = t.BulkActionID.String()
	}
	return d
}

// auditExpired writes t's audit entry, of action, with details d, as the
// person who asked, related to the Team that claims the app registration,
// or else to the one that claimed it when they asked.
func (r *Rotator) auditExpired(ctx context.Context, q *dbq.Queries, app dbq.GetExpiredCleanupAppRow, t *expiredTarget, action audit.Action, d map[string]any) error {
	team := app.TeamID
	if team == nil {
		team = t.TeamID
	}
	return audit.Record(ctx, q, audit.Entry{
		Organization: &app.OrganizationID, Actor: t.actor, Action: action,
		TargetType: audit.TargetAppRegistration, TargetID: app.ID.String(), Details: d,
		Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, team),
	})
}

// Recording what a cleanup did is tried recordTries times, recordWait
// apart and then twice as long each time, before the job gives up and
// leaves each decision to delete for the next job to record.
const (
	recordTries = 3
	recordWait  = 250 * time.Millisecond
)

// retryRecord runs record until it succeeds, recordTries times at most,
// waiting between, unless ctx ends.
func retryRecord(ctx context.Context, record func() error) error {
	wait := recordWait
	var err error
	for try := range recordTries {
		if err = record(); err == nil {
			return nil
		}
		if try == recordTries-1 {
			break
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(wait):
		}
		wait *= 2
	}
	return err
}

// cmpEnd is Entra's expiry if the live read had one, otherwise the mirror's.
func cmpEnd(live, mirror *time.Time) *time.Time {
	if live != nil {
		return live
	}
	return mirror
}

// appURL is an app registration's page, or "" if the worker doesn't know
// LOOKOUT_PUBLIC_BASE_URL.
func (r *Rotator) appURL(orgSlug string, id uuid.UUID) string {
	if r.baseURL == "" {
		return ""
	}
	return r.baseURL + "/o/" + orgSlug + "/app-registrations/" + id.String()
}

// describeExpired says, for the client secret's row, why Lookout didn't
// delete an Expired client secret, and what to do, ending with what Graph
// said, if it answered (#373). It says Lookout will try again only when it
// will, and then neither that Lookout left it nor advice to try again. It
// never holds a value.
func describeExpired(t *expiredTarget, keySource string) string {
	err := t.err
	var ce *azure.ConnectionError
	var read *readError
	graph := azure.GraphErrorOf(err)
	var message string
	checked, _, isCheck := checkFailure(err)
	switch {
	case isCheck:
		message = checked
	case errors.Is(err, errMasterKey):
		message = "Lookout can't open the Entra connection's client secret with its master key, so it left it. Check that " + keySource + " lists every key version in use."
	case errors.As(err, &read) && t.again:
		message = readFailure(err).what + "."
	case errors.As(err, &read):
		f := readFailure(err)
		message = f.what + ", so Lookout left it. " + f.next
	case t.exhausted:
		message = fmt.Sprintf("Lookout tried %d times to delete the client secret, and Entra still lists it. Ask again, or delete it in Entra.", ExpiredCleanupTries)
	case errors.As(err, &ce) && ce.Problem == azure.ProblemConsentMissing:
		message = "Microsoft Graph refused to delete the client secret: the Entra connection may not write to this app registration. Check the connection's write mode, and in Owned-only mode that it's one of the app registration's Entra owners."
	case graph != nil && refused(err):
		message = whyRefused + ", so Lookout left it."
	case t.removeErr == nil && graph == nil:
		message = whyUnexpected + ", so Lookout left it. Check Lookout's logs."
	default:
		message = "Microsoft Graph didn't delete the client secret."
		if !t.again && graph == nil {
			message += " If it keeps failing, check Lookout's logs."
		}
	}
	if t.again {
		message += " Lookout will try again."
	}
	return azure.EndWithSaid(strings.TrimSpace(message), graph, maxErrorLength)
}

// readFailureText says what went wrong reading the app registration:
// what, as the start of a sentence; after, as the end of one about a
// removePassword whose answer Microsoft Graph didn't confirm, so the read
// follows it without naming Microsoft Graph again; and next, what to do,
// should Lookout not try again.
type readFailureText struct{ what, after, next string }

// readFailure says what went wrong reading the app registration: Lookout
// couldn't get a token for the Entra connection, or Graph failed, was too
// busy, refused, or didn't answer. What Graph said, if it answered,
// follows the sentence it ends.
func readFailure(err error) readFailureText {
	var ce *azure.ConnectionError
	connection := errors.As(err, &ce)
	g := azure.GraphErrorOf(err)
	token := readFailureText{
		"Lookout couldn't get a token for the Entra connection, to read the app registration",
		"Lookout couldn't get a token for the Entra connection, to read the app registration", "",
	}
	switch {
	case connection && ce.TokenRequest:
		token.next = ce.Problem.Advice()
		return token
	case g != nil && g.Status >= 500:
		return readFailureText{"Microsoft Graph failed when Lookout read the app registration",
			"the read of the app registration failed", "Ask again in a few minutes."}
	case g != nil && (g.Status == 408 || g.Status == 429):
		return readFailureText{"Microsoft Graph was too busy to answer Lookout's read of the app registration",
			"was too busy to answer the read of the app registration", "Ask again in a few minutes."}
	case connection && ce.Problem == azure.ProblemConsentMissing:
		return readFailureText{"Microsoft Graph refused to let the Entra connection read the app registration",
			"refused to let the Entra connection read the app registration", ce.Problem.Advice()}
	case g != nil && g.Status >= 400:
		return readFailureText{"Microsoft Graph refused Lookout's read of the app registration",
			"refused the read of the app registration", "Ask an Organization admin to test the Entra connection, then ask again."}
	case connection && ce.Problem != azure.ProblemUnreachable && ce.Problem != azure.ProblemFailed:
		token.next = ce.Problem.Advice()
		return token
	}
	return readFailureText{"Microsoft Graph didn't answer when Lookout read the app registration",
		"the read of the app registration went unanswered", "Check that Lookout can reach Microsoft Graph, then ask again."}
}

// badRequest reports whether err is Graph answering removePassword 400,
// which we take to be Graph not knowing the key ID: an earlier try may
// have deleted it.
func badRequest(err error) bool {
	g := azure.GraphErrorOf(err)
	return g != nil && g.Status == 400
}

// ExpiredWriteModeAdvice says why an Entra tenant's write mode stops Lookout
// deleting an app registration's client secrets, and what to do: as
// WriteModeAdvice does for creating them.
func ExpiredWriteModeAdvice(mode azure.WriteMode) string {
	switch mode {
	case azure.WriteModeOwnedOnly:
		return "This Entra tenant's connection is Owned-only, and Lookout isn't one of this app registration's Entra owners, so it can't delete its client secrets. Add the Entra connection's service principal as an owner of the app registration in Entra, refresh the app registration, then ask again."
	case azure.WriteModeReadOnly:
		return "This Entra tenant's connection only has Application.Read.All, so Lookout can't delete client secrets in it. Grant Application.ReadWrite.All (Tenant-wide), or Application.ReadWrite.OwnedBy (Owned-only), with admin consent, then ask an Organization admin to test the connection."
	case azure.WriteModeInsufficient:
		return "This Entra tenant's connection lacks the Microsoft Graph permissions Lookout needs, so it can't delete client secrets in it. " + azure.ProblemConsentMissing.Advice()
	}
	return "Lookout hasn't detected this Entra tenant's write mode yet, so it can't delete client secrets in it. Ask an Organization admin to test the Entra connection, then ask again."
}

// ExpiredCleanupArgs are the arguments of the job that cleans up an app
// registration's queued Expired client secrets: only its ID.
type ExpiredCleanupArgs struct {
	AppRegistrationID uuid.UUID `json:"appRegistrationId"`
}

// Kind implements river.JobArgs.
func (ExpiredCleanupArgs) Kind() string { return "clean_up_expired_client_secrets" }

// InsertOpts implements river.JobArgsWithInsertOpts. There's at most one
// job for an app registration queued or running: it takes every client
// secret queued for it, and runs again for any queued while it ran.
func (ExpiredCleanupArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		MaxAttempts: ExpiredCleanupTries,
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

// CleanUpExpiredWorker is the River worker for ExpiredCleanupArgs.
type CleanUpExpiredWorker struct {
	river.WorkerDefaults[ExpiredCleanupArgs]
	Rotator *Rotator
}

// Timeout implements river.Worker: the calls to Entra, and a minute to
// record what they did, as CleanupWorker's.
func (w *CleanUpExpiredWorker) Timeout(*river.Job[ExpiredCleanupArgs]) time.Duration {
	return ExpiredCleanupTimeout + expiredRecordTimeout
}

// maxExpiredSnoozes is how many times in a row a job runs again, for
// client secrets queued while it ran, or to settle what it couldn't, before
// it leaves them to the cleanup scheduler.
const maxExpiredSnoozes = 10

// expiredUnsureWait is how long a job waits to read Entra again for client
// secrets it couldn't tell were deleted or not.
const expiredUnsureWait = time.Minute

// Work implements river.Worker. Client secrets that failed in a way that
// may pass return the error, so River tries again with backoff. Once
// recording what it did has failed, it comes back once its lease has run
// out, to record it; once it couldn't tell whether some were deleted, a
// minute later, to read Entra again, rather than at River's first, shorter,
// retries, which would spend them; and for any queued while it ran, which
// its own insert couldn't add, at once. Those it gave up on wait for
// nothing.
func (w *CleanUpExpiredWorker) Work(ctx context.Context, job *river.Job[ExpiredCleanupArgs]) error {
	res, err := w.Rotator.CleanUpExpired(ctx, job.Args.AppRegistrationID)
	var wait time.Duration
	switch {
	case errors.As(err, new(*recordError)):
		wait = expiredCleanupLease + 5*time.Second
	case res.Kept > 0:
		wait = expiredUnsureWait
	case err != nil:
		return err
	case res.Waiting:
		wait = time.Second
	default:
		return nil
	}
	if snoozes(job.Metadata) >= maxExpiredSnoozes {
		// The cleanup scheduler takes it from here.
		return err
	}
	return river.JobSnooze(wait)
}

// dueExpiredCleanups lists the app registrations with Expired client
// secrets queued that no job holds, for the cleanup scheduler, once it has
// dropped the failed ones of client secrets gone from the mirror.
func dueExpiredCleanups(ctx context.Context, q *dbq.Queries) ([]uuid.UUID, error) {
	if _, err := q.PurgeExpiredCleanups(ctx); err != nil {
		return nil, fmt.Errorf("drop the failed cleanups of client secrets gone from Entra: %w", err)
	}
	ids, err := q.ListAppRegistrationsWithExpiredCleanups(ctx, int32(expiredCleanupSettle/time.Second))
	if err != nil {
		return nil, fmt.Errorf("list the app registrations with expired client secrets to clean up: %w", err)
	}
	return ids, nil
}
