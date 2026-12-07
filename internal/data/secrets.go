// SPDX-License-Identifier: AGPL-3.0-only

package data

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Musiker15/tuplekit/internal/secrets"
)

// Associated data for each encrypted column. It binds a ciphertext to its row.

// AADUserTOTP is the associated data of a user's TOTP secret.
func AADUserTOTP(userID string) string { return "user:" + userID + ":totp" }

// AADConnection is the associated data of a connection password.
func AADConnection(connID string) string { return "connection:" + connID + ":password" }

// AADUserCredential is the associated data of a user's own connection password.
func AADUserCredential(userID, connID string) string {
	return "user-credential:" + userID + ":" + connID + ":password"
}

type encryptedColumn struct {
	query  string                     // selects key columns and the blob
	update string                     // sets the blob by key
	aad    func(keys []string) string // builds associated data
	keys   int                        // number of key columns
	scan   func(*sql.Rows) ([]string, []byte, error)
}

func scanKeys(n int) func(*sql.Rows) ([]string, []byte, error) {
	return func(r *sql.Rows) ([]string, []byte, error) {
		keys := make([]string, n)
		dest := make([]any, 0, n+1)
		for i := range keys {
			dest = append(dest, &keys[i])
		}
		var blob []byte
		dest = append(dest, &blob)
		err := r.Scan(dest...)
		return keys, blob, err
	}
}

var encryptedColumns = []encryptedColumn{
	{`SELECT id, totp_secret FROM users WHERE totp_secret IS NOT NULL`, `UPDATE users SET totp_secret = ? WHERE id = ?`,
		func(k []string) string { return AADUserTOTP(k[0]) }, 1, scanKeys(1)},
	{`SELECT id, secret FROM connections WHERE secret IS NOT NULL`, `UPDATE connections SET secret = ? WHERE id = ?`,
		func(k []string) string { return AADConnection(k[0]) }, 1, scanKeys(1)},
	{`SELECT id, file_key FROM backups`, `UPDATE backups SET file_key = ? WHERE id = ?`,
		func(k []string) string { return AADBackupKey(k[0]) }, 1, scanKeys(1)},
	{`SELECT user_id, connection_id, secret FROM user_connection_credentials`, `UPDATE user_connection_credentials SET secret = ? WHERE user_id = ? AND connection_id = ?`,
		func(k []string) string { return AADUserCredential(k[0], k[1]) }, 2, scanKeys(2)},
}

// eachSecret calls fn for every stored secret of one column.
func (s *Store) eachSecret(ctx context.Context, col encryptedColumn, fn func(keys []string, blob []byte) error) error {
	rows, err := s.DB.QueryContext(ctx, col.query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		keys, blob, err := col.scan(rows)
		if err != nil {
			return err
		}
		if err := fn(keys, blob); err != nil {
			return err
		}
	}
	return rows.Err()
}

// CheckSecrets tries to decrypt every stored secret and returns how many
// there are and how many fail.
func (s *Store) CheckSecrets(ctx context.Context, k *secrets.Keyring) (total, failed int, err error) {
	for _, col := range encryptedColumns {
		err := s.eachSecret(ctx, col, func(keys []string, blob []byte) error {
			total++
			if _, err := k.Decrypt(col.aad(keys), blob); err != nil {
				failed++
			}
			return nil
		})
		if err != nil {
			return total, failed, err
		}
	}
	return total, failed, nil
}

// RotateSecrets re-encrypts every stored secret with the primary key of k in
// one transaction. k must also hold the old key.
func (s *Store) RotateSecrets(ctx context.Context, k *secrets.Keyring) (int, error) {
	type pending struct {
		update string
		blob   []byte
		keys   []string
	}
	var todo []pending
	for _, col := range encryptedColumns {
		err := s.eachSecret(ctx, col, func(keys []string, blob []byte) error {
			plain, err := k.Decrypt(col.aad(keys), blob)
			if err != nil {
				return fmt.Errorf("decrypt %v: %w", keys, err)
			}
			fresh, err := k.Encrypt(col.aad(keys), plain)
			if err != nil {
				return err
			}
			todo = append(todo, pending{col.update, fresh, keys})
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, p := range todo {
		args := []any{p.blob}
		for _, key := range p.keys {
			args = append(args, key)
		}
		if _, err := tx.ExecContext(ctx, p.update, args...); err != nil {
			return 0, err
		}
	}
	return len(todo), tx.Commit()
}
