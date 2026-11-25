// Package mail sends notification email through an Organization's Mail
// connection (ADR-0003), and selects a real or fake Mailer from config.
//
// The real Mailer, Graph, signs in as the Mail connection's app
// registration with the client-credentials flow and calls Graph's
// sendMail as the sender mailbox. The fake one, Fake, keeps every message
// in memory for tests and, in fake mode and Compose, relays it over SMTP
// to Mailpit.
package mail

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

// Connection is what a Mailer needs from a Mail connection to send as its
// sender mailbox.
type Connection struct {
	TenantID     string
	ClientID     string
	ClientSecret logging.Secret
	// Fallback finds the client secret it had before its last self-rotation,
	// for token requests that Entra refuses ClientSecret for. Nil means those
	// just fail.
	Fallback *azure.Fallback
	// CurrentSecretOnly sends with a token got with ClientSecret, and never
	// with the previous one, to test that it works.
	CurrentSecretOnly bool
	// Sender is the shared mailbox's address.
	Sender string
	// DisplayName is the name on the From address, such as Lookout in
	// From: "Lookout" <lookout@contoso.example>. Empty means
	// DefaultDisplayName.
	DisplayName string
}

// DefaultDisplayName is the From address's name when a Connection sets
// none (docs/design/email.md §3.13).
const DefaultDisplayName = "Lookout"

// LogValue implements slog.LogValuer. The client secret is never logged.
func (c Connection) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("tenant_id", c.TenantID),
		slog.String("client_id", c.ClientID),
		slog.String("sender", c.Sender),
	)
}

// Message is one email to one recipient, with plain-text and HTML bodies.
type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
	// ID, if set, makes the Message-ID header <ID@sender domain>, so every
	// copy of one delivery has the same Message-ID and mail clients can
	// spot duplicates. It must be letters, digits, '.', '-' or '_'. Empty
	// means a random one.
	ID string
	// Inline are the files the HTML shows inline, such as the brand mark,
	// each referenced as cid:<ContentID>. With any, the body is
	// multipart/related; without, multipart/alternative.
	Inline []InlinePart
	// ListUnsubscribe, if set, is the List-Unsubscribe header's URI (RFC
	// 2369), without its angle brackets: a mailto: whose request a person
	// reads, such as mailto:lookout-admins@contoso.example?subject=Remove….
	// It must be printable ASCII, percent-encoded, with no '<', '>' or ',',
	// so it can't add a header or a second URI. There is never a
	// List-Unsubscribe-Post (RFC 8058): nothing unsubscribes in one click.
	ListUnsubscribe string
}

// InlinePart is a file sent with a Message for its HTML to show inline,
// such as an image the HTML references as <img src="cid:lookout-mark">.
type InlinePart struct {
	// ContentID is the part's Content-ID, without its angle brackets. It
	// must be letters, digits, '.', '-' or '_'.
	ContentID string
	// ContentType is the part's media type, such as image/png.
	ContentType string
	// Filename names the part in its Content-Disposition. Empty means the
	// ContentID.
	Filename string
	Data     []byte
}

// Mailer sends email through a Mail connection.
type Mailer interface {
	// Send sends msg as conn.Sender. An error that retrying won't fix,
	// such as a refused client secret or a missing permission, is
	// Permanent.
	Send(ctx context.Context, conn Connection, msg Message) error
}

type permanentError struct{ err error }

func (e permanentError) Error() string { return e.err.Error() }
func (e permanentError) Unwrap() error { return e.err }

// Permanent marks err as one that retrying won't fix.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err}
}

// IsPermanent reports whether err, or an error it wraps, was marked
// Permanent.
func IsPermanent(err error) bool {
	var p permanentError
	return errors.As(err, &p)
}

// New returns the Mailer that cfg selects. metrics, if set, counts falling back
// to a Mail connection's previous client secret, which log, if set, records
// too.
func New(cfg config.Config, metrics *azure.Metrics, log *slog.Logger) (Mailer, error) {
	switch cfg.Azure {
	case config.AzureFake:
		return &Fake{SMTPAddr: cfg.FakeMailSMTPAddr}, nil
	case config.AzureReal:
		return &Graph{Metrics: metrics, Log: log}, nil
	default:
		return nil, fmt.Errorf("unknown %s mode %q: set it to %q or %q", config.EnvAzure, cfg.Azure, config.AzureReal, config.AzureFake)
	}
}
