package bindings

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// KeptClientSecret is a client secret a deleted binding tracked, which stays
// in Entra, now unmanaged, as its audit entry lists it.
type KeptClientSecret struct {
	KeyID uuid.UUID `json:"keyId"`
	// Name is its display name, as Lookout's mirror has it, or "" if the
	// mirror doesn't have it, such as one gone from Entra.
	Name      string     `json:"clientSecret"`
	ExpiresAt *time.Time `json:"expiresAt"`
	// InEntra is whether it was in Entra when Lookout last saw it, as
	// ListClientSecretsOfBinding says: its mirror has it (it keeps a Paused
	// binding's, whose app registration is deleted in Entra); or it's the
	// binding's current one and the binding isn't Broken, as a sync can miss
	// it for a while and Broken is what says it's gone; or it's one a
	// rotation left pending, unless the Entra tenant's latest sync started
	// more than BrokenGrace after it was created, and succeeded, without
	// finding it. So a Broken binding's current client secret that the
	// mirror lacks isn't, and isn't one it leaves.
	InEntra bool `json:"inEntra"`
	// written is whether a recorded rotation wrote its value to the
	// binding's Key Vault secret, which the entry says of the binding, not of
	// each.
	written bool
}

// Kept are the client secrets a deleted binding tracked, by how it tracked
// them: its current one, the ones it superseded, oldest first, and those a
// rotation created and never recorded. Every list is there, empty if it had
// none.
type Kept struct {
	Current    []KeptClientSecret `json:"current"`
	Superseded []KeptClientSecret `json:"superseded"`
	Pending    []KeptClientSecret `json:"pending"`
}

// InEntra is how many of them were in Entra when Lookout last saw them.
func (k Kept) InEntra() int {
	n := 0
	for _, list := range [][]KeptClientSecret{k.Current, k.Superseded, k.Pending} {
		for _, cs := range list {
			if cs.InEntra {
				n++
			}
		}
	}
	return n
}

// Deleted is what deleting a binding left.
type Deleted struct {
	// Kept are the client secrets it tracked, as its audit entry lists them.
	Kept Kept
	// Exempt is whether its app registration has an exemption of its own,
	// which covers the client secrets it left: they're Exempt, not
	// Unmanaged.
	Exempt bool
}

// queuedStates are the states of a job that hasn't started.
var queuedStates = []rivertype.JobState{
	rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable, rivertype.JobStateScheduled,
}

// Delete deletes one Rotation binding, with its settings and its Note. Team
// owners of the claiming Team and Organization admins can, in every state of
// the binding and whatever the Entra tenant's write mode: unlike changing it,
// deleting asks nothing of Entra or Key Vault, so it doesn't ask Rotatable.
//
// Nothing changes in Entra or Key Vault, as releasing changes nothing: the
// client secrets it tracked, current, superseded and pending, stay in Entra
// and become unmanaged, or Exempt under the app registration's own
// exemption, and the Key Vault secret keeps its value. No exemption is ended
// or restored.
//
// It locks the Organization, the app registration and then the binding, in
// Repair's order, and fails with ErrBindingBusy while a rotation or a
// cleanup holds the binding's lease, as releasing does: a rotation doesn't
// hold the row lock while it calls Entra and Key Vault, so deleting the
// binding then would leave what it creates unaccounted for. A rotation that
// was only queued finds no binding and does nothing; its jobs that haven't
// started are cancelled here. One whose lease ran out, interrupted, doesn't
// stop it: what it left pending is kept, and listed.
func (s *Service) Delete(ctx context.Context, m tenancy.Membership, appRegistrationID, bindingID uuid.UUID) (Deleted, error) {
	app, err := appRegistration(ctx, s.q, m, appRegistrationID)
	if err != nil {
		return Deleted{}, err
	}
	if app.TeamID == nil {
		return Deleted{}, ErrNotClaimed
	}
	var kept Kept
	exempt := false
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		access, app, err := lockClaimed(ctx, q, m, appRegistrationID, *app.TeamID)
		if err != nil {
			return err
		}
		locked, err := q.LockBindingForDelete(ctx, dbq.LockBindingForDeleteParams{OrganizationID: m.OrgID, AppRegistrationID: app.ID, ID: bindingID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBindingNotFound
		}
		if err != nil {
			return fmt.Errorf("lock the Rotation binding: %w", err)
		}
		if locked.LeaseActive {
			return ErrBindingBusy
		}
		b := locked.RotationBinding
		if kept, err = keptOf(ctx, q, b.ID); err != nil {
			return err
		}
		// Under the Organization's lock, which changing an exemption takes.
		exemptions, err := q.ListExemptionsOf(ctx, []uuid.UUID{app.ID})
		if err != nil {
			return fmt.Errorf("read the app registration's exemption: %w", err)
		}
		for _, x := range exemptions {
			if x.KeyID == nil {
				exempt = true
			}
		}
		hasNote, err := q.BindingHasNote(ctx, &b.ID)
		if err != nil {
			return fmt.Errorf("look for the Rotation binding's Note: %w", err)
		}
		d := bindingDetails(app, b)
		d["registeredVaultId"], d["registeredVault"] = nil, nil
		if b.RegisteredVaultID != nil {
			v, err := q.GetRegisteredVault(ctx, dbq.GetRegisteredVaultParams{OrganizationID: m.OrgID, ID: *b.RegisteredVaultID})
			if err != nil {
				return fmt.Errorf("read the binding's Registered vault: %w", err)
			}
			d["registeredVaultId"], d["registeredVault"] = v.ID.String(), v.Name
		}
		if err := connectionDetails(ctx, q, b, d); err != nil {
			return err
		}
		d["state"] = b.State
		d["kept"] = kept
		// As Binding.KeyVaultSecretWritten says it: a recorded write since it
		// was created or moved, of its current client secret.
		d["keyVaultSecretWritten"] = b.VaultVerifiedAt != nil && len(kept.Current) == 1 && kept.Current[0].written
		// As rotation_binding.updated records them, so it can be set up again.
		d["settings"] = map[string]any{
			"overrides":       overridesOf(b.LifetimeDays, b.RotationThresholdDays, b.HeadsUpOffsetDays, b.DeletionWarningOffsetDays),
			"extraRecipients": nonNil(b.ExtraRecipients),
		}
		d["noteDeleted"] = hasNote
		if err := s.cancelJobs(ctx, tx, b.ID); err != nil {
			return err
		}
		if n, err := q.DeleteBinding(ctx, b.ID); err != nil {
			return fmt.Errorf("delete the Rotation binding: %w", err)
		} else if n != 1 {
			// It's locked, so only this transaction could have.
			return ErrBindingNotFound
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID, Actor: access.ManagerActor(), Action: audit.BindingDeleted,
			TargetType: audit.TargetRotationBinding, TargetID: b.ID.String(), Details: d,
			Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, app.TeamID),
		})
	})
	if err != nil {
		return Deleted{}, err
	}
	s.log.InfoContext(ctx, "deleted a Rotation binding", "organization_id", m.OrgID, "app_registration_id", appRegistrationID,
		"binding_id", bindingID, "client_secrets_left_in_entra", kept.InEntra())
	return Deleted{Kept: kept, Exempt: exempt}, nil
}

// keptOf lists the client secrets binding tracks, as Delete keeps them.
func keptOf(ctx context.Context, q *dbq.Queries, bindingID uuid.UUID) (Kept, error) {
	rows, err := q.ListClientSecretsOfBinding(ctx, dbq.ListClientSecretsOfBindingParams{
		// A sync that read Entra sooner after a pending one was created may
		// have missed it, as for Broken.
		BindingID: bindingID, GraceSecs: int32(BrokenGrace / time.Second),
	})
	if err != nil {
		return Kept{}, fmt.Errorf("list the Rotation binding's client secrets: %w", err)
	}
	k := Kept{Current: []KeptClientSecret{}, Superseded: []KeptClientSecret{}, Pending: []KeptClientSecret{}}
	for _, r := range rows {
		cs := KeptClientSecret{KeyID: r.KeyID, ExpiresAt: r.EndAt, InEntra: r.InEntra, written: r.Written}
		if r.DisplayName != nil {
			cs.Name = *r.DisplayName
		}
		switch r.Role {
		case roleCurrent:
			k.Current = append(k.Current, cs)
		case roleSuperseded:
			k.Superseded = append(k.Superseded, cs)
		default:
			k.Pending = append(k.Pending, cs)
		}
	}
	return k, nil
}

// cancelJobs cancels, in tx, the binding's rotation and cleanup jobs that
// haven't started. One that has finds no binding once tx commits, and does
// nothing.
func (s *Service) cancelJobs(ctx context.Context, tx pgx.Tx, bindingID uuid.UUID) error {
	// At most one of each kind is queued at a time (InsertOpts).
	jobs, err := s.jobs.JobListTx(ctx, tx, river.NewJobListParams().
		Kinds(RotateArgs{}.Kind(), CleanupArgs{}.Kind()).
		States(queuedStates...).
		Where("args->>'bindingId' = @binding_id", river.NamedArgs{"binding_id": bindingID.String()}).
		First(100))
	if err != nil {
		return fmt.Errorf("list the Rotation binding's queued jobs: %w", err)
	}
	for _, j := range jobs.Jobs {
		if _, err := s.jobs.JobCancelTx(ctx, tx, j.ID); err != nil && !errors.Is(err, river.ErrNotFound) {
			return fmt.Errorf("cancel the Rotation binding's queued job: %w", err)
		}
	}
	return nil
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
