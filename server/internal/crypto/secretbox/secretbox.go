// Package secretbox encrypts the client secrets of Lookout's own
// connections (Entra connections, Mail connections and Key Vault connections)
// for storage in Postgres (ADR-0003). Nothing else is ever stored this way: client secrets
// that rotations generate exist only in memory (ADR-0002).
//
// It uses AES-256-GCM under a master key from deployment config,
// LOOKOUT_MASTER_KEY or LOOKOUT_MASTER_KEY_FILE. Every Sealed value records
// the version of the key that sealed it, so the master key can be rotated:
// configure the new key alongside the old one, with a higher version, and
// new values are sealed with it while old ones still open.
//
// The configured value is either one base64-encoded 32-byte key, which is
// version 1, or a comma-separated list of <version>:<base64 key> entries,
// such as "2:<new key>,1:<old key>". The highest version seals.
//
// Bind each ciphertext to the row it belongs to with additional
// authenticated data (AAD), such as the connection's ID, so a ciphertext
// copied onto another row won't open.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Environment variable names. Set one, not both.
const (
	EnvKey     = "LOOKOUT_MASTER_KEY"
	EnvKeyFile = "LOOKOUT_MASTER_KEY_FILE"
)

// KeySize is the length of a master key: AES-256.
const KeySize = 32

// Sealed is an encrypted value and the version of the master key that
// sealed it. Store both.
type Sealed struct {
	KeyVersion int
	// Ciphertext is the GCM nonce followed by the sealed data and its tag.
	Ciphertext []byte
}

// ErrOpen means a Sealed value didn't open: it was sealed under a key that
// isn't configured, with different AAD, or it was tampered with.
var ErrOpen = errors.New("secretbox: can't decrypt the value")

// Keyring holds the configured master keys.
type Keyring struct {
	current int
	aeads   map[int]cipher.AEAD
	// source is the variable the keys came from, for error messages.
	source string
}

// Parse reads a keyring from the configured value: one base64 key (version
// 1), or comma-separated <version>:<base64 key> entries. It never includes
// key material in its errors.
func Parse(raw string) (*Keyring, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("no master key: set %s or %s to a base64-encoded %d-byte key, such as the output of `openssl rand -base64 32`", EnvKey, EnvKeyFile, KeySize)
	}
	k := &Keyring{aeads: map[int]cipher.AEAD{}, source: EnvKey}
	entries := strings.Split(raw, ",")
	for i, entry := range entries {
		entry = strings.TrimSpace(entry)
		version, encoded := 1, entry
		if v, key, ok := strings.Cut(entry, ":"); ok {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 1 {
				return nil, fmt.Errorf("master key entry %d has version %q: use a whole number from 1, as in 2:<base64 key>", i+1, v)
			}
			version, encoded = n, strings.TrimSpace(key)
		} else if len(entries) > 1 {
			return nil, fmt.Errorf("master key entry %d has no version: with more than one key, write each as <version>:<base64 key>", i+1)
		}
		if _, dup := k.aeads[version]; dup {
			return nil, fmt.Errorf("master key version %d appears twice: give each key its own version", version)
		}
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(key) != KeySize {
			return nil, fmt.Errorf("master key version %d isn't a base64-encoded %d-byte key: generate one with `openssl rand -base64 32`", version, KeySize)
		}
		aead, err := newAEAD(key)
		if err != nil {
			return nil, err
		}
		k.aeads[version] = aead
		if version > k.current {
			k.current = version
		}
	}
	return k, nil
}

// FromEnv reads the keyring from EnvKey, or from the file EnvKeyFile names.
func FromEnv(getenv func(string) string) (*Keyring, error) {
	value, file := strings.TrimSpace(getenv(EnvKey)), strings.TrimSpace(getenv(EnvKeyFile))
	switch {
	case value != "" && file != "":
		return nil, fmt.Errorf("both %s and %s are set: set only one", EnvKey, EnvKeyFile)
	case file != "":
		b, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			return nil, fmt.Errorf("%s is %q, which can't be read: check the path and its permissions: %w", EnvKeyFile, file, err)
		}
		value = string(b)
	}
	k, err := Parse(value)
	if err != nil {
		return nil, err
	}
	if file != "" {
		k.source = EnvKeyFile
	}
	return k, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secretbox: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secretbox: %w", err)
	}
	return aead, nil
}

// Source is the environment variable the keys came from: EnvKeyFile if
// FromEnv read them from a file, and otherwise EnvKey. Error messages that
// ask for a key to be added name it.
func (k *Keyring) Source() string { return k.source }

// CurrentVersion is the version of the key that Seal uses.
func (k *Keyring) CurrentVersion() int { return k.current }

// Versions lists the configured key versions, newest first.
func (k *Keyring) Versions() []int {
	vs := make([]int, 0, len(k.aeads))
	for v := range k.aeads {
		vs = append(vs, v)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(vs)))
	return vs
}

// ErrKeyNotConfigured means a value was sealed with a master key version
// that the keyring doesn't have, so nothing sealed with it opens.
var ErrKeyNotConfigured = errors.New("secretbox: master key version isn't configured")

// CheckVersion returns an error wrapping ErrKeyNotConfigured, saying what
// to do, if the keyring has no key of version.
func (k *Keyring) CheckVersion(version int) error {
	if _, ok := k.aeads[version]; ok {
		return nil
	}
	if version > k.current {
		return fmt.Errorf("%w: values are sealed with master key version %d, newer than version %d, the newest in %s: give every Lookout component the same keyring",
			ErrKeyNotConfigured, version, k.current, k.source)
	}
	return fmt.Errorf("%w: values are sealed with master key version %d, which %s doesn't list: add it back alongside the current key",
		ErrKeyNotConfigured, version, k.source)
}

// Tally counts stored values, by the master key version that sealed them,
// that open and that don't, so a caller can tell a keyring with a wrong
// key from one value that was tampered with.
type Tally map[int]*Counts

// Counts is how many values sealed with one master key version open, and
// how many don't.
type Counts struct{ Open, Unopenable int }

// Add counts one value sealed with version, which opened if opened.
func (t Tally) Add(version int, opened bool) {
	c := t[version]
	if c == nil {
		c = &Counts{}
		t[version] = c
	}
	if opened {
		c.Open++
	} else {
		c.Unopenable++
	}
}

// Reason is why a value didn't open, from an error wrapping ErrOpen,
// without what wraps it.
func Reason(err error) string {
	reason := err.Error()
	if i := strings.Index(reason, ErrOpen.Error()); i >= 0 {
		reason = reason[i:]
	}
	return reason
}

// SealVersion encrypts plaintext under the key of version, which needn't be
// the current one, bound to aad. Only key check values (package keycheck)
// need it: everything else is sealed with Seal.
func (k *Keyring) SealVersion(version int, plaintext, aad []byte) (Sealed, error) {
	aead, ok := k.aeads[version]
	if !ok {
		return Sealed{}, k.CheckVersion(version)
	}
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(plaintext)+aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return Sealed{}, fmt.Errorf("secretbox: read random nonce: %w", err)
	}
	return Sealed{KeyVersion: version, Ciphertext: aead.Seal(nonce, nonce, plaintext, aad)}, nil
}

// Seal encrypts plaintext under the current key, bound to aad.
func (k *Keyring) Seal(plaintext, aad []byte) (Sealed, error) {
	return k.SealVersion(k.current, plaintext, aad)
}

// Open decrypts s, which must have been sealed with the same aad.
func (k *Keyring) Open(s Sealed, aad []byte) ([]byte, error) {
	aead, ok := k.aeads[s.KeyVersion]
	if !ok {
		return nil, fmt.Errorf("%w: it was sealed with master key version %d, which isn't configured: add it to %s alongside the current key", ErrOpen, s.KeyVersion, k.source)
	}
	if len(s.Ciphertext) < aead.NonceSize()+aead.Overhead() {
		return nil, fmt.Errorf("%w: the ciphertext is truncated", ErrOpen)
	}
	nonce, sealed := s.Ciphertext[:aead.NonceSize()], s.Ciphertext[aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, sealed, aad)
	if err != nil {
		return nil, fmt.Errorf("%w: it was tampered with, or belongs to another record", ErrOpen)
	}
	return plain, nil
}

// NeedsResealing reports whether s was sealed with an older key than the
// current one, so it should be opened and sealed again.
func (k *Keyring) NeedsResealing(s Sealed) bool { return s.KeyVersion != k.current }

// The process-wide keyring behind the package-level Seal and Open.
var (
	defaultMu  sync.Mutex
	defaultKey *Keyring
)

// SetDefault makes k the keyring that the package-level Seal and Open use.
// Lookout calls it at start-up with the keyring from its configuration.
func SetDefault(k *Keyring) {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	defaultKey = k
}

func defaultKeyring() (*Keyring, error) {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	if defaultKey == nil {
		k, err := FromEnv(os.Getenv)
		if err != nil {
			return nil, err
		}
		defaultKey = k
	}
	return defaultKey, nil
}

// Seal encrypts plaintext with the process-wide keyring: the one passed to
// SetDefault, or else the one configured in the environment.
func Seal(plaintext []byte, aad []byte) (Sealed, error) {
	k, err := defaultKeyring()
	if err != nil {
		return Sealed{}, err
	}
	return k.Seal(plaintext, aad)
}

// Open decrypts s with the process-wide keyring.
func Open(s Sealed, aad []byte) ([]byte, error) {
	k, err := defaultKeyring()
	if err != nil {
		return nil, err
	}
	return k.Open(s, aad)
}
