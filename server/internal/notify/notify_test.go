package notify_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertest"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mailconn"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// canary stands in for a Mail connection's client secret. It must never
// reach a log, an event, a delivery or a job.
const canary = "canary-0d6c1f-mail-connection-client-secret"

// env is one Organization, with an Organization admin, in a fresh
// database, and the pipeline around it.
type env struct {
	t       *testing.T
	pool    *pgxpool.Pool
	admin   tenancy.Membership
	box     *secretbox.Keyring
	conns   *mailconn.Service
	mailer  *mail.Fake
	logs    *bytes.Buffer
	log     *slog.Logger
	jobs    *river.Client[pgx.Tx]
	records *notify.Recorder
}

// Each test's database is a copy of one that was migrated once.
func TestMain(m *testing.M) { dbtest.Main(m) }

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := t.Context()
	var accountID, orgID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'Avery Operator') RETURNING id`).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name, created_by) VALUES ('contoso', 'Contoso', $1) RETURNING id`, accountID).Scan(&orgID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO organization_members (organization_id, account_id, role) VALUES ($1, $2, 'admin')`, orgID, accountID); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, secretbox.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	box, err := secretbox.Parse(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := river.NewClient(riverpgxv5.New(pool), &river.Config{})
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	e := &env{
		t:       t,
		pool:    pool,
		admin:   tenancy.Membership{AccountID: accountID, OrgID: orgID, Slug: "contoso", Name: "Contoso", Role: tenancy.RoleAdmin},
		box:     box,
		conns:   mailconn.New(pool, box),
		mailer:  &mail.Fake{},
		logs:    &logs,
		log:     logging.New(&logs, slog.LevelDebug),
		jobs:    jobs,
		records: notify.NewRecorder(jobs),
	}
	// The master key is logged as a test that redaction catches it.
	e.log.Debug("master key", "masterKey", base64.StdEncoding.EncodeToString(key), "box", box)
	t.Cleanup(func() { e.checkNoSecrets(base64.StdEncoding.EncodeToString(key)) })
	return e
}

func (e *env) setMailConnection() {
	e.t.Helper()
	_, err := e.conns.Set(e.t.Context(), e.admin, mailconn.Settings{
		TenantID:      uuid.MustParse("11111111-1111-4111-8111-111111111111"),
		ClientID:      uuid.MustParse("22222222-2222-4222-8222-222222222222"),
		SenderMailbox: "lookout@contoso.example",
		ClientSecret:  logging.Secret(canary),
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) deliverer(resolvers ...notify.Resolver) *notify.Deliverer {
	return notify.NewDeliverer(e.pool, e.conns, e.mailer, e.log, resolvers...)
}

// record records an event in its own committed transaction.
func (e *env) record(ev notify.Event) uuid.UUID {
	e.t.Helper()
	ctx := e.t.Context()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	id, err := e.records.Record(ctx, tx, e.admin.OrgID, ev)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		e.t.Fatal(err)
	}
	return id
}

type delivery struct {
	Recipient, Status, Subject string
	Attempts                   int
	LastError                  *string
}

func (e *env) deliveries(eventID uuid.UUID) []delivery {
	e.t.Helper()
	rows, err := e.pool.Query(e.t.Context(), `SELECT recipient, status, subject, attempts, last_error
		FROM notification_deliveries WHERE event_id = $1 ORDER BY created_at, id`, eventID)
	if err != nil {
		e.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[delivery])
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// checkNoSecrets fails the test if the client secret or the master key
// reached the log, or the client secret reached any table but
// mail_connections, where it's encrypted.
func (e *env) checkNoSecrets(masterKey string) {
	e.t.Helper()
	for _, s := range []string{canary, masterKey} {
		if strings.Contains(e.logs.String(), s) {
			e.t.Errorf("a secret reached the log:\n%s", e.logs.String())
		}
	}
	var leaks int
	err := e.pool.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM notification_events WHERE data::text LIKE '%' || $1 || '%' OR array_to_string(addresses, ',') LIKE '%' || $1 || '%')
		+ (SELECT count(*) FROM notification_deliveries WHERE coalesce(last_error, '') LIKE '%' || $1 || '%')
		+ (SELECT count(*) FROM river_job WHERE args::text LIKE '%' || $1 || '%' OR array_to_string(errors, ',') LIKE '%' || $1 || '%')
		+ (SELECT count(*) FROM audit_entries WHERE details::text LIKE '%' || $1 || '%')
		+ (SELECT count(*) FROM mail_connections WHERE position(convert_to($1, 'UTF8') IN client_secret_ciphertext) > 0)`, canary).Scan(&leaks)
	if err != nil {
		e.t.Errorf("check for leaked secrets: %v", err)
	}
	if leaks > 0 {
		e.t.Errorf("the client secret is stored in plain text in %d rows", leaks)
	}
}

// sameAccount resolves the event's addresses again, in another case and
// with an Account, as a second recipient path would.
type sameAccount struct{ id uuid.UUID }

func (s sameAccount) Resolve(_ context.Context, ev dbq.NotificationEvent) ([]notify.Recipient, error) {
	var out []notify.Recipient
	for _, a := range ev.Addresses {
		out = append(out, notify.Recipient{Address: strings.ToUpper(a), AccountID: &s.id})
	}
	// The same Account at another address is still the same person.
	out = append(out, notify.Recipient{Address: "dana.alias@fabrikam.example", AccountID: &s.id})
	return out, nil
}

func TestOneEmailPerPersonPerEvent(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	id := e.record(notify.Event{
		Kind:      notify.KindMailConnectionTest,
		Addresses: []string{"dana@fabrikam.example", "Dana@Fabrikam.example"},
		Data:      notify.TestData{OrganizationName: "Contoso", SentBy: "Avery"},
	})
	d := e.deliverer(notify.ExplicitAddresses{}, sameAccount{id: uuid.New()})
	for range 2 {
		if err := d.Deliver(t.Context(), id, false); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}
	sent := e.mailer.Sent()
	if len(sent) != 1 || sent[0].Message.To != "dana@fabrikam.example" {
		t.Fatalf("sent %+v, want one email to dana@fabrikam.example", sent)
	}
	if got := e.deliveries(id); len(got) != 1 || got[0].Status != notify.StatusSent || got[0].Attempts != 1 {
		t.Errorf("deliveries = %+v", got)
	}
}

// TestDeliveredEmailCarriesTheMarkAndHeaders: what the Deliverer sends has
// the brand mark as an inline part, From's display name and the headers
// that stop automatic replies.
func TestDeliveredEmailCarriesTheMarkAndHeaders(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	id := e.record(notify.Event{
		Kind:      notify.KindMailConnectionTest,
		Addresses: []string{"dana@fabrikam.example"},
		Data:      notify.TestData{OrganizationName: "Contoso", SentBy: "Avery"},
	})
	if err := e.deliverer(notify.ExplicitAddresses{}).Deliver(t.Context(), id, false); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	sent := e.mailer.Sent()
	if len(sent) != 1 {
		t.Fatalf("sent %d emails, want 1", len(sent))
	}
	if in := sent[0].Message.Inline; len(in) != 1 || in[0].ContentID != "lookout-mark" || in[0].ContentType != "image/png" || len(in[0].Data) == 0 {
		t.Errorf("inline parts = %+v, want the mark", in)
	}
	raw := string(sent[0].MIME)
	for _, want := range []string{
		`From: "Lookout" <`, "Auto-Submitted: auto-generated\r\n", "X-Auto-Response-Suppress: OOF, AutoReply\r\n",
		"Content-Type: multipart/related;", "Content-ID: <lookout-mark>\r\n", `src=3D"cid:lookout-mark"`,
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("the sent message lacks %q", want)
		}
	}
}

func TestDedupe(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	got := notify.Dedupe([]notify.Recipient{
		{Address: "x@contoso.example"},
		{Address: "X@CONTOSO.EXAMPLE"},
		{Address: "y@contoso.example", AccountID: &a},
		{Address: "z@contoso.example", AccountID: &a},
		{Address: "x@contoso.example", AccountID: &b},
		{Address: "w@contoso.example", AccountID: &b},
		{Address: " "},
	})
	var addrs []string
	for _, r := range got {
		addrs = append(addrs, r.Address)
	}
	if strings.Join(addrs, ",") != "x@contoso.example,y@contoso.example" {
		t.Errorf("Dedupe = %v; want x (also w, through Account b) and y (also z)", addrs)
	}

	// The link between v and u comes last, through Account c.
	c := uuid.New()
	got = notify.Dedupe([]notify.Recipient{
		{Address: "u@contoso.example"},
		{Address: "v@contoso.example", AccountID: &c},
		{Address: "U@contoso.example", AccountID: &c},
	})
	if len(got) != 1 || got[0].Address != "u@contoso.example" {
		t.Errorf("Dedupe = %+v, want only u", got)
	}
}

func TestRecordIsPartOfTheCallersTransaction(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	ev := notify.Event{Kind: notify.KindMailConnectionTest, Addresses: []string{"dana@fabrikam.example"}, Data: notify.TestData{}}

	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id, err := e.records.Record(ctx, tx, e.admin.OrgID, ev)
	if err != nil {
		t.Fatal(err)
	}
	rivertest.RequireInsertedTx[*riverpgxv5.Driver](ctx, t, tx, notify.DeliverArgs{EventID: id}, &rivertest.RequireInsertedOpts{MaxAttempts: notify.MaxAttempts})
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var events, jobs int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM notification_events), (SELECT count(*) FROM river_job)`).Scan(&events, &jobs); err != nil {
		t.Fatal(err)
	}
	if events != 0 || jobs != 0 {
		t.Errorf("after rollback: %d events, %d jobs; want none", events, jobs)
	}

	id = e.record(ev)
	rivertest.RequireInserted(ctx, t, riverpgxv5.New(e.pool), notify.DeliverArgs{EventID: id}, nil)

	if _, err := e.records.Record(ctx, nil, e.admin.OrgID, notify.Event{Kind: "unknown"}); err == nil {
		t.Error("Record accepted a kind with no templates")
	}
}

func TestWithoutAMailConnectionDeliveriesFailAtOnce(t *testing.T) {
	e := newEnv(t)
	id := e.record(notify.Event{Kind: notify.KindMailConnectionTest, Addresses: []string{"dana@fabrikam.example"}, Data: notify.TestData{}})
	if err := e.deliverer().Deliver(t.Context(), id, false); err != nil {
		t.Fatalf("Deliver = %v, want no retry", err)
	}
	got := e.deliveries(id)
	if len(got) != 1 || got[0].Status != notify.StatusFailed || got[0].LastError == nil || !strings.Contains(*got[0].LastError, "no Mail connection") {
		t.Errorf("deliveries = %+v", got)
	}
	if len(e.mailer.Sent()) != 0 {
		t.Error("sent without a Mail connection")
	}
}

func TestTransientFailuresRetryThenGiveUp(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	e.mailer.SetFail(func(mail.Connection, mail.Message) error { return errors.New("Graph answered HTTP 503") })
	id := e.record(notify.Event{Kind: notify.KindMailConnectionTest, Addresses: []string{"dana@fabrikam.example"}, Data: notify.TestData{}})
	d := e.deliverer()

	if err := d.Deliver(t.Context(), id, false); !errors.Is(err, notify.ErrRetry) {
		t.Fatalf("Deliver = %v, want ErrRetry", err)
	}
	if got := e.deliveries(id); got[0].Status != notify.StatusPending || got[0].Attempts != 1 || *got[0].LastError != "Graph answered HTTP 503" {
		t.Errorf("after one failure: %+v", got)
	}
	if err := d.Deliver(t.Context(), id, true); err != nil {
		t.Fatalf("final Deliver = %v, want it to give up quietly", err)
	}
	if got := e.deliveries(id); got[0].Status != notify.StatusFailed || got[0].Attempts != 2 {
		t.Errorf("after the last attempt: %+v", got)
	}

	// A given-up delivery isn't retried, even once mail works again.
	e.mailer.SetFail(nil)
	if err := d.Deliver(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	if len(e.mailer.Sent()) != 0 {
		t.Error("a failed delivery was sent later")
	}
}

func TestTransientFailureThenSuccess(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	calls := 0
	e.mailer.SetFail(func(mail.Connection, mail.Message) error {
		calls++
		if calls == 1 {
			return errors.New("connection reset")
		}
		return nil
	})
	id := e.record(notify.Event{Kind: notify.KindMailConnectionTest, Addresses: []string{"dana@fabrikam.example", "erin@contoso.example"}, Data: notify.TestData{}})
	d := e.deliverer()
	if err := d.Deliver(t.Context(), id, false); !errors.Is(err, notify.ErrRetry) {
		t.Fatalf("Deliver = %v, want ErrRetry", err)
	}
	if err := d.Deliver(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	if n := len(e.mailer.Sent()); n != 2 {
		t.Errorf("sent %d emails, want one each", n)
	}
	for _, dl := range e.deliveries(id) {
		if dl.Status != notify.StatusSent || dl.LastError != nil {
			t.Errorf("delivery = %+v", dl)
		}
	}
}

func TestPermanentFailuresAreNotRetried(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	e.mailer.SetFail(func(mail.Connection, mail.Message) error {
		return mail.Permanent(errors.New("sendMail answered HTTP 403 (ErrorAccessDenied)"))
	})
	id := e.record(notify.Event{Kind: notify.KindMailConnectionTest, Addresses: []string{"dana@fabrikam.example"}, Data: notify.TestData{}})
	if err := e.deliverer().Deliver(t.Context(), id, false); err != nil {
		t.Fatalf("Deliver = %v, want no retry", err)
	}
	if got := e.deliveries(id); got[0].Status != notify.StatusFailed || !strings.Contains(*got[0].LastError, "403") {
		t.Errorf("deliveries = %+v", got)
	}
}

func TestInvitationEmail(t *testing.T) {
	e := newEnv(t)
	e.setMailConnection()
	expires := time.Date(2026, 11, 29, 9, 30, 0, 0, time.UTC)
	ctx := t.Context()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	im := notify.InvitationMailer{Recorder: e.records, PublicBaseURL: "https://lookout.contoso.example"}
	err = im.SendInvitation(ctx, tx, tenancy.InvitationEmail{
		InvitationID: uuid.New(), OrganizationID: e.admin.OrgID, OrganizationName: "Contoso <Labs>",
		To: "dana@fabrikam.example", Role: tenancy.RoleAdmin, InvitedBy: "Avery Operator", ExpiresAt: expires,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM notification_events WHERE kind = 'invitation'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := e.deliverer().Deliver(ctx, id, false); err != nil {
		t.Fatal(err)
	}
	sent := e.mailer.Sent()
	if len(sent) != 1 {
		t.Fatalf("sent %d emails", len(sent))
	}
	m := sent[0].Message
	if m.To != "dana@fabrikam.example" || m.Subject != "You're invited to join Contoso <Labs> on Lookout" {
		t.Errorf("To %q, Subject %q", m.To, m.Subject)
	}
	for _, want := range []string{"Avery Operator invited you to join Contoso <Labs>", "https://lookout.contoso.example/account", "Organization admin", "29 Nov 2026, 09:30 UTC"} {
		if !strings.Contains(strings.Join(strings.Fields(m.Text), " "), want) {
			t.Errorf("text lacks %q:\n%s", want, m.Text)
		}
	}
	for _, want := range []string{`href="https://lookout.contoso.example/account"`, "Contoso &lt;Labs&gt;", "Organization admin", "29 Nov 2026, 09:30 UTC"} {
		if !strings.Contains(m.HTML, want) {
			t.Errorf("HTML lacks %q:\n%s", want, m.HTML)
		}
	}
	if strings.Contains(m.HTML, "<Labs>") {
		t.Error("the HTML doesn't escape the Organization name")
	}
	if sent[0].Connection.Sender != "lookout@contoso.example" || sent[0].Connection.ClientSecret.Reveal() != canary {
		t.Errorf("sent through %+v, want the Mail connection with its decrypted client secret", sent[0].Connection)
	}
}

func TestSendTestEmail(t *testing.T) {
	e := newEnv(t)
	deliverer := e.deliverer()
	deliverer.PublicBaseURL = "https://lookout.contoso.example"
	svc := notify.NewService(e.pool, deliverer, e.conns)
	ctx := t.Context()
	if _, err := svc.SendTestEmail(ctx, e.admin, "Avery Operator", "avery@contoso.example"); !errors.Is(err, mailconn.ErrNotConfigured) {
		t.Errorf("without a Mail connection: %v, want ErrNotConfigured", err)
	}
	e.setMailConnection()
	if _, err := svc.SendTestEmail(ctx, e.admin, "Avery", "not an address"); !errors.Is(err, notify.ErrInvalidAddress) {
		t.Errorf("bad address: %v", err)
	}
	member := e.admin
	member.Role = tenancy.RoleMember
	if _, err := svc.SendTestEmail(ctx, member, "Blake", "blake@contoso.example"); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("as a member: %v", err)
	}

	dl, err := svc.SendTestEmail(ctx, e.admin, "Avery Operator", "avery@contoso.example")
	if err != nil {
		t.Fatal(err)
	}
	if dl.Status != notify.StatusSent || dl.Recipient != "avery@contoso.example" || dl.EventKind != string(notify.KindMailConnectionTest) || dl.Subject != "Lookout test email for Contoso" {
		t.Errorf("delivery = %+v", dl)
	}
	// Its button opens the Mail connection's page. Its recipient may not be
	// a member, so its footer's "Manage your notifications" opens the
	// Account page rather than the Organization's.
	settings := `href="https://lookout.contoso.example/o/` + e.admin.Slug + `/email"`
	manage := `href="https://lookout.contoso.example/account#notifications"`
	if sent := e.mailer.Sent(); len(sent) != 1 || !strings.Contains(sent[0].Message.HTML, settings) {
		t.Errorf("the test email doesn't link to the Mail connection's page, %s: %+v", settings, sent)
	} else if !strings.Contains(sent[0].Message.HTML, manage) {
		t.Errorf("the test email's footer doesn't link to the Account page, %s:\n%s", manage, sent[0].Message.HTML)
	}

	// A failure comes back at once, recorded, and isn't retried.
	e.mailer.SetFail(func(mail.Connection, mail.Message) error { return errors.New("Graph answered HTTP 503") })
	dl, err = svc.SendTestEmail(ctx, e.admin, "Avery Operator", "avery@contoso.example")
	if err != nil {
		t.Fatal(err)
	}
	if dl.Status != notify.StatusFailed || dl.LastError == nil || *dl.LastError != "Graph answered HTTP 503" {
		t.Errorf("failed delivery = %+v", dl)
	}

	recent, err := svc.ListDeliveries(ctx, e.admin, notify.DeliveryFilter{Limit: notify.DefaultDeliveryLimit})
	if err != nil {
		t.Fatal(err)
	}
	if len(recent.Deliveries) != 2 || recent.Total != 2 || recent.Next != "" ||
		recent.Deliveries[0].Status != notify.StatusFailed || recent.Deliveries[1].Status != notify.StatusSent {
		t.Errorf("recent deliveries = %+v", recent)
	}
	if _, err := svc.ListDeliveries(ctx, member, notify.DeliveryFilter{Limit: notify.DefaultDeliveryLimit}); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("a member read the deliveries: %v", err)
	}
}
