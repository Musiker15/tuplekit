// SPDX-License-Identifier: AGPL-3.0-only

package driver

import (
	"context"
	"database/sql"
)

// Extension is a PostgreSQL extension the server offers or a database has
// installed.
type Extension struct {
	Name string `json:"name"`
	// Installed is the installed version; empty when it is not installed.
	Installed string `json:"installed"`
	// Default is the version CREATE EXTENSION installs without VERSION.
	Default string `json:"default"`
	// Versions are the versions that can be installed.
	Versions []string `json:"versions"`
	// Updates are the versions the installed one can be updated to.
	Updates []string `json:"updates"`
	// Schema holds the installed extension's objects.
	Schema  string `json:"schema"`
	Comment string `json:"comment"`
	// Requires lists the extensions the default version needs first.
	Requires []string `json:"requires"`
	// Superuser is true when installing needs a superuser and the
	// extension is not trusted.
	Superuser bool `json:"superuser"`
}

// Partition is one partition of a partitioned table.
type Partition struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	// Bound is the server's text of the bound, such as
	// "FOR VALUES FROM (1) TO (10)" or "DEFAULT".
	Bound string `json:"bound"`
	// Partitioned is true for a partition that has partitions itself.
	Partitioned bool `json:"partitioned"`
	// EstimatedRows sums the statistics of the leaf partitions; -1 when
	// unknown or when partitions below it lie in schemas the user may not
	// see.
	EstimatedRows int64 `json:"estimated_rows"`
	// SizeBytes counts tables, indexes and TOAST of all leaf partitions; -1
	// when partitions below it lie in schemas the user may not see.
	SizeBytes int64 `json:"size_bytes"`
}

// Partitioning tells how a table is partitioned and what it is a partition of.
type Partitioning struct {
	// Key is the partition key, such as "RANGE (created_at)"; empty when
	// the table is not partitioned.
	Key string `json:"key"`
	// Parent is the table this one is a partition of, with Bound set. Its
	// schema and name are empty when the user may not see them.
	Parent *Partition `json:"parent"`
	// Partitions are the direct partitions, ordered by name.
	Partitions []Partition `json:"partitions"`
	// More is true when the table has more partitions than were listed.
	More bool `json:"more"`
}

// ExtensionReader lists extensions (PostgreSQL).
type ExtensionReader interface {
	// Extensions lists the extensions the server offers and the ones the
	// database has installed.
	Extensions(ctx context.Context, q Querier) ([]Extension, error)
}

// PartitionReader reads the partitions of a table (PostgreSQL).
type PartitionReader interface {
	// Partitioning describes the partitions of a table, listing only those
	// in schemas (nil: every schema). found is false when the table does
	// not exist or is not visible to the account.
	Partitioning(ctx context.Context, db *sql.DB, schema, table string, schemas []string) (p Partitioning, found bool, err error)
}
