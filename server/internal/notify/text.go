package notify

import (
	"bytes"
	"maps"
	"regexp"
	"strings"
	texttemplate "text/template"
	"time"
	"unicode/utf8"
)

// The plain-text part (docs/design/email.md §3.9). Each kind's
// <kind>.txt.tmpl defines "title", the HTML's title, and "body", written
// one line per paragraph. layout.txt.tmpl frames them: the header, the
// title underlined with "=", the body wrapped at textWidth, and the footer
// after a "-- " signature separator.

// textWidth is the column the text part wraps at. A word longer than a
// line, such as a URL, a key ID or a vault URI, is never broken: it gets a
// line of its own instead.
const textWidth = 72

// textView is what layout.txt.tmpl renders: the frame's facts, and the
// kind's title and body.
type textView struct {
	// Title is the kind's "title", on one line; Body is its "body".
	Title, Body string
	// Eyebrow is the HTML's eyebrow as a line of text, which the layout
	// prints under the title, or "" for an email without one, and
	// UnderEyebrow the kind's "under-eyebrow", if it has one: lines that
	// belong with it, such as when a digest was built.
	Eyebrow, UnderEyebrow string
	// To is the recipient's address, which the footer names, and Reason
	// why they got the email.
	To               string
	Reason           reasonView
	OrganizationName string
	// Links are the footer's links, in order, as the HTML's are
	// (footerLinks).
	Links []buttonView
}

// Sent is the footer's first sentence: who Lookout sent the email to,
// through which Mail connection, and why.
func (v textView) Sent() string {
	s := "Lookout sent this to " + v.To + " through " + v.OrganizationName + "’s Mail connection"
	if v.Reason.Because != "" {
		s += " " + v.Reason.Because
	}
	s += "."
	if v.Reason.Advice != "" {
		s += " " + v.Reason.Advice
	}
	return s
}

// textTemplateFuncs are the text part's funcs: textFuncs, the layout's,
// and the definition table's row funcs, which deflist takes.
func textTemplateFuncs() map[string]any {
	c := componentFuncs()
	m := map[string]any{
		"wrap":      wrapText,
		"underline": underline,
		"h2":        textH2,
		"deflist":   textDefList,
		// As the HTML templates make a definition table's rows, so the two
		// parts list the same facts.
		"row":             c["row"],
		"bindingRows":     c["bindingRows"],
		"nameRows":        c["nameRows"],
		"plural":          c["plural"],
		"withoutArticle":  c["withoutArticle"],
		"sentence":        c["sentence"],
		"elapsed":         c["elapsed"],
		"connectionFrame": c["connectionFrame"],
		"clause":          c["clause"],
		"onOff":           c["onOff"],
	}
	maps.Copy(m, textFuncs())
	return m
}

// blankLines is a run of blank lines, which the body keeps one of.
var blankLines = regexp.MustCompile(`\n{3,}`)

// executeTextEmail executes the "title" and "body" of a clone of t, bound
// to now, with the kind's data, then its "layout" around them.
func executeTextEmail(t *texttemplate.Template, now time.Time, view textView, data any) (string, error) {
	c, err := t.Clone()
	if err != nil {
		return "", err
	}
	c.Funcs(clockFuncs(now))
	var title, body, b bytes.Buffer
	if err := c.ExecuteTemplate(&title, "title", data); err != nil {
		return "", err
	}
	if err := c.ExecuteTemplate(&body, "body", data); err != nil {
		return "", err
	}
	if c.Lookup("under-eyebrow") != nil {
		var under bytes.Buffer
		if err := c.ExecuteTemplate(&under, "under-eyebrow", data); err != nil {
			return "", err
		}
		view.UnderEyebrow = strings.Trim(under.String(), "\n")
	}
	view.Title = strings.Join(strings.Fields(title.String()), " ")
	view.Body = blankLines.ReplaceAllString(strings.Trim(body.String(), "\n"), "\n\n")
	if err := c.ExecuteTemplate(&b, "layout", view); err != nil {
		return "", err
	}
	return b.String(), nil
}

// width is how many columns s takes: one per character.
func width(s string) int {
	return utf8.RuneCountInString(s)
}

// preformatted starts a line that textDefList has laid out already, which
// wrapText leaves as it is, but for dropping the mark. A definition row's
// value too long for its column, such as a 60-character Key Vault secret
// name, would otherwise be wrapped again, onto a line of its own, away
// from its label.
const preformatted = "\x1f"

// wrapText wraps each line of s at textWidth columns, between words. A
// wrapped line's continuation lines keep its indent, and a list item's
// ("- ") hang under its text. A word too long for a line is never broken,
// and a preformatted line is never wrapped.
func wrapText(s string) string {
	var out []string
	for line := range strings.SplitSeq(s, "\n") {
		if rest, ok := strings.CutPrefix(line, preformatted); ok {
			out = append(out, strings.TrimRight(rest, " \t"))
			continue
		}
		out = append(out, wrapLine(line, textWidth)...)
	}
	return strings.Join(out, "\n")
}

// wrapLine wraps one line at width columns, as wrapText does.
func wrapLine(line string, cols int) []string {
	line = strings.TrimRight(line, " \t")
	if width(line) <= cols {
		return []string{line}
	}
	rest := strings.TrimLeft(line, " ")
	indent := line[:len(line)-len(rest)]
	hang := indent
	if strings.HasPrefix(rest, "- ") {
		hang += "  "
	}
	words := strings.Fields(rest)
	var lines []string
	cur := indent + words[0]
	for _, w := range words[1:] {
		if width(cur)+1+width(w) > cols {
			lines = append(lines, cur)
			cur = hang + w
			continue
		}
		cur += " " + w
	}
	return append(lines, cur)
}

// underline wraps s, a title or a heading, and underlines it with ch as
// wide as its widest line.
func underline(s, ch string) string {
	lines := wrapLine(s, textWidth)
	w := 0
	for _, l := range lines {
		w = max(w, width(l))
	}
	return strings.Join(lines, "\n") + "\n" + strings.Repeat(ch, w)
}

// textH2 is a heading within the body, underlined with "-".
func textH2(s string) string {
	return underline(s, "-")
}

// textDefList is a definition table as text, made from the same arguments
// as deftable but its caption: each row's label in a column of its own,
// indented two spaces, and its value, and sub line, aligned beside it,
// wrapped to fit. Its lines are preformatted, so the layout's wrap leaves
// them be: a value too long for its column stays beside its label.
//
//	Key ID         5f0c0000-0000-4000-8000-000000000001
//	Writes to      payroll-client-secret
//	               https://contoso-payments.vault.azure.net/
func textDefList(args ...any) (string, error) {
	rows, err := defRows("the definition list", args)
	if err != nil {
		return "", err
	}
	labels := 0
	for _, r := range rows {
		labels = max(labels, width(r.Label))
	}
	col := 2 + labels + 2
	pad := strings.Repeat(" ", col)
	var b strings.Builder
	for i, r := range rows {
		if i > 0 {
			b.WriteByte('\n')
		}
		lines := wrapLine(r.Value, max(textWidth-col, 24))
		if r.Sub != "" {
			lines = append(lines, wrapLine(r.Sub, max(textWidth-col, 24))...)
		}
		for j, l := range lines {
			if j == 0 {
				b.WriteString(preformatted + "  " + r.Label + strings.Repeat(" ", col-2-width(r.Label)) + l)
				continue
			}
			b.WriteString("\n" + preformatted + pad + l)
		}
	}
	return b.String(), nil
}
