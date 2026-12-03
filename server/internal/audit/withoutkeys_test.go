package audit_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/audit"
)

// TestWithoutKeys covers what's left out of an entry's details for a reader
// who may not see it: a key, a key of an object inside them, and a key of
// each object in a list inside them, such as each override a Lock cleared
// (#398). What isn't an object is left as it is.
func TestWithoutKeys(t *testing.T) {
	t.Parallel()
	details := `{
		"registeredVault": "Payments production",
		"from": {"registeredVault": "Payments dev", "vaultUri": "https://a.vault.azure.net/"},
		"to": null,
		"name": "plain",
		"cleared": [
			{"keyVaultSecretName": "a", "registeredVault": "Payments production", "registeredVaultId": "v1"},
			{"keyVaultSecretName": "b"},
			{"keyVaultSecretName": "c", "registeredVault": null, "registeredVaultId": null},
			"not an object"
		]
	}`
	got, err := audit.WithoutKeys([]byte(details), []string{
		"registeredVault", "from.registeredVault", "to.registeredVault", "name.registeredVault",
		"cleared.registeredVault", "cleared.registeredVaultId",
	})
	if err != nil {
		t.Fatal(err)
	}
	var gotJSON, want any
	if err := json.Unmarshal(got, &gotJSON); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{
		"from": {"vaultUri": "https://a.vault.azure.net/"},
		"to": null,
		"name": "plain",
		"cleared": [{"keyVaultSecretName": "a"}, {"keyVaultSecretName": "b"}, {"keyVaultSecretName": "c"}, "not an object"]
	}`), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotJSON, want) {
		t.Errorf("without the keys: %s", got)
	}
}
