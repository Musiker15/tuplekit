// SPDX-License-Identifier: AGPL-3.0-only

// Package secrets encrypts credentials at rest with XChaCha20-Poly1305.
package secrets

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/chacha20poly1305"
)

// KeySize is the length of a master key in bytes.
const KeySize = chacha20poly1305.KeySize

const (
	formatVersion = 1
	keyIDSize     = 8
	headerSize    = 1 + keyIDSize + chacha20poly1305.NonceSizeX
)

// ErrUnknownKey means a value was encrypted with a key that is not loaded.
var ErrUnknownKey = errors.New("value was encrypted with an unknown master key")

// Keyring encrypts with its primary key and decrypts with any loaded key.
type Keyring struct {
	primary []byte
	keys    map[[keyIDSize]byte][]byte
}

func keyID(key []byte) [keyIDSize]byte {
	sum := sha256.Sum256(append([]byte("tuplekit-key-id:"), key...))
	var id [keyIDSize]byte
	copy(id[:], sum[:keyIDSize])
	return id
}

// NewKeyring builds a keyring. The first key encrypts; all keys decrypt.
func NewKeyring(primary []byte, others ...[]byte) (*Keyring, error) {
	k := &Keyring{keys: map[[keyIDSize]byte][]byte{}}
	for i, key := range append([][]byte{primary}, others...) {
		if len(key) != KeySize {
			return nil, fmt.Errorf("master key %d has %d bytes, want %d", i, len(key), KeySize)
		}
		k.keys[keyID(key)] = bytes.Clone(key)
	}
	k.primary = k.keys[keyID(primary)]
	return k, nil
}

// GenerateKey returns a new random master key.
func GenerateKey() []byte {
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		panic(err)
	}
	return key
}

// EncodeKey returns the text form of a key as stored in key files.
func EncodeKey(key []byte) string { return base64.StdEncoding.EncodeToString(key) + "\n" }

// DecodeKey parses the text form of a key.
func DecodeKey(text string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, fmt.Errorf("master key is not valid base64: %w", err)
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("master key has %d bytes, want %d", len(key), KeySize)
	}
	return key, nil
}

// Encrypt seals plaintext. The associated data binds the ciphertext to its
// place, for example "connection:<id>:password", so it cannot be moved.
func (k *Keyring) Encrypt(associated string, plaintext []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(k.primary)
	if err != nil {
		return nil, err
	}
	out := make([]byte, headerSize, headerSize+len(plaintext)+aead.Overhead())
	out[0] = formatVersion
	id := keyID(k.primary)
	copy(out[1:], id[:])
	nonce := out[1+keyIDSize : headerSize]
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(out, nonce, plaintext, []byte(associated)), nil
}

// Decrypt opens a value produced by Encrypt with the same associated data.
func (k *Keyring) Decrypt(associated string, blob []byte) ([]byte, error) {
	if len(blob) < headerSize || blob[0] != formatVersion {
		return nil, errors.New("encrypted value has an unknown format")
	}
	var id [keyIDSize]byte
	copy(id[:], blob[1:1+keyIDSize])
	key, ok := k.keys[id]
	if !ok {
		return nil, ErrUnknownKey
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, blob[1+keyIDSize:headerSize], blob[headerSize:], []byte(associated))
	if err != nil {
		return nil, errors.New("encrypted value is damaged or belongs elsewhere")
	}
	return plain, nil
}

// IsPrimary reports whether blob was encrypted with the primary key.
func (k *Keyring) IsPrimary(blob []byte) bool {
	if len(blob) < headerSize {
		return false
	}
	id := keyID(k.primary)
	return bytes.Equal(blob[1:1+keyIDSize], id[:])
}
