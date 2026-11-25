package httpapi_test

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/keycheck"
	"github.com/JoshSLawrence/lookout-v3/server/internal/kvconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/reseal"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// tamper flips a bit in the last byte of a sealed client secret.
const tamper = `client_secret_ciphertext = set_byte(client_secret_ciphertext, length(client_secret_ciphertext) - 1,
	get_byte(client_secret_ciphertext, length(client_secret_ciphertext) - 1) # 1)`

// tamperEntra and tamperMail break the sealed client secret of an Entra
// connection, by its Entra tenant, and of a Mail connection, by its
// Organization.
const (
	tamperEntra = `UPDATE entra_tenants SET ` + tamper + ` WHERE tenant_id = $1`
	tamperMail  = `UPDATE mail_connections SET ` + tamper + ` WHERE organization_id = $1`
)

// TestUndecryptableConnectionFailsOnlyItself covers a connection whose
// client secret no longer decrypts, because its ciphertext was tampered
// with, while the others do. The worker's start-up reseal skips it, logs it
// and marks it as unreadable, and still reseals the others, so the worker
// starts; every other connection still syncs and rotates, and the broken
// one's sync, rotations and email fail cleanly.
func TestUndecryptableConnectionFailsOnlyItself(t *testing.T) {
	parallel(t)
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
	h.exec(tamperEntra, o.fabr)
	h.exec(tamperMail, o.orgID)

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

// TestUnreadableMarkClears covers clearing a connection's unreadable mark
// once its client secret works again: at the next start, on a successful
// sync or email, and when an Organization admin enters a new client secret.
func TestUnreadableMarkClears(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	log := slog.New(slog.DiscardHandler)
	var entraCiphertext, mailCiphertext []byte
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_ciphertext FROM entra_tenants WHERE tenant_id = $1`, o.contoso).Scan(&entraCiphertext); err != nil {
		t.Fatal(err)
	}
	if err := h.pool.QueryRow(t.Context(), `SELECT client_secret_ciphertext FROM mail_connections WHERE organization_id = $1`, o.orgID).Scan(&mailCiphertext); err != nil {
		t.Fatal(err)
	}
	// mark tampers with Contoso's Entra connection and the Mail connection,
	// and starts the worker, which marks both. Fabrikam's still decrypts.
	mark := func() {
		t.Helper()
		h.exec(tamperEntra, o.contoso)
		h.exec(tamperMail, o.orgID)
		if err := reseal.Secrets(t.Context(), h.pool, h.keys, log); err != nil {
			t.Fatalf("the start-up reseal failed: %v", err)
		}
		wantUnreadable(t, h.entraTenant(o.avery, "contoso", o.contoso).Connection.ClientSecretUnreadable, "Contoso's Entra connection",
			"Enter the connection's client secret again")
		wantUnreadable(t, h.mailConnection(o.avery).ClientSecretUnreadable, "the Mail connection", "Enter the Mail connection's client secret again")
		if u := h.entraTenant(o.avery, "contoso", o.fabr).Connection.ClientSecretUnreadable; u != nil {
			t.Errorf("Fabrikam's Entra connection is marked unreadable: %+v", u)
		}
	}
	// restore puts the original client secrets back, as restoring them
	// from a backup would.
	restore := func() {
		h.exec(`UPDATE entra_tenants SET client_secret_ciphertext = $2 WHERE tenant_id = $1`, o.contoso, entraCiphertext)
		h.exec(`UPDATE mail_connections SET client_secret_ciphertext = $2 WHERE organization_id = $1`, o.orgID, mailCiphertext)
	}
	wantCleared := func(u *api.ClientSecretUnreadable, what string) {
		t.Helper()
		if u != nil {
			t.Errorf("%s is still marked unreadable: %+v", what, u)
		}
	}

	// The next start clears both marks.
	mark()
	restore()
	if err := reseal.Secrets(t.Context(), h.pool, h.keys, log); err != nil {
		t.Fatalf("the start-up reseal failed: %v", err)
	}
	wantCleared(h.entraTenant(o.avery, "contoso", o.contoso).Connection.ClientSecretUnreadable, "after a start, Contoso's Entra connection")
	wantCleared(h.mailConnection(o.avery).ClientSecretUnreadable, "after a start, the Mail connection")

	// So do a successful sync and a successful email.
	mark()
	restore()
	h.sync(o.contoso)
	wantCleared(h.entraTenant(o.avery, "contoso", o.contoso).Connection.ClientSecretUnreadable, "after a sync, Contoso's Entra connection")
	res := h.call(o.avery, http.MethodPost, "/api/v1/orgs/contoso/mail-connection/test", api.SendTestEmailRequest{To: "avery@contoso.example"})
	wantStatus(t, res, http.StatusOK)
	if dl := decode[api.NotificationDelivery](t, res); dl.Status != api.NotificationDeliveryStatusSent {
		t.Fatalf("test email = %+v, want sent", dl)
	}
	wantCleared(h.mailConnection(o.avery).ClientSecretUnreadable, "after an email, the Mail connection")

	// So does entering a new client secret.
	mark()
	res = h.call(o.avery, http.MethodPatch, "/api/v1/orgs/contoso/entra-tenants/"+o.contoso.String(),
		api.UpdateEntraTenantRequest{ClientSecret: new(contosoSeed.ClientSecret)})
	wantStatus(t, res, http.StatusOK)
	wantCleared(decode[api.EntraTenant](t, res).Connection.ClientSecretUnreadable, "after entering its client secret again, Contoso's Entra connection")
	secret := mailSecret
	res = h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(&secret))
	wantStatus(t, res, http.StatusOK)
	wantCleared(decode[api.MailConnection](t, res).ClientSecretUnreadable, "after entering its client secret again, the Mail connection")
}

// TestWrongKeyringStopsTheWorker covers a keyring that's wrong for the
// deployment, rather than one connection being broken: a master key
// version dropped too soon, a keyring older than api's, or the wrong key,
// both on the first start after upgrading to a release with key check
// values (ADR-0011) and once they're recorded. The start-up reseal fails,
// naming the setting and what to do, so the worker doesn't start, and it
// marks nothing and records no key check value for a wrong key.
func TestWrongKeyringStopsTheWorker(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	_, onlyNew := masterKeys(h)
	wrong, err := secretbox.Parse(testMasterKey(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		keys *secretbox.Keyring
		// newer, if set, is sealed under a newer master key version than
		// keys has.
		newer bool
		// checked, if set, records the key check values of the right keys
		// first.
		checked bool
		want    []string
	}{
		{"a version dropped too soon", onlyNew, false, false, []string{"master key version 1", "doesn't list", "LOOKOUT_MASTER_KEY"}},
		{"a keyring older than api's", h.keys, true, false, []string{"master key version 2", "newer than version 1", "LOOKOUT_MASTER_KEY"}},
		{"the wrong key, on upgrading", wrong, false, false,
			[]string{"none of the 3 stored values sealed with master key version 1 decrypts", "isn't the key this deployment used", "LOOKOUT_MASTER_KEY"}},
		{"the wrong key, once checked", wrong, false, true,
			[]string{"isn't the key this deployment recorded for master key version 1", "LOOKOUT_MASTER_KEY"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.newer {
				h.exec(`UPDATE entra_tenants SET client_secret_key_version = 2 WHERE tenant_id = $1`, o.fabr)
				defer h.exec(`UPDATE entra_tenants SET client_secret_key_version = 1 WHERE tenant_id = $1`, o.fabr)
			}
			if tc.checked {
				if err := keycheck.Verify(t.Context(), h.pool, h.keys, slog.New(slog.DiscardHandler)); err != nil {
					t.Fatalf("recording the right keys' key check values: %v", err)
				}
			} else {
				defer func() {
					if n := h.count(`SELECT count(*) FROM master_key_checks`); n != 0 {
						t.Errorf("%d key check values recorded for a wrong keyring", n)
					}
				}()
			}
			err := reseal.Secrets(t.Context(), h.pool, tc.keys, slog.New(slog.DiscardHandler))
			if err == nil {
				t.Fatal("the start-up reseal succeeded, so the worker would start")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q doesn't contain %q", err, want)
				}
			}
			if n := h.count(`SELECT (SELECT count(*) FROM entra_tenants WHERE client_secret_unreadable_at IS NOT NULL)
				+ (SELECT count(*) FROM mail_connections WHERE client_secret_unreadable_at IS NOT NULL)`); n != 0 {
				t.Errorf("%d connections marked unreadable", n)
			}
		})
	}
}

// TestUnreadableMarkVisibility covers who sees an Entra connection's
// unreadable mark: like the rest of the Entra tenant, every member of its
// Organization, and no one outside it.
func TestUnreadableMarkVisibility(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	h.exec(tamperEntra, o.contoso)
	if err := reseal.Secrets(t.Context(), h.pool, h.keys, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("the start-up reseal failed: %v", err)
	}

	res := h.get(o.blake.Client, "/api/v1/orgs/contoso/entra-tenants")
	wantStatus(t, res, http.StatusOK)
	var seen *api.ClientSecretUnreadable
	for _, et := range decode[api.EntraTenantList](t, res).EntraTenants {
		if et.TenantId == o.contoso {
			seen = et.Connection.ClientSecretUnreadable
		}
	}
	wantUnreadable(t, seen, "Contoso's Entra connection, as a member sees it", "Enter the connection's client secret again")

	// Through another Organization, even as its admin, the Entra tenant
	// doesn't exist; and a member of only that Organization can't list
	// Contoso's.
	h.createOrg(o.avery, "Tailspin", "tailspin")
	wantStatus(t, h.get(o.avery.Client, "/api/v1/orgs/tailspin/entra-tenants/"+o.contoso.String()), http.StatusNotFound)
	outsider := h.join(o.avery, "tailspin", "invitee")
	wantStatus(t, h.get(outsider.Client, "/api/v1/orgs/tailspin/entra-tenants/"+o.contoso.String()), http.StatusNotFound)
	wantStatus(t, h.get(outsider.Client, "/api/v1/orgs/contoso/entra-tenants"), http.StatusNotFound)
}

// TestResealSkipsUndecryptablePendingClientSecret covers a self-rotation's
// pending client secret that was tampered with: the start-up reseal logs
// and skips it, and still reseals the other pending client secrets, and the
// self-rotation fails cleanly, saying why, when it next tries to finish.
func TestResealSkipsUndecryptablePendingClientSecret(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	id := h.entraSelfRotationID(o.contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	h.interruptEntraSelfRotation(id, o.contoso)
	mailID := h.mailSelfRotationID(o.orgID)
	h.leaveMailPending(mailID, o.orgID)
	h.exec(`UPDATE connection_self_rotations SET pending_ciphertext = set_byte(pending_ciphertext, length(pending_ciphertext) - 1,
		get_byte(pending_ciphertext, length(pending_ciphertext) - 1) # 1) WHERE id = $1`, id)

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

// TestTestConnectionWithUnreadableClientSecret covers Test connection on an
// Entra connection whose client secret doesn't decrypt: it answers, like
// any other connection that doesn't work, with what to do, rather than
// failing with a 500.
func TestTestConnectionWithUnreadableClientSecret(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.exec(tamperEntra, contosoSeed.TenantID)

	res := h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/entra-tenants/"+contosoSeed.TenantID.String()+"/test", nil)
	wantStatus(t, res, http.StatusOK)
	got := decode[api.ConnectionTest](t, res)
	if got.Ok || got.Problem == nil || *got.Problem != api.ConnectionProblemClientSecretUnreadable {
		t.Errorf("test = %+v, want not ok, with problem %s", got, api.ConnectionProblemClientSecretUnreadable)
	}
	for _, want := range []string{"can't decrypt", "Enter the connection's client secret again", "master key version 1"} {
		if !strings.Contains(got.Message, want) {
			t.Errorf("message = %q, want it to contain %q", got.Message, want)
		}
	}
	if strings.Contains(string(res.Body), contosoSeed.ClientSecret) || strings.Contains(h.logs.String(), contosoSeed.ClientSecret) {
		t.Error("the response or the log contains the client secret")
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

// TestKeyringWithOneWrongKeyStopsTheWorker covers a keyring with the right
// master key versions but the wrong key for one of them, on the first start
// after upgrading, before any key check value is recorded: api has 2:A,1:M
// and the worker 2:B,1:M. None of the values sealed with version 2
// decrypts, so the worker refuses to start, and marks and reseals nothing:
// it must not reseal the version 1 values under its wrong version 2 key.
func TestKeyringWithOneWrongKeyStopsTheWorker(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	apiKeys, _ := masterKeys(h)
	workerKeys, err := secretbox.Parse("2:" + testMasterKey(t) + ",1:" + h.masterKey)
	if err != nil {
		t.Fatal(err)
	}
	// api saved Contoso's Entra connection under its version 2 key;
	// Fabrikam's and the Mail connection are still under version 1.
	version, ciphertext, err := entra.SealClientSecret(apiKeys, o.contoso, logging.Secret(contosoSeed.ClientSecret))
	if err != nil {
		t.Fatal(err)
	}
	h.exec(`UPDATE entra_tenants SET client_secret_key_version = $2, client_secret_ciphertext = $3 WHERE tenant_id = $1`,
		o.contoso, version, ciphertext)
	before := h.sealedSnapshot()

	err = reseal.Secrets(t.Context(), h.pool, workerKeys, slog.New(slog.DiscardHandler))
	if !errors.Is(err, keycheck.ErrMismatch) || !strings.Contains(err.Error(), "master key version 2") ||
		!strings.Contains(err.Error(), "LOOKOUT_MASTER_KEY") {
		t.Fatalf("the start-up reseal with a wrong version 2 key: %v; want it to refuse, naming version 2 and LOOKOUT_MASTER_KEY", err)
	}
	if after := h.sealedSnapshot(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("the refused reseal changed stored client secrets:\nbefore %v\nafter  %v", before, after)
	}
	if n := h.count(`SELECT (SELECT count(*) FROM entra_tenants WHERE client_secret_unreadable_at IS NOT NULL)
		+ (SELECT count(*) FROM mail_connections WHERE client_secret_unreadable_at IS NOT NULL)`); n != 0 {
		t.Errorf("%d connections marked unreadable", n)
	}
	// Nothing was damaged: api's keyring still opens every one.
	if got := h.openSealed(apiKeys); len(got) != 3 {
		t.Errorf("api's keyring opens %d client secrets, want 3", len(got))
	}
}

// TestWrongKeyForANewVersionStopsTheWorker covers rotating the master key
// with a different new key in api and worker: api has 2:A,1:M and records
// version 2's key check value before anything is sealed with it; the worker
// has 2:B,1:M. The worker refuses to start, rather than reseal everything
// under B, and changes nothing.
func TestWrongKeyForANewVersionStopsTheWorker(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	log := slog.New(slog.DiscardHandler)
	apiKeys, _ := masterKeys(h)
	workerKeys, err := secretbox.Parse("2:" + testMasterKey(t) + ",1:" + h.masterKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := keycheck.Verify(t.Context(), h.pool, apiKeys, log); err != nil {
		t.Fatalf("api's start: %v", err)
	}
	before := h.sealedSnapshot()

	err = reseal.Secrets(t.Context(), h.pool, workerKeys, log)
	if !errors.Is(err, keycheck.ErrMismatch) || !strings.Contains(err.Error(), "master key version 2") ||
		!strings.Contains(err.Error(), "LOOKOUT_MASTER_KEY") {
		t.Fatalf("the worker's start with another version 2 key: %v; want it to refuse, naming version 2 and LOOKOUT_MASTER_KEY", err)
	}
	if after := h.sealedSnapshot(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("the refused reseal changed stored client secrets:\nbefore %v\nafter  %v", before, after)
	}
	if n := h.count(`SELECT count(*) FROM entra_tenants WHERE client_secret_unreadable_at IS NOT NULL`); n != 0 {
		t.Errorf("%d connections marked unreadable", n)
	}
	// With api's keyring, the worker starts and reseals everything.
	if err := reseal.Secrets(t.Context(), h.pool, apiKeys, log); err != nil {
		t.Fatalf("the worker's start with api's keyring: %v", err)
	}
	if got := h.openSealed(apiKeys); len(got) != 3 {
		t.Errorf("api's keyring opens %d client secrets, want 3", len(got))
	}
}

// TestRotationWithATamperedValueKeepsStarting covers rotating the master
// key with one tampered value: the first start with 2:new,1:old marks it
// and reseals the rest under version 2, leaving the tampered value the only
// one sealed with version 1. Every later start still succeeds, because
// version 1's key is verified by its key check value, not by the values
// sealed with it.
func TestRotationWithATamperedValueKeepsStarting(t *testing.T) {
	parallel(t)
	for _, tc := range []struct {
		name string
		// tamper breaks one value, and returns the query that counts it as
		// still sealed with version 1.
		tamper func(o *selfRotationOrg) string
	}{
		{"an Entra connection", func(o *selfRotationOrg) string {
			o.h.exec(tamperEntra, o.fabr)
			return `SELECT count(*) FROM entra_tenants WHERE client_secret_key_version = 1 AND client_secret_unreadable_at IS NOT NULL`
		}},
		{"a pending self-rotation client secret", func(o *selfRotationOrg) string {
			h := o.h
			id := h.entraSelfRotationID(o.contoso)
			h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
			h.interruptEntraSelfRotation(id, o.contoso)
			h.exec(`UPDATE connection_self_rotations SET pending_ciphertext = set_byte(pending_ciphertext, length(pending_ciphertext) - 1,
				get_byte(pending_ciphertext, length(pending_ciphertext) - 1) # 1) WHERE id = $1`, id)
			return `SELECT count(*) FROM connection_self_rotations WHERE pending_key_version = 1`
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := newSelfRotationOrg(t)
			h := o.h
			log := slog.New(slog.DiscardHandler)
			// Lookout ran with version 1 before the rotation.
			if err := reseal.Secrets(t.Context(), h.pool, h.keys, log); err != nil {
				t.Fatalf("the start before the rotation: %v", err)
			}
			stillV1 := tc.tamper(o)
			rotated, _ := masterKeys(h)
			for i := 1; i <= 3; i++ {
				if err := reseal.Secrets(t.Context(), h.pool, rotated, log); err != nil {
					t.Fatalf("start %d after the rotation: %v", i, err)
				}
			}
			if n := h.count(stillV1); n != 1 {
				t.Errorf("%d tampered values left under version 1, want 1", n)
			}
			if n := h.count(`SELECT count(*) FROM entra_tenants WHERE client_secret_key_version = 2`); n == 0 {
				t.Error("nothing was resealed under version 2")
			}
		})
	}
}

// TestUpgradeRecordsKeyCheckValues covers the first start after upgrading
// to a release with key check values (ADR-0011): stored values exist, and
// no key check value does. A wrong key records nothing and refuses to
// start; the right one records one for each version it has.
func TestUpgradeRecordsKeyCheckValues(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	log := slog.New(slog.DiscardHandler)
	wrong, err := secretbox.Parse(testMasterKey(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := keycheck.Verify(t.Context(), h.pool, wrong, log); !errors.Is(err, keycheck.ErrMismatch) {
		t.Errorf("upgrading with the wrong key: %v, want ErrMismatch", err)
	}
	if n := h.count(`SELECT count(*) FROM master_key_checks`); n != 0 {
		t.Fatalf("%d key check values recorded for the wrong key", n)
	}
	rotated, _ := masterKeys(h)
	if err := keycheck.Verify(t.Context(), h.pool, rotated, log); err != nil {
		t.Fatalf("upgrading with the right keys: %v", err)
	}
	if n := h.count(`SELECT count(*) FROM master_key_checks`); n != 2 {
		t.Errorf("%d key check values recorded, want 2", n)
	}
	if err := keycheck.Verify(t.Context(), h.pool, wrong, log); !errors.Is(err, keycheck.ErrMismatch) {
		t.Errorf("the wrong key once checked: %v, want ErrMismatch", err)
	}
}

// sealedSnapshot is every connection's sealed client secret: its master key
// version and ciphertext, by where it's stored.
func (h *harness) sealedSnapshot() map[string]string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `
		SELECT 'entra ' || tenant_id, client_secret_key_version, encode(client_secret_ciphertext, 'hex') FROM entra_tenants
		UNION ALL
		SELECT 'mail ' || organization_id, client_secret_key_version, encode(client_secret_ciphertext, 'hex') FROM mail_connections
		UNION ALL
		SELECT 'key vault ' || id, client_secret_key_version, encode(client_secret_ciphertext, 'hex') FROM key_vault_connections`)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var where, ciphertext string
		var version int32
		if err := rows.Scan(&where, &version, &ciphertext); err != nil {
			h.t.Fatal(err)
		}
		out[where] = fmt.Sprintf("%d:%s", version, ciphertext)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// TestSelfRotationClearsUnreadableMark covers a self-rotation switching a
// connection to a new client secret, sealed afresh: it clears the
// connection's unreadable mark, for the Entra connection, the Mail
// connection and a Key Vault connection, even one that doesn't decrypt.
func TestSelfRotationClearsUnreadableMark(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	ctx := t.Context()

	// The Mail connection's app registration is in Contoso, whose Entra
	// connection can rotate its client secret.
	mailApp := h.graph.AddApplication(o.contoso, azure.FakeApp{DisplayName: "Lookout mail"})
	created, err := h.graph.Tenant(azure.FakeConnection(o.contoso)).AddPassword(ctx, mailApp.ObjectID, "mail", time.Now().AddDate(0, 0, 90))
	if err != nil {
		t.Fatal(err)
	}
	value := created.Value.Reveal()
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", api.SetMailConnectionRequest{
		TenantId: o.contoso, ClientId: mailApp.AppID, SenderMailbox: "lookout@contoso.example", ClientSecret: &value,
	}), http.StatusOK)
	h.sync(o.contoso)
	entraID, mailID := h.entraSelfRotationID(o.contoso), h.mailSelfRotationID(o.orgID)
	h.mustSelfRotate(entraID, false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(mailID, false, selfrotation.OutcomeChecked)

	// Both are marked, as a start that couldn't decrypt them leaves them.
	h.exec(`UPDATE entra_tenants SET client_secret_unreadable_at = now(), client_secret_unreadable_reason = 'unreadable' WHERE tenant_id = $1`, o.contoso)
	h.exec(`UPDATE mail_connections SET client_secret_unreadable_at = now(), client_secret_unreadable_reason = 'unreadable' WHERE organization_id = $1`, o.orgID)

	h.mustSelfRotate(entraID, true, selfrotation.OutcomeRotated)
	if u := h.entraTenant(o.avery, "contoso", o.contoso).Connection.ClientSecretUnreadable; u != nil {
		t.Errorf("Contoso's Entra connection is still marked unreadable after its self-rotation: %+v", u)
	}
	h.mustSelfRotate(mailID, true, selfrotation.OutcomeRotated)
	if u := h.mailConnection(o.avery).ClientSecretUnreadable; u != nil {
		t.Errorf("the Mail connection is still marked unreadable after its self-rotation: %+v", u)
	}

	// A Key Vault connection's that really doesn't decrypt, as a start finds.
	// Lookout knew which client secret it is, so it rotates it when it's due.
	k := o.addKeyVaultApp(o.contoso, "Vault writer", 90)
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeChecked)
	h.exec(`UPDATE key_vault_connections SET `+tamper+` WHERE id = $1`, k.Id)
	if _, err := kvconn.ResealSecrets(ctx, h.pool, h.keys, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	if u := o.keyVaultConnectionOf(k.Id).ClientSecretUnreadable; u == nil {
		t.Fatal("the Key Vault connection isn't marked unreadable")
	}
	h.shiftClock(70)
	h.mustSelfRotate(k.rotation, false, selfrotation.OutcomeRotated)
	if u := o.keyVaultConnectionOf(k.Id).ClientSecretUnreadable; u != nil {
		t.Errorf("the Key Vault connection is still marked unreadable after its self-rotation: %+v", u)
	}
	if _, creds := h.keyVaultCredentials(k.Id); h.graph.Tenant(creds).CheckToken(ctx) != nil {
		t.Error("the Key Vault connection's new client secret doesn't work")
	}
	// One that's never been looked at can't be matched, so it isn't rotated,
	// and nothing is told of its expiry.
	unseen := o.addKeyVaultApp(o.contoso, "Unseen writer", 20)
	h.exec(`UPDATE key_vault_connections SET `+tamper+` WHERE id = $1`, unseen.Id)
	h.mustSelfRotate(unseen.rotation, false, selfrotation.OutcomeChecked)
	if sr := o.keyVaultConnectionOf(unseen.Id).SelfRotation; sr.Status != api.SelfRotationStatusPending || sr.ExpiryStatus != api.SelfRotationExpiryStatusUnchecked {
		t.Errorf("unreadable before its first look: %+v", sr)
	}
}
