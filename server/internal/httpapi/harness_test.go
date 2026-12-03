package httpapi_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/clientip"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/digest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/exemptions"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/lifecycle"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notes"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/optout"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
	"github.com/JoshSLawrence/lookout-v3/server/internal/ratelimit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
	"github.com/JoshSLawrence/lookout-v3/server/internal/subscriptions"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

func TestMain(m *testing.M) { dbtest.Main(m, checkEveryVaultTeamDetailSeen) }

// harness is the API over TLS, in front of a fresh database, with the fake
// identity provider and the fake Mailer. Every request and response is
// validated against openapi.yaml.
type harness struct {
	t    *testing.T
	srv  *httptest.Server
	base string
	// pool connects as the app role, as the API does.
	pool     *pgxpool.Pool
	sessions *session.Store
	client   *http.Client
	// db holds the owner role's pool too, for tests that migrate; nil when
	// the harness shares another's pool.
	db *dbtest.DB
	// lastLogin is the response to the last GET /auth/login.
	lastLogin *response
	// graph is the fake Microsoft Graph behind the API and syncer.
	graph *azure.FakeGraph
	// syncer syncs Entra tenants from graph, as the worker does.
	syncer *entra.Syncer
	// entra is the API's Entra tenant service.
	entra *entra.Service
	// claims is the API's claims service.
	claims *claims.Service
	// teams is the Teams and Requests the API changes, which the worker's
	// bulk actions decide Membership requests, and delete Teams, with.
	teams *tenancy.Service
	// masterKey is the master key, as configured, and keys the keyring
	// parsed from it.
	masterKey string
	keys      *secretbox.Keyring
	// mail is the fake Mailer every notification email goes through.
	mail      *mail.Fake
	deliverer *notify.Deliverer
	// logs is everything the API logged, through the redacting logger.
	logs *lockedBuffer
	// keyVault is the fake Key Vault behind the API and rotator, and
	// rotator the worker's rotations, which rotateAll runs, and cleanups,
	// which cleanAll runs. Each sync reconciles binding states, as the
	// worker's do.
	keyVault *azure.FakeKeyVault
	rotator  *bindings.Rotator
	// selfRotator looks after connection client secrets, as the worker
	// does; selfRotate runs one look, and selfRotateQueued the looks
	// queued so far.
	selfRotator *selfrotation.Rotator
	// jobs is the River client that queues jobs, as the api and worker
	// do. It never works them: tests run their part with rotateAll,
	// cleanAll, deliverAll and selfRotateQueued.
	jobs *river.Client[pgx.Tx]
	// hooks run in the middle of the rotator's and the self-rotator's
	// calls to Entra and Key Vault.
	hooks *hooks
	// writes records every call Lookout makes to Entra's addPassword and
	// removePassword, and to Key Vault, from the API, the rotator and the
	// self-rotator alike.
	writes *writeRecorder
	// recorder records notification events, as the api and worker do, and
	// lifecycle fires the scheduled ones, as the worker does.
	recorder  *notify.Recorder
	lifecycle *lifecycle.Scheduler
	// digests sends the digests that are due, as the worker does, and
	// digestSettings is the API's digest service.
	digests        *digest.Scheduler
	digestSettings *digest.Service
	// extraAddressService is the API's extra address service, whose clock
	// starts the extra addresses' schedule.
	extraAddressService *extraaddress.Service
	// bindings is the API's Rotation binding service, and keyVaults its
	// Registered vault service.
	bindings  *bindings.Service
	keyVaults *keyvaults.Service
	// keyVaultConnections is the API's Key Vault connection service.
	keyVaultConnections *kvconn.Service
}

// lockedBuffer is a bytes.Buffer that handlers can log to concurrently.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// sovereignSuffix is the Key Vault DNS suffix that vaults may be registered
// under besides vault.azure.net.
const sovereignSuffix = "vault.usgovcloudapi.net"

type harnessOptions struct {
	tenants   signin.TenantPolicy
	operators []config.EntraIdentity
	identity  func(cfg config.Config) auth.IdentityProvider
	// invalidRequests lets the test send requests the spec forbids.
	invalidRequests bool
	// handlerDefaults leaves a parameter the request leaves out to the
	// handler's own default, as in production, rather than the spec's.
	handlerDefaults bool
	// pool, if set, is the database to use, so two harnesses can share one.
	pool *pgxpool.Pool
	// mailer, if set, receives Invitation emails instead of the
	// notification pipeline.
	mailer tenancy.InvitationMailer
	// liveGraph, if set, is the Microsoft Graph the API and syncer reach
	// instead of the fake one, for opt-in tests against a real tenant.
	liveGraph azure.Graph
	// liveKeyVault, if set, is the Key Vault the API and rotator reach
	// instead of the fake one.
	liveKeyVault azure.KeyVault
	// signInStarts, if set, rate-limits sign-in starts. Most tests sign in
	// often enough to need none.
	signInStarts *ratelimit.Keyed
	// memberSearches, if set, rate-limits member searches. Most tests
	// search too little to need it.
	memberSearches *ratelimit.Keyed
	// auditExports, if set, caps the audit log downloads streaming at
	// once. Otherwise the cap is the API's, for the pool.
	auditExports *httpapi.AuditExportLimiter
	// clientIP finds each request's client IP.
	clientIP clientip.Resolver
}

func newHarness(t *testing.T, opts harnessOptions) *harness {
	t.Helper()
	pool := opts.pool
	var d *dbtest.DB
	if pool == nil {
		d = dbtest.Migrated(t)
		pool = d.App
	}

	// The listener exists before the server starts, so its URL can go into
	// the config the handler is built from.
	srv := httptest.NewUnstartedServer(nil)
	base := "https://" + srv.Listener.Addr().String()
	cfg := config.Config{Azure: config.AzureFake, PublicBaseURL: base, SignInClientID: config.FakeSignInClientID}

	var idp auth.IdentityProvider
	if opts.identity != nil {
		idp = opts.identity(cfg)
	} else {
		fake, err := auth.NewFake(cfg)
		if err != nil {
			t.Fatal(err)
		}
		idp = fake
	}
	if opts.operators == nil {
		opts.operators = []config.EntraIdentity{{TenantID: auth.FakeIdentities[0].TenantID, ObjectID: auth.FakeIdentities[0].ObjectID}}
	}

	logs := &lockedBuffer{}
	log := logging.New(logs, slog.LevelDebug)
	masterKey := testMasterKey(t)
	keys, err := secretbox.Parse(masterKey)
	if err != nil {
		t.Fatal(err)
	}
	graph := azure.NewFakeGraph()
	var reach azure.Graph = graph
	if opts.liveGraph != nil {
		reach = opts.liveGraph
	}
	writes := &writeRecorder{}
	reach = scopeGraph{Graph: reach, r: writes}
	entraTenants := entra.New(pool, keys, reach, log)
	if opts.tenants == nil {
		opts.tenants = entraTenants
	}
	sessions := session.NewStore(pool)

	// The notification pipeline, as the api and worker commands build it,
	// with the fake Mailer. Tests run the worker's part with deliverAll.
	jobs, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	conns := mailconn.New(pool, keys)
	fakeMail := &mail.Fake{}
	deliverer := notify.NewDeliverer(pool, conns, fakeMail, log, notify.Resolvers(pool)...)
	recorder := notify.NewRecorder(jobs)
	invitationMail := opts.mailer
	if invitationMail == nil {
		invitationMail = notify.InvitationMailer{Recorder: recorder, PublicBaseURL: base}
	}
	claimsSvc := claims.New(pool, entraTenants, recorder, base, log)
	fakeVault := azure.NewFakeKeyVault()
	var vault azure.KeyVault = fakeVault
	if opts.liveKeyVault != nil {
		vault = opts.liveKeyVault
	}
	vault = scopeKeyVault{KeyVault: vault, r: writes}
	hk := &hooks{}
	vault = hookKeyVault{KeyVault: vault, h: hk}
	rotator, err := bindings.NewRotator(pool, bindings.RotatorOptions{
		Keys: keys, Graph: hookGraph{Graph: reach, h: hk}, KeyVault: vault,
		Recorder: recorder, Jobs: jobs, PublicBaseURL: base, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	syncer := entra.NewSyncer(pool, keys, reach, nil, log)
	syncer.SignInClientID = uuid.MustParse(cfg.SignInClientID)
	syncer.Email, syncer.Jobs = entra.HealthEmailer{Recorder: recorder, PublicBaseURL: base}, jobs

	selfRotator, err := selfrotation.NewRotator(pool, selfrotation.RotatorOptions{
		Keys: keys, Graph: hookGraph{Graph: reach, h: hk}, KeyVault: vault, Recorder: recorder, Jobs: jobs, PublicBaseURL: base, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	selfRotator.VerifyFor, selfRotator.VerifyEvery, selfRotator.RemoveWait = 300*time.Millisecond, 50*time.Millisecond, 10*time.Millisecond
	// After each sync, what the worker does: reconcile binding states, and
	// queue looks at self-rotations, which selfRotateQueued runs.
	syncer.OnSynced = worker.AfterSync(pool, rotator, selfRotator)

	bindingsSvc := bindings.New(pool, keys, vault, jobs, nil, log)
	bindingsSvc.Graph, bindingsSvc.PublicBaseURL = hookGraph{Graph: reach, h: hk}, base
	bindingsSvc.AfterExpiredRecordLocks = func() {
		if f := hk.afterExpiredRecordLocks; f != nil {
			f()
		}
	}
	keyVaults := keyvaults.New(pool, keys, vault, jobs, []string{sovereignSuffix}, log)
	keyVaultConnections := kvconn.New(pool, keys, vault, jobs, log)
	keyVaults.Email.PublicBaseURL, keyVaultConnections.Email.PublicBaseURL = base, base
	digestSettings := digest.New(pool, recorder, base, log)
	extraAddresses := extraaddress.New(pool, recorder)
	if opts.auditExports == nil {
		opts.auditExports = httpapi.NewAuditExportLimiter(pool.Config().MaxConns)
	}
	teams := tenancy.New(pool, invitationMail, log, tenancy.WithTeamReleaser(claimsSvc),
		tenancy.WithMembershipRequestMailer(notify.MembershipRequestMailer{Recorder: recorder, PublicBaseURL: base}))
	h := httpapi.NewHandler(&httpapi.Server{
		Version:             "1.2.3",
		Log:                 log,
		PublicBaseURL:       base,
		SignInClientID:      uuid.MustParse(cfg.SignInClientID),
		Identity:            idp,
		Sessions:            sessions,
		Tenancy:             teams,
		Entra:               entraTenants,
		MailConnections:     conns,
		Notifications:       notify.NewService(pool, deliverer, conns),
		Notes:               notes.New(pool, log),
		Exemptions:          exemptions.New(pool, log),
		Claims:              claimsSvc,
		Bindings:            bindingsSvc,
		KeyVaults:           keyVaults,
		KeyVaultConnections: keyVaultConnections,
		SelfRotation:        selfrotation.New(pool),
		Digests:             digestSettings,
		Subscriptions:       subscriptions.New(pool, entraTenants),
		OptOuts:             optout.New(pool),
		ExtraAddresses:      extraAddresses,
		Orphans:             orphans.New(pool),
		Bulk:                bulk.New(pool, jobs, log),
		SignInStarts:        opts.signInStarts,
		MemberSearches:      opts.memberSearches,
		AuditExports:        opts.auditExports,
		ClientIP:            opts.clientIP,
		SignIn: signin.New(signin.Options{
			Pool:              pool,
			Identity:          idp,
			Tenants:           opts.tenants,
			Sessions:          sessions,
			PlatformOperators: opts.operators,
			Log:               log,
		}),
	})
	var vopts []apitest.Option
	if opts.invalidRequests {
		vopts = append(vopts, apitest.AllowInvalidRequests())
	}
	if opts.handlerDefaults {
		vopts = append(vopts, apitest.SkipDefaults())
	}
	srv.Config.Handler = apitest.Validate(t, h, vopts...)
	srv.StartTLS()
	t.Cleanup(srv.Close)

	out := &harness{
		t: t, srv: srv, base: base, pool: pool, db: d, sessions: sessions, client: newBrowser(t, srv),
		mail: fakeMail, deliverer: deliverer, logs: logs,
		graph: graph, syncer: syncer,
		entra: entraTenants, masterKey: masterKey, keys: keys, claims: claimsSvc, teams: teams,
		selfRotator: selfRotator, jobs: jobs,
		keyVault: fakeVault, rotator: rotator, hooks: hk, writes: writes,
		recorder: recorder, lifecycle: lifecycle.New(pool, recorder, base, log),
		digests: digest.NewScheduler(pool, recorder, base, log), digestSettings: digestSettings,
		extraAddressService: extraAddresses, bindings: bindingsSvc, keyVaults: keyVaults, keyVaultConnections: keyVaultConnections,
	}
	// Whatever the test wrote to the audit log places each ID in its
	// details. It runs before the server and the database go.
	t.Cleanup(func() { checkAuditDetailIDsArePlaced(t, out) })
	t.Cleanup(func() { checkRegisteredVaultsAreTeamDetails(t, out) })
	t.Cleanup(func() { checkBindingEntriesNameTeamAndVault(t, out) })
	return out
}

// parallelHarnesses is how many harnesses the tests that run in parallel have at
// once, however many CPUs there are: each has its own database, and about 4
// connections to Postgres, or 10 if it plays other processes. The test Postgres
// allows 200 (compose.go-test.yaml), and serves the other packages' tests too: a
// full run at 14-way parallelism had about 100 open at the busiest.
const parallelHarnesses = 10

var (
	parallelSlots = make(chan struct{}, parallelHarnesses)
	// parallelSlotsMu lets one test at a time take slots, so that two that
	// each take several can't each wait for the other's.
	parallelSlotsMu sync.Mutex
	// slotHolders are the tests that hold slots, so that a subtest of one
	// fails at once rather than wait for a slot while it holds its own.
	slotHolders = newSlotGuard(slotOwners)
)

// slotOwners are the tests that hold harness slots for harnesses of their own,
// and have subtests that take slots too, each with why.
var slotOwners = map[string]string{
	"TestEntraHealthEmailOfAWorkerThatWasDown": "makes two harnesses itself, sc's and hourly's, beside its subtests'",
}

// slotGuard knows which tests hold harness slots, by name. A test that holds a
// slot while its subtests wait for theirs, without a harness of its own to use
// it for, makes them fewer: enough such tests hold every slot, and the package
// deadlocks until it times out, with every test waiting for a slot (#290).
type slotGuard struct {
	mu      sync.Mutex
	holders map[string]int
	owners  map[string]string
}

func newSlotGuard(owners map[string]string) *slotGuard {
	return &slotGuard{holders: map[string]int{}, owners: owners}
}

// heldAbove is the test above the one called name, its parent or one above
// that, that holds slots and isn't an owner, or "". A test's name is its
// parent's, a slash, and its own, which may hold slashes too, so each prefix
// that ends before a slash may be a parent: one that's a sibling's name, as
// "a" is beside "a/b", is taken for a parent too, so a test like that would
// fail when it needn't, but never wait. Whether it fails depends on timing:
// "a/b" fails only if it takes its slots while "a" still holds its own.
func (g *slotGuard) heldAbove(name string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i := range len(name) {
		if name[i] != '/' {
			continue
		}
		if above := name[:i]; g.holders[above] > 0 && g.owners[above] == "" {
			return above
		}
	}
	return ""
}

func (g *slotGuard) hold(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.holders[name]++
}

func (g *slotGuard) release(name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.holders[name]--; g.holders[name] <= 0 {
		delete(g.holders, name)
	}
}

// parallel runs the test alongside others that call it, once the package's
// other tests have run. Such a test makes its own harness, after this, and
// touches no state but the harness's: no package variable, environment variable
// or file. A test whose subtests each call it, for a harness each, calls
// t.Parallel instead, since it would hold a slot that they wait for: they fail
// if it doesn't (holdHarnesses). TestEveryTestIsParallel checks that every test
// starts with one or the other.
func parallel(t *testing.T) {
	t.Helper()
	t.Parallel()
	holdHarnesses(t, 1)
}

// holdHarnesses waits until the test, which is parallel, may make n harnesses,
// and keeps those slots until it ends. It fails the test instead, at once, if a
// test above it holds slots and isn't one of slotOwners. A parent takes its
// slots before it runs its subtests, so it's known to hold them by then, however
// they're run.
func holdHarnesses(t testing.TB, n int) {
	t.Helper()
	name := t.Name()
	if above := slotHolders.heldAbove(name); above != "" {
		t.Fatalf("%s holds a harness slot while this subtest waits for one: enough tests like it hold every slot, and the package deadlocks (#290). "+
			"If it makes no harness itself, have it call t.Parallel() instead of parallel(t) or holdHarnesses. "+
			"If it does, add it to slotOwners and say why", above)
	}
	parallelSlotsMu.Lock()
	for range n {
		parallelSlots <- struct{}{}
	}
	parallelSlotsMu.Unlock()
	slotHolders.hold(name)
	// Run last: once the harnesses' connections are closed, and their databases
	// are being dropped, or are gone.
	t.Cleanup(func() {
		slotHolders.release(name)
		for range n {
			<-parallelSlots
		}
	})
}

// rotateAll does the worker's part of rotation: it runs every rotation job
// queued so far, once each, as the worker would, and returns what each
// did, by binding. Rotating is idempotent, so it may see a binding again.
func (h *harness) rotateAll() map[uuid.UUID]error {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT DISTINCT (args->>'bindingId')::uuid FROM river_job WHERE kind = $1`,
		bindings.RotateArgs{}.Kind())
	if err != nil {
		h.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		h.t.Fatal(err)
	}
	// The worker's jobs would complete; these never run on River, so
	// clear them for the next call.
	h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.RotateArgs{}.Kind())
	out := map[uuid.UUID]error{}
	for _, id := range ids {
		_, out[id] = h.rotator.Rotate(h.t.Context(), id)
	}
	return out
}

// cleanAll does the worker's part of cleanup: it runs every cleanup job
// queued so far, once each, and returns what each did, by binding.
func (h *harness) cleanAll() map[uuid.UUID]cleanupOutcome {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT DISTINCT (args->>'bindingId')::uuid FROM river_job WHERE kind = $1`,
		bindings.CleanupArgs{}.Kind())
	if err != nil {
		h.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		h.t.Fatal(err)
	}
	h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.CleanupArgs{}.Kind())
	out := map[uuid.UUID]cleanupOutcome{}
	for _, id := range ids {
		res, err := h.rotator.Cleanup(h.t.Context(), id)
		out[id] = cleanupOutcome{res, err}
	}
	return out
}

// selfRotateQueued does the worker's part of self-rotation for the looks
// queued so far, such as by a sync: it runs each once, as the worker
// would, and returns the self-rotations it looked at.
func (h *harness) selfRotateQueued() []uuid.UUID {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT DISTINCT (args->>'selfRotationId')::uuid FROM river_job WHERE kind = $1`,
		selfrotation.CheckArgs{}.Kind())
	if err != nil {
		h.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		h.t.Fatal(err)
	}
	h.exec(`DELETE FROM river_job WHERE kind = $1`, selfrotation.CheckArgs{}.Kind())
	for _, id := range ids {
		if _, err := h.selfRotator.Check(h.t.Context(), id, false); err != nil {
			h.t.Fatalf("self-rotation %s: %v", id, err)
		}
	}
	return ids
}

type cleanupOutcome struct {
	bindings.CleanupResult
	err error
}

// testMasterKey is a fresh master key for one test.
func testMasterKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, secretbox.KeySize)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// deliverAll does the worker's part of the notification pipeline: it
// delivers every notification event queued so far. Delivering is
// idempotent, so it may see an event again.
func (h *harness) deliverAll() {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT (args->>'eventId')::uuid FROM river_job
		WHERE kind = $1 ORDER BY id`, notify.DeliverArgs{}.Kind())
	if err != nil {
		h.t.Fatal(err)
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			h.t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	for _, id := range ids {
		if err := h.deliverer.Deliver(h.t.Context(), id, false); err != nil {
			h.t.Fatalf("deliver notification event %s: %v", id, err)
		}
	}
}

// newBrowser returns a client with its own cookie jar that, like a test
// inspecting each hop, doesn't follow redirects.
func newBrowser(t *testing.T, srv *httptest.Server) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	// srv.Client returns the same client every time, so copy it: each
	// browser needs its own cookie jar.
	c := *srv.Client()
	c.Jar = jar
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

// response is an HTTP response, read in full.
type response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
	cookies    []*http.Cookie
	method     string
	path       string
}

func (h *harness) do(c *http.Client, method, target string, header http.Header) *response {
	h.t.Helper()
	return h.send(c, method, target, header, nil)
}

func (h *harness) send(c *http.Client, method, target string, header http.Header, reqBody io.Reader) *response {
	h.t.Helper()
	if !strings.HasPrefix(target, "https://") {
		target = h.base + target
	}
	req, err := http.NewRequestWithContext(h.t.Context(), method, target, reqBody)
	if err != nil {
		h.t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	res, err := c.Do(req)
	if err != nil {
		h.t.Fatalf("%s %s: %v", method, target, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		h.t.Fatalf("%s %s: read body: %v", method, target, err)
	}
	return &response{
		StatusCode: res.StatusCode,
		Header:     res.Header,
		Body:       body,
		cookies:    res.Cookies(),
		method:     method,
		path:       req.URL.Path,
	}
}

func (h *harness) get(c *http.Client, target string) *response {
	h.t.Helper()
	return h.do(c, http.MethodGet, target, nil)
}

var fakeLink = regexp.MustCompile(`href="([^"]+)" data-identity="([a-z]+)"`)

// startSignIn follows GET /auth/login to the fake sign-in page and returns
// the callback URL for the identity with key.
func (h *harness) startSignIn(c *http.Client, key string) string {
	h.t.Helper()
	return h.startSignInAt(c, "/api/v1/auth/login", key)
}

// startSignInAt is startSignIn from login, a GET /auth/login target with
// its query.
func (h *harness) startSignInAt(c *http.Client, login, key string) string {
	h.t.Helper()
	res := h.get(c, login)
	wantStatus(h.t, res, http.StatusFound)
	h.lastLogin = res
	page := h.get(c, res.Header.Get("Location"))
	wantStatus(h.t, page, http.StatusOK)
	for _, m := range fakeLink.FindAllStringSubmatch(string(page.Body), -1) {
		if m[2] == key {
			return html.UnescapeString(m[1])
		}
	}
	h.t.Fatalf("the fake sign-in page has no identity %q:\n%s", key, page.Body)
	return ""
}

// signIn signs c in as the fake identity with key and returns the
// callback's response.
func (h *harness) signIn(c *http.Client, key string) *response {
	h.t.Helper()
	return h.get(c, h.startSignIn(c, key))
}

func (h *harness) me(c *http.Client) (api.Me, *response) {
	h.t.Helper()
	res := h.get(c, "/api/v1/me")
	var me api.Me
	if res.StatusCode == http.StatusOK {
		if err := json.Unmarshal(res.Body, &me); err != nil {
			h.t.Fatal(err)
		}
	}
	return me, res
}

func wantStatus(t *testing.T, res *response, want int) {
	t.Helper()
	if res.StatusCode != want {
		t.Fatalf("%s %s: status %d, want %d\n%s", res.method, res.path, res.StatusCode, want, res.Body)
	}
}

// wantSignInError checks that res redirects to the web app's sign-in page
// with reason.
func wantSignInError(t *testing.T, h *harness, res *response, reason signin.Reason) {
	t.Helper()
	wantStatus(t, res, http.StatusFound)
	want := h.base + "/sign-in?" + url.Values{"error": {string(reason)}}.Encode()
	if got := res.Header.Get("Location"); got != want {
		t.Errorf("Location = %q, want %q", got, want)
	}
	if c := findCookie(res, session.CookieName); c != nil && c.MaxAge >= 0 {
		t.Errorf("a failed sign-in set a session cookie")
	}
}

func findCookie(res *response, name string) *http.Cookie {
	for _, c := range res.cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// count runs a SELECT count(*) query.
func (h *harness) count(query string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.pool.QueryRow(h.t.Context(), query, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *harness) exec(query string, args ...any) {
	h.t.Helper()
	if _, err := h.pool.Exec(h.t.Context(), query, args...); err != nil {
		h.t.Fatal(err)
	}
}
