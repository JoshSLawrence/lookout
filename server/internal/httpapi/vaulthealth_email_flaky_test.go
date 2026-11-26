package httpapi_test

import (
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// First is truly unreachable (its vault was deleted) for three days. Entra
// is flaky for its Key Vault connection: every other check of First gets no token.
// The connection's own checks alternate too, so it's never Failing. Requirement:
// a real, lasting own problem is emailed, and shows Failing.
func TestHealthEmailThroughAlternatingTokens(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	sc.work(false)
	sc.emails()
	sc.failURI(firstVault, azure.KeyVaultUnreachable)
	failingAt, emailedAt := time.Duration(-1), time.Duration(-1)
	var now time.Duration
	for i := 0; now < 72*time.Hour; i++ {
		sc.pass(10 * time.Minute)
		now += 10 * time.Minute
		if i%2 == 1 {
			sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemUnreachable)
		} else {
			sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
		}
		sc.check(sc.first.Id)
		// What it queues, the connection's check, runs as Entra is then.
		for _, id := range sc.queued() {
			if id == sc.writer.Id.String() {
				sc.checkWriter()
			}
		}
		for _, e := range sc.emails() {
			t.Logf("%s: EMAIL %s: %s", now, e, e.Summary)
			if e.Name == "First" && emailedAt < 0 {
				emailedAt = now
			}
		}
		if v := sc.vaultDetail(sc.first.Id).Vault; v.Health == api.VaultHealthFailing && failingAt < 0 {
			failingAt = now
		}
	}
	v := sc.vaultDetail(sc.first.Id).Vault
	c := sc.keyVaultConnection(sc.writer.Id)
	t.Logf("after 72h: First %s (first Failing at %s), connection %s, First first emailed at %s", v.Health, failingAt, c.Health, emailedAt)
	if emailedAt < 0 || failingAt < 0 {
		t.Errorf("First unreachable for 72h: first shown Failing at %s, first emailed at %s (negative: never)", failingAt, emailedAt)
	}
}

// First is unreachable, Failing and emailed. Its connection's client secret
// expires and is fixed an hour later. First is still unreachable throughout.
// Requirement: no flapping of the pill or the Overview; one Failing email.
func TestHealthEmailOfOwnBlipsAfterAnOutage(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	sc.work(false)
	sc.emails()
	sc.failURI(firstVault, azure.KeyVaultUnreachable)
	sc.check(sc.first.Id)
	sc.pass(11 * time.Minute)
	sc.check(sc.first.Id)
	sc.wantEmails("unreachable 11 min", "failing: First")
	before := sc.wantHealth("unreachable", sc.first.Id, api.VaultHealthFailing)
	sc.pass(time.Hour)
	sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemSecretExpired)
	sc.check(sc.first.Id)
	sc.work(false)
	sc.wantEmails("connection expired", "failing: Vault writer")
	sc.wantHealth("no token", sc.first.Id, api.VaultHealthFailing)
	sc.pass(time.Hour)
	sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.saveWriter("new-secret")
	sc.work(false)
	sc.emails()
	after := sc.vaultDetail(sc.first.Id).Vault
	t.Logf("before: %s since %v; after fix: %s since %v", before.Health, before.FailingSince, after.Health, after.FailingSince)
	if after.Health != api.VaultHealthFailing {
		t.Errorf("First, unreachable all along, is %s once its connection works again (was Failing since %v)", after.Health, before.FailingSince)
	}
}

// forbidden, Definite, alternating with no token: emailed promptly.
func TestHealthEmailOfOwnCauseThroughNoToken(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	sc.work(false)
	sc.emails()
	sc.failURI(firstVault, azure.KeyVaultForbidden)
	sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemUnreachable)
	sc.check(sc.first.Id)
	sc.wantEmails("no token first")
	sc.pass(10 * time.Minute)
	sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.check(sc.first.Id)
	sc.wantEmails("then forbidden", "failing: First")
}

// First's vault was deleted (unreachable, its own problem, for good). Entra
// is flaky for the Key Vault connection: up for `up`, then down for `down`, over
// and over. The worker runs everything that's due, and what that queues, every
// 5 minutes. Requirement: First is emailed, and shows Failing, within a day or so.
func TestHealthEmailThroughFlakyEntra(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		up, down time.Duration
	}{
		{"10m up, 10m down", 10 * time.Minute, 10 * time.Minute},
		{"50m up, 10m down", 50 * time.Minute, 10 * time.Minute},
		{"5h50m up, 10m down", 5*time.Hour + 50*time.Minute, 10 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parallel(t)
			sc := newEmailScene(t)
			sc.work(false)
			sc.emails()
			sc.failURI(firstVault, azure.KeyVaultUnreachable)
			const step = 5 * time.Minute
			emailedAt := time.Duration(-1)
			flips, last := 0, api.VaultHealth("")
			counts := map[string]int{}
			for now := step; now <= 72*time.Hour; now += step {
				sc.pass(step)
				down := now%(tc.up+tc.down) >= tc.up
				if down {
					sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemUnreachable)
				} else {
					sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
				}
				sc.work(false)
				for _, e := range sc.emails() {
					counts[e.String()]++
					if e.Name == "First" && e.kind == "check_failing" && emailedAt < 0 {
						emailedAt = now
					}
				}
				if h := sc.vaultDetail(sc.first.Id).Vault.Health; h != last {
					flips++
					last = h
				}
			}
			if emailedAt < 0 || emailedAt > 26*time.Hour {
				t.Errorf("%s: First, deleted, first emailed at %s (negative: never); emails %v", tc.name, emailedAt, counts)
			}
			// Retrying, then Failing, for good: as without its connection's.
			if flips > 3 {
				t.Errorf("%s: First's pill changed %d times in 72 hours", tc.name, flips)
			}
		})
	}
}

// As #252 has it: First has been unreachable, Failing and emailed, for 5 hours. An
// Organization admin saves a new client secret for its connection; Entra refuses
// it at random for a few minutes, and First's hourly check falls in them. Then
// Entra accepts it, and First is checked again: still unreachable. #252: "leaves a
// vault that's failing for a reason of its own failing since it was".
func TestHealthEmailOfOwnCauseAfterASave(t *testing.T) {
	parallel(t)
	sc := newEmailScene(t)
	sc.work(false)
	sc.failURI(firstVault, azure.KeyVaultUnreachable)
	sc.check(sc.first.Id)
	sc.pass(11 * time.Minute)
	sc.check(sc.first.Id)
	sc.pass(5 * time.Hour)
	sc.check(sc.first.Id)
	sc.wantEmails("unreachable", "failing: First")
	before := sc.wantHealth("unreachable 5h", sc.first.Id, api.VaultHealthFailing)
	sc.saveWriter("new-secret")
	sc.h.keyVault.RejectConnection(sc.writer.ClientId, azure.ProblemInvalidSecret)
	sc.pass(time.Minute)
	sc.check(sc.first.Id)
	mid := sc.wantHealth("in the window", sc.first.Id, api.VaultHealthFailing)
	sc.h.keyVault.RejectConnection(sc.writer.ClientId, "")
	sc.pass(time.Minute)
	sc.check(sc.first.Id)
	after := sc.vaultDetail(sc.first.Id).Vault
	t.Logf("before %s since %v; in the window %s since %v; after %s since %v", before.Health, before.FailingSince, mid.Health, mid.FailingSince, after.Health, after.FailingSince)
	if after.Health != api.VaultHealthFailing {
		t.Errorf("First, unreachable all along, is %s right after its connection's new client secret works", after.Health)
	}
}
