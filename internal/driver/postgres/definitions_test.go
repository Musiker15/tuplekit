// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"slices"
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
)

func TestSplitGUCList(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want []string
		ok   bool
	}{
		{`"$user", public`, []string{"$user", "public"}, true},
		{`"My S", public`, []string{"My S", "public"}, true},
		{`""`, []string{""}, true},
		{``, []string{}, true},
		{`  a ,b  `, []string{"a", "b"}, true},
		{`"say ""hi"""`, []string{`say "hi"`}, true},
		// set_config takes unquoted names with any character but a comma
		// or a blank; the form writes each as a literal.
		{`public,a;select/**/1;--`, []string{"public", "a;select/**/1;--"}, true},
		{`a,`, nil, false},
		{`,a`, nil, false},
		{`"open`, nil, false},
		{`a b`, nil, false},
		{`MySchema`, nil, false},
		{`"MySchema"`, []string{"MySchema"}, true},
	} {
		got, ok := splitGUCList(c.raw)
		if ok != c.ok || (ok && !slices.Equal(got, c.want)) {
			t.Errorf("%q: got %q %v, want %q %v", c.raw, got, ok, c.want, c.ok)
		}
	}
}

func TestSettings(t *testing.T) {
	got, ok := settings([]string{`search_path="My S", public`, "work_mem=64MB", "my.x=a=b"})
	want := []driver.Setting{
		{Name: "search_path", Values: []string{"My S", "public"}},
		{Name: "work_mem", Values: []string{"64MB"}},
		{Name: "my.x", Values: []string{"a=b"}},
	}
	if !ok || len(got) != len(want) {
		t.Fatalf("got %+v %v", got, ok)
	}
	for i := range want {
		if got[i].Name != want[i].Name || !slices.Equal(got[i].Values, want[i].Values) {
			t.Errorf("%d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	if _, ok := settings([]string{`search_path=a,`}); ok {
		t.Error("a broken list was read")
	}
	if _, ok := settings([]string{"novalue"}); ok {
		t.Error("an entry without = was read")
	}
}
