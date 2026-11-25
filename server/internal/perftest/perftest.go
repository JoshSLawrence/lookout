// Package perftest checks how long queries take. The race detector slows a
// test several times over, and other tests' work slows it more, so what it
// takes then says little of what it'd take in a deployment.
// `mise run test:go`, locally and in CI, runs the performance tests again
// without the race detector, and alone, and only then do their budgets count.
// It finds them by their packages' tests importing this package, and their
// names ending in Performance.
package perftest

import (
	"strings"
	"testing"
	"time"
)

// CheckBudget fails the test if what took longer than its budget. Under the
// race detector it logs that instead. The test's name must end in
// Performance, so that it's one of those run again without it.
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
	t.Errorf("%s took %s, over the %s budget", what, took, budget)
}
