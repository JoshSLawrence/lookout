package auth

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/go-jose/go-jose/v4"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

// EnvLiveEntra opts in to tests that reach the real Entra authority,
// login.microsoftonline.com. They need no credentials.
const EnvLiveEntra = "LOOKOUT_TEST_LIVE_ENTRA"

// TestLiveEntraDiscoveryAndKeys reads the real multi-tenant authority's
// discovery document and signing keys, and checks that a token signed by
// anyone else is rejected after the keys are fetched.
func TestLiveEntraDiscoveryAndKeys(t *testing.T) {
	if os.Getenv(EnvLiveEntra) == "" {
		t.Skip(EnvLiveEntra + " is not set: set it to 1 to test against login.microsoftonline.com")
	}
	e := NewEntra(config.Config{
		PublicBaseURL:  "https://lookout.contoso.example",
		SignInClientID: testClientID,
	})
	oc, v, err := e.discover(t.Context())
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if oc.Endpoint.AuthURL != "https://login.microsoftonline.com/organizations/oauth2/v2.0/authorize" {
		t.Errorf("authorize endpoint = %q", oc.Endpoint.AuthURL)
	}
	if oc.Endpoint.TokenURL != "https://login.microsoftonline.com/organizations/oauth2/v2.0/token" {
		t.Errorf("token endpoint = %q", oc.Endpoint.TokenURL)
	}

	// The signing keys: fetch them directly to check their shape.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://login.microsoftonline.com/organizations/discovery/v2.0/keys", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.httpClient.Do(req)
	if err != nil {
		t.Fatalf("fetch signing keys: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	var keys jose.JSONWebKeySet
	if err := json.NewDecoder(res.Body).Decode(&keys); err != nil {
		t.Fatalf("decode signing keys: %v", err)
	}
	if len(keys.Keys) == 0 {
		t.Fatal("the authority publishes no signing keys")
	}
	for _, k := range keys.Keys {
		if k.KeyID == "" || k.Algorithm != "" && k.Algorithm != "RS256" {
			t.Errorf("unexpected signing key %q with algorithm %q", k.KeyID, k.Algorithm)
		}
	}

	// A token with a real key ID but a forged signature: the verifier must
	// fetch the real keys through the discovered jwks_uri, then reject it.
	forged := sign(t, newTestKey(t), jose.RS256, keys.Keys[0].KeyID, validClaims())
	_, err = validateIDToken(t.Context(), v, forged, testNonce)
	if err == nil {
		t.Fatal("a forged token passed validation")
	}
	if strings.Contains(err.Error(), "fetching keys") {
		t.Fatalf("the verifier couldn't fetch the authority's keys: %v", err)
	}
	t.Logf("forged token rejected as expected: %v", err)
}
