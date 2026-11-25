package azure

import (
	"context"
	"sync"
	"time"
)

// renewRefusedAfter is how old a token must be for a refusal to get a new
// one. It bounds what a permanent refusal costs, such as an Owned-only
// connection and an app registration it doesn't own: one token request a
// minute, not one for each call.
const renewRefusedAfter = time.Minute

// tokenCache keeps one connection's token for one scope: Microsoft Graph, or
// the Key Vaults of a cloud.
//
// What a token says of the connection, its Graph permissions and the Entra
// groups it's in, is as it was when Entra issued it, and stays the same until
// it expires, 60 to 90 minutes later. So once an admin grants more, Graph or a
// vault goes on refusing the cached one, and refuse drops it. The other way
// round needs nothing: Entra tokens can't be revoked, so what's taken away
// stays in the tokens already issued whatever Lookout drops. For Graph,
// Lookout doesn't go by them: what it may do is the write mode, which each
// sync (every WriteModeRecheck, in package entra) and Test connection read
// from the grants in the directory.
//
// It outlives the calls, so it holds no credentials: those who ask for a token
// bring a tokenFetcher, which is kept only while its request is under way.
type tokenCache struct {
	now func() time.Time
	// margin is how long before it expires a token is renewed, so it never
	// expires on its way.
	margin time.Duration

	mu sync.Mutex
	// cached is the token the next call uses, unless it's nil or about to
	// expire.
	cached *cachedToken
	// fetching is the token request that get's callers share, if one is
	// under way.
	fetching *tokenFetch
	// requests is how many token requests were made, which numbers them.
	requests uint64
}

// tokenFetcher asks Entra for a new token for a tokenCache's connection and
// scope. It fails with a *ConnectionError.
type tokenFetcher func(ctx context.Context) (*IssuedToken, error)

// cachedToken is a token tokenCache got.
type cachedToken struct {
	accessToken string
	// expiry is when it expires, or, for one got with the connection's previous
	// client secret, when it stops being used (IssuedToken.UseBefore), and the
	// margin more. If it's zero, Entra didn't say, and the
	// token isn't used again: Lookout can't tell when to stop.
	expiry time.Time
	// fetchedAt is when Entra answered with it, by Lookout's clock.
	fetchedAt time.Time
	// request is the number of the token request that got it: a token with a
	// higher one was asked for later.
	request uint64
}

// tokenFetch is a token request that several callers wait for.
type tokenFetch struct {
	// waiters is how many callers still wait. Once none do, cancel stops the
	// request.
	waiters int
	cancel  context.CancelFunc
	// done is closed once token and err are set.
	done  chan struct{}
	token *cachedToken
	err   error
}

// get returns the cached token, or a new one, with fetch, if there's none or
// it's about to expire. Callers at the same time share one token request; each stops
// waiting for it when its own ctx ends, which stops the request only when
// nobody else waits for it.
func (c *tokenCache) get(ctx context.Context, fetch tokenFetcher) (*cachedToken, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if tok := c.cached; tok != nil && c.now().Before(tok.expiry.Add(-c.margin)) {
		c.mu.Unlock()
		return tok, nil
	}
	f := c.fetching
	if f == nil {
		// It mustn't end with the caller's ctx: others may come to wait for
		// it too.
		fetchCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		f = &tokenFetch{cancel: cancel, done: make(chan struct{})}
		c.fetching = f
		go c.run(fetchCtx, f, fetch)
	}
	f.waiters++
	c.mu.Unlock()

	select {
	case <-f.done:
		return f.token, f.err
	case <-ctx.Done():
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if f.waiters--; f.waiters == 0 {
		f.cancel()
		if c.fetching == f {
			c.fetching = nil
		}
	}
	return nil, ctx.Err()
}

// run makes f's token request, with fetch.
func (c *tokenCache) run(ctx context.Context, f *tokenFetch, fetch tokenFetcher) {
	defer f.cancel()
	f.token, f.err = c.request(ctx, fetch)
	c.mu.Lock()
	if c.fetching == f {
		c.fetching = nil
	}
	c.mu.Unlock()
	close(f.done)
}

// request asks Entra for a new token with fetch, always, and caches it, unless
// one that was asked for later is cached.
func (c *tokenCache) request(ctx context.Context, fetch tokenFetcher) (*cachedToken, error) {
	c.mu.Lock()
	c.requests++
	n := c.requests
	c.mu.Unlock()
	tok, err := fetch(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	got := &cachedToken{accessToken: tok.AccessToken, expiry: tok.Expiry.Round(0), fetchedAt: c.now(), request: n}
	// The margin is for the token's own expiry: it works for a while after
	// UseBefore.
	if before := tok.UseBefore.Add(c.margin); !tok.UseBefore.IsZero() && before.Before(got.expiry) {
		got.expiry = before
	}
	if c.cached == nil || c.cached.request < n {
		c.cached = got
	}
	return got, nil
}

// refuse reports whether a request refused with tok is worth one more try,
// with the token get returns next: if tok is more than renewRefusedAfter old,
// since when an admin may have granted the access. It then drops tok if it's
// still the cached one, and never a token that another call got since.
//
// Entra can take minutes to put a grant in new tokens, so the new one may be
// refused too. The first refusal after renewRefusedAfter tries again.
func (c *tokenCache) refuse(tok *cachedToken) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.now().Sub(tok.fetchedAt) <= renewRefusedAfter {
		return false
	}
	if c.cached == tok {
		c.cached = nil
	}
	return true
}
