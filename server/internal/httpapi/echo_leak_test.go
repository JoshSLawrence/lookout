package httpapi_test

import (
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure/graphtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// stdLog is everything the standard logger was given while the tests ran: what
// package net/http writes, whatever logger Lookout uses.
var stdLog = func() *lockedBuffer {
	b := &lockedBuffer{}
	log.SetOutput(io.MultiWriter(os.Stderr, b))
	return b
}()

// echoServer is a vault, or Entra's and Graph's endpoints, that answers with
// echoes of what it was sent.
type echoServer struct {
	*httptest.Server
	mu   sync.Mutex
	echo graphtest.EchoAnswer
	// sent is how often it was sent a secret.
	sent int
}

// newEchoServer starts one. secretOf is the secret a request carries, or "" to
// give it the token it asks for.
func newEchoServer(t *testing.T, secretOf func(r *http.Request, body []byte) string) *echoServer {
	t.Helper()
	s := &echoServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		secret := secretOf(r, body)
		if secret == "" {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case strings.HasSuffix(r.URL.Path, "/token"):
				_, _ = io.WriteString(w, `{"access_token":"t","token_type":"Bearer","expires_in":3600}`)
			default:
				_, _ = io.WriteString(w, `{"value":[]}`)
			}
			return
		}
		s.mu.Lock()
		s.sent++
		echo := s.echo
		s.mu.Unlock()
		echo.Answer(w, url.Values{"client_secret": {secret}}.Encode())
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *echoServer) answer(e graphtest.EchoAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.echo = e
}

// toServer is a transport that sends every request to s.
type toServer struct {
	s    *echoServer
	base *http.Transport
}

func (t toServer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = "http", t.s.Listener.Addr().String()
	return t.base.RoundTrip(req)
}

// A binding's rotations whose vault, or a proxy before it, answers the write with
// what it was sent, in every way: the generated client secret is nowhere but in
// that request. Not in the binding's last error, the job's errors, the audit log,
// an email, an API response, or any log, net/http's own included.
func TestVaultEchoesNeverReachTheDatabaseOrLogs(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	sw := newLeakSweep(h)
	sw.log("the standard log", stdLog)
	vault := newEchoServer(t, func(r *http.Request, body []byte) string {
		var in struct{ Value string }
		if r.Method == http.MethodPut {
			_ = json.Unmarshal(body, &in)
		}
		return in.Value
	})
	base := &http.Transport{}
	t.Cleanup(base.CloseIdleConnections)
	graph := &selfRotationGraph{Graph: h.graph}
	plain := &lockedBuffer{}
	sw.log("a log that redacts nothing", plain)
	rotator, err := bindings.NewRotator(h.pool, bindings.RotatorOptions{
		Keys: h.keys, Graph: graph, Recorder: h.recorder, PublicBaseURL: h.base,
		KeyVault: azure.NewKeyVaultClient(azure.KeyVaultOptions{AuthorityURL: vault.URL, HTTPClient: &http.Client{Transport: toServer{vault, base}}, TokenHTTPClient: vault.Client()}),
		Log:      slog.New(slog.NewTextHandler(plain, &slog.HandlerOptions{Level: slog.LevelDebug - 100})),
	})
	if err != nil {
		t.Fatal(err)
	}
	rotator.RemoveWait = time.Millisecond
	w := startRiverWorker(t, h, sw, "the rotation worker", func(ws *river.Workers) {
		river.AddWorker(ws, &bindings.RotateWorker{Rotator: rotator})
	})
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	answers := graphtest.VaultEchoAnswers(t)
	failed := 0
	for _, e := range answers {
		vault.answer(e)
		err := w.run(e.Name, func() river.JobArgs { return bindings.RotateArgs{BindingID: b.Id} }, func() {
			wantStatus(t, sw.keep(h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil)), http.StatusAccepted)
		})
		sw.err(e.Name, err)
		if err != nil {
			failed++
		}
		sw.keep(h.get(o.avery.Client, appPath(o.hr.Id)))
	}
	w.stop()
	h.deliverAll()
	for _, path := range []string{"/api/v1/orgs/contoso/audit", "/api/v1/orgs/contoso/notification-deliveries"} {
		sw.keep(h.get(o.avery.Client, path))
	}
	// Some 200s are successful writes, whatever the body.
	if vault.sent < len(answers) || failed < len(answers)/2 {
		t.Fatalf("%d writes and %d failures for %d answers", vault.sent, failed, len(answers))
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.rotation_failed'`); n == 0 {
		t.Error("no failed rotation was audited: the sweep has none to search")
	}
	sw.check(generated(graph))
}

// A Mail connection whose token endpoint, or a proxy before it, answers with what
// it was sent: the client secret isn't in the Deliveries tab, its row, a response,
// or any log.
func TestMailEchoesNeverReachTheDatabaseOrLogs(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	sw := newLeakSweep(h)
	sw.log("the standard log", stdLog)
	c := canaries{}
	secret := c.add(t, "mail client secret")
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", api.SetMailConnectionRequest{
		TenantId: o.contoso, ClientId: o.contoso, SenderMailbox: "lookout@contoso.example", ClientSecret: &secret,
	}), http.StatusOK)
	entra := newEchoServer(t, func(r *http.Request, body []byte) string {
		form, _ := url.ParseQuery(string(body))
		return form.Get("client_secret")
	})
	conns := mailconn.New(h.pool, h.keys)
	plain := &lockedBuffer{}
	sw.log("a log that redacts nothing", plain)
	mailer := &mail.Graph{LoginBaseURL: entra.URL, GraphBaseURL: entra.URL, Log: slog.New(slog.NewTextHandler(plain, &slog.HandlerOptions{Level: slog.LevelDebug - 100}))}
	svc := notify.NewService(h.pool, notify.NewDeliverer(h.pool, conns, mailer, logging.New(h.logs, slog.LevelDebug)), conns)
	m := tenancy.Membership{OrgID: o.orgID, AccountID: o.avery.accountID, Role: tenancy.RoleAdmin}
	answers := graphtest.EchoAnswers(t)
	for _, e := range answers {
		entra.answer(e)
		// They're limited by the hour.
		h.exec(`UPDATE notification_events SET created_at = created_at - interval '1 day'`)
		row, err := svc.SendTestEmail(t.Context(), m, "Avery", "avery@contoso.example")
		if err != nil || row.LastError == nil || *row.LastError == "" {
			t.Fatalf("%s: %+v, %v; want a failed delivery", e.Name, row, err)
		}
		if len(*row.LastError) > 1500 {
			t.Errorf("%s: the delivery's error is %d bytes", e.Name, len(*row.LastError))
		}
	}
	sw.keep(h.get(o.avery.Client, "/api/v1/orgs/contoso/notification-deliveries"))
	if entra.sent < len(answers) {
		t.Fatalf("%d token requests for %d answers", entra.sent, len(answers))
	}
	sw.check(c)
}
