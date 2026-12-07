// SPDX-License-Identifier: AGPL-3.0-only

// Package authz decides what a signed-in user may do. Everything that is not
// explicitly allowed is denied.
package authz

import "slices"

// Role is one of the six roles of the plan.
type Role string

// Roles. Owner, Admin and Auditor apply to the whole instance. Developer,
// Editor and Viewer apply to all connections or to one connection, database
// or schema.
const (
	Owner     Role = "owner"
	Admin     Role = "admin"
	Developer Role = "developer"
	Editor    Role = "editor"
	Viewer    Role = "viewer"
	Auditor   Role = "auditor"
)

// AllRoles lists every role in order of power.
var AllRoles = []Role{Owner, Admin, Developer, Editor, Viewer, Auditor}

// Valid reports whether r is a known role.
func (r Role) Valid() bool {
	for _, v := range AllRoles {
		if v == r {
			return true
		}
	}
	return false
}

// InstanceWide reports whether the role cannot be limited to a connection.
func (r Role) InstanceWide() bool { return r == Owner || r == Admin || r == Auditor }

// Level is the access a user has to data in a database.
type Level int

// Access levels, each including the ones before it.
const (
	None      Level = iota
	Read            // see data and structure
	Write           // change data
	Structure       // change the structure
)

func (r Role) level() Level {
	switch r {
	case Owner, Admin, Developer:
		return Structure
	case Editor:
		return Write
	case Viewer:
		return Read
	}
	return None
}

// Assignment gives a user a role, optionally limited to a connection,
// database and schema. Empty fields mean "all".
type Assignment struct {
	ID           string `json:"id"`
	Role         Role   `json:"role"`
	ConnectionID string `json:"connection_id,omitempty"`
	Database     string `json:"database,omitempty"`
	Schema       string `json:"schema,omitempty"`
	// Source is "local" or "oidc"; OIDC assignments are replaced at each login.
	Source string `json:"source"`
}

// Valid checks that the scope fits the role.
func (a Assignment) Valid() bool {
	if !a.Role.Valid() {
		return false
	}
	if a.Role.InstanceWide() && (a.ConnectionID != "" || a.Database != "" || a.Schema != "") {
		return false
	}
	if a.ConnectionID == "" && (a.Database != "" || a.Schema != "") {
		return false
	}
	return a.Database != "" || a.Schema == ""
}

// Permission is an instance-wide right.
type Permission string

// Instance permissions.
const (
	ManageUsers       Permission = "users.manage"
	ManageConnections Permission = "connections.manage"
	ReadAudit         Permission = "audit.read"
)

var permissions = map[Permission][]Role{
	ManageUsers:       {Owner, Admin},
	ManageConnections: {Owner, Admin},
	ReadAudit:         {Owner, Admin, Auditor},
}

// Principal is a user with their role assignments.
type Principal struct {
	UserID      string
	Username    string
	Assignments []Assignment
}

// HasRole reports whether the user holds role r anywhere.
func (p Principal) HasRole(r Role) bool {
	for _, a := range p.Assignments {
		if a.Role == r {
			return true
		}
	}
	return false
}

// Can reports whether the user holds an instance permission.
func (p Principal) Can(perm Permission) bool {
	for _, r := range permissions[perm] {
		if p.HasRole(r) {
			return true
		}
	}
	return false
}

// RequiresSecondFactor is true for roles that may not work without a second factor.
func (p Principal) RequiresSecondFactor() bool { return p.HasRole(Owner) || p.HasRole(Admin) }

func matches(field, want string) bool { return field == "" || (want != "" && field == want) }

// DataLevel returns the highest access the user has for a connection,
// database and schema. Pass "" for database or schema to ask about the level
// that holds for all of them.
func (p Principal) DataLevel(connectionID, database, schema string) Level {
	best := None
	for _, a := range p.Assignments {
		if a.Role == Auditor {
			continue
		}
		if !matches(a.ConnectionID, connectionID) || !matches(a.Database, database) || !matches(a.Schema, schema) {
			continue
		}
		if l := a.Role.level(); l > best {
			best = l
		}
	}
	return best
}

// CanSeeConnection reports whether the user may see a connection at all,
// which is true when any data role covers it or a part of it.
func (p Principal) CanSeeConnection(connectionID string) bool {
	for _, a := range p.Assignments {
		if a.Role == Auditor {
			continue
		}
		if a.ConnectionID == "" || a.ConnectionID == connectionID {
			return true
		}
	}
	return false
}

// CanSeeDatabase reports whether any data role covers database (or a schema in it).
func (p Principal) CanSeeDatabase(connectionID, database string) bool {
	for _, a := range p.Assignments {
		if a.Role == Auditor {
			continue
		}
		if (a.ConnectionID == "" || a.ConnectionID == connectionID) && (a.Database == "" || a.Database == database) {
			return true
		}
	}
	return false
}

// VisibleSchemas lists the schemas of a database that CanSeeSchema allows.
// It returns nil when a role covers the whole database, so every schema is
// visible, and an empty list when none is.
func (p Principal) VisibleSchemas(connectionID, database string) []string {
	out := []string{}
	for _, a := range p.Assignments {
		// The same rule as CanSeeSchema: a role that grants some data level.
		if a.Role.level() == None || !matches(a.ConnectionID, connectionID) || !matches(a.Database, database) {
			continue
		}
		if a.Schema == "" {
			return nil
		}
		if !slices.Contains(out, a.Schema) {
			out = append(out, a.Schema)
		}
	}
	return out
}

// CanSeeSchema reports whether any data role covers the schema. For engines
// without schemas, pass "" as schema.
func (p Principal) CanSeeSchema(connectionID, database, schema string) bool {
	return p.DataLevel(connectionID, database, schema) >= Read
}
