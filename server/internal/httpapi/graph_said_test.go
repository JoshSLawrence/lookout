package httpapi_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/selfrotation"
)

// A failed rotation says what Microsoft Graph said (#298, slice 1): its last
// error ends with Graph's status, code and message, wherever it's shown, and
// its audit entry has them, and Graph's request IDs, as fields.

// graphRefusal is a refusal shaped like the one the Azure AD B2C capture is
// after, with markup in its message that must be shown as text.
var graphRefusal = &azure.GraphError{
	Status: http.StatusBadRequest, Code: "Request_BadRequest",
	Message:   "The number of password credentials on the application exceeds the limit of <b>2</b>.",
	RequestID: "0f2b6c7e-1d3a-4c5b-9e8f-7a6b5c4d3e2f", ClientRequestID: "1a2b3c4d-5e6f-4a1b-8c9d-0e1f2a3b4c5d",
	Date: new(time.Date(2026, 11, 29, 10, 14, 3, 0, time.UTC)),
}

const graphRefusalSaid = "Graph said: 400 Request_BadRequest: The number of password credentials on the application exceeds the limit of <b>2</b>."

// lastDetails are the details of the last audit entry of action since an ID.
func (h *harness) lastDetails(action audit.Action, since int64) map[string]any {
	h.t.Helper()
	entries := h.auditEntriesOf(since, action)
	if len(entries) == 0 {
		h.t.Fatalf("no %s entry", action)
	}
	var d map[string]any
	if err := json.Unmarshal(entries[len(entries)-1].details, &d); err != nil {
		h.t.Fatal(err)
	}
	return d
}

// wantGraphDetails checks d holds what graphRefusal said, and the error.
func wantGraphDetails(t *testing.T, d map[string]any, lastError string) {
	t.Helper()
	want := map[string]any{
		"graphStatus": float64(400), "graphCode": "Request_BadRequest", "graphMessage": graphRefusal.Message,
		"graphRequestId": graphRefusal.RequestID, "graphClientRequestId": graphRefusal.ClientRequestID, "graphDate": "2026-11-29T10:14:03Z",
		"error": lastError,
	}
	for k, v := range want {
		if d[k] != v {
			t.Errorf("details[%q] = %#v, want %#v", k, d[k], v)
		}
	}
}

// An addPassword that Graph refuses: the binding's last error, in the API,
// ends with what Graph said, as do the audit entry and the Rotation failed
// email, whose HTML shows Graph's markup as text.
func TestFailedRotationSaysWhatGraphSaid(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	since := h.lastAuditID()
	h.graph.RefuseNextAddPasswords(o.contoso, bindings.MaxFailures, graphRefusal)

	want := "Microsoft Graph didn't create the client secret. Lookout tries again. " + graphRefusalSaid
	for attempt := 1; attempt <= bindings.MaxFailures; attempt++ {
		o.forceRotation(o.hr.Id, b.Id)
		err := h.rotateAll()[b.Id]
		var failure *bindings.RotationError
		if !errors.As(err, &failure) || failure.Message != want {
			t.Fatalf("attempt %d: %v, want a RotationError saying %q", attempt, err, want)
		}
	}
	got := o.binding(o.hr.Id, b.Id)
	if got.State != api.Failing || got.LastError == nil || *got.LastError != want {
		t.Fatalf("binding %s, last error %v, want failing, saying %q", got.State, got.LastError, want)
	}
	wantGraphDetails(t, h.lastDetails(audit.RotationFailed, since), want)
	if h.graph.PasswordsAdded(o.contoso) != 0 {
		t.Errorf("Graph created %d client secrets", h.graph.PasswordsAdded(o.contoso))
	}

	if text := h.lastText("Rotation failed: Contoso HR Portal"); !strings.Contains(strings.Join(strings.Fields(text), " "), want) {
		t.Errorf("Rotation failed's text doesn't say %q:\n%s", want, text)
	}
	html := ""
	for _, s := range h.mail.Sent() {
		if strings.Contains(s.Message.Subject, "Rotation failed: Contoso HR Portal") {
			html = s.Message.HTML
		}
	}
	if strings.Contains(html, "<b>2</b>") || !strings.Contains(html, "limit of &lt;b&gt;2&lt;/b&gt;.") {
		t.Errorf("Rotation failed's HTML doesn't show Graph's message as text:\n%s", html)
	}
}

// What Graph said follows whatever Lookout says of a refusal: one with no
// code or message, as of a proxy's page, and one for want of permission.
func TestFailedRotationSaysWhatGraphSaidOfAnyRefusal(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	for _, tc := range []struct {
		err  error
		ends string
	}{
		{&azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: &azure.GraphError{Status: http.StatusBadGateway}},
			" Graph said: 502, with no error code or message."},
		{&azure.GraphError{Status: http.StatusBadRequest, Withheld: true},
			"Microsoft Graph didn't create the client secret. Lookout tries again. Graph said: 400, with no error code, and a message that Lookout withheld as it may hold a token or a client secret."},
		{&azure.ConnectionError{Problem: azure.ProblemConsentMissing, Err: &azure.GraphError{Status: http.StatusForbidden, Code: "Authorization_RequestDenied", Message: "Insufficient privileges to complete the operation."}},
			"may not write to it. Check the connection's write mode, and in Owned-only mode that it's one of the app registration's Entra owners. " +
				"Graph said: 403 Authorization_RequestDenied: Insufficient privileges to complete the operation."},
	} {
		since := h.lastAuditID()
		h.graph.RefuseNextAddPasswords(o.contoso, 1, tc.err)
		o.forceRotation(o.hr.Id, b.Id)
		_ = h.rotateAll()
		got := o.binding(o.hr.Id, b.Id)
		if got.LastError == nil || !strings.HasSuffix(*got.LastError, tc.ends) {
			t.Errorf("%v: last error %v, want it to end %q", tc.err, got.LastError, tc.ends)
			continue
		}
		d := h.lastDetails(audit.RotationFailed, since)
		ge := azure.GraphErrorOf(tc.err)
		if d["graphStatus"] != float64(ge.Status) || d["graphRequestId"] != nil {
			t.Errorf("%v: details %v", tc.err, d)
		}
		if withheld, _ := d["graphMessageWithheld"].(bool); withheld != ge.Withheld {
			t.Errorf("%v: graphMessageWithheld %v, want %v", tc.err, d["graphMessageWithheld"], ge.Withheld)
		}
	}
}

// A Key Vault write that fails says nothing of Graph, which didn't refuse
// anything; if Graph then won't remove the client secret the rotation
// created, the last error ends with what Graph said of that.
func TestFailedRemovalSaysWhatGraphSaid(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultForbidden)

	since := h.lastAuditID()
	o.forceRotation(o.hr.Id, b.Id)
	_ = h.rotateAll()
	got := o.binding(o.hr.Id, b.Id)
	if got.LastError == nil || strings.Contains(*got.LastError, "Graph said") || !strings.Contains(*got.LastError, "removed the client secret it had just created") {
		t.Fatalf("last error %v, want it to say nothing of Graph", got.LastError)
	}
	if d := h.lastDetails(audit.RotationFailed, since); d["graphStatus"] != nil {
		t.Errorf("details %v, want nothing of Graph", d)
	}

	since = h.lastAuditID()
	h.graph.RefuseNextRemovePasswords(o.contoso, 4, graphRefusal)
	o.forceRotation(o.hr.Id, b.Id)
	_ = h.rotateAll()
	got = o.binding(o.hr.Id, b.Id)
	if got.LastError == nil || !strings.Contains(*got.LastError, "couldn't remove the client secret it had just created") ||
		!strings.HasSuffix(*got.LastError, "tracks it as superseded. "+graphRefusalSaid) {
		t.Fatalf("last error %v, want it to end with what Graph said of the removal", got.LastError)
	}
	wantGraphDetails(t, h.lastDetails(audit.RotationFailed, since), *got.LastError)
}

// The overwrite-tag check that refuses before Graph is asked says nothing of
// Graph; the one after, whose removal Graph refuses, ends with what it said.
func TestRefusedRotationSaysWhatGraphSaidOfTheRemoval(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)

	since := h.lastAuditID()
	h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, o.exportTags())
	o.forceRotation(o.hr.Id, b.Id)
	o.wantRefused(h.rotateAll()[b.Id], b, 1)
	if got := o.binding(o.hr.Id, b.Id); got.LastError == nil || strings.Contains(*got.LastError, "Graph said") {
		t.Fatalf("last error %v, want it to say nothing of Graph", got.LastError)
	}
	if d := h.lastDetails(audit.RotationRefused, since); d["graphStatus"] != nil {
		t.Errorf("details %v, want nothing of Graph", d)
	}

	h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, nil)
	h.hooks.afterAddPassword = func(string) {
		h.hooks.afterAddPassword = nil
		h.keyVault.SeedSecret(vault, b.KeyVaultSecretName, o.exportTags())
		h.graph.RefuseNextRemovePasswords(o.contoso, 4, graphRefusal)
	}
	since = h.lastAuditID()
	o.forceRotation(o.hr.Id, b.Id)
	err := h.rotateAll()[b.Id]
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "refused to write over it") || !strings.HasSuffix(failure.Message, "; then force a rotation. "+graphRefusalSaid) {
		t.Fatalf("rotation = %v, want a refusal ending with what Graph said of the removal", err)
	}
	wantGraphDetails(t, h.lastDetails(audit.RotationRefused, since), failure.Message)
}

// An Entra connection's self-rotation that Graph refuses says what Graph said:
// in its last error, in the API, and its audit entry; and so does one whose
// new client secret Entra won't issue a token for, when Graph then won't
// remove it.
func TestFailedSelfRotationSaysWhatGraphSaid(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	id := h.entraSelfRotationID(o.contoso)
	h.mustSelfRotate(id, false, selfrotation.OutcomeChecked)

	since := h.lastAuditID()
	h.graph.RefuseNextAddPasswords(o.contoso, 1, graphRefusal)
	_, err := h.selfRotate(id, true)
	want := "Microsoft Graph didn't create the client secret. Lookout tries again. " + graphRefusalSaid
	var failure *selfrotation.RotationError
	if !errors.As(err, &failure) || failure.Message != want {
		t.Fatalf("self-rotation: %v, want it to say %q", err, want)
	}
	if sr := h.entraTenant(o.avery, "contoso", o.contoso).SelfRotation; sr.LastError == nil || *sr.LastError != want {
		t.Errorf("last error %v, want %q", sr.LastError, want)
	}
	wantGraphDetails(t, h.lastDetails(audit.ConnectionRotationFailed, since), want)

	since = h.lastAuditID()
	h.graph.RejectNewClientSecrets(o.contoso, true)
	h.graph.RefuseNextRemovePasswords(o.contoso, 4, graphRefusal)
	_, err = h.selfRotate(id, true)
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "It couldn't remove the new one") || !strings.HasSuffix(failure.Message, " "+graphRefusalSaid) {
		t.Fatalf("self-rotation: %v, want it to end with what Graph said of the removal", err)
	}
	wantGraphDetails(t, h.lastDetails(audit.ConnectionRotationFailed, since), failure.Message)
}

// An interrupted rotation's app registration that Graph refuses to read, as
// the next rotation looks for the client secret it wrote: the last error says
// Lookout tries again, and what Graph said follows.
func TestInterruptedRotationReadSaysWhatGraphSaid(t *testing.T) {
	parallel(t)
	o := newWrittenOrg(t)
	h := o.h
	key := o.crashed(crashWritten)
	since := h.lastAuditID()
	h.graph.RefuseApplicationReads(o.contoso, o.hr.ObjectId, graphRefusal)
	err := o.nextFails()
	want := "An earlier rotation was interrupted after it wrote its client secret to Key Vault, and Lookout couldn't read the app registration " +
		"from Microsoft Graph to record that client secret as current. Lookout tries again. " + graphRefusalSaid
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || failure.Message != want {
		t.Fatalf("rotation = %v, want it to say %q", err, want)
	}
	wantGraphDetails(t, h.lastDetails(audit.RotationFailed, since), want)

	h.graph.RefuseApplicationReads(o.contoso, o.hr.ObjectId, nil)
	o.next(bindings.OutcomeRotated)
	if o.binding().CurrentClientSecret.KeyId != key {
		t.Error("the next one didn't record it")
	}
}

// A rotation that can't read the Key Vault secret's tags just before the write,
// and then can't remove the client secret it created, as Graph refuses, ends
// with what Graph said of the removal.
func TestUnreadableTagsSaysWhatGraphSaidOfTheRemoval(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.hooks.afterAddPassword = func(string) {
		h.hooks.afterAddPassword = nil
		h.keyVault.FailVault(vault.Name, azure.KeyVaultFirewall)
		h.graph.RefuseNextRemovePasswords(o.contoso, 4, graphRefusal)
	}
	since := h.lastAuditID()
	o.forceRotation(o.hr.Id, b.Id)
	err := h.rotateAll()[b.Id]
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || !strings.HasPrefix(failure.Message, "Lookout couldn't read the Key Vault secret's tags before writing to it. Lookout couldn't remove the client secret it had just created") ||
		!strings.HasSuffix(failure.Message, " "+graphRefusalSaid) {
		t.Fatalf("rotation = %v, want it to end with what Graph said of the removal", err)
	}
	wantGraphDetails(t, h.lastDetails(audit.RotationFailed, since), failure.Message)
}
