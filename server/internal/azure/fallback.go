package azure

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// FallbackFor is how long after a self-rotation switches a connection to a new
// client secret the previous one may be used instead, if Entra refuses the new
// one (ADR-0014). Entra has been seen to refuse a new one, at random, for a
// little over 8 minutes.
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

// SecretPropagatingError means Entra refused a client secret that a
// self-rotation switched to within FallbackFor, and Lookout got no token with
// the previous one either, if it tried. It may pass on its own.
type SecretPropagatingError struct {
	// Err is Entra's refusal of the current client secret.
	Err error
}

func (e *SecretPropagatingError) Error() string {
	return "the connection was switched to this client secret less than an hour ago: " + e.Err.Error()
}

func (e *SecretPropagatingError) Unwrap() error { return e.Err }

// FallbackLookupError means Entra refused the current client secret, and
// Lookout couldn't find out whether there's a previous one to try.
type FallbackLookupError struct{ Err error }

func (e *FallbackLookupError) Error() string {
	return "Entra refused the client secret, and looking for the previous one failed: " + e.Err.Error()
}

func (e *FallbackLookupError) Unwrap() error { return e.Err }

// SecretRefused reports whether err is Entra refusing a token request because
// the client secret isn't one of the app registration's, as far as the node
// that answered knows (AADSTS7000215). Expired is another refusal.
func SecretRefused(err error) bool {
	var ce *ConnectionError
	if errors.As(err, &ce) {
		return ce.TokenRequest && ce.Problem == ProblemInvalidSecret
	}
	var re *oauth2.RetrieveError
	return errors.As(err, &re) && aadstsCode(re) == "7000215"
}

// TokenRequest is a client-credentials token request that may fall back to the
// connection's previous client secret.
type TokenRequest struct {
	// Current is the connection's client secret.
	Current logging.Secret
	// Fallback finds its previous one. Nil means there's none.
	Fallback *Fallback
	// Ask asks Entra for a token with a client secret.
	Ask func(ctx context.Context, secret logging.Secret) (*oauth2.Token, error)
	// Now is the clock. Metrics and Log, if set, record falling back.
	Now     func() time.Time
	Metrics *Metrics
	Log     *slog.Logger
}

// IssuedToken is a token Entra issued.
type IssuedToken struct {
	*oauth2.Token
	// UseBefore is when to stop using it, if that's sooner than it expires, or
	// zero. It's set on a token got with the previous client secret.
	UseBefore time.Time
}

// Token asks with the current client secret and, if Entra refuses it
// (SecretRefused) and there's a previous one that may be used, once with that.
// It fails with the current one's failure, in a *SecretPropagatingError if a
// self-rotation switched to it within FallbackFor.
func (r TokenRequest) Token(ctx context.Context) (*IssuedToken, error) {
	tok, refusal := r.Ask(ctx, r.Current)
	if refusal == nil {
		return &IssuedToken{Token: tok}, nil
	}
	found := r.Now()
	prev, err := r.previous(ctx, refusal)
	if err != nil {
		return nil, err
	}
	if prev == nil {
		return nil, refusal
	}
	propagating := &SecretPropagatingError{Err: refusal}
	if prev.ClientSecret == "" || prev.ClientSecret == r.Current {
		return nil, propagating
	}
	tok, err = r.Ask(ctx, prev.ClientSecret)
	if err != nil {
		if ctx.Err() == nil {
			r.log().WarnContext(ctx, "Entra refused a connection's new client secret, and Lookout got no token with the previous one either",
				"connection", r.Fallback.Connection, "connection_id", r.Fallback.ID, "error", refusal, "previous_error", err)
		}
		return nil, propagating
	}
	r.Metrics.fellBack(r.Fallback.Connection)
	r.log().InfoContext(ctx, "Entra refused a connection's new client secret; got a token with the previous one",
		"connection", r.Fallback.Connection, "connection_id", r.Fallback.ID, "usable_for", prev.UsableFor.Round(time.Second).String(), "error", refusal)
	return &IssuedToken{Token: tok, UseBefore: found.Add(min(prev.UsableFor, FallbackTokenFor))}, nil
}

// Check asks with the current client secret only, so it proves that one works.
// It fails as Token does.
func (r TokenRequest) Check(ctx context.Context) (*IssuedToken, error) {
	tok, refusal := r.Ask(ctx, r.Current)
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
	return nil, &SecretPropagatingError{Err: refusal}
}

// previous is the previous client secret, if Entra's refusal is for want of
// the current one, and there's one that may be used. It has no ClientSecret if
// it can't be opened.
func (r TokenRequest) previous(ctx context.Context, refusal error) (*PreviousSecret, error) {
	if r.Fallback == nil || !SecretRefused(refusal) {
		return nil, nil
	}
	findCtx, cancel := context.WithTimeout(ctx, findTimeout)
	defer cancel()
	prev, err := r.Fallback.Find(findCtx)
	switch {
	case err != nil && prev == nil:
		return nil, &FallbackLookupError{Err: err}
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

// connectionToken is c's token request for scope at authority, for GraphClient
// and KeyVaultClient. It fails with a *ConnectionError, which never holds what
// Lookout sent.
type connectionToken struct {
	creds            Credentials
	authority, scope string
	client           *http.Client
	now              func() time.Time
	metrics          *Metrics
	log              *slog.Logger
	// ask, if set, asks instead: the fakes'.
	ask func(ctx context.Context, secret logging.Secret) (*oauth2.Token, error)
}

func (c connectionToken) request() TokenRequest {
	r := TokenRequest{Current: c.creds.ClientSecret, Fallback: c.creds.Fallback, Ask: c.ask, Now: c.now, Metrics: c.metrics, Log: c.log}
	if r.Ask == nil {
		r.Ask = c.askEntra
	}
	return r
}

func (c connectionToken) askEntra(ctx context.Context, secret logging.Secret) (*oauth2.Token, error) {
	cc := clientcredentials.Config{
		ClientID:     c.creds.ClientID.String(),
		ClientSecret: secret.Reveal(),
		TokenURL:     c.authority + "/" + url.PathEscape(c.creds.TenantID.String()) + "/oauth2/v2.0/token",
		Scopes:       []string{c.scope},
		AuthStyle:    oauth2.AuthStyleInParams,
	}
	tok, err := cc.Token(context.WithValue(ctx, oauth2.HTTPClient, c.client))
	return tok, tokenError(err)
}

// fetch is a tokenFetcher that may fall back to the previous client secret.
func (c connectionToken) fetch(ctx context.Context) (*IssuedToken, error) {
	tok, err := c.request().Token(ctx)
	return tok, fallbackError(err)
}

// check is a tokenFetcher that proves the current client secret works.
func (c connectionToken) check(ctx context.Context) (*IssuedToken, error) {
	tok, err := c.request().Check(ctx)
	return tok, fallbackError(err)
}

// fallbackError turns TokenRequest's failures into *ConnectionErrors.
func fallbackError(err error) error {
	var propagating *SecretPropagatingError
	var lookup *FallbackLookupError
	var refusal *ConnectionError
	switch {
	case errors.As(err, &propagating) && errors.As(err, &refusal):
		return &ConnectionError{Problem: ProblemSecretPropagating, Err: refusal.Err, Status: refusal.Status, Retryable: true, TokenRequest: true}
	case errors.As(err, &lookup):
		return &ConnectionError{Problem: ProblemFailed, Err: fmt.Errorf("token request: %w", lookup), TokenRequest: true}
	}
	return err
}
