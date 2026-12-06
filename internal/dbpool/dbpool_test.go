// SPDX-License-Identifier: AGPL-3.0-only

package dbpool

import (
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openMem() (*sql.DB, error) { return sql.Open("sqlite", "file::memory:") }

func TestReuseForgetAndSweep(t *testing.T) {
	now := time.Unix(0, 0)
	m := New(5 * time.Minute)
	m.now = func() time.Time { return now }
	opened := 0
	open := func() (*sql.DB, error) { opened++; return openMem() }

	a := Key{ConnectionID: "c1", Database: "x", Fingerprint: "f1"}
	db1, _ := m.Get(a, open)
	db2, _ := m.Get(a, open)
	if db1 != db2 || opened != 1 {
		t.Fatal("the same key must reuse its pool")
	}
	if _, _ = m.Get(Key{ConnectionID: "c1", Database: "x", Fingerprint: "f2"}, open); opened != 2 {
		t.Fatal("new settings must open a new pool")
	}
	if _, _ = m.Get(Key{ConnectionID: "c1", Account: "u1", Database: "x", Fingerprint: "f1"}, open); opened != 3 {
		t.Fatal("another account must not share a pool")
	}
	m.ForgetAccount("c1", "u1")
	if m.Len() != 2 {
		t.Fatalf("after ForgetAccount: %d pools", m.Len())
	}
	m.Forget("c1")
	if m.Len() != 0 {
		t.Fatal("Forget must close all pools of the connection")
	}
	_, _ = m.Get(a, open)
	now = now.Add(4 * time.Minute)
	if m.Sweep() != 0 {
		t.Fatal("a pool within the idle time must stay")
	}
	now = now.Add(2 * time.Minute)
	if m.Sweep() != 1 || m.Len() != 0 {
		t.Fatal("an idle pool must be closed")
	}
}
