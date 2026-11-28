package notify

// emailToken is one colour of the email design system
// (docs/design/email.md §3.1), as hex for each theme. Email can't use CSS
// custom properties, so templates inline the light value and the <style>
// block switches to the dark one.
type emailToken struct {
	Light, Dark string
}

// emailTokens is the email-safe subset of the web app's colour tokens. Each
// value equals the web token of the same name in web/src/index.css, or the
// one emailTokenWebName names; tokens_test.go checks both themes, and that
// docs/design/email.md lists the same table.
var emailTokens = map[string]emailToken{
	"bg":              {"#f2f5f3", "#0b120e"},
	"surface":         {"#ffffff", "#131b16"},
	"surface-2":       {"#edf1ee", "#1a241e"},
	"border":          {"#dbe2dd", "#25312a"},
	"fg":              {"#13201a", "#e8efea"},
	"fg-2":            {"#48564e", "#a6b4ab"},
	"fg-3":            {"#5f6e66", "#83928a"},
	"accent":          {"#186a4f", "#267a66"},
	"accent-fg":       {"#ffffff", "#ffffff"},
	"link":            {"#125f47", "#a6dfc9"},
	"danger":          {"#a61b26", "#f47a72"},
	"danger-soft":     {"#fde5e2", "#3d1512"},
	"danger-soft-fg":  {"#7d121b", "#f99aa0"},
	"warning-soft":    {"#fbeebb", "#3a2c05"},
	"warning-soft-fg": {"#8a5700", "#f7d154"},
	"success-soft":    {"#dcf1f3", "#0e2f35"},
	"success-soft-fg": {"#0c5f6b", "#86d5df"},
	"info-soft":       {"#ebe9fb", "#231f4d"},
	"info-soft-fg":    {"#4a3fa8", "#bcb4fa"},
	"neutral-soft":    {"#e8edea", "#232f28"},
	"neutral-soft-fg": {"#3e4a43", "#ced8d2"},
	"accent-soft":     {"#dff0e6", "#10301f"},
	"accent-soft-fg":  {"#125f47", "#a6dfc9"},
	"mark-tile":       {"#ea580c", "#df5b17"},
}

// emailTokenWebName names the web token an email token copies, where the
// names differ.
var emailTokenWebName = map[string]string{
	// The fallback tile behind the brand mark's image is the top of the
	// mark's sky, so a blocked image still shows the mark's colour.
	"mark-tile": "mark-sky-1",
}

// The colour properties an email class sets. Templates set them inline, as
// the light value; the class's dark rule overrides them.
const (
	propColor      = "color"
	propBackground = "background-color"
	propBorder     = "border-color"
)

// emailDecl is one colour property an email class sets, to a token.
type emailDecl struct {
	Property, Token string
}

// emailClass is a class templates put on an element whose inline style
// uses a token's light value, so that the <style> block can switch it to
// the dark one. Every inline colour needs a class that sets the same
// property to the same token; render_test.go checks each rendered email.
type emailClass struct {
	Name  string
	Decls []emailDecl
}

// emailTones are the tones of pills and callouts (docs/design/email.md
// §3.6–3.7), as on the web. Each tone t draws its fill from the token
// "t-soft" and its text from "t-soft-fg".
var emailTones = []string{"info", "success", "warning", "danger", "neutral", "accent"}

// toneClasses are the classes of pills and callouts, one of each per tone:
// lo-pill-<tone> and lo-callout-<tone>, each setting the tone's fill and
// text.
func toneClasses() []emailClass {
	var out []emailClass
	for _, component := range []string{"pill", "callout"} {
		for _, tone := range emailTones {
			out = append(out, emailClass{"lo-" + component + "-" + tone, []emailDecl{
				{propBackground, tone + "-soft"}, {propColor, tone + "-soft-fg"},
			}})
		}
	}
	return out
}

// emailClasses are the colour classes the layout and content templates
// use. Add one here, with its inline light value in the template, to use a
// token on a new kind of element.
var emailClasses = append([]emailClass{
	{"lo-bg", []emailDecl{{propBackground, "bg"}}},
	{"lo-card", []emailDecl{{propBackground, "surface"}, {propBorder, "border"}}},
	{"lo-fg", []emailDecl{{propColor, "fg"}}},
	{"lo-fg2", []emailDecl{{propColor, "fg-2"}}},
	{"lo-fg3", []emailDecl{{propColor, "fg-3"}}},
	{"lo-link", []emailDecl{{propColor, "link"}}},
	// The button's <td> and its <a>.
	{"lo-btn", []emailDecl{{propBackground, "accent"}, {propBorder, "accent"}}},
	{"lo-btn-label", []emailDecl{{propColor, "accent-fg"}}},
	{"lo-mark", []emailDecl{{propBackground, "mark-tile"}}},
	// A definition table.
	{"lo-surface2", []emailDecl{{propBackground, "surface-2"}, {propBorder, "border"}}},
	// An item table's rules, and a failure's text in one of its rows.
	{"lo-rule", []emailDecl{{propBorder, "border"}}},
	{"lo-danger", []emailDecl{{propColor, "danger"}}},
}, toneClasses()...)

// emailRule is a rule of the <style> block's dark mode: an email class and
// its colours' dark values. The layout adds !important to each, so they
// beat the inline light values.
type emailRule struct {
	Class string
	Decls []emailCSSDecl
}

// emailCSSDecl is a CSS property and its value.
type emailCSSDecl struct {
	Property, Value string
}

// darkRules are the dark rules for clients that honour
// prefers-color-scheme: every property of every class.
func darkRules() []emailRule {
	return classRules(func(string) bool { return true })
}

// outlookTextRules and outlookBackgroundRules are the dark rules again for
// Outlook.com and the Outlook apps, which ignore prefers-color-scheme and
// mark what they recolour with data-ogsc (text and borders) and data-ogsb
// (backgrounds) instead.
func outlookTextRules() []emailRule {
	return classRules(func(p string) bool { return p != propBackground })
}

func outlookBackgroundRules() []emailRule {
	return classRules(func(p string) bool { return p == propBackground })
}

func classRules(keep func(property string) bool) []emailRule {
	var rules []emailRule
	for _, c := range emailClasses {
		var decls []emailCSSDecl
		for _, d := range c.Decls {
			if keep(d.Property) {
				decls = append(decls, emailCSSDecl{d.Property, emailTokens[d.Token].Dark})
			}
		}
		if len(decls) > 0 {
			rules = append(rules, emailRule{Class: c.Name, Decls: decls})
		}
	}
	return rules
}
