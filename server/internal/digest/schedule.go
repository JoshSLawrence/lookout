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
	CadenceOff     Cadence = "off"
	CadenceDaily   Cadence = "daily"
	CadenceWeekly  Cadence = "weekly"
	CadenceMonthly Cadence = "monthly"
)

// Valid reports whether c is a cadence.
func (c Cadence) Valid() bool {
	return c == CadenceOff || c == CadenceDaily || c == CadenceWeekly || c == CadenceMonthly
}

// on reports whether c sends digests: it's daily, weekly or monthly.
func (c Cadence) on() bool {
	return c == CadenceDaily || c == CadenceWeekly || c == CadenceMonthly
}

// Settings are when a digest goes out: its cadence, its time of day and,
// for a weekly one, its day of the week, or for a monthly one, its day of
// the month. The JSON form is what the audit log records.
type Settings struct {
	Cadence Cadence `json:"cadence"`
	// Minute is the time of day, in minutes after midnight.
	Minute int `json:"minute"`
	// Weekday is the day of the week of a weekly digest.
	Weekday time.Weekday `json:"weekday"`
	// MonthDay is the day of the month of a monthly digest, 1 to 31. In
	// a month without that day, it goes out on the month's last day. Audit
	// log entries recorded before digests could be monthly don't have it.
	MonthDay int `json:"monthDay"`
}

// DefaultMonthDay is a digest's day of the month until someone chooses
// another: the 1st.
const DefaultMonthDay = 1

// DefaultTeamSettings are a Team digest's settings until a Team owner
// changes them: weekly, on Monday at 08:00 in the Organization's time
// zone, with the 1st as its day of the month should it become monthly.
var DefaultTeamSettings = Settings{Cadence: CadenceWeekly, Minute: 8 * 60, Weekday: time.Monday, MonthDay: DefaultMonthDay}

// sameSendTimes reports whether s and o send at the same times in one
// time zone: the same cadence and, unless it's off, the same time of day
// and the weekday or day of the month it uses. A change between them
// doesn't move the digest's send times, so it doesn't restart its
// schedule (Scheduler.schedule).
func (s Settings) sameSendTimes(o Settings) bool {
	if s.Cadence != o.Cadence {
		return false
	}
	switch s.Cadence {
	case CadenceOff:
		return true
	case CadenceWeekly:
		if s.Weekday != o.Weekday {
			return false
		}
	case CadenceMonthly:
		if s.MonthDay != o.MonthDay {
			return false
		}
	}
	return s.Minute == o.Minute
}

// scheduleChangedAt is what a change, at now, from settings from in the
// time zone fromTZ to settings to in toTZ records as when the digest's
// send times last moved (schedule_changed_at), or nil if it doesn't move
// them. The Scheduler sends a digest only at a send time after it, so a
// change never sends one straight away for a send time that had already
// passed (Scheduler.schedule).
//
// A change can move a digest's send times but keep the latest one, such
// as weekly on Monday at 08:00 made daily at 08:00, or UTC made
// Europe/London in winter, at 08:03 on a Monday. Then it's just before
// that send time: the digest due at it, which the worker may not have sent
// yet, still goes out, and its period keeps it from going out twice.
func scheduleChangedAt(from Settings, fromTZ string, to Settings, toTZ string, now time.Time) *time.Time {
	if from.sameSendTimes(to) && fromTZ == toTZ {
		return nil
	}
	if last, ok := latestOfBoth(from, fromTZ, to, toTZ, now); ok {
		before := last.Add(-time.Microsecond)
		return &before
	}
	return &now
}

// latestOfBoth is the latest send time at or before now of both schedules,
// each in its own time zone, if it's the same instant.
func latestOfBoth(from Settings, fromTZ string, to Settings, toTZ string, now time.Time) (time.Time, bool) {
	fromLoc, err := LoadTimeZone(fromTZ)
	if err != nil {
		return time.Time{}, false
	}
	toLoc, err := LoadTimeZone(toTZ)
	if err != nil {
		return time.Time{}, false
	}
	a, okA := Schedule{Settings: from, Location: fromLoc}.Last(now)
	b, okB := Schedule{Settings: to, Location: toLoc}.Last(now)
	return b, okA && okB && a.Equal(b)
}

// ErrInvalidSettings means a cadence, time of day, weekday or day of the
// month that isn't one.
var ErrInvalidSettings = errors.New("invalid digest settings")

// Validate checks s, failing with ErrInvalidSettings.
func (s Settings) Validate() error {
	if !s.Cadence.Valid() || s.Minute < 0 || s.Minute >= 24*60 || s.Weekday < time.Sunday || s.Weekday > time.Saturday ||
		s.MonthDay < 1 || s.MonthDay > 31 {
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
// every day, on its weekday, or on its day of the month. A monthly digest
// whose day a month doesn't have (the 31st in April, or the 29th in
// February outside a leap year) is due on that month's last day, so each
// month has exactly one send time.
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

// sends reports whether the digest goes out on a calendar day. The day
// may be out of its month's range, such as 32 October, as for on.
func (s Schedule) sends(y int, m time.Month, d int) bool {
	switch s.Cadence {
	case CadenceDaily:
		return true
	case CadenceMonthly:
		// The calendar has no time zone, so UTC is as good as any.
		y, m, d = time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Date()
		return d == min(s.MonthDay, daysIn(y, m))
	}
	// Noon is on the right day whatever the clocks do.
	return time.Date(y, m, d, 12, 0, 0, 0, s.Location).Weekday() == s.Weekday
}

// daysIn is how many days month m of year y has.
func daysIn(y int, m time.Month) int {
	// Day 0 of the next month is this one's last.
	return time.Date(y, m+1, 0, 12, 0, 0, 0, time.UTC).Day()
}

// span is how many calendar days Last and Next look through for a send
// time: more than the longest gap between two, a week or, for a monthly
// digest, 31 days (from 31 January to 28 February to 31 March), with a
// day to spare for a send time that a change of clocks moves to the next
// day.
func (s Schedule) span() int {
	if s.Cadence == CadenceMonthly {
		return 32
	}
	return 8
}

// Last returns the latest send time at or before t, and false if the
// digest is off.
func (s Schedule) Last(t time.Time) (time.Time, bool) {
	if !s.Cadence.on() {
		return time.Time{}, false
	}
	y, m, d := t.In(s.Location).Date()
	for i := 0; i >= -s.span(); i-- {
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
	if !s.Cadence.on() {
		return time.Time{}, false
	}
	y, m, d := t.In(s.Location).Date()
	// A day's send time can fall on the next calendar day, when a change to
	// summer time at midnight skips it, so start from yesterday's.
	for i := -1; i <= s.span(); i++ {
		if !s.sends(y, m, d+i) {
			continue
		}
		if at := s.on(y, m, d+i); at.After(t) {
			return at, true
		}
	}
	return time.Time{}, false
}
