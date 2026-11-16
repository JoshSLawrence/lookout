package entra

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

// ResealSecrets seals every Entra connection's client secret again under
// the current master key, if an older one sealed it, for package reseal,
// which the worker runs at start. It returns how many it resealed. A value
// that changed meanwhile is left for the next run.
//
// A client secret that doesn't decrypt fails only its own connection: it's
// logged, recorded as its Entra tenant's sync error, where Organization
// admins see it, and skipped, and the others are still resealed.
func ResealSecrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) (int, error) {
	current := keys.CurrentVersion()
	if current < 1 || current > math.MaxInt32 {
		return 0, fmt.Errorf("master key version %d is out of range: use versions from 1 to %d", current, math.MaxInt32)
	}
	q := dbq.New(pool)
	rows, err := q.ListEntraConnectionsToReseal(ctx, int32(current))
	if err != nil {
		return 0, fmt.Errorf("list connection client secrets to reseal: %w", err)
	}
	n := 0
	for _, r := range rows {
		old := secretbox.Sealed{KeyVersion: int(r.ClientSecretKeyVersion), Ciphertext: r.ClientSecretCiphertext}
		plain, err := keys.Open(old, aad(r.TenantID))
		if errors.Is(err, secretbox.ErrOpen) {
			if err := recordUnreadable(ctx, q, keys, log, r, err); err != nil {
				return n, err
			}
			continue
		}
		if err != nil {
			return n, fmt.Errorf("reseal the client secret of Entra tenant %s: %w", r.TenantID, err)
		}
		sealed, err := keys.Seal(plain, aad(r.TenantID))
		clear(plain)
		if err != nil {
			return n, fmt.Errorf("reseal the client secret of Entra tenant %s: %w", r.TenantID, err)
		}
		changed, err := q.ResealEntraConnectionSecret(ctx, dbq.ResealEntraConnectionSecretParams{
			TenantID:      r.TenantID,
			OldVersion:    r.ClientSecretKeyVersion,
			OldCiphertext: r.ClientSecretCiphertext,
			NewVersion:    int32(current),
			NewCiphertext: sealed.Ciphertext,
		})
		if err != nil {
			return n, fmt.Errorf("store the resealed client secret of Entra tenant %s: %w", r.TenantID, err)
		}
		n += int(changed)
	}
	if n > 0 {
		log.InfoContext(ctx, "resealed connection client secrets under the current master key", "resealed", n, "key_version", current)
	}
	return n, nil
}

// recordUnreadable logs that an Entra connection's client secret doesn't
// decrypt, and records that as its Entra tenant's sync error.
func recordUnreadable(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring, log *slog.Logger, r dbq.ListEntraConnectionsToResealRow, openErr error) error {
	advice := unreadableAdvice(keys, openErr)
	log.ErrorContext(ctx, "can't decrypt an Entra connection's client secret: skipped it, and Lookout can't reach its Entra tenant until it's fixed",
		"organization_id", r.OrganizationID, "tenant_id", r.TenantID, "entra_tenant", r.DisplayName,
		"key_version", r.ClientSecretKeyVersion, "error", openErr, "fix", advice)
	if _, err := q.RecordEntraConnectionUnreadable(ctx, dbq.RecordEntraConnectionUnreadableParams{
		Error:      advice,
		TenantID:   r.TenantID,
		KeyVersion: r.ClientSecretKeyVersion,
		Ciphertext: r.ClientSecretCiphertext,
	}); err != nil {
		return fmt.Errorf("record that the client secret of Entra tenant %s doesn't decrypt: %w", r.TenantID, err)
	}
	return nil
}

// unreadableAdvice is what Organization admins see when Lookout can't
// decrypt an Entra connection's client secret: why, and what to do. It
// never holds the value.
func unreadableAdvice(keys *secretbox.Keyring, openErr error) string {
	// Only secretbox's reason, without what wraps it.
	reason := openErr.Error()
	if i := strings.Index(reason, secretbox.ErrOpen.Error()); i >= 0 {
		reason = reason[i:]
	}
	msg := "Lookout can't decrypt this Entra connection's client secret, so it can't reach the Entra tenant (" + reason +
		"). Enter the connection's client secret again, or check that " + keys.Source() +
		" lists the master key version it was saved under."
	if len(msg) > maxErrorLength {
		msg = msg[:maxErrorLength]
	}
	return msg
}
