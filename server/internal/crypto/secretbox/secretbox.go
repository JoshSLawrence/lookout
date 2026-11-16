// Package secretbox encrypts the client secrets of Entra connections and
// Mail connections, the only credentials Lookout stores (ADR-0002,
// ADR-0003).
//
// It uses AES-256-GCM under a deployment master key, supplied as 32 bytes
// of base64 in LOOKOUT_MASTER_KEY_FILE (preferred) or LOOKOUT_MASTER_KEY.
// Every Sealed value records the version of the key that sealed it, so the
// master key can be rotated: a Box opens values sealed under any key it
// holds and seals new ones under its current key.
//
// Callers pass additional authenticated data (AAD) that names the row and
// column a value belongs to, such as "mail_connection:<org ID>:client_secret".
// A ciphertext copied into another row then fails to open.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// Environment variables that hold the master key. Set exactly one.
const (
	EnvKey     = "LOOKOUT_MASTER_KEY"
	EnvKeyFile = "LOOKOUT_MASTER_KEY_FILE"
)

// KeySize is the length of a master key in bytes.
const KeySize = 32

// FirstKeyVersion is the version of the master key that LOOKOUT_MASTER_KEY
// or LOOKOUT_MASTER_KEY_FILE supplies.
const FirstKeyVersion = 1

const generateHint = "generate one with `openssl rand -base64 32`"

// ErrOpen means a value couldn't be decrypted: it was sealed under a key
// this Box doesn't hold, it was changed, or the AAD doesn't match.
var ErrOpen = errors.New("can't decrypt the stored value: it was sealed under a different master key, or for a different row")

// Sealed is an encrypted value and the version of the master key that
// sealed it.
type Sealed struct {
	KeyVersion int
	// Ciphertext is the GCM nonce followed by the sealed value and its tag.
	Ciphertext []byte
}

// Key is one version of the master key.
type Key struct {
	Version int
	Bytes   []byte
}

// Box seals and opens values. Its keys never reach logs or output.
type Box struct {
	current int
	aeads   map[int]cipher.AEAD
}

// New returns a Box that seals under current and also opens values sealed
// under any of older.
func New(current Key, older ...Key) (*Box, error) {
	b := &Box{current: current.Version, aeads: map[int]cipher.AEAD{}}
	for _, k := range append([]Key{current}, older...) {
		if k.Version < 1 {
			return nil, fmt.Errorf("master key version %d: versions start at 1", k.Version)
		}
		if _, dup := b.aeads[k.Version]; dup {
			return nil, fmt.Errorf("master key version %d is given twice", k.Version)
		}
		if len(k.Bytes) != KeySize {
			return nil, fmt.Errorf("master key version %d is %d bytes: it must be %d", k.Version, len(k.Bytes), KeySize)
		}
		block, err := aes.NewCipher(k.Bytes)
		if err != nil {
			return nil, fmt.Errorf("master key version %d: %w", k.Version, err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, fmt.Errorf("master key version %d: %w", k.Version, err)
		}
		b.aeads[k.Version] = aead
	}
	return b, nil
}

// Seal encrypts plaintext under the current master key, bound to aad.
func (b *Box) Seal(plaintext, aad []byte) (Sealed, error) {
	aead := b.aeads[b.current]
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(plaintext)+aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return Sealed{}, fmt.Errorf("generate nonce: %w", err)
	}
	return Sealed{KeyVersion: b.current, Ciphertext: aead.Seal(nonce, nonce, plaintext, aad)}, nil
}

// Open decrypts s, which must have been sealed with the same aad. It
// returns ErrOpen if it can't.
func (b *Box) Open(s Sealed, aad []byte) ([]byte, error) {
	aead, ok := b.aeads[s.KeyVersion]
	if !ok {
		return nil, fmt.Errorf("%w (key version %d isn't configured)", ErrOpen, s.KeyVersion)
	}
	if len(s.Ciphertext) < aead.NonceSize()+aead.Overhead() {
		return nil, ErrOpen
	}
	n := aead.NonceSize()
	plaintext, err := aead.Open(nil, s.Ciphertext[:n], s.Ciphertext[n:], aad)
	if err != nil {
		return nil, ErrOpen
	}
	return plaintext, nil
}

// CurrentVersion is the version of the key Seal uses.
func (b *Box) CurrentVersion() int { return b.current }

// String implements fmt.Stringer without revealing any key.
func (b *Box) String() string { return fmt.Sprintf("secretbox.Box{current key version %d}", b.current) }

// GoString implements fmt.GoStringer, which covers %#v.
func (b *Box) GoString() string { return b.String() }

// LogValue implements slog.LogValuer.
func (b *Box) LogValue() slog.Value { return slog.StringValue(b.String()) }

// ParseKey decodes a base64 master key. Its errors never echo the value.
func ParseKey(encoded string) ([]byte, error) {
	encoded = strings.TrimSpace(encoded)
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		key, err = base64.RawStdEncoding.DecodeString(encoded)
	}
	if err != nil {
		return nil, fmt.Errorf("the master key isn't base64: %s", generateHint)
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("the master key is %d bytes, not %d: %s", len(key), KeySize, generateHint)
	}
	return key, nil
}

// Load reads the master key from LOOKOUT_MASTER_KEY_FILE or
// LOOKOUT_MASTER_KEY through getenv. It returns (nil, nil) if neither is
// set, so the caller decides whether that's allowed. Its errors never echo
// the key.
func Load(getenv func(string) string) (*Box, error) {
	value, file := strings.TrimSpace(getenv(EnvKey)), strings.TrimSpace(getenv(EnvKeyFile))
	switch {
	case value != "" && file != "":
		return nil, fmt.Errorf("both %s and %s are set: set only one", EnvKey, EnvKeyFile)
	case value == "" && file == "":
		return nil, nil
	case file != "":
		b, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			return nil, fmt.Errorf("%s is %q, which can't be read: check the path and its permissions: %w", EnvKeyFile, file, err)
		}
		value = string(b)
	}
	key, err := ParseKey(value)
	if err != nil {
		name := EnvKey
		if file != "" {
			name = EnvKeyFile
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return New(Key{Version: FirstKeyVersion, Bytes: key})
}

// Fake returns a Box with a fixed, publicly known key, for fake mode only.
// Anything it seals is readable by anyone with Lookout's source.
func Fake() *Box {
	key := sha256.Sum256([]byte("lookout fake-mode master key: never use it for real client secrets"))
	b, err := New(Key{Version: FirstKeyVersion, Bytes: key[:]})
	if err != nil {
		panic(err)
	}
	return b
}
