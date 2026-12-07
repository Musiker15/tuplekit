// SPDX-License-Identifier: AGPL-3.0-only

package sqlexec

import "testing"

type classifyCase struct {
	sql        string
	kind       Kind
	unbounded  bool
	statements int
}

func checkCases(t *testing.T, syn Syntax, cases []classifyCase) {
	t.Helper()
	for _, c := range cases {
		got := Classify(c.sql, syn)
		if got.Kind != c.kind || got.Unbounded != c.unbounded || got.Statements != c.statements {
			t.Errorf("%q: got kind %s unbounded %v statements %d, want %s %v %d",
				c.sql, got.Kind, got.Unbounded, got.Statements, c.kind, c.unbounded, c.statements)
		}
	}
}

func TestClassifyCommon(t *testing.T) {
	cases := []classifyCase{
		{"SELECT 1", Read, false, 1},
		{"  -- comment\n  select * from t;", Read, false, 1},
		{"/* x */ (SELECT 1) UNION (SELECT 2)", Read, false, 1},
		{"WITH x AS (SELECT 1) SELECT * FROM x", Read, false, 1},
		{"EXPLAIN SELECT 1", Read, false, 1},
		{"EXPLAIN ANALYZE DELETE FROM t", Write, true, 1},
		{"SHOW TABLES", Read, false, 1},
		{"INSERT INTO t VALUES (1)", Write, false, 1},
		{"UPDATE t SET a = 1", Write, true, 1},
		{"update t set a = 'WHERE'", Write, true, 1},
		{"UPDATE t SET a = (SELECT b FROM u WHERE u.id = 1)", Write, true, 1},
		{"UPDATE t SET a = 1 WHERE id = 2", Write, false, 1},
		// A table in parentheses is still the table the UPDATE changes.
		{"UPDATE (t) SET a = 1", Write, true, 1},
		// After "." a keyword is a name.
		{"UPDATE t SET a = 1 ORDER BY t.where", Write, true, 1},
		{"DELETE FROM t -- WHERE id = 1", Write, true, 1},
		{"DELETE FROM t /* WHERE */", Write, true, 1},
		{"CREATE TABLE t (id int)", Structure, false, 1},
		{"DROP TABLE t", Structure, false, 1},
		{"GRANT SELECT ON t TO x", Structure, false, 1},
		{"VACUUM", Structure, false, 1},
		{"COPY t FROM '/etc/passwd'", Structure, false, 1},
		{"SET search_path TO x", Structure, false, 1},
		{"SELECT 1; SELECT 2", Read, false, 2},
		{"SELECT ';' AS x; ", Read, false, 1},
		{"SELECT 'it''s' ; DROP TABLE t", Read, false, 2},
	}
	checkCases(t, Postgres, cases)
	checkCases(t, MariaDB, cases)
	if !Classify("  -- only a comment\n", Postgres).Empty {
		t.Error("a comment alone is empty")
	}
}

func TestClassifyPostgres(t *testing.T) {
	checkCases(t, Postgres, []classifyCase{
		// A DO block can run DDL, so it needs the structure right.
		{"DO $$BEGIN NULL; END$$", Structure, false, 1},
		{"EXPLAIN (FORMAT JSON, ANALYZE, BUFFERS) DELETE FROM t", Write, true, 1},
		{"EXPLAIN (FORMAT JSON) DELETE FROM t", Read, false, 1},
		// A prepared statement may be anything, like EXECUTE itself.
		{"EXPLAIN ANALYZE EXECUTE p", Structure, false, 1},
		{"EXPLAIN ANALYZE SELECT * FROM t FOR UPDATE", Read, false, 1},
		{"EXPLAIN (ANALYZE) WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d", Write, true, 1},
		{"EXPLAIN (ANALYZE) (SELECT 1)", Read, false, 1},
		{"WITH x AS (SELECT 1) DELETE FROM t", Write, true, 1},
		{"WITH x AS (SELECT 1) SELECT REPLACE(a, 'b', 'c') FROM t", Read, false, 1},
		{"INSERT INTO t VALUES (1) ON CONFLICT (id) DO UPDATE SET a = 1", Write, false, 1},
		{"MERGE INTO t USING s ON t.id = s.id WHEN MATCHED THEN UPDATE SET a = 1", Write, false, 1},
		// PostgreSQL starts a comment at every "--".
		{"DELETE FROM t --WHERE a = 1", Write, true, 1},
		// After AS any keyword is a label.
		{"UPDATE t SET a = 1 RETURNING a AS where", Write, true, 1},
		{"DELETE FROM t RETURNING 1 AS where", Write, true, 1},
		{"SELECT t.delete FROM t", Read, false, 1},
		{"SELECT * FROM t FOR NO KEY UPDATE", Read, false, 1},
		{"WITH RECURSIVE r(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM r WHERE n < 2) CYCLE n SET c USING key DELETE FROM t", Write, true, 1},
		// A quoted option name may be ANALYZE.
		{`EXPLAIN ("analyze") DELETE FROM t`, Write, true, 1},
		// THEN and DO end a change only inside MERGE and ON CONFLICT.
		{"WITH x AS (SELECT 1) SELECT 1 THEN DELETE FROM t", Write, true, 1},
		{"WITH x AS (SELECT 1) SELECT 1 DO DELETE FROM t", Write, true, 1},
		{"EXPLAIN ANALYZE CREATE TABLE x AS SELECT 1", Structure, false, 1},
		{"WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d", Write, true, 1},
		{"WITH d AS (DELETE FROM t WHERE id = 1 RETURNING *) SELECT * FROM d", Write, false, 1},
		{`DELETE FROM "WHERE"`, Write, true, 1},
		{"DELETE FROM t WHERE note = $q$ ; DROP TABLE x $q$", Write, false, 1},
		{"DELETE FROM t WHERE a = $1", Write, false, 1},
		// Without E, a backslash is an ordinary character in PostgreSQL.
		{`SELECT 'a\'; DROP TABLE t; --'`, Read, false, 2},
		{`SELECT E'a\'; DROP TABLE t; --'`, Read, false, 1},
		{"/* outer /* inner */ DROP TABLE t; */ SELECT 1", Read, false, 1},
		{"SELECT * INTO copy FROM t", Structure, false, 1},
		// "1." is a number, so INTO after it is a keyword, not a name.
		{"SELECT 1. INTO t2", Structure, false, 1},
		{"SELECT 1.\nINTO t2", Structure, false, 1},
		{"SELECT 1.e5 INTO t2", Structure, false, 1},
		{"SELECT .5 INTO t2", Structure, false, 1},
		{"SELECT 0x1F INTO t2", Structure, false, 1},
		{"EXPLAIN ANALYZE SELECT 1. INTO t2", Structure, false, 1},
		{"SELECT 1 # 2", Read, false, 1},
	})
	if info := Classify("INSERT INTO t VALUES (1) RETURNING id", Postgres); !info.Returns {
		t.Error("RETURNING returns rows")
	}
}

func TestClassifyMariaDB(t *testing.T) {
	checkCases(t, MariaDB, []classifyCase{
		{"DO 1", Write, false, 1},
		{"ANALYZE FORMAT=JSON SELECT * FROM t", Read, false, 1},
		{"ANALYZE FORMAT=JSON DELETE FROM t WHERE id = 1", Write, false, 1},
		{"ANALYZE TABLE t", Structure, false, 1},
		{"ANALYZE TABLES t PERSISTENT FOR ALL", Structure, false, 1},
		{"ANALYZE LOCAL TABLES t", Structure, false, 1},
		{"ANALYZE /*!999999 FORMAT=JSON */ TABLE t", Structure, false, 1},
		{"/*!999999 SELECT */ DROP TABLE t", Structure, false, 1},
		{"/*M!999999 SELECT */ DELETE FROM t WHERE id = 1", Write, false, 1},
		{"/*!40101 SELECT 1 */", Read, false, 1},
		{"ANALYZE FORMAT=JSON DELETE FROM t", Write, true, 1},
		{"ANALYZE FORMAT=JSON SELECT * FROM t INTO OUTFILE '/tmp/x'", Structure, false, 1},
		{"EXPLAIN FORMAT=JSON DELETE FROM t WHERE id = 1", Write, false, 1},
		{"ANALYZE NO_WRITE_TO_BINLOG TABLE t", Structure, false, 1},
		{"(SELECT 1 INTO OUTFILE '/tmp/x')", Structure, false, 1},
		{"DELETE FROM t # WHERE id = 1", Write, true, 1},
		{"DELETE FROM `where` WHERE x = 1", Write, false, 1},
		{`SELECT 'a\'; DROP TABLE t; --'`, Read, false, 1},
		{`SELECT "a\"; DROP TABLE t; --"`, Read, false, 1},
		// The server runs executable comments, so they are code.
		{"/*!DROP TABLE*/ help", Structure, false, 1},
		{"/*M!100100 DELETE FROM t */ SELECT 1", Write, true, 1},
		{"SELECT 1 /*! ; DROP TABLE t */", Read, false, 2},
		{"SELECT * FROM t INTO OUTFILE '/tmp/x'", Structure, false, 1},
		{"SELECT a INTO @x FROM t", Read, false, 1},
		{"LOAD DATA INFILE '/etc/passwd' INTO TABLE t", Structure, false, 1},
		// "/*/*/" is a complete comment in MariaDB: the inner "/*" does not nest.
		{"/*/*/ DELETE FROM t", Write, true, 1},
		// The server skips one nested comment inside a skipped versioned
		// comment, so the code behind it runs.
		{"/*!999999 /* x */ SELECT 1 */ DROP TABLE t", Structure, false, 1},
		{"/*M!999999 /* x */ SELECT 1 */ DROP TABLE t", Structure, false, 1},
		{"/*!999999 /* x */ SELECT 1 */ SET GLOBAL max_connections = 10", Structure, false, 1},
		{"/*!12345 SELECT /* x */ 1 */", Structure, false, 1},
		{"UPDATE t SET a = 10 /*!999999 /* x */ WHERE id = 1 */", Structure, true, 1},
		// Fewer than five digits are code, not a version.
		{"/*!1 SELECT 1 */", Structure, false, 1},
		// "--" starts a comment only before a space or a control character.
		{"SELECT * FROM t WHERE a = 1--1 INTO OUTFILE '/tmp/x'", Structure, false, 1},
		{"DELETE FROM t WHERE a = 1--1", Write, false, 1},
		{"DELETE FROM t --\nWHERE a = 1", Write, false, 1},
		{"DELETE FROM t -- WHERE a = 1", Write, true, 1},
		// Characters from U+0080 on belong to identifiers, also U+00A0.
		{"UPDATE t  where SET a = 1", Write, true, 1},
		{"DELETE FROM t　WHERE a = 1", Write, true, 1},
		// 1where is an identifier, 1e5where and 1.5where a number and WHERE.
		{"UPDATE t 1where SET a = 20", Write, true, 1},
		{"UPDATE t 0x1fwhere SET a = 20", Write, true, 1},
		{"DELETE FROM t WHERE a = 1e5where", Write, false, 1},
		{"DELETE FROM t WHERE a = .5", Write, false, 1},
		{"UPDATE t SET a = 1.5WHERE id = 1", Write, false, 1},
		{"UPDATE t SET a = 1e+5WHERE id = 1", Write, false, 1},
		// EXPLAIN decides on the statement it explains.
		{"EXPLAIN SELECT REPLACE(a, 'x', 'y') FROM t", Read, false, 1},
		{"EXPLAIN SELECT INSERT(a, 1, 1, 'x') FROM t", Read, false, 1},
		{"EXPLAIN SELECT * FROM t FOR UPDATE", Read, false, 1},
		{"EXPLAIN EXTENDED REPLACE INTO t VALUES (1)", Write, false, 1},
		{"EXPLAIN FOR CONNECTION 5", Read, false, 1},
		{"DESCRIBE t", Read, false, 1},
		{"DESCRIBE UPDATE t SET a = 1", Write, false, 1},
		{"ANALYZE FORMAT=JSON SELECT * FROM t FOR UPDATE", Read, false, 1},
		{"ANALYZE INSERT INTO t VALUES (1) ON DUPLICATE KEY UPDATE a = 2", Write, false, 1},
		{"ANALYZE (SELECT 1)", Read, false, 1},
		{"ANALYZE UPDATE (t) SET a = 1", Write, true, 1},
		// "$" starts a name, @x.y is one user variable.
		{"UPDATE t AS $where SET a = 1", Write, true, 1},
		{"UPDATE t $where SET a = 1", Write, true, 1},
		{"UPDATE t SET a = @x.where", Write, true, 1},
		{"UPDATE t SET a = @where", Write, true, 1},
		{"DELETE FROM t RETURNING @x.where", Write, true, 1},
		{"UPDATE t SET a = .5WHERE id = 1", Write, false, 1},
	})
}

func TestNestedExecutableCommentNeedsServerRights(t *testing.T) {
	for _, sql := range []string{
		"/*!999999 /* x */ SELECT 1 */ DROP TABLE t",
		"SELECT /*!12345 1 /*!12345 2 */ */",
		// Without a version only the reading as code sees the inner comment.
		"/*! SELECT /* x */ 1 */",
		"SELECT /*! 1 /*! 2 */ */",
	} {
		if info := Classify(sql, MariaDB); info.Kind != Structure || !info.Server {
			t.Errorf("%q: %+v", sql, info)
		}
	}
	// Without nesting, a skipped versioned comment stays a plain read.
	if info := Classify("SELECT 1 /*!999999 , 2 */", MariaDB); info.Kind != Read || info.Server {
		t.Errorf("plain versioned comment: %+v", info)
	}
}

func TestSystemVariablesStayVisible(t *testing.T) {
	if info := Classify("SET @@global.max_connections = 10", MariaDB); !info.Server {
		t.Errorf("%+v", info)
	}
	if info := Classify("SET @x = 1", MariaDB); info.Server {
		t.Errorf("a user variable: %+v", info)
	}
}

func TestDiscardOnlyForChanges(t *testing.T) {
	// One reading explains a DELETE, the other drops a table: that runs.
	if info := Classify("/*!999999 EXPLAIN DELETE FROM t WHERE id = 1 */ DROP TABLE t", MariaDB); info.Kind != Structure || info.Discard {
		t.Errorf("%+v", info)
	}
}

func TestReturnsFollowsTheStrongerReading(t *testing.T) {
	if info := Classify("/*!999999 SELECT 1 */ DELETE FROM t WHERE id = 1", MariaDB); info.Kind != Write || info.Returns {
		t.Errorf("%+v", info)
	}
}

func FuzzClassify(f *testing.F) {
	for _, s := range []string{"SELECT 1", "DELETE FROM t WHERE $a$ x $a$", "'unterminated", "$$", "/*", "/*!", "`a``b`", "E'\\"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, sql string) {
		for _, syn := range []Syntax{Postgres, MariaDB} {
			info := Classify(sql, syn) // must not panic or hang
			if info.Kind < Read || info.Kind > Structure {
				t.Fatalf("invalid kind %d", info.Kind)
			}
		}
	})
}

func TestClassifyServerWide(t *testing.T) {
	cases := []struct {
		sql  string
		syn  Syntax
		want bool
	}{
		{"ALTER SYSTEM SET archive_command = 'x'", Postgres, true},
		{"alter system reset all", Postgres, true},
		{"/* hidden */ ALTER SYSTEM SET work_mem = '1GB'", Postgres, true},
		{"CREATE ROLE r LOGIN", Postgres, true},
		{"ALTER USER u PASSWORD 'x'", Postgres, true},
		{"DROP DATABASE other", Postgres, true},
		{"CREATE TABLESPACE ts LOCATION '/tmp'", Postgres, true},
		{"GRANT pg_read_server_files TO me", Postgres, true},
		{"REVOKE admin FROM me", Postgres, true},
		{"GRANT SELECT ON t TO me", Postgres, false},
		{"ALTER TABLE t ADD c int", Postgres, false},
		{"CREATE SCHEMA s", Postgres, false},
		{"SET search_path = public", Postgres, false},
		{"SELECT 'ALTER SYSTEM'", Postgres, false},
		{"SET GLOBAL general_log = OFF", MariaDB, true},
		{"SET @@global.general_log = OFF", MariaDB, true},
		{"/*!SET GLOBAL general_log = OFF*/", MariaDB, true},
		{"CREATE USER 'a'@'%'", MariaDB, true},
		{"RENAME USER a TO b", MariaDB, true},
		{"DROP SCHEMA other", MariaDB, true},
		{"GRANT ALL ON *.* TO a", MariaDB, true},
		{"GRANT SELECT ON shop.* TO a", MariaDB, false},
		{"SET SESSION sql_mode = ''", MariaDB, false},
		{"GRANT ALTER SYSTEM ON PARAMETER work_mem TO r", Postgres, true},
		{"GRANT SET ON PARAMETER log_statement TO r", Postgres, true},
		{"GRANT ALL ON DATABASE other TO r", Postgres, true},
		{"REVOKE CREATE ON TABLESPACE ts FROM r", Postgres, true},
		{"GRANT SELECT ON ALL TABLES IN SCHEMA s TO r", Postgres, false},
		{"COPY (SELECT 1) TO PROGRAM 'id'", Postgres, true},
		{"COPY t FROM '/var/lib/postgresql/data/postgresql.auto.conf'", Postgres, true},
		{"COPY t TO STDOUT", Postgres, false},
		{"LOAD 'auto_explain'", Postgres, true},
		{"REASSIGN OWNED BY a TO b", Postgres, true},
		{"COMMENT ON ROLE r IS 'x'", Postgres, true},
		{"COMMENT ON TABLE t IS 'x'", Postgres, false},
		{"CREATE USER MAPPING FOR me SERVER s", Postgres, false},
		{"ALTER USER MAPPING FOR me SERVER s OPTIONS (SET user 'x')", Postgres, false},
		{"SET search_path = global", Postgres, false},
		{"CREATE OR REPLACE USER a", MariaDB, true},
		{"CREATE OR REPLACE VIEW v AS SELECT 1", MariaDB, false},
		{"GRANT SELECT ON TABLE *.* TO a", MariaDB, true},
		{"GRANT PROXY ON a TO b", MariaDB, true},
		{"SET PASSWORD FOR other = PASSWORD('x')", MariaDB, true},
		{"SET PASSWORD = PASSWORD('x')", MariaDB, true},
		{"COPY stdin FROM PROGRAM 'id'", Postgres, true},
		{"COPY public.stdout TO '/tmp/x'", Postgres, true},
		{"COPY t (stdin) FROM STDIN", Postgres, false},
		{"COPY (SELECT stdout FROM t) TO STDOUT", Postgres, false},
		{"DO $$BEGIN EXECUTE 'CREATE ROLE x SUPERUSER'; END$$", Postgres, true},
		{"DO 1", MariaDB, false},
		{"CHECKPOINT", Postgres, true},
		{"DROP OWNED BY r", Postgres, true},
		{"CREATE FUNCTION f() RETURNS int LANGUAGE c AS '/tmp/x.so', 'f'", Postgres, true},
		{"CREATE FUNCTION f() RETURNS int LANGUAGE sql AS 'SELECT 1'", Postgres, false},
		{"CREATE SERVER s FOREIGN DATA WRAPPER postgres_fdw", Postgres, false},
		{"CREATE SERVER s FOREIGN DATA WRAPPER mysql OPTIONS (HOST 'x')", MariaDB, true},
		{"CREATE FUNCTION f RETURNS STRING SONAME 'x.so'", MariaDB, true},
		{"SET STATEMENT max_statement_time = 1 FOR CREATE USER a", MariaDB, true},
		{"SET STATEMENT max_statement_time = 1 FOR SELECT 1", MariaDB, false},
		{"SHUTDOWN", MariaDB, true},
		{"(SELECT 1 INTO OUTFILE '/tmp/x')", MariaDB, true},
		{"LOAD DATA INFILE '/etc/passwd' INTO TABLE local", MariaDB, true},
		{"LOAD INDEX INTO CACHE t", MariaDB, false},
		{"INSTALL SONAME 'server_audit'", MariaDB, true},
		{"ALTER SCHEMA other CHARACTER SET utf8mb4", MariaDB, true},
		{"LOAD DATA INFILE '/etc/passwd' INTO TABLE t", MariaDB, true},
		{"LOAD DATA LOCAL INFILE 'x' INTO TABLE t", MariaDB, false},
		{"SELECT * FROM t INTO OUTFILE '/tmp/x'", MariaDB, true},
	}
	for _, c := range cases {
		if got := Classify(c.sql, c.syn).Server; got != c.want {
			t.Errorf("%q: server %v, want %v", c.sql, got, c.want)
		}
	}
}

func TestDiscardMariaDBExplainOfChanges(t *testing.T) {
	if !Classify("EXPLAIN FORMAT=JSON DELETE FROM t WHERE id = 1", MariaDB).Discard {
		t.Error("EXPLAIN of a change runs rolled back on MariaDB")
	}
	if Classify("EXPLAIN FORMAT=JSON SELECT 1", MariaDB).Discard || Classify("EXPLAIN (FORMAT JSON) DELETE FROM t", Postgres).Discard {
		t.Error("only MariaDB's EXPLAIN of a change needs it")
	}
}
