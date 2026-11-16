package notify

import (
	"time"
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

// localTime formats t in the IANA time zone tz, or in UTC if tz isn't one.
func localTime(t time.Time, tz string) string {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	return t.In(loc).Format("Mon 2 January 2006, 15:04 MST")
}

// sectionView is a digest section and the time zone to show its times in.
type sectionView struct {
	DigestSection
	TimeZone string
}

func digestSection(s DigestSection, tz string) sectionView {
	return sectionView{DigestSection: s, TimeZone: tz}
}
