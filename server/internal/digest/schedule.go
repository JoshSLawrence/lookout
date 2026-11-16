package digest

import (
	"errors"
	"fmt"
	"strings"
	"time"

	// The IANA time zone database, built in, so every time zone Lookout
	// accepts is one it can schedule in, whatever the host or image has.
	_ "time/tzdata"
)

// Cadence is how often a digest goes out.
type Cadence string

// Cadences.
const (
	CadenceOff    Cadence = "off"
	CadenceDaily  Cadence = "daily"
	CadenceWeekly Cadence = "weekly"
)

// Valid reports whether c is a cadence.
func (c Cadence) Valid() bool {
	return c == CadenceOff || c == CadenceDaily || c == CadenceWeekly
}

// Settings are when a digest goes out: its cadence, its time of day and,
// for a weekly one, its day of the week. The JSON form is what the audit
// log records.
type Settings struct {
	Cadence Cadence `json:"cadence"`
	// Minute is the time of day, in minutes after midnight.
	Minute int `json:"minute"`
	// Weekday is the day of the week of a weekly digest.
	Weekday time.Weekday `json:"weekday"`
}

// DefaultTeamSettings are a Team digest's settings until a Team owner
// changes them: weekly, on Monday at 08:00 in the Organization's time
// zone.
var DefaultTeamSettings = Settings{Cadence: CadenceWeekly, Minute: 8 * 60, Weekday: time.Monday}

// ErrInvalidSettings means a cadence, time of day or weekday that isn't
// one.
var ErrInvalidSettings = errors.New("invalid digest settings")

// Validate checks s, failing with ErrInvalidSettings.
func (s Settings) Validate() error {
	if !s.Cadence.Valid() || s.Minute < 0 || s.Minute >= 24*60 || s.Weekday < time.Sunday || s.Weekday > time.Saturday {
		return ErrInvalidSettings
	}
	return nil
}

// ErrInvalidTimeZone means a name that isn't an IANA time zone.
var ErrInvalidTimeZone = errors.New("invalid time zone")

// LoadTimeZone returns the IANA time zone called name, such as
// Europe/London or UTC, failing with ErrInvalidTimeZone. Local, the empty
// name and other names Go accepts that aren't IANA ones are refused.
func LoadTimeZone(name string) (*time.Location, error) {
	if name == "" || name == "Local" || len(name) > 64 || strings.TrimSpace(name) != name {
		return nil, ErrInvalidTimeZone
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("%w: %q: %w", ErrInvalidTimeZone, name, err)
	}
	return loc, nil
}

// Schedule is when a digest is due: at its time of day in its time zone,
// every day or on its weekday.
//
// Each calendar day in the time zone has at most one send time, so a
// change of clocks can't make a digest due twice or skip one. A time of
// day that a change to summer time skips (such as 02:30 on the night
// clocks go forward from 02:00 to 03:00) is due at the moment it would
// have been by the clocks before the change, which the new clocks show an
// hour later (03:30). One that the change back to winter time repeats
// (01:30 when clocks go back from 02:00 to 01:00) is due only at its first
// occurrence.
type Schedule struct {
	Settings
	Location *time.Location
}

// on is the send time on a calendar day: year, month and day in the
// Schedule's time zone. time.Date may pick either occurrence of a repeated
// time, and either side of a skipped one, so on chooses explicitly, from
// the UTC offsets a day either side: the first occurrence of a repeated
// time, and a skipped time by the offset before the change.
func (s Schedule) on(y int, m time.Month, d int) time.Time {
	// Normalize a day out of its month's range, such as 32 October.
	y, m, d = time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Date()
	h, mi := s.Minute/60, s.Minute%60
	naive := time.Date(y, m, d, h, mi, 0, 0, time.UTC)
	approx := time.Date(y, m, d, h, mi, 0, 0, s.Location)
	_, before := approx.Add(-24 * time.Hour).Zone()
	_, after := approx.Add(24 * time.Hour).Zone()
	shows := func(t time.Time) bool {
		ty, tm, td := t.Date()
		return ty == y && tm == m && td == d && t.Hour() == h && t.Minute() == mi
	}
	var found []time.Time
	for _, off := range []int{before, after} {
		if t := naive.Add(-time.Duration(off) * time.Second).In(s.Location); shows(t) {
			found = append(found, t)
		}
	}
	if len(found) == 0 {
		// Skipped: when it would have been by the clocks before the change.
		return naive.Add(-time.Duration(before) * time.Second).In(s.Location)
	}
	if len(found) == 2 && found[1].Before(found[0]) {
		return found[1]
	}
	return found[0]
}

// sends reports whether the digest goes out on a calendar day.
func (s Schedule) sends(y int, m time.Month, d int) bool {
	if s.Cadence == CadenceDaily {
		return true
	}
	// Noon is on the right day whatever the clocks do.
	return time.Date(y, m, d, 12, 0, 0, 0, s.Location).Weekday() == s.Weekday
}

// Last returns the latest send time at or before t, and false if the
// digest is off.
func (s Schedule) Last(t time.Time) (time.Time, bool) {
	if s.Cadence != CadenceDaily && s.Cadence != CadenceWeekly {
		return time.Time{}, false
	}
	y, m, d := t.In(s.Location).Date()
	for i := 0; i >= -8; i-- {
		if !s.sends(y, m, d+i) {
			continue
		}
		if at := s.on(y, m, d+i); !at.After(t) {
			return at, true
		}
	}
	return time.Time{}, false
}

// Next returns the earliest send time after t, and false if the digest is
// off.
func (s Schedule) Next(t time.Time) (time.Time, bool) {
	if s.Cadence != CadenceDaily && s.Cadence != CadenceWeekly {
		return time.Time{}, false
	}
	y, m, d := t.In(s.Location).Date()
	// A day's send time can fall on the next calendar day, when a change to
	// summer time at midnight skips it, so start from yesterday's.
	for i := -1; i <= 8; i++ {
		if !s.sends(y, m, d+i) {
			continue
		}
		if at := s.on(y, m, d+i); at.After(t) {
			return at, true
		}
	}
	return time.Time{}, false
}
