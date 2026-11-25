package logging_test

import (
	"bytes"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// What net/http quotes is dropped, and nothing else.
func TestStdLog(t *testing.T) {
	var b bytes.Buffer
	l := log.New(logging.StdLog(&b), "", 0)
	l.Print("hello")
	l.Printf("Unsolicited response received on idle HTTP channel starting with %q; err=%v", "canary\nGET /", io.EOF)
	if got := b.String(); got != "hello\nUnsolicited response received on idle HTTP channel\n" {
		t.Errorf("%q", got)
	}
}

// net/http still says it as StdLog expects: a version that doesn't fails this,
// rather than have StdLog let it through.
func TestNetHTTPQuotesUnsolicitedResponses(t *testing.T) {
	var mu sync.Mutex
	var raw, kept bytes.Buffer
	out := log.Writer()
	t.Cleanup(func() { log.SetOutput(out) })
	log.SetOutput(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		raw.Write(p)
		return logging.StdLog(&kept).Write(p)
	}))
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		buf := make([]byte, 4096)
		_, _ = conn.Read(buf)
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\ncanary-token")
		_ = conn.Close()
	}()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := (&http.Client{Transport: &http.Transport{}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		mu.Lock()
		quoted, left := raw.String(), kept.String()
		mu.Unlock()
		if strings.Contains(quoted, "canary") {
			if strings.Contains(left, "canary") || left == "" {
				t.Errorf("kept %q of %q", left, quoted)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("net/http wrote %q", quoted)
		}
	}
}

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
