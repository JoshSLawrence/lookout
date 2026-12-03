package perftest

import (
	"fmt"
	"testing"
	"time"
)

// recorder is a test of the given name that records what it's told.
type recorder struct {
	testing.TB
	name string
	got  string
}

func (r *recorder) Helper()      {}
func (r *recorder) Name() string { return r.name }
func (r *recorder) Logf(f string, args ...any) {
	r.got += "log: " + fmt.Sprintf(f, args...)
}
func (r *recorder) Errorf(f string, args ...any) {
	r.got += "error: " + fmt.Sprintf(f, args...)
}
func (r *recorder) Fatalf(f string, args ...any) {
	r.got += "fatal: " + fmt.Sprintf(f, args...)
	panic(r)
}

func TestCheckBudget(t *testing.T) {
	t.Parallel()
	const budget = 200 * time.Millisecond
	for _, tc := range []struct {
		name string
		race bool
		took time.Duration
		want string
	}{
		{"TestListPerformance", false, budget, ""},
		{"TestListPerformance/by_name", true, budget, ""},
		{"TestListPerformance/by_name", false, budget + 1, "log: the page took 200.000001ms, over the 200ms budget but within 3 times it, 600ms, so it passes: a busy machine can slow it that much. If it's over in a run with nothing else going on, look at its query plan"},
		{"TestListPerformance/by_name", false, Tolerance * budget, "log: the page took 600ms, over the 200ms budget but within 3 times it, 600ms, so it passes: a busy machine can slow it that much. If it's over in a run with nothing else going on, look at its query plan"},
		{"TestListPerformance/by_name", false, Tolerance*budget + 1, "error: the page took 600.000001ms, more than 3 times its 200ms budget, 600ms: look at its query plan with EXPLAIN ANALYZE, or for what else slowed this machine"},
		{"TestListPerformance/by_name", true, budget + 1, "log: the page took 200.000001ms, over the 200ms budget, which the run without the race detector enforces"},
		{"TestListPerformance/by_name", true, Tolerance*budget + 1, "log: the page took 600.000001ms, over the 200ms budget, which the run without the race detector enforces"},
		{"TestList/Performance", false, 0, "fatal: TestList has a budget, so end its name in Performance: `mise run test:go` enforces only those tests' budgets"},
	} {
		r := &recorder{TB: t, name: tc.name}
		func() {
			defer func() {
				if v := recover(); v != nil && v != any(r) {
					panic(v)
				}
			}()
			checkBudget(r, tc.race, "the page", tc.took, budget)
		}()
		if r.got != tc.want {
			t.Errorf("%s, race detector %t, %s: got %q, want %q", tc.name, tc.race, tc.took, r.got, tc.want)
		}
	}
}
