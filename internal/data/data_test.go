// SPDX-License-Identifier: AGPL-3.0-only

package data

import (
	"context"
	"testing"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/secrets"
	"github.com/Musiker15/tuplekit/internal/store"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	db, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db)
}

func TestRotateSecrets(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	oldKey, newKey := secrets.GenerateKey(), secrets.GenerateKey()
	oldRing, _ := secrets.NewKeyring(oldKey)

	totp, _ := oldRing.Encrypt(AADUserTOTP("u1"), []byte("JBSWY3DPEHPK3PXP"))
	if err := s.CreateUser(ctx, &User{ID: "u1", Username: "alice", DisplayName: "Alice", WebAuthnID: []byte("h1"), TOTPSecret: totp}); err != nil {
		t.Fatal(err)
	}
	pw, _ := oldRing.Encrypt(AADConnection("c1"), []byte("db-pass"))
	if err := s.CreateConnection(ctx, &Connection{ID: "c1", Name: "main", Engine: "postgres", Host: "h", Port: 5432,
		TLSMode: "verify-full", Environment: EnvTest, CredentialMode: CredentialStored, Username: "u", Secret: pw}); err != nil {
		t.Fatal(err)
	}
	own, _ := oldRing.Encrypt(AADUserCredential("u1", "c1"), []byte("own-pass"))
	if err := s.SetUserCredential(ctx, "u1", "c1", "alice_db", own); err != nil {
		t.Fatal(err)
	}

	fileKey, _ := oldRing.Encrypt(AADBackupKey("b1"), []byte("file-key"))
	if err := s.CreateBackup(ctx, &Backup{ID: "b1", ConnectionID: "c1", Database: "shop", Engine: "postgres",
		Status: JobDone, CreatedBy: "alice", StartedAt: time.Now(), File: "c1/b1.tkbk", FileKey: fileKey}); err != nil {
		t.Fatal(err)
	}

	both, _ := secrets.NewKeyring(newKey, oldKey)
	n, err := s.RotateSecrets(ctx, both)
	if err != nil || n != 4 {
		t.Fatalf("rotate: %d %v", n, err)
	}
	newOnly, _ := secrets.NewKeyring(newKey)
	total, failed, err := s.CheckSecrets(ctx, newOnly)
	if err != nil || total != 4 || failed != 0 {
		t.Fatalf("after rotation: total %d failed %d err %v", total, failed, err)
	}
	if _, failed, _ := s.CheckSecrets(ctx, oldRing); failed != 4 {
		t.Fatal("old key must no longer decrypt anything")
	}
}

func TestOwnersAndAssignments(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	for i, name := range []string{"a", "b"} {
		if err := s.CreateUser(ctx, &User{ID: name, Username: name, DisplayName: name, WebAuthnID: []byte{byte(i)}}); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.ReplaceAssignments(ctx, "a", "local", []authz.Assignment{{ID: "r1", Role: authz.Owner}})
	_ = s.ReplaceAssignments(ctx, "b", "oidc", []authz.Assignment{{ID: "r2", Role: authz.Owner}})
	if n, _ := s.CountOwners(ctx); n != 2 {
		t.Fatalf("owners %d", n)
	}
	_ = s.SetDisabled(ctx, "b", true)
	if n, _ := s.CountOwners(ctx); n != 1 {
		t.Fatalf("disabled owners must not count, got %d", n)
	}
	_ = s.ReplaceAssignments(ctx, "a", "oidc", nil)
	if as, _ := s.Assignments(ctx, "a"); len(as) != 1 {
		t.Fatal("replacing one source must keep the other")
	}
	if err := s.CreateUser(ctx, &User{ID: "c", Username: "A", DisplayName: "dup", WebAuthnID: []byte{9}}); !IsUniqueViolation(err) {
		t.Fatalf("user names must be unique regardless of case, got %v", err)
	}
}

func TestOneTimeValues(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	_ = s.CreateUser(ctx, &User{ID: "u", Username: "u", DisplayName: "u", WebAuthnID: []byte{1}})
	_ = s.ReplaceRecoveryCodes(ctx, "u", []string{"h1", "h2"})
	if ok, _ := s.UseRecoveryCode(ctx, "u", "h1"); !ok {
		t.Fatal("first use must work")
	}
	if ok, _ := s.UseRecoveryCode(ctx, "u", "h1"); ok {
		t.Fatal("second use must fail")
	}
	if ok, _ := s.UseTOTPStep(ctx, "u", 10); !ok {
		t.Fatal("new step must be accepted")
	}
	if ok, _ := s.UseTOTPStep(ctx, "u", 10); ok {
		t.Fatal("the same step must not be accepted twice")
	}
}
