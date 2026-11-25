package kvconn

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/prevsecret"
)

// aad binds a sealed client secret to its own Key Vault connection, so it
// can't be copied onto another one, or onto a connection of another kind.
func aad(id uuid.UUID) []byte { return []byte("key-vault-connection:" + id.String()) }

// SealClientSecret seals a client secret of a Key Vault connection, as it's
// stored on its key_vault_connections row, for Service and for package
// selfrotation, which seals the client secrets it creates.
func SealClientSecret(keys *secretbox.Keyring, id uuid.UUID, secret logging.Secret) (version int32, ciphertext []byte, err error) {
	sealed, err := keys.Seal([]byte(secret.Reveal()), aad(id))
	if err != nil {
		return 0, nil, fmt.Errorf("seal the client secret: %w", err)
	}
	if sealed.KeyVersion < 1 || sealed.KeyVersion > math.MaxInt32 {
		return 0, nil, fmt.Errorf("master key version %d is out of range: use versions from 1 to %d", sealed.KeyVersion, math.MaxInt32)
	}
	return int32(sealed.KeyVersion), sealed.Ciphertext, nil
}

// OpenCredentials opens a Key Vault connection's sealed client secret, as
// stored on its key_vault_connections row, for package vaultcreds, which
// reaches vaults with it. It fails with entra.ErrConnectionUnavailable, and
// falls back, with q, as opening an Entra connection's does.
func OpenCredentials(q *dbq.Queries, keys *secretbox.Keyring, id, tenantID, clientID uuid.UUID, version int32, ciphertext []byte) (azure.Credentials, error) {
	secret, err := OpenClientSecret(keys, id, version, ciphertext)
	if err != nil {
		return azure.Credentials{}, err
	}
	return azure.Credentials{
		TenantID: tenantID, ClientID: clientID, ClientSecret: secret,
		Fallback: prevsecret.ForKeyVault(q, id, func(version int32, ciphertext []byte) (logging.Secret, error) {
			return OpenClientSecret(keys, id, version, ciphertext)
		}),
	}, nil
}

// OpenClientSecret opens a client secret sealed for the Key Vault connection:
// its current or previous one, or a self-rotation's pending one.
func OpenClientSecret(keys *secretbox.Keyring, id uuid.UUID, version int32, ciphertext []byte) (logging.Secret, error) {
	plain, err := keys.Open(secretbox.Sealed{KeyVersion: int(version), Ciphertext: ciphertext}, aad(id))
	if err != nil {
		return "", fmt.Errorf("%w for Key Vault connection %s: %w", entra.ErrConnectionUnavailable, id, err)
	}
	return logging.Secret(plain), nil
}

// ResealSecrets checks that every Key Vault connection's client secret
// decrypts, and seals it again under the current master key if an older one
// sealed it, for package reseal, which the worker runs at start. It returns
// how many it resealed. A value that changed meanwhile is left for the next
// run.
//
// It fails, without changing anything more, on a client secret sealed with a
// master key version the keyring doesn't have: that's the keyring's fault,
// not the connection's. A client secret that still doesn't decrypt, such as
// one that was tampered with, fails only its own connection: it's logged,
// marked as unreadable on the connection, where the Organization's admins see
// it, and skipped, and the others are still checked. One that decrypts again
// has its mark cleared.
func ResealSecrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, log *slog.Logger) (int, error) {
	current := keys.CurrentVersion()
	if current < 1 || current > math.MaxInt32 {
		return 0, fmt.Errorf("master key version %d is out of range: use versions from 1 to %d", current, math.MaxInt32)
	}
	q := dbq.New(pool)
	rows, err := q.ListKeyVaultConnectionSecrets(ctx)
	if err != nil {
		return 0, fmt.Errorf("list Key Vault connection client secrets to check: %w", err)
	}
	n := 0
	for _, r := range rows {
		if err := keys.CheckVersion(int(r.ClientSecretKeyVersion)); err != nil {
			return n, fmt.Errorf("open the client secret of Key Vault connection %s: %w", r.ID, err)
		}
		old := secretbox.Sealed{KeyVersion: int(r.ClientSecretKeyVersion), Ciphertext: r.ClientSecretCiphertext}
		plain, err := keys.Open(old, aad(r.ID))
		if errors.Is(err, secretbox.ErrOpen) {
			if err := markUnreadable(ctx, q, keys, log, r, err); err != nil {
				return n, err
			}
			continue
		}
		if err != nil {
			return n, fmt.Errorf("open the client secret of Key Vault connection %s: %w", r.ID, err)
		}
		if r.ClientSecretUnreadableAt != nil {
			if err := ClearUnreadable(ctx, q, r.ID, r.ClientSecretKeyVersion, r.ClientSecretCiphertext); err != nil {
				clear(plain)
				return n, err
			}
			log.InfoContext(ctx, "a Key Vault connection's client secret decrypts again", "organization_id", r.OrganizationID,
				"key_vault_connection_id", r.ID, "key_version", r.ClientSecretKeyVersion)
		}
		if int(r.ClientSecretKeyVersion) == current {
			clear(plain)
			continue
		}
		sealed, err := keys.Seal(plain, aad(r.ID))
		clear(plain)
		if err != nil {
			return n, fmt.Errorf("reseal the client secret of Key Vault connection %s: %w", r.ID, err)
		}
		changed, err := q.ResealKeyVaultConnectionSecret(ctx, dbq.ResealKeyVaultConnectionSecretParams{
			ID:            r.ID,
			OldVersion:    r.ClientSecretKeyVersion,
			OldCiphertext: r.ClientSecretCiphertext,
			NewVersion:    int32(current),
			NewCiphertext: sealed.Ciphertext,
		})
		if err != nil {
			return n, fmt.Errorf("store the resealed client secret of Key Vault connection %s: %w", r.ID, err)
		}
		n += int(changed)
	}
	if n > 0 {
		log.InfoContext(ctx, "resealed Key Vault connection client secrets under the current master key", "resealed", n, "key_version", current)
	}
	return n, nil
}

// markUnreadable logs that a Key Vault connection's client secret doesn't
// decrypt, and marks it so on the connection.
func markUnreadable(ctx context.Context, q *dbq.Queries, keys *secretbox.Keyring, log *slog.Logger, r dbq.ListKeyVaultConnectionSecretsRow, openErr error) error {
	reason := UnreadableAdvice(keys, r.ClientSecretKeyVersion, openErr)
	log.ErrorContext(ctx, "can't decrypt a Key Vault connection's client secret: skipped it, and Lookout can't reach the vaults that use it until it's fixed",
		"organization_id", r.OrganizationID, "key_vault_connection_id", r.ID, "key_version", r.ClientSecretKeyVersion, "error", openErr, "fix", reason)
	if _, err := q.MarkKeyVaultConnectionUnreadable(ctx, dbq.MarkKeyVaultConnectionUnreadableParams{
		Reason: reason, ID: r.ID, KeyVersion: r.ClientSecretKeyVersion, Ciphertext: r.ClientSecretCiphertext,
	}); err != nil {
		return fmt.Errorf("mark the client secret of Key Vault connection %s unreadable: %w", r.ID, err)
	}
	return nil
}

// ClearUnreadable clears the mark on a Key Vault connection whose client
// secret, as it was read, decrypted.
func ClearUnreadable(ctx context.Context, q *dbq.Queries, id uuid.UUID, version int32, ciphertext []byte) error {
	if _, err := q.ClearKeyVaultConnectionUnreadable(ctx, dbq.ClearKeyVaultConnectionUnreadableParams{
		ID: id, KeyVersion: version, Ciphertext: ciphertext,
	}); err != nil {
		return fmt.Errorf("clear the unreadable mark of Key Vault connection %s: %w", id, err)
	}
	return nil
}

// UnreadableAdvice is what Organization admins see when Lookout can't decrypt
// a Key Vault connection's client secret, sealed under master key version
// keyVersion: why, and what to do. openErr is OpenCredentials' error. It never
// holds the value.
func UnreadableAdvice(keys *secretbox.Keyring, keyVersion int32, openErr error) string {
	return fmt.Sprintf("Lookout can't decrypt this Key Vault connection's client secret, so it can't reach the vaults that use it (%s). "+
		"Enter the connection's client secret again, or check that %s lists master key version %d.",
		secretbox.Reason(openErr), keys.Source(), keyVersion)
}

// TallySecrets adds whether each Key Vault connection's client secret
// decrypts to tally, by master key version, for package keycheck, which won't
// record a key check value for a version none of whose stored values
// decrypts. It changes nothing.
func TallySecrets(ctx context.Context, pool *pgxpool.Pool, keys *secretbox.Keyring, tally secretbox.Tally) error {
	rows, err := dbq.New(pool).ListKeyVaultConnectionSecrets(ctx)
	if err != nil {
		return fmt.Errorf("list Key Vault connection client secrets to check: %w", err)
	}
	for _, r := range rows {
		tally.Add(int(r.ClientSecretKeyVersion), OpensClientSecret(keys, r.ID, r.ClientSecretKeyVersion, r.ClientSecretCiphertext))
	}
	return nil
}

// OpensClientSecret reports whether keys open a client secret sealed for the
// Key Vault connection, as stored on its key_vault_connections row or as a
// self-rotation's pending one. It clears what it opened.
func OpensClientSecret(keys *secretbox.Keyring, id uuid.UUID, version int32, ciphertext []byte) bool {
	plain, err := keys.Open(secretbox.Sealed{KeyVersion: int(version), Ciphertext: ciphertext}, aad(id))
	clear(plain)
	return err == nil
}
