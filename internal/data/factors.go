// SPDX-License-Identifier: AGPL-3.0-only

package data

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Musiker15/tuplekit/internal/store"
)

// Passkey is a stored WebAuthn credential.
type Passkey struct {
	ID         []byte
	UserID     string
	Name       string
	Credential string // JSON of webauthn.Credential
	CreatedAt  time.Time
	LastUsedAt time.Time
}

// AddPasskey stores a credential.
func (s *Store) AddPasskey(ctx context.Context, p *Passkey) error {
	p.CreatedAt = time.Unix(now(), 0).UTC()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO passkeys (id, user_id, name, credential, created_at) VALUES (?, ?, ?, ?, ?)`,
		p.ID, p.UserID, p.Name, p.Credential, p.CreatedAt.Unix())
	return err
}

// Passkeys lists the credentials of a user.
func (s *Store) Passkeys(ctx context.Context, userID string) ([]*Passkey, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, user_id, name, credential, created_at, coalesce(last_used_at, 0) FROM passkeys WHERE user_id = ? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Passkey
	for rows.Next() {
		var p Passkey
		var c, l int64
		if err := rows.Scan(&p.ID, &p.UserID, &p.Name, &p.Credential, &c, &l); err != nil {
			return nil, err
		}
		p.CreatedAt = time.Unix(c, 0).UTC()
		if l > 0 {
			p.LastUsedAt = time.Unix(l, 0).UTC()
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

// UpdatePasskeyAfterLogin stores the new credential state (sign counter).
func (s *Store) UpdatePasskeyAfterLogin(ctx context.Context, id []byte, credential string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE passkeys SET credential = ?, last_used_at = ? WHERE id = ?`, credential, now(), id)
	return err
}

// DeletePasskey removes a credential of a user.
func (s *Store) DeletePasskey(ctx context.Context, userID string, id []byte) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM passkeys WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// CountPasskeys returns how many passkeys a user has.
func (s *Store) CountPasskeys(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM passkeys WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

// ReplaceRecoveryCodes stores new code hashes, dropping the old ones.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID string, hashes []string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, userID, h); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UseRecoveryCode marks a code as used. It returns false if the code is
// unknown or was used before.
func (s *Store) UseRecoveryCode(ctx context.Context, userID, hash string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`, now(), userID, hash)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// RemainingRecoveryCodes counts unused codes.
func (s *Store) RemainingRecoveryCodes(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM recovery_codes WHERE user_id = ? AND used_at IS NULL`, userID).Scan(&n)
	return n, err
}

// CreateInvite stores an invite token hash, replacing older invites of the user.
func (s *Store) CreateInvite(ctx context.Context, userID string, hash []byte, expires time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM invites WHERE user_id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO invites (token_hash, user_id, expires_at) VALUES (?, ?, ?)`, hash, userID, expires.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// ConsumeInvite deletes a valid invite and returns its user id.
func (s *Store) ConsumeInvite(ctx context.Context, hash []byte) (string, error) {
	var userID string
	err := s.DB.QueryRowContext(ctx, `DELETE FROM invites WHERE token_hash = ? AND expires_at > ? RETURNING user_id`, hash, now()).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", store.ErrNotFound
	}
	return userID, err
}
