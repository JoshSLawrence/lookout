package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// A Team's members, a page at a time (lists-at-scale.md §6.2, §9): GET
// teams/{id}/members pages by cursor and searches by the one search's
// rules, Team owners first, for the Team's own members and Organization
// admins only, as before (ADR-0012).

// teamMemberList is one page of Payments' members, as b asks for it.
func (o *memberDirectoryOrg) teamMemberList(t *testing.T, b *browser, query string) api.TeamMemberList {
	t.Helper()
	res := o.h.get(b.Client, teamPath("contoso", o.payments.Id)+"/members?"+query)
	wantStatus(t, res, http.StatusOK)
	return decode[api.TeamMemberList](t, res)
}

func teamMemberNames(l api.TeamMemberList) []string {
	out := make([]string, len(l.Members))
	for i, m := range l.Members {
		out[i] = m.Account.DisplayName
	}
	return out
}

// onTeam puts an Account on a Team with a role, as adding them would.
func (h *harness) onTeam(teamID, accountID uuid.UUID, role api.TeamRole) {
	h.t.Helper()
	h.exec(`INSERT INTO team_members (team_id, organization_id, account_id, role)
		SELECT id, organization_id, $2, $3 FROM teams WHERE id = $1`, teamID, accountID, string(role))
}

// TestListTeamMembersIsForTheTeam keeps a Team's member list for its own
// members and Organization admins, whatever is asked of it: a search, a
// count, a page, close matches or a bad cursor, which someone else never
// learns is bad.
func TestListTeamMembersIsForTheTeam(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := o.h
	for i := range 30 {
		h.onTeam(o.payments.Id, h.seedAccount("contoso", fmt.Sprintf("Bulk Person %02d", i), "", ""), api.TeamRoleMember)
	}
	page := o.teamMemberList(t, o.avery, "limit=2")
	if page.NextCursor == nil {
		t.Fatal("no next page")
	}
	path := teamPath("contoso", o.payments.Id) + "/members?"
	queries := []string{
		"", "q=dana", "countOnly=true", "q=dana&countOnly=true", "limit=2&cursor=" + *page.NextCursor,
		"q=persn%20bulk", "cursor=nope",
	}
	for _, query := range queries {
		// Erin is in Contoso, and not on the Team.
		res := h.get(o.erin.Client, path+query)
		wantError(t, res, http.StatusForbidden, "team_member_required")
		if strings.Contains(string(res.Body), "Bulk Person") || strings.Contains(string(res.Body), "Dana") {
			t.Errorf("%q shows someone off the Team its members:\n%s", query, res.Body)
		}
		// Another Organization's member doesn't learn it exists.
		wantError(t, h.get(o.frank.Client, path+query), http.StatusNotFound, "organization_not_found")
	}
	// A Team that isn't there is a 404, whatever is asked.
	for _, query := range []string{"", "q=dana", "cursor=nope"} {
		wantError(t, h.get(o.avery.Client, teamPath("contoso", uuid.New())+"/members?"+query), http.StatusNotFound, "team_not_found")
	}
	// Its Team owner, a Team member and an Organization admin who isn't on
	// it all see it, searched and counted.
	for _, who := range []*browser{o.blake, o.dana, o.avery} {
		got := o.teamMemberList(t, who, "q=bulk&limit=5")
		if got.Total != 30 || len(got.Members) != 5 || got.NextCursor == nil {
			t.Errorf("a search for bulk: %d members of %d (next %v), want 5 of 30, and a next page", len(got.Members), got.Total, got.NextCursor)
		}
		if got := o.teamMemberList(t, who, "countOnly=true"); got.Total != 32 || len(got.Members) != 0 {
			t.Errorf("countOnly: %d members, total %d; want none, of 32", len(got.Members), got.Total)
		}
	}
	// Only Organization admins see last sign-ins in it.
	if res := h.get(o.dana.Client, path+"q=bulk"); strings.Contains(string(res.Body), "lastSignInAt") {
		t.Errorf("a Team member sees last sign-ins:\n%s", res.Body)
	}
	if got := o.teamMemberList(t, o.avery, "q=bulk&limit=1"); got.Members[0].LastSignInAt == nil {
		t.Errorf("an Organization admin doesn't see last sign-ins: %+v", got.Members[0])
	}
}

// TestListTeamMembersValidation refuses a limit, search or cursor out of
// bounds with a 400, never a 500, also with countOnly.
func TestListTeamMembersValidation(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := h.browserFor(o.blake.accountID)
	path := teamPath("contoso", o.payments.Id) + "/members?"
	for _, q := range []string{
		"q=" + strings.Repeat("x", 201), "limit=0", "limit=101", "limit=ten", "countOnly=yes",
		// Text Postgres can't store.
		"q=%00", "q=pay%FF",
	} {
		wantError(t, h.get(b.Client, path+q), http.StatusBadRequest, "bad_request")
	}
	// countOnly still checks limit and cursor, and then ignores them.
	wantError(t, h.get(b.Client, path+"countOnly=true&limit=101"), http.StatusBadRequest, "bad_request")
	wantError(t, h.get(b.Client, path+"countOnly=true&cursor=12345"), http.StatusBadRequest, "invalid_cursor")
	wantError(t, h.get(b.Client, path+"cursor="+url.QueryEscape("a b!")), http.StatusBadRequest, "invalid_cursor")
	// 200 characters is the one search's most; with none, the limit is 25.
	wantStatus(t, h.get(b.Client, path+"q="+strings.Repeat("x", 200)), http.StatusOK)
	for i := range 30 {
		o.h.onTeam(o.payments.Id, o.h.seedAccount("contoso", fmt.Sprintf("Bulk Person %02d", i), "", ""), api.TeamRoleMember)
	}
	if got := decode[api.TeamMemberList](t, h.get(b.Client, path)); len(got.Members) != 25 || got.NextCursor == nil || got.Total != 32 {
		t.Errorf("with no limit: %d members (total %d, next %v), want 25 of 32, and a next page", len(got.Members), got.Total, got.NextCursor)
	}
}

// TestListTeamMembersPages walks a Team's members page by page, plain and
// searched: Team owners first, then by name; every member comes once, in
// order, with the same total on each page; a member added between two
// pages neither repeats nor hides one; and a cursor works only for the
// Team and the search that gave it out (lists-at-scale.md §11, D7).
func TestListTeamMembersPages(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := o.h
	// Payments has Blake Member, its Team owner, and Dana Invitee. Of these
	// 30, every fifth is a Team owner too.
	var owners, members []string
	for n := 1; n <= 30; n++ {
		name := fmt.Sprintf("Person %02d", n)
		role := api.TeamRoleMember
		if n%5 == 0 {
			role = api.TeamRoleOwner
			owners = append(owners, name)
		} else {
			members = append(members, name)
		}
		h.onTeam(o.payments.Id, h.seedAccount("contoso", name, "", ""), role)
	}
	// Someone in Contoso who isn't on the Team, whose name would sort among them.
	h.seedAccount("contoso", "Person 00", "", "")
	all := slices.Concat([]string{"Blake Member"}, owners, []string{"Dana Invitee"}, members)

	walk := func(query string, limit, total int, before func(), then int) []string {
		t.Helper()
		var names []string
		cursor := ""
		for page := 1; ; page++ {
			if page > total/limit+2 {
				t.Fatalf("%q: still a next page after %d pages of %d", query, page-1, limit)
			}
			got := o.teamMemberList(t, o.dana, query+"&limit="+strconv.Itoa(limit)+cursor)
			if got.Total != total || got.CloseMatches || got.Members == nil {
				t.Fatalf("%q, page %d: total %d, closeMatches %v; want %d, false", query, page, got.Total, got.CloseMatches, total)
			}
			names = append(names, teamMemberNames(got)...)
			if got.NextCursor == nil {
				if len(got.Members) == 0 || len(got.Members) > limit {
					t.Fatalf("%q, page %d: %d members on the last page, want 1 to %d", query, page, len(got.Members), limit)
				}
				return names
			}
			if len(got.Members) != limit {
				t.Fatalf("%q, page %d: %d members before the last page, want %d", query, page, len(got.Members), limit)
			}
			cursor = "&cursor=" + *got.NextCursor
			if page == 1 && before != nil {
				before()
				total = then
			}
		}
	}

	// Team owners first, then by name, 4 at a time, so a page ends among
	// the Team owners and another crosses from them to the members.
	if got := walk("", 4, len(all), nil, 0); !slices.Equal(got, all) {
		t.Errorf("by role and name: %q, want %q", got, all)
	}
	// Searched, ranked across pages: the names that start with "person 1"
	// (tier 1), Team owners first, then those that have both words
	// elsewhere (tier 4), Team owners first.
	ranked := []string{"Person 10", "Person 15", "Person 11", "Person 12", "Person 13", "Person 14", "Person 16", "Person 17", "Person 18", "Person 19",
		"Person 01", "Person 21"}
	if got := walk("q="+url.QueryEscape("person 1"), 3, len(ranked), nil, 0); !slices.Equal(got, ranked) {
		t.Errorf("searched: %q, want %q", got, ranked)
	}
	// A member added after the first page, before where it ends, isn't
	// listed, and moves nothing; one added after it is, in its place, and a
	// Team owner added after it comes among the Team owners.
	want := slices.Clone(all)
	want = slices.Insert(want, slices.Index(want, "Person 30")+1, "Person 31 Owner")
	want = slices.Insert(want, slices.Index(want, "Person 08")+1, "Person 08a")
	got := walk("", 4, len(all), func() {
		h.onTeam(o.payments.Id, h.seedAccount("contoso", "Aaron First", "", ""), api.TeamRoleOwner)
		h.onTeam(o.payments.Id, h.seedAccount("contoso", "Person 08a", "", ""), api.TeamRoleMember)
		h.onTeam(o.payments.Id, h.seedAccount("contoso", "Person 31 Owner", "", ""), api.TeamRoleOwner)
	}, len(all)+3)
	if !slices.Equal(got, want) {
		t.Errorf("with members added after the first page: %q, want %q", got, want)
	}

	// Team members who share a name and a role are ordered by ID, so a page
	// that ends among them neither repeats nor skips one, plain and
	// searched.
	for range 7 {
		h.onTeam(o.payments.Id, h.seedAccount("contoso", "Kim Lee", "", ""), api.TeamRoleMember)
	}
	for _, query := range []string{"", "q=" + url.QueryEscape("kim lee"), "q=ki"} {
		var ids []string
		cursor := ""
		for page := 0; ; page++ {
			if page == 30 {
				t.Fatalf("%q: still a next page after 30", query)
			}
			got := o.teamMemberList(t, o.dana, query+"&limit=3"+cursor)
			for _, m := range got.Members {
				if m.Account.DisplayName == "Kim Lee" {
					ids = append(ids, m.Account.Id.String())
				}
			}
			if got.NextCursor == nil {
				break
			}
			cursor = "&cursor=" + *got.NextCursor
		}
		if unique := slices.Compact(slices.Sorted(slices.Values(ids))); len(ids) != 7 || len(unique) != 7 {
			t.Errorf("%q, 3 at a time: %d Kim Lees, %d of them different; want 7", query, len(ids), len(unique))
		}
	}

	// A cursor is only for the Team and the search that gave it out.
	plain := o.teamMemberList(t, o.dana, "limit=5")
	searched := o.teamMemberList(t, o.dana, "q=person&limit=5")
	billing := h.createTeam(o.dana, "contoso", "Billing")
	for n := 1; n <= 6; n++ {
		h.onTeam(billing.Id, h.seedAccount("contoso", fmt.Sprintf("Biller %02d", n), "", ""), api.TeamRoleMember)
	}
	billingPage := decode[api.TeamMemberList](t, h.get(o.dana.Client, teamPath("contoso", billing.Id)+"/members?limit=2"))
	members2 := decode[api.MemberList](t, h.get(o.avery.Client, "/api/v1/orgs/contoso/members?limit=1"))
	teams := decode[api.TeamList](t, h.get(o.avery.Client, "/api/v1/orgs/contoso/teams?limit=1"))
	if billingPage.NextCursor == nil || members2.NextCursor == nil || teams.NextCursor == nil {
		t.Fatal("no next page of Billing's members, of the member directory or of Teams")
	}
	for _, query := range []string{
		"q=person&cursor=" + *plain.NextCursor,
		"cursor=" + *searched.NextCursor,
		"q=persons&cursor=" + *searched.NextCursor,
		// Another Team's, the member directory's and the Teams list's, of
		// the same shape.
		"cursor=" + *billingPage.NextCursor,
		"cursor=" + *members2.NextCursor,
		"cursor=" + *teams.NextCursor,
		// Changed.
		"cursor=" + strings.ToUpper(*plain.NextCursor),
		"cursor=" + (*plain.NextCursor)[:len(*plain.NextCursor)-4],
		"cursor=12345",
	} {
		wantError(t, h.get(o.dana.Client, teamPath("contoso", o.payments.Id)+"/members?"+query), http.StatusBadRequest, "invalid_cursor")
	}
	// And a Team's member list's cursor isn't the member directory's or the
	// Teams list's.
	wantError(t, h.get(o.avery.Client, "/api/v1/orgs/contoso/members?cursor="+*plain.NextCursor), http.StatusBadRequest, "invalid_cursor")
	wantError(t, h.get(o.avery.Client, "/api/v1/orgs/contoso/teams?cursor="+*plain.NextCursor), http.StatusBadRequest, "invalid_cursor")
}

// TestListTeamMembersCraftedCursor refuses a cursor whose role rank, tier
// or name Lookout couldn't have given out, with a 400, never a 500; and
// the role rank a Team's member list gives out isn't taken by the lists
// that have none.
func TestListTeamMembersCraftedCursor(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	for n := 1; n <= 4; n++ {
		o.h.onTeam(o.payments.Id, o.h.seedAccount("contoso", fmt.Sprintf("Person %02d", n), "", ""), api.TeamRoleMember)
	}
	crafter := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := crafter.browserFor(o.dana.accountID)
	list := func(query string) *response {
		return crafter.get(b.Client, teamPath("contoso", o.payments.Id)+"/members?"+query)
	}
	// Blake, the Team owner, is first: past him, the cursor's role rank is
	// the Team owners', which encodes as none.
	first := decode[api.TeamMemberList](t, list("limit=1"))
	second := decode[api.TeamMemberList](t, list("limit=1&cursor="+*first.NextCursor))
	if first.NextCursor == nil || second.NextCursor == nil || teamMemberNames(second)[0] != "Dana Invitee" {
		t.Fatalf("pages of one: %v then %v, want Blake then Dana, each with a next page", teamMemberNames(first), teamMemberNames(second))
	}
	// Past Dana, a Team member, it's 1.
	wantStatus(t, list("limit=1&cursor="+withCursorField(t, *second.NextCursor, "r", 1, true)), http.StatusOK)
	for what, cursor := range map[string]string{
		"a role rank past the last":         withCursorField(t, *second.NextCursor, "r", 2, false),
		"a negative role rank":              withCursorField(t, *second.NextCursor, "r", -1, false),
		"a role rank an integer can't hold": withCursorField(t, *second.NextCursor, "r", json.Number("3000000000"), false),
		"a tier past the last":              withCursorField(t, *second.NextCursor, "t", 5, false),
		"a name with a NUL":                 withCursorName(t, *second.NextCursor, "dana\u0000 invitee"),
		"a name of 5,000 letters":           withCursorName(t, *second.NextCursor, strings.Repeat("a", 5000)),
		"no ID":                             withCursorField(t, *second.NextCursor, "i", "00000000-0000-0000-0000-000000000000", true),
		"another field":                     withCursorField(t, *second.NextCursor, "x", 1, false),
	} {
		res := list("limit=1&cursor=" + cursor)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("a cursor with %s: status %d, want 400", what, res.StatusCode)
			continue
		}
		wantError(t, res, http.StatusBadRequest, "invalid_cursor")
	}
	// The member directory and the Teams list refuse a role rank.
	admin := crafter.browserFor(o.avery.accountID)
	dir := decode[api.MemberList](t, crafter.get(admin.Client, "/api/v1/orgs/contoso/members?limit=1"))
	o.h.createTeam(o.avery, "contoso", "Billing")
	teams := decode[api.TeamList](t, crafter.get(admin.Client, "/api/v1/orgs/contoso/teams?limit=1"))
	if dir.NextCursor == nil || teams.NextCursor == nil {
		t.Fatal("no next page of members or Teams")
	}
	wantError(t, crafter.get(admin.Client, "/api/v1/orgs/contoso/members?limit=1&cursor="+withCursorField(t, *dir.NextCursor, "r", 1, false)), http.StatusBadRequest, "invalid_cursor")
	wantError(t, crafter.get(admin.Client, "/api/v1/orgs/contoso/teams?limit=1&cursor="+withCursorField(t, *teams.NextCursor, "r", 1, false)), http.StatusBadRequest, "invalid_cursor")
}

// TestListTeamMembersSearch searches a Team's members by the one search's
// rules, and, when nothing matches, lists the closest of them instead:
// never anyone off the Team.
func TestListTeamMembersSearch(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := o.h
	on := func(name, email, username string, role api.TeamRole) {
		h.onTeam(o.payments.Id, h.seedAccount("contoso", name, email, username), role)
	}
	on("Zoë Müller", "zoe@fabrikam.example", "", api.TeamRoleMember)
	on("Prepay Person", "", "", api.TeamRoleMember)
	on("Quentin Quill", "payroll@contoso.example", "", api.TeamRoleMember)
	on("Mobile Pay", "", "", api.TeamRoleMember)
	on("Payton Pierce", "", "", api.TeamRoleMember)
	on("Paysley Owner", "", "", api.TeamRoleOwner)
	on("Pay", "", "", api.TeamRoleMember)
	on("Ana Andersson", "", "", api.TeamRoleMember)
	on("Riley Byusername", "", "R.Handle@contoso.example", api.TeamRoleMember)
	for n := 1; n <= 24; n++ {
		on(fmt.Sprintf("Billing %02d", n), "", "", api.TeamRoleMember)
	}
	// In Contoso, off the Team, and in another Organization, names that
	// would match.
	h.seedAccount("contoso", "Payne Outside", "", "")
	h.seedAccount("contoso", "Ana Anderssen", "", "")
	h.seedAccount("fabrikam", "Ana Andersen", "", "")

	q := func(s string) string { return "q=" + url.QueryEscape(s) }
	for _, tc := range []struct {
		query        string
		want         []string
		total        int
		closeMatches bool
	}{
		// Accents and case are ignored, on both sides, and words match in
		// any order, in any field.
		{q("MULLER"), []string{"Zoë Müller"}, 1, false},
		{q("müller zoe"), []string{"Zoë Müller"}, 1, false},
		{q("zoe fabrikam"), []string{"Zoë Müller"}, 1, false},
		{q("r.handle"), []string{"Riley Byusername"}, 1, false},
		// Ranked: the name is it, starts with it (Team owners first), has a
		// word that starts with it, contains it, then a match in another
		// field; never Payne, who isn't on the Team.
		{q("pay"), []string{"Pay", "Paysley Owner", "Payton Pierce", "Mobile Pay", "Prepay Person", "Quentin Quill"}, 6, false},
		// For "pa", no name is it, so the three that start with it are one
		// tier, the Team owner first.
		{q("pa"), []string{"Paysley Owner", "Pay", "Payton Pierce", "Mobile Pay", "Prepay Person", "Quentin Quill"}, 6, false},
		// Nothing matches 4 characters or more: the closest on the Team,
		// not counted or paged.
		{q("andersn"), []string{"Ana Andersson"}, 0, true},
		// Fewer than 4: none.
		{q("qzx"), []string{}, 0, false},
		// Nothing close.
		{q("qzxwv"), []string{}, 0, false},
	} {
		got := o.teamMemberList(t, o.dana, tc.query)
		if !slices.Equal(teamMemberNames(got), tc.want) || got.Total != tc.total || got.CloseMatches != tc.closeMatches || got.NextCursor != nil {
			t.Errorf("%q: %q (total %d, closeMatches %v, next %v), want %q (total %d, closeMatches %v, no next)",
				tc.query, teamMemberNames(got), got.Total, got.CloseMatches, got.NextCursor, tc.want, tc.total, tc.closeMatches)
		}
	}
	// countOnly counts, and lists nothing: neither the members that match
	// nor close ones.
	for _, tc := range []struct {
		query string
		total int
	}{
		{"countOnly=true", 35},
		{q("pay") + "&countOnly=true", 6},
		{q("andersn") + "&countOnly=true", 0},
		{q("billing") + "&countOnly=true&limit=5", 24},
	} {
		got := o.teamMemberList(t, o.dana, tc.query)
		if len(got.Members) != 0 || got.Members == nil || got.Total != tc.total || got.CloseMatches || got.NextCursor != nil {
			t.Errorf("%q: %d members (total %d, closeMatches %v, next %v), want none, total %d, no close matches, no next",
				tc.query, len(got.Members), got.Total, got.CloseMatches, got.NextCursor, tc.total)
		}
	}
	// At most 20 close matches, nearest first, whatever the limit.
	got := o.teamMemberList(t, o.dana, q("billinng")+"&limit=5")
	if len(got.Members) != 20 || !got.CloseMatches || got.Total != 0 || got.NextCursor != nil {
		t.Errorf("close matches for billinng: %d members (closeMatches %v, total %d), want 20 close matches", len(got.Members), got.CloseMatches, got.Total)
	}
	// Each row is the member as the Team has them: their Team role, and
	// when they were added.
	page := o.teamMemberList(t, o.dana, q("paysley"))
	if len(page.Members) != 1 || page.Members[0].Role != api.TeamRoleOwner || page.Members[0].AddedAt.IsZero() {
		t.Errorf("Paysley's row: %+v, want a Team owner, with when they were added", page.Members)
	}
}
