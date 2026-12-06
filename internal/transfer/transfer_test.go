// SPDX-License-Identifier: AGPL-3.0-only

package transfer

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/driver"
)

func str(v string) *string { return &v }

func readAll(t *testing.T, r *CSVReader) [][]Field {
	t.Helper()
	var out [][]Field
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, rec)
	}
}

func TestCSVRoundTrip(t *testing.T) {
	rows := [][]*string{
		{str("1"), nil, str("")},
		{str("a,b"), str(`say "hi"`), str("two\nlines")},
		{str(" padded "), str(`\N`), str("ä;ö")},
	}
	for _, delim := range []rune{',', ';', '\t'} {
		var buf bytes.Buffer
		w := NewCSVWriter(&buf, delim)
		for _, r := range rows {
			if err := w.Write(r); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		got := readAll(t, NewCSVReader(&buf, delim))
		if len(got) != len(rows) {
			t.Fatalf("%q: %d records", delim, len(got))
		}
		for i, r := range rows {
			for k, v := range r {
				f := got[i][k]
				if v == nil {
					if f.Quoted || f.Value != "" {
						t.Errorf("%q row %d col %d: NULL came back as %+v", delim, i, k, f)
					}
					continue
				}
				if f.Value != *v || (*v == "" && !f.Quoted) {
					t.Errorf("%q row %d col %d: %q came back as %+v", delim, i, k, *v, f)
				}
			}
		}
	}
}

func TestCSVReaderDetails(t *testing.T) {
	r := NewCSVReader(strings.NewReader("\uFEFFid,name\r\n1,\"a\r\nb\"\n2,c"), ',')
	recs := readAll(t, r)
	if len(recs) != 3 || recs[0][0].Value != "id" || recs[1][1].Value != "a\r\nb" || recs[2][1].Value != "c" {
		t.Fatalf("records: %+v", recs)
	}
	if r.Line() != 4 {
		t.Fatalf("the last record starts on line 4, got %d", r.Line())
	}
	for _, bad := range []string{`"open`, `a"b`, `"a"b`} {
		_, err := NewCSVReader(strings.NewReader(bad), ',').Read()
		if !errors.Is(err, ErrSyntax) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func FuzzCSVRoundTrip(f *testing.F) {
	f.Add("a", "", "\"x\"\r\n")
	f.Fuzz(func(t *testing.T, a, b, c string) {
		row := []*string{str(a), nil, str(b), str(c)}
		var buf bytes.Buffer
		w := NewCSVWriter(&buf, ',')
		if err := w.Write(row); err != nil {
			t.Fatal(err)
		}
		_ = w.Flush()
		recs, err := NewCSVReader(&buf, ',').Read()
		if err != nil {
			if errors.Is(err, ErrSyntax) && (!validUTF8(a) || !validUTF8(b) || !validUTF8(c)) {
				return // invalid UTF-8 is refused on reading
			}
			t.Fatalf("%q: %v", buf.String(), err)
		}
		if len(recs) != 4 || recs[0].Value != a || recs[2].Value != b || recs[3].Value != c || recs[1].Quoted || recs[1].Value != "" {
			t.Fatalf("round trip of %q %q %q gave %+v", a, b, c, recs)
		}
	})
}

func validUTF8(s string) bool { return strings.ToValidUTF8(s, "\uFFFD") == s }

func TestJSON(t *testing.T) {
	var buf bytes.Buffer
	w, _ := NewJSONWriter(&buf, []string{"id", `we"ird`})
	_ = w.Write([]*string{str("1"), nil})
	_ = w.Write([]*string{str("2"), str("ä\n")})
	_ = w.Close()
	want := []map[string]*string{{"id": str("1"), `we"ird`: nil}, {"id": str("2"), `we"ird`: str("ä\n")}}
	for name, input := range map[string]string{
		"array":  buf.String(),
		"ndjson": "{\"id\":\"1\",\"we\\\"ird\":null}\n{\"id\":\"2\",\"we\\\"ird\":\"ä\\n\"}\n",
	} {
		r := NewJSONReader(strings.NewReader(input))
		var got []map[string]*string
		for {
			o, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			got = append(got, o)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %v", name, got)
		}
	}
	o, err := NewJSONReader(strings.NewReader(`[{"n": 1.50, "b": true, "doc": {"a": [1]}}]`)).Read()
	if err != nil || *o["n"] != "1.50" || *o["b"] != "true" || *o["doc"] != `{"a": [1]}` {
		t.Fatalf("values: %v %v", o, err)
	}
	for _, bad := range []string{`[1]`, `"x"`, `[{"a":1,"a":2}]`, `[{"a":1}] x`, `{"a":`} {
		r := NewJSONReader(strings.NewReader(bad))
		var err error
		for err == nil {
			_, err = r.Read()
		}
		if !errors.Is(err, ErrJSON) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestSQLWriter(t *testing.T) {
	cols := []driver.Column{{Name: "id"}, {Name: "note"}, {Name: "raw", Kind: driver.KindBinary}}
	for engine, want := range map[driver.Engine]string{
		driver.Postgres: `INSERT INTO "t" ("id", "note", "raw") VALUES (E'1', E'it''s \\', E'\\x00ff');` + "\n" +
			`INSERT INTO "t" ("id", "note", "raw") VALUES (E'2', NULL, NULL);` + "\n",
		driver.MariaDB: "INSERT INTO `t` (`id`, `note`, `raw`) VALUES ('1', 'it''s \\\\', X'00FF');\n" +
			"INSERT INTO `t` (`id`, `note`, `raw`) VALUES ('2', NULL, NULL);\n",
	} {
		q := func(n string) string {
			if engine == driver.Postgres {
				return `"` + n + `"`
			}
			return "`" + n + "`"
		}
		var buf bytes.Buffer
		w := NewSQLWriter(&buf, engine, q("t"), cols, []string{q("id"), q("note"), q("raw")})
		raw := `\x00ff`
		if engine == driver.MariaDB {
			raw = "0x00FF"
		}
		if err := w.Write([]*string{str("1"), str(`it's \`), str(raw)}); err != nil {
			t.Fatal(err)
		}
		_ = w.Write([]*string{str("2"), nil, nil})
		_ = w.Flush()
		if buf.String() != want {
			t.Errorf("%s:\n got %s\nwant %s", engine, buf.String(), want)
		}
	}
}
