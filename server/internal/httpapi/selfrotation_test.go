package httpapi_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// selfRotationOrg is a masterListOrg (Contoso, Tenant-wide, and Fabrikam,
// Owned-only, registered and synced) with its Organization's ID.
type selfRotationOrg struct {
	*masterListOrg
	orgID uuid.UUID
}

func newSelfRotationOrg(t *testing.T) *selfRotationOrg {
	t.Helper()
	o := &selfRotationOrg{masterListOrg: newMasterListOrg(t)}
	o.h.setUpTestMail(o.avery)
	if err := o.h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = 'contoso'`).Scan(&o.orgID); err != nil {
		t.Fatal(err)
	}
	return o
}

// setUpTestMail gives the Organization contoso a Mail connection, in an
// Entra tenant Lookout has no connection to, so notification emails go
// out.
func (h *harness) setUpTestMail(admin *browser) {
	h.t.Helper()
	secret := mailSecret
	wantStatus(h.t, h.call(admin, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(&secret)), http.StatusOK)
}

// connectionAppID is the object ID of a fake tenant's connection app
// registration.
func connectionAppID(tenantID uuid.UUID) uuid.UUID {
	return azure.FakeObjectID(tenantID, "app/"+azure.FakeConnectionAppName)
}

// entraSelfRotationID creates the self-rotations the scheduler would, and
// returns the Entra tenant's.
func (h *harness) entraSelfRotationID(tenantID uuid.UUID) uuid.UUID {
	h.t.Helper()
	if _, err := selfrotation.Due(h.t.Context(), dbq.New(h.pool)); err != nil {
		h.t.Fatal(err)
	}
	var id uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `SELECT id FROM connection_self_rotations WHERE entra_tenant_id = $1`, tenantID).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) mailSelfRotationID(orgID uuid.UUID) uuid.UUID {
	h.t.Helper()
	if _, err := selfrotation.Due(h.t.Context(), dbq.New(h.pool)); err != nil {
		h.t.Fatal(err)
	}
	var id uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `SELECT id FROM connection_self_rotations WHERE mail_organization_id = $1`, orgID).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// selfRotate runs one look at a connection, as the worker's job does, or
// with force a forced rotation.
func (h *harness) selfRotate(id uuid.UUID, force bool) (selfrotation.Outcome, error) {
	h.t.Helper()
	return h.selfRotator.Check(h.t.Context(), id, force)
}

func (h *harness) mustSelfRotate(id uuid.UUID, force bool, want selfrotation.Outcome) {
	h.t.Helper()
	got, err := h.selfRotate(id, force)
	if err != nil || got != want {
		h.t.Fatalf("self-rotation: %s, %v; want %s", got, err, want)
	}
}

// entraConnection reads an Entra tenant's sealed client secret, and opens
// it.
func (h *harness) entraConnection(tenantID uuid.UUID) (dbq.EntraTenant, azure.Credentials) {
	h.t.Helper()
	row, err := dbq.New(h.pool).GetEntraConnection(h.t.Context(), tenantID)
	if err != nil {
		h.t.Fatal(err)
	}
	creds, err := entra.OpenCredentials(dbqOf(h), h.keys, row.TenantID, row.ClientID, row.ClientSecretKeyVersion, row.ClientSecretCiphertext)
	if err != nil {
		h.t.Fatal(err)
	}
	return row, creds
}

func clientSecretKeyIDs(a azure.Application) []uuid.UUID {
	var out []uuid.UUID
	for _, s := range a.ClientSecrets {
		out = append(out, s.KeyID)
	}
	return out
}

func (h *harness) fakeApp(tenantID, objectID uuid.UUID) azure.Application {
	h.t.Helper()
	for _, a := range h.graph.Applications(tenantID) {
		if a.ObjectID == objectID {
			return a
		}
	}
	h.t.Fatalf("the fake tenant %s has no app registration %s", tenantID, objectID)
	return azure.Application{}
}

// shiftClock makes the self-rotator's clock run days ahead.
func (h *harness) shiftClock(days int) {
	h.selfRotator.Now = func() time.Time { return time.Now().AddDate(0, 0, days) }
}

// TestEntraConnectionSelfRotation covers the whole of an Entra
// connection's self-rotation: Lookout matches the stored client secret to
// its password credential by hint, rotates it through the connection once
// it's within the Organization default rotation threshold, switches to the
// new one only once Entra issues a token for it, keeps the old one
// superseded until it expires and then removes it, and tells Organization
// admins.
func TestEntraConnectionSelfRotation(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	conn := connectionAppID(contoso)
	seeded := h.fakeApp(contoso, conn).ClientSecrets[0]

	// The first look matches the stored client secret by its hint. It's
	// 180 days from expiry, beyond the 30-day threshold: nothing to do.
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	sr := h.entraTenant(o.blake, "contoso", contoso).SelfRotation
	if sr.Status != api.SelfRotationStatusScheduled || sr.ExpiryStatus != api.SelfRotationExpiryStatusKnown || !sr.Enabled ||
		sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != seeded.KeyID || sr.ExpiresAt == nil || !sr.ExpiresAt.Equal(*seeded.End) {
		t.Fatalf("self-rotation after the first look = %+v, want scheduled, expiring with %s", sr, seeded.KeyID)
	}
	if got := h.graph.PasswordsAdded(contoso); got != 0 {
		t.Fatalf("%d client secrets created before one was due", got)
	}

	// 160 days later it's within the threshold, and rotates.
	before, oldCreds := h.entraConnection(contoso)
	h.shiftClock(160)
	h.mustSelfRotate(id, false, selfrotation.OutcomeRotated)
	after, newCreds := h.entraConnection(contoso)
	if string(after.ClientSecretCiphertext) == string(before.ClientSecretCiphertext) || newCreds.ClientSecret == oldCreds.ClientSecret {
		t.Fatal("the stored client secret didn't change")
	}
	if !after.ClientSecretSetAt.Equal(before.ClientSecretSetAt) {
		t.Error("self-rotation changed client_secret_set_at, which marks an Organization admin's change")
	}
	app := h.fakeApp(contoso, conn)
	if len(app.ClientSecrets) != 2 || !slices.Contains(clientSecretKeyIDs(app), seeded.KeyID) {
		t.Fatalf("the connection app registration has %v, want the old client secret and a new one", clientSecretKeyIDs(app))
	}
	created := app.ClientSecrets[1]
	if created.DisplayName == nil || !strings.HasPrefix(*created.DisplayName, "Lookout: self-rotation ") {
		t.Errorf("the new client secret is named %v", created.DisplayName)
	}
	// Lookout's new client secret works: Test connection and a sync use it.
	if res := h.testConnection(o.avery, "contoso", contoso); !res.Ok {
		t.Fatalf("Test connection after self-rotation: %+v", res)
	}
	h.sync(contoso)
	// Both client secrets work, so nothing breaks before the old one
	// expires.
	if err := h.graph.Tenant(oldCreds).CheckToken(t.Context()); err != nil {
		t.Fatalf("the old client secret stopped working: %v", err)
	}

	sr = h.entraTenant(o.blake, "contoso", contoso).SelfRotation
	if sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != created.KeyID || sr.LastRotatedAt == nil ||
		len(sr.SupersededClientSecrets) != 1 || sr.SupersededClientSecrets[0].KeyId != seeded.KeyID {
		t.Fatalf("self-rotation after rotating = %+v", sr)
	}
	// The master list shows it on the connection's app registration, and
	// mirrors the new client secret at once.
	apps := h.appRegistrations(o.blake, "contoso", "")
	a := findApp(h.appRegistrations(o.blake, "contoso", "entraTenantId="+contoso.String()), azure.FakeConnectionAppName)
	if a == nil || a.SelfRotation == nil || a.SelfRotation.LastRotatedAt == nil || a.ClientSecretCount != 2 {
		t.Fatalf("the master list's connection app registration = %+v", a)
	}
	// The old client secret is superseded, so the next expiry is the new
	// one's.
	for _, s := range a.ClientSecrets {
		if s.Superseded != (s.KeyId == seeded.KeyID) {
			t.Errorf("connection client secret %s: superseded %v", s.KeyId, s.Superseded)
		}
	}
	if a.NextExpiryAt == nil || created.End == nil || !a.NextExpiryAt.Equal(*created.End) {
		t.Errorf("the connection's next expiry is %v, want the new client secret's %v", a.NextExpiryAt, created.End)
	}
	if p := findApp(apps, "Contoso Payroll API"); p == nil || p.SelfRotation != nil {
		t.Fatalf("an ordinary app registration has a self-rotation: %+v", p)
	}
	// Even an Organization admin gets no Rotation binding on it.
	if d := h.appRegistration(o.avery, "contoso", a.Id); d.CanManageBindings || len(d.Bindings) != 0 || d.AppRegistration.SelfRotation == nil {
		t.Fatalf("the connection app registration's detail = %+v", d)
	}
	wantError(t, h.call(o.avery, http.MethodPost, appPath(a.Id)+"/bindings", api.CreateRotationBindingRequest{
		ClientSecretId: new(a.ClientSecrets[0].Id), VaultUri: new(testVault), KeyVaultSecretName: "lookout-connection",
		Schedule: builtinSchedule(),
	}), http.StatusConflict, "connection_app_registration")
	if got := h.mailTo("Rotated: the Entra connection of Contoso"); !slices.Equal(got, []string{"avery@contoso.example"}) {
		t.Fatalf("Rotated went to %v, want the Organization admin only", got)
	}
	// It opens the Entra tenant's page, which is its Entra connection's.
	if text := h.lastText("Rotated: the Entra connection of Contoso"); !strings.Contains(text, "Open the Entra connection:\n"+h.base+"/o/contoso/entra-tenants/"+contoso.String()) {
		t.Errorf("the email doesn't link to the Entra connection:\n%s", text)
	}
	if !slices.Contains(h.auditActions(o.orgID), "connection.rotated") {
		t.Fatal("no connection.rotated audit entry")
	}

	// Once the old client secret has expired, Lookout removes it.
	h.shiftClock(185)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	if keys := clientSecretKeyIDs(h.fakeApp(contoso, conn)); slices.Contains(keys, seeded.KeyID) || !slices.Contains(keys, created.KeyID) {
		t.Fatalf("after cleanup the connection app registration has %v", keys)
	}
	if sr := h.entraTenant(o.blake, "contoso", contoso).SelfRotation; len(sr.SupersededClientSecrets) != 0 {
		t.Fatalf("still tracking %v as superseded", sr.SupersededClientSecrets)
	}
	if n := h.count(`SELECT count(*) FROM client_secrets WHERE key_id = $1`, seeded.KeyID); n != 0 {
		t.Fatal("the removed client secret is still in the mirror")
	}
	// It leaves a tombstone, so no sync puts it back (#299).
	if n := h.count(`SELECT count(*) FROM removed_client_secrets WHERE app_registration_id = $1 AND key_id = $2`, a.Id, seeded.KeyID); n != 1 {
		t.Errorf("%d tombstones of the removed client secret, want 1", n)
	}
	if !slices.Contains(h.auditActions(o.orgID), "connection.cleaned_up") {
		t.Fatal("no connection.cleaned_up audit entry")
	}
}

// TestSelfRotationFailedTokenCheckKeepsOldCredential covers the acceptance
// criterion: when Entra won't issue a token with the new client secret,
// Lookout keeps the old one, removes the new one from Entra, and tries
// again later; after repeated failures Organization admins hear once.
func TestSelfRotationFailedTokenCheckKeepsOldCredential(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	conn := connectionAppID(contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	before, _ := h.entraConnection(contoso)
	keys := clientSecretKeyIDs(h.fakeApp(contoso, conn))

	h.graph.RejectNewClientSecrets(contoso, true)
	for i := 1; i <= selfrotation.MaxFailures; i++ {
		got, err := h.selfRotate(id, true)
		var failure *selfrotation.RotationError
		if got != selfrotation.OutcomeFailed || !errors.As(err, &failure) {
			t.Fatalf("rotation %d: %s, %v; want a failed rotation", i, got, err)
		}
		if !strings.Contains(failure.Message, "Lookout removed it and keeps the current one, and will try again") {
			t.Errorf("rotation %d failed with %q", i, failure.Message)
		}
		if failure.Failing != (i == selfrotation.MaxFailures) {
			t.Errorf("rotation %d: failing = %v", i, failure.Failing)
		}
	}
	after, _ := h.entraConnection(contoso)
	if string(after.ClientSecretCiphertext) != string(before.ClientSecretCiphertext) {
		t.Fatal("a failed token check switched the connection to the new client secret")
	}
	if got := clientSecretKeyIDs(h.fakeApp(contoso, conn)); !slices.Equal(got, keys) {
		t.Fatalf("after failed rotations the app registration has %v, want only %v", got, keys)
	}
	if added, removed := h.graph.PasswordsAdded(contoso), h.graph.PasswordsRemoved(contoso); added != selfrotation.MaxFailures || removed != added {
		t.Fatalf("%d client secrets created and %d removed, want each new one removed", added, removed)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND pending_key_id IS NULL AND lease IS NULL`, id); n != 1 {
		t.Fatal("a failed rotation left a pending client secret or its lease")
	}
	sr := h.entraTenant(o.avery, "contoso", contoso).SelfRotation
	if sr.Status != api.SelfRotationStatusRotationFailing || sr.ConsecutiveFailures != selfrotation.MaxFailures || sr.LastError == nil || sr.FailingSince == nil {
		t.Fatalf("self-rotation after failures = %+v", sr)
	}
	if got := h.mailTo("Self-rotation failed: the Entra connection of Contoso"); !slices.Equal(got, []string{"avery@contoso.example"}) {
		t.Fatalf("Self-rotation failed went to %v, want the Organization admin once", got)
	}
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = $1 AND data->>'stuck' = 'true'`, string(notify.KindConnectionRotationFailed)); n != 0 {
		t.Errorf("%d Self-rotation failed events say it's stuck, want 0", n)
	}
	// Still failing, the scheduler's look doesn't try again within the
	// hour, even once it's due.
	added := h.graph.PasswordsAdded(contoso)
	h.exec(`UPDATE connection_self_rotations SET end_at = now() + interval '10 days' WHERE id = $1`, id)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	if h.graph.PasswordsAdded(contoso) != added {
		t.Fatal("a failing self-rotation tried again within the hour")
	}

	// Once Entra accepts new client secrets, the next try succeeds.
	h.graph.RejectNewClientSecrets(contoso, false)
	h.mustSelfRotate(id, true, selfrotation.OutcomeRotated)
	if sr := h.entraTenant(o.avery, "contoso", contoso).SelfRotation; sr.Status != api.SelfRotationStatusScheduled || sr.LastError != nil || sr.ConsecutiveFailures != 0 {
		t.Fatalf("self-rotation after it recovered = %+v", sr)
	}
}

// TestSelfRotationOwnedOnlyNeedsSelfOwnership covers the acceptance
// criterion: in Owned-only mode an Entra connection that isn't an Entra
// owner of its own app registration can't rotate itself, and Lookout says
// how to fix it. Meanwhile it sends Expiry warnings at the Organization
// default offsets.
func TestSelfRotationOwnedOnlyNeedsSelfOwnership(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.setUpTestMail(avery)
	fabrikam := fabrikamSeed.TenantID
	conn := connectionAppID(fabrikam)
	h.graph.SetOwners(fabrikam, conn, nil)
	h.registerFakeTenant(avery, "contoso", fabrikamSeed, "Fabrikam")
	h.sync(fabrikam)
	id := h.entraSelfRotationID(fabrikam)

	h.mustSelfRotate(id, true, selfrotation.OutcomeChecked)
	if got := h.graph.PasswordsAdded(fabrikam); got != 0 {
		t.Fatalf("%d client secrets created without self-ownership", got)
	}
	sr := h.entraTenant(avery, "contoso", fabrikam).SelfRotation
	sp := h.graph.ServicePrincipalID(fabrikam)
	if sr.Status != api.SelfRotationStatusBlocked || sr.Problem == nil {
		t.Fatalf("self-rotation without self-ownership = %+v, want blocked", sr)
	}
	for _, want := range []string{"Owned-only", "owner", "az ad app owner add --id " + fabrikamSeed.ClientID.String() + " --owner-object-id " + sp.String()} {
		if !strings.Contains(*sr.Problem, want) {
			t.Errorf("the problem doesn't say %q:\n%s", want, *sr.Problem)
		}
	}

	// Expiry warnings instead: one at 30 days, one at 14, none twice.
	h.shiftClock(155)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	h.shiftClock(170)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	if got := h.mailTo("Expiry warning: the Entra connection of Fabrikam"); len(got) != 2 {
		t.Fatalf("%d Expiry warnings, want 2", len(got))
	}

	// Once the connection owns itself, it rotates.
	h.graph.SetOwners(fabrikam, conn, []uuid.UUID{sp})
	h.exec(`UPDATE entra_tenants SET delta_link = NULL, owners_refreshed_at = NULL WHERE tenant_id = $1`, fabrikam)
	h.sync(fabrikam)
	h.mustSelfRotate(id, false, selfrotation.OutcomeRotated)
}

// TestMailConnectionSelfRotation covers rotating the Mail connection's
// client secret through the Entra connection of the same Entra tenant, and
// falling back to Expiry warnings when there's none.
func TestMailConnectionSelfRotation(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	ctx := t.Context()

	// A Mail connection in an Entra tenant Lookout has no connection to:
	// it can't rotate, so it warns.
	secret := mailSecret
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(&secret)), http.StatusOK)
	id := h.mailSelfRotationID(o.orgID)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	res := h.get(o.avery.Client, "/api/v1/orgs/contoso/mail-connection")
	wantStatus(t, res, http.StatusOK)
	if sr := decode[api.MailConnection](t, res).SelfRotation; sr.Status != api.SelfRotationStatusBlocked || sr.Problem == nil ||
		!strings.Contains(*sr.Problem, "no Entra tenant") {
		t.Fatalf("Mail connection self-rotation with no Entra connection = %+v", sr)
	}

	// The mail app registration in Contoso, whose Entra connection is
	// Tenant-wide, with a client secret.
	mailApp := h.graph.AddApplication(contoso, azure.FakeApp{DisplayName: "Lookout mail"})
	created, err := h.graph.Tenant(azure.FakeConnection(contoso)).AddPassword(ctx, mailApp.ObjectID, "mail", time.Now().AddDate(0, 0, 90))
	if err != nil {
		t.Fatal(err)
	}
	value := created.Value.Reveal()
	settings := api.SetMailConnectionRequest{TenantId: contoso, ClientId: mailApp.AppID, SenderMailbox: "lookout@contoso.example", ClientSecret: &value}
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", settings), http.StatusOK)
	h.sync(contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	res = h.get(o.avery.Client, "/api/v1/orgs/contoso/mail-connection")
	wantStatus(t, res, http.StatusOK)
	if sr := decode[api.MailConnection](t, res).SelfRotation; sr.Status != api.SelfRotationStatusScheduled || sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != created.KeyID {
		t.Fatalf("Mail connection self-rotation = %+v, want scheduled with %s", sr, created.KeyID)
	}

	h.shiftClock(70)
	h.mustSelfRotate(id, false, selfrotation.OutcomeRotated)
	conns := mailconn.New(h.pool, h.keys)
	now, err := conns.Credentials(ctx, o.orgID)
	if err != nil {
		t.Fatal(err)
	}
	if now.ClientSecret.Reveal() == value {
		t.Fatal("the Mail connection still has its old client secret")
	}
	newCreds := azure.Credentials{TenantID: contoso, ClientID: mailApp.AppID, ClientSecret: now.ClientSecret}
	if err := h.graph.Tenant(newCreds).CheckToken(ctx); err != nil {
		t.Fatalf("the Mail connection's new client secret doesn't work: %v", err)
	}
	if keys := clientSecretKeyIDs(h.fakeApp(contoso, mailApp.ObjectID)); len(keys) != 2 || !slices.Contains(keys, created.KeyID) {
		t.Fatalf("the mail app registration has %v, want the old client secret and a new one", keys)
	}
	if got := h.mailTo("Rotated: the Mail connection"); !slices.Equal(got, []string{"avery@contoso.example"}) {
		t.Fatalf("Rotated went to %v", got)
	}
	// It opens the Email page, where the Mail connection is.
	if text := h.lastText("Rotated: the Mail connection"); !strings.Contains(text, "Open the Mail connection:\n"+h.base+"/o/contoso/email\n") {
		t.Errorf("the email doesn't link to the Mail connection:\n%s", text)
	}
	a := findApp(h.appRegistrations(o.blake, "contoso", ""), "Lookout mail")
	if a == nil || !a.IsMailConnection || a.SelfRotation == nil || a.SelfRotation.LastRotatedAt == nil {
		t.Fatalf("the master list's mail app registration = %+v", a)
	}

	// An Organization admin entering a new client secret starts afresh.
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", settings), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND expiry_status = 'unchecked' AND key_id IS NULL`, id); n != 1 {
		t.Fatal("entering a new client secret didn't reset what self-rotation knew")
	}
}

// TestSelfRotationToggle covers turning self-rotation off and on: only
// Organization admins can, it's audited, and while it's off Lookout warns
// instead of rotating.
func TestSelfRotationToggle(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	path := "/api/v1/orgs/contoso/entra-tenants/" + contoso.String() + "/self-rotation"

	wantStatus(t, h.call(o.blake, http.MethodPut, path, api.SetSelfRotationRequest{Enabled: false}), http.StatusForbidden)
	wantStatus(t, h.call(o.blake, http.MethodPut, "/api/v1/orgs/contoso/mail-connection/self-rotation", api.SetSelfRotationRequest{Enabled: false}),
		http.StatusForbidden)
	res := h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection/self-rotation", api.SetSelfRotationRequest{Enabled: false})
	wantStatus(t, res, http.StatusOK)
	if sr := decode[api.SelfRotation](t, res); sr.Enabled || sr.Status != api.SelfRotationStatusDisabled {
		t.Fatalf("the Mail connection's self-rotation after turning it off = %+v", sr)
	}
	res = h.call(o.avery, http.MethodPut, path, api.SetSelfRotationRequest{Enabled: false})
	wantStatus(t, res, http.StatusOK)
	if sr := decode[api.SelfRotation](t, res); sr.Enabled || sr.Status != api.SelfRotationStatusDisabled {
		t.Fatalf("after turning it off = %+v", sr)
	}
	// Saving the same again changes and records nothing.
	wantStatus(t, h.call(o.avery, http.MethodPut, path, api.SetSelfRotationRequest{Enabled: false}), http.StatusOK)
	changes := 0
	for _, a := range h.auditActions(o.orgID) {
		if a == "connection.self_rotation_changed" {
			changes++
		}
	}
	if changes != 2 {
		t.Fatalf("%d connection.self_rotation_changed entries, want 2: the Mail connection's and the Entra connection's", changes)
	}

	id := h.entraSelfRotationID(contoso)
	h.shiftClock(160)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	if h.graph.PasswordsAdded(contoso) != 0 {
		t.Fatal("rotated while self-rotation was off")
	}
	if got := h.mailTo("Expiry warning: the Entra connection of Contoso"); len(got) != 1 {
		t.Fatalf("%d Expiry warnings while self-rotation is off, want 1", len(got))
	}

	wantStatus(t, h.call(o.avery, http.MethodPut, path, api.SetSelfRotationRequest{Enabled: true}), http.StatusOK)
	h.mustSelfRotate(id, false, selfrotation.OutcomeRotated)
}

// TestSelfRotationManagesConnections: a connection's app registration is
// managed while its self-rotation is on, and only then, in the master
// list, its managed filter and the summary alike. Whether Lookout can
// rotate it now doesn't change that, and neither does the other
// connection's self-rotation.
func TestSelfRotationManagesConnections(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	mailApp := h.graph.AddApplication(contoso, azure.FakeApp{DisplayName: "Lookout mail"})
	value := "fake-mail-client-secret"
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", api.SetMailConnectionRequest{
		TenantId: contoso, ClientId: mailApp.AppID, SenderMailbox: "lookout@contoso.example", ClientSecret: &value,
	}), http.StatusOK)
	h.sync(contoso)

	// Contoso's Entra connection, Fabrikam's, which stays on throughout,
	// and the Mail connection.
	var entraApp, otherEntraApp, mail string
	for _, a := range h.appRegistrations(o.blake, "contoso", "") {
		switch {
		case a.IsMailConnection:
			mail = o.label(a)
		case a.IsEntraConnection && a.EntraTenantId == contoso:
			entraApp = o.label(a)
		case a.IsEntraConnection:
			otherEntraApp = o.label(a)
		}
	}
	if entraApp == "" || otherEntraApp == "" || mail == "" {
		t.Fatalf("connections: %q, %q and %q", entraApp, otherEntraApp, mail)
	}
	// want checks that exactly these app registrations, all connections',
	// are managed: nobody has claimed anything.
	want := func(when string, managed ...string) {
		t.Helper()
		managed = append(managed, otherEntraApp)
		slices.Sort(managed)
		names := func(query string) []string {
			var out []string
			for _, a := range h.appRegistrations(o.blake, "contoso", query) {
				out = append(out, o.label(a))
			}
			slices.Sort(out)
			return out
		}
		if got := names("managed=true"); !slices.Equal(got, managed) {
			t.Errorf("%s: managed=true lists %v, want %v", when, got, managed)
		}
		unmanaged := names("managed=false")
		all := h.appRegistrations(o.blake, "contoso", "")
		if len(unmanaged) != len(all)-len(managed) {
			t.Errorf("%s: managed=false lists %d of %d, want the other %d", when, len(unmanaged), len(all), len(all)-len(managed))
		}
		for _, a := range all {
			if a.Managed != slices.Contains(managed, o.label(a)) {
				t.Errorf("%s: %s is managed: %v", when, o.label(a), a.Managed)
			}
		}
		res := h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registration-summary")
		wantStatus(t, res, http.StatusOK)
		if c := decode[api.AppRegistrationSummary](t, res).AppRegistrations; c.Total != len(all) || c.Unmanaged != len(unmanaged) {
			t.Errorf("%s: the summary counts %d unmanaged of %d, want %d of %d", when, c.Unmanaged, c.Total, len(unmanaged), len(all))
		}
	}
	toggle := func(connection string, enabled bool) {
		t.Helper()
		wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/"+connection+"/self-rotation",
			api.SetSelfRotationRequest{Enabled: enabled}), http.StatusOK)
	}
	entraTenant := "entra-tenants/" + contoso.String()

	// It's on unless someone turns it off, from before the worker has
	// created the self-rotations.
	want("before the worker's first look", entraApp, mail)
	h.mustSelfRotate(h.entraSelfRotationID(contoso), false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(h.mailSelfRotationID(o.orgID), false, selfrotation.OutcomeChecked)
	want("both on", entraApp, mail)
	toggle(entraTenant, false)
	want("the Entra connection's off", mail)
	toggle("mail-connection", false)
	want("both off")
	toggle(entraTenant, true)
	want("the Mail connection's off", entraApp)

	// On but unable to rotate, it's still managed: its status says so.
	h.exec(`UPDATE connection_self_rotations SET blocked = 'read_only' WHERE organization_id = $1`, o.orgID)
	want("blocked", entraApp)
}

// TestSelfRotationExpiryUnknown covers a stored client secret Lookout
// can't match to a password credential: it shows "expiry unknown", tells
// Organization admins once, and doesn't rotate.
func TestSelfRotationExpiryUnknown(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	wantError(t, h.call(avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection/self-rotation", api.SetSelfRotationRequest{Enabled: false}),
		http.StatusNotFound, "mail_connection_not_configured")
	h.setUpTestMail(avery)
	contoso := contosoSeed.TenantID
	conn := connectionAppID(contoso)
	h.graph.RemoveClientSecret(contoso, conn, h.fakeApp(contoso, conn).ClientSecrets[0].KeyID)
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.sync(contoso)
	id := h.entraSelfRotationID(contoso)

	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	sr := h.entraTenant(avery, "contoso", contoso).SelfRotation
	if sr.Status != api.SelfRotationStatusExpiryUnknown || sr.ExpiryStatus != api.SelfRotationExpiryStatusNotFound || sr.Problem == nil || sr.ExpiresAt != nil {
		t.Fatalf("self-rotation of an unmatched client secret = %+v", sr)
	}
	if got := h.mailTo("Expiry unknown: the Entra connection of Contoso"); len(got) != 1 {
		t.Fatalf("%d expiry-unknown notices, want 1", len(got))
	}
	if h.graph.PasswordsAdded(contoso) != 0 {
		t.Fatal("rotated a client secret whose expiry is unknown")
	}
}

// TestSelfRotationRemovesSilentlyCreatedClientSecrets covers Graph
// creating the client secret but losing its answer: Lookout finds it by
// name and expiry and removes it, since its value is lost.
func TestSelfRotationRemovesSilentlyCreatedClientSecrets(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	keys := clientSecretKeyIDs(h.fakeApp(contoso, connectionAppID(contoso)))
	h.graph.LoseNextAddPasswordAnswers(contoso, 1)
	_, err := h.selfRotate(id, true)
	var failure *selfrotation.RotationError
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "found and removed them") {
		t.Fatalf("rotation whose answer was lost: %v", err)
	}
	if got := clientSecretKeyIDs(h.fakeApp(contoso, connectionAppID(contoso))); !slices.Equal(got, keys) {
		t.Fatalf("the app registration has %v, want only %v", got, keys)
	}
}

// selfRotationGraph is a Graph that records every client secret value it
// creates, for the never-leak test.
type selfRotationGraph struct {
	azure.Graph
	mu     sync.Mutex
	values []string
}

func (g *selfRotationGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return &selfRotationTenant{TenantGraph: g.Graph.Tenant(c), g: g}
}

type selfRotationTenant struct {
	azure.TenantGraph
	g *selfRotationGraph
}

func (t *selfRotationTenant) AddPassword(ctx context.Context, objectID uuid.UUID, name string, end time.Time) (azure.NewClientSecret, error) {
	s, err := t.TenantGraph.AddPassword(ctx, objectID, name, end)
	if err == nil {
		t.g.mu.Lock()
		t.g.values = append(t.g.values, s.Value.Reveal())
		t.g.mu.Unlock()
	}
	return s, err
}

// TestSelfRotationValuesNeverLeak runs self-rotations through a real River
// client, as the worker does: an Entra connection's, the Mail connection's
// and a Key Vault connection's that succeed, and an Entra connection's and the
// Key Vault connection's whose token checks fail. Then it
// captures every row of every table (River's jobs, with their arguments
// and errors, included), every log line, River's own included, and every
// HTTP response and email, and checks that no generated client secret
// value appears in any of them: the database holds them only sealed.
func TestSelfRotationValuesNeverLeak(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	ctx := t.Context()
	var bodies []string
	keep := func(res *response) *response { bodies = append(bodies, string(res.Body)); return res }

	// A Mail connection in Contoso.
	mailApp := h.graph.AddApplication(contoso, azure.FakeApp{DisplayName: "Lookout mail"})
	first, err := h.graph.Tenant(azure.FakeConnection(contoso)).AddPassword(ctx, mailApp.ObjectID, "mail", time.Now().AddDate(0, 0, 20))
	if err != nil {
		t.Fatal(err)
	}
	mailValue := first.Value.Reveal()
	keep(h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection",
		api.SetMailConnectionRequest{TenantId: contoso, ClientId: mailApp.AppID, SenderMailbox: "lookout@contoso.example", ClientSecret: &mailValue}))
	h.sync(contoso)
	// And a Key Vault connection.
	k := o.addKeyVaultApp(contoso, "Vault writer", 20)

	// The worker's River client and self-rotator, logging to buffers of
	// their own.
	graph := &selfRotationGraph{Graph: h.graph}
	logs, riverLogs := &lockedBuffer{}, &lockedBuffer{}
	log := logging.New(logs, slog.LevelDebug)
	jobs, err := river.NewClient(riverpgxv5.New(h.pool), &river.Config{Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	rotator, err := selfrotation.NewRotator(h.pool, selfrotation.RotatorOptions{
		Keys: h.keys, Graph: graph, KeyVault: h.keyVault, Recorder: notify.NewRecorder(jobs), PublicBaseURL: h.base, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	rotator.VerifyFor, rotator.VerifyEvery, rotator.RemoveWait = 300*time.Millisecond, 50*time.Millisecond, 10*time.Millisecond
	rotator.Now = func() time.Time { return time.Now().AddDate(0, 0, 160) }
	workers := river.NewWorkers()
	river.AddWorker(workers, &selfrotation.CheckWorker{Rotator: rotator})
	river.AddWorker(workers, &selfrotation.ScheduleWorker{Queries: dbq.New(h.pool), Log: log})
	river.AddWorker(workers, &notify.Worker{Deliverer: h.deliverer})
	worker, err := river.NewClient(riverpgxv5.New(h.pool), &river.Config{
		Logger:            logging.New(riverLogs, slog.LevelDebug),
		Queues:            map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 2}},
		Workers:           workers,
		FetchCooldown:     20 * time.Millisecond,
		FetchPollInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
			defer cancel()
			if err := worker.Stop(ctx); err != nil {
				t.Errorf("stop River: %v", err)
			}
		}
	}
	t.Cleanup(stop)
	waitFor := func(what, query string, args ...any) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); h.count(query, args...) == 0; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}

	// The scheduler queues a look at each connection; all four, Contoso's
	// and Fabrikam's Entra connections, the Mail connection and the Key Vault
	// connection, are due, so all four rotate.
	if _, err := worker.Insert(ctx, selfrotation.ScheduleArgs{}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor("four self-rotations", `SELECT (count(*) = 4)::int FROM connection_self_rotations WHERE last_rotated_at IS NOT NULL`)
	waitFor("their jobs to complete", `SELECT (count(*) = 4)::int FROM river_job WHERE kind = 'self_rotate_connection' AND state = 'completed'`)
	keep(h.get(o.avery.Client, "/api/v1/orgs/contoso/entra-tenants"))
	keep(h.get(o.avery.Client, "/api/v1/orgs/contoso/mail-connection"))
	keep(h.get(o.avery.Client, keyVaultConnectionsPath))

	// A forced look whose token check fails: River records its error on
	// the job, and retries it later.
	graph.Graph.(*azure.FakeGraph).RejectNewClientSecrets(contoso, true)
	h.exec(`UPDATE connection_self_rotations SET end_at = now() + interval '1 day' WHERE entra_tenant_id = $1`, contoso)
	id := h.entraSelfRotationID(contoso)
	if _, err := worker.Insert(ctx, selfrotation.CheckArgs{SelfRotationID: id}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor("the failed rotation's error on its job",
		`SELECT count(*) FROM river_job WHERE kind = 'self_rotate_connection' AND jsonb_array_length(to_jsonb(errors)) > 0`)
	// And the Key Vault connection's.
	h.keyVault.RejectConnection(k.ClientId, azure.ProblemInvalidSecret)
	h.exec(`UPDATE connection_self_rotations SET end_at = now() + interval '1 day' WHERE id = $1`, k.rotation)
	if _, err := worker.Insert(ctx, selfrotation.CheckArgs{SelfRotationID: k.rotation}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor("the Key Vault connection's failed rotation's error on its job",
		`SELECT (count(*) > 1)::int FROM river_job WHERE kind = 'self_rotate_connection' AND jsonb_array_length(to_jsonb(errors)) > 0`)
	stop()
	keep(h.get(o.avery.Client, keyVaultConnectionPath(k.Id)))
	keep(h.get(o.avery.Client, "/api/v1/orgs/contoso/entra-tenants/"+contoso.String()))
	keep(h.get(o.avery.Client, "/api/v1/orgs/contoso/audit"))
	keep(h.get(o.avery.Client, "/api/v1/orgs/contoso/app-registrations"))
	keep(h.get(o.avery.Client, "/api/v1/orgs/contoso/notification-deliveries"))
	h.deliverAll()
	for _, s := range h.mail.Sent() {
		bodies = append(bodies, s.Message.Subject, s.Message.Text, s.Message.HTML)
	}

	graph.mu.Lock()
	values := slices.Clone(graph.values)
	graph.mu.Unlock()
	if len(values) != 6 {
		t.Fatalf("%d client secrets created, want 6: four rotations and two whose token checks failed", len(values))
	}
	for _, v := range values {
		if len(v) < 20 {
			t.Fatalf("a generated value is too short to search for: %d characters", len(v))
		}
	}

	// The database holds the new values only sealed: the Entra connection's,
	// the Mail connection's and the Key Vault connection's open to three of
	// them.
	e, entraCreds := h.entraConnection(contoso)
	mailCreds, err := mailconn.New(h.pool, h.keys).Credentials(ctx, o.orgID)
	if err != nil {
		t.Fatal(err)
	}
	_, keyVaultCreds := h.keyVaultCredentials(k.Id)
	if !slices.Contains(values, entraCreds.ClientSecret.Reveal()) || !slices.Contains(values, mailCreds.ClientSecret.Reveal()) ||
		!slices.Contains(values, keyVaultCreds.ClientSecret.Reveal()) {
		t.Fatal("the connections don't hold the rotated client secrets")
	}
	if _, err := h.keys.Open(secretbox.Sealed{KeyVersion: int(e.ClientSecretKeyVersion), Ciphertext: e.ClientSecretCiphertext}, []byte("entra-connection:"+contoso.String())); err != nil {
		t.Fatalf("the Entra connection's client secret isn't sealed: %v", err)
	}

	var dump string
	err = h.pool.QueryRow(ctx, `
		SELECT string_agg(t.rows, E'\n') FROM (
			SELECT (xpath('/row/c/text()', query_to_xml(format('SELECT jsonb_agg(x)::text AS c FROM %I.%I x', table_schema, table_name), false, true, '')))[1]::text AS rows
			FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
		) t`).Scan(&dump)
	if err != nil {
		t.Fatal(err)
	}
	var jobsDump string
	if err := h.pool.QueryRow(ctx, `SELECT jsonb_agg(jsonb_build_object('args', args, 'metadata', metadata, 'errors', errors))::text
		FROM river_job WHERE kind = 'self_rotate_connection'`).Scan(&jobsDump); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dump, id.String()) || !strings.Contains(jobsDump, id.String()) || !strings.Contains(jobsDump, "Lookout removed it and keeps the current one, and will try again") {
		t.Fatalf("the dump doesn't hold the self-rotation, or its jobs and their errors: it isn't reading every table\n%s", jobsDump)
	}
	if !strings.Contains(logs.String(), "rotated a connection's client secret") || !strings.Contains(logs.String(), "self-rotation failed") {
		t.Fatalf("the captured logs don't hold the rotations: they aren't the rotator's\n%s", logs.String())
	}
	if !strings.Contains(riverLogs.String(), "self_rotate_connection") {
		t.Fatal("River's captured logs don't mention the self-rotation jobs")
	}
	for i, v := range values {
		for what, text := range map[string]string{
			"the database": dump, "River's jobs": jobsDump, "the self-rotator's logs": logs.String(), "the API's logs": h.logs.String(),
			"River's logs": riverLogs.String(), "the HTTP responses and emails": strings.Join(bodies, "\n"),
		} {
			if strings.Contains(text, v) {
				t.Errorf("value %d appears in %s", i, what)
			}
		}
	}
}

// TestSelfRotationCleanupDoesNotTrustALaggingRead covers a superseded
// connection client secret that has expired, superseded moments ago, whose
// removal Graph fails once, when the read that follows comes from a replica
// that doesn't have it yet: it isn't forgotten as already gone, and the next
// look removes it (#306).
func TestSelfRotationCleanupDoesNotTrustALaggingRead(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	conn := connectionAppID(contoso)
	seeded := h.fakeApp(contoso, conn).ClientSecrets[0]
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	h.shiftClock(160)
	h.mustSelfRotate(id, false, selfrotation.OutcomeRotated)
	h.shiftClock(0)
	h.exec(`UPDATE connection_superseded_client_secrets SET end_at = now() - interval '1 minute' WHERE key_id = $1`, seeded.KeyID)
	h.graph.FailNextRemovePasswords(contoso, 1)
	h.lagging(seeded.KeyID)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	if !slices.Contains(clientSecretKeyIDs(h.fakeApp(contoso, conn)), seeded.KeyID) {
		t.Fatal("the client secret is gone from Entra, so this proves nothing")
	}
	if sr := h.entraTenant(o.blake, "contoso", contoso).SelfRotation; len(sr.SupersededClientSecrets) != 1 || sr.SupersededClientSecrets[0].KeyId != seeded.KeyID {
		t.Fatalf("superseded after the failed removal: %+v, want it still tracked", sr.SupersededClientSecrets)
	}
	if slices.Contains(h.auditActions(o.orgID), "connection.cleaned_up") {
		t.Error("a cleanup was audited")
	}
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	if slices.Contains(clientSecretKeyIDs(h.fakeApp(contoso, conn)), seeded.KeyID) || len(h.entraTenant(o.blake, "contoso", contoso).SelfRotation.SupersededClientSecrets) != 0 {
		t.Error("the next look didn't remove it")
	}
}
