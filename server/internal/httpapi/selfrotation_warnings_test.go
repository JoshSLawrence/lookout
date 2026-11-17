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
	r, err := selfrotation.NewRotator(h.pool, selfrotation.RotatorOptions{Keys: h.keys, Graph: g, Recorder: notify.NewRecorder(jobs), PublicBaseURL: h.base})
	if err != nil {
		h.t.Fatal(err)
	}
	r.VerifyFor, r.VerifyEvery, r.VerifySpacing, r.RemoveWait = 300*time.Millisecond, 20*time.Millisecond, 5*time.Millisecond, 10*time.Millisecond
	return r
}

// mailApp adds the Mail connection's app registration to Contoso, with a
// client secret expiring in days, and makes it the Mail connection.
// mirror says whether Lookout syncs it before the Mail connection is saved.
func (o *selfRotationOrg) mailApp(days int, mirror bool) (azure.Application, azure.NewClientSecret) {
	h := o.h
	h.t.Helper()
	app := h.graph.AddApplication(o.contoso, azure.FakeApp{DisplayName: "Lookout mail"})
	created, err := h.graph.Tenant(azure.FakeConnection(o.contoso)).AddPassword(h.t.Context(), app.ObjectID, "mail", time.Now().AddDate(0, 0, days))
	if err != nil {
		h.t.Fatal(err)
	}
	if mirror {
		h.sync(o.contoso)
	}
	value := created.Value.Reveal()
	wantStatus(h.t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", api.SetMailConnectionRequest{
		TenantId: o.contoso, ClientId: app.AppID, SenderMailbox: "lookout@contoso.example", ClientSecret: &value,
	}), http.StatusOK)
	if mirror {
		h.sync(o.contoso)
	}
	return app, created
}

func (h *harness) mailSelfRotation(b *browser) api.SelfRotation {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/contoso/mail-connection")
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.MailConnection](h.t, res).SelfRotation
}

// TestMailSelfRotationReadsUnmirroredAppRegistration covers a Mail
// connection whose app registration Lookout doesn't mirror: it reads its
// client secrets live through the Entra connection of the same Entra
// tenant, and warns before the stored one expires.
func TestMailSelfRotationReadsUnmirroredAppRegistration(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	_, created := o.mailApp(20, false)
	id := h.mailSelfRotationID(o.orgID)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)

	sr := h.mailSelfRotation(o.avery)
	if sr.Status != api.SelfRotationStatusBlocked || sr.ExpiryStatus != api.SelfRotationExpiryStatusKnown ||
		sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != created.KeyID {
		t.Fatalf("self-rotation of an unmirrored mail app registration = %+v", sr)
	}
	if got := h.mailTo("Expiry warning: the Mail connection"); len(got) != 1 {
		t.Fatalf("%d Expiry warnings, want 1", len(got))
	}
}

// TestMailSelfRotationWithoutReaderRemindsWeekly covers a Mail connection
// in an Entra tenant no Entra connection can read: Lookout can't see the
// credential, so it reminds Organization admins every week.
func TestMailSelfRotationWithoutReaderRemindsWeekly(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	id := h.mailSelfRotationID(o.orgID)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	sr := h.mailSelfRotation(o.avery)
	if sr.ExpiryStatus != api.SelfRotationExpiryStatusUnseen || sr.Problem == nil || !strings.Contains(*sr.Problem, "can't see this credential") {
		t.Fatalf("self-rotation of a Mail connection nobody can read = %+v", sr)
	}
	if got := h.mailTo("Expiry unknown: the Mail connection"); len(got) != 1 {
		t.Fatalf("%d reminders, want 1", len(got))
	}
	h.exec(`UPDATE connection_self_rotations SET expiry_unknown_notified_at = now() - interval '8 days' WHERE id = $1`, id)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	if got := h.mailTo("Expiry unknown: the Mail connection"); len(got) != 2 {
		t.Fatalf("%d reminders a week later, want 2", len(got))
	}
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

// TestMailSelfRotationKeepsExpiryThroughTemporaryGraphFailures covers a
// Mail connection whose app registration Lookout reads live: a timeout,
// throttling or a server error keeps the expiry status Lookout had and
// emails nobody. A definite answer, such as a 403, makes it unseen, and so
// do a day of such failures in a row.
func TestMailSelfRotationKeepsExpiryThroughTemporaryGraphFailures(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	_, created := o.mailApp(20, false)
	id := h.mailSelfRotationID(o.orgID)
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
			if strings.Contains(s.Message.Subject, "Expiry unknown: the Mail connection") {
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
	if sr := h.mailSelfRotation(o.avery); sr.Problem == nil || !strings.Contains(*sr.Problem, "kept failing for more than 24 hours") {
		t.Errorf("self-rotation after a day of temporary Graph failures = %+v", sr)
	}

	// A 403 is definite: Lookout can't see the credential, and the run of
	// failures is over.
	fail = &azure.ConnectionError{Problem: azure.ProblemConsentMissing, Err: &azure.GraphError{Status: http.StatusForbidden, Code: "Authorization_RequestDenied"}}
	check(selfrotation.ExpiryUnseen)
	if n := h.count(`SELECT count(*) FROM connection_self_rotations WHERE id = $1 AND expiry_unsure_since IS NULL`, id); n != 1 {
		t.Error("a definite answer didn't end the run of temporary failures")
	}
	if sr := h.mailSelfRotation(o.avery); sr.Problem == nil || !strings.Contains(*sr.Problem, "no Entra connection of this Organization can read") {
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
	if sr := h.mailSelfRotation(o.avery); sr.ClientSecretKeyId == nil || *sr.ClientSecretKeyId != created.KeyID {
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
	o := newSelfRotationOrg(t)
	h := o.h
	app := h.graph.AddApplication(o.contoso, azure.FakeApp{DisplayName: "Lookout mail"})
	tg := h.graph.Tenant(azure.FakeConnection(o.contoso))
	stored, err := tg.AddPassword(t.Context(), app.ObjectID, "mail", time.Now().AddDate(0, 0, 90))
	if err != nil {
		t.Fatal(err)
	}
	twin, err := tg.AddPassword(t.Context(), app.ObjectID, "mail twin", time.Now().AddDate(0, 0, 10))
	if err != nil {
		t.Fatal(err)
	}
	value := stored.Value.Reveal()
	h.graph.SetClientSecretHint(o.contoso, app.ObjectID, twin.KeyID, value[:3])
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", api.SetMailConnectionRequest{
		TenantId: o.contoso, ClientId: app.AppID, SenderMailbox: "lookout@contoso.example", ClientSecret: &value,
	}), http.StatusOK)
	h.sync(o.contoso)
	id := h.mailSelfRotationID(o.orgID)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)

	sr := h.mailSelfRotation(o.avery)
	if sr.ExpiryStatus != api.SelfRotationExpiryStatusAmbiguous || sr.ExpiresAt == nil || !sr.ExpiresAt.Equal(*twin.End) {
		t.Fatalf("ambiguous self-rotation = %+v, want expiring with the soonest, %s", sr, twin.End)
	}
	h.deliverAll()
	warnings := 0
	for _, s := range h.mail.Sent() {
		if strings.Contains(s.Message.Subject, "Expiry warning: the Mail connection") {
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
// admins hear Rotation failed, once.
func TestSelfRotationBlockedWithPendingFails(t *testing.T) {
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
	if got := h.mailTo("Rotation failed: the Entra connection of Contoso"); len(got) != 1 {
		t.Fatalf("%d Rotation failed emails, want 1", len(got))
	}
	sr := h.entraTenant(o.avery, "contoso", contoso).SelfRotation
	if sr.LastError == nil || !strings.Contains(*sr.LastError, pending.String()) || sr.FailingSince == nil {
		t.Fatalf("self-rotation stuck with a pending client secret = %+v", sr)
	}
}

// TestSelfRotationNeedsTokensInARow covers propagation: Lookout switches
// only once Entra has issued tokens for the new client secret three times
// in a row.
func TestSelfRotationNeedsTokensInARow(t *testing.T) {
	o := newSelfRotationOrg(t)
	h := o.h
	contoso := o.contoso
	id := h.entraSelfRotationID(contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)
	_, oldCreds := h.entraConnection(contoso)
	refused := errors.New("fake: not everywhere in Entra yet")

	// Refused once among the first, then three in a row: it switches.
	calls := 0
	r := h.selfRotatorWith(&tokenHookGraph{Graph: h.graph, onToken: func(c azure.Credentials) error {
		if c.ClientSecret == oldCreds.ClientSecret {
			return nil
		}
		calls++
		if calls == 2 {
			return &azure.ConnectionError{Problem: azure.ProblemInvalidSecret, Err: refused}
		}
		return nil
	}})
	if out, err := r.Check(t.Context(), id, true); out != selfrotation.OutcomeRotated || err != nil {
		t.Fatalf("rotation: %s, %v", out, err)
	}
	if calls != 5 {
		t.Fatalf("%d token requests, want 5: one, a refusal, then three in a row", calls)
	}

	// Never three in a row: it keeps the old client secret.
	_, current := h.entraConnection(contoso)
	calls = 0
	r = h.selfRotatorWith(&tokenHookGraph{Graph: h.graph, onToken: func(c azure.Credentials) error {
		if c.ClientSecret == current.ClientSecret {
			return nil
		}
		if calls++; calls%3 == 0 {
			return &azure.ConnectionError{Problem: azure.ProblemInvalidSecret, Err: refused}
		}
		return nil
	}})
	if out, _ := r.Check(t.Context(), id, true); out != selfrotation.OutcomeFailed {
		t.Fatalf("rotation with flaky tokens: %s, want failed", out)
	}
	if _, now := h.entraConnection(contoso); now.ClientSecret != current.ClientSecret {
		t.Fatal("Lookout switched without three tokens in a row")
	}
}
