// SPDX-License-Identifier: AGPL-3.0-only

package audit

import (
	"bytes"
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/Musiker15/tuplekit/internal/store"
)

func newLog(t *testing.T, mask bool) (*Log, *sql.DB) {
	t.Helper()
	db, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return New(db, mask, nil), db
}

func appendN(t *testing.T, l *Log, n int) {
	t.Helper()
	for i := range n {
		if _, err := l.Append(context.Background(), Record{Action: "test.action", Result: ResultSuccess, Target: strings.Repeat("x", i)}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestChainVerifies(t *testing.T) {
	l, _ := newLog(t, true)
	appendN(t, l, 5)
	res, err := l.Verify(context.Background())
	if err != nil || !res.OK || res.Checked != 5 {
		t.Fatalf("verify: %+v %v", res, err)
	}
}

func TestUpdateAndDeleteAreBlocked(t *testing.T) {
	l, db := newLog(t, true)
	appendN(t, l, 2)
	if _, err := db.Exec(`UPDATE audit_log SET username = 'mallory' WHERE seq = 1`); err == nil {
		t.Fatal("update must be blocked")
	}
	if _, err := db.Exec(`DELETE FROM audit_log WHERE seq = 1`); err == nil {
		t.Fatal("delete must be blocked")
	}
}

func TestTamperingIsDetected(t *testing.T) {
	l, db := newLog(t, true)
	appendN(t, l, 4)
	// Someone with file access removes the trigger and edits an entry.
	if _, err := db.Exec(`DROP TRIGGER audit_log_no_update`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE audit_log SET username = 'mallory' WHERE seq = 2`); err != nil {
		t.Fatal(err)
	}
	res, err := l.Verify(context.Background())
	if err != nil || res.OK || res.BrokenAt != 2 {
		t.Fatalf("tampering not detected: %+v %v", res, err)
	}
}

func TestDeletedEntryIsDetected(t *testing.T) {
	l, db := newLog(t, true)
	appendN(t, l, 4)
	if _, err := db.Exec(`DROP TRIGGER audit_log_no_delete`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM audit_log WHERE seq = 3`); err != nil {
		t.Fatal(err)
	}
	if res, _ := l.Verify(context.Background()); res.OK || res.BrokenAt != 4 {
		t.Fatalf("gap not detected: %+v", res)
	}
}

func TestPruneKeepsChainVerifiable(t *testing.T) {
	l, _ := newLog(t, true)
	base := time.Unix(1_800_000_000, 0)
	tick := base
	l.now = func() time.Time { tick = tick.Add(time.Hour); return tick }
	appendN(t, l, 6)
	n, err := l.Prune(context.Background(), base.Add(3*time.Hour+time.Minute))
	if err != nil || n != 3 {
		t.Fatalf("prune: %d %v", n, err)
	}
	res, err := l.Verify(context.Background())
	if err != nil || !res.OK || res.Checked != 3 {
		t.Fatalf("verify after prune: %+v %v", res, err)
	}
	appendN(t, l, 1)
	if res, _ := l.Verify(context.Background()); !res.OK {
		t.Fatal("chain broken after appending past the anchor")
	}
}

func TestMaskingAndExport(t *testing.T) {
	l, _ := newLog(t, true)
	_, err := l.Append(context.Background(), Record{Action: "connection.test", Result: ResultSuccess, Statement: "SELECT $1", Params: []any{"secret-value"}})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := l.Export(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "secret-value") || !strings.Contains(buf.String(), `\"***\"`) {
		t.Fatalf("parameters must be masked: %s", buf.String())
	}
	unmasked, _ := newLog(t, false)
	e, _ := unmasked.Append(context.Background(), Record{Action: "a", Result: ResultSuccess, Params: []any{"v"}})
	if !strings.Contains(e.Detail, `"v"`) {
		t.Fatal("parameters must be kept when masking is off")
	}
}

func TestListFilters(t *testing.T) {
	l, _ := newLog(t, true)
	ctx := context.Background()
	_, _ = l.Append(ctx, Record{UserID: "u1", Action: "auth.login", Result: ResultSuccess})
	_, _ = l.Append(ctx, Record{UserID: "u2", Action: "auth.login", Result: ResultDenied})
	_, _ = l.Append(ctx, Record{UserID: "u1", Action: "users.create", Result: ResultSuccess})
	got, err := l.List(ctx, Filter{UserID: "u1"})
	if err != nil || len(got) != 2 || got[0].Action != "users.create" {
		t.Fatalf("user filter: %+v %v", got, err)
	}
	got, _ = l.List(ctx, Filter{Action: "auth."})
	if len(got) != 2 {
		t.Fatalf("action prefix: %d", len(got))
	}
	got, _ = l.List(ctx, Filter{Result: ResultDenied})
	if len(got) != 1 || got[0].UserID != "u2" {
		t.Fatalf("result filter: %+v", got)
	}
	got, _ = l.List(ctx, Filter{BeforeSeq: 2})
	if len(got) != 1 || got[0].Seq != 1 {
		t.Fatalf("paging: %+v", got)
	}
}

type captureForwarder struct{ lines []string }

func (c *captureForwarder) Forward(b []byte) error { c.lines = append(c.lines, string(b)); return nil }

func TestForwarding(t *testing.T) {
	db, _ := store.OpenMemory(context.Background())
	defer db.Close()
	fw := &captureForwarder{}
	l := New(db, true, fw)
	_, _ = l.Append(context.Background(), Record{Action: "a", Result: ResultSuccess})
	if len(fw.lines) != 1 || !strings.Contains(fw.lines[0], `"action":"a"`) {
		t.Fatalf("forwarded: %v", fw.lines)
	}
}
