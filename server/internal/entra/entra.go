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
	"github.com/JoshSLawrence/lookout-v3/server/internal/expiredcleanup"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/prevsecret"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Errors. The HTTP API turns each into a status and a message saying what
// to do. tenancy.ErrNotFound and tenancy.ErrForbidden mean what they mean
// there.
var (
	// ErrAlreadyRegistered means the Entra tenant is already registered to
	// this Organization.
	ErrAlreadyRegistered = errors.New("the Entra tenant is already registered to this Organization")
	// ErrCannotRegister means the Entra tenant can't be registered here. It
	// says no more, so it never reveals that another Organization has it.
	ErrCannotRegister = errors.New("the Entra tenant can't be registered")
	// ErrConnectionNotConsented means a tenant admin hasn't granted the
	// connection a Microsoft Graph application role that reads app
	// registrations.
	ErrConnectionNotConsented = errors.New("the connection has no admin-granted Graph role that reads app registrations")
	// ErrConnectionNotInTenant means the connection's app registration is
	// homed in another tenant.
	ErrConnectionNotInTenant = errors.New("the connection's app registration belongs to another tenant")
	// ErrConnectionChanged means the Entra connection changed while it was
	// being checked.
	ErrConnectionChanged     = errors.New("the Entra connection changed meanwhile")
	ErrInvalidDisplayName    = errors.New("invalid Entra tenant display name")
	ErrInvalidTenantID       = errors.New("invalid tenant ID")
	ErrInvalidClientID       = errors.New("invalid client ID")
	ErrInvalidClientSecret   = errors.New("invalid client secret")
	ErrClientSecretRequired  = errors.New("a new client ID needs its client secret")
	ErrConfirmationMismatch  = errors.New("confirmation doesn't match the Entra tenant's display name")
	ErrConnectionUnavailable = errors.New("can't open the connection's client secret")
)

// Limits on what people type.
const (
	MaxDisplayNameLength  = 100
	MaxClientSecretLength = 1024
)

// ConnectionRejectedError means Entra wouldn't issue a token for the
// connection being saved, in the Entra tenant being saved, so Lookout can't
// confirm the Organization admin holds a credential there.
type ConnectionRejectedError struct {
	Problem azure.ConnectionProblem
}

func (e *ConnectionRejectedError) Error() string {
	return "Entra rejected the connection: " + string(e.Problem)
}

// ClaimedAppError means the client ID being saved for an Entra connection
// is that of an app registration a Team claims. A connection's app
// registration can never be claimed, so the Team must release it first.
type ClaimedAppError struct {
	AppRegistration string
	Team            string
}

func (e *ClaimedAppError) Error() string {
	return fmt.Sprintf("the app registration %s is claimed by the %s Team", e.AppRegistration, e.Team)
}

// KeyVaultConnectionError means the client ID being saved for an Entra
// connection is that of one of the Organization's Key Vault connections, which
// reaches vaults and nothing else.
type KeyVaultConnectionError struct {
	// DisplayName is the Key Vault connection's.
	DisplayName string
}

func (e *KeyVaultConnectionError) Error() string {
	return fmt.Sprintf("the client ID is the Key Vault connection %s's", e.DisplayName)
}

// notKeyVaultConnection fails with a *KeyVaultConnectionError if the client ID
// is one of the Organization's Key Vault connections', which are added under
// the same Organization lock.
func notKeyVaultConnection(ctx context.Context, q *dbq.Queries, orgID, clientID uuid.UUID) error {
	names, err := q.ListKeyVaultConnectionsWithClientID(ctx, dbq.ListKeyVaultConnectionsWithClientIDParams{OrganizationID: orgID, ClientID: clientID})
	if err != nil {
		return fmt.Errorf("check whether a Key Vault connection has the client ID: %w", err)
	}
	if len(names) > 0 {
		return &KeyVaultConnectionError{DisplayName: names[0]}
	}
	return nil
}

// ConnectionInUseError means the Entra tenant can't be removed while Lookout
// reaches vaults with its Entra connection. With none of it set, the
// database refused, so it's in use since it was checked.
type ConnectionInUseError struct {
	// Vaults are the names of the Registered vaults that use it.
	Vaults []string
	// Setting means the Organization's setting for unregistered vaults names
	// it.
	Setting bool
	// Bindings are the Rotation bindings on unregistered vaults that use it.
	// Those of the Entra tenant's own app registrations don't count: they're
	// removed with it.
	Bindings BindingsInUse
}

// maxNamed is how many app registrations, and how many Teams, a
// ConnectionInUseError names.
const maxNamed = 5

// BindingsInUse are Rotation bindings that use a connection.
type BindingsInUse struct {
	// Bindings, AppRegistrations and Teams count them all.
	Bindings, AppRegistrations, Teams int64
	// AppNames are the first of their app registrations, by name, and
	// PerTeam the Teams with the most.
	AppNames []string
	PerTeam  []TeamBindings
}

// TeamBindings is how many Rotation bindings a Team has.
type TeamBindings struct {
	TeamName string
	Bindings int64
}

func (e *ConnectionInUseError) Error() string {
	return fmt.Sprintf("the Entra connection is used by %d Registered vaults and %d Rotation bindings on unregistered vaults; named by the setting for unregistered vaults: %t",
		len(e.Vaults), e.Bindings.Bindings, e.Setting)
}

// RateLimitedError means Test connection ran too recently for the Entra
// tenant.
type RateLimitedError struct {
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("Test connection ran less than %s ago", TestInterval)
}

// TestInterval is how often Test connection may run for one Entra tenant.
const TestInterval = 10 * time.Second

// Service manages Entra tenants for the API.
//
// It reaches Entra only in the bounded ways ADR-0001 lists: for
// Organization admins, to prove a connection works when one is saved and
// for Test connection; and to read one app registration live, for a
// rate-limited refresh (Refresh) or a claim's owner check (OwnersForClaim).
type Service struct {
	pool  *pgxpool.Pool
	q     *dbq.Queries
	keys  *secretbox.Keyring
	graph azure.Graph
	log   *slog.Logger
	// Now is the clock; tests replace it.
	Now func() time.Time

	mu         sync.Mutex
	lastTested map[uuid.UUID]time.Time
}

// New returns a Service. keys seals connection client secrets; graph
// reaches Entra to check connections.
func New(pool *pgxpool.Pool, keys *secretbox.Keyring, graph azure.Graph, log *slog.Logger) *Service {
	return &Service{
		pool: pool, q: dbq.New(pool), keys: keys, graph: graph, log: log,
		Now: time.Now, lastTested: map[uuid.UUID]time.Time{},
	}
}

// checkConnection proves that whoever saves the connection controls the
// Entra tenant, before Lookout registers it, or points a registration at
// new credentials. A tenant ID is public, and a token alone only shows the
// client ID has a service principal in the tenant, which any multi-tenant
// app can get through ordinary user consent. So it also requires:
//
//   - that a tenant admin granted the connection's service principal a
//     Microsoft Graph application role that reads every app registration
//     (Application.Read.All or Application.ReadWrite.All): application
//     permissions need admin consent;
//   - that the connection's app registration is homed in the tenant
//     (appOwnerOrganizationId), so it isn't an app from somewhere else.
func (s *Service) checkConnection(ctx context.Context, c azure.Credentials) error {
	ctx, cancel := context.WithTimeout(ctx, TestTimeout)
	defer cancel()
	tg := s.graph.Tenant(c)
	if err := tg.CheckToken(ctx); err != nil {
		s.log.InfoContext(ctx, "refused an Entra connection that can't get a token", "tenant_id", c.TenantID, "error", err)
		return &ConnectionRejectedError{Problem: azure.ProblemOf(err)}
	}
	perms, err := tg.Permissions(ctx)
	switch {
	case azure.ProblemOf(err) == azure.ProblemConsentMissing:
		perms = azure.Permissions{WriteMode: azure.WriteModeInsufficient}
	case err != nil:
		s.log.InfoContext(ctx, "refused an Entra connection whose permissions can't be read", "tenant_id", c.TenantID, "error", err)
		return &ConnectionRejectedError{Problem: azure.ProblemOf(err)}
	}
	if perms.WriteMode == azure.WriteModeInsufficient {
		s.log.WarnContext(ctx, "refused an Entra connection with no admin-granted Graph role that reads app registrations",
			"tenant_id", c.TenantID, "client_id", c.ClientID, "granted", perms.Granted)
		return ErrConnectionNotConsented
	}
	if perms.AppOwnerTenantID != c.TenantID {
		s.log.WarnContext(ctx, "refused an Entra connection whose app registration is homed in another tenant",
			"tenant_id", c.TenantID, "client_id", c.ClientID, "app_owner_tenant_id", perms.AppOwnerTenantID)
		return ErrConnectionNotInTenant
	}
	return nil
}

// allowTest reports whether Test connection may run for the Entra tenant
// now, and records that it did. The limit is per API process.
func (s *Service) allowTest(tenantID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	if last, ok := s.lastTested[tenantID]; ok && now.Sub(last) < TestInterval {
		return &RateLimitedError{RetryAfter: TestInterval - now.Sub(last)}
	}
	for id, at := range s.lastTested {
		if now.Sub(at) >= TestInterval {
			delete(s.lastTested, id)
		}
	}
	s.lastTested[tenantID] = now
	return nil
}

// Tenant is a registered Entra tenant, with how many app registrations the
// mirror holds for it, and how often it syncs.
type Tenant struct {
	dbq.EntraTenant
	AppRegistrations int64
	// SyncIntervalSeconds is how often it syncs: its Organization's sync
	// interval for a delta query, or its list sync interval for a list sync.
	SyncIntervalSeconds int
}

// intervalOf is how often an Entra tenant syncs, by its sync mode, with its
// Organization's intervals.
func intervalOf(row dbq.EntraTenant, iv dbq.GetOrganizationSyncIntervalsRow) int {
	if row.SyncMode == syncModeList {
		return int(iv.ListSyncIntervalSeconds)
	}
	return int(iv.SyncIntervalSeconds)
}

func (s *Service) intervals(ctx context.Context, orgID uuid.UUID) (dbq.GetOrganizationSyncIntervalsRow, error) {
	iv, err := s.q.GetOrganizationSyncIntervals(ctx, orgID)
	if err != nil {
		return dbq.GetOrganizationSyncIntervalsRow{}, fmt.Errorf("read the Organization's sync intervals: %w", err)
	}
	return iv, nil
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
	iv, err := s.intervals(ctx, m.OrgID)
	if err != nil {
		return nil, err
	}
	out := make([]Tenant, len(rows))
	for i, r := range rows {
		out[i] = Tenant{EntraTenant: r, AppRegistrations: counts[r.TenantID], SyncIntervalSeconds: intervalOf(r, iv)}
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
	iv, err := s.intervals(ctx, row.OrganizationID)
	if err != nil {
		return Tenant{}, err
	}
	return Tenant{EntraTenant: row, AppRegistrations: counts[row.TenantID], SyncIntervalSeconds: intervalOf(row, iv)}, nil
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
	// Prove the admin holds a credential in this tenant before claiming it:
	// a tenant ID alone is public.
	if err := s.checkConnection(ctx, azure.Credentials{TenantID: r.TenantID, ClientID: r.ClientID, ClientSecret: secret}); err != nil {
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
		if err := notKeyVaultConnection(ctx, q, m.OrgID, r.ClientID); err != nil {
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
			return errTenantTaken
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
			Related:      audit.ForEntraTenant(row.TenantID),
			Details: map[string]any{
				"displayName":    row.DisplayName,
				"usersMaySignIn": row.UsersMaySignIn,
				"clientId":       row.ClientID.String(),
			},
		})
	})
	if errors.Is(err, errTenantTaken) {
		return Tenant{}, s.whyTaken(ctx, m, r.TenantID)
	}
	if err != nil {
		return Tenant{}, err
	}
	s.log.InfoContext(ctx, "registered an Entra tenant", "organization_id", m.OrgID, "tenant_id", row.TenantID)
	// It has no app registrations yet.
	return s.withCount(ctx, row)
}

// errTenantTaken means the Entra tenant is already registered somewhere.
var errTenantTaken = errors.New("the Entra tenant is already registered")

// whyTaken says why an Entra tenant that's already registered can't be:
// ErrAlreadyRegistered if this Organization has it, which its admins can
// see anyway, and otherwise only ErrCannotRegister, so that whether
// another Organization has it shows up in the log alone.
func (s *Service) whyTaken(ctx context.Context, m tenancy.Membership, tenantID uuid.UUID) error {
	_, err := s.q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: tenantID})
	switch {
	case err == nil:
		return ErrAlreadyRegistered
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("read Entra tenant: %w", err)
	}
	s.log.WarnContext(ctx, "refused to register an Entra tenant that another Organization has registered",
		"organization_id", m.OrgID, "account_id", m.AccountID, "tenant_id", tenantID)
	return ErrCannotRegister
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

	// A new connection must get a token in this tenant before it's saved,
	// as when registering. checked is the client ID that was proven.
	var checked uuid.UUID
	// replacesClient is whether the change replaces the connection's client
	// ID, as the Entra tenant read now.
	replacesClient := false
	if u.ClientID != nil || u.ClientSecret != nil {
		current, err := s.q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: tenantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return Tenant{}, tenancy.ErrNotFound
		}
		if err != nil {
			return Tenant{}, fmt.Errorf("read Entra tenant: %w", err)
		}
		checked = current.ClientID
		if u.ClientID != nil {
			checked = *u.ClientID
		}
		replacesClient = checked != current.ClientID
		if checked != current.ClientID && u.ClientSecret == nil {
			return Tenant{}, ErrClientSecretRequired
		}
		if u.ClientSecret != nil {
			if err := s.checkConnection(ctx, azure.Credentials{TenantID: tenantID, ClientID: checked, ClientSecret: secret}); err != nil {
				return Tenant{}, err
			}
		}
	}

	var row dbq.EntraTenant
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		// Replacing the client ID releases the old connection's app
		// registration, which writes its row: a sync may hold it, so that
		// change waits for the sync's write to the mirror (for update). Any
		// other doesn't (for no key update).
		var before dbq.EntraTenant
		var err error
		if replacesClient {
			before, err = q.GetEntraTenantForUpdate(ctx, dbq.GetEntraTenantForUpdateParams{OrganizationID: m.OrgID, TenantID: tenantID})
		} else {
			before, err = q.GetEntraTenantForNoKeyUpdate(ctx, dbq.GetEntraTenantForNoKeyUpdateParams{OrganizationID: m.OrgID, TenantID: tenantID})
		}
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
		if clientID != before.ClientID && !replacesClient {
			// Someone else changed the client ID since it was read, so this
			// change would replace it without the lock that needs. That's
			// what the admin needs to hear, with a client secret or without.
			return ErrConnectionChanged
		}
		if clientID != before.ClientID && u.ClientSecret == nil {
			return ErrClientSecretRequired
		}
		if clientID != before.ClientID {
			// A connection's app registration can't be claimed, and claims
			// change under the same Organization lock.
			claimed, err := q.ListClaimedAppRegistrationsWithClientID(ctx, dbq.ListClaimedAppRegistrationsWithClientIDParams{
				OrganizationID: m.OrgID, ClientID: clientID,
			})
			if err != nil {
				return fmt.Errorf("check whether a Team claims the app registration: %w", err)
			}
			if len(claimed) > 0 {
				return &ClaimedAppError{AppRegistration: claimed[0].DisplayName, Team: claimed[0].TeamName}
			}
			if err := notKeyVaultConnection(ctx, q, m.OrgID, clientID); err != nil {
				return err
			}
		}
		if u.ClientSecret != nil {
			if clientID != checked {
				return ErrConnectionChanged
			}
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
			// What self-rotation knew about the old client secret no longer
			// holds.
			if err := q.ResetEntraSelfRotation(ctx, tenantID); err != nil {
				return fmt.Errorf("reset the Entra connection's self-rotation: %w", err)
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
			Related:      audit.ForEntraTenant(tenantID),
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
// Organization admin typed it to confirm. It fails with a
// *ConnectionInUseError while a Registered vault uses its Entra connection,
// the Organization's setting for unregistered vaults names it, or a Rotation
// binding of another Entra tenant's app registration records it.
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
		if err := connectionUnused(ctx, q, m, tenantID); err != nil {
			return err
		}
		// Not while a cleanup of Expired client secrets in it is running, or
		// has deleted one it hasn't recorded yet: removing the tenant would
		// take its record with it.
		if err := expiredcleanup.YieldTenant(ctx, q, m.OrgID, tenantID); err != nil {
			return err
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
		_, err = q.DeleteEntraTenant(ctx, dbq.DeleteEntraTenantParams{OrganizationID: m.OrgID, TenantID: tenantID})
		for _, constraint := range []string{
			"registered_vaults_entra_tenant_fkey", "organizations_unregistered_vault_entra_tenant_fkey", "rotation_bindings_vault_entra_tenant_fkey",
		} {
			// Each is changed under the same lock, so connectionUnused finds
			// them first.
			if isViolation(err, foreignKeyViolation, constraint) {
				return &ConnectionInUseError{}
			}
		}
		if err != nil {
			return fmt.Errorf("remove Entra tenant: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.EntraTenantRemoved,
			TargetType:   audit.TargetEntraTenant,
			TargetID:     tenantID.String(),
			Related:      audit.ForEntraTenant(tenantID),
			Details:      map[string]any{"displayName": row.DisplayName, "appRegistrations": mirrored},
		})
	})
}

// connectionUnused fails with a *ConnectionInUseError, saying all it finds,
// if Lookout reaches vaults with the Entra tenant's Entra connection. The
// caller holds the Organization's lock.
func connectionUnused(ctx context.Context, q *dbq.Queries, m tenancy.Membership, tenantID uuid.UUID) error {
	vaults, err := q.ListRegisteredVaultsUsingTenant(ctx, dbq.ListRegisteredVaultsUsingTenantParams{OrganizationID: m.OrgID, EntraTenantID: tenantID})
	if err != nil {
		return fmt.Errorf("list the Registered vaults that use the Entra connection: %w", err)
	}
	set, err := q.GetKeyVaultSettings(ctx, m.OrgID)
	if err != nil {
		return fmt.Errorf("read the setting for unregistered vaults: %w", err)
	}
	apps, err := q.ListAppsRecordingTenant(ctx, dbq.ListAppsRecordingTenantParams{OrganizationID: m.OrgID, EntraTenantID: tenantID, PageSize: maxNamed})
	if err != nil {
		return fmt.Errorf("list the app registrations whose Rotation bindings use the Entra connection: %w", err)
	}
	teams, err := q.CountBindingsRecordingTenantByTeam(ctx, dbq.CountBindingsRecordingTenantByTeamParams{OrganizationID: m.OrgID, EntraTenantID: tenantID, PageSize: maxNamed})
	if err != nil {
		return fmt.Errorf("count the Rotation bindings that use the Entra connection: %w", err)
	}
	inUse := &ConnectionInUseError{
		Vaults: vaults, Setting: set.UnregisteredVaultEntraTenantID != nil && *set.UnregisteredVaultEntraTenantID == tenantID,
	}
	for _, a := range apps {
		inUse.Bindings.Bindings, inUse.Bindings.AppRegistrations = a.Bindings, a.Apps
		inUse.Bindings.AppNames = append(inUse.Bindings.AppNames, a.DisplayName)
	}
	for _, t := range teams {
		inUse.Bindings.Teams = t.Teams
		inUse.Bindings.PerTeam = append(inUse.Bindings.PerTeam, TeamBindings{TeamName: t.Name, Bindings: t.Bindings})
	}
	if len(inUse.Vaults) == 0 && !inUse.Setting && inUse.Bindings.Bindings == 0 {
		return nil
	}
	return inUse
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

// TestTimeout bounds Test connection, and the check of a connection being
// saved, which an Organization admin waits on.
const TestTimeout = azure.RequestTimeout

// Test acquires a token through the Entra tenant's connection and reads
// the permissions granted to it, then stores the write mode they give.
// Only Organization admins can: the admin asks it to, to check the
// connection works.
//
// For an Entra tenant with list syncs, a connection that works then tries a
// delta query (ProbeDelta), so a tenant that switched to list sync has a way
// back besides saving its connection. If Microsoft Graph answers it, the
// tenant switches back to delta queries, recorded in the audit log as the
// admin's; its next sync is a full sync from a delta query, which switches it
// to list sync again if Graph refuses that one. If Graph refuses it as
// unsupported, the tenant stays on list sync and the test still passes.
// Anything else fails the test, as any other read would.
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
	if err := s.allowTest(tenantID); err != nil {
		return TestResult{}, err
	}
	creds, err := OpenCredentials(s.q, s.keys, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	if errors.Is(err, secretbox.ErrOpen) {
		s.log.WarnContext(ctx, "Test connection: can't decrypt the connection's client secret", "tenant_id", tenantID,
			"key_version", row.ClientSecretKeyVersion, "error", err)
		return TestResult{
			Problem: azure.ProblemClientSecretUnreadable,
			Message: unreadableAdvice(s.keys, row.ClientSecretKeyVersion, err),
		}, nil
	}
	if err != nil {
		return TestResult{}, err
	}

	// CheckToken asks for a new token, so this proves the connection works
	// now, not when a cached token was issued.
	ctx, cancel := context.WithTimeout(ctx, TestTimeout)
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
		return TestResult{
			Problem: azure.ProblemConsentMissing, Message: azure.ProblemConsentMissing.Advice(),
			WriteMode: &perms.WriteMode, Granted: perms.Granted,
		}, nil
	}
	if row.SyncMode == syncModeList {
		words, err := s.retryDelta(ctx, m, tg, row)
		if errors.Is(err, tenancy.ErrNotFound) || errors.Is(err, tenancy.ErrForbidden) {
			// Removed while the test ran, or the admin is one no longer.
			return TestResult{}, err
		}
		if err != nil {
			s.log.InfoContext(ctx, "Test connection: can't try a delta query", "tenant_id", tenantID, "error", err)
			res := failed(err)
			res.WriteMode, res.Granted = &perms.WriteMode, perms.Granted
			return res, nil
		}
		res.Message += " " + words
	}
	return res, nil
}

// Test connection's words for what trying a delta query found.
const (
	switchedToDeltaWords = "Microsoft Graph accepted a delta query, so Lookout switched this Entra tenant back to delta query. Its next sync reads every app registration."
	stillListWords       = "Microsoft Graph still refuses delta queries for this Entra tenant, so Lookout keeps a list sync."
	// The test didn't switch it, as it changed meanwhile.
	alreadyDeltaWords      = "Microsoft Graph accepted a delta query. This Entra tenant had already switched back to delta query while the test ran."
	connectionChangedWords = "Microsoft Graph accepted a delta query, but this Entra tenant's connection changed while the test ran, so Lookout left it on list sync. Test the connection again."
	changedWords           = "Microsoft Graph accepted a delta query, but this Entra tenant changed while the test ran, so Lookout left it on list sync. Test the connection again."
)

// retryDelta tries a delta query of an Entra tenant with list syncs, for Test
// connection, and switches it back to delta queries if Graph answers it. It
// returns what it found, in words for the test's message, or the error of a
// delta query Graph didn't answer for any other reason.
func (s *Service) retryDelta(ctx context.Context, m tenancy.Membership, tg azure.TenantGraph, row dbq.EntraTenant) (string, error) {
	err := tg.ProbeDelta(ctx)
	if errors.Is(err, azure.ErrDeltaUnsupported) {
		return stillListWords, nil
	}
	if err != nil {
		return "", fmt.Errorf("try a delta query: %w", err)
	}
	words := switchedToDeltaWords
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		// Still an Organization admin, as the audit entry says, now the
		// Organization is locked: one demoted or removed while Graph
		// answered switches nothing.
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		name, err := q.SwitchEntraTenantToDeltaSync(ctx, dbq.SwitchEntraTenantToDeltaSyncParams{
			OrganizationID: m.OrgID, TenantID: row.TenantID, ConnectionSetAt: row.ClientSecretSetAt,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			// Nothing switched: say what it is now.
			words, err = changedMeanwhile(ctx, q, m, row)
			return err
		}
		if err != nil {
			return fmt.Errorf("switch the Entra tenant back to delta queries: %w", err)
		}
		return audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID,
			Actor:        m.Actor(),
			Action:       audit.EntraTenantSwitchedToDeltaSync,
			TargetType:   audit.TargetEntraTenant,
			TargetID:     row.TenantID.String(),
			Related:      audit.ForEntraTenant(row.TenantID),
			Details:      map[string]any{"displayName": name},
		})
	})
	if err != nil {
		return "", err
	}
	if words == switchedToDeltaWords {
		s.log.InfoContext(ctx, "Test connection: Microsoft Graph answered a delta query, so the Entra tenant has delta syncs again", "tenant_id", row.TenantID)
	}
	return words, nil
}

// changedMeanwhile says what an Entra tenant that Test connection found
// answers delta queries is now, when the test didn't switch it back to delta
// queries because it changed while the test ran, from read, the row the test
// read: its connection was saved, which switches it back itself, or changed,
// or it was removed, which fails with tenancy.ErrNotFound.
func changedMeanwhile(ctx context.Context, q *dbq.Queries, m tenancy.Membership, read dbq.EntraTenant) (string, error) {
	now, err := q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: read.TenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", tenancy.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read Entra tenant: %w", err)
	}
	switch {
	case now.SyncMode == syncModeDelta:
		return alreadyDeltaWords, nil
	case !now.ClientSecretSetAt.Equal(read.ClientSecretSetAt):
		return connectionChangedWords, nil
	}
	return changedWords, nil
}

func failed(err error) TestResult {
	p := azure.ProblemOf(err)
	return TestResult{Problem: p, Message: p.Advice()}
}

func (s *Service) recordWriteMode(ctx context.Context, tenantID uuid.UUID, connectionSetAt time.Time, p azure.Permissions) {
	if err := recordWriteMode(ctx, s.q, tenantID, connectionSetAt, s.Now(), p); err != nil {
		s.log.WarnContext(ctx, "couldn't store the write mode", "tenant_id", tenantID, "error", err)
	}
}

// recordWriteMode stores p, detected at checkedAt by the caller's clock.
func recordWriteMode(ctx context.Context, q *dbq.Queries, tenantID uuid.UUID, connectionSetAt, checkedAt time.Time, p azure.Permissions) error {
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
		TenantID: tenantID, ConnectionSetAt: connectionSetAt, CheckedAt: checkedAt,
		WriteMode: &mode, GrantedPermissions: granted, ServicePrincipalID: sp, Insufficient: p.WriteMode == azure.WriteModeInsufficient,
	}); err != nil {
		return fmt.Errorf("store the write mode: %w", err)
	}
	return nil
}

// SealClientSecret seals a client secret of the Entra tenant's Entra
// connection, as it's stored on its entra_tenants row, for package
// selfrotation, which seals the client secrets it creates.
func SealClientSecret(keys *secretbox.Keyring, tenantID uuid.UUID, secret logging.Secret) (version int32, ciphertext []byte, err error) {
	s := &Service{keys: keys}
	sealed, err := s.seal(tenantID, secret)
	return sealed.version, sealed.ciphertext, err
}

// OpenCredentials opens an Entra connection's sealed client secret, as
// stored on its entra_tenants row, for the packages that reach Azure
// through the connection: package bindings, for Graph and Key Vault, and
// package selfrotation.
//
// Their fallback reads the previous client secret with q, when Entra refuses
// this one, so q mustn't be in a transaction.
func OpenCredentials(q *dbq.Queries, keys *secretbox.Keyring, tenantID, clientID uuid.UUID, version int32, ciphertext []byte) (azure.Credentials, error) {
	secret, err := OpenClientSecret(keys, tenantID, version, ciphertext)
	if err != nil {
		return azure.Credentials{}, err
	}
	return azure.Credentials{
		TenantID: tenantID, ClientID: clientID, ClientSecret: secret,
		Fallback: prevsecret.ForEntra(q, tenantID, func(version int32, ciphertext []byte) (logging.Secret, error) {
			return OpenClientSecret(keys, tenantID, version, ciphertext)
		}),
	}, nil
}

// OpenClientSecret opens a client secret sealed for the Entra tenant's Entra
// connection: its current or previous one, or a self-rotation's pending one.
func OpenClientSecret(keys *secretbox.Keyring, tenantID uuid.UUID, version int32, ciphertext []byte) (logging.Secret, error) {
	plain, err := keys.Open(secretbox.Sealed{KeyVersion: int(version), Ciphertext: ciphertext}, aad(tenantID))
	if err != nil {
		return "", fmt.Errorf("%w for Entra tenant %s: %w", ErrConnectionUnavailable, tenantID, err)
	}
	return logging.Secret(plain), nil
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
	return isViolation(err, "23505", constraint)
}

// foreignKeyViolation is Postgres's error code for one.
const foreignKeyViolation = "23503"

func isViolation(err error, code, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code && pgErr.ConstraintName == constraint
}
