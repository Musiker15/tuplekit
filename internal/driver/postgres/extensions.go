// SPDX-License-Identifier: AGPL-3.0-only

package postgres

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Musiker15/tuplekit/internal/driver"
)

var (
	_ driver.ExtensionReader = Driver{}
	_ driver.PartitionReader = Driver{}
)

// extensionsQuery lists the available extensions and the installed ones.
// An installed extension whose control file is gone has no available row;
// pg_extension_update_paths would fail for it, so the CASE skips it.
const extensionsQuery = `
SELECT coalesce(a.name, e.extname),
       coalesce(e.extversion, ''),
       coalesce(a.default_version, ''),
       coalesce(n.nspname, ''),
       coalesce(a.comment, obj_description(e.oid, 'pg_extension'), ''),
       coalesce((SELECT json_agg(v.version ORDER BY v.version)
                 FROM pg_available_extension_versions v WHERE v.name = a.name), '[]'),
       CASE WHEN a.name IS NOT NULL AND e.extversion IS NOT NULL THEN
            coalesce((SELECT json_agg(p.target ORDER BY p.target)
                      FROM pg_extension_update_paths(a.name) p
                      WHERE p.source = e.extversion AND p.path IS NOT NULL), '[]')
       ELSE '[]' END,
       coalesce((SELECT to_json(v.requires) FROM pg_available_extension_versions v
                 WHERE v.name = a.name AND v.version = a.default_version), '[]'),
       coalesce((SELECT v.superuser AND NOT v.trusted FROM pg_available_extension_versions v
                 WHERE v.name = a.name AND v.version = a.default_version), false)
FROM pg_available_extensions a
FULL JOIN pg_extension e ON e.extname = a.name
LEFT JOIN pg_namespace n ON n.oid = e.extnamespace
ORDER BY 1`

// Extensions implements driver.ExtensionReader.
func (Driver) Extensions(ctx context.Context, q driver.Querier) ([]driver.Extension, error) {
	rows, err := q.QueryContext(ctx, extensionsQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []driver.Extension{}
	for rows.Next() {
		var x driver.Extension
		var versions, updates, requires []byte
		if err := rows.Scan(&x.Name, &x.Installed, &x.Default, &x.Schema, &x.Comment,
			&versions, &updates, &requires, &x.Superuser); err != nil {
			return nil, err
		}
		for _, f := range []struct {
			raw []byte
			to  *[]string
		}{{versions, &x.Versions}, {updates, &x.Updates}, {requires, &x.Requires}} {
			if err := json.Unmarshal(f.raw, f.to); err != nil {
				return nil, err
			}
			if *f.to == nil {
				*f.to = []string{}
			}
		}
		slices.SortFunc(x.Versions, compareVersions)
		slices.SortFunc(x.Updates, compareVersions)
		out = append(out, x)
	}
	return out, rows.Err()
}

// compareVersions orders version strings the way people read them: runs of
// digits compare as numbers, so 1.9 comes before 1.10.
func compareVersions(a, b string) int {
	whole := strings.Compare(a, b) // breaks ties such as 1.9 and 1.09
	for a != "" && b != "" {
		ra, rb := leadingRun(a), leadingRun(b)
		da, db := isDigit(ra[0]), isDigit(rb[0])
		var c int
		switch {
		case da && db:
			na, nb := strings.TrimLeft(ra, "0"), strings.TrimLeft(rb, "0")
			if c = cmp.Compare(len(na), len(nb)); c == 0 {
				c = strings.Compare(na, nb)
			}
		default:
			c = strings.Compare(ra, rb)
		}
		if c != 0 {
			return c
		}
		a, b = a[len(ra):], b[len(rb):]
	}
	if c := cmp.Compare(len(a), len(b)); c != 0 {
		return c
	}
	return whole
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// leadingRun returns the digits or the other characters at the start of s.
func leadingRun(s string) string {
	d := isDigit(s[0])
	i := 1
	for i < len(s) && isDigit(s[i]) == d {
		i++
	}
	return s[:i]
}

// maxPartitions caps the partitions listed for one table.
const maxPartitions = 1000

// partitionsQuery lists the direct partitions in the schemas $3 (NULL for
// all). The last column tells whether a partition has partitions of its own
// in other schemas; its sums would count them, so they are not shown.
const partitionsQuery = `
SELECT n.nspname, k.relname, coalesce(pg_get_expr(k.relpartbound, k.oid), ''), k.relkind = 'p',
       coalesce((SELECT CASE WHEN bool_and(l.reltuples < 0) THEN -1 ELSE sum(greatest(l.reltuples, 0)) END
                 FROM pg_partition_tree(k.oid) t JOIN pg_class l ON l.oid = t.relid
                 WHERE t.isleaf), -1)::bigint,
       coalesce((SELECT sum(pg_total_relation_size(t.relid))
                 FROM pg_partition_tree(k.oid) t WHERE t.isleaf), 0)::bigint,
       $3::text[] IS NOT NULL AND EXISTS (
           SELECT 1 FROM pg_partition_tree(k.oid) t
           JOIN pg_class l ON l.oid = t.relid JOIN pg_namespace ln ON ln.oid = l.relnamespace
           WHERE ln.nspname <> ALL ($3::text[]))
FROM pg_inherits i
JOIN pg_class k ON k.oid = i.inhrelid
JOIN pg_namespace n ON n.oid = k.relnamespace
WHERE i.inhparent = $1 AND k.relispartition AND ($3::text[] IS NULL OR n.nspname = ANY ($3::text[]))
ORDER BY k.relname
LIMIT $2`

// Partitioning implements driver.PartitionReader.
func (Driver) Partitioning(ctx context.Context, db *sql.DB, schema, table string, schemas []string) (driver.Partitioning, bool, error) {
	p := driver.Partitioning{Partitions: []driver.Partition{}}
	var oid int64
	err := db.QueryRowContext(ctx, `SELECT c.oid, coalesce(pg_get_partkeydef(c.oid), '')
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relname = $2 AND c.relkind IN ('r', 'p', 'f')
		  AND has_schema_privilege(n.oid, 'USAGE')`, schema, table).Scan(&oid, &p.Key)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	var parent driver.Partition
	err = db.QueryRowContext(ctx, `SELECT pn.nspname, pc.relname, coalesce(pg_get_expr(c.relpartbound, c.oid), ''),
			true, -1::bigint, 0::bigint
		FROM pg_class c
		JOIN pg_inherits i ON i.inhrelid = c.oid
		JOIN pg_class pc ON pc.oid = i.inhparent
		JOIN pg_namespace pn ON pn.oid = pc.relnamespace
		WHERE c.oid = $1 AND c.relispartition`, oid).
		Scan(&parent.Schema, &parent.Name, &parent.Bound, &parent.Partitioned, &parent.EstimatedRows, &parent.SizeBytes)
	switch {
	case err == nil:
		// A parent in a schema the user may not see keeps only the bound,
		// which belongs to this table.
		if schemas != nil && !slices.Contains(schemas, parent.Schema) {
			parent.Schema, parent.Name = "", ""
		}
		p.Parent = &parent
	case !errors.Is(err, sql.ErrNoRows):
		return p, false, err
	}
	if p.Key == "" {
		return p, true, nil
	}
	var only any // NULL: every schema
	if schemas != nil {
		only = schemas
	}
	rows, err := db.QueryContext(ctx, partitionsQuery, oid, maxPartitions+1, only)
	if err != nil {
		return p, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var x driver.Partition
		var hidden bool
		if err := rows.Scan(&x.Schema, &x.Name, &x.Bound, &x.Partitioned, &x.EstimatedRows, &x.SizeBytes, &hidden); err != nil {
			return p, false, err
		}
		if hidden {
			x.EstimatedRows, x.SizeBytes = -1, -1
		}
		if len(p.Partitions) == maxPartitions {
			p.More = true
			break
		}
		p.Partitions = append(p.Partitions, x)
	}
	return p, true, rows.Err()
}
