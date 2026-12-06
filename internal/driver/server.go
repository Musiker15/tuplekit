// SPDX-License-Identifier: AGPL-3.0-only

package driver

import (
	"context"
	"database/sql"
	"errors"
)

// DBSession is a connection to the database server as the server sees it.
type DBSession struct {
	ID          string `json:"id"`
	User        string `json:"user"`
	Database    string `json:"database"`
	Client      string `json:"client"`
	Application string `json:"application"`
	// State is what the session does: active, idle, idle in transaction
	// (PostgreSQL) or the command (MariaDB: Query, Sleep, ...).
	State string `json:"state"`
	// Wait names what an active session waits for, if anything.
	Wait string `json:"wait"`
	// QuerySeconds is how long the running statement takes so far; -1 when
	// none runs.
	QuerySeconds float64 `json:"query_seconds"`
	// TransactionSeconds is the age of the open transaction; -1 without one.
	TransactionSeconds float64 `json:"transaction_seconds"`
	// Query is the running or last statement, cut to MaxQueryText characters.
	Query string `json:"query"`
	// BlockedBy lists the sessions that hold locks this one waits for.
	BlockedBy []string `json:"blocked_by"`
	// Background marks sessions of the server itself, such as autovacuum.
	Background bool `json:"background"`
	// Own is the session that read this list.
	Own bool `json:"own"`
}

// Lock is a lock held or requested by a session.
type Lock struct {
	SessionID string `json:"session_id"`
	// Type is what is locked: relation, transactionid, tuple (PostgreSQL),
	// RECORD or TABLE (MariaDB).
	Type string `json:"type"`
	// Object is the locked table, as the server names it, if any.
	Object  string `json:"object"`
	Mode    string `json:"mode"`
	Granted bool   `json:"granted"`
}

// DatabaseSize is the size of a database on disk; -1 when unknown (no
// right to connect to it).
type DatabaseSize struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
}

// TableSize is the space a table takes.
type TableSize struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	// Kind is table, partitioned_table or materialized_view.
	Kind       string `json:"kind"`
	TotalBytes int64  `json:"total_bytes"`
	TableBytes int64  `json:"table_bytes"`
	IndexBytes int64  `json:"index_bytes"`
	// FreeBytes is allocated but unused space (MariaDB); -1 when unknown.
	FreeBytes int64 `json:"free_bytes"`
	// Rows is the server's estimate; -1 when it has none.
	Rows int64 `json:"rows"`
}

// Limits of the server overview.
const (
	MaxQueryText = 4000
	MaxSessions  = 1000
	MaxLocks     = 2000
	MaxTables    = 1000
)

// ErrNoLockInfo means the account may not read the server's lock tables
// (MariaDB without the PROCESS privilege).
var ErrNoLockInfo = errors.New("the account may not read lock information")

// ErrUnknownSession means the session to stop does not exist (anymore).
var ErrUnknownSession = errors.New("unknown session")

// ServerReader reads the state of a database server for the overview.
type ServerReader interface {
	// Sessions lists the server's sessions with what blocks them.
	Sessions(ctx context.Context, db *sql.DB) ([]DBSession, error)
	// Locks lists locks; PostgreSQL names tables of the database db is
	// connected to, MariaDB lists InnoDB locks that take part in a wait. It
	// returns ErrNoLockInfo when the account may not read them.
	Locks(ctx context.Context, db *sql.DB) ([]Lock, error)
	// StopSession stops the running statement of a session or, with
	// terminate, ends the session. It returns ErrUnknownSession when the
	// session does not exist.
	StopSession(ctx context.Context, db *sql.DB, id int64, terminate bool) error
	// DatabaseSizes lists every database with its size.
	DatabaseSizes(ctx context.Context, db *sql.DB) ([]DatabaseSize, error)
	// TableSizes lists the largest tables of a database (MariaDB) or of the
	// database db is connected to (PostgreSQL), optionally of one schema.
	TableSizes(ctx context.Context, db *sql.DB, database, schema string) ([]TableSize, error)
}
