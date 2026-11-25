package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/session"
)

// TestInvalidTextIsABadRequest sends text Postgres can't store, invalid
// UTF-8 or a NUL character, in a path, a query string and JSON bodies, to
// several routes. Each answers 400 in the spec's error shape rather than
// failing in the database with a 500.
func TestInvalidTextIsABadRequest(t *testing.T) {
	parallel(t)
	o := newTeamOrg(t)
	h := newHarness(t, harnessOptions{invalidRequests: true, pool: o.h.pool})
	b := h.signedIn("member")

	for _, target := range []string{
		"/api/v1/orgs/contoso/teams?q=%00",
		"/api/v1/orgs/contoso/teams?q=%C3",
		"/api/v1/orgs/contoso/app-registrations?name=pay%FFroll",
		"/api/v1/orgs/contoso/audit?action=%00",
		"/api/v1/orgs/%FF/teams",
		"/api/v1/orgs/con%00toso/members",
		"/api/v1/me?unused=%00",
		"/api/v1/meta?unused%FF=1",
	} {
		wantError(t, h.get(b.Client, target), http.StatusBadRequest, "bad_request")
	}

	post := func(path, body string) *response {
		t.Helper()
		return h.send(b.Client, http.MethodPost, path,
			http.Header{session.CSRFHeader: {b.csrf}, "Content-Type": {"application/json; charset=utf-8"}},
			strings.NewReader(body))
	}
	for _, body := range []string{
		`{"name": "Pay\u0000ments"}`,
		`{"name\u0000": "Payments"}`,
		"{\"name\": \"Pay\xffments\"}",
	} {
		wantError(t, post("/api/v1/orgs/contoso/teams", body), http.StatusBadRequest, "bad_request")
	}
	if n := h.count(`SELECT count(*) FROM teams`); n != 0 {
		t.Errorf("%d Teams created from invalid text", n)
	}

	// Asking to join a Team, with a message.
	payments := o.h.createTeam(o.avery, "contoso", "Payments")
	join := "/api/v1/orgs/contoso/teams/" + payments.Id.String() + "/membership-requests"
	for _, body := range []string{`{"message": "Let me in\u0000"}`, "{\"message\": \"Let me in\xc3\"}"} {
		wantError(t, post(join, body), http.StatusBadRequest, "bad_request")
	}
	wantError(t, h.get(b.Client, "/api/v1/orgs/contoso/membership-requests?status=%00"), http.StatusBadRequest, "bad_request")
	if n := h.count(`SELECT count(*) FROM membership_requests`); n != 0 {
		t.Errorf("%d Membership requests created from invalid text", n)
	}
	wantStatus(t, post(join, `{"message": "Let me in"}`), http.StatusCreated)

	// An escaped backslash before u0000 is plain text, and a NUL escape
	// that isn't valid JSON is left to the handler.
	wantStatus(t, post("/api/v1/orgs/contoso/teams", `{"name": "Pay\\u0000ments"}`), http.StatusCreated)
	wantError(t, post("/api/v1/orgs/contoso/teams", `{"name": "\u0000`), http.StatusBadRequest, "bad_request")
}
