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
}

// SweepOrphans looks for orphaned client secrets on the Entra tenant's app
// registrations: for each addPassword attempt of this deployment, made
// more than orphans.MinAge ago, that never resolved, the client secret it
// created (orphans.Attempt.Created), if Lookout doesn't track it and no
// other attempt created it. A client secret with no such attempt is never
// one, whatever its name: another deployment's, a person's, or one a
// released Rotation binding tracked, whose attempt resolved. It reads the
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
		EntraTenantID: tenantID, MadeBefore: now.Add(-orphans.MinAge),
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
	creds, err := entra.OpenCredentials(r.keys, t.TenantID, t.ClientID, t.ClientSecretKeyVersion, t.ClientSecretCiphertext)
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
		s, ok := orphans.Match(a, live, append(orphans.Excluded(a.ID, target.Tracked, keys), matched...))
		if !ok {
			continue
		}
		matched = append(matched, s.KeyID)
		r.sweepOrphan(ctx, log.With("key_id", s.KeyID, "attempt_id", a.ID), tg, target, a, s, handling, res)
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
	still := false
	err := inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
		still = false
		ok, err := stillOrphaned(ctx, q, target.ID, a.ID, s.KeyID)
		if err != nil || !ok {
			return err
		}
		still = true
		if deleting {
			// Claimed: no rotation can track it as its attempt's meanwhile.
			return q.ResolveAttempt(ctx, dbq.ResolveAttemptParams{ID: a.ID, KeyID: &s.KeyID})
		}
		return recordFound(ctx, tx, q, r.recorder, a.ID, o, handling)
	})
	switch {
	case err != nil:
		res.Failed++
		log.WarnContext(ctx, "couldn't check or record an orphaned client secret", "error", err)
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
		if err := inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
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
	rerr := inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := q.ReopenAttempt(ctx, dbq.ReopenAttemptParams{ID: a.ID, KeyID: &s.KeyID}); err != nil {
			return fmt.Errorf("reopen the attempt: %w", err)
		}
		if temporary {
			return nil
		}
		return recordFound(ctx, tx, q, r.recorder, a.ID, o, handling)
	})
	switch {
	case rerr != nil:
		res.Failed++
		log.WarnContext(ctx, "couldn't record that Entra didn't delete an orphaned client secret", "error", rerr, "graph_error", err)
	case temporary:
		// It may pass: the next cleanup run tries again.
		res.Failed++
		log.WarnContext(ctx, "couldn't delete an orphaned client secret from Entra this time", "error", err)
	default:
		res.Reported++
		log.WarnContext(ctx, "Entra refused to delete an orphaned client secret; recorded it as orphaned", "error", err)
	}
}

// stillOrphaned locks attempt id, in q's transaction, and reports whether
// it still hasn't resolved, and key, on app registration appID, is still
// neither tracked by Lookout nor another attempt's: so the sweep never acts
// on a client secret a rotation, a self-rotation or a release has since
// changed the standing of.
func stillOrphaned(ctx context.Context, q *dbq.Queries, appID, id, key uuid.UUID) (bool, error) {
	a, err := q.LockAttempt(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lock the attempt: %w", err)
	}
	if a.ResolvedAt != nil || (a.KeyID != nil && *a.KeyID != key) {
		return false, nil
	}
	targets, err := q.ListOrphanSweepTargets(ctx, []uuid.UUID{appID})
	if err != nil {
		return false, fmt.Errorf("list the tracked client secrets: %w", err)
	}
	if len(targets) == 0 {
		return false, nil
	}
	keys, err := q.ListAttemptKeys(ctx, appID)
	if err != nil {
		return false, fmt.Errorf("list the client secrets attempts created: %w", err)
	}
	return !slices.Contains(orphans.Excluded(id, targets[0].Tracked, keys), key), nil
}

// recordFound records o, the orphan attempt id left, as found and left in
// Entra (orphans.Found), with its attempt pointing at it.
func recordFound(ctx context.Context, tx pgx.Tx, q *dbq.Queries, rec Recorder, id uuid.UUID, o orphans.Orphan, h orphans.Handling) error {
	if err := q.MarkAttemptOrphan(ctx, dbq.MarkAttemptOrphanParams{ID: id, KeyID: &o.Secret.KeyID}); err != nil {
		return fmt.Errorf("record the attempt's orphan: %w", err)
	}
	return orphans.Found(ctx, tx, q, rec, o, h)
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
