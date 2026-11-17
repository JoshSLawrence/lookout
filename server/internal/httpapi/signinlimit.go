package httpapi

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/api"
	"github.com/JoshSLawrence/lookout-v3/server/internal/clientip"
	"github.com/JoshSLawrence/lookout-v3/server/internal/ratelimit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
)

// Each sign-in start saves a sign-in attempt in Postgres, and anyone can
// make one, so each client IP may start about 10 a minute, in bursts of up
// to 20. There's no overall limit: one client could then lock everyone
// out, and abandoned sign-in attempts are small and purged after 10
// minutes.
var signInStartLimit = ratelimit.PerMinute(10, 20)

// signInStartKeys caps how many client IPs the limiter remembers at once.
// A bucket is forgotten as soon as it's full again, two minutes after its
// last use at most, so it only fills up with that many clients in two
// minutes.
const signInStartKeys = 10_000

// NewSignInStartLimiter returns the limiter for Server.SignInStarts. now is
// its clock; nil means time.Now.
func NewSignInStartLimiter(now func() time.Time) *ratelimit.Keyed {
	return ratelimit.NewKeyed(signInStartLimit, signInStartKeys, now)
}

// limitSignInStarts is a strict middleware that refuses a sign-in start
// once its client IP has used up its budget. A browser, which navigates
// here, is redirected to the sign-in page, which says how long to wait; a
// request whose Accept header asks for JSON gets a 429.
func (s *Server) limitSignInStarts(next api.StrictHandlerFunc, operationID string) api.StrictHandlerFunc {
	if operationID != "StartSignIn" || s.SignInStarts == nil {
		return next
	}
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, req any) (any, error) {
		client := s.ClientIP.Resolve(r)
		ok, wait := s.SignInStarts.Allow(clientip.Key(client))
		if ok {
			return next(ctx, w, r, req)
		}
		seconds := retryAfterSeconds(wait)
		s.Log.InfoContext(ctx, "rate-limited a sign-in start", "client_ip", client.String(), "retry_after_seconds", seconds)
		if !wantsJSON(r) {
			return redirect{location: s.PublicBaseURL + signInPageURL(url.Values{
				"error":      {string(signin.ReasonTooManyAttempts)},
				"retryAfter": {strconv.Itoa(seconds)},
			}, r.URL.Query().Get("returnTo"))}, nil
		}
		return api.StartSignIn429JSONResponse{
			Headers: api.StartSignIn429ResponseHeaders{RetryAfter: seconds},
			Body: api.Error{
				Code: string(signin.ReasonTooManyAttempts),
				Message: fmt.Sprintf("Too many sign-in attempts from your network in a short time. Wait %d seconds, then sign in again. "+
					"If many people sign in from behind one address, ask your Lookout administrator to check LOOKOUT_TRUSTED_PROXIES.", seconds),
			},
		}, nil
	}
}

// wantsJSON reports whether r's Accept header asks for JSON and not HTML,
// as an API client's might. A browser's navigation asks for HTML.
func wantsJSON(r *http.Request) bool {
	json, html := false, false
	for _, v := range r.Header.Values("Accept") {
		for entry := range strings.SplitSeq(v, ",") {
			mediaType, _, _ := strings.Cut(entry, ";")
			switch strings.ToLower(strings.TrimSpace(mediaType)) {
			case "application/json":
				json = true
			case "text/html":
				html = true
			}
		}
	}
	return json && !html
}

// retryAfterSeconds rounds wait up to whole seconds, at least 1.
func retryAfterSeconds(wait time.Duration) int {
	return max(1, int(math.Ceil(wait.Seconds())))
}
