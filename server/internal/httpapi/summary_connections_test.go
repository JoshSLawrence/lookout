package httpapi_test

import (
	"bytes"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
)

// connectionsOf is the summary's connections as b reads it with query,
// asking for them, and the raw body.
func (sc *summaryScene) connectionsOf(b *browser, slug, query string) (*api.ConnectionCounts, []byte) {
	sc.h.t.Helper()
	res := sc.h.get(b.Client, "/api/v1/orgs/"+slug+"/app-registration-summary?includeConnections=true&"+query)
	wantStatus(sc.h.t, res, http.StatusOK)
	return decode[api.AppRegistrationSummary](sc.h.t, res).Connections, res.Body
}

// stopperRows is what ListConnectionAttention lists as of now, as an
// Organization admin's Organization digest does, and of that, the
// problems that stop a connection.
func (sc *summaryScene) stopperRows() (all, stoppers []dbq.ListConnectionAttentionRow) {
	t := sc.h.t
	t.Helper()
	all, err := dbq.New(sc.h.pool).ListConnectionAttention(t.Context(), dbq.ListConnectionAttentionParams{
		OrganizationID: sc.orgID, Now: sc.now, Until: sc.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range all {
		if r.Severity == entra.StopperSeverity {
			stoppers = append(stoppers, r)
		}
	}
	return all, stoppers
}

// wantConnectionParity checks that the Overview's connections are exactly
// the problems that stop a connection of those ListConnectionAttention
// lists, as of now: how many connections have one, whether the Mail
// connection is one, and the first problem.
func (sc *summaryScene) wantConnectionParity(what string, got *api.ConnectionCounts) {
	t := sc.h.t
	t.Helper()
	_, rows := sc.stopperRows()
	type key struct {
		connection string
		id         uuid.UUID
	}
	with, mail, keyVault, vaults := map[key]bool{}, false, 0, 0
	// Each connection and vault with a problem, once, by its first row:
	// the Overview links to each one's page.
	var objects []dbq.ListConnectionAttentionRow
	for _, r := range rows {
		k := key{connection: r.Connection}
		switch r.Connection {
		case "entra":
			k.id = *r.TenantID
		case "key_vault":
			k.id = *r.KeyVaultConnectionID
			if !with[k] {
				keyVault++
			}
		case "vault":
			k.id = *r.RegisteredVaultID
			vaults++
		}
		if !with[k] {
			objects = append(objects, r)
		}
		with[k], mail = true, mail || r.Connection == "mail"
	}
	if got != nil {
		var gotObjects []api.ConnectionAttention
		if got.Objects != nil {
			gotObjects = *got.Objects
		}
		if len(gotObjects) != len(objects) || (got.Objects != nil && len(objects) == 0) {
			t.Fatalf("%s: objects %+v, want one each of %+v", what, gotObjects, objects)
		}
		for i, r := range objects {
			o, name := gotObjects[i], r.Name
			if r.Connection == "mail" {
				name = ""
			}
			if string(o.Connection) != r.Connection || o.Name != name || string(o.Problem) != r.Problem || !o.At.Equal(r.At) ||
				!equalID(o.TenantId, r.TenantID, r.Connection == "entra") ||
				!equalID(o.KeyVaultConnectionId, r.KeyVaultConnectionID, r.Connection == "key_vault") ||
				!equalID(o.RegisteredVaultId, r.RegisteredVaultID, r.Connection == "vault") {
				t.Errorf("%s: object %d is %+v, want %+v", what, i, o, r)
			}
		}
	}
	if got == nil || got.WithProblems != len(with) || got.KeyVaultWithProblems != keyVault || got.VaultsWithProblems != vaults || got.MailHasProblems != mail || (got.First == nil) != (len(rows) == 0) {
		t.Fatalf("%s: connections %+v, want %d with problems (mail %t) from %+v", what, got, len(with), mail, rows)
	}
	if len(rows) > 0 {
		r := rows[0]
		if string(got.First.Connection) != r.Connection || string(got.First.Problem) != r.Problem || !got.First.At.Equal(r.At) ||
			(r.Connection == "entra") != (got.First.TenantId != nil) || (got.First.TenantId != nil && *got.First.TenantId != *r.TenantID) ||
			(r.Connection == "key_vault") != (got.First.KeyVaultConnectionId != nil) ||
			(got.First.KeyVaultConnectionId != nil && *got.First.KeyVaultConnectionId != *r.KeyVaultConnectionID) ||
			(r.Connection == "vault") != (got.First.RegisteredVaultId != nil) ||
			(got.First.RegisteredVaultId != nil && *got.First.RegisteredVaultId != *r.RegisteredVaultID) ||
			(r.Problem == "check_failing") != (got.First.CheckProblem != nil) ||
			(got.First.CheckProblem != nil && *got.First.CheckProblem != *r.CheckProblem) {
			t.Errorf("%s: first %+v, want %+v", what, *got.First, r)
		}
	}
}

// equalID is whether an object's ID is the row's, given only when want.
func equalID(got, row *uuid.UUID, want bool) bool {
	if !want {
		return got == nil
	}
	return got != nil && row != nil && *got == *row
}

// TestAppRegistrationSummaryConnections: an Organization admin's Overview
// asks for what stops the Organization's connections, and gets the
// problems its Organization digest lists as danger, as of now, the
// longest-standing first. An orphaned client secret on a connection's app
// registration isn't one. Nobody else gets them, whatever they ask, and
// another Organization's never show.
func TestAppRegistrationSummaryConnections(t *testing.T) {
	parallel(t)
	sc := newSummaryScene(t)
	o, h, now := sc.bindingsOrg, sc.h, sc.now
	var contosoName string
	if err := h.pool.QueryRow(t.Context(), `SELECT display_name FROM entra_tenants WHERE tenant_id = $1`, o.contoso).Scan(&contosoName); err != nil {
		t.Fatal(err)
	}

	// Two Entra connections, the Mail connection and two Key Vault
	// connections, none with a problem.
	writer := h.addKeyVaultConnection(o.avery, "Vault writer", o.contoso, o.export.AppId, "writer")
	h.addKeyVaultConnection(o.avery, "Another writer", o.contoso, uuid.New(), "another")
	got, _ := sc.connectionsOf(o.avery, "contoso", "")
	if got == nil || *got != (api.ConnectionCounts{Total: 5}) {
		t.Fatalf("with no problems: %+v", got)
	}
	sc.wantConnectionParity("with no problems", got)

	// Only when asked, for the whole Organization.
	for _, query := range []string{"", "includeConnections=false", "teamId=" + o.payments.Id.String() + "&includeConnections=true"} {
		res := h.get(o.avery.Client, "/api/v1/orgs/contoso/app-registration-summary?"+query)
		wantStatus(t, res, http.StatusOK)
		if bytes.Contains(res.Body, []byte(`"connections"`)) {
			t.Errorf("?%s: %s", query, res.Body)
		}
	}

	// Each problem the digest lists, set and then cleared again, of the
	// Contoso Entra tenant (tenant), its Entra connection's app
	// registration (app) or the Organization (org), at an hour before now,
	// where Lookout's clock is stopped.
	for _, tc := range []struct {
		name, set, clear string
		connection       api.ConnectionAttentionConnection
		problem          api.ConnectionAttentionProblem
		tenantName       string
	}{
		{
			// Since when it's failing, not when its last sync failed (D12).
			name: "an Entra tenant's syncs are failing",
			set: `UPDATE entra_tenants SET last_sync_error = 'Entra refused the token', last_sync_error_at = @at::timestamptz + interval '50 minutes',
				last_sync_succeeded_at = @at::timestamptz - interval '1 hour', last_sync_problem = 'unreachable',
				first_sync_failure_at = @at::timestamptz - interval '10 minutes', sync_failing_since = @at WHERE tenant_id = @tenant`,
			clear: `UPDATE entra_tenants SET last_sync_error = NULL, last_sync_error_at = NULL, last_sync_problem = NULL, first_sync_failure_at = NULL,
				sync_failing_since = NULL WHERE tenant_id = @tenant`,
			connection: api.ConnectionAttentionConnectionEntra, problem: api.ConnectionAttentionProblemSyncFailed, tenantName: contosoName,
		},
		{
			name: "an Entra connection that syncs gets no Key Vault token",
			set: `UPDATE entra_tenants SET key_vault_checked_at = @at, key_vault_problem = 'consent_missing', key_vault_first_failure_at = @at,
				key_vault_failing_since = @at WHERE tenant_id = @tenant`,
			clear: `UPDATE entra_tenants SET key_vault_checked_at = NULL, key_vault_problem = NULL, key_vault_first_failure_at = NULL,
				key_vault_failing_since = NULL WHERE tenant_id = @tenant`,
			connection: api.ConnectionAttentionConnectionEntra, problem: api.ConnectionAttentionProblemCheckFailing, tenantName: contosoName,
		},
		{
			name:       "an Entra connection's Write mode is Insufficient",
			set:        `UPDATE entra_tenants SET write_mode = 'insufficient', write_mode_checked_at = @at WHERE tenant_id = @tenant`,
			clear:      `UPDATE entra_tenants SET write_mode = 'tenant_wide' WHERE tenant_id = @tenant`,
			connection: api.ConnectionAttentionConnectionEntra, problem: api.ConnectionAttentionProblemWriteInsufficient, tenantName: contosoName,
		},
		{
			name: "an Entra connection's client secret is unreadable",
			set: `UPDATE entra_tenants SET client_secret_unreadable_at = @at, client_secret_unreadable_reason = 'unreadable'
				WHERE tenant_id = @tenant`,
			clear:      `UPDATE entra_tenants SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL WHERE tenant_id = @tenant`,
			connection: api.ConnectionAttentionConnectionEntra, problem: api.ConnectionAttentionProblemClientSecretUnreadable, tenantName: contosoName,
		},
		{
			name: "the Mail connection's client secret is unreadable",
			set: `UPDATE mail_connections SET client_secret_unreadable_at = @at, client_secret_unreadable_reason = 'unreadable'
				WHERE organization_id = @org`,
			clear:      `UPDATE mail_connections SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL WHERE organization_id = @org`,
			connection: api.ConnectionAttentionConnectionMail, problem: api.ConnectionAttentionProblemClientSecretUnreadable,
		},
		{
			name: "an Entra connection's self-rotation is failing",
			set: `INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, failing_since)
				VALUES (@org, 'entra', @tenant, @at)`,
			clear:      `DELETE FROM connection_self_rotations WHERE organization_id = @org`,
			connection: api.ConnectionAttentionConnectionEntra, problem: api.ConnectionAttentionProblemSelfRotationFailing, tenantName: contosoName,
		},
		{
			name: "the Mail connection's client secret has expired",
			set: `INSERT INTO connection_self_rotations (organization_id, connection, mail_organization_id, end_at)
				VALUES (@org, 'mail', @org, @at)`,
			clear:      `DELETE FROM connection_self_rotations WHERE organization_id = @org`,
			connection: api.ConnectionAttentionConnectionMail, problem: api.ConnectionAttentionProblemClientSecretExpired,
		},
		{
			name: "a Key Vault connection's client secret is unreadable",
			set: `UPDATE key_vault_connections SET client_secret_unreadable_at = @at, client_secret_unreadable_reason = 'unreadable'
				WHERE id = @writer`,
			clear:      `UPDATE key_vault_connections SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL WHERE id = @writer`,
			connection: api.ConnectionAttentionConnectionKeyVault, problem: api.ConnectionAttentionProblemClientSecretUnreadable,
		},
		{
			name: "a Key Vault connection's self-rotation is failing",
			set: `INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id, failing_since)
				VALUES (@org, 'key_vault', @writer, @at)`,
			clear:      `DELETE FROM connection_self_rotations WHERE organization_id = @org`,
			connection: api.ConnectionAttentionConnectionKeyVault, problem: api.ConnectionAttentionProblemSelfRotationFailing,
		},
		{
			name: "a Key Vault connection's client secret has expired",
			set: `INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id, end_at)
				VALUES (@org, 'key_vault', @writer, @at)`,
			clear:      `DELETE FROM connection_self_rotations WHERE organization_id = @org`,
			connection: api.ConnectionAttentionConnectionKeyVault, problem: api.ConnectionAttentionProblemClientSecretExpired,
		},
	} {
		// An hour ago: since then, or when the client secret expired.
		at := now.Add(-time.Hour)
		args := pgx.NamedArgs{"at": at, "tenant": o.contoso, "org": o.orgID, "writer": writer.Id}
		h.exec(tc.set, args)
		got, _ := sc.connectionsOf(o.avery, "contoso", "")
		mail, keyVault := tc.connection == api.ConnectionAttentionConnectionMail, tc.connection == api.ConnectionAttentionConnectionKeyVault
		name, keyVaults := tc.tenantName, 0
		if keyVault {
			name, keyVaults = "Vault writer", 1
		}
		if got == nil || got.Total != 5 || got.WithProblems != 1 || got.MailHasProblems != mail || got.KeyVaultWithProblems != keyVaults || got.First == nil ||
			got.First.Connection != tc.connection || got.First.Name != name || got.First.Problem != tc.problem || !got.First.At.Equal(at) ||
			(tc.connection == api.ConnectionAttentionConnectionEntra) != (got.First.TenantId != nil) || (got.First.TenantId != nil && *got.First.TenantId != o.contoso) ||
			keyVault != (got.First.KeyVaultConnectionId != nil) || (keyVault && *got.First.KeyVaultConnectionId != writer.Id) {
			t.Errorf("%s: %+v, want 1 of 5 with a problem (mail %t), first %s %q %s at %s", tc.name, got, mail, tc.connection, name, tc.problem, at)
		}
		sc.wantConnectionParity(tc.name, got)
		// Never for a member, even when asked.
		if got, body := sc.connectionsOf(o.dana, "contoso", ""); got != nil || bytes.Contains(body, []byte(`"connections"`)) {
			t.Errorf("%s: Dana, a member, gets %s", tc.name, body)
		}
		h.exec(tc.clear, args)
	}

	// One failed sync, or syncs that have failed for less than 10 minutes, as
	// when Entra is briefly unavailable, isn't a problem yet: nor is its email
	// sent (D12).
	h.exec(`UPDATE entra_tenants SET last_sync_error = 'x', last_sync_error_at = $2, last_sync_succeeded_at = $2::timestamptz - interval '9 minutes',
		last_sync_problem = 'unreachable', first_sync_failure_at = $2::timestamptz - interval '8 minutes' WHERE tenant_id = $1`, o.contoso, now.Add(-time.Minute))
	if got, _ := sc.connectionsOf(o.avery, "contoso", ""); got == nil || got.WithProblems != 0 || got.First != nil {
		t.Errorf("with syncs that have failed for 9 minutes: %+v", got)
	}
	h.exec(`UPDATE entra_tenants SET last_sync_error = NULL, last_sync_error_at = NULL, last_sync_problem = NULL, first_sync_failure_at = NULL
		WHERE tenant_id = $1`, o.contoso)

	// A client secret that only expires soon isn't a problem yet, though
	// the digest warns of it before its next one.
	h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, end_at) VALUES ($1, 'entra', $2, $3)`,
		o.orgID, o.contoso, now.Add(time.Hour))
	if got, _ := sc.connectionsOf(o.avery, "contoso", ""); got == nil || got.WithProblems != 0 || got.First != nil {
		t.Errorf("with a connection's client secret expiring in an hour: %+v", got)
	}

	// Orphaned client secrets on the connections' app registrations, the
	// Entra connection's, the Mail connection's and a Key Vault connection's,
	// though the digest lists them, stop none of them, as a self-rotation's
	// leftover under Report only doesn't: no problem, and nothing to call out.
	h.exec(`UPDATE mail_connections SET tenant_id = $2, client_id = $3 WHERE organization_id = $1`, o.orgID, o.contoso, o.payroll.AppId)
	for _, app := range []uuid.UUID{o.conn.Id, o.export.Id, o.payroll.Id} {
		h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id, found_at)
			SELECT app_registration_id, $2, key_id, $3 FROM client_secrets WHERE app_registration_id = $1`, app, o.orgID, now.Add(-24*time.Hour))
	}
	h.setOrphanHandling(o.avery, api.ReportOnly)
	all, _ := sc.stopperRows()
	orphans := make([]string, 0, len(all))
	for _, r := range all {
		orphans = append(orphans, fmt.Sprintf("%s %q: %s %s", r.Connection, r.Name, r.Problem, r.Subject))
	}
	slices.Sort(orphans)
	// Each once, though the Mail connection's app registration has two.
	want := []string{
		fmt.Sprintf("entra %q: orphaned_client_secret Lookout connection", contosoName),
		`key_vault "Vault writer": orphaned_client_secret export`,
		`mail "": orphaned_client_secret payroll-old`,
		`mail "": orphaned_client_secret payroll-prod`,
	}
	if !slices.Equal(orphans, want) {
		t.Fatalf("the digest lists %q, want %q", orphans, want)
	}
	got, _ = sc.connectionsOf(o.avery, "contoso", "")
	if got == nil || *got != (api.ConnectionCounts{Total: 5}) {
		t.Errorf("with only the connections' orphaned client secrets: %+v", got)
	}
	sc.wantConnectionParity("with only the connections' orphaned client secrets", got)

	// Several problems, with the orphans still there: one connection is
	// counted once, however many it has, and the orphans not at all; the
	// longest-standing problem first.
	h.exec(`UPDATE entra_tenants SET last_sync_error = 'x', last_sync_error_at = $2::timestamptz, last_sync_succeeded_at = $2::timestamptz - interval '1 day',
		last_sync_problem = 'failed', first_sync_failure_at = $2::timestamptz - interval '10 minutes', sync_failing_since = $2 WHERE tenant_id = $1`, o.fabr, now.Add(-time.Minute))
	h.exec(`UPDATE entra_tenants SET write_mode = 'insufficient', write_mode_checked_at = $2 WHERE tenant_id = $1`, o.fabr, now.Add(-2*time.Minute))
	h.exec(`UPDATE entra_tenants SET client_secret_unreadable_at = $2, client_secret_unreadable_reason = 'unreadable' WHERE tenant_id = $1`,
		o.contoso, now.Add(-30*time.Second))
	got, _ = sc.connectionsOf(o.avery, "contoso", "")
	if got == nil || got.Total != 5 || got.WithProblems != 2 || got.MailHasProblems || got.First == nil ||
		got.First.Problem != api.ConnectionAttentionProblemWriteInsufficient || got.First.Connection != api.ConnectionAttentionConnectionEntra {
		t.Errorf("with several problems: %+v (first %+v)", got, got.First)
	}
	sc.wantConnectionParity("with several problems", got)

	// Two Key Vault connections, each counted once, and the others.
	h.exec(`UPDATE key_vault_connections SET client_secret_unreadable_at = $1, client_secret_unreadable_reason = 'unreadable'`, now.Add(-time.Hour))
	h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id, failing_since, end_at)
		VALUES ($1, 'key_vault', $2, $3, $3)`, o.orgID, writer.Id, now.Add(-time.Hour))
	got, _ = sc.connectionsOf(o.avery, "contoso", "")
	if got == nil || got.WithProblems != 4 || got.KeyVaultWithProblems != 2 || got.First == nil || got.First.Connection != api.ConnectionAttentionConnectionKeyVault {
		t.Errorf("with Key Vault connections too: %+v", got)
	}
	sc.wantConnectionParity("with Key Vault connections too", got)
	h.exec(`DELETE FROM connection_self_rotations`)
	h.exec(`UPDATE key_vault_connections SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL`)

	// Another Organization's connection problems never show in this one's.
	h.createOrg(o.avery, "Northwind", "northwind")
	tailspin := azure.FakeTenants[2]
	h.registerFakeTenant(o.avery, "northwind", tailspin, "Tailspin Toys")
	h.exec(`UPDATE entra_tenants SET last_sync_error = 'x', last_sync_error_at = $2, last_sync_problem = 'failed', first_sync_failure_at = $2,
		sync_failing_since = $2 WHERE tenant_id = $1`, tailspin.TenantID, now.Add(-24*time.Hour))
	h.exec(`UPDATE entra_tenants SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL,
		last_sync_error = NULL, last_sync_error_at = NULL, last_sync_problem = NULL, first_sync_failure_at = NULL, sync_failing_since = NULL,
		write_mode = 'tenant_wide' WHERE organization_id = $1`, o.orgID)
	h.exec(`DELETE FROM orphaned_client_secrets WHERE organization_id = $1`, o.orgID)
	h.exec(`DELETE FROM connection_self_rotations WHERE organization_id = $1`, o.orgID)
	got, _ = sc.connectionsOf(o.avery, "contoso", "")
	if got == nil || *got != (api.ConnectionCounts{Total: 5}) {
		t.Errorf("Contoso, with Northwind's sync failing: %+v", got)
	}
	northwind, _ := sc.connectionsOf(o.avery, "northwind", "")
	if northwind == nil || northwind.Total != 1 || northwind.WithProblems != 1 || northwind.First == nil ||
		northwind.First.Name != "Tailspin Toys" || northwind.First.Problem != api.ConnectionAttentionProblemSyncFailed {
		t.Errorf("Northwind: %+v", northwind)
	}
}
