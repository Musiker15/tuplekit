// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// listQuoted are the settings whose value is a list of names, written
// without quotes around the list (GUC_LIST_QUOTE, as pg_get_functiondef
// does). Every other value is a string literal.
const listQuoted = `('search_path', 'temp_tablespaces', 'session_preload_libraries', 'local_preload_libraries',
  'shared_preload_libraries', 'unix_socket_directories')`

// routineSourceQuery reads a function or procedure for the form. kept
// rebuilds the clauses the form does not show from the catalog.
const routineSourceQuery = `
SELECT pg_get_function_arguments(p.oid),
       CASE WHEN p.prokind = 'p' THEN '' ELSE pg_get_function_result(p.oid) END,
       l.lanname,
       CASE WHEN p.prokind = 'p' THEN '' WHEN p.provolatile = 'i' THEN 'immutable' WHEN p.provolatile = 's' THEN 'stable' ELSE 'volatile' END,
       p.proisstrict,
       CASE WHEN p.prosecdef THEN 'definer' ELSE 'invoker' END,
       CASE WHEN p.prokind = 'p' THEN '' WHEN p.proparallel = 's' THEN 'safe' WHEN p.proparallel = 'r' THEN 'restricted' ELSE 'unsafe' END,
       COALESCE(p.prosrc, ''),
       concat_ws(E'\n',
         CASE WHEN p.prokind = 'w' THEN 'WINDOW' END,
         CASE WHEN p.proleakproof THEN 'LEAKPROOF' END,
         CASE WHEN p.prokind <> 'p' THEN 'COST ' || p.procost END,
         CASE WHEN p.proretset THEN 'ROWS ' || p.prorows END,
         CASE WHEN p.prosupport <> 0 THEN 'SUPPORT ' || p.prosupport::regproc::text END,
         (SELECT string_agg('SET ' || quote_ident(split_part(c, '=', 1)) || ' = ' ||
                   CASE WHEN split_part(c, '=', 1) IN ` + listQuoted + `
                        THEN substr(c, strpos(c, '=') + 1) ELSE quote_literal(substr(c, strpos(c, '=') + 1)) END,
                   E'\n' ORDER BY o)
          FROM unnest(p.proconfig) WITH ORDINALITY AS u(c, o))),
       CASE WHEN p.prosqlbody IS NOT NULL THEN 'sql_body'
            WHEN l.lanname IN ('c', 'internal') THEN 'language'
            WHEN p.protrftypes IS NOT NULL THEN 'transform' ELSE '' END
FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace JOIN pg_language l ON l.oid = p.prolang
WHERE n.nspname = $1 AND p.proname = $2 AND pg_get_function_identity_arguments(p.oid) = $3
  AND p.prokind IN ` // completed with the kinds

// RoutineSource implements driver.DefinitionFormReader.
func (Driver) RoutineSource(ctx context.Context, db *sql.DB, schema, kind, name, signature string) (driver.RoutineSource, bool, error) {
	var src driver.RoutineSource
	prokind := "('f', 'w')"
	if kind == driver.KindProcedure {
		prokind = "('p')"
	}
	err := db.QueryRowContext(ctx, routineSourceQuery+prokind+` AND has_schema_privilege(n.oid, 'USAGE')`,
		schema, name, signature).Scan(&src.Arguments, &src.Result, &src.Language, &src.Volatility, &src.Strict,
		&src.Security, &src.Parallel, &src.Body, &src.Kept, &src.Unsupported)
	if errors.Is(err, sql.ErrNoRows) {
		return src, false, nil
	}
	return src, err == nil, err
}

// TriggerSource implements driver.DefinitionFormReader. tgtype holds the
// timing, events and level as bits (see pg_trigger.h).
func (Driver) TriggerSource(ctx context.Context, db *sql.DB, schema, table, name string) (driver.TriggerSource, bool, error) {
	var src driver.TriggerSource
	var events, columns []byte
	var args []byte
	var nargs int
	err := db.QueryRowContext(ctx, `
SELECT c.relname,
       CASE WHEN t.tgtype & 2 <> 0 THEN 'before' WHEN t.tgtype & 64 <> 0 THEN 'instead_of' ELSE 'after' END,
       array_to_json(array_remove(ARRAY[
         CASE WHEN t.tgtype & 4 <> 0 THEN 'insert' END, CASE WHEN t.tgtype & 16 <> 0 THEN 'update' END,
         CASE WHEN t.tgtype & 8 <> 0 THEN 'delete' END, CASE WHEN t.tgtype & 32 <> 0 THEN 'truncate' END], NULL))::text,
       COALESCE((SELECT json_agg(a.attname ORDER BY k.o)
                 FROM unnest(t.tgattr::int2[]) WITH ORDINALITY AS k(num, o)
                 JOIN pg_attribute a ON a.attrelid = t.tgrelid AND a.attnum = k.num), '[]')::text,
       CASE WHEN t.tgtype & 1 <> 0 THEN 'row' ELSE 'statement' END,
       fn.nspname, f.proname, t.tgnargs, t.tgargs, t.tgenabled::text,
       CASE WHEN t.tgconstraint <> 0 THEN 'constraint'
            WHEN t.tgoldtable IS NOT NULL OR t.tgnewtable IS NOT NULL THEN 'transition'
            WHEN t.tgqual IS NOT NULL THEN 'when' ELSE '' END
FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_proc f ON f.oid = t.tgfoid JOIN pg_namespace fn ON fn.oid = f.pronamespace
WHERE n.nspname = $1 AND c.relname = $2 AND t.tgname = $3 AND NOT t.tgisinternal AND t.tgparentid = 0
  AND has_schema_privilege(n.oid, 'USAGE')`, schema, table, name).Scan(&src.Table, &src.Timing, &events, &columns,
		&src.Level, &src.Function.Schema, &src.Function.Name, &nargs, &args, &src.Enabled, &src.Unsupported)
	if errors.Is(err, sql.ErrNoRows) {
		return src, false, nil
	}
	if err != nil {
		return src, false, err
	}
	if err := json.Unmarshal(events, &src.Events); err != nil {
		return src, false, err
	}
	if err := json.Unmarshal(columns, &src.Columns); err != nil {
		return src, false, err
	}
	// tgargs holds each argument followed by a NUL byte.
	src.Arguments = []string{}
	parts := bytes.Split(args, []byte{0})
	for i := 0; i < nargs && i < len(parts); i++ {
		src.Arguments = append(src.Arguments, string(parts[i]))
	}
	return src, true, nil
}

// Languages implements driver.DefinitionFormReader. C and internal
// functions have no source text as their body.
func (Driver) Languages(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT lanname FROM pg_language
WHERE lanname NOT IN ('c', 'internal') AND has_language_privilege(oid, 'USAGE') ORDER BY lanname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// TriggerFunctions implements driver.DefinitionFormReader.
func (Driver) TriggerFunctions(ctx context.Context, db *sql.DB) ([]driver.QualifiedName, error) {
	rows, err := db.QueryContext(ctx, `
SELECT n.nspname, p.proname FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE p.prorettype = 'trigger'::regtype AND p.pronargs = 0 AND p.prokind = 'f'
  AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg\_toast%'
  AND has_schema_privilege(n.oid, 'USAGE')
ORDER BY n.nspname, p.proname LIMIT $1`, driver.MaxSchemaObjects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.QualifiedName{}
	for rows.Next() {
		var q driver.QualifiedName
		if err := rows.Scan(&q.Schema, &q.Name); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}
