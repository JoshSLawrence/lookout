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
	for _, ok := range []Settings{DefaultTeamSettings, {Cadence: CadenceOff}, {Cadence: CadenceDaily, Minute: 23*60 + 59, Weekday: time.Saturday}} {
		if err := ok.Validate(); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	for _, bad := range []Settings{{Cadence: "hourly"}, {Cadence: CadenceDaily, Minute: 24 * 60}, {Cadence: CadenceDaily, Minute: -1}, {Cadence: CadenceWeekly, Weekday: 7}} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("%+v: %v, want ErrInvalidSettings", bad, err)
		}
	}
}
