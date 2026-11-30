package bindings

import (
	"testing"
	"time"
)

// TestExpiredCleanupLeaseOutlastsTheJob: a cleanup job's lease on what it
// took outlasts the job, its calls to Entra and recording what they did, by
// more than a minute, so a job that's still running never loses a client
// secret to the next, and the margin can't be lost by changing one of them.
func TestExpiredCleanupLeaseOutlastsTheJob(t *testing.T) {
	job := (&CleanUpExpiredWorker{}).Timeout(nil)
	if job != ExpiredCleanupTimeout+time.Minute {
		t.Errorf("the job may run for %s, want ExpiredCleanupTimeout and a minute to record", job)
	}
	if ExpiredCleanupTimeout+time.Minute+time.Minute >= expiredCleanupLease {
		t.Errorf("the lease lasts %s: not more than a minute past the job's %s", expiredCleanupLease, job)
	}
	// Recording, every try and the waits between them, fits in its minute.
	waits, wait := time.Duration(0), recordWait
	for range recordTries - 1 {
		waits += wait
		wait *= 2
	}
	if waits >= expiredRecordTimeout/2 {
		t.Errorf("recording waits %s between its tries, of its %s", waits, expiredRecordTimeout)
	}
}
