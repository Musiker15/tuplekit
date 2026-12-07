// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
)

// Personas of the role matrix. "nobody" is signed in but holds no role.
var personas = []string{"anonymous", "owner", "admin", "developer", "editor", "viewer", "auditor", "nobody"}

var (
	everyone      = personas
	signedIn      = []string{"owner", "admin", "developer", "editor", "viewer", "auditor", "nobody"}
	managers      = []string{"owner", "admin"}
	auditReaders  = []string{"owner", "admin", "auditor"}
	dataRoleUsers = []string{"owner", "admin", "developer", "editor", "viewer"}
	dataWriters   = []string{"owner", "admin", "developer", "editor"}
	designers     = []string{"owner", "admin", "developer"}
)

// expected lists, for every operation, the personas that must get through
// authorization. It is written by hand on purpose and does not read the
// route table, so a wrong entry in the route table makes this test fail.
var expected = map[string][]string{
	"meta.get":                        everyone,
	"session.get":                     everyone,
	"setup.complete":                  everyone,
	"auth.login":                      everyone,
	"auth.login_totp":                 everyone,
	"auth.passkey_begin":              everyone,
	"auth.passkey_finish":             everyone,
	"auth.oidc_start":                 everyone,
	"auth.oidc_callback":              everyone,
	"auth.invite_accept":              everyone,
	"auth.logout":                     signedIn,
	"auth.reauth_totp":                signedIn,
	"auth.reauth_passkey_begin":       signedIn,
	"auth.reauth_passkey_finish":      signedIn,
	"account.update":                  signedIn,
	"account.password":                signedIn,
	"account.passkeys_list":           signedIn,
	"account.passkey_register_begin":  signedIn,
	"account.passkey_register_finish": signedIn,
	"account.passkey_delete":          signedIn,
	"account.totp_begin":              signedIn,
	"account.totp_enable":             signedIn,
	"account.totp_disable":            signedIn,
	"account.recovery_codes":          signedIn,
	"account.sessions_list":           signedIn,
	"account.session_revoke":          signedIn,
	"users.list":                      managers,
	"users.create":                    managers,
	"users.update":                    managers,
	"users.delete":                    managers,
	"users.roles":                     managers,
	"users.invite":                    managers,
	"users.reset_second_factor":       managers,
	"connections.list":                signedIn,
	"connections.create":              managers,
	"connections.test_unsaved":        managers,
	"connections.get":                 dataRoleUsers,
	"connections.update":              managers,
	"connections.delete":              managers,
	"connections.test":                dataRoleUsers,
	"connections.credentials_set":     dataRoleUsers,
	"connections.credentials_delete":  dataRoleUsers,
	"explore.databases":               dataRoleUsers,
	"explore.schemas":                 dataRoleUsers,
	"explore.objects":                 dataRoleUsers,
	"data.columns":                    dataRoleUsers,
	"data.query":                      dataRoleUsers,
	"data.preview":                    dataWriters,
	"data.apply":                      dataWriters,
	"structure.get":                   dataRoleUsers,
	"ddl.preview":                     designers,
	"ddl.apply":                       designers,
	"explore.schema_objects":          dataRoleUsers,
	"explore.schema_object":           dataRoleUsers,
	"ddl.object_drop_preview":         designers,
	"ddl.object_drop_apply":           designers,
	"explore.definition_options":      designers,
	"ddl.definition_preview":          designers,
	"ddl.definition_apply":            designers,
	"ddl.object_action_preview":       designers,
	"ddl.object_action_apply":         designers,
	"explore.extensions":              dataRoleUsers,
	"ddl.extension_preview":           designers,
	"ddl.extension_apply":             designers,
	"explore.partitions":              dataRoleUsers,
	"accounts.list":                   designers,
	"accounts.grants":                 designers,
	"accounts.preview":                designers,
	"accounts.apply":                  designers,
	"backups.list":                    dataRoleUsers,
	"backups.create":                  designers,
	"backups.cancel":                  designers,
	"backups.download":                dataRoleUsers,
	"backups.delete":                  designers,
	"backups.restore":                 designers,
	"backups.test":                    designers,
	"backups.schedule_set":            designers,
	"backups.schedule_delete":         designers,
	"config.get":                      dataRoleUsers,
	"maintenance.preview":             designers,
	"maintenance.apply":               designers,
	"explore.row_security":            dataRoleUsers,
	"ddl.row_security_preview":        designers,
	"ddl.row_security_apply":          designers,
	"config.hba":                      dataRoleUsers,
	"config.preview":                  designers,
	"config.apply":                    designers,
	"server.sessions":                 designers,
	"server.stop":                     designers,
	"server.sizes":                    dataRoleUsers,
	"server.statements":               designers,
	"sql.run":                         dataRoleUsers,
	"sql.script":                      dataRoleUsers,
	"data.export":                     dataRoleUsers,
	"data.import":                     dataWriters,
	"sql.completion":                  dataRoleUsers,
	"sql.cancel":                      signedIn,
	"sql.history_list":                signedIn,
	"sql.history_clear":               signedIn,
	"sql.saved_list":                  signedIn,
	"sql.saved_create":                signedIn,
	"sql.saved_update":                signedIn,
	"sql.saved_delete":                signedIn,
	"audit.list":                      auditReaders,
	"audit.verify":                    auditReaders,
	"audit.export":                    auditReaders,
}

// hiddenAs404 are routes that answer "not found" instead of "forbidden",
// so they do not reveal that a connection exists.
var hiddenAs404 = map[string]bool{
	"connections.get": true, "connections.test": true,
	"connections.credentials_set": true, "connections.credentials_delete": true,
	"explore.databases": true, "explore.schemas": true, "explore.objects": true,
	"data.columns": true, "data.query": true, "data.preview": true, "data.apply": true,
	"sql.run": true, "sql.completion": true, "structure.get": true, "ddl.preview": true, "ddl.apply": true,
	"sql.script": true, "data.export": true, "data.import": true,
	"accounts.list": true, "accounts.grants": true, "accounts.preview": true, "accounts.apply": true,
	"server.sessions": true, "server.stop": true, "server.sizes": true, "server.statements": true,
	"explore.schema_objects": true, "explore.schema_object": true, "ddl.object_drop_preview": true, "ddl.object_drop_apply": true,
	"ddl.definition_preview": true, "ddl.definition_apply": true, "ddl.object_action_preview": true, "ddl.object_action_apply": true,
	"explore.definition_options": true,
	"config.get":                 true, "config.preview": true, "config.apply": true,
	"backups.list": true, "backups.create": true, "backups.cancel": true, "backups.download": true, "backups.delete": true,
	"backups.restore": true, "backups.test": true, "backups.schedule_set": true, "backups.schedule_delete": true,
	"maintenance.preview": true, "maintenance.apply": true,
	"explore.row_security": true, "ddl.row_security_preview": true, "ddl.row_security_apply": true, "config.hba": true,
	"explore.extensions": true, "ddl.extension_preview": true, "ddl.extension_apply": true, "explore.partitions": true,
}

// sampleQuery and sampleBody make requests that pass validation, so the
// permission check decides. The fixture database is unreachable; an allowed
// request ends with 502 there.
var sampleQuery = map[string]string{
	"explore.schemas":            "?database=shop",
	"explore.objects":            "?database=shop&schema=public",
	"data.columns":               "?database=shop&schema=public&table=t",
	"sql.completion":             "?database=shop&schema=public",
	"structure.get":              "?database=shop&schema=public&table=t",
	"data.export":                "?database=shop&schema=public&table=t&format=csv",
	"data.import":                "?database=shop&schema=public&table=t&format=json",
	"sql.script":                 "?database=shop&schema=public",
	"accounts.grants":            "?name=app",
	"explore.schema_objects":     "?database=shop&schema=public",
	"explore.schema_object":      "?database=shop&schema=public&kind=function&name=f",
	"explore.definition_options": "?database=shop&schema=public",
	"explore.extensions":         "?database=shop",
	"backups.list":               "?database=shop",
	"backups.schedule_delete":    "?database=shop",
	"explore.partitions":         "?database=shop&schema=public&table=t",
	"explore.row_security":       "?database=shop&schema=public&table=t",
}

var sampleBody = map[string]any{
	"data.query":                map[string]any{"database": "shop", "schema": "public", "table": "t"},
	"data.preview":              map[string]any{"database": "shop", "schema": "public", "table": "t", "changes": []any{map[string]any{"kind": "delete", "key": map[string]string{"id": "1"}}}},
	"data.apply":                map[string]any{"database": "shop", "schema": "public", "table": "t", "changes": []any{map[string]any{"kind": "delete", "key": map[string]string{"id": "1"}}}},
	"sql.run":                   map[string]any{"database": "shop", "schema": "public", "sql": "SELECT 1"},
	"sql.cancel":                map[string]any{"query_id": "q1"},
	"ddl.preview":               sampleCreate,
	"ddl.apply":                 sampleCreate,
	"accounts.preview":          sampleAccount,
	"accounts.apply":            sampleAccount,
	"server.stop":               map[string]any{"session_id": "123"},
	"ddl.object_drop_preview":   sampleDrop,
	"ddl.object_drop_apply":     sampleDrop,
	"ddl.definition_preview":    sampleDefinition,
	"ddl.definition_apply":      sampleDefinition,
	"ddl.object_action_preview": sampleAction,
	"ddl.object_action_apply":   sampleAction,
	"backups.create":            map[string]any{"database": "shop"},
	"backups.restore":           map[string]any{"database": "shop", "confirm": "shop"},
	"backups.schedule_set":      map[string]any{"database": "shop", "at_minute": 60, "weekday": -1, "keep": 3, "enabled": true},
	"maintenance.preview":       map[string]any{"database": "shop", "schema": "public", "table": "t", "operation": "analyze"},
	"maintenance.apply":         map[string]any{"database": "shop", "schema": "public", "table": "t", "operation": "analyze"},
	"ddl.row_security_preview":  map[string]any{"database": "shop", "schema": "public", "table": "t", "action": "enable"},
	"ddl.row_security_apply":    map[string]any{"database": "shop", "schema": "public", "table": "t", "action": "enable"},
	"config.preview":            map[string]any{"name": "work_mem", "value": "8MB"},
	"config.apply":              map[string]any{"name": "work_mem", "value": "8MB"},
	"ddl.extension_preview":     sampleExtension,
	"ddl.extension_apply":       sampleExtension,
	"sql.saved_create":          map[string]any{"name": "q", "sql": "SELECT 1"},
	"sql.saved_update":          map[string]any{"name": "q", "sql": "SELECT 1"},
}

var sampleDrop = map[string]any{"database": "shop", "schema": "public", "kind": "sequence", "name": "s"}

var sampleAction = map[string]any{"database": "shop", "schema": "public", "kind": "sequence", "name": "s", "action": "restart", "value": "1"}

var sampleDefinition = map[string]any{"database": "shop", "schema": "public", "kind": "function",
	"routine": map[string]any{"name": "f", "returns": map[string]any{"kind": "type", "type": "integer"},
		"language": "sql", "volatility": "volatile", "security": "invoker", "parallel": "unsafe", "body": "SELECT 1"}}

var sampleExtension = map[string]any{"database": "shop", "action": "install", "name": "hstore"}

var sampleAccount = map[string]any{"change": map[string]any{"account": map[string]any{"name": "app"}, "drop": true}}

var sampleCreate = map[string]any{"database": "shop", "schema": "public",
	"change": map[string]any{"create": map[string]any{"name": "t", "columns": []any{map[string]any{"name": "id", "type": "integer"}}}}}

var denialCodes = map[string]bool{
	"unauthorized": true, "forbidden": true, "csrf_failed": true,
	"mfa_required": true, "mfa_setup_required": true, "reauth_required": true,
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestRoleMatrix(t *testing.T) {
	probe := newEnv(t)
	routes := probe.a.Routes()

	// Every route has an expectation and every expectation a route.
	seen := map[string]bool{}
	for _, rt := range routes {
		if _, ok := expected[rt.Op]; !ok {
			t.Errorf("route %s %s (%s) has no entry in the role matrix", rt.Method, rt.Path, rt.Op)
		}
		if seen[rt.Op] {
			t.Errorf("operation %s is used twice", rt.Op)
		}
		seen[rt.Op] = true
	}
	for op := range expected {
		if !seen[op] {
			t.Errorf("matrix entry %s has no route", op)
		}
	}

	// The router serves exactly the routes of the table.
	var served []string
	_ = chi.Walk(probe.h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		served = append(served, method+" "+route)
		return nil
	})
	var declared []string
	for _, rt := range routes {
		declared = append(declared, rt.Method+" "+rt.Path)
	}
	sort.Strings(served)
	sort.Strings(declared)
	if strings.Join(served, "\n") != strings.Join(declared, "\n") {
		t.Errorf("router and route table differ:\nrouter:\n%s\ntable:\n%s", strings.Join(served, "\n"), strings.Join(declared, "\n"))
	}

	for _, rt := range routes {
		for _, persona := range personas {
			t.Run(rt.Op+"/"+persona, func(t *testing.T) {
				e := newEnv(t)
				target := e.user("target", authz.Viewer)
				conn := e.connection("main")
				path := strings.NewReplacer("{id}", "x").Replace(rt.Path)
				if strings.HasPrefix(rt.Path, "/users/{id}") {
					path = strings.Replace(rt.Path, "{id}", target.ID, 1)
				}
				if strings.HasPrefix(rt.Path, "/connections/{id}") {
					path = strings.Replace(rt.Path, "{id}", conn.ID, 1)
				}
				if strings.Contains(path, "{backup}") {
					b := &data.Backup{ID: "b1", ConnectionID: conn.ID, Database: "shop", Engine: "postgres", Status: data.JobDone,
						CreatedBy: "x", StartedAt: time.Now(), File: conn.ID + "/b1.tkbk", FileKey: []byte("x")}
					if err := e.st.CreateBackup(context.Background(), b); err != nil {
						t.Fatal(err)
					}
					path = strings.Replace(path, "{backup}", b.ID, 1)
				}
				var s sess
				if persona != "anonymous" {
					var roles []authz.Role
					if persona != "nobody" {
						roles = append(roles, authz.Role(persona))
					}
					u := e.user("me-"+persona, roles...)
					s = e.session(u, true, true)
				}
				var body any
				if isUnsafe(rt.Method) {
					body = map[string]any{}
				}
				if b, ok := sampleBody[rt.Op]; ok {
					body = b
				}
				path += sampleQuery[rt.Op]
				r := e.do(rt.Method, path, body, s)
				code := r.code()
				denied := denialCodes[code] || (hiddenAs404[rt.Op] && r.Code == http.StatusNotFound)
				want := contains(expected[rt.Op], persona)
				if want && denied {
					t.Errorf("%s must be allowed for %s, got %d %s", rt.Op, persona, r.Code, r.Body.String())
				}
				if !want && !denied {
					t.Errorf("%s must be denied for %s, got %d %s", rt.Op, persona, r.Code, r.Body.String())
				}
				// 502 is the honest answer when the fixture database is unreachable.
				if r.Code >= 500 && r.Code != http.StatusBadGateway {
					t.Errorf("%s as %s: server error %s", rt.Op, persona, r.Body.String())
				}
				if e.auditCount() != 1 {
					t.Errorf("%s as %s: expected exactly one audit entry, got %d", rt.Op, persona, e.auditCount())
				}
			})
		}
	}
}
