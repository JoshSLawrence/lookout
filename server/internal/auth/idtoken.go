package auth

import (
	"context"
	"crypto/subtle"
	"fmt"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
)

// PersonalAccountTenantID is the tenant ID that every personal Microsoft
// account signs in with.
var PersonalAccountTenantID = uuid.MustParse("9188040d-6c67-4c5b-b112-36a304b66dad")

// IssuerForTenant is the only issuer Lookout accepts on an ID token whose
// tid claim is tenantID. The multi-tenant authority issues tokens for many
// tenants, so the issuer is checked per tenant rather than against one value.
func IssuerForTenant(tenantID string) string {
	return "https://login.microsoftonline.com/" + tenantID + "/v2.0"
}

// newVerifier returns a verifier that checks an ID token's signature against
// keys, that it's signed with RS256, that its audience is clientID and that
// it hasn't expired. validateIDToken checks the issuer itself, per tenant.
func newVerifier(keys oidc.KeySet, clientID string, cfg oidc.Config) *oidc.IDTokenVerifier {
	cfg.ClientID = clientID
	cfg.SupportedSigningAlgs = []string{oidc.RS256}
	cfg.SkipIssuerCheck = true
	return oidc.NewVerifier("", keys, &cfg)
}

type entraClaims struct {
	TenantID          string `json:"tid"`
	ObjectID          string `json:"oid"`
	Name              string `json:"name"`
	PreferredUsername string `json:"preferred_username"`
	Email             string `json:"email"`
}

// validateIDToken validates raw and returns the identity it describes. On
// top of the verifier's checks it requires a single audience, a nonce equal
// to nonce, an issuer matching the token's own tenant, a work or school
// account and an object ID.
func validateIDToken(ctx context.Context, v *oidc.IDTokenVerifier, raw, nonce string) (Identity, error) {
	tok, err := v.Verify(ctx, raw)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: %w", ErrInvalidIDToken, err)
	}
	if len(tok.Audience) != 1 {
		return Identity{}, fmt.Errorf("%w: want exactly one audience, got %d", ErrInvalidIDToken, len(tok.Audience))
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(tok.Nonce), []byte(nonce)) != 1 {
		return Identity{}, fmt.Errorf("%w: the nonce doesn't match the sign-in attempt", ErrInvalidIDToken)
	}

	var c entraClaims
	if err := tok.Claims(&c); err != nil {
		return Identity{}, fmt.Errorf("%w: %w", ErrInvalidIDToken, err)
	}
	tid, err := uuid.Parse(c.TenantID)
	if err != nil || tid.String() != c.TenantID {
		return Identity{}, fmt.Errorf("%w: tid %q isn't a GUID", ErrInvalidIDToken, c.TenantID)
	}
	if want := IssuerForTenant(c.TenantID); tok.Issuer != want {
		return Identity{}, fmt.Errorf("%w: issuer %q isn't %q", ErrInvalidIDToken, tok.Issuer, want)
	}
	if tid == PersonalAccountTenantID {
		return Identity{}, ErrPersonalAccount
	}
	oid, err := uuid.Parse(c.ObjectID)
	if err != nil || oid.String() != c.ObjectID {
		return Identity{}, fmt.Errorf("%w: oid %q isn't a GUID", ErrInvalidIDToken, c.ObjectID)
	}

	id := Identity{
		TenantID:    tid,
		ObjectID:    oid,
		DisplayName: strings.TrimSpace(c.Name),
		Email:       strings.TrimSpace(c.Email),
		Username:    strings.TrimSpace(c.PreferredUsername),
	}
	if id.DisplayName == "" {
		id.DisplayName = firstNonEmpty(id.Username, id.Email, oid.String())
	}
	return id, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
