package bindings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
// registrations that have a Rotation binding, from what a re-read just read
// of them live (live), and on the connections' own app registrations in it,
// which it reads live itself. A client secret is orphaned when its display
// name follows Lookout's naming pattern, Lookout doesn't track it, and it's
// more than orphans.MinAge old, and not older than the app registration's
// Rotation bindings (orphans.Orphaned). A connection's app registration is
// swept only while each of its connections' self-rotations knows which
// client secret is the stored one, so the stored one never looks
// untracked.
//
// The Organization's Orphan handling decides what's done with each one:
// under Delete it's deleted from Entra (orphans.Deleted), if Lookout may
// write to the app registration; under Report only, or while Entra won't
// delete it, it's recorded and left (orphans.Found). A Graph failure that
// may pass, such as a timeout or throttling, changes nothing: the next
// cleanup run tries again. It also forgets the orphaned client secrets
// that are gone from Entra. Running it again changes nothing more, and
// emails no one again.
func (r *Rotator) SweepOrphans(ctx context.Context, tenantID uuid.UUID, live []entra.LiveClientSecrets) (SweepResult, error) {
	var res SweepResult
	log := r.log.With("tenant_id", tenantID)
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
	conns, err := r.q.ListConnectionAppRegistrations(ctx, tenantID)
	if err != nil {
		return res, fmt.Errorf("list the connections' app registrations: %w", err)
	}
	for _, c := range conns {
		if _, ok := secrets[c.ID]; ok {
			continue
		}
		app, err := tg.Application(ctx, c.ObjectID)
		if err != nil {
			// Including a 404, which a sync, not a sweep, acts on.
			res.Failed++
			log.WarnContext(ctx, "couldn't read a connection's app registration to sweep it for orphaned client secrets",
				"app_registration_id", c.ID, "error", err)
			continue
		}
		secrets[c.ID] = app.ClientSecrets
	}
	if len(secrets) == 0 {
		return res, nil
	}

	ids := make([]uuid.UUID, 0, len(secrets))
	for id := range secrets {
		ids = append(ids, id)
	}
	targets, err := r.q.ListOrphanSweepTargets(ctx, ids)
	if err != nil {
		return res, fmt.Errorf("list what an orphan sweep needs to know: %w", err)
	}
	now := r.Now().UTC()
	for _, target := range targets {
		r.sweepOne(ctx, log.With("app_registration_id", target.ID), tg, target, secrets[target.ID], now, &res)
	}
	if res.Deleted > 0 || res.Reported > 0 {
		log.InfoContext(ctx, "swept the Entra tenant for orphaned client secrets", "deleted", res.Deleted, "reported", res.Reported, "failed", res.Failed)
	}
	return res, nil
}

// sweepOne sweeps one app registration, whose client secrets Graph lists
// now as live.
func (r *Rotator) sweepOne(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, target dbq.ListOrphanSweepTargetsRow,
	live []azure.ClientSecret, now time.Time, res *SweepResult,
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
	if target.Connection && !target.SelfRotationSettled {
		log.DebugContext(ctx, "not sweeping a connection's app registration: its self-rotation doesn't know which client secret is the stored one")
		return
	}
	handling := orphans.Handling(target.OrphanHandling)
	for _, s := range live {
		if !orphans.Orphaned(s, target.Tracked, target.BoundSince, now) {
			continue
		}
		o := r.sweptOrphan(target, s)
		log := log.With("key_id", s.KeyID)
		if handling == orphans.Delete && target.WriteAccess {
			err := tg.RemovePassword(ctx, target.ObjectID, s.KeyID)
			if err == nil {
				if err := inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
					return orphans.Deleted(ctx, tx, q, r.recorder, o)
				}); err != nil {
					log.WarnContext(ctx, "couldn't record the deletion of an orphaned client secret", "error", err)
				}
				res.Deleted++
				log.InfoContext(ctx, "deleted an orphaned client secret from Entra")
				continue
			}
			if azure.Temporary(err) {
				// It may pass: the next cleanup run tries again.
				res.Failed++
				log.WarnContext(ctx, "couldn't delete an orphaned client secret from Entra this time", "error", err)
				continue
			}
			log.WarnContext(ctx, "Entra refused to delete an orphaned client secret; recording it as orphaned", "error", err)
		}
		if err := inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
			return orphans.Found(ctx, tx, q, r.recorder, o, handling)
		}); err != nil {
			res.Failed++
			log.WarnContext(ctx, "couldn't record an orphaned client secret", "error", err)
			continue
		}
		res.Reported++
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
