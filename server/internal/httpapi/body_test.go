package httpapi_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

// teamBody is a request to create a Team whose JSON is size bytes long.
func teamBody(size int) string {
	const head, tail = `{"name": "`, `"}`
	return head + strings.Repeat("x", size-len(head)-len(tail)) + tail
}

// unsized hides the length of body, so the client sends it chunked, with
// no Content-Length.
func unsized(body string) io.Reader {
	return io.MultiReader(strings.NewReader(body))
}

// TestOversizedBodyIsRejected answers 413, before authentication and
// before any handler runs, for a body over the API's limit, whether the
// request says how long it is or not.
func TestOversizedBodyIsRejected(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := h.signedIn("member")
	signedOut := newBrowser(t, h.srv)
	const path = "/api/v1/orgs/contoso/teams"
	tooBig := teamBody(httpapi.MaxRequestBody + 1)
	jsonHeader := func(csrf string) http.Header {
		header := http.Header{"Content-Type": {"application/json"}}
		if csrf != "" {
			header.Set(session.CSRFHeader, csrf)
		}
		return header
	}

	for _, tc := range []struct {
		name   string
		client *http.Client
		header http.Header
		body   io.Reader
	}{
		{"signed out", signedOut, jsonHeader(""), strings.NewReader(tooBig)},
		{"signed out, chunked", signedOut, jsonHeader(""), unsized(tooBig)},
		{"signed in", b.Client, jsonHeader(b.csrf), strings.NewReader(tooBig)},
		{"signed in, chunked", b.Client, jsonHeader(b.csrf), unsized(tooBig)},
		// Not declared as JSON, so only the handler's decoder reads it.
		{"signed in, chunked, no content type", b.Client, http.Header{session.CSRFHeader: {b.csrf}}, unsized(tooBig)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantError(t, h.send(tc.client, http.MethodPost, path, tc.header, tc.body),
				http.StatusRequestEntityTooLarge, "payload_too_large")
		})
	}
	if n := h.count(`SELECT count(*) FROM teams`); n != 0 {
		t.Errorf("%d Teams created from oversized bodies", n)
	}

	// A body of exactly the limit reaches the handler, which refuses the
	// name as too long.
	wantError(t, h.send(b.Client, http.MethodPost, path, jsonHeader(b.csrf), unsized(teamBody(httpapi.MaxRequestBody))),
		http.StatusBadRequest, "invalid_team_name")
}
