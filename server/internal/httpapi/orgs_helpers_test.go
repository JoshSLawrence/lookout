package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

var invitee = fakeIdentity("invitee")

func fakeIdentity(key string) auth.FakeIdentity {
	for _, id := range auth.FakeIdentities {
		if id.Key == key {
			return id
		}
	}
	panic("no fake identity " + key)
}

// browser is a signed-in browser: its client and the session's CSRF token.
type browser struct {
	*http.Client
	csrf      string
	accountID uuid.UUID
}

// signedIn signs a new browser in as the fake identity with key, and fails
// the test if sign-in doesn't succeed.
func (h *harness) signedIn(key string) *browser {
	h.t.Helper()
	c := newBrowser(h.t, h.srv)
	cb := h.signIn(c, key)
	wantStatus(h.t, cb, http.StatusFound)
	if strings.Contains(cb.Header.Get("Location"), "/sign-in?") {
		h.t.Fatalf("%s couldn't sign in: redirected to %s", key, cb.Header.Get("Location"))
	}
	me, res := h.me(c)
	wantStatus(h.t, res, http.StatusOK)
	return &browser{Client: c, csrf: me.CsrfToken, accountID: me.Account.Id}
}

// call sends a JSON request with the browser's CSRF token.
func (h *harness) call(b *browser, method, path string, body any) *response {
	h.t.Helper()
	var r io.Reader
	header := http.Header{session.CSRFHeader: {b.csrf}}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			h.t.Fatal(err)
		}
		r = bytes.NewReader(raw)
		header.Set("Content-Type", "application/json")
	}
	return h.send(b.Client, method, path, header, r)
}

func decode[T any](t *testing.T, res *response) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(res.Body, &v); err != nil {
		t.Fatalf("%s %s: decode %T: %v\n%s", res.method, res.path, v, err, res.Body)
	}
	return v
}

func (h *harness) meOf(b *browser) api.Me {
	h.t.Helper()
	me, res := h.me(b.Client)
	wantStatus(h.t, res, http.StatusOK)
	return me
}

func (h *harness) createOrg(b *browser, name, slug string) api.Organization {
	h.t.Helper()
	res := h.call(b, http.MethodPost, "/api/v1/platform/organizations", api.CreateOrganizationRequest{Name: name, Slug: slug})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.Organization](h.t, res)
}

// keyVaultSettings is the Organization's setting for unregistered vaults, as
// b, an Organization admin, sees it.
func (h *harness) keyVaultSettings(b *browser, slug string) api.KeyVaultSettings {
	h.t.Helper()
	res := h.call(b, http.MethodGet, "/api/v1/orgs/"+slug+"/key-vault-settings", nil)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.KeyVaultSettings](h.t, res)
}

// setKeyVaultSettings changes it to setting and, unless connection is nil,
// the Entra connection of that Entra tenant, as an Organization admin would.
func (h *harness) setKeyVaultSettings(b *browser, slug string, setting api.UnregisteredVaults, connection *uuid.UUID) api.KeyVaultSettings {
	h.t.Helper()
	req := api.UpdateKeyVaultSettingsRequest{UnregisteredVaults: setting, Version: h.keyVaultSettings(b, slug).Version}
	if connection != nil {
		req.UnregisteredVaultConnection = &api.VaultConnectionRef{Kind: api.VaultConnectionKindEntra, Id: *connection}
	}
	res := h.call(b, http.MethodPatch, "/api/v1/orgs/"+slug+"/key-vault-settings", req)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.KeyVaultSettings](h.t, res)
}

// allowUnregisteredVaults lets the Organization's Rotation bindings use a
// vault URI that isn't registered, reached with the Entra connection of the
// app registration's own Entra tenant. A new Organization doesn't.
func (h *harness) allowUnregisteredVaults(b *browser, slug string) {
	h.t.Helper()
	h.setKeyVaultSettings(b, slug, api.UnregisteredVaultsAllowed, nil)
}

func (h *harness) invite(b *browser, slug, email string) api.Invitation {
	h.t.Helper()
	res := h.call(b, http.MethodPost, "/api/v1/orgs/"+slug+"/invitations", api.CreateInvitationRequest{Email: email})
	wantStatus(h.t, res, http.StatusCreated)
	return decode[api.Invitation](h.t, res)
}

// setInvitationRole changes the role the Invitation gives.
func (h *harness) setInvitationRole(b *browser, slug string, id uuid.UUID, role api.Role) *response {
	h.t.Helper()
	return h.call(b, http.MethodPut, "/api/v1/orgs/"+slug+"/invitations/"+id.String()+"/role", api.SetInvitationRoleRequest{Role: role})
}

func (h *harness) accept(b *browser, id uuid.UUID) *response {
	h.t.Helper()
	return h.call(b, http.MethodPost, "/api/v1/me/invitations/"+id.String()+"/accept", nil)
}

func (h *harness) myInvitations(b *browser) []api.MyInvitation {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/me/invitations")
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.MyInvitationList](h.t, res).Invitations
}

// join invites the fake identity with key to the Organization, signs it in
// and accepts, and returns its browser.
func (h *harness) join(admin *browser, slug, key string) *browser {
	h.t.Helper()
	inv := h.invite(admin, slug, fakeIdentity(key).UPN)
	b := h.signedIn(key)
	wantStatus(h.t, h.accept(b, inv.Id), http.StatusOK)
	return b
}

func (h *harness) setRole(b *browser, slug string, accountID uuid.UUID, role api.Role) *response {
	h.t.Helper()
	return h.call(b, http.MethodPut, "/api/v1/orgs/"+slug+"/members/"+accountID.String()+"/role", api.SetMemberRoleRequest{Role: role})
}

func (h *harness) members(b *browser, slug string) []api.Member {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/"+slug+"/members")
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.MemberList](h.t, res).Members
}

// auditActions returns the actions in an Organization's audit log, oldest
// first, straight from the database.
func (h *harness) auditActions(orgID uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT action FROM audit_entries WHERE organization_id = $1 ORDER BY id`, orgID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

func wantError(t *testing.T, res *response, status int, code string) {
	t.Helper()
	wantStatus(t, res, status)
	if e := decode[api.Error](t, res); e.Code != code {
		t.Errorf("%s %s: error code %q, want %q (%s)", res.method, res.path, e.Code, code, e.Message)
	}
}
