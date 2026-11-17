package signin

import (
	"net/url"
	"strings"
	"unicode"
)

// MaxReturnToLength is the longest return-to path sign-in accepts.
const MaxReturnToLength = 2048

// ReturnTo returns s if it's a safe page of the web app to return to after
// sign-in, and "" if it isn't, or is the home page, which already lands in
// the Default Organization. It's checked when sign-in starts, and again
// when it finishes, because a return-to path that went wrong is an open
// redirect.
//
// The rules are deliberately stricter than any page needs:
//
//   - it's at most MaxReturnToLength bytes of printable ASCII;
//   - it starts with exactly one "/", and has no "//" or backslash
//     anywhere, so a browser can't read it as another host;
//   - its path has only letters, digits and - . _ ~ /, so no
//     percent-encoding can hide a slash, backslash, scheme or control
//     character in it, and has no "." or ".." segment;
//   - its query, once percent-decoded, has no "//", backslash, control
//     character or Unicode look-alike of a slash;
//   - it has no fragment;
//   - it isn't under /api, which isn't the web app, or the sign-in page,
//     which would only start signing in again.
func ReturnTo(s string) string {
	if s == "" || s == "/" || len(s) > MaxReturnToLength {
		return ""
	}
	if s[0] != '/' || strings.Contains(s, "//") {
		return ""
	}
	for i := range len(s) {
		// Printable ASCII, without space, backslash or #.
		if c := s[i]; c <= ' ' || c >= 0x7f || c == '\\' || c == '#' {
			return ""
		}
	}

	path, query, _ := strings.Cut(s, "?")
	for i := range len(path) {
		if !isPathByte(path[i]) {
			return ""
		}
	}
	for seg := range strings.SplitSeq(path[1:], "/") {
		if seg == "." || seg == ".." {
			return ""
		}
	}
	lower := strings.ToLower(path)
	for _, reserved := range []string{"/api", "/sign-in"} {
		if lower == reserved || strings.HasPrefix(lower, reserved+"/") {
			return ""
		}
	}

	decoded, err := url.PathUnescape(query)
	if err != nil || strings.Contains(decoded, "//") {
		return ""
	}
	for _, r := range decoded {
		if r == '\\' || r == unicode.ReplacementChar || unicode.IsControl(r) || isSlashLookalike(r) {
			return ""
		}
	}
	return s
}

func isPathByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' ||
		c == '-' || c == '.' || c == '_' || c == '~' || c == '/'
}

// isSlashLookalike reports whether r is a Unicode character that looks like,
// or that some software normalizes to, a slash or backslash.
func isSlashLookalike(r rune) bool {
	switch r {
	case '⁄', // fraction slash
		'∕', // division slash
		'∖', // set minus
		'⧵', // reverse solidus operator
		'⧸', // big solidus
		'⧹', // big reverse solidus
		'﹨', // small reverse solidus
		'／', // fullwidth solidus
		'＼': // fullwidth reverse solidus
		return true
	}
	return false
}
