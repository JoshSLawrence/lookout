package config_test

import (
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

func TestLoadMailRealModeRequiresMasterKey(t *testing.T) {
	for name, load := range map[string]func(func(string) string) (config.Config, error){
		"api": config.LoadAPI, "worker": config.LoadWorker,
	} {
		_, err := load(env(with(realSignIn(), config.EnvMasterKey, "")))
		if err == nil || !strings.Contains(err.Error(), "neither LOOKOUT_MASTER_KEY_FILE nor LOOKOUT_MASTER_KEY is set") {
			t.Errorf("%s: error = %v, want one asking for the master key", name, err)
		}
		cfg, err := load(env(realSignIn()))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if cfg.MasterKey == nil {
			t.Errorf("%s: no master key", name)
		}
		if cfg.FakeMailSMTPAddr != "" {
			t.Errorf("%s: real mode has a fake SMTP address %q", name, cfg.FakeMailSMTPAddr)
		}
	}
}

func TestLoadMailRejectsBadMasterKeyWithoutEchoingIt(t *testing.T) {
	bad := "this-is-not-a-valid-master-key"
	_, err := config.LoadWorker(env(with(realSignIn(), config.EnvMasterKey, bad)))
	if err == nil || !strings.Contains(err.Error(), "LOOKOUT_MASTER_KEY") {
		t.Fatalf("error = %v, want one naming LOOKOUT_MASTER_KEY", err)
	}
	if strings.Contains(err.Error(), bad) {
		t.Errorf("the error echoes the master key: %v", err)
	}
}

func TestLoadMailFakeModeDefaults(t *testing.T) {
	fake := map[string]string{config.EnvDatabaseURL: validDB, config.EnvAzure: "fake"}
	cfg, err := config.LoadWorker(env(fake))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MasterKey == nil || cfg.FakeMailSMTPAddr != "localhost:1025" {
		t.Errorf("MasterKey = %v, FakeMailSMTPAddr = %q; want the fake key and localhost:1025", cfg.MasterKey, cfg.FakeMailSMTPAddr)
	}
	cfg, err = config.LoadWorker(env(with(fake, config.EnvFakeMailSMTPAddr, "mailpit:1025")))
	if err != nil || cfg.FakeMailSMTPAddr != "mailpit:1025" {
		t.Errorf("FakeMailSMTPAddr = %q, %v; want mailpit:1025", cfg.FakeMailSMTPAddr, err)
	}
	if _, err := config.LoadWorker(env(with(fake, config.EnvFakeMailSMTPAddr, "mailpit"))); err == nil {
		t.Error("LoadWorker accepted an SMTP address with no port")
	}
}

func TestLoadSkipsMailForMigrate(t *testing.T) {
	cfg, err := config.Load(env(map[string]string{config.EnvDatabaseURL: validDB}))
	if err != nil {
		t.Fatalf("Load without a master key in real mode: %v", err)
	}
	if cfg.MasterKey != nil {
		t.Error("Load read the master key")
	}
}
