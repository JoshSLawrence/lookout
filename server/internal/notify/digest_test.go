package notify

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// TestDigestTemplates renders a Team digest and an Organization digest:
// each shows its period and times in its time zone, the counts of each
// section as pills, its items in a data table, "Nothing to report." for an
// empty one, how many more there are with a link to the master list, and
// escapes what Entra or people chose in HTML.
func TestDigestTemplates(t *testing.T) {
	end := time.Date(2026, 11, 16, 13, 0, 0, 0, time.UTC)
	const list = "https://lookout.contoso.example/o/contoso/app-registrations?teamId=1&sort=nextExpiry"
	data := DigestData{
		OrganizationName: "Contoso", TeamName: "Pay<ments>", Cadence: "weekly", TimeZone: "America/New_York",
		PeriodStart: end.Add(-7 * 24 * time.Hour), PeriodEnd: end, NextDigestAt: end.Add(7 * 24 * time.Hour),
		Since: DigestSection{
			Total: 27, More: 26, ListURL: list, ListLabel: "Open the master list",
			Counts:  []DigestCount{{Label: "Rotations", Count: 25}, {Label: "Rotation failures", Count: 1}, {Label: "Something new", Count: 1}},
			Skipped: 2,
			Items: []DigestItem{{
				What: "Rotated", At: end.Add(-time.Hour), AppRegistrationName: "Payroll <API>",
				Detail: `Rotated into the Key Vault secret "payroll" & more.`, URL: "javascript:alert(1)",
			}, {
				What: "Rotation failed", At: end.Add(-2 * time.Hour), AppRegistrationName: "Ledger Export",
				Detail: "Key Vault answered 403.",
			}},
		},
		Upcoming:    DigestSection{Counts: []DigestCount{}, Items: []DigestItem{}},
		SettingsURL: "https://lookout.contoso.example/o/contoso/teams/1",
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := render(KindTeamDigest, raw, "blake@contoso.example", Reason{}, "", sampleNow)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Weekly Team digest for Pay<ments>: 27 since the last digest, 0 coming up"; msg.Subject != want {
		t.Errorf("subject = %q, want %q", msg.Subject, want)
	}
	for _, want := range []string{
		"Weekly digest", "Team · times in America/New_York", "Mon 9 Nov – Mon 16 Nov, 08:00 EST", "Until Mon 23 Nov, 08:00 EST",
		"Mon 16 Nov, 07:00", "Rotations 25", "Rotation failures 1", "Nothing to report.",
		"26 more aren’t listed here.", "Open the master list",
		"read 2 more events, so they’re left out", "Since the last digest", "Coming up before the next digest",
	} {
		if !strings.Contains(flatText(msg.Text), want) || !strings.Contains(msg.HTML, want) {
			t.Errorf("the digest doesn't say %q:\n%s", want, msg.Text)
		}
	}
	if !strings.Contains(msg.Text, list) || !strings.Contains(msg.HTML, "teamId=1&amp;sort=nextExpiry") {
		t.Errorf("no link to the master list:\n%s", msg.HTML)
	}
	if !strings.Contains(msg.HTML, `26 more aren’t listed here. <a class="lo-link" href="`+strings.ReplaceAll(list, "&", "&amp;")+`" style="color:#b43b0a;text-decoration:underline;">Open the master list</a>.`) {
		t.Errorf("the section doesn't say how many more there are, then link to where it goes:\n%s", msg.HTML)
	}
	// Each count is a pill of its label's tone; a label without one is
	// neutral.
	for _, want := range []string{
		pillCell("success", "#e6f6ea", "#166534", "Rotations 25"),
		pillCell("danger", "#fdecec", "#991b1b", "Rotation failures 1"),
		pillCell("neutral", "#efede9", "#4a443e", "Something new 1"),
		pillCell("neutral", "#efede9", "#4a443e", "Weekly digest"),
	} {
		if !strings.Contains(msg.HTML, want) {
			t.Errorf("the HTML doesn't have the pill %s", want)
		}
	}
	// The items are a data table, and a failure's What is in danger.
	for _, want := range []string{
		`<th scope="col" align="left"`, `>When</th>`, `>Event</th>`, `mso-hide:all;">Events since the last digest</caption>`,
		`<strong class="lo-danger" style="color:#b91c1c;">Rotation failed</strong>`, "<strong>Rotated</strong>",
	} {
		if !strings.Contains(msg.HTML, want) {
			t.Errorf("the item table doesn't have %q", want)
		}
	}
	// The digest's settings are in the footer.
	if !strings.Contains(msg.HTML, `href="https://lookout.contoso.example/o/contoso/teams/1" style="color:#b43b0a;text-decoration:underline;">Change this digest’s settings</a>`) {
		t.Errorf("the footer doesn't link to the digest's settings:\n%s", msg.HTML)
	}
	if strings.Contains(msg.HTML, "Payroll <API>") || !strings.Contains(msg.HTML, "Payroll &lt;API&gt;") ||
		!strings.Contains(msg.HTML, "Pay&lt;ments&gt;") || !strings.Contains(msg.HTML, "&#34;payroll&#34; &amp; more") {
		t.Errorf("names and details aren't escaped in HTML:\n%s", msg.HTML)
	}
	if strings.Contains(msg.HTML, "javascript:") {
		t.Errorf("a javascript: link survived:\n%s", msg.HTML)
	}

	// An Organization digest names the Organization, not a Team, and
	// leaves its settings to the footer's Account page link.
	data.TeamName, data.Cadence = "", "daily"
	data.Since.Items[0].TeamName = "Payments"
	data.SettingsURL = sampleBaseURL + "/account"
	raw, err = json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	msg, err = render(KindOrganizationDigest, raw, "dana@fabrikam.example", Reason{}, sampleBaseURL, sampleNow)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Daily Organization digest for Contoso: 27 since the last digest, 0 coming up"; msg.Subject != want {
		t.Errorf("subject = %q, want %q", msg.Subject, want)
	}
	for _, want := range []string{"What happened across Contoso", "Daily digest · Contoso · times in America/New_York", "Payroll <API> (Payments Team)"} {
		if !strings.Contains(flatText(msg.Text), want) {
			t.Errorf("the text doesn't say %q:\n%s", want, msg.Text)
		}
	}
	if !strings.Contains(msg.HTML, `<span class="lo-fg2" style="color:#5c554e;">Payments Team</span>`) {
		t.Errorf("an item doesn't name its Team:\n%s", msg.HTML)
	}
	if strings.Contains(msg.HTML, "Change this digest’s settings") {
		t.Errorf("an Organization digest's footer links to its settings twice:\n%s", msg.HTML)
	}
}

// pillCell is a pill as a cell, as the pill-td partial draws it.
func pillCell(tone, bg, fg, text string) string {
	return `<td class="lo-pill-` + tone + `" style="background-color:` + bg + `;color:` + fg +
		`;border-radius:999px;padding:3px 9px;mso-padding-alt:3px 9px;font-size:11.5px;line-height:16px;mso-line-height-rule:exactly;font-weight:500;white-space:nowrap;" bgcolor="` +
		bg + `">` + text + `</td>`
}

// TestDigestSkippedHint: a digest that left out events it couldn't read
// says how many, and where to look only when it has a link its recipient
// can open: a Team digest the Team's Activity, an Organization digest the
// audit log.
func TestDigestSkippedHint(t *testing.T) {
	const activity = "https://lookout.contoso.example/o/contoso/teams/1?tab=activity"
	const auditLog = "https://lookout.contoso.example/o/contoso/audit"
	for _, c := range []struct {
		name       string
		kind       Kind
		team, url  string
		want, link string
	}{
		{"Team digest", KindTeamDigest, "Payments", activity, "Check the Payments Team’s Activity", activity},
		{"Organization admin", KindOrganizationDigest, "", auditLog, "Check the audit log", auditLog},
		{"Organization member", KindOrganizationDigest, "", "", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := emptyDigest()
			d.TeamName = c.team
			d.Since.Skipped, d.Since.SkippedURL = 2, c.url
			msg := renderSample(t, sample{"skipped", c.kind, d})
			wantMentions(t, msg, "Nothing to report.", "Lookout couldn’t read 2 more events, so they’re left out.")
			if c.link == "" {
				if strings.Contains(msg.Text, "Check") || strings.Contains(msg.HTML, "Check") {
					t.Errorf("a digest for someone who can open neither points somewhere:\n%s", msg.Text)
				}
				return
			}
			if !strings.Contains(msg.HTML, `href="`+htmlEscape(c.link)+`" style="color:#b43b0a;text-decoration:underline;">`+c.want+`</a>.`) {
				t.Errorf("the HTML doesn't link %q to %s", c.want, c.link)
			}
			if !strings.Contains(flatText(msg.Text), c.want+": "+c.link) {
				t.Errorf("the text doesn't say %q with the link:\n%s", c.want, msg.Text)
			}
		})
	}
}

// wantMentions checks that an email's text and HTML both say each of want.
func wantMentions(t *testing.T, m mail.Message, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(flatText(m.Text), w) || !strings.Contains(m.HTML, w) {
			t.Errorf("%q doesn't mention %q:\n%s", m.Subject, w, m.Text)
		}
	}
}

func htmlEscape(s string) string { return strings.ReplaceAll(s, "&", "&amp;") }

// TestDigestSeeAll: under a section's items, how many more there are, if
// any, then a link that names where it goes, since no page lists exactly
// the section's events.
func TestDigestSeeAll(t *testing.T) {
	for _, c := range []struct {
		s    DigestSection
		want string
	}{
		{DigestSection{Total: 2, ListURL: "https://x.example/l", ListLabel: "Open the master list"}, "Open the master list:\nhttps://x.example/l"},
		{DigestSection{Total: 28, More: 26, ListURL: "https://x.example/l", ListLabel: "Open the audit log"},
			"26 more aren’t listed here.\nOpen the audit log:\nhttps://x.example/l"},
		{DigestSection{Total: 2, ListURL: "https://x.example/l"}, "Open Lookout:\nhttps://x.example/l"},
		{DigestSection{Total: 26, More: 1}, "1 more isn’t listed here."},
		{DigestSection{Total: 27, More: 2}, "2 more aren’t listed here."},
		{DigestSection{Total: 2}, ""},
	} {
		c.s.Items = []DigestItem{{What: "Rotation", AppRegistrationName: "Payroll API"}}
		v, err := newDigestSection(c.s, digestClock{loc: time.UTC, year: 2026}, "h", "", "c", "Check the audit log")
		if err != nil {
			t.Fatal(err)
		}
		if v.SeeAllText != c.want {
			t.Errorf("%+v: %q, want %q", c.s, v.SeeAllText, c.want)
		}
	}
}

// TestDigestSubject: a digest whose only news is events it couldn't read
// says so, rather than "0 since the last digest, 0 coming up".
func TestDigestSubject(t *testing.T) {
	for skipped, want := range map[int]string{
		0: "Weekly Team digest for Payments: 0 since the last digest, 0 coming up",
		1: "Weekly Team digest for Payments: 1 event Lookout couldn’t read",
		3: "Weekly Team digest for Payments: 3 events Lookout couldn’t read",
	} {
		d := emptyDigest()
		d.Since.Skipped = skipped
		if got := renderSample(t, sample{"subject", KindTeamDigest, d}).Subject; got != want {
			t.Errorf("%d skipped: subject %q, want %q", skipped, got, want)
		}
	}
	d := sampleDigest()
	d.Since.Skipped = 2
	if got, want := renderSample(t, sample{"subject", KindTeamDigest, d}).Subject,
		"Weekly Team digest for Payments: 5 since the last digest, 2 coming up"; got != want {
		t.Errorf("subject %q, want %q", got, want)
	}
}

// TestOffScheduleDigest: a digest whose schedule is off, sent on demand,
// names no cadence and promises no next digest: its subject and eyebrow
// say no cadence, its lede says the schedule is off, and its "coming up"
// section is what's due in the next 7 days.
func TestOffScheduleDigest(t *testing.T) {
	for _, kind := range []Kind{KindTeamDigest, KindOrganizationDigest} {
		d := offScheduleDigest()
		want := "Team digest for Payments: 5 since the last digest, 2 coming up"
		if kind == KindOrganizationDigest {
			d.TeamName = ""
			want = "Organization digest for Contoso: 5 since the last digest, 2 coming up"
		}
		msg := renderSample(t, sample{"off", kind, d})
		if msg.Subject != want {
			t.Errorf("%s: subject %q, want %q", kind, msg.Subject, want)
		}
		text := flatText(msg.Text)
		for _, w := range []string{"Schedule off", "This digest’s schedule is off, so no digest is due next.",
			"what’s due in the next 7 days", "Due in the next 7 days", "Until Mon 23 Nov, 09:46 GMT"} {
			if !strings.Contains(text, w) || !strings.Contains(msg.HTML, w) {
				t.Errorf("%s doesn't say %q:\n%s", kind, w, text)
			}
		}
		for _, never := range []string{"Weekly", "Daily", "before the next digest", "Coming up before"} {
			if strings.Contains(text, never) || strings.Contains(msg.HTML, never) {
				t.Errorf("%s says %q", kind, never)
			}
		}
	}
}

// TestDigestClock: a digest's times are in its time zone, with the year
// only when it isn't the period's, and a period names its zone once, or
// each end's when the clocks changed in between.
func TestDigestClock(t *testing.T) {
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	c := digestClock{loc: london, year: 2026}
	for _, tc := range []struct{ got, want string }{
		{c.at(time.Date(2026, 11, 10, 9, 46, 0, 0, time.UTC), false), "Tue 10 Nov, 09:46"},
		{c.at(time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC), true), "Fri 1 Jan 2027, 09:00 GMT"},
		{c.period(time.Date(2026, 11, 9, 9, 46, 0, 0, time.UTC), time.Date(2026, 11, 16, 9, 46, 0, 0, time.UTC)), "Mon 9 Nov – Mon 16 Nov, 09:46 GMT"},
		{c.period(time.Date(2026, 11, 12, 14, 5, 0, 0, time.UTC), time.Date(2026, 11, 16, 9, 46, 0, 0, time.UTC)), "Thu 12 Nov, 14:05 – Mon 16 Nov, 09:46 GMT"},
		// British Summer Time ended on 25 Oct 2026.
		{c.period(time.Date(2026, 10, 19, 8, 0, 0, 0, time.UTC), time.Date(2026, 10, 26, 9, 0, 0, 0, time.UTC)), "Mon 19 Oct, 09:00 BST – Mon 26 Oct, 09:00 GMT"},
		{c.period(time.Date(2025, 12, 28, 9, 0, 0, 0, time.UTC), time.Date(2026, 1, 4, 9, 0, 0, 0, time.UTC)), "Sun 28 Dec 2025 – Sun 4 Jan, 09:00 GMT"},
	} {
		if tc.got != tc.want {
			t.Errorf("%q, want %q", tc.got, tc.want)
		}
	}
}

// TestFullDigestFits: a digest listing MaxDigestItems items in each
// section, each with a long detail, stays under 100 KB of HTML, so Gmail
// doesn't clip it (at 102 KB).
func TestFullDigestFits(t *testing.T) {
	d := sampleDigest()
	d.TeamName = ""
	for _, s := range []*DigestSection{&d.Since, &d.Upcoming} {
		s.Items = nil
		for i := range MaxDigestItems {
			s.Items = append(s.Items, digestItem("Rotation failed", at(-i, 0), fmt.Sprintf("Payroll API %02d with a long display name", i), "Payments",
				strings.Repeat("Rotation into the Key Vault secret payroll-client-secret failed. ", 5)))
		}
		s.Total, s.More, s.ListURL = 200, 200-MaxDigestItems, sampleTeamListURL
	}
	msg := renderSample(t, sample{"full_digest", KindOrganizationDigest, d})
	if n := len(msg.HTML); n >= 100*1024 {
		t.Errorf("a full digest's HTML is %d bytes, want under 100 KB", n)
	} else {
		t.Logf("a full digest's HTML is %d bytes", n)
	}
	// Ordinary names fit whole: every item is listed.
	if n := strings.Count(msg.HTML, "Rotation failed</strong>"); n != 2*MaxDigestItems {
		t.Errorf("listed %d items, want all %d", n, 2*MaxDigestItems)
	}
}

// TestHostileDigestFits: the worst a digest's values can be, names,
// Teams and details as long as anything allows and made of " and &, which
// HTML escapes to five times their length, still renders under the
// budget, so Gmail doesn't clip the footer. Long values are cut, with an
// ellipsis, in the HTML only, and the items that don't fit are counted as
// more.
func TestHostileDigestFits(t *testing.T) {
	hostile := func(n int) string { return strings.Repeat(`"&`, n/2) }
	d := sampleDigest()
	d.TeamName = ""
	for _, s := range []*DigestSection{&d.Since, &d.Upcoming} {
		s.Items = nil
		for i := range MaxDigestItems {
			s.Items = append(s.Items, DigestItem{
				What: "Deleted in Entra", At: at(-i, 0), AppRegistrationName: hostile(2000), TeamName: hostile(2000),
				Detail: hostile(20000), URL: sampleAppRegURL + "?" + hostile(100),
			})
		}
		s.Total, s.More = MaxDigestItems, 0
		s.ListURL = sampleTeamListURL
	}
	msg := renderSample(t, sample{"hostile_digest", KindOrganizationDigest, d})
	if n := len(msg.HTML); n > maxHTMLBytes {
		t.Errorf("a hostile digest's HTML is %d bytes, want at most %d", n, maxHTMLBytes)
	} else {
		t.Logf("a hostile digest's HTML is %d bytes", n)
	}
	// The footer survives, and what doesn't fit is counted.
	if !strings.Contains(msg.HTML, "Manage your notifications</a>") {
		t.Error("the footer is missing")
	}
	listed := strings.Count(msg.HTML, "Deleted in Entra</strong>")
	if listed == 0 || listed >= 2*MaxDigestItems {
		t.Fatalf("listed %d items, want some but not all %d", listed, 2*MaxDigestItems)
	}
	perSection := listed / 2
	more := fmt.Sprintf("%d more aren’t listed here.", MaxDigestItems-perSection)
	if strings.Count(msg.HTML, more) != 2 || strings.Count(msg.Text, more) != 2 {
		t.Errorf("each section doesn't say %q", more)
	}
	// Values are cut with an ellipsis: shorter in the HTML than in the
	// text part, which keeps them longer.
	escaped := strings.NewReplacer(`"`, "&#34;", "&", "&amp;")
	if !strings.Contains(msg.HTML, ">"+escaped.Replace(truncate(hostile(2000), maxItemName))+"</a>") ||
		strings.Contains(msg.HTML, strings.Repeat("&#34;&amp;", maxItemDetail/2)) {
		t.Error("the HTML doesn't cut long values")
	}
	if !strings.Contains(msg.Text, truncate(hostile(2000), maxItemTextName)) || strings.Contains(msg.Text, hostile(maxItemTextDetail+2)) {
		t.Error("the text part doesn't keep longer values, cut where they run away")
	}
}
