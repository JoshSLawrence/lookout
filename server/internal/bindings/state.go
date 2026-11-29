package bindings

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// Binding states, as the state column derives them (see the package
// documentation).
const (
	StateActive  = "active"
	StateFailing = "failing"
	StateBroken  = "broken"
	StatePaused  = "paused"
)

// BrokenGrace is how long after a binding begins to manage its current
// client secret a sync, or a re-read of its app registration, must start
// before that client secret's absence makes the binding broken. A sync
// that read Entra just before a rotation
// and wrote just after it, or a Graph read that lags the rotation's write,
// misses a new client secret briefly; the next sync finds it.
const BrokenGrace = 10 * time.Minute

// Reconcile brings the states of the bindings on one Entra tenant's app
// registrations in line with Lookout's mirror of it, as each sync of the
// tenant, and each cleanup run's re-read of its client secrets (Reread),
// leaves it. As the system, with an audit entry for each change:
//
//   - It pauses the bindings of an app registration deleted in Entra, and
//     emits one Deleted in Entra to their recipients.
//   - It resumes the paused bindings of one restored in Entra.
//   - It marks broken each binding whose current client secret the mirror
//     no longer has, once the latest sync, which succeeded, or a re-read
//     of its app registration started BrokenGrace after the binding began
//     to manage it, and Graph, read live, confirms it's gone, and emits
//     Broken binding to its recipients.
//   - It clears broken from each binding whose current client secret is in
//     the mirror again.
//
// It reads Graph first, holding no lock. Then it locks the Organization
// for key share and the bindings, as a rotation recording its outcome
// does, so the two never deadlock and it never changes a binding mid-way
// through recording one.
func (r *Rotator) Reconcile(ctx context.Context, tenantID uuid.UUID) error {
	confirmed, err := r.confirmBroken(ctx, tenantID)
	if err != nil {
		return err
	}
	var paused, resumed, broken, recovered int
	err = inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
		paused, resumed, broken, recovered = 0, 0, 0, 0
		orgID, err := q.GetEntraTenantOrganization(ctx, tenantID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the Entra tenant: %w", err)
		}
		if err := q.LockOrganizationForKeyShare(ctx, orgID); err != nil {
			return fmt.Errorf("lock the Organization: %w", err)
		}
		ids, err := q.LockBindingsOfTenant(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("lock the Entra tenant's Rotation bindings: %w", err)
		}
		if len(ids) == 0 {
			return nil
		}

		pausedRows, err := q.PauseBindingsOfDeletedApps(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("pause the bindings of app registrations deleted in Entra: %w", err)
		}
		paused = len(pausedRows)
		byApp := map[uuid.UUID][]uuid.UUID{}
		var apps []uuid.UUID
		for _, p := range pausedRows {
			if _, ok := byApp[p.AppRegistrationID]; !ok {
				apps = append(apps, p.AppRegistrationID)
			}
			byApp[p.AppRegistrationID] = append(byApp[p.AppRegistrationID], p.ID)
		}
		for _, app := range apps {
			if err := r.recordPaused(ctx, tx, q, byApp[app]); err != nil {
				return err
			}
		}

		resumedRows, err := q.ResumeBindingsOfRestoredApps(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("resume the bindings of app registrations restored in Entra: %w", err)
		}
		resumed = len(resumedRows)
		for _, b := range resumedRows {
			row, err := r.reload(ctx, q, b.ID)
			if err != nil {
				return err
			}
			if err := audit.Record(ctx, q, audit.Entry{
				Organization: &row.OrganizationID, Actor: audit.System(), Action: audit.BindingResumed,
				TargetType: audit.TargetRotationBinding, TargetID: row.ID.String(), Details: rowDetails(row),
				Related: rowRelated(row),
			}); err != nil {
				return err
			}
		}

		recoveredRows, err := q.ClearRecoveredBindings(ctx, tenantID)
		if err != nil {
			return fmt.Errorf("clear recovered bindings: %w", err)
		}
		recovered = len(recoveredRows)
		for _, b := range recoveredRows {
			row, err := r.reload(ctx, q, b.ID)
			if err != nil {
				return err
			}
			d := rowDetails(row)
			d["currentKeyId"] = b.KeyID.String()
			if err := audit.Record(ctx, q, audit.Entry{
				Organization: &row.OrganizationID, Actor: audit.System(), Action: audit.BindingRecovered,
				TargetType: audit.TargetRotationBinding, TargetID: row.ID.String(), Details: d,
				Related: rowRelated(row),
			}); err != nil {
				return err
			}
		}

		if len(confirmed) == 0 {
			return nil
		}
		ids, keys := make([]uuid.UUID, len(confirmed)), make([]uuid.UUID, len(confirmed))
		for i, c := range confirmed {
			ids[i], keys[i] = c.ID, c.KeyID
		}
		brokenRows, err := q.MarkBrokenBindings(ctx, dbq.MarkBrokenBindingsParams{
			Ids: ids, KeyIds: keys, LeaseSecs: LeaseSecs(r.propagationWait),
		})
		if err != nil {
			return fmt.Errorf("mark broken bindings: %w", err)
		}
		broken = len(brokenRows)
		for _, b := range brokenRows {
			if err := r.recordBroken(ctx, tx, q, b.ID, b.KeyID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if paused+resumed+broken+recovered > 0 {
		r.log.InfoContext(ctx, "reconciled Rotation binding states", "tenant_id", tenantID,
			"paused", paused, "resumed", resumed, "broken", broken, "recovered", recovered)
	}
	return nil
}

// confirmBroken lists the bindings on the Entra tenant whose current
// client secret the mirror has lost, and reads each one's app registration
// live from Graph: only those whose client secret Graph doesn't have
// either are returned. A mirror that missed a client secret, by a sync
// racing a rotation or reading a lagging replica, never breaks a binding:
// the client secret goes back into the mirror, unless Lookout removed it
// lately, so the next sync needn't read Graph for it again. An app registration Graph can't read now is
// left for the next sync.
func (r *Rotator) confirmBroken(ctx context.Context, tenantID uuid.UUID) ([]dbq.ListBrokenCandidatesRow, error) {
	candidates, err := r.q.ListBrokenCandidates(ctx, dbq.ListBrokenCandidatesParams{
		EntraTenantID: tenantID, GraceSecs: int32(BrokenGrace / time.Second), LeaseSecs: LeaseSecs(r.propagationWait),
	})
	if err != nil {
		return nil, fmt.Errorf("list bindings whose current client secret is missing: %w", err)
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	t, err := r.q.GetEntraTenantCredentials(ctx, tenantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the Entra tenant: %w", err)
	}
	creds, err := entra.OpenCredentials(r.q, r.keys, t.TenantID, t.ClientID, t.ClientSecretKeyVersion, t.ClientSecretCiphertext)
	if err != nil {
		return nil, err
	}
	tg := r.graph.Tenant(creds)
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	apps := map[uuid.UUID]*azure.Application{}
	var out []dbq.ListBrokenCandidatesRow
	for _, c := range candidates {
		app, ok := apps[c.ObjectID]
		if !ok {
			a, err := tg.Application(ctx, c.ObjectID)
			if err != nil {
				// Deleted in Entra, which pauses it instead, or Graph is
				// failing: the next sync looks again.
				r.log.InfoContext(ctx, "couldn't confirm a binding's current client secret is gone from Entra",
					"binding_id", c.ID, "error", err)
			} else {
				app = &a
			}
			apps[c.ObjectID] = app
		}
		if app == nil {
			continue
		}
		i := slices.IndexFunc(app.ClientSecrets, func(s azure.ClientSecret) bool { return s.KeyID == c.KeyID })
		if i < 0 {
			out = append(out, c)
			continue
		}
		cs := app.ClientSecrets[i]
		// As a sync writes what it read: never a client secret Lookout
		// removed from Entra lately, which this read may predate.
		if err := r.q.MirrorClientSecret(ctx, dbq.MirrorClientSecretParams{
			AppRegistrationID: c.AppRegistrationID, KeyID: cs.KeyID, DisplayName: cs.DisplayName, Hint: cs.Hint,
			StartAt: cs.Start, EndAt: cs.End, RemovedWindowSecs: int32(entra.RemovedWindow / time.Second),
		}); err != nil {
			r.log.WarnContext(ctx, "couldn't mirror a binding's current client secret that Graph still has",
				"binding_id", c.ID, "key_id", c.KeyID, "error", err)
		}
	}
	return out, nil
}

// reload reads a binding the reconcile holds locked, with what an audit
// entry and an email say of it.
func (r *Rotator) reload(ctx context.Context, q *dbq.Queries, id uuid.UUID) (dbq.LockBindingForRotationRow, error) {
	row, err := q.LockBindingForRotation(ctx, dbq.LockBindingForRotationParams{ID: id, LeaseSecs: LeaseSecs(r.propagationWait)})
	if err != nil {
		return row, fmt.Errorf("read the Rotation binding: %w", err)
	}
	return row, nil
}

// recordPaused audits the pausing of one app registration's bindings, and
// emits one Deleted in Entra to all their recipients.
func (r *Rotator) recordPaused(ctx context.Context, tx pgx.Tx, q *dbq.Queries, ids []uuid.UUID) error {
	var first dbq.LockBindingForRotationRow
	var names, addresses []string
	// The bindings' current client secrets, for Subscriptions to one
	// client secret.
	var keys []uuid.UUID
	for i, id := range ids {
		row, err := r.reload(ctx, q, id)
		if err != nil {
			return err
		}
		if i == 0 {
			first = row
		}
		names = append(names, row.KeyVaultSecretName+" in "+row.VaultUri)
		keys = append(keys, keyIDs(row.CurrentKeyID)...)
		for _, a := range row.ExtraRecipients {
			if !slices.Contains(addresses, a) {
				addresses = append(addresses, a)
			}
		}
		d := rowDetails(row)
		d["deletedInEntraAt"] = row.DeletedInEntraAt
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &row.OrganizationID, Actor: audit.System(), Action: audit.BindingPaused,
			TargetType: audit.TargetRotationBinding, TargetID: row.ID.String(), Details: d,
			Related: rowRelated(row),
		}); err != nil {
			return err
		}
	}
	deletedAt := time.Now()
	if first.DeletedInEntraAt != nil {
		deletedAt = *first.DeletedInEntraAt
	}
	_, err := r.recorder.Record(ctx, tx, first.OrganizationID, notify.Event{
		Kind: notify.KindDeletedInEntra, Addresses: addresses, TeamMembersOf: first.TeamID,
		AppRegistrationID: &first.AppRegistrationID, KeyIDs: keys,
		Data: notify.DeletedInEntraData{
			OrganizationName: first.OrganizationName, TeamName: deref(first.TeamName), AppRegistrationName: first.AppRegistrationName,
			Bindings: names, RestoreBy: deletedAt.Add(entra.DeletedRetention), AppRegistrationURL: r.appRegistrationURL(first),
		},
	})
	return err
}

// recordBroken audits a binding becoming broken, and emits Broken binding
// to its recipients.
func (r *Rotator) recordBroken(ctx context.Context, tx pgx.Tx, q *dbq.Queries, id, missing uuid.UUID) error {
	row, err := r.reload(ctx, q, id)
	if err != nil {
		return err
	}
	d := rowDetails(row)
	d["missingKeyId"] = missing.String()
	if err := audit.Record(ctx, q, audit.Entry{
		Organization: &row.OrganizationID, Actor: audit.System(), Action: audit.BindingBroken,
		TargetType: audit.TargetRotationBinding, TargetID: row.ID.String(), Details: d,
		Related: rowRelated(row),
	}); err != nil {
		return err
	}
	_, err = r.recorder.Record(ctx, tx, row.OrganizationID, notify.Event{
		Kind: notify.KindBrokenBinding, Addresses: row.ExtraRecipients, TeamMembersOf: row.TeamID,
		AppRegistrationID: &row.AppRegistrationID, KeyIDs: []uuid.UUID{missing},
		Data: notify.BrokenBindingData{
			OrganizationName: row.OrganizationName, TeamName: deref(row.TeamName), AppRegistrationName: row.AppRegistrationName,
			VaultURI: row.VaultUri, KeyVaultSecretName: row.KeyVaultSecretName, MissingKeyID: missing.String(),
			AppRegistrationURL: r.appRegistrationURL(row), RotationBindingURL: r.bindingURL(row),
		},
	})
	return err
}

// rowDetails is a binding in a system audit entry's details.
func rowDetails(row dbq.LockBindingForRotationRow) map[string]any {
	d := map[string]any{
		"appRegistrationId": row.AppRegistrationID.String(), "appRegistration": row.AppRegistrationName,
		"vaultUri": row.VaultUri, "keyVaultSecretName": row.KeyVaultSecretName,
	}
	if row.TeamName != nil {
		d["team"] = *row.TeamName
	}
	return d
}

// rowRelated is what an audit entry about a binding relates to: its app
// registration, that app registration's Entra tenant, and the Team that
// claims it.
func rowRelated(row dbq.LockBindingForRotationRow) audit.Related {
	return audit.ForAppRegistration(row.AppRegistrationID, row.EntraTenantID, row.TeamID)
}

// keyIDs are the key IDs that are set, for an event's KeyIDs.
func keyIDs(ids ...*uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	for _, id := range ids {
		if id != nil {
			out = append(out, *id)
		}
	}
	return out
}
