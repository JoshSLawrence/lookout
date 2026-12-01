package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// Requests, a tab at a time (lists-at-scale.md §6.4, §9): GET requests
// lists claim requests and Membership requests in one list, paged by
// cursor, and GET requests/counts counts each tab. Who sees and decides
// which is exactly as the lists by kind have it.

// requestsOrg is a claimsOrg (Avery its Organization admin, Blake the Team
// owner of Payments, Dana of Operations) with Erin, a Team member of
// Payments who owns no Team, Gale, an Organization member on no Team, and
// Fabrikam, another Organization that Avery is an admin of too, with Frank,
// its member, and a Team of its own called Payments.
type requestsOrg struct {
	*claimsOrg
	erin, gale, frank *browser
	fabrikam          uuid.UUID
	fabrikamPayments  uuid.UUID
}

func newRequestsOrg(t *testing.T) *requestsOrg {
	t.Helper()
	o := &requestsOrg{claimsOrg: newClaimsOrg(t)}
	h := o.h
	o.erin = h.browserFor(h.seedAccount("contoso", "Erin Payments", "erin@contoso.example", ""))
	h.onTeam(o.payments.Id, o.erin.accountID, api.TeamRoleMember)
	o.gale = h.browserFor(h.seedAccount("contoso", "Gale Nobody", "gale@contoso.example", ""))
	h.createOrg(o.avery, "Fabrikam", "fabrikam")
	o.frank = h.browserFor(h.seedAccount("fabrikam", "Frank Fabrikam", "frank@fabrikam.example", ""))
	if err := h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = 'fabrikam'`).Scan(&o.fabrikam); err != nil {
		t.Fatal(err)
	}
	o.fabrikamPayments = h.seedTeam(o.fabrikam, "Payments", o.avery.accountID)
	return o
}

// seedTeam makes a Team in the Organization, with owner as its Team owner,
// as creating one would.
func (h *harness) seedTeam(org uuid.UUID, name string, owner uuid.UUID) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	if err := h.pool.QueryRow(h.t.Context(), `
		WITH t AS (INSERT INTO teams (organization_id, name, created_by) VALUES ($1, $2, $3) RETURNING id, organization_id)
		INSERT INTO team_members (team_id, organization_id, account_id, role) SELECT id, organization_id, $3, 'owner' FROM t
		RETURNING team_id`, org, name, owner).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// seededRequest is a claim request or Membership request to put straight
// in the database: pending unless status says otherwise, submitted at
// at, and decided a minute after if it's decided.
type seededRequest struct {
	org        uuid.UUID
	app        *uuid.UUID
	team       *uuid.UUID
	teamName   string
	by         *uuid.UUID
	status     string
	at         time.Time
	decidedBy  *uuid.UUID
	automatic  bool
	text       string
	membership bool
}

func (h *harness) seedRequest(r seededRequest) uuid.UUID {
	h.t.Helper()
	if r.status == "" {
		r.status = "pending"
	}
	var decided *time.Time
	if r.status != "pending" {
		d := r.at.Add(time.Minute)
		decided = &d
	}
	var id uuid.UUID
	var err error
	if r.membership {
		var message *string
		if r.text != "" {
			message = &r.text
		}
		err = h.pool.QueryRow(h.t.Context(), `INSERT INTO membership_requests
			(organization_id, team_id, team_name, requested_by, message, status, created_at, decided_at, decided_by, automatic)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
			r.org, r.team, r.teamName, r.by, message, r.status, r.at, decided, r.decidedBy, r.automatic).Scan(&id)
	} else {
		if r.text == "" {
			r.text = "We run it."
		}
		err = h.pool.QueryRow(h.t.Context(), `INSERT INTO claim_requests
			(organization_id, app_registration_id, team_id, team_name, requested_by, justification, status, created_at, decided_at, decided_by, automatic)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
			r.org, r.app, r.team, r.teamName, r.by, r.text, r.status, r.at, decided, r.decidedBy, r.automatic).Scan(&id)
	}
	if err != nil {
		h.t.Fatal(err)
	}
	return id
}

// requestKey names a request by its kind and ID.
func requestKey(r api.RequestListItem) string {
	if r.ClaimRequest != nil {
		return "claim:" + r.ClaimRequest.Id.String()
	}
	return "membership:" + r.MembershipRequest.Id.String()
}

func (h *harness) requestList(b *browser, slug, query string) api.RequestList {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/"+slug+"/requests?"+query)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.RequestList](h.t, res)
}

// allRequests walks every page of a tab, checking each page's total is the
// first's, and that no request comes twice.
func (h *harness) allRequests(b *browser, slug, query string) (rows []api.RequestListItem, total int) {
	h.t.Helper()
	page := h.requestList(b, slug, query)
	total = page.Total
	seen := map[string]bool{}
	for {
		for _, r := range page.Requests {
			if seen[requestKey(r)] {
				h.t.Fatalf("%s: %s came twice", query, requestKey(r))
			}
			seen[requestKey(r)] = true
		}
		rows = append(rows, page.Requests...)
		if page.Total != total {
			h.t.Fatalf("%s: a later page's total is %d, the first's %d", query, page.Total, total)
		}
		if page.NextCursor == nil {
			return rows, total
		}
		page = h.requestList(b, slug, query+"&cursor="+url.QueryEscape(*page.NextCursor))
	}
}

func (h *harness) requestCounts(b *browser, slug, query string) api.RequestCounts {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/"+slug+"/requests/counts?"+query)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.RequestCounts](h.t, res)
}

// byKind is what the lists by kind give an Account, split as the Requests
// view split them before it paged: To decide, Yours, its Teams' others,
// and Decided, each by request.
func (h *harness) byKind(b *browser, kind, teamID string) map[string]map[string]api.RequestListItem {
	h.t.Helper()
	tabs := map[string]map[string]api.RequestListItem{"decide": {}, "yours": {}, "teams": {}, "decided": {}}
	put := func(item api.RequestListItem, pending, canDecide, canCancel bool) {
		switch {
		case !pending:
			tabs["decided"][requestKey(item)] = item
		case canDecide || canCancel:
			if canDecide {
				tabs["decide"][requestKey(item)] = item
			}
			if canCancel {
				tabs["yours"][requestKey(item)] = item
			}
		default:
			tabs["teams"][requestKey(item)] = item
		}
	}
	for _, status := range []string{"pending", "decided"} {
		if kind != "membership" {
			res := h.get(b.Client, "/api/v1/orgs/contoso/claim-requests?limit=100&status="+status)
			wantStatus(h.t, res, http.StatusOK)
			for _, r := range decode[api.ClaimRequestList](h.t, res).ClaimRequests {
				if teamID != "" && (r.Team.Id == nil || r.Team.Id.String() != teamID) {
					continue
				}
				put(api.RequestListItem{Kind: api.Claim, ClaimRequest: &r}, r.Status == api.ClaimRequestStatusPending, r.CanDecide, r.CanCancel)
			}
		}
		if kind != "claim" {
			for _, r := range h.membershipRequests(b, "limit=100&status="+status) {
				if teamID != "" && (r.Team.Id == nil || r.Team.Id.String() != teamID) {
					continue
				}
				put(api.RequestListItem{Kind: api.Membership, MembershipRequest: &r}, r.Status == api.ClaimRequestStatusPending, r.CanDecide, r.CanCancel)
			}
		}
	}
	return tabs
}

// sortTime is when a request was decided, or else submitted.
func sortTime(r api.RequestListItem) time.Time {
	if r.ClaimRequest != nil {
		if r.ClaimRequest.DecidedAt != nil {
			return *r.ClaimRequest.DecidedAt
		}
		return r.ClaimRequest.CreatedAt
	}
	if r.MembershipRequest.DecidedAt != nil {
		return *r.MembershipRequest.DecidedAt
	}
	return r.MembershipRequest.CreatedAt
}

// seedMixedRequests puts in requests of both kinds, pending and decided,
// by and for everyone: their own, their Teams', other Teams', a Team since
// deleted, a requester since deleted, and some at the same moment. And
// some in Fabrikam, which Avery also administers.
func (o *requestsOrg) seedMixedRequests() {
	h := o.h
	at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	next := func() time.Time { at = at.Add(time.Hour); return at }
	pay, ops := &o.payments.Id, &o.ops.Id
	blake, dana, erin, gale := &o.blake.accountID, &o.dana.accountID, &o.erin.accountID, &o.gale.accountID
	gone := h.seedAccount("contoso", "Gone Person", "", "")
	gonePtr := &gone
	org := o.orgID
	claim := func(app uuid.UUID, team *uuid.UUID, name string, by *uuid.UUID, status string, when time.Time) {
		h.seedRequest(seededRequest{org: org, app: &app, team: team, teamName: name, by: by, status: status, at: when, decidedBy: &o.avery.accountID})
	}
	join := func(team *uuid.UUID, name string, by *uuid.UUID, status string, when time.Time) {
		h.seedRequest(seededRequest{org: org, team: team, teamName: name, by: by, status: status, at: when, membership: true, decidedBy: blake})
	}
	// Pending claim requests: Payments' by Blake, by Erin and by someone
	// since gone; Operations' by Dana; Gale's for Payments.
	claim(o.payroll.Id, pay, "Payments", blake, "pending", next())
	claim(o.hr.Id, pay, "Payments", erin, "pending", next())
	claim(o.build.Id, pay, "Payments", gonePtr, "pending", next())
	claim(o.export.Id, ops, "Operations", dana, "pending", next())
	same := next()
	claim(o.crm.Id, pay, "Payments", gale, "pending", same)
	// Pending Membership requests: Dana and Gale to join Payments, at the
	// same moment as a claim request, Erin and Blake to join Operations.
	join(pay, "Payments", dana, "pending", same)
	join(pay, "Payments", gale, "pending", next())
	join(ops, "Operations", erin, "pending", next())
	join(ops, "Operations", blake, "pending", next())
	// Decided ones, of every outcome, of a Team since deleted, and by
	// someone since gone.
	for _, status := range []string{"approved", "denied", "cancelled"} {
		claim(o.payroll.Id, pay, "Payments", blake, status, next())
		claim(o.export.Id, ops, "Operations", dana, status, next())
		claim(o.hr.Id, nil, "Old Team", gale, status, next())
		join(pay, "Payments", erin, status, next())
		join(ops, "Operations", gale, status, next())
		join(nil, "Old Team", dana, status, next())
		join(pay, "Payments", nil, status, next())
	}
	h.exec(`DELETE FROM accounts WHERE id = $1`, gone)
	// Fabrikam's, which nobody in Contoso's lists sees.
	h.seedRequest(seededRequest{org: o.fabrikam, team: &o.fabrikamPayments, teamName: "Payments", by: &o.frank.accountID, at: next(), membership: true})
	h.seedRequest(seededRequest{org: o.fabrikam, team: &o.fabrikamPayments, teamName: "Payments", by: &o.frank.accountID, status: "denied", at: next(), membership: true})
}

// TestRequestsAreTheListsByKind holds every tab, for each kind of reader,
// to what the lists by kind give them, as the Requests view split them
// before it paged: the same requests, each as those lists answer it, with
// counts that agree. So who sees and decides which is unchanged.
func TestRequestsAreTheListsByKind(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	o.seedMixedRequests()
	readers := map[string]*browser{"Organization admin": o.avery, "Payments' Team owner": o.blake, "Operations' Team owner": o.dana,
		"Payments' Team member": o.erin, "member on no Team": o.gale}
	for who, b := range readers {
		for _, filter := range []struct{ kind, team string }{
			{}, {kind: "claim"}, {kind: "membership"}, {team: o.payments.Id.String()}, {kind: "membership", team: o.ops.Id.String()},
		} {
			want := h.byKind(b, filter.kind, filter.team)
			query := ""
			if filter.kind != "" {
				query += "&kind=" + filter.kind
			}
			if filter.team != "" {
				query += "&teamId=" + filter.team
			}
			counts := h.requestCounts(b, "contoso", strings.TrimPrefix(query, "&"))
			gotCounts := map[string]int{"decide": counts.ToDecide, "yours": counts.Yours, "teams": counts.Teams, "decided": counts.Decided}
			for tab, wantRows := range want {
				rows, total := h.allRequests(b, "contoso", "limit=2&tab="+tab+query)
				got := map[string]api.RequestListItem{}
				for _, r := range rows {
					got[requestKey(r)] = r
				}
				if !reflect.DeepEqual(got, wantRows) {
					t.Errorf("%s, %s%s: %d requests, want the lists by kind's %d:\ngot  %v\nwant %v", who, tab, query, len(got), len(wantRows), keys(got), keys(wantRows))
				}
				if total != len(wantRows) || gotCounts[tab] != len(wantRows) {
					t.Errorf("%s, %s%s: total %d, counted %d; want %d", who, tab, query, total, gotCounts[tab], len(wantRows))
				}
				// Pending ones oldest first; decided ones newest first.
				for i := 1; i < len(rows); i++ {
					a, b := sortTime(rows[i-1]), sortTime(rows[i])
					if (tab == "decided" && a.Before(b)) || (tab != "decided" && a.After(b)) {
						t.Errorf("%s, %s%s: %s before %s, out of order", who, tab, query, requestKey(rows[i-1]), requestKey(rows[i]))
					}
				}
			}
		}
	}
	// Who sees what, in so many words, so the test can't pass on lists
	// that agree and are both wrong.
	for _, tc := range []struct {
		b                             *browser
		decide, yours, teams, decided int
	}{
		{o.avery, 9, 0, 0, 21},
		// Blake's own claim request, Payments' others, the requests to
		// join Payments he decides, and his own to join Operations.
		{o.blake, 2, 2, 3, 9},
		{o.dana, 2, 2, 0, 9},
		{o.erin, 0, 2, 3, 6},
		{o.gale, 0, 2, 0, 6},
	} {
		if got := h.requestCounts(tc.b, "contoso", ""); got != (api.RequestCounts{ToDecide: tc.decide, Yours: tc.yours, Teams: tc.teams, Decided: tc.decided}) {
			t.Errorf("%s: counts %+v, want %d to decide, %d yours, %d of their Teams', %d decided", fakeOrName(o, tc.b), got, tc.decide, tc.yours, tc.teams, tc.decided)
		}
	}
	// Avery administers Fabrikam too, and sees its requests there, and
	// only there.
	if got := h.requestCounts(o.avery, "fabrikam", ""); got != (api.RequestCounts{ToDecide: 1, Decided: 1}) {
		t.Errorf("Fabrikam's counts: %+v, want 1 to decide and 1 decided", got)
	}
	if got := h.requestCounts(o.avery, "contoso", "teamId="+o.fabrikamPayments.String()); got != (api.RequestCounts{}) {
		t.Errorf("Contoso's counts of Fabrikam's Team: %+v, want none", got)
	}
	for _, tab := range []string{"decide", "decided"} {
		if got := h.requestList(o.avery, "contoso", "tab="+tab+"&q=frank"); got.Total != 0 || len(got.Requests) != 0 {
			t.Errorf("Contoso's %s, searched for Fabrikam's Frank: %d of %d", tab, len(got.Requests), got.Total)
		}
	}
	// Frank isn't in Contoso, and learns nothing of it.
	for _, path := range []string{"/requests", "/requests?tab=decided", "/requests/counts", "/requests?cursor=nope"} {
		wantError(t, h.get(o.frank.Client, "/api/v1/orgs/contoso"+path), http.StatusNotFound, "organization_not_found")
	}
}

func fakeOrName(o *requestsOrg, b *browser) string {
	for name, x := range map[string]*browser{"Avery": o.avery, "Blake": o.blake, "Dana": o.dana, "Erin": o.erin, "Gale": o.gale} {
		if x == b {
			return name
		}
	}
	return "someone"
}

func keys(m map[string]api.RequestListItem) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// TestRequestsCountTrueAtScale seeds 120 pending and 120 decided requests of
// each kind, more than any list returned before it paged, and finds every
// one, counted truly, for an Organization admin; and for a Team owner, only
// their own Teams' (lists-at-scale.md §11).
func TestRequestsCountTrueAtScale(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	// Each app registration has one pending claim request a Team, so 120
	// pending ones need that many pairs. Blake owns every Team, and Gale
	// submits each claim request.
	apps := o.apps
	teams := make([]uuid.UUID, (120+len(apps)-1)/len(apps))
	for i := range teams {
		teams[i] = h.seedTeam(o.orgID, fmt.Sprintf("Scale %02d", i), o.blake.accountID)
	}
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for i := range 120 {
		team := teams[i/len(apps)]
		name := fmt.Sprintf("Scale %02d", i/len(apps))
		app := apps[i%len(apps)].Id
		// Every third shares its moment with the one before, so the order
		// leans on its tie-break.
		if i%3 != 0 {
			at = at.Add(time.Minute)
		}
		h.seedRequest(seededRequest{org: o.orgID, app: &app, team: &team, teamName: name, by: &o.gale.accountID, at: at})
		h.seedRequest(seededRequest{org: o.orgID, app: &app, team: &team, teamName: name, by: &o.gale.accountID, at: at, status: "denied"})
		joiner := h.seedAccount("contoso", fmt.Sprintf("Joiner %03d", i), "", "")
		h.seedRequest(seededRequest{org: o.orgID, team: &teams[0], teamName: "Scale 00", by: &joiner, at: at, membership: true})
		h.seedRequest(seededRequest{org: o.orgID, team: &teams[0], teamName: "Scale 00", by: &joiner, at: at, membership: true, status: "approved"})
	}
	if got := h.requestCounts(o.avery, "contoso", ""); got != (api.RequestCounts{ToDecide: 240, Decided: 240}) {
		t.Errorf("an Organization admin's counts: %+v, want 240 to decide and 240 decided", got)
	}
	for _, tc := range []struct {
		b     *browser
		query string
		want  int
	}{
		{o.avery, "tab=decide&limit=100", 240},
		{o.avery, "tab=decided&limit=100", 240},
		{o.avery, "tab=decide&kind=claim&limit=100", 120},
		{o.avery, "tab=decided&kind=membership&limit=100", 120},
		{o.avery, "tab=decide&q=joiner", 120},
		// Blake decides the requests to join his Team, and sees his Teams'
		// claim requests, which only Organization admins decide.
		{o.blake, "tab=decide&limit=100", 120},
		{o.blake, "tab=teams&limit=100", 120},
		{o.blake, "tab=decided&limit=100", 240},
		{o.gale, "tab=yours&limit=100", 120},
	} {
		rows, total := h.allRequests(tc.b, "contoso", tc.query)
		if len(rows) != tc.want || total != tc.want {
			t.Errorf("%s, %s: reached %d of %d, want all %d", fakeOrName(o, tc.b), tc.query, len(rows), total, tc.want)
		}
		decided := strings.Contains(tc.query, "decided")
		for i := 1; i < len(rows); i++ {
			a, b := sortTime(rows[i-1]), sortTime(rows[i])
			if (decided && a.Before(b)) || (!decided && a.After(b)) {
				t.Errorf("%s, %s: out of order at %d", fakeOrName(o, tc.b), tc.query, i)
			}
		}
	}
	if got := h.requestCounts(o.blake, "contoso", ""); got != (api.RequestCounts{ToDecide: 120, Teams: 120, Decided: 240}) {
		t.Errorf("a Team owner's counts: %+v, want 120 to decide, 120 of his Teams' and 240 decided", got)
	}
	// Erin is on none of these Teams, and sees none of it.
	if got := h.requestCounts(o.erin, "contoso", ""); got != (api.RequestCounts{}) {
		t.Errorf("Erin's counts: %+v, want none", got)
	}
	// A Team's join line: those who may let people join it.
	join := "kind=membership&teamId=" + teams[0].String()
	for b, want := range map[*browser]int{o.avery: 120, o.blake: 120, o.erin: 0, o.dana: 0} {
		if got := h.requestCounts(b, "contoso", join).ToDecide; got != want {
			t.Errorf("%s: %d asking to join Scale 00 to decide, want %d", fakeOrName(o, b), got, want)
		}
	}
}

// TestRequestsSearch finds a request by who asked, its Team, or its app
// registration's name or application ID, by the one search's rules, in the
// tab's own order, and the closest when nothing matches.
func TestRequestsSearch(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := o.h
	at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	zoe := h.seedAccount("contoso", "Zoë Ångström", "", "")
	ana := h.seedAccount("contoso", "Ana Andersson", "", "")
	payroll := h.seedRequest(seededRequest{org: o.orgID, app: &o.payroll.Id, team: &o.payments.Id, teamName: "Payments", by: &o.blake.accountID, at: at})
	export := h.seedRequest(seededRequest{org: o.orgID, app: &o.export.Id, team: &o.ops.Id, teamName: "Operations", by: &o.dana.accountID, at: at.Add(time.Hour)})
	zoeJoin := h.seedRequest(seededRequest{org: o.orgID, team: &o.payments.Id, teamName: "Payments", by: &zoe, at: at.Add(2 * time.Hour), membership: true})
	anaJoin := h.seedRequest(seededRequest{org: o.orgID, team: &o.ops.Id, teamName: "Operations", by: &ana, at: at.Add(3 * time.Hour), membership: true})
	ids := func(l api.RequestList) []uuid.UUID {
		var out []uuid.UUID
		for _, r := range l.Requests {
			if r.ClaimRequest != nil {
				out = append(out, r.ClaimRequest.Id)
			} else {
				out = append(out, r.MembershipRequest.Id)
			}
		}
		return out
	}
	for _, tc := range []struct {
		q    string
		want []uuid.UUID
	}{
		{"payroll", []uuid.UUID{payroll}},
		{"PAYMENTS", []uuid.UUID{payroll, zoeJoin}},
		{"operations", []uuid.UUID{export, anaJoin}},
		{"zoe angstrom", []uuid.UUID{zoeJoin}},
		{"blake", []uuid.UUID{payroll}},
		{"api payments", []uuid.UUID{payroll}},
		{"payments api", []uuid.UUID{payroll}},
		{o.payroll.AppId.String(), []uuid.UUID{payroll}},
		{"anders", []uuid.UUID{anaJoin}},
		{"export dana", []uuid.UUID{export}},
	} {
		got := h.requestList(o.avery, "contoso", "q="+url.QueryEscape(tc.q))
		if !slices.Equal(ids(got), tc.want) || got.Total != len(tc.want) || got.CloseMatches {
			t.Errorf("q=%q: %v (total %d, close %v), want %v", tc.q, ids(got), got.Total, got.CloseMatches, tc.want)
		}
		if n := h.requestCounts(o.avery, "contoso", "q="+url.QueryEscape(tc.q)).ToDecide; n != len(tc.want) {
			t.Errorf("q=%q: counted %d to decide, want %d", tc.q, n, len(tc.want))
		}
	}
	// A typo finds the closest, uncounted and unpaged.
	got := h.requestList(o.avery, "contoso", "q=andersn")
	if !got.CloseMatches || got.Total != 0 || got.NextCursor != nil || !slices.Contains(ids(got), anaJoin) {
		t.Errorf("q=andersn: %v (total %d, close %v), want Ana's request as a close match", ids(got), got.Total, got.CloseMatches)
	}
	// Nothing close: nothing at all. And under 4 characters, no close
	// matches are looked for.
	for _, q := range []string{"qzxqzx", "qzx"} {
		if got := h.requestList(o.avery, "contoso", "q="+q); len(got.Requests) != 0 || got.CloseMatches {
			t.Errorf("q=%s: %v, close %v; want nothing", q, ids(got), got.CloseMatches)
		}
	}
	// A search keeps to what the reader sees: Erin, on Payments, finds
	// Payments' claim request, and not the request to join it, which only
	// its Team owners see.
	if got := h.requestList(o.erin, "contoso", "tab=teams&q=payments"); !slices.Equal(ids(got), []uuid.UUID{payroll}) {
		t.Errorf("Erin's search for payments: %v, want only Payments' claim request", ids(got))
	}
	if got := h.requestList(o.erin, "contoso", "tab=teams&q=zoe"); len(got.Requests) != 0 || got.CloseMatches {
		t.Errorf("Erin's search for Zoë: %v, want nothing", ids(got))
	}
}

// TestListRequestsValidation refuses a tab, kind, limit, search or cursor
// out of bounds with a 400, never a 500, also with countOnly; and the lists
// by kind take 25 by default and 100 at most, as every list does.
func TestListRequestsValidation(t *testing.T) {
	parallel(t)
	o := newRequestsOrg(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := h.browserFor(o.blake.accountID)
	for _, path := range []string{"/requests?", "/requests/counts?"} {
		for _, q := range []string{
			"q=" + strings.Repeat("x", 201), "kind=both",
			// Text Postgres can't store.
			"q=%00", "q=pay%FF",
		} {
			wantError(t, h.get(b.Client, "/api/v1/orgs/contoso"+path+q), http.StatusBadRequest, "bad_request")
		}
		wantStatus(t, h.get(b.Client, "/api/v1/orgs/contoso"+path+"q="+strings.Repeat("x", 200)), http.StatusOK)
	}
	path := "/api/v1/orgs/contoso/requests?"
	for _, q := range []string{"tab=all", "limit=0", "limit=101", "limit=ten", "countOnly=yes"} {
		wantError(t, h.get(b.Client, path+q), http.StatusBadRequest, "bad_request")
	}
	wantError(t, h.get(b.Client, path+"countOnly=true&limit=101"), http.StatusBadRequest, "bad_request")
	wantError(t, h.get(b.Client, path+"countOnly=true&cursor=12345"), http.StatusBadRequest, "invalid_cursor")
	wantError(t, h.get(b.Client, path+"cursor="+url.QueryEscape("a b!")), http.StatusBadRequest, "invalid_cursor")

	at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	for i := range 30 {
		joiner := o.h.seedAccount("contoso", fmt.Sprintf("Joiner %02d", i), "", "")
		o.h.seedRequest(seededRequest{org: o.orgID, team: &o.payments.Id, teamName: "Payments", by: &joiner, at: at.Add(time.Duration(i) * time.Minute), membership: true})
		o.h.seedRequest(seededRequest{org: o.orgID, team: &o.payments.Id, teamName: "Payments", by: &joiner, status: "denied", at: at, membership: true})
	}
	// With no tab, To decide; with no limit, 25.
	first := decode[api.RequestList](t, h.get(b.Client, path))
	if len(first.Requests) != 25 || first.NextCursor == nil || first.Total != 30 {
		t.Fatalf("with no tab or limit: %d requests (total %d, next %v), want 25 of 30, and a next page", len(first.Requests), first.Total, first.NextCursor)
	}
	// A cursor is for its own tab, kind, Team and search.
	cursor := url.QueryEscape(*first.NextCursor)
	wantStatus(t, h.get(b.Client, path+"tab=decide&cursor="+cursor), http.StatusOK)
	for _, other := range []string{"tab=decided", "tab=teams", "kind=membership", "teamId=" + o.payments.Id.String(), "q=joiner"} {
		wantError(t, h.get(b.Client, path+other+"&cursor="+cursor), http.StatusBadRequest, "invalid_cursor")
	}
	// A Team's member list's cursor isn't one either.
	teamPage := decode[api.TeamMemberList](t, h.get(b.Client, teamPath("contoso", o.payments.Id)+"/members?limit=1"))
	if teamPage.NextCursor != nil {
		wantError(t, h.get(b.Client, path+"cursor="+url.QueryEscape(*teamPage.NextCursor)), http.StatusBadRequest, "invalid_cursor")
	}
	// countOnly counts, and lists nothing.
	if got := decode[api.RequestList](t, h.get(b.Client, path+"tab=decided&countOnly=true")); got.Total != 30 || len(got.Requests) != 0 || got.NextCursor != nil {
		t.Errorf("countOnly: %d requests of %d (next %v), want none of 30", len(got.Requests), got.Total, got.NextCursor)
	}

	// The lists by kind: 25 by default, 100 at most.
	for _, list := range []string{"claim-requests", "membership-requests"} {
		wantError(t, h.get(b.Client, "/api/v1/orgs/contoso/"+list+"?limit=101"), http.StatusBadRequest, "bad_request")
		wantStatus(t, h.get(b.Client, "/api/v1/orgs/contoso/"+list+"?limit=100"), http.StatusOK)
	}
	if got := h.membershipRequests(b, "status=decided"); len(got) != 25 {
		t.Errorf("Membership requests with no limit: %d, want 25", len(got))
	}
}
