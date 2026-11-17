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
// registration's page, and escapes what Entra or people chose in HTML. The
// HTML's eyebrow pill says the status in its tone, from render's clock, and
// its lede puts the app registration's name and the date in bold.
func TestLifecycleTemplates(t *testing.T) {
	expires := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	rotates := expires.Add(-9 * 24 * time.Hour)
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
	expiringSoon := unmanaged
	expiringSoon.ExpiresAt = sampleNow.Add(5 * 24 * time.Hour)
	expired := unmanaged
	expired.ExpiresAt = sampleNow.Add(-2 * time.Hour)

	for _, c := range []struct {
		name    string
		kind    Kind
		data    any
		subject string
		// says are what both parts say. A value in <strong> is bold in
		// the HTML only.
		says []string
		// pill is the eyebrow pill's tone and text.
		pill [2]string
	}{
		{"heads-up", KindHeadsUp, headsUp, "Heads-up: a client secret of Payroll <API> rotates on 23 Nov 2026",
			[]string{"2 Dec 2026, 09:30 UTC", "<strong>23 Nov 2026, 09:30 UTC</strong>", "payroll-client-secret", "superseded"},
			[2]string{"info", "Rotates on 23 Nov 2026"}},
		{"heads-up soon", KindHeadsUp, managed, "Heads-up: a client secret of Payroll <API> rotates soon",
			[]string{"2 Dec 2026, 09:30 UTC", "payroll-client-secret", "superseded"},
			[2]string{"info", "Rotates soon"}},
		{"deletion warning", KindDeletionWarning, managed, "Deletion warning: a superseded client secret of Payroll <API> is deleted on 2 Dec 2026",
			[]string{"<strong>2 Dec 2026, 09:30 UTC</strong>", "cleanup deletes it", "payroll-client-secret"},
			[2]string{"warning", "Deletes on 2 Dec 2026"}},
		{"expiry warning", KindExpiryWarning, unmanaged, "Expiry warning: a client secret of Payroll <API> expires on 2 Dec 2026",
			[]string{"<strong>2 Dec 2026, 09:30 UTC</strong>", "unmanaged", "A Team owner of"},
			[2]string{"warning", "Expires in 16 days"}},
		{"expiry warning unclaimed", KindExpiryWarning, unclaimed, "Expiry warning: a client secret of Payroll <API> expires on 2 Dec 2026",
			[]string{"<strong>2 Dec 2026, 09:30 UTC</strong>", "unmanaged", "is unclaimed"},
			[2]string{"warning", "Expires in 16 days"}},
		{"expiry warning under 7 days", KindExpiryWarning, expiringSoon, "Expiry warning: a client secret of Payroll <API> expires on 21 Nov 2026",
			[]string{"<strong>21 Nov 2026, 09:46 UTC</strong>", "unmanaged", "A Team owner of"},
			[2]string{"danger", "Expires in 5 days"}},
		{"expired", KindExpired, expired, "Expired: a client secret of Payroll <API>",
			[]string{"<strong>16 Nov 2026, 07:46 UTC</strong>", "never deletes unmanaged client secrets"},
			[2]string{"danger", "Expired"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw, err := json.Marshal(c.data)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(c.kind, raw, "blake@contoso.example", "", sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			if msg.Subject != c.subject {
				t.Errorf("subject = %q, want %q", msg.Subject, c.subject)
			}
			for _, want := range append([]string{"payroll-prod", "5f0c1d2e-3a4b-4c5d-8e9f-0a1b2c3d4e5f", "Ab1", url}, c.says...) {
				if text := strings.TrimSuffix(strings.TrimPrefix(want, "<strong>"), "</strong>"); !strings.Contains(msg.Text, text) {
					t.Errorf("text doesn't say %q:\n%s", text, msg.Text)
				}
				if !strings.Contains(msg.HTML, want) {
					t.Errorf("HTML doesn't say %q:\n%s", want, msg.HTML)
				}
			}
			tone, text := c.pill[0], c.pill[1]
			if !strings.Contains(msg.HTML, `<td class="lo-pill-`+tone+`"`) || !strings.Contains(msg.HTML, `>`+text+`</td>`) {
				t.Errorf("HTML has no %s pill %q:\n%s", tone, text, msg.HTML)
			}
			if !strings.Contains(msg.Text, "Payroll <API>") || strings.Contains(msg.HTML, "Payroll <API>") || !strings.Contains(msg.HTML, "<strong>Payroll &lt;API&gt;</strong>") {
				t.Errorf("the app registration's name isn't escaped, and bold in the lede, in HTML only:\n%s", msg.HTML)
			}
			if strings.Contains(msg.HTML, "<code") {
				t.Errorf("HTML has a <code> element: IDs belong in the definition table:\n%s", msg.HTML)
			}
		})
	}
}
