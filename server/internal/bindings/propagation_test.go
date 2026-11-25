package bindings

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

// TestWaitPolling covers how a rotation waits, on a fake clock: until the time
// is up, until a poll says to stop, at most writeNowPoll after there's reason
// to, and no longer than its context.
func TestWaitPolling(t *testing.T) {
	// Not a multiple of writeNowPoll, so no poll is due as the wait ends.
	const wait = 10*time.Minute + 2*time.Second
	for _, tc := range []struct {
		what string
		// stopAt is when polls start saying to stop, and cancelAt when the
		// context ends. 0 is never.
		stopAt, cancelAt time.Duration
		took             time.Duration
		stopped          bool
		err              error
		polls            int
	}{
		{"it's up", 0, 0, wait, false, nil, 120},
		{"asked in the first second", time.Second, 0, writeNowPoll, true, nil, 1},
		{"asked halfway", 5*time.Minute + time.Second, 0, 5*time.Minute + writeNowPoll, true, nil, 61},
		{"asked after the last poll", wait - time.Second, 0, wait, false, nil, 120},
		{"interrupted", 0, 93 * time.Second, 93 * time.Second, false, context.Canceled, 18},
	} {
		t.Run(tc.what, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.cancelAt > 0 {
					time.AfterFunc(tc.cancelAt, cancel)
				}
				start, polls := time.Now(), 0
				stopped, err := waitPolling(ctx, wait, func(context.Context) bool {
					polls++
					return tc.stopAt > 0 && time.Since(start) >= tc.stopAt
				})
				if took := time.Since(start); took != tc.took || stopped != tc.stopped || !errors.Is(err, tc.err) {
					t.Errorf("took %s, stopped %v, %v; want %s, %v, %v", took, stopped, err, tc.took, tc.stopped, tc.err)
				}
				if polls != tc.polls {
					t.Errorf("%d polls, want %d", polls, tc.polls)
				}
			})
		})
	}
}
