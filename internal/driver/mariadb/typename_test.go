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
