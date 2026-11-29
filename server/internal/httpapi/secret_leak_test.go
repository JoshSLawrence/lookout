package httpapi_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/reseal"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
)

// canaries are made-up credentials, by name, that a test enters or has
// the fake Graph generate, so a leak sweep can look for them.
type canaries map[string]string

// add makes a new canary called name, unique to this run, and returns it.
// Its random part starts within its first inPart characters, so that the
// part the sweep looks for on its own differs between canaries, whatever
// they're called: a partial echo of one is reported against that one, and
// one test's canary isn't taken for part of another's. It draws again in the
// rare case that the part is another canary's of the test.
func (c canaries) add(t *testing.T, name string) string {
	t.Helper()
	for range 10 {
		b := make([]byte, 12)
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		x := hex.EncodeToString(b)
		v := "canary" + x[:inPart-len("canary")] + "-" + strings.ReplaceAll(name, " ", "-") + "-" + x[inPart-len("canary"):]
		if !slices.ContainsFunc(slices.Collect(maps.Values(c)), func(o string) bool { return o[:inPart] == v[:inPart] }) {
			c[name] = v
			return v
		}
	}
	t.Fatalf("canary %q starts as another of the test's does, however it's drawn: the part the sweep looks for on its own must start with its random part", name)
	return ""
}

// TestLeakSweepFindsPlantedCanaries proves the sweep isn't vacuous: a
// canary planted in a text column, a bytea column, a River job's
// arguments, a log line, a response and an error is found in each, in the
// encoding it was stored in.
func TestLeakSweepFindsPlantedCanaries(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	sw := newLeakSweep(h)
	sw.log("the standard log", stdLog.tap(t))
	c := canaries{}
	for _, stmt := range []string{
		`CREATE TABLE leak_probe (t text, b bytea)`,
		`GRANT SELECT ON leak_probe TO ` + pgx.Identifier{h.db.AppRole}.Sanitize(),
	} {
		if _, err := h.db.Owner.Exec(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.db.Owner.Exec(t.Context(), `INSERT INTO leak_probe VALUES ($1, $2)`, c.add(t, "text"), []byte(c.add(t, "bytea"))); err != nil {
		t.Fatal(err)
	}
	jobs, err := river.NewClient(riverpgxv5.New(h.pool), &river.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.Insert(t.Context(), leakProbeArgs{Probe: c.add(t, "job")}, nil); err != nil {
		t.Fatal(err)
	}
	_, _ = h.logs.Write([]byte(`{"level":"DEBUG","msg":"probe","x":"` + c.add(t, "log") + `"}` + "\n"))
	// As package net/http logs what it can't use of an answer.
	log.Printf("Unsolicited response received on idle HTTP channel starting with %q", c.add(t, "standard log"))
	sw.keep(&response{Header: http.Header{"Location": {"https://example/?v=" + url.QueryEscape(c.add(t, "header"))}}})
	sw.err("probe", errors.New("wrapped: "+c.add(t, "error")))
	// The start of one, after a word, as an answer may echo it as a code,
	// and as a store may hold it: in a bytea column, or in base64.
	sw.err("probe in part", errors.New("Error"+c.add(t, "part")[:inPart]))
	if _, err := h.db.Owner.Exec(t.Context(), `INSERT INTO leak_probe (b) VALUES ($1)`, []byte("Error"+c.add(t, "bytea part")[:inPart])); err != nil {
		t.Fatal(err)
	}
	sw.err("probe in part, in base64", errors.New("Error "+base64.StdEncoding.EncodeToString([]byte(c.add(t, "base64 part")[:inPart]))))
	// An email whose send fails still counts.
	h.mail.SetFail(func(mail.Connection, mail.Message) error { return mail.Permanent(errors.New("refused")) })
	if err := h.mail.Send(t.Context(), mail.Connection{Sender: "lookout@contoso.example"},
		mail.Message{To: "avery@contoso.example", Subject: "probe", Text: c.add(t, "failed email")}); err == nil {
		t.Fatal("the failing send succeeded")
	}
	h.mail.SetFail(nil)

	want := map[string]string{
		"text": "table leak_probe", "bytea": "table leak_probe", "job": "table river_job", "log": "Lookout's logs",
		"header": "the HTTP responses", "error": "the errors returned", "failed email": "the emails",
		"standard log": "the standard log", "part": "the errors returned",
		"bytea part": "table leak_probe", "base64 part": "the errors returned",
	}
	got := map[string]string{}
	for _, f := range sw.find(c) {
		got[f.value] = f.where
	}
	for name, where := range want {
		if got[name] != where {
			t.Errorf("canary %q planted in %s was found in %q", name, where, got[name])
		}
	}

	// A known leak that happens is an expected failure, not a leak; one
	// that doesn't is stale, so its entry gets removed once it's fixed.
	r := sw.evaluate(c, []knownLeak{
		{value: "log", where: "Lookout's logs", reason: "deliberate, for this self-test"},
		{value: "text", where: "Lookout's logs", reason: "deliberate, and never happens"},
	})
	if len(r.expected) != 1 || !strings.Contains(r.expected[0], `"log"`) {
		t.Errorf("expected failures = %q, want only the log canary's", r.expected)
	}
	if len(r.stale) != 1 || r.stale[0].value != "text" {
		t.Errorf("stale known leaks = %+v, want only the one that never happens", r.stale)
	}
	if slices.ContainsFunc(r.leaks, func(f finding) bool { return f.value == "log" }) || len(r.leaks) != len(want)-1 {
		t.Errorf("leaks = %v, want every planted canary but the known one", r.leaks)
	}
}

// TestConnectionClientSecretsNeverLeak enters connection client secrets,
// Entra connection and Mail connection, through every path the API
// offers, and through their failures: refused registrations, edits with a
// wrong client secret, a connection that stops working, failed test
// emails, client secrets that stop decrypting and are entered again, and
// a reseal under a new master key version. Then it sweeps the database,
// River's jobs, every log line at every level, every response and every
// email for each value: it may exist only sealed.
func TestConnectionClientSecretsNeverLeak(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	sw := newLeakSweep(h)
	c := canaries{}
	ctx := t.Context()
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	base := "/api/v1/orgs/contoso/entra-tenants"
	contoso := contosoSeed.TenantID
	one := base + "/" + contoso.String()

	// Registrations Entra refuses: a wrong client secret, a client ID
	// that isn't there, an unknown tenant, and one with no admin consent.
	for _, req := range []api.RegisterEntraTenantRequest{
		{TenantId: contoso, DisplayName: "Contoso", ClientId: contosoSeed.ClientID, ClientSecret: ptr(c.add(t, "register wrong secret")), UsersMaySignIn: new(true)},
		{TenantId: contoso, DisplayName: "Contoso", ClientId: uuid.New(), ClientSecret: ptr(c.add(t, "register unknown client"))},
		{TenantId: uuid.New(), DisplayName: "Nowhere", ClientId: uuid.New(), ClientSecret: ptr(c.add(t, "register unknown tenant"))},
	} {
		wantError(t, sw.keep(h.call(avery, http.MethodPost, base, req)), http.StatusBadRequest, "connection_failed")
	}
	tailspin := azure.FakeTenants[2]
	h.graph.SetWriteMode(tailspin.TenantID, azure.WriteModeInsufficient)
	h.graph.SetClientSecret(tailspin.TenantID, c.add(t, "register without consent"))
	wantError(t, sw.keep(h.call(avery, http.MethodPost, base, api.RegisterEntraTenantRequest{
		TenantId: tailspin.TenantID, DisplayName: "Tailspin", ClientId: tailspin.ClientID, ClientSecret: ptr(c["register without consent"]),
	})), http.StatusBadRequest, "connection_not_consented")

	// Contoso registers with its first client secret and syncs.
	h.graph.SetClientSecret(contoso, c.add(t, "entra first"))
	wantStatus(t, sw.keep(h.call(avery, http.MethodPost, base, api.RegisterEntraTenantRequest{
		TenantId: contoso, DisplayName: "Contoso", ClientId: contosoSeed.ClientID, ClientSecret: ptr(c["entra first"]),
	})), http.StatusCreated)
	h.sync(contoso)
	// Fabrikam too, so the start-up reseal below has a connection that
	// still decrypts, and doesn't take the master key for a wrong one.
	h.graph.SetClientSecret(fabrikamSeed.TenantID, c.add(t, "entra fabrikam"))
	wantStatus(t, sw.keep(h.call(avery, http.MethodPost, base, api.RegisterEntraTenantRequest{
		TenantId: fabrikamSeed.TenantID, DisplayName: "Fabrikam", ClientId: fabrikamSeed.ClientID, ClientSecret: ptr(c["entra fabrikam"]),
	})), http.StatusCreated)

	// Entra stops accepting it: Test connection says so, and the sync
	// fails and stores why.
	h.graph.SetClientSecret(contoso, "not-a-canary-only-entra-knows-this")
	wantStatus(t, sw.keep(h.call(avery, http.MethodPost, one+"/test", nil)), http.StatusOK)
	_, err := h.syncer.Sync(ctx, contoso)
	sw.err("sync with a client secret Entra refuses", err)
	sw.keep(h.get(avery.Client, one))
	if e := h.entraTenant(avery, "contoso", contoso).Sync.LastError; e == nil {
		t.Fatal("the failed sync stored no error: the test didn't reach that path")
	}

	// Edits Entra refuses leave the stored client secret alone.
	wantError(t, sw.keep(h.call(avery, http.MethodPatch, one, api.UpdateEntraTenantRequest{ClientSecret: ptr(c.add(t, "entra edit wrong secret"))})),
		http.StatusBadRequest, "connection_failed")
	wantError(t, sw.keep(h.call(avery, http.MethodPatch, one, api.UpdateEntraTenantRequest{
		ClientId: new(uuid.New()), ClientSecret: ptr(c.add(t, "entra edit wrong client")),
	})), http.StatusBadRequest, "connection_failed")
	// The client secret is entered again, as after rotating it in Entra.
	h.graph.SetClientSecret(contoso, c.add(t, "entra second"))
	wantStatus(t, sw.keep(h.call(avery, http.MethodPatch, one, api.UpdateEntraTenantRequest{ClientSecret: ptr(c["entra second"])})), http.StatusOK)
	h.sync(contoso)

	// The Mail connection: refused, set, entered again, and its test
	// emails, sent and failing.
	const mailPath = "/api/v1/orgs/contoso/mail-connection"
	bad := mailSettings(ptr(c.add(t, "mail refused sender")))
	bad.SenderMailbox = "not a mailbox"
	wantError(t, sw.keep(h.call(avery, http.MethodPut, mailPath, bad)), http.StatusBadRequest, "invalid_sender_mailbox")
	wantStatus(t, sw.keep(h.call(avery, http.MethodPut, mailPath, mailSettings(ptr(c.add(t, "mail first"))))), http.StatusOK)
	wantStatus(t, sw.keep(h.call(avery, http.MethodPut, mailPath, mailSettings(ptr(c.add(t, "mail second"))))), http.StatusOK)
	wantStatus(t, sw.keep(h.call(avery, http.MethodPost, mailPath+"/test", api.SendTestEmailRequest{To: "avery@contoso.example"})), http.StatusOK)
	h.mail.SetFail(func(conn mail.Connection, _ mail.Message) error {
		return mail.Permanent(errors.New("sendMail as " + conn.Sender + " answered HTTP 401 (InvalidAuthenticationToken)"))
	})
	wantStatus(t, sw.keep(h.call(avery, http.MethodPost, mailPath+"/test", api.SendTestEmailRequest{To: "avery@contoso.example"})), http.StatusOK)
	h.mail.SetFail(nil)

	// A Key Vault connection: refused, added, entered again, tested while Entra
	// takes it and while it doesn't, and a vault reached with it while it
	// fails.
	h.spaceKeyVaultChecks()
	const writers = "/api/v1/orgs/contoso/key-vault-connections"
	writer := api.CreateKeyVaultConnectionRequest{DisplayName: "Vault writer", TenantId: contoso, ClientId: uuid.New()}
	for what, p := range map[string]azure.ConnectionProblem{
		"key vault wrong secret": azure.ProblemInvalidSecret, "key vault expired secret": azure.ProblemSecretExpired, "key vault unreachable": azure.ProblemUnreachable,
	} {
		h.keyVault.RejectConnection(writer.ClientId, p)
		writer.ClientSecret = ptr(c.add(t, what))
		wantError(t, sw.keep(h.call(avery, http.MethodPost, writers, writer)), http.StatusBadRequest, "connection_failed")
	}
	h.keyVault.RejectConnection(writer.ClientId, "")
	writer.ClientSecret = ptr(c.add(t, "key vault two lines") + "\nx")
	wantError(t, sw.keep(h.call(avery, http.MethodPost, writers, writer)), http.StatusBadRequest, "invalid_client_secret")
	writer.ClientSecret = ptr(c.add(t, "key vault taken"))
	writer.ClientId = contosoSeed.ClientID
	wantError(t, sw.keep(h.call(avery, http.MethodPost, writers, writer)), http.StatusConflict, "client_id_in_use")
	writer.ClientId, writer.ClientSecret = uuid.New(), ptr(c.add(t, "key vault first"))
	created := sw.keep(h.call(avery, http.MethodPost, writers, writer))
	wantStatus(t, created, http.StatusCreated)
	kv := decode[api.KeyVaultConnection](t, created)
	oneWriter := writers + "/" + kv.Id.String()
	wantStatus(t, sw.keep(h.call(avery, http.MethodPatch, oneWriter, api.UpdateKeyVaultConnectionRequest{Version: 1, ClientSecret: ptr(c.add(t, "key vault second"))})), http.StatusOK)
	wantError(t, sw.keep(h.call(avery, http.MethodPatch, oneWriter, api.UpdateKeyVaultConnectionRequest{Version: 1, ClientSecret: ptr(c.add(t, "key vault stale"))})),
		http.StatusConflict, "key_vault_connection_changed")
	wantStatus(t, sw.keep(h.call(avery, http.MethodPost, oneWriter+"/test", nil)), http.StatusOK)
	vault := api.RegisterKeyVaultRequest{Name: "Payments", VaultUri: testVault, Connection: *keyVaultRef(kv.Id), Sharing: allTeams()}
	h.keyVault.RejectConnection(kv.ClientId, azure.ProblemInvalidSecret)
	wantStatus(t, sw.keep(h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/key-vaults", vault)), http.StatusBadGateway)
	h.keyVault.RejectConnection(kv.ClientId, "")
	wantStatus(t, sw.keep(h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/key-vaults", vault)), http.StatusCreated)

	// The client secrets stop decrypting: the start-up reseal marks them
	// unreadable and logs it, a sync and an email through them fail, and an
	// Organization admin enters each again.
	h.exec(tamperEntra, contoso)
	h.exec(tamperMail, org.Id)
	h.exec(`UPDATE key_vault_connections SET `+tamper+` WHERE id = $1`, kv.Id)
	startup := &lockedBuffer{}
	sw.log("the start-up reseal's logs", startup)
	sw.err("start-up reseal", reseal.Secrets(ctx, h.pool, h.keys, logging.New(startup, slog.LevelDebug)))
	if u := h.entraTenant(avery, "contoso", contoso).Connection.ClientSecretUnreadable; u == nil {
		t.Fatal("the tampered Entra connection wasn't marked unreadable, so the test didn't reach that path")
	}
	_, err = h.syncer.Sync(ctx, contoso)
	sw.err("sync with a client secret that doesn't decrypt", err)
	sw.keep(h.call(avery, http.MethodPost, mailPath+"/test", api.SendTestEmailRequest{To: "avery@contoso.example"}))
	sw.keep(h.get(avery.Client, one))
	sw.keep(h.get(avery.Client, mailPath))
	if u := decode[api.KeyVaultConnection](t, sw.keep(h.get(avery.Client, oneWriter))).ClientSecretUnreadable; u == nil {
		t.Fatal("the tampered Key Vault connection wasn't marked unreadable, so the test didn't reach that path")
	}
	wantStatus(t, sw.keep(h.call(avery, http.MethodPatch, oneWriter, api.UpdateKeyVaultConnectionRequest{Version: 2, ClientSecret: ptr(c.add(t, "key vault third"))})), http.StatusOK)
	h.graph.SetClientSecret(contoso, c.add(t, "entra third"))
	wantStatus(t, sw.keep(h.call(avery, http.MethodPatch, one, api.UpdateEntraTenantRequest{ClientSecret: ptr(c["entra third"])})), http.StatusOK)
	wantStatus(t, sw.keep(h.call(avery, http.MethodPut, mailPath, mailSettings(ptr(c.add(t, "mail third"))))), http.StatusOK)
	h.sync(contoso)
	// Emails go out before the reseal below, after which the harness's
	// master key no longer opens the Mail connection.
	h.deliverAll()

	// The worker reseals them all under a new master key version.
	rotated, _ := masterKeys(h)
	sw.err("reseal under a new master key", reseal.Secrets(ctx, h.pool, rotated, logging.New(startup, slog.LevelDebug)))
	if n := h.count(`SELECT count(*) FROM entra_tenants WHERE client_secret_key_version = 2`); n != 2 {
		t.Fatal("the reseal didn't reseal the Entra connection, so the test didn't reach that path")
	}

	if n := h.count(`SELECT count(*) FROM key_vault_connections WHERE client_secret_key_version = 2`); n != 1 {
		t.Fatal("the reseal didn't reseal the Key Vault connection, so the test didn't reach that path")
	}

	for _, path := range []string{base, one, mailPath, writers, oneWriter, "/api/v1/orgs/contoso/key-vaults", "/api/v1/orgs/contoso/audit", "/api/v1/orgs/contoso/notification-deliveries",
		"/api/v1/orgs/contoso/app-registrations"} {
		sw.keep(h.get(avery.Client, path))
	}
	if !strings.Contains(startup.String(), "can't decrypt") || !strings.Contains(h.logs.String(), "refused an Entra connection") {
		t.Fatal("the captured logs don't hold the refusals and the reseal: they aren't the services'")
	}
	sw.check(c)
}

// generated returns the values a selfRotationGraph recorded, as canaries.
func generated(g *selfRotationGraph) canaries {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := canaries{}
	for i, v := range g.values {
		out[fmt.Sprintf("generated value %d", i+1)] = v
	}
	return out
}

// retryWhenAsked is a River retry policy that leaves a failed job waiting
// until the test retries it, instead of River's backoff, so each failure
// path runs once, under the fault the test set up for it.
type retryWhenAsked struct{}

func (retryWhenAsked) NextRetry(*rivertype.JobRow) time.Time { return time.Now().Add(24 * time.Hour) }

// riverWorker is a River client working jobs as the worker command's
// does: River runs each job, and records its errors on the job itself.
type riverWorker struct {
	t      *testing.T
	pool   *pgxpool.Pool
	client *river.Client[pgx.Tx]
	stop   func()
}

// startRiverWorker starts a River client with the workers register adds,
// and notification delivery, logging to a buffer the sweep searches.
func startRiverWorker(t *testing.T, h *harness, sw *leakSweep, name string, register func(*river.Workers)) *riverWorker {
	t.Helper()
	logs := &lockedBuffer{}
	sw.log(name+"'s River logs", logs)
	workers := river.NewWorkers()
	register(workers)
	river.AddWorker(workers, &notify.Worker{Deliverer: h.deliverer})
	client, err := river.NewClient(riverpgxv5.New(h.pool), &river.Config{
		Logger:            logging.New(logs, slog.LevelDebug),
		Queues:            map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 1}, bindings.QueueRotations: {MaxWorkers: 1}},
		Workers:           workers,
		RetryPolicy:       retryWhenAsked{},
		FetchCooldown:     20 * time.Millisecond,
		FetchPollInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
			defer cancel()
			if err := client.Stop(ctx); err != nil {
				t.Errorf("stop River: %v", err)
			}
		}
	}
	t.Cleanup(stop)
	return &riverWorker{t: t, pool: h.pool, client: client, stop: stop}
}

// run has River work the job for args: the one queue queues, as the API
// does, if queue isn't nil; or else one run queues now; or, if River
// already holds that job waiting for a retry, that one, retried, as the API
// does when it asks for a rotation. It waits for River to work it, and
// returns the error River recorded for that attempt, or nil if it completed.
// args is called after queue.
func (w *riverWorker) run(what string, args func() river.JobArgs, queue func()) error {
	t := w.t
	t.Helper()
	ctx := t.Context()
	// The attempts of the jobs there are, before queue may bring one
	// forward and River work it.
	attempts := map[int64]int{}
	rows, err := w.pool.Query(ctx, `SELECT id, attempt FROM river_job`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var attempt int
		if err := rows.Scan(&id, &attempt); err != nil {
			t.Fatal(err)
		}
		attempts[id] = attempt
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if queue != nil {
		queue()
	}
	// The job queued above, or the one waiting for a retry, is the one
	// the unique insert finds; a job from before this run is retried, if
	// nothing has yet.
	res, err := w.client.Insert(ctx, args(), nil)
	if err != nil {
		t.Fatalf("%s: queue the job: %v", what, err)
	}
	job := res.Job
	before, old := attempts[job.ID]
	if old {
		if job, err = w.client.JobRetry(ctx, job.ID); err != nil {
			t.Fatalf("%s: retry the job: %v", what, err)
		}
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if job, err = w.client.JobGet(ctx, job.ID); err != nil {
			t.Fatalf("%s: read the job: %v", what, err)
		}
		if job.Attempt > before && job.State != rivertype.JobStateRunning && job.State != rivertype.JobStateAvailable {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: timed out waiting for River to work job %d (%s, attempt %d)", what, job.ID, job.State, job.Attempt)
		}
	}
	if job.State == rivertype.JobStateCompleted {
		return nil
	}
	if len(job.Errors) == 0 {
		t.Fatalf("%s: job %d is %s with no error recorded", what, job.ID, job.State)
	}
	return errors.New(job.Errors[len(job.Errors)-1].Error)
}

// failInserts makes every insert into table fail, as a database error
// would, until the test ends or the returned func runs.
func failInserts(t *testing.T, h *harness, table string) (restore func()) {
	t.Helper()
	fn := "leak_test_fail_" + table
	for _, stmt := range []string{
		`CREATE FUNCTION ` + fn + `() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'leak test: refusing the insert'; END $$`,
		`CREATE TRIGGER ` + fn + ` BEFORE INSERT ON ` + pgx.Identifier{table}.Sanitize() + ` FOR EACH ROW EXECUTE FUNCTION ` + fn + `()`,
	} {
		if _, err := h.db.Owner.Exec(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	done := false
	restore = func() {
		if !done {
			done = true
			if _, err := h.db.Owner.Exec(t.Context(), `DROP TRIGGER `+fn+` ON `+pgx.Identifier{table}.Sanitize()+`; DROP FUNCTION `+fn); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Cleanup(restore)
	return restore
}

// TestRotationFailurePathsNeverLeakValues runs a binding's rotations
// through each way one can fail after Graph has created a value, or may
// have: an addPassword answer lost on the way back, a database error
// recording the pending client secret, a Key Vault write that fails when
// removing the new client secret fails too, a database error recording the
// rotation after the Key Vault write, recovery from that and from a
// crashed rotation, and the binding becoming failing. A real River client
// works each rotation job, as the worker does, and records its errors
// itself. Then it sweeps everything for every generated value.
func TestRotationFailurePathsNeverLeakValues(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	sw := newLeakSweep(h)
	graph := &selfRotationGraph{Graph: h.graph}
	rotator, err := bindings.NewRotator(h.pool, bindings.RotatorOptions{
		Keys: h.keys, Graph: graph, KeyVault: h.keyVault, Recorder: h.recorder, PublicBaseURL: h.base,
		Log: logging.New(h.logs, slog.LevelDebug),
	})
	if err != nil {
		t.Fatal(err)
	}
	rotator.RemoveWait = 5 * time.Millisecond
	w := startRiverWorker(t, h, sw, "the rotation worker", func(ws *river.Workers) {
		river.AddWorker(ws, &bindings.RotateWorker{Rotator: rotator})
	})
	var b api.RotationBinding
	// queued is how the next rotation is asked for, as the API does: the
	// binding's creation, or a forced rotation.
	var queued func()
	// runJobs asks for the rotation, has River work its job, and returns
	// the error River recorded.
	runJobs := func(what string) error {
		t.Helper()
		q := queued
		queued = nil
		return w.run(what, func() river.JobArgs { return bindings.RotateArgs{BindingID: b.Id} }, q)
	}
	force := func(b api.RotationBinding) {
		t.Helper()
		queued = func() {
			wantStatus(t, sw.keep(h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil)), http.StatusAccepted)
		}
	}
	wantMessage := func(what string, err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v, want an error saying %q: the test didn't reach that path", what, err, want)
		}
	}

	// The binding's first rotation, which creating it queues, succeeds.
	queued = func() {
		res := sw.keep(o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"}}))
		wantStatus(t, res, http.StatusCreated)
		b = decode[api.RotationBinding](t, res)
	}
	if err := runJobs("first rotation"); err != nil {
		t.Fatal(err)
	}

	// Graph creates a client secret but its answer is lost: Lookout finds
	// it and removes it.
	h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
	force(b)
	wantMessage("lost answer", runJobs("lost answer"), "found and removed")

	// The pending client secret can't be recorded.
	restore := failInserts(t, h, "rotation_pending_client_secrets")
	force(b)
	wantMessage("pending insert failure", runJobs("pending insert failure"), "couldn't record the rotation in its database")
	restore()

	// The Key Vault write fails, and so does removing the new client
	// secret.
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultFailed)
	h.graph.FailNextRemovePasswords(o.contoso, 4)
	force(b)
	wantMessage("Key Vault and removal failure", runJobs("Key Vault and removal failure"), "couldn't remove the client secret it had just created")
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, "")

	// The value reaches Key Vault, but recording the rotation fails; the
	// next rotation recovers its pending client secret.
	restore = failInserts(t, h, "binding_client_secrets")
	force(b)
	if err := runJobs("recording failure"); err == nil {
		t.Fatal("recording the rotation succeeded: the test didn't reach that path")
	}
	restore()
	// Its lease is left behind, as by a worker that died: let it expire.
	h.exec(`UPDATE rotation_bindings SET rotation_started_at = now() - interval '1 hour' WHERE id = $1 AND rotation_lease IS NOT NULL`, b.Id)
	force(b)
	if err := runJobs("recovery"); err != nil {
		t.Fatalf("recovery: %v", err)
	}

	// A crashed rotation, as TestRotationRecoversAfterACrash leaves it.
	name := "Lookout: " + b.KeyVaultSecretName + " " + time.Now().UTC().Format(time.DateOnly)
	crashed := h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: name, Lifetime: 180 * 24 * time.Hour})
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now() - interval '1 hour', rotation_lease_secs = $4,
		rotation_attempt_name = $2, rotation_attempt_end = $3, rotation_requested_at = now() - interval '1 hour' WHERE id = $1`,
		b.Id, name, *crashed.End, bindings.LeaseSecs(rotator.PropagationWait()))
	force(b)
	if err := runJobs("crash recovery"); err != nil {
		t.Fatalf("crash recovery: %v", err)
	}

	// Failures in a row make it failing, which emails Rotation failed.
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultForbidden)
	for i := range bindings.MaxFailures {
		force(b)
		wantMessage("Key Vault refusal", runJobs("Key Vault refusal "+string(rune('1'+i))), "Key Vault")
	}
	w.stop()

	h.deliverAll()
	for _, path := range []string{appPath(o.hr.Id), "/api/v1/orgs/contoso/audit", "/api/v1/orgs/contoso/app-registrations",
		"/api/v1/orgs/contoso/notification-deliveries"} {
		sw.keep(h.get(o.avery.Client, path))
	}
	if len(h.mail.Sent()) == 0 {
		t.Fatal("no email was sent: the sweep has none to search")
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = $1 AND cardinality(errors) > 0`, bindings.RotateArgs{}.Kind()); n == 0 {
		t.Fatal("River recorded no rotation errors: the sweep has none to search")
	}
	values := generated(graph)
	// The first rotation, the pending insert failure, the Key Vault
	// failure, the recording failure, the recovery, the crash recovery
	// and the failing ones each made one.
	if want := 6 + bindings.MaxFailures; len(values) != want {
		t.Fatalf("Graph generated %d values, want %d", len(values), want)
	}
	for _, v := range h.keyVault.AllValues() {
		if !slices.Contains(slices.Collect(maps.Values(values)), v.Reveal()) {
			t.Fatal("Key Vault got a value Graph didn't generate for the rotator")
		}
	}
	values["Mail connection client secret"] = mailSecret
	sw.check(values)
}

// TestSelfRotationFailurePathsNeverLeakValues runs connection
// self-rotations through each way one can fail after Graph has created a
// value, or may have: an addPassword answer lost on the way back, a token
// check that never passes, with and without removing the new client
// secret failing, a rotation interrupted mid-way and finished later, and a
// pending client secret that no longer decrypts. A real River client works
// each look, as the worker does, and records its errors itself. Then it
// sweeps everything for every generated value.
func TestSelfRotationFailurePathsNeverLeakValues(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	ctx := t.Context()
	sw := newLeakSweep(h)
	contoso := o.contoso
	graph := &selfRotationGraph{Graph: h.graph}
	// newRotator is the worker's self-rotator with keys. Its clock runs
	// days ahead, which each forced look moves on, so the connection is
	// due again, as a rotation River's jobs never force.
	var days atomic.Int64
	newRotator := func(keys *secretbox.Keyring) *selfrotation.Rotator {
		r, err := selfrotation.NewRotator(h.pool, selfrotation.RotatorOptions{
			Keys: keys, Graph: graph, KeyVault: h.keyVault, Recorder: h.recorder, PublicBaseURL: h.base, Log: logging.New(h.logs, slog.LevelDebug),
		})
		if err != nil {
			t.Fatal(err)
		}
		r.VerifyFor, r.VerifyEvery, r.RemoveWait = h.selfRotator.VerifyFor, h.selfRotator.VerifyEvery, h.selfRotator.RemoveWait
		r.Now = func() time.Time { return time.Now().AddDate(0, 0, int(days.Load())) }
		return r
	}
	startWorker := func(name string, keys *secretbox.Keyring) *riverWorker {
		r := newRotator(keys)
		return startRiverWorker(t, h, sw, name, func(ws *river.Workers) {
			river.AddWorker(ws, &selfrotation.CheckWorker{Rotator: r})
		})
	}
	w := startWorker("the self-rotation worker", h.keys)
	id := h.entraSelfRotationID(contoso)
	check := func(what string, force bool) error {
		t.Helper()
		if force {
			days.Add(160)
		}
		return w.run(what, func() river.JobArgs { return selfrotation.CheckArgs{SelfRotationID: id} }, nil)
	}
	wantMessage := func(what string, err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v, want an error saying %q: the test didn't reach that path", what, err, want)
		}
	}
	if err := check("first look", false); err != nil {
		t.Fatal(err)
	}

	h.graph.LoseNextAddPasswordAnswers(contoso, 1)
	wantMessage("lost answer", check("lost answer", true), "found and removed")

	h.graph.RejectNewClientSecrets(contoso, true)
	wantMessage("token check", check("token check", true), "Lookout removed it and keeps the current one, and will try again")
	h.graph.RejectNewClientSecrets(contoso, false)

	if err := check("success", true); err != nil {
		t.Fatalf("success: %v", err)
	}

	// A rotation interrupted after storing its pending client secret,
	// finished by the next look.
	interrupted := map[string]string{"interrupted": h.interruptEntraSelfRotation(id, contoso).Reveal()}
	if err := check("finishing an interrupted rotation", true); err != nil {
		t.Fatalf("finishing an interrupted rotation: %v", err)
	}

	// A token check that fails, and then removing the new client secret
	// fails too, so it stays pending.
	// The clock moved on, so the same look also cleans up superseded
	// client secrets, whose removals fail too.
	h.graph.RejectNewClientSecrets(contoso, true)
	h.graph.FailNextRemovePasswords(contoso, 20)
	wantMessage("token check and removal", check("token check and removal", true), "Lookout keeps the current one")
	if !strings.Contains(h.logs.String(), "couldn't remove the client secret a failed self-rotation created") {
		t.Fatal("removing the new client secret didn't fail: the test didn't reach that path")
	}
	h.graph.FailNextRemovePasswords(contoso, 0)
	h.graph.RejectNewClientSecrets(contoso, false)
	// Emails go out before the reseal below, after which the harness's
	// master key no longer opens the Mail connection.
	h.deliverAll()

	// One whose pending client secret no longer decrypts.
	interrupted["tampered"] = h.interruptEntraSelfRotation(id, contoso).Reveal()
	h.exec(`UPDATE connection_self_rotations SET pending_ciphertext = set_byte(pending_ciphertext, length(pending_ciphertext) - 1,
		get_byte(pending_ciphertext, length(pending_ciphertext) - 1) # 1) WHERE id = $1`, id)
	// The worker restarts with a new master key version.
	w.stop()
	startup := &lockedBuffer{}
	sw.log("the start-up reseal's logs", startup)
	rotated, _ := masterKeys(h)
	sw.err("start-up reseal", reseal.Secrets(ctx, h.pool, rotated, logging.New(startup, slog.LevelDebug)))
	w = startWorker("the restarted self-rotation worker", rotated)
	wantMessage("tampered pending", check("tampered pending", true), "interrupted rotation stored")
	w.stop()
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = $1 AND cardinality(errors) > 0`, selfrotation.CheckArgs{}.Kind()); n == 0 {
		t.Fatal("River recorded no self-rotation errors: the sweep has none to search")
	}

	for _, path := range []string{"/api/v1/orgs/contoso/entra-tenants/" + contoso.String(), "/api/v1/orgs/contoso/audit",
		"/api/v1/orgs/contoso/notification-deliveries", "/api/v1/orgs/contoso/mail-connection"} {
		sw.keep(h.get(o.avery.Client, path))
	}
	values := generated(graph)
	// The two failed token checks and the success each made one; the lost
	// answer's never reached Lookout, and the interrupted ones came from
	// interruptEntraSelfRotation.
	if len(values) != 3 {
		t.Fatalf("Graph generated %d values for the self-rotator, want 3", len(values))
	}
	for k, v := range interrupted {
		values[k] = v
	}
	values["Mail connection client secret"] = mailSecret
	values["Contoso's first connection client secret"] = contosoSeed.ClientSecret
	sw.check(values)
}

// TestKeyVaultSelfRotationFailurePathsNeverLeakValues is the same for a Key
// Vault connection's, whose new client secret is checked against Key Vault and
// sealed for its own row: a token check that never passes, with and without
// removing the new client secret failing, a rotation finished later, and a
// pending client secret that no longer decrypts.
func TestKeyVaultSelfRotationFailurePathsNeverLeakValues(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	sw := newLeakSweep(h)
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
	graph := &selfRotationGraph{Graph: h.graph}
	r, err := selfrotation.NewRotator(h.pool, selfrotation.RotatorOptions{
		Keys: h.keys, Graph: graph, KeyVault: h.keyVault, Recorder: h.recorder, PublicBaseURL: h.base, Log: logging.New(h.logs, slog.LevelDebug),
	})
	if err != nil {
		t.Fatal(err)
	}
	r.VerifyFor, r.VerifyEvery, r.RemoveWait = h.selfRotator.VerifyFor, h.selfRotator.VerifyEvery, h.selfRotator.RemoveWait
	check := func(what, want string) {
		t.Helper()
		_, err := r.Check(t.Context(), k.rotation, true)
		sw.err(what, err)
		if (err == nil) != (want == "") || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Fatalf("%s: %v, want an error saying %q: the test didn't reach that path", what, err, want)
		}
	}
	h.keyVault.RejectConnection(k.ClientId, azure.ProblemInvalidSecret)
	check("token check", "Lookout removed it and keeps the current one, and will try again")
	h.graph.FailNextRemovePasswords(o.contoso, 20)
	check("token check and removal", "Lookout keeps the current one, and will try again. It couldn't remove")
	h.graph.FailNextRemovePasswords(o.contoso, 0)
	h.keyVault.RejectConnection(k.ClientId, "")
	check("finished later", "")
	tampered := h.interruptKeyVaultSelfRotation(k)
	h.exec(`UPDATE connection_self_rotations SET pending_ciphertext = set_byte(pending_ciphertext, length(pending_ciphertext) - 1,
		get_byte(pending_ciphertext, length(pending_ciphertext) - 1) # 1) WHERE id = $1`, k.rotation)
	startup := &lockedBuffer{}
	sw.log("the start-up reseal's logs", startup)
	rotated, _ := masterKeys(h)
	h.deliverAll()
	sw.keep(h.get(o.avery.Client, keyVaultConnectionsPath))
	sw.keep(h.get(o.avery.Client, "/api/v1/orgs/contoso/audit?limit=100"))
	_, err = selfrotation.ResealPendingSecrets(t.Context(), h.pool, rotated, logging.New(startup, slog.LevelDebug))
	sw.err("start-up reseal", err)
	check("tampered pending", "interrupted rotation stored")
	sw.keep(h.get(o.avery.Client, keyVaultConnectionPath(k.Id)))
	values := generated(graph)
	if len(values) != 2 {
		t.Fatalf("Graph generated %d values for the self-rotator, want 2", len(values))
	}
	values["tampered"] = tampered.Reveal()
	values["the first client secret"] = k.first.Value.Reveal()
	sw.check(values)
}

// TestMalformedRequestsDontEchoSecrets sends each request that carries a
// client secret malformed in the ways a broken client might: an unknown
// field, the secret with the wrong type, truncated or invalid JSON, a
// value over the limit, a value on two lines, the secret in the wrong
// field, and the wrong content type. The refusal neither returns the
// secret nor logs it, nor stores it.
func TestMalformedRequestsDontEchoSecrets(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{invalidRequests: true})
	sw := newLeakSweep(h)
	c := canaries{}
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	wantStatus(t, h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(ptr(mailSecret))), http.StatusOK)

	routes := map[string]struct {
		method, path string
		// fields are the request's other fields, as JSON.
		fields string
	}{
		"register": {http.MethodPost, "/api/v1/orgs/contoso/entra-tenants",
			`"tenantId":"` + uuid.NewString() + `","displayName":"A","clientId":"` + uuid.NewString() + `"`},
		"update": {http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/" + contosoSeed.TenantID.String(), `"displayName":"Contoso"`},
		"mail": {http.MethodPut, "/api/v1/orgs/contoso/mail-connection",
			`"tenantId":"` + uuid.NewString() + `","clientId":"` + uuid.NewString() + `","senderMailbox":"lookout@contoso.example"`},
	}
	shapes := map[string]func(fields, secret string) (contentType, body string){
		"an unknown field": func(f, s string) (string, string) {
			return "application/json", `{` + f + `,"clientSecret":"` + s + `","clientSecretValue":"` + s + `"}`
		},
		"the secret as a number-like token": func(f, s string) (string, string) { return "application/json", `{` + f + `,"clientSecret":` + s + `}` },
		"the secret in an array": func(f, s string) (string, string) {
			return "application/json", `{` + f + `,"clientSecret":["` + s + `"]}`
		},
		"the secret in an object": func(f, s string) (string, string) {
			return "application/json", `{` + f + `,"clientSecret":{"value":"` + s + `"}}`
		},
		"truncated JSON": func(f, s string) (string, string) { return "application/json", `{` + f + `,"clientSecret":"` + s },
		"a bad field after the secret": func(f, s string) (string, string) {
			return "application/json", `{"clientSecret":"` + s + `",` + f + `,"usersMaySignIn":"yes"}`
		},
		"trailing data": func(f, s string) (string, string) {
			return "application/json", `{` + f + `,"clientSecret":"` + s + `"} {"clientSecret":"` + s + `"}`
		},
		"an over-long secret": func(f, s string) (string, string) {
			return "application/json", `{` + f + `,"clientSecret":"` + s + strings.Repeat("x", 1100) + `"}`
		},
		"a secret on two lines": func(f, s string) (string, string) {
			return "application/json", `{` + f + `,"clientSecret":"` + s + `\nsecond line"}`
		},
		"the secret as the tenant ID": func(f, s string) (string, string) {
			return "application/json", `{"tenantId":"` + s + `","clientId":"` + s + `","displayName":"A","senderMailbox":"lookout@contoso.example","clientSecret":"` + s + `"}`
		},
		"a form instead of JSON": func(_, s string) (string, string) {
			return "application/x-www-form-urlencoded", url.Values{"clientSecret": {s}}.Encode()
		},
		"plain text": func(_, s string) (string, string) { return "text/plain", s },
	}
	for route, r := range routes {
		for shape, build := range shapes {
			secret := c.add(t, route+" "+shape)
			contentType, body := build(r.fields, secret)
			res := sw.keep(h.send(avery.Client, r.method, r.path, http.Header{
				session.CSRFHeader: {avery.csrf}, "Content-Type": {contentType},
			}, strings.NewReader(body)))
			// The JSON decoder reads the first value and ignores anything
			// after it, so a body with trailing data may be accepted; its
			// secret is then stored sealed, which the sweep allows.
			if res.StatusCode < 400 && shape != "trailing data" {
				t.Errorf("%s with %s: status %d, want a refusal\n%s", route, shape, res.StatusCode, res.Body)
			}
		}
	}
	// The registered connection is untouched.
	sw.keep(h.get(avery.Client, "/api/v1/orgs/contoso/entra-tenants"))
	sw.check(c)
}

// TestSessionTokensNeverPersist signs in, signs out, and fails to sign in
// in the ways the callback refuses, then checks that no session token,
// sign-in attempt token, OIDC state or nonce, or authorization code is in
// the database, except as a hash, or in the logs.
func TestSessionTokensNeverPersist(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	sw := newLeakSweep(h)
	c := canaries{}
	n := 0
	// attempt starts a sign-in as key and returns its callback URL, after
	// recording its attempt token and authorization code as canaries, and,
	// if the callback will take the attempt, its state and nonce too: an
	// attempt nobody finishes keeps those until it expires, by design.
	attempt := func(b *http.Client, key string, taken bool) *url.URL {
		t.Helper()
		n++
		cb, err := url.Parse(h.startSignIn(b, key))
		if err != nil {
			t.Fatal(err)
		}
		login, err := url.Parse(h.lastLogin.Header.Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		values := map[string]string{
			"attempt token": findCookie(h.lastLogin, signin.AttemptCookieName).Value,
			"code":          cb.Query().Get("code"),
		}
		if taken {
			values["state"], values["nonce"] = cb.Query().Get("state"), login.Query().Get("nonce")
		}
		for name, v := range values {
			if v == "" {
				t.Fatalf("sign-in as %s has no %s", key, name)
			}
			c[fmt.Sprintf("sign-in %d (%s) %s", n, key, name)] = v
		}
		return cb
	}

	// A sign-in that succeeds, and its sign-out.
	browser := newBrowser(t, h.srv)
	cb := attempt(browser, "operator", true)
	res := h.get(browser, cb.String())
	wantStatus(t, res, http.StatusFound)
	cookie := findCookie(res, session.CookieName)
	if cookie == nil || cookie.Value == "" {
		t.Fatal("no session cookie")
	}
	c["session token"] = cookie.Value
	me, _ := h.me(browser)
	wantStatus(t, h.send(browser, http.MethodPost, "/api/v1/auth/logout", http.Header{session.CSRFHeader: {me.CsrfToken}}, nil), http.StatusNoContent)

	// A callback with the wrong state, one from a personal account, which
	// is always refused, and one that comes back to another browser, so
	// its attempt is left unfinished.
	wrong := newBrowser(t, h.srv)
	cb = attempt(wrong, "member", true)
	q := cb.Query()
	q.Set("state", "not-the-state")
	cb.RawQuery = q.Encode()
	wantSignInError(t, h, h.get(wrong, cb.String()), signin.ReasonExpired)
	personal := newBrowser(t, h.srv)
	wantSignInError(t, h, h.get(personal, attempt(personal, "personal", true).String()), signin.ReasonPersonalAccount)
	cb = attempt(newBrowser(t, h.srv), "operator", false)
	wantSignInError(t, h, h.get(newBrowser(t, h.srv), cb.String()), signin.ReasonAttemptCookieMissing)

	// A second, live session too: its token mustn't be stored either.
	live := newBrowser(t, h.srv)
	res = h.get(live, attempt(live, "operator", true).String())
	c["live session token"] = findCookie(res, session.CookieName).Value

	for name, v := range c {
		if len(v) < minCanaryLength {
			t.Fatalf("%s is %d characters, too short to search for", name, len(v))
		}
	}
	sw.check(c)
}
