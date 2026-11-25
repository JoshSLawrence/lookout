package mail_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure/graphtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	lmail "github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// The client secrets of a Mail connection a self-rotation has just switched.
const (
	newMailValue = "canary-51d0-new-mail-value"
	oldMailValue = "canary-51d0-old-mail-value"
)

// switchedMail is Entra and Graph, as a transport, for a Mail connection that a
// self-rotation has just switched.
type switchedMail struct {
	mu sync.Mutex
	// refused are the AADSTS codes of the client secrets Entra refuses.
	refused map[string]string
	asked   []string
	sent    int
	// sentBefore makes Graph refuse the tokens issued up to it.
	issued, sentBefore int
}

func (m *switchedMail) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	defer m.mu.Unlock()
	answer := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
	if strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token") {
		form, _ := url.ParseQuery(string(body))
		secret := form.Get("client_secret")
		m.asked = append(m.asked, map[string]string{newMailValue: "new", oldMailValue: "old"}[secret])
		if code := m.refused[secret]; code != "" {
			return answer(http.StatusUnauthorized, `{"error":"invalid_client","error_description":"AADSTS`+code+`: Invalid client secret provided."}`)
		}
		m.issued++
		return answer(http.StatusOK, fmt.Sprintf(`{"access_token":"token-%d","token_type":"Bearer","expires_in":3600}`, m.issued))
	}
	var n int
	_, _ = fmt.Sscanf(r.Header.Get("Authorization"), "Bearer token-%d", &n)
	if n <= m.sentBefore {
		return answer(http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied","message":"Access is denied."}}`)
	}
	m.sent++
	return answer(http.StatusAccepted, "")
}

func (m *switchedMail) refuse(secret, code string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refused == nil {
		m.refused = map[string]string{}
	}
	m.refused[secret] = code
}

func (m *switchedMail) take() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := strings.Join(m.asked, " ")
	m.asked = nil
	return out
}

// mailFallbackRig is a Graph, as each process has, and its Mail connection.
type mailFallbackRig struct {
	m    *switchedMail
	g    *lmail.Graph
	reg  *prometheus.Registry
	logs *bytes.Buffer
	conn lmail.Connection
	prev *azure.PreviousSecret
	err  error
}

func newMailFallbackRig(t *testing.T) *mailFallbackRig {
	r := &mailFallbackRig{
		m: &switchedMail{}, reg: prometheus.NewRegistry(), logs: &bytes.Buffer{}, conn: conn,
		prev: &azure.PreviousSecret{ClientSecret: oldMailValue, UsableFor: 50 * time.Minute},
	}
	metrics, err := azure.NewMetrics(r.reg)
	if err != nil {
		t.Fatal(err)
	}
	r.g = &lmail.Graph{HTTPClient: &http.Client{Transport: r.m}, Metrics: metrics, Log: logging.New(r.logs, slog.LevelDebug)}
	r.conn.ClientSecret = newMailValue
	r.conn.Fallback = &azure.Fallback{Connection: azure.ConnectionMail, ID: "org-1", Find: func(context.Context) (*azure.PreviousSecret, error) {
		return r.prev, r.err
	}}
	return r
}

func (r *mailFallbackRig) send(t *testing.T) error {
	t.Helper()
	err := r.g.Send(t.Context(), r.conn, msg)
	text := r.logs.String()
	if err != nil {
		text += fmt.Sprintf("%v %+v %#v", err, err, err)
	}
	for _, s := range []string{newMailValue, oldMailValue} {
		if strings.Contains(text, s) {
			t.Errorf("a client secret is in the error or the log: %s", text)
		}
	}
	return err
}

func (r *mailFallbackRig) requireFellBack(t *testing.T, n int) {
	t.Helper()
	want := fmt.Sprintf("# HELP lookout_connection_secret_fallbacks_total Tokens got with a connection's previous client secret, because Entra refused the one a self-rotation had just switched to, by connection (entra, mail or key_vault).\n"+
		"# TYPE lookout_connection_secret_fallbacks_total counter\nlookout_connection_secret_fallbacks_total{connection=\"mail\"} %d\n", n)
	if err := testutil.GatherAndCompare(r.reg, strings.NewReader(want), "lookout_connection_secret_fallbacks_total"); err != nil {
		t.Error(err)
	}
}

// Emails go out with the previous client secret while Entra refuses the new
// one, and then with the new one again.
func TestMailFallsBackToThePreviousClientSecret(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newMailFallbackRig(t)
		r.m.refuse(newMailValue, "7000215")
		for range 3 {
			if err := r.send(t); err != nil {
				t.Fatal(err)
			}
		}
		if got := r.m.take(); got != "new old" || r.m.sent != 3 {
			t.Fatalf("asked with %q, sent %d", got, r.m.sent)
		}
		r.requireFellBack(t, 1)
		if !strings.Contains(r.logs.String(), "got a token with the previous one") {
			t.Error("not logged")
		}
		time.Sleep(azure.FallbackTokenFor - time.Nanosecond)
		if err := r.send(t); err != nil || r.m.take() != "" {
			t.Fatalf("the fallback's token isn't kept: %v", err)
		}
		time.Sleep(time.Nanosecond)
		r.m.refuse(newMailValue, "")
		if err := r.send(t); err != nil || r.m.take() != "new" {
			t.Fatalf("not back on the new client secret: %v", err)
		}
	})
}

// A client secret that never works shows as soon as the fallback ends, as a
// permanent failure with the advice it always had.
func TestMailFallbackEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newMailFallbackRig(t)
		r.m.refuse(newMailValue, "7000215")
		r.prev.UsableFor = time.Minute
		if err := r.send(t); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		r.prev = nil
		err := r.send(t)
		if err == nil || !lmail.IsPermanent(err) || !strings.Contains(err.Error(), "check the Mail connection's tenant ID, client ID and client secret") {
			t.Fatalf("err = %v", err)
		}
		if got := r.m.take(); got != "new old new" {
			t.Errorf("asked with %q", got)
		}
	})
}

// Both refused: the email is tried again later, and nothing says to save the
// client secret.
func TestMailBothClientSecretsRefused(t *testing.T) {
	for _, code := range []string{"7000215", "7000222"} {
		t.Run(code, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newMailFallbackRig(t)
				r.m.refuse(newMailValue, "7000215")
				r.m.refuse(oldMailValue, code)
				err := r.send(t)
				if err == nil || lmail.IsPermanent(err) || !strings.Contains(err.Error(), azure.ProblemSecretPropagating.Advice()) ||
					strings.Contains(err.Error(), "check the Mail connection") {
					t.Fatalf("err = %v", err)
				}
				r.requireFellBackNever(t)
			})
		})
	}
}

func (r *mailFallbackRig) requireFellBackNever(t *testing.T) {
	t.Helper()
	if n, err := testutil.GatherAndCount(r.reg, "lookout_connection_secret_fallbacks_total"); err != nil || n != 0 {
		t.Errorf("counted fallbacks: %d, %v", n, err)
	}
}

// An expired client secret doesn't fall back, nor does one with no previous
// one; when Lookout can't tell, it tries the email again later.
func TestMailRefusalsThatDontFallBack(t *testing.T) {
	r := newMailFallbackRig(t)
	r.m.refuse(newMailValue, "7000222")
	if err := r.send(t); !lmail.IsPermanent(err) {
		t.Fatalf("expired: %v", err)
	}
	r.m.refuse(newMailValue, "7000215")
	r.prev = nil
	if err := r.send(t); !lmail.IsPermanent(err) {
		t.Fatalf("no previous: %v", err)
	}
	r.err = errors.New("the database is down")
	if err := r.send(t); err == nil || lmail.IsPermanent(err) || err.Error() !=
		"get a Graph token from Entra: token request: Entra refused the client secret, and looking for the previous one failed: the database is down" {
		t.Fatalf("can't tell: %v", err)
	}
	if got := r.m.take(); got != "new new new" {
		t.Errorf("asked with %q", got)
	}
	r.requireFellBackNever(t)
}

// A test email tests the current client secret, though other emails go out
// with a token of the previous one, or of the current one from before.
func TestMailTestEmailUsesTheCurrentClientSecretOnly(t *testing.T) {
	r := newMailFallbackRig(t)
	r.m.refuse(newMailValue, "7000215")
	if err := r.send(t); err != nil {
		t.Fatal(err)
	}
	r.m.take()
	r.conn.CurrentSecretOnly = true
	if err := r.send(t); err == nil || lmail.IsPermanent(err) || !strings.Contains(err.Error(), azure.ProblemSecretPropagating.Advice()) {
		t.Fatalf("err = %v", err)
	}
	if got := r.m.take(); got != "new" {
		t.Errorf("asked with %q, want the current client secret only", got)
	}
	r.m.refuse(newMailValue, "")
	if err := r.send(t); err != nil {
		t.Fatal(err)
	}
}

// An email refused with an old token is sent with a new one, which Entra may
// give only for the previous client secret.
func TestMailTokenRefreshFallsBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newMailFallbackRig(t)
		if err := r.send(t); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		r.m.mu.Lock()
		r.m.sentBefore = r.m.issued
		r.m.mu.Unlock()
		r.m.refuse(newMailValue, "7000215")
		if err := r.send(t); err != nil {
			t.Fatal(err)
		}
		if got := r.m.take(); got != "new new old" || r.m.sent != 2 {
			t.Errorf("asked with %q, sent %d", got, r.m.sent)
		}
	})
}

// Emails at the same time share one token request for each client secret.
func TestMailConcurrentEmailsFallBackOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newMailFallbackRig(t)
		r.m.refuse(newMailValue, "7000215")
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() {
				if err := r.g.Send(t.Context(), r.conn, msg); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if got := r.m.take(); got != "new old" {
			t.Errorf("asked with %q", got)
		}
		r.requireFellBack(t, 1)
	})
}

// Whatever a token endpoint, or a proxy, answers with the request it was sent,
// asking with either client secret, the log, at every level, and the errors,
// which the Deliveries tab shows, hold neither, in any form, and are short.
func TestMailEchoedRequestsNeverLeak(t *testing.T) {
	const current, previous = "canary.cur~a+b/c=d&e%f<g", "canary.prv~a+b/c=d&e%f<g"
	for _, echo := range graphtest.EchoAnswers(t) {
		for _, which := range []string{current, previous} {
			for _, test := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, of %s, test email %t", echo.Name, which[:10], test), func(t *testing.T) {
					echoed := 0
					s := graphtest.New(t)
					s.OnToken(func(w http.ResponseWriter, r *http.Request) bool {
						_ = r.ParseForm()
						if which == previous && r.PostForm.Get("client_secret") == current {
							w.WriteHeader(http.StatusUnauthorized)
							_, _ = fmt.Fprint(w, `{"error":"invalid_client","error_description":"AADSTS7000215: no"}`)
							return true
						}
						echoed++
						echo.Answer(w, url.Values{"client_id": {"x"}, "client_secret": {which}}.Encode())
						return true
					})
					var logs bytes.Buffer
					log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug - 100}))
					g := &lmail.Graph{LoginBaseURL: s.URL, GraphBaseURL: s.URL, Log: log}
					c := conn
					c.ClientSecret, c.CurrentSecretOnly = current, test
					c.Fallback = &azure.Fallback{Connection: azure.ConnectionMail, Find: func(context.Context) (*azure.PreviousSecret, error) {
						return &azure.PreviousSecret{ClientSecret: previous, UsableFor: time.Hour}, nil
					}}
					err := g.Send(t.Context(), c, msg)
					if err == nil {
						t.Fatal("no error")
					}
					log.Error("failed", "error", err)
					text := fmt.Sprintf("%v %+v %#v %s", err, err, err, logs.String())
					for e := err; e != nil; e = errors.Unwrap(e) {
						text += fmt.Sprintf(" %v %+v", e, e)
					}
					for _, secret := range []string{current, previous} {
						if form := graphtest.Leaked(text, secret); form != "" {
							t.Errorf("a client secret is in it, %s: %.300s", form, text)
						}
					}
					if len(err.Error()) > 1500 || logs.Len() > 8<<10 {
						t.Errorf("the error is %d bytes, the log %d", len(err.Error()), logs.Len())
					}
					if asked := which == current || !test; asked != (echoed > 0) {
						t.Errorf("%d answers echoed", echoed)
					}
				})
			}
		}
	}
}

// With no answer, the error says why, and the email is tried again.
func TestMailTokenRequestWithNoAnswer(t *testing.T) {
	g := &lmail.Graph{LoginBaseURL: "http://127.0.0.1:1"}
	err := g.Send(t.Context(), conn, msg)
	if err == nil || lmail.IsPermanent(err) || !strings.HasPrefix(err.Error(), "get a Graph token from Entra: token request: dial tcp 127.0.0.1:1:") {
		t.Errorf("err = %v", err)
	}
}

// A redirect takes neither the email nor the token anywhere.
func TestMailRedirectsArentFollowed(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("a redirect was followed: %s %s, with a token: %t", r.Method, r.URL, r.Header.Get("Authorization") != "")
	}))
	t.Cleanup(elsewhere.Close)
	for _, status := range []int{301, 302, 303, 307, 308} {
		s := graphtest.New(t)
		s.OnGraph(func(w http.ResponseWriter, r *http.Request) bool {
			http.Redirect(w, r, elsewhere.URL+"/canary", status)
			return true
		})
		g := &lmail.Graph{LoginBaseURL: s.URL, GraphBaseURL: s.URL + "/v1.0"}
		if err := g.Send(t.Context(), conn, msg); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("a redirect (HTTP %d)", status)) || strings.Contains(err.Error(), "canary") {
			t.Errorf("%d: %v", status, err)
		}
	}
}
