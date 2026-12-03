package cursor_test

import (
	"encoding/base64"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/cursor"
)

type page struct {
	List uint64 `json:"l"`
	Name string `json:"n"`
}

func always(page) bool { return true }

func TestRoundTrip(t *testing.T) {
	want := page{List: 42, Name: "ana andersson"}
	s := cursor.Encode(want)
	if s != "eyJsIjo0MiwibiI6ImFuYSBhbmRlcnNzb24ifQ" {
		t.Errorf("Encode = %q: base64url of the JSON, without padding", s)
	}
	got, ok := cursor.Decode(s, always)
	if !ok || got != want {
		t.Errorf("Decode = %+v, %v; want %+v", got, ok, want)
	}
}

func TestDecodeRefuses(t *testing.T) {
	enc := func(json string) string { return base64.RawURLEncoding.EncodeToString([]byte(json)) }
	for what, s := range map[string]string{
		"text that isn't base64url":   "not a cursor!",
		"padded base64":               base64.URLEncoding.EncodeToString([]byte(`{"l":1}`)),
		"text that isn't JSON":        enc("l=1"),
		"a field of the wrong type":   enc(`{"l":"one"}`),
		"a field the cursor hasn't":   enc(`{"l":1,"x":2}`),
		"a cursor the list refuses":   enc(`{"l":7}`),
		"a JSON value that isn't one": enc(`[1]`),
		"another value after it":      enc(`{"l":1}{"l":2}`),
		"text after it":               enc(`{"l":1}]`),
	} {
		t.Run(what, func(t *testing.T) {
			got, ok := cursor.Decode(s, func(c page) bool { return c.List != 7 })
			if ok || got != (page{}) {
				t.Errorf("Decode(%q) = %+v, %v; want refused", s, got, ok)
			}
		})
	}
}

func TestText(t *testing.T) {
	for _, tc := range []struct {
		s    string
		max  int
		want bool
	}{
		{"ana", 3, true},
		{"anna", 3, false},
		{"a\x00b", 10, false},
		{"\xff", 10, false},
		{"", 0, true},
	} {
		if got := cursor.Text(tc.s, tc.max); got != tc.want {
			t.Errorf("Text(%q, %d) = %v, want %v", tc.s, tc.max, got, tc.want)
		}
	}
}
