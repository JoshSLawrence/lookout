package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

// Postgres refuses text that isn't valid UTF-8 or that contains a NUL
// character (SQLSTATE 22021), so a request carrying such text in a path
// parameter, a query parameter or a JSON string would otherwise fail with
// a 500 wherever it reaches a query. validText turns it away with a 400
// before any handler sees it, for every route at once. Packages that also
// check their own text, such as claims and notes, keep doing so.

// errInvalidText is a request with text that Lookout can't store.
var errInvalidText = errors.New("invalid text")

// validText rejects, with a 400, a request to one of routes whose path,
// query string or JSON body has text that isn't valid UTF-8 or contains a
// NUL character. Requests for unknown routes pass through, so they still
// get their 404 or 405.
func (s *Server) validText(routes *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := routes.Handler(r); pattern == "" {
			next.ServeHTTP(w, r)
			return
		}
		err := checkText(r)
		switch {
		case errors.Is(err, errInvalidText):
			s.Log.InfoContext(r.Context(), "rejected request with invalid text", "method", r.Method, "error", err)
			writeError(w, http.StatusBadRequest, "bad_request",
				"The request has text that isn't valid UTF-8, or that contains a NUL character, "+
					strings.TrimPrefix(err.Error(), errInvalidText.Error()+": ")+
					". Send UTF-8 text without NUL characters.")
			return
		case err != nil:
			// badRequest answers 413 for a body over MaxRequestBody.
			s.badRequest(w, r, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// checkText returns errInvalidText, wrapped with where, for a request with
// text Lookout can't store, or an error for a JSON body it can't read. It
// reads a JSON body and puts it back for the handler.
func checkText(r *http.Request) error {
	if !storable(r.URL.Path) {
		return fmt.Errorf("%w: in the path", errInvalidText)
	}
	// A query string that doesn't parse is left to the handler's own
	// parameter checks.
	if query, err := url.ParseQuery(r.URL.RawQuery); err == nil {
		for name, values := range query {
			if !storable(name) {
				return fmt.Errorf("%w: in a query parameter's name", errInvalidText)
			}
			for _, v := range values {
				if !storable(v) {
					return fmt.Errorf("%w: in the query parameter %s", errInvalidText, name)
				}
			}
		}
	}
	if r.Body == nil || r.Body == http.NoBody || !isJSON(r.Header.Get("Content-Type")) {
		return nil
	}
	body, err := io.ReadAll(r.Body)
	_ = r.Body.Close()
	if err != nil {
		return fmt.Errorf("read the body: %w", err)
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return checkJSONText(body)
}

// checkJSONText checks the raw bytes are UTF-8, since encoding/json would
// quietly replace invalid bytes with U+FFFD, and that no string, key or
// value, decodes to one with a NUL character, as a \u0000 escape does. JSON
// that doesn't parse is left to the handler.
func checkJSONText(body []byte) error {
	if !utf8.Valid(body) {
		return fmt.Errorf("%w: in the JSON body", errInvalidText)
	}
	if !bytes.Contains(body, []byte(`\u0000`)) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	for tok, err := dec.Token(); err == nil; tok, err = dec.Token() {
		if s, ok := tok.(string); ok && strings.ContainsRune(s, 0) {
			return fmt.Errorf("%w: in the JSON body", errInvalidText)
		}
	}
	return nil
}

// storable reports whether s is text Postgres can store.
func storable(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func isJSON(contentType string) bool {
	media, _, err := mime.ParseMediaType(contentType)
	return err == nil && (media == "application/json" || strings.HasSuffix(media, "+json"))
}
