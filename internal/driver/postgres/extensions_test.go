// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"slices"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	got := []string{"1.10", "1.9", "2.0", "1.0", "1.9.1", "1.09", "1.0beta", "unpackaged"}
	slices.SortFunc(got, compareVersions)
	want := []string{"1.0", "1.0beta", "1.09", "1.9", "1.9.1", "1.10", "2.0", "unpackaged"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for _, c := range []struct {
		a, b string
		want int
	}{{"1.0", "1.00", -1}, {"1.00", "1.0", 1}, {"1.0", "1.0", 0}, {"", "1", -1}, {"1", "", 1}, {"", "", 0}} {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
