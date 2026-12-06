// SPDX-License-Identifier: AGPL-3.0-only

package data

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Musiker15/tuplekit/internal/store"
)

// historyLimit is how many entries a user keeps.
const historyLimit = 500

// HistoryEntry is one statement run in the SQL editor.
type HistoryEntry struct {
	ID           int64     `json:"id"`
	ConnectionID string    `json:"connection_id"`
	Database     string    `json:"database"`
	Schema       string    `json:"schema"`
	SQL          string    `json:"sql"`
	Status       string    `json:"status"`
	RowCount     int64     `json:"row_count"`
	DurationMs   int64     `json:"duration_ms"`
	ExecutedAt   time.Time `json:"executed_at"`
}

// AddHistory stores an entry and drops the oldest beyond the limit.
func (s *Store) AddHistory(ctx context.Context, userID string, e HistoryEntry) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO query_history (user_id, connection_id, database_name, schema_name, sql, status, row_count, duration_ms, executed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, userID, e.ConnectionID, e.Database, e.Schema, e.SQL, e.Status, e.RowCount, e.DurationMs, e.ExecutedAt.UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM query_history WHERE user_id = ? AND id NOT IN
		(SELECT id FROM query_history WHERE user_id = ? ORDER BY id DESC LIMIT ?)`, userID, userID, historyLimit); err != nil {
		return err
	}
	return tx.Commit()
}

// History lists the user's entries, newest first, optionally for one connection.
func (s *Store) History(ctx context.Context, userID, connectionID string, limit int) ([]HistoryEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, connection_id, database_name, schema_name, sql, status, row_count, duration_ms, executed_at
		FROM query_history WHERE user_id = ? AND (? = '' OR connection_id = ?) ORDER BY id DESC LIMIT ?`, userID, connectionID, connectionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryEntry{}
	for rows.Next() {
		var e HistoryEntry
		var at int64
		if err := rows.Scan(&e.ID, &e.ConnectionID, &e.Database, &e.Schema, &e.SQL, &e.Status, &e.RowCount, &e.DurationMs, &at); err != nil {
			return nil, err
		}
		e.ExecutedAt = time.UnixMilli(at).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// ClearHistory deletes the user's history.
func (s *Store) ClearHistory(ctx context.Context, userID string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM query_history WHERE user_id = ?`, userID)
	return err
}

// SavedQuery is a named statement of a user.
type SavedQuery struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	SQL          string    `json:"sql"`
	ConnectionID string    `json:"connection_id"`
	Database     string    `json:"database"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

func scanSaved(sc interface{ Scan(...any) error }) (*SavedQuery, error) {
	var q SavedQuery
	var c, u int64
	err := sc.Scan(&q.ID, &q.Name, &q.SQL, &q.ConnectionID, &q.Database, &c, &u)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	q.CreatedAt, q.UpdatedAt = time.Unix(c, 0).UTC(), time.Unix(u, 0).UTC()
	return &q, err
}

const savedColumns = `id, name, sql, coalesce(connection_id, ''), database_name, created_at, updated_at`

// SavedQueries lists the user's saved queries by name.
func (s *Store) SavedQueries(ctx context.Context, userID string) ([]*SavedQuery, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+savedColumns+` FROM saved_queries WHERE user_id = ? ORDER BY name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SavedQuery{}
	for rows.Next() {
		q, err := scanSaved(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// SaveQuery creates or replaces a saved query of the user by id.
func (s *Store) SaveQuery(ctx context.Context, userID string, q *SavedQuery) error {
	t := now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO saved_queries (id, user_id, name, sql, connection_id, database_name, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET name = excluded.name, sql = excluded.sql, connection_id = excluded.connection_id,
			database_name = excluded.database_name, updated_at = excluded.updated_at
		WHERE saved_queries.user_id = excluded.user_id`,
		q.ID, userID, q.Name, q.SQL, nullable(q.ConnectionID), q.Database, t, t)
	return err
}

// SavedQuery loads one saved query of the user.
func (s *Store) SavedQuery(ctx context.Context, userID, id string) (*SavedQuery, error) {
	return scanSaved(s.DB.QueryRowContext(ctx, `SELECT `+savedColumns+` FROM saved_queries WHERE user_id = ? AND id = ?`, userID, id))
}

// DeleteSavedQuery deletes one saved query of the user.
func (s *Store) DeleteSavedQuery(ctx context.Context, userID, id string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM saved_queries WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}
