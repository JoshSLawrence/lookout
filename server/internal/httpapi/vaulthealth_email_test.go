package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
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
	"github.com/JoshSLawrence/lookout-v3/server/internal/keyvaults"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rotationpolicy"
	"github.com/JoshSLawrence/lookout-v3/server/internal/vaulthealth"
)

// Emails to Organization admins about health: when a vault or connection becomes
// failing, and when it works again. Package vaulthealth's tests cover the rule.

// emailScene is a healthScene that keeps count of those emails.
type emailScene struct {
	*healthScene
	seen map[uuid.UUID]bool
}

func newEmailScene(t *testing.T) *emailScene {
	t.Helper()
	return &emailScene{healthScene: newHealthScene(t), seen: map[uuid.UUID]bool{}}
}

// checkEmail is one of the emails: its Data is either kind's.
type checkEmail struct {
	kind notify.Kind
	notify.CheckFailingData
	recoveredAt time.Time
	how, resume string
	raw         string
}

func (e checkEmail) String() string {
	if e.kind == notify.KindCheckFailing {
		return "failing: " + e.Name
	}
	return "works again: " + e.Name
}

// emails are those recorded since the last time, each to every Organization
// admin, with a job that delivers it.
func (sc *emailScene) emails() []checkEmail {
	sc.h.t.Helper()
	rows, err := sc.h.pool.Query(sc.h.t.Context(), `SELECT e.id, e.kind, e.data, e.to_organization_admins AND e.organization_id = $1
			AND e.addresses = '{}' AND e.to_team_members_of IS NULL AND e.to_team_owners_of IS NULL AND e.app_registration_id IS NULL,
			(SELECT count(*) FROM river_job j WHERE j.kind = 'deliver_notification' AND j.args->>'eventId' = e.id::text)
		FROM notification_events e WHERE e.kind IN ('check_failing', 'check_recovered') ORDER BY e.created_at, e.data->>'name'`, sc.orgID)
	if err != nil {
		sc.h.t.Fatal(err)
	}
	defer rows.Close()
	var out []checkEmail
	for rows.Next() {
		var id uuid.UUID
		var kind string
		var raw []byte
		var toAdmins bool
		var jobs int
		if err := rows.Scan(&id, &kind, &raw, &toAdmins, &jobs); err != nil {
			sc.h.t.Fatal(err)
		}
		if sc.seen[id] {
			continue
		}
		sc.seen[id] = true
		if !toAdmins || jobs != 1 {
			sc.h.t.Errorf("%s: to Organization admins alone: %t; %d jobs deliver it", raw, toAdmins, jobs)
		}
		e := checkEmail{kind: notify.Kind(kind), raw: string(raw)}
		if e.kind == notify.KindCheckFailing {
			err = json.Unmarshal(raw, &e.CheckFailingData)
		} else {
			var d notify.CheckRecoveredData
			err = json.Unmarshal(raw, &d)
			e.CheckData, e.FailingSince, e.recoveredAt, e.how, e.resume = d.CheckData, d.FailingSince, d.RecoveredAt, d.How, d.Resume
		}
		if err != nil {
			sc.h.t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		sc.h.t.Fatal(err)
	}
	return out
}

func (sc *emailScene) wantEmails(what string, want ...string) []checkEmail {
	sc.h.t.Helper()
	got := sc.emails()
	var says []string
	for _, e := range got {
		says = append(says, e.String())
	}
	if !slices.Equal(says, want) {
		sc.h.t.Errorf("%s: emails %q, want %q", what, says, want)
	}
	return got
}

// pass lets time pass: whatever is stored becomes this much older.
func (sc *emailScene) pass(by time.Duration) {
	sc.h.t.Helper()
	sc.ageSaves(by)
	sc.h.exec(`UPDATE registered_vaults SET last_tested_at = last_tested_at - $1::interval, first_failure_at = first_failure_at - $1::interval,
		failing_since = failing_since - $1::interval, failing_notified_at = failing_notified_at - $1::interval,
		notified_failing_since = notified_failing_since - $1::interval, recovered_notified_at = recovered_notified_at - $1::interval,
		connection_check_asked_at = connection_check_asked_at - $1::interval`, by)
	sc.h.exec(`UPDATE key_vault_connections SET last_checked_at = last_checked_at - $1::interval, first_failure_at = first_failure_at - $1::interval,
		failing_since = failing_since - $1::interval, failing_notified_at = failing_notified_at - $1::interval,
		notified_failing_since = notified_failing_since - $1::interval, recovered_notified_at = recovered_notified_at - $1::interval,
		client_secret_unreadable_at = client_secret_unreadable_at - $1::interval, working_since = working_since - $1::interval`, by)
	sc.h.exec(`UPDATE entra_tenants SET last_sync_succeeded_at = last_sync_succeeded_at - $1::interval, last_sync_error_at = last_sync_error_at - $1::interval,
		sync_working_since = sync_working_since - $1::interval, sync_failing_from = sync_failing_from - $1::interval`, by)
}

// work runs the checks that are due, and those queued, until there are none, as
// the worker does, the connections' first or last of each round.
func (sc *emailScene) work(connectionsFirst bool) {
	sc.h.t.Helper()
	ctx := sc.h.t.Context()
	sc.h.keyVaults.Now, sc.h.keyVaultConnections.Now = time.Now, time.Now
	connections, err := sc.h.keyVaultConnections.Due(ctx)
	if err != nil {
		sc.h.t.Fatal(err)
	}
	vaults, err := sc.h.keyVaults.DueVaults(ctx)
	if err != nil {
		sc.h.t.Fatal(err)
	}
	round := append(connections, vaults...)
	for n := 0; n == 0 || len(round) > 0; n++ {
		if n == 10 {
			sc.h.t.Fatalf("checks ask for each other for ever: %v", round)
		}
		slices.SortFunc(round, func(a, b uuid.UUID) int {
			first := func(id uuid.UUID) int {
				if (id == sc.writer.Id) == connectionsFirst {
					return 0
				}
				return 1
			}
			return first(a) - first(b)
		})
		for _, id := range round {
			if id == sc.writer.Id {
				sc.checkWriter()
			} else {
				sc.check(id)
			}
		}
		round = nil
		for _, id := range sc.queued() {
			round = append(round, uuid.MustParse(id))
		}
	}
}

func (sc *emailScene) failURI(uri string, p azure.KeyVaultProblem) {
	sc.h.t.Helper()
	sc.h.keyVault.FailVault(vaultURI(sc.h.t, uri).Name, p)
}

// saveWriter saves a client secret that Entra accepts for the Key Vault
// connection.
func (sc *emailScene) saveWriter(secret string) {
	sc.h.t.Helper()
	sc.unlimit()
	wantStatus(sc.h.t, sc.patchKeyVaultConnection(sc.writer.Id, api.UpdateKeyVaultConnectionRequest{
		Version: sc.keyVaultConnection(sc.writer.Id).Version, ClientSecret: new(secret),
	}), http.StatusOK)
}

// TestHealthEmails covers a vault's and a connection's: one when it becomes
// failing, by a check or a test, and one when it works again, whatever happens
// meanwhile; what they say; and who gets them.
func TestHealthEmails(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	// Another Organization's admin, who's only a member of this one, gets none.
	h.exec(`WITH o AS (INSERT INTO organizations (slug, name, created_by) VALUES ('litware', 'Litware', $1) RETURNING id)
		INSERT INTO organization_members (organization_id, account_id, role) SELECT id, $1, 'admin' FROM o`, sc.blake.accountID)
	binding := sc.onVault(sc.vault)
	dueAt := time.Now().Add(100 * 24 * time.Hour).UTC().Truncate(time.Second)
	h.exec(`UPDATE binding_client_secrets SET end_at = $2 WHERE binding_id = $1 AND role = 'current'`, binding.Id, dueAt.AddDate(0, 0, rotationpolicy.Builtin().RotationThreshold.Days))

	sc.wantEmails("while nothing's wrong")
	sc.failURI(testVault, azure.KeyVaultUnreachable)
	sc.check(sc.vault.Id)
	sc.wantEmails("a first failure that may pass")
	sc.pass(vaulthealth.RetryAfterFailure)
	sc.test(sc.vault.Id)
	got := sc.wantEmails("the second", "failing: Payments production")
	failing := *sc.vaultDetail(sc.vault.Id).Vault.FailingSince
	page := h.base + "/o/contoso/key-vaults/" + sc.vault.Id.String()
	want := notify.CheckFailingData{
		CheckData: notify.CheckData{
			OrganizationName: "Contoso", Kind: "Registered vault", Label: "Vault", Name: "Payments production", Object: "the Registered vault Payments production",
			Noun: "the vault", VaultURI: testVault, Connection: "the Entra connection of " + sc.tenantName(sc.contoso),
			Summary: "Lookout can’t reach the vault: check DNS and the private endpoint, or the vault was deleted.", Verdict: "Fix it: rotations into it fail",
			Open: "Open the vault’s page", URL: page,
		},
		Stops:        "Rotations into the vault fail until this is fixed.",
		Advice:       "Check DNS and private endpoint line-of-sight from Lookout to the vault, and whether the vault still exists: a deleted vault’s name no longer resolves.",
		FailingSince: failing.UTC(), Bindings: 1, Writes: "1 Rotation binding writes to it.", NextRotationAt: &dueAt,
	}
	got[0].FailingSince, got[0].NextRotationAt = got[0].FailingSince.UTC(), new(got[0].NextRotationAt.UTC())
	if g, w := asJSON(t, got[0].CheckFailingData), asJSON(t, want); g != w {
		t.Errorf("the email says\n%s\nwant\n%s", g, w)
	}
	// However long it lasts, and whatever it's found to be.
	for _, p := range []azure.KeyVaultProblem{azure.KeyVaultUnreachable, azure.KeyVaultForbidden, azure.KeyVaultUnreachable} {
		sc.failURI(testVault, p)
		sc.pass(vaulthealth.RecheckFailingEvery)
		sc.check(sc.vault.Id)
		sc.wantEmails("while it's failing for " + string(p))
	}
	sc.failURI(testVault, "")
	sc.check(sc.vault.Id)
	got = sc.wantEmails("once it passes", "works again: Payments production")
	v := sc.vaultDetail(sc.vault.Id).Vault
	if e := got[0]; e.Summary != "Lookout couldn’t reach the vault." || e.Verdict != "Rotations resume" || e.how != "" || !strings.Contains(e.resume, "writes a new value") ||
		!e.FailingSince.Equal(failing.Add(-3*vaulthealth.RecheckFailingEvery)) || !e.recoveredAt.Equal(v.LastTest.TestedAt) || e.URL != page {
		t.Errorf("works again: %+v", e)
	}
	sc.pass(vaulthealth.CheckEvery)
	sc.check(sc.vault.Id)
	sc.wantEmails("a pass with nothing to end")

	// A connection's, at once, for what a person has to fix.
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemSecretExpired)
	sc.testWriter()
	got = sc.wantEmails("a connection with an expired client secret", "failing: Vault writer")
	c := sc.keyVaultConnection(sc.writer.Id)
	if e := got[0]; e.Kind != "Key Vault connection" || e.ClientID != sc.writer.ClientId.String() || e.Vaults != "First, Second" || e.Bindings != 0 || e.Writes != "" ||
		e.Summary != "The connection’s client secret has expired, so Lookout gets no Key Vault token with it." || e.Verdict != "Fix it: its 2 vaults are out of reach" ||
		e.Stops != "The connection’s 2 Registered vaults are out of reach, so a rotation into them would fail until this is fixed." ||
		e.Advice != vaulthealth.CauseOfConnection("secret_expired").Advice("") || !e.FailingSince.Equal(*c.FailingSince) || e.LastRecoveredAt != nil ||
		e.URL != h.base+"/o/contoso/key-vaults/connections#"+sc.writer.Id.String() {
		t.Errorf("the connection: %s", e.raw)
	}
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.checkWriter()
	got = sc.wantEmails("a connection that works again", "works again: Vault writer")
	if e := got[0]; e.Summary != "The connection’s client secret had expired." || e.how != "" || e.resume != "" || e.Verdict != "Checks pass again" {
		t.Errorf("works again: %s", e.raw)
	}

	// Organization admins, and nobody else; each once.
	h.deliverAll()
	for _, prefix := range []string{"Failing: the Registered vault Payments production", "Working again: the Registered vault Payments production",
		"Failing: the Key Vault connection Vault writer", "Working again: the Key Vault connection Vault writer"} {
		if to := h.sentTo(prefix); len(to) != 1 || to["avery@contoso.example"] == "" {
			t.Errorf("%s: to %v", prefix, slices.Sorted(maps.Keys(to)))
		} else if !strings.Contains(to["avery@contoso.example"], "because you’re an Organization admin of Contoso") {
			t.Errorf("%s: %s", prefix, to["avery@contoso.example"])
		}
	}
	// The Deliveries page says what it was about.
	res := h.get(sc.avery.Client, "/api/v1/orgs/contoso/notification-deliveries")
	wantStatus(t, res, http.StatusOK)
	kinds := map[api.NotificationDeliveryEventKind]int{}
	for _, d := range decode[api.NotificationDeliveryList](t, res).Deliveries {
		kinds[d.EventKind]++
	}
	if kinds[api.NotificationDeliveryEventKindCheckFailing] != 2 || kinds[api.NotificationDeliveryEventKindCheckRecovered] != 2 {
		t.Errorf("deliveries: %v", kinds)
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestHealthEmailsNever covers what sends no email: what has passed by the next
// check, a client secret Entra doesn't accept everywhere yet, one that was just
// saved, and a vault or connection that's removed.
func TestHealthEmailsNever(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	sc.failURI(testVault, azure.KeyVaultUnreachable)
	sc.check(sc.vault.Id)
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemUnreachable)
	sc.checkWriter()
	sc.pass(vaulthealth.RetryAfterFailure)
	sc.failURI(testVault, "")
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.work(true)
	sc.wantEmails("a blip")

	// Never, however long: it's for an hour, and then it's invalid_secret.
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemSecretPropagating)
	for range 6 {
		sc.checkWriter()
		sc.pass(vaulthealth.RetryAfterFailure)
	}
	sc.wantEmails("propagating")
	// One that was failing for it isn't over, nor anew, as it propagates, nor for
	// whatever it was before.
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
	sc.checkWriter()
	was := sc.wantEmails("failing", "failing: Vault writer")[0]
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemSecretPropagating)
	sc.checkWriter()
	sc.wantWriter("propagating", api.VaultHealthRetrying)
	sc.wantEmails("failing, then propagating")
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
	sc.checkWriter()
	sc.wantEmails("failing again")
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemSecretPropagating)
	sc.checkWriter()
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.checkWriter()
	// Since it was emailed, though that isn't stored with the last check any more.
	if e := sc.wantEmails("works again", "works again: Vault writer")[0]; !e.FailingSince.Equal(was.FailingSince) || e.Summary != "Lookout got no Key Vault token with the connection." {
		t.Errorf("works again: %s, want since %s", e.raw, was.FailingSince)
	}

	// Removing a failing vault ends it with no word.
	sc.failURI(secondVault, azure.KeyVaultForbidden)
	sc.check(sc.second.Id)
	sc.wantEmails("another", "failing: Second")
	wantStatus(t, h.call(sc.avery, http.MethodDelete, keyVaultPath(sc.second.Id)+"?confirm=Second", nil), http.StatusNoContent)
	sc.check(sc.second.Id)
	sc.wantEmails("removed")
	// So does a connection.
	other := h.addKeyVaultConnection(sc.avery, "Other", sc.contoso, uuid.New(), "other")
	h.keyVault.RejectConnection(other.ClientId, azure.ProblemAppNotFound)
	if err := h.keyVaultConnections.Check(t.Context(), other.Id, false); err != nil {
		t.Fatal(err)
	}
	sc.wantEmails("another connection", "failing: Other")
	wantStatus(t, sc.removeKeyVaultConnection(other), http.StatusNoContent)
	sc.wantEmails("the connection removed")
}

// TestHealthEmailsJustSaved covers a client secret that was just saved, which
// Entra refuses at random: no email by it, for either kind of connection; and
// one for its vaults' one cause once it's wrong, whichever is checked first, and
// though a lucky check found the connection healthy meanwhile.
func TestHealthEmailsJustSaved(t *testing.T) {
	t.Parallel()
	for _, connectionsFirst := range []bool{true, false} {
		for _, lucky := range []bool{true, false} {
			t.Run(fmt.Sprintf("connections first %t, lucky %t", connectionsFirst, lucky), func(t *testing.T) {
				parallel(t)
				sc := newEmailScene(t)
				sc.saveWriter("just-saved")
				refuse := func(on bool) {
					p := azure.ConnectionProblem("")
					if on {
						p = azure.ProblemInvalidSecret
					}
					sc.h.keyVault.RejectConnection(sc.writer.ClientId, p)
				}
				sc.pass(time.Minute)
				refuse(true)
				sc.check(sc.first.Id)
				sc.check(sc.second.Id)
				if lucky {
					refuse(false)
				}
				sc.checkWriter()
				sc.queued()
				refuse(true)
				sc.wantEmails("a minute in")
				sc.pass(vaulthealth.JustSavedFor - time.Minute - time.Second)
				sc.work(connectionsFirst)
				sc.wantEmails("just before it's over")
				sc.pass(2 * time.Second)
				sc.work(connectionsFirst)
				got := sc.wantEmails("once it's over", "failing: Vault writer")
				if got[0].Vaults != "First, Second" {
					t.Errorf("vaults %q", got[0].Vaults)
				}
				sc.pass(vaulthealth.RecheckFailingEvery)
				sc.work(connectionsFirst)
				sc.wantEmails("an hour later")
			})
		}
	}

	t.Run("one that fixes it", func(t *testing.T) {
		parallel(t)
		sc := newEmailScene(t)
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemInvalidSecret)
		sc.work(true)
		sc.check(sc.first.Id)
		sc.work(true)
		sc.wantEmails("invalid", "failing: Vault writer")
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
		sc.saveWriter("right")
		if e := sc.wantEmails("saved", "works again: Vault writer")[0]; e.how != "An Organization admin saved a new client secret." {
			t.Errorf("%s", e.raw)
		}
		// Entra refuses it for a while; nothing's failing for that.
		for range 5 {
			sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemInvalidSecret)
			sc.check(sc.first.Id)
			sc.checkWriter()
			sc.work(true)
			sc.pass(2 * time.Minute)
		}
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
		sc.pass(2 * time.Minute)
		sc.work(false)
		sc.wantEmails("12 minutes later")
		sc.wantHealth("12 minutes later", sc.first.Id, api.VaultHealthHealthy)
	})

	t.Run("an Entra connection's", func(t *testing.T) {
		parallel(t)
		sc := newEmailScene(t)
		wantStatus(t, sc.h.call(sc.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+sc.contoso.String(),
			api.UpdateEntraTenantRequest{ClientSecret: new(contosoSeed.ClientSecret)}), http.StatusOK)
		sc.h.keyVault.RejectConnection(contosoSeed.ClientID, azure.ProblemInvalidSecret)
		for range 5 {
			sc.check(sc.vault.Id)
			sc.pass(2 * time.Minute)
		}
		sc.wantEmails("for 10 minutes")
	})
}

// TestHealthEmailOncePerCause covers a connection that gets no token, for a
// cause that's definite or that may pass, checked before its vaults or after
// them: one email, the connection's, that names them; and one when it works
// again, however it's found to.
func TestHealthEmailOncePerCause(t *testing.T) {
	t.Parallel()
	for _, p := range []azure.ConnectionProblem{
		azure.ProblemInvalidSecret, azure.ProblemSecretExpired, azure.ProblemTenantNotFound, azure.ProblemAppNotFound, azure.ProblemConsentMissing,
		azure.ProblemUnreachable, azure.ProblemFailed,
	} {
		for _, first := range []string{"the connection", "its vaults", "one vault, alone"} {
			t.Run(string(p)+", "+first+" first", func(t *testing.T) {
				parallel(t)
				sc := newEmailScene(t)
				sc.h.keyVault.RejectConnection(sc.writer.ClientId, p)
				switch first {
				case "the connection":
					sc.checkWriter()
					sc.check(sc.first.Id)
					sc.check(sc.second.Id)
				case "its vaults":
					sc.check(sc.first.Id)
					sc.check(sc.second.Id)
				default:
					// Often, before its connection's check runs.
					for range 3 {
						sc.test(sc.first.Id)
					}
				}
				var got []string
				look := func() {
					t.Helper()
					sc.work(first == "the connection")
					for _, e := range sc.emails() {
						got = append(got, e.String())
						if e.Vaults != "First, Second" {
							t.Errorf("vaults %q", e.Vaults)
						}
					}
				}
				look()
				for range 10 {
					sc.pass(2 * time.Minute)
					look()
				}
				sc.pass(vaulthealth.RecheckFailingEvery)
				look()
				sc.check(sc.second.Id)
				look()
				if !slices.Equal(got, []string{"failing: Vault writer"}) {
					t.Errorf("emails %q", got)
				}

				sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
				if first == "the connection" {
					sc.checkWriter()
					sc.work(true)
				} else {
					// A vault is found to work before its connection is.
					sc.check(sc.first.Id)
					sc.wantEmails("a vault that works again")
					sc.pass(vaulthealth.RecheckFailingEvery)
					sc.work(false)
				}
				sc.wantEmails("once it works", "works again: Vault writer")
				sc.wantHealth("lifted", sc.first.Id, api.VaultHealthHealthy)
				sc.wantHealth("lifted", sc.second.Id, api.VaultHealthHealthy)
			})
		}
	}
}

// TestHealthEmailOfAVaultsOwnCause covers a vault that's failing for more than
// its connection's: it's emailed for its own, once its connection isn't to blame,
// and not again for its connection's.
func TestHealthEmailOfAVaultsOwnCause(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
	sc.check(sc.first.Id)
	sc.check(sc.second.Id)
	sc.work(false)
	sc.wantEmails("the connection", "failing: Vault writer")
	was := *sc.vaultDetail(sc.first.Id).Vault.FailingSince
	sc.pass(time.Hour)

	// Once it works, one of its vaults is found to have lost its role: since now,
	// as what was found before said nothing of the vault.
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.failURI(firstVault, azure.KeyVaultForbidden)
	sc.checkWriter()
	sc.work(true)
	got := sc.wantEmails("a vault's own", "works again: Vault writer", "failing: First")
	v := sc.vaultDetail(sc.first.Id).Vault
	if e := got[1]; e.Summary != "Lookout’s connection lacks permissions on this vault." || !e.FailingSince.Equal(*v.FailingSince) || !v.FailingSince.After(was) ||
		e.Connection != "the Key Vault connection Vault writer" || e.Advice != "Grant the Key Vault connection Vault writer (client ID "+sc.writer.ClientId.String()+") Key Vault Secrets Officer on this vault (scoped to the vault only), or, if the vault uses access policies, an access policy with the Get, List and Set secret permissions." ||
		e.Verdict != "Fix it: rotations into it would fail" || e.Stops != "No Rotation binding is on the vault now; a rotation into it would fail until this is fixed." {
		t.Errorf("its own: %s, want since %s", e.raw, v.FailingSince)
	}
	emailed := got[1].FailingSince

	// It's been emailed, so its connection's adds nothing to it, and it works
	// again when it does.
	sc.pass(vaulthealth.QuietAfterRecovery)
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
	sc.check(sc.first.Id)
	sc.work(false)
	sc.wantEmails("the connection again", "failing: Vault writer")
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.checkWriter()
	sc.work(true)
	sc.wantEmails("only the connection", "works again: Vault writer")
	// A blip as it's lifted says nothing of its own cause, nor that it's over.
	sc.failURI(firstVault, azure.KeyVaultUnreachable)
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
	sc.check(sc.first.Id)
	sc.work(false)
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.checkWriter()
	sc.work(true)
	sc.wantHealth("a blip", sc.first.Id, api.VaultHealthRetrying)
	sc.wantEmails("a blip of one that was emailed")
	sc.failURI(firstVault, "")
	sc.check(sc.first.Id)
	if e := sc.wantEmails("and then the vault", "works again: First")[0]; !e.FailingSince.Equal(emailed.Add(-vaulthealth.QuietAfterRecovery)) {
		t.Errorf("works again: %s, want since %s", e.raw, emailed)
	}

	// A vault that refuses the token its connection gets.
	sc.pass(2 * vaulthealth.QuietAfterRecovery)
	sc.work(true)
	refuse := func(uri string, on bool) { h.keyVault.RefuseTokens(vaultURI(t, uri).Name, on) }
	refuse(secondVault, true)
	sc.check(sc.second.Id)
	sc.work(false)
	sc.wantEmails("a refusal, which may pass")
	sc.pass(vaulthealth.RetryAfterFailure)
	sc.check(sc.second.Id)
	sc.wantEmails("before its connection is checked")
	sc.work(false)
	got = sc.wantEmails("once its connection got one", "failing: Second")
	if e := got[0]; e.Summary != "Lookout can’t sign in to the vault with its connection." || e.Advice != "Press Test vault on the vault’s page in Lookout to see why. Its connection is the Key Vault connection Vault writer (client ID "+sc.writer.ClientId.String()+")." {
		t.Errorf("a token refused: %s", e.raw)
	}
	for range 3 {
		sc.pass(vaulthealth.RecheckFailingEvery)
		sc.work(true)
	}
	sc.wantEmails("as it goes on")

	// One whose trouble of its own began long before its connection's isn't taken
	// to have outlived its connection's last check.
	refuse(secondVault, false)
	sc.check(sc.second.Id)
	sc.wantEmails("over", "works again: Second")
	sc.failURI(secondVault, azure.KeyVaultForbidden)
	sc.check(sc.second.Id)
	sc.wantEmails("in its quiet period")
	sc.pass(12 * time.Hour)
	sc.checkWriter()
	sc.pass(13 * time.Hour)
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
	sc.check(sc.second.Id)
	sc.wantEmails("its connection's check is queued")
	sc.work(false)
	sc.wantEmails("the connection's", "failing: Vault writer")

	// A lost check of its connection is asked for again, if not at once.
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.failURI(secondVault, "")
	sc.checkWriter()
	sc.work(true)
	sc.emails()
	sc.pass(2 * vaulthealth.QuietAfterRecovery)
	sc.work(true)
	refuse(firstVault, true)
	sc.check(sc.first.Id)
	sc.wantQueued("doubted", sc.writer.Id)
	sc.check(sc.first.Id)
	sc.wantQueued("not at once")
	sc.pass(vaulthealth.RetryAfterFailure)
	sc.check(sc.first.Id)
	sc.wantQueued("as it comes to be failing", sc.writer.Id)
	sc.check(sc.first.Id)
	sc.wantQueued("not at once, either")
	sc.pass(vaulthealth.RetryAfterFailure)
	sc.check(sc.first.Id)
	sc.wantQueued("10 minutes later", sc.writer.Id)
	sc.wantEmails("until it's made")
}

// TestHealthEmailsOfLiftedVaults covers vaults that were failing for want of a token
// when their connection comes to get one, and meet something that may pass: that's
// a first failure, so nothing's failing, listed or emailed for it unless it's still
// so 10 minutes later; and something that a person has to fix, which is listed and
// emailed at once, since then.
func TestHealthEmailsOfLiftedVaults(t *testing.T) {
	t.Parallel()
	const retrying, failing = api.VaultHealthRetrying, api.VaultHealthFailing
	listed := func(sc *emailScene) []string { return (&savedScene{healthScene: sc.healthScene}).listed() }
	// dead is a connection that's been failing for hours, with its vaults.
	dead := func(t *testing.T, p azure.ConnectionProblem) *emailScene {
		t.Helper()
		sc := newEmailScene(t)
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, p)
		for _, v := range []api.RegisteredVault{sc.first, sc.second} {
			sc.check(v.Id)
		}
		sc.work(false)
		sc.pass(vaulthealth.RetryAfterFailure)
		sc.work(false)
		sc.wantEmails("dead", "failing: Vault writer")
		sc.pass(5 * time.Hour)
		sc.work(false)
		sc.wantHealth("dead", sc.first.Id, failing)
		return sc
	}
	want := func(t *testing.T, sc *emailScene, what string, health api.VaultHealth) {
		t.Helper()
		sc.wantHealth(what, sc.first.Id, health)
		sc.wantHealth(what, sc.second.Id, health)
	}
	for _, p := range []azure.KeyVaultProblem{azure.KeyVaultUnreachable, azure.KeyVaultFailed} {
		t.Run("a client secret saved, then "+string(p), func(t *testing.T) {
			parallel(t)
			sc := dead(t, azure.ProblemInvalidSecret)
			sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
			sc.failURI(firstVault, p)
			sc.failURI(secondVault, p)
			sc.saveWriter("new")
			sc.work(true)
			sc.wantEmails(string(p), "works again: Vault writer")
			want(t, sc, string(p), retrying)
			if got := listed(sc); len(got) != 0 {
				t.Errorf("%s: listed %q", p, got)
			}
			// One passes, and the other doesn't, so it's failing since the second.
			sc.failURI(secondVault, "")
			sc.pass(vaulthealth.RetryAfterFailure - time.Second)
			sc.work(true)
			sc.wantEmails("just before 10 minutes")
			sc.pass(2 * time.Second)
			sc.work(true)
			e := sc.wantEmails("10 minutes later", "failing: First")[0]
			v := sc.wantHealth("10 minutes later", sc.first.Id, failing)
			if time.Since(e.FailingSince) > time.Minute || !e.FailingSince.Equal(*v.FailingSince) {
				t.Errorf("failing since %s, %s", e.FailingSince, v.FailingSince)
			}
			sc.wantHealth("the other", sc.second.Id, api.VaultHealthHealthy)
			if got := listed(sc); !slices.Equal(got, []string{"First"}) {
				t.Errorf("%s: listed %q", p, got)
			}
		})
	}
	t.Run("a client secret saved, then no answer from Entra", func(t *testing.T) {
		parallel(t)
		sc := dead(t, azure.ProblemInvalidSecret)
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
		sc.saveWriter("new")
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemUnreachable)
		sc.work(false)
		// They're failing since they were: nothing has reached them since.
		want(t, sc, "no answer", failing)
		sc.wantEmails("no answer", "works again: Vault writer")
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
		sc.pass(vaulthealth.RetryAfterFailure)
		sc.work(false)
		want(t, sc, "an answer", api.VaultHealthHealthy)
		sc.wantEmails("an answer")
	})
	t.Run("Entra flaps", func(t *testing.T) {
		parallel(t)
		sc := dead(t, azure.ProblemUnreachable)
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
		sc.checkWriter()
		sc.wantEmails("a lucky check", "works again: Vault writer")
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemUnreachable)
		sc.work(false)
		want(t, sc, "down again", failing)
		// As the connection is only being tried again.
		if got := listed(sc); !slices.Equal(got, []string{"First", "Second"}) {
			t.Errorf("listed %q", got)
		}
		for range 30 {
			sc.pass(time.Hour)
			sc.work(false)
		}
		// Only the connection's, once its quiet period is over.
		sc.wantEmails("a day later", "failing: Vault writer")
		if got := listed(sc); !slices.Equal(got, []string{"Vault writer"}) {
			t.Errorf("listed %q", got)
		}
	})
	t.Run("a role lost", func(t *testing.T) {
		parallel(t)
		sc := dead(t, azure.ProblemInvalidSecret)
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
		sc.failURI(firstVault, azure.KeyVaultForbidden)
		sc.failURI(secondVault, azure.KeyVaultFirewall)
		sc.saveWriter("new")
		sc.work(true)
		for _, e := range sc.wantEmails("its own", "works again: Vault writer", "failing: First", "failing: Second")[1:] {
			if time.Since(e.FailingSince) > time.Minute {
				t.Errorf("%s since %s", e, e.FailingSince)
			}
		}
		want(t, sc, "its own", failing)
		if got := listed(sc); !slices.Equal(got, []string{"First", "Second"}) {
			t.Errorf("listed %q", got)
		}
	})
	t.Run("its own hidden", func(t *testing.T) {
		parallel(t)
		sc := newEmailScene(t)
		// Failing on its own, which can't be emailed yet.
		sc.failURI(firstVault, azure.KeyVaultForbidden)
		sc.check(sc.first.Id)
		sc.failURI(firstVault, "")
		sc.check(sc.first.Id)
		sc.failURI(firstVault, azure.KeyVaultForbidden)
		sc.check(sc.first.Id)
		sc.wantEmails("a pair", "failing: First", "works again: First")
		since := *sc.vaultDetail(sc.first.Id).Vault.FailingSince
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
		sc.check(sc.first.Id)
		sc.work(false)
		sc.wantEmails("dead", "failing: Vault writer")
		sc.pass(5 * time.Hour)
		sc.work(false)
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
		sc.checkWriter()
		sc.work(true)
		sc.wantEmails("lifted", "works again: Vault writer")
		if v := sc.wantHealth("its own, as ever", sc.first.Id, failing); !v.FailingSince.Equal(since.Add(-5 * time.Hour)) {
			t.Errorf("failing since %s, want %s", v.FailingSince, since.Add(-5*time.Hour))
		}
		sc.pass(20 * time.Hour)
		sc.work(true)
		if e := sc.wantEmails("once it's not quiet", "failing: First")[0]; !e.FailingSince.Equal(since.Add(-25 * time.Hour)) {
			t.Errorf("failing since %s, want %s", e.FailingSince, since.Add(-25*time.Hour))
		}
	})
	t.Run("a self-rotation, propagating", func(t *testing.T) {
		parallel(t)
		o := newBindingsOrg(t)
		k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
		sc := &emailScene{healthScene: &healthScene{bindingsOrg: o, writer: k.KeyVaultConnection}, seen: map[uuid.UUID]bool{}}
		sc.first, sc.second = sc.register("First", firstVault), sc.register("Second", secondVault)
		r, _ := o.h.keyVaultSelfRotator()
		if _, err := r.Check(t.Context(), k.rotation, false); err != nil {
			t.Fatal(err)
		}
		sc.ageSaves(24 * time.Hour)
		o.h.keyVault.RejectConnection(k.ClientId, azure.ProblemSecretExpired)
		sc.checkWriter()
		sc.check(sc.first.Id)
		sc.check(sc.second.Id)
		sc.work(true)
		sc.pass(2 * time.Hour)
		sc.work(true)
		sc.wantEmails("expired", "failing: Vault writer")
		o.h.keyVault.RejectConnection(k.ClientId, "")
		r.Now = func() time.Time { return time.Now().AddDate(0, 0, 70) }
		if _, err := r.Check(t.Context(), k.rotation, false); err != nil {
			t.Fatal(err)
		}
		sc.wantEmails("rotated", "works again: Vault writer")
		o.h.keyVault.RejectConnection(k.ClientId, azure.ProblemSecretPropagating)
		sc.check(sc.first.Id)
		sc.check(sc.second.Id)
		want(t, sc, "propagating", failing)
		sc.pass(vaulthealth.RetryAfterFailure)
		sc.work(true)
		want(t, sc, "for 10 minutes", failing)
		sc.wantEmails("for 10 minutes")
		o.h.keyVault.RejectConnection(k.ClientId, "")
		sc.pass(vaulthealth.RetryAfterFailure)
		sc.work(true)
		want(t, sc, "accepted", api.VaultHealthHealthy)
		sc.wantEmails("accepted")
	})
	t.Run("an Entra connection, after a day", func(t *testing.T) {
		parallel(t)
		sc := newEmailScene(t)
		q := dbqOf(sc.h)
		ctx := t.Context()
		var set time.Time
		if err := sc.h.pool.QueryRow(ctx, `SELECT client_secret_set_at FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&set); err != nil {
			t.Fatal(err)
		}
		sync := func(ok bool) {
			t.Helper()
			err := error(nil)
			if !ok {
				err = q.RecordSyncFailed(ctx, dbq.RecordSyncFailedParams{TenantID: sc.contoso, Error: new("x")})
			} else if err = sc.h.pool.QueryRow(ctx, `SELECT client_secret_set_at FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&set); err == nil {
				_, err = q.RecordSyncSucceeded(ctx, dbq.RecordSyncSucceededParams{TenantID: sc.contoso, ConnectionSetAt: set, DeltaLink: new("x")})
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		sync(true)
		for _, p := range []azure.ConnectionProblem{azure.ProblemSecretExpired, azure.ProblemUnreachable} {
			outage := func() {
				sc.h.keyVault.RejectConnection(contosoSeed.ClientID, p)
				sc.check(sc.vault.Id)
				for range 30 {
					sc.pass(time.Hour)
					sync(false)
					sc.check(sc.vault.Id)
				}
				sc.wantHealth("a day later", sc.vault.Id, failing)
				sc.h.keyVault.RejectConnection(contosoSeed.ClientID, "")
				sync(true)
			}
			outage()
			// A vault that Lookout can't reach for a moment.
			sc.failURI(testVault, azure.KeyVaultUnreachable)
			sc.check(sc.vault.Id)
			sc.wantHealth("a blip", sc.vault.Id, retrying)
			sc.failURI(testVault, "")
			sc.check(sc.vault.Id)
			outage()
			// Entra, for a moment, hours after it works.
			for range 3 {
				sc.pass(time.Hour)
				sync(true)
			}
			sc.h.keyVault.RejectConnection(contosoSeed.ClientID, azure.ProblemUnreachable)
			sc.check(sc.vault.Id)
			sc.wantHealth("Entra's blip", sc.vault.Id, failing)
			sc.h.keyVault.RejectConnection(contosoSeed.ClientID, "")
			sc.check(sc.vault.Id)
			sc.wantHealth("over", sc.vault.Id, api.VaultHealthHealthy)
			sc.wantEmails(string(p))
		}
		// One that its role was taken from meanwhile.
		sc.h.keyVault.RejectConnection(contosoSeed.ClientID, azure.ProblemAppNotFound)
		sc.check(sc.vault.Id)
		sc.pass(5 * time.Hour)
		sc.h.keyVault.RejectConnection(contosoSeed.ClientID, "")
		sc.failURI(testVault, azure.KeyVaultForbidden)
		sync(true)
		sc.check(sc.vault.Id)
		if e := sc.wantEmails("its own", "failing: Payments production")[0]; time.Since(e.FailingSince) > time.Minute {
			t.Errorf("since %s", e.FailingSince)
		}
	})
}

// TestConnectionsComeToWork covers when a connection counts as having come to get
// a token, so that what its vaults got none with is to be checked again: once it
// had been failing, not after a check or a sync that failed once; or once it's
// given a client secret; and, before this Lookout has checked or synced it, at
// each.
func TestConnectionsComeToWork(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	ctx := t.Context()
	q := dbqOf(h)
	var set time.Time
	if err := h.pool.QueryRow(ctx, `SELECT client_secret_set_at FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&set); err != nil {
		t.Fatal(err)
	}
	sync := func(ok bool) {
		t.Helper()
		var err error
		if ok {
			// Passing time makes it saved longer ago.
			if err := h.pool.QueryRow(ctx, `SELECT client_secret_set_at FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&set); err != nil {
				t.Fatal(err)
			}
			var n int64
			n, err = q.RecordSyncSucceeded(ctx, dbq.RecordSyncSucceededParams{TenantID: sc.contoso, ConnectionSetAt: set, DeltaLink: new("x")})
			if n != 1 {
				t.Fatalf("recorded %d syncs", n)
			}
		} else {
			err = q.RecordSyncFailed(ctx, dbq.RecordSyncFailedParams{TenantID: sc.contoso, Error: new("x")})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	worked := func() time.Time {
		t.Helper()
		row, err := q.GetRegisteredVaultHealthForUpdate(ctx, dbq.GetRegisteredVaultHealthForUpdateParams{OrganizationID: sc.orgID, ID: sc.vault.Id})
		if err != nil {
			t.Fatal(err)
		}
		return row.ConnectionWorkedAt
	}
	syncWorked := func() *time.Time {
		t.Helper()
		var at *time.Time
		if err := h.pool.QueryRow(ctx, `SELECT sync_working_since FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	// The epoch, or what passing time made of it.
	epoch := func(at *time.Time) bool { return at != nil && at.Before(time.Unix(24*60*60, 0)) }

	// Before this Lookout synced it: whenever a sync passed.
	h.exec(`UPDATE entra_tenants SET sync_working_since = NULL, sync_failing_from = NULL, last_sync_succeeded_at = now() + interval '1 hour'`)
	if got := worked(); time.Until(got) < 59*time.Minute {
		t.Errorf("before this Lookout synced it: %s", got)
	}
	sync(true)
	if got := syncWorked(); !epoch(got) {
		t.Errorf("synced: %v", got)
	}
	// A sync that fails once, for less than 10 minutes, isn't an outage.
	sync(false)
	sc.pass(vaulthealth.RetryAfterFailure - time.Second)
	sync(true)
	if got := syncWorked(); !epoch(got) {
		t.Errorf("after a sync that failed once: %v", got)
	}
	sync(false)
	sc.pass(vaulthealth.RetryAfterFailure)
	sync(false)
	sync(true)
	if got := syncWorked(); got == nil || time.Since(*got) > time.Minute || !worked().Equal(*got) {
		t.Errorf("after 10 minutes of failing: %v", got)
	}
	// A self-rotation's switch, too.
	sc.pass(time.Hour)
	if _, err := q.SwitchEntraConnectionSecret(ctx, dbq.SwitchEntraConnectionSecretParams{TenantID: sc.contoso, ClientID: contosoSeed.ClientID, KeyVersion: 1, Ciphertext: []byte{0}}); err != nil {
		t.Fatal(err)
	}
	if got := syncWorked(); got == nil || time.Since(*got) > time.Minute {
		t.Errorf("after a switch: %v", got)
	}

	// A Key Vault connection's: once it was failing, not retrying.
	writerWorked := func() *time.Time {
		t.Helper()
		var at *time.Time
		if err := h.pool.QueryRow(ctx, `SELECT working_since FROM key_vault_connections WHERE id = $1`, sc.writer.Id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	h.exec(`UPDATE key_vault_connections SET working_since = NULL, last_checked_at = now() + interval '1 hour'`)
	row, err := q.GetRegisteredVaultHealthForUpdate(ctx, dbq.GetRegisteredVaultHealthForUpdateParams{OrganizationID: sc.orgID, ID: sc.first.Id})
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(row.ConnectionWorkedAt) < 59*time.Minute {
		t.Errorf("before this Lookout checked it: %s", row.ConnectionWorkedAt)
	}
	h.exec(`UPDATE key_vault_connections SET last_checked_at = now() - interval '1 hour'`)
	sc.checkWriter()
	if got := writerWorked(); !epoch(got) {
		t.Errorf("checked: %v", got)
	}
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemUnreachable)
	sc.checkWriter()
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.checkWriter()
	if got := writerWorked(); !epoch(got) {
		t.Errorf("after one that failed once: %v", got)
	}
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
	sc.checkWriter()
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.checkWriter()
	if got := writerWorked(); got == nil || time.Since(*got) > time.Minute {
		t.Errorf("after it was failing: %v", got)
	}
}

// TestHealthEmailThroughFailedSyncs covers a vault that Entra gives no token for,
// though it gives its connection one, whose syncs fail now and again: emailed
// once that's lasted a day, however often.
func TestHealthEmailThroughFailedSyncs(t *testing.T) {
	t.Parallel()
	for _, every := range []int{0, 1, 20, 23} {
		t.Run(fmt.Sprintf("a sync fails every %d hours", every), func(t *testing.T) {
			parallel(t)
			sc := newEmailScene(t)
			q := dbqOf(sc.h)
			ctx := t.Context()
			var set time.Time
			if err := sc.h.pool.QueryRow(ctx, `SELECT client_secret_set_at FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&set); err != nil {
				t.Fatal(err)
			}
			synced := func() {
				t.Helper()
				if err := sc.h.pool.QueryRow(ctx, `SELECT client_secret_set_at FROM entra_tenants WHERE tenant_id = $1`, sc.contoso).Scan(&set); err != nil {
					t.Fatal(err)
				}
				if n, err := q.RecordSyncSucceeded(ctx, dbq.RecordSyncSucceededParams{TenantID: sc.contoso, ConnectionSetAt: set, DeltaLink: new("x")}); err != nil || n != 1 {
					t.Fatalf("recorded %d syncs: %v", n, err)
				}
			}
			synced()
			sc.failURI(testVault, azure.KeyVaultConnection)
			sc.check(sc.vault.Id)
			since := *sc.vaultDetail(sc.vault.Id).Vault.FailingSince
			for hour := 1; hour <= 26; hour++ {
				sc.pass(time.Hour)
				since = since.Add(-time.Hour)
				if every > 0 && hour%every == 0 {
					if err := q.RecordSyncFailed(ctx, dbq.RecordSyncFailedParams{TenantID: sc.contoso, Error: new("x")}); err != nil {
						t.Fatal(err)
					}
					sc.pass(time.Minute)
					since = since.Add(-time.Minute)
				}
				synced()
				sc.check(sc.vault.Id)
				v := sc.wantHealth(fmt.Sprintf("hour %d", hour), sc.vault.Id, api.VaultHealthFailing)
				if !v.FailingSince.Equal(since) {
					t.Errorf("hour %d: failing since %s, want %s", hour, v.FailingSince, since)
				}
				if hour == 24 {
					sc.wantEmails("a day", "failing: Payments production")
				} else {
					sc.wantEmails(fmt.Sprintf("hour %d", hour))
				}
			}
		})
	}
}

// TestHealthEmailOfAnotherCloud covers a vault that Entra gives its connection no
// token for, though it gives it one: emailed once that's been so for a day.
func TestHealthEmailOfAnotherCloud(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	// The fake's says that Entra refuses the client secret, for this vault alone.
	sc.failURI(firstVault, azure.KeyVaultConnection)
	sc.check(sc.first.Id)
	sc.work(false)
	for range 23 {
		sc.pass(time.Hour)
		sc.work(true)
	}
	sc.wantHealth("for 23 hours", sc.first.Id, api.VaultHealthFailing)
	sc.wantEmails("for 23 hours")
	sc.pass(time.Hour + time.Minute)
	sc.work(true)
	sc.wantEmails("for a day", "failing: First")
}

// TestHealthEmailCountsRotations covers the Rotation bindings that an email says
// something stops: those on unregistered vaults that record a connection, too;
// and the next of them due, with a locked default and without those that won't.
func TestHealthEmailCountsRotations(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	sc.setConnection(keyVaultRef(sc.writer.Id))
	res := sc.onHR(sc.blake, api.CreateRotationBindingRequest{VaultUri: new("https://contoso-elsewhere.vault.azure.net/")})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	sc.wantRecordedWriter("bound", b.Id, &sc.writer.Id)
	end := time.Now().Add(200 * 24 * time.Hour).UTC().Truncate(time.Second)
	h.exec(`UPDATE binding_client_secrets SET end_at = $2 WHERE binding_id = $1 AND role = 'current'`, b.Id, end)
	// fail is the email that the connection is failing.
	fail := func(what string) checkEmail {
		t.Helper()
		h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
		sc.checkWriter()
		e := sc.wantEmails(what, "failing: Vault writer")[0]
		h.keyVault.RejectConnection(sc.writer.ClientId, "")
		sc.checkWriter()
		sc.emails()
		h.exec(`UPDATE key_vault_connections SET recovered_notified_at = NULL`)
		return e
	}
	e := fail("an unregistered vault's")
	if e.Bindings != 1 || e.Writes != "1 Rotation binding uses the connection." || !strings.Contains(e.Stops, "Rotations into unregistered vaults that Lookout reaches with the connection fail too.") ||
		e.NextRotationAt == nil || !e.NextRotationAt.Equal(end.AddDate(0, 0, -rotationpolicy.Builtin().RotationThreshold.Days)) {
		t.Errorf("%s", e.raw)
	}
	// Its own threshold, unless the Organization's is locked.
	h.exec(`UPDATE rotation_bindings SET rotation_threshold_days = 10 WHERE id = $1`, b.Id)
	if e := fail("its own threshold"); e.NextRotationAt == nil || !e.NextRotationAt.Equal(end.AddDate(0, 0, -10)) {
		t.Errorf("%s", e.raw)
	}
	d := h.defaults(sc.avery, "contoso")
	d.RotationThreshold = api.DaysDefault{Days: 20}
	wantStatus(t, h.setDefaults(sc.avery, "contoso", d), http.StatusOK)
	if e := fail("a default, not locked"); e.NextRotationAt == nil || !e.NextRotationAt.Equal(end.AddDate(0, 0, -10)) {
		t.Errorf("%s", e.raw)
	}
	d = h.defaults(sc.avery, "contoso")
	d.RotationThreshold = api.DaysDefault{Days: 20, Locked: true}
	wantStatus(t, h.setDefaults(sc.avery, "contoso", d), http.StatusOK)
	h.exec(`UPDATE rotation_bindings SET rotation_threshold_days = 10 WHERE id = $1`, b.Id)
	if e := fail("a locked default"); e.NextRotationAt == nil || !e.NextRotationAt.Equal(end.AddDate(0, 0, -20)) {
		t.Errorf("%s", e.raw)
	}
	// Another connection's aren't its own.
	other := h.addKeyVaultConnection(sc.avery, "Other", sc.contoso, uuid.New(), "other")
	h.keyVault.RejectConnection(other.ClientId, azure.ProblemAppNotFound)
	if err := h.keyVaultConnections.Check(t.Context(), other.Id, false); err != nil {
		t.Fatal(err)
	}
	if e := sc.wantEmails("another connection", "failing: Other")[0]; e.Bindings != 0 || e.Writes != "" || e.NextRotationAt != nil || e.Verdict != "Fix it before you need it" {
		t.Errorf("another connection: %s", e.raw)
	}
	for _, column := range []string{"paused_at", "broken_at"} {
		h.exec(`UPDATE rotation_bindings SET `+column+` = now() WHERE id = $1`, b.Id)
		if e := fail(column); e.Bindings != 1 || e.NextRotationAt != nil || e.RotationDue {
			t.Errorf("%s: %s", column, e.raw)
		}
		h.exec(`UPDATE rotation_bindings SET `+column+` = NULL WHERE id = $1`, b.Id)
	}
	h.exec(`UPDATE binding_client_secrets SET end_at = now() WHERE binding_id = $1 AND role = 'current'`, b.Id)
	if e := fail("due"); !e.RotationDue || e.NextRotationAt != nil {
		t.Errorf("due: %s", e.raw)
	}
}

// TestHealthEmailUnderAnEntraConnection covers a vault that gets no token with an
// Entra connection: nothing while that's to blame, or may be, as its sync goes on
// for a while with a token it has.
func TestHealthEmailUnderAnEntraConnection(t *testing.T) {
	t.Parallel()
	const syncs, fails = `UPDATE entra_tenants SET last_sync_succeeded_at = now()`, `UPDATE entra_tenants SET last_sync_error = 'x', last_sync_error_at = now()`
	t.Run("that's dead", func(t *testing.T) {
		parallel(t)
		sc := newEmailScene(t)
		sc.h.exec(syncs)
		sc.h.keyVault.RejectConnection(contosoSeed.ClientID, azure.ProblemSecretExpired)
		sc.check(sc.vault.Id)
		sc.wantEmails("at first")
		sc.pass(vaulthealth.RecheckFailingEvery)
		// With the token it had.
		sc.h.exec(syncs)
		sc.check(sc.vault.Id)
		sc.wantEmails("an hour later")
		sc.h.exec(fails)
		for range 30 {
			sc.pass(vaulthealth.RecheckFailingEvery)
			sc.h.exec(fails)
			sc.check(sc.vault.Id)
		}
		sc.wantHealth("a day later", sc.vault.Id, api.VaultHealthFailing)
		sc.wantEmails("a day later")
		// Its sync works before the vault is checked again.
		sc.h.keyVault.RejectConnection(contosoSeed.ClientID, "")
		sc.h.exec(syncs)
		sc.check(sc.vault.Id)
		sc.wantEmails("once it works")
	})
	t.Run("that works", func(t *testing.T) {
		parallel(t)
		sc := newEmailScene(t)
		sc.h.exec(syncs)
		sc.h.keyVault.RefuseTokens(vaultURI(t, testVault).Name, true)
		sc.check(sc.vault.Id)
		sc.pass(vaulthealth.RetryAfterFailure)
		sc.check(sc.vault.Id)
		sc.wantHealth("refused", sc.vault.Id, api.VaultHealthFailing)
		sc.wantEmails("at first")
		sc.pass(vaulthealth.TokenLife - time.Second)
		sc.h.exec(`UPDATE entra_tenants SET last_sync_succeeded_at = (SELECT connection_check_asked_at + interval '2 hours' - interval '1 microsecond' FROM registered_vaults WHERE id = $1)`, sc.vault.Id)
		sc.check(sc.vault.Id)
		sc.wantEmails("with a token from before, perhaps")
		sc.h.exec(`UPDATE entra_tenants SET last_sync_succeeded_at = (SELECT connection_check_asked_at + interval '2 hours' FROM registered_vaults WHERE id = $1)`, sc.vault.Id)
		sc.check(sc.vault.Id)
		sc.wantEmails("with one it got since", "failing: Payments production")
	})
	for what, set := range map[string]string{
		"unreadable":   `UPDATE entra_tenants SET client_secret_unreadable_at = now(), client_secret_unreadable_reason = 'x'`,
		"never synced": `UPDATE entra_tenants SET last_sync_succeeded_at = NULL`,
		"expired":      `INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, end_at) SELECT organization_id, 'entra', tenant_id, now() - interval '1 hour' FROM entra_tenants`,
	} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			sc := newEmailScene(t)
			sc.h.exec(`DELETE FROM connection_self_rotations`)
			sc.h.keyVault.RefuseTokens(vaultURI(t, testVault).Name, true)
			sc.check(sc.vault.Id)
			sc.pass(3 * time.Hour)
			sc.check(sc.vault.Id)
			sc.pass(3 * time.Hour)
			sc.h.exec(syncs)
			sc.h.exec(set)
			sc.check(sc.vault.Id)
			sc.wantEmails(what)
			// For its own cause, whatever its connection's.
			sc.h.keyVault.RefuseTokens(vaultURI(t, testVault).Name, false)
			sc.failURI(testVault, azure.KeyVaultFirewall)
			sc.check(sc.vault.Id)
			sc.wantEmails("its own", "failing: Payments production")
		})
	}
}

// TestHealthEmailsAgreeWithTheOverview holds what folds a vault's email to what
// folds it in what's listed: whatever isn't listed, as another row explains it,
// isn't emailed.
func TestHealthEmailsAgreeWithTheOverview(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	at := nowMicro()
	listed := func(id uuid.UUID) bool {
		t.Helper()
		rows, err := dbqOf(h).ListConnectionAttention(t.Context(), dbq.ListConnectionAttentionParams{OrganizationID: sc.orgID, Now: at, Until: at})
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(rows, func(r dbq.ListConnectionAttentionRow) bool {
			return r.RegisteredVaultID != nil && *r.RegisteredVaultID == id
		})
	}
	folded := func(id uuid.UUID) bool {
		t.Helper()
		row, err := dbqOf(h).GetRegisteredVaultForEmail(t.Context(), dbq.GetRegisteredVaultForEmailParams{OrganizationID: sc.orgID, ID: id, TokenSecs: 1, NoTokenSecs: vaulthealth.NoTokenFor.Seconds()})
		if err != nil {
			t.Fatal(err)
		}
		return row.Folded
	}
	// What's true of each connection, one thing at a time and all at once.
	writer := []string{"true", `last_check_problem = 'failed', failing_since = $1`, `client_secret_unreadable_at = $1, client_secret_unreadable_reason = 'x'`}
	entra := []string{"true", `last_sync_error = 'x', last_sync_error_at = $1`, `client_secret_unreadable_at = $1, client_secret_unreadable_reason = 'x'`}
	agreed := 0
	for _, problem := range []string{"connection", "client_secret_unreadable", "forbidden", "unreachable", "not_allowed", "failed"} {
		for i := range writer {
			for _, expired := range []bool{false, true} {
				h.exec(`DELETE FROM connection_self_rotations`)
				h.exec(`UPDATE key_vault_connections SET last_checked_at = $1, last_check_problem = NULL, failing_since = NULL, client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL`, at)
				h.exec(`UPDATE entra_tenants SET last_sync_succeeded_at = $1::timestamptz - interval '1 second', last_sync_error = NULL, last_sync_error_at = NULL, client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL`, at)
				h.exec(`UPDATE registered_vaults SET last_tested_at = $1, last_test_problem = $2, failing_since = $1, connection_check_asked_at = $1::timestamptz - interval '1 hour', last_test_no_token = false`, at, problem)
				if i > 0 {
					h.exec(`UPDATE key_vault_connections SET `+writer[i], at)
					h.exec(`UPDATE entra_tenants SET `+entra[i], at)
				}
				if expired {
					// A Key Vault connection that's checked says itself whether its client
					// secret works, so its expiry alone folds nothing (D6).
					h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, end_at) VALUES ($1, 'entra', $2, $3::timestamptz - interval '1 hour')`, sc.orgID, sc.contoso, at)
				}
				for _, v := range []api.RegisteredVault{sc.vault, sc.first} {
					if !listed(v.Id) && !folded(v.Id) {
						t.Errorf("%s of %s, state %d, expired %t: not listed, but emailed", problem, v.Name, i, expired)
					}
					if listed(v.Id) == folded(v.Id) {
						t.Errorf("%s of %s, state %d, expired %t: listed %t, folded %t", problem, v.Name, i, expired, listed(v.Id), folded(v.Id))
					} else {
						agreed++
					}
				}
			}
		}
	}
	if agreed != 6*3*2*2 {
		t.Errorf("%d agree", agreed)
	}
	// What's only not known yet is listed, and waits.
	h.exec(`DELETE FROM connection_self_rotations`)
	h.exec(`UPDATE key_vault_connections SET last_check_problem = NULL, failing_since = NULL, client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL`)
	h.exec(`UPDATE registered_vaults SET last_test_problem = 'connection'`)
	for what, set := range map[string]string{
		"checked before":  `last_checked_at = (SELECT connection_check_asked_at - interval '1 microsecond' FROM registered_vaults WHERE id = $1)`,
		"never checked":   `last_checked_at = NULL WHERE $1::uuid IS NOT NULL`,
		"retrying":        `last_checked_at = now(), last_check_problem = 'failed' WHERE $1::uuid IS NOT NULL`,
		"just propagated": `last_checked_at = now(), last_check_problem = 'secret_propagating' WHERE $1::uuid IS NOT NULL`,
	} {
		h.exec(`UPDATE key_vault_connections SET last_check_problem = NULL`)
		h.exec(`UPDATE key_vault_connections SET `+set, sc.first.Id)
		if !listed(sc.first.Id) || !folded(sc.first.Id) {
			t.Errorf("%s: listed %t, folded %t", what, listed(sc.first.Id), folded(sc.first.Id))
		}
	}
	h.exec(`UPDATE key_vault_connections SET last_check_problem = NULL`)
	h.exec(`UPDATE key_vault_connections SET last_checked_at = (SELECT connection_check_asked_at FROM registered_vaults WHERE id = $1)`, sc.first.Id)
	if folded(sc.first.Id) {
		t.Error("checked since: folded")
	}
	// Entra giving it none, for less than a day, or before Lookout knew which.
	for what, tc := range map[string]struct {
		none any
		ago  time.Duration
		want bool
	}{
		"none": {true, vaulthealth.NoTokenFor - time.Microsecond, true}, "none, for a day": {true, vaulthealth.NoTokenFor, false},
		"unknown": {nil, time.Hour, true}, "refused": {false, time.Hour, false},
	} {
		for _, v := range []api.RegisteredVault{sc.vault, sc.first} {
			h.exec(`UPDATE entra_tenants SET last_sync_succeeded_at = now() + interval '1 hour', last_sync_error_at = NULL, client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL`)
			h.exec(`UPDATE registered_vaults SET last_test_no_token = $2, connection_check_asked_at = last_tested_at - $3::interval WHERE id = $1`, v.Id, tc.none, tc.ago)
			if folded(v.Id) != tc.want {
				t.Errorf("%s of %s: folded %t", what, v.Name, !tc.want)
			}
		}
	}
}

// TestHealthEmailQuietPeriod covers one that flaps: after an email that it works
// again, the next that it's failing is delayed for a day, never dropped, says so,
// and since when it has truly been; one that works again by then sends neither.
func TestHealthEmailQuietPeriod(t *testing.T) {
	t.Parallel()
	for _, what := range []string{"a vault", "a connection"} {
		t.Run(what, func(t *testing.T) {
			parallel(t)
			sc := newEmailScene(t)
			name, id, table := "Payments production", sc.vault.Id, "registered_vaults"
			check := func() { sc.check(id) }
			fail := func(on bool) {
				p := azure.KeyVaultProblem("")
				if on {
					p = azure.KeyVaultForbidden
				}
				sc.failURI(testVault, p)
			}
			since := func() time.Time { return *sc.vaultDetail(id).Vault.FailingSince }
			if what == "a connection" {
				name, id, table = "Vault writer", sc.writer.Id, "key_vault_connections"
				check = sc.checkWriter
				fail = func(on bool) {
					p := azure.ConnectionProblem("")
					if on {
						p = azure.ProblemAppNotFound
					}
					sc.h.keyVault.RejectConnection(sc.writer.ClientId, p)
				}
				since = func() time.Time { return *sc.keyVaultConnection(id).FailingSince }
			}
			recoveredAt := func() time.Time {
				var at time.Time
				if err := sc.h.pool.QueryRow(t.Context(), `SELECT recovered_notified_at FROM `+table+` WHERE id = $1`, id).Scan(&at); err != nil {
					t.Fatal(err)
				}
				return at
			}
			// It works again at so long ago exactly, by the database's clock, when
			// the next check is stored.
			recovered := func(ago time.Duration) {
				sc.h.exec(`UPDATE `+table+` SET recovered_notified_at = clock_timestamp() - $2::interval WHERE id = $1`, id, ago)
			}
			fail(true)
			check()
			sc.wantEmails("failing", "failing: "+name)
			fail(false)
			check()
			sc.wantEmails("works again", "works again: "+name)

			// It fails and works for most of a day.
			for range 5 {
				fail(true)
				check()
				sc.pass(time.Hour)
				check()
				fail(false)
				check()
				sc.pass(time.Hour)
			}
			sc.wantEmails("flapping")

			fail(true)
			check()
			failing := since()
			sc.wantEmails("within a day")
			recovered(vaulthealth.QuietAfterRecovery - time.Minute)
			check()
			sc.wantEmails("a minute before it's over")
			recovered(vaulthealth.QuietAfterRecovery)
			last := recoveredAt()
			check()
			e := sc.wantEmails("once it's over", "failing: "+name)[0]
			if !e.FailingSince.Equal(failing) || e.LastRecoveredAt == nil || !e.LastRecoveredAt.Equal(last) {
				t.Errorf("held back: %s, want since %s, after %s", e.raw, failing, last)
			}
			sc.pass(time.Hour)
			check()
			sc.wantEmails("an hour later")
			fail(false)
			check()
			// Since it was, not since it was emailed.
			if e := sc.wantEmails("works again", "works again: "+name)[0]; !e.FailingSince.Equal(failing.Add(-time.Hour)) {
				t.Errorf("works again: %s, want since %s", e.raw, failing.Add(-time.Hour))
			}

			// One that fails after that wasn't held back, so doesn't say so.
			recovered(vaulthealth.QuietAfterRecovery + time.Second)
			fail(true)
			check()
			if e := sc.wantEmails("a day later", "failing: "+name)[0]; e.LastRecoveredAt != nil {
				t.Errorf("not held back: %s", e.raw)
			}
		})
	}
}

// TestHealthEmailsSayHow covers every way but a check that a vault or connection
// comes to work again by, and what doesn't make it.
func TestHealthEmailsSayHow(t *testing.T) {
	t.Parallel()
	t.Run("a vault's connection changed", func(t *testing.T) {
		parallel(t)
		sc := newEmailScene(t)
		sc.failURI(firstVault, azure.KeyVaultForbidden)
		sc.check(sc.first.Id)
		sc.wantEmails("failing", "failing: First")
		wantStatus(t, sc.updateVault(sc.first.Id, api.UpdateRegisteredVaultRequest{Name: new("Renamed")}), http.StatusOK)
		sc.wantEmails("renamed")
		// One that doesn't work changes nothing.
		entra := api.VaultConnectionRef{Kind: api.VaultConnectionKindEntra, Id: sc.contoso}
		wantStatus(t, sc.updateVault(sc.first.Id, api.UpdateRegisteredVaultRequest{Connection: &entra}), http.StatusBadGateway)
		sc.wantEmails("refused")
		sc.failURI(firstVault, "")
		wantStatus(t, sc.updateVault(sc.first.Id, api.UpdateRegisteredVaultRequest{Connection: &entra}), http.StatusOK)
		e := sc.wantEmails("changed", "works again: Renamed")[0]
		if e.how != "An Organization admin changed the vault’s connection to the Entra connection of "+sc.tenantName(sc.contoso)+"." ||
			e.Connection != "the Entra connection of "+sc.tenantName(sc.contoso) || e.Summary != "Lookout’s connection lacked permissions on this vault." {
			t.Errorf("%s", e.raw)
		}
		sc.check(sc.first.Id)
		sc.wantEmails("checked")
		// And to a Key Vault connection, of one that wasn't emailed about.
		wantStatus(t, sc.updateVault(sc.first.Id, api.UpdateRegisteredVaultRequest{Connection: keyVaultRef(sc.writer.Id)}), http.StatusOK)
		sc.wantEmails("changed again")
		sc.failURI(firstVault, azure.KeyVaultForbidden)
		sc.check(sc.first.Id)
		sc.wantEmails("quiet")
		sc.failURI(firstVault, "")
		wantStatus(t, sc.updateVault(sc.first.Id, api.UpdateRegisteredVaultRequest{Connection: &entra}), http.StatusOK)
		sc.wantEmails("not emailed, so nothing to end")
	})
	t.Run("a vault's connection changed after an older api's test passed", func(t *testing.T) {
		parallel(t)
		sc := newEmailScene(t)
		sc.failURI(firstVault, azure.KeyVaultForbidden)
		sc.check(sc.first.Id)
		sc.wantEmails("failing", "failing: First")
		sc.failURI(firstVault, "")
		sc.h.exec(`UPDATE registered_vaults SET last_tested_at = clock_timestamp(), last_test_problem = NULL, first_failure_at = NULL, failing_since = NULL WHERE id = $1`, sc.first.Id)
		worked := sc.vaultDetail(sc.first.Id).Vault.LastTest.TestedAt
		wantStatus(t, sc.updateVault(sc.first.Id, api.UpdateRegisteredVaultRequest{Connection: &api.VaultConnectionRef{Kind: api.VaultConnectionKindEntra, Id: sc.contoso}}), http.StatusOK)
		if e := sc.wantEmails("changed", "works again: First")[0]; e.how != "" || e.Summary != "" || !e.recoveredAt.Equal(worked) {
			t.Errorf("%s, want since %s", e.raw, worked)
		}
	})
	t.Run("a client secret saved", func(t *testing.T) {
		parallel(t)
		sc := newEmailScene(t)
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemSecretExpired)
		sc.checkWriter()
		sc.wantEmails("failing", "failing: Vault writer")
		wantStatus(t, sc.patchKeyVaultConnection(sc.writer.Id, api.UpdateKeyVaultConnectionRequest{Version: sc.writer.Version, DisplayName: new("Renamed")}), http.StatusOK)
		sc.wantEmails("renamed")
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
		sc.saveWriter("new")
		e := sc.wantEmails("saved", "works again: Renamed")[0]
		if e.how != "An Organization admin saved a new client secret." || e.Summary != "The connection’s client secret had expired." || !e.recoveredAt.Equal(sc.keyVaultConnection(sc.writer.Id).LastTest.TestedAt) {
			t.Errorf("%s", e.raw)
		}
		sc.saveWriter("newer")
		sc.wantEmails("saved again")
	})
	t.Run("a client secret saved after an older api's was", func(t *testing.T) {
		parallel(t)
		sc := newEmailScene(t)
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemSecretExpired)
		sc.checkWriter()
		sc.wantEmails("failing", "failing: Vault writer")
		sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
		// As an api from before these emails saves one.
		sc.h.exec(`UPDATE key_vault_connections SET last_checked_at = clock_timestamp(), last_check_problem = NULL, first_failure_at = NULL, failing_since = NULL WHERE id = $1`, sc.writer.Id)
		worked := sc.keyVaultConnection(sc.writer.Id).LastTest.TestedAt
		sc.wantEmails("by the older api")
		sc.saveWriter("new")
		if e := sc.wantEmails("saved", "works again: Vault writer")[0]; e.how != "" || e.Summary != "" || !e.recoveredAt.Equal(worked) {
			t.Errorf("%s, want since %s", e.raw, worked)
		}
	})
	t.Run("a self-rotation", func(t *testing.T) {
		parallel(t)
		o := newBindingsOrg(t)
		k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
		sc := &emailScene{healthScene: &healthScene{bindingsOrg: o, writer: k.KeyVaultConnection}, seen: map[uuid.UUID]bool{}}
		r, kv := o.h.keyVaultSelfRotator()
		if _, err := r.Check(t.Context(), k.rotation, false); err != nil {
			t.Fatal(err)
		}
		o.h.keyVault.RejectConnection(k.ClientId, azure.ProblemSecretExpired)
		sc.checkWriter()
		sc.wantEmails("failing", "failing: Vault writer")
		o.h.keyVault.RejectConnection(k.ClientId, "")
		r.Now = func() time.Time { return time.Now().AddDate(0, 0, 70) }
		kv.onToken = func(azure.Credentials) error { return errors.New("no answer") }
		if _, err := r.Check(t.Context(), k.rotation, false); err == nil {
			t.Fatal("the rotation succeeded")
		}
		sc.wantEmails("a self-rotation that failed")
		kv.onToken = nil
		if _, err := r.Check(t.Context(), k.rotation, false); err != nil {
			t.Fatal(err)
		}
		if e := sc.wantEmails("rotated", "works again: Vault writer")[0]; e.how != "Lookout rotated the connection’s client secret." {
			t.Errorf("%s", e.raw)
		}
	})
}

// TestHealthEmailUnreadable covers a client secret that Lookout can't decrypt,
// which the worker marks as it starts: its connection is due a check for that
// once, and then every hour, which calls nothing and changes nothing of the
// connection; it's emailed once, though it can't be sent if the Mail connection's
// can't be decrypted either; and it works again once it's entered again.
func TestHealthEmailUnreadable(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	ctx := t.Context()
	due := func() bool {
		t.Helper()
		h.keyVaultConnections.Now = time.Now
		ids, err := h.keyVaultConnections.Due(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(ids, sc.writer.Id)
	}
	// Its own columns, but what a check stores.
	row := func() string {
		t.Helper()
		var s string
		if err := h.pool.QueryRow(ctx, `SELECT to_jsonb(k) - '{last_checked_at,last_check_problem,first_failure_at,failing_since,failing_notified_at,notified_failing_since,working_since}'::text[]
			FROM key_vault_connections k WHERE id = $1`, sc.writer.Id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	h.exec(`UPDATE key_vault_connections SET client_secret_ciphertext = '\x00' WHERE id = $1`, sc.writer.Id)
	h.exec(`UPDATE mail_connections SET client_secret_ciphertext = '\x00'`)
	if due() {
		t.Fatal("due before the worker looked")
	}
	if _, err := kvconn.ResealSecrets(ctx, h.pool, h.keys, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if !due() {
		t.Error("marked unreadable, it isn't due")
	}
	before, tokens, calls := row(), len(h.keyVault.TokenChecks()), len(h.keyVault.Calls())
	// Two workers run the check that's due: the second has nothing to do.
	for range 2 {
		if err := h.keyVaultConnections.Check(ctx, sc.writer.Id, true); err != nil {
			t.Fatal(err)
		}
	}
	if due() {
		t.Error("it's due again at once")
	}
	e := sc.wantEmails("unreadable", "failing: Vault writer")[0]
	if e.Summary != "Lookout can’t decrypt the connection’s client secret." || !strings.HasPrefix(e.Advice, "Enter the client secret again") {
		t.Errorf("%s", e.raw)
	}
	// Its vaults are folded under it, and every restart finds the same.
	for range 3 {
		sc.pass(vaulthealth.RecheckFailingEvery)
		if !due() {
			t.Error("an hour later, it isn't due")
		}
		if _, err := kvconn.ResealSecrets(ctx, h.pool, h.keys, slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
		sc.check(sc.first.Id)
		sc.work(false)
		if due() {
			t.Error("checked, it's due")
		}
	}
	sc.wantEmails("hours later")
	h.exec(`UPDATE key_vault_connections SET client_secret_unreadable_at = (SELECT client_secret_unreadable_at + interval '3 hours' FROM key_vault_connections WHERE id = $1),
		client_secret_set_at = client_secret_set_at + interval '3 hours' WHERE id = $1`, sc.writer.Id)
	if after := row(); after != before {
		t.Errorf("the checks changed\n%s\nto\n%s", before, after)
	}
	if len(h.keyVault.TokenChecks()) != tokens || len(h.keyVault.Calls()) != calls {
		t.Error("a check of a client secret that doesn't decrypt called something")
	}

	// It can't be sent, which is recorded, at once, and not tried again.
	h.deliverAll()
	var status, lastError string
	var attempts int
	if err := h.pool.QueryRow(ctx, `SELECT d.status, d.last_error, d.attempts FROM notification_deliveries d JOIN notification_events e ON e.id = d.event_id WHERE e.kind = 'check_failing'`).
		Scan(&status, &lastError, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != notify.StatusFailed || attempts != 1 || lastError == "" {
		t.Errorf("delivery: %s, %q, %d attempts", status, lastError, attempts)
	}
	sc.pass(time.Hour)
	sc.work(true)
	h.deliverAll()
	sc.wantEmails("its failed delivery")
	if n := h.count(`SELECT count(*) FROM notification_deliveries d JOIN notification_events e ON e.id = d.event_id WHERE e.kind = 'check_failing' AND d.attempts = 1`); n != 1 {
		t.Errorf("%d deliveries, tried once", n)
	}

	// Entered again.
	sc.saveWriter("again")
	if e := sc.wantEmails("entered again", "works again: Vault writer")[0]; e.Summary != "Lookout couldn’t decrypt the connection’s client secret." || e.how == "" {
		t.Errorf("%s", e.raw)
	}
	sc.work(true)
	sc.wantEmails("its vaults")
}

// TestHealthEmailUnreadableDecryptsAgain covers the right master key coming back:
// the check that's due finds it.
func TestHealthEmailUnreadableDecryptsAgain(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	var sealed []byte
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_ciphertext FROM key_vault_connections WHERE id = $1`, sc.writer.Id).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE key_vault_connections SET client_secret_ciphertext = '\x00' WHERE id = $1`, sc.writer.Id)
	sc.check(sc.first.Id)
	sc.check(sc.second.Id)
	sc.wantEmails("its vaults first")
	sc.work(false)
	sc.wantEmails("its own", "failing: Vault writer")
	if _, err := kvconn.ResealSecrets(t.Context(), h.pool, h.keys, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE key_vault_connections SET client_secret_ciphertext = $2 WHERE id = $1`, sc.writer.Id, sealed)
	sc.pass(vaulthealth.RecheckFailingEvery)
	sc.work(true)
	sc.wantEmails("it decrypts", "works again: Vault writer")
	if n := h.count(`SELECT count(*) FROM key_vault_connections WHERE id = $1 AND client_secret_unreadable_at IS NULL`, sc.writer.Id); n != 1 {
		t.Error("it's still marked")
	}
	if due, err := h.keyVaultConnections.Due(t.Context()); err != nil || len(due) != 0 {
		t.Errorf("due %v, %v", due, err)
	}
}

// TestHealthEmailExpired covers D6: an expired client secret sends Expired as it
// always did, and then that the connection is failing, and that it works again.
func TestHealthEmailExpired(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	sc.h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id, end_at, failing_since) VALUES ($1, 'key_vault', $2, now() - interval '1 minute', now())
		ON CONFLICT DO NOTHING`, sc.orgID, sc.writer.Id)
	sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemSecretExpired)
	sc.check(sc.first.Id)
	sc.work(false)
	sc.wantEmails("expired", "failing: Vault writer")
	sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.saveWriter("new")
	sc.work(true)
	sc.wantEmails("saved", "works again: Vault writer")
}

// TestHealthEmailOnce covers many at once, in several processes: a change of
// state sends one email.
func TestHealthEmailOnce(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	h.keyVaults.CheckTimeout = azure.RequestTimeout
	other := keyvaults.New(dbtest.OtherProcess(t, h.pool), h.keys, h.keyVault, h.jobs, nil, slog.New(slog.DiscardHandler))
	otherConnections := kvconn.New(dbtest.OtherProcess(t, h.pool), h.keys, h.keyVault, h.jobs, slog.New(slog.DiscardHandler))
	at := time.Now().Add(time.Hour)
	// Each manual test is of another process, past its rate limit.
	all := func() {
		t.Helper()
		var wg sync.WaitGroup
		errs := make(chan error, 100)
		run := func(do func() error) {
			wg.Go(func() {
				if err := do(); err != nil {
					errs <- err
				}
			})
		}
		at = at.Add(time.Hour)
		m := h.membership("contoso", sc.avery)
		for range 4 {
			run(func() error { return h.keyVaults.CheckVault(t.Context(), sc.vault.Id, false) })
			run(func() error { return other.CheckVault(t.Context(), sc.vault.Id, false) })
			run(func() error { return h.keyVaultConnections.Check(t.Context(), sc.writer.Id, false) })
			run(func() error { return otherConnections.Check(t.Context(), sc.writer.Id, false) })
			tester := keyvaults.New(h.pool, h.keys, h.keyVault, h.jobs, nil, slog.New(slog.DiscardHandler))
			run(func() error { _, err := tester.Test(t.Context(), m, sc.vault.Id); return err })
			connTester := kvconn.New(h.pool, h.keys, h.keyVault, h.jobs, slog.New(slog.DiscardHandler))
			run(func() error { _, err := connTester.Test(t.Context(), m, sc.writer.Id); return err })
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Error(err)
		}
	}
	both := func(what, kind string) {
		t.Helper()
		got := sc.emails()
		var says []string
		for _, e := range got {
			says = append(says, e.String())
		}
		slices.Sort(says)
		if want := []string{kind + ": Payments production", kind + ": Vault writer"}; !slices.Equal(says, want) {
			t.Errorf("%s: %q, want %q", what, says, want)
		}
	}
	sc.failURI(testVault, azure.KeyVaultForbidden)
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
	all()
	both("failing", "failing")
	sc.failURI(testVault, "")
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	all()
	both("works again", "works again")
}

// waitingRecorder records as another does, once wait returns.
type waitingRecorder struct {
	kvconn.Recorder
	wait func()
}

func (r waitingRecorder) Record(ctx context.Context, tx pgx.Tx, org uuid.UUID, e notify.Event) (uuid.UUID, error) {
	r.wait()
	return r.Recorder.Record(ctx, tx, org, e)
}

// TestHealthEmailOnceOfTwoWorkers covers a worker's check that's stored while
// another's, which found the same, is about to record its email: it waits for it,
// and sends none.
func TestHealthEmailOnceOfTwoWorkers(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	log := slog.New(slog.DiscardHandler)
	pool := dbtest.OtherProcess(t, h.pool)
	others := map[string]func(context.Context, uuid.UUID, bool) error{
		"Payments production": keyvaults.New(pool, h.keys, h.keyVault, h.jobs, nil, log).CheckVault,
		"Vault writer":        kvconn.New(pool, h.keys, h.keyVault, h.jobs, log).Check,
	}
	vaults, connections := h.keyVaults.Email.Recorder, h.keyVaultConnections.Email.Recorder
	for _, email := range []string{"failing", "works again"} {
		if email == "failing" {
			sc.failURI(testVault, azure.KeyVaultForbidden)
			h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
		} else {
			sc.failURI(testVault, "")
			h.keyVault.RejectConnection(sc.writer.ClientId, "")
		}
		for name, check := range map[string]func(context.Context, uuid.UUID, bool) error{"Payments production": h.keyVaults.CheckVault, "Vault writer": h.keyVaultConnections.Check} {
			id := sc.vault.Id
			if name == "Vault writer" {
				id = sc.writer.Id
			}
			second := make(chan error, 1)
			wait := func() {
				go func() { second <- others[name](t.Context(), id, false) }()
				sc.waitForLock(dbtest.OtherProcess(t, h.pool))
			}
			h.keyVaults.Email.Recorder, h.keyVaultConnections.Email.Recorder = waitingRecorder{vaults, wait}, waitingRecorder{connections, wait}
			if err := check(t.Context(), id, false); err != nil {
				t.Fatal(err)
			}
			if err := <-second; err != nil {
				t.Error(err)
			}
			h.keyVaults.Email.Recorder, h.keyVaultConnections.Email.Recorder = vaults, connections
			sc.wantEmails(email, email+": "+name)
		}
	}
}

// failingRecorder records as another does, and then fails, if it's told to.
type failingRecorder struct {
	kvconn.Recorder
	err error
}

func (r failingRecorder) Record(ctx context.Context, tx pgx.Tx, org uuid.UUID, e notify.Event) (uuid.UUID, error) {
	id, err := r.Recorder.Record(ctx, tx, org, e)
	if err != nil {
		return id, err
	}
	return id, r.err
}

// TestHealthEmailIsTheCheck covers an email that can't be recorded: the check
// isn't either, so the next one sends it; and one that a check that's superseded
// would have sent.
func TestHealthEmailIsTheCheck(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	broken := errors.New("broken")
	fails := func(vaults, connections kvconn.Recorder) {
		h.keyVaults.Email.Recorder, h.keyVaultConnections.Email.Recorder = vaults, connections
	}
	vaults, connections := h.keyVaults.Email.Recorder, h.keyVaultConnections.Email.Recorder
	for _, what := range []struct {
		email  string
		reject azure.KeyVaultProblem
		token  azure.ConnectionProblem
	}{{"failing", azure.KeyVaultForbidden, azure.ProblemAppNotFound}, {"works again", "", ""}} {
		sc.failURI(testVault, what.reject)
		h.keyVault.RejectConnection(sc.writer.ClientId, what.token)
		before := h.orgState(t, sc.orgID)
		fails(failingRecorder{vaults, broken}, failingRecorder{connections, broken})
		if err := h.keyVaults.CheckVault(t.Context(), sc.vault.Id, false); !errors.Is(err, broken) {
			t.Errorf("%s: %v", what.email, err)
		}
		if err := h.keyVaultConnections.Check(t.Context(), sc.writer.Id, false); !errors.Is(err, broken) {
			t.Errorf("%s: %v", what.email, err)
		}
		if after := h.orgState(t, sc.orgID); after != before {
			t.Errorf("%s, rolled back, changed\n%s\nto\n%s", what.email, before, after)
		}
		sc.wantEmails("rolled back")
		fails(vaults, connections)
		sc.check(sc.vault.Id)
		sc.checkWriter()
		sc.wantEmails(what.email, what.email+": Payments production", what.email+": Vault writer")
	}

	// A check that's superseded sends nothing, for what it found, and the one that
	// superseded it sends its own.
	sc.pass(2 * vaulthealth.QuietAfterRecovery)
	sc.failURI(testVault, azure.KeyVaultForbidden)
	// during runs do once, as the next check reaches the vault.
	during := func(do func()) {
		h.hooks.beforeCheck = func(context.Context) {
			h.hooks.beforeCheck = nil
			do()
		}
	}
	during(func() {
		sc.failURI(testVault, "")
		sc.test(sc.vault.Id)
		sc.failURI(testVault, azure.KeyVaultForbidden)
	})
	sc.check(sc.vault.Id)
	sc.wantEmails("superseded by one that passed")
	during(func() { sc.test(sc.vault.Id) })
	sc.check(sc.vault.Id)
	sc.wantEmails("superseded by one that failed", "failing: Payments production")
}

// TestHealthEmailLocks covers a check that's recorded while an Organization admin
// changes the vault, or the connection: it waits before it locks either, so the
// two never deadlock.
func TestHealthEmailLocks(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	ctx := t.Context()
	sc.failURI(testVault, azure.KeyVaultForbidden)
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
	for what, check := range map[string]struct {
		lock string
		id   uuid.UUID
		run  func(context.Context, uuid.UUID, bool) error
	}{
		"a vault":      {`SELECT 1 FROM registered_vaults WHERE id = $1 FOR UPDATE`, sc.vault.Id, h.keyVaults.CheckVault},
		"a connection": {`SELECT 1 FROM key_vault_connections WHERE id = $1 FOR UPDATE`, sc.writer.Id, h.keyVaultConnections.Check},
	} {
		other := dbtest.OtherProcess(t, h.pool)
		tx, err := other.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT 1 FROM organizations WHERE id = $1 FOR UPDATE`, sc.orgID); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- check.run(ctx, check.id, false) }()
		sc.waitForLock(other)
		if _, err := tx.Exec(ctx, check.lock, check.id); err != nil {
			t.Errorf("%s: %v", what, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Errorf("%s: %v", what, err)
		}
		if err := <-done; err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	if got := sc.emails(); len(got) != 2 {
		t.Errorf("emails %v", got)
	}
}

// TestHealthEmailMailDown covers an Organization whose Mail connection is gone, or
// refused: what it can't send is recorded, and nothing is checked or recorded over
// and over for it.
func TestHealthEmailMailDown(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	h.exec(`DELETE FROM mail_connections`)
	sc.failURI(testVault, azure.KeyVaultForbidden)
	sc.check(sc.vault.Id)
	sc.wantEmails("no Mail connection", "failing: Payments production")
	for range 2 {
		h.deliverAll()
	}
	var status, lastError string
	if err := h.pool.QueryRow(t.Context(), `SELECT d.status, d.last_error FROM notification_deliveries d JOIN notification_events e ON e.id = d.event_id WHERE e.kind = 'check_failing'`).Scan(&status, &lastError); err != nil {
		t.Fatal(err)
	}
	if status != notify.StatusFailed || !strings.Contains(lastError, "no Mail connection") {
		t.Errorf("%s: %s", status, lastError)
	}
	jobs := h.count(`SELECT count(*) FROM river_job`)
	for range 3 {
		sc.pass(vaulthealth.RecheckFailingEvery)
		sc.check(sc.vault.Id)
	}
	sc.wantEmails("hours later")
	if n := h.count(`SELECT count(*) FROM river_job`); n != jobs {
		t.Errorf("%d jobs, then %d", jobs, n)
	}
	sc.failURI(testVault, "")
	sc.check(sc.vault.Id)
	sc.wantEmails("works again", "works again: Payments production")
}

// TestHealthEmailsSayNoSecrets covers what the emails, and the page that lists
// them, hold: words of Lookout's own, never what Azure answered.
func TestHealthEmailsSayNoSecrets(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	for _, p := range []azure.KeyVaultProblem{azure.KeyVaultForbidden, azure.KeyVaultFailed} {
		h.keyVault.FailVault(vaultURI(t, testVault).Name, p)
		sc.check(sc.vault.Id)
		sc.pass(vaulthealth.RetryAfterFailure)
	}
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemInvalidSecret)
	sc.checkWriter()
	got := sc.wantEmails("failing", "failing: Payments production", "failing: Vault writer")
	for _, e := range got {
		for _, never := range []string{vaultWriterSecret, contosoSeed.ClientSecret, "AADSTS", "HTTP", "fake"} {
			if strings.Contains(e.raw, never) {
				t.Errorf("%s holds %q: %s", e, never, e.raw)
			}
		}
	}
	if got[0].Advice == "" || !strings.HasPrefix(got[1].Advice, "Check that what was saved") {
		t.Errorf("advice %q, %q", got[0].Advice, got[1].Advice)
	}
}

// TestHealthEmailUpgrade covers what was failing before these emails, and a
// worker and an api from before them at work beside this one.
func TestHealthEmailUpgrade(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	h := sc.h
	// Failing as the older schema stored it.
	sc.failURI(testVault, azure.KeyVaultForbidden)
	h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemAppNotFound)
	const old = `clock_timestamp() - interval '2 days'`
	h.exec(`UPDATE registered_vaults SET last_tested_at = `+old+`, last_test_problem = 'forbidden', first_failure_at = `+old+`, failing_since = `+old+` WHERE id = $1`, sc.vault.Id)
	h.exec(`UPDATE registered_vaults SET last_tested_at = `+old+`, last_test_problem = 'connection', first_failure_at = `+old+`, failing_since = `+old+` WHERE id = $1`, sc.first.Id)
	h.exec(`UPDATE key_vault_connections SET last_checked_at = `+old+`, last_check_problem = 'app_not_found', first_failure_at = `+old+`, failing_since = `+old+` WHERE id = $1`, sc.writer.Id)
	sc.check(sc.first.Id)
	sc.wantEmails("the folded vault first")
	sc.work(false)
	var since time.Time
	if err := h.pool.QueryRow(t.Context(), `SELECT failing_since FROM registered_vaults WHERE id = $1`, sc.vault.Id).Scan(&since); err != nil {
		t.Fatal(err)
	}
	got := sc.emails()
	var says []string
	for _, e := range got {
		says = append(says, e.String())
		if e.Name == "Payments production" && !e.FailingSince.Equal(since) {
			t.Errorf("since %s, want %s", e.FailingSince, since)
		}
	}
	slices.Sort(says)
	if want := []string{"failing: Payments production", "failing: Vault writer"}; !slices.Equal(says, want) {
		t.Errorf("%q, want %q", says, want)
	}
	sc.pass(time.Hour)
	sc.work(true)
	sc.wantEmails("an hour later")

	// An older worker's check passes: it says nothing, and this one's says when.
	sc.failURI(testVault, "")
	h.exec(`UPDATE registered_vaults SET last_tested_at = clock_timestamp(), last_test_problem = NULL, first_failure_at = NULL, failing_since = NULL WHERE id = $1`, sc.vault.Id)
	worked := sc.vaultDetail(sc.vault.Id).Vault.LastTest.TestedAt
	sc.wantEmails("by the older worker")
	sc.check(sc.vault.Id)
	if e := sc.wantEmails("by this one", "works again: Payments production")[0]; !e.recoveredAt.Equal(worked) || e.Summary != "" || e.Verdict != "Checks pass again" {
		t.Errorf("%s, want since %s", e.raw, worked)
	}
	// Older ones' that fail, and then pass, say nothing either way.
	sc.pass(2 * vaulthealth.QuietAfterRecovery)
	h.exec(`UPDATE registered_vaults SET last_tested_at = clock_timestamp(), last_test_problem = 'forbidden', first_failure_at = clock_timestamp(), failing_since = clock_timestamp() WHERE id = $1`, sc.vault.Id)
	sc.check(sc.vault.Id)
	sc.wantEmails("one that works again before it was emailed")

	// One that got no token as an older schema stored it, whose connection has been
	// found to work since: it has waited already.
	h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.checkWriter()
	sc.work(true)
	sc.emails()
	sc.failURI(secondVault, azure.KeyVaultConnection)
	h.exec(`UPDATE key_vault_connections SET working_since = 'epoch', client_secret_set_at = ` + old + ` - interval '1 day'`)
	h.exec(`UPDATE registered_vaults SET last_tested_at = `+old+`, last_test_problem = 'connection', first_failure_at = `+old+`, failing_since = `+old+`,
		connection_check_asked_at = NULL, last_test_no_token = NULL, failing_own = NULL WHERE id = $1`, sc.second.Id)
	sc.check(sc.second.Id)
	sc.wantEmails("got no token before", "failing: Second")
	// And one that meets a blip of its own, which that wasn't.
	sc.failURI(firstVault, azure.KeyVaultUnreachable)
	h.exec(`UPDATE registered_vaults SET last_tested_at = `+old+`, last_test_problem = 'connection', first_failure_at = `+old+`, failing_since = `+old+`,
		connection_check_asked_at = NULL, last_test_no_token = NULL, failing_own = NULL WHERE id = $1`, sc.first.Id)
	sc.check(sc.first.Id)
	sc.wantHealth("a blip", sc.first.Id, api.VaultHealthRetrying)
	sc.wantEmails("a blip")

	// Down and up.
	before := h.columns()
	h.migrateTo(healthEmailsMigration - 1)
	down := h.columns()
	for _, c := range []string{"registered_vaults.failing_notified_at", "registered_vaults.notified_failing_since", "registered_vaults.recovered_notified_at",
		"registered_vaults.connection_check_asked_at", "registered_vaults.last_test_no_token", "registered_vaults.failing_own", "key_vault_connections.working_since", "entra_tenants.sync_working_since", "key_vault_connections.failing_notified_at", "key_vault_connections.notified_failing_since", "key_vault_connections.recovered_notified_at"} {
		if !slices.Contains(before, c) || slices.Contains(down, c) {
			t.Errorf("%s: before %t, down %t", c, slices.Contains(before, c), slices.Contains(down, c))
		}
	}
	h.migrateToLatest()
	if after := h.columns(); !slices.Equal(after, before) {
		t.Errorf("columns\n%v\nwant\n%v", after, before)
	}
}

// healthEmailsMigration is the migration that adds health emails.
const healthEmailsMigration = 50
