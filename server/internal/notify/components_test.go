package notify

import (
	"errors"
	"fmt"
	htmltemplate "html/template"
	"io/fs"
	"os"
	"strings"
	"testing"
	texttemplate "text/template"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// componentGalleries name the component galleries in
// testdata/components/<name>.html.tmpl: an email per partial of
// components.html.tmpl, showing each of its variants. TestGolden keeps
// their HTML in testdata/golden/component_<name>.html, the design checks
// walk them like the samples, and `mise run email:samples` renders them
// for screenshots in light and dark.
var componentGalleries = []string{
	"eyebrow", "title", "lede", "h2", "section-heading", "note", "detail", "muted", "pill", "pill-row", "deftable", "item-table",
	"callout", "button", "preheader",
}

// galleryFS holds the galleries' templates.
var galleryFS = os.DirFS("testdata/components")

func galleryFile(name string) string { return "component_" + name + ".html" }

// galleryData is what every gallery shows: names that HTML must escape, a
// link, and times relative to sampleNow for expiry pills.
type galleryData struct {
	// HostileShort fits in a pill.
	Hostile, HostileShort, HostileMultiline, URL string
	In12Days, In7Days, In6Days                   time.Time
	In36Hours, In20Minutes, Ago                  time.Time

	// Absent is an optional value that isn't there, so its definition
	// table row is left out.
	Absent string

	// Bindings are Rotation bindings as DeletedInEntraData has them, for
	// bindingRows: one to split, one that doesn't, and a hostile one.
	Bindings []string
}

// hostileText has what HTML must escape.
const hostileText = `Payroll <script>alert("x")</script> & "Ledger" 'API'`

func newGalleryData() galleryData {
	return galleryData{
		Hostile:          hostileText,
		HostileShort:     `<b>R&D</b> "x"`,
		HostileMultiline: "First line <b>not bold</b>\n  Indented second line & more\n\nAfter a blank line.",
		URL:              sampleAppRegURL + "?tab=bindings&sort=next-expiry",
		In12Days:         at(12, 0),
		In7Days:          at(7, 0),
		In6Days:          at(6, 0),
		In36Hours:        at(1, 12),
		In20Minutes:      sampleNow.Add(20 * time.Minute),
		Ago:              at(0, -3),
		Bindings: []string{
			sampleSecretName + " in " + sampleVaultURI,
			"not-a-binding",
			"<b>x</b> in " + hostileText,
		},
	}
}

// galleryTemplates are the layout and components, with content, a
// template text that defines "content" and may define "preheader".
func galleryTemplates(t *testing.T, name, content string) *htmltemplate.Template {
	t.Helper()
	tmpl, err := htmltemplate.New(name).Funcs(htmlFuncs()).ParseFS(templateFS, htmlFiles...)
	if err != nil {
		t.Fatal(err)
	}
	if tmpl, err = tmpl.Parse(content); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return tmpl
}

// renderContent renders content in the frame, as render would, at
// sampleNow.
func renderContent(t *testing.T, name, content string, data any) (mail.Message, error) {
	t.Helper()
	subject := "Lookout components: " + name
	html, _, err := executeHTML(galleryTemplates(t, name, content), sampleNow, emailView{
		Subject: subject, To: sampleTo, OrganizationName: "Contoso", Data: data,
		Links: footerLinks(KindMailConnectionTest, ReasonNone, reasonView{}, buttonView{}, sampleContext),
	})
	return mail.Message{To: sampleTo, Subject: subject, HTML: html}, err
}

// renderGallery renders the component gallery name.
func renderGallery(t *testing.T, name string) mail.Message {
	t.Helper()
	src, err := fs.ReadFile(galleryFS, name+".html.tmpl")
	if err != nil {
		t.Fatalf("read the %s gallery: %v", name, err)
	}
	msg, err := renderContent(t, name, string(src), newGalleryData())
	if err != nil {
		t.Fatalf("render the %s gallery: %v", name, err)
	}
	return msg
}

// TestGalleriesCoverEveryComponent: each partial of components.html.tmpl
// has a gallery.
func TestGalleriesCoverEveryComponent(t *testing.T) {
	tmpl := galleryTemplates(t, "components", "")
	galleries := map[string]bool{}
	for _, g := range componentGalleries {
		galleries[g] = true
	}
	for _, tt := range tmpl.Templates() {
		name := tt.Name()
		// The files themselves, and the frame.
		if strings.HasSuffix(name, ".tmpl") || name == "components" || name == "layout" {
			continue
		}
		if name == "pill-td" {
			name = "pill"
		}
		if !galleries[name] {
			t.Errorf("the component %q has no gallery: add testdata/components/%s.html.tmpl and list it in componentGalleries", tt.Name(), name)
		}
	}
}

// TestComponentTones renders each tone's pill, as a <span> and a <td>, and
// callout, and checks each one's text and fill are the tone's tokens, in
// light (the inline values) and in dark (the generated rules), at the
// contrast docs/design/email.md's text pairs table states.
func TestComponentTones(t *testing.T) {
	stated := map[[2]string]textPair{}
	for _, p := range docPairs(t) {
		stated[[2]string{p.fg, p.bg}] = p
	}
	const content = `{{define "content"}}<p>Inline {{template "pill" (pill . "span pill")}}</p>` +
		`<table role="presentation"><tr>{{template "pill-td" (pill . "cell pill")}}</tr></table>` +
		`{{template "callout" (callout . "callout title" "callout body")}}{{end}}`
	for _, tone := range emailTones {
		t.Run(tone, func(t *testing.T) {
			msg, err := renderContent(t, "tone", content, tone)
			if err != nil {
				t.Fatal(err)
			}
			head, _, _ := strings.Cut(msg.HTML, "<body")
			dark := darkBlock(t, head)
			wantFg, wantBg := tone+"-soft-fg", tone+"-soft"
			bodyFg := wantFg
			if tone == "neutral" {
				// A neutral callout quotes a person, in fg.
				bodyFg = "fg"
			}
			want := map[string]string{"span pill": wantFg, "cell pill": wantFg, "callout title": wantFg, "callout body": bodyFg}
			for _, el := range walkBody(t, msg.HTML) {
				fg, ok := want[el.text]
				if !ok {
					continue
				}
				delete(want, el.text)
				if el.color != fg || el.background != wantBg {
					t.Errorf("%s is %s on %s, want %s on %s", el.text, el.color, el.background, fg, wantBg)
					continue
				}
				p, ok := stated[[2]string{fg, wantBg}]
				if !ok {
					t.Errorf("%s on %s isn't in email.md's text pairs table", fg, wantBg)
					continue
				}
				class := "lo-pill-" + tone
				if strings.HasPrefix(el.text, "callout") {
					class = "lo-callout-" + tone
				}
				darkFg, darkBg := dark[class][propColor], dark[class][propBackground]
				if fg == "fg" {
					darkFg = dark["lo-fg"][propColor]
				}
				for _, theme := range []struct{ name, fg, bg, stated string }{
					{"light", emailTokens[fg].Light, emailTokens[wantBg].Light, p.light},
					{"dark", darkFg, darkBg, p.dark},
				} {
					if got := fmt.Sprintf("%.2f:1", contrast(theme.fg, theme.bg)); got != theme.stated {
						t.Errorf("%s in %s: %s on %s is %s, but email.md states %s", el.text, theme.name, theme.fg, theme.bg, got, theme.stated)
					}
				}
			}
			for text := range want {
				t.Errorf("the render has no %q", text)
			}
		})
	}
}

// TestExpiryPill: an expiry pill says what the web app's describeExpiry
// does, in warning, or in danger once under 7 days by the days it shows.
func TestExpiryPill(t *testing.T) {
	for _, c := range []struct {
		in         time.Duration
		text, tone string
		days       int
	}{
		{30 * day, "Expires in 30 days", "warning", 30},
		{12 * day, "Expires in 12 days", "warning", 12},
		{7 * day, "Expires in 7 days", "warning", 7},
		// Rounds to 7 days, as the web does, so it isn't danger.
		{6*day + 13*time.Hour, "Expires in 7 days", "warning", 7},
		{6*day + 11*time.Hour, "Expires in 6 days", "danger", 6},
		{2 * day, "Expires in 2 days", "danger", 2},
		{36 * time.Hour, "Expires in 36 hours", "danger", 2},
		{time.Hour, "Expires in 1 hour", "danger", 0},
		{20 * time.Minute, "Expires in 1 hour", "danger", 0},
		{0, "Expired", "danger", 0},
		{-3 * day, "Expired", "danger", -3},
	} {
		p, err := expiryPill(sampleNow, sampleNow.Add(c.in))
		if err != nil {
			t.Fatal(err)
		}
		if p.Text != c.text || p.Tone != c.tone || p.Class != "lo-pill-"+c.tone {
			t.Errorf("expiryPill(now + %s) = %q %s (%s), want %q %s", c.in, p.Text, p.Tone, p.Class, c.text, c.tone)
		}
		if got := daysUntil(sampleNow, sampleNow.Add(c.in)); got != c.days {
			t.Errorf("daysUntil(now + %s) = %d, want %d", c.in, got, c.days)
		}
	}
}

// TestTemplatesReadRendersClock: the templates read render's clock, and a
// template executed without one fails rather than counting from year one.
func TestTemplatesReadRendersClock(t *testing.T) {
	const src = `{{daysUntil .}} {{(expiryPill .).Text}} {{expired .}} {{deadline .}}`
	tmpl := texttemplate.Must(texttemplate.New("clock").Funcs(textFuncs()).Parse(src))
	if err := tmpl.Execute(&strings.Builder{}, sampleNow); !errors.Is(err, errClockUnset) {
		t.Errorf("without a clock: %v, want errClockUnset", err)
	}
	got, err := executeText(tmpl, sampleNow, at(12, 0))
	if err != nil {
		t.Fatal(err)
	}
	if got != "12 Expires in 12 days false 28 Nov 2026" {
		t.Errorf("with render's clock: %q", got)
	}
	// A later clock, on the same templates, counts from itself.
	if got, err = executeText(tmpl, at(10, 0), at(12, 0)); err != nil || got != "2 Expires in 2 days false 28 Nov 2026" {
		t.Errorf("with a later clock: %q, %v", got, err)
	}
}

// TestComponentArguments: a partial's argument fails to build, and so the
// email to render, for a tone or row kind that doesn't exist, rather than
// rendering unstyled.
func TestComponentArguments(t *testing.T) {
	for _, c := range []struct {
		content, err string
	}{
		{`{{template "pill" (pill "red" "x")}}`, `pill tone "red" isn't one of info, success, warning, danger, neutral, accent`},
		{`{{template "callout" (callout "error" "x" "y")}}`, `callout tone "error" isn't one of`},
		{`{{template "callout" (callout "info" "x")}}`, `the callout "x" has no body`},
		{`{{template "callout" (callout "info" "x" "y" 3)}}`, `argument 2 of the callout "x" is int 3: pass text or (code …)`},
		{`{{template "callout" (callout "info" "x" (code ""))}}`, `the callout "x" has an empty code line`},
		{`{{template "deftable" (deftable "c" (row "Key ID" "code" "x"))}}`, `row kind "code" isn't one of text, mono, strong-with-sub`},
		{`{{template "deftable" (deftable "c" (row "Writes to" "strong-with-sub" "x"))}}`, `takes a value and one sub line`},
		{`{{template "deftable" (deftable "c" (row "Key ID" "mono" "x" "y"))}}`, `takes one value, not a sub line too`},
		{`{{template "deftable" (deftable "c")}}`, `the definition table "c" has no rows`},
		{`{{template "deftable" (deftable "c" (and "" (row "Hint" "mono" "")))}}`, `the definition table "c" has no rows`},
		{`{{template "deftable" (deftable "c" "Key ID")}}`, `argument 1 of the definition table "c" is string Key ID, not a row`},
		{`{{template "lede" (rich "a" 3)}}`, `argument 2 of rich is int 3: pass text, (strong …), (link …) or (rich …)`},
		{`{{template "lede" (pill "info" "x")}}`, `a paragraph is text or (rich …), not notify.pillView`},
		{`{{template "item-table" (itemTable "c")}}`, `the item table "c" has no rows`},
		{`{{template "item-table" (itemTable "c" "Rotated")}}`, `argument 1 of the item table "c" is string Rotated, not a row`},
		{`{{template "pill-row" (pills (pill "red" "x"))}}`, `pill tone "red" isn't one of`},
	} {
		_, err := renderContent(t, "arguments", `{{define "content"}}`+c.content+`{{end}}`, nil)
		if err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: error %v, want %q", c.content, err, c.err)
		}
	}
}

// TestComponentsEscape: every component prints its arguments escaped, and
// a link's URL through html/template's URL filter.
func TestComponentsEscape(t *testing.T) {
	escaped := htmltemplate.HTMLEscapeString(hostileText)
	for _, g := range componentGalleries {
		t.Run(g, func(t *testing.T) {
			h := renderGallery(t, g).HTML
			if strings.Contains(h, "<script>") || strings.Contains(h, "<b>") {
				t.Error("the gallery has a hostile value unescaped")
			}
			if !strings.Contains(h, escaped) {
				t.Errorf("the gallery doesn't show the hostile value escaped, %s", escaped)
			}
		})
	}
	msg, err := renderContent(t, "button", `{{define "content"}}{{template "button" (button "Open" .)}}{{end}}`, "javascript:alert(1)")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg.HTML, `href="javascript:`) || strings.Count(msg.HTML, `href="#ZgotmplZ"`) != 2 {
		t.Errorf("the button doesn't filter a javascript: URL in both its links:\n%s", msg.HTML)
	}
}

// TestPreheader: a kind's preheader leads the body, hidden and padded; a
// kind without one has no preheader <div>, so the preview shows its
// first lines.
func TestPreheader(t *testing.T) {
	with, err := renderContent(t, "with", `{{define "preheader"}}It arrived.{{end}}{{define "content"}}Body{{end}}`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(with.HTML, `mso-hide:all;font-size:1px;line-height:1px;">It arrived.`+string(preheaderFill)+`</div>`) {
		t.Errorf("no hidden, padded preheader:\n%s", with.HTML)
	}
	without, err := renderContent(t, "without", `{{define "content"}}Body{{end}}`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(without.HTML, string(preheaderFill)) || strings.Contains(without.HTML, `aria-hidden="true"`) {
		t.Errorf("a preheader <div> without a preheader:\n%s", without.HTML)
	}
}

// TestCalloutCodeLine: a callout's (code …) part is a line of its own in
// the mono stack, between the paragraphs around it, which keep the
// callout's body style; a command never wraps in proportional type.
func TestCalloutCodeLine(t *testing.T) {
	msg, err := renderContent(t, "code", `{{define "content"}}{{template "callout" (callout "warning" "What to do" "Delete it, for example:" (code "az ad app credential delete --id <x>") "Or ask.")}}{{end}}`, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `<p style="margin:0;white-space:pre-wrap;">Delete it, for example:</p>` +
		`<p style="margin:8px 0;font-family:'SF Mono',Menlo,Consolas,'Courier New',monospace;font-size:13px;line-height:20px;word-break:break-all;">az ad app credential delete --id &lt;x&gt;</p>` +
		`<p style="margin:0;white-space:pre-wrap;">Or ask.</p>`
	if !strings.Contains(msg.HTML, want) {
		t.Errorf("no code line between the paragraphs:\n%s", msg.HTML)
	}
	// Last, it keeps no margin under it, inside the callout's padding.
	last, err := renderContent(t, "code-last", `{{define "content"}}{{template "callout" (callout "neutral" "" "Run:" (code "az login"))}}{{end}}`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(last.HTML, `<p class="lo-fg" style="margin:8px 0 0;font-family:'SF Mono',Menlo,Consolas,'Courier New',monospace;font-size:13px;line-height:20px;word-break:break-all;color:`+lightHex("fg")+`;">az login</p>`) {
		t.Errorf("a last code line in a neutral callout:\n%s", last.HTML)
	}
}
