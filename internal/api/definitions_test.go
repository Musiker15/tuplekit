// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlexec"
)

func TestSameObject(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	maria, _ := driver.Get(driver.MariaDB)
	pgT := &target{drv: pg, database: "sample", schema: "shop"}
	mT := &target{drv: maria, database: "sample"}
	fn := driver.SchemaObject{Kind: driver.KindFunction, Name: "add_one"}
	for _, c := range []struct {
		t    *target
		def  sqlexec.Definition
		o    driver.SchemaObject
		want bool
	}{
		{pgT, sqlexec.Definition{Name: "add_one"}, fn, true},
		{pgT, sqlexec.Definition{Schema: "shop", Name: "add_one"}, fn, true},
		{pgT, sqlexec.Definition{Schema: "public", Name: "add_one"}, fn, false},
		{pgT, sqlexec.Definition{Name: "Add_One"}, fn, false},
		{pgT, sqlexec.Definition{}, fn, false},
		{pgT, sqlexec.Definition{Name: "t1", Table: "a"}, driver.SchemaObject{Kind: driver.KindTrigger, Name: "t1", Table: "a"}, true},
		{pgT, sqlexec.Definition{Name: "t1", Table: "b"}, driver.SchemaObject{Kind: driver.KindTrigger, Name: "t1", Table: "a"}, false},
		{pgT, sqlexec.Definition{Name: "t1", TableSchema: "public", Table: "a"}, driver.SchemaObject{Kind: driver.KindTrigger, Name: "t1", Table: "a"}, false},
		// MariaDB: routine names without case, ASCII only; views exactly.
		{mT, sqlexec.Definition{Name: "ADD_ONE"}, fn, true},
		{mT, sqlexec.Definition{Schema: "sample", Name: "add_one"}, fn, true},
		{mT, sqlexec.Definition{Schema: "other", Name: "add_one"}, fn, false},
		{mT, sqlexec.Definition{Name: "\u212a"}, driver.SchemaObject{Kind: driver.KindFunction, Name: "k"}, false},
		{mT, sqlexec.Definition{Name: "V1"}, driver.SchemaObject{Kind: driver.KindView, Name: "v1"}, false},
	} {
		if got := sameObject(c.t, c.def, c.o); got != c.want {
			t.Errorf("%s %+v vs %+v: got %v", c.t.drv.Engine(), c.def, c.o, got)
		}
	}
}
