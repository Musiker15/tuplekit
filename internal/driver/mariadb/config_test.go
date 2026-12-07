// SPDX-License-Identifier: AGPL-3.0-only

package mariadb

import (
	"errors"
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestConfigValues(t *testing.T) {
	d := Driver{}
	intSetting := driver.ConfigSetting{Name: "max_connections", Type: "integer", Min: "10", Max: "100000"}
	cases := []struct {
		s     driver.ConfigSetting
		in    string
		want  string
		raw   bool
		wrong bool
	}{
		{intSetting, "200", "200", true, false},
		{intSetting, " 0200 ", "200", true, false},
		{intSetting, "5", "", false, true},
		{intSetting, "100001", "", false, true},
		{intSetting, "1; DROP TABLE t", "", false, true},
		{intSetting, "1e3", "", false, true},
		{driver.ConfigSetting{Type: "integer", Min: "0", Max: "18446744073709551615"}, "18446744073709551615", "18446744073709551615", true, false},
		{driver.ConfigSetting{Type: "real", Min: "0", Max: "1"}, "0.5", "0.5", true, false},
		{driver.ConfigSetting{Type: "real"}, "NaN", "", false, true},
		{driver.ConfigSetting{Type: "bool"}, "true", "ON", true, false},
		{driver.ConfigSetting{Type: "bool"}, "Off", "OFF", true, false},
		{driver.ConfigSetting{Type: "bool"}, "maybe", "", false, true},
		{driver.ConfigSetting{Type: "enum", Options: []string{"OFF", "ON", "FORCE"}}, "force", "FORCE", false, false},
		{driver.ConfigSetting{Type: "enum", Options: []string{"OFF", "ON"}}, "ON' OR '1", "", false, true},
		{driver.ConfigSetting{Type: "string"}, "it's text", "it's text", false, false},
	}
	for _, tc := range cases {
		got, err := d.ConfigValues(tc.s, tc.in)
		if tc.wrong {
			if !errors.Is(err, driver.ErrInvalidValue) {
				t.Errorf("%q: got %v, want an invalid value", tc.in, got)
			}
			continue
		}
		if err != nil || len(got) != 1 || got[0].Text != tc.want || got[0].Raw != tc.raw {
			t.Errorf("%q: got %+v %v, want %q raw=%v", tc.in, got, err, tc.want, tc.raw)
		}
	}
}
