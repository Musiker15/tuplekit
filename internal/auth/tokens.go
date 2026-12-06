// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// RandomBytes returns n bytes from the operating system's random source.
func RandomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on supported systems
	}
	return b
}

// NewToken returns a 256-bit random token in URL-safe base64.
func NewToken() string { return base64.RawURLEncoding.EncodeToString(RandomBytes(32)) }

// NewID returns a random identifier for database rows.
func NewID() string { return hex.EncodeToString(RandomBytes(12)) }

// HashToken returns the SHA-256 of a token. Only hashes are stored, so a copy
// of the database does not contain usable session or invite tokens.
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

const recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// NewRecoveryCodes returns n codes like "k7wq-m2xr-9fhd".
func NewRecoveryCodes(n int) []string {
	codes := make([]string, n)
	for i := range codes {
		raw := RandomBytes(12)
		var sb strings.Builder
		for j, b := range raw {
			if j > 0 && j%4 == 0 {
				sb.WriteByte('-')
			}
			sb.WriteByte(recoveryAlphabet[int(b)%len(recoveryAlphabet)])
		}
		codes[i] = sb.String()
	}
	return codes
}

// NormalizeRecoveryCode removes spaces and dashes and lowercases the input.
func NormalizeRecoveryCode(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	return strings.NewReplacer("-", "", " ", "").Replace(code)
}

// HashRecoveryCode hashes a normalized code. The codes have about 59 bits of
// entropy and are single use, so a fast hash is enough.
func HashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte("tuplekit-recovery:" + NormalizeRecoveryCode(code)))
	return hex.EncodeToString(sum[:])
}
