package httpapi_test

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
)

// The lists that page take the same limit (lists-at-scale.md §4.2, §9): 25
// when it's left out, and 1 to 100.
const (
	wantDefaultLimit = 25
	wantMaxLimit     = 100
)

// TestPagedListsTakeOneLimit checks that the master list, the audit log,
// the platform audit log and both Activities refuse a limit outside 1 to
// 100, or one that isn't a number, and take 100.
func TestPagedListsTakeOneLimit(t *testing.T) {
	parallel(t)
	// The spec's defaults, which a harness writes into a request that has
	// no limit, and the handlers' own, which production applies, agree.
	if entra.DefaultPageSize != wantDefaultLimit || entra.MaxPageSize != wantMaxLimit ||
		audit.DefaultPageSize != wantDefaultLimit || audit.MaxPageSize != wantMaxLimit {
		t.Fatalf("page sizes: master list %d to %d, audit log %d to %d; want %d to %d for both",
			entra.DefaultPageSize, entra.MaxPageSize, audit.DefaultPageSize, audit.MaxPageSize, wantDefaultLimit, wantMaxLimit)
	}
	o := newMasterListOrg(t)
	payments := o.h.createTeam(o.avery, "contoso", "Payments").Id
	// The spec forbids these limits, so only a harness that allows invalid
	// requests sends them.
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	avery := h.signedIn("operator")
	for _, path := range []string{
		"/api/v1/orgs/contoso/app-registrations",
		"/api/v1/orgs/contoso/audit",
		"/api/v1/orgs/contoso/teams/" + payments.String() + "/activity",
		"/api/v1/orgs/contoso/app-registrations/" + o.apps[0].Id.String() + "/activity",
		"/api/v1/platform/audit",
	} {
		for _, limit := range []string{"0", "101", "x", "-1", "25.5"} {
			res := h.get(avery.Client, path+"?limit="+limit)
			if res.StatusCode != http.StatusBadRequest {
				t.Errorf("%s?limit=%s: status %d, want 400\n%s", path, limit, res.StatusCode, res.Body)
			}
		}
		for _, limit := range []string{"1", "100"} {
			wantStatus(t, h.get(avery.Client, path+"?limit="+limit), http.StatusOK)
		}
	}
	// With no limit, each handler gives 25 of its own accord, so each list
	// gets more than 25: app registrations, and audit entries for the
	// Organization, the Team, the app registration and the platform. The
	// Team claims the app registration, whose Note is edited 30 times, and
	// 30 more Organizations are created.
	if _, err := o.h.pool.Exec(t.Context(),
		`INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name, owner_object_ids)
		SELECT t.organization_id, t.tenant_id, gen_random_uuid(), gen_random_uuid(), 'Bulk ' || lpad(i::text, 3, '0'), '{}'
		FROM entra_tenants t, generate_series(1, 30) AS i WHERE t.tenant_id = $1`, o.contoso); err != nil {
		t.Fatal(err)
	}
	app := o.apps[0].Id
	wantStatus(t, o.h.call(o.avery, http.MethodPost, appPath(app)+"/claim", api.ClaimAppRegistrationRequest{TeamId: payments}), http.StatusOK)
	for version := range 30 {
		wantStatus(t, o.h.setNote(o.avery, "contoso", app, nil, fmt.Sprintf("Edit %d.", version+1), version), http.StatusOK)
	}
	for i := range 30 {
		o.h.createOrg(o.avery, fmt.Sprintf("Fabrikam %02d", i), fmt.Sprintf("fabrikam-%02d", i))
	}
	own := newHarness(t, harnessOptions{handlerDefaults: true, pool: o.h.pool})
	ownAvery := own.signedIn("operator")
	for path, count := range map[string]func(*response) int{
		"/api/v1/orgs/contoso/app-registrations": func(r *response) int {
			return len(decode[api.AppRegistrationPage](t, r).AppRegistrations)
		},
		"/api/v1/orgs/contoso/audit":                auditCount(t),
		"/api/v1/platform/audit":                    auditCount(t),
		teamPath("contoso", payments) + "/activity": auditCount(t),
		appPath(app) + "/activity":                  auditCount(t),
	} {
		res := own.get(ownAvery.Client, path)
		wantStatus(t, res, http.StatusOK)
		if n := count(res); n != wantDefaultLimit {
			t.Errorf("%s with no limit: %d, want %d", path, n, wantDefaultLimit)
		}
	}

	// The message says what's allowed.
	res := h.get(avery.Client, "/api/v1/orgs/contoso/app-registrations?limit=101")
	if !strings.Contains(string(res.Body), "between 1 and 100") {
		t.Errorf("limit=101: %s, want it to say a limit is between 1 and 100", res.Body)
	}
}

// TestMasterListPagesOf25 checks that the master list gives 25 app
// registrations when no limit is asked for, and that walking every page
// that way returns each once, in order.
func TestMasterListPagesOf25(t *testing.T) {
	parallel(t)
	o := newMasterListOrg(t)
	const extra = 60
	if _, err := o.h.pool.Exec(t.Context(),
		`INSERT INTO app_registrations (organization_id, entra_tenant_id, object_id, app_id, display_name, owner_object_ids)
		SELECT t.organization_id, t.tenant_id, gen_random_uuid(), gen_random_uuid(), 'Bulk ' || lpad(i::text, 3, '0'), '{}'
		FROM entra_tenants t, generate_series(1, $2::integer) AS i WHERE t.tenant_id = $1`, o.contoso, extra); err != nil {
		t.Fatal(err)
	}
	want := len(o.apps) + extra

	first := decode[api.AppRegistrationPage](t, o.h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registrations"))
	if len(first.AppRegistrations) != wantDefaultLimit || first.Total != want || first.NextCursor == nil {
		t.Fatalf("with no limit: %d app registrations of %d, next %v; want %d of %d with more",
			len(first.AppRegistrations), first.Total, first.NextCursor, wantDefaultLimit, want)
	}

	var walked []string
	seen := map[uuid.UUID]bool{}
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > want {
			t.Fatal("pagination doesn't end")
		}
		path := "/api/v1/orgs/contoso/app-registrations"
		if cursor != "" {
			path += "?cursor=" + url.QueryEscape(cursor)
		}
		page := decode[api.AppRegistrationPage](t, o.h.get(o.blake.Client, path))
		if page.NextCursor != nil && len(page.AppRegistrations) != wantDefaultLimit {
			t.Errorf("page %d: %d app registrations, want %d", pages, len(page.AppRegistrations), wantDefaultLimit)
		}
		for _, a := range page.AppRegistrations {
			if seen[a.Id] {
				t.Errorf("page %d repeats %s", pages, o.label(a))
			}
			seen[a.Id] = true
			walked = append(walked, o.label(a))
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if len(walked) != want {
		t.Errorf("walked %d app registrations, want %d", len(walked), want)
	}
	// In order: by name, as pages of the most, 100, give them.
	if whole := o.names(t, fmt.Sprintf("limit=%d", wantMaxLimit)); !slices.Equal(walked, whole) {
		t.Errorf("pages of 25 = %v\npages of 100 = %v", walked, whole)
	}
	if !slices.IsSortedFunc(walked, func(a, b string) int {
		return strings.Compare(strings.ToLower(a[strings.Index(a, "/")+1:]), strings.ToLower(b[strings.Index(b, "/")+1:]))
	}) {
		t.Errorf("not by name: %v", walked)
	}
}

// TestAuditLogPagesOf25 checks that the audit log gives 25 entries when
// no limit is asked for, and that walking every page that way returns
// each once, newest first.
func TestAuditLogPagesOf25(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	for i := range 40 {
		h.createTeam(avery, "contoso", fmt.Sprintf("Team %02d", i))
	}

	first := decode[api.AuditPage](t, h.get(avery.Client, "/api/v1/orgs/contoso/audit"))
	if len(first.Entries) != wantDefaultLimit || first.NextCursor == nil {
		t.Fatalf("with no limit: %d entries, next %v; want %d with more", len(first.Entries), first.NextCursor, wantDefaultLimit)
	}

	var walked []int64
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("pagination doesn't end")
		}
		path := "/api/v1/orgs/contoso/audit"
		if cursor != "" {
			path += "?cursor=" + url.QueryEscape(cursor)
		}
		page := decode[api.AuditPage](t, h.get(avery.Client, path))
		if page.NextCursor != nil && len(page.Entries) != wantDefaultLimit {
			t.Errorf("page %d: %d entries, want %d", pages, len(page.Entries), wantDefaultLimit)
		}
		for _, e := range page.Entries {
			walked = append(walked, entryID(t, e))
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	// Each once, newest first: their IDs fall.
	for i := 1; i < len(walked); i++ {
		if walked[i] >= walked[i-1] {
			t.Errorf("entry %d (%d) after %d: not newest first, or repeated", i, walked[i], walked[i-1])
		}
	}
	var whole []int64
	for _, e := range decode[api.AuditPage](t, h.get(avery.Client, "/api/v1/orgs/contoso/audit?limit=100")).Entries {
		whole = append(whole, entryID(t, e))
	}
	if len(walked) < 41 || !slices.Equal(walked, whole) {
		t.Errorf("pages of 25 = %v\none page of 100 = %v", walked, whole)
	}
}

// entryID is an audit entry's ID, a number the API sends as a string.
func entryID(t *testing.T, e api.AuditEntry) int64 {
	t.Helper()
	id, err := strconv.ParseInt(e.Id, 10, 64)
	if err != nil {
		t.Fatalf("audit entry ID %q: %v", e.Id, err)
	}
	return id
}

// auditCount reads how many entries a page of an audit log or Activity has.
func auditCount(t *testing.T) func(*response) int {
	return func(r *response) int {
		t.Helper()
		return len(decode[api.AuditPage](t, r).Entries)
	}
}
