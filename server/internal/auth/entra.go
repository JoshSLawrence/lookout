package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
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

	mu       sync.Mutex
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

// discover reads the discovery document, once it succeeds.
func (e *Entra) discover(ctx context.Context) (*oauth2.Config, *oidc.IDTokenVerifier, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.oauth != nil {
		return e.oauth, e.verifier, nil
	}

	// The provider keeps this context to fetch signing keys later, so it
	// mustn't be cancelled with the request that happened to discover it.
	pctx := oidc.InsecureIssuerURLContext(oidc.ClientContext(context.WithoutCancel(ctx), e.httpClient), entraDiscoveryIssuer)
	dctx, cancel := context.WithTimeout(pctx, entraHTTPTimeout)
	defer cancel()
	p, err := oidc.NewProvider(dctx, e.authority)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: read the OpenID configuration of %s: check that this server can reach login.microsoftonline.com: %w", ErrUnavailable, e.authority, err)
	}
	var meta struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := p.Claims(&meta); err != nil || meta.JWKSURI == "" {
		return nil, nil, fmt.Errorf("%w: the OpenID configuration of %s has no jwks_uri", ErrUnavailable, e.authority)
	}

	e.oauth = &oauth2.Config{
		ClientID:     e.clientID,
		ClientSecret: e.clientSecret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  e.redirectURI,
		Scopes:       Scopes,
	}
	e.verifier = newVerifier(oidc.NewRemoteKeySet(pctx, meta.JWKSURI), e.clientID, e.verifierCfg)
	return e.oauth, e.verifier, nil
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
	tctx, cancel := context.WithTimeout(context.WithValue(ctx, oauth2.HTTPClient, e.httpClient), entraHTTPTimeout)
	defer cancel()
	tok, err := oc.Exchange(tctx, code, oauth2.VerifierOption(codeVerifier))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) {
			// Entra refused the code: expired, reused, or the verifier or
			// client secret is wrong. Only the error code is safe to log.
			return Identity{}, fmt.Errorf("%w: Entra refused the authorization code: %s %s", ErrInvalidIDToken, re.ErrorCode, re.ErrorDescription)
		}
		return Identity{}, fmt.Errorf("%w: redeem the authorization code: %w", ErrUnavailable, err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return Identity{}, fmt.Errorf("%w: the token response has no id_token", ErrInvalidIDToken)
	}
	return validateIDToken(ctx, v, raw, nonce)
}
