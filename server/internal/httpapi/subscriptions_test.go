package httpapi_test

import (
	"net/http"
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

func teamSubscriptions(teamID uuid.UUID) string {
	return "/api/v1/orgs/contoso/teams/" + teamID.String() + "/subscriptions"
}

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
	o := newClaimsOrg(t)
	h := o.h
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)

	// Blake, a plain member, subscribes to Contoso's payroll app
	// registrations by pattern.
	mine := h.subscribe(o.blake, mySubscriptions, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindExpired, notify.KindExpiryWarning),
		Rule:       api.SubscriptionRule{EntraTenantIds: ids(o.contoso), AppRegistrationNamePattern: new("  *PAYROLL*  ")},
	})
	if mine.Subscriber != api.SubscriptionSubscriberAccount || mine.TeamId != nil {
		t.Errorf("subscriber %q, Team %v", mine.Subscriber, mine.TeamId)
	}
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

// TestTeamSubscriptionsNeedATeamOwner covers who manages a Team's
// Subscriptions: its Team owners and Organization admins, and nobody
// else, Team members included.
func TestTeamSubscriptionsNeedATeamOwner(t *testing.T) {
	o := newClaimsOrg(t)
	h := o.h
	path := teamSubscriptions(o.payments.Id)
	req := api.SubscriptionRequest{EventKinds: kinds(notify.KindRotated), Rule: api.SubscriptionRule{TeamIds: ids(o.payments.Id)}}

	// Dana isn't on Payments, then is a plain Team member: neither lets her.
	for _, step := range []string{"not on the Team", "Team member"} {
		if step == "Team member" {
			wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)
		}
		wantError(t, h.call(o.dana, http.MethodGet, path, nil), http.StatusForbidden, "forbidden")
		wantError(t, h.call(o.dana, http.MethodPost, path, req), http.StatusForbidden, "forbidden")
	}

	// Blake, its Team owner, subscribes it; Avery, an Organization admin,
	// changes it.
	sub := h.subscribe(o.blake, path, req)
	if sub.Subscriber != api.SubscriptionSubscriberTeam || sub.TeamId == nil || *sub.TeamId != o.payments.Id {
		t.Errorf("subscriber %q, Team %v", sub.Subscriber, sub.TeamId)
	}
	if sub.Names[o.payments.Id.String()] != "Payments" {
		t.Errorf("names %v", sub.Names)
	}
	item := path + "/" + sub.Id.String()
	wantError(t, h.call(o.dana, http.MethodPut, item, req), http.StatusForbidden, "forbidden")
	wantError(t, h.call(o.dana, http.MethodDelete, item, nil), http.StatusForbidden, "forbidden")
	res := h.call(o.avery, http.MethodPut, item, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindRotated, notify.KindRotationFailed), Rule: api.SubscriptionRule{TeamNamePattern: new("pay*")},
	})
	wantStatus(t, res, http.StatusOK)
	list := decode[api.SubscriptionList](t, h.call(o.avery, http.MethodGet, path, nil)).Subscriptions
	if len(list) != 1 || *list[0].Rule.TeamNamePattern != "pay*" {
		t.Fatalf("the Team's Subscriptions: %+v", list)
	}
	// A Team's Subscription isn't anyone's own, and another Team doesn't
	// reach it.
	wantError(t, h.call(o.blake, http.MethodDelete, mySubscriptions+"/"+sub.Id.String(), nil), http.StatusNotFound, "subscription_not_found")
	wantError(t, h.call(o.dana, http.MethodDelete, teamSubscriptions(o.ops.Id)+"/"+sub.Id.String(), nil), http.StatusNotFound, "subscription_not_found")
	wantError(t, h.call(o.avery, http.MethodGet, teamSubscriptions(uuid.New()), nil), http.StatusNotFound, "team_not_found")

	wantStatus(t, h.call(o.blake, http.MethodDelete, item, nil), http.StatusNoContent)
	if got := h.subscriptionAudit(sub.Id); !slices.Equal(got, []string{
		"subscription.created as team_owner", "subscription.updated as organization_admin", "subscription.deleted as team_owner",
	}) {
		t.Errorf("audit %v", got)
	}
}

// subscribableApps are the app registrations a Subscription's rule can
// match: all but connection app registrations.
const subscribableApps = `FROM app_registration_view WHERE NOT is_entra_connection AND NOT is_mail_connection`

// TestSubscriptionRules covers checking rules, and what patterns match:
// only * is a wildcard, case is ignored, and LIKE's own wildcards and
// escape character match themselves.
func TestSubscriptionRules(t *testing.T) {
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

// TestUnclaimedExpiryWarningReachesSubscribers: an unclaimed app
// registration's Expiry warning, which no Team receives, reaches the
// Accounts that subscribed to it, by app registration or by client
// secret, and not those whose rules don't match, nor Subscriptions in
// another Organization.
func TestUnclaimedExpiryWarningReachesSubscribers(t *testing.T) {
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

// TestSubscriptionsDeduplicate: a person whom their own Subscription, two
// Team Subscriptions, their Team membership and a binding's extra
// recipients all reach gets one email per event, and so does everyone
// else. A removed Organization member's Subscriptions stop, and a Team's
// follow its current membership.
func TestSubscriptionsDeduplicate(t *testing.T) {
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	rotated := api.SubscriptionRequest{EventKinds: kinds(notify.KindRotated), Rule: api.SubscriptionRule{AppRegistrationIds: ids(o.hr.Id)}}
	// Dana: her own Subscription, Payments' (she's a Team member) and
	// Operations' (she's its Team owner), plus Payments' Team membership,
	// plus the binding's extra recipients in another case.
	h.subscribe(o.dana, mySubscriptions, rotated)
	h.subscribe(o.blake, teamSubscriptions(o.payments.Id), api.SubscriptionRequest{
		EventKinds: kinds(notify.KindRotated), Rule: api.SubscriptionRule{TeamNamePattern: new("payments")},
	})
	h.subscribe(o.dana, teamSubscriptions(o.ops.Id), api.SubscriptionRequest{
		EventKinds: kinds(notify.KindRotated, notify.KindDeleted), Rule: api.SubscriptionRule{Managed: new(true)},
	})
	// Avery, an Organization admin on no Team: her own Subscription.
	averys := h.subscribe(o.avery, mySubscriptions, rotated)

	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		ExtraRecipients: &api.ExtraRecipients{"DANA@fabrikam.example", "oncall@contoso.example"},
	})
	wantStatus(t, res, http.StatusCreated)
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
	// Subscription goes with her membership, and Payments' no longer
	// reaches her. Avery drops her own Subscription, but Operations' now
	// reaches her, as its Team member.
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
		VaultUri: b.VaultUri, KeyVaultSecretName: b.KeyVaultSecretName, ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	}), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	sent = len(h.mail.Sent())
	o.mustRotate()
	got = recipients(h.mailSince(sent, "Rotated: Contoso HR Portal"))
	want = []string{"avery@contoso.example", "blake@contoso.example", "oncall@contoso.example"}
	if !slices.Equal(got, want) {
		t.Errorf("the second Rotated went to %v, want %v", got, want)
	}
}
