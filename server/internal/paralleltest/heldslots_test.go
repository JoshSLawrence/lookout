package paralleltest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const slotsSource = `package p

import "testing"

func parallel(t *testing.T) {
	t.Parallel()
	hold(t, 1)
}

func hold(t *testing.T, n int) {}

func scene(t *testing.T) { parallel(t) }

func each(t *testing.T) { parallel(t) }

func TestFree(t *testing.T) {
	t.Parallel()
	t.Run("a", func(t *testing.T) { parallel(t) })
}

func TestLeaf(t *testing.T) {
	parallel(t)
	t.Run("a", func(t *testing.T) { t.Log("no slot") })
}

func TestHolds(t *testing.T) {
	parallel(t)
	t.Run("a", func(t *testing.T) { parallel(t) })
}

func TestHoldsSeveral(t *testing.T) {
	t.Parallel()
	hold(t, 2)
	for _, name := range []string{"a", "b"} {
		t.Run(name, func(t *testing.T) {
			if name != "" {
				hold(t, 1)
			}
		})
	}
}

func TestHoldsByHelper(t *testing.T) {
	scene(t)
	t.Run("a", func(t *testing.T) { scene(t) })
}

func TestHoldsNamed(t *testing.T) {
	parallel(t)
	t.Run("a", each)
}
`

// TestCheckHeldSlots checks what CheckHeldSlots finds in a package's source:
// each test that takes a slot while its subtests wait for theirs, however it
// or they take one, apart from the owners.
func TestCheckHeldSlots(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "p_test.go"), []byte(slotsSource), 0o600); err != nil {
		t.Fatal(err)
	}
	holding := []string{"TestHolds takes a slot", "TestHoldsSeveral takes a slot", "TestHoldsByHelper takes a slot", "TestHoldsNamed takes a slot"}
	for _, tc := range []struct {
		name   string
		owners Owners
		takers []string
		want   []string
	}{
		{"no owners", nil, []string{"parallel", "hold"}, holding},
		{"an owner", Owners{"TestHoldsSeveral": "why"}, []string{"parallel", "hold"},
			[]string{"TestHolds takes", "TestHoldsByHelper takes", "TestHoldsNamed takes"}},
		{"an owner with no reason", Owners{"TestHolds": " "}, []string{"parallel", "hold"},
			[]string{"TestHolds is one of the owners: say why", "TestHoldsSeveral takes", "TestHoldsByHelper takes", "TestHoldsNamed takes"}},
		{"an owner that holds none", Owners{"TestFree": "why", "TestGone": "why"}, []string{"parallel", "hold"},
			append(holding[:4:4], "TestFree is one of the owners, but", "TestGone is one of the owners, but")},
		{"a taker that's gone", nil, []string{"parallel", "hold", "gone"}, append([]string{"gone takes no slot"}, holding...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := checkHeldSlots(dir, tc.owners, tc.takers)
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
}
