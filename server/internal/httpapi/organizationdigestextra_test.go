package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/digest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/extraaddress"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Organization digest's extra addresses: mailboxes with no Account
// that Organization admins add to the Organization digest, each getting
// the Member or the Admin version, on one schedule they share.

const (
	orgExtraPath          = organizationDigestPath + "/extra"
	orgExtraAddressesPath = orgExtraPath + "/addresses"
	orgExtraSchedulePath  = orgExtraPath + "/schedule"
)

func orgExtraAddressPath(id uuid.UUID) string { return orgExtraAddressesPath + "/" + id.String() }

func (h *harness) addOrgExtraAddress(b *browser, address string, v api.OrganizationDigestExtraVersion) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, orgExtraAddressesPath, api.AddOrganizationDigestExtraAddressRequest{Address: address, Version: v})
}

// orgExtra is the Organization digest's extra addresses, as b sees them.
func (h *harness) orgExtra(b *browser) api.OrganizationDigestExtra {
	h.t.Helper()
	res := h.call(b, http.MethodGet, orgExtraPath, nil)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.OrganizationDigestExtra](h.t, res)
}

// orgExtraEntries are the Organization digest's extra address audit
// entries, oldest first, as "action address role".
func (h *harness) orgExtraEntries(orgID uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT action, coalesce(details->>'address', ''), acting_role FROM audit_entries
		WHERE action LIKE 'organization.digest_extra_%' AND organization_id = $1 AND target_type = 'organization' AND target_id = $2
		  AND team_id IS NULL ORDER BY id`, orgID, orgID.String())
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var action, address, role string
		if err := rows.Scan(&action, &address, &role); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, strings.TrimSpace(action+" "+address)+" "+role)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// messagesTo are the messages sent to address since from, delivering first.
func (h *harness) messagesTo(from int, address string) []mail.Message {
	h.t.Helper()
	h.deliverAll()
	var out []mail.Message
	for _, s := range h.mail.Sent()[from:] {
		if strings.EqualFold(s.Message.To, address) {
			out = append(out, s.Message)
		}
	}
	return out
}

// extraRuns are one version's digest periods of the extra addresses'
// Organization digest, as "start → end status", in UTC.
func (h *harness) extraRuns(orgID uuid.UUID, version string) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT period_start, period_end, status FROM digest_runs
		WHERE organization_id = $1 AND extra_version = $2 ORDER BY period_end`, orgID, version)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var start, end time.Time
		var status string
		if err := rows.Scan(&start, &end, &status); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, start.UTC().Format(time.RFC3339)+" → "+end.UTC().Format(time.RFC3339)+" "+status)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// extraDigests are the Organization digest events to extra addresses,
// oldest first, with the addresses each went to.
func (h *harness) extraDigests() (data []notify.DigestData, to [][]string) {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT data, addresses FROM notification_events
		WHERE kind = 'organization_digest' AND (data->>'toExtraAddresses')::boolean ORDER BY created_at, id`)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var addresses []string
		if err := rows.Scan(&raw, &addresses); err != nil {
			h.t.Fatal(err)
		}
		var d notify.DigestData
		if err := json.Unmarshal(raw, &d); err != nil {
			h.t.Fatal(err)
		}
		data, to = append(data, d), append(to, addresses)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return data, to
}

// TestOrganizationDigestExtraAddresses: an Organization admin adds an extra
// address to the Organization digest, with the Member version unless they
// choose the Admin one, and it gets one first notice naming who added it
// by role; changes its version; and removes it. Each change is audited,
// against the Organization and no Team, and saving the same version again
// records nothing. Lookout refuses what a Team's extra addresses refuse,
// in the same order, and a 21st; and a notice to the address from a Team
// in the last day means none from the Organization digest.
func TestOrganizationDigestExtraAddresses(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h

	x := h.orgExtra(o.avery)
	if len(x.Addresses) != 0 || x.Limit != extraaddress.MaxPerOrganizationDigest || x.AllowedDomains.AnyDomain ||
		!slices.Equal(x.AllowedDomains.Domains, []string{"contoso.example"}) ||
		x.Schedule.Cadence != api.Weekly || x.Schedule.Time != "08:00" || x.Schedule.Weekday != api.Monday || x.Schedule.NextDigestAt != nil {
		t.Fatalf("before any: %+v", x)
	}

	res := h.addOrgExtraAddress(o.avery, "  IT-Leadership@contoso.example ", api.OrganizationDigestExtraVersionMember)
	wantStatus(t, res, http.StatusCreated)
	added := decode[api.OrganizationDigestExtraAddressAdded](t, res)
	a := added.ExtraAddress
	if a.Address != "IT-Leadership@contoso.example" || a.Version != api.OrganizationDigestExtraVersionMember || !added.NoticeSent ||
		a.Blocked != nil || a.LastDelivery != nil {
		t.Fatalf("added %+v", added)
	}
	// The first address starts the shared schedule.
	if x = h.orgExtra(o.avery); len(x.Addresses) != 1 || x.Addresses[0].Id != a.Id || x.Schedule.NextDigestAt == nil {
		t.Fatalf("after adding: %+v", x)
	}

	// The notice says an Organization admin added it, what it gets and who
	// can remove it, and never who added it by name.
	msgs := h.messagesTo(0, a.Address)
	if len(msgs) != 1 || msgs[0].Subject != "This address now gets Contoso's Organization digest from Lookout" {
		t.Fatalf("notices: %+v", msgs)
	}
	for _, want := range []string{
		"An Organization admin of Contoso added IT-Leadership@contoso.example to the Organization digest",
		"Organization digest Weekly, on Mondays at 08:00 (UTC)",
		"The Member version",
		"because an Organization admin of Contoso added this address to the Organization digest.",
		"To stop these emails, ask an Organization admin of Contoso to remove it.",
	} {
		if !strings.Contains(flatText(msgs[0].Text), want) {
			t.Errorf("the notice doesn't say %q:\n%s", want, msgs[0].Text)
		}
	}
	avery, _ := h.accountOf(o.avery)
	if strings.Contains(msgs[0].Text, avery) || strings.Contains(msgs[0].HTML, avery) {
		t.Errorf("the notice names %s", avery)
	}
	if got := h.orgExtra(o.avery).Addresses[0].LastDelivery; got == nil || got.Status != api.ExtraAddressDeliveryStatusSent {
		t.Errorf("last delivery: %+v, want the notice, sent", got)
	}

	for _, tc := range []struct {
		name, address string
		version       api.OrganizationDigestExtraVersion
		status        int
		code          string
	}{
		{"not an address", "it-leadership", "member", http.StatusBadRequest, "invalid_address"},
		{"a display name", "IT <it@contoso.example>", "member", http.StatusBadRequest, "invalid_address"},
		{"two addresses", "a@contoso.example, b@contoso.example", "member", http.StatusBadRequest, "invalid_address"},
		{"a zero-width space", "it\u200b-leadership@contoso.example", "member", http.StatusBadRequest, "invalid_address"},
		{"a Cyrillic letter", "\u0430dmin@contoso.example", "member", http.StatusBadRequest, "invalid_address"},
		{"already listed, in other case", "it-leadership@CONTOSO.example", "admin", http.StatusConflict, "already_listed"},
		{"a member's email", "Blake@contoso.example", "member", http.StatusConflict, "is_organization_member"},
		{"a member's email with a +tag", "blake+digest@contoso.example", "member", http.StatusConflict, "is_organization_member"},
		// The domain first, as for a Team's.
		{"a member's address outside the domain", "dana@fabrikam.example", "member", http.StatusBadRequest, "domain_not_allowed"},
		{"outside the sender's domain", "ops@fabrikam.example", "member", http.StatusBadRequest, "domain_not_allowed"},
		{"a subdomain", "ops@eu.contoso.example", "member", http.StatusBadRequest, "domain_not_allowed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, h.addOrgExtraAddress(o.avery, tc.address, tc.version), tc.status, tc.code)
		})
	}

	// The Admin version.
	res = h.call(o.avery, http.MethodPatch, orgExtraAddressPath(a.Id), api.SetOrganizationDigestExtraAddressRequest{Version: api.OrganizationDigestExtraVersionAdmin})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.OrganizationDigestExtraAddress](t, res); got.Version != api.OrganizationDigestExtraVersionAdmin || got.Id != a.Id {
		t.Errorf("after changing: %+v", got)
	}
	wantStatus(t, h.call(o.avery, http.MethodPatch, orgExtraAddressPath(a.Id),
		api.SetOrganizationDigestExtraAddressRequest{Version: api.OrganizationDigestExtraVersionAdmin}), http.StatusOK)
	wantError(t, h.call(o.avery, http.MethodPatch, orgExtraAddressPath(uuid.New()),
		api.SetOrganizationDigestExtraAddressRequest{Version: api.OrganizationDigestExtraVersionAdmin}), http.StatusNotFound, "extra_address_not_found")

	wantStatus(t, h.call(o.avery, http.MethodDelete, orgExtraAddressPath(a.Id), nil), http.StatusNoContent)
	wantError(t, h.call(o.avery, http.MethodDelete, orgExtraAddressPath(a.Id), nil), http.StatusNotFound, "extra_address_not_found")
	if x = h.orgExtra(o.avery); len(x.Addresses) != 0 || x.Schedule.NextDigestAt != nil {
		t.Errorf("after removing it: %+v", x)
	}

	// Added again the same day, it isn't told twice; nor is an address a
	// Team told today.
	res = h.addOrgExtraAddress(o.avery, "it-leadership@contoso.example", api.OrganizationDigestExtraVersionAdmin)
	wantStatus(t, res, http.StatusCreated)
	if again := decode[api.OrganizationDigestExtraAddressAdded](t, res); again.NoticeSent ||
		again.ExtraAddress.Version != api.OrganizationDigestExtraVersionAdmin {
		t.Errorf("added again: %+v", again)
	}
	wantStatus(t, h.addExtraAddress(o.blake, o.payments.Id, "service-desk@contoso.example", nil), http.StatusCreated)
	res = h.addOrgExtraAddress(o.avery, "Service-Desk@contoso.example", api.OrganizationDigestExtraVersionMember)
	wantStatus(t, res, http.StatusCreated)
	if fromTeam := decode[api.OrganizationDigestExtraAddressAdded](t, res); fromTeam.NoticeSent {
		t.Errorf("an address a Team told today is told again: %+v", fromTeam)
	}
	if n := h.notices("it-leadership@contoso.example") + h.notices("service-desk@contoso.example"); n != 2 {
		t.Errorf("%d first notices, want 2", n)
	}

	if got, want := h.orgExtraEntries(o.orgID), []string{
		"organization.digest_extra_address_added IT-Leadership@contoso.example organization_admin",
		"organization.digest_extra_address_changed IT-Leadership@contoso.example organization_admin",
		"organization.digest_extra_address_removed IT-Leadership@contoso.example organization_admin",
		"organization.digest_extra_address_added it-leadership@contoso.example organization_admin",
		"organization.digest_extra_address_added Service-Desk@contoso.example organization_admin",
	}; !slices.Equal(got, want) {
		t.Errorf("audit:\n%q\nwant\n%q", got, want)
	}

	// At most 20.
	for i := len(h.orgExtra(o.avery).Addresses); i < extraaddress.MaxPerOrganizationDigest; i++ {
		h.exec(`INSERT INTO organization_digest_extra_addresses (organization_id, address, address_key) VALUES ($1, $2, $2)`,
			o.orgID, fmt.Sprintf("list-%d@contoso.example", i))
	}
	res = h.addOrgExtraAddress(o.avery, "one-more@contoso.example", api.OrganizationDigestExtraVersionMember)
	wantError(t, res, http.StatusConflict, "limit_reached")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "The Organization digest can have 20 extra addresses") {
		t.Errorf("message: %s", msg)
	}

	// With no Allowed domains, none may be added, and every address is
	// blocked.
	h.exec(`DELETE FROM organization_digest_extra_addresses WHERE address LIKE 'list-%'`)
	h.exec(`UPDATE organizations SET extra_address_domains = '{}' WHERE id = $1`, o.orgID)
	wantError(t, h.addOrgExtraAddress(o.avery, "ops@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusConflict, "no_allowed_domains")
	for _, a := range h.orgExtra(o.avery).Addresses {
		if a.Blocked == nil || *a.Blocked != api.OrganizationDigestExtraAddressBlockedDomain {
			t.Errorf("with no Allowed domains, %s isn't blocked: %+v", a.Address, a)
		}
	}
}

// TestOrganizationDigestExtraAddressesAreForAdmins: nobody but an
// Organization admin sees the Organization digest's extra addresses, or
// how many there are, or changes them or their schedule: not a Team owner,
// not a member who gets the Organization digest themselves.
func TestOrganizationDigestExtraAddressesAreForAdmins(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.addOrgExtraAddress(o.avery, "it-leadership@contoso.example", api.OrganizationDigestExtraVersionAdmin), http.StatusCreated)
	x := h.orgExtra(o.avery).Addresses[0]
	// Dana gets the Organization digest herself.
	wantStatus(t, h.call(o.dana, http.MethodPut, organizationDigestPath, api.SetOrganizationDigestRequest{
		Cadence: api.Daily, Time: "08:00", Weekday: api.Monday, MonthDay: 1, TimeZone: "UTC",
	}), http.StatusOK)

	for _, b := range []*browser{o.blake, o.dana} {
		wantError(t, h.call(b, http.MethodGet, orgExtraPath, nil), http.StatusForbidden, "organization_admin_required")
		wantError(t, h.addOrgExtraAddress(b, "list@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusForbidden, "organization_admin_required")
		wantError(t, h.call(b, http.MethodPatch, orgExtraAddressPath(x.Id),
			api.SetOrganizationDigestExtraAddressRequest{Version: api.OrganizationDigestExtraVersionMember}), http.StatusForbidden, "organization_admin_required")
		wantError(t, h.call(b, http.MethodDelete, orgExtraAddressPath(x.Id), nil), http.StatusForbidden, "organization_admin_required")
		wantError(t, h.call(b, http.MethodPut, orgExtraSchedulePath, api.SetTeamDigestRequest{Cadence: api.Off, Time: "08:00", Weekday: api.Monday, MonthDay: 1}),
			http.StatusForbidden, "organization_admin_required")
		res := h.call(b, http.MethodGet, organizationDigestPath, nil)
		wantStatus(t, res, http.StatusOK)
		if d := decode[api.OrganizationDigest](t, res); d.Recipients != nil || d.ExtraAddresses != nil {
			t.Errorf("a member's Organization digest counts its recipients: %+v", d)
		}
		for _, path := range []string{organizationDigestPath, teamEmailOf(o.payments.Id), teamPath("contoso", o.payments.Id) + "/activity"} {
			if body := string(h.call(b, http.MethodGet, path, nil).Body); strings.Contains(body, "it-leadership") {
				t.Errorf("%s names the extra address to a member: %s", path, body)
			}
		}
	}
	// The services refuse members themselves, whatever the router lets
	// through.
	m := tenancy.Membership{AccountID: o.blake.accountID, OrgID: o.orgID, Slug: "contoso", Name: "Contoso", Role: tenancy.RoleMember}
	service := extraaddress.New(h.pool, h.recorder)
	if _, err := service.AddToOrganizationDigest(t.Context(), m, "list@contoso.example", extraaddress.VersionMember); !errors.Is(err, tenancy.ErrForbidden) {
		t.Errorf("the service lets a member add an extra address to the Organization digest: %v", err)
	}
	if _, err := service.OrganizationDigest(t.Context(), m); !errors.Is(err, tenancy.ErrForbidden) {
		t.Error("the service lets a member list the Organization digest's extra addresses")
	}
	if _, err := h.digestSettings.SetExtraSchedule(t.Context(), m, digest.DefaultTeamSettings); !errors.Is(err, tenancy.ErrForbidden) {
		t.Error("the service lets a member change the extra addresses' schedule")
	}
	// And Avery, an Organization admin, counts them.
	if d := decode[api.OrganizationDigest](t, h.call(o.avery, http.MethodGet, organizationDigestPath, nil)); d.Recipients == nil ||
		*d.Recipients != 2 || d.ExtraAddresses == nil || *d.ExtraAddresses != 1 {
		t.Errorf("an Organization admin's Organization digest: %+v", d)
	}
}

// extraScene is an Organization whose extra addresses' Organization digest
// is daily at sendAt, by a controllable clock, with nothing else due then.
type extraScene struct {
	*digestScene
}

func newExtraScene(t *testing.T) *extraScene {
	t.Helper()
	sc := &extraScene{digestScene: newDigestScene(t)}
	o, h := sc.bindingsOrg, sc.h
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(o.payments.Id), api.SetTeamDigestRequest{
		Cadence: api.Off, Time: "08:00", Weekday: api.Monday, MonthDay: 1,
	}), http.StatusOK)
	res := h.call(o.avery, http.MethodPut, orgExtraSchedulePath, api.SetTeamDigestRequest{
		Cadence: api.Daily, Time: atMinute(sc.sendAt), Weekday: api.Monday, MonthDay: 1,
	})
	wantStatus(t, res, http.StatusOK)
	if s := decode[api.OrganizationDigestExtraSchedule](t, res); s.NextDigestAt != nil || s.Cadence != api.Daily {
		t.Fatalf("the schedule before any address: %+v", s)
	}
	return sc
}

// at is the clock set to d after the scene's send time, and a run of the
// digest scheduler then, returning how many digests it sent.
func (sc *extraScene) runAt(d time.Duration) int {
	sc.h.t.Helper()
	sc.clock.Set(sc.sendAt.Add(d))
	return sc.h.sendDigests(sc.h.digests)
}

// TestOrganizationDigestExtraSchedule walks the extra addresses' shared
// schedule through several days. Each version is built once a period, for
// all the addresses that get it, however often and wherever the scheduler
// runs; each period starts where the version's last ended, so nothing is
// sent twice or skipped, even while no address gets a version; and the
// first after no address got the digest at all covers from the next
// address added, as does the first after the schedule is turned on again.
func TestOrganizationDigestExtraSchedule(t *testing.T) {
	parallel(t)
	sc := newExtraScene(t)
	o, h := sc.bindingsOrg, sc.h
	day := 24 * time.Hour

	// No address, so nothing is due and no period runs.
	if n := sc.runAt(3 * time.Minute); n != 0 || len(h.extraRuns(o.orgID, "member"))+len(h.extraRuns(o.orgID, "admin")) != 0 {
		t.Fatalf("with no extra address, sent %d", n)
	}

	// Two Member addresses and one Admin, added now; an event in the
	// period, so there's something to report.
	sc.clock.Set(nowMicro())
	for addr, v := range map[string]api.OrganizationDigestExtraVersion{
		"it-leadership@contoso.example": "member", "service-desk@contoso.example": "member", "identity-admins@contoso.example": "admin",
	} {
		wantStatus(t, h.addOrgExtraAddress(o.avery, addr, v), http.StatusCreated)
	}
	var started time.Time
	if err := h.pool.QueryRow(t.Context(), `SELECT enabled_at FROM organization_digest_extra_schedule WHERE organization_id = $1`, o.orgID).
		Scan(&started); err != nil {
		t.Fatal(err)
	}
	rotated := func(at time.Time) {
		t.Helper()
		hrID := o.hr.Id
		id := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
			OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: uuid.NewString(),
		}})
		h.eventAt(id, at)
	}
	rotated(sc.sendAt.Add(-time.Minute))

	// Day one: one digest of each version, however often it runs.
	total := sc.runAt(3*time.Minute) + sc.runAt(4*time.Minute) + h.sendDigests(h.restartedDigests(sc.clock))
	if total != 2 {
		t.Fatalf("day one sent %d digests, want 2", total)
	}
	data, to := h.extraDigests()
	if len(data) != 2 {
		t.Fatalf("%d digests to extra addresses", len(data))
	}
	byAddresses := map[string]notify.DigestData{}
	for i, d := range data {
		slices.Sort(to[i])
		byAddresses[strings.Join(to[i], " ")] = d
		if !d.PeriodStart.Equal(started) || !d.PeriodEnd.Equal(sc.sendAt) || d.Since.Total != 1 || d.Cadence != "daily" || d.TimeZone != "UTC" {
			t.Errorf("day one's digest to %v: %+v", to[i], d)
		}
	}
	if _, ok := byAddresses["it-leadership@contoso.example service-desk@contoso.example"]; !ok {
		t.Errorf("the Member version went to %v", to)
	}
	if _, ok := byAddresses["identity-admins@contoso.example"]; !ok {
		t.Errorf("the Admin version went to %v", to)
	}
	// Each address gets one email, of its own.
	h.deliverAll()
	for _, addr := range []string{"it-leadership@contoso.example", "service-desk@contoso.example", "identity-admins@contoso.example"} {
		if n := h.count(`SELECT count(*) FROM notification_deliveries d JOIN notification_events e ON e.id = d.event_id
			WHERE e.kind = 'organization_digest' AND d.recipient = $1 AND d.reason = 'organization_digest_address' AND d.status = 'sent'`, addr); n != 1 {
			t.Errorf("%s got %d Organization digests, want 1", addr, n)
		}
	}

	// Day two: the Admin address is removed, so the Admin version runs
	// empty and sends nothing, and the Member version covers exactly from
	// day one.
	admin := slices.IndexFunc(h.orgExtra(o.avery).Addresses, func(a api.OrganizationDigestExtraAddress) bool {
		return a.Version == api.OrganizationDigestExtraVersionAdmin
	})
	wantStatus(t, h.call(o.avery, http.MethodDelete, orgExtraAddressPath(h.orgExtra(o.avery).Addresses[admin].Id), nil), http.StatusNoContent)
	rotated(sc.sendAt.Add(day - time.Hour))
	if n := sc.runAt(day + 3*time.Minute); n != 1 {
		t.Fatalf("day two sent %d digests, want 1", n)
	}
	// Day three: a Member address switches to the Admin version. Its first
	// Admin digest covers from day two, where the Admin version's periods
	// left off, not from the start: what it got as a Member on day two
	// isn't sent again.
	member := h.orgExtra(o.avery).Addresses[0]
	wantStatus(t, h.call(o.avery, http.MethodPatch, orgExtraAddressPath(member.Id),
		api.SetOrganizationDigestExtraAddressRequest{Version: api.OrganizationDigestExtraVersionAdmin}), http.StatusOK)
	rotated(sc.sendAt.Add(2*day - time.Hour))
	if n := sc.runAt(2*day + 3*time.Minute); n != 2 {
		t.Fatalf("day three sent %d digests, want 2", n)
	}
	at := func(d time.Duration) string { return sc.sendAt.Add(d).UTC().Format(time.RFC3339) }
	if got, want := h.extraRuns(o.orgID, "member"), []string{
		started.UTC().Format(time.RFC3339) + " → " + at(0) + " sent",
		at(0) + " → " + at(day) + " sent",
		at(day) + " → " + at(2*day) + " sent",
	}; !slices.Equal(got, want) {
		t.Errorf("the Member version's periods:\n%q\nwant\n%q", got, want)
	}
	if got, want := h.extraRuns(o.orgID, "admin"), []string{
		started.UTC().Format(time.RFC3339) + " → " + at(0) + " sent",
		at(0) + " → " + at(day) + " empty",
		at(day) + " → " + at(2*day) + " sent",
	}; !slices.Equal(got, want) {
		t.Errorf("the Admin version's periods:\n%q\nwant\n%q", got, want)
	}
	data, _ = h.extraDigests()
	for _, d := range data[2:] {
		if d.Since.Total != 1 {
			t.Errorf("the digest for %s → %s counts %d events, want 1", d.PeriodStart, d.PeriodEnd, d.Since.Total)
		}
	}

	// Every address removed: nothing is due, and no period runs. Added
	// again, the first digest covers from then, not from day three.
	for _, a := range h.orgExtra(o.avery).Addresses {
		wantStatus(t, h.call(o.avery, http.MethodDelete, orgExtraAddressPath(a.Id), nil), http.StatusNoContent)
	}
	if n := sc.runAt(3*day + 3*time.Minute); n != 0 {
		t.Errorf("with no address left, sent %d", n)
	}
	if n := len(h.extraRuns(o.orgID, "member")); n != 3 {
		t.Errorf("with no address left, the Member version has %d periods", n)
	}
	wantStatus(t, h.addOrgExtraAddress(o.avery, "it-leadership@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	var restarted time.Time
	if err := h.pool.QueryRow(t.Context(), `SELECT enabled_at FROM organization_digest_extra_schedule WHERE organization_id = $1`, o.orgID).
		Scan(&restarted); err != nil {
		t.Fatal(err)
	}
	rotated(restarted.Add(time.Second))
	if n := sc.runAt(4*day + 3*time.Minute); n != 1 {
		t.Fatalf("after adding one again, sent %d, want 1", n)
	}
	if runs := h.extraRuns(o.orgID, "member"); runs[len(runs)-1] != restarted.UTC().Format(time.RFC3339)+" → "+at(4*day)+" sent" {
		t.Errorf("the first period after adding one again: %q", runs[len(runs)-1])
	}

	// Turned off, nothing goes; turned on again, the next covers from then.
	wantStatus(t, h.call(o.avery, http.MethodPut, orgExtraSchedulePath, api.SetTeamDigestRequest{Cadence: api.Off, Time: atMinute(sc.sendAt), Weekday: api.Monday, MonthDay: 1}),
		http.StatusOK)
	if n := sc.runAt(5*day + 3*time.Minute); n != 0 {
		t.Errorf("with the schedule off, sent %d", n)
	}
	sc.clock.Set(sc.sendAt.Add(5*day + time.Hour))
	wantStatus(t, h.call(o.avery, http.MethodPut, orgExtraSchedulePath, api.SetTeamDigestRequest{Cadence: api.Daily, Time: atMinute(sc.sendAt), Weekday: api.Monday, MonthDay: 1}),
		http.StatusOK)
	rotated(sc.sendAt.Add(5*day + 2*time.Hour))
	if n := sc.runAt(6*day + 3*time.Minute); n != 1 {
		t.Fatalf("turned on again, sent %d, want 1", n)
	}
	if runs := h.extraRuns(o.orgID, "member"); runs[len(runs)-1] != sc.sendAt.Add(5*day+time.Hour).UTC().Format(time.RFC3339)+" → "+at(6*day)+" sent" {
		t.Errorf("the first period after turning it on again: %q", runs[len(runs)-1])
	}
	if got := h.orgExtraEntries(o.orgID); !slices.Contains(got, "organization.digest_extra_schedule_changed organization_admin") {
		t.Errorf("the schedule's changes aren't audited: %q", got)
	}
}

// TestExtraDigestVersionChangeBetweenVersions: an address switched from
// the Member version to the Admin one while the scheduler is between the
// two (it sends the Admin version first) gets exactly one of them for the
// period, never both, nor neither. The scheduler sends one Organization's
// versions in one transaction, so the change waits for it.
func TestExtraDigestVersionChangeBetweenVersions(t *testing.T) {
	sc := newExtraScene(t)
	o, h := sc.bindingsOrg, sc.h
	const switched = "it-leadership@contoso.example"
	wantStatus(t, h.addOrgExtraAddress(o.avery, switched, api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	wantStatus(t, h.addOrgExtraAddress(o.avery, "identity-admins@contoso.example", api.OrganizationDigestExtraVersionAdmin), http.StatusCreated)
	hrID := o.hr.Id
	id := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: uuid.NewString(),
	}})
	h.eventAt(id, sc.sendAt.Add(-time.Minute))
	sc.clock.Set(sc.sendAt.Add(3 * time.Minute))

	// Widen the gap between the versions: the Member version's claim, the
	// second, sleeps before it inserts its period. The change is made on
	// the Owner pool, since the App pool has one connection, which the
	// scheduler holds: on it, the change would wait for the connection,
	// not for the scheduler's locks.
	owner := h.db.Owner
	for _, q := range []string{
		`CREATE FUNCTION test_slow_member_claim() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(1.5); RETURN NEW; END $$`,
		`CREATE TRIGGER test_slow_member_claim BEFORE INSERT ON digest_runs FOR EACH ROW
			WHEN (NEW.extra_version = 'member') EXECUTE FUNCTION test_slow_member_claim()`,
	} {
		if _, err := owner.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, q := range []string{
			`DROP TRIGGER IF EXISTS test_slow_member_claim ON digest_runs`,
			`DROP FUNCTION IF EXISTS test_slow_member_claim()`,
		} {
			if _, err := owner.Exec(context.WithoutCancel(t.Context()), q); err != nil {
				t.Error(err)
			}
		}
	})

	done := make(chan error, 1)
	go func() {
		_, err := h.digests.Run(t.Context())
		done <- err
	}()
	// The Admin version has been read; the Member version's claim sleeps.
	time.Sleep(500 * time.Millisecond)
	// The change, as the API makes it: the Organization's lock, then the
	// new version.
	change, err := owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = change.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := change.Exec(t.Context(), `SELECT id FROM organizations WHERE id = $1 FOR UPDATE`, o.orgID); err != nil {
		t.Fatal(err)
	}
	if _, err := change.Exec(t.Context(), `UPDATE organization_digest_extra_addresses SET version = 'admin'
		WHERE organization_id = $1 AND address_key = $2`, o.orgID, switched); err != nil {
		t.Fatal(err)
	}
	if err := change.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("run the digest scheduler: %v", err)
	}
	_, to := h.extraDigests()
	n := 0
	for _, addresses := range to {
		n += len(slices.DeleteFunc(slices.Clone(addresses), func(a string) bool { return a != switched }))
	}
	if n != 1 {
		t.Errorf("%s got %d digests for the period, want exactly 1: the digests went to %v", switched, n, to)
	}
}

// TestOldExtraDigestRunsKeepEachVersionsLast: deleting old digest periods
// keeps each version's last one, which its next period starts from, even
// when the other version has a later one.
func TestOldExtraDigestRunsKeepEachVersionsLast(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	old := nowMicro().Add(-2 * digest.RunRetention)
	for _, r := range []struct {
		version string
		end     time.Time
	}{
		{"admin", old.Add(-24 * time.Hour)},
		{"admin", old},
		{"member", old},
		{"member", old.Add(24 * time.Hour)},
	} {
		h.exec(`INSERT INTO digest_runs (organization_id, extra_version, period_start, period_end, next_at, status)
			VALUES ($1, $2, $3, $4, $5, 'empty')`, o.orgID, r.version, r.end.Add(-24*time.Hour), r.end, r.end.Add(24*time.Hour))
	}
	if _, err := dbq.New(h.pool).DeleteOldDigestRuns(t.Context(), nowMicro().Add(-digest.RunRetention)); err != nil {
		t.Fatal(err)
	}
	for v, want := range map[string]string{"admin": old.UTC().Format(time.RFC3339), "member": old.Add(24 * time.Hour).UTC().Format(time.RFC3339)} {
		runs := h.extraRuns(o.orgID, v)
		if len(runs) != 1 || !strings.Contains(runs[0], "→ "+want) {
			t.Errorf("the %s version's periods after deleting old ones: %q, want only the one ending %s", v, runs, want)
		}
	}
}

// TestOrganizationDigestExtraVersions: the Member version says what a
// member's Organization digest says, with no connection problem and no
// link only Organization admins can open; the Admin version adds them.
// Both say their links need a sign-in, have no settings link, and their
// footer says who can remove the address.
func TestOrganizationDigestExtraVersions(t *testing.T) {
	parallel(t)
	sc := newExtraScene(t)
	o, h := sc.bindingsOrg, sc.h
	wantStatus(t, h.addOrgExtraAddress(o.avery, "it-leadership@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	wantStatus(t, h.addOrgExtraAddress(o.avery, "identity-admins@contoso.example", api.OrganizationDigestExtraVersionAdmin), http.StatusCreated)
	// The Entra connection's client secret expires before the next digest,
	// and a rotation in the period, which an admin's digest links to in
	// the audit log.
	h.connectionProblemFor(o.orgID, sc.sendAt.Add(time.Hour))
	hrID := o.hr.Id
	id := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: uuid.NewString(),
	}})
	h.eventAt(id, sc.sendAt.Add(-time.Minute))
	h.deliverAll()
	sent := len(h.mail.Sent())
	if n := sc.runAt(3 * time.Minute); n != 2 {
		t.Fatalf("sent %d digests, want 2", n)
	}
	for addr, d := range h.wantExtraVersions(sent, "it-leadership@contoso.example", "identity-admins@contoso.example") {
		if !d.ToExtraAddresses || d.SettingsURL != "" {
			t.Errorf("the digest to %s: %+v", addr, d)
		}
	}
	memberMail, adminMail := h.messagesTo(sent, "it-leadership@contoso.example"), h.messagesTo(sent, "identity-admins@contoso.example")
	for _, m := range append(memberMail, adminMail...) {
		wantMentions(t, m, "Links open Lookout and need a sign-in.",
			"because an Organization admin of Contoso added this address to the Organization digest",
			"To stop these emails, ask an Organization admin of Contoso to remove it.")
		if strings.Contains(m.Text, "/o/contoso/notifications") || strings.Contains(m.HTML, "/o/contoso/notifications") {
			t.Errorf("the footer of %s's digest links to the Organization's Notifications page:\n%s", m.To, m.Text)
		}
	}
}

// connectionProblemFor makes the Organization's Entra connection's client
// secret expire at end, so an Organization admin's digest that runs to
// after it lists it as needing attention.
func (h *harness) connectionProblemFor(orgID uuid.UUID, end time.Time) {
	h.t.Helper()
	h.exec(`INSERT INTO connection_self_rotations (organization_id, connection, entra_tenant_id, end_at)
		SELECT organization_id, 'entra', tenant_id, $2 FROM entra_tenants WHERE organization_id = $1
		ON CONFLICT (entra_tenant_id) WHERE connection = 'entra' DO UPDATE SET end_at = EXCLUDED.end_at`, orgID, end)
}

// hasConnectionProblem reports whether a digest lists a problem with an
// Entra connection, which only the Admin version does.
func hasConnectionProblem(d notify.DigestData) bool {
	return d.Attention != nil &&
		slices.ContainsFunc(d.Attention.Items, func(it notify.DigestAttentionItem) bool { return it.Detail == "Entra connection" })
}

// adminLinks are a digest's links that only Organization admins can open:
// the audit log and the Entra tenants page.
func adminLinks(d notify.DigestData) []string {
	links := append([]string{d.Since.ListURL, d.Since.SkippedURL}, linksOf(d.Since)...)
	links = append(links, linksOf(d.Upcoming)...)
	if d.Attention != nil {
		links = append(links, d.Attention.MoreURL, d.Attention.AlsoURL)
	}
	var out []string
	for _, u := range links {
		if strings.Contains(u, "/audit") || strings.Contains(u, "/entra-tenants") {
			out = append(out, u)
		}
	}
	return out
}

// wantExtraVersions checks the Organization digests to extra addresses
// recorded and emailed since the from'th message, with a connection
// problem and an audited event in their period: member's, the Member
// version, has neither the problem nor a link only admins can open, in its
// data or its email; admin's, the Admin version, has both. It returns
// each address's digest.
func (h *harness) wantExtraVersions(from int, member, admin string) map[string]notify.DigestData {
	t := h.t
	t.Helper()
	data, to := h.extraDigests()
	versions := map[string]notify.DigestData{}
	for i, d := range data {
		for _, a := range to[i] {
			versions[a] = d
		}
	}
	m, a := versions[member], versions[admin]
	if hasConnectionProblem(m) || len(adminLinks(m)) > 0 {
		t.Errorf("the Member version to %s has admin-only content: attention %v, links %v", member, attentionOf(m), adminLinks(m))
	}
	if !hasConnectionProblem(a) || len(adminLinks(a)) == 0 {
		t.Errorf("the Admin version to %s lacks the connection problem or the audit log: attention %v, links %v", admin, attentionOf(a), adminLinks(a))
	}
	memberMail, adminMail := h.messagesTo(from, member), h.messagesTo(from, admin)
	if len(memberMail) != 1 || len(adminMail) != 1 {
		t.Fatalf("emailed %d and %d", len(memberMail), len(adminMail))
	}
	for _, never := range []string{"Entra connection", "/audit", "/entra-tenants"} {
		if strings.Contains(memberMail[0].Text, never) || strings.Contains(memberMail[0].HTML, never) {
			t.Errorf("the Member version's email says %q", never)
		}
	}
	wantMentions(t, adminMail[0], "Entra connection", "/audit")
	return versions
}

// linksOf are a digest section's count links.
func linksOf(s notify.DigestSection) []string {
	var out []string
	for _, c := range s.Counts {
		out = append(out, c.URL)
	}
	return out
}

// TestOrganizationDigestExtraAddressDomainAtSend: an address outside the
// Allowed domains gets nothing, though it was in them when it was added: the scheduled digest leaves it out, and the Deliverer
// drops it from an event that names it.
func TestOrganizationDigestExtraAddressDomainAtSend(t *testing.T) {
	parallel(t)
	sc := newExtraScene(t)
	o, h := sc.bindingsOrg, sc.h
	wantStatus(t, h.addOrgExtraAddress(o.avery, "it-leadership@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	// Saved before its domain was removed.
	h.exec(`INSERT INTO organization_digest_extra_addresses (organization_id, address, address_key) VALUES ($1, 'ops@fabrikam.example', 'ops@fabrikam.example')`,
		o.orgID)
	var blocked []string
	for _, a := range h.orgExtra(o.avery).Addresses {
		if a.Blocked != nil {
			blocked = append(blocked, a.Address+" "+string(*a.Blocked))
		}
	}
	if !slices.Equal(blocked, []string{"ops@fabrikam.example domain"}) {
		t.Errorf("blocked: %q", blocked)
	}
	hrID := o.hr.Id
	id := h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: uuid.NewString(),
	}})
	h.eventAt(id, sc.sendAt.Add(-time.Minute))
	sent := len(h.mail.Sent())
	if n := sc.runAt(3 * time.Minute); n != 1 {
		t.Fatalf("sent %d, want 1", n)
	}
	if _, to := h.extraDigests(); len(to) != 1 || !slices.Equal(to[0], []string{"it-leadership@contoso.example"}) {
		t.Errorf("the digest went to %v", to)
	}
	if got := h.messagesTo(sent, "ops@fabrikam.example"); len(got) != 0 {
		t.Errorf("the address outside the domain was emailed %d times", len(got))
	}
	// An event that names one anyway: the Deliverer checks again.
	sent = len(h.mail.Sent())
	ev := h.recordEvent(o.orgID, notify.Event{
		Kind: notify.KindOrganizationDigest, Addresses: []string{"ops@fabrikam.example", "it-leadership@contoso.example"},
		Data: notify.DigestData{
			OrganizationName: "Contoso", Cadence: "daily", TimeZone: "UTC", PeriodStart: sc.sendAt.Add(-24 * time.Hour), PeriodEnd: sc.sendAt,
			NextDigestAt: sc.sendAt.Add(24 * time.Hour), ToExtraAddresses: true,
		},
	})
	h.deliverAll()
	if got := h.messagesTo(sent, "ops@fabrikam.example"); len(got) != 0 {
		t.Errorf("the Deliverer emailed the address outside the domain")
	}
	if n := h.count(`SELECT count(*) FROM notification_deliveries WHERE event_id = $1 AND recipient = 'it-leadership@contoso.example'
		AND reason = 'organization_digest_address'`, ev); n != 1 {
		t.Errorf("%d deliveries to the address in the domain, want 1", n)
	}
}

// TestSendOrganizationDigestNowToExtraAddresses: an Organization admin's
// Send now to everyone who receives it reaches the members who turned it
// on and the extra addresses in the sender's domain, each the version it
// gets, for their shared schedule's period; the count, the response, the
// deliveries and the audit entry agree, and no period is recorded. With
// their schedule off, extra addresses get nothing.
func TestSendOrganizationDigestNowToExtraAddresses(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, h.call(o.dana, http.MethodPut, organizationDigestPath, api.SetOrganizationDigestRequest{
		Cadence: api.Daily, Time: "08:00", Weekday: api.Monday, MonthDay: 1, TimeZone: "UTC",
	}), http.StatusOK)
	// Nobody else yet: only Dana.
	if d := decode[api.OrganizationDigest](t, h.call(o.avery, http.MethodGet, organizationDigestPath, nil)); *d.Recipients != 1 || *d.ExtraAddresses != 0 {
		t.Fatalf("before any extra address: %+v", d)
	}
	wantStatus(t, h.addOrgExtraAddress(o.avery, "it-leadership@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	wantStatus(t, h.addOrgExtraAddress(o.avery, "identity-admins@contoso.example", api.OrganizationDigestExtraVersionAdmin), http.StatusCreated)
	h.exec(`INSERT INTO organization_digest_extra_addresses (organization_id, address, address_key) VALUES ($1, 'ops@fabrikam.example', 'ops@fabrikam.example')`,
		o.orgID)
	// Their next digest is hours away, so it comes after the connection
	// problem, whatever the day and time.
	wantStatus(t, h.call(o.avery, http.MethodPut, orgExtraSchedulePath, api.SetTeamDigestRequest{
		Cadence: api.Daily, Time: inThreeHours(), Weekday: api.Monday, MonthDay: 1,
	}), http.StatusOK)
	// A connection problem before the next digest, and a rotation since
	// the addresses were added, which an admin's digest links to in the
	// audit log: what tells the versions apart.
	h.connectionProblemFor(o.orgID, time.Now().Add(time.Hour))
	hrID := o.hr.Id
	h.recordEvent(o.orgID, notify.Event{Kind: notify.KindRotated, AppRegistrationID: &hrID, Data: notify.RotatedData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: o.hr.DisplayName, NewKeyID: uuid.NewString(),
	}})
	h.deliverAll()
	sentBefore := len(h.mail.Sent())
	if d := decode[api.OrganizationDigest](t, h.call(o.avery, http.MethodGet, organizationDigestPath, nil)); *d.Recipients != 3 || *d.ExtraAddresses != 2 {
		t.Fatalf("the Organization digest: recipients %v, extra addresses %v", *d.Recipients, *d.ExtraAddresses)
	}

	res := h.sendOrganizationDigest(o.avery, api.Recipients)
	wantStatus(t, res, http.StatusOK)
	if sent := decode[api.DigestSent](t, res); sent.Recipients != 3 {
		t.Errorf("sent to %d recipients, want 3", sent.Recipients)
	}
	h.deliverAll()
	data, _ := h.extraDigests()
	if len(data) != 2 {
		t.Fatalf("%d digests to extra addresses, want one of each version", len(data))
	}
	for addr, d := range h.wantExtraVersions(sentBefore, "it-leadership@contoso.example", "identity-admins@contoso.example") {
		if d.OnDemand == nil || d.OnDemand.To != notify.DigestToRecipients || d.OnDemand.SentAs != notify.SentAsOrganizationAdmin {
			t.Errorf("the digest sent now to %s: %+v", addr, d.OnDemand)
		}
	}
	if n := h.count(`SELECT count(*) FROM notification_deliveries WHERE reason = 'organization_digest_address' AND status = 'sent'
		AND event_id IN (SELECT id FROM notification_events WHERE kind = 'organization_digest')`); n != 2 {
		t.Errorf("%d deliveries to extra addresses, want 2", n)
	}
	if n := h.count(`SELECT count(*) FROM notification_deliveries WHERE recipient = 'ops@fabrikam.example'`); n != 0 {
		t.Errorf("the address outside the domain got %d", n)
	}
	if n := h.count(`SELECT count(*) FROM digest_runs WHERE organization_id = $1`, o.orgID); n != 0 {
		t.Errorf("sending now recorded %d periods", n)
	}
	var details string
	if err := h.pool.QueryRow(t.Context(), `SELECT details::text FROM audit_entries WHERE action = 'organization_digest.sent' ORDER BY id DESC LIMIT 1`).
		Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, `"recipients": 1`) || !strings.Contains(details, `"extraAddresses": 2`) {
		t.Errorf("the audit entry: %s", details)
	}

	// Their schedule off: they don't receive it.
	wantStatus(t, h.call(o.avery, http.MethodPut, orgExtraSchedulePath, api.SetTeamDigestRequest{Cadence: api.Off, Time: "08:00", Weekday: api.Monday, MonthDay: 1}),
		http.StatusOK)
	if d := decode[api.OrganizationDigest](t, h.call(o.avery, http.MethodGet, organizationDigestPath, nil)); *d.Recipients != 1 || *d.ExtraAddresses != 0 {
		t.Errorf("with their schedule off: recipients %v, extra addresses %v", *d.Recipients, *d.ExtraAddresses)
	}
}

// TestDigestSentNowNamesTheSendersRole: the footer of a digest sent now to
// an extra address names who sent it by the role they sent it in, never
// by name: a Team owner of the Team, or an Organization admin who isn't on
// it, for a Team digest; an Organization admin for the Organization
// digest. The event records the role; a member sending the Organization
// digest to themselves holds neither, and it records none.
func TestDigestSentNowNamesTheSendersRole(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	const address = "it-stakeholders@contoso.example"
	wantStatus(t, h.addExtraAddress(o.blake, o.payments.Id, address, nil), http.StatusCreated)
	h.deliverAll()
	for _, tc := range []struct {
		name string
		by   *browser
		role string
		says string
	}{
		{"its Team owner", o.blake, notify.SentAsTeamOwner, "and a Team owner sent this digest on demand."},
		{"an Organization admin who isn't on the Team", o.avery, notify.SentAsOrganizationAdmin,
			"and an Organization admin sent this digest on demand."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent := len(h.mail.Sent())
			wantStatus(t, h.sendTeamDigest(tc.by, o.payments.Id, api.Recipients), http.StatusOK)
			if got := h.lastDigest(notify.KindTeamDigest).OnDemand; got == nil || got.SentAs != tc.role {
				t.Errorf("recorded %+v, want sent as %s", got, tc.role)
			}
			msgs := h.messagesTo(sent, address)
			if len(msgs) != 1 {
				t.Fatalf("the extra address got %d emails", len(msgs))
			}
			if f := footerOf(msgs[0]); !strings.Contains(f, tc.says) {
				t.Errorf("footer: %s\nwant it to say %q", f, tc.says)
			}
			name, _ := h.accountOf(tc.by)
			if strings.Contains(msgs[0].Text, name) || strings.Contains(msgs[0].HTML, name) {
				t.Errorf("the extra address's digest names %s", name)
			}
		})
	}

	// The Organization digest: an Organization admin, to everyone, and a
	// member to themselves.
	wantStatus(t, h.addOrgExtraAddress(o.avery, "it-leadership@contoso.example", api.OrganizationDigestExtraVersionMember), http.StatusCreated)
	wantStatus(t, h.sendOrganizationDigest(o.avery, api.Recipients), http.StatusOK)
	if got := h.lastDigest(notify.KindOrganizationDigest).OnDemand; got == nil || got.SentAs != notify.SentAsOrganizationAdmin {
		t.Errorf("an Organization admin's send recorded %+v", got)
	}
	wantStatus(t, h.sendOrganizationDigest(o.dana, api.Self), http.StatusOK)
	if got := h.lastDigest(notify.KindOrganizationDigest).OnDemand; got == nil || got.SentAs != "" || got.To != notify.DigestToSelf {
		t.Errorf("a member's send to themselves recorded %+v, want no role", got)
	}
}

// TestExtraAddressRateLimitIsShared: an Account's additions to Teams, to
// the Organization digest and to Organization admin email count together
// towards 20 an hour.
func TestExtraAddressRateLimitIsShared(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	for i := range extraaddress.AdditionsPerWindow {
		address := fmt.Sprintf("list-%d@contoso.example", i)
		switch {
		case i == 0:
			// Organization admin email's count as one of the 20.
			wantStatus(t, h.addAdminEmailAddress(o.avery, address, nil), http.StatusCreated)
		case i%2 == 0:
			wantStatus(t, h.addExtraAddress(o.avery, o.payments.Id, address, nil), http.StatusCreated)
		default:
			wantStatus(t, h.addOrgExtraAddress(o.avery, address, api.OrganizationDigestExtraVersionMember), http.StatusCreated)
		}
	}
	res := h.addOrgExtraAddress(o.avery, "list-21@contoso.example", api.OrganizationDigestExtraVersionMember)
	wantError(t, res, http.StatusTooManyRequests, "rate_limited")
	if ra := res.Header.Get("Retry-After"); ra == "" || ra == "0" {
		t.Errorf("Retry-After = %q", ra)
	}
	wantError(t, h.addExtraAddress(o.avery, o.payments.Id, "list-22@contoso.example", nil), http.StatusTooManyRequests, "rate_limited")
	// And once the others reach the limit, Organization admin email's are
	// refused too.
	res = h.addAdminEmailAddress(o.avery, "list-23@contoso.example", nil)
	wantError(t, res, http.StatusTooManyRequests, "rate_limited")
	if ra := res.Header.Get("Retry-After"); ra == "" || ra == "0" {
		t.Errorf("Retry-After = %q", ra)
	}
	if n := h.count(`SELECT count(*) FROM organization_admin_extra_addresses`); n != 1 {
		t.Errorf("Organization admin email has %d extra addresses, want the 1 added before the limit", n)
	}
}
