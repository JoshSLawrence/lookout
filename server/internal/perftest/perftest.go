// Package perftest checks how long queries take. The race detector slows a
// test several times over, and other tests' work slows it more, so what it
// takes then says little of what it'd take in a deployment.
// `mise run test:go`, locally and in CI, runs the performance tests again
// without the race detector, and alone, and only then do their budgets count.
// It finds them by their packages' tests importing this package, and their
// names ending in Performance.
//
// Even then a busy machine or a shared CI runner can slow a query past its
// budget with no change to it, so a budget fails a test only when a query
// takes Tolerance times as long. Over the budget but within that, it logs.
// What catches a slower plan is the tests' checks of the query plan
// (EXPLAIN): a timing only backs them up.
package perftest

import (
	"strings"
	"testing"
	"time"
)

// Tolerance is how many times its budget a query may take, logged, before
// it fails the test.
const Tolerance = 3

// CheckBudget logs if what took longer than its budget, and fails the test if
// it took more than Tolerance times that. Under the race detector it only
// logs. The test's name must end in Performance, so that it's one of those
// run again without it.
func CheckBudget(t testing.TB, what string, took, budget time.Duration) {
	t.Helper()
	checkBudget(t, raceDetector, what, took, budget)
}

func checkBudget(t testing.TB, race bool, what string, took, budget time.Duration) {
	t.Helper()
	if name, _, _ := strings.Cut(t.Name(), "/"); !strings.HasSuffix(name, "Performance") {
		t.Fatalf("%s has a budget, so end its name in Performance: `mise run test:go` enforces only those tests' budgets", name)
	}
	if took <= budget {
		return
	}
	if race {
		t.Logf("%s took %s, over the %s budget, which the run without the race detector enforces", what, took, budget)
		return
	}
	limit := Tolerance * budget
	if took <= limit {
		t.Logf("%s took %s, over the %s budget but within %d times it, %s, so it passes: a busy machine can slow it that much. If it's over in a run with nothing else going on, look at its query plan", what, took, budget, Tolerance, limit)
		return
	}
	t.Errorf("%s took %s, more than %d times its %s budget, %s: look at its query plan with EXPLAIN ANALYZE, or for what else slowed this machine", what, took, Tolerance, budget, limit)
}
