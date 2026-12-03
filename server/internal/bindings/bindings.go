// Package bindings manages Rotation bindings (ADR-0002, ADR-0006): which
// Key Vault secret each claimed app registration's client secret is
// rotated into, when, and who hears about it, and the rotations
// themselves.
//
//   - Service is what the API uses: create and edit bindings, and force a
//     rotation. A new binding starts from its Team's defaults (package
//     tenancy); a Team that Locks its default Key Vault holds new and
//     moved bindings to it. Team owners of the claiming Team and
//     Organization admins can; each change locks the Organization
//     (tenancy.LockTeam) and checks the Account's role and the app
//     registration's state again inside its transaction.
//   - Rotator is what the worker uses: one rotation of one binding, run by
//     the RotateArgs job, which is unique per binding, and scheduled by
//     the ScheduleRotationsArgs job when a current client secret comes
//     within its rotation threshold; the cleanup of a binding's superseded
//     client secrets (cleanup.go), run by the CleanupArgs job and
//     scheduled by ScheduleCleanupsArgs; and, after each sync of an Entra
//     tenant, reconciling its bindings' states with the mirror (state.go).
//
// A client secret's value exists only in the Rotator's memory, between
// Graph's addPassword and the Key Vault write. It never reaches Postgres,
// a job's arguments, a log, an error or an HTTP response.
//
// # Binding states
//
// A binding's state is derived from three independent conditions, each
// with its own timestamp; the first that's set wins:
//
//	paused   the app registration is deleted in Entra (paused_at)
//	broken   its current client secret has gone from Entra (broken_at)
//	failing  its rotations keep failing (failing_since)
//	active   none of these
//
// The transitions:
//
//	active  → failing  MaxFailures rotations fail in a row, or one does with
//	                   the current client secret within FailingWithin of
//	                   expiry, or one is refused because something else
//	                   wrote the Key Vault secret's latest version
//	                   (checkVaultSecret)
//	failing → active   a rotation succeeds
//	any     → broken   a sync, or a cleanup run's re-read (Reread), no
//	                   longer finds the current client secret in Entra
//	                   (Reconcile), unless paused
//	broken  → active   a Team owner repairs it: by rotating now, once the
//	                   rotation succeeds, or by adopting another client secret
//	                   as current (Repair)
//	any     → paused   a sync finds the app registration deleted in Entra
//	paused  → (before) a sync finds it restored; after 30 days deleted, it's
//	                   dropped, with its bindings
//
// A binding created with a new client secret (NewBinding.StartFresh) has
// no current client secret until its first rotation writes one: it's
// active, or failing if that rotation keeps failing, and AwaitingFirst. It
// can't become broken, as it has no client secret to go missing, and
// nothing works from it until a rotation succeeds; Lookout never deletes it
// for that.
//
// What each state allows:
//
//	          scheduled rotation  forced rotation  scheduled cleanup  forced cleanup
//	active    yes                 yes              yes                yes
//	failing   retried hourly      yes              yes                yes
//	broken    no                  yes (repairs)    no                 yes
//	paused    no                  no               no                 no
//
// A rotation and a cleanup of the same binding never run at once: each
// holds the binding's lease (rotation_lease) while it calls Entra.
package bindings

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/exemptions"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notes"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaultcreds"
)

// Errors. tenancy.ErrNotFound and tenancy.ErrForbidden mean what they mean
// there; rotationpolicy.Violations are broken rules.
var (
	// ErrNotClaimed means no Team claims the app registration, or not the
	// one it did when the request started.
	ErrNotClaimed = errors.New("the app registration isn't claimed")
	// ErrConnectionApp means it's the app registration of an Entra connection,
	// the Mail connection or a Key Vault connection, whose client secret
	// Lookout keeps itself.
	ErrConnectionApp = errors.New("connection app registrations can't be bound to a Key Vault")
	// ErrDeletedInEntra means the app registration is gone from Entra.
	ErrDeletedInEntra = entra.ErrDeletedInEntra
	// ErrBindingNotFound means the app registration has no such binding.
	ErrBindingNotFound = errors.New("no such Rotation binding")
	// ErrClientSecretNotFound means the app registration has no such
	// client secret in Lookout's mirror.
	ErrClientSecretNotFound = errors.New("client secret not found")
	// ErrAlreadyManaged means another binding already manages the client
	// secret.
	ErrAlreadyManaged = errors.New("the client secret already belongs to a Rotation binding")
	// ErrVaultSecretTaken means another binding in the Organization already
	// writes that Key Vault secret.
	ErrVaultSecretTaken = errors.New("another Rotation binding already writes that Key Vault secret")
	// ErrInvalidNote means the Note is too long or isn't valid text.
	ErrInvalidNote = errors.New("invalid Note")
	// ErrInvalidStart means what a new binding starts with doesn't add up:
	// a new client secret with a client secret to start from, or to adopt,
	// or an existing one with none chosen.
	ErrInvalidStart = errors.New("invalid start")
)

// PrecheckError means the Key Vault pre-check failed: Lookout can't reach
// the vault, its firewall refuses Lookout, the connection lacks the
// permissions it needs there, or the connection itself fails. Advice says
// which, and what to do.
type PrecheckError struct {
	KeyVault *azure.KeyVaultError
	// advice is what Advice says.
	advice string
}

// Advice says what's wrong and what to do about it, for people. It never
// names a connection a Team may not see.
func (e *PrecheckError) Advice() string { return e.advice }

func (e *PrecheckError) Error() string { return "Key Vault pre-check failed: " + e.KeyVault.Error() }

func (e *PrecheckError) Unwrap() error { return e.KeyVault }

// ConnectionUnreadableError means Lookout can't open the client secret of the
// connection it reaches the vault with, so it called no vault.
type ConnectionUnreadableError struct {
	// connection says which, for people. It never names it.
	connection string
	// source is where the master key comes from.
	source string
	err    error
}

// Advice says what's wrong and what to do about it, for people. It never
// names the connection, as Teams see it.
func (e *ConnectionUnreadableError) Advice() string {
	return fmt.Sprintf("Lookout couldn't check the vault before saving: it can't open, with its master key, the client secret of %s. "+
		"Ask an Organization admin to enter it again, or whoever runs Lookout to check that %s lists every key version in use.", e.connection, e.source)
}

func (e *ConnectionUnreadableError) Error() string {
	return "Key Vault pre-check: " + e.err.Error()
}

func (e *ConnectionUnreadableError) Unwrap() error { return e.err }

// Service manages Rotation bindings for the API.
type Service struct {
	pool     *pgxpool.Pool
	q        *dbq.Queries
	keys     *secretbox.Keyring
	keyVault azure.KeyVault
	jobs     *river.Client[pgx.Tx]
	recorder *notify.Recorder
	suffixes []string
	log      *slog.Logger
	// PropagationWait is LOOKOUT_ROTATION_PROPAGATION_WAIT, as the worker's
	// rotations have it, which app registrations say. A rotation's lease is
	// judged by its own length, never by this.
	PropagationWait time.Duration
	// CheckTimeout bounds the Key Vault pre-check, which a person waits on:
	// by default azure.RequestTimeout. Tests shorten it.
	CheckTimeout time.Duration
	// Graph is how Clean up expired reads and deletes in Entra, while the
	// person waits (CleanUpExpired); PublicBaseURL, LOOKOUT_PUBLIC_BASE_URL,
	// links the digest's line to the app registration.
	Graph         azure.Graph
	PublicBaseURL string
	// ExpiredTimeout bounds Clean up expired's calls to Entra: by default
	// ExpiredCleanupTimeout. Tests shorten it.
	ExpiredTimeout time.Duration
}

// New returns a Service. keys opens Entra connections' client secrets for
// the Key Vault pre-check; jobs, which may be insert-only, queues
// rotations; extraSuffixes are the Key Vault DNS suffixes allowed besides
// vault.azure.net.
func New(pool *pgxpool.Pool, keys *secretbox.Keyring, keyVault azure.KeyVault, jobs *river.Client[pgx.Tx], extraSuffixes []string, log *slog.Logger) *Service {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{
		pool: pool, q: dbq.New(pool), keys: keys, keyVault: keyVault, jobs: jobs, recorder: notify.NewRecorder(jobs),
		suffixes: extraSuffixes, log: log, CheckTimeout: azure.RequestTimeout, ExpiredTimeout: ExpiredCleanupTimeout,
	}
}

// ManagedClientSecret is a client secret a binding manages, by key ID,
// with what Lookout's mirror knows of it, if the mirror has it.
type ManagedClientSecret struct {
	KeyID          uuid.UUID
	ClientSecretID *uuid.UUID
	DisplayName    *string
	Hint           *string
	EndAt          *time.Time
	AddedAt        time.Time
	SupersededAt   *time.Time
	// CleanupRequestedAt is when someone forced its cleanup, if it's
	// still queued.
	CleanupRequestedAt *time.Time
	// CleanupError is why its last cleanup failed, if it did.
	CleanupError *string
	// Written is whether a recorded rotation wrote its value to the
	// binding's Key Vault secret. One adopted, as the binding was created or
	// a Broken one repaired, wasn't.
	Written bool
	// Interrupted is whether an interrupted rotation left it: it was never
	// current, and Lookout has found no sign its value reached a Key Vault
	// secret; a later sighting clears it. Only a superseded one can be.
	Interrupted bool
}

// Binding is a Rotation binding as people see it.
type Binding struct {
	dbq.RotationBinding
	// Current is its current client secret.
	Current *ManagedClientSecret
	// Superseded are the client secrets it replaced, newest first.
	Superseded []ManagedClientSecret
	// Effective are the values it rotates with, resolved against its
	// Team's defaults and the Organization defaults as they are now, or nil
	// if they no longer resolve, in which case Invalid says why.
	Effective *rotationpolicy.Effective
	Invalid   rotationpolicy.Violations
	// Values are its four values, and where each comes from: the
	// Organization, its Team or itself. They're there even when Effective
	// is nil.
	Values rotationpolicy.Values
	// BlockedRecipients are its extra addresses outside the Organization's
	// Allowed domains, which get nothing until a domain is allowed or they
	// are removed.
	BlockedRecipients []string
	// RegisteredVault is the Registered vault it's on, or nil for an
	// unregistered vault, or if the Account may not see it.
	RegisteredVault *RegisteredVault
	// SeesVault is whether the Account may see which Registered vault it's
	// on, and that it's on one: a member of the Team that claims its app
	// registration, or an Organization admin. For anyone else, LastError
	// says only that there is one, whatever the vault, as it may name it.
	SeesVault bool
	// VaultConnectionChangedAt is when its Registered vault's connection
	// last changed, if it's on one and it has. What changed, only
	// Organization admins may see.
	VaultConnectionChangedAt *time.Time
	// Rotation is the rotation of it that's in progress, or nil.
	Rotation *RotationInProgress
	// Interrupted is how many client secrets an interrupted rotation of it
	// left pending, never recorded, that are in Entra as far as Lookout
	// knows (CountInterruptedClientSecrets), while none is in progress.
	Interrupted int
	// Pending is how many client secrets rotations of it left pending, never
	// recorded: every one, whether or not it's still in Entra, and whatever
	// holds the lease. Any may have been written to a Key Vault secret.
	Pending int
}

// RotationInProgress is a rotation of a binding that's in progress. It says
// only when things happened, never anything of the client secret's value.
type RotationInProgress struct {
	StartedAt time.Time
	// CreatedAt is when Lookout recorded the client secret it created, or nil
	// before that.
	CreatedAt *time.Time
	// WritesAt is when it writes the value to Key Vault, while it waits for
	// that, and nil before, after, or if it doesn't wait.
	WritesAt *time.Time
	// WriteNow is the request to write it without waiting, if someone made
	// one. Once it's writing, it's the one it went by: a request made since
	// is for the rotation after it.
	WriteNow *WriteNowRequest
}

// WriteNowRequest is someone asking for a rotation to write to Key Vault
// without waiting.
type WriteNowRequest struct {
	At time.Time
	// By is who asked, or nil if their Account is gone.
	By *AccountName
}

// AccountName is an Account as a binding names it.
type AccountName struct {
	ID   uuid.UUID
	Name string
}

// RegisteredVault is a Registered vault as a Rotation binding on it names
// it, which says nothing of its connection: Teams see it.
type RegisteredVault struct {
	ID   uuid.UUID
	Name string
}

// WithheldError is a binding's last error, for someone who may not see
// which vault it's on. It's the same whatever the error and the vault are,
// so it tells nothing of either.
//
// The page says which it is before it: "Last rotation failed: …".
const WithheldError = "Its Team members and Organization admins can see why."

// VaultVerified reports whether a rotation has written to its vault and
// Key Vault secret name, with the connection its vault is reached with now:
// only a write proves Lookout may write. VaultVerifiedAt alone doesn't say
// so, as changing a Registered vault's connection keeps it, for what it
// arms (checkVaultSecret).
func (b Binding) VaultVerified() bool {
	return b.VaultVerifiedAt != nil && (b.VaultConnectionChangedAt == nil || b.VaultVerifiedAt.After(*b.VaultConnectionChangedAt))
}

// AwaitingFirst reports whether it has had no client secret yet: it was
// created with a new one (NewBinding.StartFresh), and no rotation has
// written one to its Key Vault secret. Only a repair of a Broken binding
// otherwise leaves one with no current client secret, and only inside the
// transaction that adopts or records another.
func (b Binding) AwaitingFirst() bool {
	return b.Current == nil && b.BrokenAt == nil
}

// Overrides are the binding's own values; nil takes its Team's default,
// or the Organization's.
func (b Binding) Overrides() rotationpolicy.Overrides {
	return overridesOf(b.LifetimeDays, b.RotationThresholdDays, b.HeadsUpOffsetDays, b.DeletionWarningOffsetDays)
}

// AppBindings are an app registration's bindings.
type AppBindings struct {
	Bindings []Binding
	// CanManage is whether the Account may create and edit them.
	CanManage bool
}

// ForAppWith returns one of the Organization's app registrations' Rotation
// bindings. Any member may read them. It
// reads them in one snapshot with what with reads through db, which it
// runs first: the app registration's client secrets, say, so that a
// rotation that commits meanwhile is in both or in neither (#273). There's
// no way to read the bindings outside such a snapshot, so that nothing
// reads them apart from the client secrets again. An error from with is
// returned as it is.
func (s *Service) ForAppWith(ctx context.Context, m tenancy.Membership, appRegistrationID uuid.UUID, with func(db dbq.DBTX) error) (AppBindings, error) {
	var out AppBindings
	err := s.inSnapshotTx(ctx, func(tx pgx.Tx) error {
		if err := with(tx); err != nil {
			return err
		}
		var err error
		out, err = s.forApp(ctx, s.q.WithTx(tx), m, appRegistrationID)
		return err
	})
	return out, err
}

// Counts are how many Rotation bindings an app registration has.
type Counts struct {
	Total int
	// NeedingAttention is how many are in a state that needs attention
	// (entra.AttentionBindingStates).
	NeedingAttention int
	// Rotating is how many have a rotation in progress.
	Rotating int
}

// CountsOf counts bindings.
func CountsOf(bindings []Binding) Counts {
	out := Counts{Total: len(bindings)}
	for _, b := range bindings {
		if slices.Contains(entra.AttentionBindingStates(), b.State) {
			out.NeedingAttention++
		}
		if b.Rotation != nil {
			out.Rotating++
		}
	}
	return out
}

// CountsWith counts the Rotation bindings of the Organization's app
// registrations that with returns, by app registration, as CountsOf counts
// what ForAppWith returns of each. One with none, or another
// Organization's, is left out. Any member may read them, as they may the
// bindings. It counts them in one snapshot with what with reads through
// db, which it runs first: a master list page's client secrets, say, so
// that a rotation that commits meanwhile is in both or in neither (#273).
// An error from with is returned as it is.
func (s *Service) CountsWith(ctx context.Context, m tenancy.Membership, with func(db dbq.DBTX) ([]uuid.UUID, error)) (map[uuid.UUID]Counts, error) {
	var out map[uuid.UUID]Counts
	err := s.inSnapshotTx(ctx, func(tx pgx.Tx) error {
		ids, err := with(tx)
		if err != nil {
			return err
		}
		out, err = s.counts(ctx, s.q.WithTx(tx), m, ids)
		return err
	})
	return out, err
}

func (s *Service) counts(ctx context.Context, q *dbq.Queries, m tenancy.Membership, appRegistrationIDs []uuid.UUID) (map[uuid.UUID]Counts, error) {
	rows, err := q.CountBindingsOf(ctx, dbq.CountBindingsOfParams{
		OrganizationID: m.OrgID, AppRegistrationIds: appRegistrationIDs,
		AttentionStates: entra.AttentionBindingStates(),
	})
	if err != nil {
		return nil, fmt.Errorf("count the Rotation bindings of app registrations: %w", err)
	}
	out := make(map[uuid.UUID]Counts, len(rows))
	for _, r := range rows {
		out[r.AppRegistrationID] = Counts{Total: int(r.Total), NeedingAttention: int(r.NeedingAttention), Rotating: int(r.Rotating)}
	}
	return out, nil
}

// inSnapshot runs fn in a read-only transaction that reads one snapshot,
// so that what it reads agrees: a binding's overrides and the Organization
// defaults they resolve against are read as they were at one moment, and
// a Lock that clears the overrides meanwhile never shows half done.
func (s *Service) inSnapshot(ctx context.Context, fn func(q *dbq.Queries) error) error {
	return s.inSnapshotTx(ctx, func(tx pgx.Tx) error {
		return fn(s.q.WithTx(tx))
	})
}

// inSnapshotTx is inSnapshot, with the transaction itself, which other
// packages read through too.
func (s *Service) inSnapshotTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

func (s *Service) forApp(ctx context.Context, q *dbq.Queries, m tenancy.Membership, appRegistrationID uuid.UUID) (AppBindings, error) {
	app, err := appRegistration(ctx, q, m, appRegistrationID)
	if err != nil {
		return AppBindings{}, err
	}
	out := AppBindings{Bindings: []Binding{}}
	if app.TeamID != nil {
		if m.IsAdmin() {
			out.CanManage = true
		} else {
			team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: *app.TeamID})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return AppBindings{}, fmt.Errorf("read the claiming Team: %w", err)
			}
			out.CanManage = err == nil && canManage(m, team.MyRole)
		}
	}
	rows, err := q.ListBindingsOf(ctx, dbq.ListBindingsOfParams{OrganizationID: m.OrgID, AppRegistrationID: appRegistrationID})
	if err != nil {
		return AppBindings{}, fmt.Errorf("list Rotation bindings: %w", err)
	}
	if out.Bindings, err = s.withClientSecrets(ctx, q, m, app, rows); err != nil {
		return AppBindings{}, err
	}
	return out, nil
}

// withClientSecrets adds each binding's client secrets and effective
// values.
func (s *Service) withClientSecrets(ctx context.Context, q *dbq.Queries, m tenancy.Membership, app dbq.AppRegistrationView, rows []dbq.RotationBinding) ([]Binding, error) {
	out := make([]Binding, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	secrets, err := q.ListBindingClientSecretsOf(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the client secrets of Rotation bindings: %w", err)
	}
	d, err := tenancy.LoadDefaults(ctx, q, m.OrgID)
	if err != nil {
		return nil, err
	}
	team, err := tenancy.LoadTeamDefaults(ctx, q, m.OrgID, app.TeamID)
	if err != nil {
		return nil, err
	}
	pol, err := q.GetEntraTenantPolicy(ctx, dbq.GetEntraTenantPolicyParams{OrganizationID: m.OrgID, TenantID: app.EntraTenantID})
	if err != nil {
		return nil, fmt.Errorf("read the Entra tenant's policy: %w", err)
	}
	policy := tenantPolicy(pol.DisplayName, pol.PasswordLifetimeStatus, pol.PasswordLifetimeDays)
	allowed, err := notify.ReadAllowedDomains(ctx, q, m.OrgID)
	if err != nil {
		return nil, err
	}
	vaults, err := registeredVaultsOf(ctx, q, m, rows)
	if err != nil {
		return nil, err
	}
	seesVault, err := seesVaults(ctx, q, m, app)
	if err != nil {
		return nil, err
	}
	rotations, err := s.rotationsInProgress(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	interrupted, err := q.CountInterruptedClientSecrets(ctx, dbq.CountInterruptedClientSecretsParams{
		BindingIds: ids, GraceSecs: int32(BrokenGrace / time.Second),
	})
	if err != nil {
		return nil, fmt.Errorf("count the client secrets interrupted rotations left: %w", err)
	}
	for i, r := range rows {
		b := Binding{RotationBinding: r, Rotation: rotations[r.ID], SeesVault: seesVault, Superseded: []ManagedClientSecret{}, BlockedRecipients: []string{}}
		if r.RegisteredVaultID != nil {
			// The foreign key keeps it there.
			v := vaults[*r.RegisteredVaultID]
			b.VaultConnectionChangedAt = v.ConnectionChangedAt
			if seesVault {
				b.RegisteredVault = &RegisteredVault{ID: *r.RegisteredVaultID, Name: v.Name}
			}
		}
		if !seesVault {
			b.RegisteredVaultID = nil
			if b.LastError != nil {
				withheld := WithheldError
				b.LastError = &withheld
			}
		}
		if b.ExtraRecipients == nil {
			b.ExtraRecipients = []string{}
		}
		for _, a := range b.ExtraRecipients {
			if !allowed.Allows(a) {
				b.BlockedRecipients = append(b.BlockedRecipients, a)
			}
		}
		for _, c := range interrupted {
			if c.BindingID == r.ID {
				b.Interrupted, b.Pending = int(c.Interrupted), int(c.Pending)
			}
		}
		for _, cs := range secrets {
			if cs.BindingID != r.ID {
				continue
			}
			mcs := managedClientSecret(cs)
			if cs.Role == roleCurrent {
				b.Current = &mcs
			} else {
				b.Superseded = append(b.Superseded, mcs)
			}
		}
		own := overridesOf(r.LifetimeDays, r.RotationThresholdDays, r.HeadsUpOffsetDays, r.DeletionWarningOffsetDays)
		b.Values = rotationpolicy.Layer(d.Defaults, team, own)
		b.Effective, b.Invalid, err = resolveEffective(d.Defaults, team, own, policy)
		if err != nil {
			return nil, err
		}
		out[i] = b
	}
	return out, nil
}

// Schedule is when a Rotation binding next rotates, and how its rotations
// go, as a list of bindings across app registrations says it.
type Schedule struct {
	FailingSince        *time.Time
	ConsecutiveFailures int
	// RotationQueued is whether a rotation was asked for and hasn't
	// succeeded yet.
	RotationQueued bool
	// Rotation is the rotation of it that's in progress, or nil.
	Rotation *RotationInProgress
	// Effective are the values it rotates with, or nil if they no longer
	// resolve (Binding.Effective).
	Effective *rotationpolicy.Effective
	// Current is its current client secret.
	Current *ManagedClientSecret
}

// Schedules returns the schedules of some of the Organization's Rotation
// bindings, by binding, on any of its app registrations. Only Organization
// admins may: it's what a Registered vault's page lists. A binding that's
// gone, or another Organization's, is left out.
func (s *Service) Schedules(ctx context.Context, m tenancy.Membership, ids []uuid.UUID) (map[uuid.UUID]Schedule, error) {
	if !m.IsAdmin() {
		return nil, tenancy.ErrForbidden
	}
	out := map[uuid.UUID]Schedule{}
	if len(ids) == 0 {
		return out, nil
	}
	err := s.inSnapshot(ctx, func(q *dbq.Queries) error {
		rows, err := q.ListBindingSchedules(ctx, dbq.ListBindingSchedulesParams{OrganizationID: m.OrgID, Ids: ids})
		if err != nil {
			return fmt.Errorf("list the schedules of Rotation bindings: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		// Only the Organization's own.
		own := make([]uuid.UUID, len(rows))
		for i, r := range rows {
			own[i] = r.ID
		}
		d, err := tenancy.LoadDefaults(ctx, q, m.OrgID)
		if err != nil {
			return err
		}
		secrets, err := q.ListBindingClientSecretsOf(ctx, own)
		if err != nil {
			return fmt.Errorf("list the client secrets of Rotation bindings: %w", err)
		}
		current := map[uuid.UUID]*ManagedClientSecret{}
		for _, cs := range secrets {
			if cs.Role == roleCurrent {
				mcs := managedClientSecret(cs)
				current[cs.BindingID] = &mcs
			}
		}
		rotations, err := s.rotationsInProgress(ctx, q, own)
		if err != nil {
			return err
		}
		teams := map[uuid.UUID]rotationpolicy.TeamDefaults{}
		for _, r := range rows {
			var team rotationpolicy.TeamDefaults
			if r.TeamID != nil {
				t, ok := teams[*r.TeamID]
				if !ok {
					if t, err = tenancy.LoadTeamDefaults(ctx, q, m.OrgID, r.TeamID); err != nil {
						return err
					}
					teams[*r.TeamID] = t
				}
				team = t
			}
			policy := tenantPolicy(r.EntraTenantName, r.PasswordLifetimeStatus, r.PasswordLifetimeDays)
			effective, _, err := resolveEffective(d.Defaults, team, overridesOf(r.LifetimeDays, r.RotationThresholdDays, r.HeadsUpOffsetDays, r.DeletionWarningOffsetDays), policy)
			if err != nil {
				return err
			}
			out[r.ID] = Schedule{
				FailingSince: r.FailingSince, ConsecutiveFailures: int(r.ConsecutiveFailures), RotationQueued: r.RotationRequestedAt != nil,
				Rotation: rotations[r.ID], Effective: effective, Current: current[r.ID],
			}
		}
		return nil
	})
	return out, err
}

// resolveEffective returns the values a binding's overrides resolve to,
// under its Team's defaults t, or nil and why they don't.
func resolveEffective(d rotationpolicy.Defaults, t rotationpolicy.TeamDefaults, o rotationpolicy.Overrides, policy rotationpolicy.TenantPolicy) (*rotationpolicy.Effective, rotationpolicy.Violations, error) {
	e, err := rotationpolicy.ResolveTeam(d, t, o, policy)
	var v rotationpolicy.Violations
	switch {
	case errors.As(err, &v):
		return nil, v, nil
	case err != nil:
		return nil, nil, err
	}
	return &e, nil, nil
}

func managedClientSecret(cs dbq.ListBindingClientSecretsOfRow) ManagedClientSecret {
	return ManagedClientSecret{
		KeyID: cs.KeyID, ClientSecretID: cs.ClientSecretID, DisplayName: cs.DisplayName, Hint: cs.Hint,
		EndAt: cs.EndAt, AddedAt: cs.AddedAt, SupersededAt: cs.SupersededAt,
		CleanupRequestedAt: cs.CleanupRequestedAt, CleanupError: cs.CleanupError, Written: cs.Written,
		Interrupted: cs.Interrupted,
	}
}

// KeyVaultSecretWritten reports whether a recorded rotation wrote the
// binding's Key Vault secret, in its vault and name, since it was created or
// last moved (VaultVerifiedAt), and wrote its current client secret there:
// a repair that adopts another keeps VaultVerifiedAt, as checkVaultSecret
// relies on it, but Lookout never wrote that one.
func (b Binding) KeyVaultSecretWritten() bool {
	return b.VaultVerifiedAt != nil && b.Current != nil && b.Current.Written
}

// rotationsInProgress are the rotations in progress of the bindings ids, by
// binding.
func (s *Service) rotationsInProgress(ctx context.Context, q *dbq.Queries, ids []uuid.UUID) (map[uuid.UUID]*RotationInProgress, error) {
	list, err := q.ListRotationsInProgress(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list the rotations in progress: %w", err)
	}
	out := make(map[uuid.UUID]*RotationInProgress, len(list))
	for _, r := range list {
		p := &RotationInProgress{CreatedAt: r.RotationCreatedAt, WritesAt: r.RotationWritesAt}
		if r.RotationStartedAt != nil {
			p.StartedAt = *r.RotationStartedAt
		}
		// Once it's writing, it's for the request it went by, if any: one
		// made since is for the rotation after it.
		at, by, name := r.RotationWriteNowAt, r.RotationWriteNowBy, r.WriteNowByName
		if r.RotationCreatedAt != nil && r.RotationWritesAt == nil {
			at, by, name = r.RotationWriteNowUsedAt, r.RotationWriteNowUsedBy, r.WriteNowUsedByName
		}
		if at != nil {
			p.WriteNow = &WriteNowRequest{At: *at}
			if by != nil && name != nil {
				p.WriteNow.By = &AccountName{ID: *by, Name: *name}
			}
		}
		out[r.BindingID] = p
	}
	return out, nil
}

// seesVaults reports whether the Account may see which Registered vaults
// app's bindings are on (Binding.SeesVault).
func seesVaults(ctx context.Context, q *dbq.Queries, m tenancy.Membership, app dbq.AppRegistrationView) (bool, error) {
	if m.IsAdmin() {
		return true, nil
	}
	if app.TeamID == nil {
		return false, nil
	}
	team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: *app.TeamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the claiming Team: %w", err)
	}
	return team.MyRole != nil, nil
}

// registeredVaultsOf are the Registered vaults that rows are on.
func registeredVaultsOf(ctx context.Context, q *dbq.Queries, m tenancy.Membership, rows []dbq.RotationBinding) (map[uuid.UUID]dbq.ListRegisteredVaultsByIDRow, error) {
	var ids []uuid.UUID
	for _, r := range rows {
		if r.RegisteredVaultID != nil {
			ids = append(ids, *r.RegisteredVaultID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	list, err := q.ListRegisteredVaultsByID(ctx, dbq.ListRegisteredVaultsByIDParams{OrganizationID: m.OrgID, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("read the bindings' Registered vaults: %w", err)
	}
	out := make(map[uuid.UUID]dbq.ListRegisteredVaultsByIDRow, len(list))
	for _, v := range list {
		out[v.ID] = v
	}
	return out, nil
}

// Roles of a binding's client secrets.
const (
	roleCurrent    = "current"
	roleSuperseded = "superseded"
)

// NewBinding is what creating a Rotation binding takes.
type NewBinding struct {
	Settings
	// StartFresh starts it with a new client secret, which its first
	// rotation creates, rather than with one of the app registration's.
	// ClientSecretID and AdoptCurrentValue must then be unset.
	StartFresh bool
	// ClientSecretID is the client secret to start from: Lookout's ID for
	// one of the app registration's client secrets. Without StartFresh,
	// it's required.
	ClientSecretID uuid.UUID
	// AdoptCurrentValue is the opt-out from rotating on creation: the
	// vault already holds the selected client secret's value, so it
	// becomes current as it is. Otherwise a rotation is queued at once,
	// and the selected client secret becomes superseded.
	AdoptCurrentValue bool
	// Note is the binding's Note, if any.
	Note string
}

// checkStart checks that what n starts with adds up.
func (n NewBinding) checkStart() error {
	switch {
	case n.StartFresh && n.ClientSecretID != uuid.Nil:
		return fmt.Errorf("%w: a binding that starts with a new client secret has no client secret to start from", ErrInvalidStart)
	case n.StartFresh && n.AdoptCurrentValue:
		return fmt.Errorf("%w: a new client secret has no value in the vault to adopt", ErrInvalidStart)
	case !n.StartFresh && n.ClientSecretID == uuid.Nil:
		return fmt.Errorf("%w: no client secret to start from", ErrInvalidStart)
	}
	return nil
}

// startedFrom is what the binding's created audit entry says it started
// with.
func (n NewBinding) startedFrom() string {
	if n.StartFresh {
		return "new"
	}
	return "existing"
}

// Create creates a Rotation binding on one of the Organization's app
// registrations, from one of its client secrets, or with a new one
// (StartFresh). The Account must be a Team
// owner of the claiming Team or an Organization admin. The app registration
// must be claimed, not a connection's, exist in Entra, and be writable in
// its Entra tenant's write mode. The overrides must resolve against the
// Organization defaults and the Entra tenant's policy. Lookout pre-checks
// the vault first, with a real data-plane call, and refuses if it fails
// (*PrecheckError), but never one that isn't available to the Team
// (*VaultNotAvailableError), or unregistered where the Organization allows
// only Registered vaults (*UnregisteredNotAllowedError), or another than
// the Team's Locked default Key Vault (*VaultLockedByTeamError): it refuses
// those before calling any vault, and again under the lock. Unless the vault
// already holds the current value, a rotation is queued in the same
// transaction (ADR-0006).
//
// One that starts fresh is saved with no current client secret, and its
// rotation creates the first: Create never calls Entra. Until that rotation
// succeeds, it awaits its first client secret (Binding.AwaitingFirst).
func (s *Service) Create(ctx context.Context, m tenancy.Membership, appRegistrationID uuid.UUID, n NewBinding) (Binding, error) {
	if err := n.checkStart(); err != nil {
		return Binding{}, err
	}
	c, err := n.clean(s.suffixes)
	if err != nil {
		return Binding{}, err
	}
	note := strings.TrimRight(n.Note, " \t\r\n")
	if !utf8.ValidString(note) || strings.ContainsRune(note, 0) || utf8.RuneCountInString(note) > notes.MaxLength {
		return Binding{}, fmt.Errorf("%w: use up to %d characters of text", ErrInvalidNote, notes.MaxLength)
	}
	app, err := s.checkManageable(ctx, m, appRegistrationID)
	if err != nil {
		return Binding{}, err
	}
	// The extra addresses before the vault, which costs more; both again
	// below, under the lock.
	if err := extraaddress.CheckAddresses(ctx, s.q, m.OrgID, c.recipients); err != nil {
		return Binding{}, err
	}
	checked, err := s.resolveVault(ctx, s.q, m, app, c.vault)
	if err != nil {
		return Binding{}, err
	}
	if err := checkTeamVault(ctx, s.q, m, app, checked, nil); err != nil {
		return Binding{}, err
	}
	if err := s.precheck(ctx, m, app, checked, c); err != nil {
		return Binding{}, err
	}

	var created dbq.RotationBinding
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		access, app, err := lockManageable(ctx, q, m, appRegistrationID, *app.TeamID)
		if err != nil {
			return err
		}
		vault, err := s.resolveVault(ctx, q, m, app, c.vault)
		if err != nil {
			return err
		}
		if !vault.same(checked) {
			return ErrVaultChanged
		}
		if err := checkTeamVault(ctx, q, m, app, vault, nil); err != nil {
			return err
		}
		if c.overrides, err = s.resolve(ctx, q, m, app, c.overrides); err != nil {
			return err
		}
		var secret *dbq.ClientSecret
		if !n.StartFresh {
			got, err := q.GetClientSecretByID(ctx, dbq.GetClientSecretByIDParams{AppRegistrationID: app.ID, ID: n.ClientSecretID})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrClientSecretNotFound
			}
			if err != nil {
				return fmt.Errorf("read the client secret: %w", err)
			}
			secret = &got
		}
		if err := extraaddress.CheckBindingAdditions(ctx, q, m, c.recipients); err != nil {
			return err
		}
		entraTenant, keyVaultConnection := vault.connection.Columns()
		created, err = q.InsertBinding(ctx, dbq.InsertBindingParams{
			OrganizationID: m.OrgID, AppRegistrationID: app.ID, VaultUri: vault.uri.String(),
			RegisteredVaultID: vault.id(), VaultEntraTenantID: entraTenant, VaultKeyVaultConnectionID: keyVaultConnection, KeyVaultSecretName: c.name,
			LifetimeDays: int32Ptr(c.overrides.LifetimeDays), RotationThresholdDays: int32Ptr(c.overrides.RotationThresholdDays),
			HeadsUpOffsetDays: int32Ptr(c.overrides.HeadsUpOffsetDays), DeletionWarningOffsetDays: int32Ptr(c.overrides.DeletionWarningOffsetDays),
			ExtraRecipients: c.recipients, RequestRotation: !n.AdoptCurrentValue, CreatedBy: &m.AccountID,
		})
		if isUniqueViolation(err, "rotation_bindings_vault_secret_key") {
			return ErrVaultSecretTaken
		}
		if err != nil {
			return fmt.Errorf("create the Rotation binding: %w", err)
		}
		var ended map[string]any
		if secret != nil {
			err = q.InsertBindingClientSecret(ctx, dbq.InsertBindingClientSecretParams{
				BindingID: created.ID, AppRegistrationID: app.ID, KeyID: secret.KeyID, Role: roleCurrent, EndAt: secret.EndAt,
				// Adopted: Lookout never wrote its value.
				Written: false,
			})
			if isUniqueViolation(err, "binding_client_secrets_key_id_key") {
				return ErrAlreadyManaged
			}
			if err != nil {
				return fmt.Errorf("track the client secret: %w", err)
			}
			// The binding manages it now, so its own exemption ends.
			if ended, err = exemptions.EndForBinding(ctx, q, m.OrgID, app.ID, secret.KeyID); err != nil {
				return err
			}
		}
		if note != "" {
			if _, err := q.InsertNote(ctx, dbq.InsertNoteParams{
				OrganizationID: m.OrgID, AppRegistrationID: app.ID, BindingID: &created.ID, Body: note, UpdatedBy: &m.AccountID,
			}); err != nil {
				return fmt.Errorf("save the binding's Note: %w", err)
			}
		}
		d := bindingDetails(app, created)
		d["startedFrom"] = n.startedFrom()
		if secret != nil {
			d["clientSecretKeyId"] = secret.KeyID.String()
			if secret.DisplayName != nil {
				d["clientSecret"] = *secret.DisplayName
			}
		}
		d["adopted"] = n.AdoptCurrentValue
		if ended != nil {
			d["exemptionEnded"] = ended
		}
		if vault.registered != nil {
			d["registeredVaultId"], d["registeredVault"] = vault.registered.ID.String(), vault.registered.Name
		}
		if err := connectionDetails(ctx, q, created, d); err != nil {
			return err
		}
		d["noteLength"] = utf8.RuneCountInString(note)
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID, Actor: access.ManagerActor(), Action: audit.BindingCreated,
			TargetType: audit.TargetRotationBinding, TargetID: created.ID.String(), Details: d,
			Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, app.TeamID),
		}); err != nil {
			return err
		}
		extra, err := extraBinding(ctx, q, m.OrgID, app, created)
		if err != nil {
			return err
		}
		if err := extraaddress.RecordBindingAdditions(ctx, tx, q, s.recorder, m, access, extra, c.recipients); err != nil {
			return err
		}
		if n.AdoptCurrentValue {
			return nil
		}
		return s.queueRotation(ctx, tx, created.ID)
	})
	if err != nil {
		return Binding{}, err
	}
	s.log.InfoContext(ctx, "created a Rotation binding", "organization_id", m.OrgID, "app_registration_id", appRegistrationID,
		"binding_id", created.ID, "started_from", n.startedFrom(), "adopted", n.AdoptCurrentValue)
	return s.Get(ctx, m, appRegistrationID, created.ID)
}

// Update changes a Rotation binding's settings. As for Create, the
// Account must manage the claiming Team, and the overrides must resolve.
// A new vault or Key Vault secret name moves it: the vault must be available
// to the Team, as for Create, and is pre-checked, and a rotation is queued
// so the new Key Vault secret holds the current value. Any other edit leaves
// it on the vault it's on, reached with the connection it has, whoever
// that's shared with, and whatever the Organization allows, now.
func (s *Service) Update(ctx context.Context, m tenancy.Membership, appRegistrationID, bindingID uuid.UUID, set Settings) (Binding, error) {
	c, err := set.clean(s.suffixes)
	if err != nil {
		return Binding{}, err
	}
	app, err := s.checkManageable(ctx, m, appRegistrationID)
	if err != nil {
		return Binding{}, err
	}
	before, err := s.q.GetBinding(ctx, dbq.GetBindingParams{OrganizationID: m.OrgID, AppRegistrationID: appRegistrationID, ID: bindingID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Binding{}, ErrBindingNotFound
	}
	if err != nil {
		return Binding{}, fmt.Errorf("read the Rotation binding: %w", err)
	}
	if err := extraaddress.CheckAddresses(ctx, s.q, m.OrgID, extraaddress.NewOnes(before.ExtraRecipients, c.recipients)); err != nil {
		return Binding{}, err
	}
	// checked is the vault it's about to move to, if it moves, as the
	// pre-check reached it.
	var checked *resolvedVault
	if c.moves(before) {
		v, err := s.resolveVault(ctx, s.q, m, app, c.vault)
		if err != nil {
			return Binding{}, err
		}
		if err := checkTeamVault(ctx, s.q, m, app, v, &before); err != nil {
			return Binding{}, err
		}
		if err := s.precheck(ctx, m, app, v, c); err != nil {
			return Binding{}, err
		}
		checked = &v
	}

	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		access, app, err := lockManageable(ctx, q, m, appRegistrationID, *app.TeamID)
		if err != nil {
			return err
		}
		old, err := q.GetBindingForUpdate(ctx, dbq.GetBindingForUpdateParams{OrganizationID: m.OrgID, AppRegistrationID: app.ID, ID: bindingID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBindingNotFound
		}
		if err != nil {
			return fmt.Errorf("read the Rotation binding: %w", err)
		}
		// Unless it moves, it stays on the vault it's on, reached as it is.
		uri, registered, connection := old.VaultUri, old.RegisteredVaultID, recordedOn(old)
		move := c.moves(old)
		var to resolvedVault
		if move {
			if checked == nil {
				// It moved meanwhile, so saving this would move it back,
				// unchecked; the person should look again.
				return ErrBindingChanged
			}
			if to, err = s.resolveVault(ctx, q, m, app, c.vault); err != nil {
				return err
			}
			if !to.same(*checked) {
				return ErrVaultChanged
			}
			if err := checkTeamVault(ctx, q, m, app, to, &old); err != nil {
				return err
			}
			uri, registered, connection = to.uri.String(), to.id(), to.connection
		}
		if c.overrides, err = s.resolve(ctx, q, m, app, c.overrides); err != nil {
			return err
		}
		// Only the addresses it didn't have are checked: one saved before
		// its domain was removed stays, blocked.
		added := extraaddress.NewOnes(old.ExtraRecipients, c.recipients)
		if err := extraaddress.CheckBindingAdditions(ctx, q, m, added); err != nil {
			return err
		}
		from, err := settingsDetails(ctx, q, m, old)
		if err != nil {
			return err
		}
		entraTenant, keyVaultConnection := connection.Columns()
		updated, err := q.UpdateBinding(ctx, dbq.UpdateBindingParams{
			ID: old.ID, VaultUri: uri, RegisteredVaultID: registered, VaultEntraTenantID: entraTenant, VaultKeyVaultConnectionID: keyVaultConnection,
			KeyVaultSecretName: c.name,
			LifetimeDays:       int32Ptr(c.overrides.LifetimeDays), RotationThresholdDays: int32Ptr(c.overrides.RotationThresholdDays),
			HeadsUpOffsetDays: int32Ptr(c.overrides.HeadsUpOffsetDays), DeletionWarningOffsetDays: int32Ptr(c.overrides.DeletionWarningOffsetDays),
			ExtraRecipients: c.recipients, RequestRotation: move,
		})
		if isUniqueViolation(err, "rotation_bindings_vault_secret_key") {
			return ErrVaultSecretTaken
		}
		if err != nil {
			return fmt.Errorf("update the Rotation binding: %w", err)
		}
		d := bindingDetails(app, updated)
		d["from"] = from
		if d["to"], err = settingsDetails(ctx, q, m, updated); err != nil {
			return err
		}
		d["rotationQueued"] = move
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID, Actor: access.ManagerActor(), Action: audit.BindingUpdated,
			TargetType: audit.TargetRotationBinding, TargetID: old.ID.String(), Details: d,
			Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, app.TeamID),
		}); err != nil {
			return err
		}
		extra, err := extraBinding(ctx, q, m.OrgID, app, updated)
		if err != nil {
			return err
		}
		if err := extraaddress.RecordBindingAdditions(ctx, tx, q, s.recorder, m, access, extra, added); err != nil {
			return err
		}
		if !move {
			return nil
		}
		return s.queueRotation(ctx, tx, old.ID)
	})
	if err != nil {
		return Binding{}, err
	}
	return s.Get(ctx, m, appRegistrationID, bindingID)
}

// sameID reports whether two IDs, such as of the Registered vaults two
// bindings are on, are the same, or both nil.
func sameID(a, b *uuid.UUID) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// recordedOn is the connection that b records for an unregistered vault, or
// nil.
func recordedOn(b dbq.RotationBinding) *vaultcreds.Ref {
	return vaultcreds.RefOf(b.VaultEntraTenantID, b.VaultKeyVaultConnectionID)
}

// ErrBindingChanged means the binding's vault or Key Vault secret name
// changed while it was being edited.
var ErrBindingChanged = errors.New("the Rotation binding changed meanwhile")

// RequestRotation forces a rotation of a Rotation binding now, through the
// same job as a scheduled one. Team owners of the claiming Team and
// Organization admins can, unless it's paused. On a Broken binding it's the
// repair that rotates: once the rotation succeeds, it's no longer broken.
//
// With now, it also asks for the value to be written to Key Vault without the
// propagation wait, as WriteNow does. If a rotation is in progress already,
// that's the one it applies to, and the one asked for here waits as usual,
// unless that one is past its wait, writing: then it's for the one asked for
// here.
func (s *Service) RequestRotation(ctx context.Context, m tenancy.Membership, appRegistrationID, bindingID uuid.UUID, now bool) (Binding, error) {
	app, err := s.checkManageable(ctx, m, appRegistrationID)
	if err != nil {
		return Binding{}, err
	}
	err = s.inTx(ctx, func(tx pgx.Tx, q *dbq.Queries) error {
		access, app, err := lockManageable(ctx, q, m, appRegistrationID, *app.TeamID)
		if err != nil {
			return err
		}
		cur, err := q.GetBindingForUpdate(ctx, dbq.GetBindingForUpdateParams{OrganizationID: m.OrgID, AppRegistrationID: app.ID, ID: bindingID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBindingNotFound
		}
		if err != nil {
			return fmt.Errorf("read the Rotation binding: %w", err)
		}
		if cur.PausedAt != nil {
			return ErrBindingPaused
		}
		b, err := q.RequestRotation(ctx, bindingID)
		if err != nil {
			return fmt.Errorf("ask for a rotation: %w", err)
		}
		d := bindingDetails(app, b)
		if err := boundVaultDetails(ctx, q, m.OrgID, b, d); err != nil {
			return err
		}
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &m.OrgID, Actor: access.ManagerActor(), Action: audit.RotationForced,
			TargetType: audit.TargetRotationBinding, TargetID: b.ID.String(), Details: d,
			Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, app.TeamID),
		}); err != nil {
			return err
		}
		if now {
			if err := s.requestWriteNow(ctx, q, m, access, app, b, false); err != nil {
				return err
			}
		}
		return s.queueRotation(ctx, tx, b.ID)
	})
	if err != nil {
		return Binding{}, err
	}
	s.log.InfoContext(ctx, "forced a rotation", "organization_id", m.OrgID, "binding_id", bindingID, "write_now", now)
	return s.Get(ctx, m, appRegistrationID, bindingID)
}

// ErrNotWaiting means no rotation of the binding is waiting to write to Key
// Vault: it hasn't created a client secret yet, has written its value already,
// or isn't running.
var ErrNotWaiting = errors.New("no rotation of the Rotation binding is waiting to write to Key Vault")

// WriteNow asks for the rotation of a Rotation binding that's waiting to write
// its new client secret's value to Key Vault to write it now. Whoever may
// force a rotation can. The worker writes it within seconds. Asking again
// before it has changes nothing. Without such a rotation it's ErrNotWaiting.
func (s *Service) WriteNow(ctx context.Context, m tenancy.Membership, appRegistrationID, bindingID uuid.UUID) (Binding, error) {
	app, err := s.checkManageable(ctx, m, appRegistrationID)
	if err != nil {
		return Binding{}, err
	}
	err = s.inTx(ctx, func(_ pgx.Tx, q *dbq.Queries) error {
		access, app, err := lockManageable(ctx, q, m, appRegistrationID, *app.TeamID)
		if err != nil {
			return err
		}
		cur, err := q.GetBindingForUpdate(ctx, dbq.GetBindingForUpdateParams{OrganizationID: m.OrgID, AppRegistrationID: app.ID, ID: bindingID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBindingNotFound
		}
		if err != nil {
			return fmt.Errorf("read the Rotation binding: %w", err)
		}
		if cur.PausedAt != nil {
			return ErrBindingPaused
		}
		// The worker ends the wait under the binding's lock, so this sees
		// whether it has.
		rotations, err := s.rotationsInProgress(ctx, q, []uuid.UUID{bindingID})
		if err != nil {
			return err
		}
		r := rotations[bindingID]
		if r == nil || r.CreatedAt == nil || (r.WritesAt == nil && r.WriteNow == nil) {
			return ErrNotWaiting
		}
		return s.requestWriteNow(ctx, q, m, access, app, cur, true)
	})
	if err != nil {
		return Binding{}, err
	}
	s.log.InfoContext(ctx, "asked for a rotation to write to Key Vault without waiting", "organization_id", m.OrgID, "binding_id", bindingID)
	return s.Get(ctx, m, appRegistrationID, bindingID)
}

// requestWriteNow records a request to write b's next value without the
// propagation wait, and audits it, unless someone already made one. waiting is
// whether a rotation was waiting: the request is that one's, even if its wait
// ends before it looks. Otherwise it's for a rotation forced now, and recorded
// as forced: a request that a rotation has gone by already, as it writes, or
// before it died and its lease expired, is that one's, so this one stands for
// the forced rotation.
func (s *Service) requestWriteNow(ctx context.Context, q *dbq.Queries, m tenancy.Membership, access tenancy.TeamAccess, app dbq.AppRegistrationView, b dbq.RotationBinding, waiting bool) error {
	n, err := q.RequestWriteNow(ctx, dbq.RequestWriteNowParams{
		ID: b.ID, AccountID: &m.AccountID, Forced: !waiting,
	})
	if err != nil {
		return fmt.Errorf("ask for a write without waiting: %w", err)
	}
	if n == 0 {
		return nil
	}
	d := bindingDetails(app, b)
	d["waiting"] = waiting
	if err := boundVaultDetails(ctx, q, m.OrgID, b, d); err != nil {
		return err
	}
	return audit.Record(ctx, q, audit.Entry{
		Organization: &m.OrgID, Actor: access.ManagerActor(), Action: audit.WriteNowRequested,
		TargetType: audit.TargetRotationBinding, TargetID: b.ID.String(), Details: d,
		Related: audit.ForAppRegistration(app.ID, app.EntraTenantID, app.TeamID),
	})
}

// extraBinding is a Rotation binding as its extra addresses' first notices
// and audit entries name it.
func extraBinding(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, app dbq.AppRegistrationView, b dbq.RotationBinding) (extraaddress.Binding, error) {
	vault, err := registeredVaultName(ctx, q, orgID, b.RegisteredVaultID)
	if err != nil {
		return extraaddress.Binding{}, err
	}
	return extraaddress.Binding{
		ID: b.ID, AppRegistrationID: app.ID, EntraTenantID: app.EntraTenantID,
		AppRegistrationName: app.DisplayName, KeyVaultSecretName: b.KeyVaultSecretName,
		VaultURI: b.VaultUri, RegisteredVaultID: b.RegisteredVaultID, RegisteredVault: vault,
	}, nil
}

// Get returns one of an app registration's Rotation bindings, as
// ForAppWith lists it, or tenancy.ErrNotFound if the Organization has no such app
// registration, or ErrBindingNotFound. Any member may read it.
func (s *Service) Get(ctx context.Context, m tenancy.Membership, appRegistrationID, bindingID uuid.UUID) (Binding, error) {
	var out Binding
	err := s.inSnapshot(ctx, func(q *dbq.Queries) error {
		var err error
		out, err = s.getIn(ctx, q, m, appRegistrationID, bindingID)
		return err
	})
	return out, err
}

func (s *Service) getIn(ctx context.Context, q *dbq.Queries, m tenancy.Membership, appRegistrationID, bindingID uuid.UUID) (Binding, error) {
	app, err := appRegistration(ctx, q, m, appRegistrationID)
	if err != nil {
		return Binding{}, err
	}
	row, err := q.GetBinding(ctx, dbq.GetBindingParams{OrganizationID: m.OrgID, AppRegistrationID: appRegistrationID, ID: bindingID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Binding{}, ErrBindingNotFound
	}
	if err != nil {
		return Binding{}, fmt.Errorf("read the Rotation binding: %w", err)
	}
	out, err := s.withClientSecrets(ctx, q, m, app, []dbq.RotationBinding{row})
	if err != nil {
		return Binding{}, err
	}
	return out[0], nil
}

// checkManageable checks, before anything costly, that the app
// registration exists, that Lookout may rotate it, and that the Account
// manages its Team. The change checks all of it again under the
// Organization's lock.
func (s *Service) checkManageable(ctx context.Context, m tenancy.Membership, appRegistrationID uuid.UUID) (dbq.AppRegistrationView, error) {
	return checkManageable(ctx, s.q, m, appRegistrationID)
}

// checkManageable is Service.checkManageable through q.
func checkManageable(ctx context.Context, q *dbq.Queries, m tenancy.Membership, appRegistrationID uuid.UUID) (dbq.AppRegistrationView, error) {
	app, err := appRegistration(ctx, q, m, appRegistrationID)
	if err != nil {
		return dbq.AppRegistrationView{}, err
	}
	pol, err := q.GetEntraTenantPolicy(ctx, dbq.GetEntraTenantPolicyParams{OrganizationID: m.OrgID, TenantID: app.EntraTenantID})
	if err != nil {
		return dbq.AppRegistrationView{}, fmt.Errorf("read the Entra tenant: %w", err)
	}
	if err := Rotatable(app, pol.WriteMode); err != nil {
		return dbq.AppRegistrationView{}, err
	}
	team, err := q.GetTeam(ctx, dbq.GetTeamParams{OrganizationID: m.OrgID, AccountID: m.AccountID, TeamID: *app.TeamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.AppRegistrationView{}, ErrNotClaimed
	}
	if err != nil {
		return dbq.AppRegistrationView{}, fmt.Errorf("read the claiming Team: %w", err)
	}
	if !canManage(m, team.MyRole) {
		return dbq.AppRegistrationView{}, tenancy.ErrForbidden
	}
	return app, nil
}

// lockManageable locks the Organization, then checks, inside the caller's
// transaction q, that the Account manages the Team that claims the app
// registration, that the same Team still claims it, and that Lookout may
// rotate it.
func lockManageable(ctx context.Context, q *dbq.Queries, m tenancy.Membership, appRegistrationID, teamID uuid.UUID) (tenancy.TeamAccess, dbq.AppRegistrationView, error) {
	access, app, err := lockClaimed(ctx, q, m, appRegistrationID, teamID)
	if err != nil {
		return tenancy.TeamAccess{}, dbq.AppRegistrationView{}, err
	}
	pol, err := q.GetEntraTenantPolicy(ctx, dbq.GetEntraTenantPolicyParams{OrganizationID: m.OrgID, TenantID: app.EntraTenantID})
	if err != nil {
		return tenancy.TeamAccess{}, dbq.AppRegistrationView{}, fmt.Errorf("read the Entra tenant: %w", err)
	}
	return access, app, Rotatable(app, pol.WriteMode)
}

// lockClaimed is lockManageable without asking whether Lookout may rotate
// the app registration: the Organization's lock, then the app
// registration's, that the Account manages the Team that claims it, and
// that the same Team still does.
func lockClaimed(ctx context.Context, q *dbq.Queries, m tenancy.Membership, appRegistrationID, teamID uuid.UUID) (tenancy.TeamAccess, dbq.AppRegistrationView, error) {
	access, err := tenancy.LockTeam(ctx, q, m, teamID)
	if errors.Is(err, tenancy.ErrTeamNotFound) {
		// Deleted meanwhile, releasing its claims.
		return tenancy.TeamAccess{}, dbq.AppRegistrationView{}, ErrNotClaimed
	}
	if err != nil {
		return tenancy.TeamAccess{}, dbq.AppRegistrationView{}, err
	}
	if !access.CanManage() {
		return tenancy.TeamAccess{}, dbq.AppRegistrationView{}, tenancy.ErrForbidden
	}
	if _, err := q.LockAppRegistrationForClaim(ctx, dbq.LockAppRegistrationForClaimParams{OrganizationID: m.OrgID, ID: appRegistrationID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return tenancy.TeamAccess{}, dbq.AppRegistrationView{}, tenancy.ErrNotFound
		}
		return tenancy.TeamAccess{}, dbq.AppRegistrationView{}, fmt.Errorf("lock the app registration: %w", err)
	}
	app, err := appRegistration(ctx, q, m, appRegistrationID)
	if err != nil {
		return tenancy.TeamAccess{}, dbq.AppRegistrationView{}, err
	}
	if app.TeamID == nil || *app.TeamID != teamID {
		return tenancy.TeamAccess{}, dbq.AppRegistrationView{}, ErrNotClaimed
	}
	return access, app, nil
}

// resolve checks overrides against the defaults of the Team that claims
// the app registration, the Organization defaults and the Entra tenant's
// policy, as they are under the Organization's lock, and returns the
// overrides to keep. An override of a Locked value, the Organization's or
// the Team's, is refused, unless it equals the value, when it isn't kept:
// Lookout keeps no override of a Locked value.
func (s *Service) resolve(ctx context.Context, q *dbq.Queries, m tenancy.Membership, app dbq.AppRegistrationView, o rotationpolicy.Overrides) (rotationpolicy.Overrides, error) {
	d, err := tenancy.LoadDefaults(ctx, q, m.OrgID)
	if err != nil {
		return rotationpolicy.Overrides{}, err
	}
	team, err := tenancy.LoadTeamDefaults(ctx, q, m.OrgID, app.TeamID)
	if err != nil {
		return rotationpolicy.Overrides{}, err
	}
	pol, err := q.GetEntraTenantPolicy(ctx, dbq.GetEntraTenantPolicyParams{OrganizationID: m.OrgID, TenantID: app.EntraTenantID})
	if err != nil {
		return rotationpolicy.Overrides{}, fmt.Errorf("read the Entra tenant's policy: %w", err)
	}
	if _, err := rotationpolicy.ResolveTeam(d.Defaults, team, o, tenantPolicy(pol.DisplayName, pol.PasswordLifetimeStatus, pol.PasswordLifetimeDays)); err != nil {
		return rotationpolicy.Overrides{}, err
	}
	return o.WithoutLockedBy(d.Defaults, team), nil
}

// precheck makes a real data-plane call to the vault with the connection a
// rotation would write with, before a binding points at it: for an
// unregistered vault, the one that's then recorded. A Key Vault secret that
// already exists must be this app registration's, by the tags on its latest
// version; one another app registration's rotation writes is refused, and
// one Lookout didn't write needs overwrite, the person's confirmation that
// it may be overwritten.
func (s *Service) precheck(ctx context.Context, m tenancy.Membership, app dbq.AppRegistrationView, vault resolvedVault, c cleaned) error {
	conn, err := vaultcreds.For(ctx, s.q, s.keys, vaultcreds.Target{
		OrganizationID: m.OrgID, EntraTenantID: app.EntraTenantID, RegisteredVaultID: vault.id(), Connection: vault.connection,
	})
	if errors.Is(err, vaultcreds.ErrNotFound) {
		switch {
		case vault.registered == nil && vault.connection == nil:
			return tenancy.ErrNotFound
		case c.vault.registered == nil:
			// Removed just now: a Registered vault, so the vault URI means an
			// unregistered one; or the connection chosen for unregistered vaults,
			// after the setting named another.
			return ErrVaultChanged
		default:
			return &VaultNotAvailableError{Team: deref(app.TeamName)}
		}
	}
	if errors.Is(err, entra.ErrConnectionUnavailable) {
		s.log.WarnContext(ctx, "couldn't check a vault: can't decrypt the connection's client secret", "organization_id", m.OrgID, "app_registration_id", app.ID,
			"vault", vault.uri.String(), "connection_kind", conn.Connection.Kind, "connection_id", conn.Connection.ID,
			"key_version", conn.Connection.KeyVersion, "error", err)
		unreadable := &ConnectionUnreadableError{connection: "the Entra connection of the app registration's own Entra tenant", source: s.keys.Source(), err: err}
		switch {
		case conn.RegisteredVault != "":
			unreadable.connection = fmt.Sprintf("the connection it reaches the Registered vault %q with", conn.RegisteredVault)
		case conn.Chosen:
			unreadable.connection = "the " + azure.ChosenNow
		}
		return unreadable
	}
	if err != nil {
		return err
	}
	state, err := azure.CheckWithin(ctx, s.keyVault.Tenant(conn.Credentials), s.CheckTimeout, vault.uri, c.name)
	var kv *azure.KeyVaultError
	if errors.As(err, &kv) {
		s.log.InfoContext(ctx, "a Key Vault pre-check failed", "organization_id", m.OrgID, "app_registration_id", app.ID,
			"vault", vault.uri.String(), "problem", kv.Problem, "error", err)
		return &PrecheckError{KeyVault: kv, advice: conn.Advice(kv, false)}
	}
	if err != nil || !state.Exists {
		return err
	}
	if inUse := checkOwner(state, app.AppID); inUse != nil {
		s.log.WarnContext(ctx, "refused to bind a Key Vault secret whose lookout-app-id tag isn't this app registration's",
			"organization_id", m.OrgID, "app_registration_id", app.ID, "vault", vault.uri.String(), "secret_app_id", inUse.AppID)
		return inUse
	}
	if strings.TrimSpace(state.Tags[azure.TagAppID]) == "" && !c.overwrite {
		return ErrVaultSecretExists
	}
	return nil
}

// checkOwner is the overwrite-tag check, which every write to a Key Vault
// secret must pass: creating or moving a binding (precheck), and each
// rotation before it writes (checkVaultSecret). It refuses a Key Vault
// secret whose latest version's lookout-app-id tag names another app
// registration than appID, or isn't an application ID at all, so Lookout
// never writes over another app registration's credential. The tag may
// name appID in any form tagAppID accepts, not only the canonical one
// Lookout writes. A latest version with no lookout-app-id tag passes here:
// precheck asks the person to confirm overwriting it, and a rotation
// refuses it once the binding has written to the Key Vault secret.
//
// Anyone who may write to the vault sets its tags, so the error names the
// other app registration only by an application ID the tag parses as,
// never by the tag's text.
func checkOwner(state azure.SecretState, appID uuid.UUID) *SecretInUseError {
	if !state.Exists {
		return nil
	}
	owner := strings.TrimSpace(state.Tags[azure.TagAppID])
	if owner == "" {
		return nil
	}
	id, ok := tagAppID(owner)
	if !ok {
		return &SecretInUseError{}
	}
	if id == appID {
		return nil
	}
	return &SecretInUseError{AppID: id.String()}
}

// tagAppID parses a lookout-app-id tag as an application ID, in any form
// uuid.Parse accepts: canonical, in braces, as a urn:uuid: URN, or as 32
// hex digits, in either case. uuid.Parse doesn't check that the
// 38-character form's first and last characters are braces, so tagAppID
// does.
func tagAppID(tag string) (uuid.UUID, bool) {
	if len(tag) == 38 && (tag[0] != '{' || tag[37] != '}') {
		return uuid.UUID{}, false
	}
	id, err := uuid.Parse(tag)
	return id, err == nil
}

// ErrVaultSecretExists means the Key Vault secret already exists and
// Lookout didn't write it: binding it overwrites it at the next rotation,
// which the person must confirm.
var ErrVaultSecretExists = errors.New("the Key Vault secret already exists, and Lookout didn't write it")

// SecretInUseError means the Key Vault secret's latest version may be
// another app registration's client secret: its lookout-app-id tag names
// another app registration, or isn't an application ID, so Lookout can't
// tell whose it is. Binding it could overwrite another app registration's
// credential.
type SecretInUseError struct {
	// AppID is the other app registration's application (client) ID, from
	// the lookout-app-id tag, or "" if the tag isn't an application ID.
	// It's never the tag's text, so responses and logs may include it.
	AppID string
}

// Error says what a refusal for it records as its cause (refusal.cause).
func (e *SecretInUseError) Error() string {
	return (&refusal{appID: e.AppID}).cause().Error()
}

// queueRotation queues a rotation of a binding in tx, to run now. A rotation
// already queued or running for it makes this a no-op: the job is unique per
// binding, and the running one runs again for a request that lands as it
// runs (RotateWorker.Work). One whose last try failed, and that waits to be
// tried again with River's backoff, for up to minutes, is brought forward
// instead, so that the rotation asked for here starts at once (#343): it's
// the same job, and goes by the binding as it is now.
func (s *Service) queueRotation(ctx context.Context, tx pgx.Tx, bindingID uuid.UUID) error {
	res, err := s.jobs.InsertTx(ctx, tx, RotateArgs{BindingID: bindingID}, nil)
	if err != nil {
		return fmt.Errorf("queue the rotation: %w", err)
	}
	// The insert locked the job it found, so it's still waiting to retry.
	if res.UniqueSkippedAsDuplicate && res.Job != nil && res.Job.State == rivertype.JobStateRetryable {
		if _, err := s.jobs.JobRetryTx(ctx, tx, res.Job.ID); err != nil {
			return fmt.Errorf("bring the rotation that waits to be tried again forward: %w", err)
		}
	}
	return nil
}

func appRegistration(ctx context.Context, q *dbq.Queries, m tenancy.Membership, id uuid.UUID) (dbq.AppRegistrationView, error) {
	app, err := q.GetAppRegistration(ctx, dbq.GetAppRegistrationParams{OrganizationID: m.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.AppRegistrationView{}, tenancy.ErrNotFound
	}
	if err != nil {
		return dbq.AppRegistrationView{}, fmt.Errorf("read app registration: %w", err)
	}
	return app, nil
}

// bindingDetails is a binding in an audit entry's details.
func bindingDetails(app dbq.AppRegistrationView, b dbq.RotationBinding) map[string]any {
	d := map[string]any{
		"appRegistrationId":  app.ID.String(),
		"appRegistration":    app.DisplayName,
		"vaultUri":           b.VaultUri,
		"keyVaultSecretName": b.KeyVaultSecretName,
	}
	if app.TeamName != nil {
		d["team"] = *app.TeamName
	}
	return d
}

// vaultDetails adds to d, the details of an audit entry that names a
// Rotation binding, the Registered vault it's on, with id and name:
// registeredVaultId and registeredVault, or nil for both on an unregistered
// vault. A Key Vault secret's name is unique only within its vault, so its
// sentence names the binding vault first (#398), by this name or else by
// its vaultUri's host. Only the binding's Team and Organization admins see
// them (audit.TeamDetails); entries written before #398 have neither.
func vaultDetails(d map[string]any, id *uuid.UUID, name *string) {
	d["registeredVaultId"], d["registeredVault"] = nil, nil
	if id != nil && name != nil {
		d["registeredVaultId"], d["registeredVault"] = id.String(), *name
	}
}

// registeredVaultName is the name of the Registered vault id, a binding's,
// or nil if it's on none.
func registeredVaultName(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, id *uuid.UUID) (*string, error) {
	if id == nil {
		return nil, nil
	}
	v, err := q.GetRegisteredVault(ctx, dbq.GetRegisteredVaultParams{OrganizationID: orgID, ID: *id})
	if err != nil {
		return nil, fmt.Errorf("read the binding's Registered vault: %w", err)
	}
	return &v.Name, nil
}

// boundVaultDetails is vaultDetails for binding b as it's stored, whose
// Registered vault it reads.
func boundVaultDetails(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, b dbq.RotationBinding, d map[string]any) error {
	name, err := registeredVaultName(ctx, q, orgID, b.RegisteredVaultID)
	if err != nil {
		return err
	}
	vaultDetails(d, b.RegisteredVaultID, name)
	return nil
}

// connectionDetails adds the connection that reaches a binding's vault to d,
// the details of an audit entry. Only Organization admins see it, as
// audit.AdminDetails says by these names. Every binding has one, so that it's
// there tells nothing.
func connectionDetails(ctx context.Context, q *dbq.Queries, b dbq.RotationBinding, d map[string]any) error {
	c, err := q.GetBindingVaultConnection(ctx, b.ID)
	if err != nil {
		return fmt.Errorf("read the connection of the binding's vault: %w", err)
	}
	ref := vaultcreds.EntraRef(c.TenantID)
	if c.KeyVaultConnectionID != nil {
		ref = vaultcreds.KeyVaultRef(*c.KeyVaultConnectionID)
	}
	d["vaultConnectionKind"], d["vaultConnectionId"] = string(ref.Kind), ref.ID.String()
	d["vaultConnectionEntraTenantId"], d["vaultConnection"] = c.TenantID.String(), c.DisplayName
	return nil
}

// settingsDetails are a binding's settings as it's stored now, as the audit
// log records a change to them. Its Team sees them, so they name the
// Registered vault it's on, if it's on one, and its vault's connection only
// as connectionDetails does.
func settingsDetails(ctx context.Context, q *dbq.Queries, m tenancy.Membership, b dbq.RotationBinding) (map[string]any, error) {
	d := map[string]any{
		"vaultUri":           b.VaultUri,
		"keyVaultSecretName": b.KeyVaultSecretName,
		"overrides":          overridesOf(b.LifetimeDays, b.RotationThresholdDays, b.HeadsUpOffsetDays, b.DeletionWarningOffsetDays),
		"extraRecipients":    b.ExtraRecipients,
	}
	if err := boundVaultDetails(ctx, q, m.OrgID, b, d); err != nil {
		return nil, err
	}
	return d, connectionDetails(ctx, q, b, d)
}

func (s *Service) inTx(ctx context.Context, fn func(tx pgx.Tx, q *dbq.Queries) error) error {
	return inTx(ctx, s.pool, s.q, fn)
}

// inOrgTx runs fn in a transaction that locks the Organization for key
// share first, as lockOutcome does: fn locks an attempt's, an orphan's or a
// client secret's row, then records. Removing an Entra tenant locks the
// Organization for update first, then cascades down to those rows; the
// other way round, the two could deadlock. If the Organization is gone, fn
// still runs, and finds the rows it looks for gone.
func (r *Rotator) inOrgTx(ctx context.Context, orgID uuid.UUID, fn func(tx pgx.Tx, q *dbq.Queries) error) error {
	return inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := q.LockOrganizationForKeyShare(ctx, orgID); err != nil {
			return fmt.Errorf("lock the Organization: %w", err)
		}
		return fn(tx, q)
	})
}

// inAppTx runs fn in a transaction that locks the app registration for key
// share first: fn locks a binding's row, then its attempt's. Removing an
// Entra tenant locks the app registration, then cascades to its bindings and
// its attempts in the order of the foreign keys' trigger names, which
// Postgres names after their OIDs, as text, so either may come first. With
// the app registration locked first, one waits for the other. It needs no
// lock on the Organization, so a rotation doesn't wait out an Organization
// admin's change. If the app registration is gone, fn still runs, and finds
// the rows it looks for gone.
func (r *Rotator) inAppTx(ctx context.Context, appID uuid.UUID, fn func(tx pgx.Tx, q *dbq.Queries) error) error {
	return inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := q.LockAppRegistrationForKeyShare(ctx, appID); err != nil {
			return fmt.Errorf("lock the app registration: %w", err)
		}
		return fn(tx, q)
	})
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

func isUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}
