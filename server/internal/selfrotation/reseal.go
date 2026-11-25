package selfrotation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
)

// ResealPendingSecrets seals every pending client secret, the new one a
// rotation keeps while it checks that it works, again under the current
// master key, if an older one sealed it, for package reseal, which the
// worker runs at start. It returns how many it resealed. A value that
// changed meanwhile is left for the next run.
//
// It fails on a pending client secret sealed with a master key version the
// keyring doesn't have. One that still doesn't decrypt, such as one that
// was tampered with, fails only its own self-rotation: it's logged and
// skipped, and the others are still
// resealed. The self-rotation records the failure, as its last error, when
// it next tries to finish the rotation.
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
		if err := keys.CheckVersion(int(*r.PendingKeyVersion)); err != nil {
			return n, fmt.Errorf("open the pending client secret of self-rotation %s: %w", r.ID, err)
		}
		version, ciphertext, err := t.reseal(keys, *r.PendingKeyVersion, r.PendingCiphertext)
		if errors.Is(err, secretbox.ErrOpen) {
			logPendingUnreadable(ctx, keys, log, r, err)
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

// ResealPreviousSecrets seals every previous client secret, the one a
// connection had before its last self-rotation, which Lookout falls back to for
// an hour (ADR-0014), again under the current master key, if an older one
// sealed it, for package reseal, as ResealPendingSecrets does the pending ones.
//
// One of those that doesn't open, or whose master key version the keyring
// doesn't have, is deleted: only the fallback is lost, and never worth stopping
// the worker for. So they aren't among the values package keycheck checks the
// keyring against. One already under the current version isn't opened, so it's
// left until its hour is over, whether or not it opens.
func ResealPreviousSecrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) (int, error) {
	current := keys.CurrentVersion()
	if current < 1 || current > math.MaxInt32 {
		return 0, fmt.Errorf("master key version %d is out of range: use versions from 1 to %d", current, math.MaxInt32)
	}
	q := dbq.New(pool)
	rows, err := q.ListPreviousClientSecretsToReseal(ctx, int32(current))
	if err != nil {
		return 0, fmt.Errorf("list previous connection client secrets to reseal: %w", err)
	}
	n := 0
	for _, r := range rows {
		t, err := resealTarget(r.ConnectionSelfRotation)
		if err != nil {
			return n, err
		}
		version, ciphertext, err := t.reseal(keys, r.KeyVersion, r.Ciphertext)
		if err != nil {
			log.WarnContext(ctx, "can't decrypt a connection's previous client secret: deleted it, so Lookout can't fall back to it",
				"organization_id", t.row.OrganizationID, "self_rotation_id", r.SelfRotationID, "connection", t.connection, "key_version", r.KeyVersion, "error", err)
			if err := q.DropUnreadablePreviousClientSecret(ctx, dbq.DropUnreadablePreviousClientSecretParams{
				SelfRotationID: r.SelfRotationID, KeyVersion: r.KeyVersion, Ciphertext: r.Ciphertext,
			}); err != nil {
				return n, fmt.Errorf("delete the previous client secret of self-rotation %s: %w", r.SelfRotationID, err)
			}
			continue
		}
		changed, err := q.ResealPreviousClientSecret(ctx, dbq.ResealPreviousClientSecretParams{
			SelfRotationID: r.SelfRotationID, OldVersion: r.KeyVersion, OldCiphertext: r.Ciphertext, NewVersion: version, NewCiphertext: ciphertext,
		})
		if err != nil {
			return n, fmt.Errorf("store the resealed previous client secret of self-rotation %s: %w", r.SelfRotationID, err)
		}
		n += int(changed)
	}
	if n > 0 {
		log.InfoContext(ctx, "resealed previous connection client secrets under the current master key", "resealed", n, "key_version", current)
	}
	return n, nil
}

// logPendingUnreadable logs that a self-rotation's pending client secret
// doesn't decrypt.
func logPendingUnreadable(ctx context.Context, keys *secretbox.Keyring, log *slog.Logger, r dbq.ConnectionSelfRotation, openErr error) {
	what := adviceContext{connection: Connection(r.Connection)}.name()
	advice := fmt.Sprintf("Check that %s lists master key version %d, or enter %s's client secret again.", keys.Source(), *r.PendingKeyVersion, what)
	attrs := []any{"organization_id", r.OrganizationID, "self_rotation_id", r.ID, "connection", r.Connection}
	if r.EntraTenantID != nil {
		attrs = append(attrs, "tenant_id", *r.EntraTenantID)
	}
	if r.KeyVaultConnectionID != nil {
		attrs = append(attrs, "key_vault_connection_id", *r.KeyVaultConnectionID)
	}
	attrs = append(attrs, "key_version", *r.PendingKeyVersion, "error", openErr, "fix", advice)
	log.ErrorContext(ctx, "can't decrypt the client secret an interrupted self-rotation stored: skipped it, and the rotation can't finish until it's fixed", attrs...)
}

// TallyPendingSecrets adds whether each pending client secret decrypts to
// tally, by master key version, for package keycheck, which won't record a
// key check value for a version none of whose stored values decrypts. It
// changes nothing, and clears what it opens.
func TallyPendingSecrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, tally secretbox.Tally) error {
	rows, err := dbq.New(pool).ListPendingConnectionClientSecrets(ctx)
	if err != nil {
		return fmt.Errorf("list pending connection client secrets to check: %w", err)
	}
	for _, r := range rows {
		t, err := resealTarget(r)
		if err != nil {
			return err
		}
		var opens bool
		switch t.connection {
		case ConnectionMail:
			opens = mailconn.OpensClientSecret(keys, r.OrganizationID, *r.PendingKeyVersion, r.PendingCiphertext)
		case ConnectionKeyVault:
			opens = kvconn.OpensClientSecret(keys, *r.KeyVaultConnectionID, *r.PendingKeyVersion, r.PendingCiphertext)
		case ConnectionEntra:
			opens = entra.OpensClientSecret(keys, t.tenantID, *r.PendingKeyVersion, r.PendingCiphertext)
		}
		tally.Add(int(*r.PendingKeyVersion), opens)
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
	case t.connection == ConnectionKeyVault && r.KeyVaultConnectionID != nil:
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
