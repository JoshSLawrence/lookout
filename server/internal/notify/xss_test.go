package notify

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// xssPayload is markup that would run script, or break out of an
// attribute, if a template didn't escape it, and a line break that would
// add a header if a subject kept it.
const xssPayload = `Payroll "><img src=x onerror=alert(1)><script>alert(1)</script><svg onload=alert(1)>` +
	`<a href="javascript:alert(1)">x</a>' onmouseover='alert(1)` + "\r\nBcc: attacker@evil.example"

// urlPayload is a link that would run script if a template kept it.
const urlPayload = "javascript:alert(document.domain)"

var (
	// injectedElement is an element the payload would add. The layout has
	// one of its own, the brand mark's <img>, so it's what the payload adds
	// beyond the elements the same email with plain text in it has.
	injectedElement = regexp.MustCompile(`(?i)<\s*(img|script|svg|iframe|object|embed)\b`)
	// scriptURL is a link or source that would run script.
	scriptURL = regexp.MustCompile(`(?i)\b(href|src)\s*=\s*["']?\s*javascript:`)
	// injectedHandler is an event handler attribute the payload would add
	// to an element of the template's own: an attribute name starting with
	// "on", after the tag's other attributes, whose quoted values may hold
	// the payload as escaped text, as the frame's aria-label holds the
	// subject.
	injectedHandler = regexp.MustCompile(`(?i)<[a-z][a-z0-9-]*(?:\s+[^\s"'>/=]+(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s"'>]+))?)*\s+on[a-z]+\s*=`)
)

// fill sets every field of v, recursively, as people or Entra could: each
// string to the payload, each URL to a script link, every slice to one
// element, and numbers to 1, so every part of a template renders.
func fill(v reflect.Value, name string) { fillWith(v, name, xssPayload, urlPayload) }

// fillWith fills v as fill does, with text for each string and link for
// each URL.
func fillWith(v reflect.Value, name, text, link string) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		fillWith(v.Elem(), name, text, link)
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			v.Set(reflect.ValueOf(time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)))
			return
		}
		for i := range v.NumField() {
			if f := v.Type().Field(i); f.IsExported() {
				fillWith(v.Field(i), f.Name, text, link)
			}
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fillWith(v.Index(0), name, text, link)
	case reflect.String:
		switch {
		case strings.HasSuffix(name, "URL"):
			v.SetString(link)
		case name == "TimeZone":
			// Not free text: package digest stores a valid IANA name.
			v.SetString("Europe/London")
		default:
			v.SetString(text)
		}
	case reflect.Int, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Bool:
		v.SetBool(true)
	}
}

// TestEmailsEscapeEverythingPeopleAndEntraChose renders every kind of
// email with every field, names, Notes, justifications, reasons, display
// names and links, set to script payloads. The HTML part must hold them
// only as escaped text: no element, event handler or script link they
// could add. The subject must stay on one line, so no field can add a
// header.
func TestEmailsEscapeEverythingPeopleAndEntraChose(t *testing.T) {
	for k, spec := range kinds {
		t.Run(string(k), func(t *testing.T) {
			data := spec.data()
			fill(reflect.ValueOf(data), "")
			raw, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			msg, err := render(k, raw, "blake@contoso.example", Reason{}, sendContext{}, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			// The same email with plain text and links in it: the
			// template's own elements.
			plainData := spec.data()
			fillWith(reflect.ValueOf(plainData), "", "Payroll", "https://lookout.contoso.example/o/contoso")
			plainRaw, err := json.Marshal(plainData)
			if err != nil {
				t.Fatal(err)
			}
			plain, err := render(k, plainRaw, "blake@contoso.example", Reason{}, sendContext{}, sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(msg.HTML, "&lt;img src=x onerror=alert(1)&gt;") {
				t.Errorf("the HTML doesn't show the payload as escaped text; did the fields render?\n%s", msg.HTML)
			}
			for _, re := range []*regexp.Regexp{injectedElement, scriptURL, injectedHandler} {
				if got, own := re.FindAllString(msg.HTML, -1), re.FindAllString(plain.HTML, -1); len(got) > len(own) {
					t.Errorf("the HTML has %q, %d more than the template's own %q, which a field injected:\n%s", got, len(got)-len(own), own, msg.HTML)
				}
			}
			if strings.ContainsAny(msg.Subject, "\r\n") {
				t.Errorf("the subject has a line break, so a field could add a header: %q", msg.Subject)
			}
		})
	}
}
