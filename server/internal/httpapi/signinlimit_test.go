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

// browserAccept is the Accept header a browser sends when it navigates.
const browserAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

// signInClock is a testClock for the sign-in start limiter.
func signInClock() *testClock {
	return &testClock{now: time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC)}
}

func (c *testClock) advance(d time.Duration) {
	c.Set(c.Now().Add(d))
}

// startSignInWith calls GET /api/v1/auth/login with the Accept header
// accept and, if xff isn't empty, X-Forwarded-For set to it.
func (h *harness) startSignInWith(accept, xff string) *response {
	h.t.Helper()
	header := http.Header{"Accept": {accept}}
	if xff != "" {
		header.Set("X-Forwarded-For", xff)
	}
	return h.do(h.client, http.MethodGet, "/api/v1/auth/login", header)
}

// startSignInFrom starts signing in as a browser does, from xff.
func (h *harness) startSignInFrom(xff string) *response {
	h.t.Helper()
	return h.startSignInWith(browserAccept, xff)
}

// wantStarted fails unless res redirects to the identity provider.
func (h *harness) wantStarted(res *response) {
	h.t.Helper()
	wantStatus(h.t, res, http.StatusFound)
	if loc := res.Header.Get("Location"); strings.HasPrefix(loc, h.base+"/sign-in") {
		h.t.Fatalf("sign-in start redirected to %q, want the identity provider", loc)
	}
}

// spendBurst starts signing in 20 times, the burst, from xff, and fails
// unless each is allowed.
func (h *harness) spendBurst(xff string) {
	h.t.Helper()
	for range 20 {
		h.wantStarted(h.startSignInFrom(xff))
	}
}

// wantRateLimited fails unless res redirects to the sign-in page, saying
// to wait retryAfter seconds.
func (h *harness) wantRateLimited(res *response, retryAfter string) {
	h.t.Helper()
	wantStatus(h.t, res, http.StatusFound)
	if got, want := res.Header.Get("Location"), h.base+"/sign-in?error=too_many_attempts&retryAfter="+retryAfter; got != want {
		h.t.Errorf("Location = %q, want %q", got, want)
	}
}

func TestSignInStartsBurstThenRefill(t *testing.T) {
	parallel(t)
	clock := signInClock()
	h := newHarness(t, harnessOptions{signInStarts: httpapi.NewSignInStartLimiter(clock.Now)})

	h.spendBurst("")
	h.wantRateLimited(h.startSignInFrom(""), "6")
	if n := h.count("SELECT count(*) FROM sign_in_attempts"); n != 20 {
		t.Errorf("%d sign-in attempts stored, want 20: a refused start mustn't store one", n)
	}

	// About 10 a minute: one more every 6 seconds.
	clock.advance(4 * time.Second)
	h.wantRateLimited(h.startSignInFrom(""), "2")
	clock.advance(2 * time.Second)
	h.wantStarted(h.startSignInFrom(""))
	h.wantRateLimited(h.startSignInFrom(""), "6")

	// After two quiet minutes, a whole burst again.
	clock.advance(2 * time.Minute)
	h.spendBurst("")
	h.wantRateLimited(h.startSignInFrom(""), "6")

	if !strings.Contains(h.logs.String(), "rate-limited a sign-in start") {
		t.Error("the refused sign-in starts weren't logged")
	}
}

func TestSignInStartsAnswerJSONClientsWith429(t *testing.T) {
	parallel(t)
	clock := signInClock()
	h := newHarness(t, harnessOptions{signInStarts: httpapi.NewSignInStartLimiter(clock.Now)})
	h.spendBurst("")

	// Asking for HTML as well still means a browser.
	h.wantRateLimited(h.startSignInWith("text/html, application/json", ""), "6")

	for _, accept := range []string{"application/json", "application/problem+json;q=0.5, Application/JSON; charset=utf-8"} {
		res := h.startSignInWith(accept, "")
		wantStatus(t, res, http.StatusTooManyRequests)
		if got := res.Header.Get("Retry-After"); got != "6" {
			t.Errorf("Accept %q: Retry-After = %q, want 6", accept, got)
		}
		var body api.Error
		if err := json.Unmarshal(res.Body, &body); err != nil {
			t.Fatal(err)
		}
		if body.Code != "too_many_attempts" || !strings.Contains(body.Message, "Wait 6 seconds") {
			t.Errorf("Accept %q: body = %+v, want code too_many_attempts and a message saying to wait 6 seconds", accept, body)
		}
	}
}

// nginx is the test server's TCP peer, loopback, which stands in for the
// web container's nginx.
var nginx = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}

func TestSignInStartsFromBehindATrustedProxy(t *testing.T) {
	parallel(t)
	clock := signInClock()
	h := newHarness(t, harnessOptions{
		signInStarts: httpapi.NewSignInStartLimiter(clock.Now),
		clientIP:     clientip.Resolver{TrustedProxies: nginx},
	})

	h.spendBurst("198.51.100.1")
	h.wantRateLimited(h.startSignInFrom("198.51.100.1"), "6")

	// Each client IP has its own bucket.
	h.wantStarted(h.startSignInFrom("198.51.100.2"))

	// A client can't escape its bucket by forging the left of the header:
	// nginx appends the address it saw on the right.
	h.wantRateLimited(h.startSignInFrom("203.0.113.9, 198.51.100.1"), "6")
	h.wantRateLimited(h.startSignInFrom("192.0.2.1, 203.0.113.9, 198.51.100.1"), "6")

	// Nor by moving within its IPv6 /64.
	h.spendBurst("2001:db8:1:2::1")
	h.wantRateLimited(h.startSignInFrom("2001:db8:1:2::ffff"), "6")
	h.wantStarted(h.startSignInFrom("2001:db8:1:3::1"))
}

func TestSignInStartsFromBehindATrustedFrontProxy(t *testing.T) {
	parallel(t)
	clock := signInClock()
	// A reverse proxy, such as Caddy, in front of nginx. nginx appends its
	// address to what the front proxy sent.
	const front = "192.0.2.10"
	h := newHarness(t, harnessOptions{
		signInStarts: httpapi.NewSignInStartLimiter(clock.Now),
		clientIP:     clientip.Resolver{TrustedProxies: append([]netip.Prefix{netip.MustParsePrefix(front + "/32")}, nginx...)},
	})

	// Two clients behind the front proxy have a bucket each.
	h.spendBurst("198.51.100.1, " + front)
	h.wantRateLimited(h.startSignInFrom("198.51.100.1, "+front), "6")
	h.wantStarted(h.startSignInFrom("198.51.100.2, " + front))

	// A forged left-most entry is still ignored.
	h.wantRateLimited(h.startSignInFrom("203.0.113.9, 198.51.100.1, "+front), "6")

	// Nor do they share the front proxy's own bucket.
	h.wantStarted(h.startSignInFrom(front))
}

func TestSignInStartsBehindAnUntrustedFrontProxyShareItsBucket(t *testing.T) {
	parallel(t)
	clock := signInClock()
	h := newHarness(t, harnessOptions{
		signInStarts: httpapi.NewSignInStartLimiter(clock.Now),
		clientIP:     clientip.Resolver{TrustedProxies: nginx},
	})

	// The front proxy isn't listed, so it's the client, whatever it says.
	for i := range 20 {
		h.wantStarted(h.startSignInFrom(fmt.Sprintf("198.51.100.%d, 192.0.2.10", i+1)))
	}
	h.wantRateLimited(h.startSignInFrom("198.51.100.200, 192.0.2.10"), "6")
}

func TestSignInStartsIgnoreForwardedForFromUntrustedPeers(t *testing.T) {
	parallel(t)
	clock := signInClock()
	h := newHarness(t, harnessOptions{signInStarts: httpapi.NewSignInStartLimiter(clock.Now)})

	// No proxy is trusted, so a different X-Forwarded-For on each request
	// is still the same client: the TCP peer.
	for i := range 20 {
		h.wantStarted(h.startSignInFrom(fmt.Sprintf("198.51.100.%d", i+1)))
	}
	h.wantRateLimited(h.startSignInFrom("198.51.100.200"), "6")
}
