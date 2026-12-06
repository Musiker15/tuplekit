// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"strings"
	"testing"
)

func TestTypeName(t *testing.T) {
	ok := map[string]string{
		"int":                      "int",
		"INT UNSIGNED":             "int unsigned",
		"varchar(100)":             "varchar(100)",
		"decimal( 10 , 2 )":        "decimal(10,2)",
		"double precision":         "double",
		"boolean":                  "tinyint(1)",
		"bigint unsigned zerofill": "bigint unsigned zerofill",
	}
	for in, want := range ok {
		got, valid := TypeName(in)
		if !valid || got != want {
			t.Errorf("%q: got %q %v, want %q", in, got, valid, want)
		}
	}
	for _, bad := range []string{"", "nope", "int; DROP TABLE t", "varchar(100) COLLATE x", "enum('a')", "boolean(1)", "int evil"} {
		if got, valid := TypeName(bad); valid {
			t.Errorf("%q was accepted as %q", bad, got)
		}
	}
}

func FuzzTypeName(f *testing.F) {
	for _, s := range []string{"int", "varchar(10)", "decimal(1,2) unsigned"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, valid := TypeName(s)
		if !valid {
			return
		}
		// Only names from the list, digits, parentheses, commas and spaces.
		for _, r := range got {
			if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789(), ", r) {
				t.Fatalf("%q gave %q", s, got)
			}
		}
	})
}

func TestGlobalPrivileges(t *testing.T) {
	lines := []string{
		"GRANT RELOAD, SHOW DATABASES ON *.* TO `r1` WITH GRANT OPTION",
		"GRANT USAGE ON *.* TO `u'x`@`%` IDENTIFIED BY PASSWORD '*2470C0C06DEE42FD1618BB99005ADCA2EC9D1E19'",
		"GRANT SELECT ON `d1`.* TO `r1`",
		"GRANT `a ON *.* TO ` TO `u`@`%`",
		"GRANT SELECT ON `x ON *.* TO `.* TO `u`@`%`",
		"GRANT ALL PRIVILEGES ON *.* TO `allp`@`%`",
		"SET DEFAULT ROLE `r1` FOR `u'x`@`%`",
	}
	got := strings.Join(GlobalPrivileges(lines), ",")
	if got != "RELOAD,SHOW DATABASES,ALL PRIVILEGES" {
		t.Fatalf("got %s", got)
	}
}

func TestAuthPlugins(t *testing.T) {
	for _, c := range []struct{ plugin, alt, want string }{
		{"", "", "mysql_native_password"},
		{"mysql_native_password", `[{"plugin":"unix_socket"},{}]`, "unix_socket,mysql_native_password"},
		{"ed25519", "", "ed25519"},
		{"mysql_native_password", "not json", "mysql_native_password"},
	} {
		if got := strings.Join(AuthPlugins(c.plugin, c.alt), ","); got != c.want {
			t.Errorf("%q %q: got %s", c.plugin, c.alt, got)
		}
	}
}
