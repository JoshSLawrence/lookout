package mail_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
	lmail "github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// canary stands in for a client secret; it must never appear in errors or
// logs.
const canary = "canary-6b1f0c2e-never-log-me"

var conn = lmail.Connection{
	TenantID:     "11111111-1111-4111-8111-111111111111",
	ClientID:     "22222222-2222-4222-8222-222222222222",
	ClientSecret: logging.Secret(canary),
	Sender:       "lookout@contoso.example",
}

var msg = lmail.Message{
	To:      "dana@fabrikam.example",
	Subject: "You're invited to Contoso — on Lookout\r\nBcc: evil@example.com",
	Text:    "Hello Dana,\nOpen https://lookout.contoso.example/account to accept.",
	HTML:    `<p>Hello Dana, <a href="https://lookout.contoso.example/account">accept</a>.</p>`,
}

// parts reads a composed message's headers and its text and HTML parts.
func parts(t *testing.T, raw []byte) (*mail.Message, map[string]string) {
	t.Helper()
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("not an RFC 5322 message: %v\n%s", err, raw)
	}
	mediaType, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatalf("Content-Type %q: %v", m.Header.Get("Content-Type"), err)
	}
	out := map[string]string{}
	r := multipart.NewReader(m.Body, params["boundary"])
	for {
		p, err := r.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(p) // NextPart decodes quoted-printable.
		if err != nil {
			t.Fatal(err)
		}
		ct, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		// Text lines end in CR LF on the wire.
		out[ct] = strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	return m, out
}

func TestCompose(t *testing.T) {
	raw, err := lmail.Compose(conn, msg, time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	m, body := parts(t, raw)
	if got := m.Header.Get("From"); got != `"Lookout" <lookout@contoso.example>` {
		t.Errorf("From = %q", got)
	}
	assertAutoReplyHeaders(t, m)
	if got := m.Header.Get("To"); got != "<dana@fabrikam.example>" {
		t.Errorf("To = %q", got)
	}
	if m.Header.Get("Bcc") != "" {
		t.Error("a CR LF in the subject added a header")
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	if err != nil || subject != "You're invited to Contoso — on Lookout Bcc: evil@example.com" {
		t.Errorf("Subject = %q, %v", subject, err)
	}
	if !strings.HasSuffix(m.Header.Get("Message-ID"), "@contoso.example>") {
		t.Errorf("Message-ID = %q", m.Header.Get("Message-ID"))
	}
	if body["text/plain"] != msg.Text || body["text/html"] != msg.HTML {
		t.Errorf("bodies = %q", body)
	}
}

func TestComposeUsesTheMessageID(t *testing.T) {
	withID := msg
	withID.ID = "delivery-0b6d5c1e-8f0e-4a39-9d0c-3f1f6a0c2b7d"
	var ids []string
	for range 2 {
		raw, err := lmail.Compose(conn, withID, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		m, _ := parts(t, raw)
		ids = append(ids, m.Header.Get("Message-ID"))
	}
	if ids[0] != "<"+withID.ID+"@contoso.example>" || ids[1] != ids[0] {
		t.Errorf("Message-IDs = %q, want the same one from the ID", ids)
	}
	withID.ID = "bad>id"
	if _, err := lmail.Compose(conn, withID, time.Now()); err == nil {
		t.Error("Compose accepted an ID that would break the Message-ID header")
	}
}

// assertAutoReplyHeaders checks m asks for no automatic replies.
func assertAutoReplyHeaders(t *testing.T, m *mail.Message) {
	t.Helper()
	if got := m.Header.Get("Auto-Submitted"); got != "auto-generated" {
		t.Errorf("Auto-Submitted = %q, want auto-generated", got)
	}
	if got := m.Header.Get("X-Auto-Response-Suppress"); got != "OOF, AutoReply" {
		t.Errorf("X-Auto-Response-Suppress = %q, want OOF, AutoReply", got)
	}
}

// mark stands in for the brand mark: a few bytes that aren't text, and
// enough of them to need more than one base64 line.
var mark = bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0x00, 0xff, 0x10}, 30)

var withMark = func() lmail.Message {
	m := msg
	m.Inline = []lmail.InlinePart{{ContentID: "lookout-mark", ContentType: "image/png", Filename: "lookout.png", Data: mark}}
	return m
}()

// inlinePart is an inline part as read back from a composed message.
type inlinePart struct {
	header textproto.MIMEHeader
	data   []byte
}

// relatedParts reads a composed multipart/related message: the text and
// HTML of its multipart/alternative first part, and its inline parts.
func relatedParts(t *testing.T, raw []byte) (*mail.Message, map[string]string, []inlinePart) {
	t.Helper()
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("not an RFC 5322 message: %v\n%s", err, raw)
	}
	mediaType, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/related" || params["type"] != "multipart/alternative" {
		t.Fatalf("Content-Type %q, want multipart/related of type multipart/alternative: %v", m.Header.Get("Content-Type"), err)
	}
	r := multipart.NewReader(m.Body, params["boundary"])
	first, err := r.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	altType, altParams, err := mime.ParseMediaType(first.Header.Get("Content-Type"))
	if err != nil || altType != "multipart/alternative" {
		t.Fatalf("the first part's Content-Type = %q, want multipart/alternative: %v", first.Header.Get("Content-Type"), err)
	}
	body := map[string]string{}
	var order []string
	alt := multipart.NewReader(first, altParams["boundary"])
	for {
		p, err := alt.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(p)
		if err != nil {
			t.Fatal(err)
		}
		ct, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		order = append(order, ct)
		body[ct] = strings.ReplaceAll(string(b), "\r\n", "\n")
	}
	if strings.Join(order, ",") != "text/plain,text/html" {
		t.Errorf("the alternative's parts = %v, want text then HTML", order)
	}
	var inline []inlinePart
	for {
		p, err := r.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		enc, err := io.ReadAll(p)
		if err != nil {
			t.Fatal(err)
		}
		if p.Header.Get("Content-Transfer-Encoding") != "base64" {
			t.Fatalf("inline part encoding = %q, want base64", p.Header.Get("Content-Transfer-Encoding"))
		}
		for line := range strings.SplitSeq(string(enc), "\r\n") {
			if len(line) > 76 {
				t.Errorf("a base64 line is %d characters long, over RFC 2045's 76", len(line))
			}
		}
		data, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(enc), "\r\n", ""))
		if err != nil {
			t.Fatalf("inline part isn't base64: %v", err)
		}
		inline = append(inline, inlinePart{p.Header, data})
	}
	return m, body, inline
}

// assertMark checks the inline parts are just the brand mark.
func assertMark(t *testing.T, inline []inlinePart) {
	t.Helper()
	if len(inline) != 1 {
		t.Fatalf("inline parts = %d, want 1", len(inline))
	}
	h := inline[0].header
	for name, want := range map[string]string{
		"Content-Type": "image/png",
		"Content-ID":   "<lookout-mark>",
	} {
		if got := h.Get(name); got != want {
			t.Errorf("inline part %s = %q, want %q", name, got, want)
		}
	}
	disposition, params, err := mime.ParseMediaType(h.Get("Content-Disposition"))
	if err != nil || disposition != "inline" || params["filename"] != "lookout.png" {
		t.Errorf("inline part Content-Disposition = %q, want inline, named lookout.png", h.Get("Content-Disposition"))
	}
	if !bytes.Equal(inline[0].data, mark) {
		t.Error("the inline part's data isn't the mark's")
	}
}

func TestComposeWithInlineParts(t *testing.T) {
	raw, err := lmail.Compose(conn, withMark, time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	m, body, inline := relatedParts(t, raw)
	if got := m.Header.Get("From"); got != `"Lookout" <lookout@contoso.example>` {
		t.Errorf("From = %q", got)
	}
	assertAutoReplyHeaders(t, m)
	if body["text/plain"] != msg.Text || body["text/html"] != msg.HTML {
		t.Errorf("bodies = %q", body)
	}
	assertMark(t, inline)
}

// boundaryRE matches a multipart boundary parameter.
var boundaryRE = regexp.MustCompile(`boundary="([^"]+)"`)

// normalizeBoundaries replaces each random multipart boundary in raw with
// a fixed one, so a composed message can be compared with a golden file.
func normalizeBoundaries(raw []byte) []byte {
	out := string(raw)
	for i, m := range boundaryRE.FindAllStringSubmatch(out, -1) {
		out = strings.ReplaceAll(out, m[1], fmt.Sprintf("BOUNDARY-%d", i+1))
	}
	return []byte(out)
}

var update = flag.Bool("update", false, "rewrite testdata from Compose")

// TestComposeGolden compares Compose's output, byte for byte but for its
// random boundaries, with testdata: without inline parts, the
// multipart/alternative message; with the mark, the multipart/related one.
// After changing Compose, run `go test ./internal/mail -update` and review
// the diff.
func TestComposeGolden(t *testing.T) {
	testdata, err := os.OpenRoot("testdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testdata.Close() })
	for name, m := range map[string]lmail.Message{"alternative.eml": msg, "related.eml": withMark} {
		t.Run(name, func(t *testing.T) {
			m.ID = "golden"
			raw, err := lmail.Compose(conn, m, time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC))
			if err != nil {
				t.Fatal(err)
			}
			got := normalizeBoundaries(raw)
			path := filepath.Join("testdata", name)
			if *update {
				if err := testdata.WriteFile(name, got, 0o600); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := testdata.ReadFile(name)
			if err != nil {
				t.Fatalf("%v: run `go test ./internal/mail -update` to write it", err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("Compose's output differs from %s: if the change is intended, run `go test ./internal/mail -update` and review the diff\ngot:\n%s", path, got)
			}
		})
	}
}

func TestComposeDisplayName(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"", `"Lookout" <lookout@contoso.example>`},
		{"  ", `"Lookout" <lookout@contoso.example>`},
		{"Lookout (Contoso)", `"Lookout (Contoso)" <lookout@contoso.example>`},
		{"Evil\r\nBcc: evil@example.com", `"Evil Bcc: evil@example.com" <lookout@contoso.example>`},
		{"Lookout — Contoso", `=?utf-8?q?Lookout_=E2=80=94_Contoso?= <lookout@contoso.example>`},
	} {
		c := conn
		c.DisplayName = tc.name
		raw, err := lmail.Compose(c, msg, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		m, _ := parts(t, raw)
		if got := m.Header.Get("From"); got != tc.want {
			t.Errorf("display name %q: From = %q, want %q", tc.name, got, tc.want)
		}
		if m.Header.Get("Bcc") != "" {
			t.Errorf("display name %q added a header", tc.name)
		}
	}
}

func TestComposeRejectsBadInlineParts(t *testing.T) {
	for _, in := range []lmail.InlinePart{
		{ContentID: "", ContentType: "image/png"},
		{ContentID: "mark>\r\nBcc: x@y.example", ContentType: "image/png"},
		{ContentID: "lookout-mark", ContentType: "png"},
		{ContentID: "lookout-mark", ContentType: "image/png\r\nBcc: x@y.example"},
		{ContentID: "lookout-mark", ContentType: "image/png", Filename: "mark\r\n.png"},
	} {
		m := msg
		m.Inline = []lmail.InlinePart{in}
		if _, err := lmail.Compose(conn, m, time.Now()); err == nil {
			t.Errorf("Compose accepted the inline part %+v", in)
		}
	}
}

// TestComposeListUnsubscribe: a Message with ListUnsubscribe gets one
// List-Unsubscribe header, the URI in angle brackets, and never a
// List-Unsubscribe-Post; one without gets neither.
func TestComposeListUnsubscribe(t *testing.T) {
	const uri = "mailto:lookout-admins@contoso.example?subject=Remove%20it-stakeholders%40contoso.example%20from%20the%20Payments%20Team%27s%20notifications"
	with := msg
	with.ListUnsubscribe = uri
	raw, err := lmail.Compose(conn, with, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	m, _ := parts(t, raw)
	if got := m.Header["List-Unsubscribe"]; len(got) != 1 || got[0] != "<"+uri+">" {
		t.Errorf("List-Unsubscribe = %q, want <%s>", got, uri)
	}
	if !bytes.Contains(raw, []byte("\r\nList-Unsubscribe: <"+uri+">\r\n")) {
		t.Error("List-Unsubscribe isn't one header line")
	}
	for _, m := range []lmail.Message{with, msg} {
		raw, err := lmail.Compose(conn, m, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte("List-Unsubscribe-Post")) {
			t.Error("Compose wrote List-Unsubscribe-Post: nothing unsubscribes in one click")
		}
	}
	raw, err = lmail.Compose(conn, msg, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("List-Unsubscribe")) {
		t.Error("a Message without ListUnsubscribe got the header")
	}
}

// TestComposeRejectsBadListUnsubscribe: a List-Unsubscribe that could add
// a header, or a second URI, or isn't a mailto:, is refused, never sent.
func TestComposeRejectsBadListUnsubscribe(t *testing.T) {
	for _, uri := range []string{
		"mailto:a@contoso.example\r\nBcc: evil@fabrikam.example",
		"mailto:a@contoso.example\nBcc: evil@fabrikam.example",
		"mailto:a@contoso.example\rBcc: evil@fabrikam.example",
		"mailto:a@contoso.example?subject=Remove me",
		"mailto:a@contoso.example>, <https://evil.example/unsubscribe",
		"mailto:a@contoso.example>,<https://evil.example/unsubscribe",
		"mailto:a@contoso.example,b@fabrikam.example",
		"mailto:a@contoso.example\x00",
		"mailto:a@contoso.example?subject=Café",
		"https://lookout.contoso.example/unsubscribe",
		"mailto:" + strings.Repeat("a", 1000) + "@contoso.example",
	} {
		m := msg
		m.ListUnsubscribe = uri
		if raw, err := lmail.Compose(conn, m, time.Now()); err == nil {
			t.Errorf("Compose accepted List-Unsubscribe %q:\n%s", uri, raw)
		}
	}
}

func TestComposeRejectsBadAddresses(t *testing.T) {
	for _, to := range []string{"", "not an address", "Dana <dana@fabrikam.example>", "a@b.example\r\nBcc: x@y.example", "a@b.example, c@d.example"} {
		if _, err := lmail.Compose(conn, lmail.Message{To: to}, time.Now()); err == nil {
			t.Errorf("Compose to %q succeeded", to)
		}
	}
}

// fakeEntraAndGraph serves a token endpoint and sendMail.
type fakeEntraAndGraph struct {
	t          *testing.T
	tokenCode  int
	sendCode   int
	sendBody   string
	sentMIME   []byte
	gotPath    string
	gotAuth    string
	tokenForms []string
	// expiresIn is the tokens' lifetime in seconds; 0 means an hour.
	expiresIn int
}

func (f *fakeEntraAndGraph) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token"):
		_ = r.ParseForm()
		f.tokenForms = append(f.tokenForms, r.URL.Path+"?"+r.Form.Encode())
		w.Header().Set("Content-Type", "application/json")
		if f.tokenCode != 0 {
			w.WriteHeader(f.tokenCode)
			_, _ = io.WriteString(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided.\r\nTrace ID: x"}`)
			return
		}
		expiresIn := f.expiresIn
		if expiresIn == 0 {
			expiresIn = 3600
		}
		_, _ = fmt.Fprintf(w, `{"access_token":"graph-access-token","token_type":"Bearer","expires_in":%d}`, expiresIn)
	case strings.HasSuffix(r.URL.Path, "/sendMail"):
		f.gotPath = r.URL.EscapedPath()
		f.gotAuth = r.Header.Get("Authorization")
		if ct := r.Header.Get("Content-Type"); ct != "text/plain" {
			f.t.Errorf("sendMail Content-Type = %q, want text/plain for MIME", ct)
		}
		raw, _ := io.ReadAll(r.Body)
		decoded, err := base64.StdEncoding.DecodeString(string(raw))
		if err != nil {
			f.t.Errorf("sendMail body isn't base64: %v", err)
		}
		f.sentMIME = decoded
		if f.sendCode != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(f.sendCode)
			_, _ = io.WriteString(w, f.sendBody)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	default:
		http.NotFound(w, r)
	}
}

func newGraph(t *testing.T, f *fakeEntraAndGraph) *lmail.Graph {
	f.t = t
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return &lmail.Graph{HTTPClient: srv.Client(), LoginBaseURL: srv.URL, GraphBaseURL: srv.URL + "/v1.0"}
}

func TestGraphSendsMIMEAsTheSender(t *testing.T) {
	f := &fakeEntraAndGraph{}
	g := newGraph(t, f)
	if err := g.Send(t.Context(), conn, msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(f.tokenForms) != 1 {
		t.Fatalf("token requests = %v", f.tokenForms)
	}
	form := f.tokenForms[0]
	for _, want := range []string{"/" + conn.TenantID + "/oauth2/v2.0/token", "grant_type=client_credentials", "client_id=" + conn.ClientID, "scope=https%3A%2F%2Fgraph.microsoft.com%2F.default"} {
		if !strings.Contains(form, want) {
			t.Errorf("token request %q lacks %q", form, want)
		}
	}
	if f.gotPath != "/v1.0/users/lookout@contoso.example/sendMail" {
		t.Errorf("sendMail path = %q", f.gotPath)
	}
	if f.gotAuth != "Bearer graph-access-token" {
		t.Errorf("Authorization = %q", f.gotAuth)
	}
	_, body := parts(t, f.sentMIME)
	if body["text/html"] != msg.HTML {
		t.Errorf("sent HTML = %q", body["text/html"])
	}
}

// TestGraphCachesTokens: a run of emails through one connection asks
// Entra for one token; a changed client secret, a token near its expiry
// and a token Graph refuses (401) or that lacks a role (403) each get a
// new one.
func TestGraphCachesTokens(t *testing.T) {
	f := &fakeEntraAndGraph{}
	g := newGraph(t, f)
	send := func(c lmail.Connection) {
		t.Helper()
		if err := g.Send(t.Context(), c, msg); err != nil {
			t.Fatalf("Send: %v", err)
		}
	}
	send(conn)
	send(conn)
	send(conn)
	if len(f.tokenForms) != 1 {
		t.Fatalf("three emails asked for %d tokens, want 1", len(f.tokenForms))
	}

	rotated := conn
	rotated.ClientSecret = logging.Secret(canary + "-rotated")
	send(rotated)
	if len(f.tokenForms) != 2 {
		t.Fatalf("a new client secret asked for %d tokens in all, want 2", len(f.tokenForms))
	}

	// Graph refuses the token: the next email gets a new one.
	f.sendCode, f.sendBody = http.StatusUnauthorized, `{"error":{"code":"InvalidAuthenticationToken","message":"Access token has expired."}}`
	if err := g.Send(t.Context(), conn, msg); err == nil {
		t.Fatal("Send succeeded")
	}
	f.sendCode, f.sendBody = 0, ""
	send(conn)
	if len(f.tokenForms) != 3 {
		t.Fatalf("after Graph refused a token, %d token requests in all, want 3", len(f.tokenForms))
	}

	// Graph forbids the send, as before an admin grants Mail.Send: once
	// they have, the next email gets a new token, with the role, rather
	// than reusing the one without it until it expires.
	f.sendCode, f.sendBody = http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied","message":"Access is denied."}}`
	if err := g.Send(t.Context(), conn, msg); err == nil {
		t.Fatal("Send succeeded")
	}
	f.sendCode, f.sendBody = 0, ""
	send(conn)
	if len(f.tokenForms) != 4 {
		t.Fatalf("after Graph forbade a send, %d token requests in all, want 4", len(f.tokenForms))
	}

	// A token with less than five minutes left isn't reused.
	short := &fakeEntraAndGraph{expiresIn: 240}
	gs := newGraph(t, short)
	for range 2 {
		if err := gs.Send(t.Context(), conn, msg); err != nil {
			t.Fatalf("Send: %v", err)
		}
	}
	if len(short.tokenForms) != 2 {
		t.Errorf("tokens about to expire were reused: %d token requests, want 2", len(short.tokenForms))
	}
}

// TestGraphSendsTheMarkAndHeaders: the base64 MIME body sendMail gets has
// the From display name, the auto-reply headers and the inline mark.
func TestGraphSendsTheMarkAndHeaders(t *testing.T) {
	f := &fakeEntraAndGraph{}
	if err := newGraph(t, f).Send(t.Context(), conn, withMark); err != nil {
		t.Fatalf("Send: %v", err)
	}
	m, body, inline := relatedParts(t, f.sentMIME)
	if got := m.Header.Get("From"); got != `"Lookout" <lookout@contoso.example>` {
		t.Errorf("From = %q", got)
	}
	assertAutoReplyHeaders(t, m)
	if body["text/html"] != msg.HTML {
		t.Errorf("sent HTML = %q", body["text/html"])
	}
	assertMark(t, inline)

	// List-Unsubscribe is in the MIME Graph gets, as the other headers are.
	// Whether Exchange keeps it is something only a real send shows
	// (docs/design/email.md §3.13).
	unsub := withMark
	unsub.ListUnsubscribe = "mailto:lookout-admins@contoso.example?subject=Remove"
	if err := newGraph(t, f).Send(t.Context(), conn, unsub); err != nil {
		t.Fatalf("Send: %v", err)
	}
	m, _, _ = relatedParts(t, f.sentMIME)
	if got := m.Header.Get("List-Unsubscribe"); got != "<"+unsub.ListUnsubscribe+">" {
		t.Errorf("List-Unsubscribe sent to Graph = %q", got)
	}
}

func TestGraphClassifiesFailures(t *testing.T) {
	for _, tc := range []struct {
		name      string
		f         fakeEntraAndGraph
		permanent bool
		want      string
	}{
		{"bad client secret", fakeEntraAndGraph{tokenCode: http.StatusUnauthorized}, true, "AADSTS7000215: Invalid client secret provided."},
		{"no Mail.Send", fakeEntraAndGraph{sendCode: http.StatusForbidden, sendBody: `{"error":{"code":"ErrorAccessDenied","message":"Access is denied."}}`}, true, "RBAC for Applications"},
		{"no such mailbox", fakeEntraAndGraph{sendCode: http.StatusNotFound, sendBody: `{"error":{"code":"ErrorInvalidUser","message":"The requested user is invalid."}}`}, true, "exists"},
		{"throttled", fakeEntraAndGraph{sendCode: http.StatusTooManyRequests, sendBody: `{}`}, false, "HTTP 429"},
		{"Graph down", fakeEntraAndGraph{sendCode: http.StatusServiceUnavailable, sendBody: `not json`}, false, "Service Unavailable"},
		{"Entra down", fakeEntraAndGraph{tokenCode: http.StatusInternalServerError}, false, "token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := newGraph(t, &tc.f).Send(t.Context(), conn, msg)
			if err == nil {
				t.Fatal("Send succeeded")
			}
			if lmail.IsPermanent(err) != tc.permanent {
				t.Errorf("IsPermanent = %v, want %v: %v", lmail.IsPermanent(err), tc.permanent, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q doesn't mention %q", err, tc.want)
			}
			if strings.Contains(err.Error(), canary) || strings.Contains(err.Error(), "Trace ID") {
				t.Errorf("error leaks the secret or more than its first line: %v", err)
			}
		})
	}
}

func TestConnectionNeverLogsItsSecret(t *testing.T) {
	var buf bytes.Buffer
	logging.New(&buf, slog.LevelDebug).Info("sending", "connection", conn, "conn_value", conn.ClientSecret)
	if strings.Contains(buf.String(), canary) {
		t.Fatalf("the client secret reached the log:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), conn.Sender) {
		t.Errorf("the connection logs nothing useful: %s", buf.String())
	}
}

// smtpSink is the least of an SMTP server: it accepts one message.
func smtpSink(t *testing.T) (string, <-chan string) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		tp := textproto.NewConn(c)
		reply := func(s string) { _ = tp.PrintfLine("%s", s) }
		reply("220 sink ESMTP")
		var envelope []string
		for {
			line, err := tp.ReadLine()
			if err != nil {
				return
			}
			switch cmd := strings.ToUpper(strings.SplitN(line, " ", 2)[0]); cmd {
			case "EHLO", "HELO":
				reply("250 sink")
			case "MAIL", "RCPT":
				envelope = append(envelope, line)
				reply("250 OK")
			case "DATA":
				reply("354 go ahead")
				data, err := tp.ReadDotBytes()
				if err != nil {
					return
				}
				got <- strings.Join(envelope, "\n") + "\n\n" + string(data)
				reply("250 queued")
			case "QUIT":
				reply("221 bye")
				return
			default:
				reply("502 not implemented")
			}
		}
	}()
	return ln.Addr().String(), got
}

func TestFakeRelaysOverSMTPAndRecords(t *testing.T) {
	addr, got := smtpSink(t)
	f := &lmail.Fake{SMTPAddr: addr}
	if err := f.Send(t.Context(), conn, withMark); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case data := <-got:
		for _, want := range []string{
			"MAIL FROM:<lookout@contoso.example>", "RCPT TO:<dana@fabrikam.example>",
			`From: "Lookout" <lookout@contoso.example>`, "Auto-Submitted: auto-generated",
			"Content-Type: multipart/related", "Content-ID: <lookout-mark>",
		} {
			if !strings.Contains(data, want) {
				t.Errorf("SMTP session lacks %q:\n%s", want, data)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the SMTP server got nothing")
	}
	sent := f.Sent()
	if len(sent) != 1 || sent[0].Message.To != msg.To {
		t.Fatalf("Sent = %+v", sent)
	}
	if in := sent[0].Message.Inline; len(in) != 1 || in[0].ContentID != "lookout-mark" {
		t.Errorf("Sent's inline parts = %+v, want the mark", in)
	}
	_, _, inline := relatedParts(t, sent[0].MIME)
	assertMark(t, inline)
}

func TestFakeCanBeMadeToFail(t *testing.T) {
	f := &lmail.Fake{}
	f.SetFail(func(lmail.Connection, lmail.Message) error { return lmail.Permanent(errors.New("refused")) })
	if err := f.Send(t.Context(), conn, msg); !lmail.IsPermanent(err) {
		t.Errorf("Send = %v, want the permanent failure", err)
	}
	if len(f.Sent()) != 0 {
		t.Error("a failed send was recorded")
	}
	if a := f.Attempted(); len(a) != 1 || a[0].Message.To != msg.To {
		t.Errorf("Attempted = %+v, want the failed send", a)
	}
}

func TestNewSelectsByMode(t *testing.T) {
	m, err := lmail.New(config.Config{Azure: config.AzureFake, FakeMailSMTPAddr: "mailpit:1025"}, nil, nil)
	if f, ok := m.(*lmail.Fake); err != nil || !ok || f.SMTPAddr != "mailpit:1025" {
		t.Errorf("fake mode: %T %v", m, err)
	}
	m, err = lmail.New(config.Config{Azure: config.AzureReal}, nil, nil)
	if _, ok := m.(*lmail.Graph); err != nil || !ok {
		t.Errorf("real mode: %T %v", m, err)
	}
}
