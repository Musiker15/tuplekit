// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import (
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestMaintain(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	maria, _ := driver.Get(driver.MariaDB)
	tbl := driver.TableName{Database: "shop", Schema: "public", Name: `or"ders`}
	cases := []struct {
		d    driver.Driver
		op   string
		want string
	}{
		{pg, Vacuum, `VACUUM "public"."or""ders"`},
		{pg, VacuumAnalyze, `VACUUM (ANALYZE) "public"."or""ders"`},
		{pg, VacuumFull, `VACUUM (FULL) "public"."or""ders"`},
		{pg, Analyze, `ANALYZE "public"."or""ders"`},
		{pg, Reindex, `REINDEX TABLE "public"."or""ders"`},
		{pg, ReindexOnline, `REINDEX TABLE CONCURRENTLY "public"."or""ders"`},
		{maria, Analyze, "ANALYZE TABLE `shop`.`or\"ders`"},
		{maria, Check, "CHECK TABLE `shop`.`or\"ders`"},
		{maria, Optimize, "OPTIMIZE TABLE `shop`.`or\"ders`"},
		{maria, Repair, "REPAIR TABLE `shop`.`or\"ders`"},
	}
	for _, tc := range cases {
		got := filled(t, tc.d, func() (Result, error) { return Maintain(tc.d, tbl, tc.op) })
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: got %q, want %q", tc.op, got, tc.want)
		}
	}
	// Operations of the other engine are refused.
	for _, bad := range []struct {
		d  driver.Driver
		op string
	}{{pg, Optimize}, {pg, Repair}, {maria, Vacuum}, {maria, ReindexOnline}, {pg, "drop"}} {
		_, err := Maintain(bad.d, tbl, bad.op)
		wantCode(t, err, "invalid_action")
	}
	if !HeavyMaintenance(VacuumFull) || HeavyMaintenance(Analyze) || HeavyMaintenance(ReindexOnline) {
		t.Fatal("heavy operations")
	}
}
