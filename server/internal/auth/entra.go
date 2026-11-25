package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tokenerr"
)

const (
	// EntraAuthority accepts work and school accounts from any Entra tenant,
	// matching a sign-in app registration set to "accounts in any
	// organizational directory".
	EntraAuthority = "https://login.microsoftonline.com/organizations/v2.0"
	// entraDiscoveryIssuer is the issuer the multi-tenant discovery document
	// declares. Each ID token names its own tenant in place of {tenantid}.
	entraDiscoveryIssuer = "https://login.microsoftonline.com/{tenantid}/v2.0"
	entraHTTPTimeout     = 10 * time.Second
)

// entraLogin is Entra's sign-in host, whose admin-consent endpoint
// AdminConsentURL names.
const entraLogin = "https://login.microsoftonline.com"

// AdminConsentURL is Entra's v2.0 admin-consent endpoint for one Entra
// tenant and the sign-in app registration with clientID. An admin of the
// tenant opens it to approve, for everyone there, the scopes sign-in
// requests (Scopes), and Entra then returns to redirectURI, which must be
// one of the app registration's redirect URIs: the sign-in redirect URI
// is. It holds nothing secret.
func AdminConsentURL(tenantID, clientID uuid.UUID, redirectURI string) string {
	q := url.Values{
		"client_id":    {clientID.String()},
		"scope":        {strings.Join(Scopes, " ")},
		"redirect_uri": {redirectURI},
	}
	// Spaces as %20, as Microsoft's examples write them, rather than +.
	return entraLogin + "/" + url.PathEscape(tenantID.String()) + "/v2.0/adminconsent?" + strings.ReplaceAll(q.Encode(), "+", "%20")
}

// Entra is the IdentityProvider for real deployments. It reads the
// authority's discovery document on first use, and caches it and the signing
// keys, refetching the keys when a token names one it hasn't seen.
type Entra struct {
	authority    string
	clientID     string
	clientSecret string
	redirectURI  string
	httpClient   *http.Client
	verifierCfg  oidc.Config

	// discovered is set once discovery succeeds. Concurrent first sign-ins
	// share one discovery through group, and no lock is held while it runs.
	discovered atomic.Pointer[entraEndpoints]
	group      singleflight.Group
}

type entraEndpoints struct {
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
}

// NewEntra returns the Entra IdentityProvider for cfg. It doesn't contact
// Entra until the first sign-in.
func NewEntra(cfg config.Config) *Entra {
	return &Entra{
		authority:    EntraAuthority,
		clientID:     cfg.SignInClientID,
		clientSecret: cfg.SignInClientSecret.Reveal(),
		redirectURI:  cfg.SignInRedirectURI(),
		httpClient:   &http.Client{Timeout: entraHTTPTimeout},
	}
}

// discover returns the authority's endpoints, reading its discovery document
// until that succeeds once. A caller whose ctx ends stops waiting; the
// discovery itself carries on for the others.
func (e *Entra) discover(ctx context.Context) (*oauth2.Config, *oidc.IDTokenVerifier, error) {
	if d := e.discovered.Load(); d != nil {
		return d.oauth, d.verifier, nil
	}
	ch := e.group.DoChan("discover", func() (any, error) {
		if d := e.discovered.Load(); d != nil {
			return d, nil
		}
		d, err := e.fetchDiscovery(ctx)
		if err != nil {
			return nil, err
		}
		e.discovered.Store(d)
		return d, nil
	})
	select {
	case <-ctx.Done():
		return nil, nil, fmt.Errorf("%w: %w", ErrUnavailable, ctx.Err())
	case res := <-ch:
		if res.Err != nil {
			return nil, nil, res.Err
		}
		d, _ := res.Val.(*entraEndpoints)
		return d.oauth, d.verifier, nil
	}
}

func (e *Entra) fetchDiscovery(ctx context.Context) (*entraEndpoints, error) {
	// Discovery outlives the request that started it: it's shared with
	// other callers, and the provider keeps this context to fetch signing
	// keys later.
	pctx := oidc.InsecureIssuerURLContext(oidc.ClientContext(context.WithoutCancel(ctx), e.httpClient), entraDiscoveryIssuer)
	dctx, cancel := context.WithTimeout(pctx, entraHTTPTimeout)
	defer cancel()
	p, err := oidc.NewProvider(dctx, e.authority)
	if err != nil {
		return nil, fmt.Errorf("%w: read the OpenID configuration of %s: check that this server can reach login.microsoftonline.com: %w", ErrUnavailable, e.authority, discoveryError(err))
	}
	var meta struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := p.Claims(&meta); err != nil || meta.JWKSURI == "" {
		return nil, fmt.Errorf("%w: the OpenID configuration of %s has no jwks_uri", ErrUnavailable, e.authority)
	}

	return &entraEndpoints{
		oauth: &oauth2.Config{
			ClientID:     e.clientID,
			ClientSecret: e.clientSecret,
			Endpoint:     p.Endpoint(),
			RedirectURL:  e.redirectURI,
			Scopes:       Scopes,
		},
		verifier: newVerifier(oidc.NewRemoteKeySet(pctx, meta.JWKSURI), e.clientID, e.verifierCfg),
	}, nil
}

// answered finds the status at the start of what package oidc says when the
// OpenID configuration can't be read, before the whole answer.
var answered = regexp.MustCompile(`^(\d{3})\b`)

// discoveryError is why the OpenID configuration couldn't be read, bounded, and
// without what was answered.
func discoveryError(err error) error {
	if cause := tokenerr.Cause(err); errors.Unwrap(cause) != nil {
		return cause
	}
	if m := answered.FindStringSubmatch(err.Error()); m != nil {
		return errors.New("HTTP " + m[1])
	}
	return errors.New(tokenerr.Bound(quotedText.ReplaceAllString(err.Error(), "…")))
}

// AuthCodeURL implements IdentityProvider.
func (e *Entra) AuthCodeURL(ctx context.Context, req AuthRequest) (string, error) {
	oc, _, err := e.discover(ctx)
	if err != nil {
		return "", err
	}
	return oc.AuthCodeURL(req.State,
		oidc.Nonce(req.Nonce),
		oauth2.SetAuthURLParam("code_challenge", req.CodeChallenge),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
		oauth2.SetAuthURLParam("response_mode", "query"),
	), nil
}

// Exchange implements IdentityProvider.
func (e *Entra) Exchange(ctx context.Context, code, codeVerifier, nonce string) (Identity, error) {
	oc, v, err := e.discover(ctx)
	if err != nil {
		return Identity{}, err
	}
	tctx, cancel := context.WithTimeout(context.WithValue(ctx, oauth2.HTTPClient, azure.SecretClient(e.httpClient)), entraHTTPTimeout)
	defer cancel()
	tok, err := oc.Exchange(tctx, code, oauth2.VerifierOption(codeVerifier))
	if err != nil {
		// What answered may hold the client secret, the code, its verifier or
		// the tokens, so nothing of it is kept but codes and causes.
		err = tokenerr.Sanitize(err)
		var refusal *tokenerr.Refusal
		if errors.As(err, &refusal) {
			// Entra refused the code: expired, reused, or the verifier or
			// client secret is wrong.
			return Identity{}, fmt.Errorf("%w: Entra refused the authorization code: %w", ErrInvalidIDToken, err)
		}
		return Identity{}, fmt.Errorf("%w: redeem the authorization code: %w", ErrUnavailable, err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return Identity{}, fmt.Errorf("%w: the token response has no id_token", ErrInvalidIDToken)
	}
	return validateIDToken(ctx, v, raw, nonce)
}
