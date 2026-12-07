// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import (
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestWriteExtension(t *testing.T) {
	pg, _ := driver.Get(driver.Postgres)
	cases := []struct {
		change ExtensionChange
		want   string
	}{
		{ExtensionChange{Action: InstallExtension, Name: "hstore"}, `CREATE EXTENSION "hstore"`},
		{ExtensionChange{Action: InstallExtension, Name: "earthdistance", Schema: "geo", Version: "1.1", Cascade: true},
			`CREATE EXTENSION "earthdistance" SCHEMA "geo" VERSION '1.1' CASCADE`},
		// Text from the request ends up quoted, never as SQL.
		{ExtensionChange{Action: InstallExtension, Name: `x"; DROP TABLE t; --`, Version: "1'; DROP TABLE t; --"},
			`CREATE EXTENSION "x""; DROP TABLE t; --" VERSION '1''; DROP TABLE t; --'`},
		{ExtensionChange{Action: UpdateExtension, Name: "hstore", Version: "1.8"}, `ALTER EXTENSION "hstore" UPDATE TO '1.8'`},
		{ExtensionChange{Action: RemoveExtension, Name: "hstore"}, `DROP EXTENSION "hstore"`},
	}
	for _, tc := range cases {
		got := filled(t, pg, func() (Result, error) { return WriteExtension(pg, tc.change) })
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%+v: got %q, want %q", tc.change, got, tc.want)
		}
	}
	res, err := WriteExtension(pg, ExtensionChange{Action: RemoveExtension, Name: "hstore"})
	if err != nil || !res.Destructive {
		t.Fatalf("removing is destructive: %+v %v", res, err)
	}
	_, err = WriteExtension(pg, ExtensionChange{Action: "rename", Name: "hstore"})
	wantCode(t, err, "invalid_action")
	_, err = WriteExtension(pg, ExtensionChange{Action: InstallExtension})
	wantCode(t, err, "invalid_name")
	maria, _ := driver.Get(driver.MariaDB)
	_, err = WriteExtension(maria, ExtensionChange{Action: InstallExtension, Name: "hstore"})
	wantCode(t, err, "not_supported")
}
