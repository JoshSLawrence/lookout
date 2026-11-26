package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// attentionScene is a healthScene whose Overview is as of now, and what each
// vault and connection of it is, as its checks found.
type attentionScene struct {
	*healthScene
	sum *summaryScene
}

func newAttentionScene(t *testing.T) *attentionScene {
	t.Helper()
	sc := newHealthScene(t)
	a := &attentionScene{healthScene: sc, sum: &summaryScene{bindingsOrg: sc.bindingsOrg, now: nowMicro()}}
	sc.h.entra.Now = func() time.Time { return a.sum.now }
	t.Cleanup(func() { sc.h.entra.Now = time.Now })
	return a
}

// reset makes everything healthy, and takes the Entra connection's and the
// self-rotations' own problems away.
func (a *attentionScene) reset() {
	a.h.t.Helper()
	a.h.exec(`UPDATE registered_vaults SET last_tested_at = now(), last_test_problem = NULL, first_failure_at = NULL, failing_since = NULL`)
	a.h.exec(`UPDATE key_vault_connections SET last_checked_at = now(), last_check_problem = NULL, first_failure_at = NULL, failing_since = NULL,
		client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL`)
	a.h.exec(`UPDATE entra_tenants SET last_sync_error = NULL, last_sync_error_at = NULL, client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL,
		last_sync_problem = NULL, first_sync_failure_at = NULL, sync_failing_since = NULL,
		key_vault_checked_at = NULL, key_vault_problem = NULL, key_vault_first_failure_at = NULL, key_vault_failing_since = NULL`)
	a.h.exec(`DELETE FROM connection_self_rotations`)
}

// failVault makes the vault failing with a problem since so long ago.
func (a *attentionScene) failVault(id uuid.UUID, problem string, ago time.Duration) {
	a.h.t.Helper()
	a.h.exec(`UPDATE registered_vaults SET last_tested_at = $2, last_test_problem = $3, failing_since = $4 WHERE id = $1`, id, a.sum.now, problem, a.sum.now.Add(-ago))
}

func (a *attentionScene) failWriter(problem string, ago time.Duration) {
	a.h.t.Helper()
	a.h.exec(`UPDATE key_vault_connections SET last_checked_at = $2, last_check_problem = $3, failing_since = $4 WHERE id = $1`, a.writer.Id, a.sum.now, problem, a.sum.now.Add(-ago))
}

// forgetDigestSends lets the next digests be sent: an Account may send only so
// many in an hour, and the audit log, which counts them, is append-only.
func (a *attentionScene) forgetDigestSends() {
	a.h.t.Helper()
	ctx := a.h.t.Context()
	if err := pgx.BeginFunc(ctx, a.h.db.Owner, func(tx pgx.Tx) error {
		for _, stmt := range []string{
			`ALTER TABLE audit_entries DISABLE TRIGGER audit_entries_no_update_or_delete`,
			`UPDATE audit_entries SET created_at = created_at - interval '61 minutes' WHERE action = 'organization_digest.sent'`,
			`ALTER TABLE audit_entries ENABLE TRIGGER audit_entries_no_update_or_delete`,
		} {
			if _, err := tx.Exec(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		a.h.t.Fatal(err)
	}
}

// TestVaultHealthNeedsAttention covers what's listed of failing vaults and
// connections, and that the Overview, an Organization admin's Organization
// digest and its Admin version agree: one entry for each cause, for Organization
// admins alone.
func TestVaultHealthNeedsAttention(t *testing.T) {
	parallel(t)
	a := newAttentionScene(t)
	h := a.h
	const (
		unreachable = "Checks failing (unreachable): Payments production (Registered vault)"
		first       = "Checks failing (no token): First (Registered vault)"
		second      = "Checks failing (no token): Second (Registered vault)"
		writer      = "Checks failing: Vault writer (Key Vault connection)"
	)
	// The digest's lines about connections and vaults.
	digest := func(b *browser) (notify.DigestData, []string) {
		t.Helper()
		a.forgetDigestSends()
		wantStatus(t, h.sendOrganizationDigest(b, api.Self), http.StatusOK)
		d := h.lastDigest(notify.KindOrganizationDigest)
		return d, slices.DeleteFunc(attentionOf(d), func(s string) bool {
			return !strings.Contains(s, "Registered vault") && !strings.Contains(s, "connection)")
		})
	}
	failRotation := func() {
		h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id, failing_since) VALUES ($1, 'key_vault', $2, $3)`,
			a.orgID, a.writer.Id, a.sum.now.Add(-time.Hour))
	}
	expire := `INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id, end_at) VALUES (@org, 'key_vault', @writer, @past)`
	for _, tc := range []struct {
		what string
		set  func()
		want []string
	}{
		{"nothing wrong", func() {}, nil},
		{"a blip", func() {
			h.exec(`UPDATE registered_vaults SET last_test_problem = 'unreachable' WHERE id = $1`, a.vault.Id)
			h.exec(`UPDATE key_vault_connections SET last_check_problem = 'unreachable' WHERE id = $1`, a.writer.Id)
		}, nil},
		{"a vault", func() { a.failVault(a.vault.Id, "unreachable", time.Hour) }, []string{unreachable}},
		{"each cause of a vault's", func() {
			a.failVault(a.vault.Id, "firewall", 3*time.Hour)
			a.failVault(a.first.Id, "forbidden", 2*time.Hour)
			a.failVault(a.second.Id, "wrong_tenant", time.Hour)
		}, []string{
			"Checks failing (firewall): Payments production (Registered vault)", "Checks failing (lacks permissions): First (Registered vault)",
			"Checks failing (wrong Entra tenant): Second (Registered vault)",
		}},
		{"a vault URI that isn't allowed, and something else", func() {
			a.failVault(a.vault.Id, "not_allowed", 2*time.Hour)
			a.failVault(a.first.Id, "failed", time.Hour)
		}, []string{"Checks failing (vault URI not allowed): Payments production (Registered vault)", "Checks failing: First (Registered vault)"}},
		{"a connection", func() { a.failWriter("invalid_secret", time.Hour) }, []string{writer}},
		{"a connection and its vaults that get no token", func() {
			a.failWriter("invalid_secret", time.Hour)
			a.failVault(a.first.Id, "connection", 2*time.Hour)
			a.failVault(a.second.Id, "client_secret_unreadable", 2*time.Hour)
		}, []string{writer}},
		{"and one with a reason of its own", func() {
			a.failWriter("invalid_secret", 3*time.Hour)
			a.failVault(a.first.Id, "connection", 2*time.Hour)
			a.failVault(a.second.Id, "forbidden", 2*time.Hour)
		}, []string{writer, "Checks failing (lacks permissions): Second (Registered vault)"}},
		{"vaults with no token of a connection that isn't failing", func() {
			a.failVault(a.first.Id, "connection", 2*time.Hour)
			a.failVault(a.second.Id, "connection", time.Hour)
		}, []string{first, second}},
		{"a connection whose client secret has expired", func() {
			a.failWriter("secret_expired", time.Hour)
			a.failVault(a.first.Id, "connection", 2*time.Hour)
			h.exec(expire, pgx.NamedArgs{"org": a.orgID, "writer": a.writer.Id, "past": a.sum.now.Add(-time.Minute)})
		}, []string{"Client secret expired: Vault writer (Key Vault connection)"}},
		{"one that has expired, before its own check finds it", func() {
			a.failVault(a.first.Id, "connection", 2*time.Hour)
			h.exec(expire, pgx.NamedArgs{"org": a.orgID, "writer": a.writer.Id, "past": a.sum.now.Add(-time.Minute)})
		}, []string{"Client secret expired: Vault writer (Key Vault connection)"}},
		{"one whose client secret is unreadable", func() {
			a.failWriter("client_secret_unreadable", time.Hour)
			a.failVault(a.first.Id, "client_secret_unreadable", 2*time.Hour)
			h.exec(`UPDATE key_vault_connections SET client_secret_unreadable_at = $2, client_secret_unreadable_reason = 'x' WHERE id = $1`, a.writer.Id, a.sum.now.Add(-time.Minute))
		}, []string{"Client secret unreadable: Vault writer (Key Vault connection)"}},
		{"one whose client secret is unreadable, before its own check finds it", func() {
			a.failVault(a.first.Id, "client_secret_unreadable", 2*time.Hour)
			h.exec(`UPDATE key_vault_connections SET client_secret_unreadable_at = $2, client_secret_unreadable_reason = 'x' WHERE id = $1`, a.writer.Id, a.sum.now.Add(-time.Minute))
		}, []string{"Client secret unreadable: Vault writer (Key Vault connection)"}},
		{"a connection whose self-rotation is failing", func() { failRotation() }, []string{"Self-rotation failing: Vault writer (Key Vault connection)"}},
		{"and its checks too", func() {
			a.failWriter("invalid_secret", time.Hour)
			failRotation()
		}, []string{writer}},
		{"another connection's checks", func() {
			a.failWriter("invalid_secret", time.Hour)
			h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, failing_since) VALUES ($1, 'entra', $2, $3)`, a.orgID, a.contoso, a.sum.now.Add(-2*time.Hour))
		}, []string{"Self-rotation failing: Contoso (Entra connection)", writer}},
		{"an Entra connection that could not sync, and can again", func() {
			a.failVault(a.vault.Id, "connection", 2*time.Hour)
			h.exec(`UPDATE entra_tenants SET last_sync_error = 'x', last_sync_error_at = $2, last_sync_succeeded_at = $2::timestamptz + interval '1 minute' WHERE tenant_id = $1`, a.contoso, a.sum.now.Add(-time.Hour))
		}, []string{"Checks failing (no token): Payments production (Registered vault)"}},
		{"an Entra connection that can't sync", func() {
			a.failVault(a.vault.Id, "connection", 2*time.Hour)
			h.exec(`UPDATE entra_tenants SET last_sync_error = 'x', last_sync_error_at = $2, last_sync_succeeded_at = $2::timestamptz - interval '1 day',
				last_sync_problem = 'invalid_secret', first_sync_failure_at = $2, sync_failing_since = $2 WHERE tenant_id = $1`, a.contoso, a.sum.now.Add(-time.Minute))
		}, []string{"Sync failing: Contoso (Entra connection)"}},
		// Its email isn't sent either, until it's failing (D12).
		{"an Entra connection whose last sync failed, a moment ago", func() {
			a.failVault(a.vault.Id, "connection", 2*time.Hour)
			h.exec(`UPDATE entra_tenants SET last_sync_error = 'x', last_sync_error_at = $2, last_sync_succeeded_at = $2::timestamptz - interval '1 day',
				last_sync_problem = 'unreachable', first_sync_failure_at = $2 WHERE tenant_id = $1`, a.contoso, a.sum.now.Add(-time.Minute))
		}, []string{"Checks failing (no token): Payments production (Registered vault)"}},
		{"an Entra connection that syncs, and gets no Key Vault token", func() {
			a.failVault(a.vault.Id, "connection", 2*time.Hour)
			h.exec(`UPDATE entra_tenants SET key_vault_checked_at = $2, key_vault_problem = 'consent_missing', key_vault_first_failure_at = $2,
				key_vault_failing_since = $2 WHERE tenant_id = $1`, a.contoso, a.sum.now.Add(-time.Minute))
		}, []string{"No Key Vault token: Contoso (Entra connection)"}},
		{"an Entra connection whose client secret is unreadable", func() {
			a.failVault(a.vault.Id, "client_secret_unreadable", 2*time.Hour)
			h.exec(`UPDATE entra_tenants SET client_secret_unreadable_at = $2, client_secret_unreadable_reason = 'x' WHERE tenant_id = $1`, a.contoso, a.sum.now.Add(-time.Minute))
		}, []string{"Client secret unreadable: Contoso (Entra connection)"}},
		{"an Entra connection whose client secret has expired", func() {
			a.failVault(a.vault.Id, "connection", 2*time.Hour)
			h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, end_at) VALUES ($1, 'entra', $2, $3)`, a.orgID, a.contoso, a.sum.now.Add(-time.Minute))
		}, []string{"Client secret expired: Contoso (Entra connection)"}},
		{"an Entra connection that syncs, whose Key Vault token is refused", func() { a.failVault(a.vault.Id, "connection", 2*time.Hour) },
			[]string{"Checks failing (no token): Payments production (Registered vault)"}},
		{"a vault that was failing with another client ID", func() {
			a.failVault(a.vault.Id, "forbidden", time.Hour)
			h.exec(`UPDATE registered_vaults SET last_tested_client_id = gen_random_uuid() WHERE id = $1`, a.vault.Id)
		}, nil},
		{"a vault whose test an older api passed", func() {
			h.exec(`UPDATE registered_vaults SET last_test_problem = NULL, failing_since = now(), last_tested_client_id = $2 WHERE id = $1`, a.vault.Id, contosoSeed.ClientID)
		}, nil},
	} {
		a.reset()
		h.exec(`UPDATE registered_vaults SET last_tested_client_id = $2 WHERE id = $1`, a.vault.Id, contosoSeed.ClientID)
		tc.set()
		d, got := digest(a.avery)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: Avery's digest has\n%q\nwant\n%q", tc.what, got, tc.want)
		}
		for _, it := range d.Attention.Items {
			if strings.HasPrefix(it.What, "Checks failing") && (!it.Danger || it.AtIs != notify.AttentionSince) {
				t.Errorf("%s: %+v", tc.what, it)
			}
		}
		counts, _ := a.sum.connectionsOf(a.avery, "contoso", "")
		a.sum.wantConnectionParity(tc.what, counts)
		// Two Entra connections, a Mail connection, a Key Vault connection and
		// three vaults.
		if counts.Total != 7 || counts.WithProblems != len(tc.want) {
			t.Errorf("%s: the Overview counts %d of %d, want %d of 7", tc.what, counts.WithProblems, counts.Total, len(tc.want))
		}
		// Nobody else hears of it.
		for _, b := range []*browser{a.blake, a.dana} {
			if c, _ := a.sum.connectionsOf(b, "contoso", ""); c != nil {
				t.Errorf("%s: a member's Overview has %+v", tc.what, c)
			}
		}
		if _, got := digest(a.dana); len(got) != 0 {
			t.Errorf("%s: a member's digest has %q", tc.what, got)
		}
	}

	// What the first problem links to, and says.
	a.reset()
	h.exec(`UPDATE registered_vaults SET last_tested_client_id = $2 WHERE id = $1`, a.vault.Id, contosoSeed.ClientID)
	a.failVault(a.vault.Id, "unreachable", time.Hour)
	a.failWriter("invalid_secret", 2*time.Hour)
	counts, _ := a.sum.connectionsOf(a.avery, "contoso", "")
	if f := counts.First; f.Connection != api.KeyVault || f.Problem != api.ConnectionAttentionProblemCheckFailing || *f.CheckProblem != "invalid_secret" ||
		f.VaultCount == nil || *f.VaultCount != 2 || counts.KeyVaultWithProblems != 1 || counts.VaultsWithProblems != 1 {
		t.Errorf("%+v, first %+v", counts, f)
	}
	a.failWriter("invalid_secret", time.Minute)
	counts, _ = a.sum.connectionsOf(a.avery, "contoso", "")
	if f := counts.First; f.Connection != api.Vault || f.Name != "Payments production" || *f.RegisteredVaultId != a.vault.Id || f.TenantId != nil || f.VaultCount != nil {
		t.Errorf("first %+v", f)
	}
	d, _ := digest(a.avery)
	for _, it := range d.Attention.Items {
		want := map[string]string{
			"Payments production": h.base + "/o/contoso/key-vaults/" + a.vault.Id.String(),
			"Vault writer":        h.base + "/o/contoso/key-vaults/connections#" + a.writer.Id.String(),
		}[it.Name]
		if want != "" && it.URL != want {
			t.Errorf("%s links to %s, want %s", it.Name, it.URL, want)
		}
	}

	// Another Organization's isn't this one's.
	h.createOrg(a.avery, "Northwind", "northwind")
	north, _ := a.sum.connectionsOf(a.avery, "northwind", "")
	if north == nil || north.Total != 0 || north.WithProblems != 0 {
		t.Errorf("Northwind: %+v", north)
	}
}

// TestVaultHealthFillsTheDigest covers more failing vaults than the digest
// lists: it counts the rest, and links to them.
func TestVaultHealthFillsTheDigest(t *testing.T) {
	parallel(t)
	a := newAttentionScene(t)
	h := a.h
	h.exec(`INSERT INTO registered_vaults (organization_id, name, vault_uri, entra_tenant_id, last_tested_at, last_tested_client_id, last_test_problem, failing_since)
		SELECT $1, 'Many ' || n, 'https://many-' || n || '.vault.azure.net/', $2, now(), $3, 'forbidden', now() FROM generate_series(1, $4::integer) n`,
		a.orgID, a.contoso, contosoSeed.ClientID, notify.MaxAttentionItems+3)
	wantStatus(t, h.sendOrganizationDigest(a.avery, api.Self), http.StatusOK)
	d := h.lastDigest(notify.KindOrganizationDigest).Attention
	if len(d.Items) != notify.MaxAttentionItems || d.More < 3 {
		t.Fatalf("%d items and %d more", len(d.Items), d.More)
	}
	link, label := d.MoreURL, d.MoreLabel
	if d.AlsoURL != "" {
		link, label = d.AlsoURL, d.AlsoLabel
	}
	if link != h.base+"/o/contoso/key-vaults" || !strings.Contains(label, "Key Vaults") {
		t.Errorf("links to %s, %q", link, label)
	}
}
