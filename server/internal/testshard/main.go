// Command testshard prints what one part, or shard, of the Go tests is, as go
// test's arguments, one to a line. `mise run test:go --shard N/M` runs them.
//
//	go run ./internal/testshard 2/3
//
// Shard 1 is every package but the biggest, and the other shards share that
// one's tests. It prints nothing and fails unless the M shards together run
// every package, and the biggest one's every test, exactly once, going by what
// go lists. Shard 1 leaves out checking the tests, as listing them means
// building them: every other shard checks them.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// splitPackage is the package that takes as long as the rest together, so has
// its tests split between shards.
const splitPackage = "github.com/JoshSLawrence/lookout-v3/server/internal/httpapi"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "testshard:", err)
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return errors.New("say which shard, as N/M: go run ./internal/testshard 2/3")
	}
	n, m, err := parseShard(args[0])
	if err != nil {
		return err
	}
	packages, err := outputLines(exec.CommandContext(ctx, "go", "list", "./..."))
	if err != nil {
		return err
	}
	var tests []string
	if n > 1 {
		// As the shards run them, so that the race detector's build tag counts
		// and the build is theirs.
		if tests, err = outputLines(exec.CommandContext(ctx, "go", "test", "-race", "-list", ".", splitPackage)); err != nil {
			return err
		}
		tests = slices.DeleteFunc(tests, func(line string) bool { return !runnable.MatchString(line) })
		if len(tests) == 0 {
			return fmt.Errorf("go test lists no tests of %s's", splitPackage)
		}
	}

	shards := split(packages, tests, m)
	if err := verify(shards, packages, tests); err != nil {
		return fmt.Errorf("the %d shards don't run every test once, so fix how internal/testshard splits them: %w", m, err)
	}
	fmt.Fprintf(os.Stderr, "testshard: the %d shards run %d packages, once each\n", m, len(packages))
	if n > 1 {
		fmt.Fprintf(os.Stderr, "testshard: this one runs %d of %s's %d tests, which run once each\n", len(shards[n-1].tests), splitPackage, len(tests))
	}
	for _, arg := range shards[n-1].args() {
		fmt.Println(arg)
	}
	return nil
}

// runnable matches the names that go test lists and -run picks from, which
// benchmarks aren't.
var runnable = regexp.MustCompile(`^(Test|Example|Fuzz)`)

// outputLines runs cmd and returns its output's lines.
func outputLines(cmd *exec.Cmd) ([]string, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w\n%s%s", cmd, err, out, stderr.Bytes())
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' || r == '\r' }), nil
}

// parseShard parses N/M.
func parseShard(s string) (n, m int, err error) {
	before, after, ok := strings.Cut(s, "/")
	n, errN := strconv.Atoi(before)
	m, errM := strconv.Atoi(after)
	if !ok || errN != nil || errM != nil || n < 1 || m < 1 || n > m {
		return 0, 0, fmt.Errorf("%q isn't a shard: give it as N/M, with N from 1 to M, such as 2/3", s)
	}
	return n, m, nil
}

// shard is what one go test command runs: packages, or only the tests named,
// if there are any, of splitPackage.
type shard struct {
	packages, tests []string
}

func (s shard) args() []string {
	if len(s.tests) > 0 {
		return append([]string{"-run", s.pattern()}, s.packages...)
	}
	return s.packages
}

// pattern is go test's -run, which matches the shard's tests by their whole
// names, and all of their subtests.
func (s shard) pattern() string {
	quoted := make([]string, len(s.tests))
	for i, name := range s.tests {
		quoted[i] = regexp.QuoteMeta(name)
	}
	return "^(" + strings.Join(quoted, "|") + ")$"
}

// split splits packages, and splitPackage's tests, between m shards. Dealing
// the tests out in order of their names keeps the shards' sizes even, and a
// test in the same shard until one before it is added or removed.
func split(packages, tests []string, m int) []shard {
	if m == 1 {
		return []shard{{packages: packages}}
	}
	shards := make([]shard, m)
	for _, p := range packages {
		if p != splitPackage {
			shards[0].packages = append(shards[0].packages, p)
		}
	}
	for i := range shards[1:] {
		shards[1+i].packages = []string{splitPackage}
	}
	for i, test := range slices.Sorted(slices.Values(tests)) {
		s := &shards[1+i%(m-1)]
		s.tests = append(s.tests, test)
	}
	return shards
}

// verify checks that each package, and each test of splitPackage's if they're
// given, is in exactly one of shards, going by the arguments that go test gets.
func verify(shards []shard, packages, tests []string) error {
	var errs []error
	if !slices.Contains(packages, splitPackage) {
		return fmt.Errorf("%s isn't one of the packages", splitPackage)
	}
	ranPackage, ranTest := map[string]int{}, map[string]int{}
	for i, s := range shards {
		args := s.args()
		all := true
		var picks *regexp.Regexp
		if len(args) > 1 && args[0] == "-run" {
			var err error
			if picks, err = regexp.Compile(args[1]); err != nil {
				return fmt.Errorf("shard %d's -run: %w", i+1, err)
			}
			all, args = false, args[2:]
		}
		if len(args) == 0 {
			errs = append(errs, fmt.Errorf("shard %d is empty: use fewer shards", i+1))
		}
		for _, p := range args {
			ranPackage[p]++
			if p != splitPackage {
				if !all {
					errs = append(errs, fmt.Errorf("shard %d runs only some of %s's tests", i+1, p))
				}
				continue
			}
			for _, test := range tests {
				if all || picks.MatchString(test) {
					ranTest[test]++
				}
			}
		}
	}
	for _, p := range packages {
		n := ranPackage[p]
		if p == splitPackage {
			// Its tests are counted below.
			n = min(n, 1)
		}
		if n != 1 {
			errs = append(errs, fmt.Errorf("%s runs %d times", p, n))
		}
		delete(ranPackage, p)
	}
	for p := range ranPackage {
		errs = append(errs, fmt.Errorf("%s isn't one of the packages", p))
	}
	for _, test := range tests {
		if n := ranTest[test]; n != 1 {
			errs = append(errs, fmt.Errorf("%s runs %d times", test, n))
		}
	}
	return errors.Join(errs...)
}
