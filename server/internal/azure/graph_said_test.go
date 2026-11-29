package azure

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure/graphtest"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tokenerr"
)

// Said quotes Graph's status, code and message, and says what it lacks.
func TestGraphErrorSaid(t *testing.T) {
	for _, tc := range []struct {
		err  GraphError
		want string
	}{
		{GraphError{Status: 400, Code: "Request_BadRequest", Message: "The number of password credentials exceeds the limit."},
			"Graph said: 400 Request_BadRequest: The number of password credentials exceeds the limit."},
		{GraphError{Status: 400, Message: "Bad request."}, "Graph said: 400: Bad request."},
		{GraphError{Status: 403, Code: "Authorization_RequestDenied"}, "Graph said: 403 Authorization_RequestDenied, with no message."},
		{GraphError{Status: 502}, "Graph said: 502, with no error code or message."},
		{GraphError{Status: 400, Code: "Request_BadRequest", Withheld: true},
			"Graph said: 400 Request_BadRequest, with a message that Lookout withheld as it may hold a token or a client secret."},
		{GraphError{Status: 400, Withheld: true},
			"Graph said: 400, with no error code, and a message that Lookout withheld as it may hold a token or a client secret."},
	} {
		if got := tc.err.Said(); got != tc.want {
			t.Errorf("%+v said %q, want %q", tc.err, got, tc.want)
		}
	}
}

// addPasswordAnswer has Graph answer addPassword with status, headers and
// body, and returns its error.
func addPasswordAnswer(t *testing.T, status int, header http.Header, body string) *GraphError {
	t.Helper()
	s := graphtest.New(t, graphtest.ReadWriteAll)
	s.OnGraph(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/addPassword") {
			return false
		}
		for k, v := range header {
			w.Header()[k] = v
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, body)
		return true
	})
	g := NewGraphClient(GraphOptions{AuthorityURL: s.URL, GraphURL: s.URL + "/v1.0"})
	_, err := g.Tenant(Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: "x"}).
		AddPassword(t.Context(), graphtest.Other, "Lookout: example 2026-11-29", time.Now().Add(time.Hour))
	ge := GraphErrorOf(err)
	if ge == nil {
		t.Fatalf("%v isn't a *GraphError", err)
	}
	return ge
}

// A refused addPassword keeps what Graph said, word for word, and the request
// IDs and date of its innerError, for a support case.
func TestAddPasswordRefusalKeepsWhatGraphSaid(t *testing.T) {
	const requestID, clientRequestID = "0f2b6c7e-1d3a-4c5b-9e8f-7a6b5c4d3e2f", "1a2b3c4d-5e6f-4a1b-8c9d-0e1f2a3b4c5d"
	ge := addPasswordAnswer(t, http.StatusBadRequest, nil, `{"error":{"code":"Request_BadRequest",`+
		`"message":"The number of password credentials on application 'b6f3c2a1-0d9e-4f8a-b7c6-d5e4f3a2b1c0' exceeds the limit of 2.",`+
		`"innerError":{"date":"2026-11-29T10:14:03","request-id":"`+requestID+`","client-request-id":"`+clientRequestID+`"}}}`)
	if want := "Graph said: 400 Request_BadRequest: The number of password credentials on application 'b6f3c2a1-0d9e-4f8a-b7c6-d5e4f3a2b1c0' exceeds the limit of 2."; ge.Said() != want {
		t.Errorf("said %q, want %q", ge.Said(), want)
	}
	if ge.RequestID != requestID || ge.ClientRequestID != clientRequestID {
		t.Errorf("request IDs %q, %q, want %q, %q", ge.RequestID, ge.ClientRequestID, requestID, clientRequestID)
	}
	if want := time.Date(2026, 11, 29, 10, 14, 3, 0, time.UTC); ge.Date == nil || !ge.Date.Equal(want) {
		t.Errorf("date %v, want %v", ge.Date, want)
	}
}

// Without an innerError, the request IDs are the answer's headers'; whatever
// isn't shaped like a request ID or a date is dropped.
func TestAddPasswordRequestIDs(t *testing.T) {
	const requestID = "0f2b6c7e-1d3a-4c5b-9e8f-7a6b5c4d3e2f"
	ge := addPasswordAnswer(t, http.StatusBadRequest, http.Header{"Request-Id": {requestID}, "Client-Request-Id": {"<b>not an ID</b>"}},
		`{"error":{"code":"Request_BadRequest","message":"Bad request."}}`)
	if ge.RequestID != requestID || ge.ClientRequestID != "" || ge.Date != nil {
		t.Errorf("request IDs %q, %q and date %v, want %q, none and none", ge.RequestID, ge.ClientRequestID, ge.Date, requestID)
	}
	ge = addPasswordAnswer(t, http.StatusBadRequest, http.Header{"Request-Id": {requestID}},
		`{"error":{"code":"Request_BadRequest","message":"Bad request.","innerError":{"date":"yesterday","request-id":"urn:uuid:`+requestID+`","client-request-id":"x"}}}`)
	if ge.RequestID != requestID || ge.ClientRequestID != "" || ge.Date != nil {
		t.Errorf("request IDs %q, %q and date %v, want %q, none and none", ge.RequestID, ge.ClientRequestID, ge.Date, requestID)
	}
}

// An answer that isn't JSON, or has no code, says so.
func TestAddPasswordRefusalWithoutCode(t *testing.T) {
	if got, want := addPasswordAnswer(t, http.StatusBadRequest, nil, `<html><body>Bad Request</body></html>`).Said(),
		"Graph said: 400, with no error code or message."; got != want {
		t.Errorf("said %q, want %q", got, want)
	}
	if got, want := addPasswordAnswer(t, http.StatusConflict, nil, `{"error":{"message":"Another object with the same value already exists."`+graphRequest+`}}`).Said(),
		"Graph said: 409: Another object with the same value already exists."; got != want {
		t.Errorf("said %q, want %q", got, want)
	}
	// A code that isn't shaped like one is no code.
	if got, want := addPasswordAnswer(t, http.StatusBadRequest, nil, `{"error":{"code":"<script>x</script>","message":"Bad request."`+graphRequest+`}}`).Said(),
		"Graph said: 400: Bad request."; got != want {
		t.Errorf("said %q, want %q", got, want)
	}
}

// What Graph said is one line of plain text, of at most tokenerr.MaxCause
// bytes.
func TestAddPasswordRefusalIsBoundedPlainText(t *testing.T) {
	ge := addPasswordAnswer(t, http.StatusBadRequest, nil, `{"error":{"code":"Request_BadRequest","message":"`+strings.Repeat("long ", 200)+`"`+graphRequest+`}}`)
	if len(ge.Message) > tokenerr.MaxCause || !strings.HasPrefix(ge.Message, "long long") || !strings.HasSuffix(ge.Message, "…") {
		t.Errorf("message of %d bytes, %.40q…, want at most %d, cut", len(ge.Message), ge.Message, tokenerr.MaxCause)
	}
	if n := len(ge.Said()); n > tokenerr.MaxCause+64+40 {
		t.Errorf("said %d bytes", n)
	}
	ge = addPasswordAnswer(t, http.StatusBadRequest, nil, `{"error":{"code":"Request_BadRequest","message":"Line one.\r\nBcc: x@example.com\u0000\u202eevil\tend."`+graphRequest+`}}`)
	if want := "Line one. Bcc: x@example.com evil end."; ge.Message != want {
		t.Errorf("message %q, want %q", ge.Message, want)
	}
}

// A message that may echo the request's bearer token is withheld, and says
// so: removePassword's, whose answer holds no value, as well as addPassword's.
func TestRefusalsWithholdATokenEcho(t *testing.T) {
	token := graphtest.BearerToken(t)
	srv := bearerEchoServer(t, token, graphtest.EchoAnswer{Name: "echo", Answer: func(w http.ResponseWriter, form string) {
		form, _ = url.QueryUnescape(form)
		_, bearer, _ := strings.Cut(form, "client_secret=")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, `{"error":{"code":"Request_BadRequest","message":"Access denied for %s here."`+graphRequest+`}}`, bearer[200:220])
	}})
	tg := NewGraphClient(GraphOptions{AuthorityURL: srv.URL, GraphURL: srv.URL + "/v1.0"}).
		Tenant(Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: "x"})
	_, addErr := tg.AddPassword(t.Context(), graphtest.Other, "Lookout", time.Now().Add(time.Hour))
	removeErr := tg.RemovePassword(t.Context(), graphtest.Other, uuid.New())
	for what, err := range map[string]error{"addPassword": addErr, "removePassword": removeErr} {
		ge := GraphErrorOf(err)
		if ge == nil || ge.Message != "" || !ge.Withheld {
			t.Fatalf("%s: %v, want its message withheld", what, err)
		}
		if want := "Graph said: 400 Request_BadRequest, with a message that Lookout withheld as it may hold a token or a client secret."; ge.Said() != want {
			t.Errorf("%s said %q, want %q", what, ge.Said(), want)
		}
		wantNoEcho(t, what+"'s error", err, token[200:220])
	}
}

// graphRequest is the innerError of Graph's own errors, with its request ID,
// for a test answer's error to end with.
const graphRequest = `,"innerError":{"date":"2026-11-29T10:14:03","request-id":"0f2b6c7e-1d3a-4c5b-9e8f-7a6b5c4d3e2f"}`

// An addPassword refusal's message is withheld if it may hold a client
// secret's value, which Lookout can't look for: it never had it. Prose, with
// IDs, names and dates, is kept.
func TestAddPasswordRefusalWithholdsValues(t *testing.T) {
	entraShaped := "Q7x8Q~" + strings.Repeat("aB3_-.", 6)
	for _, tc := range []struct {
		name, message string
		withheld      bool
	}{
		{"an Entra value", "Could not save " + entraShaped + ".", true},
		// Too short for the other rules: only its ~ withholds it.
		{"part of an Entra value", "value Q7x8Q~ab rejected", true},
		// No capitals, so only its length withholds them.
		{"hex", "Could not save " + strings.Repeat("0f2b6c7e1d", 4) + ".", true},
		{"small letters and digits", "Could not save " + strings.Repeat("q7x8ab3k", 4) + ".", true},
		{"capitals and digits", "Could not save " + strings.Repeat("Q7X8AB3K", 4) + ".", true},
		// The limits: 32 letters and digits alone, 20 mixed.
		{"31 letters and digits", "Could not save " + strings.Repeat("q7x8ab3k", 4)[:31] + ".", false},
		{"19 mixed", "Could not save " + strings.Repeat("aB3", 7)[:19] + ".", false},
		{"20 mixed", "Could not save " + strings.Repeat("aB3", 7)[:20] + ".", true},
		{"a value in quotes", "Could not save '" + entraShaped + "'.", true},
		{"base64", "Could not save dGhpcyBpcyBhIHNlY3JldCB2YWx1ZQ==.", true},
		{"base64 with no padding or symbols", "Could not save aGVsbG8gd29ybGQ3aGVsbG8gd29ybGQ.", true},
		{"a query string", "See https://example.com/x?a=b&c=d for more.", true},
		{"the property", `The answer was {"secretText":"x"}.`, true},
		{"prose", "Credential lifetime exceeds the max value allowed as per assigned policy 'b6f3c2a1-0d9e-4f8a-b7c6-d5e4f3a2b1c0'.", false},
		{"a property path", "Property passwordCredentials.endDateTime is invalid for 2026-11-29T10:14:03Z.", false},
		{"a link", "See https://aka.ms/b2c-app-registrations for more.", false},
		// A UUID, in capitals or not, is letters, digits and hyphens.
		{"a UUID in capitals", "Application 'B6F3C2A1-0D9E-4F8A-B7C6-D5E4F3A2B1C0' has too many password credentials.", false},
		{"a long word", "Application.ReadWrite.OwnedBy or Application.ReadWrite.All is needed for passwordCredentials.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ge := addPasswordAnswer(t, http.StatusBadRequest, nil, fmt.Sprintf(`{"error":{"code":"Request_BadRequest","message":%q`+graphRequest+`}}`, tc.message))
			if tc.withheld != ge.Withheld || tc.withheld != (ge.Message == "") {
				t.Errorf("message %q, withheld %v, want withheld %v", ge.Message, ge.Withheld, tc.withheld)
			}
		})
	}
	// Anywhere in the answer, secretText withholds the message.
	ge := addPasswordAnswer(t, http.StatusBadGateway, nil, `{"error":{"code":"BadGateway","message":"Upstream failed."`+graphRequest+`},"secretText":"x"}`)
	if ge.Message != "" || !ge.Withheld {
		t.Errorf("message %q, want it withheld", ge.Message)
	}
}

// An addPassword refusal's message is kept only from an error shaped like
// Graph's own, whose innerError has a request ID: a proxy may quote Graph's
// answer, value and all, as an error of its own. A request ID in a header
// isn't enough, as such a proxy may pass Graph's headers on.
func TestAddPasswordRefusalKeepsOnlyGraphsOwnMessages(t *testing.T) {
	const message = "Credential lifetime exceeds the max value allowed."
	for _, tc := range []struct {
		name, inner string
		header      http.Header
		kept        bool
	}{
		{"Graph's own", graphRequest, nil, true},
		{"no innerError", "", nil, false},
		{"no request ID", `,"innerError":{"date":"2026-11-29T10:14:03"}`, nil, false},
		{"a request ID that isn't a UUID", `,"innerError":{"request-id":"not-a-request-id"}`, nil, false},
		{"a request ID in a header only", "", http.Header{"Request-Id": {"0f2b6c7e-1d3a-4c5b-9e8f-7a6b5c4d3e2f"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ge := addPasswordAnswer(t, http.StatusBadRequest, tc.header, `{"error":{"code":"Request_BadRequest","message":"`+message+`"`+tc.inner+`}}`)
			want := "Graph said: 400 Request_BadRequest: " + message
			if !tc.kept {
				want = "Graph said: 400 Request_BadRequest, with a message that Lookout withheld as it may hold a token or a client secret."
			}
			if ge.Said() != want {
				t.Errorf("said %q, want %q", ge.Said(), want)
			}
		})
	}
}

// A read's error message isn't looked in for values: its answer holds none.
func TestReadRefusalKeepsValueShapedMessages(t *testing.T) {
	s := graphtest.New(t, graphtest.ReadWriteAll)
	s.OnGraph(func(w http.ResponseWriter, _ *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprint(w, `{"error":{"code":"Request_BadRequest","message":"Invalid filter clause: a=b.","innerError":{"request-id":"0f2b6c7e-1d3a-4c5b-9e8f-7a6b5c4d3e2f"}}}`)
		return true
	})
	_, err := NewGraphClient(GraphOptions{AuthorityURL: s.URL, GraphURL: s.URL + "/v1.0"}).
		Tenant(Credentials{TenantID: graphtest.TenantID, ClientID: graphtest.ClientID, ClientSecret: "x"}).Application(t.Context(), graphtest.Other)
	ge := GraphErrorOf(err)
	if ge == nil || ge.Message != "Invalid filter clause: a=b." || ge.RequestID != uuid.MustParse("0f2b6c7e-1d3a-4c5b-9e8f-7a6b5c4d3e2f").String() {
		t.Errorf("%+v, want its message and request ID", ge)
	}
}

// A last error ends with what Graph said, in at most its limit: Lookout's own
// words are cut to fit, never Graph's.
func TestEndWithSaid(t *testing.T) {
	ge := &GraphError{Status: 400, Code: "Request_BadRequest", Message: "Too many."}
	if got, want := EndWithSaid("Lookout couldn't.", ge, 2000), "Lookout couldn't. Graph said: 400 Request_BadRequest: Too many."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := EndWithSaid("Lookout couldn't.", nil, 2000); got != "Lookout couldn't." {
		t.Errorf("without Graph, got %q", got)
	}
	got := EndWithSaid(strings.Repeat("é", 3000), ge, 2000)
	if n := len([]rune(got)); n != 2000 || !strings.HasSuffix(got, " "+ge.Said()) {
		t.Errorf("got %d characters, ending %q", n, got[len(got)-60:])
	}
	if got := EndWithSaid(strings.Repeat("x", 3000), nil, 2000); len(got) != 2000 {
		t.Errorf("without Graph, got %d characters", len(got))
	}
}

// An addPassword answer's message is withheld if it echoes the request's token,
// whatever the value rules make of it: a piece of a token may be shaped like
// prose.
func TestAddPasswordAnswerWithholdsATokenEcho(t *testing.T) {
	token := strings.Repeat("abcdefghijklmnopqrstuvwxyz", 4)
	echo := token[3:15]
	body := []byte(`{"error":{"code":"Request_BadRequest","message":"Access denied for ` + echo + ` here."` + graphRequest + `}}`)
	if mayHoldValue(body, "Access denied for "+echo+" here.") {
		t.Fatal("the echo is shaped like a value: the test doesn't test the token check")
	}
	ge := GraphErrorOf(answerError(http.StatusBadRequest, nil, body, token, true))
	if ge == nil || ge.Message != "" || !ge.Withheld {
		t.Fatalf("%+v, want its message withheld", ge)
	}
	// Without the token, it's kept.
	if ge := GraphErrorOf(answerError(http.StatusBadRequest, nil, body, "", true)); ge == nil || ge.Message == "" {
		t.Fatalf("%+v, want its message kept", ge)
	}
}
