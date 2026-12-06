// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	mysqldrv "github.com/go-sql-driver/mysql"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// noProcess reports the error InnoDB's information_schema tables raise
// without the PROCESS privilege.
func noProcess(err error) bool {
	var me *mysqldrv.MySQLError
	return errors.As(err, &me) && me.Number == 1227 // ER_SPECIFIC_ACCESS_DENIED_ERROR
}

// Sessions implements driver.ServerReader. Without the PROCESS privilege
// the server lists only the sessions of the connection's own account, and
// transaction ages and blocking sessions are left out.
func (Driver) Sessions(ctx context.Context, db *sql.DB) ([]driver.DBSession, error) {
	rows, err := db.QueryContext(ctx, `
SELECT p.ID, p.USER, COALESCE(p.DB, ''), p.HOST, p.COMMAND, COALESCE(p.STATE, ''),
       CASE WHEN p.COMMAND = 'Query' THEN p.TIME_MS / 1000 ELSE -1 END,
       LEFT(COALESCE(p.INFO, ''), ?),
       p.COMMAND IN ('Daemon', 'Slave_IO', 'Slave_SQL', 'Slave_worker') OR p.USER IN ('system user', 'event_scheduler'),
       p.ID = CONNECTION_ID()
FROM information_schema.PROCESSLIST p
ORDER BY p.COMMAND = 'Sleep', p.TIME DESC
LIMIT ?`, driver.MaxQueryText, driver.MaxSessions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.DBSession{}
	at := map[int64]int{}
	for rows.Next() {
		s := driver.DBSession{TransactionSeconds: -1, BlockedBy: []string{}}
		var id int64
		if err := rows.Scan(&id, &s.User, &s.Database, &s.Client, &s.State, &s.Wait,
			&s.QuerySeconds, &s.Query, &s.Background, &s.Own); err != nil {
			return nil, err
		}
		s.ID = strconv.FormatInt(id, 10)
		at[id] = len(out)
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	trx, err := db.QueryContext(ctx, `
SELECT trx_mysql_thread_id, TIMESTAMPDIFF(MICROSECOND, trx_started, NOW(6)) / 1000000
FROM information_schema.INNODB_TRX`)
	if noProcess(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer trx.Close()
	for trx.Next() {
		var id int64
		var age float64
		if err := trx.Scan(&id, &age); err != nil {
			return nil, err
		}
		if i, ok := at[id]; ok {
			out[i].TransactionSeconds = age
		}
	}
	if err := trx.Err(); err != nil {
		return nil, err
	}
	waits, err := db.QueryContext(ctx, `
SELECT DISTINCT r.trx_mysql_thread_id, b.trx_mysql_thread_id
FROM information_schema.INNODB_LOCK_WAITS w
JOIN information_schema.INNODB_TRX r ON r.trx_id = w.requesting_trx_id
JOIN information_schema.INNODB_TRX b ON b.trx_id = w.blocking_trx_id`)
	if noProcess(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer waits.Close()
	for waits.Next() {
		var waiting, blocking int64
		if err := waits.Scan(&waiting, &blocking); err != nil {
			return nil, err
		}
		if i, ok := at[waiting]; ok {
			out[i].BlockedBy = append(out[i].BlockedBy, strconv.FormatInt(blocking, 10))
		}
	}
	return out, waits.Err()
}

// Locks implements driver.ServerReader. InnoDB lists only the locks that
// take part in a wait.
func (Driver) Locks(ctx context.Context, db *sql.DB) ([]driver.Lock, error) {
	rows, err := db.QueryContext(ctx, `
SELECT t.trx_mysql_thread_id, l.lock_type, COALESCE(l.lock_table, ''), l.lock_mode,
       NOT EXISTS (SELECT 1 FROM information_schema.INNODB_LOCK_WAITS w WHERE w.requested_lock_id = l.lock_id)
FROM information_schema.INNODB_LOCKS l
JOIN information_schema.INNODB_TRX t ON t.trx_id = l.lock_trx_id
ORDER BY 5, 1
LIMIT ?`, driver.MaxLocks)
	if noProcess(err) {
		return nil, driver.ErrNoLockInfo
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.Lock{}
	for rows.Next() {
		var l driver.Lock
		var id int64
		if err := rows.Scan(&id, &l.Type, &l.Object, &l.Mode, &l.Granted); err != nil {
			return nil, err
		}
		l.SessionID = strconv.FormatInt(id, 10)
		out = append(out, l)
	}
	return out, rows.Err()
}

// StopSession implements driver.ServerReader. KILL takes no parameters; the
// id is a number formatted here.
func (Driver) StopSession(ctx context.Context, db *sql.DB, id int64, terminate bool) error {
	stmt := "KILL QUERY "
	if terminate {
		stmt = "KILL CONNECTION "
	}
	_, err := db.ExecContext(ctx, stmt+strconv.FormatInt(id, 10))
	var me *mysqldrv.MySQLError
	if errors.As(err, &me) && me.Number == 1094 { // ER_NO_SUCH_THREAD
		return driver.ErrUnknownSession
	}
	return err
}

// DatabaseSizes implements driver.ServerReader. Sizes come from
// information_schema and are estimates for InnoDB.
func (Driver) DatabaseSizes(ctx context.Context, db *sql.DB) ([]driver.DatabaseSize, error) {
	rows, err := db.QueryContext(ctx, `
SELECT s.SCHEMA_NAME, COALESCE(SUM(t.DATA_LENGTH + t.INDEX_LENGTH), 0)
FROM information_schema.SCHEMATA s
LEFT JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = s.SCHEMA_NAME
GROUP BY s.SCHEMA_NAME
ORDER BY 2 DESC, 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.DatabaseSize{}
	for rows.Next() {
		var d driver.DatabaseSize
		if err := rows.Scan(&d.Name, &d.Bytes); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// TableSizes implements driver.ServerReader; schema is ignored.
func (Driver) TableSizes(ctx context.Context, db *sql.DB, database, _ string) ([]driver.TableSize, error) {
	rows, err := db.QueryContext(ctx, `
SELECT TABLE_NAME, COALESCE(DATA_LENGTH + INDEX_LENGTH, 0), COALESCE(DATA_LENGTH, 0), COALESCE(INDEX_LENGTH, 0),
       COALESCE(DATA_FREE, -1), COALESCE(TABLE_ROWS, -1)
FROM information_schema.TABLES
WHERE TABLE_SCHEMA = ? AND TABLE_TYPE IN ('BASE TABLE', 'SYSTEM VERSIONED')
ORDER BY 2 DESC, 1
LIMIT ?`, database, driver.MaxTables)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.TableSize{}
	for rows.Next() {
		t := driver.TableSize{Schema: database, Kind: "table"}
		if err := rows.Scan(&t.Name, &t.TotalBytes, &t.TableBytes, &t.IndexBytes, &t.FreeBytes, &t.Rows); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
