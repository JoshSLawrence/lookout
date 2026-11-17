package httpapi

import (
	"fmt"
	"net/http"
)

// AuditExportLimiter caps how many audit log downloads one API process
// prepares at once. Each holds a database connection while it streams, for
// as long as the client takes to read it, so without a cap, downloads
// could take every connection in the pool and stall every other request.
type AuditExportLimiter struct {
	slots chan struct{}
}

// NewAuditExportLimiter returns the limiter for Server.AuditExports, for a
// database pool of poolMaxConns connections: a quarter of them, and at
// least one, may stream downloads at once.
func NewAuditExportLimiter(poolMaxConns int32) *AuditExportLimiter {
	return &AuditExportLimiter{slots: make(chan struct{}, max(1, int(poolMaxConns)/4))}
}

// defaultAuditExports limits a Server whose AuditExports isn't set: one
// download at a time.
var defaultAuditExports = NewAuditExportLimiter(1)

// tryAcquire takes a slot, if one is free, and returns the func that gives
// it back.
func (l *AuditExportLimiter) tryAcquire() (release func(), ok bool) {
	select {
	case l.slots <- struct{}{}:
		return func() { <-l.slots }, true
	default:
		return nil, false
	}
}

// auditExportRetryAfter is how long a download turned away waits, in
// seconds: about as long as one takes.
const auditExportRetryAfter = 5

var auditExportBusy = apiError{
	status: http.StatusTooManyRequests, code: "audit_export_busy",
	message: fmt.Sprintf("Lookout is preparing as many audit log downloads as it runs at once. Try again in %d seconds.",
		auditExportRetryAfter),
	retryAfter: auditExportRetryAfter,
}
