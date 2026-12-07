// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"database/sql"
	"errors"

	mysqldrv "github.com/go-sql-driver/mysql"

	"github.com/Musiker15/tuplekit/internal/driver"
)

var _ driver.StatementReader = Driver{}

// statementOrders maps an order to a fixed ORDER BY.
var statementOrders = map[string]string{
	driver.OrderTotal: "SUM_TIMER_WAIT DESC",
	driver.OrderMean:  "AVG_TIMER_WAIT DESC",
	driver.OrderCalls: "COUNT_STAR DESC",
}

// statementsSelect is the query up to its ORDER BY, which comes from
// statementOrders.
const statementsSelect = `SELECT DIGEST_TEXT, COALESCE(SCHEMA_NAME, ''), COUNT_STAR,
			SUM_TIMER_WAIT / 1000000000, AVG_TIMER_WAIT / 1000000000, SUM_ROWS_SENT + SUM_ROWS_AFFECTED
		FROM performance_schema.events_statements_summary_by_digest
		WHERE DIGEST_TEXT IS NOT NULL
		ORDER BY `

// TopStatements implements driver.StatementReader from performance_schema,
// whose timers count picoseconds.
func (Driver) TopStatements(ctx context.Context, db *sql.DB, order string, limit int) ([]driver.StatementStat, error) {
	by, ok := statementOrders[order]
	if !ok {
		by = statementOrders[driver.OrderTotal]
	}
	var on int
	if err := db.QueryRowContext(ctx, `SELECT @@performance_schema`).Scan(&on); err != nil {
		return nil, err
	}
	if on == 0 {
		return nil, driver.ErrNoStatementStats{Reason: driver.StatsSchemaOff}
	}
	query := statementsSelect + by + ` LIMIT ?` //nolint:gosec // by comes from a fixed map
	rows, err := db.QueryContext(ctx, query, limit)
	if err != nil {
		// 1142: the account may not read performance_schema.
		var me *mysqldrv.MySQLError
		if errors.As(err, &me) && me.Number == 1142 {
			return nil, driver.ErrNoStatementStats{Reason: driver.StatsNoAccess}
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
