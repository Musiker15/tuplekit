// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import (
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestDropObject(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	maria, _ := driver.Get(driver.MariaDB)
	drop := func(d driver.Driver, o driver.SchemaObject) string {
		t.Helper()
		res, err := DropObject(d, "shop", o)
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
		if len(res.Statements) != 1 || !res.Destructive {
			t.Fatalf("result %+v", res)
		}
		return res.Statements[0].SQL
	}
	for _, c := range []struct {
		d    driver.Driver
		o    driver.SchemaObject
		want string
	}{
		{pg, driver.SchemaObject{Kind: "function", Schema: "public", Name: "add_one", Signature: "x integer"}, `DROP FUNCTION "public"."add_one"(x integer)`},
		{pg, driver.SchemaObject{Kind: "procedure", Schema: "public", Name: "noop"}, `DROP PROCEDURE "public"."noop"()`},
		{pg, driver.SchemaObject{Kind: "trigger", Schema: "public", Name: `au"dit`, Table: "b"}, `DROP TRIGGER "au""dit" ON "public"."b"`},
		{pg, driver.SchemaObject{Kind: "sequence", Schema: "public", Name: `odd"seq`}, `DROP SEQUENCE "public"."odd""seq"`},
		{pg, driver.SchemaObject{Kind: "type", Schema: "s", Name: "mood"}, `DROP TYPE "s"."mood"`},
		{pg, driver.SchemaObject{Kind: "domain", Schema: "s", Name: "positive"}, `DROP DOMAIN "s"."positive"`},
		{maria, driver.SchemaObject{Kind: "function", Schema: "shop", Name: "add_one"}, "DROP FUNCTION `shop`.`add_one`"},
		{maria, driver.SchemaObject{Kind: "trigger", Schema: "shop", Name: "audit", Table: "a"}, "DROP TRIGGER `shop`.`audit`"},
		{maria, driver.SchemaObject{Kind: "event", Schema: "shop", Name: "nightly"}, "DROP EVENT `shop`.`nightly`"},
		{maria, driver.SchemaObject{Kind: "sequence", Schema: "shop", Name: "odd`seq"}, "DROP SEQUENCE `shop`.`odd``seq`"},
		{pg, driver.SchemaObject{Kind: "view", Schema: "s", Name: "v"}, `DROP VIEW "s"."v"`},
		{maria, driver.SchemaObject{Kind: "view", Schema: "shop", Name: "v"}, "DROP VIEW `shop`.`v`"},
		{pg, driver.SchemaObject{Kind: "materialized_view", Schema: "s", Name: "m"}, `DROP MATERIALIZED VIEW "s"."m"`},
	} {
		if got := drop(c.d, c.o); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.d.Engine(), c.o.Kind, got, c.want)
		}
	}
	if _, err := DropObject(pg, "shop", driver.SchemaObject{Kind: "table", Schema: "public", Name: "t"}); codeOf(err) != "invalid_kind" {
		t.Fatalf("unknown kind: %v", err)
	}
}

func TestObjectAction(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	maria, _ := driver.Get(driver.MariaDB)
	run := func(d driver.Driver, o driver.SchemaObject, action, value string) (string, error) {
		t.Helper()
		def := driver.ObjectDefinition{Object: o}
		if o.Kind == "event" {
			def.Properties = []driver.Property{{Key: "definer", Value: "app@local@host"}}
		}
		res, err := ObjectAction(d, "shop", def, action, value)
		if err != nil {
			return "", err
		}
		values := make([]string, len(res.Pending))
		for i, it := range res.Pending {
			values[i] = serverText(t, d, it)
		}
		if res, err = Fill(res, values); err != nil {
			t.Fatal(err)
		}
		if len(res.Statements) != 1 {
			t.Fatalf("result %+v", res)
		}
		return res.Statements[0].SQL, nil
	}
	seq := driver.SchemaObject{Kind: "sequence", Schema: "public", Name: `odd"seq`}
	mv := driver.SchemaObject{Kind: "materialized_view", Schema: "s", Name: "m"}
	event := driver.SchemaObject{Kind: "event", Schema: "shop", Name: "nightly"}
	for _, c := range []struct {
		d             driver.Driver
		o             driver.SchemaObject
		action, value string
		want          string
	}{
		{pg, seq, "restart", "42", `ALTER SEQUENCE "public"."odd""seq" RESTART WITH 42`},
		{pg, seq, "restart", "-7", `ALTER SEQUENCE "public"."odd""seq" RESTART WITH -7`},
		{maria, driver.SchemaObject{Kind: "sequence", Name: "s"}, "restart", "+3", "ALTER SEQUENCE `shop`.`s` RESTART WITH 3"},
		// The definer stays; the user name may hold an @, the host not.
		{maria, event, "enable", "", "ALTER DEFINER = 'app@local'@'host' EVENT `shop`.`nightly` ENABLE"},
		{maria, event, "disable", "", "ALTER DEFINER = 'app@local'@'host' EVENT `shop`.`nightly` DISABLE"},
		{pg, mv, "refresh", "", `REFRESH MATERIALIZED VIEW "s"."m"`},
		{pg, mv, "refresh_concurrently", "", `REFRESH MATERIALIZED VIEW CONCURRENTLY "s"."m"`},
	} {
		got, err := run(c.d, c.o, c.action, c.value)
		if err != nil || got != c.want {
			t.Errorf("%s %s %s: got %s %v, want %s", c.d.Engine(), c.o.Kind, c.action, got, err, c.want)
		}
	}
	for _, c := range []struct {
		d             driver.Driver
		o             driver.SchemaObject
		action, value string
		code          string
	}{
		{pg, seq, "restart", "", "invalid_start"},
		{pg, seq, "restart", "1 CYCLE", "invalid_start"},
		{pg, seq, "restart", "9223372036854775808", "invalid_start"},
		{pg, seq, "refresh", "", "invalid_action"},
		{pg, mv, "restart", "1", "invalid_action"},
		{pg, driver.SchemaObject{Kind: "event", Schema: "s", Name: "e"}, "enable", "", "invalid_action"},
		{maria, mv, "refresh", "", "invalid_action"},
		{maria, event, "drop", "", "invalid_action"},
	} {
		if _, err := run(c.d, c.o, c.action, c.value); codeOf(err) != c.code {
			t.Errorf("%s %s %s %q: got %v, want %s", c.d.Engine(), c.o.Kind, c.action, c.value, err, c.code)
		}
	}
}

func TestObjectActionNeedsDefiner(t *testing.T) {
	maria, _ := driver.Get(driver.MariaDB)
	o := driver.SchemaObject{Kind: "event", Name: "nightly"}
	if _, err := ObjectAction(maria, "shop", driver.ObjectDefinition{Object: o}, "enable", ""); codeOf(err) != "invalid_action" {
		t.Fatalf("no definer: %v", err)
	}
	res, err := ObjectAction(maria, "shop", driver.ObjectDefinition{Object: o,
		Properties: []driver.Property{{Key: "definer", Value: "app_role"}}}, "disable", "")
	if err != nil {
		t.Fatal(err)
	}
	values := make([]string, len(res.Pending))
	for i, it := range res.Pending {
		values[i] = serverText(t, maria, it)
	}
	if res, err = Fill(res, values); err != nil || res.Statements[0].SQL != "ALTER DEFINER = 'app_role' EVENT `shop`.`nightly` DISABLE" {
		t.Fatalf("role definer: %+v %v", res, err)
	}
}
