package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

var (
	testPackages = []string{"example.com/a", splitPackage, "example.com/b"}
	testTests    = []string{"TestC", "TestA", "TestAB", "ExampleB", "FuzzA", "TestA_B"}
)

// TestSplit checks that however many shards there are, they run every test
// once, and that the same tests give the same shards.
func TestSplit(t *testing.T) {
	t.Parallel()
	for m := 1; m <= 1+len(testTests); m++ {
		shards := split(testPackages, testTests, m)
		if len(shards) != m {
			t.Errorf("%d shards, want %d", len(shards), m)
		}
		if err := verify(shards, testPackages, testTests); err != nil {
			t.Errorf("%d shards: %v", m, err)
		}
		reordered := slices.Sorted(slices.Values(testTests))
		if again := split(testPackages, reordered, m); fmt.Sprint(again) != fmt.Sprint(shards) {
			t.Errorf("%d shards: %v, and from the tests in another order %v", m, shards, again)
		}
	}
	// Shard 1 doesn't list the tests.
	if err := verify(split(testPackages, nil, 3), testPackages, nil); err != nil {
		t.Errorf("3 shards' packages: %v", err)
	}
	got := split(testPackages, testTests, 3)[2].args()
	if want := []string{"-run", "^(FuzzA|TestAB|TestC)$", splitPackage}; !slices.Equal(got, want) {
		t.Errorf("shard 3 of 3 is %q, want %q", got, want)
	}
}

// TestVerifyCatchesBrokenSplits checks that verify notices each way that
// shards can run something other than every test once.
func TestVerifyCatchesBrokenSplits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		damage     func(s []shard) []shard
	}{
		{"a test is left out", "runs 0 times", func(s []shard) []shard { s[1].tests = s[1].tests[1:]; return s }},
		{"a test is in two shards", "TestA runs 2 times", func(s []shard) []shard { s[1].tests = []string{"TestA"}; s[2].tests = []string{"TestA"}; return s }},
		{"a shard is left out", "runs 0 times", func(s []shard) []shard { return s[:2] }},
		{"a package is left out", "example.com/a runs 0 times", func(s []shard) []shard { s[0].packages = s[0].packages[1:]; return s }},
		{"a package is in two shards", "example.com/a runs 2 times", func(s []shard) []shard {
			return append(s, shard{packages: []string{"example.com/a"}})
		}},
		{"a package that isn't one", "example.com/z isn't one of the packages", func(s []shard) []shard {
			s[0].packages = append(s[0].packages, "example.com/z")
			return s
		}},
		{"part of another package", "shard 2 runs only some of example.com/b's tests", func(s []shard) []shard {
			s[0].packages, s[1].packages = []string{"example.com/a"}, append(s[1].packages, "example.com/b")
			return s
		}},
		{"the whole split package as well", "runs 2 times", func(s []shard) []shard { return append(s, shard{packages: []string{splitPackage}}) }},
		{"a shard is empty", "shard 4 is empty", func(s []shard) []shard { return append(s, shard{}) }},
	} {
		err := verify(tc.damage(split(testPackages, testTests, 3)), testPackages, testTests)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want an error containing %q", tc.name, err, tc.want)
		}
	}
	if err := verify(split(testPackages, nil, 3)[:1], testPackages, nil); err == nil {
		t.Error("a split package that no shard runs passed")
	}
	// One test can't be shared between two shards.
	if err := verify(split(testPackages, testTests[:1], 3), testPackages, testTests[:1]); err == nil {
		t.Error("a shard with none of the tests passed, though it'd run them all")
	}
	without := []string{"example.com/a"}
	if err := verify(split(without, testTests, 1), without, testTests); err == nil {
		t.Error("a split package that isn't one of the packages passed")
	}
}

func TestParseShard(t *testing.T) {
	t.Parallel()
	if n, m, err := parseShard("2/3"); n != 2 || m != 3 || err != nil {
		t.Errorf("2/3 is %d of %d, %v", n, m, err)
	}
	for _, s := range []string{"", "2", "0/3", "4/3", "-1/3", "a/b", "1/2/3", "/", "1/"} {
		if n, m, err := parseShard(s); err == nil {
			t.Errorf("%q is %d of %d, want an error", s, n, m)
		}
	}
}
