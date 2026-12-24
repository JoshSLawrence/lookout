package selfrotation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rescue"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// Timing. Failures follow the same rules as Rotation bindings'.
const (
	// MaxFailures is how many rotations may fail in a row before
	// Organization admins hear about it (bindings.MaxFailures).
	MaxFailures = bindings.MaxFailures
	// FailingWithin makes the first failure count as repeated once the
	// stored client secret expires within it (bindings.FailingWithin).
	FailingWithin = bindings.FailingWithin
	// RetryFailingEvery is how often Lookout tries again once rotations
	// keep failing (bindings.RetryFailingEvery).
	RetryFailingEvery = bindings.RetryFailingEvery
	// RotateTimeout bounds one rotation, including waiting for Entra to
	// accept the new client secret.
	RotateTimeout = 5 * time.Minute
	// LeaseTimeout is how long a rotation's lease lasts.
	LeaseTimeout = 2 * RotateTimeout
	// CheckTimeout bounds one look at a connection's client secret and the
	// rotation it may go on to, from the job's start: a minute to look, and
	// RotateTimeout for the rotation, which has less if the look took longer.
	CheckTimeout = time.Minute + RotateTimeout
	// removeTimeout bounds removing a client secret from Entra (remove), on a
	// context of its own.
	removeTimeout = time.Minute
	// outcomeTimeout bounds recording what came of a rotation (succeed, fail,
	// endLease), on a context of its own.
	outcomeTimeout = time.Minute
	// orphansTimeout bounds finding, and removing, a client secret that
	// Graph may have created without saying so, and recording that
	// (findOrphans), on a context of its own.
	orphansTimeout = time.Minute
	// orphanRecordTimeout is the part of orphansTimeout kept for recording
	// what came of the removal, which the removal can't use.
	orphanRecordTimeout = 10 * time.Second
	// RotateTail is the longest a look goes on after its own deadline. That's
	// a rotation whose time runs out as it records that it succeeded, and
	// finds the connection changed meanwhile: it removes the client secret it
	// created and ends its lease, each on a context of its own, as the
	// recording was. Every other way a look ends takes at most two of those
	// steps, or finding orphaned client secrets and removing them
	// (findOrphans, orphansTimeout in all) and recording the failure.
	RotateTail = outcomeTimeout + removeTimeout + outcomeTimeout
	// JobTimeout is the timeout of a look's job: CheckTimeout, then
	// RotateTail, and rescue.Margin, so that River doesn't rescue a look that's
	// still running (worker.RescueStuckJobsAfter). What the job does ends
	// within CheckTimeout and RotateTail of its start, before the lease its
	// rotation takes during the job expires (LeaseTimeout), so no other
	// rotation takes the lease over while this one still records.
	JobTimeout = CheckTimeout + RotateTail + rescue.Margin
	// VerifyFor is how long a rotation keeps asking Entra for a token with
	// the new client secret, until it gets one: a new client secret can take a
	// while to work everywhere in Entra.
	VerifyFor = 2 * time.Minute
	// VerifyEvery is how long it waits after a refused ask.
	VerifyEvery = 10 * time.Second
	// RemindUnknownEvery is how often Organization admins are reminded that
	// Lookout can't tell when a connection's client secret expires.
	RemindUnknownEvery = 7 * 24 * time.Hour
	// UnsureFor is how long looks at a connection's client secret may keep
	// failing in a way that may pass, such as a timeout or throttling,
	// before Lookout counts it as unseen and tells Organization admins.
	UnsureFor = 24 * time.Hour
	// CheckEvery is how often the worker looks at each connection.
	CheckEvery = 15 * time.Minute
	// ScheduleInterval is how often the scheduler looks for connections
	// due a look.
	ScheduleInterval = time.Minute
	// startSkew is how long after its client secret was saved a client
	// secret may start and still be the one saved: clocks differ.
	startSkew = 5 * time.Minute
	// orphanReads is how often a rotation whose addPassword answer was lost
	// reads the app registration looking for the client secret.
	orphanReads = 3
	// removeAttempts is how often a failed rotation tries to remove the
	// client secret it created: Graph may not have seen it yet.
	removeAttempts = 4
	maxErrorLength = 2000
)

// Outcome is what a look at a connection did.
type Outcome string

// Outcomes.
const (
	// OutcomeChecked means no rotation was due, or Lookout can't or may not
	// rotate it now.
	OutcomeChecked Outcome = "checked"
	// OutcomeSkipped means another rotation was in progress, the
	// connection changed or is gone, or the Entra tenant of its app
	// registration hasn't finished its first sync.
	OutcomeSkipped Outcome = "skipped"
	OutcomeRotated Outcome = "rotated"
	OutcomeFailed  Outcome = "failed"
	// OutcomeInterrupted means the worker's stop cut the rotation off, which
	// is no failure: it removed the new client secret, if it had created one,
	// and ended its lease, and the job runs again (ErrInterrupted).
	OutcomeInterrupted Outcome = "interrupted"
)

// ErrInterrupted is what a rotation that the worker's stop cut off returns
// (OutcomeInterrupted).
var ErrInterrupted = errors.New("the self-rotation was stopped as the worker stopped, before it finished")

// interruptTimeout bounds removing the new client secret of a rotation that the
// worker's stop cut off, and ending its lease: within the 30 seconds a stopping
// worker gives the jobs it has cancelled to return (worker.TidyUpTimeout).
const interruptTimeout = 15 * time.Second

// RotationError is a failed rotation. Message says what failed and what to
// do; it's what the self-rotation records and the Self-rotation failed email
// says. It never holds a value.
type RotationError struct {
	Message string
	Err     error
	// Failing is whether rotations have now failed repeatedly.
	Failing bool
}

func (e *RotationError) Error() string { return e.Message + " (" + e.Err.Error() + ")" }

func (e *RotationError) Unwrap() error { return e.Err }

// Recorder records notification events in a transaction. *notify.Recorder
// implements it.
type Recorder interface {
	Record(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, e notify.Event) (uuid.UUID, error)
}

var _ Recorder = (*notify.Recorder)(nil)

// Rotator looks after connections' client secrets, for the worker.
type Rotator struct {
	pool  *pgxpool.Pool
	q     *dbq.Queries
	keys  *secretbox.Keyring
	graph azure.Graph
	// checkVaultToken checks that Entra gives c a token for Key Vault. It's
	// all a self-rotation does with Key Vault: it calls no vault.
	checkVaultToken func(ctx context.Context, c azure.Credentials) error
	recorder        Recorder
	// jobs, if set, asks for checks of the vaults of a Key Vault connection.
	jobs     *river.Client[pgx.Tx]
	baseURL  string
	log      *slog.Logger
	outcomes *prometheus.CounterVec
	// Now is the clock; tests replace it.
	Now func() time.Time
	// VerifyFor, VerifyEvery and RemoveWait are how long a
	// rotation waits for Entra; tests shorten them.
	VerifyFor, VerifyEvery, RemoveWait time.Duration
	// OrphansFor is how long a look for a client secret that Graph may have
	// created without saying so may take, removing it included, and
	// OrphanRecordFor how much of that is kept for recording what came of
	// the removal (findOrphans): by default orphansTimeout and
	// orphanRecordTimeout. Tests shorten them.
	OrphansFor, OrphanRecordFor time.Duration
}

// RotatorOptions configure a Rotator.
type RotatorOptions struct {
	Keys  *secretbox.Keyring
	Graph azure.Graph
	// KeyVault gets the tokens that check a Key Vault connection's new client
	// secret.
	KeyVault azure.KeyVault
	// Recorder records Rotated, Self-rotation failed, Expiry warning and expiry
	// unknown events.
	Recorder Recorder
	// Jobs, if set, asks for a health check of the Registered vaults that were
	// failing for want of a token from a Key Vault connection it rotates.
	Jobs *river.Client[pgx.Tx]
	// PublicBaseURL is LOOKOUT_PUBLIC_BASE_URL, which emails link under.
	PublicBaseURL string
	// Metrics, if set, receives lookout_self_rotations_total.
	Metrics prometheus.Registerer
	Log     *slog.Logger
}

// NewRotator returns a Rotator.
func NewRotator(pool *pgxpool.Pool, o RotatorOptions) (*Rotator, error) {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.KeyVault == nil {
		return nil, errors.New("a self-rotator needs a KeyVault, to check Key Vault connections' new client secrets with")
	}
	r := &Rotator{
		pool: pool, q: dbq.New(pool), keys: o.Keys, graph: o.Graph, recorder: o.Recorder, jobs: o.Jobs, baseURL: o.PublicBaseURL, log: o.Log,
		checkVaultToken: func(ctx context.Context, c azure.Credentials) error { return o.KeyVault.Tenant(c).CheckToken(ctx) },
		Now:             time.Now, VerifyFor: VerifyFor, VerifyEvery: VerifyEvery, RemoveWait: 3 * time.Second,
	}
	if o.Metrics != nil {
		r.outcomes = prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "lookout_self_rotations_total",
			Help: "Rotations of connection client secrets (self-rotation), by connection (entra, mail or key_vault) and outcome (rotated or failed).",
		}, []string{"connection", "outcome"})
		if err := o.Metrics.Register(r.outcomes); err != nil {
			return nil, fmt.Errorf("register self-rotation metrics: %w", err)
		}
	}
	return r, nil
}

// target is everything a look at one connection needs.
type target struct {
	row              dbq.ConnectionSelfRotation
	orgName, orgSlug string
	connection       Connection
	// tenantID and clientID are the connection's; version and ciphertext
	// its sealed client secret; savedAt when an Organization admin last
	// saved one.
	tenantID, clientID uuid.UUID
	version            int32
	ciphertext         []byte
	savedAt            time.Time
	entraTenantName    string
	// keyVaultName is a Key Vault connection's display name.
	keyVaultName string
	writer       *dbq.EntraTenant
	app          *dbq.AppRegistrationView
	secrets      []dbq.ClientSecretView
	// settingsPath is the connection's page, under the Organization's, and
	// openLabel its button's label.
	settingsPath, openLabel, label string
}

func (t target) advice() adviceContext {
	c := adviceContext{connection: t.connection, tenantID: t.tenantID, clientID: t.clientID}
	if t.writer != nil {
		c.servicePrincipalID = t.writer.ServicePrincipalID
	}
	return c
}

// load reads the connection behind a self-rotation, the Entra connection
// that writes to its app registration, and that app registration as
// Lookout mirrors it. It returns pgx.ErrNoRows if it's gone.
func (r *Rotator) load(ctx context.Context, id uuid.UUID) (target, error) {
	row, err := r.q.GetSelfRotation(ctx, id)
	if err != nil {
		return target{}, err
	}
	org, err := r.q.GetOrganizationName(ctx, row.OrganizationID)
	if err != nil {
		return target{}, err
	}
	t := target{row: row, orgName: org.Name, orgSlug: org.Slug, connection: Connection(row.Connection)}
	switch t.connection {
	case ConnectionEntra:
		e, err := r.q.GetEntraConnection(ctx, *row.EntraTenantID)
		if err != nil {
			return target{}, err
		}
		t.tenantID, t.clientID, t.version, t.ciphertext, t.savedAt = e.TenantID, e.ClientID, e.ClientSecretKeyVersion, e.ClientSecretCiphertext, e.ClientSecretSetAt
		t.writer, t.entraTenantName = &e, e.DisplayName
		t.label = "the Entra connection of " + e.DisplayName
		// Its page is its Entra tenant's.
		t.settingsPath, t.openLabel = "/entra-tenants/"+e.TenantID.String(), "Open the Entra connection"
	case ConnectionMail:
		m, err := r.q.GetMailConnectionByOrganization(ctx, row.OrganizationID)
		if err != nil {
			return target{}, err
		}
		t.tenantID, t.clientID, t.version, t.ciphertext, t.savedAt = m.TenantID, m.ClientID, m.ClientSecretKeyVersion, m.ClientSecretCiphertext, m.ClientSecretSetAt
		t.label = "the Mail connection"
		// It has no page of its own: it's on the Email page.
		t.settingsPath, t.openLabel = "/email", "Open the Mail connection"
		if err := r.loadWriter(ctx, &t); err != nil {
			return target{}, err
		}
	case ConnectionKeyVault:
		k, err := r.q.GetKeyVaultConnection(ctx, dbq.GetKeyVaultConnectionParams{OrganizationID: row.OrganizationID, ID: *row.KeyVaultConnectionID})
		if err != nil {
			return target{}, err
		}
		t.tenantID, t.clientID, t.version, t.ciphertext, t.savedAt = k.TenantID, k.ClientID, k.ClientSecretKeyVersion, k.ClientSecretCiphertext, k.ClientSecretSetAt
		t.keyVaultName = k.DisplayName
		t.label = "the Key Vault connection " + k.DisplayName
		t.settingsPath, t.openLabel = "/key-vaults/connections/"+k.ID.String(), "Open the Key Vault connection"
		if err := r.loadWriter(ctx, &t); err != nil {
			return target{}, err
		}
	default:
		return target{}, fmt.Errorf("unknown connection %q", row.Connection)
	}
	if t.writer == nil {
		return t, nil
	}
	app, err := r.q.FindConnectionAppRegistration(ctx, dbq.FindConnectionAppRegistrationParams{
		OrganizationID: row.OrganizationID, TenantID: t.tenantID, ClientID: t.clientID,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return t, nil
	case err != nil:
		return target{}, err
	}
	t.app = &app
	if t.secrets, err = r.q.ListClientSecretsOf(ctx, []uuid.UUID{app.ID}); err != nil {
		return target{}, err
	}
	return t, nil
}

// loadWriter reads the Entra connection of the connection's Entra tenant, if
// it's registered to the same Organization. Another Organization's never
// writes for this one.
func (r *Rotator) loadWriter(ctx context.Context, t *target) error {
	e, err := r.q.GetEntraTenant(ctx, dbq.GetEntraTenantParams{OrganizationID: t.row.OrganizationID, TenantID: t.tenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	t.writer, t.entraTenantName = &e, e.DisplayName
	return nil
}

// open opens a client secret sealed for the connection.
func (t target) open(keys *secretbox.Keyring, version int32, ciphertext []byte) (logging.Secret, error) {
	switch t.connection {
	case ConnectionMail:
		return mailconn.OpenClientSecret(keys, t.row.OrganizationID, version, ciphertext)
	case ConnectionKeyVault:
		return kvconn.OpenClientSecret(keys, *t.row.KeyVaultConnectionID, version, ciphertext)
	}
	return entra.OpenClientSecret(keys, t.tenantID, version, ciphertext)
}

// seal seals a client secret for the connection.
func (t target) seal(keys *secretbox.Keyring, secret logging.Secret) (int32, []byte, error) {
	switch t.connection {
	case ConnectionMail:
		return mailconn.SealClientSecret(keys, t.row.OrganizationID, secret)
	case ConnectionKeyVault:
		return kvconn.SealClientSecret(keys, *t.row.KeyVaultConnectionID, secret)
	}
	return entra.SealClientSecret(keys, t.tenantID, secret)
}

// awaitingFirstSync reports whether the Entra tenant of the connection's
// app registration hasn't finished its first sync, so Lookout doesn't
// mirror the app registration yet. That says nothing about whether
// Lookout can rotate it. Once a sync has failed, it isn't waiting any
// more: a look says what stops Lookout instead.
func (t target) awaitingFirstSync() bool {
	return t.writer != nil && t.app == nil && t.writer.LastSyncSucceededAt == nil && t.writer.LastSyncError == nil
}

// blocked says why Lookout can't create client secrets on the connection's
// app registration now, or nil if it can.
func (t target) blocked() *Blocked {
	b := func(x Blocked) *Blocked { return &x }
	switch {
	case t.writer == nil:
		return b(BlockedNoEntraConnection)
	case t.app == nil:
		return b(BlockedNotMirrored)
	case t.app.DeletedInEntraAt != nil:
		return b(BlockedDeletedInEntra)
	}
	mode := ""
	if t.writer.WriteMode != nil {
		mode = *t.writer.WriteMode
	}
	switch azure.WriteMode(mode) {
	case azure.WriteModeTenantWide:
		return nil
	case azure.WriteModeOwnedOnly:
		if t.app.LookoutIsOwner {
			return nil
		}
		return b(BlockedNotOwner)
	case azure.WriteModeReadOnly:
		return b(BlockedReadOnly)
	case azure.WriteModeInsufficient:
		return b(BlockedInsufficient)
	}
	return b(BlockedWriteModeUnknown)
}

// candidate is a client secret that may be the stored one, from the
// mirror or read live from Graph.
type candidate struct {
	KeyID      uuid.UUID
	Hint       *string
	Start, End *time.Time
}

func mirrored(secrets []dbq.ClientSecretView) []candidate {
	out := make([]candidate, len(secrets))
	for i, s := range secrets {
		out[i] = candidate{KeyID: s.KeyID, Hint: s.Hint, Start: s.StartAt, End: s.EndAt}
	}
	return out
}

func live(secrets []azure.ClientSecret) []candidate {
	out := make([]candidate, len(secrets))
	for i, s := range secrets {
		out[i] = candidate{KeyID: s.KeyID, Hint: s.Hint, Start: s.Start, End: s.End}
	}
	return out
}

// match works out which of the app registration's client secrets is the
// stored one, whose value is value: the one whose hint, the first three
// characters Entra shows, is the value's, leaving out those Lookout tracks
// as superseded and those that started after the value was saved. It
// returns ExpiryAmbiguous if several match, with the soonest of their
// expiries, and ExpiryNotFound if none does.
func match(value string, secrets []candidate, savedAt time.Time, superseded []uuid.UUID) (*candidate, string, *time.Time) {
	if utf8.RuneCountInString(value) < 3 {
		return nil, ExpiryNotFound, nil
	}
	hint := string([]rune(value)[:3])
	var found []candidate
	for _, s := range secrets {
		if s.Hint == nil || *s.Hint != hint || slices.Contains(superseded, s.KeyID) {
			continue
		}
		if s.Start != nil && s.Start.After(savedAt.Add(startSkew)) {
			continue
		}
		found = append(found, s)
	}
	switch len(found) {
	case 0:
		return nil, ExpiryNotFound, nil
	case 1:
		return &found[0], ExpiryKnown, nil
	}
	var soonest *time.Time
	for _, f := range found {
		if f.End != nil && (soonest == nil || f.End.Before(*soonest)) {
			soonest = f.End
		}
	}
	return nil, ExpiryAmbiguous, soonest
}

// sight is whether Lookout can see a connection's client secrets.
type sight int

const (
	// seen means Lookout read them.
	seen sight = iota
	// unseen means Lookout can't see them: no Entra connection of the
	// Entra tenant may read app registrations, or Graph definitely refused.
	unseen
	// unsure means Graph failed in a way that may pass, such as a timeout,
	// throttling or a server error, so Lookout can't tell this time.
	unsure
)

// candidates are the client secrets of the connection's app registration:
// from the mirror, if a sync has run since the stored one was saved, and
// otherwise read live through the Entra connection of its Entra tenant, if
// it may read app registrations. It reports whether Lookout saw them and,
// if it's unsure, Graph's error.
func (r *Rotator) candidates(ctx context.Context, log *slog.Logger, t target, since time.Time) ([]candidate, sight, error) {
	if t.app != nil && t.writer.LastSyncSucceededAt != nil && t.writer.LastSyncSucceededAt.After(since) {
		return mirrored(t.secrets), seen, nil
	}
	if t.writer == nil || (t.writer.WriteMode != nil && *t.writer.WriteMode == string(azure.WriteModeInsufficient)) {
		return nil, unseen, nil
	}
	creds, err := entra.OpenCredentials(r.q, r.keys, t.writer.TenantID, t.writer.ClientID, t.writer.ClientSecretKeyVersion, t.writer.ClientSecretCiphertext)
	if err != nil {
		log.WarnContext(ctx, "couldn't open the Entra connection to read the connection's app registration", "error", err)
		return nil, unseen, nil
	}
	app, err := r.graph.Tenant(creds).ApplicationByAppID(ctx, t.clientID)
	if errors.Is(err, azure.ErrNotFound) {
		return nil, seen, nil
	}
	if err != nil && azure.Temporary(err) {
		log.WarnContext(ctx, "couldn't read the connection's app registration this time", "error", err)
		return nil, unsure, err
	}
	if err != nil {
		log.WarnContext(ctx, "Graph refused to read the connection's app registration", "error", err)
		return nil, unseen, nil
	}
	return live(app.ClientSecrets), seen, nil
}

// Check looks at one connection's client secret, as the CheckArgs job
// does:
//
//  1. It works out which of the app registration's client secrets is the
//     stored one, if it doesn't know, and so when it expires: from the
//     mirror, or read live through the Entra connection of its Entra
//     tenant. If it can't tell, it tells Organization admins
//     (noticeExpiryUnknown). A Graph failure that may pass, such as a
//     timeout, throttling or a server error, changes nothing and tells
//     nobody: only a definite answer makes it unseen, or such failures in
//     a row for UnsureFor, which a definite answer starts counting again.
//  2. It removes the client secrets self-rotation superseded that have
//     expired.
//  3. If self-rotation is on, Lookout can write to the app registration,
//     and the stored client secret expires within the Organization default
//     rotation threshold, or force is set, it rotates it (rotate). If
//     Lookout won't rotate it, it sends Organization admins Expiry warnings
//     at the Organization-default offsets instead (warn), removes a client
//     secret a rotation left pending if self-rotation was turned off, and
//     reports Self-rotation failed if it can't remove one (stuck).
//
// If an api that doesn't know self-rotation saved a new client secret, it first
// starts afresh with that one (startAfresh).
//
// Until the Entra tenant of the connection's app registration finishes
// its first sync, it does none of this: it records that it's not checked
// yet, and the first sync queues another look (QueueAfterSync).
//
// It returns a *RotationError if a rotation failed, so the job retries.
func (r *Rotator) Check(ctx context.Context, id uuid.UUID, force bool) (Outcome, error) {
	t, err := r.load(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return OutcomeSkipped, nil
	}
	if err != nil {
		return OutcomeSkipped, fmt.Errorf("read the connection: %w", err)
	}
	log := r.log.With("organization_id", t.row.OrganizationID, "connection", t.connection, "tenant_id", t.tenantID, "self_rotation_id", t.row.ID)
	if t.savedUnnoticed() {
		return r.startAfresh(ctx, log, t)
	}
	if t.awaitingFirstSync() {
		// Nothing to go on yet: it's not checked, rather than blocked. The
		// first sync queues a look (QueueAfterSync), and until then the
		// scheduler keeps it due.
		if _, err := r.q.RecordSelfRotationAwaitingSync(ctx, dbq.RecordSelfRotationAwaitingSyncParams{ID: t.row.ID, Generation: t.row.Generation}); err != nil {
			return OutcomeSkipped, fmt.Errorf("record the check: %w", err)
		}
		log.DebugContext(ctx, "the Entra tenant hasn't finished its first sync: looking again once it has")
		return OutcomeSkipped, nil
	}
	now := r.Now().UTC()
	d, err := tenancy.LoadDefaults(ctx, r.q, t.row.OrganizationID)
	if err != nil {
		return OutcomeSkipped, err
	}
	superseded, err := r.q.ListSupersededConnectionSecretsOf(ctx, t.row.ID)
	if err != nil {
		return OutcomeSkipped, fmt.Errorf("list superseded client secrets: %w", err)
	}

	// 1. Which client secret is the stored one?
	keyID, endAt, status := t.row.KeyID, t.row.EndAt, t.row.ExpiryStatus
	unsureSince, byOutage := t.row.ExpiryUnsureSince, t.row.ExpiryUnseenByOutage
	unsureExpiry := false
	var outage error
	if status == ExpiryKnown && keyID != nil && t.app != nil && !slices.ContainsFunc(t.secrets, func(s dbq.ClientSecretView) bool { return s.KeyID == *keyID }) {
		// It's gone from Entra: look again.
		status = ExpiryUnchecked
	}
	if status != ExpiryKnown {
		value, err := t.open(r.keys, t.version, t.ciphertext)
		if err != nil {
			log.WarnContext(ctx, "couldn't open the connection's client secret to match it", "error", err)
		} else {
			since := t.savedAt
			if t.row.LastRotatedAt != nil && t.row.LastRotatedAt.After(since) {
				since = *t.row.LastRotatedAt
			}
			keys := make([]uuid.UUID, len(superseded))
			for i, s := range superseded {
				keys[i] = s.KeyID
			}
			switch secrets, sees, err := r.candidates(ctx, log, t, since); sees {
			case seen:
				found, st, soonest := match(value.Reveal(), secrets, since, keys)
				keyID, endAt, status, unsureSince, byOutage = nil, soonest, st, nil, false
				if found != nil {
					keyID, endAt = &found.KeyID, found.End
				}
			case unseen:
				keyID, endAt, status, unsureSince, byOutage = nil, nil, ExpiryUnseen, nil, false
			case unsure:
				if unsureSince == nil {
					unsureSince = &now
				}
				if now.Sub(*unsureSince) < UnsureFor {
					// A Graph failure that may pass says nothing about the
					// credential: keep what Lookout knew, and tell nobody.
					keyID, endAt, status = t.row.KeyID, t.row.EndAt, t.row.ExpiryStatus
					unsureExpiry = true
				} else {
					// It has kept failing for too long to wait any more.
					log.WarnContext(ctx, "reading the connection's app registration has failed for too long: counting it as unseen", "unsure_since", *unsureSince)
					keyID, endAt, status, byOutage, outage = nil, nil, ExpiryUnseen, true, err
				}
			}
		}
	} else {
		// Lookout knows it without reading the app registration: any run
		// of failures is over.
		unsureSince, byOutage = nil, false
	}
	blocked := t.blocked()
	n, err := r.q.RecordSelfRotationCheck(ctx, dbq.RecordSelfRotationCheckParams{
		ID: t.row.ID, Generation: t.row.Generation, KeyID: keyID, EndAt: endAt, ExpiryStatus: status, Blocked: (*string)(blocked),
		ExpiryUnsureSince: unsureSince, ExpiryUnseenByOutage: byOutage,
	})
	if err != nil {
		return OutcomeSkipped, fmt.Errorf("record the check: %w", err)
	}
	if n == 0 {
		// The client secret changed meanwhile; the next look starts afresh.
		return OutcomeSkipped, nil
	}
	t.row.KeyID, t.row.EndAt, t.row.ExpiryStatus, t.row.Blocked = keyID, endAt, status, (*string)(blocked)
	t.row.ExpiryUnsureSince, t.row.ExpiryUnseenByOutage = unsureSince, byOutage
	if !unsureExpiry {
		if err := r.noticeExpiryUnknown(ctx, t, outage); err != nil {
			return OutcomeSkipped, err
		}
	}

	// 2. Clean up.
	r.cleanUp(ctx, log, t, superseded, now)

	// 3. Rotate, or warn. Whenever Lookout won't rotate, it warns.
	reason, off := "", false
	switch {
	case blocked != nil:
		reason = blocked.advice(t.advice())
	case !t.row.Enabled:
		off = true
		// The email says to turn it on, or enter a new client secret, first.
		reason = "Self-rotation is off for this connection, so Lookout won't replace the client secret on its own."
	}
	if t.row.PendingKeyID != nil && reason != "" {
		if blocked == nil {
			// Turned off mid-rotation: the new client secret goes, unused.
			r.dropPending(ctx, log, t)
		} else if err := r.stuck(ctx, t, *blocked); err != nil {
			return OutcomeSkipped, err
		}
	}
	if reason == "" && status == ExpiryAmbiguous && !force {
		reason = "Lookout only rotates a client secret it can tell apart. Enter a new client secret for the connection in Lookout, or remove the client secrets it no longer uses in Entra."
	}
	if reason != "" {
		return OutcomeChecked, r.warn(ctx, t, d.Defaults, now, reason, off)
	}
	threshold := d.RotationThreshold.Days
	due := force || t.row.PendingKeyID != nil ||
		(status == ExpiryKnown && endAt != nil && !endAt.After(now.AddDate(0, 0, threshold)))
	if !due {
		return OutcomeChecked, nil
	}
	if !force && t.row.FailingSince != nil && t.row.LastAttemptAt != nil && t.row.LastAttemptAt.After(now.Add(-RetryFailingEvery)) {
		return OutcomeChecked, nil
	}
	return r.rotate(ctx, log, t, d.Defaults, now)
}

// noticeExpiryUnknown tells Organization admins when Lookout can't tell
// which client secret is the stored one: once if several match, since
// Expiry warnings then cover the soonest of them, and every
// RemindUnknownEvery if none matches or Lookout can't see them. It forgets
// it told them once it can tell. outage is Graph's error if reading the
// app registration has kept failing for UnsureFor, and the notice says
// what to do about it.
func (r *Rotator) noticeExpiryUnknown(ctx context.Context, t target, outage error) error {
	unknown := t.row.ExpiryStatus == ExpiryAmbiguous || t.row.ExpiryStatus == ExpiryNotFound || t.row.ExpiryStatus == ExpiryUnseen
	if !unknown {
		if t.row.ExpiryUnknownNotifiedAt != nil {
			if err := r.q.ClearExpiryUnknownNotified(ctx, dbq.ClearExpiryUnknownNotifiedParams{ID: t.row.ID, Generation: t.row.Generation}); err != nil {
				return fmt.Errorf("record the expiry is known: %w", err)
			}
		}
		return nil
	}
	params := dbq.RecordExpiryUnknownNotifiedParams{ID: t.row.ID, Generation: t.row.Generation}
	if t.row.ExpiryStatus != ExpiryAmbiguous {
		every := int32(RemindUnknownEvery / time.Second)
		params.RenotifySecs = &every
	}
	reason := expiryAdvice(t.row.ExpiryStatus, outage != nil, t.advice())
	if outage != nil {
		reason += " " + azure.Advice(outage)
	}
	return r.inOrgTx(ctx, t.row.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
		n, err := q.RecordExpiryUnknownNotified(ctx, params)
		if err != nil || n == 0 {
			return err
		}
		_, err = r.recorder.Record(ctx, tx, t.row.OrganizationID, notify.Event{
			Kind: notify.KindConnectionExpiryUnknown, OrganizationAdmins: true,
			Data: notify.ConnectionExpiryUnknownData{ConnectionData: r.connectionData(t), Reason: reason},
		})
		return err
	})
}

// warn sends Organization admins an Expiry warning about the stored client
// secret, which Lookout won't rotate for reason, at the smallest
// Organization-default offset it's within that hasn't had one yet, or once
// it has expired. If several client secrets may be the stored one, it warns
// about the soonest of them to expire, and says so. If Lookout doesn't know
// when it expires, noticeExpiryUnknown reminds Organization admins instead.
// off means that it's because an Organization admin turned self-rotation off.
func (r *Rotator) warn(ctx context.Context, t target, d rotationpolicy.Defaults, now time.Time, reason string, off bool) error {
	if (t.row.ExpiryStatus != ExpiryKnown && t.row.ExpiryStatus != ExpiryAmbiguous) || t.row.EndAt == nil {
		return nil
	}
	if t.row.ExpiryStatus == ExpiryAmbiguous {
		reason = "Several of the app registration's client secrets start with the same characters as the stored one, so Lookout can't tell which it is: " +
			"this warning is about the soonest of them to expire. " + reason
	}
	end := *t.row.EndAt
	offset := -1
	if !end.After(now) {
		offset = 0
	} else {
		for _, o := range d.UnmanagedExpiryWarningOffsets.Days {
			if !end.After(now.AddDate(0, 0, o)) && (offset < 0 || o < offset) {
				offset = o
			}
		}
	}
	if offset < 0 || (t.row.ExpiryWarnedOffset != nil && int(*t.row.ExpiryWarnedOffset) <= offset) {
		return nil
	}
	if offset > math.MaxInt32 {
		return fmt.Errorf("expiry warning offset %d is out of range", offset)
	}
	days := int32(offset)
	return r.inOrgTx(ctx, t.row.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
		n, err := q.RecordExpiryWarned(ctx, dbq.RecordExpiryWarnedParams{ID: t.row.ID, Generation: t.row.Generation, OffsetDays: days})
		if err != nil || n == 0 {
			return err
		}
		_, err = r.recorder.Record(ctx, tx, t.row.OrganizationID, notify.Event{
			Kind: notify.KindConnectionExpiryWarning, OrganizationAdmins: true,
			Data: notify.ConnectionExpiryWarningData{
				ConnectionData: r.connectionData(t), ExpiresAt: end, Expired: offset == 0, Reason: reason, SelfRotationOff: off,
			},
		})
		return err
	})
}

// cleanUp removes each client secret self-rotation superseded that has
// expired from its app registration, through the Entra connection of its
// Entra tenant, and stops tracking it. One that's already gone from Entra
// is only forgotten, once a read of its app registration can be trusted to
// say so. A failure is logged and tried again next time.
func (r *Rotator) cleanUp(ctx context.Context, log *slog.Logger, t target, superseded []dbq.ConnectionSupersededClientSecret, now time.Time) {
	for _, s := range superseded {
		if s.EndAt == nil || s.EndAt.After(now) {
			continue
		}
		log := log.With("key_id", s.KeyID)
		writer, err := r.q.GetEntraConnection(ctx, s.EntraTenantID)
		if err != nil {
			log.WarnContext(ctx, "couldn't read the Entra connection to clean up a superseded connection client secret", "error", err)
			continue
		}
		creds, err := entra.OpenCredentials(r.q, r.keys, writer.TenantID, writer.ClientID, writer.ClientSecretKeyVersion, writer.ClientSecretCiphertext)
		if err != nil {
			log.WarnContext(ctx, "couldn't open the Entra connection to clean up a superseded connection client secret", "error", err)
			continue
		}
		tg := r.graph.Tenant(creds)
		err = tg.RemovePassword(ctx, s.ObjectID, s.KeyID)
		if err != nil {
			// It may be gone already, if it was superseded long enough ago
			// that a read lacking it isn't a replica that lags (#306), as a
			// re-read goes by (entra.RereadGrace): it's superseded after it
			// was created. An app registration that Graph says isn't found
			// counts as gone, unlike for a binding's cleanup
			// (bindings.removeSuperseded): this removes only expired client
			// secrets, so a restore of a deleted app registration brings back
			// none that works, and a removal from one that's gone would never
			// succeed, however often it's tried.
			gone := false
			if !s.SupersededAt.After(now.Add(-entra.RereadGrace)) {
				app, appErr := tg.Application(ctx, s.ObjectID)
				gone = errors.Is(appErr, azure.ErrNotFound) ||
					(appErr == nil && !slices.ContainsFunc(app.ClientSecrets, func(c azure.ClientSecret) bool { return c.KeyID == s.KeyID }))
			}
			if !gone {
				log.WarnContext(ctx, "couldn't remove a superseded connection client secret; trying again later", "error", err)
				continue
			}
		}
		// An Entra tenant's removal locks the Organization before the
		// superseded row and the mirror's, so this does too (inOrgTx).
		err = r.inOrgTx(ctx, t.row.OrganizationID, func(_ pgx.Tx, q *dbq.Queries) error {
			n, err := q.ForgetSupersededConnectionSecret(ctx, dbq.ForgetSupersededConnectionSecretParams{SelfRotationID: s.SelfRotationID, KeyID: s.KeyID})
			if err != nil || n == 0 {
				return err
			}
			if err := q.DeleteMirroredClientSecretByObject(ctx, dbq.DeleteMirroredClientSecretByObjectParams{TenantID: s.EntraTenantID, ObjectID: s.ObjectID, KeyID: s.KeyID}); err != nil {
				return fmt.Errorf("remove the client secret from the mirror: %w", err)
			}
			targetType, targetID := r.auditTarget(t)
			return audit.Record(ctx, q, audit.Entry{
				Organization: &t.row.OrganizationID, Actor: audit.System(), Action: audit.ConnectionCleanedUp,
				TargetType: targetType, TargetID: targetID, Related: auditRelated(t),
				Details: auditDetails(t, map[string]any{"keyId": s.KeyID.String(), "expiredAt": s.EndAt}),
			})
		})
		if err != nil {
			log.WarnContext(ctx, "couldn't record a superseded connection client secret's cleanup", "error", err)
			continue
		}
		log.InfoContext(ctx, "removed a superseded connection client secret")
	}
}

// dropPending removes the client secret a rotation left pending, once
// self-rotation has been turned off, or another client secret was saved
// (startAfresh), instead of switching to it. A
// rotation still holding its lease is left alone: it removes the client
// secret itself when it sees self-rotation is off.
func (r *Rotator) dropPending(ctx context.Context, log *slog.Logger, t target) {
	if t.row.Lease != nil && t.row.StartedAt != nil && t.row.StartedAt.After(time.Now().Add(-LeaseTimeout)) {
		return
	}
	creds, err := entra.OpenCredentials(r.q, r.keys, t.writer.TenantID, t.writer.ClientID, t.writer.ClientSecretKeyVersion, t.writer.ClientSecretCiphertext)
	if err != nil {
		log.WarnContext(ctx, "couldn't open the Entra connection to remove a pending client secret", "error", err)
		return
	}
	if r.remove(ctx, log, r.graph.Tenant(creds), t, *t.row.PendingKeyID) == nil {
		log.InfoContext(ctx, "removed the client secret a rotation had left pending, unused", "key_id", *t.row.PendingKeyID)
	}
}

// savedUnnoticed reports whether an Organization admin has saved a client
// secret for the Key Vault connection that its self-rotation wasn't reset for:
// an api from before self-rotation, still running beside this worker, saved it.
func (t target) savedUnnoticed() bool {
	return t.connection == ConnectionKeyVault && (t.row.ClientSecretSavedAt == nil || !t.row.ClientSecretSavedAt.Equal(t.savedAt))
}

// startAfresh resets the self-rotation of a Key Vault connection whose client
// secret was saved unnoticed, as saving it through an api that knows
// self-rotation does, and leaves it due another look. The one saved wins: a
// new client secret that an interrupted rotation left pending is never switched
// to. It's removed first, if Lookout can write to the app registration;
// otherwise, as when that api resets it, it stays in Entra, unused, until it
// expires. A rotation still holding its lease is left alone: it finds the
// change itself, and the next look starts afresh.
func (r *Rotator) startAfresh(ctx context.Context, log *slog.Logger, t target) (Outcome, error) {
	if t.row.Lease != nil && t.row.StartedAt != nil && t.row.StartedAt.After(time.Now().Add(-LeaseTimeout)) {
		return OutcomeSkipped, nil
	}
	if t.row.PendingKeyID != nil && t.blocked() == nil {
		r.dropPending(ctx, log, t)
	}
	reset := false
	err := r.inOrgTx(ctx, t.row.OrganizationID, func(_ pgx.Tx, q *dbq.Queries) error {
		_, err := q.GetKeyVaultConnectionForUpdate(ctx, dbq.GetKeyVaultConnectionForUpdateParams{
			OrganizationID: t.row.OrganizationID, ID: *t.row.KeyVaultConnectionID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock the Key Vault connection: %w", err)
		}
		locked, err := q.LockSelfRotation(ctx, dbq.LockSelfRotationParams{ID: t.row.ID, LeaseSecs: int32(LeaseTimeout / time.Second)})
		if err != nil {
			return fmt.Errorf("lock the self-rotation: %w", err)
		}
		if locked.LeaseActive || locked.ConnectionSelfRotation.Generation != t.row.Generation {
			return nil
		}
		reset = true
		return q.ResetKeyVaultSelfRotation(ctx, dbq.ResetKeyVaultSelfRotationParams{OrganizationID: t.row.OrganizationID, KeyVaultConnectionID: *t.row.KeyVaultConnectionID})
	})
	if err != nil {
		return OutcomeSkipped, fmt.Errorf("reset the Key Vault connection's self-rotation: %w", err)
	}
	if !reset {
		return OutcomeSkipped, nil
	}
	log.InfoContext(ctx, "a Key Vault connection's client secret was saved without resetting its self-rotation; starting afresh", "pending_key_id", t.row.PendingKeyID)
	return OutcomeSkipped, nil
}

// stuck records, once, that a rotation left a client secret pending that
// Lookout can neither switch to nor remove, because it may no longer write
// to the app registration, and tells Organization admins with
// Self-rotation failed.
func (r *Rotator) stuck(ctx context.Context, t target, b Blocked) error {
	message := b.advice(t.advice()) + fmt.Sprintf(" An interrupted rotation left a new client secret (key ID %s) on the app registration, "+
		"and Lookout can't finish or remove it until it may write there again.", *t.row.PendingKeyID)
	if utf8.RuneCountInString(message) > maxErrorLength {
		message = string([]rune(message)[:maxErrorLength])
	}
	return r.inOrgTx(ctx, t.row.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
		n, err := q.RecordSelfRotationStuck(ctx, dbq.RecordSelfRotationStuckParams{ID: t.row.ID, Generation: t.row.Generation, LastError: &message})
		if err != nil || n == 0 {
			return err
		}
		failures := int(t.row.ConsecutiveFailures) + 1
		targetType, targetID := r.auditTarget(t)
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &t.row.OrganizationID, Actor: audit.System(), Action: audit.ConnectionRotationFailed,
			TargetType: targetType, TargetID: targetID, Related: auditRelated(t),
			Details: auditDetails(t, map[string]any{"error": message, "failures": failures, "failing": true}),
		}); err != nil {
			return err
		}
		_, err = r.recorder.Record(ctx, tx, t.row.OrganizationID, notify.Event{
			Kind: notify.KindConnectionRotationFailed, OrganizationAdmins: true,
			Data: notify.ConnectionRotationFailedData{
				ConnectionData: r.connectionData(t), Failures: failures, Error: message, CurrentExpiresAt: knownExpiry(t.row), Stuck: true,
			},
		})
		return err
	})
}

// knownExpiry is when the stored client secret expires, for Self-rotation
// failed to say, or nil unless Lookout knows: if several client secrets
// may be the stored one, EndAt is only the soonest of them.
func knownExpiry(row dbq.ConnectionSelfRotation) *time.Time {
	if row.ExpiryStatus != ExpiryKnown {
		return nil
	}
	return row.EndAt
}

// rotate rotates the connection's client secret:
//
//  1. Under the self-rotation's row lock, it takes its lease.
//  2. It creates a client secret on the connection's app registration with
//     Graph's addPassword, through the writing Entra connection, named
//     "Lookout: self-rotation <date> · <attempt>", recording the attempt
//     first (orphans.DisplayName), and expiring after the Organization
//     default Lifetime. The value stays in memory.
//  3. It seals the value with the master key and stores it as pending.
//  4. It asks Entra for a token with the new client secret, for what the
//     connection reaches, until it has issued one, for up to VerifyFor,
//     since a new one can take a while to work everywhere.
//  5. In one transaction it switches the connection to the new client
//     secret, keeps the old one, sealed, to fall back to for an hour
//     (keepPrevious), tracks it as superseded, mirrors the new one, and emits
//     Rotated.
//
// If the token never comes, it removes the new client secret from Entra,
// keeps the old one, and fails; the job tries again later. A rotation that
// was interrupted after step 3 is finished from step 4 by the next one.
func (r *Rotator) rotate(ctx context.Context, log *slog.Logger, t target, d rotationpolicy.Defaults, now time.Time) (Outcome, error) {
	lease := uuid.New()
	var row dbq.ConnectionSelfRotation
	var try, interrupted *orphans.Attempt
	var policyErr error
	taken := false
	err := inTx(ctx, r.pool, r.q, func(_ pgx.Tx, q *dbq.Queries) error {
		locked, err := q.LockSelfRotation(ctx, dbq.LockSelfRotationParams{ID: t.row.ID, LeaseSecs: int32(LeaseTimeout / time.Second)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock the self-rotation: %w", err)
		}
		row = locked.ConnectionSelfRotation
		if locked.LeaseActive || row.Generation != t.row.Generation {
			return nil
		}
		if row.StartedAt != nil && row.AttemptName != nil && row.AttemptEnd != nil {
			a, err := q.FindAttempt(ctx, dbq.FindAttemptParams{AppRegistrationID: t.app.ID, DisplayName: *row.AttemptName, EndAt: *row.AttemptEnd})
			switch {
			case err == nil && a.ResolvedAt == nil:
				i := orphans.AttemptOf(a)
				interrupted = &i
			case err != nil && !errors.Is(err, pgx.ErrNoRows):
				return fmt.Errorf("read the interrupted rotation's attempt: %w", err)
			}
		}
		// Always the Organization defaults as they are now, as a new Rotation
		// binding of a Team that sets none would start with.
		schedule := d.Schedule()
		err = rotationpolicy.ValidateSchedule(d, rotationpolicy.TeamDefaults{}, schedule, nil, tenantPolicy(*t.writer))
		params := dbq.TakeSelfRotationLeaseParams{ID: row.ID, Lease: &lease}
		if err != nil {
			policyErr = err
		} else {
			// Its display name names this one attempt. It's recorded just
			// before Graph is asked.
			id := uuid.New()
			try = &orphans.Attempt{
				ID:          id,
				DisplayName: orphans.DisplayName("Lookout: self-rotation "+now.Format(time.DateOnly), id),
				End:         now.AddDate(0, 0, schedule.LifetimeDays).Truncate(time.Second),
			}
			params.AttemptName, params.AttemptEnd = &try.DisplayName, &try.End
		}
		if err := q.TakeSelfRotationLease(ctx, params); err != nil {
			return fmt.Errorf("take the self-rotation lease: %w", err)
		}
		taken = true
		return nil
	})
	if err != nil || !taken {
		return OutcomeSkipped, err
	}
	t.row = row

	// The lease is ours: everything from here records its outcome.
	if policyErr != nil {
		return r.fail(ctx, log, t, lease, "The Organization default Lifetime doesn't fit the Entra tenant's policy, so Lookout can't choose when the new client secret expires: "+
			policyErr.Error()+" Change the Organization defaults so it does.", policyErr)
	}
	writerCreds, err := entra.OpenCredentials(r.q, r.keys, t.writer.TenantID, t.writer.ClientID, t.writer.ClientSecretKeyVersion, t.writer.ClientSecretCiphertext)
	if err != nil {
		return r.fail(ctx, log, t, lease, "Lookout can't open the Entra connection's client secret with its master key. Check that "+r.keys.Source()+" lists every key version in use.", err)
	}
	ctx, cancel := context.WithTimeout(ctx, RotateTimeout)
	defer cancel()
	tg := r.graph.Tenant(writerCreds)

	var created azure.ClientSecret
	var value logging.Secret
	if t.row.PendingKeyID != nil {
		// An interrupted rotation stored this one: finish it.
		value, err = t.open(r.keys, *t.row.PendingKeyVersion, t.row.PendingCiphertext)
		if err != nil {
			return r.fail(ctx, log, t, lease, "Lookout can't open the client secret an interrupted rotation stored. Check that "+r.keys.Source()+" lists every key version in use.", err)
		}
		created = azure.ClientSecret{KeyID: *t.row.PendingKeyID, End: t.row.PendingEndAt}
		if i := slices.IndexFunc(t.secrets, func(s dbq.ClientSecretView) bool { return s.KeyID == created.KeyID }); i >= 0 {
			created.DisplayName, created.Hint, created.Start = t.secrets[i].DisplayName, t.secrets[i].Hint, t.secrets[i].StartAt
		}
	} else {
		if interrupted != nil {
			// Its value is lost: it's orphaned.
			r.findOrphans(ctx, log, tg, t, *interrupted, 1)
		}
		// Recorded just before Graph is asked, so whatever it creates is
		// known to be this deployment's, even if its answer is lost, and no
		// rotation that stopped short of Graph leaves one.
		if _, err := r.q.RecordAttempt(ctx, dbq.RecordAttemptParams{
			ID: try.ID, AppRegistrationID: t.app.ID, OrganizationID: t.row.OrganizationID, DisplayName: try.DisplayName, EndAt: try.End,
		}); err != nil {
			return r.fail(ctx, log, t, lease, "Lookout couldn't record the rotation in its database before creating the client secret. It tries again later.", err)
		}
		n, err := tg.AddPassword(ctx, t.app.ObjectID, try.DisplayName, try.End)
		if err != nil {
			message := describeGraph(err, t)
			if !azure.AddPasswordMayHaveActed(err) {
				// Graph created nothing: nothing can be this attempt's.
				if _, err := r.q.ResolveAttempt(ctx, dbq.ResolveAttemptParams{ID: try.ID}); err != nil {
					log.WarnContext(ctx, "couldn't resolve a self-rotation's attempt", "error", err)
				}
			} else {
				switch n, h := r.findOrphans(ctx, log, tg, t, *try, orphanReads); {
				case n > 0 && h == orphans.ReportOnly:
					message += fmt.Sprintf(" Graph had created %d client secret(s) anyway, without saying so. Lookout found them and, as the Organization's Orphan handling is Report only, "+
						"left them in Entra and reported them as orphaned: delete them in Entra, or set Orphan handling to Delete.", n)
				case n > 0:
					message += fmt.Sprintf(" Graph had created %d client secret(s) anyway, without saying so; Lookout found and removed them.", n)
				}
			}
			return r.fail(ctx, log, t, lease, message, err)
		}
		created, value = n.ClientSecret, n.Value
		version, ciphertext, err := t.seal(r.keys, value)
		if err == nil {
			var stored int64
			// Stored, it's tracked, and resolves its attempt in the same
			// transaction.
			err = inTx(ctx, r.pool, r.q, func(_ pgx.Tx, q *dbq.Queries) error {
				var err error
				stored, err = q.StorePendingClientSecret(ctx, dbq.StorePendingClientSecretParams{
					ID: t.row.ID, Lease: &lease, Generation: t.row.Generation,
					KeyID: &created.KeyID, EndAt: created.End, KeyVersion: &version, Ciphertext: ciphertext,
				})
				if err != nil || stored == 0 {
					return err
				}
				resolved, err := q.ResolveAttempt(ctx, dbq.ResolveAttemptParams{ID: try.ID, KeyID: &created.KeyID})
				if err == nil && resolved == 0 {
					return errAttemptClaimed
				}
				return err
			})
			if errors.Is(err, errAttemptClaimed) {
				// A sweep took it for an orphan, and deletes it: it goes no
				// further.
				return r.fail(ctx, log, t, lease, "An orphan sweep took the client secret this rotation had just created for an orphan, so Lookout didn't switch to it. It tries again later.", err)
			}
			if err == nil && stored == 0 {
				// Gone again from Entra, it's no one's orphan.
				if r.remove(ctx, log, tg, t, created.KeyID) == nil {
					if _, err := r.q.ResolveAttempt(ctx, dbq.ResolveAttemptParams{ID: try.ID, KeyID: &created.KeyID}); err != nil {
						log.WarnContext(ctx, "couldn't resolve a self-rotation's attempt", "error", err)
					}
				}
				r.endLease(ctx, log, t, lease)
				log.InfoContext(ctx, "the connection changed while it rotated; removed the client secret it had just created")
				return OutcomeSkipped, nil
			}
		}
		if err != nil {
			message := "Lookout couldn't store the new client secret, so it removed it again. It tries again later."
			removal := r.remove(ctx, log, tg, t, created.KeyID)
			if removal != nil {
				message = fmt.Sprintf("Lookout couldn't store the new client secret, nor remove it again (key ID %s): it stays valid until it expires. Lookout tries again later.", created.KeyID)
			}
			return r.failSaying(ctx, log, t, lease, message, err, saidOf(err, removal))
		}
	}

	// Entra must issue a token for it before Lookout depends on it.
	ended, err := r.verify(ctx, t, value)
	if err != nil && ended == verifyStopped && cutOff(ctx) {
		// The worker's stop cut off the check: it goes, unused, and the next
		// rotation makes another.
		return r.stopped(ctx, log, t, lease, tg, &created.KeyID, err)
	}
	if err != nil {
		why := r.unverified(ended)
		message := why + " Lookout removed it and keeps the current one, and will try again."
		removal := r.remove(ctx, log, tg, t, created.KeyID)
		if removal != nil {
			message = why + " Lookout keeps the current one, and will try again. " +
				fmt.Sprintf("It couldn't remove the new one (key ID %s): it stays valid until it expires.", created.KeyID)
		}
		// A check whose time ran out, or that was stopped, while it asked, before
		// any earlier request had failed, says nothing of Entra: verify then
		// gives the context's error, whichever client asked, and there's
		// nothing to advise.
		var answered *azure.ConnectionError
		cut := !errors.As(err, &answered) && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
		if advice := verifyAdvice(t.connection, azure.ProblemOf(err)); advice != "" && !cut {
			message += " " + advice
		}
		return r.failSaying(ctx, log, t, lease, message, err, saidOf(err, removal))
	}
	return r.succeed(ctx, log, t, lease, tg, created)
}

// verifyAdvice is what to do about a problem that kept Entra from issuing a token
// with a connection's new client secret, if it's one that people can do something
// about. A client secret that Entra refuses isn't: Lookout created it, and nobody
// has it to save.
func verifyAdvice(c Connection, p azure.ConnectionProblem) string {
	switch p {
	case azure.ProblemInvalidSecret, azure.ProblemSecretPropagating, azure.ProblemSecretExpired:
		return ""
	}
	if c == ConnectionKeyVault {
		return p.KeyVaultAdvice()
	}
	return p.Advice()
}

// tenantPolicy is the Entra tenant's passwordLifetime policy, as
// rotationpolicy.Resolve takes it, if Lookout knows one.
func tenantPolicy(t dbq.EntraTenant) rotationpolicy.TenantPolicy {
	p := rotationpolicy.TenantPolicy{EntraTenant: t.DisplayName}
	if t.PasswordLifetimeStatus == string(azure.PasswordLifetimeSet) && t.PasswordLifetimeDays != nil {
		d := int(*t.PasswordLifetimeDays)
		p.MaxPasswordLifetimeDays = &d
	}
	return p
}

// verify asks Entra for a token with the connection's new client secret, for
// Key Vault if it's a Key Vault connection's and otherwise for Microsoft Graph,
// until it has issued one, or VerifyFor has passed.
//
// One is enough. A wrong value never gets a token, so one proves this is a client
// secret of the app registration, and that the tenant ID and client ID are right.
// It doesn't prove that Entra accepts it everywhere, and nor would any number:
// while a new one propagates, refusals are mixed with successes until the last
// (#228), so waiting for several in a row only keeps a connection that's signing
// in from ever switching. What's refused after the switch falls back to the old
// client secret. This check never does: its credentials have no fallback, and
// CheckToken uses none.
//
// Without a token, it says what ended the check, as well as what Entra
// answered last.
func (r *Rotator) verify(ctx context.Context, t target, secret logging.Secret) (verifyEnd, error) {
	// The rotation's own time may run out first, as after a slow look at the
	// connection (CheckTimeout): that's known now, before either does.
	ends := verifyRefused
	if d, ok := ctx.Deadline(); ok && d.Before(time.Now().Add(r.VerifyFor)) {
		ends = verifyOutOfTime
	}
	ctx, cancel := context.WithTimeout(ctx, r.VerifyFor)
	defer cancel()
	c := azure.Credentials{TenantID: t.tenantID, ClientID: t.clientID, ClientSecret: secret}
	check := r.graph.Tenant(c).CheckToken
	if t.connection == ConnectionKeyVault {
		check = func(ctx context.Context) error { return r.checkVaultToken(ctx, c) }
	}
	var refused error
	for {
		err := check(ctx)
		if err == nil {
			return verifyRefused, nil
		}
		switch {
		case ctx.Err() == nil:
			refused = err
		case refused == nil:
			// The check's time ran out, or the rotation was stopped, as it
			// asked: that's all there is to say, whatever the client made of
			// the request it cut off, such as Key Vault's, which calls it
			// unreachable.
			refused = ctx.Err()
		}
		// Otherwise, running out of time while it asks says less than what
		// Entra answered.
		select {
		case <-ctx.Done():
			// Canceled only as the rotation's context was: its own deadline,
			// or the rotation's, ends it with DeadlineExceeded.
			if errors.Is(ctx.Err(), context.Canceled) {
				return verifyStopped, refused
			}
			return ends, refused
		case <-time.After(r.VerifyEvery):
		}
	}
}

// verifyEnd is what ended a check of a new client secret that got no token
// (verify).
type verifyEnd int

const (
	// verifyRefused means Entra issued no token with it within VerifyFor.
	verifyRefused verifyEnd = iota
	// verifyOutOfTime means the rotation's own time ran out first, which says
	// nothing of Entra.
	verifyOutOfTime
	// verifyStopped means the rotation was stopped, as when the worker stops
	// or someone cancels its job.
	verifyStopped
)

// unverified says why a rotation didn't switch to the new client secret, as
// verify said what ended its check.
func (r *Rotator) unverified(ended verifyEnd) string {
	switch ended {
	case verifyStopped:
		// Its job was cancelled; a stop of the worker is no failure (stopped).
		return "The rotation was stopped before Entra had issued a token with the new client secret."
	case verifyOutOfTime:
		return "Lookout ran out of time to check that Entra accepts the new client secret: this rotation's time was up before Entra had issued a token with it, " +
			fmt.Sprintf("and before the %s that Lookout gives it.", r.VerifyFor)
	}
	return fmt.Sprintf("Entra didn't accept the new client secret yet: it issued no token with it within %s.", r.VerifyFor)
}

// findOrphans looks, up to reads times, for the client secret on the
// connection's app registration that attempt a created: the one with its
// exact display name and about its expiry (orphans.Match) that Lookout
// doesn't track, as the sweep counts them, nor another attempt created. If
// several are, it acts on none (orphans.Ambiguous). It's an orphaned
// client secret, whose value Lookout no longer has, and the Organization's
// Orphan handling, which it returns, decides: under Delete it claims it,
// with a's row locked (orphans.Still), removes it and records the deletion
// (orphans.Deleted), returning 1 if it removed it; under Report only it
// leaves it in Entra and reports it once to Organization admins
// (orphans.RecordFound), returning 1 if it found it.
func (r *Rotator) findOrphans(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, t target, a orphans.Attempt, reads int) (int, orphans.Handling) {
	look, record := r.orphansFor()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), look)
	defer cancel()
	// What it records once it has removed the client secret, or couldn't,
	// has the end of the look's time kept for it: the removal can't use it.
	recordCtx := ctx
	ctx, done := context.WithTimeout(recordCtx, look-record)
	defer done()
	handling, err := orphans.HandlingOf(ctx, r.q, t.row.OrganizationID)
	if err != nil {
		log.WarnContext(ctx, "couldn't read the Orphan handling, so didn't look for a self-rotation's orphaned client secret", "error", err)
		return 0, ""
	}
	excluded, err := orphans.Tracked(ctx, r.q, t.app.ID, a.ID)
	if err != nil {
		log.WarnContext(ctx, "couldn't list the tracked client secrets", "error", err)
		return 0, handling
	}
	var found []azure.ClientSecret
	for read := 1; read <= reads; read++ {
		app, err := tg.Application(ctx, t.app.ObjectID)
		if err != nil {
			log.WarnContext(ctx, "couldn't read the app registration to look for a rotation's client secret", "error", err)
			return 0, handling
		}
		if found = orphans.Match(a, app.ClientSecrets, excluded); len(found) > 0 || read == reads {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(r.RemoveWait):
		}
	}
	switch {
	case len(found) == 0:
		return 0, handling
	case len(found) > 1:
		log.WarnContext(ctx, "several client secrets have a self-rotation's display name, so Lookout can't tell which it created, and leaves them all", "client_secrets", len(found))
		if err := r.inOrgTx(ctx, t.row.OrganizationID, func(_ pgx.Tx, q *dbq.Queries) error {
			return orphans.Ambiguous(ctx, q, a.ID, r.orphan(t, found[0]), found)
		}); err != nil {
			log.WarnContext(ctx, "couldn't record an ambiguous attempt", "error", err)
		}
		return 0, handling
	}
	s := found[0]
	o := r.orphan(t, s)
	acting := false
	err = r.inOrgTx(ctx, t.row.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
		ok, err := orphans.Still(ctx, q, t.app.ID, a.ID, s.KeyID)
		if err != nil || !ok {
			return err
		}
		acting = true
		if handling == orphans.ReportOnly {
			return orphans.RecordFound(ctx, tx, q, r.recorder, a.ID, o, handling)
		}
		// Claimed: no rotation can track it as its attempt's meanwhile.
		_, err = q.ResolveAttempt(ctx, dbq.ResolveAttemptParams{ID: a.ID, KeyID: &s.KeyID})
		return err
	})
	switch {
	case err != nil:
		log.WarnContext(ctx, "couldn't check or record an orphaned client secret", "key_id", s.KeyID, "error", err)
		return 0, handling
	case !acting:
		return 0, handling
	case handling == orphans.ReportOnly:
		log.WarnContext(ctx, "found an orphaned client secret a self-rotation created without hearing of it; Orphan handling is Report only, so it stays in Entra",
			"key_id", s.KeyID)
		return 1, handling
	}
	log.WarnContext(ctx, "found a client secret a self-rotation created without hearing of it; removing it", "key_id", s.KeyID)
	// Within the look's own time, not a minute more.
	if r.removeIn(ctx, log, tg, t, s.KeyID) != nil {
		// The next cleanup run's sweep tries again.
		if _, err := r.q.ReopenAttempt(recordCtx, dbq.ReopenAttemptParams{ID: a.ID, KeyID: &s.KeyID}); err != nil {
			log.WarnContext(ctx, "couldn't reopen a self-rotation's attempt", "error", err)
		}
		return 0, handling
	}
	if err := r.inOrgTx(recordCtx, t.row.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
		return orphans.Deleted(recordCtx, tx, q, r.recorder, o)
	}); err != nil {
		log.WarnContext(ctx, "couldn't record the deletion of an orphaned client secret", "key_id", s.KeyID, "error", err)
	}
	return 1, handling
}

// orphansFor is OrphansFor and OrphanRecordFor, or their defaults.
func (r *Rotator) orphansFor() (look, record time.Duration) {
	look, record = orphansTimeout, orphanRecordTimeout
	if r.OrphansFor > 0 && r.OrphanRecordFor > 0 && r.OrphanRecordFor < r.OrphansFor {
		look, record = r.OrphansFor, r.OrphanRecordFor
	}
	return look, record
}

// orphan is s, an orphaned client secret on the connection's app
// registration, as package orphans records it: Organization admins hear.
func (r *Rotator) orphan(t target, s azure.ClientSecret) orphans.Orphan {
	o := orphans.Orphan{
		OrganizationID: t.row.OrganizationID, OrganizationName: t.orgName,
		AppRegistrationID: t.app.ID, AppID: t.app.AppID, EntraTenantID: t.app.EntraTenantID, AppRegistrationName: t.app.DisplayName,
		Connection: true, Secret: s, FoundBy: orphans.FoundBySelfRotation,
	}
	if r.baseURL != "" {
		o.AppRegistrationURL = r.baseURL + "/o/" + t.orgSlug + "/app-registrations/" + t.app.ID.String()
	}
	return o
}

// remove deletes a client secret a failed rotation created, and forgets it
// was pending. It fails with why, if Entra didn't remove it.
func (r *Rotator) remove(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, t target, keyID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeTimeout)
	defer cancel()
	return r.removeIn(ctx, log, tg, t, keyID)
}

// removeIn is remove, within ctx: for a step that already has time of its own.
func (r *Rotator) removeIn(ctx context.Context, log *slog.Logger, tg azure.TenantGraph, t target, keyID uuid.UUID) error {
	var err error
	for try := 1; ; try++ {
		if err = tg.RemovePassword(ctx, t.app.ObjectID, keyID); err == nil || try == removeAttempts {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(r.RemoveWait):
		}
	}
	if err != nil {
		log.WarnContext(ctx, "couldn't remove the client secret a failed self-rotation created; it stays valid until it expires", "key_id", keyID, "error", err)
		return err
	}
	if err := r.q.ClearPendingClientSecret(ctx, dbq.ClearPendingClientSecretParams{ID: t.row.ID, KeyID: &keyID}); err != nil {
		log.WarnContext(ctx, "couldn't forget a removed client secret", "key_id", keyID, "error", err)
	}
	return nil
}

// saidOf is what Graph said of cause, a rotation's failure, or else of
// removal, why removing the client secret it created then failed, or nil if
// Graph said nothing of either.
func saidOf(cause, removal error) *azure.GraphError {
	if said := azure.GraphErrorOf(cause); said != nil {
		return said
	}
	return azure.GraphErrorOf(removal)
}

func (r *Rotator) endLease(ctx context.Context, log *slog.Logger, t target, lease uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outcomeTimeout)
	defer cancel()
	if err := r.q.EndSelfRotationLease(ctx, dbq.EndSelfRotationLeaseParams{ID: t.row.ID, Lease: &lease}); err != nil {
		log.WarnContext(ctx, "couldn't end the self-rotation lease; it expires on its own", "error", err)
	}
}

// errAttemptClaimed means an orphan sweep resolved the rotation's attempt
// first, claiming its client secret as an orphan to delete.
var errAttemptClaimed = errors.New("an orphan sweep claimed the attempt's client secret")

// errChanged means the connection changed while it rotated, and
// errTurnedOff that self-rotation was turned off meanwhile.
var (
	errChanged   = errors.New("the connection changed while it rotated")
	errTurnedOff = fmt.Errorf("%w: self-rotation was turned off", errChanged)
)

// succeed switches the connection to the pending client secret, keeps the old
// one to fall back to, tracks it as superseded, mirrors the new one, and emits
// Rotated, in one transaction. If the connection changed meanwhile, it removes the new
// client secret from Entra again instead.
func (r *Rotator) succeed(ctx context.Context, log *slog.Logger, t target, lease uuid.UUID, tg azure.TenantGraph, secret azure.ClientSecret) (Outcome, error) {
	// Record it even if the job's context ends now: Entra accepts the new
	// client secret.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outcomeTimeout)
	defer cancel()
	var old dbq.ConnectionSelfRotation
	err := r.inOrgTx(ctx, t.row.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
		// The connection's row next, as an Organization admin's change locks
		// it, then the self-rotation's. Its client secret, as it is now, is
		// about to be the previous one.
		var replaced sealedSecret
		var health vaulthealth.State
		switch t.connection {
		case ConnectionEntra:
			e, err := q.LockEntraConnection(ctx, t.tenantID)
			if err != nil || e.ClientID != t.clientID {
				return errors.Join(errChanged, err)
			}
			replaced = sealedSecret{e.ClientSecretKeyVersion, e.ClientSecretCiphertext}
		case ConnectionMail:
			m, err := q.LockMailConnection(ctx, t.row.OrganizationID)
			if err != nil || m.TenantID != t.tenantID || m.ClientID != t.clientID {
				return errors.Join(errChanged, err)
			}
			replaced = sealedSecret{m.ClientSecretKeyVersion, m.ClientSecretCiphertext}
		case ConnectionKeyVault:
			// Its tenant ID and client ID never change.
			k, err := q.GetKeyVaultConnectionForUpdate(ctx, dbq.GetKeyVaultConnectionForUpdateParams{
				OrganizationID: t.row.OrganizationID, ID: *t.row.KeyVaultConnectionID,
			})
			if err != nil {
				return errors.Join(errChanged, err)
			}
			replaced, health = sealedSecret{k.ClientSecretKeyVersion, k.ClientSecretCiphertext}, kvconn.StateOf(k)
		}
		locked, err := q.LockSelfRotation(ctx, dbq.LockSelfRotationParams{ID: t.row.ID, LeaseSecs: int32(LeaseTimeout / time.Second)})
		if err != nil {
			return errors.Join(errChanged, err)
		}
		row := locked.ConnectionSelfRotation
		if row.Lease == nil || *row.Lease != lease || row.Generation != t.row.Generation || row.PendingKeyID == nil || *row.PendingKeyID != secret.KeyID {
			return errChanged
		}
		if !row.Enabled {
			return errTurnedOff
		}
		old = row
		// A worker with an older master key may have sealed it, after this
		// one's start-up reseal. Seal it under the current key, so the
		// connection never goes back to a key that may be retired.
		version, ciphertext := *row.PendingKeyVersion, row.PendingCiphertext
		if int(version) < r.keys.CurrentVersion() {
			if version, ciphertext, err = t.reseal(r.keys, version, ciphertext); err != nil {
				return fmt.Errorf("reseal the new client secret under the current master key: %w", err)
			}
		}
		var n int64
		switch t.connection {
		case ConnectionEntra:
			n, err = q.SwitchEntraConnectionSecret(ctx, dbq.SwitchEntraConnectionSecretParams{
				TenantID: t.tenantID, ClientID: t.clientID, KeyVersion: version, Ciphertext: ciphertext,
			})
		case ConnectionKeyVault:
			n, err = q.SwitchKeyVaultConnectionSecret(ctx, dbq.SwitchKeyVaultConnectionSecretParams{
				OrganizationID: t.row.OrganizationID, ID: *t.row.KeyVaultConnectionID, SavedAt: t.savedAt, KeyVersion: version, Ciphertext: ciphertext,
			})
		case ConnectionMail:
			n, err = q.SwitchMailConnectionSecret(ctx, dbq.SwitchMailConnectionSecretParams{
				OrganizationID: t.row.OrganizationID, TenantID: t.tenantID, ClientID: t.clientID,
				KeyVersion: version, Ciphertext: ciphertext,
			})
		}
		if err != nil {
			return fmt.Errorf("switch the connection to the new client secret: %w", err)
		}
		if n != 1 {
			return errChanged
		}
		if t.connection == ConnectionKeyVault {
			// It's got a token, as a check of it that passes has.
			if err := kvconn.Lift(ctx, r.jobs, tx, q, t.row.OrganizationID, *t.row.KeyVaultConnectionID); err != nil {
				return err
			}
			emailer := kvconn.Emailer{Recorder: r.recorder, PublicBaseURL: r.baseURL}
			if err := emailer.Connection(ctx, tx, q, t.row.OrganizationID, *t.row.KeyVaultConnectionID, health, kvconn.HowRotated); err != nil {
				return err
			}
		}
		if row.KeyID != nil {
			if err := q.TrackSupersededConnectionSecret(ctx, dbq.TrackSupersededConnectionSecretParams{
				SelfRotationID: row.ID, EntraTenantID: t.writer.TenantID, ObjectID: t.app.ObjectID, KeyID: *row.KeyID, EndAt: row.EndAt,
			}); err != nil {
				return fmt.Errorf("track the superseded client secret: %w", err)
			}
		}
		if err := q.RecordSelfRotationSucceeded(ctx, dbq.RecordSelfRotationSucceededParams{ID: row.ID, Lease: &lease}); err != nil {
			return fmt.Errorf("record the rotation: %w", err)
		}
		if err := r.keepPrevious(ctx, log, q, t, replaced); err != nil {
			return err
		}
		// Anything Lookout writes to Entra goes into the mirror at once.
		if err := q.UpsertClientSecret(ctx, dbq.UpsertClientSecretParams{
			AppRegistrationID: t.app.ID, KeyID: secret.KeyID, DisplayName: secret.DisplayName, Hint: secret.Hint,
			StartAt: secret.Start, EndAt: secret.End,
		}); err != nil {
			return fmt.Errorf("mirror the new client secret: %w", err)
		}
		d := auditDetails(t, map[string]any{
			"appRegistration": t.app.DisplayName, "newKeyId": secret.KeyID.String(), "expiresAt": secret.End,
		})
		if row.KeyID != nil {
			d["supersededKeyId"] = row.KeyID.String()
		}
		targetType, targetID := r.auditTarget(t)
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &t.row.OrganizationID, Actor: audit.System(), Action: audit.ConnectionRotated,
			TargetType: targetType, TargetID: targetID, Related: auditRelated(t), Details: d,
		}); err != nil {
			return err
		}
		data := notify.ConnectionRotatedData{ConnectionData: r.connectionData(t), NewKeyID: secret.KeyID.String()}
		if secret.End != nil {
			data.ExpiresAt = *secret.End
		}
		if row.KeyID != nil {
			data.SupersededKeyID = row.KeyID.String()
		}
		_, err = r.recorder.Record(ctx, tx, t.row.OrganizationID, notify.Event{Kind: notify.KindConnectionRotated, OrganizationAdmins: true, Data: data})
		return err
	})
	if errors.Is(err, errChanged) {
		log.InfoContext(ctx, "the connection changed while it rotated; removing the client secret it had just created", "key_id", secret.KeyID, "error", err)
		_ = r.remove(ctx, log, tg, t, secret.KeyID)
		r.endLease(ctx, log, t, lease)
		return OutcomeSkipped, nil
	}
	if err != nil {
		return OutcomeFailed, err
	}
	r.count(t.connection, OutcomeRotated)
	log.InfoContext(ctx, "rotated a connection's client secret", "key_id", secret.KeyID, "superseded_key_id", old.KeyID)
	return OutcomeRotated, nil
}

// sealedSecret is a sealed client secret.
type sealedSecret struct {
	version    int32
	ciphertext []byte
}

// keepPrevious keeps the client secret the connection was just switched from,
// sealed, for azure.FallbackFor: Lookout falls back to it while Entra refuses
// the new one (ADR-0014). One that doesn't open, as after it was tampered with,
// is no use, and isn't kept: the switch fixes the connection.
func (r *Rotator) keepPrevious(ctx context.Context, log *slog.Logger, q *dbq.Queries, t target, s sealedSecret) error {
	if int(s.version) < r.keys.CurrentVersion() {
		// As the new one, it's never kept under a master key that may be
		// retired.
		var err error
		if s.version, s.ciphertext, err = t.reseal(r.keys, s.version, s.ciphertext); err != nil {
			log.WarnContext(ctx, "couldn't reseal the client secret a self-rotation replaced, so Lookout can't fall back to it", "error", err)
			return nil
		}
	} else if _, err := t.open(r.keys, s.version, s.ciphertext); err != nil {
		log.WarnContext(ctx, "couldn't open the client secret a self-rotation replaced, so Lookout can't fall back to it", "error", err)
		return nil
	}
	if err := q.KeepPreviousClientSecret(ctx, dbq.KeepPreviousClientSecretParams{
		SelfRotationID: t.row.ID, KeyVersion: s.version, Ciphertext: s.ciphertext, UsableSecs: int32(azure.FallbackFor / time.Second),
	}); err != nil {
		return fmt.Errorf("keep the previous client secret: %w", err)
	}
	return nil
}

// fail records a failed rotation, ending its lease, and returns the
// *RotationError the job retries on. message must never hold a value.
func (r *Rotator) fail(ctx context.Context, log *slog.Logger, t target, lease uuid.UUID, message string, cause error) (Outcome, error) {
	return r.failSaying(ctx, log, t, lease, message, cause, azure.GraphErrorOf(cause))
}

// failSaying is fail, with said, what Microsoft Graph said of a call the
// rotation made, if it refused one: the last error ends with it, wherever
// it's shown, and the audit entry has it too.
func (r *Rotator) failSaying(ctx context.Context, log *slog.Logger, t target, lease uuid.UUID, message string, cause error, said *azure.GraphError) (Outcome, error) {
	if cutOff(ctx) {
		// The worker's stop cut it off, whatever it then failed at: that's no
		// failure. What it created is removed by now, or pending, for the next
		// rotation to finish.
		return r.stopped(ctx, log, t, lease, nil, nil, cause)
	}
	message = azure.EndWithSaid(message, said, maxErrorLength)
	failure := &RotationError{Message: message, Err: cause}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outcomeTimeout)
	defer cancel()
	err := r.inOrgTx(ctx, t.row.OrganizationID, func(tx pgx.Tx, q *dbq.Queries) error {
		locked, err := q.LockSelfRotation(ctx, dbq.LockSelfRotationParams{ID: t.row.ID, LeaseSecs: int32(LeaseTimeout / time.Second)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock the self-rotation: %w", err)
		}
		cur := locked.ConnectionSelfRotation
		if cur.Lease == nil || *cur.Lease != lease {
			return nil
		}
		failing := cur.ConsecutiveFailures+1 >= MaxFailures || (cur.EndAt != nil && cur.EndAt.Before(r.Now().Add(FailingWithin)))
		failure.Failing = failing || cur.FailingSince != nil
		updated, err := q.RecordSelfRotationFailed(ctx, dbq.RecordSelfRotationFailedParams{ID: cur.ID, Lease: &lease, LastError: &message, Failing: failing})
		if err != nil {
			return fmt.Errorf("record the failed rotation: %w", err)
		}
		targetType, targetID := r.auditTarget(t)
		details := map[string]any{"error": message, "failures": updated.ConsecutiveFailures, "failing": failure.Failing}
		audit.GraphDetails(details, said)
		if err := audit.Record(ctx, q, audit.Entry{
			Organization: &t.row.OrganizationID, Actor: audit.System(), Action: audit.ConnectionRotationFailed,
			TargetType: targetType, TargetID: targetID, Related: auditRelated(t),
			Details: auditDetails(t, details),
		}); err != nil {
			return err
		}
		if !failing || cur.FailingSince != nil {
			return nil
		}
		// Rotations have now failed repeatedly: tell every Organization
		// admin, once.
		_, err = r.recorder.Record(ctx, tx, t.row.OrganizationID, notify.Event{
			Kind: notify.KindConnectionRotationFailed, OrganizationAdmins: true,
			Data: notify.ConnectionRotationFailedData{
				ConnectionData: r.connectionData(t), Failures: int(updated.ConsecutiveFailures), Error: message, CurrentExpiresAt: knownExpiry(cur),
			},
		})
		return err
	})
	if err != nil {
		return OutcomeFailed, errors.Join(failure, err)
	}
	r.count(t.connection, OutcomeFailed)
	log.WarnContext(ctx, "a connection's self-rotation failed", "error", failure)
	return OutcomeFailed, failure
}

// cutOff reports whether the worker's stop cut a rotation off: River cancels a
// job's context as the worker stops, and otherwise only when someone cancels
// the job (river.ErrJobCancelledRemotely), which isn't a stop. A rotation's own
// timeouts end it with DeadlineExceeded.
func cutOff(ctx context.Context) bool {
	return errors.Is(ctx.Err(), context.Canceled) && !errors.Is(context.Cause(ctx), river.ErrJobCancelledRemotely)
}

// stopped ends a rotation that the worker's stop cut off, which counts as
// neither success nor failure and tells nobody: with keyID, it removes that
// client secret, which it created and never switched to, then ends its lease,
// so that the next look can rotate at once. A client secret it can't remove
// stays pending, and the next rotation finishes it. why is what the stop cut
// off.
func (r *Rotator) stopped(ctx context.Context, log *slog.Logger, t target, lease uuid.UUID, tg azure.TenantGraph, keyID *uuid.UUID, why error) (Outcome, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), interruptTimeout)
	defer cancel()
	removed := false
	if keyID != nil {
		// Leave time to end the lease, whatever Entra says.
		removing, done := context.WithTimeout(ctx, interruptTimeout-3*time.Second)
		removed = r.removeIn(removing, log, tg, t, *keyID) == nil
		done()
	}
	r.endLease(ctx, log, t, lease)
	log.InfoContext(ctx, "stopped a self-rotation as the worker stops: the next look rotates it", "key_id", keyID, "removed", removed, "error", why)
	if why == nil {
		return OutcomeInterrupted, ErrInterrupted
	}
	return OutcomeInterrupted, fmt.Errorf("%w: %w", ErrInterrupted, why)
}

// inOrgTx runs fn in a transaction that locks the Organization for key
// share first, as everything under the Organization's lock does: fn locks a
// connection's or self-rotation's row, then records a notification event,
// whose foreign key needs the Organization. The other way round, it and an
// Organization admin's change that needs the same row could deadlock.
func (r *Rotator) inOrgTx(ctx context.Context, orgID uuid.UUID, fn func(tx pgx.Tx, q *dbq.Queries) error) error {
	return inTx(ctx, r.pool, r.q, func(tx pgx.Tx, q *dbq.Queries) error {
		if err := q.LockOrganizationForKeyShare(ctx, orgID); err != nil {
			return fmt.Errorf("lock the Organization: %w", err)
		}
		return fn(tx, q)
	})
}

func (r *Rotator) count(c Connection, o Outcome) {
	if r.outcomes != nil {
		r.outcomes.WithLabelValues(string(c), string(o)).Inc()
	}
}

// auditTarget is what an audit entry about the connection targets.
func (r *Rotator) auditTarget(t target) (string, string) {
	switch t.connection {
	case ConnectionMail:
		return audit.TargetMailConnection, t.row.OrganizationID.String()
	case ConnectionKeyVault:
		return audit.TargetKeyVaultConnection, t.row.KeyVaultConnectionID.String()
	}
	return audit.TargetEntraTenant, t.tenantID.String()
}

// auditRelated is what an audit entry about the connection relates to: its
// Entra tenant and, if Lookout mirrors it, its app registration. A Key Vault
// connection's entry names the connection, so it never relates to the app
// registration: a Team that claims that once the connection's removed sees its
// Activity.
func auditRelated(t target) audit.Related {
	if t.app != nil && t.connection != ConnectionKeyVault {
		return audit.ForAppRegistration(t.app.ID, t.app.EntraTenantID, nil)
	}
	return audit.ForEntraTenant(t.tenantID)
}

// auditDetails is d with what names the connection in an audit entry: its
// kind and, for an Entra connection, its Entra tenant's display name, or a Key
// Vault connection's own.
func auditDetails(t target, d map[string]any) map[string]any {
	d["connection"] = string(t.connection)
	switch t.connection {
	case ConnectionEntra:
		d["displayName"] = t.entraTenantName
	case ConnectionKeyVault:
		d["displayName"] = t.keyVaultName
	}
	return d
}

// connectionData names the connection in an email.
func (r *Rotator) connectionData(t target) notify.ConnectionData {
	d := notify.ConnectionData{OrganizationName: t.orgName, Connection: t.label}
	if t.app != nil {
		d.AppRegistrationName = t.app.DisplayName
	}
	if r.baseURL != "" {
		d.SettingsURL, d.Open = r.baseURL+"/o/"+t.orgSlug+t.settingsPath, t.openLabel
	}
	return d
}

// describeGraph says why Graph wouldn't create the client secret.
func describeGraph(err error, t target) string {
	if errors.Is(err, azure.ErrNotFound) {
		return fmt.Sprintf("Microsoft Graph says %s (client ID %s) is gone from Entra, so Lookout couldn't create a client secret on it. "+
			"Restore it, or set up the connection with another app registration.", t.advice().app(), t.clientID)
	}
	var ce *azure.ConnectionError
	if errors.As(err, &ce) {
		if ce.Problem == azure.ProblemConsentMissing {
			sp := "the Entra connection's service principal"
			if t.writer != nil && t.writer.ServicePrincipalID != nil {
				sp += fmt.Sprintf(" (object ID %s)", *t.writer.ServicePrincipalID)
			}
			return fmt.Sprintf("Microsoft Graph refused to let the Entra connection create a client secret on %s (client ID %s): it may not write to that app registration. "+
				"Grant the Entra connection Application.ReadWrite.All with admin consent, or, with Application.ReadWrite.OwnedBy, add %s as an Entra owner of that app registration; "+
				"then test the Entra connection and refresh the app registration in Lookout. Lookout tries again.", t.advice().app(), t.clientID, sp)
		}
		return "The Entra connection Lookout rotates through couldn't reach Microsoft Graph. " + ce.Problem.Advice()
	}
	if azure.GraphErrorOf(err) != nil {
		// What Graph said follows (fail).
		return "Microsoft Graph didn't create the client secret. Lookout tries again."
	}
	return "Microsoft Graph didn't create the client secret. Lookout tries again; if it keeps failing, check Lookout's logs."
}
