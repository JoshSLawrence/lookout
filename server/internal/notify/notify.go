// Package notify is the pipeline every notification email goes through.
//
//  1. Domain code calls Recorder.Record inside the transaction that makes
//     the change. It writes a notification_events row and inserts the River
//     job that delivers it, so neither lands without the other.
//  2. The worker runs that job (Worker), and the Deliverer resolves the
//     event's recipients through every Resolver, drops the Team paths to
//     Team members who opted out of the event's group (GroupOf) and the
//     extra addresses outside the Organization's Allowed domains, then
//     deduplicates them so each
//     person receives the event at most once, renders the email from its
//     text and HTML templates, and sends it through the Organization's Mail
//     connection. Each send is recorded in notification_deliveries, which
//     Organization admins read to troubleshoot. A failure that might pass
//     is retried with River's exponential backoff, up to MaxAttempts.
//     Each delivery is claimed before it's sent, so it's sent at most once:
//     one whose send was interrupted is marked unknown, never sent again.
//  3. The worker deletes events, and their deliveries, after
//     RetentionPeriod.
//
// Recipient addresses aren't secrets and are stored. Client secrets never
// reach events, deliveries, jobs or logs.
//
// Each Kind's email is rendered from templates/: a subject, a text part,
// and an HTML part inside layout.html.tmpl's frame. The HTML follows the
// email design system in docs/design/email.md, whose colours are
// emailTokens (tokens.go), tested against the web app's. Golden files in
// testdata/golden hold every sample in samples_test.go as rendered: after
// changing a template, run `go test ./internal/notify -update` and review
// the diff. `mise run email:samples` renders the samples for viewing.
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/cursor"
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
	// KindClaimRequestSubmitted is a Team asking to claim an app
	// registration. It goes to every Organization admin.
	KindClaimRequestSubmitted Kind = "claim_request_submitted"
	// KindClaimRequestDecided is an Organization admin, or Lookout itself,
	// approving or denying a claim request. It goes to the requesting
	// Team's Team owners.
	KindClaimRequestDecided Kind = "claim_request_decided"
	// KindMembershipRequestSubmitted is an Organization member asking to
	// join a Team. It goes to the Team's Team owners.
	KindMembershipRequestSubmitted Kind = "membership_request_submitted"
	// KindMembershipRequestDecided is a Team owner, an Organization admin
	// or Lookout itself approving or denying a Membership request. It goes
	// to the requester.
	KindMembershipRequestDecided Kind = "membership_request_decided"
	// KindAppRegistrationTransferred is a claimed app registration moving
	// from one Team to another (#408). It goes to the Team owners of each
	// Team, one event each: it's a change of who's responsible, not a
	// client secret's event, so it's in no Opt-out group.
	KindAppRegistrationTransferred Kind = "app_registration_transferred"
	// KindTransferRequestSubmitted is a Team owner of the Team that claims
	// an app registration asking another Team to take it (#408). It goes to
	// the receiving Team's Team owners, outside every Opt-out group, as a
	// transfer's own email does.
	KindTransferRequestSubmitted Kind = "transfer_request_submitted"
	// KindTransferRequestDecided is a Transfer request being declined, or
	// cancelled by Lookout. It goes to the giving Team's Team owners. An
	// accepted one sends KindAppRegistrationTransferred instead.
	KindTransferRequestDecided Kind = "transfer_request_decided"
	// KindRotated is a Rotation binding's client secret being rotated. It
	// goes to the owning Team's members and the binding's extra
	// recipients.
	KindRotated Kind = "rotated"
	// KindRotationFailed is a Rotation binding becoming failing. It goes to
	// the owning Team's members, the binding's extra recipients and every
	// Organization admin.
	KindRotationFailed Kind = "rotation_failed"
	// KindConnectionRotated is Lookout rotating an Entra connection's, Mail
	// connection's or Key Vault connection's own client secret
	// (self-rotation). It goes to every Organization admin.
	KindConnectionRotated Kind = "connection_rotated"
	// KindConnectionRotationFailed is a connection's self-rotation failing
	// repeatedly. It goes to every Organization admin.
	KindConnectionRotationFailed Kind = "connection_rotation_failed"
	// KindConnectionExpiryWarning is a connection's client secret nearing
	// its expiry, or expiring, while Lookout can't or may not rotate it. It
	// goes to every Organization admin, at each Organization-default
	// Expiry warning offset.
	KindConnectionExpiryWarning Kind = "connection_expiry_warning"
	// KindConnectionExpiryUnknown is Lookout being unable to tell which of
	// the connection's app registration's client secrets is the stored
	// one, so when it expires. It goes to every Organization admin.
	KindConnectionExpiryUnknown Kind = "connection_expiry_unknown"
	// KindCheckFailing is Lookout's health checks of a Registered vault or a
	// Key Vault connection failing (package vaulthealth). It goes to every
	// Organization admin, once for as long as it fails.
	KindCheckFailing Kind = "check_failing"
	// KindCheckRecovered is one that KindCheckFailing was about working again.
	// It goes to every Organization admin.
	KindCheckRecovered Kind = "check_recovered"
	// KindDeleted is a superseded client secret being deleted from Entra
	// by cleanup, on schedule or forced. It goes to the owning Team's
	// members and the binding's extra recipients.
	KindDeleted Kind = "deleted"
	// KindBrokenBinding is a Rotation binding's current client secret
	// having gone from Entra. It goes to the owning Team's members and the
	// binding's extra recipients.
	KindBrokenBinding Kind = "broken_binding"
	// KindDeletedInEntra is an app registration with Rotation bindings
	// being deleted in Entra, which pauses them. It goes to the owning
	// Team's members and the bindings' extra recipients.
	KindDeletedInEntra Kind = "deleted_in_entra"
	// KindHeadsUp is a Rotation binding's current client secret coming up
	// to its rotation: the heads-up offset before it expires. It goes to
	// the owning Team's members and the binding's extra recipients.
	// Package lifecycle fires it.
	KindHeadsUp Kind = "heads_up"
	// KindDeletionWarning is a superseded client secret coming up to its
	// cleanup: the deletion-warning offset before it expires. It goes to
	// the same recipients as KindHeadsUp.
	KindDeletionWarning Kind = "deletion_warning"
	// KindExpiryWarning is an unmanaged client secret coming up to its
	// expiry, at each of the Organization's Expiry warning offsets. It goes
	// to the claiming Team's members, if a Team claims the app
	// registration, and to its Subscribers.
	KindExpiryWarning Kind = "expiry_warning"
	// KindExpired is an unmanaged client secret having expired. It goes to
	// the same recipients as KindExpiryWarning.
	KindExpired Kind = "expired"
	// KindTeamDigest is a Team digest: what happened to the Team's claimed
	// app registrations since its last one, and what's coming up before
	// its next. It goes to the Team's members. Package digest sends it.
	KindTeamDigest Kind = "team_digest"
	// KindOrganizationDigest is an Organization digest, the same for the
	// whole Organization. It goes to the one Organization member who opted
	// in, by address.
	KindOrganizationDigest Kind = "organization_digest"
	// KindOrphanReported is Lookout finding an orphaned client secret, one
	// it created but no longer has the value of, while the Organization's
	// Orphan handling is Report only, so it leaves it in Entra. It goes,
	// once for each orphaned client secret, to the app registration's
	// Recipients: the claiming Team's members and its Rotation bindings'
	// extra recipients, or every Organization admin for a connection's app
	// registration. Digests list it too.
	KindOrphanReported Kind = "orphan_reported"
	// KindOrphanDeleted is Lookout deleting an orphaned client secret from
	// Entra, as Orphan handling Delete does. No one is emailed about it at
	// the time: it's recorded for the next digests only (DigestOnly).
	KindOrphanDeleted Kind = "orphan_deleted"
	// KindExpiredCleanedUp is Lookout deleting an Expired client secret from
	// Entra because a Team owner or an Organization admin asked it to (#400).
	// No one is emailed about it: an Expired email went out when it expired,
	// and this is the answer to it. It's recorded for the next digests only
	// (DigestOnly), with UnmanagedClientSecretData.
	KindExpiredCleanedUp Kind = "expired_cleaned_up"
	// KindExtraAddressAdded is the first notice to an extra address: a Team
	// owner or an Organization admin added it to a Team's email. It says
	// which groups of the Team's email it will get, and who can remove it,
	// by role, never by name. It goes to that address alone (Addresses),
	// at most once a day (package extraaddress).
	KindExtraAddressAdded Kind = "extra_address_added"
)

// digestOnlyKinds are the kinds no one is emailed about when they happen:
// they're recorded only for digests to list (Event.DigestOnly).
var digestOnlyKinds = map[Kind]bool{KindOrphanDeleted: true, KindExpiredCleanedUp: true}

// SubscribableKinds are the kinds a Subscription can choose: the events
// about an app registration's client secrets and Rotation bindings. Each
// also goes to the Subscribers whose Subscriptions match it (Subscribers).
// Events about connections, claim requests, Membership requests and
// Invitations go only to their own recipients.
var SubscribableKinds = []Kind{
	KindHeadsUp, KindRotated, KindRotationFailed, KindDeletionWarning, KindDeleted,
	KindBrokenBinding, KindDeletedInEntra, KindExpiryWarning, KindExpired,
}

// MaxAttempts is how many times the worker tries to deliver an event
// before it gives up on the recipients it couldn't reach. With River's
// backoff (attempt⁴ seconds), the last try is about four hours after the
// first.
const MaxAttempts = 10

// Delivery statuses.
const (
	StatusPending = "pending"
	// StatusSending means an attempt has claimed the delivery to send it.
	StatusSending = "sending"
	StatusSent    = "sent"
	StatusFailed  = "failed"
	// StatusUnknown means an attempt was interrupted while sending, so the
	// email may have been sent. It isn't sent again.
	StatusUnknown = "unknown"
)

// RetentionPeriod is how long events and their deliveries are kept.
const RetentionPeriod = 90 * 24 * time.Hour

// Test emails are limited to TestEmailLimit per TestEmailWindow for each
// Organization.
const (
	TestEmailLimit  = 5
	TestEmailWindow = time.Minute
)

// Event is a notification event to record.
type Event struct {
	Kind Kind
	// Addresses are recipients named explicitly, such as an Invitation's
	// address.
	Addresses []string
	// OrganizationAdmins sends it to every Organization admin, as they are
	// when it's delivered (OrganizationAdmins, the Resolver), and to
	// Organization admin email's extra addresses that get its group
	// (OrganizationAdminExtraAddresses). Its kind must be in a group of
	// Organization admin email (AdminGroupOf), or Record refuses it.
	OrganizationAdmins bool
	// TeamOwnersOf, if set, sends it to the Team owners of that Team, as
	// they are when it's delivered (TeamOwners).
	TeamOwnersOf *uuid.UUID
	// TeamMembersOf, if set, sends it to every Team member of that Team,
	// Team owners included, as they are when it's delivered (TeamMembers),
	// and to the Team's extra addresses that receive its group
	// (TeamExtraAddresses).
	TeamMembersOf *uuid.UUID
	// AppRegistrationID, if set, is the app registration the event is
	// about, and KeyIDs the client secrets, by key ID. Subscriptions match
	// an event by them, and by the app registration's Entra tenant,
	// claiming Team and display name, which Record reads in its
	// transaction.
	AppRegistrationID *uuid.UUID
	KeyIDs            []uuid.UUID
	// Data is what the email says: the Kind's data type, such as
	// InvitationData. It's stored as JSON, so it must never hold secrets.
	Data any
	// DigestOnly records the event for digests to list, and emails no one:
	// Record queues no delivery. Only digest-only kinds take it, and they
	// always do.
	DigestOnly bool
	// BulkActionID, if set, is the bulk action whose row this event is
	// about (bulk-actions.md §8.7). Record holds it: it queues no delivery
	// until the bulk action ends or is stopped, when SendHeld sends its held
	// events of one kind for the same recipients as one email.
	BulkActionID *uuid.UUID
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
	if e.DigestOnly || ev.Held {
		return ev.ID, nil
	}
	if _, err := r.jobs.InsertTx(ctx, tx, DeliverArgs{EventID: ev.ID}, nil); err != nil {
		return uuid.Nil, fmt.Errorf("queue the %s notification: %w", e.Kind, err)
	}
	return ev.ID, nil
}

// insertEvent writes e, held if it's a bulk action's (Event.BulkActionID)
// and someone is emailed about it.
func insertEvent(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, e Event) (dbq.NotificationEvent, error) {
	return insertEventAs(ctx, q, orgID, e, e.BulkActionID != nil && !e.DigestOnly)
}

// insertEventAs writes e, held or not.
func insertEventAs(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, e Event, held bool) (dbq.NotificationEvent, error) {
	if digestOnlyKinds[e.Kind] != e.DigestOnly {
		return dbq.NotificationEvent{}, fmt.Errorf("notification kind %q is digest-only if and only if Event.DigestOnly is set", e.Kind)
	}
	if _, ok := kinds[e.Kind]; !ok && !e.DigestOnly {
		return dbq.NotificationEvent{}, fmt.Errorf("notification kind %q has no templates", e.Kind)
	}
	if e.OrganizationAdmins && !e.DigestOnly && AdminGroupOf(e.Kind) == GroupNone {
		return dbq.NotificationEvent{}, fmt.Errorf("notification kind %q goes to Organization admins but is in no group of Organization admin email: add it to adminGroups (groups.go)", e.Kind)
	}
	data, err := json.Marshal(e.Data)
	if err != nil {
		return dbq.NotificationEvent{}, fmt.Errorf("encode the %s notification: %w", e.Kind, err)
	}
	addresses := e.Addresses
	if addresses == nil {
		addresses = []string{}
	}
	keyIDs := e.KeyIDs
	if keyIDs == nil {
		keyIDs = []uuid.UUID{}
	}
	ev, err := q.InsertNotificationEvent(ctx, dbq.InsertNotificationEventParams{
		OrganizationID:       orgID,
		Kind:                 string(e.Kind),
		Addresses:            addresses,
		Data:                 data,
		ToOrganizationAdmins: e.OrganizationAdmins,
		ToTeamOwnersOf:       e.TeamOwnersOf,
		ToTeamMembersOf:      e.TeamMembersOf,
		AppRegistrationID:    e.AppRegistrationID,
		KeyIds:               keyIDs,
		BulkActionID:         e.BulkActionID,
		Held:                 held,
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

// Delivery timing. A job's timeout, at which River ends its context, then
// what it records after that, each write within RecordTimeout (at most two:
// the delivery in flight, and clearing the Mail connection's unreadable
// mark), and rescue.Margin, fit within worker.RescueStuckJobsAfter, so that
// River doesn't rescue a delivery that's still recording.
const (
	// JobTimeout is a delivery job's timeout: River's default, written out
	// so that the rescue window can be checked against it.
	JobTimeout = river.JobTimeoutDefault
	// RecordTimeout bounds each write of what came of a delivery, which is
	// made even once the delivery's context has ended.
	RecordTimeout = time.Minute
)

// Timeout implements river.Worker (JobTimeout).
func (w *Worker) Timeout(*river.Job[DeliverArgs]) time.Duration { return JobTimeout }

// Work implements river.Worker. On its last attempt it gives up on the
// recipients it can't reach, rather than leaving them pending.
func (w *Worker) Work(ctx context.Context, job *river.Job[DeliverArgs]) error {
	return w.Deliverer.Deliver(ctx, job.Args.EventID, job.Attempt >= job.MaxAttempts)
}

// Service is the part of the pipeline the HTTP API uses: the delivery log
// and the Mail connection's test email.
type Service struct {
	pool      *pgxpool.Pool
	q         *dbq.Queries
	deliverer *Deliverer
	conns     Connections
	// TestEmailTimeout bounds sending a test email, including getting a
	// token for it, which an Organization admin waits on: by default
	// azure.RequestTimeout. Tests shorten it.
	TestEmailTimeout time.Duration
}

// NewService returns a Service.
func NewService(pool *pgxpool.Pool, deliverer *Deliverer, conns Connections) *Service {
	return &Service{pool: pool, q: dbq.New(pool), deliverer: deliverer, conns: conns, TestEmailTimeout: azure.RequestTimeout}
}

// Bounds on listing deliveries, as every paged list has them
// (lists-at-scale.md §4.2).
const (
	// DefaultDeliveryLimit is how many deliveries the API lists when the
	// request doesn't say.
	DefaultDeliveryLimit = 25
	// MaxDeliveryLimit is the most deliveries ListDeliveries returns at
	// once.
	MaxDeliveryLimit = 100
)

// ErrInvalidDeliveryLimit means a DeliveryFilter's Limit is out of bounds.
var ErrInvalidDeliveryLimit = fmt.Errorf("limit must be between 1 and %d", MaxDeliveryLimit)

// ErrInvalidDeliveryCursor means a DeliveryFilter's After isn't a cursor
// ListDeliveries gave out.
var ErrInvalidDeliveryCursor = errors.New("invalid delivery cursor")

// DeliveryFilter is which page of the delivery log ListDeliveries returns.
type DeliveryFilter struct {
	// Limit is the most deliveries to return, from 1 to MaxDeliveryLimit.
	Limit int
	// After is the Next of the page before, or "" for the newest.
	After string
}

// DeliveryList is one page of the delivery log.
type DeliveryList struct {
	Deliveries []dbq.ListDeliveriesRow
	// Total is how many deliveries the Organization has, on every page.
	Total int
	// Next is the cursor for the next page, or "" on the last one.
	Next string
}

// deliveryCursor is where a page of the delivery log ends: the last
// delivery's time and ID.
type deliveryCursor struct {
	At time.Time `json:"a"`
	ID uuid.UUID `json:"i"`
}

func (c deliveryCursor) encode() string { return cursor.Encode(c) }

// decodeDeliveryCursor reads s, a cursor encode gave out. It reports false
// for anything else.
func decodeDeliveryCursor(s string) (deliveryCursor, bool) {
	return cursor.Decode(s, func(c deliveryCursor) bool { return c.ID != uuid.Nil && !c.At.IsZero() })
}

// ListDeliveries returns a page of the Organization's deliveries, newest
// first, as long as RetentionPeriod keeps them, with how many there are.
// Only Organization admins can read them: anyone else gets
// tenancy.ErrForbidden, before f is looked at. It returns
// ErrInvalidDeliveryLimit for a limit out of bounds, and
// ErrInvalidDeliveryCursor for an After it didn't give out.
func (s *Service) ListDeliveries(ctx context.Context, m tenancy.Membership, f DeliveryFilter) (DeliveryList, error) {
	if !m.IsAdmin() {
		return DeliveryList{}, tenancy.ErrForbidden
	}
	if f.Limit < 1 || f.Limit > MaxDeliveryLimit {
		return DeliveryList{}, ErrInvalidDeliveryLimit
	}
	// The page, and one more, which says whether there's a next page.
	size := int32(f.Limit) + 1
	var after *deliveryCursor
	if f.After != "" {
		c, ok := decodeDeliveryCursor(f.After)
		if !ok {
			return DeliveryList{}, ErrInvalidDeliveryCursor
		}
		after = &c
	}
	var out DeliveryList
	// One snapshot, so the total and the page agree.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		total, err := q.CountDeliveries(ctx, m.OrgID)
		if err != nil {
			return fmt.Errorf("count deliveries: %w", err)
		}
		out.Total = int(total)
		if after == nil {
			out.Deliveries, err = q.ListDeliveries(ctx, dbq.ListDeliveriesParams{OrganizationID: m.OrgID, PageSize: size})
		} else {
			var rows []dbq.ListDeliveriesAfterRow
			rows, err = q.ListDeliveriesAfter(ctx, dbq.ListDeliveriesAfterParams{
				OrganizationID: m.OrgID, AfterAt: after.At, AfterID: after.ID, PageSize: size,
			})
			out.Deliveries = make([]dbq.ListDeliveriesRow, len(rows))
			for i, r := range rows {
				out.Deliveries[i] = dbq.ListDeliveriesRow(r)
			}
		}
		if err != nil {
			return fmt.Errorf("list deliveries: %w", err)
		}
		if len(out.Deliveries) > f.Limit {
			out.Deliveries = out.Deliveries[:f.Limit]
			last := out.Deliveries[len(out.Deliveries)-1]
			out.Next = deliveryCursor{At: last.CreatedAt, ID: last.ID}.encode()
		}
		return nil
	})
	if err != nil {
		return DeliveryList{}, err
	}
	return out, nil
}

// Errors from SendTestEmail.
var (
	// ErrInvalidAddress means an address isn't one email address.
	ErrInvalidAddress = errors.New("invalid email address")
	// ErrTestEmailRateLimited means the Organization has sent
	// TestEmailLimit test emails in the last TestEmailWindow.
	ErrTestEmailRateLimited = errors.New("too many test emails")
)

// SendTestEmail sends a test email through the Organization's Mail
// connection to the address to, now rather than through the worker, so
// the Organization admin sees at once whether it works. It records the
// attempt like any other delivery and returns it. Only Organization admins
// can, and only TestEmailLimit times per TestEmailWindow for each
// Organization (ErrTestEmailRateLimited). It fails with
// mailconn.ErrNotConfigured if there's no Mail connection.
func (s *Service) SendTestEmail(ctx context.Context, m tenancy.Membership, sentBy, to string) (dbq.GetEventDeliveryRow, error) {
	if !m.IsAdmin() {
		return dbq.GetEventDeliveryRow{}, tenancy.ErrForbidden
	}
	addr, err := mail.ParseAddress(to)
	if err != nil {
		return dbq.GetEventDeliveryRow{}, ErrInvalidAddress
	}
	conn, err := s.conns.Credentials(ctx, m.OrgID)
	if err != nil && !errors.Is(err, secretbox.ErrOpen) {
		// No Mail connection, or it can't be read. A client secret that
		// can't be decrypted is recorded as a failed delivery instead.
		return dbq.GetEventDeliveryRow{}, err
	}
	// It tests the client secret the Mail connection has now, not the previous
	// one that other emails may go out with for a while.
	conn.CurrentSecretOnly = true
	creds := &credentials{conn: conn, err: err, timeout: s.TestEmailTimeout}

	var ev dbq.NotificationEvent
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		// Serialize test emails per Organization, so the count holds.
		if _, err := q.LockOrganization(ctx, m.OrgID); err != nil {
			return fmt.Errorf("lock Organization: %w", err)
		}
		n, err := q.CountRecentEvents(ctx, dbq.CountRecentEventsParams{
			OrganizationID: m.OrgID, Kind: string(KindMailConnectionTest), WindowSecs: int32(TestEmailWindow / time.Second),
		})
		if err != nil {
			return fmt.Errorf("count recent test emails: %w", err)
		}
		if n >= TestEmailLimit {
			return ErrTestEmailRateLimited
		}
		data := TestData{OrganizationName: m.Name, SentBy: sentBy}
		if base := s.deliverer.PublicBaseURL; base != "" {
			data.SettingsURL = base + "/o/" + m.Slug + "/email"
		}
		ev, err = insertEvent(ctx, q, m.OrgID, Event{
			Kind:      KindMailConnectionTest,
			Addresses: []string{addr},
			Data:      data,
		})
		return err
	})
	if err != nil {
		return dbq.GetEventDeliveryRow{}, err
	}
	if err := s.deliverer.deliver(ctx, ev.ID, true, creds); err != nil {
		return dbq.GetEventDeliveryRow{}, err
	}
	row, err := s.q.GetEventDelivery(ctx, dbq.GetEventDeliveryParams{OrganizationID: m.OrgID, EventID: ev.ID})
	if err != nil {
		return dbq.GetEventDeliveryRow{}, fmt.Errorf("read the test email's delivery: %w", err)
	}
	return row, nil
}

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(s.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// MarkStaleClaims marks every delivery claimed more than InterruptedAfter
// ago, and still sending, as unknown: whatever claimed it was interrupted.
// It returns how many it marked.
func MarkStaleClaims(ctx context.Context, q *dbq.Queries) (int64, error) {
	n, err := q.MarkStaleClaimsUnknown(ctx, int32(InterruptedAfter/time.Second))
	if err != nil {
		return 0, fmt.Errorf("mark interrupted deliveries unknown: %w", err)
	}
	return n, nil
}

// Purge deletes the events recorded more than RetentionPeriod ago, and
// their deliveries, and returns how many events it deleted.
func Purge(ctx context.Context, q *dbq.Queries, now time.Time) (int64, error) {
	n, err := q.DeleteOldNotificationEvents(ctx, now.Add(-RetentionPeriod))
	if err != nil {
		return 0, fmt.Errorf("delete old notification events: %w", err)
	}
	return n, nil
}

// discardLogger is used when none is given.
var discardLogger = slog.New(slog.DiscardHandler)
