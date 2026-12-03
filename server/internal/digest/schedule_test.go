package digest

import (
	"errors"
	"testing"
	"time"
)

// simulate runs a scheduler's clock from from to to in steps of step, as
// the worker's periodic job does, and returns the send times it finds due:
// each latest send time after the last one sent, starting after from.
func simulate(t *testing.T, s Schedule, from, to time.Time, step time.Duration) []time.Time {
	t.Helper()
	var sent []time.Time
	periodEnd := from
	for now := from; !now.After(to); now = now.Add(step) {
		last, ok := s.Last(now)
		if !ok {
			t.Fatalf("Last(%s): the digest is off", now)
		}
		if last.After(now) {
			t.Fatalf("Last(%s) = %s, after now", now, last)
		}
		if last.After(periodEnd) {
			sent = append(sent, last)
			periodEnd = last
		}
	}
	return sent
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := LoadTimeZone(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// wantSends checks that the send times are exactly want, as local times
// "2006-01-02 15:04" in loc.
func wantSends(t *testing.T, loc *time.Location, got []time.Time, want ...string) {
	t.Helper()
	var g []string
	for _, x := range got {
		g = append(g, x.In(loc).Format("2006-01-02 15:04 MST"))
	}
	if len(g) != len(want) {
		t.Fatalf("sent %d digests, want %d:\n got %v\nwant %v", len(g), len(want), g, want)
	}
	for i := range want {
		if g[i] != want[i] {
			t.Errorf("digest %d sent at %s, want %s", i, g[i], want[i])
		}
	}
}

// TestScheduleAcrossClockChanges steps a clock minute by minute across
// changes to and from summer time: each day, or each week, sends exactly
// one digest, at its time of day, never two and never none, including a
// time of day that the change skips or repeats.
func TestScheduleAcrossClockChanges(t *testing.T) {
	ny := mustZone(t, "America/New_York")
	london := mustZone(t, "Europe/London")
	santiago := mustZone(t, "America/Santiago")
	for _, tc := range []struct {
		name     string
		s        Schedule
		from, to time.Time
		want     []string
	}{
		{
			name: "daily 08:00 as clocks go forward",
			s:    Schedule{Settings: Settings{Cadence: CadenceDaily, Minute: 8 * 60}, Location: ny},
			from: time.Date(2026, 3, 7, 0, 0, 0, 0, ny), to: time.Date(2026, 3, 9, 23, 59, 0, 0, ny),
			want: []string{"2026-03-07 08:00 EST", "2026-03-08 08:00 EDT", "2026-03-09 08:00 EDT"},
		},
		{
			name: "daily 08:00 as clocks go back",
			s:    Schedule{Settings: Settings{Cadence: CadenceDaily, Minute: 8 * 60}, Location: ny},
			from: time.Date(2026, 10, 31, 0, 0, 0, 0, ny), to: time.Date(2026, 11, 2, 23, 59, 0, 0, ny),
			want: []string{"2026-10-31 08:00 EDT", "2026-11-01 08:00 EST", "2026-11-02 08:00 EST"},
		},
		{
			// 02:30 doesn't exist on 8 March: clocks go from 02:00 to
			// 03:00. That day's digest goes once, an hour later by the new
			// clocks.
			name: "daily in the skipped hour",
			s:    Schedule{Settings: Settings{Cadence: CadenceDaily, Minute: 2*60 + 30}, Location: ny},
			from: time.Date(2026, 3, 7, 0, 0, 0, 0, ny), to: time.Date(2026, 3, 9, 23, 59, 0, 0, ny),
			want: []string{"2026-03-07 02:30 EST", "2026-03-08 03:30 EDT", "2026-03-09 02:30 EDT"},
		},
		{
			// 01:30 happens twice on 1 November: clocks go from 02:00
			// back to 01:00. That day's digest still goes once.
			name: "daily in the repeated hour",
			s:    Schedule{Settings: Settings{Cadence: CadenceDaily, Minute: 60 + 30}, Location: ny},
			from: time.Date(2026, 10, 31, 0, 0, 0, 0, ny), to: time.Date(2026, 11, 2, 23, 59, 0, 0, ny),
			want: []string{"2026-10-31 01:30 EDT", "2026-11-01 01:30 EDT", "2026-11-02 01:30 EST"},
		},
		{
			name: "weekly on Monday as clocks go forward on Sunday",
			s:    Schedule{Settings: Settings{Cadence: CadenceWeekly, Minute: 8 * 60, Weekday: time.Monday}, Location: london},
			from: time.Date(2026, 3, 22, 0, 0, 0, 0, london), to: time.Date(2026, 4, 6, 23, 59, 0, 0, london),
			want: []string{"2026-03-23 08:00 GMT", "2026-03-30 08:00 BST", "2026-04-06 08:00 BST"},
		},
		{
			// Sunday 01:30 doesn't exist in London on 29 March.
			name: "weekly in the skipped hour",
			s:    Schedule{Settings: Settings{Cadence: CadenceWeekly, Minute: 60 + 30, Weekday: time.Sunday}, Location: london},
			from: time.Date(2026, 3, 21, 0, 0, 0, 0, london), to: time.Date(2026, 4, 5, 23, 59, 0, 0, london),
			want: []string{"2026-03-22 01:30 GMT", "2026-03-29 02:30 BST", "2026-04-05 01:30 BST"},
		},
		{
			// Sunday 01:30 happens twice in London on 25 October.
			name: "weekly in the repeated hour",
			s:    Schedule{Settings: Settings{Cadence: CadenceWeekly, Minute: 60 + 30, Weekday: time.Sunday}, Location: london},
			from: time.Date(2026, 10, 17, 0, 0, 0, 0, london), to: time.Date(2026, 11, 1, 23, 59, 0, 0, london),
			want: []string{"2026-10-18 01:30 BST", "2026-10-25 01:30 BST", "2026-11-01 01:30 GMT"},
		},
		{
			// Chile's clocks go forward at midnight: 00:30 doesn't exist on
			// 6 September 2026.
			name: "daily in a skipped hour at midnight",
			s:    Schedule{Settings: Settings{Cadence: CadenceDaily, Minute: 30}, Location: santiago},
			from: time.Date(2026, 9, 4, 12, 0, 0, 0, santiago), to: time.Date(2026, 9, 7, 12, 0, 0, 0, santiago),
			want: []string{"2026-09-05 00:30 -04", "2026-09-06 01:30 -03", "2026-09-07 00:30 -03"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, step := range []time.Duration{time.Minute, 5 * time.Minute, 7 * time.Minute, time.Hour} {
				got := simulate(t, tc.s, tc.from, tc.to, step)
				if step == time.Minute {
					wantSends(t, tc.s.Location, got, tc.want...)
				} else if len(got) != len(tc.want) {
					t.Errorf("stepping %s: %d digests, want %d", step, len(got), len(tc.want))
				}
				// Each send time's Next is the following one.
				for i := 0; i+1 < len(got); i++ {
					if next, _ := tc.s.Next(got[i]); !next.Equal(got[i+1]) {
						t.Errorf("Next(%s) = %s, want %s", got[i], next, got[i+1])
					}
				}
			}
		})
	}
}

// TestScheduleLastAndNext covers Last and Next at and around a send time,
// and an off digest.
func TestScheduleLastAndNext(t *testing.T) {
	utc := time.UTC
	s := Schedule{Settings: DefaultTeamSettings, Location: utc}
	monday := time.Date(2026, 11, 16, 8, 0, 0, 0, utc)
	if last, _ := s.Last(monday); !last.Equal(monday) {
		t.Errorf("Last at the send time = %s, want it", last)
	}
	if last, _ := s.Last(monday.Add(-time.Second)); !last.Equal(monday.AddDate(0, 0, -7)) {
		t.Errorf("Last just before = %s, want the week before", last)
	}
	if next, _ := s.Next(monday); !next.Equal(monday.AddDate(0, 0, 7)) {
		t.Errorf("Next at the send time = %s, want a week later", next)
	}
	if next, _ := s.Next(monday.Add(-time.Second)); !next.Equal(monday) {
		t.Errorf("Next just before = %s, want it", next)
	}
	off := Schedule{Settings: Settings{Cadence: CadenceOff}, Location: utc}
	if _, ok := off.Last(monday); ok {
		t.Error("an off digest has a last send time")
	}
	if _, ok := off.Next(monday); ok {
		t.Error("an off digest has a next send time")
	}
}

// TestScheduleMonthly steps a clock across months: a monthly digest goes
// out exactly once a month, on its day of the month, or on the month's
// last day in a month without that day, February in leap years and others
// included, and across changes of clocks as a daily one does.
func TestScheduleMonthly(t *testing.T) {
	utc := time.UTC
	london := mustZone(t, "Europe/London")
	santiago := mustZone(t, "America/Santiago")
	monthly := func(day, minute int, loc *time.Location) Schedule {
		return Schedule{Settings: Settings{Cadence: CadenceMonthly, Minute: minute, Weekday: time.Monday, MonthDay: day}, Location: loc}
	}
	for _, tc := range []struct {
		name     string
		s        Schedule
		from, to time.Time
		want     []string
	}{
		{
			name: "on the 1st, across a new year",
			s:    monthly(1, 8*60, utc),
			from: time.Date(2026, 10, 15, 0, 0, 0, 0, utc), to: time.Date(2027, 2, 15, 0, 0, 0, 0, utc),
			want: []string{"2026-11-01 08:00 UTC", "2026-12-01 08:00 UTC", "2027-01-01 08:00 UTC", "2027-02-01 08:00 UTC"},
		},
		{
			name: "on the 15th",
			s:    monthly(15, 17*60+45, utc),
			from: time.Date(2026, 1, 1, 0, 0, 0, 0, utc), to: time.Date(2026, 3, 31, 0, 0, 0, 0, utc),
			want: []string{"2026-01-15 17:45 UTC", "2026-02-15 17:45 UTC", "2026-03-15 17:45 UTC"},
		},
		{
			// Each month without a 31st gets its last day's.
			name: "on the 31st, through shorter months",
			s:    monthly(31, 8*60, utc),
			from: time.Date(2026, 1, 1, 0, 0, 0, 0, utc), to: time.Date(2026, 7, 1, 0, 0, 0, 0, utc),
			want: []string{
				"2026-01-31 08:00 UTC", "2026-02-28 08:00 UTC", "2026-03-31 08:00 UTC",
				"2026-04-30 08:00 UTC", "2026-05-31 08:00 UTC", "2026-06-30 08:00 UTC",
			},
		},
		{
			name: "on the 29th, February outside a leap year",
			s:    monthly(29, 8*60, utc),
			from: time.Date(2027, 1, 1, 0, 0, 0, 0, utc), to: time.Date(2027, 3, 31, 0, 0, 0, 0, utc),
			want: []string{"2027-01-29 08:00 UTC", "2027-02-28 08:00 UTC", "2027-03-29 08:00 UTC"},
		},
		{
			name: "on the 29th, February in a leap year",
			s:    monthly(29, 8*60, utc),
			from: time.Date(2028, 1, 1, 0, 0, 0, 0, utc), to: time.Date(2028, 3, 31, 0, 0, 0, 0, utc),
			want: []string{"2028-01-29 08:00 UTC", "2028-02-29 08:00 UTC", "2028-03-29 08:00 UTC"},
		},
		{
			name: "on the 30th, February in a leap year",
			s:    monthly(30, 8*60, utc),
			from: time.Date(2028, 1, 1, 0, 0, 0, 0, utc), to: time.Date(2028, 3, 31, 0, 0, 0, 0, utc),
			want: []string{"2028-01-30 08:00 UTC", "2028-02-29 08:00 UTC", "2028-03-30 08:00 UTC"},
		},
		{
			name: "on the 1st at 08:00 as clocks go forward and back",
			s:    monthly(1, 8*60, london),
			from: time.Date(2026, 2, 15, 0, 0, 0, 0, london), to: time.Date(2026, 11, 15, 0, 0, 0, 0, london),
			want: []string{
				"2026-03-01 08:00 GMT", "2026-04-01 08:00 BST", "2026-05-01 08:00 BST", "2026-06-01 08:00 BST",
				"2026-07-01 08:00 BST", "2026-08-01 08:00 BST", "2026-09-01 08:00 BST", "2026-10-01 08:00 BST",
				"2026-11-01 08:00 GMT",
			},
		},
		{
			// 01:30 doesn't exist in London on 29 March 2026, and February
			// has no 29th in 2026.
			name: "on the 29th in the skipped hour",
			s:    monthly(29, 60+30, london),
			from: time.Date(2026, 2, 1, 0, 0, 0, 0, london), to: time.Date(2026, 4, 30, 0, 0, 0, 0, london),
			want: []string{"2026-02-28 01:30 GMT", "2026-03-29 02:30 BST", "2026-04-29 01:30 BST"},
		},
		{
			// 01:30 happens twice in London on 25 October 2026.
			name: "on the 25th in the repeated hour",
			s:    monthly(25, 60+30, london),
			from: time.Date(2026, 9, 1, 0, 0, 0, 0, london), to: time.Date(2026, 11, 30, 0, 0, 0, 0, london),
			want: []string{"2026-09-25 01:30 BST", "2026-10-25 01:30 BST", "2026-11-25 01:30 GMT"},
		},
		{
			// Chile's clocks go forward at midnight: 00:30 doesn't exist on
			// 6 September 2026, so that month's digest is at 01:30.
			name: "on the 6th in a skipped hour at midnight",
			s:    monthly(6, 30, santiago),
			from: time.Date(2026, 8, 1, 0, 0, 0, 0, santiago), to: time.Date(2026, 10, 31, 0, 0, 0, 0, santiago),
			want: []string{"2026-08-06 00:30 -04", "2026-09-06 01:30 -03", "2026-10-06 00:30 -03"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, step := range []time.Duration{time.Minute, 7 * time.Minute, time.Hour} {
				got := simulate(t, tc.s, tc.from, tc.to, step)
				if step == time.Minute {
					wantSends(t, tc.s.Location, got, tc.want...)
				} else if len(got) != len(tc.want) {
					t.Errorf("stepping %s: %d digests, want %d", step, len(got), len(tc.want))
				}
				// Each send time's Next is the following one.
				for i := 0; i+1 < len(got); i++ {
					if next, _ := tc.s.Next(got[i]); !next.Equal(got[i+1]) {
						t.Errorf("Next(%s) = %s, want %s", got[i], next, got[i+1])
					}
				}
			}
		})
	}
}

// TestScheduleMonthlyLastAndNext covers Last and Next of a monthly digest
// across the ends of months, from anywhere in a month.
func TestScheduleMonthlyLastAndNext(t *testing.T) {
	utc := time.UTC
	s := Schedule{Settings: Settings{Cadence: CadenceMonthly, Minute: 8 * 60, MonthDay: 31}, Location: utc}
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 8, 0, 0, 0, utc) }
	for _, tc := range []struct {
		at         time.Time
		last, next time.Time
	}{
		// At a send time, Last is it and Next the month after's.
		{day(2026, 2, 28), day(2026, 2, 28), day(2026, 3, 31)},
		{day(2026, 1, 31), day(2026, 1, 31), day(2026, 2, 28)},
		// Just before one, Last is the month before's.
		{day(2026, 1, 31).Add(-time.Second), day(2025, 12, 31), day(2026, 1, 31)},
		{day(2026, 3, 31).Add(-time.Second), day(2026, 2, 28), day(2026, 3, 31)},
		// From the start of a month, or its middle.
		{time.Date(2026, 3, 1, 0, 0, 0, 0, utc), day(2026, 2, 28), day(2026, 3, 31)},
		{time.Date(2026, 4, 15, 12, 0, 0, 0, utc), day(2026, 3, 31), day(2026, 4, 30)},
		{time.Date(2028, 2, 1, 0, 0, 0, 0, utc), day(2028, 1, 31), day(2028, 2, 29)},
		// From just after one, as the scheduler asks for the next.
		{day(2026, 12, 31).Add(time.Second), day(2026, 12, 31), day(2027, 1, 31)},
	} {
		if last, ok := s.Last(tc.at); !ok || !last.Equal(tc.last) {
			t.Errorf("Last(%s) = %s, want %s", tc.at, last, tc.last)
		}
		if next, ok := s.Next(tc.at); !ok || !next.Equal(tc.next) {
			t.Errorf("Next(%s) = %s, want %s", tc.at, next, tc.next)
		}
	}
	// The 1st, from the last day of a month, whatever its length.
	first := Schedule{Settings: Settings{Cadence: CadenceMonthly, Minute: 8 * 60, MonthDay: 1}, Location: utc}
	for _, at := range []time.Time{day(2026, 1, 31), day(2026, 2, 28), day(2026, 4, 30)} {
		want := time.Date(at.Year(), at.Month()+1, 1, 8, 0, 0, 0, utc)
		if next, _ := first.Next(at); !next.Equal(want) {
			t.Errorf("Next(%s) = %s, want %s", at, next, want)
		}
		if last, _ := first.Last(at); !last.Equal(time.Date(at.Year(), at.Month(), 1, 8, 0, 0, 0, utc)) {
			t.Errorf("Last(%s) = %s, want the 1st of its month", at, last)
		}
	}
}

func TestLoadTimeZone(t *testing.T) {
	for _, ok := range []string{"UTC", "Europe/London", "America/New_York", "Asia/Kolkata", "Pacific/Chatham"} {
		if _, err := LoadTimeZone(ok); err != nil {
			t.Errorf("LoadTimeZone(%q): %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Local", "Mars/Olympus_Mons", " UTC", "../../etc/passwd", "Europe/London\n"} {
		if _, err := LoadTimeZone(bad); !errors.Is(err, ErrInvalidTimeZone) {
			t.Errorf("LoadTimeZone(%q) = %v, want ErrInvalidTimeZone", bad, err)
		}
	}
}

func TestSettingsValidate(t *testing.T) {
	for _, ok := range []Settings{
		DefaultTeamSettings, {Cadence: CadenceOff, MonthDay: 1}, {Cadence: CadenceDaily, Minute: 23*60 + 59, Weekday: time.Saturday, MonthDay: 1},
		{Cadence: CadenceMonthly, MonthDay: 1}, {Cadence: CadenceMonthly, MonthDay: 31},
	} {
		if err := ok.Validate(); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	for _, bad := range []Settings{
		{Cadence: "hourly", MonthDay: 1}, {Cadence: CadenceDaily, Minute: 24 * 60, MonthDay: 1}, {Cadence: CadenceDaily, Minute: -1, MonthDay: 1},
		{Cadence: CadenceWeekly, Weekday: 7, MonthDay: 1},
		{Cadence: CadenceMonthly, MonthDay: 0}, {Cadence: CadenceMonthly, MonthDay: 32}, {Cadence: CadenceWeekly, MonthDay: -1},
	} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("%+v: %v, want ErrInvalidSettings", bad, err)
		}
	}
}

// TestSettingsSameSendTimes: only a change that moves a digest's send
// times counts, so saving a field its cadence doesn't use, such as a
// weekly digest's day of the month, doesn't restart its schedule.
func TestSettingsSameSendTimes(t *testing.T) {
	weekly := DefaultTeamSettings
	with := func(f func(*Settings)) Settings {
		s := weekly
		f(&s)
		return s
	}
	for _, tc := range []struct {
		name string
		a, b Settings
		want bool
	}{
		{"the same", weekly, weekly, true},
		{"a weekly digest's day of the month", weekly, with(func(s *Settings) { s.MonthDay = 15 }), true},
		{"a weekly digest's weekday", weekly, with(func(s *Settings) { s.Weekday = time.Tuesday }), false},
		{"the time of day", weekly, with(func(s *Settings) { s.Minute = 9 * 60 }), false},
		{"the cadence", weekly, with(func(s *Settings) { s.Cadence = CadenceMonthly }), false},
		{"a daily digest's weekday", with(func(s *Settings) { s.Cadence = CadenceDaily }),
			with(func(s *Settings) { s.Cadence, s.Weekday = CadenceDaily, time.Friday }), true},
		{"a monthly digest's weekday", with(func(s *Settings) { s.Cadence = CadenceMonthly }),
			with(func(s *Settings) { s.Cadence, s.Weekday = CadenceMonthly, time.Friday }), true},
		{"a monthly digest's day of the month", with(func(s *Settings) { s.Cadence = CadenceMonthly }),
			with(func(s *Settings) { s.Cadence, s.MonthDay = CadenceMonthly, 2 }), false},
		{"an off digest's time of day", with(func(s *Settings) { s.Cadence = CadenceOff }),
			with(func(s *Settings) { s.Cadence, s.Minute = CadenceOff, 0 }), true},
	} {
		if got := tc.a.sameSendTimes(tc.b); got != tc.want {
			t.Errorf("%s: sameSendTimes = %t, want %t", tc.name, got, tc.want)
		}
		if got := tc.b.sameSendTimes(tc.a); got != tc.want {
			t.Errorf("%s, the other way round: sameSendTimes = %t, want %t", tc.name, got, tc.want)
		}
	}
}

// TestScheduleChangedAt: a change that moves a digest's send times counts
// from when it's made, unless it keeps the latest send time, in which case
// it counts from just before that, and one that doesn't move them doesn't
// count.
func TestScheduleChangedAt(t *testing.T) {
	weekly := DefaultTeamSettings
	daily := weekly
	daily.Cadence = CadenceDaily
	nine := weekly
	nine.Minute = 9 * 60
	off := weekly
	off.Cadence = CadenceOff
	// Monday 14 December 2026.
	at := func(hour, minute int) time.Time { return time.Date(2026, 12, 14, hour, minute, 0, 0, time.UTC) }
	justBefore := func(t time.Time) *time.Time { t = t.Add(-time.Microsecond); return &t }
	ptr := func(t time.Time) *time.Time { return &t }
	for _, tc := range []struct {
		name   string
		from   Settings
		fromTZ string
		to     Settings
		toTZ   string
		now    time.Time
		want   *time.Time
	}{
		{"the same", weekly, "UTC", weekly, "UTC", at(8, 3), nil},
		{"a field its cadence doesn't use", weekly, "UTC", func() Settings { s := weekly; s.MonthDay = 9; return s }(), "UTC", at(8, 3), nil},
		{"weekly made daily at the same time", weekly, "UTC", daily, "UTC", at(8, 3), justBefore(at(8, 0))},
		{"UTC made Europe/London in winter", daily, "UTC", daily, "Europe/London", at(8, 3), justBefore(at(8, 0))},
		{"a later time of day", weekly, "UTC", nine, "UTC", at(10, 0), ptr(at(10, 0))},
		{"a time zone an hour behind", daily, "UTC", daily, "Atlantic/Cape_Verde", at(10, 0), ptr(at(10, 0))},
		{"made weekly from daily on another day", daily, "UTC", func() Settings { s := weekly; s.Weekday = time.Tuesday; return s }(),
			"UTC", at(8, 3), ptr(at(8, 3))},
		{"turned on", off, "UTC", weekly, "UTC", at(8, 3), ptr(at(8, 3))},
		{"turned off", weekly, "UTC", off, "UTC", at(8, 3), ptr(at(8, 3))},
	} {
		got := scheduleChangedAt(tc.from, tc.fromTZ, tc.to, tc.toTZ, tc.now)
		if (got == nil) != (tc.want == nil) || (got != nil && !got.Equal(*tc.want)) {
			t.Errorf("%s: scheduleChangedAt = %v, want %v", tc.name, got, tc.want)
		}
	}
}
