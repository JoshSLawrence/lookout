package notify_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/rescue"
	"github.com/JoshSLawrence/lookout-v3/server/internal/worker"
)

// outcomeWrites records the deadline of each write of a delivery's outcome,
// by its query's name.
type outcomeWrites struct {
	mu   sync.Mutex
	ends map[string][]time.Time
}

func (w *outcomeWrites) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	for _, name := range []string{"MarkDeliverySent", "MarkDeliveryFailedAttempt", "ClearMailConnectionUnreadableOf"} {
		if strings.HasPrefix(d.SQL, "-- name: "+name+" ") {
			end, _ := ctx.Deadline()
			w.mu.Lock()
			w.ends[name] = append(w.ends[name], end)
			w.mu.Unlock()
		}
	}
	return ctx
}

func (*outcomeWrites) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// TestDeliveryRecordTimeouts covers how long a delivery's job may last: River
// ends its context at its timeout, and what it records after that, each write
// within RecordTimeout, ends within worker.RescueStuckJobsAfter, with
// rescue.Margin to spare, so River doesn't rescue a delivery still recording.
// The writes are bounded even when the delivery's context has no deadline.
func TestDeliveryRecordTimeouts(t *testing.T) {
	if job := (&notify.Worker{}).Timeout(nil); job != notify.JobTimeout || job+2*notify.RecordTimeout+rescue.Margin > worker.RescueStuckJobsAfter {
		t.Errorf("a delivery's job may run for %s, and record for %s more, twice", job, notify.RecordTimeout)
	}

	e := newEnv(t)
	e.setMailConnection()
	writes := &outcomeWrites{ends: map[string][]time.Time{}}
	cfg := e.pool.Config()
	cfg.ConnConfig.Tracer = writes
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	d := notify.NewDeliverer(pool, e.conns, e.mailer, e.log, notify.ExplicitAddresses{})
	deliver := func() {
		t.Helper()
		id := e.record(notify.Event{Kind: notify.KindMailConnectionTest, Addresses: []string{"dana@fabrikam.example"}, Data: notify.TestData{}})
		if err := d.Deliver(t.Context(), id, true); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	deliver()
	e.mailer.SetFail(func(mail.Connection, mail.Message) error { return errors.New("Graph answered HTTP 503") })
	deliver()

	for _, name := range []string{"MarkDeliverySent", "MarkDeliveryFailedAttempt", "ClearMailConnectionUnreadableOf"} {
		ends := writes.ends[name]
		if len(ends) == 0 {
			t.Errorf("no %s", name)
		}
		for _, end := range ends {
			if end.IsZero() {
				t.Errorf("%s had no deadline", name)
				continue
			}
			if end.Before(start.Add(notify.RecordTimeout)) || end.After(time.Now().Add(notify.RecordTimeout)) {
				t.Errorf("%s had until %s after the deliveries began, want %s", name, end.Sub(start), notify.RecordTimeout)
			}
		}
	}
}
