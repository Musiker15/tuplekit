// SPDX-License-Identifier: AGPL-3.0-only

package data

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func editorFixture(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	s := newStore(t)
	for _, u := range []string{"alice", "bob"} {
		if err := s.CreateUser(ctx, &User{ID: u, Username: u, DisplayName: u, WebAuthnID: []byte(u)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateConnection(ctx, &Connection{ID: "c1", Name: "main", Engine: "postgres", Host: "h", Port: 5432,
		TLSMode: "verify-full", Environment: EnvTest, CredentialMode: CredentialStored, Username: "u"}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestHistoryKeepsTheNewestEntriesPerUser(t *testing.T) {
	ctx := context.Background()
	s := editorFixture(t)
	at := time.Unix(1_800_000_000, 0)
	for i := 0; i < historyLimit+5; i++ {
		if err := s.AddHistory(ctx, "alice", HistoryEntry{ConnectionID: "c1", Database: "db", SQL: fmt.Sprintf("SELECT %d", i), Status: "success", ExecutedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddHistory(ctx, "bob", HistoryEntry{ConnectionID: "c1", Database: "db", SQL: "SELECT 'bob'", Status: "success", ExecutedAt: at}); err != nil {
		t.Fatal(err)
	}
	list, err := s.History(ctx, "alice", "", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != historyLimit || list[0].SQL != fmt.Sprintf("SELECT %d", historyLimit+4) || list[len(list)-1].SQL != "SELECT 5" {
		t.Fatalf("alice keeps %d entries, newest %q, oldest %q", len(list), list[0].SQL, list[len(list)-1].SQL)
	}
	if err := s.ClearHistory(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.History(ctx, "bob", "", 10); len(list) != 1 {
		t.Fatalf("clearing alice's history touched bob's: %v", list)
	}
}

func TestSavedQueryOfAnotherUserIsNotReplaced(t *testing.T) {
	ctx := context.Background()
	s := editorFixture(t)
	if err := s.SaveQuery(ctx, "alice", &SavedQuery{ID: "q1", Name: "mine", SQL: "SELECT 1", ConnectionID: "c1"}); err != nil {
		t.Fatal(err)
	}
	// Bob sends the same id; the row must stay alice's and unchanged.
	if err := s.SaveQuery(ctx, "bob", &SavedQuery{ID: "q1", Name: "taken", SQL: "DROP TABLE x"}); err != nil {
		t.Fatal(err)
	}
	q, err := s.SavedQuery(ctx, "alice", "q1")
	if err != nil || q.SQL != "SELECT 1" || q.Name != "mine" {
		t.Fatalf("alice's query: %+v %v", q, err)
	}
	if _, err := s.SavedQuery(ctx, "bob", "q1"); err == nil {
		t.Fatal("bob can read alice's query")
	}
	// Deleting the connection keeps the query without it.
	if err := s.DeleteConnection(ctx, "c1"); err != nil {
		t.Fatal(err)
	}
	if q, _ := s.SavedQuery(ctx, "alice", "q1"); q.ConnectionID != "" {
		t.Fatalf("connection id after deleting the connection: %q", q.ConnectionID)
	}
}
