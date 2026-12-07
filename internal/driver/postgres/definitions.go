// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// listSettings take a list of names (GUC_LIST_QUOTE). Their value is
// split like the server does (SplitGUCList), and each name is written as a
// string literal, as pg_get_functiondef does; any other value is one
// literal. Only these settings can be set on a function.
var listSettings = map[string]bool{
	"search_path": true, "temp_tablespaces": true, "session_preload_libraries": true,
	"local_preload_libraries": true, "shared_preload_libraries": true, "unix_socket_directories": true,
	"oauth_validator_libraries": true,
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// splitGUCList splits a list setting into its names: double-quoted names
// (with "" for a quote) or unquoted ones, separated by commas. ok is false
// when the text is not such a list.
func splitGUCList(raw string) (names []string, ok bool) {
	names = []string{}
	i := 0
	skip := func() {
		for i < len(raw) && isSpace(raw[i]) {
			i++
		}
	}
	skip()
	if i == len(raw) {
		return names, true
	}
	for {
		var name strings.Builder
		if raw[i] == '"' {
			i++
			for {
				if i == len(raw) {
					return nil, false
				}
				if raw[i] == '"' {
					if i+1 < len(raw) && raw[i+1] == '"' {
						name.WriteByte('"')
						i += 2
						continue
					}
					i++
					break
				}
				name.WriteByte(raw[i])
				i++
			}
		} else {
			start := i
			for i < len(raw) && raw[i] != ',' && !isSpace(raw[i]) {
				i++
			}
			// The server folds an unquoted name to lower case when it uses
			// it; written back as a literal, upper case would stay. Such a
			// list is left to the SQL editor.
			if i == start || strings.ContainsAny(raw[start:i], "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
				return nil, false
			}
			name.WriteString(raw[start:i])
		}
		names = append(names, name.String())
		skip()
		if i == len(raw) {
			return names, true
		}
		if raw[i] != ',' {
			return nil, false
		}
		i++
		skip()
		if i == len(raw) {
			return nil, false
		}
	}
}

// settings reads proconfig ("name=value" entries) into SET clauses.
func settings(config []string) ([]driver.Setting, bool) {
	out := make([]driver.Setting, 0, len(config))
	for _, c := range config {
		name, value, found := strings.Cut(c, "=")
		if !found || name == "" {
			return nil, false
		}
		values := []string{value}
		if listSettings[name] {
			var ok bool
			if values, ok = splitGUCList(value); !ok {
				return nil, false
			}
		}
		out = append(out, driver.Setting{Name: name, Values: values})
	}
	return out, true
}

// routineSourceQuery reads a function or procedure for the form. kept
// rebuilds the clauses the form does not show from the catalog; the SET
// clauses come as proconfig and are written by the caller.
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
         CASE WHEN p.prosupport <> 0 THEN 'SUPPORT ' || p.prosupport::regproc::text END),
       COALESCE(array_to_json(p.proconfig)::text, '[]'),
       CASE WHEN p.prosqlbody IS NOT NULL THEN 'sql_body'
            WHEN l.lanname IN ('c', 'internal') THEN 'language'
            WHEN p.protrftypes IS NOT NULL THEN 'transform'
            WHEN NOT has_language_privilege(l.oid, 'USAGE') THEN 'language_usage' ELSE '' END
FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace JOIN pg_language l ON l.oid = p.prolang
WHERE n.nspname = $1 AND p.proname = $2 AND pg_get_function_identity_arguments(p.oid) = $3
  AND p.prokind IN ` // completed with the kinds

// RoutineSource implements driver.DefinitionFormReader.
func (Driver) RoutineSource(ctx context.Context, q driver.Querier, schema, kind, name, signature string) (driver.RoutineSource, bool, error) {
	var src driver.RoutineSource
	var config []byte
	prokind := "('f', 'w')"
	if kind == driver.KindProcedure {
		prokind = "('p')"
	}
	err := q.QueryRowContext(ctx, routineSourceQuery+prokind+` AND has_schema_privilege(n.oid, 'USAGE')`,
		schema, name, signature).Scan(&src.Arguments, &src.Result, &src.Language, &src.Volatility, &src.Strict,
		&src.Security, &src.Parallel, &src.Body, &src.Kept, &config, &src.Unsupported)
	if errors.Is(err, sql.ErrNoRows) {
		return src, false, nil
	}
	if err != nil {
		return src, false, err
	}
	var entries []string
	if err := json.Unmarshal(config, &entries); err != nil {
		return src, false, err
	}
	var ok bool
	if src.Settings, ok = settings(entries); !ok && src.Unsupported == "" {
		src.Unsupported = driver.FormSettings
	}
	return src, true, nil
}

// TriggerSource implements driver.DefinitionFormReader. tgtype holds the
// timing, events and level as bits (see pg_trigger.h).
func (Driver) TriggerSource(ctx context.Context, q driver.Querier, schema, table, name string) (driver.TriggerSource, bool, error) {
	var src driver.TriggerSource
	var events, columns []byte
	var args []byte
	var nargs int
	err := q.QueryRowContext(ctx, `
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
		// The form has one argument per line.
		if bytes.ContainsAny(parts[i], "\r\n") && src.Unsupported == "" {
			src.Unsupported = driver.FormArguments
		}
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
  AND n.nspname <> 'information_schema' AND n.nspname NOT LIKE 'pg\_toast%'
  -- The functions behind foreign keys are the server's own.
  AND NOT (n.nspname = 'pg_catalog' AND (p.proname LIKE 'RI\_FKey\_%' OR p.proname = 'unique_key_recheck'))
  AND has_schema_privilege(n.oid, 'USAGE') AND has_function_privilege(p.oid, 'EXECUTE')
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
