// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"os"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

type specOperation struct {
	OperationID string            `yaml:"operationId"`
	Security    *[]map[string]any `yaml:"security"`
}

// TestOpenAPIMatchesRoutes keeps api/openapi.yaml and the route table in sync,
// so the generated TypeScript client always describes the real server.
func TestOpenAPIMatchesRoutes(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	methods := map[string]bool{"get": true, "post": true, "put": true, "patch": true, "delete": true}
	documented := map[string]specOperation{}
	for path, items := range spec.Paths {
		for method, node := range items {
			if !methods[method] {
				continue
			}
			var op specOperation
			if err := node.Decode(&op); err != nil {
				t.Fatal(err)
			}
			documented[strings.ToUpper(method)+" "+path] = op
		}
	}
	e := newEnv(t)
	var missing []string
	for _, rt := range e.a.Routes() {
		key := rt.Method + " " + rt.Path
		op, ok := documented[key]
		if !ok {
			missing = append(missing, key)
			continue
		}
		delete(documented, key)
		public := op.Security != nil && len(*op.Security) == 0
		if public != (rt.Access == Public) {
			t.Errorf("%s: public in spec = %v, public in route table = %v", key, public, rt.Access == Public)
		}
	}
	sort.Strings(missing)
	for _, m := range missing {
		t.Errorf("route %s is not documented in api/openapi.yaml", m)
	}
	for key := range documented {
		t.Errorf("api/openapi.yaml documents %s, which does not exist", key)
	}
}
