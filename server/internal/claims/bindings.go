package claims

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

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
// default goes too: it pre-filled the releasing Team's bindings. A
// rotation running meanwhile holds its binding's row lock, so the delete
// waits for it to finish.
//
// Releasing changes nothing in Entra or Key Vault: the client secrets the
// bindings managed become unmanaged, and stay valid until they expire.
func releaseBindings(ctx context.Context, q *dbq.Queries, orgID, appRegistrationID uuid.UUID) ([]ReleasedBinding, error) {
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
