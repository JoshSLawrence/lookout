package httpapi_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/paralleltest"
)

// serialTests run one at a time, before the parallel ones.
var serialTests = paralleltest.Serial{
	"TestAuditExportsDontStallTheAPI":             "measures how quickly other requests are answered while downloads run: beside other tests, it'd measure those too",
	"TestSyncTimeoutIsRecorded":                   "its sync has 200ms to reach the stalled Graph call before it times out, which a busy machine may not manage",
	"TestRereadWaitsForSync":                      "gives a re-read 300ms to start waiting for a sync before it finishes one, so that it's the wait that's tested",
	"TestExtraDigestVersionChangeBetweenVersions": "gives the scheduler 500ms to be between an Organization's two digests, which lasts 1.5s, before it makes the change",

	"TestLiveMasterList":              liveWhy,
	"TestLiveClaim":                   liveWhy,
	"TestLiveRotation":                liveWhy,
	"TestLiveCleanupAndBrokenBinding": liveWhy,
	"TestLiveSelfRotation":            liveWhy,
	"TestLiveSecretFallback":          liveWhy,
	"TestLiveLongestDisplayName":      liveWhy,
}

// liveWhy is why the opt-in tests against a real Entra tenant are serial.
const liveWhy = "changes or reads the one real test tenant that the other live tests change"

// TestEveryTestIsParallel checks that each of the package's tests runs beside
// the others, so that they stay quick as there are more, or is in serialTests.
func TestEveryTestIsParallel(t *testing.T) {
	t.Parallel()
	paralleltest.Check(t, serialTests, "parallel")
}

// The slot guard finds a test above that holds slots, by the test's name,
// whatever its subtests are called, and only until it releases them.
func TestSlotGuard(t *testing.T) {
	t.Parallel()
	g := newSlotGuard(map[string]string{"TestOwner": "why"})
	for _, name := range []string{"TestP", "TestOwner", "TestR/a/b", "TestS/a"} {
		g.hold(name)
	}
	for name, want := range map[string]string{
		"TestP":            "", // not above itself
		"TestP/sub":        "TestP",
		"TestP/x/y":        "TestP", // a subtest called x/y
		"TestP/sub/deeper": "TestP",
		"TestPX/sub":       "", // a prefix of its name isn't a parent
		"TestQ/sub":        "",
		"TestOwner/sub":    "",
		"TestR/a/b/c":      "TestR/a/b", // a held subtest called a/b
		"TestR/a":          "",
		// a beside a/b is taken for a/b's parent: it fails, but never waits.
		"TestS/a/b": "TestS/a",
	} {
		if got := g.heldAbove(name); got != want {
			t.Errorf("above %q: %q, want %q", name, got, want)
		}
	}
	g.hold("TestP")
	g.release("TestP")
	if got := g.heldAbove("TestP/sub"); got != "TestP" {
		t.Errorf("once TestP releases one of two holds: %q", got)
	}
	g.release("TestP")
	if got := g.heldAbove("TestP/sub"); got != "" {
		t.Errorf("once TestP releases its slots: %q", got)
	}
}

// TestSlotGuardIsWired checks that parallel tells the guard its test holds a
// slot, and that holdHarnesses asks it: a subtest of a test that called
// parallel fails at once when it takes a slot of its own.
func TestSlotGuardIsWired(t *testing.T) {
	parallel(t)
	t.Run("sub", func(t *testing.T) {
		f := &fatalCatcher{TB: t}
		func() {
			defer func() {
				if r := recover(); r != nil && r != f {
					panic(r)
				}
			}()
			holdHarnesses(f, 1)
		}()
		if !strings.Contains(f.fatal, "TestSlotGuardIsWired holds a harness slot") {
			t.Errorf("holdHarnesses, under a test that called parallel: fatal %q, want it to fail at once", f.fatal)
		}
	})
}

// fatalCatcher is a test whose Fatalf records why and panics with itself,
// for a test to recover, so that a test can expect another to fail.
type fatalCatcher struct {
	testing.TB
	fatal string
}

func (f *fatalCatcher) Fatalf(format string, args ...any) {
	f.fatal = fmt.Sprintf(format, args...)
	panic(f)
}

// TestSlotOwnersAreTests checks that each of slotOwners is one of the
// package's tests, so that an owner that's gone is removed.
func TestSlotOwnersAreTests(t *testing.T) {
	t.Parallel()
	paralleltest.CheckTests(t, "slotOwners", slices.Sorted(maps.Keys(slotOwners))...)
}
