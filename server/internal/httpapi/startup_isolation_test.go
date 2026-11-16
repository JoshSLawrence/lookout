package httpapi_test

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/reseal"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// TestUndecryptableConnectionFailsOnlyItself covers a connection whose
// client secret no longer decrypts, because the master key version that
// sealed it isn't configured or its ciphertext was tampered with. The
// worker's start-up reseal skips it, logs it and marks it as needing
// attention, and still reseals the others, so the worker starts; every
// other connection still syncs and rotates, and the broken one's sync,
// rotations and email fail cleanly.
func TestUndecryptableConnectionFailsOnlyItself(t *testing.T) {
	// tamper flips a bit in the last byte of a sealed client secret.
	const tamper = `client_secret_ciphertext = set_byte(client_secret_ciphertext, length(client_secret_ciphertext) - 1,
		get_byte(client_secret_ciphertext, length(client_secret_ciphertext) - 1) # 1)`
	for _, tc := range []struct {
		name string
		// entra and mail break the sealed client secret of an Entra
		// connection, by its Entra tenant, and a Mail connection, by its
		// Organization.
		entra, mail string
	}{
		{
			"unknown master key version",
			`UPDATE entra_tenants SET client_secret_key_version = 7 WHERE tenant_id = $1`,
			`UPDATE mail_connections SET client_secret_key_version = 7 WHERE organization_id = $1`,
		},
		{
			"tampered ciphertext",
			`UPDATE entra_tenants SET ` + tamper + ` WHERE tenant_id = $1`,
			`UPDATE mail_connections SET ` + tamper + ` WHERE organization_id = $1`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testUndecryptableConnection(t, tc.entra, tc.mail)
		})
	}
}

func testUndecryptableConnection(t *testing.T, corruptEntra, corruptMail string) {
	o := newBindingsOrg(t)
	h := o.h
	ctx := t.Context()

	// A binding in each Entra tenant: Contoso HR Portal, and Fabrikam
	// Orders, which Lookout is an Entra owner of in Owned-only Fabrikam.
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	hr := decode[api.RotationBinding](t, res)
	wantStatus(t, h.claim(o.avery, o.fabrOrders.Id, o.payments.Id), http.StatusOK)
	res = o.createBinding(o.blake, o.fabrOrders, "orders", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	orders := decode[api.RotationBinding](t, res)
	contosoSR, fabrikamSR := h.entraSelfRotationID(o.contoso), h.entraSelfRotationID(o.fabr)
	h.mustSelfRotate(contosoSR, false, selfrotation.OutcomeChecked)

	// Fabrikam's Entra connection and the Mail connection break.
	h.exec(corruptEntra, o.fabr)
	h.exec(corruptMail, o.orgID)

	// The worker starts with a new master key alongside the old one.
	rotated, _ := masterKeys(h)
	var logs lockedBuffer
	log := logging.New(&logs, slog.LevelInfo)
	if err := reseal.Secrets(ctx, h.pool, rotated, log); err != nil {
		t.Fatalf("the start-up reseal failed, so the worker wouldn't start: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1 AND client_secret_key_version = 2`, o.contoso); n != 1 {
		t.Error("the reseal didn't carry on to reseal Contoso's Entra connection")
	}
	out := logs.String()
	for _, want := range []string{`"level":"ERROR"`, "can't decrypt an Entra connection's client secret", o.fabr.String(), "Fabrikam",
		"can't decrypt a Mail connection's client secret", o.orgID.String()} {
		if !strings.Contains(out, want) {
			t.Errorf("the start-up log doesn't contain %q:\n%s", want, out)
		}
	}
	noSecretIn(t, "the start-up log", out)
	if strings.Contains(out, fabrikamSeed.ClientSecret) {
		t.Errorf("the start-up log contains Fabrikam's client secret:\n%s", out)
	}

	// Both broken connections are marked unreadable, saying what to do, and
	// nothing else about them changes; Contoso's isn't marked.
	wantUnreadable(t, h.entraTenant(o.avery, "contoso", o.fabr).Connection.ClientSecretUnreadable, "Fabrikam's Entra connection",
		"Enter the connection's client secret again")
	if u := h.entraTenant(o.avery, "contoso", o.contoso).Connection.ClientSecretUnreadable; u != nil {
		t.Errorf("Contoso's Entra connection is marked unreadable: %+v", u)
	}
	mailConn := h.mailConnection(o.avery)
	wantUnreadable(t, mailConn.ClientSecretUnreadable, "the Mail connection", "Enter the Mail connection's client secret again")
	if sr := mailConn.SelfRotation; sr.Status == api.SelfRotationStatusRotationFailing || sr.FailingSince != nil || sr.LastError != nil {
		t.Errorf("the Mail connection's self-rotation changed: %+v", sr)
	}

	// The worker's jobs, with the worker's master keys.
	syncer := entra.NewSyncer(h.pool, rotated, h.graph, nil, log)
	rotator, err := bindings.NewRotator(h.pool, bindings.RotatorOptions{
		Keys: rotated, Graph: h.graph, KeyVault: h.keyVault, Recorder: h.recorder, PublicBaseURL: h.base, Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	selfRotator := h.selfRotatorWithKeys(rotated)

	// Contoso still syncs; Fabrikam's sync fails, and says why.
	if _, err := syncer.Sync(ctx, o.contoso); err != nil {
		t.Errorf("Contoso's sync: %v", err)
	}
	if _, err := syncer.Sync(ctx, o.fabr); err == nil {
		t.Error("Fabrikam's sync succeeded without its client secret")
	}
	if e := h.entraTenant(o.avery, "contoso", o.fabr).Sync.LastError; e == nil || !strings.Contains(*e, "Enter the connection's client secret again") {
		t.Errorf("Fabrikam's sync error after syncing = %v, want it to say to enter the client secret again", e)
	}

	// Contoso's binding still rotates; Fabrikam's fails and says why.
	for _, b := range []struct {
		app     api.AppRegistration
		binding api.RotationBinding
	}{{o.hr, hr}, {o.fabrOrders, orders}} {
		wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(b.app.Id, b.binding.Id)+"/rotate", nil), http.StatusAccepted)
	}
	h.exec(`DELETE FROM river_job WHERE kind = $1`, bindings.RotateArgs{}.Kind())
	if got, err := rotator.Rotate(ctx, hr.Id); got != bindings.OutcomeRotated || err != nil {
		t.Errorf("Contoso HR Portal's rotation: %s, %v; want rotated", got, err)
	}
	var failure *bindings.RotationError
	if got, err := rotator.Rotate(ctx, orders.Id); got != bindings.OutcomeFailed || !errors.As(err, &failure) ||
		!strings.Contains(failure.Message, "can't open the Entra connection's client secret") {
		t.Errorf("Fabrikam Orders' rotation: %s, %v; want a failed rotation saying why", got, err)
	}

	// Contoso's connection still rotates itself; Fabrikam's can't.
	if got, err := selfRotator.Check(ctx, contosoSR, true); got != selfrotation.OutcomeRotated || err != nil {
		t.Errorf("Contoso's self-rotation: %s, %v; want rotated", got, err)
	}
	if got, err := selfRotator.Check(ctx, fabrikamSR, true); got == selfrotation.OutcomeRotated {
		t.Errorf("Fabrikam's self-rotation rotated without its client secret: %v", err)
	}

	// Email through the broken Mail connection fails, and says why.
	h.deliverAll()
	if sent := h.mail.Sent(); len(sent) != 0 {
		t.Errorf("%d emails sent through a Mail connection whose client secret doesn't decrypt", len(sent))
	}
	deliveries := h.deliveries(o.avery, "contoso")
	if len(deliveries) == 0 {
		t.Fatal("no notification deliveries were recorded")
	}
	for _, d := range deliveries {
		if d.Status != api.NotificationDeliveryStatusFailed || d.LastError == nil || !strings.Contains(*d.LastError, "client secret") {
			t.Errorf("delivery of %s = %s, %v; want failed, saying why", d.EventKind, d.Status, d.LastError)
		}
	}
}

// TestUnreadableMarkClears covers clearing a connection's unreadable mark:
// once the missing master key is configured again and the worker restarts,
// and once an Organization admin enters a new client secret.
func TestUnreadableMarkClears(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	log := slog.New(slog.DiscardHandler)
	rotated, onlyNew := masterKeys(h)
	mark := func(keys *secretbox.Keyring, version string) {
		t.Helper()
		if err := reseal.Secrets(t.Context(), h.pool, keys, log); err != nil {
			t.Fatalf("the start-up reseal failed: %v", err)
		}
		wantUnreadable(t, h.entraTenant(o.avery, "contoso", o.contoso).Connection.ClientSecretUnreadable, "Contoso's Entra connection",
			"lists master key version "+version)
		wantUnreadable(t, h.mailConnection(o.avery).ClientSecretUnreadable, "the Mail connection", "lists master key version "+version)
	}

	// The worker starts with only the new master key: the old one was
	// dropped too soon. Then the old key comes back, alongside the new one:
	// the next start clears both marks and reseals both client secrets.
	mark(onlyNew, "1")
	if err := reseal.Secrets(t.Context(), h.pool, rotated, log); err != nil {
		t.Fatalf("the start-up reseal with the old key back failed: %v", err)
	}
	if u := h.entraTenant(o.avery, "contoso", o.contoso).Connection.ClientSecretUnreadable; u != nil {
		t.Errorf("Contoso's Entra connection is still marked unreadable with the old key back: %+v", u)
	}
	if u := h.mailConnection(o.avery).ClientSecretUnreadable; u != nil {
		t.Errorf("the Mail connection is still marked unreadable with the old key back: %+v", u)
	}
	if n := h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1 AND client_secret_key_version = 2`, o.contoso); n != 1 {
		t.Error("Contoso's Entra connection wasn't resealed once the old key was back")
	}

	// Entering a new client secret clears the mark too.
	h.exec(`UPDATE entra_tenants SET client_secret_key_version = 7 WHERE tenant_id = $1`, o.contoso)
	h.exec(`UPDATE mail_connections SET client_secret_key_version = 7 WHERE organization_id = $1`, o.orgID)
	mark(rotated, "7")
	res := h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(),
		api.UpdateEntraTenantRequest{ClientSecret: new(contosoSeed.ClientSecret)})
	wantStatus(t, res, http.StatusOK)
	if u := decode[api.EntraTenant](t, res).Connection.ClientSecretUnreadable; u != nil {
		t.Errorf("Contoso's Entra connection is still marked unreadable after entering its client secret again: %+v", u)
	}
	secret := mailSecret
	res = h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(&secret))
	wantStatus(t, res, http.StatusOK)
	if u := decode[api.MailConnection](t, res).ClientSecretUnreadable; u != nil {
		t.Errorf("the Mail connection is still marked unreadable after entering its client secret again: %+v", u)
	}
}

// TestResealSkipsUndecryptablePendingClientSecret covers a self-rotation's
// pending client secret that no longer decrypts: the start-up reseal logs
// and skips it, and still reseals the other pending client secrets, and the
// self-rotation fails cleanly, saying why, when it next tries to finish.
func TestResealSkipsUndecryptablePendingClientSecret(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	id := h.entraSelfRotationID(o.contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	h.interruptEntraSelfRotation(id, o.contoso)
	mailID := h.mailSelfRotationID(o.orgID)
	h.leaveMailPending(mailID, o.orgID)
	h.exec(`UPDATE connection_self_rotations SET pending_key_version = 7 WHERE id = $1`, id)

	rotated, _ := masterKeys(h)
	if err := reseal.Secrets(t.Context(), h.pool, rotated, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("the start-up reseal failed, so the worker wouldn't start: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND pending_key_version = 2`, mailID); n != 1 {
		t.Error("the reseal didn't carry on to reseal the Mail connection's pending client secret")
	}
	if sr := h.entraTenant(o.avery, "contoso", o.contoso).SelfRotation; sr.Status == api.SelfRotationStatusRotationFailing || sr.LastError != nil {
		t.Errorf("the reseal changed Contoso's self-rotation: %+v", sr)
	}
	var failure *selfrotation.RotationError
	if got, err := h.selfRotatorWithKeys(rotated).Check(t.Context(), id, true); got != selfrotation.OutcomeFailed || !errors.As(err, &failure) ||
		!strings.Contains(failure.Message, "interrupted rotation stored") {
		t.Errorf("finishing the rotation: %s, %v; want a failed rotation saying why", got, err)
	}
}

// wantUnreadable checks that a connection is marked unreadable, with a
// message that contains want.
func wantUnreadable(t *testing.T, u *api.ClientSecretUnreadable, what, want string) {
	t.Helper()
	if u == nil || u.KeyVersion < 1 || u.Since.IsZero() || !strings.Contains(u.Message, want) {
		t.Errorf("%s: unreadable = %+v, want marked, with a message containing %q", what, u, want)
	}
}

func (h *harness) mailConnection(b *browser) api.MailConnection {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/contoso/mail-connection")
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.MailConnection](h.t, res)
}
