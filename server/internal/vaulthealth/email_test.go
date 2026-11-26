package vaulthealth

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// TestQuiet pins how long what flaps is quiet for, as decided (#255).
func TestQuiet(t *testing.T) {
	t.Parallel()
	if QuietAfterRecovery != 24*time.Hour {
		t.Error("it isn't 24 hours")
	}
}

// TestDecide covers every combination of what a check found, what was emailed
// before it, whose cause it is, and when.
func TestDecide(t *testing.T) {
	t.Parallel()
	now := time.Now()
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	problem := "forbidden"
	states := map[string]State{
		"never checked": {},
		"healthy":       {TestedAt: &now},
		"retrying":      {TestedAt: &now, Problem: &problem, FirstFailure: &now},
		"deciding":      {TestedAt: &now, Problem: &problem},
		"failing":       {TestedAt: &now, Problem: &problem, FirstFailure: ago(2 * time.Hour), Since: ago(time.Hour)},
		// As an api from before failing_since leaves it: the test passed.
		"leftover": {TestedAt: &now, Since: ago(time.Hour)},
	}
	for what, s := range states {
		for _, emailed := range []bool{false, true} {
			for _, recovered := range []*time.Time{nil, &now, ago(QuietAfterRecovery - time.Nanosecond), ago(QuietAfterRecovery), ago(25 * time.Hour)} {
				for _, folded := range []bool{false, true} {
					e := Emailed{RecoveredAt: recovered}
					if emailed {
						e.Since = ago(3 * time.Hour)
					}
					quiet := recovered != nil && now.Sub(*recovered) < QuietAfterRecovery
					want := NoEmail
					switch {
					case what == "failing" && !emailed && !folded && !quiet:
						want = EmailFailing
					case (what == "healthy" || what == "leftover") && emailed:
						want = EmailRecovered
					}
					got := Decide(s, e, folded)
					if got != want {
						t.Errorf("%s, emailed %t, recovered %v, folded %t: %d, want %d", what, emailed, recovered, folded, got, want)
					}
					after := e.After(got, s)
					switch got {
					case EmailFailing:
						if !same(after.Since, s.Since) || !same(after.RecoveredAt, recovered) {
							t.Errorf("after it's failing: %+v", after)
						}
					case EmailRecovered:
						if after.Since != nil || !same(after.RecoveredAt, &now) {
							t.Errorf("after it works again: %+v", after)
						}
					default:
						if after != e {
							t.Errorf("after none: %+v", after)
						}
					}
					// Whatever was sent, the same check sends nothing more.
					if got != NoEmail && Decide(s, after, folded) != NoEmail {
						t.Errorf("%s: sent again", what)
					}
				}
			}
		}
	}
}

// TestEmails covers which vaults may send the email that they're failing: not
// while Entra gives their connection no token, which its own email covers.
func TestEmails(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for _, tc := range []struct {
		problem string
		noToken bool
		want    bool
	}{
		{"", false, true}, {"forbidden", false, true}, {"unreachable", false, true}, {"not_allowed", false, true},
		{"connection", false, true}, {"connection", true, false}, {"client_secret_unreadable", true, false},
	} {
		v := Vault{State: State{TestedAt: &now}, NoToken: tc.noToken}
		if tc.problem != "" {
			v.Problem = &tc.problem
		}
		if v.Emails() != tc.want {
			t.Errorf("%s, no token %t: %t", tc.problem, tc.noToken, !tc.want)
		}
	}
}

func TestHeldBack(t *testing.T) {
	t.Parallel()
	now := time.Now()
	e := Emailed{RecoveredAt: &now}
	for since, want := range map[time.Duration]bool{0: true, QuietAfterRecovery - 1: true, QuietAfterRecovery: false, 48 * time.Hour: false} {
		if got := e.HeldBack(now.Add(since)); (got != nil) != want || (want && !got.Equal(now)) {
			t.Errorf("failing %s after: %v", since, got)
		}
	}
	if (Emailed{}).HeldBack(now) != nil {
		t.Error("held back for nothing")
	}
}

func TestRecoveredAt(t *testing.T) {
	t.Parallel()
	now, before := time.Now(), time.Now().Add(-time.Hour)
	problem := "forbidden"
	s := State{TestedAt: &now}
	if !RecoveredAt(State{TestedAt: &before, Problem: &problem}, s).Equal(now) || !RecoveredAt(State{}, s).Equal(now) {
		t.Error("it isn't the check that passed")
	}
	// An older Lookout's passed first.
	if !RecoveredAt(State{TestedAt: &before}, s).Equal(before) {
		t.Error("it isn't the first check that passed")
	}
}

// TestCauses covers the words for every problem there is: each is a sentence, or
// more, of the vault or the connection, by that name, in the present and the
// past. One that rotations may not fail for doesn't say that they do.
func TestCauses(t *testing.T) {
	t.Parallel()
	sentences := func(p, noun string, c Cause) {
		t.Helper()
		for _, s := range []string{c.Is, c.Was} {
			if !strings.HasSuffix(s, ".") || !strings.Contains(s, noun) || strings.Contains(s, "'") || strings.HasPrefix(s, "It ") || strings.HasPrefix(s, "Its ") {
				t.Errorf("%s: %q", p, s)
			}
		}
		if c.Is == c.Was {
			t.Errorf("%s: the same, present and past: %q", p, c.Is)
		}
	}
	// FromRotation's, and those without a call: what a rotation into it fails for too.
	mayNot := []string{"deleted_secret", "failed", "too_many_versions", "new"}
	for _, p := range append(azureProblems(t, "KeyVaultProblem"), "not_allowed", "client_secret_unreadable", "new") {
		c := CauseOfVault(p)
		sentences(p, "vault", c)
		if a := c.Advice("the Entra connection of Contoso"); strings.Contains(a, "%") || strings.Contains(a, "try again") || !strings.HasSuffix(a, ".") {
			t.Errorf("%s: advice %q", p, a)
		}
		if c.Stops == slices.Contains(mayNot, p) {
			t.Errorf("%s: rotations fail for it: %t", p, c.Stops)
		}
		if works, ok := FromRotation(&azure.KeyVaultError{Problem: azure.KeyVaultProblem(p)}); ok && !works && !c.Stops {
			t.Errorf("%s: a rotation that finds it fails", p)
		}
	}
	for _, p := range append(azureProblems(t, "ConnectionProblem"), "new") {
		c := CauseOfConnection(p)
		sentences(p, "connection", c)
		for _, page := range []string{"try again", "here", "this client ID", "%", "'"} {
			if a := c.Advice(""); strings.Contains(a, page) || !strings.HasSuffix(a, ".") {
				t.Errorf("%s: advice %q", p, a)
			}
		}
		if !c.Stops {
			t.Errorf("%s: its vaults are reached without a token", p)
		}
	}
}

func TestEffects(t *testing.T) {
	t.Parallel()
	sure, unsure := CauseOfVault("forbidden"), CauseOfVault("failed")
	for _, tc := range []struct {
		what string
		got  Effect
		want Effect
	}{
		{"bindings", EffectOnVault(sure, 2), Effect{
			Verdict: "Fix it: rotations into it fail", Stops: "Rotations into the vault fail until this is fixed.",
			Writes: "2 Rotation bindings write to it.", Recovered: rotationsResume,
		}},
		{"one, and it may fail", EffectOnVault(unsure, 1), Effect{
			Verdict: "Fix it: rotations into it may fail", Stops: "Rotations into the vault may fail until this is fixed.",
			Writes: "1 Rotation binding writes to it.", Recovered: checksPass,
		}},
		{"none", EffectOnVault(sure, 0), Effect{
			Verdict: "Fix it: rotations into it would fail", Stops: "No Rotation binding is on the vault now; a rotation into it would fail until this is fixed.",
			Recovered: checksPass,
		}},
		{"none, and it may fail", EffectOnVault(unsure, 0), Effect{
			Verdict: "Fix it: rotations into it may fail", Stops: "No Rotation binding is on the vault now; a rotation into it may fail until this is fixed.",
			Recovered: checksPass,
		}},
		{"a connection's vaults", EffectOnConnection(3, 7, 0), Effect{
			Verdict: "Fix it: its 3 vaults are out of reach",
			Stops:   "The connection’s 3 Registered vaults are out of reach, so rotations into them fail until this is fixed.",
			Writes:  "7 Rotation bindings write to its vaults.", Recovered: rotationsResume,
		}},
		{"and unregistered ones", EffectOnConnection(1, 3, 2), Effect{
			Verdict: "Fix it: its vault is out of reach",
			Stops: "The connection’s Registered vault is out of reach, so rotations into it fail until this is fixed. " +
				"Rotations into unregistered vaults that Lookout reaches with the connection fail too.",
			Writes: "3 Rotation bindings use the connection.", Recovered: rotationsResume,
		}},
		{"of which only those have bindings", EffectOnConnection(2, 2, 2), Effect{
			Verdict: "Fix it: its 2 vaults are out of reach",
			Stops: "The connection’s 2 Registered vaults are out of reach, so a rotation into them would fail until this is fixed. " +
				"Rotations into unregistered vaults that Lookout reaches with the connection fail too.",
			Writes: "2 Rotation bindings use the connection.", Recovered: rotationsResume,
		}},
		{"only unregistered ones", EffectOnConnection(0, 1, 1), Effect{
			Verdict: "Fix it: rotations that use it fail",
			Stops:   "Rotations into the unregistered vaults that Lookout reaches with the connection fail until this is fixed.",
			Writes:  "1 Rotation binding uses the connection.", Recovered: rotationsResume,
		}},
		{"one vault", EffectOnConnection(1, 1, 0), Effect{
			Verdict: "Fix it: its vault is out of reach", Stops: "The connection’s Registered vault is out of reach, so rotations into it fail until this is fixed.",
			Writes: "1 Rotation binding writes to its vault.", Recovered: rotationsResume,
		}},
		{"vaults without bindings", EffectOnConnection(1, 0, 0), Effect{
			Verdict: "Fix it: its vault is out of reach", Stops: "The connection’s Registered vault is out of reach, so a rotation into it would fail until this is fixed.",
			Recovered: checksPass,
		}},
		{"nothing", EffectOnConnection(0, 0, 0), Effect{
			Verdict: "Fix it before you need it", Stops: "Lookout reaches no vault with the connection now, so no rotation fails for this.", Recovered: checksPass,
		}},
	} {
		if hasResume := tc.got.Resume != ""; hasResume != (tc.want.Writes != "") {
			t.Errorf("%s: resumes %q", tc.what, tc.got.Resume)
		}
		tc.got.Resume = ""
		if tc.got != tc.want {
			t.Errorf("%s:\n%+v\nwant\n%+v", tc.what, tc.got, tc.want)
		}
	}
}
