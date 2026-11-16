package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/clientip"
	"github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"
)

// signInClock is a testClock for the sign-in start limiter.
func signInClock() *testClock {
	return &testClock{now: time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)}
}

func (c *testClock) advance(d time.Duration) {
	c.Set(c.Now().Add(d))
}

// startSignInFrom calls GET /api/v1/auth/login with X-Forwarded-For set to
// xff, if it isn't empty.
func (h *harness) startSignInFrom(xff string) *response {
	h.t.Helper()
	header := http.Header{}
	if xff != "" {
		header.Set("X-Forwarded-For", xff)
	}
	return h.do(h.client, http.MethodGet, "/api/v1/auth/login", header)
}

// spendBurst starts signing in 20 times, the burst, from xff, and fails
// unless each is allowed.
func (h *harness) spendBurst(xff string) {
	h.t.Helper()
	for i := range 20 {
		if res := h.startSignInFrom(xff); res.StatusCode != http.StatusFound {
			h.t.Fatalf("sign-in start %d of the burst of 20 from %q: status %d, want 302\n%s", i+1, xff, res.StatusCode, res.Body)
		}
	}
}

// wantRateLimited fails unless res is a 429 asking to wait retryAfter
// seconds.
func wantRateLimited(t *testing.T, res *response, retryAfter string) {
	t.Helper()
	wantStatus(t, res, http.StatusTooManyRequests)
	if got := res.Header.Get("Retry-After"); got != retryAfter {
		t.Errorf("Retry-After = %q, want %q", got, retryAfter)
	}
	var body api.Error
	if err := json.Unmarshal(res.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "too_many_sign_in_attempts" || !strings.Contains(body.Message, "Wait "+retryAfter+" seconds") {
		t.Errorf("body = %+v, want code too_many_sign_in_attempts and a message saying to wait %s seconds", body, retryAfter)
	}
}

func TestSignInStartsBurstThenRefill(t *testing.T) {
	clock := signInClock()
	h := newHarness(t, harnessOptions{signInStarts: httpapi.NewSignInStartLimiter(clock.Now)})

	h.spendBurst("")
	wantRateLimited(t, h.startSignInFrom(""), "6")
	if n := h.count("SELECT count(*) FROM sign_in_attempts"); n != 20 {
		t.Errorf("%d sign-in attempts stored, want 20: a refused start mustn't store one", n)
	}

	// About 10 a minute: one more every 6 seconds.
	clock.advance(4 * time.Second)
	wantRateLimited(t, h.startSignInFrom(""), "2")
	clock.advance(2 * time.Second)
	wantStatus(t, h.startSignInFrom(""), http.StatusFound)
	wantRateLimited(t, h.startSignInFrom(""), "6")

	// After two quiet minutes, a whole burst again.
	clock.advance(2 * time.Minute)
	h.spendBurst("")
	wantRateLimited(t, h.startSignInFrom(""), "6")

	if !strings.Contains(h.logs.String(), "rate-limited a sign-in start") {
		t.Error("the refused sign-in starts weren't logged")
	}
}

func TestSignInStartsFromBehindATrustedProxy(t *testing.T) {
	clock := signInClock()
	// The test server's peer is loopback, which stands in for nginx.
	h := newHarness(t, harnessOptions{
		signInStarts: httpapi.NewSignInStartLimiter(clock.Now),
		clientIP:     clientip.Resolver{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}},
	})

	h.spendBurst("198.51.100.1")
	wantRateLimited(t, h.startSignInFrom("198.51.100.1"), "6")

	// Each client IP has its own bucket.
	wantStatus(t, h.startSignInFrom("198.51.100.2"), http.StatusFound)

	// A client can't escape its bucket by forging the left of the header:
	// the proxy appends the address it saw on the right.
	wantRateLimited(t, h.startSignInFrom("203.0.113.9, 198.51.100.1"), "6")
	wantRateLimited(t, h.startSignInFrom("192.0.2.1, 203.0.113.9, 198.51.100.1"), "6")

	// Nor by moving within its IPv6 /64.
	h.spendBurst("2001:db8:1:2::1")
	wantRateLimited(t, h.startSignInFrom("2001:db8:1:2::ffff"), "6")
	wantStatus(t, h.startSignInFrom("2001:db8:1:3::1"), http.StatusFound)
}

func TestSignInStartsIgnoreForwardedForFromUntrustedPeers(t *testing.T) {
	clock := signInClock()
	h := newHarness(t, harnessOptions{signInStarts: httpapi.NewSignInStartLimiter(clock.Now)})

	// No proxy is trusted, so a different X-Forwarded-For on each request
	// is still the same client: the TCP peer.
	for i := range 20 {
		wantStatus(t, h.startSignInFrom(fmt.Sprintf("198.51.100.%d", i+1)), http.StatusFound)
	}
	wantRateLimited(t, h.startSignInFrom("198.51.100.200"), "6")
}
