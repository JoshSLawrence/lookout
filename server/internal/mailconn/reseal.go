package mailconn

import (
	"context"
	"fmt"
	"log/slog"
	"math"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// ResealSecrets seals every Mail connection's client secret again under
// the current master key, if an older one sealed it. The worker runs it at
// start, after entra.ResealSecrets, so an old master key can be retired:
// once it has run with the new key configured, the old one can be dropped
// from LOOKOUT_MASTER_KEY. It returns how many it resealed. A value that
// changed meanwhile is left for the next run.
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
