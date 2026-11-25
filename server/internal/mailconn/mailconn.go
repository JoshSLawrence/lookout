// Package mailconn manages each Organization's Mail connection (ADR-0003):
// the app registration, client secret and shared mailbox it sends
// notification email through.
//
// The client secret is sealed with package secretbox, bound to the
// Organization with the AAD mail-connection:<Organization ID>, as soon as
// it arrives. Only Credentials opens it,
// for a Mailer to send with; nothing returns it to the API.
package mailconn

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/prevsecret"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// MaxClientSecretLength bounds the client secret people paste in. Entra's
// are 40 characters.
const MaxClientSecretLength = 1024

// Errors. The HTTP API turns each into a status and a message saying what
// to do.
var (
	// ErrNotConfigured means the Organization has no Mail connection.
	ErrNotConfigured = errors.New("the Organization has no Mail connection")
	// ErrClientSecretRequired means a new Mail connection was given no
	// client secret.
	ErrClientSecretRequired = errors.New("a new Mail connection needs a client secret")
	ErrInvalidClientSecret  = errors.New("invalid client secret")
	ErrInvalidSender        = errors.New("invalid sender mailbox")
	// ErrConflict means another Organization admin created the Mail
	// connection at the same moment.
	ErrConflict = errors.New("the Mail connection was saved by someone else at the same time")
	// ErrClaimedAppRegistration means the client ID is an app registration
	// a Team claims. ClaimedAppError says which.
	ErrClaimedAppRegistration = errors.New("the client ID is a claimed app registration's")
)

// ClaimedAppError means the client ID being saved is that of an app
// registration a Team claims. A Mail connection's app registration can
// never be claimed, so the Team must release it first. It matches
// ErrClaimedAppRegistration.
type ClaimedAppError struct {
	AppRegistration string
	Team            string
}

func (e *ClaimedAppError) Error() string {
	return fmt.Sprintf("the app registration %s is claimed by the %s Team", e.AppRegistration, e.Team)
}

// Is makes errors.Is(err, ErrClaimedAppRegistration) true.
func (e *ClaimedAppError) Is(target error) bool { return target == ErrClaimedAppRegistration }

// KeyVaultConnectionError means the client ID being saved is that of one of
// the Organization's Key Vault connections: the Mail connection stays separate
// (ADR-0003).
type KeyVaultConnectionError struct {
	// DisplayName is the Key Vault connection's.
	DisplayName string
}

func (e *KeyVaultConnectionError) Error() string {
	return fmt.Sprintf("the client ID is the Key Vault connection %s's", e.DisplayName)
}

// Settings are what an Organization admin enters.
type Settings struct {
	TenantID      uuid.UUID
	ClientID      uuid.UUID
	SenderMailbox string
	// ClientSecret is empty to keep the stored one.
	ClientSecret logging.Secret
}

// Service manages Mail connections.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
	keys *secretbox.Keyring
}

// New returns a Service that seals client secrets with keys.
func New(pool *pgxpool.Pool, keys *secretbox.Keyring) *Service {
	return &Service{pool: pool, q: dbq.New(pool), keys: keys}
}

// aad binds a sealed client secret to its Organization's Mail connection,
// so a ciphertext copied onto another Organization's row won't open.
func aad(orgID uuid.UUID) []byte { return []byte("mail-connection:" + orgID.String()) }

// Get returns the Organization's Mail connection, or ErrNotConfigured.
// Only Organization admins can.
func (s *Service) Get(ctx context.Context, m tenancy.Membership) (dbq.GetMailConnectionRow, error) {
	if !m.IsAdmin() {
		return dbq.GetMailConnectionRow{}, tenancy.ErrForbidden
	}
	return s.get(ctx, s.q, m.OrgID)
}

func (s *Service) get(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) (dbq.GetMailConnectionRow, error) {
	row, err := q.GetMailConnection(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.GetMailConnectionRow{}, ErrNotConfigured
	}
	if err != nil {
		return dbq.GetMailConnectionRow{}, fmt.Errorf("read the Mail connection: %w", err)
	}
	return row, nil
}

// Set creates or changes the Organization's Mail connection. A new one
// needs a client secret; an empty one keeps the stored client secret. Only
// Organization admins can, and each change is audited, without the client
// secret.
func (s *Service) Set(ctx context.Context, m tenancy.Membership, in Settings) (dbq.GetMailConnectionRow, error) {
	if !m.IsAdmin() {
		return dbq.GetMailConnectionRow{}, tenancy.ErrForbidden
	}
	sender, err := mail.ParseAddress(in.SenderMailbox)
	if err != nil {
		return dbq.GetMailConnectionRow{}, ErrInvalidSender
	}
	secret := strings.TrimSpace(in.ClientSecret.Reveal())
	if utf8.RuneCountInString(secret) > MaxClientSecretLength || strings.ContainsAny(secret, "\r\n") {
		return dbq.GetMailConnectionRow{}, ErrInvalidClientSecret
	}

	var row dbq.GetMailConnectionRow
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		before, err := q.LockMailConnection(ctx, m.OrgID)
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read the Mail connection: %w", err)
		}
		if !exists && secret == "" {
			return ErrClientSecretRequired
		}
		// Claims change under the same Organization lock, so none can land
		// between this check and the save.
		claimed, err := q.ListClaimedAppRegistrationsWithClientID(ctx, dbq.ListClaimedAppRegistrationsWithClientIDParams{
			OrganizationID: m.OrgID, ClientID: in.ClientID,
		})
		if err != nil {
			return fmt.Errorf("check whether a Team claims the app registration: %w", err)
		}
		if len(claimed) > 0 {
			return &ClaimedAppError{AppRegistration: claimed[0].DisplayName, Team: claimed[0].TeamName}
		}
		// Key Vault connections are added under the same lock too.
		used, err := q.ListKeyVaultConnectionsWithClientID(ctx, dbq.ListKeyVaultConnectionsWithClientIDParams{
			OrganizationID: m.OrgID, ClientID: in.ClientID,
		})
		if err != nil {
			return fmt.Errorf("check whether a Key Vault connection has the client ID: %w", err)
		}
		if len(used) > 0 {
			return &KeyVaultConnectionError{DisplayName: used[0]}
		}

		var sealed *secretbox.Sealed
		var version int32
		if secret != "" {
			v, err := s.keys.Seal([]byte(secret), aad(m.OrgID))
			if err != nil {
				return fmt.Errorf("encrypt the client secret: %w", err)
			}
			if v.KeyVersion < 1 || v.KeyVersion > math.MaxInt32 {
				return fmt.Errorf("master key version %d is out of range", v.KeyVersion)
			}
			sealed, version = &v, int32(v.KeyVersion)
		}

		action := audit.MailConnectionUpdated
		if exists {
			p := dbq.UpdateMailConnectionParams{
				OrganizationID: m.OrgID,
				TenantID:       in.TenantID,
				ClientID:       in.ClientID,
				SenderMailbox:  sender,
				UpdatedBy:      m.AccountID,
			}
			if sealed != nil {
				p.Ciphertext, p.KeyVersion = sealed.Ciphertext, &version
			}
			err = q.UpdateMailConnection(ctx, p)
		} else {
			action = audit.MailConnectionCreated
			err = q.CreateMailConnection(ctx, dbq.CreateMailConnectionParams{
				OrganizationID:         m.OrgID,
				TenantID:               in.TenantID,
				ClientID:               in.ClientID,
				SenderMailbox:          sender,
				ClientSecretCiphertext: sealed.Ciphertext,
				ClientSecretKeyVersion: version,
				UpdatedBy:              m.AccountID,
			})
		}
		if err != nil {
			return fmt.Errorf("save the Mail connection: %w", err)
		}
		// The first Mail connection starts the Allowed domains with its
		// sender mailbox's, unless an Organization admin chose them already.
		seeded := false
		if !exists {
			n, err := q.SeedExtraAddressDomains(ctx, dbq.SeedExtraAddressDomainsParams{OrganizationID: m.OrgID, SenderMailbox: sender})
			if err != nil {
				return fmt.Errorf("allow the sender mailbox's domain for extra addresses: %w", err)
			}
			seeded = n > 0
		}
		// What self-rotation knew about the old app registration or client
		// secret no longer holds.
		if exists && (sealed != nil || before.TenantID != in.TenantID || before.ClientID != in.ClientID) {
			if err := q.ResetMailSelfRotation(ctx, m.OrgID); err != nil {
				return fmt.Errorf("reset the Mail connection's self-rotation: %w", err)
			}
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        audit.Account(m.AccountID, audit.RoleOrganizationAdmin),
			Action:       action,
			TargetType:   audit.TargetMailConnection,
			TargetID:     m.OrgID.String(),
			Related:      audit.ForEntraTenant(in.TenantID),
			Details: map[string]any{
				"tenantId":            in.TenantID,
				"clientId":            in.ClientID,
				"senderMailbox":       sender,
				"clientSecretChanged": sealed != nil,
				// Whether it allowed the sender mailbox's domain for extra
				// addresses.
				"allowedDomainAdded": seeded,
			},
		}); err != nil {
			return err
		}
		row, err = s.get(ctx, q, m.OrgID)
		return err
	})
	if err != nil {
		return dbq.GetMailConnectionRow{}, err
	}
	return row, nil
}

// Credentials returns what a Mailer needs to send through the
// Organization's Mail connection, with the client secret decrypted, or
// ErrNotConfigured. It's for sending only: never return its result to a
// client.
func (s *Service) Credentials(ctx context.Context, orgID uuid.UUID) (mail.Connection, error) {
	row, err := s.get(ctx, s.q, orgID)
	if err != nil {
		return mail.Connection{}, err
	}
	secret, err := s.keys.Open(secretbox.Sealed{KeyVersion: int(row.ClientSecretKeyVersion), Ciphertext: row.ClientSecretCiphertext}, aad(orgID))
	if err != nil {
		return mail.Connection{}, fmt.Errorf("decrypt the Mail connection's client secret: check that %s is the key it was saved under, or enter the client secret again: %w", s.keys.Source(), err)
	}
	return mail.Connection{
		TenantID:     row.TenantID.String(),
		ClientID:     row.ClientID.String(),
		ClientSecret: logging.Secret(secret),
		Fallback: prevsecret.ForMail(s.q, orgID, func(version int32, ciphertext []byte) (logging.Secret, error) {
			return OpenClientSecret(s.keys, orgID, version, ciphertext)
		}),
		Sender: row.SenderMailbox,
	}, nil
}

// SealClientSecret seals a client secret of the Organization's Mail
// connection, as it's stored on its mail_connections row, for package
// selfrotation, which seals the client secrets it creates.
func SealClientSecret(keys *secretbox.Keyring, orgID uuid.UUID, secret logging.Secret) (version int32, ciphertext []byte, err error) {
	v, err := keys.Seal([]byte(secret.Reveal()), aad(orgID))
	if err != nil {
		return 0, nil, fmt.Errorf("encrypt the client secret: %w", err)
	}
	if v.KeyVersion < 1 || v.KeyVersion > math.MaxInt32 {
		return 0, nil, fmt.Errorf("master key version %d is out of range", v.KeyVersion)
	}
	return int32(v.KeyVersion), v.Ciphertext, nil
}

// OpenClientSecret opens a client secret sealed for the Organization's Mail
// connection: its current or previous one, or a self-rotation's pending one.
// Never return it to a client.
func OpenClientSecret(keys *secretbox.Keyring, orgID uuid.UUID, version int32, ciphertext []byte) (logging.Secret, error) {
	plain, err := keys.Open(secretbox.Sealed{KeyVersion: int(version), Ciphertext: ciphertext}, aad(orgID))
	if err != nil {
		return "", fmt.Errorf("decrypt the Mail connection's client secret: check that %s is the key it was saved under, or enter the client secret again: %w", keys.Source(), err)
	}
	return logging.Secret(plain), nil
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(s.q.WithTx(tx)); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrConflict
		}
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
