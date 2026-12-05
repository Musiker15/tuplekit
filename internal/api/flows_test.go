// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
)

func TestSetupFlow(t *testing.T) {
	e := newEnv(t)
	e.a.SetupToken("setup-token-123")
	var s sessionResponse
	e.do("GET", "/session", nil, sess{}).json(&s)
	if !s.SetupRequired || s.Authenticated {
		t.Fatalf("expected setup_required: %+v", s)
	}
	body := map[string]string{"token": "wrong", "username": "root", "display_name": "Root", "password": "a long password 1"}
	if r := e.do("POST", "/setup", body, sess{}); r.code() != "invalid_setup_token" {
		t.Fatalf("wrong token: %d %s", r.Code, r.Body.String())
	}
	body["token"] = "setup-token-123"
	body["password"] = "short"
	if r := e.do("POST", "/setup", body, sess{}); r.code() != "validation_failed" {
		t.Fatalf("weak password: %s", r.Body.String())
	}
	body["password"] = "a long password 1"
	r := e.do("POST", "/setup", body, sess{})
	if r.Code != http.StatusCreated {
		t.Fatalf("setup: %d %s", r.Code, r.Body.String())
	}
	token := r.cookie(SessionCookie)
	if token == "" {
		t.Fatal("no session cookie")
	}
	for _, c := range r.Result().Cookies() {
		if c.Name == SessionCookie && (!c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/") {
			t.Fatalf("cookie flags: %+v", c)
		}
	}
	e.do("GET", "/session", nil, sess{token: token}).json(&s)
	if !s.Authenticated || s.State != StateMFASetupRequired || s.SetupRequired {
		t.Fatalf("owner must set up a second factor first: %+v", s)
	}
	if r := e.do("GET", "/users", nil, sess{token: token, csrf: s.CSRFToken}); r.code() != "mfa_setup_required" {
		t.Fatalf("users without second factor: %s", r.Body.String())
	}
	if r := e.do("POST", "/account/totp/begin", map[string]any{}, sess{token: token, csrf: s.CSRFToken}); r.Code != 200 {
		t.Fatalf("enrollment must be allowed: %s", r.Body.String())
	}
	if r := e.do("POST", "/setup", body, sess{}); r.code() != "setup_not_available" {
		t.Fatalf("second setup: %s", r.Body.String())
	}
}

func TestPasswordAndTOTPLogin(t *testing.T) {
	e := newEnv(t)
	u := e.user("alice", authz.Admin)
	e.setPassword(u, "correct horse battery")
	secret, _, _ := auth.NewTOTPKey("Tuplekit", "alice")
	blob, _ := e.keys.Encrypt(data.AADUserTOTP(u.ID), []byte(secret))
	if err := e.st.SetTOTP(context.Background(), u.ID, blob, 0); err != nil {
		t.Fatal(err)
	}

	r := e.do("POST", "/auth/login", map[string]string{"username": "alice", "password": "wrong password!"}, sess{})
	if r.code() != "invalid_credentials" {
		t.Fatalf("wrong password: %s", r.Body.String())
	}
	r = e.do("POST", "/auth/login", map[string]string{"username": "ALICE", "password": "correct horse battery"}, sess{})
	if !strings.Contains(r.Body.String(), "totp_required") || r.cookie(SessionCookie) != "" {
		t.Fatalf("password alone must not create a session: %s", r.Body.String())
	}
	flowCookie := r.cookie(FlowCookie)
	if r := e.do("POST", "/auth/login/totp", map[string]string{"code": "000000"}, sess{}, withCookie(FlowCookie, flowCookie)); r.code() != "totp_invalid" {
		t.Fatalf("wrong code: %s", r.Body.String())
	}
	code, _ := auth.TOTPCode(secret, e.clock)
	r = e.do("POST", "/auth/login/totp", map[string]string{"code": code}, sess{}, withCookie(FlowCookie, flowCookie))
	if r.Code != 200 || r.cookie(SessionCookie) == "" {
		t.Fatalf("totp login: %d %s", r.Code, r.Body.String())
	}
	var s sessionResponse
	e.do("GET", "/session", nil, sess{token: r.cookie(SessionCookie)}).json(&s)
	if s.State != StateActive || !contains(s.Permissions, "users.manage") {
		t.Fatalf("admin with TOTP must be active: %+v", s)
	}

	// The same code cannot be used for a second sign-in.
	r = e.do("POST", "/auth/login", map[string]string{"username": "alice", "password": "correct horse battery"}, sess{})
	r = e.do("POST", "/auth/login/totp", map[string]string{"code": code}, sess{}, withCookie(FlowCookie, r.cookie(FlowCookie)))
	if r.code() != "totp_invalid" {
		t.Fatalf("replayed code accepted: %s", r.Body.String())
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t)
	u := e.user("bob", authz.Viewer)
	e.setPassword(u, "correct horse battery")
	for i := 0; i < 10; i++ {
		e.do("POST", "/auth/login", map[string]string{"username": "bob", "password": "wrong password!"}, sess{})
	}
	r := e.do("POST", "/auth/login", map[string]string{"username": "bob", "password": "correct horse battery"}, sess{})
	if r.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after 10 failures, got %d %s", r.Code, r.Body.String())
	}
	e.advance(16 * time.Minute)
	e.a.userLimit = auth.NewLimiter(10, 15*time.Minute) // the limiter uses the real clock
	if r := e.do("POST", "/auth/login", map[string]string{"username": "bob", "password": "correct horse battery"}, sess{}); r.Code != 200 {
		t.Fatalf("login after the window: %d %s", r.Code, r.Body.String())
	}
}

func TestCSRFAndOrigin(t *testing.T) {
	e := newEnv(t)
	s := e.session(e.user("carol", authz.Owner), true, true)
	if r := e.do("PATCH", "/account", map[string]string{"display_name": "C"}, sess{token: s.token}); r.code() != "csrf_failed" {
		t.Fatalf("missing CSRF token: %s", r.Body.String())
	}
	if r := e.do("PATCH", "/account", map[string]string{"display_name": "C"}, s, withOrigin("https://evil.example")); r.code() != "csrf_failed" {
		t.Fatalf("foreign origin: %s", r.Body.String())
	}
	if r := e.do("POST", "/auth/login", map[string]string{"username": "x", "password": "y"}, sess{}, withOrigin("https://evil.example")); r.code() != "csrf_failed" {
		t.Fatalf("foreign origin on login: %s", r.Body.String())
	}
	noOrigin := func(r *http.Request) { r.Header.Del("Origin"); r.Header.Set("Sec-Fetch-Site", "same-origin") }
	if r := e.do("PATCH", "/account", map[string]string{"display_name": "C"}, s, noOrigin); r.Code != http.StatusNoContent {
		t.Fatalf("same-origin fetch without Origin header: %d %s", r.Code, r.Body.String())
	}
	if r := e.do("PATCH", "/account", map[string]string{"display_name": "C"}, s); r.Code != http.StatusNoContent {
		t.Fatalf("valid request: %d %s", r.Code, r.Body.String())
	}
}

func TestReauthRequiredForDangerousActions(t *testing.T) {
	e := newEnv(t)
	owner := e.user("olga", authz.Owner)
	s := e.session(owner, true, false)
	victim := e.user("victor", authz.Viewer)
	if r := e.do("DELETE", "/users/"+victim.ID, nil, s); r.code() != "reauth_required" {
		t.Fatalf("delete without reauth: %s", r.Body.String())
	}
	fresh := e.session(owner, true, true)
	e.advance(6 * time.Minute)
	if r := e.do("DELETE", "/users/"+victim.ID, nil, fresh); r.code() != "reauth_required" {
		t.Fatalf("reauth older than the window: %s", r.Body.String())
	}
	fresh = e.session(owner, true, true)
	if r := e.do("DELETE", "/users/"+victim.ID, nil, fresh); r.Code != http.StatusNoContent {
		t.Fatalf("delete with fresh reauth: %d %s", r.Code, r.Body.String())
	}
}

func TestMFARequiredBlocksEnrollment(t *testing.T) {
	e := newEnv(t)
	admin := e.user("adam", authz.Admin)
	// The admin has a passkey but signed in with the password only.
	if err := e.st.AddPasskey(context.Background(), &data.Passkey{ID: []byte("cred"), UserID: admin.ID, Name: "key", Credential: "{}"}); err != nil {
		t.Fatal(err)
	}
	s := e.session(admin, false, false)
	for _, path := range []string{"/account/passkeys/begin", "/account/totp/begin"} {
		if r := e.do("POST", path, map[string]any{}, s); r.code() != "mfa_required" {
			t.Fatalf("%s must wait for the second factor: %s", path, r.Body.String())
		}
	}
	if r := e.do("GET", "/users", nil, s); r.code() != "mfa_required" {
		t.Fatalf("users: %s", r.Body.String())
	}
	// A viewer without second factor is fully signed in.
	v := e.session(e.user("vera", authz.Viewer), false, false)
	if r := e.do("GET", "/connections", nil, v); r.Code != 200 {
		t.Fatalf("viewer: %d %s", r.Code, r.Body.String())
	}
}

func TestSessionTimeouts(t *testing.T) {
	e := newEnv(t)
	s := e.session(e.user("ida", authz.Viewer), false, false)
	e.advance(29 * time.Minute)
	if r := e.do("GET", "/connections", nil, s); r.Code != 200 {
		t.Fatalf("within idle timeout: %d", r.Code)
	}
	e.advance(31 * time.Minute)
	if r := e.do("GET", "/connections", nil, s); r.code() != "unauthorized" {
		t.Fatalf("idle session must expire: %s", r.Body.String())
	}
	s = e.session(e.user("abs", authz.Viewer), false, false)
	for i := 0; i < 26; i++ {
		e.advance(29 * time.Minute)
		e.do("GET", "/connections", nil, s)
	}
	if r := e.do("GET", "/connections", nil, s); r.code() != "unauthorized" {
		t.Fatalf("session older than 12 hours must expire: %s", r.Body.String())
	}
}

func TestDisabledUserLosesSession(t *testing.T) {
	e := newEnv(t)
	owner := e.session(e.user("o", authz.Owner), true, true)
	u := e.user("dave", authz.Viewer)
	s := e.session(u, false, false)
	disabled := true
	if r := e.do("PATCH", "/users/"+u.ID, map[string]any{"disabled": disabled}, owner); r.Code != 200 {
		t.Fatalf("disable: %d %s", r.Code, r.Body.String())
	}
	if r := e.do("GET", "/connections", nil, s); r.code() != "unauthorized" {
		t.Fatalf("disabled user still signed in: %s", r.Body.String())
	}
}

func TestOwnerProtection(t *testing.T) {
	e := newEnv(t)
	owner := e.user("owen", authz.Owner)
	os := e.session(owner, true, true)
	admin := e.session(e.user("ada", authz.Admin), true, true)

	if r := e.do("PUT", "/users/"+owner.ID+"/roles", map[string]any{"roles": []map[string]string{{"role": "viewer"}}}, os); r.code() != "last_owner" {
		t.Fatalf("last owner demoted: %s", r.Body.String())
	}
	if r := e.do("DELETE", "/users/"+owner.ID, nil, admin); r.code() != "cannot_modify_owner" {
		t.Fatalf("admin deleted owner: %s", r.Body.String())
	}
	target := e.user("tom", authz.Viewer)
	if r := e.do("PUT", "/users/"+target.ID+"/roles", map[string]any{"roles": []map[string]string{{"role": "owner"}}}, admin); r.code() != "cannot_modify_owner" {
		t.Fatalf("admin granted owner: %s", r.Body.String())
	}
	if r := e.do("PUT", "/users/"+target.ID+"/roles", map[string]any{"roles": []map[string]string{{"role": "admin", "connection_id": "x"}}}, os); r.code() != "validation_failed" {
		t.Fatalf("scoped admin accepted: %s", r.Body.String())
	}
	if r := e.do("PATCH", "/users/"+owner.ID, map[string]any{"disabled": true}, os); r.code() != "cannot_modify_self" {
		t.Fatalf("owner disabled self: %s", r.Body.String())
	}
}

func TestInviteFlow(t *testing.T) {
	e := newEnv(t)
	owner := e.session(e.user("own", authz.Owner), true, true)
	r := e.do("POST", "/users", map[string]any{"username": "newbie", "display_name": "New", "email": "n@example.com",
		"roles": []map[string]string{{"role": "viewer"}}}, owner)
	if r.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", r.Code, r.Body.String())
	}
	var inv inviteView
	r.json(&inv)
	_, token, ok := strings.Cut(inv.InviteURL, "#")
	if !ok || !strings.HasPrefix(inv.InviteURL, testOrigin+"/invite#") {
		t.Fatalf("invite url %q", inv.InviteURL)
	}
	if r := e.do("POST", "/auth/invite/accept", map[string]string{"token": "nope", "password": "a long password 1"}, sess{}); r.code() != "invite_invalid" {
		t.Fatalf("bad token: %s", r.Body.String())
	}
	r = e.do("POST", "/auth/invite/accept", map[string]string{"token": token, "password": "a long password 1"}, sess{})
	if r.Code != 200 || r.cookie(SessionCookie) == "" {
		t.Fatalf("accept: %d %s", r.Code, r.Body.String())
	}
	if r := e.do("POST", "/auth/invite/accept", map[string]string{"token": token, "password": "a long password 2"}, sess{}); r.code() != "invite_invalid" {
		t.Fatalf("invite used twice: %s", r.Body.String())
	}
	if r := e.do("POST", "/auth/login", map[string]string{"username": "newbie", "password": "a long password 1"}, sess{}); r.Code != 200 {
		t.Fatalf("login with new password: %s", r.Body.String())
	}
}

func TestConnectionsKeepPasswordsSecret(t *testing.T) {
	e := newEnv(t)
	admin := e.session(e.user("ann", authz.Admin), true, true)
	r := e.do("POST", "/connections", map[string]any{"name": "Prod DB", "engine": "postgres", "host": "db.example.com",
		"username": "app", "password": "very-secret-pw", "environment": "production"}, admin)
	if r.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", r.Code, r.Body.String())
	}
	if strings.Contains(r.Body.String(), "very-secret-pw") {
		t.Fatal("password returned to the browser")
	}
	var v connectionView
	r.json(&v)
	if !v.HasPassword || v.Port != 5432 || v.TLSMode != "verify-full" {
		t.Fatalf("defaults: %+v", v)
	}
	var blob []byte
	if err := e.db.QueryRow(`SELECT secret FROM connections WHERE id = ?`, v.ID).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("very-secret-pw")) {
		t.Fatal("password stored in plain text")
	}
	if pw, err := e.keys.Decrypt(data.AADConnection(v.ID), blob); err != nil || string(pw) != "very-secret-pw" {
		t.Fatalf("decrypt: %v", err)
	}
	for _, path := range []string{"/connections", "/connections/" + v.ID} {
		if body := e.do("GET", path, nil, admin).Body.String(); strings.Contains(body, "very-secret-pw") || strings.Contains(body, "secret\"") {
			t.Fatalf("%s leaks the password: %s", path, body)
		}
	}
	if r := e.do("POST", "/connections", map[string]any{"name": "x", "engine": "postgres", "host": "169.254.169.254", "username": "a"}, admin); r.code() != "host_not_allowed" {
		t.Fatalf("host outside the allow list: %s", r.Body.String())
	}
	if r := e.do("POST", "/connections", map[string]any{"name": "y", "engine": "mysql", "host": "localhost", "username": "a"}, admin); r.code() != "validation_failed" {
		t.Fatalf("unknown engine: %s", r.Body.String())
	}
	// A connection-scoped viewer sees only that connection.
	other := e.connection("Other")
	viewer := e.user("val")
	_ = e.st.ReplaceAssignments(context.Background(), viewer.ID, "local", []authz.Assignment{{ID: "r", Role: authz.Viewer, ConnectionID: other.ID}})
	vs := e.session(viewer, false, false)
	var list []connectionView
	e.do("GET", "/connections", nil, vs).json(&list)
	if len(list) != 1 || list[0].ID != other.ID || list[0].Level != "read" {
		t.Fatalf("scoped viewer sees %+v", list)
	}
	if r := e.do("GET", "/connections/"+v.ID, nil, vs); r.Code != http.StatusNotFound {
		t.Fatalf("hidden connection: %d", r.Code)
	}
}

func TestClientIPFromTrustedProxy(t *testing.T) {
	e := newEnv(t)
	r := e.do("GET", "/meta", nil, sess{}, withRemote("127.0.0.1:4000"), withHeader("X-Forwarded-For", "203.0.113.7, 127.0.0.1"))
	if r.Code != 200 {
		t.Fatal(r.Code)
	}
	e.do("GET", "/meta", nil, sess{}, withRemote("198.51.100.9:4000"), withHeader("X-Forwarded-For", "203.0.113.8"))
	var ips []string
	rows, err := e.db.Query(`SELECT ip FROM audit_log ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var ip string
		_ = rows.Scan(&ip)
		ips = append(ips, ip)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(ips) != 2 || ips[0] != "203.0.113.7" || ips[1] != "198.51.100.9" {
		t.Fatalf("client IPs %v: forwarded header must only count from trusted proxies", ips)
	}
}

func TestAuditRecordsDenials(t *testing.T) {
	e := newEnv(t)
	s := e.session(e.user("eve", authz.Viewer), false, false)
	e.do("GET", "/users", nil, s)
	var action, result, user string
	if err := e.db.QueryRow(`SELECT action, result, username FROM audit_log ORDER BY seq DESC LIMIT 1`).Scan(&action, &result, &user); err != nil {
		t.Fatal(err)
	}
	if action != "users.list" || result != "denied" || user != "eve" {
		t.Fatalf("audit entry %s %s %s", action, result, user)
	}
}

func TestTLSWithoutVerificationIsRejected(t *testing.T) {
	e := newEnv(t)
	admin := e.session(e.user("tls", authz.Admin), true, true)
	r := e.do("POST", "/connections", map[string]any{"name": "x", "engine": "postgres", "host": "db.example.com",
		"username": "a", "tls_mode": "require"}, admin)
	if r.code() != "validation_failed" {
		t.Fatalf("a TLS mode without certificate checks must be rejected: %s", r.Body.String())
	}
}
