// Package config reads Lookout's deployment configuration from LOOKOUT_*
// environment variables. Load reports every problem at once, with a hint on
// how to fix each, so a misconfigured deployment fails at start-up rather
// than later.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"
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
	EnvDatabaseURL       = "LOOKOUT_DATABASE_URL"
	EnvAzure             = "LOOKOUT_AZURE"
	EnvAPIListenAddr     = "LOOKOUT_API_LISTEN_ADDR"
	EnvWorkerListenAddr  = "LOOKOUT_WORKER_LISTEN_ADDR"
	EnvLogLevel          = "LOOKOUT_LOG_LEVEL"
	defaultAPIListen     = ":8081"
	defaultWorkerListen  = ":8082"
	defaultLogLevel      = "info"
	defaultAzureMode     = AzureReal
	exampleDatabaseURL   = "postgres://lookout:<password>@localhost:5432/lookout?sslmode=disable"
	listenAddrHintFormat = "set %s to a host:port such as %q, or unset it to use the default"
)

// Config is Lookout's validated deployment configuration.
type Config struct {
	// DatabaseURL is the Postgres connection string.
	DatabaseURL string
	// Azure selects real or fake Azure, mail and sign-in implementations.
	Azure AzureMode
	// APIListenAddr is where the api subcommand serves HTTP.
	APIListenAddr string
	// WorkerListenAddr is where the worker subcommand serves health and metrics.
	WorkerListenAddr string
	// LogLevel is the minimum level written to the log.
	LogLevel slog.Level
}

// Load reads the configuration through getenv, normally os.Getenv. It returns
// every problem it finds, joined into one error.
func Load(getenv func(string) string) (Config, error) {
	var errs []error
	get := func(name, fallback string) string {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v
		}
		return fallback
	}

	cfg := Config{
		DatabaseURL:      get(EnvDatabaseURL, ""),
		Azure:            AzureMode(strings.ToLower(get(EnvAzure, string(defaultAzureMode)))),
		APIListenAddr:    get(EnvAPIListenAddr, defaultAPIListen),
		WorkerListenAddr: get(EnvWorkerListenAddr, defaultWorkerListen),
	}

	if err := validateDatabaseURL(cfg.DatabaseURL); err != nil {
		errs = append(errs, err)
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

	if len(errs) > 0 {
		return Config{}, fmt.Errorf("invalid configuration:\n%w", errors.Join(errs...))
	}
	return cfg, nil
}

func validateDatabaseURL(raw string) error {
	if raw == "" {
		return fmt.Errorf("%s is not set: set it to a Postgres connection string such as %q", EnvDatabaseURL, exampleDatabaseURL)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		// Never echo the value: it usually contains a password.
		return fmt.Errorf("%s is not a valid Postgres URL: use the form %q", EnvDatabaseURL, exampleDatabaseURL)
	}
	return nil
}
