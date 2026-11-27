// Package config reads Lookout's deployment configuration from LOOKOUT_*
// environment variables. Load reports every problem at once, with a hint on
// how to fix each, so a misconfigured deployment fails at start-up rather
// than later.
package config

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// AzureMode selects the implementations behind Lookout's Graph, Key Vault,
// mail and sign-in interfaces.
type AzureMode string

const (
	// AzureReal talks to Microsoft Entra, Graph and Key Vault.
	AzureReal AzureMode = "real"
	// AzureFake uses seeded in-memory fakes, for local development and tests.
	AzureFake AzureMode = "fake"
)

// Environment variable names.
const (
	EnvDatabaseURL     = "LOOKOUT_DATABASE_URL"
	EnvDatabaseURLFile = "LOOKOUT_DATABASE_URL_FILE"
	// EnvMigrateDatabaseURL is the owner role's connection string, which
	// only `lookout migrate` reads.
	EnvMigrateDatabaseURL     = "LOOKOUT_MIGRATE_DATABASE_URL"
	EnvMigrateDatabaseURLFile = "LOOKOUT_MIGRATE_DATABASE_URL_FILE"
	// EnvDatabaseAppRole names the app role, which `lookout migrate` grants
	// api's and worker's privileges to.
	EnvDatabaseAppRole   = "LOOKOUT_DATABASE_APP_ROLE"
	EnvAzure             = "LOOKOUT_AZURE"
	EnvAPIListenAddr     = "LOOKOUT_API_LISTEN_ADDR"
	EnvWorkerListenAddr  = "LOOKOUT_WORKER_LISTEN_ADDR"
	EnvLogLevel          = "LOOKOUT_LOG_LEVEL"
	EnvPublicBaseURL     = "LOOKOUT_PUBLIC_BASE_URL"
	EnvSignInClientID    = "LOOKOUT_SIGNIN_CLIENT_ID"
	EnvSignInSecret      = "LOOKOUT_SIGNIN_CLIENT_SECRET"
	EnvSignInSecretFile  = "LOOKOUT_SIGNIN_CLIENT_SECRET_FILE"
	EnvPlatformOperators = "LOOKOUT_PLATFORM_OPERATORS"
	EnvMasterKey         = secretbox.EnvKey
	EnvMasterKeyFile     = secretbox.EnvKeyFile
	EnvFakeMailSMTPAddr  = "LOOKOUT_FAKE_MAIL_SMTP_ADDR"
	// EnvAllowFakeOnPublicHost lets fake mode run with a public base URL
	// other than localhost, for a throwaway demo. Without it, fake mode
	// refuses one, since anyone who reaches it can sign in.
	EnvAllowFakeOnPublicHost = "LOOKOUT_ALLOW_FAKE_ON_PUBLIC_HOST"
	// EnvKeyVaultSuffixes lists DNS suffixes, besides vault.azure.net,
	// that Rotation bindings' vault URIs may use, for sovereign clouds.
	EnvKeyVaultSuffixes = "LOOKOUT_KEY_VAULT_EXTRA_SUFFIXES"
	// EnvPropagationWait is how long a rotation waits, after it creates a
	// client secret in Entra, before it writes the value to Key Vault.
	EnvPropagationWait   = "LOOKOUT_ROTATION_PROPAGATION_WAIT"
	EnvTrustedProxies    = "LOOKOUT_TRUSTED_PROXIES"
	EnvProjectLinks      = "LOOKOUT_PROJECT_LINKS"
	defaultFakeSMTPAddr  = "localhost:1025"
	defaultAPIListen     = ":8081"
	defaultWorkerListen  = ":8082"
	defaultLogLevel      = "info"
	defaultAppRole       = "lookout_app"
	defaultAzureMode     = AzureReal
	defaultFakeBaseURL   = "http://localhost:8080"
	exampleDatabaseURL   = "postgres://lookout_app:<password>@localhost:5432/lookout?sslmode=disable"
	exampleMigrateURL    = "postgres://lookout_owner:<password>@localhost:5432/lookout?sslmode=disable"
	examplePublicBaseURL = "https://lookout.contoso.example"
	exampleOperator      = "<tenant ID>:<object ID>"
	// defaultPropagationWait is longer than Entra has been seen to refuse a
	// new client secret at some of its sign-in nodes, by at most a third. That
	// was timed from a self-rotation's switch, up to two minutes after it
	// created the client secret, and this runs from creation: counted so, the
	// margin is less, down to about 9%.
	defaultPropagationWait = 12 * time.Minute
	// defaultFakeWait is fake mode's, where no Entra needs the time: long
	// enough to see a rotation wait, and to end the wait by hand.
	defaultFakeWait      = 30 * time.Second
	listenAddrHintFormat = "set %s to a host:port such as %q, or unset it to use the default"
)

// MaxPropagationWait is the longest LOOKOUT_ROTATION_PROPAGATION_WAIT may be.
// It bounds how long the worker may hold a value in memory, a rotation its
// binding's lease, and a rotation's job (bindings.JobTimeout), whatever wait
// each worker has.
const MaxPropagationWait = 30 * time.Minute

// The fake sign-in app registration and the seeded fake Platform operator.
// Fake mode falls back to them when the real values aren't configured, and
// the fake identity provider seeds an identity with the operator's IDs.
const (
	FakeSignInClientID   = "6f1d3a0e-7c2b-4e8a-9d55-0c4b7e2f9a13"
	FakeOperatorTenantID = "ec843c53-e1e9-48c9-92cf-65c23f43a754"
	FakeOperatorObjectID = "54ae1db5-e59a-4ec6-99ae-cf4eff2d9df0"
)

// EntraIdentity identifies a person by their home Entra tenant ID and object
// ID, which is what an Account is keyed on.
type EntraIdentity struct {
	TenantID uuid.UUID
	ObjectID uuid.UUID
}

// Config is Lookout's validated deployment configuration.
type Config struct {
	// DatabaseURL is the Postgres connection string the command connects
	// with: the app role's, from LOOKOUT_DATABASE_URL, for api and worker,
	// and the owner role's, from LOOKOUT_MIGRATE_DATABASE_URL, for migrate.
	DatabaseURL string
	// DatabaseAppRole is the app role, which api and worker connect as and
	// migrate grants their privileges to. LoadMigrate reads it; the others
	// leave it empty.
	DatabaseAppRole string
	// Azure selects real or fake Azure, mail and sign-in implementations.
	Azure AzureMode
	// APIListenAddr is where the api subcommand serves HTTP.
	APIListenAddr string
	// WorkerListenAddr is where the worker subcommand serves health and metrics.
	WorkerListenAddr string
	// LogLevel is the minimum level written to the log.
	LogLevel slog.Level
	// KeyVaultSuffixes are the DNS suffixes, besides vault.azure.net, that
	// a Rotation binding's vault URI may use, such as vault.azure.cn for a
	// sovereign cloud. None by default.
	KeyVaultSuffixes []string
	// ProjectLinks is whether the web app shows links to the Lookout
	// project: its documentation, source code and issue tracker. True by
	// default.
	ProjectLinks bool
	// PropagationWait is how long a rotation waits, after it creates a client
	// secret in Entra, before it writes the value to Key Vault, so that Entra
	// accepts it everywhere by the time an application reads it: at most 30
	// minutes, and 0 not to wait.
	PropagationWait time.Duration
	// PublicBaseURL is the origin people open Lookout on, such as
	// https://lookout.contoso.example, with no trailing slash. LoadAPI
	// requires it in real mode. LoadWorker reads it if it's set, so the
	// worker's emails link back to Lookout; Load leaves it empty.
	PublicBaseURL string

	// SignInClientID is the client ID of the deployment's sign-in app
	// registration. LoadAPI requires it in real mode. LoadWorker reads it if
	// it's set, to check which Entra tenants have approved the sign-in app
	// registration; Load leaves it empty.
	SignInClientID string

	// The other sign-in settings below are read only by LoadAPI; Load and
	// LoadWorker leave them empty.

	// SignInClientSecret is a client secret of the sign-in app registration.
	// It's empty in fake mode unless configured.
	SignInClientSecret logging.Secret
	// PlatformOperators are the Accounts that deployment config makes
	// Platform operators.
	PlatformOperators []EntraIdentity
	// TrustedProxies are the networks of the proxies in front of the API,
	// such as the web container's nginx, whose X-Forwarded-For header
	// gives the client IP that sign-in starts are rate-limited by. None by
	// default, so the client IP is the TCP peer.
	TrustedProxies []netip.Prefix

	// MasterKey encrypts connection client secrets in Postgres. LoadAPI and
	// LoadWorker read it; Load leaves it nil.
	MasterKey *secretbox.Keyring
	// FakeMailSMTPAddr is the SMTP server, normally Mailpit, that fake mode
	// delivers email to instead of sending it through Graph. LoadAPI and
	// LoadWorker read it, in fake mode only.
	FakeMailSMTPAddr string
}

// SignInRedirectURI is the redirect URI to register on the sign-in app
// registration.
func (c Config) SignInRedirectURI() string {
	return SignInRedirectURI(c.PublicBaseURL)
}

// SignInRedirectURI is the sign-in redirect URI of the deployment at
// publicBaseURL. Entra also returns there from an Entra tenant's
// admin-consent link.
func SignInRedirectURI(publicBaseURL string) string {
	return publicBaseURL + "/api/v1/auth/callback"
}

// Load reads the configuration every command needs, with the app role's
// database URL, through getenv, normally os.Getenv. It returns every problem
// it finds, joined into one error.
func Load(getenv func(string) string) (Config, error) {
	return load(getenv, needs{})
}

// LoadMigrate is Load with the owner role's database URL in place of the app
// role's, plus the app role's name, which `lookout migrate` needs.
func LoadMigrate(getenv func(string) string) (Config, error) {
	return load(getenv, needs{migrate: true})
}

// LoadAPI is Load plus the master key, the sign-in settings and the mail
// settings, which `lookout api` needs.
func LoadAPI(getenv func(string) string) (Config, error) {
	return load(getenv, needs{signIn: true, masterKey: true, mail: true})
}

// LoadWorker is Load plus the master key, the mail settings, the public
// base URL and the sign-in client ID, which `lookout worker` needs to reach
// Entra and Key Vault through each Entra connection, to send notifications
// that link back to Lookout, and to check which Entra tenants have approved
// the sign-in app registration.
func LoadWorker(getenv func(string) string) (Config, error) {
	return load(getenv, needs{masterKey: true, mail: true, baseURL: true})
}

// needs are the settings beyond the common ones that a command reads.
// signIn includes the public base URL. baseURL, for the worker, reads the
// public base URL and the sign-in client ID if they're set. migrate swaps
// the app role's database URL for the owner role's.
type needs struct{ signIn, masterKey, mail, baseURL, migrate bool }

func load(getenv func(string) string, n needs) (Config, error) {
	var errs []error
	get := func(name, fallback string) string {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v
		}
		return fallback
	}

	cfg := Config{
		Azure:            AzureMode(strings.ToLower(get(EnvAzure, string(defaultAzureMode)))),
		APIListenAddr:    get(EnvAPIListenAddr, defaultAPIListen),
		WorkerListenAddr: get(EnvWorkerListenAddr, defaultWorkerListen),
	}

	if n.migrate {
		errs = append(errs, loadDatabaseURL(&cfg, get, EnvMigrateDatabaseURL, EnvMigrateDatabaseURLFile, exampleMigrateURL)...)
		cfg.DatabaseAppRole = get(EnvDatabaseAppRole, defaultAppRole)
		if len(cfg.DatabaseAppRole) > maxRoleNameLen {
			errs = append(errs, fmt.Errorf("%s is %q, which is longer than Postgres's %d-byte limit on role names: set it to the app role's name",
				EnvDatabaseAppRole, cfg.DatabaseAppRole, maxRoleNameLen))
		}
	} else {
		errs = append(errs, loadDatabaseURL(&cfg, get, EnvDatabaseURL, EnvDatabaseURLFile, exampleDatabaseURL)...)
	}

	switch cfg.Azure {
	case AzureReal, AzureFake:
	default:
		errs = append(errs, fmt.Errorf("%s is %q: set it to %q or %q", EnvAzure, cfg.Azure, AzureReal, AzureFake))
	}

	for _, l := range []struct{ name, addr string }{
		{EnvAPIListenAddr, cfg.APIListenAddr},
		{EnvWorkerListenAddr, cfg.WorkerListenAddr},
	} {
		if _, _, err := net.SplitHostPort(l.addr); err != nil {
			errs = append(errs, fmt.Errorf("%s is %q, which is not a valid listen address: "+listenAddrHintFormat, l.name, l.addr, l.name, ":8080"))
		}
	}

	level := get(EnvLogLevel, defaultLogLevel)
	if err := cfg.LogLevel.UnmarshalText([]byte(level)); err != nil {
		errs = append(errs, fmt.Errorf("%s is %q: set it to debug, info, warn or error", EnvLogLevel, level))
	}

	projectLinks, err := parseProjectLinks(get(EnvProjectLinks, "true"))
	if err != nil {
		errs = append(errs, err)
	}
	cfg.ProjectLinks = projectLinks

	suffixes, err := parseKeyVaultSuffixes(get(EnvKeyVaultSuffixes, ""))
	if err != nil {
		errs = append(errs, err)
	}
	cfg.KeyVaultSuffixes = suffixes

	wait, err := parsePropagationWait(get(EnvPropagationWait, ""), cfg.Azure)
	if err != nil {
		errs = append(errs, err)
	}
	cfg.PropagationWait = wait

	if n.masterKey {
		key, err := loadMasterKey(cfg.Azure, getenv)
		if err != nil {
			errs = append(errs, err)
		}
		cfg.MasterKey = key
	}
	if n.signIn {
		errs = append(errs, loadSignIn(&cfg, get)...)
	} else if n.baseURL {
		// Optional here: without it, the worker's emails don't link back.
		fallback := ""
		if cfg.Azure == AzureFake {
			fallback = defaultFakeBaseURL
		}
		if raw := get(EnvPublicBaseURL, fallback); raw != "" {
			base, err := parsePublicBaseURL(raw)
			if err != nil {
				errs = append(errs, err)
			}
			cfg.PublicBaseURL = base
		}
		// Optional too: without it, the worker checks no Entra tenant's
		// sign-in approval, and each shows as unknown.
		errs = append(errs, loadSignInClientID(&cfg, get, false)...)
	}
	if n.mail {
		errs = append(errs, loadMail(&cfg, get)...)
	}
	if err := checkFakeHost(cfg, get); err != nil {
		errs = append(errs, err)
	}

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration:\n%w", errors.Join(errs...))
	}
	return cfg, nil
}

// fakeMasterKeySeed derives the master key that fake mode uses when none is
// configured. It's public knowledge, so it protects nothing: fake mode never
// holds real credentials.
const fakeMasterKeySeed = "lookout fake mode master key, which protects nothing"

// loadMasterKey reads the master key. Real mode requires one; fake mode
// falls back to a well-known key, because fake connections hold no real
// client secrets.
func loadMasterKey(mode AzureMode, getenv func(string) string) (*secretbox.Keyring, error) {
	value, file := strings.TrimSpace(getenv(EnvMasterKey)), strings.TrimSpace(getenv(EnvMasterKeyFile))
	if value == "" && file == "" && mode == AzureFake {
		sum := sha256.Sum256([]byte(fakeMasterKeySeed))
		return secretbox.Parse(base64.StdEncoding.EncodeToString(sum[:]))
	}
	keys, err := secretbox.FromEnv(getenv)
	if err != nil && (value == "") != (file == "") {
		// Say which variable holds the bad key, but never the key itself.
		source := EnvMasterKey
		if file != "" {
			source = EnvMasterKeyFile
		}
		if !strings.Contains(err.Error(), source) {
			err = fmt.Errorf("%s: %w", source, err)
		}
	}
	return keys, err
}

// maxRoleNameLen is Postgres's limit on identifiers, in bytes.
const maxRoleNameLen = 63

// loadDatabaseURL reads a database URL into cfg from the variable name, or
// from the file that the variable nameFile points to.
func loadDatabaseURL(cfg *Config, get func(name, fallback string) string, name, nameFile, example string) []error {
	raw, err := readSecret(get, name, nameFile)
	if err != nil {
		return []error{err}
	}
	if raw == "" {
		return []error{fmt.Errorf("%s is not set: set it, or %s, to a Postgres connection string such as %q", name, nameFile, example)}
	}
	source := name
	if get(nameFile, "") != "" {
		source = nameFile
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		// Never echo the value: it usually contains a password.
		return []error{fmt.Errorf("%s is not a valid Postgres URL: use the form %q", source, example)}
	}
	cfg.DatabaseURL = raw
	return nil
}

// loadSignIn reads the sign-in settings into cfg. Real mode requires each
// one. Fake mode falls back to a localhost base URL, the fake sign-in app
// registration and the seeded fake Platform operator.
func loadSignIn(cfg *Config, get func(name, fallback string) string) []error {
	var errs []error
	fake := cfg.Azure == AzureFake
	inFake := func(value string) string {
		if fake {
			return value
		}
		return ""
	}

	base, err := parsePublicBaseURL(get(EnvPublicBaseURL, inFake(defaultFakeBaseURL)))
	if err != nil {
		errs = append(errs, err)
	}
	cfg.PublicBaseURL = base

	errs = append(errs, loadSignInClientID(cfg, get, true)...)

	secret, err := readSecret(get, EnvSignInSecret, EnvSignInSecretFile)
	switch {
	case err != nil:
		errs = append(errs, err)
	case secret == "" && !fake:
		errs = append(errs, fmt.Errorf("neither %s nor %s is set: set one to a client secret of the sign-in app registration", EnvSignInSecret, EnvSignInSecretFile))
	}
	cfg.SignInClientSecret = logging.Secret(secret)

	ops, err := parsePlatformOperators(get(EnvPlatformOperators, inFake(FakeOperatorTenantID+":"+FakeOperatorObjectID)))
	if err != nil {
		errs = append(errs, err)
	}
	cfg.PlatformOperators = ops

	proxies, err := parseTrustedProxies(get(EnvTrustedProxies, ""))
	if err != nil {
		errs = append(errs, err)
	}
	cfg.TrustedProxies = proxies
	return errs
}

// loadSignInClientID reads the sign-in app registration's client ID into
// cfg. Fake mode falls back to the fake sign-in app registration's. Real
// mode requires it only if required is set.
func loadSignInClientID(cfg *Config, get func(name, fallback string) string, required bool) []error {
	fallback := ""
	if cfg.Azure == AzureFake {
		fallback = FakeSignInClientID
	}
	cfg.SignInClientID = get(EnvSignInClientID, fallback)
	if cfg.SignInClientID == "" && !required {
		return nil
	}
	if _, err := uuid.Parse(cfg.SignInClientID); err != nil {
		if cfg.SignInClientID == "" {
			return []error{fmt.Errorf("%s is not set: set it to the client ID (a GUID) of the sign-in app registration", EnvSignInClientID)}
		}
		return []error{fmt.Errorf("%s is %q, which is not a GUID: set it to the client ID of the sign-in app registration", EnvSignInClientID, cfg.SignInClientID)}
	}
	return nil
}

// loadMail reads, in fake mode, the SMTP server that stands in for Graph.
// Real mode needs no deployment-level mail settings: each Organization's
// Mail connection holds what Graph sendMail needs.
func loadMail(cfg *Config, get func(name, fallback string) string) []error {
	if cfg.Azure != AzureFake {
		return nil
	}
	cfg.FakeMailSMTPAddr = get(EnvFakeMailSMTPAddr, defaultFakeSMTPAddr)
	if _, _, err := net.SplitHostPort(cfg.FakeMailSMTPAddr); err != nil {
		return []error{fmt.Errorf("%s is %q, which is not a host:port: set it to the SMTP address of Mailpit, such as %q", EnvFakeMailSMTPAddr, cfg.FakeMailSMTPAddr, "mailpit:1025")}
	}
	return nil
}

// checkFakeHost refuses fake mode on a public base URL other than
// localhost, unless EnvAllowFakeOnPublicHost is true: the fake sign-in
// page lets anyone sign in, as the seeded Platform operator too, and the
// fake master key is public. A deployment that left LOOKOUT_AZURE at fake
// by mistake then fails at start-up rather than opening itself to anyone.
func checkFakeHost(cfg Config, get func(name, fallback string) string) error {
	if cfg.Azure != AzureFake || cfg.PublicBaseURL == "" {
		return nil
	}
	u, err := url.Parse(cfg.PublicBaseURL)
	if err != nil {
		return fmt.Errorf("%s is %q: %w", EnvPublicBaseURL, cfg.PublicBaseURL, err)
	}
	if isLoopback(u.Hostname()) {
		return nil
	}
	switch allow := strings.ToLower(get(EnvAllowFakeOnPublicHost, "")); allow {
	case "true":
		return nil
	case "", "false":
	default:
		return fmt.Errorf("%s is %q: set it to true or false", EnvAllowFakeOnPublicHost, allow)
	}
	return fmt.Errorf("%s is fake, which lets anyone sign in, but %s is %q, which isn't localhost: for a real deployment set %s to real; "+
		"to run fake mode there anyway, as a throwaway demo with no real data, set %s to true",
		EnvAzure, EnvPublicBaseURL, cfg.PublicBaseURL, EnvAzure, EnvAllowFakeOnPublicHost)
}

func parsePublicBaseURL(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%s is not set: set it to the URL people open Lookout on, such as %q", EnvPublicBaseURL, examplePublicBaseURL)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("%s is %q: set it to a URL with no path, such as %q", EnvPublicBaseURL, raw, examplePublicBaseURL)
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return "", fmt.Errorf("%s is %q: use https, because browsers only send Lookout's Secure cookies over https (plain http works only for localhost)", EnvPublicBaseURL, raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// readSecret reads a secret from the variable name, or from the file that the
// variable nameFile points to. Setting both is an error. It never echoes the
// value.
func readSecret(get func(name, fallback string) string, name, nameFile string) (string, error) {
	value, file := get(name, ""), get(nameFile, "")
	switch {
	case value != "" && file != "":
		return "", fmt.Errorf("both %s and %s are set: set only one", name, nameFile)
	case file == "":
		return value, nil
	}
	b, err := os.ReadFile(filepath.Clean(file))
	if err != nil {
		return "", fmt.Errorf("%s is %q, which can't be read: check the path and its permissions: %w", nameFile, file, err)
	}
	secret := strings.TrimSpace(string(b))
	if secret == "" {
		return "", fmt.Errorf("%s is %q, which is an empty file: put the value of %s in it", nameFile, file, name)
	}
	return secret, nil
}

// parseProjectLinks reads LOOKOUT_PROJECT_LINKS: true or false, in any
// case.
func parseProjectLinks(raw string) (bool, error) {
	switch strings.ToLower(raw) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("%s must be true or false, got %q: set it to false to hide the links to the Lookout project, or unset it",
		EnvProjectLinks, raw)
}

// parsePropagationWait reads LOOKOUT_ROTATION_PROPAGATION_WAIT, a duration
// such as 10m or 90s. Fake mode's default is shorter.
func parsePropagationWait(raw string, mode AzureMode) (time.Duration, error) {
	if raw == "" {
		if mode == AzureFake {
			return defaultFakeWait, nil
		}
		return defaultPropagationWait, nil
	}
	wait, err := time.ParseDuration(raw)
	if err != nil || wait < 0 || wait > MaxPropagationWait {
		return 0, fmt.Errorf("%s is %q: set it to a duration from 0, which turns the wait off, to 30m, such as 10m or 90s, or unset it to use the default",
			EnvPropagationWait, raw)
	}
	return wait, nil
}

// keyVaultSuffix is a DNS suffix such as vault.azure.cn: two or more DNS
// labels.
var keyVaultSuffix = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// parseKeyVaultSuffixes reads a comma-separated list of extra Key Vault DNS
// suffixes, such as "vault.azure.cn,vault.usgovcloudapi.net".
func parseKeyVaultSuffixes(raw string) ([]string, error) {
	var out, bad []string
	for s := range strings.SplitSeq(raw, ",") {
		s = strings.ToLower(strings.Trim(strings.TrimSpace(s), "."))
		if s == "" {
			continue
		}
		if !keyVaultSuffix.MatchString(s) || len(s) > 200 {
			bad = append(bad, fmt.Sprintf("%q", s))
			continue
		}
		out = append(out, s)
	}
	if len(bad) > 0 {
		return nil, fmt.Errorf("%s has entries that aren't DNS suffixes such as vault.azure.cn: %s. Separate entries with commas",
			EnvKeyVaultSuffixes, strings.Join(bad, ", "))
	}
	return out, nil
}

func parsePlatformOperators(raw string) ([]EntraIdentity, error) {
	var ops []EntraIdentity
	var bad []string
	for entry := range strings.SplitSeq(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		tid, oid, ok := strings.Cut(entry, ":")
		t, tErr := uuid.Parse(strings.TrimSpace(tid))
		o, oErr := uuid.Parse(strings.TrimSpace(oid))
		if !ok || tErr != nil || oErr != nil {
			bad = append(bad, fmt.Sprintf("%q", entry))
			continue
		}
		ops = append(ops, EntraIdentity{TenantID: t, ObjectID: o})
	}
	if len(bad) > 0 {
		return nil, fmt.Errorf("%s has entries that aren't %s pairs of GUIDs: %s. Separate entries with commas",
			EnvPlatformOperators, exampleOperator, strings.Join(bad, ", "))
	}
	return ops, nil
}

// parseTrustedProxies reads a comma-separated list of networks: CIDRs such
// as 172.16.123.0/24, or single addresses such as 10.0.0.5. It refuses
// 0.0.0.0/0 and ::/0, which would trust everyone.
func parseTrustedProxies(raw string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	var bad, everyone []string
	for entry := range strings.SplitSeq(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if p, err := netip.ParsePrefix(entry); err == nil {
			if p.Bits() == 0 {
				everyone = append(everyone, fmt.Sprintf("%q", entry))
				continue
			}
			out = append(out, p.Masked())
			continue
		}
		if a, err := netip.ParseAddr(entry); err == nil && a.Zone() == "" {
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		bad = append(bad, fmt.Sprintf("%q", entry))
	}
	var errs []error
	if len(bad) > 0 {
		errs = append(errs, fmt.Errorf("%s has entries that aren't CIDRs such as 172.16.123.0/24 or IP addresses: %s. Separate entries with commas",
			EnvTrustedProxies, strings.Join(bad, ", ")))
	}
	if len(everyone) > 0 {
		errs = append(errs, fmt.Errorf("%s has %s, which trusts every address, so any client could choose its own client IP: list only your proxies' networks, such as 172.16.123.0/24",
			EnvTrustedProxies, strings.Join(everyone, ", ")))
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}
