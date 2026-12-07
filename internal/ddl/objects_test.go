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
	} {
		if got := drop(c.d, c.o); got != c.want {
			t.Errorf("%s %s: got %s, want %s", c.d.Engine(), c.o.Kind, got, c.want)
		}
	}
	if _, err := DropObject(pg, "shop", driver.SchemaObject{Kind: "table", Schema: "public", Name: "t"}); codeOf(err) != "invalid_kind" {
		t.Fatalf("unknown kind: %v", err)
	}
}
