package notify

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The values templates/components.html.tmpl's partials take, and the funcs
// that make them. Each func checks its arguments, so a template that asks
// for a tone or a row kind that doesn't exist fails to render rather than
// sending an unstyled email.

// toneView is a tone's class and its light colours, which the partials
// inline; the class's dark rule switches them.
type toneView struct {
	Tone, Class string
	// Bg and Fg are the light values of the tone's "-soft" and "-soft-fg"
	// tokens.
	Bg, Fg string
}

func tone(component, name string) (toneView, error) {
	if !slices.Contains(emailTones, name) {
		return toneView{}, fmt.Errorf("%s tone %q isn't one of %s", component, name, strings.Join(emailTones, ", "))
	}
	return toneView{
		Tone:  name,
		Class: "lo-" + component + "-" + name,
		Bg:    emailTokens[name+"-soft"].Light,
		Fg:    emailTokens[name+"-soft-fg"].Light,
	}, nil
}

// pillView is a status pill: (pill "info" "Test email").
type pillView struct {
	toneView
	Text string
	// URL, if set, makes the text a link, underlined in the pill's own
	// colour, such as a digest's count linking to what it counts. Only
	// pill-td links it.
	URL string
}

func newPill(name, text string) (pillView, error) {
	t, err := tone("pill", name)
	return pillView{toneView: t, Text: text}, err
}

// eyebrowView is the line above a title: a pill and, after it, what the
// email is about, such as "Payments Team · Payroll API".
type eyebrowView struct {
	Pill    pillView
	Context string
}

func newEyebrow(p pillView, context string) eyebrowView {
	return eyebrowView{Pill: p, Context: context}
}

// line is the eyebrow as the text part says it, under its title: the
// pill's text, then the context, "Rotated · Payments Team · Payroll API".
func (e eyebrowView) line() string {
	if e.Context == "" {
		return e.Pill.Text
	}
	return e.Pill.Text + " · " + e.Context
}

// The kinds of definition table row.
const (
	// rowText is a value in body text.
	rowText = "text"
	// rowMono is an ID, such as a key ID, in monospace, broken anywhere
	// to fit.
	rowMono = "mono"
	// rowStrongWithSub is a value in bold over a monospace line, such as
	// a Key Vault secret's name over its vault URI.
	rowStrongWithSub = "strong-with-sub"
)

// defRow is a row of a definition table: (row "Key ID" "mono" .KeyID), or
// (row "Writes to" "strong-with-sub" .KeyVaultSecretName .VaultURI).
type defRow struct {
	Label, Kind, Value, Sub string
	// First and Last are set by deftable, for the table's inner padding.
	First, Last bool
}

func newRow(label, kind, value string, sub ...string) (defRow, error) {
	r := defRow{Label: label, Kind: kind, Value: value}
	switch kind {
	case rowText, rowMono:
		if len(sub) > 0 {
			return defRow{}, fmt.Errorf("the %s row %q takes one value, not a sub line too: use %s", kind, label, rowStrongWithSub)
		}
	case rowStrongWithSub:
		if len(sub) != 1 {
			return defRow{}, fmt.Errorf("the %s row %q takes a value and one sub line", kind, label)
		}
		r.Sub = sub[0]
	default:
		return defRow{}, fmt.Errorf("row kind %q isn't one of %s, %s, %s", kind, rowText, rowMono, rowStrongWithSub)
	}
	return r, nil
}

// defTable is a definition table: a caption, which only screen readers
// read, and its rows.
type defTable struct {
	Caption string
	Rows    []defRow
}

// newDefTable makes a definition table of rows. An argument may also be a
// list of rows, such as bindingRows makes. An argument that isn't a row is
// left out if it's empty, so that a template can pass an optional row as
// (and .Hint (row "Hint" "mono" .Hint)): and returns the empty .Hint,
// without making the row, when there's no hint.
func newDefTable(caption string, args ...any) (defTable, error) {
	rows, err := defRows(fmt.Sprintf("the definition table %q", caption), args)
	if err != nil {
		return defTable{}, err
	}
	rows[0].First, rows[len(rows)-1].Last = true, true
	return defTable{Caption: caption, Rows: rows}, nil
}

// defRows collects the rows of what, a definition table or a text
// definition list, from its arguments, as newDefTable describes.
func defRows(what string, args []any) ([]defRow, error) {
	var rows []defRow
	for i, a := range args {
		switch v := a.(type) {
		case defRow:
			rows = append(rows, v)
		case []defRow:
			rows = append(rows, v...)
		default:
			if a != nil && !reflect.ValueOf(a).IsZero() {
				return nil, fmt.Errorf("argument %d of %s is %T %v, not a row: make it with row", i+1, what, a, a)
			}
		}
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("%s has no rows", what)
	}
	return rows, nil
}

// bindingRows makes a definition table row, labelled label, for each
// Rotation binding in bindings, written "<Key Vault secret name> in <vault
// URI>" as DeletedInEntraData has them: the Key Vault secret's name in
// bold over its vault URI. A Key Vault secret's name can't hold a space,
// so a binding splits at its first " in "; one without is shown as it is.
func bindingRows(label string, bindings []string) []defRow {
	rows := make([]defRow, 0, len(bindings))
	for _, b := range bindings {
		if name, vault, ok := strings.Cut(b, " in "); ok {
			rows = append(rows, defRow{Label: label, Kind: rowStrongWithSub, Value: name, Sub: vault})
		} else {
			rows = append(rows, defRow{Label: label, Kind: rowText, Value: b})
		}
	}
	return rows
}

// calloutView is a callout: (callout "danger" "What to do" .Error). Title
// may be empty. Its body is one or more parts: text, which keeps its line
// breaks, or (code "az …"), a command on a line of its own in the mono
// stack, as (callout "warning" "What to do" "Delete it:" (code .Command)
// "Or ask an Organization admin.").
type calloutView struct {
	toneView
	Title string
	Parts []calloutPart
	// BodyClass and BodyText are the body's colour class and light value,
	// if not the tone's: fg, for a neutral callout, which quotes what a
	// person wrote.
	BodyClass, BodyText string
}

// calloutPart is a paragraph of a callout's body: Lines of text, or a Code
// line, with the Margin around it.
type calloutPart struct {
	Lines        []string
	Code, Margin string
}

// codeText is a callout's line in the mono stack: (code "az login").
type codeText string

func newCallout(name, title string, body ...any) (calloutView, error) {
	t, err := tone("callout", name)
	if err != nil {
		return calloutView{}, err
	}
	if len(body) == 0 {
		return calloutView{}, fmt.Errorf("the callout %q has no body", title)
	}
	c := calloutView{toneView: t, Title: title}
	for i, b := range body {
		switch b := b.(type) {
		case string:
			c.Parts = append(c.Parts, calloutPart{Lines: strings.Split(strings.ReplaceAll(b, "\r\n", "\n"), "\n")})
		case codeText:
			if b == "" {
				return calloutView{}, fmt.Errorf("the callout %q has an empty code line", title)
			}
			// It keeps no margin under it when it's last, inside the
			// callout's padding.
			margin := "8px 0"
			if i == len(body)-1 {
				margin = "8px 0 0"
			}
			c.Parts = append(c.Parts, calloutPart{Code: string(b), Margin: margin})
		default:
			return calloutView{}, fmt.Errorf("argument %d of the callout %q is %T %v: pass text or (code …)", i+1, title, b, b)
		}
	}
	if name == "neutral" {
		c.BodyClass, c.BodyText = "lo-fg", emailTokens["fg"].Light
	}
	return c, nil
}

// strongText is a part of a paragraph in bold: (strong .AppRegistrationName).
type strongText string

// linkText is a part of a paragraph that links: (link "See all 5 in
// Lookout" .ListURL). Without a URL it's plain text.
type linkText struct {
	Text, URL string
}

// textPart is one run of a paragraph's text: in bold, a link, or neither.
type textPart struct {
	Text   string
	Strong bool
	// URL, if set, makes the part a link.
	URL string
}

// richText is a paragraph whose parts may be bold, such as a lede that
// names an app registration and a date: (rich "Lookout will rotate "
// (strong .AppRegistrationName) "."). Each part is printed as text, so it
// is escaped.
type richText struct {
	Parts []textPart
}

// newRich joins its arguments into a paragraph: a string is plain text, a
// strong part bold, a link part a link, and another paragraph's parts are
// taken as they are, so
// that (or (and .RotatesAt (rich "on " (strong (date .RotatesAt)))) "soon")
// can be one of its arguments. Empty strings are left out.
func newRich(args ...any) (richText, error) {
	var r richText
	for i, a := range args {
		switch v := a.(type) {
		case string:
			if v != "" {
				r.Parts = append(r.Parts, textPart{Text: v})
			}
		case strongText:
			r.Parts = append(r.Parts, textPart{Text: string(v), Strong: true})
		case linkText:
			r.Parts = append(r.Parts, textPart{Text: v.Text, URL: v.URL})
		case richText:
			r.Parts = append(r.Parts, v.Parts...)
		default:
			return richText{}, fmt.Errorf("argument %d of rich is %T %v: pass text, (strong …), (link …) or (rich …)", i+1, a, a)
		}
	}
	return r, nil
}

// textParts are what the paragraph partials print: a plain string's one
// part, or a rich paragraph's parts.
func textParts(v any) ([]textPart, error) {
	switch v := v.(type) {
	case string:
		return []textPart{{Text: v}}, nil
	case richText:
		return v.Parts, nil
	default:
		return nil, fmt.Errorf("a paragraph is text or (rich …), not %T", v)
	}
}

// componentFuncs make the partials' arguments.
func componentFuncs() map[string]any {
	return map[string]any{
		"pill":     newPill,
		"eyebrow":  newEyebrow,
		"row":      newRow,
		"deftable": newDefTable,
		"callout":  newCallout,
		"code":     func(s string) codeText { return codeText(s) },
		"rich":     newRich,
		"strong":   func(s string) strongText { return strongText(s) },
		"link":     func(text, url string) linkText { return linkText{Text: text, URL: url} },
		"parts":    textParts,
		// The digest list's: a section heading with an aside, a row of
		// pills, and a table of items.
		"sectionHeading": newSectionHeading,
		"pills":          func(p ...pillView) []pillView { return p },
		"item":           newItem,
		"danger":         dangerItem,
		"itemTable":      newItemTable,
		// bindingRows is a definition table row per Rotation binding:
		// (deftable "c" (bindingRows "Rotation binding" .Bindings)).
		"bindingRows": bindingRows,
		// nameRows is a definition table row per name, then one that counts
		// those not named: (nameRows "App registration" .AppRegistrations
		// .More).
		"nameRows": nameRows,
		// plural counts: (plural .Failures "attempt") is "1 attempt", or
		// "3 attempts".
		"plural": plural,
		// withoutArticle drops a connection name's leading "the ", for a
		// table row: "the Mail connection" is "Mail connection". An eyebrow
		// frames a connection with ConnectionData.Context instead.
		"withoutArticle": func(s string) string { return strings.TrimPrefix(s, "the ") },
		// sentence starts a sentence with a connection's name, or a vault's:
		// "The Mail connection".
		"sentence": func(s string) string {
			if rest, ok := strings.CutPrefix(s, "the "); ok {
				return "The " + rest
			}
			return s
		},
		// connectionFrame is a connection's name as an eyebrow frames it,
		// for a vault's Connection row: "the Key Vault connection Vault
		// writer" is "Key Vault connection · Vault writer".
		"connectionFrame": func(s string) string { return ConnectionData{Connection: s}.Context() },
		// clause is a sentence as a table row's value, without its full
		// stop: "Lookout couldn’t reach the vault".
		"clause": func(s string) string { return strings.TrimSuffix(s, ".") },
		// elapsed is how long something took, roughly: "about an hour".
		"elapsed": elapsed,
	}
}

// elapsed is roughly how long it was from since until until.
func elapsed(since, until time.Time) string {
	d := until.Sub(since)
	switch {
	case d < time.Minute:
		return "less than a minute"
	case d < 50*time.Minute:
		return plural(int(math.Round(d.Minutes())), "minute")
	case d < 90*time.Minute:
		return "about an hour"
	case d < 36*time.Hour:
		return "about " + plural(int(math.Round(d.Hours())), "hour")
	}
	return plural(int(math.Round(float64(d)/float64(day))), "day")
}

// clockFuncs are the funcs that read render's clock, now. parse declares
// them with errClockUnset; render binds them to its now on a clone of the
// kind's templates.
func clockFuncs(now time.Time) map[string]any {
	set := !now.IsZero()
	return map[string]any{
		// daysUntil is how many days from now t is, rounded to the
		// nearest day as the web app does; negative once t has passed.
		"daysUntil": func(t time.Time) (int, error) {
			if !set {
				return 0, errClockUnset
			}
			return daysUntil(now, t), nil
		},
		// expired is whether t has passed, as expiryPill counts it.
		"expired": func(t time.Time) (bool, error) {
			if !set {
				return false, errClockUnset
			}
			return !t.After(now), nil
		},
		// deadline is t to fix something before: its day, or with the time
		// too if that's today, when the day alone is no deadline.
		"deadline": func(t time.Time) (string, error) {
			if !set {
				return "", errClockUnset
			}
			if formatDay(t) == formatDay(now) {
				return formatDate(t), nil
			}
			return formatDay(t), nil
		},
		// expiryPill is the pill of something that expires at t.
		"expiryPill": func(t time.Time) (pillView, error) {
			if !set {
				return pillView{}, errClockUnset
			}
			return expiryPill(now, t)
		},
	}
}

var errClockUnset = errors.New("the template reads the clock, but render didn't set it: render on a clone bound with clockFuncs")

const day = 24 * time.Hour

func daysUntil(now, t time.Time) int {
	return int(math.Round(float64(t.Sub(now)) / float64(day)))
}

// expiryTone is the web app's (web/src/labels.ts expiryTone): danger once
// expired or under 7 days, by the days the pill shows; otherwise warning,
// because an email about an expiry is a warning however far off it is.
func expiryTone(now, t time.Time) string {
	if t.Sub(now) < 2*day || daysUntil(now, t) < 7 {
		return "danger"
	}
	return "warning"
}

// expiryPill says when t is, from now, the way the web app's describeExpiry
// does: "Expired", "Expires in 5 hours" under two days, otherwise "Expires
// in 12 days".
func expiryPill(now, t time.Time) (pillView, error) {
	d := t.Sub(now)
	var text string
	switch {
	case d <= 0:
		text = "Expired"
	case d < 2*day:
		text = "Expires in " + plural(max(1, int(math.Round(d.Hours()))), "hour")
	default:
		text = "Expires in " + plural(daysUntil(now, t), "day")
	}
	return newPill(expiryTone(now, t), text)
}

// sectionHeadingView is a section heading with an aside on its right, such
// as a digest section's period: (sectionHeading "Since the last digest"
// "Mon 9 Nov – Mon 16 Nov, 09:46 GMT"). On a phone the aside drops under
// the heading. Aside may be empty.
type sectionHeadingView struct {
	Text, Aside string
}

func newSectionHeading(text, aside string) sectionHeadingView {
	return sectionHeadingView{Text: text, Aside: aside}
}

// itemRow is a row of an item table: when, what happened, the app
// registration it happened to (a link, if url isn't empty), its context,
// such as a Team, and a sentence of detail.
type itemRow struct {
	When, What, Name, URL, Context, Detail string
	// Danger shows What in the danger colour: in a digest, all but an
	// expiring or orphaned client secret.
	Danger bool
}

// newItem makes an item table row: (item "Tue 10 Nov, 09:46" "Rotated"
// "Payroll API" .URL "Payments Team" "Rotated into …"). Context and URL may
// be empty.
func newItem(when, what, name, url, context, detail string) itemRow {
	return itemRow{When: when, What: what, Name: name, URL: url, Context: context, Detail: detail}
}

// dangerItem is r, with What in the danger colour: (danger (item …)).
func dangerItem(r itemRow) itemRow {
	r.Danger = true
	return r
}

// itemTableView is an item table: a caption, which only screen readers
// read, and its rows.
type itemTableView struct {
	Caption string
	Rows    []itemRow
}

// newItemTable makes an item table of rows; an argument may also be a list
// of rows.
func newItemTable(caption string, args ...any) (itemTableView, error) {
	var rows []itemRow
	for i, a := range args {
		switch v := a.(type) {
		case itemRow:
			rows = append(rows, v)
		case []itemRow:
			rows = append(rows, v...)
		default:
			return itemTableView{}, fmt.Errorf("argument %d of the item table %q is %T %v, not a row: make it with item", i+1, caption, a, a)
		}
	}
	if len(rows) == 0 {
		return itemTableView{}, fmt.Errorf("the item table %q has no rows", caption)
	}
	return itemTableView{Caption: caption, Rows: rows}, nil
}

// nameRows makes a definition table row, labelled label, for each of
// names, then, if more isn't 0, one that says how many more there are:
// "and 14 more".
func nameRows(label string, names []string, more int) []defRow {
	rows := make([]defRow, 0, len(names)+1)
	for _, n := range names {
		rows = append(rows, defRow{Label: label, Kind: rowText, Value: n})
	}
	if more > 0 {
		rows = append(rows, defRow{Label: label, Kind: rowText, Value: "and " + groupDigits(more) + " more"})
	}
	return rows
}

// many is plural, with n's digits grouped: "2,000 app registrations".
func many(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return groupDigits(n) + " " + unit + "s"
}

// groupDigits writes n with a comma between each group of three digits.
func groupDigits(n int) string {
	s := strconv.Itoa(n)
	start := 0
	if n < 0 {
		start = 1
	}
	for i := len(s) - 3; i > start; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func plural(n int, unit string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, unit)
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
