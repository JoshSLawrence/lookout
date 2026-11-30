package bindings

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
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

// TestReadFailureSaysWhatHappened: a failed read of the app registration
// says what happened, first a token request that failed, whatever its
// problem, so Conditional Access, a code Entra says to retry and a token
// endpoint Lookout can't reach all say so; and what to do, should Lookout
// not try again.
func TestReadFailureSaysWhatHappened(t *testing.T) {
	const token = "Lookout couldn't get a token for the Entra connection, to read the app registration"
	for _, tc := range []struct {
		name       string
		err        error
		what, next string
	}{
		{"Conditional Access", &azure.ConnectionError{Problem: azure.ProblemFailed, Status: 400, TokenRequest: true},
			token, azure.ProblemFailed.Advice()},
		{"a code Entra says to retry", &azure.ConnectionError{Problem: azure.ProblemFailed, Status: 400, Retryable: true, TokenRequest: true},
			token, azure.ProblemFailed.Advice()},
		{"the token endpoint unreachable", &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: errors.New("dial tcp: timeout"), TokenRequest: true},
			token, azure.ProblemUnreachable.Advice()},
		{"a client secret Entra rejects", &azure.ConnectionError{Problem: azure.ProblemInvalidSecret, Status: 401},
			token, azure.ProblemInvalidSecret.Advice()},
		{"a 503", &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: &azure.GraphError{Status: 503}},
			"Microsoft Graph failed when Lookout read the app registration", "Ask again in a few minutes."},
		{"a 429", &azure.GraphError{Status: 429, Code: "TooManyRequests"},
			"Microsoft Graph was too busy to answer Lookout's read of the app registration", "Ask again in a few minutes."},
		{"a 408", &azure.GraphError{Status: 408},
			"Microsoft Graph was too busy to answer Lookout's read of the app registration", "Ask again in a few minutes."},
		{"consent missing", &azure.ConnectionError{Problem: azure.ProblemConsentMissing, Err: &azure.GraphError{Status: 403}},
			"Microsoft Graph refused to let the Entra connection read the app registration", azure.ProblemConsentMissing.Advice()},
		{"another 4xx", &azure.GraphError{Status: 401, Code: "InvalidAuthenticationToken"},
			"Microsoft Graph refused Lookout's read of the app registration", "Ask an Organization admin to test the Entra connection, then ask again."},
		{"no answer", &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: errors.New("dial tcp: timeout")},
			"Microsoft Graph didn't answer when Lookout read the app registration", "Check that Lookout can reach Microsoft Graph, then ask again."},
		{"a context that ended", fmt.Errorf("read: %w", errors.New("context deadline exceeded")),
			"Microsoft Graph didn't answer when Lookout read the app registration", "Check that Lookout can reach Microsoft Graph, then ask again."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if what, next := readFailure(&readError{err: tc.err}); what != tc.what || next != tc.next {
				t.Errorf("readFailure says %q, then %q; want %q, then %q", what, next, tc.what, tc.next)
			}
		})
	}
}

// TestNothingToCleanUpSaysWhy: refusing a request that has nothing to
// clean up says why: one client secret's reason whole, or how many were
// left for each reason, the most first.
func TestNothingToCleanUpSaysWhy(t *testing.T) {
	skipped := func(reasons ...ExpiredSkip) *NothingToCleanUpError {
		e := &NothingToCleanUpError{}
		for _, r := range reasons {
			e.Skipped = append(e.Skipped, ExpiredSkipped{Reason: r})
		}
		return e
	}
	for _, tc := range []struct {
		err  *NothingToCleanUpError
		want string
	}{
		{skipped(), "None of these can be cleaned up now."},
		{skipped(SkipExempt), "This client secret can't be cleaned up. It's exempt, so it stays. Remove the exemption, then ask again."},
		{skipped(SkipManaged, SkipExempt, SkipExempt), "None of these can be cleaned up now: 2 are exempt and 1 is managed by a Rotation binding."},
		{skipped(SkipGone, SkipRunning, SkipNotExpired, SkipNotExpired),
			"None of these can be cleaned up now: 2 haven't expired, 1 is already being cleaned up and 1 is no longer in Entra."},
		{skipped(SkipNoExpiry, SkipNoExpiry, SkipManaged, SkipManaged, SkipOrphaned, SkipAttempted, SkipExpiredRecently),
			"None of these can be cleaned up now: 2 are managed by Rotation bindings, 2 never expire, 1 is an orphaned client secret, " +
				"1 may be an unfinished rotation's and 1 expired less than 5 minutes ago."},
	} {
		if got := tc.err.Message(); got != tc.want {
			t.Errorf("says %q, want %q", got, tc.want)
		}
	}
}
