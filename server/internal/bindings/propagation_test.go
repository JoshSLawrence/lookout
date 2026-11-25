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
	for d, want := range map[time.Duration]time.Duration{
		30 * time.Minute: writeNowPoll, 10 * time.Minute: writeNowPoll, 30 * time.Second: time.Second, time.Nanosecond: time.Millisecond,
	} {
		if got := pollEvery(d); got != want {
			t.Errorf("a wait of %s polls every %s, want %s", d, got, want)
		}
	}
	for _, tc := range []struct {
		what string
		wait time.Duration
		// stopAt is when polls start saying to stop, and cancelAt when the
		// context ends. 0 is never.
		stopAt, cancelAt time.Duration
		took             time.Duration
		stopped          bool
		err              error
		polls            int
	}{
		{"it's up", wait, 0, 0, wait, false, nil, 120},
		{"asked in the first second", wait, time.Second, 0, writeNowPoll, true, nil, 1},
		{"asked halfway", wait, 5*time.Minute + time.Second, 0, 5*time.Minute + writeNowPoll, true, nil, 61},
		{"asked after the last poll", wait, wait - time.Second, 0, wait, false, nil, 120},
		{"interrupted", wait, 0, 93 * time.Second, 93 * time.Second, false, context.Canceled, 18},
		{"asked in a wait of 30 seconds", 30 * time.Second, 1500 * time.Millisecond, 0, 2 * time.Second, true, nil, 2},
	} {
		t.Run(tc.what, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.cancelAt > 0 {
					time.AfterFunc(tc.cancelAt, cancel)
				}
				start, polls := time.Now(), 0
				stopped, err := waitPolling(ctx, tc.wait, func(context.Context) bool {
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
