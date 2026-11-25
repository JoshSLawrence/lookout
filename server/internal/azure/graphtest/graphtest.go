// Package graphtest serves Entra's token endpoint and Microsoft Graph to
// tests over HTTP, with one connection's tokens carrying the permissions
// granted when they were issued, as Entra's do: a later grant changes nothing
// for a token already issued. FakeGraph, in package azure, has no tokens.
package graphtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The Microsoft Graph application permissions Server knows.
const (
	ReadAll       = "Application.Read.All"
	ReadWriteAll  = "Application.ReadWrite.All"
	ReadWriteMine = "Application.ReadWrite.OwnedBy"
	ReadPolicy    = "Policy.Read.ApplicationConfiguration"
)

// The connection, and the app registrations in its Entra tenant.
var (
	TenantID = uuid.MustParse("11111111-aaaa-4aaa-8aaa-111111111111")
	ClientID = uuid.MustParse("22222222-bbbb-4bbb-8bbb-222222222222")
	// Owned is the app registration the connection is an owner of.
	Owned = uuid.MustParse("33333333-cccc-4ccc-8ccc-333333333333")
	// Other is the one it isn't.
	Other = uuid.MustParse("44444444-dddd-4ddd-8ddd-444444444444")

	graphSP = uuid.MustParse("55555555-eeee-4eee-8eee-555555555555")
	ownSP   = uuid.MustParse("66666666-ffff-4fff-8fff-666666666666")
)

// roleIDs are the permissions' app role IDs.
var roleIDs = map[string]string{
	ReadAll:       "9a5d68dd-52b0-4cc2-bd40-abcf44ac3a30",
	ReadWriteAll:  "1bfefb4e-e0b5-418b-a88f-73c46d2cc8e9",
	ReadWriteMine: "18a4783c-866b-4cc7-a460-3d5e5662c884",
	ReadPolicy:    "be74164b-cff1-491c-8741-e671cb536e13",
}

// graphAppID is Microsoft Graph's client ID.
const graphAppID = "00000003-0000-0000-c000-000000000000"

// Request is a request Server answered for Microsoft Graph.
type Request struct {
	Method string
	// Path is its path and query, without the version.
	Path string
	// Token is the number of the token it carried: the first is 1.
	Token int
	// Status is the answer's.
	Status int
}

// Server is Entra and Microsoft Graph. Its methods and hooks may be used
// while it serves.
type Server struct {
	// URL is the base of both: the authority, and Graph under /v1.0.
	URL string

	mu      sync.Mutex
	granted []string
	// issued are the permissions each token carries: token n's at n-1.
	issued  [][]string
	revoked map[int]bool
	// asked is how many token requests were made, issued or not.
	asked     int
	requests  []Request
	passwords int
	onToken   func(w http.ResponseWriter, r *http.Request) bool
	onGraph   func(w http.ResponseWriter, r *http.Request) bool
}

// New starts a Server until the test ends, with permissions granted to the
// connection.
func New(t testing.TB, permissions ...string) *Server {
	t.Helper()
	s := &Server{granted: permissions, revoked: map[int]bool{}}
	srv := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Grant replaces the permissions granted to the connection. Tokens issued
// before keep theirs.
func (s *Server) Grant(permissions ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.granted = permissions
}

// Revoke makes Graph answer 401 to every token issued so far.
func (s *Server) Revoke() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for n := range s.issued {
		s.revoked[n+1] = true
	}
}

// OnToken runs f on each token request, before it's answered. If f returns
// true, it answered it.
func (s *Server) OnToken(f func(w http.ResponseWriter, r *http.Request) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onToken = f
}

// OnGraph runs f on each Graph request, before it's answered. If f returns
// true, it answered it.
func (s *Server) OnGraph(f func(w http.ResponseWriter, r *http.Request) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onGraph = f
}

// TokenRequests is how many token requests were made.
func (s *Server) TokenRequests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked
}

// Requests are the Graph requests answered, oldest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// Passwords is how many client secrets addPassword created.
func (s *Server) Passwords() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.passwords
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	isToken := strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token")
	s.mu.Lock()
	hook := s.onGraph
	if isToken {
		s.asked++
		hook = s.onToken
	}
	s.mu.Unlock()
	if isToken {
		// Reading the form lets the server notice a client that goes away.
		_ = r.ParseForm()
	}
	if hook != nil && hook(w, r) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if isToken {
		s.issued = append(s.issued, slices.Clone(s.granted))
		_, _ = fmt.Fprintf(w, `{"access_token":"token-%d","token_type":"Bearer","expires_in":3600}`, len(s.issued))
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/v1.0")
	req := Request{Method: r.Method, Path: path}
	if r.URL.RawQuery != "" {
		req.Path += "?" + r.URL.RawQuery
	}
	_, _ = fmt.Sscanf(r.Header.Get("Authorization"), "Bearer token-%d", &req.Token)
	var body any
	switch {
	case req.Token < 1 || req.Token > len(s.issued) || s.revoked[req.Token]:
		req.Status, body = http.StatusUnauthorized, graphError("InvalidAuthenticationToken")
	default:
		req.Status, body = s.answer(r, path, s.issued[req.Token-1])
	}
	s.requests = append(s.requests, req)
	w.WriteHeader(req.Status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

type object = map[string]any

func graphError(code string) object {
	return object{"error": object{"code": code, "message": code}}
}

// answer answers a Graph request whose token carries permissions.
func (s *Server) answer(r *http.Request, path string, permissions []string) (int, any) {
	has := func(any ...string) bool {
		return slices.ContainsFunc(any, func(p string) bool { return slices.Contains(permissions, p) })
	}
	reads := has(ReadAll, ReadWriteAll)
	query := r.URL.Query()
	app := func(id uuid.UUID, name string) object {
		return object{"id": id, "appId": id, "displayName": name, "passwordCredentials": []object{}, "keyCredentials": []object{}}
	}
	denied := func() (int, any) { return http.StatusForbidden, graphError("Authorization_RequestDenied") }

	if r.Method == http.MethodPost {
		rest, ok := strings.CutPrefix(path, "/applications/")
		id, action, _ := strings.Cut(rest, "/")
		switch {
		case !ok || action != "addPassword" && action != "removePassword":
			return http.StatusNotFound, graphError("Request_ResourceNotFound")
		case !has(ReadWriteAll) && (!has(ReadWriteMine) || id != Owned.String()):
			return denied()
		case action == "removePassword":
			return http.StatusNoContent, nil
		}
		var in struct {
			PasswordCredential struct {
				DisplayName string    `json:"displayName"`
				EndDateTime time.Time `json:"endDateTime"`
			} `json:"passwordCredential"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.PasswordCredential.DisplayName == "" {
			return http.StatusBadRequest, graphError("Request_BadRequest")
		}
		s.passwords++
		return http.StatusOK, object{"keyId": uuid.New(), "secretText": "generated", "hint": "gen",
			"displayName": in.PasswordCredential.DisplayName, "endDateTime": in.PasswordCredential.EndDateTime}
	}

	if path == "/policies/defaultAppManagementPolicy" {
		if !has(ReadPolicy) {
			return denied()
		}
		return http.StatusOK, object{"isEnabled": true, "applicationRestrictions": object{"passwordCredentials": []object{
			{"restrictionType": "passwordLifetime", "state": "enabled", "maxLifetime": "P90D"}}}}
	}
	if !reads {
		return denied()
	}
	switch path {
	case "/applications/delta":
		base := s.URL + "/v1.0/applications/delta?"
		switch {
		case query.Get("$deltatoken") != "":
			return http.StatusOK, object{"value": []object{app(Other, "Other renamed")}, "@odata.deltaLink": base + "$deltatoken=2"}
		case query.Get("$skiptoken") != "":
			return http.StatusOK, object{"value": []object{app(Other, "Other")}, "@odata.deltaLink": base + "$deltatoken=1"}
		}
		return http.StatusOK, object{"value": []object{app(Owned, "Owned")}, "@odata.nextLink": base + "$skiptoken=1"}
	case "/applications":
		return http.StatusOK, object{"value": []object{
			{"id": Owned, "owners": []object{{"id": ownSP}}}, {"id": Other, "owners": []object{}}}}
	case "/applications/" + Owned.String() + "/owners":
		return http.StatusOK, object{"value": []object{{"id": ownSP}}}
	case "/applications/" + Other.String() + "/owners":
		return http.StatusOK, object{"value": []object{}}
	case "/applications/" + Owned.String(), "/applications(appId='" + Owned.String() + "')":
		return http.StatusOK, app(Owned, "Owned")
	case "/applications/" + Other.String(), "/applications(appId='" + Other.String() + "')":
		return http.StatusOK, app(Other, "Other")
	case "/servicePrincipals(appId='" + graphAppID + "')":
		roles := []object{}
		for name, id := range roleIDs {
			roles = append(roles, object{"id": id, "value": name})
		}
		return http.StatusOK, object{"id": graphSP, "appRoles": roles}
	case "/servicePrincipals(appId='" + ClientID.String() + "')":
		return http.StatusOK, object{"id": ownSP, "appOwnerOrganizationId": TenantID}
	case "/servicePrincipals/" + ownSP.String() + "/appRoleAssignments":
		// What's granted now, as the directory has it, whatever the token
		// carries.
		assignments := []object{}
		for _, p := range s.granted {
			assignments = append(assignments, object{"appRoleId": roleIDs[p], "resourceId": graphSP})
		}
		return http.StatusOK, object{"value": assignments}
	}
	return http.StatusNotFound, graphError("Request_ResourceNotFound")
}
