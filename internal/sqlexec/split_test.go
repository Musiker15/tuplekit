// SPDX-License-Identifier: AGPL-3.0-only

package sqlexec

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func splitAll(t *testing.T, script string, syn Syntax) ([]string, []int, error) {
	t.Helper()
	var stmts []string
	var lines []int
	err := Split(strings.NewReader(script), syn, 1<<20, func(s string, line int) error {
		stmts = append(stmts, s)
		lines = append(lines, line)
		return nil
	})
	return stmts, lines, err
}

func TestSplitPostgres(t *testing.T) {
	script := "-- header; comment\nCREATE TABLE t (a text);\n\n" +
		"INSERT INTO t VALUES ('a;b'), (E'c\\';d'), ($$e;f$$), ($x$ $$; $x$);\n" +
		"/* outer /* inner; */ still; */ SELECT 1;;\n" +
		"CREATE FUNCTION f() RETURNS int LANGUAGE sql AS $body$ SELECT 1; $body$;\n" +
		"SELECT $1, \"we;ird\" FROM t"
	stmts, lines, err := splitAll(t, script, Postgres)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"-- header; comment\nCREATE TABLE t (a text)",
		"INSERT INTO t VALUES ('a;b'), (E'c\\';d'), ($$e;f$$), ($x$ $$; $x$)",
		"/* outer /* inner; */ still; */ SELECT 1",
		"CREATE FUNCTION f() RETURNS int LANGUAGE sql AS $body$ SELECT 1; $body$",
		"SELECT $1, \"we;ird\" FROM t",
	}
	if !reflect.DeepEqual(stmts, want) {
		t.Fatalf("statements:\n%q\nwant\n%q", stmts, want)
	}
	if !reflect.DeepEqual(lines, []int{1, 4, 5, 6, 7}) {
		t.Fatalf("lines %v", lines)
	}
}

func TestSplitMariaDB(t *testing.T) {
	script := "/*!40101 SET NAMES utf8mb4 */;\n# comment; here\nINSERT INTO `a;b` VALUES ('x\\';y', \"z;\\\"w\");\nSELECT 1"
	stmts, _, err := splitAll(t, script, MariaDB)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/*!40101 SET NAMES utf8mb4 */",
		"# comment; here\nINSERT INTO `a;b` VALUES ('x\\';y', \"z;\\\"w\")",
		"SELECT 1",
	}
	if !reflect.DeepEqual(stmts, want) {
		t.Fatalf("statements:\n%q\nwant\n%q", stmts, want)
	}
}

func TestSplitErrors(t *testing.T) {
	for _, s := range []string{"SELECT 'open", "SELECT $$ open", "/* open"} {
		if _, _, err := splitAll(t, s, Postgres); !errors.Is(err, ErrScript) {
			t.Errorf("%q: %v", s, err)
		}
	}
	err := Split(strings.NewReader(strings.Repeat("x", 100)), Postgres, 10, func(string, int) error { return nil })
	if !errors.Is(err, ErrScript) {
		t.Errorf("long statement: %v", err)
	}
}

// Whatever the input, Split must agree with Classify on what one statement
// is: each piece it returns counts as exactly one statement. A MariaDB
// versioned comment is read two ways by Classify and one way by Split; a
// piece whose readings disagree is refused by the import, so there it is
// enough that the piece is not empty.
func FuzzSplit(f *testing.F) {
	for _, s := range []string{"SELECT 1; SELECT 2", "'a;b'; c", "$$;$$;x", "/* ; */ a; b", "SELECT 1--1; x", "/*!99999 /* ; */ ; */ x", "E'\\';'; x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, script string) {
		for _, syn := range []Syntax{Postgres, MariaDB} {
			_ = Split(strings.NewReader(script), syn, 1<<16, func(stmt string, _ int) error {
				n := Classify(stmt, syn).Statements
				if syn == MariaDB && (strings.Contains(stmt, "/*!") || strings.Contains(stmt, "/*M!")) && n >= 1 {
					return nil
				}
				if n != 1 {
					t.Fatalf("%v: piece %q of %q counts as %d statements", syn, stmt, script, n)
				}
				return nil
			})
		}
	})
}

func TestSplitFollowsTheStringMode(t *testing.T) {
	var stmts []string
	collect := func(s string, _ int) error { stmts = append(stmts, s); return nil }
	script := `SET sql_mode = 'NO_BACKSLASH_ESCAPES'; SELECT 'a\'; SELECT 2`
	if err := SplitIn(strings.NewReader(script), MariaDB, 1<<20, Mode{}, collect); err != nil || len(stmts) != 3 {
		t.Fatalf("after the change: %q %v", stmts, err)
	}
	stmts = nil
	if err := SplitIn(strings.NewReader(`SELECT 'a\'; SELECT 2`), MariaDB, 1<<20, Mode{NoBackslashEscapes: true}, collect); err != nil || len(stmts) != 2 {
		t.Fatalf("from the start: %q %v", stmts, err)
	}
	stmts = nil
	if err := SplitIn(strings.NewReader(`SELECT 'a\'; SELECT 2'`), Postgres, 1<<20, Mode{BackslashStrings: true}, collect); err != nil || len(stmts) != 1 {
		t.Fatalf("PostgreSQL: %q %v", stmts, err)
	}
}

func TestSplitDoubleDash(t *testing.T) {
	// MariaDB reads 1--1 as 1 - -1, so the semicolon after it ends the
	// statement; in PostgreSQL "--" always starts a comment.
	if stmts, _, _ := splitAll(t, "SELECT 1--1; SELECT 2", MariaDB); len(stmts) != 2 {
		t.Errorf("MariaDB: %q", stmts)
	}
	if stmts, _, _ := splitAll(t, "SELECT 1--1; SELECT 2", Postgres); len(stmts) != 1 {
		t.Errorf("PostgreSQL: %q", stmts)
	}
	if stmts, _, _ := splitAll(t, "SELECT 1 --\nSELECT 2", MariaDB); len(stmts) != 1 {
		t.Errorf("MariaDB, comment at the line end: %q", stmts)
	}
}
