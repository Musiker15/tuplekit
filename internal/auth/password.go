// SPDX-License-Identifier: AGPL-3.0-only

// Package auth holds the building blocks for sign-in: password hashing,
// TOTP, random tokens and rate limits.
package auth

import (
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters (OWASP recommends at least 19 MiB, 2 iterations).
const (
	argonMemory  = 64 * 1024
	argonTime    = 3
	argonThreads = 2
	argonKeyLen  = 32
	saltLen      = 16
)

// Password length limits. The upper bound keeps hashing cost predictable.
const (
	MinPasswordLength = 12
	MaxPasswordLength = 256
)

// ErrWeakPassword is returned for passwords outside the length limits.
var ErrWeakPassword = fmt.Errorf("password must have %d to %d characters", MinPasswordLength, MaxPasswordLength)

// CheckPasswordPolicy enforces the length rules.
func CheckPasswordPolicy(pw string) error {
	n := utf8.RuneCountInString(pw)
	if n < MinPasswordLength || len(pw) > MaxPasswordLength {
		return ErrWeakPassword
	}
	return nil
}

var b64 = base64.RawStdEncoding

// HashPassword returns an Argon2id hash in PHC string format.
func HashPassword(pw string) (string, error) {
	if err := CheckPasswordPolicy(pw); err != nil {
		return "", err
	}
	salt := RandomBytes(saltLen)
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// dummyHash is compared against when a user does not exist, so the response
// time does not reveal which user names exist.
var dummyHash, _ = HashPassword("tuplekit-dummy-password")

// VerifyPassword compares pw against a PHC hash in constant time. An empty
// hash (unknown user or no password) costs the same and returns false.
func VerifyPassword(hash, pw string) bool {
	if hash == "" {
		hash = dummyHash
		pw += "\x00never-matches"
	}
	if len(pw) > MaxPasswordLength+16 {
		return false
	}
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var version int
	var memory, iterations uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &threads); err != nil {
		return false
	}
	if memory > 1<<20 || iterations > 16 || threads == 0 {
		return false
	}
	salt, err1 := b64.DecodeString(parts[4])
	want, err2 := b64.DecodeString(parts[5])
	if err := errors.Join(err1, err2); err != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, iterations, memory, threads, uint32(len(want))) //nolint:gosec // length is at most a few dozen bytes
	return subtle.ConstantTimeCompare(got, want) == 1
}
