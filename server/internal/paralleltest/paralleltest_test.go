package paralleltest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const source = `package p

import "testing"

func parallel(t *testing.T) {
	t.Helper()
	t.Parallel()
}

func broken(t *testing.T) {
	if testing.Short() {
		t.Parallel()
	}
}

func TestMain(m *testing.M) { m.Run() }

func Testing(t *testing.T) {}

func TestDirect(t *testing.T) {
	t.Parallel()
}

func TestHelped(tt *testing.T) {
	parallel(tt)
}

func TestLate(t *testing.T) {
	setUp(t)
	t.Parallel()
}

func TestSerial(t *testing.T) {
	setUp(t)
}

func TestEmpty(t *testing.T) {}

func TestSubtests(t *testing.T) {
	t.Run("a", func(t *testing.T) { t.Parallel() })
}

func TestOther(t *testing.T) {
	broken(t)
}
`

// TestCheck checks what Check finds in a package's source, whichever test is
// missing its t.Parallel, and whatever's wrong with the list of serial tests.
func TestCheck(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "p_test.go"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	notParallel := []string{"TestLate must start", "TestSerial must start", "TestEmpty must start", "TestSubtests must start", "TestOther must start"}
	serial := Serial{"TestLate": "why", "TestSerial": "why", "TestEmpty": "why", "TestSubtests": "why", "TestOther": "why"}
	with := func(name, why string) Serial {
		s := Serial{name: why}
		for k, v := range serial {
			if k != name {
				s[k] = v
			}
		}
		return s
	}
	for _, tc := range []struct {
		name    string
		serial  Serial
		helpers []string
		want    []string
	}{
		{"nothing is serial", nil, []string{"parallel"}, notParallel},
		{"each has a reason", serial, []string{"parallel"}, nil},
		{"one has none", with("TestLate", " "), []string{"parallel"}, []string{"TestLate is serial: say why"}},
		{"a parallel one is listed", with("TestDirect", "why"), []string{"parallel"}, []string{"TestDirect is parallel"}},
		{"one that's gone is listed", with("TestGone", "why"), []string{"parallel"}, []string{"TestGone is one of the serial tests"}},
		{"the helper isn't known", serial, nil, []string{"TestHelped must start"}},
		{"the helper doesn't always make it parallel", serial, []string{"parallel", "broken"}, []string{"TestOther is parallel", "broken makes no test parallel"}},
		{"the helper is gone", serial, []string{"parallel", "gone"}, []string{"gone makes no test parallel"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := check(dir, tc.serial, tc.helpers)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Errorf("found %q, want %q", got, tc.want)
			}
			for i := range min(len(got), len(tc.want)) {
				if !strings.Contains(got[i], tc.want[i]) {
					t.Errorf("found %q, want it to contain %q", got[i], tc.want[i])
				}
			}
		})
	}
	if _, err := check(t.TempDir(), nil, nil); err == nil {
		t.Error("a directory with no tests passed")
	}
}
