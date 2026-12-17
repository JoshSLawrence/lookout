package azure

import (
	"net"
	"net/http"
	"time"
)

const (
	// pingAfter is how long an HTTP/2 connection may be silent before
	// Lookout sends it a PING.
	pingAfter = 15 * time.Second
	// pingTimeout is how long a PING may go unanswered before Lookout drops
	// the connection.
	pingTimeout = 15 * time.Second
	// dialTimeout bounds connecting.
	dialTimeout = 10 * time.Second
)

// transport is the one transport of every client HTTPClient returns, so they
// share its pool of connections.
var transport = newTransport(pingAfter, pingTimeout)

// HTTPClient is the client for Entra, Microsoft Graph and Key Vault, with
// timeout for each request.
func HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: transport}
}

// newTransport is net/http's default transport, with HTTP/2 health checks: a
// connection silent for pingAfter is sent a PING, and dropped if that goes
// unanswered for pingTimeout. So a connection the network drops without telling
// Lookout is found out and replaced within about 30 seconds, rather than
// hanging every request sent on it until the kernel gives up on it.
func newTransport(pingAfter, pingTimeout time.Duration) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: pingAfter, PingTimeout: pingTimeout}
	return t
}
