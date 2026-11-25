package azure

import (
	"context"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

const (
	// renewRefusedAfter is how old a token must be for Graph refusing it to
	// get a new one. It bounds what a permanent refusal costs, such as an
	// Owned-only connection and an app registration it doesn't own: one token
	// request a minute, not one for each call.
	renewRefusedAfter = time.Minute
	// tokenExpiryMargin is how long before it expires a token is renewed, so
	// it never expires on its way to Graph.
	tokenExpiryMargin = 10 * time.Second
)

// graphTokens keeps one Entra connection's Microsoft Graph token.
//
// The permissions in a token are those granted when Entra issued it, and stay
// the same until it expires, 60 to 90 minutes later. So once an admin grants
// more, Graph goes on refusing the cached one, and refuse drops it. The other
// way round needs nothing: Entra tokens can't be revoked, so removed
// permissions stay in the tokens already issued whatever Lookout drops, and
// Lookout doesn't go by them. What it may do is the write mode, which each
// sync (every WriteModeRecheck, in package entra) and Test connection read
// from the grants in the directory, not from the token.
type graphTokens struct {
	// fetch asks Entra for a new token. It fails with a *ConnectionError.
	fetch func(ctx context.Context) (*oauth2.Token, error)
	now   func() time.Time

	mu sync.Mutex
	// cached is the token the next call uses, unless it's nil or about to
	// expire.
	cached *graphToken
	// fetching is the token request that get's callers share, if one is
	// under way.
	fetching *tokenFetch
	// requests is how many token requests were made, which numbers them.
	requests uint64
}

// graphToken is a token for Microsoft Graph.
type graphToken struct {
	accessToken string
	// expiry is when it expires. Zero means never.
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
	token *graphToken
	err   error
}

// get returns the cached token, or a new one if there's none or it's about to
// expire. Callers at the same time share one token request; each stops
// waiting for it when its own ctx ends, which stops the request only when
// nobody else waits for it.
func (g *graphTokens) get(ctx context.Context) (*graphToken, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g.mu.Lock()
	if tok := g.cached; tok != nil && (tok.expiry.IsZero() || g.now().Before(tok.expiry.Add(-tokenExpiryMargin))) {
		g.mu.Unlock()
		return tok, nil
	}
	f := g.fetching
	if f == nil {
		// It mustn't end with the caller's ctx: others may come to wait for
		// it too.
		fetchCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		f = &tokenFetch{cancel: cancel, done: make(chan struct{})}
		g.fetching = f
		go g.run(fetchCtx, f)
	}
	f.waiters++
	g.mu.Unlock()

	select {
	case <-f.done:
		return f.token, f.err
	case <-ctx.Done():
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if f.waiters--; f.waiters == 0 {
		f.cancel()
		if g.fetching == f {
			g.fetching = nil
		}
	}
	return nil, ctx.Err()
}

// run makes f's token request.
func (g *graphTokens) run(ctx context.Context, f *tokenFetch) {
	defer f.cancel()
	f.token, f.err = g.request(ctx)
	g.mu.Lock()
	if g.fetching == f {
		g.fetching = nil
	}
	g.mu.Unlock()
	close(f.done)
}

// request asks Entra for a new token, always, and caches it, unless one that
// was asked for later is cached.
func (g *graphTokens) request(ctx context.Context) (*graphToken, error) {
	g.mu.Lock()
	g.requests++
	n := g.requests
	g.mu.Unlock()
	tok, err := g.fetch(ctx)
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	got := &graphToken{accessToken: tok.AccessToken, expiry: tok.Expiry.Round(0), fetchedAt: g.now(), request: n}
	if g.cached == nil || g.cached.request < n {
		g.cached = got
	}
	return got, nil
}

// refuse reports whether a request that Graph refused with tok is worth one
// more try, with the token get returns next: if tok is more than
// renewRefusedAfter old, since when an admin may have granted the permission.
// It then drops tok if it's still the cached one, and never a token that
// another call got since.
//
// Entra can take minutes to put a grant in new tokens, so the new one may be
// refused too. The first refusal after renewRefusedAfter tries again.
func (g *graphTokens) refuse(tok *graphToken) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.now().Sub(tok.fetchedAt) <= renewRefusedAfter {
		return false
	}
	if g.cached == tok {
		g.cached = nil
	}
	return true
}
