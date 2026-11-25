package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// Health checks with a client secret that an Organization admin has just saved,
// which Entra can refuse, at random, for about 9 minutes after it's created
// (vaulthealth.JustSavedFor).

// savedScene is a healthScene in which a connection has just been given a client
// secret, with the vaults that it reaches.
type savedScene struct {
	*healthScene
	secret logging.Secret
	vaults []uuid.UUID
	// isWriter means the connection is the Key Vault connection, not Contoso's
	// Entra connection.
	isWriter bool
	// refuses decides whether Entra refuses the client secret at the next
	// check.
	refuses func() bool
}

// newSavedScene is the scene with a client secret just saved, after before, which runs as
// the old one is still the connection's.
func newSavedScene(t *testing.T, isWriter bool, before func(sc *savedScene)) *savedScene {
	t.Helper()
	sc := &savedScene{healthScene: newHealthScene(t), isWriter: isWriter, refuses: func() bool { return false }}
	sc.vaults = []uuid.UUID{sc.vault.Id}
	if isWriter {
		sc.vaults = []uuid.UUID{sc.first.Id, sc.second.Id}
	}
	if before != nil {
		before(sc)
	}
	sc.queued()
	sc.save()
	return sc
}

// clientID is the connection's.
func (sc *savedScene) clientID() uuid.UUID {
	if sc.isWriter {
		return sc.writer.ClientId
	}
	return contosoSeed.ClientID
}

// save saves a client secret for the connection, which Entra accepts as it does.
func (sc *savedScene) save() {
	sc.h.t.Helper()
	if sc.isWriter {
		sc.secret = "just-saved"
		sc.h.keyVault.RefuseSecret(sc.secret, false)
		sc.unlimit()
		wantStatus(sc.h.t, sc.patchKeyVaultConnection(sc.writer.Id, api.UpdateKeyVaultConnectionRequest{
			Version: sc.keyVaultConnection(sc.writer.Id).Version, ClientSecret: new(sc.secret.Reveal()),
		}), http.StatusOK)
		return
	}
	// The only one that the fake's Contoso has.
	sc.secret = logging.Secret(contosoSeed.ClientSecret)
	wantStatus(sc.h.t, sc.h.call(sc.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+sc.contoso.String(),
		api.UpdateEntraTenantRequest{ClientSecret: new(contosoSeed.ClientSecret)}), http.StatusOK)
}

// pass lets this much time go by, for all that Lookout knows.
func (sc *savedScene) pass(by time.Duration) {
	sc.h.t.Helper()
	sc.ageSaves(by)
	for _, id := range []uuid.UUID{sc.vault.Id, sc.first.Id, sc.second.Id, sc.writer.Id} {
		sc.age(id, by)
	}
}

// look runs what the worker does each minute: the checks that are due, those
// asked for, as by rotations that find that a vault works, or doesn't, and those
// that checks ask for, until there are none.
func (sc *savedScene) look(asked ...uuid.UUID) {
	sc.h.t.Helper()
	ctx := sc.h.t.Context()
	sc.h.keyVaults.Now, sc.h.keyVaultConnections.Now = time.Now, time.Now
	run := func(id uuid.UUID, ifDue bool) {
		sc.h.keyVault.RefuseSecret(sc.secret, sc.refuses())
		check := sc.h.keyVaults.CheckVault
		if id == sc.writer.Id {
			check = sc.h.keyVaultConnections.Check
		}
		if err := check(ctx, id, ifDue); err != nil {
			sc.h.t.Fatal(err)
		}
	}
	connections, err := sc.h.keyVaultConnections.Due(ctx)
	if err != nil {
		sc.h.t.Fatal(err)
	}
	vaults, err := sc.h.keyVaults.DueVaults(ctx)
	if err != nil {
		sc.h.t.Fatal(err)
	}
	for _, id := range append(connections, vaults...) {
		run(id, true)
	}
	for _, id := range asked {
		run(id, false)
	}
	for round := 0; ; round++ {
		queued := sc.queued()
		if len(queued) == 0 {
			return
		}
		if round == 10 {
			sc.h.t.Fatalf("checks ask for each other for ever: %v", queued)
		}
		for _, id := range queued {
			run(uuid.MustParse(id), false)
		}
	}
}

// health is the vaults', then, if it's the Key Vault connection, the connection's.
func (sc *savedScene) health() []api.VaultHealth {
	sc.h.t.Helper()
	var out []api.VaultHealth
	for _, id := range sc.vaults {
		out = append(out, sc.vaultDetail(id).Vault.Health)
	}
	if sc.isWriter {
		out = append(out, sc.keyVaultConnection(sc.writer.Id).Health)
	}
	return out
}

// listed are the names of what's listed as having failing checks, as the Overview
// and the Organization digest list them.
func (sc *savedScene) listed() []string {
	sc.h.t.Helper()
	now := time.Now()
	rows, err := dbqOf(sc.h).ListConnectionAttention(sc.h.t.Context(), dbq.ListConnectionAttentionParams{OrganizationID: sc.orgID, Now: now, Until: now})
	if err != nil {
		sc.h.t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		if r.Problem == "check_failing" {
			out = append(out, r.Name)
		}
	}
	slices.Sort(out)
	return out
}

func eachSavedConnection(t *testing.T, run func(t *testing.T, isWriter bool)) {
	t.Helper()
	for what, isWriter := range map[string]bool{"a Key Vault connection": true, "an Entra connection": false} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			run(t, isWriter)
		})
	}
}

// fail makes the connection's vaults, and the Key Vault connection, failing for
// the client secret the connection has.
func (sc *savedScene) fail() {
	sc.h.t.Helper()
	sc.h.keyVault.RejectConnection(sc.clientID(), azure.ProblemInvalidSecret)
	for _, id := range sc.vaults {
		sc.check(id)
		sc.wantHealth("before", id, api.VaultHealthFailing)
	}
	if sc.isWriter {
		sc.checkWriter()
		sc.wantWriter("before", api.VaultHealthFailing)
	}
	// Half an hour ago, so that it isn't due for half an hour more.
	for _, id := range append([]uuid.UUID{sc.writer.Id}, sc.vaults...) {
		sc.age(id, 30*time.Minute)
	}
	sc.h.keyVault.RejectConnection(sc.clientID(), "")
}

// TestJustSavedSecretRefused covers Entra refusing, at random, a client secret
// that was just created and saved, for 9 minutes: nothing comes to be failing, or
// goes back and forth, and all of it's healthy minutes after Entra accepts it,
// whether or not it was failing before, and however often it's checked meanwhile.
func TestJustSavedSecretRefused(t *testing.T) {
	t.Parallel()
	// Which checks in a row Entra refuses, over and over.
	for _, pattern := range []string{"1", "10", "01", "0110100", "1110001001"} {
		for _, failing := range []bool{false, true} {
			for _, often := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, failing before %t, checked often %t", pattern, failing, often), func(t *testing.T) {
					t.Parallel()
					eachSavedConnection(t, func(t *testing.T, isWriter bool) {
						sc := newSavedScene(t, isWriter, func(sc *savedScene) {
							if failing {
								sc.fail()
							}
						})
						minute, n := 0, 0
						sc.refuses = func() bool {
							n++
							return minute <= 9 && pattern[(n-1)%len(pattern)] == '1'
						}
						healthyAt, done := 0, []api.VaultHealth{}
						for ; minute <= 30; minute++ {
							if minute == 1 || (often && minute > 0) {
								sc.look(sc.vaults...)
							} else {
								sc.look()
							}
							got := sc.health()
							if slices.Contains(got, api.VaultHealthFailing) {
								t.Errorf("%d minutes after: %v", minute, got)
							}
							if listed := sc.listed(); len(listed) != 0 {
								t.Errorf("%d minutes after, listed: %q", minute, listed)
							}
							if len(slices.Compact(slices.Clone(got))) == 1 && got[0] == api.VaultHealthHealthy {
								if healthyAt == 0 {
									healthyAt = minute
								}
							} else if minute > 9 {
								healthyAt = 0
							}
							done = got
							sc.pass(time.Minute)
						}
						// Entra accepts it 10 minutes after.
						if healthyAt == 0 || healthyAt > 13 {
							t.Errorf("all healthy for good from %d minutes after; in the end, %v", healthyAt, done)
						}
					})
				})
			}
		}
	}
}

// TestJustSavedSecretWrong covers a client secret that Entra took as it was saved
// and refuses ever after: it's never shown as healthy once a check finds that,
// and it's failing, and listed, once, as soon as Entra can't be refusing it for
// being new, whenever the checks began.
func TestJustSavedSecretWrong(t *testing.T) {
	t.Parallel()
	for _, failing := range []bool{false, true} {
		for _, from := range []int{0, 1, 5, 11} {
			t.Run(fmt.Sprintf("from %d minutes after, failing before %t", from, failing), func(t *testing.T) {
				t.Parallel()
				eachSavedConnection(t, func(t *testing.T, isWriter bool) {
					sc := newSavedScene(t, isWriter, func(sc *savedScene) {
						if failing {
							sc.fail()
						}
					})
					sc.refuses = func() bool { return true }
					for minute := 0; minute <= 25; minute++ {
						if minute == from {
							sc.look(sc.vaults...)
						} else {
							sc.look()
						}
						if minute < from {
							sc.pass(time.Minute)
							continue
						}
						want, listed := api.VaultHealthRetrying, []string(nil)
						if minute >= 12 {
							want = api.VaultHealthFailing
							if listed = []string{"Payments production"}; isWriter {
								listed = []string{"Vault writer"}
							}
						}
						for _, h := range sc.health() {
							if h != want {
								t.Errorf("%d minutes after: %v, want all %s", minute, sc.health(), want)
								break
							}
						}
						if got := sc.listed(); !slices.Equal(got, listed) {
							t.Errorf("%d minutes after, listed: %q, want %q", minute, got, listed)
						}
						sc.pass(time.Minute)
					}
				})
			})
		}
	}
}

// TestJustSavedSecretIsTested covers Test vault and Test connection, which say at
// once that Entra refused the client secret, whatever becomes of it, and what
// saving one that it refuses says.
func TestJustSavedSecretIsTested(t *testing.T) {
	parallel(t)
	sc := newSavedScene(t, true, nil)
	sc.h.keyVault.RefuseSecret(sc.secret, true)
	const says = "Entra rejected the client secret. "
	const wait = "A new client secret can take a few minutes to be accepted everywhere"
	c := sc.testWriter()
	if c.Ok || c.Problem == nil || *c.Problem != api.ConnectionProblemInvalidSecret || !strings.Contains(c.Message, says) || !strings.Contains(c.Message, wait) {
		t.Errorf("Test connection: %+v", c)
	}
	sc.wantWriter("tested", api.VaultHealthRetrying)
	v := sc.test(sc.first.Id)
	if v.Ok || v.Problem == nil || *v.Problem != api.RegisteredVaultProblemConnection || !strings.Contains(v.Message, says) || !strings.Contains(v.Message, wait) {
		t.Errorf("Test vault: %+v", v)
	}
	sc.wantHealth("tested", sc.first.Id, api.VaultHealthRetrying)
	// Saving a client secret that Entra refuses saves nothing, so what's saved
	// before is no more just saved than it was.
	before := sc.keyVaultConnection(sc.writer.Id).ClientSecretSetAt
	sc.unlimit()
	res := sc.patchKeyVaultConnection(sc.writer.Id, api.UpdateKeyVaultConnectionRequest{Version: sc.keyVaultConnection(sc.writer.Id).Version, ClientSecret: new(sc.secret.Reveal())})
	wantError(t, res, http.StatusBadRequest, "connection_failed")
	if got := sc.keyVaultConnection(sc.writer.Id).ClientSecretSetAt; !got.Equal(before) {
		t.Errorf("a client secret that wasn't saved was, at %s", got)
	}
	// Outside, the same tests make them failing.
	sc.pass(vaulthealth.JustSavedFor)
	sc.testWriter()
	sc.test(sc.first.Id)
	sc.wantWriter("tested outside", api.VaultHealthFailing)
	sc.wantHealth("tested outside", sc.first.Id, api.VaultHealthFailing)
}

// TestJustSavedIsOnlyTheSecret covers what counts as just saved: the client
// secret, the first or another, or the same again, and not a change of anything
// else, by an Organization admin, a self-rotation or a reseal.
func TestJustSavedIsOnlyTheSecret(t *testing.T) {
	t.Parallel()
	t.Run("a Key Vault connection", func(t *testing.T) {
		parallel(t)
		o := newBindingsOrg(t)
		h := o.h
		// Just added.
		sc := &savedScene{healthScene: &healthScene{bindingsOrg: o, vault: o.paymentsVault(selectedTeams(o.payments.Id)), writer: o.writer(o.contoso)}, isWriter: true}
		sc.first, sc.second = sc.register("First", firstVault), sc.register("Second", secondVault)
		sc.vaults, sc.secret = []uuid.UUID{sc.first.Id, sc.second.Id}, vaultWriterSecret
		h.keyVault.RefuseSecret(vaultWriterSecret, true)
		refused := func(what string, want api.VaultHealth) {
			t.Helper()
			sc.checkWriter()
			sc.wantWriter(what, want)
			sc.check(sc.first.Id)
			sc.wantHealth(what, sc.first.Id, want)
		}
		refused("just added", api.VaultHealthRetrying)
		// A new name, a self-rotation's switch that leaves no previous one, and a
		// reseal.
		sc.pass(vaulthealth.JustSavedFor)
		version := sc.keyVaultConnection(sc.writer.Id).Version
		wantStatus(t, sc.patchKeyVaultConnection(sc.writer.Id, api.UpdateKeyVaultConnectionRequest{Version: version, DisplayName: new("Renamed")}), http.StatusOK)
		refused("renamed", api.VaultHealthFailing)
		row, err := dbqOf(h).GetKeyVaultConnection(t.Context(), dbq.GetKeyVaultConnectionParams{OrganizationID: sc.orgID, ID: sc.writer.Id})
		if err != nil {
			t.Fatal(err)
		}
		sealed := h.sealKeyVaultSecret(sc.writer.Id, "rotated")
		if n, err := dbqOf(h).SwitchKeyVaultConnectionSecret(t.Context(), dbq.SwitchKeyVaultConnectionSecretParams{
			KeyVersion: row.ClientSecretKeyVersion, Ciphertext: sealed, OrganizationID: sc.orgID, ID: sc.writer.Id, SavedAt: row.ClientSecretSetAt,
		}); err != nil || n != 1 {
			t.Fatalf("switched %d, %v", n, err)
		}
		h.keyVault.RefuseSecret("rotated", true)
		refused("rotated", api.VaultHealthFailing)
		if n, err := dbqOf(h).ResealKeyVaultConnectionSecret(t.Context(), dbq.ResealKeyVaultConnectionSecretParams{
			NewVersion: row.ClientSecretKeyVersion, NewCiphertext: h.sealKeyVaultSecret(sc.writer.Id, "rotated"), ID: sc.writer.Id, OldVersion: row.ClientSecretKeyVersion, OldCiphertext: sealed,
		}); err != nil || n != 1 {
			t.Fatalf("resealed %d, %v", n, err)
		}
		refused("resealed", api.VaultHealthFailing)
		// The same one again.
		sc.save()
		h.keyVault.RefuseSecret(sc.secret, true)
		refused("saved", api.VaultHealthRetrying)
		sc.pass(vaulthealth.JustSavedFor)
		refused("a while after", api.VaultHealthFailing)
		sc.save()
		h.keyVault.RefuseSecret(sc.secret, true)
		refused("the same again", api.VaultHealthRetrying)
	})
	t.Run("an Entra connection", func(t *testing.T) {
		parallel(t)
		sc := newSavedScene(t, false, nil)
		path := "/api/v1/orgs/contoso/entra-tenants/" + sc.contoso.String()
		sc.h.keyVault.RefuseSecret(sc.secret, true)
		sc.check(sc.vault.Id)
		sc.wantHealth("saved", sc.vault.Id, api.VaultHealthRetrying)
		sc.pass(vaulthealth.JustSavedFor)
		wantStatus(t, sc.h.call(sc.avery, http.MethodPatch, path, api.UpdateEntraTenantRequest{DisplayName: new("Renamed")}), http.StatusOK)
		sc.check(sc.vault.Id)
		sc.wantHealth("renamed", sc.vault.Id, api.VaultHealthFailing)
		sc.save()
		sc.check(sc.vault.Id)
		sc.wantHealth("the same again", sc.vault.Id, api.VaultHealthRetrying)
	})
}

// TestJustSavedSecretAndOtherProblems covers everything else that a check can
// find of a connection whose client secret was just saved: it's as it always is.
func TestJustSavedSecretAndOtherProblems(t *testing.T) {
	t.Parallel()
	eachSavedConnection(t, func(t *testing.T, isWriter bool) {
		sc := newSavedScene(t, isWriter, nil)
		const retrying, failing = api.VaultHealthRetrying, api.VaultHealthFailing
		want := func(what string, want api.VaultHealth) {
			t.Helper()
			if isWriter {
				sc.checkWriter()
				sc.wantWriter(what, want)
			}
			sc.check(sc.vaults[0])
			sc.wantHealth(what, sc.vaults[0], want)
		}
		for p, health := range map[azure.ConnectionProblem]api.VaultHealth{
			azure.ProblemInvalidSecret: retrying, azure.ProblemSecretExpired: failing, azure.ProblemAppNotFound: failing,
			azure.ProblemTenantNotFound: failing, azure.ProblemConsentMissing: failing,
			azure.ProblemUnreachable: retrying, azure.ProblemFailed: retrying, azure.ProblemSecretPropagating: retrying,
		} {
			sc.h.keyVault.RejectConnection(sc.clientID(), p)
			want(string(p), health)
			sc.h.keyVault.RejectConnection(sc.clientID(), "")
			want("after "+string(p), api.VaultHealthHealthy)
		}
		id, name := sc.vaults[0], vaultURI(t, testVault).Name
		if isWriter {
			name = vaultURI(t, firstVault).Name
		}
		for _, p := range []azure.KeyVaultProblem{azure.KeyVaultForbidden, azure.KeyVaultFirewall, azure.KeyVaultWrongTenant} {
			sc.h.keyVault.FailVault(name, p)
			sc.check(id)
			since := *sc.wantHealth(string(p), id, failing).FailingSince
			// It's still failing while it gets no token: that wasn't looked for.
			// However often, and since when it was.
			sc.h.keyVault.RefuseSecret(sc.secret, true)
			for range 3 {
				sc.check(id)
				if v := sc.wantHealth("refused, after "+string(p), id, failing); !v.FailingSince.Equal(since) {
					t.Errorf("%s: failing since %s, then %s", p, since, v.FailingSince)
				}
			}
			sc.h.keyVault.RefuseSecret(sc.secret, false)
			sc.check(id)
			if v := sc.wantHealth("a token again, after "+string(p), id, failing); !v.FailingSince.Equal(since) || string(*v.LastTest.Problem) != string(p) {
				t.Errorf("%s: failing since %s, then %s, %+v", p, since, v.FailingSince, v.LastTest)
			}
			sc.h.keyVault.FailVault(name, "")
			sc.check(id)
			sc.wantHealth("after "+string(p), id, api.VaultHealthHealthy)
		}
	})
}

// TestJustSavedSecretIsDue covers when what got no token is due a check again, to
// the second: at once if its connection's client secret has been saved since,
// after 10 minutes as ever, and as soon as Entra can't be refusing it for being
// new.
func TestJustSavedSecretIsDue(t *testing.T) {
	t.Parallel()
	eachSavedConnection(t, func(t *testing.T, isWriter bool) {
		sc := newSavedScene(t, isWriter, nil)
		h := sc.h
		saved := nowMicro()
		now := saved
		h.keyVaults.Now = func() time.Time { return now }
		h.keyVaultConnections.Now = h.keyVaults.Now
		h.exec(`UPDATE key_vault_connections SET client_secret_set_at = $1`, saved)
		h.exec(`UPDATE entra_tenants SET client_secret_set_at = $1`, saved)
		const window = vaulthealth.JustSavedFor
		for _, tc := range []struct {
			what    string
			problem string
			// tested and at are after it was saved.
			tested  time.Duration
			failing bool
			at      time.Duration
			want    bool
		}{
			{"refused early", "refused", time.Minute, false, 11*time.Minute - time.Second, false},
			{"refused early", "refused", time.Minute, false, 11 * time.Minute, true},
			{"refused late", "refused", 5 * time.Minute, false, window - time.Second, false},
			{"refused late", "refused", 5 * time.Minute, false, window, true},
			{"refused last", "refused", window - time.Second, false, window, true},
			{"refused again after", "refused", window, false, window + time.Minute, false},
			{"failing since", "refused", window, true, window + time.Hour - time.Second, false},
			{"failing since", "refused", window, true, window + time.Hour, true},
			{"failing, and refused", "refused", time.Minute, true, window - time.Second, false},
			{"failing, and refused", "refused", time.Minute, true, window, true},
			{"its own", "forbidden", time.Minute, true, window, false},
			{"healthy", "", time.Minute, false, window, false},
		} {
			problem, connection := &tc.problem, &tc.problem
			switch tc.problem {
			case "refused":
				problem, connection = new("connection"), new("invalid_secret")
			case "forbidden":
				connection = new("app_not_found")
			case "":
				problem, connection = nil, nil
			}
			var since *time.Time
			if tc.failing {
				since = new(saved.Add(tc.tested))
			}
			h.exec(`UPDATE registered_vaults SET last_tested_at = $1, last_test_problem = $2, first_failure_at = NULL, failing_since = $3`, saved.Add(tc.tested), problem, since)
			h.exec(`UPDATE key_vault_connections SET last_checked_at = $1, last_check_problem = $2, first_failure_at = NULL, failing_since = $3`, saved.Add(tc.tested), connection, since)
			now = saved.Add(tc.at)
			due, err := h.keyVaults.DueVaults(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(due, sc.vaults[0]); got != tc.want {
				t.Errorf("%s: a vault checked %s after is due %s after: %t", tc.what, tc.tested, tc.at, got)
			}
			if due, err = h.keyVaultConnections.Due(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(due, sc.writer.Id); got != tc.want {
				t.Errorf("%s: a connection checked %s after is due %s after: %t", tc.what, tc.tested, tc.at, got)
			}
		}
		// One that got no token with the client secret before is due at once, and
		// others aren't.
		now = saved
		for problem, want := range map[string]bool{"connection": true, "client_secret_unreadable": true, "forbidden": false, "unreachable": false} {
			h.exec(`UPDATE registered_vaults SET last_tested_at = $1, last_test_problem = $2, first_failure_at = $1, failing_since = $1`, saved.Add(-time.Second), problem)
			due, err := h.keyVaults.DueVaults(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got := slices.Contains(due, sc.vaults[0]); got != want {
				t.Errorf("%s before: due as it's saved: %t", problem, got)
			}
		}
		h.exec(`UPDATE registered_vaults SET last_tested_at = $1, last_test_problem = 'connection'`, saved)
		if due, err := h.keyVaults.DueVaults(t.Context()); err != nil || len(due) != 0 {
			t.Errorf("checked as it's saved: due %v, %v", due, err)
		}
	})
}

// TestJustSavedSecretSavedMeanwhile covers a vault's check with a client secret
// that another is saved over while it's made: it's made again, with the new one.
// A test, which is recorded whatever it overlaps, says nothing of the new one.
func TestJustSavedSecretSavedMeanwhile(t *testing.T) {
	t.Parallel()
	eachSavedConnection(t, func(t *testing.T, isWriter bool) {
		sc := newSavedScene(t, isWriter, nil)
		sc.pass(vaulthealth.JustSavedFor)
		id := sc.vaults[0]
		save := func() {
			sc.h.hooks.beforeCheck = nil
			sc.h.keyVault.RejectConnection(sc.clientID(), "")
			sc.save()
			sc.h.keyVault.RejectConnection(sc.clientID(), azure.ProblemInvalidSecret)
		}
		meanwhile := func() {
			sc.h.keyVault.RejectConnection(sc.clientID(), azure.ProblemInvalidSecret)
			sc.h.hooks.beforeCheck = func(context.Context) { save() }
		}
		meanwhile()
		checks := sc.h.keyVault.Checks()
		sc.check(id)
		sc.wantHealth("refused both times", id, api.VaultHealthRetrying)
		if got := sc.h.keyVault.Checks() - checks; got != 2 {
			t.Errorf("%d checks, want 2", got)
		}
		sc.pass(vaulthealth.JustSavedFor)
		sc.h.keyVault.RejectConnection(sc.clientID(), "")
		sc.check(id)
		sc.wantHealth("accepted", id, api.VaultHealthHealthy)
		meanwhile()
		sc.test(id)
		sc.wantHealth("a test", id, api.VaultHealthRetrying)
	})
}

// TestJustSavedSecretChecksItsConnection covers a Key Vault connection that a
// check finds working while its vaults get no token with the client secret that
// was just saved: it's checked as each first finds that, and as it comes to be
// failing, and not in between, or for ever.
func TestJustSavedSecretChecksItsConnection(t *testing.T) {
	parallel(t)
	sc := newSavedScene(t, true, func(sc *savedScene) { sc.fail() })
	id, writer := sc.first.Id, sc.writer.Id
	// refused checks the vault, which gets no token, but not the connection.
	refused := func() {
		sc.h.keyVault.RefuseSecret(sc.secret, true)
		sc.check(id)
		sc.h.keyVault.RefuseSecret(sc.secret, false)
	}
	sc.wantQueued("saved", sc.first.Id, sc.second.Id)
	refused()
	sc.wantQueued("refused, with the new one", writer)
	sc.checkWriter()
	sc.wantWriter("accepted", api.VaultHealthHealthy)
	// One that's only being tried again isn't lifted.
	sc.wantQueued("accepted", sc.second.Id)
	refused()
	sc.wantHealth("refused again", id, api.VaultHealthRetrying)
	sc.wantQueued("refused again")
	sc.pass(vaulthealth.JustSavedFor)
	refused()
	sc.wantHealth("outside", id, api.VaultHealthFailing)
	sc.wantQueued("outside", writer)
	sc.checkWriter()
	sc.wantQueued("a connection that works", sc.first.Id, sc.second.Id)
	refused()
	sc.wantQueued("still failing")
}
