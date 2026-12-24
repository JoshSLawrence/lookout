package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// The last of the lists that loaded whole, a page at a time
// (lists-at-scale.md §9, slice 9): the Invitations, the delivery log, a
// Registered vault's Rotation bindings and the unregistered vaults in use.
// Each takes limit, 25 by default and at most 100, and cursor, and returns
// total and nextCursor; each is for Organization admins only, as before.

// pages walks a list page by page with limit, asking with get, and returns
// every row's key in order, with the total each page said.
func pages[L any](t *testing.T, get func(query string) L, limit int, rows func(L) []string, total func(L) int, next func(L) *string) ([]string, []int) {
	t.Helper()
	var keys []string
	var totals []int
	cursor := ""
	for range 100 {
		page := get(fmt.Sprintf("limit=%d%s", limit, cursor))
		got := rows(page)
		if len(got) > limit {
			t.Fatalf("a page of %d rows, more than the limit %d", len(got), limit)
		}
		keys = append(keys, got...)
		totals = append(totals, total(page))
		n := next(page)
		if n == nil {
			return keys, totals
		}
		if len(got) != limit {
			t.Errorf("a page of %d rows, short of the limit %d, has a next page", len(got), limit)
		}
		cursor = "&cursor=" + url.QueryEscape(*n)
	}
	t.Fatal("more than 100 pages")
	return nil, nil
}

// invitationsOrg is Contoso with Avery, its Organization admin, and Blake,
// a member, and Invitations seeded straight into the database.
type invitationsOrg struct {
	h            *harness
	avery, blake *browser
	orgID        uuid.UUID
}

func newInvitationsOrg(t *testing.T) *invitationsOrg {
	t.Helper()
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	blake := h.join(avery, "contoso", "member")
	// Blake's, accepted, so the seeded ones are all there are.
	h.exec(`DELETE FROM invitations WHERE organization_id = $1`, org.Id)
	return &invitationsOrg{h: h, avery: avery, blake: blake, orgID: org.Id}
}

// seed adds n Invitations, to each address that format makes of 1 to n,
// its %s the number with as many digits as n has, a minute apart, the
// first the oldest, with the status given.
func (o *invitationsOrg) seed(format string, n int, status string) {
	o.h.t.Helper()
	responded := "NULL"
	if status != "pending" {
		responded = "now()"
	}
	o.h.exec(`INSERT INTO invitations (organization_id, email, status, invited_by, created_at, sent_at, expires_at, responded_at)
		SELECT $1, format($2, lpad(n::text, length($5::text), '0')), $3, $4, now() - make_interval(mins => $5 - n), now(),
			now() + interval '14 days', `+responded+`
		FROM generate_series(1, $5::int) n`, o.orgID, format, status, o.avery.accountID, n)
}

func (o *invitationsOrg) list(t *testing.T, query string) api.InvitationList {
	t.Helper()
	res := o.h.get(o.avery.Client, "/api/v1/orgs/contoso/invitations?"+query)
	wantStatus(t, res, http.StatusOK)
	return decode[api.InvitationList](t, res)
}

func invitationEmails(l api.InvitationList) []string {
	out := make([]string, len(l.Invitations))
	for i, inv := range l.Invitations {
		out[i] = inv.Email
	}
	return out
}

// TestListInvitationsPages walks the Invitations page by page, newest
// first, plain and searched: every one comes once, in order, with the same
// total on each page, and pending counts the pending ones whatever the
// search; an Invitation sent between two pages neither repeats nor hides
// one; and close matches come only when nothing matches.
func TestListInvitationsPages(t *testing.T) {
	parallel(t)
	o := newInvitationsOrg(t)
	o.seed("person%s@contoso.example", 60, "pending")
	o.seed("ana.andersson%s@fabrikam.example", 12, "revoked")
	// Expired: pending, but not counted as such.
	o.h.exec(`UPDATE invitations SET expires_at = now() - interval '1 day' WHERE email IN ('person01@contoso.example', 'person02@contoso.example')`)

	first := o.list(t, "")
	if len(first.Invitations) != 25 || first.Total != 72 || first.Pending != 58 || first.NextCursor == nil || first.CloseMatches {
		t.Fatalf("with no limit: %d of %d, %d pending, next %v", len(first.Invitations), first.Total, first.Pending, first.NextCursor)
	}
	// Newest first: the Anderssons were seeded last, the twelfth newest.
	if first.Invitations[0].Email != "ana.andersson12@fabrikam.example" {
		t.Errorf("the newest is %s", first.Invitations[0].Email)
	}
	get := func(query string) api.InvitationList { return o.list(t, query) }
	next := func(l api.InvitationList) *string { return l.NextCursor }
	total := func(l api.InvitationList) int { return l.Total }
	for _, limit := range []int{1, 7, 25, 100} {
		emails, totals := pages(t, get, limit, invitationEmails, total, next)
		if len(emails) != 72 || totals[0] != 72 || slices.ContainsFunc(totals, func(n int) bool { return n != 72 }) {
			t.Errorf("limit %d: reached %d, totals %v", limit, len(emails), totals)
		}
		seen := map[string]bool{}
		for _, e := range emails {
			if seen[e] {
				t.Errorf("limit %d: %s twice", limit, e)
			}
			seen[e] = true
		}
		if emails[0] != "ana.andersson12@fabrikam.example" || emails[71] != "person01@contoso.example" {
			t.Errorf("limit %d: from %s to %s", limit, emails[0], emails[71])
		}
	}

	// One sent between two pages is newer than both, so it's on neither.
	page := o.list(t, "limit=10")
	o.h.invite(o.avery, "contoso", "newcomer@contoso.example")
	rest, _ := pages(t, func(query string) api.InvitationList {
		return o.list(t, query+"&cursor="+url.QueryEscape(*page.NextCursor))
	}, 100, invitationEmails, total, func(api.InvitationList) *string { return nil })
	if all := append(invitationEmails(page), rest...); len(all) != 72 || slices.Contains(all, "newcomer@contoso.example") {
		t.Errorf("after one was sent: %d, the new one among them: %t", len(all), slices.Contains(all, "newcomer@contoso.example"))
	}

	// A search ranks, then newest first: "ana" starts the Anderssons'
	// addresses, and is in no other.
	searched := o.list(t, "q=ana&limit=5")
	if searched.Total != 12 || searched.Pending != 59 || len(searched.Invitations) != 5 ||
		searched.Invitations[0].Email != "ana.andersson12@fabrikam.example" {
		t.Errorf("q=ana: %v of %d, %d pending", invitationEmails(searched), searched.Total, searched.Pending)
	}
	emails, totals := pages(t, func(query string) api.InvitationList { return o.list(t, "q=ana&"+query) }, 5, invitationEmails, total, next)
	if len(emails) != 12 || totals[len(totals)-1] != 12 {
		t.Errorf("q=ana, paged: %v", emails)
	}
	// Words in any order, each anywhere: "fabrikam andersson07".
	if got := invitationEmails(o.list(t, "q="+url.QueryEscape("fabrikam ANDERSSON07"))); !slices.Equal(got, []string{"ana.andersson07@fabrikam.example"}) {
		t.Errorf("two words: %v", got)
	}
	// Close matches, only when nothing matches and 4 characters or more
	// were typed: never paged or counted.
	close := o.list(t, "q=andersonn")
	if !close.CloseMatches || close.Total != 0 || close.NextCursor != nil || len(close.Invitations) == 0 ||
		!strings.Contains(close.Invitations[0].Email, "andersson") {
		t.Errorf("q=andersonn: %v, close %t, total %d", invitationEmails(close), close.CloseMatches, close.Total)
	}
	if got := o.list(t, "q=zqx"); got.CloseMatches || len(got.Invitations) != 0 || got.Total != 0 {
		t.Errorf("q=zqx: %+v", got)
	}

	// countOnly counts, and lists nothing.
	if got := o.list(t, "q=ana&countOnly=true"); got.Total != 12 || got.Pending != 59 || len(got.Invitations) != 0 || got.NextCursor != nil {
		t.Errorf("countOnly: %+v", got)
	}

	// The best tier first, then newest first within it: an address that
	// starts with "ana", then one with a word that does, then one that
	// only contains it, however new; and an address typed in full first.
	o.h.invite(o.avery, "contoso", "dana@contoso.example")
	o.h.exec(`UPDATE invitations SET created_at = now() - interval '1 year' WHERE email = 'ana.andersson05@fabrikam.example'`)
	o.h.exec(`UPDATE invitations SET email = 'team.ana@fabrikam.example', created_at = now() WHERE email = 'ana.andersson01@fabrikam.example'`)
	ranked := invitationEmails(o.list(t, "q=ana&limit=100"))
	if len(ranked) != 13 || ranked[0] != "ana.andersson12@fabrikam.example" || ranked[9] != "ana.andersson02@fabrikam.example" ||
		ranked[10] != "ana.andersson05@fabrikam.example" || ranked[11] != "team.ana@fabrikam.example" || ranked[12] != "dana@contoso.example" {
		t.Errorf("q=ana, ranked: %v", ranked)
	}
	if got := invitationEmails(o.list(t, "q=dana@contoso.example")); len(got) != 1 || got[0] != "dana@contoso.example" {
		t.Errorf("an address in full: %v", got)
	}
}

// TestListInvitationsIsForOrganizationAdmins keeps the Invitations for
// Organization admins, whatever is asked of them: a page, a search, a
// count, or a bad cursor, which a member never learns is bad.
func TestListInvitationsIsForOrganizationAdmins(t *testing.T) {
	parallel(t)
	o := newInvitationsOrg(t)
	o.seed("person%s@contoso.example", 30, "pending")
	page := o.list(t, "limit=2")
	for _, query := range []string{"", "q=person", "countOnly=true", "limit=2&cursor=" + *page.NextCursor, "cursor=nope"} {
		res := o.h.get(o.blake.Client, "/api/v1/orgs/contoso/invitations?"+query)
		wantError(t, res, http.StatusForbidden, "organization_admin_required")
		if strings.Contains(string(res.Body), "person0") {
			t.Errorf("%q shows a member an Invitation", query)
		}
	}
}

// TestListInvitationsValidation refuses a limit or search out of bounds,
// and a cursor it didn't give out for the same search, with a 400.
func TestListInvitationsValidation(t *testing.T) {
	parallel(t)
	o := newInvitationsOrg(t)
	o.seed("person%s@contoso.example", 30, "pending")
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := h.browserFor(o.avery.accountID)
	get := func(query string) *response { return h.get(b.Client, "/api/v1/orgs/contoso/invitations?"+query) }
	for _, q := range []string{"q=" + strings.Repeat("x", 201), "limit=0", "limit=101", "limit=ten", "countOnly=yes", "q=%00", "q=pay%FF"} {
		wantError(t, get(q), http.StatusBadRequest, "bad_request")
	}
	wantError(t, get("countOnly=true&limit=101"), http.StatusBadRequest, "bad_request")
	wantError(t, get("countOnly=true&cursor=12345"), http.StatusBadRequest, "invalid_cursor")
	wantStatus(t, get("q="+strings.Repeat("x", 200)), http.StatusOK)

	page := o.list(t, "limit=1")
	searched := o.list(t, "q=person&limit=1")
	members := decode[api.MemberList](t, o.h.get(o.avery.Client, "/api/v1/orgs/contoso/members?limit=1"))
	wantStatus(t, get("limit=1&cursor="+*page.NextCursor), http.StatusOK)
	for what, cursor := range map[string]string{
		"of another search":         *searched.NextCursor,
		"of the member directory":   *members.NextCursor,
		"of characters none has":    url.QueryEscape("a b!"),
		"with no ID":                withCursorField(t, *page.NextCursor, "i", "00000000-0000-0000-0000-000000000000", true),
		"with a tier past the last": withCursorField(t, *page.NextCursor, "t", 5, false),
		"with no time":              withCursorField(t, *page.NextCursor, "a", "0001-01-01T00:00:00Z", true),
		"with another field":        withCursorField(t, *page.NextCursor, "x", 1, false),
	} {
		res := get("limit=1&cursor=" + cursor)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("a cursor %s: status %d, want 400", what, res.StatusCode)
			continue
		}
		wantError(t, res, http.StatusBadRequest, "invalid_cursor")
	}
}

// TestListDeliveriesPages walks the delivery log page by page, newest
// first: every delivery comes once, in order, with the total on each page.
// It's for Organization admins only, and refuses a limit out of bounds and
// a cursor it didn't give out.
func TestListDeliveriesPages(t *testing.T) {
	parallel(t)
	o := newInvitationsOrg(t)
	h := o.h
	h.exec(`WITH e AS (
			INSERT INTO notification_events (organization_id, kind, created_at)
			SELECT $1, 'mail_connection_test', now() - make_interval(mins => 70 - n) FROM generate_series(1, 70) n
			RETURNING id, created_at
		)
		INSERT INTO notification_deliveries (event_id, organization_id, recipient, recipient_key, subject, created_at)
		SELECT e.id, $1, 'r' || to_char(e.created_at, 'HH24MISS') || '@contoso.example', 'k' || e.id, 'Test', e.created_at FROM e`, o.orgID)
	// Two at one time, which only the ID orders.
	h.exec(`UPDATE notification_deliveries SET created_at = (SELECT max(created_at) FROM notification_deliveries WHERE organization_id = $1)
		WHERE id IN (SELECT id FROM notification_deliveries WHERE organization_id = $1 ORDER BY created_at DESC OFFSET 1 LIMIT 1)`, o.orgID)

	list := func(query string) api.NotificationDeliveryList {
		t.Helper()
		res := h.get(o.avery.Client, "/api/v1/orgs/contoso/notification-deliveries?"+query)
		wantStatus(t, res, http.StatusOK)
		return decode[api.NotificationDeliveryList](t, res)
	}
	first := list("")
	if len(first.Deliveries) != 25 || first.Total != 70 || first.NextCursor == nil {
		t.Fatalf("with no limit: %d of %d, next %v", len(first.Deliveries), first.Total, first.NextCursor)
	}
	ids := func(l api.NotificationDeliveryList) []string {
		out := make([]string, len(l.Deliveries))
		for i, d := range l.Deliveries {
			out[i] = d.Id.String()
		}
		return out
	}
	want := []string{}
	rows, err := h.pool.Query(t.Context(), `SELECT id::text FROM notification_deliveries WHERE organization_id = $1 ORDER BY created_at DESC, id DESC`, o.orgID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		want = append(want, id)
	}
	for _, limit := range []int{1, 9, 100} {
		got, totals := pages(t, list, limit, ids, func(l api.NotificationDeliveryList) int { return l.Total },
			func(l api.NotificationDeliveryList) *string { return l.NextCursor })
		if !slices.Equal(got, want) || slices.ContainsFunc(totals, func(n int) bool { return n != 70 }) {
			t.Errorf("limit %d: reached %d of %d in order: %t; totals %v", limit, len(got), len(want), slices.Equal(got, want), totals)
		}
	}

	for _, query := range []string{"", "limit=1&cursor=" + *first.NextCursor, "cursor=nope"} {
		wantError(t, h.get(o.blake.Client, "/api/v1/orgs/contoso/notification-deliveries?"+query), http.StatusForbidden, "organization_admin_required")
	}
	crafter := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	b := crafter.browserFor(o.avery.accountID)
	get := func(query string) *response {
		return crafter.get(b.Client, "/api/v1/orgs/contoso/notification-deliveries?"+query)
	}
	for _, q := range []string{"limit=0", "limit=101", "limit=ten"} {
		wantError(t, get(q), http.StatusBadRequest, "bad_request")
	}
	o.seed("person%s@contoso.example", 3, "pending")
	invitations := o.list(t, "limit=1")
	for what, cursor := range map[string]string{
		"of the Invitations":     *invitations.NextCursor,
		"of characters none has": url.QueryEscape("a b!"),
		"with no ID":             withCursorField(t, *first.NextCursor, "i", "00000000-0000-0000-0000-000000000000", true),
		"with another field":     withCursorField(t, *first.NextCursor, "x", 1, false),
	} {
		res := get("cursor=" + cursor)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("a cursor %s: status %d, want 400", what, res.StatusCode)
			continue
		}
		wantError(t, res, http.StatusBadRequest, "invalid_cursor")
	}
}

// TestListRegisteredVaultBindingsRefusals: a Registered vault's bindings
// are for Organization admins; another Organization's vault is a 404; and a
// limit out of bounds, or a cursor another vault's list gave out, is a 400.
func TestListRegisteredVaultBindingsRefusals(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	o.onVault(v)
	other := o.registerVault("Empty", "https://contoso-empty.vault.azure.net/", o.contoso)
	h.exec(`INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name, registered_vault_id,
			lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		SELECT organization_id, app_registration_id, vault_uri, 'more-' || n, registered_vault_id, 180, 40, 30, 15, 0 FROM rotation_bindings, generate_series(1, 3) n
		WHERE registered_vault_id = $1`, v.Id)
	page := o.vaultBindings(v.Id, "limit=1")
	if page.NextCursor == nil || page.Total != 4 {
		t.Fatalf("listed %+v", page)
	}
	path := keyVaultPath(v.Id) + "/bindings"
	for _, query := range []string{"", "limit=1&cursor=" + *page.NextCursor, "cursor=nope"} {
		wantError(t, h.get(o.blake.Client, path+"?"+query), http.StatusForbidden, "organization_admin_required")
	}
	wantError(t, h.get(o.avery.Client, keyVaultPath(uuid.New())+"/bindings"), http.StatusNotFound, "not_found")

	crafter := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	b := crafter.browserFor(o.avery.accountID)
	get := func(id uuid.UUID, query string) *response {
		return crafter.get(b.Client, keyVaultPath(id)+"/bindings?"+query)
	}
	for _, q := range []string{"limit=0", "limit=101", "limit=ten"} {
		wantError(t, get(v.Id, q), http.StatusBadRequest, "bad_request")
	}
	wantStatus(t, get(v.Id, "limit=1&cursor="+*page.NextCursor), http.StatusOK)
	for what, c := range map[string]string{
		"of another vault":       *page.NextCursor,
		"of characters none has": url.QueryEscape("a b!"),
		"with a name with a NUL": withCursorName(t, *page.NextCursor, "a\u0000b"),
		"with a name of 5,000":   withCursorName(t, *page.NextCursor, strings.Repeat("a", 5000)),
		"with no ID":             withCursorField(t, *page.NextCursor, "i", "00000000-0000-0000-0000-000000000000", true),
		"with another field":     withCursorField(t, *page.NextCursor, "x", 1, false),
	} {
		id := v.Id
		if what == "of another vault" {
			id = other
		}
		res := get(id, "limit=1&cursor="+c)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("a cursor %s: status %d, want 400", what, res.StatusCode)
			continue
		}
		wantError(t, res, http.StatusBadRequest, "invalid_cursor")
	}
}

// TestListUnregisteredVaultsRefusals: the unregistered vaults in use are for
// Organization admins, and a limit out of bounds, or a cursor it didn't
// give out, is a 400.
func TestListUnregisteredVaultsRefusals(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	uri := "https://contoso-a.vault.azure.net/"
	wantStatus(t, o.createBinding(o.avery, o.hr, *o.hr.ClientSecrets[0].DisplayName,
		api.CreateRotationBindingRequest{VaultUri: &uri, AdoptCurrentValue: new(true)}), http.StatusCreated)
	h.exec(`INSERT INTO rotation_bindings (organization_id, app_registration_id, vault_uri, key_vault_secret_name, extra_recipients, created_by,
			lifetime_days, heads_up_offset_days, rotation_threshold_days, deletion_warning_offset_days, grace_period_days)
		SELECT organization_id, app_registration_id, 'https://kv-' || n || '.vault.azure.net/', 's', '{}', created_by, 180, 40, 30, 15, 0
		FROM rotation_bindings, generate_series(1, 3) n WHERE app_registration_id = $1`, o.hr.Id)
	path := "/api/v1/orgs/contoso/unregistered-vaults"
	page := decode[api.UnregisteredVaultList](t, h.get(o.avery.Client, path+"?limit=1"))
	if page.NextCursor == nil || page.Total != 4 {
		t.Fatalf("listed %+v", page)
	}
	for _, query := range []string{"", "limit=1&cursor=" + *page.NextCursor, "cursor=nope"} {
		wantError(t, h.get(o.blake.Client, path+"?"+query), http.StatusForbidden, "organization_admin_required")
	}
	crafter := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	b := crafter.browserFor(o.avery.accountID)
	get := func(query string) *response { return crafter.get(b.Client, path+"?"+query) }
	for _, q := range []string{"limit=0", "limit=101", "limit=ten"} {
		wantError(t, get(q), http.StatusBadRequest, "bad_request")
	}
	wantStatus(t, get("limit=1&cursor="+*page.NextCursor), http.StatusOK)
	for what, c := range map[string]string{
		"of characters none has":  url.QueryEscape("a b!"),
		"with no bindings":        withCursorField(t, *page.NextCursor, "b", 0, true),
		"with a URI with a NUL":   withCursorField(t, *page.NextCursor, "u", "a\u0000b", true),
		"with a URI of 5,000":     withCursorField(t, *page.NextCursor, "u", strings.Repeat("a", 5000), true),
		"with another field":      withCursorField(t, *page.NextCursor, "x", 1, false),
		"of another Organization": withCursorField(t, *page.NextCursor, "l", 1, true),
	} {
		res := get("limit=1&cursor=" + c)
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("a cursor %s: status %d, want 400", what, res.StatusCode)
			continue
		}
		wantError(t, res, http.StatusBadRequest, "invalid_cursor")
	}
}
