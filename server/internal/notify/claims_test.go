package notify_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// failingConnections fails every Credentials call with err.
type failingConnections struct{ err error }

func (f failingConnections) Credentials(context.Context, uuid.UUID) (mail.Connection, error) {
	return mail.Connection{}, f.err
}

func (e *env) testEvent(addresses ...string) uuid.UUID {
	e.t.Helper()
	return e.record(notify.Event{Kind: notify.KindMailConnectionTest, Addresses: addresses, Data: notify.TestData{}})
}

func TestUnreadableMailConnectionIsRetried(t *testing.T) {
	e := newEnv(t)
	id := e.testEvent("dana@fabrikam.example")
	d := notify.NewDeliverer(e.pool, failingConnections{errors.New("read the Mail connection: connection refused")}, e.mailer, e.log)
	err := d.Deliver(t.Context(), id, false)
	if err == nil || errors.Is(err, notify.ErrRetry) || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("Deliver = %v, want the error, so River retries", err)
	}
	if got := e.deliveries(id); len(got) != 1 || got[0].Status != notify.StatusPending || got[0].Attempts != 0 {
		t.Errorf("deliveries = %+v, want it still pending", got)
	}
}

func TestUndecryptableClientSecretFailsAtOnce(t *testing.T) {
	e := newEnv(t)
	id := e.testEvent("dana@fabrikam.example")
	d := notify.NewDeliverer(e.pool, failingConnections{fmt.Errorf("decrypt the client secret: %w", secretbox.ErrOpen)}, e.mailer, e.log)
	if err := d.Deliver(t.Context(), id, false); err != nil {
		t.Fatalf("Deliver = %v, want no retry", err)
	}
	if got := e.deliveries(id); got[0].Status != notify.StatusFailed || !strings.Contains(*got[0].LastError, "decrypt") {
		t.Errorf("deliveries = %+v", got)
	}
}

// A delivery an interrupted attempt left claimed may have been sent, so
// it's never sent again.
func TestInterruptedSendsAreNotRepeated(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	ctx := t.Context()
	id := e.testEvent("stale@contoso.example", "recent@contoso.example", "fresh@contoso.example")
	// As if an attempt had claimed two deliveries and then crashed: one
	// 20 minutes ago, one just now.
	for _, c := range []struct {
		to   string
		secs int
	}{{"stale@contoso.example", 20 * 60}, {"recent@contoso.example", 0}} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO notification_deliveries (event_id, organization_id, recipient, recipient_key, status, claimed_at)
			VALUES ($1, $2, $3, $3, 'sending', now() - make_interval(secs => $4))`, id, e.admin.OrgID, c.to, c.secs); err != nil {
			t.Fatal(err)
		}
	}
	d := e.deliverer()
	if err := d.Deliver(ctx, id, false); !errors.Is(err, notify.ErrRetry) {
		t.Fatalf("Deliver = %v, want ErrRetry for the recently claimed delivery", err)
	}
	status := func() map[string]string {
		out := map[string]string{}
		for _, dl := range e.deliveries(id) {
			out[dl.Recipient] = dl.Status
		}
		return out
	}
	if got := status(); got["stale@contoso.example"] != notify.StatusUnknown || got["recent@contoso.example"] != notify.StatusSending || got["fresh@contoso.example"] != notify.StatusSent {
		t.Errorf("after the first retry: %v", got)
	}

	// The last attempt gives up on whatever is still claimed.
	if err := d.Deliver(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if got := status(); got["recent@contoso.example"] != notify.StatusUnknown {
		t.Errorf("after the last attempt: %v", got)
	}
	sent := e.mailer.Sent()
	if len(sent) != 1 || sent[0].Message.To != "fresh@contoso.example" {
		t.Errorf("sent %d emails (%+v), want only the unclaimed one", len(sent), sent)
	}
	for _, dl := range e.deliveries(id) {
		if dl.Status == notify.StatusUnknown && (dl.LastError == nil || !strings.Contains(*dl.LastError, "may have been sent")) {
			t.Errorf("unknown delivery doesn't say why: %+v", dl)
		}
	}
}

func TestMessageIDComesFromTheDelivery(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	id := e.testEvent("dana@fabrikam.example")
	if err := e.deliverer().Deliver(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	var deliveryID uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `SELECT id FROM notification_deliveries WHERE event_id = $1`, id).Scan(&deliveryID); err != nil {
		t.Fatal(err)
	}
	if sent := e.mailer.Sent(); len(sent) != 1 || sent[0].Message.ID != "lookout-delivery-"+deliveryID.String() {
		t.Errorf("sent %+v, want Message ID lookout-delivery-%s", sent, deliveryID)
	}
}

func TestTestEmailsAreRateLimited(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	svc := notify.NewService(e.pool, e.deliverer(), e.conns)
	ctx := t.Context()
	for i := range notify.TestEmailLimit {
		if _, err := svc.SendTestEmail(ctx, e.admin, "Avery", "avery@contoso.example"); err != nil {
			t.Fatalf("test email %d: %v", i+1, err)
		}
	}
	if _, err := svc.SendTestEmail(ctx, e.admin, "Avery", "avery@contoso.example"); !errors.Is(err, notify.ErrTestEmailRateLimited) {
		t.Errorf("test email %d: %v, want ErrTestEmailRateLimited", notify.TestEmailLimit+1, err)
	}
	if n := len(e.mailer.Sent()); n != notify.TestEmailLimit {
		t.Errorf("sent %d test emails, want %d", n, notify.TestEmailLimit)
	}
	// Once the window has passed, the Organization can send again.
	if _, err := e.pool.Exec(ctx, `UPDATE notification_events SET created_at = created_at - interval '61 seconds'`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendTestEmail(ctx, e.admin, "Avery", "avery@contoso.example"); err != nil {
		t.Errorf("after the window: %v", err)
	}
}

// cancellingMailer cancels the send's context, as a client disconnecting
// or River's job timeout would, then returns err.
type cancellingMailer struct {
	cancel context.CancelFunc
	err    error
}

func (m cancellingMailer) Send(context.Context, mail.Connection, mail.Message) error {
	m.cancel()
	return m.err
}

// An outcome is recorded even if the context is cancelled during the send,
// so the delivery isn't left claimed.
func TestOutcomesSurviveACancelledContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"sent", nil, notify.StatusSent},
		{"failed", errors.New("connection reset"), notify.StatusPending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.setMailConnection()
			id := e.testEvent("dana@fabrikam.example")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			d := notify.NewDeliverer(e.pool, e.conns, cancellingMailer{cancel: cancel, err: tc.err}, e.log)
			_ = d.Deliver(ctx, id, false)
			if got := e.deliveries(id); len(got) != 1 || got[0].Status != tc.want || got[0].Attempts != 1 {
				t.Errorf("deliveries = %+v, want one %s after one attempt", got, tc.want)
			}
		})
	}
}
