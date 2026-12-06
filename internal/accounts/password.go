// SPDX-License-Identifier: AGPL-3.0-only

package accounts

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // mysql_native_password is defined with SHA-1.
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/xdg-go/stringprep"
)

// scramIterations is PostgreSQL's default for scram_iterations.
const scramIterations = 4096

// ScramVerifier returns the SCRAM-SHA-256 verifier PostgreSQL stores for a
// password, so the password itself never reaches the server or its logs.
// Like PostgreSQL, it normalizes the password with SASLprep and falls back
// to the raw bytes when that is not possible.
func ScramVerifier(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	return scramVerifier(password, salt, scramIterations)
}

func scramVerifier(password string, salt []byte, iterations int) (string, error) {
	if p, err := stringprep.SASLprep.Prepare(password); err == nil {
		password = p
	}
	salted, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		return "", err
	}
	mac := func(key []byte, msg string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(msg))
		return h.Sum(nil)
	}
	stored := sha256.Sum256(mac(salted, "Client Key"))
	server := mac(salted, "Server Key")
	enc := base64.StdEncoding.EncodeToString
	return "SCRAM-SHA-256$" + strconv.Itoa(iterations) + ":" + enc(salt) + "$" + enc(stored[:]) + ":" + enc(server), nil
}

// NativeHash returns the mysql_native_password hash MariaDB stores for a
// password, for IDENTIFIED BY PASSWORD.
func NativeHash(password string) string {
	first := sha1.Sum([]byte(password)) //nolint:gosec // see import
	second := sha1.Sum(first[:])        //nolint:gosec // see import
	return "*" + strings.ToUpper(hex.EncodeToString(second[:]))
}
