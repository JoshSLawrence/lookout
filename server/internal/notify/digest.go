package notify

import (
	"cmp"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	// The IANA time zone database, built in, so digests render in their
	// time zone whatever the host or image provides.
	_ "time/tzdata"
)

// DigestData is what a Team digest or an Organization digest says. Package
// digest builds it when the digest is due. It names client secrets by
// display name and key ID only; their values never reach an event.
type DigestData struct {
	OrganizationName string `json:"organizationName"`
	// TeamName is the Team's, for a Team digest, and empty for an
	// Organization digest.
	TeamName string `json:"teamName,omitempty"`
	// Cadence is daily or weekly, or off for a digest whose schedule is
	// off that someone sent on demand: then no digest is due next, and
	// NextDigestAt is only where Upcoming stops, OffScheduleHorizon on.
	Cadence string `json:"cadence"`
	// TimeZone is the IANA time zone the digest's times are shown in.
	TimeZone string `json:"timeZone"`
	// PeriodStart and PeriodEnd bound what Since covers: from the last
	// digest, or when the digest was enabled, until this one was due.
	PeriodStart time.Time `json:"periodStart"`
	PeriodEnd   time.Time `json:"periodEnd"`
	// NextDigestAt is when the next digest is due, which Upcoming runs to.
	NextDigestAt time.Time `json:"nextDigestAt"`
	// Since is what happened in the period.
	Since DigestSection `json:"since"`
	// Upcoming is what's due before the next digest.
	Upcoming DigestSection `json:"upcoming"`
	// SettingsURL is where the digest's settings are changed.
	SettingsURL string `json:"settingsUrl,omitempty"`
	// OnDemand is set when someone sent the digest on demand, rather than
	// on its schedule.
	OnDemand *DigestOnDemand `json:"onDemand,omitempty"`
}

// DigestOnDemand is who sent a digest on demand, and to whom.
type DigestOnDemand struct {
	// SentBy is the display name of the Account that sent it.
	SentBy string `json:"sentBy"`
	// To is DigestToRecipients or DigestToSelf.
	To string `json:"to"`
}

// Who a digest sent on demand goes to: everyone its scheduled one goes to,
// or only the person who sent it.
const (
	DigestToRecipients = "recipients"
	DigestToSelf       = "self"
)

// DigestSection is one section of a digest: how many things of each kind,
// and up to MaxDigestItems of them.
type DigestSection struct {
	Total  int           `json:"total"`
	Counts []DigestCount `json:"counts"`
	Items  []DigestItem  `json:"items"`
	// More is how many the section has beyond Items.
	More int `json:"more"`
	// Skipped is how many events the section leaves out because Lookout
	// couldn't read them.
	Skipped int `json:"skipped,omitempty"`
	// SkippedURL, if set, is where the recipients can see what happened
	// instead: the Team's Activity, in a Team digest, whose recipients are
	// all its Team members, or the audit log, in an Organization admin's
	// Organization digest. It's empty for anyone who can't open either, and
	// then the digest doesn't point anywhere.
	SkippedURL string `json:"skippedUrl,omitempty"`
	// ListURL is where in Lookout to look further: the master list,
	// filtered as closely as it fits what the section covers, or a page
	// ListLabel names.
	ListURL string `json:"listUrl,omitempty"`
	// ListLabel is the link to ListURL, naming where it goes, such as
	// "Open the master list". Empty means "Open Lookout".
	ListLabel string `json:"listLabel,omitempty"`
}

// OffScheduleHorizon is how far ahead the "coming up" section of a digest
// whose schedule is off looks, when someone sends it on demand.
const OffScheduleHorizon = 7 * 24 * time.Hour

// MaxDigestItems is how many items each section of a digest lists.
const MaxDigestItems = 25

// DigestCount is how many things of one kind a digest section has, such as
// "Rotations: 3".
type DigestCount struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// DigestItem is one thing a digest lists.
type DigestItem struct {
	// What is the kind of thing, such as "Rotated" or "Cleanup".
	What string `json:"what"`
	// At is when it happened, or is due.
	At                  time.Time `json:"at"`
	AppRegistrationName string    `json:"appRegistrationName"`
	TeamName            string    `json:"teamName,omitempty"`
	// Detail says what happened, or will, in a sentence.
	Detail string `json:"detail"`
	// URL is the app registration's page.
	URL string `json:"url,omitempty"`
}

// The tones of a digest section's count pills, by DigestCount.Label
// (docs/design/email.md §3.6): what Lookout did in success, failures and
// expired client secrets in danger, what needs attention in warning, and
// scheduled rotations in info. A label not here is neutral.
var digestCountTones = map[string]string{
	"Rotations":                         "success",
	"Cleanups":                          "neutral",
	"Rotation failures":                 "danger",
	"Expired client secrets":            "danger",
	"Broken bindings":                   "danger",
	"Deleted in Entra":                  "warning",
	"Scheduled rotations":               "info",
	"Unmanaged client secrets expiring": "warning",
	// Left in Entra, awaiting someone's deletion, as superseded client
	// secrets awaiting cleanup are amber; deleted ones are a cleanup.
	"Orphaned client secrets found":   "warning",
	"Orphaned client secrets deleted": "neutral",
}

// DigestCountTone is the tone of the count pill labelled label, and
// whether the label has a tone of its own rather than the neutral default.
func DigestCountTone(label string) (string, bool) {
	tone, ok := digestCountTones[label]
	if !ok {
		return "neutral", false
	}
	return tone, true
}

// digestDangerWhats are the kinds of digest item that are failures, whose
// What shows in danger.
var digestDangerWhats = map[string]bool{"Rotation failed": true, "Broken binding": true}

// digestView is what a digest's templates show: its data, laid out.
type digestView struct {
	// Eyebrow is the cadence's pill and Context.
	Eyebrow eyebrowView
	// Cadence is "Weekly digest" or "Daily digest", and Context what the
	// digest covers and the time zone of its times.
	Cadence, Context string
	Title, Lede      string
	// Preheader is the inbox preview: each section's counts.
	Preheader string
	Sections  []digestSectionView
}

// digestSectionView is one section of a digest, laid out.
type digestSectionView struct {
	// Heading is the section's h2, and Aside its period, on the heading's
	// right.
	Heading, Aside string
	// Any is whether the section has anything to report.
	Any bool
	// Pills are its counts, and Counts the same as text.
	Pills  []pillView
	Counts string
	// Table lists its items, if it has any, cut to fit; TextRows are the
	// same items for the text part, cut only if they run away.
	Table    *itemTableView
	TextRows []itemRow
	// SeeAll says how many more there are and links to ListURL;
	// SeeAllText says the same, with the URL, in the text part.
	SeeAll     richText
	SeeAllText string
	// Skipped says how many events Lookout couldn't read, if any, and
	// where to look instead, if the recipient can; SkippedText says the
	// same, with the URL, in the text part.
	Skipped     richText
	SkippedText string
}

// listed implements itemLimiter: the most items a section lists.
func (d DigestData) listed() int {
	return max(len(d.Since.Items), len(d.Upcoming.Items))
}

// withItems implements itemLimiter: a copy whose sections list at most n
// items each, counting the rest in More.
func (d DigestData) withItems(n int) any {
	for _, s := range []*DigestSection{&d.Since, &d.Upcoming} {
		if len(s.Items) > n {
			s.More += len(s.Items) - n
			s.Items = s.Items[:n]
		}
	}
	return &d
}

// footerLink is a Team digest's settings, which the footer links to. An
// Organization digest's are on the Account page, which the footer links to
// already.
func (d DigestData) footerLink() buttonView {
	if d.TeamName == "" || d.SettingsURL == "" {
		return buttonView{}
	}
	return buttonView{Label: "Change this digest’s settings", URL: d.SettingsURL}
}

// reason implements reasoner: the footer of a digest sent on demand says
// so, and by whom. Sent only to its sender, it says only that they sent
// it; sent to its recipients, it adds who sent it to why they're one.
func (d DigestData) reason(base reasonView) reasonView {
	switch {
	case d.OnDemand == nil:
		return base
	case d.OnDemand.To == DigestToSelf:
		return reasonView{Because: "because you sent this digest to yourself on demand"}
	case base.Because == "":
		return reasonView{Because: fmt.Sprintf("because %s sent this digest on demand", d.OnDemand.SentBy)}
	}
	base.Because += fmt.Sprintf(", and %s sent this digest on demand", d.OnDemand.SentBy)
	return base
}

// newDigestView lays out a digest: an eyebrow with its cadence, what it
// covers and its time zone; then each section, with its period, its counts
// as pills, its items in a table and a link to the rest.
func newDigestView(d DigestData) (digestView, error) {
	loc, err := time.LoadLocation(d.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	clock := digestClock{loc: loc, year: d.PeriodEnd.In(loc).Year()}

	off := d.Cadence == "off"
	v := digestView{Cadence: "Weekly digest"}
	switch d.Cadence {
	case "daily":
		v.Cadence = "Daily digest"
	case "off":
		// No schedule, so no cadence to name.
		v.Cadence = "Schedule off"
	}
	if d.TeamName != "" {
		v.Context = d.TeamName + " Team · times in " + d.TimeZone
		v.Title = "Team digest for " + d.TeamName
		v.Lede = fmt.Sprintf("What happened to the %s Team’s claimed app registrations in %s, and what’s due before the next digest.",
			d.TeamName, d.OrganizationName)
	} else {
		v.Context = d.OrganizationName + " · times in " + d.TimeZone
		v.Title = "Organization digest for " + d.OrganizationName
		v.Lede = fmt.Sprintf("What happened across %s, and what’s due before the next digest.", d.OrganizationName)
	}
	upcomingHeading, upcomingCaption := "Coming up before the next digest", "Due before the next digest"
	if off {
		days := int(OffScheduleHorizon.Hours() / 24)
		upcomingHeading = fmt.Sprintf("Due in the next %d days", days)
		upcomingCaption = upcomingHeading
		v.Lede = strings.Replace(v.Lede, "what’s due before the next digest", fmt.Sprintf("what’s due in the next %d days", days), 1) +
			" This digest’s schedule is off, so no digest is due next."
	}
	p, err := newPill("neutral", v.Cadence)
	if err != nil {
		return digestView{}, err
	}
	v.Eyebrow = newEyebrow(p, v.Context)

	// Where to see events a digest couldn't read: a Team's Activity, or
	// the audit log.
	look := "Check the audit log"
	if d.TeamName != "" {
		look = "Check the " + d.TeamName + " Team’s Activity"
	}
	since, err := newDigestSection(d.Since, clock, "Since the last digest", clock.period(d.PeriodStart, d.PeriodEnd),
		"Events since the last digest", look)
	if err != nil {
		return digestView{}, err
	}
	upcoming, err := newDigestSection(d.Upcoming, clock, upcomingHeading, "Until "+clock.at(d.NextDigestAt, true),
		upcomingCaption, look)
	if err != nil {
		return digestView{}, err
	}
	v.Sections = []digestSectionView{since, upcoming}
	v.Preheader = "Since the last digest: " + cmp.Or(since.Counts, "nothing to report") + ". Coming up: " + cmp.Or(upcoming.Counts, "nothing") + "."
	return v, nil
}

// The lengths, in characters, at which a digest item's values are cut
// with an ellipsis: in the HTML, so that a digest of long names stays
// within Gmail's limit, and in the text part, which only a runaway value
// reaches.
const (
	maxItemName        = 120
	maxItemContext     = 80
	maxItemDetail      = 400
	maxItemTextName    = 500
	maxItemTextContext = 300
	maxItemTextDetail  = 2000
)

// truncate cuts s to at most n characters, ending in an ellipsis if it
// cut anything.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// newDigestSection lays out the section s under heading, with aside on its
// right. Its table has caption. look is the text of the link to
// s.SkippedURL.
func newDigestSection(s DigestSection, clock digestClock, heading, aside, caption, look string) (digestSectionView, error) {
	v := digestSectionView{
		Heading: heading, Aside: aside,
		Any: s.Total > 0 || len(s.Items) > 0,
	}
	var counts []string
	for _, c := range s.Counts {
		tone, _ := DigestCountTone(c.Label)
		text := fmt.Sprintf("%s %d", c.Label, c.Count)
		p, err := newPill(tone, text)
		if err != nil {
			return digestSectionView{}, err
		}
		v.Pills = append(v.Pills, p)
		counts = append(counts, text)
	}
	v.Counts = strings.Join(counts, " · ")
	if len(s.Items) > 0 {
		rows := make([]itemRow, len(s.Items))
		v.TextRows = make([]itemRow, len(s.Items))
		for i, it := range s.Items {
			row := itemRow{When: clock.at(it.At, false), What: it.What, URL: it.URL, Danger: digestDangerWhats[it.What]}
			context := ""
			if it.TeamName != "" {
				context = it.TeamName + " Team"
			}
			rows[i], v.TextRows[i] = row, row
			rows[i].Name, rows[i].Context, rows[i].Detail =
				truncate(it.AppRegistrationName, maxItemName), truncate(context, maxItemContext), truncate(it.Detail, maxItemDetail)
			v.TextRows[i].Name, v.TextRows[i].Context, v.TextRows[i].Detail =
				truncate(it.AppRegistrationName, maxItemTextName), truncate(context, maxItemTextContext), truncate(it.Detail, maxItemTextDetail)
		}
		t, err := newItemTable(caption, rows)
		if err != nil {
			return digestSectionView{}, err
		}
		v.Table = &t
	}
	if v.Any {
		// The link names where it goes, rather than promising a page of
		// the section's events: none lists exactly those.
		more := ""
		switch {
		case s.More == 1:
			more = "1 more isn’t listed here."
		case s.More > 1:
			more = fmt.Sprintf("%d more aren’t listed here.", s.More)
		}
		var parts []textPart
		var text []string
		if more != "" {
			parts, text = append(parts, textPart{Text: more}), append(text, more)
		}
		if s.ListURL != "" {
			label := cmp.Or(s.ListLabel, "Open Lookout")
			if more != "" {
				parts = append(parts, textPart{Text: " "})
			}
			parts = append(parts, textPart{Text: label, URL: s.ListURL}, textPart{Text: "."})
			text = append(text, label+":\n"+s.ListURL)
		}
		v.SeeAll, v.SeeAllText = richText{Parts: parts}, strings.Join(text, "\n")
	}
	if s.Skipped > 0 {
		text := fmt.Sprintf("Lookout couldn’t read %d more events, so they’re left out.", s.Skipped)
		if s.Skipped == 1 {
			text = "Lookout couldn’t read 1 more event, so it’s left out."
		}
		v.Skipped, v.SkippedText = richText{Parts: []textPart{{Text: text}}}, text
		if s.SkippedURL != "" {
			v.Skipped.Parts = append(v.Skipped.Parts, textPart{Text: " "}, textPart{Text: look, URL: s.SkippedURL}, textPart{Text: "."})
			v.SkippedText += " " + look + ":\n" + s.SkippedURL
		}
	}
	return v, nil
}

// digestClock writes a digest's times in its time zone, which its eyebrow
// names, without the year when it's the year the digest's period ends in.
type digestClock struct {
	loc  *time.Location
	year int
}

// day is a day: Mon 9 Nov, or Mon 9 Nov 2026 in another year.
func (c digestClock) day(t time.Time) string {
	t = t.In(c.loc)
	if t.Year() != c.year {
		return t.Format("Mon 2 Jan 2006")
	}
	return t.Format("Mon 2 Jan")
}

// at is a moment, Tue 10 Nov, 09:46, and with zone, its time zone's
// abbreviation too: Tue 10 Nov, 09:46 GMT.
func (c digestClock) at(t time.Time, zone bool) string {
	s := c.day(t) + ", " + t.In(c.loc).Format("15:04")
	if zone {
		s += " " + t.In(c.loc).Format("MST")
	}
	return s
}

// period is from start to end: Mon 9 Nov – Mon 16 Nov, 09:46 GMT when both
// are at the same time of day, otherwise each with its time, and each with
// its own abbreviation if the clocks changed in between.
func (c digestClock) period(start, end time.Time) string {
	s, e := start.In(c.loc), end.In(c.loc)
	switch {
	case s.Format("15:04 MST") == e.Format("15:04 MST"):
		return c.day(s) + " – " + c.at(e, true)
	case s.Format("MST") == e.Format("MST"):
		return c.at(s, false) + " – " + c.at(e, true)
	default:
		return c.at(s, true) + " – " + c.at(e, true)
	}
}
