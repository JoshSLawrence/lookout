package config_test

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

func TestLoadTrustedProxies(t *testing.T) {
	cfg, err := config.LoadAPI(env(with(realSignIn(),
		config.EnvTrustedProxies, " 172.16.0.0/12, 192.168.1.7/16 ,10.0.0.5,fd00::/8,, 2001:db8::1 ",
	)))
	if err != nil {
		t.Fatalf("LoadAPI: %v", err)
	}
	want := []netip.Prefix{
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("10.0.0.5/32"),
		netip.MustParsePrefix("fd00::/8"),
		netip.MustParsePrefix("2001:db8::1/128"),
	}
	if !slices.Equal(cfg.TrustedProxies, want) {
		t.Errorf("TrustedProxies = %v, want %v", cfg.TrustedProxies, want)
	}
}

func TestLoadTrustedProxiesDefaultsToNone(t *testing.T) {
	cfg, err := config.LoadAPI(env(realSignIn()))
	if err != nil {
		t.Fatalf("LoadAPI: %v", err)
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Errorf("TrustedProxies = %v, want none", cfg.TrustedProxies)
	}
}

func TestLoadTrustedProxiesRejectsBadEntries(t *testing.T) {
	_, err := config.LoadAPI(env(with(realSignIn(),
		config.EnvTrustedProxies, "172.16.0.0/12,nginx,10.0.0.0/33",
	)))
	if err == nil {
		t.Fatal("LoadAPI accepted entries that aren't CIDRs")
	}
	for _, want := range []string{config.EnvTrustedProxies, `"nginx"`, `"10.0.0.0/33"`, "such as 172.16.123.0/24"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q doesn't mention %s", err, want)
		}
	}
}

func TestLoadTrustedProxiesRejectsEveryAddress(t *testing.T) {
	_, err := config.LoadAPI(env(with(realSignIn(),
		config.EnvTrustedProxies, "172.16.123.0/24, 0.0.0.0/0, ::/0",
	)))
	if err == nil {
		t.Fatal("LoadAPI accepted prefixes that trust every address")
	}
	for _, want := range []string{config.EnvTrustedProxies, `"0.0.0.0/0"`, `"::/0"`, "trusts every address", "list only your proxies"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q doesn't mention %s", err, want)
		}
	}
	if strings.Contains(err.Error(), `"172.16.123.0/24"`) {
		t.Errorf("error %q blames the valid entry", err)
	}
}
