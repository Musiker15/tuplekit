// SPDX-License-Identifier: AGPL-3.0-only

package data

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Musiker15/tuplekit/internal/store"
)

// Session is a signed-in browser. Only the hash of its token is stored.
type Session struct {
	IDHash       []byte
	PublicID     string
	UserID       string
	CSRFToken    string
	AuthMethod   string // password, passkey, oidc
	SecondFactor bool
	IP           string
	UserAgent    string
	CreatedAt    time.Time
	LastSeenAt   time.Time
	ReauthAt     time.Time
}

const sessionColumns = `id_hash, public_id, user_id, csrf_token, auth_method, second_factor, ip, user_agent, created_at, last_seen_at, reauth_at`

func scanSession(s interface{ Scan(...any) error }) (*Session, error) {
	var x Session
	var c, l, r int64
	err := s.Scan(&x.IDHash, &x.PublicID, &x.UserID, &x.CSRFToken, &x.AuthMethod, &x.SecondFactor, &x.IP, &x.UserAgent, &c, &l, &r)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	x.CreatedAt, x.LastSeenAt = time.Unix(c, 0).UTC(), time.Unix(l, 0).UTC()
	if r > 0 {
		x.ReauthAt = time.Unix(r, 0).UTC()
	}
	return &x, nil
}

// CreateSession stores a new session.
func (s *Store) CreateSession(ctx context.Context, x *Session) error {
	var reauth int64
	if !x.ReauthAt.IsZero() {
		reauth = x.ReauthAt.Unix()
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO sessions (`+sessionColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		x.IDHash, x.PublicID, x.UserID, x.CSRFToken, x.AuthMethod, x.SecondFactor, x.IP, x.UserAgent,
		x.CreatedAt.Unix(), x.LastSeenAt.Unix(), reauth)
	return err
}

// SessionByHash loads a session by token hash.
func (s *Store) SessionByHash(ctx context.Context, hash []byte) (*Session, error) {
	return scanSession(s.DB.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id_hash = ?`, hash))
}

// TouchSession records activity.
func (s *Store) TouchSession(ctx context.Context, hash []byte, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id_hash = ?`, at.Unix(), hash)
	return err
}

// MarkReauth records a fresh second-factor confirmation.
func (s *Store) MarkReauth(ctx context.Context, hash []byte, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE sessions SET reauth_at = ?, second_factor = 1 WHERE id_hash = ?`, at.Unix(), hash)
	return err
}

// SessionsOfUser lists a user's sessions, newest first.
func (s *Store) SessionsOfUser(ctx context.Context, userID string) ([]*Session, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE user_id = ? ORDER BY last_seen_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Session
	for rows.Next() {
		x, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// DeleteSession removes one session by hash.
func (s *Store) DeleteSession(ctx context.Context, hash []byte) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE id_hash = ?`, hash)
	return err
}

// DeleteSessionByPublicID removes a session of a user by its public id.
func (s *Store) DeleteSessionByPublicID(ctx context.Context, userID, publicID string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND public_id = ?`, userID, publicID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// DeleteSessionsOfUser removes all sessions of a user except keep.
func (s *Store) DeleteSessionsOfUser(ctx context.Context, userID string, keep []byte) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id_hash != ?`, userID, keep)
	return err
}

// DeleteExpiredSessions removes sessions past their idle or absolute limit.
func (s *Store) DeleteExpiredSessions(ctx context.Context, idleBefore, createdBefore time.Time) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM sessions WHERE last_seen_at < ? OR created_at < ?`, idleBefore.Unix(), createdBefore.Unix())
	return err
}
