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
		if got, want := OfVault(azure.KeyVaultProblem(p), ""), (Outcome{Problem: p, MayPass: slices.Contains(mayPassVault, p)}); got != want {
			t.Errorf("%s: %+v, want %+v", p, got, want)
		}
	}
	mayPassConnection := []string{"failed", "secret_propagating", "unreachable"}
	problems = azureProblems(t, "ConnectionProblem")
	if len(problems) < 9 {
		t.Fatalf("found %v", problems)
	}
	for _, p := range problems {
		if _, ok := connectionProblems[azure.ConnectionProblem(p)]; !ok {
			t.Errorf("the connection problem %s has no class: say whether it may pass on its own", p)
		}
		want := Outcome{Problem: p, MayPass: slices.Contains(mayPassConnection, p)}
		if got := OfConnection(azure.ConnectionProblem(p)); got != want {
			t.Errorf("%s: %+v, want %+v", p, got, want)
		}
		// A vault's check keeps only that it was its connection's.
		want.Problem = "connection"
		if got := OfVault(azure.KeyVaultConnection, azure.ConnectionProblem(p)); got != want {
			t.Errorf("a vault whose connection's problem is %s: %+v, want %+v", p, got, want)
		}
	}
	// A vault that refused the token, and what nothing knows.
	if !OfVault(azure.KeyVaultConnection, "").MayPass || !OfVault("new", "").MayPass || !OfConnection("new").MayPass {
		t.Error("what Lookout can't tell is definite may pass")
	}
}

func TestNext(t *testing.T) {
	t.Parallel()
	at, since := time.Now(), time.Now().Add(-time.Hour)
	blip, broken := Outcome{Problem: "unreachable", MayPass: true}, Outcome{Problem: "forbidden"}
	problem := "failed"
	never, passed := State{}, State{TestedAt: &at}
	retrying, failing := State{TestedAt: &at, Problem: &problem}, State{TestedAt: &at, Problem: &problem, Since: &since}
	// As an api from before failing_since leaves it: the test passed.
	leftover := State{TestedAt: &at, Since: &since}
	for _, tc := range []struct {
		what       string
		prev       State
		o          Outcome
		overlapped bool
		failing    bool
		since      *time.Time
	}{
		{"a pass, at first", never, Passed, false, false, nil},
		{"a pass, again", passed, Passed, false, false, nil},
		{"a pass, retrying", retrying, Passed, false, false, nil},
		{"a pass, failing", failing, Passed, false, false, nil},
		{"a blip, at first", never, blip, false, false, nil},
		{"a blip, healthy", passed, blip, false, false, nil},
		{"a blip after a leftover since", leftover, blip, false, false, nil},
		{"a second blip", retrying, blip, false, true, nil},
		{"the same blip, met by two checks", retrying, blip, true, false, nil},
		{"a blip, failing", failing, blip, false, true, &since},
		{"a blip met by two checks, failing", failing, blip, true, true, &since},
		{"broken, at first", never, broken, false, true, nil},
		{"broken, healthy", passed, broken, false, true, nil},
		{"broken, after a leftover since", leftover, broken, false, true, nil},
		{"broken, retrying", retrying, broken, false, true, nil},
		{"broken, while another was checking", retrying, broken, true, true, nil},
		{"broken, failing for another reason", failing, broken, false, true, &since},
	} {
		if got, s := Next(tc.prev, tc.o, tc.overlapped); got != tc.failing || s != tc.since {
			t.Errorf("%s: failing %t since %v, want %t since %v", tc.what, got, s, tc.failing, tc.since)
		}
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
	if got := OfRow(&at, &client, client, &problem, &at); got.Health(at) != Failing {
		t.Errorf("a test of its connection: %+v", got)
	}
	for what, got := range map[string]State{
		"a test of another client ID": OfRow(&at, &other, client, &problem, &at),
		"no test":                     OfRow(nil, nil, client, nil, nil),
		"a test of no client ID":      OfRow(&at, nil, client, &problem, &at),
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
# HELP lookout_vault_checks_total Health checks of Registered vaults and Key Vault connections, scheduled or asked for, by kind (vault or connection) and outcome (passed or failed).
# TYPE lookout_vault_checks_total counter
lookout_vault_checks_total{kind="connection",outcome="failed"} 1
lookout_vault_checks_total{kind="vault",outcome="passed"} 2
`)); err != nil {
		t.Error(err)
	}
}
