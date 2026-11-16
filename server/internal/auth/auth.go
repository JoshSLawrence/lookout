// Package auth signs people in through the deployment's sign-in app
// registration (ADR-0009): the OIDC authorization-code flow with PKCE, and
// validation of the ID token it returns. New selects the real Entra
// implementation or the fake one from config.
//
// Everything after the identity provider (the sign-in gate, Accounts and
// sessions) lives in package signin and package session, and runs the same
// code in both modes.
package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

// Scopes are the only scopes Lookout requests: the sign-in app registration
// has no data permissions.
var Scopes = []string{"openid", "profile", "email"}

// Identity is a person as their validated ID token describes them.
type Identity struct {
	// TenantID is the person's home Entra tenant.
	TenantID uuid.UUID
	// ObjectID is the person's object ID in TenantID.
	ObjectID uuid.UUID
	// DisplayName is never empty.
	DisplayName string
	// Email is empty when Entra doesn't supply one. It's for display only:
	// the person's tenant admin can set it to any address, so Lookout never
	// authorizes anything on it.
	Email string
	// Username is the preferred_username, usually the UPN. It may be empty.
	Username string
	// UPN is Username when it's a user principal name whose domain the
	// issuing tenant has verified (see VerifiedUPN), and empty otherwise.
	// It's the only address Invitations are matched against.
	UPN string
}

// AuthRequest is what the authorization request sends to the identity
// provider.
type AuthRequest struct {
	State string
	Nonce string
	// CodeChallenge is the PKCE S256 challenge of the flow's code verifier.
	CodeChallenge string
}

// IdentityProvider runs the authorization-code flow with PKCE.
type IdentityProvider interface {
	// AuthCodeURL returns the URL that sends the browser to the identity
	// provider to sign in.
	AuthCodeURL(ctx context.Context, req AuthRequest) (string, error)
	// Exchange redeems an authorization code with the flow's code verifier
	// and returns the identity from the validated ID token, whose nonce must
	// equal nonce.
	Exchange(ctx context.Context, code, codeVerifier, nonce string) (Identity, error)
}

var (
	// ErrUnavailable means the identity provider couldn't be reached.
	ErrUnavailable = errors.New("can't reach the identity provider")
	// ErrInvalidIDToken means the ID token failed validation, or the code
	// couldn't be redeemed for one.
	ErrInvalidIDToken = errors.New("invalid ID token")
	// ErrPersonalAccount means a personal Microsoft account signed in.
	// Lookout only accepts work and school accounts.
	ErrPersonalAccount = errors.New("personal Microsoft accounts can't sign in to Lookout")
	// ErrGuestAccount means the ID token is a guest's (B2B) token, issued by
	// a tenant other than the one that authenticated the person, for
	// example after they edited the authorize URL to name another tenant.
	// Accounts are keyed on the home tenant, so Lookout refuses it.
	ErrGuestAccount = errors.New("guest (B2B) ID tokens can't sign in to Lookout")
)

// New returns the IdentityProvider that cfg selects.
func New(cfg config.Config) (IdentityProvider, error) {
	switch cfg.Azure {
	case config.AzureFake:
		return NewFake(cfg)
	case config.AzureReal:
		return NewEntra(cfg), nil
	default:
		return nil, fmt.Errorf("unknown %s mode %q: set it to %q or %q", config.EnvAzure, cfg.Azure, config.AzureReal, config.AzureFake)
	}
}
