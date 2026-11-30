// Package expiredcleanup keeps a cleanup of Expired client secrets
// (package bindings, CleanUpExpired) and the changes that would make one no
// longer an Expired client secret from crossing (#400, §10.4 step 4).
//
// The cleanup job checks, under the Organization's lock, that each client
// secret it takes is still unmanaged, not exempt and claimed by the same
// Team, then reads Entra and deletes it outside any lock, holding it by a
// lease. Each change that would undo one of those checks, such as adopting
// it into a Rotation binding, exempting it or releasing its app
// registration, runs under the same Organization lock and calls Yield
// first. So it either comes before the job takes the client secret, which
// then sees it, or waits until the job has recorded what it did.
package expiredcleanup

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// ErrRunning is what a RunningError is: errors.Is finds it.
var ErrRunning = errors.New("a cleanup of an expired client secret is running")

// RunningError means a cleanup job holds the client secret, or one of the
// app registration's, or has deleted it and not yet recorded doing so: the
// change waits until it's done, usually in a minute or two, at most a few
// minutes if the job died.
type RunningError struct {
	// AppRegistration is the app registration's display name, or the first
	// of them by name.
	AppRegistration string
	// InTenant, if more than 0, is how many app registrations of the
	// Entra tenant being removed have one.
	InTenant int
}

func (e *RunningError) Error() string {
	return "a cleanup of an expired client secret of " + e.AppRegistration + " is running"
}

// Message says so, for the person whose change waits.
func (e *RunningError) Message() string {
	if e.InTenant > 1 {
		return fmt.Sprintf("Lookout is cleaning up expired client secrets of %d app registrations in this Entra tenant, including %s. "+
			"Try again in a few minutes, once it's done.", e.InTenant, e.AppRegistration)
	}
	return "Lookout is cleaning up an expired client secret of " + e.AppRegistration + ". Try again in a few minutes, once it's done."
}

// Is makes errors.Is(err, ErrRunning) true of a RunningError.
func (e *RunningError) Is(target error) bool { return target == ErrRunning }

// Yield is called, under the Organization's lock, by a change that would
// stop keyID, or with keyID nil any of the app registration's client
// secrets, being an Expired client secret Lookout may delete. It fails with
// a RunningError while a cleanup job holds one, or has decided to delete
// one and not recorded it yet; otherwise it drops any queued, or failed, so
// no job takes it after the change.
func Yield(ctx context.Context, q *dbq.Queries, appRegistrationID uuid.UUID, keyID *uuid.UUID) error {
	running, err := q.ExpiredCleanupRunning(ctx, dbq.ExpiredCleanupRunningParams{AppRegistrationID: appRegistrationID, KeyID: keyID})
	if err != nil {
		return fmt.Errorf("look for a cleanup of an expired client secret: %w", err)
	}
	if len(running) > 0 {
		return &RunningError{AppRegistration: running[0]}
	}
	if err := q.DropExpiredCleanups(ctx, dbq.DropExpiredCleanupsParams{AppRegistrationID: appRegistrationID, KeyID: keyID}); err != nil {
		return fmt.Errorf("drop the queued cleanup of an expired client secret: %w", err)
	}
	return nil
}

// YieldTenant is called, under the Organization's lock, by removing an
// Entra tenant, which takes every cleanup of its app registrations with it.
// It fails with a RunningError while a cleanup job holds one, or has
// decided to delete one and not recorded it yet: removing the tenant then
// would leave a deletion unaudited. Those only queued go with the tenant.
func YieldTenant(ctx context.Context, q *dbq.Queries, orgID, entraTenantID uuid.UUID) error {
	running, err := q.ExpiredCleanupRunningInTenant(ctx, dbq.ExpiredCleanupRunningInTenantParams{OrganizationID: orgID, EntraTenantID: entraTenantID})
	if err != nil {
		return fmt.Errorf("look for a cleanup of an expired client secret: %w", err)
	}
	if running.AppRegistrations > 0 {
		return &RunningError{AppRegistration: running.FirstName, InTenant: int(running.AppRegistrations)}
	}
	return nil
}
