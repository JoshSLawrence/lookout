package config_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	repoRoot = "../../.."
	// The self-hosting guide is a page, and a directory of the pages it links to.
	guide          = repoRoot + "/docs/self-hosting.md"
	guidePages     = repoRoot + "/docs/self-hosting"
	settingsInDocs = guidePages + "/configuration.md"
)

// TestSelfHostingGuideListsEverySetting keeps the configuration reference,
// docs/self-hosting/configuration.md, complete: every LOOKOUT_* variable that the config
// package, the secretbox package or the web image reads must appear in it.
func TestSelfHostingGuideListsEverySetting(t *testing.T) {
	sources := []struct {
		path    string
		pattern *regexp.Regexp
	}{
		// String literals only, so comments naming a variable don't count.
		{"config.go", regexp.MustCompile(`"(LOOKOUT_[A-Z0-9_]+)"`)},
		{"../crypto/secretbox/secretbox.go", regexp.MustCompile(`"(LOOKOUT_[A-Z0-9_]+)"`)},
		{repoRoot + "/web/Dockerfile", regexp.MustCompile(`(?m)^ENV (LOOKOUT_[A-Z0-9_]+)=`)},
	}

	var names []string
	for _, src := range sources {
		found := src.pattern.FindAllStringSubmatch(readFile(t, src.path), -1)
		if len(found) == 0 {
			t.Fatalf("found no LOOKOUT_* variables in %s: has the file moved, or has the pattern stopped matching?", src.path)
		}
		for _, m := range found {
			names = append(names, m[1])
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)

	doc := readFile(t, settingsInDocs)
	for _, name := range names {
		if !strings.Contains(doc, "`"+name+"`") {
			t.Errorf("%s doesn't mention `%s`: add it, with its purpose, default and whether it's required", settingsInDocs, name)
		}
	}
}

// TestSelfHostingGuideNamesOnlyRealSettings is the other direction: every
// LOOKOUT_* variable the guide names, or LOOKOUT_<prefix>_* family, must
// still appear in the repository's code or configuration, so a renamed or
// removed variable doesn't linger in the guide.
func TestSelfHostingGuideNamesOnlyRealSettings(t *testing.T) {
	pages, err := filepath.Glob(filepath.FromSlash(guidePages + "/*.md"))
	if err != nil {
		t.Fatalf("list the guide's pages: %v", err)
	}
	if len(pages) == 0 {
		t.Fatalf("found no pages in %s: have they moved?", guidePages)
	}
	// Each variable the guide names, and the pages that name it.
	inDoc := map[string][]string{}
	variable := regexp.MustCompile(`\bLOOKOUT_[A-Z0-9_]+\*?`)
	for _, page := range append(pages, guide) {
		for _, n := range variable.FindAllString(readFile(t, page), -1) {
			if !slices.Contains(inDoc[n], page) {
				inDoc[n] = append(inDoc[n], page)
			}
		}
	}
	if len(inDoc) == 0 {
		t.Fatalf("found no LOOKOUT_* variables in %s or %s", guide, guidePages)
	}

	inCode := map[string]bool{}
	name := regexp.MustCompile(`\bLOOKOUT_[A-Z0-9_]+`)
	repo := os.DirFS(repoRoot)
	err = fs.WalkDir(repo, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "dist", "docs", "coverage", "playwright-report", "test-results":
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".md") || !d.Type().IsRegular() {
			return nil
		}
		b, err := fs.ReadFile(repo, path)
		if err != nil {
			return err
		}
		for _, n := range name.FindAllString(string(b), -1) {
			inCode[n] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("scan the repository: %v", err)
	}

	for n, where := range inDoc {
		found := inCode[n]
		if prefix, ok := strings.CutSuffix(n, "*"); ok {
			for c := range inCode {
				if strings.HasPrefix(c, prefix) {
					found = true
					break
				}
			}
		}
		if !found {
			t.Errorf("%s names `%s`, which nothing outside Markdown uses any more: update or remove it", strings.Join(where, ", "), n)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}
