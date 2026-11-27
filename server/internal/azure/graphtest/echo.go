package graphtest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// EchoAnswer is how a token endpoint, or a proxy before it, answers a token
// request with the form it was sent, client secret included.
type EchoAnswer struct {
	Name   string
	Answer func(w http.ResponseWriter, form string)
}

// padding makes the answers long, so a test can tell one that's kept.
var padding = strings.Repeat(" padding", 25_000)

// EchoAnswers are such answers, in each part that Lookout, or the packages it
// uses, might read or quote. Some redirect to another server, which fails the
// test if it gets any request.
func EchoAnswers(t testing.TB) []EchoAnswer {
	t.Helper()
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		t.Errorf("a redirect was followed: %s %s, with %d bytes", r.Method, r.URL, len(body))
	}))
	t.Cleanup(elsewhere.Close)
	redirect := func(status int, location string) func(http.ResponseWriter, string) {
		return func(w http.ResponseWriter, form string) {
			// What a host may hold of the client secret.
			_, secret, _ := strings.Cut(form, "client_secret=")
			secret, _, _ = strings.Cut(secret, "%")
			w.Header()["Location"] = []string{strings.NewReplacer("FORM", form, "SECRET", secret).Replace(location)}
			w.WriteHeader(status)
		}
	}
	answer := func(status int, contentType, format string, encode func(string) string) func(http.ResponseWriter, string) {
		return func(w http.ResponseWriter, form string) {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(status)
			_, _ = fmt.Fprint(w, strings.ReplaceAll(format, "FORM", encode(form)))
		}
	}
	raw := func(s string) string { return s }
	decoded := func(s string) string {
		out, _ := url.QueryUnescape(s)
		quoted, _ := json.Marshal(out)
		return strings.Trim(string(quoted), `"`)
	}
	return []EchoAnswer{
		{"a 502 page", answer(http.StatusBadGateway, "text/html", "<html><body>upstream failed for FORM"+padding, raw)},
		{"a 502 page, HTML-escaped", answer(http.StatusBadGateway, "text/html", "<html><body>upstream failed for FORM", func(s string) string { return html.EscapeString(decoded(s)) })},
		{"a 400 page, base64", answer(http.StatusBadRequest, "text/html", "FORM", func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) })},
		{"a plain-text 500", answer(http.StatusInternalServerError, "text/plain", "FORM", raw)},
		{"the description", answer(http.StatusUnauthorized, "application/json", `{"error":"invalid_client","error_description":"AADSTS53003: FORM`+padding+`"}`, raw)},
		{"the description, decoded", answer(http.StatusUnauthorized, "application/json", `{"error":"invalid_client","error_description":"AADSTS53003: FORM"}`, decoded)},
		{"an invalid secret's description", answer(http.StatusUnauthorized, "application/json", `{"error":"invalid_client","error_description":"AADSTS7000215: FORM"}`, decoded)},
		{"a retryable code's description", answer(http.StatusBadRequest, "application/json", `{"error":"temporarily_unavailable","error_description":"AADSTS50196: FORM"}`, decoded)},
		{"the error code", answer(http.StatusBadRequest, "application/json", `{"error":"FORM`+padding+`","error_description":"AADSTS53003"}`, decoded)},
		{"the AADSTS code", answer(http.StatusBadRequest, "application/json", `{"error":"invalid_request","error_description":"AADSTSFORM"}`, decoded)},
		{"the error URI", answer(http.StatusBadRequest, "application/json", `{"error":"invalid_request","error_uri":"https://login.example/?FORM"}`, raw)},
		{"a form-encoded error", answer(http.StatusBadRequest, "application/x-www-form-urlencoded", "error=invalid_client&error_description=FORM", url.QueryEscape)},
		{"a form-encoded error code", answer(http.StatusBadRequest, "application/x-www-form-urlencoded", "error=FORM", url.QueryEscape)},
		{"a 200 that isn't a token", answer(http.StatusOK, "text/plain", "echo %zz FORM", raw)},
		{"a 200 that's malformed JSON", answer(http.StatusOK, "application/json", "FORM", raw)},
		{"a 200 with mistyped JSON", answer(http.StatusOK, "application/json", `{"access_token":"t","expires_in":"FORM"}`, decoded)},
		{"a 200 with no token", answer(http.StatusOK, "application/json", `{"echo":"FORM"}`, decoded)},
		{"a 200 with an error", answer(http.StatusOK, "application/json", `{"error":"FORM"}`, decoded)},
		{"a redirect nowhere", redirect(http.StatusFound, "http://[FORM")},
		{"a redirect to a closed port", redirect(http.StatusFound, "http://127.0.0.1:1/?FORM")},
		{"a redirect to its name", redirect(http.StatusFound, "http://SECRET.invalid/")},
		{"a 307 to its name", redirect(http.StatusTemporaryRedirect, "http://SECRET.invalid/")},
		{"a redirect to its zone", redirect(http.StatusFound, "http://[::1%25SECRET]:1/")},
		{"a 307 to its zone", redirect(http.StatusTemporaryRedirect, "http://[::1%25SECRET]:1/")},
		{"a redirect with it as the scheme", redirect(http.StatusFound, "SECRET://x/")},
		{"a redirect with it as the user", redirect(http.StatusFound, "http://SECRET@127.0.0.1:1/")},
		{"a 301 elsewhere", redirect(http.StatusMovedPermanently, elsewhere.URL+"/?FORM")},
		{"a 302 elsewhere", redirect(http.StatusFound, elsewhere.URL+"/?FORM")},
		{"a 303 elsewhere", redirect(http.StatusSeeOther, elsewhere.URL+"/?FORM")},
		{"a 307 elsewhere", redirect(http.StatusTemporaryRedirect, elsewhere.URL+"/?FORM")},
		{"a 308 elsewhere", redirect(http.StatusPermanentRedirect, elsewhere.URL+"/?FORM")},
		{"an answer that isn't HTTP", hijacked("FORM\r\n\r\n")},
		{"a malformed header", hijacked("HTTP/1.1 400 Bad Request\r\nFORM\r\n\r\n")},
		{"a malformed status", hijacked("HTTP/1.1 FORM\r\n\r\n")},
		{"a malformed length", hijacked("HTTP/1.1 400 Bad Request\r\nContent-Length: FORM\r\n\r\n")},
		{"a malformed encoding", hijacked("HTTP/1.1 400 Bad Request\r\nTransfer-Encoding: FORM\r\n\r\n")},
		{"a status line", hijacked("HTTP/1.1 502 FORM\r\nContent-Length: 0\r\n\r\n")},
		{"a 400 and bytes past it", hijacked("HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\nFORM")},
		{"a 200 and bytes past it", hijacked("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nContent-Type: application/json\r\n\r\n{}FORM")},
		{"a 204 and bytes past it", hijacked("HTTP/1.1 204 No Content\r\n\r\nFORM")},
		{"a 302 and bytes past it", hijacked("HTTP/1.1 302 Found\r\nLocation: /x\r\nContent-Length: 0\r\n\r\nFORM")},
		{"a 304 and bytes past it", hijacked("HTTP/1.1 304 Not Modified\r\n\r\nFORM")},
		{"a chunked 502 and bytes past it", hijacked("HTTP/1.1 502 Bad Gateway\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n\r\nFORM")},
		{"a malformed chunk", hijacked("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\nFORM\r\n\r\n")},
		{"a malformed trailer", hijacked("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n2\r\n{}\r\n0\r\nFORM\r\n\r\n")},
		{"a cut-off answer", hijacked("HTTP/1.1 400 Bad Request\r\nContent-Length: 9999\r\n\r\nFORM")},
	}
}

// VaultEchoAnswers are EchoAnswers, and others, of a vault or Microsoft Graph,
// which answer errors as JSON of their own.
func VaultEchoAnswers(t testing.TB) []EchoAnswer {
	t.Helper()
	answer := func(status int, body string) func(http.ResponseWriter, string) {
		return func(w http.ResponseWriter, form string) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			out, _ := url.QueryUnescape(form)
			quoted, _ := json.Marshal(out)
			_, secret, _ := strings.Cut(out, "client_secret=")
			// As much of it as Leaked looks for "in part".
			part := secret[:min(len(secret), 12)]
			_, _ = fmt.Fprint(w, strings.NewReplacer("FORM", strings.Trim(string(quoted), `"`), "SECRET", secret, "PART", part).Replace(body))
		}
	}
	out := EchoAnswers(t)
	for _, status := range []int{400, 401, 403, 404, 409, 429, 500} {
		for _, body := range []string{
			`{"error":{"code":"BadParameter","message":"FORM"}}`,
			`{"error":{"code":"SECRET","message":"no"}}`,
			`{"error":{"code":"Forbidden","message":"no","innererror":{"code":"SECRET"}}}`,
			// A word, and part of it.
			`{"error":{"code":"ErrorPART","message":"no"}}`,
		} {
			out = append(out, EchoAnswer{fmt.Sprintf("a %d of %.40s", status, body), answer(status, body)})
		}
	}
	return append(out, EchoAnswer{"a challenge", func(w http.ResponseWriter, form string) {
		w.Header().Set("WWW-Authenticate", `Bearer authorization="https://login.example/`+form+`"`)
		w.WriteHeader(http.StatusUnauthorized)
	}})
}

// hijacked answers with bytes of its own.
func hijacked(format string) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, form string) {
		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			panic(err)
		}
		defer func() { _ = conn.Close() }()
		_, _ = buf.WriteString(strings.ReplaceAll(format, "FORM", form))
		_ = buf.Flush()
	}
}

// Canary starts each client secret that mustn't leak, in tests.
const Canary = "canary"

// RunCapturingStdLog runs a package's tests, for TestMain, and fails them if
// anything wrote a Canary to the standard logger. Package net/http does, of what
// comes past the end of an answer, whatever logger Lookout uses.
func RunCapturingStdLog(m interface{ Run() int }) int {
	var mu sync.Mutex
	var leaks []string
	log.SetOutput(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(string(p), Canary) {
			leaks = append(leaks, string(p))
		}
		return os.Stderr.Write(p)
	}))
	code := m.Run()
	// It's written as an idle connection is read, after its answer is.
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(leaks) > 0 {
		fmt.Printf("FAIL: %d lines of the standard log hold a canary, such as: %.300s\n", len(leaks), leaks[0])
		return 1
	}
	return code
}

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// Leaked is the form, of those a client secret may be in, that text holds it
// in, or "".
func Leaked(text, secret string) string {
	quoted, _ := json.Marshal(secret)
	for name, form := range map[string]string{
		"raw": secret, "URL-encoded": url.QueryEscape(secret), "path-escaped": url.PathEscape(secret), "HTML-escaped": html.EscapeString(secret),
		"JSON-escaped":       strings.Trim(string(quoted), `"`),
		"doubly URL-encoded": url.QueryEscape(url.QueryEscape(secret)),
		// Whatever surrounds it, part of it is as it is.
		"in part": secret[:12],
	} {
		if strings.Contains(text, form) {
			return name
		}
	}
	for shift := range 3 {
		whole := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", shift) + secret))
		if strings.Contains(text, whole[4:len(whole)-4]) {
			return "base64"
		}
	}
	return ""
}
