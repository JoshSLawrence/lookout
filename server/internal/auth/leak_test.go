package auth

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure/graphtest"
)

func TestMain(m *testing.M) { os.Exit(graphtest.RunCapturingStdLog(m)) }

// signInParts are what's secret of what a sign-in's token request sends, and of
// what its answer holds.
var signInParts = []string{"client_secret", "code", "code_verifier", "access_token", "refresh_token", "id_token"}

// canaryOf stands in for one of them.
func canaryOf(part string) string { return "canary.~" + part + "a+b/c=d&e%f<g" }

func wantNoCanary(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("no error")
	}
	var logs strings.Builder
	slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug - 100})).Warn("sign-in failed", "error", err)
	text := fmt.Sprintf("%v %+v %#v %q %s", err, err, err, err, logs.String())
	var walk func(e error)
	walk = func(e error) {
		text += fmt.Sprintf(" %v %+v %#v", e, e, e)
		if u := errors.Unwrap(e); u != nil {
			walk(u)
			return
		}
		var several interface{ Unwrap() []error }
		if errors.As(e, &several) {
			for _, u := range several.Unwrap() {
				walk(u)
			}
		}
	}
	walk(err)
	for _, name := range signInParts {
		if form := graphtest.Leaked(text, canaryOf(name)); form != "" {
			t.Errorf("the error holds the %s, %s: %.300s", name, form, text)
		}
	}
	if len(err.Error()) > 1500 {
		t.Errorf("the error is %d bytes", len(err.Error()))
	}
}

// Whatever Entra's token endpoint, or a proxy before it, answers a sign-in's
// token request with, nothing of what it sent, nor of tokens it got, is in the
// error, which is logged. It's still told apart as a refusal or as Entra being
// unavailable.
func TestEntraEchoesNeverLeak(t *testing.T) {
	answers := graphtest.EchoAnswers(t)
	tokens := `"access_token":"` + canaryOf("access_token") + `","refresh_token":"` + canaryOf("refresh_token") + `","id_token":"` + canaryOf("id_token") + `"`
	for _, body := range []string{
		`{` + tokens, `{` + tokens + `,"expires_in":"soon"}`, `{` + tokens + `,"expires_in":{}}`, `{` + tokens + `,"token_type":7}`,
		`{` + tokens + `,"error":"` + canaryOf("access_token") + `"}`, strings.Replace(`{`+tokens+`}`, "access_token", "other", 1), `{` + tokens + `}`,
		`{"access_token":"x","id_token":"a.` + canaryOf("id_token") + `.b"}`, `{"access_token":"x","id_token":["` + canaryOf("id_token") + `"]}`,
	} {
		answers = append(answers, graphtest.EchoAnswer{Name: "a 200 of " + body, Answer: func(w http.ResponseWriter, _ string) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, body)
		}})
	}
	stub := newEntraStub(t)
	for _, echo := range answers {
		t.Run(echo.Name, func(t *testing.T) {
			asked := 0
			stub.answer = func(w http.ResponseWriter, _ *http.Request) {
				asked++
				form := url.Values{}
				for _, k := range signInParts {
					form.Set(k, canaryOf(k))
				}
				echo.Answer(w, form.Encode())
			}
			e := newTestEntra(stub)
			e.clientSecret = canaryOf("client_secret")
			_, err := e.Exchange(t.Context(), canaryOf("code"), canaryOf("code_verifier"), testNonce)
			wantNoCanary(t, err)
			if !errors.Is(err, ErrInvalidIDToken) && !errors.Is(err, ErrUnavailable) {
				t.Errorf("neither a refusal nor unavailable: %v", err)
			}
			if asked == 0 {
				t.Error("the token endpoint was never asked")
			}
			wantNoCanary(t, fmt.Errorf("finish: %w", err))
		})
	}
}

// What an admin needs to tell why sign-in fails is kept.
func TestEntraExchangeKeepsDiagnostics(t *testing.T) {
	stub := newEntraStub(t)
	for body, says := range map[string]string{
		`{"error":"invalid_client","error_description":"AADSTS7000215: no"}`: "invalid_client: AADSTS7000215: Invalid client secret provided.",
		`{"error":"invalid_client","error_description":"AADSTS7000222: no"}`: "invalid_client: AADSTS7000222: The client secret has expired.",
		`{"error":"invalid_grant","error_description":"AADSTS54005: no"}`:    "invalid_grant: AADSTS54005",
		`{"error":"invalid_grant","error_description":"AADSTS501481: no"}`:   "invalid_grant: AADSTS501481",
		`gateway`: "HTTP 400",
	} {
		stub.answer = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, body)
		}
		_, err := newTestEntra(stub).Exchange(t.Context(), "c", "v", testNonce)
		if !errors.Is(err, ErrInvalidIDToken) || !strings.Contains(err.Error(), says) {
			t.Errorf("%v, want a refusal saying %q", err, says)
		}
	}
	e := newTestEntra(stub)
	oc, _, err := e.discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	oc.Endpoint.TokenURL = "http://127.0.0.1:1/token"
	if _, err := e.Exchange(t.Context(), "c", "v", testNonce); !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "dial tcp 127.0.0.1:1:") {
		t.Errorf("%v, want unavailable, saying why", err)
	}
}
