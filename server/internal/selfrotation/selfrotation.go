// Package selfrotation rotates Lookout's own connection client secrets
// (ADR-0002, ADR-0003): each Entra connection's through that connection,
// and each Mail connection's and Key Vault connection's through the Entra
// connection of the same Entra tenant, if it's registered to the same
// Organization. It's separate from Rotation bindings: a connection's app
// registration can never have one, and the new client secret goes into
// Lookout's own credential store, sealed with the master key, rather than
// into Key Vault.
//
//   - Service is what the API uses: each connection's self-rotation status,
//     and turning self-rotation on or off, which Organization admins can.
//   - Rotator is what the worker uses: one look at one connection, run by
//     the CheckArgs job, which the ScheduleArgs job queues, and so does
//     each sync of an Entra tenant for its connections that need one
//     (QueueAfterSync). A look works out which of the app registration's
//     client secrets is the stored one, removes superseded client secrets
//     that have expired, rotates the stored one once it's within the
//     Organization default rotation threshold, and, when Lookout won't
//     rotate it, sends Organization admins Expiry warnings instead.
//
// A rotation creates the client secret with Graph's addPassword, seals it
// into the database at once, checks that Entra issues tokens for it three
// times in a row, and only then switches the connection to it. The value never reaches a log,
// a job's arguments, an error, an event or an HTTP response; in the
// database it's only ever sealed.
package selfrotation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Connection is which kind of connection a self-rotation rotates.
type Connection string

// Connections.
const (
	ConnectionEntra    Connection = "entra"
	ConnectionMail     Connection = "mail"
	ConnectionKeyVault Connection = "key_vault"
)

// Status is what Lookout is doing about a connection's client secret, as
// the API shows it.
type Status string

// Statuses, in the order Lookout decides them.
const (
	// StatusDisabled means an Organization admin turned self-rotation off.
	// Lookout sends Expiry warnings instead.
	StatusDisabled Status = "disabled"
	// StatusBlocked means Lookout can't create client secrets on the
	// connection's app registration. Lookout sends Expiry warnings instead.
	StatusBlocked Status = "blocked"
	// StatusRotationFailing means rotations have failed repeatedly. The stored
	// client secret still works until it expires.
	StatusRotationFailing Status = "rotation_failing"
	// StatusExpiryUnknown means Lookout can't tell which client secret is
	// the stored one, so it doesn't rotate it.
	StatusExpiryUnknown Status = "expiry_unknown"
	// StatusPending means the worker hasn't looked at it yet, or is
	// waiting for the first sync of the Entra tenant its app registration
	// is in.
	StatusPending Status = "pending"
	// StatusScheduled means Lookout rotates it when it's due.
	StatusScheduled Status = "scheduled"
)

// Expiry statuses: how Lookout knows which client secret is the stored one.
const (
	ExpiryUnchecked = "unchecked"
	ExpiryKnown     = "known"
	ExpiryAmbiguous = "ambiguous"
	ExpiryNotFound  = "not_found"
	// ExpiryUnseen means no Entra connection of the Organization can read
	// the app registration's client secrets, or Graph definitely refused
	// to, such as with a 403.
	ExpiryUnseen = "unseen"
)

// Blocked is why Lookout can't create client secrets on a connection's app
// registration.
type Blocked string

// Reasons Lookout can't rotate.
const (
	// BlockedNoEntraConnection means no Entra connection of the
	// Organization is in the Mail connection's or Key Vault connection's
	// Entra tenant. Another Organization's doesn't count.
	BlockedNoEntraConnection Blocked = "no_entra_connection"
	// BlockedNotMirrored means Lookout doesn't mirror the app registration.
	BlockedNotMirrored Blocked = "not_mirrored"
	// BlockedDeletedInEntra means the app registration is deleted in Entra.
	BlockedDeletedInEntra Blocked = "deleted_in_entra"
	// BlockedNotOwner means the Entra connection is Owned-only and isn't an
	// Entra owner of the app registration.
	BlockedNotOwner Blocked = "not_owner"
	// BlockedReadOnly means the Entra connection is Read-only.
	BlockedReadOnly Blocked = "read_only"
	// BlockedInsufficient means the Entra connection lacks permissions.
	BlockedInsufficient Blocked = "insufficient"
	// BlockedWriteModeUnknown means Lookout hasn't detected the write mode.
	BlockedWriteModeUnknown Blocked = "write_mode_unknown"
)

// adviceContext is what advice needs to name things.
type adviceContext struct {
	connection Connection
	// tenantID is the connection's Entra tenant, and clientID its app
	// registration's client ID.
	tenantID, clientID uuid.UUID
	// servicePrincipalID is the writing Entra connection's, if known.
	servicePrincipalID *uuid.UUID
}

func (c adviceContext) app() string {
	if c.connection == ConnectionEntra {
		return "the Entra connection's own app registration"
	}
	return c.name() + "'s app registration"
}

// name is the connection's kind, in a sentence.
func (c adviceContext) name() string {
	switch c.connection {
	case ConnectionMail:
		return "the Mail connection"
	case ConnectionKeyVault:
		return "the Key Vault connection"
	}
	return "the Entra connection"
}

// Advice says why Lookout can't rotate, and what to do.
func (b Blocked) advice(c adviceContext) string {
	fallback := " Until then, Lookout emails Organization admins Expiry warnings before the client secret expires, or, while it can't see when it expires, a weekly reminder."
	switch b {
	case BlockedNoEntraConnection:
		return fmt.Sprintf("Lookout rotates %s's client secret through the Entra connection of the same Entra tenant, and this Organization has no Entra tenant %s registered. "+
			"Register it, with an Entra connection that may write to %s (Tenant-wide, or Owned-only and one of its Entra owners), to let Lookout rotate it.", c.name(), c.tenantID, c.app()) + fallback
	case BlockedNotMirrored:
		return fmt.Sprintf("Lookout doesn't mirror %s (client ID %s) from the Entra tenant. Wait for the next sync, and check that the client ID is right.", c.app(), c.clientID) + fallback
	case BlockedDeletedInEntra:
		return fmt.Sprintf("%s (client ID %s) was deleted in Entra. Restore it, or set up the connection with another app registration.", upper(c.app()), c.clientID) + fallback
	case BlockedNotOwner:
		sp := "the Entra connection's service principal"
		cmd := ""
		if c.servicePrincipalID != nil {
			sp = fmt.Sprintf("the Entra connection's service principal (object ID %s)", *c.servicePrincipalID)
			cmd = fmt.Sprintf(" For example: az ad app owner add --id %s --owner-object-id %s.", c.clientID, *c.servicePrincipalID)
		}
		return fmt.Sprintf("The Entra connection is Owned-only, and isn't an Entra owner of %s (client ID %s), so Lookout can't create a client secret on it. "+
			"Add %s as an owner of that app registration in Entra, then refresh the app registration in Lookout.%s", c.app(), c.clientID, sp, cmd) + fallback
	case BlockedReadOnly:
		return "The Entra connection only has Application.Read.All, so Lookout can't create client secrets. Grant Application.ReadWrite.All (Tenant-wide), " +
			"or Application.ReadWrite.OwnedBy (Owned-only) and make the connection an Entra owner of " + c.app() + ", with admin consent, then test the Entra connection." + fallback
	case BlockedInsufficient:
		return "The Entra connection lacks the Microsoft Graph permissions Lookout needs. " + azure.ProblemConsentMissing.Advice() + fallback
	case BlockedWriteModeUnknown:
		return "Lookout hasn't detected the Entra connection's write mode yet. Test the Entra connection, then wait for the next check." + fallback
	}
	return string(b)
}

func upper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// unseenByOutage reports whether the row is unseen because reading its
// app registration kept failing for UnsureFor in a way that may pass,
// rather than because of a definite answer.
func unseenByOutage(row dbq.ConnectionSelfRotation) bool {
	return row.ExpiryStatus == ExpiryUnseen && row.ExpiryUnseenByOutage
}

// expiryAdvice says why Lookout doesn't know when the stored client secret
// expires, and what to do. outage means it's unseen because reading the
// app registration has kept failing for UnsureFor in a way that may pass.
func expiryAdvice(status string, outage bool, c adviceContext) string {
	if status == ExpiryUnseen && outage {
		return fmt.Sprintf("Lookout can't see this credential: reading the client secrets of %s (client ID %s) in Entra tenant %s has kept failing for more than %d hours, "+
			"with timeouts, throttling or server errors, so Lookout can't tell when the stored one expires. Lookout reminds Organization admins weekly until it can see it.",
			c.app(), c.clientID, c.tenantID, int(UnsureFor.Hours()))
	}
	switch status {
	case ExpiryAmbiguous:
		return fmt.Sprintf("Several client secrets of %s (client ID %s) start with the same characters as the stored one, so Lookout can't tell which it is, and doesn't rotate it. "+
			"It warns before the soonest of them expires. Enter a new client secret for the connection in Lookout, or remove the client secrets it no longer uses in Entra, and Lookout looks again.", c.app(), c.clientID)
	case ExpiryNotFound:
		return fmt.Sprintf("None of the client secrets of %s (client ID %s) matches the stored one, so Lookout can't tell when it expires. "+
			"Check that the connection's client ID is right, and enter a current client secret for the connection in Lookout. Lookout reminds Organization admins weekly until it can tell.", c.app(), c.clientID)
	case ExpiryUnseen:
		return fmt.Sprintf("Lookout can't see this credential: no Entra connection of this Organization can read the client secrets of %s (client ID %s) in Entra tenant %s, so Lookout can't tell when the stored one expires. "+
			"Register that Entra tenant with an Entra connection granted Application.Read.All or more, with admin consent, and check the client ID. Lookout reminds Organization admins weekly until it can see it.",
			c.app(), c.clientID, c.tenantID)
	}
	return ""
}

// View is a connection's self-rotation, as the API shows it.
type View struct {
	Connection Connection
	Enabled    bool
	Status     Status
	// ExpiryStatus is how Lookout knows which client secret is the stored
	// one, and so when it expires.
	ExpiryStatus string
	// KeyID and ExpiresAt are the stored client secret's, once known.
	KeyID               *uuid.UUID
	ExpiresAt           *time.Time
	LastRotatedAt       *time.Time
	LastAttemptAt       *time.Time
	ConsecutiveFailures int
	FailingSince        *time.Time
	// Problem says what stops Lookout rotating it and what to do, if
	// anything does.
	Problem *string
	// LastError says why the last rotation failed, until one succeeds.
	LastError *string
	// Superseded are the client secrets self-rotation replaced, which it
	// removes once they expire.
	Superseded []Superseded
}

// Superseded is a client secret a self-rotation replaced.
type Superseded struct {
	KeyID     uuid.UUID
	ExpiresAt *time.Time
}

// Pending is a connection's self-rotation before the worker has created its
// row.
func Pending(c Connection) View {
	return View{Connection: c, Enabled: true, Status: StatusPending, ExpiryStatus: ExpiryUnchecked, Superseded: []Superseded{}}
}

func viewOf(row dbq.ConnectionSelfRotation, superseded []dbq.ConnectionSupersededClientSecret, c adviceContext) View {
	v := View{
		Connection: Connection(row.Connection), Enabled: row.Enabled, ExpiryStatus: row.ExpiryStatus,
		KeyID: row.KeyID, ExpiresAt: row.EndAt, LastRotatedAt: row.LastRotatedAt, LastAttemptAt: row.LastAttemptAt,
		ConsecutiveFailures: int(row.ConsecutiveFailures), FailingSince: row.FailingSince, LastError: row.LastError,
		Superseded: []Superseded{},
	}
	for _, s := range superseded {
		if s.SelfRotationID == row.ID {
			v.Superseded = append(v.Superseded, Superseded{KeyID: s.KeyID, ExpiresAt: s.EndAt})
		}
	}
	problem := ""
	switch {
	case !row.Enabled:
		v.Status = StatusDisabled
	case row.Blocked != nil:
		v.Status = StatusBlocked
	case row.FailingSince != nil:
		v.Status = StatusRotationFailing
	case row.ExpiryStatus == ExpiryAmbiguous || row.ExpiryStatus == ExpiryNotFound || row.ExpiryStatus == ExpiryUnseen:
		v.Status = StatusExpiryUnknown
	case row.ExpiryStatus == ExpiryUnchecked:
		v.Status = StatusPending
	default:
		v.Status = StatusScheduled
	}
	switch {
	case row.Blocked != nil && row.ExpiryStatus != ExpiryKnown && row.ExpiryStatus != ExpiryUnchecked:
		problem = Blocked(*row.Blocked).advice(c) + " " + expiryAdvice(row.ExpiryStatus, unseenByOutage(row), c)
	case row.Blocked != nil:
		problem = Blocked(*row.Blocked).advice(c)
	case row.ExpiryStatus == ExpiryAmbiguous || row.ExpiryStatus == ExpiryNotFound || row.ExpiryStatus == ExpiryUnseen:
		problem = expiryAdvice(row.ExpiryStatus, unseenByOutage(row), c)
	}
	if problem != "" {
		v.Problem = &problem
	}
	return v
}

// AppKey identifies a connection's app registration: its Entra tenant and
// client ID.
type AppKey struct {
	TenantID, ClientID uuid.UUID
}

// Service is the part of self-rotation the API uses.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
}

// New returns a Service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, q: dbq.New(pool)}
}

// ForOrganization returns the self-rotation of every connection of the
// Organization, by its app registration, for the master list and the Entra
// tenants page. Any Organization member can read it, but only Organization
// admins, who alone may see the Mail connection, see what's wrong with
// its self-rotation, and only they get the Key Vault connections', which
// nobody else may learn anything of.
func (s *Service) ForOrganization(ctx context.Context, m tenancy.Membership) (map[AppKey]View, error) {
	return s.ForOrganizationIn(ctx, s.pool, m)
}

// ForOrganizationIn is ForOrganization, read through db: a caller's
// REPEATABLE READ transaction, so that the client secret each self-rotation
// names is among the app registration's that the caller reads in it.
func (s *Service) ForOrganizationIn(ctx context.Context, db dbq.DBTX, m tenancy.Membership) (map[AppKey]View, error) {
	q := dbq.New(db)
	orgID := m.OrgID
	tenants, err := q.ListEntraTenants(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("list Entra tenants: %w", err)
	}
	rows, err := q.ListSelfRotationsOfOrganization(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("list self-rotations: %w", err)
	}
	superseded, err := q.ListSupersededConnectionSecrets(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("list superseded connection client secrets: %w", err)
	}
	spOf := map[uuid.UUID]*uuid.UUID{}
	out := map[AppKey]View{}
	for _, t := range tenants {
		spOf[t.TenantID] = t.ServicePrincipalID
		out[AppKey{t.TenantID, t.ClientID}] = Pending(ConnectionEntra)
	}
	mail, err := q.GetMailConnectionByOrganization(ctx, orgID)
	hasMail := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("read the Mail connection: %w", err)
	}
	if hasMail {
		out[AppKey{mail.TenantID, mail.ClientID}] = Pending(ConnectionMail)
	}
	if m.IsAdmin() {
		connections, err := q.ListKeyVaultConnections(ctx, dbq.ListKeyVaultConnectionsParams{OrganizationID: orgID})
		if err != nil {
			return nil, fmt.Errorf("list Key Vault connections: %w", err)
		}
		for _, k := range connections {
			out[AppKey{k.TenantID, k.ClientID}] = keyVaultViewOf(k.ID, rows, superseded, adviceContext{
				connection: ConnectionKeyVault, tenantID: k.TenantID, clientID: k.ClientID, servicePrincipalID: spOf[k.TenantID],
			})
		}
	}
	for _, t := range tenants {
		for _, r := range rows {
			if r.Connection == string(ConnectionEntra) && r.EntraTenantID != nil && *r.EntraTenantID == t.TenantID {
				out[AppKey{t.TenantID, t.ClientID}] = viewOf(r, superseded, adviceContext{
					connection: ConnectionEntra, tenantID: t.TenantID, clientID: t.ClientID, servicePrincipalID: t.ServicePrincipalID,
				})
			}
		}
	}
	if hasMail {
		for _, r := range rows {
			if r.Connection == string(ConnectionMail) {
				out[AppKey{mail.TenantID, mail.ClientID}] = viewOf(r, superseded, adviceContext{
					connection: ConnectionMail, tenantID: mail.TenantID, clientID: mail.ClientID, servicePrincipalID: spOf[mail.TenantID],
				})
				if !m.IsAdmin() {
					v := out[AppKey{mail.TenantID, mail.ClientID}]
					v.Problem, v.LastError = nil, nil
					out[AppKey{mail.TenantID, mail.ClientID}] = v
				}
			}
		}
	}
	return out, nil
}

// ForEntraTenant returns the Entra tenant's connection's self-rotation.
// Any Organization member can read it.
func (s *Service) ForEntraTenant(ctx context.Context, m tenancy.Membership, tenantID uuid.UUID) (View, error) {
	t, err := s.q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: m.OrgID, TenantID: tenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, tenancy.ErrNotFound
	}
	if err != nil {
		return View{}, fmt.Errorf("read Entra tenant: %w", err)
	}
	return s.entraView(ctx, s.q, t)
}

func (s *Service) entraView(ctx context.Context, q *dbq.Queries, t dbq.EntraTenant) (View, error) {
	row, err := q.GetEntraSelfRotation(ctx, dbq.GetEntraSelfRotationParams{OrganizationID: t.OrganizationID, TenantID: &t.TenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Pending(ConnectionEntra), nil
	}
	if err != nil {
		return View{}, fmt.Errorf("read the Entra connection's self-rotation: %w", err)
	}
	superseded, err := q.ListSupersededConnectionSecretsOf(ctx, row.ID)
	if err != nil {
		return View{}, fmt.Errorf("list superseded connection client secrets: %w", err)
	}
	return viewOf(row, superseded, adviceContext{
		connection: ConnectionEntra, tenantID: t.TenantID, clientID: t.ClientID, servicePrincipalID: t.ServicePrincipalID,
	}), nil
}

// ForMail returns the Mail connection's self-rotation, or
// mailconn.ErrNotConfigured. Only Organization admins can read it.
func (s *Service) ForMail(ctx context.Context, m tenancy.Membership) (View, error) {
	if !m.IsAdmin() {
		return View{}, tenancy.ErrForbidden
	}
	return s.mailView(ctx, s.q, m.OrgID)
}

func (s *Service) mailView(ctx context.Context, q *dbq.Queries, orgID uuid.UUID) (View, error) {
	mail, err := q.GetMailConnectionByOrganization(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, mailconn.ErrNotConfigured
	}
	if err != nil {
		return View{}, fmt.Errorf("read the Mail connection: %w", err)
	}
	row, err := q.GetMailSelfRotation(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Pending(ConnectionMail), nil
	}
	if err != nil {
		return View{}, fmt.Errorf("read the Mail connection's self-rotation: %w", err)
	}
	superseded, err := q.ListSupersededConnectionSecretsOf(ctx, row.ID)
	if err != nil {
		return View{}, fmt.Errorf("list superseded connection client secrets: %w", err)
	}
	c := adviceContext{connection: ConnectionMail, tenantID: mail.TenantID, clientID: mail.ClientID}
	if t, err := q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: orgID, TenantID: mail.TenantID}); err == nil {
		c.servicePrincipalID = t.ServicePrincipalID
	}
	return viewOf(row, superseded, c), nil
}

// ForKeyVaultConnection returns a Key Vault connection's self-rotation, or
// tenancy.ErrNotFound. Only Organization admins can read it.
func (s *Service) ForKeyVaultConnection(ctx context.Context, m tenancy.Membership, id uuid.UUID) (View, error) {
	if !m.IsAdmin() {
		return View{}, tenancy.ErrForbidden
	}
	k, err := s.q.GetKeyVaultConnection(ctx, dbq.GetKeyVaultConnectionParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, tenancy.ErrNotFound
	}
	if err != nil {
		return View{}, fmt.Errorf("read the Key Vault connection: %w", err)
	}
	return s.keyVaultView(ctx, s.q, k)
}

func (s *Service) keyVaultView(ctx context.Context, q *dbq.Queries, k dbq.KeyVaultConnection) (View, error) {
	row, err := q.GetKeyVaultSelfRotation(ctx, dbq.GetKeyVaultSelfRotationParams{OrganizationID: k.OrganizationID, KeyVaultConnectionID: k.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Pending(ConnectionKeyVault), nil
	}
	if err != nil {
		return View{}, fmt.Errorf("read the Key Vault connection's self-rotation: %w", err)
	}
	superseded, err := q.ListSupersededConnectionSecretsOf(ctx, row.ID)
	if err != nil {
		return View{}, fmt.Errorf("list superseded connection client secrets: %w", err)
	}
	c := adviceContext{connection: ConnectionKeyVault, tenantID: k.TenantID, clientID: k.ClientID}
	if t, err := q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: k.OrganizationID, TenantID: k.TenantID}); err == nil {
		c.servicePrincipalID = t.ServicePrincipalID
	}
	return viewOf(row, superseded, c), nil
}

// ForKeyVaultConnections returns the self-rotation of each of the
// Organization's Key Vault connections, by the connection's ID. Only
// Organization admins can read it.
func (s *Service) ForKeyVaultConnections(ctx context.Context, m tenancy.Membership) (map[uuid.UUID]View, error) {
	if !m.IsAdmin() {
		return nil, tenancy.ErrForbidden
	}
	tenants, err := s.q.ListEntraTenants(ctx, m.OrgID)
	if err != nil {
		return nil, fmt.Errorf("list Entra tenants: %w", err)
	}
	spOf := map[uuid.UUID]*uuid.UUID{}
	for _, t := range tenants {
		spOf[t.TenantID] = t.ServicePrincipalID
	}
	connections, err := s.q.ListKeyVaultConnections(ctx, dbq.ListKeyVaultConnectionsParams{OrganizationID: m.OrgID})
	if err != nil {
		return nil, fmt.Errorf("list Key Vault connections: %w", err)
	}
	rows, err := s.q.ListSelfRotationsOfOrganization(ctx, m.OrgID)
	if err != nil {
		return nil, fmt.Errorf("list self-rotations: %w", err)
	}
	superseded, err := s.q.ListSupersededConnectionSecrets(ctx, m.OrgID)
	if err != nil {
		return nil, fmt.Errorf("list superseded connection client secrets: %w", err)
	}
	out := map[uuid.UUID]View{}
	for _, k := range connections {
		out[k.ID] = keyVaultViewOf(k.ID, rows, superseded, adviceContext{
			connection: ConnectionKeyVault, tenantID: k.TenantID, clientID: k.ClientID, servicePrincipalID: spOf[k.TenantID],
		})
	}
	return out, nil
}

// keyVaultViewOf is the Key Vault connection's self-rotation, of the
// Organization's.
func keyVaultViewOf(id uuid.UUID, rows []dbq.ConnectionSelfRotation, superseded []dbq.ConnectionSupersededClientSecret, c adviceContext) View {
	for _, r := range rows {
		if r.KeyVaultConnectionID != nil && *r.KeyVaultConnectionID == id {
			return viewOf(r, superseded, c)
		}
	}
	return Pending(ConnectionKeyVault)
}

// SetEntraEnabled turns the Entra connection's self-rotation on or off.
// Only Organization admins can, and a change is audited.
func (s *Service) SetEntraEnabled(ctx context.Context, m tenancy.Membership, tenantID uuid.UUID, enabled bool) (View, error) {
	if !m.IsAdmin() {
		return View{}, tenancy.ErrForbidden
	}
	var view View
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		// For no key update: it doesn't wait for a sync's write to the mirror.
		t, err := q.GetEntraTenantForNoKeyUpdate(ctx, dbq.GetEntraTenantForNoKeyUpdateParams{OrganizationID: m.OrgID, TenantID: tenantID})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read Entra tenant: %w", err)
		}
		id, err := q.EnsureEntraSelfRotation(ctx, dbq.EnsureEntraSelfRotationParams{OrganizationID: m.OrgID, TenantID: tenantID})
		if err != nil {
			return fmt.Errorf("create the Entra connection's self-rotation: %w", err)
		}
		if err := s.setEnabled(ctx, q, m, id, enabled, tenantID, audit.TargetEntraTenant, tenantID.String(), map[string]any{
			"connection": string(ConnectionEntra), "displayName": t.DisplayName,
		}); err != nil {
			return err
		}
		view, err = s.entraView(ctx, q, t)
		return err
	})
	return view, err
}

// SetMailEnabled turns the Mail connection's self-rotation on or off, or
// fails with mailconn.ErrNotConfigured. Only Organization admins can, and a
// change is audited.
func (s *Service) SetMailEnabled(ctx context.Context, m tenancy.Membership, enabled bool) (View, error) {
	if !m.IsAdmin() {
		return View{}, tenancy.ErrForbidden
	}
	var view View
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		mail, err := q.LockMailConnection(ctx, m.OrgID)
		if errors.Is(err, pgx.ErrNoRows) {
			return mailconn.ErrNotConfigured
		}
		if err != nil {
			return fmt.Errorf("read the Mail connection: %w", err)
		}
		id, err := q.EnsureMailSelfRotation(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("create the Mail connection's self-rotation: %w", err)
		}
		if err := s.setEnabled(ctx, q, m, id, enabled, mail.TenantID, audit.TargetMailConnection, m.OrgID.String(), map[string]any{
			"connection": string(ConnectionMail), "senderMailbox": mail.SenderMailbox,
		}); err != nil {
			return err
		}
		view, err = s.mailView(ctx, q, m.OrgID)
		return err
	})
	return view, err
}

// SetKeyVaultEnabled turns a Key Vault connection's self-rotation on or off,
// or fails with tenancy.ErrNotFound. Only Organization admins can, and a
// change is audited. It leaves the connection's version alone, as its display
// name and client secret are unchanged.
func (s *Service) SetKeyVaultEnabled(ctx context.Context, m tenancy.Membership, id uuid.UUID, enabled bool) (View, error) {
	if !m.IsAdmin() {
		return View{}, tenancy.ErrForbidden
	}
	var view View
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		k, err := q.GetKeyVaultConnectionForUpdate(ctx, dbq.GetKeyVaultConnectionForUpdateParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the Key Vault connection: %w", err)
		}
		row, err := q.EnsureKeyVaultSelfRotation(ctx, dbq.EnsureKeyVaultSelfRotationParams{OrganizationID: m.OrgID, KeyVaultConnectionID: id})
		if err != nil {
			return fmt.Errorf("create the Key Vault connection's self-rotation: %w", err)
		}
		if err := s.setEnabled(ctx, q, m, row, enabled, k.TenantID, audit.TargetKeyVaultConnection, id.String(), map[string]any{
			"connection": string(ConnectionKeyVault), "displayName": k.DisplayName,
		}); err != nil {
			return err
		}
		view, err = s.keyVaultView(ctx, q, k)
		return err
	})
	return view, err
}

func (s *Service) setEnabled(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id uuid.UUID, enabled bool, tenantID uuid.UUID,
	target, targetID string, details map[string]any,
) error {
	before, err := q.GetSelfRotation(ctx, id)
	if err != nil {
		return fmt.Errorf("read the self-rotation: %w", err)
	}
	if before.Enabled == enabled {
		return nil
	}
	if _, err := q.SetSelfRotationEnabled(ctx, dbq.SetSelfRotationEnabledParams{ID: id, Enabled: enabled}); err != nil {
		return fmt.Errorf("turn self-rotation on or off: %w", err)
	}
	details["enabled"] = enabled
	return audit.Record(ctx, q, audit.Entry{
		Organization: &m.OrgID, Actor: m.Actor(), Action: audit.SelfRotationChanged,
		TargetType: target, TargetID: targetID, Related: audit.ForEntraTenant(tenantID), Details: details,
	})
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return inTx(ctx, s.pool, s.q, func(_ pgx.Tx, q *dbq.Queries) error { return fn(q) })
}

func inTx(ctx context.Context, pool *pgxpool.Pool, q *dbq.Queries, fn func(tx pgx.Tx, q *dbq.Queries) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(tx, q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
