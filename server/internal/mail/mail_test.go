package mail_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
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
	raw, err := lmail.Compose(conn.Sender, msg, time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	m, body := parts(t, raw)
	if got := m.Header.Get("From"); got != "<lookout@contoso.example>" {
		t.Errorf("From = %q", got)
	}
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
		raw, err := lmail.Compose(conn.Sender, withID, time.Now())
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
	if _, err := lmail.Compose(conn.Sender, withID, time.Now()); err == nil {
		t.Error("Compose accepted an ID that would break the Message-ID header")
	}
}

func TestComposeRejectsBadAddresses(t *testing.T) {
	for _, to := range []string{"", "not an address", "Dana <dana@fabrikam.example>", "a@b.example\r\nBcc: x@y.example", "a@b.example, c@d.example"} {
		if _, err := lmail.Compose(conn.Sender, lmail.Message{To: to}, time.Now()); err == nil {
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
		_, _ = io.WriteString(w, `{"access_token":"graph-access-token","token_type":"Bearer","expires_in":3600}`)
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
	if err := f.Send(t.Context(), conn, msg); err != nil {
		t.Fatalf("Send: %v", err)
	}
	select {
	case data := <-got:
		for _, want := range []string{"MAIL FROM:<lookout@contoso.example>", "RCPT TO:<dana@fabrikam.example>", "Content-Type: multipart/alternative"} {
			if !strings.Contains(data, want) {
				t.Errorf("SMTP session lacks %q:\n%s", want, data)
			}
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the SMTP server got nothing")
	}
	if sent := f.Sent(); len(sent) != 1 || sent[0].Message.To != msg.To {
		t.Errorf("Sent = %+v", sent)
	}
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
	m, err := lmail.New(config.Config{Azure: config.AzureFake, FakeMailSMTPAddr: "mailpit:1025"})
	if f, ok := m.(*lmail.Fake); err != nil || !ok || f.SMTPAddr != "mailpit:1025" {
		t.Errorf("fake mode: %T %v", m, err)
	}
	m, err = lmail.New(config.Config{Azure: config.AzureReal})
	if _, ok := m.(*lmail.Graph); err != nil || !ok {
		t.Errorf("real mode: %T %v", m, err)
	}
}
