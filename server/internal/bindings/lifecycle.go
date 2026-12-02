package bindings

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/exemptions"
	"github.com/JoshSLawrence/lookout-v3/server/internal/expiredcleanup"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Errors from forced cleanup and repair.
var (
	// ErrCleanupCurrent means forced cleanup named the binding's current
	// client secret, which is never cleaned up: rotate first.
	ErrCleanupCurrent = errors.New("the current client secret can't be cleaned up")
	// ErrCleanupPending means forced cleanup named a client secret a
	// rotation has created and not yet recorded as current.
	ErrCleanupPending = errors.New("a rotation's pending client secret can't be cleaned up")
	// ErrNotSuperseded means the binding tracks no client secret with that
	// key ID.
	ErrNotSuperseded = errors.New("the binding has no such superseded client secret")
	// ErrAppNameMismatch means the confirmation isn't the app
	// registration's display name.
	ErrAppNameMismatch = errors.New("the confirmation doesn't match the app registration's name")
	// ErrBindingPaused means the binding is paused, because its app
	// registration is deleted in Entra.
	ErrBindingPaused = errors.New("the Rotation binding is paused")
	// ErrNotBroken means a repair was asked of a binding that isn't
	// broken.
	ErrNotBroken = errors.New("the Rotation binding isn't broken")
	// ErrBindingBusy means a rotation or cleanup of the binding holds its
	// lease.
	ErrBindingBusy = errors.New("a rotation or cleanup of the Rotation binding is in progress")
)

// ForceCleanup asks for one of a binding's superseded client secrets,
// named by key ID, to be deleted from Entra now, before it expires,
// through the same job as a scheduled cleanup. Team owners of the claiming
// Team and Organization admins can, and confirmAppName must be the app
// registration's display name, exactly. It refuses the binding's current
// client secret (ErrCleanupCurrent) and one a rotation has created and not
// yet recorded (ErrCleanupPending), and a paused binding.
func (s *Service) ForceCleanup(ctx context.Context, m tenancy.Membership, appRegistrationID, bindingID, keyID uuid.UUID, confirmAppName string) (Binding, error) {
	app, err := s.checkManageable(ctx, m, appRegistrationID)
	if err != nil {
		return Binding{}, err
	}
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		access, app, err := lockManageable(ctx, q, m, appRegistrationID, *app.TeamID)
		if err != nil {
			return err
		}
		b, err := q.GetBindingForUpdate(ctx, dbq.GetBindingForUpdateParams{OrganizationID: m.OrgID, AppRegistrationID: app.ID, ID: bindingID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBindingNotFound
		}
		if err != nil {
			return fmt.Errorf("read the Rotation binding: %w", err)
		}
		if b.PausedAt != nil {
			return ErrBindingPaused
		}
		tracked, err := q.GetBindingClientSecret(ctx, dbq.GetBindingClientSecretParams{BindingID: b.ID, KeyID: keyID})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			pending, err := q.IsPendingClientSecret(ctx, dbq.IsPendingClientSecretParams{BindingID: b.ID, KeyID: keyID})
			if err != nil {
				return fmt.Errorf("look for a pending client secret: %w", err)
			}
			if pending {
				return ErrCleanupPending
			}
			return ErrNotSuperseded
		case err != nil:
			return fmt.Errorf("read the client secret: %w", err)
		case tracked.Role == roleCurrent:
			return ErrCleanupCurrent
		}
		if confirmAppName != app.DisplayName {
			return ErrAppNameMismatch
		}
		if _, err := q.RequestCleanup(ctx, dbq.RequestCleanupParams{BindingID: b.ID, KeyID: keyID}); err != nil {
			return fmt.Errorf("ask for the cleanup: %w", err)
		}
		d, err := bindingDetails(ctx, q, m.OrgID, app, b)
		if err != nil {
			return err
		}
		d["keyId"] = keyID.String()
		d["expiresAt"] = tracked.EndAt
		superseded, err := q.ListSupersededClientSecrets(ctx, b.ID)
		if err != nil {
			return fmt.Errorf("list superseded client secrets: %w", err)
		}
		for _, cs := range superseded {
			if cs.KeyID == keyID && cs.DisplayName != nil {
				d["clientSecret"] = *cs.DisplayName
			}
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID, Actor: access.ManagerActor(), Action: audit.CleanupForced,
			TargetType: audit.TargetRotationBinding, TargetID: b.ID.String(), Details: d,
			Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, app.TeamID),
		}); err != nil {
			return err
		}
		if _, err := s.jobs.InsertTx(ctx, tx, CleanupArgs{BindingID: b.ID}, nil); err != nil {
			return fmt.Errorf("queue the cleanup: %w", err)
		}
		return nil
	})
	if err != nil {
		return Binding{}, err
	}
	s.log.InfoContext(ctx, "forced a cleanup", "organization_id", m.OrgID, "binding_id", bindingID, "key_id", keyID)
	return s.Get(ctx, m, appRegistrationID, bindingID)
}

// Repair repairs a Broken binding by adopting another of the app
// registration's client secrets as its current one: an unmanaged one,
// whose value the binding's Key Vault secret already holds. One any binding
// tracks, as current, superseded or pending, is refused
// (ErrAlreadyManaged). Lookout can't check that it does, as it never
// knows a client secret's value. The binding is no longer broken; its
// missing current client secret is forgotten. Team owners of the claiming
// Team and Organization admins can. The other repair, rotating now, is a
// forced rotation (RequestRotation).
func (s *Service) Repair(ctx context.Context, m tenancy.Membership, appRegistrationID, bindingID, clientSecretID uuid.UUID) (Binding, error) {
	app, err := s.checkManageable(ctx, m, appRegistrationID)
	if err != nil {
		return Binding{}, err
	}
	err = s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		access, app, err := lockManageable(ctx, q, m, appRegistrationID, *app.TeamID)
		if err != nil {
			return err
		}
		b, err := q.GetBindingForUpdate(ctx, dbq.GetBindingForUpdateParams{OrganizationID: m.OrgID, AppRegistrationID: app.ID, ID: bindingID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBindingNotFound
		}
		if err != nil {
			return fmt.Errorf("read the Rotation binding: %w", err)
		}
		switch {
		case b.PausedAt != nil:
			return ErrBindingPaused
		case b.BrokenAt == nil:
			return ErrNotBroken
		}
		row, err := q.LockBindingForRotation(ctx, b.ID)
		if err != nil {
			return fmt.Errorf("read the Rotation binding: %w", err)
		}
		if row.LeaseActive {
			return ErrBindingBusy
		}
		secret, err := q.GetClientSecretByID(ctx, dbq.GetClientSecretByIDParams{AppRegistrationID: app.ID, ID: clientSecretID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrClientSecretNotFound
		}
		if err != nil {
			return fmt.Errorf("read the client secret: %w", err)
		}
		if row.CurrentKeyID != nil && *row.CurrentKeyID == secret.KeyID {
			// It's back in Entra after all; the next sync would clear it too.
			if _, err := q.ClearBroken(ctx, b.ID); err != nil {
				return fmt.Errorf("repair the Rotation binding: %w", err)
			}
		} else {
			// Only an unmanaged client secret: not one any binding tracks,
			// this one's superseded ones included, nor one a rotation has
			// created and not yet recorded, which that rotation may remove.
			tracked, err := q.ListTrackedKeyIDs(ctx, app.ID)
			if err != nil {
				return fmt.Errorf("list the app registration's managed client secrets: %w", err)
			}
			if slices.Contains(tracked, secret.KeyID) {
				return ErrAlreadyManaged
			}
			// Managed from now on, it's no Expired client secret to clean up.
			if err := expiredcleanup.Yield(ctx, q, app.ID, &secret.KeyID); err != nil {
				return err
			}
			if _, err := retireCurrent(ctx, q, b.ID, app.ID, row.CurrentKeyID, true); err != nil {
				return err
			}
			err = q.InsertBindingClientSecret(ctx, dbq.InsertBindingClientSecretParams{
				BindingID: b.ID, AppRegistrationID: app.ID, KeyID: secret.KeyID, Role: roleCurrent, EndAt: secret.EndAt,
				// Adopted by the repair: Lookout never wrote its value.
				Written: false,
			})
			if isUniqueViolation(err, "binding_client_secrets_key_id_key") {
				return ErrAlreadyManaged
			}
			if err != nil {
				return fmt.Errorf("adopt the client secret as current: %w", err)
			}
			if _, err := q.ClearBroken(ctx, b.ID); err != nil {
				return fmt.Errorf("repair the Rotation binding: %w", err)
			}
		}
		// The binding manages it now, so its own exemption ends.
		ended, err := exemptions.EndForBinding(ctx, q, m.OrgID, app.ID, secret.KeyID)
		if err != nil {
			return err
		}
		d, err := bindingDetails(ctx, q, m.OrgID, app, b)
		if err != nil {
			return err
		}
		d["method"] = "adopt"
		if ended != nil {
			d["exemptionEnded"] = ended
		}
		d["clientSecretKeyId"] = secret.KeyID.String()
		if secret.DisplayName != nil {
			d["clientSecret"] = *secret.DisplayName
		}
		if row.CurrentKeyID != nil {
			d["missingKeyId"] = row.CurrentKeyID.String()
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID, Actor: access.ManagerActor(), Action: audit.BindingRepaired,
			TargetType: audit.TargetRotationBinding, TargetID: b.ID.String(), Details: d,
			Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, app.TeamID),
		})
	})
	if err != nil {
		return Binding{}, err
	}
	s.log.InfoContext(ctx, "repaired a Broken binding", "organization_id", m.OrgID, "binding_id", bindingID)
	return s.Get(ctx, m, appRegistrationID, bindingID)
}
