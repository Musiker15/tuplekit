// SPDX-License-Identifier: AGPL-3.0-only

package sqlexec

import "testing"

func TestParseDefinition(t *testing.T) {
	cases := []struct {
		sql     string
		syn     Syntax
		kind    string
		replace bool
	}{
		{"CREATE FUNCTION f() RETURNS int LANGUAGE sql AS 'SELECT 1'", Postgres, "function", false},
		{"create or replace function f() returns int as $$ select 1 $$ language sql", Postgres, "function", true},
		{"CREATE OR REPLACE PROCEDURE p() BEGIN ATOMIC SELECT 1; END", Postgres, "procedure", true},
		{"CREATE OR REPLACE TRIGGER t BEFORE INSERT ON a FOR EACH ROW EXECUTE FUNCTION f()", Postgres, "trigger", true},
		{"CREATE CONSTRAINT TRIGGER t AFTER INSERT ON a FOR EACH ROW EXECUTE FUNCTION f()", Postgres, "trigger", false},
		{"CREATE RECURSIVE VIEW v (n) AS SELECT 1", Postgres, "view", false},
		{"-- note\nCREATE VIEW v AS SELECT 1", Postgres, "view", false},
		{"CREATE OR REPLACE ALGORITHM=UNDEFINED DEFINER=`root`@`%` SQL SECURITY DEFINER VIEW `v` AS select 1", MariaDB, "view", true},
		{"CREATE DEFINER=root@localhost FUNCTION f() RETURNS int RETURN 1", MariaDB, "function", false},
		{"CREATE DEFINER = CURRENT_USER() PROCEDURE p() BEGIN SELECT 1; SELECT 2; END", MariaDB, "procedure", false},
		{"CREATE DEFINER=CURRENT_USER TRIGGER t BEFORE INSERT ON a FOR EACH ROW SET NEW.id = 1", MariaDB, "trigger", false},
		{"CREATE DEFINER=app_role EVENT e ON SCHEDULE EVERY 1 DAY DO SELECT 1", MariaDB, "event", false},
		{"CREATE OR REPLACE AGGREGATE FUNCTION agg(x int) RETURNS int BEGIN RETURN 1; END", MariaDB, "function", true},
		// Anything else is no definition.
		{"CREATE TABLE t (id int)", Postgres, "", false},
		{"CREATE MATERIALIZED VIEW m AS SELECT 1", Postgres, "", false},
		{"CREATE TEMP VIEW v AS SELECT 1", Postgres, "", false},
		{"CREATE OR REPLACE TEMPORARY VIEW v AS SELECT 1", Postgres, "", false},
		{"DROP FUNCTION f()", Postgres, "", false},
		{"SELECT 'CREATE VIEW v AS SELECT 1'", Postgres, "", false},
		{"CREATE", Postgres, "", false},
		{"", MariaDB, "", false},
	}
	for _, c := range cases {
		got := ParseDefinition(c.sql, c.syn)
		if got.Kind != c.kind || got.Replace != c.replace {
			t.Errorf("%q: got %+v, want kind %q replace %v", c.sql, got, c.kind, c.replace)
		}
	}
}

func TestParseDefinitionName(t *testing.T) {
	cases := []struct {
		sql                        string
		syn                        Syntax
		schema, name, tschema, tab string
	}{
		{"CREATE FUNCTION Add_One(x int) RETURNS int AS 'SELECT 1'", Postgres, "", "add_one", "", ""},
		{`CREATE OR REPLACE FUNCTION "Public"."odd""fn"(x int)`, Postgres, "Public", `odd"fn`, "", ""},
		{"CREATE OR REPLACE VIEW shop.v AS SELECT 1", Postgres, "shop", "v", "", ""},
		{`CREATE OR REPLACE TRIGGER t1 BEFORE UPDATE OF a, b OR INSERT ON shop."Orders" FOR EACH ROW EXECUTE FUNCTION f()`, Postgres, "", "t1", "shop", "Orders"},
		{"CREATE TRIGGER t1 AFTER INSERT ON a FOR EACH ROW EXECUTE FUNCTION f()", Postgres, "", "t1", "", "a"},
		{"CREATE OR REPLACE DEFINER=`root`@`%` FUNCTION `sh``op`.`Add_One`(x INT) RETURNS INT RETURN 1", MariaDB, "sh`op", "Add_One", "", ""},
		{"CREATE FUNCTION IF NOT EXISTS Add_One() RETURNS INT RETURN 1", MariaDB, "", "Add_One", "", ""},
		{"CREATE TRIGGER t1 BEFORE INSERT ON a FOR EACH ROW SET NEW.id = 1", MariaDB, "", "t1", "", ""},
		// Every character outside ASCII belongs to an unquoted name.
		{"CREATE OR REPLACE VIEW v1€ AS SELECT 1", Postgres, "", "v1€", "", ""},
		{"CREATE OR REPLACE VIEW v1\u00a0x AS SELECT 1", MariaDB, "", "v1\u00a0x", "", ""},
		// Names that cannot be read stay empty.
		{"CREATE VIEW 'v' AS SELECT 1", Postgres, "", "", "", ""},
		{"CREATE VIEW a.b.c AS SELECT 1", Postgres, "", "", "", ""},
		{"CREATE VIEW", Postgres, "", "", "", ""},
	}
	for _, c := range cases {
		got := ParseDefinition(c.sql, c.syn)
		if got.Schema != c.schema || got.Name != c.name || got.TableSchema != c.tschema || got.Table != c.tab {
			t.Errorf("%q: got %+v", c.sql, got)
		}
	}
	// MariaDB runs executable comments, so OR REPLACE in one counts.
	if d := ParseDefinition("CREATE /*! OR REPLACE */ VIEW v AS SELECT 1", MariaDB); !d.Replace || d.Name != "v" {
		t.Errorf("executable comment: %+v", d)
	}
}

func TestParseDefinitionUnclear(t *testing.T) {
	for _, c := range []struct {
		sql     string
		syn     Syntax
		unclear bool
	}{
		{`CREATE OR REPLACE VIEW U&"v_other" AS SELECT 1`, Postgres, true},
		{`CREATE OR REPLACE VIEW u & x AS SELECT 1`, Postgres, false},
		{"CREATE OR REPLACE VIEW /*M!999999 v1 */ v_other AS SELECT 1", MariaDB, true},
		{"CREATE OR REPLACE VIEW /*!50000 v1 */ AS SELECT 1", MariaDB, true},
		{`CREATE OR REPLACE DEFINER='a\' VIEW v1 AS SELECT 1'@'%' VIEW v_other AS SELECT 1`, MariaDB, true},
		{`CREATE PROCEDURE p() BEGIN SELECT 'a\b'; END`, MariaDB, false},
		{"CREATE OR REPLACE VIEW v1 AS SELECT 1", MariaDB, false},
	} {
		if got := ParseDefinition(c.sql, c.syn); got.Unclear != c.unclear {
			t.Errorf("%q: got %+v", c.sql, got)
		}
	}
}
