// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Musiker15/tuplekit/internal/driver"
)

var _ driver.StatementReader = Driver{}

// statementOrders maps an order to a fixed ORDER BY; nothing from the
// request reaches the statement.
var statementOrders = map[string]string{
	driver.OrderTotal: "s.total_exec_time DESC",
	driver.OrderMean:  "s.mean_exec_time DESC",
	driver.OrderCalls: "s.calls DESC",
}

// statementsSelect is the query up to its ORDER BY, which comes from
// statementOrders.
const statementsSelect = `SELECT s.query, coalesce(d.datname, ''), s.calls, s.total_exec_time, s.mean_exec_time, s.rows
		FROM pg_stat_statements s LEFT JOIN pg_database d ON d.oid = s.dbid
		ORDER BY `

// TopStatements implements driver.StatementReader. The view lists the
// statements of every database; it needs the extension in the database db
// is connected to and pg_stat_statements in shared_preload_libraries.
func (Driver) TopStatements(ctx context.Context, db *sql.DB, order string, limit int) ([]driver.StatementStat, error) {
	by, ok := statementOrders[order]
	if !ok {
		by = statementOrders[driver.OrderTotal]
	}
	var installed bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_stat_statements')`).
		Scan(&installed); err != nil {
		return nil, err
	}
	if !installed {
		return nil, driver.ErrNoStatementStats{Reason: driver.StatsExtensionMissing}
	}
	query := statementsSelect + by + ` LIMIT $1` //nolint:gosec // by comes from a fixed map
	rows, err := db.QueryContext(ctx, query, limit)
	if err != nil {
		// 55000: the library is not in shared_preload_libraries.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "55000" {
			return nil, driver.ErrNoStatementStats{Reason: driver.StatsNotLoaded}
		}
		return nil, err
	}
	defer rows.Close()
	out := []driver.StatementStat{}
	for rows.Next() {
		var s driver.StatementStat
		if err := rows.Scan(&s.Query, &s.Database, &s.Calls, &s.TotalMs, &s.MeanMs, &s.Rows); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
