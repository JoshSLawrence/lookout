package auth

import (
	"errors"
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/JoshSLawrence/lookout-v3/server/internal/config"
)

func newTestFake(t *testing.T) *FakeIdentityProvider {
	t.Helper()
	f, err := NewFake(config.Config{PublicBaseURL: "http://localhost:8080", SignInClientID: config.FakeSignInClientID})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

var linkPattern = regexp.MustCompile(`href="([^"]+)" data-identity="([a-z]+)"`)

// fakeCodes renders the sign-in page and returns each identity's link.
func fakeLinks(t *testing.T, f *FakeIdentityProvider, challenge string) map[string]*url.URL {
	t.Helper()
	page, err := f.SignInPage("the-state", testNonce, challenge)
	if err != nil {
		t.Fatalf("SignInPage: %v", err)
	}
	links := map[string]*url.URL{}
	for _, m := range linkPattern.FindAllStringSubmatch(string(page), -1) {
		u, err := url.Parse(html.UnescapeString(m[1]))
		if err != nil {
			t.Fatal(err)
		}
		links[m[2]] = u
	}
	if len(links) != len(FakeIdentities) {
		t.Fatalf("the page links %d identities, want %d:\n%s", len(links), len(FakeIdentities), page)
	}
	return links
}

func TestFakeAuthCodeURLPointsAtTheSignInPage(t *testing.T) {
	raw, err := newTestFake(t).AuthCodeURL(t.Context(), AuthRequest{State: "s", Nonce: "n", CodeChallenge: "c"})
	if err != nil {
		t.Fatal(err)
	}
	want := "http://localhost:8080/api/v1/auth/fake/authorize?code_challenge=c&code_challenge_method=S256&nonce=n&state=s"
	if raw != want {
		t.Errorf("AuthCodeURL = %q, want %q", raw, want)
	}
}

func TestFakeSignInPageLinksToTheCallback(t *testing.T) {
	f := newTestFake(t)
	for key, u := range fakeLinks(t, f, "challenge") {
		if got := u.Scheme + "://" + u.Host + u.Path; got != "http://localhost:8080/api/v1/auth/callback" {
			t.Errorf("%s links to %q, want the callback", key, got)
		}
		if u.Query().Get("state") != "the-state" || u.Query().Get("code") == "" {
			t.Errorf("%s link query = %v, want the state and a code", key, u.Query())
		}
	}
}

func TestFakeExchangeIssuesAValidatedIdentity(t *testing.T) {
	f := newTestFake(t)
	verifier := oauth2.GenerateVerifier()
	links := fakeLinks(t, f, oauth2.S256ChallengeFromVerifier(verifier))

	id, err := f.Exchange(t.Context(), links["operator"].Query().Get("code"), verifier, testNonce)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if id != FakeIdentities[0].Identity {
		t.Errorf("identity = %+v, want %+v", id, FakeIdentities[0].Identity)
	}

	_, err = f.Exchange(t.Context(), links["personal"].Query().Get("code"), verifier, testNonce)
	if !errors.Is(err, ErrPersonalAccount) {
		t.Errorf("personal account: error = %v, want ErrPersonalAccount", err)
	}
}

func TestFakeExchangeRejects(t *testing.T) {
	f := newTestFake(t)
	verifier := oauth2.GenerateVerifier()
	links := fakeLinks(t, f, oauth2.S256ChallengeFromVerifier(verifier))
	code := func(key string) string { return links[key].Query().Get("code") }

	if _, err := f.Exchange(t.Context(), code("operator"), oauth2.GenerateVerifier(), testNonce); !errors.Is(err, ErrInvalidIDToken) ||
		!strings.Contains(err.Error(), "PKCE") {
		t.Errorf("wrong code verifier: error = %v, want a PKCE failure", err)
	}
	if _, err := f.Exchange(t.Context(), code("operator"), verifier, testNonce); !errors.Is(err, ErrInvalidIDToken) {
		t.Errorf("reused code: error = %v, want ErrInvalidIDToken", err)
	}
	if _, err := f.Exchange(t.Context(), code("member"), verifier, "another-nonce"); !errors.Is(err, ErrInvalidIDToken) {
		t.Errorf("nonce mismatch: error = %v, want ErrInvalidIDToken", err)
	}
	if _, err := f.Exchange(t.Context(), "made-up", verifier, testNonce); !errors.Is(err, ErrInvalidIDToken) {
		t.Errorf("unknown code: error = %v, want ErrInvalidIDToken", err)
	}
}

func TestFakeCodesExpire(t *testing.T) {
	f := newTestFake(t)
	verifier := oauth2.GenerateVerifier()
	links := fakeLinks(t, f, oauth2.S256ChallengeFromVerifier(verifier))
	f.now = func() time.Time { return time.Now().Add(fakeCodeLifetime + time.Second) }
	if _, err := f.Exchange(t.Context(), links["operator"].Query().Get("code"), verifier, testNonce); !errors.Is(err, ErrInvalidIDToken) {
		t.Errorf("expired code: error = %v, want ErrInvalidIDToken", err)
	}
}
