// SPDX-License-Identifier: AGPL-3.0-only

package ddl

import (
	"strconv"
	"strings"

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

	driver.KindMaterializedView: "DROP MATERIALIZED VIEW ",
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
	prefix, name := b.qualifiedObject(database, o)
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

// qualifiedObject returns the quoted qualifier (PostgreSQL schema, MariaDB
// database) and the qualified name of a schema object.
func (b *builder) qualifiedObject(database string, o driver.SchemaObject) (prefix, name string) {
	qualifier := o.Schema
	if b.engine == driver.MariaDB {
		qualifier = database
	}
	prefix = b.pend(driver.QuoteIdent, qualifier)
	return prefix, prefix + "." + b.pend(driver.QuoteIdent, o.Name)
}

// Actions on schema objects other than changing their definition.
const (
	// RestartSequence sets the value the next call of nextval returns.
	RestartSequence = "restart"
	// EnableEvent and DisableEvent switch a MariaDB event on and off.
	EnableEvent  = "enable"
	DisableEvent = "disable"
	// Refresh runs the query of a PostgreSQL materialized view again;
	// RefreshConcurrently does it without blocking readers.
	Refresh             = "refresh"
	RefreshConcurrently = "refresh_concurrently"
)

// ObjectAction builds the statement of an action on a schema object that
// comes from the server, like DropObject. value is the new start of a
// sequence.
func ObjectAction(d driver.Driver, database string, def driver.ObjectDefinition, action, value string) (Result, error) {
	o := def.Object
	b := &builder{d: d, engine: d.Engine()}
	_, name := b.qualifiedObject(database, o)
	switch {
	case o.Kind == driver.KindSequence && action == RestartSequence:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return Result{}, bad("invalid_start", "value", "the start value must be a whole number")
		}
		b.add("ALTER SEQUENCE " + name + " RESTART WITH " + strconv.FormatInt(n, 10))
	case o.Kind == driver.KindEvent && d.Engine() == driver.MariaDB && (action == EnableEvent || action == DisableEvent):
		kw := " ENABLE"
		if action == DisableEvent {
			kw = " DISABLE"
		}
		// Without DEFINER, ALTER EVENT makes the connection's account the
		// definer, so the event would run with other rights. Naming the
		// current definer keeps it; the server refuses when the account may
		// not set another one (SET USER).
		definer, err := b.definer(def)
		if err != nil {
			return Result{}, err
		}
		b.add("ALTER DEFINER = " + definer + " EVENT " + name + kw)
	case o.Kind == driver.KindMaterializedView && d.Engine() == driver.Postgres && action == Refresh:
		b.add("REFRESH MATERIALIZED VIEW " + name)
	case o.Kind == driver.KindMaterializedView && d.Engine() == driver.Postgres && action == RefreshConcurrently:
		b.add("REFRESH MATERIALIZED VIEW CONCURRENTLY " + name)
	default:
		return Result{}, bad("invalid_action", "action", "%q is not possible for this object", action)
	}
	res := Result{Statements: b.out, Pending: b.pending}
	if err := checkPlaceholders(res); err != nil {
		return Result{}, err
	}
	return res, nil
}

// definer returns the quoted definer of a MariaDB object from its
// properties: 'user'@'host', or a role name without a host.
func (b *builder) definer(def driver.ObjectDefinition) (string, error) {
	var definer string
	for _, p := range def.Properties {
		if p.Key == "definer" {
			definer = p.Value
		}
	}
	if definer == "" {
		return "", bad("invalid_action", "action", "the definer of the object is unknown")
	}
	// Host names have no @, user names may.
	at := strings.LastIndexByte(definer, '@')
	if at < 0 {
		return b.literal(definer, "definer")
	}
	user, err := b.literal(definer[:at], "definer")
	if err != nil {
		return "", err
	}
	host, err := b.literal(definer[at+1:], "definer")
	if err != nil {
		return "", err
	}
	return user + "@" + host, nil
}
