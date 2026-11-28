package notify

import (
	"bytes"
	"fmt"
	"html"
	"image/png"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// TestEmailFrame checks every sample's and component gallery's HTML has
// the frame docs/design/email.md §3.3–3.10 describes.
func TestEmailFrame(t *testing.T) {
	for _, e := range allEmails(t) {
		t.Run(e.name, func(t *testing.T) {
			msg := e.msg
			h := msg.HTML
			title := regexp.MustCompile(`<title>([^<]*)</title>`).FindStringSubmatch(h)
			if title == nil || html.UnescapeString(title[1]) != msg.Subject {
				t.Errorf("<title> = %q, want the subject %q", title, msg.Subject)
			}
			for _, want := range []string{
				`<html lang="en" dir="ltr"`,
				`<meta name="color-scheme" content="light dark">`,
				`<meta name="supported-color-schemes" content="light dark">`,
				`@media (max-width: 480px)`,
				`@media (prefers-color-scheme: dark)`,
				`[data-ogsc] .lo-fg {`,
				`[data-ogsb] .lo-bg {`,
				`<!--[if mso]><table role="presentation" width="600"`,
				`<div role="article" aria-roledescription="email" aria-label="`,
				`" lang="en" dir="ltr">`,
				"Lookout sent this to " + msg.To + " through ",
				"’s Mail connection",
				`<a class="lo-link" href="` + sampleBaseURL + `" style="color:` + lightHex("link") + `;text-decoration:underline;">Open Lookout</a>`,
			} {
				if !strings.Contains(h, want) {
					t.Errorf("the HTML doesn't have %q", want)
				}
			}
			// An extra address can't sign in, so it has no "Manage your
			// notifications" (footerLinks).
			manage := `<a class="lo-link" href="` + sampleBaseURL + e.manage + `" style="color:` + lightHex("link") + `;text-decoration:underline;">Manage your notifications</a>`
			if got := strings.Contains(h, manage); e.manage != "" && !got {
				t.Errorf("the HTML doesn't have %q", manage)
			} else if e.manage == "" && strings.Contains(h, "Manage your notifications") {
				t.Error("the HTML links an extra address to Manage your notifications")
			}
			label := regexp.MustCompile(`role="article"[^>]*aria-label="([^"]*)"`).FindStringSubmatch(h)
			if label == nil || html.UnescapeString(label[1]) != msg.Subject {
				t.Errorf("the article's label = %q, want the subject %q", label, msg.Subject)
			}
			if strings.Contains(h, `<div style="max-width`) {
				t.Error("the HTML has a max-width <div>, which Outlook for Windows ignores")
			}
			if strings.Contains(h, "ZgotmplZ") {
				t.Error("html/template rejected a value: ZgotmplZ in the HTML")
			}
		})
	}
}

// markBudget is how much the brand mark may add to an email's MIME
// message, base64 and part headers included (docs/design/email.md §3.4).
const markBudget = 6 << 10

// TestEveryEmailCarriesTheMark: each sample's HTML shows the mark once, as
// cid:lookout-mark with an empty alt, because the wordmark beside it says
// "Lookout", and render attaches it as the one inline
// part, which adds under markBudget to the message.
func TestEveryEmailCarriesTheMark(t *testing.T) {
	img := regexp.MustCompile(`<img [^>]*>`)
	for _, s := range samples() {
		t.Run(s.name, func(t *testing.T) {
			msg := renderSample(t, s)
			imgs := img.FindAllString(msg.HTML, -1)
			if len(imgs) != 1 || !strings.Contains(imgs[0], `src="cid:`+markContentID+`"`) || !strings.Contains(imgs[0], `alt=""`) {
				t.Errorf("images = %q, want one, cid:%s with alt=\"\"", imgs, markContentID)
			}
			if n := strings.Count(msg.HTML, "cid:"+markContentID); n != 1 {
				t.Errorf("the HTML references cid:%s %d times, want once", markContentID, n)
			}
			if len(msg.Inline) != 1 {
				t.Fatalf("inline parts = %d, want 1, the mark", len(msg.Inline))
			}
			if in := msg.Inline[0]; in.ContentID != markContentID || in.ContentType != "image/png" || !bytes.Equal(in.Data, markPNG) {
				t.Errorf("inline part = %s %s, %d bytes, want the mark", in.ContentID, in.ContentType, len(in.Data))
			}
			conn := mail.Connection{Sender: "lookout@contoso.example"}
			with, err := mail.Compose(conn, msg, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			msg.Inline = nil
			without, err := mail.Compose(conn, msg, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			if grew := len(with) - len(without); grew >= markBudget {
				t.Errorf("the mark adds %d bytes to the message, over its budget of %d: shrink templates/mark-56.png", grew, markBudget)
			}
		})
	}
}

// TestMarkIsTheIcon: the embedded mark is a 56 px square PNG, 2x its 28 px
// slot, as `mise run icons` renders it.
func TestMarkIsTheIcon(t *testing.T) {
	cfg, err := png.DecodeConfig(bytes.NewReader(markPNG))
	if err != nil {
		t.Fatalf("templates/mark-56.png isn't a PNG: %v: run `mise run icons`", err)
	}
	if cfg.Width != 56 || cfg.Height != 56 {
		t.Errorf("templates/mark-56.png is %dx%d, want 56x56: run `mise run icons`", cfg.Width, cfg.Height)
	}
}

// TestLayoutTablesArePresentation: every table the layout and the
// components draw is a layout table, but for the definition table and the
// item table, data tables with a caption.
func TestLayoutTablesArePresentation(t *testing.T) {
	tables := []string{string(msoOpen)}
	for _, path := range htmlFiles {
		src, err := fs.ReadFile(templateFS, path)
		if err != nil {
			t.Fatal(err)
		}
		tables = append(tables, regexp.MustCompile(`<table[^>]*>(?:\s*<caption)?`).FindAllString(string(src), -1)...)
	}
	data := 0
	for _, table := range tables {
		switch {
		case strings.Contains(table, `role="presentation"`):
		case strings.HasSuffix(table, "<caption"):
			data++
		default:
			t.Errorf("a layout table has no role=\"presentation\": %s", table)
		}
	}
	if data != 2 {
		t.Errorf("found %d data tables, want 2, the definition table and the item table", data)
	}
}

// TestFrameEscapes: the frame escapes the Organization name and subject
// wherever it shows them: <title>, the article's label, the header and the
// footer. The hostile_names golden file shows the result.
func TestFrameEscapes(t *testing.T) {
	i := slices.IndexFunc(samples(), func(s sample) bool { return s.name == "hostile_names" })
	if i < 0 {
		t.Fatal("no hostile_names sample")
	}
	h := renderSample(t, samples()[i]).HTML
	const escaped = "Contoso &lt;R&amp;D&gt; &#34;Labs&#34;"
	for _, want := range []string{
		"<title>Lookout test email for " + escaped + "</title>",
		`aria-label="Lookout test email for ` + escaped + `"`,
		`color:` + lightHex("fg-3") + `;">` + escaped + "</td>",
		"through " + escaped + "’s Mail connection because ",
	} {
		if !strings.Contains(h, want) {
			t.Errorf("the HTML doesn't have %q", want)
		}
	}
	for _, raw := range []string{hostileOrg, "<R&D>", `"Labs"`, "<Morgan>"} {
		if strings.Contains(h, raw) {
			t.Errorf("the HTML has %q unescaped", raw)
		}
	}
}

// TestFooterWithoutBaseURL: without LOOKOUT_PUBLIC_BASE_URL the footer
// still names the recipient, but has no links.
func TestFooterWithoutBaseURL(t *testing.T) {
	msg, err := render(KindMailConnectionTest, []byte(`{"organizationName":"Contoso","sentBy":"Alex Morgan"}`), sampleTo, Reason{}, sendContext{}, sampleNow)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg.HTML, "Lookout sent this to "+sampleTo) || strings.Contains(msg.HTML, "Manage your notifications") {
		t.Errorf("footer:\n%s", msg.HTML)
	}
}

// TestTemplateHexesAreTokens: the templates use no colour that isn't an
// email token's light value. The <style> block's dark values come from
// emailTokens, not from the templates.
func TestTemplateHexesAreTokens(t *testing.T) {
	err := fs.WalkDir(templateFS, "templates", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		src, err := fs.ReadFile(templateFS, path)
		if err != nil {
			return err
		}
		for _, hex := range hexes(string(src)) {
			if len(tokensWithLight(hex)) == 0 {
				t.Errorf("%s uses %s, which isn't an email token's light value: use one from tokens.go", path, hex)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// hexRE matches a hex colour, but not a numeric character reference such
// as &#847;.
var hexRE = regexp.MustCompile(`(?i)(?:^|[^&])(#[0-9a-f]{6}|#[0-9a-f]{3})\b`)

// hexes are the hex colours in s, lower case and six digits long.
func hexes(s string) []string {
	var out []string
	for _, m := range hexRE.FindAllStringSubmatch(s, -1) {
		out = append(out, normalizeHex(m[1]))
	}
	return out
}

func normalizeHex(h string) string {
	h = strings.ToLower(h)
	if len(h) == 4 {
		h = string([]byte{'#', h[1], h[1], h[2], h[2], h[3], h[3]})
	}
	return h
}

// tokensWithLight returns the names of the tokens whose light value is hex.
func tokensWithLight(hex string) []string {
	var names []string
	for name, tok := range emailTokens {
		if tok.Light == normalizeHex(hex) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// TestDarkModeCoversEveryColour: in every sample and component gallery,
// each element that sets a colour inline, as a style property or bgcolor,
// has an email class that
// sets the same property to the token with that light value, so the dark
// rules switch it. And every link sets its own colour, so no client's blue
// shows.
func TestDarkModeCoversEveryColour(t *testing.T) {
	for _, e := range allEmails(t) {
		t.Run(e.name, func(t *testing.T) {
			for _, el := range walkBody(t, e.msg.HTML) {
				if el.tag == "a" && el.color == "" {
					t.Errorf("a link has no colour of its own: %s", el.raw)
				}
			}
		})
	}
}

// TestColourDecl checks the colour checks themselves: a colour that isn't
// hex, which no token can match, fails, as does a hex colour in a property
// no email class switches.
func TestColourDecl(t *testing.T) {
	for _, c := range []struct {
		prop, value, property string
		hexes                 []string
		fails                 bool
	}{
		{"color", "#1C1917", propColor, []string{"#1c1917"}, false},
		{"color", "#fff", propColor, []string{"#ffffff"}, false},
		{"background-color", "#f7f5f2 !important", propBackground, []string{"#f7f5f2"}, false},
		{"border", "1px solid #e4e1dc", propBorder, []string{"#e4e1dc"}, false},
		{"border-left", "3px solid #e4e1dc", propBorder, []string{"#e4e1dc"}, false},
		{"border-radius", "14px", "", nil, false},
		{"border-collapse", "separate", "", nil, false},
		{"padding", "24px", "", nil, false},
		{"color", "white", "", nil, true},
		{"color", "inherit", "", nil, true},
		{"background", "rgb(0,0,0)", "", nil, true},
		{"background-color", "rgba(0, 0, 0, 0.5)", "", nil, true},
		{"border", "1px solid red", "", nil, true},
		{"border-top-color", "transparent", "", nil, true},
		{"outline", "1px solid #c2410c", "", nil, true},
	} {
		property, hs, err := colourDecl(c.prop, c.value)
		if (err != nil) != c.fails {
			t.Errorf("colourDecl(%s: %s) error = %v, want failure %t", c.prop, c.value, err, c.fails)
			continue
		}
		if property != c.property || !slices.Equal(hs, c.hexes) {
			t.Errorf("colourDecl(%s: %s) = %q, %v, want %q, %v", c.prop, c.value, property, hs, c.property, c.hexes)
		}
	}
	for value, ok := range map[string]bool{"#ea580c": true, "#EA580C": true, "#fff": true, "white": false, "rgb(0,0,0)": false, "#ea58": false} {
		if hexOnlyRE.MatchString(value) != ok {
			t.Errorf("bgcolor %q accepted = %t, want %t", value, !ok, ok)
		}
	}
}

// TestTextContrast: every text colour on every background in every sample
// and component gallery is a pair docs/design/email.md lists, and so passes
// TestEmailContrast's check of at least 4.5:1 in both themes.
func TestTextContrast(t *testing.T) {
	listed := map[[2]string]bool{}
	for _, p := range docPairs(t) {
		listed[[2]string{p.fg, p.bg}] = true
	}
	seen := map[[2]string]string{}
	for _, e := range allEmails(t) {
		for _, el := range walkBody(t, e.msg.HTML) {
			if el.text != "" {
				pair := [2]string{el.color, el.background}
				if _, ok := seen[pair]; !ok {
					seen[pair] = e.name + ": " + el.text
				}
			}
		}
	}
	// The wordmark, the header's Organization and the footer, the footer's
	// links, the body, detail lines, links in the card and the button at
	// least.
	if len(seen) < 7 {
		t.Fatalf("found only %d text pairs in the samples: %v", len(seen), seen)
	}
	for pair, where := range seen {
		if !listed[pair] {
			t.Errorf("text in %s on %s isn't a pair email.md lists, so its contrast isn't checked (%s): add it to the text pairs table",
				pair[0], pair[1], where)
		}
	}
}

// element is an element of a rendered email's body, or a run of text in
// one, with the colours it ends up with.
type element struct {
	tag, raw string
	// color and background are the tokens of its text colour and of the
	// background behind it, inherited if not its own.
	color, background string
	// text is the text, for a run of it.
	text string
}

var (
	tagRE   = regexp.MustCompile(`(?s)<!--.*?-->|<(/?)([a-zA-Z][a-zA-Z0-9]*)((?:[^>"]|"[^"]*")*)>`)
	attrRE  = regexp.MustCompile(`([a-zA-Z-]+)="([^"]*)"`)
	declRE  = regexp.MustCompile(`([a-zA-Z-]+)\s*:\s*([^;]+)`)
	voidTag = map[string]bool{"br": true, "img": true, "meta": true, "hr": true, "input": true, "link": true, "wbr": true}
)

// walkBody reads the <body> of a rendered email: each element and each run
// of visible text, with the tokens of the colours it ends up with. It
// fails the test for an inline colour that no class of the element sets
// to the same token, because the dark rules can't switch it.
func walkBody(t *testing.T, doc string) []element {
	t.Helper()
	start := strings.Index(doc, "<body")
	if start < 0 {
		t.Fatal("the HTML has no <body>")
	}
	dark := darkBlock(t, doc[:start])
	doc = doc[start:]

	type frame struct {
		tag, color, background string
		hidden                 bool
	}
	stack := []frame{{tag: "", color: "", background: ""}}
	var out []element
	last := 0
	text := func(s string) {
		top := stack[len(stack)-1]
		s = strings.TrimSpace(html.UnescapeString(s))
		if s == "" || top.hidden {
			return
		}
		if top.color == "" || top.background == "" {
			t.Errorf("text %q has no colour or background of its own or inherited", s)
		}
		out = append(out, element{tag: top.tag, color: top.color, background: top.background, text: s})
	}
	for _, m := range tagRE.FindAllStringSubmatchIndex(doc, -1) {
		text(doc[last:m[0]])
		last = m[1]
		raw := doc[m[0]:m[1]]
		if strings.HasPrefix(raw, "<!--") {
			continue
		}
		closing, tag, attrs := doc[m[2]:m[3]] == "/", strings.ToLower(doc[m[4]:m[5]]), doc[m[6]:m[7]]
		if closing {
			for i := len(stack) - 1; i > 0; i-- {
				if stack[i].tag == tag {
					stack = stack[:i]
					break
				}
			}
			continue
		}
		parent := stack[len(stack)-1]
		f := frame{tag: tag, color: parent.color, background: parent.background, hidden: parent.hidden}
		color, background := elementColours(t, dark, raw, attrs)
		if color != "" {
			f.color = color
		}
		if background != "" {
			f.background = background
		}
		if strings.Contains(attrs, "display:none") {
			f.hidden = true
		}
		out = append(out, element{tag: tag, raw: raw, color: color, background: f.background})
		if !voidTag[tag] {
			stack = append(stack, f)
		}
	}
	return out
}

// elementColours returns the tokens an element's own text colour and
// background are, if it sets them, and checks a class of its sets each
// colour property it uses inline to the same token.
func elementColours(t *testing.T, dark map[string]map[string]string, raw, attrs string) (color, background string) {
	t.Helper()
	var classes []string
	type use struct{ property, hex string }
	var uses []use
	for _, a := range attrRE.FindAllStringSubmatch(attrs, -1) {
		switch strings.ToLower(a[1]) {
		case "class":
			classes = strings.Fields(a[2])
		case "bgcolor":
			if !hexOnlyRE.MatchString(a[2]) {
				t.Errorf("%s sets bgcolor to %q: use a token's hex value, with the class that switches it", raw, a[2])
				continue
			}
			uses = append(uses, use{propBackground, normalizeHex(a[2])})
		case "style":
			for _, d := range declRE.FindAllStringSubmatch(html.UnescapeString(a[2]), -1) {
				prop := strings.ToLower(strings.TrimSpace(d[1]))
				property, hs, err := colourDecl(prop, d[2])
				if err != nil {
					t.Errorf("%s: %v", raw, err)
					continue
				}
				for _, hex := range hs {
					uses = append(uses, use{property, hex})
				}
			}
		}
	}
	for _, u := range uses {
		class, token := classToken(classes, u.property, u.hex)
		if token == "" {
			t.Errorf("%s sets %s to %s, but none of its classes %v sets %s to a token whose light value that is, so dark mode can't switch it: add the class from emailClasses",
				raw, u.property, u.hex, classes, u.property)
			continue
		}
		if got, want := dark[class][u.property], emailTokens[token].Dark; got != want {
			t.Errorf("%s: the dark <style> block sets .%s's %s to %q, want %s's dark value %s", raw, class, u.property, got, token, want)
		}
		switch u.property {
		case propColor:
			color = token
		case propBackground:
			background = token
		}
	}
	return color, background
}

var (
	hexOnlyRE = regexp.MustCompile(`(?i)^#(?:[0-9a-f]{3}|[0-9a-f]{6})$`)
	// nonColourWordRE matches the words a colour property's value may hold
	// besides a hex colour: lengths and border styles.
	nonColourWordRE = regexp.MustCompile(`(?i)^(?:0|\d*\.?\d+(?:px|em|rem|%)|none|solid|dashed|dotted|double|!important)$`)
)

// colourDecl reads a CSS declaration. For a property that takes a colour
// (color, background*, border* other than its radius, width, style,
// collapse and spacing), it returns the email class property it is and
// its hex colours, and an error for any other word in the value, such as
// white or rgb(0,0,0), which a test can't match to a token. For any other
// property it returns "" and an error if the value holds a hex colour.
func colourDecl(prop, value string) (property string, hexColours []string, err error) {
	switch {
	case prop == "color":
		property = propColor
	case strings.HasPrefix(prop, "background"):
		property = propBackground
	case strings.HasPrefix(prop, "border") && !strings.HasSuffix(prop, "-radius") && !strings.HasSuffix(prop, "-width") &&
		!strings.HasSuffix(prop, "-style") && prop != "border-collapse" && prop != "border-spacing":
		property = propBorder
	}
	if property == "" {
		if hs := hexes(" " + value); len(hs) > 0 {
			return "", nil, fmt.Errorf("%s sets a colour, %s, which no email class can switch", prop, hs[0])
		}
		return "", nil, nil
	}
	for _, word := range strings.Fields(value) {
		switch {
		case hexOnlyRE.MatchString(word):
			hexColours = append(hexColours, normalizeHex(word))
		case nonColourWordRE.MatchString(word):
		default:
			return "", nil, fmt.Errorf("%s: %s has %q, which isn't a hex colour: use a token's hex value, with the class that switches it", prop, strings.TrimSpace(value), word)
		}
	}
	return property, hexColours, nil
}

// classToken returns the class of classes that sets property to a token
// whose light value is hex, and the token.
func classToken(classes []string, property, hex string) (class, token string) {
	for _, name := range classes {
		for _, c := range emailClasses {
			if c.Name != name {
				continue
			}
			for _, d := range c.Decls {
				if d.Property == property && emailTokens[d.Token].Light == hex {
					return c.Name, d.Token
				}
			}
		}
	}
	return "", ""
}

var darkRuleRE = regexp.MustCompile(`\.([a-z0-9-]+)\s*\{([^}]*)\}`)

// darkBlock reads the prefers-color-scheme: dark block of a rendered
// email's <head>: each class's colour properties and their values.
func darkBlock(t *testing.T, head string) map[string]map[string]string {
	t.Helper()
	const opening = "@media (prefers-color-scheme: dark) {"
	i := strings.Index(head, opening)
	if i < 0 {
		t.Fatal("the HTML has no dark block")
	}
	block := head[i+len(opening):]
	// Its rules are one level deep, so it ends at the first "}" that
	// follows another "}" with only space between.
	end := regexp.MustCompile(`\}\s*\}`).FindStringIndex(block)
	if end == nil {
		t.Fatal("the dark block isn't closed")
	}
	rules := map[string]map[string]string{}
	for _, m := range darkRuleRE.FindAllStringSubmatch(block[:end[0]+1], -1) {
		decls := map[string]string{}
		for _, d := range declRE.FindAllStringSubmatch(m[2], -1) {
			decls[strings.TrimSpace(d[1])] = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(d[2]), "!important"))
		}
		rules[m[1]] = decls
	}
	return rules
}
