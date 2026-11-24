// Package keycheck checks the master keyring against the deployment
// (ADR-0011), so that a process given the wrong keys refuses to start
// rather than mark connections broken or seal values under the wrong key.
//
// For each master key version, the deployment records a key check value: a
// known value sealed with that version's key. api and worker open each one
// at start. The first process to start with a version records its value,
// and every other process must open it.
package keycheck

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// ErrMismatch means the keyring's key for a master key version isn't the
// one the deployment uses for that version.
var ErrMismatch = errors.New("the master keyring doesn't match this deployment's")

// checkValue is what a key check value holds. It's no secret: only the key
// that sealed it is.
var checkValue = []byte("lookout master key check value")

// aad binds a key check value to its master key version.
func aad(version int) []byte { return []byte("keycheck:" + strconv.Itoa(version)) }

// Verify checks keys against the deployment, and records the key check
// value of each version that has none yet. It fails, without changing
// anything:
//
//   - if a stored value was sealed with a master key version keys doesn't
//     have;
//   - if the key check value of a version doesn't open with keys' key for
//     that version;
//   - or, for a version with no key check value yet, as after upgrading to
//     a release that records them, if there are stored values sealed with
//     it and none of them opens.
//
// It records missing key check values only once every check has passed,
// so a keyring it refuses records nothing. Otherwise a stored value that
// doesn't open is that value's problem, such as tampering, not the
// keyring's.
func Verify(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) error {
	q := dbq.New(pool)
	versions, err := q.ListSealedKeyVersions(ctx)
	if err != nil {
		return fmt.Errorf("list the master key versions in use: %w", err)
	}
	for _, v := range versions {
		if err := keys.CheckVersion(int(v)); err != nil {
			return fmt.Errorf("%w; Lookout won't start until it can open them", err)
		}
	}

	// First check everything, writing nothing.
	var missing []int32
	for _, v := range keys.Versions() {
		if v < 1 || v > math.MaxInt32 {
			return fmt.Errorf("master key version %d is out of range: use versions from 1 to %d", v, math.MaxInt32)
		}
		found, err := check(ctx, q, keys, int32(v))
		if err != nil {
			return err
		}
		if !found {
			missing = append(missing, int32(v))
		}
	}
	if len(missing) == 0 {
		return nil
	}
	// A version with no key check value yet is new to the deployment, so
	// the keyring is trusted for it, unless stored values sealed with it
	// say otherwise.
	stored, err := tally(ctx, pool, keys)
	if err != nil {
		return err
	}
	for _, v := range missing {
		if c := stored[int(v)]; c != nil && c.Open == 0 {
			return fmt.Errorf("%w: none of the %d stored values sealed with master key version %d decrypts with the version %d key in %s, "+
				"so it isn't the key this deployment used: give api and worker the keyring that saved them; Lookout won't start with it, "+
				"rather than mark connections broken or seal values under the wrong key", ErrMismatch, c.Unopenable, v, v, keys.Source())
		}
	}

	// Then record what's missing, in one transaction, so that a start
	// refused here, because another process recorded a version first with
	// another key, records nothing. Versions are in the same order in every
	// process, so two starting together don't deadlock.
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		qtx := q.WithTx(tx)
		for _, v := range missing {
			sealed, err := keys.SealVersion(int(v), checkValue, aad(int(v)))
			if err != nil {
				return fmt.Errorf("seal the key check value of master key version %d: %w", v, err)
			}
			// Another process may record one first: then that's the one
			// to match.
			if err := qtx.InsertMasterKeyCheck(ctx, dbq.InsertMasterKeyCheckParams{Version: v, CheckValue: sealed.Ciphertext}); err != nil {
				return fmt.Errorf("record the key check value of master key version %d: %w", v, err)
			}
			found, err := check(ctx, qtx, keys, v)
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("the key check value of master key version %d went missing as it was recorded: check that nothing else deletes from master_key_checks", v)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, v := range missing {
		log.InfoContext(ctx, "recorded the key check value of a master key version", "key_version", v)
	}
	return nil
}

// check opens the key check value of version, if there is one, with keys.
// It reports whether there is one, and fails if it doesn't open.
func check(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring, v32 int32) (bool, error) {
	version := int(v32)
	row, err := q.GetMasterKeyCheck(ctx, v32)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the key check value of master key version %d: %w", version, err)
	}
	plain, err := keys.Open(secretbox.Sealed{KeyVersion: version, Ciphertext: row.CheckValue}, aad(version))
	matches := err == nil && subtle.ConstantTimeCompare(plain, checkValue) == 1
	clear(plain)
	if !matches {
		return true, fmt.Errorf("%w: the version %d key in %s isn't the key this deployment recorded for master key version %d at %s. "+
			"Values may already be sealed with the recorded key, so don't discard it: keep the keyring that opens it, and give that same "+
			"keyring to every api and worker, in place of this one. Lookout won't start with this one, rather than mark connections broken "+
			"or seal values under the wrong key; %s", ErrMismatch, version, keys.Source(), version, row.CreatedAt.UTC().Format(time.RFC3339), recoveryDoc)
	}
	return true, nil
}

// recoveryDoc is where the guide says what to do about a mismatched key.
const recoveryDoc = "see \"api or worker exits with isn't the key this deployment recorded\" in docs/self-hosting.md"

// tally counts the stored values that open with keys, and those that
// don't, by the master key version that sealed them.
func tally(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring) (secretbox.Tally, error) {
	t := secretbox.Tally{}
	for _, add := range []func(context.Context, *pgxpool.Pool, *secretbox.Keyring, secretbox.Tally) error{
		entra.TallySecrets,
		mailconn.TallySecrets,
		kvconn.TallySecrets,
		selfrotation.TallyPendingSecrets,
	} {
		if err := add(ctx, pool, keys, t); err != nil {
			return nil, err
		}
	}
	return t, nil
}
