package selfrotation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// ResealPendingSecrets seals every pending client secret, the new one a
// rotation keeps while it checks that it works, again under the current
// master key, if an older one sealed it, for package reseal, which the
// worker runs at start. It returns how many it resealed. A value that
// changed meanwhile is left for the next run.
//
// A pending client secret that doesn't decrypt fails only its own
// self-rotation: it's logged, recorded as the self-rotation's last error,
// which then shows as failing to Organization admins, and skipped, and the
// others are still resealed.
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
		if errors.Is(err, secretbox.ErrOpen) {
			if err := recordPendingUnreadable(ctx, q, keys, log, r, err); err != nil {
				return n, err
			}
			continue
		}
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

// recordPendingUnreadable logs that a self-rotation's pending client secret
// doesn't decrypt, and records that on the self-rotation.
func recordPendingUnreadable(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring, log *slog.Logger, r dbq.ConnectionSelfRotation, openErr error) error {
	what := "the Mail connection"
	if Connection(r.Connection) == ConnectionEntra {
		what = "the Entra connection"
	}
	// Only secretbox's reason, without what wraps it.
	reason := openErr.Error()
	if i := strings.Index(reason, secretbox.ErrOpen.Error()); i >= 0 {
		reason = reason[i:]
	}
	advice := "Lookout can't decrypt the client secret an interrupted self-rotation of " + what + " stored, so it can't finish the rotation (" +
		reason + "). Check that " + keys.Source() + " lists the master key version it was saved under, or enter " +
		what + "'s client secret again."
	attrs := []any{"organization_id", r.OrganizationID, "self_rotation_id", r.ID, "connection", r.Connection}
	if r.EntraTenantID != nil {
		attrs = append(attrs, "tenant_id", *r.EntraTenantID)
	}
	attrs = append(attrs, "key_version", *r.PendingKeyVersion, "error", openErr, "fix", advice)
	log.ErrorContext(ctx, "can't decrypt a self-rotation's pending client secret: skipped it, and the rotation can't finish until it's fixed", attrs...)
	if _, err := q.RecordPendingClientSecretUnreadable(ctx, dbq.RecordPendingClientSecretUnreadableParams{
		LastError:  advice,
		ID:         r.ID,
		KeyVersion: *r.PendingKeyVersion,
		Ciphertext: r.PendingCiphertext,
	}); err != nil {
		return fmt.Errorf("record that the pending client secret of self-rotation %s doesn't decrypt: %w", r.ID, err)
	}
	return nil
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
