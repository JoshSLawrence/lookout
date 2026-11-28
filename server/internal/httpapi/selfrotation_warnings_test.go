package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// tokenHookGraph is a Graph whose token requests a test can intercept: onToken
// runs before each one, and its error, if any, is Entra's answer.
type tokenHookGraph struct {
	azure.Graph
	onToken func(c azure.Credentials) error
}

func (g *tokenHookGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return &tokenHookTenant{TenantGraph: g.Graph.Tenant(c), g: g, c: c}
}

type tokenHookTenant struct {
	azure.TenantGraph
	g *tokenHookGraph
	c azure.Credentials
}

func (t *tokenHookTenant) CheckToken(ctx context.Context) error {
	if t.g.onToken != nil {
		if err := t.g.onToken(t.c); err != nil {
			return err
		}
	}
	return t.TenantGraph.CheckToken(ctx)
}

// selfRotatorWith is a self-rotator, as the harness's, that reaches Entra
// through g.
func (h *harness) selfRotatorWith(g azure.Graph) *selfrotation.Rotator {
	h.t.Helper()
	jobs, err := river.NewClient(riverpgxv5.New(h.pool), &river.Config{Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		h.t.Fatal(err)
	}
	r, err := selfrotation.NewRotator(h.pool, selfrotation.RotatorOptions{Keys: h.keys, Graph: g, KeyVault: h.keyVault, Recorder: notify.NewRecorder(jobs), PublicBaseURL: h.base})
	if err != nil {
		h.t.Fatal(err)
	}
	r.VerifyFor, r.VerifyEvery, r.RemoveWait = 300*time.Millisecond, 20*time.Millisecond, 10*time.Millisecond
	return r
}

// dependentConnection is a kind of connection whose client secret Lookout
// rotates through the Entra connection of the same Entra tenant, rather than
// itself.
type dependentConnection struct {
	// name is what emails call the one that save sets up, and app its app
	// registration's display name.
	name, app string
	// save sets it up, in an Entra tenant, with a client ID and client secret.
	save func(h *harness, admin *browser, tenantID, clientID uuid.UUID, value string)
	// id is its self-rotation, which it creates, as the scheduler would.
	id func(h *harness) uuid.UUID
	// view is its self-rotation as the API shows it.
	view func(h *harness, admin *browser) api.SelfRotation
}

var mailKind = dependentConnection{
	name: "the Mail connection", app: "Lookout mail",
	save: func(h *harness, admin *browser, tenantID, clientID uuid.UUID, value string) {
		h.t.Helper()
		wantStatus(h.t, h.call(admin, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", api.SetMailConnectionRequest{
			TenantId: tenantID, ClientId: clientID, SenderMailbox: "lookout@contoso.example", ClientSecret: &value,
		}), http.StatusOK)
	},
	id: func(h *harness) uuid.UUID {
		h.t.Helper()
		var org uuid.UUID
		if err := h.pool.QueryRow(h.t.Context(), `SELECT id FROM organizations WHERE slug = 'contoso'`).Scan(&org); err != nil {
			h.t.Fatal(err)
		}
		return h.mailSelfRotationID(org)
	},
	view: func(h *harness, admin *browser) api.SelfRotation { return h.mailSelfRotation(admin) },
}

var keyVaultKind = dependentConnection{
	name: "the Key Vault connection Vault writer", app: "Lookout vault writer",
	save: func(h *harness, admin *browser, tenantID, clientID uuid.UUID, value string) {
		h.t.Helper()
		h.addKeyVaultConnection(admin, "Vault writer", tenantID, clientID, value)
	},
	id: func(h *harness) uuid.UUID {
		h.t.Helper()
		return h.keyVaultSelfRotationID(h.keyVaultConnectionNamed("Vault writer"))
	},
	view: func(h *harness, admin *browser) api.SelfRotation {
		h.t.Helper()
		res := h.get(admin.Client, keyVaultConnectionPath(h.keyVaultConnectionNamed("Vault writer")))
		wantStatus(h.t, res, http.StatusOK)
		return decode[api.KeyVaultConnection](h.t, res).SelfRotation
	},
}

// eachDependentConnection runs fn for each kind, alongside each other.
func eachDependentConnection(t *testing.T, fn func(t *testing.T, k dependentConnection)) {
	t.Helper()
	for _, k := range []dependentConnection{mailKind, keyVaultKind} {
		t.Run(k.name, func(t *testing.T) {
			parallel(t)
			fn(t, k)
		})
	}
}

// dependentApp adds k's app registration to Contoso, with a client secret
// expiring in days, and sets k up with it. mirror says whether Lookout syncs
// it before it's set up.
func (o *selfRotationOrg) dependentApp(k dependentConnection, days int, mirror bool) (azure.Application, azure.NewClientSecret) {
	h := o.h
	h.t.Helper()
	app := h.graph.AddApplication(o.contoso, azure.FakeApp{DisplayName: k.app})
	created, err := h.graph.Tenant(azure.FakeConnection(o.contoso)).AddPassword(h.t.Context(), app.ObjectID, "first", time.Now().AddDate(0, 0, days))
	if err != nil {
		h.t.Fatal(err)
	}
	if mirror {
		h.sync(o.contoso)
	}
	k.save(h, o.avery, o.contoso, app.AppID, created.Value.Reveal())
	if mirror {
		h.sync(o.contoso)
	}
	return app, created
}

// mailApp is dependentApp for the Mail connection.
func (o *selfRotationOrg) mailApp(days int, mirror bool) (azure.Application, azure.NewClientSecret) {
	o.h.t.Helper()
	return o.dependentApp(mailKind, days, mirror)
}

func (h *harness) mailSelfRotation(b *browser) api.SelfRotation {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/contoso/mail-connection")
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.MailConnection](h.t, res).SelfRotation
}

// TestSelfRotationReadsUnmirroredAppRegistration covers a Mail connection or
// Key Vault connection whose app registration Lookout doesn't mirror: it reads
// its client secrets live through the Entra connection of the same Entra
// tenant, and warns before the stored one expires.
func TestSelfRotationReadsUnmirroredAppRegistration(t *testing.T) {
	t.Parallel()
	eachDependentConnection(t, func(t *testing.T, k dependentConnection) {
		o := newSelfRotationOrg(t)
		h := o.h
		_, created := o.dependentApp(k, 20, false)
		id := k.id(h)
		h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)

		sr := k.view(h, o.avery)
		if sr.Status != api.SelfRotationStatusBlocked || sr.ExpiryStatus != api.SelfRotationExpiryStatusKnown ||
			sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != created.KeyID || sr.Problem == nil || !strings.Contains(*sr.Problem, k.name[:len("the Key")]) {
			t.Fatalf("self-rotation of an unmirrored app registration = %+v", sr)
		}
		if got := h.mailTo("Expiry warning: " + k.name); !slices.Equal(got, []string{"avery@contoso.example"}) {
			t.Fatalf("Expiry warnings went to %v, want the Organization admin once", got)
		}
	})
}

// TestSelfRotationWithoutReaderRemindsWeekly covers a Mail connection or Key
// Vault connection in an Entra tenant no Entra connection can read: Lookout
// can't see the credential, so it reminds Organization admins every week, and
// says it can't rotate it either.
func TestSelfRotationWithoutReaderRemindsWeekly(t *testing.T) {
	t.Parallel()
	eachDependentConnection(t, func(t *testing.T, k dependentConnection) {
		o := newSelfRotationOrg(t)
		h := o.h
		tenant := uuid.New()
		k.save(h, o.avery, tenant, uuid.New(), "nobody-can-read-it")
		id := k.id(h)
		h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
		h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
		sr := k.view(h, o.avery)
		if sr.Status != api.SelfRotationStatusBlocked || sr.ExpiryStatus != api.SelfRotationExpiryStatusUnseen || sr.Problem == nil ||
			!strings.Contains(*sr.Problem, "can't see this credential") || !strings.Contains(*sr.Problem, "no Entra tenant "+tenant.String()+" registered") {
			t.Fatalf("self-rotation of a connection nobody can read = %+v", sr)
		}
		if got := h.mailTo("Expiry unknown: " + k.name); !slices.Equal(got, []string{"avery@contoso.example"}) {
			t.Fatalf("reminders went to %v, want the Organization admin once", got)
		}
		h.exec(`UPDATE connection_self_rotations SET expiry_unknown_notified_at = now() - interval '8 days' WHERE id = $1`, id)
		h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
		if got := h.mailTo("Expiry unknown: " + k.name); len(got) != 2 {
			t.Fatalf("%d reminders a week later, want 2", len(got))
		}
	})
}

// appReadHookGraph is a Graph whose reads of an app registration by its
// client ID a test can fail: fail runs before each one, and its error, if
// any, is Graph's answer.
type appReadHookGraph struct {
	azure.Graph
	fail func() error
}

func (g *appReadHookGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	return &appReadHookTenant{TenantGraph: g.Graph.Tenant(c), g: g}
}

type appReadHookTenant struct {
	azure.TenantGraph
	g *appReadHookGraph
}

func (t *appReadHookTenant) ApplicationByAppID(ctx context.Context, appID uuid.UUID) (azure.Application, error) {
	if t.g.fail != nil {
		if err := t.g.fail(); err != nil {
			return azure.Application{}, err
		}
	}
	return t.TenantGraph.ApplicationByAppID(ctx, appID)
}

// TestSelfRotationKeepsExpiryThroughTemporaryGraphFailures covers a Mail
// connection or Key Vault connection whose app registration Lookout reads
// live: a timeout, throttling or a server error keeps the expiry status
// Lookout had and emails nobody. A definite answer, such as a 403, makes it
// unseen, and so do a day of such failures in a row.
func TestSelfRotationKeepsExpiryThroughTemporaryGraphFailures(t *testing.T) {
	t.Parallel()
	eachDependentConnection(t, testTemporaryGraphFailures)
}

func testTemporaryGraphFailures(t *testing.T, k dependentConnection) {
	o := newSelfRotationOrg(t)
	h := o.h
	_, created := o.dependentApp(k, 20, false)
	id := k.id(h)
	var fail error
	r := h.selfRotatorWith(&appReadHookGraph{Graph: h.graph, fail: func() error { return fail }})
	check := func(want string) {
		t.Helper()
		if out, err := r.Check(t.Context(), id, false); out != selfrotation.OutcomeChecked || err != nil {
			t.Fatalf("look: %s, %v; want checked", out, err)
		}
		if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND expiry_status = $2`, id, want); n != 1 {
			t.Fatalf("after Graph answered %v, the expiry status isn't %s", fail, want)
		}
	}
	temporary := []error{
		&azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: &azure.GraphError{Status: http.StatusServiceUnavailable, Code: "serviceUnavailable"}},
		&azure.GraphError{Status: http.StatusTooManyRequests, Code: "TooManyRequests"},
		fmt.Errorf("read the app registration: %w", context.DeadlineExceeded),
	}

	unknownMail := func() []string {
		t.Helper()
		h.deliverAll()
		var texts []string
		for _, s := range h.mail.Sent() {
			if strings.Contains(s.Message.Subject, "Expiry unknown: "+k.name) {
				texts = append(texts, s.Message.Text)
			}
		}
		return texts
	}

	// Never yet seen: it stays unchecked.
	for _, fail = range temporary {
		check(selfrotation.ExpiryUnchecked)
	}
	if got := unknownMail(); len(got) != 0 {
		t.Fatalf("%d Expiry unknown emails after temporary Graph failures, want none", len(got))
	}

	// After a day of them in a row, Lookout can't see it, and says why.
	h.exec(`UPDATE connection_self_rotations SET expiry_unsure_since = now() - interval '25 hours' WHERE id = $1`, id)
	fail = temporary[1] // Graph throttled the last read.
	check(selfrotation.ExpiryUnseen)
	texts := unknownMail()
	if len(texts) != 1 {
		t.Fatalf("%d Expiry unknown emails after a day of temporary Graph failures, want 1", len(texts))
	}
	if text := flatText(texts[0]); !strings.Contains(text, "kept failing for more than 24 hours") || !strings.Contains(text, "throttling Lookout") {
		t.Errorf("the Expiry unknown email doesn't say why or what to do:\n%s", texts[0])
	}
	if sr := k.view(h, o.avery); sr.Problem == nil || !strings.Contains(*sr.Problem, "kept failing for more than 24 hours") {
		t.Errorf("self-rotation after a day of temporary Graph failures = %+v", sr)
	}

	// A 403 is definite: Lookout can't see the credential, and the run of
	// failures is over.
	fail = &azure.ConnectionError{Problem: azure.ProblemConsentMissing, Err: &azure.GraphError{Status: http.StatusForbidden, Code: "Authorization_RequestDenied"}}
	check(selfrotation.ExpiryUnseen)
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND expiry_unsure_since IS NULL`, id); n != 1 {
		t.Error("a definite answer didn't end the run of temporary failures")
	}
	if sr := k.view(h, o.avery); sr.Problem == nil || !strings.Contains(*sr.Problem, "no Entra connection of this Organization can read") {
		t.Errorf("self-rotation after a 403 = %+v", sr)
	}
	if got := unknownMail(); len(got) != 1 {
		t.Fatalf("%d Expiry unknown emails after a 403 a moment later, want still 1", len(got))
	}

	// A week on, a reminder is due, but a temporary failure keeps it
	// unseen and reminds nobody.
	h.exec(`UPDATE connection_self_rotations SET expiry_unknown_notified_at = now() - interval '8 days' WHERE id = $1`, id)
	for _, fail = range temporary {
		check(selfrotation.ExpiryUnseen)
	}
	if got := unknownMail(); len(got) != 1 {
		t.Fatalf("%d Expiry unknown emails after temporary Graph failures, want still 1", len(got))
	}

	// The outage ends with a definite answer that it's still unseen: the
	// overdue reminder goes out.
	fail = &azure.ConnectionError{Problem: azure.ProblemConsentMissing, Err: &azure.GraphError{Status: http.StatusForbidden, Code: "Authorization_RequestDenied"}}
	check(selfrotation.ExpiryUnseen)
	if got := unknownMail(); len(got) != 2 {
		t.Fatalf("%d Expiry unknown emails once the outage ended with a 403, want 2", len(got))
	}

	// Once Graph answers, Lookout knows it.
	fail = nil
	check(selfrotation.ExpiryKnown)
	if sr := k.view(h, o.avery); sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != created.KeyID {
		t.Fatalf("self-rotation once Graph answers = %+v", sr)
	}

	// A look that knows the expiry without reading the app registration
	// ends any run of failures left over.
	h.exec(`UPDATE connection_self_rotations SET expiry_unsure_since = now() - interval '1 hour' WHERE id = $1`, id)
	check(selfrotation.ExpiryKnown)
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND expiry_unsure_since IS NULL AND NOT expiry_unseen_by_outage`, id); n != 1 {
		t.Error("a look that knew the expiry left a run of failures in place")
	}
}

// TestMailSelfRotationProblemsAreForAdmins covers the master list: only
// Organization admins, who alone may see the Mail connection, see what's
// wrong with its self-rotation.
func TestMailSelfRotationProblemsAreForAdmins(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	o.mailApp(90, true)
	id := h.mailSelfRotationID(o.orgID)
	h.exec(`UPDATE connection_self_rotations SET blocked = 'read_only', last_error = 'the last rotation failed' WHERE id = $1`, id)
	for _, c := range []struct {
		who   *browser
		admin bool
	}{{o.avery, true}, {o.blake, false}} {
		a := findApp(h.appRegistrations(c.who, "contoso", "name=Lookout mail"), "Lookout mail")
		if a == nil || a.SelfRotation == nil {
			t.Fatalf("the mail app registration has no self-rotation: %+v", a)
		}
		if shown := a.SelfRotation.Problem != nil && a.SelfRotation.LastError != nil; shown != c.admin {
			t.Errorf("admin %v sees the problem and last error: %v", c.admin, shown)
		}
		if hidden := a.SelfRotation.Problem == nil && a.SelfRotation.LastError == nil; hidden == c.admin {
			t.Errorf("admin %v has them hidden: %v", c.admin, hidden)
		}
	}
}

// TestSelfRotationAmbiguousWarnsAboutSoonest covers several client secrets
// with the stored one's hint: Lookout doesn't rotate, and warns before the
// soonest of them expires, saying it can't tell which is stored.
func TestSelfRotationAmbiguousWarnsAboutSoonest(t *testing.T) {
	t.Parallel()
	eachDependentConnection(t, testAmbiguousSelfRotation)
}

func testAmbiguousSelfRotation(t *testing.T, k dependentConnection) {
	o := newSelfRotationOrg(t)
	h := o.h
	app := h.graph.AddApplication(o.contoso, azure.FakeApp{DisplayName: k.app})
	tg := h.graph.Tenant(azure.FakeConnection(o.contoso))
	stored, err := tg.AddPassword(t.Context(), app.ObjectID, "first", time.Now().AddDate(0, 0, 90))
	if err != nil {
		t.Fatal(err)
	}
	twin, err := tg.AddPassword(t.Context(), app.ObjectID, "its twin", time.Now().AddDate(0, 0, 10))
	if err != nil {
		t.Fatal(err)
	}
	value := stored.Value.Reveal()
	h.graph.SetClientSecretHint(o.contoso, app.ObjectID, twin.KeyID, value[:3])
	k.save(h, o.avery, o.contoso, app.AppID, value)
	h.sync(o.contoso)
	id := k.id(h)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)

	sr := k.view(h, o.avery)
	if sr.ExpiryStatus != api.SelfRotationExpiryStatusAmbiguous || sr.ExpiresAt == nil || !sr.ExpiresAt.Equal(*twin.End) {
		t.Fatalf("ambiguous self-rotation = %+v, want expiring with the soonest, %s", sr, twin.End)
	}
	h.deliverAll()
	warnings := 0
	for _, s := range h.mail.Sent() {
		if strings.Contains(s.Message.Subject, "Expiry warning: "+k.name) {
			warnings++
			if !strings.Contains(flatText(s.Message.Text), "soonest of them to expire") {
				t.Errorf("the Expiry warning doesn't say it's ambiguous:\n%s", s.Message.Text)
			}
		}
	}
	if warnings != 1 || h.graph.PasswordsAdded(o.contoso) != 2 {
		t.Fatalf("%d Expiry warnings and %d client secrets created; want 1 warning and no rotation", warnings, h.graph.PasswordsAdded(o.contoso)-2)
	}
}

// leavePending makes a forced rotation of Contoso's Entra connection fail
// its token check and fail to remove its new client secret, so it's left
// pending, and returns its key ID.
func (o *selfRotationOrg) leavePending(id uuid.UUID) uuid.UUID {
	h := o.h
	h.t.Helper()
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	h.graph.RejectNewClientSecrets(o.contoso, true)
	h.graph.FailNextRemovePasswords(o.contoso, 4)
	if _, err := h.selfRotate(id, true); err == nil {
		h.t.Fatal("the rotation succeeded, want it to fail")
	}
	h.graph.RejectNewClientSecrets(o.contoso, false)
	var pending *uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `SELECT pending_key_id FROM connection_self_rotations WHERE id = $1`, id).Scan(&pending); err != nil || pending == nil {
		h.t.Fatalf("no client secret left pending: %v", err)
	}
	return *pending
}

// TestSelfRotationTurnedOffMidRotation covers turning self-rotation off
// while a rotation has a new client secret pending: Lookout removes it
// rather than switch to it, whether the rotation was interrupted or is
// still waiting for its tokens.
func TestSelfRotationTurnedOffMidRotation(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	conn := connectionAppID(contoso)
	id := h.entraSelfRotationID(contoso)
	path := "/api/v1/orgs/contoso/entra-tenants/" + contoso.String() + "/self-rotation"
	before, oldCreds := h.entraConnection(contoso)

	// A rotation interrupted with a client secret pending.
	pending := o.leavePending(id)
	wantStatus(t, h.call(o.avery, http.MethodPut, path, api.SetSelfRotationRequest{Enabled: false}), http.StatusOK)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	if slices.Contains(clientSecretKeyIDs(h.fakeApp(contoso, conn)), pending) {
		t.Fatal("the pending client secret is still in Entra")
	}
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND pending_key_id IS NULL`, id); n != 1 {
		t.Fatal("Lookout still has the client secret pending")
	}

	// A rotation turned off while it waits for Entra's tokens.
	wantStatus(t, h.call(o.avery, http.MethodPut, path, api.SetSelfRotationRequest{Enabled: true}), http.StatusOK)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	keys := clientSecretKeyIDs(h.fakeApp(contoso, conn))
	r := h.selfRotatorWith(&tokenHookGraph{Graph: h.graph, onToken: func(c azure.Credentials) error {
		if c.ClientSecret != oldCreds.ClientSecret {
			h.exec(`UPDATE connection_self_rotations SET enabled = false WHERE id = $1`, id)
		}
		return nil
	}})
	if out, err := r.Check(t.Context(), id, true); out != selfrotation.OutcomeSkipped || err != nil {
		t.Fatalf("a rotation turned off midway: %s, %v; want skipped", out, err)
	}
	after, creds := h.entraConnection(contoso)
	if string(after.ClientSecretCiphertext) != string(before.ClientSecretCiphertext) || creds.ClientSecret != oldCreds.ClientSecret {
		t.Fatal("Lookout switched to the new client secret after self-rotation was turned off")
	}
	if got := clientSecretKeyIDs(h.fakeApp(contoso, conn)); !slices.Equal(got, keys) {
		t.Fatalf("the app registration has %v, want only %v", got, keys)
	}
}

// TestSelfRotationBlockedWithPendingFails covers a rotation that left a
// client secret pending when Lookout may no longer write to the app
// registration: it can neither finish nor remove it, so Organization
// admins hear Self-rotation failed, once.
func TestSelfRotationBlockedWithPendingFails(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	pending := o.leavePending(id)
	h.graph.SetWriteMode(contoso, azure.WriteModeReadOnly)
	h.exec(`UPDATE entra_tenants SET write_mode_checked_at = NULL WHERE tenant_id = $1`, contoso)
	h.sync(contoso)

	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	if got := h.mailTo("Self-rotation failed: the Entra connection of Contoso"); len(got) != 1 {
		t.Fatalf("%d Self-rotation failed emails, want 1", len(got))
	}
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = $1 AND data->>'stuck' = 'true'`, string(notify.KindConnectionRotationFailed)); n != 1 {
		t.Errorf("%d Self-rotation failed events say it's stuck, want 1", n)
	}
	sr := h.entraTenant(o.avery, "contoso", contoso).SelfRotation
	if sr.LastError == nil || !strings.Contains(*sr.LastError, pending.String()) || sr.FailingSince == nil {
		t.Fatalf("self-rotation stuck with a pending client secret = %+v", sr)
	}
}

// TestSelfRotationStuckLeavesOutAnAmbiguousExpiry covers a stuck rotation
// whose stored client secret shares its hint with another: Lookout can't
// tell when it expires, so Self-rotation failed gives no date, rather than
// the soonest of theirs as if it were the stored one's.
func TestSelfRotationStuckLeavesOutAnAmbiguousExpiry(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	_, creds := h.entraConnection(contoso)
	twin, err := h.graph.Tenant(azure.FakeConnection(contoso)).AddPassword(t.Context(), connectionAppID(contoso), "its twin", time.Now().AddDate(0, 0, 20))
	if err != nil {
		t.Fatal(err)
	}
	h.graph.SetClientSecretHint(contoso, connectionAppID(contoso), twin.KeyID, creds.ClientSecret.Reveal()[:3])
	// As after a client secret is saved, Lookout hasn't matched it yet.
	h.exec(`UPDATE connection_self_rotations SET key_id = NULL, end_at = NULL, expiry_status = 'unchecked' WHERE id = $1`, id)
	h.sync(contoso)
	o.leavePending(id)
	h.graph.SetWriteMode(contoso, azure.WriteModeReadOnly)
	h.exec(`UPDATE entra_tenants SET write_mode_checked_at = NULL WHERE tenant_id = $1`, contoso)
	h.sync(contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)

	if sr := h.entraTenant(o.avery, "contoso", contoso).SelfRotation; sr.ExpiryStatus != api.SelfRotationExpiryStatusAmbiguous {
		t.Fatalf("self-rotation = %+v, want its expiry ambiguous", sr)
	}
	if n := h.count(`SELECT count(*) FROM notification_events WHERE kind = $1 AND data->>'stuck' = 'true' AND NOT data ? 'currentExpiresAt'`, string(notify.KindConnectionRotationFailed)); n != 1 {
		t.Errorf("%d stuck Self-rotation failed events without an expiry, want 1", n)
	}
	h.deliverAll()
	sent := 0
	for _, s := range h.mail.Sent() {
		if !strings.Contains(s.Message.Subject, "Self-rotation failed: the Entra connection of Contoso") {
			continue
		}
		sent++
		text := flatText(s.Message.Text)
		if !strings.Contains(text, "Lookout still uses the client secret it has.") {
			t.Errorf("Self-rotation failed doesn't say Lookout still uses its client secret:\n%s", s.Message.Text)
		}
		for _, never := range []string{"keeps working until", "Current client secret expires", "Fix before"} {
			if strings.Contains(text, never) || strings.Contains(s.Message.HTML, never) {
				t.Errorf("Self-rotation failed says %q of an expiry Lookout doesn't know:\n%s", never, s.Message.Text)
			}
		}
	}
	if sent != 1 {
		t.Fatalf("%d Self-rotation failed emails, want 1", sent)
	}
}

// TestSelfRotationSwitchesOnOneToken covers Entra accepting a new client secret
// only now and again, as it does on an app registration that's signing in:
// Lookout switches as soon as Entra has issued one token with it, however many
// refusals came first, within VerifyFor. With none, it keeps the old one. What it
// says doesn't tell anyone to save a client secret.
func TestSelfRotationSwitchesOnOneToken(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	_, current := h.entraConnection(contoso)
	calls, accept := 0, 4
	r := h.selfRotatorWith(&tokenHookGraph{Graph: h.graph, onToken: func(azure.Credentials) error {
		if calls++; calls != accept {
			return &azure.ConnectionError{Problem: azure.ProblemInvalidSecret, Err: errors.New("fake: not everywhere in Entra yet")}
		}
		return nil
	}})
	if out, err := r.Check(t.Context(), id, true); out != selfrotation.OutcomeRotated || err != nil || calls != accept {
		t.Fatalf("rotation: %s, %v, after %d token requests; want %d", out, err, calls, accept)
	}
	_, switched := h.entraConnection(contoso)
	if switched.ClientSecret == current.ClientSecret {
		t.Fatal("it didn't switch")
	}

	// The first one accepted is enough.
	calls, accept = 0, 1
	if out, err := r.Check(t.Context(), id, true); out != selfrotation.OutcomeRotated || err != nil || calls != 1 {
		t.Fatalf("rotation: %s, %v, after %d token requests; want 1", out, err, calls)
	}

	_, switched = h.entraConnection(contoso)
	calls, accept = 0, -1
	out, err := r.Check(t.Context(), id, true)
	var failure *selfrotation.RotationError
	if out != selfrotation.OutcomeFailed || !errors.As(err, &failure) || calls < 2 {
		t.Fatalf("never accepted: %s, %v, after %d token requests", out, err, calls)
	}
	want := "Entra didn't accept the new client secret yet: it issued no token with it within " + r.VerifyFor.String() +
		". Lookout removed it and keeps the current one, and will try again."
	if failure.Message != want {
		t.Errorf("it says %q, want %q", failure.Message, want)
	}
	if _, now := h.entraConnection(contoso); now.ClientSecret != switched.ClientSecret {
		t.Fatal("Lookout switched without a token")
	}

	// What ended the check is what it says: the rotation's own time running
	// out before VerifyFor, as after a slow look at the connection, rather than
	// that Entra refused. Stopped, as the worker stops, it's no failure at all:
	// the new client secret goes, and the next look rotates. The test ends the
	// rotation's context as the check begins, not by the clock.
	slowGraph := &tokenHookGraph{Graph: hookGraph{Graph: h.graph, h: h.hooks}}
	slow := h.selfRotatorWith(slowGraph)
	slow.VerifyFor = time.Hour
	outOfTime := "Lookout ran out of time to check that Entra accepts the new client secret: this rotation's time was up " +
		"before Entra had issued a token with it, and before the 1h0m0s that Lookout gives it. Lookout removed it and keeps the current one, and will try again."
	for name, tc := range map[string]struct {
		end func(c *endingContext)
		// asking makes it end as the request waits for Entra, which then
		// gives no answer, only the context's error: nothing to advise on.
		asking bool
		// want is what the failure says, or "" if it's no failure.
		want string
	}{
		"out of time":            {(*endingContext).expire, false, outOfTime},
		"out of time as it asks": {(*endingContext).expire, true, outOfTime},
		"stopped":                {(*endingContext).stop, false, ""},
		"stopped as it asks":     {(*endingContext).stop, true, ""},
	} {
		ctx := newEndingContext(t.Context(), time.Now().Add(30*time.Minute))
		slowGraph.onToken = func(azure.Credentials) error {
			tc.end(ctx)
			if tc.asking {
				return ctx.Err()
			}
			return &azure.ConnectionError{Problem: azure.ProblemInvalidSecret, Err: errors.New("fake: not everywhere in Entra yet")}
		}
		failures := h.selfRotationFailures(id)
		out, err = slow.Check(ctx, id, true)
		if tc.want == "" {
			if out != selfrotation.OutcomeInterrupted || !errors.Is(err, selfrotation.ErrInterrupted) || h.selfRotationFailures(id) != failures {
				t.Errorf("%s: %s, %v, %d failures counted; want it interrupted, with none", name, out, err, h.selfRotationFailures(id)-failures)
			}
			continue
		}
		if out != selfrotation.OutcomeFailed || !errors.As(err, &failure) || failure.Message != tc.want {
			t.Errorf("%s: %s, %v; want it to say %q", name, out, err, tc.want)
		}
	}

	// Entra refused it for all of VerifyFor; the rotation's time then runs
	// out as it fails to remove the client secret, which says nothing of
	// what Entra did.
	ctx := newEndingContext(t.Context(), time.Now().Add(30*time.Minute))
	full := h.selfRotatorWith(&tokenHookGraph{Graph: hookGraph{Graph: h.graph, h: h.hooks}, onToken: func(azure.Credentials) error {
		return &azure.ConnectionError{Problem: azure.ProblemInvalidSecret, Err: errors.New("fake: not everywhere in Entra yet")}
	}})
	h.hooks.removePassword = func(context.Context, func(context.Context) error) error {
		ctx.expire()
		return errors.New("fake: Graph didn't answer")
	}
	defer func() { h.hooks.removePassword = nil }()
	out, err = full.Check(ctx, id, true)
	want = "Entra didn't accept the new client secret yet: it issued no token with it within " + full.VerifyFor.String() + "."
	if out != selfrotation.OutcomeFailed || !errors.As(err, &failure) || !strings.HasPrefix(failure.Message, want) ||
		!strings.Contains(failure.Message, "It couldn't remove the new one") {
		t.Errorf("removal outlasting the rotation: %s, %v; want it to say %q, and that it couldn't remove it", out, err, want)
	}
	if _, now := h.entraConnection(contoso); now.ClientSecret != switched.ClientSecret {
		t.Fatal("Lookout switched without a token")
	}

	// A Key Vault connection's check asks Key Vault's own client, which calls
	// a request it cut off unreachable, rather than giving the context's
	// error. Stopped as its request waits, it's no failure either.
	k := o.addKeyVaultApp(contoso, "Vault writer", 90)
	stopping := newEndingContext(t.Context(), time.Now().Add(30*time.Minute))
	// Entra never answers: the handler waits for the client to give up, which
	// it does as the rotation stops, since the request has the rotation's
	// context. The server may not see that, as the handler leaves the body
	// unread, so over makes sure it returns once the test ends.
	over := make(chan struct{})
	authority := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		stopping.stop()
		select {
		case <-r.Context().Done():
		case <-over:
		}
	}))
	defer authority.Close()
	defer close(over)
	vaults, err := selfrotation.NewRotator(h.pool, selfrotation.RotatorOptions{
		Keys: h.keys, Graph: h.graph, KeyVault: azure.NewKeyVaultClient(azure.KeyVaultOptions{AuthorityURL: authority.URL}),
		Recorder: h.recorder, PublicBaseURL: h.base, Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	vaults.VerifyFor, vaults.VerifyEvery, vaults.RemoveWait = time.Hour, h.selfRotator.VerifyEvery, h.selfRotator.RemoveWait
	if got, err := vaults.Check(t.Context(), k.rotation, false); got != selfrotation.OutcomeChecked || err != nil {
		t.Fatalf("the Key Vault connection's first look: %s, %v", got, err)
	}
	failures := h.selfRotationFailures(k.rotation)
	secrets := len(h.appSecrets(contoso, k.app.ObjectID))
	out, err = vaults.Check(stopping, k.rotation, true)
	if out != selfrotation.OutcomeInterrupted || !errors.Is(err, selfrotation.ErrInterrupted) || h.selfRotationFailures(k.rotation) != failures {
		t.Errorf("a Key Vault connection's, stopped as it asks: %s, %v, %d failures counted; want it interrupted, with none", out, err, h.selfRotationFailures(k.rotation)-failures)
	}
	if n := len(h.appSecrets(contoso, k.app.ObjectID)); n != secrets {
		t.Errorf("a Key Vault connection's, stopped as it asks: %d client secrets on its app registration, want %d: the new one stayed", n, secrets)
	}
}

// endingContext is a context with a deadline, which a test ends when it
// chooses, as that deadline passing does (expire), or as the worker stopping
// does (stop).
type endingContext struct {
	context.Context
	deadline time.Time
	mu       sync.Mutex
	done     chan struct{}
	err      error
}

func newEndingContext(parent context.Context, deadline time.Time) *endingContext {
	return &endingContext{Context: parent, deadline: deadline, done: make(chan struct{})}
}

func (c *endingContext) Deadline() (time.Time, bool) { return c.deadline, true }
func (c *endingContext) Done() <-chan struct{}       { return c.done }

func (c *endingContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *endingContext) end(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		c.err = err
		close(c.done)
	}
}

func (c *endingContext) expire() { c.end(context.DeadlineExceeded) }
func (c *endingContext) stop()   { c.end(context.Canceled) }
