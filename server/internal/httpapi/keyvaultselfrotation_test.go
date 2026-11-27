package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/reseal"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// Self-rotation of Key Vault connections' client secrets (#216). What it
// shares with the Mail connection's is tested with that, for each kind of
// connection (eachDependentConnection).

// keyVaultConnectionNamed is the ID of the Organization contoso's Key Vault
// connection with this display name.
func (h *harness) keyVaultConnectionNamed(name string) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `SELECT k.id FROM key_vault_connections k JOIN organizations o ON o.id = k.organization_id
		WHERE o.slug = 'contoso' AND k.display_name = $1`, name).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// keyVaultSelfRotationID creates the self-rotations the scheduler would, and
// returns the Key Vault connection's.
func (h *harness) keyVaultSelfRotationID(connection uuid.UUID) uuid.UUID {
	h.t.Helper()
	if _, err := selfrotation.Due(h.t.Context(), dbq.New(h.pool)); err != nil {
		h.t.Fatal(err)
	}
	var id uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `SELECT id FROM connection_self_rotations WHERE key_vault_connection_id = $1`, connection).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// keyVaultCredentials reads a Key Vault connection, and opens its client
// secret.
func (h *harness) keyVaultCredentials(id uuid.UUID) (dbq.KeyVaultConnection, azure.Credentials) {
	h.t.Helper()
	var org uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `SELECT organization_id FROM key_vault_connections WHERE id = $1`, id).Scan(&org); err != nil {
		h.t.Fatal(err)
	}
	row, err := dbqOf(h).GetKeyVaultConnection(h.t.Context(), dbq.GetKeyVaultConnectionParams{OrganizationID: org, ID: id})
	if err != nil {
		h.t.Fatal(err)
	}
	creds, err := kvconn.OpenCredentials(dbqOf(h), h.keys, row.ID, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	if err != nil {
		h.t.Fatal(err)
	}
	return row, creds
}

// keyVaultApp is a Key Vault connection and its app registration.
type keyVaultApp struct {
	api.KeyVaultConnection
	app   azure.Application
	first azure.NewClientSecret
	// rotation is its self-rotation.
	rotation uuid.UUID
}

// addKeyVaultApp adds an app registration to one of the Organization's Entra
// tenants, with a client secret expiring in days, and a Key Vault connection,
// both with this name, and syncs the Entra tenant. Lookout is an Entra owner of
// it, which Owned-only Fabrikam needs.
func (o *masterListOrg) addKeyVaultApp(tenant uuid.UUID, name string, days int) keyVaultApp {
	h := o.h
	h.t.Helper()
	app := h.graph.AddApplication(tenant, azure.FakeApp{DisplayName: name, Owners: []uuid.UUID{h.graph.ServicePrincipalID(tenant)}})
	first, err := h.graph.Tenant(azure.FakeConnection(tenant)).AddPassword(h.t.Context(), app.ObjectID, "first", time.Now().AddDate(0, 0, days))
	if err != nil {
		h.t.Fatal(err)
	}
	k := keyVaultApp{KeyVaultConnection: h.addKeyVaultConnection(o.avery, name, tenant, app.AppID, first.Value.Reveal()), app: app, first: first}
	if k.SelfRotation.Status != api.SelfRotationStatusPending || !k.SelfRotation.Enabled {
		h.t.Errorf("a new connection's self-rotation: %+v", k.SelfRotation)
	}
	h.sync(tenant)
	k.rotation = h.keyVaultSelfRotationID(k.Id)
	return k
}

func (o *masterListOrg) keyVaultConnectionOf(id uuid.UUID) api.KeyVaultConnection {
	o.h.t.Helper()
	res := o.h.get(o.avery.Client, keyVaultConnectionPath(id))
	wantStatus(o.h.t, res, http.StatusOK)
	return decode[api.KeyVaultConnection](o.h.t, res)
}

// entraKeyVault is a Key Vault that gives a token only for a client secret
// that the fake Entra accepts, and records the client secrets that tokens are
// asked for with. onToken, if set, runs before each, and its error, if any, is
// Entra's answer.
type entraKeyVault struct {
	azure.KeyVault
	graph   *azure.FakeGraph
	onToken func(c azure.Credentials) error
	asked   []logging.Secret
}

func (k *entraKeyVault) Tenant(c azure.Credentials) azure.TenantKeyVault {
	return &entraTenantKeyVault{TenantKeyVault: k.KeyVault.Tenant(c), k: k, c: c}
}

type entraTenantKeyVault struct {
	azure.TenantKeyVault
	k *entraKeyVault
	c azure.Credentials
}

func (t *entraTenantKeyVault) CheckToken(ctx context.Context) error {
	t.k.asked = append(t.k.asked, t.c.ClientSecret)
	if t.k.onToken != nil {
		if err := t.k.onToken(t.c); err != nil {
			return err
		}
	}
	if err := t.k.graph.Tenant(t.c).CheckToken(ctx); err != nil {
		return err
	}
	return t.TenantKeyVault.CheckToken(ctx)
}

// keyVaultSelfRotator is a self-rotator, as the harness's, that reaches Key
// Vault through a new entraKeyVault, and Graph through one that fails the test
// if a Key Vault connection asks it for a token.
func (h *harness) keyVaultSelfRotator() (*selfrotation.Rotator, *entraKeyVault) {
	h.t.Helper()
	kv := &entraKeyVault{KeyVault: h.keyVault, graph: h.graph}
	graph := &tokenHookGraph{Graph: h.graph, onToken: func(c azure.Credentials) error {
		h.t.Errorf("a Microsoft Graph token was asked for as %s", c.ClientID)
		return nil
	}}
	r, err := selfrotation.NewRotator(h.pool, selfrotation.RotatorOptions{
		Keys: h.keys, Graph: graph, KeyVault: kv, Recorder: h.recorder, Jobs: h.jobs, PublicBaseURL: h.base, Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		h.t.Fatal(err)
	}
	r.VerifyFor, r.VerifyEvery, r.RemoveWait = h.selfRotator.VerifyFor, h.selfRotator.VerifyEvery, h.selfRotator.RemoveWait
	return r, kv
}

// TestKeyVaultConnectionSelfRotation covers the whole of a Key Vault
// connection's self-rotation: through the Entra connection of its Entra
// tenant, within the threshold, to a client secret that Entra gives a Key Vault
// token for. The vaults that use it go on, as does a rotation
// under way with the old client secret, which stays valid until it expires and
// is then removed. It's no change of identity, nor one an Organization admin's
// edit is stale by.
func TestKeyVaultConnectionSelfRotation(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	contoso := o.contoso
	k := o.addKeyVaultApp(contoso, "Vault writer", 90)
	v := o.registerOn("Payments production", testVault, keyVaultRef(k.Id))
	b := o.onVault(v)
	o.mustRotate()
	r, kv := h.keyVaultSelfRotator()
	check := func(what string, want selfrotation.Outcome) {
		t.Helper()
		if got, err := r.Check(t.Context(), k.rotation, false); err != nil || got != want {
			t.Fatalf("%s: %s, %v; want %s", what, got, err, want)
		}
	}

	check("90 days from its expiry", selfrotation.OutcomeChecked)
	if sr := o.keyVaultConnectionOf(k.Id).SelfRotation; sr.Status != api.SelfRotationStatusScheduled || sr.ExpiryStatus != api.SelfRotationExpiryStatusKnown ||
		sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != k.first.KeyID || sr.ExpiresAt == nil || !sr.ExpiresAt.Equal(*k.first.End) || sr.Problem != nil {
		t.Fatalf("after the first look: %+v", sr)
	}
	before, oldCreds := h.keyVaultCredentials(k.Id)
	if before.Version != 1 || len(kv.asked) != 0 {
		t.Fatalf("version %d, %d tokens", before.Version, len(kv.asked))
	}

	// 70 days later it's within the threshold, and rotates, while a binding's
	// rotation is about to write with the old client secret.
	r.Now = func() time.Time { return time.Now().AddDate(0, 0, 70) }
	calls := len(h.keyVault.Calls())
	vault := &credentialKeyVault{KeyVault: hookKeyVault{KeyVault: h.keyVault, h: h.hooks}}
	rotator, err := bindings.NewRotator(h.pool, bindings.RotatorOptions{
		Keys: h.keys, Graph: h.graph, KeyVault: vault, Recorder: h.recorder, PublicBaseURL: h.base, Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	h.hooks.beforeSetSecret = func() {
		h.hooks.beforeSetSecret = nil
		check("during a binding's rotation", selfrotation.OutcomeRotated)
	}
	h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
	if got, err := rotator.Rotate(t.Context(), b.Id); got != bindings.OutcomeRotated || err != nil {
		t.Errorf("the binding's rotation: %s, %v", got, err)
	}
	if !vault.usedWith(k.ClientId, oldCreds.ClientSecret.Reveal()) {
		t.Error("the binding's rotation didn't use the old client secret, so the test proves nothing")
	}
	after, newCreds := h.keyVaultCredentials(k.Id)
	if newCreds.ClientSecret == oldCreds.ClientSecret {
		t.Fatal("the connection's client secret didn't change")
	}
	if !slices.Equal(kv.asked, []logging.Secret{newCreds.ClientSecret}) {
		t.Errorf("%d Key Vault tokens were asked for, want 1 with the new client secret", len(kv.asked))
	}
	if err := h.graph.Tenant(oldCreds).CheckToken(t.Context()); err != nil {
		t.Errorf("the old client secret stopped working: %v", err)
	}
	// No vault was called but by the binding's rotation.
	for _, c := range h.keyVault.Calls()[calls:] {
		if c.ClientID != k.ClientId || c.Vault != vaultURI(t, testVault) {
			t.Errorf("called %+v", c)
		}
	}
	// It's the connection it was, as it was saved.
	if after.Version != before.Version || !after.ClientSecretSetAt.Equal(before.ClientSecretSetAt) || !after.UpdatedAt.Equal(before.UpdatedAt) ||
		after.TenantID != before.TenantID || after.ClientID != before.ClientID {
		t.Errorf("it changed from %+v to %+v", before, after)
	}
	if got := o.hrBinding(); got.Warning != nil || got.LastError != nil || string(got.State) != "active" {
		t.Errorf("the binding: %+v", got)
	}
	// The next rotation writes with the new one.
	h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
	if got, err := rotator.Rotate(t.Context(), b.Id); got != bindings.OutcomeRotated || err != nil || !vault.usedWith(k.ClientId, newCreds.ClientSecret.Reveal()) {
		t.Errorf("the next rotation: %s, %v", got, err)
	}
	app := h.fakeApp(contoso, k.app.ObjectID)
	if len(app.ClientSecrets) != 2 || !slices.Contains(clientSecretKeyIDs(app), k.first.KeyID) {
		t.Fatalf("the app registration has %v, want the old client secret and a new one", clientSecretKeyIDs(app))
	}
	created := app.ClientSecrets[1]
	if sr := o.keyVaultConnectionOf(k.Id).SelfRotation; sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != created.KeyID || sr.LastRotatedAt == nil ||
		sr.ExpiresAt == nil || !sr.ExpiresAt.Equal(*created.End) || len(sr.SupersededClientSecrets) != 1 || sr.SupersededClientSecrets[0].KeyId != k.first.KeyID {
		t.Fatalf("after rotating: %+v", sr)
	}
	// The list says the same as the connection.
	for _, c := range o.connections().Connections {
		if c.Id == k.Id && (c.SelfRotation.ClientSecretKeyId == nil || *c.SelfRotation.ClientSecretKeyId != created.KeyID) {
			t.Errorf("listed: %+v", c.SelfRotation)
		}
	}

	// Organization admins hear, and nobody else.
	if got := h.mailTo("Rotated: the Key Vault connection Vault writer"); !slices.Equal(got, []string{"avery@contoso.example"}) {
		t.Errorf("Rotated went to %v, want the Organization admin only", got)
	}
	if text := h.lastText("Rotated: the Key Vault connection Vault writer"); !strings.Contains(text, "Open the Key Vault connection:\n"+h.base+"/o/contoso/key-vaults/connections/"+k.Id.String()) {
		t.Errorf("the email doesn't link to the connection:\n%s", text)
	}
	e := o.lastAudit(audit.ConnectionRotated)
	if e.Target.Type != audit.TargetKeyVaultConnection || e.Target.Id != k.Id.String() || e.Details["connection"] != "key_vault" || e.Details["displayName"] != "Vault writer" ||
		e.Details["newKeyId"] != created.KeyID.String() || e.Details["supersededKeyId"] != k.first.KeyID.String() ||
		e.EntraTenantId == nil || *e.EntraTenantId != contoso || e.AppRegistrationId != nil || e.TeamId != nil {
		t.Errorf("audited %+v", e)
	}

	// The master list shows it on its app registration, to Organization admins.
	shown := findApp(h.appRegistrations(o.avery, "contoso", ""), "Vault writer")
	if shown == nil || !shown.Managed || shown.SelfRotation == nil || shown.SelfRotation.LastRotatedAt == nil || shown.ClientSecretCount != 2 {
		t.Fatalf("the master list's: %+v", shown)
	}
	if d := h.appRegistration(o.avery, "contoso", shown.Id).AppRegistration; d.SelfRotation == nil || d.SelfRotation.ExpiresAt == nil {
		t.Errorf("its detail: %+v", d)
	}
	for _, s := range shown.ClientSecrets {
		if s.Superseded != (s.KeyId == k.first.KeyID) {
			t.Errorf("client secret %s: superseded %v", s.KeyId, s.Superseded)
		}
	}

	// An edit open since before it isn't stale: a new name keeps the client
	// secret it rotated to.
	wantStatus(t, o.patchKeyVaultConnection(k.Id, api.UpdateKeyVaultConnectionRequest{Version: k.Version, DisplayName: new("Writer")}), http.StatusOK)
	if _, creds := h.keyVaultCredentials(k.Id); creds.ClientSecret != newCreds.ClientSecret {
		t.Error("renaming it changed its client secret")
	}
	if sr := o.keyVaultConnectionOf(k.Id).SelfRotation; sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != created.KeyID {
		t.Errorf("renaming it forgot which client secret it has: %+v", sr)
	}

	// Once the old client secret has expired, Lookout removes it.
	r.Now = func() time.Time { return time.Now().AddDate(0, 0, 95) }
	check("once it's expired", selfrotation.OutcomeChecked)
	if keys := clientSecretKeyIDs(h.fakeApp(contoso, k.app.ObjectID)); !slices.Equal(keys, []uuid.UUID{created.KeyID}) {
		t.Errorf("after cleanup the app registration has %v", keys)
	}
	if sr := o.keyVaultConnectionOf(k.Id).SelfRotation; len(sr.SupersededClientSecrets) != 0 {
		t.Errorf("still tracking %v", sr.SupersededClientSecrets)
	}
	if e := o.lastAudit(audit.ConnectionCleanedUp); e.Target.Id != k.Id.String() || e.Details["keyId"] != k.first.KeyID.String() || e.AppRegistrationId != nil {
		t.Errorf("audited %+v", e)
	}

	// A new client secret entered by hand starts afresh, and wins.
	wantStatus(t, o.patchKeyVaultConnection(k.Id, api.UpdateKeyVaultConnectionRequest{Version: k.Version + 1, ClientSecret: new("entered-by-hand")}), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND expiry_status = 'unchecked' AND key_id IS NULL AND last_checked_at IS NULL`, k.rotation); n != 1 {
		t.Error("entering a new client secret didn't reset what self-rotation knew")
	}
	if _, creds := h.keyVaultCredentials(k.Id); creds.ClientSecret != "entered-by-hand" {
		t.Error("it isn't the one entered")
	}
}

// lastText is the text of the last email with subject in its subject.
func (h *harness) lastText(subject string) string {
	h.t.Helper()
	h.deliverAll()
	text := ""
	for _, s := range h.mail.Sent() {
		if strings.Contains(s.Message.Subject, subject) {
			text = s.Message.Text
		}
	}
	if text == "" {
		h.t.Fatalf("no email %q", subject)
	}
	return text
}

// lastAudit is the Organization contoso's last audit entry of an action, as its
// audit log shows it.
func (o *masterListOrg) lastAudit(action audit.Action) api.AuditEntry {
	o.h.t.Helper()
	res := o.h.get(o.avery.Client, "/api/v1/orgs/contoso/audit?limit=1&action="+string(action))
	wantStatus(o.h.t, res, http.StatusOK)
	entries := decode[api.AuditPage](o.h.t, res).Entries
	if len(entries) == 0 {
		o.h.t.Fatalf("no %s audit entry", action)
	}
	return entries[0]
}

// TestKeyVaultSelfRotationChecksTheNewClientSecret covers Entra giving no Key
// Vault token for the new client secret: Lookout
// keeps the old one, which its vaults go on using, removes the new one, and
// tries again; after repeated failures Organization admins hear once, with
// Key Vault's advice. What Microsoft Graph's token would say doesn't matter.
func TestKeyVaultSelfRotationChecksTheNewClientSecret(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
	r, kv := h.keyVaultSelfRotator()
	if got, err := r.Check(t.Context(), k.rotation, false); got != selfrotation.OutcomeChecked || err != nil {
		t.Fatalf("first look: %s, %v", got, err)
	}
	_, old := h.keyVaultCredentials(k.Id)
	keys := clientSecretKeyIDs(h.fakeApp(o.contoso, k.app.ObjectID))
	added := h.graph.PasswordsAdded(o.contoso)

	// None, for a reason that's Key Vault's.
	kv.onToken = func(azure.Credentials) error {
		return &azure.ConnectionError{Problem: azure.ProblemConsentMissing, Err: errors.New("fake")}
	}
	for i := 1; i <= selfrotation.MaxFailures; i++ {
		got, err := r.Check(t.Context(), k.rotation, true)
		var failure *selfrotation.RotationError
		if got != selfrotation.OutcomeFailed || !errors.As(err, &failure) || !strings.Contains(failure.Message, "Lookout removed it and keeps the current one, and will try again") ||
			failure.Failing != (i == selfrotation.MaxFailures) {
			t.Fatalf("rotation %d: %s, %v", i, got, err)
		}
	}
	if _, now := h.keyVaultCredentials(k.Id); now.ClientSecret != old.ClientSecret {
		t.Fatal("it switched without a token")
	}
	if got := clientSecretKeyIDs(h.fakeApp(o.contoso, k.app.ObjectID)); !slices.Equal(got, keys) || h.graph.PasswordsAdded(o.contoso) != added+selfrotation.MaxFailures {
		t.Errorf("the app registration has %v, want only %v", got, keys)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND pending_key_id IS NULL AND lease IS NULL`, k.rotation); n != 1 {
		t.Error("a failed rotation left a pending client secret or its lease")
	}
	if got := h.mailTo("Self-rotation failed: the Key Vault connection Vault writer"); !slices.Equal(got, []string{"avery@contoso.example"}) {
		t.Errorf("Self-rotation failed went to %v, want the Organization admin once", got)
	}
	if sr := o.keyVaultConnectionOf(k.Id).SelfRotation; sr.Status != api.SelfRotationStatusRotationFailing || sr.LastError == nil || sr.FailingSince == nil {
		t.Errorf("failing: %+v", sr)
	}
	// The advice is Key Vault's.
	if _, err := r.Check(t.Context(), k.rotation, true); err == nil || !strings.Contains(err.Error(), azure.ProblemConsentMissing.KeyVaultAdvice()) {
		t.Errorf("failed with %v, want Key Vault's advice", err)
	}
	e := o.lastAudit(audit.ConnectionRotationFailed)
	if e.Target.Type != audit.TargetKeyVaultConnection || e.Target.Id != k.Id.String() || e.Details["failing"] != true || e.AppRegistrationId != nil || e.TeamId != nil {
		t.Errorf("audited %+v", e)
	}

	// A client secret Entra refuses gets none: nobody has it to save.
	kv.onToken = func(azure.Credentials) error {
		return &azure.ConnectionError{Problem: azure.ProblemInvalidSecret, Err: errors.New("fake")}
	}
	var refused *selfrotation.RotationError
	if _, err := r.Check(t.Context(), k.rotation, true); !errors.As(err, &refused) || !strings.HasPrefix(refused.Message, "Entra didn't accept the new client secret yet") ||
		strings.Contains(refused.Message, "save") || strings.Contains(refused.Message, "copied") {
		t.Errorf("refused, it failed with %v", err)
	}

	// Refused twice, then accepted once: it switches.
	calls := 0
	kv.asked = nil
	kv.onToken = func(azure.Credentials) error {
		if calls++; calls <= 2 {
			return &azure.ConnectionError{Problem: azure.ProblemInvalidSecret, Err: errors.New("fake")}
		}
		return nil
	}
	if got, err := r.Check(t.Context(), k.rotation, true); got != selfrotation.OutcomeRotated || err != nil || len(kv.asked) != 3 {
		t.Fatalf("once it's accepted: %s, %v, after %d tokens; want 3", got, err, len(kv.asked))
	}
	if sr := o.keyVaultConnectionOf(k.Id).SelfRotation; sr.Status != api.SelfRotationStatusScheduled || sr.LastError != nil || sr.ConsecutiveFailures != 0 {
		t.Errorf("recovered: %+v", sr)
	}
}

// saveWithOldAPI replaces k's client secret as an api from before self-rotation
// does, which leaves its self-rotation as it was.
func (o *bindingsOrg) saveWithOldAPI(k keyVaultApp, secret logging.Secret) {
	o.h.t.Helper()
	version, ciphertext, err := kvconn.SealClientSecret(o.h.keys, k.Id, secret)
	if err != nil {
		o.h.t.Fatal(err)
	}
	o.h.exec(`UPDATE key_vault_connections SET version = version + 1, client_secret_key_version = $2, client_secret_ciphertext = $3, client_secret_set_at = now() WHERE id = $1`,
		k.Id, version, ciphertext)
}

// TestKeyVaultSelfRotationMeanwhile covers what Organization admins do while a
// rotation waits for its tokens, and just after Graph created the client
// secret. Whatever it is, it wins: the rotation switches nothing it shouldn't,
// and leaves no client secret of its own in Entra while Lookout can remove it.
func TestKeyVaultSelfRotationMeanwhile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		what string
		do   func(o *bindingsOrg, k keyVaultApp) *response
		// secret is the one the connection then has: "" for the one it had, and
		// "new" for the one it rotated to.
		secret string
		// left is whether the one it created stays in Entra.
		left    bool
		outcome selfrotation.Outcome
	}{
		{"it's renamed", func(o *bindingsOrg, k keyVaultApp) *response {
			return o.patchKeyVaultConnection(k.Id, api.UpdateKeyVaultConnectionRequest{Version: k.Version, DisplayName: new("Writer")})
		}, "new", true, selfrotation.OutcomeRotated},
		{"its client secret is replaced", func(o *bindingsOrg, k keyVaultApp) *response {
			return o.patchKeyVaultConnection(k.Id, api.UpdateKeyVaultConnectionRequest{Version: k.Version, ClientSecret: new("entered-by-hand")})
		}, "entered-by-hand", false, selfrotation.OutcomeSkipped},
		{"its client secret is replaced, by an api that doesn't reset its self-rotation", func(o *bindingsOrg, k keyVaultApp) *response {
			o.saveWithOldAPI(k, "entered-by-hand")
			return o.h.get(o.avery.Client, keyVaultConnectionPath(k.Id))
		}, "entered-by-hand", false, selfrotation.OutcomeSkipped},
		{"it's turned off", func(o *bindingsOrg, k keyVaultApp) *response {
			return o.h.call(o.avery, http.MethodPut, keyVaultConnectionPath(k.Id)+"/self-rotation", api.SetSelfRotationRequest{Enabled: false})
		}, "", false, selfrotation.OutcomeSkipped},
		{"it's removed", func(o *bindingsOrg, k keyVaultApp) *response {
			return o.removeKeyVaultConnection(k.KeyVaultConnection)
		}, "gone", false, selfrotation.OutcomeSkipped},
	} {
		for _, at := range []string{"waiting for its tokens", "Graph has just answered"} {
			t.Run(tc.what+", "+at, func(t *testing.T) {
				parallel(t)
				o := newBindingsOrg(t)
				h := o.h
				h.spaceKeyVaultChecks()
				k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
				_, old := h.keyVaultCredentials(k.Id)
				var changed *response
				r, kv := h.keyVaultSelfRotator()
				if at == "waiting for its tokens" {
					kv.onToken = func(azure.Credentials) error {
						if changed == nil {
							changed = tc.do(o, k)
						}
						return nil
					}
				} else {
					r = h.selfRotator
					h.hooks.afterAddPassword = func(string) {
						h.hooks.afterAddPassword = nil
						changed = tc.do(o, k)
					}
				}
				if got, err := r.Check(t.Context(), k.rotation, false); got != selfrotation.OutcomeChecked || err != nil {
					t.Fatalf("first look: %s, %v", got, err)
				}
				got, err := r.Check(t.Context(), k.rotation, true)
				if changed == nil || changed.StatusCode/100 != 2 {
					t.Fatalf("the change: %+v", changed)
				}
				if got != tc.outcome || err != nil {
					t.Errorf("the rotation: %s, %v; want %s", got, err, tc.outcome)
				}
				keys := clientSecretKeyIDs(h.fakeApp(o.contoso, k.app.ObjectID))
				if tc.left != (len(keys) > 1) || !slices.Contains(keys, k.first.KeyID) {
					t.Errorf("the app registration has %v", keys)
				}
				if tc.secret == "gone" {
					if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1`, k.rotation); n != 0 {
						t.Error("its self-rotation outlived it")
					}
					return
				}
				_, creds := h.keyVaultCredentials(k.Id)
				switch {
				case tc.secret == "" && creds.ClientSecret != old.ClientSecret,
					tc.secret == "new" && (creds.ClientSecret == old.ClientSecret || h.graph.Tenant(creds).CheckToken(t.Context()) != nil),
					tc.secret == "entered-by-hand" && creds.ClientSecret != "entered-by-hand":
					t.Error("it doesn't have the client secret it should")
				}
				if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND pending_key_id IS NULL AND lease IS NULL`, k.rotation); n != 1 {
					t.Error("the rotation left a pending client secret or its lease")
				}
			})
		}
	}
	// Between looks: with a new client secret pending from a rotation that was
	// interrupted, which Lookout may or may not be able to remove, or with
	// none.
	for _, tc := range []string{"pending", "pending, and it can't be removed", "pending, and Read-only", "pending, and its Entra tenant removed", "none pending"} {
		t.Run("its client secret is replaced between looks, by an api that doesn't reset its self-rotation, "+tc, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
			h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
			keys := clientSecretKeyIDs(h.fakeApp(o.contoso, k.app.ObjectID))
			if tc != "none pending" {
				h.interruptKeyVaultSelfRotation(k)
				keys = clientSecretKeyIDs(h.fakeApp(o.contoso, k.app.ObjectID))
			}
			// The one entered expires long after the threshold.
			entered, err := h.graph.Tenant(azure.FakeConnection(o.contoso)).AddPassword(t.Context(), k.app.ObjectID, "entered", time.Now().AddDate(0, 0, 400))
			if err != nil {
				t.Fatal(err)
			}
			h.sync(o.contoso)
			removed := tc == "pending, and its Entra tenant removed"
			if removed {
				wantStatus(t, o.removeTenant(o.contoso), http.StatusNoContent)
			}
			o.saveWithOldAPI(k, entered.Value)
			left := tc != "pending" && tc != "none pending"
			switch tc {
			case "pending, and it can't be removed":
				h.graph.FailNextRemovePasswords(o.contoso, 4)
			case "pending, and Read-only":
				h.graph.SetWriteMode(o.contoso, azure.WriteModeReadOnly)
				h.exec(`UPDATE entra_tenants SET write_mode_checked_at = NULL WHERE tenant_id = $1`, o.contoso)
				h.sync(o.contoso)
			}
			added := h.graph.PasswordsAdded(o.contoso)
			// Within the old one's threshold, but not the new one's.
			h.shiftClock(80)
			h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeSkipped)
			if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND last_checked_at IS NULL`, k.rotation); n != 1 {
				t.Error("it isn't due another look")
			}
			h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
			if _, creds := h.keyVaultCredentials(k.Id); creds.ClientSecret != entered.Value {
				t.Error("it doesn't have the client secret that was entered")
			}
			sr := o.keyVaultConnectionOf(k.Id).SelfRotation
			if removed {
				// Nothing can tell Lookout which client secret it is.
				if sr.Status != api.SelfRotationStatusBlocked || sr.ExpiryStatus != api.SelfRotationExpiryStatusUnseen || sr.ClientSecretKeyId != nil || sr.ExpiresAt != nil || sr.FailingSince != nil {
					t.Errorf("it shows %+v, want it blocked and unseen", sr)
				}
			} else if sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != entered.KeyID || sr.ExpiresAt == nil || !sr.ExpiresAt.Equal(*entered.End) || sr.FailingSince != nil {
				t.Errorf("it shows %+v, want the client secret that was entered", sr)
			}
			if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND pending_key_id IS NULL`, k.rotation); n != 1 || h.graph.PasswordsAdded(o.contoso) != added {
				t.Error("the rotation that was pending goes on, or another started")
			}
			got := clientSecretKeyIDs(h.fakeApp(o.contoso, k.app.ObjectID))
			if pending := keys[len(keys)-1]; len(keys) == 2 && slices.Contains(got, pending) != left {
				t.Errorf("the app registration has %v; the pending one stays: %v", got, left)
			}
			if !slices.Contains(got, k.first.KeyID) || !slices.Contains(got, entered.KeyID) {
				t.Errorf("the app registration has %v", got)
			}
			if !left {
				h.mustSelfRotate(k.rotation, true, selfrotation.OutcomeRotated)
			}
		})
	}
	t.Run("its Entra tenant is removed", func(t *testing.T) {
		parallel(t)
		o := newBindingsOrg(t)
		h := o.h
		k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
		_, old := h.keyVaultCredentials(k.Id)
		r, kv := h.keyVaultSelfRotator()
		if got, err := r.Check(t.Context(), k.rotation, false); got != selfrotation.OutcomeChecked || err != nil {
			t.Fatalf("first look: %s, %v", got, err)
		}
		kv.onToken = func(azure.Credentials) error {
			kv.onToken = nil
			wantStatus(t, o.removeTenant(o.contoso), http.StatusNoContent)
			return nil
		}
		if got, err := r.Check(t.Context(), k.rotation, true); got != selfrotation.OutcomeFailed || err == nil {
			t.Errorf("the rotation: %s, %v; want a failure", got, err)
		}
		if _, creds := h.keyVaultCredentials(k.Id); creds.ClientSecret != old.ClientSecret || h.graph.Tenant(creds).CheckToken(t.Context()) != nil {
			t.Error("its old client secret isn't what it has, and working")
		}
		h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
		if sr := o.keyVaultConnectionOf(k.Id).SelfRotation; sr.Status != api.SelfRotationStatusBlocked || sr.Problem == nil || !strings.Contains(*sr.Problem, "no Entra tenant") {
			t.Errorf("the next look: %+v", sr)
		}
	})
}

// TestKeyVaultSelfRotationPending covers a rotation that was interrupted with
// its new client secret pending. The next look finishes it; turned off, it
// removes it unused; and when Lookout may no longer write to the app
// registration, or its Entra tenant is removed, Organization admins hear
// Self-rotation failed, once, and the old client secret goes on.
func TestKeyVaultSelfRotationPending(t *testing.T) {
	t.Parallel()
	pending := func(t *testing.T) (*bindingsOrg, keyVaultApp, uuid.UUID, azure.Credentials) {
		t.Helper()
		parallel(t)
		o := newBindingsOrg(t)
		h := o.h
		k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
		_, old := h.keyVaultCredentials(k.Id)
		r, kv := h.keyVaultSelfRotator()
		kv.onToken = func(azure.Credentials) error {
			return &azure.ConnectionError{Problem: azure.ProblemInvalidSecret, Err: errors.New("fake")}
		}
		if got, err := r.Check(t.Context(), k.rotation, false); got != selfrotation.OutcomeChecked || err != nil {
			t.Fatalf("first look: %s, %v", got, err)
		}
		h.graph.FailNextRemovePasswords(o.contoso, 4)
		if got, err := r.Check(t.Context(), k.rotation, true); got != selfrotation.OutcomeFailed || err == nil {
			t.Fatalf("interrupting it: %s, %v", got, err)
		}
		row, err := dbqOf(h).GetSelfRotation(t.Context(), k.rotation)
		if err != nil || row.PendingKeyID == nil {
			t.Fatalf("no client secret left pending: %v", err)
		}
		// It's sealed for this connection, and opens as its own.
		c, err := kvconn.OpenCredentials(dbqOf(h), h.keys, k.Id, k.TenantId, k.ClientId, *row.PendingKeyVersion, row.PendingCiphertext)
		if err != nil || c.ClientSecret == old.ClientSecret || kvconn.OpensClientSecret(h.keys, uuid.New(), *row.PendingKeyVersion, row.PendingCiphertext) {
			t.Fatalf("the pending client secret isn't the connection's: %v", err)
		}
		return o, k, *row.PendingKeyID, old
	}
	wantOld := func(t *testing.T, h *harness, k keyVaultApp, old azure.Credentials) {
		t.Helper()
		if _, now := h.keyVaultCredentials(k.Id); now.ClientSecret != old.ClientSecret || h.graph.Tenant(now).CheckToken(t.Context()) != nil {
			t.Error("its old client secret isn't what it has, and working")
		}
	}

	t.Run("finished", func(t *testing.T) {
		o, k, key, _ := pending(t)
		added := o.h.graph.PasswordsAdded(o.contoso)
		o.h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeRotated)
		if sr := o.keyVaultConnectionOf(k.Id).SelfRotation; sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != key || o.h.graph.PasswordsAdded(o.contoso) != added {
			t.Errorf("finishing it: %+v", sr)
		}
	})
	t.Run("turned off", func(t *testing.T) {
		o, k, key, old := pending(t)
		wantStatus(t, o.h.call(o.avery, http.MethodPut, keyVaultConnectionPath(k.Id)+"/self-rotation", api.SetSelfRotationRequest{Enabled: false}), http.StatusOK)
		o.h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
		if slices.Contains(clientSecretKeyIDs(o.h.fakeApp(o.contoso, k.app.ObjectID)), key) {
			t.Error("it's still in Entra")
		}
		if n := o.h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND pending_key_id IS NULL`, k.rotation); n != 1 {
			t.Error("it's still pending")
		}
		wantOld(t, o.h, k, old)
	})
	stuck := func(t *testing.T, o *bindingsOrg, k keyVaultApp, key uuid.UUID, blocked selfrotation.Blocked, problem string) {
		t.Helper()
		h := o.h
		for range 2 {
			h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
		}
		if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND blocked = $2 AND pending_key_id = $3`, k.rotation, string(blocked), key); n != 1 {
			t.Errorf("it isn't blocked with %s", blocked)
		}
		sr := o.keyVaultConnectionOf(k.Id).SelfRotation
		if sr.LastError == nil || !strings.Contains(*sr.LastError, key.String()) || sr.FailingSince == nil || sr.Status != api.SelfRotationStatusBlocked ||
			sr.Problem == nil || !strings.Contains(*sr.Problem, problem) {
			t.Errorf("stuck: %+v", sr)
		}
	}
	t.Run("Read-only", func(t *testing.T) {
		o, k, key, old := pending(t)
		h := o.h
		h.graph.SetWriteMode(o.contoso, azure.WriteModeReadOnly)
		h.exec(`UPDATE entra_tenants SET write_mode_checked_at = NULL WHERE tenant_id = $1`, o.contoso)
		h.sync(o.contoso)
		stuck(t, o, k, key, selfrotation.BlockedReadOnly, "owner of the Key Vault connection's app registration")
		if got := h.mailTo("Self-rotation failed: the Key Vault connection Vault writer"); len(got) != 1 {
			t.Errorf("%d Self-rotation failed emails, want 1", len(got))
		}
		wantOld(t, h, k, old)
	})
	t.Run("its Entra tenant removed", func(t *testing.T) {
		o, k, key, old := pending(t)
		wantStatus(t, o.removeTenant(o.contoso), http.StatusNoContent)
		stuck(t, o, k, key, selfrotation.BlockedNoEntraConnection, "no Entra tenant "+o.contoso.String()+" registered")
		wantOld(t, o.h, k, old)
		// Registered again, it goes on.
		o.h.registerFakeTenant(o.avery, "contoso", contosoSeed, "Contoso")
		o.h.sync(o.contoso)
		o.h.exec(`UPDATE connection_self_rotations SET last_attempt_at = now() - interval '1 day' WHERE id = $1`, k.rotation)
		o.h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeRotated)
		if sr := o.keyVaultConnectionOf(k.Id).SelfRotation; sr.Status != api.SelfRotationStatusScheduled || sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != key {
			t.Errorf("registered again: %+v", sr)
		}
	})
	t.Run("removed", func(t *testing.T) {
		o, k, key, _ := pending(t)
		wantStatus(t, o.removeKeyVaultConnection(k.KeyVaultConnection), http.StatusNoContent)
		if n := o.h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1`, k.rotation); n != 0 {
			t.Error("its self-rotation outlived it")
		}
		o.h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeSkipped)
		// Removing it changes nothing in Entra.
		if !slices.Contains(clientSecretKeyIDs(o.h.fakeApp(o.contoso, k.app.ObjectID)), key) {
			t.Error("removing it deleted a client secret")
		}
	})
}

// TestKeyVaultSelfRotationWriteAccess covers what the Entra connection of the
// same Entra tenant must be able to do: in Owned-only mode, own the app
// registration. Until it does, Lookout says how to fix it, and sends Expiry
// warnings at the Organization default offsets.
func TestKeyVaultSelfRotationWriteAccess(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	fabr := o.fabr
	k := o.addKeyVaultApp(fabr, "Vault writer", 180)
	added := h.graph.PasswordsAdded(fabr)
	own := func(owners ...uuid.UUID) {
		t.Helper()
		h.graph.SetOwners(fabr, k.app.ObjectID, owners)
		h.exec(`UPDATE entra_tenants SET delta_link = NULL, owners_refreshed_at = NULL WHERE tenant_id = $1`, fabr)
		h.sync(fabr)
	}
	own()
	h.mustSelfRotate(k.rotation, true, selfrotation.OutcomeChecked)
	sr := o.keyVaultConnectionOf(k.Id).SelfRotation
	sp := h.graph.ServicePrincipalID(fabr)
	if sr.Status != api.SelfRotationStatusBlocked || sr.Problem == nil || sr.ExpiryStatus != api.SelfRotationExpiryStatusKnown || h.graph.PasswordsAdded(fabr) != added {
		t.Fatalf("without ownership: %+v, want blocked", sr)
	}
	for _, want := range []string{"Owned-only", "the Key Vault connection's app registration", "az ad app owner add --id " + k.ClientId.String() + " --owner-object-id " + sp.String()} {
		if !strings.Contains(*sr.Problem, want) {
			t.Errorf("the problem doesn't say %q:\n%s", want, *sr.Problem)
		}
	}
	// The list gives the same advice.
	for _, c := range o.connections().Connections {
		if c.SelfRotation.Problem == nil || *c.SelfRotation.Problem != *sr.Problem {
			t.Errorf("listed: %+v", c.SelfRotation)
		}
	}
	for _, days := range []int{155, 155, 170, 181} {
		h.shiftClock(days)
		h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
	}
	if got := h.mailTo("Expiry warning: the Key Vault connection Vault writer"); len(got) != 2 {
		t.Errorf("%d Expiry warnings, want 2", len(got))
	}
	if got := h.mailTo("Expired: the Key Vault connection Vault writer"); !slices.Equal(got, []string{"avery@contoso.example"}) {
		t.Errorf("Expired went to %v, want the Organization admin once", got)
	}
	// Self-rotation is on, so the warnings don't say to turn it on.
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = 'connection_expiry_warning' AND (data->>'selfRotationOff')::bool`); n != 0 {
		t.Errorf("%d Expiry warnings say self-rotation is off, want none", n)
	}
	own(sp)
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeRotated)
}

// TestKeyVaultSelfRotationToggle covers turning a Key Vault connection's
// self-rotation off and on: only Organization admins can, for one connection
// at a time, it's audited, and while it's off Lookout warns instead of
// rotating. It's no change to the connection's settings.
func TestKeyVaultSelfRotationToggle(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 180)
	other := o.addKeyVaultApp(o.contoso, "Other writer", 180)
	path := keyVaultConnectionPath(k.Id) + "/self-rotation"
	off, on := api.SetSelfRotationRequest{Enabled: false}, api.SetSelfRotationRequest{Enabled: true}
	wantStatus(t, h.call(o.blake, http.MethodPut, path, off), http.StatusForbidden)
	wantStatus(t, h.call(o.avery, http.MethodPut, keyVaultConnectionPath(uuid.New())+"/self-rotation", off), http.StatusNotFound)
	for range 2 {
		// Saving the same again changes and records nothing.
		res := h.call(o.avery, http.MethodPut, path, off)
		wantStatus(t, res, http.StatusOK)
		if sr := decode[api.SelfRotation](t, res); sr.Enabled || sr.Status != api.SelfRotationStatusDisabled {
			t.Fatalf("turned off: %+v", sr)
		}
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1`, string(audit.SelfRotationChanged)); n != 1 {
		t.Errorf("audited %d times, want once", n)
	}
	if e := o.lastAudit(audit.SelfRotationChanged); e.Target.Type != audit.TargetKeyVaultConnection || e.Target.Id != k.Id.String() || e.Details["enabled"] != false ||
		e.Details["displayName"] != "Vault writer" || e.Details["connection"] != "key_vault" || e.EntraTenantId == nil || *e.EntraTenantId != o.contoso {
		t.Errorf("audited %+v", e)
	}
	if got := o.keyVaultConnectionOf(k.Id); got.Version != k.Version || !o.keyVaultConnectionOf(other.Id).SelfRotation.Enabled {
		t.Errorf("version %d, and the other connection is off: %+v", got.Version, o.keyVaultConnectionOf(other.Id).SelfRotation)
	}
	added := h.graph.PasswordsAdded(o.contoso)
	h.shiftClock(160)
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(other.rotation, false, selfrotation.OutcomeRotated)
	if h.graph.PasswordsAdded(o.contoso) != added+1 {
		t.Error("rotated while it was off")
	}
	if got := h.mailTo("Expiry warning: the Key Vault connection Vault writer"); len(got) != 1 {
		t.Errorf("%d Expiry warnings while it's off, want 1", len(got))
	}
	// It says that self-rotation is off, so that it can say to turn it on.
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = 'connection_expiry_warning' AND (data->>'selfRotationOff')::bool`); n != 1 {
		t.Errorf("%d Expiry warnings say self-rotation is off, want 1", n)
	}
	wantStatus(t, h.call(o.avery, http.MethodPut, path, on), http.StatusOK)
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeRotated)

	// One the worker hasn't looked at yet can be turned off too.
	c := h.addKeyVaultConnection(o.avery, "Third writer", uuid.New(), uuid.New(), "third")
	res := h.call(o.avery, http.MethodPut, keyVaultConnectionPath(c.Id)+"/self-rotation", off)
	wantStatus(t, res, http.StatusOK)
	if sr := o.keyVaultConnectionOf(c.Id).SelfRotation; sr.Enabled || sr.Status != api.SelfRotationStatusDisabled {
		t.Errorf("before its first look: %+v", sr)
	}
}

// TestKeyVaultSelfRotationLosesTrack covers a stored client secret that none of
// the app registration's matches, and client secrets Graph created without
// saying so: the one Lookout finds by its name and expiry is deleted, or under
// Report only reported to Organization admins alone.
func TestKeyVaultSelfRotationLosesTrack(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
	keys := clientSecretKeyIDs(h.fakeApp(o.contoso, k.app.ObjectID))
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
	h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
	var failure *selfrotation.RotationError
	if _, err := h.selfRotate(k.rotation, true); !errors.As(err, &failure) || !strings.Contains(failure.Message, "found and removed them") {
		t.Fatalf("a lost answer: %v", err)
	}
	if got := clientSecretKeyIDs(h.fakeApp(o.contoso, k.app.ObjectID)); !slices.Equal(got, keys) {
		t.Errorf("the app registration has %v, want only %v", got, keys)
	}
	h.setOrphanHandling(o.avery, api.ReportOnly)
	h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
	if _, err := h.selfRotate(k.rotation, true); !errors.As(err, &failure) || !strings.Contains(failure.Message, "reported them as orphaned") {
		t.Fatalf("a lost answer under Report only: %v", err)
	}
	if got := h.mailTo("Orphaned client secret: Vault writer"); !slices.Equal(got, []string{"avery@contoso.example"}) {
		t.Errorf("the orphaned client secret was emailed to %v, want the Organization admin", got)
	}

	// Its own client secret is gone from Entra: unknown, and not rotated.
	h.graph.RemoveClientSecret(o.contoso, k.app.ObjectID, k.first.KeyID)
	h.sync(o.contoso)
	added := h.graph.PasswordsAdded(o.contoso)
	for range 2 {
		h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
	}
	sr := o.keyVaultConnectionOf(k.Id).SelfRotation
	if sr.ExpiryStatus != api.SelfRotationExpiryStatusNotFound || sr.Problem == nil || !strings.Contains(*sr.Problem, "the Key Vault connection's app registration") || sr.ExpiresAt != nil {
		t.Errorf("not found: %+v", sr)
	}
	if got := h.mailTo("Expiry unknown: the Key Vault connection Vault writer"); len(got) != 1 || h.graph.PasswordsAdded(o.contoso) != added {
		t.Errorf("%d expiry-unknown notices, want 1", len(got))
	}
}

// TestKeyVaultSelfRotationSweep covers the sweep of a Key Vault connection's
// app registration: its stored, pending and superseded client secrets are
// never an orphan of it, even were their attempts never resolved.
func TestKeyVaultSelfRotationSweep(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
	h.mustSelfRotate(k.rotation, true, selfrotation.OutcomeRotated)
	app := findApp(h.appRegistrations(o.avery, "contoso", ""), "Vault writer")
	name := "Lookout: self-rotation " + time.Now().UTC().Format(time.DateOnly)
	pending := h.plantOrphan(o.contoso, k.app.ObjectID, app.Id, name)
	h.exec(`UPDATE connection_self_rotations SET pending_key_id = $2, pending_end_at = $3, pending_key_version = 1, pending_ciphertext = '\x00' WHERE id = $1`,
		k.rotation, pending.KeyID, *pending.End)
	h.unresolveAttempts()
	stored := clientSecretKeyIDs(h.fakeApp(o.contoso, k.app.ObjectID))
	if len(stored) != 3 {
		t.Fatalf("the app registration has %v, want the superseded, stored and pending client secrets", stored)
	}
	h.setOrphanHandling(o.avery, api.Delete)
	h.rereadLater(o.contoso, sweepLater)
	if got := clientSecretKeyIDs(h.fakeApp(o.contoso, k.app.ObjectID)); !slices.Equal(got, stored) {
		t.Fatalf("the sweep deleted one of the connection's own client secrets: %v, was %v", got, stored)
	}
	// Were it nobody's, it would go.
	h.exec(`UPDATE connection_self_rotations SET pending_key_id = NULL, pending_end_at = NULL, pending_key_version = NULL, pending_ciphertext = NULL WHERE id = $1`, k.rotation)
	h.rereadLater(o.contoso, sweepLater)
	if slices.Contains(clientSecretKeyIDs(h.fakeApp(o.contoso, k.app.ObjectID)), pending.KeyID) {
		t.Error("an orphan stayed, so the test proves nothing")
	}
}

// TestSelfRotationOfConnectionsTogether covers the Entra connection, the Mail
// connection and several Key Vault connections of one Entra tenant, and one of
// another: each rotates its own app registration's client secret, and no
// other's, and is tracked on its own.
func TestSelfRotationOfConnectionsTogether(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	mail, _ := (&selfRotationOrg{masterListOrg: o.masterListOrg, orgID: o.orgID}).mailApp(90, true)
	first := o.addKeyVaultApp(o.contoso, "First writer", 90)
	second := o.addKeyVaultApp(o.contoso, "Second writer", 90)
	third := o.addKeyVaultApp(o.fabr, "Third writer", 90)
	entraID, mailID := h.entraSelfRotationID(o.contoso), h.mailSelfRotationID(o.orgID)
	ids := map[string]uuid.UUID{"entra": entraID, "mail": mailID, "first": first.rotation, "second": second.rotation, "third": third.rotation}
	apps := map[string]struct{ tenant, object uuid.UUID }{
		"entra": {o.contoso, connectionAppID(o.contoso)}, "mail": {o.contoso, mail.ObjectID}, "first": {o.contoso, first.app.ObjectID},
		"second": {o.contoso, second.app.ObjectID}, "third": {o.fabr, third.app.ObjectID},
	}
	secrets := func() map[string]int {
		out := map[string]int{}
		for what, a := range apps {
			out[what] = len(h.fakeApp(a.tenant, a.object).ClientSecrets)
		}
		return out
	}
	// The scheduler's list is each, once.
	due, err := selfrotation.Due(t.Context(), dbqOf(h))
	if err != nil {
		t.Fatal(err)
	}
	for what, id := range ids {
		if n := len(slices.DeleteFunc(slices.Clone(due), func(d uuid.UUID) bool { return d != id })); n != 1 {
			t.Errorf("%s is due %d times", what, n)
		}
		h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	}
	for what, id := range ids {
		before := secrets()
		h.mustSelfRotate(id, true, selfrotation.OutcomeRotated)
		before[what]++
		if got := secrets(); fmt.Sprint(got) != fmt.Sprint(before) {
			t.Errorf("rotating %s changed the app registrations to %v, want %v", what, got, before)
		}
	}
	for _, k := range []keyVaultApp{first, second, third} {
		_, creds := h.keyVaultCredentials(k.Id)
		if creds.ClientSecret == k.first.Value || h.graph.Tenant(creds).CheckToken(t.Context()) != nil {
			t.Errorf("%s isn't on its own new client secret", k.DisplayName)
		}
		if sr := o.keyVaultConnectionOf(k.Id).SelfRotation; len(sr.SupersededClientSecrets) != 1 || sr.SupersededClientSecrets[0].KeyId != k.first.KeyID {
			t.Errorf("%s tracks %+v", k.DisplayName, sr.SupersededClientSecrets)
		}
	}
	// A new client secret for one resets it alone.
	h.spaceKeyVaultChecks()
	wantStatus(t, o.patchKeyVaultConnection(first.Id, api.UpdateKeyVaultConnectionRequest{Version: first.Version, ClientSecret: new("entered-by-hand")}), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE expiry_status = 'unchecked' AND id <> $1 AND id = ANY ($2)`, first.rotation,
		[]uuid.UUID{entraID, mailID, second.rotation, third.rotation}); n != 0 {
		t.Errorf("replacing one's client secret reset %d others", n)
	}
	// Every look queued after a sync is of connections in that Entra tenant.
	h.exec(`UPDATE connection_self_rotations SET last_checked_at = NULL`)
	h.sync(o.contoso)
	looked := h.selfRotateQueued()
	for what, id := range ids {
		if slices.Contains(looked, id) != (what != "third") {
			t.Errorf("after Contoso's sync, %s was looked at: %v", what, slices.Contains(looked, id))
		}
	}
}

// TestKeyVaultSelfRotationStaysInItsOrganization covers Fabrikam Holdings
// adding Key Vault connections in the Entra tenant that Contoso registered, one
// of them with the client ID of one of Contoso's, and knowing a client secret
// of it: to Fabrikam Holdings that Entra tenant isn't registered, so nothing is
// rotated through Contoso's Entra connection, or read through it, and what it
// says doesn't tell whether anyone has registered it. Contoso's is unmoved.
func TestKeyVaultSelfRotationStaysInItsOrganization(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	ours := o.addKeyVaultApp(o.contoso, "Vault writer", 20)
	h.createOrg(o.avery, "Fabrikam Holdings", "holdings")
	add := func(name string, tenant, client uuid.UUID, secret string) api.KeyVaultConnection {
		t.Helper()
		res := h.call(o.avery, http.MethodPost, "/api/v1/orgs/holdings/key-vault-connections", api.CreateKeyVaultConnectionRequest{
			DisplayName: name, TenantId: tenant, ClientId: client, ClientSecret: &secret,
		})
		wantStatus(t, res, http.StatusCreated)
		return decode[api.KeyVaultConnection](t, res)
	}
	same := add("Same app", o.contoso, ours.ClientId, ours.first.Value.Reveal())
	entra := add("Their Entra connection", o.contoso, contosoSeed.ClientID, contosoSeed.ClientSecret)
	nobody := uuid.New()
	nowhere := add("Nobody's", nobody, uuid.New(), "nobody's")

	// Contoso's, and theirs, are all due, and Contoso's Entra connection could
	// write to each.
	added := h.graph.PasswordsAdded(o.contoso)
	graph := &credentialGraph{Graph: h.graph}
	r := h.selfRotatorWith(graph)
	views := map[string]api.SelfRotation{}
	for _, c := range []api.KeyVaultConnection{same, entra, nowhere} {
		id := h.keyVaultSelfRotationID(c.Id)
		for _, force := range []bool{false, true} {
			if got, err := r.Check(t.Context(), id, force); got != selfrotation.OutcomeChecked || err != nil {
				t.Errorf("%s: %s, %v", c.DisplayName, got, err)
			}
		}
		res := h.get(o.avery.Client, "/api/v1/orgs/holdings/key-vault-connections/"+c.Id.String())
		wantStatus(t, res, http.StatusOK)
		views[c.DisplayName] = decode[api.KeyVaultConnection](t, res).SelfRotation
		if row, err := dbqOf(h).GetSelfRotation(t.Context(), id); err != nil || row.Blocked == nil || *row.Blocked != string(selfrotation.BlockedNoEntraConnection) ||
			row.ExpiryStatus != selfrotation.ExpiryUnseen || row.KeyID != nil || row.EndAt != nil {
			t.Errorf("%s: %+v, %v", c.DisplayName, row, err)
		}
	}
	if h.graph.PasswordsAdded(o.contoso) != added || len(graph.used) != 0 {
		t.Errorf("%d client secrets created, and Graph called for %v", h.graph.PasswordsAdded(o.contoso)-added, graph.used)
	}
	// It reads the same whether or not another Organization registered it.
	blank := func(c api.KeyVaultConnection) string {
		s := views[c.DisplayName]
		if s.Problem == nil {
			t.Fatalf("%s: %+v", c.DisplayName, s)
		}
		return strings.NewReplacer(c.TenantId.String(), "T", c.ClientId.String(), "C").Replace(fmt.Sprint(*s.Problem, s.Status, s.ExpiryStatus))
	}
	if blank(same) != blank(nowhere) || blank(entra) != blank(nowhere) {
		t.Errorf("what it says tells whether another Organization registered the Entra tenant:\n%s\n%s\n%s", blank(same), blank(entra), blank(nowhere))
	}
	// Nor does a sync of it queue a look at theirs.
	h.exec(`UPDATE connection_self_rotations SET last_checked_at = NULL`)
	h.sync(o.contoso)
	for _, id := range h.selfRotateQueued() {
		if n := h.count(`SELECT count(*) FROM connection_self_rotations s JOIN organizations o ON o.id = s.organization_id WHERE s.id = $1 AND o.slug = 'contoso'`, id); n != 1 {
			t.Error("Contoso's sync looked at another Organization's connection")
		}
	}

	// Contoso's rotates, and theirs, still on the old client secret, learns
	// nothing. Its app registration, in Contoso's master list, shows only
	// Contoso's.
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND last_rotated_at IS NOT NULL`, ours.rotation); n != 1 {
		h.mustSelfRotate(ours.rotation, true, selfrotation.OutcomeRotated)
	}
	if _, creds := h.keyVaultCredentials(same.Id); creds.ClientSecret != ours.first.Value {
		t.Error("another Organization's connection changed")
	}
	shown := findApp(h.appRegistrations(o.avery, "contoso", ""), "Vault writer")
	if shown == nil || shown.SelfRotation == nil || shown.SelfRotation.LastRotatedAt == nil {
		t.Fatalf("Contoso's: %+v", shown)
	}
	// Turning theirs off changes nothing of Contoso's, and theirs manages
	// nothing of it.
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/holdings/key-vault-connections/"+same.Id.String()+"/self-rotation", api.SetSelfRotationRequest{Enabled: false}), http.StatusOK)
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/holdings/key-vault-connections/"+ours.Id.String()+"/self-rotation", api.SetSelfRotationRequest{Enabled: false}), http.StatusNotFound)
	if sr := o.keyVaultConnectionOf(ours.Id).SelfRotation; !sr.Enabled {
		t.Errorf("Contoso's was turned off: %+v", sr)
	}
	wantStatus(t, h.call(o.avery, http.MethodPut, keyVaultConnectionPath(ours.Id)+"/self-rotation", api.SetSelfRotationRequest{Enabled: false}), http.StatusOK)
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/holdings/key-vault-connections/"+same.Id.String()+"/self-rotation", api.SetSelfRotationRequest{Enabled: true}), http.StatusOK)
	if shown := findApp(h.appRegistrations(o.avery, "contoso", ""), "Vault writer"); shown.Managed {
		t.Error("another Organization's connection manages Contoso's app registration")
	}
	// Emails about theirs go to their admins, and name nothing of Contoso's.
	for _, kind := range []notify.Kind{notify.KindConnectionExpiryUnknown, notify.KindConnectionRotated} {
		var holdings int
		if err := h.pool.QueryRow(t.Context(), `SELECT count(*) FROM notification_events e JOIN organizations o ON o.id = e.organization_id
			WHERE o.slug = 'holdings' AND e.kind = $1 AND (e.data::text LIKE '%Contoso%' OR e.data::text LIKE '%' || $2 || '%')`, string(kind), ours.Id.String()).Scan(&holdings); err != nil || holdings != 0 {
			t.Errorf("%d %s events of the other Organization's name Contoso's: %v", holdings, kind, err)
		}
	}
}

// TestKeyVaultSelfRotationIsForAdmins covers who learns of a Key Vault
// connection's self-rotation and its problems: Organization admins, and nobody
// else, whichever path reaches them, not even a Team that claims the app
// registration once the connection's removed.
func TestKeyVaultSelfRotationIsForAdmins(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	o.addDana()
	k := o.addKeyVaultApp(o.contoso, "Zebra", 90)
	// Other words than its app registration's, which every member sees.
	h.graph.RenameApplication(o.contoso, k.app.ObjectID, "Contoso Writer")
	h.sync(o.contoso)
	v := o.registerOn("Payments production", testVault, keyVaultRef(k.Id))
	o.onVault(v)
	o.mustRotate()
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(k.rotation, true, selfrotation.OutcomeRotated)
	// Failing, expired, unreadable, with an orphan and unable to be seen.
	h.keyVault.RejectConnection(k.ClientId, azure.ProblemInvalidSecret)
	for range selfrotation.MaxFailures {
		if _, err := h.selfRotate(k.rotation, true); err == nil {
			t.Fatal("it rotated")
		}
	}
	h.keyVault.RejectConnection(k.ClientId, "")
	wantStatus(t, h.call(o.avery, http.MethodPut, keyVaultConnectionPath(k.Id)+"/self-rotation", api.SetSelfRotationRequest{Enabled: false}), http.StatusOK)
	h.shiftClock(400)
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
	app := findApp(h.appRegistrations(o.avery, "contoso", ""), "Contoso Writer")
	h.exec(`UPDATE connection_self_rotations SET end_at = now() - interval '1 day', blocked = 'read_only' WHERE id = $1`, k.rotation)
	h.exec(`UPDATE key_vault_connections SET client_secret_unreadable_at = now(), client_secret_unreadable_reason = 'unreadable' WHERE id = $1`, k.Id)
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id, found_at)
		SELECT app_registration_id, $2, key_id, now() FROM client_secrets WHERE app_registration_id = $1 AND NOT superseded LIMIT 1`, app.Id, o.orgID)
	if app.SelfRotation == nil || app.SelfRotation.FailingSince == nil || app.SelfRotation.LastError == nil {
		t.Fatalf("to an Organization admin: %+v", app.SelfRotation)
	}

	leaks := []string{k.Id.String(), "Zebra", "key_vault_connection.", "self-rotation", "Self-rotation", "connection.rotat", `"selfRotation":{`, *app.SelfRotation.LastError}
	team := teamPath("contoso", o.payments.Id)
	for as, br := range map[string]*browser{"Team owner": o.blake, "Team member": o.dana} {
		for _, path := range []string{
			appPath(app.Id), team + "/activity?limit=100", team + "/key-vaults", appPath(o.hr.Id), appPath(o.hr.Id) + "/activity?limit=100",
			"/api/v1/orgs/contoso/app-registration-summary?includeConnections=true", "/api/v1/orgs/contoso/app-registrations?name=Contoso+Writer",
		} {
			got := h.get(br.Client, path)
			wantStatus(t, got, http.StatusOK)
			for _, leak := range leaks {
				// The display names Lookout gives its client secrets are Entra's.
				if strings.Contains(strings.ReplaceAll(string(got.Body), "Lookout: self-rotation", ""), leak) {
					t.Errorf("%s %s says %q: %s", as, path, leak, got.Body)
				}
			}
		}
		wantError(t, h.get(br.Client, keyVaultConnectionPath(k.Id)), http.StatusForbidden, "organization_admin_required")
	}

	// Digests: the Admin version of the Organization digest lists its problems;
	// the Member version and the Team digest don't, nor count its orphan.
	digestOf := func(send func() *response, kind notify.Kind) []string {
		t.Helper()
		wantStatus(t, send(), http.StatusOK)
		return attentionOf(h.lastDigest(kind))
	}
	admin := digestOf(func() *response { return h.sendOrganizationDigest(o.avery, api.Self) }, notify.KindOrganizationDigest)
	for _, want := range []string{
		"Self-rotation failing: Zebra (Key Vault connection)", "Client secret expired: Zebra (Key Vault connection)", "Client secret unreadable: Zebra (Key Vault connection)",
	} {
		if !slices.Contains(admin, want) {
			t.Errorf("the Admin version needs attention for %q, want %q", admin, want)
		}
	}
	member := digestOf(func() *response { return h.sendOrganizationDigest(o.dana, api.Self) }, notify.KindOrganizationDigest)
	teamDigest := digestOf(func() *response {
		return h.call(o.blake, http.MethodPost, team+"/digest/send", api.SendDigestRequest{To: api.Self})
	}, notify.KindTeamDigest)
	for what, got := range map[string][]string{"the Member version": member, "the Team digest": teamDigest} {
		if slices.ContainsFunc(got, func(s string) bool {
			return strings.Contains(s, "Zebra") || strings.Contains(s, "Key Vault connection") || strings.Contains(s, "Contoso Writer") || strings.HasPrefix(s, "Orphaned")
		}) {
			t.Errorf("%s needs attention for %q", what, got)
		}
	}
	// Every email about it went to the Organization admin alone.
	h.deliverAll()
	about := 0
	for _, s := range h.mail.Sent() {
		if strings.Contains(s.Message.Subject+s.Message.Text+s.Message.HTML, "Zebra") {
			about++
			if !strings.EqualFold(s.Message.To, "avery@contoso.example") {
				t.Errorf("%q went to %s", s.Message.Subject, s.Message.To)
			}
		}
	}
	if about < 3 {
		t.Errorf("%d emails name it, so the test proves little", about)
	}

	// A Team that claims the app registration once the connection's gone sees
	// nothing of it in its Activity.
	wantStatus(t, h.call(o.avery, http.MethodPatch, keyVaultPath(v.Id), api.UpdateRegisteredVaultRequest{
		Version: o.vaultDetail(v.Id).Vault.Version, Connection: &api.VaultConnectionRef{Kind: api.VaultConnectionKindEntra, Id: o.contoso},
	}), http.StatusOK)
	wantStatus(t, o.removeKeyVaultConnection(k.KeyVaultConnection), http.StatusNoContent)
	wantStatus(t, h.claim(o.avery, app.Id, o.payments.Id), http.StatusOK)
	for _, path := range []string{appPath(app.Id) + "/activity?limit=100", team + "/activity?limit=100"} {
		got := h.get(o.blake.Client, path)
		wantStatus(t, got, http.StatusOK)
		for _, leak := range []string{k.Id.String(), "Zebra", "key_vault", "connection.", "Key Vault connection"} {
			if strings.Contains(strings.ReplaceAll(string(got.Body), "key_vault.", ""), leak) {
				t.Errorf("once claimed, %s says %q: %s", path, leak, got.Body)
			}
		}
	}
}

// TestKeyVaultSelfRotationManagesItsApp covers the app registration of a Key
// Vault connection: it's managed while its self-rotation is on, as other
// connections', in the master list, its filter and the summary, whichever
// Entra tenant the connection signs in to. Of two connections with one client
// ID, either manages it.
func TestKeyVaultSelfRotationManagesItsApp(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	want := func(when string, managed bool) {
		t.Helper()
		a := h.appRegistration(o.avery, "contoso", o.export.Id).AppRegistration
		count := func(query string) int {
			return len(slices.DeleteFunc(h.appRegistrations(o.blake, "contoso", query), func(a api.AppRegistration) bool { return a.Id != o.export.Id }))
		}
		if a.Managed != managed || (count("managed=true") == 1) != managed || (count("managed=false") == 1) == managed {
			t.Errorf("%s: managed %v, listed with managed=true %d times and managed=false %d times; want %v", when, a.Managed, count("managed=true"), count("managed=false"), managed)
		}
		res := h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registration-summary")
		wantStatus(t, res, http.StatusOK)
		if c := decode[api.AppRegistrationSummary](t, res).AppRegistrations; c.Unmanaged != len(h.appRegistrations(o.blake, "contoso", "managed=false")) {
			t.Errorf("%s: the summary counts %d unmanaged", when, c.Unmanaged)
		}
	}
	toggle := func(c api.KeyVaultConnection, enabled bool) {
		t.Helper()
		wantStatus(t, h.call(o.avery, http.MethodPut, keyVaultConnectionPath(c.Id)+"/self-rotation", api.SetSelfRotationRequest{Enabled: enabled}), http.StatusOK)
	}
	want("before there's one", false)
	c := h.addKeyVaultConnection(o.avery, "Export writer", o.contoso, o.export.AppId, "export")
	want("before the worker's first look", true)
	h.mustSelfRotate(h.keyVaultSelfRotationID(c.Id), false, selfrotation.OutcomeChecked)
	want("looked at", true)
	toggle(c, false)
	want("off", false)
	elsewhere := h.addKeyVaultConnection(o.avery, "Export elsewhere", uuid.New(), o.export.AppId, "export")
	want("another with its client ID", true)
	if sr := h.appRegistration(o.avery, "contoso", o.export.Id).AppRegistration.SelfRotation; sr == nil || sr.Status != api.SelfRotationStatusDisabled {
		t.Errorf("shown: %+v, want the one of its own Entra tenant", sr)
	}
	toggle(elsewhere, false)
	want("both off", false)
	toggle(c, true)
	want("on again", true)
	h.exec(`UPDATE connection_self_rotations SET blocked = 'read_only'`)
	want("blocked", true)
	wantStatus(t, o.removeKeyVaultConnection(elsewhere), http.StatusNoContent)
	wantStatus(t, o.removeKeyVaultConnection(c), http.StatusNoContent)
	want("removed", false)
}

// TestKeyVaultSelfRotationConstraints covers what the database refuses of a Key
// Vault connection's self-rotation, whatever the code does.
func TestKeyVaultSelfRotationConstraints(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	c := o.writer(o.contoso)
	id := h.keyVaultSelfRotationID(c.Id)
	other := h.createOrg(o.avery, "Fabrikam Holdings", "holdings")
	for what, q := range map[string]string{
		"a second one":                         `INSERT INTO connection_self_rotations (organization_id, connection, key_vault_connection_id) SELECT organization_id, connection, key_vault_connection_id FROM connection_self_rotations WHERE id = '` + id.String() + `'`,
		"another Organization's":               `UPDATE connection_self_rotations SET organization_id = '` + other.Id.String() + `' WHERE id = '` + id.String() + `'`,
		"one of no connection":                 `UPDATE connection_self_rotations SET key_vault_connection_id = NULL WHERE id = '` + id.String() + `'`,
		"one of another kind":                  `UPDATE connection_self_rotations SET connection = 'mail', mail_organization_id = organization_id WHERE id = '` + id.String() + `'`,
		"an Entra connection's that names one": `UPDATE connection_self_rotations SET key_vault_connection_id = '` + c.Id.String() + `' WHERE connection = 'entra'`,
	} {
		if _, err := h.pool.Exec(t.Context(), q); err == nil {
			t.Errorf("the database took %s", what)
		}
	}
}

// TestKeyVaultSelfRotationMigration covers migrating down past Key Vault
// connections' self-rotation: the connections stay, with the client secrets
// they rotated to, and the schema is what it was before.
func TestKeyVaultSelfRotationMigration(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
	h.mustSelfRotate(k.rotation, true, selfrotation.OutcomeRotated)
	entraID, mailID := h.entraSelfRotationID(o.contoso), h.mailSelfRotationID(o.orgID)
	_, creds := h.keyVaultCredentials(k.Id)
	schema := schemaOf(t, h.db.Owner)
	h.migrateTo(45)
	never := dbtest.New(t)
	(&harness{t: t, db: never}).migrateTo(45)
	wantSameSchema(t, "migrated down", schemaOf(t, h.db.Owner), schemaOf(t, never.Owner))
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id IN ($1, $2)`, entraID, mailID); n != 2 {
		t.Errorf("%d of the other connections' self-rotations are left", n)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE connection NOT IN ('entra', 'mail')`); n != 0 {
		t.Errorf("%d Key Vault connections' are left", n)
	}
	h.migrateToLatest()
	wantSameSchema(t, "migrated up again", schemaOf(t, h.db.Owner), schema)
	if _, now := h.keyVaultCredentials(k.Id); now.ClientSecret != creds.ClientSecret {
		t.Error("migrating changed its client secret")
	}
	// It starts afresh, knowing the client secret again by its hint.
	k.rotation = h.keyVaultSelfRotationID(k.Id)
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
	if sr := o.keyVaultConnectionOf(k.Id).SelfRotation; sr.Status != api.SelfRotationStatusScheduled {
		t.Errorf("after migrating up again: %+v", sr)
	}
}

// interruptKeyVaultSelfRotation leaves k's self-rotation as a worker under the
// harness's master key does if it stops mid-rotation: a new client secret
// created in Entra and stored, sealed, as pending, under a lease that has
// expired. It returns its value.
func (h *harness) interruptKeyVaultSelfRotation(k keyVaultApp) logging.Secret {
	h.t.Helper()
	created, err := h.graph.Tenant(azure.FakeConnection(k.TenantId)).AddPassword(h.t.Context(), k.app.ObjectID, "Lookout: self-rotation", time.Now().AddDate(0, 0, 180))
	if err != nil {
		h.t.Fatal(err)
	}
	version, ciphertext, err := kvconn.SealClientSecret(h.keys, k.Id, created.Value)
	if err != nil {
		h.t.Fatal(err)
	}
	h.exec(`UPDATE connection_self_rotations
		SET pending_key_id = $2, pending_end_at = $3, pending_key_version = $4, pending_ciphertext = $5,
		    lease = gen_random_uuid(), started_at = now() - interval '1 day', attempt_name = 'Lookout: self-rotation', attempt_end = $3
		WHERE id = $1`, k.rotation, created.KeyID, *created.End, version, ciphertext)
	return created.Value
}

// TestKeyVaultSelfRotationUnderNewMasterKey covers retiring a master key while
// a Key Vault connection's self-rotation is pending: the start-up reseal
// reseals the pending client secret, and a switch to one sealed under an older
// key reseals it too, so the connection opens once the old key is dropped. One
// that was tampered with is skipped, and fails only its own rotation.
func TestKeyVaultSelfRotationUnderNewMasterKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []string{"resealed at start", "resealed as it switches", "tampered with"} {
		t.Run(tc, func(t *testing.T) {
			parallel(t)
			o := newBindingsOrg(t)
			h := o.h
			k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
			h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
			rotated, onlyNew := masterKeys(h)
			value := h.interruptKeyVaultSelfRotation(k)
			keys := rotated
			var logs lockedBuffer
			if tc == "tampered with" {
				h.exec(`UPDATE connection_self_rotations SET pending_ciphertext = set_byte(pending_ciphertext, length(pending_ciphertext) - 1,
					get_byte(pending_ciphertext, length(pending_ciphertext) - 1) # 1) WHERE id = $1`, k.rotation)
			}
			tally := secretbox.Tally{}
			if err := selfrotation.TallyPendingSecrets(t.Context(), h.pool, h.keys, tally); err != nil || (tally[1].Open == 1) != (tc != "tampered with") {
				t.Errorf("tallied %+v: %v", tally[1], err)
			}
			if tc != "resealed as it switches" {
				if err := reseal.Secrets(t.Context(), h.pool, rotated, logging.New(&logs, slog.LevelInfo)); err != nil {
					t.Fatalf("the start-up reseal failed, so the worker wouldn't start: %v", err)
				}
				keys = onlyNew
			}
			r := h.selfRotatorWithKeys(keys)
			if tc == "tampered with" {
				if out := logs.String(); !strings.Contains(out, k.Id.String()) || !strings.Contains(out, "enter the Key Vault connection's client secret again") {
					t.Errorf("the log: %s", out)
				}
				var failure *selfrotation.RotationError
				if got, err := r.Check(t.Context(), k.rotation, true); got != selfrotation.OutcomeFailed || !errors.As(err, &failure) || !strings.Contains(failure.Message, "interrupted rotation stored") {
					t.Errorf("finishing it: %s, %v", got, err)
				}
				return
			}
			if got, err := r.Check(t.Context(), k.rotation, false); got != selfrotation.OutcomeRotated || err != nil {
				t.Fatalf("finishing it: %s, %v", got, err)
			}
			var org uuid.UUID
			if err := h.pool.QueryRow(t.Context(), `SELECT organization_id FROM key_vault_connections WHERE id = $1`, k.Id).Scan(&org); err != nil {
				t.Fatal(err)
			}
			row, err := dbqOf(h).GetKeyVaultConnection(t.Context(), dbq.GetKeyVaultConnectionParams{OrganizationID: org, ID: k.Id})
			if err != nil || row.ClientSecretKeyVersion != 2 {
				t.Fatalf("it's sealed under version %d: %v", row.ClientSecretKeyVersion, err)
			}
			c, err := kvconn.OpenCredentials(dbqOf(h), onlyNew, row.ID, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
			if err != nil || c.ClientSecret != value {
				t.Errorf("it doesn't open with only the new master key: %v", err)
			}
		})
	}
}

// TestKeyVaultConnectionRemovedAsItIsScheduled covers the scheduler creating a
// Key Vault connection's self-rotation while the connection's being removed: it
// leaves that one out, and creates the others'. The connection's row is
// deleted before the scheduler comes to wait for the Organization, or after:
// it holds nothing that deleting it needs.
func TestKeyVaultConnectionRemovedAsItIsScheduled(t *testing.T) {
	t.Parallel()
	for _, after := range []bool{false, true} {
		t.Run(fmt.Sprintf("deleted once it waits: %v", after), func(t *testing.T) {
			parallel(t)
			testRemovedAsItIsScheduled(t, after)
		})
	}
}

func testRemovedAsItIsScheduled(t *testing.T, after bool) {
	o := newBindingsOrg(t)
	h := o.h
	gone, stays := o.writer(o.contoso), h.addKeyVaultConnection(o.avery, "Other writer", o.contoso, uuid.New(), "other")
	process := dbtest.OtherProcess(t, h.pool)
	tx, err := process.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	// As removing it does.
	exec := func(q string) {
		t.Helper()
		if _, err := tx.Exec(t.Context(), q, o.orgID); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	const remove = `DELETE FROM key_vault_connections WHERE organization_id = $1 AND display_name = 'Vault writer'`
	exec(`SELECT id FROM organizations WHERE id = $1 FOR UPDATE`)
	if !after {
		exec(remove)
	}
	done := make(chan error, 1)
	go func() {
		_, err := selfrotation.Due(t.Context(), dbqOf(h))
		done <- err
	}()
	o.waitForLock(process)
	if after {
		exec(remove)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Error(err)
	}
	if err := <-done; err != nil {
		t.Errorf("the scheduler failed: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE key_vault_connection_id = $1`, gone.Id); n != 0 {
		t.Error("it has a self-rotation")
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE key_vault_connection_id = $1 OR connection <> 'key_vault'`, stays.Id); n != 4 {
		t.Errorf("%d self-rotations, want the other Key Vault connection's and the 3 other connections'", n)
	}
}
