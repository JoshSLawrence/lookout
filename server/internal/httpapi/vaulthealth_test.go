package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// Health checks of Registered vaults and Key Vault connections: what the worker
// does (package worker, whose tests cover its jobs), and what it shows.

// healthScene is a bindingsOrg with a Registered vault reached with Contoso's
// Entra connection (vault), a Key Vault connection (writer), and two Registered
// vaults reached with it (first and second).
type healthScene struct {
	*bindingsOrg
	vault         api.RegisteredVault
	writer        api.KeyVaultConnection
	first, second api.RegisteredVault
}

const (
	firstVault  = "https://contoso-first.vault.azure.net/"
	secondVault = "https://contoso-second.vault.azure.net/"
)

func newHealthScene(t *testing.T) *healthScene {
	t.Helper()
	o := newBindingsOrg(t)
	sc := &healthScene{bindingsOrg: o, vault: o.paymentsVault(selectedTeams(o.payments.Id)), writer: o.writer(o.contoso)}
	sc.first, sc.second = sc.register("First", firstVault), sc.register("Second", secondVault)
	// The connections' client secrets weren't just saved
	// (vaulthealth.JustSavedFor), which vaulthealth_saved_test.go covers.
	sc.ageSaves(24 * time.Hour)
	return sc
}

// ageSaves makes the connections' client secrets saved this much longer ago.
func (sc *healthScene) ageSaves(by time.Duration) {
	sc.h.t.Helper()
	sc.h.exec(`UPDATE key_vault_connections SET client_secret_set_at = client_secret_set_at - $1::interval`, by)
	sc.h.exec(`UPDATE entra_tenants SET client_secret_set_at = client_secret_set_at - $1::interval`, by)
	sc.h.exec(`UPDATE connection_self_rotations SET client_secret_saved_at = client_secret_saved_at - $1::interval`, by)
}

func (sc *healthScene) register(name, uri string) api.RegisteredVault {
	sc.h.t.Helper()
	res := sc.h.call(sc.avery, http.MethodPost, keyVaultsPath, api.RegisterKeyVaultRequest{
		Name: name, VaultUri: uri, Connection: *keyVaultRef(sc.writer.Id), Sharing: selectedTeams(),
	})
	wantStatus(sc.h.t, res, http.StatusCreated)
	return decode[api.RegisteredVault](sc.h.t, res)
}

// age makes what Lookout knows of the vault or connection this much older.
func (sc *healthScene) age(id uuid.UUID, by time.Duration) {
	sc.h.t.Helper()
	sc.h.exec(`UPDATE registered_vaults SET last_tested_at = last_tested_at - $2::interval,
		first_failure_at = first_failure_at - $2::interval, failing_since = failing_since - $2::interval WHERE id = $1`, id, by)
	sc.h.exec(`UPDATE key_vault_connections SET last_checked_at = last_checked_at - $2::interval,
		first_failure_at = first_failure_at - $2::interval, failing_since = failing_since - $2::interval WHERE id = $1`, id, by)
}

// check runs a check of the vault, as one the worker was asked for.
func (sc *healthScene) check(id uuid.UUID) {
	sc.h.t.Helper()
	if err := sc.h.keyVaults.CheckVault(sc.h.t.Context(), id, false); err != nil {
		sc.h.t.Fatal(err)
	}
}

func (sc *healthScene) checkWriter() {
	sc.h.t.Helper()
	if err := sc.h.keyVaultConnections.Check(sc.h.t.Context(), sc.writer.Id, false); err != nil {
		sc.h.t.Fatal(err)
	}
}

// test presses Test vault, past its rate limit.
func (sc *healthScene) test(id uuid.UUID) api.RegisteredVaultTest {
	sc.h.t.Helper()
	sc.unlimit()
	res := sc.h.call(sc.avery, http.MethodPost, keyVaultPath(id)+"/test", nil)
	wantStatus(sc.h.t, res, http.StatusOK)
	return decode[api.RegisteredVaultTest](sc.h.t, res)
}

func (sc *healthScene) testWriter() api.KeyVaultConnectionTest {
	sc.h.t.Helper()
	sc.unlimit()
	res := sc.h.call(sc.avery, http.MethodPost, keyVaultConnectionPath(sc.writer.Id)+"/test", nil)
	wantStatus(sc.h.t, res, http.StatusOK)
	return decode[api.KeyVaultConnectionTest](sc.h.t, res)
}

// unlimit lets the next manual test run: each is a minute after the last.
func (sc *healthScene) unlimit() {
	at := sc.h.keyVaults.Now().Add(time.Minute)
	sc.h.keyVaults.Now = func() time.Time { return at }
	sc.h.keyVaultConnections.Now = sc.h.keyVaults.Now
}

// wantHealth checks the vault's health, and whether it's failing.
func (sc *healthScene) wantHealth(what string, id uuid.UUID, want api.VaultHealth) api.RegisteredVault {
	sc.h.t.Helper()
	v := sc.vaultDetail(id).Vault
	if v.Health != want || (v.FailingSince != nil) != (want == api.VaultHealthFailing) {
		sc.h.t.Errorf("%s: %s, failing since %v, want %s", what, v.Health, v.FailingSince, want)
	}
	return v
}

func (sc *healthScene) wantWriter(what string, want api.VaultHealth) api.KeyVaultConnection {
	sc.h.t.Helper()
	c := sc.keyVaultConnection(sc.writer.Id)
	if c.Health != want || (c.FailingSince != nil) != (want == api.VaultHealthFailing) {
		sc.h.t.Errorf("%s: %s, failing since %v, want %s", what, c.Health, c.FailingSince, want)
	}
	return c
}

// queued are the vaults and connections that checks are queued of, sorted, and
// clears them.
func (sc *healthScene) queued() []string {
	sc.h.t.Helper()
	rows, err := sc.h.pool.Query(sc.h.t.Context(), `WITH gone AS (DELETE FROM river_job WHERE kind IN ($1, $2) RETURNING args)
		SELECT coalesce(args->>'vaultId', args->>'connectionId') FROM gone ORDER BY 1`,
		vaulthealth.CheckVaultArgs{}.Kind(), vaulthealth.CheckConnectionArgs{}.Kind())
	if err != nil {
		sc.h.t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		sc.h.t.Fatal(err)
	}
	return ids
}

func (sc *healthScene) wantQueued(what string, want ...uuid.UUID) {
	sc.h.t.Helper()
	ids := make([]string, len(want))
	for i, id := range want {
		ids[i] = id.String()
	}
	slices.Sort(ids)
	if got := sc.queued(); !slices.Equal(got, ids) {
		sc.h.t.Errorf("%s: checks queued of %v, want %v", what, got, ids)
	}
}

// TestVaultHealthTransitions covers every way a vault's health changes, by
// scheduled checks and by tests alike.
func TestVaultHealthTransitions(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h, id, name := sc.h, sc.vault.Id, vaultURI(t, testVault).Name
	audited := h.lastAuditID()
	run := map[string]func(){"check": func() { sc.check(id) }, "test": func() { sc.test(id) }}
	const (
		healthy, retrying, failing = api.VaultHealthHealthy, api.VaultHealthRetrying, api.VaultHealthFailing
		blip, broken               = azure.KeyVaultUnreachable, azure.KeyVaultForbidden
	)
	sc.wantHealth("registered", id, healthy)
	for _, steps := range [][]struct {
		how  string
		find azure.KeyVaultProblem
		want api.VaultHealth
	}{
		// A blip, once and then twice.
		{{"check", blip, retrying}, {"check", "", healthy}},
		{{"check", blip, retrying}, {"check", blip, failing}, {"check", blip, failing}, {"check", "", healthy}},
		// It flaps, and never fails twice in a row.
		{{"check", blip, retrying}, {"check", "", healthy}, {"check", blip, retrying}, {"check", "", healthy}, {"check", blip, retrying}, {"test", "", healthy}},
		// Two different problems that may pass.
		{{"check", azure.KeyVaultFailed, retrying}, {"check", blip, failing}, {"check", "", healthy}},
		// Tests count as checks do.
		{{"test", blip, retrying}, {"check", blip, failing}, {"test", "", healthy}},
		{{"check", blip, retrying}, {"test", blip, failing}, {"check", "", healthy}},
		// What a person has to fix, at once.
		{{"check", broken, failing}, {"check", "", healthy}},
		{{"test", broken, failing}, {"test", "", healthy}},
		{{"check", azure.KeyVaultFirewall, failing}, {"check", "", healthy}},
		{{"check", azure.KeyVaultWrongTenant, failing}, {"check", "", healthy}},
		{{"check", blip, retrying}, {"check", broken, failing}, {"check", blip, failing}, {"check", "", healthy}},
	} {
		var since *time.Time
		for i, s := range steps {
			what := fmt.Sprintf("%+v, step %d", steps, i+1)
			h.keyVault.FailVault(name, s.find)
			if i > 0 && steps[i-1].want == retrying {
				sc.age(id, vaulthealth.RetryAfterFailure)
			}
			run[s.how]()
			v := sc.wantHealth(what, id, s.want)
			if v.LastTest == nil || v.LastTest.Ok != (s.find == "") || (s.find != "" && string(*v.LastTest.Problem) != string(s.find)) {
				t.Errorf("%s: last test %+v", what, v.LastTest)
			}
			if s.want == failing {
				// Since it first did, whatever is found later.
				if since != nil && !v.FailingSince.Equal(*since) {
					t.Errorf("%s: failing since %s, want %s", what, v.FailingSince, since)
				}
				since = v.FailingSince
			}
		}
		h.keyVault.FailVault(name, "")
	}
	if h.lastAuditID() != audited {
		t.Error("a check was audited")
	}
	// However often it flapped: what follows is quiet (vaulthealth_email_test.go).
	if n := h.count(`SELECT count(*) FROM notification_events WHERE organization_id = $1 AND kind = 'check_failing'`, sc.orgID); n != 1 {
		t.Errorf("%d emails that it's failing", n)
	}
	if n := h.count(`SELECT count(*) FROM notification_events WHERE organization_id = $1 AND kind = 'check_recovered'`, sc.orgID); n != 1 {
		t.Errorf("%d emails that it works again", n)
	}

	// What its connection gets no token for, by why.
	for p, want := range map[azure.ConnectionProblem]api.VaultHealth{
		azure.ProblemInvalidSecret: failing, azure.ProblemSecretExpired: failing, azure.ProblemAppNotFound: failing,
		azure.ProblemTenantNotFound: failing, azure.ProblemConsentMissing: failing,
		azure.ProblemUnreachable: retrying, azure.ProblemFailed: retrying, azure.ProblemSecretPropagating: retrying,
	} {
		h.keyVault.RejectConnection(contosoSeed.ClientID, p)
		sc.check(id)
		sc.wantHealth(string(p), id, want)
		h.keyVault.RejectConnection(contosoSeed.ClientID, "")
		sc.check(id)
		sc.wantHealth("after "+string(p), id, healthy)
	}

	// A connection whose client secret doesn't open.
	var sealed []byte
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_ciphertext FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = '\x00' WHERE tenant_id = $1`, sc.contoso)
	sc.check(id)
	if v := sc.wantHealth("unreadable", id, failing); *v.LastTest.Problem != api.RegisteredVaultProblemClientSecretUnreadable {
		t.Errorf("unreadable: %+v", v.LastTest)
	}
	h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = $2 WHERE tenant_id = $1`, sc.contoso, sealed)
	sc.check(id)
	sc.wantHealth("readable", id, healthy)

	// Only what a check of it says: an older one is a guess, and one of another
	// client ID says nothing.
	sc.age(id, vaulthealth.StaleAfter+time.Minute)
	h.keyVaults.Now = time.Now
	sc.wantHealth("a pass 12 hours ago", id, api.VaultHealthUnknown)
	h.exec(`UPDATE entra_tenants SET client_id = gen_random_uuid() WHERE tenant_id = $1`, sc.contoso)
	sc.wantHealth("another client ID", id, api.VaultHealthNotTested)
	sc.check(id)
	sc.wantHealth("checked with it", id, healthy)
	// A failure with the old one isn't the first of two.
	h.keyVault.FailVault(name, blip)
	sc.check(id)
	h.exec(`UPDATE entra_tenants SET client_id = gen_random_uuid() WHERE tenant_id = $1`, sc.contoso)
	sc.check(id)
	sc.wantHealth("the first failure with a client ID", id, retrying)

	// Another connection is checked as it's chosen, so nothing's failing.
	sc.age(id, vaulthealth.RetryAfterFailure)
	sc.check(id)
	sc.wantHealth("failing", id, failing)
	h.keyVault.FailVault(name, "")
	wantStatus(t, sc.updateVault(id, api.UpdateRegisteredVaultRequest{Connection: keyVaultRef(sc.writer.Id)}), http.StatusOK)
	sc.wantHealth("another connection", id, healthy)
}

// TestVaultNotAllowedIsFailing covers a vault under a DNS suffix the deployment
// no longer allows: it's failing, without a call, and not checked in vain at
// each look.
func TestVaultNotAllowedIsFailing(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h := sc.h
	gone := sc.registerVault("Elsewhere", "https://contoso-cn.vault.azure.cn/", sc.contoso)
	calls := h.keyVault.Checks()
	for what, check := range map[string]func(){
		"a check": func() { sc.check(gone) },
		"a test": func() {
			wantError(t, h.call(sc.avery, http.MethodPost, keyVaultPath(gone)+"/test", nil), http.StatusBadRequest, "invalid_vault_uri")
		},
	} {
		h.exec(`UPDATE registered_vaults SET last_tested_at = NULL, last_tested_client_id = NULL, last_test_problem = NULL, failing_since = NULL WHERE id = $1`, gone)
		check()
		v := sc.wantHealth(what, gone, api.VaultHealthFailing)
		if v.LastTest == nil || *v.LastTest.Problem != api.RegisteredVaultProblemNotAllowed || !strings.Contains(v.LastTest.Message, "no longer allows this vault URI") {
			t.Errorf("%s: %+v", what, v.LastTest)
		}
	}
	if h.keyVault.Checks() != calls {
		t.Error("Lookout called a vault it doesn't allow")
	}
	if due, err := h.keyVaults.DueVaults(t.Context()); err != nil || slices.Contains(due, gone) {
		t.Errorf("due %v, %v", due, err)
	}
}

// TestConnectionHealth covers a Key Vault connection's checks: what they call,
// and how its health changes.
func TestConnectionHealth(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h, id := sc.h, sc.writer.Id
	const healthy, retrying, failing = api.VaultHealthHealthy, api.VaultHealthRetrying, api.VaultHealthFailing
	if c := sc.wantWriter("added", healthy); c.LastTest == nil || !c.LastTest.Ok {
		t.Errorf("adding it wasn't a check: %+v", c.LastTest)
	}
	audited, version, calls, tokens := h.lastAuditID(), sc.writer.Version, len(h.keyVault.Calls()), len(h.keyVault.TokenChecks())
	sc.checkWriter()
	if len(h.keyVault.Calls()) != calls || len(h.keyVault.TokenChecks()) != tokens+1 {
		t.Error("a check of a connection isn't one token, and no call to a vault")
	}
	for p, want := range map[azure.ConnectionProblem]api.VaultHealth{
		azure.ProblemInvalidSecret: failing, azure.ProblemSecretExpired: failing, azure.ProblemAppNotFound: failing,
		azure.ProblemTenantNotFound: failing, azure.ProblemConsentMissing: failing,
		azure.ProblemUnreachable: retrying, azure.ProblemFailed: retrying, azure.ProblemSecretPropagating: retrying,
	} {
		h.keyVault.RejectConnection(sc.writer.ClientId, p)
		sc.checkWriter()
		c := sc.wantWriter(string(p), want)
		if c.LastTest.Ok || string(*c.LastTest.Problem) != string(p) || c.LastTest.Message != p.KeyVaultAdvice() {
			t.Errorf("%s: %+v", p, c.LastTest)
		}
		since := c.FailingSince
		if since == nil {
			sc.age(id, vaulthealth.RetryAfterFailure)
		}
		sc.checkWriter()
		again := failing
		if p == azure.ProblemSecretPropagating {
			again = retrying
		}
		if c := sc.wantWriter(string(p)+", again", again); since != nil && !c.FailingSince.Equal(*since) {
			t.Errorf("%s: failing since %s, then %s", p, since, c.FailingSince)
		}
		h.keyVault.RejectConnection(sc.writer.ClientId, "")
		sc.testWriter()
		sc.wantWriter("after "+string(p), healthy)
	}
	// An Entra that doesn't answer in time says nothing definite.
	h.keyVaultConnections.CheckTimeout = time.Nanosecond
	sc.checkWriter()
	sc.wantWriter("no answer in time", retrying)
	h.keyVaultConnections.CheckTimeout = azure.RequestTimeout

	// Saving a client secret checks it, so it's healthy at once, and a name
	// changes nothing.
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemInvalidSecret)
	sc.checkWriter()
	sc.wantWriter("refused", failing)
	wantStatus(t, sc.patchKeyVaultConnection(id, api.UpdateKeyVaultConnectionRequest{Version: version, DisplayName: new("Renamed")}), http.StatusOK)
	c := sc.wantWriter("renamed", failing)
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.unlimit()
	wantStatus(t, sc.patchKeyVaultConnection(id, api.UpdateKeyVaultConnectionRequest{Version: c.Version, ClientSecret: new("renewed")}), http.StatusOK)
	sc.wantWriter("renewed", healthy)

	// A client secret that doesn't open fails at once, and is due again as any that's
	// failing, whether or not the worker has marked it, which calls nothing.
	var sealed []byte
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_ciphertext FROM key_vault_connections WHERE id = $1`, id).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE key_vault_connections SET client_secret_ciphertext = '\x00' WHERE id = $1`, id)
	sc.checkWriter()
	if c := sc.wantWriter("unreadable", failing); *c.LastTest.Problem != api.ConnectionProblemClientSecretUnreadable {
		t.Errorf("unreadable: %+v", c.LastTest)
	}
	sc.age(id, 100*time.Hour)
	h.exec(`UPDATE key_vault_connections SET client_secret_unreadable_at = now(), client_secret_unreadable_reason = 'x' WHERE id = $1`, id)
	if due, err := h.keyVaultConnections.Due(t.Context()); err != nil || !slices.Contains(due, id) {
		t.Errorf("unreadable, it isn't due: %v, %v", due, err)
	}
	tokens = len(h.keyVault.TokenChecks())
	for range 2 {
		if err := h.keyVaultConnections.Check(t.Context(), id, true); err != nil {
			t.Fatal(err)
		}
	}
	sc.wantWriter("marked unreadable", failing)
	h.keyVaultConnections.Now = time.Now
	if due, err := h.keyVaultConnections.Due(t.Context()); err != nil || len(due) != 0 || len(h.keyVault.TokenChecks()) != tokens {
		t.Errorf("unreadable, and just checked, it's due: %v, %v", due, err)
	}
	h.keyVaultConnections.Now = h.keyVaults.Now
	sc.age(id, 100*time.Hour)
	h.exec(`UPDATE key_vault_connections SET client_secret_ciphertext = $2, client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL WHERE id = $1`, id, sealed)
	if due, err := h.keyVaultConnections.Due(t.Context()); err != nil || !slices.Contains(due, id) {
		t.Errorf("readable again, it isn't due: %v, %v", due, err)
	}
	sc.checkWriter()
	sc.wantWriter("readable again", healthy)

	// Checks are no version, and no one's action.
	if got := sc.keyVaultConnection(id).Version; got != version+2 {
		t.Errorf("version %d, want %d", got, version+2)
	}
	for _, e := range h.auditSince(audited) {
		if e != "key_vault_connection.updated" && e != "key_vault_connection.client_secret_replaced" {
			t.Errorf("audited %s", e)
		}
	}

	// One never checked, as those from before checks are.
	h.exec(`UPDATE key_vault_connections SET last_checked_at = NULL WHERE id = $1`, id)
	if c := sc.wantWriter("never checked", api.VaultHealthNotTested); c.LastTest != nil {
		t.Errorf("never checked: %+v", c.LastTest)
	}
	sc.checkWriter()
	h.keyVaultConnections.Now = time.Now
	sc.age(id, vaulthealth.StaleAfter+time.Minute)
	sc.wantWriter("a pass 12 hours ago", api.VaultHealthUnknown)
}

// auditSince are the actions of the audit entries after the one with this ID.
func (h *harness) auditSince(id int64) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT action FROM audit_entries WHERE id > $1 ORDER BY id`, id)
	if err != nil {
		h.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

// TestConnectionCheckIsOfItsCurrentSecret covers a connection that a
// self-rotation has just switched to a client secret Entra refuses: calls go on
// with the previous one, so its vaults are healthy, and its own check says the
// current one isn't accepted yet, which passes.
func TestConnectionCheckIsOfItsCurrentSecret(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h, id := sc.h, sc.writer.Id
	var previous []byte
	var keyVersion int32
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_key_version, client_secret_ciphertext FROM key_vault_connections WHERE id = $1`, id).Scan(&keyVersion, &previous); err != nil {
		t.Fatal(err)
	}
	sealed := h.sealKeyVaultSecret(id, "propagating")
	h.exec(`UPDATE key_vault_connections SET client_secret_ciphertext = $2 WHERE id = $1`, id, sealed)
	h.exec(`WITH r AS (
			INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id, client_secret_saved_at)
			SELECT $1, 'key_vault', id, client_secret_set_at FROM key_vault_connections WHERE id = $2
			RETURNING id, generation
		) INSERT INTO connection_previous_client_secrets (self_rotation_id, generation, key_version, ciphertext, usable_until)
		SELECT id, generation, $3, $4, now() + interval '1 hour' FROM r`, sc.orgID, id, keyVersion, previous)
	h.keyVault.RefuseSecret("propagating", true)

	sc.check(sc.first.Id)
	sc.wantHealth("its vault", sc.first.Id, api.VaultHealthHealthy)
	sc.checkWriter()
	if c := sc.wantWriter("propagating", api.VaultHealthRetrying); *c.LastTest.Problem != api.ConnectionProblemSecretPropagating {
		t.Errorf("propagating: %+v", c.LastTest)
	}
	// However long it takes, it's never failing while calls go on.
	for range 3 {
		sc.age(id, vaulthealth.RetryAfterFailure)
		sc.checkWriter()
		sc.wantWriter("still propagating", api.VaultHealthRetrying)
		sc.check(sc.first.Id)
		sc.wantHealth("its vault, still", sc.first.Id, api.VaultHealthHealthy)
	}
	// Its vault does fail if Entra refuses the previous one too.
	h.keyVault.RefuseSecret(vaultWriterSecret, true)
	sc.check(sc.first.Id)
	sc.wantHealth("neither accepted", sc.first.Id, api.VaultHealthRetrying)
	sc.age(sc.first.Id, vaulthealth.RetryAfterFailure)
	sc.check(sc.first.Id)
	sc.wantHealth("neither accepted, for long", sc.first.Id, api.VaultHealthFailing)
	h.keyVault.RefuseSecret(vaultWriterSecret, false)
	sc.check(sc.first.Id)
	sc.wantHealth("the previous one accepted", sc.first.Id, api.VaultHealthHealthy)
	// A blip of Entra's after it isn't the second of two.
	sc.age(id, vaulthealth.RetryAfterFailure)
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemUnreachable)
	sc.checkWriter()
	sc.wantWriter("a blip after it", api.VaultHealthRetrying)
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	// Accepted by the next check.
	h.keyVault.RefuseSecret("propagating", false)
	sc.checkWriter()
	sc.wantWriter("accepted", api.VaultHealthHealthy)
	// Never accepted, it's the client secret that's wrong once the hour's over.
	h.keyVault.RefuseSecret("propagating", true)
	h.exec(`UPDATE connection_previous_client_secrets SET switched_at = now() - interval '2 hours', usable_until = now() - interval '1 hour'`)
	sc.checkWriter()
	if c := sc.wantWriter("after the hour", api.VaultHealthFailing); *c.LastTest.Problem != api.ConnectionProblemInvalidSecret {
		t.Errorf("after the hour: %+v", c.LastTest)
	}
}

// TestChecksThatOverlap covers a check that another is recorded during: one blip
// that both meet isn't two failures in a row, and what's newer stands.
func TestChecksThatOverlap(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h, id, name := sc.h, sc.vault.Id, vaultURI(t, testVault).Name
	// during runs do once, after the next check reached the vault, and before it
	// hears back.
	during := func(do func()) {
		h.hooks.beforeCheck = func(context.Context) {
			h.hooks.beforeCheck = nil
			do()
		}
	}
	reset := func() {
		h.keyVault.FailVault(name, "")
		sc.check(id)
		sc.wantHealth("reset", id, api.VaultHealthHealthy)
	}

	// A blip, met by a scheduled check and a test.
	h.keyVault.FailVault(name, azure.KeyVaultUnreachable)
	during(func() { sc.test(id) })
	sc.check(id)
	sc.wantHealth("a test during a check", id, api.VaultHealthRetrying)
	reset()
	// The other way round.
	h.keyVault.FailVault(name, azure.KeyVaultUnreachable)
	during(func() { sc.check(id) })
	sc.test(id)
	sc.wantHealth("a check during a test", id, api.VaultHealthRetrying)
	// The next one does count, once it's long enough after.
	sc.age(id, vaulthealth.RetryAfterFailure)
	sc.check(id)
	sc.wantHealth("a check after both", id, api.VaultHealthFailing)
	// And one that overlaps another leaves it failing, since when it was.
	since := *sc.vaultDetail(id).Vault.FailingSince
	during(func() { sc.check(id) })
	sc.test(id)
	if v := sc.wantHealth("still failing", id, api.VaultHealthFailing); !v.FailingSince.Equal(since) {
		t.Errorf("failing since %s, then %s", since, v.FailingSince)
	}
	reset()

	// A scheduled check that failed doesn't undo a test that has passed since.
	h.keyVault.FailVault(name, azure.KeyVaultForbidden)
	during(func() {
		h.keyVault.FailVault(name, "")
		sc.test(id)
		h.keyVault.FailVault(name, azure.KeyVaultForbidden)
	})
	sc.check(id)
	sc.wantHealth("a pass during a check", id, api.VaultHealthHealthy)
	// Nor one that passed a test that has failed since.
	h.keyVault.FailVault(name, "")
	h.hooks.afterCheck = func() {
		h.hooks.afterCheck = nil
		h.keyVault.FailVault(name, azure.KeyVaultForbidden)
		sc.test(id)
	}
	sc.check(id)
	sc.wantHealth("a failure during a check", id, api.VaultHealthFailing)
	// A test stands over a check: an Organization admin asked for it.
	during(func() {
		sc.check(id)
		h.keyVault.FailVault(name, "")
	})
	sc.test(id)
	sc.wantHealth("a test after a check", id, api.VaultHealthHealthy)

	// A connection's, likewise.
	h.hooks.afterCheckToken = func() {
		h.hooks.afterCheckToken = nil
		h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemInvalidSecret)
		sc.testWriter()
	}
	sc.checkWriter()
	sc.wantWriter("a failure during a check", api.VaultHealthFailing)
}

// TestCheckWhileItChanges covers a vault or connection that changes, or goes,
// while it's checked: the check says nothing of what it is now.
func TestCheckWhileItChanges(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h := sc.h
	id, name := sc.vault.Id, vaultURI(t, testVault).Name
	before := func(do func()) {
		h.hooks.beforeCheck = func(context.Context) {
			h.hooks.beforeCheck = nil
			do()
		}
	}

	// The vault gets another connection, which works.
	h.keyVault.SetVaultTenant(name, sc.fabr)
	before(func() {
		wantStatus(t, sc.updateVault(id, api.UpdateRegisteredVaultRequest{Connection: entraRef(sc.fabr)}), http.StatusOK)
	})
	sc.check(id)
	sc.wantHealth("another connection", id, api.VaultHealthHealthy)
	// Its connection gets another client ID.
	h.keyVault.FailVault(name, azure.KeyVaultForbidden)
	before(func() {
		h.exec(`UPDATE entra_tenants SET client_id = gen_random_uuid() WHERE tenant_id = $1`, sc.fabr)
	})
	sc.check(id)
	sc.wantHealth("another client ID", id, api.VaultHealthNotTested)
	// It's removed.
	before(func() {
		wantStatus(t, h.call(sc.avery, http.MethodDelete, keyVaultPath(id)+"?confirm=Payments+production", nil), http.StatusNoContent)
	})
	sc.check(id)
	// And was already.
	sc.check(id)
	sc.check(uuid.New())

	// A Key Vault connection is given a working client secret while its vault's
	// check, with the old one, is refused: the vault is checked again, with the
	// new one, rather than failing until the next check, as nothing else would be
	// queued beside the one that's running.
	vault := sc.first.Id
	h.keyVault.RefuseSecret(vaultWriterSecret, true)
	sc.check(vault)
	sc.wantHealth("its connection refused", vault, api.VaultHealthFailing)
	calls := h.keyVault.Checks()
	before(func() {
		sc.unlimit()
		wantStatus(t, sc.patchKeyVaultConnection(sc.writer.Id, api.UpdateKeyVaultConnectionRequest{Version: sc.writer.Version, ClientSecret: new("renewed")}), http.StatusOK)
	})
	sc.check(vault)
	sc.wantHealth("its connection renewed", vault, api.VaultHealthHealthy)
	if got := h.keyVault.Checks() - calls; got != 2 {
		t.Errorf("%d checks of it, want 2", got)
	}
	// Only then: a vault of its own problem isn't checked twice.
	h.keyVault.FailVault(vaultURI(t, firstVault).Name, azure.KeyVaultForbidden)
	calls = h.keyVault.Checks()
	before(func() { sc.testWriter() })
	sc.check(vault)
	sc.wantHealth("its own problem", vault, api.VaultHealthFailing)
	if got := h.keyVault.Checks() - calls; got != 1 {
		t.Errorf("%d checks of it, want 1", got)
	}
	h.keyVault.FailVault(vaultURI(t, firstVault).Name, "")

	// The connection's own check, with the old client secret, isn't recorded
	// against the new one, nor a test of it.
	renew := func(secret string) {
		h.hooks.afterCheckToken = nil
		sc.unlimit()
		wantStatus(t, sc.patchKeyVaultConnection(sc.writer.Id, api.UpdateKeyVaultConnectionRequest{Version: sc.keyVaultConnection(sc.writer.Id).Version, ClientSecret: &secret}), http.StatusOK)
	}
	h.hooks.afterCheckToken = func() { renew("once more") }
	tested := sc.keyVaultConnection(sc.writer.Id).LastTest.TestedAt
	sc.checkWriter()
	after := sc.wantWriter("renewed during a check", api.VaultHealthHealthy)
	if !after.LastTest.TestedAt.After(tested) {
		t.Error("saving a client secret wasn't a check")
	}
	// A self-rotation's switch records no check of its own.
	h.hooks.afterCheckToken = func() {
		h.hooks.afterCheckToken = nil
		h.exec(`UPDATE key_vault_connections SET client_secret_ciphertext = $2 WHERE id = $1`, sc.writer.Id, h.sealKeyVaultSecret(sc.writer.Id, "rotated"))
	}
	if got := sc.testWriter(); !got.Ok || got.TestedAt.IsZero() {
		t.Errorf("a test while the client secret changed: %+v", got)
	}
	if got := sc.keyVaultConnection(sc.writer.Id).LastTest; !got.TestedAt.Equal(after.LastTest.TestedAt) {
		t.Errorf("a test with the old client secret was stored: %+v", got)
	}

	// Removed while it's checked, and before.
	for _, v := range []uuid.UUID{sc.first.Id, sc.second.Id} {
		h.exec(`DELETE FROM registered_vaults WHERE id = $1`, v)
	}
	h.hooks.afterCheckToken = func() {
		h.hooks.afterCheckToken = nil
		wantStatus(t, sc.removeKeyVaultConnection(sc.writer), http.StatusNoContent)
	}
	sc.checkWriter()
	sc.checkWriter()
}

// TestCheckWhileItsConnectionIsChecked covers a vault's check that gets no token
// while its Key Vault connection is found to get one, with no client secret saved:
// by a self-rotation's switch, or a check of its own. What the vault's check was
// refused for may be gone, so it's made again.
func TestCheckWhileItsConnectionIsChecked(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h, id := sc.h, sc.first.Id
	// during checks the vault, and runs do before Entra refuses the client secret
	// that the check has read.
	during := func(what string, want api.VaultHealth, do func()) {
		t.Helper()
		h.hooks.beforeCheck = func(context.Context) {
			h.hooks.beforeCheck = nil
			do()
		}
		saved := sc.keyVaultConnection(sc.writer.Id).ClientSecretSetAt
		checks := h.keyVault.Checks()
		sc.check(id)
		sc.wantHealth(what, id, want)
		if got := h.keyVault.Checks() - checks; got != 2 {
			t.Errorf("%s: %d checks of it, want 2", what, got)
		}
		if got := sc.keyVaultConnection(sc.writer.Id).ClientSecretSetAt; !got.Equal(saved) {
			t.Errorf("%s: a client secret was saved", what)
		}
	}
	during("a check of its connection", api.VaultHealthFailing, func() {
		sc.checkWriter()
		h.keyVault.RefuseSecret(vaultWriterSecret, true)
	})
	during("a self-rotation's switch", api.VaultHealthHealthy, func() {
		row, err := dbqOf(h).GetKeyVaultConnection(t.Context(), dbq.GetKeyVaultConnectionParams{OrganizationID: sc.orgID, ID: sc.writer.Id})
		if err != nil {
			t.Fatal(err)
		}
		if n, err := dbqOf(h).SwitchKeyVaultConnectionSecret(t.Context(), dbq.SwitchKeyVaultConnectionSecretParams{
			KeyVersion: row.ClientSecretKeyVersion, Ciphertext: h.sealKeyVaultSecret(sc.writer.Id, "rotated"), OrganizationID: sc.orgID, ID: sc.writer.Id, SavedAt: row.ClientSecretSetAt,
		}); err != nil || n != 1 {
			t.Fatalf("switched %d, %v", n, err)
		}
	})
}

// TestCheckThatIsStopped covers a worker that stops while it checks: nothing is
// recorded, and what it was checking is still due.
func TestCheckThatIsStopped(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h, id := sc.h, sc.vault.Id
	sc.age(id, vaulthealth.CheckEvery)
	sc.age(sc.writer.Id, vaulthealth.CheckEvery)
	tested, checked := sc.vaultDetail(id).Vault.LastTest.TestedAt, sc.keyVaultConnection(sc.writer.Id).LastTest.TestedAt
	ctx, stop := context.WithCancel(t.Context())
	h.hooks.beforeCheck = func(context.Context) { stop() }
	if err := h.keyVaults.CheckVault(ctx, id, true); err == nil {
		t.Error("it recorded something")
	}
	h.hooks.beforeCheck = nil
	if err := h.keyVaultConnections.Check(ctx, sc.writer.Id, true); err == nil {
		t.Error("it recorded something")
	}
	if v := sc.vaultDetail(id).Vault; !v.LastTest.TestedAt.Equal(tested) || v.Health != api.VaultHealthHealthy {
		t.Errorf("recorded %+v", v.LastTest)
	}
	if c := sc.keyVaultConnection(sc.writer.Id); !c.LastTest.TestedAt.Equal(checked) {
		t.Errorf("recorded %+v", c.LastTest)
	}
	if due, err := h.keyVaults.DueVaults(t.Context()); err != nil || !slices.Contains(due, id) {
		t.Errorf("due %v, %v", due, err)
	}
	if due, err := h.keyVaultConnections.Due(t.Context()); err != nil || !slices.Contains(due, sc.writer.Id) {
		t.Errorf("due %v, %v", due, err)
	}
}

// TestDueChecks covers what's due a check, and when, of every Organization.
func TestDueChecks(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h := sc.h
	// Lookout's clock is stopped an hour from now, so nothing just registered is
	// due, and each test moves it.
	base := nowMicro()
	now := base
	h.keyVaults.Now = func() time.Time { return now }
	h.keyVaultConnections.Now = h.keyVaults.Now
	dueVaults := func() []uuid.UUID {
		t.Helper()
		ids, err := h.keyVaults.DueVaults(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	dueConnections := func() []uuid.UUID {
		t.Helper()
		ids, err := h.keyVaultConnections.Due(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if v, c := dueVaults(), dueConnections(); len(v) != 0 || len(c) != 0 {
		t.Fatalf("just registered, %v and %v are due", v, c)
	}
	for _, tc := range []struct {
		what    string
		problem *string
		failing bool
		after   time.Duration
	}{
		{"healthy", nil, false, 6 * time.Hour},
		{"retrying", new("unreachable"), false, 10 * time.Minute},
		{"failing", new("forbidden"), true, time.Hour},
	} {
		var since *time.Time
		if tc.failing {
			since = &base
		}
		first := &base
		if tc.problem == nil {
			first = nil
		}
		h.exec(`UPDATE registered_vaults SET last_tested_at = $2, last_test_problem = $3, failing_since = $4, first_failure_at = $5 WHERE id = $1`, sc.vault.Id, base, tc.problem, since, first)
		h.exec(`UPDATE key_vault_connections SET last_checked_at = $2, last_check_problem = $3, failing_since = $4, first_failure_at = $5 WHERE id = $1`, sc.writer.Id, base, tc.problem, since, first)
		for _, at := range []struct {
			d    time.Duration
			want bool
		}{{0, false}, {tc.after - time.Second, false}, {tc.after, true}, {tc.after + time.Hour, true}} {
			now = base.Add(at.d)
			if got := slices.Contains(dueVaults(), sc.vault.Id); got != at.want {
				t.Errorf("a %s vault checked %s ago is due: %t", tc.what, at.d, got)
			}
			if got := slices.Contains(dueConnections(), sc.writer.Id); got != at.want {
				t.Errorf("a %s connection checked %s ago is due: %t", tc.what, at.d, got)
			}
		}
	}
	// Tests in between don't put off the one that tells: it's due once the first
	// failure is old enough, and, once there's been one, a while after that.
	for _, tc := range []struct {
		tested, at time.Duration
		want       bool
	}{
		{9 * time.Minute, 10*time.Minute - time.Second, false}, {9 * time.Minute, 10 * time.Minute, true},
		{10 * time.Minute, 11 * time.Minute, false}, {10 * time.Minute, 20 * time.Minute, true},
	} {
		h.exec(`UPDATE registered_vaults SET last_tested_at = $2, last_test_problem = 'unreachable', first_failure_at = $3, failing_since = NULL WHERE id = $1`, sc.vault.Id, base.Add(tc.tested), base)
		h.exec(`UPDATE key_vault_connections SET last_checked_at = $2, last_check_problem = 'unreachable', first_failure_at = $3, failing_since = NULL WHERE id = $1`, sc.writer.Id, base.Add(tc.tested), base)
		now = base.Add(tc.at)
		if got := slices.Contains(dueVaults(), sc.vault.Id); got != tc.want {
			t.Errorf("a vault tested %s after its first failure is due %s after it: %t", tc.tested, tc.at, got)
		}
		if got := slices.Contains(dueConnections(), sc.writer.Id); got != tc.want {
			t.Errorf("a connection tested %s after its first failure is due %s after it: %t", tc.tested, tc.at, got)
		}
	}
	// A pass from an api that doesn't clear failing_since is a pass.
	h.exec(`UPDATE registered_vaults SET last_tested_at = $2, last_test_problem = NULL, failing_since = $2 WHERE id = $1`, sc.vault.Id, base)
	now = base.Add(2 * time.Hour)
	if slices.Contains(dueVaults(), sc.vault.Id) {
		t.Error("one that passed is due as if it were failing")
	}
	now = base
	// Another client ID than it was checked with, and never checked.
	h.exec(`UPDATE registered_vaults SET last_tested_at = $2, last_tested_client_id = gen_random_uuid() WHERE id = $1`, sc.vault.Id, base)
	h.exec(`UPDATE registered_vaults SET last_tested_at = NULL, last_tested_client_id = NULL WHERE id = $1`, sc.first.Id)
	// The longest ago first, and never before all.
	if got := dueVaults(); !slices.Equal(got, []uuid.UUID{sc.first.Id, sc.vault.Id}) {
		t.Errorf("due %v, want %v", got, []uuid.UUID{sc.first.Id, sc.vault.Id})
	}
	// Once it's been checked, a job that was queued for it when it was due has
	// nothing to do, unless something else asked for it.
	checks := h.keyVault.Checks()
	for _, id := range []uuid.UUID{sc.first.Id, sc.first.Id, sc.second.Id} {
		if err := h.keyVaults.CheckVault(t.Context(), id, true); err != nil {
			t.Fatal(err)
		}
	}
	if got := h.keyVault.Checks() - checks; got != 1 {
		t.Errorf("%d checks of vaults due, want 1", got)
	}
	tokens := len(h.keyVault.TokenChecks())
	h.exec(`UPDATE key_vault_connections SET last_checked_at = NULL, last_check_problem = NULL, first_failure_at = NULL, failing_since = NULL`)
	for range 2 {
		if err := h.keyVaultConnections.Check(t.Context(), sc.writer.Id, true); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(h.keyVault.TokenChecks()) - tokens; got != 1 {
		t.Errorf("%d checks of a connection due, want 1", got)
	}

	// Many due at once are spread over several looks, the longest ago first.
	h.exec(`INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id, last_tested_at, last_tested_client_id)
		SELECT $1, 'Many ' || n, 'https://many-' || n || '.vault.azure.net/', $2, now() - interval '30 days' + n * interval '1 second', $4
		FROM generate_series(1, $3::integer) n`, sc.orgID, sc.contoso, vaulthealth.MaxPerRun+5, contosoSeed.ClientID)
	h.exec(`INSERT INTO key_vault_connections (organization_id, display_name, tenant_id, client_id, client_secret_key_version, client_secret_ciphertext, last_checked_at)
		SELECT $1, 'Many ' || n, gen_random_uuid(), gen_random_uuid(), 1, '\x00', now() - interval '30 days' + n * interval '1 second'
		FROM generate_series(1, $2::integer) n`, sc.orgID, vaulthealth.MaxPerRun+5)
	for table, got := range map[string][]uuid.UUID{"registered_vaults": dueVaults(), "key_vault_connections": dueConnections()} {
		column, name := "last_tested_at", "name"
		if table == "key_vault_connections" {
			column, name = "last_checked_at", "display_name"
		}
		var want []uuid.UUID
		if err := h.pool.QueryRow(t.Context(), `SELECT array_agg(id ORDER BY `+column+`) FROM `+table+` WHERE `+name+` ~ '^Many (\d{1,2}|1\d\d|200)$'`).Scan(&want); err != nil {
			t.Fatal(err)
		}
		if len(want) != vaulthealth.MaxPerRun || !slices.Equal(got, want) {
			t.Errorf("%s: %d due at once, want the %d longest ago, in order", table, len(got), len(want))
		}
	}
	// One never checked comes before them all.
	h.exec(`UPDATE registered_vaults SET last_tested_at = NULL, last_tested_client_id = NULL WHERE id = $1`, sc.second.Id)
	h.exec(`UPDATE key_vault_connections SET last_checked_at = NULL WHERE id = $1`, sc.writer.Id)
	if v, c := dueVaults(), dueConnections(); v[0] != sc.second.Id || c[0] != sc.writer.Id {
		t.Error("one never checked isn't first")
	}
}

// TestRotationQueuesCheck covers a rotation that finds its vault working, or
// not, when its last check found otherwise: one check of the vault is queued.
func TestRotationQueuesCheck(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h, id, name := sc.h, sc.vault.Id, vaultURI(t, testVault).Name
	b := sc.onVault(sc.vault)
	health := func(want api.VaultHealth) {
		t.Helper()
		switch want {
		case api.VaultHealthHealthy:
			h.exec(`UPDATE registered_vaults SET last_tested_at = now(), last_tested_client_id = $2, last_test_problem = NULL, failing_since = NULL WHERE id = $1`, id, contosoSeed.ClientID)
		case api.VaultHealthUnknown:
			h.exec(`UPDATE registered_vaults SET last_tested_at = now() - interval '13 hours', last_tested_client_id = $2, last_test_problem = NULL, failing_since = NULL WHERE id = $1`, id, contosoSeed.ClientID)
		case api.VaultHealthRetrying:
			h.exec(`UPDATE registered_vaults SET last_tested_at = now(), last_tested_client_id = $2, last_test_problem = 'unreachable', failing_since = NULL WHERE id = $1`, id, contosoSeed.ClientID)
		case api.VaultHealthFailing:
			h.exec(`UPDATE registered_vaults SET last_tested_at = now(), last_tested_client_id = $2, last_test_problem = 'unreachable', failing_since = now() WHERE id = $1`, id, contosoSeed.ClientID)
		case api.VaultHealthNotTested:
			h.exec(`UPDATE registered_vaults SET last_tested_at = NULL, last_tested_client_id = NULL, last_test_problem = NULL, failing_since = NULL WHERE id = $1`, id)
		}
		sc.wantHealth("set", id, want)
	}
	all := []api.VaultHealth{api.VaultHealthHealthy, api.VaultHealthUnknown, api.VaultHealthRetrying, api.VaultHealthFailing, api.VaultHealthNotTested}
	for _, was := range all {
		health(was)
		if err := sc.rotateNow(b.Id); err != nil {
			t.Fatal(err)
		}
		if was == api.VaultHealthHealthy {
			sc.wantQueued("a write to a healthy vault")
		} else {
			sc.wantQueued("a write to a vault that's "+string(was), id)
		}
	}
	for _, p := range []azure.KeyVaultProblem{azure.KeyVaultUnreachable, azure.KeyVaultFirewall, azure.KeyVaultForbidden, azure.KeyVaultConnection, azure.KeyVaultWrongTenant} {
		h.keyVault.FailVault(name, p)
		for _, was := range all {
			health(was)
			if err := sc.rotateNow(b.Id); err == nil {
				t.Fatal("the rotation succeeded")
			}
			if was == api.VaultHealthHealthy || was == api.VaultHealthUnknown {
				sc.wantQueued(fmt.Sprintf("%s on a vault that's %s", p, was), id)
			} else {
				sc.wantQueued(fmt.Sprintf("%s on a vault that's %s", p, was))
			}
		}
	}
	h.keyVault.FailVault(name, "")
	health(api.VaultHealthHealthy)
	// The rotation's own problem says nothing of the vault.
	for _, p := range []azure.KeyVaultProblem{azure.KeyVaultDeletedSecret, azure.KeyVaultTooManyVersions, azure.KeyVaultFailed} {
		h.keyVault.FailWrites(name, p)
		if err := sc.rotateNow(b.Id); err == nil {
			t.Fatal("the rotation succeeded")
		}
		sc.wantQueued(string(p))
	}
	// It may read it, and not write to it.
	h.keyVault.FailWrites(name, azure.KeyVaultForbidden)
	if err := sc.rotateNow(b.Id); err == nil {
		t.Fatal("the rotation succeeded")
	}
	sc.wantQueued("a write that's refused", id)
	h.keyVault.FailWrites(name, "")
	// The second pre-check, after Graph created the client secret.
	h.hooks.afterAddPassword = func(string) { h.keyVault.FailVault(name, azure.KeyVaultFirewall) }
	if err := sc.rotateNow(b.Id); err == nil {
		t.Fatal("the rotation succeeded")
	}
	h.hooks.afterAddPassword = nil
	sc.wantQueued("a vault that's refused midway", id)

	// Several rotations queue one, beside what the scheduler queued, and it
	// recorded nothing itself.
	if _, err := h.jobs.Insert(t.Context(), vaulthealth.CheckVaultArgs{VaultID: id, IfDue: true}, nil); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := sc.rotateNow(b.Id); err == nil {
			t.Fatal("the rotation succeeded")
		}
	}
	sc.wantHealth("as it was", id, api.VaultHealthHealthy)
	sc.wantQueued("several rotations", id)
	h.keyVault.FailVault(name, "")

	// The check finds it, and the next success clears it.
	h.keyVault.FailVault(name, azure.KeyVaultForbidden)
	if err := sc.rotateNow(b.Id); err == nil {
		t.Fatal("the rotation succeeded")
	}
	sc.check(id)
	sc.wantHealth("checked", id, api.VaultHealthFailing)
	h.keyVault.FailVault(name, "")
	if err := sc.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	sc.wantQueued("rotated again", id)

	// An unregistered vault has no health.
	h.exec(`UPDATE rotation_bindings SET registered_vault_id = NULL WHERE id = $1`, b.Id)
	if err := sc.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	sc.wantQueued("an unregistered vault")
}

// TestConnectionLiftsItsVaults covers a connection that gets a token again: its
// vaults that were failing for want of one are checked at once. And a vault that
// comes to get none has its connection checked.
func TestConnectionLiftsItsVaults(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h := sc.h
	third := sc.register("Third", "https://contoso-third.vault.azure.net/")
	const failing = api.VaultHealthFailing
	sc.wantQueued("while nothing's wrong")
	h.keyVault.FailVault(vaultURI(t, "https://contoso-third.vault.azure.net/").Name, azure.KeyVaultForbidden)
	sc.check(third.Id)
	sc.wantQueued("a vault that refuses its connection")

	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemSecretExpired)
	sc.check(sc.first.Id)
	sc.wantQueued("the first vault with no token", sc.writer.Id)
	sc.check(sc.second.Id)
	sc.wantQueued("the second", sc.writer.Id)
	sc.check(sc.second.Id)
	sc.wantQueued("the second again")
	sc.checkWriter()
	sc.wantWriter("expired", failing)
	sc.wantQueued("a connection that's failing")

	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	// Not one that's only being tried again, which is checked soon anyway.
	h.exec(`UPDATE registered_vaults SET last_test_problem = 'connection', failing_since = NULL WHERE id = $1`, sc.second.Id)
	sc.checkWriter()
	sc.wantQueued("a check that passed", sc.first.Id)
	h.exec(`UPDATE registered_vaults SET last_test_problem = 'client_secret_unreadable', failing_since = now() WHERE id = $1`, sc.second.Id)
	sc.checkWriter()
	sc.wantQueued("a check that passed, with an unreadable one", sc.first.Id, sc.second.Id)
	sc.testWriter()
	sc.wantQueued("a test that passed", sc.first.Id, sc.second.Id)
	sc.unlimit()
	wantStatus(t, sc.patchKeyVaultConnection(sc.writer.Id, api.UpdateKeyVaultConnectionRequest{Version: sc.writer.Version, ClientSecret: new("renewed")}), http.StatusOK)
	sc.wantQueued("a new client secret", sc.first.Id, sc.second.Id)
	wantStatus(t, sc.patchKeyVaultConnection(sc.writer.Id, api.UpdateKeyVaultConnectionRequest{Version: sc.writer.Version + 1, DisplayName: new("Renamed")}), http.StatusOK)
	sc.wantQueued("a new name")

	// A vault that refuses the token of a connection that gets one doesn't have
	// the two check each other for ever. The fake says it as if Entra refused the
	// client secret, so that mustn't have been just saved.
	sc.ageSaves(vaulthealth.JustSavedFor)
	h.keyVault.FailVault(vaultURI(t, firstVault).Name, azure.KeyVaultConnection)
	sc.check(sc.first.Id)
	sc.check(sc.first.Id)
	sc.wantHealth("a token refused", sc.first.Id, failing)
	sc.queued()
	sc.checkWriter()
	sc.wantQueued("a connection that works", sc.first.Id, sc.second.Id)
	sc.check(sc.first.Id)
	sc.wantQueued("the token refused again")

	sc.check(sc.second.Id)
	sc.wantHealth("lifted", sc.second.Id, api.VaultHealthHealthy)
	sc.checkWriter()
	sc.wantQueued("once one's lifted", sc.first.Id)
}

// TestOneBlipIsNotFailing covers Entra or a vault that doesn't answer for a
// moment, however many checks meet it: it's failing only if a check finds it 10
// minutes after the first failure, and the ones between don't put that off.
func TestOneBlipIsNotFailing(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h := sc.h
	const retrying, failing = api.VaultHealthRetrying, api.VaultHealthFailing
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemUnreachable)
	// Two of its vaults get no token, so each asks for a check of it, and someone
	// presses Test twice.
	sc.check(sc.first.Id)
	sc.wantQueued("the first vault", sc.writer.Id)
	sc.checkWriter()
	sc.check(sc.second.Id)
	sc.wantQueued("the second vault", sc.writer.Id)
	sc.checkWriter()
	sc.testWriter()
	sc.testWriter()
	sc.test(sc.first.Id)
	sc.wantWriter("seconds later", retrying)
	sc.wantHealth("seconds later", sc.first.Id, retrying)
	for _, id := range []uuid.UUID{sc.first.Id, sc.writer.Id} {
		sc.age(id, vaulthealth.RetryAfterFailure-time.Minute)
	}
	sc.testWriter()
	sc.test(sc.first.Id)
	sc.wantWriter("9 minutes later", retrying)
	sc.wantHealth("9 minutes later", sc.first.Id, retrying)
	for _, id := range []uuid.UUID{sc.first.Id, sc.writer.Id} {
		sc.age(id, time.Minute)
	}
	sc.checkWriter()
	sc.check(sc.first.Id)
	sc.wantWriter("10 minutes after the first", failing)
	sc.wantHealth("10 minutes after the first", sc.first.Id, failing)
	// A pass starts it again.
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.testWriter()
	sc.test(sc.first.Id)
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemUnreachable)
	sc.checkWriter()
	sc.check(sc.first.Id)
	sc.wantWriter("after a pass", retrying)
	sc.wantHealth("after a pass", sc.first.Id, retrying)
}

// TestCheckWaitsForTheVault covers a check that's recorded while another is
// being: it's after it, and, as that's as new, not recorded.
func TestCheckWaitsForTheVault(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h, id := sc.h, sc.vault.Id
	other := dbtest.OtherProcess(t, h.pool)
	tx, err := other.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `UPDATE registered_vaults SET last_tested_at = clock_timestamp() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	h.keyVault.FailVault(vaultURI(t, testVault).Name, azure.KeyVaultForbidden)
	done := make(chan error, 1)
	go func() { done <- h.keyVaults.CheckVault(t.Context(), id, false) }()
	sc.waitForLock(other)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	sc.wantHealth("a pass recorded first", id, api.VaultHealthHealthy)
}

// TestConnectionTestIsForAdmins covers the two checks that Test makes of who's
// asking, whatever the API has checked: of the membership it's given, before it
// asks Entra for anything, and, as it may have changed since, of what it is as
// the result is stored.
func TestConnectionTestIsForAdmins(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h := sc.h
	tested, tokens := sc.keyVaultConnection(sc.writer.Id).LastTest.TestedAt, len(h.keyVault.TokenChecks())
	m := tenancy.Membership{AccountID: sc.dana.accountID, OrgID: sc.orgID, Slug: "contoso", Role: tenancy.RoleMember}
	if _, err := h.keyVaultConnections.Test(t.Context(), m, sc.writer.Id); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("a member: %v", err)
	}
	if len(h.keyVault.TokenChecks()) != tokens {
		t.Error("Entra was asked for a token")
	}
	m.Role = tenancy.RoleAdmin
	if _, err := h.keyVaultConnections.Test(t.Context(), m, sc.writer.Id); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("an Organization admin who no longer is: %v", err)
	}
	if got := sc.keyVaultConnection(sc.writer.Id).LastTest.TestedAt; !got.Equal(tested) {
		t.Error("their test was stored")
	}
}

// TestUnreadableVaultChecksItsConnection covers a vault that comes to get no
// token as its connection's client secret doesn't open: that's checked too.
func TestUnreadableVaultChecksItsConnection(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	sc.h.exec(`UPDATE key_vault_connections SET client_secret_ciphertext = '\x00' WHERE id = $1`, sc.writer.Id)
	sc.check(sc.first.Id)
	sc.wantHealth("unreadable", sc.first.Id, api.VaultHealthFailing)
	sc.wantQueued("unreadable", sc.writer.Id)
	sc.checkWriter()
	sc.wantWriter("unreadable", api.VaultHealthFailing)
}

// TestSelfRotationIsACheck covers a failing connection that a self-rotation gives
// a working client secret: the token it got is a check that passed, which lifts
// its vaults, and asks for no other. One that fails changes nothing.
func TestSelfRotationIsACheck(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
	sc := &healthScene{bindingsOrg: o, writer: k.KeyVaultConnection}
	sc.first, sc.second = sc.register("First", firstVault), sc.register("Second", secondVault)
	r, kv := h.keyVaultSelfRotator()
	if _, err := r.Check(t.Context(), k.rotation, false); err != nil {
		t.Fatal(err)
	}
	h.keyVault.RejectConnection(k.ClientId, azure.ProblemSecretExpired)
	sc.check(sc.first.Id)
	sc.checkWriter()
	was := sc.wantWriter("expired", api.VaultHealthFailing)
	sc.queued()
	h.keyVault.RejectConnection(k.ClientId, "")

	r.Now = func() time.Time { return time.Now().AddDate(0, 0, 70) }
	kv.onToken = func(azure.Credentials) error { return errors.New("no answer") }
	if _, err := r.Check(t.Context(), k.rotation, false); err == nil {
		t.Fatal("the rotation succeeded")
	}
	if c := sc.wantWriter("a rotation that failed", api.VaultHealthFailing); !c.LastTest.TestedAt.Equal(was.LastTest.TestedAt) {
		t.Errorf("a rotation that failed was a check: %+v", c.LastTest)
	}
	sc.wantQueued("a rotation that failed")

	kv.onToken = nil
	if got, err := r.Check(t.Context(), k.rotation, false); err != nil || got != selfrotation.OutcomeRotated {
		t.Fatalf("%s, %v", got, err)
	}
	c := sc.wantWriter("rotated", api.VaultHealthHealthy)
	if !c.LastTest.Ok || !c.LastTest.TestedAt.After(was.LastTest.TestedAt) || c.Version != was.Version {
		t.Errorf("rotated: %+v, version %d", c.LastTest, c.Version)
	}
	sc.wantQueued("rotated", sc.first.Id)
}

// TestVaultHealthIsForAdmins covers who sees health, and whose: only
// Organization admins, of their own Organization's.
func TestVaultHealthIsForAdmins(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h := sc.h
	h.keyVault.FailVault(vaultURI(t, testVault).Name, azure.KeyVaultForbidden)
	sc.check(sc.vault.Id)
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemInvalidSecret)
	sc.checkWriter()
	for _, path := range []string{keyVaultsPath, keyVaultPath(sc.vault.Id), keyVaultConnectionsPath, keyVaultConnectionPath(sc.writer.Id)} {
		for _, b := range []*browser{sc.blake, sc.dana} {
			wantError(t, h.get(b.Client, path), http.StatusForbidden, "organization_admin_required")
		}
		wantStatus(t, h.get(sc.avery.Client, path), http.StatusOK)
	}
	// What its Team sees of it says nothing.
	res := h.get(sc.blake.Client, "/api/v1/orgs/contoso/teams/"+sc.payments.Id.String()+"/key-vaults")
	wantStatus(t, res, http.StatusOK)
	for _, s := range []string{"health", "failing", "lastTest", "forbidden"} {
		if strings.Contains(string(res.Body), s) {
			t.Errorf("a Team sees %s: %s", s, res.Body)
		}
	}
	if !strings.Contains(string(res.Body), "Payments production") {
		t.Errorf("the Team's vaults: %s", res.Body)
	}

	// Another Organization's are checked on their own: the same vault URI, and
	// the same app registration.
	h.createOrg(sc.avery, "Northwind", "northwind")
	north := "/api/v1/orgs/northwind"
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	h.keyVault.FailVault(vaultURI(t, testVault).Name, "")
	res = h.call(sc.avery, http.MethodPost, north+"/key-vault-connections", api.CreateKeyVaultConnectionRequest{
		DisplayName: "Vault writer", TenantId: sc.contoso, ClientId: sc.writer.ClientId, ClientSecret: new("northwind"),
	})
	wantStatus(t, res, http.StatusCreated)
	theirs := decode[api.KeyVaultConnection](t, res)
	res = h.call(sc.avery, http.MethodPost, north+"/key-vaults", api.RegisterKeyVaultRequest{
		Name: "Payments production", VaultUri: testVault, Connection: *keyVaultRef(theirs.Id), Sharing: selectedTeams(),
	})
	wantStatus(t, res, http.StatusCreated)
	if v := decode[api.RegisteredVault](t, res); v.Health != api.VaultHealthHealthy || theirs.Health != api.VaultHealthHealthy {
		t.Errorf("Northwind's: %s and %s", v.Health, theirs.Health)
	}
	sc.wantHealth("Contoso's", sc.vault.Id, api.VaultHealthFailing)
	sc.wantWriter("Contoso's", api.VaultHealthFailing)
	sc.queued()
	// Their connection lifts none of Contoso's vaults.
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemInvalidSecret)
	sc.check(sc.first.Id)
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.queued()
	if err := h.keyVaultConnections.Check(t.Context(), theirs.Id, false); err != nil {
		t.Fatal(err)
	}
	sc.wantQueued("another Organization's connection")
}

// sealKeyVaultSecret is a client secret sealed for a Key Vault connection.
func (h *harness) sealKeyVaultSecret(id uuid.UUID, secret string) []byte {
	h.t.Helper()
	_, sealed, err := kvconn.SealClientSecret(h.keys, id, logging.Secret(secret))
	if err != nil {
		h.t.Fatal(err)
	}
	return sealed
}

// TestVaultHealthMigration covers migrating down and up again with vaults and
// connections in every state, and an api from before health checks at work on
// them: whatever it stores reads as it meant it.
func TestVaultHealthMigration(t *testing.T) {
	parallel(t)
	sc := newHealthScene(t)
	h := sc.h
	h.keyVault.FailVault(vaultURI(t, testVault).Name, azure.KeyVaultForbidden)
	sc.check(sc.vault.Id)
	h.keyVault.FailVault(vaultURI(t, firstVault).Name, azure.KeyVaultUnreachable)
	sc.check(sc.first.Id)
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemInvalidSecret)
	sc.checkWriter()
	h.keyVault.RejectConnection(sc.writer.ClientId, "")

	// What an older api's test of the failing vault stores, if it passes.
	h.exec(`UPDATE registered_vaults SET last_tested_at = clock_timestamp(), last_test_problem = NULL WHERE id = $1`, sc.vault.Id)
	sc.wantHealth("passed by an older api", sc.vault.Id, api.VaultHealthHealthy)
	// A blip after it isn't the second of two, nor failing since the first.
	h.keyVault.FailVault(vaultURI(t, testVault).Name, azure.KeyVaultUnreachable)
	sc.check(sc.vault.Id)
	sc.wantHealth("a blip after that", sc.vault.Id, api.VaultHealthRetrying)
	sc.age(sc.vault.Id, vaulthealth.RetryAfterFailure)
	sc.check(sc.vault.Id)
	sc.wantHealth("and another", sc.vault.Id, api.VaultHealthFailing)
	// A client secret it saves leaves the connection as it was, until its next
	// check.
	h.exec(`UPDATE key_vault_connections SET version = version + 1, client_secret_ciphertext = $2, client_secret_set_at = now() WHERE id = $1`,
		sc.writer.Id, h.sealKeyVaultSecret(sc.writer.Id, "renewed"))
	sc.wantWriter("renewed by an older api", api.VaultHealthFailing)
	sc.checkWriter()
	sc.wantWriter("checked", api.VaultHealthHealthy)

	before := h.columns()
	h.migrateTo(vaultHealthMigration - 1)
	down := h.columns()
	for _, c := range []string{"registered_vaults.failing_since", "registered_vaults.first_failure_at", "key_vault_connections.failing_since", "key_vault_connections.first_failure_at", "key_vault_connections.last_checked_at", "key_vault_connections.last_check_problem"} {
		if !slices.Contains(before, c) || slices.Contains(down, c) {
			t.Errorf("%s: before %t, down %t", c, slices.Contains(before, c), slices.Contains(down, c))
		}
	}
	// What the older schema kept is kept.
	if n := h.count(`SELECT count(*) FROM registered_vaults WHERE id = $1 AND last_test_problem = 'unreachable'`, sc.vault.Id); n != 1 {
		t.Error("migrating down lost the last test")
	}
	h.migrateToLatest()
	if after := h.columns(); !slices.Equal(after, before) {
		t.Errorf("columns\n%v\nwant\n%v", after, before)
	}
	sc.wantHealth("up again", sc.vault.Id, api.VaultHealthRetrying)
	sc.wantWriter("up again", api.VaultHealthNotTested)
	if due, err := h.keyVaultConnections.Due(t.Context()); err != nil || !slices.Contains(due, sc.writer.Id) {
		t.Errorf("due %v, %v", due, err)
	}
}

// vaultHealthMigration is the migration that adds health checks.
const vaultHealthMigration = 49

// columns are every column there is, as table.column, sorted.
func (h *harness) columns() []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT table_name || '.' || column_name FROM information_schema.columns WHERE table_schema = 'public' ORDER BY 1`)
	if err != nil {
		h.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}
