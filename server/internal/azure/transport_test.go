package azure

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestTransportDropsAConnectionThatStopsAnswering covers a connection the
// network stops carrying without closing it: transport finds out by PING, so
// the request sent on it fails soon, rather than at the client's timeout, and
// the next one goes over a new connection.
func TestTransportDropsAConnectionThatStopsAnswering(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	p := newBlackHoleProxy(t, srv.Listener.Addr().String())

	tr := newTransport(250*time.Millisecond, 250*time.Millisecond)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	tr.TLSClientConfig = &tls.Config{RootCAs: roots}
	t.Cleanup(tr.CloseIdleConnections)
	c := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	// get returns the protocol of the answer.
	get := func() (string, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+p.ln.Addr().String()+"/", nil)
		if err != nil {
			return "", err
		}
		res, err := c.Do(req)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(io.Discard, res.Body)
		return res.Proto, errors.Join(err, res.Body.Close())
	}

	if proto, err := get(); err != nil || proto != "HTTP/2.0" || p.accepts.Load() != 1 {
		t.Fatalf("first request = %q, %v, over %d connections; want HTTP/2.0 over 1", proto, err, p.accepts.Load())
	}
	p.blackHole()
	start := time.Now()
	if _, err := get(); err == nil {
		t.Fatal("a request on the connection that stopped answering succeeded")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("a request on the connection that stopped answering failed after %v, want under 3s", took)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		proto, err := get()
		if err == nil {
			if proto != "HTTP/2.0" || p.accepts.Load() != 2 {
				t.Fatalf("request after the connection was dropped = %q over %d connections; want HTTP/2.0 over 2", proto, p.accepts.Load())
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no request succeeded after the connection was dropped: %v", err)
		}
	}
}

// blackHoleProxy forwards TCP connections to a backend until blackHole, after
// which the connections it has carry nothing either way, and never close, as a
// network that drops them without saying so does. New ones still work.
type blackHoleProxy struct {
	ln      net.Listener
	accepts atomic.Int32

	mu     sync.Mutex
	closed bool
	conns  []net.Conn
	holes  []*atomic.Bool
}

func newBlackHoleProxy(t *testing.T, backend string) *blackHoleProxy {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &blackHoleProxy{ln: ln}
	var wg sync.WaitGroup
	t.Cleanup(func() {
		_ = ln.Close()
		p.mu.Lock()
		p.closed = true
		for _, c := range p.conns {
			_ = c.Close()
		}
		p.mu.Unlock()
		wg.Wait()
	})
	wg.Go(func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			p.accepts.Add(1)
			server, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", backend)
			if err != nil {
				_ = client.Close()
				continue
			}
			hole := new(atomic.Bool)
			p.mu.Lock()
			if p.closed {
				p.mu.Unlock()
				_ = client.Close()
				_ = server.Close()
				return
			}
			p.conns = append(p.conns, client, server)
			p.holes = append(p.holes, hole)
			p.mu.Unlock()
			pipe := func(dst, src net.Conn) {
				buf := make([]byte, 32<<10)
				for {
					n, err := src.Read(buf)
					if err != nil {
						return
					}
					if !hole.Load() {
						_, _ = dst.Write(buf[:n])
					}
				}
			}
			wg.Go(func() { pipe(server, client) })
			wg.Go(func() { pipe(client, server) })
		}
	})
	return p
}

// blackHole makes every connection the proxy has carry nothing more.
func (p *blackHoleProxy) blackHole() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, h := range p.holes {
		h.Store(true)
	}
}

// TestOnlyHTTPClientMakesAzureClients scans every non-test Go file of the
// server for an HTTP client or transport made other than by HTTPClient
// (transport.go), whose transport drops connections that stop answering.
// net/http's default client and transport never do, so a request sent on one
// hangs until its timeout, and the connection stays in the pool for minutes.
func TestOnlyHTTPClientMakesAzureClients(t *testing.T) {
	banned := []string{"http.Client{", "http.DefaultTransport", "http.DefaultClient", "http.Get(", "http.Post("}
	const allowed = "internal/azure/transport.go"
	sawAllowed := false
	server := os.DirFS(serverRoot)
	err := fs.WalkDir(server, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := fs.ReadFile(server, path)
		if err != nil {
			return err
		}
		for _, b := range banned {
			if !strings.Contains(string(src), b) {
				continue
			}
			if path == allowed {
				sawAllowed = true
				continue
			}
			t.Errorf("%s: %s: make the client with azure.HTTPClient instead, so its connections are dropped when they stop answering", path, b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The scan sees the one place allowed, so it's looking in the right one.
	if !sawAllowed {
		t.Errorf("found none of %v in %s: the scan or this test is out of date", banned, allowed)
	}
}
