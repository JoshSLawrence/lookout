package notify

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestDigestTemplates renders a Team digest and an Organization digest:
// each shows its period and times in its time zone, the counts and items of
// each section, "Nothing." for an empty one, how many more there are with a
// link to the master list, and escapes what Entra or people chose in HTML.
func TestDigestTemplates(t *testing.T) {
	end := time.Date(2026, 11, 16, 13, 0, 0, 0, time.UTC)
	const list = "https://lookout.contoso.example/o/contoso/app-registrations?teamId=1&sort=nextExpiry"
	data := DigestData{
		OrganizationName: "Contoso", TeamName: "Pay<ments>", Cadence: "weekly", TimeZone: "America/New_York",
		PeriodStart: end.Add(-7 * 24 * time.Hour), PeriodEnd: end, NextDigestAt: end.Add(7 * 24 * time.Hour),
		Since: DigestSection{
			Total: 27, More: 26, ListURL: list,
			Counts: []DigestCount{{Label: "Rotations", Count: 27}}, Skipped: 2,
			Items: []DigestItem{{
				What: "Rotated", At: end.Add(-time.Hour), AppRegistrationName: "Payroll <API>",
				Detail: `Rotated into the Key Vault secret "payroll" & more.`, URL: "javascript:alert(1)",
			}},
		},
		Upcoming:    DigestSection{Counts: []DigestCount{}, Items: []DigestItem{}},
		SettingsURL: "https://lookout.contoso.example/o/contoso/teams/1",
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := render(KindTeamDigest, raw, "blake@contoso.example", "", sampleNow)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Weekly Team digest for Pay<ments>: 27 since the last digest, 0 coming up"; msg.Subject != want {
		t.Errorf("subject = %q, want %q", msg.Subject, want)
	}
	for _, want := range []string{
		"Times are in America/New_York", "Mon 9 Nov 2026, 08:00 EST", "Mon 16 Nov 2026, 07:00 EST",
		"Rotations", "Nothing.", "and 26 more", "read 2 more event(s)", "Since the last digest", "Coming up before the next digest",
	} {
		if !strings.Contains(msg.Text, want) || !strings.Contains(msg.HTML, want) {
			t.Errorf("the digest doesn't say %q:\n%s", want, msg.Text)
		}
	}
	if !strings.Contains(msg.Text, list) || !strings.Contains(msg.HTML, "teamId=1&amp;sort=nextExpiry") {
		t.Errorf("no link to the master list:\n%s", msg.HTML)
	}
	if strings.Contains(msg.HTML, "Payroll <API>") || !strings.Contains(msg.HTML, "Payroll &lt;API&gt;") ||
		!strings.Contains(msg.HTML, "Pay&lt;ments&gt;") || !strings.Contains(msg.HTML, "&#34;payroll&#34; &amp; more") {
		t.Errorf("names and details aren't escaped in HTML:\n%s", msg.HTML)
	}
	if strings.Contains(msg.HTML, "javascript:") {
		t.Errorf("a javascript: link survived:\n%s", msg.HTML)
	}

	// An Organization digest names the Organization, not a Team.
	data.TeamName, data.Cadence = "", "daily"
	raw, err = json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	msg, err = render(KindOrganizationDigest, raw, "dana@fabrikam.example", "", sampleNow)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Daily Organization digest for Contoso: 27 since the last digest, 0 coming up"; msg.Subject != want {
		t.Errorf("subject = %q, want %q", msg.Subject, want)
	}
	if !strings.Contains(msg.Text, "What happened across Contoso") {
		t.Errorf("text:\n%s", msg.Text)
	}
}
