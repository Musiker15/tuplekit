// SPDX-License-Identifier: AGPL-3.0-only

package sqlgen

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/driver/mariadb"
	"github.com/Musiker15/tuplekit/internal/driver/postgres"
)

var pg = postgres.Driver{}
var maria = mariadb.Driver{}

func table() Table {
	return Table{Database: "shop", Schema: "public", Name: `or"ders`, Columns: []driver.Column{
		{Name: "id", Type: "bigint", Kind: driver.KindNumber, PrimaryKey: true},
		{Name: "note", Type: "text", Kind: driver.KindText, Nullable: true},
		{Name: `we"ird`, Type: "integer", Kind: driver.KindNumber},
		{Name: "total", Type: "numeric(10,2)", Kind: driver.KindNumber, Generated: true},
		{Name: "blob", Type: "bytea", Kind: driver.KindBinary, Nullable: true},
	}}
}

func str(s string) *string { return &s }

func TestSelectPostgres(t *testing.T) {
	st, err := Select(pg, table(), []Filter{
		{Column: "note", Op: OpContains, Value: "50%_off!"},
		{Column: `we"ird`, Op: OpGe, Value: "3"},
		{Column: "note", Op: OpIsNull},
	}, []Sort{{Column: "note", Desc: true}}, 50, 100)
	if err != nil {
		t.Fatal(err)
	}
	want := `SELECT left("id"::text, 10001), left("note"::text, 10001), left("we""ird"::text, 10001), left("total"::text, 10001), left("blob"::text, 10001)` +
		` FROM "public"."or""ders" WHERE "note"::text ILIKE '%' || $1 || '%' ESCAPE '!' AND "we""ird" >= CAST($2::text AS integer) AND "note" IS NULL` +
		` ORDER BY "note" DESC NULLS LAST, "id" ASC LIMIT $3 OFFSET $4`
	if st.SQL != want {
		t.Fatalf("sql\n got %s\nwant %s", st.SQL, want)
	}
	if !reflect.DeepEqual(st.Params, []any{"50!%!_off!!", "3", 50, 100}) {
		t.Fatalf("params %v", st.Params)
	}
}

func TestSelectMariaDB(t *testing.T) {
	st, err := Select(maria, table(), []Filter{{Column: "note", Op: OpEq, Value: "x"}}, nil, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := "SELECT LEFT(CAST(`id` AS CHAR), 10001), LEFT(CAST(`note` AS CHAR), 10001), LEFT(CAST(`we\"ird` AS CHAR), 10001), " +
		"LEFT(CAST(`total` AS CHAR), 10001), CONCAT('0x', HEX(SUBSTRING(`blob`, 1, 5001))) FROM `shop`.`or\"ders` " +
		"WHERE `note` = ? ORDER BY `id` ASC LIMIT ? OFFSET ?"
	if st.SQL != want {
		t.Fatalf("sql\n got %s\nwant %s", st.SQL, want)
	}
}

func TestWrites(t *testing.T) {
	tb := table()
	ins, err := Insert(pg, tb, map[string]Value{"note": str("hi"), `we"ird`: nil, "id": str("7")})
	if err != nil {
		t.Fatal(err)
	}
	if ins.SQL != `INSERT INTO "public"."or""ders" ("id", "note", "we""ird") VALUES (CAST($1::text AS bigint), CAST($2::text AS text), NULL)` {
		t.Fatalf("insert %s", ins.SQL)
	}
	if !reflect.DeepEqual(ins.Params, []any{"7", "hi"}) {
		t.Fatalf("insert params %v", ins.Params)
	}
	def, _ := Insert(maria, tb, nil)
	if def.SQL != "INSERT INTO `shop`.`or\"ders` () VALUES ()" {
		t.Fatalf("default insert %s", def.SQL)
	}
	up, err := Update(maria, tb, map[string]string{"id": "7"}, map[string]Value{"note": nil, `we"ird`: str("1")})
	if err != nil {
		t.Fatal(err)
	}
	if up.SQL != "UPDATE `shop`.`or\"ders` SET `note` = NULL, `we\"ird` = ? WHERE `id` = ?" || !reflect.DeepEqual(up.Params, []any{"1", "7"}) {
		t.Fatalf("update %s %v", up.SQL, up.Params)
	}
	del, err := Delete(pg, tb, map[string]string{"id": "7"})
	if err != nil || del.SQL != `DELETE FROM "public"."or""ders" WHERE "id" = CAST($1::text AS bigint)` {
		t.Fatalf("delete %s %v", del.SQL, err)
	}
}

func TestRejects(t *testing.T) {
	tb := table()
	code := func(err error) string {
		var e *Error
		if errors.As(err, &e) {
			return e.Code
		}
		return ""
	}
	_, err := Select(pg, tb, []Filter{{Column: "nope", Op: OpEq}}, nil, 1, 0)
	if code(err) != "unknown_column" {
		t.Errorf("unknown filter column: %v", err)
	}
	_, err = Select(pg, tb, []Filter{{Column: "note", Op: "; DROP"}}, nil, 1, 0)
	if code(err) != "unknown_operator" {
		t.Errorf("unknown operator: %v", err)
	}
	_, err = Select(pg, tb, nil, []Sort{{Column: "id; DROP TABLE x"}}, 1, 0)
	if code(err) != "unknown_column" {
		t.Errorf("unknown sort column: %v", err)
	}
	if _, err = Update(pg, tb, map[string]string{"id": "1"}, map[string]Value{"total": str("1")}); code(err) != "column_not_writable" {
		t.Errorf("generated column: %v", err)
	}
	if _, err = Insert(pg, tb, map[string]Value{"blob": str("x")}); code(err) != "column_not_writable" {
		t.Errorf("binary column: %v", err)
	}
	if _, err = Update(pg, tb, map[string]string{"id": "1"}, map[string]Value{"missing": nil}); code(err) != "unknown_column" {
		t.Errorf("unknown update column: %v", err)
	}
	if _, err = Delete(pg, tb, map[string]string{}); code(err) != "invalid_key" {
		t.Errorf("empty key: %v", err)
	}
	if _, err = Delete(pg, tb, map[string]string{"note": "x"}); code(err) != "invalid_key" {
		t.Errorf("wrong key column: %v", err)
	}
	noPK := tb
	noPK.Columns = tb.Columns[1:]
	if _, err = Delete(pg, noPK, map[string]string{"note": "x"}); code(err) != "no_primary_key" {
		t.Errorf("no primary key: %v", err)
	}
	if noPK.Editable() || !tb.Editable() {
		t.Error("only tables with a primary key are editable")
	}
	if _, err = Update(pg, tb, map[string]string{"id": "1"}, nil); code(err) != "nothing_to_change" {
		t.Errorf("empty update: %v", err)
	}
}

func TestFingerprint(t *testing.T) {
	a := []Statement{{SQL: "DELETE FROM x WHERE id = $1", Params: []any{"1"}}}
	b := []Statement{{SQL: "DELETE FROM x WHERE id = $1", Params: []any{"2"}}}
	again := []Statement{{SQL: "DELETE FROM x WHERE id = $1", Params: []any{"1"}}}
	if Fingerprint(a) == Fingerprint(b) || Fingerprint(a) != Fingerprint(again) {
		t.Fatal("the fingerprint must depend on SQL and parameters")
	}
}
