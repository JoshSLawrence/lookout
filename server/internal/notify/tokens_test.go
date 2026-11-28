package notify

import (
	"fmt"
	"io/fs"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The web app's tokens and the email design system, which emailTokens must
// match, in the repository, three levels above the package directory that
// tests run in.
const (
	webCSSPath  = "web/src/index.css"
	emailMDPath = "docs/design/email.md"
)

var repo = os.DirFS("../../..")

func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	b, err := fs.ReadFile(repo, path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// cssBlock returns the body of the first block in css that opens with a
// match of opening, braces matched.
func cssBlock(t *testing.T, css, opening string) string {
	t.Helper()
	loc := regexp.MustCompile(opening).FindStringIndex(css)
	if loc == nil {
		t.Fatalf("index.css has no block matching %s", opening)
	}
	open := strings.Index(css[loc[0]:], "{") + loc[0]
	depth := 0
	for i := open; i < len(css); i++ {
		switch css[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return css[open+1 : i]
			}
		}
	}
	t.Fatalf("index.css has an unclosed block at %s", opening)
	return ""
}

var customPropertyRE = regexp.MustCompile(`(--[\w-]+)\s*:\s*([^;]+);`)

func customProperties(body string) map[string]string {
	out := map[string]string{}
	for _, m := range customPropertyRE.FindAllStringSubmatch(body, -1) {
		out[m[1]] = strings.ToLower(strings.TrimSpace(m[2]))
	}
	return out
}

// lightHex is the light value of the email token name, the one templates
// inline, so a test names a colour by its token rather than by its value
// and doesn't change with the palette.
func lightHex(name string) string {
	tok, ok := emailTokens[name]
	if !ok {
		panic("no email token " + name)
	}
	return tok.Light
}

// TestEmailTokensMatchWeb: each email token is the web app's token of the
// same name, in the light block and in both dark blocks of index.css, the
// way web/src/tokens.test.ts reads them. Change a colour in index.css and
// this fails until tokens.go and email.md follow.
func TestEmailTokensMatchWeb(t *testing.T) {
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(readRepoFile(t, webCSSPath), "")
	light := customProperties(cssBlock(t, css, `(?m)^:root\s*\{`))
	media := cssBlock(t, css, `(?m)^@media \(prefers-color-scheme: dark\)\s*\{`)
	darkPreferred := customProperties(cssBlock(t, media, `:root:not\(\[data-theme="light"\]\)\s*\{`))
	darkChosen := customProperties(cssBlock(t, css, `(?m)^:root\[data-theme="dark"\]\s*\{`))
	if len(light) < 20 {
		t.Fatalf("read only %d tokens from the light block of index.css", len(light))
	}
	for name, tok := range emailTokens {
		web := "--" + name
		if alias, ok := emailTokenWebName[name]; ok {
			web = "--" + alias
		}
		if got := light[web]; got != tok.Light {
			t.Errorf("email token %s is %s in light, but index.css has %s: %q", name, tok.Light, web, got)
		}
		for block, dark := range map[string]map[string]string{"prefers-dark": darkPreferred, "data-theme=dark": darkChosen} {
			if got := dark[web]; got != tok.Dark {
				t.Errorf("email token %s is %s in dark, but index.css's %s block has %s: %q", name, tok.Dark, block, web, got)
			}
		}
	}
}

// emailMDSection returns the text of email.md under heading, up to the
// next heading of any level.
func emailMDSection(t *testing.T, heading string) string {
	t.Helper()
	md := readRepoFile(t, emailMDPath)
	start := strings.Index(md, "\n"+heading+"\n")
	if start < 0 {
		t.Fatalf("email.md has no %q section", heading)
	}
	rest := md[start+len(heading)+2:]
	if end := regexp.MustCompile(`\n#+ `).FindStringIndex(rest); end != nil {
		return rest[:end[0]]
	}
	return rest
}

var backtickRE = regexp.MustCompile("`([^`]+)`")

func backticked(cell string) []string {
	var out []string
	for _, m := range backtickRE.FindAllStringSubmatch(cell, -1) {
		out = append(out, m[1])
	}
	return out
}

// tableRows returns the cells of each row of the Markdown tables in
// section whose first cell starts with a backtick.
func tableRows(section string) [][]string {
	var rows [][]string
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		rows = append(rows, cells)
	}
	return rows
}

// TestEmailTokensMatchDoc: email.md's token table lists exactly
// emailTokens. A row can hold a pair, such as `danger-soft` / `-fg`, whose
// second name is a suffix of the first.
func TestEmailTokensMatchDoc(t *testing.T) {
	doc := map[string]emailToken{}
	for _, cells := range tableRows(emailMDSection(t, "### 3.1 Tokens: the email-safe subset, as inline hex")) {
		if len(cells) < 3 {
			t.Fatalf("can't read the token row %q", cells)
		}
		names, lights, darks := backticked(cells[0]), backticked(cells[1]), backticked(cells[2])
		if len(lights) != len(names) || len(darks) != len(names) {
			t.Errorf("the token row's names and values don't pair up: %q", cells)
			continue
		}
		for i, name := range names {
			if strings.HasPrefix(name, "-") {
				name = names[0] + name
			}
			doc[name] = emailToken{Light: lights[i], Dark: darks[i]}
		}
	}
	for name, tok := range emailTokens {
		if got, ok := doc[name]; !ok {
			t.Errorf("email.md §3.1 doesn't list the token %s", name)
		} else if got != tok {
			t.Errorf("email.md §3.1 lists %s as %+v, tokens.go as %+v", name, got, tok)
		}
	}
	for name := range doc {
		if _, ok := emailTokens[name]; !ok {
			t.Errorf("email.md §3.1 lists %s, which tokens.go doesn't have", name)
		}
	}
}

// textPair is a text colour on a background, from email.md's table of
// them, with the contrast ratios it states.
type textPair struct {
	fg, bg      string
	light, dark string
}

// docPairs reads email.md's text pairs table.
func docPairs(t *testing.T) []textPair {
	t.Helper()
	var pairs []textPair
	for _, cells := range tableRows(emailMDSection(t, "#### Text pairs")) {
		if len(cells) < 4 {
			t.Fatalf("can't read the text pair row %q", cells)
		}
		fg, bg := backticked(cells[0]), backticked(cells[1])
		if len(fg) != 1 || len(bg) != 1 {
			t.Fatalf("can't read the text pair row %q", cells)
		}
		pairs = append(pairs, textPair{fg: fg[0], bg: bg[0], light: strings.TrimSpace(cells[2]), dark: strings.TrimSpace(cells[3])})
	}
	if len(pairs) == 0 {
		t.Fatal("email.md lists no text pairs")
	}
	return pairs
}

// TestEmailContrast: every text pair email.md lists is at least 4.5:1, WCAG
// AA for normal text, in both themes, and email.md states its ratios
// right.
func TestEmailContrast(t *testing.T) {
	for _, p := range docPairs(t) {
		fg, okFG := emailTokens[p.fg]
		bg, okBG := emailTokens[p.bg]
		if !okFG || !okBG {
			t.Errorf("email.md's text pair %s on %s names a token tokens.go doesn't have", p.fg, p.bg)
			continue
		}
		for _, theme := range []struct {
			name, fg, bg, stated string
		}{{"light", fg.Light, bg.Light, p.light}, {"dark", fg.Dark, bg.Dark, p.dark}} {
			ratio := contrast(theme.fg, theme.bg)
			if ratio < 4.5 {
				t.Errorf("%s on %s is %.2f:1 in %s, under 4.5:1", p.fg, p.bg, ratio, theme.name)
			}
			if want := fmt.Sprintf("%.2f:1", ratio); theme.stated != want {
				t.Errorf("email.md says %s on %s is %s in %s; it's %s", p.fg, p.bg, theme.stated, theme.name, want)
			}
		}
	}
}

// contrast is the WCAG 2.x contrast ratio of two hex colours.
func contrast(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func luminance(hex string) float64 {
	var rgb [3]float64
	for i := range rgb {
		v, err := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		if err != nil {
			panic(err)
		}
		c := float64(v) / 255
		if c <= 0.04045 {
			rgb[i] = c / 12.92
		} else {
			rgb[i] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*rgb[0] + 0.7152*rgb[1] + 0.0722*rgb[2]
}

// TestContrastFormula checks contrast against known WCAG values.
func TestContrastFormula(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want float64
	}{{"#000000", "#ffffff", 21}, {"#ffffff", "#ffffff", 1}, {"#ffffff", "#c2410c", 5.18}} {
		if got := contrast(c.a, c.b); math.Abs(got-c.want) > 0.005 {
			t.Errorf("contrast(%s, %s) = %.3f, want %.2f", c.a, c.b, got, c.want)
		}
	}
}
