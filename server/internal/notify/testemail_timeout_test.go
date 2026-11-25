package notify_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// graphTransport answers Entra's token endpoint and Graph's sendMail, and
// records the deadline each request had, by host.
type graphTransport map[string]time.Time

func (g graphTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	deadline, ok := r.Context().Deadline()
	if !ok {
		return nil, fmt.Errorf("a request to %s with no deadline", r.URL.Host)
	}
	g[r.URL.Host] = deadline
	res := &http.Response{StatusCode: http.StatusAccepted, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}
	if r.URL.Host == "login.microsoftonline.com" {
		res.StatusCode = http.StatusOK
		res.Header.Set("Content-Type", "application/json")
		res.Body = io.NopCloser(strings.NewReader(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	}
	return res, nil
}

// TestTestEmailLeavesTimeToAnswer covers issue #218: a person waits on a test
// email, so getting a token and sending share one deadline,
// azure.RequestTimeout away, which the api's write timeout outlives. The
// worker's deliveries keep the mailer's own, longer, timeout.
func TestTestEmailLeavesTimeToAnswer(t *testing.T) {
	const mailerTimeout = time.Hour
	e := newEnv(t)
	e.setMailConnection()
	deadlines := func(send func(d *notify.Deliverer)) (token, sendMail time.Time) {
		t.Helper()
		g := graphTransport{}
		send(notify.NewDeliverer(e.pool, e.conns, &mail.Graph{HTTPClient: &http.Client{Transport: g, Timeout: mailerTimeout}}, e.log))
		token, sendMail = g["login.microsoftonline.com"], g["graph.microsoft.com"]
		if token.IsZero() || sendMail.IsZero() {
			t.Fatalf("requests = %v, want one for a token and one to sendMail", g)
		}
		return token, sendMail
	}

	start := time.Now()
	token, sendMail := deadlines(func(d *notify.Deliverer) {
		dl, err := notify.NewService(e.pool, d, e.conns).SendTestEmail(t.Context(), e.admin, "Avery", "avery@contoso.example")
		if err != nil || dl.Status != notify.StatusSent {
			t.Fatalf("SendTestEmail = %+v, %v", dl, err)
		}
	})
	if !token.Equal(sendMail) {
		t.Errorf("the token request's deadline is %s and sendMail's %s, want the same: together they could outlast the api's write timeout", token, sendMail)
	}
	if latest := time.Now().Add(azure.RequestTimeout); sendMail.Before(start) || sendMail.After(latest) {
		t.Errorf("the test email's deadline is %s from its start, want at most azure.RequestTimeout, %s", sendMail.Sub(start), azure.RequestTimeout)
	}

	start = time.Now()
	id := e.record(notify.Event{Kind: notify.KindMailConnectionTest, Addresses: []string{"blake@contoso.example"}, Data: notify.TestData{OrganizationName: "Contoso", SentBy: "Avery"}})
	token, sendMail = deadlines(func(d *notify.Deliverer) {
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatal(err)
		}
	})
	if earliest := start.Add(mailerTimeout); token.Before(earliest) || sendMail.Before(earliest) {
		t.Errorf("the worker's deadlines are %s and %s from its start, want the mailer's own timeout, %s", token.Sub(start), sendMail.Sub(start), mailerTimeout)
	}
}

// hangingMailer never answers: it waits until it's told to stop.
type hangingMailer struct{}

func (hangingMailer) Send(ctx context.Context, _ mail.Connection, _ mail.Message) error {
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("asked to send with no deadline")
	}
	<-ctx.Done()
	return fmt.Errorf("call Graph sendMail: %w", ctx.Err())
}

// TestTestEmailTimesOut covers a test email that gets no answer: it comes
// back as a failed delivery that says so and what to check.
func TestTestEmailTimesOut(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	svc := notify.NewService(e.pool, notify.NewDeliverer(e.pool, e.conns, hangingMailer{}, e.log), e.conns)
	svc.TestEmailTimeout = time.Millisecond
	dl, err := svc.SendTestEmail(t.Context(), e.admin, "Avery", "avery@contoso.example")
	if err != nil {
		t.Fatal(err)
	}
	if dl.Status != notify.StatusFailed || dl.LastError == nil {
		t.Fatalf("delivery = %+v, want it failed", dl)
	}
	for _, s := range []string{"no answer within 1ms", "login.microsoftonline.com", "graph.microsoft.com", "context deadline exceeded"} {
		if !strings.Contains(*dl.LastError, s) {
			t.Errorf("last error %q doesn't say %q", *dl.LastError, s)
		}
	}
}
