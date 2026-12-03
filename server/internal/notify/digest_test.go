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
// each shows what needs attention, a line each, then its period and times
// in its time zone, and the counts of each section as pills that link to
// what they count, a link to see all of it, "Nothing to report." for an
// empty section, and escapes what Entra or people chose in HTML. It lists
// no event on its own.
func TestDigestTemplates(t *testing.T) {
	end := time.Date(2026, 11, 16, 13, 0, 0, 0, time.UTC)
	const activity = "https://lookout.contoso.example/o/contoso/teams/1?tab=activity"
	const expired = "https://lookout.contoso.example/o/contoso/app-registrations?teamId=1&hasExpiredUnmanagedClientSecrets=true"
	data := DigestData{
		OrganizationName: "Contoso", TeamName: "Pay<ments>", Cadence: "weekly", TimeZone: "America/New_York",
		PeriodStart: end.Add(-7 * 24 * time.Hour), PeriodEnd: end, NextDigestAt: end.Add(7 * 24 * time.Hour),
		Attention: &DigestAttention{Items: []DigestAttentionItem{{
			What: "Rotation failing", Name: "Payroll <API>", Detail: `Key Vault secret "payroll" & more`,
			At: end.Add(-26 * time.Hour), AtIs: AttentionSince, URL: "javascript:alert(1)", Danger: true,
		}, {
			What: "Client secret expiring", Name: "Ledger Export", Detail: "ledger-2026, unmanaged",
			At: end.Add(48 * time.Hour), AtIs: AttentionExpires,
		}}},
		Since: DigestSection{
			Total: 27, ListURL: activity, ListLabel: "See the Pay<ments> Team’s Activity",
			Counts: []DigestCount{
				{Label: "Rotations", Count: 25, URL: activity},
				{Label: "Expired client secrets", Count: 1, URL: expired},
				{Label: "Something new", Count: 1},
			},
			Skipped: 2,
		},
		Upcoming:    DigestSection{Counts: []DigestCount{}},
		SettingsURL: "https://lookout.contoso.example/o/contoso/teams/1",
	}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := render(KindTeamDigest, raw, "blake@contoso.example", Reason{}, sendContext{}, sampleNow)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Weekly Team digest for Pay<ments>: 2 need attention"; msg.Subject != want {
		t.Errorf("subject = %q, want %q", msg.Subject, want)
	}
	for _, want := range []string{
		"Weekly digest", "Team · times in America/New_York", "Mon 9 Nov – Mon 16 Nov, 08:00 EST", "Until Mon 23 Nov, 08:00 EST",
		"Needs attention", "Since Sun 15 Nov", "Rotation failing", "Expires Wed 18 Nov", "Client secret expiring", "Ledger Export",
		"ledger-2026, unmanaged", "Rotations 25", "Expired client secrets 1", "Something new 1", "Nothing to report.",
		"read 2 more events, so they’re left out", "Since the last digest", "Coming up before the next digest",
	} {
		if !strings.Contains(flatText(msg.Text), want) || !strings.Contains(msg.HTML, strings.ReplaceAll(want, "<", "&lt;")) {
			t.Errorf("the digest doesn't say %q:\n%s", want, msg.Text)
		}
	}
	// No lede lists the sections under it: Needs attention comes next.
	for _, never := range []string{"What needs attention in", "what happened to them"} {
		if strings.Contains(msg.Text, never) || strings.Contains(msg.HTML, never) {
			t.Errorf("the digest still has a lede that lists its sections, %q", never)
		}
	}
	// Needs attention comes first.
	if a, s := strings.Index(msg.Text, "Needs attention"), strings.Index(msg.Text, "Since the last digest"); a < 0 || a > s {
		t.Errorf("Needs attention isn't first:\n%s", msg.Text)
	}
	// Each count is a pill of its label's tone, a link to what it counts
	// where it has one; a label without a tone is neutral.
	for _, want := range []string{
		linkedPillCell("success", lightHex("success-soft"), lightHex("success-soft-fg"), "Rotations 25", activity),
		linkedPillCell("danger", lightHex("danger-soft"), lightHex("danger-soft-fg"), "Expired client secrets 1", expired),
		pillCell("neutral", lightHex("neutral-soft"), lightHex("neutral-soft-fg"), "Something new 1"),
		pillCell("neutral", lightHex("neutral-soft"), lightHex("neutral-soft-fg"), "Weekly digest"),
	} {
		if !strings.Contains(msg.HTML, want) {
			t.Errorf("the HTML doesn't have the pill %s", want)
		}
	}
	// The text part has the counts on one line, then a labelled link only
	// for a count that links elsewhere than the section's link to see
	// everything, so it doesn't repeat that one URL for every count.
	for _, want := range []string{"\nRotations 25 · Expired client secrets 1 · Something new 1\n", "\nExpired client secrets:\n" + expired + "\n"} {
		if !strings.Contains(msg.Text, want) {
			t.Errorf("the text doesn't have %q:\n%s", want, msg.Text)
		}
	}
	if n := strings.Count(msg.Text, activity); n != 1 {
		t.Errorf("the text has the Team's Activity link %d times, want once:\n%s", n, msg.Text)
	}
	// Then one link to see everything, naming where it goes.
	if !strings.Contains(msg.HTML, `<a class="lo-link" href="`+activity+`" style="color:`+lightHex("link")+`;text-decoration:underline;">See the Pay&lt;ments&gt; Team’s Activity</a>.`) ||
		!strings.Contains(msg.Text, "See the Pay<ments> Team’s Activity:\n"+activity) {
		t.Errorf("no link to see everything:\n%s", msg.Text)
	}
	// What needs attention is a data table, and a failure is in danger.
	for _, want := range []string{
		`mso-hide:all;">What needs attention</caption>`,
		`<strong class="lo-danger" style="color:` + lightHex("danger") + `;">Rotation failing</strong>`, "<strong>Client secret expiring</strong>",
	} {
		if !strings.Contains(msg.HTML, want) {
			t.Errorf("Needs attention doesn't have %q", want)
		}
	}
	// The digest's settings are in the footer.
	if !strings.Contains(msg.HTML, `href="https://lookout.contoso.example/o/contoso/teams/1" style="color:`+lightHex("link")+`;text-decoration:underline;">Change this digest’s settings</a>`) {
		t.Errorf("the footer doesn't link to the digest's settings:\n%s", msg.HTML)
	}
	if strings.Contains(msg.HTML, "Payroll <API>") || !strings.Contains(msg.HTML, "Payroll &lt;API&gt;") ||
		!strings.Contains(msg.HTML, "Pay&lt;ments&gt;") || !strings.Contains(msg.HTML, "&#34;payroll&#34; &amp; more") {
		t.Errorf("names and details aren't escaped in HTML:\n%s", msg.HTML)
	}
	if strings.Contains(msg.HTML, "javascript:") {
		t.Errorf("a javascript: link survived:\n%s", msg.HTML)
	}

	// An Organization digest names the Organization, not a Team, each
	// line's Team, and leaves its settings to the footer's link to the
	// Organization's Notifications page.
	data.TeamName, data.Cadence = "", "daily"
	data.Attention.Items[0].TeamName = "Payments"
	data.SettingsURL = sampleBaseURL + sampleManagePath
	raw, err = json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	msg, err = render(KindOrganizationDigest, raw, "dana@fabrikam.example", Reason{}, sampleContext, sampleNow)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Daily Organization digest for Contoso: 2 need attention"; msg.Subject != want {
		t.Errorf("subject = %q, want %q", msg.Subject, want)
	}
	for _, want := range []string{"Organization digest for Contoso", "Daily digest · Contoso · times in America/New_York", "Payroll <API> (Payments Team)"} {
		if !strings.Contains(flatText(msg.Text), want) {
			t.Errorf("the text doesn't say %q:\n%s", want, msg.Text)
		}
	}
	if !strings.Contains(msg.HTML, `<span class="lo-fg2" style="color:`+lightHex("fg-2")+`;">Payments Team</span>`) {
		t.Errorf("a line doesn't name its Team:\n%s", msg.HTML)
	}
	if strings.Contains(msg.HTML, "Change this digest’s settings") {
		t.Errorf("an Organization digest's footer links to its settings twice:\n%s", msg.HTML)
	}
}

// pillCell is a pill as a cell, as the pill-td partial draws it.
func pillCell(tone, bg, fg, text string) string {
	return pillTD(tone, bg) + text + `</td>`
}

// linkedPillCell is a pill as a cell whose text links to url, in the
// pill's own colour.
func linkedPillCell(tone, bg, fg, text, url string) string {
	return pillTD(tone, bg) + `<a class="lo-pill-` + tone + `" href="` + htmlEscape(url) + `" style="color:` + fg + `;text-decoration:underline;">` + text + `</a></td>`
}

func pillTD(tone, bg string) string {
	fg := map[string]string{"success": lightHex("success-soft-fg"), "danger": lightHex("danger-soft-fg"), "neutral": lightHex("neutral-soft-fg")}[tone]
	return `<td class="lo-pill-` + tone + `" style="background-color:` + bg + `;color:` + fg +
		`;border-radius:999px;padding:3px 9px;mso-padding-alt:3px 9px;font-size:11.5px;line-height:16px;mso-line-height-rule:exactly;font-weight:500;white-space:nowrap;" bgcolor="` +
		bg + `">`
}

// TestDigestAttention: Needs attention lists what it has, a line each,
// then how many more there are, linking to them; says in one line when
// nothing needs attention; and is left out of a digest recorded before
// digests had it.
func TestDigestAttention(t *testing.T) {
	busy := renderSample(t, sample{"busy", KindTeamDigest, busyDigest()})
	wantMentions(t, busy, "Broken binding", "Orphaned client secret", "Expired Fri 13 Nov", "And 3 more.", "Open the Payments Team’s app registrations")
	if n := strings.Count(busy.HTML, `class="lo-when`); n != MaxAttentionItems {
		t.Errorf("listed %d lines, want %d", n, MaxAttentionItems)
	}
	if !strings.Contains(busy.Text, "And 3 more. Open the Payments Team’s app registrations:\n"+sampleTeamListURL+"&sort=nextExpiry") {
		t.Errorf("the text doesn't link the rest:\n%s", busy.Text)
	}
	if !strings.HasPrefix(htmlPreheader(t, busy.HTML), "Needs attention: 8. Since the last digest: Rotations 480") {
		t.Errorf("preheader %q", htmlPreheader(t, busy.HTML))
	}

	// When the rest include connection problems as well as app
	// registrations, it links to both.
	org := organizationDigest()
	org.Attention.More, org.Attention.MoreURL, org.Attention.MoreLabel = 4, sampleMasterListURL+"?sort=nextExpiry", "Open the master list"
	org.Attention.AlsoURL, org.Attention.AlsoLabel = sampleBaseURL+"/o/contoso/entra-tenants", "the Entra tenants page, for connection problems"
	both := renderSample(t, sample{"both", KindOrganizationDigest, org})
	if !strings.Contains(both.HTML, `And 4 more. <a class="lo-link" href="`+htmlEscape(org.Attention.MoreURL)+`" style="color:`+lightHex("link")+`;text-decoration:underline;">Open the master list</a>, and <a class="lo-link" href="`+
		org.Attention.AlsoURL+`" style="color:`+lightHex("link")+`;text-decoration:underline;">the Entra tenants page, for connection problems</a>.`) ||
		!strings.Contains(both.Text, "And 4 more. Open the master list:\n"+org.Attention.MoreURL+"\nAnd the Entra tenants page, for connection problems:\n"+org.Attention.AlsoURL) {
		t.Errorf("the rest don't link to both places:\n%s", both.Text)
	}

	clear := renderSample(t, sample{"clear", KindTeamDigest, allClearDigest()})
	wantMentions(t, clear, "Needs attention", "Nothing needs attention.")
	if strings.Contains(clear.HTML, `class="lo-when`) || strings.Contains(clear.Text, "more.") {
		t.Errorf("an all-clear digest lists something:\n%s", clear.Text)
	}

	old := sampleDigest()
	old.Attention = nil
	before := renderSample(t, sample{"old", KindTeamDigest, old})
	if strings.Contains(before.Text, "Needs attention") || strings.Contains(before.HTML, "Needs attention") {
		t.Errorf("a digest recorded before Needs attention shows it:\n%s", before.Text)
	}
}

// TestDigestAsOf: a digest says when it was built, under its title, in its
// own time zone, as its other times are, in the HTML and the text; one
// recorded before digests said (no builtAt) renders without the line.
func TestDigestAsOf(t *testing.T) {
	line := `<p class="lo-fg3" style="margin:0 0 8px;font-size:13px;line-height:18px;color:` + lightHex("fg-3") + `;">As of Mon 16 Nov, 09:48 GMT</p>`
	team := renderSample(t, sample{"team", KindTeamDigest, sampleDigest()})
	if !strings.Contains(team.HTML, "Team digest for Payments</h1>\n"+line+"\n") {
		t.Errorf("the HTML doesn't say it's as of when it was built, under its title:\n%s", team.HTML)
	}
	if !strings.Contains(team.Text, "Weekly digest · Payments Team · times in Europe/London\nAs of Mon 16 Nov, 09:48 GMT\n\n") {
		t.Errorf("the text doesn't say it's as of when it was built:\n%s", team.Text)
	}
	org := renderSample(t, sample{"org", KindOrganizationDigest, organizationDigest()})
	wantMentions(t, org, "As of Mon 16 Nov, 04:48 EST")

	// Built in another year than its period ends in, it says the year.
	late := sampleDigest()
	late.BuiltAt = new(time.Date(2027, 1, 1, 0, 5, 0, 0, time.UTC))
	wantMentions(t, renderSample(t, sample{"late", KindTeamDigest, late}), "As of Fri 1 Jan 2027, 00:05 GMT")

	// An event recorded before digests had builtAt.
	raw, err := json.Marshal(sampleDigest())
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["builtAt"]; !ok {
		t.Fatalf("the sample has no builtAt: %s", raw)
	}
	delete(fields, "builtAt")
	if raw, err = json.Marshal(fields); err != nil {
		t.Fatal(err)
	}
	old, err := render(KindTeamDigest, raw, "blake@contoso.example", Reason{}, sendContext{}, sampleNow)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(old.HTML, "As of") || strings.Contains(old.Text, "As of") {
		t.Errorf("a digest recorded before builtAt says when it was built:\n%s", old.Text)
	}
	wantMentions(t, old, "Team digest for Payments", "Needs attention")
}

// htmlPreheader is the HTML's hidden preview line.
func htmlPreheader(t *testing.T, h string) string {
	t.Helper()
	for _, s := range []string{"Needs attention:", "Nothing needs attention.", "Since the last digest:"} {
		if i := strings.Index(h, s); i >= 0 {
			end := strings.Index(h[i:], "<")
			return h[i : i+end]
		}
	}
	return ""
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
			if !strings.Contains(msg.HTML, `href="`+htmlEscape(c.link)+`" style="color:`+lightHex("link")+`;text-decoration:underline;">`+c.want+`</a>.`) {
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

// TestDigestSeeAll: under a section's counts, one link that names where it
// goes, or Open Lookout without a name, and none without a URL or anything
// to report.
func TestDigestSeeAll(t *testing.T) {
	for _, c := range []struct {
		s    DigestSection
		want string
	}{
		{DigestSection{Total: 2, ListURL: "https://x.example/l", ListLabel: "Open the master list"}, "Open the master list:\nhttps://x.example/l"},
		{DigestSection{Total: 28, ListURL: "https://x.example/l", ListLabel: "See the audit log"}, "See the audit log:\nhttps://x.example/l"},
		{DigestSection{Total: 2, ListURL: "https://x.example/l"}, "Open Lookout:\nhttps://x.example/l"},
		{DigestSection{Total: 2}, ""},
		{DigestSection{ListURL: "https://x.example/l"}, ""},
	} {
		v, err := newDigestSection(c.s, "h", "", "Check the audit log")
		if err != nil {
			t.Fatal(err)
		}
		if v.SeeAllText != c.want {
			t.Errorf("%+v: %q, want %q", c.s, v.SeeAllText, c.want)
		}
	}
}

// TestDigestSubject: a digest's subject says how many things need
// attention, the one count a reader acts on; the other counts are in the
// preheader. One whose only news is events it couldn't read says so,
// rather than that nothing needs attention, and one recorded before
// digests had Needs attention keeps the counts it had.
func TestDigestSubject(t *testing.T) {
	for skipped, want := range map[int]string{
		0: "Weekly Team digest for Payments: nothing needs attention",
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
	msg := renderSample(t, sample{"subject", KindTeamDigest, d})
	if got, want := msg.Subject, "Weekly Team digest for Payments: 2 need attention"; got != want {
		t.Errorf("subject %q, want %q", got, want)
	}
	for _, want := range []string{"Since the last digest: Rotations 3", "Coming up: Scheduled rotations 1"} {
		if !strings.Contains(msg.HTML, want) {
			t.Errorf("the preheader doesn't say %q", want)
		}
	}
	d.Attention.Items = d.Attention.Items[:1]
	if got, want := renderSample(t, sample{"subject", KindTeamDigest, d}).Subject, "Weekly Team digest for Payments: 1 needs attention"; got != want {
		t.Errorf("subject %q, want %q", got, want)
	}
	// Some aren't listed, and count all the same.
	d.Attention.More = 6
	if got, want := renderSample(t, sample{"subject", KindTeamDigest, d}).Subject, "Weekly Team digest for Payments: 7 need attention"; got != want {
		t.Errorf("subject %q, want %q", got, want)
	}
	// Nothing needs attention, though things happened.
	d.Attention = &DigestAttention{Items: []DigestAttentionItem{}}
	if got, want := renderSample(t, sample{"subject", KindTeamDigest, d}).Subject, "Weekly Team digest for Payments: nothing needs attention"; got != want {
		t.Errorf("subject %q, want %q", got, want)
	}
	d.Attention = nil
	if got, want := renderSample(t, sample{"subject", KindTeamDigest, d}).Subject, "Weekly Team digest for Payments: 5 since the last digest, 2 coming up"; got != want {
		t.Errorf("recorded before Needs attention: subject %q, want %q", got, want)
	}
}

// TestMonthlyDigest: a monthly digest names its cadence in its subject
// and its eyebrow, as a daily or weekly one does, and its period is the
// month since the last one.
func TestMonthlyDigest(t *testing.T) {
	msg := renderSample(t, sample{"monthly", KindTeamDigest, monthlyDigest()})
	if got, want := msg.Subject, "Monthly Team digest for Payments: 2 need attention"; got != want {
		t.Errorf("subject %q, want %q", got, want)
	}
	for _, want := range []string{"Monthly digest · Payments Team · times in Europe/London", "Fri 16 Oct, 09:46 BST – Mon 16 Nov, 09:46 GMT", "Until Wed 16 Dec, 09:46 GMT"} {
		if !strings.Contains(flatText(msg.Text), want) {
			t.Errorf("the text part doesn't say %q:\n%s", want, msg.Text)
		}
	}
	for _, never := range []string{"Weekly", "Daily"} {
		if strings.Contains(msg.HTML, never) || strings.Contains(msg.Text, never) {
			t.Errorf("a monthly digest says %q", never)
		}
	}
}

// TestOffScheduleDigest: a digest whose schedule is off, sent on demand,
// names no cadence and promises no next digest: its subject and eyebrow
// say no cadence, a line under its title says the schedule is off, and its "coming up"
// section is what's due in the next 7 days.
func TestOffScheduleDigest(t *testing.T) {
	for _, kind := range []Kind{KindTeamDigest, KindOrganizationDigest} {
		d := offScheduleDigest()
		want := "Team digest for Payments: 2 need attention"
		if kind == KindOrganizationDigest {
			d.TeamName = ""
			want = "Organization digest for Contoso: 2 need attention"
		}
		msg := renderSample(t, sample{"off", kind, d})
		if msg.Subject != want {
			t.Errorf("%s: subject %q, want %q", kind, msg.Subject, want)
		}
		text := flatText(msg.Text)
		for _, w := range []string{"Schedule off", "This digest’s schedule is off, so no digest is due next.",
			"Due in the next 7 days", "Until Mon 23 Nov, 09:46 GMT"} {
			if !strings.Contains(text, w) || !strings.Contains(msg.HTML, w) {
				t.Errorf("%s doesn't say %q:\n%s", kind, w, text)
			}
		}
		if !strings.Contains(msg.HTML, `color:`+lightHex("fg-3")+`;">This digest’s schedule is off, so no digest is due next.</p>`) {
			t.Errorf("%s doesn't say its schedule is off in a muted line", kind)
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

// TestFullDigestFits: a digest at its largest, MaxAttentionItems lines
// with long names and details and every count there is, stays under 100 KB
// of HTML, so Gmail doesn't clip it (at 102 KB), and is about the size of
// a quiet one: it never grows with how much happened.
func TestFullDigestFits(t *testing.T) {
	d := busyDigest()
	d.TeamName = ""
	for i := range d.Attention.Items {
		it := &d.Attention.Items[i]
		it.Name = fmt.Sprintf("Payroll API %02d with a long display name", i)
		it.TeamName = "Payments"
		it.Detail = strings.Repeat("Key Vault secret payroll-client-secret ", 5)
	}
	d.Since.Total, d.Upcoming.Total = 100000, 50000
	for i := range d.Since.Counts {
		d.Since.Counts[i].Count = 10000 + i
	}
	msg := renderSample(t, sample{"full_digest", KindOrganizationDigest, d})
	if n := len(msg.HTML); n >= 100*1024 {
		t.Errorf("a full digest's HTML is %d bytes, want under 100 KB", n)
	} else {
		t.Logf("a full digest's HTML is %d bytes", n)
	}
	// Ordinary names fit whole: every line is listed.
	if n := strings.Count(msg.HTML, `class="lo-when`); n != MaxAttentionItems {
		t.Errorf("listed %d lines, want all %d", n, MaxAttentionItems)
	}
	quiet := renderSample(t, sample{"quiet", KindOrganizationDigest, organizationDigest()})
	if big, small := len(msg.HTML), len(quiet.HTML); big > 2*small {
		t.Errorf("the busiest digest is %d bytes, more than twice a quiet one's %d", big, small)
	}
}

// TestHostileDigestFits: the worst Needs attention's values can be,
// names, Teams and details as long as anything allows and made of " and &,
// which HTML escapes to five times their length, and links as long as
// can be, still renders under the budget, so Gmail doesn't clip the
// footer. Long values are cut, with an ellipsis, in the HTML only, and the
// lines that don't fit are counted as more.
func TestHostileDigestFits(t *testing.T) {
	hostile := func(n int) string { return strings.Repeat(`"&`, n/2) }
	d := sampleDigest()
	d.TeamName = ""
	d.Attention = &DigestAttention{MoreURL: sampleTeamListURL, MoreLabel: "Open the master list"}
	for i := range MaxAttentionItems {
		d.Attention.Items = append(d.Attention.Items, DigestAttentionItem{
			What: "Deleted in Entra", At: at(-i, 0), AtIs: AttentionSince, Name: hostile(2000), TeamName: hostile(2000),
			Detail: hostile(20000), URL: sampleAppRegURL + "?" + strings.Repeat("a&", 6000),
		})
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
	if listed == 0 || listed >= MaxAttentionItems {
		t.Fatalf("listed %d lines, want some but not all %d", listed, MaxAttentionItems)
	}
	more := fmt.Sprintf("And %d more.", MaxAttentionItems-listed)
	if !strings.Contains(msg.HTML, more) || !strings.Contains(msg.Text, more) {
		t.Errorf("Needs attention doesn't say %q", more)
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
