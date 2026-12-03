package httpapi_test

import (
	"fmt"
	"net/http"
	"reflect"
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

// Who learns that a Rotation binding is on a Registered vault: the members
// of the Team that claims its app registration, and Organization admins.

// vaultTells are what would tell someone that a binding is on the vault, or
// on any Registered vault at all.
func vaultTells(v api.RegisteredVault) []string {
	return []string{v.Name, v.Id.String(), "Registered vault", "an Organization admin changed"}
}

func wantNoTells(t *testing.T, what, body string, v api.RegisteredVault) {
	t.Helper()
	for _, tell := range vaultTells(v) {
		if strings.Contains(body, tell) {
			t.Errorf("%s says %q: %s", what, tell, body)
		}
	}
}

// failRotations fails the binding's rotations because its vault's connection
// lacks the permissions Lookout needs on it, until it's failing.
func (o *bindingsOrg) failRotations(id uuid.UUID, times int) {
	o.h.t.Helper()
	name := vaultURI(o.h.t, testVault).Name
	o.h.keyVault.FailVault(name, azure.KeyVaultForbidden)
	defer o.h.keyVault.FailVault(name, "")
	for range times {
		if o.rotateNow(id) == nil {
			o.h.t.Fatal("the rotation succeeded")
		}
	}
}

// TestWhoSeesABindingsRegisteredVault covers everything an app
// registration's page says of a binding's vault, for each viewer: only the
// claiming Team's members and Organization admins learn that it's a
// Registered vault, and which.
func TestWhoSeesABindingsRegisteredVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	b := o.onVault(v)
	// A second binding, at a vault that isn't registered.
	res := o.createBinding(o.blake, o.build, *o.build.ClientSecrets[0].DisplayName, api.CreateRotationBindingRequest{
		VaultUri: new(otherVault), AdoptCurrentValue: new(true),
	})
	wantStatus(t, res, http.StatusCreated)

	see := func(br *browser, app uuid.UUID) (api.RotationBinding, string) {
		t.Helper()
		res := h.get(br.Client, appPath(app))
		wantStatus(t, res, http.StatusOK)
		listed := decode[api.AppRegistrationDetail](t, res).Bindings[0]
		// Reading the one binding says exactly what the list says of it.
		one := h.get(br.Client, bindingPath(app, listed.Id))
		wantStatus(t, one, http.StatusOK)
		if got := decode[api.RotationBinding](t, one); !reflect.DeepEqual(got, listed) {
			t.Errorf("the binding is %+v, and as listed %+v", got, listed)
		}
		return listed, string(res.Body) + string(one.Body)
	}
	type viewer struct {
		what string
		br   *browser
	}
	insiders := []viewer{{"Organization admin", o.avery}, {"Team owner", o.blake}}
	// Dana is a Team owner, of another Team.
	outsider := viewer{"Organization member", o.dana}
	// Whether it's warned about depends on the vault's connection only for
	// insiders: an outsider is warned until its first rotation, whatever the
	// vault is.
	check := func(state string, lastError, warning, outsiderWarning bool) {
		t.Helper()
		for _, in := range insiders {
			got, _ := see(in.br, o.hr.Id)
			if !onID(got, &v.Id) || got.RegisteredVault.Name != v.Name {
				t.Errorf("%s: %s sees %+v", state, in.what, got.RegisteredVault)
			}
			if lastError && (got.LastError == nil || !strings.Contains(*got.LastError, `the Registered vault "Payments production"`)) {
				t.Errorf("%s: %s sees the error %v", state, in.what, got.LastError)
			}
			if warning != (got.Warning != nil) {
				t.Errorf("%s: %s sees the warning %v", state, in.what, got.Warning)
			}
		}
		got, body := see(outsider.br, o.hr.Id)
		if got.RegisteredVault != nil || got.VaultUri != testVault {
			t.Errorf("%s: %s sees %+v at %s", state, outsider.what, got.RegisteredVault, got.VaultUri)
		}
		wantNoTells(t, state+": what an "+outsider.what+" sees", body, v)
		if lastError != (got.LastError != nil) || outsiderWarning != (got.Warning != nil) {
			t.Errorf("%s: %s is told %v, %v", state, outsider.what, got.LastError, got.Warning)
		}
		// Nor does a difference tell, from an unregistered one that's rotated
		// and failed as it has.
		other, _ := see(outsider.br, o.build.Id)
		for what, pair := range map[string][2]*string{
			"warning": {got.Warning, other.Warning}, "error": {got.LastError, other.LastError},
		} {
			if fmt.Sprint(deref(pair[0])) != fmt.Sprint(deref(pair[1])) {
				t.Errorf("%s: the %s differs from an unregistered vault's: %q, %q", state, what, deref(pair[0]), deref(pair[1]))
			}
		}
	}
	unregistered := o.detail(o.build.Id).Bindings[0]
	check("new", false, true, true)
	for _, id := range []uuid.UUID{b.Id, unregistered.Id} {
		if err := o.rotateNow(id); err != nil {
			t.Fatal(err)
		}
	}
	check("verified", false, false, false)
	wantStatus(t, o.updateVault(v.Id, api.UpdateRegisteredVaultRequest{Connection: entraRef(o.fabr)}), http.StatusOK)
	check("its connection changed", false, true, false)
	// Both fail, for the same reason.
	o.failRotations(b.Id, 1)
	h.keyVault.FailVault(vaultURI(t, otherVault).Name, azure.KeyVaultForbidden)
	if o.rotateNow(unregistered.Id) == nil {
		t.Fatal("the rotation succeeded")
	}
	check("failed", true, true, false)

	// A Team member who isn't an owner is one of the Team; someone who was is
	// not.
	o.addDana()
	got, _ := see(o.dana, o.hr.Id)
	if !onID(got, &v.Id) || !strings.Contains(*got.LastError, "Registered vault") {
		t.Errorf("a Team member sees %+v, %v", got.RegisteredVault, got.LastError)
	}
	wantStatus(t, h.call(o.blake, http.MethodDelete, teamPath("contoso", o.payments.Id)+"/members/"+o.dana.accountID.String(), nil), http.StatusNoContent)
	check("a Team member left", true, true, false)

	// Refreshing it answers the same page.
	h.exec(`UPDATE app_registrations SET refreshed_at = NULL`)
	h.exec(`DELETE FROM refresh_budgets`)
	res = h.call(o.dana, http.MethodPost, appPath(o.hr.Id)+"/refresh", nil)
	wantStatus(t, res, http.StatusOK)
	wantNoTells(t, "a refresh", string(res.Body), v)
}

func deref(s *string) string {
	if s == nil {
		return "(none)"
	}
	return *s
}

// TestMoveOntoVaultTellsOutsidersNothing covers a rotated binding moved onto
// a Registered vault at the vault URI it has: it isn't verified there, which
// only insiders are told. To an outsider it looks as a forced rotation does.
func TestMoveOntoVaultTellsOutsidersNothing(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}
	// What an outsider sees, less when it last changed.
	outsider := func() api.RotationBinding {
		t.Helper()
		res := h.get(o.dana.Client, appPath(o.hr.Id))
		wantStatus(t, res, http.StatusOK)
		got := decode[api.AppRegistrationDetail](t, res).Bindings[0]
		got.UpdatedAt = time.Time{}
		return got
	}
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	forced := outsider()
	if !forced.RotationQueued || forced.Warning != nil {
		t.Fatalf("forced: %+v", forced)
	}
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id}), http.StatusOK)
	if w := o.hrBinding().Warning; w == nil {
		t.Error("insiders aren't told it isn't verified")
	}
	if moved := outsider(); !reflect.DeepEqual(moved, forced) {
		t.Errorf("moved onto the vault, an outsider sees %+v, and forced, %+v", moved, forced)
	}
	// Nor is an unregistered one that moved warned of, which a move onto a
	// Registered vault could otherwise be told from.
	wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{VaultUri: new(otherVault)}), http.StatusOK)
	if w := outsider().Warning; w != nil {
		t.Errorf("moved to an unregistered vault, an outsider is warned %q", *w)
	}
	if o.hrBinding().Warning == nil {
		t.Error("insiders aren't told it isn't verified")
	}
}

// TestLaterTeamDoesNotSeeTheVault covers an app registration's Activity once
// another Team claims it: it goes back over the former Team's bindings, but
// never says which Registered vault they were on, or that they were on one.
func TestLaterTeamDoesNotSeeTheVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.onHR(o.blake, api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	// Onto it, at the same vault URI, off it, and back; then it fails.
	on, off := api.UpdateRotationBindingRequest{RegisteredVaultId: &v.Id}, api.UpdateRotationBindingRequest{VaultUri: new(otherVault)}
	for _, req := range []api.UpdateRotationBindingRequest{on, off, on} {
		wantStatus(t, o.putHR(o.blake, b, req), http.StatusOK)
	}
	o.failRotations(b.Id, 1)
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
	// And one created on it.
	wantStatus(t, h.claim(o.avery, o.hr.Id, o.payments.Id), http.StatusOK)
	hr := o.detail(o.hr.Id).AppRegistration
	wantStatus(t, o.createBinding(o.blake, hr, "hr-portal", api.CreateRotationBindingRequest{RegisteredVaultId: &v.Id, AdoptCurrentValue: new(true)}), http.StatusCreated)
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
	// Operations', where Dana is a Team owner and Blake isn't a member.
	wantStatus(t, h.claim(o.avery, o.hr.Id, o.ops.Id), http.StatusOK)

	entries := func(br *browser, query string) (map[audit.Action][]map[string]any, string) {
		t.Helper()
		res := h.get(br.Client, appPath(o.hr.Id)+"/activity?limit=100"+query)
		wantStatus(t, res, http.StatusOK)
		out := map[audit.Action][]map[string]any{}
		for _, e := range decode[api.AuditPage](t, res).Entries {
			out[audit.Action(e.Action)] = append(out[audit.Action(e.Action)], e.Details)
		}
		return out, string(res.Body)
	}
	secrets := map[audit.Action]int{audit.BindingCreated: 2, audit.BindingUpdated: 3, audit.RotationFailed: 1}
	got, body := entries(o.dana, "")
	wantNoTells(t, "the later Team's Activity", body, v)
	for action, n := range secrets {
		if len(got[action]) != n {
			t.Errorf("the later Team sees %d of %s, want %d", len(got[action]), action, n)
		}
	}
	// What's left out is left out of every one, so that says nothing either.
	for _, d := range got[audit.BindingUpdated] {
		from, _ := d["from"].(map[string]any)
		to, _ := d["to"].(map[string]any)
		for _, side := range []map[string]any{from, to} {
			if _, ok := side["registeredVaultId"]; ok || side["keyVaultSecretName"] == nil {
				t.Errorf("updated: %v", d)
			}
			if _, ok := side["registeredVault"]; ok {
				t.Errorf("updated: %v", d)
			}
		}
		if _, ok := d["rotationQueued"]; ok {
			t.Errorf("a move that changes no vault URI shows: %v", d)
		}
	}
	if _, ok := got[audit.RotationFailed][0]["error"]; ok {
		t.Errorf("failed: %v", got[audit.RotationFailed][0])
	}
	// Filtered, it's the same.
	_, body = entries(o.dana, "&group=rotation")
	wantNoTells(t, "the later Team's filtered Activity", body, v)

	// An Organization admin sees it all, as does someone on both Teams.
	_, body = entries(o.avery, "")
	if !strings.Contains(body, v.Name) || !strings.Contains(body, v.Id.String()) {
		t.Error("an Organization admin isn't told the vault")
	}
	wantStatus(t, h.addTeamMember(o.dana, "contoso", o.ops.Id, o.blake.accountID, api.TeamRoleMember), http.StatusCreated)
	got, body = entries(o.blake, "")
	if !strings.Contains(body, v.Name) || got[audit.RotationFailed][0]["error"] == nil {
		t.Error("a member of the former Team isn't told the vault")
	}
	// One related to no Team, which nobody is a member of, is told only to
	// Organization admins.
	const orphan = "The Registered vault of no Team"
	d := audit.BindingDetails(audit.BindingRef{AppRegistrationID: o.hr.Id, AppRegistration: o.hr.DisplayName})
	d["error"] = orphan
	if err := audit.Record(t.Context(), dbqOf(h), audit.Entry{
		Organization: &o.orgID, Actor: audit.System(), Action: audit.RotationFailed,
		TargetType: audit.TargetRotationBinding, TargetID: b.Id.String(), Details: d,
		Related: audit.ForAppRegistration(o.hr.Id, o.contoso, nil),
	}); err != nil {
		t.Fatal(err)
	}
	for who, br := range map[string]*browser{"Organization admin": o.avery, "member of both Teams": o.blake, "later Team's owner": o.dana} {
		got, body := entries(br, "")
		if len(got[audit.RotationFailed]) != 2 || strings.Contains(body, orphan) != (br == o.avery) {
			t.Errorf("%s: %d failures, the one of no Team told: %v", who, len(got[audit.RotationFailed]), strings.Contains(body, orphan))
		}
	}
	// Its own Team Activity still says everything.
	res = h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/activity?limit=100")
	wantStatus(t, res, http.StatusOK)
	if !strings.Contains(string(res.Body), `"registeredVaultId":"`+v.Id.String()) {
		t.Error("the former Team's Activity doesn't say which vault")
	}
}

// TestSubscriberDoesNotSeeTheVault covers the Rotation failed email: its
// error names the Registered vault for the Team and Organization admins, and
// not for someone who gets it only for their own Subscription.
func TestSubscriberDoesNotSeeTheVault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	h.subscribe(o.dana, mySubscriptions, api.SubscriptionRequest{
		EventKinds: kinds(notify.KindRotationFailed), Rule: api.SubscriptionRule{EntraTenantIds: ids(o.contoso)},
	})
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	b := o.onVault(v)
	o.failRotations(b.Id, 5)
	sent := h.mailSince(0, "Rotation failed")
	if got := recipients(sent); !slices.Equal(got, []string{"avery@contoso.example", "blake@contoso.example", "dana@fabrikam.example"}) {
		t.Fatalf("Rotation failed went to %v", got)
	}
	for _, m := range sent {
		for what, body := range map[string]string{"text": m.Text, "HTML": m.HTML} {
			// Text wraps at any space.
			body = strings.Join(strings.Fields(body), " ")
			if !strings.HasPrefix(strings.ToLower(m.To), "dana@") {
				if !strings.Contains(body, v.Name) {
					t.Errorf("%s's %s doesn't name the vault", m.To, what)
				}
				continue
			}
			wantNoTells(t, "the Subscriber's "+what, body, v)
			if !strings.Contains(body, "Its Team members and Organization admins can see why") {
				t.Errorf("the Subscriber's %s doesn't say who knows: %s", what, body)
			}
		}
	}
}
