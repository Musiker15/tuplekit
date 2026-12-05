// SPDX-License-Identifier: AGPL-3.0-only

package driver_test

import (
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/driver/mariadb"
	"github.com/Musiker15/tuplekit/internal/driver/postgres"
)

// checkQuoted verifies that quoted is name wrapped in q with every q doubled,
// so the identifier cannot end early and inject SQL.
func checkQuoted(t *testing.T, q, name, quoted string) {
	t.Helper()
	if len(quoted) < 2 || !strings.HasPrefix(quoted, q) || !strings.HasSuffix(quoted, q) {
		t.Fatalf("%q is not wrapped in %s", quoted, q)
	}
	inner := quoted[1 : len(quoted)-1]
	if strings.Contains(strings.ReplaceAll(inner, q+q, ""), q) {
		t.Fatalf("unescaped %s inside %q", q, quoted)
	}
	if strings.ReplaceAll(inner, q+q, q) != name {
		t.Fatalf("round trip changed %q to %q", name, inner)
	}
}

var seeds = []string{"users", `a"b`, "a`b", `"; DROP TABLE x; --`, "<img src=x onerror=alert(1)>", "", "x\x00y", "trailing ", "ä", strings.Repeat("a", 70)}

func FuzzQuotePostgres(f *testing.F) {
	for _, s := range seeds {
		f.Add(s)
	}
	d := postgres.Driver{}
	f.Fuzz(func(t *testing.T, name string) {
		quoted, err := d.QuoteIdentifier(name)
		if err != nil {
			return
		}
		checkQuoted(t, `"`, name, quoted)
	})
}

func FuzzQuoteMariaDB(f *testing.F) {
	for _, s := range seeds {
		f.Add(s)
	}
	d := mariadb.Driver{}
	f.Fuzz(func(t *testing.T, name string) {
		quoted, err := d.QuoteIdentifier(name)
		if err != nil {
			return
		}
		checkQuoted(t, "`", name, quoted)
	})
}

func TestQuoteRejects(t *testing.T) {
	for _, d := range []driver.Driver{postgres.Driver{}, mariadb.Driver{}} {
		for _, bad := range []string{"", "a\x00b", strings.Repeat("x", 65), "\xff"} {
			if _, err := d.QuoteIdentifier(bad); err == nil {
				t.Errorf("%s accepted %q", d.Engine(), bad)
			}
		}
	}
	if _, err := (mariadb.Driver{}).QuoteIdentifier("name "); err == nil {
		t.Error("MariaDB names must not end with a space")
	}
}

func TestMariaDBVersionParsing(t *testing.T) {
	cases := []struct {
		in           string
		major, minor int
		maria        bool
	}{
		{"11.8.2-MariaDB-ubu2404", 11, 8, true},
		{"10.6.21-MariaDB-log", 10, 6, true},
		{"8.4.3", 8, 4, false},
	}
	for _, c := range cases {
		maj, minor, maria := mariadb.ParseVersion(c.in)
		if maj != c.major || minor != c.minor || maria != c.maria {
			t.Errorf("%s: got %d.%d %v", c.in, maj, minor, maria)
		}
	}
}
