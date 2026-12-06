// SPDX-License-Identifier: AGPL-3.0-only

package data

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Musiker15/tuplekit/internal/store"
)

// Credential modes of a connection.
const (
	CredentialStored  = "stored"   // one database account stored for everyone
	CredentialPerUser = "per_user" // every user stores their own account
)

// Environments mark how careful users must be.
const (
	EnvTest       = "test"
	EnvProduction = "production"
)

// Connection is a saved database server.
type Connection struct {
	ID             string
	Name           string
	Engine         string
	Host           string
	Port           int
	Database       string
	TLSMode        string
	CACert         string
	Environment    string
	CredentialMode string
	Username       string
	Secret         []byte // encrypted password, nil if none
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

const connColumns = `id, name, engine, host, port, database_name, tls_mode, ca_cert, environment, credential_mode, username, secret, created_at, updated_at`

func scanConn(s interface{ Scan(...any) error }) (*Connection, error) {
	var c Connection
	var cr, up int64
	err := s.Scan(&c.ID, &c.Name, &c.Engine, &c.Host, &c.Port, &c.Database, &c.TLSMode, &c.CACert, &c.Environment, &c.CredentialMode, &c.Username, &c.Secret, &cr, &up)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.CreatedAt, c.UpdatedAt = time.Unix(cr, 0).UTC(), time.Unix(up, 0).UTC()
	return &c, nil
}

// CreateConnection inserts a connection.
func (s *Store) CreateConnection(ctx context.Context, c *Connection) error {
	t := now()
	c.CreatedAt, c.UpdatedAt = time.Unix(t, 0).UTC(), time.Unix(t, 0).UTC()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO connections (`+connColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Name, c.Engine, c.Host, c.Port, c.Database, c.TLSMode, c.CACert, c.Environment, c.CredentialMode, c.Username, c.Secret, t, t)
	return err
}

// UpdateConnection writes all fields of c.
func (s *Store) UpdateConnection(ctx context.Context, c *Connection) error {
	t := now()
	res, err := s.DB.ExecContext(ctx, `UPDATE connections SET name = ?, engine = ?, host = ?, port = ?, database_name = ?, tls_mode = ?, ca_cert = ?,
		environment = ?, credential_mode = ?, username = ?, secret = ?, updated_at = ? WHERE id = ?`,
		c.Name, c.Engine, c.Host, c.Port, c.Database, c.TLSMode, c.CACert, c.Environment, c.CredentialMode, c.Username, c.Secret, t, c.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	c.UpdatedAt = time.Unix(t, 0).UTC()
	return nil
}

// ConnectionByID loads a connection.
func (s *Store) ConnectionByID(ctx context.Context, id string) (*Connection, error) {
	return scanConn(s.DB.QueryRowContext(ctx, `SELECT `+connColumns+` FROM connections WHERE id = ?`, id))
}

// ListConnections returns all connections ordered by name.
func (s *Store) ListConnections(ctx context.Context) ([]*Connection, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+connColumns+` FROM connections ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Connection
	for rows.Next() {
		c, err := scanConn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteConnection removes a connection and everything attached to it.
func (s *Store) DeleteConnection(ctx context.Context, id string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM connections WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// UserCredential is a user's own account for a per-user connection.
type UserCredential struct {
	Username string
	Secret   []byte
}

// SetUserCredential stores a user's own database account for a connection.
func (s *Store) SetUserCredential(ctx context.Context, userID, connID, username string, secret []byte) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO user_connection_credentials (user_id, connection_id, username, secret, updated_at)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT (user_id, connection_id) DO UPDATE SET username = excluded.username, secret = excluded.secret, updated_at = excluded.updated_at`,
		userID, connID, username, secret, now())
	return err
}

// UserCredential loads a user's own account for a connection.
func (s *Store) UserCredential(ctx context.Context, userID, connID string) (*UserCredential, error) {
	var c UserCredential
	err := s.DB.QueryRowContext(ctx, `SELECT username, secret FROM user_connection_credentials WHERE user_id = ? AND connection_id = ?`, userID, connID).Scan(&c.Username, &c.Secret)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	return &c, err
}

// DeleteUserCredential removes a user's own account for a connection.
func (s *Store) DeleteUserCredential(ctx context.Context, userID, connID string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM user_connection_credentials WHERE user_id = ? AND connection_id = ?`, userID, connID)
	return err
}
