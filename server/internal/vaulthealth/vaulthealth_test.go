package vaulthealth

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
	"github.com/JoshSLawrence/lookout-v3/server/internal/paralleltest"
)

func TestEveryTestIsParallel(t *testing.T) {
	t.Parallel()
	paralleltest.Check(t, nil)
}

// azureProblems are the values of every constant of a type in package azure.
func azureProblems(t *testing.T, typ string) []string {
	t.Helper()
	files, err := filepath.Glob("../azure/*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			v, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			if id, ok := v.Type.(*ast.Ident); ok && id.Name == typ && len(v.Values) == 1 {
				if lit, ok := v.Values[0].(*ast.BasicLit); ok {
					s, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					out = append(out, s)
				}
			}
			return true
		})
	}
	slices.Sort(out)
	return out
}

// TestEveryProblemIsClassified covers every problem package azure knows, so that
// a new one must be given a class here.
func TestEveryProblemIsClassified(t *testing.T) {
	t.Parallel()
	mayPassVault := []string{"deleted_secret", "failed", "too_many_versions", "unreachable"}
	problems := azureProblems(t, "KeyVaultProblem")
	if len(problems) < 8 {
		t.Fatalf("found %v", problems)
	}
	for _, p := range append(problems, "not_allowed", "client_secret_unreadable") {
		if p == string(azure.KeyVaultConnection) {
			continue
		}
		if _, ok := vaultProblems[azure.KeyVaultProblem(p)]; !ok {
			t.Errorf("the Key Vault problem %s has no class: say whether it may pass on its own", p)
		}
		want := classed(p, mayPassVault, "")
		want.NoToken = p == "client_secret_unreadable"
		if got := OfVault(azure.KeyVaultProblem(p), ""); got != want {
			t.Errorf("%s: %+v, want %+v", p, got, want)
		}
	}
	mayPassConnection := []string{"failed", "unreachable"}
	problems = azureProblems(t, "ConnectionProblem")
	if len(problems) < 9 {
		t.Fatalf("found %v", problems)
	}
	for _, p := range problems {
		if _, ok := connectionProblems[azure.ConnectionProblem(p)]; !ok {
			t.Errorf("the connection problem %s has no class: say whether it may pass on its own", p)
		}
		want := classed(p, mayPassConnection, "secret_propagating")
		if got := OfConnection(azure.ConnectionProblem(p)); got != want {
			t.Errorf("%s: %+v, want %+v", p, got, want)
		}
		// A vault's check keeps only that it was its connection's. One that's
		// propagating got no token with the previous client secret either.
		want.Problem, want.NoToken = "connection", true
		if want.Class == Passes {
			want.Class = MayPass
		}
		if got := OfVault(azure.KeyVaultConnection, azure.ConnectionProblem(p)); got != want {
			t.Errorf("a vault whose connection's problem is %s: %+v, want %+v", p, got, want)
		}
	}
	// A vault that refused the token, and what nothing knows.
	if OfVault(azure.KeyVaultConnection, "").Class != MayPass || OfVault("new", "").Class != MayPass || OfConnection("new").Class != MayPass {
		t.Error("what Lookout can't tell is definite may pass")
	}
}

// classed is the outcome that's p, with its class.
func classed(p string, mayPass []string, passes string) Outcome {
	switch {
	case p == passes:
		return Outcome{Problem: p, Class: Passes}
	case p == "invalid_secret":
		return Outcome{Problem: p, Class: Refused}
	case slices.Contains(mayPass, p):
		return Outcome{Problem: p, Class: MayPass}
	}
	return Outcome{Problem: p, Class: Definite}
}

func TestNext(t *testing.T) {
	t.Parallel()
	now := time.Now()
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	blip, broken := Outcome{Problem: "unreachable", Class: MayPass}, Outcome{Problem: "forbidden"}
	passing := Outcome{Problem: "secret_propagating", Class: Passes}
	problem := "failed"
	// failed is what's known once the first failure was first ago, the last last
	// ago, and it's been failing since since, if it isn't nil.
	failed := func(first, last time.Duration, since *time.Time) State {
		return State{TestedAt: ago(last), Problem: &problem, FirstFailure: ago(first), Since: since}
	}
	never, passed := State{}, State{TestedAt: ago(time.Hour)}
	since := ago(2 * time.Hour)
	// As an api from before failing_since leaves it: the test passed.
	leftover := State{TestedAt: ago(time.Hour), FirstFailure: ago(3 * time.Hour), Since: since}
	for _, tc := range []struct {
		what         string
		prev         State
		o            Outcome
		first, since *time.Time
	}{
		{"a pass, at first", never, Passed, nil, nil},
		{"a pass, again", passed, Passed, nil, nil},
		{"a pass, retrying", failed(time.Minute, time.Minute, nil), Passed, nil, nil},
		{"a pass, failing", failed(3*time.Hour, time.Hour, since), Passed, nil, nil},
		{"a blip, at first", never, blip, &now, nil},
		{"a blip, healthy", passed, blip, &now, nil},
		{"a blip after a leftover since", leftover, blip, &now, nil},
		{"the same blip, seconds later", failed(3*time.Second, 3*time.Second, nil), blip, ago(3 * time.Second), nil},
		{"the same blip, a third time", failed(9*time.Minute, time.Second, nil), blip, ago(9 * time.Minute), nil},
		{"just too soon", failed(RetryAfterFailure-time.Microsecond, time.Minute, nil), blip, ago(RetryAfterFailure - time.Microsecond), nil},
		{"long enough after", failed(RetryAfterFailure, RetryAfterFailure, nil), blip, ago(RetryAfterFailure), &now},
		{"long enough after the first, if not after the last", failed(RetryAfterFailure, time.Second, nil), blip, ago(RetryAfterFailure), &now},
		{"a blip, failing", failed(3*time.Hour, time.Hour, since), blip, ago(3 * time.Hour), since},
		{"broken, at first", never, broken, &now, &now},
		{"broken, healthy", passed, broken, &now, &now},
		{"broken, after a leftover since", leftover, broken, &now, &now},
		{"broken, retrying", failed(time.Minute, time.Minute, nil), broken, ago(time.Minute), &now},
		{"broken, failing for another reason", failed(3*time.Hour, time.Hour, since), broken, ago(3 * time.Hour), since},
		{"propagating, healthy", passed, passing, nil, nil},
		{"propagating, for long", State{TestedAt: ago(time.Hour), Problem: &passing.Problem}, passing, nil, nil},
		{"propagating, failing for another reason", failed(3*time.Hour, time.Hour, since), passing, nil, nil},
		{"a blip, after propagating for long", State{TestedAt: ago(time.Hour), Problem: &passing.Problem}, blip, &now, nil},
	} {
		got := Next(tc.prev, tc.o, time.Time{}, now)
		if !got.TestedAt.Equal(now) || (got.Problem == nil) != (tc.o.Problem == "") || (got.Problem != nil && *got.Problem != tc.o.Problem) ||
			!same(got.FirstFailure, tc.first) || !same(got.Since, tc.since) {
			t.Errorf("%s: %+v, want its first failure at %v, failing since %v", tc.what, got, tc.first, tc.since)
		}
	}
}

// TestNextOfVault covers what a vault's check says after one that got no token:
// what that found isn't the vault's, once Entra gives its connection one.
func TestNextOfVault(t *testing.T) {
	t.Parallel()
	now := time.Now()
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	since := ago(5 * time.Hour)
	const old = 100 * time.Hour
	failing := func(problem string, none bool) Vault {
		return Vault{State{TestedAt: ago(time.Hour), Problem: &problem, FirstFailure: ago(6 * time.Hour), Since: since}, none, !none}
	}
	none, refused, unreadable := failing("connection", true), failing("connection", false), failing("client_secret_unreadable", true)
	own := failing("forbidden", false)
	// hidden was failing on its own, and then got no token.
	hidden := none
	hidden.Own = true
	// retrying met a token refused, or none, for the first time so long ago.
	retrying := func(d time.Duration, none bool) Vault {
		problem := "connection"
		return Vault{State{TestedAt: ago(d), Problem: &problem, FirstFailure: ago(d)}, none, !none}
	}
	healthy := Vault{State: State{TestedAt: ago(time.Hour)}}
	blip, broken := OfVault("unreachable", ""), OfVault("forbidden", "")
	noToken := func(p azure.ConnectionProblem) Outcome { return OfVault("connection", p) }
	for _, tc := range []struct {
		what         string
		prev         Vault
		o            Outcome
		first, since *time.Time
	}{
		// What it was failing for on its own before isn't over, whatever is found.
		{"its own hidden, then that", hidden, broken, ago(6 * time.Hour), since},
		{"its own hidden, then a blip", hidden, blip, ago(6 * time.Hour), since},
		{"its own hidden, and none", hidden, noToken(azure.ProblemUnreachable), ago(6 * time.Hour), since},
		{"its own hidden, then a token refused", hidden, noToken(""), ago(6 * time.Hour), since},
		// Its own problem is found with a token, however that came.
		{"no token, then a blip", none, blip, &now, nil},
		{"no token, then broken", none, broken, &now, &now},
		{"unreadable, then a blip", unreadable, blip, &now, nil},
		{"a token refused, then a blip", refused, blip, ago(6 * time.Hour), since},
		{"a token refused, then broken", refused, broken, ago(6 * time.Hour), since},
		{"its own, then a blip", own, blip, ago(6 * time.Hour), since},
		// Refusing the token is the vault's own, too: it got one.
		{"no token, then one refused", none, noToken(""), &now, nil},
		{"a token refused again", refused, noToken(""), ago(6 * time.Hour), since},
		// Still none: failing since it was, as nothing reached it since.
		{"none again", none, noToken(azure.ProblemAppNotFound), ago(6 * time.Hour), since},
		{"none again, though it may pass", none, noToken(azure.ProblemUnreachable), ago(6 * time.Hour), since},
		{"none, propagating", none, noToken(azure.ProblemSecretPropagating), ago(6 * time.Hour), since},
		{"refused before, then none", refused, noToken(azure.ProblemUnreachable), ago(6 * time.Hour), since},
		// Long enough after the first.
		{"propagating for 10 minutes", retrying(10*time.Minute, true), noToken(azure.ProblemSecretPropagating), ago(10 * time.Minute), &now},
		{"a token refused for 10 minutes", retrying(10*time.Minute, false), noToken(""), ago(10 * time.Minute), &now},
		// The first.
		{"healthy, then none", healthy, noToken(azure.ProblemUnreachable), &now, nil},
		{"healthy, then refused", healthy, noToken(""), &now, nil},
		{"its own, then none", own, noToken(azure.ProblemUnreachable), ago(6 * time.Hour), since},
		{"a pass", none, Passed, nil, nil},
	} {
		got := NextOfVault(tc.prev, tc.o, now.Add(-old), now)
		if !same(got.FirstFailure, tc.first) || !same(got.Since, tc.since) || !got.TestedAt.Equal(now) || (got.Problem == nil) != (tc.o.Problem == "") {
			t.Errorf("%s: %+v, want its first failure at %v, failing since %v", tc.what, got, tc.first, tc.since)
		}
	}
	// Whose it is, as it goes on.
	for _, tc := range []struct {
		what string
		prev Vault
		o    Outcome
		want bool
	}{
		{"a pass", own, Passed, false}, {"healthy, its own", healthy, broken, true}, {"healthy, its own blip", healthy, blip, true},
		{"healthy, none", healthy, noToken(azure.ProblemAppNotFound), false}, {"healthy, none, which may pass", healthy, noToken(azure.ProblemUnreachable), false},
		{"healthy, refused", healthy, noToken(""), true}, {"own, then none", own, noToken(azure.ProblemAppNotFound), true},
		{"hidden, then none", hidden, noToken(azure.ProblemAppNotFound), true}, {"none again", none, noToken(azure.ProblemAppNotFound), false},
		{"none, then its own", none, broken, true}, {"none, then its own blip", none, blip, true},
		{"its own blip, then failing for none", retrying(time.Minute, false), noToken(azure.ProblemAppNotFound), false},
		{"its own blip, then failing for none, which may pass", retrying(RetryAfterFailure, false), noToken(azure.ProblemUnreachable), true},
		{"its own blip, then none, which may pass", retrying(time.Minute, false), noToken(azure.ProblemUnreachable), true},
		{"propagating, and just saved", healthy, Outcome{Problem: "connection", Class: Refused, NoToken: true}, false},
	} {
		saved := now.Add(-old)
		if tc.what == "propagating, and just saved" {
			saved = now
		}
		if got := NextOfVault(tc.prev, tc.o, saved, now); got.Own != tc.want || got.NoToken != tc.o.NoToken {
			t.Errorf("%s: its own %t, no token %t", tc.what, got.Own, got.NoToken)
		}
	}
	// A first failure of its own, a token that Entra doesn't give for a moment 10
	// minutes later, and the same again: failing since the first, on its own. But
	// failing for an expired client secret is the connection's, which says nothing of
	// the vault: the same again then is a first failure.
	for _, tc := range []struct {
		what         string
		none         Outcome
		first, since *time.Time
	}{
		{"none that may pass", noToken(azure.ProblemUnreachable), ago(2 * RetryAfterFailure), ago(2 * RetryAfterFailure)},
		{"none that a person has to fix", noToken(azure.ProblemSecretExpired), &now, nil},
	} {
		v := NextOfVault(healthy, blip, now.Add(-old), now.Add(-2*RetryAfterFailure))
		v = NextOfVault(v, tc.none, now.Add(-old), now.Add(-RetryAfterFailure))
		v = NextOfVault(v, blip, now.Add(-old), now)
		if !same(v.FirstFailure, tc.first) || !same(v.Since, tc.since) {
			t.Errorf("%s: %+v, want its first failure at %v, failing since %v", tc.what, v, tc.first, tc.since)
		}
	}
	// What's stored isn't changed.
	if !same(none.Since, since) {
		t.Error("it changed what it was given")
	}
}

// TestNextJustSaved covers Entra refusing a client secret that was saved so long
// ago: until it's JustSavedFor, it starts nothing, and ends nothing but what the
// client secret before it was refused for. Nothing else is different.
func TestNextJustSaved(t *testing.T) {
	t.Parallel()
	now := time.Now()
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	vault, connection := Outcome{Problem: "connection", Class: Refused}, Outcome{Problem: "invalid_secret", Class: Refused}
	failed := func(problem string, last time.Duration, first, since *time.Time) State {
		return State{TestedAt: ago(last), Problem: &problem, FirstFailure: first, Since: since}
	}
	healthy, since := State{TestedAt: ago(time.Hour)}, ago(2*time.Hour)
	const justIn = JustSavedFor - time.Nanosecond
	for _, tc := range []struct {
		what         string
		saved        time.Duration
		prev         State
		o            Outcome
		first, since *time.Time
	}{
		{"healthy, as it's saved", 0, healthy, vault, nil, nil},
		{"healthy, just inside", justIn, healthy, vault, nil, nil},
		{"healthy, just outside", JustSavedFor, healthy, vault, &now, &now},
		{"healthy, long outside", 24 * time.Hour, healthy, vault, &now, &now},
		{"never checked", 0, State{}, vault, nil, nil},
		{"a connection, just inside", justIn, healthy, connection, nil, nil},
		{"a connection, just outside", JustSavedFor, healthy, connection, &now, &now},
		{"refused again, just inside", justIn, failed("connection", time.Minute, nil, nil), vault, nil, nil},
		{"refused again, just outside", JustSavedFor, failed("connection", time.Minute, nil, nil), vault, &now, &now},
		{"a connection refused again, just outside", JustSavedFor, failed("invalid_secret", time.Minute, nil, nil), connection, &now, &now},
		// What was failing for the client secret before is over, however long ago it
		// was checked, but what has been found since it was saved isn't.
		{"failing for the one before", time.Minute, failed("connection", time.Hour, since, since), vault, nil, nil},
		{"failing for the one before, unreadable", time.Minute, failed("client_secret_unreadable", time.Hour, since, since), vault, nil, nil},
		{"failing for the one before, just before", time.Minute, failed("connection", time.Minute+time.Nanosecond, since, since), vault, nil, nil},
		{"failing for the one before, until outside", JustSavedFor, failed("connection", time.Hour, since, since), vault, since, since},
		{"failing since it was saved", time.Minute, failed("connection", time.Minute, ago(time.Minute), ago(time.Minute)), vault, ago(time.Minute), ago(time.Minute)},
		{"a blip of the one before", time.Minute, failed("connection", 11*time.Minute, ago(11*time.Minute), nil), vault, nil, nil},
		// The vault's own problem wasn't looked for.
		{"failing for its own", time.Minute, failed("forbidden", time.Hour, since, since), vault, since, since},
		{"its own blip", time.Minute, failed("unreachable", 11*time.Minute, ago(11*time.Minute), nil), vault, ago(11 * time.Minute), nil},
		{"a connection failing for another reason", justIn, failed("app_not_found", time.Minute, ago(time.Minute), ago(time.Minute)), connection, ago(time.Minute), ago(time.Minute)},
		// As an api from before failing_since leaves it: the test passed.
		{"a leftover since", time.Minute, State{TestedAt: ago(time.Hour), FirstFailure: since, Since: since}, vault, nil, nil},
		// Only refused.
		{"expired", 0, healthy, Outcome{Problem: "connection", Class: Definite}, &now, &now},
		{"a blip", 0, healthy, Outcome{Problem: "connection", Class: MayPass}, &now, nil},
		{"a blip, 10 minutes after the first", justIn, failed("connection", time.Minute, ago(RetryAfterFailure), nil), Outcome{Problem: "connection", Class: MayPass}, ago(RetryAfterFailure), &now},
		{"propagating", 0, healthy, Outcome{Problem: "secret_propagating", Class: Passes}, nil, nil},
	} {
		got := Next(tc.prev, tc.o, now.Add(-tc.saved), now)
		if got.Problem == nil || *got.Problem != tc.o.Problem || !got.TestedAt.Equal(now) || !same(got.FirstFailure, tc.first) || !same(got.Since, tc.since) {
			t.Errorf("%s: %+v, want its first failure at %v, failing since %v", tc.what, got, tc.first, tc.since)
		}
	}
	if got := Next(failed("connection", time.Minute, since, since), Passed, now, now); got.Problem != nil || got.FailingSince() != nil {
		t.Errorf("a pass: %+v", got)
	}
}

func same(a, b *time.Time) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && a.Equal(*b))
}

func TestNoToken(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]bool{
		"connection": true, "client_secret_unreadable": true, "forbidden": false, "unreachable": false, "not_allowed": false, "": false,
	} {
		if NoToken(p) != want {
			t.Errorf("%q: %t", p, !want)
		}
	}
}

// TestCadence pins how often Lookout checks, as decided (#230).
func TestCadence(t *testing.T) {
	t.Parallel()
	if CheckEvery != 6*time.Hour || RetryAfterFailure != 10*time.Minute || RecheckFailingEvery != time.Hour || ScheduleInterval != time.Minute {
		t.Error("the intervals aren't 6 hours, 10 minutes, an hour and a minute")
	}
	// The longest Entra has been seen to refuse a new client secret for is 9
	// minutes and a second (#252).
	if JustSavedFor != 12*time.Minute {
		t.Error("a client secret isn't just saved for 12 minutes")
	}
}

func TestHealth(t *testing.T) {
	t.Parallel()
	now := time.Now()
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	problem := "unreachable"
	for _, tc := range []struct {
		s    State
		want Health
	}{
		{State{}, NotTested},
		{State{Problem: &problem, Since: ago(0)}, NotTested},
		{State{TestedAt: ago(0)}, Healthy},
		{State{TestedAt: ago(StaleAfter)}, Healthy},
		{State{TestedAt: ago(StaleAfter + time.Second)}, Unknown},
		{State{TestedAt: ago(0), Since: ago(0)}, Healthy},
		{State{TestedAt: ago(0), Problem: &problem}, Retrying},
		{State{TestedAt: ago(100 * time.Hour), Problem: &problem}, Retrying},
		{State{TestedAt: ago(0), Problem: &problem, Since: ago(time.Hour)}, Failing},
		{State{TestedAt: ago(100 * time.Hour), Problem: &problem, Since: ago(time.Hour)}, Failing},
	} {
		got := tc.s.Health(now)
		if got != tc.want {
			t.Errorf("%+v is %s, want %s", tc.s, got, tc.want)
		}
		if (tc.s.FailingSince() != nil) != (got == Failing) {
			t.Errorf("%+v, %s, is failing since %v", tc.s, got, tc.s.FailingSince())
		}
	}
	// A worker that runs on time is never stale, nor as long as a check waits.
	if StaleAfter < CheckEvery+time.Hour || RetryAfterFailure+ScheduleInterval > RecheckFailingEvery {
		t.Error("the intervals don't fit together")
	}
}

func TestOfRow(t *testing.T) {
	t.Parallel()
	at, client, other := time.Now(), uuid.New(), uuid.New()
	problem := "forbidden"
	if got := OfRow(&at, &client, client, &problem, &at, &at); got.Health(at) != Failing {
		t.Errorf("a test of its connection: %+v", got)
	}
	for what, got := range map[string]State{
		"a test of another client ID": OfRow(&at, &other, client, &problem, &at, &at),
		"no test":                     OfRow(nil, nil, client, nil, nil, nil),
		"a test of no client ID":      OfRow(&at, nil, client, &problem, &at, &at),
	} {
		if got != (State{}) {
			t.Errorf("%s: %+v", what, got)
		}
	}
}

// TestFromRotation covers what a rotation says of its vault's health, and when
// that's news.
func TestFromRotation(t *testing.T) {
	t.Parallel()
	about := []string{"connection", "firewall", "forbidden", "unreachable", "wrong_tenant"}
	for _, p := range azureProblems(t, "KeyVaultProblem") {
		works, ok := FromRotation(&azure.KeyVaultError{Problem: azure.KeyVaultProblem(p), Err: errors.New("x")})
		if works || ok != slices.Contains(about, p) {
			t.Errorf("%s: works %t, says something %t", p, works, ok)
		}
	}
	if _, ok := FromRotation(errors.New("Graph refused")); ok {
		t.Error("an error that isn't the vault's says something of it")
	}
	if works, ok := FromRotation(nil); !works || !ok {
		t.Error("a write says nothing")
	}
	for h, want := range map[Health][2]bool{
		Healthy: {false, true}, Unknown: {true, true}, Failing: {true, false}, Retrying: {true, false}, NotTested: {true, false},
	} {
		if got := [2]bool{h.Disagrees(true), h.Disagrees(false)}; got != want {
			t.Errorf("%s: disagrees with a write %t and a failure %t, want %t and %t", h, got[0], got[1], want[0], want[1])
		}
	}
}

func TestMetrics(t *testing.T) {
	t.Parallel()
	reg := prometheus.NewRegistry()
	m, err := NewMetrics(reg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := NewMetrics(reg)
	if err != nil {
		t.Fatal(err)
	}
	m.Count(KindVault, Passed)
	again.Count(KindVault, Passed)
	m.Count(KindConnection, Outcome{Problem: "unreachable"})
	var none *Metrics
	none.Count(KindVault, Passed)
	if err := testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP lookout_vault_checks_total Health checks of Registered vaults, Key Vault connections and Entra connections' Key Vault tokens, scheduled or asked for, by kind (vault, connection or entra_connection) and outcome (passed or failed).
# TYPE lookout_vault_checks_total counter
lookout_vault_checks_total{kind="connection",outcome="failed"} 1
lookout_vault_checks_total{kind="vault",outcome="passed"} 2
`)); err != nil {
		t.Error(err)
	}
}
