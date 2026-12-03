package extraaddress

import (
	"testing"
	"time"
)

// TestDescribeSchedule: the first notice says when the digest goes out in
// words, and a monthly one on a day some months don't have says it goes
// out on the month's last day then.
func TestDescribeSchedule(t *testing.T) {
	const off = "Only when a Team owner sends it: its schedule is off"
	for _, tc := range []struct {
		cadence  string
		weekday  time.Weekday
		monthDay int
		want     string
	}{
		{"off", time.Monday, 1, off},
		{"daily", time.Monday, 1, "Daily, at 08:00 (Europe/London)"},
		{"weekly", time.Monday, 1, "Weekly, on Mondays at 08:00 (Europe/London)"},
		{"monthly", time.Monday, 1, "Monthly, on the 1st at 08:00 (Europe/London)"},
		{"monthly", time.Monday, 2, "Monthly, on the 2nd at 08:00 (Europe/London)"},
		{"monthly", time.Monday, 3, "Monthly, on the 3rd at 08:00 (Europe/London)"},
		{"monthly", time.Monday, 11, "Monthly, on the 11th at 08:00 (Europe/London)"},
		{"monthly", time.Monday, 12, "Monthly, on the 12th at 08:00 (Europe/London)"},
		{"monthly", time.Monday, 13, "Monthly, on the 13th at 08:00 (Europe/London)"},
		{"monthly", time.Monday, 22, "Monthly, on the 22nd at 08:00 (Europe/London)"},
		{"monthly", time.Monday, 28, "Monthly, on the 28th at 08:00 (Europe/London)"},
		{"monthly", time.Monday, 29, "Monthly, on the 29th, or the month’s last day, at 08:00 (Europe/London)"},
		{"monthly", time.Monday, 31, "Monthly, on the 31st, or the month’s last day, at 08:00 (Europe/London)"},
	} {
		if got := describeSchedule(tc.cadence, 8*60, tc.weekday, tc.monthDay, "Europe/London", off); got != tc.want {
			t.Errorf("describeSchedule(%s, %d) = %q, want %q", tc.cadence, tc.monthDay, got, tc.want)
		}
	}
}
