package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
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
	_ = sc.syncResult(err)
}

// syncResult is sync, and returns how the sync ended.
func (sc *entraScene) syncResult(err error) error {
	sc.h.t.Helper()
	sc.graph.set(func() error { return err })
	_, got := sc.syncer.Sync(sc.h.t.Context(), sc.contoso)
	if err != nil && got == nil {
		sc.h.t.Fatal("a sync that Graph failed passed")
	}
	return got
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

// dbNowOf is now by the database's clock.
func (sc *entraScene) dbNowOf() time.Time {
	sc.h.t.Helper()
	var at time.Time
	if err := sc.h.pool.QueryRow(sc.h.t.Context(), `SELECT clock_timestamp()`).Scan(&at); err != nil {
		sc.h.t.Fatal(err)
	}
	return at
}

func (sc *entraScene) failing() string { return "failing: " + sc.name }

// entraPage is the Entra tenant's page, its Entra connection's, which its
// emails open.
func (sc *entraScene) entraPage() string {
	return sc.h.base + "/o/contoso/entra-tenants/" + sc.contoso.String()
}

// keyVaultsPage is the Key Vaults page, which the emails about its Key Vault
// token open, as the Entra tenant's page doesn't show it.
func (sc *entraScene) keyVaultsPage() string {
	return sc.h.base + "/o/contoso/key-vaults"
}

// object is how its emails name the Entra connection.
func (sc *entraScene) object() string { return "the Entra connection of " + sc.name }

// wantButton checks the last email whose subject is subject: its button, and
// its text part's labelled link, say label and open url.
func (sc *entraScene) wantButton(subject, label, url string) {
	sc.h.t.Helper()
	sc.h.deliverAll()
	var html, text string
	for _, s := range sc.h.mail.Sent() {
		if s.Message.Subject == subject {
			html, text = s.Message.HTML, s.Message.Text
		}
	}
	if !strings.Contains(html, `class="lo-btn-label" href="`+url+`"`) || !strings.Contains(html, `>`+label+`</a>`) {
		sc.h.t.Errorf("%s: no button %q to %s in its HTML:\n%s", subject, label, url, html)
	}
	if !strings.Contains(text, label+":\n"+url+"\n") {
		sc.h.t.Errorf("%s: its text doesn't link %q to %s:\n%s", subject, label, url, text)
	}
}
func (sc *entraScene) works() string { return "works again: " + sc.name }

// TestEntraHealthEmails covers an Entra connection's: one email when it becomes
// failing, at once for what a person has to fix and after 10 minutes for what may
// pass, and one when it works again; what they say; and that the Overview says
// the same (#263, D11, D12).
func TestEntraHealthEmails(t *testing.T) {
	// Its subtests each make a harness, so it holds no slot of its own.
	t.Parallel()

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
				e.Open != "Open the Entra connection" || e.URL != sc.entraPage() || e.ClientID != contosoSeed.ClientID.String() ||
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
			// The same page as its Failing email, in the same words.
			if got[0].Summary != cause.Was || got[0].how != "" || got[0].Verdict != "Syncs resume" || got[0].Open != "Open the Entra connection" || got[0].URL != sc.entraPage() {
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
		// The deploy started the run again: the throttled sync after it is its
		// first, and the third after it, 10 minutes after that, makes it failing.
		sc.pass(5 * time.Minute)
		sc.sync(errUnreachable)
		sc.wantEmails("14 minutes, the second after the deploy")
		sc.pass(5 * time.Minute)
		sc.sync(errUnreachable)
		if got := sc.wantEmails("the third after the deploy, 10 minutes after the first", sc.failing()); len(got) == 1 {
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
		// Flip every bit of the first byte, so the ciphertext always changes.
		tampered := slices.Clone(sealed)
		tampered[0] ^= 0xff
		sc.h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = $2 WHERE tenant_id = $1`, sc.contoso, tampered)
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
			if e.Summary != cause.Is || e.Advice != vaulthealth.EntraAdvice(vaulthealth.PartKeyVault, cause, 1) || !strings.Contains(e.Stops, "Lookout still syncs the tenant.") ||
				!strings.Contains(e.Stops, "out of reach") || e.Open != "Open the Key Vaults page" || e.URL != sc.keyVaultsPage() {
				t.Errorf("it says %s", e.raw)
			}
		}
		// The Entra tenant's page says nothing of its Key Vault token; the
		// Key Vaults page shows the vaults it leaves out of reach.
		sc.wantButton("Failing: "+sc.object(), "Open the Key Vaults page", sc.keyVaultsPage())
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
		// The same page as its Failing email, in the same words.
		if got := sc.wantEmails("a token again", sc.works()); len(got) == 1 && (got[0].Open != "Open the Key Vaults page" || got[0].URL != sc.keyVaultsPage()) {
			t.Errorf("it opens %q, %s", got[0].Open, got[0].URL)
		}
		sc.wantButton("Working again: "+sc.object(), "Open the Key Vaults page", sc.keyVaultsPage())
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
		// It syncs, but its Key Vault token wasn't checked with it yet, which the
		// sync asks for.
		sc.sync(nil)
		sc.wantEmails("synced")
		sc.wantListed("synced")
		if n := sc.entraQueued(); n != 1 {
			t.Fatalf("the sync asked for %d checks of its Key Vault token", n)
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
		sc.pass(5 * time.Minute)
		sc.sync(errUnreachable)
		sc.pass(5 * time.Minute)
		sc.sync(errUnreachable)
		sc.wantEmails("10 minutes later, the third", sc.failing())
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

// ownedByGraph is a Microsoft Graph whose connections, while insufficient is
// set, are granted Application.ReadWrite.OwnedBy alone: Graph lists every app
// registration to them, so delta queries pass, but their Write mode is
// Insufficient.
type ownedByGraph struct {
	azure.Graph
	insufficient *bool
}

func (g ownedByGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return ownedByTenant{g.Graph.Tenant(c), g.insufficient}
}

type ownedByTenant struct {
	azure.TenantGraph
	insufficient *bool
}

func (t ownedByTenant) Permissions(ctx context.Context) (azure.Permissions, error) {
	p, err := t.TenantGraph.Permissions(ctx)
	if err != nil || !*t.insufficient {
		return p, err
	}
	p.Granted = []string{azure.PermissionApplicationReadWriteOwnedBy}
	p.WriteMode = azure.DetectWriteMode(p.Granted)
	return p, nil
}

// TestEntraHealthEmailOfAnInsufficientWriteMode holds an Entra connection whose
// Write mode is Insufficient to one email that it's failing, however its syncs
// between the checks of its permissions go, and to one that it works again once
// a check finds that it isn't (a review of #263 found a pair a day). The
// Overview lists it steadily, as that, never as a failing sync.
func TestEntraHealthEmailOfAnInsufficientWriteMode(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	insufficient := true
	syncer := entra.NewSyncer(sc.h.pool, sc.h.keys, ownedByGraph{Graph: sc.graph, insufficient: &insufficient}, nil, slog.New(slog.DiscardHandler))
	syncer.Email, syncer.Jobs = sc.syncer.Email, sc.syncer.Jobs
	var all []string
	var since *time.Time
	for minute := range 2 * 24 * 60 {
		if minute == 1 {
			if err := sc.h.pool.QueryRow(t.Context(), `SELECT write_insufficient_since FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&since); err != nil || since == nil {
				t.Fatalf("Insufficient since %v: %v", since, err)
			}
		}
		if minute%5 == 0 { // entra.WriteModeRecheck
			sc.h.exec(`UPDATE entra_tenants SET write_mode_checked_at = write_mode_checked_at - interval '5 minutes' WHERE tenant_id = $1`, sc.contoso)
		}
		sc.graph.set(nil)
		_, _ = syncer.Sync(t.Context(), sc.contoso)
		sc.run()
		for _, e := range sc.emails() {
			all = append(all, (time.Duration(minute)*time.Minute).String()+" "+e.String()+" | "+e.Summary)
		}
		if listed := sc.listed(); minute > 0 && strings.Join(listed, ",") != "write_insufficient" {
			t.Fatalf("%s: the Overview lists it as %q", time.Duration(minute)*time.Minute, listed)
		}
		sc.pass(time.Minute)
	}
	// Since the first check that found it, however many found it since.
	var still *time.Time
	if err := sc.h.pool.QueryRow(t.Context(), `SELECT write_insufficient_since + interval '2 days' - interval '1 minute' FROM entra_tenants WHERE tenant_id = $1`,
		sc.contoso).Scan(&still); err != nil || still == nil || still.Sub(*since).Abs() > time.Second {
		t.Errorf("Insufficient since %v, then %v: %v", since, still, err)
	}
	cause := vaulthealth.CauseOfEntra(vaulthealth.PartPermissions, vaulthealth.ProblemWriteInsufficient)
	if len(all) != 1 || !strings.HasPrefix(all[0], "0s "+sc.failing()) || !strings.HasSuffix(all[0], cause.Is) {
		t.Fatalf("over 2 days: %q, want one email that it's failing, at once", all)
	}
	// Granted again: the next check of its permissions, and of its Key Vault
	// token, make it work again.
	insufficient = false
	sc.h.exec(`UPDATE entra_tenants SET write_mode_checked_at = write_mode_checked_at - interval '5 minutes' WHERE tenant_id = $1`, sc.contoso)
	_, _ = syncer.Sync(t.Context(), sc.contoso)
	sc.run()
	due, err := sc.h.keyVaultConnections.DueEntra(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(due) > 0 {
		sc.checkEntra()
	}
	if got := sc.wantEmails("granted", sc.works()); len(got) == 1 && got[0].Summary != cause.Was {
		t.Errorf("it says %s", got[0].raw)
	}
	sc.wantListed("granted")
}

// TestEntraHealthEmailOnceItsVaultsAreGone: an Entra connection failing only for
// want of a Key Vault token whose vaults are removed is no longer failing for it,
// and says so, rather than failing for ever, listed with no vault, and checked
// every hour (a review of #263).
func TestEntraHealthEmailOnceItsVaultsAreGone(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	sc.h.keyVault.RejectConnection(contosoSeed.ClientID, azure.ProblemConsentMissing)
	sc.check(sc.vault.Id)
	sc.checkEntra()
	sc.wantEmails("no Key Vault token", sc.failing())
	wantStatus(t, sc.h.call(sc.avery, http.MethodDelete, "/api/v1/orgs/contoso/key-vaults/"+sc.vault.Id.String()+"?confirm="+url.QueryEscape(sc.vault.Name), nil),
		http.StatusNoContent)
	// It's no longer listed at once; its next check says so.
	sc.wantListed("its vaults gone")
	checks := 0
	for hour := range 72 {
		sc.pass(time.Hour)
		sc.sync(nil)
		if due, _ := sc.h.keyVaultConnections.DueEntra(t.Context()); len(due) > 0 {
			sc.checkEntra()
			checks++
		}
		sc.run()
		if hour == 0 {
			if got := sc.wantEmails("its next check", sc.works()); len(got) == 1 {
				e := got[0]
				if !strings.Contains(e.raw, `"noVaults": true`) || e.Summary != vaulthealth.CauseOfEntra(vaulthealth.PartKeyVault, string(azure.ProblemConsentMissing)).Was ||
					e.Open != "Open the Key Vaults page" || e.URL != sc.keyVaultsPage() {
					t.Errorf("it says %s", e.raw)
				}
			}
		}
	}
	sc.wantEmails("three days after its vaults were removed")
	sc.wantListed("three days after its vaults were removed")
	if checks != 1 || len(sc.h.keyVault.TokenChecks()) == 0 {
		t.Errorf("its Key Vault token was due %d times in three days", checks)
	}
}

// TestEntraHealthEmailWorksAgainOnlyAfterTheEmail: a Failing email held back for
// the quiet period is followed by Working again only once its Key Vault token is
// checked after the email, not before it (a review of #263).
func TestEntraHealthEmailWorksAgainOnlyAfterTheEmail(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	sc.h.exec(`UPDATE entra_tenants SET recovered_notified_at = now() - interval '1 hour' WHERE tenant_id = $1`, sc.contoso)
	for range 11 {
		sc.sync(errThrottled)
		sc.pass(time.Minute)
	}
	sc.wantEmails("held back")
	sc.checkEntra() // passes, after it became failing
	sc.pass(23 * time.Hour)
	sc.sync(errThrottled)
	sc.wantEmails("once the day is over", sc.failing())
	sc.h.keyVault.RejectConnection(contosoSeed.ClientID, azure.ProblemConsentMissing)
	sc.pass(time.Minute)
	sc.sync(nil)
	sc.wantEmails("a sync passes, as Entra refuses its Key Vault token")
	sc.run()
	sc.wantEmails("its Key Vault token, checked after the email: refused")
	sc.h.keyVault.RejectConnection(contosoSeed.ClientID, "")
	sc.pass(time.Hour)
	sc.checkEntra()
	sc.wantEmails("its Key Vault token, given", sc.works())
}

// TestEntraHealthEmailIsOfItsOrganization: an email about an Entra connection is
// recorded only for its own Organization, whatever the caller says.
func TestEntraHealthEmailIsOfItsOrganization(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	sc.h.createOrg(sc.avery, "Northwind", "northwind")
	var northwind uuid.UUID
	if err := sc.h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = 'northwind'`).Scan(&northwind); err != nil {
		t.Fatal(err)
	}
	sc.h.exec(syncFailing, sc.contoso)
	record := func(org uuid.UUID) error {
		return pgx.BeginFunc(t.Context(), sc.h.pool, func(tx pgx.Tx) error {
			q := dbq.New(tx)
			if err := q.LockOrganizationForKeyShare(t.Context(), org); err != nil {
				return err
			}
			return sc.syncer.Email.Connection(t.Context(), tx, q, org, sc.contoso)
		})
	}
	if err := record(northwind); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("as Northwind's: %v", err)
	}
	sc.wantEmails("as Northwind's")
	if err := record(sc.orgID); err != nil {
		t.Fatal(err)
	}
	sc.wantEmails("as Contoso's", sc.failing())
}

// TestEntraSyncHealthIsStoredOnlyOfItsSync: what a failed sync found is stored
// only if the connection is still the one it used, no other sync finished
// meanwhile, and it wasn't stopped by a check of its permissions, which are a
// part of their own.
func TestEntraSyncHealthIsStoredOnlyOfItsSync(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	ctx, q := t.Context(), dbqOf(sc.h)
	row, err := q.GetEntraTenantForSync(ctx, sc.contoso)
	if err != nil {
		t.Fatal(err)
	}
	stored := func() *string {
		t.Helper()
		var p *string
		if err := sc.h.pool.QueryRow(ctx, `SELECT last_sync_problem FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	problem, now := "unreachable", time.Now()
	failed := func(setAt time.Time, finished *time.Time, keep bool) dbq.RecordSyncFailedParams {
		return dbq.RecordSyncFailedParams{
			TenantID: sc.contoso, Error: new("x"), FailedAt: now, ConnectionSetAt: setAt, FinishedAt: finished, KeepHealth: keep,
			Problem: &problem, FirstFailureAt: &now, SyncMode: row.SyncMode, ReadModeChangedAt: row.SyncModeChangedAt,
		}
	}
	later := row.LastSyncFinishedAt.Add(time.Second)
	for what, p := range map[string]dbq.RecordSyncFailedParams{
		"another sync finished meanwhile":       failed(row.ClientSecretSetAt, &later, false),
		"its connection changed meanwhile":      failed(row.ClientSecretSetAt.Add(-time.Second), row.LastSyncFinishedAt, false),
		"stopped by a check of its permissions": failed(row.ClientSecretSetAt, row.LastSyncFinishedAt, true),
	} {
		if _, err := q.RecordSyncFailed(ctx, p); err != nil {
			t.Fatal(err)
		}
		if got := stored(); got != nil {
			t.Errorf("%s: stored %q", what, *got)
		}
		sc.h.exec(`UPDATE entra_tenants SET last_sync_finished_at = $2 WHERE tenant_id = $1`, sc.contoso, row.LastSyncFinishedAt)
	}
	if _, err := q.RecordSyncFailed(ctx, failed(row.ClientSecretSetAt, row.LastSyncFinishedAt, false)); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got == nil || *got != problem {
		t.Errorf("its own: stored %v", got)
	}
}

// TestEntraConnectionListedOnce: the Overview lists an Entra connection once,
// for what says it doesn't work already, not also for its Key Vault token.
func TestEntraConnectionListedOnce(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	sc.h.exec(`UPDATE entra_tenants SET key_vault_checked_at = now(), key_vault_problem = 'consent_missing', key_vault_first_failure_at = now(),
		key_vault_failing_since = now() WHERE tenant_id = $1`, sc.contoso)
	sc.wantListed("no Key Vault token", "check_failing")
	sc.h.exec(syncFailing, sc.contoso)
	sc.wantListed("and its syncs failing", "sync_failed")
	sc.h.exec(`UPDATE entra_tenants SET last_sync_problem = NULL, first_sync_failure_at = NULL, sync_failing_since = NULL,
		write_mode = 'insufficient', write_insufficient_since = now() WHERE tenant_id = $1`, sc.contoso)
	sc.wantListed("and its Write mode Insufficient", "write_insufficient")
}

// TestEntraHealthEmailAfterASaveThatFixesNothing: a client secret saved while the
// connection is failing clears what was known of it, which isn't that it works:
// Working again waits for a sync with it, and a check of its permissions, and
// sends nothing if they find what they found before (a second review of #263).
func TestEntraHealthEmailAfterASaveThatFixesNothing(t *testing.T) {
	// Its subtests each make a harness, so it holds no slot of its own.
	t.Parallel()
	save := func(sc *entraScene) {
		t.Helper()
		sc.pass(time.Hour)
		sc.h.graph.SetClientSecret(sc.contoso, "the new one")
		wantStatus(t, sc.h.call(sc.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+sc.contoso.String(),
			api.UpdateEntraTenantRequest{ClientSecret: new("the new one")}), http.StatusOK)
		sc.pass(time.Minute)
		// The check of its Key Vault token, due at once, before the next sync.
		if due, err := sc.h.keyVaultConnections.DueEntra(t.Context()); err != nil || len(due) != 1 {
			t.Fatalf("due: %v %v", due, err)
		}
		sc.checkEntra()
		sc.wantEmails("its Key Vault token, checked before any sync with the new client secret")
	}
	t.Run("Write mode Insufficient", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		insufficient := true
		syncer := entra.NewSyncer(sc.h.pool, sc.h.keys, ownedByGraph{Graph: sc.graph, insufficient: &insufficient}, nil, slog.New(slog.DiscardHandler))
		syncer.Email, syncer.Jobs = sc.syncer.Email, sc.syncer.Jobs
		sc.h.exec(`UPDATE entra_tenants SET write_mode_checked_at = NULL WHERE tenant_id = $1`, sc.contoso)
		sc.graph.set(nil)
		_, _ = syncer.Sync(t.Context(), sc.contoso)
		sc.run()
		sc.wantEmails("Insufficient", sc.failing())
		save(sc)
		_, _ = syncer.Sync(t.Context(), sc.contoso)
		sc.run()
		sc.wantEmails("the next sync finds it again")
		sc.wantListed("the next sync finds it again", "write_insufficient")
		// Granted: it works again, and says that the save came since.
		insufficient = false
		sc.h.exec(`UPDATE entra_tenants SET write_mode_checked_at = write_mode_checked_at - interval '5 minutes' WHERE tenant_id = $1`, sc.contoso)
		_, _ = syncer.Sync(t.Context(), sc.contoso)
		sc.run()
		if got := sc.wantEmails("granted", sc.works()); len(got) == 1 &&
			got[0].Summary != vaulthealth.CauseOfEntra(vaulthealth.PartPermissions, vaulthealth.ProblemWriteInsufficient).Was {
			t.Errorf("it says %s", got[0].raw)
		}
	})
	t.Run("Graph refusing its reads", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		refused := &azure.ConnectionError{Problem: azure.ProblemConsentMissing}
		sc.sync(refused)
		sc.wantEmails("Graph refuses", sc.failing())
		save(sc)
		sc.sync(refused)
		sc.run()
		sc.wantEmails("the next sync finds it again")
		sc.wantListed("the next sync finds it again", "sync_failed")
	})
}

// TestEntraHealthEmailOfAWorkerThatWasDown: a sync stopped as the worker stops
// decides nothing, and what may pass needs three syncs in a row to have failed:
// so a deploy, and a restart, either side of a downtime with a sync that fails
// once, send nothing (a second review of #263).
func TestEntraHealthEmailOfAWorkerThatWasDown(t *testing.T) {
	// It has two harnesses of its own at once, sc's and hourly's, and its
	// subtests one each.
	t.Parallel()
	holdHarnesses(t, 2)
	for _, second := range []string{"stopped", "throttled"} {
		t.Run(second, func(t *testing.T) {
			parallel(t)
			sc := newEntraScene(t)
			sc.stop()
			sc.pass(15 * time.Minute) // the worker is down: no syncs
			if second == "stopped" {
				sc.stop()
			} else {
				sc.sync(errThrottled)
			}
			sc.wantEmails("the worker's back")
			sc.wantListed("the worker's back")
			sc.pass(time.Minute)
			sc.sync(nil)
			sc.run()
			sc.wantEmails("the next sync")
		})
	}
	// But syncs that keep failing either side of it are failing, at the third.
	sc := newEntraScene(t)
	sc.sync(errUnreachable)
	sc.pass(15 * time.Minute)
	sc.sync(errUnreachable)
	sc.wantEmails("the worker's back")
	sc.pass(time.Minute)
	sc.sync(errUnreachable)
	sc.wantEmails("the third", sc.failing())

	// However far apart they run: an Organization that syncs once an hour.
	hourly := newEntraScene(t)
	hourly.h.exec(`UPDATE organizations SET sync_interval_seconds = 3600 WHERE id = $1`, hourly.orgID)
	for range 2 {
		hourly.sync(errUnreachable)
		hourly.pass(time.Hour)
	}
	hourly.wantEmails("two, an hour apart")
	hourly.sync(errUnreachable)
	hourly.wantEmails("the third, syncing hourly", hourly.failing())
}

// TestEntraHealthEmailOfInsufficientPastAFullSync: once a full sync is due, every
// sync of an Insufficient connection is one, and stops at the check of its
// permissions; it's still one email, about its permissions, which says what
// that does, and the Overview says that, never that a sync is failing.
func TestEntraHealthEmailOfInsufficientPastAFullSync(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	insufficient := true
	syncer := entra.NewSyncer(sc.h.pool, sc.h.keys, ownedByGraph{Graph: sc.graph, insufficient: &insufficient}, nil, slog.New(slog.DiscardHandler))
	syncer.Email, syncer.Jobs = sc.syncer.Email, sc.syncer.Jobs
	sc.h.exec(`UPDATE entra_tenants SET last_full_sync_at = now() - interval '25 hours' WHERE tenant_id = $1`, sc.contoso)
	passed := 0
	for range 30 {
		sc.graph.set(nil)
		if _, err := syncer.Sync(t.Context(), sc.contoso); err == nil {
			passed++
		}
		sc.run()
		sc.wantListed("Insufficient", "write_insufficient")
		sc.pass(time.Minute)
	}
	if passed != 0 {
		t.Errorf("%d syncs of 30 passed, though a full sync is due", passed)
	}
	got := sc.wantEmails("30 syncs", sc.failing())
	if len(got) == 1 && !strings.Contains(got[0].Stops, "What Lookout shows of the tenant gets out of date") {
		t.Errorf("it says %s", got[0].raw)
	}
}

// TestEntraHealthEmailWaitsForASyncAndAPermissionsCheck: after a save, a check of
// its permissions alone (Test connection) isn't a sync, and a sync that began
// before the save and finished after it isn't one with it, nor a check of its
// permissions: neither, with its Key Vault token's check, makes it work again.
func TestEntraHealthEmailWaitsForASyncAndAPermissionsCheck(t *testing.T) {
	// Its subtests each make a harness, so it holds no slot of its own.
	t.Parallel()
	failSave := func(t *testing.T) (*entraScene, error) {
		t.Helper()
		sc := newEntraScene(t)
		refused := &azure.ConnectionError{Problem: azure.ProblemConsentMissing}
		sc.sync(refused)
		sc.wantEmails("Graph refuses", sc.failing())
		sc.pass(time.Hour)
		sc.h.graph.SetClientSecret(sc.contoso, "the new one")
		wantStatus(t, sc.h.call(sc.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+sc.contoso.String(),
			api.UpdateEntraTenantRequest{ClientSecret: new("the new one")}), http.StatusOK)
		sc.pass(time.Minute)
		return sc, refused
	}
	t.Run("Test connection, which checks its permissions", func(t *testing.T) {
		parallel(t)
		sc, refused := failSave(t)
		sc.h.testConnection(sc.avery, "contoso", sc.contoso)
		sc.checkEntra()
		sc.wantEmails("its permissions and Key Vault token checked, but no sync")
		sc.sync(refused)
		sc.run()
		sc.wantEmails("a sync, which Graph still refuses")
	})
	t.Run("a sync that began before the save", func(t *testing.T) {
		parallel(t)
		sc, refused := failSave(t)
		// As it records when it finishes, though not what it found.
		sc.h.exec(`UPDATE entra_tenants SET last_sync_finished_at = now() WHERE tenant_id = $1`, sc.contoso)
		sc.checkEntra()
		sc.wantEmails("a sync from before the save finished, and its Key Vault token checked")
		sc.sync(refused)
		sc.run()
		sc.wantEmails("a sync, which Graph still refuses")
	})
}

// TestEntraHealthEmailOfDeploysWhileFailing: a sync stopped as the worker stops
// decides nothing, though it's within a run of failures: it counts no failure,
// and starts the count again, keeping since when they failed.
func TestEntraHealthEmailOfDeploysWhileFailing(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	sc.sync(errUnreachable)
	sc.pass(5 * time.Minute)
	sc.stop()
	sc.pass(5 * time.Minute)
	sc.stop()
	sc.wantEmails("stopped syncs, 10 minutes after the first failure")
	sc.wantListed("stopped syncs, 10 minutes after the first failure")
	sc.pass(time.Minute)
	// The stopped syncs started the run again, as it wasn't failing yet: this is
	// its first failure, and the 10 minutes are counted from it.
	sc.sync(errUnreachable)
	sc.wantEmails("the first sync that fails since the deploys, 11 minutes after the one before them")
	for i := 2; i <= 3; i++ {
		sc.pass(4 * time.Minute)
		sc.sync(errUnreachable)
		sc.wantEmails(fmt.Sprintf("failure %d since the deploys, %d minutes after the first", i, 4*(i-1)))
	}
	sc.pass(2 * time.Minute)
	sc.sync(errUnreachable)
	sc.wantEmails("the fourth since the deploys, 10 minutes after the first", sc.failing())
}

// failThenSave is a connection emailed as failing as Graph refuses its reads,
// whose client secret an Organization admin then saves, which fixes nothing.
func failThenSave(t *testing.T) (*entraScene, error) {
	t.Helper()
	sc := newEntraScene(t)
	refused := &azure.ConnectionError{Problem: azure.ProblemConsentMissing}
	sc.sync(refused)
	sc.wantEmails("Graph refuses", sc.failing())
	sc.pass(time.Hour)
	sc.h.graph.SetClientSecret(sc.contoso, "the new one")
	wantStatus(t, sc.h.call(sc.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+sc.contoso.String(),
		api.UpdateEntraTenantRequest{ClientSecret: new("the new one")}), http.StatusOK)
	sc.pass(time.Minute)
	return sc, refused
}

// TestEntraHealthEmailOfSyncsThatSayNothingOfASave: a sync counts after a save
// only once its outcome is stored with the new client secret: not one stopped as
// the worker stops, though it checked the permissions first, nor one with the
// old client secret that finished after the save (a third review of #263).
func TestEntraHealthEmailOfSyncsThatSayNothingOfASave(t *testing.T) {
	// Its subtests each make a harness, so it holds no slot of its own.
	t.Parallel()
	t.Run("a deploy stops the first sync", func(t *testing.T) {
		parallel(t)
		sc, refused := failThenSave(t)
		sc.stop()
		sc.checkEntra()
		sc.wantEmails("a stopped sync, and its Key Vault token checked")
		sc.sync(refused)
		sc.run()
		sc.wantEmails("a sync, which Graph still refuses")
	})
	t.Run("a sync with the old client secret, and Test connection", func(t *testing.T) {
		parallel(t)
		sc, refused := failThenSave(t)
		sc.h.exec(`UPDATE entra_tenants SET last_sync_finished_at = now() WHERE tenant_id = $1`, sc.contoso)
		sc.h.testConnection(sc.avery, "contoso", sc.contoso)
		sc.checkEntra()
		sc.wantEmails("an old sync finished, Test connection, and its Key Vault token checked")
		sc.sync(refused)
		sc.run()
		sc.wantEmails("a sync, which Graph still refuses")
	})
}

// TestEntraHealthEmailOfAShortDeploy: two syncs throttled either side of a deploy
// of 9 minutes are no outage (a third review of #263).
func TestEntraHealthEmailOfAShortDeploy(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	sc.sync(errThrottled)
	sc.pass(time.Minute)
	sc.stop()
	sc.pass(9 * time.Minute)
	sc.sync(errThrottled)
	sc.wantEmails("two throttled syncs either side of a 9-minute deploy")
	sc.pass(time.Minute)
	sc.sync(nil)
	sc.run()
	sc.wantEmails("the next sync passes")
}

// TestEntraHealthEmailOfSlowSyncs: syncs that keep failing are an outage however
// slowly they run, as when the queue is backed up (a third review of #263).
func TestEntraHealthEmailOfSlowSyncs(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	for range 30 {
		sc.sync(errUnreachable)
		sc.pass(12 * time.Minute)
	}
	sc.wantEmails("30 failed syncs over 6 hours, 12 minutes apart", sc.failing())
	sc.wantListed("30 failed syncs over 6 hours", "sync_failed")
}

// TestEntraHealthEmailOfSyncsThatRunOutOfTime: a sync that runs out of time,
// unlike one the worker stops, is a failure that may pass, which counts.
func TestEntraHealthEmailOfSyncsThatRunOutOfTime(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	late := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		sc.graph.set(func() error { <-ctx.Done(); return ctx.Err() })
		if _, err := sc.syncer.Sync(ctx, sc.contoso); err == nil {
			t.Fatal("a sync that ran out of time passed")
		}
	}
	for range 2 {
		late()
		sc.pass(5 * time.Minute)
	}
	sc.wantEmails("two")
	late()
	if got := sc.wantEmails("the third, 10 minutes after the first", sc.failing()); len(got) == 1 &&
		got[0].Summary != vaulthealth.CauseOfEntra(vaulthealth.PartSync, vaulthealth.ProblemSyncStopped).Is {
		t.Errorf("it says %s", got[0].raw)
	}
}

// TestEntraHealthEmailOnceItsVaultsAreGoneAndASyncFails: the email that a
// connection emailed for want of a Key Vault token no longer needs one goes,
// though a sync forgot its token's health before a check of it did (a third
// review of #263).
func TestEntraHealthEmailOnceItsVaultsAreGoneAndASyncFails(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	sc.h.keyVault.RejectConnection(contosoSeed.ClientID, azure.ProblemConsentMissing)
	sc.check(sc.vault.Id)
	sc.checkEntra()
	sc.wantEmails("no Key Vault token", sc.failing())
	wantStatus(t, sc.h.call(sc.avery, http.MethodDelete, "/api/v1/orgs/contoso/key-vaults/"+sc.vault.Id.String()+"?confirm="+url.QueryEscape(sc.vault.Name), nil),
		http.StatusNoContent)
	sc.sync(&azure.ConnectionError{Problem: azure.ProblemInvalidSecret})
	sc.run()
	sc.wantEmails("a sync fails")
	sc.pass(time.Minute)
	sc.sync(nil)
	sc.run()
	if got := sc.wantEmails("its syncs pass", sc.works()); len(got) == 1 && !strings.Contains(got[0].raw, `"noVaults": true`) {
		t.Errorf("it says %s", got[0].raw)
	}
}

func (sc *entraScene) syncFailures() int32 {
	sc.h.t.Helper()
	var n int32
	if err := sc.h.pool.QueryRow(sc.h.t.Context(), `SELECT sync_failures FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&n); err != nil {
		sc.h.t.Fatal(err)
	}
	return n
}

func (sc *entraScene) firstSyncFailure() *time.Time {
	sc.h.t.Helper()
	var first *time.Time
	if err := sc.h.pool.QueryRow(sc.h.t.Context(), `SELECT first_sync_failure_at FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&first); err != nil {
		sc.h.t.Fatal(err)
	}
	return first
}

// TestEntraHealthEmailOfFailuresEitherSideOfADeploy: a sync the worker stops
// starts the run of failures again, until they're failing: so 2 failed syncs, a
// deploy and 1 more are no outage, and an outage that a deploy comes in the
// middle of is failing once 3 syncs after it have failed over 10 minutes (the
// fourth and fifth reviews of #263).
func TestEntraHealthEmailOfFailuresEitherSideOfADeploy(t *testing.T) {
	// Its subtests each make a harness, so it holds no slot of its own.
	t.Parallel()
	t.Run("two, and one", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		sc.sync(errThrottled)
		sc.pass(time.Minute)
		sc.sync(errThrottled)
		sc.pass(time.Minute)
		sc.stop()
		sc.pass(15 * time.Minute)
		sc.sync(errThrottled)
		sc.wantEmails("2 throttled, a deploy of 15 minutes, 1 throttled")
		sc.wantListed("2 throttled, a deploy of 15 minutes, 1 throttled")
		sc.pass(time.Minute)
		sc.sync(nil)
		sc.run()
		sc.wantEmails("the next sync passes")
	})
	t.Run("an outage, with a deploy", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		sc.sync(errUnreachable)
		sc.pass(time.Minute)
		sc.sync(errUnreachable)
		sc.pass(time.Minute)
		sc.stop()
		sc.pass(15 * time.Minute)
		for range 2 {
			sc.sync(errUnreachable)
			sc.pass(5 * time.Minute)
		}
		sc.wantEmails("2 failed syncs after the restart")
		sc.sync(errUnreachable)
		if got := sc.wantEmails("the third after the restart, 10 minutes after the first", sc.failing()); len(got) == 1 && time.Since(got[0].FailingSince) > time.Minute {
			t.Errorf("failing since %s, want now: it's the third after the restart that makes it so", got[0].FailingSince)
		}
	})
}

// TestEntraHealthEmailOfFailuresEitherSideOfInsufficient: days of Write mode
// Insufficient, whose syncs stop at the check of its permissions, start the
// count again too.
func TestEntraHealthEmailOfFailuresEitherSideOfInsufficient(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	sc.sync(errThrottled)
	sc.pass(time.Minute)
	sc.sync(errThrottled)
	sc.h.graph.SetWriteMode(sc.contoso, azure.WriteModeInsufficient)
	sc.h.exec(`UPDATE entra_tenants SET last_full_sync_at = now() - interval '3 days', write_mode_checked_at = now() - interval '3 days' WHERE tenant_id = $1`, sc.contoso)
	sc.sync(nil)
	sc.run()
	sc.wantEmails("Insufficient", sc.failing())
	if n := sc.syncFailures(); n != 0 {
		t.Errorf("Insufficient: %d failures counted, want 0", n)
	}
	sc.pass(48 * time.Hour)
	sc.h.graph.SetWriteMode(sc.contoso, azure.WriteModeTenantWide)
	sc.h.exec(`UPDATE entra_tenants SET write_mode_checked_at = now() - interval '3 days' WHERE tenant_id = $1`, sc.contoso)
	sc.sync(errThrottled)
	sc.run()
	sc.wantEmails("granted, and one sync throttled")
	sc.wantListed("granted, and one sync throttled")
	sc.pass(time.Minute)
	sc.sync(nil)
	sc.run()
	sc.wantEmails("a sync passes", sc.works())
}

// TestEntraHealthEmailOfSyncsAtOnce: two syncs of one tenant at once, both
// failing, count once.
func TestEntraHealthEmailOfSyncsAtOnce(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	for round := range 3 {
		release := make(chan struct{})
		var entered sync.WaitGroup
		entered.Add(2)
		sc.graph.set(func() error { entered.Done(); <-release; return errUnreachable })
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { _, _ = sc.syncer.Sync(t.Context(), sc.contoso) })
		}
		entered.Wait()
		close(release)
		wg.Wait()
		if n := sc.syncFailures(); n != int32(round+1) {
			t.Errorf("round %d: %d failures counted, want %d", round, n, round+1)
		}
		sc.run()
		if round < 2 {
			sc.wantEmails("concurrent round")
		}
		sc.pass(5 * time.Minute)
	}
	sc.wantEmails("third round, 10 minutes", sc.failing())
}

// TestEntraHealthEmailOfASaveBetweenFailures: a save starts the count again,
// though a sync with the old client secret fails after it (a fourth review of
// #263).
func TestEntraHealthEmailOfASaveBetweenFailures(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	sc.sync(errUnreachable)
	sc.pass(5 * time.Minute)
	release := make(chan struct{})
	entered := make(chan struct{})
	sc.graph.set(func() error { close(entered); <-release; return errUnreachable })
	done := make(chan struct{})
	go func() { defer close(done); _, _ = sc.syncer.Sync(t.Context(), sc.contoso) }()
	<-entered
	sc.h.graph.SetClientSecret(sc.contoso, "the new one")
	wantStatus(t, sc.h.call(sc.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+sc.contoso.String(),
		api.UpdateEntraTenantRequest{ClientSecret: new("the new one")}), http.StatusOK)
	close(release)
	<-done
	if n := sc.syncFailures(); n != 0 {
		t.Errorf("a sync with the old client secret, after the save, counted: %d", n)
	}
	sc.pass(20 * time.Minute)
	sc.sync(errUnreachable)
	sc.pass(time.Minute)
	sc.sync(errUnreachable)
	sc.run()
	sc.wantEmails("two after the save")
	sc.pass(10 * time.Minute)
	sc.sync(errUnreachable)
	sc.run()
	sc.wantEmails("three after the save", sc.failing())
}

// TestEntraHealthEmailOfASyncThatRanOutOfTimeWhileLocked: recording a sync that
// ran out of time, and its email, waits for a locked Organization row only so
// long: the failure is stored, and the email is recorded at the next sync,
// though a deploy stops one between (the fourth and fifth reviews of #263).
func TestEntraHealthEmailOfASyncThatRanOutOfTimeWhileLocked(t *testing.T) {
	// Its subtests each make a harness, so it holds no slot of its own.
	t.Parallel()
	t.Run("the next sync fails", func(t *testing.T) { parallel(t); ranOutOfTimeWhileLocked(t, false) })
	t.Run("a deploy, then a sync fails", func(t *testing.T) { parallel(t); ranOutOfTimeWhileLocked(t, true) })
}

func ranOutOfTimeWhileLocked(t *testing.T, deploy bool) {
	sc := newEntraScene(t)
	sc.syncer.RecordTimeout = 500 * time.Millisecond
	// An admin's change, in a connection of its own, as the test pool has one.
	other := dbtest.OtherProcess(t, sc.h.pool)
	sc.sync(errUnreachable)
	sc.pass(5 * time.Minute)
	sc.sync(errUnreachable)
	sc.pass(6 * time.Minute)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	locked := make(chan pgx.Tx, 1)
	admin := t.Context()
	sc.graph.set(func() error {
		tx, err := other.Begin(admin)
		if err != nil {
			t.Error(err)
			return err
		}
		if _, err := tx.Exec(admin, `SELECT 1 FROM organizations WHERE id = $1 FOR UPDATE`, sc.orgID); err != nil {
			t.Error(err)
		}
		locked <- tx
		<-ctx.Done()
		return ctx.Err()
	})
	done := make(chan struct{})
	start := time.Now()
	go func() { defer close(done); _, _ = sc.syncer.Sync(ctx, sc.contoso) }()
	tx := <-locked
	select {
	case <-done:
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("returned after %s", took)
		}
	case <-time.After(5 * time.Second):
		t.Error("still waiting for the Organization's row 5 seconds after its deadline")
		_ = tx.Rollback(t.Context())
		<-done
	}
	_ = tx.Rollback(t.Context())
	var problem *string
	var failures int32
	var since *time.Time
	if err := sc.h.pool.QueryRow(t.Context(), `SELECT last_sync_problem, sync_failures, sync_failing_since FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&problem, &failures, &since); err != nil {
		t.Fatal(err)
	}
	if problem == nil || *problem != vaulthealth.ProblemSyncStopped || failures != 3 || since == nil {
		t.Errorf("the sync that ran out of time stored problem %v, %d failures, failing since %v; want %q, 3 and set", problem, failures, since, vaulthealth.ProblemSyncStopped)
	}
	sc.wantEmails("its email waited for the lock no longer")
	if deploy {
		sc.pass(time.Minute)
		sc.stop()
		sc.run()
		sc.wantEmails("a deploy stops the next sync")
	}
	sc.pass(time.Minute)
	sc.sync(errUnreachable)
	sc.run()
	sc.wantEmails("the next sync that fails", sc.failing())
	sc.pass(time.Minute)
	sc.sync(errUnreachable)
	sc.run()
	sc.wantEmails("and the one after")
}

// TestEntraHealthEmailOfFailuresEitherSideOfADowntime: the time a deploy took
// isn't counted towards the 10 minutes: a throttled sync, 15 minutes down and 3
// throttled syncs a minute apart are no outage, as 4 throttled syncs over 3
// minutes aren't (a fifth review of #263).
func TestEntraHealthEmailOfFailuresEitherSideOfADowntime(t *testing.T) {
	// Its subtests each make a harness, so it holds no slot of its own.
	t.Parallel()
	t.Run("no downtime", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		for range 4 {
			sc.sync(errThrottled)
			sc.run()
			sc.pass(time.Minute)
		}
		sc.wantEmails("4 throttled over 3 minutes")
		sc.sync(nil)
		sc.run()
		sc.wantEmails("passes")
	})
	t.Run("downtime", func(t *testing.T) {
		parallel(t)
		sc := newEntraScene(t)
		sc.sync(errThrottled)
		sc.pass(time.Minute)
		sc.stop()
		sc.pass(15 * time.Minute)
		for range 3 {
			sc.sync(errThrottled)
			sc.run()
			sc.pass(time.Minute)
		}
		sc.wantEmails("1 throttled, 15 minutes down, 3 throttled over 2 minutes")
		sc.wantListed("1 throttled, 15 minutes down, 3 throttled over 2 minutes")
		sc.sync(nil)
		sc.run()
		sc.wantEmails("passes")
	})
}

// TestEntraHealthEmailOfADeployOnceFailing: a deploy leaves a connection that's
// failing failing, and the next sync that passes says it works again.
func TestEntraHealthEmailOfADeployOnceFailing(t *testing.T) {
	parallel(t)
	sc := newEntraScene(t)
	sc.sync(errUnreachable)
	sc.pass(5 * time.Minute)
	sc.sync(errUnreachable)
	sc.pass(6 * time.Minute)
	sc.sync(errUnreachable)
	sc.run()
	sc.wantEmails("failing", sc.failing())
	first := sc.firstSyncFailure()
	sc.stop()
	sc.run()
	sc.wantEmails("a deploy")
	sc.wantListed("a deploy", "sync_failed")
	if got := sc.firstSyncFailure(); first == nil || got == nil || !got.Equal(*first) {
		t.Errorf("a deploy once failing: the first failure is %v, want %v, as it was", got, first)
	}
	sc.pass(time.Minute)
	sc.sync(nil)
	sc.run()
	sc.wantEmails("passes", sc.works())
}
