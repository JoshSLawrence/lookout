package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/orphans"
)

// The Organization's Orphan handling: any member reads it, and only
// Organization admins change it, which the authorization layer enforces
// and package orphans checks again.

// GetOrphanHandling implements GET /api/v1/orgs/{orgSlug}/orphan-handling.
func (s *Server) GetOrphanHandling(ctx context.Context, _ api.GetOrphanHandlingRequestObject) (api.GetOrphanHandlingResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	h, err := s.Orphans.Handling(ctx, m)
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.GetOrphanHandling200JSONResponse{Handling: api.OrphanHandlingHandling(h)}, nil
}

// SetOrphanHandling implements PUT /api/v1/orgs/{orgSlug}/orphan-handling.
func (s *Server) SetOrphanHandling(ctx context.Context, req api.SetOrphanHandlingRequestObject) (api.SetOrphanHandlingResponseObject, error) {
	m, err := membershipFrom(ctx)
	if err != nil {
		return nil, err
	}
	h, err := s.Orphans.SetHandling(ctx, m, orphans.Handling(req.Body.Handling))
	if errors.Is(err, orphans.ErrInvalidHandling) {
		return apiError{status: http.StatusBadRequest, code: "invalid_orphan_handling",
			message: "Choose delete, which deletes orphaned client secrets from Entra, or report_only, which leaves them there and reports them."}, nil
	}
	if err != nil {
		return failure(err, orgNotFoundMessage)
	}
	return api.SetOrphanHandling200JSONResponse{Handling: api.OrphanHandlingHandling(h)}, nil
}

func (e apiError) VisitGetOrphanHandlingResponse(w http.ResponseWriter) error { return e.visit(w) }
func (e apiError) VisitSetOrphanHandlingResponse(w http.ResponseWriter) error { return e.visit(w) }
