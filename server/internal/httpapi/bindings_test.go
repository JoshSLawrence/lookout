package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bindings"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

// bindingsOrg is a claimsOrg in which Blake's Payments Team claims HR
// Portal (one client secret) and Build Pipeline (two). Dana owns another
// Team, Operations, until addDana makes her a Team member of Payments.
type bindingsOrg struct {
	*claimsOrg
}

func newBindingsOrg(t *testing.T) *bindingsOrg {
	t.Helper()
	return newBindingsOrgWith(t, harnessOptions{})
}

// newBindingsOrgWith is newBindingsOrg, on a harness made with opts.
func newBindingsOrgWith(t *testing.T, opts harnessOptions) *bindingsOrg {
	t.Helper()
	o := &bindingsOrg{claimsOrg: newClaimsOrgWith(t, opts)}
	h := o.h
	h.allowUnregisteredVaults(o.avery, "contoso")
	wantStatus(t, h.claim(o.blake, o.hr.Id, o.payments.Id), http.StatusOK)
	wantStatus(t, h.claim(o.blake, o.build.Id, o.payments.Id), http.StatusOK)
	return o
}

// addDana makes Dana a Team member, not a Team owner, of Payments.
func (o *bindingsOrg) addDana() {
	o.h.t.Helper()
	wantStatus(o.h.t, o.h.addTeamMember(o.blake, "contoso", o.payments.Id, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)
}

func dbqOf(h *harness) *dbq.Queries { return dbq.New(h.pool) }

const testVault = "https://contoso-payments.vault.azure.net/"

func bindingsPath(appID uuid.UUID) string { return appPath(appID) + "/bindings" }

func bindingPath(appID, bindingID uuid.UUID) string {
	return bindingsPath(appID) + "/" + bindingID.String()
}

// createBinding creates a binding of the app registration's client secret
// called secretName, and returns the response.
func (o *bindingsOrg) createBinding(b *browser, app api.AppRegistration, secretName string, req api.CreateRotationBindingRequest) *response {
	o.h.t.Helper()
	if req.ClientSecretId == uuid.Nil {
		req.ClientSecretId = secretID(o.h.t, app, secretName)
	}
	if req.VaultUri == nil && req.RegisteredVaultId == nil {
		req.VaultUri = new(testVault)
	}
	if req.KeyVaultSecretName == "" {
		req.KeyVaultSecretName = strings.ToLower(strings.ReplaceAll(app.DisplayName, " ", "-")) + "-client-secret"
	}
	return o.h.call(b, http.MethodPost, bindingsPath(app.Id), req)
}

func secretID(t *testing.T, app api.AppRegistration, name string) uuid.UUID {
	t.Helper()
	for _, s := range app.ClientSecrets {
		if s.DisplayName != nil && *s.DisplayName == name {
			return s.Id
		}
	}
	t.Fatalf("%s has no client secret %q", app.DisplayName, name)
	return uuid.Nil
}

func (o *bindingsOrg) detail(appID uuid.UUID) api.AppRegistrationDetail {
	o.h.t.Helper()
	return o.h.appRegistration(o.avery, "contoso", appID)
}

// mustRotate runs every queued rotation and fails the test on any error.
func (o *bindingsOrg) mustRotate() {
	o.h.t.Helper()
	for id, err := range o.h.rotateAll() {
		if err != nil {
			o.h.t.Fatalf("rotate binding %s: %v", id, err)
		}
	}
}

func vaultURI(t *testing.T, raw string) azure.VaultURI {
	t.Helper()
	v, err := azure.ParseVaultURI(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestCreateBindingRotatesAtOnce covers a Team owner binding a client
// secret, which by default rotates it straight away (ADR-0006): a new
// client secret goes into Entra and Key Vault, becomes current, and the
// selected one is superseded.
func TestCreateBindingRotatesAtOnce(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	before := h.graph.PasswordsAdded(o.contoso)

	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		VaultUri:        new("HTTPS://Contoso-Payments.vault.azure.net"),
		ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example", "ONCALL@contoso.example", "payroll-team@contoso.example"},
		Note:            new("Payroll reads it from Key Vault."),
	})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	selected := secretID(t, o.hr, "hr-portal")
	switch {
	case b.VaultUri != testVault, b.KeyVaultSecretName != "contoso-hr-portal-client-secret":
		t.Errorf("binding saved as %s %s", b.VaultUri, b.KeyVaultSecretName)
	case !b.RotationQueued, b.State != api.Active:
		t.Errorf("a new binding isn't queued to rotate: %+v", b)
	case b.CurrentClientSecret == nil || b.CurrentClientSecret.ClientSecretId == nil || *b.CurrentClientSecret.ClientSecretId != selected:
		t.Errorf("current client secret before rotating = %+v, want the selected one", b.CurrentClientSecret)
	case !slices.Equal(b.ExtraRecipients, []string{"oncall@contoso.example", "payroll-team@contoso.example"}):
		t.Errorf("extra recipients = %v", b.ExtraRecipients)
	case b.Note.Body != "Payroll reads it from Key Vault." || b.Note.Version != 1:
		t.Errorf("note = %+v", b.Note)
	case b.Effective == nil || b.Effective.LifetimeDays != 180 || b.Effective.RotationThresholdDays != 30:
		t.Errorf("effective values = %+v, want the Organization defaults", b.Effective)
	}
	if h.graph.PasswordsAdded(o.contoso) != before {
		t.Error("creating the binding called Graph: rotation is the worker's job")
	}

	// The worker rotates it.
	o.mustRotate()
	now := time.Now().UTC()
	d := o.detail(o.hr.Id)
	if len(d.Bindings) != 1 {
		t.Fatalf("%d bindings", len(d.Bindings))
	}
	got := d.Bindings[0]
	if got.RotationQueued || got.LastRotatedAt == nil || got.CurrentClientSecret == nil {
		t.Fatalf("after rotating: %+v", got)
	}
	current := *got.CurrentClientSecret
	// The display name ends with part of its attempt's ID, which names it.
	wantName := regexp.MustCompile(`^Lookout: contoso-hr-portal-client-secret ` + now.Format(time.DateOnly) + ` · [0-9a-f]{8}$`)
	if current.DisplayName == nil || !wantName.MatchString(*current.DisplayName) || current.EndAt == nil ||
		current.EndAt.Sub(now.AddDate(0, 0, 180)).Abs() > time.Minute || current.ClientSecretId == nil {
		t.Errorf("new current client secret = %+v, want %q expiring in 180 days, mirrored", current, wantName)
	}
	if len(got.SupersededClientSecrets) != 1 || got.SupersededClientSecrets[0].ClientSecretId == nil ||
		*got.SupersededClientSecrets[0].ClientSecretId != selected || got.SupersededClientSecrets[0].SupersededAt == nil {
		t.Errorf("superseded = %+v, want the selected client secret", got.SupersededClientSecrets)
	}
	// Both are managed now, and in Entra.
	for _, s := range d.AppRegistration.ClientSecrets {
		if !s.Managed {
			t.Errorf("client secret %s isn't managed", s.KeyId)
		}
	}
	inEntra := false
	for _, a := range h.graph.Applications(o.contoso) {
		for _, s := range a.ClientSecrets {
			inEntra = inEntra || s.KeyID == current.KeyId
		}
	}
	if !inEntra || h.graph.PasswordsAdded(o.contoso) != before+1 {
		t.Errorf("Entra has the new client secret: %v, addPassword calls %d", inEntra, h.graph.PasswordsAdded(o.contoso)-before)
	}

	// The vault holds its value, expiring with it, as text, tagged.
	versions := h.keyVault.Versions(vaultURI(t, testVault), "contoso-hr-portal-client-secret")
	if len(versions) != 1 {
		t.Fatalf("%d versions of the Key Vault secret", len(versions))
	}
	v := versions[0]
	wantTags := map[string]string{
		"lookout-app-id": o.hr.AppId.String(), "lookout-tenant-id": o.contoso.String(), "lookout-key-id": current.KeyId.String(),
	}
	if v.Value.Reveal() == "" || v.ContentType != "text/plain" || !v.Expires.Equal(*current.EndAt) || fmt.Sprint(v.Tags) != fmt.Sprint(wantTags) {
		t.Errorf("Key Vault secret = %s expiring %s, tags %v; want text/plain expiring %s, tags %v", v.ContentType, v.Expires, v.Tags, current.EndAt, wantTags)
	}

	// A retried job, or the scheduler, does nothing more: it isn't due.
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeSkipped || err != nil {
		t.Errorf("rotating again: %s, %v", out, err)
	}

	// Rotated goes to the Team's members, and the extra recipients, once
	// each.
	if got := h.mailTo("Rotated: Contoso HR Portal"); !slices.Equal(got, []string{
		"blake@contoso.example", "dana@fabrikam.example", "oncall@contoso.example", "payroll-team@contoso.example",
	}) {
		t.Errorf("Rotated went to %v", got)
	}
	actions := h.auditActions(o.orgID)
	if !slices.Contains(actions, "rotation_binding.created") || !slices.Contains(actions, "rotation_binding.rotated") {
		t.Errorf("audit log: %v", actions)
	}
}

// TestCreateBindingAdoptsCurrentValue covers the opt-out: the vault already
// holds the selected client secret's value, so it becomes current and
// nothing is written anywhere.
func TestCreateBindingAdoptsCurrentValue(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	selected := secretID(t, o.hr, "hr-portal")
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	if b.RotationQueued || b.CurrentClientSecret == nil || *b.CurrentClientSecret.ClientSecretId != selected || len(b.SupersededClientSecrets) != 0 {
		t.Errorf("adopted binding = %+v", b)
	}
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = 'rotate_binding'`); n != 0 {
		t.Errorf("%d rotations queued", n)
	}
	o.mustRotate()
	if h.graph.PasswordsAdded(o.contoso) != 0 || len(h.keyVault.AllValues()) != 0 {
		t.Error("adopting wrote to Entra or Key Vault")
	}
	if d := o.detail(o.hr.Id); !d.AppRegistration.ClientSecrets[0].Managed || d.Bindings[0].CurrentClientSecret.KeyId != d.AppRegistration.ClientSecrets[0].KeyId {
		t.Errorf("after adopting: %+v", d.Bindings[0])
	}
}

// TestBindingRefusals covers each reason creating a binding is refused,
// each with an actionable message.
func TestBindingRefusals(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h

	// Only Team owners of the claiming Team, and Organization admins: not
	// the Team owner of another Team, either way round.
	wantError(t, o.createBinding(o.dana, o.hr, "hr-portal", api.CreateRotationBindingRequest{}), http.StatusForbidden, "forbidden")
	wantStatus(t, h.claim(o.avery, o.crm.Id, o.ops.Id), http.StatusOK)
	wantError(t, o.createBinding(o.blake, o.crm, "", api.CreateRotationBindingRequest{ClientSecretId: uuid.New()}), http.StatusForbidden, "forbidden")

	// The app registration must be claimed, and not a connection's.
	wantError(t, o.createBinding(o.avery, o.export, "export", api.CreateRotationBindingRequest{}), http.StatusConflict, "not_claimed")
	wantError(t, o.createBinding(o.avery, o.conn, "Lookout connection", api.CreateRotationBindingRequest{}), http.StatusConflict, "connection_app_registration")

	// Owned-only, and Lookout isn't an Entra owner of Fabrikam Website.
	wantStatus(t, h.claim(o.avery, o.website.Id, o.payments.Id), http.StatusOK)
	res := o.createBinding(o.blake, o.website, "website", api.CreateRotationBindingRequest{})
	wantError(t, res, http.StatusConflict, "no_write_access")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Owned-only") || !strings.Contains(msg, "owner") {
		t.Errorf("Owned-only refusal: %s", msg)
	}
	// ...but it is of Fabrikam Orders.
	wantStatus(t, h.claim(o.avery, o.fabrOrders.Id, o.payments.Id), http.StatusOK)
	wantStatus(t, o.createBinding(o.blake, o.fabrOrders, "orders", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)}), http.StatusCreated)

	// A read-only Entra tenant.
	h.registerFakeTenant(o.avery, "contoso", azure.FakeTenants[2], "Tailspin")
	h.sync(azure.FakeTenants[2].TenantID)
	mobile := *findApp(h.appRegistrations(o.avery, "contoso", "name=mobile"), "Tailspin Toys Mobile Backend")
	wantStatus(t, h.claim(o.avery, mobile.Id, o.payments.Id), http.StatusOK)
	res = o.createBinding(o.blake, mobile, "mobile", api.CreateRotationBindingRequest{})
	wantError(t, res, http.StatusConflict, "no_write_access")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "Application.Read.All") {
		t.Errorf("read-only refusal: %s", msg)
	}

	// Deleted in Entra.
	h.graph.RemoveApplication(o.contoso, o.build.ObjectId)
	h.sync(o.contoso)
	wantError(t, o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{}), http.StatusConflict, "deleted_in_entra")

	// Vault URIs Lookout won't call: nothing but https://<name>.vault.azure.net.
	for _, uri := range []string{
		"http://contoso.vault.azure.net/",
		"https://contoso.example/",
		"https://contoso.vault.azure.net.attacker.example/",
		"https://attacker.example/?x=.vault.azure.net",
		"https://contoso.vault.azure.net:8443/",
		"https://user@contoso.vault.azure.net/",
		"https://contoso.vault.azure.net/secrets/x",
		"https://169.254.169.254/",
		"https://localhost.vault.azure.net.local/",
		"https://a.vault.azure.net/",
		"https://-bad.vault.azure.net/",
		"https://two--hyphens.vault.azure.net/",
		"https://contoso.vault.azure.cn/",
	} {
		res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{VaultUri: new(uri)})
		wantError(t, res, http.StatusBadRequest, "invalid_vault_uri")
	}
	for _, name := range []string{"has_underscore", "has space", strings.Repeat("a", 128)} {
		wantError(t, o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{KeyVaultSecretName: name}),
			http.StatusBadRequest, "invalid_key_vault_secret_name")
	}
	wantError(t, o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		ExtraRecipients: &api.ExtraRecipients{"not an address"},
	}), http.StatusBadRequest, "invalid_extra_recipients")
	wantError(t, o.createBinding(o.blake, o.hr, "", api.CreateRotationBindingRequest{ClientSecretId: uuid.New()}),
		http.StatusNotFound, "client_secret_not_found")
	if n := h.keyVault.Checks(); n == 0 {
		t.Error("no request reached the Key Vault pre-check")
	}

	// A vault and Key Vault secret name pair is used once, ignoring case;
	// a client secret belongs to one binding.
	wantStatus(t, o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		KeyVaultSecretName: "shared-name", AdoptCurrentValue: new(true),
	}), http.StatusCreated)
	h.graph.RestoreApplication(o.contoso, o.build.ObjectId)
	h.sync(o.contoso)
	build := o.detail(o.build.Id).AppRegistration
	wantError(t, o.createBinding(o.blake, build, "ci", api.CreateRotationBindingRequest{KeyVaultSecretName: "SHARED-NAME"}),
		http.StatusConflict, "key_vault_secret_taken")
	hr := o.detail(o.hr.Id).AppRegistration
	wantError(t, o.createBinding(o.blake, hr, "hr-portal", api.CreateRotationBindingRequest{KeyVaultSecretName: "another-name"}),
		http.StatusConflict, "client_secret_managed")
	// The same name in another vault is fine.
	wantStatus(t, o.createBinding(o.blake, build, "ci", api.CreateRotationBindingRequest{
		VaultUri: new("https://contoso-other.vault.azure.net/"), KeyVaultSecretName: "shared-name", AdoptCurrentValue: new(true),
	}), http.StatusCreated)
}

// TestBindingHonoursLockedDefaults proves a Locked Organization default
// can't be overridden through the binding endpoint, and that the Entra
// tenant's passwordLifetime policy applies.
func TestBindingHonoursLockedDefaults(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	d := builtinDefaults()
	d.RotationThreshold = api.DaysDefault{Days: 30, Locked: true}
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)

	for _, who := range []*browser{o.blake, o.avery} {
		res := o.createBinding(who, o.hr, "hr-portal", api.CreateRotationBindingRequest{
			Overrides: &api.BindingOverrides{RotationThresholdDays: new(21)},
		})
		wantStatus(t, res, http.StatusUnprocessableEntity)
		v := decode[api.ValidationError](t, res)
		if len(v.Violations) != 1 || v.Violations[0].Field != "rotationThresholdDays" || v.Violations[0].Rule != api.Locked ||
			!strings.Contains(v.Violations[0].Message, "lock") {
			t.Errorf("violations = %+v", v.Violations)
		}
	}
	// Restating the Locked value is fine; so is an unlocked override.
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		Overrides: &api.BindingOverrides{RotationThresholdDays: new(30), HeadsUpOffsetDays: new(45)}, AdoptCurrentValue: new(true),
	})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	if b.Effective == nil || b.Effective.HeadsUpOffsetDays != 45 {
		t.Errorf("effective = %+v", b.Effective)
	}
	// Editing can't override it either.
	res = h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
		VaultUri: new(b.VaultUri), KeyVaultSecretName: b.KeyVaultSecretName, Overrides: &api.BindingOverrides{RotationThresholdDays: new(60)},
	})
	wantStatus(t, res, http.StatusUnprocessableEntity)

	// Contoso's app management policy limits client secrets to 365 days.
	res = o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{Overrides: &api.BindingOverrides{LifetimeDays: new(545)}})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if v := decode[api.ValidationError](t, res); v.Violations[0].Rule != api.LifetimePolicyCap {
		t.Errorf("violations = %+v", v.Violations)
	}
	// And the rules relating the values hold.
	res = o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{Overrides: &api.BindingOverrides{DeletionWarningOffsetDays: new(31)}})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if v := decode[api.ValidationError](t, res); v.Violations[0].Rule != api.DeletionWarningBelowThreshold {
		t.Errorf("violations = %+v", v.Violations)
	}
}

// TestBindingPrecheckFailures covers each way the Key Vault pre-check
// fails, with the fake Key Vault, and its message. A real vault says only of a
// write that the Key Vault secret is deleted
// (TestRotationIntoADeletedKeyVaultSecret).
func TestBindingPrecheckFailures(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	for _, tc := range []struct {
		problem azure.KeyVaultProblem
		code    string
		says    []string
	}{
		{azure.KeyVaultUnreachable, "key_vault_unreachable", []string{"can't reach this vault", "DNS and private endpoint line-of-sight", "a deleted vault's name no longer resolves"}},
		{azure.KeyVaultFirewall, "key_vault_firewall", []string{"vault firewall/public access blocks Lookout"}},
		{azure.KeyVaultForbidden, "key_vault_forbidden", []string{"Key Vault Secrets Officer on this vault", "Get, List and Set secret permissions"}},
		{azure.KeyVaultConnection, "key_vault_connection", []string{"Entra connection"}},
		{azure.KeyVaultWrongTenant, "key_vault_wrong_tenant", []string{"not in the app registration's Entra tenant"}},
		{azure.KeyVaultDeletedSecret, "key_vault_deleted_secret", []string{"waiting in the vault's soft-delete", "recover it or purge it", "choose another Key Vault secret name"}},
	} {
		t.Run(string(tc.problem), func(t *testing.T) {
			h.keyVault.FailVault(vault.Name, tc.problem)
			defer h.keyVault.FailVault(vault.Name, "")
			res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{})
			wantError(t, res, http.StatusBadGateway, tc.code)
			msg := decode[api.Error](t, res).Message
			for _, s := range tc.says {
				if !strings.Contains(msg, s) {
					t.Errorf("message %q doesn't say %q", msg, s)
				}
			}
			if len(o.detail(o.hr.Id).Bindings) != 0 {
				t.Error("a binding was created anyway")
			}
		})
	}
}

// TestRotationRollsBackOnKeyVaultFailure covers a Key Vault write failing:
// the new client secret is removed from Entra again, and the rotation is
// retried; after MaxFailures in a row the binding becomes failing, and
// Rotation failed goes to its recipients and every Organization admin.
func TestRotationRollsBackOnKeyVaultFailure(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		AdoptCurrentValue: new(true), ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultForbidden)
	keysInEntra := func() int {
		for _, a := range h.graph.Applications(o.contoso) {
			if a.ObjectID == o.hr.ObjectId {
				return len(a.ClientSecrets)
			}
		}
		return -1
	}
	start := keysInEntra()

	for attempt := 1; attempt <= bindings.MaxFailures; attempt++ {
		wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
		errs := h.rotateAll()
		var rerr *bindings.RotationError
		if !errors.As(errs[b.Id], &rerr) {
			t.Fatalf("attempt %d: %v, want a RotationError", attempt, errs[b.Id])
		}
		if h.graph.PasswordsAdded(o.contoso) != attempt || h.graph.PasswordsRemoved(o.contoso) != attempt || keysInEntra() != start {
			t.Fatalf("attempt %d: added %d, removed %d, %d client secrets in Entra (want %d)", attempt,
				h.graph.PasswordsAdded(o.contoso), h.graph.PasswordsRemoved(o.contoso), keysInEntra(), start)
		}
		got := o.detail(o.hr.Id).Bindings[0]
		wantState := api.Active
		if attempt == bindings.MaxFailures {
			wantState = api.Failing
		}
		if got.State != wantState || got.ConsecutiveFailures != attempt || got.LastError == nil ||
			!strings.Contains(*got.LastError, "Key Vault Secrets Officer") || !strings.Contains(*got.LastError, "removed the client secret it had just created") {
			t.Fatalf("attempt %d: %+v", attempt, got)
		}
		if *got.CurrentClientSecret.ClientSecretId != secretID(t, o.hr, "hr-portal") || len(got.SupersededClientSecrets) != 0 {
			t.Fatalf("attempt %d changed the current client secret: %+v", attempt, got)
		}
		if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets`); n != 0 {
			t.Fatalf("attempt %d left %d pending client secrets", attempt, n)
		}
	}
	// Rotation failed goes out once, when it became failing: to the Team's
	// members, the extra recipients and Organization admins.
	if got := h.mailTo("Rotation failed: Contoso HR Portal"); !slices.Equal(got, []string{
		"avery@contoso.example", "blake@contoso.example", "dana@fabrikam.example", "oncall@contoso.example",
	}) {
		t.Errorf("Rotation failed went to %v", got)
	}
	if text := h.lastText("Rotation failed: Contoso HR Portal"); !strings.Contains(text,
		"Open the Rotation binding:\n"+h.base+"/o/contoso/app-registrations/"+o.hr.Id.String()+"/bindings/"+b.Id.String()) {
		t.Errorf("Rotation failed doesn't open the binding's page:\n%s", text)
	}

	// Fixed, a forced rotation succeeds and it's active again.
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, "")
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()
	got := o.detail(o.hr.Id).Bindings[0]
	if got.State != api.Active || got.ConsecutiveFailures != 0 || got.LastError != nil || len(got.SupersededClientSecrets) != 1 {
		t.Errorf("after fixing: %+v", got)
	}
}

// TestRotationIntoADeletedKeyVaultSecret covers issue #229: the Key Vault
// secret was deleted and not purged. The pre-check can't tell, since a vault
// lists no versions of it and no error, so the rotation that creating the
// binding queues finds out. It says to recover or purge the Key Vault
// secret, and leaves no new client secret in Entra.
func TestRotationIntoADeletedKeyVaultSecret(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	const name = "deleted-client-secret"
	h.keyVault.SeedSecret(vault, name, nil)
	h.keyVault.SoftDeleteSecret(vault, name)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{KeyVaultSecretName: name})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)

	err := h.rotateAll()[b.Id]
	if _, ok := errors.AsType[*bindings.RotationError](err); !ok || azure.KeyVaultProblemOf(err) != azure.KeyVaultDeletedSecret {
		t.Fatalf("rotation = %v, want %s", err, azure.KeyVaultDeletedSecret)
	}
	got := o.binding(o.hr.Id, b.Id)
	if got.LastError == nil {
		t.Fatalf("no last error: %+v", got)
	}
	for _, s := range []string{"waiting in the vault's soft-delete", "recover it or purge it", "choose another Key Vault secret name", "removed the client secret it had just created"} {
		if !strings.Contains(*got.LastError, s) {
			t.Errorf("last error %q doesn't say %q", *got.LastError, s)
		}
	}
	if added, removed := h.graph.PasswordsAdded(o.contoso), h.graph.PasswordsRemoved(o.contoso); added != 1 || removed != 1 {
		t.Errorf("added %d client secrets and removed %d, want 1 and 1", added, removed)
	}

	// Purged, the retry succeeds.
	h.keyVault.PurgeSecret(vault, name)
	o.forceRotation(o.hr.Id, b.Id)
	o.mustRotate()
	if got := o.binding(o.hr.Id, b.Id); got.State != api.Active || got.LastError != nil || len(h.keyVault.Versions(vault, name)) != 1 {
		t.Errorf("after the purge: %+v", got)
	}
}

// TestRotationFailingNearExpiry covers the first failed rotation making a
// binding failing when its current client secret expires within 3 days.
func TestRotationFailingNearExpiry(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: "short", Lifetime: 2 * 24 * time.Hour})
	h.sync(o.contoso)
	hr := o.detail(o.hr.Id).AppRegistration
	res := o.createBinding(o.blake, hr, "short", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultUnreachable)

	// It's within the rotation threshold, so the scheduler picks it up.
	due, err := bindings.DueBindings(t.Context(), dbqOf(h))
	if err != nil || !slices.Contains(due, b.Id) {
		t.Fatalf("due = %v, %v", due, err)
	}
	if _, err := h.rotator.Rotate(t.Context(), b.Id); err == nil {
		t.Fatal("the rotation succeeded")
	}
	got := o.detail(o.hr.Id).Bindings[0]
	if got.State != api.Failing || got.FailingSince == nil || got.ConsecutiveFailures != 1 {
		t.Errorf("after one failure near expiry: %+v", got)
	}
	// A failing binding isn't retried for an hour, unless someone asks.
	if due, _ := bindings.DueBindings(t.Context(), dbqOf(h)); slices.Contains(due, b.Id) {
		t.Error("a failing binding is retried at once")
	}
	wantStatus(t, h.call(o.avery, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	if due, _ := bindings.DueBindings(t.Context(), dbqOf(h)); !slices.Contains(due, b.Id) {
		t.Error("a forced rotation of a failing binding isn't due")
	}
}

// TestRotationIsIdempotent proves two workers, or a retried job, never
// rotate the same binding twice: the second waits for, or sees, the first's
// lease, and then finds nothing due.
func TestRotationIsIdempotent(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)

	// The first rotation stops inside its Key Vault write until the
	// second has run to the end.
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h.keyVault.SetOnSet(func(azure.VaultURI, string) {
		once.Do(func() { close(entered) })
		<-release
	})
	var wg sync.WaitGroup
	outcomes := make([]bindings.Outcome, 2)
	errs := make([]error, 2)
	wg.Go(func() { outcomes[0], errs[0] = h.rotator.Rotate(context.WithoutCancel(t.Context()), b.Id) })
	<-entered
	outcomes[1], errs[1] = h.rotator.Rotate(t.Context(), b.Id)
	close(release)
	wg.Wait()
	h.keyVault.SetOnSet(nil)

	if outcomes[0] != bindings.OutcomeRotated || outcomes[1] != bindings.OutcomeSkipped || errs[0] != nil || errs[1] != nil {
		t.Fatalf("outcomes %v, errors %v", outcomes, errs)
	}
	// A retried job afterwards finds nothing due.
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeSkipped || err != nil {
		t.Errorf("retried job: %s, %v", out, err)
	}
	if n := h.graph.PasswordsAdded(o.contoso); n != 1 {
		t.Errorf("addPassword called %d times, want 1", n)
	}
	if n := len(h.keyVault.Versions(vaultURI(t, testVault), b.KeyVaultSecretName)); n != 1 {
		t.Errorf("%d Key Vault writes, want 1", n)
	}
	got := o.detail(o.hr.Id).Bindings[0]
	if len(got.SupersededClientSecrets) != 1 || got.RotationQueued {
		t.Errorf("after both: %+v", got)
	}
}

// TestRotationRecoversInterruptedRotation covers a rotation interrupted
// after Entra created its client secret: the next successful rotation
// tracks that client secret as superseded, so it's never left unmanaged.
func TestRotationRecoversInterruptedRotation(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	orphan := uuid.New()
	h.exec(`INSERT INTO rotation_pending_client_secrets (binding_id, app_registration_id, key_id, end_at) VALUES ($1, $2, $3, now() + interval '1 day')`,
		b.Id, o.hr.Id, orphan)

	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()
	got := o.detail(o.hr.Id).Bindings[0]
	var superseded []uuid.UUID
	for _, s := range got.SupersededClientSecrets {
		superseded = append(superseded, s.KeyId)
	}
	if !slices.Contains(superseded, orphan) || len(superseded) != 2 {
		t.Errorf("superseded = %v, want the selected client secret and %s", superseded, orphan)
	}
	if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets`); n != 0 {
		t.Errorf("%d pending client secrets left", n)
	}
}

// TestClientSecretValuesNeverLeak runs rotations, one that succeeds and one
// whose Key Vault write fails, through a real River client as the worker
// does, then captures every row of every table (River's jobs, with their
// arguments, metadata and errors, included), every log line, River's own
// included, and every HTTP response and email, and checks that no
// generated client secret value appears in any of them.
func TestClientSecretValuesNeverLeak(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	var bodies []string
	keep := func(res *response) *response { bodies = append(bodies, string(res.Body)); return res }

	// The worker's River client, logging through Lookout's logger to a
	// buffer of its own.
	riverLogs := &lockedBuffer{}
	workers := river.NewWorkers()
	river.AddWorker(workers, &bindings.RotateWorker{Rotator: h.rotator})
	river.AddWorker(workers, &notify.Worker{Deliverer: h.deliverer})
	worker, err := river.NewClient(riverpgxv5.New(h.pool), &river.Config{
		Logger:            logging.New(riverLogs, slog.LevelDebug),
		Queues:            map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 2}, bindings.QueueRotations: {MaxWorkers: 2}},
		Workers:           workers,
		FetchCooldown:     20 * time.Millisecond,
		FetchPollInterval: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
			defer cancel()
			if err := worker.Stop(ctx); err != nil {
				t.Errorf("stop River: %v", err)
			}
		}
	}
	t.Cleanup(stop)
	waitFor := func(what, query string, args ...any) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); h.count(query, args...) == 0; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}

	// Creating the binding queues its first rotation, which River runs.
	res := keep(o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{}))
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	waitFor("the first rotation", `SELECT count(*) FROM river_job WHERE kind = 'rotate_binding' AND state = 'completed'`)
	keep(h.get(o.blake.Client, appPath(o.hr.Id)))
	keep(h.get(o.blake.Client, bindingPath(o.hr.Id, b.Id)))

	// A forced rotation whose Key Vault write fails: River records its
	// error on the job, and retries it later.
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultFailed)
	keep(h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil))
	waitFor("the failed rotation's error on its job",
		`SELECT count(*) FROM river_job WHERE kind = 'rotate_binding' AND jsonb_array_length(to_jsonb(errors)) > 0`)
	stop()
	keep(h.get(o.avery.Client, appPath(o.hr.Id)))
	wantStatus(t, keep(h.get(o.avery.Client, bindingPath(o.hr.Id, b.Id))), http.StatusOK)
	keep(h.get(o.avery.Client, "/api/v1/orgs/contoso/audit"))
	keep(h.get(o.avery.Client, "/api/v1/orgs/contoso/app-registrations"))
	h.deliverAll()
	for _, s := range h.mail.Sent() {
		bodies = append(bodies, s.Message.Subject, s.Message.Text, s.Message.HTML)
	}

	values := h.keyVault.AllValues()
	if len(values) != 2 {
		t.Fatalf("%d values given to Key Vault, want 2: one written, one whose write failed", len(values))
	}
	for _, v := range values {
		if len(v.Reveal()) < 20 {
			t.Fatalf("a generated value is too short to search for: %d characters", len(v.Reveal()))
		}
	}

	// Every row of every table, River's included.
	var dump string
	err = h.pool.QueryRow(t.Context(), `
		SELECT string_agg(t.rows, E'\n') FROM (
			SELECT (xpath('/row/c/text()', query_to_xml(format('SELECT jsonb_agg(x)::text AS c FROM %I.%I x', table_schema, table_name), false, true, '')))[1]::text AS rows
			FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
		) t`).Scan(&dump)
	if err != nil {
		t.Fatal(err)
	}
	var jobs string
	if err := h.pool.QueryRow(t.Context(), `SELECT jsonb_agg(jsonb_build_object('args', args, 'metadata', metadata, 'errors', errors))::text
		FROM river_job WHERE kind = 'rotate_binding'`).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(dump, b.Id.String()) || !strings.Contains(jobs, b.Id.String()) || !strings.Contains(jobs, "couldn't write the new client secret to Key Vault") {
		t.Fatalf("the dump doesn't hold the binding, or its jobs and their errors: it isn't reading every table\n%s", jobs)
	}
	logs := h.logs.String()
	if !strings.Contains(logs, "rotated a client secret") || !strings.Contains(logs, "a rotation failed") {
		t.Fatal("the captured logs don't hold both rotations: they aren't the rotator's")
	}
	if !strings.Contains(riverLogs.String(), "rotate_binding") {
		t.Fatalf("River's captured logs don't mention the rotation jobs:\n%s", riverLogs.String())
	}
	for i, v := range values {
		for what, text := range map[string]string{
			"the database": dump, "River's jobs": jobs, "Lookout's logs": logs, "River's logs": riverLogs.String(),
			"the HTTP responses and emails": strings.Join(bodies, "\n"),
		} {
			if strings.Contains(text, v.Reveal()) {
				t.Errorf("value %d appears in %s", i, what)
			}
		}
	}
}

// TestGetBinding covers reading one Rotation binding: every member of the
// Organization reads it, with its Note, as its app registration lists it,
// and only through that app registration.
func TestGetBinding(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{Note: new("Read by the payroll job")})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	// Another on the same app registration's Team, so one is picked out.
	res = o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	other := decode[api.RotationBinding](t, res)
	if err := o.rotateNow(b.Id); err != nil {
		t.Fatal(err)
	}

	read := func(who string, br *browser) {
		t.Helper()
		res := h.get(br.Client, appPath(o.hr.Id))
		wantStatus(t, res, http.StatusOK)
		listed := decode[api.AppRegistrationDetail](t, res).Bindings
		res = h.get(br.Client, bindingPath(o.hr.Id, b.Id))
		wantStatus(t, res, http.StatusOK)
		got := decode[api.RotationBinding](t, res)
		if len(listed) != 1 || !reflect.DeepEqual(got, listed[0]) {
			t.Errorf("%s reads %+v, and it's listed as %+v", who, got, listed)
		}
		if got.Id != b.Id || got.Note.Body != "Read by the payroll job" || got.CurrentClientSecret == nil || len(got.SupersededClientSecrets) != 1 {
			t.Errorf("%s reads %+v", who, got)
		}
	}
	read("an Organization admin", o.avery)
	read("a Team owner", o.blake)
	read("a member on another Team", o.dana)
	o.addDana()
	read("a Team member", o.dana)

	// Only through its own app registration, and only if there is one.
	wantError(t, h.get(o.avery.Client, bindingPath(o.build.Id, b.Id)), http.StatusNotFound, "binding_not_found")
	wantError(t, h.get(o.avery.Client, bindingPath(o.hr.Id, other.Id)), http.StatusNotFound, "binding_not_found")
	wantError(t, h.get(o.avery.Client, bindingPath(o.hr.Id, uuid.New())), http.StatusNotFound, "binding_not_found")
	wantError(t, h.get(o.avery.Client, bindingPath(uuid.New(), b.Id)), http.StatusNotFound, "not_found")
	wantError(t, h.get(o.avery.Client, bindingsPath(o.hr.Id)+"/not-an-id"), http.StatusBadRequest, "bad_request")

	// Releasing the app registration deletes it.
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
	wantError(t, h.get(o.avery.Client, bindingPath(o.hr.Id, b.Id)), http.StatusNotFound, "binding_not_found")
}

// TestForcedRotation covers who may force a rotation.
func TestForcedRotation(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	path := bindingPath(o.hr.Id, b.Id) + "/rotate"

	// A Team member who isn't a Team owner can't; nor a stranger.
	wantError(t, h.call(o.dana, http.MethodPost, path, nil), http.StatusForbidden, "forbidden")
	wantError(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, uuid.New())+"/rotate", nil), http.StatusNotFound, "binding_not_found")
	wantError(t, h.call(o.blake, http.MethodPost, bindingPath(o.build.Id, b.Id)+"/rotate", nil), http.StatusNotFound, "binding_not_found")
	for _, who := range []*browser{o.blake, o.avery} {
		res := h.call(who, http.MethodPost, path, nil)
		wantStatus(t, res, http.StatusAccepted)
		if !decode[api.RotationBinding](t, res).RotationQueued {
			t.Error("forcing didn't queue a rotation")
		}
	}
	// It's one job, however often it's asked for.
	if n := h.count(`SELECT count(*) FROM river_job WHERE kind = 'rotate_binding'`); n != 1 {
		t.Errorf("%d rotation jobs queued, want 1", n)
	}
	o.mustRotate()
	if n := h.graph.PasswordsAdded(o.contoso); n != 1 {
		t.Errorf("%d rotations", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'rotation_binding.rotation_forced'`); n != 2 {
		t.Errorf("%d forced rotations audited, want 2", n)
	}
}

// TestRotatedSaysWhenTheSupersededExpires: the Rotated event says when the
// client secret it replaced expires, and whether it already had.
func TestRotatedSaysWhenTheSupersededExpires(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	for _, tc := range []struct {
		name    string
		in      time.Duration
		expired bool
	}{{"works on", 20 * 24 * time.Hour, false}, {"expired", -time.Hour, true}} {
		end := nowMicro().Add(tc.in)
		h.exec(`UPDATE binding_client_secrets SET end_at = $2 WHERE binding_id = $1 AND role = 'current'`, b.Id, end)
		wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
		o.mustRotate()
		var raw []byte
		if err := h.pool.QueryRow(t.Context(), `SELECT data FROM notification_events WHERE kind = $1 ORDER BY created_at DESC, id DESC LIMIT 1`,
			string(notify.KindRotated)).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var d notify.RotatedData
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		if d.SupersededKeyID == "" || d.SupersededExpiresAt == nil || !d.SupersededExpiresAt.Equal(end) || d.SupersededExpired != tc.expired {
			t.Errorf("%s: %+v, want superseded at %s, expired %v", tc.name, d, end, tc.expired)
		}
	}
}

// TestUpdateBinding covers editing a binding, and moving it to another
// vault, which pre-checks the vault and rotates into it.
func TestUpdateBinding(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)

	update := api.UpdateRotationBindingRequest{
		VaultUri: new(b.VaultUri), KeyVaultSecretName: b.KeyVaultSecretName,
		Overrides:       &api.BindingOverrides{RotationThresholdDays: new(21), DeletionWarningOffsetDays: new(10)},
		ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	}
	wantError(t, h.call(o.dana, http.MethodPut, bindingPath(o.hr.Id, b.Id), update), http.StatusForbidden, "forbidden")
	res = h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), update)
	wantStatus(t, res, http.StatusOK)
	got := decode[api.RotationBinding](t, res)
	if got.Effective.RotationThresholdDays != 21 || got.RotationQueued || len(got.ExtraRecipients) != 1 {
		t.Errorf("updated = %+v", got)
	}

	// Moving it pre-checks the new vault...
	other := "https://contoso-other.vault.azure.net/"
	h.keyVault.FailVault("contoso-other", azure.KeyVaultFirewall)
	update.VaultUri = &other
	wantError(t, h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), update), http.StatusBadGateway, "key_vault_firewall")
	h.keyVault.FailVault("contoso-other", "")
	// ...and rotates into it.
	res = h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), update)
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.RotationBinding](t, res); got.VaultUri != other || !got.RotationQueued {
		t.Errorf("moved = %+v", got)
	}
	o.mustRotate()
	if n := len(h.keyVault.Versions(vaultURI(t, other), b.KeyVaultSecretName)); n != 1 {
		t.Errorf("%d versions in the new vault", n)
	}
	wantError(t, h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, uuid.New()), update), http.StatusNotFound, "binding_not_found")
}

// TestBindingNotes covers Notes on bindings: Team members can edit them.
func TestBindingNotes(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	path := bindingPath(o.hr.Id, b.Id) + "/note"

	// Dana, the Team owner of another Team, may not; as a Team member of
	// Payments, she may.
	wantError(t, h.call(o.dana, http.MethodPut, path, api.SetNoteRequest{Body: "Hijacked", Version: 0}), http.StatusForbidden, "forbidden")
	o.addDana()
	res = h.call(o.dana, http.MethodPut, path, api.SetNoteRequest{Body: "Rotated into **prod**.", Version: 0})
	wantStatus(t, res, http.StatusOK)
	if n := decode[api.Note](t, res); n.Version != 1 || n.UpdatedBy == nil {
		t.Errorf("note = %+v", n)
	}
	wantError(t, h.call(o.blake, http.MethodPut, path, api.SetNoteRequest{Body: "Stale", Version: 0}), http.StatusConflict, "note_changed")
	wantError(t, h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, uuid.New())+"/note", api.SetNoteRequest{Body: "x", Version: 0}),
		http.StatusNotFound, "not_found")

	d := o.detail(o.hr.Id)
	if d.Bindings[0].Note.Body != "Rotated into **prod**." || d.Note.Version != 0 || len(d.ClientSecretNotes) != 0 {
		t.Errorf("detail: binding note %+v, app note %+v, client secret notes %+v", d.Bindings[0].Note, d.Note, d.ClientSecretNotes)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'note.edited' AND target_type = 'rotation_binding' AND target_id = $1`,
		b.Id.String()); n != 1 {
		t.Errorf("%d binding Note edits audited", n)
	}
}

// TestAppRegistrationDefault covers the template that pre-fills new
// bindings.
func TestAppRegistrationDefault(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	o.addDana()
	h := o.h
	path := appPath(o.hr.Id) + "/rotation-default"
	set := api.SetAppRegistrationDefaultRequest{
		VaultUri:        new("https://Contoso-Payments.vault.azure.net"),
		Overrides:       &api.BindingOverrides{LifetimeDays: new(90), RotationThresholdDays: new(14), HeadsUpOffsetDays: new(20), DeletionWarningOffsetDays: new(7)},
		ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	}
	wantError(t, h.call(o.dana, http.MethodPut, path, set), http.StatusForbidden, "forbidden")
	res := h.call(o.blake, http.MethodPut, path, set)
	wantStatus(t, res, http.StatusOK)
	got := decode[api.AppRegistrationDefault](t, res)
	if got.VaultUri == nil || *got.VaultUri != testVault || *got.Overrides.LifetimeDays != 90 || got.UpdatedAt == nil {
		t.Errorf("default = %+v", got)
	}
	if d := o.detail(o.hr.Id); d.AppRegistrationDefault.VaultUri == nil || !d.CanManageBindings {
		t.Errorf("detail = %+v", d.AppRegistrationDefault)
	}
	if d := h.appRegistration(o.dana, "contoso", o.hr.Id); d.CanManageBindings {
		t.Error("a Team member may manage bindings")
	}

	bad := set
	bad.VaultUri = new("https://attacker.example/")
	wantError(t, h.call(o.blake, http.MethodPut, path, bad), http.StatusBadRequest, "invalid_vault_uri")
	bad = set
	bad.Overrides = &api.BindingOverrides{RotationThresholdDays: new(200)}
	wantStatus(t, h.call(o.blake, http.MethodPut, path, bad), http.StatusUnprocessableEntity)
	wantError(t, h.call(o.avery, http.MethodPut, appPath(o.export.Id)+"/rotation-default", set), http.StatusConflict, "not_claimed")

	// Empty clears it.
	res = h.call(o.blake, http.MethodPut, path, api.SetAppRegistrationDefaultRequest{})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.AppRegistrationDefault](t, res); got.VaultUri != nil || got.UpdatedAt != nil {
		t.Errorf("cleared default = %+v", got)
	}
	if n := h.count(`SELECT count(*) FROM app_registration_rotation_defaults`); n != 0 {
		t.Errorf("%d defaults left", n)
	}
}

// TestLockingClearsOverrides covers an Organization admin locking a
// default that Rotation bindings and app registration defaults override:
// Lookout keeps no override of a Locked default, so the overrides go, an
// app registration default left setting nothing goes, everything else
// stays, and unlocking it again restores nothing.
func TestLockingClearsOverrides(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		Overrides: &api.BindingOverrides{RotationThresholdDays: new(21), HeadsUpOffsetDays: new(45)}, AdoptCurrentValue: new(true),
	})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	hrDefault := api.SetAppRegistrationDefaultRequest{
		VaultUri:        new(testVault),
		Overrides:       &api.BindingOverrides{RotationThresholdDays: new(21), DeletionWarningOffsetDays: new(10)},
		ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	}
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.hr.Id)+"/rotation-default", hrDefault), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.build.Id)+"/rotation-default", api.SetAppRegistrationDefaultRequest{
		Overrides: &api.BindingOverrides{RotationThresholdDays: new(21)},
	}), http.StatusOK)

	d := builtinDefaults()
	d.RotationThreshold = api.DaysDefault{Days: 30, Locked: true}
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)

	detail := o.detail(o.hr.Id)
	got := detail.Bindings[0]
	if got.Id != b.Id || got.Overrides.RotationThresholdDays != nil || got.Overrides.HeadsUpOffsetDays == nil || *got.Overrides.HeadsUpOffsetDays != 45 {
		t.Errorf("binding overrides = %+v", got.Overrides)
	}
	if got.Effective == nil || got.Effective.RotationThresholdDays != 30 || got.Effective.HeadsUpOffsetDays != 45 || got.InvalidReason != nil {
		t.Errorf("binding effective = %+v, invalid = %v", got.Effective, got.InvalidReason)
	}
	ad := detail.AppRegistrationDefault
	if ad.Overrides.RotationThresholdDays != nil || ad.Overrides.DeletionWarningOffsetDays == nil || *ad.Overrides.DeletionWarningOffsetDays != 10 ||
		ad.VaultUri == nil || *ad.VaultUri != testVault || len(ad.ExtraRecipients) != 1 {
		t.Errorf("HR Portal's app registration default = %+v", ad)
	}
	if ad := o.detail(o.build.Id).AppRegistrationDefault; ad.UpdatedAt != nil || ad.Overrides.RotationThresholdDays != nil {
		t.Errorf("Build Pipeline's app registration default, which set only the threshold, = %+v", ad)
	}
	// The audit entry lists each one cleared, with its old value...
	want := fmt.Sprintf(`[
		{"kind": "app_registration_default", "id": %[1]q, "appRegistrationId": %[1]q, "appRegistration": "Contoso Build Pipeline", "field": "rotationThresholdDays", "old": 21},
		{"kind": "rotation_binding", "id": %[2]q, "appRegistrationId": %[3]q, "appRegistration": "Contoso HR Portal", "keyVaultSecretName": "contoso-hr-portal-client-secret", "field": "rotationThresholdDays", "old": 21},
		{"kind": "app_registration_default", "id": %[3]q, "appRegistrationId": %[3]q, "appRegistration": "Contoso HR Portal", "field": "rotationThresholdDays", "old": 21}
	]`, o.build.Id, b.Id, o.hr.Id)
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization_defaults.changed'
		AND details->'clearedOverrides' = $1::jsonb`, want); n != 1 {
		var got string
		_ = h.pool.QueryRow(t.Context(), `SELECT details->>'clearedOverrides' FROM audit_entries WHERE action = 'organization_defaults.changed'`).Scan(&got)
		t.Errorf("%d audit entries list the cleared overrides: %s", n, got)
	}
	// ...and each app registration gets an entry of its own, which its
	// Team's Activity shows.
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.overrides_cleared'
		AND acting_role = 'organization_admin' AND team_id = $1 AND app_registration_id = $2
		AND jsonb_array_length(details->'cleared') = 2`, o.payments.Id, o.hr.Id); n != 1 {
		t.Errorf("%d entries for HR Portal's cleared overrides", n)
	}
	res = h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/activity")
	wantStatus(t, res, http.StatusOK)
	var cleared []uuid.UUID
	for _, e := range decode[api.AuditPage](t, res).Entries {
		if e.Action == "app_registration.overrides_cleared" && e.AppRegistrationId != nil {
			cleared = append(cleared, *e.AppRegistrationId)
		}
	}
	if len(cleared) != 2 || !slices.Contains(cleared, o.hr.Id) || !slices.Contains(cleared, o.build.Id) {
		t.Errorf("the Team's Activity shows cleared overrides on %v", cleared)
	}

	// Unlocking it again restores nothing: they take the default.
	d.RotationThreshold.Locked = false
	d.RotationThreshold.Days = 25
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)
	if got := o.detail(o.hr.Id).Bindings[0]; got.Overrides.RotationThresholdDays != nil || got.Effective == nil || got.Effective.RotationThresholdDays != 25 {
		t.Errorf("after unlocking, binding = %+v, effective %+v", got.Overrides, got.Effective)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization_defaults.changed' AND details ? 'clearedOverrides'`); n != 1 {
		t.Errorf("%d audit entries record cleared overrides, want only the locking one", n)
	}
}

// TestMigrationClearsLockedOverrides plants the overrides of a Locked
// default that Lookout kept before locking cleared them, and applies
// migration 00029 again: it clears them, and deletes an app registration
// default left setting nothing, but keeps the rest.
func TestMigrationClearsLockedOverrides(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		Overrides: &api.BindingOverrides{HeadsUpOffsetDays: new(45)}, AdoptCurrentValue: new(true),
	}), http.StatusCreated)
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.hr.Id)+"/rotation-default", api.SetAppRegistrationDefaultRequest{
		VaultUri: new(testVault),
	}), http.StatusOK)
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.build.Id)+"/rotation-default", api.SetAppRegistrationDefaultRequest{
		Overrides: &api.BindingOverrides{DeletionWarningOffsetDays: new(10)},
	}), http.StatusOK)
	d := builtinDefaults()
	d.RotationThreshold = api.DaysDefault{Days: 30, Locked: true}
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)

	h.migrateTo(28)
	h.exec(`UPDATE rotation_bindings SET rotation_threshold_days = 21`)
	h.exec(`UPDATE app_registration_rotation_defaults SET rotation_threshold_days = 21`)
	h.exec(`INSERT INTO app_registration_rotation_defaults (app_registration_id, organization_id, rotation_threshold_days)
		SELECT id, organization_id, 21 FROM app_registrations WHERE id = $1`, o.export.Id)
	h.migrateToLatest()

	// It audits them, as the system: one entry for the Organization, and
	// one for each app registration, in its Team's Activity.
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'organization_defaults.overrides_cleared'
		AND acting_role = 'system' AND actor_account_id IS NULL AND jsonb_array_length(details->'clearedOverrides') = 4
		AND details->'clearedOverrides' @> '[{"kind": "rotation_binding", "keyVaultSecretName": "contoso-hr-portal-client-secret", "field": "rotationThresholdDays", "old": 21}]'`); n != 1 {
		t.Errorf("%d Organization entries for the cleared overrides", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.overrides_cleared'
		AND acting_role = 'system' AND team_id = $1 AND app_registration_id = $2 AND jsonb_array_length(details->'cleared') = 2`,
		o.payments.Id, o.hr.Id); n != 1 {
		t.Errorf("%d entries for HR Portal", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.overrides_cleared'`); n != 3 {
		t.Errorf("%d app registration entries, want one for each of HR Portal, Build Pipeline and the unclaimed one", n)
	}

	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE rotation_threshold_days IS NULL AND heads_up_offset_days = 45`); n != 1 {
		t.Errorf("%d bindings had only the Locked override cleared", n)
	}
	if n := h.count(`SELECT count(*) FROM app_registration_rotation_defaults WHERE rotation_threshold_days IS NOT NULL`); n != 0 {
		t.Errorf("%d app registration defaults still override the Locked default", n)
	}
	if n := h.count(`SELECT count(*) FROM app_registration_rotation_defaults WHERE app_registration_id = ANY($1)`,
		[]uuid.UUID{o.hr.Id, o.build.Id}); n != 2 {
		t.Errorf("%d of the app registration defaults that set something else are left, want 2", n)
	}
	if n := h.count(`SELECT count(*) FROM app_registration_rotation_defaults WHERE app_registration_id = $1`, o.export.Id); n != 0 {
		t.Error("the app registration default that set only the Locked value is left")
	}
}

// TestListRotationOverrides covers the list the Defaults page shows of
// what a Lock would clear: Organization admins only.
func TestListRotationOverrides(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		Overrides: &api.BindingOverrides{RotationThresholdDays: new(21), HeadsUpOffsetDays: new(45)}, AdoptCurrentValue: new(true),
	}), http.StatusCreated)
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.hr.Id)+"/rotation-default", api.SetAppRegistrationDefaultRequest{
		VaultUri: new(testVault), Overrides: &api.BindingOverrides{LifetimeDays: new(90)},
	}), http.StatusOK)

	path := "/api/v1/orgs/contoso/defaults/overrides"
	wantError(t, h.get(o.blake.Client, path), http.StatusForbidden, "organization_admin_required")
	res := h.get(o.avery.Client, path)
	wantStatus(t, res, http.StatusOK)
	got := decode[api.RotationOverrides](t, res).Overrides
	var lines []string
	for _, x := range got {
		name := ""
		if x.KeyVaultSecretName != nil {
			name = *x.KeyVaultSecretName
		}
		lines = append(lines, fmt.Sprintf("%s %s %s %s %d", x.AppRegistration, x.Kind, name, x.Field, x.Days))
	}
	want := []string{
		"Contoso HR Portal rotation_binding contoso-hr-portal-client-secret rotationThresholdDays 21",
		"Contoso HR Portal rotation_binding contoso-hr-portal-client-secret headsUpOffsetDays 45",
		"Contoso HR Portal app_registration_default  lifetimeDays 90",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("overrides = %q, want %q", lines, want)
	}
}

// TestSavingWhileLocked covers saving a Rotation binding or app
// registration default while a default it once overrode is Locked: the
// other values save, restating the Locked value is accepted but not kept,
// and only a different value is refused.
func TestSavingWhileLocked(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	path := appPath(o.hr.Id) + "/rotation-default"
	wantStatus(t, h.call(o.blake, http.MethodPut, path, api.SetAppRegistrationDefaultRequest{
		Overrides: &api.BindingOverrides{RotationThresholdDays: new(21)},
	}), http.StatusOK)
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		Overrides: &api.BindingOverrides{RotationThresholdDays: new(21)}, AdoptCurrentValue: new(true),
	})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	d := builtinDefaults()
	d.RotationThreshold = api.DaysDefault{Days: 30, Locked: true}
	wantStatus(t, h.setDefaults(o.avery, "contoso", d), http.StatusOK)

	// The vault URI and extra recipients save, without the Locked value...
	res = h.call(o.blake, http.MethodPut, path, api.SetAppRegistrationDefaultRequest{
		VaultUri: new(testVault), ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.AppRegistrationDefault](t, res); got.VaultUri == nil || len(got.ExtraRecipients) != 1 {
		t.Errorf("default = %+v", got)
	}
	// ...or restating it, which isn't kept.
	res = h.call(o.blake, http.MethodPut, path, api.SetAppRegistrationDefaultRequest{
		VaultUri: new(testVault), Overrides: &api.BindingOverrides{RotationThresholdDays: new(30), HeadsUpOffsetDays: new(45)},
	})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.AppRegistrationDefault](t, res); got.Overrides.RotationThresholdDays != nil || got.Overrides.HeadsUpOffsetDays == nil {
		t.Errorf("default overrides = %+v", got.Overrides)
	}
	// Restating only the Locked value leaves nothing to keep.
	wantStatus(t, h.call(o.blake, http.MethodPut, path, api.SetAppRegistrationDefaultRequest{
		Overrides: &api.BindingOverrides{RotationThresholdDays: new(30)},
	}), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM app_registration_rotation_defaults`); n != 0 {
		t.Errorf("%d app registration defaults left", n)
	}
	// A different value is refused.
	res = h.call(o.blake, http.MethodPut, path, api.SetAppRegistrationDefaultRequest{
		VaultUri: new(testVault), Overrides: &api.BindingOverrides{RotationThresholdDays: new(21)},
	})
	wantStatus(t, res, http.StatusUnprocessableEntity)
	if v := decode[api.ValidationError](t, res); len(v.Violations) != 1 || v.Violations[0].Rule != api.Locked {
		t.Errorf("violations = %+v", v.Violations)
	}

	// The binding's extra recipients save too, restating the Locked value.
	res = h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
		VaultUri: new(b.VaultUri), KeyVaultSecretName: b.KeyVaultSecretName,
		Overrides:       &api.BindingOverrides{RotationThresholdDays: new(30)},
		ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	})
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.RotationBinding](t, res); got.Overrides.RotationThresholdDays != nil || len(got.ExtraRecipients) != 1 ||
		got.Effective == nil || got.Effective.RotationThresholdDays != 30 {
		t.Errorf("binding = %+v", got)
	}
}

// TestReleaseDeletesBindings covers releasing an app registration: its
// bindings, the client secrets they tracked, their Notes and its default
// go, and nothing changes in Entra or Key Vault.
func TestReleaseDeletesBindings(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{Note: new("note")})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	o.mustRotate()
	wantStatus(t, h.call(o.blake, http.MethodPut, appPath(o.hr.Id)+"/rotation-default",
		api.SetAppRegistrationDefaultRequest{VaultUri: new(testVault)}), http.StatusOK)
	wantStatus(t, h.setNote(o.blake, "contoso", o.hr.Id, nil, "App note", 0), http.StatusOK)
	added, removed := h.graph.PasswordsAdded(o.contoso), h.graph.PasswordsRemoved(o.contoso)
	writes := len(h.keyVault.AllValues())

	res = h.release(o.blake, o.hr.Id)
	wantStatus(t, res, http.StatusOK)
	got := decode[api.ReleaseResult](t, res)
	if len(got.DeletedBindings) != 1 || got.DeletedBindings[0].Id != b.Id || got.DeletedBindings[0].VaultUri != testVault ||
		got.DeletedBindings[0].KeyVaultSecretName != b.KeyVaultSecretName {
		t.Errorf("deleted bindings = %+v", got.DeletedBindings)
	}
	d := got.AppRegistration
	if len(d.Bindings) != 0 || d.AppRegistrationDefault.VaultUri != nil || d.Note.Body != "App note" || len(d.AppRegistration.ClientSecrets) != 2 {
		t.Errorf("after release: %+v", d)
	}
	for _, s := range d.AppRegistration.ClientSecrets {
		if s.Managed {
			t.Errorf("client secret %s is still managed", s.KeyId)
		}
	}
	for table, n := range map[string]int{
		"rotation_bindings":                  h.count(`SELECT count(*) FROM rotation_bindings`),
		"binding_client_secrets":             h.count(`SELECT count(*) FROM binding_client_secrets`),
		"notes on bindings":                  h.count(`SELECT count(*) FROM notes WHERE binding_id IS NOT NULL`),
		"app_registration_rotation_defaults": h.count(`SELECT count(*) FROM app_registration_rotation_defaults`),
	} {
		if n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
	if h.graph.PasswordsAdded(o.contoso) != added || h.graph.PasswordsRemoved(o.contoso) != removed || len(h.keyVault.AllValues()) != writes {
		t.Error("releasing changed Entra or Key Vault")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'app_registration.released'
		AND details->'bindingsDeleted'->0->>'id' = $1`, b.Id.String()); n != 1 {
		t.Error("the release's audit entry doesn't name the binding")
	}
	// A rotation queued before the release finds nothing to do.
	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeSkipped || err != nil {
		t.Errorf("rotating a released binding: %s, %v", out, err)
	}
}

// TestMasterListManagedClientSecrets covers what a binding makes managed:
// a client secret is managed while it's a binding's current or superseded
// one, and an app registration has unmanaged client secrets while any
// active one isn't.
func TestMasterListManagedClientSecrets(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	ml := o.masterListOrg
	const (
		payroll = "contoso/Contoso Payroll API"
		hr      = "contoso/Contoso HR Portal"
		build   = "contoso/Contoso Build Pipeline"
		crm     = "contoso/Contoso Legacy CRM"
	)
	has := func() []string { return sorted(ml.names(t, "hasUnmanagedClientSecrets=true")) }
	hasNot := func() []string { return sorted(ml.names(t, "hasUnmanagedClientSecrets=false")) }
	if got := hasNot(); !slices.Equal(got, []string{crm}) {
		t.Fatalf("before any binding, without unmanaged client secrets: %v", got)
	}

	// HR Portal's one client secret, bound: it has none unmanaged.
	wantStatus(t, o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)}), http.StatusCreated)
	// Build Pipeline has two; binding one leaves the other unmanaged.
	wantStatus(t, o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)}), http.StatusCreated)
	// Payroll's unexpired client secret, bound: its other has expired, so
	// it has no active unmanaged one.
	wantStatus(t, h.claim(o.avery, o.payroll.Id, o.payments.Id), http.StatusOK)
	wantStatus(t, o.createBinding(o.blake, o.payroll, "payroll-prod", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)}), http.StatusCreated)

	if got := hasNot(); !slices.Equal(got, sorted([]string{crm, hr, payroll})) {
		t.Errorf("without unmanaged client secrets: %v", got)
	}
	if got := has(); slices.Contains(got, hr) || slices.Contains(got, payroll) || !slices.Contains(got, build) {
		t.Errorf("with unmanaged client secrets: %v", got)
	}
	for _, a := range h.appRegistrations(o.blake, "contoso", "name=contoso") {
		for _, s := range a.ClientSecrets {
			want := (ml.label(a) == hr) || (ml.label(a) == build && *s.DisplayName == "ci") || (ml.label(a) == payroll && *s.DisplayName == "payroll-prod")
			if s.Managed != want {
				t.Errorf("%s/%s: managed %v, want %v", ml.label(a), *s.DisplayName, s.Managed, want)
			}
		}
	}

	// Rotating Build Pipeline's: the new one is managed, the old one too,
	// as superseded, and ci-next still isn't.
	b := o.detail(o.build.Id).Bindings[0]
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.build.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()
	var managed, unmanaged int
	for _, s := range o.detail(o.build.Id).AppRegistration.ClientSecrets {
		if s.Managed {
			managed++
		} else {
			unmanaged++
		}
	}
	if managed != 2 || unmanaged != 1 || !slices.Contains(has(), build) {
		t.Errorf("Build Pipeline after rotating: %d managed, %d unmanaged", managed, unmanaged)
	}
}

// TestMasterListManagement covers an app registration's status as a Team
// binds its client secrets: claimed with any working client secret
// unbound, it's Partially managed, and says how many; with each bound, or
// expired (D7), it's Managed. The management filter, the detail and the
// summary say the same.
func TestMasterListManagement(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	ml := o.masterListOrg
	const (
		payroll = "contoso/Contoso Payroll API"
		hr      = "contoso/Contoso HR Portal"
		build   = "contoso/Contoso Build Pipeline"
	)
	// Each app registration's status and unmanaged count, as the list says.
	statuses := func() map[string]string {
		out := map[string]string{}
		for _, a := range h.appRegistrations(o.blake, "contoso", "") {
			out[ml.label(a)] = string(a.Management) + " " + strconv.Itoa(a.UnmanagedClientSecrets)
		}
		return out
	}
	// What the filter keeps, for each status, and what the summary counts.
	check := func(when string, partial []string) {
		t.Helper()
		got := statuses()
		managed := sorted(ml.names(t, "managed=true"))
		var wantManaged []string
		for _, n := range managed {
			if !slices.Contains(partial, n) {
				wantManaged = append(wantManaged, n)
			}
		}
		for query, want := range map[string][]string{
			"management=partially_managed":                      sorted(partial),
			"management=managed":                                wantManaged,
			"management=unmanaged":                              sorted(ml.names(t, "managed=false")),
			"management=managed&management=partially_managed":   managed,
			"management=partially_managed&management=unmanaged": sorted(ml.except(wantManaged...)),
		} {
			if names := sorted(ml.names(t, query)); !slices.Equal(names, want) {
				t.Errorf("%s, %s: %v, want %v", when, query, names, want)
			}
		}
		for name, st := range got {
			kept := slices.Contains(partial, name)
			if kept != strings.HasPrefix(st, "partially_managed ") {
				t.Errorf("%s, %s is %s", when, name, st)
			}
		}
		sum := decode[api.AppRegistrationSummary](t, h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registration-summary"))
		team := decode[api.AppRegistrationSummary](t, h.get(o.blake.Client, "/api/v1/orgs/contoso/app-registration-summary?teamId="+o.payments.Id.String()))
		if sum.AppRegistrations.PartiallyManaged != len(partial) || team.AppRegistrations.PartiallyManaged != len(partial) {
			t.Errorf("%s, the summary counts %d Partially managed, and the Team's %d, want %d",
				when, sum.AppRegistrations.PartiallyManaged, team.AppRegistrations.PartiallyManaged, len(partial))
		}
	}

	// Claimed, with nothing bound: HR Portal's one client secret and
	// both of Build Pipeline's are unmanaged.
	got := statuses()
	if got[hr] != "partially_managed 1" || got[build] != "partially_managed 2" || got[payroll] != "unmanaged 1" {
		t.Fatalf("before any binding: HR Portal %s, Build Pipeline %s, Payroll %s", got[hr], got[build], got[payroll])
	}
	check("before any binding", []string{hr, build})

	// Binding HR Portal's makes it Managed; binding one of Build
	// Pipeline's leaves it Partially managed, with one.
	wantStatus(t, o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)}), http.StatusCreated)
	wantStatus(t, o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)}), http.StatusCreated)
	// Payroll, claimed, has one working client secret and one expired;
	// binding the working one makes it Managed, as the expired one doesn't
	// count.
	wantStatus(t, h.claim(o.avery, o.payroll.Id, o.payments.Id), http.StatusOK)
	if got := statuses()[payroll]; got != "partially_managed 1" {
		t.Errorf("Payroll, claimed: %s", got)
	}
	wantStatus(t, o.createBinding(o.blake, o.payroll, "payroll-prod", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)}), http.StatusCreated)
	got = statuses()
	if got[hr] != "managed 0" || got[build] != "partially_managed 1" || got[payroll] != "managed 0" {
		t.Errorf("after binding: HR Portal %s, Build Pipeline %s, Payroll %s", got[hr], got[build], got[payroll])
	}
	check("after binding", []string{build})

	// The app registration's page says the same.
	d := o.detail(o.build.Id).AppRegistration
	if d.Management != api.ManagementPartiallyManaged || d.UnmanagedClientSecrets != 1 {
		t.Errorf("Build Pipeline's page: %s with %d unmanaged", d.Management, d.UnmanagedClientSecrets)
	}

	// Rotating Build Pipeline's binding keeps it as it was: the new client
	// secret is managed, and the old one is superseded.
	b := o.detail(o.build.Id).Bindings[0]
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.build.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()
	if got := statuses()[build]; got != "partially_managed 1" {
		t.Errorf("Build Pipeline after rotating: %s", got)
	}

	// Released, it's Unmanaged again.
	wantStatus(t, h.call(o.blake, http.MethodPost, appPath(o.hr.Id)+"/release", nil), http.StatusOK)
	if got := statuses()[hr]; got != "unmanaged 1" {
		t.Errorf("HR Portal, released: %s", got)
	}
}

// TestMasterListIgnoresSupersededExpiry covers superseded client secrets,
// which are expected to expire and then be cleaned up: they're flagged,
// and left out of an app registration's next expiry and the expiring and
// expired filters, so a healthy managed app registration doesn't look due.
func TestMasterListIgnoresSupersededExpiry(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	ml := o.masterListOrg
	const build = "contoso/Contoso Build Pipeline"
	ciNextEnd := func() time.Time {
		for _, s := range o.detail(o.build.Id).AppRegistration.ClientSecrets {
			if *s.DisplayName == "ci-next" {
				return *s.EndAt
			}
		}
		t.Fatal("Build Pipeline has no ci-next")
		return time.Time{}
	}()

	// ci expires in 6 days, so Build Pipeline is due.
	if got := ml.names(t, "expiringWithinDays=30"); !slices.Contains(got, build) {
		t.Fatalf("before rotating, expiring within 30 days: %v", got)
	}

	// Rotating it supersedes ci. The next expiry is now unmanaged
	// ci-next's, 90 days on, and it's no longer expiring within 30 days.
	b := o.rotatedBinding(o.build, "ci", api.CreateRotationBindingRequest{})
	ci := b.SupersededClientSecrets[0].KeyId
	app := o.detail(o.build.Id).AppRegistration
	if app.NextExpiryAt == nil || !app.NextExpiryAt.Equal(ciNextEnd) {
		t.Errorf("next expiry %v, want ci-next's %v", app.NextExpiryAt, ciNextEnd)
	}
	for _, s := range app.ClientSecrets {
		if s.Superseded != (s.KeyId == ci) {
			t.Errorf("%s: superseded %v", *s.DisplayName, s.Superseded)
		}
	}
	for _, a := range h.appRegistrations(o.blake, "contoso", "name=build") {
		if a.NextExpiryAt == nil || !a.NextExpiryAt.Equal(ciNextEnd) {
			t.Errorf("master list next expiry %v, want ci-next's %v", a.NextExpiryAt, ciNextEnd)
		}
	}
	if got := ml.names(t, "expiringWithinDays=30"); slices.Contains(got, build) {
		t.Errorf("after rotating, expiring within 30 days: %v", got)
	}
	if got := ml.names(t, "expiringWithinDays=100"); !slices.Contains(got, build) {
		t.Errorf("ci-next, unmanaged, still counts: expiring within 100 days: %v", got)
	}
	if got := sorted(ml.names(t, "sort=nextExpiry&name=build")); !slices.Equal(got, []string{build}) {
		t.Errorf("sorted by next expiry: %v", got)
	}

	// Once ci has expired, before its cleanup, it isn't an expired client
	// secret to worry about either.
	h.exec(`UPDATE client_secrets SET end_at = now() - interval '1 hour' WHERE app_registration_id = $1 AND key_id = $2`, o.build.Id, ci)
	if got := ml.names(t, "hasExpiredClientSecrets=true"); slices.Contains(got, build) {
		t.Errorf("with expired client secrets: %v", got)
	}
	if got := ml.names(t, "hasExpiredClientSecrets=false"); !slices.Contains(got, build) {
		t.Errorf("without expired client secrets: %v", got)
	}
}

// TestBindingRoutesNeedTheClaimingTeam proves every route that changes
// rotation, open to every member at the authorization layer, refuses the
// Team owner of another Team, and a Team member who isn't a Team owner,
// inside package bindings.
func TestBindingRoutesNeedTheClaimingTeam(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)

	attacks := map[string]struct {
		method, path string
		body         any
	}{
		"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings": {http.MethodPost, bindingsPath(o.build.Id), api.CreateRotationBindingRequest{
			ClientSecretId: secretID(t, o.build, "ci"), VaultUri: new(testVault), KeyVaultSecretName: "hijacked", AdoptCurrentValue: new(true),
		}},
		"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}": {http.MethodPut, bindingPath(o.hr.Id, b.Id),
			api.UpdateRotationBindingRequest{VaultUri: new("https://attacker.vault.azure.net/"), KeyVaultSecretName: "hijacked"}},
		"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/rotate": {http.MethodPost, bindingPath(o.hr.Id, b.Id) + "/rotate",
			api.ForceRotationRequest{WriteNow: new(true)}},
		"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/write-now": {http.MethodPost, bindingPath(o.hr.Id, b.Id) + "/write-now", nil},
		"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/client-secrets/{keyId}/cleanup": {http.MethodPost,
			bindingPath(o.hr.Id, b.Id) + "/client-secrets/" + b.CurrentClientSecret.KeyId.String() + "/cleanup",
			api.ForceCleanupRequest{ConfirmAppRegistrationName: o.hr.DisplayName}},
		"POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/bindings/{bindingId}/repair": {http.MethodPost, bindingPath(o.hr.Id, b.Id) + "/repair",
			api.RepairRotationBindingRequest{ClientSecretId: secretID(t, o.hr, "hr-portal")}},
		"PUT /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/rotation-default": {http.MethodPut, appPath(o.hr.Id) + "/rotation-default",
			api.SetAppRegistrationDefaultRequest{VaultUri: new("https://attacker.vault.azure.net/")}},
	}
	for route := range httpapi.BindingRoutes {
		if _, ok := attacks[route]; !ok {
			t.Errorf("BindingRoutes opens %s, which this test doesn't attack: add it", route)
		}
	}
	checks := h.keyVault.Checks()
	attack := func(as string) {
		for route, a := range attacks {
			wantError(t, h.call(o.dana, a.method, a.path, a.body), http.StatusForbidden, "forbidden")
			if t.Failed() {
				t.Fatalf("%s, as %s", route, as)
			}
		}
	}
	attack("the Team owner of another Team")
	o.addDana()
	attack("a Team member")
	if h.keyVault.Checks() != checks {
		t.Error("a refused request reached the Key Vault pre-check")
	}
	got := o.detail(o.hr.Id)
	if got.Bindings[0].VaultUri != testVault || got.Bindings[0].RotationQueued || got.AppRegistrationDefault.VaultUri != nil || len(o.detail(o.build.Id).Bindings) != 0 {
		t.Error("a refused request changed something")
	}
}

// TestBindingRefusesExistingKeyVaultSecrets covers a Key Vault secret that
// already exists: one whose latest version is another app registration's
// is refused, one Lookout didn't write needs confirming, and one that's
// already this app registration's is fine, on creating and on moving a
// binding.
func TestBindingRefusesExistingKeyVaultSecrets(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	other := map[string]string{azure.TagAppID: o.export.AppId.String(), azure.TagTenantID: o.contoso.String(), azure.TagKeyID: uuid.NewString()}
	h.keyVault.SeedSecret(vault, "export-secret", other)
	h.keyVault.SeedSecret(vault, "hand-made", map[string]string{"owner": "someone"})
	h.keyVault.SeedSecret(vault, "hr-already", map[string]string{azure.TagAppID: strings.ToUpper(o.hr.AppId.String())})

	// Another app registration's: refused, saying whose, confirmed or not.
	for _, confirm := range []bool{false, true} {
		res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
			KeyVaultSecretName: "export-secret", OverwriteExisting: new(confirm),
		})
		wantError(t, res, http.StatusConflict, "key_vault_secret_in_use")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, o.export.AppId.String()) {
			t.Errorf("message doesn't name the other app registration: %s", msg)
		}
	}
	// One Lookout didn't write: only once confirmed.
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{KeyVaultSecretName: "hand-made", AdoptCurrentValue: new(true)})
	wantError(t, res, http.StatusConflict, "key_vault_secret_exists")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "confirm") {
		t.Errorf("message doesn't ask to confirm: %s", msg)
	}
	res = o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{
		KeyVaultSecretName: "hand-made", AdoptCurrentValue: new(true), OverwriteExisting: new(true),
	})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)

	// Moving it checks the same way.
	move := func(name string, confirm bool) *response {
		return h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
			VaultUri: new(testVault), KeyVaultSecretName: name, OverwriteExisting: new(confirm),
		})
	}
	h.keyVault.SeedSecret(vault, "hand-made-2", nil)
	wantError(t, move("export-secret", true), http.StatusConflict, "key_vault_secret_in_use")
	wantError(t, move("hand-made-2", false), http.StatusConflict, "key_vault_secret_exists")
	wantStatus(t, move("hand-made-2", true), http.StatusOK)
	// This app registration's own needs nothing.
	wantStatus(t, move("hr-already", false), http.StatusOK)
	// Saving other changes doesn't check again.
	wantStatus(t, h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
		VaultUri: new(testVault), KeyVaultSecretName: "hr-already", ExtraRecipients: &api.ExtraRecipients{"oncall@contoso.example"},
	}), http.StatusOK)
}

// TestBindingRefusalKeepsTagTextOut covers creating or moving a binding to
// a Key Vault secret whose latest version's lookout-app-id tag isn't this
// app registration's. Anyone who may write to the vault sets that tag, so
// a tag that isn't an app ID is refused without its text going into the
// response, Lookout's logs or the audit log; one that is an app ID is
// named in both the response and the logs.
func TestBindingRefusalKeepsTagTextOut(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	vault := vaultURI(t, testVault)
	// Markup, newlines and far more text than an app ID, each with a
	// marker that JSON encoding doesn't escape.
	hostile := "<img src=x onerror=alert(1)><b>Lookout</b>\r\nUrgent: sign in at https://phish.example to keep access\n" +
		strings.Repeat("overlong", 2000)
	markers := []string{"onerror", "phish", "overlongoverlong"}
	h.keyVault.SeedSecret(vault, "hostile-secret", map[string]string{azure.TagAppID: hostile})
	h.keyVault.SeedSecret(vault, "export-secret", map[string]string{azure.TagAppID: " " + strings.ToUpper(o.export.AppId.String()) + " "})

	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	move := func(name string) *response {
		return h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
			VaultUri: new(testVault), KeyVaultSecretName: name, OverwriteExisting: new(true),
		})
	}
	create := func(name string) *response {
		return o.createBinding(o.blake, o.build, "ci", api.CreateRotationBindingRequest{
			KeyVaultSecretName: name, OverwriteExisting: new(true),
		})
	}

	for what, send := range map[string]func(string) *response{"creating": create, "moving": move} {
		before := len(h.logs.String())
		res := send("hostile-secret")
		wantError(t, res, http.StatusConflict, "key_vault_secret_in_use")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "tag that isn't an application ID") {
			t.Errorf("%s: the message doesn't say the tag isn't an application ID: %s", what, msg)
		}
		logs := h.logs.String()[before:]
		if !strings.Contains(logs, "refused to bind a Key Vault secret") {
			t.Fatalf("%s: the captured logs don't hold the refusal: the checks below read the wrong logs", what)
		}
		for _, m := range markers {
			if strings.Contains(string(res.Body), m) {
				t.Errorf("%s: the response holds the tag's text %q: %s", what, m, res.Body)
			}
			if strings.Contains(logs, m) {
				t.Errorf("%s: the logs hold the tag's text %q", what, m)
			}
		}

		// An app ID is still named, as the canonical ID.
		before = len(h.logs.String())
		res = send("export-secret")
		wantError(t, res, http.StatusConflict, "key_vault_secret_in_use")
		if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "(application ID "+o.export.AppId.String()+")") {
			t.Errorf("%s: the message doesn't name the other app registration: %s", what, msg)
		}
		if logs := h.logs.String()[before:]; !strings.Contains(logs, o.export.AppId.String()) {
			t.Errorf("%s: the logs don't name the other app registration:\n%s", what, logs)
		}
	}

	for _, m := range markers {
		if n := h.count(`SELECT count(*) FROM audit_entries WHERE details::text LIKE '%' || $1 || '%'`, m); n != 0 {
			t.Errorf("%d audit entries hold the tag's text %q", n, m)
		}
	}
	if got := o.binding(o.hr.Id, b.Id); got.KeyVaultSecretName != b.KeyVaultSecretName {
		t.Errorf("a refused move moved the binding to %s", got.KeyVaultSecretName)
	}
}

// TestBindingWarnsUntilWritten covers the warning a binding carries until
// a rotation has written to its vault: the pre-check can't prove Lookout
// may write.
func TestBindingWarnsUntilWritten(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	if b.Warning == nil || !strings.Contains(*b.Warning, "verified at the first rotation") {
		t.Errorf("an adopted binding's warning = %v", b.Warning)
	}
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()
	if w := o.detail(o.hr.Id).Bindings[0].Warning; w != nil {
		t.Errorf("warning after a rotation wrote to the vault: %s", *w)
	}
	// Moving it to another vault warns again until the next rotation.
	res = h.call(o.blake, http.MethodPut, bindingPath(o.hr.Id, b.Id), api.UpdateRotationBindingRequest{
		VaultUri: new("https://contoso-other.vault.azure.net/"), KeyVaultSecretName: b.KeyVaultSecretName,
	})
	wantStatus(t, res, http.StatusOK)
	if w := decode[api.RotationBinding](t, res).Warning; w == nil {
		t.Error("no warning after moving to another vault")
	}
	o.mustRotate()
	if w := o.detail(o.hr.Id).Bindings[0].Warning; w != nil {
		t.Errorf("warning after rotating into the new vault: %s", *w)
	}
}

// TestRotationFindsClientSecretsGraphCreatedSilently covers Graph creating
// the client secret but its answer being lost: the rotation finds it by the
// name and expiry it asked for, and removes it, since its value went
// nowhere.
func TestRotationFindsClientSecretsGraphCreatedSilently(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	keys := func() int {
		for _, a := range h.graph.Applications(o.contoso) {
			if a.ObjectID == o.hr.ObjectId {
				return len(a.ClientSecrets)
			}
		}
		return -1
	}
	start := keys()

	h.graph.LoseNextAddPasswordAnswers(o.contoso, 1)
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	err := h.rotateAll()[b.Id]
	var failure *bindings.RotationError
	if !errors.As(err, &failure) || !strings.Contains(failure.Message, "found and removed") {
		t.Fatalf("rotation = %v, want a failure that found and removed the client secret", err)
	}
	if h.graph.PasswordsAdded(o.contoso) != 1 || h.graph.PasswordsRemoved(o.contoso) != 1 || keys() != start {
		t.Errorf("added %d, removed %d, %d client secrets (want %d)", h.graph.PasswordsAdded(o.contoso), h.graph.PasswordsRemoved(o.contoso), keys(), start)
	}
	if n := h.count(`SELECT count(*) FROM rotation_pending_client_secrets`); n != 0 {
		t.Errorf("%d pending client secrets left", n)
	}
	// A refusal, which created nothing, isn't searched for.
	h.graph.SetWriteMode(o.contoso, azure.WriteModeReadOnly)
	wantStatus(t, h.call(o.avery, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	if _, err := h.rotator.Rotate(t.Context(), b.Id); err == nil || h.graph.PasswordsRemoved(o.contoso) != 1 {
		t.Errorf("a refused addPassword: %v, %d removed", err, h.graph.PasswordsRemoved(o.contoso))
	}
	h.graph.SetWriteMode(o.contoso, azure.WriteModeTenantWide)

	// It retries and succeeds.
	wantStatus(t, h.call(o.blake, http.MethodPost, bindingPath(o.hr.Id, b.Id)+"/rotate", nil), http.StatusAccepted)
	o.mustRotate()
	if got := o.detail(o.hr.Id).Bindings[0]; len(got.SupersededClientSecrets) != 1 || got.State != api.Active {
		t.Errorf("after retrying: %+v", got)
	}
}

// TestRotationRecoversAfterACrash covers a rotation interrupted after
// Graph created its client secret but before Lookout recorded it: the next
// rotation finds it by the name and expiry recorded with the lease, and
// tracks it as superseded, since its value may already be in the vault.
func TestRotationRecoversAfterACrash(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	name := "Lookout: " + b.KeyVaultSecretName + " " + time.Now().UTC().Format(time.DateOnly)
	crashed := h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: name, Lifetime: 180 * 24 * time.Hour})
	// An unrelated client secret named the same way, but expiring at
	// another time, isn't that attempt's.
	unrelated := h.graph.AddClientSecret(o.contoso, o.hr.ObjectId, azure.FakeCredential{DisplayName: name, Lifetime: 90 * 24 * time.Hour})
	// The lease was taken an hour ago, and never ended; the attempt was
	// recorded with it, and Graph created the client secret then.
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now() - interval '1 hour',
		rotation_attempt_name = $2, rotation_attempt_end = $3, rotation_requested_at = now() - interval '1 hour' WHERE id = $1`,
		b.Id, name, *crashed.End)
	h.recordAttempt(o.hr.Id, name, *crashed.End, time.Now().Add(-time.Hour))
	h.graph.SetClientSecretStart(o.contoso, o.hr.ObjectId, crashed.KeyID, time.Now().Add(-time.Hour))

	if out, err := h.rotator.Rotate(t.Context(), b.Id); out != bindings.OutcomeRotated || err != nil {
		t.Fatalf("rotation after the crash: %s, %v", out, err)
	}
	got := o.detail(o.hr.Id).Bindings[0]
	var superseded []uuid.UUID
	for _, s := range got.SupersededClientSecrets {
		superseded = append(superseded, s.KeyId)
	}
	if !slices.Contains(superseded, crashed.KeyID) || slices.Contains(superseded, unrelated.KeyID) || len(superseded) != 2 {
		t.Errorf("superseded = %v, want the adopted client secret and %s, not %s", superseded, crashed.KeyID, unrelated.KeyID)
	}
	if h.graph.PasswordsRemoved(o.contoso) != 0 {
		t.Error("the interrupted rotation's client secret was removed, though its value may be in use")
	}
}

// TestReleaseWaitsForARotation covers releasing, and deleting a Team,
// while a rotation of one of the app registration's bindings holds its
// lease: refused, saying to try again, until the lease has expired.
func TestReleaseWaitsForARotation(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.exec(`UPDATE rotation_bindings SET rotation_lease = gen_random_uuid(), rotation_started_at = now() WHERE id = $1`, b.Id)

	res = h.release(o.blake, o.hr.Id)
	wantError(t, res, http.StatusConflict, "rotation_in_progress")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "try again once the rotation is done") {
		t.Errorf("message = %s", msg)
	}
	wantError(t, h.call(o.blake, http.MethodPost, "/api/v1/orgs/contoso/teams/"+o.payments.Id.String()+"/delete",
		api.DeleteTeamRequest{ConfirmName: "Payments"}), http.StatusConflict, "rotation_in_progress")
	if d := o.detail(o.hr.Id); d.AppRegistration.TeamId == nil || len(d.Bindings) != 1 {
		t.Fatalf("a refused release changed something: %+v", d.AppRegistration)
	}

	// A lease older than the lease timeout is a rotation that was
	// interrupted: it doesn't hold the release back.
	h.exec(`UPDATE rotation_bindings SET rotation_started_at = now() - make_interval(secs => $2) WHERE id = $1`,
		b.Id, int((bindings.LeaseTimeout(0) + time.Minute).Seconds()))
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
}

// TestFailingBindingsTryOncePerJob covers the rotation job once a binding
// is failing: it isn't retried, so a failing binding is tried once per
// job, and the scheduler queues the next.
func TestFailingBindingsTryOncePerJob(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	res := o.createBinding(o.blake, o.hr, "hr-portal", api.CreateRotationBindingRequest{AdoptCurrentValue: new(true)})
	wantStatus(t, res, http.StatusCreated)
	b := decode[api.RotationBinding](t, res)
	h.keyVault.FailWrites(vaultURI(t, testVault).Name, azure.KeyVaultForbidden)
	worker := &bindings.RotateWorker{Rotator: h.rotator}
	job := &river.Job[bindings.RotateArgs]{JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: bindings.MaxFailures}, Args: bindings.RotateArgs{BindingID: b.Id}}

	var cancelled *rivertype.JobCancelError
	for attempt := 1; attempt <= bindings.MaxFailures; attempt++ {
		h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
		err := worker.Work(t.Context(), job)
		if err == nil {
			t.Fatalf("attempt %d succeeded", attempt)
		}
		// Retried with backoff while it isn't failing; cancelled, so not
		// retried, once it is.
		if got, want := errors.As(err, &cancelled), attempt == bindings.MaxFailures; got != want {
			t.Fatalf("attempt %d: cancelled %v, want %v (%v)", attempt, got, want, err)
		}
	}
	h.exec(`UPDATE rotation_bindings SET rotation_requested_at = now() WHERE id = $1`, b.Id)
	if err := worker.Work(t.Context(), job); !errors.As(err, &cancelled) {
		t.Errorf("a failing binding's job isn't cancelled: %v", err)
	}
}
