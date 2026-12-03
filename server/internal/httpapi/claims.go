package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Claims, claim requests and releases. Claiming, releasing and submitting
// or cancelling a claim request are open to every member here, and package
// claims authorizes each (ClaimRoutes); approving and denying claim
// requests are for Organization admins.

const claimRequestNotFound = "This Organization has no claim request with this ID that you can see. Reload the list of requests."

// ClaimAppRegistration implements POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim.
func (s *Server) ClaimAppRegistration(ctx context.Context, req api.ClaimAppRegistrationRequestObject) (api.ClaimAppRegistrationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	claimed, err := s.Claims.Claim(ctx, m, req.AppRegistrationId, req.Body.TeamId)
	if err != nil {
		if failed, ok := errors.AsType[*entra.RefreshFailedError](err); ok {
			s.Log.WarnContext(ctx, "a claim's ownership check couldn't reach Graph", "app_registration_id", req.AppRegistrationId, "error", err)
			message := "Microsoft Graph didn't answer, so Lookout couldn't check that you're one of this app registration's Entra owners. Try again in a minute, or submit a claim request instead."
			if failed.Problem != "" {
				message = "Microsoft Graph refused the Entra connection, so Lookout couldn't check that you're one of this app registration's Entra owners. " +
					failed.Problem.Advice() + " Or submit a claim request instead."
			}
			return apiError{status: http.StatusBadGateway, code: "graph_failed", message: message}, nil
		}
		if limited, ok := errors.AsType[*entra.RefreshLimitedError](err); ok {
			wait := limited.RetryAfterSeconds()
			why := fmt.Sprintf("you've checked or refreshed %d app registrations from Entra this minute", entra.RefreshesPerAccount)
			if limited.Limit == entra.LimitEntraTenant {
				why = fmt.Sprintf("this Entra tenant has had its %d checks and refreshes from Entra this minute", entra.RefreshesPerTenant)
			}
			return apiError{status: http.StatusTooManyRequests, code: "rate_limited", retryAfter: wait, message: fmt.Sprintf(
				"Lookout checks that you're one of an app registration's Entra owners by asking Entra, within its refresh budgets, and %s. Try again in %d seconds.",
				why, wait)}, nil
		}
		if stale, ok := errors.AsType[*entra.MirrorStaleError](err); ok {
			wait := max(int(stale.RetryAfter.Seconds()), 1)
			why := "no sync has read its Entra owners yet"
			if stale.SyncFailed {
				why = "the last sync of its Entra tenant failed"
			} else if stale.MirroredAt != nil {
				why = fmt.Sprintf("a sync last read its Entra owners %s ago", time.Since(*stale.MirroredAt).Round(time.Minute))
			}
			return apiError{status: http.StatusTooManyRequests, code: "owner_check_unavailable", retryAfter: wait, message: fmt.Sprintf(
				"This app registration was refreshed from Entra in the last few seconds, so Lookout can't ask Entra about its owners again yet, and its own copy is too old to rely on: %s. Try again in %d seconds.",
				why, wait)}, nil
		}
		return claimFailure(err, appRegistrationNotFound)
	}
	d, err := s.appRegistrationDetail(ctx, m, req.AppRegistrationId)
	if err != nil {
		return failure(err, appRegistrationNotFound)
	}
	out := api.ClaimResult{AppRegistration: d, Method: claimMethodJSON(claimed.Method), OwnerCheck: api.OwnerCheck{Source: api.NotNeeded}}
	if claimed.Owners != nil {
		out.OwnerCheck = ownerCheckJSON(*claimed.Owners)
	}
	return api.ClaimAppRegistration200JSONResponse(out), nil
}

func claimMethodJSON(m claims.Method) api.ClaimMethod {
	switch m {
	case claims.MethodEntraOwner:
		return api.ClaimMethodEntraOwner
	case claims.MethodClaimRequest:
		return api.ClaimMethodClaimRequest
	}
	return api.ClaimMethodOrganizationAdmin
}

func ownerCheckJSON(o entra.ClaimOwners) api.OwnerCheck {
	if o.Source == entra.OwnersLive {
		return api.OwnerCheck{Source: api.Live}
	}
	message := mirroredOwnersMessage(o)
	return api.OwnerCheck{Source: api.Mirrored, Message: &message}
}

// mirroredOwnersMessage says why a claim checked the mirrored Entra owners,
// and how old they may be.
func mirroredOwnersMessage(o entra.ClaimOwners) string {
	age := ""
	if o.MirroredAt != nil {
		age = fmt.Sprintf(", which a sync read %s ago,", time.Since(*o.MirroredAt).Round(time.Minute))
	}
	return "This app registration was refreshed from Entra in the last few seconds, so Lookout checked its own copy of the Entra owners" +
		age + " rather than asking Entra again. An owner change made in Entra since that sync isn't reflected."
}

// ReleaseAppRegistration implements POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/release.
func (s *Server) ReleaseAppRegistration(ctx context.Context, req api.ReleaseAppRegistrationRequestObject) (api.ReleaseAppRegistrationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	released, err := s.Claims.Release(ctx, m, req.AppRegistrationId)
	if err != nil {
		return claimFailure(err, appRegistrationNotFound)
	}
	d, err := s.appRegistrationDetail(ctx, m, req.AppRegistrationId)
	if err != nil {
		return failure(err, appRegistrationNotFound)
	}
	out := api.ReleaseResult{
		AppRegistration: d, DeletedBindings: make([]api.ReleasedBinding, len(released.Bindings)), EndedExemptions: released.ExemptionsEnded,
	}
	for i, b := range released.Bindings {
		out.DeletedBindings[i] = api.ReleasedBinding{Id: b.ID, VaultUri: b.VaultURI, KeyVaultSecretName: b.KeyVaultSecretName}
	}
	return api.ReleaseAppRegistration200JSONResponse(out), nil
}

// CreateClaimRequest implements POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/claim-requests.
func (s *Server) CreateClaimRequest(ctx context.Context, req api.CreateClaimRequestRequestObject) (api.CreateClaimRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.Claims.Request(ctx, m, req.AppRegistrationId, req.Body.TeamId, req.Body.Justification)
	if err != nil {
		return claimFailure(err, appRegistrationNotFound)
	}
	return api.CreateClaimRequest201JSONResponse(claimRequestJSON(m, r)), nil
}

// ListClaimRequests implements GET /api/v1/orgs/{orgSlug}/claim-requests.
func (s *Server) ListClaimRequests(ctx context.Context, req api.ListClaimRequestsRequestObject) (api.ListClaimRequestsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	o := claims.ListOptions{Pending: true, Limit: tenancy.DefaultRequestLimit, AppRegistrationID: req.Params.AppRegistrationId}
	if st := req.Params.Status; st != nil {
		if !st.Valid() {
			return badRequest("status must be pending or decided."), nil
		}
		o.Pending = *st == api.ListClaimRequestsParamsStatusPending
	}
	if req.Params.Limit != nil {
		o.Limit = *req.Params.Limit
	}
	if o.Limit < 1 || o.Limit > tenancy.MaxRequestLimit {
		return badRequest(fmt.Sprintf("limit must be between 1 and %d.", tenancy.MaxRequestLimit)), nil
	}
	rows, err := s.Claims.List(ctx, m, o)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	out := api.ClaimRequestList{ClaimRequests: make([]api.ClaimRequest, len(rows))}
	for i, r := range rows {
		out.ClaimRequests[i] = claimRequestJSON(m, r)
	}
	return api.ListClaimRequests200JSONResponse(out), nil
}

// ApproveClaimRequest implements POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/approve.
func (s *Server) ApproveClaimRequest(ctx context.Context, req api.ApproveClaimRequestRequestObject) (api.ApproveClaimRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.Claims.Approve(ctx, m, req.ClaimRequestId, reasonOf(req.Body))
	if err != nil {
		return claimFailure(err, claimRequestNotFound)
	}
	return api.ApproveClaimRequest200JSONResponse(claimRequestJSON(m, r)), nil
}

// DenyClaimRequest implements POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/deny.
func (s *Server) DenyClaimRequest(ctx context.Context, req api.DenyClaimRequestRequestObject) (api.DenyClaimRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.Claims.Deny(ctx, m, req.ClaimRequestId, reasonOf(req.Body))
	if err != nil {
		return claimFailure(err, claimRequestNotFound)
	}
	return api.DenyClaimRequest200JSONResponse(claimRequestJSON(m, r)), nil
}

// CancelClaimRequest implements POST /api/v1/orgs/{orgSlug}/claim-requests/{claimRequestId}/cancel.
func (s *Server) CancelClaimRequest(ctx context.Context, req api.CancelClaimRequestRequestObject) (api.CancelClaimRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.Claims.Cancel(ctx, m, req.ClaimRequestId)
	if err != nil {
		return claimFailure(err, claimRequestNotFound)
	}
	return api.CancelClaimRequest200JSONResponse(claimRequestJSON(m, r)), nil
}

func reasonOf(body *api.DecideClaimRequestRequest) string {
	if body == nil || body.Reason == nil {
		return ""
	}
	return *body.Reason
}

// claimFailure turns an error from package claims into its error response.
// notFound explains a tenancy.ErrNotFound.
func claimFailure(err error, notFound string) (apiError, error) {
	if notOwner, ok := errors.AsType[*claims.NotEntraOwnerError](err); ok {
		message := "You aren't one of this app registration's Entra owners, so you can't claim it directly. Submit a claim request instead, and an Organization admin will approve or deny it."
		if notOwner.Owners.Source == entra.OwnersMirrored {
			message += " " + mirroredOwnersMessage(notOwner.Owners) + " If you were made an owner just now, try again in a minute."
		}
		return apiError{status: http.StatusForbidden, code: "not_entra_owner", message: message}, nil
	}
	if limited, ok := errors.AsType[*claims.RequestRateLimitedError](err); ok {
		return requestsRateLimited(limited, "claim_requests_rate_limited"), nil
	}
	switch {
	case errors.Is(err, claims.ErrInvalidJustification):
		return badRequest(fmt.Sprintf("The justification can't be saved: %v. Say in up to %d characters why the Team should have this app registration.", err, claims.MaxTextLength)), nil
	case errors.Is(err, claims.ErrInvalidReason):
		return badRequest(fmt.Sprintf("The reason can't be saved: %v. Use up to %d characters, or leave it out.", err, claims.MaxTextLength)), nil
	}
	for _, k := range []struct {
		err     error
		status  int
		code    string
		message string
	}{
		{claims.ErrAlreadyClaimed, http.StatusConflict, "already_claimed", "A Team already claims this app registration. Reload it to see which; its Team owners or an Organization admin can release it."},
		{claims.ErrConnectionApp, http.StatusConflict, "connection_app_registration", "This is the app registration of an Entra connection, the Mail connection or a Key Vault connection. Lookout keeps its client secret for itself, so no Team can claim it."},
		{entra.ErrDeletedInEntra, http.StatusConflict, "deleted_in_entra", "This app registration was deleted in Entra, so it can't be claimed. Restore it in Entra within 30 days of its deletion, refresh it, then try again."},
		{claims.ErrNotClaimed, http.StatusConflict, "not_claimed", "This app registration isn't claimed, or was released or claimed by another Team meanwhile. Reload it and try again."},
		{claims.ErrRequestPending, http.StatusConflict, "claim_request_pending", "This Team already has a pending claim request for this app registration. Wait for an Organization admin to decide it, or cancel it and submit a new one."},
		{claims.ErrRequestDecided, http.StatusConflict, "claim_request_decided", "This claim request was already approved, denied or cancelled. Reload the list of requests."},
		{claims.ErrRoleChanged, http.StatusConflict, "role_changed", "Your Organization role changed while Lookout checked this claim. Try again."},
		{claims.ErrRequestNotFound, http.StatusNotFound, "claim_request_not_found", claimRequestNotFound},
	} {
		if errors.Is(err, k.err) {
			return apiError{status: k.status, code: k.code, message: k.message}, nil
		}
	}
	return failure(err, notFound)
}

// claimRequestJSON is a claim request as the member m sees it: only
// Organization admins decide one, and only its submitter cancels it, while
// it's pending.
func claimRequestJSON(m tenancy.Membership, r claims.Request) api.ClaimRequest {
	pending := r.Status == claims.StatusPending
	out := api.ClaimRequest{
		CanDecide: pending && m.IsAdmin(),
		CanCancel: pending && r.RequestedBy != nil && *r.RequestedBy == m.AccountID,
		Id:        r.ID,
		AppRegistration: api.ClaimRequestAppRegistration{
			Id: r.AppRegistrationID, DisplayName: r.AppRegistrationName, AppId: r.AppID, EntraTenantId: r.EntraTenantID,
		},
		Team:          api.ClaimRequestTeam{Id: r.TeamID, Name: r.TeamName},
		Justification: r.Justification,
		Status:        api.ClaimRequestStatus(r.Status),
		CreatedAt:     r.CreatedAt,
		DecidedAt:     r.DecidedAt,
		Reason:        r.Reason,
		Automatic:     r.Automatic,
	}
	if r.RequestedBy != nil && r.RequestedByName != nil {
		out.RequestedBy = &api.ClaimRequestAccount{Id: *r.RequestedBy, DisplayName: *r.RequestedByName}
	}
	if r.DecidedBy != nil && r.DecidedByName != nil {
		out.DecidedBy = &api.ClaimRequestAccount{Id: *r.DecidedBy, DisplayName: *r.DecidedByName}
	}
	return out
}

func (e apiError) VisitClaimAppRegistrationResponse(w http.ResponseWriter) error   { return e.visit(w) }
func (e apiError) VisitReleaseAppRegistrationResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitCreateClaimRequestResponse(w http.ResponseWriter) error     { return e.visit(w) }
func (e apiError) VisitListClaimRequestsResponse(w http.ResponseWriter) error      { return e.visit(w) }
func (e apiError) VisitApproveClaimRequestResponse(w http.ResponseWriter) error    { return e.visit(w) }
func (e apiError) VisitDenyClaimRequestResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitCancelClaimRequestResponse(w http.ResponseWriter) error     { return e.visit(w) }

// PreviewAppRegistrationTransfer implements GET /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer-preview.
func (s *Server) PreviewAppRegistrationTransfer(ctx context.Context, req api.PreviewAppRegistrationTransferRequestObject) (api.PreviewAppRegistrationTransferResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.Claims.PreviewTransfer(ctx, m, req.AppRegistrationId, req.Params.TeamId)
	if err != nil {
		return transferFailure(err)
	}
	return api.PreviewAppRegistrationTransfer200JSONResponse(transferPreviewJSON(p)), nil
}

// TransferAppRegistration implements POST /api/v1/orgs/{orgSlug}/app-registrations/{appRegistrationId}/transfer.
func (s *Server) TransferAppRegistration(ctx context.Context, req api.TransferAppRegistrationRequestObject) (api.TransferAppRegistrationResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	note := ""
	if req.Body.Note != nil {
		note = *req.Body.Note
	}
	done, err := s.Claims.Transfer(ctx, m, req.AppRegistrationId, req.Body.TeamId, req.Body.Fingerprint, note)
	if err != nil {
		return transferFailure(err)
	}
	out, err := s.transferResult(ctx, m, req.AppRegistrationId, done)
	if err != nil {
		return failure(err, appRegistrationNotFound)
	}
	return api.TransferAppRegistration200JSONResponse(out), nil
}

// transferResult is what a transfer, or the Transfer request it sent or
// accepted, answers: the app registration as it is now.
func (s *Server) transferResult(ctx context.Context, m tenancy.Membership, appID uuid.UUID, done claims.Transferred) (api.TransferResult, error) {
	d, err := s.appRegistrationDetail(ctx, m, appID)
	if err != nil {
		return api.TransferResult{}, err
	}
	out := api.TransferResult{Outcome: api.TransferOutcomeTransferred, AppRegistration: d, Bindings: len(done.Bindings)}
	if done.Outcome == claims.OutcomeRequested {
		out.Outcome = api.TransferOutcomeRequested
		r, err := s.Claims.GetTransferRequest(ctx, m, done.RequestID)
		if err != nil {
			return api.TransferResult{}, err
		}
		t := transferRequestJSON(r)
		out.TransferRequest = &t
	}
	return out, nil
}

const transferRequestNotFound = "This Organization has no Transfer request with this ID that you can see. Reload the list of requests."

// PreviewTransferRequest implements GET /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/preview.
func (s *Server) PreviewTransferRequest(ctx context.Context, req api.PreviewTransferRequestRequestObject) (api.PreviewTransferRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.Claims.PreviewTransferRequest(ctx, m, req.TransferRequestId)
	if err != nil {
		return transferRequestFailure(err)
	}
	return api.PreviewTransferRequest200JSONResponse(transferPreviewJSON(p)), nil
}

// AcceptTransferRequest implements POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/accept.
func (s *Server) AcceptTransferRequest(ctx context.Context, req api.AcceptTransferRequestRequestObject) (api.AcceptTransferRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	done, err := s.Claims.AcceptTransfer(ctx, m, req.TransferRequestId, req.Body.Fingerprint)
	if err != nil {
		return transferRequestFailure(err)
	}
	r, err := s.Claims.GetTransferRequest(ctx, m, req.TransferRequestId)
	if err != nil {
		return transferRequestFailure(err)
	}
	out, err := s.transferResult(ctx, m, r.AppRegistrationID, done)
	if err != nil {
		return failure(err, appRegistrationNotFound)
	}
	t := transferRequestJSON(r)
	out.TransferRequest = &t
	return api.AcceptTransferRequest200JSONResponse(out), nil
}

// DeclineTransferRequest implements POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/decline.
func (s *Server) DeclineTransferRequest(ctx context.Context, req api.DeclineTransferRequestRequestObject) (api.DeclineTransferRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	reason := ""
	if req.Body != nil && req.Body.Reason != nil {
		reason = *req.Body.Reason
	}
	if err := s.Claims.DeclineTransfer(ctx, m, req.TransferRequestId, reason); err != nil {
		return transferRequestFailure(err)
	}
	r, err := s.Claims.GetTransferRequest(ctx, m, req.TransferRequestId)
	if err != nil {
		return transferRequestFailure(err)
	}
	return api.DeclineTransferRequest200JSONResponse(transferRequestJSON(r)), nil
}

// CancelTransferRequest implements POST /api/v1/orgs/{orgSlug}/transfer-requests/{transferRequestId}/cancel.
func (s *Server) CancelTransferRequest(ctx context.Context, req api.CancelTransferRequestRequestObject) (api.CancelTransferRequestResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Claims.CancelTransfer(ctx, m, req.TransferRequestId); err != nil {
		return transferRequestFailure(err)
	}
	r, err := s.Claims.GetTransferRequest(ctx, m, req.TransferRequestId)
	if err != nil {
		return transferRequestFailure(err)
	}
	return api.CancelTransferRequest200JSONResponse(transferRequestJSON(r)), nil
}

// transferRequestFailure turns an error from a Transfer request's
// decision into its error response.
func transferRequestFailure(err error) (apiError, error) {
	if decided, ok := errors.AsType[*tenancy.RequestDecidedError](err); ok && errors.Is(err, claims.ErrTransferRequestDecided) {
		return apiError{status: http.StatusConflict, code: "transfer_request_decided", message: "This Transfer request isn't pending any more: " +
			decided.Message() + " Reload the list of requests."}, nil
	}
	switch {
	case errors.Is(err, claims.ErrTransferRequestNotFound):
		return apiError{status: http.StatusNotFound, code: "transfer_request_not_found", message: transferRequestNotFound}, nil
	case errors.Is(err, tenancy.ErrForbidden):
		return apiError{status: http.StatusForbidden, code: "forbidden", message: "Only a Team owner of the Team it's for, or an Organization admin, can accept or decline this Transfer request; and only its sender, a Team owner of the Team it's from, or an Organization admin can cancel it."}, nil
	}
	return transferFailure(err)
}

// transferFailure turns an error from a transfer into its error response.
func transferFailure(err error) (apiError, error) {
	if pending, ok := errors.AsType[*claims.TransferPendingError](err); ok {
		return apiError{status: http.StatusConflict, code: "transfer_pending", message: fmt.Sprintf(
			"A transfer to the %s Team is pending, so this app registration can't be transferred another way. Cancel it first, or wait for the %s Team to accept or decline it.",
			pending.Team, pending.Team)}, nil
	}
	if limited, ok := errors.AsType[*claims.RequestRateLimitedError](err); ok {
		return requestsRateLimited(limited, "transfer_requests_rate_limited"), nil
	}
	if blocked, ok := errors.AsType[*claims.TransferBlockedError](err); ok {
		n := len(blocked.Bindings)
		which := "A Rotation binding"
		if n > 1 {
			which = fmt.Sprintf("%d Rotation bindings", n)
		}
		return apiError{status: http.StatusConflict, code: "transfer_blocked", message: fmt.Sprintf(
			"%s wouldn't be able to rotate under the %s Team's defaults, so nothing changed. Give each its own values, or ask a Team owner of the %s Team to change its defaults, then transfer it.",
			which, blocked.Team, blocked.Team)}, nil
	}
	switch {
	case errors.Is(err, claims.ErrSameTeam):
		return badRequest("That Team claims this app registration already. Choose another Team to transfer it to."), nil
	case errors.Is(err, claims.ErrInvalidNote):
		return badRequest(fmt.Sprintf("The note can't be saved: %v. Use up to %d characters, or leave it out.", err, claims.MaxTextLength)), nil
	case errors.Is(err, claims.ErrTransferChanged):
		return apiError{status: http.StatusConflict, code: "transfer_changed", message: "What this transfer does changed since you opened it, so nothing changed. Read it again, then transfer it."}, nil
	case errors.Is(err, entra.ErrDeletedInEntra):
		return apiError{status: http.StatusConflict, code: "deleted_in_entra", message: "This app registration was deleted in Entra, so it can't be transferred. Release it instead, or restore it in Entra within 30 days of its deletion."}, nil
	case errors.Is(err, tenancy.ErrTeamNotFound):
		return apiError{status: http.StatusNotFound, code: "team_not_found", message: "This Organization has no Team with that ID. Reload the list of Teams and choose another."}, nil
	}
	return claimFailure(err, appRegistrationNotFound)
}

// transferPreviewJSON is a transfer's preview as the API answers it.
func transferPreviewJSON(p claims.TransferPreview) api.TransferPreview {
	out := api.TransferPreview{
		FromTeam: api.TeamName{Id: p.FromTeam.ID, Name: p.FromTeam.Name}, ToTeam: api.TeamName{Id: p.ToTeam.ID, Name: p.ToTeam.Name},
		Immediate: p.Immediate, SettingsShown: p.SettingsShown, Fingerprint: p.Fingerprint, Exemptions: p.Exemptions,
		Bindings: make([]api.TransferBinding, len(p.Bindings)), Blocked: make([]api.TransferBlockedBinding, len(p.Blocked)),
	}
	for i, b := range p.Bindings {
		tb := api.TransferBinding{
			Id: b.ID, VaultUri: b.VaultURI, KeyVaultSecretName: b.KeyVaultSecretName, State: api.BindingState(b.State),
			VaultShared: b.VaultShared, Changes: make([]api.TransferValueChange, len(b.Changes)),
		}
		if v := b.RegisteredVault; v != nil {
			tb.RegisteredVault = &api.BindingRegisteredVault{Id: v.ID, Name: v.Name}
		}
		for j, c := range b.Changes {
			tb.Changes[j] = api.TransferValueChange{
				Value: api.TransferValueChangeValue(c.Value), From: rotationValueJSON(c.From), To: rotationValueJSON(c.To), OwnValueCleared: c.OwnValueCleared,
			}
		}
		out.Bindings[i] = tb
	}
	for i, b := range p.Blocked {
		out.Blocked[i] = api.TransferBlockedBinding{BindingId: b.BindingID, Message: b.Message}
	}
	return out
}

func (e apiError) VisitPreviewAppRegistrationTransferResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitTransferAppRegistrationResponse(w http.ResponseWriter) error {
	return e.visit(w)
}

// transferRequestJSON is a Transfer request as the API answers it.
func transferRequestJSON(r tenancy.TransferRequest) api.TransferRequest {
	out := api.TransferRequest{
		Id: r.ID,
		AppRegistration: api.ClaimRequestAppRegistration{
			Id: r.AppRegistrationID, DisplayName: r.AppRegistrationName, AppId: r.AppID, EntraTenantId: r.EntraTenantID,
		},
		FromTeam:  api.ClaimRequestTeam{Id: r.FromTeamID, Name: r.FromTeamName},
		ToTeam:    api.ClaimRequestTeam{Id: r.ToTeamID, Name: r.ToTeamName},
		Note:      r.Note,
		Status:    api.TransferRequestStatus(r.Status),
		CreatedAt: r.CreatedAt,
		DecidedAt: r.DecidedAt,
		Reason:    r.Reason,
		Automatic: r.Automatic,
		CanDecide: r.CanDecide,
		CanCancel: r.CanCancel,
	}
	if r.RequestedBy != nil && r.RequestedByName != nil {
		out.RequestedBy = &api.ClaimRequestAccount{Id: *r.RequestedBy, DisplayName: *r.RequestedByName}
	}
	if r.DecidedBy != nil && r.DecidedByName != nil {
		out.DecidedBy = &api.ClaimRequestAccount{Id: *r.DecidedBy, DisplayName: *r.DecidedByName}
	}
	return out
}

func (e apiError) VisitPreviewTransferRequestResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitAcceptTransferRequestResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitDeclineTransferRequestResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitCancelTransferRequestResponse(w http.ResponseWriter) error  { return e.visit(w) }
