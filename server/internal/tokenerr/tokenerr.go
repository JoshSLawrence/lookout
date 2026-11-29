// Package tokenerr makes the failures of requests that carry secrets safe to
// keep, log and show: those to Entra's token endpoint (Sanitize), and others that
// got no usable answer (Cause). Whatever answers one, such as a proxy's error
// page, may echo it, at any length, in any part of the answer. So what's kept of a
// token endpoint's answer is only codes Lookout knows, and of an answer that never
// came, only its cause. Of other answers, such as a vault's or Microsoft Graph's
// errors, what's kept is a code shaped like one (SafeCode), and a message
// (SafeMessage), bounded, unless either may echo what the request carried, its
// bearer token included.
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
		return fmt.Errorf("token request: %w", Cause(err))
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

// MaxCause bounds what Cause's errors say, in bytes.
const MaxCause = 300

// Cause is why a request got no usable answer, for the log and errors.Is.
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
		record   tls.RecordHeaderError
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
	case errors.As(err, &record):
		// It holds bytes of the answer too, which its text doesn't.
		return errors.New(record.Error())
	case errors.Is(err, http.ErrSchemeMismatch):
		cause = http.ErrSchemeMismatch
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		cause = context.DeadlineExceeded
	case errors.Is(err, io.ErrUnexpectedEOF):
		cause = io.ErrUnexpectedEOF
	case errors.Is(err, io.EOF):
		cause = io.EOF
	default:
		// Package net/http tells a proxy that refused to connect by its status
		// line's text alone.
		for code := http.StatusMultipleChoices; code <= http.StatusNetworkAuthenticationRequired; code++ {
			if text := http.StatusText(code); text != "" && err.Error() == text {
				return fmt.Errorf("a proxy answered HTTP %d %s", code, text)
			}
		}
		return fmt.Errorf("no usable answer (%T)", err)
	}
	return &bounded{text: Bound(cause.Error()), err: cause}
}

// Bound is text, cut to MaxCause bytes.
func Bound(text string) string { return boundTo(text, MaxCause) }

// boundTo is text, cut to limit bytes.
func boundTo(text string, limit int) string {
	if len(text) > limit {
		return strings.ToValidUTF8(text[:limit-len("…")], "") + "…"
	}
	return text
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

// SafeCode is code, an error code from an answer, such as Forbidden, AKV10022 or
// Authorization_RequestDenied, or "" if it isn't like one, or if it may hold an
// echo of sent, the secrets the request carried: it is one, holds one of two
// characters or more, or has minEcho characters in a row of one, in any case,
// wherever they are in either. A secret of one character is in most codes, and
// they don't say which it is. An answer may echo what it was sent as its code,
// whole or in part, and a secret may be shaped like a code: Entra's aren't, but
// nothing else promises that, so a request that carried one names it here. A
// code dropped by chance only says less: what the answer meant is read from the
// code as it came. It doesn't catch an echo that leaves out the characters a code
// can't have: written ab~cd~ef~gh, the code abcdefgh is kept. No vault is known
// to answer like that, and a proxy that echoes a request quotes it as it came.
func SafeCode(code string, sent ...string) string {
	if len(code) > 64 || !errorCode.MatchString(code) {
		return ""
	}
	lower := strings.ToLower(code)
	for _, s := range sent {
		s = strings.ToLower(s)
		if s == lower || len(s) >= 2 && strings.Contains(lower, s) {
			return ""
		}
		for i := 0; i+minEcho <= len(lower); i++ {
			if strings.Contains(s, lower[i:i+minEcho]) {
				return ""
			}
		}
	}
	return code
}

// SafeCodeFrom is SafeCode(code, sent...), or "" if it Echoes token, the bearer
// token the request carried.
func SafeCodeFrom(code, token string, sent ...string) string {
	if Echoes(code, token) {
		return ""
	}
	return SafeCode(code, sent...)
}

// SafeMessage is msg, an error message from an answer to a request that carried
// tokens, bearer tokens, cut to limit bytes, or "" if what's left Echoes one.
// A message says why, which codes often don't, so it's kept unless it may hold
// part of a token: an endpoint, or a proxy before it, may quote the request it
// was sent, Authorization header included. Each caller bounds it as its errors
// need: MaxCause, unless its messages say more that's of use. Only what's kept
// is looked in, so it may echo a token in what's cut off.
func SafeMessage(msg string, limit int, tokens ...string) string {
	msg = boundTo(strings.TrimSpace(msg), limit)
	if Echoes(msg, tokens...) {
		return ""
	}
	return msg
}

// Echoes reports whether text may hold an echo of one of tokens, the bearer
// tokens a request carried: it has minTokenEcho characters in a row of one, in
// any case, wherever they are in either. A token is long, about 2,000 characters
// for one of Entra's, so SafeCode's minEcho would find one in about one code in a
// hundred by chance, and drop codes that say what went wrong: four characters of
// a token are no use to anyone, and minTokenEcho are rare by chance. A token
// shorter than minTokenEcho is never looked for: no real one is.
func Echoes(text string, tokens ...string) bool {
	if len(text) < minTokenEcho {
		return false
	}
	lower := strings.ToLower(text)
	for _, tok := range tokens {
		if len(tok) < minTokenEcho {
			continue
		}
		runs := make(map[string]bool, len(tok))
		tok = strings.ToLower(tok)
		for i := 0; i+minTokenEcho <= len(tok); i++ {
			runs[tok[i:i+minTokenEcho]] = true
		}
		for i := 0; i+minTokenEcho <= len(lower); i++ {
			if runs[lower[i:i+minTokenEcho]] {
				return true
			}
		}
	}
	return false
}

// minTokenEcho is how many characters in a row text must have in common with a
// bearer token to be taken for an echo of it. Matching ignores case, so each of
// a random token's letters matches a message's letter one time in 32, not 64: a
// message of MaxCause bytes has eight of a random token of 2,000 characters by
// chance about once in two million, and one of 1,000 bytes, as Key Vault's are
// kept, about once in 550,000. Such a message is only dropped, and says less.
// Entra's tokens aren't wholly random, but what they have in common, such as a
// JWT's header, is in no message Microsoft writes.
const minTokenEcho = 8

// minEcho is how many characters in a row a code must have in common with a
// secret to be taken for an echo of it. Fewer are common by chance, and say
// little: Entra shows a secret's first three characters, as its hint, to anyone
// who can read its app registration. Four in common with a random secret of
// Entra's shape are rare: about once in a thousand or so for Key Vault's longest
// codes, such as ObjectIsDeletedButRecoverable, and less often for shorter ones.
const minEcho = 4

// errorCode is what Azure's error codes are like: one or two words, and a number.
var errorCode = regexp.MustCompile(`^[A-Za-z]{2,}(_[A-Za-z]{2,})?\d{0,6}$`)
