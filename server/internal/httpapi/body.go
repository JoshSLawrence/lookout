package httpapi

import (
	"errors"
	"fmt"
	"net/http"
)

// MaxRequestBody is the largest request body the API reads, in bytes. The
// largest legitimate one, a Note of 10,000 characters, is at most about
// 120 KiB even with every character JSON-escaped. web's nginx sets
// client_max_body_size to the same, in web/nginx/default.conf.template.
const MaxRequestBody = 1 << 20

// limitBody is the outermost layer of the API: it answers 413 for a request
// that says its body is larger than MaxRequestBody, and caps the body of
// any other, so nothing after it, authenticated or not, reads more. A body
// that turns out larger, with no or a false Content-Length, fails the read
// with an *http.MaxBytesError, which tooLarge recognizes.
func (s *Server) limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > MaxRequestBody {
			s.payloadTooLarge(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, MaxRequestBody)
		next.ServeHTTP(w, r)
	})
}

// tooLarge reports whether err comes from reading past MaxRequestBody.
func tooLarge(err error) bool {
	_, ok := errors.AsType[*http.MaxBytesError](err)
	return ok
}

func (s *Server) payloadTooLarge(w http.ResponseWriter, r *http.Request) {
	s.Log.InfoContext(r.Context(), "rejected request body over the limit", "method", r.Method, "path", r.URL.Path, "content_length", r.ContentLength)
	writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", fmt.Sprintf(
		"The request body is larger than %d MiB, the most the Lookout API accepts. Send less: no field the API takes needs more.",
		MaxRequestBody>>20))
}
