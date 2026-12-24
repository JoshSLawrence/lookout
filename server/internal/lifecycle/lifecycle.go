// Package lifecycle fires the scheduled notification events about client
// secrets, which no change in Lookout causes but the passing of time:
//
//   - Heads-up: a Rotation binding's current client secret is the binding's
//     heads-up offset from its expiry, so its rotation, at the rotation
//     threshold, is coming up.
//   - Deletion warning: a superseded client secret is the binding's
//     deletion-warning offset from its expiry. Cleanup deletes it then, or
//     once its Grace period has passed since.
//   - Expiry warning: an unmanaged client secret is one of the
//     Organization's Expiry warning offsets from its expiry.
//   - Expired: an unmanaged client secret has passed its expiry.
//
// Unmanaged means no Rotation binding tracks the client secret as current,
// superseded or pending. Connections' app registrations are left out, since
// Lookout rotates their client secrets itself, and so are app registrations
// deleted in Entra.
//
// Exemptions (#339). An Expiry warning or Expired about an exempt client
// secret says so, with the exemption's reason. One whose exemption turns
// expiry warnings off sends nothing, to the Team or to Subscribers, but
// its occurrence is recorded all the same, with no event, so turning them
// on again fires only what comes next rather than a burst. A Heads-up or
// Deletion warning is about a binding's client secret, which is never
// exempt: a whole app registration's exemption covers only those no
// binding has.
//
// The Scheduler runs every Interval on the worker. Each occurrence, a client
// secret, event kind and offset, fires exactly once: the scheduler records
// it in lifecycle_occurrences in the same transaction as its notification
// event, and the table's primary key refuses a second, from a later run, a
// restarted worker or a concurrent one alike.
//
// Catch-up rule. An occurrence is due from its due time until the next
// thing it warns about happens: for a Heads-up, the rotation; for a
// Deletion warning, the client secret's expiry; for an Expiry warning, the next
// smaller offset's warning, or expiry; an Expired stays due. A worker that
// was down fires what's still due when it's back, and skips a warning whose
// whole window it missed rather than sending several at once. And nothing
// fires for an offset that passed more than CatchUpWindow before Lookout
// first saw the client secret in the role the event is about: when a sync
// first mirrored it, for unmanaged ones; when it became the binding's
// current client secret, for a Heads-up; when it was superseded, for a
// Deletion warning. So connecting an Entra tenant doesn't send a burst of
// warnings for client secrets long past their offsets, or Expired for ones
// that expired long ago. For an app registration that has stopped being a
// connection's, Lookout first saw its client secrets as unmanaged then.
// Migration 00018 recorded every offset and expiry that had already passed
// when it ran as fired, without an event, so deploying onto an existing
// database fires nothing retroactively either.
//
// Recipients. Heads-up and Deletion warning go to the owning Team's members
// and to the binding's extra recipients. Expiry warning and Expired
// go to the claiming Team's members, if a Team claims the app
// registration. Every event also goes to the Subscribers whose
// Subscriptions match it, so an unclaimed app registration's Expiry
// warning reaches whoever subscribed to it. The notification pipeline
// delivers each at once and deduplicates them per person.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
)

const (
	// Interval is how often the worker runs the Scheduler.
	Interval = 5 * time.Minute
	// CatchUpWindow is how long before Lookout first saw a client secret an
	// offset may have passed and still fire.
	CatchUpWindow = 24 * time.Hour
	// MaxPerRun is how many occurrences of each kind one run fires at most.
	// The next run fires the rest.
	MaxPerRun = 500
)

// Recorder records notification events in a transaction. *notify.Recorder
// implements it.
type Recorder interface {
	Record(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, e notify.Event) (uuid.UUID, error)
}

var _ Recorder = (*notify.Recorder)(nil)

// Scheduler fires the scheduled notification events that are due.
type Scheduler struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	recorder Recorder
	baseURL  string
	log      *slog.Logger
	// Now is the clock; tests replace it.
	Now func() time.Time
}

// New returns a Scheduler that records events through recorder. Emails link
// under publicBaseURL, LOOKOUT_PUBLIC_BASE_URL.
func New(pool *pgxpool.Pool, recorder Recorder, publicBaseURL string, log *slog.Logger) *Scheduler {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Scheduler{pool: pool, q: dbq.New(pool), recorder: recorder, baseURL: publicBaseURL, log: log, Now: time.Now}
}

// occurrence is one scheduled event that is due.
type occurrence struct {
	orgID, appID, keyID uuid.UUID
	kind                notify.Kind
	offsetDays          int32
	dueAt               time.Time
	event               notify.Event
	// binding, for a Heads-up or Deletion warning, is the binding whose
	// client secret it's about, which must still give it role when the
	// event fires.
	binding *uuid.UUID
	role    string
}

// Run fires every occurrence due by the Scheduler's clock that hasn't fired,
// up to MaxPerRun of each kind, and returns how many it fired. It's safe to
// run concurrently and to repeat.
func (s *Scheduler) Run(ctx context.Context) (int, error) {
	due, err := s.due(ctx, s.Now().UTC())
	if err != nil {
		return 0, err
	}
	fired := 0
	var errs []error
	for _, o := range due {
		ok, err := s.fire(ctx, o)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if ok {
			fired++
		}
	}
	if fired > 0 {
		s.log.InfoContext(ctx, "fired scheduled notification events", "events", fired)
	}
	return fired, errors.Join(errs...)
}

// fire records o and its event in one transaction, unless it has already
// fired, and reports whether it did.
func (s *Scheduler) fire(ctx context.Context, o occurrence) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := s.q.WithTx(tx)
	if o.binding != nil {
		// The binding may have rotated or cleaned up since the scheduler
		// listed it. Lock it, so neither can commit until this does, then
		// check the event is still due, so it never lands after Rotated or
		// Deleted.
		_, err := q.LockBindingForEvent(ctx, *o.binding)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("lock the Rotation binding of the %s of client secret %s: %w", o.kind, o.keyID, err)
		}
		role, err := q.GetBindingClientSecretRole(ctx, dbq.GetBindingClientSecretRoleParams{BindingID: *o.binding, KeyID: o.keyID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && role != o.role) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("check the %s of client secret %s is still due: %w", o.kind, o.keyID, err)
		}
	}
	// An unmanaged one's exemption, as it is now: listing it may have come
	// before one was set, changed or removed.
	var notice *dbq.GetClientSecretExpiryNoticeRow
	if o.binding == nil {
		n, err := q.GetClientSecretExpiryNotice(ctx, dbq.GetClientSecretExpiryNoticeParams{AppRegistrationID: o.appID, KeyID: o.keyID})
		if errors.Is(err, pgx.ErrNoRows) {
			// Gone from Entra since.
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("read the exemption of client secret %s: %w", o.keyID, err)
		}
		notice = &n
	}
	n, err := q.ClaimLifecycleOccurrence(ctx, dbq.ClaimLifecycleOccurrenceParams{
		OrganizationID: o.orgID, AppRegistrationID: o.appID, KeyID: o.keyID, Kind: string(o.kind), OffsetDays: o.offsetDays, DueAt: o.dueAt,
	})
	if err != nil {
		return false, fmt.Errorf("record the %s of client secret %s: %w", o.kind, o.keyID, err)
	}
	if n == 0 {
		// It fired already, perhaps just now on another worker.
		return false, nil
	}
	if notice != nil && notice.Exempt && !notice.ExpiryWarnings {
		// Recorded as passed, with no event.
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit: %w", err)
		}
		return false, nil
	}
	if notice != nil && notice.Exempt {
		if data, ok := o.event.Data.(notify.UnmanagedClientSecretData); ok {
			data.Exemption = &notify.ExemptionNote{Reason: notice.Reason, SetAt: notice.SetAt}
			o.event.Data = data
		}
	}
	eventID, err := s.recorder.Record(ctx, tx, o.orgID, o.event)
	if err != nil {
		return false, err
	}
	if err := q.SetLifecycleOccurrenceEvent(ctx, dbq.SetLifecycleOccurrenceEventParams{
		EventID: &eventID, AppRegistrationID: o.appID, KeyID: o.keyID, Kind: string(o.kind), OffsetDays: o.offsetDays,
	}); err != nil {
		return false, fmt.Errorf("link the %s of client secret %s to its event: %w", o.kind, o.keyID, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit: %w", err)
	}
	return true, nil
}

// due lists the occurrences due as of now.
func (s *Scheduler) due(ctx context.Context, now time.Time) ([]occurrence, error) {
	b, err := builtinDays()
	if err != nil {
		return nil, err
	}
	catchUp := int32(CatchUpWindow / time.Second)
	var out []occurrence

	headsUps, err := s.q.ListDueHeadsUps(ctx, dbq.ListDueHeadsUpsParams{
		Now: now, CatchUpSecs: catchUp, MaxRows: MaxPerRun,
		BuiltinHeadsUpDays: b.headsUp, BuiltinThresholdDays: b.threshold,
		BuiltinGracePeriodDays: rotationpolicy.BuiltinGracePeriodDays,
	})
	if err != nil {
		return nil, fmt.Errorf("list due Heads-ups: %w", err)
	}
	for _, r := range headsUps {
		rotatesAt := r.RotatesAt
		out = append(out, s.managed(notify.KindHeadsUp, r.OffsetDays, r.DueAt, managedRow{
			bindingID: r.BindingID, role: "current", orgID: r.OrganizationID, orgName: r.OrganizationName, orgSlug: r.OrganizationSlug,
			appID: r.AppRegistrationID, appName: r.AppRegistrationName, teamID: r.TeamID, teamName: r.TeamName,
			vault: r.VaultUri, secretName: r.KeyVaultSecretName, extra: r.ExtraRecipients,
			keyID: r.KeyID, displayName: r.DisplayName, hint: r.Hint, endAt: r.EndAt, deletesAt: r.DeletesAt, rotatesAt: &rotatesAt,
		}))
	}

	warnings, err := s.q.ListDueDeletionWarnings(ctx, dbq.ListDueDeletionWarningsParams{
		Now: now, CatchUpSecs: catchUp, MaxRows: MaxPerRun,
		BuiltinDeletionWarningDays: b.deletionWarning, BuiltinGracePeriodDays: rotationpolicy.BuiltinGracePeriodDays,
	})
	if err != nil {
		return nil, fmt.Errorf("list due Deletion warnings: %w", err)
	}
	for _, r := range warnings {
		out = append(out, s.managed(notify.KindDeletionWarning, r.OffsetDays, r.DueAt, managedRow{
			bindingID: r.BindingID, role: "superseded", orgID: r.OrganizationID, orgName: r.OrganizationName, orgSlug: r.OrganizationSlug,
			appID: r.AppRegistrationID, appName: r.AppRegistrationName, teamID: r.TeamID, teamName: r.TeamName,
			vault: r.VaultUri, secretName: r.KeyVaultSecretName, extra: r.ExtraRecipients,
			keyID: r.KeyID, displayName: r.DisplayName, hint: r.Hint, endAt: r.EndAt, deletesAt: r.DeletesAt,
		}))
	}

	expiring, err := s.q.ListDueExpiryWarnings(ctx, dbq.ListDueExpiryWarningsParams{
		Now: now, CatchUpSecs: catchUp, MaxRows: MaxPerRun, BuiltinOffsets: b.expiryWarnings,
	})
	if err != nil {
		return nil, fmt.Errorf("list due Expiry warnings: %w", err)
	}
	for _, r := range expiring {
		out = append(out, s.unmanaged(notify.KindExpiryWarning, r.OffsetDays, r.DueAt, unmanagedRow{
			orgID: r.OrganizationID, orgName: r.OrganizationName, orgSlug: r.OrganizationSlug,
			appID: r.AppRegistrationID, appName: r.AppRegistrationName, teamID: r.TeamID, teamName: r.TeamName,
			keyID: r.KeyID, displayName: r.DisplayName, hint: r.Hint, endAt: r.EndAt,
		}))
	}

	expired, err := s.q.ListDueExpired(ctx, dbq.ListDueExpiredParams{Now: now, CatchUpSecs: catchUp, MaxRows: MaxPerRun})
	if err != nil {
		return nil, fmt.Errorf("list client secrets due Expired: %w", err)
	}
	for _, r := range expired {
		out = append(out, s.unmanaged(notify.KindExpired, 0, r.EndAt, unmanagedRow{
			orgID: r.OrganizationID, orgName: r.OrganizationName, orgSlug: r.OrganizationSlug,
			appID: r.AppRegistrationID, appName: r.AppRegistrationName, teamID: r.TeamID, teamName: r.TeamName,
			keyID: r.KeyID, displayName: r.DisplayName, hint: r.Hint, endAt: r.EndAt,
		}))
	}
	return out, nil
}

// builtin are the built-in defaults' offsets, for Organizations that never
// saved their own, as the queries take them.
type builtin struct {
	headsUp, threshold, deletionWarning int32
	expiryWarnings                      []int32
}

func builtinDays() (builtin, error) {
	b := rotationpolicy.Builtin()
	var out builtin
	var err error
	for _, f := range []struct {
		days int
		dst  *int32
	}{
		{b.HeadsUpOffset.Days, &out.headsUp},
		{b.RotationThreshold.Days, &out.threshold},
		{b.DeletionWarningOffset.Days, &out.deletionWarning},
	} {
		if *f.dst, err = days32(f.days); err != nil {
			return builtin{}, err
		}
	}
	for _, d := range b.UnmanagedExpiryWarningOffsets.Days {
		v, err := days32(d)
		if err != nil {
			return builtin{}, err
		}
		out.expiryWarnings = append(out.expiryWarnings, v)
	}
	return out, nil
}

// days32 is a number of days as the queries take it.
func days32(d int) (int32, error) {
	if d < 0 || d > maxDays {
		return 0, fmt.Errorf("a built-in offset of %d days is out of range", d)
	}
	return int32(d), nil
}

// maxDays bounds the offsets Lookout works with: ten years.
const maxDays = 3650

// managedRow is what a Heads-up or Deletion warning needs to know.
type managedRow struct {
	bindingID         uuid.UUID
	role              string
	orgID             uuid.UUID
	orgName, orgSlug  string
	appID             uuid.UUID
	appName           string
	teamID            *uuid.UUID
	teamName          *string
	vault, secretName string
	extra             []string
	keyID             uuid.UUID
	displayName, hint *string
	endAt             time.Time
	// deletesAt is when cleanup deletes it, once it's superseded: at endAt,
	// or its Grace period later.
	deletesAt time.Time
	rotatesAt *time.Time
}

func (s *Scheduler) managed(kind notify.Kind, offset int32, dueAt time.Time, r managedRow) occurrence {
	var deletesAt *time.Time
	if r.deletesAt.After(r.endAt) {
		deletesAt = &r.deletesAt
	}
	return occurrence{
		orgID: r.orgID, appID: r.appID, keyID: r.keyID, kind: kind, offsetDays: offset, dueAt: dueAt,
		binding: &r.bindingID, role: r.role,
		event: notify.Event{
			Kind: kind, Addresses: r.extra, TeamMembersOf: r.teamID,
			AppRegistrationID: &r.appID, KeyIDs: []uuid.UUID{r.keyID},
			Data: notify.ManagedClientSecretData{
				OrganizationName: r.orgName, TeamName: deref(r.teamName), AppRegistrationName: r.appName,
				VaultURI: r.vault, KeyVaultSecretName: r.secretName,
				KeyID: r.keyID.String(), DisplayName: deref(r.displayName), Hint: deref(r.hint),
				ExpiresAt: r.endAt, DeletesAt: deletesAt, RotatesAt: r.rotatesAt, AppRegistrationURL: s.appRegistrationURL(r.orgSlug, r.appID),
				RotationBindingURL: s.bindingURL(r.orgSlug, r.appID, r.bindingID),
			},
		},
	}
}

// unmanagedRow is what an Expiry warning or Expired needs to know.
type unmanagedRow struct {
	orgID             uuid.UUID
	orgName, orgSlug  string
	appID             uuid.UUID
	appName           string
	teamID            *uuid.UUID
	teamName          *string
	keyID             uuid.UUID
	displayName, hint *string
	endAt             time.Time
}

func (s *Scheduler) unmanaged(kind notify.Kind, offset int32, dueAt time.Time, r unmanagedRow) occurrence {
	return occurrence{
		orgID: r.orgID, appID: r.appID, keyID: r.keyID, kind: kind, offsetDays: offset, dueAt: dueAt,
		event: notify.Event{
			// The claiming Team's members, if a Team claims it, and the
			// Subscribers.
			Kind: kind, TeamMembersOf: r.teamID,
			AppRegistrationID: &r.appID, KeyIDs: []uuid.UUID{r.keyID},
			Data: notify.UnmanagedClientSecretData{
				OrganizationName: r.orgName, AppRegistrationName: r.appName, TeamName: deref(r.teamName),
				KeyID: r.keyID.String(), DisplayName: deref(r.displayName), Hint: deref(r.hint),
				ExpiresAt: r.endAt, AppRegistrationURL: s.appRegistrationURL(r.orgSlug, r.appID),
			},
		},
	}
}

// appRegistrationURL is the app registration's page in Lookout.
func (s *Scheduler) appRegistrationURL(orgSlug string, appID uuid.UUID) string {
	if s.baseURL == "" {
		return ""
	}
	return s.baseURL + "/o/" + orgSlug + "/app-registrations/" + appID.String()
}

// bindingURL is a Rotation binding's page in Lookout.
func (s *Scheduler) bindingURL(orgSlug string, appID, bindingID uuid.UUID) string {
	if s.baseURL == "" {
		return ""
	}
	return s.appRegistrationURL(orgSlug, appID) + "/bindings/" + bindingID.String()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Purge deletes the occurrences of client secrets Lookout no longer mirrors
// that were due more than notify.RetentionPeriod before now, and returns
// how many it deleted.
func Purge(ctx context.Context, q *dbq.Queries, now time.Time) (int64, error) {
	n, err := q.DeleteStaleLifecycleOccurrences(ctx, now.Add(-notify.RetentionPeriod))
	if err != nil {
		return 0, fmt.Errorf("delete old scheduled notification occurrences: %w", err)
	}
	return n, nil
}

// Args are the (empty) arguments of the periodic job that runs the
// Scheduler.
type Args struct{}

// Kind implements river.JobArgs.
func (Args) Kind() string { return "schedule_lifecycle_events" }

// Worker is the River worker for Args.
type Worker struct {
	river.WorkerDefaults[Args]
	Scheduler *Scheduler
}

// Work implements river.Worker.
func (w *Worker) Work(ctx context.Context, _ *river.Job[Args]) error {
	_, err := w.Scheduler.Run(ctx)
	return err
}
