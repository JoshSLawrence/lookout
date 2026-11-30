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

// TestLowerFirstKeepsProperNouns: lowerFirst lowercases a sentence's first
// letter to follow a colon, but never a proper noun's.
func TestLowerFirstKeepsProperNouns(t *testing.T) {
	for in, want := range map[string]string{
		"It's exempt, so it stays.":       "it's exempt, so it stays.",
		"A Rotation binding manages it.":  "a Rotation binding manages it.",
		"Lookout hasn't detected it yet.": "Lookout hasn't detected it yet.",
		"Microsoft Graph didn't answer.":  "Microsoft Graph didn't answer.",
		"Entra says it never expires.":    "Entra says it never expires.",
		"":                                "",
	} {
		if got := lowerFirst(in); got != want {
			t.Errorf("lowerFirst(%q) = %q, want %q", in, got, want)
		}
	}
}
