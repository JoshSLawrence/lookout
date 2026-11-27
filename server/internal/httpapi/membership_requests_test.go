package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// membershipOrg is a teamOrg with a Mail connection, so Membership request
// emails go out, where Blake owns Payments and Mallory owns Operations.
// Dana is on neither. Mallory's email claim copies Dana's address, so no
// test here emails Mallory.
type membershipOrg struct {
	*teamOrg
	mallory       *browser
	payments, ops api.Team
	orgID         uuid.UUID
}

func newMembershipOrg(t *testing.T) *membershipOrg {
	t.Helper()
	o := &membershipOrg{teamOrg: newTeamOrg(t)}
	h := o.h
	o.mallory = h.join(o.avery, "contoso", "spoofer")
	o.payments = h.createTeam(o.blake, "contoso", "Payments")
	o.ops = h.createTeam(o.mallory, "contoso", "Operations")
	secret := mailSecret
	wantStatus(t, h.call(o.avery, http.MethodPut, "/api/v1/orgs/contoso/mail-connection", mailSettings(&secret)), http.StatusOK)
	if err := h.pool.QueryRow(t.Context(), `SELECT id FROM organizations WHERE slug = 'contoso'`).Scan(&o.orgID); err != nil {
		t.Fatal(err)
	}
	return o
}

func (h *harness) askToJoin(b *browser, teamID uuid.UUID, message string) *response {
	h.t.Helper()
	body := api.CreateMembershipRequestRequest{}
	if message != "" {
		body.Message = &message
	}
	return h.call(b, http.MethodPost, teamPath("contoso", teamID)+"/membership-requests", body)
}

// decideMembershipRequest approves, denies or cancels a Membership
// request.
func (h *harness) decideMembershipRequest(b *browser, id uuid.UUID, action, reason string) *response {
	h.t.Helper()
	var body any
	if action != "cancel" {
		r := api.DecideMembershipRequestRequest{}
		if reason != "" {
			r.Reason = &reason
		}
		body = r
	}
	return h.call(b, http.MethodPost, "/api/v1/orgs/contoso/membership-requests/"+id.String()+"/"+action, body)
}

func (h *harness) membershipRequests(b *browser, query string) []api.MembershipRequest {
	h.t.Helper()
	res := h.get(b.Client, "/api/v1/orgs/contoso/membership-requests?"+query)
	wantStatus(h.t, res, http.StatusOK)
	return decode[api.MembershipRequestList](h.t, res).MembershipRequests
}

// sentTo returns the emails, after delivering every queued event, whose
// subject is subject, by lowercased recipient.
func (h *harness) sentTo(subject string) map[string]string {
	h.t.Helper()
	h.deliverAll()
	out := map[string]string{}
	for _, s := range h.mail.Sent() {
		if s.Message.Subject == subject {
			out[strings.ToLower(s.Message.To)] = s.Message.Text
		}
	}
	return out
}

// requestAudit returns the actions, acting roles and automatic flags of the
// audit entries about a Membership request, oldest first, each related to
// team.
func (h *harness) requestAudit(id, team uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT action || ' as ' || acting_role || coalesce(' automatic=' || (details->>'automatic'), '')
		FROM audit_entries WHERE target_type = 'membership_request' AND target_id = $1 AND team_id = $2 ORDER BY id`, id.String(), team)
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
	if err := rows.Err(); err != nil {
		h.t.Fatal(err)
	}
	return out
}

func findTeam(teams []api.Team, id uuid.UUID) *api.Team {
	for i := range teams {
		if teams[i].Id == id {
			return &teams[i]
		}
	}
	return nil
}

// TestMembershipRequestApproved covers the whole way in: Dana asks to join
// Payments, its Team owner is emailed, and approving adds her as a Team
// member and emails her.
func TestMembershipRequestApproved(t *testing.T) {
	parallel(t)
	o := newMembershipOrg(t)
	h := o.h

	res := h.askToJoin(o.dana, o.payments.Id, "  I'm on the payroll on-call rota.  ")
	wantStatus(t, res, http.StatusCreated)
	r := decode[api.MembershipRequest](t, res)
	if r.Status != api.ClaimRequestStatusPending || r.Message == nil || *r.Message != "I'm on the payroll on-call rota." ||
		r.Team.Id == nil || *r.Team.Id != o.payments.Id || r.Team.Name != "Payments" ||
		r.RequestedBy == nil || r.RequestedBy.Id != o.dana.accountID || r.DecidedAt != nil || r.DecidedBy != nil ||
		!r.CanCancel || r.CanDecide || r.Automatic {
		t.Errorf("Membership request: %+v", r)
	}
	// Only the Team's owner is emailed, not the Organization admin.
	sent := h.sentTo("Dana Invitee asks to join the Payments Team")
	if len(sent) != 1 || sent["blake@contoso.example"] == "" {
		t.Fatalf("the request emailed %v, want only Payments' Team owner", sent)
	}
	if text := sent["blake@contoso.example"]; !strings.Contains(text, "I'm on the payroll on-call rota.") ||
		!strings.Contains(text, h.base+"/o/contoso/requests?kind=membership&teamId="+o.payments.Id.String()) {
		t.Errorf("the request email doesn't give the message and the Requests link:\n%s", text)
	}

	// Asking twice, or for a Team you're on, is refused.
	wantError(t, h.askToJoin(o.dana, o.payments.Id, ""), http.StatusConflict, "membership_request_pending")
	wantError(t, h.askToJoin(o.blake, o.payments.Id, ""), http.StatusConflict, "already_team_member")
	wantError(t, h.askToJoin(o.dana, uuid.New(), ""), http.StatusNotFound, "team_not_found")

	// The Teams list shows Dana her pending request, and nobody else theirs.
	if team := findTeam(decode[api.TeamList](t, h.get(o.dana.Client, "/api/v1/orgs/contoso/teams")).Teams, o.payments.Id); team == nil ||
		team.MyMembershipRequest == nil || team.MyMembershipRequest.Id != r.Id {
		t.Errorf("Dana's view of Payments: %+v", team)
	}
	if team := decode[api.Team](t, h.get(o.dana.Client, teamPath("contoso", o.payments.Id))); team.MyMembershipRequest == nil {
		t.Errorf("Dana's view of the Payments page: %+v", team)
	}
	for _, b := range []*browser{o.blake, o.avery, o.mallory} {
		if team := findTeam(decode[api.TeamList](t, h.get(b.Client, "/api/v1/orgs/contoso/teams")).Teams, o.payments.Id); team.MyMembershipRequest != nil {
			t.Errorf("%s sees a request of their own: %+v", h.meOf(b).Account.DisplayName, team)
		}
	}

	// Who sees it, and who may decide or cancel it.
	for _, tc := range []struct {
		who               *browser
		see               bool
		decide, canCancel bool
	}{
		{o.avery, true, true, false},
		{o.blake, true, true, false},
		{o.dana, true, false, true},
		{o.mallory, false, false, false},
	} {
		got := h.membershipRequests(tc.who, "status=pending")
		name := h.meOf(tc.who).Account.DisplayName
		if !tc.see {
			if len(got) != 0 {
				t.Errorf("%s sees %+v", name, got)
			}
			continue
		}
		if len(got) != 1 || got[0].Id != r.Id || got[0].CanDecide != tc.decide || got[0].CanCancel != tc.canCancel {
			t.Errorf("%s sees %+v, want canDecide %v and canCancel %v", name, got, tc.decide, tc.canCancel)
		}
	}
	if got := h.membershipRequests(o.avery, "teamId="+o.ops.Id.String()); len(got) != 0 {
		t.Errorf("Operations' requests: %+v", got)
	}

	// A Team owner of another Team can't see it, so can't approve, deny or
	// cancel it; nor can a Team member of Payments who isn't a Team owner.
	// The requester sees it, but never decides it.
	for _, action := range []string{"approve", "deny", "cancel"} {
		wantError(t, h.decideMembershipRequest(o.mallory, r.Id, action, ""), http.StatusNotFound, "membership_request_not_found")
	}
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.mallory.accountID, api.TeamRoleMember), http.StatusCreated)
	for _, action := range []string{"approve", "deny", "cancel"} {
		wantError(t, h.decideMembershipRequest(o.mallory, r.Id, action, ""), http.StatusNotFound, "membership_request_not_found")
	}
	wantError(t, h.decideMembershipRequest(o.dana, r.Id, "approve", ""), http.StatusForbidden, "own_request")
	wantError(t, h.decideMembershipRequest(o.dana, r.Id, "deny", ""), http.StatusForbidden, "own_request")
	wantError(t, h.decideMembershipRequest(o.blake, uuid.New(), "approve", ""), http.StatusNotFound, "membership_request_not_found")

	res = h.decideMembershipRequest(o.blake, r.Id, "approve", "Welcome aboard.")
	wantStatus(t, res, http.StatusOK)
	approved := decode[api.MembershipRequest](t, res)
	if approved.Status != api.ClaimRequestStatusApproved || approved.DecidedBy == nil || approved.DecidedBy.Id != o.blake.accountID ||
		approved.Reason == nil || *approved.Reason != "Welcome aboard." || approved.Automatic || approved.DecidedAt == nil ||
		approved.CanDecide || approved.CanCancel {
		t.Errorf("approved: %+v", approved)
	}
	// Dana joined as a Team member, never a Team owner.
	wantRoles(t, h, o.payments.Id, map[uuid.UUID]string{o.blake.accountID: "owner", o.mallory.accountID: "member", o.dana.accountID: "member"})
	if team := findTeam(decode[api.TeamList](t, h.get(o.dana.Client, "/api/v1/orgs/contoso/teams")).Teams, o.payments.Id); team.MyMembershipRequest != nil ||
		team.MyRole == nil || *team.MyRole != api.TeamMyRoleMember {
		t.Errorf("Dana's view of Payments once approved: %+v", team)
	}
	sent = h.sentTo("You've joined the Payments Team")
	if len(sent) != 1 || !strings.Contains(sent["dana@fabrikam.example"], "Blake Member approved") ||
		!strings.Contains(sent["dana@fabrikam.example"], "Welcome aboard.") ||
		!strings.Contains(sent["dana@fabrikam.example"], h.base+"/o/contoso/teams/"+o.payments.Id.String()) {
		t.Errorf("the approval emailed %v, want Dana, with the reason and the Team's link", sent)
	}

	// It's decided now.
	wantError(t, h.decideMembershipRequest(o.blake, r.Id, "deny", ""), http.StatusConflict, "request_decided")
	wantError(t, h.decideMembershipRequest(o.dana, r.Id, "cancel", ""), http.StatusConflict, "request_decided")
	if got := h.membershipRequests(o.dana, "status=decided"); len(got) != 1 || got[0].Id != r.Id || got[0].CanCancel {
		t.Errorf("Dana's decided requests: %+v", got)
	}
	if got := h.membershipRequests(o.dana, ""); len(got) != 0 {
		t.Errorf("Dana's pending requests: %+v", got)
	}

	if got := h.requestAudit(r.Id, o.payments.Id); !slices.Equal(got, []string{
		"membership_request.submitted as organization_member",
		"membership_request.approved as team_owner automatic=false",
	}) {
		t.Errorf("audit = %v", got)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.member_added' AND acting_role = 'team_owner'
		AND team_id = $1 AND details->>'via' = 'membership_request' AND details->>'membershipRequestId' = $2
		AND details->>'role' = 'member'`, o.payments.Id, r.Id.String()); n != 1 {
		t.Errorf("%d team.member_added entries for the approval, want 1", n)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'membership_request.submitted' AND target_id = $1
		AND details->>'message' = 'I''m on the payroll on-call rota.' AND details->>'emailed' = 'true'`, r.Id.String()); n != 1 {
		t.Errorf("the submission's audit entry doesn't record the message: %d", n)
	}

	// The delivery log names both kinds.
	kinds := map[string]bool{}
	for _, d := range h.deliveries(o.avery, "contoso") {
		kinds[string(d.EventKind)] = true
	}
	if !kinds["membership_request_submitted"] || !kinds["membership_request_decided"] {
		t.Errorf("delivery kinds = %v", kinds)
	}
}

// An Organization admin denies a request, with a reason, which is emailed;
// the requester may ask again, emailing nobody within the hour, and
// cancels.
func TestMembershipRequestDeniedAndCancelled(t *testing.T) {
	parallel(t)
	o := newMembershipOrg(t)
	h := o.h

	first := decode[api.MembershipRequest](t, h.askToJoin(o.dana, o.payments.Id, ""))
	if first.Message != nil {
		t.Errorf("no message, but %q", *first.Message)
	}
	res := h.decideMembershipRequest(o.avery, first.Id, "deny", "Payments is for the payroll squad.")
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.MembershipRequest](t, res); got.Status != api.ClaimRequestStatusDenied || got.DecidedBy == nil ||
		got.DecidedBy.Id != o.avery.accountID || got.Reason == nil || got.Automatic {
		t.Errorf("denied: %+v", got)
	}
	sent := h.sentTo("Your request to join the Payments Team was denied")
	if len(sent) != 1 || !strings.Contains(sent["dana@fabrikam.example"], "Payments is for the payroll squad.") {
		t.Errorf("the denial emailed %v, want Dana with the reason", sent)
	}
	wantRoles(t, h, o.payments.Id, map[uuid.UUID]string{o.blake.accountID: "owner"})

	// Asking again is allowed, but within the hour emails nobody.
	res = h.askToJoin(o.dana, o.payments.Id, "Please reconsider.")
	wantStatus(t, res, http.StatusCreated)
	second := decode[api.MembershipRequest](t, res)
	if sent := h.sentTo("Dana Invitee asks to join the Payments Team"); len(sent) != 1 {
		t.Errorf("asking again within the hour emailed again: %v", sent)
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'membership_request.submitted' AND details->>'emailed' = 'false'`); n != 1 {
		t.Errorf("%d submissions audited as not emailed, want 1", n)
	}

	// Only Dana may cancel it, and cancelling emails nobody. Its Team owner
	// and the Organization admin see it; anyone else can't.
	wantError(t, h.decideMembershipRequest(o.blake, second.Id, "cancel", ""), http.StatusForbidden, "not_requester")
	wantError(t, h.decideMembershipRequest(o.avery, second.Id, "cancel", ""), http.StatusForbidden, "not_requester")
	wantError(t, h.decideMembershipRequest(o.mallory, second.Id, "cancel", ""), http.StatusNotFound, "membership_request_not_found")
	before := len(h.mail.Sent())
	res = h.decideMembershipRequest(o.dana, second.Id, "cancel", "")
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.MembershipRequest](t, res); got.Status != api.ClaimRequestStatusCancelled || got.Automatic || got.CanCancel ||
		got.DecidedBy == nil || got.DecidedBy.Id != o.dana.accountID {
		t.Errorf("cancelled: %+v", got)
	}
	h.deliverAll()
	if n := len(h.mail.Sent()); n != before {
		t.Errorf("cancelling sent %d emails", n-before)
	}
	// Decided, newest first, for the Team owner too.
	if got := h.membershipRequests(o.blake, "status=decided&teamId="+o.payments.Id.String()); len(got) != 2 || got[0].Id != second.Id || got[1].Id != first.Id {
		t.Errorf("Payments' decided requests: %+v", got)
	}

	if got := h.requestAudit(first.Id, o.payments.Id); !slices.Equal(got, []string{
		"membership_request.submitted as organization_member",
		"membership_request.denied as organization_admin automatic=false",
	}) {
		t.Errorf("audit of the denied request = %v", got)
	}
	if got := h.requestAudit(second.Id, o.payments.Id); !slices.Equal(got, []string{
		"membership_request.submitted as organization_member",
		"membership_request.cancelled as organization_member automatic=false",
	}) {
		t.Errorf("audit of the cancelled request = %v", got)
	}
}

// Organization admins add themselves to Teams rather than asking, and
// nobody decides their own request, even after becoming an Organization
// admin since asking.
func TestNoOneDecidesTheirOwnMembershipRequest(t *testing.T) {
	parallel(t)
	o := newMembershipOrg(t)
	h := o.h

	res := h.askToJoin(o.avery, o.payments.Id, "")
	wantError(t, res, http.StatusConflict, "admin_can_join_directly")
	if msg := decode[api.Error](t, res).Message; !strings.Contains(msg, "add themselves to a Team directly") {
		t.Errorf("message = %q", msg)
	}
	if n := h.count(`SELECT count(*) FROM membership_requests`); n != 0 {
		t.Errorf("%d Membership requests, want none", n)
	}

	r := decode[api.MembershipRequest](t, h.askToJoin(o.dana, o.payments.Id, ""))
	wantStatus(t, h.setRole(o.avery, "contoso", o.dana.accountID, api.RoleAdmin), http.StatusOK)
	got := h.membershipRequests(o.dana, "status=pending")
	if len(got) != 1 || got[0].Id != r.Id || !got[0].CanCancel {
		t.Fatalf("Dana's view as Organization admin: %+v", got)
	}
	wantError(t, h.decideMembershipRequest(o.dana, r.Id, "approve", ""), http.StatusForbidden, "own_request")
	wantError(t, h.decideMembershipRequest(o.dana, r.Id, "deny", ""), http.StatusForbidden, "own_request")
	wantRoles(t, h, o.payments.Id, map[uuid.UUID]string{o.blake.accountID: "owner"})
	// She may still cancel it, as any requester may.
	wantStatus(t, h.decideMembershipRequest(o.dana, r.Id, "cancel", ""), http.StatusOK)
}

// Adding the requester to the Team directly, as a Team member or as a
// replacement Team owner, approves their pending request automatically and
// emails them.
func TestMembershipRequestApprovedByJoiningDirectly(t *testing.T) {
	parallel(t)
	o := newMembershipOrg(t)
	h := o.h

	r := decode[api.MembershipRequest](t, h.askToJoin(o.dana, o.payments.Id, ""))
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, o.dana.accountID, api.TeamRoleMember), http.StatusCreated)
	got := h.membershipRequests(o.dana, "status=decided")
	if len(got) != 1 || got[0].Id != r.Id || got[0].Status != api.ClaimRequestStatusApproved || !got[0].Automatic ||
		got[0].Reason == nil || *got[0].Reason != "Added to the Team by Blake Member." || got[0].DecidedBy == nil || got[0].DecidedBy.Id != o.blake.accountID {
		t.Errorf("Dana's request once she was added: %+v", got)
	}
	sent := h.sentTo("You've joined the Payments Team")
	if text := sent["dana@fabrikam.example"]; len(sent) != 1 || !strings.Contains(text, "Blake Member added you") ||
		strings.Count(text, "Blake Member") != 1 {
		t.Errorf("being added emailed %v, want Dana told once who added her", sent)
	}
	if got := h.requestAudit(r.Id, o.payments.Id); !slices.Equal(got, []string{
		"membership_request.submitted as organization_member",
		"membership_request.approved as team_owner automatic=true",
	}) {
		t.Errorf("audit = %v", got)
	}
	// Only the direct addition is audited as team.member_added.
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'team.member_added' AND team_id = $1 AND details->>'accountId' = $2`,
		o.payments.Id, o.dana.accountID.String()); n != 1 {
		t.Errorf("%d team.member_added entries, want 1", n)
	}

	// Dana asks to join Operations; Mallory leaves it, naming Dana its
	// Team owner in her place.
	r = decode[api.MembershipRequest](t, h.askToJoin(o.dana, o.ops.Id, ""))
	wantStatus(t, h.removeTeamMember(o.mallory, "contoso", o.ops.Id, o.mallory.accountID, &o.dana.accountID), http.StatusNoContent)
	wantRoles(t, h, o.ops.Id, map[uuid.UUID]string{o.dana.accountID: "owner"})
	if got := h.membershipRequests(o.dana, "status=decided&teamId="+o.ops.Id.String()); len(got) != 1 || got[0].Id != r.Id ||
		got[0].Status != api.ClaimRequestStatusApproved || !got[0].Automatic {
		t.Errorf("Dana's request to join Operations once she took it over: %+v", got)
	}
	if sent := h.sentTo("You've joined the Operations Team"); len(sent) != 1 {
		t.Errorf("taking over emailed %v, want Dana", sent)
	}
	if got := h.membershipRequests(o.avery, "status=pending"); len(got) != 0 {
		t.Errorf("pending requests left: %+v", got)
	}
}

// Deleting the Team cancels its pending requests, and its name stays on
// them.
func TestMembershipRequestCancelledWithItsTeam(t *testing.T) {
	parallel(t)
	o := newMembershipOrg(t)
	h := o.h

	r := decode[api.MembershipRequest](t, h.askToJoin(o.dana, o.payments.Id, "Let me in"))
	h.deliverAll()
	before := len(h.mail.Sent())
	wantStatus(t, h.call(o.blake, http.MethodPost, teamPath("contoso", o.payments.Id)+"/delete", api.DeleteTeamRequest{ConfirmName: "Payments"}),
		http.StatusNoContent)
	got := h.membershipRequests(o.dana, "status=decided")
	if len(got) != 1 || got[0].Id != r.Id || got[0].Status != api.ClaimRequestStatusCancelled || !got[0].Automatic ||
		got[0].Team.Id != nil || got[0].Team.Name != "Payments" || got[0].Reason == nil || *got[0].Reason != "The Team was deleted." {
		t.Errorf("Dana's request once Payments was deleted: %+v", got)
	}
	h.deliverAll()
	if n := len(h.mail.Sent()); n != before {
		t.Errorf("deleting the Team emailed %d people about the request", n-before)
	}
	if got := h.requestAudit(r.Id, o.payments.Id); !slices.Equal(got, []string{
		"membership_request.submitted as organization_member",
		"membership_request.cancelled as team_owner automatic=true",
	}) {
		t.Errorf("audit = %v", got)
	}
}

// Removing the requester from the Organization cancels their pending
// requests.
func TestMembershipRequestCancelledWhenTheRequesterLeaves(t *testing.T) {
	parallel(t)
	o := newMembershipOrg(t)
	h := o.h

	toPayments := decode[api.MembershipRequest](t, h.askToJoin(o.dana, o.payments.Id, ""))
	toOps := decode[api.MembershipRequest](t, h.askToJoin(o.dana, o.ops.Id, ""))
	wantStatus(t, h.call(o.avery, http.MethodDelete, "/api/v1/orgs/contoso/members/"+o.dana.accountID.String(), nil), http.StatusNoContent)

	got := h.membershipRequests(o.avery, "status=decided")
	if len(got) != 2 {
		t.Fatalf("decided requests: %+v", got)
	}
	for _, r := range got {
		if r.Status != api.ClaimRequestStatusCancelled || !r.Automatic || r.Reason == nil || *r.Reason != "No longer a member of the Organization." ||
			r.RequestedBy == nil || r.RequestedBy.Id != o.dana.accountID || r.DecidedBy == nil || r.DecidedBy.Id != o.avery.accountID {
			t.Errorf("a request of Dana's once she left: %+v", r)
		}
	}
	for _, r := range []struct{ id, team uuid.UUID }{{toPayments.Id, o.payments.Id}, {toOps.Id, o.ops.Id}} {
		if got := h.requestAudit(r.id, r.team); !slices.Equal(got, []string{
			"membership_request.submitted as organization_member",
			"membership_request.cancelled as organization_admin automatic=true",
		}) {
			t.Errorf("audit = %v", got)
		}
	}
	// Dana can't see the Organization any more, let alone her requests.
	wantStatus(t, h.get(o.dana.Client, "/api/v1/orgs/contoso/membership-requests"), http.StatusNotFound)
	// Her Team owner can still see who asked.
	if got := h.membershipRequests(o.blake, "status=decided"); len(got) != 1 || got[0].RequestedBy == nil {
		t.Errorf("Blake's view: %+v", got)
	}
}

// Claim requests and Membership requests share one budget of 10 an hour
// for each Account in an Organization.
func TestMembershipRequestBudget(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	// Avery owns Platform, for Blake and Dana to ask to join.
	platform := h.createTeam(o.avery, "contoso", "Platform")

	// Blake has asked for 9 things this hour: 5 claim requests and 4
	// Membership requests.
	h.exec(`INSERT INTO claim_requests (organization_id, app_registration_id, team_id, team_name, requested_by, justification, status, decided_at)
		SELECT $1, $2, $3, 'Payments', $4, 'Earlier', 'cancelled', now() FROM generate_series(1, 5)`,
		o.orgID, o.payroll.Id, o.payments.Id, o.blake.accountID)
	h.exec(`INSERT INTO membership_requests (organization_id, team_id, team_name, requested_by, status, decided_at)
		SELECT $1, $2, 'Operations', $3, 'cancelled', now() FROM generate_series(1, 4)`,
		o.orgID, o.ops.Id, o.blake.accountID)
	// The 10th is fine; the 11th, of either kind, is refused.
	wantStatus(t, h.askToJoin(o.blake, platform.Id, ""), http.StatusCreated)
	res := h.askToJoin(o.blake, o.ops.Id, "")
	wantError(t, res, http.StatusTooManyRequests, "membership_requests_rate_limited")
	if res.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	wantError(t, h.requestClaim(o.blake, o.export.Id, o.payments.Id, "One too many"), http.StatusTooManyRequests, "claim_requests_rate_limited")
	// Dana's budget is her own.
	wantStatus(t, h.askToJoin(o.dana, platform.Id, ""), http.StatusCreated)
	// An hour on, Blake may ask again.
	h.exec(`UPDATE claim_requests SET created_at = created_at - interval '61 minutes' WHERE requested_by = $1`, o.blake.accountID)
	h.exec(`UPDATE membership_requests SET created_at = created_at - interval '61 minutes' WHERE requested_by = $1`, o.blake.accountID)
	wantStatus(t, h.askToJoin(o.blake, o.ops.Id, ""), http.StatusCreated)
}

func TestMembershipRequestValidation(t *testing.T) {
	parallel(t)
	o := newMembershipOrg(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	dana := h.signedIn("invitee")
	avery := h.signedIn("operator")
	path := teamPath("contoso", o.payments.Id) + "/membership-requests"

	wantError(t, h.call(dana, http.MethodPost, path, api.CreateMembershipRequestRequest{Message: ptr(strings.Repeat("é", 2001))}),
		http.StatusBadRequest, "bad_request")
	wantError(t, h.call(dana, http.MethodPost, path, api.CreateMembershipRequestRequest{Message: ptr("nul \x00 byte")}),
		http.StatusBadRequest, "bad_request")
	// A blank message is no message.
	res := h.call(dana, http.MethodPost, path, api.CreateMembershipRequestRequest{Message: ptr("   ")})
	wantStatus(t, res, http.StatusCreated)
	r := decode[api.MembershipRequest](t, res)
	if r.Message != nil {
		t.Errorf("message %q, want none", *r.Message)
	}
	long := strings.Repeat("x", 2001)
	wantError(t, h.call(avery, http.MethodPost, "/api/v1/orgs/contoso/membership-requests/"+r.Id.String()+"/deny",
		api.DecideMembershipRequestRequest{Reason: &long}), http.StatusBadRequest, "bad_request")
	for _, q := range []string{"status=open", "limit=0", "limit=501", "teamId=nope"} {
		if res := h.get(avery.Client, "/api/v1/orgs/contoso/membership-requests?"+q); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", q, res.StatusCode)
		}
	}
}

// Claim requests say who may decide and cancel them, as Membership requests
// do.
func TestClaimRequestsSayWhoMayAct(t *testing.T) {
	parallel(t)
	o := newClaimsOrg(t)
	h := o.h
	r := decode[api.ClaimRequest](t, h.requestClaim(o.blake, o.export.Id, o.payments.Id, "Ours"))
	if !r.CanCancel || r.CanDecide {
		t.Errorf("Blake's own request: %+v", r)
	}
	for _, tc := range []struct {
		who               *browser
		decide, canCancel bool
	}{
		{o.avery, true, false},
		{o.blake, false, true},
	} {
		got := h.claimRequests(tc.who, "status=pending")
		if len(got) != 1 || got[0].CanDecide != tc.decide || got[0].CanCancel != tc.canCancel {
			t.Errorf("%s sees %+v, want canDecide %v and canCancel %v", h.meOf(tc.who).Account.DisplayName, got, tc.decide, tc.canCancel)
		}
	}
	decided := decode[api.ClaimRequest](t, h.decideClaimRequest(o.avery, r.Id, "deny", ""))
	if decided.CanDecide || decided.CanCancel {
		t.Errorf("a denied claim request may still be acted on: %+v", decided)
	}
}
