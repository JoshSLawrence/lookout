package mailconn

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// ResealSecrets checks that every Mail connection's client secret
// decrypts, and seals it again under the current master key if an older one
// sealed it, for package reseal, which the worker runs at start. It returns
// how many it resealed. A value that changed meanwhile is left for the next
// run.
//
// It fails, without changing anything more, on a client secret sealed with
// a master key version the keyring doesn't have: that's the keyring's
// fault, not the connection's. A client secret that still doesn't decrypt,
// such as one that was tampered with, fails only its own Mail connection:
// it's logged, marked as unreadable on the Mail connection, where the
// Organization's admins see it, and skipped, and the others are still
// checked. One that decrypts again has its mark cleared.
func ResealSecrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) (int, error) {
	current := keys.CurrentVersion()
	if current < 1 || current > math.MaxInt32 {
		return 0, fmt.Errorf("master key version %d is out of range: use versions from 1 to %d", current, math.MaxInt32)
	}
	q := dbq.New(pool)
	rows, err := q.ListMailConnectionSecrets(ctx)
	if err != nil {
		return 0, fmt.Errorf("list Mail connection client secrets to check: %w", err)
	}
	n := 0
	for _, r := range rows {
		if err := keys.CheckVersion(int(r.ClientSecretKeyVersion)); err != nil {
			return n, fmt.Errorf("open the Mail connection client secret of Organization %s: %w", r.OrganizationID, err)
		}
		old := secretbox.Sealed{KeyVersion: int(r.ClientSecretKeyVersion), Ciphertext: r.ClientSecretCiphertext}
		plain, err := keys.Open(old, aad(r.OrganizationID))
		if errors.Is(err, secretbox.ErrOpen) {
			if err := markUnreadable(ctx, q, keys, log, r, err); err != nil {
				return n, err
			}
			continue
		}
		if err != nil {
			return n, fmt.Errorf("open the Mail connection client secret of Organization %s: %w", r.OrganizationID, err)
		}
		if r.ClientSecretUnreadableAt != nil {
			if _, err := q.ClearMailConnectionUnreadable(ctx, dbq.ClearMailConnectionUnreadableParams{
				OrganizationID: r.OrganizationID, KeyVersion: r.ClientSecretKeyVersion, Ciphertext: r.ClientSecretCiphertext,
			}); err != nil {
				clear(plain)
				return n, fmt.Errorf("clear the unreadable mark of the Mail connection of Organization %s: %w", r.OrganizationID, err)
			}
			log.InfoContext(ctx, "a Mail connection's client secret decrypts again", "organization_id", r.OrganizationID,
				"organization", r.OrganizationSlug, "key_version", r.ClientSecretKeyVersion)
		}
		if int(r.ClientSecretKeyVersion) == current {
			clear(plain)
			continue
		}
		sealed, err := keys.Seal(plain, aad(r.OrganizationID))
		clear(plain)
		if err != nil {
			return n, fmt.Errorf("reseal the Mail connection client secret of Organization %s: %w", r.OrganizationID, err)
		}
		changed, err := q.ResealMailConnectionSecret(ctx, dbq.ResealMailConnectionSecretParams{
			OrganizationID: r.OrganizationID,
			OldVersion:     r.ClientSecretKeyVersion,
			OldCiphertext:  r.ClientSecretCiphertext,
			NewVersion:     int32(current),
			NewCiphertext:  sealed.Ciphertext,
		})
		if err != nil {
			return n, fmt.Errorf("store the resealed Mail connection client secret of Organization %s: %w", r.OrganizationID, err)
		}
		n += int(changed)
	}
	if n > 0 {
		log.InfoContext(ctx, "resealed Mail connection client secrets under the current master key", "resealed", n, "key_version", current)
	}
	return n, nil
}

// markUnreadable logs that a Mail connection's client secret doesn't
// decrypt, and marks it so on the Mail connection.
func markUnreadable(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring, log *slog.Logger, r dbq.ListMailConnectionSecretsRow, openErr error) error {
	reason := fmt.Sprintf("Lookout can't decrypt the Mail connection's client secret, so it can't send notification email (%v). "+
		"Enter the Mail connection's client secret again, or check that %s lists master key version %d.",
		secretbox.Reason(openErr), keys.Source(), r.ClientSecretKeyVersion)
	log.ErrorContext(ctx, "can't decrypt a Mail connection's client secret: skipped it, and Lookout can't send this Organization's notification email until it's fixed",
		"organization_id", r.OrganizationID, "organization", r.OrganizationSlug,
		"key_version", r.ClientSecretKeyVersion, "error", openErr, "fix", reason)
	if _, err := q.MarkMailConnectionUnreadable(ctx, dbq.MarkMailConnectionUnreadableParams{
		Reason:         reason,
		OrganizationID: r.OrganizationID,
		KeyVersion:     r.ClientSecretKeyVersion,
		Ciphertext:     r.ClientSecretCiphertext,
	}); err != nil {
		return fmt.Errorf("mark the Mail connection client secret of Organization %s unreadable: %w", r.OrganizationID, err)
	}
	return nil
}

// TallySecrets adds whether each Mail connection's client secret decrypts
// to tally, by master key version, for package keycheck, which won't record
// a key check value for a version none of whose stored values decrypts. It
// changes nothing.
func TallySecrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, tally secretbox.Tally) error {
	rows, err := dbq.New(pool).ListMailConnectionSecrets(ctx)
	if err != nil {
		return fmt.Errorf("list Mail connection client secrets to check: %w", err)
	}
	for _, r := range rows {
		tally.Add(int(r.ClientSecretKeyVersion), OpensClientSecret(keys, r.OrganizationID, r.ClientSecretKeyVersion, r.ClientSecretCiphertext))
	}
	return nil
}

// OpensClientSecret reports whether keys open a client secret sealed for
// the Organization's Mail connection, as stored on its mail_connections row
// or as a self-rotation's pending one. It clears what it opened.
func OpensClientSecret(keys *secretbox.Keyring, orgID uuid.UUID, version int32, ciphertext []byte) bool {
	plain, err := keys.Open(secretbox.Sealed{KeyVersion: int(version), Ciphertext: ciphertext}, aad(orgID))
	clear(plain)
	return err == nil
}
