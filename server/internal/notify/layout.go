package notify

import (
	htmltemplate "html/template"
	"maps"
)

// emailView is what layout.html.tmpl renders: the frame's facts, and the
// kind's data for its "content" and "preheader".
type emailView struct {
	// Subject is the email's, for <title> and the article's label.
	Subject string
	// To is the recipient's address, which the footer names, and Reason
	// why they got the email.
	To               string
	Reason           reasonView
	OrganizationName string
	// BaseURL is LOOKOUT_PUBLIC_BASE_URL, for the footer's links, and
	// ManageNotificationsPath the path under it of "Manage your
	// notifications".
	BaseURL, ManageNotificationsPath string
	// HasPreheader is whether the kind's "preheader", the inbox preview
	// line, says anything.
	HasPreheader bool
	// FooterLink, if its URL is set, is a link of the kind's own that the
	// footer shows first, such as a digest's settings.
	FooterLink buttonView
	Data       any
}

// footerLinker is a kind's data with a link of its own for the footer
// (emailView.FooterLink).
type footerLinker interface {
	footerLink() buttonView
}

// reasoner is a kind's data that changes what the footer says about why
// the email went to its recipient (emailView.Reason), such as a digest
// someone sent on demand.
type reasoner interface {
	// reason is the footer's reason for a recipient reached for kind.
	reason(base reasonView, kind ReasonKind) reasonView
}

// buttonView is what the "button" template shows: a label and its link.
type buttonView struct {
	Label, URL string
}

// preheaderFill follows the preheader in its hidden <div>: invisible
// characters, so that a client filling its inbox preview doesn't run on
// into the email's first lines.
const (
	fill1                           = "&#847;&zwnj;&nbsp;"
	fill6                           = fill1 + fill1 + fill1 + fill1 + fill1 + fill1
	preheaderFill htmltemplate.HTML = fill6 + fill6 + fill6 + fill6 + fill6
)

// Outlook for Windows' conditional comments: 96 DPI, so it doesn't scale
// the email; Segoe UI, rather than Times New Roman, when the stack's first
// font is missing; and a fixed 600px column, because it ignores max-width.
const (
	msoHead htmltemplate.HTML = `<!--[if mso]><noscript><xml><o:OfficeDocumentSettings><o:PixelsPerInch>96</o:PixelsPerInch></o:OfficeDocumentSettings></xml></noscript>` +
		`<style>body, table, td, th, p, a, h1, h2, li { font-family: "Segoe UI", Arial, sans-serif !important; }</style><![endif]-->`
	msoOpen  htmltemplate.HTML = `<!--[if mso]><table role="presentation" width="600" align="center" cellpadding="0" cellspacing="0" border="0"><tr><td><![endif]-->`
	msoClose htmltemplate.HTML = `<!--[if mso]></td></tr></table><![endif]-->`
)

// htmlFuncs are the HTML templates' funcs: textFuncs, the layout's and the
// components'.
func htmlFuncs() map[string]any {
	m := map[string]any{
		// button makes the "button" template's argument:
		// {{template "button" (button "Open the app registration" .URL)}}.
		"button":                 func(label, url string) buttonView { return buttonView{Label: label, URL: url} },
		"darkRules":              darkRules,
		"outlookTextRules":       outlookTextRules,
		"outlookBackgroundRules": outlookBackgroundRules,
		// html/template drops comments, so Outlook's conditional ones come
		// from funcs.
		"msoHead":       func() htmltemplate.HTML { return msoHead },
		"msoOpen":       func() htmltemplate.HTML { return msoOpen },
		"msoClose":      func() htmltemplate.HTML { return msoClose },
		"preheaderFill": func() htmltemplate.HTML { return preheaderFill },
	}
	maps.Copy(m, componentFuncs())
	maps.Copy(m, textFuncs())
	return m
}
