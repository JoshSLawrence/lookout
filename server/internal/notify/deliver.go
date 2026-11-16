package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
)

// Recipient is a person an event goes to.
type Recipient struct {
	Address string
	// AccountID is the person's Account, when the resolver knows it. Two
	// recipients with the same Account are the same person, whatever
	// their addresses.
	AccountID *uuid.UUID
}

// Resolver finds some of an event's recipients. Each recipient path, such
// as explicit addresses, a Team's members or Subscriptions, is a Resolver.
// Several may name the same person; the Deliverer keeps one.
type Resolver interface {
	Resolve(ctx context.Context, ev dbq.NotificationEvent) ([]Recipient, error)
}

// ExplicitAddresses resolves the addresses an event names, such as an
// Invitation's.
type ExplicitAddresses struct{}

// Resolve implements Resolver.
func (ExplicitAddresses) Resolve(_ context.Context, ev dbq.NotificationEvent) ([]Recipient, error) {
	out := make([]Recipient, 0, len(ev.Addresses))
	for _, a := range ev.Addresses {
		out = append(out, Recipient{Address: a})
	}
	return out, nil
}

// addressKey identifies a person by address: mailboxes ignore case.
func addressKey(address string) string {
	return strings.ToLower(strings.TrimSpace(address))
}

// Dedupe keeps the first recipient for each person, in order. Two
// recipients are the same person if they share an Account or an address,
// ignoring case, directly or through other recipients.
func Dedupe(rs []Recipient) []Recipient {
	// Union-find over the recipients' indexes: each set is one person.
	parent := make([]int, len(rs))
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		// The earlier recipient stays the root, so it's the one kept.
		if ra < rb {
			parent[rb] = ra
		} else if rb < ra {
			parent[ra] = rb
		}
	}
	byAddress := map[string]int{}
	byAccount := map[uuid.UUID]int{}
	for i, r := range rs {
		parent[i] = i
		key := addressKey(r.Address)
		if key == "" {
			continue
		}
		if j, ok := byAddress[key]; ok {
			union(j, i)
		} else {
			byAddress[key] = i
		}
		if r.AccountID != nil {
			if j, ok := byAccount[*r.AccountID]; ok {
				union(j, i)
			} else {
				byAccount[*r.AccountID] = i
			}
		}
	}
	var out []Recipient
	for i, r := range rs {
		if addressKey(r.Address) != "" && find(i) == i {
			out = append(out, r)
		}
	}
	return out
}

// Deliverer delivers recorded events.
type Deliverer struct {
	q         *dbq.Queries
	conns     Connections
	mailer    mail.Mailer
	resolvers []Resolver
	log       *slog.Logger
}

// NewDeliverer returns a Deliverer that sends through mailer with each
// Organization's Mail connection from conns, to the recipients resolvers
// find. With no resolvers it uses ExplicitAddresses.
func NewDeliverer(pool *pgxpool.Pool, conns Connections, mailer mail.Mailer, log *slog.Logger, resolvers ...Resolver) *Deliverer {
	if len(resolvers) == 0 {
		resolvers = []Resolver{ExplicitAddresses{}}
	}
	if log == nil {
		log = discardLogger
	}
	return &Deliverer{q: dbq.New(pool), conns: conns, mailer: mailer, resolvers: resolvers, log: log}
}

// ErrRetry means some recipients couldn't be reached this time and will be
// tried again.
var ErrRetry = errors.New("some notification emails couldn't be sent and will be retried")

// Deliver sends an event's emails that haven't been sent. Each recipient
// gets one delivery row, and a row that's sent is never sent again, so
// Deliver is safe to repeat. It returns ErrRetry if a recipient failed in
// a way that might pass, unless final is set, in which case it gives up
// on them. A failure that won't pass, such as a missing Mail connection,
// fails the recipient at once.
func (d *Deliverer) Deliver(ctx context.Context, eventID uuid.UUID, final bool) error {
	ev, err := d.q.GetNotificationEvent(ctx, eventID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Its Organization was deleted.
		return nil
	}
	if err != nil {
		return fmt.Errorf("read notification event %s: %w", eventID, err)
	}
	log := d.log.With("event_id", ev.ID, "organization_id", ev.OrganizationID, "kind", ev.Kind)

	var all []Recipient
	for _, r := range d.resolvers {
		rs, err := r.Resolve(ctx, ev)
		if err != nil {
			return fmt.Errorf("resolve recipients of notification event %s: %w", ev.ID, err)
		}
		all = append(all, rs...)
	}
	for _, r := range Dedupe(all) {
		if err := d.q.InsertNotificationDelivery(ctx, dbq.InsertNotificationDeliveryParams{
			EventID:        ev.ID,
			OrganizationID: ev.OrganizationID,
			Recipient:      strings.TrimSpace(r.Address),
			RecipientKey:   addressKey(r.Address),
		}); err != nil {
			return fmt.Errorf("record a delivery of notification event %s: %w", ev.ID, err)
		}
	}

	pending, err := d.q.ListPendingDeliveries(ctx, ev.ID)
	if err != nil {
		return fmt.Errorf("list deliveries of notification event %s: %w", ev.ID, err)
	}
	if len(pending) == 0 {
		return nil
	}

	conn, connErr := d.conns.Credentials(ctx, ev.OrganizationID)
	switch {
	case errors.Is(connErr, mailconn.ErrNotConfigured):
		connErr = mail.Permanent(errors.New("this Organization has no Mail connection: an Organization admin must set one up before Lookout can send email"))
	case connErr != nil:
		connErr = mail.Permanent(connErr)
	}

	retry := false
	for _, dl := range pending {
		subject, err := d.send(ctx, conn, connErr, ev, dl.Recipient)
		if err == nil {
			if err := d.q.MarkDeliverySent(ctx, dbq.MarkDeliverySentParams{ID: dl.ID, Subject: subject}); err != nil {
				return fmt.Errorf("record a sent notification email: %w", err)
			}
			log.InfoContext(ctx, "sent a notification email", "delivery_id", dl.ID, "recipient", dl.Recipient)
			continue
		}
		status := StatusFailed
		if !mail.IsPermanent(err) && !final {
			status, retry = StatusPending, true
		}
		if err := d.q.MarkDeliveryFailedAttempt(ctx, dbq.MarkDeliveryFailedAttemptParams{
			ID: dl.ID, Subject: subject, Status: status, LastError: err.Error(),
		}); err != nil {
			return fmt.Errorf("record a failed notification email: %w", err)
		}
		log.WarnContext(ctx, "couldn't send a notification email", "delivery_id", dl.ID, "recipient", dl.Recipient,
			"will_retry", status == StatusPending, "error", err)
	}
	if retry {
		return ErrRetry
	}
	return nil
}

// send renders the event for one recipient and sends it, returning the
// subject it rendered.
func (d *Deliverer) send(ctx context.Context, conn mail.Connection, connErr error, ev dbq.NotificationEvent, to string) (string, error) {
	msg, err := render(Kind(ev.Kind), ev.Data, to)
	if err != nil {
		return "", mail.Permanent(err)
	}
	if connErr != nil {
		return msg.Subject, connErr
	}
	return msg.Subject, d.mailer.Send(ctx, conn, msg)
}
