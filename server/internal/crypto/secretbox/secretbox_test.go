package secretbox_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
)

func newKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, secretbox.KeySize)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func TestSealOpenRoundTrip(t *testing.T) {
	k, err := secretbox.Parse(newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	aad := []byte("entra-connection:1234")
	s, err := k.Seal([]byte("the client secret"), aad)
	if err != nil {
		t.Fatal(err)
	}
	if s.KeyVersion != 1 {
		t.Errorf("KeyVersion = %d, want 1", s.KeyVersion)
	}
	if bytes.Contains(s.Ciphertext, []byte("client secret")) {
		t.Error("the ciphertext contains the plaintext")
	}
	got, err := k.Open(s, aad)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "the client secret" {
		t.Errorf("Open = %q", got)
	}

	// Two seals of the same value differ: each has its own nonce.
	s2, _ := k.Seal([]byte("the client secret"), aad)
	if bytes.Equal(s.Ciphertext, s2.Ciphertext) {
		t.Error("sealing twice gave the same ciphertext")
	}
}

func TestOpenRejectsOtherRowsAndTampering(t *testing.T) {
	k, err := secretbox.Parse(newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	s, err := k.Seal([]byte("value"), []byte("row-a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.Open(s, []byte("row-b")); !errors.Is(err, secretbox.ErrOpen) {
		t.Errorf("Open with another row's AAD: err = %v, want ErrOpen", err)
	}
	tampered := secretbox.Sealed{KeyVersion: s.KeyVersion, Ciphertext: bytes.Clone(s.Ciphertext)}
	tampered.Ciphertext[len(tampered.Ciphertext)-1] ^= 1
	if _, err := k.Open(tampered, []byte("row-a")); !errors.Is(err, secretbox.ErrOpen) {
		t.Errorf("Open tampered: err = %v, want ErrOpen", err)
	}
	if _, err := k.Open(secretbox.Sealed{KeyVersion: 1, Ciphertext: []byte("short")}, nil); !errors.Is(err, secretbox.ErrOpen) {
		t.Errorf("Open truncated: err = %v, want ErrOpen", err)
	}
	other, _ := secretbox.Parse(newKey(t))
	if _, err := other.Open(s, []byte("row-a")); !errors.Is(err, secretbox.ErrOpen) {
		t.Errorf("Open under another key: err = %v, want ErrOpen", err)
	}
}

func TestKeyRotation(t *testing.T) {
	oldKey, newKeyValue := newKey(t), newKey(t)
	before, err := secretbox.Parse(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := before.Seal([]byte("value"), nil)

	after, err := secretbox.Parse("2:" + newKeyValue + ", 1:" + oldKey)
	if err != nil {
		t.Fatal(err)
	}
	if after.CurrentVersion() != 2 {
		t.Errorf("CurrentVersion = %d, want 2", after.CurrentVersion())
	}
	if got := after.Versions(); len(got) != 2 || got[0] != 2 || got[1] != 1 {
		t.Errorf("Versions = %v, want [2 1]", got)
	}
	if !after.NeedsResealing(s) {
		t.Error("a value sealed under version 1 doesn't need resealing")
	}
	if got, err := after.Open(s, nil); err != nil || string(got) != "value" {
		t.Errorf("Open old value = %q, %v", got, err)
	}
	s2, _ := after.Seal([]byte("value"), nil)
	if s2.KeyVersion != 2 {
		t.Errorf("new values are sealed with version %d, want 2", s2.KeyVersion)
	}

	// Dropping the old key makes old values unreadable, and says why.
	dropped, _ := secretbox.Parse("2:" + newKeyValue)
	_, err = dropped.Open(s, nil)
	if !errors.Is(err, secretbox.ErrOpen) || !strings.Contains(err.Error(), "version 1") {
		t.Errorf("Open with the old key dropped: err = %v", err)
	}
}

// CheckVersion tells a keyring that's missing a version, or older than
// what sealed a value, apart from a value that won't open.
func TestCheckVersion(t *testing.T) {
	keys, err := secretbox.Parse("3:" + newKey(t) + ",1:" + newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		version int
		want    string
	}{
		{3, ""},
		{1, ""},
		{2, "master key version 2, which LOOKOUT_MASTER_KEY doesn't list"},
		{4, "master key version 4, newer than version 3"},
	} {
		err := keys.CheckVersion(tc.version)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("CheckVersion(%d) = %v, want nil", tc.version, err)
		case tc.want != "" && (!errors.Is(err, secretbox.ErrKeyNotConfigured) || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("CheckVersion(%d) = %v, want ErrKeyNotConfigured saying %q", tc.version, err, tc.want)
		}
	}

	s, _ := keys.Seal([]byte("value"), nil)
	s.Ciphertext[0] ^= 1
	_, err = keys.Open(s, nil)
	if got := secretbox.Reason(fmt.Errorf("open it: %w", err)); !strings.HasPrefix(got, secretbox.ErrOpen.Error()) || !strings.Contains(got, "tampered") {
		t.Errorf("Reason = %q, want only secretbox's reason", got)
	}
}

func TestParseRejectsBadKeysWithoutEchoingThem(t *testing.T) {
	short := base64.StdEncoding.EncodeToString([]byte("too short"))
	for name, raw := range map[string]string{
		"empty":             "",
		"not base64":        "not base64!!",
		"wrong length":      short,
		"bad version":       "x:" + newKey(t),
		"zero version":      "0:" + newKey(t),
		"duplicate version": "1:" + newKey(t) + ",1:" + newKey(t),
		"unversioned list":  newKey(t) + "," + newKey(t),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := secretbox.Parse(raw)
			if err == nil {
				t.Fatal("Parse succeeded")
			}
			if raw != "" && strings.Contains(err.Error(), raw) || short != "" && strings.Contains(err.Error(), short) {
				t.Errorf("the error echoes the key: %v", err)
			}
		})
	}
}

func TestFromEnv(t *testing.T) {
	key := newKey(t)
	file := filepath.Join(t.TempDir(), "master-key")
	if err := os.WriteFile(file, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

	if _, err := secretbox.FromEnv(env(map[string]string{secretbox.EnvKey: key})); err != nil {
		t.Errorf("from %s: %v", secretbox.EnvKey, err)
	}
	if _, err := secretbox.FromEnv(env(map[string]string{secretbox.EnvKeyFile: file})); err != nil {
		t.Errorf("from %s: %v", secretbox.EnvKeyFile, err)
	}
	if _, err := secretbox.FromEnv(env(map[string]string{secretbox.EnvKey: key, secretbox.EnvKeyFile: file})); err == nil {
		t.Error("both set: no error")
	}
	if _, err := secretbox.FromEnv(env(map[string]string{secretbox.EnvKeyFile: file + ".missing"})); err == nil {
		t.Error("missing file: no error")
	}
	if _, err := secretbox.FromEnv(env(nil)); err == nil || !strings.Contains(err.Error(), secretbox.EnvKey) {
		t.Errorf("neither set: err = %v, want one naming %s", err, secretbox.EnvKey)
	}
}

// A value sealed with a key that isn't configured says to add it to the
// variable the keys actually came from.
func TestOpenNamesTheVariableInUse(t *testing.T) {
	old, current := newKey(t), newKey(t)
	sealedBy, err := secretbox.Parse(old)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := sealedBy.Seal([]byte("value"), []byte("row"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "master-key")
	if err := os.WriteFile(file, []byte("2:"+current+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		env    map[string]string
		source string
	}{
		{map[string]string{secretbox.EnvKey: "2:" + current}, secretbox.EnvKey},
		{map[string]string{secretbox.EnvKeyFile: file}, secretbox.EnvKeyFile},
	} {
		k, err := secretbox.FromEnv(func(name string) string { return tc.env[name] })
		if err != nil {
			t.Fatal(err)
		}
		if k.Source() != tc.source {
			t.Errorf("Source() = %q, want %q", k.Source(), tc.source)
		}
		want := "add it to " + tc.source + " alongside"
		if _, err := k.Open(sealed, []byte("row")); !errors.Is(err, secretbox.ErrOpen) || !strings.Contains(err.Error(), want) {
			t.Errorf("keys from %s: Open error = %v, want one saying %q", tc.source, err, want)
		}
	}
}

func TestPackageLevelSealAndOpen(t *testing.T) {
	k, err := secretbox.Parse(newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	secretbox.SetDefault(k)
	t.Cleanup(func() { secretbox.SetDefault(nil) })
	s, err := secretbox.Seal([]byte("value"), []byte("aad"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := secretbox.Open(s, []byte("aad"))
	if err != nil || string(got) != "value" {
		t.Errorf("Open = %q, %v", got, err)
	}
	if _, err := k.Open(s, []byte("aad")); err != nil {
		t.Errorf("the package-level Seal didn't use the default keyring: %v", err)
	}
}
