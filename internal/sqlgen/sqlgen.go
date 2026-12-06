// SPDX-License-Identifier: AGPL-3.0-only

// Package sqlgen builds the SQL for reading and changing table rows. Forms
// send intents (filter on a column, change a row with this key); only this
// package turns them into SQL. Identifiers are quoted by the driver, values
// are always parameters, and column names must exist in the table.
package sqlgen

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// MaxCellChars is how many characters of a value the grid receives.
const MaxCellChars = 10000

// Table is a table with its columns as the server reported them.
type Table struct {
	Database string
	Schema   string
	Name     string
	Columns  []driver.Column
}

// Statement is one SQL statement with its parameters.
type Statement struct {
	SQL    string `json:"sql"`
	Params []any  `json:"params"`
}

// Fingerprint identifies the exact statements of a preview, so the server
// can refuse to run anything else than what the user saw.
func Fingerprint(stmts []Statement) string {
	b, _ := json.Marshal(stmts)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Error is a problem with the request, not with the database.
type Error struct {
	Code   string
	Column string
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func bad(code, column, format string, args ...any) *Error {
	return &Error{Code: code, Column: column, Msg: fmt.Sprintf(format, args...)}
}

// Filter operators.
const (
	OpEq       = "eq"
	OpNe       = "ne"
	OpLt       = "lt"
	OpLe       = "le"
	OpGt       = "gt"
	OpGe       = "ge"
	OpContains = "contains"
	OpIsNull   = "is_null"
	OpNotNull  = "not_null"
)

var comparisons = map[string]string{OpEq: "=", OpNe: "<>", OpLt: "<", OpLe: "<=", OpGt: ">", OpGe: ">="}

// Filter is one condition; all filters are combined with AND.
type Filter struct {
	Column string `json:"column"`
	Op     string `json:"op"`
	Value  string `json:"value"`
}

// Sort orders by a column.
type Sort struct {
	Column string `json:"column"`
	Desc   bool   `json:"desc"`
}

type builder struct {
	d      driver.Dialect
	params []any
}

func (b *builder) add(v any) int {
	b.params = append(b.params, v)
	return len(b.params)
}

func (t Table) column(name string) (driver.Column, bool) {
	for _, c := range t.Columns {
		if c.Name == name {
			return c, true
		}
	}
	return driver.Column{}, false
}

func (t Table) primaryKey() []driver.Column {
	var pk []driver.Column
	for _, c := range t.Columns {
		if c.PrimaryKey {
			pk = append(pk, c)
		}
	}
	return pk
}

// Editable reports whether rows can be changed: only tables with a primary key.
func (t Table) Editable() bool { return len(t.primaryKey()) > 0 }

// escapeLike escapes the LIKE wildcards with "!", the escape character the dialects use.
func escapeLike(s string) string {
	return strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(s)
}

// Select builds the query for one page of rows. Every column is read as
// text, cut after MaxCellChars characters.
func Select(d driver.Dialect, t Table, filters []Filter, sorts []Sort, limit, offset int) (Statement, error) {
	if len(t.Columns) == 0 {
		return Statement{}, errors.New("table has no columns")
	}
	name, err := d.QualifiedName(t.Database, t.Schema, t.Name)
	if err != nil {
		return Statement{}, err
	}
	b := &builder{d: d}
	cols := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		q, err := d.QuoteIdentifier(c.Name)
		if err != nil {
			return Statement{}, err
		}
		cols[i] = d.ReadExpr(q, c, MaxCellChars)
	}
	sqlText := "SELECT " + strings.Join(cols, ", ") + " FROM " + name
	var where []string
	for _, f := range filters {
		c, ok := t.column(f.Column)
		if !ok {
			return Statement{}, bad("unknown_column", f.Column, "column %q does not exist", f.Column)
		}
		q, err := d.QuoteIdentifier(c.Name)
		if err != nil {
			return Statement{}, err
		}
		switch f.Op {
		case OpIsNull:
			where = append(where, q+" IS NULL")
		case OpNotNull:
			where = append(where, q+" IS NOT NULL")
		case OpContains:
			n := b.add(escapeLike(f.Value))
			where = append(where, d.ContainsExpr(q, c, n))
		default:
			op, ok := comparisons[f.Op]
			if !ok {
				return Statement{}, bad("unknown_operator", f.Column, "operator %q is not supported", f.Op)
			}
			n := b.add(f.Value)
			where = append(where, q+" "+op+" "+d.ValueExpr(n, c))
		}
	}
	if len(where) > 0 {
		sqlText += " WHERE " + strings.Join(where, " AND ")
	}
	var order []string
	for _, s := range sorts {
		c, ok := t.column(s.Column)
		if !ok {
			return Statement{}, bad("unknown_column", s.Column, "column %q does not exist", s.Column)
		}
		q, err := d.QuoteIdentifier(c.Name)
		if err != nil {
			return Statement{}, err
		}
		order = append(order, d.OrderExpr(q, s.Desc))
	}
	// A stable order for paging: the primary key after the chosen sorting.
	for _, c := range t.primaryKey() {
		q, err := d.QuoteIdentifier(c.Name)
		if err != nil {
			return Statement{}, err
		}
		order = append(order, q+" ASC")
	}
	if len(order) > 0 {
		sqlText += " ORDER BY " + strings.Join(order, ", ")
	}
	l := b.add(limit)
	o := b.add(offset)
	sqlText += " " + d.LimitOffset(l, o)
	return Statement{SQL: sqlText, Params: b.params}, nil
}

// Value is a cell value to write: nil writes NULL.
type Value = *string

func (t Table) writable(name string) (driver.Column, error) {
	c, ok := t.column(name)
	if !ok {
		return c, bad("unknown_column", name, "column %q does not exist", name)
	}
	if c.Generated || c.Kind == driver.KindBinary {
		return c, bad("column_not_writable", name, "column %q cannot be written here", name)
	}
	return c, nil
}

// whereKey builds "pk1 = ? AND pk2 = ?" for the full primary key.
func (t Table) whereKey(b *builder, key map[string]string) (string, error) {
	pk := t.primaryKey()
	if len(pk) == 0 {
		return "", bad("no_primary_key", "", "rows of a table without a primary key cannot be changed")
	}
	if len(key) != len(pk) {
		return "", bad("invalid_key", "", "the key must name every primary key column")
	}
	parts := make([]string, 0, len(pk))
	for _, c := range pk {
		v, ok := key[c.Name]
		if !ok {
			return "", bad("invalid_key", c.Name, "primary key column %q is missing", c.Name)
		}
		q, err := b.d.QuoteIdentifier(c.Name)
		if err != nil {
			return "", err
		}
		n := b.add(v)
		parts = append(parts, q+" = "+b.d.ValueExpr(n, c))
	}
	return strings.Join(parts, " AND "), nil
}

func sortedNames(values map[string]Value, t Table) []string {
	// Columns in table order, so the statement text is stable.
	var out []string
	for _, c := range t.Columns {
		if _, ok := values[c.Name]; ok {
			out = append(out, c.Name)
		}
	}
	return out
}

// Insert builds an INSERT. Columns left out get their default.
func Insert(d driver.Dialect, t Table, values map[string]Value) (Statement, error) {
	name, err := d.QualifiedName(t.Database, t.Schema, t.Name)
	if err != nil {
		return Statement{}, err
	}
	for col := range values {
		if _, err := t.writable(col); err != nil {
			return Statement{}, err
		}
	}
	b := &builder{d: d}
	names := sortedNames(values, t)
	var sqlText string
	if len(names) == 0 {
		sqlText = d.InsertDefaults(name)
	} else {
		cols := make([]string, len(names))
		vals := make([]string, len(names))
		for i, n := range names {
			c, _ := t.column(n)
			q, err := d.QuoteIdentifier(n)
			if err != nil {
				return Statement{}, err
			}
			cols[i] = q
			if values[n] == nil {
				vals[i] = "NULL"
				continue
			}
			vals[i] = d.ValueExpr(b.add(*values[n]), c)
		}
		sqlText = "INSERT INTO " + name + " (" + strings.Join(cols, ", ") + ") VALUES (" + strings.Join(vals, ", ") + ")"
	}
	return Statement{SQL: sqlText, Params: b.params}, nil
}

// Export builds the query that reads every row with whole values, ordered
// by the primary key when there is one.
func Export(d driver.Dialect, t Table) (Statement, error) {
	name, err := d.QualifiedName(t.Database, t.Schema, t.Name)
	if err != nil {
		return Statement{}, err
	}
	cols := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		q, err := d.QuoteIdentifier(c.Name)
		if err != nil {
			return Statement{}, err
		}
		cols[i] = d.ReadExpr(q, c, 0)
	}
	sqlText := "SELECT " + strings.Join(cols, ", ") + " FROM " + name
	if pk := t.primaryKey(); len(pk) > 0 {
		order := make([]string, len(pk))
		for i, c := range pk {
			q, _ := d.QuoteIdentifier(c.Name)
			order[i] = q
		}
		sqlText += " ORDER BY " + strings.Join(order, ", ")
	}
	return Statement{SQL: sqlText, Params: []any{}}, nil
}

// Importable returns the column for an import: it must exist and must not
// be computed by the server. Binary columns take hex values.
func (t Table) Importable(name string) (driver.Column, error) {
	c, ok := t.column(name)
	if !ok {
		return c, bad("unknown_column", name, "column %q does not exist", name)
	}
	if c.Generated || c.Computed {
		return c, bad("column_not_writable", name, "column %q is generated by the server", name)
	}
	return c, nil
}

// InsertRows builds one INSERT for many rows into the given columns, which
// must come from Importable. A nil value writes NULL.
func InsertRows(d driver.Dialect, t Table, columns []driver.Column, rows [][]*string) (Statement, error) {
	name, err := d.QualifiedName(t.Database, t.Schema, t.Name)
	if err != nil {
		return Statement{}, err
	}
	cols := make([]string, len(columns))
	for i, c := range columns {
		if cols[i], err = d.QuoteIdentifier(c.Name); err != nil {
			return Statement{}, err
		}
	}
	b := &builder{d: d}
	tuples := make([]string, len(rows))
	vals := make([]string, len(columns))
	for r, row := range rows {
		for i, c := range columns {
			switch {
			case row[i] == nil:
				vals[i] = "NULL"
			case c.Kind == driver.KindBinary:
				vals[i] = d.BinaryValueExpr(b.add(*row[i]), c)
			default:
				vals[i] = d.ValueExpr(b.add(*row[i]), c)
			}
		}
		tuples[r] = "(" + strings.Join(vals, ", ") + ")"
	}
	return Statement{SQL: "INSERT INTO " + name + " (" + strings.Join(cols, ", ") + ") VALUES " + strings.Join(tuples, ", "), Params: b.params}, nil
}

// Update builds an UPDATE of exactly one row, identified by its primary key.
func Update(d driver.Dialect, t Table, key map[string]string, values map[string]Value) (Statement, error) {
	if len(values) == 0 {
		return Statement{}, bad("nothing_to_change", "", "no column was changed")
	}
	name, err := d.QualifiedName(t.Database, t.Schema, t.Name)
	if err != nil {
		return Statement{}, err
	}
	for col := range values {
		if _, err := t.writable(col); err != nil {
			return Statement{}, err
		}
	}
	b := &builder{d: d}
	var sets []string
	for _, n := range sortedNames(values, t) {
		c, err := t.writable(n)
		if err != nil {
			return Statement{}, err
		}
		q, err := d.QuoteIdentifier(n)
		if err != nil {
			return Statement{}, err
		}
		if values[n] == nil {
			sets = append(sets, q+" = NULL")
			continue
		}
		sets = append(sets, q+" = "+d.ValueExpr(b.add(*values[n]), c))
	}
	where, err := t.whereKey(b, key)
	if err != nil {
		return Statement{}, err
	}
	return Statement{SQL: "UPDATE " + name + " SET " + strings.Join(sets, ", ") + " WHERE " + where, Params: b.params}, nil
}

// Delete builds a DELETE of exactly one row, identified by its primary key.
func Delete(d driver.Dialect, t Table, key map[string]string) (Statement, error) {
	name, err := d.QualifiedName(t.Database, t.Schema, t.Name)
	if err != nil {
		return Statement{}, err
	}
	b := &builder{d: d}
	where, err := t.whereKey(b, key)
	if err != nil {
		return Statement{}, err
	}
	return Statement{SQL: "DELETE FROM " + name + " WHERE " + where, Params: b.params}, nil
}
