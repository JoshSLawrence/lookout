package httpapi_test

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
)

// connectionsOf is the summary's connections as b reads it with query,
// asking for them, and the raw body.
func (sc *summaryScene) connectionsOf(b *browser, slug, query string) (*api.ConnectionCounts, []byte) {
	sc.h.t.Helper()
	res := sc.h.get(b.Client, "/api/v1/orgs/"+slug+"/app-registration-summary?includeConnections=true&"+query)
	wantStatus(sc.h.t, res, http.StatusOK)
	return decode[api.AppRegistrationSummary](sc.h.t, res).Connections, res.Body
}

// wantConnectionParity checks that the Overview's connections are exactly
// what ListConnectionAttention lists, as an Organization admin's
// Organization digest does, as of now: how many connections have a
// problem, whether the Mail connection is one, and the first problem.
func (sc *summaryScene) wantConnectionParity(what string, got *api.ConnectionCounts) {
	t := sc.h.t
	t.Helper()
	rows, err := dbq.New(sc.h.pool).ListConnectionAttention(t.Context(), dbq.ListConnectionAttentionParams{
		OrganizationID: sc.orgID, Now: sc.now, Until: sc.now,
	})
	if err != nil {
		t.Fatal(err)
	}
	type key struct {
		connection string
		tenant     uuid.UUID
	}
	with, mail := map[key]bool{}, false
	for _, r := range rows {
		k := key{connection: r.Connection}
		if r.Connection == "entra" {
			k.tenant = *r.TenantID
		}
		with[k], mail = true, mail || r.Connection == "mail"
	}
	if got == nil || got.WithProblems != len(with) || got.MailHasProblems != mail || (got.First == nil) != (len(rows) == 0) {
		t.Fatalf("%s: connections %+v, want %d with problems (mail %t) from %+v", what, got, len(with), mail, rows)
	}
	if len(rows) > 0 {
		r := rows[0]
		if string(got.First.Connection) != r.Connection || string(got.First.Problem) != r.Problem || !got.First.At.Equal(r.At) {
			t.Errorf("%s: first %+v, want %+v", what, *got.First, r)
		}
	}
}

// TestAppRegistrationSummaryConnections: an Organization admin's Overview
// asks for what's wrong with the Organization's connections, and gets the
// problems its Organization digest lists, as of now, the most severe and
// longest-standing first. Nobody else gets them, whatever they ask, and
// another Organization's never show.
func TestAppRegistrationSummaryConnections(t *testing.T) {
	sc := newSummaryScene(t)
	o, h, now := sc.bindingsOrg, sc.h, sc.now
	var contosoName string
	if err := h.pool.QueryRow(t.Context(), `SELECT display_name FROM entra_tenants WHERE tenant_id = $1`, o.contoso).Scan(&contosoName); err != nil {
		t.Fatal(err)
	}

	// Two Entra connections and the Mail connection, none with a problem.
	got, _ := sc.connectionsOf(o.avery, "contoso", "")
	if got == nil || *got != (api.ConnectionCounts{Total: 3}) {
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
			name: "an Entra tenant's last sync failed",
			set: `UPDATE entra_tenants SET last_sync_error = 'Entra refused the token', last_sync_error_at = @at::timestamptz,
				last_sync_succeeded_at = @at::timestamptz - interval '1 hour' WHERE tenant_id = @tenant`,
			clear:      `UPDATE entra_tenants SET last_sync_error = NULL, last_sync_error_at = NULL WHERE tenant_id = @tenant`,
			connection: api.Entra, problem: api.ConnectionAttentionProblemSyncFailed, tenantName: contosoName,
		},
		{
			name:       "an Entra connection's Write mode is Insufficient",
			set:        `UPDATE entra_tenants SET write_mode = 'insufficient', write_mode_checked_at = @at WHERE tenant_id = @tenant`,
			clear:      `UPDATE entra_tenants SET write_mode = 'tenant_wide' WHERE tenant_id = @tenant`,
			connection: api.Entra, problem: api.ConnectionAttentionProblemWriteInsufficient, tenantName: contosoName,
		},
		{
			name: "an Entra connection's client secret is unreadable",
			set: `UPDATE entra_tenants SET client_secret_unreadable_at = @at, client_secret_unreadable_reason = 'unreadable'
				WHERE tenant_id = @tenant`,
			clear:      `UPDATE entra_tenants SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL WHERE tenant_id = @tenant`,
			connection: api.Entra, problem: api.ConnectionAttentionProblemClientSecretUnreadable, tenantName: contosoName,
		},
		{
			name: "the Mail connection's client secret is unreadable",
			set: `UPDATE mail_connections SET client_secret_unreadable_at = @at, client_secret_unreadable_reason = 'unreadable'
				WHERE organization_id = @org`,
			clear:      `UPDATE mail_connections SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL WHERE organization_id = @org`,
			connection: api.Mail, problem: api.ConnectionAttentionProblemClientSecretUnreadable,
		},
		{
			name: "an Entra connection's self-rotation is failing",
			set: `INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, failing_since)
				VALUES (@org, 'entra', @tenant, @at)`,
			clear:      `DELETE FROM connection_self_rotations WHERE organization_id = @org`,
			connection: api.Entra, problem: api.ConnectionAttentionProblemSelfRotationFailing, tenantName: contosoName,
		},
		{
			name: "the Mail connection's client secret has expired",
			set: `INSERT INTO connection_self_rotations (organization_id, connection, mail_organization_id, end_at)
				VALUES (@org, 'mail', @org, @at)`,
			clear:      `DELETE FROM connection_self_rotations WHERE organization_id = @org`,
			connection: api.Mail, problem: api.ConnectionAttentionProblemClientSecretExpired,
		},
		{
			name: "an Entra connection's app registration has an orphaned client secret",
			set: `INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id, found_at)
				SELECT app_registration_id, @org, key_id, @at FROM client_secrets WHERE app_registration_id = @app`,
			clear:      `DELETE FROM orphaned_client_secrets WHERE organization_id = @org`,
			connection: api.Entra, problem: api.ConnectionAttentionProblemOrphanedClientSecret, tenantName: contosoName,
		},
	} {
		// An hour ago: since then, or when the client secret expired.
		at := now.Add(-time.Hour)
		args := pgx.NamedArgs{"at": at, "tenant": o.contoso, "org": o.orgID, "app": o.conn.Id}
		h.exec(tc.set, args)
		got, _ := sc.connectionsOf(o.avery, "contoso", "")
		mail := tc.connection == api.Mail
		if got == nil || got.Total != 3 || got.WithProblems != 1 || got.MailHasProblems != mail || got.First == nil ||
			got.First.Connection != tc.connection || got.First.Name != tc.tenantName || got.First.Problem != tc.problem || !got.First.At.Equal(at) {
			t.Errorf("%s: %+v, want 1 of 3 with a problem (mail %t), first %s %q %s at %s", tc.name, got, mail, tc.connection, tc.tenantName, tc.problem, at)
		}
		sc.wantConnectionParity(tc.name, got)
		// Never for a member, even when asked.
		if got, body := sc.connectionsOf(o.dana, "contoso", ""); got != nil || bytes.Contains(body, []byte(`"connections"`)) {
			t.Errorf("%s: Dana, a member, gets %s", tc.name, body)
		}
		h.exec(tc.clear, args)
	}

	// A client secret that only expires soon isn't a problem yet, though
	// the digest warns of it before its next one.
	h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, end_at) VALUES ($1, 'entra', $2, $3)`,
		o.orgID, o.contoso, now.Add(time.Hour))
	if got, _ := sc.connectionsOf(o.avery, "contoso", ""); got == nil || got.WithProblems != 0 || got.First != nil {
		t.Errorf("with a connection's client secret expiring in an hour: %+v", got)
	}

	// The Mail connection's orphaned client secret is the Mail
	// connection's, though its app registration is in an Entra tenant.
	h.exec(`UPDATE mail_connections SET tenant_id = $2, client_id = $3 WHERE organization_id = $1`, o.orgID, o.contoso, o.export.AppId)
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id, found_at)
		SELECT app_registration_id, $2, key_id, $3 FROM client_secrets WHERE app_registration_id = $1`, o.export.Id, o.orgID, now.Add(-time.Hour))
	got, _ = sc.connectionsOf(o.avery, "contoso", "")
	if got == nil || got.WithProblems != 1 || !got.MailHasProblems || got.First == nil ||
		got.First.Connection != api.Mail || got.First.Name != "" || got.First.Problem != api.ConnectionAttentionProblemOrphanedClientSecret {
		t.Errorf("with the Mail connection's client secret orphaned: %+v", got)
	}
	sc.wantConnectionParity("with the Mail connection's client secret orphaned", got)

	// Several problems: one connection is counted once, however many it
	// has, and anything that stops a connection comes before an orphaned
	// client secret, however long that's been there; then the
	// longest-standing first.
	h.exec(`UPDATE entra_tenants SET last_sync_error = 'x', last_sync_error_at = $2::timestamptz, last_sync_succeeded_at = $2::timestamptz - interval '1 day' WHERE tenant_id = $1`, o.fabr, now.Add(-time.Minute))
	h.exec(`UPDATE entra_tenants SET write_mode = 'insufficient', write_mode_checked_at = $2 WHERE tenant_id = $1`, o.fabr, now.Add(-2*time.Minute))
	h.exec(`UPDATE entra_tenants SET client_secret_unreadable_at = $2, client_secret_unreadable_reason = 'unreadable' WHERE tenant_id = $1`,
		o.contoso, now.Add(-30*time.Second))
	got, _ = sc.connectionsOf(o.avery, "contoso", "")
	if got == nil || got.Total != 3 || got.WithProblems != 3 || !got.MailHasProblems || got.First == nil ||
		got.First.Problem != api.ConnectionAttentionProblemWriteInsufficient || got.First.Connection != api.Entra {
		t.Errorf("with several problems: %+v (first %+v)", got, got.First)
	}
	sc.wantConnectionParity("with several problems", got)

	// Another Organization's connection problems never show in this one's.
	h.createOrg(o.avery, "Northwind", "northwind")
	tailspin := azure.FakeTenants[2]
	h.registerFakeTenant(o.avery, "northwind", tailspin, "Tailspin Toys")
	h.exec(`UPDATE entra_tenants SET last_sync_error = 'x', last_sync_error_at = $2 WHERE tenant_id = $1`, tailspin.TenantID, now.Add(-24*time.Hour))
	h.exec(`UPDATE entra_tenants SET client_secret_unreadable_at = NULL, client_secret_unreadable_reason = NULL,
		last_sync_error = NULL, last_sync_error_at = NULL, write_mode = 'tenant_wide' WHERE organization_id = $1`, o.orgID)
	h.exec(`DELETE FROM orphaned_client_secrets WHERE organization_id = $1`, o.orgID)
	h.exec(`DELETE FROM connection_self_rotations WHERE organization_id = $1`, o.orgID)
	got, _ = sc.connectionsOf(o.avery, "contoso", "")
	if got == nil || *got != (api.ConnectionCounts{Total: 3}) {
		t.Errorf("Contoso, with Northwind's sync failing: %+v", got)
	}
	northwind, _ := sc.connectionsOf(o.avery, "northwind", "")
	if northwind == nil || northwind.Total != 1 || northwind.WithProblems != 1 || northwind.First == nil ||
		northwind.First.Name != "Tailspin Toys" || northwind.First.Problem != api.ConnectionAttentionProblemSyncFailed {
		t.Errorf("Northwind: %+v", northwind)
	}
}
