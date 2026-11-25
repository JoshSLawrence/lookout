package httpapi_test

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// recordingMailer records the Invitation emails it's asked to send.
type recordingMailer struct {
	mu   sync.Mutex
	sent []tenancy.InvitationEmail
}

func (m *recordingMailer) SendInvitation(_ context.Context, _ pgx.Tx, e tenancy.InvitationEmail) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, e)
	return nil
}

func (m *recordingMailer) to() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, e := range m.sent {
		out = append(out, e.To)
	}
	return out
}

func TestInvitationAccepted(t *testing.T) {
	parallel(t)
	mailer := &recordingMailer{}
	h := newHarness(t, harnessOptions{mailer: mailer})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")

	// Dana's Entra tenant isn't registered, so she can't sign in yet.
	wantSignInError(t, h, h.signIn(newBrowser(t, h.srv), "invitee"), signin.ReasonTenantNotRegistered)

	// Invitations match her UPN, dana@fabrikam.example, ignoring case.
	inv := h.invite(avery, "contoso", "DANA@fabrikam.example")
	if inv.Status != api.InvitationStatusPending || inv.InvitedBy.Id != avery.accountID {
		t.Errorf("invitation = %+v", inv)
	}
	if d := time.Until(inv.ExpiresAt); d < tenancy.InvitationLifetime-time.Minute || d > tenancy.InvitationLifetime+time.Minute {
		t.Errorf("expires in %v, want 14 days", d)
	}
	if got := mailer.to(); !slices.Equal(got, []string{"DANA@fabrikam.example"}) {
		t.Errorf("emailed %v, want the invited address", got)
	}

	// The pending Invitation lets her sign in, and her Account page shows it.
	dana := h.signedIn("invitee")
	if me := h.meOf(dana); len(me.Organizations) != 0 {
		t.Errorf("Dana has Organizations before accepting: %+v", me.Organizations)
	}
	mine := h.myInvitations(dana)
	if len(mine) != 1 || mine[0].Id != inv.Id || mine[0].Organization.Slug != "contoso" || mine[0].InvitedBy.DisplayName != operator.DisplayName {
		t.Fatalf("Dana's Invitations = %+v", mine)
	}

	res := h.accept(dana, inv.Id)
	wantStatus(t, res, http.StatusOK)
	if m := decode[api.MyOrganization](t, res); m.Slug != "contoso" || m.Role != api.RoleMember {
		t.Errorf("accepted into %+v", m)
	}
	me := h.meOf(dana)
	if len(me.Organizations) != 1 || me.DefaultOrganizationSlug == nil || *me.DefaultOrganizationSlug != "contoso" {
		t.Errorf("after accepting: %+v", me)
	}
	if len(h.myInvitations(dana)) != 0 {
		t.Error("an accepted Invitation is still pending")
	}
	wantError(t, h.accept(dana, inv.Id), http.StatusNotFound, "not_found")

	// As a member, Dana signs in with no Invitation, and lands in Contoso.
	cb := h.signIn(newBrowser(t, h.srv), "invitee")
	if got := cb.Header.Get("Location"); got != h.base+"/o/contoso" {
		t.Errorf("sign-in lands on %q, want /o/contoso", got)
	}

	list := decode[api.InvitationList](t, h.get(avery.Client, "/api/v1/orgs/contoso/invitations")).Invitations
	if len(list) != 1 || list[0].Status != api.InvitationStatusAccepted || list[0].RespondedAt == nil {
		t.Errorf("admin's list = %+v", list)
	}
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/invitations/"+inv.Id.String()+"/resend", nil), http.StatusConflict, "invitation_answered")
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/invitations", api.CreateInvitationRequest{Email: "dana@fabrikam.example"}),
		http.StatusConflict, "already_member")

	if got, want := h.auditActions(org.Id), []string{"organization.created", "invitation.sent", "invitation.accepted"}; !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
	var role string
	if err := h.pool.QueryRow(t.Context(), `SELECT acting_role FROM audit_entries WHERE action = 'invitation.accepted'`).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if role != "invitee" {
		t.Errorf("accepted as %q, want invitee", role)
	}
}

func TestInvitationDeclined(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	inv := h.invite(avery, "contoso", invitee.Username)
	dana := h.signedIn("invitee")

	wantStatus(t, h.call(dana, http.MethodPost, "/api/v1/me/invitations/"+inv.Id.String()+"/decline", nil), http.StatusNoContent)
	if me := h.meOf(dana); len(me.Organizations) != 0 {
		t.Errorf("declining joined %+v", me.Organizations)
	}
	wantError(t, h.accept(dana, inv.Id), http.StatusNotFound, "not_found")
	list := decode[api.InvitationList](t, h.get(avery.Client, "/api/v1/orgs/contoso/invitations")).Invitations
	if len(list) != 1 || list[0].Status != api.InvitationStatusDeclined {
		t.Errorf("admin's list = %+v", list)
	}
	// With nothing pending and no membership, the gate turns her away again.
	wantSignInError(t, h, h.signIn(newBrowser(t, h.srv), "invitee"), signin.ReasonTenantNotRegistered)
	// A declined Invitation doesn't block a new one.
	h.invite(avery, "contoso", invitee.Username)

	if got, want := h.auditActions(org.Id), []string{"organization.created", "invitation.sent", "invitation.declined", "invitation.sent"}; !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
}

func TestInvitationExpiry(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	inv := h.invite(avery, "contoso", invitee.Username)
	dana := h.signedIn("invitee")
	expire := func() {
		h.exec(`UPDATE invitations SET expires_at = now() - interval '1 second' WHERE id = $1`, inv.Id)
	}
	expire()

	wantError(t, h.accept(dana, inv.Id), http.StatusConflict, "invitation_expired")
	if len(h.myInvitations(dana)) != 0 {
		t.Error("the Account page lists an expired Invitation")
	}
	list := decode[api.InvitationList](t, h.get(avery.Client, "/api/v1/orgs/contoso/invitations")).Invitations
	if len(list) != 1 || list[0].Status != api.InvitationStatusExpired {
		t.Errorf("admin's list = %+v", list)
	}
	// An expired Invitation doesn't get anyone past the sign-in gate.
	wantSignInError(t, h, h.signIn(newBrowser(t, h.srv), "invitee"), signin.ReasonTenantNotRegistered)
	// Nor can it be duplicated: resend it instead.
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/invitations", api.CreateInvitationRequest{Email: invitee.Username}),
		http.StatusConflict, "invitation_exists")

	res := h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/invitations/"+inv.Id.String()+"/resend", nil)
	wantStatus(t, res, http.StatusOK)
	if r := decode[api.Invitation](t, res); r.Status != api.InvitationStatusPending || time.Until(r.ExpiresAt) < tenancy.InvitationLifetime-time.Minute {
		t.Errorf("resent = %+v", r)
	}
	wantStatus(t, h.accept(dana, inv.Id), http.StatusOK)

	if got, want := h.auditActions(org.Id), []string{"organization.created", "invitation.sent", "invitation.resent", "invitation.accepted"}; !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
}

func TestInvitationRevoked(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	org := h.createOrg(avery, "Contoso", "contoso")
	inv := h.invite(avery, "contoso", invitee.Username)
	dana := h.signedIn("invitee")

	res := h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/invitations/"+inv.Id.String()+"/revoke", nil)
	wantStatus(t, res, http.StatusOK)
	if r := decode[api.Invitation](t, res); r.Status != api.InvitationStatusRevoked {
		t.Errorf("revoked = %+v", r)
	}
	wantError(t, h.accept(dana, inv.Id), http.StatusNotFound, "not_found")
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/invitations/"+inv.Id.String()+"/revoke", nil), http.StatusConflict, "invitation_answered")
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/invitations/"+uuid.NewString()+"/revoke", nil), http.StatusNotFound, "not_found")

	if got, want := h.auditActions(org.Id), []string{"organization.created", "invitation.sent", "invitation.revoked"}; !slices.Equal(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
}

// Accepting needs an Entra account whose email or username is the invited
// address. Anyone else gets the same 404 as for an Invitation that doesn't
// exist.
func TestInvitationEmailMismatch(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	inv := h.invite(avery, "contoso", "someone-else@fabrikam.example")
	// Let Dana in with an Invitation of her own to another Organization.
	h.createOrg(avery, "Fabrikam", "fabrikam")
	h.invite(avery, "fabrikam", invitee.Username)
	dana := h.signedIn("invitee")

	for _, list := range h.myInvitations(dana) {
		if list.Id == inv.Id {
			t.Error("Dana's Account page lists an Invitation to someone else")
		}
	}
	wantError(t, h.accept(dana, inv.Id), http.StatusNotFound, "not_found")
	wantError(t, h.call(dana, http.MethodPost, "/api/v1/me/invitations/"+inv.Id.String()+"/decline", nil), http.StatusNotFound, "not_found")
	// Nor can the inviting admin accept it on someone's behalf.
	wantError(t, h.accept(avery, inv.Id), http.StatusNotFound, "not_found")

	var status string
	if err := h.pool.QueryRow(t.Context(), `SELECT status FROM invitations WHERE id = $1`, inv.Id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "pending" {
		t.Errorf("status = %s, want pending", status)
	}
	if n := h.count(`SELECT count(*) FROM organization_members m JOIN organizations o ON o.id = m.organization_id WHERE o.slug = 'contoso' AND m.account_id = $1`, dana.accountID); n != 0 {
		t.Error("Dana joined through someone else's Invitation")
	}
}

// Invitations match only the verified UPN. Mallory's tenant admin set her
// email claim to Dana's address, but that never lets her past the sign-in
// gate, see Dana's Invitations or accept them, or be taken for Dana.
func TestInvitationsMatchOnlyTheUPN(t *testing.T) {
	parallel(t)
	spoofer := fakeIdentity("spoofer")
	if spoofer.Email != invitee.UPN || spoofer.UPN == invitee.UPN {
		t.Fatalf("the spoofer's email should be Dana's UPN, and her UPN her own: %+v", spoofer.Identity)
	}
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	danas := h.invite(avery, "contoso", invitee.UPN)

	// An Invitation to her email claim doesn't get her past the gate.
	wantSignInError(t, h, h.signIn(newBrowser(t, h.srv), "spoofer"), signin.ReasonTenantNotRegistered)
	// Nor does it make her someone a Platform operator can find by that address.
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/platform/operators", api.GrantPlatformOperatorRequest{Upn: invitee.UPN}),
		http.StatusNotFound, "not_found")

	// Let her in with an Invitation to her own UPN, elsewhere.
	h.createOrg(avery, "Tailspin", "tailspin")
	hers := h.invite(avery, "tailspin", spoofer.UPN)
	mallory := h.signedIn("spoofer")
	if me := h.meOf(mallory); me.Account.Upn == nil || *me.Account.Upn != spoofer.UPN {
		t.Errorf("Mallory's UPN = %v, want %s", me.Account.Upn, spoofer.UPN)
	}

	mine := h.myInvitations(mallory)
	if len(mine) != 1 || mine[0].Id != hers.Id {
		t.Errorf("Mallory's Invitations = %+v, want only her own", mine)
	}
	wantError(t, h.accept(mallory, danas.Id), http.StatusNotFound, "not_found")
	wantError(t, h.call(mallory, http.MethodPost, "/api/v1/me/invitations/"+danas.Id.String()+"/decline", nil), http.StatusNotFound, "not_found")
	wantStatus(t, h.accept(mallory, hers.Id), http.StatusOK)

	// As a member of Tailspin, her email claim doesn't make Dana one.
	h.invite(avery, "tailspin", invitee.UPN)

	var status string
	if err := h.pool.QueryRow(t.Context(), `SELECT status FROM invitations WHERE id = $1`, danas.Id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "pending" {
		t.Errorf("Dana's Invitation is %s, want pending", status)
	}

	// Dana herself, by UPN, gets in and accepts.
	dana := h.signedIn("invitee")
	wantStatus(t, h.accept(dana, danas.Id), http.StatusOK)
}

// An Account without a verified UPN, such as a guest's, matches no
// Invitation, whatever its email or username.
func TestAccountsWithoutAUPNMatchNoInvitation(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	inv := h.invite(avery, "contoso", "blake@contoso.example")
	blake := h.signedIn("member")
	h.exec(`UPDATE accounts SET upn = NULL WHERE id = $1`, blake.accountID)

	if got := h.myInvitations(blake); len(got) != 0 {
		t.Errorf("an Account with no UPN sees Invitations: %+v", got)
	}
	wantError(t, h.accept(blake, inv.Id), http.StatusNotFound, "not_found")
}

func TestInvitationValidation(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	for _, email := range []string{"not-an-address", "Someone <someone@contoso.example>", "two@contoso.example, three@contoso.example"} {
		wantError(t, h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/invitations", api.CreateInvitationRequest{Email: email}),
			http.StatusBadRequest, "invalid_email")
	}
	h.invite(avery, "contoso", "someone@contoso.example")
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/invitations", api.CreateInvitationRequest{Email: "SOMEONE@contoso.example"}),
		http.StatusConflict, "invitation_exists")
}

func TestOnlyOrganizationAdminsManageInvitations(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	inv := h.invite(avery, "contoso", "someone@contoso.example")
	dana := h.join(avery, "contoso", "invitee")

	for _, r := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/v1/orgs/contoso/invitations", nil},
		{http.MethodPost, "/api/v1/orgs/contoso/invitations", api.CreateInvitationRequest{Email: "x@contoso.example"}},
		{http.MethodPost, "/api/v1/orgs/contoso/invitations/" + inv.Id.String() + "/resend", nil},
		{http.MethodPost, "/api/v1/orgs/contoso/invitations/" + inv.Id.String() + "/revoke", nil},
		{http.MethodGet, "/api/v1/orgs/contoso/audit", nil},
	} {
		wantError(t, h.call(dana, r.method, r.path, r.body), http.StatusForbidden, "organization_admin_required")
	}
}

func TestSignInGate(t *testing.T) {
	parallel(t)
	h := newHarness(t, harnessOptions{})
	avery := h.signedIn("operator")
	h.createOrg(avery, "Contoso", "contoso")
	dana := h.join(avery, "contoso", "invitee")

	// Removed, with nothing pending, she's turned away.
	wantStatus(t, h.call(avery, http.MethodDelete, "/api/v1/orgs/contoso/members/"+dana.accountID.String(), nil), http.StatusNoContent)
	wantSignInError(t, h, h.signIn(newBrowser(t, h.srv), "invitee"), signin.ReasonTenantNotRegistered)

	// A Platform operator grant made in the app lets her in without an
	// Organization.
	h.exec(`INSERT INTO platform_operator_grants (account_id, granted_by) VALUES ($1, $2)`, dana.accountID, avery.accountID)
	cb := h.signIn(newBrowser(t, h.srv), "invitee")
	wantStatus(t, cb, http.StatusFound)
	if got := cb.Header.Get("Location"); got != h.base+"/" {
		t.Errorf("sign-in with no Organizations lands on %q, want /", got)
	}

	// The Entra tenant rule (#9) still admits whoever TenantPolicy allows.
	h2 := newHarness(t, harnessOptions{pool: h.pool, tenants: allowTenant(member.TenantID)})
	h2.signedIn("member")
}
