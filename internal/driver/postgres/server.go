// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"database/sql"
	"math"
	"strings"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// Sessions implements driver.ServerReader. Without pg_read_all_stats the
// server hides what other roles do: their state is empty and their query
// reads "<insufficient privilege>".
func (Driver) Sessions(ctx context.Context, db *sql.DB) ([]driver.DBSession, error) {
	rows, err := db.QueryContext(ctx, `
SELECT a.pid::text, COALESCE(a.usename, ''), COALESCE(a.datname, ''), COALESCE(host(a.client_addr), ''),
       COALESCE(a.application_name, ''), COALESCE(a.state, ''),
       COALESCE(a.wait_event_type || ': ' || a.wait_event, ''),
       CASE WHEN a.state = 'active' THEN EXTRACT(EPOCH FROM clock_timestamp() - a.query_start)::float8 ELSE -1 END,
       COALESCE(EXTRACT(EPOCH FROM clock_timestamp() - a.xact_start)::float8, -1),
       left(COALESCE(a.query, ''), $1),
       CASE WHEN a.wait_event_type = 'Lock' THEN array_to_string(pg_blocking_pids(a.pid), ',') ELSE '' END,
       a.backend_type <> 'client backend', a.pid = pg_backend_pid()
FROM pg_stat_activity a
ORDER BY a.backend_type <> 'client backend', a.state = 'idle', a.query_start NULLS LAST
LIMIT $2`, driver.MaxQueryText, driver.MaxSessions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.DBSession{}
	for rows.Next() {
		var s driver.DBSession
		var blocked string
		if err := rows.Scan(&s.ID, &s.User, &s.Database, &s.Client, &s.Application, &s.State, &s.Wait,
			&s.QuerySeconds, &s.TransactionSeconds, &s.Query, &blocked, &s.Background, &s.Own); err != nil {
			return nil, err
		}
		s.BlockedBy = []string{}
		if blocked != "" {
			s.BlockedBy = strings.Split(blocked, ",")
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Locks implements driver.ServerReader.
func (Driver) Locks(ctx context.Context, db *sql.DB) ([]driver.Lock, error) {
	rows, err := db.QueryContext(ctx, `
SELECT l.pid::text, l.locktype,
       COALESCE(n.nspname || '.' || c.relname,
                CASE WHEN l.relation IS NOT NULL THEN 'oid ' || l.relation::text END,
                l.transactionid::text, ''),
       l.mode, l.granted
FROM pg_locks l
LEFT JOIN pg_class c ON c.oid = l.relation AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())
LEFT JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE l.pid IS NOT NULL AND l.pid <> pg_backend_pid() AND l.locktype <> 'virtualxid'
  AND COALESCE(n.nspname, '') NOT IN ('pg_catalog', 'information_schema')
ORDER BY l.granted, l.pid
LIMIT $1`, driver.MaxLocks)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.Lock{}
	for rows.Next() {
		var l driver.Lock
		if err := rows.Scan(&l.SessionID, &l.Type, &l.Object, &l.Mode, &l.Granted); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// StopSession implements driver.ServerReader.
func (Driver) StopSession(ctx context.Context, db *sql.DB, id int64, terminate bool) error {
	if id > math.MaxInt32 {
		return driver.ErrUnknownSession // process ids are int4
	}
	q := `SELECT pg_cancel_backend($1)`
	if terminate {
		q = `SELECT pg_terminate_backend($1)`
	}
	var ok bool
	if err := db.QueryRowContext(ctx, q, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return driver.ErrUnknownSession
	}
	return nil
}

// DatabaseSizes implements driver.ServerReader. The size of a database
// needs the right to connect to it.
func (Driver) DatabaseSizes(ctx context.Context, db *sql.DB) ([]driver.DatabaseSize, error) {
	rows, err := db.QueryContext(ctx, `
SELECT datname, CASE WHEN has_database_privilege(oid, 'CONNECT') THEN pg_database_size(oid) ELSE -1 END
FROM pg_database
WHERE datallowconn
ORDER BY 2 DESC, 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.DatabaseSize{}
	for rows.Next() {
		var d driver.DatabaseSize
		if err := rows.Scan(&d.Name, &d.Bytes); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// TableSizes implements driver.ServerReader.
func (Driver) TableSizes(ctx context.Context, db *sql.DB, _, schema string) ([]driver.TableSize, error) {
	rows, err := db.QueryContext(ctx, `
SELECT n.nspname, c.relname,
       CASE c.relkind WHEN 'p' THEN 'partitioned_table' WHEN 'm' THEN 'materialized_view' ELSE 'table' END,
       pg_total_relation_size(c.oid), pg_relation_size(c.oid), pg_indexes_size(c.oid),
       CASE WHEN c.reltuples < 0 THEN -1 ELSE c.reltuples::bigint END
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r', 'p', 'm')
  AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname !~ '^pg_(toast|temp_)'
  AND ($1 = '' OR n.nspname = $1)
ORDER BY 4 DESC, 1, 2
LIMIT $2`, schema, driver.MaxTables)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.TableSize{}
	for rows.Next() {
		t := driver.TableSize{FreeBytes: -1}
		if err := rows.Scan(&t.Schema, &t.Name, &t.Kind, &t.TotalBytes, &t.TableBytes, &t.IndexBytes, &t.Rows); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
