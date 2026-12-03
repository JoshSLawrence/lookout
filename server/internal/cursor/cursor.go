// Package cursor gives out and reads the cursors of keyset-paged lists
// (lists-at-scale.md §4): where a page ends, as each list's own struct, in
// JSON, base64url-encoded without padding. A cursor is opaque to the
// client, so a list checks every one it reads: Decode refuses anything it
// can't read, or that the list's own check refuses.
package cursor

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// Encode gives out c as a cursor.
func Encode[C any](c C) string {
	raw, _ := json.Marshal(c) // A cursor is a struct of plain fields; it always encodes.
	return base64.RawURLEncoding.EncodeToString(raw)
}

// Decode reads s, a cursor Encode gave out, and reports whether it's one
// valid accepts. It reports false, with C's zero value, for text that
// isn't one, for one with a field C doesn't have, and for one with more
// after it.
func Decode[C any](s string, valid func(C) bool) (C, bool) {
	var c, zero C
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return zero, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil || dec.More() || !valid(c) {
		return zero, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return zero, false
	}
	return c, true
}

// Text reports whether s is text a cursor gave out may hold: UTF-8, with
// no NUL, which PostgreSQL's text can't store, and of at most max bytes.
func Text(s string, max int) bool {
	return len(s) <= max && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}
