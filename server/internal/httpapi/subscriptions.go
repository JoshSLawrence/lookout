package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/entra"
	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
	"github.com/JoshSLawrence/lookout-v3/server/internal/subscriptions"
)

// The Subscription handlers. authorize lets any Organization member reach
// the routes in SubscriptionRoutes; package subscriptions then scopes each
// to the acting Account's own Subscriptions, or checks it's a Team owner of
// the Team or an Organization admin, inside the transaction that makes the
// change.

const subscriptionNotFound = "You have no Subscription with this ID here. Reload the list of Subscriptions."

// ListMySubscriptions implements GET /api/v1/orgs/{orgSlug}/subscriptions.
func (s *Server) ListMySubscriptions(ctx context.Context, _ api.ListMySubscriptionsRequestObject) (api.ListMySubscriptionsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	subs, err := s.Subscriptions.Mine(ctx, m)
	if err != nil {
		return subscriptionFailure(err)
	}
	return api.ListMySubscriptions200JSONResponse(subscriptionListJSON(subs)), nil
}

// CreateMySubscription implements POST /api/v1/orgs/{orgSlug}/subscriptions.
func (s *Server) CreateMySubscription(ctx context.Context, req api.CreateMySubscriptionRequestObject) (api.CreateMySubscriptionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	sub, err := s.Subscriptions.CreateMine(ctx, m, subscriptionInput(*req.Body))
	if err != nil {
		return subscriptionFailure(err)
	}
	return api.CreateMySubscription201JSONResponse(subscriptionJSON(sub)), nil
}

// UpdateMySubscription implements PUT /api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}.
func (s *Server) UpdateMySubscription(ctx context.Context, req api.UpdateMySubscriptionRequestObject) (api.UpdateMySubscriptionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	sub, err := s.Subscriptions.UpdateMine(ctx, m, req.SubscriptionId, subscriptionInput(*req.Body))
	if err != nil {
		return subscriptionFailure(err)
	}
	return api.UpdateMySubscription200JSONResponse(subscriptionJSON(sub)), nil
}

// DeleteMySubscription implements DELETE /api/v1/orgs/{orgSlug}/subscriptions/{subscriptionId}.
func (s *Server) DeleteMySubscription(ctx context.Context, req api.DeleteMySubscriptionRequestObject) (api.DeleteMySubscriptionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Subscriptions.DeleteMine(ctx, m, req.SubscriptionId); err != nil {
		return subscriptionFailure(err)
	}
	return api.DeleteMySubscription204Response{}, nil
}

// PreviewSubscription implements POST /api/v1/orgs/{orgSlug}/subscription-preview.
func (s *Server) PreviewSubscription(ctx context.Context, req api.PreviewSubscriptionRequestObject) (api.PreviewSubscriptionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	got, err := s.Subscriptions.Preview(ctx, m, subscriptionRule(*req.Body))
	if err != nil {
		return subscriptionFailure(err)
	}
	return api.PreviewSubscription200JSONResponse(api.SubscriptionPreview{MatchCount: got.Count, Matches: matchUnit(got)}), nil
}

// ListTeamSubscriptions implements GET /api/v1/orgs/{orgSlug}/teams/{teamId}/subscriptions.
func (s *Server) ListTeamSubscriptions(ctx context.Context, req api.ListTeamSubscriptionsRequestObject) (api.ListTeamSubscriptionsResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	subs, err := s.Subscriptions.TeamSubscriptions(ctx, m, req.TeamId)
	if err != nil {
		return subscriptionFailure(err)
	}
	return api.ListTeamSubscriptions200JSONResponse(subscriptionListJSON(subs)), nil
}

// CreateTeamSubscription implements POST /api/v1/orgs/{orgSlug}/teams/{teamId}/subscriptions.
func (s *Server) CreateTeamSubscription(ctx context.Context, req api.CreateTeamSubscriptionRequestObject) (api.CreateTeamSubscriptionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	sub, err := s.Subscriptions.CreateForTeam(ctx, m, req.TeamId, subscriptionInput(*req.Body))
	if err != nil {
		return subscriptionFailure(err)
	}
	return api.CreateTeamSubscription201JSONResponse(subscriptionJSON(sub)), nil
}

// UpdateTeamSubscription implements PUT /api/v1/orgs/{orgSlug}/teams/{teamId}/subscriptions/{subscriptionId}.
func (s *Server) UpdateTeamSubscription(ctx context.Context, req api.UpdateTeamSubscriptionRequestObject) (api.UpdateTeamSubscriptionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	sub, err := s.Subscriptions.UpdateForTeam(ctx, m, req.TeamId, req.SubscriptionId, subscriptionInput(*req.Body))
	if err != nil {
		return subscriptionFailure(err)
	}
	return api.UpdateTeamSubscription200JSONResponse(subscriptionJSON(sub)), nil
}

// DeleteTeamSubscription implements DELETE /api/v1/orgs/{orgSlug}/teams/{teamId}/subscriptions/{subscriptionId}.
func (s *Server) DeleteTeamSubscription(ctx context.Context, req api.DeleteTeamSubscriptionRequestObject) (api.DeleteTeamSubscriptionResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.Subscriptions.DeleteForTeam(ctx, m, req.TeamId, req.SubscriptionId); err != nil {
		return subscriptionFailure(err)
	}
	return api.DeleteTeamSubscription204Response{}, nil
}

// subscriptionFailure turns an error from package subscriptions into its
// error response.
func subscriptionFailure(err error) (apiError, error) {
	if bad, ok := errors.AsType[*subscriptions.InvalidError](err); ok {
		if bad.Missing {
			// It may be another Organization's, so it's as if it doesn't
			// exist.
			return apiError{status: http.StatusNotFound, code: "subscription_target_not_found", message: bad.Field + ": " + bad.Message}, nil
		}
		return apiError{status: http.StatusBadRequest, code: "invalid_subscription", message: bad.Field + ": " + bad.Message}, nil
	}
	switch {
	case errors.Is(err, subscriptions.ErrNotFound):
		return apiError{status: http.StatusNotFound, code: "subscription_not_found", message: subscriptionNotFound}, nil
	case errors.Is(err, subscriptions.ErrTooMany):
		return apiError{status: http.StatusConflict, code: "too_many_subscriptions", message: "There's a limit of 50 Subscriptions each, and this one has 50. Delete one you no longer need, or widen an existing rule."}, nil
	case errors.Is(err, entra.ErrInvalidFilter):
		return apiError{status: http.StatusBadRequest, code: "invalid_subscription", message: err.Error()}, nil
	}
	return failure(err, teamNotFound)
}

func subscriptionInput(b api.SubscriptionRequest) subscriptions.Input {
	in := subscriptions.Input{Rule: subscriptionRule(b.Rule)}
	for _, k := range b.EventKinds {
		in.EventKinds = append(in.EventKinds, notify.Kind(k))
	}
	return in
}

func subscriptionRule(r api.SubscriptionRule) subscriptions.Rule {
	out := subscriptions.Rule{Managed: r.Managed}
	if r.EntraTenantIds != nil {
		out.EntraTenantIDs = *r.EntraTenantIds
	}
	if r.TeamIds != nil {
		out.TeamIDs = *r.TeamIds
	}
	if r.TeamNamePattern != nil {
		out.TeamNamePattern = *r.TeamNamePattern
	}
	if r.AppRegistrationIds != nil {
		out.AppRegistrationIDs = *r.AppRegistrationIds
	}
	if r.AppRegistrationNamePattern != nil {
		out.AppRegistrationNamePattern = *r.AppRegistrationNamePattern
	}
	if r.ClientSecret != nil {
		out.ClientSecret = &entra.ClientSecretRef{AppRegistrationID: r.ClientSecret.AppRegistrationId, KeyID: r.ClientSecret.KeyId}
	}
	return out
}

func matchUnit(m subscriptions.Matches) api.SubscriptionMatchUnit {
	if m.ClientSecrets {
		return api.ClientSecrets
	}
	return api.AppRegistrations
}

func subscriptionListJSON(subs []subscriptions.Subscription) api.SubscriptionList {
	out := api.SubscriptionList{Subscriptions: make([]api.Subscription, len(subs))}
	for i, sub := range subs {
		out.Subscriptions[i] = subscriptionJSON(sub)
	}
	return out
}

func subscriptionJSON(sub subscriptions.Subscription) api.Subscription {
	r := sub.Rule
	ids := func(in []uuid.UUID) *[]uuid.UUID {
		out := append([]uuid.UUID{}, in...)
		return &out
	}
	rule := api.SubscriptionRule{
		EntraTenantIds: ids(r.EntraTenantIDs), TeamIds: ids(r.TeamIDs), AppRegistrationIds: ids(r.AppRegistrationIDs),
		Managed: r.Managed,
	}
	if r.TeamNamePattern != "" {
		rule.TeamNamePattern = &r.TeamNamePattern
	}
	if r.AppRegistrationNamePattern != "" {
		rule.AppRegistrationNamePattern = &r.AppRegistrationNamePattern
	}
	if r.ClientSecret != nil {
		rule.ClientSecret = &api.SubscriptionClientSecret{AppRegistrationId: r.ClientSecret.AppRegistrationID, KeyId: r.ClientSecret.KeyID}
	}
	out := api.Subscription{
		Id: sub.ID, Subscriber: api.SubscriptionSubscriberAccount, TeamId: sub.TeamID,
		EventKinds: make([]api.SubscriptionEventKind, len(sub.EventKinds)), Rule: rule,
		MatchCount: sub.Matches.Count, Matches: matchUnit(sub.Matches),
		Names: map[string]string{}, CreatedAt: sub.CreatedAt, UpdatedAt: sub.UpdatedAt,
	}
	if sub.TeamID != nil {
		out.Subscriber = api.SubscriptionSubscriberTeam
	}
	for i, k := range sub.EventKinds {
		out.EventKinds[i] = api.SubscriptionEventKind(k)
	}
	for id, name := range sub.Names {
		out.Names[id.String()] = name
	}
	return out
}

func (e apiError) VisitListMySubscriptionsResponse(w http.ResponseWriter) error   { return e.visit(w) }
func (e apiError) VisitCreateMySubscriptionResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitUpdateMySubscriptionResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitDeleteMySubscriptionResponse(w http.ResponseWriter) error  { return e.visit(w) }
func (e apiError) VisitPreviewSubscriptionResponse(w http.ResponseWriter) error   { return e.visit(w) }
func (e apiError) VisitListTeamSubscriptionsResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitCreateTeamSubscriptionResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitUpdateTeamSubscriptionResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
func (e apiError) VisitDeleteTeamSubscriptionResponse(w http.ResponseWriter) error {
	return e.visit(w)
}
