package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// Exemptions (#339). TestRoleMatrix covers who may set and remove them,
// TestOrganizationIsolation that nobody reaches another Organization's,
// and TestEveryChangeIsAudited that each change writes its entry.

func exemptionPath(appID uuid.UUID) string { return appPath(appID) + "/exemption" }

func clientSecretExemptionPath(appID, secretID uuid.UUID) string {
	return appPath(appID) + "/client-secrets/" + secretID.String() + "/exemption"
}

func (o *bindingsOrg) exempt(b *browser, appID uuid.UUID, secret *uuid.UUID, reason string) *response {
	o.h.t.Helper()
	path := exemptionPath(appID)
	if secret != nil {
		path = clientSecretExemptionPath(appID, *secret)
	}
	return o.h.call(b, http.MethodPut, path, api.SetExemptionRequest{Reason: reason, ExpiryWarnings: true})
}

func (o *bindingsOrg) unexempt(b *browser, appID uuid.UUID, secret *uuid.UUID) *response {
	o.h.t.Helper()
	path := exemptionPath(appID)
	if secret != nil {
		path = clientSecretExemptionPath(appID, *secret)
	}
	return o.h.call(b, http.MethodDelete, path, nil)
}

// clientSecretNamed is the app registration's client secret called name.
func clientSecretNamed(t *testing.T, app api.AppRegistration, name string) api.ClientSecret {
	t.Helper()
	for _, s := range app.ClientSecrets {
		if s.DisplayName != nil && *s.DisplayName == name {
			return s
		}
	}
	t.Fatalf("%s has no client secret %q", app.DisplayName, name)
	return api.ClientSecret{}
}

// auditDetails decodes an entry's details.
func auditDetails(t *testing.T, e auditEntry) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(e.details, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// TestExemptions covers a Team owner exempting client secrets, and a whole
// app registration, with a reason: what the app registration then reads
// (D2), how a whole-app exemption covers client secrets added later, editing
// and removing them, and what the audit log records.
func TestExemptions(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	ci, next := secretID(t, o.build, "ci"), secretID(t, o.build, "ci-next")

	if d := h.appRegistration(o.blake, "contoso", o.build.Id); !d.CanExempt || d.AppRegistration.Management != api.ManagementPartiallyManaged {
		t.Fatalf("before: canExempt %t, %s", d.CanExempt, d.AppRegistration.Management)
	}
	// D4: a Team member of the claiming Team can't, nor see that they may.
	if d := h.appRegistration(o.dana, "contoso", o.build.Id); d.CanExempt {
		t.Error("a Team member may exempt")
	}
	wantError(t, o.exempt(o.dana, o.build.Id, &ci, "Rotated by hand"), http.StatusForbidden, "forbidden")

	// One client secret: the other is still unmanaged.
	last := h.lastAuditID()
	res := o.exempt(o.blake, o.build.Id, &ci, "  Pasted into the vendor's portal  ")
	wantStatus(t, res, http.StatusOK)
	x := decode[api.Exemption](t, res)
	if x.Reason != "Pasted into the vendor's portal" || !x.ExpiryWarnings || x.SetBy == nil || x.SetBy.Id != o.blake.accountID ||
		time.Since(x.SetAt) > time.Minute {
		t.Errorf("saved %+v", x)
	}
	d := o.detail(o.build.Id)
	a := d.AppRegistration
	if a.Management != api.ManagementPartiallyManaged || a.UnmanagedClientSecrets != 1 || a.ExemptClientSecrets != 1 || a.Exemption != nil {
		t.Errorf("with one exempt: %s, %d unmanaged, %d exempt, own exemption %+v", a.Management, a.UnmanagedClientSecrets, a.ExemptClientSecrets, a.Exemption)
	}
	if e := clientSecretNamed(t, a, "ci").Exemption; e == nil || e.Inherited || e.Reason != "Pasted into the vendor's portal" || e.SetBy == nil {
		t.Errorf("ci's exemption: %+v", e)
	}
	if e := clientSecretNamed(t, a, "ci-next").Exemption; e != nil {
		t.Errorf("ci-next is exempt: %+v", e)
	}
	entries := h.auditEntriesAfter(last)
	if len(entries) != 1 || entries[0].action != string(audit.ExemptionSet) || entries[0].targetType != audit.TargetClientSecret ||
		entries[0].targetID != ci.String() || entries[0].role != string(audit.RoleTeamOwner) ||
		entries[0].app == nil || *entries[0].app != o.build.Id || entries[0].team == nil || *entries[0].team != o.payments.Id ||
		entries[0].tenant == nil || *entries[0].tenant != o.contoso {
		t.Fatalf("audit: %v", entries)
	}
	if got := auditDetails(t, entries[0]); got["scope"] != "client_secret" || got["clientSecret"] != "ci" ||
		got["clientSecretKeyId"] != keyOf(t, o.build, "ci").String() || got["reason"] != "Pasted into the vendor's portal" ||
		got["expiryWarnings"] != true || got["team"] != "Payments" {
		t.Errorf("details: %v", got)
	}

	// D2: every client secret exempt, and nothing bound, is Exempt.
	wantStatus(t, o.exempt(o.avery, o.build.Id, &next, "Retiring it"), http.StatusOK)
	if a := o.detail(o.build.Id).AppRegistration; a.Management != api.ManagementExempt || a.UnmanagedClientSecrets != 0 || a.ExemptClientSecrets != 2 {
		t.Errorf("with both exempt: %s, %d unmanaged, %d exempt", a.Management, a.UnmanagedClientSecrets, a.ExemptClientSecrets)
	}
	listed := findApp(h.appRegistrations(o.blake, "contoso", "management=exempt"), "Contoso Build Pipeline")
	if listed == nil || listed.ExemptClientSecrets != 2 || clientSecretNamed(t, *listed, "ci").Exemption == nil {
		t.Errorf("management=exempt lists %+v", listed)
	}
	if findApp(h.appRegistrations(o.blake, "contoso", "hasUnmanagedClientSecrets=true"), "Contoso Build Pipeline") != nil {
		t.Error("hasUnmanagedClientSecrets keeps an app registration whose client secrets are all exempt")
	}
	if findApp(h.appRegistrations(o.blake, "contoso", "hasExemptClientSecrets=true"), "Contoso Build Pipeline") == nil {
		t.Error("hasExemptClientSecrets leaves it out")
	}
	sum := decode[api.AppRegistrationSummary](t, h.call(o.blake, http.MethodGet, "/api/v1/orgs/contoso/app-registration-summary?teamId="+o.payments.Id.String(), nil))
	if sum.AppRegistrations.Exempt != 1 || sum.ClientSecrets.ExemptActive != 2 {
		t.Errorf("the Team's summary: %d Exempt, %d exempt client secrets", sum.AppRegistrations.Exempt, sum.ClientSecrets.ExemptActive)
	}

	// Editing the reason is a change, audited with what it was; saving the
	// same again is none.
	last = h.lastAuditID()
	res = o.exempt(o.blake, o.build.Id, &ci, "Rotated by the vendor")
	wantStatus(t, res, http.StatusOK)
	// It was set when it was first set: editing it doesn't move that.
	if edited := decode[api.Exemption](t, res); !edited.SetAt.Equal(x.SetAt) || edited.Reason != "Rotated by the vendor" {
		t.Errorf("edited: %+v, first set at %s", edited, x.SetAt)
	}
	wantStatus(t, o.exempt(o.blake, o.build.Id, &ci, "Rotated by the vendor"), http.StatusOK)
	entries = h.auditEntriesAfter(last)
	if len(entries) != 1 || entries[0].action != string(audit.ExemptionChanged) {
		t.Fatalf("audit: %v", entries)
	}
	got := auditDetails(t, entries[0])
	from, _ := got["from"].(map[string]any)
	to, _ := got["to"].(map[string]any)
	if from["reason"] != "Pasted into the vendor's portal" || to["reason"] != "Rotated by the vendor" {
		t.Errorf("details: %v", got)
	}

	// Removing one: Partially managed again.
	last = h.lastAuditID()
	wantStatus(t, o.unexempt(o.blake, o.build.Id, &next), http.StatusNoContent)
	if a := o.detail(o.build.Id).AppRegistration; a.Management != api.ManagementPartiallyManaged || a.UnmanagedClientSecrets != 1 {
		t.Errorf("after removing one: %s, %d unmanaged", a.Management, a.UnmanagedClientSecrets)
	}
	if entries := h.auditEntriesAfter(last); len(entries) != 1 || entries[0].action != string(audit.ExemptionRemoved) ||
		auditDetails(t, entries[0])["reason"] != "Retiring it" {
		t.Errorf("audit: %v", entries)
	}
	wantError(t, o.unexempt(o.blake, o.build.Id, &next), http.StatusNotFound, "not_exempt")

	// The whole app registration: it covers ci-next, and one added later.
	// ci keeps its own, which is the one in force on it.
	res = o.exempt(o.blake, o.build.Id, nil, "A pipeline outside Lookout rotates these")
	wantStatus(t, res, http.StatusOK)
	h.graph.AddClientSecret(o.contoso, o.build.ObjectId, azure.FakeCredential{DisplayName: "ci-later", Lifetime: 30 * 24 * time.Hour})
	h.sync(o.contoso)
	a = o.detail(o.build.Id).AppRegistration
	if a.Management != api.ManagementExempt || a.ExemptClientSecrets != 3 || a.Exemption == nil ||
		a.Exemption.Reason != "A pipeline outside Lookout rotates these" {
		t.Errorf("exempt as a whole: %s, %d exempt, %+v", a.Management, a.ExemptClientSecrets, a.Exemption)
	}
	for name, want := range map[string]struct {
		inherited bool
		reason    string
	}{
		"ci":       {false, "Rotated by the vendor"},
		"ci-next":  {true, "A pipeline outside Lookout rotates these"},
		"ci-later": {true, "A pipeline outside Lookout rotates these"},
	} {
		if e := clientSecretNamed(t, a, name).Exemption; e == nil || e.Inherited != want.inherited || e.Reason != want.reason {
			t.Errorf("%s's exemption: %+v, want inherited %t, %q", name, e, want.inherited, want.reason)
		}
	}
	// A client secret covered by the app registration's has none of its
	// own to remove.
	wantError(t, o.unexempt(o.blake, o.build.Id, &next), http.StatusNotFound, "not_exempt")

	// Removing the app registration's leaves ci's own.
	wantStatus(t, o.unexempt(o.avery, o.build.Id, nil), http.StatusNoContent)
	a = o.detail(o.build.Id).AppRegistration
	if a.Management != api.ManagementPartiallyManaged || a.UnmanagedClientSecrets != 2 || a.ExemptClientSecrets != 1 || a.Exemption != nil {
		t.Errorf("after removing the whole: %s, %d unmanaged, %d exempt, %+v", a.Management, a.UnmanagedClientSecrets, a.ExemptClientSecrets, a.Exemption)
	}
	wantError(t, o.unexempt(o.blake, o.build.Id, nil), http.StatusNotFound, "not_exempt")
}

// TestExemptionRefusals covers what can't be exempt: an unclaimed app
// registration (D8), a connection's, a managed or orphaned client secret,
// another app registration's client secret, and a reason that's empty or
// too long.
func TestExemptionRefusals(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h

	// D8: no Team claims Data Export, so nobody may exempt it.
	export := secretID(t, o.export, "export")
	wantError(t, o.exempt(o.avery, o.export.Id, nil, "Unused"), http.StatusConflict, "not_claimed")
	wantError(t, o.exempt(o.avery, o.export.Id, &export, "Unused"), http.StatusConflict, "not_claimed")
	if d := h.appRegistration(o.avery, "contoso", o.export.Id); d.CanExempt {
		t.Error("an unclaimed app registration may be exempt")
	}
	// A connection's is Lookout's own.
	wantError(t, o.exempt(o.avery, o.conn.Id, nil, "Unused"), http.StatusConflict, "connection_app_registration")
	if d := h.appRegistration(o.avery, "contoso", o.conn.Id); d.CanExempt {
		t.Error("a connection's app registration may be exempt")
	}

	// A bound client secret is managed.
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	hr := secretID(t, o.hr, "hr-portal")
	wantError(t, o.exempt(o.blake, o.hr.Id, &hr, "Rotated by hand"), http.StatusConflict, "client_secret_managed")

	// An orphaned one isn't exempt even under the app registration's
	// exemption: it stays unmanaged.
	ci := secretID(t, o.build, "ci")
	h.exec(`INSERT INTO orphaned_client_secrets (app_registration_id, organization_id, key_id) VALUES ($1, $2, $3)`,
		o.build.Id, o.orgID, keyOf(t, o.build, "ci"))
	wantError(t, o.exempt(o.blake, o.build.Id, &ci, "Rotated by hand"), http.StatusConflict, "client_secret_orphaned")
	wantStatus(t, o.exempt(o.blake, o.build.Id, nil, "Rotated by hand"), http.StatusOK)
	a := o.detail(o.build.Id).AppRegistration
	if a.Management != api.ManagementPartiallyManaged || a.UnmanagedClientSecrets != 1 || clientSecretNamed(t, a, "ci").Exemption != nil {
		t.Errorf("with an orphan, exempt as a whole: %s, %d unmanaged, ci %+v", a.Management, a.UnmanagedClientSecrets, clientSecretNamed(t, a, "ci").Exemption)
	}

	// Another app registration's client secret isn't this one's.
	wantError(t, o.exempt(o.blake, o.build.Id, &hr, "Rotated by hand"), http.StatusNotFound, "not_found")

	// A reason is required, and short: sent as openapi.yaml forbids, to
	// see the server refuse it too.
	next := secretID(t, o.build, "ci-next")
	loose := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	blake := loose.signedIn("member")
	for _, reason := range []string{"", " \t ", strings.Repeat("é", 501)} {
		wantError(t, loose.call(blake, http.MethodPut, clientSecretExemptionPath(o.build.Id, next), api.SetExemptionRequest{Reason: reason, ExpiryWarnings: true}),
			http.StatusBadRequest, "bad_request")
	}
	wantStatus(t, o.exempt(o.blake, o.build.Id, &next, strings.Repeat("é", 500)), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action LIKE 'exemption.%'`); n != 2 {
		t.Errorf("%d exemption entries, want the two that saved", n)
	}
}

// TestReleaseEndsExemptions covers D9: releasing an app registration, or
// deleting the Team that claims it, ends its exemptions, and the release's
// audit entry lists them.
func TestReleaseEndsExemptions(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	ci := secretID(t, o.build, "ci")
	wantStatus(t, o.exempt(o.blake, o.build.Id, nil, "Retiring it"), http.StatusOK)
	wantStatus(t, o.exempt(o.blake, o.build.Id, &ci, "Rotated by hand"), http.StatusOK)

	last := h.lastAuditID()
	res := h.release(o.blake, o.build.Id)
	wantStatus(t, res, http.StatusOK)
	if r := decode[api.ReleaseResult](t, res); r.EndedExemptions != 2 || r.AppRegistration.AppRegistration.Exemption != nil ||
		r.AppRegistration.AppRegistration.Management != api.ManagementUnmanaged {
		t.Errorf("released: %d ended, %+v", r.EndedExemptions, r.AppRegistration.AppRegistration.Exemption)
	}
	entries := h.auditEntriesAfter(last)
	if len(entries) != 1 || entries[0].action != string(audit.AppRegistrationReleased) {
		t.Fatalf("audit: %v", entries)
	}
	ended, _ := auditDetails(t, entries[0])["exemptionsEnded"].([]any)
	var scopes []string
	for _, e := range ended {
		m, _ := e.(map[string]any)
		scopes = append(scopes, m["scope"].(string)+": "+m["reason"].(string))
	}
	slices.Sort(scopes)
	if !slices.Equal(scopes, []string{"app_registration: Retiring it", "client_secret: Rotated by hand"}) {
		t.Errorf("exemptionsEnded: %v", ended)
	}
	if n := h.count(`SELECT count(*) FROM exemptions`); n != 0 {
		t.Errorf("%d exemptions are left", n)
	}
	// Claimed again, it isn't exempt.
	wantStatus(t, h.claim(o.blake, o.build.Id, o.payments.Id), http.StatusOK)
	if a := o.detail(o.build.Id).AppRegistration; a.Management != api.ManagementPartiallyManaged || a.ExemptClientSecrets != 0 {
		t.Errorf("claimed again: %s, %d exempt", a.Management, a.ExemptClientSecrets)
	}

	// Deleting the Team releases what it claims, ending the exemptions.
	wantStatus(t, h.claim(o.avery, o.export.Id, o.ops.Id), http.StatusOK)
	wantStatus(t, o.exempt(o.dana, o.export.Id, nil, "Retiring it"), http.StatusOK)
	last = h.lastAuditID()
	wantStatus(t, h.call(o.dana, http.MethodPost, "/api/v1/orgs/contoso/teams/"+o.ops.Id.String()+"/delete",
		api.DeleteTeamRequest{ConfirmName: "Operations"}), http.StatusNoContent)
	found := false
	for _, e := range h.auditEntriesAfter(last) {
		if e.action == string(audit.AppRegistrationReleased) {
			ended, _ := auditDetails(t, e)["exemptionsEnded"].([]any)
			found = len(ended) == 1
		}
	}
	if !found {
		t.Error("deleting the Team didn't record the exemption it ended")
	}
	if n := h.count(`SELECT count(*) FROM exemptions`); n != 0 {
		t.Errorf("%d exemptions are left", n)
	}
}

// TestBindingEndsExemption covers a Rotation binding that starts from an
// exempt client secret, or is repaired with one: it ends that client
// secret's own exemption, and records it, and the app registration's
// stays for the rest.
func TestBindingEndsExemption(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	ci, next := secretID(t, o.build, "ci"), secretID(t, o.build, "ci-next")
	wantStatus(t, o.exempt(o.blake, o.build.Id, &ci, "Rotated by hand"), http.StatusOK)
	wantStatus(t, o.exempt(o.blake, o.build.Id, nil, "A pipeline rotates the rest"), http.StatusOK)

	last := h.lastAuditID()
	res := o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	var created auditEntry
	for _, e := range h.auditEntriesAfter(last) {
		if e.action == string(audit.BindingCreated) {
			created = e
		}
	}
	if ended, _ := auditDetails(t, created)["exemptionEnded"].(map[string]any); ended["reason"] != "Rotated by hand" {
		t.Errorf("binding.created: %s", created.details)
	}
	// Bindings and the app registration's exemption together: Managed.
	a := o.detail(o.build.Id).AppRegistration
	if a.Management != api.ManagementManaged || a.ExemptClientSecrets != 1 || a.Exemption == nil ||
		clientSecretNamed(t, a, "ci").Exemption != nil || clientSecretNamed(t, a, "ci-next").Exemption == nil {
		t.Errorf("with a binding: %s, %d exempt", a.Management, a.ExemptClientSecrets)
	}
	if n := h.count(`SELECT count(*) FROM exemptions WHERE key_id IS NOT NULL`); n != 0 {
		t.Errorf("%d client secrets' exemptions are left", n)
	}

	// Broken, then repaired with ci-next, which has its own exemption.
	wantStatus(t, o.unexempt(o.blake, o.build.Id, nil), http.StatusNoContent)
	wantStatus(t, o.exempt(o.blake, o.build.Id, &next, "Kept for the old pipeline"), http.StatusOK)
	o.breakBinding(o.build, o.binding(o.build.Id, b.Id))
	if got := o.binding(o.build.Id, b.Id); got.State != api.Broken {
		t.Fatalf("binding %s", got.State)
	}
	last = h.lastAuditID()
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.build.Id, b.Id)+"/repair", api.RepairRotationBindingRequest{ClientSecretId: next}), http.StatusOK)
	var repaired auditEntry
	for _, e := range h.auditEntriesAfter(last) {
		if e.action == string(audit.BindingRepaired) {
			repaired = e
		}
	}
	if ended, _ := auditDetails(t, repaired)["exemptionEnded"].(map[string]any); ended["reason"] != "Kept for the old pipeline" {
		t.Errorf("binding.repaired: %s", repaired.details)
	}
	if n := h.count(`SELECT count(*) FROM exemptions`); n != 0 {
		t.Errorf("%d exemptions are left", n)
	}
}

// TestLifecycleRespectsExemptions covers slice 5: an exemption with expiry
// warnings off sends no Expiry warning or Expired, but records each offset
// as it passes, so turning them on again sends only what comes next; one
// that keeps them sends them, saying it's exempt and why. Both for one
// client secret's own exemption and for a whole app registration's.
func TestLifecycleRespectsExemptions(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	clock := h.useClock()
	endOf := func(app api.AppRegistration, name string) time.Time {
		t.Helper()
		end := clientSecretNamed(t, app, name).EndAt
		if end == nil {
			t.Fatalf("%s never expires", name)
		}
		return *end
	}
	set := func(app uuid.UUID, secret *uuid.UUID, reason string, warnings bool) {
		t.Helper()
		path := exemptionPath(app)
		if secret != nil {
			path = clientSecretExemptionPath(app, *secret)
		}
		wantStatus(t, h.call(o.blake, http.MethodPut, path, api.SetExemptionRequest{Reason: reason, ExpiryWarnings: warnings}), http.StatusOK)
	}
	ci, ciNext := secretID(t, o.build, "ci"), secretID(t, o.build, "ci-next")
	ciKey, ciNextKey, hrKey := keyOf(t, o.build, "ci"), keyOf(t, o.build, "ci-next"), keyOf(t, o.hr, "hr-portal")
	ciNextEnd, hrEnd := endOf(o.build, "ci-next"), endOf(o.hr, "hr-portal")

	// One client secret's own exemption, warnings off: ci-next's 30-day
	// offset passes in silence, recorded, and so does ci's Expired, as it
	// expired since.
	set(o.build.Id, &ciNext, "Retiring it", false)
	set(o.build.Id, &ci, "Retiring it", false)
	clock.Set(ciNextEnd.Add(-30*day + time.Hour))
	sent := len(h.mail.Sent())
	h.fire(h.lifecycle)
	if got := h.occurrences(ciNextKey); !slices.Equal(got, []string{"expiry_warning:30"}) {
		t.Errorf("ci-next's occurrences with warnings off: %v", got)
	}
	if n := h.eventsAbout(notify.KindExpiryWarning, ciNextKey); n != 0 {
		t.Errorf("%d Expiry warning events about ci-next, with its warnings off", n)
	}
	// Turned on again within the same window: no burst.
	set(o.build.Id, &ciNext, "Rotated by hand", true)
	h.fire(h.lifecycle)
	if n := h.eventsAbout(notify.KindExpiryWarning, ciNextKey); n != 0 {
		t.Errorf("turning warnings on sent %d for an offset that passed while they were off", n)
	}
	if got := h.mailSince(sent, "Expiry warning"); len(got) != 0 {
		t.Errorf("emails while warnings were off: %v", recipients(got))
	}
	if got := h.occurrences(ciKey); !slices.Equal(got, []string{"expired:0"}) {
		t.Errorf("ci's occurrences with warnings off: %v", got)
	}
	if n := h.eventsAbout(notify.KindExpired, ciKey); n != 0 {
		t.Errorf("%d Expired events about ci, with its warnings off", n)
	}
	if got := h.mailSince(sent, "Expired"); len(got) != 0 {
		t.Errorf("Expired went to %v with warnings off", recipients(got))
	}
	// The next offset goes out, saying it's exempt and why, and naming
	// nobody, as it may reach a Team's extra addresses.
	clock.Set(ciNextEnd.Add(-14*day + time.Hour))
	sent = len(h.mail.Sent())
	h.fire(h.lifecycle)
	warnings := h.mailSince(sent, "Expiry warning: a client secret of Contoso Build Pipeline")
	if got := recipients(warnings); !slices.Equal(got, []string{"blake@contoso.example", "dana@fabrikam.example"}) {
		t.Fatalf("the 14-day Expiry warning went to %v", got)
	}
	wantMentions(t, warnings[0], "ci-next", "Exempt", "“Rotated by hand”")
	if strings.Contains(warnings[0].Text, "Blake") {
		t.Error("the Expiry warning names who exempted it")
	}

	// A whole app registration's exemption, warnings off: HR Portal's
	// client secret's offsets pass in silence too.
	set(o.hr.Id, nil, "The vendor rotates these", false)
	clock.Set(hrEnd.Add(-30*day + time.Hour))
	h.fire(h.lifecycle)
	if got := h.occurrences(hrKey); !slices.Equal(got, []string{"expiry_warning:30"}) {
		t.Errorf("hr-portal's occurrences under its app registration's exemption: %v", got)
	}
	if n := h.eventsAbout(notify.KindExpiryWarning, hrKey); n != 0 {
		t.Errorf("%d Expiry warning events about hr-portal, with its app registration's warnings off", n)
	}
	// Its own exemption, keeping them, holds over its app registration's.
	hr := secretID(t, o.hr, "hr-portal")
	set(o.hr.Id, &hr, "Kept in a spreadsheet", true)
	clock.Set(hrEnd.Add(-14*day + time.Hour))
	h.fire(h.lifecycle)
	if n := h.eventsAbout(notify.KindExpiryWarning, hrKey); n != 1 {
		t.Errorf("%d Expiry warning events about hr-portal, with its own exemption keeping them", n)
	}
	// Removing both: an unmanaged client secret, warned about as ever.
	wantStatus(t, o.unexempt(o.blake, o.hr.Id, &hr), http.StatusNoContent)
	wantStatus(t, o.unexempt(o.blake, o.hr.Id, nil), http.StatusNoContent)
	clock.Set(hrEnd.Add(-7*day + time.Hour))
	h.fire(h.lifecycle)
	if n := h.eventsAbout(notify.KindExpiryWarning, hrKey); n != 2 {
		t.Errorf("%d Expiry warning events about hr-portal once it isn't exempt, want 2", n)
	}

	// A whole app registration's exemption never silences a client secret
	// a Rotation binding has, whose Heads-up is its own.
	set(o.build.Id, nil, "A pipeline rotates the rest", false)
	wantStatus(t, o.createBinding(o.blake, o.detail(o.build.Id).AppRegistration, "ci-next", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)}),
		http.StatusCreated)
	if n := h.count(`SELECT count(*) FROM client_secret_view WHERE app_registration_id = $1 AND key_id = $2 AND expiry_warnings AND NOT exempt`,
		o.build.Id, ciNextKey); n != 1 {
		t.Error("a bound client secret is silenced by its app registration's exemption")
	}
}

// TestDigestAndSummaryRespectExpiryWarnings: an exempt client secret that
// keeps its expiry warnings is listed in a digest's Needs attention, as
// exempt rather than unmanaged, and counted as expiring; one whose
// warnings are off isn't, and the digest says it left it out (D10).
func TestDigestAndSummaryRespectExpiryWarnings(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	ci, next := secretID(t, o.build, "ci"), secretID(t, o.build, "ci-next")
	h.exec(`UPDATE client_secrets SET end_at = now() + interval '1 hour' WHERE id = $1`, ci)
	h.exec(`UPDATE client_secrets SET end_at = now() - interval '1 hour' WHERE id = $1`, next)
	wantStatus(t, h.call(o.blake, http.MethodPut, clientSecretExemptionPath(o.build.Id, ci),
		api.SetExemptionRequest{Reason: "Rotated by hand", ExpiryWarnings: true}), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodPut, clientSecretExemptionPath(o.build.Id, next),
		api.SetExemptionRequest{Reason: "Retiring it", ExpiryWarnings: false}), http.StatusOK)
	// Payments' next digest is hours away, so ci expires before it,
	// whatever the day and time.
	wantStatus(t, h.call(o.blake, http.MethodPut, teamDigestPath(o.payments.Id), api.SetTeamDigestRequest{
		Cadence: api.Daily, Time: inThreeHours(), Weekday: api.Monday, MonthDay: 1,
	}), http.StatusOK)

	wantStatus(t, h.sendTeamDigest(o.blake, o.payments.Id, api.Self), http.StatusOK)
	d := h.lastDigest(notify.KindTeamDigest)
	got := attentionOf(d)
	if !slices.Contains(got, "Client secret expiring: Contoso Build Pipeline (ci, exempt)") ||
		slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "ci-next") }) {
		t.Errorf("Needs attention: %v", got)
	}
	if d.Attention.Silenced != 1 || !strings.Contains(d.Attention.SilencedURL, "hasClientSecretsWithoutExpiryWarnings=true") ||
		!strings.Contains(d.Attention.SilencedURL, "teamId="+o.payments.Id.String()) {
		t.Errorf("left out %d, linking to %q", d.Attention.Silenced, d.Attention.SilencedURL)
	}
	// The link's list shows the app registration of the one it left out,
	// which has expired, even once nothing else on it is exempt and works;
	// and not HR Portal, whose one client secret keeps its warnings by its
	// own exemption, though its app registration's turns them off.
	wantStatus(t, h.call(o.blake, http.MethodDelete, clientSecretExemptionPath(o.build.Id, ci), nil), http.StatusNoContent)
	hr := secretID(t, o.hr, "hr-portal")
	wantStatus(t, h.call(o.blake, http.MethodPut, exemptionPath(o.hr.Id),
		api.SetExemptionRequest{Reason: "Retiring it", ExpiryWarnings: false}), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodPut, clientSecretExemptionPath(o.hr.Id, hr),
		api.SetExemptionRequest{Reason: "Kept in a spreadsheet", ExpiryWarnings: true}), http.StatusOK)
	link, err := url.Parse(d.Attention.SilencedURL)
	if err != nil {
		t.Fatal(err)
	}
	linked := h.appRegistrations(o.blake, "contoso", link.RawQuery)
	if len(linked) != 1 || linked[0].Id != o.build.Id {
		names := make([]string, len(linked))
		for i, a := range linked {
			names[i] = a.DisplayName
		}
		t.Errorf("the digest's link lists %v, want Contoso Build Pipeline alone", names)
	}
	without := h.appRegistrations(o.blake, "contoso", "hasClientSecretsWithoutExpiryWarnings=false&teamId="+o.payments.Id.String())
	if len(without) != 1 || without[0].Id != o.hr.Id {
		t.Errorf("hasClientSecretsWithoutExpiryWarnings=false keeps %d of the Team's two, want HR Portal alone", len(without))
	}
	wantStatus(t, h.call(o.blake, http.MethodDelete, clientSecretExemptionPath(o.hr.Id, hr), nil), http.StatusNoContent)
	wantStatus(t, h.call(o.blake, http.MethodDelete, exemptionPath(o.hr.Id), nil), http.StatusNoContent)
	wantStatus(t, h.call(o.blake, http.MethodPut, clientSecretExemptionPath(o.build.Id, ci),
		api.SetExemptionRequest{Reason: "Rotated by hand", ExpiryWarnings: true}), http.StatusOK)

	sum := decode[api.AppRegistrationSummary](t, h.call(o.blake, http.MethodGet,
		"/api/v1/orgs/contoso/app-registration-summary?teamId="+o.payments.Id.String(), nil))
	c := sum.ClientSecrets
	if c.ExpiredUnmanaged != 0 || c.ExpiringUnmanaged != 1 || c.ExemptActive != 1 || c.ExemptWithoutWarnings != 0 {
		t.Errorf("the Team's summary: %+v", c)
	}
	// The master list's attention filters agree.
	if findApp(h.appRegistrations(o.blake, "contoso", "hasExpiredUnmanagedClientSecrets=true"), "Contoso Build Pipeline") != nil {
		t.Error("hasExpiredUnmanagedClientSecrets keeps one whose only expired client secret has its warnings off")
	}
	// Its next expiry is ci's, which keeps warnings; with ci's off too, it
	// has none.
	before := findApp(h.appRegistrations(o.blake, "contoso", "name=Build"), "Contoso Build Pipeline")
	wantStatus(t, h.call(o.blake, http.MethodPut, clientSecretExemptionPath(o.build.Id, ci),
		api.SetExemptionRequest{Reason: "Rotated by hand", ExpiryWarnings: false}), http.StatusOK)
	after := findApp(h.appRegistrations(o.blake, "contoso", "name=Build"), "Contoso Build Pipeline")
	if before == nil || before.NextExpiryAt == nil || after == nil || after.NextExpiryAt != nil {
		t.Errorf("next expiry with ci's warnings on: %v; off: %v", before.NextExpiryAt, after.NextExpiryAt)
	}
	if d := o.detail(o.build.Id).AppRegistration; d.NextExpiryAt != nil {
		t.Errorf("the detail's next expiry with every warning off: %v", d.NextExpiryAt)
	}
}

// TestExemptionMigrationsRoundTrip migrates down through 00064 and 00063,
// with exemptions in place, to 00062, and up again: down drops them, the
// views go back to what they were, and up brings back a working table.
func TestExemptionMigrationsRoundTrip(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	ci := secretID(t, o.build, "ci")
	wantStatus(t, o.exempt(o.blake, o.build.Id, nil, "A pipeline rotates these"), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodPut, clientSecretExemptionPath(o.build.Id, ci),
		api.SetExemptionRequest{Reason: "Retiring it", ExpiryWarnings: false}), http.StatusOK)

	h.migrateTo(63)
	if n := h.count(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'client_secret_view' AND column_name = 'expiry_warnings'`); n != 0 {
		t.Error("down to 00063, client_secret_view still has expiry_warnings")
	}
	if n := h.count(`SELECT count(*) FROM exemptions`); n != 2 {
		t.Errorf("down to 00063, %d exemptions are left, want both", n)
	}
	h.migrateTo(62)
	if n := h.count(`SELECT count(*) FROM information_schema.tables WHERE table_name = 'exemptions'`); n != 0 {
		t.Error("down to 00062, the exemptions table is still there")
	}
	if n := h.count(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'client_secret_view' AND column_name = 'exempt'`); n != 0 {
		t.Error("down to 00062, client_secret_view still has exempt")
	}

	h.migrateToLatest()
	if n := h.count(`SELECT count(*) FROM client_secret_view WHERE exempt OR NOT expiry_warnings`); n != 0 {
		t.Errorf("up again, %d client secrets are exempt, want none", n)
	}
	wantStatus(t, o.exempt(o.blake, o.build.Id, nil, "A pipeline rotates these"), http.StatusOK)
	if a := o.detail(o.build.Id).AppRegistration; a.Management != api.ManagementExempt {
		t.Errorf("exempt as a whole again: %s", a.Management)
	}
}
