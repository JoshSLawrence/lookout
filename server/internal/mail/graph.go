package mail

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tokenerr"
)

// Graph is the real Mailer. It gets an app-only token for the Mail
// connection's app registration with the client-credentials flow, then
// sends the message as the sender mailbox with
// POST /users/{sender}/sendMail, in MIME format: Compose's bytes, so the
// plain-text and HTML bodies, the inline parts, the From display name and
// the auto-reply headers all arrive. (sendMail's JSON format only takes
// custom headers named x-…, so it couldn't send Auto-Submitted.) The app
// registration needs Mail.Send, scoped to the
// sender mailbox by Exchange RBAC for Applications
// (docs/setup/mail-connection.md).
//
// It keeps each connection's token until shortly before it expires, so a
// run of emails asks Entra for one token rather than one each. A changed
// client secret, tenant or client ID is another connection, with a token
// of its own. A token carries the permissions granted when Entra issued it,
// so when Graph refuses one that's more than renewRefusedAfter old, Send gets
// a new one and sends the email once more.
//
// If Entra refuses the client secret as invalid, and a self-rotation switched
// to it less than an hour ago, Graph gets a token with the previous one
// (Connection.Fallback), which it uses for azure.FallbackTokenFor at most.
type Graph struct {
	// HTTPClient makes every request. Nil means azure.HTTPClient with a
	// 30-second timeout.
	HTTPClient *http.Client
	// LoginBaseURL is the Entra authority. Empty means
	// https://login.microsoftonline.com.
	LoginBaseURL string
	// GraphBaseURL is Graph's root. Empty means
	// https://graph.microsoft.com/v1.0.
	GraphBaseURL string
	// Metrics, if set, counts tokens got with the Mail connection's previous
	// client secret, which Log, if set, records too.
	Metrics *azure.Metrics
	Log     *slog.Logger

	mu sync.Mutex
	// tokens are the cached tokens, by tokenKey.
	tokens map[[32]byte]*cachedToken
}

var _ Mailer = (*Graph)(nil)

// cachedToken is one connection's place in the cache.
type cachedToken struct {
	// asking is the token request under way, if one is, which calls at the
	// same time share. Graph's mu guards it, and token.
	asking *tokenRequest
	// token is the last token, or nil.
	token *graphToken
}

// tokenRequest is a token request, made by one call and shared by others.
type tokenRequest struct {
	// done is closed once the rest is set.
	done  chan struct{}
	token *graphToken
	err   error
	// abandoned means the call that made it gave up, which says nothing to
	// the others.
	abandoned bool
}

// graphToken is a token, and when Lookout got it.
type graphToken struct {
	*azure.IssuedToken
	fetchedAt time.Time
}

// usable reports whether t may be used for another call.
func (t *graphToken) usable() bool {
	return t != nil && time.Until(t.Expiry) > tokenMargin && (t.UseBefore.IsZero() || time.Now().Before(t.UseBefore))
}

const (
	defaultLoginBaseURL = "https://login.microsoftonline.com"
	defaultGraphBaseURL = "https://graph.microsoft.com/v1.0"
	graphScope          = "https://graph.microsoft.com/.default"
	graphTimeout        = 30 * time.Second
	// tokenMargin is how long before a cached token expires Graph stops
	// using it, so a token never expires on its way to Graph.
	tokenMargin = 5 * time.Minute
	// renewRefusedAfter is how old a token must be for Graph refusing it to
	// send the email again with a new one, as package azure's clients do:
	// since then, an admin may have granted the permission.
	renewRefusedAfter = time.Minute
	// maxCachedTokens bounds the cache: replaced connections leave stale
	// tokens behind, so it starts afresh once it holds this many.
	maxCachedTokens = 100
	// maxErrorBody is how much of an error response Lookout reads.
	maxErrorBody = 8 << 10
)

func (g *Graph) client() *http.Client {
	c := g.HTTPClient
	if c == nil {
		c = azure.HTTPClient(graphTimeout)
	}
	// A redirect would take the email, and, within the host, the token with it.
	return azure.RefuseRedirects(c)
}

// Send implements Mailer. It retries only what Graph refused, which it didn't
// send, so no email goes out twice.
func (g *Graph) Send(ctx context.Context, conn Connection, msg Message) error {
	raw, err := Compose(conn, msg, time.Now())
	if err != nil {
		return Permanent(err)
	}
	// One deadline for the whole send, so a retry makes it no longer than it
	// could be without: a token request and a sendMail. A caller's ctx that
	// ends sooner ends all of it, the retry too.
	if timeout := g.client().Timeout; timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*timeout)
		defer cancel()
	}

	base := g.GraphBaseURL
	if base == "" {
		base = defaultGraphBaseURL
	}
	endpoint := strings.TrimRight(base, "/") + "/users/" + url.PathEscape(conn.Sender) + "/sendMail"
	body := base64.StdEncoding.EncodeToString(raw)
	for renewed := false; ; renewed = true {
		token, err := g.token(ctx, conn)
		if err != nil {
			return err
		}
		refused, err := g.sendMail(ctx, conn, endpoint, body, token)
		if !refused {
			return err
		}
		// Graph refused the token: revoked, or issued before an admin
		// granted Mail.Send, so it lacks the role. It's dropped however new
		// it is: a refused email is lost, so the next one gets a new token,
		// which carries the roles as they are now. But only an old one is
		// worth a new one at once: a new one carries the roles already.
		g.forget(conn, token)
		if renewed || time.Since(token.fetchedAt) <= renewRefusedAfter {
			return err
		}
	}
}

// sendMail makes one sendMail request, and reports whether Graph refused its
// token.
func (g *Graph) sendMail(ctx context.Context, conn Connection, endpoint, body string, token *graphToken) (refused bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return false, Permanent(fmt.Errorf("build the sendMail request: %w", err))
	}
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	res, err := g.client().Do(req)
	if err != nil {
		// What came of an answer may be the token.
		return false, fmt.Errorf("call Graph sendMail: %w", tokenerr.Cause(err))
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusAccepted || res.StatusCode == http.StatusOK {
		return false, nil
	}
	refused = res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden
	return refused, sendMailError(res, conn, token.AccessToken)
}

func (g *Graph) login() string {
	if g.LoginBaseURL == "" {
		return defaultLoginBaseURL
	}
	return g.LoginBaseURL
}

// tokenKey identifies conn's token in the cache: its authority, tenant,
// client ID and client secret, hashed, so the cache holds no client
// secret. A test of the client secret (CurrentSecretOnly) has a place of its
// own, so it never uses a token got with the previous one.
func (g *Graph) tokenKey(conn Connection) [32]byte {
	key := g.login() + "\x00" + conn.TenantID + "\x00" + conn.ClientID + "\x00" + conn.ClientSecret.Reveal()
	if conn.Fallback == nil || conn.CurrentSecretOnly {
		key += "\x00current"
	}
	return sha256.Sum256([]byte(key))
}

// place returns conn's place in the cache.
func (g *Graph) place(conn Connection) *cachedToken {
	key := g.tokenKey(conn)
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.tokens[key]
	if c == nil {
		if g.tokens == nil || len(g.tokens) >= maxCachedTokens {
			g.tokens = map[[32]byte]*cachedToken{}
		}
		c = &cachedToken{}
		g.tokens[key] = c
	}
	return c
}

// forget drops conn's cached token, if it's still token.
func (g *Graph) forget(conn Connection, token *graphToken) {
	c := g.place(conn)
	g.mu.Lock()
	defer g.mu.Unlock()
	if c.token == token {
		c.token = nil
	}
}

// token returns an app-only Graph token for conn's app registration: the
// cached one while it has more than tokenMargin left, otherwise a new one from
// Entra, which it caches. One without an expiry isn't used again: Lookout
// can't tell when to stop. A call waits, within ctx, for a token request
// that's under way, and shares what comes of it, unless that's only its caller
// giving up.
func (g *Graph) token(ctx context.Context, conn Connection) (*graphToken, error) {
	c := g.place(conn)
	for {
		g.mu.Lock()
		if c.token.usable() {
			defer g.mu.Unlock()
			return c.token, nil
		}
		r := c.asking
		if r == nil {
			r = &tokenRequest{done: make(chan struct{}), abandoned: true}
			c.asking = r
			g.mu.Unlock()
			return g.ask(ctx, conn, c, r)
		}
		g.mu.Unlock()
		select {
		case <-r.done:
			if !r.abandoned {
				return r.token, r.err
			}
		case <-ctx.Done():
			return nil, fmt.Errorf("get a Graph token from Entra: %w", ctx.Err())
		}
	}
}

// ask makes r, the token request of conn's place c.
func (g *Graph) ask(ctx context.Context, conn Connection, c *cachedToken, r *tokenRequest) (*graphToken, error) {
	defer func() {
		g.mu.Lock()
		c.asking = nil
		if r.token != nil {
			c.token = r.token
		}
		g.mu.Unlock()
		close(r.done)
	}()
	token, err := g.newToken(ctx, conn)
	if err != nil {
		r.err, r.abandoned = err, ctx.Err() != nil
		return nil, err
	}
	r.token, r.abandoned = &graphToken{IssuedToken: token, fetchedAt: time.Now()}, false
	return r.token, nil
}

// newToken asks Entra for an app-only Graph token for conn's app
// registration.
func (g *Graph) newToken(ctx context.Context, conn Connection) (*azure.IssuedToken, error) {
	r := azure.TokenRequest{
		Authority: g.login(), TenantID: conn.TenantID, ClientID: conn.ClientID, Scope: graphScope, Client: g.client(),
		Current: conn.ClientSecret, Fallback: conn.Fallback, Now: time.Now, Metrics: g.Metrics, Log: g.Log,
	}
	ask := r.Token
	if conn.CurrentSecretOnly {
		ask = r.Check
	}
	token, err := ask(ctx)
	if err == nil {
		return token, nil
	}
	// It's always one, and holds nothing of what Lookout sent or got but codes.
	var ce *azure.ConnectionError
	switch {
	case !errors.As(err, &ce) || ce.Status == 0:
		if ce != nil {
			err = ce.Err
		}
		return nil, fmt.Errorf("get a Graph token from Entra: %w", err)
	case ce.Problem == azure.ProblemSecretPropagating:
		// Entra will accept it, so it's not Permanent.
		return nil, fmt.Errorf("no token for client ID %s in tenant %s (%w): %s", conn.ClientID, conn.TenantID, ce.Err, ce.Problem.Advice())
	}
	wrapped := fmt.Errorf("the Entra token endpoint refused a token for client ID %s in tenant %s (%w): check the Mail connection's tenant ID, client ID and client secret, and that the client secret hasn't expired",
		conn.ClientID, conn.TenantID, ce.Err)
	if retryable(ce.Status) {
		return nil, wrapped
	}
	return nil, Permanent(wrapped)
}

// sendMailError explains a failed sendMail call, which carried token. It keeps
// the answer's code and the first line of its message, unless either may hold
// part of the token, which the answer may echo (tokenerr.SafeCodeFrom,
// tokenerr.SafeMessage).
func sendMailError(res *http.Response, conn Connection, token string) error {
	raw, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorBody))
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	detail := http.StatusText(res.StatusCode)
	if json.Unmarshal(raw, &body) == nil && body.Error.Code != "" {
		if code := tokenerr.SafeCodeFrom(body.Error.Code, token); code != "" {
			detail = code
		}
		if msg := tokenerr.SafeMessage(firstLine(body.Error.Message), tokenerr.MaxCause, token); msg != "" {
			detail += ": " + msg
		}
	}
	hint := "try again later"
	switch res.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		hint = "check that the app registration has Mail.Send and that Exchange RBAC for Applications scopes it to " + conn.Sender
	case http.StatusNotFound:
		hint = "check that the sender mailbox " + conn.Sender + " exists"
	case http.StatusBadRequest:
		hint = "check the sender mailbox and the recipient address"
	}
	err := fmt.Errorf("sendMail as %s answered HTTP %d (%s): %s", conn.Sender, res.StatusCode, detail, hint)
	if retryable(res.StatusCode) {
		return err
	}
	return Permanent(err)
}

// retryable reports whether an HTTP status might succeed on a retry.
func retryable(status int) bool {
	return status == http.StatusTooManyRequests || status == http.StatusRequestTimeout || status >= 500
}

// firstLine is s's first line. tokenerr.SafeMessage bounds it.
func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}
