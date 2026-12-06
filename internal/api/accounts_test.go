// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Musiker15/tuplekit/internal/accounts"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/driver"
)

// TestAccountsNeedTheWholeConnection checks who may manage database
// accounts: a role with structure rights on the whole connection. The
// fixture database is unreachable, so a request that passes ends with 502.
func TestAccountsNeedTheWholeConnection(t *testing.T) {
	e := newEnv(t)
	conn := e.connection("main")
	other := e.connection("other")
	base := "/connections/" + conn.ID + "/accounts"
	cases := []struct {
		name string
		user func() sess
		want int
	}{
		{"developer on the connection", func() sess {
			return e.session(e.scopedUser("dev", authz.Developer, conn.ID, "", ""), true, true)
		}, http.StatusBadGateway},
		{"developer on one database", func() sess {
			return e.session(e.scopedUser("devdb", authz.Developer, conn.ID, "shop", ""), true, true)
		}, http.StatusForbidden},
		{"developer on one schema", func() sess {
			return e.session(e.scopedUser("devs", authz.Developer, conn.ID, "shop", "public"), true, true)
		}, http.StatusForbidden},
		{"editor on the connection", func() sess {
			return e.session(e.scopedUser("ed", authz.Editor, conn.ID, "", ""), true, true)
		}, http.StatusForbidden},
		{"developer on another connection", func() sess {
			return e.session(e.scopedUser("devo", authz.Developer, other.ID, "", ""), true, true)
		}, http.StatusNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := c.user()
			if r := e.do("GET", base, nil, s); r.Code != c.want {
				t.Fatalf("list: %d %s", r.Code, r.Body.String())
			}
			if r := e.do("POST", base+"/preview", sampleAccount, s); r.Code != c.want {
				t.Fatalf("preview: %d %s", r.Code, r.Body.String())
			}
		})
	}
	// Applying needs a fresh confirmation even for an allowed role.
	stale := e.session(e.scopedUser("devstale", authz.Developer, conn.ID, "", ""), true, false)
	if r := e.do("POST", base+"/apply", sampleAccount, stale); r.code() != "reauth_required" {
		t.Fatalf("apply without reauth: %d %s", r.Code, r.Body.String())
	}
}

func TestRedactHidesPasswordHashes(t *testing.T) {
	p := &accountPlan{res: accounts.Result{
		Pending: []driver.QuoteItem{{Kind: driver.QuoteLiteral, Value: "app"}, {Kind: driver.QuoteLiteral, Value: "*2470C0C06DEE"}},
		Secret:  []bool{false, true},
	}}
	err := p.redact(errors.New("syntax error near 'IDENTIFIED BY PASSWORD '*2470C0C06DEE'' for app"))
	if strings.Contains(err.Error(), "2470C0C06DEE") || !strings.Contains(err.Error(), "for app") {
		t.Fatalf("message %q", err.Error())
	}
}
