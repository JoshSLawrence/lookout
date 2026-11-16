package claims

import (
	"context"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// ReleasedBinding is a Rotation binding that releasing its app
// registration deleted, as the audit log and the release dialog name it.
type ReleasedBinding struct {
	ID uuid.UUID `json:"id"`
}

// releaseBindings deletes the Rotation bindings of an app registration
// being released, in the release's transaction q, and returns them.
// Releasing changes nothing in Entra or Key Vault: the client secrets the
// bindings managed become unmanaged, and stay valid until they expire.
//
// It's the seam for the Rotation bindings slice (#14), which deletes them
// here, and lists the same bindings in the release dialog beforehand.
// Until then an app registration has no Rotation bindings, so there's
// nothing to delete.
func releaseBindings(_ context.Context, _ *dbq.Queries, _, _ uuid.UUID) ([]ReleasedBinding, error) {
	return []ReleasedBinding{}, nil
}
