package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// testSecret is random, so no credential-like literal is checked in.
var testSecret = rand.Text()

// The admin-consent link is Entra's v2.0 endpoint for the tenant, asking for
// exactly the scopes sign-in does, and returning to the sign-in redirect
// URI.
func TestAdminConsentURL(t *testing.T) {
	tenant := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	client := uuid.MustParse("22222222-2222-4222-8222-222222222222")
	got := AdminConsentURL(tenant, client, "https://lookout.contoso.example/api/v1/auth/callback")
	want := "https://login.microsoftonline.com/11111111-1111-4111-8111-111111111111/v2.0/adminconsent?" +
		"client_id=22222222-2222-4222-8222-222222222222" +
		"&redirect_uri=https%3A%2F%2Flookout.contoso.example%2Fapi%2Fv1%2Fauth%2Fcallback" +
		"&scope=openid%20profile%20email"
	if got != want {
		t.Errorf("AdminConsentURL =\n%s\nwant\n%s", got, want)
	}
}

// entraStub serves the parts of the Entra multi-tenant authority Lookout
// uses: discovery, signing keys and the token endpoint.
type entraStub struct {
	t   *testing.T
	srv *httptest.Server
	key *rsa.PrivateKey

	mu          sync.Mutex
	discoveries int
	// release, when set, holds discovery requests until it's closed.
	release   chan struct{}
	challenge string // the code_challenge the test expects
	claims    map[string]any
	tokenErr  bool
	// answer, if set, answers token requests instead.
	answer http.HandlerFunc
	// discovery and keys, if set, answer those requests instead.
	discovery, keys http.HandlerFunc
}

func newEntraStub(t *testing.T) *entraStub {
	s := &entraStub{t: t, key: newTestKey(t), claims: validClaims()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /organizations/v2.0/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.discoveries++
		release := s.release
		s.mu.Unlock()
		if release != nil {
			<-release
		}
		if s.discovery != nil {
			s.discovery(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                entraDiscoveryIssuer,
			"authorization_endpoint":                s.srv.URL + "/organizations/oauth2/v2.0/authorize",
			"token_endpoint":                        s.srv.URL + "/organizations/oauth2/v2.0/token",
			"jwks_uri":                              s.srv.URL + "/organizations/discovery/v2.0/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /organizations/discovery/v2.0/keys", func(w http.ResponseWriter, r *http.Request) {
		if s.keys != nil {
			s.keys(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &s.key.PublicKey, KeyID: testKeyID, Use: "sig"},
		}})
	})
	mux.HandleFunc("POST /organizations/oauth2/v2.0/token", s.token)
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func (s *entraStub) token(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := r.ParseForm(); err != nil {
		s.t.Errorf("token request: %v", err)
	}
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	verifier := r.PostForm.Get("code_verifier")
	switch {
	case s.answer != nil:
		s.answer(w, r)
		return
	case s.tokenErr:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"AADSTS54005: the code was already redeemed."}`))
		return
	case r.PostForm.Get("grant_type") != "authorization_code", r.PostForm.Get("code") != "the-code":
		s.t.Errorf("token request form = %v, want an authorization_code grant for the-code", r.PostForm)
	case id != testClientID || secret != testSecret:
		s.t.Errorf("token request authenticated as %q, want the sign-in app registration with its client secret", id)
	case r.PostForm.Get("redirect_uri") != "https://lookout.contoso.example/api/v1/auth/callback":
		s.t.Errorf("redirect_uri = %q", r.PostForm.Get("redirect_uri"))
	case oauth2.S256ChallengeFromVerifier(verifier) != s.challenge:
		s.t.Errorf("code_verifier %q doesn't match the S256 code_challenge %q", verifier, s.challenge)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"token_type":   "Bearer",
		"access_token": "unused",
		"expires_in":   3600,
		"id_token":     sign(s.t, s.key, jose.RS256, testKeyID, s.claims),
	})
}

func newTestEntra(stub *entraStub) *Entra {
	e := NewEntra(config.Config{
		PublicBaseURL:      "https://lookout.contoso.example",
		SignInClientID:     testClientID,
		SignInClientSecret: logging.Secret(testSecret),
	})
	e.authority = stub.srv.URL + "/organizations/v2.0"
	e.verifierCfg.Now = func() time.Time { return testNow }
	return e
}

func TestEntraAuthCodeURL(t *testing.T) {
	stub := newEntraStub(t)
	e := newTestEntra(stub)
	raw, err := e.AuthCodeURL(t.Context(), AuthRequest{State: "the-state", Nonce: testNonce, CodeChallenge: "the-challenge"})
	if err != nil {
		t.Fatalf("AuthCodeURL: %v", err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != stub.srv.URL+"/organizations/oauth2/v2.0/authorize" {
		t.Errorf("authorize endpoint = %q", got)
	}
	q := u.Query()
	for k, want := range map[string]string{
		"client_id":             testClientID,
		"redirect_uri":          "https://lookout.contoso.example/api/v1/auth/callback",
		"response_type":         "code",
		"response_mode":         "query",
		"scope":                 "openid profile email",
		"state":                 "the-state",
		"nonce":                 testNonce,
		"code_challenge":        "the-challenge",
		"code_challenge_method": "S256",
	} {
		if got := q.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestEntraExchange(t *testing.T) {
	stub := newEntraStub(t)
	e := newTestEntra(stub)
	verifier := oauth2.GenerateVerifier()
	stub.challenge = oauth2.S256ChallengeFromVerifier(verifier)

	id, err := e.Exchange(t.Context(), "the-code", verifier, testNonce)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if id.TenantID.String() != testTenantID || id.ObjectID.String() != testObjectID {
		t.Errorf("identity = %+v", id)
	}
}

func TestEntraExchangeValidatesTheIDToken(t *testing.T) {
	stub := newEntraStub(t)
	e := newTestEntra(stub)
	verifier := oauth2.GenerateVerifier()
	stub.challenge = oauth2.S256ChallengeFromVerifier(verifier)

	if _, err := e.Exchange(t.Context(), "the-code", verifier, "another-nonce"); !errors.Is(err, ErrInvalidIDToken) {
		t.Errorf("Exchange with the wrong nonce: error = %v, want ErrInvalidIDToken", err)
	}

	stub.mu.Lock()
	stub.claims["tid"] = PersonalAccountTenantID.String()
	stub.claims["iss"] = IssuerForTenant(PersonalAccountTenantID.String())
	stub.mu.Unlock()
	if _, err := e.Exchange(t.Context(), "the-code", verifier, testNonce); !errors.Is(err, ErrPersonalAccount) {
		t.Errorf("Exchange for a personal account: error = %v, want ErrPersonalAccount", err)
	}
}

func TestEntraExchangeReportsARefusedCode(t *testing.T) {
	stub := newEntraStub(t)
	stub.tokenErr = true
	_, err := newTestEntra(stub).Exchange(t.Context(), "the-code", oauth2.GenerateVerifier(), testNonce)
	if !errors.Is(err, ErrInvalidIDToken) || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("error = %v, want ErrInvalidIDToken naming invalid_grant", err)
	}
	if strings.Contains(err.Error(), testSecret) {
		t.Errorf("error leaks the client secret: %v", err)
	}
}

func TestEntraUnreachable(t *testing.T) {
	stub := newEntraStub(t)
	e := newTestEntra(stub)
	stub.srv.Close()
	if _, err := e.AuthCodeURL(t.Context(), AuthRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("AuthCodeURL error = %v, want ErrUnavailable", err)
	}
	if _, err := e.Exchange(t.Context(), "code", "verifier", testNonce); !errors.Is(err, ErrUnavailable) {
		t.Errorf("Exchange error = %v, want ErrUnavailable", err)
	}
}

func TestEntraDiscoversOnceForConcurrentSignIns(t *testing.T) {
	stub := newEntraStub(t)
	stub.release = make(chan struct{})
	e := newTestEntra(stub)

	// A caller that gives up doesn't hold up, or break, the others.
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.AuthCodeURL(cancelled, AuthRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("cancelled caller: error = %v, want ErrUnavailable", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for range 10 {
		wg.Go(func() {
			_, err := e.AuthCodeURL(t.Context(), AuthRequest{State: "s", Nonce: "n", CodeChallenge: "c"})
			errs <- err
		})
	}
	close(stub.release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("AuthCodeURL: %v", err)
		}
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.discoveries != 1 {
		t.Errorf("read the discovery document %d times, want once", stub.discoveries)
	}
}
