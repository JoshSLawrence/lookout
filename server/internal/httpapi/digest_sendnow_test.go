package httpapi_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/digest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// Sending a digest now (#177).

const organizationDigestPath = "/api/v1/orgs/contoso/organization-digest"

func (h *harness) sendTeamDigest(b *browser, teamID uuid.UUID, to api.DigestAudience) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, teamDigestPath(teamID)+"/send", api.SendDigestRequest{To: to})
}

func (h *harness) sendOrganizationDigest(b *browser, to api.DigestAudience) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, organizationDigestPath+"/send", api.SendDigestRequest{To: to})
}

// accountOf is an Account's display name and address.
func (h *harness) accountOf(b *browser) (name, address string) {
	h.t.Helper()
	if err := h.pool.QueryRow(h.t.Context(), `SELECT display_name, coalesce(email, upn) FROM accounts WHERE id = $1`, b.accountID).
		Scan(&name, &address); err != nil {
		h.t.Fatal(err)
	}
	return name, strings.ToLower(address)
}

// footerOf is an email's text footer, on one line.
func footerOf(m mail.Message) string {
	_, footer, _ := strings.Cut(m.Text, "\n-- \n")
	return strings.Join(strings.Fields(footer), " ")
}

// lastDigest is the newest digest event of kind.
func (h *harness) lastDigest(kind notify.Kind) notify.DigestData {
	h.t.Helper()
	all := h.digestData(kind)
	if len(all) == 0 {
		h.t.Fatalf("no %s events", kind)
	}
	return all[len(all)-1]
}

// TestSendTeamDigestNow sends a Team digest on demand, mid-period: it says
// what the scheduled one would say now, goes to the Team's members or the
// sender alone, says so in its footer, and leaves the schedule alone, so
// the next scheduled digest still goes out on time and covers its whole
// period, what the on-demand one listed included.
func TestSendTeamDigestNow(t *testing.T) {
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	payments, hrID := o.payments.Id, o.hr.Id
	blakeName, blakeAddr := h.accountOf(o.blake)
	_, danaAddr := h.accountOf(o.dana)

	key := uuid.NewString()
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: key,
	}})
	h.deliverAll()
	before := decode[api.TeamDigest](t, h.call(o.blake, http.MethodGet, teamDigestPath(payments), nil))
	if before.Recipients != 2 || before.NextDigestAt == nil || !before.NextDigestAt.Equal(sc.sendAt) {
		t.Fatalf("Payments' Team digest: %+v, want 2 recipients and next due %s", before, sc.sendAt)
	}

	// Half an hour before it's due, Blake sends it to its recipients.
	mid := sc.sendAt.Add(-30 * time.Minute)
	sc.clock.Set(mid)
	sent := len(h.mail.Sent())
	res := h.sendTeamDigest(o.blake, payments, api.Recipients)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.DigestSent](t, res); got.To != api.Recipients || got.Recipients != 2 {
		t.Errorf("sent %+v, want to its 2 recipients", got)
	}
	d := h.lastDigest(notify.KindTeamDigest)
	if d.OnDemand == nil || d.OnDemand.SentBy != blakeName || d.OnDemand.To != notify.DigestToRecipients {
		t.Errorf("on demand: %+v", d.OnDemand)
	}
	if !d.PeriodStart.Equal(o.payments.CreatedAt) || !d.PeriodEnd.Equal(mid) || !d.NextDigestAt.Equal(sc.sendAt) {
		t.Errorf("period %s to %s, next %s; want the scheduled one's, from %s, until now, %s, next %s",
			d.PeriodStart, d.PeriodEnd, d.NextDigestAt, o.payments.CreatedAt, mid, sc.sendAt)
	}
	// The scene's rotation, and this one.
	if got := countsOf(d.Since)["Rotations"]; got != 2 {
		t.Errorf("since the last digest: %d rotations, want 2", got)
	}
	msgs := h.mailSince(sent, "Daily Team digest for Payments")
	if got := recipients(msgs); !slices.Equal(got, []string{blakeAddr, danaAddr}) {
		t.Fatalf("it went to %v, want Payments' members", got)
	}
	for _, m := range msgs {
		if f := footerOf(m); !strings.Contains(f, "because you’re a member of the Payments Team, and "+blakeName+" sent this digest on demand.") {
			t.Errorf("the footer to %s: %s", m.To, f)
		}
	}

	// Just to Blake.
	sent = len(h.mail.Sent())
	res = h.sendTeamDigest(o.blake, payments, api.Self)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.DigestSent](t, res); got.To != api.Self || got.Recipients != 1 {
		t.Errorf("sent %+v, want to Blake alone", got)
	}
	msgs = h.mailSince(sent, "Daily Team digest for Payments")
	if got := recipients(msgs); !slices.Equal(got, []string{blakeAddr}) {
		t.Fatalf("sent to self, it went to %v", got)
	}
	if f := footerOf(msgs[0]); !strings.Contains(f, "because you sent this digest to yourself on demand.") {
		t.Errorf("the footer: %s", f)
	}

	// Each is audited, by Blake as Team owner, with to whom.
	var details []string
	rows, err := h.pool.Query(t.Context(), `SELECT details::text FROM audit_entries WHERE action = 'team.digest_sent'
		AND actor_account_id = $1 AND acting_role = 'team_owner' AND target_type = 'team' AND target_id = $2 AND team_id::text = $2 ORDER BY id`,
		o.blake.accountID, payments.String())
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		details = append(details, s)
	}
	if len(details) != 2 || !strings.Contains(details[0], `"to": "recipients"`) || !strings.Contains(details[0], `"recipients": 2`) ||
		!strings.Contains(details[0], `"team": "Payments"`) || !strings.Contains(details[1], `"to": "self"`) {
		t.Errorf("audited %v", details)
	}

	// The schedule hasn't moved: no period has run, and the next digest
	// is due when it was.
	if got := h.digestRuns(payments); len(got) != 0 {
		t.Errorf("digest periods after sending on demand: %v", got)
	}
	after := decode[api.TeamDigest](t, h.call(o.blake, http.MethodGet, teamDigestPath(payments), nil))
	if after.NextDigestAt == nil || !after.NextDigestAt.Equal(*before.NextDigestAt) {
		t.Errorf("the next digest is due %v, want %v as before", after.NextDigestAt, before.NextDigestAt)
	}
	// So the scheduled digest goes out on time, covering everything since
	// the Team's creation, what the on-demand one listed included.
	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))
	if n := h.sendDigests(h.digests); n != 1 {
		t.Fatalf("sent %d scheduled digests, want 1", n)
	}
	d = h.lastDigest(notify.KindTeamDigest)
	if d.OnDemand != nil || !d.PeriodStart.Equal(o.payments.CreatedAt) || !d.PeriodEnd.Equal(sc.sendAt) {
		t.Errorf("the scheduled digest: on demand %+v, period %s to %s; want from %s to %s",
			d.OnDemand, d.PeriodStart, d.PeriodEnd, o.payments.CreatedAt, sc.sendAt)
	}
	if got := countsOf(d.Since)["Rotations"]; got != 2 {
		t.Errorf("the scheduled digest counts %d rotations, want the 2 the on-demand one counted", got)
	}
	want := []string{o.payments.CreatedAt.UTC().Format(time.RFC3339) + " → " + sc.sendAt.UTC().Format(time.RFC3339) + " sent"}
	if got := h.digestRuns(payments); !slices.Equal(got, want) {
		t.Errorf("digest periods:\n got %v\nwant %v", got, want)
	}
}

// TestSendDigestNowWhoMaySend: a Team digest is sent on demand by its Team
// owners and Organization admins only; the Organization digest by any
// member to themselves, and by Organization admins to everyone who
// receives it. A digest that's off, or has nothing to report, still goes.
func TestSendDigestNowWhoMaySend(t *testing.T) {
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	payments, ops := o.payments.Id, o.ops.Id
	averyName, _ := h.accountOf(o.avery)
	_, danaAddr := h.accountOf(o.dana)

	// Dana is a Team member of Payments, not a Team owner.
	for _, to := range []api.DigestAudience{api.Recipients, api.Self} {
		wantError(t, h.sendTeamDigest(o.dana, payments, to), http.StatusForbidden, "forbidden")
	}
	wantStatus(t, h.sendTeamDigest(o.avery, payments, api.Recipients), http.StatusOK)
	wantStatus(t, h.call(o.avery, http.MethodPost, teamDigestPath(uuid.New())+"/send", api.SendDigestRequest{To: api.Self}), http.StatusNotFound)

	// Operations' digest is off and has nothing to report; Dana, its
	// Team owner, sends it to herself anyway. It names no cadence and
	// promises no next digest: it lists what's due in the next 7 days.
	sent := len(h.mail.Sent())
	wantStatus(t, h.sendTeamDigest(o.dana, ops, api.Self), http.StatusOK)
	msgs := h.mailSince(sent, "Team digest for Operations")
	if got := recipients(msgs); !slices.Equal(got, []string{danaAddr}) {
		t.Fatalf("Operations' digest went to %v", got)
	}
	wantMentions(t, msgs[0], "Nothing to report.", "Schedule off", "Due in the next 7 days")
	d := h.lastDigest(notify.KindTeamDigest)
	if d.Cadence != "off" || d.Since.Total != 0 || d.Upcoming.Total != 0 || !d.NextDigestAt.Equal(sc.clock.Now().Add(notify.OffScheduleHorizon)) {
		t.Errorf("Operations' digest: %+v", d)
	}

	// The Organization digest: nobody receives it yet, so there's no one
	// to send it to but yourself.
	if d := decode[api.OrganizationDigest](t, h.call(o.avery, http.MethodGet, organizationDigestPath, nil)); d.Recipients == nil || *d.Recipients != 0 {
		t.Errorf("Avery's Organization digest recipients: %v", d.Recipients)
	}
	if d := decode[api.OrganizationDigest](t, h.call(o.dana, http.MethodGet, organizationDigestPath, nil)); d.Recipients != nil {
		t.Errorf("Dana, not an Organization admin, sees %d recipients", *d.Recipients)
	}
	wantError(t, h.sendOrganizationDigest(o.avery, api.Recipients), http.StatusConflict, "no_recipients")
	wantError(t, h.sendOrganizationDigest(o.dana, api.Recipients), http.StatusForbidden, "forbidden")
	sent = len(h.mail.Sent())
	res := h.sendOrganizationDigest(o.dana, api.Self)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.DigestSent](t, res); got.To != api.Self || got.Recipients != 1 {
		t.Errorf("sent %+v", got)
	}
	// She hasn't opted in, so its schedule is off.
	msgs = h.mailSince(sent, "Organization digest for Contoso")
	if got := recipients(msgs); !slices.Equal(got, []string{danaAddr}) {
		t.Fatalf("Dana's Organization digest went to %v", got)
	}
	if f := footerOf(msgs[0]); !strings.Contains(f, "because you sent this digest to yourself on demand.") {
		t.Errorf("the footer: %s", f)
	}

	// Once Dana opts in, Avery sends it to her, and only her.
	wantStatus(t, h.call(o.dana, http.MethodPut, organizationDigestPath, api.SetOrganizationDigestRequest{
		Cadence: api.Daily, Time: atMinute(sc.sendAt), Weekday: api.Monday, TimeZone: "Europe/London",
	}), http.StatusOK)
	sent = len(h.mail.Sent())
	res = h.sendOrganizationDigest(o.avery, api.Recipients)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.DigestSent](t, res); got.To != api.Recipients || got.Recipients != 1 {
		t.Errorf("sent %+v", got)
	}
	msgs = h.mailSince(sent, "Daily Organization digest for Contoso")
	if got := recipients(msgs); !slices.Equal(got, []string{danaAddr}) {
		t.Fatalf("the Organization digest went to %v, want Dana alone", got)
	}
	if f := footerOf(msgs[0]); !strings.Contains(f, "because you chose to receive the Organization digest, and "+averyName+" sent this digest on demand.") {
		t.Errorf("the footer: %s", f)
	}
	if d := h.lastDigest(notify.KindOrganizationDigest); d.TimeZone != "Europe/London" || d.Cadence != "daily" {
		t.Errorf("Dana's own Organization digest, as due for her: %+v", d)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization_digest.sent' AND target_type = 'organization'
		AND target_id = $1`, o.orgID.String()); n != 2 {
		t.Errorf("%d Organization digest sends audited, want 2", n)
	}
	// None of it ran a digest period.
	if n := h.count(`SELECT count(*) FROM digest_runs`); n != 0 {
		t.Errorf("%d digest periods ran", n)
	}
}

// TestSendDigestNowRateLimit: each Account may send SendsPerAccount digests
// an hour in an Organization, and each digest may go to all its recipients
// SendsToRecipients times an hour, whoever sends it; past either it's a
// 429 with Retry-After. Refused sends don't count.
func TestSendDigestNowRateLimit(t *testing.T) {
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	payments := o.payments.Id

	for range digest.SendsToRecipients {
		wantStatus(t, h.sendTeamDigest(o.blake, payments, api.Recipients), http.StatusOK)
	}
	for _, b := range []*browser{o.blake, o.avery} {
		res := h.sendTeamDigest(b, payments, api.Recipients)
		wantError(t, res, http.StatusTooManyRequests, "digest_sends_rate_limited")
		if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err != nil || s < 1 || s > 3600 {
			t.Errorf("Retry-After %q", res.Header.Get("Retry-After"))
		}
	}
	// Blake may still send it to himself, until he has sent his share.
	for range digest.SendsPerAccount - digest.SendsToRecipients {
		wantStatus(t, h.sendTeamDigest(o.blake, payments, api.Self), http.StatusOK)
	}
	res := h.sendTeamDigest(o.blake, payments, api.Self)
	wantError(t, res, http.StatusTooManyRequests, "digest_sends_rate_limited")
	if !strings.Contains(string(res.Body), "You've sent 10 digests") {
		t.Errorf("the 429 says %s", res.Body)
	}
	wantError(t, h.sendOrganizationDigest(o.blake, api.Self), http.StatusTooManyRequests, "digest_sends_rate_limited")
	// Avery has a budget of her own.
	wantStatus(t, h.sendOrganizationDigest(o.avery, api.Self), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.digest_sent'`); n != digest.SendsPerAccount {
		t.Errorf("%d sends audited, want %d", n, digest.SendsPerAccount)
	}
}

// TestSendDigestNowBudgetRefills: a send stops counting toward the rate
// limit once it's an hour old.
func TestSendDigestNowBudgetRefills(t *testing.T) {
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	payments := o.payments.Id
	for range digest.SendsToRecipients {
		wantStatus(t, h.sendTeamDigest(o.blake, payments, api.Recipients), http.StatusOK)
	}
	wantError(t, h.sendTeamDigest(o.blake, payments, api.Recipients), http.StatusTooManyRequests, "digest_sends_rate_limited")

	// The audit log is append-only, so only its owner, with the trigger
	// off, can move the oldest send back past the hour.
	tx, err := h.db.Owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	for _, stmt := range []string{
		`ALTER TABLE audit_entries DISABLE TRIGGER audit_entries_no_update_or_delete`,
		`UPDATE audit_entries SET created_at = now() - interval '61 minutes'
			WHERE id = (SELECT min(id) FROM audit_entries WHERE action = 'team.digest_sent')`,
		`ALTER TABLE audit_entries ENABLE TRIGGER audit_entries_no_update_or_delete`,
	} {
		if _, err := tx.Exec(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, h.sendTeamDigest(o.blake, payments, api.Recipients), http.StatusOK)
	wantError(t, h.sendTeamDigest(o.blake, payments, api.Recipients), http.StatusTooManyRequests, "digest_sends_rate_limited")
}

// TestSendOrganizationDigestNowLinksByRole: an Organization admin's send
// to everyone gives each recipient their own digest, with links for their
// own role: the audit log for an Organization admin, never for a plain
// member, who can't open it.
func TestSendOrganizationDigestNowLinksByRole(t *testing.T) {
	sc := newDigestScene(t)
	o, h := sc.bindingsOrg, sc.h
	hrID, exportID := o.hr.Id, o.export.Id
	_, averyAddr := h.accountOf(o.avery)
	_, danaAddr := h.accountOf(o.dana)
	for _, b := range []*browser{o.avery, o.dana} {
		wantStatus(t, h.call(b, http.MethodPut, organizationDigestPath, api.SetOrganizationDigestRequest{
			Cadence: api.Daily, Time: atMinute(sc.sendAt), Weekday: api.Monday, TimeZone: "UTC",
		}), http.StatusOK)
	}
	// A claimed app registration rotated, an unclaimed one's client secret
	// expired, and an event Lookout can't read: no filter of the master
	// list fits, and the digest leaves one event out.
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: uuid.NewString(),
	}})
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindExpired, AppRegistrationID: &exportID, Data: notify.UnmanagedClientSecretData{
		OrganizationName: "Contoso", AppRegistrationName: o.export.DisplayName, KeyID: uuid.NewString(), ExpiresAt: nowMicro(),
	}})
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: map[string]any{"newKeyId": 5}})
	sc.clock.Set(nowMicro().Add(time.Minute))

	wantStatus(t, h.sendOrganizationDigest(o.avery, api.Recipients), http.StatusOK)
	byAddress := map[string]notify.DigestData{}
	rows, err := h.pool.Query(t.Context(), `SELECT addresses[1], data FROM notification_events WHERE kind = $1`, string(notify.KindOrganizationDigest))
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var addr string
		var raw []byte
		if err := rows.Scan(&addr, &raw); err != nil {
			t.Fatal(err)
		}
		var d notify.DigestData
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		byAddress[strings.ToLower(addr)] = d
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(byAddress) != 2 {
		t.Fatalf("sent %d Organization digests, want Avery's and Dana's", len(byAddress))
	}
	admin, member := byAddress[averyAddr], byAddress[danaAddr]
	if !strings.Contains(admin.Since.ListURL, "/o/contoso/audit?") || !strings.HasSuffix(admin.Since.SkippedURL, "/o/contoso/audit") {
		t.Errorf("Avery's links: %q, %q; want the audit log", admin.Since.ListURL, admin.Since.SkippedURL)
	}
	if !strings.HasSuffix(member.Since.ListURL, "/o/contoso/teams") || member.Since.SkippedURL != "" || member.Since.Skipped != 1 {
		t.Errorf("Dana's links: %q, %q (%d left out); want the Teams page and none for what it left out",
			member.Since.ListURL, member.Since.SkippedURL, member.Since.Skipped)
	}
}
