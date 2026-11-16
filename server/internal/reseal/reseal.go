// Package reseal retires old master keys (ADR-0003): it seals every value
// stored with package secretbox again under the current master key, if an
// older one sealed it. The worker runs it at start, so once it has run with
// a new key configured alongside the old one, the old one can be dropped.
package reseal

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// Secrets reseals every sealed value under the current master key: the
// client secrets of Entra connections and Mail connections, and the pending
// client secrets of self-rotations. A value that changed meanwhile is left
// for the next run. A test seeds every sealed column it finds in the schema
// and fails if a migration adds one that Secrets doesn't reseal.
//
// A value that doesn't decrypt, sealed under a master key that's no longer
// configured or tampered with, fails only its own connection: it's logged,
// the connection is marked as needing attention, and the rest are still
// resealed, so the worker starts. Secrets fails only on errors that aren't
// any one connection's, such as the database being unreachable.
func Secrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) error {
	for _, reseal := range []func(context.Context, *pgxpool.Pool, *secretbox.Keyring, *slog.Logger) (int, error){
		entra.ResealSecrets,
		mailconn.ResealSecrets,
		selfrotation.ResealPendingSecrets,
	} {
		if _, err := reseal(ctx, pool, keys, log); err != nil {
			return err
		}
	}
	return nil
}
