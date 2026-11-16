package entra

import (
	"context"
	"fmt"
	"log/slog"
	"math"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// ResealSecrets seals every Entra connection's client secret again under
// the current master key, if an older one sealed it. Run at worker start, it
// lets an old master key be retired: once it has run with the new key
// configured, the old one can be dropped from LOOKOUT_MASTER_KEY. It returns
// how many it resealed. A value that changed meanwhile is left for the next
// run.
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
