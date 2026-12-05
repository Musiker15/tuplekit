// SPDX-License-Identifier: AGPL-3.0-only

// Package data reads and writes the rows of the internal database.
package data

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/store"
)

// Store wraps the database handle.
type Store struct{ DB *sql.DB }

// New returns a Store.
func New(db *sql.DB) *Store { return &Store{DB: db} }

func now() int64 { return time.Now().Unix() }

// IsUniqueViolation reports whether err is a UNIQUE constraint failure.
func IsUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// User is a Tuplekit account.
type User struct {
	ID           string
	Username     string
	DisplayName  string
	Email        string
	PasswordHash string
	TOTPSecret   []byte // encrypted
	TOTPLastStep int64
	WebAuthnID   []byte
	OIDCIssuer   string
	OIDCSubject  string
	Locale       string
	Disabled     bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// HasTOTP reports whether two-factor codes are enabled.
func (u *User) HasTOTP() bool { return len(u.TOTPSecret) > 0 }

const userColumns = `id, username, display_name, email, coalesce(password_hash, ''), totp_secret, totp_last_step, webauthn_id,
	coalesce(oidc_issuer, ''), coalesce(oidc_subject, ''), locale, disabled, created_at, updated_at`

func scanUser(s interface{ Scan(...any) error }) (*User, error) {
	var u User
	var created, updated int64
	err := s.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.PasswordHash, &u.TOTPSecret, &u.TOTPLastStep, &u.WebAuthnID,
		&u.OIDCIssuer, &u.OIDCSubject, &u.Locale, &u.Disabled, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.CreatedAt, u.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return &u, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// CreateUser inserts a user.
func (s *Store) CreateUser(ctx context.Context, u *User) error {
	t := now()
	u.CreatedAt, u.UpdatedAt = time.Unix(t, 0).UTC(), time.Unix(t, 0).UTC()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO users (id, username, display_name, email, password_hash, totp_secret, webauthn_id,
		oidc_issuer, oidc_subject, locale, disabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.DisplayName, u.Email, nullable(u.PasswordHash), u.TOTPSecret, u.WebAuthnID,
		nullable(u.OIDCIssuer), nullable(u.OIDCSubject), u.Locale, u.Disabled, t, t)
	return err
}

// UserByID loads a user.
func (s *Store) UserByID(ctx context.Context, id string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
}

// UserByUsername loads a user by name, ignoring case.
func (s *Store) UserByUsername(ctx context.Context, name string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE username = ?`, name))
}

// UserByWebAuthnID loads a user by passkey user handle.
func (s *Store) UserByWebAuthnID(ctx context.Context, handle []byte) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE webauthn_id = ?`, handle))
}

// UserByOIDC loads the user linked to an identity provider subject.
func (s *Store) UserByOIDC(ctx context.Context, issuer, subject string) (*User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE oidc_issuer = ? AND oidc_subject = ?`, issuer, subject))
}

// ListUsers returns all users ordered by name.
func (s *Store) ListUsers(ctx context.Context) ([]*User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountUsers returns the number of accounts.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) touchUser(ctx context.Context, q string, args ...any) error {
	res, err := s.DB.ExecContext(ctx, q, append(args, now())...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// UpdateProfile changes display name, email and locale.
func (s *Store) UpdateProfile(ctx context.Context, id, displayName, email, locale string) error {
	return s.touchUser(ctx, `UPDATE users SET display_name = ?1, email = ?2, locale = ?3, updated_at = ?5 WHERE id = ?4`, displayName, email, locale, id)
}

// SetDisabled enables or disables an account.
func (s *Store) SetDisabled(ctx context.Context, id string, disabled bool) error {
	return s.touchUser(ctx, `UPDATE users SET disabled = ?1, updated_at = ?3 WHERE id = ?2`, disabled, id)
}

// SetPasswordHash stores a new password hash ("" removes the password).
func (s *Store) SetPasswordHash(ctx context.Context, id, hash string) error {
	return s.touchUser(ctx, `UPDATE users SET password_hash = ?1, updated_at = ?3 WHERE id = ?2`, nullable(hash), id)
}

// SetTOTP stores an encrypted TOTP secret, or removes it when secret is nil.
func (s *Store) SetTOTP(ctx context.Context, id string, secret []byte, lastStep int64) error {
	return s.touchUser(ctx, `UPDATE users SET totp_secret = ?1, totp_last_step = ?2, updated_at = ?4 WHERE id = ?3`, secret, lastStep, id)
}

// UseTOTPStep records the last accepted time step. It only succeeds when the
// step is newer than the stored one, so two parallel requests cannot both win.
func (s *Store) UseTOTPStep(ctx context.Context, id string, step int64) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`, step, id, step)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// DeleteUser removes an account and, through foreign keys, all its data.
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// Assignments returns the role assignments of a user.
func (s *Store) Assignments(ctx context.Context, userID string) ([]authz.Assignment, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, role, coalesce(connection_id, ''), coalesce(database_name, ''), coalesce(schema_name, ''), source
		FROM role_assignments WHERE user_id = ? ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []authz.Assignment{}
	for rows.Next() {
		var a authz.Assignment
		if err := rows.Scan(&a.ID, &a.Role, &a.ConnectionID, &a.Database, &a.Schema, &a.Source); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ReplaceAssignments replaces all assignments of one source for a user.
func (s *Store) ReplaceAssignments(ctx context.Context, userID, source string, as []authz.Assignment) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := replaceAssignmentsTx(ctx, tx, userID, source, as); err != nil {
		return err
	}
	return tx.Commit()
}

func replaceAssignmentsTx(ctx context.Context, tx *sql.Tx, userID, source string, as []authz.Assignment) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM role_assignments WHERE user_id = ? AND source = ?`, userID, source); err != nil {
		return err
	}
	t := now()
	for _, a := range as {
		if _, err := tx.ExecContext(ctx, `INSERT INTO role_assignments (id, user_id, role, connection_id, database_name, schema_name, source, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, a.ID, userID, string(a.Role), nullable(a.ConnectionID), nullable(a.Database), nullable(a.Schema), source, t); err != nil {
			return err
		}
	}
	return nil
}

// CountOwners returns how many enabled users hold the owner role.
func (s *Store) CountOwners(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(DISTINCT r.user_id) FROM role_assignments r JOIN users u ON u.id = r.user_id
		WHERE r.role = 'owner' AND u.disabled = 0`).Scan(&n)
	return n, err
}
