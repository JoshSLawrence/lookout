package claims

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// ErrRotationInProgress means one of the app registration's Rotation
// bindings is rotating right now, so releasing it must wait: a release
// mid-rotation would leave the client secret the rotation creates, and
// writes to Key Vault, unmanaged.
var ErrRotationInProgress = errors.New("a rotation of the app registration's client secret is in progress")

// ReleasedBinding is a Rotation binding that releasing its app
// registration deleted, as the audit log and the release dialog name it.
type ReleasedBinding struct {
	ID                 uuid.UUID `json:"id"`
	VaultURI           string    `json:"vaultUri"`
	KeyVaultSecretName string    `json:"keyVaultSecretName"`
}

// releaseBindings deletes the Rotation bindings of an app registration
// being released, in the release's transaction q, and returns them: with
// them go the client secrets they tracked as current and superseded, any
// rotation they had pending, and their Notes. The app registration's
// default goes too: it pre-filled the releasing Team's bindings.
//
// It first locks the bindings, so no rotation can start meanwhile, and
// fails with ErrRotationInProgress if one holds an unexpired rotation
// lease: a rotation doesn't hold its binding's row lock while it calls
// Entra and Key Vault, so deleting the binding then would orphan what it
// creates. The caller holds the Organization's lock, which a rotation
// recording its outcome takes before its binding's, so the two never
// deadlock.
//
// Releasing changes nothing in Entra or Key Vault: the client secrets the
// bindings managed become unmanaged, and stay valid until they expire.
func releaseBindings(ctx context.Context, q *dbq.Queries, orgID, appRegistrationID uuid.UUID, propagationWait time.Duration) ([]ReleasedBinding, error) {
	locked, err := q.LockBindingsForRelease(ctx, dbq.LockBindingsForReleaseParams{
		OrganizationID: orgID, AppRegistrationID: appRegistrationID, LeaseSecs: bindings.LeaseSecs(propagationWait),
	})
	if err != nil {
		return nil, fmt.Errorf("lock the app registration's Rotation bindings: %w", err)
	}
	for _, b := range locked {
		if b.Rotating {
			return nil, ErrRotationInProgress
		}
	}
	rows, err := q.DeleteBindingsOf(ctx, dbq.DeleteBindingsOfParams{OrganizationID: orgID, AppRegistrationID: appRegistrationID})
	if err != nil {
		return nil, fmt.Errorf("delete the app registration's Rotation bindings: %w", err)
	}
	if _, err := q.DeleteAppRegistrationRotationDefault(ctx, dbq.DeleteAppRegistrationRotationDefaultParams{
		OrganizationID: orgID, AppRegistrationID: appRegistrationID,
	}); err != nil {
		return nil, fmt.Errorf("delete the app registration default: %w", err)
	}
	out := make([]ReleasedBinding, len(rows))
	for i, r := range rows {
		out[i] = ReleasedBinding{ID: r.ID, VaultURI: r.VaultUri, KeyVaultSecretName: r.KeyVaultSecretName}
	}
	return out, nil
}
