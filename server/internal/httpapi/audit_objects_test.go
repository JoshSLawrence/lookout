package httpapi_test

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
)

// objectsOn reads every page of an audit log or Activity, as b, and
// returns the objects the pages offer, by type.
func (f *activityFixture) objectsOn(t *testing.T, b *browser, path string, query url.Values) map[api.AuditObjectType][]string {
	t.Helper()
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("limit", strconv.Itoa(audit.MaxPageSize))
	out := map[api.AuditObjectType][]string{}
	for pages := 0; ; pages++ {
		if pages > 100 {
			t.Fatal("pagination doesn't end")
		}
		res := f.h.get(b.Client, path+"?"+q.Encode())
		wantStatus(t, res, http.StatusOK)
		page := decode[api.AuditPage](t, res)
		for _, o := range page.Objects {
			if !slices.Contains(out[o.Type], o.Id) {
				out[o.Type] = append(out[o.Type], o.Id)
			}
		}
		if page.NextCursor == nil {
			return out
		}
		q.Set("cursor", *page.NextCursor)
	}
}

// TestAuditPageObjects covers which objects a page of the audit log or an
// Activity offers to link: those its entries name that exist now and whose
// pages the reader may open. An Organization admin gets every kind, and a
// Team member only app registrations, Rotation bindings and Teams, even of
// another Team, and their own Team's settings, never another Team's, a
// member, a connection or a vault. Something deleted, or a member who has
// left, isn't offered.
func TestAuditPageObjects(t *testing.T) {
	parallel(t)
	f := newActivityFixture(t)
	h := f.h
	const (
		auditLog = "/api/v1/orgs/contoso/audit"
		appKind  = api.AuditObjectTypeAppRegistration
		binding  = api.AuditObjectTypeRotationBinding
		team     = api.AuditObjectTypeTeam
		account  = api.AuditObjectTypeAccount
		tenant   = api.AuditObjectTypeEntraTenant
		settings = api.AuditObjectTypeTeamSettings
	)
	app := appPath(f.appID)
	payments, billing := teamPath("contoso", f.payments)+"/activity", teamPath("contoso", f.billing)+"/activity"
	var bindingID string
	for _, e := range f.orgAudit(t, nil) {
		if e.Action == string(audit.BindingCreated) {
			bindingID = e.Target.Id
		}
	}
	if bindingID == "" {
		t.Fatal("the fixture has no rotation_binding.created")
	}
	has := func(t *testing.T, objects map[api.AuditObjectType][]string, typ api.AuditObjectType, id string, want bool) {
		t.Helper()
		if got := slices.Contains(objects[typ], id); got != want {
			t.Errorf("offers %s %s: %t, want %t; it offers %v", typ, id, got, want, objects)
		}
	}
	onlyMemberKinds := func(t *testing.T, objects map[api.AuditObjectType][]string) {
		t.Helper()
		for typ := range objects {
			if !slices.Contains(memberObjectTypes, typ) {
				t.Errorf("offers a member %s %v, whose pages are Organization admins'", typ, objects[typ])
			}
		}
	}

	// An Organization admin: the audit log offers every kind it names.
	all := f.objectsOn(t, f.dana, auditLog, nil)
	has(t, all, appKind, f.appID.String(), true)
	has(t, all, binding, bindingID, true)
	has(t, all, team, f.payments.String(), true)
	has(t, all, team, f.billing.String(), true)
	has(t, all, account, f.blake.accountID.String(), true)
	has(t, all, tenant, f.tenantID.String(), true)
	// Avery, who did most of it, for the Who column.
	has(t, all, account, f.avery.accountID.String(), true)
	has(t, all, settings, f.payments.String(), true)
	// And so does an Activity, read by one: the Team's names the member it
	// added, and both the Entra tenant of the app registration.
	has(t, f.objectsOn(t, f.dana, payments, nil), account, f.blake.accountID.String(), true)
	for _, path := range []string{payments, app + "/activity"} {
		has(t, f.objectsOn(t, f.dana, path, nil), tenant, f.tenantID.String(), true)
	}

	// A Registered vault's connections, by the IDs their entries record
	// (#294): a Key Vault connection it's registered with, and both sides
	// of a change of connection, an Entra connection's Entra tenant on one
	// and a Key Vault connection on the other. Each page holds one action,
	// whose entries name the connection nowhere else: the Key Vault
	// connections' Entra tenants aren't the Organization's.
	const kvConn = api.AuditObjectTypeKeyVaultConnection
	c := h.addKeyVaultConnection(f.avery, "Vault writer", uuid.New(), uuid.New(), "writer")
	d := h.addKeyVaultConnection(f.avery, "Second writer", uuid.New(), uuid.New(), "second")
	res := h.call(f.avery, http.MethodPost, "/api/v1/orgs/contoso/key-vaults", api.RegisterKeyVaultRequest{
		Name: "Payments production", VaultUri: "https://contoso-payments.vault.azure.net/", Connection: *keyVaultRef(c.Id),
		Sharing: api.SetRegisteredVaultSharing{TeamIds: &[]uuid.UUID{}},
	})
	wantStatus(t, res, http.StatusCreated)
	res = h.call(f.avery, http.MethodPost, "/api/v1/orgs/contoso/key-vaults", api.RegisterKeyVaultRequest{
		Name: "Other", VaultUri: otherVault, Connection: *entraRef(f.tenantID),
		Sharing: api.SetRegisteredVaultSharing{TeamIds: &[]uuid.UUID{}},
	})
	wantStatus(t, res, http.StatusCreated)
	other := decode[api.RegisteredVault](t, res)
	wantStatus(t, h.call(f.avery, http.MethodPatch, "/api/v1/orgs/contoso/key-vaults/"+other.Id.String(),
		api.UpdateRegisteredVaultRequest{Version: other.Version, Connection: keyVaultRef(d.Id)}), http.StatusOK)
	registered := f.objectsOn(t, f.dana, auditLog, url.Values{"action": {string(audit.KeyVaultRegistered)}})
	has(t, registered, kvConn, c.Id.String(), true)
	changed := f.objectsOn(t, f.dana, auditLog, url.Values{"action": {string(audit.KeyVaultConnectionChanged)}})
	has(t, changed, tenant, f.tenantID.String(), true)
	has(t, changed, kvConn, d.Id.String(), true)
	// Nor is a member offered them, in the Team's Activity or anywhere.
	onlyMemberKinds(t, f.objectsOn(t, f.blake, payments, nil))

	// Blake, on Payments, gets its app registration, binding and Team,
	// in both Activities, and nothing that's Organization admins'.
	for _, path := range []string{payments, app + "/activity"} {
		objects := f.objectsOn(t, f.blake, path, nil)
		onlyMemberKinds(t, objects)
		has(t, objects, appKind, f.appID.String(), true)
		has(t, objects, binding, bindingID, true)
		has(t, objects, team, f.payments.String(), true)
		// And its Defaults and Team digest, which its tabs show him.
		has(t, objects, settings, f.payments.String(), true)
	}

	// Billing takes the app registration over. Releasing it deleted its
	// binding, which no one is offered now. Mallory, on Billing, reads its
	// whole history, which names Payments: another Team's, which any
	// member may open.
	wantStatus(t, h.call(f.avery, http.MethodPost, app+"/release", nil), http.StatusOK)
	wantStatus(t, h.call(f.avery, http.MethodPost, app+"/claim", api.ClaimAppRegistrationRequest{TeamId: f.billing}), http.StatusOK)
	mallory := f.objectsOn(t, f.mallory, app+"/activity", nil)
	onlyMemberKinds(t, mallory)
	has(t, mallory, appKind, f.appID.String(), true)
	has(t, mallory, team, f.payments.String(), true)
	has(t, mallory, team, f.billing.String(), true)
	has(t, mallory, binding, bindingID, false)
	// Billing's settings, and not Payments': their tabs are for each Team's
	// own Team members.
	has(t, mallory, settings, f.billing.String(), true)
	has(t, mallory, settings, f.payments.String(), false)
	has(t, f.objectsOn(t, f.dana, auditLog, nil), binding, bindingID, false)
	onlyMemberKinds(t, f.objectsOn(t, f.mallory, billing, nil))

	// Payments is deleted, and Blake leaves the Organization: neither is
	// offered any more, though the entries naming them stay.
	wantStatus(t, h.call(f.avery, http.MethodPost, teamPath("contoso", f.payments)+"/delete",
		api.DeleteTeamRequest{ConfirmName: "Payments"}), http.StatusNoContent)
	wantStatus(t, h.call(f.avery, http.MethodDelete, "/api/v1/orgs/contoso/members/"+f.blake.accountID.String(), nil), http.StatusNoContent)
	all = f.objectsOn(t, f.dana, auditLog, nil)
	has(t, all, team, f.payments.String(), false)
	has(t, all, account, f.blake.accountID.String(), false)
	has(t, all, team, f.billing.String(), true)
	has(t, f.objectsOn(t, f.mallory, app+"/activity", nil), team, f.payments.String(), false)
	if !slices.Contains(actionsOf(f.orgAudit(t, url.Values{"teamId": {f.payments.String()}})), string(audit.TeamDeleted)) {
		t.Error("the audit log has no team.deleted for Payments")
	}

	// The platform audit log offers nothing: its Platform operators needn't
	// be members of the Organizations its entries name.
	res = h.get(f.avery.Client, "/api/v1/platform/audit")
	wantStatus(t, res, http.StatusOK)
	if !strings.Contains(string(res.Body), `"objects":[]`) {
		t.Errorf("the platform audit log's objects aren't an empty list:\n%s", res.Body)
	}
}

// A page offers nothing of another Organization's, even when its entries
// name it.
func TestAuditPageObjectsStayInTheOrganization(t *testing.T) {
	parallel(t)
	f := newActivityFixture(t)
	h := f.h
	h.createOrg(f.avery, "Fabrikam", "fabrikam")
	theirs := h.createTeam(f.avery, "fabrikam", "Payments").Id
	var org uuid.UUID
	if err := h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = 'contoso'`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	// An entry of ours that names their Team, as if by mistake.
	h.exec(`INSERT INTO audit_entries (organization_id, acting_role, action, target_type, target_id, details, team_id)
		VALUES ($1, 'system', 'team.digest_sent', 'team', $2, jsonb_build_object('teamId', $2::text), $3)`, org, theirs.String(), f.payments)
	for _, tc := range []struct {
		b    *browser
		path string
	}{
		{f.dana, "/api/v1/orgs/contoso/audit"},
		{f.dana, teamPath("contoso", f.payments) + "/activity"},
		{f.blake, teamPath("contoso", f.payments) + "/activity"},
	} {
		for typ, ids := range f.objectsOn(t, tc.b, tc.path, nil) {
			if slices.Contains(ids, theirs.String()) {
				t.Errorf("%s offers the other Organization's %s %s", tc.path, typ, theirs)
			}
		}
	}
	// Their own audit log offers it.
	if objects := f.objectsOn(t, f.avery, "/api/v1/orgs/fabrikam/audit", nil); !slices.Contains(objects[api.AuditObjectTypeTeam], theirs.String()) {
		t.Errorf("Fabrikam's audit log doesn't offer its own Team: %v", objects)
	}
}

// End to end, a member isn't sent what TeamDetails and AdminDetails keep
// from them, a former Team's Rotation binding's Registered vault and the
// connection that reaches it, and isn't offered the vault, whose page is
// Organization admins'. An Organization admin is sent both, and offered the
// vault. For a member, the kind filter alone would keep the vault out of the
// objects; that they're resolved only from what's sent is
// TestPageObjectsResolveOnlyWhatIsSent's.
func TestAuditPageObjectsLeaveOutWhatTheReaderIsNotSent(t *testing.T) {
	parallel(t)
	f := newActivityFixture(t)
	h := f.h
	app := h.appRegistration(f.avery, "contoso", f.appID).AppRegistration
	if len(app.ClientSecrets) < 2 {
		t.Fatalf("%s has %d client secrets, want 2: one for each binding", f.appName, len(app.ClientSecrets))
	}
	const vaultURI = "https://contoso-payments.vault.azure.net/"
	res := h.call(f.avery, http.MethodPost, "/api/v1/orgs/contoso/key-vaults", api.RegisterKeyVaultRequest{
		Name: "Payments production", VaultUri: vaultURI, Connection: *entraRef(f.tenantID),
		Sharing: api.SetRegisteredVaultSharing{TeamIds: &[]uuid.UUID{f.payments}},
	})
	wantStatus(t, res, http.StatusCreated)
	vault := decode[api.RegisteredVault](t, res).Id
	path := appPath(f.appID)
	res = h.call(f.avery, http.MethodPost, path+"/bindings", api.CreateRotationBindingRequest{
		ClientSecretId: new(app.ClientSecrets[1].Id), RegisteredVaultId: &vault, KeyVaultSecretName: "payroll-api-production",
		Schedule: builtinSchedule(),
	})
	wantStatus(t, res, http.StatusCreated)
	// Billing takes the app registration over, so Payments' binding is a
	// former Team's to Mallory.
	wantStatus(t, h.call(f.avery, http.MethodPost, path+"/release", nil), http.StatusOK)
	wantStatus(t, h.call(f.avery, http.MethodPost, path+"/claim", api.ClaimAppRegistrationRequest{TeamId: f.billing}), http.StatusOK)

	created := func(entries []api.AuditEntry) api.AuditEntry {
		t.Helper()
		for _, e := range entries {
			if e.Action == string(audit.BindingCreated) && e.Details["keyVaultSecretName"] == "payroll-api-production" {
				return e
			}
		}
		t.Fatal("no rotation_binding.created for the binding on the Registered vault")
		return api.AuditEntry{}
	}
	// An Organization admin is sent the vault and its connection, and
	// offered the vault.
	if d := created(f.activity(t, f.dana, path+"/activity", nil, audit.MaxPageSize)).Details; d["registeredVaultId"] != vault.String() || d["vaultConnectionId"] == nil {
		t.Fatalf("an Organization admin isn't sent the binding's vault and connection: %v", d)
	}
	has := slices.Contains(f.objectsOn(t, f.dana, path+"/activity", nil)[api.AuditObjectTypeKeyVault], vault.String())
	if !has {
		t.Error("an Organization admin isn't offered the binding's Registered vault")
	}
	// Mallory is sent neither, and offered neither.
	d := created(f.activity(t, f.mallory, path+"/activity", nil, audit.MaxPageSize)).Details
	for _, k := range []string{"registeredVaultId", "registeredVault", "vaultConnectionId", "vaultConnectionKind"} {
		if _, ok := d[k]; ok {
			t.Errorf("Mallory, on Billing, is sent %s of Payments' binding: %v", k, d)
		}
	}
	for typ, ids := range f.objectsOn(t, f.mallory, path+"/activity", nil) {
		if slices.Contains(ids, vault.String()) {
			t.Errorf("Mallory is offered the Registered vault of Payments' binding, as %s", typ)
		}
	}
}
