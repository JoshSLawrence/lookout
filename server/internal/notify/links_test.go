package notify

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// buttonTo is the HTML of an email's button labelled label, to url.
func buttonTo(label, url string) string {
	return `href="` + url + `" style="display:inline-block;padding:9px 16px;font-size:14px;line-height:20px;font-weight:600;color:` + lightHex("accent-fg") + `;text-decoration:none;">` + label + `</a>`
}

// wantButton checks that a message's one button, and its text part's
// labelled link, say label and open url.
func wantButton(t *testing.T, what string, msg mail.Message, label, url string) {
	t.Helper()
	if !strings.Contains(msg.HTML, buttonTo(label, url)) || strings.Count(msg.HTML, `class="lo-btn-label"`) != 1 {
		t.Errorf("%s: HTML has no one button %q to %s:\n%s", what, label, url, msg.HTML)
	}
	if !strings.Contains(msg.Text, label+":\n"+url) {
		t.Errorf("%s: text doesn't link %q to %s:\n%s", what, label, url, msg.Text)
	}
}

// TestConnectionEmailsOpenTheConnection: every email about a connection
// buttons to its own page, labelled with the connection family's words
// (docs/design/email.md §4): an Entra connection to its Entra tenant's page,
// a Key Vault connection to its own page, and the Mail connection to the
// Email page, where it lives. An event recorded before connections had pages
// links where it did, to the list or the settings, and says so.
func TestConnectionEmailsOpenTheConnection(t *testing.T) {
	const base = "https://lookout.contoso.example/o/contoso"
	soon := sampleNow.Add(2 * 24 * time.Hour)
	for _, c := range []struct {
		name string
		conn ConnectionData
		// label and url are where its button goes.
		label, url string
	}{
		{"an Entra connection", ConnectionData{
			OrganizationName: "Contoso", Connection: "the Entra connection of Contoso", Open: "Open the Entra connection",
			SettingsURL: base + "/entra-tenants/1e2d0000-0000-4000-8000-000000000005",
		}, "Open the Entra connection", base + "/entra-tenants/1e2d0000-0000-4000-8000-000000000005"},
		{"a Key Vault connection", ConnectionData{
			OrganizationName: "Contoso", Connection: "the Key Vault connection Vault writer", Open: "Open the Key Vault connection",
			SettingsURL: base + "/key-vaults/connections/7c1d0000-0000-4000-8000-000000000004",
		}, "Open the Key Vault connection", base + "/key-vaults/connections/7c1d0000-0000-4000-8000-000000000004"},
		{"the Mail connection", ConnectionData{
			OrganizationName: "Contoso", Connection: "the Mail connection", Open: "Open the Mail connection", SettingsURL: base + "/email",
		}, "Open the Mail connection", base + "/email"},
		// Recorded before: the redirect opens the Key Vault connection's page.
		{"a Key Vault connection's, recorded before it had a page", ConnectionData{
			OrganizationName: "Contoso", Connection: "the Key Vault connection Vault writer",
			SettingsURL: base + "/key-vaults/connections#7c1d0000-0000-4000-8000-000000000004",
		}, "Open the connection’s settings", base + "/key-vaults/connections#7c1d0000-0000-4000-8000-000000000004"},
		{"an Entra connection's, recorded before it had a page", ConnectionData{
			OrganizationName: "Contoso", Connection: "the Entra connection of Contoso", SettingsURL: base + "/entra-tenants",
		}, "Open the connection’s settings", base + "/entra-tenants"},
	} {
		for _, k := range []struct {
			kind Kind
			data any
		}{
			{KindConnectionRotated, ConnectionRotatedData{ConnectionData: c.conn, NewKeyID: sampleKeyID, ExpiresAt: soon}},
			{KindConnectionRotationFailed, ConnectionRotationFailedData{ConnectionData: c.conn, Failures: 2, Error: "Entra refused it.", CurrentExpiresAt: &soon}},
			{KindConnectionExpiryWarning, ConnectionExpiryWarningData{ConnectionData: c.conn, ExpiresAt: soon, Reason: "Self-rotation is off."}},
			{KindConnectionExpiryWarning, ConnectionExpiryWarningData{ConnectionData: c.conn, ExpiresAt: sampleNow.Add(-time.Hour), Expired: true, Reason: "Self-rotation is off."}},
			{KindConnectionExpiryUnknown, ConnectionExpiryUnknownData{ConnectionData: c.conn, Reason: "Lookout can't read it."}},
		} {
			raw, err := json.Marshal(k.data)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(k.kind, raw, "avery@contoso.example", Reason{}, sendContext{}, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			wantButton(t, c.name+", "+string(k.kind), msg, c.label, c.url)
		}
	}
}

// TestHealthEmailsOpenTheObject: a Failing email and its Working again open
// the same page with the same words, the ones they were recorded with.
func TestHealthEmailsOpenTheObject(t *testing.T) {
	const base = "https://lookout.contoso.example/o/contoso"
	for _, c := range []struct{ label, url string }{
		{"Open the Registered vault", base + "/key-vaults/3f2a0000-0000-4000-8000-000000000003"},
		{"Open the Key Vault connection", base + "/key-vaults/connections/7c1d0000-0000-4000-8000-000000000004"},
		{"Open the Entra connection", base + "/entra-tenants/1e2d0000-0000-4000-8000-000000000005"},
		// Recorded before: the list, which the redirect opens on the page.
		{"Open the connection’s settings", base + "/key-vaults/connections#7c1d0000-0000-4000-8000-000000000004"},
	} {
		data := CheckData{
			OrganizationName: "Contoso", Kind: "Key Vault connection", Label: "Connection", Name: "Vault writer",
			Object: "the Key Vault connection Vault writer", Noun: "the connection", Summary: "It failed.", Verdict: "Fix it",
			Open: c.label, URL: c.url,
		}
		for _, e := range []struct {
			kind Kind
			data any
		}{
			{KindCheckFailing, CheckFailingData{CheckData: data, Stops: "Its vaults are out of reach.", Advice: "Fix it.", FailingSince: sampleNow.Add(-time.Hour)}},
			{KindCheckRecovered, CheckRecoveredData{CheckData: data, FailingSince: sampleNow.Add(-time.Hour), RecoveredAt: sampleNow}},
		} {
			raw, err := json.Marshal(e.data)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(e.kind, raw, "avery@contoso.example", Reason{}, sendContext{}, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			wantButton(t, string(e.kind), msg, c.label, c.url)
		}
	}
}

// TestMailConnectionTestOpensTheMailConnection: the test email buttons to
// the Email page, where the Mail connection is, in the family's words.
func TestMailConnectionTestOpensTheMailConnection(t *testing.T) {
	url := "https://lookout.contoso.example/o/contoso/email"
	raw, err := json.Marshal(TestData{OrganizationName: "Contoso", SentBy: "Alex Morgan", SettingsURL: url})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := render(KindMailConnectionTest, raw, "avery@contoso.example", Reason{}, sendContext{}, sampleNow)
	if err != nil {
		t.Fatal(err)
	}
	wantButton(t, "the test email", msg, "Open the Mail connection", url)
}
