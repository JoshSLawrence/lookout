package mailconn

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// ResealSecrets seals every Mail connection's client secret again under
// the current master key, if an older one sealed it, for package reseal,
// which the worker runs at start. It returns how many it resealed. A value
// that changed meanwhile is left for the next run.
//
// A client secret that doesn't decrypt fails only its own Mail connection:
// it's logged, recorded as the last error of the Mail connection's
// self-rotation, which then shows as failing to Organization admins, and
// skipped, and the others are still resealed.
func ResealSecrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) (int, error) {
	current := keys.CurrentVersion()
	if current < 1 || current > math.MaxInt32 {
		return 0, fmt.Errorf("master key version %d is out of range: use versions from 1 to %d", current, math.MaxInt32)
	}
	q := dbq.New(pool)
	rows, err := q.ListMailConnectionsToReseal(ctx, int32(current))
	if err != nil {
		return 0, fmt.Errorf("list Mail connection client secrets to reseal: %w", err)
	}
	n := 0
	for _, r := range rows {
		old := secretbox.Sealed{KeyVersion: int(r.ClientSecretKeyVersion), Ciphertext: r.ClientSecretCiphertext}
		plain, err := keys.Open(old, aad(r.OrganizationID))
		if errors.Is(err, secretbox.ErrOpen) {
			if err := recordUnreadable(ctx, q, keys, log, r, err); err != nil {
				return n, err
			}
			continue
		}
		if err != nil {
			return n, fmt.Errorf("reseal the Mail connection client secret of Organization %s: %w", r.OrganizationID, err)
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

// recordUnreadable logs that a Mail connection's client secret doesn't
// decrypt, and records that on the Mail connection's self-rotation.
func recordUnreadable(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring, log *slog.Logger, r dbq.ListMailConnectionsToResealRow, openErr error) error {
	advice := "Lookout can't decrypt the Mail connection's client secret, so it can't send notification email (" + openErr.Error() +
		"). Enter the Mail connection's client secret again, or check that " + keys.Source() +
		" lists the master key version it was saved under."
	log.ErrorContext(ctx, "can't decrypt a Mail connection's client secret: skipped it, and Lookout can't send this Organization's notification email until it's fixed",
		"organization_id", r.OrganizationID, "organization", r.OrganizationSlug,
		"key_version", r.ClientSecretKeyVersion, "error", openErr, "fix", advice)
	_, err := q.EnsureMailSelfRotation(ctx, r.OrganizationID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil // The Mail connection was removed meanwhile.
	case err != nil:
		return fmt.Errorf("create the self-rotation of the Mail connection of Organization %s: %w", r.OrganizationID, err)
	}
	if _, err := q.RecordMailConnectionUnreadable(ctx, dbq.RecordMailConnectionUnreadableParams{
		LastError:      advice,
		OrganizationID: r.OrganizationID,
		KeyVersion:     r.ClientSecretKeyVersion,
		Ciphertext:     r.ClientSecretCiphertext,
	}); err != nil {
		return fmt.Errorf("record that the Mail connection client secret of Organization %s doesn't decrypt: %w", r.OrganizationID, err)
	}
	return nil
}
