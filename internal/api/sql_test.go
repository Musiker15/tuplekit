// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/sqlexec"
)

// scopedUser holds one role on a connection, database and optional schema.
func (e *env) scopedUser(name string, role authz.Role, connID, database, schema string) *data.User {
	e.t.Helper()
	u := e.user(name)
	as := []authz.Assignment{{ID: auth.NewID(), Role: role, ConnectionID: connID, Database: database, Schema: schema}}
	if err := e.st.ReplaceAssignments(context.Background(), u.ID, "local", as); err != nil {
		e.t.Fatal(err)
	}
	return u
}

// TestSQLEditorRules checks everything the editor decides before it opens
// a connection. The fixture database is unreachable, so a request that
// passes every check ends with 502.
func TestSQLEditorRules(t *testing.T) {
	e := newEnv(t)
	c := e.connection("main")
	maria := &data.Connection{ID: auth.NewID(), Name: "maria", Engine: "mariadb", Host: "127.0.0.1", Port: 1,
		TLSMode: "verify-full", Environment: data.EnvTest, CredentialMode: data.CredentialStored, Username: "app"}
	if err := e.st.CreateConnection(context.Background(), maria); err != nil {
		t.Fatal(err)
	}
	viewer := e.session(e.scopedUser("viewer", authz.Viewer, c.ID, "shop", ""), true, false)
	editor := e.session(e.scopedUser("editor", authz.Editor, c.ID, "shop", ""), true, false)
	schemaOnly := e.session(e.scopedUser("schemaonly", authz.Developer, c.ID, "shop", "public"), true, false)
	developer := e.session(e.user("dev", authz.Developer), true, false)
	mariaEditor := e.session(e.scopedUser("meditor", authz.Editor, maria.ID, "", ""), true, false)
	mariaDatabase := e.session(e.scopedUser("mdatabase", authz.Developer, maria.ID, "shop", ""), true, false)
	dbDeveloper := e.session(e.scopedUser("dbdev", authz.Developer, c.ID, "shop", ""), true, false)

	run := func(s sess, connID string, body map[string]any) resp {
		if _, ok := body["database"]; !ok {
			body["database"] = "shop"
		}
		return e.do(http.MethodPost, "/connections/"+connID+"/sql", body, s)
	}
	cases := []struct {
		name   string
		s      sess
		conn   string
		body   map[string]any
		status int
		code   string
	}{
		{"viewer reads", viewer, c.ID, map[string]any{"sql": "SELECT 1"}, http.StatusBadGateway, "database_error"},
		{"viewer may not write", viewer, c.ID, map[string]any{"sql": "INSERT INTO t VALUES (1)"}, http.StatusForbidden, "statement_not_allowed"},
		{"viewer may not hide a write in a CTE", viewer, c.ID, map[string]any{"sql": "WITH d AS (DELETE FROM t WHERE id = 1 RETURNING *) SELECT * FROM d"}, http.StatusForbidden, "statement_not_allowed"},
		{"editor writes", editor, c.ID, map[string]any{"sql": "UPDATE t SET a = 1 WHERE id = 2"}, http.StatusBadGateway, "database_error"},
		{"editor may not change structure", editor, c.ID, map[string]any{"sql": "DROP TABLE t"}, http.StatusForbidden, "statement_not_allowed"},
		{"unknown statements need the structure right", editor, c.ID, map[string]any{"sql": "SET ROLE postgres"}, http.StatusForbidden, "statement_not_allowed"},
		{"other database is hidden", editor, c.ID, map[string]any{"sql": "SELECT 1", "database": "other"}, http.StatusNotFound, "not_found"},
		{"schema role is not enough", schemaOnly, c.ID, map[string]any{"sql": "SELECT 1"}, http.StatusForbidden, "editor_needs_database_role"},
		{"unbounded delete needs confirmation", editor, c.ID, map[string]any{"sql": "DELETE FROM t"}, http.StatusUnprocessableEntity, "confirm_unbounded"},
		{"confirmed unbounded delete runs", editor, c.ID, map[string]any{"sql": "DELETE FROM t", "confirm_unbounded": true}, http.StatusBadGateway, "database_error"},
		{"one statement at a time", developer, c.ID, map[string]any{"sql": "SELECT 1; SELECT 2"}, http.StatusUnprocessableEntity, "multiple_statements"},
		{"empty statement", developer, c.ID, map[string]any{"sql": "-- nothing"}, http.StatusUnprocessableEntity, "validation_failed"},
		{"limit is checked", developer, c.ID, map[string]any{"sql": "SELECT 1", "limit": 10001}, http.StatusUnprocessableEntity, "validation_failed"},
		{"timeout is checked", developer, c.ID, map[string]any{"sql": "SELECT 1", "timeout_seconds": 301}, http.StatusUnprocessableEntity, "validation_failed"},
		{"query id is checked", developer, c.ID, map[string]any{"sql": "SELECT 1", "query_id": "a b"}, http.StatusUnprocessableEntity, "validation_failed"},
		{"dry run of structure on PostgreSQL", developer, c.ID, map[string]any{"sql": "DROP TABLE t", "dry_run": true}, http.StatusBadGateway, "database_error"},
		{"no dry run of structure on MariaDB", developer, maria.ID, map[string]any{"sql": "DROP TABLE t", "dry_run": true}, http.StatusUnprocessableEntity, "dry_run_unsupported"},
		{"server settings need a connection role", dbDeveloper, c.ID, map[string]any{"sql": "ALTER SYSTEM SET archive_command = 'x'"}, http.StatusForbidden, "server_statement_not_allowed"},
		{"an editor may not run a DO block", editor, c.ID, map[string]any{"sql": "DO $$BEGIN EXECUTE 'CREATE ROLE x'; END$$"}, http.StatusForbidden, "statement_not_allowed"},
		{"a DO block needs a connection role", dbDeveloper, c.ID, map[string]any{"sql": "DO $$BEGIN NULL; END$$"}, http.StatusForbidden, "server_statement_not_allowed"},
		{"server files need a connection role", dbDeveloper, c.ID, map[string]any{"sql": "COPY stdin FROM PROGRAM 'id'"}, http.StatusForbidden, "server_statement_not_allowed"},
		{"roles need a connection role", dbDeveloper, c.ID, map[string]any{"sql": "CREATE ROLE r SUPERUSER"}, http.StatusForbidden, "server_statement_not_allowed"},
		{"a connection role may change server settings", developer, c.ID, map[string]any{"sql": "ALTER SYSTEM SET archive_command = 'x'"}, http.StatusBadGateway, "database_error"},
		{"database role is not enough on MariaDB", mariaDatabase, maria.ID, map[string]any{"sql": "SELECT * FROM other.t"}, http.StatusForbidden, "editor_needs_connection_role"},
		{"executable comment counts on MariaDB", mariaEditor, maria.ID, map[string]any{"sql": "/*!DROP TABLE*/ help"}, http.StatusForbidden, "statement_not_allowed"},
		{"executable comment is code on MariaDB", developer, maria.ID, map[string]any{"sql": "/*! DELETE FROM t */ SELECT 1"}, http.StatusUnprocessableEntity, "confirm_unbounded"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := run(tc.s, tc.conn, tc.body)
			if r.Code != tc.status || r.code() != tc.code {
				t.Fatalf("got %d %s, want %d %s", r.Code, r.Body.String(), tc.status, tc.code)
			}
		})
	}
}

func TestSQLCompletionNeedsDatabaseRole(t *testing.T) {
	e := newEnv(t)
	c := e.connection("main")
	schemaOnly := e.session(e.scopedUser("schemaonly", authz.Developer, c.ID, "shop", "public"), true, false)
	viewer := e.session(e.scopedUser("viewer", authz.Viewer, c.ID, "shop", ""), true, false)
	path := "/connections/" + c.ID + "/completion?database=shop&schema=public"
	if r := e.do(http.MethodGet, path, nil, schemaOnly); r.Code != http.StatusForbidden || r.code() != "editor_needs_database_role" {
		t.Fatalf("schema role: %d %s", r.Code, r.Body.String())
	}
	if r := e.do(http.MethodGet, path, nil, viewer); r.Code != http.StatusBadGateway {
		t.Fatalf("database role: %d %s", r.Code, r.Body.String())
	}
	// On MariaDB the role must cover the whole connection.
	maria := &data.Connection{ID: auth.NewID(), Name: "maria", Engine: "mariadb", Host: "127.0.0.1", Port: 1,
		TLSMode: "verify-full", Environment: data.EnvTest, CredentialMode: data.CredentialStored, Username: "app"}
	if err := e.st.CreateConnection(context.Background(), maria); err != nil {
		t.Fatal(err)
	}
	mariaDatabase := e.session(e.scopedUser("mdatabase", authz.Viewer, maria.ID, "shop", ""), true, false)
	if r := e.do(http.MethodGet, "/connections/"+maria.ID+"/completion?database=shop", nil, mariaDatabase); r.Code != http.StatusForbidden || r.code() != "editor_needs_connection_role" {
		t.Fatalf("database role on MariaDB: %d %s", r.Code, r.Body.String())
	}
}

func TestSQLCancelOnlyOwnQueries(t *testing.T) {
	e := newEnv(t)
	alice := e.user("alice", authz.Viewer)
	bob := e.session(e.user("bob", authz.Viewer), true, false)
	stopped := false
	e.a.running.Add("q1", &sqlexec.Running{UserID: alice.ID, Cancel: func() { stopped = true }})
	if r := e.do(http.MethodPost, "/sql/cancel", map[string]any{"query_id": "q1"}, bob); r.Code != http.StatusNotFound {
		t.Fatalf("someone else's query: %d %s", r.Code, r.Body.String())
	}
	if stopped {
		t.Fatal("bob stopped alice's query")
	}
	as := e.session(alice, true, false)
	if r := e.do(http.MethodPost, "/sql/cancel", map[string]any{"query_id": "q1"}, as); r.Code != http.StatusNoContent {
		t.Fatalf("own query: %d %s", r.Code, r.Body.String())
	}
	if !stopped {
		t.Fatal("the query was not stopped")
	}
}

func TestSavedQueriesAndHistoryArePrivate(t *testing.T) {
	e := newEnv(t)
	c := e.connection("main")
	alice := e.user("alice", authz.Viewer)
	as := e.session(alice, true, false)
	bs := e.session(e.user("bob", authz.Viewer), true, false)

	r := e.do(http.MethodPost, "/sql/saved", map[string]any{"name": "Top", "sql": "SELECT 1", "connection_id": c.ID, "database": "shop"}, as)
	if r.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", r.Code, r.Body.String())
	}
	var q data.SavedQuery
	r.json(&q)
	if r := e.do(http.MethodPost, "/sql/saved", map[string]any{"name": "Top", "sql": "SELECT 2"}, as); r.code() != "name_taken" {
		t.Fatalf("duplicate name: %d %s", r.Code, r.Body.String())
	}
	if r := e.do(http.MethodPost, "/sql/saved", map[string]any{"name": "Other", "sql": "SELECT 2"}, bs); r.Code != http.StatusCreated {
		t.Fatalf("the same name for another user is fine, and so is another name: %d %s", r.Code, r.Body.String())
	}
	if r := e.do(http.MethodPut, "/sql/saved/"+q.ID, map[string]any{"name": "Mine now", "sql": "SELECT 3"}, bs); r.Code != http.StatusNotFound {
		t.Fatalf("bob changed alice's query: %d %s", r.Code, r.Body.String())
	}
	if r := e.do(http.MethodDelete, "/sql/saved/"+q.ID, nil, bs); r.Code != http.StatusNotFound {
		t.Fatalf("bob deleted alice's query: %d %s", r.Code, r.Body.String())
	}
	var list []data.SavedQuery
	e.do(http.MethodGet, "/sql/saved", nil, bs).json(&list)
	if len(list) != 1 || list[0].Name != "Other" {
		t.Fatalf("bob sees %v", list)
	}
	if r := e.do(http.MethodPut, "/sql/saved/"+q.ID, map[string]any{"name": "Top", "sql": "SELECT 4"}, as); r.Code != http.StatusOK {
		t.Fatalf("update: %d %s", r.Code, r.Body.String())
	}
	hidden := e.connection("hidden")
	if r := e.do(http.MethodPost, "/sql/saved", map[string]any{"name": "x", "sql": "SELECT 1", "connection_id": hidden.ID}, e.session(e.scopedUser("carol", authz.Viewer, c.ID, "", ""), true, false)); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a saved query must not point at a hidden connection: %d %s", r.Code, r.Body.String())
	}

	if err := e.st.AddHistory(context.Background(), alice.ID, data.HistoryEntry{ConnectionID: c.ID, Database: "shop", SQL: "SELECT 1", Status: "success", ExecutedAt: e.clock}); err != nil {
		t.Fatal(err)
	}
	var hist []data.HistoryEntry
	e.do(http.MethodGet, "/sql/history", nil, bs).json(&hist)
	if len(hist) != 0 {
		t.Fatalf("bob sees alice's history: %v", hist)
	}
	e.do(http.MethodGet, "/sql/history?connection_id="+c.ID, nil, as).json(&hist)
	if len(hist) != 1 {
		t.Fatalf("alice's history: %v", hist)
	}
	if r := e.do(http.MethodDelete, "/sql/history", nil, as); r.Code != http.StatusNoContent {
		t.Fatalf("clear: %d", r.Code)
	}
	e.do(http.MethodGet, "/sql/history", nil, as).json(&hist)
	if len(hist) != 0 {
		t.Fatalf("history after clearing: %v", hist)
	}
}
