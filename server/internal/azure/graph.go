package azure

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// Credentials are an Entra connection: the client ID and client secret of a
// single-tenant app registration in the Entra tenant.
type Credentials struct {
	TenantID     uuid.UUID
	ClientID     uuid.UUID
	ClientSecret logging.Secret
	// Fallback finds the client secret it had before its last self-rotation,
	// for token requests that Entra refuses ClientSecret for. Nil, as for
	// credentials that are still to be saved or switched to, means those just
	// fail.
	Fallback *Fallback
}

// cacheKey identifies, in the clients' caches, what's cached for c and scope,
// by a hash, so the caches hold no client secret.
//
// A connection switched to a new client secret starts afresh. A token got with
// the previous one is cached under the current one that Entra refused, for the
// same identity, and only for FallbackTokenFor. Credentials without a fallback
// have a place of their own, so a token got by falling back is never taken for
// proof that a client secret about to be saved or switched to works.
func (c Credentials) cacheKey(scope string) [32]byte {
	key := c.TenantID.String() + "\x00" + c.ClientID.String() + "\x00" + c.ClientSecret.Reveal() + "\x00" + scope
	if c.Fallback != nil {
		key += "\x00fallback"
	}
	return sha256.Sum256([]byte(key))
}

// tokenRequest is a token request with c's identity.
func (c Credentials) tokenRequest() TokenRequest {
	return TokenRequest{TenantID: c.TenantID.String(), ClientID: c.ClientID.String(), Current: c.ClientSecret, Fallback: c.Fallback}
}

// Graph reaches Entra tenants through Microsoft Graph.
type Graph interface {
	// Tenant returns a client for one Entra tenant that authenticates with
	// the Entra connection c. It's cheap: nothing is fetched until a method
	// is called.
	Tenant(c Credentials) TenantGraph
}

// TenantGraph reads one Entra tenant's app registrations through its Entra
// connection. Every method fails with a *ConnectionError when the
// connection itself is the problem.
type TenantGraph interface {
	// CheckToken asks Entra for a new access token for Microsoft Graph,
	// within ctx, ignoring any cached one, which the new one replaces.
	// Getting one proves the
	// connection's credentials belong to an app registration in the tenant:
	// it never falls back to the previous client secret.
	CheckToken(ctx context.Context) error
	// Permissions reads the Microsoft Graph app roles granted to the
	// connection's service principal, and the write mode they give.
	Permissions(ctx context.Context) (Permissions, error)
	// ApplicationsDelta runs a delta query of app registrations from
	// deltaLink, following every page, and returns the changes and the
	// delta link to start from next time. With an empty deltaLink it
	// returns every app registration, complete. Applications changed since
	// deltaLink may carry only their changed properties: fetch them again
	// with Application. It fails with ErrDeltaExpired when Graph no longer
	// accepts deltaLink, and, on its first request from the start only, with
	// ErrDeltaUnsupported when the tenant has no delta queries, as an Azure AD
	// B2C tenant hasn't.
	ApplicationsDelta(ctx context.Context, deltaLink string) (Delta, error)
	// ProbeDelta sends the first request of a delta query of app
	// registrations from the start, the very request a sync's delta query
	// starts with, and reads no further page: Test the connection's check of whether a tenant with
	// list syncs has delta queries now. It returns nil if Graph answers it,
	// fails with ErrDeltaUnsupported if Graph refuses it as unsupported, as
	// ApplicationsDelta does, and otherwise with the error.
	ProbeDelta(ctx context.Context) error
	// Applications lists every app registration, complete, in pages of 999,
	// for a list sync of a tenant that has no delta queries. The pages aren't
	// a snapshot: one created or deleted while it reads may be in the list
	// or not.
	Applications(ctx context.Context) ([]Application, error)
	// Application reads one app registration, or fails with ErrNotFound.
	Application(ctx context.Context, objectID uuid.UUID) (Application, error)
	// ApplicationByAppID reads one app registration by its application
	// (client) ID, or fails with ErrNotFound.
	ApplicationByAppID(ctx context.Context, appID uuid.UUID) (Application, error)
	// Owners reads the object IDs of an app registration's Entra owners, or
	// fails with ErrNotFound.
	Owners(ctx context.Context, objectID uuid.UUID) ([]uuid.UUID, error)
	// AllOwners reads the Entra owners of every app registration, by object
	// ID, in a few paged requests. Delta queries don't report owner
	// changes, so full syncs, and a delta sync every 15 minutes, read them
	// this way.
	AllOwners(ctx context.Context) (map[uuid.UUID][]uuid.UUID, error)
	// PasswordLifetime reads the passwordLifetime restriction of the
	// tenant's default app management policy.
	PasswordLifetime(ctx context.Context) (PasswordLifetime, error)
	// HasServicePrincipal reports whether the tenant has a service
	// principal for the app registration with the application (client) ID
	// appID, such as the deployment's sign-in app registration. Entra
	// creates one when an admin approves the app for the tenant, or someone
	// consents to it for themselves. Reading it needs Application.Read.All;
	// without it, it fails with a *ConnectionError of
	// ProblemConsentMissing.
	HasServicePrincipal(ctx context.Context, appID uuid.UUID) (bool, error)
	// AddPassword creates a client secret on an app registration, named
	// displayName and expiring at end, and returns it with its value. The
	// value exists only in the result: hold it in memory, never store or
	// log it. It fails with ErrNotFound if the app registration is gone.
	// It's never retried after Graph may have acted, so it never creates
	// two. But a failure whose answer was lost, such as a server error or
	// timeout, may still have created one: the caller finds it again by its
	// display name and expiry.
	AddPassword(ctx context.Context, objectID uuid.UUID, displayName string, end time.Time) (NewClientSecret, error)
	// RemovePassword deletes a client secret from an app registration. An
	// app registration that's gone is fine; a key ID Graph doesn't know
	// fails, since just after AddPassword Graph may not have seen it yet.
	RemovePassword(ctx context.Context, objectID, keyID uuid.UUID) error
}

// NewClientSecret is a client secret AddPassword just created, with its
// value.
type NewClientSecret struct {
	ClientSecret
	Value logging.Secret
}

// Application is an app registration as Graph returns it.
type Application struct {
	ObjectID      uuid.UUID
	AppID         uuid.UUID
	DisplayName   string
	CreatedAt     *time.Time
	ClientSecrets []ClientSecret
	Certificates  []Certificate
}

// ClientSecret is a password credential. Graph never returns its value.
type ClientSecret struct {
	KeyID       uuid.UUID
	DisplayName *string
	Hint        *string
	Start       *time.Time
	End         *time.Time
}

// Certificate is a key credential.
type Certificate struct {
	KeyID       uuid.UUID
	DisplayName *string
	End         *time.Time
}

// Delta is the result of a delta query.
type Delta struct {
	// Changed are the app registrations added or changed, or, from the
	// start, every one.
	Changed []Application
	// Removed are the object IDs of app registrations deleted in Entra.
	Removed []uuid.UUID
	// DeltaLink is where the next delta query starts.
	DeltaLink string
}

// Errors.
var (
	// ErrNotFound means the app registration doesn't exist, or has been
	// deleted.
	ErrNotFound = errors.New("not found in Entra")
	// ErrDeltaExpired means Graph no longer accepts the delta link, so a
	// full sync is needed.
	ErrDeltaExpired = errors.New("the delta link has expired")
	// ErrDeltaUnsupported means Graph refused a delta query as unsupported
	// for the tenant (Request_UnsupportedQuery), as it does for an Azure AD
	// B2C tenant, so the tenant needs a list sync.
	ErrDeltaUnsupported = errors.New("the Entra tenant has no delta queries")
)

// WriteMode is what an Entra connection may change in its Entra tenant,
// detected from the permissions granted to it (ADR-0005).
type WriteMode string

// Write modes.
const (
	// WriteModeTenantWide is Application.ReadWrite.All: every app
	// registration.
	WriteModeTenantWide WriteMode = "tenant_wide"
	// WriteModeOwnedOnly is Application.Read.All plus
	// Application.ReadWrite.OwnedBy: only app registrations the connection
	// is an Entra owner of.
	WriteModeOwnedOnly WriteMode = "owned_only"
	// WriteModeReadOnly is Application.Read.All alone: Lookout can mirror
	// the tenant but never rotate.
	WriteModeReadOnly WriteMode = "read_only"
	// WriteModeInsufficient means Lookout can't read every app
	// registration, so it can't mirror the tenant.
	WriteModeInsufficient WriteMode = "insufficient"
)

// Microsoft Graph application permissions that decide the write mode.
const (
	PermissionApplicationReadAll          = "Application.Read.All"
	PermissionApplicationReadWriteAll     = "Application.ReadWrite.All"
	PermissionApplicationReadWriteOwnedBy = "Application.ReadWrite.OwnedBy"
)

// DetectWriteMode returns the write mode that the granted Microsoft Graph
// application permissions give.
func DetectWriteMode(granted []string) WriteMode {
	has := func(p string) bool { return slices.Contains(granted, p) }
	switch {
	case has(PermissionApplicationReadWriteAll):
		return WriteModeTenantWide
	case has(PermissionApplicationReadAll) && has(PermissionApplicationReadWriteOwnedBy):
		return WriteModeOwnedOnly
	case has(PermissionApplicationReadAll):
		return WriteModeReadOnly
	default:
		return WriteModeInsufficient
	}
}

// Permissions are what's granted to an Entra connection.
type Permissions struct {
	// ServicePrincipalID is the connection's service principal: how
	// Lookout appears among an app registration's Entra owners.
	ServicePrincipalID uuid.UUID
	// AppOwnerTenantID is the tenant that owns the connection's app
	// registration: its home tenant. For a single-tenant app registration
	// created in the Entra tenant, as Lookout needs, it's that tenant.
	AppOwnerTenantID uuid.UUID
	// Granted are the Microsoft Graph application permissions granted to
	// it, by name, sorted.
	Granted   []string
	WriteMode WriteMode
}

// PasswordLifetimeStatus says whether the tenant limits client secret
// lifetimes.
type PasswordLifetimeStatus string

// Password lifetime statuses.
const (
	PasswordLifetimeNotSet PasswordLifetimeStatus = "not_set"
	PasswordLifetimeSet    PasswordLifetimeStatus = "set"
	// PasswordLifetimeUnreadable means the connection may not read the app
	// management policy: it needs Policy.Read.All or
	// Policy.Read.ApplicationConfiguration for that.
	PasswordLifetimeUnreadable PasswordLifetimeStatus = "unreadable"
	// PasswordLifetimeUnsupported means Graph refused to read the app
	// management policy for another reason, such as a 400, as a tenant that
	// doesn't offer the policy, such as an Azure AD B2C tenant, may answer. No
	// permission would change it.
	PasswordLifetimeUnsupported PasswordLifetimeStatus = "unsupported"
)

// PasswordLifetime is the passwordLifetime restriction of a tenant's
// default app management policy.
type PasswordLifetime struct {
	Status PasswordLifetimeStatus
	// MaxLifetime is the ISO 8601 duration Entra returns, such as P90D,
	// when Status is set.
	MaxLifetime string
	// Days is MaxLifetime in whole days, rounded down.
	Days int
}

var isoDuration = regexp.MustCompile(`^P(?:(\d+)Y)?(?:(\d+)M)?(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+(?:\.\d+)?)S)?)?$`)

// DurationDays converts an ISO 8601 duration, such as P90D or P1Y, to
// whole days, rounded down. A year counts as 365 days and a month as 30.
func DurationDays(d string) (int, error) {
	m := isoDuration.FindStringSubmatch(d)
	if m == nil || d == "P" || d == "PT" {
		return 0, fmt.Errorf("%q isn't an ISO 8601 duration such as P90D", d)
	}
	n := func(i int) float64 {
		if m[i] == "" {
			return 0
		}
		f, _ := strconv.ParseFloat(m[i], 64)
		return f
	}
	days := n(1)*365 + n(2)*30 + n(3)*7 + n(4) + (n(5)*3600+n(6)*60+n(7))/86400
	return int(days), nil
}

// ConnectionProblem is why an Entra connection doesn't work.
type ConnectionProblem string

// Connection problems.
const (
	ProblemInvalidSecret ConnectionProblem = "invalid_secret"
	// ProblemSecretPropagating is Entra refusing, as invalid, a client secret
	// that a self-rotation switched to less than FallbackFor ago, which it may
	// not accept everywhere yet.
	ProblemSecretPropagating ConnectionProblem = "secret_propagating"
	ProblemSecretExpired     ConnectionProblem = "secret_expired"
	ProblemTenantNotFound    ConnectionProblem = "tenant_not_found"
	ProblemAppNotFound       ConnectionProblem = "app_not_found"
	ProblemConsentMissing    ConnectionProblem = "consent_missing"
	ProblemUnreachable       ConnectionProblem = "unreachable"
	ProblemFailed            ConnectionProblem = "failed"
	// ProblemClientSecretUnreadable is found by Lookout, not Entra: it
	// can't decrypt the connection's stored client secret, so it never
	// reached Entra.
	ProblemClientSecretUnreadable ConnectionProblem = "client_secret_unreadable"
)

// Advice says what to do about the problem.
func (p ConnectionProblem) Advice() string {
	switch p {
	case ProblemInvalidSecret:
		return "Entra rejected the client secret. Check that you copied the client secret's value, not its ID, and that it belongs to this client ID, then save it again. A new client secret can take a few minutes to be accepted everywhere: if you just created it, wait and try again."
	case ProblemSecretPropagating:
		return "Entra refused the client secret Lookout rotated to less than an hour ago. A new client secret can take a few minutes to be accepted everywhere; Lookout keeps trying, with the previous one as well. If this is still shown after an hour, test the connection."
	case ProblemSecretExpired:
		return "The client secret has expired. Create a new client secret on the connection's app registration and save it here."
	case ProblemTenantNotFound:
		return "Entra doesn't know this tenant ID. Check the tenant ID on the tenant's Overview page in the Entra admin center."
	case ProblemAppNotFound:
		return "Entra has no app registration with this client ID in this tenant. Check the client ID, and that the app registration lives in this Entra tenant."
	case ProblemConsentMissing:
		return "The connection signed in, but it hasn't been granted the Microsoft Graph permissions Lookout needs. Grant Application.ReadWrite.All (Tenant-wide), or Application.Read.All and Application.ReadWrite.OwnedBy (Owned-only), as application permissions with admin consent."
	case ProblemUnreachable:
		return "Lookout couldn't reach Entra or Microsoft Graph. Check the network path and DNS from Lookout to login.microsoftonline.com and graph.microsoft.com, then try again."
	case ProblemClientSecretUnreadable:
		return "Lookout can't decrypt the connection's stored client secret, so it can't reach the Entra tenant. Enter the connection's client secret again."
	default:
		return "Something unexpected went wrong talking to Entra. Try again; if it keeps failing, check Lookout's logs."
	}
}

// KeyVaultAdvice is Advice for a token for Key Vault, rather than Microsoft
// Graph, which has no permissions to grant: an app registration's access is a
// role on each vault. The connection may be a Key Vault connection, which
// reaches no Entra tenant.
func (p ConnectionProblem) KeyVaultAdvice() string {
	switch p {
	case ProblemConsentMissing:
		return "Entra won't give this app registration a token for Azure Key Vault in this Entra tenant. Check that the tenant ID is that of the Entra tenant the vaults are in, that Azure Key Vault's own enterprise application is enabled there, and that the app registration may use it."
	case ProblemUnreachable:
		return "Lookout couldn't reach Entra. Check the network path and DNS from Lookout to login.microsoftonline.com, then try again."
	case ProblemClientSecretUnreadable:
		return "Lookout can't decrypt the connection's stored client secret, so it can't get a token for Key Vault. Enter the connection's client secret again."
	}
	return p.Advice()
}

// teamAdvice is KeyVaultAdvice for Teams, about a connection that isn't their
// app registration's own Entra tenant's: only Organization admins are told of a
// Key Vault connection's self-rotation (ADR-0013).
func (p ConnectionProblem) teamAdvice() string {
	if p == ProblemSecretPropagating {
		return "Entra doesn't accept the connection's client secret everywhere yet, which can take a few minutes. Lookout keeps trying."
	}
	return p.KeyVaultAdvice()
}

// AddPasswordMayHaveActed reports whether an AddPassword failure leaves it
// unclear whether Graph created the client secret: a server error, a
// timeout or a lost answer, rather than a refusal or a token failure. The
// caller then looks for it by its display name and expiry.
func AddPasswordMayHaveActed(err error) bool {
	if errors.Is(err, ErrNotFound) {
		return false
	}
	var ge *GraphError
	if errors.As(err, &ge) {
		return ge.Status >= 500 || ge.Status == http.StatusRequestTimeout
	}
	var ce *ConnectionError
	if errors.As(err, &ce) {
		if ce.TokenRequest {
			return false
		}
		switch ce.Problem {
		case ProblemInvalidSecret, ProblemSecretPropagating, ProblemSecretExpired, ProblemTenantNotFound, ProblemAppNotFound, ProblemConsentMissing:
			return false
		}
	}
	return true
}

// Temporary reports whether err may pass on its own, rather than being a
// definite answer from Entra or Graph: a timeout, throttling (429), a
// server error (5xx), a network failure, a token request Entra asked to
// retry later (retryableTokenCodes), or any other failure Lookout
// can't tell is definite. A definite answer is ErrNotFound, a refusal such
// as 400, 401 or 403, or a token request Entra refused for a reason Lookout
// knows, such as an expired client secret, or with a 400 or 401 for one it
// doesn't, such as Conditional Access blocking the connection.
func Temporary(err error) bool {
	if errors.Is(err, ErrNotFound) {
		return false
	}
	var ce *ConnectionError
	if errors.As(err, &ce) {
		switch ce.Problem {
		case ProblemInvalidSecret, ProblemSecretExpired, ProblemTenantNotFound, ProblemAppNotFound, ProblemConsentMissing:
			return false
		}
		if ce.Retryable {
			return true
		}
		if ce.Status != 0 {
			return temporaryStatus(ce.Status)
		}
	}
	var ge *GraphError
	if errors.As(err, &ge) {
		return temporaryStatus(ge.Status)
	}
	return true
}

// throttledAdvice is what to do when Entra or Graph throttles Lookout, or
// asks it to try again later.
const throttledAdvice = "Entra or Microsoft Graph is throttling Lookout, or asked it to try again later. Lookout keeps trying by itself. " +
	"If it lasts, check Microsoft's service health for Entra, and whether other apps make many requests to Microsoft Graph in this tenant."

// Advice says what to do about err, a failure talking to Entra or Graph:
// throttling, or a token request Entra asked Lookout to retry later, gets
// advice of its own, and anything else its connection problem's.
func Advice(err error) string {
	var ce *ConnectionError
	if errors.As(err, &ce) && ce.Problem != ProblemSecretPropagating && (ce.Retryable || ce.Status == http.StatusTooManyRequests) {
		return throttledAdvice
	}
	var ge *GraphError
	if errors.As(err, &ge) && ge.Status == http.StatusTooManyRequests {
		return throttledAdvice
	}
	return ProblemOf(err).Advice()
}

// temporaryStatus reports whether an HTTP status may pass on its own:
// 408, 429 or a server error.
func temporaryStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500
}

// ConnectionError means the Entra connection doesn't work.
type ConnectionError struct {
	Problem ConnectionProblem
	Err     error
	// Status is the HTTP status Entra answered a token request it refused
	// with, or 0 if it didn't answer one.
	Status int
	// Retryable means Entra said to try the token request again later
	// (retryableTokenCodes), or it refused a client secret that it may not
	// accept everywhere yet (ProblemSecretPropagating), whatever Status says.
	Retryable bool
	// TokenRequest means a token request failed, so the call it was for
	// wasn't made. If it was made before, it was refused or throttled, and
	// this was for another try.
	TokenRequest bool
}

func (e *ConnectionError) Error() string {
	if e.Err == nil {
		return string(e.Problem) + ": " + e.Problem.Advice()
	}
	return fmt.Sprintf("%s: %s (%v)", e.Problem, e.Problem.Advice(), e.Err)
}

func (e *ConnectionError) Unwrap() error { return e.Err }

// ProblemOf returns the connection problem behind err, or ProblemFailed.
func ProblemOf(err error) ConnectionProblem {
	var ce *ConnectionError
	if errors.As(err, &ce) {
		return ce.Problem
	}
	return ProblemFailed
}
