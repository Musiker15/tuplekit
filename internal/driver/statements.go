// SPDX-License-Identifier: AGPL-3.0-only

package driver

import (
	"context"
	"database/sql"
	"errors"
)

// StatementStat sums up the runs of one normalized statement.
type StatementStat struct {
	// Query is the server's normalized text, with constants replaced.
	Query    string  `json:"query"`
	Database string  `json:"database"`
	Calls    int64   `json:"calls"`
	TotalMs  float64 `json:"total_ms"`
	MeanMs   float64 `json:"mean_ms"`
	Rows     int64   `json:"rows"`
}

// Orders of the statement list.
const (
	OrderTotal = "total"
	OrderMean  = "mean"
	OrderCalls = "calls"
)

// ErrNoStatementStats means the server collects no statement statistics:
// pg_stat_statements is not installed or loaded, or MariaDB's
// performance_schema is off. Reason tells which.
type ErrNoStatementStats struct{ Reason string }

func (e ErrNoStatementStats) Error() string { return "no statement statistics: " + e.Reason }

// Reasons for ErrNoStatementStats.
const (
	StatsExtensionMissing = "extension_missing"  // CREATE EXTENSION pg_stat_statements
	StatsNotLoaded        = "not_loaded"         // shared_preload_libraries lacks it
	StatsSchemaOff        = "performance_schema" // MariaDB: performance_schema = OFF
	StatsNoAccess         = "no_access"          // MariaDB: no SELECT on performance_schema
)

// IsNoStatementStats tells whether err is ErrNoStatementStats and why.
func IsNoStatementStats(err error) (string, bool) {
	var e ErrNoStatementStats
	if errors.As(err, &e) {
		return e.Reason, true
	}
	return "", false
}

// StatementReader lists the statements that cost the server most.
type StatementReader interface {
	// TopStatements returns at most limit statements in the order OrderTotal,
	// OrderMean or OrderCalls.
	TopStatements(ctx context.Context, db *sql.DB, order string, limit int) ([]StatementStat, error)
}
