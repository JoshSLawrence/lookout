// Package entra manages the Entra tenants registered to Organizations:
// their Entra connections (ADR-0003), the write mode each connection's
// permissions give (ADR-0005), and the Postgres mirror of their app
// registrations that the worker keeps current (ADR-0001).
//
// Service is what the API uses: registration, Test connection, the sign-in
// gate's TenantPolicy, and read-only access to the mirror. Syncer is what
// the worker uses to sync one Entra tenant.
//
// Connection client secrets are sealed with the master key (package
// secretbox), bound to their Entra tenant's ID, and never leave this
// package except to authenticate to Entra.
package entra

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Errors. The HTTP API turns each into a status and a message saying what
// to do. tenancy.ErrNotFound and tenancy.ErrForbidden mean what they mean
// there.
var (
	ErrAlreadyRegistered     = errors.New("the Entra tenant is already registered to an Organization")
	ErrInvalidDisplayName    = errors.New("invalid Entra tenant display name")
	ErrInvalidTenantID       = errors.New("invalid tenant ID")
	ErrInvalidClientID       = errors.New("invalid client ID")
	ErrInvalidClientSecret   = errors.New("invalid client secret")
	ErrClientSecretRequired  = errors.New("a new client ID needs its client secret")
	ErrConfirmationMismatch  = errors.New("confirmation doesn't match the Entra tenant's display name")
	ErrInvalidCursor         = errors.New("invalid cursor")
	errConnectionUnavailable = errors.New("can't open the connection's client secret")
)

// Limits on what people type.
const (
	MaxDisplayNameLength  = 100
	MaxClientSecretLength = 1024
)

// Service manages Entra tenants for the API.
type Service struct {
	pool  *pgxpool.Pool
	q     *dbq.Queries
	keys  *secretbox.Keyring
	graph azure.Graph
	log   *slog.Logger
}

// New returns a Service. keys seals connection client secrets; graph
// reaches Entra for Test connection.
func New(pool *pgxpool.Pool, keys *secretbox.Keyring, graph azure.Graph, log *slog.Logger) *Service {
	return &Service{pool: pool, q: dbq.New(pool), keys: keys, graph: graph, log: log}
}

// Tenant is a registered Entra tenant, with how many app registrations the
// mirror holds for it.
type Tenant struct {
	dbq.EntraTenant
	AppRegistrations int64
}

// Registration is what an Organization admin enters to register an Entra
// tenant.
type Registration struct {
	TenantID       uuid.UUID
	DisplayName    string
	UsersMaySignIn bool
	ClientID       uuid.UUID
	ClientSecret   logging.Secret
}

// Update changes an Entra tenant. Nil fields stay as they are. A new client
// ID needs its client secret too.
type Update struct {
	DisplayName    *string
	UsersMaySignIn *bool
	ClientID       *uuid.UUID
	ClientSecret   *logging.Secret
}

// AllowsSignIn implements signin.TenantPolicy: whether the Entra tenant is
// registered to an Organization with "users may sign in" turned on.
func (s *Service) AllowsSignIn(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	ok, err := s.q.EntraTenantAllowsSignIn(ctx, tenantID)
	if err != nil {
		return false, fmt.Errorf("check whether the Entra tenant lets its users sign in: %w", err)
	}
	return ok, nil
}

// List returns the Organization's Entra tenants, by display name.
func (s *Service) List(ctx context.Context, m tenancy.Membership) ([]Tenant, error) {
	rows, err := s.q.ListEntraTenants(ctx, m.OrgID)
	if err != nil {
		return nil, fmt.Errorf("list Entra tenants: %w", err)
	}
	counts, err := s.counts(ctx, m.OrgID)
	if err != nil {
		return nil, err
	}
	out := make([]Tenant, len(rows))
	for i, r := range rows {
		out[i] = Tenant{EntraTenant: r, AppRegistrations: counts[r.TenantID]}
	}
	return out, nil
}

// Get returns one of the Organization's Entra tenants, or
// tenancy.ErrNotFound.
func (s *Service) Get(ctx context.Context, m tenancy.Membership, tenantID uuid.UUID) (Tenant, error) {
	row, err := s.q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: tenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Tenant{}, tenancy.ErrNotFound
	}
	if err != nil {
		return Tenant{}, fmt.Errorf("read Entra tenant: %w", err)
	}
	return s.withCount(ctx, row)
}

func (s *Service) withCount(ctx context.Context, row dbq.EntraTenant) (Tenant, error) {
	counts, err := s.counts(ctx, row.OrganizationID)
	if err != nil {
		return Tenant{}, err
	}
	return Tenant{EntraTenant: row, AppRegistrations: counts[row.TenantID]}, nil
}

func (s *Service) counts(ctx context.Context, orgID uuid.UUID) (map[uuid.UUID]int64, error) {
	rows, err := s.q.CountAppRegistrationsByEntraTenant(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("count app registrations: %w", err)
	}
	out := make(map[uuid.UUID]int64, len(rows))
	for _, r := range rows {
		out[r.EntraTenantID] = r.AppRegistrations
	}
	return out, nil
}

func cleanDisplayName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxDisplayNameLength {
		return "", ErrInvalidDisplayName
	}
	return name, nil
}

func cleanSecret(secret logging.Secret) (logging.Secret, error) {
	v := strings.TrimSpace(secret.Reveal())
	if v == "" || len(v) > MaxClientSecretLength {
		return "", ErrInvalidClientSecret
	}
	return logging.Secret(v), nil
}

// aad binds a sealed connection client secret to its Entra tenant, so it
// can't be copied onto another one.
func aad(tenantID uuid.UUID) []byte { return []byte("entra-connection:" + tenantID.String()) }

// sealedSecret is a sealed client secret, as Postgres stores it.
type sealedSecret struct {
	version    int32
	ciphertext []byte
}

func (s *Service) seal(tenantID uuid.UUID, secret logging.Secret) (sealedSecret, error) {
	sealed, err := s.keys.Seal([]byte(secret.Reveal()), aad(tenantID))
	if err != nil {
		return sealedSecret{}, fmt.Errorf("seal the client secret: %w", err)
	}
	if sealed.KeyVersion < 1 || sealed.KeyVersion > math.MaxInt32 {
		return sealedSecret{}, fmt.Errorf("master key version %d is out of range: use versions from 1 to %d", sealed.KeyVersion, math.MaxInt32)
	}
	return sealedSecret{version: int32(sealed.KeyVersion), ciphertext: sealed.Ciphertext}, nil
}

// Register registers an Entra tenant to the Organization. Only
// Organization admins can, and an Entra tenant can belong to only one
// Organization.
func (s *Service) Register(ctx context.Context, m tenancy.Membership, r Registration) (Tenant, error) {
	if !m.IsAdmin() {
		return Tenant{}, tenancy.ErrForbidden
	}
	name, err := cleanDisplayName(r.DisplayName)
	if err != nil {
		return Tenant{}, err
	}
	if r.TenantID == uuid.Nil {
		return Tenant{}, ErrInvalidTenantID
	}
	if r.ClientID == uuid.Nil {
		return Tenant{}, ErrInvalidClientID
	}
	secret, err := cleanSecret(r.ClientSecret)
	if err != nil {
		return Tenant{}, err
	}
	sealed, err := s.seal(r.TenantID, secret)
	if err != nil {
		return Tenant{}, err
	}

	var row dbq.EntraTenant
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		var err error
		row, err = q.CreateEntraTenant(ctx, dbq.CreateEntraTenantParams{
			TenantID:               r.TenantID,
			OrganizationID:         m.OrgID,
			DisplayName:            name,
			UsersMaySignIn:         r.UsersMaySignIn,
			ClientID:               r.ClientID,
			ClientSecretKeyVersion: sealed.version,
			ClientSecretCiphertext: sealed.ciphertext,
			CreatedBy:              &m.AccountID,
		})
		if isUniqueViolation(err, "entra_tenants_pkey") {
			return ErrAlreadyRegistered
		}
		if err != nil {
			return fmt.Errorf("register Entra tenant: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.EntraTenantRegistered,
			TargetType:   audit.TargetEntraTenant,
			TargetID:     row.TenantID.String(),
			Details: map[string]any{
				"displayName":    row.DisplayName,
				"usersMaySignIn": row.UsersMaySignIn,
				"clientId":       row.ClientID.String(),
			},
		})
	})
	if err != nil {
		return Tenant{}, err
	}
	s.log.InfoContext(ctx, "registered an Entra tenant", "organization_id", m.OrgID, "tenant_id", row.TenantID)
	return Tenant{EntraTenant: row}, nil
}

// Update changes an Entra tenant's display name, sign-in setting or Entra
// connection. Only Organization admins can.
func (s *Service) Update(ctx context.Context, m tenancy.Membership, tenantID uuid.UUID, u Update) (Tenant, error) {
	if !m.IsAdmin() {
		return Tenant{}, tenancy.ErrForbidden
	}
	var name string
	if u.DisplayName != nil {
		var err error
		if name, err = cleanDisplayName(*u.DisplayName); err != nil {
			return Tenant{}, err
		}
	}
	if u.ClientID != nil && *u.ClientID == uuid.Nil {
		return Tenant{}, ErrInvalidClientID
	}
	var secret logging.Secret
	if u.ClientSecret != nil {
		var err error
		if secret, err = cleanSecret(*u.ClientSecret); err != nil {
			return Tenant{}, err
		}
	}

	var row dbq.EntraTenant
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		before, err := q.GetEntraTenantForUpdate(ctx, dbq.GetEntraTenantForUpdateParams{OrganizationID: m.OrgID, TenantID: tenantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read Entra tenant: %w", err)
		}
		row = before
		changes := map[string]any{}

		newName, newSignIn := before.DisplayName, before.UsersMaySignIn
		if u.DisplayName != nil && name != before.DisplayName {
			newName = name
			changes["displayName"] = map[string]any{"from": before.DisplayName, "to": name}
		}
		if u.UsersMaySignIn != nil && *u.UsersMaySignIn != before.UsersMaySignIn {
			newSignIn = *u.UsersMaySignIn
			changes["usersMaySignIn"] = map[string]any{"from": before.UsersMaySignIn, "to": newSignIn}
		}
		if len(changes) > 0 {
			row, err = q.UpdateEntraTenant(ctx, dbq.UpdateEntraTenantParams{
				OrganizationID: m.OrgID, TenantID: tenantID, DisplayName: newName, UsersMaySignIn: newSignIn,
			})
			if err != nil {
				return fmt.Errorf("update Entra tenant: %w", err)
			}
		}

		clientID := before.ClientID
		if u.ClientID != nil {
			clientID = *u.ClientID
		}
		if clientID != before.ClientID && u.ClientSecret == nil {
			return ErrClientSecretRequired
		}
		if u.ClientSecret != nil {
			sealed, err := s.seal(tenantID, secret)
			if err != nil {
				return err
			}
			row, err = q.SetEntraConnection(ctx, dbq.SetEntraConnectionParams{
				OrganizationID:         m.OrgID,
				TenantID:               tenantID,
				ClientID:               clientID,
				ClientSecretKeyVersion: sealed.version,
				ClientSecretCiphertext: sealed.ciphertext,
			})
			if err != nil {
				return fmt.Errorf("update the Entra connection: %w", err)
			}
			if clientID != before.ClientID {
				changes["clientId"] = map[string]any{"from": before.ClientID.String(), "to": clientID.String()}
			}
			changes["clientSecret"] = "replaced"
		}
		if len(changes) == 0 {
			return nil
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.EntraTenantUpdated,
			TargetType:   audit.TargetEntraTenant,
			TargetID:     tenantID.String(),
			Details:      map[string]any{"displayName": row.DisplayName, "changes": changes},
		})
	})
	if err != nil {
		return Tenant{}, err
	}
	return s.withCount(ctx, row)
}

// Remove deletes an Entra tenant and Lookout's mirror of it. It changes
// nothing in Entra. confirm must be the Entra tenant's display name, as the
// Organization admin typed it to confirm.
func (s *Service) Remove(ctx context.Context, m tenancy.Membership, tenantID uuid.UUID, confirm string) error {
	if !m.IsAdmin() {
		return tenancy.ErrForbidden
	}
	return s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		row, err := q.GetEntraTenantForUpdate(ctx, dbq.GetEntraTenantForUpdateParams{OrganizationID: m.OrgID, TenantID: tenantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read Entra tenant: %w", err)
		}
		if strings.TrimSpace(confirm) != row.DisplayName {
			return ErrConfirmationMismatch
		}
		counts, err := q.CountAppRegistrationsByEntraTenant(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("count app registrations: %w", err)
		}
		var mirrored int64
		for _, c := range counts {
			if c.EntraTenantID == tenantID {
				mirrored = c.AppRegistrations
			}
		}
		if _, err := q.DeleteEntraTenant(ctx, dbq.DeleteEntraTenantParams{OrganizationID: m.OrgID, TenantID: tenantID}); err != nil {
			return fmt.Errorf("remove Entra tenant: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.EntraTenantRemoved,
			TargetType:   audit.TargetEntraTenant,
			TargetID:     tenantID.String(),
			Details:      map[string]any{"displayName": row.DisplayName, "appRegistrations": mirrored},
		})
	})
}

// TestResult is what Test connection found.
type TestResult struct {
	// OK means the connection can sync the Entra tenant.
	OK bool
	// Problem is why not, when OK is false.
	Problem azure.ConnectionProblem
	// Message says what was found and, if something's wrong, what to do.
	Message string
	// WriteMode and Granted are known once a token was acquired.
	WriteMode *azure.WriteMode
	Granted   []string
}

// testTimeout bounds Test connection, which an Organization admin waits on.
const testTimeout = 30 * time.Second

// Test acquires a token through the Entra tenant's connection and reads
// the permissions granted to it, then stores the write mode they give.
// Only Organization admins can. It's the one place an API request reaches
// Entra: the admin asks it to, to check the connection works.
func (s *Service) Test(ctx context.Context, m tenancy.Membership, tenantID uuid.UUID) (TestResult, error) {
	if !m.IsAdmin() {
		return TestResult{}, tenancy.ErrForbidden
	}
	row, err := s.q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: tenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return TestResult{}, tenancy.ErrNotFound
	}
	if err != nil {
		return TestResult{}, fmt.Errorf("read Entra tenant: %w", err)
	}
	creds, err := credentials(s.keys, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	if err != nil {
		return TestResult{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	tg := s.graph.Tenant(creds)
	if err := tg.CheckToken(ctx); err != nil {
		s.log.InfoContext(ctx, "Test connection: no token", "tenant_id", tenantID, "error", err)
		return failed(err), nil
	}
	perms, err := tg.Permissions(ctx)
	if err != nil {
		s.log.InfoContext(ctx, "Test connection: can't read permissions", "tenant_id", tenantID, "error", err)
		res := failed(err)
		if res.Problem == azure.ProblemConsentMissing {
			insufficient := azure.WriteModeInsufficient
			res.WriteMode = &insufficient
			s.recordWriteMode(ctx, row.TenantID, row.ClientSecretSetAt, azure.Permissions{WriteMode: insufficient})
		}
		return res, nil
	}
	s.recordWriteMode(ctx, row.TenantID, row.ClientSecretSetAt, perms)
	res := TestResult{OK: true, WriteMode: &perms.WriteMode, Granted: perms.Granted}
	switch perms.WriteMode {
	case azure.WriteModeTenantWide:
		res.Message = "The connection works. It has Application.ReadWrite.All, so Lookout can rotate client secrets on every app registration in this Entra tenant (Tenant-wide)."
	case azure.WriteModeOwnedOnly:
		res.Message = "The connection works. It has Application.Read.All and Application.ReadWrite.OwnedBy, so Lookout can rotate client secrets only on app registrations it's an Entra owner of (Owned-only)."
	case azure.WriteModeReadOnly:
		res.Message = "The connection works, but it only has Application.Read.All: Lookout can show this Entra tenant's app registrations but can't rotate any client secrets. Grant Application.ReadWrite.All, or Application.ReadWrite.OwnedBy, to let it."
	default:
		res = TestResult{
			Problem: azure.ProblemConsentMissing, Message: azure.ProblemConsentMissing.Advice(),
			WriteMode: &perms.WriteMode, Granted: perms.Granted,
		}
	}
	return res, nil
}

func failed(err error) TestResult {
	p := azure.ProblemOf(err)
	return TestResult{Problem: p, Message: p.Advice()}
}

func (s *Service) recordWriteMode(ctx context.Context, tenantID uuid.UUID, connectionSetAt time.Time, p azure.Permissions) {
	if err := recordWriteMode(ctx, s.q, tenantID, connectionSetAt, p); err != nil {
		s.log.WarnContext(ctx, "couldn't store the write mode", "tenant_id", tenantID, "error", err)
	}
}

func recordWriteMode(ctx context.Context, q *dbq.Queries, tenantID uuid.UUID, connectionSetAt time.Time, p azure.Permissions) error {
	mode := string(p.WriteMode)
	var sp *uuid.UUID
	if p.ServicePrincipalID != uuid.Nil {
		sp = &p.ServicePrincipalID
	}
	granted := p.Granted
	if granted == nil {
		granted = []string{}
	}
	if err := q.RecordWriteMode(ctx, dbq.RecordWriteModeParams{
		TenantID: tenantID, ConnectionSetAt: connectionSetAt, WriteMode: &mode, GrantedPermissions: granted, ServicePrincipalID: sp,
	}); err != nil {
		return fmt.Errorf("store the write mode: %w", err)
	}
	return nil
}

// credentials opens a connection's sealed client secret.
func credentials(keys *secretbox.Keyring, tenantID, clientID uuid.UUID, version int32, ciphertext []byte) (azure.Credentials, error) {
	plain, err := keys.Open(secretbox.Sealed{KeyVersion: int(version), Ciphertext: ciphertext}, aad(tenantID))
	if err != nil {
		return azure.Credentials{}, fmt.Errorf("%w for Entra tenant %s: %w", errConnectionUnavailable, tenantID, err)
	}
	return azure.Credentials{TenantID: tenantID, ClientID: clientID, ClientSecret: logging.Secret(plain)}, nil
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return inTx(ctx, s.pool, s.q, fn)
}

func inTx(ctx context.Context, pool *pgxpool.Pool, q *dbq.Queries, fn func(q *dbq.Queries) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func isUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}
