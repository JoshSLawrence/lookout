package selfrotation

import (
	"context"
	"errors"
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
				err := r.verify(t.Context(), target{connection: ConnectionEntra}, "value")
				if !errors.Is(err, tc.want) {
					t.Errorf("%v, want %v", err, tc.want)
				}
				if took := time.Since(g.start); len(g.asked) != tc.asked || took != tc.after {
					t.Errorf("asked %d times in %s, want %d in %s: %v", len(g.asked), took, tc.asked, tc.after, g.asked)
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
