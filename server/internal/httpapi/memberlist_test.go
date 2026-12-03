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

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// The member directory, a page at a time (lists-at-scale.md §6.1, §9):
// GET /members pages by cursor and searches by the one search's rules, for
// Organization admins only, as before (ADR-0012).

// memberList is one page of the member directory, as Avery, an
// Organization admin, asks for it.
func (o *memberDirectoryOrg) memberList(t *testing.T, query string) api.MemberList {
	t.Helper()
	res := o.h.get(o.avery.Client, "/api/v1/orgs/contoso/members?"+query)
	wantStatus(t, res, http.StatusOK)
	return decode[api.MemberList](t, res)
}

func memberNames(l api.MemberList) []string {
	out := make([]string, len(l.Members))
	for i, m := range l.Members {
		out[i] = m.Account.DisplayName
	}
	return out
}

// TestListMembersIsForOrganizationAdmins keeps the member directory for
// Organization admins, whatever is asked of it: a search, a count, a page,
// or a bad cursor, which a member who isn't one never learns is bad.
func TestListMembersIsForOrganizationAdmins(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := o.h
	for i := range 30 {
		h.seedAccount("contoso", fmt.Sprintf("Bulk Person %02d", i), "", "")
	}
	page := o.memberList(t, "limit=2")
	if page.NextCursor == nil {
		t.Fatal("no next page")
	}
	for _, query := range []string{
		"", "q=blake", "countOnly=true", "q=blake&countOnly=true", "limit=2&cursor=" + *page.NextCursor,
		"q=andersn", "cursor=nope",
	} {
		for _, who := range []*browser{o.blake, o.dana, o.erin} {
			res := h.get(who.Client, "/api/v1/orgs/contoso/members?"+query)
			wantError(t, res, http.StatusForbidden, "organization_admin_required")
			if strings.Contains(string(res.Body), "Bulk Person") || strings.Contains(string(res.Body), "Erin") {
				t.Errorf("%q shows a member who isn't an Organization admin a member:\n%s", query, res.Body)
			}
		}
		// Another Organization's member doesn't learn it exists.
		wantError(t, h.get(o.frank.Client, "/api/v1/orgs/contoso/members?"+query), http.StatusNotFound, "organization_not_found")
	}
	// Frank, Fabrikam's admin now, sees only Fabrikam's members.
	h.exec(`UPDATE organization_members SET role = 'admin' WHERE account_id = $1`, o.frank.accountID)
	res := h.get(o.frank.Client, "/api/v1/orgs/fabrikam/members?q=bulk")
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.MemberList](t, res); got.Total != 0 || len(got.Members) != 0 {
		t.Errorf("Fabrikam's search for bulk: %v (total %d), want none of Contoso's", memberNames(got), got.Total)
	}
	got := decode[api.MemberList](t, h.get(o.frank.Client, "/api/v1/orgs/fabrikam/members"))
	if !slices.Equal(memberNames(got), []string{"Avery Operator", "Frank Fabrikam"}) || got.Total != 2 {
		t.Errorf("Fabrikam's members: %v (total %d), want Avery and Frank", memberNames(got), got.Total)
	}
}

// TestListMembersValidation refuses a limit, search or cursor out of
// bounds with a 400, never a 500, also with countOnly.
func TestListMembersValidation(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := h.browserFor(o.avery.accountID)
	for _, q := range []string{
		"q=" + strings.Repeat("x", 201), "limit=0", "limit=101", "limit=ten", "countOnly=yes",
		// Text Postgres can't store.
		"q=%00", "q=pay%FF",
	} {
		wantError(t, h.get(b.Client, "/api/v1/orgs/contoso/members?"+q), http.StatusBadRequest, "bad_request")
	}
	// countOnly still checks limit and cursor, and then ignores them.
	wantError(t, h.get(b.Client, "/api/v1/orgs/contoso/members?countOnly=true&limit=101"), http.StatusBadRequest, "bad_request")
	wantError(t, h.get(b.Client, "/api/v1/orgs/contoso/members?countOnly=true&cursor=12345"), http.StatusBadRequest, "invalid_cursor")
	// A cursor of characters no cursor has is refused as any other that
	// Lookout didn't give out.
	wantError(t, h.get(b.Client, "/api/v1/orgs/contoso/members?cursor="+url.QueryEscape("a b!")), http.StatusBadRequest, "invalid_cursor")
	// 200 characters is the one search's most; with none, the limit is 25.
	wantStatus(t, h.get(b.Client, "/api/v1/orgs/contoso/members?q="+strings.Repeat("x", 200)), http.StatusOK)
	for i := range 30 {
		o.h.seedAccount("contoso", fmt.Sprintf("Bulk Person %02d", i), "", "")
	}
	if got := decode[api.MemberList](t, h.get(b.Client, "/api/v1/orgs/contoso/members")); len(got.Members) != 25 || got.NextCursor == nil || got.Total != 34 {
		t.Errorf("with no limit: %d members (total %d, next %v), want 25 of 34, and a next page", len(got.Members), got.Total, got.NextCursor)
	}
}

// TestListMembersPages walks the member directory page by page, plain and
// searched: every member comes once, in order, with the same total on each
// page; a member added between two pages neither repeats nor hides one; and
// a cursor works only for the list that gave it out (lists-at-scale.md §11).
func TestListMembersPages(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := o.h
	// Contoso has Avery Operator, Blake Member, Dana Invitee and Erin
	// Outsider; these 40 sort after them, by folded name.
	all := []string{"Avery Operator", "Blake Member", "Dana Invitee", "Erin Outsider"}
	for n := 1; n <= 40; n++ {
		name := fmt.Sprintf("Person %02d", n)
		all = append(all, name)
		h.seedAccount("contoso", name, "", "")
	}
	// walk reads every page of query, limit at a time, and returns the
	// names in order, checking each page's total and that only the last has
	// no next page. before runs between the first page and the second,
	// after which the total is then.
	walk := func(query string, limit, total int, before func(), then int) []string {
		t.Helper()
		var names []string
		cursor := ""
		for page := 1; ; page++ {
			// More pages than the members could fill: the cursor isn't moving on.
			if page > total/limit+2 {
				t.Fatalf("%q: still a next page after %d pages of %d", query, page-1, limit)
			}
			got := o.memberList(t, query+"&limit="+strconv.Itoa(limit)+cursor)
			if got.Total != total || got.CloseMatches || got.Members == nil {
				t.Fatalf("%q, page %d: total %d, closeMatches %v; want %d, false", query, page, got.Total, got.CloseMatches, total)
			}
			names = append(names, memberNames(got)...)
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

	// By name, 7 at a time.
	if got := walk("", 7, len(all), nil, 0); !slices.Equal(got, all) {
		t.Errorf("by name: %q, want %q", got, all)
	}
	// Searched, ranked across pages: the names that start with "person 1"
	// (tier 1), then those that have both words elsewhere (tier 4).
	ranked := []string{"Person 10", "Person 11", "Person 12", "Person 13", "Person 14", "Person 15", "Person 16", "Person 17", "Person 18", "Person 19",
		"Person 01", "Person 21", "Person 31"}
	if got := walk("q="+url.QueryEscape("person 1"), 4, len(ranked), nil, 0); !slices.Equal(got, ranked) {
		t.Errorf("searched: %q, want %q", got, ranked)
	}
	// A short search, which reads the Organization's members first, pages
	// and ranks the same way: the names that start with "pe", then the one
	// that has it elsewhere.
	short := append(slices.Clone(all[4:]), "Avery Operator")
	if got := walk("q=pe", 5, len(short), nil, 0); !slices.Equal(got, short) {
		t.Errorf("searched for pe: %q, want %q", got, short)
	}
	// A member added after the first page, before where it ends, isn't
	// listed, and moves nothing; one added after it is, in its place.
	added := slices.Insert(slices.Clone(all), 12, "Person 08a")
	got := walk("", 7, len(all), func() {
		h.seedAccount("contoso", "Aaron First", "", "")
		h.seedAccount("contoso", "Person 08a", "", "")
	}, len(all)+2)
	if !slices.Equal(got, added) {
		t.Errorf("with members added after the first page: %q, want %q", got, added)
	}

	// Members who share a name are ordered by ID, so a page that ends
	// among them neither repeats nor skips one, plain and searched.
	for range 7 {
		h.seedAccount("contoso", "Kim Lee", "", "")
	}
	ids := func(query string, limit int) []string {
		t.Helper()
		var out []string
		cursor := ""
		for page := 0; page < 20; page++ {
			got := o.memberList(t, query+"&limit="+strconv.Itoa(limit)+cursor)
			for _, m := range got.Members {
				if m.Account.DisplayName == "Kim Lee" {
					out = append(out, m.Account.Id.String())
				}
			}
			if got.NextCursor == nil {
				return out
			}
			cursor = "&cursor=" + *got.NextCursor
		}
		t.Fatalf("%q: still a next page after 20", query)
		return nil
	}
	for _, query := range []string{"", "q=" + url.QueryEscape("kim lee"), "q=ki"} {
		got := ids(query, 3)
		if unique := slices.Compact(slices.Sorted(slices.Values(got))); len(got) != 7 || len(unique) != 7 {
			t.Errorf("%q, 3 at a time: %d Kim Lees, %d of them different; want 7", query, len(got), len(unique))
		}
	}

	// A cursor is only for the list that gave it out.
	plain := o.memberList(t, "limit=5")
	searched := o.memberList(t, "q=person&limit=5")
	h.createTeam(o.avery, "contoso", "Payroll")
	teams := decode[api.TeamList](t, h.get(o.avery.Client, "/api/v1/orgs/contoso/teams?limit=1"))
	if teams.NextCursor == nil {
		t.Fatal("no next page of Teams")
	}
	for _, query := range []string{
		"q=person&cursor=" + *plain.NextCursor,
		"cursor=" + *searched.NextCursor,
		"q=persons&cursor=" + *searched.NextCursor,
		// A Teams list's, of the same shape.
		"cursor=" + *teams.NextCursor,
		// Changed, and an audit log's.
		"cursor=" + strings.ToUpper(*plain.NextCursor),
		"cursor=" + (*plain.NextCursor)[:len(*plain.NextCursor)-4],
		"cursor=12345",
	} {
		wantError(t, h.get(o.avery.Client, "/api/v1/orgs/contoso/members?"+query), http.StatusBadRequest, "invalid_cursor")
	}
	// The members list's cursor isn't the Teams list's either.
	wantError(t, h.get(o.avery.Client, "/api/v1/orgs/contoso/teams?cursor="+*plain.NextCursor), http.StatusBadRequest, "invalid_cursor")
}

// TestListMembersCraftedCursor refuses a cursor whose name or tier Lookout
// couldn't have given out, with a 400, never a 500, and pages past a member
// whose name is as long as Entra allows.
func TestListMembersCraftedCursor(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	// 256 characters of four bytes each, the longest Entra name, folded.
	long := strings.Repeat("\U0001F600", 256)
	o.h.seedAccount("contoso", long, "", "")
	o.h.seedAccount("contoso", "\U0001F600\U0001F600 Zed", "", "")
	crafter := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := crafter.browserFor(o.avery.accountID)
	list := func(query string) *response {
		return crafter.get(b.Client, "/api/v1/orgs/contoso/members?"+query)
	}
	// Past the long name: its cursor is a page's like any other.
	var names []string
	cursor := ""
	for page := 0; page < 10; page++ {
		res := list("limit=1" + cursor)
		wantStatus(t, res, http.StatusOK)
		got := decode[api.MemberList](t, res)
		names = append(names, memberNames(got)...)
		if got.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + *got.NextCursor
	}
	if len(names) != 6 || !slices.Contains(names, long) {
		t.Errorf("paged one at a time: %d members, want all 6, the long name among them", len(names))
	}

	page := decode[api.MemberList](t, list("limit=1"))
	if page.NextCursor == nil {
		t.Fatal("no next page")
	}
	// The same cursor, its name unchanged, is fine.
	wantStatus(t, list("limit=1&cursor="+withCursorName(t, *page.NextCursor, "avery operator")), http.StatusOK)
	for what, cursor := range map[string]string{
		"a name with a NUL":            withCursorName(t, *page.NextCursor, "avery\u0000 operator"),
		"a name of 5,000 letters":      withCursorName(t, *page.NextCursor, strings.Repeat("a", 5000)),
		"a tier past the last":         withCursorField(t, *page.NextCursor, "t", 5, false),
		"a negative tier":              withCursorField(t, *page.NextCursor, "t", -1, false),
		"a tier an integer can't hold": withCursorField(t, *page.NextCursor, "t", json.Number("3000000000"), false),
		"no ID":                        withCursorField(t, *page.NextCursor, "i", "00000000-0000-0000-0000-000000000000", true),
		"another field":                withCursorField(t, *page.NextCursor, "x", 1, false),
	} {
		res := list("limit=1&cursor=" + cursor)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("a cursor with %s: status %d, want 400", what, res.StatusCode)
			continue
		}
		wantError(t, res, http.StatusBadRequest, "invalid_cursor")
	}
}

// TestListMembersSearch searches the member directory by the one search's
// rules, and, when nothing matches, lists the closest members instead.
func TestListMembersSearch(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := o.h
	h.seedAccount("contoso", "Zoë Müller", "zoe@fabrikam.example", "")
	h.seedAccount("contoso", "Prepay Person", "", "")
	h.seedAccount("contoso", "Quentin Quill", "payroll@contoso.example", "")
	h.seedAccount("contoso", "Mobile Pay", "", "")
	h.seedAccount("contoso", "Payton Pierce", "", "")
	h.seedAccount("contoso", "Pay", "", "")
	h.seedAccount("contoso", "Ana Andersson", "", "")
	h.seedAccount("contoso", "Riley Byusername", "", "R.Handle@contoso.example")
	for n := 1; n <= 24; n++ {
		h.seedAccount("contoso", fmt.Sprintf("Billing %02d", n), "", "")
	}
	// Someone in another Organization whose name would match.
	h.seedAccount("fabrikam", "Ana Anderssen", "", "")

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
		// Ranked: the name is it, starts with it, has a word that starts
		// with it, contains it, then a match in another field.
		{q("pay"), []string{"Pay", "Payton Pierce", "Mobile Pay", "Prepay Person", "Quentin Quill"}, 5, false},
		// A short search ranks the same way.
		{q("pa"), []string{"Pay", "Payton Pierce", "Mobile Pay", "Prepay Person", "Quentin Quill"}, 5, false},
		// Nothing matches 4 characters or more: the closest, not counted or
		// paged, and only this Organization's.
		{q("andersn"), []string{"Ana Andersson"}, 0, true},
		// Fewer than 4: none.
		{q("qzx"), []string{}, 0, false},
		// Nothing close.
		{q("qzxwv"), []string{}, 0, false},
	} {
		got := o.memberList(t, tc.query)
		if !slices.Equal(memberNames(got), tc.want) || got.Total != tc.total || got.CloseMatches != tc.closeMatches || got.NextCursor != nil {
			t.Errorf("%q: %q (total %d, closeMatches %v, next %v), want %q (total %d, closeMatches %v, no next)",
				tc.query, memberNames(got), got.Total, got.CloseMatches, got.NextCursor, tc.want, tc.total, tc.closeMatches)
		}
	}
	// countOnly counts, and lists nothing: neither the members that match
	// nor close ones.
	for _, tc := range []struct {
		query string
		total int
	}{
		{"countOnly=true", 36},
		{q("pay") + "&countOnly=true", 5},
		{q("andersn") + "&countOnly=true", 0},
		{q("billing") + "&countOnly=true&limit=5", 24},
	} {
		got := o.memberList(t, tc.query)
		if len(got.Members) != 0 || got.Members == nil || got.Total != tc.total || got.CloseMatches || got.NextCursor != nil {
			t.Errorf("%q: %d members (total %d, closeMatches %v, next %v), want none, total %d, no close matches, no next",
				tc.query, len(got.Members), got.Total, got.CloseMatches, got.NextCursor, tc.total)
		}
	}
	// At most 20 close matches, nearest first, whatever the limit.
	got := o.memberList(t, q("billinng")+"&limit=5")
	if len(got.Members) != 20 || !got.CloseMatches || got.Total != 0 || got.NextCursor != nil {
		t.Errorf("close matches for billinng: %d members (closeMatches %v, total %d), want 20 close matches", len(got.Members), got.CloseMatches, got.Total)
	}
	// Each row is the member as the directory has them: role, joined and
	// last sign-in.
	page := o.memberList(t, q("blake"))
	if len(page.Members) != 1 || page.Members[0].Role != api.RoleMember || page.Members[0].Account.Email == nil ||
		page.Members[0].JoinedAt.IsZero() || page.Members[0].LastSignInAt.IsZero() {
		t.Errorf("Blake's row: %+v, want a member, with an email, joined and signed in", page.Members)
	}
}
