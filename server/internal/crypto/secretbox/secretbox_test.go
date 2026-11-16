package secretbox_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JoshSLawrence/lookout-v3/server/internal/crypto/secretbox"
	"github.com/JoshSLawrence/lookout-v3/server/internal/logging"
)

func randomKey(t *testing.T, version int) secretbox.Key {
	t.Helper()
	k := make([]byte, secretbox.KeySize)
	if _, err := rand.Read(k); err != nil {
		t.Fatal(err)
	}
	return secretbox.Key{Version: version, Bytes: k}
}

func newBox(t *testing.T, current secretbox.Key, older ...secretbox.Key) *secretbox.Box {
	t.Helper()
	b, err := secretbox.New(current, older...)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSealOpenRoundTrip(t *testing.T) {
	b := newBox(t, randomKey(t, 1))
	aad := []byte("mail_connection:org-1:client_secret")
	s, err := b.Seal([]byte("hunter2"), aad)
	if err != nil {
		t.Fatal(err)
	}
	if s.KeyVersion != 1 {
		t.Errorf("KeyVersion = %d, want 1", s.KeyVersion)
	}
	if bytes.Contains(s.Ciphertext, []byte("hunter2")) {
		t.Error("the ciphertext contains the plaintext")
	}
	got, err := b.Open(s, aad)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hunter2" {
		t.Errorf("Open = %q", got)
	}

	again, err := b.Seal([]byte("hunter2"), aad)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(again.Ciphertext, s.Ciphertext) {
		t.Error("sealing twice gave the same ciphertext: the nonce isn't random")
	}
}

func TestOpenRejectsAnotherRowOrTampering(t *testing.T) {
	b := newBox(t, randomKey(t, 1))
	s, err := b.Seal([]byte("value"), []byte("row-a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Open(s, []byte("row-b")); !errors.Is(err, secretbox.ErrOpen) {
		t.Errorf("Open with another row's AAD: %v, want ErrOpen", err)
	}
	flipped := secretbox.Sealed{KeyVersion: 1, Ciphertext: bytes.Clone(s.Ciphertext)}
	flipped.Ciphertext[len(flipped.Ciphertext)-1] ^= 1
	if _, err := b.Open(flipped, []byte("row-a")); !errors.Is(err, secretbox.ErrOpen) {
		t.Errorf("Open tampered: %v, want ErrOpen", err)
	}
	if _, err := b.Open(secretbox.Sealed{KeyVersion: 1, Ciphertext: []byte("short")}, nil); !errors.Is(err, secretbox.ErrOpen) {
		t.Errorf("Open truncated: %v, want ErrOpen", err)
	}
	other := newBox(t, randomKey(t, 1))
	if _, err := other.Open(s, []byte("row-a")); !errors.Is(err, secretbox.ErrOpen) {
		t.Errorf("Open under another key: %v, want ErrOpen", err)
	}
}

func TestKeyRotation(t *testing.T) {
	v1, v2 := randomKey(t, 1), randomKey(t, 2)
	old := newBox(t, v1)
	s1, err := old.Seal([]byte("before"), nil)
	if err != nil {
		t.Fatal(err)
	}

	rotated := newBox(t, v2, v1)
	if got, err := rotated.Open(s1, nil); err != nil || string(got) != "before" {
		t.Errorf("Open a value sealed under v1 = %q, %v", got, err)
	}
	s2, err := rotated.Seal([]byte("after"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if s2.KeyVersion != 2 {
		t.Errorf("new values sealed under version %d, want 2", s2.KeyVersion)
	}
	if _, err := old.Open(s2, nil); !errors.Is(err, secretbox.ErrOpen) {
		t.Errorf("a Box without v2 opened a v2 value: %v", err)
	}
}

func TestNewRejectsBadKeys(t *testing.T) {
	for name, keys := range map[string][]secretbox.Key{
		"short":     {{Version: 1, Bytes: make([]byte, 16)}},
		"version 0": {{Version: 0, Bytes: make([]byte, 32)}},
		"duplicate": {{Version: 1, Bytes: make([]byte, 32)}, {Version: 1, Bytes: make([]byte, 32)}},
	} {
		if _, err := secretbox.New(keys[0], keys[1:]...); err == nil {
			t.Errorf("%s: New succeeded", name)
		}
	}
}

func TestLoad(t *testing.T) {
	raw := randomKey(t, 1).Bytes
	encoded := base64.StdEncoding.EncodeToString(raw)
	file := filepath.Join(t.TempDir(), "master-key")
	if err := os.WriteFile(file, []byte(encoded+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := func(vars map[string]string) func(string) string { return func(k string) string { return vars[k] } }

	fromValue, err := secretbox.Load(env(map[string]string{secretbox.EnvKey: encoded}))
	if err != nil || fromValue == nil {
		t.Fatalf("Load from %s: %v", secretbox.EnvKey, err)
	}
	fromFile, err := secretbox.Load(env(map[string]string{secretbox.EnvKeyFile: file}))
	if err != nil || fromFile == nil {
		t.Fatalf("Load from %s: %v", secretbox.EnvKeyFile, err)
	}
	// Both hold the same key.
	s, err := fromValue.Seal([]byte("x"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fromFile.Open(s, nil); err != nil {
		t.Errorf("the key from the file differs from the key from the variable: %v", err)
	}

	if b, err := secretbox.Load(env(nil)); b != nil || err != nil {
		t.Errorf("Load with nothing set = %v, %v; want nil, nil", b, err)
	}

	short := base64.StdEncoding.EncodeToString(raw[:16])
	for name, vars := range map[string]map[string]string{
		"both":      {secretbox.EnvKey: encoded, secretbox.EnvKeyFile: file},
		"not b64":   {secretbox.EnvKey: "not base64 at all!" + encoded},
		"too short": {secretbox.EnvKey: short},
		"no file":   {secretbox.EnvKeyFile: filepath.Join(t.TempDir(), "missing")},
	} {
		_, err := secretbox.Load(env(vars))
		if err == nil {
			t.Errorf("%s: Load succeeded", name)
			continue
		}
		if strings.Contains(err.Error(), encoded) || strings.Contains(err.Error(), short) {
			t.Errorf("%s: the error echoes the key: %v", name, err)
		}
	}
}

func TestBoxNeverPrintsItsKey(t *testing.T) {
	k := randomKey(t, 3)
	b := newBox(t, k)
	var buf bytes.Buffer
	logging.New(&buf, slog.LevelDebug).Info("box", "box", b, "masterKey", base64.StdEncoding.EncodeToString(k.Bytes))
	out := buf.String() + fmt.Sprintf("%v %+v %#v %s", b, b, b, b)
	for _, leak := range []string{base64.StdEncoding.EncodeToString(k.Bytes), hex.EncodeToString(k.Bytes), string(k.Bytes)} {
		if strings.Contains(out, leak) {
			t.Fatalf("the master key leaked:\n%s", out)
		}
	}
	if !strings.Contains(out, "current key version 3") {
		t.Errorf("Box doesn't describe itself: %s", out)
	}
}

func TestFakeIsStable(t *testing.T) {
	s, err := secretbox.Fake().Seal([]byte("x"), []byte("aad"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := secretbox.Fake().Open(s, []byte("aad")); err != nil || string(got) != "x" {
		t.Errorf("a second fake Box can't open the first one's value: %q, %v", got, err)
	}
}
