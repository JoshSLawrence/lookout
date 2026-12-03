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

// TestReadFailureSaysWhatHappened: a failed read of the app registration
// says what happened, first a token request that failed, whatever its
// problem, so Conditional Access, a code Entra says to retry and a token
// endpoint Lookout can't reach all say so; and what to do.
func TestReadFailureSaysWhatHappened(t *testing.T) {
	const token = "Lookout couldn't get a token for the Entra connection, to read the app registration"
	for _, tc := range []struct {
		name string
		err  error
		want readFailureText
	}{
		{"Conditional Access", &azure.ConnectionError{Problem: azure.ProblemFailed, Status: 400, TokenRequest: true},
			readFailureText{token, azure.ProblemFailed.Advice()}},
		{"a code Entra says to retry", &azure.ConnectionError{Problem: azure.ProblemFailed, Status: 400, Retryable: true, TokenRequest: true},
			readFailureText{token, azure.ProblemFailed.Advice()}},
		{"the token endpoint unreachable", &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: errors.New("dial tcp: timeout"), TokenRequest: true},
			readFailureText{token, azure.ProblemUnreachable.Advice()}},
		{"a client secret Entra rejects", &azure.ConnectionError{Problem: azure.ProblemInvalidSecret, Status: 401},
			readFailureText{token, azure.ProblemInvalidSecret.Advice()}},
		{"a 503", &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: &azure.GraphError{Status: 503}},
			readFailureText{"Microsoft Graph failed when Lookout read the app registration", "Ask again in a few minutes."}},
		{"a 429", &azure.GraphError{Status: 429, Code: "TooManyRequests"},
			readFailureText{"Microsoft Graph was too busy to answer Lookout's read of the app registration", "Ask again in a few minutes."}},
		{"a 408", &azure.GraphError{Status: 408},
			readFailureText{"Microsoft Graph was too busy to answer Lookout's read of the app registration", "Ask again in a few minutes."}},
		{"consent missing", &azure.ConnectionError{Problem: azure.ProblemConsentMissing, Err: &azure.GraphError{Status: 403}},
			readFailureText{"Microsoft Graph refused to let the Entra connection read the app registration", azure.ProblemConsentMissing.Advice()}},
		{"another 4xx", &azure.GraphError{Status: 401, Code: "InvalidAuthenticationToken"},
			readFailureText{"Microsoft Graph refused Lookout's read of the app registration", "Ask an Organization admin to test the Entra connection, then ask again."}},
		{"no answer", &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: errors.New("dial tcp: timeout")},
			readFailureText{"Microsoft Graph didn't answer when Lookout read the app registration", "Check that Lookout can reach Microsoft Graph, then ask again."}},
		{"a context that ended", fmt.Errorf("read: %w", errors.New("context deadline exceeded")),
			readFailureText{"Microsoft Graph didn't answer when Lookout read the app registration", "Check that Lookout can reach Microsoft Graph, then ask again."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := readFailure(fmt.Errorf("read: %w", tc.err)); got != tc.want {
				t.Errorf("readFailure says %+v; want %+v", got, tc.want)
			}
			// The whole sentence the person reads.
			message := (&ExpiredReadError{err: tc.err}).Message()
			if !strings.HasPrefix(message, tc.want.what+", so Lookout deleted nothing.") || !strings.Contains(message, tc.want.next) {
				t.Errorf("says %q", message)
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
		{skipped(SkipGone, SkipExempt, SkipExempt, SkipExempt, SkipNotExpired, SkipNotExpired),
			"None of these can be cleaned up now. 3 are exempt: remove their exemptions, then ask again. " +
				"2 haven't expired, so they may still be in use. 1 is no longer in Entra, as of Lookout's last read."},
		{skipped(SkipNoExpiry, SkipNoExpiry, SkipManaged, SkipManaged, SkipOrphaned, SkipAttempted, SkipExpiredRecently),
			"None of these can be cleaned up now. 2 are managed by Rotation bindings, which look after them. " +
				"2 never expire, so they may still be in use. 1 is an orphaned client secret, which Orphan handling looks after. " +
				"1 may belong to an unfinished rotation: try again once it's done. 1 expired less than 5 minutes ago: try again in a few minutes."},
		{skipped(SkipExempt, SkipManaged, SkipNotExpired, SkipNoExpiry, SkipGone, SkipOrphaned, SkipAttempted, SkipAttempted,
			SkipOrphaned, SkipExpiredRecently, SkipExpiredRecently, SkipNoExpiry, SkipNotExpired, SkipGone, SkipManaged, SkipExempt),
			"None of these can be cleaned up now. 2 are exempt: remove their exemptions, then ask again. 2 are managed by Rotation bindings, which look after them. " +
				"2 are orphaned client secrets, which Orphan handling looks after. 2 may belong to unfinished rotations: try again once they're done. " +
				"2 haven't expired, so they may still be in use. 2 never expire, so they may still be in use. " +
				"2 expired less than 5 minutes ago: try again in a few minutes. 2 are no longer in Entra, as of Lookout's last read."},
		{skipped(SkipNotExpired, SkipNoExpiry, SkipExpiredRecently),
			"None of these can be cleaned up now. 1 hasn't expired, so it may still be in use. 1 never expires, so it may still be in use. " +
				"1 expired less than 5 minutes ago: try again in a few minutes."},
	} {
		if got := tc.err.Message(); got != tc.want {
			t.Errorf("says %q, want %q", got, tc.want)
		}
	}
}

// TestEveryCheckSaysWhy: every error the checks can fail with, each that
// Rotatable returns for any app registration and write mode, those of the
// person's access, and Graph saying the app registration is gone, gives a
// bulk action's row its own words, and none blames Microsoft Graph, which a
// check never asks; any other error has none, so the row counts it as
// unexpected.
func TestEveryCheckSaysWhy(t *testing.T) {
	team, now := uuid.New(), time.Now()
	modes := []*string{nil}
	for _, m := range []azure.WriteMode{azure.WriteModeTenantWide, azure.WriteModeOwnedOnly, azure.WriteModeReadOnly, azure.WriteModeInsufficient} {
		modes = append(modes, new(string(m)))
	}
	errs := []error{tenancy.ErrForbidden, tenancy.ErrNotFound, ErrNotClaimed}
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
		message, ok := ExpiredRefusal(fmt.Errorf("check: %w", err))
		if !ok || message == "" || strings.Contains(message, "Microsoft Graph didn't") || strings.Contains(message, "Microsoft Graph refused") {
			t.Errorf("%v: the row says %q", err, message)
		}
	}
	if message, ok := ExpiredRefusal(ErrGoneFromEntra); !ok || message != ExpiredGoneMessage {
		t.Errorf("gone from Entra: the row says %q", message)
	}
	if message, ok := ExpiredRefusal(errors.New("read the Entra tenant: connection reset")); ok {
		t.Errorf("an unexpected error: the row says %q, want none", message)
	}
}

// TestRemoveFailureSaysWhy: a removePassword Graph refused says Lookout
// left it, and isn't tried again; one that may pass says to ask again in a
// few minutes, and is; each ends with what Graph said.
func TestRemoveFailureSaysWhy(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		want  string
		again bool
	}{
		{"a 403", &azure.GraphError{Status: 403, Code: "Authorization_RequestDenied", Message: "Insufficient privileges."},
			"Microsoft Graph refused to delete the client secret, so Lookout left it.", false},
		{"consent missing", &azure.ConnectionError{Problem: azure.ProblemConsentMissing, Err: &azure.GraphError{Status: 403}},
			"Microsoft Graph refused to delete the client secret: the Entra connection may not write to this app registration.", false},
		{"a 503", &azure.GraphError{Status: 503}, "Microsoft Graph didn't delete the client secret. Ask again in a few minutes.", true},
		{"a 429", &azure.GraphError{Status: 429}, "Microsoft Graph didn't delete the client secret. Ask again in a few minutes.", true},
		{"no answer", errors.New("context deadline exceeded"), "Microsoft Graph didn't delete the client secret. Ask again in a few minutes.", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := describeExpired(tc.err); !strings.HasPrefix(got, tc.want) {
				t.Errorf("says %q, want it to start %q", got, tc.want)
			}
			if got := mayPass(tc.err); got != tc.again {
				t.Errorf("may pass: %v, want %v", got, tc.again)
			}
		})
	}
	if got := describeExpired(&azure.GraphError{Status: 403, Code: "Authorization_RequestDenied", Message: "Insufficient privileges."}); !strings.Contains(got, "Insufficient privileges.") {
		t.Errorf("a 403 doesn't say what Graph said: %q", got)
	}
}

// TestResultMessage: what a Clean up says it did: what it deleted, by name
// for the one asked for, why "the other one" was left, or "of the others"
// how many for each reason, and why any failed, each reason once.
func TestResultMessage(t *testing.T) {
	keys := func(n int) []uuid.UUID {
		out := make([]uuid.UUID, n)
		for i := range out {
			out[i] = uuid.New()
		}
		return out
	}
	skipped := func(reasons ...ExpiredSkip) []ExpiredSkipped {
		var out []ExpiredSkipped
		for _, r := range reasons {
			out = append(out, ExpiredSkipped{KeyID: uuid.New(), Reason: r})
		}
		return out
	}
	failed := func(messages ...string) []ExpiredFailed {
		var out []ExpiredFailed
		for _, m := range messages {
			out = append(out, ExpiredFailed{KeyID: uuid.New(), Message: m})
		}
		return out
	}
	const refused = "Microsoft Graph refused to delete the client secret, so Lookout left it."
	for _, tc := range []struct {
		res  ExpiredCleanupResult
		want string
	}{
		{ExpiredCleanupResult{Deleted: keys(1), Name: "legacy-deploy"}, "Deleted legacy-deploy from Entra."},
		{ExpiredCleanupResult{Deleted: keys(1)}, "Deleted 1 expired client secret from Entra."},
		{ExpiredCleanupResult{Deleted: keys(3)}, "Deleted 3 expired client secrets from Entra."},
		{ExpiredCleanupResult{Deleted: keys(2), Skipped: skipped(SkipExempt)},
			"Deleted 2 expired client secrets from Entra. The other one is exempt: remove the exemption, then ask again."},
		{ExpiredCleanupResult{Deleted: keys(2), Skipped: skipped(SkipExempt, SkipExempt, SkipGone)},
			"Deleted 2 expired client secrets from Entra. Of the others, 2 are exempt: remove their exemptions, then ask again. 1 is no longer in Entra, as of Lookout's last read."},
		{ExpiredCleanupResult{Deleted: keys(1), Skipped: skipped(SkipNotExpired), Failed: failed(refused)},
			"Deleted 1 expired client secret from Entra. Of the others, 1 hasn't expired, so it may still be in use. " + refused},
		{ExpiredCleanupResult{Failed: failed(refused)}, "Lookout didn't delete it. " + refused},
		{ExpiredCleanupResult{Failed: failed(refused, refused), Skipped: skipped(SkipExempt)},
			"Lookout deleted none of them. 1 is exempt: remove the exemption, then ask again. 2 weren't deleted: " + refused},
	} {
		if got := tc.res.Message(); got != tc.want {
			t.Errorf("says %q, want %q", got, tc.want)
		}
	}
}
