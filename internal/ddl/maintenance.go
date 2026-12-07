// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import "github.com/Musiker15/tuplekit/internal/driver"

// Maintenance operations on a table.
const (
	// PostgreSQL
	Vacuum        = "vacuum"         // VACUUM: frees space for reuse
	VacuumAnalyze = "vacuum_analyze" // VACUUM (ANALYZE)
	VacuumFull    = "vacuum_full"    // VACUUM (FULL): rewrites the table, locks it
	Reindex       = "reindex"        // REINDEX TABLE: locks writes
	ReindexOnline = "reindex_online" // REINDEX TABLE CONCURRENTLY
	// Both engines
	Analyze = "analyze" // ANALYZE / ANALYZE TABLE: refreshes the statistics
	// MariaDB
	Optimize = "optimize" // OPTIMIZE TABLE: rebuilds the table
	Check    = "check"    // CHECK TABLE
	Repair   = "repair"   // REPAIR TABLE: MyISAM, Aria, Archive and CSV only
)

// heavyMaintenance locks the table for its whole run or rewrites it.
var heavyMaintenance = map[string]bool{VacuumFull: true, Reindex: true, Optimize: true, Repair: true}

// HeavyMaintenance tells whether an operation locks or rewrites the table,
// so a production connection asks for the table name first.
func HeavyMaintenance(op string) bool { return heavyMaintenance[op] }

// MaintenanceOps lists the operations an engine offers.
func MaintenanceOps(e driver.Engine) []string {
	if e == driver.Postgres {
		return []string{Vacuum, VacuumAnalyze, Analyze, VacuumFull, Reindex, ReindexOnline}
	}
	return []string{Analyze, Check, Optimize, Repair}
}

// Maintain builds the statement of a maintenance operation on a table the
// caller resolved with the server's names.
func Maintain(d driver.Driver, table driver.TableName, op string) (Result, error) {
	b := &builder{d: d, engine: d.Engine()}
	var name string
	if b.engine == driver.Postgres {
		name = b.pend(driver.QuoteIdent, table.Schema) + "." + b.pend(driver.QuoteIdent, table.Name)
	} else {
		name = b.pend(driver.QuoteIdent, table.Database) + "." + b.pend(driver.QuoteIdent, table.Name)
	}
	var sql string
	switch {
	case b.engine == driver.Postgres && op == Vacuum:
		sql = "VACUUM " + name
	case b.engine == driver.Postgres && op == VacuumAnalyze:
		sql = "VACUUM (ANALYZE) " + name
	case b.engine == driver.Postgres && op == VacuumFull:
		sql = "VACUUM (FULL) " + name
	case b.engine == driver.Postgres && op == Reindex:
		sql = "REINDEX TABLE " + name
	case b.engine == driver.Postgres && op == ReindexOnline:
		sql = "REINDEX TABLE CONCURRENTLY " + name
	case b.engine == driver.Postgres && op == Analyze:
		sql = "ANALYZE " + name
	case b.engine == driver.MariaDB && op == Analyze:
		sql = "ANALYZE TABLE " + name
	case b.engine == driver.MariaDB && op == Check:
		sql = "CHECK TABLE " + name
	case b.engine == driver.MariaDB && op == Optimize:
		sql = "OPTIMIZE TABLE " + name
	case b.engine == driver.MariaDB && op == Repair:
		sql = "REPAIR TABLE " + name
	default:
		return Result{}, bad("invalid_action", "operation", "unknown operation %q", op)
	}
	b.add(sql)
	res := Result{Statements: b.out, Pending: b.pending}
	if err := checkPlaceholders(res); err != nil {
		return Result{}, err
	}
	return res, nil
}
