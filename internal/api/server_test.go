// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
)

// TestServerOverviewRules checks who may see and stop sessions and that a
// production connection needs a fresh confirmation to stop one. The fixture
// database is unreachable, so a request that passes ends with 502.
func TestServerOverviewRules(t *testing.T) {
	e := newEnv(t)
	conn := e.connection("main")
	base := "/connections/" + conn.ID + "/server"
	dev := e.session(e.scopedUser("dev", authz.Developer, conn.ID, "", ""), true, true)
	devDB := e.session(e.scopedUser("devdb", authz.Developer, conn.ID, "shop", ""), true, true)
	viewer := e.session(e.scopedUser("vic", authz.Viewer, conn.ID, "shop", ""), true, true)

	for _, c := range []struct {
		name string
		s    sess
		want int
	}{{"developer on the connection", dev, http.StatusBadGateway}, {"developer on one database", devDB, http.StatusForbidden},
		{"viewer", viewer, http.StatusForbidden}} {
		if r := e.do("GET", base+"/sessions", nil, c.s); r.Code != c.want {
			t.Errorf("sessions, %s: %d %s", c.name, r.Code, r.Body.String())
		}
		if r := e.do("POST", base+"/sessions/stop", map[string]any{"session_id": "42"}, c.s); r.Code != c.want {
			t.Errorf("stop, %s: %d %s", c.name, r.Code, r.Body.String())
		}
	}
	// Sizes are for everyone who can see a database.
	if r := e.do("GET", base+"/sizes", nil, viewer); r.Code != http.StatusBadGateway {
		t.Errorf("sizes, viewer: %d %s", r.Code, r.Body.String())
	}
	for _, bad := range []string{"", "0", "-3", "1 OR 1=1", "1234567890123456789"} {
		if r := e.do("POST", base+"/sessions/stop", map[string]any{"session_id": bad}, dev); r.Code != http.StatusUnprocessableEntity {
			t.Errorf("session id %q: %d %s", bad, r.Code, r.Body.String())
		}
	}

	// On a production connection, stopping needs a fresh confirmation.
	conn.Environment = data.EnvProduction
	if err := e.st.UpdateConnection(context.Background(), conn); err != nil {
		t.Fatal(err)
	}
	stale := e.session(e.scopedUser("stale", authz.Developer, conn.ID, "", ""), true, false)
	if r := e.do("POST", base+"/sessions/stop", map[string]any{"session_id": "42"}, stale); r.code() != "reauth_required" {
		t.Errorf("production without reauth: %d %s", r.Code, r.Body.String())
	}
	if r := e.do("POST", base+"/sessions/stop", map[string]any{"session_id": "42"}, dev); r.Code != http.StatusBadGateway {
		t.Errorf("production with reauth: %d %s", r.Code, r.Body.String())
	}
}
