// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Musiker15/tuplekit/internal/audit"
	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/config"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
	_ "github.com/Musiker15/tuplekit/internal/driver/mariadb"
	_ "github.com/Musiker15/tuplekit/internal/driver/postgres"
	"github.com/Musiker15/tuplekit/internal/secrets"
	"github.com/Musiker15/tuplekit/internal/store"
)

const testOrigin = "https://tuplekit.test"

type env struct {
	t     *testing.T
	a     *API
	h     http.Handler
	st    *data.Store
	db    *sql.DB
	keys  *secrets.Keyring
	cfg   *config.Config
	clock time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	cfg := config.Default()
	cfg.PublicURL = testOrigin
	cfg.DataDir = t.TempDir()
	cfg.Connections.AllowedHosts = []string{"localhost", "127.0.0.0/8", "::1", "host.docker.internal", "db.example.com"}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	db, err := store.OpenMemory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	keys, _ := secrets.NewKeyring(secrets.GenerateKey())
	allow, _ := driver.NewAllowList(cfg.Connections.AllowedHosts)
	e := &env{t: t, st: data.New(db), db: db, keys: keys, cfg: &cfg, clock: time.Now().UTC().Truncate(time.Second)}
	a, err := New(context.Background(), Deps{
		Config: &cfg, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), DB: db, Keyring: keys,
		Audit: audit.New(db, true, nil), AllowList: allow, Now: func() time.Time { return e.clock },
	})
	if err != nil {
		t.Fatal(err)
	}
	e.a, e.h = a, a.Handler()
	return e
}

func (e *env) advance(d time.Duration) { e.clock = e.clock.Add(d) }

func (e *env) user(name string, roles ...authz.Role) *data.User {
	e.t.Helper()
	u := newUser(name, strings.ToUpper(name[:1])+name[1:], name+"@example.com")
	if err := e.st.CreateUser(context.Background(), u); err != nil {
		e.t.Fatal(err)
	}
	var as []authz.Assignment
	for _, r := range roles {
		as = append(as, authz.Assignment{ID: auth.NewID(), Role: r})
	}
	if err := e.st.ReplaceAssignments(context.Background(), u.ID, "local", as); err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e *env) setPassword(u *data.User, pw string) {
	e.t.Helper()
	h, err := auth.HashPassword(pw)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.st.SetPasswordHash(context.Background(), u.ID, h); err != nil {
		e.t.Fatal(err)
	}
}

type sess struct{ token, csrf string }

// session creates a session directly in the store.
func (e *env) session(u *data.User, secondFactor, reauth bool) sess {
	e.t.Helper()
	token := auth.NewToken()
	s := &data.Session{IDHash: auth.HashToken(token), PublicID: auth.NewID(), UserID: u.ID, CSRFToken: auth.NewToken(),
		AuthMethod: "password", SecondFactor: secondFactor, IP: "192.0.2.1", UserAgent: "test", CreatedAt: e.clock, LastSeenAt: e.clock}
	if reauth {
		s.ReauthAt = e.clock
	}
	if err := e.st.CreateSession(context.Background(), s); err != nil {
		e.t.Fatal(err)
	}
	return sess{token, s.CSRFToken}
}

type resp struct {
	*httptest.ResponseRecorder
	t *testing.T
}

func (r resp) json(v any) {
	r.t.Helper()
	if err := json.Unmarshal(r.Body.Bytes(), v); err != nil {
		r.t.Fatalf("decode %q: %v", r.Body.String(), err)
	}
}

func (r resp) code() string {
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(r.Body.Bytes(), &body)
	return body.Error.Code
}

func (r resp) cookie(name string) string {
	for _, c := range r.Result().Cookies() {
		if c.Name == name {
			return c.Value
		}
	}
	return ""
}

type reqOpt func(*http.Request)

func withOrigin(o string) reqOpt { return func(r *http.Request) { r.Header.Set("Origin", o) } }
func withCookie(n, v string) reqOpt {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: n, Value: v}) }
}
func withHeader(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }
func withRemote(a string) reqOpt    { return func(r *http.Request) { r.RemoteAddr = a } }

// do sends a request as the session s (zero value for anonymous).
func (e *env) do(method, path string, body any, s sess, opts ...reqOpt) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, path, rd)
	r.RemoteAddr = "192.0.2.1:5555"
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if isUnsafe(method) {
		r.Header.Set("Origin", testOrigin)
	}
	if s.token != "" {
		r.AddCookie(&http.Cookie{Name: SessionCookie, Value: s.token})
		r.Header.Set("X-CSRF-Token", s.csrf)
	}
	for _, o := range opts {
		o(r)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return resp{rec, e.t}
}

func (e *env) connection(name string) *data.Connection {
	e.t.Helper()
	c := &data.Connection{ID: auth.NewID(), Name: name, Engine: "postgres", Host: "127.0.0.1", Port: 1,
		TLSMode: "verify-full", Environment: data.EnvTest, CredentialMode: data.CredentialStored, Username: "app"}
	if err := e.st.CreateConnection(context.Background(), c); err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *env) auditCount() int {
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM audit_log`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}
