package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/lifecycle"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

const day = 24 * time.Hour

// testClock is a controllable clock that the rotator and the scheduler of
// scheduled notification events share.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

// useClock drives the rotator and the scheduler from a testClock that
// starts now, until the test ends.
func (h *harness) useClock() *testClock {
	h.t.Helper()
	c := &testClock{now: time.Now()}
	h.rotator.Now, h.lifecycle.Now = c.Now, c.Now
	h.t.Cleanup(func() { h.rotator.Now, h.lifecycle.Now = time.Now, time.Now })
	return c
}

// restarted is a fresh Scheduler on c, as a restarted or second worker
// builds it: nothing carries over in memory.
func (h *harness) restarted(c *testClock) *lifecycle.Scheduler {
	s := lifecycle.New(h.pool, h.recorder, h.base, nil)
	s.Now = c.Now
	return s
}

// fire runs s, as the worker's periodic job does, and returns how many
// events it fired.
func (h *harness) fire(s *lifecycle.Scheduler) int {
	h.t.Helper()
	n, err := s.Run(h.t.Context())
	if err != nil {
		h.t.Fatalf("run the scheduler: %v", err)
	}
	return n
}

// fireConcurrently runs n fresh Schedulers on c at once, as several
// workers would, and returns how many events they fired in all.
func (h *harness) fireConcurrently(c *testClock, n int) int {
	h.t.Helper()
	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	var errs []error
	for range n {
		wg.Go(func() {
			fired, err := h.restarted(c).Run(h.t.Context())
			mu.Lock()
			defer mu.Unlock()
			total += fired
			if err != nil {
				errs = append(errs, err)
			}
		})
	}
	wg.Wait()
	if len(errs) > 0 {
		h.t.Fatalf("concurrent schedulers: %v", errs)
	}
	return total
}

// occurrences are the scheduled events that have fired about a client
// secret, as "kind:offset", sorted.
func (h *harness) occurrences(keyID uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT kind || ':' || offset_days FROM lifecycle_occurrences WHERE key_id = $1 ORDER BY 1`, keyID)
	if err != nil {
		h.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

// eventsAbout counts the notification events of kind about a client
// secret.
func (h *harness) eventsAbout(kind notify.Kind, keyID uuid.UUID) int {
	h.t.Helper()
	return h.count(`SELECT count(*) FROM notification_events WHERE kind = $1 AND data->>'keyId' = $2`, string(kind), keyID.String())
}

// mailSince delivers every queued event and returns the emails sent since
// the first `from`, whose subject starts with prefix.
func (h *harness) mailSince(from int, prefix string) []mail.Message {
	h.t.Helper()
	h.deliverAll()
	var out []mail.Message
	for _, s := range h.mail.Sent()[from:] {
		if strings.HasPrefix(s.Message.Subject, prefix) {
			out = append(out, s.Message)
		}
	}
	return out
}

// recipients are the addresses messages went to, lowercased and sorted.
func recipients(msgs []mail.Message) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, strings.ToLower(m.To))
	}
	slices.Sort(out)
	return out
}

// wantMentions checks that an email's text and HTML both say each of want.
func wantMentions(t *testing.T, m mail.Message, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(flatText(m.Text), w) || !strings.Contains(m.HTML, w) {
			t.Errorf("%q doesn't mention %q:\n%s", m.Subject, w, m.Text)
		}
	}
}

// flatText is an email's text part with its line breaks and runs of
// spaces as single spaces: the text part wraps its paragraphs, so a phrase
// may span two lines.
func flatText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// TestLifecycleEventsOfABinding walks one Rotation binding through its
// lifecycle by a controllable clock: Heads-up, Rotated, Deletion warning
// and Deleted. Each event fires once, at the right time, to the Team's
// members and the binding's extra recipients, but not the app registration
// default's, which only pre-fill new bindings. Nothing fires twice when the
// scheduler runs again, restarts, or runs on several workers at once.
func TestLifecycleEventsOfABinding(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.hr.Id)+"/rotation-default", api.SetAppRegistrationDefaultRequest{
		ExtraRecipients: &api.ExtraRecipients{"platform@contoso.example", "ONCALL@contoso.example"},
	}), http.StatusOK)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		AdoptCurrentValue: new(true), ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	cur := b.CurrentClientSecret
	key, end := cur.KeyId, *cur.EndAt
	clock := h.useClock()
	everyone := []string{"blake@contoso.example", "dana@fabrikam.example", "oncall@contoso.example"}
	// Each email is about the binding, so its button opens the binding's
	// page.
	bindingURL := h.base + "/o/contoso/app-registrations/" + o.hr.Id.String() + "/bindings/" + b.Id.String()

	// A day before the heads-up offset (40 days before expiry): nothing.
	clock.Set(end.Add(-41 * day))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); len(got) != 0 {
		t.Fatalf("before the heads-up offset: %v", got)
	}

	// Heads-up, once, however often and wherever the scheduler runs.
	clock.Set(end.Add(-40*day + time.Hour))
	sent := len(h.mail.Sent())
	h.fire(h.lifecycle)
	h.fire(h.lifecycle)
	h.fire(h.restarted(clock))
	h.fireConcurrently(clock, 3)
	if got := h.occurrences(key); !slices.Equal(got, []string{"heads_up:40"}) {
		t.Fatalf("after the heads-up offset: %v", got)
	}
	if n := h.eventsAbout(notify.KindHeadsUp, key); n != 1 {
		t.Errorf("%d Heads-up events", n)
	}
	headsUp := h.mailSince(sent, "Heads-up: a client secret of Contoso HR Portal")
	if got := recipients(headsUp); !slices.Equal(got, everyone) {
		t.Fatalf("Heads-up went to %v, want %v", got, everyone)
	}
	m := headsUp[0]
	rotatesOn := end.Add(-30 * day).UTC()
	if !strings.HasSuffix(m.Subject, "rotates on "+rotatesOn.Format("2 Jan 2006")) {
		t.Errorf("Heads-up subject = %q", m.Subject)
	}
	wantMentions(t, m, "hr-portal", key.String(), *cur.Hint, "Open the Rotation binding", bindingURL, "contoso-hr-portal-client-secret",
		rotatesOn.Format("2 Jan 2006, 15:04 UTC"), end.UTC().Format("2 Jan 2006, 15:04 UTC"))

	// The rotation threshold (30 days) trips: Rotated, to the same people.
	clock.Set(end.Add(-30*day + time.Hour))
	sent = len(h.mail.Sent())
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("rotate: %s, %v", out, err)
	}
	rotated := h.mailSince(sent, "Rotated: Contoso HR Portal")
	if got := recipients(rotated); !slices.Equal(got, everyone) {
		t.Fatalf("Rotated went to %v, want %v", got, everyone)
	}
	wantMentions(t, rotated[0], "Open the Rotation binding", bindingURL)
	next := o.binding(o.hr.Id, b.Id).CurrentClientSecret.KeyId
	h.fire(h.lifecycle)
	if got := h.occurrences(next); len(got) != 0 {
		t.Errorf("the new current client secret, 180 days from expiry: %v", got)
	}
	if got := h.occurrences(key); !slices.Equal(got, []string{"heads_up:40"}) {
		t.Errorf("after rotating: %v", got)
	}

	// The deletion-warning offset (15 days) before the superseded client
	// secret expires: Deletion warning, once, even from several workers.
	clock.Set(end.Add(-15*day + time.Hour))
	sent = len(h.mail.Sent())
	h.fireConcurrently(clock, 4)
	h.fire(h.lifecycle)
	if got := h.occurrences(key); !slices.Equal(got, []string{"deletion_warning:15", "heads_up:40"}) {
		t.Fatalf("after the deletion-warning offset: %v", got)
	}
	if n := h.eventsAbout(notify.KindDeletionWarning, key); n != 1 {
		t.Errorf("%d Deletion warning events", n)
	}
	warning := h.mailSince(sent, "Deletion warning: a superseded client secret of Contoso HR Portal")
	if got := recipients(warning); !slices.Equal(got, everyone) {
		t.Fatalf("Deletion warning went to %v, want %v", got, everyone)
	}
	wantMentions(t, warning[0], "hr-portal", key.String(), *cur.Hint, "Open the Rotation binding", bindingURL, "cleanup deletes it",
		end.UTC().Format("2 Jan 2006, 15:04 UTC"))

	// It expires: cleanup deletes it, and Deleted goes out. Nothing more is
	// due about it: it was never unmanaged, so no Expired.
	clock.Set(end.Add(time.Hour))
	sent = len(h.mail.Sent())
	if res, err := h.rotator.Cleanup(t.Context(), b.Id); err != nil || res.Removed != 1 {
		t.Fatalf("cleanup: %+v, %v", res, err)
	}
	deleted := h.mailSince(sent, "Deleted: a superseded client secret of Contoso HR Portal")
	if got := recipients(deleted); !slices.Equal(got, everyone) {
		t.Fatalf("Deleted went to %v, want %v", got, everyone)
	}
	wantMentions(t, deleted[0], "Open the Rotation binding", bindingURL)
	h.fire(h.lifecycle)
	h.fire(h.restarted(clock))
	if got := h.occurrences(key); !slices.Equal(got, []string{"deletion_warning:15", "heads_up:40"}) {
		t.Errorf("after cleanup: %v", got)
	}

	// After it all, and a restart, each email went out exactly once.
	events := h.count(`SELECT count(*) FROM notification_events`)
	if n := h.fire(h.restarted(clock)); n != 0 {
		t.Errorf("a restarted worker fired %d more events", n)
	}
	if n := h.count(`SELECT count(*) FROM notification_events`); n != events {
		t.Errorf("%d events after the restart, want %d", n, events)
	}
	for _, subject := range []string{
		"Heads-up: a client secret of Contoso HR Portal", "Rotated: Contoso HR Portal",
		"Deletion warning: a superseded client secret of Contoso HR Portal", "Deleted: a superseded client secret of Contoso HR Portal",
	} {
		if got := recipients(h.mailSince(0, subject)); !slices.Equal(got, everyone) {
			t.Errorf("%q went to %v over the whole lifecycle, want %v once each", subject, got, everyone)
		}
	}

	// The purge forgets a client secret's occurrences only once Lookout no
	// longer mirrors it and they're older than the events' retention.
	mirrored := h.count(`SELECT count(*) FROM lifecycle_occurrences f WHERE EXISTS (
		SELECT 1 FROM client_secrets s WHERE s.app_registration_id = f.app_registration_id AND s.key_id = f.key_id)`)
	if n, err := lifecycle.Purge(t.Context(), dbqOf(h), clock.Now()); err != nil || n != 0 {
		t.Errorf("purge now: %d, %v", n, err)
	}
	if n, err := lifecycle.Purge(t.Context(), dbqOf(h), clock.Now().Add(notify.RetentionPeriod)); err != nil || n == 0 {
		t.Errorf("purge after the retention period: %d, %v", n, err)
	}
	if got := h.occurrences(key); len(got) != 0 {
		t.Errorf("the deleted client secret's occurrences after the purge: %v", got)
	}
	if n := h.count(`SELECT count(*) FROM lifecycle_occurrences`); n != mirrored {
		t.Errorf("%d occurrences left, want the %d of client secrets still mirrored", n, mirrored)
	}
}

// TestLifecycleEventsOfUnmanagedClientSecrets walks unmanaged client
// secrets through their Expiry warnings, at each Organization-default
// offset, and Expired, by a controllable clock. They go to the claiming
// Team's members, or, with no Subscribers (subscriptions_test.go), to
// nobody while the app registration is unclaimed, though the event is
// recorded. Nothing fires for offsets that passed long
// before Lookout first saw a client secret, a warning whose whole window
// the worker missed is skipped, and nothing fires twice.
func TestLifecycleEventsOfUnmanagedClientSecrets(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	clock := h.useClock()
	team := []string{"blake@contoso.example", "dana@fabrikam.example"}
	endOf := func(app api.AppRegistration, name string) time.Time {
		for _, s := range app.ClientSecrets {
			if s.DisplayName != nil && *s.DisplayName == name {
				return *s.EndAt
			}
		}
		t.Fatalf("%s has no client secret %q", app.DisplayName, name)
		return time.Time{}
	}
	// Build Pipeline is claimed by Payments: ci expires in 6 days and
	// ci-next in 90. Payroll API is unclaimed: payroll-prod expires in 20
	// days, and payroll-old expired 3 days ago.
	ci, ciNext := keyOf(t, o.build, "ci"), keyOf(t, o.build, "ci-next")
	prod, old := keyOf(t, o.payroll, "payroll-prod"), keyOf(t, o.payroll, "payroll-old")
	ciNextEnd := endOf(o.build, "ci-next")

	// Now: ci's 7-day offset, prod's 30-day one and old's expiry all passed
	// more than a day before Lookout first saw them, so nothing fires.
	h.fire(h.lifecycle)
	for name, key := range map[string]uuid.UUID{"ci": ci, "ci-next": ciNext, "payroll-prod": prod, "payroll-old": old} {
		if got := h.occurrences(key); len(got) != 0 {
			t.Errorf("%s fired at once: %v", name, got)
		}
	}

	// ci expires: Expired, to Payments' members. payroll-prod reaches its
	// 14-day offset: the event is recorded, but nobody receives it yet.
	clock.Set(endOf(o.build, "ci").Add(time.Hour))
	sent := len(h.mail.Sent())
	h.fire(h.lifecycle)
	if got := h.occurrences(ci); !slices.Equal(got, []string{"expired:0"}) {
		t.Errorf("ci after it expired: %v", got)
	}
	if got := h.occurrences(prod); !slices.Equal(got, []string{"expiry_warning:14"}) {
		t.Errorf("payroll-prod 14 days before it expires: %v", got)
	}
	expired := h.mailSince(sent, "Expired: a client secret of Contoso Build Pipeline")
	if got := recipients(expired); !slices.Equal(got, team) {
		t.Fatalf("Expired went to %v, want %v", got, team)
	}
	wantMentions(t, expired[0], "ci", ci.String(), h.base+"/o/contoso/app-registrations/"+o.build.Id.String(), "Payments",
		"never deletes unmanaged client secrets")
	if n := h.eventsAbout(notify.KindExpiryWarning, prod); n != 1 {
		t.Errorf("%d Expiry warning events about payroll-prod", n)
	}
	if got := h.mailSince(sent, "Expiry warning: a client secret of Contoso Payroll API"); len(got) != 0 {
		t.Errorf("an unclaimed app registration's Expiry warning went to %v", recipients(got))
	}

	// ci-next's Expiry warnings, at each offset, once each, to Payments'
	// members, whatever the workers do.
	for _, offset := range []int{30, 14, 7} {
		clock.Set(ciNextEnd.Add(-time.Duration(offset)*day + time.Hour))
		sent := len(h.mail.Sent())
		h.fire(h.lifecycle)
		h.fireConcurrently(clock, 3)
		h.fire(h.restarted(clock))
		warnings := h.mailSince(sent, "Expiry warning: a client secret of Contoso Build Pipeline")
		if got := recipients(warnings); !slices.Equal(got, team) {
			t.Fatalf("the %d-day Expiry warning went to %v, want %v", offset, got, team)
		}
		wantMentions(t, warnings[0], "ci-next", ciNext.String(), "unmanaged", ciNextEnd.UTC().Format("2 Jan 2006, 15:04 UTC"))
	}
	if n := h.eventsAbout(notify.KindExpiryWarning, ciNext); n != 3 {
		t.Errorf("%d Expiry warning events about ci-next, want 3", n)
	}

	// ci-next expires: Expired, once.
	clock.Set(ciNextEnd.Add(time.Hour))
	sent = len(h.mail.Sent())
	h.fireConcurrently(clock, 3)
	if got := recipients(h.mailSince(sent, "Expired: a client secret of Contoso Build Pipeline")); !slices.Equal(got, team) {
		t.Errorf("ci-next's Expired went to %v, want %v", got, team)
	}
	if got := h.occurrences(ciNext); !slices.Equal(got, []string{"expired:0", "expiry_warning:14", "expiry_warning:30", "expiry_warning:7"}) {
		t.Errorf("ci-next's occurrences: %v", got)
	}
	// The worker never ran while payroll-prod's 7-day window was open, so
	// that warning was skipped; it expired since, so Expired went out.
	if got := h.occurrences(prod); !slices.Equal(got, []string{"expired:0", "expiry_warning:14"}) {
		t.Errorf("payroll-prod's occurrences: %v", got)
	}
	if got := h.occurrences(old); len(got) != 0 {
		t.Errorf("payroll-old, which expired before Lookout first saw it: %v", got)
	}

	// A restarted worker fires nothing more.
	events := h.count(`SELECT count(*) FROM notification_events`)
	if n := h.fire(h.restarted(clock)); n != 0 {
		t.Errorf("a restarted worker fired %d more events", n)
	}
	if n := h.count(`SELECT count(*) FROM notification_events`); n != events {
		t.Errorf("%d events after the restart, want %d", n, events)
	}
}

// TestLifecycleSkipsBindingsThatWontRotateOnSchedule covers a Heads-up and
// a Deletion warning held back while the binding is paused or broken, and
// a client secret that a binding manages getting no unmanaged events.
func TestLifecycleSkipsBindingsThatWontRotateOnSchedule(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	key, end := b.CurrentClientSecret.KeyId, *b.CurrentClientSecret.EndAt
	clock := h.useClock()

	h.exec(`UPDATE rotation_bindings SET broken_at = now() WHERE id = $1`, b.Id)
	clock.Set(end.Add(-40*day + time.Hour))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); len(got) != 0 {
		t.Errorf("a broken binding's Heads-up: %v", got)
	}
	// Repaired, while its Heads-up window is still open.
	h.exec(`UPDATE rotation_bindings SET broken_at = NULL WHERE id = $1`, b.Id)
	h.fire(h.lifecycle)
	if got := h.occurrences(key); !slices.Equal(got, []string{"heads_up:40"}) {
		t.Errorf("after the repair: %v", got)
	}

	// Managed, so no Expiry warning or Expired, even once it's expired.
	clock.Set(end.Add(time.Hour))
	h.fire(h.lifecycle)
	if got := h.occurrences(key); !slices.Equal(got, []string{"heads_up:40"}) {
		t.Errorf("a managed client secret got unmanaged events: %v", got)
	}
}
