// Package keyvaults manages Registered vaults (GLOSSARY.md, ADR-0013): the
// Key Vaults an Organization admin registers, each with the connection
// Lookout reaches it with and the Teams it's shared with; and the
// Organization's setting for unregistered ones. Only Organization admins may
// use any of it, as only they may see a vault's connection, but SharedWith,
// which Teams choose their Rotation bindings' vaults from.
//
// Package vaultcreds decides which connection a Rotation binding's vault is
// reached with, and package bindings says which Teams may bind to one.
package keyvaults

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
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// Errors. The HTTP API turns each into a status and a message saying what
// to do. tenancy.ErrNotFound means the Organization has no such Registered
// vault, tenancy.ErrTeamNotFound no such Team, and tenancy.ErrForbidden
// what it means there.
var (
	ErrInvalidName = errors.New("invalid Registered vault name")
	// ErrNameTaken means another Registered vault in the Organization has
	// the name, ignoring case.
	ErrNameTaken = errors.New("another Registered vault has this name")
	// ErrInvalidVaultURI means Lookout doesn't call this vault URI.
	ErrInvalidVaultURI = azure.ErrInvalidVaultURI
	// ErrVaultNotAllowed means a Registered vault's URI is under a DNS suffix
	// the deployment no longer allows.
	ErrVaultNotAllowed = errors.New("the deployment no longer allows this vault URI")
	// ErrRegistered means the Organization has already registered the vault
	// URI.
	ErrRegistered = errors.New("the vault URI is already registered")
	// ErrConnectionNotFound means the Organization has no such Entra tenant or
	// Key Vault connection.
	ErrConnectionNotFound = errors.New("the Organization has no such connection")
	// ErrInvalidSharing means a vault shared with all Teams and with
	// selected ones too.
	ErrInvalidSharing = errors.New("a vault is shared with all Teams or with selected ones, not both")
	// ErrChanged means the vault's name, connection or sharing changed since
	// the version the change was made from.
	ErrChanged = errors.New("the Registered vault changed meanwhile")
	// ErrConnectionChanged means the connection changed while Lookout
	// checked the vault with it: the vault's, or the Entra connection's
	// client ID, or it was removed.
	ErrConnectionChanged    = errors.New("the connection changed while the vault was checked")
	ErrConfirmationMismatch = errors.New("confirmation doesn't match the Registered vault's name")
)

const (
	// MaxNameLength bounds a Registered vault's name, in characters.
	MaxNameLength = 100
	// MaxBindings is how many Rotation bindings Get lists.
	MaxBindings = 200
	// TestInterval is how often Test may run for one vault.
	TestInterval = 10 * time.Second
	// checkedSecret is the Key Vault secret a check lists the versions of.
	// It needn't exist.
	checkedSecret = "lookout-connection-test"
)

// CheckError means the check of the vault failed, so nothing was saved.
type CheckError struct {
	Problem azure.KeyVaultProblem
	// Connection is the connection's problem, for azure.KeyVaultConnection,
	// or "" if the vault refused its token.
	Connection azure.ConnectionProblem
	// Advice says what to do about it. It may name the connection.
	Advice string
	err    error
}

func (e *CheckError) Error() string { return "Key Vault check failed: " + e.err.Error() }

func (e *CheckError) Unwrap() error { return e.err }

// TeamBindings is how many Rotation bindings one Team has on a vault.
type TeamBindings struct {
	TeamID   uuid.UUID
	TeamName string
	Bindings int64
}

// InUseError means the vault can't be removed while these Teams have
// Rotation bindings on it.
type InUseError struct {
	Teams []TeamBindings
}

func (e *InUseError) Error() string {
	return fmt.Sprintf("the Registered vault has Rotation bindings of %d Teams", len(e.Teams))
}

// RateLimitedError means Test ran too recently for the vault.
type RateLimitedError struct {
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("Test vault ran less than %s ago", TestInterval)
}

// ProblemClientSecretUnreadable is the problem of a vault whose connection's
// client secret Lookout can't decrypt, so it never reached the vault.
const ProblemClientSecretUnreadable = vaulthealth.ProblemClientSecretUnreadable

// Service manages Registered vaults for the API, and checks them for the
// worker. It reaches Key Vault only to check a vault that's being registered,
// whose connection is changing, that an Organization admin tests, or that's due
// a check, and never writes.
type Service struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	keys     *secretbox.Keyring
	keyVault azure.KeyVault
	suffixes []string
	log      *slog.Logger
	// Now is the clock; tests replace it.
	Now func() time.Time
	// CheckTimeout bounds a check of a vault, which an Organization admin
	// waits on: by default azure.RequestTimeout. Tests shorten it.
	CheckTimeout time.Duration
	// Metrics, if set, counts the checks it records.
	Metrics *vaulthealth.Metrics
	// Email records the emails about vaults' health, with jobs.
	Email kvconn.Emailer
	// jobs, if set, asks for checks of the connections of vaults that get no
	// token.
	jobs *river.Client[pgx.Tx]

	mu         sync.Mutex
	lastTested map[uuid.UUID]time.Time
}

// New returns a Service. keys opens connections' client secrets; jobs queues
// checks, and emails about them, for the worker; extraSuffixes are the Key Vault DNS suffixes allowed
// besides vault.azure.net.
func New(pool *pgxpool.Pool, keys *secretbox.Keyring, keyVault azure.KeyVault, jobs *river.Client[pgx.Tx], extraSuffixes []string, log *slog.Logger) *Service {
	s := &Service{
		pool: pool, q: dbq.New(pool), keys: keys, keyVault: keyVault, jobs: jobs, suffixes: extraSuffixes, log: log,
		Now: time.Now, CheckTimeout: azure.RequestTimeout, lastTested: map[uuid.UUID]time.Time{},
	}
	if jobs != nil {
		s.Email.Recorder = notify.NewRecorder(jobs)
	}
	return s
}

// Team is a Team a vault is shared with.
type Team struct {
	ID   uuid.UUID
	Name string
}

// Vault is a Registered vault as Organization admins see it.
type Vault struct {
	dbq.RegisteredVault
	// Connection reaches it.
	Connection vaultcreds.Connection
	// Teams are those it's shared with, if it isn't shared with them all.
	Teams []Team
	// Bindings counts the Rotation bindings on it, and Failing those of
	// them that are failing.
	Bindings, Failing int64
	// Unregistered counts those that write to its vault URI without being
	// on it.
	Unregistered int64
	// LastWrittenAt is when one on it last wrote to it.
	LastWrittenAt *time.Time
}

// State is what the vault's last check found, of its connection with the client
// ID it has now.
func (v Vault) State() vaulthealth.State {
	return vaulthealth.OfRow(v.LastTestedAt, v.LastTestedClientID, v.Connection.ClientID, v.LastTestProblem, v.FirstFailureAt, v.FailingSince)
}

// LastTest is the vault's last test, or nil if there wasn't one of its
// connection with the client ID it has now.
func (v Vault) LastTest() *TestResult {
	if v.State().TestedAt == nil {
		return nil
	}
	res := TestResult{OK: v.LastTestProblem == nil, Message: passedMessage, TestedAt: *v.LastTestedAt}
	if v.LastTestProblem == nil {
		return &res
	}
	res.Problem = azure.KeyVaultProblem(*v.LastTestProblem)
	switch res.Problem {
	case ProblemClientSecretUnreadable:
		res.Message = azure.ProblemClientSecretUnreadable.KeyVaultAdvice()
	case vaulthealth.ProblemNotAllowed:
		res.Message = NotAllowedAdvice
	case azure.KeyVaultConnection:
		// Which of its problems it was isn't kept.
		res.Message = "Key Vault accepted no token of " + v.Connection.Name() + ". Test the vault again to see why."
	default:
		res.Message = v.Connection.AdviceForAdmin(&azure.KeyVaultError{Problem: res.Problem})
	}
	return &res
}

// Binding is a Rotation binding that writes to a vault's URI.
type Binding = dbq.ListBindingsAtVaultURIRow

// Detail is a Registered vault with the Rotation bindings that write to its
// vault URI.
type Detail struct {
	Vault
	// TeamBindings counts the bindings on it per Team, most first.
	TeamBindings []TeamBindings
	// TeamDefaults are the Teams whose default Key Vault it is, by name.
	TeamDefaults []tenancy.TeamDefaultVaultOf
	// BindingsAtURI are up to MaxBindings of those that write to its vault
	// URI, the ones not on it first, then failing and broken ones; Total
	// counts them all.
	BindingsAtURI []Binding
	Total         int64
}

// List returns the Organization's Registered vaults, by name.
func (s *Service) List(ctx context.Context, m tenancy.Membership) ([]Vault, error) {
	if !m.IsAdmin() {
		return nil, tenancy.ErrForbidden
	}
	var out []Vault
	err := s.inSnapshot(ctx, func(q *dbq.Queries) error {
		var err error
		out, err = vaults(ctx, q, m, nil)
		return err
	})
	return out, err
}

// Get returns one of the Organization's Registered vaults, or
// tenancy.ErrNotFound.
func (s *Service) Get(ctx context.Context, m tenancy.Membership, id uuid.UUID) (Detail, error) {
	if !m.IsAdmin() {
		return Detail{}, tenancy.ErrForbidden
	}
	var out Detail
	err := s.inSnapshot(ctx, func(q *dbq.Queries) error {
		v, err := vault(ctx, q, m, id)
		if err != nil {
			return err
		}
		out = Detail{Vault: v}
		if out.TeamBindings, err = teamBindings(ctx, q, m, id); err != nil {
			return err
		}
		if out.TeamDefaults, err = tenancy.TeamDefaultsOfVault(ctx, q, m.OrgID, id); err != nil {
			return err
		}
		out.BindingsAtURI, err = q.ListBindingsAtVaultURI(ctx, dbq.ListBindingsAtVaultURIParams{
			OrganizationID: m.OrgID, VaultUri: v.VaultUri, PageSize: MaxBindings,
		})
		if err != nil {
			return fmt.Errorf("list the Rotation bindings at the vault URI: %w", err)
		}
		if len(out.BindingsAtURI) > 0 {
			out.Total = out.BindingsAtURI[0].Total
		}
		return nil
	})
	return out, err
}

// SharedVault is a Registered vault as a Team it's shared with sees it. It
// never says which connection reaches it, or who else it's shared with.
type SharedVault struct {
	ID       uuid.UUID
	Name     string
	VaultURI string
	// AllTeams means it's shared with every Team.
	AllTeams bool
}

// TeamVaults are what a Team's Rotation bindings may be created on, or moved
// to.
type TeamVaults struct {
	// Shared are the Registered vaults shared with the Team, by name.
	Shared []SharedVault
	// UnregisteredAllowed is whether an unregistered vault may be used too.
	// What reaches those, only Organization admins may see.
	UnregisteredAllowed bool
	// Default is the Team's default Key Vault, where a new binding starts,
	// or nil; DefaultLocked, whether every new or moved binding must use it.
	Default       *tenancy.TeamVault
	DefaultLocked bool
}

// SharedWith returns the Registered vaults shared with one of the
// Organization's Teams, and whether it may use unregistered ones. Its Team
// members and Organization admins may list them: anyone else gets
// tenancy.ErrTeamMemberRequired, or tenancy.ErrTeamNotFound if the
// Organization has no such Team.
func (s *Service) SharedWith(ctx context.Context, m tenancy.Membership, teamID uuid.UUID) (TeamVaults, error) {
	var out TeamVaults
	err := s.inSnapshot(ctx, func(q *dbq.Queries) error {
		team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: teamID})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrTeamNotFound
		}
		if err != nil {
			return fmt.Errorf("read the Team: %w", err)
		}
		if team.MyRole == nil && !m.IsAdmin() {
			return tenancy.ErrTeamMemberRequired
		}
		rows, err := q.ListVaultsForTeam(ctx, dbq.ListVaultsForTeamParams{OrganizationID: m.OrgID, TeamID: teamID})
		if err != nil {
			return fmt.Errorf("list the Registered vaults shared with the Team: %w", err)
		}
		out.Shared = make([]SharedVault, len(rows))
		for i, r := range rows {
			out.Shared[i] = SharedVault{ID: r.ID, Name: r.Name, VaultURI: r.VaultUri, AllTeams: r.SharedWithAllTeams}
		}
		if out.Default, out.DefaultLocked, err = tenancy.LoadTeamVault(ctx, q, m.OrgID, teamID); err != nil {
			return err
		}
		set, err := ReadSettings(ctx, q, m)
		out.UnregisteredAllowed = set.UnregisteredAllowed
		return err
	})
	return out, err
}

// vault is one of the Organization's Registered vaults, or
// tenancy.ErrNotFound.
func vault(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id uuid.UUID) (Vault, error) {
	list, err := vaults(ctx, q, m, &id)
	if err != nil {
		return Vault{}, err
	}
	if len(list) == 0 {
		return Vault{}, tenancy.ErrNotFound
	}
	return list[0], nil
}

// vaults are the Organization's Registered vaults, or only the one with
// this ID, by name.
func vaults(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id *uuid.UUID) ([]Vault, error) {
	rows, err := q.ListRegisteredVaults(ctx, dbq.ListRegisteredVaultsParams{OrganizationID: m.OrgID, ID: id})
	if err != nil {
		return nil, fmt.Errorf("list Registered vaults: %w", err)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.RegisteredVault.ID
	}
	shares, err := q.ListRegisteredVaultTeams(ctx, dbq.ListRegisteredVaultTeamsParams{OrganizationID: m.OrgID, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("list the Teams of Registered vaults: %w", err)
	}
	teams := map[uuid.UUID][]Team{}
	for _, t := range shares {
		teams[t.RegisteredVaultID] = append(teams[t.RegisteredVaultID], Team{ID: t.ID, Name: t.Name})
	}
	out := make([]Vault, len(rows))
	for i, r := range rows {
		out[i] = Vault{
			RegisteredVault: r.RegisteredVault,
			Connection: vaultcreds.Connection{
				TenantID: r.ConnectionTenantID, DisplayName: r.ConnectionName, ClientID: r.ClientID,
			},
			Bindings: r.Bindings, Failing: r.Failing, Unregistered: r.Unregistered, LastWrittenAt: r.LastWrittenAt,
		}
		if ref := refOf(r.RegisteredVault); ref != nil {
			// The database keeps exactly one.
			out[i].Connection.Ref = *ref
		}
		// Shared with all Teams, it only remembers those last selected.
		if !r.RegisteredVault.SharedWithAllTeams {
			out[i].Teams = teams[r.RegisteredVault.ID]
		}
	}
	return out, nil
}

// refOf is the connection that reaches v.
func refOf(v dbq.RegisteredVault) *vaultcreds.Ref {
	return vaultcreds.RefOf(v.EntraTenantID, v.KeyVaultConnectionID)
}

func teamBindings(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id uuid.UUID) ([]TeamBindings, error) {
	rows, err := q.CountRegisteredVaultBindingsByTeam(ctx, dbq.CountRegisteredVaultBindingsByTeamParams{OrganizationID: m.OrgID, ID: id})
	if err != nil {
		return nil, fmt.Errorf("count the Registered vault's Rotation bindings: %w", err)
	}
	out := make([]TeamBindings, len(rows))
	for i, r := range rows {
		out[i] = TeamBindings{TeamID: r.ID, TeamName: r.Name, Bindings: r.Bindings}
	}
	return out, nil
}

// Sharing is who may use a vault: all Teams, or only those in Teams.
type Sharing struct {
	AllTeams bool
	Teams    []uuid.UUID
}

func (sh Sharing) validate() error {
	if sh.AllTeams && len(sh.Teams) > 0 {
		return ErrInvalidSharing
	}
	return nil
}

// Registration is what an Organization admin enters to register a vault.
type Registration struct {
	Name     string
	VaultURI string
	// Connection is what Lookout reaches the vault with: one of the
	// Organization's.
	Connection vaultcreds.Ref
	Sharing    Sharing
}

// Update changes a Registered vault. Nil fields stay as they are. Its vault
// URI never changes.
type Update struct {
	// Version is the vault's as the change was made from. If it has another,
	// nothing changes (ErrChanged).
	Version    int
	Name       *string
	Connection *vaultcreds.Ref
	Sharing    *Sharing
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxNameLength {
		return "", ErrInvalidName
	}
	return name, nil
}

// Register registers a vault to the Organization, once a check of it with
// the connection passes (*CheckError otherwise). Only Organization admins
// can. No Rotation binding is on it until someone moves one there.
func (s *Service) Register(ctx context.Context, m tenancy.Membership, r Registration) (Vault, error) {
	if !m.IsAdmin() {
		return Vault{}, tenancy.ErrForbidden
	}
	name, err := cleanName(r.Name)
	if err != nil {
		return Vault{}, err
	}
	uri, err := azure.ParseVaultURI(r.VaultURI, s.suffixes)
	if err != nil {
		return Vault{}, err
	}
	if err := r.Sharing.validate(); err != nil {
		return Vault{}, err
	}
	// What the database refuses anyway, before the check, which costs more.
	taken, err := s.q.RegisteredVaultTaken(ctx, dbq.RegisteredVaultTakenParams{OrganizationID: m.OrgID, VaultUri: uri.String(), Name: name})
	switch {
	case err != nil:
		return Vault{}, fmt.Errorf("check whether the vault is registered: %w", err)
	case taken.UriTaken:
		return Vault{}, ErrRegistered
	case taken.NameTaken:
		return Vault{}, ErrNameTaken
	}
	checked, err := s.checkWith(ctx, m, r.Connection, uri)
	if err != nil {
		return Vault{}, err
	}

	var out Vault
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		if err := stillConnection(ctx, q, m, checked); err != nil {
			return err
		}
		entraTenant, keyVaultConnection := checked.Columns()
		row, err := q.InsertRegisteredVault(ctx, dbq.InsertRegisteredVaultParams{
			OrganizationID: m.OrgID, Name: name, VaultUri: uri.String(), EntraTenantID: entraTenant, KeyVaultConnectionID: keyVaultConnection,
			SharedWithAllTeams: r.Sharing.AllTeams, CreatedBy: &m.AccountID, TestedClientID: checked.ClientID,
		})
		switch {
		case isUniqueViolation(err, "registered_vaults_vault_uri_key"):
			return ErrRegistered
		case isUniqueViolation(err, "registered_vaults_name_key"):
			return ErrNameTaken
		case err != nil:
			return fmt.Errorf("register the vault: %w", err)
		}
		details := map[string]any{
			"connection": checked.DisplayName, "connectionKind": string(checked.Kind), "clientId": checked.ClientID.String(),
		}
		// An Entra connection is the entry's Entra tenant already.
		if keyVaultConnection != nil {
			details["keyVaultConnectionId"] = keyVaultConnection.String()
		}
		if err := record(ctx, q, m, audit.KeyVaultRegistered, row, audit.ForEntraTenant(checked.TenantID), details); err != nil {
			return err
		}
		shares, err := diffShares(ctx, q, m, row.ID, r.Sharing)
		if err != nil {
			return err
		}
		if err := share(ctx, q, m, row, false, shares); err != nil {
			return err
		}
		// A Team default that's this vault's URI becomes it, or, where it
		// isn't shared with the Team, goes.
		if err := tenancy.KeepTeamDefaultVaults(ctx, q, m, nil); err != nil {
			return err
		}
		out, err = vault(ctx, q, m, row.ID)
		return err
	})
	if err != nil {
		return Vault{}, err
	}
	s.log.InfoContext(ctx, "registered a vault", "organization_id", m.OrgID, "registered_vault_id", out.ID, "vault", out.VaultUri)
	return out, nil
}

// Update changes a Registered vault's name, sharing or connection. Only
// Organization admins can. A new connection must first pass a check of the
// vault. It clears nothing on the vault's Rotation bindings: each shows as
// not yet verified until it next writes (bindings.Binding.VaultVerified).
//
// It fails with ErrChanged unless u.Version is the version the vault is at,
// so a change from a stale copy can't undo another Organization admin's. It's
// compared before the check, which costs more, and again under the lock.
func (s *Service) Update(ctx context.Context, m tenancy.Membership, id uuid.UUID, u Update) (Vault, error) {
	if !m.IsAdmin() {
		return Vault{}, tenancy.ErrForbidden
	}
	var name string
	if u.Name != nil {
		var err error
		if name, err = cleanName(*u.Name); err != nil {
			return Vault{}, err
		}
	}
	if u.Sharing != nil {
		if err := u.Sharing.validate(); err != nil {
			return Vault{}, err
		}
	}
	read, err := s.q.GetRegisteredVault(ctx, dbq.GetRegisteredVaultParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Vault{}, tenancy.ErrNotFound
	}
	if err != nil {
		return Vault{}, fmt.Errorf("read the Registered vault: %w", err)
	}
	if int(read.Version) != u.Version {
		return Vault{}, ErrChanged
	}
	var checked *vaultcreds.Connection
	if u.Connection != nil && !vaultcreds.SameRef(u.Connection, refOf(read)) {
		uri, err := s.allowed(read.VaultUri)
		if err != nil {
			return Vault{}, err
		}
		c, err := s.checkWith(ctx, m, *u.Connection, uri)
		if err != nil {
			return Vault{}, err
		}
		checked = &c
	}

	var out Vault
	err = s.inPgxTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		// Its connection, as it was.
		old, err := vault(ctx, q, m, id)
		if err != nil {
			return err
		}
		before, err := q.GetRegisteredVaultForUpdate(ctx, dbq.GetRegisteredVaultForUpdateParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the Registered vault: %w", err)
		}
		if int(before.Version) != u.Version {
			return ErrChanged
		}
		after := before
		if u.Name != nil {
			after.Name = name
		}
		if checked != nil {
			if err := stillConnection(ctx, q, m, *checked); err != nil {
				return err
			}
			after.EntraTenantID, after.KeyVaultConnectionID = checked.Columns()
		}
		var shares sharesChange
		if u.Sharing != nil {
			after.SharedWithAllTeams = u.Sharing.AllTeams
			if shares, err = diffShares(ctx, q, m, id, *u.Sharing); err != nil {
				return err
			}
		}
		if after != before || !shares.empty() {
			params := dbq.UpdateRegisteredVaultParams{
				OrganizationID: m.OrgID, ID: id, Name: after.Name, SharedWithAllTeams: after.SharedWithAllTeams,
				EntraTenantID: after.EntraTenantID, KeyVaultConnectionID: after.KeyVaultConnectionID, ConnectionChanged: checked != nil,
			}
			if checked != nil {
				params.TestedClientID = &checked.ClientID
			}
			err := q.UpdateRegisteredVault(ctx, params)
			if isUniqueViolation(err, "registered_vaults_name_key") {
				return ErrNameTaken
			}
			if err != nil {
				return fmt.Errorf("update the Registered vault: %w", err)
			}
		}
		if after.Name != before.Name {
			if err := record(ctx, q, m, audit.KeyVaultUpdated, after, audit.Related{}, map[string]any{
				"changes": map[string]any{"name": map[string]any{"from": before.Name, "to": after.Name}},
			}); err != nil {
				return err
			}
		}
		if checked != nil {
			if err := record(ctx, q, m, audit.KeyVaultConnectionChanged, after, audit.ForEntraTenant(checked.TenantID), map[string]any{
				"changes": map[string]any{
					"connection":     map[string]any{"from": old.Connection.DisplayName, "to": checked.DisplayName},
					"connectionKind": map[string]any{"from": string(old.Connection.Kind), "to": string(checked.Kind)},
					"clientId":       map[string]any{"from": old.Connection.ClientID.String(), "to": checked.ClientID.String()},
					// Each connection's ID by its kind, null on the side that
					// isn't that kind.
					"keyVaultConnectionId": connectionIDChange(old.Connection.Ref, checked.Ref, vaultcreds.KindKeyVault),
					"entraTenantId":        connectionIDChange(old.Connection.Ref, checked.Ref, vaultcreds.KindEntra),
				},
			}); err != nil {
				return err
			}
			prev := vaulthealth.OfRow(before.LastTestedAt, before.LastTestedClientID, old.Connection.ClientID, before.LastTestProblem, before.FirstFailureAt, before.FailingSince)
			how := "An Organization admin changed the vault’s connection to " + emailName(*checked) + "."
			if err := s.email(ctx, tx, q, m.OrgID, id, prev, how); err != nil {
				return err
			}
		}
		if err := share(ctx, q, m, after, before.SharedWithAllTeams, shares); err != nil {
			return err
		}
		// A Team it's no longer shared with loses it as its default.
		if err := tenancy.KeepTeamDefaultVaults(ctx, q, m, nil); err != nil {
			return err
		}
		out, err = vault(ctx, q, m, id)
		return err
	})
	if err != nil {
		return Vault{}, err
	}
	return out, nil
}

// sharesChange is which Teams a vault is no longer selected for, and which
// it now is.
type sharesChange struct {
	unshared, shared []Team
}

func (c sharesChange) empty() bool { return len(c.unshared) == 0 && len(c.shared) == 0 }

// diffShares is what sh changes of the Teams the vault is selected for, or
// tenancy.ErrTeamNotFound.
//
// Sharing with all Teams takes it from none, so it keeps the Teams selected
// until then, who share it with nobody meanwhile. Once all Teams ends, those
// not selected again have lost it, and those who are kept it all along.
func diffShares(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id uuid.UUID, sh Sharing) (sharesChange, error) {
	if sh.AllTeams {
		return sharesChange{}, nil
	}
	current, err := q.ListRegisteredVaultTeams(ctx, dbq.ListRegisteredVaultTeamsParams{OrganizationID: m.OrgID, Ids: []uuid.UUID{id}})
	if err != nil {
		return sharesChange{}, fmt.Errorf("list the Registered vault's Teams: %w", err)
	}
	teams, err := q.ListTeamsByID(ctx, dbq.ListTeamsByIDParams{OrganizationID: m.OrgID, Ids: sh.Teams})
	if err != nil {
		return sharesChange{}, fmt.Errorf("read the Teams to share with: %w", err)
	}
	wanted := map[uuid.UUID]bool{}
	for _, t := range sh.Teams {
		wanted[t] = true
	}
	if len(teams) != len(wanted) {
		return sharesChange{}, tenancy.ErrTeamNotFound
	}
	var c sharesChange
	had := map[uuid.UUID]bool{}
	for _, t := range current {
		had[t.ID] = true
		if !wanted[t.ID] {
			c.unshared = append(c.unshared, Team{ID: t.ID, Name: t.Name})
		}
	}
	for _, t := range teams {
		if !had[t.ID] {
			c.shared = append(c.shared, Team{ID: t.ID, Name: t.Name})
		}
	}
	return c, nil
}

// share makes c, and audits it and any change from wasAll: All Teams turned
// on or off as one entry, against no Team, and each Team that's selected, or
// no longer is, against that Team, for its Activity.
func share(ctx context.Context, q *dbq.Queries, m tenancy.Membership, v dbq.RegisteredVault, wasAll bool, c sharesChange) error {
	if wasAll != v.SharedWithAllTeams {
		action := audit.KeyVaultUnshared
		if v.SharedWithAllTeams {
			action = audit.KeyVaultShared
		}
		if err := record(ctx, q, m, action, v, audit.Related{}, map[string]any{"allTeams": true}); err != nil {
			return err
		}
	}
	if len(c.unshared) > 0 {
		if err := q.UnshareRegisteredVault(ctx, dbq.UnshareRegisteredVaultParams{OrganizationID: m.OrgID, RegisteredVaultID: v.ID, TeamIds: teamIDs(c.unshared)}); err != nil {
			return fmt.Errorf("unshare the Registered vault: %w", err)
		}
	}
	if len(c.shared) > 0 {
		if err := q.ShareRegisteredVault(ctx, dbq.ShareRegisteredVaultParams{OrganizationID: m.OrgID, RegisteredVaultID: v.ID, TeamIds: teamIDs(c.shared)}); err != nil {
			return fmt.Errorf("share the Registered vault: %w", err)
		}
	}
	if err := recordTeams(ctx, q, m, audit.KeyVaultUnshared, v, c.unshared); err != nil {
		return err
	}
	return recordTeams(ctx, q, m, audit.KeyVaultShared, v, c.shared)
}

func teamIDs(teams []Team) []uuid.UUID {
	out := make([]uuid.UUID, len(teams))
	for i, t := range teams {
		out[i] = t.ID
	}
	return out
}

// recordTeams audits sharing v with, or unsharing it from, each Team. Teams
// see these entries, so they never name v's connection.
func recordTeams(ctx context.Context, q *dbq.Queries, m tenancy.Membership, action audit.Action, v dbq.RegisteredVault, teams []Team) error {
	for _, t := range teams {
		if err := record(ctx, q, m, action, v, audit.ForTeam(t.ID), map[string]any{"team": t.Name}); err != nil {
			return err
		}
	}
	return nil
}

// connectionIDChange is a change from one connection to another, as an
// audit entry's details record the IDs of those of one kind: each side's
// ID if it's of that kind, and null if it isn't. An Entra connection's ID
// is its Entra tenant's.
func connectionIDChange(from, to vaultcreds.Ref, kind vaultcreds.Kind) map[string]any {
	id := func(r vaultcreds.Ref) any {
		if r.Kind != kind {
			return nil
		}
		return r.ID.String()
	}
	return map[string]any{"from": id(from), "to": id(to)}
}

// record audits a change to v, adding its name and vault URI to details.
func record(ctx context.Context, q *dbq.Queries, m tenancy.Membership, action audit.Action, v dbq.RegisteredVault, related audit.Related, details map[string]any) error {
	details["name"], details["vaultUri"] = v.Name, v.VaultUri
	return audit.Record(ctx, q, audit.Entry{
		Organization: &m.OrgID, Actor: m.Actor(), Action: action,
		TargetType: audit.TargetKeyVault, TargetID: v.ID.String(), Related: related, Details: details,
	})
}

// Remove removes a Registered vault, which changes nothing in Azure.
// confirm must be its name, as the Organization admin typed it to confirm.
// It fails with an *InUseError while a Rotation binding is on it.
func (s *Service) Remove(ctx context.Context, m tenancy.Membership, id uuid.UUID, confirm string) error {
	if !m.IsAdmin() {
		return tenancy.ErrForbidden
	}
	return s.inTx(ctx, func(q *dbq.Queries) error {
		if err := tenancy.LockAsAdmin(ctx, q, m); err != nil {
			return err
		}
		row, err := q.GetRegisteredVaultForUpdate(ctx, dbq.GetRegisteredVaultForUpdateParams{OrganizationID: m.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read the Registered vault: %w", err)
		}
		if strings.TrimSpace(confirm) != row.Name {
			return ErrConfirmationMismatch
		}
		removed, err := vault(ctx, q, m, id)
		if err != nil {
			return err
		}
		teams, err := teamBindings(ctx, q, m, id)
		if err != nil {
			return err
		}
		if len(teams) > 0 {
			return &InUseError{Teams: teams}
		}
		shares, err := q.ListRegisteredVaultTeams(ctx, dbq.ListRegisteredVaultTeamsParams{OrganizationID: m.OrgID, Ids: []uuid.UUID{id}})
		if err != nil {
			return fmt.Errorf("list the Registered vault's Teams: %w", err)
		}
		// A Team whose default it is loses it, first: the foreign key
		// refuses removing it while a Team's default names it.
		if err := tenancy.KeepTeamDefaultVaults(ctx, q, m, &id); err != nil {
			return err
		}
		err = q.DeleteRegisteredVault(ctx, dbq.DeleteRegisteredVaultParams{OrganizationID: m.OrgID, ID: id})
		if isViolation(err, "23503", "rotation_bindings_registered_vault_fkey") {
			// Bindings move under the same lock, so the count above finds
			// them first.
			return &InUseError{}
		}
		if err != nil {
			return fmt.Errorf("remove the Registered vault: %w", err)
		}
		// The Teams selected, or last selected before all Teams, no longer
		// have it, which their Activity says.
		var unshared []Team
		for _, t := range shares {
			unshared = append(unshared, Team{ID: t.ID, Name: t.Name})
		}
		if err := recordTeams(ctx, q, m, audit.KeyVaultUnshared, row, unshared); err != nil {
			return err
		}
		return record(ctx, q, m, audit.KeyVaultRemoved, row, audit.ForEntraTenant(removed.Connection.TenantID), map[string]any{})
	})
}

// TestResult is what a test of a vault found.
type TestResult struct {
	// OK means Lookout reached the vault and may read it.
	OK bool
	// Problem is why not, when OK is false.
	Problem azure.KeyVaultProblem
	// Message says what was found and, if something's wrong, what to do. It
	// may name the connection.
	Message  string
	TestedAt time.Time
}

const passedMessage = "Lookout reached the vault and may read it. Only a rotation proves it may write."

// NotAllowedAdvice says what to do about ErrVaultNotAllowed.
const NotAllowedAdvice = "Lookout no longer allows this vault URI. Ask whoever runs Lookout to check LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES, or register the vault under another URI."

// allowed is a stored vault URI, if Lookout still calls it: every use of a
// stored vault URI parses it again.
func (s *Service) allowed(vaultURI string) (azure.VaultURI, error) {
	uri, err := azure.ParseVaultURI(vaultURI, s.suffixes)
	if err != nil {
		err = fmt.Errorf("%w: %w", ErrVaultNotAllowed, err)
	}
	return uri, err
}

// allowTest reports whether Test may run for the vault now, and records
// that it did. The limit is per API process.
func (s *Service) allowTest(id uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	if last, ok := s.lastTested[id]; ok && now.Sub(last) < TestInterval {
		return &RateLimitedError{RetryAfter: TestInterval - now.Sub(last)}
	}
	for id, at := range s.lastTested {
		if now.Sub(at) >= TestInterval {
			delete(s.lastTested, id)
		}
	}
	s.lastTested[id] = now
	return nil
}

// checkWith checks the vault with one of the Organization's connections, and
// returns the one it checked. It runs outside any transaction: stillConnection checks, under the
// Organization's lock, that the connection is still the one it checked.
func (s *Service) checkWith(ctx context.Context, m tenancy.Membership, ref vaultcreds.Ref, uri azure.VaultURI) (vaultcreds.Connection, error) {
	conn, err := s.check(ctx, vaultcreds.Target{OrganizationID: m.OrgID, Connection: &ref}, uri)
	if errors.Is(err, vaultcreds.ErrNotFound) {
		return conn, ErrConnectionNotFound
	}
	return conn, err
}

// stillConnection fails with ErrConnectionChanged if the connection isn't the
// one that was checked any more: its client ID changed, as an Entra
// connection's may, or it's gone.
// Another client secret for the same client ID is the same identity, with
// the same roles on the vault, so it needn't be checked again.
func stillConnection(ctx context.Context, q *dbq.Queries, m tenancy.Membership, checked vaultcreds.Connection) error {
	now, err := vaultcreds.Read(ctx, q, m.OrgID, checked.Ref)
	if errors.Is(err, vaultcreds.ErrNotFound) {
		return ErrConnectionChanged
	}
	if err != nil {
		return err
	}
	if now.ClientID != checked.ClientID {
		return ErrConnectionChanged
	}
	return nil
}

// check makes a real data-plane call to the vault with t's connection,
// which it returns: it lists the versions of a Key Vault secret, which
// needn't exist, without reading any value. It fails with a *CheckError
// saying what's wrong.
func (s *Service) check(ctx context.Context, t vaultcreds.Target, uri azure.VaultURI) (vaultcreds.Connection, error) {
	res, err := vaultcreds.For(ctx, s.q, s.keys, t)
	conn := res.Connection
	log := s.log.With("organization_id", t.OrganizationID, "vault", uri.String(), "connection_kind", conn.Kind, "connection_id", conn.ID)
	if errors.Is(err, entra.ErrConnectionUnavailable) {
		log.WarnContext(ctx, "couldn't check a vault: can't decrypt the connection's client secret", "key_version", conn.KeyVersion, "error", err)
		return conn, &CheckError{Problem: ProblemClientSecretUnreadable, Advice: conn.UnreadableAdvice(s.keys, err), err: err}
	}
	if err != nil {
		return conn, err
	}
	_, err = azure.CheckWithin(ctx, s.keyVault.Tenant(res.Credentials), s.CheckTimeout, uri, checkedSecret)
	var kv *azure.KeyVaultError
	if !errors.As(err, &kv) {
		return conn, err
	}
	log.InfoContext(ctx, "a check of a vault failed", "problem", kv.Problem, "error", err)
	return conn, &CheckError{Problem: kv.Problem, Connection: kv.Connection, Advice: conn.AdviceForAdmin(kv), err: err}
}

// inSnapshot runs fn in a read-only transaction that reads one snapshot, so
// that what it reads agrees.
func (s *Service) inSnapshot(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return fn(s.q.WithTx(tx))
	})
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return s.inPgxTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error { return fn(q) })
}

func (s *Service) inPgxTx(ctx context.Context, fn func(tx pgx.Tx, q *dbq.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(tx, s.q.WithTx(tx)); err != nil {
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

func isViolation(err error, code, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code && pgErr.ConstraintName == constraint
}
