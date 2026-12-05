// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/store"
	"github.com/Musiker15/tuplekit/internal/version"
)

func (a *API) getMeta(w http.ResponseWriter, _ *http.Request, _ *Req) error {
	writeJSON(w, http.StatusOK, map[string]string{
		"version": version.Version, "commit": version.Commit, "source_url": version.SourceLink(),
	})
	return nil
}

type sessionUser struct {
	ID          string             `json:"id"`
	Username    string             `json:"username"`
	DisplayName string             `json:"display_name"`
	Email       string             `json:"email"`
	Locale      string             `json:"locale"`
	Roles       []authz.Assignment `json:"roles"`
	HasPassword bool               `json:"has_password"`
	HasTOTP     bool               `json:"has_totp"`
	Passkeys    int                `json:"passkeys"`
	OIDC        bool               `json:"oidc"`
}

type sessionResponse struct {
	Authenticated bool         `json:"authenticated"`
	SetupRequired bool         `json:"setup_required"`
	OIDC          oidcInfo     `json:"oidc"`
	State         string       `json:"state,omitempty"`
	CSRFToken     string       `json:"csrf_token,omitempty"`
	User          *sessionUser `json:"user,omitempty"`
	Permissions   []string     `json:"permissions"`
	ReauthUntil   *time.Time   `json:"reauth_until,omitempty"`
	ExpiresAt     *time.Time   `json:"expires_at,omitempty"`
}

type oidcInfo struct {
	Enabled     bool   `json:"enabled"`
	DisplayName string `json:"display_name,omitempty"`
}

func (a *API) setupRequired() bool {
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	return a.setupHash != nil
}

func (a *API) getSession(w http.ResponseWriter, r *http.Request, rc *Req) error {
	resp := sessionResponse{SetupRequired: a.setupRequired(), Permissions: []string{}}
	if a.cfg.OIDC.Enabled {
		resp.OIDC = oidcInfo{Enabled: true, DisplayName: a.cfg.OIDC.DisplayName}
	}
	if rc.Session != nil {
		su, err := a.sessionUser(r.Context(), rc.User, rc.Principal)
		if err != nil {
			return err
		}
		resp.Authenticated, resp.State, resp.CSRFToken, resp.User = true, rc.State, rc.Session.CSRFToken, su
		if rc.State == StateActive {
			for _, p := range []authz.Permission{authz.ManageUsers, authz.ManageConnections, authz.ReadAudit} {
				if rc.Principal.Can(p) {
					resp.Permissions = append(resp.Permissions, string(p))
				}
			}
		}
		if a.reauthValid(rc.Session) {
			t := rc.Session.ReauthAt.Add(a.cfg.Session.ReauthWindow.Duration)
			resp.ReauthUntil = &t
		}
		idle := rc.Session.LastSeenAt.Add(a.cfg.Session.IdleTimeout.Duration)
		abs := rc.Session.CreatedAt.Add(a.cfg.Session.AbsoluteTimeout.Duration)
		if abs.Before(idle) {
			idle = abs
		}
		resp.ExpiresAt = &idle
	}
	writeJSON(w, http.StatusOK, resp)
	return nil
}

func (a *API) sessionUser(ctx context.Context, u *data.User, p authz.Principal) (*sessionUser, error) {
	n, err := a.data.CountPasskeys(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	return &sessionUser{
		ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Email: u.Email, Locale: u.Locale,
		Roles: p.Assignments, HasPassword: u.PasswordHash != "", HasTOTP: u.HasTOTP(), Passkeys: n, OIDC: u.OIDCIssuer != "",
	}, nil
}

func (a *API) rateLimited(keys ...string) *Error {
	for _, k := range keys {
		var ok bool
		var wait time.Duration
		if strings.HasPrefix(k, "ip:") {
			ok, wait = a.ipLimit.Allowed(k)
		} else {
			ok, wait = a.userLimit.Allowed(k)
		}
		if !ok {
			e := errorf(http.StatusTooManyRequests, "rate_limited", "too many failed attempts; try again in %d seconds", int(wait.Seconds())+1)
			return e
		}
	}
	return nil
}

func (a *API) fail(keys ...string) {
	for _, k := range keys {
		if strings.HasPrefix(k, "ip:") {
			a.ipLimit.Fail(k)
		} else {
			a.userLimit.Fail(k)
		}
	}
}

func userKey(name string) string { return "user:" + strings.ToLower(strings.TrimSpace(name)) }

func usernameRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-@", r)
}

func validUsername(s string) bool {
	if len(s) < 2 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if !usernameRune(r) {
			return false
		}
	}
	return true
}

func checkUserFields(username, displayName, email string) error {
	if !validUsername(username) {
		return invalid("username", "user name must have 2 to 64 characters: letters, digits, . _ - @")
	}
	if displayName == "" || len(displayName) > 100 {
		return invalid("display_name", "display name must have 1 to 100 characters")
	}
	if len(email) > 254 || (email != "" && !strings.Contains(email, "@")) {
		return invalid("email", "email address is not valid")
	}
	return nil
}

func newUser(username, displayName, email string) *data.User {
	return &data.User{
		ID: auth.NewID(), Username: username, DisplayName: displayName, Email: email,
		WebAuthnID: auth.RandomBytes(32),
	}
}

type setupRequest struct {
	Token       string `json:"token"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Password    string `json:"password"`
}

func (a *API) postSetup(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req setupRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	ipKey := "ip:" + rc.IP
	if e := a.rateLimited(ipKey); e != nil {
		return e
	}
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	if a.setupHash == nil {
		return errorf(http.StatusConflict, "setup_not_available", "setup was already completed")
	}
	if subtle.ConstantTimeCompare(auth.HashToken(strings.TrimSpace(req.Token)), a.setupHash) != 1 {
		a.fail(ipKey)
		return errorf(http.StatusForbidden, "invalid_setup_token", "the setup token is wrong")
	}
	if err := checkUserFields(req.Username, req.DisplayName, ""); err != nil {
		return err
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		return invalid("password", "%v", err)
	}
	u := newUser(req.Username, req.DisplayName, "")
	u.PasswordHash = hash
	if err := a.data.CreateUser(r.Context(), u); err != nil {
		return err
	}
	if err := a.data.ReplaceAssignments(r.Context(), u.ID, "local", []authz.Assignment{{ID: auth.NewID(), Role: authz.Owner}}); err != nil {
		return err
	}
	a.setupHash = nil
	rc.Target = "user:" + u.Username
	if err := a.startSession(w, r, rc, u, "password", false); err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, map[string]string{"status": "ok"})
	return nil
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (a *API) postLogin(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req loginRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	rc.AuditUsername = truncate(req.Username, 64)
	ipKey, uKey := "ip:"+rc.IP, userKey(req.Username)
	if e := a.rateLimited(ipKey, uKey); e != nil {
		return e
	}
	u, err := a.data.UserByUsername(r.Context(), req.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	hash := ""
	if u != nil {
		hash = u.PasswordHash
	}
	if !auth.VerifyPassword(hash, req.Password) || u == nil || u.Disabled {
		a.fail(ipKey, uKey)
		return errInvalidCreds
	}
	rc.AuditUserID = u.ID
	if u.HasTOTP() {
		a.startBrowserFlow(w, "login_totp", u.ID)
		writeJSON(w, http.StatusOK, map[string]string{"status": "totp_required"})
		return nil
	}
	a.userLimit.Reset(uKey)
	if err := a.startSession(w, r, rc, u, "password", false); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}

type codeRequest struct {
	Code string `json:"code"`
}

// checkSecondFactorCode accepts a TOTP code or an unused recovery code.
func (a *API) checkSecondFactorCode(ctx context.Context, u *data.User, code string) (bool, error) {
	code = strings.TrimSpace(code)
	if len(code) == 6 && u.HasTOTP() {
		secret, err := a.keys.Decrypt(data.AADUserTOTP(u.ID), u.TOTPSecret)
		if err != nil {
			return false, err
		}
		step, ok := auth.VerifyTOTP(string(secret), code, u.TOTPLastStep, a.now())
		if !ok {
			return false, nil
		}
		return a.data.UseTOTPStep(ctx, u.ID, step)
	}
	if len(auth.NormalizeRecoveryCode(code)) == 12 {
		return a.data.UseRecoveryCode(ctx, u.ID, auth.HashRecoveryCode(code))
	}
	return false, nil
}

const maxCodeTries = 5

func (a *API) postLoginTOTP(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req codeRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	key := a.browserFlowKey(r)
	fl := a.flows.peek(key, "login_totp", "")
	if fl == nil {
		return errorf(http.StatusUnauthorized, "login_expired", "the sign-in took too long; start again")
	}
	userID, _ := fl.data.(string)
	u, err := a.data.UserByID(r.Context(), userID)
	if err != nil {
		return err
	}
	rc.AuditUserID, rc.AuditUsername = u.ID, u.Username
	ipKey, uKey := "ip:"+rc.IP, userKey(u.Username)
	if e := a.rateLimited(ipKey, uKey); e != nil {
		return e
	}
	ok, err := a.checkSecondFactorCode(r.Context(), u, req.Code)
	if err != nil {
		return err
	}
	if !ok {
		a.fail(ipKey, uKey)
		fl.tries++
		if fl.tries >= maxCodeTries {
			a.flows.drop(key)
		}
		return errorf(http.StatusUnauthorized, "totp_invalid", "the code is wrong or was already used")
	}
	a.flows.drop(key)
	clearCookie(w, FlowCookie)
	a.userLimit.Reset(uKey)
	if err := a.startSession(w, r, rc, u, "password", true); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}

// waUser adapts a user to the WebAuthn library.
type waUser struct {
	u     *data.User
	creds []webauthn.Credential
	keys  []*data.Passkey
}

func (x *waUser) WebAuthnID() []byte                         { return x.u.WebAuthnID }
func (x *waUser) WebAuthnName() string                       { return x.u.Username }
func (x *waUser) WebAuthnDisplayName() string                { return x.u.DisplayName }
func (x *waUser) WebAuthnCredentials() []webauthn.Credential { return x.creds }

func (a *API) loadWAUser(ctx context.Context, u *data.User) (*waUser, error) {
	keys, err := a.data.Passkeys(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	x := &waUser{u: u, keys: keys}
	for _, k := range keys {
		var c webauthn.Credential
		if err := json.Unmarshal([]byte(k.Credential), &c); err != nil {
			return nil, err
		}
		x.creds = append(x.creds, c)
	}
	return x, nil
}

func (a *API) savePasskeyUse(ctx context.Context, c *webauthn.Credential) error {
	if c.Authenticator.CloneWarning {
		return errorf(http.StatusUnauthorized, "passkey_failed", "the passkey reported a signature counter that went backwards")
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return a.data.UpdatePasskeyAfterLogin(ctx, c.ID, string(b))
}

func readRaw(r *http.Request) ([]byte, error) {
	var raw json.RawMessage
	if err := decode(r, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func (a *API) postPasskeyLoginBegin(w http.ResponseWriter, _ *http.Request, _ *Req) error {
	opts, session, err := a.wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return err
	}
	a.startBrowserFlow(w, "login_passkey", session)
	writeJSON(w, http.StatusOK, opts)
	return nil
}

var errPasskey = errorf(http.StatusUnauthorized, "passkey_failed", "the passkey could not be verified")

func (a *API) postPasskeyLoginFinish(w http.ResponseWriter, r *http.Request, rc *Req) error {
	raw, err := readRaw(r)
	if err != nil {
		return err
	}
	ipKey := "ip:" + rc.IP
	if e := a.rateLimited(ipKey); e != nil {
		return e
	}
	key := a.browserFlowKey(r)
	fl := a.flows.take(key, "login_passkey", "")
	clearCookie(w, FlowCookie)
	if fl == nil {
		return errorf(http.StatusUnauthorized, "login_expired", "the sign-in took too long; start again")
	}
	session, _ := fl.data.(*webauthn.SessionData)
	parsed, err := protocol.ParseCredentialRequestResponseBody(bytes.NewReader(raw))
	if err != nil {
		a.fail(ipKey)
		return errPasskey
	}
	ctx := r.Context()
	var found *data.User
	handler := func(_, userHandle []byte) (webauthn.User, error) {
		u, err := a.data.UserByWebAuthnID(ctx, userHandle)
		if err != nil {
			return nil, err
		}
		found = u
		return a.loadWAUser(ctx, u)
	}
	_, cred, err := a.wa.ValidatePasskeyLogin(handler, *session, parsed)
	if err != nil || found == nil || found.Disabled {
		a.fail(ipKey)
		if found != nil {
			rc.AuditUserID, rc.AuditUsername = found.ID, found.Username
		}
		return errPasskey
	}
	if err := a.savePasskeyUse(ctx, cred); err != nil {
		return err
	}
	if err := a.startSession(w, r, rc, found, "passkey", true); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}

type inviteRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

func (a *API) postInviteAccept(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req inviteRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	ipKey := "ip:" + rc.IP
	if e := a.rateLimited(ipKey); e != nil {
		return e
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		return invalid("password", "%v", err)
	}
	userID, err := a.data.ConsumeInvite(r.Context(), auth.HashToken(strings.TrimSpace(req.Token)))
	if errors.Is(err, store.ErrNotFound) {
		a.fail(ipKey)
		return errorf(http.StatusForbidden, "invite_invalid", "the invite link is invalid or expired")
	}
	if err != nil {
		return err
	}
	u, err := a.data.UserByID(r.Context(), userID)
	if err != nil {
		return err
	}
	if u.Disabled {
		return errorf(http.StatusForbidden, "invite_invalid", "the invite link is invalid or expired")
	}
	if err := a.data.SetPasswordHash(r.Context(), u.ID, hash); err != nil {
		return err
	}
	_ = a.data.DeleteSessionsOfUser(r.Context(), u.ID, nil)
	if err := a.startSession(w, r, rc, u, "password", false); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}

func (a *API) postLogout(w http.ResponseWriter, r *http.Request, rc *Req) error {
	if err := a.data.DeleteSession(r.Context(), rc.Session.IDHash); err != nil {
		return err
	}
	clearCookie(w, SessionCookie)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) markReauth(ctx context.Context, rc *Req) error {
	now := a.now()
	if err := a.data.MarkReauth(ctx, rc.Session.IDHash, now); err != nil {
		return err
	}
	rc.Session.ReauthAt, rc.Session.SecondFactor = now, true
	return nil
}

func (a *API) postReauthTOTP(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req codeRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	uKey := userKey(rc.User.Username)
	if e := a.rateLimited("ip:"+rc.IP, uKey); e != nil {
		return e
	}
	ok, err := a.checkSecondFactorCode(r.Context(), rc.User, req.Code)
	if err != nil {
		return err
	}
	if !ok {
		a.fail("ip:"+rc.IP, uKey)
		return errorf(http.StatusUnauthorized, "totp_invalid", "the code is wrong or was already used")
	}
	if err := a.markReauth(r.Context(), rc); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}

func (a *API) postReauthPasskeyBegin(w http.ResponseWriter, r *http.Request, rc *Req) error {
	user, err := a.loadWAUser(r.Context(), rc.User)
	if err != nil {
		return err
	}
	if len(user.creds) == 0 {
		return errorf(http.StatusConflict, "no_passkey", "this account has no passkey")
	}
	opts, session, err := a.wa.BeginLogin(user, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return err
	}
	a.flows.put(sessionFlowKey(rc, "reauth_passkey"), &flow{kind: "reauth_passkey", owner: rc.Session.PublicID, data: session})
	writeJSON(w, http.StatusOK, opts)
	return nil
}

func (a *API) postReauthPasskeyFinish(w http.ResponseWriter, r *http.Request, rc *Req) error {
	raw, err := readRaw(r)
	if err != nil {
		return err
	}
	fl := a.flows.take(sessionFlowKey(rc, "reauth_passkey"), "reauth_passkey", rc.Session.PublicID)
	if fl == nil {
		return errorf(http.StatusUnauthorized, "login_expired", "the confirmation took too long; start again")
	}
	session, _ := fl.data.(*webauthn.SessionData)
	parsed, err := protocol.ParseCredentialRequestResponseBody(bytes.NewReader(raw))
	if err != nil {
		return errPasskey
	}
	user, err := a.loadWAUser(r.Context(), rc.User)
	if err != nil {
		return err
	}
	cred, err := a.wa.ValidateLogin(user, *session, parsed)
	if err != nil {
		a.fail("ip:" + rc.IP)
		return errPasskey
	}
	if err := a.savePasskeyUse(r.Context(), cred); err != nil {
		return err
	}
	if err := a.markReauth(r.Context(), rc); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	return nil
}
