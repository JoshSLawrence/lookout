package auth

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/subtle"
	"embed"
	"fmt"
	"html/template"
	"net/url"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

// FakeSignInPagePath is where the fake identity provider's sign-in page is
// served: it stands in for Entra's authorize endpoint.
const FakeSignInPagePath = "/api/v1/auth/fake/authorize"

const (
	fakeCodeLifetime = 5 * time.Minute
	// fakeMaxCodes bounds memory if the page is loaded over and over.
	fakeMaxCodes  = 10_000
	fakeKeyID     = "lookout-fake"
	fakeTokenLife = 10 * time.Minute
)

// FakeIdentity is a seeded identity on the fake sign-in page.
type FakeIdentity struct {
	// Key identifies the identity on the page, for tests.
	Key string
	Identity
	// Note says what happens when this identity signs in.
	Note string
}

var (
	contosoTenantID  = uuid.MustParse(config.FakeOperatorTenantID)
	fabrikamTenantID = uuid.MustParse("2f6a9c1e-5b7d-4e3a-8c0f-9d1b2a3c4e5f")
	tailspinTenantID = uuid.MustParse("7c3e5a9d-2b4f-4d6e-a1c8-3f5b7d9e1a2c")
)

// FakeIdentities are the identities the fake sign-in page lists.
var FakeIdentities = []FakeIdentity{
	{
		Key: "operator",
		Identity: Identity{
			TenantID:    contosoTenantID,
			ObjectID:    uuid.MustParse(config.FakeOperatorObjectID),
			DisplayName: "Avery Operator",
			Email:       "avery@contoso.example",
			Username:    "avery@contoso.example",
			UPN:         "avery@contoso.example",
		},
		Note: "Platform operator. Signs in.",
	},
	{
		Key: "member",
		Identity: Identity{
			TenantID:    contosoTenantID,
			ObjectID:    uuid.MustParse("33d3e7a2-3aad-40d7-9375-f3ef56845c59"),
			DisplayName: "Blake Member",
			Email:       "blake@contoso.example",
			Username:    "blake@contoso.example",
			UPN:         "blake@contoso.example",
		},
		Note: "Not a Platform operator, and the Entra tenant isn't registered to an Organization. Rejected unless invited, or already an Organization member.",
	},
	{
		Key: "invitee",
		Identity: Identity{
			TenantID:    fabrikamTenantID,
			ObjectID:    uuid.MustParse("6b0e4f21-8d3c-4a7e-b1f5-2c9d8e7a6f40"),
			DisplayName: "Dana Invitee",
			Email:       "Dana@Fabrikam.example",
			Username:    "dana@fabrikam.example",
			UPN:         "dana@fabrikam.example",
		},
		Note: "From another Entra tenant. Invite dana@fabrikam.example to let her sign in.",
	},
	{
		// The end-to-end tests never have Robin accept an Invitation, so
		// there's always someone who can sign in with no Organizations.
		Key: "newcomer",
		Identity: Identity{
			TenantID:    fabrikamTenantID,
			ObjectID:    uuid.MustParse("edafc53e-5efc-4bd7-9963-c6d4b49e5419"),
			DisplayName: "Robin Newcomer",
			Email:       "robin@fabrikam.example",
			Username:    "robin@fabrikam.example",
			UPN:         "robin@fabrikam.example",
		},
		Note: "From another Entra tenant. Invite robin@fabrikam.example to let them sign in.",
	},
	{
		Key: "spoofer",
		Identity: Identity{
			TenantID:    tailspinTenantID,
			ObjectID:    uuid.MustParse("9a4c2e7b-1f3d-4b6a-8e5c-0d2f4a6b8c1e"),
			DisplayName: "Mallory Spoofer",
			// Her tenant admin set her email to Dana's address. Her UPN can
			// only be in a domain her own tenant has verified.
			Email:    "dana@fabrikam.example",
			Username: "mallory@tailspin.example",
			UPN:      "mallory@tailspin.example",
		},
		Note: "Her email claim copies Dana's address, but Invitations match only the UPN, so Dana's never let her in.",
	},
	{
		Key: "personal",
		Identity: Identity{
			TenantID:    PersonalAccountTenantID,
			ObjectID:    uuid.MustParse("08b7029d-9548-4739-92ac-85407eed41b0"),
			DisplayName: "Casey Personal",
			Email:       "casey@outlook.example",
			Username:    "casey@outlook.example",
			UPN:         "casey@outlook.example",
		},
		Note: "Personal Microsoft account. Always rejected.",
	},
}

// FakeIdentityProvider stands in for Entra in fake mode. Its sign-in page
// lists FakeIdentities; choosing one redirects to the real callback with an
// authorization code. Exchange checks the PKCE verifier, issues a real
// signed ID token and validates it exactly as the Entra implementation does.
type FakeIdentityProvider struct {
	baseURL     string
	redirectURI string
	clientID    string
	key         *rsa.PrivateKey
	verifier    *oidc.IDTokenVerifier
	now         func() time.Time

	mu    sync.Mutex
	codes map[string]fakeCode
}

type fakeCode struct {
	identity  Identity
	nonce     string
	challenge string
	expires   time.Time
}

// fakeSigningKey is the key every FakeIdentityProvider in the process signs
// with. Only Exchange uses it, to issue an ID token and validate it, so
// nothing depends on one provider's key differing from another's. A process
// has one provider, except for tests, which make hundreds, and generating a
// key for each is slow.
var fakeSigningKey = sync.OnceValues(func() (*rsa.PrivateKey, error) {
	return rsa.GenerateKey(rand.Reader, 2048)
})

// NewFake returns a FakeIdentityProvider for cfg.
func NewFake(cfg config.Config) (*FakeIdentityProvider, error) {
	key, err := fakeSigningKey()
	if err != nil {
		return nil, fmt.Errorf("generate the fake identity provider's signing key: %w", err)
	}
	f := &FakeIdentityProvider{
		baseURL:     cfg.PublicBaseURL,
		redirectURI: cfg.SignInRedirectURI(),
		clientID:    cfg.SignInClientID,
		key:         key,
		now:         time.Now,
		codes:       map[string]fakeCode{},
	}
	f.verifier = newVerifier(&oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}, f.clientID, oidc.Config{})
	return f, nil
}

// AuthCodeURL implements IdentityProvider. It points at the fake sign-in
// page.
func (f *FakeIdentityProvider) AuthCodeURL(_ context.Context, req AuthRequest) (string, error) {
	q := url.Values{
		"state":                 {req.State},
		"nonce":                 {req.Nonce},
		"code_challenge":        {req.CodeChallenge},
		"code_challenge_method": {"S256"},
	}
	return f.baseURL + FakeSignInPagePath + "?" + q.Encode(), nil
}

//go:embed fake_signin.html.tmpl
var fakeTemplates embed.FS

var fakePage = template.Must(template.ParseFS(fakeTemplates, "fake_signin.html.tmpl"))

type fakePageChoice struct {
	FakeIdentity
	URL string
}

// SignInPage renders the fake sign-in page for an authorization request. It
// issues one single-use authorization code per identity.
func (f *FakeIdentityProvider) SignInPage(state, nonce, codeChallenge string) ([]byte, error) {
	f.mu.Lock()
	now := f.now()
	for code, c := range f.codes {
		if now.After(c.expires) {
			delete(f.codes, code)
		}
	}
	if len(f.codes)+len(FakeIdentities) > fakeMaxCodes {
		clear(f.codes)
	}
	choices := make([]fakePageChoice, 0, len(FakeIdentities))
	for _, id := range FakeIdentities {
		code := oauth2.GenerateVerifier()
		f.codes[code] = fakeCode{identity: id.Identity, nonce: nonce, challenge: codeChallenge, expires: now.Add(fakeCodeLifetime)}
		q := url.Values{"code": {code}, "state": {state}}
		choices = append(choices, fakePageChoice{FakeIdentity: id, URL: f.redirectURI + "?" + q.Encode()})
	}
	f.mu.Unlock()

	var buf bytes.Buffer
	if err := fakePage.Execute(&buf, choices); err != nil {
		return nil, fmt.Errorf("render the fake sign-in page: %w", err)
	}
	return buf.Bytes(), nil
}

// Exchange implements IdentityProvider.
func (f *FakeIdentityProvider) Exchange(ctx context.Context, code, codeVerifier, nonce string) (Identity, error) {
	f.mu.Lock()
	c, ok := f.codes[code]
	delete(f.codes, code)
	f.mu.Unlock()

	if !ok || f.now().After(c.expires) {
		return Identity{}, fmt.Errorf("%w: unknown, used or expired authorization code", ErrInvalidIDToken)
	}
	if subtle.ConstantTimeCompare([]byte(oauth2.S256ChallengeFromVerifier(codeVerifier)), []byte(c.challenge)) != 1 {
		return Identity{}, fmt.Errorf("%w: the PKCE code verifier doesn't match the code challenge", ErrInvalidIDToken)
	}
	raw, err := f.issueIDToken(c.identity, c.nonce)
	if err != nil {
		return Identity{}, err
	}
	return validateIDToken(ctx, f.verifier, raw, nonce)
}

func (f *FakeIdentityProvider) issueIDToken(id Identity, nonce string) (string, error) {
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: f.key, KeyID: fakeKeyID}},
		(&jose.SignerOptions{}).WithType("JWT"),
	)
	if err != nil {
		return "", fmt.Errorf("create the fake ID token signer: %w", err)
	}
	now := f.now()
	tid := id.TenantID.String()
	claims := map[string]any{
		"iss":                IssuerForTenant(tid),
		"aud":                f.clientID,
		"sub":                id.ObjectID.String(),
		"iat":                now.Unix(),
		"nbf":                now.Unix(),
		"exp":                now.Add(fakeTokenLife).Unix(),
		"nonce":              nonce,
		"tid":                tid,
		"oid":                id.ObjectID.String(),
		"name":               id.DisplayName,
		"preferred_username": id.Username,
		"email":              id.Email,
		"ver":                "2.0",
	}
	raw, err := jwt.Signed(signer).Claims(claims).Serialize()
	if err != nil {
		return "", fmt.Errorf("sign the fake ID token: %w", err)
	}
	return raw, nil
}
