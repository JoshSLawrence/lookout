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
	// Cadence is daily or weekly.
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
}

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
	// ListURL is the master list, filtered to what the section covers, for
	// the rest.
	ListURL string `json:"listUrl,omitempty"`
}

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
	// SettingsURL is where the digest's settings are changed.
	SettingsURL string
}

// digestSectionView is one section of a digest, laid out.
type digestSectionView struct {
	// Heading is the section's h2, Rule its underline in the text part,
	// and Aside its period, on the heading's right.
	Heading, Rule, Aside string
	// Any is whether the section has anything to report.
	Any bool
	// Pills are its counts, and Counts the same as text.
	Pills  []pillView
	Counts string
	// Table lists its items, if it has any.
	Table *itemTableView
	// SeeAll links to the rest in Lookout, and SeeAllText says the same,
	// with the URL, in the text part.
	SeeAll     richText
	SeeAllText string
	// Skipped says how many events Lookout couldn't read, if any, and
	// where to look instead, if the recipient can; SkippedText says the
	// same, with the URL, in the text part.
	Skipped     richText
	SkippedText string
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

// newDigestView lays out a digest: an eyebrow with its cadence, what it
// covers and its time zone; then each section, with its period, its counts
// as pills, its items in a table and a link to the rest.
func newDigestView(d DigestData) (digestView, error) {
	loc, err := time.LoadLocation(d.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	clock := digestClock{loc: loc, year: d.PeriodEnd.In(loc).Year()}

	v := digestView{Cadence: "Weekly digest", SettingsURL: d.SettingsURL}
	if d.Cadence == "daily" {
		v.Cadence = "Daily digest"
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
		"Events since the last digest", "See all %d in Lookout", look)
	if err != nil {
		return digestView{}, err
	}
	upcoming, err := newDigestSection(d.Upcoming, clock, "Coming up before the next digest", "Until "+clock.at(d.NextDigestAt, true),
		"Due before the next digest", "See all %d upcoming in Lookout", look)
	if err != nil {
		return digestView{}, err
	}
	v.Sections = []digestSectionView{since, upcoming}
	v.Preheader = "Since the last digest: " + cmp.Or(since.Counts, "nothing to report") + ". Coming up: " + cmp.Or(upcoming.Counts, "nothing") + "."
	return v, nil
}

// newDigestSection lays out the section s under heading, with aside on its
// right. Its table has caption, and seeAll, a format taking the section's
// total, is the link to the rest; to one thing, it's "See it in Lookout".
// look is the text of the link to s.SkippedURL.
func newDigestSection(s DigestSection, clock digestClock, heading, aside, caption, seeAll, look string) (digestSectionView, error) {
	v := digestSectionView{
		Heading: heading, Rule: strings.Repeat("-", utf8.RuneCountInString(heading)), Aside: aside,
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
		for i, it := range s.Items {
			rows[i] = itemRow{
				When: clock.at(it.At, false), What: it.What, Name: it.AppRegistrationName, URL: it.URL,
				Detail: it.Detail, Danger: digestDangerWhats[it.What],
			}
			if it.TeamName != "" {
				rows[i].Context = it.TeamName + " Team"
			}
		}
		t, err := newItemTable(caption, rows)
		if err != nil {
			return digestSectionView{}, err
		}
		v.Table = &t
	}
	if v.Any {
		label := fmt.Sprintf(seeAll, s.Total)
		if s.Total == 1 {
			label = "See it in Lookout"
		}
		switch {
		case s.ListURL != "" && s.More > 0:
			rest := fmt.Sprintf(", including the %d not listed here", s.More)
			v.SeeAll = richText{Parts: []textPart{{Text: label, URL: s.ListURL}, {Text: rest + "."}}}
			v.SeeAllText = label + rest + ":\n" + s.ListURL
		case s.ListURL != "":
			v.SeeAll = richText{Parts: []textPart{{Text: label, URL: s.ListURL}}}
			v.SeeAllText = label + ":\n" + s.ListURL
		case s.More == 1:
			v.SeeAllText = "1 more isn’t listed here."
		case s.More > 1:
			v.SeeAllText = fmt.Sprintf("%d more aren’t listed here.", s.More)
		}
		if len(v.SeeAll.Parts) == 0 && v.SeeAllText != "" {
			v.SeeAll = richText{Parts: []textPart{{Text: v.SeeAllText}}}
		}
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
