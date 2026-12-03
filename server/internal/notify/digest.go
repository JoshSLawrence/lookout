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
// digest builds it when the digest is due. A digest summarises: what needs
// attention now, at most MaxAttentionItems of it, then counts of what
// happened and what's coming up, each linking to Lookout. It never lists
// events one by one, so it stays the same size however busy the period
// was. It names client secrets by display name and key ID only; their
// values never reach an event.
type DigestData struct {
	OrganizationName string `json:"organizationName"`
	// TeamName is the Team's, for a Team digest, and empty for an
	// Organization digest.
	TeamName string `json:"teamName,omitempty"`
	// Cadence is daily, weekly or monthly, or off for a digest whose
	// schedule is off that someone sent on demand: then no digest is due
	// next, and NextDigestAt is only where Upcoming stops,
	// OffScheduleHorizon on.
	Cadence string `json:"cadence"`
	// TimeZone is the IANA time zone the digest's times are shown in.
	TimeZone string `json:"timeZone"`
	// PeriodStart and PeriodEnd bound what Since covers: from the last
	// digest, or when the digest was enabled, until this one was due.
	PeriodStart time.Time `json:"periodStart"`
	PeriodEnd   time.Time `json:"periodEnd"`
	// NextDigestAt is when the next digest is due, which Upcoming runs to.
	NextDigestAt time.Time `json:"nextDigestAt"`
	// BuiltAt is when Lookout built the digest, which it says it's as of:
	// Needs attention is the state then. It's nil in a digest recorded
	// before digests had it, which then doesn't say.
	BuiltAt *time.Time `json:"builtAt,omitempty"`
	// Attention is what needs someone now, as it was when the digest was
	// built. It's nil in a digest recorded before digests had it, which
	// then shows no such section.
	Attention *DigestAttention `json:"attention,omitempty"`
	// Since is what happened in the period.
	Since DigestSection `json:"since"`
	// Upcoming is what's due before the next digest.
	Upcoming DigestSection `json:"upcoming"`
	// SettingsURL is where the digest's settings are changed.
	SettingsURL string `json:"settingsUrl,omitempty"`
	// OnDemand is set when someone sent the digest on demand, rather than
	// on its schedule.
	OnDemand *DigestOnDemand `json:"onDemand,omitempty"`
	// ToExtraAddresses is set on an Organization digest to the extra
	// addresses an Organization admin added to it, rather than to a
	// member: their footer says who can remove them
	// (ReasonOrganizationDigestAddress), and the digest says once that its
	// links need a sign-in, which their readers may not have.
	ToExtraAddresses bool `json:"toExtraAddresses,omitempty"`
}

// signInNote is what a digest to extra addresses says above its footer.
const signInNote = "Links open Lookout and need a sign-in."

// DigestOnDemand is who sent a digest on demand, and to whom.
type DigestOnDemand struct {
	// SentBy is the display name of the Account that sent it.
	SentBy string `json:"sentBy"`
	// SentAs is the role it sent it in, SentAsTeamOwner or
	// SentAsOrganizationAdmin, which an extra address's footer names in
	// place of SentBy: anyone on a distribution list may read it. Empty
	// for a member who holds neither, sending the Organization digest to
	// themselves, and in a digest recorded before digests had it.
	SentAs string `json:"sentAs,omitempty"`
	// To is DigestToRecipients or DigestToSelf.
	To string `json:"to"`
}

// The roles someone sends a digest on demand in (DigestOnDemand.SentAs).
const (
	SentAsTeamOwner         = "team_owner"
	SentAsOrganizationAdmin = "organization_admin"
)

// sender is who sent the digest on demand, as the footer to a recipient
// reached for reason names them: by name to a member, and by role to an
// extra address, which never learns a person's name.
func (o DigestOnDemand) sender(reason ReasonKind) string {
	if reason != ReasonTeamAddress && reason != ReasonOrganizationDigestAddress {
		return o.SentBy
	}
	switch {
	case reason == ReasonOrganizationDigestAddress || o.SentAs == SentAsOrganizationAdmin:
		return "an Organization admin"
	case o.SentAs == SentAsTeamOwner:
		return "a Team owner"
	}
	return "a Team owner or an Organization admin"
}

// Who a digest sent on demand goes to: everyone its scheduled one goes to,
// or only the person who sent it.
const (
	DigestToRecipients = "recipients"
	DigestToSelf       = "self"
)

// MaxAttentionItems is how many things that need attention a digest lists;
// it counts the rest.
const MaxAttentionItems = 5

// DigestAttention is what needs someone now: up to MaxAttentionItems
// items, most severe first, then soonest, and how many more there are.
type DigestAttention struct {
	Items []DigestAttentionItem `json:"items"`
	// More is how many more need attention than Items lists.
	More int `json:"more,omitempty"`
	// MoreURL is the best filtered list of all of them, such as the
	// Team's app registrations on the master list, and MoreLabel the link
	// to it, naming where it goes.
	MoreURL   string `json:"moreUrl,omitempty"`
	MoreLabel string `json:"moreLabel,omitempty"`
	// AlsoURL, if set, is a second place the rest are, such as the Entra
	// tenants page when they include connection problems and MoreURL is
	// the master list, and AlsoLabel the link to it, which follows ", and".
	AlsoURL   string `json:"alsoUrl,omitempty"`
	AlsoLabel string `json:"alsoLabel,omitempty"`
	// Silenced is how many client secrets that are expired or expiring it
	// leaves out because an exemption turns their expiry warnings off
	// (#339, D10), and SilencedURL the list of exempt ones.
	Silenced    int    `json:"silenced,omitempty"`
	SilencedURL string `json:"silencedUrl,omitempty"`
}

// What a DigestAttentionItem's At is.
const (
	AttentionSince   = "since"
	AttentionExpired = "expired"
	AttentionExpires = "expires"
)

// DigestAttentionItem is one thing that needs attention, in a line.
type DigestAttentionItem struct {
	// What is what's wrong, in a few words, such as "Broken binding".
	What string `json:"what"`
	// Name is the app registration's, or the connection's.
	Name string `json:"name"`
	// TeamName is the Team that claims the app registration, in an
	// Organization digest.
	TeamName string `json:"teamName,omitempty"`
	// Detail names what it's about, such as the Rotation binding's Key
	// Vault secret, in a few words.
	Detail string `json:"detail,omitempty"`
	// At is when: since when (AtIs AttentionSince), or when a client
	// secret expired or expires.
	At   time.Time `json:"at"`
	AtIs string    `json:"atIs"`
	// URL is its page in Lookout.
	URL string `json:"url,omitempty"`
	// Danger is whether it's shown in the danger colour: all but an
	// expiring or orphaned client secret are.
	Danger bool `json:"danger,omitempty"`
}

// DigestSection is one section of a digest: how many things of each kind,
// each linking to where Lookout lists them.
type DigestSection struct {
	Total  int           `json:"total"`
	Counts []DigestCount `json:"counts"`
	// Skipped is how many events the section leaves out because Lookout
	// couldn't read them.
	Skipped int `json:"skipped,omitempty"`
	// SkippedURL, if set, is where the recipients can see what happened
	// instead: the Team's Activity, in a Team digest, whose recipients are
	// all its Team members, or the audit log, in an Organization admin's
	// Organization digest. It's empty for anyone who can't open either, and
	// then the digest doesn't point anywhere.
	SkippedURL string `json:"skippedUrl,omitempty"`
	// ListURL is where to see all of what the section counts, such as the
	// Team's Activity or the master list, and ListLabel the link to it,
	// naming where it goes. Empty ListLabel means "Open Lookout".
	ListURL   string `json:"listUrl,omitempty"`
	ListLabel string `json:"listLabel,omitempty"`
}

// OffScheduleHorizon is how far ahead the "coming up" section of a digest
// whose schedule is off looks, when someone sends it on demand.
const OffScheduleHorizon = 7 * 24 * time.Hour

// DigestCount is how many things of one kind a digest section has, such as
// "Rotations 3", and where Lookout lists them.
type DigestCount struct {
	Label string `json:"label"`
	Count int    `json:"count"`
	URL   string `json:"url,omitempty"`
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
	"Deleted in Entra":                  "danger",
	"Scheduled rotations":               "info",
	"Unmanaged client secrets expiring": "warning",
	// Left in Entra, awaiting someone's deletion, as superseded client
	// secrets awaiting cleanup are amber; deleted ones are a cleanup.
	"Orphaned client secrets found":   "warning",
	"Orphaned client secrets deleted": "neutral",
	// Gone from Entra at someone's asking: a cleanup too.
	"Expired client secrets cleaned up": "neutral",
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

// digestView is what a digest's templates show: its data, laid out.
type digestView struct {
	// Eyebrow is the cadence's pill and Context.
	Eyebrow eyebrowView
	// Cadence is "Daily digest", "Weekly digest" or "Monthly digest", and
	// Context what the digest covers and the time zone of its times.
	Cadence, Context string
	Title            string
	// Subject is the digest's subject: its cadence and title, then how
	// many things need attention, the one count a reader acts on. The
	// other counts are in Preheader.
	Subject string
	// AsOf is when it was built, "As of Mon 16 Nov, 09:46 GMT", or empty
	// for a digest recorded before digests said.
	AsOf string
	// ScheduleOff, for a digest whose schedule is off, says that no digest
	// is due next.
	ScheduleOff string
	// Preheader is the inbox preview: what needs attention, and each
	// section's counts.
	Preheader string
	// Attention is the Needs attention section, or nil for a digest
	// recorded before digests had one.
	Attention *attentionView
	Sections  []digestSectionView
	// Note, if set, is a line after the sections, such as that links need
	// a sign-in (signInNote).
	Note string
}

// attentionView is the Needs attention section, laid out.
type attentionView struct {
	Heading string
	// Table lists what needs attention, if anything does; None says
	// nothing does, otherwise. TextRows are the same items for the text
	// part.
	Table    *itemTableView
	TextRows []itemRow
	None     string
	// More says how many more there are and links to them; MoreText says
	// the same, with the URL, in the text part.
	More     richText
	MoreText string
	// LeftOut says how many exempt client secrets with expiry warnings off
	// it leaves out, linking to them; LeftOutText the same, in the text
	// part.
	LeftOut     richText
	LeftOutText string
}

// digestSectionView is one section of a digest, laid out.
type digestSectionView struct {
	// Heading is the section's h2, and Aside its period, on the heading's
	// right.
	Heading, Aside string
	// Any is whether the section has anything to report.
	Any bool
	// Pills are its counts, each a link where it has one.
	Pills []pillView
	// Counts is the counts as one line of text, for the text part and the
	// preheader, and CountLinks, for the text part, the links of the
	// counts that link elsewhere than SeeAll, each labelled, so the text
	// doesn't repeat one URL for every count.
	Counts     string
	CountLinks []string
	// SeeAll links to ListURL; SeeAllText says the same, with the URL, in
	// the text part.
	SeeAll     richText
	SeeAllText string
	// Skipped says how many events Lookout couldn't read, if any, and
	// where to look instead, if the recipient can; SkippedText says the
	// same, with the URL, in the text part.
	Skipped     richText
	SkippedText string
}

// listed implements itemLimiter: the things that need attention that the
// digest lists.
func (d DigestData) listed() int {
	if d.Attention == nil {
		return 0
	}
	return len(d.Attention.Items)
}

// withItems implements itemLimiter: a copy that lists at most n things
// that need attention, counting the rest in More.
func (d DigestData) withItems(n int) any {
	if d.Attention != nil && len(d.Attention.Items) > n {
		a := *d.Attention
		a.More += len(a.Items) - n
		a.Items = a.Items[:n]
		d.Attention = &a
	}
	return &d
}

// footerLink is a Team digest's settings, which the footer links to. An
// Organization digest's are on the Organization's Notifications page, which
// the footer's "Manage your notifications" opens already.
func (d DigestData) footerLink() buttonView {
	if d.TeamName == "" || d.SettingsURL == "" {
		return buttonView{}
	}
	return buttonView{Label: "Change this digest’s settings", URL: d.SettingsURL}
}

// reason implements reasoner: the footer of a digest sent on demand says
// so, and by whom (DigestOnDemand.sender). Sent only to its sender, it
// says only that they sent it; sent to its recipients, it adds who sent it
// to why they're one.
func (d DigestData) reason(base reasonView, kind ReasonKind) reasonView {
	switch {
	case d.OnDemand == nil:
		return base
	case d.OnDemand.To == DigestToSelf:
		// Sent by address, so no stop link: no Opt-out stops it.
		return reasonView{Because: "because you sent this digest to yourself on demand", ExtraAddress: base.ExtraAddress}
	case base.Because == "":
		base.Because = fmt.Sprintf("because %s sent this digest on demand", d.OnDemand.sender(kind))
		return base
	}
	base.Because += fmt.Sprintf(", and %s sent this digest on demand", d.OnDemand.sender(kind))
	return base
}

// digestSubject is a digest's subject: its cadence, unless its schedule is
// off, and title, then how many things need attention, "2 need attention"
// or "nothing needs attention". One whose only news is events Lookout
// couldn't read says how many, so the count isn't lost; one recorded
// before digests had Needs attention says what it counted instead.
func digestSubject(d DigestData, title string) string {
	switch d.Cadence {
	case "daily":
		title = "Daily " + title
	case "monthly":
		title = "Monthly " + title
	case "off":
	default:
		title = "Weekly " + title
	}
	var count string
	switch {
	case d.Attention != nil && len(d.Attention.Items)+d.Attention.More > 0:
		n := len(d.Attention.Items) + d.Attention.More
		count = fmt.Sprintf("%d need attention", n)
		if n == 1 {
			count = "1 needs attention"
		}
	case d.Since.Total == 0 && d.Upcoming.Total == 0 && d.Since.Skipped > 0:
		count = fmt.Sprintf("%d events Lookout couldn’t read", d.Since.Skipped)
		if d.Since.Skipped == 1 {
			count = "1 event Lookout couldn’t read"
		}
	case d.Attention != nil:
		count = "nothing needs attention"
	default:
		count = fmt.Sprintf("%d since the last digest, %d coming up", d.Since.Total, d.Upcoming.Total)
	}
	return title + ": " + count
}

// newDigestView lays out a digest: an eyebrow with its cadence, what it
// covers and its time zone; then what needs attention, one line each; then
// each section, with its period and its counts as pills, each linking to
// where Lookout lists them, and a link to all of it.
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
	case "monthly":
		v.Cadence = "Monthly digest"
	case "off":
		// No schedule, so no cadence to name.
		v.Cadence = "Schedule off"
	}
	if d.TeamName != "" {
		v.Context = d.TeamName + " Team · times in " + d.TimeZone
		v.Title = "Team digest for " + d.TeamName
	} else {
		v.Context = d.OrganizationName + " · times in " + d.TimeZone
		v.Title = "Organization digest for " + d.OrganizationName
	}
	upcomingHeading := "Coming up before the next digest"
	if off {
		upcomingHeading = fmt.Sprintf("Due in the next %d days", int(OffScheduleHorizon.Hours()/24))
		v.ScheduleOff = "This digest’s schedule is off, so no digest is due next."
	}
	v.Subject = digestSubject(d, v.Title)
	p, err := newPill("neutral", v.Cadence)
	if err != nil {
		return digestView{}, err
	}
	v.Eyebrow = newEyebrow(p, v.Context)
	if d.BuiltAt != nil {
		v.AsOf = "As of " + clock.at(*d.BuiltAt, true)
	}

	var preheader []string
	if d.Attention != nil {
		a, err := newAttentionView(*d.Attention, d.TeamName == "", clock)
		if err != nil {
			return digestView{}, err
		}
		v.Attention = &a
		if n := len(d.Attention.Items) + d.Attention.More; n > 0 {
			preheader = append(preheader, fmt.Sprintf("Needs attention: %d.", n))
		} else {
			preheader = append(preheader, "Nothing needs attention.")
		}
	}

	// Where to see events a digest couldn't read: a Team's Activity, or
	// the audit log.
	look := "Check the audit log"
	if d.TeamName != "" {
		look = "Check the " + d.TeamName + " Team’s Activity"
	}
	since, err := newDigestSection(d.Since, "Since the last digest", clock.period(d.PeriodStart, d.PeriodEnd), look)
	if err != nil {
		return digestView{}, err
	}
	upcoming, err := newDigestSection(d.Upcoming, upcomingHeading, "Until "+clock.at(d.NextDigestAt, true), look)
	if err != nil {
		return digestView{}, err
	}
	v.Sections = []digestSectionView{since, upcoming}
	preheader = append(preheader, "Since the last digest: "+cmp.Or(since.Counts, "nothing to report")+".",
		"Coming up: "+cmp.Or(upcoming.Counts, "nothing")+".")
	v.Preheader = strings.Join(preheader, " ")
	if d.ToExtraAddresses {
		v.Note = signInNote
	}
	return v, nil
}

// The lengths, in characters, at which a line of Needs attention's values
// are cut with an ellipsis: in the HTML, so that a digest of long names
// stays within Gmail's limit, and in the text part, which only a runaway
// value reaches.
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

// newAttentionView lays out what needs attention: a line each, saying
// when, what's wrong, the app registration or connection, its Team in an
// Organization digest (withTeams), and what it's about; then how many
// more, linking to them; or one line saying nothing needs attention.
func newAttentionView(a DigestAttention, withTeams bool, clock digestClock) (attentionView, error) {
	v := attentionView{Heading: "Needs attention"}
	if a.Silenced > 0 {
		// The count is of those expired or expiring by the next digest; the
		// link opens all of them, whenever they expire.
		n := fmt.Sprintf("%d exempt client secret", a.Silenced)
		if a.Silenced != 1 {
			n += "s"
		}
		line := "Not counted here: " + n + ", expired or expiring, with expiry warnings off."
		v.LeftOut, v.LeftOutText = richText{Parts: []textPart{{Text: line}}}, line
		if a.SilencedURL != "" {
			const see = "See all with expiry warnings off"
			v.LeftOut.Parts = append(v.LeftOut.Parts, textPart{Text: " "}, textPart{Text: see, URL: a.SilencedURL}, textPart{Text: "."})
			v.LeftOutText += "\n" + see + ":\n" + a.SilencedURL
		}
	}
	if len(a.Items) == 0 && a.More == 0 {
		v.None = "Nothing needs attention."
		return v, nil
	}
	if len(a.Items) > 0 {
		rows := make([]itemRow, len(a.Items))
		v.TextRows = make([]itemRow, len(a.Items))
		for i, it := range a.Items {
			when := clock.day(it.At)
			switch it.AtIs {
			case AttentionExpired:
				when = "Expired " + when
			case AttentionExpires:
				when = "Expires " + when
			default:
				when = "Since " + when
			}
			context := ""
			if withTeams && it.TeamName != "" {
				context = it.TeamName + " Team"
			}
			row := itemRow{When: when, What: it.What, URL: it.URL, Danger: it.Danger}
			rows[i], v.TextRows[i] = row, row
			rows[i].Name, rows[i].Context, rows[i].Detail =
				truncate(it.Name, maxItemName), truncate(context, maxItemContext), truncate(it.Detail, maxItemDetail)
			v.TextRows[i].Name, v.TextRows[i].Context, v.TextRows[i].Detail =
				truncate(it.Name, maxItemTextName), truncate(context, maxItemTextContext), truncate(it.Detail, maxItemTextDetail)
		}
		t, err := newItemTable("What needs attention", rows)
		if err != nil {
			return attentionView{}, err
		}
		v.Table = &t
	}
	if a.More > 0 {
		more := fmt.Sprintf("And %d more.", a.More)
		label := cmp.Or(a.MoreLabel, "Open Lookout")
		v.More = richText{Parts: []textPart{{Text: more + " "}, {Text: label, URL: a.MoreURL}, {Text: "."}}}
		v.MoreText = more + " " + label + ":\n" + a.MoreURL
		if a.AlsoURL != "" && a.AlsoLabel != "" {
			v.More.Parts = append(v.More.Parts[:2], textPart{Text: ", and "}, textPart{Text: a.AlsoLabel, URL: a.AlsoURL}, textPart{Text: "."})
			v.MoreText += "\nAnd " + a.AlsoLabel + ":\n" + a.AlsoURL
		}
		if a.MoreURL == "" {
			v.More, v.MoreText = richText{Parts: []textPart{{Text: more}}}, more
		}
	}
	return v, nil
}

// newDigestSection lays out the section s under heading, with aside on its
// right: its counts as pills, each linking where it has a URL, and a link
// to all of it. look is the text of the link to s.SkippedURL.
func newDigestSection(s DigestSection, heading, aside, look string) (digestSectionView, error) {
	v := digestSectionView{
		Heading: heading, Aside: aside,
		Any: s.Total > 0 || len(s.Counts) > 0,
	}
	var counts []string
	for _, c := range s.Counts {
		tone, _ := DigestCountTone(c.Label)
		text := fmt.Sprintf("%s %d", c.Label, c.Count)
		p, err := newPill(tone, text)
		if err != nil {
			return digestSectionView{}, err
		}
		p.URL = c.URL
		v.Pills = append(v.Pills, p)
		counts = append(counts, text)
		if c.URL != "" && c.URL != s.ListURL {
			v.CountLinks = append(v.CountLinks, c.Label+":\n"+c.URL)
		}
	}
	v.Counts = strings.Join(counts, " · ")
	if v.Any && s.ListURL != "" {
		// The link names where it goes.
		label := cmp.Or(s.ListLabel, "Open Lookout")
		v.SeeAll = richText{Parts: []textPart{{Text: label, URL: s.ListURL}, {Text: "."}}}
		v.SeeAllText = label + ":\n" + s.ListURL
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
