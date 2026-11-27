package notify

import (
	"bytes"
	"encoding/json"
	"html"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	netmail "net/mail"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// textMaxWidth is the widest a text line may be, but for a line that's
// only a URL: wrapText wraps at textWidth, and only a word too long for
// a line goes past it.
const textMaxWidth = 78

var (
	// urlPattern is a URL, in text or in unescaped HTML.
	urlPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)
	// keyIDPattern is a key ID: a GUID.
	keyIDPattern = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	h1Pattern    = regexp.MustCompile(`(?s)<h1[^>]*>(.*?)</h1>`)
)

// flatText is text with its line breaks and runs of spaces as single
// spaces, so a test can find a phrase wrapText may have wrapped.
func flatText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// textTitle is a text part's title: the lines between the header and the
// title's underline, as one.
func textTitle(text string) string {
	_, rest, _ := strings.Cut(text, "\n\n")
	block, _, _ := strings.Cut(rest, "\n\n")
	lines := strings.Split(block, "\n")
	return strings.Join(lines[:len(lines)-1], " ")
}

// TestTextSaysWhatTheHTMLSays: for every sample, each URL and key ID the
// HTML has, in a link or in its text, the text part has too, unbroken.
func TestTextSaysWhatTheHTMLSays(t *testing.T) {
	for _, s := range samples() {
		t.Run(s.name, func(t *testing.T) {
			msg := renderSample(t, s)
			h := html.UnescapeString(msg.HTML)
			var want []string
			want = append(want, urlPattern.FindAllString(h, -1)...)
			want = append(want, keyIDPattern.FindAllString(h, -1)...)
			slices.Sort(want)
			for _, w := range slices.Compact(want) {
				if !strings.Contains(msg.Text, w) {
					t.Errorf("the HTML has %s, the text doesn't:\n%s", w, msg.Text)
				}
			}
		})
	}
}

// TestTextLinesFit: no line of any sample's text part is wider than
// textMaxWidth, unless it's only a URL, which mustn't be broken.
func TestTextLinesFit(t *testing.T) {
	for _, s := range samples() {
		t.Run(s.name, func(t *testing.T) {
			for i, line := range strings.Split(renderSample(t, s).Text, "\n") {
				if width(line) <= textMaxWidth || urlPattern.FindString(strings.TrimSpace(line)) == strings.TrimSpace(line) {
					continue
				}
				t.Errorf("line %d is %d columns, over %d: %q", i+1, width(line), textMaxWidth, line)
			}
		})
	}
}

// eyebrowPattern is an email's eyebrow: its pill's text, and its context,
// if any.
var eyebrowPattern = regexp.MustCompile(`(?s)style="margin:0 0 10px;border-collapse:separate;">\s*<tr>\s*<td valign="top">\s*<table[^>]*>\s*<tr>\s*<td class="lo-pill-[a-z]+"[^>]*>(.*?)</td>\s*</tr>\s*</table>\s*</td>(?:\s*<td valign="top" class="lo-fg3"[^>]*>([^<]*)</td>)?`)

// tagPattern is an HTML tag.
var tagPattern = regexp.MustCompile(`<[^>]+>`)

// TestTextFrame: every sample's text part has layout.txt.tmpl's frame:
// the header, the HTML's title underlined, the HTML's eyebrow under it,
// one labelled link at most per URL line, and the footer after the
// signature separator.
func TestTextFrame(t *testing.T) {
	for _, s := range samples() {
		t.Run(s.name, func(t *testing.T) {
			msg := renderSample(t, s)
			header, rest, _ := strings.Cut(msg.Text, "\n\n")
			if !strings.HasPrefix(header, "Lookout · ") {
				t.Errorf("the text starts %q, want the header", header)
			}
			titleBlock, _, _ := strings.Cut(rest, "\n\n")
			lines := strings.Split(titleBlock, "\n")
			if rule := lines[len(lines)-1]; strings.Trim(rule, "=") != "" || rule == "" {
				t.Errorf("the title isn't underlined with =: %q", titleBlock)
			}
			title := textTitle(msg.Text)
			h1 := h1Pattern.FindStringSubmatch(msg.HTML)
			if h1 == nil {
				t.Fatal("the HTML has no <h1>")
			}
			if want := strings.Join(strings.Fields(html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(h1[1], ""))), " "); title != want {
				t.Errorf("the text's title is %q, the HTML's %q", title, want)
			}
			// Under the title, the HTML's eyebrow: its pill's text, then
			// its context, on lines of its own; a digest's "As of" line
			// follows it.
			eb := eyebrowPattern.FindStringSubmatch(msg.HTML)
			if eb == nil {
				t.Fatal("the HTML has no eyebrow")
			}
			want := html.UnescapeString(tagPattern.ReplaceAllString(eb[1], ""))
			if eb[2] != "" {
				want += " · " + html.UnescapeString(eb[2])
			}
			_, afterTitle, _ := strings.Cut(rest, titleBlock+"\n\n")
			eyebrow, _, _ := strings.Cut(afterTitle, "\n\n")
			if w := wrapText(want); eyebrow != w && !strings.HasPrefix(eyebrow, w+"\n") {
				t.Errorf("the text's lines under the title are %q, want the eyebrow %q", eyebrow, w)
			}
			if strings.Count(msg.Text, "\n"+wrapText(want)+"\n") != 1 {
				t.Errorf("the text says its eyebrow more than once:\n%s", msg.Text)
			}
			_, footer, ok := strings.Cut(msg.Text, "\n\n-- \n")
			if !ok {
				t.Fatalf("the text has no \"-- \" signature separator:\n%s", msg.Text)
			}
			flat := strings.Join(strings.Fields(footer), " ")
			wants := []string{
				"Lookout sent this to " + msg.To + " through ",
				"’s Mail connection",
				"Open Lookout: " + sampleBaseURL,
			}
			if manage := ManageNotificationsPath(s.kind, sampleReason(s).Kind, sampleOrgSlug); manage != "" {
				wants = append(wants, "Manage your notifications: "+sampleBaseURL+manage)
			} else if strings.Contains(flat, "Manage your notifications") {
				t.Errorf("the footer links an extra address to Manage your notifications:\n%s", footer)
			}
			for _, want := range wants {
				if !strings.Contains(flat, want) {
					t.Errorf("the footer doesn't say %q:\n%s", want, footer)
				}
			}
			if strings.Contains(msg.Text, "\n\n\n") {
				t.Errorf("the text has two blank lines in a row:\n%s", msg.Text)
			}
		})
	}
}

// TestTextSurvivesMIME: each sample, composed as mail.Compose sends it,
// parses back, and its text part decodes from quoted-printable to the
// bytes render produced.
func TestTextSurvivesMIME(t *testing.T) {
	conn := mail.Connection{Sender: "lookout@contoso.example"}
	for _, s := range samples() {
		t.Run(s.name, func(t *testing.T) {
			msg := renderSample(t, s)
			raw, err := mail.Compose(conn, msg, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := findTextPart(t, raw)
			if !ok {
				t.Fatal("the message has no text/plain part")
			}
			// Text lines end in CR LF on the wire.
			if got = strings.ReplaceAll(got, "\r\n", "\n"); got != msg.Text {
				t.Errorf("the text part decodes to\n%q\nwant\n%q", got, msg.Text)
			}
		})
	}
}

// findTextPart finds a composed message's text/plain part, through any
// nesting of multiparts, and decodes it.
func findTextPart(t *testing.T, raw []byte) (string, bool) {
	t.Helper()
	m, err := netmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return walkParts(t, m.Header.Get("Content-Type"), m.Header.Get("Content-Transfer-Encoding"), m.Body)
}

func walkParts(t *testing.T, contentType, encoding string, body io.Reader) (string, bool) {
	t.Helper()
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(media, "multipart/") {
		r := multipart.NewReader(body, params["boundary"])
		for {
			p, err := r.NextRawPart()
			if err == io.EOF {
				return "", false
			}
			if err != nil {
				t.Fatal(err)
			}
			if s, ok := walkParts(t, p.Header.Get("Content-Type"), p.Header.Get("Content-Transfer-Encoding"), p); ok {
				return s, true
			}
		}
	}
	if media != "text/plain" {
		return "", false
	}
	if strings.EqualFold(encoding, "quoted-printable") {
		body = quotedprintable.NewReader(body)
	}
	b, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

func TestWrapText(t *testing.T) {
	long := "https://lookout.contoso.example/o/contoso/app-registrations/0b7c6d4e-2f1a-4c3b-9d8e-7f6a5b4c3d2e"
	for _, c := range []struct{ name, in, want string }{
		{"short", "Lookout keeps trying.", "Lookout keeps trying."},
		{"blank lines kept", "One.\n\nTwo.", "One.\n\nTwo."},
		{"trailing spaces dropped", "One.   ", "One."},
		{"wraps between words",
			"Lookout creates a new client secret, writes its value to the Key Vault secret, and marks this one superseded.",
			"Lookout creates a new client secret, writes its value to the Key Vault\nsecret, and marks this one superseded."},
		{"a long URL gets a line of its own", "Open it at " + long + " today.", "Open it at\n" + long + "\ntoday."},
		{"indent kept",
			"  Rotated into the Key Vault secret ledger-export in https://contoso-payments.vault.azure.net/. The new client secret has key ID 5f0c0000-0000-4000-8000-000000000001.",
			"  Rotated into the Key Vault secret ledger-export in\n  https://contoso-payments.vault.azure.net/. The new client secret has\n  key ID 5f0c0000-0000-4000-8000-000000000001."},
		{"list items hang",
			"  - payroll-client-secret in https://contoso-payments.vault.azure.net/ and payroll-reporting",
			"  - payroll-client-secret in https://contoso-payments.vault.azure.net/\n    and payroll-reporting"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := wrapText(c.in); got != c.want {
				t.Errorf("wrapText(%q) =\n%s\nwant\n%s", c.in, got, c.want)
			}
		})
	}
}

func TestTextDefList(t *testing.T) {
	key, _ := newRow("Key ID", rowMono, "5f0c0000-0000-4000-8000-000000000001")
	writes, _ := newRow("Writes to", rowStrongWithSub, "payroll-client-secret", "https://contoso-payments.vault.azure.net/")
	org, _ := newRow("Organization", rowText, "Contoso Pharmaceuticals Research and Development International Holdings")
	got, err := textDefList(key, "", writes, org)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(got, "\n") {
		if !strings.HasPrefix(line, preformatted) {
			t.Errorf("the line %q isn't marked preformatted, so the layout would wrap it again", line)
		}
	}
	got = strings.ReplaceAll(got, preformatted, "")
	want := "  Key ID        5f0c0000-0000-4000-8000-000000000001\n" +
		"  Writes to     payroll-client-secret\n" +
		"                https://contoso-payments.vault.azure.net/\n" +
		"  Organization  Contoso Pharmaceuticals Research and Development\n" +
		"                International Holdings"
	if got != want {
		t.Errorf("deflist =\n%s\nwant\n%s", got, want)
	}
	if _, err := textDefList("Key ID"); err == nil || !strings.Contains(err.Error(), "not a row") {
		t.Errorf("deflist with a string = %v, want an error", err)
	}
	if _, err := textDefList(""); err == nil || !strings.Contains(err.Error(), "has no rows") {
		t.Errorf("deflist of nothing = %v, want an error", err)
	}
}

func TestUnderline(t *testing.T) {
	if got := textH2("What happens next"); got != "What happens next\n-----------------" {
		t.Errorf("h2 = %q", got)
	}
	// It counts characters, not bytes.
	if got := underline("You’re in", "="); got != "You’re in\n=========" {
		t.Errorf("underline = %q", got)
	}
}

// TestLongDefinitionValueStaysBesideItsLabel: a value wider than its
// column, such as a 60-character Key Vault secret name, stays on its
// label's line rather than being wrapped again onto one of its own, and no
// preformatted mark reaches the email.
func TestLongDefinitionValueStaysBesideItsLabel(t *testing.T) {
	name := strings.Repeat("payroll-", 7) + "secr"
	if len(name) != 60 {
		t.Fatalf("the name is %d characters, want 60", len(name))
	}
	raw, err := json.Marshal(ManagedClientSecretData{
		OrganizationName: "Contoso", TeamName: "Payments", AppRegistrationName: "Payroll API",
		VaultURI: sampleVaultURI, KeyVaultSecretName: name, KeyID: sampleKeyID, DisplayName: "payroll-prod",
		ExpiresAt: expiry, AppRegistrationURL: sampleAppRegURL,
	})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := render(KindHeadsUp, raw, sampleTo, Reason{}, sampleContext, sampleNow)
	if err != nil {
		t.Fatal(err)
	}
	// The labels' column is "Client secret" wide, plus four spaces.
	pad := strings.Repeat(" ", 17)
	if want := "\n  Writes to      " + name + "\n" + pad + sampleVaultURI + "\n"; !strings.Contains(msg.Text, want) {
		t.Errorf("the text doesn't have %q:\n%s", want, msg.Text)
	}
	if strings.Contains(msg.Text, preformatted) {
		t.Errorf("a preformatted mark reached the text:\n%q", msg.Text)
	}
}
