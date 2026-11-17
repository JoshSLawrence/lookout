package mail

import (
	"context"
	"fmt"
	"net"
	"net/smtp"
	"slices"
	"sync"
	"time"
)

// Fake is the Mailer in fake mode. It never calls Entra or Graph, and
// ignores the Mail connection's credentials. It records every message, and
// relays each one over SMTP to SMTPAddr, normally Mailpit, when that's set.
type Fake struct {
	// SMTPAddr is the host:port of an SMTP server with no authentication
	// or TLS, such as Mailpit. Empty means keep messages in memory only.
	SMTPAddr string
	// Fail, if set, is called before each send; a non-nil result fails it.
	// Tests use it to simulate Graph refusing or failing.
	Fail func(conn Connection, msg Message) error

	mu   sync.Mutex
	sent []Sent
	// attempted is every message Send was given, sent or not.
	attempted []Sent
}

// Sent is a message the Fake sent.
type Sent struct {
	Connection Connection
	// Message is what was sent, inline parts included.
	Message Message
	// MIME is the message as Compose rendered it, as it went to SMTPAddr.
	MIME []byte
}

var _ Mailer = (*Fake)(nil)

// Send implements Mailer.
func (f *Fake) Send(ctx context.Context, conn Connection, msg Message) error {
	f.mu.Lock()
	fail := f.Fail
	f.attempted = append(f.attempted, Sent{Connection: conn, Message: msg})
	f.mu.Unlock()
	if fail != nil {
		if err := fail(conn, msg); err != nil {
			return err
		}
	}
	raw, err := Compose(conn, msg, time.Now())
	if err != nil {
		return Permanent(err)
	}
	if f.SMTPAddr != "" {
		if err := relay(ctx, f.SMTPAddr, conn.Sender, msg.To, raw); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, Sent{Connection: conn, Message: msg, MIME: raw})
	return nil
}

// SetFail replaces Fail.
func (f *Fake) SetFail(fail func(conn Connection, msg Message) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Fail = fail
}

// Sent returns the messages sent so far, oldest first.
func (f *Fake) Sent() []Sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.sent)
}

// Attempted returns every message Send was given, oldest first, including
// those that failed, so tests can check what a failed send carried.
func (f *Fake) Attempted() []Sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.attempted)
}

const smtpTimeout = 30 * time.Second

// relay sends raw to one recipient through an SMTP server that needs no
// authentication, such as Mailpit.
func relay(ctx context.Context, addr, from, to string, raw []byte) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return Permanent(fmt.Errorf("the fake-mode SMTP address %q isn't host:port: %w", addr, err))
	}
	ctx, cancel := context.WithTimeout(ctx, smtpTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("connect to the fake-mode SMTP server %s: check that Mailpit is running: %w", addr, err)
	}
	defer func() { _ = conn.Close() }()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("talk to the fake-mode SMTP server %s: %w", addr, err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("SMTP MAIL FROM: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("SMTP RCPT TO: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		return fmt.Errorf("SMTP DATA: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("SMTP DATA: %w", err)
	}
	if err := c.Quit(); err != nil {
		return fmt.Errorf("SMTP QUIT: %w", err)
	}
	return nil
}
