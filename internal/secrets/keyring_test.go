// SPDX-License-Identifier: AGPL-3.0-only

package secrets

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	k, err := NewKeyring(GenerateKey())
	if err != nil {
		t.Fatal(err)
	}
	blob, err := k.Encrypt("connection:1:password", []byte("s3cret"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("s3cret")) {
		t.Fatal("plaintext visible in ciphertext")
	}
	got, err := k.Decrypt("connection:1:password", blob)
	if err != nil || string(got) != "s3cret" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestAssociatedDataBindsValue(t *testing.T) {
	k, _ := NewKeyring(GenerateKey())
	blob, _ := k.Encrypt("connection:1:password", []byte("x"))
	if _, err := k.Decrypt("connection:2:password", blob); err == nil {
		t.Fatal("a value moved to another record must not decrypt")
	}
}

func TestTamperingDetected(t *testing.T) {
	k, _ := NewKeyring(GenerateKey())
	blob, _ := k.Encrypt("a", []byte("value"))
	blob[len(blob)-1] ^= 1
	if _, err := k.Decrypt("a", blob); err == nil {
		t.Fatal("modified ciphertext must fail")
	}
}

func TestRotation(t *testing.T) {
	oldKey, newKey := GenerateKey(), GenerateKey()
	oldRing, _ := NewKeyring(oldKey)
	blob, _ := oldRing.Encrypt("a", []byte("v"))

	newOnly, _ := NewKeyring(newKey)
	if _, err := newOnly.Decrypt("a", blob); !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("expected ErrUnknownKey, got %v", err)
	}
	both, _ := NewKeyring(newKey, oldKey)
	if both.IsPrimary(blob) {
		t.Fatal("old blob is not primary")
	}
	if v, err := both.Decrypt("a", blob); err != nil || string(v) != "v" {
		t.Fatalf("decrypt with old key: %v", err)
	}
	again, _ := both.Encrypt("a", []byte("v"))
	if !both.IsPrimary(again) {
		t.Fatal("new encryption must use the primary key")
	}
}

func TestLoadKeyCreatesFileWithMode0600(t *testing.T) {
	t.Setenv("TUPLEKIT_MASTER_KEY", "")
	t.Setenv("CREDENTIALS_DIRECTORY", "")
	file := filepath.Join(t.TempDir(), "sub", "master.key")
	key, src, err := LoadKey(file, true)
	if err != nil || src != SourceNew || len(key) != KeySize {
		t.Fatalf("create: %v %v", src, err)
	}
	again, src, err := LoadKey(file, true)
	if err != nil || src != SourceFile || !bytes.Equal(key, again) {
		t.Fatalf("reload: %v %v", src, err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(file, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadKey(file, true); err == nil {
			t.Fatal("a world-readable key file must be refused")
		}
	}
}

func TestLoadKeyFromEnvAndSystemd(t *testing.T) {
	key := GenerateKey()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, CredentialName), []byte(EncodeKey(key)), 0o400); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TUPLEKIT_MASTER_KEY", "")
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	got, src, err := LoadKey("", false)
	if err != nil || src != SourceSystemd || !bytes.Equal(got, key) {
		t.Fatalf("systemd: %v %v", src, err)
	}
	t.Setenv("TUPLEKIT_MASTER_KEY", EncodeKey(key))
	if _, src, err := LoadKey("", false); err != nil || src != SourceEnv {
		t.Fatalf("env: %v %v", src, err)
	}
	t.Setenv("TUPLEKIT_MASTER_KEY", "short")
	if _, _, err := LoadKey("", false); err == nil {
		t.Fatal("invalid env key must fail")
	}
}
