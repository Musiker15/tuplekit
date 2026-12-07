// SPDX-License-Identifier: AGPL-3.0-only

package sqlexec

import (
	"reflect"
	"strings"
	"testing"
)

func TestClassifyInSessionMode(t *testing.T) {
	outfile := `SELECT '\' INTO OUTFILE '/tmp/x'`
	if info := Classify(outfile, MariaDB); info.Kind != Read {
		t.Fatalf("with backslash escapes the OUTFILE is inside the string: %+v", info)
	}
	if info := ClassifyIn(outfile, MariaDB, Mode{NoBackslashEscapes: true}); info.Kind != Structure || !info.Server {
		t.Errorf("NO_BACKSLASH_ESCAPES: %+v", info)
	}
	ansi := `SELECT "\" INTO OUTFILE '/tmp/x'`
	if info := ClassifyIn(ansi, MariaDB, Mode{AnsiQuotes: true}); info.Kind != Structure || !info.Server {
		t.Errorf("ANSI_QUOTES: %+v", info)
	}
	update := `UPDATE t SET a = 'x\' WHERE 1=0 --'`
	if info := Classify(update, Postgres); info.Unbounded {
		t.Fatalf("standard strings: %+v", info)
	}
	if info := ClassifyIn(update, Postgres, Mode{BackslashStrings: true}); !info.Unbounded {
		t.Errorf("standard_conforming_strings off: %+v", info)
	}
	// A statement that names the setting is read in every mode.
	for _, c := range []struct {
		sql string
		syn Syntax
	}{
		{`SET STATEMENT sql_mode='NO_BACKSLASH_ESCAPES' FOR SELECT '\' INTO OUTFILE '/tmp/x'`, MariaDB},
		{`SELECT set_config('standard_conforming_strings', 'off', false), 'x\' , 1 WHERE 1=0 --'`, Postgres},
	} {
		info := Classify(c.sql, c.syn)
		if c.syn == MariaDB && (info.Kind != Structure || !info.Server) {
			t.Errorf("%q: %+v", c.sql, info)
		}
		if c.syn == Postgres && info.Statements != 1 {
			t.Errorf("%q: %+v", c.sql, info)
		}
	}
}

func TestParseSQLMode(t *testing.T) {
	for in, want := range map[string]Mode{
		"STRICT_TRANS_TABLES,ERROR_FOR_DIVISION_BY_ZERO": {},
		"NO_BACKSLASH_ESCAPES":                           {NoBackslashEscapes: true},
		"REAL_AS_FLOAT,PIPES_AS_CONCAT,ANSI":             {AnsiQuotes: true},
		"oracle":                                         {AnsiQuotes: true},
		"ANSI_QUOTES,NO_BACKSLASH_ESCAPES":               {NoBackslashEscapes: true, AnsiQuotes: true},
	} {
		if got := ParseSQLMode(in); got != want {
			t.Errorf("%q: %+v", in, got)
		}
	}
}

func TestModesAfter(t *testing.T) {
	start := []Mode{{}}
	all := AllModes(MariaDB)
	for _, c := range []struct {
		stmt string
		want []Mode
	}{
		{"SELECT 1", start},
		{"/*!40101 SET @OLD_SQL_MODE=@@SQL_MODE, SQL_MODE='NO_AUTO_VALUE_ON_ZERO' */", []Mode{{}}},
		{"SET sql_mode = 'NO_BACKSLASH_ESCAPES'", []Mode{{NoBackslashEscapes: true}}},
		{"SET @@session.sql_mode = 'ANSI'", []Mode{{AnsiQuotes: true}}},
		// Two strings next to each other are one value.
		{"SET sql_mode = '' 'NO_BACKSLASH_ESCAPES'", all},
		{"SET GLOBAL sql_mode = ''", all},
		{"SET sql_mode = @OLD_SQL_MODE", all},
		{"SET sql_mode = CONCAT(@@sql_mode, ',NO_BACKSLASH_ESCAPES')", all},
		{"SET STATEMENT sql_mode = '' FOR SELECT 1", all},
		{"SELECT @@sql_mode = ''", all},
	} {
		if got := ModesAfter(c.stmt, MariaDB, start); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %+v", c.stmt, got)
		}
	}
	for stmt, want := range map[string][]Mode{
		"SET standard_conforming_strings = off":                          {{BackslashStrings: true}},
		"SET SESSION standard_conforming_strings TO 'on'":                {{}},
		"SET LOCAL standard_conforming_strings = off":                    AllModes(Postgres),
		"SELECT set_config('standard_conforming_strings', 'off', false)": AllModes(Postgres),
		"RESET standard_conforming_strings":                              AllModes(Postgres),
	} {
		if got := ModesAfter(stmt, Postgres, start); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v", stmt, got)
		}
	}
}

func TestClassifyAllReadsMentionsInEveryMode(t *testing.T) {
	sql := `SET STATEMENT sql_mode='NO_BACKSLASH_ESCAPES' FOR SELECT '\' INTO OUTFILE '/tmp/x'`
	if info := ClassifyAll(sql, MariaDB, []Mode{{}}); info.Kind != Structure || !info.Server {
		t.Errorf("%+v", info)
	}
	if info := ClassifyAll(`SELECT 'a\'`, MariaDB, AllModes(MariaDB)); info.Statements != 1 {
		t.Errorf("every mode: %+v", info)
	}
}

func TestBracketsInMSSQLMode(t *testing.T) {
	if got := ParseSQLMode("PIPES_AS_CONCAT,ANSI_QUOTES,IGNORE_SPACE,MSSQL"); got != (Mode{AnsiQuotes: true, Brackets: true}) {
		t.Fatalf("%+v", got)
	}
	sql := "UPDATE t AS [ WHERE ] SET a = 0"
	if info := ClassifyIn(sql, MariaDB, Mode{AnsiQuotes: true, Brackets: true}); !info.Unbounded {
		t.Errorf("brackets: %+v", info)
	}
	var stmts []string
	err := SplitIn(strings.NewReader("SET sql_mode = 'MSSQL'; SELECT [a;b]; SELECT 2"), MariaDB, 1<<20, Mode{},
		func(s string, _ int) error { stmts = append(stmts, s); return nil })
	if err != nil || len(stmts) != 3 {
		t.Errorf("split: %q %v", stmts, err)
	}
}

func TestModesAfterOnlyTrustsPlainSets(t *testing.T) {
	all := AllModes(MariaDB)
	for _, stmt := range []string{
		"SET sql_mode='NO_BACKSLASH_ESCAPES',/* sql_mode='' */ @a=1",
		"SET sql_mode='NO_BACKSLASH_ESCAPES', /*!999999 sql_mode='' */ @a=1",
		"SET sql_mode='NO_BACKSLASH_ESCAPES', @a='x', sql_mode=''",
		"SET sql_mode=DEFAULT",
		// A server older than 99.99 skips this comment.
		"/*!999999 SET sql_mode='NO_BACKSLASH_ESCAPES' */",
		// MariaDB leaves 50700 to 99999 to MySQL.
		"/*!50700 SET sql_mode='NO_BACKSLASH_ESCAPES' */",
		"/*!99999 SET sql_mode='NO_BACKSLASH_ESCAPES' */",
	} {
		if got := ModesAfter(stmt, MariaDB, []Mode{{}}); !reflect.DeepEqual(got, all) {
			t.Errorf("%q: %+v", stmt, got)
		}
	}
	for _, stmt := range []string{"RESET ALL", "DISCARD ALL", "ROLLBACK TO SAVEPOINT s", "ROLLBACK"} {
		if got := ModesAfter(stmt, Postgres, []Mode{{BackslashStrings: true}}); !reflect.DeepEqual(got, AllModes(Postgres)) {
			t.Errorf("%q: %+v", stmt, got)
		}
	}
}

func TestLexSensitive(t *testing.T) {
	for sql, want := range map[string]bool{
		"SELECT 1":                      false,
		"INSERT INTO t VALUES (1, 'a')": false,
		"SELECT 'ä'":                    true,
		// The same rights in every mode, so the mode does not matter.
		`SELECT 'a\', 1`: false,
		`DELETE FROM t ORDER BY '\', ' WHERE 1=0 -- '`: true,
	} {
		if got := LexSensitive(sql, MariaDB); got != want {
			t.Errorf("%q: %v", sql, got)
		}
	}
}
