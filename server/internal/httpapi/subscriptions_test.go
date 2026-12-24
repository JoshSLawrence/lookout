package httpapi_test

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

const mySubscriptions = "/api/v1/orgs/contoso/subscriptions"

func kinds(ks ...notify.Kind) []api.SubscriptionEventKind {
	out := make([]api.SubscriptionEventKind, len(ks))
	for i, k := range ks {
		out[i] = api.SubscriptionEventKind(k)
	}
	return out
}

func ids(in ...uuid.UUID) *[]uuid.UUID { return &in }

// subscribe saves a Subscription at path, which must succeed, and returns
// it.
func (h *harness) subscribe(b *browser, path string, req api.SubscriptionRequest) api.Subscription {
	h.t.Helper()
	res := h.call(b, http.MethodPost, path, req)
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.Subscription](h.t, res)
}

func (h *harness) preview(b *browser, rule api.SubscriptionRule) api.SubscriptionPreview {
	h.t.Helper()
	res := h.call(b, http.MethodPost, "/api/v1/orgs/contoso/subscription-preview", rule)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.SubscriptionPreview](h.t, res)
}

// subscriptionAudit lists the audit entries about a Subscription, as
// "action as role".
func (h *harness) subscriptionAudit(id uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT action || ' as ' || acting_role FROM audit_entries
		WHERE target_type = 'subscription' AND target_id = $1 ORDER BY id`, id.String())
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
	return out
}

// TestMySubscriptions covers an Account's own Subscriptions: each member,
// admin or not, sees and changes only their own, each rule shows what it
// matches now, and every change is audited.
func TestMySubscriptions(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)

	// Blake, a plain member, subscribes to Contoso's payroll app
	// registrations by pattern.
	mine := h.subscribe(o.blake, mySubscriptions, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindExpired, notify.KindExpiryWarning),
		Rule:       api.SubscriptionRule{EntraTenantIds: ids(o.contoso), AppRegistrationNamePattern: new("  *PAYROLL*  ")},
	})
	// Event kinds once each, in a stable order; the pattern trimmed.
	if !slices.Equal(mine.EventKinds, kinds(notify.KindExpiryWarning, notify.KindExpired)) {
		t.Errorf("event kinds %v", mine.EventKinds)
	}
	if got := *mine.Rule.AppRegistrationNamePattern; got != "*PAYROLL*" {
		t.Errorf("pattern %q", got)
	}
	if mine.MatchCount != 1 || mine.Matches != api.AppRegistrations {
		t.Errorf("matches %d %s, want 1 app registration (Contoso Payroll API)", mine.MatchCount, mine.Matches)
	}
	if mine.Names[o.contoso.String()] != "Contoso" {
		t.Errorf("names %v", mine.Names)
	}

	// Avery, an Organization admin, has the same page, and sees only her
	// own Subscriptions there.
	h.subscribe(o.avery, mySubscriptions, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindRotated), Rule: api.SubscriptionRule{Managed: new(true)},
	})
	for b, want := range map[*browser]int{o.blake: 1, o.avery: 1, o.dana: 0} {
		res := h.call(b, http.MethodGet, mySubscriptions, nil)
		wantStatus(t, res, http.StatusOK)
		list := decode[api.SubscriptionList](t, res).Subscriptions
		if len(list) != want {
			t.Errorf("%s lists %d Subscriptions, want %d", b.accountID, len(list), want)
		}
	}
	averys := decode[api.SubscriptionList](t, h.call(o.avery, http.MethodGet, mySubscriptions, nil)).Subscriptions[0]
	if averys.MatchCount != 1 {
		t.Errorf("managed matches %d, want 1 (HR Portal)", averys.MatchCount)
	}

	// Nobody else can change or delete Blake's, admins included.
	for _, b := range []*browser{o.avery, o.dana} {
		wantError(t, h.call(b, http.MethodPut, mySubscriptions+"/"+mine.Id.String(), api.SubscriptionRequest{
			EventKinds: kinds(notify.KindExpired), Rule: api.SubscriptionRule{},
		}), http.StatusNotFound, "subscription_not_found")
		wantError(t, h.call(b, http.MethodDelete, mySubscriptions+"/"+mine.Id.String(), nil), http.StatusNotFound, "subscription_not_found")
	}

	// Blake narrows it to one client secret.
	res := h.call(o.blake, http.MethodPut, mySubscriptions+"/"+mine.Id.String(), api.SubscriptionRequest{
		EventKinds: kinds(notify.KindExpired),
		Rule: api.SubscriptionRule{ClientSecret: &api.SubscriptionClientSecret{
			AppRegistrationId: o.payroll.Id, KeyId: keyOf(t, o.payroll, "payroll-prod"),
		}},
	})
	wantStatus(t, res, http.StatusOK)
	updated := decode[api.Subscription](t, res)
	if updated.MatchCount != 1 || updated.Matches != api.ClientSecrets {
		t.Errorf("one client secret matches %d %s", updated.MatchCount, updated.Matches)
	}
	if updated.Names[o.payroll.Id.String()] != "Contoso Payroll API" ||
		updated.Names[keyOf(t, o.payroll, "payroll-prod").String()] != "payroll-prod" {
		t.Errorf("names %v", updated.Names)
	}
	if updated.Rule.AppRegistrationNamePattern != nil || len(*updated.Rule.EntraTenantIds) != 0 {
		t.Errorf("the update kept the old rule: %+v", updated.Rule)
	}

	wantStatus(t, h.call(o.blake, http.MethodDelete, mySubscriptions+"/"+mine.Id.String(), nil), http.StatusNoContent)
	wantError(t, h.call(o.blake, http.MethodDelete, mySubscriptions+"/"+mine.Id.String(), nil), http.StatusNotFound, "subscription_not_found")
	if got := h.subscriptionAudit(mine.Id); !slices.Equal(got, []string{
		"subscription.created as organization_member", "subscription.updated as organization_member", "subscription.deleted as organization_member",
	}) {
		t.Errorf("audit %v", got)
	}

	// There's a limit.
	for range 49 {
		h.subscribe(o.dana, mySubscriptions, api.SubscriptionRequest{EventKinds: kinds(notify.KindExpired)})
	}
	h.subscribe(o.dana, mySubscriptions, api.SubscriptionRequest{EventKinds: kinds(notify.KindExpired)})
	wantError(t, h.call(o.dana, http.MethodPost, mySubscriptions, api.SubscriptionRequest{EventKinds: kinds(notify.KindExpired)}),
		http.StatusConflict, "too_many_subscriptions")
}

// subscribableApps are the app registrations a Subscription's rule can
// match: all but connection app registrations.
const subscribableApps = `FROM app_registration_view WHERE NOT is_entra_connection AND NOT is_mail_connection`

// TestSubscriptionRules covers checking rules, and what patterns match:
// only * is a wildcard, case is ignored, and LIKE's own wildcards and
// escape character match themselves.
func TestSubscriptionRules(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)
	// App registrations whose names hold LIKE's special characters.
	for _, name := range []string{"Contoso 100% Uptime", "Contoso 1000 Uptime", "Contoso a_b", "Contoso axb", `Contoso back\slash`} {
		h.graph.AddApplication(o.contoso, azure.FakeApp{DisplayName: name})
	}
	h.sync(o.contoso)

	for _, tc := range []struct {
		pattern string
		want    int
	}{
		{"contoso hr portal", 1},
		{"CONTOSO HR*", 1},
		{"*hr*", 1},
		{"*", h.count(`SELECT count(*) ` + subscribableApps)},
		{"contoso*", h.count(`SELECT count(*) ` + subscribableApps + ` AND display_name ILIKE 'contoso%'`)},
		{"*100%*", 1},
		{"*100*", 2},
		{"%", 0},
		{"contoso a_b", 1},
		{"contoso a?b", 0},
		{"*_*", 1},
		{`*back\slash`, 1},
		{`*back\*`, 1},
		{"contoso.*", 0},
		{"[c]ontoso*", 0},
		{"*hr", 0},
		{"Contoso **HR** Portal", 1},
	} {
		got := h.preview(o.blake, api.SubscriptionRule{AppRegistrationNamePattern: &tc.pattern})
		if got.MatchCount != tc.want || got.Matches != api.AppRegistrations {
			t.Errorf("%q matches %d %s, want %d", tc.pattern, got.MatchCount, got.Matches, tc.want)
		}
	}
	// Team name patterns match the claiming Team's name.
	for pattern, want := range map[string]int{"pay*": 1, "PAYMENTS": 1, "op*": 0, "*": 1} {
		if got := h.preview(o.dana, api.SubscriptionRule{TeamNamePattern: &pattern}).MatchCount; got != want {
			t.Errorf("Team pattern %q matches %d, want %d", pattern, got, want)
		}
	}
	all := h.count(`SELECT count(*) ` + subscribableApps)
	if all == h.count(`SELECT count(*) FROM app_registrations`) {
		t.Fatal("the Organization has no connection app registration for the counts to leave out")
	}
	for name, tc := range map[string]struct {
		rule api.SubscriptionRule
		want int
	}{
		"Entra tenant": {api.SubscriptionRule{EntraTenantIds: ids(o.fabr)}, h.count(`SELECT count(*) `+subscribableApps+` AND entra_tenant_id = $1`, o.fabr)},
		// A connection app registration matches no rule: emails about it
		// go to Organization admins, never to Subscriptions.
		"connection app":         {api.SubscriptionRule{AppRegistrationIds: ids(o.conn.Id)}, 0},
		"connection app by name": {api.SubscriptionRule{AppRegistrationNamePattern: new(azure.FakeConnectionAppName)}, 0},
		"Team":                   {api.SubscriptionRule{TeamIds: ids(o.payments.Id, o.ops.Id)}, 1},
		"managed":                {api.SubscriptionRule{Managed: new(true)}, 1},
		"unmanaged":              {api.SubscriptionRule{Managed: new(false)}, all - 1},
		"apps":                   {api.SubscriptionRule{AppRegistrationIds: ids(o.hr.Id, o.payroll.Id)}, 2},
		"apps, managed":          {api.SubscriptionRule{AppRegistrationIds: ids(o.hr.Id, o.payroll.Id), Managed: new(false)}, 1},
		"nothing":                {api.SubscriptionRule{}, all},
	} {
		if got := h.preview(o.dana, tc.rule).MatchCount; got != tc.want {
			t.Errorf("%s matches %d, want %d", name, got, tc.want)
		}
	}

	long := strings.Repeat("a", 201)
	for name, rule := range map[string]api.SubscriptionRule{
		"long app pattern":      {AppRegistrationNamePattern: new(long[:200] + "")},
		"too many wildcards":    {AppRegistrationNamePattern: new(strings.Repeat("a*", 11))},
		"control character":     {AppRegistrationNamePattern: new("a\tb")},
		"Team IDs and pattern":  {TeamIds: ids(o.payments.Id), TeamNamePattern: new("pay*")},
		"app IDs and pattern":   {AppRegistrationIds: ids(o.hr.Id), AppRegistrationNamePattern: new("*")},
		"nil client secret key": {ClientSecret: &api.SubscriptionClientSecret{AppRegistrationId: o.hr.Id}},
	} {
		res := h.call(o.blake, http.MethodPost, mySubscriptions, api.SubscriptionRequest{EventKinds: kinds(notify.KindExpired), Rule: rule})
		if name == "long app pattern" {
			// 200 characters is the limit, so this one is fine.
			wantStatus(t, res, http.StatusCreated)
			continue
		}
		wantError(t, res, http.StatusBadRequest, "invalid_subscription")
	}
	for name, rule := range map[string]api.SubscriptionRule{
		"unknown Team":          {TeamIds: ids(uuid.New())},
		"unknown Entra tenant":  {EntraTenantIds: ids(uuid.New())},
		"unknown app":           {AppRegistrationIds: ids(uuid.New())},
		"unknown client secret": {ClientSecret: &api.SubscriptionClientSecret{AppRegistrationId: o.hr.Id, KeyId: uuid.New()}},
	} {
		res := h.call(o.blake, http.MethodPost, mySubscriptions, api.SubscriptionRequest{EventKinds: kinds(notify.KindExpired), Rule: rule})
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404\n%s", name, res.StatusCode, res.Body)
		}
	}
}

// TestSubscriptionClientSecretNeedsBothIDs: a client secret in a rule that
// leaves out its app registration's ID or its key ID, or sends it as null, is
// refused, naming what's missing, rather than read as the nil UUID: on saving,
// changing and previewing a Subscription. Nothing is saved.
func TestSubscriptionClientSecretNeedsBothIDs(t *testing.T) {
	parallel(t)
	o := newClaimsOrgWith(t, harnessOptions{invalidRequests: true})
	h := o.h
	mine := h.subscribe(o.blake, mySubscriptions, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindExpired), Rule: api.SubscriptionRule{Managed: new(true)},
	})
	list := func() api.SubscriptionList {
		t.Helper()
		res := h.call(o.blake, http.MethodGet, mySubscriptions, nil)
		wantStatus(t, res, http.StatusOK)
		return decode[api.SubscriptionList](t, res)
	}
	before := list()
	app, key := o.payroll.Id, keyOf(t, o.payroll, "payroll-prod")
	for what, tc := range map[string]struct {
		secret  map[string]any
		missing string
	}{
		"an empty client secret":     {map[string]any{}, "appRegistrationId, keyId"},
		"no key ID":                  {map[string]any{"appRegistrationId": app}, "keyId"},
		"no app registration ID":     {map[string]any{"keyId": key}, "appRegistrationId"},
		"a null key ID":              {map[string]any{"appRegistrationId": app, "keyId": nil}, "keyId"},
		"a null app registration ID": {map[string]any{"appRegistrationId": nil, "keyId": key}, "appRegistrationId"},
	} {
		says := "clientSecret: the body leaves out " + tc.missing + ": send each of appRegistrationId, keyId"
		rule := map[string]any{"clientSecret": tc.secret}
		request := map[string]any{"eventKinds": kinds(notify.KindExpired), "rule": rule}
		for _, call := range []struct {
			how, method, target string
			body                any
			says                string
		}{
			{"saving", http.MethodPost, mySubscriptions, request, "rule." + says},
			{"changing", http.MethodPut, mySubscriptions + "/" + mine.Id.String(), request, "rule." + says},
			{"previewing", http.MethodPost, "/api/v1/orgs/contoso/subscription-preview", rule, says},
		} {
			res := h.call(o.blake, call.method, call.target, call.body)
			if res.StatusCode != http.StatusBadRequest {
				t.Errorf("%s with %s: status %d, want 400\n%s", call.how, what, res.StatusCode, res.Body)
				continue
			}
			if e := decode[api.Error](t, res); e.Code != "bad_request" || !strings.Contains(e.Message, call.says) {
				t.Errorf("%s with %s: %s %q, want bad_request saying %q", call.how, what, e.Code, e.Message, call.says)
			}
		}
	}
	if after := list(); !reflect.DeepEqual(after, before) {
		t.Errorf("a refusal changed the Subscriptions from %+v to %+v", before, after)
	}
}

// TestUnclaimedExpiryWarningReachesSubscribers: an unclaimed app
// registration's Expiry warning, which no Team receives, reaches the
// Accounts that subscribed to it, by app registration or by client
// secret, and not those whose rules don't match, nor Subscriptions in
// another Organization.
func TestUnclaimedExpiryWarningReachesSubscribers(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	clock := h.useClock()
	prod := keyOf(t, o.payroll, "payroll-prod")
	h.subscribe(o.blake, mySubscriptions, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindExpiryWarning), Rule: api.SubscriptionRule{AppRegistrationIds: ids(o.payroll.Id), Managed: new(false)},
	})
	h.subscribe(o.dana, mySubscriptions, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindExpiryWarning),
		Rule:       api.SubscriptionRule{ClientSecret: &api.SubscriptionClientSecret{AppRegistrationId: o.payroll.Id, KeyId: prod}},
	})
	// Avery's rules don't match it: managed only, and Expired only.
	h.subscribe(o.avery, mySubscriptions, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindExpiryWarning), Rule: api.SubscriptionRule{Managed: new(true)},
	})
	h.subscribe(o.avery, mySubscriptions, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindExpired), Rule: api.SubscriptionRule{AppRegistrationIds: ids(o.payroll.Id)},
	})
	// In another Organization, she subscribes to every Expiry warning:
	// Contoso's aren't among them.
	h.createOrg(o.avery, "Northwind", "northwind")
	h.subscribe(o.avery, "/api/v1/orgs/northwind/subscriptions", api.SubscriptionRequest{EventKinds: kinds(notify.KindExpiryWarning)})

	end := *o.payroll.ClientSecrets[slices.IndexFunc(o.payroll.ClientSecrets, func(s api.ClientSecret) bool { return s.KeyId == prod })].EndAt
	clock.Set(end.Add(-14*day + time.Hour))
	sent := len(h.mail.Sent())
	h.fire(h.lifecycle)
	got := recipients(h.mailSince(sent, "Expiry warning: a client secret of Contoso Payroll API"))
	if want := []string{"blake@contoso.example", "dana@fabrikam.example"}; !slices.Equal(got, want) {
		t.Errorf("the unclaimed Expiry warning went to %v, want %v", got, want)
	}
}

// TestWildcardSubscriptionCoversNewAppRegistrations: a pattern is matched
// as each event happens, so an app registration synced after the
// Subscription was saved is covered without editing it.
func TestWildcardSubscriptionCoversNewAppRegistrations(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	clock := h.useClock()
	sub := h.subscribe(o.dana, mySubscriptions, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindExpiryWarning), Rule: api.SubscriptionRule{AppRegistrationNamePattern: new("*reporting*")},
	})
	if sub.MatchCount != 0 {
		t.Fatalf("matches %d before the app registration exists", sub.MatchCount)
	}

	h.graph.AddApplication(o.contoso, azure.FakeApp{
		DisplayName: "Contoso Reporting", ClientSecrets: []azure.FakeCredential{{DisplayName: "reports", Lifetime: 20 * day}},
	})
	h.sync(o.contoso)
	list := decode[api.SubscriptionList](t, h.call(o.dana, http.MethodGet, mySubscriptions, nil)).Subscriptions
	if len(list) != 1 || list[0].MatchCount != 1 || list[0].UpdatedAt != sub.UpdatedAt {
		t.Fatalf("after the sync: %+v", list)
	}

	app := findApp(h.appRegistrations(o.dana, "contoso", ""), "Contoso Reporting")
	clock.Set(app.ClientSecrets[0].EndAt.Add(-14*day + time.Hour))
	sent := len(h.mail.Sent())
	h.fire(h.lifecycle)
	got := recipients(h.mailSince(sent, "Expiry warning: a client secret of Contoso Reporting"))
	if want := []string{"dana@fabrikam.example"}; !slices.Equal(got, want) {
		t.Errorf("the new app registration's Expiry warning went to %v, want %v", got, want)
	}
}

// TestSubscriptionsDeduplicate: a person whom two of their own Subscriptions,
// their Team membership and a binding's extra recipients all reach gets
// one email per event, and so does everyone else. A removed Organization
// member's Subscriptions stop, and being on a Team that doesn't claim the
// app registration reaches nobody.
func TestSubscriptionsDeduplicate(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	rotated := api.SubscriptionRequest{EventKinds: kinds(notify.KindRotated), Rule: api.SubscriptionRule{AppRegistrationIds: ids(o.hr.Id)}}
	// Dana: two Subscriptions of her own that both match, plus Payments'
	// Team membership, plus the binding's extra recipients in another
	// case. She's also Operations' Team owner, which doesn't claim the app
	// registration.
	h.subscribe(o.dana, mySubscriptions, rotated)
	h.subscribe(o.dana, mySubscriptions, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindRotated), Rule: api.SubscriptionRule{Managed: new(true)},
	})
	// Avery, an Organization admin on no Team: her own Subscription.
	averys := h.subscribe(o.avery, mySubscriptions, rotated)

	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	})
	wantStatus(t, res, http.StatusCreated)
	// Dana's address in the binding's extra addresses, as one saved before
	// Lookout refused an Organization member's, in an Allowed domain.
	h.exec(`UPDATE rotation_bindings SET extra_recipients = ARRAY['DANA@fabrikam.example', 'oncall@contoso.example'] WHERE id = $1`,
		decode[api.RotationBinding](t, res).Id)
	h.exec(`UPDATE organizations SET extra_address_domains = ARRAY['contoso.example', 'fabrikam.example'] WHERE id = $1`, o.orgID)
	sent := len(h.mail.Sent())
	o.mustRotate()
	got := recipients(h.mailSince(sent, "Rotated: Contoso HR Portal"))
	want := []string{"avery@contoso.example", "blake@contoso.example", "dana@fabrikam.example", "oncall@contoso.example"}
	if !slices.Equal(got, want) {
		t.Fatalf("Rotated went to %v, want each of %v once", got, want)
	}

	if n := h.count(`SELECT count(*) FROM notification_deliveries d JOIN notification_events e ON e.id = d.event_id
		WHERE e.kind = 'rotated' AND d.recipient_key = 'dana@fabrikam.example'`); n != 1 {
		t.Errorf("%d deliveries of Rotated to Dana, want 1", n)
	}

	// Dana leaves Payments, and Avery removes her from the Organization,
	// naming herself Operations' Team owner in her place: Dana's own
	// Subscription goes with her membership. Avery drops her own
	// Subscription, and being Operations' Team owner doesn't reach her.
	wantStatus(t, h.call(o.blake, http.MethodDelete, "/api/v1/orgs/contoso/teams/"+o.payments.Id.String()+"/members/"+o.dana.accountID.String(), nil),
		http.StatusNoContent)
	wantStatus(t, h.call(o.avery, http.MethodDelete, "/api/v1/orgs/contoso/members/"+o.dana.accountID.String()+
		"?replacementOwner="+o.ops.Id.String()+":"+o.avery.accountID.String(), nil), http.StatusNoContent)
	if n := h.count(`SELECT count(*) FROM subscriptions WHERE account_id = $1`, o.dana.accountID); n != 0 {
		t.Errorf("Dana still has %d Subscriptions in Contoso", n)
	}
	wantStatus(t, h.call(o.avery, http.MethodDelete, mySubscriptions+"/"+averys.Id.String(), nil), http.StatusNoContent)
	// The binding's extra recipients keep Dana's address, so make sure it's
	// the Subscriptions that stopped: drop it from them.
	b := decode[api.RotationBinding](t, res)
	wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
		VaultUri: new(b.VaultUri), KeyVaultSecretName: b.KeyVaultSecretName, ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
		Schedule: b.Schedule,
	}), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	sent = len(h.mail.Sent())
	o.mustRotate()
	got = recipients(h.mailSince(sent, "Rotated: Contoso HR Portal"))
	want = []string{"blake@contoso.example", "oncall@contoso.example"}
	if !slices.Equal(got, want) {
		t.Errorf("the second Rotated went to %v, want %v", got, want)
	}
}
