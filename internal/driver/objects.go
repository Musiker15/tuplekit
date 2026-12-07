// SPDX-License-Identifier: AGPL-3.0-only

package driver

import (
	"context"
	"database/sql"
)

// Kinds of schema objects besides tables and views.
const (
	KindFunction  = "function"
	KindProcedure = "procedure"
	KindTrigger   = "trigger"
	KindSequence  = "sequence"
	KindType      = "type"   // PostgreSQL
	KindDomain    = "domain" // PostgreSQL
	KindEvent     = "event"  // MariaDB
	// KindView is a view; views are listed with the tables, but their
	// definition is read and written like that of the other objects.
	KindView = "view"
	// KindMaterializedView is a PostgreSQL materialized view, listed with
	// the tables like a view.
	KindMaterializedView = ObjectMaterializedView
)

// SchemaObject is an object in a schema (PostgreSQL) or database (MariaDB)
// other than a table or view.
type SchemaObject struct {
	Kind   string `json:"kind"`
	Schema string `json:"schema"`
	Name   string `json:"name"`
	// Signature tells overloaded PostgreSQL functions and procedures apart:
	// their argument types as the server writes them.
	Signature string `json:"signature"`
	// Table is the table a trigger belongs to.
	Table string `json:"table,omitempty"`
	// Detail is a short note: return type, trigger timing, type kind,
	// event status.
	Detail  string `json:"detail"`
	Comment string `json:"comment"`
}

// Property is one detail of an object, such as its language or owner.
// The interface translates the key.
type Property struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ObjectDefinition is an object with its details and the statement that
// creates it, as the server writes it; empty when the account may not read
// it.
type ObjectDefinition struct {
	Object     SchemaObject `json:"object"`
	Properties []Property   `json:"properties"`
	Definition string       `json:"definition"`
}

// MaxSchemaObjects limits how many objects of a schema are listed.
const MaxSchemaObjects = 5000

// SchemaObjectReader reads functions, procedures, triggers, sequences and
// the other objects of a schema.
type SchemaObjectReader interface {
	// SchemaObjects lists them; for PostgreSQL, db must be connected to
	// database. A non-empty query keeps only names that contain it, ignoring
	// case.
	SchemaObjects(ctx context.Context, db *sql.DB, database, schema, query string) ([]SchemaObject, error)
	// ObjectDefinition looks up one object by its exact kind, name and
	// signature (PostgreSQL functions and procedures; for a PostgreSQL
	// trigger, the table) and returns it as the server stores it; found is
	// false when it does not exist.
	ObjectDefinition(ctx context.Context, db *sql.DB, database, schema, kind, name, signature string) (def ObjectDefinition, found bool, err error)
}

// Reasons why the form of the definition editor cannot change an object;
// the SQL editor can.
const (
	FormSQLBody    = "sql_body"       // a function body in standard SQL (BEGIN ATOMIC)
	FormLanguage   = "language"       // C or internal: the body is no source text
	FormTransform  = "transform"      // TRANSFORM FOR TYPE
	FormWhen       = "when"           // a trigger with a WHEN condition
	FormConstraint = "constraint"     // a constraint trigger
	FormTransition = "transition"     // a trigger with transition tables (REFERENCING)
	FormSettings   = "settings"       // a SET value the form cannot read back as a list
	FormUsage      = "language_usage" // the connection's account may not use the language
	FormArguments  = "arguments"      // a trigger argument with a line break
)

// Querier is a pool or a single connection.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Setting is a SET clause of a function: the setting and its value, a list
// of values for settings that take a list of names (search_path). The
// statement writes each value as a string literal.
type Setting struct {
	Name   string
	Values []string
}

// QualifiedName is an object in a schema.
type QualifiedName struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
}

// RoutineSource is a PostgreSQL function or procedure as the form of the
// definition editor shows it. All of it comes from the server's catalog.
type RoutineSource struct {
	// Arguments and Result are the server's own text; the form keeps them.
	Arguments  string `json:"arguments"`
	Result     string `json:"result"` // empty for a procedure
	Language   string `json:"language"`
	Volatility string `json:"volatility"` // functions: volatile, stable or immutable
	Strict     bool   `json:"strict"`
	Security   string `json:"security"` // invoker or definer
	Parallel   string `json:"parallel"` // functions: unsafe, restricted or safe
	Body       string `json:"body"`
	// Kept holds the clauses the form does not show (COST, ROWS, LEAKPROOF,
	// SUPPORT, WINDOW), written by the server, and Settings its SET clauses.
	// CREATE OR REPLACE would reset them otherwise.
	Kept     string    `json:"-"`
	Settings []Setting `json:"-"`
	// Unsupported is why the form cannot change it (Form*); empty if it can.
	Unsupported string `json:"unsupported"`
}

// TriggerSource is a PostgreSQL trigger as the form of the definition
// editor shows it, read from the server's catalog.
type TriggerSource struct {
	Table     string        `json:"table"`
	Timing    string        `json:"timing"` // before, after or instead_of
	Events    []string      `json:"events"` // insert, update, delete, truncate
	Columns   []string      `json:"columns"`
	Level     string        `json:"level"` // row or statement
	Function  QualifiedName `json:"function"`
	Arguments []string      `json:"arguments"`
	// Enabled is pg_trigger.tgenabled (O, D, R or A). CREATE OR REPLACE
	// enables the trigger again, so a change restores it.
	Enabled     string `json:"-"`
	Unsupported string `json:"unsupported"`
}

// DefinitionFormReader reads what the forms of the definition editor need.
// Only PostgreSQL has them: the body of a PostgreSQL function is a string,
// which the server can quote as a value; MariaDB's bodies are SQL.
type DefinitionFormReader interface {
	// RoutineSource looks up a function or procedure by name and signature.
	// The server writes types relative to the search path of q, so a
	// change reads it on the connection that runs the statement.
	RoutineSource(ctx context.Context, q Querier, schema, kind, name, signature string) (src RoutineSource, found bool, err error)
	// TriggerSource looks up a trigger by its table and name.
	TriggerSource(ctx context.Context, q Querier, schema, table, name string) (src TriggerSource, found bool, err error)
	// Languages lists the languages a function can be written in.
	Languages(ctx context.Context, db *sql.DB) ([]string, error)
	// TriggerFunctions lists the functions a trigger can run: they return
	// trigger, take no arguments and the account may execute them.
	TriggerFunctions(ctx context.Context, db *sql.DB) ([]QualifiedName, error)
}
