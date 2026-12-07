// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import (
	"slices"
	"strings"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// The forms of the definition editor write PostgreSQL functions, procedures
// and triggers. Names and types are quoted by the server and the body is a
// string literal, so every part of the statement is built here (ADR 0007).

// Limits of a definition.
const (
	MaxBodyBytes = 256 << 10
	maxArguments = 100 // PostgreSQL's limit for function arguments
)

// Argument is one argument of a new function or procedure.
type Argument struct {
	Mode string `json:"mode"` // in, out, inout or variadic
	Name string `json:"name"` // may be empty
	Type string `json:"type"`
	// Default is a value; the server converts it to the type.
	Default *string `json:"default"`
}

// Returns is what a new function returns: a type, a set of a type,
// trigger or void. An empty kind leaves RETURNS out, so the server takes it
// from the OUT arguments.
type Returns struct {
	Kind string `json:"kind"` // type, setof, trigger, void or empty
	Type string `json:"type"`
}

// Routine is a function or procedure from the form. Name, Arguments and
// Returns are only read for a new one: a change keeps the server's own.
type Routine struct {
	Name       string     `json:"name"`
	Arguments  []Argument `json:"arguments"`
	Returns    Returns    `json:"returns"`
	Language   string     `json:"language"`
	Volatility string     `json:"volatility"` // functions only
	Strict     bool       `json:"strict"`     // functions only
	Security   string     `json:"security"`
	Parallel   string     `json:"parallel"` // functions only
	Body       string     `json:"body"`
}

// Trigger is a trigger from the form. Name and Table are only read for a new
// one.
type Trigger struct {
	Name      string               `json:"name"`
	Table     string               `json:"table"`
	Timing    string               `json:"timing"`
	Events    []string             `json:"events"`
	Columns   []string             `json:"columns"` // UPDATE OF
	Level     string               `json:"level"`
	Function  driver.QualifiedName `json:"function"`
	Arguments []string             `json:"arguments"`
}

var argModes = map[string]string{"in": "", "out": "OUT ", "inout": "INOUT ", "variadic": "VARIADIC "}

var volatilities = map[string]string{"volatile": "VOLATILE", "stable": "STABLE", "immutable": "IMMUTABLE"}

var securities = map[string]string{"invoker": "SECURITY INVOKER", "definer": "SECURITY DEFINER"}

var parallels = map[string]string{"unsafe": "PARALLEL UNSAFE", "restricted": "PARALLEL RESTRICTED", "safe": "PARALLEL SAFE"}

var timings = map[string]string{"before": "BEFORE", "after": "AFTER", "instead_of": "INSTEAD OF"}

var levels = map[string]string{"row": "FOR EACH ROW", "statement": "FOR EACH STATEMENT"}

// triggerEvents in the order they are written.
var triggerEvents = []string{"insert", "update", "delete", "truncate"}

// enableTrigger restores a trigger's state after CREATE OR REPLACE, keyed by
// pg_trigger.tgenabled; O (enabled) needs nothing.
var enableTrigger = map[string]string{"D": "DISABLE TRIGGER ", "R": "ENABLE REPLICA TRIGGER ", "A": "ENABLE ALWAYS TRIGGER "}

func postgresOnly(d driver.Driver) error {
	if d.Engine() != driver.Postgres {
		return bad("not_supported", "kind", "the form writes PostgreSQL functions, procedures and triggers only")
	}
	return nil
}

// WriteRoutine builds CREATE FUNCTION or CREATE PROCEDURE in schema.
// languages are the server's (driver.DefinitionFormReader.Languages). For a
// change, replaces and src come from the server: the statement keeps its
// name, arguments, result and the clauses the form does not show.
func WriteRoutine(d driver.Driver, schema, kind string, r Routine, replaces *driver.SchemaObject,
	src *driver.RoutineSource, languages []string) (Result, error) {
	if err := postgresOnly(d); err != nil {
		return Result{}, err
	}
	if kind != driver.KindFunction && kind != driver.KindProcedure {
		return Result{}, bad("invalid_kind", "kind", "the form writes functions and procedures")
	}
	function := kind == driver.KindFunction
	b := &builder{d: d, engine: d.Engine()}
	var head []string
	keyword := "CREATE FUNCTION "
	if !function {
		keyword = "CREATE PROCEDURE "
	}
	if replaces != nil {
		if src == nil || src.Unsupported != "" {
			return Result{}, bad("form_unsupported", "kind", "this object cannot be changed in the form; use the SQL editor")
		}
		name := b.pend(driver.QuoteIdent, replaces.Schema) + "." + b.pend(driver.QuoteIdent, replaces.Name)
		head = append(head, "CREATE OR REPLACE"+strings.TrimPrefix(keyword, "CREATE")+name+"("+src.Arguments+")")
		if function {
			head = append(head, "RETURNS "+src.Result)
		}
	} else {
		name, err := b.newName(r.Name, "name")
		if err != nil {
			return Result{}, err
		}
		args, err := b.arguments(r.Arguments)
		if err != nil {
			return Result{}, err
		}
		head = append(head, keyword+b.pend(driver.QuoteIdent, schema)+"."+name+"("+args+")")
		if function {
			ret, err := b.returns(r.Returns)
			if err != nil {
				return Result{}, err
			}
			if ret != "" {
				head = append(head, "RETURNS "+ret)
			}
		} else if r.Returns.Kind != "" {
			return Result{}, bad("invalid_returns", "returns", "a procedure returns nothing")
		}
	}
	i := slices.Index(languages, r.Language)
	if i < 0 {
		return Result{}, bad("invalid_language", "language", "language %q is not available on this server", r.Language)
	}
	// The server's spelling from the list, not the request.
	head = append(head, "LANGUAGE "+b.pend(driver.QuoteIdent, languages[i]))
	if function {
		v, ok := volatilities[r.Volatility]
		if !ok {
			return Result{}, bad("invalid_routine", "volatility", "choose volatile, stable or immutable")
		}
		p, ok := parallels[r.Parallel]
		if !ok {
			return Result{}, bad("invalid_routine", "parallel", "choose unsafe, restricted or safe")
		}
		head = append(head, v)
		if r.Strict {
			head = append(head, "STRICT")
		} else {
			head = append(head, "CALLED ON NULL INPUT")
		}
		head = append(head, p)
	} else if r.Volatility != "" || r.Parallel != "" || r.Strict {
		return Result{}, bad("invalid_routine", "volatility", "a procedure has no volatility, parallel safety or STRICT")
	}
	s, ok := securities[r.Security]
	if !ok {
		return Result{}, bad("invalid_routine", "security", "choose invoker or definer")
	}
	head = append(head, s)
	if replaces != nil {
		if src.Kept != "" {
			head = append(head, src.Kept)
		}
		for _, st := range src.Settings {
			set, err := b.setting(st)
			if err != nil {
				return Result{}, err
			}
			head = append(head, set)
		}
	}
	if len(r.Body) > MaxBodyBytes {
		return Result{}, bad("invalid_body", "body", "the body is longer than 256 KiB")
	}
	body, err := b.literal(r.Body, "body")
	if err != nil {
		return Result{}, err
	}
	head = append(head, "AS "+body)
	b.add(strings.Join(head, "\n"))
	res := Result{Statements: b.out, Pending: b.pending}
	return res, checkPlaceholders(res)
}

// setting writes a SET clause the function has: the name quoted and every
// value a string literal, both by the server. The text from the catalog
// is never written as it is.
func (b *builder) setting(st driver.Setting) (string, error) {
	if st.Name == "" {
		return "", bad("form_unsupported", "kind", "a setting of this function has no name; use the SQL editor")
	}
	values := st.Values
	if len(values) == 0 {
		values = []string{""}
	}
	parts := make([]string, len(values))
	for i, v := range values {
		lit, err := b.literal(v, "settings")
		if err != nil {
			return "", err
		}
		parts[i] = lit
	}
	return "SET " + b.pend(driver.QuoteIdent, st.Name) + " = " + strings.Join(parts, ", "), nil
}

// routineType is a type of an argument or result. The shorthands of CREATE
// TABLE such as serial are no types.
func (b *builder) routineType(t string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "serial", "bigserial", "smallserial", "serial2", "serial4", "serial8":
		return "", bad("invalid_type", "type", "%q is no type; use integer or bigint", t)
	}
	return b.typeSQL(t, "")
}

func (b *builder) arguments(args []Argument) (string, error) {
	if len(args) > maxArguments {
		return "", bad("invalid_arguments", "arguments", "a function takes at most %d arguments", maxArguments)
	}
	parts := make([]string, len(args))
	for i, a := range args {
		mode, ok := argModes[a.Mode]
		if !ok {
			return "", bad("invalid_arguments", "arguments", "argument %d: choose in, out, inout or variadic", i+1)
		}
		part := mode
		if a.Name != "" {
			n, err := b.newName(a.Name, "arguments")
			if err != nil {
				return "", err
			}
			part += n + " "
		}
		typ, err := b.routineType(a.Type)
		if err != nil {
			return "", err
		}
		part += typ
		if a.Default != nil {
			lit, err := b.literal(*a.Default, "arguments")
			if err != nil {
				return "", err
			}
			part += " DEFAULT " + lit
		}
		parts[i] = part
	}
	return strings.Join(parts, ", "), nil
}

func (b *builder) returns(r Returns) (string, error) {
	switch r.Kind {
	case "":
		return "", nil
	case "void":
		return "void", nil
	case "trigger":
		return "trigger", nil
	case "type":
		return b.routineType(r.Type)
	case "setof":
		t, err := b.routineType(r.Type)
		return "SETOF " + t, err
	}
	return "", bad("invalid_returns", "returns", "choose a type, a set of a type, trigger or void")
}

// WriteTrigger builds CREATE TRIGGER. table and columns are the server's
// (ResolveTable, Columns), and fn is one of the server's trigger functions:
// the caller looks them up by the names in tr. For a change, replaces and
// src come from the server; the statement keeps the name and table and
// restores whether the trigger is enabled.
func WriteTrigger(d driver.Driver, tr Trigger, table driver.TableName, columns []driver.Column,
	fn driver.QualifiedName, replaces *driver.SchemaObject, src *driver.TriggerSource) (Result, error) {
	if err := postgresOnly(d); err != nil {
		return Result{}, err
	}
	b := &builder{d: d, engine: d.Engine()}
	var name string
	keyword := "CREATE TRIGGER "
	if replaces != nil {
		if src == nil || src.Unsupported != "" {
			return Result{}, bad("form_unsupported", "kind", "this trigger cannot be changed in the form; use the SQL editor")
		}
		keyword = "CREATE OR REPLACE TRIGGER "
		name = b.pend(driver.QuoteIdent, replaces.Name)
	} else {
		var err error
		if name, err = b.newName(tr.Name, "name"); err != nil {
			return Result{}, err
		}
	}
	timing, ok := timings[tr.Timing]
	if !ok {
		return Result{}, bad("invalid_trigger", "timing", "choose before, after or instead of")
	}
	level, ok := levels[tr.Level]
	if !ok {
		return Result{}, bad("invalid_trigger", "level", "choose row or statement")
	}
	var events []string
	for _, e := range triggerEvents {
		if !slices.Contains(tr.Events, e) {
			continue
		}
		ev := strings.ToUpper(e)
		if e == "update" && len(tr.Columns) > 0 {
			cols, err := b.triggerColumns(tr.Columns, columns)
			if err != nil {
				return Result{}, err
			}
			ev += " OF " + cols
		}
		events = append(events, ev)
	}
	if len(events) == 0 || len(events) != len(tr.Events) {
		return Result{}, bad("invalid_trigger", "events", "choose insert, update, delete or truncate, each once")
	}
	if len(tr.Columns) > 0 && !slices.Contains(tr.Events, "update") {
		return Result{}, bad("invalid_trigger", "columns", "columns belong to the update event")
	}
	if len(tr.Arguments) > maxArguments {
		return Result{}, bad("invalid_trigger", "arguments", "a trigger passes at most %d arguments", maxArguments)
	}
	args := make([]string, len(tr.Arguments))
	for i, a := range tr.Arguments {
		lit, err := b.literal(a, "arguments")
		if err != nil {
			return Result{}, err
		}
		args[i] = lit
	}
	on := b.pend(driver.QuoteIdent, table.Schema) + "." + b.pend(driver.QuoteIdent, table.Name)
	b.add(keyword + name + "\n" + timing + " " + strings.Join(events, " OR ") + "\nON " + on + "\n" + level +
		"\nEXECUTE FUNCTION " + b.pend(driver.QuoteIdent, fn.Schema) + "." + b.pend(driver.QuoteIdent, fn.Name) +
		"(" + strings.Join(args, ", ") + ")")
	if replaces != nil {
		if kw, ok := enableTrigger[src.Enabled]; ok {
			b.add("ALTER TABLE " + on + " " + kw + name)
		}
	}
	res := Result{Statements: b.out, Pending: b.pending}
	return res, checkPlaceholders(res)
}

// triggerColumns writes the columns of UPDATE OF in the server's spelling.
func (b *builder) triggerColumns(names []string, columns []driver.Column) (string, error) {
	if len(names) > 32 {
		return "", bad("invalid_columns", "columns", "choose at most 32 columns")
	}
	parts := make([]string, len(names))
	for i, n := range names {
		j := slices.IndexFunc(columns, func(c driver.Column) bool { return c.Name == n })
		if j < 0 {
			return "", bad("unknown_column", "columns", "column %q does not exist", n)
		}
		if slices.Contains(names[:i], n) {
			return "", bad("invalid_columns", "columns", "column %q is listed twice", n)
		}
		parts[i] = b.pend(driver.QuoteIdent, columns[j].Name)
	}
	return strings.Join(parts, ", "), nil
}
