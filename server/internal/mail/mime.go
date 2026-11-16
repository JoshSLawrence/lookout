package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"
	"time"
)

var messageIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// ParseAddress checks that s is one bare email address, such as
// someone@contoso.example, with no display name, and returns it trimmed.
func ParseAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 254 || strings.ContainsAny(s, " \t\r\n<>") {
		return "", fmt.Errorf("%q isn't one email address: use the form someone@contoso.example", s)
	}
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s || addr.Name != "" {
		return "", fmt.Errorf("%q isn't one email address: use the form someone@contoso.example", s)
	}
	return s, nil
}

// Compose renders msg from sender as an RFC 5322 message with a
// multipart/alternative body: the plain-text part, then the HTML part.
// Both the SMTP relay and Graph's MIME sendMail send these bytes.
func Compose(sender string, msg Message, now time.Time) ([]byte, error) {
	from, err := ParseAddress(sender)
	if err != nil {
		return nil, fmt.Errorf("sender mailbox: %w", err)
	}
	to, err := ParseAddress(msg.To)
	if err != nil {
		return nil, fmt.Errorf("recipient: %w", err)
	}
	id := msg.ID
	if id == "" {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return nil, fmt.Errorf("generate a Message-ID: %w", err)
		}
		id = hex.EncodeToString(b)
	} else if !messageIDPattern.MatchString(id) {
		return nil, fmt.Errorf("message ID %q has characters a Message-ID can't hold", id)
	}
	domain := from[strings.LastIndexByte(from, '@')+1:]

	var buf bytes.Buffer
	body := multipart.NewWriter(&buf)
	// Subject text never contains CR or LF, so it can't add headers.
	subject := strings.Join(strings.Fields(msg.Subject), " ")
	for _, h := range [][2]string{
		{"From", (&mail.Address{Address: from}).String()},
		{"To", (&mail.Address{Address: to}).String()},
		{"Subject", mime.QEncoding.Encode("utf-8", subject)},
		{"Date", now.UTC().Format(time.RFC1123Z)},
		{"Message-ID", "<" + id + "@" + domain + ">"},
		{"MIME-Version", "1.0"},
		{"Content-Type", `multipart/alternative; boundary="` + body.Boundary() + `"`},
	} {
		fmt.Fprintf(&buf, "%s: %s\r\n", h[0], h[1])
	}
	buf.WriteString("\r\n")

	for _, part := range []struct{ contentType, content string }{
		{"text/plain; charset=utf-8", msg.Text},
		{"text/html; charset=utf-8", msg.HTML},
	} {
		w, err := body.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.contentType},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, fmt.Errorf("write MIME part: %w", err)
		}
		qp := quotedprintable.NewWriter(w)
		if _, err := qp.Write([]byte(part.content)); err != nil {
			return nil, fmt.Errorf("write MIME part: %w", err)
		}
		if err := qp.Close(); err != nil {
			return nil, fmt.Errorf("write MIME part: %w", err)
		}
	}
	if err := body.Close(); err != nil {
		return nil, fmt.Errorf("finish MIME message: %w", err)
	}
	return buf.Bytes(), nil
}
