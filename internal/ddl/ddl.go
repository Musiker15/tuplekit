// SPDX-License-Identifier: AGPL-3.0-only

// Package ddl builds the statements of the table designer. The interface
// sends intents ("add a column"), never pieces of SQL. Names of existing
// columns, constraints and indexes are taken from the structure the server
// reported. Values from the request (new names, comments, default values,
// type names) are not put into the SQL text here: the builder leaves a
// placeholder, the database server quotes the value from a parameter
// (driver.Inspector.QuoteValues), and Fill puts the server's text in.
package ddl

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// Error is a rejected change; the API answers 422 with its code.
type Error struct {
	Code  string
	Field string
	Msg   string
}

func (e *Error) Error() string { return e.Msg }

func bad(code, field, format string, args ...any) *Error {
	return &Error{Code: code, Field: field, Msg: fmt.Sprintf(format, args...)}
}

// Default kinds of a column.
const (
	DefaultKeep       = "keep"       // leave as it is (changing a column)
	DefaultNone       = "none"       // no default
	DefaultNull       = "null"       // DEFAULT NULL
	DefaultValue      = "value"      // a literal value
	DefaultExpression = "expression" // one of a fixed list, such as CURRENT_TIMESTAMP
)

// Default is the default value of a column.
type Default struct {
	Kind  string `json:"kind"`
	Value string `json:"value,omitempty"`
}

// ColumnSpec describes a new or changed column.
type ColumnSpec struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Nullable bool    `json:"nullable"`
	Default  Default `json:"default"`
	Comment  string  `json:"comment"`
	// Identity makes a new column an identity (PostgreSQL) or AUTO_INCREMENT
	// column (MariaDB). Existing columns keep what they have.
	Identity bool `json:"identity"`
}

// ForeignKeySpec describes a new foreign key. The API replaces the
// referenced names with the ones the server reports before building.
type ForeignKeySpec struct {
	Name       string   `json:"name"`
	Columns    []string `json:"columns"`
	RefSchema  string   `json:"ref_schema"`
	RefTable   string   `json:"ref_table"`
	RefColumns []string `json:"ref_columns"`
	OnUpdate   string   `json:"on_update"`
	OnDelete   string   `json:"on_delete"`
}

// Action kinds for an existing table.
const (
	AddColumn      = "add_column"
	DropColumn     = "drop_column"
	AlterColumn    = "alter_column"
	SetPrimaryKey  = "set_primary_key"
	DropPrimaryKey = "drop_primary_key"
	AddForeignKey  = "add_foreign_key"
	AddUnique      = "add_unique"
	AddCheck       = "add_check"
	DropConstraint = "drop_constraint"
	CreateIndex    = "create_index"
	DropIndex      = "drop_index"
	RenameTable    = "rename_table"
	SetComment     = "set_comment"
	SetEngine      = "set_engine" // MariaDB
	DropTable      = "drop_table"
)

// Action is one change of an existing table.
type Action struct {
	Kind string `json:"kind"`
	// Name is the existing column (drop, alter), the constraint or index to
	// drop, or the name of a new constraint or index (empty: generated).
	Name       string           `json:"name,omitempty"`
	Column     *ColumnSpec      `json:"column,omitempty"`
	Columns    []string         `json:"columns,omitempty"`
	Unique     bool             `json:"unique,omitempty"`
	ForeignKey *ForeignKeySpec  `json:"foreign_key,omitempty"`
	Conditions []CheckCondition `json:"conditions,omitempty"`
	NewName    string           `json:"new_name,omitempty"`
	Comment    string           `json:"comment,omitempty"`
	// Engine is the new storage engine (MariaDB), as the server names it.
	Engine string `json:"engine,omitempty"`
}

// CheckCondition is one condition of a new CHECK constraint: a column, an
// operator and a value. The conditions of a constraint are joined with AND.
// The form sends these parts, never a piece of SQL.
type CheckCondition struct {
	Column string `json:"column"`
	Op     string `json:"op"`
	Value  string `json:"value,omitempty"`
}

// Operators of a check condition.
var checkOps = map[string]string{
	"eq": "=", "ne": "<>", "lt": "<", "le": "<=", "gt": ">", "ge": ">=", "not_null": "IS NOT NULL",
}

// CreateTable describes a new table.
type CreateTable struct {
	Name       string       `json:"name"`
	Columns    []ColumnSpec `json:"columns"`
	PrimaryKey []string     `json:"primary_key"`
	Comment    string       `json:"comment"`
	// Engine is the storage engine (MariaDB); empty for the server's default.
	Engine string `json:"engine,omitempty"`
}

// Change is either a new table or actions on an existing one.
type Change struct {
	Create  *CreateTable `json:"create,omitempty"`
	Actions []Action     `json:"actions,omitempty"`
}

// Result is what a change does besides its statements.
type Result struct {
	// Statements contain placeholders until Fill puts in the server's text
	// for Pending.
	Statements []sqlgen.Statement
	Pending    []driver.QuoteItem
	// Destructive is true when data is lost: a dropped table or column.
	Destructive bool
	// Table is the name of the table afterwards; empty after DROP TABLE.
	Table string
}

// Limits of a change.
const (
	maxActions    = 50
	maxColumns    = 500
	maxTypeLen    = 100
	maxCommentLen = 2000
	maxConditions = 20
)

// typePattern accepts type names such as "integer", "character varying(200)",
// "numeric(10, 2)", "timestamp(3) with time zone", "int unsigned" or "text[]".
var typePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*( [A-Za-z_][A-Za-z0-9_]*)*( ?\( ?\d{1,5}( ?, ?\d{1,5})? ?\))?( [A-Za-z_][A-Za-z0-9_]*)*(\[\])?$`)

var collationPattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

var onUpdatePattern = regexp.MustCompile(`(?i)^current_timestamp(\(\d?\))?$`)

// Default expressions the designer accepts, keyed by their upper-case
// spelling. The statement gets the value of the list, not the request text.
var defaultExpressions = map[string]string{
	"CURRENT_TIMESTAMP": "CURRENT_TIMESTAMP", "CURRENT_DATE": "CURRENT_DATE", "CURRENT_TIME": "CURRENT_TIME",
	"LOCALTIMESTAMP": "LOCALTIMESTAMP", "LOCALTIME": "LOCALTIME", "NOW()": "NOW()", "TRUE": "TRUE", "FALSE": "FALSE",
}

var engineExpressions = map[driver.Engine]map[string]string{
	driver.Postgres: {"GEN_RANDOM_UUID()": "GEN_RANDOM_UUID()"},
	driver.MariaDB:  {"UUID()": "UUID()", "CURRENT_TIMESTAMP()": "CURRENT_TIMESTAMP()"},
}

var refActions = map[string]string{
	driver.RefNoAction: "NO ACTION", driver.RefRestrict: "RESTRICT", driver.RefCascade: "CASCADE",
	driver.RefSetNull: "SET NULL", driver.RefSetDefault: "SET DEFAULT",
}

// builder holds the target of a change.
type builder struct {
	d       driver.Driver
	engine  driver.Engine
	target  driver.TableName
	current *driver.Structure
	table   string // quoted, qualified name
	out     []sqlgen.Statement
	pending []driver.QuoteItem
}

// placeholder marks where the server's text for pending value i goes. NUL
// cannot occur in names or values, which are checked for it.
func placeholder(i int) string { return "\x00" + strconv.Itoa(i) + "\x00" }

func (b *builder) pend(kind driver.QuoteKind, v string) string {
	b.pending = append(b.pending, driver.QuoteItem{Kind: kind, Value: v})
	return placeholder(len(b.pending) - 1)
}

// newName returns the placeholder for a name from the request, after the
// driver's own checks (length, NUL, UTF-8).
func (b *builder) newName(name, field string) (string, error) {
	if _, err := b.d.QuoteIdentifier(name); err != nil {
		return "", bad("invalid_name", field, "%s: %v", field, err)
	}
	return b.pend(driver.QuoteIdent, name), nil
}

// qualifiedNew returns the qualified name of a new table in the target schema.
func (b *builder) qualifiedNew(name, field string) (string, error) {
	q, err := b.newName(name, field)
	if err != nil {
		return "", err
	}
	if b.engine == driver.MariaDB {
		db, err := b.quote(b.target.Database, "database")
		return db + "." + q, err
	}
	schema, err := b.quote(b.target.Schema, "schema")
	return schema + "." + q, err
}

// placeholderPattern matches one placeholder.
var placeholderPattern = regexp.MustCompile("\x00[0-9]+\x00")

// checkPlaceholders makes sure that NUL appears in the statements only as
// part of a placeholder for a pending value, so Fill cannot be confused by
// text from the server's structure.
func checkPlaceholders(res Result) error {
	for _, st := range res.Statements {
		for _, m := range placeholderPattern.FindAllString(st.SQL, -1) {
			n, err := strconv.Atoi(m[1 : len(m)-1])
			if err != nil || n >= len(res.Pending) {
				return errors.New("broken placeholder")
			}
		}
		if strings.ContainsRune(placeholderPattern.ReplaceAllString(st.SQL, ""), 0) {
			return bad("invalid_value", "", "a name or value from the server contains a NUL character")
		}
	}
	return nil
}

// Fill puts the server's text for the pending values into the statements.
func Fill(res Result, values []string) (Result, error) {
	if len(values) != len(res.Pending) {
		return res, errors.New("the server returned the wrong number of values")
	}
	out := make([]sqlgen.Statement, len(res.Statements))
	for i, st := range res.Statements {
		var sb strings.Builder
		rest := st.SQL
		for {
			start := strings.IndexByte(rest, 0)
			if start < 0 {
				sb.WriteString(rest)
				break
			}
			end := strings.IndexByte(rest[start+1:], 0)
			if end < 0 {
				return res, errors.New("broken placeholder")
			}
			n, err := strconv.Atoi(rest[start+1 : start+1+end])
			if err != nil || n < 0 || n >= len(values) {
				return res, errors.New("broken placeholder")
			}
			sb.WriteString(rest[:start])
			sb.WriteString(values[n])
			rest = rest[start+1+end+1:]
		}
		out[i] = sqlgen.Statement{SQL: sb.String(), Params: st.Params}
	}
	res.Statements, res.Pending = out, nil
	return res, nil
}

// add appends a statement. DDL has no parameters; the list is empty, not
// nil, so clients always get an array.
func (b *builder) add(sql string) { b.out = append(b.out, sqlgen.Statement{SQL: sql, Params: []any{}}) }

func (b *builder) quote(name, field string) (string, error) {
	q, err := b.d.QuoteIdentifier(name)
	if err != nil {
		return "", bad("invalid_name", field, "%s: %v", field, err)
	}
	return q, nil
}

func (b *builder) quoteAll(names []string, field string) (string, error) {
	parts := make([]string, len(names))
	for i, n := range names {
		q, err := b.quote(n, field)
		if err != nil {
			return "", err
		}
		parts[i] = q
	}
	return strings.Join(parts, ", "), nil
}

// literal returns the placeholder for a string literal.
func (b *builder) literal(s, field string) (string, error) {
	if strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
		return "", bad("invalid_value", field, "%s contains a NUL character or invalid UTF-8", field)
	}
	return b.pend(driver.QuoteLiteral, s), nil
}

// column returns the existing column with this name.
func (b *builder) column(name string) (driver.Column, error) {
	for _, c := range b.current.Columns {
		if c.Name == name {
			return c, nil
		}
	}
	return driver.Column{}, bad("unknown_column", "column", "column %q does not exist", name)
}

// existing maps names to the server's spelling and checks that they exist.
func (b *builder) existing(names []string) ([]string, error) {
	if len(names) == 0 || len(names) > 32 {
		return nil, bad("invalid_columns", "columns", "choose 1 to 32 columns")
	}
	out := make([]string, len(names))
	seen := map[string]bool{}
	for i, n := range names {
		c, err := b.column(n)
		if err != nil {
			return nil, err
		}
		if seen[c.Name] {
			return nil, bad("invalid_columns", "columns", "column %q is listed twice", n)
		}
		seen[c.Name] = true
		out[i] = c.Name
	}
	return out, nil
}

// ValidType reports whether t looks like a type name with an optional size,
// such as varchar(100). The server checks it again (QuoteValues).
func ValidType(t string) bool {
	return len(t) <= maxTypeLen && typePattern.MatchString(t)
}

// typeSQL returns the type for a statement: the server's own text when the
// type did not change, otherwise a placeholder for the server to write.
func (b *builder) typeSQL(t, current string) (string, error) {
	if t == current && current != "" {
		return current, nil
	}
	// serial is no type but a shorthand of CREATE TABLE; the designer has
	// the identity option for it.
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "serial", "bigserial", "smallserial", "serial2", "serial4", "serial8":
		return "", bad("use_identity", "type", "%q is a shorthand, not a type; choose an integer type and switch on automatic numbering", t)
	}
	if !ValidType(t) {
		return "", bad("invalid_type", "type", "type %q is not allowed; use a type name with an optional size, such as varchar(100)", t)
	}
	return b.pend(driver.QuoteType, t), nil
}

func (b *builder) defaultSQL(def Default) (string, error) {
	switch def.Kind {
	case DefaultNull:
		return "NULL", nil
	case DefaultValue:
		// Numbers too: '12.5' becomes a number where the column needs one.
		return b.literal(def.Value, "default")
	case DefaultExpression:
		e := strings.ToUpper(strings.TrimSpace(def.Value))
		if expr, ok := defaultExpressions[e]; ok {
			return expr, nil
		}
		if expr, ok := engineExpressions[b.engine][e]; ok {
			return expr, nil
		}
		return "", bad("invalid_default", "default", "default expression %q is not one of the supported ones", def.Value)
	}
	return "", bad("invalid_default", "default", "unknown default kind %q", def.Kind)
}

// checkSQL builds the condition of a CHECK constraint from its parts.
func (b *builder) checkSQL(conds []CheckCondition) (string, error) {
	if len(conds) == 0 || len(conds) > maxConditions {
		return "", bad("invalid_check", "conditions", "a check needs 1 to %d conditions", maxConditions)
	}
	parts := make([]string, len(conds))
	for i, c := range conds {
		col, err := b.column(c.Column)
		if err != nil {
			return "", err
		}
		q, err := b.quote(col.Name, "column")
		if err != nil {
			return "", err
		}
		op, ok := checkOps[c.Op]
		if !ok {
			return "", bad("invalid_check", "op", "unknown operator %q", c.Op)
		}
		if c.Op == "not_null" {
			parts[i] = q + " " + op
			continue
		}
		lit, err := b.literal(c.Value, "value")
		if err != nil {
			return "", err
		}
		parts[i] = q + " " + op + " " + lit
	}
	return strings.Join(parts, " AND "), nil
}

// generatedName builds a constraint or index name from the table and
// columns, cut to fit both engines (63 bytes).
func generatedName(table string, cols []string, suffix string) string {
	name := table
	if len(cols) > 0 {
		name += "_" + strings.Join(cols, "_")
	}
	max := 63 - len(suffix) - 1
	for len(name) > max {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name + "_" + suffix
}

// objectName returns the quoted name of a new constraint or index: the
// given one, or one generated from the server's table and column names.
func (b *builder) objectName(given string, cols []string, suffix string) (string, error) {
	if strings.TrimSpace(given) != "" {
		return b.newName(given, "name")
	}
	return b.quote(generatedName(b.target.Name, cols, suffix), "name")
}

// Build turns a change into statements. current is nil when a table is created.
func Build(d driver.Driver, target driver.TableName, current *driver.Structure, ch Change) (Result, error) {
	b := &builder{d: d, engine: d.Engine(), target: target, current: current}
	if (ch.Create == nil) == (len(ch.Actions) == 0) {
		return Result{}, bad("invalid_change", "change", "send either a new table or actions")
	}
	if ch.Create != nil {
		return b.create(ch.Create)
	}
	if current == nil {
		return Result{}, bad("invalid_change", "table", "the table does not exist")
	}
	if len(ch.Actions) > maxActions {
		return Result{}, bad("invalid_change", "actions", "send at most %d actions", maxActions)
	}
	var err error
	if b.table, err = d.QualifiedName(target.Database, target.Schema, target.Name); err != nil {
		return Result{}, bad("invalid_name", "table", "%v", err)
	}
	res := Result{Table: target.Name}
	for i, a := range ch.Actions {
		if (a.Kind == DropTable || a.Kind == RenameTable) && len(ch.Actions) > 1 {
			return Result{}, bad("invalid_change", "actions", "%s must be the only action", a.Kind)
		}
		destructive, err := b.action(a, &res)
		if err != nil {
			var e *Error
			if errors.As(err, &e) {
				e.Msg = fmt.Sprintf("action %d: %s", i+1, e.Msg)
			}
			return Result{}, err
		}
		res.Destructive = res.Destructive || destructive
	}
	if len(b.out) == 0 {
		return Result{}, bad("nothing_to_change", "actions", "nothing would change")
	}
	res.Statements, res.Pending = b.out, b.pending
	return res, checkPlaceholders(res)
}

// columnDefinition returns the definition of a new column.
func (b *builder) columnDefinition(c ColumnSpec) (string, error) {
	q, err := b.newName(c.Name, "name")
	if err != nil {
		return "", err
	}
	typ, err := b.typeSQL(c.Type, "")
	if err != nil {
		return "", err
	}
	if len(c.Comment) > maxCommentLen {
		return "", bad("invalid_comment", "comment", "a comment has at most %d characters", maxCommentLen)
	}
	def := []string{q, typ}
	if c.Identity && b.engine == driver.Postgres {
		def = append(def, "GENERATED BY DEFAULT AS IDENTITY")
	}
	if !c.Nullable || c.Identity {
		def = append(def, "NOT NULL")
	} else if b.engine == driver.MariaDB {
		def = append(def, "NULL")
	}
	switch c.Default.Kind {
	case "", DefaultNone, DefaultKeep:
	default:
		if c.Identity {
			return "", bad("invalid_default", "default", "an identity column has no default")
		}
		s, err := b.defaultSQL(c.Default)
		if err != nil {
			return "", err
		}
		def = append(def, "DEFAULT "+s)
	}
	if b.engine == driver.MariaDB {
		if c.Identity {
			def = append(def, "AUTO_INCREMENT")
		}
		if c.Comment != "" {
			lit, err := b.literal(c.Comment, "comment")
			if err != nil {
				return "", err
			}
			def = append(def, "COMMENT "+lit)
		}
	}
	return strings.Join(def, " "), nil
}

// commentOnColumn sets the comment of a column given by its quoted name.
func (b *builder) commentOnColumn(q, comment string) error {
	if b.engine != driver.Postgres {
		return nil
	}
	var err error
	value := "NULL"
	if comment != "" {
		if value, err = b.literal(comment, "comment"); err != nil {
			return err
		}
	}
	b.add("COMMENT ON COLUMN " + b.table + "." + q + " IS " + value)
	return nil
}

func (b *builder) create(ct *CreateTable) (Result, error) {
	if len(ct.Columns) == 0 || len(ct.Columns) > maxColumns {
		return Result{}, bad("invalid_columns", "columns", "a table needs 1 to %d columns", maxColumns)
	}
	var err error
	if b.table, err = b.qualifiedNew(ct.Name, "name"); err != nil {
		return Result{}, err
	}
	names := map[string]bool{}
	defs := make([]string, 0, len(ct.Columns)+1)
	for _, c := range ct.Columns {
		if names[c.Name] {
			return Result{}, bad("duplicate_column", "columns", "column %q is listed twice", c.Name)
		}
		names[c.Name] = true
		def, err := b.columnDefinition(c)
		if err != nil {
			return Result{}, err
		}
		defs = append(defs, "  "+def)
	}
	if len(ct.PrimaryKey) > 0 {
		for _, n := range ct.PrimaryKey {
			if !names[n] {
				return Result{}, bad("unknown_column", "primary_key", "primary key column %q is not in the table", n)
			}
		}
		cols := make([]string, len(ct.PrimaryKey))
		for i, n := range ct.PrimaryKey {
			if cols[i], err = b.newName(n, "primary_key"); err != nil {
				return Result{}, err
			}
		}
		defs = append(defs, "  PRIMARY KEY ("+strings.Join(cols, ", ")+")")
	}
	if b.engine == driver.MariaDB {
		for _, c := range ct.Columns {
			if c.Identity && (len(ct.PrimaryKey) == 0 || ct.PrimaryKey[0] != c.Name) {
				return Result{}, bad("identity_needs_key", "columns", "on MariaDB, AUTO_INCREMENT column %q must come first in the primary key", c.Name)
			}
		}
	}
	stmt := "CREATE TABLE " + b.table + " (\n" + strings.Join(defs, ",\n") + "\n)"
	if len(ct.Comment) > maxCommentLen {
		return Result{}, bad("invalid_comment", "comment", "a comment has at most %d characters", maxCommentLen)
	}
	if ct.Engine != "" {
		if b.engine != driver.MariaDB {
			return Result{}, bad("invalid_engine", "engine", "only MariaDB tables have a storage engine")
		}
		stmt += " ENGINE = " + b.pend(driver.QuoteIdent, ct.Engine)
	}
	if ct.Comment != "" && b.engine == driver.MariaDB {
		lit, err := b.literal(ct.Comment, "comment")
		if err != nil {
			return Result{}, err
		}
		stmt += " COMMENT = " + lit
	}
	b.add(stmt)
	if b.engine == driver.Postgres {
		if ct.Comment != "" {
			lit, err := b.literal(ct.Comment, "comment")
			if err != nil {
				return Result{}, err
			}
			b.add("COMMENT ON TABLE " + b.table + " IS " + lit)
		}
		for _, c := range ct.Columns {
			if c.Comment != "" {
				q, err := b.newName(c.Name, "name")
				if err != nil {
					return Result{}, err
				}
				if err := b.commentOnColumn(q, c.Comment); err != nil {
					return Result{}, err
				}
			}
		}
	}
	res := Result{Statements: b.out, Pending: b.pending, Table: ct.Name}
	return res, checkPlaceholders(res)
}

func (b *builder) action(a Action, res *Result) (destructive bool, err error) {
	switch a.Kind {
	case AddColumn:
		if a.Column == nil {
			return false, bad("invalid_change", "column", "add_column needs a column")
		}
		if _, err := b.column(a.Column.Name); err == nil {
			return false, bad("duplicate_column", "name", "column %q exists already", a.Column.Name)
		}
		def, err := b.columnDefinition(*a.Column)
		if err != nil {
			return false, err
		}
		b.add("ALTER TABLE " + b.table + " ADD COLUMN " + def)
		if a.Column.Comment != "" {
			q, err := b.newName(a.Column.Name, "name")
			if err != nil {
				return false, err
			}
			return false, b.commentOnColumn(q, a.Column.Comment)
		}
		return false, nil
	case DropColumn:
		c, err := b.column(a.Name)
		if err != nil {
			return false, err
		}
		q, _ := b.quote(c.Name, "name")
		b.add("ALTER TABLE " + b.table + " DROP COLUMN " + q)
		return true, nil
	case AlterColumn:
		return false, b.alterColumn(a)
	case SetPrimaryKey:
		return false, b.setPrimaryKey(a)
	case DropPrimaryKey:
		if b.current.PrimaryKey == nil {
			return false, bad("invalid_change", "primary_key", "the table has no primary key")
		}
		if b.engine == driver.MariaDB {
			b.add("ALTER TABLE " + b.table + " DROP PRIMARY KEY")
			return false, nil
		}
		q, _ := b.quote(b.current.PrimaryKey.Name, "name")
		b.add("ALTER TABLE " + b.table + " DROP CONSTRAINT " + q)
		return false, nil
	case AddForeignKey:
		return false, b.addForeignKey(a)
	case AddUnique:
		cols, err := b.existing(a.Columns)
		if err != nil {
			return false, err
		}
		name, err := b.objectName(a.Name, cols, "key")
		if err != nil {
			return false, err
		}
		list, _ := b.quoteAll(cols, "columns")
		b.add("ALTER TABLE " + b.table + " ADD CONSTRAINT " + name + " UNIQUE (" + list + ")")
		return false, nil
	case AddCheck:
		cond, err := b.checkSQL(a.Conditions)
		if err != nil {
			return false, err
		}
		name, err := b.objectName(a.Name, nil, "check")
		if err != nil {
			return false, err
		}
		b.add("ALTER TABLE " + b.table + " ADD CONSTRAINT " + name + " CHECK (" + cond + ")")
		return false, nil
	case DropConstraint:
		return false, b.dropConstraint(a.Name)
	case CreateIndex:
		cols, err := b.existing(a.Columns)
		if err != nil {
			return false, err
		}
		suffix := "idx"
		if a.Unique {
			suffix = "key"
		}
		name, err := b.objectName(a.Name, cols, suffix)
		if err != nil {
			return false, err
		}
		list, _ := b.quoteAll(cols, "columns")
		kind := "INDEX"
		if a.Unique {
			kind = "UNIQUE INDEX"
		}
		b.add("CREATE " + kind + " " + name + " ON " + b.table + " (" + list + ")")
		return false, nil
	case DropIndex:
		for _, x := range b.current.Indexes {
			if x.Name != a.Name {
				continue
			}
			if x.Constraint {
				return false, bad("index_of_constraint", "name", "index %q belongs to a constraint; drop the constraint instead", x.Name)
			}
			q, _ := b.quote(x.Name, "name")
			if b.engine == driver.MariaDB {
				b.add("DROP INDEX " + q + " ON " + b.table)
			} else {
				schema, _ := b.quote(b.target.Schema, "schema")
				b.add("DROP INDEX " + schema + "." + q)
			}
			return false, nil
		}
		return false, bad("unknown_index", "name", "index %q does not exist", a.Name)
	case RenameTable:
		if a.NewName == b.target.Name {
			return false, nil
		}
		if b.engine == driver.MariaDB {
			to, err := b.qualifiedNew(a.NewName, "new_name")
			if err != nil {
				return false, err
			}
			b.add("RENAME TABLE " + b.table + " TO " + to)
		} else {
			q, err := b.newName(a.NewName, "new_name")
			if err != nil {
				return false, err
			}
			b.add("ALTER TABLE " + b.table + " RENAME TO " + q)
		}
		res.Table = a.NewName
		return false, nil
	case SetComment:
		if len(a.Comment) > maxCommentLen {
			return false, bad("invalid_comment", "comment", "a comment has at most %d characters", maxCommentLen)
		}
		if a.Comment == b.current.Comment {
			return false, nil
		}
		value := "NULL"
		if a.Comment != "" || b.engine == driver.MariaDB {
			if value, err = b.literal(a.Comment, "comment"); err != nil {
				return false, err
			}
		}
		if b.engine == driver.MariaDB {
			b.add("ALTER TABLE " + b.table + " COMMENT = " + value)
		} else {
			b.add("COMMENT ON TABLE " + b.table + " IS " + value)
		}
		return false, nil
	case SetEngine:
		if b.engine != driver.MariaDB {
			return false, bad("invalid_engine", "engine", "only MariaDB tables have a storage engine")
		}
		if a.Engine == "" {
			return false, bad("invalid_engine", "engine", "choose a storage engine")
		}
		if strings.EqualFold(a.Engine, b.current.Engine) {
			return false, nil
		}
		// The rows are copied into the new engine, and some engines keep
		// them only in memory or not at all (BLACKHOLE).
		b.add("ALTER TABLE " + b.table + " ENGINE = " + b.pend(driver.QuoteIdent, a.Engine))
		return true, nil
	case DropTable:
		b.add("DROP TABLE " + b.table)
		res.Table = ""
		return true, nil
	}
	return false, bad("invalid_change", "kind", "unknown action %q", a.Kind)
}

func (b *builder) alterColumn(a Action) error {
	cur, err := b.column(a.Name)
	if err != nil {
		return err
	}
	if a.Column == nil {
		return bad("invalid_change", "column", "alter_column needs the new column")
	}
	spec := *a.Column
	if len(spec.Comment) > maxCommentLen {
		return bad("invalid_comment", "comment", "a comment has at most %d characters", maxCommentLen)
	}
	if spec.Default.Kind == "" {
		spec.Default.Kind = DefaultKeep
	}
	// q is the column's quoted name from here on: the server's, or the new one.
	q, err := b.quote(cur.Name, "name")
	if err != nil {
		return err
	}
	if spec.Name != cur.Name {
		if _, err := b.column(spec.Name); err == nil {
			return bad("duplicate_column", "name", "column %q exists already", spec.Name)
		}
		to, err := b.newName(spec.Name, "name")
		if err != nil {
			return err
		}
		b.add("ALTER TABLE " + b.table + " RENAME COLUMN " + q + " TO " + to)
		q = to
	}
	typeChanged := spec.Type != cur.Type
	nullChanged := spec.Nullable != cur.Nullable
	defaultChanged := spec.Default.Kind != DefaultKeep
	commentChanged := spec.Comment != cur.Comment
	if cur.Computed && (typeChanged || nullChanged || defaultChanged) {
		return bad("column_not_editable", "column", "column %q is computed by the server; only its name and comment can change", cur.Name)
	}
	if cur.Identity && defaultChanged {
		return bad("invalid_default", "default", "an identity column has no default")
	}
	typ, err := b.typeSQL(spec.Type, cur.Type)
	if err != nil {
		return err
	}
	if b.engine == driver.MariaDB {
		if typeChanged || nullChanged || defaultChanged || commentChanged {
			return b.modifyMariaDB(q, typ, cur, spec)
		}
		return nil
	}
	alter := "ALTER TABLE " + b.table + " ALTER COLUMN " + q
	if typeChanged {
		b.add(alter + " TYPE " + typ + " USING " + q + "::" + typ)
	}
	if nullChanged {
		if spec.Nullable {
			b.add(alter + " DROP NOT NULL")
		} else {
			b.add(alter + " SET NOT NULL")
		}
	}
	switch spec.Default.Kind {
	case DefaultKeep:
	case DefaultNone:
		if cur.HasDefault {
			b.add(alter + " DROP DEFAULT")
		}
	default:
		s, err := b.defaultSQL(spec.Default)
		if err != nil {
			return err
		}
		b.add(alter + " SET DEFAULT " + s)
	}
	if commentChanged {
		return b.commentOnColumn(q, spec.Comment)
	}
	return nil
}

// modifyMariaDB restates the whole column, because MODIFY COLUMN replaces
// it: collation, AUTO_INCREMENT and ON UPDATE are kept from the server.
// typ is the type from typeSQL; spec.Type is never read here.
func (b *builder) modifyMariaDB(q, typ string, cur driver.Column, spec ColumnSpec) error {
	def := []string{q, typ}
	if typ == cur.Type && cur.Collation != "" {
		if !collationPattern.MatchString(cur.Collation) {
			return bad("invalid_type", "type", "unexpected collation %q", cur.Collation)
		}
		def = append(def, "COLLATE "+cur.Collation)
	}
	if spec.Nullable {
		def = append(def, "NULL")
	} else {
		def = append(def, "NOT NULL")
	}
	switch spec.Default.Kind {
	case DefaultKeep:
		// The server's own text of the current default, for example 'abc'
		// or current_timestamp(); it is valid SQL as the server wrote it.
		if cur.HasDefault && !cur.Identity && cur.Default != "" {
			def = append(def, "DEFAULT "+cur.Default)
		}
	case DefaultNone:
	default:
		s, err := b.defaultSQL(spec.Default)
		if err != nil {
			return err
		}
		def = append(def, "DEFAULT "+s)
	}
	if cur.OnUpdate != "" {
		if !onUpdatePattern.MatchString(cur.OnUpdate) {
			return bad("column_not_editable", "column", "column %q has an ON UPDATE clause that cannot be kept", cur.Name)
		}
		def = append(def, "ON UPDATE "+cur.OnUpdate)
	}
	if cur.Identity {
		def = append(def, "AUTO_INCREMENT")
	}
	if spec.Comment != "" {
		lit, err := b.literal(spec.Comment, "comment")
		if err != nil {
			return err
		}
		def = append(def, "COMMENT "+lit)
	}
	b.add("ALTER TABLE " + b.table + " MODIFY COLUMN " + strings.Join(def, " "))
	return nil
}

func (b *builder) setPrimaryKey(a Action) error {
	cols, err := b.existing(a.Columns)
	if err != nil {
		return err
	}
	list, _ := b.quoteAll(cols, "columns")
	if b.engine == driver.MariaDB {
		stmt := "ALTER TABLE " + b.table + " "
		if b.current.PrimaryKey != nil {
			stmt += "DROP PRIMARY KEY, "
		}
		b.add(stmt + "ADD PRIMARY KEY (" + list + ")")
		return nil
	}
	if b.current.PrimaryKey != nil {
		old, _ := b.quote(b.current.PrimaryKey.Name, "name")
		b.add("ALTER TABLE " + b.table + " DROP CONSTRAINT " + old)
	}
	name, err := b.objectName(a.Name, nil, "pkey")
	if err != nil {
		return err
	}
	b.add("ALTER TABLE " + b.table + " ADD CONSTRAINT " + name + " PRIMARY KEY (" + list + ")")
	return nil
}

func (b *builder) addForeignKey(a Action) error {
	fk := a.ForeignKey
	if fk == nil {
		return bad("invalid_change", "foreign_key", "add_foreign_key needs a foreign key")
	}
	cols, err := b.existing(fk.Columns)
	if err != nil {
		return err
	}
	if len(fk.RefColumns) != len(cols) {
		return bad("invalid_columns", "ref_columns", "choose as many referenced columns as columns")
	}
	// The API resolved the referenced names on the server; they are quoted
	// there as well.
	refSchema, err := b.newName(fk.RefSchema, "ref_schema")
	if err != nil {
		return err
	}
	refTable, err := b.newName(fk.RefTable, "ref_table")
	if err != nil {
		return err
	}
	ref := refSchema + "." + refTable
	quotedRefs := make([]string, len(fk.RefColumns))
	for i, c := range fk.RefColumns {
		if quotedRefs[i], err = b.newName(c, "ref_columns"); err != nil {
			return err
		}
	}
	refCols := strings.Join(quotedRefs, ", ")
	onUpdate, ok1 := refActions[orDefault(fk.OnUpdate, driver.RefNoAction)]
	onDelete, ok2 := refActions[orDefault(fk.OnDelete, driver.RefNoAction)]
	if !ok1 || !ok2 {
		return bad("invalid_change", "on_delete", "unknown referential action")
	}
	name, err := b.objectName(fk.Name, cols, "fkey")
	if err != nil {
		return err
	}
	list, _ := b.quoteAll(cols, "columns")
	b.add("ALTER TABLE " + b.table + " ADD CONSTRAINT " + name + " FOREIGN KEY (" + list + ") REFERENCES " + ref +
		" (" + refCols + ") ON UPDATE " + onUpdate + " ON DELETE " + onDelete)
	return nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func (b *builder) dropConstraint(requested string) error {
	// The name used in the statement is the server's, not the request's.
	kind, name := "", ""
	if pk := b.current.PrimaryKey; pk != nil && pk.Name == requested {
		kind, name = "p", pk.Name
	}
	for _, u := range b.current.Uniques {
		if u.Name == requested {
			kind, name = "u", u.Name
		}
	}
	for _, f := range b.current.ForeignKeys {
		if f.Name == requested {
			kind, name = "f", f.Name
		}
	}
	for _, c := range b.current.Checks {
		if c.Name == requested {
			kind, name = "c", c.Name
		}
	}
	if kind == "" {
		return bad("unknown_constraint", "name", "constraint %q does not exist", requested)
	}
	q, err := b.quote(name, "name")
	if err != nil {
		return err
	}
	if b.engine == driver.MariaDB {
		switch kind {
		case "p":
			b.add("ALTER TABLE " + b.table + " DROP PRIMARY KEY")
		case "u":
			b.add("ALTER TABLE " + b.table + " DROP INDEX " + q)
		case "f":
			b.add("ALTER TABLE " + b.table + " DROP FOREIGN KEY " + q)
		default:
			b.add("ALTER TABLE " + b.table + " DROP CONSTRAINT " + q)
		}
		return nil
	}
	b.add("ALTER TABLE " + b.table + " DROP CONSTRAINT " + q)
	return nil
}
