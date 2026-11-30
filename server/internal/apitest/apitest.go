// Package apitest checks HTTP traffic against openapi.yaml in tests.
//
// Wrap the handler under test with Validate. Every request it receives and
// every response it writes is validated with kin-openapi's openapi3filter,
// and any mismatch fails the test: an undocumented path or status code, a
// missing or extra field, a wrong type or content type.
//
// A test that sends a request the spec forbids on purpose, to check that the
// API rejects it, passes AllowInvalidRequests; its responses are still
// validated.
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
		// HTML pages are validated as plain strings.
		openapi3filter.RegisterBodyDecoder("text/html", openapi3filter.PlainBodyDecoder)
		spec, loadErr = Spec()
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

// Option changes what Validate checks.
type Option func(*options)

type options struct{ allowInvalidRequests, skipDefaults bool }

// AllowInvalidRequests stops Validate failing the test when a request
// doesn't match the spec. Responses are still validated.
func AllowInvalidRequests() Option {
	return func(o *options) { o.allowInvalidRequests = true }
}

// SkipDefaults stops Validate writing the spec's default for a parameter
// the request leaves out into the request, which it does otherwise, so h
// sees the request as the client sent it and applies its own default, as
// in production.
func SkipDefaults() Option {
	return func(o *options) { o.skipDefaults = true }
}

// Validate returns h wrapped so that each request and response is checked
// against the spec, reporting mismatches through t.Errorf. Requests still
// reach h, and responses still reach the client, so the test can make its own
// assertions too.
func Validate(t TB, h http.Handler, with ...Option) http.Handler {
	t.Helper()
	var o options
	for _, opt := range with {
		opt(&o)
	}
	router, err := load()
	if err != nil {
		t.Errorf("apitest: load openapi spec: %v", err)
		return h
	}
	opts := &openapi3filter.Options{
		AuthenticationFunc:    openapi3filter.NoopAuthenticationFunc,
		IncludeResponseStatus: true,
		MultiError:            true,
		SkipSettingDefaults:   o.skipDefaults,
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
		if err := openapi3filter.ValidateRequest(r.Context(), reqInput); err != nil && !o.allowInvalidRequests {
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
