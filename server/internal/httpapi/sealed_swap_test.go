package httpapi_test

import (
	"log/slog"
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
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/reseal"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// credentialGraph is a Graph that records the credentials each call is
// made with, by Entra tenant.
type credentialGraph struct {
	azure.Graph
	mu   sync.Mutex
	used map[uuid.UUID][]string
}

func (g *credentialGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.used == nil {
		g.used = map[uuid.UUID][]string{}
	}
	g.used[c.TenantID] = append(g.used[c.TenantID], c.ClientSecret.Reveal())
	return g.Graph.Tenant(c)
}

// usedWith reports whether any call to tenantID was made with secret.
func (g *credentialGraph) usedWith(tenantID uuid.UUID, secret string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Contains(g.used[tenantID], secret)
}

// TestSwappedCiphertextIsRefused covers sealed client secrets moved, by
// someone with write access to the database, onto another row: between
// two Entra connections, from an Entra connection to a Mail connection and
// back, and a self-rotation's pending client secret from one connection
// to another. The AAD binds each value to its own row, so none opens
// there: every sync, rotation, self-rotation and email through the row
// fails closed, Graph and the Mailer never see the other connection's
// client secret, and the start-up reseal marks only the rows that were
// changed as unreadable. Moving the values back makes them work again, so
// it was the AAD, not damage, that refused them.
//
// The AADs are entra-connection:<tenant ID> and
// mail-connection:<Organization ID>. A connection's pending and current
// client secrets share its AAD by design, so they're interchangeable on
// its own row; an Entra tenant belongs to one Organization (its primary
// key), so the tenant ID alone pins the row.
//
// Every sealed column must have a swap here: the test fails when a new one
// appears without one.
func TestSwappedCiphertextIsRefused(t *testing.T) {
	o := newBindingsOrg(t)
	h := o.h
	ctx := t.Context()
	contoso, fabr := o.contoso, o.fabr
	log := logging.New(h.logs, slog.LevelDebug)
	graph := &credentialGraph{Graph: h.graph}
	syncer := entra.NewSyncer(h.pool, h.keys, graph, nil, log)
	rotator, err := bindings.NewRotator(h.pool, bindings.RotatorOptions{
		Keys: h.keys, Graph: graph, KeyVault: h.keyVault, Recorder: h.recorder, PublicBaseURL: h.base, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	selfRotator, err := selfrotation.NewRotator(h.pool, selfrotation.RotatorOptions{
		Keys: h.keys, Graph: graph, Recorder: h.recorder, PublicBaseURL: h.base, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	selfRotator.VerifyFor, selfRotator.VerifyEvery, selfRotator.VerifySpacing, selfRotator.RemoveWait = h.selfRotator.VerifyFor, h.selfRotator.VerifyEvery, h.selfRotator.VerifySpacing, h.selfRotator.RemoveWait
	covered := map[string]bool{}

	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res)
	h.exec(`DELETE FROM river_job`)
	// The Mail connection moves to an app registration in Contoso, so it
	// can rotate itself through Contoso's Entra connection.
	mailApp := h.graph.AddApplication(contoso, azure.FakeApp{DisplayName: "Lookout mail"})
	created, err := h.graph.Tenant(azure.FakeConnection(contoso)).AddPassword(ctx, mailApp.ObjectID, "mail", time.Now().AddDate(0, 0, 90))
	if err != nil {
		t.Fatal(err)
	}
	mailValue := created.Value.Reveal()
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", api.SetMailConnectionRequest{
		TenantId: contoso, ClientId: mailApp.AppID, SenderMailbox: "lookout@contoso.example", ClientSecret: &mailValue,
	}), http.StatusOK)
	h.sync(contoso)
	contosoSR, fabrikamSR, mailSR := h.entraSelfRotationID(contoso), h.entraSelfRotationID(fabr), h.mailSelfRotationID(o.orgID)
	h.mustSelfRotate(contosoSR, false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(fabrikamSR, false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(mailSR, false, selfrotation.OutcomeChecked)

	// marked returns which connections the start-up reseal marks
	// unreadable now.
	marked := func() []string {
		t.Helper()
		if err := reseal.Secrets(ctx, h.pool, h.keys, log); err != nil {
			t.Fatalf("the start-up reseal failed, so the worker wouldn't start: %v", err)
		}
		var out []string
		rows, err := h.pool.Query(ctx, `SELECT tenant_id::text FROM entra_tenants WHERE client_secret_unreadable_at IS NOT NULL
			UNION ALL SELECT 'mail' FROM mail_connections WHERE client_secret_unreadable_at IS NOT NULL ORDER BY 1`)
		if err == nil {
			out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		}
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// entraFailsClosed checks that nothing works through the Entra
	// connection of tenantID.
	entraFailsClosed := func(what string, tenantID uuid.UUID) {
		t.Helper()
		if _, err := syncer.Sync(ctx, tenantID); err == nil {
			t.Errorf("%s: the sync succeeded", what)
		}
		id := contosoSR
		if tenantID == fabr {
			id = fabrikamSR
		}
		if out, _ := selfRotator.Check(ctx, id, true); out == selfrotation.OutcomeRotated {
			t.Errorf("%s: the connection rotated itself", what)
		}
	}

	// Two Entra connections swap client secrets.
	h.exec(`UPDATE entra_tenants a SET client_secret_ciphertext = b.client_secret_ciphertext, client_secret_key_version = b.client_secret_key_version
		FROM entra_tenants b WHERE (a.tenant_id, b.tenant_id) IN (($1::uuid, $2::uuid), ($2::uuid, $1::uuid))`, contoso, fabr)
	covered["entra_tenants.client_secret_ciphertext"] = true
	entraFailsClosed("Contoso with Fabrikam's client secret", contoso)
	entraFailsClosed("Fabrikam with Contoso's client secret", fabr)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, hr.Id)+"/rotate", nil), http.StatusAccepted)
	if out, _ := rotator.Rotate(ctx, hr.Id); out == bindings.OutcomeRotated {
		t.Error("a binding rotated through an Entra connection holding another's client secret")
	}
	h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.RotateArgs{}.Kind())
	if got := marked(); !slices.Equal(got, slices.Sorted(slices.Values([]string{contoso.String(), fabr.String()}))) {
		t.Errorf("after swapping the Entra connections, the reseal marked %v, want both and only them", got)
	}
	if graph.usedWith(contoso, fabrikamSeed.ClientSecret) || graph.usedWith(fabr, contosoSeed.ClientSecret) {
		t.Error("Graph was called with another Entra connection's client secret")
	}
	// Swapped back, both work again.
	h.exec(`UPDATE entra_tenants a SET client_secret_ciphertext = b.client_secret_ciphertext, client_secret_key_version = b.client_secret_key_version
		FROM entra_tenants b WHERE (a.tenant_id, b.tenant_id) IN (($1::uuid, $2::uuid), ($2::uuid, $1::uuid))`, contoso, fabr)
	if got := marked(); len(got) != 0 {
		t.Fatalf("swapped back, the reseal still marks %v", got)
	}
	h.sync(contoso)
	h.sync(fabr)

	// Contoso's Entra connection's client secret onto the Mail
	// connection, and the Mail connection's onto Fabrikam's Entra
	// connection.
	var mailVersion, fabrVersion int32
	var mailCiphertext, fabrCiphertext []byte
	if err := h.pool.QueryRow(ctx, `SELECT client_secret_key_version, client_secret_ciphertext FROM mail_connections WHERE organization_id = $1`,
		o.orgID).Scan(&mailVersion, &mailCiphertext); err != nil {
		t.Fatal(err)
	}
	if err := h.pool.QueryRow(ctx, `SELECT client_secret_key_version, client_secret_ciphertext FROM entra_tenants WHERE tenant_id = $1`,
		fabr).Scan(&fabrVersion, &fabrCiphertext); err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE mail_connections m SET client_secret_ciphertext = e.client_secret_ciphertext, client_secret_key_version = e.client_secret_key_version
		FROM entra_tenants e WHERE m.organization_id = $1 AND e.tenant_id = $2`, o.orgID, contoso)
	h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = $2, client_secret_key_version = $3 WHERE tenant_id = $1`, fabr, mailCiphertext, mailVersion)
	covered["mail_connections.client_secret_ciphertext"] = true
	sent := len(h.mail.Sent())
	res = h.call(o.avery, http.MethodPost, "/api/v1/orgs/contoso/mail-connection/test", api.SendTestEmailRequest{To: "avery@contoso.example"})
	wantStatus(t, res, http.StatusOK)
	if dl := decode[api.NotificationDelivery](t, res); dl.Status != api.NotificationDeliveryStatusFailed {
		t.Errorf("a test email through a Mail connection holding an Entra connection's client secret: %s, want failed", dl.Status)
	}
	if len(h.mail.Sent()) != sent {
		t.Error("an email went out through a Mail connection holding an Entra connection's client secret")
	}
	entraFailsClosed("Fabrikam with the Mail connection's client secret", fabr)
	if graph.usedWith(fabr, mailValue) {
		t.Error("Graph was called with the Mail connection's client secret for Fabrikam")
	}
	if got := marked(); !slices.Equal(got, []string{fabr.String(), "mail"}) {
		t.Errorf("after moving client secrets between connections, the reseal marked %v, want Fabrikam and the Mail connection only", got)
	}
	h.exec(`UPDATE mail_connections SET client_secret_ciphertext = $2, client_secret_key_version = $3 WHERE organization_id = $1`, o.orgID, mailCiphertext, mailVersion)
	h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = $2, client_secret_key_version = $3 WHERE tenant_id = $1`, fabr, fabrCiphertext, fabrVersion)
	if got := marked(); len(got) != 0 {
		t.Fatalf("moved back, the reseal still marks %v", got)
	}

	// Contoso's self-rotation is interrupted, leaving its new client
	// secret pending; that pending value moves to Fabrikam's
	// self-rotation and the Mail connection's.
	pending := h.interruptEntraSelfRotation(contosoSR, contoso)
	// By design, a connection's pending and current client secrets share
	// its AAD, so the pending one opens as the connection's own.
	var pendingVersion int32
	var pendingCiphertext []byte
	if err := h.pool.QueryRow(ctx, `SELECT pending_key_version, pending_ciphertext FROM connection_self_rotations WHERE id = $1`, contosoSR).
		Scan(&pendingVersion, &pendingCiphertext); err != nil {
		t.Fatal(err)
	}
	if c, err := entra.OpenCredentials(h.keys, contoso, contosoSeed.ClientID, pendingVersion, pendingCiphertext); err != nil || c.ClientSecret.Reveal() != pending.Reveal() {
		t.Errorf("Contoso's pending client secret doesn't open as Contoso's: %v", err)
	}
	for _, target := range []struct {
		name   string
		id     uuid.UUID
		tenant uuid.UUID
	}{
		{"Fabrikam's self-rotation", fabrikamSR, fabr},
		{"the Mail connection's self-rotation", mailSR, uuid.Nil},
	} {
		h.exec(`UPDATE connection_self_rotations t SET pending_key_id = s.pending_key_id, pending_end_at = s.pending_end_at,
			pending_key_version = s.pending_key_version, pending_ciphertext = s.pending_ciphertext,
			lease = gen_random_uuid(), started_at = now() - interval '1 day', attempt_name = s.attempt_name, attempt_end = s.attempt_end
			FROM connection_self_rotations s WHERE t.id = $1 AND s.id = $2`, target.id, contosoSR)
		out, err := selfRotator.Check(ctx, target.id, true)
		if out == selfrotation.OutcomeRotated || err == nil || !strings.Contains(err.Error(), "interrupted rotation stored") {
			t.Errorf("%s with Contoso's pending client secret: %s, %v; want a failure saying the stored one doesn't open", target.name, out, err)
		}
		if target.tenant != uuid.Nil && graph.usedWith(target.tenant, pending.Reveal()) {
			t.Errorf("Graph was called with Contoso's pending client secret for %s", target.name)
		}
		h.exec(`UPDATE connection_self_rotations SET pending_key_id = NULL, pending_end_at = NULL, pending_key_version = NULL,
			pending_ciphertext = NULL, lease = NULL, started_at = NULL WHERE id = $1`, target.id)
	}
	covered["connection_self_rotations.pending_ciphertext"] = true
	if graph.usedWith(fabr, pending.Reveal()) {
		t.Error("Graph was called with Contoso's pending client secret for Fabrikam")
	}
	// Contoso's own still finishes.
	if out, err := selfRotator.Check(ctx, contosoSR, true); err != nil || out == selfrotation.OutcomeFailed {
		t.Errorf("Contoso's own interrupted rotation: %s, %v", out, err)
	}

	for _, c := range h.sealedColumns() {
		if !covered[c.table+"."+c.ciphertext] {
			t.Errorf("%s.%s is sealed but this test doesn't swap it: add a case moving its values between rows", c.table, c.ciphertext)
		}
	}
}
