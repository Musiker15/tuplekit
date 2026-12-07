// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Musiker15/tuplekit/internal/driver"
)

var _ driver.Maintainer = Driver{}

var relKinds = map[string]string{
	"r": driver.RelTable, "p": driver.RelPartitioned, "m": driver.RelMaterializedView,
	"f": driver.RelForeignTable, "v": driver.RelView,
}

// MaintenanceInfo implements driver.Maintainer.
func (Driver) MaintenanceInfo(ctx context.Context, q driver.Querier, t driver.TableName) (driver.MaintenanceInfo, error) {
	var info driver.MaintenanceInfo
	var kind, schemas string
	err := q.QueryRowContext(ctx, `SELECT c.relkind::text, has_table_privilege(c.oid, 'MAINTAIN'),
			coalesce((SELECT json_agg(DISTINCT pn.nspname)::text FROM pg_partition_tree(c.oid) pt
			          JOIN pg_class pc ON pc.oid = pt.relid JOIN pg_namespace pn ON pn.oid = pc.relnamespace), '[]')
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2`, t.Schema, t.Name).Scan(&kind, &info.Allowed, &schemas)
	if err != nil {
		return info, err
	}
	info.Kind = relKinds[kind]
	if info.Kind == "" {
		info.Kind = driver.RelOther
	}
	if err := json.Unmarshal([]byte(schemas), &info.Schemas); err != nil {
		return info, err
	}
	if len(info.Schemas) == 0 {
		info.Schemas = []string{t.Schema}
	}
	return info, nil
}

// LockTimeout implements driver.Maintainer.
func (Driver) LockTimeout(ctx context.Context, conn *sql.Conn, d time.Duration) error {
	_, err := conn.ExecContext(ctx, fmt.Sprintf("SET lock_timeout = %d", d.Milliseconds()))
	return err
}

// IsLockTimeout implements driver.Maintainer: SQLSTATE 55P03.
func (Driver) IsLockTimeout(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "55P03"
}
