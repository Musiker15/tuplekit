// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"errors"
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestConfigValues(t *testing.T) {
	d := Driver{}
	list := driver.ConfigSetting{Name: "search_path", Type: "string", List: true}
	cases := []struct {
		s     driver.ConfigSetting
		in    string
		want  []string
		wrong bool
	}{
		{driver.ConfigSetting{Type: "integer"}, "64MB", []string{"64MB"}, false},
		{driver.ConfigSetting{Type: "bool"}, "TRUE", []string{"on"}, false},
		{driver.ConfigSetting{Type: "bool"}, "sometimes", nil, true},
		{driver.ConfigSetting{Type: "enum", Options: []string{"minimal", "replica", "logical"}}, "Logical", []string{"logical"}, false},
		{driver.ConfigSetting{Type: "enum", Options: []string{"minimal"}}, "x", nil, true},
		{list, `"$user", public`, []string{"$user", "public"}, false},
		{list, `"My Schema", b`, []string{"My Schema", "b"}, false},
		{list, `Public`, nil, true},
		{list, ``, nil, true},
		{list, ` , `, nil, true},
		{driver.ConfigSetting{Type: "string"}, "a\x00b", nil, true},
		{driver.ConfigSetting{Type: "string"}, "x'; DROP TABLE t; --", []string{"x'; DROP TABLE t; --"}, false},
	}
	for _, tc := range cases {
		got, err := d.ConfigValues(tc.s, tc.in)
		if tc.wrong {
			if !errors.Is(err, driver.ErrInvalidValue) {
				t.Errorf("%q: got %v, want an invalid value", tc.in, got)
			}
			continue
		}
		if err != nil || len(got) != len(tc.want) {
			t.Fatalf("%q: got %+v %v, want %q", tc.in, got, err, tc.want)
		}
		for i := range got {
			if got[i].Text != tc.want[i] || got[i].Raw {
				t.Errorf("%q: got %+v, want %q quoted", tc.in, got[i], tc.want[i])
			}
		}
	}
}
