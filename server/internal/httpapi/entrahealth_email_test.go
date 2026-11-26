package httpapi_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// flakyGraph is a Microsoft Graph whose delta queries fail as told, as when
// Entra or Graph is unreachable or throttles Lookout, or the sync is stopped.
type flakyGraph struct {
	azure.Graph
	mu   sync.Mutex
	fail func() error
}

func (g *flakyGraph) set(fail func() error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fail = fail
}

func (g *flakyGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return flakyTenant{TenantGraph: g.Graph.Tenant(c), g: g}
}

type flakyTenant struct {
	azure.TenantGraph
	g *flakyGraph
}

func (t flakyTenant) ApplicationsDelta(ctx context.Context, link string) (azure.Delta, error) {
	t.g.mu.Lock()
	fail := t.g.fail
	t.g.mu.Unlock()
	if fail != nil {
		if err := fail(); err != nil {
			return azure.Delta{}, err
		}
	}
	return t.TenantGraph.ApplicationsDelta(ctx, link)
}

// entraScene is an emailScene whose tests sync its Entra connection, and check
// its Key Vault token, as the worker does.
type entraScene struct {
	*emailScene
	graph  *flakyGraph
	syncer *entra.Syncer
	name   string
}

func newEntraScene(t *testing.T) *entraScene {
	t.Helper()
	sc := &entraScene{emailScene: newEmailScene(t)}
	h := sc.h
	sc.graph = &flakyGraph{Graph: h.graph}
	sc.syncer = entra.NewSyncer(h.pool, h.keys, sc.graph, nil, slog.New(slog.DiscardHandler))
	sc.syncer.Email, sc.syncer.Jobs = entra.HealthEmailer{Recorder: h.recorder, PublicBaseURL: h.base}, h.jobs
	if err := h.pool.QueryRow(t.Context(), `SELECT display_name FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&sc.name); err != nil {
		t.Fatal(err)
	}
	// It works, as checked.
	sc.sync(nil)
	sc.checkEntra()
	sc.wantEmails("to start with")
	sc.queued()
	sc.entraQueued()
	return sc
}

var (
	errUnreachable = &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: errors.New("dial tcp: i/o timeout")}
	errThrottled   = &azure.GraphError{Status: http.StatusTooManyRequests}
)

// sync syncs the Entra tenant, whose delta query fails with err, if any. It
// fails as Entra and Graph make it, which the emails say.
func (sc *entraScene) sync(err error) {
	sc.h.t.Helper()
	sc.graph.set(func() error { return err })
	_, got := sc.syncer.Sync(sc.h.t.Context(), sc.contoso)
	if err != nil && got == nil {
		sc.h.t.Fatal("a sync that Graph failed passed")
	}
}

// stop syncs the Entra tenant, and stops the sync before it finishes, as the
// worker stopping at a deploy does.
func (sc *entraScene) stop() {
	sc.h.t.Helper()
	ctx, cancel := context.WithCancel(sc.h.t.Context())
	defer cancel()
	sc.graph.set(func() error { cancel(); return ctx.Err() })
	if _, err := sc.syncer.Sync(ctx, sc.contoso); err == nil {
		sc.h.t.Fatal("a stopped sync passed")
	}
}

func (sc *entraScene) checkEntra() {
	sc.h.t.Helper()
	if err := sc.h.keyVaultConnections.CheckEntra(sc.h.t.Context(), sc.contoso, false); err != nil {
		sc.h.t.Fatal(err)
	}
}

// entraQueued counts the checks of the Entra connection's Key Vault token that
// were asked for, and forgets them.
func (sc *entraScene) entraQueued() int {
	sc.h.t.Helper()
	var n int
	if err := sc.h.pool.QueryRow(sc.h.t.Context(), `WITH gone AS (DELETE FROM river_job WHERE kind = $1 RETURNING 1) SELECT count(*) FROM gone`,
		vaulthealth.CheckEntraConnectionArgs{}.Kind()).Scan(&n); err != nil {
		sc.h.t.Fatal(err)
	}
	return n
}

// run makes the checks that were asked for, until there are none.
func (sc *entraScene) run() {
	sc.h.t.Helper()
	for range 10 {
		ids, entraChecks := sc.queued(), sc.entraQueued()
		if len(ids) == 0 && entraChecks == 0 {
			return
		}
		if entraChecks > 0 {
			sc.checkEntra()
		}
		for _, id := range ids {
			if uuid.MustParse(id) == sc.writer.Id {
				sc.checkWriter()
			} else {
				sc.check(uuid.MustParse(id))
			}
		}
	}
	sc.h.t.Fatal("checks ask for each other for ever")
}

// listed is what the Overview, and the Admin digest, list of the Entra
// connection now, as its problems.
func (sc *entraScene) listed() []string {
	sc.h.t.Helper()
	now := time.Now()
	rows, err := dbqOf(sc.h).ListConnectionAttention(sc.h.t.Context(), dbq.ListConnectionAttentionParams{OrganizationID: sc.orgID, Now: now, Until: now})
	if err != nil {
		sc.h.t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		if r.Connection == "entra" && r.TenantID != nil && *r.TenantID == sc.contoso && r.Severity == 1 {
			out = append(out, r.Problem)
		}
	}
	return out
}

func (sc *entraScene) wantListed(what string, want ...string) {
	sc.h.t.Helper()
	if got := sc.listed(); strings.Join(got, ",") != strings.Join(want, ",") {
		sc.h.t.Errorf("%s: the Overview lists the Entra connection as %q, want %q", what, got, want)
	}
}

func (sc *entraScene) failing() string { return "failing: " + sc.name }
func (sc *entraScene) works() string   { return "works again: " + sc.name }

// TestEntraHealthEmails covers an Entra connection's: one email when it becomes
// failing, at once for what a person has to fix and after 10 minutes for what may
// pass, and one when it works again; what they say; and that the Overview says
// the same (#263, D11, D12).
func TestEntraHealthEmails(t *testing.T) {
	parallel(t)

	t.Run("a cause a person has to fix, at once and once", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		sc.h.graph.SetClientSecret(sc.contoso, "rotated elsewhere")
		sc.sync(nil)
		got := sc.wantEmails("a refused client secret", sc.failing())
		if len(got) == 1 {
			e := got[0]
			cause := vaulthealth.CauseOfEntra(vaulthealth.PartSync, string(azure.ProblemInvalidSecret))
			if e.Summary != cause.Is || e.Advice != cause.Advice("") || e.Kind != "Entra connection" || e.Object != "the Entra connection of "+sc.name ||
				!strings.HasSuffix(e.URL, "/o/contoso/entra-tenants") || e.ClientID != contosoSeed.ClientID.String() ||
				!strings.Contains(e.Stops, "can’t sync the Entra tenant or rotate client secrets in it") || !strings.Contains(e.Vaults, "Payments production") ||
				time.Since(e.FailingSince) > time.Minute || e.LastRecoveredAt != nil {
				t.Errorf("it says %s", e.raw)
			}
		}
		sc.wantListed("failing", "sync_failed")
		for range 5 {
			sc.pass(time.Minute)
			sc.sync(nil)
		}
		sc.pass(2 * time.Hour)
		sc.sync(nil)
		sc.wantEmails("as it goes on failing")
		sc.h.graph.SetClientSecret(sc.contoso, contosoSeed.ClientSecret)
		sc.sync(nil)
		// Vaults are reached with it, so it works once it gets a Key Vault token
		// too, which the sync asks for a check of.
		sc.wantEmails("it syncs")
		sc.run()
		if got := sc.wantEmails("once it works", sc.works()); len(got) == 1 {
			cause := vaulthealth.CauseOfEntra(vaulthealth.PartSync, string(azure.ProblemInvalidSecret))
			if got[0].Summary != cause.Was || got[0].how != "" || got[0].Verdict != "Syncs resume" {
				t.Errorf("it says %s", got[0].raw)
			}
		}
		sc.wantListed("working")
		for range 3 {
			sc.pass(time.Hour)
			sc.sync(nil)
		}
		sc.wantEmails("as it goes on working")
	})

	t.Run("a cause that may pass, after 10 minutes, whatever stops syncs meanwhile", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		// One sync that fails between ones that pass, every hour for a day: none.
		for range 24 {
			sc.sync(errThrottled)
			sc.wantListed("one failed sync")
			sc.pass(9 * time.Minute)
			sc.sync(nil)
			sc.pass(time.Hour)
		}
		// A deploy stops a sync, now and again.
		for range 5 {
			sc.stop()
			sc.pass(5 * time.Minute)
			sc.sync(nil)
			sc.pass(time.Hour)
		}
		sc.wantEmails("syncs that failed once, and stopped ones")
		// Entra unreachable for 10 minutes, with a deploy meanwhile.
		sc.sync(errUnreachable)
		for _, step := range []func(){func() { sc.sync(errUnreachable) }, sc.stop, func() { sc.sync(errThrottled) }} {
			sc.pass(3 * time.Minute)
			step()
		}
		sc.wantEmails("9 minutes")
		sc.wantListed("9 minutes")
		sc.pass(time.Minute)
		sc.sync(errUnreachable)
		if got := sc.wantEmails("10 minutes", sc.failing()); len(got) == 1 {
			e := got[0]
			if e.Summary != vaulthealth.CauseOfEntra(vaulthealth.PartSync, string(azure.ProblemUnreachable)).Is ||
				!strings.Contains(e.Stops, "may fail") || strings.Contains(e.Stops, "out of reach") {
				t.Errorf("it says %s", e.raw)
			}
		}
		sc.wantListed("10 minutes", "sync_failed")
		sc.pass(time.Minute)
		sc.stop()
		sc.sync(nil)
		sc.run()
		sc.wantEmails("once it works", sc.works())
	})

	t.Run("a client secret just saved, and one propagating", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		sc.h.graph.SetClientSecret(sc.contoso, "not yet accepted")
		sc.h.exec(`UPDATE entra_tenants SET client_secret_set_at = now() - interval '1 minute' WHERE tenant_id = $1`, sc.contoso)
		for range 10 {
			sc.sync(nil)
			sc.pass(time.Minute)
		}
		sc.wantEmails("refused, as it was just saved")
		sc.wantListed("refused, as it was just saved")
		sc.pass(time.Minute)
		sc.sync(nil)
		sc.wantEmails("refused, 12 minutes after it was saved", sc.failing())
		sc.h.graph.SetClientSecret(sc.contoso, contosoSeed.ClientSecret)
		sc.sync(nil)
		sc.run()
		sc.wantEmails("accepted", sc.works())

		// One a self-rotation switched to, which Entra doesn't accept everywhere
		// yet, never.
		propagating := &azure.ConnectionError{Problem: azure.ProblemSecretPropagating, Retryable: true}
		for range 6 {
			sc.pass(25 * time.Hour)
			sc.sync(propagating)
		}
		sc.wantEmails("propagating")
		sc.wantListed("propagating")
	})

	t.Run("one that Lookout can't decrypt", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		var version int32
		var sealed []byte
		if err := sc.h.pool.QueryRow(t.Context(), `SELECT client_secret_key_version, client_secret_ciphertext FROM entra_tenants WHERE tenant_id = $1`,
			sc.contoso).Scan(&version, &sealed); err != nil {
			t.Fatal(err)
		}
		sc.h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = $2 WHERE tenant_id = $1`, sc.contoso, append([]byte{0}, sealed[1:]...))
		sc.sync(nil)
		if got := sc.wantEmails("unreadable", sc.failing()); len(got) == 1 &&
			got[0].Summary != vaulthealth.CauseOfEntra(vaulthealth.PartSync, string(azure.ProblemClientSecretUnreadable)).Is {
			t.Errorf("it says %s", got[0].raw)
		}
		sc.h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = $2 WHERE tenant_id = $1`, sc.contoso, sealed)
		sc.sync(nil)
		sc.run()
		sc.wantEmails("readable again", sc.works())
	})

	t.Run("Entra gives no Key Vault token, though the connection syncs", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		sc.h.keyVault.RejectConnection(contosoSeed.ClientID, azure.ProblemConsentMissing)
		// The vault that's reached with it finds that, which is the connection's
		// to email, and asks for its check.
		sc.check(sc.vault.Id)
		sc.pass(time.Hour)
		sc.check(sc.vault.Id)
		sc.wantEmails("its vault, which gets no token")
		if n := sc.entraQueued(); n != 1 {
			t.Errorf("the vault asked for %d checks of the connection's Key Vault token", n)
		}
		sc.checkEntra()
		if got := sc.wantEmails("no Key Vault token", sc.failing()); len(got) == 1 {
			e := got[0]
			cause := vaulthealth.CauseOfEntra(vaulthealth.PartKeyVault, string(azure.ProblemConsentMissing))
			if e.Summary != cause.Is || e.Advice != cause.Advice("") || !strings.Contains(e.Stops, "Lookout still syncs the tenant.") ||
				!strings.Contains(e.Stops, "out of reach") || !strings.HasSuffix(e.URL, "/o/contoso/key-vaults") {
				t.Errorf("it says %s", e.raw)
			}
		}
		sc.wantListed("no Key Vault token", "check_failing")
		// Syncs that pass, and checks of its vault and token, say nothing new.
		for range 3 {
			sc.pass(time.Hour)
			sc.sync(nil)
			sc.check(sc.vault.Id)
			sc.run()
		}
		sc.wantEmails("as it goes on")
		sc.h.keyVault.RejectConnection(contosoSeed.ClientID, "")
		sc.pass(time.Hour)
		due, err := sc.h.keyVaultConnections.DueEntra(t.Context())
		if err != nil || len(due) != 1 || due[0] != sc.contoso {
			t.Fatalf("due a check of its Key Vault token: %v %v", due, err)
		}
		sc.checkEntra()
		sc.wantEmails("a token again", sc.works())
		// Its vault, which failed for that, is checked again at once, and passes.
		sc.wantQueued("lifted", sc.vault.Id)
		sc.check(sc.vault.Id)
		sc.wantEmails("its vault")
		if v := sc.vaultDetail(sc.vault.Id).Vault; v.Health != api.VaultHealthHealthy {
			t.Errorf("its vault is %s", v.Health)
		}
	})

	t.Run("a vault still failing for its own reason, once the connection works", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		sc.h.graph.SetClientSecret(sc.contoso, "rotated elsewhere")
		sc.h.keyVault.RejectConnection(contosoSeed.ClientID, azure.ProblemInvalidSecret)
		sc.sync(nil)
		sc.wantEmails("the connection", sc.failing())
		sc.failURI(testVault, azure.KeyVaultForbidden)
		for range 3 {
			sc.pass(time.Hour)
			sc.check(sc.vault.Id)
			sc.run()
		}
		sc.wantEmails("its vault, while the connection gets no token")
		sc.h.graph.SetClientSecret(sc.contoso, contosoSeed.ClientSecret)
		sc.h.keyVault.RejectConnection(contosoSeed.ClientID, "")
		sc.pass(time.Minute)
		// It syncs, and its Key Vault token, which its vault found refused, and the
		// vault are checked at once.
		sc.sync(nil)
		sc.wantEmails("it syncs")
		sc.run()
		if got := sc.wantEmails("its Key Vault token and its vault, checked at once", sc.works(), "failing: Payments production"); len(got) == 2 &&
			got[1].Summary != vaulthealth.CauseOfVault(string(azure.KeyVaultForbidden)).Is {
			t.Errorf("it says %s", got[1].raw)
		}
	})

	t.Run("a saved client secret works again once its Key Vault token is checked", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		sc.h.graph.SetClientSecret(sc.contoso, "rotated elsewhere")
		sc.sync(nil)
		sc.wantEmails("refused", sc.failing())
		sc.pass(time.Hour)
		sc.h.graph.SetClientSecret(sc.contoso, "the new one")
		sc.h.keyVault.RejectConnection(contosoSeed.ClientID, azure.ProblemConsentMissing)
		wantStatus(t, sc.h.call(sc.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+sc.contoso.String(),
			api.UpdateEntraTenantRequest{ClientSecret: new("the new one")}), http.StatusOK)
		// It syncs, but its Key Vault token wasn't checked with it yet.
		sc.sync(nil)
		sc.wantEmails("synced")
		sc.wantListed("synced")
		sc.run()
		due, err := sc.h.keyVaultConnections.DueEntra(t.Context())
		if err != nil || len(due) != 1 {
			t.Fatalf("due a check of its Key Vault token: %v %v", due, err)
		}
		// Entra gives it none: it was failing all along, so nothing new.
		sc.checkEntra()
		sc.wantEmails("still no Key Vault token")
		sc.wantListed("still no Key Vault token", "check_failing")
		sc.h.keyVault.RejectConnection(contosoSeed.ClientID, "")
		sc.pass(time.Hour)
		sc.checkEntra()
		if got := sc.wantEmails("a Key Vault token", sc.works()); len(got) == 1 && got[0].how != entra.HowSaved {
			t.Errorf("it says %s", got[0].raw)
		}
	})

	t.Run("one that flaps is emailed a pair a day, and never dropped", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		sc.h.graph.SetClientSecret(sc.contoso, "rotated elsewhere")
		sc.sync(nil)
		sc.h.graph.SetClientSecret(sc.contoso, contosoSeed.ClientSecret)
		sc.pass(time.Hour)
		sc.sync(nil)
		sc.run()
		sc.wantEmails("a pair", sc.failing(), sc.works())
		for range 3 {
			sc.pass(time.Hour)
			sc.h.graph.SetClientSecret(sc.contoso, "rotated elsewhere")
			sc.sync(nil)
			sc.wantListed("failing again", "sync_failed")
			sc.pass(time.Hour)
			sc.h.graph.SetClientSecret(sc.contoso, contosoSeed.ClientSecret)
			sc.sync(nil)
			sc.run()
		}
		sc.wantEmails("within the day")
		sc.h.graph.SetClientSecret(sc.contoso, "rotated elsewhere")
		sc.sync(nil)
		sc.pass(17 * time.Hour)
		sc.sync(nil)
		sc.wantEmails("still within the day")
		sc.pass(time.Hour)
		sc.sync(nil)
		if got := sc.wantEmails("once the day is over", sc.failing()); len(got) == 1 &&
			(got[0].LastRecoveredAt == nil || time.Since(*got[0].LastRecoveredAt) < 24*time.Hour) {
			t.Errorf("it says %s", got[0].raw)
		}
	})

	t.Run("one that reaches no vault works again at the sync that passes", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		var name string
		if err := sc.h.pool.QueryRow(t.Context(), `SELECT display_name FROM entra_tenants WHERE tenant_id = $1`, sc.fabr).Scan(&name); err != nil {
			t.Fatal(err)
		}
		syncFabrikam := func() {
			t.Helper()
			sc.graph.set(nil)
			_, _ = sc.syncer.Sync(t.Context(), sc.fabr)
		}
		syncFabrikam()
		sc.wantEmails("it works")
		sc.h.graph.SetClientSecret(sc.fabr, "rotated elsewhere")
		syncFabrikam()
		sc.wantEmails("refused", "failing: "+name)
		sc.h.graph.SetClientSecret(sc.fabr, fabrikamSeed.ClientSecret)
		sc.pass(time.Minute)
		syncFabrikam()
		sc.wantEmails("accepted", "works again: "+name)
		// Its Key Vault token is nothing to it: it isn't checked.
		if err := sc.h.keyVaultConnections.CheckEntra(t.Context(), sc.fabr, false); err != nil {
			t.Fatal(err)
		}
		var checked *time.Time
		if err := sc.h.pool.QueryRow(t.Context(), `SELECT key_vault_checked_at FROM entra_tenants WHERE tenant_id = $1`, sc.fabr).Scan(&checked); err != nil || checked != nil {
			t.Errorf("its Key Vault token was checked at %v: %v", checked, err)
		}
		sc.wantEmails("its Key Vault token")

		// One whose email that it works again couldn't be recorded has it at the
		// next sync.
		sc.h.graph.SetClientSecret(sc.fabr, "rotated elsewhere")
		sc.pass(25 * time.Hour)
		syncFabrikam()
		sc.wantEmails("refused again", "failing: "+name)
		sc.h.graph.SetClientSecret(sc.fabr, fabrikamSeed.ClientSecret)
		sc.syncer.Email.Recorder = downRecorder{}
		syncFabrikam()
		sc.syncer.Email.Recorder = sc.h.recorder
		sc.wantEmails("as recording failed")
		syncFabrikam()
		sc.wantEmails("the next sync", "works again: "+name)
	})

	t.Run("one failing as Lookout is upgraded is emailed once it fails again", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		sc.h.exec(`UPDATE entra_tenants SET last_sync_error = 'x', last_sync_error_at = now() - interval '2 days',
			last_sync_succeeded_at = now() - interval '3 days' WHERE tenant_id = $1`, sc.contoso)
		sc.wantListed("as it was")
		sc.sync(errUnreachable)
		sc.wantEmails("its first sync since")
		sc.pass(10 * time.Minute)
		sc.sync(errUnreachable)
		sc.wantEmails("10 minutes later", sc.failing())
	})
}

// TestEntraHealthEmailsAreRecordedAfterTheSync holds a sync to never failing for
// its email: one that can't be recorded is logged, and recorded at the next.
func TestEntraHealthEmailsAreRecordedAfterTheSync(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	sc.syncer.Email.Recorder = downRecorder{}
	sc.h.graph.SetClientSecret(sc.contoso, "rotated elsewhere")
	sc.sync(nil)
	sc.syncer.Email.Recorder = sc.h.recorder
	sc.wantEmails("as recording failed")
	sc.wantListed("as recording failed", "sync_failed")
	sc.pass(time.Minute)
	sc.sync(nil)
	sc.wantEmails("the next sync", sc.failing())
	// A sync that passes as the connection is failing and its email failed works
	// again too.
	sc.syncer.Email.Recorder = downRecorder{}
	sc.h.graph.SetClientSecret(sc.contoso, contosoSeed.ClientSecret)
	if _, err := sc.syncer.Sync(t.Context(), sc.contoso); err != nil {
		t.Fatalf("a sync whose email couldn't be recorded: %v", err)
	}
	sc.syncer.Email.Recorder = sc.h.recorder
	sc.wantEmails("as recording failed")
	// The check of its Key Vault token that the sync asked for wasn't, but is
	// due.
	sc.sync(nil)
	sc.wantEmails("the next sync")
	due, err := sc.h.keyVaultConnections.DueEntra(t.Context())
	if err != nil || len(due) != 1 {
		t.Fatalf("due a check of its Key Vault token: %v %v", due, err)
	}
	sc.checkEntra()
	if got := sc.wantEmails("its Key Vault token", sc.works()); len(got) == 1 &&
		got[0].Summary != vaulthealth.CauseOfEntra(vaulthealth.PartSync, string(azure.ProblemInvalidSecret)).Was {
		t.Errorf("it says %s", got[0].raw)
	}
}

type downRecorder struct{}

func (downRecorder) Record(context.Context, pgx.Tx, uuid.UUID, notify.Event) (uuid.UUID, error) {
	return uuid.Nil, errors.New("the recorder is down")
}
