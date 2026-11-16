package auth

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"
)

const (
	testClientID = "11111111-2222-3333-4444-555555555555"
	testTenantID = "aaaaaaaa-1111-4111-8111-111111111111"
	testObjectID = "bbbbbbbb-2222-4222-8222-222222222222"
	testNonce    = "the-nonce"
	testKeyID    = "test-key"
)

var testNow = time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)

func newTestKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// validClaims are the claims Entra puts in a v2.0 ID token for a work
// account.
func validClaims() map[string]any {
	return map[string]any{
		"iss":                "https://login.microsoftonline.com/" + testTenantID + "/v2.0",
		"aud":                testClientID,
		"sub":                "pairwise-subject",
		"iat":                testNow.Add(-time.Minute).Unix(),
		"nbf":                testNow.Add(-time.Minute).Unix(),
		"exp":                testNow.Add(time.Hour).Unix(),
		"nonce":              testNonce,
		"tid":                testTenantID,
		"oid":                testObjectID,
		"name":               "Avery Example",
		"preferred_username": "avery@contoso.example",
		"email":              "avery.email@contoso.example",
		"ver":                "2.0",
	}
}

func sign(t *testing.T, key any, alg jose.SignatureAlgorithm, kid string, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: jose.JSONWebKey{Key: key, KeyID: kid}}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func testVerifier(pub crypto.PublicKey) *oidc.IDTokenVerifier {
	return newVerifier(&oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{pub}}, testClientID, oidc.Config{Now: func() time.Time { return testNow }})
}

func TestValidateIDTokenAcceptsAValidToken(t *testing.T) {
	key := newTestKey(t)
	id, err := validateIDToken(t.Context(), testVerifier(&key.PublicKey), sign(t, key, jose.RS256, testKeyID, validClaims()), testNonce)
	if err != nil {
		t.Fatalf("validateIDToken: %v", err)
	}
	want := Identity{
		TenantID:    uuid.MustParse(testTenantID),
		ObjectID:    uuid.MustParse(testObjectID),
		DisplayName: "Avery Example",
		Email:       "avery.email@contoso.example",
		Username:    "avery@contoso.example",
		UPN:         "avery@contoso.example",
	}
	if id != want {
		t.Errorf("identity = %+v, want %+v", id, want)
	}
}

func TestValidateIDTokenFallsBackForTheDisplayName(t *testing.T) {
	key := newTestKey(t)
	claims := validClaims()
	delete(claims, "name")
	id, err := validateIDToken(t.Context(), testVerifier(&key.PublicKey), sign(t, key, jose.RS256, testKeyID, claims), testNonce)
	if err != nil {
		t.Fatalf("validateIDToken: %v", err)
	}
	if id.DisplayName != "avery@contoso.example" {
		t.Errorf("DisplayName = %q, want the preferred_username", id.DisplayName)
	}
}

func TestValidateIDTokenRejects(t *testing.T) {
	key := newTestKey(t)
	otherKey := newTestKey(t)

	edit := func(f func(map[string]any)) map[string]any {
		c := maps.Clone(validClaims())
		f(c)
		return c
	}
	const otherTenant = "cccccccc-3333-4333-8333-333333333333"

	for _, tc := range []struct {
		name  string
		token func() string
		nonce string
		want  error
	}{
		{
			name: "an issuer for another tenant",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) {
					c["iss"] = "https://login.microsoftonline.com/" + otherTenant + "/v2.0"
				}))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "the multi-tenant placeholder issuer",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) {
					c["iss"] = "https://login.microsoftonline.com/{tenantid}/v2.0"
				}))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "a v1.0 issuer",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) {
					c["iss"] = "https://sts.windows.net/" + testTenantID + "/"
				}))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "an issuer on another host",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) {
					c["iss"] = "https://login.example/" + testTenantID + "/v2.0"
				}))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "another audience",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) { c["aud"] = "99999999-9999-9999-9999-999999999999" }))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "several audiences",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) {
					c["aud"] = []string{testClientID, "99999999-9999-9999-9999-999999999999"}
				}))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "an expired token",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) { c["exp"] = testNow.Add(-time.Second).Unix() }))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "no expiry",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) { delete(c, "exp") }))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "a token that isn't valid yet",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) { c["nbf"] = testNow.Add(time.Hour).Unix() }))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "a nonce mismatch",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) { c["nonce"] = "another-nonce" }))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "no nonce",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) { delete(c, "nonce") }))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "an empty expected nonce",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) { c["nonce"] = "" }))
			},
			nonce: "-",
			want:  ErrInvalidIDToken,
		},
		{
			name: "a personal Microsoft account",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) {
					c["tid"] = PersonalAccountTenantID.String()
					c["iss"] = "https://login.microsoftonline.com/" + PersonalAccountTenantID.String() + "/v2.0"
				}))
			},
			want: ErrPersonalAccount,
		},
		{
			// A guest's token from tenant T, after the person rewrote the
			// authorize URL to /T/: their home tenant authenticated them, and
			// preferred_username is their home address, not an #EXT# UPN.
			name: "a guest (B2B) token",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) {
					c["idp"] = "https://sts.windows.net/2f6a9c1e-5b7d-4e3a-8c0f-9d1b2a3c4e5f/"
					c["preferred_username"] = "dana@fabrikam.example"
				}))
			},
			want: ErrGuestAccount,
		},
		{
			name: "a guest token from a personal Microsoft account",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) { c["idp"] = "live.com" }))
			},
			want: ErrGuestAccount,
		},
		{
			name: "a tid that isn't a GUID",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) {
					c["tid"] = "contoso"
					c["iss"] = "https://login.microsoftonline.com/contoso/v2.0"
				}))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "a tid that isn't in canonical form",
			token: func() string {
				upper := strings.ToUpper(testTenantID)
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) {
					c["tid"] = upper
					c["iss"] = "https://login.microsoftonline.com/" + upper + "/v2.0"
				}))
			},
			want: ErrInvalidIDToken,
		},
		{
			name: "no oid",
			token: func() string {
				return sign(t, key, jose.RS256, testKeyID, edit(func(c map[string]any) { delete(c, "oid") }))
			},
			want: ErrInvalidIDToken,
		},
		{
			name:  "a signature from another key",
			token: func() string { return sign(t, otherKey, jose.RS256, testKeyID, validClaims()) },
			want:  ErrInvalidIDToken,
		},
		{
			name:  "an HMAC signature",
			token: func() string { return sign(t, []byte(strings.Repeat("k", 32)), jose.HS256, testKeyID, validClaims()) },
			want:  ErrInvalidIDToken,
		},
		{
			name: "no signature",
			token: func() string {
				raw := sign(t, key, jose.RS256, testKeyID, validClaims())
				return raw[:strings.LastIndex(raw, ".")+1]
			},
			want: ErrInvalidIDToken,
		},
		{
			name:  "garbage",
			token: func() string { return "not.a.jwt" },
			want:  ErrInvalidIDToken,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nonce := testNonce
			if tc.nonce == "-" {
				nonce = ""
			}
			_, err := validateIDToken(t.Context(), testVerifier(&key.PublicKey), tc.token(), nonce)
			if !errors.Is(err, tc.want) {
				t.Fatalf("validateIDToken error = %v, want %v", err, tc.want)
			}
			t.Logf("rejected: %v", err)
		})
	}
}

func TestVerifiedUPN(t *testing.T) {
	for in, want := range map[string]string{
		"avery@contoso.example":                               "avery@contoso.example",
		"  Avery.Example@Contoso.Example ":                    "Avery.Example@Contoso.Example",
		"avery@contoso.onmicrosoft.com":                       "avery@contoso.onmicrosoft.com",
		"avery_fabrikam.example#EXT#@contoso.onmicrosoft.com": "",
		"avery_fabrikam.example#ext#@contoso.onmicrosoft.com": "",
		"":                                       "",
		"avery":                                  "",
		"@contoso.example":                       "",
		"avery@":                                 "",
		"avery@localhost":                        "",
		"avery@contoso..example":                 "",
		"avery@-contoso.example":                 "",
		"avery@contoso.example@fabrikam.example": "",
		"Avery <avery@contoso.example>":          "",
		"+15555550100":                           "",
	} {
		if got := VerifiedUPN(in); got != want {
			t.Errorf("VerifiedUPN(%q) = %q, want %q", in, got, want)
		}
	}
}

// A member's token has no idp claim, or one naming the issuing tenant
// itself, and is accepted.
func TestValidateIDTokenAcceptsHomeTenantTokens(t *testing.T) {
	key := newTestKey(t)
	for name, idp := range map[string]any{
		"no idp":                                nil,
		"idp is the issuer":                     "https://login.microsoftonline.com/" + testTenantID + "/v2.0",
		"idp is the issuing tenant's v1 issuer": "https://sts.windows.net/" + testTenantID + "/",
	} {
		claims := validClaims()
		if idp != nil {
			claims["idp"] = idp
		}
		id, err := validateIDToken(t.Context(), testVerifier(&key.PublicKey), sign(t, key, jose.RS256, testKeyID, claims), testNonce)
		if err != nil {
			t.Errorf("%s: validateIDToken: %v", name, err)
			continue
		}
		if id.UPN != "avery@contoso.example" {
			t.Errorf("%s: UPN = %q", name, id.UPN)
		}
	}
}

func TestValidateIDTokenDoesNotTrustAGuestUPN(t *testing.T) {
	key := newTestKey(t)
	claims := validClaims()
	claims["preferred_username"] = "dana_fabrikam.example#EXT#@contoso.onmicrosoft.com"
	id, err := validateIDToken(t.Context(), testVerifier(&key.PublicKey), sign(t, key, jose.RS256, testKeyID, claims), testNonce)
	if err != nil {
		t.Fatalf("validateIDToken: %v", err)
	}
	if id.UPN != "" || id.Username == "" {
		t.Errorf("UPN = %q, Username = %q; want no UPN, and the username kept for display", id.UPN, id.Username)
	}
}
