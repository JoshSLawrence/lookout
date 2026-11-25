package graphtest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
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
// uses, might read or quote.
func EchoAnswers() []EchoAnswer {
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
		{"a redirect nowhere", func(w http.ResponseWriter, form string) {
			w.Header()["Location"] = []string{"http://[" + form}
			w.WriteHeader(http.StatusFound)
		}},
		{"a redirect to a closed port", func(w http.ResponseWriter, form string) {
			w.Header().Set("Location", "http://127.0.0.1:1/?"+form)
			w.WriteHeader(http.StatusFound)
		}},
		{"an answer that isn't HTTP", hijacked("FORM\r\n\r\n")},
		{"a malformed header", hijacked("HTTP/1.1 400 Bad Request\r\nFORM\r\n\r\n")},
		{"a malformed status", hijacked("HTTP/1.1 FORM\r\n\r\n")},
		{"a malformed length", hijacked("HTTP/1.1 400 Bad Request\r\nContent-Length: FORM\r\n\r\n")},
		{"a malformed encoding", hijacked("HTTP/1.1 400 Bad Request\r\nTransfer-Encoding: FORM\r\n\r\n")},
		{"a status line", hijacked("HTTP/1.1 502 FORM\r\nContent-Length: 0\r\n\r\n")},
		{"a cut-off answer", hijacked("HTTP/1.1 400 Bad Request\r\nContent-Length: 9999\r\n\r\nFORM")},
	}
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
