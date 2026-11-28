package httpapi_test

import (
	"cmp"
	"encoding/json"
	"fmt"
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
	"github.com/JoshSLawrence/lookout-v3/server/internal/tokenerr"
)

// stdLog is the standard logger, which package net/http writes to, whatever
// logger Lookout uses.
var stdLog = func() *teeLog {
	l := &teeLog{taps: map[*lockedBuffer]io.Writer{}}
	log.SetOutput(io.MultiWriter(os.Stderr, l))
	return l
}()

// teeLog copies what it's written to each of its taps, through the writer each
// is written to by.
type teeLog struct {
	mu   sync.Mutex
	taps map[*lockedBuffer]io.Writer
}

func (l *teeLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, w := range l.taps {
		_, _ = w.Write(p)
	}
	return len(p), nil
}

// tap is everything the log is given while the test runs, from now on. The
// standard logger is the whole process's, so it holds what tests running
// alongside log too, but not what tests that ran before it did.
func (l *teeLog) tap(t *testing.T) *lockedBuffer {
	return l.tapThrough(t, func(w io.Writer) io.Writer { return w })
}

// tapAsLookout is a tap of what Lookout keeps of the standard log: what
// logging.StdLog writes, as cmd/lookout sets it. It cuts what package net/http
// quotes of bytes past the end of an answer, which may repeat a request's bearer
// token, as tokens are kept out of it. Requests that carry a client secret close
// their connection too, so tests of those use tap.
func (l *teeLog) tapAsLookout(t *testing.T) *lockedBuffer {
	return l.tapThrough(t, logging.StdLog)
}

func (l *teeLog) tapThrough(t *testing.T, through func(io.Writer) io.Writer) *lockedBuffer {
	b := &lockedBuffer{}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.taps[b] = through(b)
	t.Cleanup(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.taps, b)
	})
	return b
}

// A tap of the standard log holds what the standard logger is given while its
// test runs, and nothing from before.
func TestStdLogTap(t *testing.T) {
	t.Parallel()
	before, during := "canary-std-log-tap-before-"+t.Name(), "canary-std-log-tap-during-"+t.Name()
	log.Print(before)
	tap := stdLog.tap(t)
	log.Print(during)
	if got := tap.String(); !strings.Contains(got, during) || strings.Contains(got, before) {
		t.Errorf("the tap holds %q", got)
	}
}

// echoServer is a vault, or Entra's and Graph's endpoints, that answers with
// echoes of what it was sent.
type echoServer struct {
	*httptest.Server
	mu   sync.Mutex
	echo graphtest.EchoAnswer
	// sent is how often it was sent a secret.
	sent int
	// token is the access token its token endpoint issues, if not "t".
	token string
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
			s.mu.Lock()
			token := cmp.Or(s.token, "t")
			s.mu.Unlock()
			switch {
			case strings.HasSuffix(r.URL.Path, "/token"):
				_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":3600}`, token)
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

// newBearerEchoServer starts one whose token endpoint issues token, which it
// answers every other request with echoes of, as it was sent.
func newBearerEchoServer(t *testing.T, token string) *echoServer {
	t.Helper()
	s := newEchoServer(t, func(r *http.Request, _ []byte) string {
		if strings.HasSuffix(r.URL.Path, "/token") {
			return ""
		}
		bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if bearer != token {
			t.Errorf("%s %s carried %.40q, not the token", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		return bearer
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = token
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
//
// Each answer is given to a write of a value shaped like Entra's, and to one of
// a value shaped like an error code, which Entra's aren't, but which an answer
// may echo as its code. The values are the test's own, so nothing else can log
// them, and none is left to chance.
func TestVaultEchoesNeverReachTheDatabaseOrLogs(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	sw := newLeakSweep(h)
	sw.log("the standard log", stdLog.tap(t))
	// Each value says which it is in its first inPart characters, so that a
	// sweep that finds only those names it.
	shapes := []struct {
		name  string
		value func(n int) string
	}{
		{"Entra's", func(n int) string { return lettersOf(n, 3) + "8Q~vault.echo.of-Entra_shape" }},
		{"an error code's", func(n int) string { return "canary" + lettersOf(n, 4) + "VaultEcho_Value" }},
	}
	for _, s := range shapes {
		if v := s.value(1); (tokenerr.SafeCode(v) != "") != (s.name == "an error code's") || s.value(1)[:inPart] == s.value(2)[:inPart] {
			t.Fatalf("%q isn't shaped like %s, or doesn't start with its number", v, s.name)
		}
	}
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
	for _, s := range shapes {
		h.graph.SetNewClientSecretValues(s.value)
		for _, e := range answers {
			vault.answer(e)
			what := e.Name + ", to a value shaped like " + s.name
			err := w.run(what, func() river.JobArgs { return bindings.RotateArgs{BindingID: b.Id} }, func() {
				wantStatus(t, sw.keep(h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil)), http.StatusAccepted)
			})
			sw.err(what, err)
			if err != nil {
				failed++
			}
			sw.keep(h.get(o.avery.Client, appPath(o.hr.Id)))
		}
	}
	w.stop()
	h.deliverAll()
	for _, path := range []string{"/api/v1/orgs/contoso/audit", "/api/v1/orgs/contoso/notification-deliveries"} {
		sw.keep(h.get(o.avery.Client, path))
	}
	// Some 200s are successful writes, whatever the body.
	if writes := len(shapes) * len(answers); vault.sent < writes || failed < writes/2 {
		t.Fatalf("%d writes and %d failures for %d answers", vault.sent, failed, writes)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.rotation_failed'`); n == 0 {
		t.Error("no failed rotation was audited: the sweep has none to search")
	}
	sw.check(generated(graph))
}

// lettersOf is n in base 26, as width letters from a.
func lettersOf(n, width int) string {
	out := make([]byte, width)
	for i := width - 1; i >= 0; i-- {
		out[i] = byte('a' + n%26)
		n /= 26
	}
	return string(out)
}

// A Mail connection whose token endpoint, or a proxy before it, answers with what
// it was sent: the client secret isn't in the Deliveries tab, its row, a response,
// or any log.
func TestMailEchoesNeverReachTheDatabaseOrLogs(t *testing.T) {
	parallel(t)
	o := newSelfRotationOrg(t)
	h := o.h
	sw := newLeakSweep(h)
	sw.log("the standard log", stdLog.tap(t))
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
