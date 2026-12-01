package httpapi_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/apitest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
)

func (h *harness) createTeam(b *browser, slug, name string) api.Team {
	h.t.Helper()
	res := h.call(b, http.MethodPost, "/api/v1/orgs/"+slug+"/teams", api.CreateTeamRequest{Name: name})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.Team](h.t, res)
}

func teamPath(slug string, teamID uuid.UUID) string {
	return "/api/v1/orgs/" + slug + "/teams/" + teamID.String()
}

func (h *harness) addTeamMember(b *browser, slug string, teamID, accountID uuid.UUID, role api.TeamRole) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, teamPath(slug, teamID)+"/members", api.AddTeamMemberRequest{AccountId: accountID, Role: role})
}

func (h *harness) setTeamRole(b *browser, slug string, teamID, accountID uuid.UUID, role api.TeamRole, replacement *uuid.UUID) *response {
	h.t.Helper()
	return h.call(b, http.MethodPut, teamPath(slug, teamID)+"/members/"+accountID.String()+"/role",
		api.SetTeamMemberRoleRequest{Role: role, ReplacementOwnerId: replacement})
}

func (h *harness) removeTeamMember(b *browser, slug string, teamID, accountID uuid.UUID, replacement *uuid.UUID) *response {
	h.t.Helper()
	path := teamPath(slug, teamID) + "/members/" + accountID.String()
	if replacement != nil {
		path += "?replacementOwnerId=" + replacement.String()
	}
	return h.call(b, http.MethodDelete, path, nil)
}

// teamRoles returns each Team member's role, by Account ID, straight from
// the database.
func (h *harness) teamRoles(teamID uuid.UUID) map[uuid.UUID]string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT account_id, role FROM team_members WHERE team_id = $1`, teamID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var role string
		if err := rows.Scan(&id, &role); err != nil {
			h.t.Fatal(err)
		}
		out[id] = role
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

// teamAudit returns the actions and acting roles of the audit entries about
// a Team, oldest first.
func (h *harness) teamAudit(teamID uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT action || ' as ' || acting_role FROM audit_entries
		WHERE target_type = 'team' AND target_id = $1 ORDER BY id`, teamID.String())
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

func wantRoles(t *testing.T, h *harness, teamID uuid.UUID, want map[uuid.UUID]string) {
	t.Helper()
	got := h.teamRoles(teamID)
	if len(got) != len(want) {
		t.Fatalf("Team members = %v, want %v", got, want)
	}
	for id, role := range want {
		if got[id] != role {
			t.Fatalf("Team members = %v, want %v", got, want)
		}
	}
}

// teamOrg is an Organization where Avery is the Organization admin, and
// Blake and Dana are plain members.
type teamOrg struct {
	h                  *harness
	avery, blake, dana *browser
}

func newTeamOrg(t *testing.T) *teamOrg {
	t.Helper()
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	return &teamOrg{h: h, avery: avery, blake: h.join(avery, "contoso", "member"), dana: h.join(avery, "contoso", "invitee")}
}

func TestAnyMemberCreatesATeamAndOwnsIt(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h

	team := h.createTeam(o.blake, "contoso", "  Payments  ")
	if team.Name != "Payments" || team.MemberCount != 1 || !team.CanManage || team.MyRole == nil || *team.MyRole != api.TeamMyRoleOwner {
		t.Errorf("created %+v, want Blake its only Team owner", team)
	}
	if len(team.Owners) != 1 || team.Owners[0].Id != o.blake.accountID {
		t.Errorf("owners = %+v, want Blake", team.Owners)
	}
	wantError(t, h.call(o.dana, http.MethodPost, "/api/v1/orgs/contoso/teams", api.CreateTeamRequest{Name: "PAYMENTS"}),
		http.StatusConflict, "team_name_taken")

	// Every member sees every Team, and whether they can manage it.
	for _, tc := range []struct {
		who       *browser
		role      *api.TeamMyRole
		canManage bool
	}{
		{o.blake, ptr(api.TeamMyRoleOwner), true},
		{o.dana, nil, false},
		{o.avery, nil, true},
	} {
		teams := decode[api.TeamList](t, h.get(tc.who.Client, "/api/v1/orgs/contoso/teams")).Teams
		if len(teams) != 1 || teams[0].Id != team.Id {
			t.Fatalf("teams = %+v", teams)
		}
		got := decode[api.Team](t, h.get(tc.who.Client, teamPath("contoso", team.Id)))
		if got.CanManage != tc.canManage || (got.MyRole == nil) != (tc.role == nil) || (got.MyRole != nil && *got.MyRole != *tc.role) {
			t.Errorf("as %s: %+v, want role %v and canManage %v", h.meOf(tc.who).Account.DisplayName, got, tc.role, tc.canManage)
		}
	}
	wantError(t, h.get(o.dana.Client, teamPath("contoso", uuid.New())), http.StatusNotFound, "team_not_found")
	if got := h.teamAudit(team.Id); !slices.Equal(got, []string{"team.created as organization_member"}) {
		t.Errorf("audit = %v", got)
	}

	// An Organization admin creating a Team acts as one.
	platform := h.createTeam(o.avery, "contoso", "Platform")
	if got := h.teamAudit(platform.Id); !slices.Equal(got, []string{"team.created as organization_admin"}) {
		t.Errorf("audit of an Organization admin's Team = %v", got)
	}
}

// TestMyTeams lists the signed-in Account's Teams across its Organizations,
// for the Account page, and only its own.
func TestMyTeams(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	payments := h.createTeam(o.blake, "contoso", "Payments")
	platform := h.createTeam(o.avery, "contoso", "Platform")
	wantStatus(t, h.addTeamMember(o.avery, "contoso", platform.Id, o.blake.accountID, api.TeamRoleMember), http.StatusCreated)
	// Another Organization of Avery's, where Blake isn't a member.
	h.createOrg(o.avery, "Fabrikam", "fabrikam")
	h.createTeam(o.avery, "fabrikam", "Operations")

	res := h.get(o.blake.Client, "/api/v1/me/teams")
	wantStatus(t, res, http.StatusOK)
	got := decode[api.MyTeamList](t, res).Teams
	want := []api.MyTeam{
		{OrganizationSlug: "contoso", Team: api.TeamName{Id: payments.Id, Name: "Payments"}, Role: api.TeamRoleOwner},
		{OrganizationSlug: "contoso", Team: api.TeamName{Id: platform.Id, Name: "Platform"}, Role: api.TeamRoleMember},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Blake's Teams = %+v, want %+v", got, want)
	}
	if n := len(decode[api.MyTeamList](t, h.get(o.avery.Client, "/api/v1/me/teams")).Teams); n != 2 {
		t.Errorf("Avery has %d Teams, want Platform and Operations", n)
	}
	wantStatus(t, h.get(newBrowser(t, h.srv), "/api/v1/me/teams"), http.StatusUnauthorized)
}

// TestListTeamsFilters filters the Teams list by name and by the
// signed-in Account's own Teams, and bounds it, counting every match.
func TestListTeamsFilters(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	h.createTeam(o.blake, "contoso", "Payments")
	h.createTeam(o.blake, "contoso", "Payroll")
	h.createTeam(o.avery, "contoso", "Identity")
	h.createTeam(o.avery, "contoso", "Pay 100%_ups")
	// Another Organization's Team never shows.
	h.createOrg(o.avery, "Fabrikam", "fabrikam")
	h.createTeam(o.avery, "fabrikam", "Payments")

	list := func(b *browser, query string) api.TeamList {
		t.Helper()
		res := h.get(b.Client, "/api/v1/orgs/contoso/teams?"+query)
		wantStatus(t, res, http.StatusOK)
		return decode[api.TeamList](t, res)
	}
	names := func(l api.TeamList) []string {
		out := make([]string, len(l.Teams))
		for i, team := range l.Teams {
			out[i] = team.Name
		}
		return out
	}
	everyTeam := []string{"Identity", "Pay 100%_ups", "Payments", "Payroll"}
	for _, tc := range []struct {
		who   *browser
		query string
		want  []string
		total int
	}{
		{o.dana, "", everyTeam, 4},
		{o.dana, "q=PAY", []string{"Pay 100%_ups", "Payments", "Payroll"}, 3},
		{o.dana, "q=" + url.QueryEscape("  roll "), []string{"Payroll"}, 1},
		// % and _ match themselves, not any characters.
		{o.dana, "q=" + url.QueryEscape("%_"), []string{"Pay 100%_ups"}, 1},
		{o.dana, "q=" + url.QueryEscape("y_"), []string{}, 0},
		{o.blake, "mine=true", []string{"Payments", "Payroll"}, 2},
		{o.blake, "mine=false", everyTeam, 4},
		{o.blake, "mine=true&q=ments", []string{"Payments"}, 1},
		{o.avery, "mine=true&q=pay", []string{"Pay 100%_ups"}, 1},
		// An Account on no Team has none of its own.
		{o.dana, "mine=true", []string{}, 0},
		// The limit cuts the list short; total still counts every match.
		{o.dana, "q=pay&limit=2", []string{"Pay 100%_ups", "Payments"}, 3},
		{o.dana, "limit=100", everyTeam, 4},
	} {
		got := list(tc.who, tc.query)
		if !slices.Equal(names(got), tc.want) || got.Total != tc.total {
			t.Errorf("as %s, %q: %v (total %d), want %v (total %d)",
				h.meOf(tc.who).Account.DisplayName, tc.query, names(got), got.Total, tc.want, tc.total)
		}
		if got.Teams == nil {
			t.Errorf("as %s, %q: teams is null, want an array", h.meOf(tc.who).Account.DisplayName, tc.query)
		}
	}

	// The default limit is 25, and a search of 200 characters is allowed.
	for range 26 - len(everyTeam) {
		h.createTeam(o.avery, "contoso", "Team "+uuid.NewString())
	}
	if got := list(o.dana, ""); len(got.Teams) != 25 || got.Total != 26 || got.NextCursor == nil {
		t.Errorf("default limit: %d Teams of %d, next %v; want 25 of 26, and a next page", len(got.Teams), got.Total, got.NextCursor)
	}
	if got := list(o.dana, "q="+url.QueryEscape(strings.Repeat("é", 200))); len(got.Teams) != 0 || got.Total != 0 {
		t.Errorf("200-character search: %d Teams of %d, want none", len(got.Teams), got.Total)
	}
}

// TestListTeamsFuzzy matches a Team picker's search with match=fuzzy: the
// name contains it, or has its letters in order, the best matches first.
// match=contains, the default, is the one search, ranked the same way, but
// without the letters in order.
func TestListTeamsFuzzy(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	for _, name := range []string{
		"Prepay", "Platform Analytics", "Partner Payments", "Payments", "Pay",
		"Identity", "Platform EU", "web/pay-ops", "Data.Pay", "Core_pay", "Payroll",
		"Ops 100%", `Back\slash`, "Pa_y",
	} {
		h.createTeam(o.avery, "contoso", name)
	}
	// A Team whose only match would be in another Organization never shows.
	h.createOrg(o.avery, "Fabrikam", "fabrikam")
	h.createTeam(o.avery, "fabrikam", "Payments")

	list := func(query string) api.TeamList {
		t.Helper()
		res := h.get(o.dana.Client, "/api/v1/orgs/contoso/teams?"+query)
		wantStatus(t, res, http.StatusOK)
		return decode[api.TeamList](t, res)
	}
	names := func(l api.TeamList) []string {
		out := make([]string, len(l.Teams))
		for i, team := range l.Teams {
			out[i] = team.Name
		}
		return out
	}
	q := func(s string) string { return "q=" + url.QueryEscape(s) }
	// Without match=fuzzy, the same ranking, of the Teams whose name
	// contains it.
	ranked := []string{"Pay", "Payments", "Payroll", "Core_pay", "Data.Pay", "Partner Payments", "web/pay-ops", "Prepay"}
	for _, tc := range []struct {
		query string
		want  []string
		total int
	}{
		// The tiers: the name is q; starts with it; has a word that
		// starts with it, after a space, -, _, . or /; contains it
		// elsewhere; then, for a picker, only has its letters in order.
		// Each by name. (The
		// names differ by their letters, so no collation orders them
		// differently.)
		{q("pay") + "&match=fuzzy", []string{
			"Pay",
			"Payments", "Payroll",
			"Core_pay", "Data.Pay", "Partner Payments", "web/pay-ops",
			"Prepay",
			"Pa_y", "Platform Analytics",
		}, 10},
		// Case and outer spaces don't count.
		{q("  PAY ") + "&match=fuzzy&limit=3", []string{"Pay", "Payments", "Payroll"}, 10},
		// The letters in order, anywhere in the name.
		{q("pmts") + "&match=fuzzy", []string{"Partner Payments", "Payments", "Platform Analytics"}, 3},
		// Spaces in q are left out of its letters.
		{q("plat eu") + "&match=fuzzy", []string{"Platform EU"}, 1},
		// A word starts after -, so "ops" is tier 2 in web/pay-ops, and
		// "Ops 100%" starts with it.
		{q("ops") + "&match=fuzzy", []string{"Ops 100%", "web/pay-ops"}, 2},
		// %, _ and \ match themselves, in what's contained and in the letters.
		{q("%") + "&match=fuzzy", []string{"Ops 100%"}, 1},
		{q("o%") + "&match=fuzzy", []string{"Ops 100%"}, 1},
		{q("a_y") + "&match=fuzzy", []string{"Pa_y"}, 1},
		{q("p_") + "&match=fuzzy", []string{"Pa_y"}, 1},
		{q(`\`) + "&match=fuzzy", []string{`Back\slash`}, 1},
		{q(`k\s`) + "&match=fuzzy", []string{`Back\slash`}, 1},
		{q("zebra") + "&match=fuzzy", []string{}, 0},
		// The limit cuts the list short; total still counts every match.
		{q("pay") + "&match=fuzzy&limit=2", []string{"Pay", "Payments"}, 10},
		// An empty q lists every Team by name.
		{"match=fuzzy&limit=3", []string{`Back\slash`, "Core_pay", "Data.Pay"}, 14},
		// match=contains, and no match at all, are the one search: ranked,
		// without the letters in order.
		{q("pay") + "&match=contains", ranked, 8},
		{q("pay"), ranked, 8},
		{q("pmts"), []string{}, 0},
		// mine still keeps only the Account's own Teams.
		{q("pay") + "&match=fuzzy&mine=true", []string{}, 0},
	} {
		got := list(tc.query)
		if !slices.Equal(names(got), tc.want) || got.Total != tc.total {
			t.Errorf("%q: %q (total %d), want %q (total %d)", tc.query, names(got), got.Total, tc.want, tc.total)
		}
	}
}

// TestTeamsPastTheListLimit reaches every Team of an Organization with more
// Teams than one page holds: page by page, by name, among the asking
// Account's own Teams, and by ID, each saying whether the Account can
// manage it. Pickers rely on
// these rather than on one list of every Team.
func TestTeamsPastTheListLimit(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	// 600 Teams that Avery, the Organization admin, owns, written straight
	// to the database: Team 0001 to Team 0600.
	if _, err := h.pool.Exec(t.Context(), `
		WITH org AS (SELECT id FROM organizations WHERE slug = 'contoso'),
		made AS (
			INSERT INTO teams (organization_id, name, created_by)
			SELECT org.id, 'Team ' || lpad(n::text, 4, '0'), $1
			FROM org, generate_series(1, 600) AS n
			RETURNING id, organization_id
		)
		INSERT INTO team_members (team_id, organization_id, account_id, role)
		SELECT id, organization_id, $1, 'owner' FROM made`, o.avery.accountID); err != nil {
		t.Fatal(err)
	}
	// Blake owns only Zeta, the last Team by name.
	zeta := h.createTeam(o.blake, "contoso", "Zeta")

	list := func(b *browser, query string) api.TeamList {
		t.Helper()
		res := h.get(b.Client, "/api/v1/orgs/contoso/teams?"+query)
		wantStatus(t, res, http.StatusOK)
		return decode[api.TeamList](t, res)
	}
	has := func(l api.TeamList, id uuid.UUID) bool {
		return slices.ContainsFunc(l.Teams, func(team api.Team) bool { return team.Id == id })
	}

	// One page holds at most 100 Teams, so Zeta isn't in the first; the
	// pages after it reach it.
	first := list(o.dana, "limit=100")
	if len(first.Teams) != 100 || first.Total != 601 || has(first, zeta.Id) || first.NextCursor == nil {
		t.Fatalf("limit=100: %d Teams of %d, Zeta listed %v; want 100 of 601 without Zeta, and a next page", len(first.Teams), first.Total, has(first, zeta.Id))
	}
	pages, last := 1, first
	for last.NextCursor != nil {
		last = list(o.dana, "limit=100&cursor="+*last.NextCursor)
		pages++
	}
	if pages != 7 || len(last.Teams) != 1 || last.Teams[0].Id != zeta.Id || last.Total != 601 {
		t.Errorf("walking the pages: %d pages, the last %+v; want 7, the last only Zeta, of 601", pages, last)
	}
	// Blake's own Teams have it, and he can manage it.
	if got := list(o.blake, "mine=true&limit=100"); len(got.Teams) != 1 || got.Total != 1 || got.Teams[0].Id != zeta.Id || !got.Teams[0].CanManage {
		t.Errorf("Blake's own Teams: %+v, want only Zeta, which he can manage", got)
	}
	// A search finds any Team by name, past the first page.
	for _, tc := range []struct {
		who       *browser
		query     string
		want      string
		canManage bool
	}{
		{o.dana, "q=zeta", "Zeta", false},
		{o.dana, "q=0577", "Team 0577", false},
		// An Organization admin can manage every Team, even one she isn't on.
		{o.avery, "q=ZETA", "Zeta", true},
		{o.blake, "q=zeta&mine=true", "Zeta", true},
	} {
		got := list(tc.who, tc.query+"&limit=20")
		if len(got.Teams) != 1 || got.Total != 1 || got.Teams[0].Name != tc.want || got.Teams[0].CanManage != tc.canManage {
			t.Errorf("as %s, %q: %+v, want only %s with canManage %v",
				h.meOf(tc.who).Account.DisplayName, tc.query, got, tc.want, tc.canManage)
		}
	}
	// A lookup by ID names any Team, and says whether the Account can manage it.
	for _, tc := range []struct {
		who       *browser
		canManage bool
	}{{o.dana, false}, {o.blake, true}, {o.avery, true}} {
		got := decode[api.Team](t, h.get(tc.who.Client, teamPath("contoso", zeta.Id)))
		if got.Name != "Zeta" || got.CanManage != tc.canManage {
			t.Errorf("as %s, GET Zeta: %q, canManage %v; want Zeta, %v",
				h.meOf(tc.who).Account.DisplayName, got.Name, got.CanManage, tc.canManage)
		}
	}
}

// TestListTeamsValidation refuses filters out of bounds, with the spec's
// error shape.
func TestListTeamsValidation(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := h.signedIn("member")
	for _, q := range []string{
		"q=" + strings.Repeat("x", 201), "limit=0", "limit=101", "limit=ten", "mine=yes",
		// Text Postgres can't store.
		"q=%00", "q=pay%FF",
		"match=nope", "match=FUZZY", "match=",
	} {
		wantError(t, h.get(b.Client, "/api/v1/orgs/contoso/teams?"+q), http.StatusBadRequest, "bad_request")
	}
	// countOnly still checks limit and cursor, and then ignores them.
	wantError(t, h.get(b.Client, "/api/v1/orgs/contoso/teams?countOnly=true&limit=101"), http.StatusBadRequest, "bad_request")
	wantError(t, h.get(b.Client, "/api/v1/orgs/contoso/teams?countOnly=true&cursor=12345"), http.StatusBadRequest, "invalid_cursor")
	// A cursor of characters no cursor has is refused as any other that
	// Lookout didn't give out.
	wantError(t, h.get(b.Client, "/api/v1/orgs/contoso/teams?cursor="+url.QueryEscape("a b!")), http.StatusBadRequest, "invalid_cursor")
}

// TestListTeamsPages walks the Teams list page by page, plain and
// searched: every Team comes once, in order, with the same total on each
// page; a Team added between two pages neither repeats nor hides one; and a
// cursor works only for the list that gave it out (lists-at-scale.md §11).
func TestListTeamsPages(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	var all []string
	for n := 1; n <= 40; n++ {
		name := fmt.Sprintf("Team %02d", n)
		all = append(all, name)
		h.createTeam(o.avery, "contoso", name)
	}
	list := func(query string) api.TeamList {
		t.Helper()
		res := h.get(o.dana.Client, "/api/v1/orgs/contoso/teams?"+query)
		wantStatus(t, res, http.StatusOK)
		return decode[api.TeamList](t, res)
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
			// More pages than the Teams could fill: the cursor isn't moving on.
			if page > total/limit+2 {
				t.Fatalf("%q: still a next page after %d pages of %d", query, page-1, limit)
			}
			got := list(query + "&limit=" + strconv.Itoa(limit) + cursor)
			if got.Total != total || got.CloseMatches || got.Teams == nil {
				t.Fatalf("%q, page %d: total %d, closeMatches %v; want %d, false", query, page, got.Total, got.CloseMatches, total)
			}
			for _, team := range got.Teams {
				names = append(names, team.Name)
			}
			if got.NextCursor == nil {
				if len(got.Teams) == 0 || len(got.Teams) > limit {
					t.Fatalf("%q, page %d: %d Teams on the last page, want 1 to %d", query, page, len(got.Teams), limit)
				}
				return names
			}
			if len(got.Teams) != limit {
				t.Fatalf("%q, page %d: %d Teams before the last page, want %d", query, page, len(got.Teams), limit)
			}
			cursor = "&cursor=" + *got.NextCursor
			if page == 1 && before != nil {
				before()
				total = then
			}
		}
	}

	// By name, 7 at a time.
	if got := walk("", 7, 40, nil, 0); !slices.Equal(got, all) {
		t.Errorf("by name: %q, want %q", got, all)
	}
	// Searched, ranked across pages: the names that start with "team 1"
	// (tier 1), then those that have both words elsewhere (tier 4).
	ranked := []string{"Team 10", "Team 11", "Team 12", "Team 13", "Team 14", "Team 15", "Team 16", "Team 17", "Team 18", "Team 19",
		"Team 01", "Team 21", "Team 31"}
	if got := walk("q="+url.QueryEscape("team 1"), 4, len(ranked), nil, 0); !slices.Equal(got, ranked) {
		t.Errorf("searched: %q, want %q", got, ranked)
	}
	// A Team added after the first page, before where it ends, isn't
	// listed, and moves nothing; one added after it is, in its place.
	added := slices.Insert(slices.Clone(all), 8, "Team 08a")
	got := walk("", 7, 40, func() {
		h.createTeam(o.avery, "contoso", "Team 00")
		h.createTeam(o.avery, "contoso", "Team 08a")
	}, 42)
	if !slices.Equal(got, added) {
		t.Errorf("with Teams added after the first page: %q, want %q", got, added)
	}

	// A cursor is only for the list that gave it out.
	plain := list("limit=5")
	searched := list("q=team&limit=5")
	for _, query := range []string{
		"q=team&cursor=" + *plain.NextCursor,
		"mine=true&cursor=" + *plain.NextCursor,
		"match=fuzzy&cursor=" + *plain.NextCursor,
		"cursor=" + *searched.NextCursor,
		"q=teams&cursor=" + *searched.NextCursor,
		// Changed, and an audit log's.
		"cursor=" + strings.ToUpper(*plain.NextCursor),
		"cursor=" + (*plain.NextCursor)[:len(*plain.NextCursor)-4],
		"cursor=12345",
	} {
		wantError(t, h.get(o.dana.Client, "/api/v1/orgs/contoso/teams?"+query), http.StatusBadRequest, "invalid_cursor")
	}
}

// withCursorName returns cursor, a cursor Lookout gave out, with the name
// in it ("n") changed to name, encoded as Lookout encodes it: what someone
// crafting a cursor could send.
func withCursorName(t *testing.T, cursor, name string) string {
	t.Helper()
	return withCursorField(t, cursor, "n", name, true)
}

// withCursorField returns cursor with its field key set to value; with
// must, the cursor must have it already.
func withCursorField(t *testing.T, cursor, key string, value any, must bool) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		t.Fatal(err)
	}
	// Numbers as written, so the list's 64-bit hash keeps every digit.
	var fields map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields[key]; must && !ok {
		t.Fatalf("cursor %s has no %q", raw, key)
	}
	fields[key] = value
	raw, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// craftedNames are names no cursor Lookout gives out holds: one with a
// NUL, which PostgreSQL's text can't store, and one far too long.
var craftedNames = map[string]string{
	"a NUL":         "team\u0000 01",
	"2,000 letters": strings.Repeat("a", 2000),
}

// TestListTeamsCraftedCursor refuses a cursor whose name Lookout couldn't
// have given out, with a 400, never a 500.
func TestListTeamsCraftedCursor(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	for n := 1; n <= 3; n++ {
		h.createTeam(o.avery, "contoso", fmt.Sprintf("Team %02d", n))
	}
	// One too long is longer than the API's cursors, which only the
	// contract test, not the server, refuses: as anyone may send.
	crafter := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	b := crafter.signedIn("member")
	page := decode[api.TeamList](t, crafter.get(b.Client, "/api/v1/orgs/contoso/teams?limit=1"))
	if page.NextCursor == nil {
		t.Fatal("no next page")
	}
	// The same cursor, its name unchanged, is fine.
	wantStatus(t, crafter.get(b.Client, "/api/v1/orgs/contoso/teams?limit=1&cursor="+withCursorName(t, *page.NextCursor, "team 01")), http.StatusOK)
	for what, name := range craftedNames {
		res := crafter.get(b.Client, "/api/v1/orgs/contoso/teams?limit=1&cursor="+withCursorName(t, *page.NextCursor, name))
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("a cursor whose name has %s: status %d, want 400", what, res.StatusCode)
			continue
		}
		wantError(t, res, http.StatusBadRequest, "invalid_cursor")
	}
}

// TestListTeamsSearch searches the Teams list by the one search's rules,
// and, when nothing matches, lists the closest Teams instead.
func TestListTeamsSearch(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	for _, name := range []string{"Équipe Paiement", "Payments Platform", "Mobile Pay", "Data Platform"} {
		h.createTeam(o.avery, "contoso", name)
	}
	for n := 1; n <= 24; n++ {
		h.createTeam(o.avery, "contoso", fmt.Sprintf("Billing %02d", n))
	}
	list := func(b *browser, query string) api.TeamList {
		t.Helper()
		res := h.get(b.Client, "/api/v1/orgs/contoso/teams?"+query)
		wantStatus(t, res, http.StatusOK)
		return decode[api.TeamList](t, res)
	}
	names := func(l api.TeamList) []string {
		out := make([]string, len(l.Teams))
		for i, team := range l.Teams {
			out[i] = team.Name
		}
		return out
	}
	q := func(s string) string { return "q=" + url.QueryEscape(s) }
	for _, tc := range []struct {
		who          *browser
		query        string
		want         []string
		total        int
		closeMatches bool
	}{
		// Accents and case are ignored, on both sides, and words match in
		// any order.
		{o.dana, q("EQUIPE"), []string{"Équipe Paiement"}, 1, false},
		{o.dana, q("paiement équipe"), []string{"Équipe Paiement"}, 1, false},
		{o.dana, q("plat pay"), []string{"Payments Platform"}, 1, false},
		// Ranked: starts with it, then a word starts with it.
		{o.dana, q("pay"), []string{"Payments Platform", "Mobile Pay"}, 2, false},
		{o.dana, q("platform"), []string{"Data Platform", "Payments Platform"}, 2, false},
		// Nothing matches 4 characters or more: the closest, not counted
		// or paged. A letter missing is close; "paymnts", two, isn't, at
		// the pinned threshold.
		{o.dana, q("paymens"), []string{"Payments Platform"}, 0, true},
		{o.dana, q("paymnts"), []string{}, 0, false},
		// Fewer than 4: none.
		{o.dana, q("pmt"), []string{}, 0, false},
		// Nothing close.
		{o.dana, q("qzxwv"), []string{}, 0, false},
		// Close matches keep the toggle: Dana is on no Team.
		{o.dana, q("paymens") + "&mine=true", []string{}, 0, false},
		{o.avery, q("paymens") + "&mine=true", []string{"Payments Platform"}, 0, true},
		// A picker's search never has them: "paymentz" is close, but its
		// letters aren't in the name.
		{o.dana, q("paymentz"), []string{"Payments Platform"}, 0, true},
		{o.dana, q("paymentz") + "&match=fuzzy", []string{}, 0, false},
	} {
		got := list(tc.who, tc.query)
		if !slices.Equal(names(got), tc.want) || got.Total != tc.total || got.CloseMatches != tc.closeMatches || got.NextCursor != nil {
			t.Errorf("as %s, %q: %q (total %d, closeMatches %v, next %v), want %q (total %d, closeMatches %v, no next)",
				h.meOf(tc.who).Account.DisplayName, tc.query, names(got), got.Total, got.CloseMatches, got.NextCursor,
				tc.want, tc.total, tc.closeMatches)
		}
	}
	// countOnly counts, and lists nothing: neither the Teams that match nor
	// close ones.
	for _, tc := range []struct {
		who   *browser
		query string
		total int
	}{
		{o.dana, "countOnly=true", 28},
		{o.dana, q("pay") + "&countOnly=true", 2},
		{o.dana, q("paymens") + "&countOnly=true", 0},
		{o.dana, q("billing") + "&countOnly=true&limit=5", 24},
		// Your Teams: Avery made, and so owns, every one; Dana is on none.
		{o.avery, "mine=true&countOnly=true", 28},
		{o.avery, q("pay") + "&mine=true&countOnly=true", 2},
		{o.dana, "mine=true&countOnly=true", 0},
	} {
		got := list(tc.who, tc.query)
		if len(got.Teams) != 0 || got.Teams == nil || got.Total != tc.total || got.CloseMatches || got.NextCursor != nil {
			t.Errorf("%q: %d Teams (total %d, closeMatches %v, next %v), want none, total %d, no close matches, no next",
				tc.query, len(got.Teams), got.Total, got.CloseMatches, got.NextCursor, tc.total)
		}
	}

	// At most 20 close matches, nearest first, whatever the limit.
	got := list(o.dana, q("billinng")+"&limit=5")
	if len(got.Teams) != 20 || !got.CloseMatches || got.Total != 0 || got.NextCursor != nil {
		t.Errorf("close matches for billinng: %d Teams (closeMatches %v, total %d), want 20 close matches", len(got.Teams), got.CloseMatches, got.Total)
	}
}

func TestTeamNames(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := h.signedIn("operator")
	for _, name := range []string{"   ", strings.Repeat("x", 101)} {
		res := h.call(b, http.MethodPost, "/api/v1/orgs/contoso/teams", api.CreateTeamRequest{Name: name})
		wantStatus(t, res, http.StatusBadRequest)
	}
	if n := h.count(`SELECT count(*) FROM teams`); n != 0 {
		t.Errorf("%d Teams created from invalid names", n)
	}
}

func TestTeamOwnersManageMembership(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	team := h.createTeam(o.blake, "contoso", "Payments").Id

	// A plain Organization member who isn't a Team owner can't.
	wantError(t, h.addTeamMember(o.dana, "contoso", team, o.dana.accountID, api.TeamRoleOwner), http.StatusForbidden, "forbidden")

	res := h.addTeamMember(o.blake, "contoso", team, o.dana.accountID, api.TeamRoleMember)
	wantStatus(t, res, http.StatusCreated)
	if m := decode[api.TeamMember](t, res); m.Account.Id != o.dana.accountID || m.Role != api.TeamRoleMember {
		t.Errorf("added %+v", m)
	}
	wantError(t, h.addTeamMember(o.blake, "contoso", team, o.dana.accountID, api.TeamRoleOwner), http.StatusConflict, "already_team_member")
	wantError(t, h.addTeamMember(o.blake, "contoso", team, uuid.New(), api.TeamRoleMember), http.StatusNotFound, "not_found")

	// A Team member who isn't a Team owner can't manage it either.
	wantError(t, h.setTeamRole(o.dana, "contoso", team, o.dana.accountID, api.TeamRoleOwner, nil), http.StatusForbidden, "forbidden")
	wantError(t, h.removeTeamMember(o.dana, "contoso", team, o.blake.accountID, nil), http.StatusForbidden, "forbidden")

	// Member lists show last sign-in to Organization admins only (ADR-0012).
	members := decode[api.TeamMemberList](t, h.get(o.avery.Client, teamPath("contoso", team)+"/members")).Members
	if len(members) != 2 {
		t.Fatalf("members = %+v", members)
	}
	for _, m := range members {
		if m.LastSignInAt == nil || time.Since(*m.LastSignInAt) > time.Minute {
			t.Errorf("%s last signed in %v, want about now", m.Account.DisplayName, m.LastSignInAt)
		}
	}
	res = h.get(o.dana.Client, teamPath("contoso", team)+"/members")
	wantStatus(t, res, http.StatusOK)
	if strings.Contains(string(res.Body), "lastSignInAt") {
		t.Errorf("a Team member sees last sign-ins:\n%s", res.Body)
	}

	// The Organization admin acts as a Team owner of any Team.
	res = h.setTeamRole(o.avery, "contoso", team, o.dana.accountID, api.TeamRoleOwner, nil)
	wantStatus(t, res, http.StatusOK)
	if m := decode[api.TeamMember](t, res); m.Role != api.TeamRoleOwner {
		t.Errorf("promoted %+v", m)
	}
	// Setting the role someone has changes nothing and isn't audited.
	wantStatus(t, h.setTeamRole(o.avery, "contoso", team, o.dana.accountID, api.TeamRoleOwner, nil), http.StatusOK)
	wantStatus(t, h.setTeamRole(o.dana, "contoso", team, o.blake.accountID, api.TeamRoleMember, nil), http.StatusOK)
	wantStatus(t, h.removeTeamMember(o.dana, "contoso", team, o.blake.accountID, nil), http.StatusNoContent)
	wantError(t, h.removeTeamMember(o.dana, "contoso", team, o.blake.accountID, nil), http.StatusNotFound, "not_found")
	wantRoles(t, h, team, map[uuid.UUID]string{o.dana.accountID: "owner"})

	want := []string{
		"team.created as organization_member",
		"team.member_added as team_owner",
		"team.member_role_changed as organization_admin",
		"team.member_role_changed as team_owner",
		"team.member_removed as team_owner",
	}
	if got := h.teamAudit(team); !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
}

func TestLeavingATeam(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	team := h.createTeam(o.blake, "contoso", "Payments").Id
	wantStatus(t, h.addTeamMember(o.blake, "contoso", team, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)

	// A Team member leaves without being a Team owner.
	wantStatus(t, h.removeTeamMember(o.dana, "contoso", team, o.dana.accountID, nil), http.StatusNoContent)
	// Leaving doesn't let you name a Team owner.
	wantStatus(t, h.addTeamMember(o.blake, "contoso", team, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)
	wantError(t, h.removeTeamMember(o.dana, "contoso", team, o.dana.accountID, &o.dana.accountID), http.StatusConflict, "replacement_not_needed")
	wantRoles(t, h, team, map[uuid.UUID]string{o.blake.accountID: "owner", o.dana.accountID: "member"})

	got := h.teamAudit(team)
	if got[2] != "team.member_removed as team_member" {
		t.Errorf("audit = %v, want leaving as team_member", got)
	}
}

// The last-owner rule: demoting, removing or leaving as the last Team owner
// is refused, unless a replacement is named in the same action.
func TestLastTeamOwner(t *testing.T) {
	parallel(t)
	for _, tc := range []struct {
		name string
		do   func(o *teamOrg, team uuid.UUID, replacement *uuid.UUID) *response
	}{
		{"demote", func(o *teamOrg, team uuid.UUID, r *uuid.UUID) *response {
			return o.h.setTeamRole(o.avery, "contoso", team, o.blake.accountID, api.TeamRoleMember, r)
		}},
		{"remove", func(o *teamOrg, team uuid.UUID, r *uuid.UUID) *response {
			return o.h.removeTeamMember(o.avery, "contoso", team, o.blake.accountID, r)
		}},
		{"leave", func(o *teamOrg, team uuid.UUID, r *uuid.UUID) *response {
			return o.h.removeTeamMember(o.blake, "contoso", team, o.blake.accountID, r)
		}},
		{"remove from the Organization", func(o *teamOrg, team uuid.UUID, r *uuid.UUID) *response {
			path := "/api/v1/orgs/contoso/members/" + o.blake.accountID.String()
			if r != nil {
				path += "?replacementOwner=" + url.QueryEscape(team.String()+":"+r.String())
			}
			return o.h.call(o.avery, http.MethodDelete, path, nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := newTeamOrg(t)
			h := o.h
			team := h.createTeam(o.blake, "contoso", "Payments").Id
			wantStatus(t, h.addTeamMember(o.blake, "contoso", team, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)
			before := h.teamRoles(team)

			wantError(t, tc.do(o, team, nil), http.StatusConflict, "last_team_owner")
			wantError(t, tc.do(o, team, &o.blake.accountID), http.StatusConflict, "replacement_is_same")
			stranger := uuid.New()
			wantError(t, tc.do(o, team, &stranger), http.StatusConflict, "replacement_not_member")
			wantRoles(t, h, team, before)

			// Naming Dana, a Team member, promotes her in the same action.
			res := tc.do(o, team, &o.dana.accountID)
			if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusNoContent {
				t.Fatalf("with a replacement: %d\n%s", res.StatusCode, res.Body)
			}
			if got := h.teamRoles(team); got[o.dana.accountID] != "owner" || got[o.blake.accountID] == "owner" {
				t.Errorf("roles = %v, want Dana the Team owner instead of Blake", got)
			}
		})
	}
}

// A replacement who isn't on the Team joins it as a Team owner.
func TestReplacementJoinsTheTeam(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	team := h.createTeam(o.blake, "contoso", "Payments").Id
	wantStatus(t, h.removeTeamMember(o.blake, "contoso", team, o.blake.accountID, &o.dana.accountID), http.StatusNoContent)
	wantRoles(t, h, team, map[uuid.UUID]string{o.dana.accountID: "owner"})
	want := []string{"team.created as organization_member", "team.member_added as team_owner", "team.member_removed as team_owner"}
	if got := h.teamAudit(team); !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
}

func TestRemovingAMemberFromTheOrganizationReplacesTheirTeamOwnership(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	solo := h.createTeam(o.blake, "contoso", "Payments").Id
	shared := h.createTeam(o.blake, "contoso", "Billing").Id
	wantStatus(t, h.addTeamMember(o.blake, "contoso", shared, o.dana.accountID, api.TeamRoleOwner), http.StatusCreated)
	other := h.createTeam(o.dana, "contoso", "Identity").Id
	wantStatus(t, h.addTeamMember(o.dana, "contoso", other, o.blake.accountID, api.TeamRoleMember), http.StatusCreated)

	// Blake's member page, which the Organization admin opens, marks the
	// Team that needs a replacement.
	detail := decode[api.MemberDetail](t, h.get(o.avery.Client, "/api/v1/orgs/contoso/members/"+o.blake.accountID.String()))
	last := map[string]bool{}
	for _, mt := range detail.Teams {
		last[mt.Team.Name] = mt.LastTeamOwner
	}
	if len(detail.Teams) != 3 || !last["Payments"] || last["Billing"] || last["Identity"] {
		t.Errorf("member detail teams = %+v", detail.Teams)
	}

	remove := "/api/v1/orgs/contoso/members/" + o.blake.accountID.String()
	res := h.call(o.avery, http.MethodDelete, remove, nil)
	wantError(t, res, http.StatusConflict, "last_team_owner")
	if e := decode[api.Error](t, res); !strings.Contains(e.Message, "Payments") || strings.Contains(e.Message, "Billing") {
		t.Errorf("message = %q, want it to name only Payments", e.Message)
	}
	// A replacement for a Team Blake doesn't own is refused.
	wantError(t, h.call(o.avery, http.MethodDelete, remove+"?replacementOwner="+solo.String()+":"+o.dana.accountID.String()+
		"&replacementOwner="+other.String()+":"+o.dana.accountID.String(), nil), http.StatusConflict, "replacement_not_needed")
	if h.teamRoles(solo)[o.blake.accountID] != "owner" || len(h.members(o.avery, "contoso")) != 3 {
		t.Fatal("a refused removal changed something")
	}

	// Avery takes over Payments; she isn't on it, so she joins it.
	wantStatus(t, h.call(o.avery, http.MethodDelete, remove+"?replacementOwner="+solo.String()+":"+o.avery.accountID.String(), nil), http.StatusNoContent)
	wantRoles(t, h, solo, map[uuid.UUID]string{o.avery.accountID: "owner"})
	wantRoles(t, h, shared, map[uuid.UUID]string{o.dana.accountID: "owner"})
	wantRoles(t, h, other, map[uuid.UUID]string{o.dana.accountID: "owner"})

	if got, want := h.teamAudit(solo), []string{
		"team.created as organization_member",
		"team.member_added as organization_admin",
		"team.member_removed as organization_admin",
	}; !slices.Equal(got, want) {
		t.Errorf("Payments audit = %v, want %v", got, want)
	}
	if got := h.teamAudit(other); got[len(got)-1] != "team.member_removed as organization_admin" {
		t.Errorf("Identity audit = %v", got)
	}
	var teamsLeft int
	if err := h.pool.QueryRow(t.Context(), `SELECT jsonb_array_length(details->'teams') FROM audit_entries
		WHERE action = 'member.removed' AND target_id = $1`, o.blake.accountID.String()).Scan(&teamsLeft); err != nil {
		t.Fatal(err)
	}
	if teamsLeft != 3 {
		t.Errorf("member.removed lists %d Teams, want 3", teamsLeft)
	}
}

// The replacementOwner values are parsed in full before anything changes.
func TestRemoveMemberRejectsBadReplacements(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	team := o.h.createTeam(o.blake, "contoso", "Payments").Id
	// These break the spec, so send them through a harness that allows it,
	// to show the handler refuses them too.
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	avery := h.signedIn("operator")
	remove := "/api/v1/orgs/contoso/members/" + o.blake.accountID.String() + "?"
	before := h.count(`SELECT count(*) FROM audit_entries`)

	for name, tc := range map[string]struct{ query, says string }{
		"malformed":       {"replacementOwner=not-a-team:" + avery.accountID.String(), "isn't <teamId>:<accountId>"},
		"missing a colon": {"replacementOwner=" + team.String() + avery.accountID.String(), "isn't <teamId>:<accountId>"},
		"duplicate Team": {"replacementOwner=" + team.String() + ":" + avery.accountID.String() +
			"&replacementOwner=" + team.String() + ":" + o.dana.accountID.String(), "more than once"},
	} {
		res := h.call(avery, http.MethodDelete, remove+tc.query, nil)
		wantError(t, res, http.StatusBadRequest, "bad_request")
		if e := decode[api.Error](t, res); !strings.Contains(e.Message, tc.says) {
			t.Errorf("%s: message %q, want it to say %q", name, e.Message, tc.says)
		}
		if n := h.count(`SELECT count(*) FROM audit_entries`); n != before {
			t.Errorf("%s: wrote %d audit entries", name, n-before)
		}
	}
	wantRoles(t, h, team, map[uuid.UUID]string{o.blake.accountID: "owner"})
	if len(h.members(avery, "contoso")) != 3 {
		t.Error("a refused removal removed the member")
	}
}

// Removing a member is all or nothing: when the second replacement fails,
// the first, already made inside the transaction, is undone too.
func TestRemoveMemberIsAtomic(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	alpha := h.createTeam(o.blake, "contoso", "Alpha").Id
	bravo := h.createTeam(o.blake, "contoso", "Bravo").Id
	before := h.count(`SELECT count(*) FROM audit_entries`)

	// Teams are handled by name, so Alpha's valid replacement is made
	// before Bravo's, an Account outside the Organization, fails.
	res := h.call(o.avery, http.MethodDelete, "/api/v1/orgs/contoso/members/"+o.blake.accountID.String()+
		"?replacementOwner="+alpha.String()+":"+o.avery.accountID.String()+
		"&replacementOwner="+bravo.String()+":"+uuid.NewString(), nil)
	wantError(t, res, http.StatusConflict, "replacement_not_member")

	wantRoles(t, h, alpha, map[uuid.UUID]string{o.blake.accountID: "owner"})
	wantRoles(t, h, bravo, map[uuid.UUID]string{o.blake.accountID: "owner"})
	if n := h.count(`SELECT count(*) FROM audit_entries`); n != before {
		t.Errorf("wrote %d audit entries", n-before)
	}
	if len(h.members(o.avery, "contoso")) != 3 {
		t.Error("the member was removed")
	}
}

func TestDeleteTeam(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	team := h.createTeam(o.blake, "contoso", "Payments")
	wantStatus(t, h.addTeamMember(o.blake, "contoso", team.Id, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)
	del := teamPath("contoso", team.Id) + "/delete"

	wantError(t, h.call(o.dana, http.MethodPost, del, api.DeleteTeamRequest{ConfirmName: "Payments"}), http.StatusForbidden, "forbidden")
	wantError(t, h.call(o.blake, http.MethodPost, del, api.DeleteTeamRequest{ConfirmName: "payments"}), http.StatusBadRequest, "team_name_mismatch")
	wantStatus(t, h.call(o.blake, http.MethodPost, del, api.DeleteTeamRequest{ConfirmName: "Payments"}), http.StatusNoContent)
	wantError(t, h.get(o.blake.Client, teamPath("contoso", team.Id)), http.StatusNotFound, "team_not_found")
	if n := h.count(`SELECT count(*) FROM team_members WHERE team_id = $1`, team.Id); n != 0 {
		t.Errorf("%d memberships outlived the Team", n)
	}
	got := h.teamAudit(team.Id)
	if got[len(got)-1] != "team.deleted as team_owner" {
		t.Errorf("audit = %v", got)
	}

	// An Organization admin can delete any Team.
	other := h.createTeam(o.dana, "contoso", "Billing")
	wantStatus(t, h.call(o.avery, http.MethodPost, teamPath("contoso", other.Id)+"/delete", api.DeleteTeamRequest{ConfirmName: "Billing"}), http.StatusNoContent)
}

func TestTransferTeamOwnership(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	// Blake owns Payments, where Dana is a Team member; Billing, where Dana
	// isn't; and Identity, which Dana owns too. He's only a Team member of
	// Platform.
	payments := h.createTeam(o.blake, "contoso", "Payments").Id
	wantStatus(t, h.addTeamMember(o.blake, "contoso", payments, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)
	billing := h.createTeam(o.blake, "contoso", "Billing").Id
	identity := h.createTeam(o.dana, "contoso", "Identity").Id
	wantStatus(t, h.addTeamMember(o.dana, "contoso", identity, o.blake.accountID, api.TeamRoleOwner), http.StatusCreated)
	platform := h.createTeam(o.avery, "contoso", "Platform").Id
	wantStatus(t, h.addTeamMember(o.avery, "contoso", platform, o.blake.accountID, api.TeamRoleMember), http.StatusCreated)

	path := "/api/v1/orgs/contoso/members/" + o.blake.accountID.String() + "/ownership-transfer"
	preview := func(b *browser, query string) *response {
		return h.get(b.Client, path+"?targetAccountId="+o.dana.accountID.String()+query)
	}

	// Only Organization admins can.
	wantError(t, preview(o.dana, ""), http.StatusForbidden, "organization_admin_required")
	wantError(t, h.call(o.dana, http.MethodPost, path, api.TransferOwnershipRequest{TargetAccountId: o.dana.accountID, TeamIds: []uuid.UUID{}}),
		http.StatusForbidden, "organization_admin_required")
	wantError(t, h.get(o.avery.Client, path+"?targetAccountId="+o.blake.accountID.String()), http.StatusConflict, "replacement_is_same")
	wantError(t, h.get(o.avery.Client, path+"?targetAccountId="+uuid.NewString()), http.StatusConflict, "replacement_not_member")

	before := h.count(`SELECT count(*) FROM audit_entries`)
	res := preview(o.avery, "")
	wantStatus(t, res, http.StatusOK)
	planned := decode[api.OwnershipTransfer](t, res)
	if h.count(`SELECT count(*) FROM audit_entries`) != before || h.teamRoles(payments)[o.blake.accountID] != "owner" {
		t.Fatal("the preview changed something")
	}
	want := []api.OwnershipTransferTeam{
		{Team: api.TeamName{Id: billing, Name: "Billing"}, Target: api.Added, Source: api.Demoted},
		{Team: api.TeamName{Id: identity, Name: "Identity"}, Target: api.Unchanged, Source: api.Demoted},
		{Team: api.TeamName{Id: payments, Name: "Payments"}, Target: api.Promoted, Source: api.Demoted},
	}
	if !slices.Equal(planned.Teams, want) || planned.Source.Id != o.blake.accountID || planned.Target.Id != o.dana.accountID || planned.RemoveSource {
		t.Errorf("preview = %+v, want teams %+v", planned, want)
	}

	// The apply names the previewed Teams, in any order.
	apply := api.TransferOwnershipRequest{TargetAccountId: o.dana.accountID, TeamIds: []uuid.UUID{payments, identity, billing}}
	res = h.call(o.avery, http.MethodPost, path, apply)
	wantStatus(t, res, http.StatusOK)
	if done := decode[api.OwnershipTransfer](t, res); !slices.Equal(done.Teams, planned.Teams) {
		t.Errorf("transfer = %+v, want what the preview showed: %+v", done.Teams, planned.Teams)
	}
	for _, team := range []uuid.UUID{payments, billing, identity} {
		wantRoles(t, h, team, map[uuid.UUID]string{o.blake.accountID: "member", o.dana.accountID: "owner"})
		if got := h.teamAudit(team); got[len(got)-1] != "team.ownership_transferred as organization_admin" {
			t.Errorf("audit of %s = %v", team, got)
		}
	}
	wantRoles(t, h, platform, map[uuid.UUID]string{o.avery.accountID: "owner", o.blake.accountID: "member"})
	if n := h.count(`SELECT count(*) FROM audit_entries`) - before; n != 3 {
		t.Errorf("%d audit entries, want one per Team", n)
	}

	// Sending the same request again transfers nothing more: the plan it
	// was bound to is done.
	wantError(t, h.call(o.avery, http.MethodPost, path, apply), http.StatusConflict, "transfer_plan_changed")
	// And a fresh preview shows nothing to do, which applying confirms.
	again := decode[api.OwnershipTransfer](t, preview(o.avery, ""))
	if len(again.Teams) != 0 {
		t.Errorf("preview after the transfer = %+v, want nothing", again.Teams)
	}
	res = h.call(o.avery, http.MethodPost, path, api.TransferOwnershipRequest{TargetAccountId: o.dana.accountID, TeamIds: []uuid.UUID{}})
	wantStatus(t, res, http.StatusOK)
	if done := decode[api.OwnershipTransfer](t, res); len(done.Teams) != 0 {
		t.Errorf("second transfer = %+v, want nothing", done.Teams)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries`) - before; n != 3 {
		t.Errorf("the second transfer wrote %d audit entries", n-3)
	}
}

func TestTransferTeamOwnershipRemovingTheSource(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	payments := h.createTeam(o.blake, "contoso", "Payments").Id
	path := "/api/v1/orgs/contoso/members/" + o.blake.accountID.String() + "/ownership-transfer"

	planned := decode[api.OwnershipTransfer](t, h.get(o.avery.Client, path+"?removeSource=true&targetAccountId="+o.dana.accountID.String()))
	remove := true
	res := h.call(o.avery, http.MethodPost, path, api.TransferOwnershipRequest{TargetAccountId: o.dana.accountID, RemoveSource: &remove, TeamIds: []uuid.UUID{payments}})
	wantStatus(t, res, http.StatusOK)
	done := decode[api.OwnershipTransfer](t, res)
	want := []api.OwnershipTransferTeam{{Team: api.TeamName{Id: payments, Name: "Payments"}, Target: api.Added, Source: api.Removed}}
	if !slices.Equal(planned.Teams, want) || !slices.Equal(done.Teams, want) || !done.RemoveSource {
		t.Errorf("preview %+v, transfer %+v, want %+v", planned, done, want)
	}
	wantRoles(t, h, payments, map[uuid.UUID]string{o.dana.accountID: "owner"})
}

// A transfer is bound to its preview: if the Teams it would change differ,
// it changes nothing.
func TestTransferTeamOwnershipRefusesAChangedPlan(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	payments := h.createTeam(o.blake, "contoso", "Payments").Id
	path := "/api/v1/orgs/contoso/members/" + o.blake.accountID.String() + "/ownership-transfer"
	planned := decode[api.OwnershipTransfer](t, h.get(o.avery.Client, path+"?targetAccountId="+o.dana.accountID.String()))
	if len(planned.Teams) != 1 {
		t.Fatalf("preview = %+v", planned.Teams)
	}

	// Blake creates another Team after the preview.
	billing := h.createTeam(o.blake, "contoso", "Billing").Id
	before := h.count(`SELECT count(*) FROM audit_entries`)
	for name, ids := range map[string][]uuid.UUID{
		"a Team was added": {payments},
		"none named":       {},
		"a Team not owned": {payments, billing, uuid.New()},
	} {
		res := h.call(o.avery, http.MethodPost, path, api.TransferOwnershipRequest{TargetAccountId: o.dana.accountID, TeamIds: ids})
		if res.StatusCode != http.StatusConflict {
			t.Errorf("%s: status %d, want 409\n%s", name, res.StatusCode, res.Body)
		} else if e := decode[api.Error](t, res); e.Code != "transfer_plan_changed" {
			t.Errorf("%s: code %q", name, e.Code)
		}
	}
	for _, team := range []uuid.UUID{payments, billing} {
		wantRoles(t, h, team, map[uuid.UUID]string{o.blake.accountID: "owner"})
	}
	if n := h.count(`SELECT count(*) FROM audit_entries`); n != before {
		t.Errorf("wrote %d audit entries", n-before)
	}
}

// teamManagementAttacks are the requests a member of the Organization who
// can't manage the Team sends against it, with the Team member it targets
// and one of its extra addresses. Every operation that changes a Team must
// be here: see TestTeamIsolationCoversEveryTeamChange.
func teamManagementAttacks(teamID, victim, self, extraAddress uuid.UUID, name string) []struct {
	method, pattern, path string
	body                  any
} {
	p := teamPath("contoso", teamID)
	return []struct {
		method, pattern, path string
		body                  any
	}{
		{http.MethodPost, "/teams/{teamId}/delete", p + "/delete", api.DeleteTeamRequest{ConfirmName: name}},
		{http.MethodPost, "/teams/{teamId}/members", p + "/members", api.AddTeamMemberRequest{AccountId: self, Role: api.TeamRoleOwner}},
		{http.MethodPut, "/teams/{teamId}/members/{accountId}/role", p + "/members/" + victim.String() + "/role", api.SetTeamMemberRoleRequest{Role: api.TeamRoleMember, ReplacementOwnerId: &self}},
		{http.MethodPut, "/teams/{teamId}/members/{accountId}/role", p + "/members/" + self.String() + "/role", api.SetTeamMemberRoleRequest{Role: api.TeamRoleOwner}},
		{http.MethodDelete, "/teams/{teamId}/members/{accountId}", p + "/members/" + victim.String(), nil},
		{http.MethodDelete, "/teams/{teamId}/members/{accountId}", p + "/members/" + victim.String() + "?replacementOwnerId=" + self.String(), nil},
		{http.MethodPut, "/teams/{teamId}/digest", p + "/digest", api.SetTeamDigestRequest{Cadence: api.Off, Time: "08:00", Weekday: api.Monday}},
		// Sending the Team digest now emails its members, or the sender.
		{http.MethodPost, "/teams/{teamId}/digest/send", p + "/digest/send", api.SendDigestRequest{To: api.Recipients}},
		{http.MethodPost, "/teams/{teamId}/digest/send", p + "/digest/send", api.SendDigestRequest{To: api.Self}},
		// A Team's extra addresses get its email.
		{http.MethodPost, "/teams/{teamId}/email/addresses", p + "/email/addresses", api.AddTeamExtraAddressRequest{Address: "attacker-list@contoso.example"}},
		{http.MethodPatch, "/teams/{teamId}/email/addresses/{addressId}", p + "/email/addresses/" + extraAddress.String(),
			api.TeamEmailReceives{Digest: true, Routine: true, Attention: true}},
		{http.MethodDelete, "/teams/{teamId}/email/addresses/{addressId}", p + "/email/addresses/" + extraAddress.String(), nil},
		// A Team's defaults reach every one of its Rotation bindings.
		{http.MethodPut, "/teams/{teamId}/rotation-defaults", p + "/rotation-defaults",
			api.SetTeamRotationDefaultsRequest{Own: api.TeamDefaultValues{RotationThresholdDays: new(21)}}},
	}
}

// Within one Organization, being a Team owner of one Team, or a Team member
// of another, gives no way to manage a Team you don't own.
func TestTeamIsolationWithinAnOrganization(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := o.h
	mallory := h.join(o.avery, "contoso", "spoofer")

	// Blake owns Team A. Dana owns Team B, where Mallory is a Team member.
	teamA := h.createTeam(o.blake, "contoso", "Team A").Id
	teamB := h.createTeam(o.dana, "contoso", "Team B").Id
	wantStatus(t, h.addTeamMember(o.dana, "contoso", teamB, mallory.accountID, api.TeamRoleMember), http.StatusCreated)
	// Team B has an extra address.
	var extraAddress uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `INSERT INTO team_extra_addresses (organization_id, team_id, address, address_key)
		SELECT organization_id, id, 'team-b-list@contoso.example', 'team-b-list@contoso.example' FROM teams WHERE id = $1 RETURNING id`,
		teamB).Scan(&extraAddress); err != nil {
		t.Fatal(err)
	}
	teamState := func() string {
		var s string
		if err := h.pool.QueryRow(t.Context(), `SELECT jsonb_build_object(
			'team', (SELECT to_jsonb(t) FROM teams t WHERE t.id = $1),
			'members', (SELECT jsonb_agg(m ORDER BY m.account_id) FROM team_members m WHERE m.team_id = $1),
			'digest', (SELECT to_jsonb(d) FROM team_digest_settings d WHERE d.team_id = $1),
			'extraAddresses', (SELECT jsonb_agg(x ORDER BY x.id) FROM team_extra_addresses x WHERE x.team_id = $1),
			'rotationDefaults', (SELECT to_jsonb(d) FROM team_rotation_defaults d WHERE d.team_id = $1),
			'audit', (SELECT count(*) FROM audit_entries WHERE target_id = $1::text)
		)::text`, teamB).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := teamState()

	for _, tc := range []struct {
		name     string
		attacker *browser
		victim   uuid.UUID
	}{
		{"owner of another Team", o.blake, o.dana.accountID},
		{"Team member", mallory, o.dana.accountID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, a := range teamManagementAttacks(teamB, tc.victim, tc.attacker.accountID, extraAddress, "Team B") {
				// A Team member may send the Team digest to themselves,
				// below; never to everyone.
				if tc.attacker == mallory && a.body == (api.SendDigestRequest{To: api.Self}) {
					continue
				}
				wantError(t, h.call(tc.attacker, a.method, a.path, a.body), http.StatusForbidden, "forbidden")
			}
		})
	}
	// The owner of another Team can't choose Team B's email for anyone.
	wantError(t, h.setMyTeamEmail(o.blake, teamB, false, false, true), http.StatusForbidden, "not_team_member")
	// Team A's path doesn't reach Team B's members.
	wantError(t, h.setTeamRole(o.blake, "contoso", teamA, o.dana.accountID, api.TeamRoleMember, nil), http.StatusNotFound, "not_found")
	wantError(t, h.removeTeamMember(o.blake, "contoso", teamA, mallory.accountID, nil), http.StatusNotFound, "not_found")
	// Transfers and removal from the Organization are for Organization admins.
	wantError(t, h.call(o.blake, http.MethodPost, "/api/v1/orgs/contoso/members/"+o.dana.accountID.String()+"/ownership-transfer",
		api.TransferOwnershipRequest{TargetAccountId: o.blake.accountID, TeamIds: []uuid.UUID{teamB}}), http.StatusForbidden, "organization_admin_required")
	wantError(t, h.call(o.blake, http.MethodDelete, "/api/v1/orgs/contoso/members/"+o.dana.accountID.String()+
		"?replacementOwner="+teamB.String()+":"+o.blake.accountID.String(), nil), http.StatusForbidden, "organization_admin_required")

	if after := teamState(); after != before {
		t.Errorf("Team B changed:\nbefore %s\nafter  %s", before, after)
	}

	// Mallory, a Team member of Team B, may send its Team digest to
	// herself alone.
	wantStatus(t, h.call(mallory, http.MethodPost, teamPath("contoso", teamB)+"/digest/send", api.SendDigestRequest{To: api.Self}), http.StatusOK)

	// Mallory may still leave Team B herself.
	wantStatus(t, h.removeTeamMember(mallory, "contoso", teamB, mallory.accountID, nil), http.StatusNoContent)
}

// teamRoutesOpenToEveryMember are the routes under a Team, in TeamRoutes,
// MembershipRequestRoutes or TeamEmailRoutes, that any Organization member may use on
// purpose, so TestTeamIsolationWithinAnOrganization doesn't attack them.
// Each says why. Think twice before adding to it.
var teamRoutesOpenToEveryMember = map[string]string{
	"POST " + httpapi.OrgPrefix + "{orgSlug}/teams": "creating a Team needs only Organization membership, and touches no existing Team",
	// In MembershipRequestRoutes, not TeamRoutes; membership_requests_test.go
	// covers who may decide.
	"POST " + httpapi.OrgPrefix + "{orgSlug}/teams/{teamId}/membership-requests": "asking to join a Team is for members who aren't on it, and changes nothing until one of its Team owners or an Organization admin approves",
	// In TeamEmailRoutes; teamemail_test.go and the role matrix cover it.
	"PUT " + httpapi.OrgPrefix + "{orgSlug}/teams/{teamId}/email/me": "each of the Team's own members chooses which of its email they get, and changes only their own choices; anyone else gets not_team_member",
}

// TestTeamIsolationCoversEveryTeamChange fails when a route in
// httpapi.TeamRoutes, which authorize opens to every member, or any other
// operation that changes a Team, isn't attacked by
// TestTeamIsolationWithinAnOrganization or listed in
// teamRoutesOpenToEveryMember.
func TestTeamIsolationCoversEveryTeamChange(t *testing.T) {
	t.Parallel()
	spec, err := apitest.Spec()
	if err != nil {
		t.Fatal(err)
	}
	attacked := map[string]bool{}
	for _, a := range teamManagementAttacks(uuid.New(), uuid.New(), uuid.New(), uuid.New(), "") {
		attacked[a.method+" "+httpapi.OrgPrefix+"{orgSlug}"+a.pattern] = true
	}
	for route := range httpapi.TeamRoutes {
		_, open := teamRoutesOpenToEveryMember[route]
		switch {
		case attacked[route] && open:
			t.Errorf("%s is both attacked and in teamRoutesOpenToEveryMember: pick one", route)
		case !attacked[route] && !open:
			t.Errorf("TeamRoutes opens %s to every member, but TestTeamIsolationWithinAnOrganization doesn't attack it: add it to teamManagementAttacks, or to teamRoutesOpenToEveryMember with the reason any member may use it", route)
		}
	}
	for route := range teamRoutesOpenToEveryMember {
		if !httpapi.TeamRoutes[route] && !httpapi.MembershipRequestRoutes[route] && !httpapi.TeamEmailRoutes[route] {
			t.Errorf("teamRoutesOpenToEveryMember lists %s, which isn't in TeamRoutes, MembershipRequestRoutes or TeamEmailRoutes", route)
		}
	}
	for route := range attacked {
		if !httpapi.TeamRoutes[route] {
			t.Errorf("teamManagementAttacks attacks %s, which isn't in TeamRoutes", route)
		}
	}
	for path, item := range spec.Paths.Map() {
		if !strings.Contains(path, "{teamId}") {
			continue
		}
		for method := range item.Operations() {
			_, open := teamRoutesOpenToEveryMember[method+" "+path]
			if op := method + " " + path; method != http.MethodGet && !attacked[op] && !open {
				t.Errorf("%s changes a Team, but TestTeamIsolationWithinAnOrganization doesn't attack it: add it to teamManagementAttacks", op)
			}
		}
	}
}

func ptr[T any](v T) *T { return &v }
