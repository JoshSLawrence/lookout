package entra

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// Re-reading client secrets.
const (
	// RereadGrace is how long before a re-read began a client secret must
	// have been first mirrored for the re-read to drop it. A live read can
	// lag the write that created a client secret, such as a rotation's, by
	// a little; the next sync or re-read looks again.
	RereadGrace = 10 * time.Minute
	// rereadBatch is how many app registrations a re-read reads before it
	// writes what it found, in one transaction.
	rereadBatch = 100
	// rereadSyncPoll is how often a re-read tries to write again while a
	// sync of the same Entra tenant is running, and rereadSyncWait how long
	// it waits in all before it gives up, leaving that sync to reconcile.
	rereadSyncPoll = 2 * time.Second
	rereadSyncWait = time.Minute
)

// errSyncing means a sync of the Entra tenant is running.
var errSyncing = errors.New("a sync of the Entra tenant is running")

// errSyncBusy means a sync of the Entra tenant ran throughout
// rereadSyncWait, so a batch wasn't written.
var errSyncBusy = errors.New("a sync of the Entra tenant ran throughout the wait")

// RereadResult is what one re-read of an Entra tenant's client secrets did.
type RereadResult struct {
	// Read counts the app registrations read; Failed those Graph wouldn't
	// answer for, and NotFound those Graph said it doesn't have, which the
	// next re-read tries again.
	Read, Failed, NotFound int
	// Removed counts the client secrets dropped from the mirror because
	// Entra no longer has them.
	Removed int
	// SyncBusy means a sync of the Entra tenant ran throughout
	// rereadSyncWait, so the re-read stopped and wrote no more: that sync
	// reconciles the Rotation bindings when it finishes, and the next
	// cleanup run re-reads.
	SyncBusy bool
	// Live is what Graph said of each app registration it read, for the
	// orphan sweep that follows, so it needn't read them again.
	Live []LiveClientSecrets
}

// LiveClientSecrets are an app registration's client secrets, as a re-read
// read them live from Graph.
type LiveClientSecrets struct {
	AppRegistrationID uuid.UUID
	ClientSecrets     []azure.ClientSecret
}

// rereadOutcome is what Graph said of one app registration: its client
// secrets' key IDs, that it doesn't have it, or why it couldn't be read.
// ready is false if it wasn't read at all.
type rereadOutcome struct {
	row      dbq.ListAppRegistrationsWithBindingsRow
	secrets  []azure.ClientSecret
	notFound bool
	err      error
	ready    bool
}

// RereadClientSecrets reads live from Graph each of the Entra tenant's app
// registrations that has a Rotation binding, one request each, and drops
// from the mirror the client secrets Entra no longer has. Delta queries can miss a deleted client
// secret, so this lets Reconcile find a Broken binding without waiting for
// the nightly full sync. It adds nothing to the mirror: a client secret
// created outside Lookout is reported by delta sync, and a read that lags a
// cleanup's removePassword would bring back the client secret it deleted.
// Nor does it mark an app registration deleted in Entra when Graph says it
// doesn't have it: a lagging replica or a passing 404 would pause its
// bindings and send a false Deleted in Entra, which no delta would undo
// until the nightly full sync. Syncs find deletions, which delta queries
// report; the re-read only logs and counts it, and reads it again next
// time.
//
// It reads as a sync does, ownerFetches at a time, in batches of
// rereadBatch. Graph failing for one app registration is logged and
// counted, and the rest are still read, unless the Entra connection itself
// is failing. It writes each batch with the Entra tenant's row locked, and
// only while no sync of the tenant is running, waiting up to
// rereadSyncWait for one to finish: so a sync that read Entra before the
// re-read never writes after it and brings back what it dropped, which
// would clear a Broken binding and break it again. If the sync runs on,
// the re-read stops without an error (SyncBusy). A sync that runs entirely
// between the re-read's Graph reads and its write is harmless, since the
// re-read only drops client secrets older than RereadGrace that Entra no
// longer has. Running it again changes nothing more.
func (s *Syncer) RereadClientSecrets(ctx context.Context, tenantID uuid.UUID) (RereadResult, error) {
	var res RereadResult
	t, err := s.q.GetEntraTenantCredentials(ctx, tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("read the Entra tenant: %w", err)
	}
	creds, err := OpenCredentials(s.q, s.keys, t.TenantID, t.ClientID, t.ClientSecretKeyVersion, t.ClientSecretCiphertext)
	if err != nil {
		return res, err
	}
	tg := s.graph.Tenant(creds)
	log := s.log.With("tenant_id", tenantID)

	var after uuid.UUID
	for {
		batch, err := s.q.ListAppRegistrationsWithBindings(ctx, dbq.ListAppRegistrationsWithBindingsParams{
			EntraTenantID: tenantID, After: after, MaxRows: rereadBatch,
		})
		if err != nil {
			return res, fmt.Errorf("list the app registrations with a Rotation binding: %w", err)
		}
		if len(batch) == 0 {
			break
		}
		after = batch[len(batch)-1].ID

		outcomes, connErr := readBatch(ctx, tg, batch)
		for _, o := range outcomes {
			switch {
			case !o.ready:
			case o.notFound:
				res.NotFound++
				log.InfoContext(ctx, "Graph didn't find an app registration with a Rotation binding: left to sync, which reports deletions",
					"app_registration_id", o.row.ID, "object_id", o.row.ObjectID)
			case o.err != nil:
				res.Failed++
				log.WarnContext(ctx, "couldn't re-read an app registration's client secrets",
					"app_registration_id", o.row.ID, "object_id", o.row.ObjectID, "error", o.err)
			default:
				res.Read++
				res.Live = append(res.Live, LiveClientSecrets{AppRegistrationID: o.row.ID, ClientSecrets: o.secrets})
			}
		}
		removed, err := s.writeReread(ctx, tenantID, outcomes)
		if errors.Is(err, errSyncBusy) {
			res.SyncBusy = true
			log.InfoContext(ctx, "a sync of the Entra tenant ran throughout a re-read's wait: it reconciles when it finishes, and the next cleanup run re-reads",
				"wait", s.syncWait())
			return res, nil
		}
		if err != nil {
			return res, err
		}
		res.Removed += removed
		if connErr != nil {
			return res, fmt.Errorf("re-read client secrets: %w", connErr)
		}
		if len(batch) < rereadBatch {
			break
		}
	}
	if res.Removed > 0 {
		log.InfoContext(ctx, "a re-read found client secrets gone from Entra that the mirror still had",
			"removed_client_secrets", res.Removed)
	}
	return res, nil
}

// readBatch reads a batch of app registrations from Graph, ownerFetches at
// a time. A failure for one is its outcome's; a failure of the Entra
// connection itself, which every other read would meet too, stops the
// batch and is returned. Outcomes not ready weren't read.
func readBatch(ctx context.Context, tg azure.TenantGraph, batch []dbq.ListAppRegistrationsWithBindingsRow) ([]rereadOutcome, error) {
	outcomes := make([]rereadOutcome, len(batch))
	gctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var g errgroup.Group
	g.SetLimit(ownerFetches)
	for i, row := range batch {
		outcomes[i].row = row
		if gctx.Err() != nil {
			break
		}
		g.Go(func() error {
			outcomes[i] = readOne(ctx, gctx, cancel, tg, row)
			return nil
		})
	}
	_ = g.Wait()
	if err := ctx.Err(); err != nil {
		return outcomes, err
	}
	return outcomes, context.Cause(gctx)
}

// readOne reads one app registration with gctx, which stop ends when the
// Entra connection itself is failing. One that stop ended, rather than
// ctx, the job's own, wasn't read.
func readOne(ctx, gctx context.Context, stop context.CancelCauseFunc, tg azure.TenantGraph, row dbq.ListAppRegistrationsWithBindingsRow) rereadOutcome {
	o := rereadOutcome{row: row}
	if gctx.Err() != nil {
		return o
	}
	a, err := tg.Application(gctx, row.ObjectID)
	if gctx.Err() != nil && ctx.Err() == nil {
		return o
	}
	o.ready = true
	switch {
	case errors.Is(err, azure.ErrNotFound):
		o.notFound = true
	case err != nil:
		o.err = err
		if connectionFailing(err) {
			stop(err)
		}
	default:
		o.secrets = a.ClientSecrets
	}
	return o
}

// connectionFailing reports whether err means the Entra connection itself
// doesn't work, rather than Graph failing for one app registration: Entra
// won't give it a token, or it may not read app registrations at all,
// which it's granted for the whole Entra tenant or not at all.
func connectionFailing(err error) bool {
	switch azure.ProblemOf(err) {
	case azure.ProblemInvalidSecret, azure.ProblemSecretPropagating, azure.ProblemSecretExpired, azure.ProblemTenantNotFound, azure.ProblemAppNotFound,
		azure.ProblemConsentMissing:
		return true
	}
	return false
}

// writeReread writes what a batch of reads found, once no sync of the Entra
// tenant is running, and returns how many client secrets it dropped. It
// fails with errSyncBusy if a sync runs throughout rereadSyncWait.
func (s *Syncer) writeReread(ctx context.Context, tenantID uuid.UUID, outcomes []rereadOutcome) (removed int, err error) {
	giveUp := time.After(s.syncWait())
	for {
		removed = 0
		err = inTx(ctx, s.pool, s.q, func(q *dbq.Queries) error {
			syncing, err := q.LockEntraTenantForReread(ctx, dbq.LockEntraTenantForRereadParams{
				TenantID: tenantID, StaleSecs: int32(SyncTimeout / time.Second),
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return errTenantGone
			}
			if err != nil {
				return fmt.Errorf("lock the Entra tenant: %w", err)
			}
			if syncing {
				return errSyncing
			}
			for _, o := range outcomes {
				if !o.ready || o.notFound || o.err != nil {
					continue
				}
				keep := make([]uuid.UUID, 0, len(o.secrets))
				for _, cs := range o.secrets {
					keep = append(keep, cs.KeyID)
				}
				keys, err := q.DropClientSecretsGoneFromEntra(ctx, dbq.DropClientSecretsGoneFromEntraParams{
					AppRegistrationID: o.row.ID, Keep: keep, MirroredBefore: o.row.ReadStartedAt.Add(-RereadGrace),
				})
				if err != nil {
					return fmt.Errorf("drop the client secrets gone from Entra: %w", err)
				}
				for _, k := range keys {
					s.log.InfoContext(ctx, "a re-read found a client secret gone from Entra",
						"tenant_id", tenantID, "app_registration_id", o.row.ID, "key_id", k)
				}
				removed += len(keys)
				// Broken detection counts this read, even while the Entra
				// tenant's syncs fail.
				if err := q.RecordClientSecretsReread(ctx, dbq.RecordClientSecretsRereadParams{
					ID: o.row.ID, ReadStartedAt: o.row.ReadStartedAt,
				}); err != nil {
					return fmt.Errorf("record the re-read of the app registration: %w", err)
				}
			}
			return nil
		})
		switch {
		case errors.Is(err, errTenantGone):
			return 0, nil
		case !errors.Is(err, errSyncing):
			return removed, err
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-giveUp:
			return 0, errSyncBusy
		case <-time.After(rereadSyncPoll):
		}
	}
}

// syncWait is how long a re-read waits for a running sync.
func (s *Syncer) syncWait() time.Duration {
	if s.RereadSyncWait > 0 {
		return s.RereadSyncWait
	}
	return rereadSyncWait
}
