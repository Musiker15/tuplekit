// SPDX-License-Identifier: AGPL-3.0-only

// Package audit writes the append-only audit log. Every entry carries the
// SHA-256 of the previous entry, so a changed or removed entry breaks the chain.
package audit

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Results of an audited action.
const (
	ResultSuccess = "success"
	ResultDenied  = "denied"
	ResultError   = "error"
)

// Entry is one line of the audit log.
type Entry struct {
	Seq          int64     `json:"seq"`
	Time         time.Time `json:"time"`
	UserID       string    `json:"user_id"`
	Username     string    `json:"username"`
	IP           string    `json:"ip"`
	ConnectionID string    `json:"connection_id"`
	Action       string    `json:"action"`
	Target       string    `json:"target"`
	Statement    string    `json:"statement"`
	Result       string    `json:"result"`
	// Detail is a JSON object with extra information, such as statement parameters.
	Detail string `json:"detail"`
	Hash   string `json:"hash"`
}

// hashed is the part of an entry covered by the hash, in a fixed order.
type hashed struct {
	Seq          int64  `json:"seq"`
	TimeMs       int64  `json:"ts"`
	UserID       string `json:"user_id"`
	Username     string `json:"username"`
	IP           string `json:"ip"`
	ConnectionID string `json:"connection_id"`
	Action       string `json:"action"`
	Target       string `json:"target"`
	Statement    string `json:"statement"`
	Result       string `json:"result"`
	Detail       string `json:"detail"`
}

func computeHash(prev string, e *Entry) string {
	b, _ := json.Marshal(hashed{e.Seq, e.Time.UnixMilli(), e.UserID, e.Username, e.IP, e.ConnectionID, e.Action, e.Target, e.Statement, e.Result, e.Detail})
	sum := sha256.Sum256(append([]byte(prev+"\n"), b...))
	return hex.EncodeToString(sum[:])
}

// Forwarder receives a copy of every entry, for example syslog.
type Forwarder interface {
	Forward(line []byte) error
}

// Log is the audit log.
type Log struct {
	db        *sql.DB
	mu        sync.Mutex
	mask      bool
	forwarder Forwarder
	now       func() time.Time
}

// New returns a log on db. With mask set, statement parameters are replaced by "***".
func New(db *sql.DB, mask bool, fw Forwarder) *Log {
	return &Log{db: db, mask: mask, forwarder: fw, now: time.Now}
}

// Record describes an action to log.
type Record struct {
	UserID, Username, IP, ConnectionID string
	Action, Target, Statement, Result  string
	// Params are statement parameters; they are masked when configured.
	Params []any
	// Extra holds further details; values must be safe to log.
	Extra map[string]any
}

// Append writes a record and returns the stored entry.
func (l *Log) Append(ctx context.Context, r Record) (Entry, error) {
	if r.Action == "" || r.Result == "" {
		return Entry{}, errors.New("audit: action and result are required")
	}
	detail := map[string]any{}
	for k, v := range r.Extra {
		detail[k] = v
	}
	if len(r.Params) > 0 {
		if l.mask {
			masked := make([]string, len(r.Params))
			for i := range masked {
				masked[i] = "***"
			}
			detail["params"] = masked
		} else {
			detail["params"] = r.Params
		}
	}
	var detailJSON string
	if len(detail) > 0 {
		b, err := json.Marshal(detail)
		if err != nil {
			return Entry{}, fmt.Errorf("audit detail: %w", err)
		}
		detailJSON = string(b)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return Entry{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var prev string
	var lastSeq int64
	err = tx.QueryRowContext(ctx, `SELECT seq, hash FROM audit_log ORDER BY seq DESC LIMIT 1`).Scan(&lastSeq, &prev)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT seq, hash FROM audit_anchor WHERE id = 1`).Scan(&lastSeq, &prev)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
	}
	if err != nil {
		return Entry{}, err
	}
	e := Entry{
		Seq: lastSeq + 1, Time: l.now().UTC().Truncate(time.Millisecond),
		UserID: r.UserID, Username: r.Username, IP: r.IP, ConnectionID: r.ConnectionID,
		Action: r.Action, Target: r.Target, Statement: r.Statement, Result: r.Result, Detail: detailJSON,
	}
	e.Hash = computeHash(prev, &e)
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_log (seq, ts, user_id, username, ip, connection_id, action, target, statement, result, detail, prev_hash, hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.Seq, e.Time.UnixMilli(), e.UserID, e.Username, e.IP, e.ConnectionID, e.Action, e.Target, e.Statement, e.Result, e.Detail, prev, e.Hash)
	if err != nil {
		return Entry{}, err
	}
	if err := tx.Commit(); err != nil {
		return Entry{}, err
	}
	if l.forwarder != nil {
		if line, err := json.Marshal(e); err == nil {
			_ = l.forwarder.Forward(line)
		}
	}
	return e, nil
}

// Filter narrows a listing. Zero values mean "no restriction".
type Filter struct {
	BeforeSeq int64
	Limit     int
	UserID    string
	Action    string // prefix match
	Result    string
	Since     time.Time
	Until     time.Time
}

const selectColumns = `seq, ts, user_id, username, ip, connection_id, action, target, statement, result, detail, hash`

func scanEntry(s interface{ Scan(...any) error }) (Entry, error) {
	var e Entry
	var ms int64
	err := s.Scan(&e.Seq, &ms, &e.UserID, &e.Username, &e.IP, &e.ConnectionID, &e.Action, &e.Target, &e.Statement, &e.Result, &e.Detail, &e.Hash)
	e.Time = time.UnixMilli(ms).UTC()
	return e, err
}

// List returns entries, newest first.
func (l *Log) List(ctx context.Context, f Filter) ([]Entry, error) {
	var where []string
	var args []any
	if f.BeforeSeq > 0 {
		where, args = append(where, "seq < ?"), append(args, f.BeforeSeq)
	}
	if f.UserID != "" {
		where, args = append(where, "user_id = ?"), append(args, f.UserID)
	}
	if f.Action != "" {
		where, args = append(where, "substr(action, 1, ?) = ?"), append(args, len(f.Action), f.Action)
	}
	if f.Result != "" {
		where, args = append(where, "result = ?"), append(args, f.Result)
	}
	if !f.Since.IsZero() {
		where, args = append(where, "ts >= ?"), append(args, f.Since.UnixMilli())
	}
	if !f.Until.IsZero() {
		where, args = append(where, "ts < ?"), append(args, f.Until.UnixMilli())
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	q := `SELECT ` + selectColumns + ` FROM audit_log`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ") //nolint:gosec // only constant fragments; values are parameters
	}
	q += " ORDER BY seq DESC LIMIT ?"
	args = append(args, f.Limit)
	rows, err := l.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// VerifyResult reports the outcome of a chain check.
type VerifyResult struct {
	OK      bool  `json:"ok"`
	Checked int64 `json:"checked"`
	// BrokenAt is the first sequence number whose hash does not match, 0 if none.
	BrokenAt int64 `json:"broken_at"`
}

// Verify recomputes the whole chain.
func (l *Log) Verify(ctx context.Context) (VerifyResult, error) {
	var prev string
	var expectSeq int64
	err := l.db.QueryRowContext(ctx, `SELECT seq, hash FROM audit_anchor WHERE id = 1`).Scan(&expectSeq, &prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return VerifyResult{}, err
	}
	rows, err := l.db.QueryContext(ctx, `SELECT `+selectColumns+`, prev_hash FROM audit_log ORDER BY seq`)
	if err != nil {
		return VerifyResult{}, err
	}
	defer rows.Close()
	res := VerifyResult{OK: true}
	for rows.Next() {
		var e Entry
		var ms int64
		var storedPrev string
		if err := rows.Scan(&e.Seq, &ms, &e.UserID, &e.Username, &e.IP, &e.ConnectionID, &e.Action, &e.Target, &e.Statement, &e.Result, &e.Detail, &e.Hash, &storedPrev); err != nil {
			return res, err
		}
		e.Time = time.UnixMilli(ms).UTC()
		res.Checked++
		if e.Seq != expectSeq+1 || storedPrev != prev || computeHash(prev, &e) != e.Hash {
			res.OK, res.BrokenAt = false, e.Seq
			return res, nil
		}
		prev, expectSeq = e.Hash, e.Seq
	}
	return res, rows.Err()
}

// Export writes all entries as JSON lines, oldest first.
func (l *Log) Export(ctx context.Context, w io.Writer) error {
	rows, err := l.db.QueryContext(ctx, `SELECT `+selectColumns+` FROM audit_log ORDER BY seq`)
	if err != nil {
		return err
	}
	defer rows.Close()
	enc := json.NewEncoder(w)
	for rows.Next() {
		e, err := scanEntry(rows)
		if err != nil {
			return err
		}
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Prune deletes entries older than before. The hash of the last deleted
// entry is kept as anchor, so the rest of the chain stays verifiable.
func (l *Log) Prune(ctx context.Context, before time.Time) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var seq int64
	var hash string
	err = tx.QueryRowContext(ctx, `SELECT seq, hash FROM audit_log WHERE ts < ? ORDER BY seq DESC LIMIT 1`, before.UnixMilli()).Scan(&seq, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	stmts := []string{
		`DROP TRIGGER audit_log_no_delete`,
		`INSERT INTO audit_anchor (id, seq, hash) VALUES (1, ?, ?) ON CONFLICT (id) DO UPDATE SET seq = excluded.seq, hash = excluded.hash`,
		`DELETE FROM audit_log WHERE seq <= ?`,
		`CREATE TRIGGER audit_log_no_delete BEFORE DELETE ON audit_log BEGIN SELECT RAISE(ABORT, 'audit log is append-only'); END`,
	}
	if _, err := tx.ExecContext(ctx, stmts[0]); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, stmts[1], seq, hash); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, stmts[2], seq)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, stmts[3]); err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, tx.Commit()
}
