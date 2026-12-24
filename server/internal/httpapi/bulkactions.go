package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/bulk"
	"github.com/JoshSLawrence/lookout-v3/server/internal/claims"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Bulk actions (package bulk). Any Organization member may prepare one;
// only the Account that prepared it may start it, and only it and
// Organization admins may read or stop it. Each row is checked as the
// person, as it's prepared and again as it's done.

const bulkActionNotFound = "This Organization has no bulk action with this ID that you can see. It may have been deleted 15 minutes after it was prepared, or 30 days after it ended."

// PrepareBulkAction implements POST /api/v1/orgs/{orgSlug}/bulk-actions.
func (s *Server) PrepareBulkAction(ctx context.Context, req api.PrepareBulkActionRequestObject) (api.PrepareBulkActionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	sel := bulk.Selection{}
	in := req.Body.Selection
	if in.Ids != nil {
		sel.IDs = *in.Ids
	}
	if in.Except != nil {
		sel.Except = *in.Except
	}
	if in.Query != nil {
		lq, bad := parseListQuery(*in.Query)
		if bad != "" {
			return badRequest("selection.query: " + bad), nil
		}
		raw, err := json.Marshal(in.Query)
		if err != nil {
			return nil, err
		}
		sel.Query = &bulk.Query{Filter: lq.filter, Sort: lq.sort, Descending: lq.descending, Raw: raw}
	}
	if rq := in.RequestQuery; rq != nil {
		raw, err := json.Marshal(rq)
		if err != nil {
			return nil, err
		}
		sel.Requests = &bulk.RequestQuery{Filter: requestTabFilter(rq.Tab, rq.Kind, rq.TeamId, rq.Q), Raw: raw}
	}
	if tq := in.TeamQuery; tq != nil {
		raw, err := json.Marshal(tq)
		if err != nil {
			return nil, err
		}
		sel.Teams = &bulk.TeamQuery{Filter: teamListFilter(tq.Q, tq.Mine), Raw: raw}
	}
	if bq := in.BindingQuery; bq != nil {
		raw, err := json.Marshal(bq)
		if err != nil {
			return nil, err
		}
		sel.Bindings = &bulk.BindingQuery{Filter: differingFilter(bq.Q, bq.TeamId, bq.Differs), Raw: raw}
	}
	sel.Team = in.TeamId
	if mq := in.MemberQuery; mq != nil {
		raw, err := json.Marshal(mq)
		if err != nil {
			return nil, err
		}
		sel.Members = &bulk.SearchQuery{Q: mq.Q, Raw: raw}
	}
	if iq := in.InvitationQuery; iq != nil {
		raw, err := json.Marshal(iq)
		if err != nil {
			return nil, err
		}
		sel.Invitations = &bulk.SearchQuery{Q: iq.Q, Raw: raw}
	}
	b, err := s.Bulk.Prepare(ctx, m, bulk.Action(req.Body.Action), sel)
	switch {
	case errors.Is(err, tenancy.ErrForbidden) && in.BindingQuery != nil:
		return differingForbidden, nil
	case errors.Is(err, tenancy.ErrForbidden):
		// Only Organization admins see the member directory and the
		// Invitations (ADR-0012), so only they select from them.
		return apiError{status: http.StatusForbidden, code: "forbidden",
			message: "Only Organization admins can see the Organization's members and Invitations, so only they can act on them in bulk."}, nil
	case errors.Is(err, tenancy.ErrTeamNotFound):
		return apiError{status: http.StatusNotFound, code: "team_not_found",
			message: "This Organization has no such Team. It may have been deleted: reload the list of Teams."}, nil
	}
	if err != nil {
		return bulkFailure(err)
	}
	return api.PrepareBulkAction201JSONResponse(bulkActionJSON(b)), nil
}

// GetBulkAction implements GET /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}.
func (s *Server) GetBulkAction(ctx context.Context, req api.GetBulkActionRequestObject) (api.GetBulkActionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.Bulk.Get(ctx, m, req.BulkActionId)
	if err != nil {
		return bulkFailure(err)
	}
	return api.GetBulkAction200JSONResponse(bulkActionJSON(b)), nil
}

// ListBulkActions implements GET /api/v1/orgs/{orgSlug}/bulk-actions.
func (s *Server) ListBulkActions(ctx context.Context, req api.ListBulkActionsRequestObject) (api.ListBulkActionsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	all := req.Params.Mine != nil && !*req.Params.Mine
	var status *bulk.Status
	if req.Params.Status != nil {
		st := bulk.Status(*req.Params.Status)
		if !st.Valid() {
			return badRequest("status must be prepared, running, stopped or finished."), nil
		}
		status = &st
	}
	list, err := s.Bulk.List(ctx, m, all, status)
	if errors.Is(err, tenancy.ErrForbidden) {
		return apiError{status: http.StatusForbidden, code: "organization_admin_required",
			message: "Only Organization admins can list everyone's bulk actions. Leave out mine=false to list your own."}, nil
	}
	if err != nil {
		return bulkFailure(err)
	}
	out := api.BulkActionList{BulkActions: make([]api.BulkAction, len(list))}
	for i, b := range list {
		out.BulkActions[i] = bulkActionJSON(b)
	}
	return api.ListBulkActions200JSONResponse(out), nil
}

// ListBulkActionItems implements GET /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/items.
func (s *Server) ListBulkActionItems(ctx context.Context, req api.ListBulkActionItemsRequestObject) (api.ListBulkActionItemsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	limit := entra.DefaultPageSize
	if p.Limit != nil {
		limit = *p.Limit
	}
	if limit < 1 || limit > entra.MaxPageSize {
		return badRequest("limit must be between 1 and 100."), nil
	}
	after, ok := 0, true
	if p.Cursor != nil {
		after, ok = cursorPosition(*p.Cursor)
	}
	if !ok {
		return badRequest("cursor isn't one this list gave out. Leave it out for the first page."), nil
	}
	var state *bulk.State
	if p.Outcome != nil {
		st := bulk.State(*p.Outcome)
		if !st.Valid() {
			return badRequest("outcome must be skipped, waiting, running, done, failed or not_started."), nil
		}
		state = &st
	}
	if p.Reason != nil && !slices.Contains(bulk.Reasons, *p.Reason) {
		return badRequest("reason must be one of " + strings.Join(bulk.Reasons, ", ") + "."), nil
	}
	items, next, err := s.Bulk.Items(ctx, m, req.BulkActionId, state, p.Reason, after, limit)
	if err != nil {
		return bulkFailure(err)
	}
	out := api.BulkActionItemPage{Items: make([]api.BulkActionItem, len(items))}
	for i, it := range items {
		deleted := it.DeletedKeyIDs
		if deleted == nil {
			deleted = []uuid.UUID{}
		}
		out.Items[i] = api.BulkActionItem{
			Position: it.Position, ObjectId: it.ObjectID, Name: it.Name, State: api.BulkActionItemState(it.State),
			Reason: it.Reason, Message: it.Message, DeletedKeyIds: deleted, Attempts: it.Attempts, NextTryAt: it.NextTryAt,
			FinishedAt: it.FinishedAt, EntraTenantName: it.EntraTenantName, AppRegistrationId: it.AppRegistrationID,
		}
		if it.ObjectKind != "" {
			out.Items[i].ObjectKind = new(api.RequestKind(it.ObjectKind))
		}
		if t := it.Takes; t != nil {
			out.Items[i].Takes = new(teamTakesJSON(*t))
		}
	}
	if next > 0 {
		out.NextCursor = new(strconv.Itoa(next))
	}
	return api.ListBulkActionItems200JSONResponse(out), nil
}

// StartBulkAction implements POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/start.
func (s *Server) StartBulkAction(ctx context.Context, req api.StartBulkActionRequestObject) (api.StartBulkActionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	o := bulk.StartOptions{TeamID: req.Body.TeamId}
	if req.Body.Confirm != nil {
		o.Confirm = *req.Body.Confirm
	}
	if req.Body.Justification != nil {
		o.Justification = *req.Body.Justification
	}
	if req.Body.Reason != nil {
		o.Reason = *req.Body.Reason
	}
	if req.Body.Values != nil {
		for _, v := range *req.Body.Values {
			o.Values = append(o.Values, string(v))
		}
	}
	b, started, err := s.Bulk.Start(ctx, m, req.BulkActionId, o)
	if confirmation, ok := errors.AsType[*bulk.ConfirmationError](err); ok {
		return apiError{status: http.StatusUnprocessableEntity, code: "confirmation_mismatch", message: confirmation.Error()}, nil
	}
	if forbidden, ok := errors.AsType[*bulk.TeamForbiddenError](err); ok {
		return apiError{status: http.StatusForbidden, code: "forbidden", message: forbidden.Error()}, nil
	}
	if limited, ok := errors.AsType[*claims.RequestRateLimitedError](err); ok {
		return requestsRateLimited(limited, "claim_requests_rate_limited"), nil
	}
	switch {
	case errors.Is(err, bulk.ErrTeamRequired):
		return badRequest("teamId is required: a Claim or a Request is for one Team. Choose the Team in the dialog."), nil
	case errors.Is(err, bulk.ErrTeamNotWanted):
		return badRequest("teamId is only for app_registrations.claim and app_registrations.request. Leave it out."), nil
	case errors.Is(err, bulk.ErrJustificationNotWanted):
		return badRequest("justification is only for app_registrations.request. Leave it out."), nil
	case errors.Is(err, bulk.ErrReasonNotWanted):
		return badRequest("reason is only for requests.approve and requests.deny. Leave it out."), nil
	case errors.Is(err, bulk.ErrValuesRequired):
		return badRequest("values is required: at least one of lifetimeDays, headsUpOffsetDays, rotationThresholdDays, deletionWarningOffsetDays and gracePeriodDays. Tick at least one value."), nil
	case errors.Is(err, bulk.ErrValuesNotWanted):
		return badRequest("values is only for rotation_bindings.update_to_defaults. Leave it out."), nil
	case errors.Is(err, tenancy.ErrInvalidRequestReason):
		return badRequest(fmt.Sprintf("The reason can't be saved: %v. Use up to %d characters, or leave it out.", err, tenancy.MaxRequestTextLength)), nil
	case errors.Is(err, claims.ErrInvalidJustification):
		return badRequest(fmt.Sprintf("The justification can't be saved: %v. Say in up to %d characters why the Team should have these app registrations.", err, claims.MaxTextLength)), nil
	case errors.Is(err, bulk.ErrPreparedTeamGone):
		return apiError{status: http.StatusNotFound, code: "team_not_found",
			message: "This Team was deleted after its members were chosen, and they went with it: there's no one left to remove. Close this."}, nil
	case errors.Is(err, tenancy.ErrTeamNotFound):
		return apiError{status: http.StatusNotFound, code: "team_not_found",
			message: "This Organization has no such Team. It may have been deleted: choose another."}, nil
	}
	if err != nil {
		return bulkFailure(err)
	}
	if !started {
		return api.StartBulkAction200JSONResponse(bulkActionJSON(b)), nil
	}
	return api.StartBulkAction202JSONResponse(bulkActionJSON(b)), nil
}

// StopBulkAction implements POST /api/v1/orgs/{orgSlug}/bulk-actions/{bulkActionId}/stop.
func (s *Server) StopBulkAction(ctx context.Context, req api.StopBulkActionRequestObject) (api.StopBulkActionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	b, err := s.Bulk.Stop(ctx, m, req.BulkActionId)
	if err != nil {
		return bulkFailure(err)
	}
	return api.StopBulkAction200JSONResponse(bulkActionJSON(b)), nil
}

// cursorPosition is the position a page of a bulk action's rows ends at,
// from the cursor it gave out, and whether it's one.
func cursorPosition(cursor string) (int, bool) {
	n, err := strconv.Atoi(cursor)
	return n, err == nil && n >= 0 && n <= math.MaxInt32
}

// bulkFailure turns an error from package bulk into its error response.
func bulkFailure(err error) (apiError, error) {
	var running *bulk.RunningLimitError
	switch {
	case errors.Is(err, bulk.ErrInvalidSelection), errors.Is(err, entra.ErrInvalidFilter), errors.Is(err, tenancy.ErrInvalidRequestFilter),
		errors.Is(err, tenancy.ErrInvalidTeamFilter), errors.Is(err, tenancy.ErrInvalidDifferingFilter),
		errors.Is(err, tenancy.ErrInvalidMemberFilter), errors.Is(err, tenancy.ErrInvalidTeamMemberFilter),
		errors.Is(err, tenancy.ErrInvalidInvitationFilter):
		return badRequest(err.Error() + ". Check the selection against openapi.yaml."), nil
	case errors.Is(err, bulk.ErrNoneFound):
		return apiError{status: http.StatusNotFound, code: "not_found",
			message: "None of the selected rows is in this Organization any more. Reload the list and select them again."}, nil
	case errors.Is(err, tenancy.ErrNotFound):
		return apiError{status: http.StatusNotFound, code: "not_found", message: bulkActionNotFound}, nil
	case errors.Is(err, bulk.ErrNotPreparer):
		return apiError{status: http.StatusForbidden, code: "forbidden",
			message: "Only the person who prepared this bulk action can start it, as it runs as them. Prepare your own from the list."}, nil
	case errors.Is(err, bulk.ErrExpired):
		return apiError{status: http.StatusConflict, code: "bulk_action_expired",
			message: "This was prepared more than 15 minutes ago, and the list may have changed. Close this and choose the action again."}, nil
	case errors.Is(err, bulk.ErrNothingToDo):
		return apiError{status: http.StatusConflict, code: "nothing_to_do",
			message: "None of the rows selected can be acted on. Each one's reason is in the bulk action's skipped counts."}, nil
	case errors.Is(err, bulk.ErrNotStarted):
		return apiError{status: http.StatusConflict, code: "bulk_action_not_started",
			message: "This bulk action hasn't started, so there's nothing to stop. Close the dialog to leave it; it's deleted in 15 minutes."}, nil
	case errors.As(err, &running):
		return apiError{status: http.StatusTooManyRequests, code: "bulk_actions_running", message: running.Error()}, nil
	}
	return failure(err, bulkActionNotFound)
}

// bulkActionJSON is a bulk action as the API sends it.
func bulkActionJSON(b bulk.BulkAction) api.BulkAction {
	out := api.BulkAction{
		Id: b.ID, Action: api.BulkActionName(b.Action), Status: api.BulkActionStatus(b.Status),
		PreparedBy: b.PreparedBy, PreparedByName: b.PreparedByName, PreparedAt: b.PreparedAt, ExpiresAt: b.ExpiresAt(),
		StartedAt: b.StartedAt, StoppedAt: b.StoppedAt, StoppedByName: b.StoppedByName, EndedAt: b.EndedAt,
		Counts: api.BulkActionCounts{
			Total: b.Counts.Total, Skipped: b.Counts.Skipped, Waiting: b.Counts.Waiting, Running: b.Counts.Running,
			Done: b.Counts.Done, Failed: b.Counts.Failed, NotStarted: b.Counts.NotStarted,
		},
		Skipped:               make([]api.BulkActionSkip, len(b.Skipped)),
		ClientSecretsToDelete: b.ClientSecretsToDelete, ClientSecretsDeleted: b.ClientSecretsDeleted,
		EstimatedSeconds: int(math.Ceil(b.Estimate.Seconds())),
		Selection:        api.BulkActionSelectionSummary{Kind: api.BulkActionSelectionSummaryKind(b.Selection.Kind)},
	}
	for i, k := range b.Skipped {
		out.Skipped[i] = api.BulkActionSkip{Reason: k.Reason, Message: k.Message, Count: k.Count, AsItRan: k.AsItRan}
	}
	out.TeamId, out.TeamName, out.OwnersReadAt = b.TeamID, b.TeamName, b.OwnersReadAt
	if k := b.WaitingRequests; k != nil {
		out.WaitingRequests = &api.BulkActionRequestKinds{Claim: k.Claim, Membership: k.Membership}
	}
	if t := b.TeamsTake; t != nil {
		out.TeamsTake = new(teamTakesJSON(*t))
	}
	if len(b.Rotations) > 0 {
		out.Rotations = new(rotationsJSON(b.Rotations))
	}
	if len(b.Values) > 0 {
		values := make([]api.RotationValueField, len(b.Values))
		for i, v := range b.Values {
			values[i] = api.RotationValueField(v)
		}
		out.Values = &values
	}
	if b.ConfirmPhrase != "" {
		out.ConfirmPhrase = &b.ConfirmPhrase
	}
	switch b.Selection.Kind {
	case "query":
		switch {
		case strings.HasPrefix(string(b.Action), "requests."):
			var q api.RequestListQuery
			if json.Unmarshal(b.Selection.Query, &q) == nil {
				out.Selection.RequestQuery = &q
			}
		case strings.HasPrefix(string(b.Action), "teams."):
			var q api.TeamListQuery
			if json.Unmarshal(b.Selection.Query, &q) == nil {
				out.Selection.TeamQuery = &q
			}
		case b.Action == bulk.UpdateToDefaults:
			var q api.DifferingBindingListQuery
			if json.Unmarshal(b.Selection.Query, &q) == nil {
				out.Selection.BindingQuery = &q
			}
		case b.Action == bulk.RemoveTeamMembers, b.Action == bulk.RemoveMembers:
			var q api.MemberListQuery
			if json.Unmarshal(b.Selection.Query, &q) == nil {
				out.Selection.MemberQuery = &q
			}
		case b.Action == bulk.RevokeInvitations, b.Action == bulk.ResendInvitations:
			var q api.InvitationListQuery
			if json.Unmarshal(b.Selection.Query, &q) == nil {
				out.Selection.InvitationQuery = &q
			}
		default:
			var q api.AppRegistrationListQuery
			if json.Unmarshal(b.Selection.Query, &q) == nil {
				out.Selection.Query = &q
			}
		}
		out.Selection.Except = &b.Selection.Except
	case "ids":
		out.Selection.Ids = &b.Selection.IDs
	}
	return out
}

// teamTakesJSON is what deleting Teams takes with them, as the API sends it.
func teamTakesJSON(t bulk.TeamTakes) api.BulkActionTeamTakes {
	return api.BulkActionTeamTakes{Members: t.Members, Claims: t.Claims, Bindings: t.Bindings, Requests: t.Requests}
}

// rotationsJSON is how many Rotation bindings would rotate straight away, by
// the values updated, as the API sends it.
func rotationsJSON(counts []tenancy.RotationCount) []api.BulkActionRotations {
	out := make([]api.BulkActionRotations, len(counts))
	for i, c := range counts {
		out[i] = api.BulkActionRotations{Values: make([]api.RotationValueField, len(c.Fields)), Count: c.Count}
		for j, f := range c.Fields {
			out[i].Values[j] = api.RotationValueField(f)
		}
	}
	return out
}

func (e apiError) VisitPrepareBulkActionResponse(w http.ResponseWriter) error   { return e.visit(w) }
func (e apiError) VisitGetBulkActionResponse(w http.ResponseWriter) error       { return e.visit(w) }
func (e apiError) VisitListBulkActionsResponse(w http.ResponseWriter) error     { return e.visit(w) }
func (e apiError) VisitListBulkActionItemsResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitStartBulkActionResponse(w http.ResponseWriter) error     { return e.visit(w) }
func (e apiError) VisitStopBulkActionResponse(w http.ResponseWriter) error      { return e.visit(w) }
