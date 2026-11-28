package httpapi_test

import (
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertest"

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

// bearerCanaries are a new graphtest.BearerToken, and the parts of it an echo
// may hold on their own, for a leak sweep.
func bearerCanaries(t *testing.T) (token string, values map[string]string) {
	t.Helper()
	token = graphtest.BearerToken(t)
	values = map[string]string{"the bearer token": token}
	for name, part := range graphtest.BearerParts(token) {
		values["the bearer token's "+name] = part
	}
	return token, values
}

// A binding's rotations whose vault, or a proxy before it, answers every request
// with echoes of the bearer token it carried, in every way, reads and writes
// alike: the token is nowhere Lookout keeps anything. Not in the binding's last
// error, the job's errors, the audit log, an email, an API response, or any log.
func TestVaultBearerEchoesNeverReachTheDatabaseOrLogs(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	sw := newLeakSweep(h)
	sw.log("the standard log", stdLog.tapAsLookout(t))
	token, values := bearerCanaries(t)
	vault := newBearerEchoServer(t, token)
	base := &http.Transport{}
	t.Cleanup(base.CloseIdleConnections)
	plain := &lockedBuffer{}
	sw.log("a log that redacts nothing", plain)
	rotator, err := bindings.NewRotator(h.pool, bindings.RotatorOptions{
		Keys: h.keys, Graph: &selfRotationGraph{Graph: h.graph}, Recorder: h.recorder, PublicBaseURL: h.base,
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
	answers := graphtest.BearerEchoAnswers(t)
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
	// Some 200s are successful answers, whatever the body.
	if vault.sent < len(answers) || failed < len(answers)/2 {
		t.Fatalf("%d echoes and %d failures for %d answers", vault.sent, failed, len(answers))
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.rotation_failed'`); n == 0 {
		t.Error("no failed rotation was audited: the sweep has none to search")
	}
	sw.check(values)
}

// switchGraph is the Microsoft Graph a test is using: a fake, then a real
// client.
type switchGraph struct {
	mu sync.Mutex
	g  azure.Graph
}

func (s *switchGraph) Tenant(c azure.Credentials) azure.TenantGraph {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.g.Tenant(c)
}

func (s *switchGraph) use(g azure.Graph) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.g = g
}

// An Entra tenant's syncs, when Microsoft Graph, or a proxy before it, answers
// every request with echoes of the bearer token it carried, in every way: the
// token is nowhere Lookout keeps anything. Not in the Entra tenant's sync
// status, the audit log, an email, an API response, or any log.
func TestGraphBearerEchoesNeverReachTheDatabaseOrLogs(t *testing.T) {
	parallel(t)
	graph := &switchGraph{g: azure.NewFakeGraph()}
	h := newHarness(t, harnessOptions{liveGraph: graph})
	sw := newLeakSweep(h)
	sw.log("the standard log", stdLog.tapAsLookout(t))
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	tenant := h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	token, values := bearerCanaries(t)
	echo := newBearerEchoServer(t, token)
	plain := &lockedBuffer{}
	sw.log("a log that redacts nothing", plain)
	graph.use(azure.NewGraphClient(azure.GraphOptions{
		AuthorityURL: echo.URL, GraphURL: echo.URL + "/v1.0", HTTPClient: echo.Client(), MaxRetryWait: time.Millisecond,
		Log: slog.New(slog.NewTextHandler(plain, &slog.HandlerOptions{Level: slog.LevelDebug - 100})),
	}))
	answers := graphtest.BearerEchoAnswers(t)
	failed := 0
	for _, e := range answers {
		echo.answer(e)
		_, err := h.syncer.Sync(rivertest.WorkContext(t.Context(), h.jobs), tenant.TenantId)
		sw.err(e.Name, err)
		if h.count(`SELECT count(*) FROM entra_tenants WHERE tenant_id = $1 AND last_sync_error IS NOT NULL`, tenant.TenantId) > 0 {
			failed++
		}
		sw.keep(h.get(avery.Client, "/api/v1/orgs/contoso/entra-tenants/"+tenant.TenantId.String()))
	}
	sw.keep(h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/entra-tenants/"+tenant.TenantId.String()+"/test", nil))
	h.deliverAll()
	for _, path := range []string{"/api/v1/orgs/contoso/audit", "/api/v1/orgs/contoso/notification-deliveries", "/api/v1/orgs/contoso/entra-tenants"} {
		sw.keep(h.get(avery.Client, path))
	}
	if echo.sent < len(answers) || failed < len(answers)/2 {
		t.Fatalf("%d echoes and %d failed syncs for %d answers", echo.sent, failed, len(answers))
	}
	sw.check(values)
}

// A Mail connection whose sendMail, or a proxy before it, answers with echoes of
// the bearer token it carried, in every way: the token isn't in the Deliveries
// tab, its row, a response, or any log.
func TestMailBearerEchoesNeverReachTheDatabaseOrLogs(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	sw := newLeakSweep(h)
	sw.log("the standard log", stdLog.tapAsLookout(t))
	token, values := bearerCanaries(t)
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", api.SetMailConnectionRequest{
		TenantId: o.contoso, ClientId: o.contoso, SenderMailbox: "lookout@contoso.example", ClientSecret: new("mail-client-secret-value"),
	}), http.StatusOK)
	echo := newBearerEchoServer(t, token)
	conns := mailconn.New(h.pool, h.keys)
	plain := &lockedBuffer{}
	sw.log("a log that redacts nothing", plain)
	mailer := &mail.Graph{LoginBaseURL: echo.URL, GraphBaseURL: echo.URL, Log: slog.New(slog.NewTextHandler(plain, &slog.HandlerOptions{Level: slog.LevelDebug - 100}))}
	svc := notify.NewService(h.pool, notify.NewDeliverer(h.pool, conns, mailer, logging.New(h.logs, slog.LevelDebug)), conns)
	m := tenancy.Membership{OrgID: o.orgID, AccountID: o.avery.accountID, Role: tenancy.RoleAdmin}
	answers := graphtest.BearerEchoAnswers(t)
	failed := 0
	for _, e := range answers {
		echo.answer(e)
		// They're limited by the hour.
		h.exec(`UPDATE notification_events SET created_at = created_at - interval '1 day'`)
		row, err := svc.SendTestEmail(t.Context(), m, "Avery", "avery@contoso.example")
		sw.err(e.Name, err)
		if row.LastError != nil && *row.LastError != "" {
			failed++
			if len(*row.LastError) > 1500 {
				t.Errorf("%s: the delivery's error is %d bytes", e.Name, len(*row.LastError))
			}
		}
	}
	sw.keep(h.get(o.avery.Client, "/api/v1/orgs/contoso/notification-deliveries"))
	// Some 200s are sent emails, whatever the body.
	if echo.sent < len(answers) || failed < len(answers)/2 {
		t.Fatalf("%d echoes and %d failed deliveries for %d answers", echo.sent, failed, len(answers))
	}
	sw.check(values)
}
