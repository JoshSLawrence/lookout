package signin_test

import (
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/signin"
)

func TestReturnToAcceptsPagesOfTheWebApp(t *testing.T) {
	for _, path := range []string{
		"/account",
		"/platform",
		"/o/contoso",
		"/o/contoso/",
		"/o/contoso/teams/0b6f3c1e-1d2a-4b5c-8d9e-0f1a2b3c4d5e",
		"/o/contoso/app-registrations?status=expiring&page=2",
		"/o/contoso/audit?action=%22team.created%22&q=a%2Fb",
		"/o/contoso/subscriptions?",
		"/o/no-such-org",
		"/o/a.b_c~d",
		"/" + strings.Repeat("a", signin.MaxReturnToLength-1),
	} {
		if got := signin.ReturnTo(path); got != path {
			t.Errorf("ReturnTo(%q) = %q, want it accepted", path, got)
		}
	}
}

// Every path that a browser could follow off the web app, or that isn't a
// page of it, is rejected, and sign-in lands in the Default Organization.
func TestReturnToRejectsAnythingElse(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"empty", ""},
		{"the home page, which lands there anyway", "/"},
		{"relative", "o/contoso"},
		{"too long", "/" + strings.Repeat("a", signin.MaxReturnToLength)},

		// Another host.
		{"scheme-relative", "//evil.example"},
		{"scheme-relative with a path", "//evil.example/o/contoso"},
		{"three slashes", "///evil.example"},
		{"slash backslash", "/\\evil.example"},
		{"slash backslash slash", "/\\/evil.example"},
		{"backslash", "\\evil.example"},
		{"backslashes", "\\\\evil.example"},
		{"https URL", "https://evil.example/"},
		{"http URL", "http://evil.example"},
		{"scheme without slashes", "https:evil.example"},
		{"javascript URL", "javascript:alert(1)"},
		{"data URL", "data:text/html,hi"},
		{"double slash in the path", "/o/contoso//evil.example"},
		{"backslash in the path", "/o/contoso\\evil.example"},
		{"userinfo-looking path", "/@evil.example"},
		{"double slash in the query", "/o/contoso?next=//evil.example"},
		{"backslash in the query", "/o/contoso?next=\\evil.example"},
		{"fragment", "/o/contoso#top"},
		{"fragment with a host", "/o/contoso#//evil.example"},

		// Encoded slashes, backslashes and dots.
		{"encoded slashes", "/%2F%2Fevil.example"},
		{"lower-case encoded slashes", "/%2f%2fevil.example"},
		{"encoded slash after a slash", "/%2Fevil.example"},
		{"encoded backslash", "/%5Cevil.example"},
		{"lower-case encoded backslash", "/%5cevil.example"},
		{"double-encoded slashes", "/%252F%252Fevil.example"},
		{"encoded dots", "/%2e%2e/api/v1/me"},
		{"encoded letters", "/%61pi/v1/me"},
		{"encoded slashes in the query", "/o/contoso?next=%2F%2Fevil.example"},
		{"encoded backslash in the query", "/o/contoso?next=%5Cevil.example"},
		{"bad escape in the query", "/o/contoso?q=%zz"},
		{"invalid UTF-8 in the query", "/o/contoso?q=%ff"},

		// Unicode slashes, raw and encoded.
		{"division slash", "/∕evil.example"},
		{"fullwidth solidus", "/／evil.example"},
		{"fullwidth reverse solidus", "/＼evil.example"},
		{"fraction slash", "/o⁄contoso"},
		{"encoded division slash", "/%E2%88%95evil.example"},
		{"encoded fullwidth solidus", "/%EF%BC%8Fevil.example"},
		{"encoded division slash in the query", "/o/contoso?next=%E2%88%95evil.example"},
		{"encoded fullwidth solidus in the query", "/o/contoso?next=%EF%BC%8F%EF%BC%8Fevil.example"},
		{"encoded fullwidth reverse solidus in the query", "/o/contoso?next=%EF%BC%BC"},
		{"other non-ASCII", "/o/café"},

		// Control characters, raw and encoded, and spaces.
		{"newline", "/o/contoso\n"},
		{"header injection", "/o/contoso\r\nLocation: https://evil.example"},
		{"tab", "/o/con\ttoso"},
		{"tab before slashes", "/\t/evil.example"},
		{"NUL", "/o/\x00"},
		{"DEL", "/o/\x7f"},
		{"space", "/o/contoso teams"},
		{"encoded newline in the path", "/o/contoso%0a"},
		{"encoded CRLF in the query", "/o/contoso?q=%0d%0aLocation:%20x"},
		{"encoded NUL in the query", "/o/contoso?q=%00"},
		{"encoded C1 control in the query", "/o/contoso?q=%C2%85"},

		// Dot segments, which a browser resolves.
		{"dot-dot segment to the API", "/o/../api/v1/auth/login"},
		{"dot-dot segment", "/o/contoso/.."},
		{"dot segment", "/./api"},
		{"trailing dot segment", "/o/."},

		// Not the web app, or a page that would sign in again.
		{"the API", "/api/v1/me"},
		{"the API, bare", "/api"},
		{"the API, with a slash", "/api/"},
		{"the API, upper case", "/API/v1/me"},
		{"the API, mixed case", "/Api/v1/auth/logout"},
		{"the API, with a query", "/api?x=1"},
		{"sign-out", "/api/v1/auth/logout"},
		{"sign-in start", "/api/v1/auth/login?returnTo=%2Fo%2Fcontoso"},
		{"the sign-in page", "/sign-in"},
		{"the sign-in page with a query", "/sign-in?error=failed"},
		{"under the sign-in page", "/sign-in/x"},
		{"the sign-in page, upper case", "/SIGN-IN"},
		{"path parameter", "/api;x/v1/me"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := signin.ReturnTo(tc.path); got != "" {
				t.Errorf("ReturnTo(%q) = %q, want it rejected", tc.path, got)
			}
		})
	}
}

// Paths that look like the reserved ones are pages like any other.
func TestReturnToKeepsPagesThatOnlyStartLikeReservedOnes(t *testing.T) {
	for _, path := range []string{"/apis", "/o/api", "/sign-ins", "/o/contoso/api/v1"} {
		if got := signin.ReturnTo(path); got != path {
			t.Errorf("ReturnTo(%q) = %q, want it accepted", path, got)
		}
	}
}
