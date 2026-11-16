// Package httpapi implements the HTTP API that openapi.yaml describes.
//
// The routes and request and response types are generated into package api.
// This package supplies the handlers and mounts them on a ServeMux.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// Server implements api.StrictServerInterface.
type Server struct {
	// Version is reported by GET /api/v1/meta.
	Version string
	// Log receives errors the generated handlers can't return to the client.
	Log *slog.Logger
}

var _ api.StrictServerInterface = (*Server)(nil)

// GetMeta implements GET /api/v1/meta.
func (s *Server) GetMeta(context.Context, api.GetMetaRequestObject) (api.GetMetaResponseObject, error) {
	return api.GetMeta200JSONResponse{Version: s.Version}, nil
}

// Register mounts every API route on mux.
func Register(mux *http.ServeMux, s *Server) {
	strict := api.NewStrictHandlerWithOptions(s, nil, api.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			s.Log.InfoContext(r.Context(), "bad request", "method", r.Method, "path", r.URL.Path, "error", err)
			http.Error(w, "bad request", http.StatusBadRequest)
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			s.Log.ErrorContext(r.Context(), "handler failed", "method", r.Method, "path", r.URL.Path, "error", err)
			http.Error(w, "internal server error", http.StatusInternalServerError)
		},
	})
	api.HandlerWithOptions(strict, api.StdHTTPServerOptions{BaseRouter: mux})
}

// NewHandler returns a handler serving only the API routes.
func NewHandler(s *Server) http.Handler {
	mux := http.NewServeMux()
	Register(mux, s)
	return mux
}
