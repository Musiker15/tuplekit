// SPDX-License-Identifier: AGPL-3.0-only

package authz

import (
	"slices"
	"testing"
)

func TestInstancePermissions(t *testing.T) {
	cases := []struct {
		role Role
		perm Permission
		want bool
	}{
		{Owner, ManageUsers, true},
		{Admin, ManageUsers, true},
		{Developer, ManageUsers, false},
		{Auditor, ManageUsers, false},
		{Auditor, ReadAudit, true},
		{Viewer, ReadAudit, false},
		{Editor, ManageConnections, false},
		{Admin, ManageConnections, true},
	}
	for _, c := range cases {
		p := Principal{Assignments: []Assignment{{Role: c.role}}}
		if got := p.Can(c.perm); got != c.want {
			t.Errorf("%s can %s: got %v, want %v", c.role, c.perm, got, c.want)
		}
	}
	if (Principal{}).Can(ReadAudit) {
		t.Error("a user without roles must not have permissions")
	}
}

func TestDataLevelScopes(t *testing.T) {
	p := Principal{Assignments: []Assignment{
		{Role: Viewer, ConnectionID: "c1"},
		{Role: Editor, ConnectionID: "c1", Database: "shop"},
		{Role: Developer, ConnectionID: "c1", Database: "shop", Schema: "public"},
		{Role: Auditor},
	}}
	cases := []struct {
		conn, db, schema string
		want             Level
	}{
		{"c1", "", "", Read},
		{"c1", "other", "", Read},
		{"c1", "shop", "", Write},
		{"c1", "shop", "sales", Write},
		{"c1", "shop", "public", Structure},
		{"c2", "", "", None},
		{"c2", "shop", "public", None},
	}
	for _, c := range cases {
		if got := p.DataLevel(c.conn, c.db, c.schema); got != c.want {
			t.Errorf("DataLevel(%q,%q,%q) = %v, want %v", c.conn, c.db, c.schema, got, c.want)
		}
	}
	if !p.CanSeeConnection("c1") || p.CanSeeConnection("c2") {
		t.Error("visibility must follow the assignments")
	}
	if (Principal{Assignments: []Assignment{{Role: Auditor}}}).CanSeeConnection("c1") {
		t.Error("auditors see no connections")
	}
}

func TestGlobalRolesCoverAllConnections(t *testing.T) {
	admin := Principal{Assignments: []Assignment{{Role: Admin}}}
	if admin.DataLevel("any", "db", "s") != Structure || !admin.CanSeeConnection("any") {
		t.Error("admin works on all connections")
	}
	viewer := Principal{Assignments: []Assignment{{Role: Viewer}}}
	if viewer.DataLevel("any", "", "") != Read {
		t.Error("global viewer reads everything")
	}
}

func TestAssignmentValid(t *testing.T) {
	valid := []Assignment{
		{Role: Owner}, {Role: Viewer}, {Role: Viewer, ConnectionID: "c"},
		{Role: Editor, ConnectionID: "c", Database: "d"},
		{Role: Developer, ConnectionID: "c", Database: "d", Schema: "s"},
	}
	invalid := []Assignment{
		{Role: "root"}, {Role: Admin, ConnectionID: "c"}, {Role: Auditor, ConnectionID: "c"},
		{Role: Viewer, Database: "d"}, {Role: Viewer, ConnectionID: "c", Schema: "s"},
	}
	for _, a := range valid {
		if !a.Valid() {
			t.Errorf("%+v should be valid", a)
		}
	}
	for _, a := range invalid {
		if a.Valid() {
			t.Errorf("%+v should be invalid", a)
		}
	}
}

func TestSecondFactorRequired(t *testing.T) {
	for _, r := range AllRoles {
		p := Principal{Assignments: []Assignment{{Role: r}}}
		want := r == Owner || r == Admin
		if p.RequiresSecondFactor() != want {
			t.Errorf("%s: second factor required = %v", r, !want)
		}
	}
}

func TestDatabaseAndSchemaVisibility(t *testing.T) {
	p := Principal{Assignments: []Assignment{
		{Role: Viewer, ConnectionID: "c1", Database: "shop", Schema: "public"},
		{Role: Editor, ConnectionID: "c2", Database: "crm"},
		{Role: Auditor},
	}}
	cases := []struct {
		conn, db, schema string
		db_, schema_     bool
	}{
		{"c1", "shop", "public", true, true},
		{"c1", "shop", "sales", true, false},
		{"c1", "other", "public", false, false},
		{"c2", "crm", "", true, true},
		{"c2", "crm", "any", true, true},
		{"c3", "crm", "", false, false},
	}
	for _, c := range cases {
		if got := p.CanSeeDatabase(c.conn, c.db); got != c.db_ {
			t.Errorf("CanSeeDatabase(%s,%s) = %v", c.conn, c.db, got)
		}
		if got := p.CanSeeSchema(c.conn, c.db, c.schema); got != c.schema_ {
			t.Errorf("CanSeeSchema(%s,%s,%s) = %v", c.conn, c.db, c.schema, got)
		}
	}
}

func TestVisibleSchemas(t *testing.T) {
	p := Principal{Assignments: []Assignment{
		{Role: Viewer, ConnectionID: "c1", Database: "shop", Schema: "public"},
		{Role: Developer, ConnectionID: "c1", Database: "shop", Schema: "sales"},
		{Role: Editor, ConnectionID: "c1", Database: "shop", Schema: "public"},
		{Role: Viewer, ConnectionID: "c1", Database: "crm"},
		{Role: Viewer, ConnectionID: "c2", Database: "shop", Schema: "hr"},
		{Role: Auditor},
	}}
	if got := p.VisibleSchemas("c1", "shop"); !slices.Equal(got, []string{"public", "sales"}) {
		t.Errorf("schema roles: %v", got)
	}
	if got := p.VisibleSchemas("c1", "crm"); got != nil {
		t.Errorf("a role on the database shows every schema: %v", got)
	}
	if got := p.VisibleSchemas("c1", "other"); got == nil || len(got) != 0 {
		t.Errorf("no role shows no schema: %v", got)
	}
	// Each listed schema is one CanSeeSchema allows, and only those.
	for _, s := range []string{"public", "sales", "hr", "x"} {
		if slices.Contains(p.VisibleSchemas("c1", "shop"), s) != p.CanSeeSchema("c1", "shop", s) {
			t.Errorf("schema %s differs from CanSeeSchema", s)
		}
	}
}
