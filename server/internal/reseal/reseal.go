// Package reseal retires old master keys (ADR-0003): it seals every value
// stored with package secretbox again under the current master key, if an
// older one sealed it. The worker runs it at start, so once it has run with
// a new key configured alongside the old one, the old one can be dropped.
package reseal

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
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
// First it checks the keyring, and fails, changing nothing, if it's wrong
// rather than one connection being broken: if a stored value was sealed
// with a master key version the keyring doesn't have, or if, for some
// version, none of the values sealed with it decrypts, so the keyring's key
// for that version is the wrong one. Otherwise a value that doesn't
// decrypt, such as one that was tampered with, fails only its own
// connection: it's logged, the connection is marked as unreadable, and the
// rest are still resealed, so the worker starts.
func Secrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) error {
	if err := checkKeyring(ctx, pool, keys); err != nil {
		return err
	}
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

// checkKeyring fails if keys can't be the keyring that sealed the stored
// values: one was sealed with a version it doesn't have, or none of the
// values sealed with some version decrypts with its key for that version.
// It reads everything before the reseal writes anything.
func checkKeyring(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring) error {
	versions, err := dbq.New(pool).ListSealedKeyVersions(ctx)
	if err != nil {
		return fmt.Errorf("list the master key versions in use: %w", err)
	}
	for _, v := range versions {
		if err := keys.CheckVersion(int(v)); err != nil {
			return fmt.Errorf("%w; the worker won't start until it can, rather than treat every connection as broken", err)
		}
	}
	// A version whose values all fail to open has the wrong key: one
	// tampered value among others that open is that value's problem.
	tally := secretbox.Tally{}
	for _, add := range []func(context.Context, *pgxpool.Pool, *secretbox.Keyring, secretbox.Tally) error{
		entra.TallySecrets,
		mailconn.TallySecrets,
		selfrotation.TallyPendingSecrets,
	} {
		if err := add(ctx, pool, keys, tally); err != nil {
			return err
		}
	}
	for _, v := range slices.Sorted(maps.Keys(tally)) {
		if c := tally[v]; c.Open == 0 && c.Unopenable > 0 {
			return fmt.Errorf("none of the %d values sealed with master key version %d decrypts with the version %d key in %s, so it's the wrong key: "+
				"give the worker the same keyring as api; the worker won't start until it can, rather than mark those connections broken or reseal values under the wrong key",
				c.Unopenable, v, v, keys.Source())
		}
	}
	return nil
}
