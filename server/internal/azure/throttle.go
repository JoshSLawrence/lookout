package azure

import (
	"context"
	"time"
)

// throttleKey is the context key of an OnThrottled observer.
type throttleKey struct{}

// OnThrottled returns ctx with f to call each time Microsoft Graph throttles
// a request made with it, with how long the Graph client then waits before
// it tries again (Retry-After). The client retries a throttled request by
// itself; f is for a caller that paces its own requests, such as a bulk
// action's write budget, so it can pause the rest rather than have each find
// out. f must be safe to call from several goroutines.
func OnThrottled(ctx context.Context, f func(wait time.Duration)) context.Context {
	return context.WithValue(ctx, throttleKey{}, f)
}

// throttledIn tells ctx's OnThrottled observer, if it has one.
func throttledIn(ctx context.Context, wait time.Duration) {
	if f, ok := ctx.Value(throttleKey{}).(func(time.Duration)); ok {
		f(wait)
	}
}
