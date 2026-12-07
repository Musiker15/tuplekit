// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

// TestBackupHostPinning: with TLS the MariaDB client resolves the host name
// itself, so a name that the allow list only covers through an address
// range is refused for backups.
func TestBackupHostPinning(t *testing.T) {
	e := newEnv(t)
	e.a.allow, _ = driver.NewAllowList([]string{"127.0.0.0/8", "::1/128"})
	c := &data.Connection{ID: auth.NewID(), Name: "m", Engine: "mariadb", Host: "localhost", Port: 3306,
		TLSMode: "verify-full", Environment: data.EnvTest, CredentialMode: data.CredentialStored, Username: "app"}
	if err := e.st.CreateConnection(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	admin := e.session(e.user("ann", authz.Admin), true, true)
	r := e.do(http.MethodPost, "/connections/"+c.ID+"/backups", map[string]any{"database": "shop"}, admin)
	if r.Code != http.StatusBadGateway || r.code() != "host_not_allowed" {
		t.Fatalf("got %d %s", r.Code, r.Body.String())
	}
}
