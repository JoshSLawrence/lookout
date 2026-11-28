package entra

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"golang.org/x/sync/errgroup"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Sync schedule.
const (
	// NightlyFullSyncHour is the hour, in UTC, from which each Entra tenant's
	// next sync is a full sync, once a day.
	NightlyFullSyncHour = 2
	// WriteModeRecheck is how often a delta sync checks the connection's
	// permissions again. Every full sync checks them.
	WriteModeRecheck = 5 * time.Minute
	// OwnersRefreshInterval is how often a delta sync reads every app
	// registration's Entra owners, which delta queries don't report. Every
	// full sync reads them too. RefreshAppOwners reads one app
	// registration's at once.
	OwnersRefreshInterval = 15 * time.Minute
	// ownerFetches is how many app registrations' Entra owners a sync reads
	// at once.
	ownerFetches = 8
	// ListSyncGrace is how long before a list sync began a client secret
	// must have been first mirrored for the list sync to drop it. A list is
	// read page by page, over seconds, and Graph can lag a write a little,
	// so a list may lack a client secret just created, such as a rotation's,
	// which goes into the mirror at once. The next list sync looks again.
	ListSyncGrace = RereadGrace
	// RemovedWindow is how long a client secret Lookout removed from Entra
	// (removed_client_secrets) is kept out of the mirror: no sync or refresh
	// puts it back, whatever it read. It must outlast any sync that read
	// Entra before the removal and writes after it, which SyncTimeout (30
	// minutes) bounds, and any read of a Graph replica that lags the removal,
	// which a list sync makes every list sync interval and keeps for
	// ListSyncGrace: an hour covers both with room to spare. A tombstone hides
	// only that key, which Entra never gives another client secret, so a
	// longer window costs nothing but the rows each sync purges.
	RemovedWindow = time.Hour
	// SyncTimeout bounds one sync of an Entra tenant. A full sync of a
	// large tenant reads every app registration's Entra owners, so it can
	// take minutes.
	SyncTimeout = 30 * time.Minute
	// DefaultRecordTimeout bounds recording a sync that failed, and its
	// email, once its own context has ended, unless Syncer.RecordTimeout
	// says otherwise.
	DefaultRecordTimeout = time.Minute
	// maxErrorLength bounds the error a failed sync records.
	maxErrorLength = 1000
)

// errTenantGone means the Entra tenant was removed while it synced.
var errTenantGone = errors.New("the Entra tenant was removed")

// errWriteInsufficient means the sync checked the connection's permissions and
// found its Write mode Insufficient, so it stopped. That's the permissions part
// of the connection's health, not its syncs': every full sync, and a delta sync
// every few minutes, checks them, so once a full sync is due, every sync stops
// for it.
var errWriteInsufficient = errors.New("the connection's Write mode is Insufficient")

// ErrSyncStopped is what Sync returns, wrapped, when the worker stopping cut the
// sync off. That says nothing of the sync or the connection, so it isn't
// recorded as a failure: the Entra tenant is due a sync, for the next worker.
// A sync that failed, or succeeded, before the stop came returns no such error,
// whatever its context says by then.
var ErrSyncStopped = errors.New("the sync was stopped as the worker stopped")

// errStopped means the sync ran out of time before it finished.
var errStopped = errors.New("the sync was stopped before it finished")

// errIncompleteList means a list of app registrations lacked the
// connection's own, which is always in its Entra tenant, so it can't have
// been the whole tenant.
var errIncompleteList = errors.New("the list of app registrations lacked the connection's own")

// incompleteListAdvice is what a sync that met errIncompleteList shows.
const incompleteListAdvice = "Microsoft Graph returned a list of app registrations without this connection's own, so Lookout didn't trust it and changed nothing. " +
	"Lookout tries again; if it lasts, check the connection's app registration still exists in this tenant."

// Kind is a full sync, a delta sync or a list sync.
type Kind string

// Sync kinds.
const (
	KindFull  Kind = "full"
	KindDelta Kind = "delta"
	// KindList reads every app registration, for an Entra tenant that has
	// no delta queries, such as an Azure AD B2C tenant.
	KindList Kind = "list"
)

// How an Entra tenant is synced: entra_tenants.sync_mode.
const (
	syncModeDelta = "delta"
	syncModeList  = "list"
)

// SyncResult is what one sync did.
type SyncResult struct {
	Kind Kind
	// Upserted counts app registrations written; Deleted those newly found
	// deleted in Entra.
	Upserted, Deleted int
	// OwnersChanged counts app registrations whose Entra owners changed.
	OwnersChanged int
}

// SyncMetrics are the sync's Prometheus metrics.
type SyncMetrics struct {
	syncs    *prometheus.CounterVec
	duration *prometheus.HistogramVec
	lag      *prometheus.GaugeVec
}

// NewSyncMetrics registers the sync's metrics with reg.
func NewSyncMetrics(reg prometheus.Registerer) (*SyncMetrics, error) {
	m := &SyncMetrics{
		syncs: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lookout_entra_syncs_total",
			Help: "Syncs of Entra tenants, by kind (full, delta or list) and outcome (success, failure, or stopped as the worker stopped).",
		}, []string{"kind", "outcome"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "lookout_entra_sync_duration_seconds",
			Help:    "How long each sync of an Entra tenant took, by kind.",
			Buckets: []float64{0.5, 1, 2, 5, 10, 30, 60, 120, 300, 600},
		}, []string{"kind"}),
		lag: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "lookout_entra_sync_lag_seconds",
			Help: "Seconds since each Entra tenant last synced successfully (or was registered, if it never has).",
		}, []string{"tenant_id"}),
	}
	for _, c := range []prometheus.Collector{m.syncs, m.duration, m.lag} {
		if err := reg.Register(c); err != nil {
			return nil, fmt.Errorf("register sync metrics: %w", err)
		}
	}
	return m, nil
}

// Syncer keeps the Postgres mirror of Entra tenants current.
type Syncer struct {
	pool    *pgxpool.Pool
	q       *dbq.Queries
	keys    *secretbox.Keyring
	graph   azure.Graph
	log     *slog.Logger
	metrics *SyncMetrics
	// Now is the clock; tests replace it.
	Now func() time.Time
	// OnSynced, if set, runs after each sync that succeeds, with the Entra
	// tenant's ID, to act on what the mirror now says, such as Rotation
	// bindings whose client secrets or app registrations have gone. Its
	// error is returned, but doesn't make the sync a failure.
	OnSynced func(ctx context.Context, tenantID uuid.UUID) error
	// Email records the emails about the health of the Entra connections it
	// syncs, and Jobs, if set, queues the checks that a connection that works
	// again asks for (Lift).
	Email HealthEmailer
	Jobs  *river.Client[pgx.Tx]
	// RecordTimeout bounds recording a sync that failed, and its email, once its
	// own context has ended. Zero means DefaultRecordTimeout; tests shorten
	// it.
	RecordTimeout time.Duration
	// RereadSyncWait is how long a re-read of client secrets waits for a
	// running sync of the same Entra tenant to finish before it stops; tests
	// shorten it. Zero means rereadSyncWait.
	RereadSyncWait time.Duration
	// BeforeStart, if set, runs after a sync has read the Entra tenant and
	// before it records its start. Tests set it to change the Entra tenant
	// in between, as Test the connection can.
	BeforeStart func(tenantID uuid.UUID)
	// SignInClientID is the client ID of the deployment's sign-in app
	// registration, whose approval each sync that checks the write mode
	// checks too. uuid.Nil, when the worker isn't told it, records every
	// Entra tenant's as unknown.
	SignInClientID uuid.UUID
}

// SignInApproval is whether an Entra tenant has approved the deployment's
// sign-in app registration, so that its people can sign in without an
// admin's approval.
type SignInApproval string

// Sign-in approvals.
const (
	// SignInApproved means the tenant has a service principal for the
	// sign-in app registration.
	SignInApproved SignInApproval = "approved"
	// SignInNotApproved means it has none, so people from it may see
	// "Need admin approval" when they first sign in.
	SignInNotApproved SignInApproval = "not_approved"
	// SignInApprovalUnknown means Lookout hasn't checked, or the Entra
	// connection can't read service principals.
	SignInApprovalUnknown SignInApproval = "unknown"
)

// NewSyncer returns a Syncer. metrics may be nil.
func NewSyncer(pool *pgxpool.Pool, keys *secretbox.Keyring, graph azure.Graph, metrics *SyncMetrics, log *slog.Logger) *Syncer {
	return &Syncer{pool: pool, q: dbq.New(pool), keys: keys, graph: graph, log: log, metrics: metrics, Now: time.Now}
}

// DueTenants lists the Entra tenants whose next sync is due: their last
// sync finished at least their Organization's sync interval ago, or, for
// one with a list sync, its list sync interval ago, whatever its sync
// interval: each list sync reads and rewrites every app registration, and
// nothing in Lookout needs one sooner than every 5 minutes (#299).
func (s *Syncer) DueTenants(ctx context.Context) ([]uuid.UUID, error) {
	ids, err := s.q.ListEntraTenantsDueForSync(ctx)
	if err != nil {
		return nil, fmt.Errorf("list Entra tenants due for sync: %w", err)
	}
	return ids, nil
}

// UpdateLag sets the sync lag metric of every Entra tenant.
func (s *Syncer) UpdateLag(ctx context.Context) error {
	if s.metrics == nil {
		return nil
	}
	rows, err := s.q.ListEntraTenantSyncTimes(ctx)
	if err != nil {
		return fmt.Errorf("read sync times: %w", err)
	}
	now := s.Now()
	s.metrics.lag.Reset()
	for _, r := range rows {
		since := r.CreatedAt
		if r.LastSyncSucceededAt != nil {
			since = *r.LastSyncSucceededAt
		}
		s.metrics.lag.WithLabelValues(r.TenantID.String()).Set(max(now.Sub(since).Seconds(), 0))
	}
	return nil
}

// LastNightly is the most recent NightlyFullSyncHour before now: an Entra
// tenant whose last full sync is older than it is due a full sync.
func LastNightly(now time.Time) time.Time {
	now = now.UTC()
	t := time.Date(now.Year(), now.Month(), now.Day(), NightlyFullSyncHour, 0, 0, 0, time.UTC)
	if t.After(now) {
		t = t.AddDate(0, 0, -1)
	}
	return t
}

// Sync syncs one Entra tenant: a list sync if it has no delta queries; else
// a full sync if it has never had one, its delta link has expired or the
// nightly one is due; and otherwise a delta sync. A list sync that's the
// first since the nightly hour checks everything a full sync does. When
// Graph refuses a delta query as unsupported, the same run carries on as a
// list sync, and the Entra tenant has list syncs from then on, until its
// connection is saved again. It records the outcome on the Entra tenant
// either way; the error it returns is the sync's own. It does nothing if the
// Entra tenant has been removed.
//
// A sync whose context is cancelled, as the worker stops, records nothing: the
// Entra tenant shows what it showed before, and is still due a sync. It returns
// an error that wraps context.Canceled. Once the sync is recorded, a cancelled
// context ends what runs after it (OnSynced), and the sync is done.
func (s *Syncer) Sync(ctx context.Context, tenantID uuid.UUID) (SyncResult, error) {
	row, err := s.q.GetEntraTenantForSync(ctx, tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return SyncResult{}, nil
	}
	if err != nil {
		return SyncResult{}, fmt.Errorf("read Entra tenant: %w", err)
	}
	if s.BeforeStart != nil {
		s.BeforeStart(tenantID)
	}
	startedAt, err := s.q.RecordSyncStarted(ctx, tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return SyncResult{}, nil
	}
	if err != nil {
		return SyncResult{}, fmt.Errorf("record sync start: %w", err)
	}

	start := s.Now()
	// full is whether this sync checks everything, as the nightly one does.
	// A list sync has no delta link, which says nothing of when it last did.
	full := row.LastFullSyncAt == nil || row.LastFullSyncAt.Before(LastNightly(start))
	kind := KindDelta
	switch {
	case row.SyncMode == syncModeList:
		kind = KindList
	case row.DeltaLink == nil || full:
		kind, full = KindFull, true
	}
	res, passed, syncErr := s.sync(ctx, row, kind, full, syncStart{at: start, db: startedAt})
	if res.Kind == "" {
		res.Kind = kind
	}
	if syncErr != nil && errors.Is(ctx.Err(), context.Canceled) {
		// The worker is stopping, as at a deploy: the next one syncs it again.
		return res, s.stopped(ctx, row, res.Kind, startedAt, syncErr)
	}
	if s.metrics != nil {
		outcome := "success"
		if syncErr != nil {
			outcome = "failure"
		}
		s.metrics.syncs.WithLabelValues(string(res.Kind), outcome).Inc()
		s.metrics.duration.WithLabelValues(string(res.Kind)).Observe(s.Now().Sub(start).Seconds())
	}
	if syncErr == nil {
		if passed != nil {
			s.afterPass(ctx, tenantID, *passed)
		}
		if s.OnSynced != nil {
			if err := s.OnSynced(ctx, tenantID); err != nil {
				if errors.Is(ctx.Err(), context.Canceled) {
					// The sync is recorded, so it's done; what runs after it runs
					// again after the next one.
					s.log.InfoContext(ctx, "the worker stopped after an Entra tenant synced, before what runs after a sync finished: it runs after the next",
						"tenant_id", tenantID, "error", err)
					return res, nil
				}
				return res, fmt.Errorf("after syncing: %w", err)
			}
		}
		return res, nil
	}
	// Record the failure even when the sync ran out of time: otherwise the
	// Entra tenant would look due again at once, and admins would never see
	// why.
	if ctx.Err() != nil {
		syncErr = fmt.Errorf("%w: %w", errStopped, syncErr)
	}
	// Recorded though the sync ran out of time, but not for ever: the
	// Organization's row may be locked.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.RecordingTimeout())
	defer cancel()
	rec, at, err := s.recordFailure(recordCtx, row, res.Kind, syncErr)
	if errors.Is(err, pgx.ErrNoRows) {
		// Removed meanwhile.
		return res, syncErr
	}
	if err != nil {
		return res, errors.Join(syncErr, fmt.Errorf("record sync failure: %w", err))
	}
	s.afterFailure(recordCtx, tenantID, rec, at)
	return res, syncErr
}

// stopped records the sync of kind that started at startedAt, as row was read
// before it, and that the worker stopping cut off with syncErr: as if it never
// started (RecordSyncStopped). It returns the error Sync does.
func (s *Syncer) stopped(ctx context.Context, row dbq.GetEntraTenantForSyncRow, kind Kind, startedAt time.Time, syncErr error) error {
	if s.metrics != nil {
		s.metrics.syncs.WithLabelValues(string(kind), "stopped").Inc()
	}
	stopped := fmt.Errorf("%w: %w: %w", ErrSyncStopped, ctx.Err(), syncErr)
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.RecordingTimeout())
	defer cancel()
	if err := s.q.RecordSyncStopped(recordCtx, dbq.RecordSyncStoppedParams{
		TenantID: row.TenantID, StartedAt: startedAt, PreviousStartedAt: row.LastSyncStartedAt,
	}); err != nil {
		// It shows as syncing until the next sync, which starts at once.
		return errors.Join(stopped, fmt.Errorf("record the stopped sync: %w", err))
	}
	return stopped
}

// RecordingTimeout is how long a sync that failed may take to record that,
// and its email, once its own context has ended: RecordTimeout, or
// DefaultRecordTimeout.
func (s *Syncer) RecordingTimeout() time.Duration {
	if s.RecordTimeout > 0 {
		return s.RecordTimeout
	}
	return DefaultRecordTimeout
}

// describe turns a sync error into what the Entra tenant's sync status
// shows an Organization admin.
func describe(err error, keys *secretbox.Keyring, keyVersion int32) string {
	msg := err.Error()
	var ce *azure.ConnectionError
	switch {
	case errors.Is(err, errStopped):
		msg = "The sync was stopped before it finished, as it took too long. The next sync starts again; if this keeps happening, check Lookout's logs and Microsoft Graph throttling."
	case errors.Is(err, errIncompleteList):
		msg = incompleteListAdvice
	case errors.Is(err, secretbox.ErrOpen):
		msg = unreadableAdvice(keys, keyVersion, err)
	case errors.As(err, &ce):
		msg = ce.Problem.Advice()
	}
	if len(msg) > maxErrorLength {
		msg = msg[:maxErrorLength]
	}
	return msg
}

// syncStart is when a sync started: at by s.Now, which decides when its
// checks are due again, and db by the database's clock, which dates the client
// secrets the mirror gains while it runs.
type syncStart struct {
	at, db time.Time
}

// sync runs one sync of kind, which started at start. With full, it checks
// everything, as the nightly sync does. The times it records, which later
// syncs compare with s.Now, come from s.Now too, so the schedule follows one
// clock.
//
// It returns what it recorded of a sync that passed, which is nil if the
// connection changed meanwhile, or the Entra tenant was removed.
func (s *Syncer) sync(ctx context.Context, row dbq.GetEntraTenantForSyncRow, kind Kind, full bool, start syncStart) (SyncResult, *dbq.RecordSyncSucceededRow, error) {
	creds, err := OpenCredentials(s.q, s.keys, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	if err != nil {
		return SyncResult{}, nil, err
	}
	tg := s.graph.Tenant(creds)

	// The write mode, checked on every full sync and every few minutes.
	if full || row.WriteModeCheckedAt == nil || s.Now().Sub(*row.WriteModeCheckedAt) >= WriteModeRecheck {
		perms, err := tg.Permissions(ctx)
		if azure.ProblemOf(err) == azure.ProblemConsentMissing {
			perms, err = azure.Permissions{WriteMode: azure.WriteModeInsufficient}, nil
		}
		if err != nil {
			return SyncResult{}, nil, fmt.Errorf("read the connection's permissions: %w", err)
		}
		if err := recordWriteMode(ctx, s.q, row.TenantID, row.ClientSecretSetAt, s.Now(), perms); err != nil {
			return SyncResult{}, nil, err
		}
		if err := s.checkSignInApproval(ctx, tg, row, perms.WriteMode); err != nil {
			return SyncResult{}, nil, err
		}
		if perms.WriteMode == azure.WriteModeInsufficient {
			return SyncResult{}, nil, fmt.Errorf("%w: %w", errWriteInsufficient, &azure.ConnectionError{Problem: azure.ProblemConsentMissing})
		}
	}

	if full {
		pl, err := tg.PasswordLifetime(ctx)
		if err != nil {
			return SyncResult{}, nil, fmt.Errorf("read the app management policy: %w", err)
		}
		if err := s.recordPasswordLifetime(ctx, row, pl); err != nil {
			return SyncResult{}, nil, err
		}
	}

	var apps []azure.Application
	var removed []uuid.UUID
	var deltaLink *string
	if kind != KindList {
		link := ""
		if kind == KindDelta {
			link = *row.DeltaLink
		}
		delta, err := tg.ApplicationsDelta(ctx, link)
		if errors.Is(err, azure.ErrDeltaExpired) {
			s.log.InfoContext(ctx, "the delta link expired: running a full sync", "tenant_id", row.TenantID)
			kind, full = KindFull, true
			delta, err = tg.ApplicationsDelta(ctx, "")
		}
		switch {
		case errors.Is(err, azure.ErrDeltaUnsupported) && row.DeltaLink == nil:
			// Only a refusal of delta queries as unsupported, for a tenant that
			// has never had a delta link: anything else fails the sync, as
			// ever. A tenant that has had delta queries, such as a workforce
			// tenant refused at its nightly full sync, never switches by
			// accident; saving its connection forgets the link.
			s.log.InfoContext(ctx, "Microsoft Graph refused delta queries for the Entra tenant: running a list sync, as it will from now on",
				"tenant_id", row.TenantID, "error", err)
			kind = KindList
		case err != nil:
			return SyncResult{Kind: kind}, nil, fmt.Errorf("query app registrations: %w", err)
		default:
			apps, removed, deltaLink = delta.Changed, delta.Removed, &delta.DeltaLink
		}
		if kind == KindDelta {
			// A delta may carry only the changed properties: read each changed
			// app registration whole.
			apps, removed, err = s.refetch(ctx, tg, delta)
			if err != nil {
				return SyncResult{Kind: kind}, nil, err
			}
		}
	}
	// mirrored are the app registrations the mirror had, not deleted in
	// Entra, as a list sync found them.
	var mirrored map[uuid.UUID]bool
	if kind == KindList {
		apps, removed, mirrored, err = s.list(ctx, tg, row)
		if err != nil {
			return SyncResult{Kind: kind}, nil, err
		}
	}

	// Delta queries don't report owner changes, so every app registration's
	// owners are read on a full sync and every OwnersRefreshInterval; in
	// between, only those of the app registrations that changed, or, for a
	// list sync, those new to the mirror. A list sync, which writes every app
	// registration, leaves those the mirror has their owners, which only the
	// owners refresh changes.
	refreshOwners := full || row.OwnersRefreshedAt == nil || s.Now().Sub(*row.OwnersRefreshedAt) >= OwnersRefreshInterval
	keepOwners := func(id uuid.UUID) bool { return kind == KindList && mirrored[id] }
	readOwnersOf := apps
	if kind == KindList && !refreshOwners {
		readOwnersOf = slices.DeleteFunc(slices.Clone(apps), func(a azure.Application) bool { return mirrored[a.ObjectID] })
	}
	owners, err := s.owners(ctx, tg, readOwnersOf, refreshOwners)
	if err != nil {
		return SyncResult{Kind: kind}, nil, err
	}
	ownersJSON, err := json.Marshal(owners)
	if err != nil {
		return SyncResult{Kind: kind}, nil, fmt.Errorf("encode owners: %w", err)
	}

	// A client secret first mirrored after the sync began reading Entra, such
	// as one a rotation created and mirrored meanwhile, may simply be newer
	// than what the sync read, so the sync never drops it; a list sync,
	// which reads every app registration each time, keeps one for
	// ListSyncGrace more.
	secretsBefore := start.db
	mode := syncModeDelta
	if kind == KindList {
		secretsBefore, mode = start.db.Add(-ListSyncGrace), syncModeList
	}

	res := SyncResult{Kind: kind}
	var passed *dbq.RecordSyncSucceededRow
	err = inTx(ctx, s.pool, s.q, func(q *dbq.Queries) error {
		// The Entra tenant first, as its removal locks it before the app
		// registrations it cascades to: having written one app registration
		// first, the sync could deadlock with the removal. Changes that lock
		// this tenant for update, such as removing it, wait for the write.
		// Nothing here needs the Organization: the audit entry has no
		// foreign key to it.
		_, err := q.LockEntraTenantForSync(ctx, dbq.LockEntraTenantForSyncParams{TenantID: row.TenantID, OrganizationID: row.OrganizationID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errTenantGone
		}
		if err != nil {
			return fmt.Errorf("lock the Entra tenant: %w", err)
		}
		seen := make([]uuid.UUID, 0, len(apps))
		for _, a := range apps {
			ok, err := mirror(ctx, q, row.TenantID, a, owners[a.ObjectID], keepOwners(a.ObjectID), &secretsBefore, false)
			if err != nil {
				return err
			}
			if !ok {
				return errTenantGone
			}
			seen = append(seen, a.ObjectID)
			res.Upserted++
		}
		if kind == KindFull {
			n, err := q.MarkAppRegistrationsDeletedExcept(ctx, dbq.MarkAppRegistrationsDeletedExceptParams{EntraTenantID: row.TenantID, Seen: seen})
			if err != nil {
				return fmt.Errorf("mark app registrations deleted: %w", err)
			}
			res.Deleted += int(n)
		}
		for _, id := range removed {
			n, err := q.MarkAppRegistrationDeleted(ctx, dbq.MarkAppRegistrationDeletedParams{EntraTenantID: row.TenantID, ObjectID: id})
			if err != nil {
				return fmt.Errorf("mark app registration deleted: %w", err)
			}
			res.Deleted += int(n)
		}
		// Any client secret Lookout removed lately that got back in, by a
		// write racing the removal's own, once for the whole tenant.
		if _, err := q.DropRemovedClientSecretsOfTenant(ctx, dbq.DropRemovedClientSecretsOfTenantParams{
			EntraTenantID: row.TenantID, RemovedWindowSecs: removedWindowSecs,
		}); err != nil {
			return fmt.Errorf("drop client secrets Lookout removed from Entra: %w", err)
		}
		if _, err := q.PurgeRemovedClientSecrets(ctx, dbq.PurgeRemovedClientSecretsParams{
			EntraTenantID: row.TenantID, RemovedWindowSecs: removedWindowSecs,
		}); err != nil {
			return fmt.Errorf("purge old tombstones of removed client secrets: %w", err)
		}
		if refreshOwners {
			n, err := q.UpdateAppRegistrationOwners(ctx, dbq.UpdateAppRegistrationOwnersParams{EntraTenantID: row.TenantID, Owners: ownersJSON})
			if err != nil {
				return fmt.Errorf("update Entra owners: %w", err)
			}
			res.OwnersChanged = int(n)
		}
		rec, err := q.RecordSyncSucceeded(ctx, dbq.RecordSyncSucceededParams{
			TenantID: row.TenantID, DeltaLink: deltaLink, SyncMode: mode, FullSync: full, StartedAt: start.at,
			ReadModeChangedAt: row.SyncModeChangedAt, OwnersRefreshed: refreshOwners, ConnectionSetAt: row.ClientSecretSetAt,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			// The connection changed meanwhile.
			return nil
		}
		if err != nil {
			return fmt.Errorf("record sync success: %w", err)
		}
		// Its mode as recorded: a switch back to delta queries since the
		// sync read the tenant, by Test the connection, stands.
		if rec.WasSyncMode != syncModeList && rec.SyncMode == syncModeList {
			if err := recordSwitchedToListSync(ctx, q, row.TenantID, rec.OrganizationID, rec.DisplayName); err != nil {
				return err
			}
		}
		passed = &rec
		return nil
	})
	if errors.Is(err, errTenantGone) {
		s.log.InfoContext(ctx, "the Entra tenant was removed while it synced", "tenant_id", row.TenantID)
		return SyncResult{Kind: kind}, nil, nil
	}
	if err != nil {
		return res, nil, err
	}
	s.log.DebugContext(ctx, "synced Entra tenant", "tenant_id", row.TenantID, "kind", kind, "upserted", res.Upserted, "deleted", res.Deleted)
	return res, passed, nil
}

// recordSwitchedToListSync records, in the audit log, that the Entra tenant
// of org, named displayName, has list syncs from now on, as Lookout found it
// has no delta queries.
func recordSwitchedToListSync(ctx context.Context, q *dbq.Queries, tenantID, org uuid.UUID, displayName string) error {
	return audit.Record(ctx, q, audit.Entry{
		Organization: &org,
		Actor:        audit.System(),
		Action:       audit.EntraTenantSwitchedToListSync,
		TargetType:   audit.TargetEntraTenant,
		TargetID:     tenantID.String(),
		Related:      audit.ForEntraTenant(tenantID),
		Details:      map[string]any{"displayName": displayName},
	})
}

// list reads every app registration of an Entra tenant that has no delta
// queries, for a list sync, which takes the list for the whole tenant. A list
// is read page by page, so it isn't a snapshot: one that lacks the
// connection's own app registration, which is always in the tenant, can't be
// whole, and fails with errIncompleteList, which may pass. An app
// registration the mirror has that the list lacks is read on its own,
// ownerFetches at a time: removed only if Graph doesn't find it, and mirrored
// as read if it does. Any other answer fails the sync. It returns the app
// registrations to mirror, those removed, and those the mirror had, not
// deleted in Entra.
func (s *Syncer) list(ctx context.Context, tg azure.TenantGraph, row dbq.GetEntraTenantForSyncRow) ([]azure.Application, []uuid.UUID, map[uuid.UUID]bool, error) {
	apps, err := tg.Applications(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list app registrations: %w", err)
	}
	listed := make(map[uuid.UUID]bool, len(apps))
	own := false
	for _, a := range apps {
		listed[a.ObjectID] = true
		own = own || a.AppID == row.ClientID
	}
	if !own {
		return nil, nil, nil, fmt.Errorf("list app registrations: %w", errIncompleteList)
	}
	ids, err := s.q.ListMirroredAppRegistrationIDs(ctx, row.TenantID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("read the mirrored app registrations: %w", err)
	}
	mirrored := make(map[uuid.UUID]bool, len(ids))
	var absent []uuid.UUID
	for _, id := range ids {
		mirrored[id] = true
		if !listed[id] {
			absent = append(absent, id)
		}
	}
	found := make([]*azure.Application, len(absent))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(ownerFetches)
	for i, id := range absent {
		g.Go(func() error {
			a, err := tg.Application(gctx, id)
			if errors.Is(err, azure.ErrNotFound) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("check whether app registration %s, which the list lacked, still exists: %w", id, err)
			}
			found[i] = &a
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, nil, nil, err
	}
	var removed []uuid.UUID
	for i, a := range found {
		if a == nil {
			removed = append(removed, absent[i])
			continue
		}
		apps = append(apps, *a)
	}
	return apps, removed, mirrored, nil
}

// checkSignInApproval records whether the Entra tenant has approved the
// deployment's sign-in app registration: whether it has a service principal
// for SignInClientID, read through the Entra connection. It's unknown when
// the worker doesn't know the sign-in client ID, or Graph gives a definite
// refusal, such as a 403. A failure that may pass (azure.Temporary) keeps
// what was recorded before, and doesn't fail the sync; failing to record
// the result does.
func (s *Syncer) checkSignInApproval(ctx context.Context, tg azure.TenantGraph, row dbq.GetEntraTenantForSyncRow, mode azure.WriteMode) error {
	status := SignInApprovalUnknown
	var clientID *uuid.UUID
	if s.SignInClientID != uuid.Nil {
		id := s.SignInClientID
		clientID = &id
	}
	if clientID != nil && mode != azure.WriteModeInsufficient {
		ok, err := tg.HasServicePrincipal(ctx, *clientID)
		switch {
		case err != nil && azure.Temporary(err):
			s.log.WarnContext(ctx, "couldn't check whether the Entra tenant has approved the sign-in app registration; Lookout tries again within a few minutes",
				"tenant_id", row.TenantID, "error", err)
			return nil
		case err != nil:
			// A definite answer, such as a 403 or an invalid client secret:
			// what Lookout knew before may no longer hold.
			s.log.InfoContext(ctx, "the Entra connection can't read the sign-in app registration's service principal, so the sign-in approval is unknown",
				"tenant_id", row.TenantID, "error", err)
		case ok:
			status = SignInApproved
		default:
			status = SignInNotApproved
		}
	}
	if err := s.q.RecordSignInApproval(ctx, dbq.RecordSignInApprovalParams{
		TenantID: row.TenantID, ConnectionSetAt: row.ClientSecretSetAt, CheckedAt: s.Now(),
		Status: string(status), ClientID: clientID,
	}); err != nil {
		return fmt.Errorf("store the sign-in approval: %w", err)
	}
	return nil
}

func (s *Syncer) recordPasswordLifetime(ctx context.Context, row dbq.GetEntraTenantForSyncRow, pl azure.PasswordLifetime) error {
	params := dbq.RecordPasswordLifetimeParams{TenantID: row.TenantID, ConnectionSetAt: row.ClientSecretSetAt, Status: string(pl.Status)}
	if pl.Status == azure.PasswordLifetimeSet {
		if pl.Days < 0 || pl.Days > math.MaxInt32 {
			return fmt.Errorf("the app management policy's passwordLifetime %q is out of range", pl.MaxLifetime)
		}
		days := int32(pl.Days)
		params.MaxLifetime, params.Days = &pl.MaxLifetime, &days
	}
	if err := s.q.RecordPasswordLifetime(ctx, params); err != nil {
		return fmt.Errorf("store the password lifetime: %w", err)
	}
	return nil
}

// refetch reads each app registration a delta says changed. One that's
// gone by now counts as removed.
func (s *Syncer) refetch(ctx context.Context, tg azure.TenantGraph, d azure.Delta) ([]azure.Application, []uuid.UUID, error) {
	apps := make([]azure.Application, len(d.Changed))
	missing := make([]bool, len(d.Changed))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(ownerFetches)
	for i, changed := range d.Changed {
		g.Go(func() error {
			a, err := tg.Application(gctx, changed.ObjectID)
			if errors.Is(err, azure.ErrNotFound) {
				missing[i] = true
				return nil
			}
			if err != nil {
				return fmt.Errorf("read app registration %s: %w", changed.ObjectID, err)
			}
			apps[i] = a
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, nil, err
	}
	removed := d.Removed
	var found []azure.Application
	for i, a := range apps {
		if missing[i] {
			removed = append(removed, d.Changed[i].ObjectID)
			continue
		}
		found = append(found, a)
	}
	return found, removed, nil
}

// owners reads Entra owners, each list sorted: with all set, those of every
// app registration, in a few paged requests; otherwise only those of apps,
// one request each. An app registration in apps that the full listing
// missed, because it was created meanwhile, has its owners read on their
// own; one deleted meanwhile keeps none, and the next sync notices it's
// gone.
func (s *Syncer) owners(ctx context.Context, tg azure.TenantGraph, apps []azure.Application, everyApp bool) (map[uuid.UUID][]uuid.UUID, error) {
	all := map[uuid.UUID][]uuid.UUID{}
	if everyApp {
		var err error
		if all, err = tg.AllOwners(ctx); err != nil {
			return nil, fmt.Errorf("read Entra owners: %w", err)
		}
	}
	var missing []uuid.UUID
	for _, a := range apps {
		if _, ok := all[a.ObjectID]; !ok {
			missing = append(missing, a.ObjectID)
		}
	}
	got := make([][]uuid.UUID, len(missing))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(ownerFetches)
	for i, id := range missing {
		g.Go(func() error {
			o, err := tg.Owners(gctx, id)
			if err != nil && !errors.Is(err, azure.ErrNotFound) {
				return fmt.Errorf("read the Entra owners of app registration %s: %w", id, err)
			}
			got[i] = o
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	for i, id := range missing {
		all[id] = got[i]
	}
	for id, o := range all {
		all[id] = sortedOwners(o)
	}
	return all, nil
}

func sortedOwners(o []uuid.UUID) []uuid.UUID {
	if o == nil {
		return []uuid.UUID{}
	}
	slices.SortFunc(o, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return o
}

// removedWindowSecs is RemovedWindow, as the queries take it.
const removedWindowSecs = int32(RemovedWindow / time.Second)

// mirror writes one app registration, its client secrets and its
// certificates. It reports false if the Entra tenant is gone. With
// keepOwners, an app registration already mirrored keeps its Entra owners,
// and owners is used only for a new one. With secretsBefore, it drops only
// the client secrets that a was read without and that the mirror first had
// before then: a read can predate the write of a client secret Lookout just
// created. It never puts back a client secret Lookout removed from Entra
// within RemovedWindow, which a read can predate too, or which a lagging
// Graph replica can still list, and, with dropRemoved, drops one that got back
// in; a sync does that once for the whole tenant instead.
func mirror(ctx context.Context, q *dbq.Queries, tenantID uuid.UUID, a azure.Application, owners []uuid.UUID, keepOwners bool, secretsBefore *time.Time, dropRemoved bool) (bool, error) {
	if owners == nil {
		owners = []uuid.UUID{}
	}
	id, err := q.UpsertAppRegistration(ctx, dbq.UpsertAppRegistrationParams{
		EntraTenantID:    tenantID,
		ObjectID:         a.ObjectID,
		AppID:            a.AppID,
		DisplayName:      a.DisplayName,
		CreatedInEntraAt: a.CreatedAt,
		OwnerObjectIds:   owners,
		KeepOwners:       keepOwners,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("mirror app registration %s: %w", a.ObjectID, err)
	}

	keep := make([]uuid.UUID, 0, len(a.ClientSecrets))
	for _, cs := range a.ClientSecrets {
		keep = append(keep, cs.KeyID)
		if err := q.MirrorClientSecret(ctx, dbq.MirrorClientSecretParams{
			AppRegistrationID: id, KeyID: cs.KeyID, DisplayName: cs.DisplayName, Hint: cs.Hint, StartAt: cs.Start, EndAt: cs.End,
			RemovedWindowSecs: removedWindowSecs,
		}); err != nil {
			return false, fmt.Errorf("mirror client secret %s: %w", cs.KeyID, err)
		}
	}
	if _, err := q.DeleteClientSecretsExcept(ctx, dbq.DeleteClientSecretsExceptParams{AppRegistrationID: id, Keep: keep, MirroredBefore: secretsBefore}); err != nil {
		return false, fmt.Errorf("drop removed client secrets: %w", err)
	}
	if dropRemoved {
		if _, err := q.DropRemovedClientSecrets(ctx, dbq.DropRemovedClientSecretsParams{AppRegistrationID: id, RemovedWindowSecs: removedWindowSecs}); err != nil {
			return false, fmt.Errorf("drop client secrets Lookout removed from Entra: %w", err)
		}
	}

	keep = make([]uuid.UUID, 0, len(a.Certificates))
	for _, c := range a.Certificates {
		keep = append(keep, c.KeyID)
		if err := q.UpsertCertificate(ctx, dbq.UpsertCertificateParams{
			AppRegistrationID: id, KeyID: c.KeyID, DisplayName: c.DisplayName, EndAt: c.End,
		}); err != nil {
			return false, fmt.Errorf("mirror certificate %s: %w", c.KeyID, err)
		}
	}
	if _, err := q.DeleteCertificatesExcept(ctx, dbq.DeleteCertificatesExceptParams{AppRegistrationID: id, Keep: keep}); err != nil {
		return false, fmt.Errorf("drop removed certificates: %w", err)
	}
	return true, nil
}
