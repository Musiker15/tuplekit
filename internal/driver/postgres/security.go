// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// RowSecurity implements driver.SecurityReader. Ordinary tables and
// partitioned tables have row-level security.
func (Driver) RowSecurity(ctx context.Context, q driver.Querier, schema, table string) (driver.RowSecurity, bool, error) {
	rs := driver.RowSecurity{Policies: []driver.Policy{}}
	err := q.QueryRowContext(ctx, `
SELECT c.relrowsecurity, c.relforcerowsecurity
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind IN ('r', 'p')`, schema, table).Scan(&rs.Enabled, &rs.Forced)
	if errors.Is(err, sql.ErrNoRows) {
		return rs, false, nil
	}
	if err != nil {
		return rs, false, err
	}
	rows, err := q.QueryContext(ctx, `
SELECT policyname, cmd, permissive = 'PERMISSIVE', array_to_json(roles)::text,
       coalesce(qual, ''), coalesce(with_check, '')
FROM pg_policies
WHERE schemaname = $1 AND tablename = $2
ORDER BY policyname`, schema, table)
	if err != nil {
		return rs, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var p driver.Policy
		var roles string
		if err := rows.Scan(&p.Name, &p.Command, &p.Permissive, &roles, &p.Using, &p.WithCheck); err != nil {
			return rs, false, err
		}
		if err := json.Unmarshal([]byte(roles), &p.Roles); err != nil {
			return rs, false, err
		}
		rs.Policies = append(rs.Policies, p)
	}
	return rs, true, rows.Err()
}

// HBARules implements driver.SecurityReader.
func (Driver) HBARules(ctx context.Context, q driver.Querier) ([]driver.HBARule, error) {
	rows, err := q.QueryContext(ctx, `
SELECT coalesce(file_name, ''), coalesce(line_number, 0), coalesce(type, ''),
       coalesce(array_to_json(database), '[]')::text, coalesce(array_to_json(user_name), '[]')::text,
       coalesce(address, ''), coalesce(netmask, ''), coalesce(auth_method, ''),
       coalesce(array_to_json(options), '[]')::text, coalesce(error, '')
FROM pg_hba_file_rules
ORDER BY rule_number NULLS LAST, line_number`)
	if err != nil {
		// 42501: only superusers and roles granted access may read it.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42501" {
			return nil, driver.ErrNoHBAAccess
		}
		return nil, err
	}
	defer rows.Close()
	out := []driver.HBARule{}
	for rows.Next() {
		var h driver.HBARule
		var dbs, users, opts string
		if err := rows.Scan(&h.File, &h.Line, &h.Type, &dbs, &users, &h.Address, &h.Netmask, &h.Method,
			&opts, &h.Error); err != nil {
			return nil, err
		}
		for _, f := range []struct {
			raw string
			to  *[]string
		}{{dbs, &h.Databases}, {users, &h.Users}, {opts, &h.Options}} {
			if err := json.Unmarshal([]byte(f.raw), f.to); err != nil {
				return nil, err
			}
			if *f.to == nil {
				*f.to = []string{}
			}
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
