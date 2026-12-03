// Command lookout is the Lookout server. One binary runs every mode:
//
//	lookout api      serve the HTTP API
//	lookout worker   run background jobs
//	lookout migrate  apply database migrations, then exit
//
// Configuration comes from LOOKOUT_* environment variables; see .env.example.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/clientip"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db"
	"github.com/JoshSLawrence/lookout-v3/server/internal/digest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/exemptions"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keycheck"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/lifecycle"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notes"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/ops"
	"github.com/JoshSLawrence/lookout-v3/server/internal/optout"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
	"github.com/JoshSLawrence/lookout-v3/server/internal/providers"
	"github.com/JoshSLawrence/lookout-v3/server/internal/reseal"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
	"github.com/JoshSLawrence/lookout-v3/server/internal/subscriptions"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/version"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

const usage = `Usage: lookout <command>

Commands:
  api      Serve the HTTP API
  worker   Run background jobs
  migrate  Apply database migrations, then exit

Configuration comes from LOOKOUT_* environment variables; see .env.example.
`

// apiUnreadyDelay is how long a stopping api goes on taking requests, with
// /readyz answering 503, before it stops taking them. What stops Kubernetes
// sending requests to a terminating pod is its removal from the Service's
// endpoints, not a failing readiness probe; the delay lets the proxies and
// load balancers that route to it catch up with that.
const apiUnreadyDelay = 5 * time.Second

// apiDrainTimeout is how long a stopping api then lets the requests it's
// answering finish. It's longer than writeTimeout, so every request that can be
// answered is.
const apiDrainTimeout = 35 * time.Second

// opsDrainTimeout is how long a stopping worker lets requests to its /healthz,
// /readyz and /metrics finish, once its jobs have stopped (worker.StopTimeout).
const opsDrainTimeout = 5 * time.Second

// poolCloseTimeout is how long a stopping process waits for the database
// connections still in use, such as a request's that outlasted the drain, before
// it exits without them.
const poolCloseTimeout = 2 * time.Second

// apiStopTimeout and workerStopTimeout are the longest api and worker take to
// stop, from the signal to exiting. compose.yaml and the Helm chart give them
// longer.
const (
	apiStopTimeout    = apiUnreadyDelay + apiDrainTimeout + poolCloseTimeout
	workerStopTimeout = worker.StopTimeout + worker.LeftTimeout + opsDrainTimeout + poolCloseTimeout
)

func main() {
	os.Exit(start(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

// start is run, with the standard logger's output on stderr, as package net/http
// uses it, without what it quotes.
func start(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	log.SetOutput(logging.StdLog(stderr))
	return run(args, getenv, stdout, stderr)
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		_, _ = fmt.Fprint(stderr, usage)
		return 2
	}
	var cmd func(context.Context, config.Config, *slog.Logger) error
	var load func(func(string) string) (config.Config, error)
	switch args[0] {
	case "api":
		cmd = runAPI
		load = config.LoadAPI
	case "worker":
		cmd = runWorker
		load = config.LoadWorker
	case "migrate":
		cmd = runMigrate
		load = config.LoadMigrate
	case "-h", "--help", "help":
		_, _ = fmt.Fprint(stdout, usage)
		return 0
	default:
		_, _ = fmt.Fprintf(stderr, "lookout: unknown command %q\n\n%s", args[0], usage)
		return 2
	}

	cfg, err := load(getenv)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "lookout: %v\n", err)
		return 1
	}
	log := logging.New(stdout, cfg.LogLevel).With("component", args[0])

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// The first signal stops the process gracefully, which can take minutes
	// (workerStopTimeout); a second kills it at once.
	go func() {
		<-ctx.Done()
		stop()
	}()

	logStartup(ctx, log, cfg)
	if err := cmd(ctx, cfg, log); err != nil {
		log.ErrorContext(ctx, "exiting with error", "error", err)
		// What to do, as lines a person can read and copy: the JSON log
		// writes its line breaks as \n.
		if ext, ok := errors.AsType[*db.SearchExtensionsError](err); ok {
			_, _ = fmt.Fprintf(stderr, "\nlookout %s: %s\n", args[0], ext)
		}
		return 1
	}
	log.InfoContext(ctx, "stopped")
	return 0
}

// fakeModeWarning is logged at start-up in fake mode, so a deployment that
// ended up there by mistake says so loudly.
const fakeModeWarning = "FAKE MODE: LOOKOUT_AZURE=fake replaces Graph, Key Vault, mail and sign-in " +
	"with in-memory fakes. Nothing reaches Entra or Key Vault and anyone can sign in. " +
	"Never run a real deployment like this: unset LOOKOUT_AZURE or set it to real."

func logStartup(ctx context.Context, log *slog.Logger, cfg config.Config) {
	log.InfoContext(ctx, "starting", "version", version.Version, "azure", cfg.Azure)
	if cfg.Azure == config.AzureFake {
		log.WarnContext(ctx, fakeModeWarning, "azure", cfg.Azure)
	}
}

func runMigrate(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	return db.Migrate(ctx, pool, cfg.DatabaseAppRole, log)
}

func runAPI(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	reg := ops.NewRegistry("api")
	set, err := providers.New(cfg, reg, log)
	if err != nil {
		return err
	}
	secretbox.SetDefault(cfg.MasterKey)
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer closePool(pool, log)

	// Everything below needs the schema `lookout migrate` creates.
	if err := db.CheckSchema(ctx, pool); err != nil {
		return err
	}
	// Refuse a role that could alter the schema or the audit log.
	if err := db.CheckAppRole(ctx, pool); err != nil {
		return err
	}
	// Refuse master keys that aren't the deployment's (ADR-0011).
	if err := keycheck.Verify(ctx, pool, cfg.MasterKey, log); err != nil {
		return err
	}
	log.InfoContext(ctx, "sign-in", "public_base_url", cfg.PublicBaseURL, "redirect_uri", cfg.SignInRedirectURI(),
		"platform_operators", len(cfg.PlatformOperators))
	entraTenants := entra.New(pool, cfg.MasterKey, set.Azure.Graph, log)
	sessions := session.NewStore(pool)
	signIn := signin.New(signin.Options{
		Pool:              pool,
		Identity:          set.Identity,
		Tenants:           entraTenants,
		Sessions:          sessions,
		PlatformOperators: cfg.PlatformOperators,
		Log:               log,
	})
	// LOOKOUT_PLATFORM_OPERATORS may have changed since the last start.
	if err := signIn.RevokeDelistedOperators(ctx); err != nil {
		return err
	}
	// The API only queues jobs, for the worker to run.
	jobs, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Logger: log})
	if err != nil {
		return fmt.Errorf("create River client: %w", err)
	}
	conns := mailconn.New(pool, cfg.MasterKey)
	recorder := notify.NewRecorder(jobs)
	invitationMail := notify.InvitationMailer{Recorder: recorder, PublicBaseURL: cfg.PublicBaseURL}
	claimsSvc := claims.New(pool, entraTenants, recorder, cfg.PublicBaseURL, log)
	bindingsSvc := newBindings(cfg, pool, set, jobs, log)
	checks, err := newVaultChecks(cfg, pool, set, jobs, reg, log)
	if err != nil {
		return err
	}
	deliverer := notify.NewDeliverer(pool, conns, set.Mail, log, notify.Resolvers(pool)...)
	deliverer.PublicBaseURL = cfg.PublicBaseURL
	signInClientID, err := uuid.Parse(cfg.SignInClientID)
	if err != nil {
		return fmt.Errorf("%s isn't a GUID: set it to the client ID of the sign-in app registration: %w", config.EnvSignInClientID, err)
	}
	mux := http.NewServeMux()
	err = httpapi.Register(mux, &httpapi.Server{
		Version:        version.Version,
		ProjectLinks:   cfg.ProjectLinks,
		Log:            log,
		PublicBaseURL:  cfg.PublicBaseURL,
		SignInClientID: signInClientID,
		Identity:       set.Identity,
		Sessions:       sessions,
		SignIn:         signIn,
		Tenancy: tenancy.New(pool, invitationMail, log, tenancy.WithTeamReleaser(claimsSvc),
			tenancy.WithMembershipRequestMailer(notify.MembershipRequestMailer{Recorder: recorder, PublicBaseURL: cfg.PublicBaseURL})),
		Entra:               entraTenants,
		MailConnections:     conns,
		Notifications:       notify.NewService(pool, deliverer, conns),
		Notes:               notes.New(pool, log),
		Exemptions:          exemptions.New(pool, log),
		Claims:              claimsSvc,
		Bindings:            bindingsSvc,
		KeyVaults:           checks.Vaults,
		KeyVaultConnections: checks.Connections,
		SelfRotation:        selfrotation.New(pool),
		Digests:             digest.New(pool, recorder, cfg.PublicBaseURL, log),
		Subscriptions:       subscriptions.New(pool, entraTenants),
		OptOuts:             optout.New(pool),
		ExtraAddresses:      extraaddress.New(pool, recorder),
		Orphans:             orphans.New(pool),
		Bulk:                bulk.New(pool, jobs, log),
		SignInStarts:        httpapi.NewSignInStartLimiter(nil),
		MemberSearches:      httpapi.NewMemberSearchLimiter(nil),
		AuditExports:        httpapi.NewAuditExportLimiter(pool.Config().MaxConns),
		ClientIP:            clientip.Resolver{TrustedProxies: cfg.TrustedProxies},
	})
	if err != nil {
		return fmt.Errorf("serve the API: %w", err)
	}
	ops.Register(mux, reg, ops.UnlessStopping(ctx, readiness(pool)), log)
	return serve(ctx, cfg.APIListenAddr, mux, log, apiDrainTimeout, func() {
		log.InfoContext(ctx, "stopping: /readyz answers 503 before api stops taking requests", "delay", apiUnreadyDelay)
		time.Sleep(apiUnreadyDelay)
	})
}

// newBindings and newRotator are the services that rotations involve, as cfg
// has them: api says how long a rotation waits, and the worker's rotations
// wait that long.
func newBindings(cfg config.Config, pool *pgxpool.Pool, set providers.Set, jobs *river.Client[pgx.Tx], log *slog.Logger) *bindings.Service {
	s := bindings.New(pool, cfg.MasterKey, set.Azure.KeyVault, jobs, cfg.KeyVaultSuffixes, log)
	s.PropagationWait = cfg.PropagationWait
	s.Graph, s.PublicBaseURL = set.Azure.Graph, cfg.PublicBaseURL
	return s
}

// newVaultChecks are the services that check Registered vaults and Key Vault
// connections, which api and worker must do alike.
func newVaultChecks(cfg config.Config, pool *pgxpool.Pool, set providers.Set, jobs *river.Client[pgx.Tx], reg prometheus.Registerer, log *slog.Logger) (*worker.VaultChecks, error) {
	metrics, err := vaulthealth.NewMetrics(reg)
	if err != nil {
		return nil, err
	}
	c := &worker.VaultChecks{
		Vaults:      keyvaults.New(pool, cfg.MasterKey, set.Azure.KeyVault, jobs, cfg.KeyVaultSuffixes, log),
		Connections: kvconn.New(pool, cfg.MasterKey, set.Azure.KeyVault, jobs, log),
	}
	c.Vaults.Metrics, c.Connections.Metrics = metrics, metrics
	c.Vaults.Email.PublicBaseURL, c.Connections.Email.PublicBaseURL = cfg.PublicBaseURL, cfg.PublicBaseURL
	return c, nil
}

// stopping ends once the worker is told to stop: its rotations then stop at
// their next safe point (bindings.RotatorOptions.Stopping).
func newRotator(cfg config.Config, pool *pgxpool.Pool, set providers.Set, recorder bindings.Recorder, jobs *river.Client[pgx.Tx], reg prometheus.Registerer,
	stopping context.Context, log *slog.Logger,
) (*bindings.Rotator, error) {
	return bindings.NewRotator(pool, bindings.RotatorOptions{
		Keys: cfg.MasterKey, Graph: set.Azure.Graph, KeyVault: set.Azure.KeyVault, Recorder: recorder, Jobs: jobs,
		ExtraSuffixes: cfg.KeyVaultSuffixes, PublicBaseURL: cfg.PublicBaseURL, PropagationWait: cfg.PropagationWait, Metrics: reg,
		Stopping: stopping, Log: log,
	})
}

func runWorker(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	reg := ops.NewRegistry("worker")
	set, err := providers.New(cfg, reg, log)
	if err != nil {
		return err
	}
	secretbox.SetDefault(cfg.MasterKey)
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer closePool(pool, log)

	// Everything below needs the schema `lookout migrate` creates.
	if err := db.CheckSchema(ctx, pool); err != nil {
		return err
	}
	// Refuse a role that could alter the schema or the audit log.
	if err := db.CheckAppRole(ctx, pool); err != nil {
		return err
	}
	// Refuse master keys that aren't the deployment's (ADR-0011), then
	// retire old ones: reseal what they sealed under the current one. A
	// value that doesn't decrypt with a verified key fails only its own
	// connection.
	if err := reseal.Secrets(ctx, pool, cfg.MasterKey, log); err != nil {
		return err
	}
	syncMetrics, err := entra.NewSyncMetrics(reg)
	if err != nil {
		return err
	}
	syncer := entra.NewSyncer(pool, cfg.MasterKey, set.Azure.Graph, syncMetrics, log)
	if id, err := uuid.Parse(cfg.SignInClientID); err == nil {
		syncer.SignInClientID = id
	} else {
		log.WarnContext(ctx, "the worker doesn't know the sign-in app registration, so every Entra tenant's sign-in approval shows as unknown: set "+
			config.EnvSignInClientID+" for the worker, as for the api")
	}
	deliverer := notify.NewDeliverer(pool, mailconn.New(pool, cfg.MasterKey), set.Mail, log, notify.Resolvers(pool)...)
	deliverer.PublicBaseURL = cfg.PublicBaseURL
	// Rotations and scheduled notification events record notification
	// events through an insert-only client, in their own transactions.
	jobs, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Logger: log})
	if err != nil {
		return fmt.Errorf("create River client: %w", err)
	}
	recorder := notify.NewRecorder(jobs)
	// The sync emails Organization admins about its connection's health, and
	// asks for checks of what works again with it.
	syncer.Email, syncer.Jobs = entra.HealthEmailer{Recorder: recorder, PublicBaseURL: cfg.PublicBaseURL}, jobs
	// The signal that stops the worker stops rotations at their next safe
	// point too: one in its propagation wait gives up at once.
	rotator, err := newRotator(cfg, pool, set, recorder, jobs, reg, ctx, log)
	if err != nil {
		return err
	}
	selfRotator, err := selfrotation.NewRotator(pool, selfrotation.RotatorOptions{
		Keys: cfg.MasterKey, Graph: set.Azure.Graph, KeyVault: set.Azure.KeyVault, Recorder: recorder, Jobs: jobs,
		PublicBaseURL: cfg.PublicBaseURL, Metrics: reg, Log: log,
	})
	if err != nil {
		return err
	}
	scheduler := lifecycle.New(pool, recorder, cfg.PublicBaseURL, log)
	digests := digest.NewScheduler(pool, recorder, cfg.PublicBaseURL, log)
	checks, err := newVaultChecks(cfg, pool, set, jobs, reg, log)
	if err != nil {
		return err
	}
	// Bulk Claims claim as one Claim does, checking a Team owner's Entra
	// ownership against the mirror, so they never read Entra (ADR-0004), and
	// bulk Requests request as one Request does; bulk Approves, Denies and
	// Cancels decide or cancel claim requests and Membership requests as one
	// does; bulk Deletes delete Teams as one Delete Team does, releasing what
	// each claims; bulk Removes remove members, and bulk Revokes and Resends
	// revoke and resend Invitations, as one does. Their rows' emails go once
	// each ends.
	claimer := claims.New(pool, entra.New(pool, cfg.MasterKey, set.Azure.Graph, log), recorder, cfg.PublicBaseURL, log)
	teams := tenancy.New(pool, notify.InvitationMailer{Recorder: recorder, PublicBaseURL: cfg.PublicBaseURL}, log,
		tenancy.WithTeamReleaser(claimer),
		tenancy.WithMembershipRequestMailer(notify.MembershipRequestMailer{Recorder: recorder, PublicBaseURL: cfg.PublicBaseURL}))
	client, err := worker.New(pool, log, reg, deliverer, syncer, rotator, selfRotator, scheduler, digests, checks,
		worker.WithClaims(claimer, teams, recorder))
	if err != nil {
		return err
	}
	// A signal ends ctx, which stops the client: it takes no new jobs, and lets
	// those running finish (worker.SoftStopTimeout).
	if err := client.Start(ctx); err != nil {
		return fmt.Errorf("start worker: check that `lookout migrate` has run: %w", err)
	}
	stopJobs := sync.OnceFunc(func() {
		log.InfoContext(ctx, "stopping: waiting for running jobs", "soft_stop_timeout", worker.SoftStopTimeout, "tidy_up_timeout", worker.TidyUpTimeout)
		if err := worker.Stop(ctx, client, worker.StopTimeout, log); err != nil {
			log.ErrorContext(ctx, "stop worker", "error", err)
		}
	})
	// Should the ops server fail.
	defer stopJobs()

	// /readyz says the worker is stopping, and the ops server answers until its
	// jobs have stopped, so the stop can be watched.
	mux := http.NewServeMux()
	ops.Register(mux, reg, ops.UnlessStopping(ctx, readiness(pool)), log)
	return serve(ctx, cfg.WorkerListenAddr, mux, log, opsDrainTimeout, stopJobs)
}

func readiness(pool *pgxpool.Pool) ops.ReadyFunc {
	return func(ctx context.Context) error { return db.Ping(ctx, pool) }
}

// writeTimeout is how long the server may take to answer a request, from
// the end of its header. It's longer than azure.RequestTimeout.
const writeTimeout = 30 * time.Second

// closePool closes pool, waiting up to poolCloseTimeout for the connections
// still in use. Past that it returns, and the process exits without them.
func closePool(pool *pgxpool.Pool, log *slog.Logger) {
	closed := make(chan struct{})
	go func() {
		pool.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(poolCloseTimeout):
		log.Warn("stopping without closing the database pool: a connection was still in use", "waited", poolCloseTimeout)
	}
}

// serve runs an HTTP server on addr until ctx is cancelled. Then it runs
// beforeShutdown, if it's set, while it still serves, and shuts down
// gracefully, letting requests finish for up to drain.
func serve(ctx context.Context, addr string, h http.Handler, log *slog.Logger, drain time.Duration, beforeShutdown func()) error {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("serve HTTP on %s: %w", addr, err)
	}
	return serveOn(ctx, ln, h, log, drain, beforeShutdown)
}

// serveOn is serve, on ln.
func serveOn(ctx context.Context, ln net.Listener, h http.Handler, log *slog.Logger, drain time.Duration, beforeShutdown func()) error {
	addr := ln.Addr().String()
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() {
		log.InfoContext(ctx, "listening", "addr", addr)
		errc <- srv.Serve(ln)
	}()

	select {
	case err := <-errc:
		return fmt.Errorf("serve HTTP on %s: %w", addr, err)
	case <-ctx.Done():
	}
	if beforeShutdown != nil {
		beforeShutdown()
	}
	log.InfoContext(ctx, "stopping: letting requests finish", "addr", addr, "drain", drain)
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), drain)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shut down HTTP server: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
