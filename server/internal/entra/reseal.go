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

// ResealSecrets checks that every Entra connection's client secret
// decrypts, and seals it again under the current master key if an older one
// sealed it, for package reseal, which the worker runs at start. It returns
// how many it resealed. A value that changed meanwhile is left for the next
// run.
//
// A client secret that doesn't decrypt fails only its own connection: it's
// logged, marked as unreadable on its Entra tenant, where Organization
// admins see it, and skipped, and the others are still checked. One that
// decrypts again, such as once the missing master key is configured, has
// its mark cleared.
func ResealSecrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) (int, error) {
	current := keys.CurrentVersion()
	if current < 1 || current > math.MaxInt32 {
		return 0, fmt.Errorf("master key version %d is out of range: use versions from 1 to %d", current, math.MaxInt32)
	}
	q := dbq.New(pool)
	rows, err := q.ListEntraConnectionSecrets(ctx)
	if err != nil {
		return 0, fmt.Errorf("list connection client secrets to check: %w", err)
	}
	n := 0
	for _, r := range rows {
		old := secretbox.Sealed{KeyVersion: int(r.ClientSecretKeyVersion), Ciphertext: r.ClientSecretCiphertext}
		plain, err := keys.Open(old, aad(r.TenantID))
		if errors.Is(err, secretbox.ErrOpen) {
			if err := markUnreadable(ctx, q, keys, log, r, err); err != nil {
				return n, err
			}
			continue
		}
		if err != nil {
			return n, fmt.Errorf("open the client secret of Entra tenant %s: %w", r.TenantID, err)
		}
		if r.ClientSecretUnreadableAt != nil {
			if _, err := q.ClearEntraConnectionUnreadable(ctx, dbq.ClearEntraConnectionUnreadableParams{
				TenantID: r.TenantID, KeyVersion: r.ClientSecretKeyVersion, Ciphertext: r.ClientSecretCiphertext,
			}); err != nil {
				clear(plain)
				return n, fmt.Errorf("clear the unreadable mark of Entra tenant %s: %w", r.TenantID, err)
			}
			log.InfoContext(ctx, "an Entra connection's client secret decrypts again", "organization_id", r.OrganizationID,
				"tenant_id", r.TenantID, "entra_tenant", r.DisplayName, "key_version", r.ClientSecretKeyVersion)
		}
		if int(r.ClientSecretKeyVersion) == current {
			clear(plain)
			continue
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

// markUnreadable logs that an Entra connection's client secret doesn't
// decrypt, and marks it so on its Entra tenant.
func markUnreadable(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring, log *slog.Logger, r dbq.ListEntraConnectionSecretsRow, openErr error) error {
	reason := unreadableAdvice(keys, r.ClientSecretKeyVersion, openErr)
	log.ErrorContext(ctx, "can't decrypt an Entra connection's client secret: skipped it, and Lookout can't reach its Entra tenant until it's fixed",
		"organization_id", r.OrganizationID, "tenant_id", r.TenantID, "entra_tenant", r.DisplayName,
		"key_version", r.ClientSecretKeyVersion, "error", openErr, "fix", reason)
	if _, err := q.MarkEntraConnectionUnreadable(ctx, dbq.MarkEntraConnectionUnreadableParams{
		Reason:     reason,
		TenantID:   r.TenantID,
		KeyVersion: r.ClientSecretKeyVersion,
		Ciphertext: r.ClientSecretCiphertext,
	}); err != nil {
		return fmt.Errorf("mark the client secret of Entra tenant %s unreadable: %w", r.TenantID, err)
	}
	return nil
}

// unreadableAdvice is what Organization admins see when Lookout can't
// decrypt an Entra connection's client secret, sealed under master key
// version: why, and what to do. It never holds the value.
func unreadableAdvice(keys *secretbox.Keyring, version int32, openErr error) string {
	msg := "Lookout can't decrypt this Entra connection's client secret, so it can't reach the Entra tenant (" + openFailure(openErr) +
		"). Enter the connection's client secret again, or check that " + keys.Source() +
		fmt.Sprintf(" lists master key version %d.", version)
	if len(msg) > maxErrorLength {
		msg = msg[:maxErrorLength]
	}
	return msg
}

// openFailure is why a sealed value didn't open, from an error wrapping
// secretbox.ErrOpen, without what wraps it.
func openFailure(err error) string {
	reason := err.Error()
	if i := strings.Index(reason, secretbox.ErrOpen.Error()); i >= 0 {
		reason = reason[i:]
	}
	return reason
}
