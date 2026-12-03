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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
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
// and what's recorded are its own.
//
// It's synchronous (bulk-actions.md §10.9): one call checks, reads Entra,
// deletes and audits, and returns what came of each client secret. A
// single Clean up is that call, while the person waits; a bulk action's
// row is the same call, in its own take.
const (
	// ExpiredCleanupMargin is how long ago a client secret must have
	// expired, by Entra's own date, for Lookout to delete it, allowing for
	// clocks: one that expired less than this ago isn't deleted.
	ExpiredCleanupMargin = 5 * time.Minute
	// ExpiredCleanupTimeout bounds one Clean up's calls to Entra, so it
	// answers within the API's write timeout, with ExpiredConfirmTimeout and
	// a few seconds to record what it did: those it had no time for fail, to
	// ask again.
	ExpiredCleanupTimeout = 15 * time.Second
	// BulkExpiredCleanupTimeout bounds a bulk action's row's calls to
	// Entra.
	BulkExpiredCleanupTimeout = 2 * time.Minute
	// ExpiredConfirmTimeout bounds the read after a removePassword that
	// failed, which looks for what came of it, even once the calls' own
	// time is up.
	ExpiredConfirmTimeout = 5 * time.Second
	// expiredRecordTimeout bounds recording what a cleanup did, which
	// happens even if the request ends: Entra has changed.
	expiredRecordTimeout = 10 * time.Second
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
	case SkipAttempted:
		return "A rotation that hasn't finished may have created it, so Lookout leaves it to that rotation. Try again once the rotation is done."
	}
	return "Lookout can't clean it up."
}

// skipOf is why c isn't an Expired client secret Lookout may delete as of
// now, by the mirror, or "" if it is: unmanaged, not orphaned, not exempt,
// not an unresolved attempt's, and expired long enough ago. Entra's own
// expiry is checked again as the cleanup reads it.
func skipOf(c dbq.ListExpiredCleanupCandidatesRow, now time.Time) ExpiredSkip {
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
	return expirySkip(c.EndAt, now)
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

// ExpiredFailed is a client secret Clean up expired tried to delete and
// couldn't, with why, for the person who asked: a sentence or two, ending
// with what Graph said, if it answered. Again means trying again may work.
type ExpiredFailed struct {
	KeyID   uuid.UUID
	Message string
	Again   bool
}

// ExpiredCleanupResult is what a Clean up expired did, by key ID, in the
// order asked: those deleted from Entra, or found gone from it, each
// audited; those left, and why; and those Lookout tried to delete and
// couldn't.
type ExpiredCleanupResult struct {
	Deleted []uuid.UUID
	Skipped []ExpiredSkipped
	Failed  []ExpiredFailed
	// Name is the display name of the one client secret asked for, if it
	// has one, for Message.
	Name string
}

// MayPass reports whether any that failed may be deleted by trying again.
func (r ExpiredCleanupResult) MayPass() bool {
	return slices.ContainsFunc(r.Failed, func(f ExpiredFailed) bool { return f.Again })
}

// Message says what the cleanup did, for the person who asked: what it
// deleted, then why the others were left, in SkippedSummary's words, and
// why any it tried failed, each once.
func (r ExpiredCleanupResult) Message() string {
	asked := len(r.Deleted) + len(r.Skipped) + len(r.Failed)
	var parts []string
	switch {
	case len(r.Deleted) == 1 && asked == 1 && r.Name != "":
		parts = append(parts, "Deleted "+r.Name+" from Entra.")
	case len(r.Deleted) == 1:
		parts = append(parts, "Deleted 1 expired client secret from Entra.")
	case len(r.Deleted) > 1:
		parts = append(parts, fmt.Sprintf("Deleted %d expired client secrets from Entra.", len(r.Deleted)))
	case asked == 1:
		parts = append(parts, "Lookout didn't delete it.")
	default:
		parts = append(parts, "Lookout deleted none of them.")
	}
	if len(r.Deleted) > 0 {
		parts = append(parts, OthersSkippedSummary(r.Skipped, len(r.Failed)))
	} else {
		parts = append(parts, SkippedSummary(r.Skipped))
	}
	return strings.Join(slices.DeleteFunc(append(parts, FailedSummary(r.Failed)...), func(s string) bool { return s == "" }), " ")
}

// FailedSummary is why each client secret that failed wasn't deleted, each
// reason once, after how many it was if more than one.
func FailedSummary(failed []ExpiredFailed) []string {
	messages := make([]string, len(failed))
	for i, f := range failed {
		messages[i] = f.Message
	}
	return Counted(messages, "weren't deleted: ")
}

// Counted is each of sentences once, in order, after "N " and many if it
// was said N times.
func Counted(sentences []string, many string) []string {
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

// NothingToCleanUpError means none of the client secrets asked for was an
// Expired client secret Lookout may delete, and Lookout deleted none and
// tried none. Skipped says why each was left.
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
		parts[i] = fmt.Sprintf("%d %s", counts[r], r.are(counts[r]))
	}
	return strings.Join(parts, " ")
}

// OthersSkippedSummary is SkippedSummary after what a cleanup deleted:
// "The other one …" if one was left and none failed, "Of the others, …" if
// more were, or some failed too, and "" if none were left.
func OthersSkippedSummary(skipped []ExpiredSkipped, failed int) string {
	switch {
	case len(skipped) == 0:
		return ""
	case len(skipped) == 1 && failed == 0:
		return "The other one " + skipped[0].Reason.are(1)
	}
	return "Of the others, " + SkippedSummary(skipped)
}

// skipOrder is the order reasons left as many client secrets are listed in.
var skipOrder = []ExpiredSkip{
	SkipExempt, SkipManaged, SkipOrphaned, SkipAttempted,
	SkipNotExpired, SkipNoExpiry, SkipExpiredRecently, SkipGone,
}

// are says, after their count, what n client secrets left for s are, and
// what to do about it, if anything, as a sentence: Message's next step,
// cut to fit.
func (s ExpiredSkip) are(n int) string {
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
	}
	return "can't be cleaned up."
}

// What Clean up expired says of an app registration that's a connection's,
// or deleted in Entra.
const (
	ExpiredConnectionAppMessage  = "This is the app registration of an Entra connection, the Mail connection or a Key Vault connection. Lookout cleans up its client secrets itself."
	ExpiredDeletedInEntraMessage = "This app registration was deleted in Entra, so Lookout can't delete its client secrets. If it's restored in Entra, clean them up then."
	// ExpiredGoneMessage is what it says when Graph answers that the app
	// registration is gone, though Lookout's last sync had it.
	ExpiredGoneMessage = "Microsoft Graph says the app registration is gone from Entra, so Lookout couldn't delete its client secrets. If it's restored in Entra, clean them up then."
)

// ExpiredRefusal is what a row of a bulk Clean up expired says, and true,
// when the cleanup is refused as the person, now, by one of its checks:
// the person may no longer, no Team claims it, Lookout may not write to
// it, it's a connection's, it's gone, or Graph says it's gone. It says false
// for any other error.
func ExpiredRefusal(err error) (string, bool) {
	var wm *WriteModeError
	switch {
	case errors.Is(err, tenancy.ErrForbidden):
		return "The person who started this bulk action is no longer a Team owner of the Team that claims it, or an Organization admin, so Lookout left it.", true
	case errors.Is(err, ErrNotClaimed):
		return "No Team claims the app registration any more, so Lookout left it. Lookout cleans up expired client secrets once a Team has claimed the app registration.", true
	case errors.As(err, &wm):
		return ExpiredWriteModeAdvice(wm.Mode), true
	case errors.Is(err, ErrConnectionApp):
		return ExpiredConnectionAppMessage, true
	case errors.Is(err, ErrDeletedInEntra):
		return ExpiredDeletedInEntraMessage, true
	case errors.Is(err, ErrGoneFromEntra):
		return ExpiredGoneMessage, true
	case errors.Is(err, tenancy.ErrNotFound):
		return "The app registration is no longer in Lookout, so Lookout left it.", true
	}
	return "", false
}

// ErrGoneFromEntra means Graph answered that the app registration is gone,
// as Clean up expired read it: it deleted nothing.
var ErrGoneFromEntra = errors.New("microsoft graph says the app registration is gone")

// ErrBulkActionStopped means a bulk action's row was about to clean up when
// the bulk action had stopped: it deleted nothing.
var ErrBulkActionStopped = errors.New("the bulk action has stopped")

// ExpiredReadError means Clean up expired couldn't read the app
// registration from Entra, before any delete, so it deleted nothing.
type ExpiredReadError struct {
	err       error
	keySource string
}

func (e *ExpiredReadError) Error() string {
	return "read the app registration from Entra: " + e.err.Error()
}

func (e *ExpiredReadError) Unwrap() error { return e.err }

// MayPass reports whether asking again may work: not when the master key
// can't open the connection's client secret, or the connection may not
// read the app registration.
func (e *ExpiredReadError) MayPass() bool {
	return !errors.Is(e.err, errMasterKey) && mayPass(e.err)
}

// Message says what went wrong, what to do, and what Graph said, if it
// answered, for the person who asked.
func (e *ExpiredReadError) Message() string { return e.message("nothing") }

// MessageAfterSome is Message after some were deleted by an earlier try,
// as a bulk action's row says it.
func (e *ExpiredReadError) MessageAfterSome() string { return e.message("nothing more") }

func (e *ExpiredReadError) message(deleted string) string {
	if errors.Is(e.err, errMasterKey) {
		return "Lookout can't open the Entra connection's client secret with its master key, so it deleted " + deleted + ". Check that " +
			e.keySource + " lists every key version in use."
	}
	f := readFailure(e.err)
	message := f.what + ", so Lookout deleted " + deleted + "."
	if f.next != "" {
		message += " " + f.next
	}
	return azure.EndWithSaid(message, azure.GraphErrorOf(e.err), maxErrorLength)
}

// expiredDeps are what a cleanup needs, whether a Service runs it, as a
// person waits, or a Rotator, for a bulk action's row.
type expiredDeps struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	keys     *secretbox.Keyring
	graph    azure.Graph
	recorder Recorder
	baseURL  string
	log      *slog.Logger
	now      func() time.Time
	// afterRecordLocks is Service.AfterExpiredRecordLocks.
	afterRecordLocks func()
}

// CleanUpExpired deletes from Entra some of an app registration's Expired
// client secrets, by key ID, now, as the person (D15-D17, §10.4): unmanaged
// ones that have expired, at least ExpiredCleanupMargin ago, and that
// aren't exempt. Any other is left, and Skipped says why. Only on a claimed
// app registration, that isn't a connection's and that its Entra tenant's
// write mode lets Lookout write to, as for rotating (Rotatable, D18, D19);
// and only Team owners of the claiming Team and Organization admins can.
// If none qualifies, it fails with a NothingToCleanUpError.
func (s *Service) CleanUpExpired(ctx context.Context, m tenancy.Membership, appRegistrationID uuid.UUID, keyIDs []uuid.UUID) (ExpiredCleanupResult, error) {
	if s.Graph == nil {
		return ExpiredCleanupResult{}, errors.New("clean up expired client secrets: the API was started without Microsoft Graph")
	}
	d := expiredDeps{pool: s.pool, q: s.q, keys: s.keys, graph: s.Graph, recorder: s.recorder, baseURL: s.PublicBaseURL, log: s.log, now: time.Now,
		afterRecordLocks: s.AfterExpiredRecordLocks}
	return d.cleanUp(ctx, m, appRegistrationID, keyIDs, nil, s.ExpiredTimeout)
}

// CleanUpExpiredForBulk is CleanUpExpired for a bulk action's row (package
// bulk): keyIDs are those its row counted as it was prepared, which the
// person confirmed, less those it has deleted already. It cleans up only
// while the bulk action runs, checked under a lock Stop waits for
// (ErrBulkActionStopped if not), and records on the row each client secret
// it deletes, in the transaction that audits it, whose entry names the
// bulk action.
func (r *Rotator) CleanUpExpiredForBulk(ctx context.Context, m tenancy.Membership, appRegistrationID, bulkActionID uuid.UUID, keyIDs []uuid.UUID) (ExpiredCleanupResult, error) {
	d := expiredDeps{pool: r.pool, q: r.q, keys: r.keys, graph: r.graph, recorder: r.recorder, baseURL: r.baseURL, log: r.log, now: r.Now}
	return d.cleanUp(ctx, m, appRegistrationID, keyIDs, &bulkActionID, BulkExpiredCleanupTimeout)
}

// expiredTarget is one client secret the cleanup checked, and what came of
// it.
type expiredTarget struct {
	dbq.ListExpiredCleanupCandidatesRow
	liveEnd *time.Time
	// deleted, with alreadyGone if Entra no longer listed it, or
	// answerLost if removePassword failed and a read then showed it gone.
	deleted, alreadyGone, answerLost bool
	skip                             ExpiredSkip
	failed                           *ExpiredFailed
}

// cleanUp does CleanUpExpired, for bulkActionID if it isn't nil, with
// timeout for its calls to Entra:
//
//  1. Under the Organization's lock, it checks the person, the claim and
//     the write mode (lockManageable), the bulk action, and each client
//     secret by the mirror (skipOf).
//  2. It reads the app registration live from Entra, since the mirror may
//     be minutes old, and deletes, through Graph's removePassword, each
//     that Entra says expired at least ExpiredCleanupMargin ago. One Entra
//     no longer lists counts as deleted, already gone.
//  3. It records, in one transaction, each one deleted: dropped from the
//     mirror at once, with its Note, one audit entry for each, with the
//     person as actor, and a digest-only event, so the next digests count
//     it and nobody is emailed (D22).
//
// The checks aren't held over Graph: a change that would stop one
// qualifying, made meanwhile, such as an exemption, may lose the race, and
// the delete goes ahead. That loses nothing, as Entra's own date says it
// has expired. A crash between a delete and step 3 loses that audit entry;
// the next Clean up of it records it, already gone, and the next sync
// drops it from the mirror.
func (d expiredDeps) cleanUp(ctx context.Context, m tenancy.Membership, appRegistrationID uuid.UUID, keyIDs []uuid.UUID,
	bulkActionID *uuid.UUID, timeout time.Duration,
) (ExpiredCleanupResult, error) {
	first, err := checkManageable(ctx, d.q, m, appRegistrationID)
	if err != nil {
		return ExpiredCleanupResult{}, err
	}
	var app dbq.GetExpiredCleanupAppRow
	var actor audit.Actor
	var targets []*expiredTarget
	var skipped []ExpiredSkipped
	err = inTx(ctx, d.pool, d.q, func(_ pgx.Tx, q *dbq.Queries) error {
		targets, skipped = nil, nil
		access, _, err := lockManageable(ctx, q, m, appRegistrationID, *first.TeamID)
		if err != nil {
			return err
		}
		actor = access.ManagerActor()
		if bulkActionID != nil {
			// After the Organization's lock, as Stop takes them in that order.
			status, err := q.LockBulkActionStatus(ctx, *bulkActionID)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != "running") {
				return ErrBulkActionStopped
			} else if err != nil {
				return fmt.Errorf("read the bulk action: %w", err)
			}
		}
		if app, err = q.GetExpiredCleanupApp(ctx, appRegistrationID); err != nil {
			return fmt.Errorf("read the app registration: %w", err)
		}
		candidates, err := q.ListExpiredCleanupCandidates(ctx, dbq.ListExpiredCleanupCandidatesParams{AppRegistrationID: appRegistrationID, KeyIds: keyIDs})
		if err != nil {
			return fmt.Errorf("read the client secrets: %w", err)
		}
		now := d.now()
		seen := map[uuid.UUID]bool{}
		for _, k := range keyIDs {
			if seen[k] {
				continue
			}
			seen[k] = true
			i := slices.IndexFunc(candidates, func(c dbq.ListExpiredCleanupCandidatesRow) bool { return c.KeyID == k })
			if i < 0 {
				skipped = append(skipped, ExpiredSkipped{KeyID: k, Reason: SkipGone})
			} else if why := skipOf(candidates[i], now); why != "" {
				skipped = append(skipped, ExpiredSkipped{KeyID: k, Reason: why})
			} else {
				targets = append(targets, &expiredTarget{ListExpiredCleanupCandidatesRow: candidates[i]})
			}
		}
		return nil
	})
	if err != nil {
		return ExpiredCleanupResult{}, err
	}
	if len(targets) == 0 {
		return ExpiredCleanupResult{}, &NothingToCleanUpError{Skipped: skipped}
	}
	log := d.log.With("organization_id", app.OrganizationID, "app_registration_id", app.ID)

	// Not cut short if the person leaves: a delete stopped halfway can't
	// say what came of it.
	gctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	if err := d.deleteExpired(gctx, app, targets); err != nil {
		return ExpiredCleanupResult{}, err
	}
	if err := d.recordExpired(ctx, app, actor, bulkActionID, targets); err != nil {
		return ExpiredCleanupResult{}, err
	}

	res := ExpiredCleanupResult{Deleted: []uuid.UUID{}, Skipped: skipped, Failed: []ExpiredFailed{}}
	if len(keyIDs) == 1 && len(targets) == 1 && targets[0].DisplayName != nil {
		res.Name = *targets[0].DisplayName
	}
	for _, t := range targets {
		switch {
		case t.deleted:
			res.Deleted = append(res.Deleted, t.KeyID)
		case t.failed != nil:
			res.Failed = append(res.Failed, *t.failed)
		default:
			res.Skipped = append(res.Skipped, ExpiredSkipped{KeyID: t.KeyID, Reason: t.skip})
		}
	}
	log.InfoContext(ctx, "cleaned up expired client secrets", "deleted", len(res.Deleted), "skipped", len(res.Skipped), "failed", len(res.Failed))
	if len(res.Deleted) == 0 && len(res.Failed) == 0 {
		return ExpiredCleanupResult{}, &NothingToCleanUpError{Skipped: res.Skipped}
	}
	return res, nil
}

// deleteExpired reads the app registration live from Entra and deletes
// each target that Entra says expired long enough ago, setting what came
// of each. It fails, deleting nothing, if Entra can't be read, or says the
// app registration is gone.
func (d expiredDeps) deleteExpired(ctx context.Context, app dbq.GetExpiredCleanupAppRow, targets []*expiredTarget) error {
	creds, err := entra.OpenCredentials(d.q, d.keys, app.EntraTenantID, app.ClientID, app.ClientSecretKeyVersion, app.ClientSecretCiphertext)
	if err != nil {
		return &ExpiredReadError{err: fmt.Errorf("%w: %w", errMasterKey, err), keySource: d.keys.Source()}
	}
	tg := d.graph.Tenant(creds)
	live, err := tg.Application(ctx, app.ObjectID)
	if errors.Is(err, azure.ErrNotFound) {
		return ErrGoneFromEntra
	} else if err != nil {
		return &ExpiredReadError{err: err, keySource: d.keys.Source()}
	}
	now := d.now()
	for _, t := range targets {
		i := slices.IndexFunc(live.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == t.KeyID })
		if i < 0 {
			// Deleted by an earlier Clean up whose record was lost, or
			// outside Lookout.
			t.deleted, t.alreadyGone = true, true
			continue
		}
		t.liveEnd = live.ClientSecrets[i].End
		// By Entra's own date.
		if why := expirySkip(t.liveEnd, now); why != "" {
			t.skip = why
			continue
		}
		if ctx.Err() != nil {
			t.failed = &ExpiredFailed{KeyID: t.KeyID, Again: true,
				Message: "Lookout ran out of time before it could delete it. Ask again."}
			continue
		}
		t.removeExpired(ctx, tg, app.ObjectID)
	}
	return nil
}

// removeExpired deletes t from the app registration. If Graph answers with
// an error, it reads the app registration to see what came of it: gone
// counts as deleted, and still there fails with why.
func (t *expiredTarget) removeExpired(ctx context.Context, tg azure.TenantGraph, objectID uuid.UUID) {
	err := tg.RemovePassword(ctx, objectID, t.KeyID)
	if err == nil {
		t.deleted = true
		return
	}
	// Even once the cleanup's own time is up.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ExpiredConfirmTimeout)
	defer cancel()
	app, readErr := tg.Application(rctx, objectID)
	switch {
	case errors.Is(readErr, azure.ErrNotFound):
		// The app registration itself, with its client secrets.
		t.deleted, t.alreadyGone = true, true
	case readErr != nil:
		t.failed = &ExpiredFailed{KeyID: t.KeyID, Again: true, Message: azure.EndWithSaid(
			"Microsoft Graph didn't confirm that it deleted it, and Lookout couldn't read the app registration to check. Reload the app registration: if it's still listed, ask again.",
			azure.GraphErrorOf(err), maxErrorLength)}
	case !slices.ContainsFunc(app.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == t.KeyID }):
		// Gone: by this call, whose answer was lost, unless Graph refused
		// it, or didn't know the key ID, as after someone else deleted it.
		t.deleted = true
		t.alreadyGone = refused(err) || badRequest(err)
		t.answerLost = !t.alreadyGone
	default:
		t.failed = &ExpiredFailed{KeyID: t.KeyID, Again: mayPass(err), Message: describeExpired(err)}
	}
}

// recordExpired records, in one transaction, each target deleted: dropped
// from the mirror, with its Note and exemption, audited as actor, recorded
// for the next digests, and on bulkActionID's row, if it's set.
//
// It reads the claim again, and holds it, so each entry and event names the
// Team that claims the app registration as it's written: the checks before
// the delete aren't held over Graph, and a transfer meanwhile gives it to
// another Team (#408), whose Activity the entry then belongs in. A release
// meanwhile leaves it with no Team.
//
// It locks the Organization for key share first, as a rotation recording
// its outcome does (LockOrganizationForKeyShare): a transfer, a release and
// deleting a Team lock the Organization for update, then the claim, and
// the events this records need the Organization's key share for their
// foreign key, so taking the claim first would deadlock with them.
func (d expiredDeps) recordExpired(ctx context.Context, app dbq.GetExpiredCleanupAppRow, actor audit.Actor, bulkActionID *uuid.UUID, targets []*expiredTarget) error {
	if !slices.ContainsFunc(targets, func(t *expiredTarget) bool { return t.deleted }) {
		return nil
	}
	// Even if the request ends now: Entra has changed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), expiredRecordTimeout)
	defer cancel()
	return inTx(ctx, d.pool, d.q, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := q.LockOrganizationForKeyShare(ctx, app.OrganizationID); err != nil {
			return fmt.Errorf("lock the Organization: %w", err)
		}
		claim, err := q.LockExpiredCleanupClaim(ctx, app.ID)
		if err != nil {
			return fmt.Errorf("read the app registration's claim: %w", err)
		}
		app.TeamID, app.TeamName = nil, nil
		if len(claim) > 0 {
			app.TeamID, app.TeamName = &claim[0].TeamID, &claim[0].TeamName
		}
		if d.afterRecordLocks != nil {
			d.afterRecordLocks()
		}
		for _, t := range targets {
			if !t.deleted {
				continue
			}
			if err := q.DeleteMirroredClientSecret(ctx, dbq.DeleteMirroredClientSecretParams{AppRegistrationID: app.ID, KeyID: t.KeyID}); err != nil {
				return fmt.Errorf("drop the deleted client secret from the mirror: %w", err)
			}
			if err := audit.Record(ctx, q, audit.Entry{
				Organization: &app.OrganizationID, Actor: actor, Action: audit.ExpiredCleanedUp,
				TargetType: audit.TargetAppRegistration, TargetID: app.ID.String(), Details: expiredDetails(app, t, bulkActionID),
				Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, app.TeamID),
			}); err != nil {
				return err
			}
			if bulkActionID != nil {
				if err := q.RecordBulkItemOutcome(ctx, dbq.RecordBulkItemOutcomeParams{
					BulkActionID: *bulkActionID, AppRegistrationID: app.ID, KeyID: t.KeyID.String(), Outcome: deletedOutcome,
				}); err != nil {
					return fmt.Errorf("record the deletion on its bulk action's row: %w", err)
				}
			}
			data := notify.UnmanagedClientSecretData{
				OrganizationName: app.OrganizationName, AppRegistrationName: app.DisplayName, TeamName: deref(app.TeamName),
				KeyID: t.KeyID.String(), DisplayName: deref(t.DisplayName), Hint: deref(t.Hint),
				AppRegistrationURL: d.appURL(app.OrganizationSlug, app.ID),
			}
			if end := cmpEnd(t.liveEnd, t.EndAt); end != nil {
				data.ExpiresAt = *end
			}
			if _, err := d.recorder.Record(ctx, tx, app.OrganizationID, notify.Event{
				Kind: notify.KindExpiredCleanedUp, AppRegistrationID: &app.ID, KeyIDs: []uuid.UUID{t.KeyID},
				Data: data, DigestOnly: true,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// BulkKeyDeleted is the state a bulk action's row records of each client
// secret it deleted, by key ID, in its outcomes.
const BulkKeyDeleted = "deleted"

// deletedOutcome is that record.
var deletedOutcome = func() []byte {
	raw, err := json.Marshal(map[string]string{"state": BulkKeyDeleted})
	if err != nil {
		panic(err)
	}
	return raw
}()

// expiredDetails are an audit entry's details of a cleanup of t.
func expiredDetails(app dbq.GetExpiredCleanupAppRow, t *expiredTarget, bulkActionID *uuid.UUID) map[string]any {
	d := map[string]any{
		"appRegistrationId": app.ID.String(), "appRegistration": app.DisplayName,
		"keyId": t.KeyID.String(), "expiresAt": cmpEnd(t.liveEnd, t.EndAt), "expired": true, "alreadyGone": t.alreadyGone,
	}
	if t.answerLost {
		d["answerLost"] = true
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
	if bulkActionID != nil {
		d["bulkActionId"] = bulkActionID.String()
	}
	return d
}

// cmpEnd is Entra's expiry if the live read had one, otherwise the mirror's.
func cmpEnd(live, mirror *time.Time) *time.Time {
	if live != nil {
		return live
	}
	return mirror
}

// appURL is an app registration's page, or "" if Lookout doesn't know
// LOOKOUT_PUBLIC_BASE_URL.
func (d expiredDeps) appURL(orgSlug string, id uuid.UUID) string {
	if d.baseURL == "" {
		return ""
	}
	return d.baseURL + "/o/" + orgSlug + "/app-registrations/" + id.String()
}

// refused reports whether Graph refused a removePassword outright, so it
// surely didn't delete the client secret: the connection may not, or Graph
// refused the request itself with a 4xx. Not a 400: we assume, without
// Microsoft documenting it, that Graph answers 400 for a key ID it doesn't
// know (badRequest). Nor a 409 that the Graph client's retries didn't
// clear, throttling, a timeout, a server's error, or no answer at all. A
// 404 doesn't come here from the Graph client, which answers it as done.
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

// badRequest reports whether err is Graph answering 400, which we take to
// be Graph not knowing the key ID: someone else may have deleted it.
func badRequest(err error) bool {
	g := azure.GraphErrorOf(err)
	return g != nil && g.Status == 400
}

// mayPass reports whether a failure to read or delete may pass on its own,
// so it's worth trying again: not a refusal of the connection's rights, nor
// Graph refusing the request itself.
func mayPass(err error) bool {
	var ce *azure.ConnectionError
	if errors.As(err, &ce) && ce.Problem == azure.ProblemConsentMissing {
		return false
	}
	if g := azure.GraphErrorOf(err); g != nil && g.Status >= 400 && g.Status < 500 && g.Status != 408 && g.Status != 429 {
		return false
	}
	return true
}

// describeExpired says why removePassword didn't delete a client secret
// that Entra still lists, and what to do, ending with what Graph said, if
// it answered (#373). It never holds a value.
func describeExpired(err error) string {
	var ce *azure.ConnectionError
	graph := azure.GraphErrorOf(err)
	var message string
	switch {
	case errors.As(err, &ce) && ce.Problem == azure.ProblemConsentMissing:
		message = "Microsoft Graph refused to delete the client secret: the Entra connection may not write to this app registration. Check the connection's write mode, and in Owned-only mode that it's one of the app registration's Entra owners."
	case graph != nil && refused(err):
		message = "Microsoft Graph refused to delete the client secret, so Lookout left it."
	case mayPass(err):
		message = "Microsoft Graph didn't delete the client secret. Ask again in a few minutes."
	default:
		message = "Microsoft Graph didn't delete the client secret, so Lookout left it."
	}
	return azure.EndWithSaid(message, graph, maxErrorLength)
}

// readFailureText says what went wrong reading the app registration: what,
// as the start of a sentence, and next, what to do.
type readFailureText struct{ what, next string }

// readFailure says what went wrong reading the app registration: Lookout
// couldn't get a token for the Entra connection, or Graph failed, was too
// busy, refused, or didn't answer.
func readFailure(err error) readFailureText {
	var ce *azure.ConnectionError
	connection := errors.As(err, &ce)
	g := azure.GraphErrorOf(err)
	token := readFailureText{what: "Lookout couldn't get a token for the Entra connection, to read the app registration"}
	switch {
	case connection && ce.TokenRequest:
		token.next = ce.Problem.Advice()
		return token
	case g != nil && g.Status >= 500:
		return readFailureText{"Microsoft Graph failed when Lookout read the app registration", "Ask again in a few minutes."}
	case g != nil && (g.Status == 408 || g.Status == 429):
		return readFailureText{"Microsoft Graph was too busy to answer Lookout's read of the app registration", "Ask again in a few minutes."}
	case connection && ce.Problem == azure.ProblemConsentMissing:
		return readFailureText{"Microsoft Graph refused to let the Entra connection read the app registration", ce.Problem.Advice()}
	case g != nil && g.Status >= 400:
		return readFailureText{"Microsoft Graph refused Lookout's read of the app registration", "Ask an Organization admin to test the Entra connection, then ask again."}
	case connection && ce.Problem != azure.ProblemUnreachable && ce.Problem != azure.ProblemFailed:
		token.next = ce.Problem.Advice()
		return token
	}
	return readFailureText{"Microsoft Graph didn't answer when Lookout read the app registration", "Check that Lookout can reach Microsoft Graph, then ask again."}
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
