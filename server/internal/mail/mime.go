package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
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
	"unicode"
)

// idPattern is what a Message-ID's left part, or an inline part's
// Content-ID, may hold.
var idPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// listUnsubscribePattern is what Message.ListUnsubscribe may hold: one
// mailto: URI of printable ASCII, with no space, CR or LF, and no '<', '>'
// or ',', which would end it or start another, short enough that its
// header line stays within RFC 5322's 998 characters.
var listUnsubscribePattern = regexp.MustCompile(`^mailto:[!-+\--;=?-~]{3,950}$`)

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

// autoReplyHeaders mark every message as sent by a program, so mail
// servers and clients don't answer it with out-of-office or other
// automatic replies (RFC 3834; Exchange's X-Auto-Response-Suppress).
// Delivery reports still come back, so a bounce stays visible.
var autoReplyHeaders = [][2]string{
	{"Auto-Submitted", "auto-generated"},
	{"X-Auto-Response-Suppress", "OOF, AutoReply"},
}

// base64LineLength is how long each line of a base64 part is, under RFC
// 2045's limit of 76.
const base64LineLength = 76

// Compose renders msg from conn's sender mailbox, under conn's display
// name, as an RFC 5322 message. Its body is multipart/alternative, the
// plain-text part then the HTML part; with inline parts, that is the first
// part of a multipart/related body, and each inline part follows it. Both
// the SMTP relay and Graph's MIME sendMail send these bytes.
func Compose(conn Connection, msg Message, now time.Time) ([]byte, error) {
	from, err := ParseAddress(conn.Sender)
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
	} else if !idPattern.MatchString(id) {
		return nil, fmt.Errorf("message ID %q has characters a Message-ID can't hold", id)
	}
	domain := from[strings.LastIndexByte(from, '@')+1:]
	// Neither the display name nor the subject contains CR or LF, so
	// neither can add headers.
	name := strings.Join(strings.Fields(conn.DisplayName), " ")
	if name == "" {
		name = DefaultDisplayName
	}
	subject := strings.Join(strings.Fields(msg.Subject), " ")
	// Nor can List-Unsubscribe: it's refused unless it's one mailto: URI of
	// printable ASCII.
	if msg.ListUnsubscribe != "" && !listUnsubscribePattern.MatchString(msg.ListUnsubscribe) {
		return nil, fmt.Errorf("List-Unsubscribe %q isn't one percent-encoded mailto: URI, so it could add headers", msg.ListUnsubscribe)
	}

	contentType, body, err := composeBody(msg)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	headers := [][2]string{
		{"From", (&mail.Address{Name: name, Address: from}).String()},
		{"To", (&mail.Address{Address: to}).String()},
		{"Subject", mime.QEncoding.Encode("utf-8", subject)},
		{"Date", now.UTC().Format(time.RFC1123Z)},
		{"Message-ID", "<" + id + "@" + domain + ">"},
	}
	headers = append(headers, autoReplyHeaders...)
	if msg.ListUnsubscribe != "" {
		headers = append(headers, [2]string{"List-Unsubscribe", "<" + msg.ListUnsubscribe + ">"})
	}
	headers = append(headers, [][2]string{
		{"MIME-Version", "1.0"},
		{"Content-Type", contentType},
	}...)
	for _, h := range headers {
		fmt.Fprintf(&buf, "%s: %s\r\n", h[0], h[1])
	}
	buf.WriteString("\r\n")
	buf.Write(body)
	return buf.Bytes(), nil
}

// composeBody renders msg's body and returns its Content-Type: the
// multipart/alternative of its text and HTML, or, with inline parts, the
// multipart/related of that and them.
func composeBody(msg Message) (string, []byte, error) {
	var alt bytes.Buffer
	w := multipart.NewWriter(&alt)
	for _, part := range []struct{ contentType, content string }{
		{"text/plain; charset=utf-8", msg.Text},
		{"text/html; charset=utf-8", msg.HTML},
	} {
		pw, err := w.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.contentType},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return "", nil, fmt.Errorf("write MIME part: %w", err)
		}
		qp := quotedprintable.NewWriter(pw)
		if _, err := qp.Write([]byte(part.content)); err != nil {
			return "", nil, fmt.Errorf("write MIME part: %w", err)
		}
		if err := qp.Close(); err != nil {
			return "", nil, fmt.Errorf("write MIME part: %w", err)
		}
	}
	if err := w.Close(); err != nil {
		return "", nil, fmt.Errorf("finish MIME message: %w", err)
	}
	altType := `multipart/alternative; boundary="` + w.Boundary() + `"`
	if len(msg.Inline) == 0 {
		return altType, alt.Bytes(), nil
	}

	var related bytes.Buffer
	rw := multipart.NewWriter(&related)
	pw, err := rw.CreatePart(textproto.MIMEHeader{"Content-Type": {altType}})
	if err != nil {
		return "", nil, fmt.Errorf("write MIME part: %w", err)
	}
	if _, err := pw.Write(alt.Bytes()); err != nil {
		return "", nil, fmt.Errorf("write MIME part: %w", err)
	}
	for _, in := range msg.Inline {
		if err := writeInline(rw, in); err != nil {
			return "", nil, err
		}
	}
	if err := rw.Close(); err != nil {
		return "", nil, fmt.Errorf("finish MIME message: %w", err)
	}
	// RFC 2387: type names the root part's type, the first part's.
	return `multipart/related; boundary="` + rw.Boundary() + `"; type="multipart/alternative"`, related.Bytes(), nil
}

// writeInline writes one inline part, base64-encoded, to w.
func writeInline(w *multipart.Writer, in InlinePart) error {
	if !idPattern.MatchString(in.ContentID) {
		return fmt.Errorf("inline part Content-ID %q has characters a Content-ID can't hold: use letters, digits, '.', '-' or '_'", in.ContentID)
	}
	mediaType, params, err := mime.ParseMediaType(in.ContentType)
	if err != nil || !strings.Contains(mediaType, "/") {
		return fmt.Errorf("inline part %s has content type %q, which isn't a media type such as image/png", in.ContentID, in.ContentType)
	}
	filename := in.Filename
	if filename == "" {
		filename = in.ContentID
	}
	disposition := mime.FormatMediaType("inline", map[string]string{"filename": filename})
	if disposition == "" || strings.ContainsFunc(filename, unicode.IsControl) {
		return fmt.Errorf("inline part %s has a filename, %q, a Content-Disposition can't hold", in.ContentID, filename)
	}
	pw, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {mime.FormatMediaType(mediaType, params)},
		"Content-Transfer-Encoding": {"base64"},
		"Content-ID":                {"<" + in.ContentID + ">"},
		"Content-Disposition":       {disposition},
	})
	if err != nil {
		return fmt.Errorf("write MIME part: %w", err)
	}
	// The writer ends the part with CR LF before the next boundary, so the
	// last line has none of its own.
	encoded := base64.StdEncoding.EncodeToString(in.Data)
	lines := make([]string, 0, len(encoded)/base64LineLength+1)
	for len(encoded) > base64LineLength {
		lines = append(lines, encoded[:base64LineLength])
		encoded = encoded[base64LineLength:]
	}
	lines = append(lines, encoded)
	if _, err := pw.Write([]byte(strings.Join(lines, "\r\n"))); err != nil {
		return fmt.Errorf("write MIME part: %w", err)
	}
	return nil
}
