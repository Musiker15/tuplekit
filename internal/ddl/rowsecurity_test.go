// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import (
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestWriteRowSecurity(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	for _, c := range []struct {
		change      RowSecurityChange
		want        string
		destructive bool
	}{
		{RowSecurityChange{Action: EnableRowSecurity, Schema: "s", Table: "t"}, `ALTER TABLE "s"."t" ENABLE ROW LEVEL SECURITY`, false},
		{RowSecurityChange{Action: DisableRowSecurity, Schema: "s", Table: "t"}, `ALTER TABLE "s"."t" DISABLE ROW LEVEL SECURITY`, true},
		{RowSecurityChange{Action: ForceRowSecurity, Schema: "s", Table: "t"}, `ALTER TABLE "s"."t" FORCE ROW LEVEL SECURITY`, false},
		{RowSecurityChange{Action: NoForceRowSecurity, Schema: "s", Table: "t"}, `ALTER TABLE "s"."t" NO FORCE ROW LEVEL SECURITY`, true},
		// Names from the request end up quoted, never as SQL.
		{RowSecurityChange{Action: DropPolicy, Schema: "s", Table: "t", Policy: `own"; DROP TABLE t; --`},
			`DROP POLICY "own""; DROP TABLE t; --" ON "s"."t"`, true},
	} {
		got := filled(t, pg, func() (Result, error) { return WriteRowSecurity(pg, c.change) })
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%+v: got %q, want %q", c.change, got, c.want)
		}
		if res, _ := WriteRowSecurity(pg, c.change); res.Destructive != c.destructive {
			t.Errorf("%+v: destructive %v", c.change, res.Destructive)
		}
	}
	_, err := WriteRowSecurity(pg, RowSecurityChange{Action: "truncate", Schema: "s", Table: "t"})
	wantCode(t, err, "invalid_action")
	_, err = WriteRowSecurity(pg, RowSecurityChange{Action: DropPolicy, Schema: "s", Table: "t"})
	wantCode(t, err, "invalid_name")
	_, err = WriteRowSecurity(pg, RowSecurityChange{Action: EnableRowSecurity, Table: "t"})
	wantCode(t, err, "invalid_name")
	maria, _ := driver.Get(driver.MariaDB)
	_, err = WriteRowSecurity(maria, RowSecurityChange{Action: EnableRowSecurity, Schema: "s", Table: "t"})
	wantCode(t, err, "not_supported")
}
