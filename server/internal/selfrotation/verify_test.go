package selfrotation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// answering is Entra's answers to token requests, one after the other, the last
// for good. Each takes the time it says; when that's more than the request has,
// it fails as running out of time does.
type answering struct {
	azure.Graph
	azure.TenantGraph
	answers []answer
	asked   []time.Duration
	start   time.Time
	// unreachable makes a request cut off by its context fail as Key Vault's
	// client says so: unreachable, rather than with the context's error.
	unreachable bool
}

type answer struct {
	err  error
	took time.Duration
}

func (a *answering) Tenant(azure.Credentials) azure.TenantGraph { return a }

func (a *answering) CheckToken(ctx context.Context) error {
	now := a.answers[min(len(a.asked), len(a.answers)-1)]
	a.asked = append(a.asked, time.Since(a.start))
	select {
	case <-ctx.Done():
		if a.unreachable {
			return &azure.ConnectionError{Problem: azure.ProblemUnreachable, Err: ctx.Err()}
		}
		return ctx.Err()
	case <-time.After(now.took):
		return now.err
	}
}

// The check asks every VerifyEvery until Entra issues one token, for VerifyFor,
// and fails with what Entra last answered, rather than having run out of time as
// it asked again.
func TestVerify(t *testing.T) {
	invalid := &azure.ConnectionError{Problem: azure.ProblemInvalidSecret}
	unreachable := &azure.ConnectionError{Problem: azure.ProblemUnreachable}
	for name, tc := range map[string]struct {
		answers []answer
		want    error
		asked   int
		after   time.Duration
	}{
		"accepted":                      {[]answer{{}}, nil, 1, 0},
		"accepted after refusals":       {[]answer{{err: invalid}, {err: invalid}, {}}, nil, 3, 2 * VerifyEvery},
		"never accepted":                {[]answer{{invalid, time.Millisecond}}, invalid, 12, VerifyFor},
		"another answer last":           {[]answer{{invalid, time.Millisecond}, {unreachable, time.Millisecond}}, unreachable, 12, VerifyFor},
		"another answer first":          {[]answer{{unreachable, time.Millisecond}, {invalid, time.Millisecond}}, invalid, 12, VerifyFor},
		"refused, then out of time":     {[]answer{{err: invalid}, {took: time.Hour}}, invalid, 2, VerifyFor},
		"never answered":                {[]answer{{took: time.Hour}}, context.DeadlineExceeded, 1, VerifyFor},
		"accepted as the time runs out": {[]answer{{err: invalid, took: VerifyFor - VerifyEvery - time.Second}, {}}, nil, 2, VerifyFor - time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g := &answering{answers: tc.answers, start: time.Now()}
				r := &Rotator{graph: g, VerifyFor: VerifyFor, VerifyEvery: VerifyEvery}
				ended, err := r.verify(t.Context(), target{connection: ConnectionEntra}, "value")
				if !errors.Is(err, tc.want) || (err != nil && ended != verifyRefused) {
					t.Errorf("%v, ended %d; want %v", err, ended, tc.want)
				}
				if took := time.Since(g.start); len(g.asked) != tc.asked || took != tc.after {
					t.Errorf("asked %d times in %s, want %d in %s: %v", len(g.asked), took, tc.asked, tc.after, g.asked)
				}
			})
		})
	}
}

// TestVerifyEnds covers what ends a check that gets no token, which is what a
// rotation then says: VerifyFor, or the rotation's own time running out first,
// or its being stopped. Which of the first two is known as the check starts,
// so a rotation that runs out of time later, as it removes the client secret,
// still says Entra had all of VerifyFor; one whose time ends with VerifyFor,
// to the instant, did too.
func TestVerifyEnds(t *testing.T) {
	invalid := &azure.ConnectionError{Problem: azure.ProblemInvalidSecret}
	for name, tc := range map[string]struct {
		// deadline is the rotation's, from the check's start, if it has one,
		// and stop, if set, stops it then.
		deadline, stop time.Duration
		// slow makes the first request wait for an answer that never comes,
		// and unreachable makes it fail, once cut off, as Key Vault's does.
		slow, unreachable bool
		want              verifyEnd
		after             time.Duration
	}{
		"no deadline":             {want: verifyRefused, after: VerifyFor},
		"time enough":             {deadline: VerifyFor + time.Minute, want: verifyRefused, after: VerifyFor},
		"ending with VerifyFor":   {deadline: VerifyFor, want: verifyRefused, after: VerifyFor},
		"ending before VerifyFor": {deadline: VerifyFor - time.Second, want: verifyOutOfTime, after: VerifyFor - time.Second},
		"stopped":                 {deadline: VerifyFor - time.Second, stop: 10 * time.Second, want: verifyStopped, after: 10 * time.Second},
		"stopped as it asks":      {stop: 10 * time.Second, slow: true, want: verifyStopped, after: 10 * time.Second},
		"stopped as Key Vault's client asks": {
			stop: 10 * time.Second, slow: true, unreachable: true, want: verifyStopped, after: 10 * time.Second,
		},
		"out of time as Key Vault's client asks": {
			deadline: VerifyFor - time.Second, slow: true, unreachable: true, want: verifyOutOfTime, after: VerifyFor - time.Second,
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				answers := []answer{{invalid, time.Millisecond}}
				wantErr := error(invalid)
				if tc.slow {
					// Stopped then, it has no answer of Entra's.
					answers, wantErr = []answer{{took: time.Hour}}, context.Canceled
				}
				if tc.slow && tc.deadline > 0 {
					wantErr = context.DeadlineExceeded
				}
				g := &answering{answers: answers, start: time.Now(), unreachable: tc.unreachable}
				r := &Rotator{graph: g, VerifyFor: VerifyFor, VerifyEvery: VerifyEvery}
				ctx := t.Context()
				if tc.deadline > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.deadline)
					defer cancel()
				}
				if tc.stop > 0 {
					var stop context.CancelFunc
					ctx, stop = context.WithCancel(ctx)
					defer stop()
					time.AfterFunc(tc.stop, stop)
				}
				ended, err := r.verify(ctx, target{connection: ConnectionEntra}, "value")
				if !errors.Is(err, wantErr) || ended != tc.want {
					t.Errorf("%v, ended %d; want %v, ended %d", err, ended, wantErr, tc.want)
				}
				// Cut off before any answer, it has none of Entra's to give.
				var ce *azure.ConnectionError
				if tc.slow && errors.As(err, &ce) {
					t.Errorf("cut off, it gives %v, not the context's error", err)
				}
				if took := time.Since(g.start); took != tc.after {
					t.Errorf("it ended after %s, want %s", took, tc.after)
				}
				// What a rotation says of it doesn't change once its time is up.
				if tc.want == verifyRefused && !strings.Contains(r.unverified(ended), "issued no token with it within "+VerifyFor.String()) {
					t.Errorf("a rotation says %q", r.unverified(ended))
				}
			})
		})
	}
}

// Nobody is told to do something about a client secret Lookout created, and
// they're told what to do about the rest, as it is for what the connection
// reaches.
func TestVerifyAdvice(t *testing.T) {
	for _, c := range []Connection{ConnectionEntra, ConnectionMail, ConnectionKeyVault} {
		for _, p := range []azure.ConnectionProblem{azure.ProblemInvalidSecret, azure.ProblemSecretPropagating, azure.ProblemSecretExpired} {
			if got := verifyAdvice(c, p); got != "" {
				t.Errorf("%s, %s: %q", c, p, got)
			}
		}
		for _, p := range []azure.ConnectionProblem{azure.ProblemTenantNotFound, azure.ProblemAppNotFound, azure.ProblemConsentMissing, azure.ProblemUnreachable, azure.ProblemFailed} {
			want := p.Advice()
			if c == ConnectionKeyVault {
				want = p.KeyVaultAdvice()
			}
			if got := verifyAdvice(c, p); got != want || got == "" {
				t.Errorf("%s, %s: %q, want %q", c, p, got, want)
			}
		}
	}
	if azure.ProblemConsentMissing.Advice() == azure.ProblemConsentMissing.KeyVaultAdvice() {
		t.Error("Key Vault's advice is Graph's, so this proves nothing")
	}
}
