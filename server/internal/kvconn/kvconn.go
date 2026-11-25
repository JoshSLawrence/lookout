// Package kvconn manages Key Vault connections (GLOSSARY.md, ADR-0013): app
// registrations, and their client secrets, that Lookout uses only to reach
// vaults. Each belongs to one Organization, and only its Organization admins
// may use any of this package. A connection is never shared with a Team: a
// Team uses it only through a Registered vault, or an unregistered one whose
// connection an Organization admin chose.
//
// The client secret is sealed with package secretbox, bound to the connection
// with the AAD key-vault-connection:<ID>, as soon as it's been checked. Only
// OpenCredentials and OpenClientSecret open it, for package vaultcreds, package
// selfrotation and Test; nothing returns it to the API.
//
// A connection's tenant ID and client ID never change. They're what each
// vault's role is granted to, so with others it's another connection: a
// Registered vault, or the setting for unregistered ones, is switched to that
// one, which checks the vault with it, is audited, and leaves the vault's
// bindings to be verified by their next write. Package vaultcreds' identity of
// a connection, its ID, so always means one identity.
package kvconn

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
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
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/ratelimit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Errors. The HTTP API turns each into a status and a message saying what
// to do. tenancy.ErrNotFound means the Organization has no such Key Vault
// connection, and tenancy.ErrForbidden what it means there.
var (
	ErrInvalidDisplayName  = errors.New("invalid Key Vault connection display name")
	ErrInvalidTenantID     = errors.New("invalid tenant ID")
	ErrInvalidClientID     = errors.New("invalid client ID")
	ErrInvalidClientSecret = errors.New("invalid client secret")
	// ErrNameTaken means another Key Vault connection in the Organization has
	// the display name, ignoring case.
	ErrNameTaken = errors.New("another Key Vault connection has this display name")
	// ErrExists means the Organization has a Key Vault connection with the
	// same tenant ID and client ID.
	ErrExists = errors.New("the Organization already has this Key Vault connection")
	// ErrMailConnectionApp means the client ID is the Organization's Mail
	// connection's, which stays separate (ADR-0003).
	ErrMailConnectionApp = errors.New("the client ID is the Mail connection's")
	// ErrChanged means the connection's display name or client secret changed
	// since the version the change was made from.
	ErrChanged              = errors.New("the Key Vault connection changed meanwhile")
	ErrConfirmationMismatch = errors.New("confirmation doesn't match the Key Vault connection's display name")
)

// Limits on what people type.
const (
	// MaxDisplayNameLength bounds a display name, in characters.
	MaxDisplayNameLength  = 100
	MaxClientSecretLength = 1024
	// maxNamed is how many app registrations, and how many Teams, an
	// InUseError names.
	maxNamed = 5
)

// How often Lookout asks Entra for a token to check a connection. An
// Organization admin chooses what each check sends, to a tenant ID and client
// ID that needn't be theirs, so without a limit they could have Lookout try
// client secrets against any app registration, as fast as it can.
const (
	// TestInterval is how far apart one Key Vault connection's checks are, by
	// Test or by Update with a client secret.
	TestInterval = 10 * time.Second
	// CheckBurst is how many checks, by Create, Update and Test together, an
	// Organization may make at once. One more comes back every CheckInterval.
	CheckBurst    = 10
	CheckInterval = 10 * time.Second
	// checkKeys caps how many Organizations the limiter remembers at once. A
	// bucket is forgotten once it's full again, 100 seconds after its last use
	// at most.
	checkKeys = 10_000
)

// RejectedError means Entra wouldn't give the connection being saved a token
// for Key Vault, so nothing was saved.
type RejectedError struct {
	Problem azure.ConnectionProblem
}

func (e *RejectedError) Error() string {
	return "Entra rejected the Key Vault connection: " + string(e.Problem)
}

// EntraConnectionError means the client ID being saved is that of one of the
// Organization's Entra connections, which can reach vaults itself.
type EntraConnectionError struct {
	// EntraTenant is the display name of its Entra tenant.
	EntraTenant string
}

func (e *EntraConnectionError) Error() string {
	return fmt.Sprintf("the client ID is the Entra connection of %s's", e.EntraTenant)
}

// ClaimedAppError means the client ID being saved is that of an app
// registration a Team in the Organization claims. A connection's app
// registration can never be claimed, so the Team must release it first.
type ClaimedAppError struct {
	AppRegistration string
	Team            string
}

func (e *ClaimedAppError) Error() string {
	return fmt.Sprintf("the app registration %s is claimed by the %s Team", e.AppRegistration, e.Team)
}

// InUseError means the connection can't be removed while Lookout reaches
// vaults with it. With none of it set, the database refused, so it's in use
// since it was checked.
type InUseError struct {
	// Vaults are the names of the Registered vaults that use it.
	Vaults []string
	// Setting means the Organization's setting for unregistered vaults names
	// it.
	Setting bool
	// Bindings are the Rotation bindings on unregistered vaults that use it.
	Bindings entra.BindingsInUse
}

func (e *InUseError) Error() string {
	return fmt.Sprintf("the Key Vault connection is used by %d Registered vaults and %d Rotation bindings on unregistered vaults; named by the setting for unregistered vaults: %t",
		len(e.Vaults), e.Bindings.Bindings, e.Setting)
}

// RateLimitedError means Lookout checked the connection less than TestInterval
// ago or, if Organization is set, that the Organization has used up its checks.
// RetryAfter is how long until it may check again.
type RateLimitedError struct {
	Organization bool
	RetryAfter   time.Duration
}

func (e *RateLimitedError) Error() string {
	if e.Organization {
		return fmt.Sprintf("the Organization's checks of Key Vault connections are spent: %d at once, then one every %s", CheckBurst, CheckInterval)
	}
	return fmt.Sprintf("Lookout checked the Key Vault connection less than %s ago", TestInterval)
}

// Service manages Key Vault connections for the API. It reaches Entra only to
// get a token for Key Vault, to check a connection that's being saved or that
// an Organization admin tests, and calls no vault.
type Service struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	keys     *secretbox.Keyring
	keyVault azure.KeyVault
	log      *slog.Logger
	// Now is the clock; tests replace it.
	Now func() time.Time
	// CheckTimeout bounds a check of a connection, which an Organization admin
	// waits on: by default azure.RequestTimeout. Tests shorten it.
	CheckTimeout time.Duration

	// checks is each Organization's budget of checks.
	checks *ratelimit.Keyed

	mu          sync.Mutex
	lastChecked map[uuid.UUID]time.Time
}

// New returns a Service that seals client secrets with keys.
func New(pool *pgxpool.Pool, keys *secretbox.Keyring, keyVault azure.KeyVault, log *slog.Logger) *Service {
	s := &Service{
		pool: pool, q: dbq.New(pool), keys: keys, keyVault: keyVault, log: log,
		Now: time.Now, CheckTimeout: azure.RequestTimeout, lastChecked: map[uuid.UUID]time.Time{},
	}
	s.checks = ratelimit.NewKeyed(ratelimit.Limit{Every: CheckInterval, Burst: CheckBurst}, checkKeys, func() time.Time { return s.Now() })
	return s
}

// Vault is a Registered vault that a connection reaches.
type Vault struct {
	ID   uuid.UUID
	Name string
}

// Uses is what reaches vaults with a connection.
type Uses struct {
	// Vaults are the Registered vaults it reaches, by name, and VaultBindings
	// counts the Rotation bindings on them.
	Vaults        []Vault
	VaultBindings int64
	// Setting means the Organization's setting for unregistered vaults names
	// it.
	Setting bool
	// UnregisteredBindings counts the Rotation bindings on unregistered vaults
	// it reaches.
	UnregisteredBindings int64
}

// Connection is a Key Vault connection, without its client secret.
type Connection struct {
	ID          uuid.UUID
	DisplayName string
	TenantID    uuid.UUID
	// EntraTenantName is the Entra tenant's display name, if it's registered
	// to the Organization.
	EntraTenantName              *string
	ClientID                     uuid.UUID
	ClientSecretSetAt            time.Time
	ClientSecretKeyVersion       int32
	ClientSecretUnreadableAt     *time.Time
	ClientSecretUnreadableReason *string
	Version                      int32
	CreatedAt                    time.Time
	Uses                         Uses
}

// EntraConnection is an Entra connection, as what may reach vaults too.
type EntraConnection struct {
	EntraTenantID uuid.UUID
	// DisplayName is the Entra tenant's.
	DisplayName string
	ClientID    uuid.UUID
	// WriteMode is the Entra connection's, or nil until it's been detected.
	WriteMode *string
	Uses      Uses
}

// Connections are the Organization's connections that may reach vaults.
type Connections struct {
	KeyVault []Connection
	Entra    []EntraConnection
}

// List returns the Organization's Key Vault connections and Entra
// connections, each by display name, with what uses it. Only Organization
// admins may list them.
func (s *Service) List(ctx context.Context, m tenancy.Membership) (Connections, error) {
	if !m.IsAdmin() {
		return Connections{}, tenancy.ErrForbidden
	}
	var out Connections
	err := s.inSnapshot(ctx, func(q *dbq.Queries) error {
		var err error
		if out.KeyVault, err = connections(ctx, q, m, nil); err != nil {
			return err
		}
		rows, err := q.ListEntraConnectionUses(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("list Entra connections: %w", err)
		}
		vaults, err := vaultUses(ctx, q, m)
		if err != nil {
			return err
		}
		out.Entra = make([]EntraConnection, len(rows))
		for i, r := range rows {
			out.Entra[i] = EntraConnection{EntraTenantID: r.TenantID, DisplayName: r.DisplayName, ClientID: r.ClientID, WriteMode: r.WriteMode, Uses: vaults.entra[r.TenantID]}
			out.Entra[i].Uses.Setting, out.Entra[i].Uses.UnregisteredBindings = r.Setting, r.UnregisteredBindings
		}
		return nil
	})
	return out, err
}

// Get returns one of the Organization's Key Vault connections, or
// tenancy.ErrNotFound. Only Organization admins may.
func (s *Service) Get(ctx context.Context, m tenancy.Membership, id uuid.UUID) (Connection, error) {
	if !m.IsAdmin() {
		return Connection{}, tenancy.ErrForbidden
	}
	var out Connection
	err := s.inSnapshot(ctx, func(q *dbq.Queries) error {
		var err error
		out, err = connection(ctx, q, m, id)
		return err
	})
	return out, err
}

// connection is one of the Organization's Key Vault connections, or
// tenancy.ErrNotFound.
func connection(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id uuid.UUID) (Connection, error) {
	list, err := connections(ctx, q, m, &id)
	if err != nil {
		return Connection{}, err
	}
	if len(list) == 0 {
		return Connection{}, tenancy.ErrNotFound
	}
	return list[0], nil
}

// connections are the Organization's Key Vault connections, or only the one
// with this ID, by display name.
func connections(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id *uuid.UUID) ([]Connection, error) {
	rows, err := q.ListKeyVaultConnections(ctx, dbq.ListKeyVaultConnectionsParams{OrganizationID: m.OrgID, ID: id})
	if err != nil {
		return nil, fmt.Errorf("list Key Vault connections: %w", err)
	}
	vaults, err := vaultUses(ctx, q, m)
	if err != nil {
		return nil, err
	}
	out := make([]Connection, len(rows))
	for i, r := range rows {
		out[i] = Connection{
			ID: r.ID, DisplayName: r.DisplayName, TenantID: r.TenantID, EntraTenantName: r.EntraTenantName, ClientID: r.ClientID,
			ClientSecretSetAt: r.ClientSecretSetAt, ClientSecretKeyVersion: r.ClientSecretKeyVersion,
			ClientSecretUnreadableAt: r.ClientSecretUnreadableAt, ClientSecretUnreadableReason: r.ClientSecretUnreadableReason,
			Version: r.Version, CreatedAt: r.CreatedAt, Uses: vaults.keyVault[r.ID],
		}
		out[i].Uses.Setting, out[i].Uses.UnregisteredBindings = r.Setting, r.UnregisteredBindings
	}
	return out, nil
}

// usesByConnection are the Registered vaults that connections reach, by the
// Entra tenant of an Entra connection, and by the ID of a Key Vault
// connection.
type usesByConnection struct {
	entra, keyVault map[uuid.UUID]Uses
}

func vaultUses(ctx context.Context, q *dbq.Queries, m tenancy.Membership) (usesByConnection, error) {
	rows, err := q.ListRegisteredVaultUses(ctx, m.OrgID)
	if err != nil {
		return usesByConnection{}, fmt.Errorf("list what the Registered vaults use: %w", err)
	}
	out := usesByConnection{entra: map[uuid.UUID]Uses{}, keyVault: map[uuid.UUID]Uses{}}
	for _, r := range rows {
		by, id := out.entra, r.EntraTenantID
		if r.KeyVaultConnectionID != nil {
			by, id = out.keyVault, r.KeyVaultConnectionID
		}
		if id == nil {
			// The database keeps exactly one.
			continue
		}
		u := by[*id]
		u.Vaults = append(u.Vaults, Vault{ID: r.ID, Name: r.Name})
		u.VaultBindings += r.Bindings
		by[*id] = u
	}
	return out, nil
}

// Creation is what an Organization admin enters to add a Key Vault
// connection.
type Creation struct {
	DisplayName  string
	TenantID     uuid.UUID
	ClientID     uuid.UUID
	ClientSecret logging.Secret
}

// Update changes a Key Vault connection. Nil fields stay as they are. Its
// tenant ID and client ID never change.
type Update struct {
	// Version is the connection's as the change was made from. If it has
	// another, nothing changes (ErrChanged).
	Version      int
	DisplayName  *string
	ClientSecret *logging.Secret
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
	if v == "" || len(v) > MaxClientSecretLength || strings.ContainsAny(v, "\r\n") {
		return "", ErrInvalidClientSecret
	}
	return logging.Secret(v), nil
}

// checkToken proves that the credentials work, before they're saved, by
// getting a token for Key Vault with them. It proves nothing else: unlike an
// Entra tenant's registration, a Key Vault connection claims nothing, and
// reaches only what the holder of its client secret already can.
func (s *Service) checkToken(ctx context.Context, c azure.Credentials) error {
	ctx, cancel := context.WithTimeout(ctx, s.CheckTimeout)
	defer cancel()
	if err := s.keyVault.Tenant(c).CheckToken(ctx); err != nil {
		s.log.InfoContext(ctx, "refused a Key Vault connection that can't get a token", "tenant_id", c.TenantID, "client_id", c.ClientID, "error", err)
		return &RejectedError{Problem: azure.ProblemOf(err)}
	}
	return nil
}

// allowed fails unless a Key Vault connection with this client ID may be
// added: it mustn't be an Entra connection's or the Mail connection's, or an
// app registration's that a Team claims. Connections and claims change under
// the Organization's lock, under which what it answers holds.
func allowed(ctx context.Context, q *dbq.Queries, m tenancy.Membership, clientID uuid.UUID) error {
	used, err := q.ListConnectionsWithClientID(ctx, dbq.ListConnectionsWithClientIDParams{OrganizationID: m.OrgID, ClientID: clientID})
	if err != nil {
		return fmt.Errorf("check whether another connection has the client ID: %w", err)
	}
	if len(used) > 0 {
		if used[0].Kind == "mail" {
			return ErrMailConnectionApp
		}
		return &EntraConnectionError{EntraTenant: used[0].Name}
	}
	claimed, err := q.ListClaimedAppRegistrationsWithClientID(ctx, dbq.ListClaimedAppRegistrationsWithClientIDParams{OrganizationID: m.OrgID, ClientID: clientID})
	if err != nil {
		return fmt.Errorf("check whether a Team claims the app registration: %w", err)
	}
	if len(claimed) > 0 {
		return &ClaimedAppError{AppRegistration: claimed[0].DisplayName, Team: claimed[0].TeamName}
	}
	return nil
}

// Create adds a Key Vault connection to the Organization, once Entra gives it
// a token for Key Vault (*RejectedError otherwise). Only Organization admins
// can. Its Entra tenant needn't be registered, and other Organizations may
// have one with the same client ID, as it claims nothing. It fails with a
// *RateLimitedError once the Organization has used up its checks.
func (s *Service) Create(ctx context.Context, m tenancy.Membership, c Creation) (Connection, error) {
	if !m.IsAdmin() {
		return Connection{}, tenancy.ErrForbidden
	}
	name, err := cleanDisplayName(c.DisplayName)
	if err != nil {
		return Connection{}, err
	}
	if c.TenantID == uuid.Nil {
		return Connection{}, ErrInvalidTenantID
	}
	if c.ClientID == uuid.Nil {
		return Connection{}, ErrInvalidClientID
	}
	secret, err := cleanSecret(c.ClientSecret)
	if err != nil {
		return Connection{}, err
	}
	// What's refused under the lock anyway, before asking Entra.
	taken, err := s.q.KeyVaultConnectionTaken(ctx, dbq.KeyVaultConnectionTakenParams{
		OrganizationID: m.OrgID, TenantID: c.TenantID, ClientID: c.ClientID, DisplayName: name,
	})
	switch {
	case err != nil:
		return Connection{}, fmt.Errorf("check whether the Key Vault connection exists: %w", err)
	case taken.AppTaken:
		return Connection{}, ErrExists
	case taken.NameTaken:
		return Connection{}, ErrNameTaken
	}
	if err := allowed(ctx, s.q, m, c.ClientID); err != nil {
		return Connection{}, err
	}
	if err := s.allowCheck(ctx, m, nil); err != nil {
		return Connection{}, err
	}
	if err := s.checkToken(ctx, azure.Credentials{TenantID: c.TenantID, ClientID: c.ClientID, ClientSecret: secret}); err != nil {
		return Connection{}, err
	}
	id := uuid.New()
	version, ciphertext, err := SealClientSecret(s.keys, id, secret)
	if err != nil {
		return Connection{}, err
	}

	var out Connection
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		if err := allowed(ctx, q, m, c.ClientID); err != nil {
			return err
		}
		err := q.InsertKeyVaultConnection(ctx, dbq.InsertKeyVaultConnectionParams{
			ID: id, OrganizationID: m.OrgID, DisplayName: name, TenantID: c.TenantID, ClientID: c.ClientID,
			ClientSecretKeyVersion: version, ClientSecretCiphertext: ciphertext, CreatedBy: &m.AccountID,
		})
		switch {
		case isViolation(err, uniqueViolation, "key_vault_connections_app_key"):
			return ErrExists
		case isViolation(err, uniqueViolation, "key_vault_connections_display_name_key"):
			return ErrNameTaken
		case err != nil:
			return fmt.Errorf("add the Key Vault connection: %w", err)
		}
		if out, err = connection(ctx, q, m, id); err != nil {
			return err
		}
		return record(ctx, q, m, audit.KeyVaultConnectionCreated, id, c.TenantID, map[string]any{
			"displayName": name, "tenantId": c.TenantID.String(), "clientId": c.ClientID.String(),
		})
	})
	if err != nil {
		return Connection{}, err
	}
	s.log.InfoContext(ctx, "added a Key Vault connection", "organization_id", m.OrgID, "key_vault_connection_id", id)
	return out, nil
}

// Update changes a Key Vault connection's display name or client secret. Only
// Organization admins can. A new client secret must first get a token for Key
// Vault. It changes nothing of the vaults that use the connection: another
// client secret of the same app registration is the same identity, with the
// same roles on them. What self-rotation knew about the old one no longer
// holds, and it starts afresh.
//
// Its self-rotation changes no version: a change made while it rotates isn't
// stale. A new client secret wins over one a rotation is switching to, and a
// new display name leaves the one it switched to.
//
// It fails with ErrChanged unless u.Version is the version the connection is
// at, so a change from a stale copy can't undo another Organization admin's.
// It's compared before the check, which costs more, and again under the lock.
// A new client secret is limited as Test is, with a *RateLimitedError.
func (s *Service) Update(ctx context.Context, m tenancy.Membership, id uuid.UUID, u Update) (Connection, error) {
	if !m.IsAdmin() {
		return Connection{}, tenancy.ErrForbidden
	}
	var name string
	if u.DisplayName != nil {
		var err error
		if name, err = cleanDisplayName(*u.DisplayName); err != nil {
			return Connection{}, err
		}
	}
	var secret logging.Secret
	if u.ClientSecret != nil {
		var err error
		if secret, err = cleanSecret(*u.ClientSecret); err != nil {
			return Connection{}, err
		}
	}
	read, err := s.q.GetKeyVaultConnection(ctx, dbq.GetKeyVaultConnectionParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Connection{}, tenancy.ErrNotFound
	}
	if err != nil {
		return Connection{}, fmt.Errorf("read the Key Vault connection: %w", err)
	}
	if int(read.Version) != u.Version {
		return Connection{}, ErrChanged
	}
	var params dbq.UpdateKeyVaultConnectionParams
	if u.ClientSecret != nil {
		if err := s.allowCheck(ctx, m, &id); err != nil {
			return Connection{}, err
		}
		// Its tenant ID and client ID never change, so this checks what's
		// saved.
		if err := s.checkToken(ctx, azure.Credentials{TenantID: read.TenantID, ClientID: read.ClientID, ClientSecret: secret}); err != nil {
			return Connection{}, err
		}
		version, ciphertext, err := SealClientSecret(s.keys, id, secret)
		if err != nil {
			return Connection{}, err
		}
		params.KeyVersion, params.Ciphertext = &version, ciphertext
	}

	var out Connection
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		before, err := q.GetKeyVaultConnectionForUpdate(ctx, dbq.GetKeyVaultConnectionForUpdateParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the Key Vault connection: %w", err)
		}
		if int(before.Version) != u.Version {
			return ErrChanged
		}
		if u.DisplayName == nil {
			name = before.DisplayName
		}
		renamed := name != before.DisplayName
		if renamed || u.ClientSecret != nil {
			params.OrganizationID, params.ID, params.DisplayName = m.OrgID, id, name
			err := q.UpdateKeyVaultConnection(ctx, params)
			if isViolation(err, uniqueViolation, "key_vault_connections_display_name_key") {
				return ErrNameTaken
			}
			if err != nil {
				return fmt.Errorf("update the Key Vault connection: %w", err)
			}
		}
		if renamed {
			if err := record(ctx, q, m, audit.KeyVaultConnectionUpdated, id, before.TenantID, map[string]any{
				"displayName": name, "changes": map[string]any{"displayName": map[string]any{"from": before.DisplayName, "to": name}},
			}); err != nil {
				return err
			}
		}
		if u.ClientSecret != nil {
			// What self-rotation knew about the old client secret no longer
			// holds.
			if err := q.ResetKeyVaultSelfRotation(ctx, dbq.ResetKeyVaultSelfRotationParams{OrganizationID: m.OrgID, KeyVaultConnectionID: id}); err != nil {
				return fmt.Errorf("reset the Key Vault connection's self-rotation: %w", err)
			}
			if err := record(ctx, q, m, audit.KeyVaultConnectionRenewed, id, before.TenantID, map[string]any{
				"displayName": name, "clientId": before.ClientID.String(),
			}); err != nil {
				return err
			}
		}
		out, err = connection(ctx, q, m, id)
		return err
	})
	if err != nil {
		return Connection{}, err
	}
	return out, nil
}

// record audits a change to a Key Vault connection. Its entries name the
// connection and its Entra tenant, so they're never related to a Team.
func record(ctx context.Context, q *dbq.Queries, m tenancy.Membership, action audit.Action, id, tenantID uuid.UUID, details map[string]any) error {
	return audit.Record(ctx, q, audit.Entry{
		Organization: &m.OrgID, Actor: m.Actor(), Action: action,
		TargetType: audit.TargetKeyVaultConnection, TargetID: id.String(), Related: audit.ForEntraTenant(tenantID), Details: details,
	})
}

// Remove removes a Key Vault connection, which changes nothing in Azure.
// confirm must be its display name, as the Organization admin typed it to
// confirm. It fails with an *InUseError while a Registered vault uses it, the
// setting for unregistered vaults names it, or a Rotation binding records it.
func (s *Service) Remove(ctx context.Context, m tenancy.Membership, id uuid.UUID, confirm string) error {
	if !m.IsAdmin() {
		return tenancy.ErrForbidden
	}
	return s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		row, err := q.GetKeyVaultConnectionForUpdate(ctx, dbq.GetKeyVaultConnectionForUpdateParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the Key Vault connection: %w", err)
		}
		if strings.TrimSpace(confirm) != row.DisplayName {
			return ErrConfirmationMismatch
		}
		if err := unused(ctx, q, m, id); err != nil {
			return err
		}
		err = q.DeleteKeyVaultConnection(ctx, dbq.DeleteKeyVaultConnectionParams{OrganizationID: m.OrgID, ID: id})
		for _, constraint := range []string{
			"registered_vaults_key_vault_connection_fkey", "organizations_unregistered_vault_key_vault_connection_fkey", "rotation_bindings_vault_key_vault_connection_fkey",
		} {
			// Each is changed under the same lock, so unused finds them first.
			if isViolation(err, foreignKeyViolation, constraint) {
				return &InUseError{}
			}
		}
		if err != nil {
			return fmt.Errorf("remove the Key Vault connection: %w", err)
		}
		return record(ctx, q, m, audit.KeyVaultConnectionRemoved, id, row.TenantID, map[string]any{
			"displayName": row.DisplayName, "clientId": row.ClientID.String(),
		})
	})
}

// unused fails with an *InUseError, saying all it finds, if Lookout reaches
// vaults with the connection. The caller holds the Organization's lock.
func unused(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id uuid.UUID) error {
	vaults, err := q.ListRegisteredVaultsUsingKeyVaultConnection(ctx, dbq.ListRegisteredVaultsUsingKeyVaultConnectionParams{OrganizationID: m.OrgID, KeyVaultConnectionID: id})
	if err != nil {
		return fmt.Errorf("list the Registered vaults that use the Key Vault connection: %w", err)
	}
	set, err := q.GetKeyVaultSettings(ctx, m.OrgID)
	if err != nil {
		return fmt.Errorf("read the setting for unregistered vaults: %w", err)
	}
	apps, err := q.ListAppsRecordingKeyVaultConnection(ctx, dbq.ListAppsRecordingKeyVaultConnectionParams{OrganizationID: m.OrgID, KeyVaultConnectionID: id, PageSize: maxNamed})
	if err != nil {
		return fmt.Errorf("list the app registrations whose Rotation bindings use the Key Vault connection: %w", err)
	}
	teams, err := q.CountBindingsRecordingKeyVaultConnectionByTeam(ctx, dbq.CountBindingsRecordingKeyVaultConnectionByTeamParams{OrganizationID: m.OrgID, KeyVaultConnectionID: id, PageSize: maxNamed})
	if err != nil {
		return fmt.Errorf("count the Rotation bindings that use the Key Vault connection: %w", err)
	}
	inUse := &InUseError{
		Vaults: vaults, Setting: set.UnregisteredVaultKeyVaultConnectionID != nil && *set.UnregisteredVaultKeyVaultConnectionID == id,
	}
	for _, a := range apps {
		inUse.Bindings.Bindings, inUse.Bindings.AppRegistrations = a.Bindings, a.Apps
		inUse.Bindings.AppNames = append(inUse.Bindings.AppNames, a.DisplayName)
	}
	for _, t := range teams {
		inUse.Bindings.Teams = t.Teams
		inUse.Bindings.PerTeam = append(inUse.Bindings.PerTeam, entra.TeamBindings{TeamName: t.Name, Bindings: t.Bindings})
	}
	if len(inUse.Vaults) == 0 && !inUse.Setting && inUse.Bindings.Bindings == 0 {
		return nil
	}
	return inUse
}

// TestResult is what Test connection found.
type TestResult struct {
	// OK means Entra gave the connection a token for Key Vault.
	OK bool
	// Problem is why not, when OK is false.
	Problem azure.ConnectionProblem
	// Message says what was found and, if something's wrong, what to do.
	Message string
}

const passedMessage = "The connection works: Lookout got a Key Vault token with it. Test each vault to check its role there."

// Test gets a token for Key Vault with a Key Vault connection, which is all
// that can be known without a vault, and stores nothing. Only Organization
// admins can, and no sooner than TestInterval after the connection's last
// check, or past the Organization's budget, with a *RateLimitedError.
func (s *Service) Test(ctx context.Context, m tenancy.Membership, id uuid.UUID) (TestResult, error) {
	if !m.IsAdmin() {
		return TestResult{}, tenancy.ErrForbidden
	}
	row, err := s.q.GetKeyVaultConnection(ctx, dbq.GetKeyVaultConnectionParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return TestResult{}, tenancy.ErrNotFound
	}
	if err != nil {
		return TestResult{}, fmt.Errorf("read the Key Vault connection: %w", err)
	}
	if err := s.allowCheck(ctx, m, &id); err != nil {
		return TestResult{}, err
	}
	creds, err := OpenCredentials(s.q, s.keys, row.ID, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	if errors.Is(err, entra.ErrConnectionUnavailable) {
		s.log.WarnContext(ctx, "Test connection: can't decrypt the Key Vault connection's client secret", "key_vault_connection_id", id,
			"key_version", row.ClientSecretKeyVersion, "error", err)
		return TestResult{Problem: azure.ProblemClientSecretUnreadable, Message: UnreadableAdvice(s.keys, row.ClientSecretKeyVersion, err)}, nil
	}
	if err != nil {
		return TestResult{}, err
	}
	if row.ClientSecretUnreadableAt != nil {
		if err := ClearUnreadable(ctx, s.q, row.ID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext); err != nil {
			return TestResult{}, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, s.CheckTimeout)
	defer cancel()
	if err := s.keyVault.Tenant(creds).CheckToken(ctx); err != nil {
		s.log.InfoContext(ctx, "Test connection: no token for Key Vault", "key_vault_connection_id", id, "error", err)
		p := azure.ProblemOf(err)
		return TestResult{Problem: p, Message: p.KeyVaultAdvice()}, nil
	}
	return TestResult{OK: true, Message: passedMessage}, nil
}

// allowCheck fails with a *RateLimitedError unless Lookout may ask Entra for a
// token now: for the Key Vault connection with this ID, if it has one yet, and
// for the Organization. It takes from both limits, or from neither. Each API
// process has its own.
func (s *Service) allowCheck(ctx context.Context, m tenancy.Membership, id *uuid.UUID) error {
	err := s.takeCheck(m, id)
	if limited, ok := errors.AsType[*RateLimitedError](err); ok {
		s.log.InfoContext(ctx, "rate-limited a check of a Key Vault connection", "organization_id", m.OrgID, "account_id", m.AccountID,
			"key_vault_connection_id", id, "organization_limit", limited.Organization, "retry_after", limited.RetryAfter)
	}
	return err
}

func (s *Service) takeCheck(m tenancy.Membership, id *uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	for id, at := range s.lastChecked {
		if now.Sub(at) >= TestInterval {
			delete(s.lastChecked, id)
		}
	}
	if id != nil {
		if last, ok := s.lastChecked[*id]; ok {
			return &RateLimitedError{RetryAfter: TestInterval - now.Sub(last)}
		}
	}
	if ok, wait := s.checks.Allow(m.OrgID.String()); !ok {
		return &RateLimitedError{Organization: true, RetryAfter: wait}
	}
	if id != nil {
		s.lastChecked[*id] = now
	}
	return nil
}

// inSnapshot runs fn in a read-only transaction that reads one snapshot, so
// that what it reads agrees.
func (s *Service) inSnapshot(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return fn(s.q.WithTx(tx))
	})
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(s.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// Postgres's error codes.
const (
	uniqueViolation     = "23505"
	foreignKeyViolation = "23503"
)

func isViolation(err error, code, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code && pgErr.ConstraintName == constraint
}
