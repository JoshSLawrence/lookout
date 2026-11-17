package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/ratelimit"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tenancy"
)

// Member search returns at most 20 members at a time, but a member who
// isn't an Organization admin could still rebuild the member directory,
// which is for Organization admins (ADR-0012), by searching over and over.
// So each Account may search about 30 times a minute, in bursts of up to
// 10: plenty for typing into a picker, too slow to sweep every
// two-character query in a few minutes. Organization admins aren't limited,
// since they can list every member anyway.
var memberSearchLimit = ratelimit.PerMinute(30, 10)

// memberSearchKeys caps how many Accounts the limiter remembers at once. A
// bucket is forgotten once it's full again, 20 seconds after its last use
// at most.
const memberSearchKeys = 10_000

// NewMemberSearchLimiter returns the limiter for Server.MemberSearches. now
// is its clock; nil means time.Now.
func NewMemberSearchLimiter(now func() time.Time) *ratelimit.Keyed {
	return ratelimit.NewKeyed(memberSearchLimit, memberSearchKeys, now)
}

// allowMemberSearch takes one of the member's member searches, or returns
// the 429 to send once they've used up their budget. Organization admins
// always may.
func (s *Server) allowMemberSearch(ctx context.Context, m tenancy.Membership) *apiError {
	if m.IsAdmin() || s.MemberSearches == nil {
		return nil
	}
	ok, wait := s.MemberSearches.Allow(m.AccountID.String())
	if ok {
		return nil
	}
	seconds := retryAfterSeconds(wait)
	s.Log.InfoContext(ctx, "rate-limited a member search", "account_id", m.AccountID, "retry_after_seconds", seconds)
	return &apiError{
		status: http.StatusTooManyRequests, code: "member_search_rate_limited",
		message: fmt.Sprintf("You've searched members too often in a short time. Wait %d seconds, then search again. "+
			"Typing more of a name finds people in fewer searches.", seconds),
		retryAfter: seconds,
	}
}
