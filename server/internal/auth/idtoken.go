package auth

import (
	"context"
	"crypto/subtle"
	"fmt"
	"regexp"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/tokenerr"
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
	// Idp is the identity provider that authenticated the person. Entra
	// sends it only when that isn't the issuing tenant: for guests.
	Idp string `json:"idp"`
}

// validateIDToken validates raw and returns the identity it describes. On
// top of the verifier's checks it requires a single audience, a nonce equal
// to nonce, an issuer matching the token's own tenant, a work or school
// account and an object ID.
func validateIDToken(ctx context.Context, v *oidc.IDTokenVerifier, raw, nonce string) (Identity, error) {
	tok, err := v.Verify(ctx, raw)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: %s", ErrInvalidIDToken, verifyText(err))
	}
	if len(tok.Audience) != 1 {
		return Identity{}, fmt.Errorf("%w: want exactly one audience, got %d", ErrInvalidIDToken, len(tok.Audience))
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(tok.Nonce), []byte(nonce)) != 1 {
		return Identity{}, fmt.Errorf("%w: the nonce doesn't match the sign-in attempt", ErrInvalidIDToken)
	}

	var c entraClaims
	if err := tok.Claims(&c); err != nil {
		return Identity{}, fmt.Errorf("%w: %s", ErrInvalidIDToken, verifyText(err))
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
	if !homeTenantToken(c.Idp, tok.Issuer, c.TenantID) {
		return Identity{}, fmt.Errorf("%w: tenant %s issued it, but %q authenticated the person", ErrGuestAccount, c.TenantID, c.Idp)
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
		UPN:         VerifiedUPN(c.PreferredUsername),
	}
	if id.DisplayName == "" {
		id.DisplayName = firstNonEmpty(id.Username, id.Email, oid.String())
	}
	return id, nil
}

// keysFailed finds what package oidc says when the signing keys can't be read: the
// status, and then the whole answer.
var keysFailed = regexp.MustCompile(`get keys failed: (\d{3})\b`)

// quotedText is text quoted with Go's %q.
var quotedText = regexp.MustCompile(`"(?:\\.|[^"\\])*"`)

// verifyText says why packages oidc and jose refused an ID token, or couldn't
// read what they needed to check one, without what they quote: what's in the
// token, which isn't known to be Entra's, or in an answer.
func verifyText(err error) string {
	text := err.Error()
	if m := keysFailed.FindStringSubmatch(text); m != nil {
		return "the signing keys couldn't be read: HTTP " + m[1]
	}
	if strings.Contains(text, "failed to decode keys") {
		return "the signing keys couldn't be decoded"
	}
	return tokenerr.Bound(quotedText.ReplaceAllString(text, "…"))
}

// homeTenantToken reports whether the token was issued by the tenant that
// authenticated the person, its home tenant: Entra leaves the idp claim out,
// or sets it to the issuer, unless the person is a guest. Some tokens give
// the issuing tenant in its v1 form, https://sts.windows.net/<tid>/.
func homeTenantToken(idp, issuer, tenantID string) bool {
	return idp == "" || idp == issuer || idp == "https://sts.windows.net/"+tenantID+"/"
}

var upnDomain = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

// VerifiedUPN returns preferredUsername, trimmed, if it's a user principal
// name whose domain the token's issuing tenant has verified, or "" if it
// isn't one.
//
// validateIDToken accepts only a token that Entra signed and issued for the
// tenant in its tid claim. In that tenant, Entra lets a member user's UPN
// suffix be only one of the tenant's verified domains or its own
// <name>.onmicrosoft.com domain, and a domain can be verified in only one
// tenant. So a member's UPN can't claim a domain that another tenant owns,
// unlike the email claim, which a tenant admin can set to anything. What's
// left to check is that the claim has a UPN's shape, and isn't a guest's
// UPN (local#EXT#@host.onmicrosoft.com), which names someone else's address
// in the host tenant's domain.
func VerifiedUPN(preferredUsername string) string {
	upn := strings.TrimSpace(preferredUsername)
	local, domain, ok := strings.Cut(upn, "@")
	switch {
	case !ok, local == "", len(upn) > 254,
		strings.ContainsAny(upn, " \t\r\n\"<>,;"),
		strings.Contains(strings.ToUpper(upn), "#EXT#"),
		!upnDomain.MatchString(strings.ToLower(domain)):
		return ""
	}
	return upn
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
