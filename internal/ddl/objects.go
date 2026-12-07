// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import (
	"github.com/Musiker15/tuplekit/internal/driver"
)

// dropKeywords are the DROP statements per kind of schema object.
var dropKeywords = map[string]string{
	driver.KindFunction:  "DROP FUNCTION ",
	driver.KindProcedure: "DROP PROCEDURE ",
	driver.KindTrigger:   "DROP TRIGGER ",
	driver.KindSequence:  "DROP SEQUENCE ",
	driver.KindType:      "DROP TYPE ",
	driver.KindDomain:    "DROP DOMAIN ",
	driver.KindEvent:     "DROP EVENT ",
	driver.KindView:      "DROP VIEW ",
}

// DropObject builds the statement that drops a schema object. The object
// must come from the server (driver.SchemaObjectReader.ObjectDefinition):
// its names are quoted by the server, and the signature of a PostgreSQL
// function is the server's own text. Dependent objects are not dropped with
// it (no CASCADE); the server refuses instead.
func DropObject(d driver.Driver, database string, o driver.SchemaObject) (Result, error) {
	kw, ok := dropKeywords[o.Kind]
	if !ok {
		return Result{}, bad("invalid_kind", "kind", "unknown kind of object %q", o.Kind)
	}
	b := &builder{d: d, engine: d.Engine()}
	prefix := b.pend(driver.QuoteIdent, o.Schema) // PostgreSQL schema, MariaDB database
	if d.Engine() == driver.MariaDB {
		prefix = b.pend(driver.QuoteIdent, database)
	}
	name := prefix + "." + b.pend(driver.QuoteIdent, o.Name)
	sql := kw + name
	switch {
	case o.Kind == driver.KindTrigger && d.Engine() == driver.Postgres:
		// A PostgreSQL trigger is named per table.
		sql = kw + b.pend(driver.QuoteIdent, o.Name) + " ON " + prefix + "." + b.pend(driver.QuoteIdent, o.Table)
	case (o.Kind == driver.KindFunction || o.Kind == driver.KindProcedure) && d.Engine() == driver.Postgres:
		sql += "(" + o.Signature + ")"
	}
	b.add(sql)
	res := Result{Statements: b.out, Pending: b.pending, Destructive: true}
	if err := checkPlaceholders(res); err != nil {
		return Result{}, err
	}
	return res, nil
}
