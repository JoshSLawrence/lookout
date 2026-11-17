package notify

import (
	"bytes"
	htmltemplate "html/template"
	"strings"
	"testing"
)

// galleryIndexFile is the page `mise run email:samples` writes beside the
// samples: every sample, as its inbox would show it, then framed at 600 px,
// with its text part and subject a click away. Open it in a browser to
// review them all at once; web/e2e/emails.spec.ts screenshots each sample
// on its own.
const galleryIndexFile = "index.html"

// galleryEntry is one sample on the gallery page.
type galleryEntry struct {
	Name, Subject, Kind string
}

// galleryPage is the gallery: system colours only, so it follows the
// browser's light or dark scheme, as the samples do.
var galleryPage = htmltemplate.Must(htmltemplate.New("gallery").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>Lookout email samples</title>
<style>
  body { margin: 0 auto; max-width: 1320px; padding: 24px 16px; font: 14px/1.5 system-ui, sans-serif; color-scheme: light dark; }
  ol { list-style: none; margin: 0; padding: 0; display: grid; gap: 32px; grid-template-columns: repeat(auto-fill, minmax(min(100%, 620px), 1fr)); }
  h2 { font-size: 15px; margin: 0 0 2px; overflow-wrap: anywhere; }
  p { margin: 0 0 8px; }
  iframe { width: 100%; max-width: 620px; height: 720px; border: 1px solid GrayText; border-radius: 8px; }
</style>
</head>
<body>
<h1>Lookout email samples</h1>
<p>{{len .Samples}} samples, rendered by the real templates (<code>mise run email:samples</code>). Each email’s brand mark is an inline (CID) image, so a browser shows its fallback tile. Component galleries: {{range $i, $g := .Galleries}}{{if $i}}, {{end}}<a href="{{$g}}">{{$g}}</a>{{end}}.</p>
<ol>
{{- range .Samples}}
  <li id="{{.Name}}">
    <h2>{{.Subject}}</h2>
    <p>{{.Name}} · {{.Kind}} · <a href="{{.Name}}.html">HTML</a> · <a href="{{.Name}}.txt">Text</a> · <a href="{{.Name}}.subject.txt">Subject</a></p>
    <iframe src="{{.Name}}.html" title="{{.Subject}}" loading="lazy"></iframe>
  </li>
{{- end}}
</ol>
</body>
</html>
`))

// galleryIndex renders the gallery page for the samples and the component
// galleries' files.
func galleryIndex(t *testing.T) string {
	t.Helper()
	var entries []galleryEntry
	for _, s := range samples() {
		entries = append(entries, galleryEntry{Name: s.name, Subject: renderSample(t, s).Subject, Kind: string(s.kind)})
	}
	var galleries []string
	for _, g := range componentGalleries {
		galleries = append(galleries, galleryFile(g))
	}
	var b bytes.Buffer
	if err := galleryPage.Execute(&b, map[string]any{"Samples": entries, "Galleries": galleries}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestGalleryIndex: the gallery page frames and links every sample, and
// escapes what the subjects say.
func TestGalleryIndex(t *testing.T) {
	page := galleryIndex(t)
	for _, s := range samples() {
		for _, want := range []string{`<iframe src="` + s.name + `.html"`, `href="` + s.name + `.txt"`, `id="` + s.name + `"`} {
			if !strings.Contains(page, want) {
				t.Errorf("the gallery doesn't have %s", want)
			}
		}
	}
	for _, g := range componentGalleries {
		if !strings.Contains(page, `href="`+galleryFile(g)+`"`) {
			t.Errorf("the gallery doesn't link %s", galleryFile(g))
		}
	}
	if strings.Contains(page, hostileOrg) || !strings.Contains(page, "Contoso &lt;R&amp;D&gt; &#34;Labs&#34;") {
		t.Error("the gallery doesn't escape the hostile_names subject")
	}
}
