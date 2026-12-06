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
