package bindings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/expiredcleanup"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
)

// SweepResult is what one orphan sweep of an Entra tenant did.
type SweepResult struct {
	// Deleted counts the orphaned client secrets deleted from Entra, and
	// Reported those found and left there, under Report only or because
	// Entra wouldn't delete them. A client secret found again counts
	// again.
	Deleted, Reported int
	// Failed counts the app registrations that couldn't be swept, or the
	// orphaned client secrets that couldn't be deleted this time, which the
	// next cleanup run tries again.
	Failed int
	// Ambiguous counts the attempts whose display name several client
	// secrets have, which the sweep leaves alone.
	Ambiguous int
}

// SweepOrphans looks for orphaned client secrets on the Entra tenant's app
// registrations: for each addPassword attempt of this deployment, made
// more than orphans.MinAge ago by the database's clock, that never
// resolved, the one client secret with its exact display name, which names
// that attempt, if Lookout doesn't track it and no other attempt created
// it (orphans.Match). A client secret with no such attempt is never one:
// another deployment's, a person's, or one a released Rotation binding
// tracked, whose attempt resolved. If several have an attempt's display
// name, it acts on none of them (orphans.Ambiguous). It reads the
// client secrets from what a re-read just read of them live (live), and
// reads Graph only for the app registrations the re-read didn't.
//
// The Organization's Orphan handling decides what's done with each one:
// under Delete it's deleted from Entra (orphans.Deleted), if Lookout may
// write to the app registration; under Report only, or while Entra won't
// delete it, it's recorded and left (orphans.Found). Each is checked again,
// with its attempt locked, just before. A Graph failure that may pass, such
// as a timeout or throttling, changes nothing: the next cleanup run tries
// again. It also forgets the orphaned client secrets that are gone from
// Entra. Running it again changes nothing more, and emails no one again.
func (r *Rotator) SweepOrphans(ctx context.Context, tenantID uuid.UUID, live []entra.LiveClientSecrets) (SweepResult, error) {
	var res SweepResult
	log := r.log.With("tenant_id", tenantID)
	now := r.Now().UTC()
	attempts, err := r.q.ListUnresolvedAttempts(ctx, dbq.ListUnresolvedAttemptsParams{
		EntraTenantID: tenantID, MinAgeSecs: int32(orphans.MinAge / time.Second),
	})
	if err != nil {
		return res, fmt.Errorf("list the attempts that never resolved: %w", err)
	}
	if len(attempts) == 0 {
		return res, nil
	}
	t, err := r.q.GetEntraTenantCredentials(ctx, tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("read the Entra tenant: %w", err)
	}
	creds, err := entra.OpenCredentials(r.q, r.keys, t.TenantID, t.ClientID, t.ClientSecretKeyVersion, t.ClientSecretCiphertext)
	if err != nil {
		return res, fmt.Errorf("open the Entra connection: %w", err)
	}
	tg := r.graph.Tenant(creds)

	secrets := map[uuid.UUID][]azure.ClientSecret{}
	for _, l := range live {
		secrets[l.AppRegistrationID] = l.ClientSecrets
	}
	byApp := map[uuid.UUID][]dbq.ListUnresolvedAttemptsRow{}
	var ids []uuid.UUID
	for _, a := range attempts {
		if _, ok := byApp[a.AppRegistrationID]; !ok {
			ids = append(ids, a.AppRegistrationID)
		}
		byApp[a.AppRegistrationID] = append(byApp[a.AppRegistrationID], a)
	}
	targets, err := r.q.ListOrphanSweepTargets(ctx, ids)
	if err != nil {
		return res, fmt.Errorf("list what an orphan sweep needs to know: %w", err)
	}
	for _, target := range targets {
		log := log.With("app_registration_id", target.ID)
		ls, ok := secrets[target.ID]
		if !ok {
			app, err := tg.Application(ctx, target.ObjectID)
			if err != nil {
				// Including a 404, which a sync, not a sweep, acts on.
				res.Failed++
				log.WarnContext(ctx, "couldn't read an app registration to sweep it for orphaned client secrets", "error", err)
				continue
			}
			ls = app.ClientSecrets
		}
		r.sweepOne(ctx, log, tg, target, byApp[target.ID], ls, now, &res)
	}
	if res.Deleted > 0 || res.Reported > 0 {
		log.InfoContext(ctx, "swept the Entra tenant for orphaned client secrets", "deleted", res.Deleted, "reported", res.Reported, "failed", res.Failed)
	}
	return res, nil
}

// sweepOne sweeps one app registration, whose client secrets Graph lists
// now as live, for the client secrets of its unresolved attempts.
func (r *Rotator) sweepOne(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, target dbq.ListOrphanSweepTargetsRow,
	attempts []dbq.ListUnresolvedAttemptsRow, live []azure.ClientSecret, now time.Time, res *SweepResult,
) {
	keep := make([]uuid.UUID, len(live))
	for i, s := range live {
		keep[i] = s.KeyID
	}
	// A rotation that found one may have read a replica the sweep's read
	// lags, so only one found a while ago is forgotten.
	if err := r.q.ForgetOrphansGoneFromEntra(ctx, dbq.ForgetOrphansGoneFromEntraParams{
		AppRegistrationID: target.ID, Keep: keep, FoundBefore: now.Add(-entra.RereadGrace),
	}); err != nil {
		res.Failed++
		log.WarnContext(ctx, "couldn't forget the orphaned client secrets gone from Entra", "error", err)
		return
	}
	if err := r.q.ResolveAttemptsGoneFromEntra(ctx, dbq.ResolveAttemptsGoneFromEntraParams{AppRegistrationID: target.ID, Keep: keep}); err != nil {
		res.Failed++
		log.WarnContext(ctx, "couldn't resolve the attempts whose orphans are gone from Entra", "error", err)
		return
	}
	keys, err := r.q.ListAttemptKeys(ctx, target.ID)
	if err != nil {
		res.Failed++
		log.WarnContext(ctx, "couldn't list the client secrets attempts created", "error", err)
		return
	}
	handling := orphans.Handling(target.OrphanHandling)
	var matched []uuid.UUID
	for _, row := range attempts {
		a := orphans.Attempt{ID: row.ID, DisplayName: row.DisplayName, End: row.EndAt, CreatedAt: row.CreatedAt, KeyID: row.KeyID}
		found := orphans.Match(a, live, append(orphans.Excluded(a.ID, target.Tracked, keys), matched...))
		for _, f := range found {
			matched = append(matched, f.KeyID)
		}
		switch {
		case len(found) == 1:
			r.sweepOrphan(ctx, log.With("key_id", found[0].KeyID, "attempt_id", a.ID), tg, target, a, found[0], handling, res)
		case len(found) > 1:
			res.Ambiguous++
			log.WarnContext(ctx, "several client secrets have an attempt's display name, so Lookout can't tell which it created, and leaves them all",
				"attempt_id", a.ID, "client_secrets", len(found))
			if err := r.inOrgTx(ctx, target.OrganizationID, func(_ pgx.Tx, q *dbq.Queries) error {
				return orphans.Ambiguous(ctx, q, a.ID, r.sweptOrphan(target, found[0]), found)
			}); err != nil {
				res.Failed++
				log.WarnContext(ctx, "couldn't record an ambiguous attempt", "attempt_id", a.ID, "error", err)
			}
		}
	}
}

// sweepOrphan deletes or records s, the client secret attempt a created on
// target, as handling says, once a transaction holding a's row has checked
// that a still hasn't resolved and Lookout still doesn't track s.
func (r *Rotator) sweepOrphan(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, target dbq.ListOrphanSweepTargetsRow,
	a orphans.Attempt, s azure.ClientSecret, handling orphans.Handling, res *SweepResult,
) {
	o := r.sweptOrphan(target, s)
	deleting := handling == orphans.Delete && target.WriteAccess
	still, busy := false, false
	err := r.inOrgTx(ctx, target.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
		still, busy = false, false
		ok, err := orphans.Still(ctx, q, target.ID, a.ID, s.KeyID)
		if err != nil || !ok {
			return err
		}
		if deleting {
			// Not while a cleanup of Expired client secrets holds it, and
			// none takes it once the sweep has (package expiredcleanup).
			if err := expiredcleanup.Yield(ctx, q, target.ID, &s.KeyID); errors.Is(err, expiredcleanup.ErrRunning) {
				busy = true
				return nil
			} else if err != nil {
				return err
			}
		}
		still = true
		if deleting {
			// Claimed: no rotation can track it as its attempt's meanwhile.
			_, err := q.ResolveAttempt(ctx, dbq.ResolveAttemptParams{ID: a.ID, KeyID: &s.KeyID})
			return err
		}
		return orphans.RecordFound(ctx, tx, q, r.recorder, a.ID, o, handling)
	})
	switch {
	case err != nil:
		res.Failed++
		log.WarnContext(ctx, "couldn't check or record an orphaned client secret", "error", err)
		return
	case busy:
		log.InfoContext(ctx, "a cleanup of expired client secrets holds an orphaned client secret the sweep found: the next sweep looks again")
		return
	case !still:
		log.InfoContext(ctx, "a client secret the sweep found orphaned no longer is: its attempt resolved, or Lookout tracks it")
		return
	case !deleting:
		res.Reported++
		return
	}

	err = tg.RemovePassword(ctx, target.ObjectID, s.KeyID)
	if err == nil {
		if err := r.inOrgTx(ctx, target.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
			return orphans.Deleted(ctx, tx, q, r.recorder, o)
		}); err != nil {
			log.WarnContext(ctx, "couldn't record the deletion of an orphaned client secret", "error", err)
		}
		res.Deleted++
		log.InfoContext(ctx, "deleted an orphaned client secret from Entra")
		return
	}
	if app, readErr := tg.Application(ctx, target.ObjectID); readErr == nil &&
		!slices.ContainsFunc(app.ClientSecrets, func(c azure.ClientSecret) bool { return c.KeyID == s.KeyID }) {
		// Gone since the read, by someone else's hand: nothing to report.
		if err := r.q.ForgetOrphan(ctx, dbq.ForgetOrphanParams{AppRegistrationID: target.ID, KeyID: s.KeyID}); err != nil {
			log.WarnContext(ctx, "couldn't forget an orphaned client secret gone from Entra", "error", err)
		}
		log.InfoContext(ctx, "an orphaned client secret was gone from Entra before the sweep deleted it")
		return
	}
	temporary := azure.Temporary(err)
	gone := false
	rerr := r.inOrgTx(ctx, target.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
		n, err := q.ReopenAttempt(ctx, dbq.ReopenAttemptParams{ID: a.ID, KeyID: &s.KeyID})
		if err != nil {
			return fmt.Errorf("reopen the attempt: %w", err)
		}
		// The attempt is gone since the sweep claimed it (its app
		// registration was removed, or it was purged): there's nothing to
		// record the orphan against.
		gone = n == 0
		if gone || temporary {
			return nil
		}
		return orphans.RecordFound(ctx, tx, q, r.recorder, a.ID, o, handling)
	})
	switch {
	case rerr != nil:
		res.Failed++
		log.WarnContext(ctx, "couldn't record that Entra didn't delete an orphaned client secret", "error", rerr, "graph_error", err)
	case gone:
		log.InfoContext(ctx, "Entra didn't delete an orphaned client secret, and its attempt is gone (its app registration was removed, or it was purged): nothing to record",
			"graph_error", err)
	case temporary:
		// It may pass: the next cleanup run tries again.
		res.Failed++
		log.WarnContext(ctx, "couldn't delete an orphaned client secret from Entra this time", "error", err)
	default:
		res.Reported++
		log.WarnContext(ctx, "Entra refused to delete an orphaned client secret; recorded it as orphaned", "error", err)
	}
}

// sweptOrphan is s, an orphaned client secret the sweep found on target.
func (r *Rotator) sweptOrphan(target dbq.ListOrphanSweepTargetsRow, s azure.ClientSecret) orphans.Orphan {
	o := orphans.Orphan{
		OrganizationID: target.OrganizationID, OrganizationName: target.OrganizationName,
		AppRegistrationID: target.ID, AppID: target.AppID, EntraTenantID: target.EntraTenantID,
		AppRegistrationName: target.DisplayName, TeamID: target.TeamID, TeamName: deref(target.TeamName),
		Connection: target.Connection, ExtraRecipients: target.ExtraRecipients, Secret: s,
		FoundBy: orphans.FoundBySweep,
	}
	if r.baseURL != "" {
		o.AppRegistrationURL = r.baseURL + "/o/" + target.OrganizationSlug + "/app-registrations/" + target.ID.String()
	}
	return o
}
