package config_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestSelfHostingGuideListsEverySetting keeps the configuration reference in
// docs/self-hosting.md complete: every LOOKOUT_* variable that the config
// package, the secretbox package or the web image reads must appear in it.
func TestSelfHostingGuideListsEverySetting(t *testing.T) {
	const guide = "../../../docs/self-hosting.md"
	sources := []struct {
		path    string
		pattern *regexp.Regexp
	}{
		// String literals only, so comments naming a variable don't count.
		{"config.go", regexp.MustCompile(`"(LOOKOUT_[A-Z0-9_]+)"`)},
		{"../crypto/secretbox/secretbox.go", regexp.MustCompile(`"(LOOKOUT_[A-Z0-9_]+)"`)},
		{"../../../web/Dockerfile", regexp.MustCompile(`(?m)^ENV (LOOKOUT_[A-Z0-9_]+)=`)},
	}

	var names []string
	for _, src := range sources {
		b, err := os.ReadFile(filepath.FromSlash(src.path))
		if err != nil {
			t.Fatalf("read %s: %v", src.path, err)
		}
		found := src.pattern.FindAllStringSubmatch(string(b), -1)
		if len(found) == 0 {
			t.Fatalf("found no LOOKOUT_* variables in %s: has the file moved, or has the pattern stopped matching?", src.path)
		}
		for _, m := range found {
			names = append(names, m[1])
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)

	b, err := os.ReadFile(filepath.FromSlash(guide))
	if err != nil {
		t.Fatalf("read %s: %v", guide, err)
	}
	doc := string(b)
	for _, name := range names {
		if !strings.Contains(doc, "`"+name+"`") {
			t.Errorf("%s doesn't mention `%s`: add it to the configuration reference, with its purpose, default and whether it's required", guide, name)
		}
	}
}
