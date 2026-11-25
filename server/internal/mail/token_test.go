package mail_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	lmail "github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

// mailTenant is Entra and Graph, as a transport, for tests whose clock only
// moves as they wait (synctest). Its tokens carry whether Mail.Send was
// granted as they were issued.
type mailTenant struct {
	mu      sync.Mutex
	granted bool
	// issued is whether Mail.Send was granted as each token was: token n's at
	// n-1.
	issued []bool
	asked  int
	// sends are the sendMail requests, and sent the emails accepted.
	sends []string
	sent  []string
	// tokenCode, if set, is the token endpoint's error.
	tokenCode int
	// sendCode, if set, is sendMail's error, and sendErr its failure to
	// answer.
	sendCode int
	sendErr  error
	// slow is how long each answer takes.
	slow time.Duration
	// deadlines are each request's, in order.
	deadlines []time.Time
	// held, if set, holds back sendMail's answers to token 1 until it's
	// closed.
	held chan struct{}
}

func (m *mailTenant) RoundTrip(r *http.Request) (*http.Response, error) {
	ctx := r.Context()
	body, _ := io.ReadAll(r.Body)
	deadline, _ := ctx.Deadline()
	m.mu.Lock()
	m.deadlines = append(m.deadlines, deadline)
	isToken := strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token")
	if isToken {
		m.asked++
	}
	auth := r.Header.Get("Authorization")
	held := m.held
	if isToken || auth != "Bearer token-1" {
		held = nil
	}
	m.mu.Unlock()
	if held != nil {
		<-held
	}
	if m.slow > 0 {
		select {
		case <-time.After(m.slow):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	answer := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}
	if isToken {
		if m.tokenCode != 0 {
			return answer(m.tokenCode, `{"error":"invalid_client","error_description":"AADSTS7000222: expired"}`)
		}
		m.issued = append(m.issued, m.granted)
		return answer(http.StatusOK, fmt.Sprintf(`{"access_token":"token-%d","token_type":"Bearer","expires_in":3600}`, len(m.issued)))
	}
	raw, _ := base64.StdEncoding.DecodeString(string(body))
	m.sends = append(m.sends, string(raw))
	var n int
	_, _ = fmt.Sscanf(auth, "Bearer token-%d", &n)
	switch {
	case m.sendErr != nil:
		return nil, m.sendErr
	case m.sendCode != 0:
		return answer(m.sendCode, `{"error":{"code":"Some_Error","message":"no"}}`)
	case n < 1 || n > len(m.issued):
		return answer(http.StatusUnauthorized, `{"error":{"code":"InvalidAuthenticationToken","message":"no"}}`)
	case !m.issued[n-1]:
		return answer(http.StatusForbidden, `{"error":{"code":"ErrorAccessDenied","message":"Access is denied."}}`)
	}
	m.sent = append(m.sent, string(raw))
	return answer(http.StatusAccepted, "")
}

func (m *mailTenant) grant() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.granted = true
}

func (m *mailTenant) requireCounts(t *testing.T, tokens, sends, sent int) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.asked != tokens || len(m.sends) != sends || len(m.sent) != sent {
		t.Fatalf("%d token requests, %d sendMail requests and %d emails sent; want %d, %d and %d", m.asked, len(m.sends), len(m.sent), tokens, sends, sent)
	}
}

const mailTimeout = 30 * time.Second

func (m *mailTenant) graph() *lmail.Graph {
	return &lmail.Graph{HTTPClient: &http.Client{Transport: m, Timeout: mailTimeout}}
}

// requireRefused fails the test unless err is Graph's refusal, as reported.
func requireRefused(t *testing.T, err error) {
	t.Helper()
	if err == nil || !lmail.IsPermanent(err) || !strings.Contains(err.Error(), "HTTP 403 (ErrorAccessDenied") {
		t.Fatalf("err = %v, want Graph's refusal, permanent", err)
	}
}

// mailWithOldToken returns a tenant and a Graph that holds its token 1, from
// before Mail.Send was granted, which is age old.
func mailWithOldToken(t *testing.T, age time.Duration) (*mailTenant, *lmail.Graph) {
	t.Helper()
	m := &mailTenant{granted: true}
	g := m.graph()
	if err := g.Send(t.Context(), conn, msg); err != nil {
		t.Fatal(err)
	}
	m.issued[0], m.granted = false, false
	m.sends, m.sent = nil, nil
	time.Sleep(age)
	return m, g
}

// An email refused with an old token is sent, once, by the same Send, with a
// new token. Nothing else would send it: a refusal is permanent.
func TestGraphSendsARefusedEmailWithANewToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, g := mailWithOldToken(t, 2*time.Minute)
		m.grant()
		if err := g.Send(t.Context(), conn, msg); err != nil {
			t.Fatalf("Send: %v", err)
		}
		m.requireCounts(t, 2, 2, 1)
		if m.sends[0] != m.sends[1] {
			t.Error("the retry sent another message than the one refused")
		}
		// The new token is kept.
		if err := g.Send(t.Context(), conn, msg); err != nil {
			t.Fatal(err)
		}
		m.requireCounts(t, 2, 3, 2)
	})
}

// A refused token is renewed, and the email sent again, only if it's over a
// minute old. Refused again, the email fails as ever, after one retry.
func TestGraphRetriesARefusedEmailOnceAndOnlyWithAnOldToken(t *testing.T) {
	for _, tc := range []struct {
		age           time.Duration
		tokens, sends int
	}{
		{0, 1, 1}, {time.Minute, 1, 1}, {time.Minute + time.Nanosecond, 2, 2}, {30 * time.Minute, 2, 2},
	} {
		t.Run(tc.age.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, g := mailWithOldToken(t, tc.age)
				requireRefused(t, g.Send(t.Context(), conn, msg))
				m.requireCounts(t, tc.tokens, tc.sends, 0)
				// The token refused last is dropped, a retry's too, so the
				// next email gets another.
				m.grant()
				if err := g.Send(t.Context(), conn, msg); err != nil {
					t.Fatal(err)
				}
				m.requireCounts(t, tc.tokens+1, tc.sends+1, 1)
			})
		})
	}
	// However long the retry itself takes.
	t.Run("the new token grows old too", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			m, _ := mailWithOldToken(t, 0)
			m.slow = 2 * time.Minute
			g := &lmail.Graph{HTTPClient: &http.Client{Transport: m}}
			requireRefused(t, g.Send(t.Context(), conn, msg))
			m.requireCounts(t, 3, 2, 0)
		})
	})
}

// Only a refusal is retried: after any other failure, Graph may have sent the
// email, however old the token.
func TestGraphNeverRetriesAnEmailThatMayHaveBeenSent(t *testing.T) {
	type failure struct {
		code int
		err  error
	}
	for name, f := range map[string]failure{
		"no answer": {err: errors.New("connection reset by peer")},
		"400":       {code: http.StatusBadRequest},
		"404":       {code: http.StatusNotFound},
		"408":       {code: http.StatusRequestTimeout},
		"429":       {code: http.StatusTooManyRequests},
		"500":       {code: http.StatusInternalServerError},
		"502":       {code: http.StatusBadGateway},
		"503":       {code: http.StatusServiceUnavailable},
		"504":       {code: http.StatusGatewayTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, g := mailWithOldToken(t, 30*time.Minute)
				m.sendCode, m.sendErr = f.code, f.err
				if err := g.Send(t.Context(), conn, msg); err == nil {
					t.Fatal("Send succeeded")
				}
				m.requireCounts(t, 1, 1, 0)
			})
		})
	}
}

// Emails that wait for one token request share its failure, rather than each
// wait for one of their own. It isn't kept for later ones.
func TestGraphSharesATokenFailureWithThoseWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const emails = 5
		m := &mailTenant{granted: true, slow: 25 * time.Second, tokenCode: http.StatusServiceUnavailable}
		g := m.graph()
		start := time.Now()
		errs := make(chan error, emails)
		for range emails {
			go func() { errs <- g.Send(t.Context(), conn, msg) }()
		}
		for range emails {
			if err := <-errs; err == nil || lmail.IsPermanent(err) {
				t.Errorf("err = %v, want a temporary one", err)
			}
		}
		if took := time.Since(start); took != m.slow {
			t.Errorf("the emails took %s, want %s", took, m.slow)
		}
		m.requireCounts(t, 1, 0, 0)
		m.tokenCode = 0
		if err := g.Send(t.Context(), conn, msg); err != nil {
			t.Fatal(err)
		}
		m.requireCounts(t, 2, 1, 1)
	})
}

// An email whose own ctx ends its token request fails alone: one that waited
// for it asks again.
func TestGraphTokenRequestEndedByItsCallerFailsNobodyElse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &mailTenant{granted: true, slow: 25 * time.Second}
		g := m.graph()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		first, second := make(chan error, 1), make(chan error, 1)
		go func() { first <- g.Send(ctx, conn, msg) }()
		synctest.Wait()
		go func() { second <- g.Send(t.Context(), conn, msg) }()
		if err := <-first; !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the first: %v, want its deadline", err)
		}
		if err := <-second; err != nil {
			t.Errorf("the second: %v", err)
		}
		m.requireCounts(t, 2, 1, 1)
	})
}

// A refused token is dropped however new it is: the refused email is lost, so
// the next one, which may come once Entra's tokens carry a grant, mustn't be
// refused with the same one.
func TestGraphDropsARefusedTokenHoweverNew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, g := mailWithOldToken(t, 5*time.Second)
		requireRefused(t, g.Send(t.Context(), conn, msg))
		m.requireCounts(t, 1, 1, 0)
		m.grant()
		if err := g.Send(t.Context(), conn, msg); err != nil {
			t.Fatal(err)
		}
		m.requireCounts(t, 2, 2, 1)
	})
}

// Emails refused at the same time, all with one token, share one new one,
// and are each sent once. One refused later, with the same old token, doesn't
// drop the new one.
func TestGraphConcurrentRefusalsShareOneTokenRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const emails = 20
		m, g := mailWithOldToken(t, 2*time.Minute)
		m.grant()
		m.slow = time.Second
		m.held = make(chan struct{})
		errs := make(chan error, emails+1)
		send := func() { errs <- g.Send(t.Context(), conn, msg) }
		for range emails {
			go send()
		}
		synctest.Wait()
		first := m.held
		m.mu.Lock()
		m.held = make(chan struct{})
		late := m.held
		m.mu.Unlock()
		go send()
		synctest.Wait()
		close(first)
		for range emails {
			if err := <-errs; err != nil {
				t.Error(err)
			}
		}
		m.requireCounts(t, 2, 2*emails, emails)
		close(late)
		if err := <-errs; err != nil {
			t.Error(err)
		}
		if err := g.Send(t.Context(), conn, msg); err != nil {
			t.Error(err)
		}
		m.requireCounts(t, 2, 2*emails+3, emails+2)
	})
}

// When Entra fails the new token's request, the email fails as that does: for
// good if Entra refuses the client secret, and otherwise to be tried later.
func TestGraphRenewalThatEntraFails(t *testing.T) {
	for code, permanent := range map[int]bool{http.StatusUnauthorized: true, http.StatusServiceUnavailable: false} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, g := mailWithOldToken(t, 2*time.Minute)
				m.tokenCode = code
				err := g.Send(t.Context(), conn, msg)
				if err == nil || lmail.IsPermanent(err) != permanent || !strings.Contains(err.Error(), "token") || strings.Contains(err.Error(), canary) {
					t.Errorf("err = %v, permanent %v; want the token request's, %v", err, lmail.IsPermanent(err), permanent)
				}
				m.requireCounts(t, 2, 1, 0)
			})
		})
	}
}

// A retry makes a Send take no longer than it could without: a token request
// and a sendMail, at their slowest. Someone who waits on a test email sets a
// deadline of their own, which the retry keeps to too.
func TestGraphRetryKeepsToOneDeadline(t *testing.T) {
	t.Run("without the caller's", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			m, g := mailWithOldToken(t, 2*time.Minute)
			m.slow = 25 * time.Second
			start := time.Now()
			err := g.Send(t.Context(), conn, msg)
			if !errors.Is(err, context.DeadlineExceeded) || lmail.IsPermanent(err) {
				t.Errorf("err = %v, want a deadline, which is temporary", err)
			}
			if took := time.Since(start); took != 2*mailTimeout {
				t.Errorf("Send took %s, want it to end after %s", took, 2*mailTimeout)
			}
		})
	})
	t.Run("the caller's", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			m, g := mailWithOldToken(t, 2*time.Minute)
			m.grant()
			m.deadlines = nil
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			if err := g.Send(ctx, conn, msg); err != nil {
				t.Fatal(err)
			}
			want, _ := ctx.Deadline()
			if len(m.deadlines) != 3 {
				t.Fatalf("%d requests, want a sendMail, a token and a sendMail", len(m.deadlines))
			}
			for i, d := range m.deadlines {
				if !d.Equal(want) {
					t.Errorf("request %d's deadline is %s, want the caller's, %s", i, d, want)
				}
			}
		})
	})
	// Waiting for another email's token request ends with the caller too.
	t.Run("waiting for a token", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			m := &mailTenant{granted: true, slow: 25 * time.Second}
			g := m.graph()
			first := make(chan error, 1)
			go func() { first <- g.Send(t.Context(), conn, msg) }()
			synctest.Wait()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			start := time.Now()
			if err := g.Send(ctx, conn, msg); !errors.Is(err, context.DeadlineExceeded) || lmail.IsPermanent(err) {
				t.Errorf("err = %v, want a deadline, which is temporary", err)
			}
			if took := time.Since(start); took != 10*time.Second {
				t.Errorf("Send took %s, want 10s", took)
			}
			if err := <-first; err != nil {
				t.Error(err)
			}
			m.requireCounts(t, 1, 1, 1)
		})
	})
}
