package selfrotation

import (
	"context"
	"fmt"
	"log/slog"
	"math"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// ResealPendingSecrets seals every pending client secret, the new one a
// rotation keeps while it checks that it works, again under the current
// master key, if an older one sealed it, for package reseal, which the
// worker runs at start. It returns how many it resealed. A value that
// changed meanwhile is left for the next run.
func ResealPendingSecrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) (int, error) {
	current := keys.CurrentVersion()
	if current < 1 || current > math.MaxInt32 {
		return 0, fmt.Errorf("master key version %d is out of range: use versions from 1 to %d", current, math.MaxInt32)
	}
	q := dbq.New(pool)
	rows, err := q.ListPendingClientSecretsToReseal(ctx, int32(current))
	if err != nil {
		return 0, fmt.Errorf("list pending connection client secrets to reseal: %w", err)
	}
	n := 0
	for _, r := range rows {
		t, err := resealTarget(r)
		if err != nil {
			return n, err
		}
		version, ciphertext, err := t.reseal(keys, *r.PendingKeyVersion, r.PendingCiphertext)
		if err != nil {
			return n, fmt.Errorf("reseal the pending client secret of self-rotation %s: %w", r.ID, err)
		}
		changed, err := q.ResealPendingClientSecret(ctx, dbq.ResealPendingClientSecretParams{
			ID:            r.ID,
			KeyID:         *r.PendingKeyID,
			OldVersion:    *r.PendingKeyVersion,
			OldCiphertext: r.PendingCiphertext,
			NewVersion:    version,
			NewCiphertext: ciphertext,
		})
		if err != nil {
			return n, fmt.Errorf("store the resealed pending client secret of self-rotation %s: %w", r.ID, err)
		}
		n += int(changed)
	}
	if n > 0 {
		log.InfoContext(ctx, "resealed pending connection client secrets under the current master key", "resealed", n, "key_version", current)
	}
	return n, nil
}

// resealTarget is as much of a target as sealing for its connection needs.
func resealTarget(r dbq.ConnectionSelfRotation) (target, error) {
	t := target{row: r, connection: Connection(r.Connection)}
	switch {
	case t.connection == ConnectionEntra && r.EntraTenantID != nil:
		t.tenantID = *r.EntraTenantID
	case t.connection == ConnectionMail:
	default:
		return target{}, fmt.Errorf("self-rotation %s has unknown connection %q", r.ID, r.Connection)
	}
	return t, nil
}

// reseal opens a client secret sealed for the connection and seals it again
// under the current master key.
func (t target) reseal(keys *secretbox.Keyring, version int32, ciphertext []byte) (int32, []byte, error) {
	value, err := t.open(keys, version, ciphertext)
	if err != nil {
		return 0, nil, err
	}
	return t.seal(keys, value)
}
