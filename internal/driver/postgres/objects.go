// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// unmarshalProperties reads the JSON array of key and value pairs the
// definition queries build.
func unmarshalProperties(raw []byte, out *[]driver.Property) error {
	*out = []driver.Property{}
	return json.Unmarshal(raw, out)
}

// pgSchemaObjects lists functions, procedures, triggers, sequences, types
// and domains of a schema. Objects that belong to an extension or to
// another object (range constructors, identity sequences) are left out.
const pgSchemaObjects = `SELECT * FROM (
WITH s AS (SELECT oid, nspname FROM pg_namespace WHERE nspname = $1 AND has_schema_privilege(oid, 'USAGE'))
SELECT CASE p.prokind WHEN 'p' THEN 'procedure' ELSE 'function' END AS kind, s.nspname, p.proname AS name,
       pg_get_function_identity_arguments(p.oid), '',
       CASE WHEN p.prokind = 'p' THEN '' ELSE pg_get_function_result(p.oid) END,
       COALESCE(obj_description(p.oid, 'pg_proc'), '')
FROM pg_proc p JOIN s ON s.oid = p.pronamespace
WHERE p.prokind IN ('f', 'p', 'w') AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_proc'::regclass AND d.objid = p.oid AND d.deptype = 'e')
  -- Constructors of range types belong to their type.
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_proc'::regclass AND d.objid = p.oid AND d.deptype = 'i')
UNION ALL
SELECT 'trigger', s.nspname, t.tgname, '', c.relname,
       CASE WHEN t.tgenabled = 'D' THEN 'disabled' ELSE '' END,
       COALESCE(obj_description(t.oid, 'pg_trigger'), '')
FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN s ON s.oid = c.relnamespace
-- Clones on partitions belong to the trigger of the partitioned table.
WHERE NOT t.tgisinternal AND t.tgparentid = 0
UNION ALL
SELECT 'sequence', s.nspname, c.relname, '', '', format_type(q.seqtypid, NULL),
       COALESCE(obj_description(c.oid, 'pg_class'), '')
FROM pg_class c JOIN s ON s.oid = c.relnamespace JOIN pg_sequence q ON q.seqrelid = c.oid
WHERE c.relkind = 'S'
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'i')
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')
UNION ALL
SELECT CASE WHEN y.typtype = 'd' THEN 'domain' ELSE 'type' END, s.nspname, y.typname, '', '',
       CASE y.typtype WHEN 'e' THEN 'enum' WHEN 'r' THEN 'range' WHEN 'c' THEN 'composite'
                      ELSE format_type(y.typbasetype, y.typtypmod) END,
       COALESCE(obj_description(y.oid, 'pg_type'), '')
FROM pg_type y JOIN s ON s.oid = y.typnamespace
WHERE (y.typtype IN ('e', 'r', 'd')
       OR (y.typtype = 'c' AND (SELECT relkind FROM pg_class WHERE oid = y.typrelid) = 'c'))
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_type'::regclass AND d.objid = y.oid AND d.deptype = 'e')
) o
WHERE $2 = '' OR strpos(lower(o.name), lower($2)) > 0
ORDER BY 1, 3, 4
LIMIT $3`

// SchemaObjects implements driver.SchemaObjectReader.
func (Driver) SchemaObjects(ctx context.Context, db *sql.DB, _, schema, query string) ([]driver.SchemaObject, error) {
	rows, err := db.QueryContext(ctx, pgSchemaObjects, schema, query, driver.MaxSchemaObjects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.SchemaObject{}
	for rows.Next() {
		var o driver.SchemaObject
		if err := rows.Scan(&o.Kind, &o.Schema, &o.Name, &o.Signature, &o.Table, &o.Detail, &o.Comment); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ObjectDefinition implements driver.SchemaObjectReader.
func (Driver) ObjectDefinition(ctx context.Context, db *sql.DB, _, schema, kind, name, signature string) (driver.ObjectDefinition, bool, error) {
	var def driver.ObjectDefinition
	var props []byte
	var query string
	args := []any{schema, name}
	switch kind {
	case driver.KindFunction, driver.KindProcedure:
		prokind := "('f', 'w')"
		if kind == driver.KindProcedure {
			prokind = "('p')"
		}
		query = `
SELECT n.nspname, p.proname, pg_get_function_identity_arguments(p.oid), '',
       CASE WHEN p.prokind = 'p' THEN '' ELSE pg_get_function_result(p.oid) END,
       COALESCE(obj_description(p.oid, 'pg_proc'), ''),
       json_build_array(
         json_build_object('key', 'language', 'value', l.lanname),
         json_build_object('key', 'returns', 'value', COALESCE(pg_get_function_result(p.oid), '')),
         json_build_object('key', 'arguments', 'value', pg_get_function_arguments(p.oid)),
         json_build_object('key', 'security', 'value', CASE WHEN p.prosecdef THEN 'definer' ELSE 'invoker' END),
         json_build_object('key', 'volatility', 'value', CASE p.provolatile WHEN 'i' THEN 'immutable' WHEN 's' THEN 'stable' ELSE 'volatile' END),
         json_build_object('key', 'owner', 'value', pg_get_userbyid(p.proowner)))::text,
       pg_get_functiondef(p.oid)
FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace JOIN pg_language l ON l.oid = p.prolang
WHERE n.nspname = $1 AND p.proname = $2 AND pg_get_function_identity_arguments(p.oid) = $3
  AND p.prokind IN ` + prokind + ` AND has_schema_privilege(n.oid, 'USAGE')`
		args = append(args, signature)
	case driver.KindTrigger:
		query = `
SELECT n.nspname, t.tgname, '', c.relname, CASE WHEN t.tgenabled = 'D' THEN 'disabled' ELSE '' END,
       COALESCE(obj_description(t.oid, 'pg_trigger'), ''),
       json_build_array(
         json_build_object('key', 'table', 'value', c.relname),
         json_build_object('key', 'function', 'value', t.tgfoid::regprocedure::text),
         json_build_object('key', 'status', 'value', CASE WHEN t.tgenabled = 'D' THEN 'disabled' ELSE 'enabled' END))::text,
       pg_get_triggerdef(t.oid, true) || ';'
FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND t.tgname = $2 AND c.relname = $3 AND NOT t.tgisinternal AND t.tgparentid = 0 AND has_schema_privilege(n.oid, 'USAGE')`
		args = append(args, signature) // the trigger's table
	case driver.KindSequence:
		query = `
SELECT n.nspname, c.relname, '', '', format_type(q.seqtypid, NULL), COALESCE(obj_description(c.oid, 'pg_class'), ''),
       json_build_array(
         json_build_object('key', 'data_type', 'value', format_type(q.seqtypid, NULL)),
         json_build_object('key', 'start', 'value', q.seqstart::text),
         json_build_object('key', 'increment', 'value', q.seqincrement::text),
         json_build_object('key', 'minimum', 'value', q.seqmin::text),
         json_build_object('key', 'maximum', 'value', q.seqmax::text),
         json_build_object('key', 'cache', 'value', q.seqcache::text),
         json_build_object('key', 'cycle', 'value', CASE WHEN q.seqcycle THEN 'yes' ELSE 'no' END),
         json_build_object('key', 'last_value', 'value', COALESCE((SELECT last_value::text FROM pg_sequences ps WHERE ps.schemaname = n.nspname AND ps.sequencename = c.relname), '')),
         json_build_object('key', 'owner', 'value', pg_get_userbyid(c.relowner)))::text,
       format('CREATE SEQUENCE %I.%I AS %s INCREMENT BY %s MINVALUE %s MAXVALUE %s START WITH %s CACHE %s%s;',
              n.nspname, c.relname, format_type(q.seqtypid, NULL), q.seqincrement, q.seqmin, q.seqmax, q.seqstart,
              q.seqcache, CASE WHEN q.seqcycle THEN ' CYCLE' ELSE '' END)
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace JOIN pg_sequence q ON q.seqrelid = c.oid
WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind = 'S' AND has_schema_privilege(n.oid, 'USAGE')`
	case driver.KindType, driver.KindDomain:
		// A composite type of its own, not the row type of a table.
		typtype := "(y.typtype IN ('e', 'r') OR (y.typtype = 'c' AND (SELECT relkind FROM pg_class WHERE oid = y.typrelid) = 'c'))"
		if kind == driver.KindDomain {
			typtype = "y.typtype = 'd'"
		}
		query = `
SELECT n.nspname, y.typname, '', '',
       CASE y.typtype WHEN 'e' THEN 'enum' WHEN 'r' THEN 'range' WHEN 'c' THEN 'composite'
                      ELSE format_type(y.typbasetype, y.typtypmod) END,
       COALESCE(obj_description(y.oid, 'pg_type'), ''),
       json_build_array(json_build_object('key', 'owner', 'value', pg_get_userbyid(y.typowner)))::text,
       CASE y.typtype
         WHEN 'e' THEN format('CREATE TYPE %I.%I AS ENUM (%s);', n.nspname, y.typname,
           (SELECT string_agg(quote_literal(e.enumlabel), ', ' ORDER BY e.enumsortorder) FROM pg_enum e WHERE e.enumtypid = y.oid))
         WHEN 'r' THEN format('CREATE TYPE %I.%I AS RANGE (SUBTYPE = %s);', n.nspname, y.typname,
           (SELECT format_type(r.rngsubtype, NULL) FROM pg_range r WHERE r.rngtypid = y.oid))
         WHEN 'c' THEN format('CREATE TYPE %I.%I AS (%s);', n.nspname, y.typname,
           (SELECT string_agg(format('%I %s', a.attname, format_type(a.atttypid, a.atttypmod)), ', ' ORDER BY a.attnum)
            FROM pg_attribute a WHERE a.attrelid = y.typrelid AND a.attnum > 0 AND NOT a.attisdropped))
         ELSE format('CREATE DOMAIN %I.%I AS %s%s%s%s;', n.nspname, y.typname, format_type(y.typbasetype, y.typtypmod),
           COALESCE(' DEFAULT ' || y.typdefault, ''), CASE WHEN y.typnotnull THEN ' NOT NULL' ELSE '' END,
           COALESCE((SELECT string_agg(format(' CONSTRAINT %I %s', k.conname, pg_get_constraintdef(k.oid)), '' ORDER BY k.conname)
                     FROM pg_constraint k WHERE k.contypid = y.oid AND k.contype <> 'n'), ''))
       END
FROM pg_type y JOIN pg_namespace n ON n.oid = y.typnamespace
WHERE n.nspname = $1 AND y.typname = $2 AND ` + typtype + ` AND has_schema_privilege(n.oid, 'USAGE')`
	case driver.KindView:
		// The options (security_barrier, check_option) belong to the view.
		query = `
SELECT n.nspname, c.relname, '', '', '', COALESCE(obj_description(c.oid, 'pg_class'), ''),
       json_build_array(
         json_build_object('key', 'options', 'value', COALESCE(array_to_string(c.reloptions, ', '), '')),
         json_build_object('key', 'owner', 'value', pg_get_userbyid(c.relowner)))::text,
       format(E'CREATE OR REPLACE VIEW %I.%I%s AS
%s', n.nspname, c.relname,
              COALESCE(' WITH (' || array_to_string(c.reloptions, ', ') || ')', ''), pg_get_viewdef(c.oid, true))
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind = 'v' AND has_schema_privilege(n.oid, 'USAGE')`
	case driver.KindMaterializedView:
		// For reading only: the access method, tablespace and indexes are
		// not part of the text.
		query = `
SELECT n.nspname, c.relname, '', '', CASE WHEN c.relispopulated THEN '' ELSE 'not_populated' END,
       COALESCE(obj_description(c.oid, 'pg_class'), ''),
       json_build_array(
         json_build_object('key', 'populated', 'value', CASE WHEN c.relispopulated THEN 'yes' ELSE 'no' END),
         -- REFRESH ... CONCURRENTLY needs a unique index on plain columns
         -- that covers all rows.
         json_build_object('key', 'unique_index', 'value', CASE WHEN EXISTS (
           SELECT 1 FROM pg_index i WHERE i.indrelid = c.oid AND i.indisunique AND i.indisvalid
             AND i.indpred IS NULL AND i.indexprs IS NULL) THEN 'yes' ELSE 'no' END),
         json_build_object('key', 'options', 'value', COALESCE(array_to_string(c.reloptions, ', '), '')),
         json_build_object('key', 'owner', 'value', pg_get_userbyid(c.relowner)))::text,
       format(E'CREATE MATERIALIZED VIEW %I.%I%s AS
%s%s', n.nspname, c.relname,
              COALESCE(' WITH (' || array_to_string(c.reloptions, ', ') || ')', ''),
              rtrim(pg_get_viewdef(c.oid, true), ';'), CASE WHEN c.relispopulated THEN ';' ELSE E'
WITH NO DATA;' END)
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind = 'm' AND has_schema_privilege(n.oid, 'USAGE')`
	default:
		return def, false, nil
	}
	err := db.QueryRowContext(ctx, query, args...).Scan(&def.Object.Schema, &def.Object.Name, &def.Object.Signature,
		&def.Object.Table, &def.Object.Detail, &def.Object.Comment, &props, &def.Definition)
	if errors.Is(err, sql.ErrNoRows) {
		return def, false, nil
	}
	if err != nil {
		return def, false, err
	}
	def.Object.Kind = kind
	if err := unmarshalProperties(props, &def.Properties); err != nil {
		return def, false, err
	}
	return def, true, nil
}

// changedCatalog lists, per kind, the existing objects and the ones the
// current transaction wrote: their catalog row has the transaction's id as
// xmin, whether it was inserted or updated.
var changedCatalog = map[string][2]string{
	driver.KindFunction: {`SELECT oid::text FROM pg_proc`,
		`SELECT oid::text FROM pg_proc WHERE xmin::text::bigint = txid_current() % 4294967296`},
	driver.KindView: {`SELECT oid::text FROM pg_class WHERE relkind = 'v'`,
		`SELECT ev_class::text FROM pg_rewrite WHERE xmin::text::bigint = txid_current() % 4294967296
		 UNION SELECT oid::text FROM pg_class WHERE relkind = 'v' AND xmin::text::bigint = txid_current() % 4294967296`},
	driver.KindTrigger: {`SELECT oid::text FROM pg_trigger`,
		`SELECT oid::text FROM pg_trigger WHERE xmin::text::bigint = txid_current() % 4294967296`},
}

// ExecOne implements driver.SchemaObjectReader. Without parameters pgx
// sends a statement through the simple protocol, which runs every statement
// of a text; a prepared statement holds exactly one. It runs in a
// transaction that compares the catalog before and after: the statement may
// create objects and change the replaced one (for a trigger on a
// partitioned table also its clones), but no other existing object. This
// holds however the statement spells the name.
func (Driver) ExecOne(ctx context.Context, conn *sql.Conn, kind, query string, replaces *driver.SchemaObject) error {
	if kind == driver.KindProcedure {
		kind = driver.KindFunction
	}
	cat, ok := changedCatalog[kind]
	if !ok {
		return fmt.Errorf("unknown kind %q", kind)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	before, err := oidSet(ctx, tx, cat[0])
	if err != nil {
		return err
	}
	allowed := map[string]bool{}
	if replaces != nil {
		if allowed, err = replacedOids(ctx, tx, replaces); err != nil {
			return err
		}
	}
	stmt, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	if _, err := stmt.ExecContext(ctx); err != nil {
		return err
	}
	changed, err := oidSet(ctx, tx, cat[1])
	if err != nil {
		return err
	}
	for oid := range changed {
		if before[oid] && !allowed[oid] {
			return driver.ErrReplacesOther
		}
	}
	return tx.Commit()
}

func oidSet(ctx context.Context, tx *sql.Tx, query string, args ...any) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var oid string
		if err := rows.Scan(&oid); err != nil {
			return nil, err
		}
		out[oid] = true
	}
	return out, rows.Err()
}

// replacedOids returns the catalog rows the statement may change: the
// replaced object and, for a trigger, the clones on partitions.
func replacedOids(ctx context.Context, tx *sql.Tx, o *driver.SchemaObject) (map[string]bool, error) {
	switch o.Kind {
	case driver.KindFunction, driver.KindProcedure:
		return oidSet(ctx, tx, `
SELECT p.oid::text FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = $1 AND p.proname = $2 AND pg_get_function_identity_arguments(p.oid) = $3`, o.Schema, o.Name, o.Signature)
	case driver.KindView:
		return oidSet(ctx, tx, `
SELECT c.oid::text FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind = 'v'`, o.Schema, o.Name)
	case driver.KindTrigger:
		return oidSet(ctx, tx, `
WITH RECURSIVE d AS (
  SELECT t.oid FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
  WHERE n.nspname = $1 AND t.tgname = $2 AND c.relname = $3 AND t.tgparentid = 0
  UNION ALL
  SELECT t.oid FROM pg_trigger t JOIN d ON t.tgparentid = d.oid)
SELECT oid::text FROM d`, o.Schema, o.Name, o.Table)
	}
	return map[string]bool{}, nil
}
