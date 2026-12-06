// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"strings"
	"testing"
	"time"
)

func TestPasswordHash(t *testing.T) {
	h, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected format %q", h)
	}
	if !VerifyPassword(h, "correct horse battery") {
		t.Fatal("correct password rejected")
	}
	if VerifyPassword(h, "correct horse batterY") {
		t.Fatal("wrong password accepted")
	}
	if VerifyPassword("", "") || VerifyPassword("", "tuplekit-dummy-password") {
		t.Fatal("empty hash must never verify")
	}
	if VerifyPassword("$argon2id$v=19$m=99999999,t=3,p=2$AAAA$AAAA", "x") {
		t.Fatal("absurd parameters must be refused")
	}
}

func TestPasswordPolicy(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("short password accepted")
	}
	if _, err := HashPassword(strings.Repeat("a", MaxPasswordLength+1)); err == nil {
		t.Fatal("overlong password accepted")
	}
	if err := CheckPasswordPolicy("äöüäöüäöüäöü"); err != nil {
		t.Fatalf("12 umlauts must be fine: %v", err)
	}
}

func TestTOTPRejectsReuseAndSkew(t *testing.T) {
	secret, url, err := NewTOTPKey("Tuplekit", "alice")
	if err != nil || !strings.HasPrefix(url, "otpauth://totp/") {
		t.Fatalf("key: %v %s", err, url)
	}
	now := time.Unix(1_800_000_000, 0)
	code, _ := TOTPCode(secret, now)
	step, ok := VerifyTOTP(secret, code, 0, now)
	if !ok {
		t.Fatal("valid code rejected")
	}
	if _, ok := VerifyTOTP(secret, code, step, now); ok {
		t.Fatal("a code must not work twice")
	}
	if _, ok := VerifyTOTP(secret, code, 0, now.Add(29*time.Second)); !ok {
		t.Fatal("one step of skew must be accepted")
	}
	if _, ok := VerifyTOTP(secret, code, 0, now.Add(3*time.Minute)); ok {
		t.Fatal("an old code must be rejected")
	}
	if _, ok := VerifyTOTP(secret, "12345", 0, now); ok {
		t.Fatal("short code accepted")
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes := NewRecoveryCodes(10)
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 14 || seen[c] {
			t.Fatalf("bad or duplicate code %q", c)
		}
		seen[c] = true
	}
	if HashRecoveryCode(codes[0]) != HashRecoveryCode(" "+strings.ToUpper(strings.ReplaceAll(codes[0], "-", ""))+" ") {
		t.Fatal("normalization must ignore case, dashes and spaces")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(0, 0)
	l := NewLimiter(3, time.Minute)
	l.now = func() time.Time { return now }
	for range 3 {
		if ok, _ := l.Allowed("k"); !ok {
			t.Fatal("blocked too early")
		}
		l.Fail("k")
	}
	if ok, wait := l.Allowed("k"); ok || wait != time.Minute {
		t.Fatalf("expected block for a minute, got %v %v", ok, wait)
	}
	if ok, _ := l.Allowed("other"); !ok {
		t.Fatal("keys must be independent")
	}
	now = now.Add(time.Minute)
	if ok, _ := l.Allowed("k"); !ok {
		t.Fatal("window must expire")
	}
	l.Fail("k")
	l.Reset("k")
	if len(l.hits) != 0 {
		t.Fatal("reset must clear")
	}
}
