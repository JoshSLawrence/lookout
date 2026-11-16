// Package apitest checks HTTP traffic against openapi.yaml in tests.
//
// Wrap the handler under test with Validate. Every request it receives and
// every response it writes is validated with kin-openapi's openapi3filter,
// and any mismatch fails the test: an undocumented path or status code, a
// missing or extra field, a wrong type or content type.
package apitest

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
)

// TB is the part of testing.TB that Validate reports through.
type TB interface {
	Helper()
	Errorf(format string, args ...any)
}

var (
	loadOnce  sync.Once
	spec      *openapi3.T
	specRoute routers.Router
	loadErr   error
)

func load() (routers.Router, error) {
	loadOnce.Do(func() {
		spec, loadErr = api.GetSpec()
		if loadErr != nil {
			return
		}
		if loadErr = spec.Validate(context.Background()); loadErr != nil {
			return
		}
		specRoute, loadErr = gorillamux.NewRouter(spec)
	})
	return specRoute, loadErr
}

// Validate returns h wrapped so that each request and response is checked
// against the spec, reporting mismatches through t.Errorf. Requests still
// reach h, and responses still reach the client, so the test can make its own
// assertions too.
func Validate(t TB, h http.Handler) http.Handler {
	t.Helper()
	router, err := load()
	if err != nil {
		t.Errorf("apitest: load openapi spec: %v", err)
		return h
	}
	opts := &openapi3filter.Options{
		AuthenticationFunc:    openapi3filter.NoopAuthenticationFunc,
		IncludeResponseStatus: true,
		MultiError:            true,
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route, pathParams, err := router.FindRoute(r)
		if err != nil {
			t.Errorf("apitest: %s %s isn't in openapi.yaml: %v", r.Method, r.URL.Path, err)
			h.ServeHTTP(w, r)
			return
		}

		reqInput := &openapi3filter.RequestValidationInput{
			Request:    r,
			PathParams: pathParams,
			Route:      route,
			Options:    opts,
		}
		if err := openapi3filter.ValidateRequest(r.Context(), reqInput); err != nil {
			t.Errorf("apitest: request %s %s doesn't match openapi.yaml: %v", r.Method, r.URL.Path, err)
		}

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		body := rec.Body.Bytes()

		resInput := &openapi3filter.ResponseValidationInput{
			RequestValidationInput: reqInput,
			Status:                 rec.Code,
			Header:                 rec.Header(),
			Body:                   io.NopCloser(bytes.NewReader(body)),
			Options:                opts,
		}
		if err := openapi3filter.ValidateResponse(r.Context(), resInput); err != nil {
			t.Errorf("apitest: response %d to %s %s doesn't match openapi.yaml: %v\nbody: %s", rec.Code, r.Method, r.URL.Path, err, body)
		}

		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(body)
	})
}
