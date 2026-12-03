package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

// The member directory and Team rosters (ADR-0012): the directory is for
// Organization admins, any member can search it by name, and a Team's
// member list is for its own Team members and Organization admins. Anyone
// else in the Organization sees only a Team's owners.

// browserFor signs a new browser in as accountID by starting a session for
// it directly, for Accounts the fake sign-in page doesn't list.
func (h *harness) browserFor(accountID uuid.UUID) *browser {
	h.t.Helper()
	n, err := h.sessions.Create(h.t.Context(), accountID)
	if err != nil {
		h.t.Fatal(err)
	}
	c := newBrowser(h.t, h.srv)
	u, err := url.Parse(h.base)
	if err != nil {
		h.t.Fatal(err)
	}
	c.Jar.SetCookies(u, []*http.Cookie{session.Cookie(session.CookieName, n.Token, session.Lifetime)})
	return &browser{Client: c, csrf: n.CSRFToken, accountID: accountID}
}

// seedAccount adds an Account that has never signed in, with an email and
// username, as a plain member of the Organization with slug, and returns
// its ID.
func (h *harness) seedAccount(slug, name, email, username string) uuid.UUID {
	h.t.Helper()
	var id uuid.UUID
	err := h.pool.QueryRow(h.t.Context(), `INSERT INTO accounts (entra_tenant_id, entra_object_id, display_name, email, username)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, '')) RETURNING id`, uuid.New(), uuid.New(), name, email, username).Scan(&id)
	if err != nil {
		h.t.Fatal(err)
	}
	h.exec(`INSERT INTO organization_members (organization_id, account_id, role)
		SELECT id, $2, 'member' FROM organizations WHERE slug = $1`, slug, id)
	return id
}

func (h *harness) searchMembers(b *browser, slug, query string) []api.AccountSummary {
	h.t.Helper()
	return h.searchMembersWithClose(b, slug, query).Accounts
}

// searchMembersWithClose is searchMembers' whole answer: the members that
// match, and those close to the search.
func (h *harness) searchMembersWithClose(b *browser, slug, query string) api.MemberSearchResults {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/"+slug+"/member-search?"+query)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.MemberSearchResults](h.t, res)
}

func accountNames(accounts []api.AccountSummary) []string {
	names := make([]string, len(accounts))
	for i, a := range accounts {
		names[i] = a.DisplayName
	}
	return names
}

// memberDirectoryOrg is Contoso, where Avery is the Organization admin and
// on no Team; Blake, a plain member, owns the Payments Team; Dana is a Team
// member of it; and Erin is a member who isn't on it. Frank is a member of
// Fabrikam only.
type memberDirectoryOrg struct {
	h                               *harness
	avery, blake, dana, erin, frank *browser
	payments                        api.Team
}

func newMemberDirectoryOrg(t *testing.T) *memberDirectoryOrg {
	t.Helper()
	return newMemberDirectoryOrgWith(t, harnessOptions{})
}

func newMemberDirectoryOrgWith(t *testing.T, opts harnessOptions) *memberDirectoryOrg {
	t.Helper()
	h := newHarness(t, opts)
	o := &memberDirectoryOrg{h: h, avery: h.signedIn("operator")}
	h.createOrg(o.avery, "Contoso", "contoso")
	o.blake = h.join(o.avery, "contoso", "member")
	o.dana = h.join(o.avery, "contoso", "invitee")
	o.erin = h.browserFor(h.seedAccount("contoso", "Erin Outsider", "erin@contoso.example", "erin@contoso.example"))
	h.createOrg(o.avery, "Fabrikam", "fabrikam")
	o.frank = h.browserFor(h.seedAccount("fabrikam", "Frank Fabrikam", "frank@fabrikam.example", "frank@fabrikam.example"))

	o.payments = h.createTeam(o.blake, "contoso", "Payments")
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)
	return o
}

// TestMemberDirectoryIsForOrganizationAdmins checks each endpoint that
// lists or describes members, for each role: the Organization admin, a
// Team owner, a Team member, an Organization member who isn't on the Team,
// and someone from another Organization.
func TestMemberDirectoryIsForOrganizationAdmins(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := o.h
	team := teamPath("contoso", o.payments.Id)

	type want struct {
		status int
		code   string
	}
	ok := want{status: http.StatusOK}
	adminOnly := want{http.StatusForbidden, "organization_admin_required"}
	teamOnly := want{http.StatusForbidden, "team_member_required"}
	notFound := want{http.StatusNotFound, "organization_not_found"}
	endpoints := []struct {
		path string
		// Each role's answer: Avery, Blake, Dana, Erin and Frank.
		admin, owner, member, outsider, otherOrg want
	}{
		{"/api/v1/orgs/contoso/members", ok, adminOnly, adminOnly, adminOnly, notFound},
		{"/api/v1/orgs/contoso/members/" + o.blake.accountID.String(), ok, adminOnly, adminOnly, adminOnly, notFound},
		{"/api/v1/orgs/contoso/member-search?q=blake", ok, ok, ok, ok, notFound},
		{team + "/members", ok, ok, ok, teamOnly, notFound},
		{team, ok, ok, ok, ok, notFound},
		{"/api/v1/orgs/contoso/teams", ok, ok, ok, ok, notFound},
	}
	roles := []struct {
		name string
		who  *browser
		want func(i int) want
	}{
		{"Organization admin", o.avery, func(i int) want { return endpoints[i].admin }},
		{"Team owner", o.blake, func(i int) want { return endpoints[i].owner }},
		{"Team member", o.dana, func(i int) want { return endpoints[i].member }},
		{"Organization member not on the Team", o.erin, func(i int) want { return endpoints[i].outsider }},
		{"member of another Organization", o.frank, func(i int) want { return endpoints[i].otherOrg }},
	}
	for _, role := range roles {
		t.Run(role.name, func(t *testing.T) {
			for i, ep := range endpoints {
				w := role.want(i)
				res := h.get(role.who.Client, ep.path)
				if w.code == "" {
					wantStatus(t, res, w.status)
				} else {
					wantError(t, res, w.status, w.code)
				}
			}
		})
	}

	// The roster is the whole Team, with last sign-ins, for the admin even
	// though she isn't on it.
	roster := decode[api.TeamMemberList](t, h.get(o.avery.Client, team+"/members")).Members
	if len(roster) != 2 {
		t.Errorf("roster = %+v, want Blake and Dana", roster)
	}
	// Someone outside the Team sees only who owns it, and how many are on
	// it, and its refusal says whom to ask.
	res := h.get(o.erin.Client, team+"/members")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Team owners") {
		t.Errorf("the refusal doesn't say whom to ask: %q", msg)
	}
	for _, path := range []string{team, "/api/v1/orgs/contoso/teams"} {
		res := h.get(o.erin.Client, path)
		if strings.Contains(string(res.Body), o.dana.accountID.String()) {
			t.Errorf("GET %s shows Erin a Team member who isn't a Team owner:\n%s", path, res.Body)
		}
	}
	got := decode[api.Team](t, h.get(o.erin.Client, team))
	if len(got.Owners) != 1 || got.Owners[0].Id != o.blake.accountID || got.MemberCount != 2 {
		t.Errorf("Erin sees %+v, want Blake as the only Team owner, of 2", got)
	}

	// Joining the Team shows Erin its roster; leaving hides it again.
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.erin.accountID, api.TeamRoleMember), http.StatusCreated)
	wantStatus(t, h.get(o.erin.Client, team+"/members"), http.StatusOK)
	wantStatus(t, h.removeTeamMember(o.erin, "contoso", o.payments.Id, o.erin.accountID, nil), http.StatusNoContent)
	wantError(t, h.get(o.erin.Client, team+"/members"), http.StatusForbidden, "team_member_required")

	// A Team owner promoted to Organization admin sees the directory, and
	// loses it again when demoted.
	wantStatus(t, h.setRole(o.avery, "contoso", o.blake.accountID, api.RoleAdmin), http.StatusOK)
	wantStatus(t, h.get(o.blake.Client, "/api/v1/orgs/contoso/members"), http.StatusOK)
	wantStatus(t, h.setRole(o.avery, "contoso", o.blake.accountID, api.RoleMember), http.StatusOK)
	wantError(t, h.get(o.blake.Client, "/api/v1/orgs/contoso/members"), http.StatusForbidden, "organization_admin_required")
}

// TestTeamOwnerAddsAMemberFoundBySearch is the picker's path: a Team owner
// who isn't an Organization admin can't list the members, but finds one by
// name and adds them.
func TestTeamOwnerAddsAMemberFoundBySearch(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := o.h
	wantError(t, h.get(o.blake.Client, "/api/v1/orgs/contoso/members"), http.StatusForbidden, "organization_admin_required")

	found := h.searchMembers(o.blake, "contoso", "q=erin")
	if len(found) != 1 || found[0].Id != o.erin.accountID {
		t.Fatalf("search for erin = %+v, want Erin", found)
	}
	res := h.addTeamMember(o.blake, "contoso", o.payments.Id, found[0].Id, api.TeamRoleMember)
	wantStatus(t, res, http.StatusCreated)
	roster := decode[api.TeamMemberList](t, h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/members")).Members
	if !slices.ContainsFunc(roster, func(m api.TeamMember) bool { return m.Account.Id == o.erin.accountID }) {
		t.Errorf("roster = %+v, want Erin on it", roster)
	}
	// Erin, now on the Team, sees its roster.
	wantStatus(t, h.get(o.erin.Client, teamPath("contoso", o.payments.Id)+"/members"), http.StatusOK)
}

// TestLastSignInsAreForOrganizationAdmins is the probe for reading anyone's
// last sign-in without being an Organization admin: any member can create a
// Team and add someone to it, so no response with Team members may show it
// to them (ADR-0012).
func TestLastSignInsAreForOrganizationAdmins(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := o.h
	// Erin, a plain member, creates a Team and adds Dana.
	probe := h.createTeam(o.erin, "contoso", "Probe")
	path := teamPath("contoso", probe.Id)
	responses := map[string]*response{
		"add":  h.addTeamMember(o.erin, "contoso", probe.Id, o.dana.accountID, api.TeamRoleMember),
		"role": h.setTeamRole(o.erin, "contoso", probe.Id, o.dana.accountID, api.TeamRoleOwner, nil),
		"list": h.get(o.erin.Client, path+"/members"),
		"team": h.get(o.erin.Client, path),
	}
	for what, res := range responses {
		if res.StatusCode >= 300 {
			t.Fatalf("%s: status %d\n%s", what, res.StatusCode, res.Body)
		}
		if strings.Contains(string(res.Body), "lastSignInAt") {
			t.Errorf("%s shows a plain member a last sign-in:\n%s", what, res.Body)
		}
	}

	// The Organization admin sees them on every one.
	for what, res := range map[string]*response{
		"add":  h.addTeamMember(o.avery, "contoso", probe.Id, o.blake.accountID, api.TeamRoleMember),
		"role": h.setTeamRole(o.avery, "contoso", probe.Id, o.blake.accountID, api.TeamRoleOwner, nil),
		"list": h.get(o.avery.Client, path+"/members"),
	} {
		if !strings.Contains(string(res.Body), `"lastSignInAt"`) {
			t.Errorf("%s doesn't show the Organization admin last sign-ins:\n%s", what, res.Body)
		}
	}
}

// TestMemberEndpointsNeedASession checks the changed endpoints answer 401 to
// a browser that isn't signed in.
func TestMemberEndpointsNeedASession(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := o.h
	anonymous := newBrowser(t, h.srv)
	for _, path := range []string{
		"/api/v1/orgs/contoso/members",
		"/api/v1/orgs/contoso/members/" + o.blake.accountID.String(),
		"/api/v1/orgs/contoso/member-search?q=blake",
		teamPath("contoso", o.payments.Id) + "/members",
	} {
		wantStatus(t, h.get(anonymous, path), http.StatusUnauthorized)
	}
}

func TestMemberSearch(t *testing.T) {
	parallel(t)
	o := newMemberDirectoryOrg(t)
	h := o.h
	// Matched by name, email or username, ignoring case.
	h.seedAccount("contoso", "Quinn Byemail", "quinn.nomatch@contoso.example", "")
	h.seedAccount("contoso", "Riley Byusername", "", "R.Handle@contoso.example")
	h.seedAccount("contoso", "Per%cent_ Person", "", "")
	h.seedAccount("contoso", "Member Mo", "", "")
	// Someone in another Organization whose name would match.
	h.seedAccount("fabrikam", "Blake Lookalike", "blake@fabrikam.example", "")

	for _, tc := range []struct {
		q    string
		want []string
	}{
		{"BLAKE", []string{"Blake Member"}},
		{"nomatch", []string{"Quinn Byemail"}},
		{"r.handle", []string{"Riley Byusername"}},
		{"fabrikam", []string{"Dana Invitee"}},
		// % and _ match themselves, not any characters.
		{"t_", []string{"Per%cent_ Person"}},
		{"%c", []string{"Per%cent_ Person"}},
		// Those whose display name starts with it come first.
		{"member", []string{"Member Mo", "Blake Member"}},
		// Spaces at either end don't count.
		{"  erin  ", []string{"Erin Outsider"}},
		{"nobody-has-this", []string{}},
	} {
		got := accountNames(h.searchMembers(o.blake, "contoso", "q="+url.QueryEscape(tc.q)))
		if !slices.Equal(got, tc.want) {
			t.Errorf("search for %q = %v, want %v", tc.q, got, tc.want)
		}
	}
	// Frank searches his own Organization only.
	if got := accountNames(h.searchMembers(o.frank, "fabrikam", "q=blake")); !slices.Equal(got, []string{"Blake Lookalike"}) {
		t.Errorf("Frank's search for blake = %v, want only Fabrikam's", got)
	}

	// Only who they are: no role, sign-ins or Teams.
	res := h.get(o.erin.Client, "/api/v1/orgs/contoso/member-search?q=blake")
	for _, field := range []string{"role", "lastSignInAt", "joinedAt", "teams"} {
		if strings.Contains(string(res.Body), `"`+field+`"`) {
			t.Errorf("search results include %s:\n%s", field, res.Body)
		}
	}

	// At most 20, or limit.
	for i := range 25 {
		h.seedAccount("contoso", fmt.Sprintf("Bulk Person %02d", i), "", "")
	}
	if n := len(h.searchMembers(o.erin, "contoso", "q=bulk")); n != 20 {
		t.Errorf("search returned %d, want the most, 20", n)
	}
	if got := accountNames(h.searchMembers(o.erin, "contoso", "q=bulk&limit=3")); !slices.Equal(got, []string{"Bulk Person 00", "Bulk Person 01", "Bulk Person 02"}) {
		t.Errorf("limit=3 returned %v", got)
	}

	// A query of one character, not counting spaces, is refused.
	wantError(t, h.get(o.erin.Client, "/api/v1/orgs/contoso/member-search?q="+url.QueryEscape(" b ")), http.StatusBadRequest, "invalid_member_search")
	// So are ones the spec forbids, which a client that ignores it might
	// still send.
	raw := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	erin := raw.browserFor(o.erin.accountID)
	for _, query := range []string{"q=b", "q=", "", "q=" + strings.Repeat("x", 201), "q=bulk&limit=21", "q=bulk&limit=0", "q=bulk&limit=x"} {
		wantStatus(t, raw.get(erin.Client, "/api/v1/orgs/contoso/member-search?"+query), http.StatusBadRequest)
	}
	// 200 characters is the one search's most (lists-at-scale.md §5.2).
	if got := h.searchMembersWithClose(o.erin, "contoso", "q="+strings.Repeat("x", 200)); len(got.Accounts)+len(got.CloseMatches) != 0 {
		t.Errorf("a search of 200 x's found %v", got)
	}
	// Two characters, as the words with one space between them: "a  b"
	// is three, and "a" with spaces around it, one.
	wantStatus(t, h.get(o.erin.Client, "/api/v1/orgs/contoso/member-search?q="+url.QueryEscape("b   m")), http.StatusOK)
	wantError(t, h.get(o.erin.Client, "/api/v1/orgs/contoso/member-search?q="+url.QueryEscape("\u3000b\u3000")), http.StatusBadRequest, "invalid_member_search")
}

// TestMemberSearchByTheSharedRules checks that member search matches as
// every search does (lists-at-scale.md §5.2, §5.3): case and accents
// ignored, every word in one of the fields, in any order; the best
// matches first; and, with fewer than the limit, close matches after.
func TestMemberSearchByTheSharedRules(t *testing.T) {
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
	h.seedAccount("contoso", "Anders Berg", "", "")
	h.seedAccount("contoso", "Aeoon Tester", "", "")

	for _, tc := range []struct {
		q    string
		want []string
	}{
		// Accents and case, on either side.
		{"muller", []string{"Zoë Müller"}},
		{"MÜLLER", []string{"Zoë Müller"}},
		{"zoë", []string{"Zoë Müller"}},
		// Every word, in any order, in any field, however many spaces.
		{"  muller   zoe ", []string{"Zoë Müller"}},
		{"zoe fabrikam", []string{"Zoë Müller"}},
		// The name is what was typed, starts with it, has a word that
		// starts with it, contains it; then a match in another field.
		{"pay", []string{"Pay", "Payton Pierce", "Mobile Pay", "Prepay Person", "Quentin Quill"}},
		{"anders", []string{"Anders Berg", "Ana Andersson"}},
	} {
		got := h.searchMembersWithClose(o.erin, "contoso", "q="+url.QueryEscape(tc.q))
		if names := accountNames(got.Accounts); !slices.Equal(names, tc.want) {
			t.Errorf("search for %q = %v, want %v", tc.q, names, tc.want)
		}
		if slices.ContainsFunc(got.CloseMatches, func(a api.AccountSummary) bool { return slices.Contains(tc.want, a.DisplayName) }) {
			t.Errorf("search for %q has a match among its close matches: %v", tc.q, accountNames(got.CloseMatches))
		}
	}

	// A typo: nothing matches, and the nearest are close matches.
	got := h.searchMembersWithClose(o.erin, "contoso", "q=andersn")
	if len(got.Accounts) != 0 || !slices.Contains(accountNames(got.CloseMatches), "Ana Andersson") {
		t.Errorf("search for andersn = %v, close %v; want none, and Ana Andersson close", accountNames(got.Accounts), accountNames(got.CloseMatches))
	}
	// They fill only what's left of the limit.
	if got := h.searchMembersWithClose(o.erin, "contoso", "q=andersn&limit=1"); len(got.CloseMatches) != 1 {
		t.Errorf("search for andersn with limit 1 has %d close matches, want 1", len(got.CloseMatches))
	}
	if got := h.searchMembersWithClose(o.erin, "contoso", "q=pay&limit=5"); len(got.Accounts) != 5 || len(got.CloseMatches) != 0 {
		t.Errorf("search for pay with limit 5 = %v, close %v; want 5, and none close", accountNames(got.Accounts), accountNames(got.CloseMatches))
	}
	// None for fewer than 4 characters, counted as typed. At the pinned
	// 0.6, a word of three letters is never near a name it isn't in, so
	// this one has a letter that folds to two: "æon", folded "aeon", is
	// near Aeoon Tester.
	if got := h.searchMembersWithClose(o.erin, "contoso", "q="+url.QueryEscape("æon")); len(got.Accounts)+len(got.CloseMatches) != 0 {
		t.Errorf("search for æon = %v, close %v; want nothing", accountNames(got.Accounts), accountNames(got.CloseMatches))
	}
	// Typed as four, it is.
	if got := h.searchMembersWithClose(o.erin, "contoso", "q=aeon"); !slices.Contains(accountNames(got.CloseMatches), "Aeoon Tester") {
		t.Errorf("search for aeon has close matches %v, want Aeoon Tester among them", accountNames(got.CloseMatches))
	}
	// Only the Organization's members, close matches too.
	h.seedAccount("fabrikam", "Ana Anderssen", "", "")
	if got := h.searchMembersWithClose(o.frank, "fabrikam", "q=andersn"); !slices.Equal(accountNames(got.CloseMatches), []string{"Ana Anderssen"}) {
		t.Errorf("Frank's search for andersn has close matches %v, want only Fabrikam's", accountNames(got.CloseMatches))
	}
}

// TestMemberSearchIsRateLimited bounds how fast a member who isn't an
// Organization admin can sweep the member directory through search: about
// 30 searches a minute per Account, in bursts of 10. Organization admins,
// who can list every member anyway, aren't limited.
func TestMemberSearchIsRateLimited(t *testing.T) {
	parallel(t)
	clock := signInClock()
	o := newMemberDirectoryOrgWith(t, harnessOptions{memberSearches: httpapi.NewMemberSearchLimiter(clock.Now)})
	h := o.h
	wantStatus(t, h.accept(o.blake, h.invite(o.avery, "fabrikam", fakeIdentity("member").UPN).Id), http.StatusOK)
	search := func(b *browser) *response {
		return h.get(b.Client, "/api/v1/orgs/contoso/member-search?q=blake")
	}

	for range 10 {
		wantStatus(t, search(o.blake), http.StatusOK)
	}
	res := search(o.blake)
	wantError(t, res, http.StatusTooManyRequests, "member_search_rate_limited")
	if got := res.Header.Get("Retry-After"); got != "2" {
		t.Errorf("Retry-After = %q, want 2: one search every 2 seconds", got)
	}
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Wait 2 seconds") {
		t.Errorf("the message doesn't say how long to wait: %q", msg)
	}

	// The budget is the Account's, shared across its Organizations: Blake
	// is a plain member of Fabrikam too, and has none left there either.
	wantError(t, h.get(o.blake.Client, "/api/v1/orgs/fabrikam/member-search?q=frank"), http.StatusTooManyRequests, "member_search_rate_limited")

	// Each Account has its own budget, and Organization admins have none.
	wantStatus(t, search(o.dana), http.StatusOK)
	for range 20 {
		wantStatus(t, search(o.avery), http.StatusOK)
	}
	wantStatus(t, h.get(o.frank.Client, "/api/v1/orgs/fabrikam/member-search?q=frank"), http.StatusOK)

	// One more every 2 seconds, and a whole burst after a quiet spell.
	clock.advance(time.Second)
	wantError(t, search(o.blake), http.StatusTooManyRequests, "member_search_rate_limited")
	clock.advance(time.Second)
	wantStatus(t, search(o.blake), http.StatusOK)
	wantError(t, search(o.blake), http.StatusTooManyRequests, "member_search_rate_limited")
	clock.advance(20 * time.Second)
	for range 10 {
		wantStatus(t, search(o.blake), http.StatusOK)
	}
	wantError(t, search(o.blake), http.StatusTooManyRequests, "member_search_rate_limited")

	// Promoted to Organization admin, Blake isn't limited; demoted, he is
	// again.
	wantStatus(t, h.setRole(o.avery, "contoso", o.blake.accountID, api.RoleAdmin), http.StatusOK)
	wantStatus(t, search(o.blake), http.StatusOK)
	wantStatus(t, h.setRole(o.avery, "contoso", o.blake.accountID, api.RoleMember), http.StatusOK)
	wantError(t, search(o.blake), http.StatusTooManyRequests, "member_search_rate_limited")

	if !strings.Contains(h.logs.String(), "rate-limited a member search") {
		t.Error("the refused member searches weren't logged")
	}
}
