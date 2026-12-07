// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import (
	"errors"
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// filled runs the server's quoting the way the tests imagine it.
func filled(t *testing.T, d driver.Driver, build func() (Result, error)) []string {
	t.Helper()
	res, err := build()
	if err != nil {
		t.Fatal(err)
	}
	values := make([]string, len(res.Pending))
	for i, it := range res.Pending {
		values[i] = serverText(t, d, it)
	}
	if res, err = Fill(res, values); err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(res.Statements))
	for i, st := range res.Statements {
		out[i] = st.SQL
	}
	return out
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("got %v, want %s", err, code)
	}
}

var languages = []string{"plpgsql", "sql"}

func newFunction() Routine {
	def := "1"
	return Routine{
		Name: "add_one",
		Arguments: []Argument{
			{Mode: "in", Name: "x", Type: "integer", Default: &def},
			{Mode: "out", Name: "y", Type: "numeric(10,2)"},
		},
		Language: "sql", Volatility: "stable", Security: "invoker", Parallel: "safe",
		Body: "SELECT x + 1, 'it''s'",
	}
}

func TestWriteRoutineNew(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	got := filled(t, pg, func() (Result, error) {
		return WriteRoutine(pg, "public", driver.KindFunction, newFunction(), nil, nil, languages)
	})
	want := `CREATE FUNCTION "public"."add_one"("x" integer DEFAULT '1', OUT "y" numeric(10,2))
LANGUAGE "sql"
STABLE
CALLED ON NULL INPUT
PARALLEL SAFE
SECURITY INVOKER
AS 'SELECT x + 1, ''it''''s'''`
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n--\n"), want)
	}

	r := newFunction()
	r.Arguments = nil
	r.Returns = Returns{Kind: "setof", Type: "text"}
	r.Strict, r.Security, r.Volatility, r.Parallel = true, "definer", "immutable", "unsafe"
	got = filled(t, pg, func() (Result, error) {
		return WriteRoutine(pg, `my"s`, driver.KindFunction, r, nil, nil, languages)
	})
	if !strings.HasPrefix(got[0], `CREATE FUNCTION "my""s"."add_one"()`+"\nRETURNS SETOF text\n") ||
		!strings.Contains(got[0], "\nIMMUTABLE\nSTRICT\nPARALLEL UNSAFE\nSECURITY DEFINER\n") {
		t.Fatalf("got %s", got[0])
	}

	p := Routine{Name: "noop", Language: "plpgsql", Security: "invoker", Body: "BEGIN END"}
	got = filled(t, pg, func() (Result, error) {
		return WriteRoutine(pg, "public", driver.KindProcedure, p, nil, nil, languages)
	})
	if got[0] != "CREATE PROCEDURE \"public\".\"noop\"()\nLANGUAGE \"plpgsql\"\nSECURITY INVOKER\nAS 'BEGIN END'" {
		t.Fatalf("got %s", got[0])
	}
}

func TestWriteRoutineChange(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	o := &driver.SchemaObject{Kind: driver.KindFunction, Schema: "public", Name: "add_one", Signature: "x integer"}
	src := &driver.RoutineSource{Arguments: "x integer DEFAULT 3", Result: "integer", Kept: "COST 5",
		Settings: []driver.Setting{
			{Name: "search_path", Values: []string{"My S", "public", "a;DROP TABLE b;--"}},
			{Name: "work_mem", Values: []string{"64MB"}},
			{Name: "search_path", Values: []string{}},
		}}
	r := newFunction()
	// Name, arguments and result of the request are not read for a change.
	r.Name, r.Returns = "other", Returns{Kind: "void"}
	got := filled(t, pg, func() (Result, error) {
		return WriteRoutine(pg, "ignored", driver.KindFunction, r, o, src, languages)
	})
	want := `CREATE OR REPLACE FUNCTION "public"."add_one"(x integer DEFAULT 3)
RETURNS integer
LANGUAGE "sql"
STABLE
CALLED ON NULL INPUT
PARALLEL SAFE
SECURITY INVOKER
COST 5
SET "search_path" = 'My S', 'public', 'a;DROP TABLE b;--'
SET "work_mem" = '64MB'
SET "search_path" = ''
AS 'SELECT x + 1, ''it''''s'''`
	if got[0] != want {
		t.Fatalf("got\n%s\nwant\n%s", got[0], want)
	}
	_, err := WriteRoutine(pg, "public", driver.KindFunction, r, o, &driver.RoutineSource{Unsupported: driver.FormSQLBody}, languages)
	wantCode(t, err, "form_unsupported")
	_, err = WriteRoutine(pg, "public", driver.KindFunction, r, o, nil, languages)
	wantCode(t, err, "form_unsupported")
}

func TestWriteRoutineRefuses(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	maria, _ := driver.Get(driver.MariaDB)
	bad := "x'; DROP TABLE a; --"
	for _, c := range []struct {
		name   string
		d      driver.Driver
		kind   string
		change func(*Routine)
		code   string
	}{
		{"mariadb", maria, driver.KindFunction, func(*Routine) {}, "not_supported"},
		{"view", pg, driver.KindView, func(*Routine) {}, "invalid_kind"},
		{"language not on the server", pg, driver.KindFunction, func(r *Routine) { r.Language = "plpython3u" }, "invalid_language"},
		{"language spelled differently", pg, driver.KindFunction, func(r *Routine) { r.Language = "SQL" }, "invalid_language"},
		{"volatility", pg, driver.KindFunction, func(r *Routine) { r.Volatility = bad }, "invalid_routine"},
		{"parallel", pg, driver.KindFunction, func(r *Routine) { r.Parallel = bad }, "invalid_routine"},
		{"security", pg, driver.KindFunction, func(r *Routine) { r.Security = bad }, "invalid_routine"},
		{"mode", pg, driver.KindFunction, func(r *Routine) { r.Arguments[0].Mode = bad }, "invalid_arguments"},
		{"type", pg, driver.KindFunction, func(r *Routine) { r.Arguments[0].Type = bad }, "invalid_type"},
		{"returns", pg, driver.KindFunction, func(r *Routine) { r.Returns = Returns{Kind: bad} }, "invalid_returns"},
		{"returns type", pg, driver.KindFunction, func(r *Routine) { r.Returns = Returns{Kind: "type", Type: bad} }, "invalid_type"},
		{"serial", pg, driver.KindFunction, func(r *Routine) { r.Arguments[0].Type = "serial" }, "invalid_type"},
		{"empty name", pg, driver.KindFunction, func(r *Routine) { r.Name = "" }, "invalid_name"},
		{"NUL in body", pg, driver.KindFunction, func(r *Routine) { r.Body = "a\x00b" }, "invalid_value"},
		{"long body", pg, driver.KindFunction, func(r *Routine) { r.Body = strings.Repeat("x", MaxBodyBytes+1) }, "invalid_body"},
		{"procedure returns", pg, driver.KindProcedure, func(r *Routine) { r.Volatility, r.Parallel, r.Returns = "", "", Returns{Kind: "void"} }, "invalid_returns"},
		{"procedure volatility", pg, driver.KindProcedure, func(r *Routine) { r.Parallel = "" }, "invalid_routine"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newFunction()
			c.change(&r)
			_, err := WriteRoutine(c.d, "public", c.kind, r, nil, nil, languages)
			wantCode(t, err, c.code)
		})
	}
}

func TestWriteRoutineQuotesEverything(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	bad := `x" ; DROP TABLE a; --`
	r := newFunction()
	r.Name, r.Arguments[0].Name, r.Body = bad, bad, bad
	*r.Arguments[0].Default = bad
	res, err := WriteRoutine(pg, bad, driver.KindFunction, r, nil, nil, languages)
	if err != nil {
		t.Fatal(err)
	}
	// Before the server fills them in, no text of the request is in the
	// statement.
	if strings.Contains(res.Statements[0].SQL, "DROP") {
		t.Fatalf("request text in the statement: %s", res.Statements[0].SQL)
	}
}

var trColumns = []driver.Column{{Name: "id"}, {Name: "Total"}}

func newTrigger() Trigger {
	return Trigger{Name: "audit", Table: "orders", Timing: "before", Events: []string{"update", "insert"},
		Columns: []string{"Total", "id"}, Level: "row", Function: driver.QualifiedName{Schema: "x", Name: "y"},
		Arguments: []string{"a", "it's"}}
}

func TestWriteTrigger(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	table := driver.TableName{Database: "db", Schema: "public", Name: "orders"}
	fn := driver.QualifiedName{Schema: "util", Name: "stamp"}
	got := filled(t, pg, func() (Result, error) {
		return WriteTrigger(pg, newTrigger(), table, trColumns, fn, nil, nil)
	})
	want := `CREATE TRIGGER "audit"
BEFORE INSERT OR UPDATE OF "Total", "id"
ON "public"."orders"
FOR EACH ROW
EXECUTE FUNCTION "util"."stamp"('a', 'it''s')`
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n--\n"), want)
	}

	o := &driver.SchemaObject{Kind: driver.KindTrigger, Schema: "public", Name: "audit", Table: "orders"}
	tr := newTrigger()
	tr.Name, tr.Timing, tr.Events, tr.Columns, tr.Level, tr.Arguments = "other", "after", []string{"truncate"}, nil, "statement", nil
	got = filled(t, pg, func() (Result, error) {
		return WriteTrigger(pg, tr, table, trColumns, fn, o, &driver.TriggerSource{Enabled: "D"})
	})
	want = `CREATE OR REPLACE TRIGGER "audit"
AFTER TRUNCATE
ON "public"."orders"
FOR EACH STATEMENT
EXECUTE FUNCTION "util"."stamp"()`
	if len(got) != 2 || got[0] != want || got[1] != `ALTER TABLE "public"."orders" DISABLE TRIGGER "audit"` {
		t.Fatalf("got\n%s", strings.Join(got, "\n--\n"))
	}
	for state, want := range map[string]string{"O": "", "R": "ENABLE REPLICA TRIGGER", "A": "ENABLE ALWAYS TRIGGER"} {
		got = filled(t, pg, func() (Result, error) {
			return WriteTrigger(pg, tr, table, trColumns, fn, o, &driver.TriggerSource{Enabled: state})
		})
		if (want == "") != (len(got) == 1) || (want != "" && !strings.Contains(got[1], want)) {
			t.Fatalf("%s: got %v", state, got)
		}
	}
	_, err := WriteTrigger(pg, tr, table, trColumns, fn, o, &driver.TriggerSource{Unsupported: driver.FormWhen})
	wantCode(t, err, "form_unsupported")
}

func TestWriteTriggerRefuses(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	maria, _ := driver.Get(driver.MariaDB)
	table := driver.TableName{Schema: "public", Name: "orders"}
	fn := driver.QualifiedName{Schema: "util", Name: "stamp"}
	for _, c := range []struct {
		name   string
		d      driver.Driver
		change func(*Trigger)
		code   string
	}{
		{"mariadb", maria, func(*Trigger) {}, "not_supported"},
		{"timing", pg, func(tr *Trigger) { tr.Timing = "during" }, "invalid_trigger"},
		{"level", pg, func(tr *Trigger) { tr.Level = "table" }, "invalid_trigger"},
		{"no event", pg, func(tr *Trigger) { tr.Events, tr.Columns = nil, nil }, "invalid_trigger"},
		{"unknown event", pg, func(tr *Trigger) { tr.Events = append(tr.Events, "select") }, "invalid_trigger"},
		{"event twice", pg, func(tr *Trigger) { tr.Events = append(tr.Events, "insert") }, "invalid_trigger"},
		{"unknown column", pg, func(tr *Trigger) { tr.Columns = []string{"total"} }, "unknown_column"},
		{"column twice", pg, func(tr *Trigger) { tr.Columns = []string{"id", "id"} }, "invalid_columns"},
		{"columns without update", pg, func(tr *Trigger) { tr.Events = []string{"insert"} }, "invalid_trigger"},
		{"empty name", pg, func(tr *Trigger) { tr.Name = "" }, "invalid_name"},
		{"NUL in argument", pg, func(tr *Trigger) { tr.Arguments = []string{"\x00"} }, "invalid_value"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := newTrigger()
			c.change(&tr)
			_, err := WriteTrigger(c.d, tr, table, trColumns, fn, nil, nil)
			wantCode(t, err, c.code)
		})
	}
}
