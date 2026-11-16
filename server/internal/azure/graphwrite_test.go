package azure

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var testApp = uuid.MustParse("66666666-ffff-4fff-8fff-666666666666")

// TestAddPassword covers creating a client secret: what Graph is asked,
// and that the value comes back only in the result.
func TestAddPassword(t *testing.T) {
	f := newFakeMicrosoft(t)
	keyID := uuid.New()
	end := time.Date(2027, 5, 1, 12, 0, 0, 0, time.UTC)
	var sent string
	f.route("/applications/"+testApp.String()+"/addPassword", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method %s", r.Method)
		}
		b, _ := io.ReadAll(r.Body)
		sent = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"keyId":%q,"displayName":"Lookout: x 2026-11-16","hint":"abc","startDateTime":"2026-11-16T00:00:00Z","endDateTime":"2027-05-01T12:00:00Z","secretText":"abcGeneratedValue"}`, keyID)
	})
	tg, _ := f.client(t, GraphOptions{})
	got, err := tg.AddPassword(t.Context(), testApp, "Lookout: x 2026-11-16", end)
	if err != nil {
		t.Fatal(err)
	}
	var req struct {
		PasswordCredential struct {
			DisplayName string    `json:"displayName"`
			EndDateTime time.Time `json:"endDateTime"`
		} `json:"passwordCredential"`
	}
	if err := json.Unmarshal([]byte(sent), &req); err != nil {
		t.Fatal(err)
	}
	if req.PasswordCredential.DisplayName != "Lookout: x 2026-11-16" || !req.PasswordCredential.EndDateTime.Equal(end) || strings.Contains(sent, "secretText") {
		t.Errorf("request = %s", sent)
	}
	if got.KeyID != keyID || got.Value.Reveal() != "abcGeneratedValue" || *got.Hint != "abc" || !got.End.Equal(end) {
		t.Errorf("result = %+v", got)
	}
	if s := fmt.Sprintf("%v %+v %#v", got, got, got); strings.Contains(s, "abcGeneratedValue") {
		t.Errorf("printing the result shows the value: %s", s)
	}
}

// TestAddPasswordIsntRetriedAfterGraphMayHaveActed: a 503 may have created
// the client secret, so it isn't retried; a 429 didn't, so it is.
func TestAddPasswordIsntRetriedAfterGraphMayHaveActed(t *testing.T) {
	f := newFakeMicrosoft(t)
	calls := 0
	f.route("/applications/"+testApp.String()+"/addPassword", func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"TooManyRequests","message":"slow down"}}`))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"code":"serviceUnavailable","message":"try later"}}`))
	})
	tg, slept := f.client(t, GraphOptions{})
	_, err := tg.AddPassword(t.Context(), testApp, "x", time.Now())
	if ProblemOf(err) != ProblemUnreachable || calls != 2 || len(*slept) != 1 {
		t.Errorf("AddPassword = %v after %d calls and %d waits; want one retry after the 429, none after the 503", err, calls, len(*slept))
	}

	f.json("/applications/"+uuid.Nil.String()+"/addPassword", http.StatusNotFound, `{"error":{"code":"Request_ResourceNotFound","message":"gone"}}`)
	if _, err := tg.AddPassword(t.Context(), uuid.Nil, "x", time.Now()); !errors.Is(err, ErrNotFound) {
		t.Errorf("AddPassword on a deleted app registration = %v", err)
	}
}

// TestRemovePassword covers deleting a client secret: an app registration
// that's gone is fine, but a key ID Graph doesn't know isn't, since Graph
// may not have seen a new one yet.
func TestRemovePassword(t *testing.T) {
	f := newFakeMicrosoft(t)
	keyID := uuid.New()
	var sent string
	f.route("/applications/"+testApp.String()+"/removePassword", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent = string(b)
		w.WriteHeader(http.StatusNoContent)
	})
	tg, _ := f.client(t, GraphOptions{})
	if err := tg.RemovePassword(t.Context(), testApp, keyID); err != nil {
		t.Fatal(err)
	}
	if sent != `{"keyId":"`+keyID.String()+`"}` {
		t.Errorf("request = %s", sent)
	}
	f.json("/applications/"+testApp.String()+"/removePassword", http.StatusBadRequest,
		`{"error":{"code":"Request_BadRequest","message":"No password credential found with keyId."}}`)
	if err := tg.RemovePassword(t.Context(), testApp, keyID); err == nil {
		t.Error("removing a key ID Graph doesn't know succeeded")
	}
	f.json("/applications/"+testApp.String()+"/removePassword", http.StatusNotFound,
		`{"error":{"code":"Request_ResourceNotFound","message":"gone"}}`)
	if err := tg.RemovePassword(t.Context(), testApp, keyID); err != nil {
		t.Errorf("removing from an app registration that's gone = %v", err)
	}
	// A directory concurrency violation changed nothing, so it's retried.
	conflicts := 0
	f.route("/applications/"+testApp.String()+"/removePassword", func(w http.ResponseWriter, _ *http.Request) {
		if conflicts++; conflicts == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":{"code":"Directory_ConcurrencyViolation","message":"Please wait briefly and retry."}}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := tg.RemovePassword(t.Context(), testApp, keyID); err != nil || conflicts != 2 {
		t.Errorf("RemovePassword after a concurrency violation = %v, after %d calls", err, conflicts)
	}
	f.json("/applications/"+testApp.String()+"/removePassword", http.StatusForbidden,
		`{"error":{"code":"Authorization_RequestDenied","message":"Insufficient privileges"}}`)
	if err := tg.RemovePassword(t.Context(), testApp, keyID); ProblemOf(err) != ProblemConsentMissing {
		t.Errorf("RemovePassword without permission = %v", err)
	}
}

// TestFakeGraphPasswords covers the fake's addPassword and removePassword,
// which follow the write mode as Graph does.
func TestFakeGraphPasswords(t *testing.T) {
	g := NewFakeGraph()
	contoso, fabrikam := FakeTenants[0], FakeTenants[1]
	ctx := t.Context()
	var payroll, website, orders Application
	for _, a := range g.Applications(contoso.TenantID) {
		if a.DisplayName == "Contoso Payroll API" {
			payroll = a
		}
	}
	for _, a := range g.Applications(fabrikam.TenantID) {
		switch a.DisplayName {
		case "Fabrikam Website":
			website = a
		case "Fabrikam Orders":
			orders = a
		}
	}
	tg := g.Tenant(FakeConnection(contoso.TenantID))
	s, err := tg.AddPassword(ctx, payroll.ObjectID, "Lookout: x", time.Now().Add(24*time.Hour))
	if err != nil || s.Value.Reveal() == "" || s.KeyID == uuid.Nil {
		t.Fatalf("AddPassword = %+v, %v", s, err)
	}
	app, _ := tg.Application(ctx, payroll.ObjectID)
	if len(app.ClientSecrets) != len(payroll.ClientSecrets)+1 {
		t.Error("the new client secret isn't on the app registration")
	}
	if err := tg.RemovePassword(ctx, payroll.ObjectID, s.KeyID); err != nil {
		t.Fatal(err)
	}
	if app, _ := tg.Application(ctx, payroll.ObjectID); len(app.ClientSecrets) != len(payroll.ClientSecrets) {
		t.Error("RemovePassword left it")
	}
	// Like Graph, a key ID it doesn't know fails, and counts as no call.
	if err := tg.RemovePassword(ctx, payroll.ObjectID, s.KeyID); !isStatus(err, 400) {
		t.Errorf("removing it again = %v, want a 400", err)
	}
	if g.PasswordsAdded(contoso.TenantID) != 1 || g.PasswordsRemoved(contoso.TenantID) != 1 {
		t.Error("calls not counted")
	}

	// Owned-only: only app registrations the connection owns.
	ftg := g.Tenant(FakeConnection(fabrikam.TenantID))
	if _, err := ftg.AddPassword(ctx, orders.ObjectID, "x", time.Now().Add(time.Hour)); err != nil {
		t.Errorf("Owned-only, owned: %v", err)
	}
	if _, err := ftg.AddPassword(ctx, website.ObjectID, "x", time.Now().Add(time.Hour)); ProblemOf(err) != ProblemConsentMissing {
		t.Errorf("Owned-only, not owned: %v", err)
	}
	g.FailNextAddPasswords(contoso.TenantID, 1)
	if _, err := tg.AddPassword(ctx, payroll.ObjectID, "x", time.Now().Add(time.Hour)); err == nil {
		t.Error("FailNextAddPasswords didn't")
	}
}
