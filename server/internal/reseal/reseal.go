// Package reseal retires old master keys (ADR-0003): it seals every value
// stored with package secretbox again under the current master key, if an
// older one sealed it. The worker runs it at start, so once it has run with
// a new key configured alongside the old one, the old one can be dropped.
package reseal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// Column is a sealed column: a table's ciphertext column and the column
// holding the master key version that sealed it.
type Column struct {
	Table, KeyVersion, Ciphertext string
}

// Columns are the sealed columns Secrets reseals: every one in the schema.
// A test fails if a migration adds another, until Secrets reseals it too.
var Columns = []Column{
	{"entra_tenants", "client_secret_key_version", "client_secret_ciphertext"},
	{"mail_connections", "client_secret_key_version", "client_secret_ciphertext"},
	{"connection_self_rotations", "pending_key_version", "pending_ciphertext"},
}

// Secrets reseals every sealed value under the current master key: the
// client secrets of Entra connections and Mail connections, and the pending
// client secrets of self-rotations. A value that changed meanwhile is left
// for the next run.
func Secrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) error {
	for _, reseal := range []func(context.Context, *pgxpool.Pool, *secretbox.Keyring, *slog.Logger) (int, error){
		entra.ResealSecrets,
		mailconn.ResealSecrets,
		selfrotation.ResealPendingSecrets,
	} {
		if _, err := reseal(ctx, pool, keys, log); err != nil {
			if errors.Is(err, secretbox.ErrOpen) {
				return fmt.Errorf("%w: check that %s still lists every master key version in use", err, keys.Source())
			}
			return err
		}
	}
	return nil
}
