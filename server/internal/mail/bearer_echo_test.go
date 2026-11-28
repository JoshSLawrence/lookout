package mail_test

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure/graphtest"
	lmail "github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// bearerEchoGraph is Entra's token endpoint, which issues token, and sendMail,
// which answers with echo of the bearer token the request carried.
func bearerEchoGraph(t *testing.T, token string, echo graphtest.EchoAnswer) *graphtest.Server {
	t.Helper()
	s := graphtest.New(t)
	s.OnToken(func(w http.ResponseWriter, _ *http.Request) bool {
		_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":3600}`, token)
		return true
	})
	s.OnGraph(func(w http.ResponseWriter, r *http.Request) bool {
		bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || bearer != token {
			t.Errorf("sendMail carried %.40q, not the token", r.Header.Get("Authorization"))
		}
		echo.Answer(w, url.Values{"client_secret": {bearer}}.Encode())
		return true
	})
	return s
}

// Whatever sendMail, or a proxy before it, answers with echoes of the bearer
// token it was sent, in its error's code or message, whole or in part, the
// error, which the Deliveries tab shows, and the log hold none of it.
func TestSendMailBearerEchoesNeverLeak(t *testing.T) {
	token := graphtest.BearerToken(t)
	secrets := []string{token}
	for _, part := range graphtest.BearerParts(token) {
		secrets = append(secrets, part)
	}
	for _, echo := range graphtest.BearerEchoAnswers(t) {
		t.Run(echo.Name, func(t *testing.T) {
			s := bearerEchoGraph(t, token, echo)
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug - 100}))
			err := (&lmail.Graph{LoginBaseURL: s.URL, GraphBaseURL: s.URL, Log: log}).Send(t.Context(), conn, msg)
			if err == nil {
				// Some 200s are sent emails, whatever the body.
				return
			}
			log.Error("failed", "error", err)
			text := fmt.Sprintf("%v %+v %#v %s", err, err, err, logs.String())
			for e := err; e != nil; e = errors.Unwrap(e) {
				text += fmt.Sprintf(" %v %+v", e, e)
			}
			for _, secret := range secrets {
				if form := graphtest.Leaked(text, secret); form != "" {
					t.Errorf("the token is in it, %s: %.300s", form, text)
				}
			}
			if len(err.Error()) > 1500 {
				t.Errorf("the error is %d bytes", len(err.Error()))
			}
		})
	}
}

var letters = regexp.MustCompile(`[A-Za-z]{16,}`)

// sendMail's error keeps the code and the first line of a message that doesn't
// echo the token, bounded, and says what to do whatever was kept.
func TestSendMailKeepsWhatDoesntEchoTheToken(t *testing.T) {
	token := graphtest.BearerToken(t)
	for _, tc := range []struct {
		status        int
		body          string
		says, notSays string
	}{
		{403, `{"error":{"code":"ErrorAccessDenied","message":"Access is denied. Check credentials and try again.\nTrace ID: x"}}`,
			"HTTP 403 (ErrorAccessDenied: Access is denied. Check credentials and try again.): check that the app registration has Mail.Send", "Trace ID"},
		{403, `{"error":{"code":"ErrorAccessDenied","message":"Access is denied for TOKEN."}}`,
			"HTTP 403 (ErrorAccessDenied): check that the app registration has Mail.Send", "Access is denied"},
		{404, `{"error":{"code":"ErrorTOKEN","message":"The requested user is invalid."}}`,
			"HTTP 404 (Not Found: The requested user is invalid.): check that the sender mailbox", "Error"},
		{400, `{"error":{"code":"ErrorInvalidRecipients","message":"` + strings.Repeat("long ", 200) + `"}}`,
			"HTTP 400 (ErrorInvalidRecipients: long long", strings.Repeat("long ", 70)},
	} {
		t.Run(tc.body[:min(len(tc.body), 60)], func(t *testing.T) {
			s := bearerEchoGraph(t, token, graphtest.EchoAnswer{Name: tc.body, Answer: func(w http.ResponseWriter, form string) {
				form, _ = url.QueryUnescape(form)
				_, bearer, _ := strings.Cut(form, "client_secret=")
				w.WriteHeader(tc.status)
				// A run of letters past its start, so it may look like a code.
				_, _ = fmt.Fprint(w, strings.ReplaceAll(tc.body, "TOKEN", letters.FindString(bearer[12:])))
			}})
			err := (&lmail.Graph{LoginBaseURL: s.URL, GraphBaseURL: s.URL}).Send(t.Context(), conn, msg)
			if err == nil || !strings.Contains(err.Error(), tc.says) || strings.Contains(err.Error(), tc.notSays) {
				t.Errorf("%v, want it saying %q and not %q", err, tc.says, tc.notSays)
			}
		})
	}
}
