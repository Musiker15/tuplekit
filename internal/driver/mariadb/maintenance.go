// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	mysqldrv "github.com/go-sql-driver/mysql"

	"github.com/Musiker15/tuplekit/internal/driver"
)

var _ driver.Maintainer = Driver{}

// MaintenanceInfo implements driver.Maintainer.
func (Driver) MaintenanceInfo(ctx context.Context, q driver.Querier, t driver.TableName) (driver.MaintenanceInfo, error) {
	info := driver.MaintenanceInfo{Allowed: true, Schemas: []string{""}}
	var typ string
	err := q.QueryRowContext(ctx, `SELECT TABLE_TYPE FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`, t.Database, t.Name).Scan(&typ)
	if err != nil {
		return info, err
	}
	switch typ {
	case "BASE TABLE":
		info.Kind = driver.RelTable
	case "VIEW", "SYSTEM VIEW":
		info.Kind = driver.RelView
	default:
		info.Kind = driver.RelOther
	}
	return info, nil
}

// LockTimeout implements driver.Maintainer, for metadata and InnoDB locks.
func (Driver) LockTimeout(ctx context.Context, conn *sql.Conn, d time.Duration) error {
	s := max(int64(d.Seconds()), 1)
	_, err := conn.ExecContext(ctx, fmt.Sprintf("SET SESSION lock_wait_timeout = %d, SESSION innodb_lock_wait_timeout = %d", s, s))
	return err
}

// IsLockTimeout implements driver.Maintainer: error 1205.
func (Driver) IsLockTimeout(err error) bool {
	var me *mysqldrv.MySQLError
	return errors.As(err, &me) && me.Number == 1205
}
