package notify

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestLifecycleTemplates renders each scheduled event's email: each names
// the app registration and the client secret by display name, key ID and
// hint, says when it expires and what happens next, links to the app
// registration's page, and escapes what Entra or people chose in HTML.
func TestLifecycleTemplates(t *testing.T) {
	expires := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	rotates := expires.Add(-30 * 24 * time.Hour)
	const url = "https://lookout.contoso.example/o/contoso/app-registrations/0b7c6d4e-2f1a-4c3b-9d8e-7f6a5b4c3d2e"
	managed := ManagedClientSecretData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll <API>",
		VaultURI: "https://contoso-payments.vault.azure.net/", KeyVaultSecretName: "payroll-client-secret",
		KeyID: "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f", DisplayName: "payroll-prod", Hint: "Ab1",
		ExpiresAt: expires, AppRegistrationURL: url,
	}
	headsUp := managed
	headsUp.RotatesAt = &rotates
	unmanaged := UnmanagedClientSecretData{
		OrganizationName: "Contoso", AppRegistrationName: "Payroll <API>", TeamName: "Payments",
		KeyID: "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f", DisplayName: "payroll-prod", Hint: "Ab1",
		ExpiresAt: expires, AppRegistrationURL: url,
	}
	unclaimed := unmanaged
	unclaimed.TeamName = ""

	for _, c := range []struct {
		kind    Kind
		data    any
		subject string
		says    []string
	}{
		{KindHeadsUp, headsUp, "Heads-up: a client secret of Payroll <API> rotates on 2 November 2026",
			[]string{"2 November 2026 at 09:30 UTC", "payroll-client-secret", "superseded"}},
		{KindDeletionWarning, managed, "Deletion warning: a superseded client secret of Payroll <API> is deleted on 2 December 2026",
			[]string{"cleanup deletes it", "payroll-client-secret"}},
		{KindExpiryWarning, unmanaged, "Expiry warning: a client secret of Payroll <API> expires on 2 December 2026",
			[]string{"unmanaged", "A Team owner of"}},
		{KindExpiryWarning, unclaimed, "Expiry warning: a client secret of Payroll <API> expires on 2 December 2026",
			[]string{"unmanaged", "is unclaimed"}},
		{KindExpired, unmanaged, "Expired: a client secret of Payroll <API>",
			[]string{"never deletes unmanaged client secrets"}},
	} {
		t.Run(string(c.kind), func(t *testing.T) {
			raw, err := json.Marshal(c.data)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(c.kind, raw, "blake@contoso.example")
			if err != nil {
				t.Fatal(err)
			}
			if msg.Subject != c.subject {
				t.Errorf("subject = %q, want %q", msg.Subject, c.subject)
			}
			for _, want := range append([]string{"payroll-prod", "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f", "Ab1", "2 December 2026 at 09:30 UTC", url}, c.says...) {
				if !strings.Contains(msg.Text, want) {
					t.Errorf("text doesn't say %q:\n%s", want, msg.Text)
				}
				if !strings.Contains(msg.HTML, want) {
					t.Errorf("HTML doesn't say %q:\n%s", want, msg.HTML)
				}
			}
			if !strings.Contains(msg.Text, "Payroll <API>") || strings.Contains(msg.HTML, "Payroll <API>") || !strings.Contains(msg.HTML, "Payroll &lt;API&gt;") {
				t.Errorf("the app registration's name isn't escaped in HTML only:\n%s", msg.HTML)
			}
		})
	}
}
