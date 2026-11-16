package providers_test

import (
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/JoshSLawrence/lookout-v3/server/internal/auth"
	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
	"github.com/JoshSLawrence/lookout-v3/server/internal/providers"
)

func TestFakeModeSelectsFakes(t *testing.T) {
	set, err := providers.New(config.Config{Azure: config.AzureFake, PublicBaseURL: "http://localhost:8080", SignInClientID: config.FakeSignInClientID}, prometheus.NewRegistry())
	if err != nil {
		t.Fatalf("New(fake): %v", err)
	}
	if _, ok := set.Azure.Graph.(*azure.FakeGraph); !ok {
		t.Errorf("Graph is %T, want *azure.FakeGraph", set.Azure.Graph)
	}
	if _, ok := set.Azure.KeyVault.(*azure.FakeKeyVault); !ok {
		t.Errorf("KeyVault is %T, want *azure.FakeKeyVault", set.Azure.KeyVault)
	}
	if _, ok := set.Mail.(*mail.FakeSender); !ok {
		t.Errorf("Mail is %T, want *mail.FakeSender", set.Mail)
	}
	if _, ok := set.Identity.(*auth.FakeIdentityProvider); !ok {
		t.Errorf("Identity is %T, want *auth.FakeIdentityProvider", set.Identity)
	}
}

func TestRealModeIsNotImplementedYet(t *testing.T) {
	_, err := providers.New(config.Config{Azure: config.AzureReal}, nil)
	if err == nil {
		t.Fatal("New(real) succeeded, want an error until real implementations exist")
	}
	if !strings.Contains(err.Error(), "LOOKOUT_AZURE=fake") {
		t.Errorf("error %q doesn't tell the operator how to proceed", err)
	}
}
