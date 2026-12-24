package bindings

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// ValueChange is one of a binding's five values, changed.
type ValueChange struct {
	Field    rotationpolicy.Field
	From, To int
}

// UpdateToDefaultsForBulk updates those of fields that differ, of one of the
// Organization's bindings, to what a new binding of its Team would start
// with now, for a bulk action's row (package bulk), as m: by the rules of an
// edit (Update), and audited as one, with everything else about the binding
// as it is at that moment. It returns what it changed, in fields' order, or
// nothing if none of them differs, when it saves nothing.
//
// It's one transaction under the Organization's lock, which checks that the
// bulk action still runs (tenancy.ErrBulkActionStopped), and records on its
// row that it updated the binding. It fails with ErrBindingNotFound for one
// that's gone, and otherwise as Update does, with rotationpolicy.Violations
// for values that wouldn't fit together or that the Entra tenant would
// refuse, and leaves the binding as it was.
func (r *Rotator) UpdateToDefaultsForBulk(ctx context.Context, m tenancy.Membership, bindingID, bulkActionID uuid.UUID,
	fields []rotationpolicy.Field,
) ([]ValueChange, error) {
	var changed []ValueChange
	err := inTx(ctx, r.pool, r.q, func(_ pgx.Tx, q *dbq.Queries) error {
		changed = nil
		tenancy.BeforeBulkAct(ctx)
		if _, err := tenancy.LockAsMember(ctx, q, m); err != nil {
			return err
		}
		if err := tenancy.CheckBulkActionRunning(ctx, q, bulkActionID); err != nil {
			return err
		}
		appRegistrationID, err := q.GetBindingAppRegistrationID(ctx, dbq.GetBindingAppRegistrationIDParams{OrganizationID: m.OrgID, ID: bindingID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBindingNotFound
		} else if err != nil {
			return fmt.Errorf("read the Rotation binding: %w", err)
		}
		app, err := checkManageable(ctx, q, m, appRegistrationID)
		if err != nil {
			return err
		}
		access, app, err := lockManageable(ctx, q, m, appRegistrationID, *app.TeamID)
		if err != nil {
			return err
		}
		old, err := q.GetBindingForUpdate(ctx, dbq.GetBindingForUpdateParams{OrganizationID: m.OrgID, AppRegistrationID: app.ID, ID: bindingID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBindingNotFound
		} else if err != nil {
			return fmt.Errorf("read the Rotation binding: %w", err)
		}
		d, err := tenancy.LoadDefaults(ctx, q, m.OrgID)
		if err != nil {
			return err
		}
		team, err := tenancy.LoadTeamDefaults(ctx, q, m.OrgID, app.TeamID)
		if err != nil {
			return err
		}
		start := rotationpolicy.ForTeam(d.Defaults, team).Schedule()
		saved := scheduleOf(old)
		next := saved
		for _, f := range fields {
			if from, to := saved.Days(f), start.Days(f); from != to {
				next = next.With(f, to)
				changed = append(changed, ValueChange{Field: f, From: from, To: to})
			}
		}
		if len(changed) == 0 {
			return nil
		}
		if err := checkSchedule(ctx, q, m, app, next, &saved); err != nil {
			return err
		}
		if _, err := saveEdit(ctx, q, m, access, app, old, dbq.UpdateBindingParams{
			ID: old.ID, VaultUri: old.VaultUri, RegisteredVaultID: old.RegisteredVaultID, VaultEntraTenantID: old.VaultEntraTenantID,
			VaultKeyVaultConnectionID: old.VaultKeyVaultConnectionID, KeyVaultSecretName: old.KeyVaultSecretName,
			LifetimeDays: int32Of(next.LifetimeDays), RotationThresholdDays: int32Of(next.RotationThresholdDays),
			HeadsUpOffsetDays: int32Of(next.HeadsUpOffsetDays), DeletionWarningOffsetDays: int32Of(next.DeletionWarningOffsetDays),
			GracePeriodDays: int32Of(next.GracePeriodDays), ExtraRecipients: old.ExtraRecipients,
		}, &bulkActionID); err != nil {
			return err
		}
		return tenancy.MarkBulkItemActed(ctx, q, bulkActionID, bindingID)
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}
