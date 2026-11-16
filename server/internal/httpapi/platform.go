package httpapi

import (
	"context"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// The Platform operator console. authorize has already checked that the
// signed-in Account is a Platform operator.

// ListAllOrganizations implements GET /api/v1/platform/organizations.
func (s *Server) ListAllOrganizations(ctx context.Context, _ api.ListAllOrganizationsRequestObject) (api.ListAllOrganizationsResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return unauthorized(), nil
	}
	rows, err := s.Tenancy.ListOrganizations(ctx, sess.Account.ID)
	if err != nil {
		return failure(err, "")
	}
	out := api.OrganizationList{Organizations: make([]api.Organization, len(rows))}
	for i, r := range rows {
		out.Organizations[i] = api.Organization{Id: r.ID, Slug: r.Slug, Name: r.Name, CreatedAt: r.CreatedAt}
	}
	return api.ListAllOrganizations200JSONResponse(out), nil
}

// CreateOrganization implements POST /api/v1/platform/organizations.
func (s *Server) CreateOrganization(ctx context.Context, req api.CreateOrganizationRequestObject) (api.CreateOrganizationResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return unauthorized(), nil
	}
	org, err := s.Tenancy.CreateOrganization(ctx, sess.Account.ID, req.Body.Name, req.Body.Slug)
	if err != nil {
		return failure(err, "")
	}
	s.Log.InfoContext(ctx, "created an Organization", "organization_id", org.ID, "slug", org.Slug, "account_id", sess.Account.ID)
	return api.CreateOrganization201JSONResponse{Id: org.ID, Slug: org.Slug, Name: org.Name, CreatedAt: org.CreatedAt}, nil
}

// ListPlatformOperators implements GET /api/v1/platform/operators.
func (s *Server) ListPlatformOperators(ctx context.Context, _ api.ListPlatformOperatorsRequestObject) (api.ListPlatformOperatorsResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return unauthorized(), nil
	}
	ops, err := s.Tenancy.Operators(ctx, sess.Account.ID)
	if err != nil {
		return failure(err, "")
	}
	out := api.PlatformOperatorList{Operators: make([]api.PlatformOperator, len(ops))}
	for i, op := range ops {
		out.Operators[i] = operatorJSON(op)
	}
	return api.ListPlatformOperators200JSONResponse(out), nil
}

// GrantPlatformOperator implements POST /api/v1/platform/operators.
func (s *Server) GrantPlatformOperator(ctx context.Context, req api.GrantPlatformOperatorRequestObject) (api.GrantPlatformOperatorResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return unauthorized(), nil
	}
	op, err := s.Tenancy.GrantOperator(ctx, sess.Account.ID, req.Body.Upn)
	if err != nil {
		return failure(err, "No Account has this UPN. They must sign in to Lookout once first, for example by accepting an Invitation to an Organization, and their ID token must carry a UPN in a domain their Entra tenant has verified.")
	}
	s.Log.InfoContext(ctx, "granted the Platform operator role", "account_id", op.AccountID, "granted_by", sess.Account.ID)
	return api.GrantPlatformOperator201JSONResponse(operatorJSON(op)), nil
}

// RevokePlatformOperator implements DELETE /api/v1/platform/operators/{accountId}.
func (s *Server) RevokePlatformOperator(ctx context.Context, req api.RevokePlatformOperatorRequestObject) (api.RevokePlatformOperatorResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return unauthorized(), nil
	}
	if err := s.Tenancy.RevokeOperator(ctx, sess.Account.ID, req.AccountId); err != nil {
		return failure(err, "This Account isn't a Platform operator through a grant made in Lookout. Reload the list of Platform operators.")
	}
	s.Log.InfoContext(ctx, "revoked the Platform operator role", "account_id", req.AccountId, "revoked_by", sess.Account.ID)
	return api.RevokePlatformOperator204Response{}, nil
}

// ListPlatformAudit implements GET /api/v1/platform/audit.
func (s *Server) ListPlatformAudit(ctx context.Context, req api.ListPlatformAuditRequestObject) (api.ListPlatformAuditResponseObject, error) {
	sess, ok := session.FromContext(ctx)
	if !ok {
		return unauthorized(), nil
	}
	before, size, bad := pageParams(req.Params.Cursor, req.Params.Limit)
	if bad != nil {
		return *bad, nil
	}
	page, err := s.Tenancy.PlatformAudit(ctx, sess.Account.ID, before, size)
	if err != nil {
		return failure(err, "")
	}
	out, err := auditPageJSON(page)
	if err != nil {
		return nil, err
	}
	return api.ListPlatformAudit200JSONResponse(out), nil
}

func operatorJSON(op tenancy.Operator) api.PlatformOperator {
	out := api.PlatformOperator{
		Account:      api.AccountSummary{Id: op.AccountID, DisplayName: op.DisplayName, Email: op.Email, Username: op.Username},
		LastSignInAt: op.LastSignInAt,
		FromConfig:   op.FromConfig,
	}
	if op.Grant != nil {
		out.Grant = &api.PlatformOperatorGrant{
			GrantedAt: op.Grant.GrantedAt,
			GrantedBy: api.AccountName{Id: op.Grant.GrantedByID, DisplayName: op.Grant.GrantedByName},
		}
	}
	return out
}
