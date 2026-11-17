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
	// injectedElement is an element the payload would add.
	injectedElement = regexp.MustCompile(`(?i)<\s*(img|script|svg|iframe|object|embed)\b`)
	// scriptURL is a link or source that would run script.
	scriptURL = regexp.MustCompile(`(?i)\b(href|src)\s*=\s*["']?\s*javascript:`)
	// injectedHandler is an event handler attribute the payload would add
	// to an element of the template's own.
	injectedHandler = regexp.MustCompile(`(?i)<[^>]*\s(on[a-z]+)\s*=`)
)

// fill sets every field of v, recursively, as people or Entra could: each
// string to the payload, each URL to a script link, every slice to one
// element, and numbers to 1, so every part of a template renders.
func fill(v reflect.Value, name string) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		fill(v.Elem(), name)
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			v.Set(reflect.ValueOf(time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)))
			return
		}
		for i := range v.NumField() {
			if f := v.Type().Field(i); f.IsExported() {
				fill(v.Field(i), f.Name)
			}
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), name)
	case reflect.String:
		switch {
		case strings.HasSuffix(name, "URL"):
			v.SetString(urlPayload)
		case name == "TimeZone":
			// Not free text: package digest stores a valid IANA name.
			v.SetString("Europe/London")
		default:
			v.SetString(xssPayload)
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
			msg, err := render(k, raw, "blake@contoso.example", Reason{}, "", sampleNow)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(msg.HTML, "&lt;img src=x onerror=alert(1)&gt;") {
				t.Errorf("the HTML doesn't show the payload as escaped text; did the fields render?\n%s", msg.HTML)
			}
			for _, re := range []*regexp.Regexp{injectedElement, scriptURL, injectedHandler} {
				if m := re.FindString(msg.HTML); m != "" {
					t.Errorf("the HTML has %q, which a field injected:\n%s", m, msg.HTML)
				}
			}
			if strings.ContainsAny(msg.Subject, "\r\n") {
				t.Errorf("the subject has a line break, so a field could add a header: %q", msg.Subject)
			}
		})
	}
}
