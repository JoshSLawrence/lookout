package azure

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// FakeKeyVault is an in-memory KeyVault for development and tests. Every
// vault exists and every connection may write to it, except as its test
// controls say: FailVault makes a vault fail each call with a problem,
// FailWrites makes only its writes fail, SetVaultTenant puts it in one Entra
// tenant, whose connections alone it then accepts, SoftDeleteSecret deletes
// a secret without purging it, LagListing makes its listings lag its
// writes, and OnSet runs a hook inside each write. It keeps every version written, values included, so tests can
// check them: it stands in for the vault.
//
// In a running fake-mode deployment, which tests can't reach into, the
// vaults named in FakeVaultProblems fail as those say, so the UI can show
// each failure.
type FakeKeyVault struct {
	// Metrics, if set, counts calls made with a connection's previous client
	// secret, which Log, if set, records too.
	Metrics *Metrics
	Log     *slog.Logger

	mu      sync.Mutex
	secrets map[string][]FakeSecretVersion
	// deleted are the secrets deleted and not purged, by secretKey.
	deleted  map[string]bool
	problems map[string]KeyVaultProblem
	writes   map[string]KeyVaultProblem
	tenants  map[string]uuid.UUID
	// refusing are the vaults that refuse every token.
	refusing map[string]bool
	// rejected are the app registrations Entra gives no Key Vault token, by
	// client ID, and why.
	rejected map[uuid.UUID]ConnectionProblem
	// refused are the client secrets Entra gives no Key Vault token for.
	refused map[string]bool
	checks  int
	// tokenChecks is every CheckToken's credentials, oldest first.
	tokenChecks []Credentials
	// calls is every Check's and SetSecret's connection, oldest first.
	calls []FakeVaultCall
	// attempted is every value a write was given, whether or not it
	// failed, for tests that look for values where they mustn't be.
	attempted []logging.Secret
	// OnSet, if set, runs at the start of each SetSecret, without the
	// fake's lock held; tests use it to hold a write while something else
	// happens.
	OnSet func(vault VaultURI, name string)
	// lags are the secrets whose listings lag their writes, by secretKey.
	lags map[string]*fakeLag
}

// fakeLag is a listing that lags (LagListing).
type fakeLag struct {
	// visible is how many versions Check lists.
	visible int
	// checks is how many Checks still lag, or -1 for every one.
	checks int
	// until, if set, is when Checks stop lagging, whatever checks says.
	until time.Time
}

var _ KeyVault = (*FakeKeyVault)(nil)

// FakeVaultProblems are the vault names that always fail in fake mode, and
// how: lookout-fake-unreachable can't be reached, lookout-fake-firewall's
// firewall refuses Lookout, lookout-fake-forbidden hasn't granted the
// connection a role, and lookout-fake-write-fails passes the pre-check but
// refuses every write.
var FakeVaultProblems = map[string]KeyVaultProblem{
	"lookout-fake-unreachable": KeyVaultUnreachable,
	"lookout-fake-firewall":    KeyVaultFirewall,
	"lookout-fake-forbidden":   KeyVaultForbidden,
}

// FakeVaultWriteFails is the vault name whose writes always fail in fake
// mode.
const FakeVaultWriteFails = "lookout-fake-write-fails"

// FakeSecretVersion is one version of a Key Vault secret in the fake.
type FakeSecretVersion struct {
	Value       logging.Secret
	ContentType string
	Expires     time.Time
	Tags        map[string]string
	Disabled    bool
}

// NewFakeKeyVault returns an empty FakeKeyVault.
func NewFakeKeyVault() *FakeKeyVault {
	k := &FakeKeyVault{secrets: map[string][]FakeSecretVersion{}, deleted: map[string]bool{}, problems: map[string]KeyVaultProblem{}, writes: map[string]KeyVaultProblem{}, tenants: map[string]uuid.UUID{}, rejected: map[uuid.UUID]ConnectionProblem{}, refusing: map[string]bool{}, refused: map[string]bool{}, lags: map[string]*fakeLag{}}
	for name, p := range FakeVaultProblems {
		k.problems[name] = p
	}
	k.writes[FakeVaultWriteFails] = KeyVaultFailed
	return k
}

// Tenant implements KeyVault.
func (k *FakeKeyVault) Tenant(c Credentials) TenantKeyVault {
	return &fakeKeyVaultTenant{k: k, creds: c}
}

type fakeKeyVaultTenant struct {
	k     *FakeKeyVault
	creds Credentials
}

func secretKey(v VaultURI, name string) string { return v.Host() + "/" + strings.ToLower(name) }

// fakeFailure is the error a vault's problem gives: a refusal, or a request
// that never reached the vault, so a write that fails so surely didn't happen
// (SetSecretMayHaveWritten).
func fakeFailure(p KeyVaultProblem) error {
	err := &KeyVaultError{Problem: p, Err: fmt.Errorf("fake: the vault fails with %s", p)}
	switch p {
	case KeyVaultConnection:
		err.Connection, err.Unsent = ProblemInvalidSecret, true
	case KeyVaultUnreachable:
		err.Unsent = true
	case KeyVaultWrongTenant:
		err.Status = http.StatusUnauthorized
	case KeyVaultFirewall, KeyVaultForbidden:
		err.Status = http.StatusForbidden
	case KeyVaultDeletedSecret:
		err.Status = http.StatusConflict
	default:
		err.Status = http.StatusBadRequest
	}
	return err
}

// wrongTenant fails a call to a vault that SetVaultTenant put in another
// Entra tenant than the connection's. The caller holds the fake's lock.
func (f *fakeKeyVaultTenant) wrongTenant(v VaultURI) error {
	if tenant, ok := f.k.tenants[v.Name]; ok && tenant != f.creds.TenantID {
		return fakeFailure(KeyVaultWrongTenant)
	}
	return nil
}

// FakeRejected is the client secret that Entra always rejects in fake
// mode, for Key Vault tokens, so the UI can show a connection that doesn't
// work.
const FakeRejected = "lookout-fake-rejected-secret"

// FakeVaultCall is a call to a vault, and the connection that made it.
type FakeVaultCall struct {
	Vault              VaultURI
	Write              bool
	TenantID, ClientID uuid.UUID
}

// token asks for a token as the real client does, falling back to the
// connection's previous client secret. The fake doesn't cache tokens, so each
// call asks.
func (f *fakeKeyVaultTenant) token() TokenRequest {
	r := f.creds.tokenRequest()
	r.Now, r.Metrics, r.Log = time.Now, f.k.Metrics, f.k.Log
	r.fake = func(secret logging.Secret) (*oauth2.Token, error) {
		f.k.mu.Lock()
		defer f.k.mu.Unlock()
		p, rejected := f.k.rejected[f.creds.ClientID]
		if v := secret.Reveal(); v == "" || v == FakeRejected || f.k.refused[v] {
			p, rejected = ProblemInvalidSecret, true
		}
		if rejected {
			return nil, &ConnectionError{Problem: p, Err: errors.New("fake: no token for Key Vault"), TokenRequest: true}
		}
		return &oauth2.Token{}, nil
	}
	return r
}

// call records a call to v, and fails it if the connection gets no token. The
// caller doesn't hold the fake's lock.
func (f *fakeKeyVaultTenant) call(ctx context.Context, v VaultURI, write bool) error {
	f.k.mu.Lock()
	f.k.calls = append(f.k.calls, FakeVaultCall{Vault: v, Write: write, TenantID: f.creds.TenantID, ClientID: f.creds.ClientID})
	f.k.mu.Unlock()
	if _, err := f.token().Token(ctx); err != nil {
		return &KeyVaultError{Problem: KeyVaultConnection, Connection: ProblemOf(err), Unsent: true, Err: err}
	}
	return nil
}

// CheckToken implements TenantKeyVault.
func (f *fakeKeyVaultTenant) CheckToken(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.k.mu.Lock()
	f.k.tokenChecks = append(f.k.tokenChecks, f.creds)
	f.k.mu.Unlock()
	_, err := f.token().Check(ctx)
	return err
}

// Check implements TenantKeyVault.
func (f *fakeKeyVaultTenant) Check(ctx context.Context, v VaultURI, name string) (SecretState, error) {
	if err := ctx.Err(); err != nil {
		return SecretState{}, err
	}
	f.k.mu.Lock()
	f.k.checks++
	f.k.mu.Unlock()
	if err := f.call(ctx, v, false); err != nil {
		return SecretState{}, err
	}
	f.k.mu.Lock()
	defer f.k.mu.Unlock()
	if err := f.wrongTenant(v); err != nil {
		return SecretState{}, err
	}
	if f.k.refusing[v.Name] {
		return SecretState{}, &KeyVaultError{Problem: KeyVaultConnection, Err: errors.New("fake: the vault refuses the token")}
	}
	if p, ok := f.k.problems[v.Name]; ok {
		return SecretState{}, fakeFailure(p)
	}
	key := secretKey(v, name)
	versions := f.k.secrets[key]
	if lag := f.k.lags[key]; lag != nil && !lag.until.IsZero() && !time.Now().Before(lag.until) {
		delete(f.k.lags, key)
	}
	if lag := f.k.lags[key]; lag != nil {
		versions = versions[:min(lag.visible, len(versions))]
		if lag.checks > 0 {
			lag.checks--
		}
		if lag.checks == 0 {
			delete(f.k.lags, key)
		}
	}
	if len(versions) == 0 {
		return SecretState{}, nil
	}
	latest := versions[len(versions)-1]
	return SecretState{Exists: true, Tags: maps.Clone(latest.Tags), Disabled: latest.Disabled}, nil
}

// SeedSecret adds a version of a Key Vault secret, as something other than
// Lookout would, with tags and no value Lookout knows.
func (k *FakeKeyVault) SeedSecret(vault VaultURI, name string, tags map[string]string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	key := secretKey(vault, name)
	k.secrets[key] = append(k.secrets[key], FakeSecretVersion{Value: "seeded", ContentType: "text/plain", Tags: maps.Clone(tags)})
}

// SetSecret implements TenantKeyVault.
func (f *fakeKeyVaultTenant) SetSecret(ctx context.Context, v VaultURI, name string, value logging.Secret, expires time.Time, tags map[string]string) error {
	if hook := f.k.hook(); hook != nil {
		hook(v, name)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ValidKeyVaultSecretName(name) {
		return fmt.Errorf("%q isn't a Key Vault secret name", name)
	}
	f.k.mu.Lock()
	f.k.attempted = append(f.k.attempted, value)
	f.k.mu.Unlock()
	if err := f.call(ctx, v, true); err != nil {
		return err
	}
	f.k.mu.Lock()
	defer f.k.mu.Unlock()
	if err := f.wrongTenant(v); err != nil {
		return err
	}
	if p, ok := f.k.problems[v.Name]; ok {
		return fakeFailure(p)
	}
	if p, ok := f.k.writes[v.Name]; ok {
		return fakeFailure(p)
	}
	key := secretKey(v, name)
	if f.k.deleted[key] {
		// What Key Vault answers (seen on a real vault, 2026-11-24).
		return kvResponse{
			status: http.StatusConflict, code: "Conflict", inner: "ObjectIsDeletedButRecoverable",
			msg: "fake: the secret is in a deleted but recoverable state",
		}.err(f.creds.TenantID.String())
	}
	f.k.secrets[key] = append(f.k.secrets[key], FakeSecretVersion{
		Value: value, ContentType: "text/plain", Expires: expires, Tags: maps.Clone(tags),
	})
	return nil
}

func (k *FakeKeyVault) hook() func(VaultURI, string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.OnSet
}

// --- Test controls -----------------------------------------------------------

// FailVault makes every call to the vault with this name fail with p, or,
// with p empty, work again.
func (k *FakeKeyVault) FailVault(name string, p KeyVaultProblem) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if p == "" {
		delete(k.problems, name)
		return
	}
	k.problems[name] = p
}

// RefuseTokens makes the vault with this name refuse the tokens that Entra gives,
// or accept them again.
func (k *FakeKeyVault) RefuseTokens(name string, on bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if on {
		k.refusing[name] = true
	} else {
		delete(k.refusing, name)
	}
}

// FailWrites makes writes to the vault with this name fail with p, while
// its pre-check still passes, or, with p empty, work again.
func (k *FakeKeyVault) FailWrites(name string, p KeyVaultProblem) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if p == "" {
		delete(k.writes, name)
		return
	}
	k.writes[name] = p
}

// LagListing makes the next checks Checks of a Key Vault secret, or with checks
// -1 every one until it's called with 0, list only its first visible versions, as a
// real vault may for moments after a write.
func (k *FakeKeyVault) LagListing(vault VaultURI, name string, visible, checks int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	key := secretKey(vault, name)
	if checks == 0 {
		delete(k.lags, key)
		return
	}
	k.lags[key] = &fakeLag{visible: visible, checks: checks}
}

// LagListingFor makes the Checks of a Key Vault secret list only its first
// visible versions for d from now.
func (k *FakeKeyVault) LagListingFor(vault VaultURI, name string, visible int, d time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.lags[secretKey(vault, name)] = &fakeLag{visible: visible, checks: -1, until: time.Now().Add(d)}
}

// SoftDeleteSecret deletes a Key Vault secret without purging it: a real
// vault then lists no versions of it, so the pre-check finds nothing, and
// refuses every write.
func (k *FakeKeyVault) SoftDeleteSecret(vault VaultURI, name string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	key := secretKey(vault, name)
	delete(k.secrets, key)
	k.deleted[key] = true
}

// PurgeSecret purges a Key Vault secret SoftDeleteSecret deleted, so its
// name can be written again.
func (k *FakeKeyVault) PurgeSecret(vault VaultURI, name string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.deleted, secretKey(vault, name))
}

// SetLatestDisabled disables the latest version of a Key Vault secret, or
// enables it again.
func (k *FakeKeyVault) SetLatestDisabled(vault VaultURI, name string, disabled bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	versions := k.secrets[secretKey(vault, name)]
	versions[len(versions)-1].Disabled = disabled
}

// SetVaultTenant puts the vault with this name in an Entra tenant: it
// refuses connections of any other.
func (k *FakeKeyVault) SetVaultTenant(name string, tenant uuid.UUID) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.tenants[name] = tenant
}

// RejectConnection makes Entra refuse tokens for Key Vault to the app
// registration with this client ID, or, with p empty, give them again.
func (k *FakeKeyVault) RejectConnection(clientID uuid.UUID, p ConnectionProblem) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if p == "" {
		delete(k.rejected, clientID)
		return
	}
	k.rejected[clientID] = p
}

// RefuseSecret makes Entra refuse tokens for Key Vault for a client secret, as
// invalid, or, with refuse false, give them again.
func (k *FakeKeyVault) RefuseSecret(secret logging.Secret, refuse bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.refused[secret.Reveal()] = refuse
}

// TokenChecks returns the credentials of every CheckToken so far, oldest
// first.
func (k *FakeKeyVault) TokenChecks() []Credentials {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]Credentials(nil), k.tokenChecks...)
}

// Calls returns every Check and SetSecret so far, oldest first, and the
// connection each was made with.
func (k *FakeKeyVault) Calls() []FakeVaultCall {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]FakeVaultCall(nil), k.calls...)
}

// SetOnSet sets OnSet safely while the fake is in use.
func (k *FakeKeyVault) SetOnSet(hook func(VaultURI, string)) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.OnSet = hook
}

// Versions returns every version written to a Key Vault secret, oldest
// first.
func (k *FakeKeyVault) Versions(vault VaultURI, name string) []FakeSecretVersion {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]FakeSecretVersion(nil), k.secrets[secretKey(vault, name)]...)
}

// AllValues returns every value any write was given, including writes that
// failed, oldest first.
func (k *FakeKeyVault) AllValues() []logging.Secret {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]logging.Secret(nil), k.attempted...)
}

// Checks counts the pre-checks made so far.
func (k *FakeKeyVault) Checks() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.checks
}
