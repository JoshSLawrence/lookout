package httpapi_test

import (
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

// slotOwners take harness slots for harnesses of their own, and have subtests
// that take slots too.
var slotOwners = paralleltest.Owners{
	"TestEntraHealthEmailOfAWorkerThatWasDown": "makes two harnesses itself, sc's and hourly's, beside its subtests'",
}

// TestNoTestHoldsASlotItsSubtestsWaitFor checks that no test holds harness
// slots that it doesn't use while its subtests wait for theirs: enough such
// tests would hold every slot, and the package would deadlock until it timed
// out (#290).
func TestNoTestHoldsASlotItsSubtestsWaitFor(t *testing.T) {
	t.Parallel()
	paralleltest.CheckHeldSlots(t, slotOwners, "parallel", "holdHarnesses")
}
