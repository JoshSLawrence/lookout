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
// then sees it, or waits until the job has done.
package expiredcleanup

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// ErrRunning means a cleanup job holds the client secret, or one of the app
// registration's: the change waits until it's done, in a minute or two.
var ErrRunning = errors.New("a cleanup of an expired client secret is running")

// Yield is called, under the Organization's lock, by a change that would
// stop keyID, or with keyID nil any of the app registration's client
// secrets, being an Expired client secret Lookout may delete. It fails with
// ErrRunning while a cleanup job holds one; otherwise it drops any queued,
// or failed, so no job takes it after the change.
func Yield(ctx context.Context, q *dbq.Queries, appRegistrationID uuid.UUID, keyID *uuid.UUID) error {
	running, err := q.ExpiredCleanupRunning(ctx, dbq.ExpiredCleanupRunningParams{AppRegistrationID: appRegistrationID, KeyID: keyID})
	if err != nil {
		return fmt.Errorf("look for a cleanup of an expired client secret: %w", err)
	}
	if running {
		return ErrRunning
	}
	if err := q.DropExpiredCleanups(ctx, dbq.DropExpiredCleanupsParams{AppRegistrationID: appRegistrationID, KeyID: keyID}); err != nil {
		return fmt.Errorf("drop the queued cleanup of an expired client secret: %w", err)
	}
	return nil
}
