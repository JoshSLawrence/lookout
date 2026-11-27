package vaulthealth

import (
	"strings"
	"testing"
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// everySyncProblem is every problem a sync of an Entra connection can be
// stored with.
var everySyncProblem = []string{
	string(azure.ProblemInvalidSecret), string(azure.ProblemSecretPropagating), string(azure.ProblemSecretExpired),
	string(azure.ProblemTenantNotFound), string(azure.ProblemAppNotFound), string(azure.ProblemConsentMissing),
	string(azure.ProblemUnreachable), string(azure.ProblemFailed), string(azure.ProblemClientSecretUnreadable), ProblemSyncStopped,
}

// TestOfSync classifies what syncs find as the owner approved (#263): what a
// person has to fix makes the connection failing at once, what may pass (Entra or
// Microsoft Graph unreachable, throttled, a stopped sync) only after
// RetryAfterFailure, and a client secret that's propagating, or was just saved,
// never.
func TestOfSync(t *testing.T) {
	t.Parallel()
	want := map[string]Class{
		string(azure.ProblemInvalidSecret):          Refused,
		string(azure.ProblemSecretPropagating):      Passes,
		string(azure.ProblemSecretExpired):          Definite,
		string(azure.ProblemTenantNotFound):         Definite,
		string(azure.ProblemAppNotFound):            Definite,
		string(azure.ProblemConsentMissing):         Definite,
		string(azure.ProblemClientSecretUnreadable): Definite,
		string(azure.ProblemUnreachable):            MayPass,
		string(azure.ProblemFailed):                 MayPass,
		ProblemSyncStopped:                          MayPass,
		"something new":                             MayPass,
	}
	for p, class := range want {
		if o := OfSync(p); o.Problem != p || o.Class != class || o.NoToken {
			t.Errorf("%s: %+v, want class %d", p, o, class)
		}
	}

	// Run through Next as the syncer does, a minute apart.
	saved := time.Now().Add(-24 * time.Hour)
	failingAfter := func(p string, saved time.Time) time.Duration {
		var s State
		start := time.Now()
		for m := range 40 {
			at := start.Add(time.Duration(m) * time.Minute)
			s = Next(s, OfSync(p), saved, at)
			if s.FailingSince() != nil {
				return at.Sub(start)
			}
		}
		return -1
	}
	for _, p := range everySyncProblem {
		got := failingAfter(p, saved)
		switch want[p] {
		case Definite, Refused:
			if got != 0 {
				t.Errorf("%s: failing after %s, want at once", p, got)
			}
		case MayPass:
			if got != RetryAfterFailure {
				t.Errorf("%s: failing after %s, want %s", p, got, RetryAfterFailure)
			}
		case Passes:
			if got >= 0 {
				t.Errorf("%s: failing after %s, want never", p, got)
			}
		}
	}
	// A client secret refused as it was just saved decides nothing until
	// JustSavedFor is over.
	if got := failingAfter(string(azure.ProblemInvalidSecret), time.Now().Add(-time.Minute)); got != JustSavedFor-time.Minute {
		t.Errorf("a just-saved client secret, refused: failing after %s, want %s", got, JustSavedFor-time.Minute)
	}
	// One sync that fails between ones that pass never makes it failing, however
	// often.
	var s State
	at := time.Now()
	for range 100 {
		s = Next(s, OfSync(ProblemSyncStopped), saved, at)
		at = at.Add(9 * time.Minute)
		if s.FailingSince() != nil {
			t.Fatal("a sync that failed once between ones that passed made it failing")
		}
		s = Next(s, Passed, saved, at)
		at = at.Add(time.Minute)
	}
}

// TestEntraAt covers which part an Entra connection's email is about.
func TestEntraAt(t *testing.T) {
	t.Parallel()
	now := time.Now()
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	p := func(s string) *string { return &s }
	failing := func(problem string, since time.Duration) State {
		return State{TestedAt: ago(0), Problem: p(problem), FirstFailure: ago(since), Since: ago(since)}
	}
	retrying := func(problem string) State {
		return State{TestedAt: ago(0), Problem: p(problem), FirstFailure: ago(time.Minute)}
	}
	works := State{TestedAt: ago(0)}
	for _, tc := range []struct {
		what    string
		e       Entra
		part    EntraPart
		problem string
		failing bool
	}{
		{"never synced or checked", Entra{}, PartNone, "", false},
		{"both work", Entra{Sync: works, KeyVault: works}, PartNone, "", false},
		{"syncs fail", Entra{Sync: failing("invalid_secret", time.Hour), KeyVault: works}, PartSync, "invalid_secret", true},
		{"no Key Vault token", Entra{Sync: works, KeyVault: failing("consent_missing", time.Hour)}, PartKeyVault, "consent_missing", true},
		{"both, its token first", Entra{Sync: failing("unreachable", time.Hour), KeyVault: failing("consent_missing", 2*time.Hour)},
			PartKeyVault, "consent_missing", true},
		{"both, its syncs first", Entra{Sync: failing("invalid_secret", 2*time.Hour), KeyVault: failing("invalid_secret", time.Hour)},
			PartSync, "invalid_secret", true},
		{"both since the same time", Entra{Sync: failing("invalid_secret", time.Hour), KeyVault: failing("invalid_secret", time.Hour)},
			PartSync, "invalid_secret", true},
		{"syncs failing, its token retrying", Entra{Sync: failing("failed", time.Hour), KeyVault: retrying("unreachable")}, PartSync, "failed", true},
		{"syncs retrying, its token failing", Entra{Sync: retrying("unreachable"), KeyVault: failing("consent_missing", time.Hour)},
			PartKeyVault, "consent_missing", true},
		{"syncs retrying", Entra{Sync: retrying("unreachable"), KeyVault: works}, PartSync, "unreachable", false},
		{"its token retrying", Entra{Sync: works, KeyVault: retrying("unreachable")}, PartKeyVault, "unreachable", false},
		{"propagating", Entra{Sync: State{TestedAt: ago(0), Problem: p("secret_propagating")}}, PartSync, "secret_propagating", false},
		{"its token not checked with its client secret", Entra{Sync: works, Unchecked: true}, PartKeyVault, problemUnchecked, false},
		{"syncs failing, its token not checked", Entra{Sync: failing("invalid_secret", time.Hour), Unchecked: true}, PartSync, "invalid_secret", true},
		{"no sync since its client secret was saved", Entra{Permissions: works, KeyVault: works, SyncPending: true}, PartKeyVault, problemUnchecked, false},
		{"its permissions not checked since it was saved", Entra{Sync: works, KeyVault: works, PermissionsPending: true}, PartKeyVault, problemUnchecked, false},
		{"failing, and saved since", Entra{Sync: failing("invalid_secret", time.Hour), SyncPending: true}, PartSync, "invalid_secret", true},
		{"Write mode Insufficient, its syncs passing", Entra{Sync: works, Permissions: failing(ProblemWriteInsufficient, time.Hour), KeyVault: works},
			PartPermissions, ProblemWriteInsufficient, true},
		{"Insufficient, then its syncs failing", Entra{Sync: failing("unreachable", time.Minute), Permissions: failing(ProblemWriteInsufficient, time.Hour)},
			PartPermissions, ProblemWriteInsufficient, true},
		{"its syncs failing, then Insufficient", Entra{Sync: failing("unreachable", time.Hour), Permissions: failing(ProblemWriteInsufficient, time.Minute)},
			PartSync, "unreachable", true},
		{"Insufficient and its token since the same time", Entra{Permissions: failing(ProblemWriteInsufficient, time.Hour), KeyVault: failing("consent_missing", time.Hour)},
			PartPermissions, ProblemWriteInsufficient, true},
	} {
		s, part := tc.e.At(now)
		problem := ""
		if s.Problem != nil {
			problem = *s.Problem
		}
		if part != tc.part || problem != tc.problem || (s.FailingSince() != nil) != tc.failing || s.TestedAt == nil || !s.TestedAt.Equal(now) {
			t.Errorf("%s: part %d, %+v, want part %d %q failing %t", tc.what, part, s, tc.part, tc.problem, tc.failing)
		}
		// What it is decides an email as a Key Vault connection's state does:
		// failing once, and working again only once nothing is wrong.
		want := NoEmail
		if tc.failing {
			want = EmailFailing
		}
		if got := Decide(s, Emailed{}, false); got != want {
			t.Errorf("%s: %d, want %d", tc.what, got, want)
		}
		want = NoEmail
		if tc.part == PartNone {
			want = EmailRecovered
		}
		if got := Decide(s, Emailed{Since: ago(3 * time.Hour)}, false); got != want {
			t.Errorf("%s, after a Failing email: %d, want %d", tc.what, got, want)
		}
	}
}

// TestEntraWords holds what the emails say of an Entra connection to what's true
// of every cause, as the owner asked: no fixed interval, no "Nothing to do",
// every sentence ended, and what it stops true of what it is.
func TestEntraWords(t *testing.T) {
	t.Parallel()
	uses := []EntraUse{{}, {Vaults: 1, Bindings: 1, VaultBindings: 1}, {Vaults: 2, Bindings: 12, VaultBindings: 3, Unregistered: 1}, {Bindings: 4}}
	for _, part := range []EntraPart{PartSync, PartKeyVault, PartPermissions} {
		problems := append(everySyncProblem, "something new")
		for _, p := range problems {
			c := CauseOfEntra(part, p)
			for what, s := range map[string]string{"Is": c.Is, "Was": c.Was, "advice": EntraAdvice(part, c, 0), "advice with vaults": EntraAdvice(part, c, 2)} {
				if s == "" || !strings.HasSuffix(s, ".") || strings.Contains(s, "%") {
					t.Errorf("part %d, %s: %s %q", part, p, what, s)
				}
				for _, banned := range []string{"every minute", "every hour", "seconds", "Nothing to do", " it ", "It "} {
					// Advice follows the sentences that name the connection.
					if strings.HasPrefix(what, "advice") && (banned == " it " || banned == "It ") {
						continue
					}
					if strings.Contains(s, banned) {
						t.Errorf("part %d, %s: %s says %q: %s", part, p, what, banned, s)
					}
				}
			}
			for _, use := range uses {
				for _, syncing := range []bool{false, true} {
					e := EffectOnEntra(part, c, p, use, syncing)
					if e.Verdict == "" || len(e.Verdict) > 60 || e.Stops == "" || !strings.HasSuffix(e.Stops, ".") || e.Recovered == "" {
						t.Errorf("part %d, %s, %+v: %+v", part, p, use, e)
					}
					writes := use.Bindings > 0
					if part == PartPermissions && strings.Contains(e.Stops, "can’t sync the Entra tenant or rotate") {
						t.Errorf("Insufficient says nothing syncs: %s", e.Stops)
					}
					// The lede's first sentence says why it can't sync, so this one
					// says what that does, in one sentence, without how syncs work.
					if part == PartPermissions && (strings.Contains(e.Stops, "every sync") || strings.Contains(e.Stops, ". ") || !strings.Contains(e.Stops, "out of date")) {
						t.Errorf("Insufficient's lede says more than what it stops: %s", e.Stops)
					}
					if part == PartKeyVault {
						writes = use.VaultBindings > 0
					}
					if writes != (e.Writes != "") {
						t.Errorf("part %d, %s, %+v: writes %q", part, p, use, e.Writes)
					}
					if strings.Contains(e.Stops, "still syncs") != (part == PartKeyVault && syncing) {
						t.Errorf("part %d, %s, syncing %t: %s", part, p, syncing, e.Stops)
					}
					// Only a connection that gets no token at all stops everything.
					certain := c.Stops && part == PartSync
					if part == PartPermissions {
						continue
					}
					if certain != strings.Contains(e.Stops, "can’t sync the Entra tenant or rotate") {
						t.Errorf("part %d, %s: %s", part, p, e.Stops)
					}
					if part == PartSync && !certain && !strings.Contains(e.Stops, "may fail") {
						t.Errorf("part %d, %s: says rotations stop, which may not be: %s", part, p, e.Stops)
					}
					if part == PartSync && use.Vaults > 0 && c.Stops != strings.Contains(e.Stops, "out of reach") {
						t.Errorf("part %d, %s: %s", part, p, e.Stops)
					}
				}
			}
		}
	}
	// The cause that can't be one, and what a Key Vault connection's says where
	// they agree.
	if c := CauseOfEntra(PartKeyVault, problemUnchecked); c != (Cause{}) {
		t.Errorf("unchecked: %+v", c)
	}
	if c := CauseOfEntra(PartKeyVault, string(azure.ProblemConsentMissing)); c.Is != CauseOfConnection(string(azure.ProblemConsentMissing)).Is ||
		!strings.Contains(c.Advice(""), "Azure Key Vault’s own enterprise application") {
		t.Errorf("no Key Vault token: %+v", c)
	}
	for _, p := range []string{string(azure.ProblemInvalidSecret), string(azure.ProblemTenantNotFound)} {
		if a := CauseOfEntra(PartKeyVault, p).Advice(""); strings.Contains(a, "Key Vault connection") || !strings.Contains(a, "Entra") {
			t.Errorf("%s: advice for a Key Vault connection: %s", p, a)
		}
	}
}

// TestEntraAdvice says to look at a vault's page only when there's one: a
// connection may reach unregistered vaults alone.
func TestEntraAdvice(t *testing.T) {
	t.Parallel()
	c := CauseOfEntra(PartKeyVault, string(azure.ProblemConsentMissing))
	if a := EntraAdvice(PartKeyVault, c, 0); strings.Contains(a, "Test vault") || !strings.Contains(a, "Lookout checks it again on its own") {
		t.Errorf("with no Registered vault: %s", a)
	}
	if a := EntraAdvice(PartKeyVault, c, 1); !strings.Contains(a, "Test vault") {
		t.Errorf("with a Registered vault: %s", a)
	}
	for _, part := range []EntraPart{PartSync, PartPermissions} {
		c := CauseOfEntra(part, string(azure.ProblemInvalidSecret))
		if a := EntraAdvice(part, c, 3); a != c.Advice("") {
			t.Errorf("part %d: %s", part, a)
		}
	}
}

// TestNextOfSync holds what may pass to three syncs in a row that failed, and 10
// minutes from the first to the latest, however far apart they ran (a third
// review of #263): a sync that ran late, or failures either side of a deploy,
// are no outage, and syncs that keep failing are, however slowly they run.
func TestNextOfSync(t *testing.T) {
	t.Parallel()
	saved := time.Now().Add(-48 * time.Hour)
	unreachable, expired := OfSync(string(azure.ProblemUnreachable)), OfSync(string(azure.ProblemSecretExpired))
	type step struct {
		after   time.Duration
		o       Outcome
		failing bool
		n       int32
	}
	for _, tc := range []struct {
		what  string
		steps []step
	}{
		{"two, far apart", []step{{0, unreachable, false, 1}, {time.Hour, unreachable, false, 2}, {time.Hour, unreachable, true, 3}}},
		{"three, close together", []step{{0, unreachable, false, 1}, {time.Minute, unreachable, false, 2}, {time.Minute, unreachable, false, 3},
			{7 * time.Minute, unreachable, false, 4}, {time.Minute, unreachable, true, 5}}},
		{"12 minutes apart", []step{{0, unreachable, false, 1}, {12 * time.Minute, unreachable, false, 2}, {12 * time.Minute, unreachable, true, 3}}},
		{"a pass between", []step{{0, unreachable, false, 1}, {time.Hour, unreachable, false, 2}, {time.Minute, Passed, false, 0},
			{time.Hour, unreachable, false, 1}, {time.Hour, unreachable, false, 2}}},
		{"what a person has to fix, at once", []step{{0, expired, true, 1}}},
		{"failing, and then may pass", []step{{0, expired, true, 1}, {time.Minute, unreachable, true, 2}}},
		{"propagating, between", []step{{0, unreachable, false, 1}, {time.Hour, OfSync(string(azure.ProblemSecretPropagating)), false, 0},
			{time.Hour, unreachable, false, 1}}},
	} {
		var s State
		n := int32(0)
		at := time.Now()
		for i, st := range tc.steps {
			at = at.Add(st.after)
			s, n = NextOfSync(s, n, st.o, saved, at)
			if (s.FailingSince() != nil) != st.failing || n != st.n {
				t.Errorf("%s, step %d: failing %t, %d in a row; want %t, %d", tc.what, i, s.FailingSince() != nil, n, st.failing, st.n)
			}
		}
	}
}
