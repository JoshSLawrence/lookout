package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
)

// masterListOrg is an Organization with the fake Contoso (Tenant-wide) and
// Fabrikam (Owned-only) Entra tenants registered and synced, its admin
// Avery and its plain member Blake.
type masterListOrg struct {
	h             *harness
	avery, blake  *browser
	slug          string
	apps          []api.AppRegistration
	contoso, fabr uuid.UUID
}

func newMasterListOrg(t *testing.T) *masterListOrg {
	t.Helper()
	return newMasterListOrgWith(t, harnessOptions{})
}

// newMasterListOrgWith is newMasterListOrg, on a harness made with opts.
func newMasterListOrgWith(t *testing.T, opts harnessOptions) *masterListOrg {
	t.Helper()
	h := newHarness(t, opts)
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	blake := h.join(avery, "contoso", "member")
	h.registerFakeTenant(avery, "contoso", contosoSeed, "Contoso")
	h.registerFakeTenant(avery, "contoso", fabrikamSeed, "Fabrikam")
	h.sync(contosoSeed.TenantID)
	h.sync(fabrikamSeed.TenantID)
	return &masterListOrg{
		h: h, avery: avery, blake: blake, slug: "contoso",
		apps: h.appRegistrations(blake, "contoso", ""), contoso: contosoSeed.TenantID, fabr: fabrikamSeed.TenantID,
	}
}

// names lists the master list's app registrations matching query, as
// "tenant/display name", in the order the API returns them, as Blake (a
// plain member) sees them.
func (o *masterListOrg) names(t *testing.T, query string) []string {
	t.Helper()
	var out []string
	for _, a := range o.h.appRegistrations(o.blake, o.slug, query) {
		out = append(out, o.label(a))
	}
	return out
}

func (o *masterListOrg) label(a api.AppRegistration) string {
	tenant := "contoso"
	if a.EntraTenantId == o.fabr {
		tenant = "fabrikam"
	}
	return tenant + "/" + a.DisplayName
}

// except is every app registration but those named.
func (o *masterListOrg) except(names ...string) []string {
	var out []string
	for _, a := range o.apps {
		if l := o.label(a); !slices.Contains(names, l) {
			out = append(out, l)
		}
	}
	return out
}

func sorted(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return s
}

func TestMasterListFilters(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	const (
		payroll  = "contoso/Contoso Payroll API"
		hr       = "contoso/Contoso HR Portal"
		build    = "contoso/Contoso Build Pipeline"
		export   = "contoso/Contoso Data Export"
		crm      = "contoso/Contoso Legacy CRM"
		conn     = "contoso/" + azure.FakeConnectionAppName
		orders   = "fabrikam/Fabrikam Orders"
		website  = "fabrikam/Fabrikam Website"
		fabrConn = "fabrikam/" + azure.FakeConnectionAppName
	)
	all := []string{build, export, hr, crm, payroll, conn, orders, website, fabrConn}
	if got := sorted(o.names(t, "")); !slices.Equal(got, sorted(all)) {
		t.Fatalf("the whole master list = %v", got)
	}

	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"Entra tenant", "entraTenantId=" + o.fabr.String(), []string{orders, website, fabrConn}},
		{"name, ignoring case", "name=PAYROLL", []string{payroll}},
		{"name, anywhere in it", "name=line", []string{build}},
		{"name with LIKE wildcards matches them literally", "name=" + url.QueryEscape("%"), nil},
		{"name and Entra tenant together", "name=lookout&entraTenantId=" + o.contoso.String(), []string{conn}},
		// TestMasterListTeamFilters covers the Team, claimed and managed
		// filters, with claimed app registrations, and
		// TestMasterListManagedClientSecrets the unmanaged client secrets
		// filter, with Rotation bindings.
		{"at least 2 client secrets", "minClientSecrets=2", []string{build, payroll}},
		{"no client secrets", "maxClientSecrets=0", []string{crm}},
		{"exactly 1 client secret", "minClientSecrets=1&maxClientSecrets=1", o.except(crm, build, payroll)},
		{"expiring within 7 days", "expiringWithinDays=7", []string{build}},
		{"expiring within 21 days", "expiringWithinDays=21", []string{build, payroll}},
		{"expiring within 30 days", "expiringWithinDays=30", []string{build, payroll, orders}},
		{"expiring within 50 days", "expiringWithinDays=50", []string{build, export, payroll, orders}},
		{"has expired client secrets", "hasExpiredClientSecrets=true", []string{payroll}},
		{"has no expired client secrets", "hasExpiredClientSecrets=false", o.except(payroll)},
		// Contoso is Tenant-wide; in Owned-only Fabrikam, Lookout owns the
		// connection and Orders but not Website.
		{"write access", "writeAccess=true", o.except(website)},
		{"no write access", "writeAccess=false", []string{website}},
		{"filters combine", "expiringWithinDays=30&writeAccess=true&entraTenantId=" + o.fabr.String(), []string{orders}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sorted(o.names(t, tc.query)); !slices.Equal(got, sorted(tc.want)) {
				t.Errorf("%s: %v, want %v", tc.query, got, sorted(tc.want))
			}
			res := o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?limit=1&"+tc.query)
			wantStatus(t, res, http.StatusOK)
			if total := decode[api.AppRegistrationPage](t, res).Total; total != len(tc.want) {
				t.Errorf("%s: total %d, want %d", tc.query, total, len(tc.want))
			}
		})
	}

	// An app registration deleted in Entra stays listed, flagged, and
	// Lookout can no longer write to it.
	exportApp := findApp(o.apps, "Contoso Data Export")
	o.h.graph.RemoveApplication(o.contoso, exportApp.ObjectId)
	o.h.sync(o.contoso)
	if got := findApp(o.h.appRegistrations(o.blake, "contoso", "name=export"), "Contoso Data Export"); got == nil ||
		got.DeletedInEntraAt == nil || got.WriteAccess {
		t.Errorf("deleted in Entra: %+v", got)
	}
	if got := sorted(o.names(t, "writeAccess=false")); !slices.Equal(got, sorted([]string{export, website})) {
		t.Errorf("no write access after a deletion: %v", got)
	}

	// Each row carries what the master list shows.
	for _, a := range o.apps {
		switch o.label(a) {
		case conn, fabrConn:
			if !a.IsEntraConnection || !a.LookoutIsOwner || !a.WriteAccess {
				t.Errorf("%s: %+v", o.label(a), a)
			}
		case payroll:
			if a.ClientSecretCount != 2 || a.NextExpiryAt == nil || a.TeamId != nil || a.Managed || a.ClientSecrets[0].Managed {
				t.Errorf("%s: %+v", payroll, a)
			}
		case crm:
			if a.ClientSecretCount != 0 || a.NextExpiryAt != nil || len(a.Certificates) != 1 {
				t.Errorf("%s: %+v", crm, a)
			}
		}
	}
}

func TestMasterListValidation(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := h.signedIn("member")
	for _, q := range []string{
		"expiringWithinDays=0", "expiringWithinDays=3651", "minClientSecrets=-1", "sort=owner", "order=up",
		"limit=0", "name=" + strings.Repeat("x", 201), "cursor=not-a-cursor", "management=ignored",
		"management=managed&management=Managed",
		"hasExemptClientSecrets=maybe", "hasClientSecretsWithoutExpiryWarnings=maybe",
	} {
		res := h.get(b.Client, "/api/v1/orgs/contoso/app-registrations?"+q)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400\n%s", q, res.StatusCode, res.Body)
		}
	}
}

// TestMasterListSearch covers the master list's name filter, the one
// search (lists-at-scale.md §6.6): every word, in any order, in the display
// name or the application (client) ID, ignoring case and accents; best
// match first unless a sort is chosen; and, when nothing matches 4
// characters or more, the closest, of those the other filters keep.
func TestMasterListSearch(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	const (
		payroll  = "contoso/Contoso Payroll API"
		hr       = "contoso/Contoso HR Portal"
		build    = "contoso/Contoso Build Pipeline"
		export   = "contoso/Contoso Data Export"
		crm      = "contoso/Contoso Legacy CRM"
		conn     = "contoso/" + azure.FakeConnectionAppName
		fabrConn = "fabrikam/" + azure.FakeConnectionAppName
	)
	hrApp := findApp(o.apps, "Contoso HR Portal")
	q := func(s string) string { return "name=" + url.QueryEscape(s) }
	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"words in any order", q("api contoso PAYROLL"), []string{payroll}},
		{"accents and case ignored", q("PÄYRÔLL"), []string{payroll}},
		{"outer and inner spaces ignored", q("  contoso   hr  "), []string{hr}},
		{"every word must match", q("payroll portal"), nil},
		{"the application ID", q(hrApp.AppId.String()), []string{hr}},
		{"part of the application ID, in capitals", q(strings.ToUpper(hrApp.AppId.String()[:13])), []string{hr}},
		{"the name and the application ID together", q("portal " + hrApp.AppId.String()[:8]), []string{hr}},
		// Best match first: a word that starts with it, then contained.
		{"ranked", q("po"), []string{hr, export}},
		{"a sort chosen wins over the ranking", q("po") + "&sort=name", []string{export, hr}},
		{"descending with no sort is by name", q("po") + "&order=desc", []string{hr, export}},
		{"by name, descending", q("po") + "&sort=name&order=desc", []string{hr, export}},
		{"starts with it, then a word that starts with it", q("con"), []string{build, export, hr, crm, payroll, conn, fabrConn}},
		{"% matches itself", q("%"), nil},
		{"only spaces is no search", q("   "), []string{build, export, hr, crm, payroll, conn, fabrConn, "fabrikam/Fabrikam Orders", "fabrikam/Fabrikam Website"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := o.names(t, tc.query)
			want := tc.want
			// Two Entra connections share a name, so their order is their IDs'.
			if len(got) == len(want) && slices.Contains(want, conn) && slices.Contains(want, fabrConn) {
				got, want = sortedConns(got, conn, fabrConn), sortedConns(want, conn, fabrConn)
			}
			if tc.query == q("   ") {
				got, want = sorted(got), sorted(want)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: %v, want %v", tc.query, got, want)
			}
			// Paged, the same rows in the same order, and the total counts them.
			if paged := o.names(t, tc.query+"&limit=1"); !slices.Equal(sortedConns(paged, conn, fabrConn), sortedConns(o.names(t, tc.query), conn, fabrConn)) {
				t.Errorf("%s: pages of 1 = %v, one page = %v", tc.query, paged, got)
			}
			page := decode[api.AppRegistrationPage](t, o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?limit=1&"+tc.query))
			if page.Total != len(tc.want) || page.CloseMatches == nil || *page.CloseMatches {
				t.Errorf("%s: total %d, closeMatches %v; want %d, and false", tc.query, page.Total, page.CloseMatches, len(tc.want))
			}
		})
	}

	// Nothing matches 4 characters or more: the closest, of those the other
	// filters keep, up to the limit, not counted or paged.
	list := func(query string) api.AppRegistrationPage {
		t.Helper()
		res := o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?"+query)
		wantStatus(t, res, http.StatusOK)
		return decode[api.AppRegistrationPage](t, res)
	}
	for _, tc := range []struct {
		query string
		want  []string
	}{
		// The last letter wrong. A letter missing mid-word, "payrll", is
		// 0.57 near, under the pinned threshold (search.CloseMatchThreshold).
		{q("payrolk"), []string{payroll}},
		{q("payrolk") + "&limit=1", []string{payroll}},
		{q("payrolk") + "&sort=nextExpiry&order=desc", []string{payroll}},
		// The other filters still apply: Fabrikam has nothing close.
		{q("payrolk") + "&entraTenantId=" + o.fabr.String(), nil},
		// Fewer than 4 characters: none.
		{q("pyr"), nil},
		// Nothing close.
		{q("qzxwv"), nil},
	} {
		page := list(tc.query)
		var got []string
		for _, a := range page.AppRegistrations {
			got = append(got, o.label(a))
		}
		close := len(tc.want) > 0
		if !slices.Equal(got, tc.want) || page.Total != 0 || page.NextCursor != nil || page.CloseMatches == nil || *page.CloseMatches != close {
			t.Errorf("%s: %v (total %d, closeMatches %v, next %v), want %v (total 0, closeMatches %v, no next)",
				tc.query, got, page.Total, page.CloseMatches, page.NextCursor, tc.want, close)
		}
	}

	// A ranked list's cursor is only for a ranked list of the same search,
	// with a tier the search has. Another search's would skip or repeat
	// rows: "po"'s, after its first row, would skip most of "con"'s.
	ranked := list(q("con") + "&limit=2")
	if ranked.NextCursor == nil {
		t.Fatal("no next page of a ranked search")
	}
	wantStatus(t, o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?"+q("con")+"&limit=2&cursor="+*ranked.NextCursor), http.StatusOK)
	// The same search, spaced and cased otherwise, is the same list.
	wantStatus(t, o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?"+q("  con ")+"&limit=2&cursor="+*ranked.NextCursor), http.StatusOK)
	byName := list(q("con") + "&sort=name&limit=2")
	if byName.NextCursor == nil {
		t.Fatal("no next page of a search by name")
	}
	po := list(q("po") + "&limit=1")
	if po.NextCursor == nil {
		t.Fatal("no next page of a search for po")
	}
	for _, query := range []string{
		q("con") + "&cursor=" + *po.NextCursor,
		q("po") + "&cursor=" + *ranked.NextCursor,
		q("co") + "&sort=name&cursor=" + *byName.NextCursor,
		"sort=name&cursor=" + *byName.NextCursor,
		q("con") + "&sort=name&cursor=" + *ranked.NextCursor,
		q("con") + "&order=desc&cursor=" + *ranked.NextCursor,
		"cursor=" + *ranked.NextCursor,
		q("con") + "&cursor=" + *list("limit=2").NextCursor,
	} {
		wantError(t, o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?"+query), http.StatusBadRequest, "invalid_cursor")
	}
	for _, tier := range []string{"5", "-1", "3000000000"} {
		wantError(t, o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?"+q("con")+"&limit=2&cursor="+
			withCursorField(t, *ranked.NextCursor, "r", json.Number(tier), false)), http.StatusBadRequest, "invalid_cursor")
	}
}

// sortedConns is names with the two Entra connections, which share a
// name and so are ordered by their IDs, in a fixed order where they are.
func sortedConns(names []string, conn, fabrConn string) []string {
	out := slices.Clone(names)
	i, j := slices.Index(out, conn), slices.Index(out, fabrConn)
	if i >= 0 && j >= 0 && i > j {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func TestMasterListSortsAndPages(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	byName := o.names(t, "")
	for i := 1; i < len(byName); i++ {
		a, b := byName[i-1][strings.Index(byName[i-1], "/")+1:], byName[i][strings.Index(byName[i], "/")+1:]
		if strings.ToLower(a) > strings.ToLower(b) {
			t.Errorf("by name: %q before %q", a, b)
		}
	}
	// Descending reverses ties on ID too.
	reversed := slices.Clone(byName)
	slices.Reverse(reversed)
	if desc := o.names(t, "order=desc"); !slices.Equal(desc, reversed) {
		t.Errorf("by name, descending: %v", desc)
	}

	// The next expiry first, those with none last either way.
	asc := o.names(t, "sort=nextExpiry")
	if asc[0] != "contoso/Contoso Build Pipeline" || asc[1] != "contoso/Contoso Payroll API" || asc[len(asc)-1] != "contoso/Contoso Legacy CRM" {
		t.Errorf("by next expiry: %v", asc)
	}
	desc := o.names(t, "sort=nextExpiry&order=desc")
	if desc[0] != "contoso/Contoso HR Portal" || desc[len(desc)-2] != "contoso/Contoso Build Pipeline" || desc[len(desc)-1] != "contoso/Contoso Legacy CRM" {
		t.Errorf("by next expiry, descending: %v", desc)
	}
	counts := o.h.appRegistrations(o.blake, "contoso", "sort=clientSecretCount&order=desc")
	for i := 1; i < len(counts); i++ {
		if counts[i-1].ClientSecretCount < counts[i].ClientSecretCount {
			t.Errorf("by client secret count, descending: %d before %d", counts[i-1].ClientSecretCount, counts[i].ClientSecretCount)
		}
	}

	// Every sort pages the same as one big page.
	for _, q := range []string{"", "order=desc", "sort=nextExpiry", "sort=nextExpiry&order=desc", "sort=clientSecretCount", "sort=clientSecretCount&order=desc"} {
		whole := o.names(t, q)
		paged := o.names(t, strings.TrimPrefix(q+"&limit=2", "&"))
		if !slices.Equal(whole, paged) {
			t.Errorf("%s: pages of 2 = %v, one page = %v", q, paged, whole)
		}
	}

	// A cursor only works in the order that made it.
	res := o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?limit=2")
	page := decode[api.AppRegistrationPage](t, res)
	if page.NextCursor == nil || page.Total != len(o.apps) || len(page.AppRegistrations) != 2 {
		t.Fatalf("first page: %+v", page)
	}
	wantError(t, o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?sort=nextExpiry&cursor="+*page.NextCursor),
		http.StatusBadRequest, "invalid_cursor")
	// A cursor whose name Lookout couldn't have given out is a 400, never
	// a 500: sent as anyone may, past the contract test, as one too long
	// is longer than the API's cursors.
	crafter := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := crafter.signedIn("member")
	for what, name := range craftedNames {
		res := crafter.get(b.Client, "/api/v1/orgs/contoso/app-registrations?limit=2&cursor="+withCursorName(t, *page.NextCursor, name))
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("a cursor whose name has %s: status %d, want 400", what, res.StatusCode)
			continue
		}
		wantError(t, res, http.StatusBadRequest, "invalid_cursor")
	}
	// Nor one whose client secret count PostgreSQL's integer can't hold.
	byCount := decode[api.AppRegistrationPage](t, o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?sort=clientSecretCount&limit=2"))
	if byCount.NextCursor == nil {
		t.Fatal("no next page by client secret count")
	}
	wantStatus(t, o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?sort=clientSecretCount&limit=2&cursor="+
		withCursorField(t, *byCount.NextCursor, "c", json.Number("1"), false)), http.StatusOK)
	for _, count := range []string{"3000000000", "-3000000000", "-1"} {
		wantError(t, o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?sort=clientSecretCount&limit=2&cursor="+
			withCursorField(t, *byCount.NextCursor, "c", json.Number(count), false)), http.StatusBadRequest, "invalid_cursor")
	}

	// Later pages are read as of the first page's time, so a client secret
	// expiring between pages doesn't reorder them. A week on, Build
	// Pipeline's 6-day client secret has expired, which would move it from
	// first to near last by next expiry.
	whole := o.names(t, "sort=nextExpiry")
	res = o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations?sort=nextExpiry&limit=3")
	first := decode[api.AppRegistrationPage](t, res)
	o.h.entra.Now = func() time.Time { return time.Now().Add(7 * 24 * time.Hour) }
	defer func() { o.h.entra.Now = time.Now }()
	if o.names(t, "sort=nextExpiry")[0] == whole[0] {
		t.Fatal("a week on, the order by next expiry didn't change, so this checks nothing")
	}
	paged := make([]string, 0, len(whole))
	for _, a := range first.AppRegistrations {
		paged = append(paged, o.label(a))
	}
	paged = append(paged, o.names(t, "sort=nextExpiry&limit=3&cursor="+*first.NextCursor)...)
	if !slices.Equal(paged, whole) {
		t.Errorf("pages read across an expiry = %v, want %v", paged, whole)
	}
}

func TestAppRegistrationDetail(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	payroll := findApp(o.apps, "Contoso Payroll API")
	res := o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations/"+payroll.Id.String())
	wantStatus(t, res, http.StatusOK)
	d := decode[api.AppRegistrationDetail](t, res)
	if d.AppRegistration.Id != payroll.Id || len(d.AppRegistration.OwnerObjectIds) != 1 || len(d.AppRegistration.ClientSecrets) != 2 ||
		d.AppRegistration.ClientSecretCount != 2 || d.AppRegistration.NextExpiryAt == nil {
		t.Errorf("detail: %+v", d.AppRegistration)
	}
	if d.Note.Version != 0 || d.Note.Body != "" || d.Note.UpdatedBy != nil || len(d.ClientSecretNotes) != 0 || d.CanEditNotes {
		t.Errorf("a plain member's view of Notes nobody wrote: %+v", d)
	}
	wantError(t, o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations/"+uuid.NewString()), http.StatusNotFound, "not_found")
}

// setNote edits a Note: the app registration's own, or with secret, a
// client secret's.
func (h *harness) setNote(b *browser, slug string, appID uuid.UUID, secret *uuid.UUID, body string, version int) *response {
	h.t.Helper()
	path := "/api/v1/orgs/" + slug + "/app-registrations/" + appID.String()
	if secret != nil {
		path += "/client-secrets/" + secret.String()
	}
	return h.call(b, http.MethodPut, path+"/note", api.SetNoteRequest{Body: body, Version: version})
}

func (h *harness) appRegistration(b *browser, slug string, id uuid.UUID) api.AppRegistrationDetail {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/"+slug+"/app-registrations/"+id.String())
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.AppRegistrationDetail](h.t, res)
}

func TestNotes(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	h := o.h
	app := findApp(o.apps, "Contoso Payroll API")
	secret := app.ClientSecrets[0].Id

	// An Organization admin writes the first version.
	first := "Ask **the wages squad** first. <script>alert(1)</script>"
	res := h.setNote(o.avery, "contoso", app.Id, nil, first, 0)
	wantStatus(t, res, http.StatusOK)
	n := decode[api.Note](t, res)
	if n.Version != 1 || n.Body != first || n.UpdatedAt == nil || n.UpdatedBy == nil || n.UpdatedBy.Id != o.avery.accountID {
		t.Errorf("first version: %+v", n)
	}

	// Saving over a version that's no longer current is refused.
	wantError(t, h.setNote(o.avery, "contoso", app.Id, nil, "stale", 0), http.StatusConflict, "note_changed")
	wantError(t, h.setNote(o.avery, "contoso", app.Id, nil, "stale", 7), http.StatusConflict, "note_changed")
	second := "Ask the wages squad; rotate by hand."
	res = h.setNote(o.avery, "contoso", app.Id, nil, second, 1)
	wantStatus(t, res, http.StatusOK)
	if n := decode[api.Note](t, res); n.Version != 2 || n.Body != second {
		t.Errorf("second version: %+v", n)
	}
	// Saving the same text changes nothing.
	wantStatus(t, h.setNote(o.avery, "contoso", app.Id, nil, second, 2), http.StatusOK)

	// A client secret's Note.
	res = h.setNote(o.avery, "contoso", app.Id, &secret, "Used by the nightly export.", 0)
	wantStatus(t, res, http.StatusOK)
	// Only on that app registration's client secrets.
	other := findApp(o.apps, "Contoso HR Portal").ClientSecrets[0].Id
	wantError(t, h.setNote(o.avery, "contoso", app.Id, &other, "x", 0), http.StatusNotFound, "not_found")
	wantError(t, h.setNote(o.avery, "contoso", uuid.New(), nil, "x", 0), http.StatusNotFound, "not_found")

	d := h.appRegistration(o.avery, "contoso", app.Id)
	if d.Note.Body != second || d.Note.Version != 2 || !d.CanEditNotes || len(d.ClientSecretNotes) != 1 ||
		d.ClientSecretNotes[0].ClientSecretId != secret || d.ClientSecretNotes[0].Note.Version != 1 {
		t.Errorf("detail with Notes: %+v", d)
	}

	// Plain members read Notes, but can't edit those of an app
	// registration their Team doesn't claim (TestTeamMembersEditTheirTeamsNotes).
	if d := h.appRegistration(o.blake, "contoso", app.Id); d.Note.Body != second || d.CanEditNotes {
		t.Errorf("a plain member's view: %+v", d)
	}
	wantError(t, h.setNote(o.blake, "contoso", app.Id, nil, "mine now", 2), http.StatusForbidden, "forbidden")

	// Every edit is audited, with lengths, never the text or a hash of it.
	var org uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = 'contoso'`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	var entries int
	var details string
	if err := h.pool.QueryRow(t.Context(), `SELECT count(*), string_agg(details::text, ' ') FROM audit_entries
		WHERE organization_id = $1 AND action = 'note.edited'`, org).Scan(&entries, &details); err != nil {
		t.Fatal(err)
	}
	if entries != 3 {
		t.Errorf("%d note.edited entries, want 3", entries)
	}
	for _, text := range []string{"wages squad", "rotate by hand", "nightly export", "script"} {
		if strings.Contains(details, text) {
			t.Errorf("the audit log holds Note text %q: %s", text, details)
		}
	}
	if strings.Contains(details, "sha256") {
		t.Errorf("the audit log holds a hash of a Note: %s", details)
	}
	for _, want := range []string{`"length": 36`, `"clientSecretId": "` + secret.String()} {
		if !strings.Contains(details, want) {
			t.Errorf("the audit log lacks %s: %s", want, details)
		}
	}
}

func TestNotesValidation(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	avery := h.signedIn("operator")
	app := findApp(o.apps, "Contoso Payroll API")
	wantError(t, h.setNote(avery, "contoso", app.Id, nil, strings.Repeat("é", 10001), 0), http.StatusBadRequest, "bad_request")
	wantStatus(t, h.setNote(avery, "contoso", app.Id, nil, strings.Repeat("é", 10000), 0), http.StatusOK)
}

// Notes stay while an app registration is deleted in Entra, and are
// dropped with it 30 days on.
func TestDeletedAppRegistrationsAreDropped(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	h := o.h
	app := findApp(o.apps, "Contoso Data Export")
	wantStatus(t, h.setNote(o.avery, "contoso", app.Id, nil, "Keep me", 0), http.StatusOK)
	h.graph.RemoveApplication(o.contoso, app.ObjectId)
	h.sync(o.contoso)
	if n, err := h.syncer.DropDeleted(t.Context()); err != nil || n != 0 {
		t.Fatalf("DropDeleted right after the deletion = %d, %v", n, err)
	}
	if d := h.appRegistration(o.blake, "contoso", app.Id); d.AppRegistration.DeletedInEntraAt == nil || d.Note.Body != "Keep me" {
		t.Errorf("deleted in Entra: %+v", d)
	}

	h.syncer.Now = func() time.Time { return time.Now().Add(31 * 24 * time.Hour) }
	defer func() { h.syncer.Now = time.Now }()
	if n, err := h.syncer.DropDeleted(t.Context()); err != nil || n != 1 {
		t.Fatalf("DropDeleted 31 days on = %d, %v", n, err)
	}
	wantStatus(t, h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations/"+app.Id.String()), http.StatusNotFound)
	if n := h.count(`SELECT count(*) FROM notes WHERE app_registration_id = $1`, app.Id); n != 0 {
		t.Errorf("%d Notes outlived their app registration", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.dropped' AND target_id = $1
		AND acting_role = 'system' AND details->>'displayName' = 'Contoso Data Export'`, app.Id.String()); n != 1 {
		t.Errorf("%d audit entries for the drop, want 1", n)
	}
	// The rest stay.
	if got := len(h.appRegistrations(o.blake, "contoso", "")); got != len(o.apps)-1 {
		t.Errorf("%d app registrations left, want %d", got, len(o.apps)-1)
	}
}

func TestRefresh(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	h := o.h
	app := findApp(o.apps, "Contoso HR Portal")
	path := "/api/v1/orgs/contoso/app-registrations/" + app.Id.String() + "/refresh"

	// Changes in Entra show at once, owners too, which delta syncs miss.
	added := h.graph.AddClientSecret(o.contoso, app.ObjectId, azure.FakeCredential{DisplayName: "fresh", Lifetime: 3 * 24 * time.Hour})
	owner := uuid.New()
	h.graph.SetOwners(o.contoso, app.ObjectId, []uuid.UUID{owner})
	res := h.call(o.blake, http.MethodPost, path, nil)
	wantStatus(t, res, http.StatusOK)
	d := decode[api.AppRegistrationDetail](t, res).AppRegistration
	if d.ClientSecretCount != 2 || !slices.ContainsFunc(d.ClientSecrets, func(s api.ClientSecret) bool { return s.KeyId == added.KeyID }) ||
		!slices.Equal(d.OwnerObjectIds, []uuid.UUID{owner}) || d.RefreshedAt == nil {
		t.Errorf("after a refresh: %+v", d)
	}
	if got := o.names(t, "expiringWithinDays=7"); !slices.Contains(got, "contoso/Contoso HR Portal") {
		t.Errorf("the master list doesn't reflect the refresh: %v", got)
	}

	// Once every 10 seconds, whoever asks.
	res = h.call(o.avery, http.MethodPost, path, nil)
	wantError(t, res, http.StatusTooManyRequests, "rate_limited")
	if ra := res.Header.Get("Retry-After"); ra == "" || ra == "0" || len(ra) > 2 {
		t.Errorf("Retry-After = %q", ra)
	}
	// Other app registrations aren't held up.
	wantStatus(t, h.call(o.avery, http.MethodPost, "/api/v1/orgs/contoso/app-registrations/"+findApp(o.apps, "Contoso Payroll API").Id.String()+"/refresh", nil), http.StatusOK)

	// Deleted in Entra, it's flagged; restored, it's back.
	h.exec(`UPDATE app_registrations SET refreshed_at = now() - interval '11 seconds' WHERE id = $1`, app.Id)
	h.graph.RemoveApplication(o.contoso, app.ObjectId)
	res = h.call(o.blake, http.MethodPost, path, nil)
	wantStatus(t, res, http.StatusOK)
	if d := decode[api.AppRegistrationDetail](t, res).AppRegistration; d.DeletedInEntraAt == nil {
		t.Errorf("refreshing a deleted app registration: %+v", d)
	}
	h.exec(`UPDATE app_registrations SET refreshed_at = now() - interval '11 seconds' WHERE id = $1`, app.Id)
	h.graph.RestoreApplication(o.contoso, app.ObjectId)
	res = h.call(o.blake, http.MethodPost, path, nil)
	wantStatus(t, res, http.StatusOK)
	if d := decode[api.AppRegistrationDetail](t, res).AppRegistration; d.DeletedInEntraAt != nil {
		t.Errorf("refreshing a restored app registration: %+v", d)
	}

	// A connection Entra refuses says what to do.
	h.exec(`UPDATE app_registrations SET refreshed_at = NULL WHERE id = $1`, app.Id)
	h.graph.SetClientSecret(o.contoso, "rotated elsewhere")
	wantError(t, h.call(o.blake, http.MethodPost, path, nil), http.StatusBadGateway, "graph_failed")
	wantError(t, h.call(o.blake, http.MethodPost, "/api/v1/orgs/contoso/app-registrations/"+uuid.NewString()+"/refresh", nil),
		http.StatusNotFound, "not_found")
}

// Refreshes can't fan out into Graph traffic: each Account has 10 a minute,
// and each Entra tenant 30, whoever asks.
func TestRefreshBudgets(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	h := o.h
	refresh := func(b *browser, a api.AppRegistration) *response {
		t.Helper()
		return h.call(b, http.MethodPost, "/api/v1/orgs/contoso/app-registrations/"+a.Id.String()+"/refresh", nil)
	}
	// How many refreshes a budget lacks: one for every minute / budget
	// until it's full.
	used := func(scope string, subject uuid.UUID) int {
		t.Helper()
		budget := map[string]int{"account": entra.RefreshesPerAccount, "entra_tenant": entra.RefreshesPerTenant}[scope]
		return h.count(`SELECT coalesce(sum(ceil(greatest(extract(epoch FROM full_at - now()), 0) / (60.0 / $3))), 0)::integer
			FROM refresh_budgets WHERE scope = $1 AND subject_id = $2`, scope, subject, budget)
	}
	tenants := func() int {
		t.Helper()
		return used("entra_tenant", o.contoso) + used("entra_tenant", o.fabr)
	}
	if len(o.apps) != 9 {
		t.Fatalf("%d app registrations, want 9", len(o.apps))
	}

	// Blake has refreshed twice just now; 8 more spend his budget, and the
	// 11th is refused, taking nothing from the Entra tenant's or the app
	// registration's.
	h.exec(`INSERT INTO refresh_budgets (scope, subject_id, full_at) VALUES ('account', $1, now() + interval '12 seconds')`, o.blake.accountID)
	for _, a := range o.apps[:8] {
		wantStatus(t, refresh(o.blake, a), http.StatusOK)
	}
	if n := used("account", o.blake.accountID); n != 10 {
		t.Fatalf("Blake has used %d refreshes, want 10", n)
	}
	before := tenants()
	last := o.apps[8]
	res := refresh(o.blake, last)
	wantError(t, res, http.StatusTooManyRequests, "rate_limited")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "at most 10 app registrations a minute") {
		t.Errorf("message = %q", msg)
	}
	// One of Blake's refreshes comes back every 6 seconds.
	if ra, err := strconv.Atoi(res.Header.Get("Retry-After")); err != nil || ra < 1 || ra > 6 {
		t.Errorf("Retry-After = %q, want at most 6", res.Header.Get("Retry-After"))
	}
	if after := tenants(); after != before {
		t.Errorf("a refused refresh took from the Entra tenants' budgets: %d, then %d", before, after)
	}
	if n := h.count(`SELECT count(*) FROM app_registrations WHERE id = $1 AND refreshed_at IS NOT NULL`, last.Id); n != 0 {
		t.Error("a refused refresh took from the app registration's budget")
	}
	// Avery, another Account, still can.
	wantStatus(t, refresh(o.avery, last), http.StatusOK)

	// An Entra tenant that has just had 30 takes no more, from anyone,
	// until one comes back 2 seconds later; its neighbour still does.
	h.exec(`UPDATE app_registrations SET refreshed_at = NULL`)
	h.exec(`UPDATE refresh_budgets SET full_at = now() + interval '1 minute' WHERE scope = 'entra_tenant' AND subject_id = $1`, o.fabr)
	orders, hr := findApp(o.apps, "Fabrikam Orders"), findApp(o.apps, "Contoso HR Portal")
	res = refresh(o.avery, *orders)
	wantError(t, res, http.StatusTooManyRequests, "rate_limited")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "30 app registrations a minute in each Entra tenant") ||
		!strings.Contains(msg, "Try again in 2 seconds") {
		t.Errorf("message = %q", msg)
	}
	if ra := res.Header.Get("Retry-After"); ra != "2" {
		t.Errorf("Retry-After = %q, want 2", ra)
	}
	wantStatus(t, refresh(o.avery, *hr), http.StatusOK)
	// 2 seconds on, one is back, and only one.
	h.exec(`UPDATE refresh_budgets SET full_at = full_at - interval '2 seconds' WHERE scope = 'entra_tenant' AND subject_id = $1`, o.fabr)
	wantStatus(t, refresh(o.avery, *orders), http.StatusOK)
	wantError(t, refresh(o.avery, *findApp(o.apps, "Fabrikam Website")), http.StatusTooManyRequests, "rate_limited")
	// A minute on, it's full again.
	h.exec(`UPDATE refresh_budgets SET full_at = now() WHERE scope = 'entra_tenant' AND subject_id = $1`, o.fabr)
	wantStatus(t, refresh(o.avery, *findApp(o.apps, "Fabrikam Website")), http.StatusOK)
	if n := used("entra_tenant", o.fabr); n != 1 {
		t.Errorf("a full budget has %d used after one refresh, want 1", n)
	}
}
