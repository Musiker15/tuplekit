// SPDX-License-Identifier: AGPL-3.0-only

package driver

import (
	"context"
	"database/sql"
	"time"
)

// Kinds of relations for maintenance.
const (
	RelTable            = "table"
	RelPartitioned      = "partitioned"
	RelMaterializedView = "materialized_view"
	RelForeignTable     = "foreign_table"
	RelView             = "view"
	RelOther            = "other"
)

// MaintenanceInfo describes a table before maintenance runs on it.
type MaintenanceInfo struct {
	Kind string
	// Allowed is false when the database account may not maintain the
	// table (PostgreSQL's MAINTAIN privilege); the server would only skip
	// it with a warning.
	Allowed bool
	// Schemas lists the schemas the operation reaches: the table's own and,
	// for a partitioned table, those of all its partitions.
	Schemas []string
}

// Maintainer supports table maintenance.
type Maintainer interface {
	// MaintenanceInfo looks up a table resolved with ResolveTable.
	MaintenanceInfo(ctx context.Context, q Querier, t TableName) (MaintenanceInfo, error)
	// LockTimeout limits how long a statement on conn waits for a lock,
	// so maintenance does not queue every other session behind it.
	LockTimeout(ctx context.Context, conn *sql.Conn, d time.Duration) error
	// IsLockTimeout tells whether err means a lock was not granted in time.
	IsLockTimeout(err error) bool
}
