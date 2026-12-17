package azure

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	"github.com/JoshSLawrence/lookout-v3/server/internal/tokenerr"
)

// FallbackFor is how long after a self-rotation switches a connection to a new
// client secret the previous one may be used instead, if Entra refuses the new
// one (ADR-0014). Entra has been seen to refuse a new one, at random, for a
// little over 9 minutes after the switch.
const FallbackFor = time.Hour

// FallbackTokenFor is the longest a token got with the previous client secret
// is used. Then the current one is tried again, so Lookout converges on it
// within minutes of Entra accepting it everywhere, rather than when the token
// expires, and a client secret that never works is found out soon after the
// fallback ends.
const FallbackTokenFor = 5 * time.Minute

// findTimeout bounds how long looking for the previous client secret takes.
const findTimeout = 10 * time.Second

// The connections, as Fallback and lookout_connection_secret_fallbacks_total
// name them.
const (
	ConnectionEntra    = "entra"
	ConnectionMail     = "mail"
	ConnectionKeyVault = "key_vault"
)

// PreviousSecret is the client secret a connection had before its last
// self-rotation, while it may still be used.
type PreviousSecret struct {
	ClientSecret logging.Secret
	// UsableFor is how much longer it may be used.
	UsableFor time.Duration
}

// Fallback finds a connection's previous client secret, for a token request
// whose current one Entra refuses as invalid. It holds neither client secret:
// Find reads the previous one when it's needed, which is rarely, so nothing
// keeps it, and whether it may still be used is decided then.
type Fallback struct {
	// Connection is ConnectionEntra, ConnectionMail or ConnectionKeyVault.
	Connection string
	// ID says which one, in the log.
	ID string
	// Find returns the previous client secret, or nil if there's none that may
	// be used. It returns one with no ClientSecret, and an error, if there is
	// one but it can't be opened.
	Find func(ctx context.Context) (*PreviousSecret, error)
}

// secretRefused reports whether err is Entra refusing a token request because
// the client secret isn't one of the app registration's, as far as the node
// that answered knows (AADSTS7000215). Expired is another refusal.
func secretRefused(err *ConnectionError) bool {
	return err.TokenRequest && err.Problem == ProblemInvalidSecret
}

// TokenRequest is a client-credentials token request that may fall back to the
// connection's previous client secret. It's the only way Lookout asks Entra for
// a connection's token: what comes back of a failed one is a *ConnectionError
// (tokenError), which never holds what Lookout sent, or anything else the answer
// said, so nothing here can log that.
type TokenRequest struct {
	// Authority is the Entra authority, such as
	// https://login.microsoftonline.com, and TenantID and ClientID whose token
	// it is, for Scope.
	Authority, TenantID, ClientID, Scope string
	// Client makes the requests. No redirect is followed, whatever it would do.
	Client *http.Client
	// Current is the connection's client secret.
	Current logging.Secret
	// Fallback finds its previous one. Nil means there's none.
	Fallback *Fallback
	// Now is the clock. Metrics and Log, if set, record falling back.
	Now     func() time.Time
	Metrics *Metrics
	Log     *slog.Logger
	// fake, if set, answers instead of Entra.
	fake func(secret logging.Secret) (*oauth2.Token, error)
}

// ask asks Entra for a token with a client secret, and nothing else.
func (r TokenRequest) ask(ctx context.Context, secret logging.Secret) (*oauth2.Token, *ConnectionError) {
	if r.fake != nil {
		tok, err := r.fake(secret)
		return tok, tokenError(err)
	}
	cc := clientcredentials.Config{
		ClientID:     r.ClientID,
		ClientSecret: secret.Reveal(),
		TokenURL:     strings.TrimRight(r.Authority, "/") + "/" + url.PathEscape(r.TenantID) + "/oauth2/v2.0/token",
		Scopes:       []string{r.Scope},
		AuthStyle:    oauth2.AuthStyleInParams,
	}
	tok, err := cc.Token(context.WithValue(ctx, oauth2.HTTPClient, SecretClient(r.Client)))
	return tok, tokenError(err)
}

// SecretClient is a copy of c, or of a client with HTTPClient's transport and no
// timeout, for requests that send or receive a secret: it follows no redirect,
// and closes each request's connection once it's answered. Otherwise net/http
// writes what came past the end of the answer to the standard logger as it
// reads the idle connection, and that may be what was sent. Such requests are
// rare, so connecting anew for each costs little.
func SecretClient(c *http.Client) *http.Client {
	out := RefuseRedirects(c)
	out.Transport = closing{out.Transport}
	return out
}

// closing is a transport whose requests each close their connection.
type closing struct{ base http.RoundTripper }

func (t closing) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = transport
	}
	req = req.Clone(req.Context())
	req.Close = true
	return base.RoundTrip(req)
}

// RefuseRedirects is a copy of c, or of a zero client, that follows no
// redirect (tokenerr.RefuseRedirect).
func RefuseRedirects(c *http.Client) *http.Client {
	var out http.Client
	if c != nil {
		out = *c
	}
	out.CheckRedirect = tokenerr.RefuseRedirect
	return &out
}

// IssuedToken is a token Entra issued.
type IssuedToken struct {
	*oauth2.Token
	// UseBefore is when to stop using it, if that's sooner than it expires, or
	// zero. It's set on a token got with the previous client secret.
	UseBefore time.Time
}

// Token asks with the current client secret and, if Entra refuses it
// (secretRefused) and there's a previous one that may be used, once with that.
// It fails with a *ConnectionError: the current one's failure, or
// ProblemSecretPropagating if a self-rotation switched to it within FallbackFor.
func (r TokenRequest) Token(ctx context.Context) (*IssuedToken, error) {
	tok, refusal := r.ask(ctx, r.Current)
	if refusal == nil {
		return &IssuedToken{Token: tok}, nil
	}
	// Without its monotonic reading, which stops while the host is suspended.
	found := r.Now().Round(0)
	prev, err := r.previous(ctx, refusal)
	if err != nil {
		return nil, err
	}
	if prev == nil {
		return nil, refusal
	}
	if prev.ClientSecret == "" || prev.ClientSecret == r.Current {
		return nil, propagating(refusal)
	}
	tok, previousRefusal := r.ask(ctx, prev.ClientSecret)
	if previousRefusal != nil {
		if ctx.Err() == nil {
			r.log().WarnContext(ctx, "Entra refused a connection's new client secret, and Lookout got no token with the previous one either",
				"connection", r.Fallback.Connection, "connection_id", r.Fallback.ID, "error", refusal.Err, "previous_error", previousRefusal.Err)
		}
		return nil, propagating(refusal)
	}
	r.Metrics.fellBack(r.Fallback.Connection)
	r.log().InfoContext(ctx, "Entra refused a connection's new client secret; got a token with the previous one",
		"connection", r.Fallback.Connection, "connection_id", r.Fallback.ID, "usable_for", prev.UsableFor.Round(time.Second).String(), "error", refusal.Err)
	return &IssuedToken{Token: tok, UseBefore: found.Add(min(prev.UsableFor, FallbackTokenFor))}, nil
}

// Check asks with the current client secret only, so it proves that one works.
// It fails as Token does.
func (r TokenRequest) Check(ctx context.Context) (*IssuedToken, error) {
	tok, refusal := r.ask(ctx, r.Current)
	if refusal == nil {
		return &IssuedToken{Token: tok}, nil
	}
	prev, err := r.previous(ctx, refusal)
	if err != nil {
		return nil, err
	}
	if prev == nil {
		return nil, refusal
	}
	return nil, propagating(refusal)
}

// propagating is refusal, of a client secret that a self-rotation switched to
// within FallbackFor, with no token got with the previous one either, if Lookout
// tried. It may pass on its own.
func propagating(refusal *ConnectionError) *ConnectionError {
	return &ConnectionError{Problem: ProblemSecretPropagating, Err: refusal.Err, Status: refusal.Status, Retryable: true, TokenRequest: true}
}

// previous is the previous client secret, if Entra's refusal is for want of
// the current one, and there's one that may be used. It has no ClientSecret if
// it can't be opened.
func (r TokenRequest) previous(ctx context.Context, refusal *ConnectionError) (*PreviousSecret, error) {
	if r.Fallback == nil || !secretRefused(refusal) {
		return nil, nil
	}
	findCtx, cancel := context.WithTimeout(ctx, findTimeout)
	defer cancel()
	prev, err := r.Fallback.Find(findCtx)
	switch {
	case err != nil && prev == nil:
		// Nothing says it's wrong, or propagating: it's tried again.
		return nil, &ConnectionError{Problem: ProblemFailed, TokenRequest: true,
			Err: fmt.Errorf("token request: Entra refused the client secret, and looking for the previous one failed: %w", err)}
	case err != nil:
		r.log().ErrorContext(ctx, "couldn't open a connection's previous client secret, so can't fall back to it",
			"connection", r.Fallback.Connection, "connection_id", r.Fallback.ID, "error", err)
		return &PreviousSecret{}, nil
	}
	return prev, nil
}

func (r TokenRequest) log() *slog.Logger {
	if r.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return r.Log
}
