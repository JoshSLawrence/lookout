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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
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
// value of each version that has none yet. It fails, without changing any
// stored client secret:
//
//   - if a stored value was sealed with a master key version keys doesn't
//     have;
//   - if the key check value of a version doesn't open with keys' key for
//     that version;
//   - or, for a version with no key check value yet, as after upgrading to
//     a release that records them, if there are stored values sealed with
//     it and none of them opens.
//
// Otherwise a stored value that doesn't open is that value's problem, such
// as tampering, not the keyring's.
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

	var stored secretbox.Tally // read when first needed
	for _, v := range keys.Versions() {
		if v < 1 || v > math.MaxInt32 {
			return fmt.Errorf("master key version %d is out of range: use versions from 1 to %d", v, math.MaxInt32)
		}
		v32 := int32(v)
		found, err := check(ctx, q, keys, v32)
		if err != nil {
			return err
		}
		if found {
			continue
		}
		// No key check value yet: this is the first start with the
		// version, so the keyring is trusted, unless stored values sealed
		// with the version say otherwise.
		if stored == nil {
			if stored, err = tally(ctx, pool, keys); err != nil {
				return err
			}
		}
		if c := stored[v]; c != nil && c.Open == 0 {
			return fmt.Errorf("%w: none of the %d stored values sealed with master key version %d decrypts with the version %d key in %s, "+
				"so it isn't the key this deployment used: give api and worker the keyring that saved them; Lookout won't start with it, "+
				"rather than mark connections broken or seal values under the wrong key", ErrMismatch, c.Unopenable, v, v, keys.Source())
		}
		sealed, err := keys.SealVersion(v, checkValue, aad(v))
		if err != nil {
			return fmt.Errorf("seal the key check value of master key version %d: %w", v, err)
		}
		// Another process may record one first: then that's the one to
		// match.
		if err := q.InsertMasterKeyCheck(ctx, dbq.InsertMasterKeyCheckParams{Version: v32, CheckValue: sealed.Ciphertext}); err != nil {
			return fmt.Errorf("record the key check value of master key version %d: %w", v, err)
		}
		found, err = check(ctx, q, keys, v32)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("the key check value of master key version %d went missing as it was recorded: check that nothing else deletes from master_key_checks", v)
		}
		log.InfoContext(ctx, "recorded the key check value of a master key version", "key_version", v)
	}
	return nil
}

// check opens the key check value of version, if there is one, with keys.
// It reports whether there is one, and fails if it doesn't open.
func check(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring, v32 int32) (bool, error) {
	version := int(v32)
	value, err := q.GetMasterKeyCheck(ctx, v32)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the key check value of master key version %d: %w", version, err)
	}
	plain, err := keys.Open(secretbox.Sealed{KeyVersion: version, Ciphertext: value}, aad(version))
	matches := err == nil && subtle.ConstantTimeCompare(plain, checkValue) == 1
	clear(plain)
	if !matches {
		return true, fmt.Errorf("%w: the version %d key in %s isn't the master key version %d this deployment already uses: "+
			"give api and worker the same keyring, with the original key for every version; Lookout won't start with it, "+
			"rather than mark connections broken or seal values under the wrong key", ErrMismatch, version, keys.Source(), version)
	}
	return true, nil
}

// tally counts the stored values that open with keys, and those that
// don't, by the master key version that sealed them.
func tally(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring) (secretbox.Tally, error) {
	t := secretbox.Tally{}
	for _, add := range []func(context.Context, *pgxpool.Pool, *secretbox.Keyring, secretbox.Tally) error{
		entra.TallySecrets,
		mailconn.TallySecrets,
		selfrotation.TallyPendingSecrets,
	} {
		if err := add(ctx, pool, keys, t); err != nil {
			return nil, err
		}
	}
	return t, nil
}
