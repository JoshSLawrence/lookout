// Package tokenerr makes the failures of requests to Entra's token endpoint
// safe to keep, log and show. Such a request carries a client secret, and
// whatever answers it, such as a proxy's error page, may echo it, at any length,
// in any part of the answer. So what's kept of an answer is only codes Lookout
// knows, and of one that never came, only its cause.
package tokenerr

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/oauth2"
)

// Refusal is what a token endpoint that refused a request answered: the status,
// and the OAuth error code and AADSTS code, without its prefix, if Lookout knows
// them, or "".
type Refusal struct {
	Status        int
	OAuth, AADSTS string
}

func (r *Refusal) Error() string {
	out := fmt.Sprintf("token request: HTTP %d", r.Status)
	if r.OAuth != "" {
		out = "token request: " + r.OAuth
	}
	if r.AADSTS == "" {
		return out
	}
	out += ": AADSTS" + r.AADSTS
	if m := meanings[r.AADSTS]; m != "" {
		out += ": " + m
	}
	return out
}

// oauthErrors are the OAuth error codes Entra answers token requests with.
var oauthErrors = []string{
	"invalid_request", "invalid_client", "invalid_grant", "unauthorized_client", "unsupported_grant_type", "invalid_scope",
	"invalid_resource", "access_denied", "consent_required", "interaction_required", "login_required", "temporarily_unavailable", "server_error",
}

// aadsts finds the AADSTS error code in an Entra error description.
var aadsts = regexp.MustCompile(`AADSTS(\d{1,10})\b`)

// meanings say what Entra means by the AADSTS codes people look up.
var meanings = map[string]string{
	"7000215": "Invalid client secret provided.",
	"7000222": "The client secret has expired.",
	"700016":  "The client ID isn't an app registration of this tenant.",
	"90002":   "The tenant isn't found.",
}

// Sanitize is err, a token request's failure from package oauth2, without
// anything of the answer but a *Refusal's codes, or what Cause keeps.
func Sanitize(err error) error {
	if err == nil {
		return nil
	}
	var re *oauth2.RetrieveError
	if !errors.As(err, &re) {
		return Cause(err)
	}
	r := &Refusal{}
	if m := aadsts.FindStringSubmatch(re.ErrorDescription); m != nil {
		r.AADSTS = m[1]
	}
	if slices.Contains(oauthErrors, re.ErrorCode) {
		r.OAuth = re.ErrorCode
	}
	if re.Response != nil {
		r.Status = re.Response.StatusCode
	}
	return r
}

// MaxCause bounds what Cause's errors say, in bytes, besides their prefix.
const MaxCause = 300

// Cause is why a token request got no usable answer, for the log and errors.Is.
// Causes about the network, TLS, or giving up are kept, at most MaxCause bytes of
// their text. Any other, such as a malformed answer's, may quote what was
// received, so it keeps only its type. The request mustn't follow redirects
// (RefuseRedirect): where one leads is part of an answer, and these name it.
func Cause(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		// It names the URL, so the tenant.
		err = ue.Err
	}
	var (
		op       *net.OpError
		dns      *net.DNSError
		cert     *tls.CertificateVerificationError
		authFail x509.UnknownAuthorityError
		alert    tls.AlertError
		redirect *RedirectError
		timeout  interface{ Timeout() bool }
	)
	var cause error
	switch {
	case errors.Is(err, context.Canceled):
		cause = context.Canceled
	case errors.As(err, &redirect):
		cause = redirect
	case errors.As(err, &dns):
		cause = dns
	case errors.As(err, &op):
		cause = op
	case errors.As(err, &cert):
		cause = cert
	case errors.As(err, &authFail):
		cause = authFail
	case errors.As(err, &alert):
		cause = alert
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		cause = context.DeadlineExceeded
	case errors.Is(err, io.ErrUnexpectedEOF):
		cause = io.ErrUnexpectedEOF
	case errors.Is(err, io.EOF):
		cause = io.EOF
	default:
		return fmt.Errorf("token request: no usable answer (%T)", err)
	}
	text := cause.Error()
	if len(text) > MaxCause {
		text = strings.ToValidUTF8(text[:MaxCause-len("…")], "") + "…"
	}
	return &bounded{text: "token request: " + text, err: cause}
}

// bounded is a cause with a bounded text.
type bounded struct {
	text string
	err  error
}

func (b *bounded) Error() string { return b.text }

func (b *bounded) Unwrap() error { return b.err }

// RedirectError is a redirect that wasn't followed. It doesn't say where to: that
// may be what was sent.
type RedirectError struct {
	Status int
}

func (e *RedirectError) Error() string {
	return fmt.Sprintf("the answer was a redirect (HTTP %d), which Lookout never follows", e.Status)
}

// RefuseRedirect is the CheckRedirect of a client that makes token requests: it
// fails with a *RedirectError rather than follow a redirect. A 307 or 308 would
// have it send the request, client secret included, to wherever the answer says.
func RefuseRedirect(req *http.Request, _ []*http.Request) error {
	e := &RedirectError{}
	if req.Response != nil {
		e.Status = req.Response.StatusCode
	}
	return e
}
