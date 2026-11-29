package tokenerr

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"

	"golang.org/x/oauth2"
)

// asTransport is err as a client's Do returns it.
func asTransport(err error) error {
	return &url.Error{Op: "Post", URL: "https://login.example/canary-tenant/token", Err: err}
}

// What an admin needs to find out why Entra can't be reached is kept, as is what
// code checks for, and not the URL.
func TestCauseKeepsDiagnostics(t *testing.T) {
	dns := &net.DNSError{Err: "no such host", Name: "login.microsoftonline.com", Server: "10.0.0.53:53", IsNotFound: true}
	refused := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(10, 1, 2, 3), Port: 443}, Err: syscall.ECONNREFUSED}
	proxy := &net.OpError{Op: "proxyconnect", Net: "tcp", Err: errors.New("connection reset")}
	unknownCA := &tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}
	hostname := &tls.CertificateVerificationError{Err: x509.HostnameError{Certificate: &x509.Certificate{DNSNames: []string{"proxy.example"}}, Host: "login.microsoftonline.com"}}
	alert := tls.AlertError(40)
	for name, tc := range map[string]struct {
		err, is error
		says    string
	}{
		"DNS":               {&net.OpError{Op: "dial", Net: "tcp", Err: dns}, dns, "lookup login.microsoftonline.com on 10.0.0.53:53: no such host"},
		"refused":           {refused, syscall.ECONNREFUSED, "dial tcp 10.1.2.3:443: connection refused"},
		"a proxy":           {proxy, proxy, "proxyconnect tcp: connection reset"},
		"an unknown CA":     {unknownCA, unknownCA, "certificate signed by unknown authority"},
		"unwrapped":         {x509.UnknownAuthorityError{}, nil, "certificate signed by unknown authority"},
		"another host's":    {hostname, hostname, "certificate is valid for proxy.example, not login.microsoftonline.com"},
		"an alert":          {fmt.Errorf("remote error: %w", alert), alert, "handshake failure"},
		"cancelled":         {context.Canceled, context.Canceled, "context canceled"},
		"cancelled dialing": {&net.OpError{Op: "dial", Net: "tcp", Err: context.Canceled}, context.Canceled, "context canceled"},
		"out of time":       {context.DeadlineExceeded, context.DeadlineExceeded, "context deadline exceeded"},
		"a timeout":         {timeoutError{}, context.DeadlineExceeded, "context deadline exceeded"},
		"EOF":               {io.EOF, io.EOF, "EOF"},
		"a cut-off answer":  {fmt.Errorf("read: %w", io.ErrUnexpectedEOF), io.ErrUnexpectedEOF, "unexpected EOF"},
		"not TLS":           {tls.RecordHeaderError{Msg: "first record does not look like a TLS handshake", RecordHeader: [5]byte([]byte("canar"))}, nil, "tls: first record does not look like a TLS handshake"},
		"not HTTPS":         {http.ErrSchemeMismatch, http.ErrSchemeMismatch, "server gave HTTP response to HTTPS client"},
		"a redirect":        {&RedirectError{Status: 307}, nil, "the answer was a redirect (HTTP 307), which Lookout never follows"},
	} {
		t.Run(name, func(t *testing.T) {
			got := Sanitize(asTransport(tc.err))
			if !strings.HasPrefix(got.Error(), "token request: ") || !strings.Contains(got.Error(), tc.says) || strings.Contains(got.Error(), "canary") {
				t.Errorf("%q, want %q", got, tc.says)
			}
			if tc.is != nil && !errors.Is(got, tc.is) {
				t.Errorf("%v isn't %v", got, tc.is)
			}
		})
	}
	if err := Sanitize(nil); err != nil {
		t.Error(err)
	}
}

// timeoutError is an http.Client's timeout.
type timeoutError struct{}

func (timeoutError) Error() string { return "canary (Client.Timeout exceeded while awaiting headers)" }

func (timeoutError) Timeout() bool { return true }

// A proxy's refusal to connect is told by its status, as net/http knows it, and
// by nothing of its own.
func TestCauseKeepsAProxysRefusal(t *testing.T) {
	for line, says := range map[string]string{
		"407 Proxy Authentication Required": "a proxy answered HTTP 407 Proxy Authentication Required",
		"403 Forbidden":                     "a proxy answered HTTP 403 Forbidden",
		"502 Bad Gateway":                   "a proxy answered HTTP 502 Bad Gateway",
		"407 canary":                        "no usable answer (*errors.errorString)",
		"407 Forbidden canary":              "no usable answer (*errors.errorString)",
	} {
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			conn, buf, err := http.NewResponseController(w).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_, _ = buf.WriteString("HTTP/1.1 " + line + "\r\nContent-Length: 0\r\n\r\n")
			_ = buf.Flush()
			_ = conn.Close()
		}))
		u, err := url.Parse(proxy.URL)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://login.example/canary/token", strings.NewReader("canary"))
		if err != nil {
			t.Fatal(err)
		}
		res, err := (&http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(u)}}).Do(req)
		if err == nil {
			_ = res.Body.Close()
			t.Fatalf("%s: no error", line)
		}
		if got := Cause(err).Error(); got != says {
			t.Errorf("%s: %q, want %q", line, got, says)
		}
		proxy.Close()
	}
}

// Anything else keeps only its type, and what's kept is bounded.
func TestCauseIsBounded(t *testing.T) {
	for _, err := range []error{errors.New("malformed HTTP response canary"), fmt.Errorf("parse Location canary: %w", errors.New("canary"))} {
		got := Cause(asTransport(err))
		if strings.Contains(got.Error(), "canary") || !strings.Contains(got.Error(), "no usable answer") || errors.Unwrap(got) != nil {
			t.Errorf("%q", got)
		}
	}
	for _, n := range []int{1, MaxCause - len("lookup : x") - 1, MaxCause - len("lookup : x"), MaxCause - len("lookup : x") + 1, 10_000} {
		name := strings.Repeat("a", n)
		text := Cause(&net.DNSError{Err: "x", Name: name}).Error()
		whole := "lookup " + name + ": x"
		if len(whole) <= MaxCause && text != whole {
			t.Errorf("%d bytes were cut to %q", len(whole), text)
		}
		if len(text) > MaxCause || len(whole) > MaxCause && !strings.HasSuffix(text, "…") {
			t.Errorf("%d bytes became %d", len(whole), len(text))
		}
	}
	if text := Cause(&net.DNSError{Err: "x", Name: strings.Repeat("€", 500)}).Error(); !utf8.ValidString(text) {
		t.Error("cut in the middle of a character")
	}
}

// A refusal is told by the codes Lookout knows, and by nothing else of it.
func TestSanitizeKeepsCodes(t *testing.T) {
	for _, tc := range []struct {
		status      int
		oauth, desc string
		want        Refusal
		says        string
	}{
		{401, "invalid_client", "AADSTS7000215: canary", Refusal{401, "invalid_client", "7000215"}, "token request: invalid_client: AADSTS7000215: Invalid client secret provided."},
		{401, "invalid_client", "AADSTS7000222: canary", Refusal{401, "invalid_client", "7000222"}, "token request: invalid_client: AADSTS7000222: The client secret has expired."},
		{400, "invalid_grant", "AADSTS53003: canary", Refusal{400, "invalid_grant", "53003"}, "token request: invalid_grant: AADSTS53003"},
		{400, "canary", "AADSTS53003", Refusal{400, "", "53003"}, "token request: HTTP 400: AADSTS53003"},
		{502, "", "canary", Refusal{502, "", ""}, "token request: HTTP 502"},
		// Ten digits at most, and a whole number.
		{400, "", "AADSTS1234567890: x", Refusal{400, "", "1234567890"}, "token request: HTTP 400: AADSTS1234567890"},
		{400, "", "AADSTS12345678901: x", Refusal{400, "", ""}, "token request: HTTP 400"},
		{400, "", "AADSTS7000215canary", Refusal{400, "", ""}, "token request: HTTP 400"},
		{400, "", "AADSTS: x", Refusal{400, "", ""}, "token request: HTTP 400"},
	} {
		err := Sanitize(&oauth2.RetrieveError{
			Response: &http.Response{StatusCode: tc.status, Status: "canary"}, Body: []byte("canary"), ErrorCode: tc.oauth, ErrorDescription: tc.desc, ErrorURI: "canary",
		})
		var r *Refusal
		if !errors.As(err, &r) || *r != tc.want || err.Error() != tc.says {
			t.Errorf("%q %q: %q, %+v", tc.oauth, tc.desc, err, r)
		}
	}
}

func TestSafeCode(t *testing.T) {
	for _, code := range []string{"Forbidden", "ForbiddenByRbac", "ObjectIsDeletedButRecoverable", "AKV10022", "Authorization_RequestDenied", "serviceUnavailable"} {
		if SafeCode(code) != code {
			t.Errorf("%q isn't kept", code)
		}
	}
	for _, code := range []string{"", "a", "two words", "x8Q~abcdefghijklmnopqrstuvwxyz0123456789", "abc1def", "a.b", "12345", strings.Repeat("a", 65), "Code1234567", "A_B"} {
		if got := SafeCode(code); got != "" {
			t.Errorf("%q is kept", got)
		}
	}
}

// A code that may be an echo of a secret the request carried isn't kept,
// however much it looks like a code.
func TestSafeCodeDropsEchoes(t *testing.T) {
	const secret = "canaryLikeA_Code123456"
	if SafeCode(secret) != secret {
		t.Fatalf("%q isn't shaped like a code, so this tests nothing", secret)
	}
	for name, code := range map[string]string{
		"the secret":            secret,
		"the secret, recased":   strings.ToUpper(secret),
		"part of it":            "canaryLikeA",
		"its end":               "Code123456",
		"the secret, and more":  "Error" + secret,
		"a word, and its start": "Error" + secret[:10],
		"a word, and its end":   "Bad" + secret[len(secret)-8:],
	} {
		if got := SafeCode(code, "other", secret); got != "" {
			t.Errorf("%s: %q is kept", name, got)
		}
	}
	// As a vault's answer may echo a generated value.
	const generated = "canaryVaultEcho_Value000001"
	for _, code := range []string{"ErrorcanaryVault", "ErrorValue000001"} {
		if got := SafeCode(code, generated); got != "" {
			t.Errorf("%q, sent %q, is kept", got, generated)
		}
	}
	for _, code := range []string{"Forbidden", "ForbiddenByRbac", "AKV10022"} {
		if got := SafeCode(code, secret, ""); got != code {
			t.Errorf("%q, beside a secret it isn't part of: %q", code, got)
		}
	}
	// Parts of a secret shorter than minEcho are too common to go by, but a
	// whole secret of two characters or more never is, wherever it is in the
	// code. One character is in most codes, and doesn't say which it is.
	for _, tc := range []struct {
		code, secret string
		kept         bool
	}{
		{"InternalServerError", "v", true}, {"Int", "canaryInt", true}, {"ErrorAB", "canaryab", true},
		{"InternalServerError", "Int", false}, {"ErrorAB", "ab", false}, {"ErrorABC", "abc", false},
		{"InternalServerError", "Inte", false}, {"Inte", "canaryInte", false}, {"ab", "AB", false},
		// Four characters in a row, or three, in common.
		{"Errorcana", "canary", false}, {"Errorcan", "canary", true},
	} {
		if got := SafeCode(tc.code, tc.secret); (got != "") != tc.kept {
			t.Errorf("%q, sent %q: %q, want it kept: %v", tc.code, tc.secret, got, tc.kept)
		}
	}
}

// bearerToken is shaped like one of Entra's, a JWT, though shorter.
var bearerToken = strings.Join([]string{
	base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"RS256"}`)),
	base64.RawURLEncoding.EncodeToString([]byte(`{"aud":"https://vault.azure.net","canary":true}`)),
	base64.RawURLEncoding.EncodeToString([]byte("signature-of-the-canary-token")),
}, ".")

// Text that has eight characters in a row of a bearer token, in any case,
// anywhere, may be an echo of it. Fewer, a token too short to look for, and a
// token sent but not echoed aren't.
func TestEchoes(t *testing.T) {
	signature := bearerToken[strings.LastIndex(bearerToken, ".")+1:]
	for name, text := range map[string]string{
		"the token":           bearerToken,
		"the token, recased":  strings.ToUpper(bearerToken),
		"in a sentence":       "Bearer " + bearerToken + " was refused.",
		"its signature":       "bad signature " + signature,
		"eight of its middle": "near " + bearerToken[60:68] + " here",
		"its end":             "ends " + bearerToken[len(bearerToken)-8:],
	} {
		if !Echoes(text, "other-token-value", bearerToken) {
			t.Errorf("%s: %q isn't taken for an echo", name, text)
		}
	}
	for name, tc := range map[string]struct{ text, token string }{
		"seven of it":          {"near " + bearerToken[60:67] + " here", bearerToken},
		"a message":            {"Caller is not authorized to perform action on resource.", bearerToken},
		"a short token":        {"the token t1234 was refused", "t1234"},
		"no token":             {"the token t1234 was refused", ""},
		"shorter than a match": {"eyJ0eXA", bearerToken},
	} {
		if Echoes(tc.text, tc.token) {
			t.Errorf("%s: %q is taken for an echo", name, tc.text)
		}
	}
}

// A message is kept, bounded as its caller says, unless what's kept of it may
// echo the token.
func TestSafeMessage(t *testing.T) {
	const msg = "Caller is not authorized to perform action on resource."
	if got := SafeMessage("  "+msg+"\n", MaxCause, bearerToken); got != msg {
		t.Errorf("%q, want %q", got, msg)
	}
	if got := SafeMessage("Invalid token "+bearerToken[40:56], MaxCause, bearerToken); got != "" {
		t.Errorf("%q is kept", got)
	}
	long := strings.Repeat("x", 2*MaxCause)
	if got := SafeMessage(long, MaxCause, bearerToken); len(got) > MaxCause || !strings.HasSuffix(got, "…") {
		t.Errorf("%d bytes kept: %q", len(got), got)
	}
	// What's cut off isn't kept, so it can't be an echo.
	if got := SafeMessage(long+bearerToken, MaxCause, bearerToken); got == "" {
		t.Error("a message whose echo is cut off isn't kept")
	}
	// A caller may keep more, and what more it keeps is looked in too: eight
	// characters of the token, after MaxCause bytes, are an echo within 1,000.
	echo := long + " Invalid token " + strings.ToUpper(bearerToken[60:68])
	if got := SafeMessage(echo, 1000, bearerToken); got != "" {
		t.Errorf("an echo after MaxCause bytes, within the bound, is kept: %q", got)
	}
	if got := SafeMessage(long, 1000, bearerToken); got != long {
		t.Errorf("%d bytes kept of %d, within a bound of 1,000", len(got), len(long))
	}
	if got := SafeMessage(long+long, 1000, bearerToken); len(got) > 1000 || !strings.HasSuffix(got, "…") {
		t.Errorf("%d bytes kept, within a bound of 1,000", len(got))
	}
}

// A code is kept if SafeCode keeps it and it doesn't echo the token, which it's
// never taken for by a few characters in common.
func TestSafeCodeFrom(t *testing.T) {
	for _, code := range []string{"Forbidden", "ObjectIsDeletedButRecoverable", "Request_UnsupportedQuery", "AKV10022"} {
		// Each shares four characters in a row with this token.
		token := strings.Repeat("A0-_", 100) + strings.ToLower(code[len(code)-4:]) + strings.Repeat("_-0A", 100)
		if got := SafeCodeFrom(code, token); got != code {
			t.Errorf("%q, beside a token it has four characters of: %q", code, got)
		}
	}
	for name, tc := range map[string]struct{ code, token, sent string }{
		"part of the token":     {"Error" + "AbCdEfGhIj", strings.Repeat("0", 50) + "abcdefghij" + strings.Repeat("0", 50), ""},
		"not like a code":       {"two words", "", ""},
		"part of a sent secret": {"ErrorcanaryX", "", "canaryValue"},
	} {
		if got := SafeCodeFrom(tc.code, tc.token, tc.sent); got != "" {
			t.Errorf("%s: %q is kept", name, got)
		}
	}
}
