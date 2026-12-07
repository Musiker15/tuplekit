// SPDX-License-Identifier: AGPL-3.0-only

package driver

import (
	"context"
	"errors"
)

// Policy is a row-level security policy of a table (PostgreSQL).
type Policy struct {
	Name string `json:"name"`
	// Command is ALL, SELECT, INSERT, UPDATE or DELETE.
	Command string `json:"command"`
	// Permissive policies are combined with OR, restrictive ones with AND.
	Permissive bool `json:"permissive"`
	// Roles the policy applies to; "public" for every role.
	Roles []string `json:"roles"`
	// Using is the condition rows must meet to be seen or changed; empty
	// when the policy has none.
	Using string `json:"using"`
	// WithCheck is the condition new or changed rows must meet; empty when
	// the policy has none.
	WithCheck string `json:"with_check"`
}

// RowSecurity tells whether row-level security is on for a table and lists
// its policies.
type RowSecurity struct {
	// Enabled switches the policies on for everyone but the owner and roles
	// with BYPASSRLS.
	Enabled bool `json:"enabled"`
	// Forced applies the policies to the table's owner as well.
	Forced   bool     `json:"forced"`
	Policies []Policy `json:"policies"`
}

// HBARule is a line of PostgreSQL's pg_hba.conf as the server read it.
type HBARule struct {
	File      string   `json:"file"`
	Line      int      `json:"line"`
	Type      string   `json:"type"`
	Databases []string `json:"databases"`
	Users     []string `json:"users"`
	Address   string   `json:"address"`
	Netmask   string   `json:"netmask"`
	Method    string   `json:"method"`
	Options   []string `json:"options"`
	// Error tells why the server could not use the line.
	Error string `json:"error"`
}

// ErrNoHBAAccess means the account may not read the pg_hba.conf rules: only
// superusers and roles granted access to pg_hba_file_rules may.
var ErrNoHBAAccess = errors.New("the account may not read the pg_hba.conf rules")

// SecurityReader reads row-level security and client authentication rules
// (PostgreSQL).
type SecurityReader interface {
	// RowSecurity describes the row-level security of a table. found is
	// false when the table does not exist.
	RowSecurity(ctx context.Context, q Querier, schema, table string) (rs RowSecurity, found bool, err error)
	// HBARules lists the rules of pg_hba.conf, or ErrNoHBAAccess.
	HBARules(ctx context.Context, q Querier) ([]HBARule, error)
}
