package azure

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tokenerr"
)

// RequestTimeout bounds the calls to Azure that one API request makes while
// someone waits on it: a check of a vault, a test of a connection, or a
// refresh of an app registration. The
// api's write timeout must be longer, or the answer that says the call
// timed out is never sent; a test in cmd/lookout checks it is.
const RequestTimeout = 20 * time.Second

// KeyVault writes Key Vault secrets, with a connection's credentials. That
// connection's service principal is what an Azure admin
// grants Key Vault Secrets Officer on each vault.
type KeyVault interface {
	// Tenant returns a client that authenticates with the connection
	// c. Nothing is fetched until a method is called.
	Tenant(c Credentials) TenantKeyVault
}

// TenantKeyVault reaches Key Vaults through one connection. Check and
// SetSecret fail with a *KeyVaultError saying what's wrong, and CheckToken
// with a *ConnectionError. vault is a vault URI that ParseVaultURI accepted.
type TenantKeyVault interface {
	// CheckToken gets a new token for Key Vault, never a cached one, which the
	// new one replaces, so it proves the connection's credentials work now. It
	// calls no vault: which vaults the connection may reach only a call to
	// each shows.
	CheckToken(ctx context.Context) error
	// Check makes a real data-plane call for the Key Vault secret name,
	// listing its versions without reading any value: it proves Lookout
	// reaches the vault, gets past its firewall and may read it. It doesn't
	// prove Lookout may write; only a write does. The secret not existing
	// yet is fine. It returns whether the secret exists, and the tags of
	// its latest version, disabled or not.
	Check(ctx context.Context, vault VaultURI, name string) (SecretState, error)
	// SetSecret writes value as a new version of the Key Vault secret
	// name, as text/plain, expiring at expires, with tags. The value is
	// never logged, kept or returned.
	SetSecret(ctx context.Context, vault VaultURI, name string, value logging.Secret, expires time.Time, tags map[string]string) error
}

// SecretState is what Check found of a Key Vault secret.
type SecretState struct {
	// Exists is whether the secret has any version.
	Exists bool
	// Tags are the tags of its latest version.
	Tags map[string]string
	// Disabled is whether its latest version is, so nothing can read it.
	Disabled bool
}

// KeyID is the key ID that the latest version's lookout-key-id tag names. It
// reports false if it has no such tag, or one that isn't a key ID.
func (s SecretState) KeyID() (uuid.UUID, bool) {
	id, err := uuid.Parse(strings.TrimSpace(s.Tags[TagKeyID]))
	return id, err == nil && id != uuid.Nil
}

// The tags Lookout writes on each version of a Key Vault secret.
const (
	TagAppID    = "lookout-app-id"
	TagTenantID = "lookout-tenant-id"
	TagKeyID    = "lookout-key-id"
)

// KeyVaultSuffix is the DNS suffix of the global Azure cloud's Key Vaults.
const KeyVaultSuffix = "vault.azure.net"

// VaultURI is a Key Vault's URI as Lookout accepts it: https, a vault name
// under an allowed DNS suffix, and nothing else. ParseVaultURI makes one.
type VaultURI struct {
	// Name is the vault's name, lowercase.
	Name string
	// Suffix is its DNS suffix, such as vault.azure.net.
	Suffix string
}

// String is the normalized URI: https://<name>.<suffix>/.
func (v VaultURI) String() string { return "https://" + v.Host() + "/" }

// Host is the vault's host name.
func (v VaultURI) Host() string { return v.Name + "." + v.Suffix }

// scope is the OAuth scope of the vault's cloud: https://vault.azure.net/.default
// for the global cloud.
func (v VaultURI) scope() string { return "https://" + v.Suffix + "/.default" }

// ErrInvalidVaultURI means a vault URI isn't one Lookout will call.
var ErrInvalidVaultURI = errors.New("invalid Key Vault URI")

// vaultName is a Key Vault name: 3 to 24 letters, digits and hyphens,
// starting with a letter, ending with a letter or digit, and with no two
// hyphens together.
var vaultName = regexp.MustCompile(`^[a-z][a-z0-9-]{1,22}[a-z0-9]$`)

// ParseVaultURI checks that raw is a Key Vault URI Lookout may call, so a
// Rotation binding can never point Lookout at anything else (SSRF): exactly
// https://<vault name>.<suffix>, optionally with a trailing slash, where
// the suffix is vault.azure.net or one of extraSuffixes. No port, user,
// path, query or fragment.
func ParseVaultURI(raw string, extraSuffixes []string) (VaultURI, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	switch {
	case err != nil:
		return VaultURI{}, fmt.Errorf("%w: it isn't a URL", ErrInvalidVaultURI)
	case u.Scheme != "https":
		return VaultURI{}, fmt.Errorf("%w: it must start with https://", ErrInvalidVaultURI)
	case u.User != nil || u.Port() != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || (u.Path != "" && u.Path != "/"):
		return VaultURI{}, fmt.Errorf("%w: give only the vault's address, such as https://contoso-prod.%s/, with no port, path or query", ErrInvalidVaultURI, KeyVaultSuffix)
	}
	host := strings.ToLower(u.Hostname())
	name, suffix, ok := strings.Cut(host, ".")
	allowed := append([]string{KeyVaultSuffix}, extraSuffixes...)
	if !ok || !slices.Contains(allowed, suffix) {
		return VaultURI{}, fmt.Errorf("%w: Lookout only calls Key Vaults under %s", ErrInvalidVaultURI, strings.Join(allowed, " or "))
	}
	if !vaultName.MatchString(name) || strings.Contains(name, "--") {
		return VaultURI{}, fmt.Errorf("%w: %q isn't a Key Vault name, which is 3 to 24 letters, digits and hyphens, starting with a letter", ErrInvalidVaultURI, name)
	}
	return VaultURI{Name: name, Suffix: suffix}, nil
}

// keyVaultSecretName is a Key Vault secret name.
var keyVaultSecretName = regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`)

// ValidKeyVaultSecretName reports whether name is a Key Vault secret name:
// 1 to 127 letters, digits and hyphens.
func ValidKeyVaultSecretName(name string) bool { return keyVaultSecretName.MatchString(name) }

// KeyVaultProblem is why Lookout couldn't use a Key Vault.
type KeyVaultProblem string

// Key Vault problems.
const (
	// KeyVaultUnreachable is a DNS, TCP or TLS failure, or a vault that was
	// deleted.
	KeyVaultUnreachable KeyVaultProblem = "unreachable"
	// KeyVaultFirewall is the vault's firewall or public network access
	// setting refusing Lookout.
	KeyVaultFirewall KeyVaultProblem = "firewall"
	// KeyVaultForbidden is the connection lacking the permissions Lookout
	// needs on the vault: it has no role or access policy there, or one that
	// doesn't allow the call, such as a read-only role.
	KeyVaultForbidden KeyVaultProblem = "forbidden"
	// KeyVaultConnection is the connection itself failing: no token, or a
	// token Key Vault rejects.
	KeyVaultConnection KeyVaultProblem = "connection"
	// KeyVaultWrongTenant is a vault in another Entra tenant than the
	// connection's, whose tokens it doesn't accept.
	KeyVaultWrongTenant KeyVaultProblem = "wrong_tenant"
	// KeyVaultDeletedSecret is a deleted Key Vault secret of the same name
	// waiting to be recovered or purged.
	KeyVaultDeletedSecret KeyVaultProblem = "deleted_secret"
	// KeyVaultTooManyVersions is a Key Vault secret with more versions than
	// Check reads, so Lookout can't tell which is the latest, or who wrote
	// it.
	KeyVaultTooManyVersions KeyVaultProblem = "too_many_versions"
	// KeyVaultFailed is anything else.
	KeyVaultFailed KeyVaultProblem = "failed"
)

// KeyVaultError is a failed call to a Key Vault.
type KeyVaultError struct {
	Problem KeyVaultProblem
	// Connection is the connection's problem, for KeyVaultConnection.
	Connection ConnectionProblem
	// Status is the vault's HTTP status, or 0 if it gave none.
	Status int
	// Unsent means the request surely never reached the vault: Lookout got
	// no token for it, or couldn't resolve, connect to or handshake with it.
	Unsent bool
	// Err is what failed, for the log. It never holds a value.
	Err error
}

// Error leaves out the advice, which depends on the vault (AdviceFor).
func (e *KeyVaultError) Error() string {
	return fmt.Sprintf("Key Vault %s: %v", e.Problem, e.Err)
}

func (e *KeyVaultError) Unwrap() error { return e.Err }

// Advice says what's wrong and what to do about it, for people choosing an
// unregistered vault reached with the Entra connection of the app
// registration's own Entra tenant.
func (e *KeyVaultError) Advice() string { return e.AdviceFor("") }

// AdviceForBound is Advice for a Rotation binding that's already on that
// vault. Its Team may not be able to move it to another unregistered vault.
func (e *KeyVaultError) AdviceForBound() string {
	if e.Problem == KeyVaultWrongTenant {
		return ownTenantRefused + "Move this Rotation binding to a Registered vault. Ask an Organization admin to register this one with a connection from the vault's own Entra tenant."
	}
	return e.Advice()
}

// ownTenantRefused says why an unregistered vault refuses the Entra
// connection of the app registration's own Entra tenant.
const ownTenantRefused = "This vault is not in the app registration's Entra tenant, so it doesn't accept the Entra connection's token. " +
	"Lookout reaches this unregistered vault through the Entra connection of the app registration's own Entra tenant. "

// The connection that an Organization admin chose for unregistered vaults,
// as Teams are told of it: for a vault being chosen, the one chosen now, and
// for a Rotation binding that's on one, the one chosen when it recorded it,
// which may be another.
const (
	ChosenNow  = "connection an Organization admin chose for unregistered vaults"
	ChosenThen = "connection an Organization admin had chosen for unregistered vaults when this Rotation binding was created or last moved"
)

// AdviceForChosen is Advice for an unregistered vault reached with the
// connection that an Organization admin chose for those, or, if bound, for a
// Rotation binding that's already on it, and keeps the one chosen then. Teams
// see it, so it never names the connection.
func (e *KeyVaultError) AdviceForChosen(bound bool) string {
	connection := ChosenNow
	if bound {
		connection = ChosenThen
	}
	switch e.Problem {
	case KeyVaultForbidden:
		return "Lookout reaches this unregistered vault with the " + connection + ". It lacks the permissions Lookout needs on the vault. Ask an Organization admin to have it granted Key Vault Secrets Officer on this vault (scoped to the vault only), or, if the vault uses access policies, an access policy that grants it Get, List and Set secret permissions, then try again."
	case KeyVaultWrongTenant:
		return "Lookout reaches this unregistered vault with the " + connection + ". The vault is not in that connection's Entra tenant, so it doesn't accept its token. Use a Registered vault: ask an Organization admin to register this one with a connection from the vault's own Entra tenant."
	case KeyVaultConnection:
		advice := "Key Vault rejected the token of the " + connection + "."
		if e.Connection != "" && e.Connection != ProblemFailed {
			advice = "Lookout reaches this unregistered vault with the " + connection + ". It couldn't get a token for Key Vault. " + e.Connection.teamAdvice()
		}
		return advice + " Ask an Organization admin to test that connection."
	}
	// The rest is about the vault, whichever connection reaches it.
	return e.AdviceFor("")
}

// AdviceFor is Advice for the Registered vault with this name, or, if it's
// "", for an unregistered vault reached as Advice says. Teams see it, so it
// never names a Registered vault's connection: only Organization admins may
// see that, and only they can change it.
func (e *KeyVaultError) AdviceFor(registeredVault string) string {
	if registeredVault != "" {
		switch e.Problem {
		case KeyVaultForbidden:
			return fmt.Sprintf("The connection Lookout reaches the Registered vault %q with lacks the permissions Lookout needs on it. Ask an Organization admin to have it granted Key Vault Secrets Officer on this vault (scoped to the vault only), or, if the vault uses access policies, an access policy that grants it Get, List and Set secret permissions, then try again.", registeredVault)
		case KeyVaultWrongTenant:
			return fmt.Sprintf("The Registered vault %q is not in the Entra tenant of the connection Lookout reaches it with, so it doesn't accept that connection's token. Ask an Organization admin to give it a connection from the vault's own Entra tenant.", registeredVault)
		case KeyVaultConnection:
			advice := fmt.Sprintf("Key Vault rejected the token of the connection Lookout reaches the Registered vault %q with.", registeredVault)
			if e.Connection != "" && e.Connection != ProblemFailed {
				advice = fmt.Sprintf("The connection Lookout reaches the Registered vault %q with couldn't get a token for Key Vault. ", registeredVault) + e.Connection.teamAdvice()
			}
			return advice + " Ask an Organization admin to test that connection."
		}
	}
	switch e.Problem {
	case KeyVaultUnreachable:
		return "Lookout can't reach this vault. Check DNS and private endpoint line-of-sight from Lookout to the vault, or whether the vault still exists: a deleted vault's name no longer resolves. Then try again."
	case KeyVaultFirewall:
		return "The vault firewall/public access blocks Lookout: allow Lookout's network in the vault's networking settings, or reach the vault through a private endpoint, then try again."
	case KeyVaultForbidden:
		return "Grant Lookout's Entra connection Key Vault Secrets Officer on this vault (scoped to the vault only), or, if the vault uses access policies, an access policy that grants it Get, List and Set secret permissions, then try again."
	case KeyVaultWrongTenant:
		return ownTenantRefused + "Use a vault in that tenant, if the Organization allows unregistered vaults, or a Registered vault. Ask an Organization admin to register it with a connection from the vault's own Entra tenant."
	case KeyVaultConnection:
		advice := "Key Vault rejected the Entra connection's token."
		if e.Connection != "" && e.Connection != ProblemFailed {
			advice = "The Entra connection couldn't get a token for Key Vault. " + e.Connection.KeyVaultAdvice()
		}
		return advice + " Ask an Organization admin to test the Entra connection."
	case KeyVaultDeletedSecret:
		return "A deleted Key Vault secret with this name is waiting in the vault's soft-delete: recover it or purge it in the vault, or choose another Key Vault secret name."
	case KeyVaultTooManyVersions:
		return fmt.Sprintf("This Key Vault secret has more than %d versions, too many for Lookout to find the latest one and check who wrote it, so Lookout won't write to it. Key Vault can't delete single versions: delete and purge the Key Vault secret, or choose another Key Vault secret name.", maxVersions)
	default:
		return "Key Vault answered with an unexpected error. Try again; if it keeps failing, check Lookout's logs."
	}
}

// AdviceForAdmin is AdviceFor for Organization admins, who may see a
// Registered vault's connection: the Entra connection, with clientID, of
// the Entra tenant with this display name. Never show it to anyone else.
func (e *KeyVaultError) AdviceForAdmin(entraTenant, clientID string) string {
	return e.adviceNaming(EntraConnectionName(entraTenant, clientID), "the Entra tenant "+entraTenant, "Test the connection on the Entra tenants page.")
}

// AdviceForAdminOfKeyVaultConnection is AdviceForAdmin for a vault reached
// with the Key Vault connection with this display name, tenant ID and client
// ID.
func (e *KeyVaultError) AdviceForAdminOfKeyVaultConnection(name, tenantID, clientID string) string {
	return e.adviceNaming(KeyVaultConnectionName(name, clientID), "the Entra tenant (tenant ID "+tenantID+") of the Key Vault connection "+name,
		"Test the connection on the Key Vaults page's Connections tab.")
}

// EntraConnectionName names, for Organization admins, the Entra connection of
// the Entra tenant with this display name.
func EntraConnectionName(entraTenant, clientID string) string {
	return fmt.Sprintf("%s's Entra connection (client ID %s)", entraTenant, clientID)
}

// KeyVaultConnectionName names, for Organization admins, the Key Vault
// connection with this display name.
func KeyVaultConnectionName(name, clientID string) string {
	return fmt.Sprintf("the Key Vault connection %s (client ID %s)", name, clientID)
}

// adviceNaming is AdviceFor for Organization admins, for a vault reached with
// connection, in tenant, which is tested as test says.
func (e *KeyVaultError) adviceNaming(connection, tenant, test string) string {
	switch e.Problem {
	case KeyVaultForbidden:
		return fmt.Sprintf("Grant %s Key Vault Secrets Officer on this vault (scoped to the vault only), or, if the vault uses access policies, an access policy that grants it Get, List and Set secret permissions, then try again.", connection)
	case KeyVaultWrongTenant:
		return fmt.Sprintf("This vault is not in %s, so it doesn't accept the token of %s. Choose a connection of the vault's own Entra tenant.", tenant, connection)
	case KeyVaultConnection:
		advice := fmt.Sprintf("Key Vault rejected the token of %s.", connection)
		if e.Connection != "" && e.Connection != ProblemFailed {
			advice = fmt.Sprintf("%s couldn't get a token for Key Vault. ", sentence(connection)) + e.Connection.KeyVaultAdvice()
		}
		return advice + " " + test
	}
	// The rest is about the vault, whichever connection reaches it.
	return e.AdviceFor("")
}

// sentence is s, starting a sentence if it starts with "the".
func sentence(s string) string {
	if rest, ok := strings.CutPrefix(s, "the "); ok {
		return "The " + rest
	}
	return s
}

// CheckWithin is kv's Check, for at most timeout. A vault that hasn't
// answered by then is unreachable.
func CheckWithin(ctx context.Context, kv TenantKeyVault, timeout time.Duration, vault VaultURI, name string) (SecretState, error) {
	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	state, err := kv.Check(checkCtx, vault, name)
	var kvErr *KeyVaultError
	if err != nil && !errors.As(err, &kvErr) && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return SecretState{}, &KeyVaultError{Problem: KeyVaultUnreachable, Err: fmt.Errorf("no answer within %s: %w", timeout, err)}
	}
	return state, err
}

// KeyVaultOptions configure a KeyVaultClient. The zero value talks to the
// global Microsoft cloud's Entra.
type KeyVaultOptions struct {
	// AuthorityURL is the Entra authority. Default
	// https://login.microsoftonline.com.
	AuthorityURL string
	// HTTPClient makes every request to a vault. It must not follow
	// redirects. Default: one with a 30-second timeout that never follows
	// them.
	HTTPClient *http.Client
	// TokenHTTPClient makes token requests. Default: HTTPClient.
	TokenHTTPClient *http.Client
	// Now is the clock that tells how old a token is. Default time.Now;
	// tests replace it.
	Now func() time.Time
	// Metrics, if set, counts tokens got with a connection's previous client
	// secret, which Log, if set, records too.
	Metrics *Metrics
	Log     *slog.Logger
	// APIVersion is the Key Vault data-plane API version. Default 7.5.
	APIVersion string
	// rewrite, if set, sends every vault request to this base URL instead,
	// with the vault's host kept in Host; tests use it.
	rewrite string
}

// KeyVaultClient is the real KeyVault: the Key Vault data-plane REST API,
// with an OAuth 2.0 client credentials token from the Entra connection.
type KeyVaultClient struct {
	opts KeyVaultOptions

	mu     sync.Mutex
	tokens map[[32]byte]*tokenCache
}

var _ KeyVault = (*KeyVaultClient)(nil)

// errNoRedirects stops the client following a redirect: a vault never
// sends one, and following one could send the token elsewhere.
var errNoRedirects = errors.New("the vault answered with a redirect, which Lookout never follows")

// NewKeyVaultClient returns a KeyVaultClient.
func NewKeyVaultClient(opts KeyVaultOptions) *KeyVaultClient {
	if opts.AuthorityURL == "" {
		opts.AuthorityURL = "https://login.microsoftonline.com"
	}
	opts.AuthorityURL = strings.TrimSuffix(opts.AuthorityURL, "/")
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	// Never follow redirects, whatever client the caller gave.
	c := *opts.HTTPClient
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return errNoRedirects }
	opts.HTTPClient = &c
	if opts.TokenHTTPClient == nil {
		opts.TokenHTTPClient = opts.HTTPClient
	}
	if opts.APIVersion == "" {
		opts.APIVersion = "7.5"
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &KeyVaultClient{opts: opts, tokens: map[[32]byte]*tokenCache{}}
}

// Tenant implements KeyVault.
func (k *KeyVaultClient) Tenant(c Credentials) TenantKeyVault {
	return &keyVaultTenant{k: k, creds: c}
}

type keyVaultTenant struct {
	k     *KeyVaultClient
	creds Credentials
}

// keyVaultTokenMargin is how long before it expires a vault's token is
// renewed.
const keyVaultTokenMargin = time.Minute

// tokens returns the connection's token cache for scope, the Key Vaults of a
// cloud. The cache's keys are hashes, so it holds no client secret.
func (t *keyVaultTenant) tokens(scope string) *tokenCache {
	key := t.creds.cacheKey(scope)
	t.k.mu.Lock()
	defer t.k.mu.Unlock()
	if c, ok := t.k.tokens[key]; ok {
		return c
	}
	if len(t.k.tokens) >= maxCachedConnections {
		clear(t.k.tokens)
	}
	c := &tokenCache{now: t.k.opts.Now, margin: keyVaultTokenMargin}
	t.k.tokens[key] = c
	return c
}

// token returns the token for scope that tokens holds, or a new one, waiting
// for it within ctx.
func (t *keyVaultTenant) token(ctx context.Context, tokens *tokenCache, scope string) (*cachedToken, error) {
	tok, err := tokens.get(ctx, t.request(scope).Token)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &KeyVaultError{Problem: KeyVaultConnection, Connection: ProblemOf(err), Unsent: true, Err: err}
	}
	return tok, nil
}

// request is the connection's token request for scope.
func (t *keyVaultTenant) request(scope string) TokenRequest {
	r := t.creds.tokenRequest()
	r.Authority, r.Scope = t.k.opts.AuthorityURL, scope
	r.Client, r.Now, r.Metrics, r.Log = t.k.opts.TokenHTTPClient, t.k.opts.Now, t.k.opts.Metrics, t.k.opts.Log
	return r
}

// keyVaultScope is the OAuth scope of the global Azure cloud's Key Vaults.
const keyVaultScope = "https://" + KeyVaultSuffix + "/.default"

// CheckToken implements TenantKeyVault. Its scope is the global Azure cloud's,
// as is AuthorityURL's default: without a vault there's no other to derive one
// from. It always asks Entra, with the connection's current client secret. The
// token replaces the cached one, as the Graph client's CheckToken does.
func (t *keyVaultTenant) CheckToken(ctx context.Context) error {
	_, err := t.tokens(keyVaultScope).request(ctx, t.request(keyVaultScope).Check)
	return err
}

// Check implements TenantKeyVault. It lists the secret's versions, which
// carry no values: a 404, or none, means the secret doesn't exist yet, which
// is fine, unless it says that the vault doesn't (vaultNotFound). A vault also lists none for a secret that was deleted and not
// purged, so only SetSecret finds that out.
func (t *keyVaultTenant) Check(ctx context.Context, v VaultURI, name string) (SecretState, error) {
	if !ValidKeyVaultSecretName(name) {
		return SecretState{}, fmt.Errorf("%q isn't a Key Vault secret name", name)
	}
	path, query := "/secrets/"+name+"/versions", url.Values{"maxresults": {strconv.Itoa(versionPageSize)}}
	var state SecretState
	var latest int64
	for page := 0; ; page++ {
		res, err := t.do(ctx, v, http.MethodGet, path, query, nil, true)
		if err != nil {
			return SecretState{}, err
		}
		if res.status == http.StatusNotFound && !res.vaultNotFound() {
			return SecretState{}, nil
		}
		if res.status >= 300 {
			return SecretState{}, res.err(t.creds.TenantID.String())
		}
		// A version listing carries tags and dates, never values.
		var list struct {
			Value []struct {
				Attributes struct {
					Created int64 `json:"created"`
					Enabled *bool `json:"enabled"`
				} `json:"attributes"`
				Tags map[string]string `json:"tags"`
			} `json:"value"`
			NextLink *string `json:"nextLink"`
		}
		if err := json.Unmarshal(res.body, &list); err != nil {
			return SecretState{}, &KeyVaultError{Problem: KeyVaultFailed, Err: fmt.Errorf("decode the version listing: %w", err)}
		}
		for _, item := range list.Value {
			if !state.Exists || item.Attributes.Created >= latest {
				state.Exists, latest, state.Tags = true, item.Attributes.Created, item.Tags
				state.Disabled = item.Attributes.Enabled != nil && !*item.Attributes.Enabled
			}
		}
		if list.NextLink == nil || *list.NextLink == "" {
			return state, nil
		}
		if page+1 >= maxVersionPages {
			// The listing has no order Key Vault promises, so the latest
			// version may be on a page Lookout hasn't read: fail closed,
			// rather than check the tags of one that isn't.
			return SecretState{}, &KeyVaultError{Problem: KeyVaultTooManyVersions,
				Err: fmt.Errorf("the version listing goes on past %d pages", maxVersionPages)}
		}
		// Follow the next page only on the same vault and secret.
		next, err := url.Parse(*list.NextLink)
		if err != nil || next.Scheme != "https" || !strings.EqualFold(next.Host, v.Host()) || next.Path != path {
			return SecretState{}, &KeyVaultError{Problem: KeyVaultFailed, Err: errors.New("the vault's version listing linked elsewhere, which Lookout never follows")}
		}
		query = next.Query()
		query.Del("api-version")
	}
}

// maxVersionPages bounds how many pages of a secret's versions Check reads,
// versionPageSize each: maxVersions in all. A secret with more fails
// Check with KeyVaultTooManyVersions.
const (
	maxVersionPages = 20
	versionPageSize = 25
	maxVersions     = maxVersionPages * versionPageSize
)

// SetSecret implements TenantKeyVault.
func (t *keyVaultTenant) SetSecret(ctx context.Context, v VaultURI, name string, value logging.Secret, expires time.Time, tags map[string]string) error {
	if !ValidKeyVaultSecretName(name) {
		return fmt.Errorf("%q isn't a Key Vault secret name", name)
	}
	body, err := json.Marshal(struct {
		Value       string `json:"value"`
		ContentType string `json:"contentType"`
		Attributes  struct {
			Enabled bool  `json:"enabled"`
			Exp     int64 `json:"exp"`
		} `json:"attributes"`
		Tags map[string]string `json:"tags"`
	}{
		Value: value.Reveal(), ContentType: "text/plain",
		Attributes: struct {
			Enabled bool  `json:"enabled"`
			Exp     int64 `json:"exp"`
		}{Enabled: true, Exp: expires.Unix()},
		Tags: tags,
	})
	if err != nil {
		return fmt.Errorf("encode the Key Vault secret: %w", err)
	}
	res, err := t.do(ctx, v, http.MethodPut, "/secrets/"+name, nil, body, false)
	// The request read body through a reader over it, not a copy, so this
	// zeroes the only copy Lookout made of the value.
	clear(body)
	if err != nil {
		return err
	}
	if res.status < 300 {
		return nil
	}
	return res.err(t.creds.TenantID.String(), value.Reveal())
}

// kvResponse is a vault's answer. A successful body is kept only when asked
// for: a set echoes the value back.
type kvResponse struct {
	status int
	code   string
	inner  string
	msg    string
	// authority is the Entra authority a 401's WWW-Authenticate challenge
	// names: the vault's own tenant.
	authority string
	body      []byte
	// sent is whether the request carried a secret.
	sent bool
	// bearer is the token the request carried, which the answer may echo. It's
	// never kept or printed: err keeps nothing of the answer that may hold it.
	bearer string
}

// maxVaultMessage bounds the message kept of a vault's error answer, in bytes,
// as a failed Entra sync's error is bounded. A 403 for a missing role says which
// in its Action, Resource and DecisionReason lines, after 300 bytes or more of
// what it always says.
const maxVaultMessage = 1000

// challengeAuthority finds the authority in a WWW-Authenticate challenge,
// such as Bearer authorization="https://login.microsoftonline.com/<tenant>".
var challengeAuthority = regexp.MustCompile(`authorization(?:_uri)?="([^"]+)"`)

// err classifies a failed answer. tenantID is the connection's Entra
// tenant, which a 401 from a vault in another tenant names differently. secrets
// are what the request carried besides its token, if it carried any: no code
// that may echo one, or the token, is kept. Of a request that carried none, the
// message is kept too, unless it may echo the token (tokenerr.SafeMessage). The
// problem is read from the answer as it came.
func (r kvResponse) err(tenantID string, secrets ...string) error {
	code, inner := tokenerr.SafeCodeFrom(r.code, r.bearer, secrets...), tokenerr.SafeCodeFrom(r.inner, r.bearer, secrets...)
	detail := fmt.Errorf("the vault answered %d %s/%s", r.status, code, inner)
	// A message may hold what was sent, which, unlike a code, isn't looked for
	// in it.
	if !r.sent {
		if msg := tokenerr.SafeMessage(r.msg, maxVaultMessage, r.bearer); msg != "" {
			detail = fmt.Errorf("the vault answered %d %s/%s: %s", r.status, code, inner, msg)
		}
	}
	switch {
	case r.status == http.StatusUnauthorized && (strings.Contains(r.msg, "AKV10032") ||
		(r.authority != "" && !strings.Contains(strings.ToLower(r.authority), strings.ToLower(tenantID)))):
		return &KeyVaultError{Problem: KeyVaultWrongTenant, Status: r.status, Err: detail}
	case r.status == http.StatusUnauthorized:
		return &KeyVaultError{Problem: KeyVaultConnection, Status: r.status, Err: detail}
	case r.status == http.StatusForbidden && isFirewallCode(r.inner):
		return &KeyVaultError{Problem: KeyVaultFirewall, Status: r.status, Err: detail}
	case r.status == http.StatusForbidden:
		return &KeyVaultError{Problem: KeyVaultForbidden, Status: r.status, Err: detail}
	case r.status == http.StatusConflict && (isDeletedCode(r.inner) || isDeletedCode(r.code)):
		return &KeyVaultError{Problem: KeyVaultDeletedSecret, Status: r.status, Err: detail}
	case r.vaultNotFound():
		return &KeyVaultError{Problem: KeyVaultUnreachable, Status: r.status, Err: detail}
	}
	return &KeyVaultError{Problem: KeyVaultFailed, Status: r.status, Err: detail}
}

// vaultNotFound reports whether the vault itself was deleted. Azure answers for
// it until its name no longer resolves, a few minutes later (seen on a real
// vault, 2026-11-25), and it's unreachable from then on.
func (r kvResponse) vaultNotFound() bool {
	return r.status == http.StatusNotFound && strings.EqualFold(r.code, "VaultNotFound")
}

// isDeletedCode reports whether a 409's error code means a secret of that
// name was deleted and not purged. Key Vault gives it as the inner code, with
// Conflict as the outer one.
func isDeletedCode(code string) bool {
	return strings.EqualFold(code, "ObjectIsDeletedButRecoverable")
}

// isFirewallCode reports whether a 403's inner error code means the
// vault's network rules refused the caller, rather than its authorization.
func isFirewallCode(code string) bool {
	switch strings.ToLower(code) {
	case "forbiddenbyfirewall", "forbiddenbyconnection", "forbiddenbynetworkacl", "forbiddenbyprivatelink":
		return true
	}
	return false
}

// renewable reports whether a new token may change the answer, to a
// connection in Entra tenant tenantID. A vault checks its roles and access
// policies on each request, but knows the Entra groups the connection is in
// from its token, so a 403 may be for want of a group it has since joined,
// and a 401 for a token the vault no longer accepts. The network rules and
// the vault's Entra tenant, which refuse any token, are as they were.
func (r kvResponse) renewable(tenantID string) bool {
	if !refused(r.status) {
		return false
	}
	// Only the problem is read. The error itself is made without the secrets
	// the request carried, so it may hold one: never keep or return it.
	p := KeyVaultProblemOf(r.err(tenantID))
	return p == KeyVaultForbidden || p == KeyVaultConnection
}

// do sends a request to the vault. If the vault refuses an old token, it
// sends it once more with a new one (tokenCache.refuse): a refused request
// did nothing, so a set still writes one version. keepBody keeps a successful
// answer's body, for answers that never hold values.
func (t *keyVaultTenant) do(ctx context.Context, v VaultURI, method, path string, query url.Values, body []byte, keepBody bool) (kvResponse, error) {
	tokens := t.tokens(v.scope())
	for renewed := false; ; renewed = true {
		tok, err := t.token(ctx, tokens, v.scope())
		if err != nil {
			return kvResponse{}, err
		}
		res, err := t.send(ctx, tok, v, method, path, query, body, keepBody)
		if err != nil || renewed || !res.renewable(t.creds.TenantID.String()) || !tokens.refuse(tok) {
			return res, err
		}
	}
}

// send sends one request to the vault, with tok, for do.
func (t *keyVaultTenant) send(ctx context.Context, tok *cachedToken, v VaultURI, method, path string, query url.Values, body []byte, keepBody bool) (kvResponse, error) {
	if query == nil {
		query = url.Values{}
	}
	query.Set("api-version", t.k.opts.APIVersion)
	target := "https://" + v.Host() + path + "?" + query.Encode()
	if t.k.opts.rewrite != "" {
		target = t.k.opts.rewrite + path + "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return kvResponse{}, err
	}
	req.Host = v.Host()
	req.Header.Set("Authorization", "Bearer "+tok.accessToken)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// What comes past the end of an answer, which may be what was sent, goes to
	// the standard logger if the connection is kept (SecretClient).
	req.Close = body != nil
	res, err := t.k.opts.HTTPClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return kvResponse{}, ctx.Err()
		}
		return kvResponse{}, transportError(method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	out := kvResponse{status: res.StatusCode, sent: body != nil, bearer: tok.accessToken, authority: firstMatch(challengeAuthority, res.Header.Get("WWW-Authenticate"))}
	if res.StatusCode < 300 {
		if keepBody {
			out.body, err = io.ReadAll(io.LimitReader(res.Body, 4<<20))
			if err != nil {
				return kvResponse{}, transportError(method, path, err)
			}
			return out, nil
		}
		// Otherwise never read it: a set echoes the value back.
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
		return out, nil
	}
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return out, &KeyVaultError{Problem: KeyVaultFailed, Status: res.StatusCode, Err: errNoRedirects}
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var e struct {
		Error struct {
			Code       string `json:"code"`
			Message    string `json:"message"`
			InnerError *struct {
				Code string `json:"code"`
			} `json:"innererror"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &e)
	out.code, out.msg = e.Error.Code, e.Error.Message
	if e.Error.InnerError != nil {
		out.inner = e.Error.InnerError.Code
	}
	return out, nil
}

func firstMatch(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

// transportError classifies a request that got no HTTP answer: DNS, TCP
// and TLS failures all mean Lookout can't reach the vault. It keeps only the
// cause: what came of an answer may be what was sent, or the token. Only a
// failure to resolve, connect to or handshake with the vault is surely before
// the request was sent (Unsent).
func transportError(method, path string, err error) error {
	kind := "network"
	unsent := false
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var unknownCA x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var recordErr tls.RecordHeaderError
	var opErr *net.OpError
	switch {
	case errors.Is(err, errNoRedirects):
		// Not err: it names where to.
		return &KeyVaultError{Problem: KeyVaultFailed, Err: errNoRedirects}
	case errors.As(err, &dnsErr):
		kind, unsent = "DNS", true
	case errors.As(err, &certErr), errors.As(err, &unknownCA), errors.As(err, &hostErr),
		errors.As(err, &recordErr) && recordErr.Conn != nil:
		// A bad record is surely before the request only as the vault's first
		// one, which alone sets Conn.
		kind, unsent = "TLS", true
	case strings.Contains(err.Error(), "tls:"):
		// A TLS alert, or a bad record, may come after the request was sent.
		kind = "TLS"
	case errors.As(err, &opErr):
		kind, unsent = "TCP", opErr.Op == "dial"
	}
	return &KeyVaultError{Problem: KeyVaultUnreachable, Unsent: unsent, Err: fmt.Errorf("%s %s: %s failure: %w", method, path, kind, tokenerr.Cause(err))}
}

// SetSecretMayHaveWritten reports whether a SetSecret failure leaves it unclear
// whether Key Vault wrote the version: anything but a request that surely never
// reached the vault (Unsent) or a refusal, which is a 4xx answer other than 408
// Request Timeout. A timeout, a lost or cut-off answer, a 5xx, which a gateway
// may give for a write the vault goes on to make, a redirect, or a failure
// Lookout can't place may each come after the vault accepted the write. The
// caller then reads the secret's tags to find out.
func SetSecretMayHaveWritten(err error) bool {
	if err == nil {
		return false
	}
	var ke *KeyVaultError
	if !errors.As(err, &ke) {
		// Such as the job's context ending while the request was sent.
		return true
	}
	if ke.Unsent {
		return false
	}
	return ke.Status < 400 || ke.Status >= 500 || ke.Status == http.StatusRequestTimeout
}

// KeyVaultProblemOf returns the Key Vault problem behind err, or
// KeyVaultFailed.
func KeyVaultProblemOf(err error) KeyVaultProblem {
	var ke *KeyVaultError
	if errors.As(err, &ke) {
		return ke.Problem
	}
	return KeyVaultFailed
}
