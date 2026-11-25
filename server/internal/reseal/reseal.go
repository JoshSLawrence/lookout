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
	"github.com/JoshSLawrence/lookout-v3/server/internal/keycheck"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// Secrets reseals every sealed value under the current master key: the
// client secrets of Entra connections, Mail connections and Key Vault
// connections, and the pending and previous client secrets of self-rotations.
// A value that changed meanwhile is left for the next run. A test seeds every sealed column it finds in the schema
// and fails if a migration adds one that Secrets doesn't reseal.
//
// First it checks the keyring against the deployment's key check values
// (package keycheck, ADR-0011), and fails, changing nothing, if it's wrong.
// With every key verified, a value that doesn't decrypt was tampered with
// or corrupted: it fails only its own connection, which is logged and
// marked as unreadable, and the rest are still resealed, so the worker
// starts. A previous client secret that doesn't open is deleted.
func Secrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) error {
	if err := keycheck.Verify(ctx, pool, keys, log); err != nil {
		return err
	}
	for _, reseal := range []func(context.Context, *pgxpool.Pool, *secretbox.Keyring, *slog.Logger) (int, error){
		entra.ResealSecrets,
		mailconn.ResealSecrets,
		kvconn.ResealSecrets,
		selfrotation.ResealPendingSecrets,
		selfrotation.ResealPreviousSecrets,
	} {
		if _, err := reseal(ctx, pool, keys, log); err != nil {
			return err
		}
	}
	return nil
}
