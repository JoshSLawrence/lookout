package notify

import "testing"

// A Rotation binding is named vault first, as the app names it (#502): by
// its Registered vault, or else its vault URI's host.
func TestBindingName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ vault, uri, secret, want string }{
		{"contoso-prod", "https://contoso-prod-kv.vault.azure.net/", "test-secret", "contoso-prod / test-secret"},
		{"", "https://contoso-dev.vault.azure.net/", "test-secret", "contoso-dev.vault.azure.net / test-secret"},
		{"", "", "test-secret", "test-secret"},
	} {
		if got := bindingName(tc.vault, tc.uri, tc.secret); got != tc.want {
			t.Errorf("bindingName(%q, %q, %q) = %q, want %q", tc.vault, tc.uri, tc.secret, got, tc.want)
		}
	}
}
