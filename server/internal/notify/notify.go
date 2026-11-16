// Package notify is the pipeline every notification email goes through.
//
//  1. Domain code calls Recorder.Record inside the transaction that makes
//     the change. It writes a notification_events row and inserts the River
//     job that delivers it, so neither lands without the other.
//  2. The worker runs that job (Worker), and the Deliverer resolves the
//     event's recipients through every Resolver, deduplicates them so each
//     person receives the event at most once, renders the email from its
//     text and HTML templates, and sends it through the Organization's Mail
//     connection. Each send is recorded in notification_deliveries, which
//     Organization admins read to troubleshoot. A failure that might pass
//     is retried with River's exponential backoff, up to MaxAttempts.
//
// Recipient addresses aren't secrets and are stored. Client secrets never
// reach events, deliveries, jobs or logs.
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Kind is a kind of notification event. Each has its own templates.
type Kind string

// Kinds.
const (
	KindInvitation Kind = "invitation"
	// KindMailConnectionTest is the email an Organization admin sends to
	// check the Mail connection.
	KindMailConnectionTest Kind = "mail_connection_test"
)

// MaxAttempts is how many times the worker tries to deliver an event
// before it gives up on the recipients it couldn't reach. With River's
// backoff (attempt⁴ seconds), the last try is about three hours after the
// first.
const MaxAttempts = 10

// Delivery statuses.
const (
	StatusPending = "pending"
	StatusSent    = "sent"
	StatusFailed  = "failed"
)

// Event is a notification event to record.
type Event struct {
	Kind Kind
	// Addresses are recipients named explicitly, such as an Invitation's
	// address.
	Addresses []string
	// Data is what the email says: the Kind's data type, such as
	// InvitationData. It's stored as JSON, so it must never hold secrets.
	Data any
}

// DeliverArgs are the arguments of the job that delivers an event.
type DeliverArgs struct {
	EventID uuid.UUID `json:"eventId"`
}

// Kind implements river.JobArgs.
func (DeliverArgs) Kind() string { return "deliver_notification" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (DeliverArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: MaxAttempts}
}

// Recorder records notification events.
type Recorder struct {
	jobs *river.Client[pgx.Tx]
}

// NewRecorder returns a Recorder that inserts delivery jobs through jobs,
// which may be an insert-only River client.
func NewRecorder(jobs *river.Client[pgx.Tx]) *Recorder {
	return &Recorder{jobs: jobs}
}

// Record writes e for the Organization, and the job that delivers it, in
// tx. Call it in the same transaction as the change e is about.
func (r *Recorder) Record(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, e Event) (uuid.UUID, error) {
	ev, err := insertEvent(ctx, dbq.New(tx), orgID, e)
	if err != nil {
		return uuid.Nil, err
	}
	if _, err := r.jobs.InsertTx(ctx, tx, DeliverArgs{EventID: ev.ID}, nil); err != nil {
		return uuid.Nil, fmt.Errorf("queue the %s notification: %w", e.Kind, err)
	}
	return ev.ID, nil
}

func insertEvent(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, e Event) (dbq.NotificationEvent, error) {
	if _, ok := kinds[e.Kind]; !ok {
		return dbq.NotificationEvent{}, fmt.Errorf("notification kind %q has no templates", e.Kind)
	}
	data, err := json.Marshal(e.Data)
	if err != nil {
		return dbq.NotificationEvent{}, fmt.Errorf("encode the %s notification: %w", e.Kind, err)
	}
	addresses := e.Addresses
	if addresses == nil {
		addresses = []string{}
	}
	ev, err := q.InsertNotificationEvent(ctx, dbq.InsertNotificationEventParams{
		OrganizationID: orgID,
		Kind:           string(e.Kind),
		Addresses:      addresses,
		Data:           data,
	})
	if err != nil {
		return dbq.NotificationEvent{}, fmt.Errorf("record the %s notification: %w", e.Kind, err)
	}
	return ev, nil
}

// Connections returns the Mail connection to send an Organization's email
// through. *mailconn.Service implements it.
type Connections interface {
	Credentials(ctx context.Context, orgID uuid.UUID) (mail.Connection, error)
}

var _ Connections = (*mailconn.Service)(nil)

// Worker is the River worker for DeliverArgs.
type Worker struct {
	river.WorkerDefaults[DeliverArgs]
	Deliverer *Deliverer
}

// Work implements river.Worker. On its last attempt it gives up on the
// recipients it can't reach, rather than leaving them pending.
func (w *Worker) Work(ctx context.Context, job *river.Job[DeliverArgs]) error {
	return w.Deliverer.Deliver(ctx, job.Args.EventID, job.Attempt >= job.MaxAttempts)
}

// Service is the part of the pipeline the HTTP API uses: the delivery log
// and the Mail connection's test email.
type Service struct {
	q         *dbq.Queries
	deliverer *Deliverer
	conns     Connections
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, deliverer *Deliverer, conns Connections) *Service {
	return &Service{q: dbq.New(pool), deliverer: deliverer, conns: conns}
}

// MaxRecentDeliveries is how many deliveries the delivery log shows.
const MaxRecentDeliveries = 100

// RecentDeliveries returns the Organization's most recent deliveries,
// newest first. Only Organization admins can read them.
func (s *Service) RecentDeliveries(ctx context.Context, m tenancy.Membership) ([]dbq.ListRecentDeliveriesRow, error) {
	if !m.IsAdmin() {
		return nil, tenancy.ErrForbidden
	}
	rows, err := s.q.ListRecentDeliveries(ctx, dbq.ListRecentDeliveriesParams{OrganizationID: m.OrgID, MaxRows: MaxRecentDeliveries})
	if err != nil {
		return nil, fmt.Errorf("list deliveries: %w", err)
	}
	return rows, nil
}

// ErrInvalidAddress means an address isn't one email address.
var ErrInvalidAddress = errors.New("invalid email address")

// SendTestEmail sends a test email through the Organization's Mail
// connection to the address to, now rather than through the worker, so
// the Organization admin sees at once whether it works. It records the
// attempt like any other delivery and returns it. Only Organization admins
// can. It fails with mailconn.ErrNotConfigured if there's no Mail
// connection.
func (s *Service) SendTestEmail(ctx context.Context, m tenancy.Membership, sentBy, to string) (dbq.GetEventDeliveryRow, error) {
	if !m.IsAdmin() {
		return dbq.GetEventDeliveryRow{}, tenancy.ErrForbidden
	}
	addr, err := mail.ParseAddress(to)
	if err != nil {
		return dbq.GetEventDeliveryRow{}, ErrInvalidAddress
	}
	if _, err := s.conns.Credentials(ctx, m.OrgID); err != nil {
		if errors.Is(err, mailconn.ErrNotConfigured) {
			return dbq.GetEventDeliveryRow{}, err
		}
		// Record the failure below, so the log shows it too.
		s.deliverer.log.WarnContext(ctx, "the Mail connection can't be used", "organization_id", m.OrgID, "error", err)
	}
	ev, err := insertEvent(ctx, s.q, m.OrgID, Event{
		Kind:      KindMailConnectionTest,
		Addresses: []string{addr},
		Data:      TestData{OrganizationName: m.Name, SentBy: sentBy},
	})
	if err != nil {
		return dbq.GetEventDeliveryRow{}, err
	}
	if err := s.deliverer.Deliver(ctx, ev.ID, true); err != nil {
		return dbq.GetEventDeliveryRow{}, err
	}
	row, err := s.q.GetEventDelivery(ctx, dbq.GetEventDeliveryParams{OrganizationID: m.OrgID, EventID: ev.ID})
	if err != nil {
		return dbq.GetEventDeliveryRow{}, fmt.Errorf("read the test email's delivery: %w", err)
	}
	return row, nil
}

// discardLogger is used when none is given.
var discardLogger = slog.New(slog.DiscardHandler)
