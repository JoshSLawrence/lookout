package mail

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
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
type Graph struct {
	// HTTPClient makes every request. Nil means a client with a
	// 30-second timeout.
	HTTPClient *http.Client
	// LoginBaseURL is the Entra authority. Empty means
	// https://login.microsoftonline.com.
	LoginBaseURL string
	// GraphBaseURL is Graph's root. Empty means
	// https://graph.microsoft.com/v1.0.
	GraphBaseURL string
}

var _ Mailer = (*Graph)(nil)

const (
	defaultLoginBaseURL = "https://login.microsoftonline.com"
	defaultGraphBaseURL = "https://graph.microsoft.com/v1.0"
	graphScope          = "https://graph.microsoft.com/.default"
	graphTimeout        = 30 * time.Second
	// maxErrorBody is how much of an error response Lookout reads.
	maxErrorBody = 8 << 10
)

func (g *Graph) client() *http.Client {
	if g.HTTPClient != nil {
		return g.HTTPClient
	}
	return &http.Client{Timeout: graphTimeout}
}

// Send implements Mailer.
func (g *Graph) Send(ctx context.Context, conn Connection, msg Message) error {
	raw, err := Compose(conn, msg, time.Now())
	if err != nil {
		return Permanent(err)
	}
	token, err := g.token(ctx, conn)
	if err != nil {
		return err
	}

	base := g.GraphBaseURL
	if base == "" {
		base = defaultGraphBaseURL
	}
	endpoint := strings.TrimRight(base, "/") + "/users/" + url.PathEscape(conn.Sender) + "/sendMail"
	body := base64.StdEncoding.EncodeToString(raw)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return Permanent(fmt.Errorf("build the sendMail request: %w", err))
	}
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer "+token.AccessToken)
	res, err := g.client().Do(req)
	if err != nil {
		return fmt.Errorf("call Graph sendMail: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusAccepted || res.StatusCode == http.StatusOK {
		return nil
	}
	return sendMailError(res, conn)
}

// token gets an app-only Graph token for conn's app registration.
func (g *Graph) token(ctx context.Context, conn Connection) (*oauth2.Token, error) {
	login := g.LoginBaseURL
	if login == "" {
		login = defaultLoginBaseURL
	}
	cc := clientcredentials.Config{
		ClientID:     conn.ClientID,
		ClientSecret: conn.ClientSecret.Reveal(),
		TokenURL:     strings.TrimRight(login, "/") + "/" + url.PathEscape(conn.TenantID) + "/oauth2/v2.0/token",
		Scopes:       []string{graphScope},
		AuthStyle:    oauth2.AuthStyleInParams,
	}
	token, err := cc.Token(context.WithValue(ctx, oauth2.HTTPClient, g.client()))
	if err == nil {
		return token, nil
	}
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		detail := re.ErrorCode
		if re.ErrorDescription != "" {
			detail += ": " + firstLine(re.ErrorDescription)
		}
		wrapped := fmt.Errorf("the Entra token endpoint refused a token for client ID %s in tenant %s (%s): check the Mail connection's tenant ID, client ID and client secret, and that the client secret hasn't expired",
			conn.ClientID, conn.TenantID, detail)
		if re.Response != nil && retryable(re.Response.StatusCode) {
			return nil, wrapped
		}
		return nil, Permanent(wrapped)
	}
	return nil, fmt.Errorf("get a Graph token from Entra: %w", err)
}

// sendMailError explains a failed sendMail call.
func sendMailError(res *http.Response, conn Connection) error {
	raw, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorBody))
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	detail := http.StatusText(res.StatusCode)
	if json.Unmarshal(raw, &body) == nil && body.Error.Code != "" {
		detail = body.Error.Code + ": " + firstLine(body.Error.Message)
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

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}
