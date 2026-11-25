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
	set, err := providers.New(config.Config{Azure: config.AzureFake, PublicBaseURL: "http://localhost:8080", SignInClientID: config.FakeSignInClientID}, prometheus.NewRegistry(), nil)
	if err != nil {
		t.Fatalf("New(fake): %v", err)
	}
	if _, ok := set.Azure.Graph.(*azure.FakeGraph); !ok {
		t.Errorf("Graph is %T, want *azure.FakeGraph", set.Azure.Graph)
	}
	if _, ok := set.Azure.KeyVault.(*azure.FakeKeyVault); !ok {
		t.Errorf("KeyVault is %T, want *azure.FakeKeyVault", set.Azure.KeyVault)
	}
	if _, ok := set.Mail.(*mail.Fake); !ok {
		t.Errorf("Mail is %T, want *mail.Fake", set.Mail)
	}
	if _, ok := set.Identity.(*auth.FakeIdentityProvider); !ok {
		t.Errorf("Identity is %T, want *auth.FakeIdentityProvider", set.Identity)
	}
}

func TestRealModeSelectsRealImplementations(t *testing.T) {
	set, err := providers.New(config.Config{Azure: config.AzureReal, PublicBaseURL: "https://lookout.contoso.example", SignInClientID: config.FakeSignInClientID}, prometheus.NewRegistry(), nil)
	if err != nil {
		t.Fatalf("New(real): %v", err)
	}
	if _, ok := set.Azure.Graph.(*azure.GraphClient); !ok {
		t.Errorf("Graph is %T, want *azure.GraphClient", set.Azure.Graph)
	}
	if _, ok := set.Mail.(*mail.Graph); !ok {
		t.Errorf("Mail is %T, want *mail.Graph", set.Mail)
	}
	if _, ok := set.Identity.(*auth.Entra); !ok {
		t.Errorf("Identity is %T, want *auth.Entra", set.Identity)
	}
}

func TestUnknownModeTellsTheOperatorWhatToSet(t *testing.T) {
	_, err := providers.New(config.Config{Azure: "bogus"}, nil, nil)
	if err == nil {
		t.Fatal("New(bogus) succeeded, want an error")
	}
	if !strings.Contains(err.Error(), `"real"`) || !strings.Contains(err.Error(), `"fake"`) {
		t.Errorf("error %q doesn't tell the operator how to proceed", err)
	}
}
