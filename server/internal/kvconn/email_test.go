package kvconn

import (
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/notify"
)

func TestSomeOf(t *testing.T) {
	t.Parallel()
	for want, names := range map[string][]string{
		"": nil, "A": {"A"}, "A, B, C, D, E": {"A", "B", "C", "D", "E"},
		"A, B, C, D, E and 1 more": {"A", "B", "C", "D", "E", "F"}, "A, B, C, D, E and 2 more": {"A", "B", "C", "D", "E", "F", "G"},
	} {
		if got := someOf(names); got != want {
			t.Errorf("%v: %q, want %q", names, got, want)
		}
	}
}

func TestRotationsFailing(t *testing.T) {
	t.Parallel()
	now := time.Now()
	later := now.Add(time.Second)
	for _, tc := range []struct {
		r    Rotations
		due  bool
		next *time.Time
	}{
		{Rotations{Bindings: 1}, false, nil},
		{Rotations{Bindings: 1, NextAt: &now}, true, nil},
		{Rotations{Bindings: 1, NextAt: &later}, false, &later},
	} {
		d := tc.r.Failing(notify.CheckFailingData{Stops: "x"}, now)
		if d.Bindings != 1 || d.Stops != "x" || d.RotationDue != tc.due || d.NextRotationAt != tc.next {
			t.Errorf("%+v: %+v", tc.r, d)
		}
	}
}
