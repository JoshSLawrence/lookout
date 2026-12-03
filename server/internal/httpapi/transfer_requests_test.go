package httpapi_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
)

// Transfer requests (#408, slice 3): a Team owner of the Team that claims
// an app registration, who can't manage the receiving Team, asks it to
// take the app registration, and a Team owner of the receiving Team, or an
// Organization admin, accepts or declines.

func transferRequestPath(id uuid.UUID) string {
	return "/api/v1/orgs/contoso/transfer-requests/" + id.String()
}

// sendTransfer previews transferring the app registration to the Team as
// b and confirms it, with note, and fails the test unless it becomes a
// Transfer request, which it returns.
func (o *bindingsOrg) sendTransfer(b *browser, appID, teamID uuid.UUID, note string) api.TransferRequest {
	o.h.t.Helper()
	p := o.transferPreview(b, appID, teamID)
	res := o.h.call(b, http.MethodPost, appPath(appID)+"/transfer",
		api.TransferAppRegistrationRequest{TeamId: teamID, Fingerprint: p.Fingerprint, Note: &note})
	wantStatus(o.h.t, res, http.StatusOK)
	got := decode[api.TransferResult](o.h.t, res)
	if got.Outcome != api.TransferOutcomeRequested || got.TransferRequest == nil {
		o.h.t.Fatalf("the transfer didn't become a request: %+v", got)
	}
	return *got.TransferRequest
}

func (o *bindingsOrg) transferRequestPreview(b *browser, id uuid.UUID) *response {
	o.h.t.Helper()
	return o.h.get(b.Client, transferRequestPath(id)+"/preview")
}

func (o *bindingsOrg) acceptTransfer(b *browser, id uuid.UUID, fingerprint string) *response {
	o.h.t.Helper()
	return o.h.call(b, http.MethodPost, transferRequestPath(id)+"/accept", api.AcceptTransferRequestRequest{Fingerprint: fingerprint})
}

// acceptTransferNow previews the Transfer request as b and accepts it.
func (o *bindingsOrg) acceptTransferNow(b *browser, id uuid.UUID) *response {
	o.h.t.Helper()
	res := o.transferRequestPreview(b, id)
	wantStatus(o.h.t, res, http.StatusOK)
	return o.acceptTransfer(b, id, decode[api.TransferPreview](o.h.t, res).Fingerprint)
}

func (o *bindingsOrg) declineTransfer(b *browser, id uuid.UUID, reason string) *response {
	o.h.t.Helper()
	return o.h.call(b, http.MethodPost, transferRequestPath(id)+"/decline", api.DeclineTransferRequestRequest{Reason: &reason})
}

func (o *bindingsOrg) cancelTransfer(b *browser, id uuid.UUID) *response {
	o.h.t.Helper()
	return o.h.call(b, http.MethodPost, transferRequestPath(id)+"/cancel", nil)
}

// requestsTab lists a tab of the Requests view as b, of Transfer requests.
func (o *bindingsOrg) transfersOn(b *browser, tab string) []api.TransferRequest {
	o.h.t.Helper()
	res := o.h.get(b.Client, "/api/v1/orgs/contoso/requests?kind=transfer&tab="+tab)
	wantStatus(o.h.t, res, http.StatusOK)
	var out []api.TransferRequest
	for _, r := range decode[api.RequestList](o.h.t, res).Requests {
		if r.Kind != api.Transfer || r.TransferRequest == nil {
			o.h.t.Fatalf("a %s request on the Transfer requests' list", r.Kind)
		}
		out = append(out, *r.TransferRequest)
	}
	return out
}

// TestTransferRequest covers a Team owner of Payments alone transferring
// HR Portal to Operations: the preview leaves out what Operations' defaults
// do (the owner's decision, 3 Dec 2026), the transfer becomes a Transfer
// request with a note, Operations' Team owner is emailed and sees it in To
// decide with every setting that changes, and accepting it transfers the
// app registration as a transfer at once does.
func TestTransferRequest(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	v := o.paymentsVault(selectedTeams(o.payments.Id))
	b := o.onVault(v)
	wantStatus(t, o.putHR(o.blake, b, api.UpdateRotationBindingRequest{
		RegisteredVaultId: &v.Id, Overrides: &api.BindingOverrides{HeadsUpOffsetDays: new(45)},
	}), http.StatusOK)
	o.lockedOperations()

	// What Blake, who can't manage Operations, sees.
	p := o.transferPreview(o.blake, o.hr.Id, o.ops.Id)
	if p.Immediate || p.SettingsShown || len(p.Blocked) != 0 || len(p.Bindings) != 1 || p.Bindings[0].Id != b.Id {
		t.Fatalf("the sender's preview: %+v", p)
	}
	if c := p.Bindings[0]; len(c.Changes) != 0 || c.VaultShared != nil || c.RegisteredVault == nil {
		t.Errorf("the sender sees what Operations' defaults or vault sharing do: %+v", c)
	}

	r := o.sendTransfer(o.blake, o.hr.Id, o.ops.Id, "Operations runs the HR job now.")
	if r.Status != api.TransferRequestStatusPending || r.FromTeam.Name != "Payments" || r.ToTeam.Name != "Operations" ||
		r.Note == nil || *r.Note != "Operations runs the HR job now." || !r.CanCancel || r.CanDecide {
		t.Fatalf("the request: %+v", r)
	}
	if n := h.count(`SELECT count(*) FROM claims WHERE app_registration_id = $1 AND team_id = $2`, o.hr.Id, o.payments.Id); n != 1 {
		t.Fatal("sending a Transfer request moved the claim")
	}
	if got := h.mailTo("wants to transfer Contoso HR Portal"); !slices.Equal(got, []string{h.emailOf(o.dana.accountID)}) {
		t.Errorf("the request emailed %v, want Operations' Team owner", got)
	}
	// Its page says it's pending, to anyone; its note only to who may see it.
	if d := h.appRegistration(o.blake, "contoso", o.hr.Id); d.PendingTransfer == nil || d.PendingTransfer.Id != r.Id ||
		d.PendingTransfer.Note == nil {
		t.Errorf("Blake's page's pending transfer: %+v", d.PendingTransfer)
	}
	outsider := h.join(o.avery, "contoso", "spoofer")
	if d := h.appRegistration(outsider, "contoso", o.hr.Id); d.PendingTransfer == nil || d.PendingTransfer.Note != nil ||
		d.PendingTransfer.CanCancel || d.PendingTransfer.CanDecide {
		t.Errorf("an outsider's page's pending transfer: %+v", d.PendingTransfer)
	}
	// Requests: Blake's to cancel, Dana's to decide, Avery's too.
	if got := o.transfersOn(o.blake, "yours"); len(got) != 1 || got[0].Id != r.Id {
		t.Errorf("Blake's Yours: %+v", got)
	}
	if got := o.transfersOn(o.dana, "decide"); len(got) != 1 || !got[0].CanDecide || got[0].CanCancel {
		t.Errorf("Dana's To decide: %+v", got)
	}
	if got := o.transfersOn(o.avery, "decide"); len(got) != 1 || !got[0].CanDecide || !got[0].CanCancel {
		t.Errorf("Avery's To decide: %+v", got)
	}
	if got := o.transfersOn(outsider, "teams"); len(got) != 0 {
		t.Errorf("an outsider sees %+v", got)
	}
	res := h.get(o.dana.Client, "/api/v1/orgs/contoso/requests/counts?teamId="+o.ops.Id.String())
	wantStatus(t, res, http.StatusOK)
	if c := decode[api.RequestCounts](t, res); c.ToDecide != 1 {
		t.Errorf("Dana's count for Operations: %+v", c)
	}
	res = h.get(o.blake.Client, "/api/v1/orgs/contoso/requests?tab=yours&q=operations")
	wantStatus(t, res, http.StatusOK)
	if l := decode[api.RequestList](t, res); l.Total != 1 {
		t.Errorf("a search for the receiving Team found %d", l.Total)
	}

	// What Dana sees before accepting: everything.
	res = o.transferRequestPreview(o.dana, r.Id)
	wantStatus(t, res, http.StatusOK)
	full := decode[api.TransferPreview](t, res)
	if !full.SettingsShown || len(full.Bindings) != 1 || len(full.Bindings[0].Changes) != 2 || full.Bindings[0].VaultShared == nil {
		t.Fatalf("the accepter's preview: %+v", full)
	}

	res = o.acceptTransfer(o.dana, r.Id, full.Fingerprint)
	wantStatus(t, res, http.StatusOK)
	done := decode[api.TransferResult](t, res)
	if done.Outcome != api.TransferOutcomeTransferred || done.TransferRequest == nil ||
		done.TransferRequest.Status != api.TransferRequestStatusAccepted || done.AppRegistration.PendingTransfer != nil {
		t.Errorf("the acceptance: %+v", done)
	}
	if n := h.count(`SELECT count(*) FROM claims WHERE app_registration_id = $1 AND team_id = $2 AND method = 'transfer' AND claimed_by = $3`,
		o.hr.Id, o.ops.Id, o.dana.accountID); n != 1 {
		t.Error("the claim isn't Operations', by Dana's transfer")
	}
	if n := h.count(`SELECT count(*) FROM rotation_bindings WHERE id = $1 AND heads_up_offset_days IS NULL`, b.Id); n != 1 {
		t.Error("the own value Operations Locks wasn't cleared")
	}
	for action, where := range map[string]string{
		"transfer_request.submitted":   `AND acting_role = 'team_owner' AND details->>'note' = 'Operations runs the HR job now.'`,
		"transfer_request.accepted":    `AND acting_role = 'team_owner'`,
		"app_registration.transferred": `AND details->>'method' = 'transfer_request' AND details->>'transferRequestId' = '` + r.Id.String() + `'`,
	} {
		if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = $1 AND team_id = $2 AND other_team_id = $3 `+where,
			action, o.ops.Id, o.payments.Id); n != 1 {
			t.Errorf("%d %s entries in both Teams' Activity, want 1", n, action)
		}
	}
	blake, dana := h.emailOf(o.blake.accountID), h.emailOf(o.dana.accountID)
	if got := h.mailTo("now belongs to Operations"); !slices.Equal(got, []string{blake, dana}) && !slices.Equal(got, []string{dana, blake}) {
		t.Errorf("the transfer emailed %v, want each Team's Team owner", got)
	}
	// The app registration's Activity, and each Team's, have the request's
	// entries.
	res = h.get(o.dana.Client, appPath(o.hr.Id)+"/activity?action=transfer_request.submitted")
	wantStatus(t, res, http.StatusOK)
	if page := decode[api.AuditPage](t, res); len(page.Entries) != 1 {
		t.Errorf("%d submitted entries in the app registration's Activity, want 1", len(page.Entries))
	}
	res = h.get(o.blake.Client, teamPath("contoso", o.payments.Id)+"/activity?action=transfer_request.accepted")
	wantStatus(t, res, http.StatusOK)
	if page := decode[api.AuditPage](t, res); len(page.Entries) != 1 {
		t.Errorf("%d accepted entries in Payments' Activity, want 1", len(page.Entries))
	}
}

// TestTransferRequestAuthorization covers who may do what with a Transfer
// request: its sender and the giving Team's owners cancel it, the
// receiving Team's owners and Organization admins accept or decline it,
// and anyone on neither Team doesn't see it at all.
func TestTransferRequestAuthorization(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	wantStatus(t, o.onHR(o.blake, api.CreateRotationBindingRequest{}), http.StatusCreated)
	outsider := h.join(o.avery, "contoso", "spoofer")
	// Mallory is a Team member of Operations, not a Team owner, for the
	// second half; at first she's on no Team.
	wantError(t, h.get(outsider.Client, transferPreviewPath(o.hr.Id, o.ops.Id)), http.StatusForbidden, "forbidden")
	wantError(t, o.transfer(outsider, o.hr.Id, o.ops.Id, "x"), http.StatusForbidden, "forbidden")
	// Dana owns only the receiving Team.
	wantError(t, h.get(o.dana.Client, transferPreviewPath(o.hr.Id, o.ops.Id)), http.StatusForbidden, "forbidden")

	// A note too long for the API, as a client that skips its schema sends it.
	p := o.transferPreview(o.blake, o.hr.Id, o.ops.Id)
	loose := newHarness(t, harnessOptions{invalidRequests: true, pool: h.pool})
	long := strings.Repeat("é", 2001)
	wantError(t, loose.call(loose.signedIn("member"), http.MethodPost, appPath(o.hr.Id)+"/transfer",
		api.TransferAppRegistrationRequest{TeamId: o.ops.Id, Fingerprint: p.Fingerprint, Note: &long}), http.StatusBadRequest, "bad_request")
	// The sender's fingerprint is of what they see.
	wantError(t, o.transfer(o.blake, o.hr.Id, o.ops.Id, "stale"), http.StatusConflict, "transfer_changed")
	r := o.sendTransfer(o.blake, o.hr.Id, o.ops.Id, "")
	if r.Note != nil {
		t.Errorf("an empty note is %q", *r.Note)
	}

	// While it's pending, nothing else transfers it, not even an admin.
	wantError(t, h.get(o.blake.Client, transferPreviewPath(o.hr.Id, o.ops.Id)), http.StatusConflict, "transfer_pending")
	wantError(t, h.get(o.avery.Client, transferPreviewPath(o.hr.Id, o.ops.Id)), http.StatusConflict, "transfer_pending")
	wantError(t, o.transfer(o.avery, o.hr.Id, o.ops.Id, p.Fingerprint), http.StatusConflict, "transfer_pending")

	// An outsider doesn't see it.
	for _, res := range []*response{
		o.transferRequestPreview(outsider, r.Id), o.acceptTransfer(outsider, r.Id, "x"),
		o.declineTransfer(outsider, r.Id, ""), o.cancelTransfer(outsider, r.Id),
	} {
		wantError(t, res, http.StatusNotFound, "transfer_request_not_found")
	}
	// The sender can't decide it; the receiving Team's owner can't cancel it.
	wantError(t, o.transferRequestPreview(o.blake, r.Id), http.StatusForbidden, "forbidden")
	wantError(t, o.acceptTransfer(o.blake, r.Id, "x"), http.StatusForbidden, "forbidden")
	wantError(t, o.declineTransfer(o.blake, r.Id, ""), http.StatusForbidden, "forbidden")
	wantError(t, o.cancelTransfer(o.dana, r.Id), http.StatusForbidden, "forbidden")
	// A Team member of the receiving Team sees it, and can't decide it.
	wantStatus(t, h.addTeamMember(o.dana, "contoso", o.ops.Id, outsider.accountID, api.TeamRoleMember), http.StatusCreated)
	if got := o.transfersOn(outsider, "teams"); len(got) != 1 || got[0].CanDecide || got[0].CanCancel {
		t.Errorf("a Team member of Operations' Teams tab: %+v", got)
	}
	wantError(t, o.transferRequestPreview(outsider, r.Id), http.StatusForbidden, "forbidden")
	wantError(t, o.acceptTransfer(o.dana, uuid.New(), "x"), http.StatusNotFound, "transfer_request_not_found")

	// Accepting with a stale preview changes nothing.
	res := o.transferRequestPreview(o.dana, r.Id)
	wantStatus(t, res, http.StatusOK)
	stale := decode[api.TransferPreview](t, res).Fingerprint
	wantStatus(t, o.setTeamDefaults(o.dana, o.ops.Id, api.TeamDefaultValues{LifetimeDays: new(90)}), http.StatusOK)
	wantError(t, o.acceptTransfer(o.dana, r.Id, stale), http.StatusConflict, "transfer_changed")

	// Dana declines it, with a reason: Payments' owners are told.
	res = o.declineTransfer(o.dana, r.Id, "We don't run this service.")
	wantStatus(t, res, http.StatusOK)
	if got := decode[api.TransferRequest](t, res); got.Status != api.TransferRequestStatusDeclined || got.Reason == nil ||
		got.DecidedBy == nil || got.DecidedBy.Id != o.dana.accountID {
		t.Errorf("the declined request: %+v", got)
	}
	if got := h.mailTo("Operations declined Contoso HR Portal"); !slices.Equal(got, []string{h.emailOf(o.blake.accountID)}) {
		t.Errorf("the decline emailed %v, want Payments' Team owner", got)
	}
	wantError(t, o.acceptTransfer(o.avery, r.Id, "x"), http.StatusConflict, "transfer_request_decided")
	wantError(t, o.transferRequestPreview(o.dana, r.Id), http.StatusConflict, "transfer_request_decided")
	wantError(t, o.cancelTransfer(o.blake, r.Id), http.StatusConflict, "transfer_request_decided")
	if n := h.count(`SELECT count(*) FROM claims WHERE app_registration_id = $1 AND team_id = $2`, o.hr.Id, o.payments.Id); n != 1 {
		t.Fatal("a declined request moved the claim")
	}

	// Its sender cancels the next one; an Organization admin accepts the
	// one after.
	r = o.sendTransfer(o.blake, o.hr.Id, o.ops.Id, "")
	wantStatus(t, o.cancelTransfer(o.blake, r.Id), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'transfer_request.cancelled' AND target_id = $1
		AND acting_role = 'organization_member' AND NOT (details ? 'automatic')`, r.Id.String()); n != 1 {
		t.Errorf("%d cancelled entries by the sender, want 1", n)
	}
	r = o.sendTransfer(o.blake, o.hr.Id, o.ops.Id, "")
	wantStatus(t, o.acceptTransferNow(o.avery, r.Id), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'transfer_request.accepted' AND target_id = $1
		AND acting_role = 'organization_admin'`, r.Id.String()); n != 1 {
		t.Errorf("%d accepted entries by the admin, want 1", n)
	}
	// Another Team owner of the giving Team, who didn't send it, may cancel
	// it too.
	r = o.sendTransfer(o.blake, o.build.Id, o.ops.Id, "")
	wantStatus(t, h.addTeamMember(o.blake, "contoso", o.payments.Id, outsider.accountID, api.TeamRoleOwner), http.StatusCreated)
	wantStatus(t, o.cancelTransfer(outsider, r.Id), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'transfer_request.cancelled' AND target_id = $1
		AND acting_role = 'team_owner' AND actor_account_id = $2`, r.Id.String(), outsider.accountID); n != 1 {
		t.Errorf("%d cancelled entries by the giving Team's other owner, want 1", n)
	}
}

// TestTransferRequestCancelledAutomatically covers what cancels a pending
// Transfer request with no one asking: releasing the app registration, and
// deleting either Team, each telling the giving Team's owners; and
// dropping an app registration deleted in Entra.
func TestTransferRequestCancelledAutomatically(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h

	r := o.sendTransfer(o.blake, o.hr.Id, o.ops.Id, "")
	wantStatus(t, h.release(o.blake, o.hr.Id), http.StatusOK)
	if n := h.count(`SELECT count(*) FROM transfer_requests WHERE id = $1 AND status = 'cancelled' AND automatic
		AND reason = 'The app registration was released.'`, r.Id); n != 1 {
		t.Error("releasing didn't cancel the request")
	}
	if got := h.mailTo("Transfer request cancelled: Contoso HR Portal"); !slices.Equal(got, []string{h.emailOf(o.blake.accountID)}) {
		t.Errorf("the cancellation emailed %v", got)
	}

	// The receiving Team deleted.
	r = o.sendTransfer(o.blake, o.build.Id, o.ops.Id, "")
	wantStatus(t, h.call(o.dana, http.MethodPost, teamPath("contoso", o.ops.Id)+"/delete", api.DeleteTeamRequest{ConfirmName: "Operations"}),
		http.StatusNoContent)
	if n := h.count(`SELECT count(*) FROM transfer_requests WHERE id = $1 AND status = 'cancelled' AND automatic
		AND reason = 'The Operations Team was deleted.' AND to_team_id IS NULL AND to_team_name = 'Operations'`, r.Id); n != 1 {
		t.Error("deleting the receiving Team didn't cancel the request")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'transfer_request.cancelled' AND target_id = $1
		AND details->>'automatic' = 'true' AND team_id = $2 AND other_team_id = $3`, r.Id.String(), o.ops.Id, o.payments.Id); n != 1 {
		t.Errorf("%d automatic cancelled entries, want 1", n)
	}

	// The giving Team deleted.
	billing := h.createTeam(o.dana, "contoso", "Billing")
	r = o.sendTransfer(o.blake, o.build.Id, billing.Id, "")
	wantStatus(t, h.call(o.blake, http.MethodPost, teamPath("contoso", o.payments.Id)+"/delete", api.DeleteTeamRequest{ConfirmName: "Payments"}),
		http.StatusNoContent)
	if n := h.count(`SELECT count(*) FROM transfer_requests WHERE id = $1 AND status = 'cancelled' AND automatic
		AND reason = 'The Payments Team was deleted.' AND from_team_id IS NULL`, r.Id); n != 1 {
		t.Error("deleting the giving Team didn't cancel the request")
	}

	// An app registration Lookout drops goes with its request, whose
	// cancellation the audit log keeps.
	wantStatus(t, h.claim(o.avery, o.export.Id, billing.Id), http.StatusOK)
	ops := h.createTeam(o.blake, "contoso", "Operations again")
	r = o.sendTransfer(o.dana, o.export.Id, ops.Id, "")
	h.exec(`UPDATE app_registrations SET deleted_in_entra_at = now() - interval '31 days' WHERE id = $1`, o.export.Id)
	if _, err := h.syncer.DropDeleted(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := h.count(`SELECT count(*) FROM transfer_requests WHERE id = $1`, r.Id); n != 0 {
		t.Error("the request outlived its app registration")
	}
	if n := h.count(`SELECT count(*) FROM audit_entries WHERE action = 'transfer_request.cancelled' AND target_id = $1
		AND actor_account_id IS NULL AND team_id = $2 AND other_team_id = $3`, r.Id.String(), ops.Id, billing.Id); n != 1 {
		t.Errorf("%d cancelled entries for the dropped app registration's request, want 1", n)
	}
}

// TestTransferRequestRaces covers accepting a Transfer request while its
// app registration is released, it's cancelled, or either Team is deleted,
// each from its own request: each locks the Organization first, so one
// waits for the other, in either order, with no deadlock, and the second
// sees what the first did.
func TestTransferRequestRaces(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		// other is the change racing the acceptance.
		other func(o *bindingsOrg, r api.TransferRequest) *response
		// status is what it answers going first, or second; and
		// acceptSecond what the acceptance answers after it, with its code.
		status, statusSecond int
		acceptSecond         int
		acceptCode           string
	}{
		{"a release", func(o *bindingsOrg, _ api.TransferRequest) *response {
			return o.h.release(o.blake, o.hr.Id)
		}, http.StatusOK, http.StatusConflict, http.StatusConflict, "transfer_request_decided"},
		{"a cancellation", func(o *bindingsOrg, r api.TransferRequest) *response {
			return o.cancelTransfer(o.blake, r.Id)
		}, http.StatusOK, http.StatusConflict, http.StatusConflict, "transfer_request_decided"},
		// Its Team owner, on no Team now, doesn't see the request any more.
		{"deleting the receiving Team", func(o *bindingsOrg, _ api.TransferRequest) *response {
			return o.h.call(o.dana, http.MethodPost, teamPath("contoso", o.ops.Id)+"/delete", api.DeleteTeamRequest{ConfirmName: "Operations"})
		}, http.StatusNoContent, http.StatusNoContent, http.StatusNotFound, "transfer_request_not_found"},
		{"deleting the giving Team", func(o *bindingsOrg, _ api.TransferRequest) *response {
			return o.h.call(o.blake, http.MethodPost, teamPath("contoso", o.payments.Id)+"/delete", api.DeleteTeamRequest{ConfirmName: "Payments"})
		}, http.StatusNoContent, http.StatusNoContent, http.StatusConflict, "transfer_request_decided"},
	} {
		for _, acceptFirst := range []bool{true, false} {
			t.Run(tc.name+map[bool]string{true: ", the acceptance first", false: ", the acceptance second"}[acceptFirst], func(t *testing.T) {
				parallel(t)
				o := newRacingBindingsOrg(t)
				h := o.h
				wantStatus(t, o.onHR(o.blake, api.CreateRotationBindingRequest{}), http.StatusCreated)
				r := o.sendTransfer(o.blake, o.hr.Id, o.ops.Id, "")
				res := o.transferRequestPreview(o.dana, r.Id)
				wantStatus(t, res, http.StatusOK)
				fingerprint := decode[api.TransferPreview](t, res).Fingerprint
				accept := func() *response { return o.acceptTransfer(o.dana, r.Id, fingerprint) }
				other := func() *response { return tc.other(o, r) }

				var status string
				read := func() {
					t.Helper()
					if err := h.pool.QueryRow(t.Context(), `SELECT status FROM transfer_requests WHERE id = $1`, r.Id).Scan(&status); err != nil {
						t.Fatal(err)
					}
				}
				if acceptFirst {
					accepted, changed := o.race(accept, other)
					wantStatus(t, accepted, http.StatusOK)
					wantStatus(t, changed, tc.statusSecond)
					read()
					if status != "accepted" {
						t.Errorf("the request is %s, want accepted", status)
					}
					return
				}
				changed, accepted := o.race(other, accept)
				wantStatus(t, changed, tc.status)
				wantError(t, accepted, tc.acceptSecond, tc.acceptCode)
				read()
				if status != "cancelled" {
					t.Errorf("the request is %s, want cancelled", status)
				}
				if n := h.count(`SELECT count(*) FROM claims WHERE app_registration_id = $1 AND team_id = $2`, o.hr.Id, o.ops.Id); n != 0 {
					t.Error("a refused acceptance moved the claim")
				}
			})
		}
	}
}

// TestBulkDecideSkipsTransferRequests covers a bulk Approve, Deny or
// Cancel in Requests that selects a Transfer request: it skips it, with
// the reason, as a transfer is accepted on its own after reading what it
// brings (#408: no bulk), and leaves it pending.
func TestBulkDecideSkipsTransferRequests(t *testing.T) {
	parallel(t)
	o := newBindingsOrg(t)
	h := o.h
	r := o.sendTransfer(o.blake, o.hr.Id, o.ops.Id, "")
	for _, tc := range []struct {
		who     *browser
		action  bulk.Action
		message string
	}{
		{o.dana, bulk.Approve, "Accept a transfer on its own, after reading what it brings."},
		{o.avery, bulk.Deny, "Decline or cancel a transfer on its own, from its row."},
		{o.blake, bulk.Cancel, "Decline or cancel a transfer on its own, from its row."},
	} {
		a := h.prepareDecide(tc.who, tc.action, api.BulkSelection{Ids: &[]uuid.UUID{r.Id}})
		items := h.bulkItems(tc.who, a.Id, "", 100)
		if len(items) != 1 || items[0].State != api.BulkActionItemStateSkipped || items[0].Reason == nil ||
			*items[0].Reason != "transfer_request" || items[0].Message == nil || *items[0].Message != tc.message ||
			items[0].ObjectKind == nil || *items[0].ObjectKind != api.Transfer ||
			items[0].Name != "Contoso HR Portal, from the Payments Team to the Operations Team" {
			t.Errorf("%s's rows: %+v", tc.action, items)
		}
	}
	if n := h.count(`SELECT count(*) FROM transfer_requests WHERE id = $1 AND status = 'pending'`, r.Id); n != 1 {
		t.Error("a bulk action decided the Transfer request")
	}
}
