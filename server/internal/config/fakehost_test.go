package config_test

import (
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

// Fake mode lets anyone sign in, as the seeded Platform operator too, so
// api and worker refuse it on a public base URL other than localhost,
// unless the deployment opts in for a throwaway demo. A real deployment
// that left LOOKOUT_AZURE at fake by mistake fails at start-up.
func TestFakeModeRefusesAPublicHost(t *testing.T) {
	fake := map[string]string{config.EnvDatabaseURL: validDB, config.EnvAzure: "fake"}
	loaders := map[string]func(func(string) string) (config.Config, error){
		"api": config.LoadAPI, "worker": config.LoadWorker,
	}
	for name, load := range loaders {
		t.Run(name, func(t *testing.T) {
			for _, base := range []string{"", "http://localhost:8080", "http://127.0.0.1:9000", "https://[::1]:8443"} {
				if _, err := load(env(with(fake, config.EnvPublicBaseURL, base))); err != nil {
					t.Errorf("fake mode on %q: %v, want it allowed", base, err)
				}
			}
			for _, base := range []string{"https://lookout.contoso.example", "https://10.0.0.5", "https://lookout.localhost.contoso.example"} {
				_, err := load(env(with(fake, config.EnvPublicBaseURL, base)))
				if err == nil {
					t.Errorf("fake mode on %s loaded, want it refused", base)
					continue
				}
				for _, want := range []string{"LOOKOUT_AZURE is fake", base, "set LOOKOUT_AZURE to real", "LOOKOUT_ALLOW_FAKE_ON_PUBLIC_HOST to true"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("fake mode on %s: error doesn't say %q: %v", base, want, err)
					}
				}
				if _, err := load(env(with(fake, config.EnvPublicBaseURL, base, config.EnvAllowFakeOnPublicHost, "TRUE"))); err != nil {
					t.Errorf("fake mode on %s, opted in: %v, want it allowed", base, err)
				}
				if _, err := load(env(with(fake, config.EnvPublicBaseURL, base, config.EnvAllowFakeOnPublicHost, "false"))); err == nil {
					t.Errorf("fake mode on %s with %s=false loaded, want it refused", base, config.EnvAllowFakeOnPublicHost)
				}
			}
			_, err := load(env(with(fake, config.EnvPublicBaseURL, "https://lookout.contoso.example", config.EnvAllowFakeOnPublicHost, "yes please")))
			if err == nil || !strings.Contains(err.Error(), `LOOKOUT_ALLOW_FAKE_ON_PUBLIC_HOST is "yes please": set it to true or false`) {
				t.Errorf("a malformed opt-in: %v, want it refused by name", err)
			}
		})
	}
	// Real mode never needs the opt-in.
	if _, err := config.LoadAPI(env(realSignIn())); err != nil {
		t.Errorf("real mode on a public host: %v", err)
	}
}
