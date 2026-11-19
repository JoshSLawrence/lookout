package notify

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/mail"
)

var update = flag.Bool("update", false, "rewrite testdata/golden from the templates")

// goldenDir holds each sample's rendered email.
const goldenDir = "testdata/golden"

// samplesEnv names the directory `mise run email:samples` renders the
// sample set into.
const samplesEnv = "LOOKOUT_EMAIL_SAMPLES"

// renderSample renders s as the Deliverer would for sampleRecipient(s), with its
// reason (sampleReason).
func renderSample(t *testing.T, s sample) mail.Message {
	t.Helper()
	raw, err := json.Marshal(s.data)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := render(s.kind, raw, sampleRecipient(s), sampleReason(s), sampleBaseURL, sampleOrgSlug, sampleNow)
	if err != nil {
		t.Fatalf("render %s: %v", s.name, err)
	}
	return msg
}

// sampleFiles are a sample's files, by name: its subject, text and HTML.
func sampleFiles(name string, msg mail.Message) map[string]string {
	return map[string]string{
		name + ".subject.txt": msg.Subject + "\n",
		name + ".txt":         msg.Text,
		name + ".html":        msg.HTML,
	}
}

// goldenFiles are the files TestGolden compares and `mise run
// email:samples` writes, by name: each sample's, and each component
// gallery's HTML.
func goldenFiles(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, s := range samples() {
		maps.Copy(files, sampleFiles(s.name, renderSample(t, s)))
	}
	for _, g := range componentGalleries {
		files[galleryFile(g)] = renderGallery(t, g).HTML
	}
	return files
}

// TestGolden renders each sample and component gallery and compares it,
// byte for byte, with its files in testdata/golden. After changing a
// template, run `go test ./internal/notify -update` and review the diff.
func TestGolden(t *testing.T) {
	golden, err := os.OpenRoot(goldenDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = golden.Close() })

	files := goldenFiles(t)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		got := files[name]
		path := filepath.Join(goldenDir, name)
		if *update {
			if err := golden.WriteFile(name, []byte(got), 0o600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		old, err := golden.ReadFile(name)
		if err != nil {
			t.Errorf("%s: %v: run `go test ./internal/notify -update` to write it", path, err)
			continue
		}
		if !bytes.Equal(old, []byte(got)) {
			t.Errorf("%s differs from what the templates render: if the change is intended, run `go test ./internal/notify -update` and review the diff\n%s",
				path, firstDifference(string(old), got))
		}
	}

	// A golden file whose sample or gallery has gone is stale.
	entries, err := fs.ReadDir(golden.FS(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if _, ok := files[e.Name()]; ok {
			continue
		}
		if *update {
			if err := golden.Remove(e.Name()); err != nil {
				t.Fatal(err)
			}
			continue
		}
		t.Errorf("%s has no sample: run `go test ./internal/notify -update` to remove it", filepath.Join(goldenDir, e.Name()))
	}
}

// firstDifference shows the first line where got differs from want.
func firstDifference(want, got string) string {
	wl, gl := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := range max(len(wl), len(gl)) {
		var w, g string
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if w != g {
			return fmt.Sprintf("line %d:\n  golden: %s\n  render: %s", i+1, w, g)
		}
	}
	return ""
}

// TestSamplesCoverEveryKind: each Kind has a sample, so its templates have
// golden files.
func TestSamplesCoverEveryKind(t *testing.T) {
	var names []string
	covered := map[Kind]bool{}
	for _, s := range samples() {
		covered[s.kind] = true
		if slices.Contains(names, s.name) {
			t.Errorf("two samples are called %s", s.name)
		}
		names = append(names, s.name)
	}
	for k := range kinds {
		if !covered[k] {
			t.Errorf("kind %s has no sample: add one to samples_test.go, then run `go test ./internal/notify -update`", k)
		}
	}
}

// TestWriteSamples renders the sample set, the component galleries and the
// gallery page that shows them all (galleryIndexFile) into the existing
// directory LOOKOUT_EMAIL_SAMPLES names, for `mise run email:samples`.
// Without it, it's skipped.
func TestWriteSamples(t *testing.T) {
	dir := os.Getenv(samplesEnv)
	if dir == "" {
		t.Skipf("set %s to a directory to render the email samples into it", samplesEnv)
	}
	// Each file is written inside the directory, whatever its name.
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("open %s: %v: create the directory first", samplesEnv, err)
	}
	t.Cleanup(func() { _ = root.Close() })
	files := goldenFiles(t)
	files[galleryIndexFile] = galleryIndex(t)
	for name, content := range files {
		if err := root.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("wrote %d files to %s", len(files), dir)
}

// renderedEmail is an email the design checks read: a sample, or a
// component gallery.
type renderedEmail struct {
	name string
	msg  mail.Message
	// manage is the path its footer's "Manage your notifications" links
	// to, under sampleBaseURL.
	manage string
}

// allEmails renders every sample and component gallery.
func allEmails(t *testing.T) []renderedEmail {
	t.Helper()
	var out []renderedEmail
	for _, s := range samples() {
		out = append(out, renderedEmail{s.name, renderSample(t, s), ManageNotificationsPath(s.kind, sampleReason(s).Kind, sampleOrgSlug)})
	}
	for _, g := range componentGalleries {
		out = append(out, renderedEmail{galleryFile(g), renderGallery(t, g), sampleManagePath})
	}
	return out
}
