package bindings

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/db/dbq"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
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
// endpoint Lookout can't reach all say so; how it ends a sentence about a
// removePassword Microsoft Graph didn't confirm, without naming Microsoft
// Graph twice; and what to do, should Lookout not try again.
func TestReadFailureSaysWhatHappened(t *testing.T) {
	const token = "Lookout couldn't get a token for the Entra connection, to read the app registration"
	for _, tc := range []struct {
		name string
		err  error
		want readFailureText
	}{
		{"Conditional Access", &azure.ConnectionError{Problem: azure.ProblemFailed, Status: 400, TokenRequest: true},
			readFailureText{token, token, azure.ProblemFailed.Advice()}},
		{"a code Entra says to retry", &azure.ConnectionError{Problem: azure.ProblemFailed, Status: 400, Retryable: true, TokenRequest: true},
			readFailureText{token, token, azure.ProblemFailed.Advice()}},
		{"the token endpoint unreachable", &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: errors.New("dial tcp: timeout"), TokenRequest: true},
			readFailureText{token, token, azure.ProblemUnreachable.Advice()}},
		{"a client secret Entra rejects", &azure.ConnectionError{Problem: azure.ProblemInvalidSecret, Status: 401},
			readFailureText{token, token, azure.ProblemInvalidSecret.Advice()}},
		{"a 503", &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: &azure.GraphError{Status: 503}},
			readFailureText{"Microsoft Graph failed when Lookout read the app registration",
				"the read of the app registration failed", "Ask again in a few minutes."}},
		{"a 429", &azure.GraphError{Status: 429, Code: "TooManyRequests"},
			readFailureText{"Microsoft Graph was too busy to answer Lookout's read of the app registration",
				"was too busy to answer the read of the app registration", "Ask again in a few minutes."}},
		{"a 408", &azure.GraphError{Status: 408},
			readFailureText{"Microsoft Graph was too busy to answer Lookout's read of the app registration",
				"was too busy to answer the read of the app registration", "Ask again in a few minutes."}},
		{"consent missing", &azure.ConnectionError{Problem: azure.ProblemConsentMissing, Err: &azure.GraphError{Status: 403}},
			readFailureText{"Microsoft Graph refused to let the Entra connection read the app registration",
				"refused to let the Entra connection read the app registration", azure.ProblemConsentMissing.Advice()}},
		{"another 4xx", &azure.GraphError{Status: 401, Code: "InvalidAuthenticationToken"},
			readFailureText{"Microsoft Graph refused Lookout's read of the app registration",
				"refused the read of the app registration", "Ask an Organization admin to test the Entra connection, then ask again."}},
		{"no answer", &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: errors.New("dial tcp: timeout")},
			readFailureText{"Microsoft Graph didn't answer when Lookout read the app registration",
				"the read of the app registration went unanswered", "Check that Lookout can reach Microsoft Graph, then ask again."}},
		{"a context that ended", fmt.Errorf("read: %w", errors.New("context deadline exceeded")),
			readFailureText{"Microsoft Graph didn't answer when Lookout read the app registration",
				"the read of the app registration went unanswered", "Check that Lookout can reach Microsoft Graph, then ask again."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := readFailure(&readError{err: tc.err})
			if got != tc.want {
				t.Errorf("readFailure says %+v; want %+v", got, tc.want)
			}
			if after := "Microsoft Graph didn't confirm that it deleted it, and then " + got.after; strings.Count(after, "Microsoft Graph") != 1 {
				t.Errorf("after a removePassword, it reads %q, naming Microsoft Graph twice", after)
			}
		})
	}
}

// TestNothingToCleanUpSaysWhy: refusing a request that has nothing to
// clean up says why: one client secret's reason whole, or how many were
// left for each reason, the most first, each with its next step.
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
		{skipped(SkipManaged, SkipExempt, SkipExempt),
			"None of these can be cleaned up now. 2 are exempt: remove their exemptions, then ask again. 1 is managed by a Rotation binding, which looks after it."},
		{skipped(SkipGone, SkipRunning, SkipRunning, SkipRunning, SkipNotExpired, SkipNotExpired),
			"None of these can be cleaned up now. 3 are already being cleaned up: reload the app registration in a minute. " +
				"2 haven't expired, so they may still be in use. 1 is no longer in Entra, as of Lookout's last read."},
		{skipped(SkipNoExpiry, SkipNoExpiry, SkipManaged, SkipManaged, SkipOrphaned, SkipAttempted, SkipExpiredRecently),
			"None of these can be cleaned up now. 2 are managed by Rotation bindings, which look after them. " +
				"2 never expire, so they may still be in use. 1 is an orphaned client secret, which Orphan handling looks after. " +
				"1 may belong to an unfinished rotation: try again once it's done. 1 expired less than 5 minutes ago: try again in a few minutes."},
		{skipped(SkipExempt, SkipRunning, SkipNotExpired, SkipNoExpiry, SkipGone, SkipOrphaned, SkipAttempted, SkipAttempted,
			SkipOrphaned, SkipExpiredRecently, SkipExpiredRecently, SkipNoExpiry, SkipNotExpired, SkipGone, SkipRunning, SkipExempt),
			"None of these can be cleaned up now. 2 are exempt: remove their exemptions, then ask again. 2 are orphaned client secrets, which Orphan handling looks after. " +
				"2 may belong to unfinished rotations: try again once they're done. 2 are already being cleaned up: reload the app registration in a minute. " +
				"2 haven't expired, so they may still be in use. 2 never expire, so they may still be in use. " +
				"2 expired less than 5 minutes ago: try again in a few minutes. 2 are no longer in Entra, as of Lookout's last read."},
		{skipped(SkipExempt, SkipRunning),
			"None of these can be cleaned up now. 1 is exempt: remove the exemption, then ask again. " +
				"1 is already being cleaned up: reload the app registration in a minute."},
		{skipped(SkipNotExpired, SkipNoExpiry, SkipExpiredRecently),
			"None of these can be cleaned up now. 1 hasn't expired, so it may still be in use. 1 never expires, so it may still be in use. " +
				"1 expired less than 5 minutes ago: try again in a few minutes."},
	} {
		if got := tc.err.Message(); got != tc.want {
			t.Errorf("says %q, want %q", got, tc.want)
		}
	}
}

// TestEveryCheckSaysWhy: every error the job's checks can fail with, each
// that Rotatable returns for any app registration and write mode, and those
// of the person's access, says why in its own words, both on the row and
// as why Lookout stopped, and neither blames Microsoft Graph, which a check
// never asks, nor falls through to the words for an unexpected error.
func TestEveryCheckSaysWhy(t *testing.T) {
	team, now := uuid.New(), time.Now()
	modes := []*string{nil}
	for _, m := range []azure.WriteMode{azure.WriteModeTenantWide, azure.WriteModeOwnedOnly, azure.WriteModeReadOnly, azure.WriteModeInsufficient} {
		modes = append(modes, new(string(m)))
	}
	errs := []error{
		tenancy.ErrForbidden, tenancy.ErrNotFound, ErrNotClaimed,
		leftAlone(SkipExempt.Rechecked(), SkipExempt.because()), leftAlone(SkipGone.Message(), SkipGone.because()),
	}
	for connection := range 4 {
		for _, claimed := range []*uuid.UUID{nil, &team} {
			for _, deleted := range []*time.Time{nil, &now} {
				for _, mode := range modes {
					for _, owner := range []bool{false, true} {
						app := dbq.AppRegistrationView{
							IsEntraConnection: connection == 1, IsMailConnection: connection == 2, IsKeyVaultConnection: connection == 3,
							TeamID: claimed, DeletedInEntraAt: deleted, LookoutIsOwner: owner,
						}
						if err := Rotatable(app, mode); err != nil {
							errs = append(errs, err)
						}
					}
				}
			}
		}
	}
	for _, err := range errs {
		target := &expiredTarget{err: err}
		if why := stopReason(target); why == whyUnexpected || strings.Contains(why, "Microsoft Graph") {
			t.Errorf("%v: stopping says %q", err, why)
		}
		if message := describeExpired(target, "LOOKOUT_MASTER_KEYS"); strings.Contains(message, whyUnexpected) ||
			strings.Contains(message, "Microsoft Graph didn't") || strings.Contains(message, "Microsoft Graph refused") {
			t.Errorf("%v: the row says %q", err, message)
		}
	}
	// One the mirror no longer has says so as of the sync, which the job's
	// own read, still listing it, may be newer than.
	if why := stopReason(&expiredTarget{err: leftAlone(SkipGone.Message(), SkipGone.because())}); why != "Lookout's last sync no longer lists it" {
		t.Errorf("gone from the mirror: stopping says %q", why)
	}
	// Anything else, before any removePassword, says so, and blames no one.
	other := &expiredTarget{err: errors.New("read the Entra tenant: connection reset")}
	if why := stopReason(other); why != whyUnexpected {
		t.Errorf("an unexpected error: stopping says %q, want %q", why, whyUnexpected)
	}
	if message, want := describeExpired(other, "LOOKOUT_MASTER_KEYS"), whyUnexpected+", so Lookout left it. Check Lookout's logs."; message != want {
		t.Errorf("an unexpected error: the row says %q, want %q", message, want)
	}
}

// TestQueuedSkippedSummary: after what a request queued, the answer says
// why "the other one" was left, or "of the others" how many for each
// reason, and one already being cleaned up needs no reload of its own.
func TestQueuedSkippedSummary(t *testing.T) {
	skipped := func(reasons ...ExpiredSkip) []ExpiredSkipped {
		var out []ExpiredSkipped
		for _, r := range reasons {
			out = append(out, ExpiredSkipped{Reason: r})
		}
		return out
	}
	for _, tc := range []struct {
		skipped []ExpiredSkipped
		want    string
	}{
		{nil, ""},
		{skipped(SkipExempt), "The other one is exempt: remove the exemption, then ask again."},
		{skipped(SkipRunning), "The other one is already being cleaned up."},
		{skipped(SkipGone), "The other one is no longer in Entra, as of Lookout's last read."},
		{skipped(SkipAttempted), "The other one may belong to an unfinished rotation: try again once it's done."},
		{skipped(SkipRunning, SkipRunning, SkipExempt),
			"Of the others, 2 are already being cleaned up. 1 is exempt: remove the exemption, then ask again."},
	} {
		if got := QueuedSkippedSummary(tc.skipped); got != tc.want {
			t.Errorf("says %q, want %q", got, tc.want)
		}
	}
}
