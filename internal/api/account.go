// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/store"
)

type accountUpdate struct {
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Locale      string `json:"locale"`
}

func validLocale(l string) bool { return l == "" || l == "en" || l == "de" }

func (a *API) patchAccount(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req accountUpdate
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := checkUserFields(rc.User.Username, req.DisplayName, req.Email); err != nil {
		return err
	}
	if !validLocale(req.Locale) {
		return invalid("locale", "language must be en, de or empty")
	}
	if err := a.data.UpdateProfile(r.Context(), rc.User.ID, req.DisplayName, req.Email, req.Locale); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type passwordChange struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (a *API) postAccountPassword(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req passwordChange
	if err := decode(r, &req); err != nil {
		return err
	}
	if rc.User.OIDCIssuer != "" {
		return errorf(http.StatusConflict, "password_not_allowed", "accounts from single sign-on cannot have a password")
	}
	uKey := userKey(rc.User.Username)
	if e := a.rateLimited("ip:"+rc.IP, uKey); e != nil {
		return e
	}
	if rc.User.PasswordHash != "" && !auth.VerifyPassword(rc.User.PasswordHash, req.CurrentPassword) {
		a.fail("ip:"+rc.IP, uKey)
		return &Error{Status: http.StatusUnprocessableEntity, Code: "invalid_credentials", Field: "current_password", Message: "the current password is wrong"}
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		return invalid("new_password", "%v", err)
	}
	if err := a.data.SetPasswordHash(r.Context(), rc.User.ID, hash); err != nil {
		return err
	}
	if err := a.data.DeleteSessionsOfUser(r.Context(), rc.User.ID, rc.Session.IDHash); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type passkeyInfo struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

func encodeID(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (a *API) getPasskeys(w http.ResponseWriter, r *http.Request, rc *Req) error {
	keys, err := a.data.Passkeys(r.Context(), rc.User.ID)
	if err != nil {
		return err
	}
	out := []passkeyInfo{}
	for _, k := range keys {
		p := passkeyInfo{ID: encodeID(k.ID), Name: k.Name, CreatedAt: k.CreatedAt}
		if !k.LastUsedAt.IsZero() {
			t := k.LastUsedAt
			p.LastUsedAt = &t
		}
		out = append(out, p)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) postPasskeyRegisterBegin(w http.ResponseWriter, r *http.Request, rc *Req) error {
	user, err := a.loadWAUser(r.Context(), rc.User)
	if err != nil {
		return err
	}
	exclude := make([]protocol.CredentialDescriptor, 0, len(user.creds))
	for _, c := range user.creds {
		exclude = append(exclude, protocol.CredentialDescriptor{Type: protocol.PublicKeyCredentialType, CredentialID: c.ID, Transport: c.Transport})
	}
	opts, session, err := a.wa.BeginRegistration(user,
		webauthn.WithExclusions(exclude),
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired))
	if err != nil {
		return err
	}
	a.flows.put(sessionFlowKey(rc, "register_passkey"), &flow{kind: "register_passkey", owner: rc.Session.PublicID, data: session})
	writeJSON(w, http.StatusOK, opts)
	return nil
}

type passkeyFinish struct {
	Name       string          `json:"name"`
	Credential json.RawMessage `json:"credential"`
}

func checkName(field, s string, maxLen int) error {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > maxLen {
		return invalid(field, "must have 1 to %d characters", maxLen)
	}
	return nil
}

func (a *API) postPasskeyRegisterFinish(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req passkeyFinish
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := checkName("name", req.Name, 100); err != nil {
		return err
	}
	fl := a.flows.take(sessionFlowKey(rc, "register_passkey"), "register_passkey", rc.Session.PublicID)
	if fl == nil {
		return errorf(http.StatusConflict, "login_expired", "the registration took too long; start again")
	}
	session, _ := fl.data.(*webauthn.SessionData)
	parsed, err := protocol.ParseCredentialCreationResponseBody(bytes.NewReader(req.Credential))
	if err != nil {
		return errorf(http.StatusUnprocessableEntity, "passkey_failed", "the passkey response is not valid")
	}
	user, err := a.loadWAUser(r.Context(), rc.User)
	if err != nil {
		return err
	}
	cred, err := a.wa.CreateCredential(user, *session, parsed)
	if err != nil {
		return errorf(http.StatusUnprocessableEntity, "passkey_failed", "the passkey could not be verified")
	}
	b, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	if err := a.data.AddPasskey(r.Context(), &data.Passkey{ID: cred.ID, UserID: rc.User.ID, Name: strings.TrimSpace(req.Name), Credential: string(b)}); err != nil {
		if data.IsUniqueViolation(err) {
			return errorf(http.StatusConflict, "passkey_exists", "this passkey is already registered")
		}
		return err
	}
	rc.Target = "passkey:" + strings.TrimSpace(req.Name)
	// Registering with user verification proves possession of a second factor.
	if err := a.markReauth(r.Context(), rc); err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, passkeyInfo{ID: encodeID(cred.ID), Name: strings.TrimSpace(req.Name), CreatedAt: a.now().UTC()})
	return nil
}

// errLastFactor stops users of admin roles from removing their only second factor.
var errLastFactor = errorf(http.StatusConflict, "second_factor_required", "your role needs a second factor; add another one first")

func (a *API) deletePasskey(w http.ResponseWriter, r *http.Request, rc *Req) error {
	id, err := base64.RawURLEncoding.DecodeString(pathParam(r, "id"))
	if err != nil {
		return errNotFound
	}
	n, err := a.data.CountPasskeys(r.Context(), rc.User.ID)
	if err != nil {
		return err
	}
	if rc.Principal.RequiresSecondFactor() && n <= 1 && !rc.User.HasTOTP() {
		return errLastFactor
	}
	if err := a.data.DeletePasskey(r.Context(), rc.User.ID, id); errors.Is(err, store.ErrNotFound) {
		return errNotFound
	} else if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) postTOTPBegin(w http.ResponseWriter, _ *http.Request, rc *Req) error {
	if rc.User.HasTOTP() {
		return errorf(http.StatusConflict, "totp_enabled", "TOTP is already set up")
	}
	secret, url, err := auth.NewTOTPKey("Tuplekit", rc.User.Username)
	if err != nil {
		return err
	}
	a.flows.put(sessionFlowKey(rc, "totp_enroll"), &flow{kind: "totp_enroll", owner: rc.Session.PublicID, data: secret})
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "otpauth_url": url})
	return nil
}

func (a *API) newRecoveryCodes(r *http.Request, userID string) ([]string, error) {
	codes := auth.NewRecoveryCodes(10)
	hashes := make([]string, len(codes))
	for i, c := range codes {
		hashes[i] = auth.HashRecoveryCode(c)
	}
	return codes, a.data.ReplaceRecoveryCodes(r.Context(), userID, hashes)
}

func (a *API) postTOTPEnable(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req codeRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	key := sessionFlowKey(rc, "totp_enroll")
	fl := a.flows.peek(key, "totp_enroll", rc.Session.PublicID)
	if fl == nil {
		return errorf(http.StatusConflict, "login_expired", "the setup took too long; start again")
	}
	secret, _ := fl.data.(string)
	step, ok := auth.VerifyTOTP(secret, strings.TrimSpace(req.Code), 0, a.now())
	if !ok {
		fl.tries++
		if fl.tries >= maxCodeTries {
			a.flows.drop(key)
		}
		return &Error{Status: http.StatusUnprocessableEntity, Code: "totp_invalid", Field: "code", Message: "the code is wrong"}
	}
	a.flows.drop(key)
	blob, err := a.keys.Encrypt(data.AADUserTOTP(rc.User.ID), []byte(secret))
	if err != nil {
		return err
	}
	if err := a.data.SetTOTP(r.Context(), rc.User.ID, blob, step); err != nil {
		return err
	}
	codes, err := a.newRecoveryCodes(r, rc.User.ID)
	if err != nil {
		return err
	}
	if err := a.markReauth(r.Context(), rc); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string][]string{"recovery_codes": codes})
	return nil
}

func (a *API) deleteTOTP(w http.ResponseWriter, r *http.Request, rc *Req) error {
	if !rc.User.HasTOTP() {
		return errNotFound
	}
	n, err := a.data.CountPasskeys(r.Context(), rc.User.ID)
	if err != nil {
		return err
	}
	if rc.Principal.RequiresSecondFactor() && n == 0 {
		return errLastFactor
	}
	if err := a.data.SetTOTP(r.Context(), rc.User.ID, nil, 0); err != nil {
		return err
	}
	if err := a.data.ReplaceRecoveryCodes(r.Context(), rc.User.ID, nil); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) postRecoveryCodes(w http.ResponseWriter, r *http.Request, rc *Req) error {
	has, err := a.hasSecondFactor(r.Context(), rc.User)
	if err != nil {
		return err
	}
	if !has {
		return errorf(http.StatusConflict, "second_factor_required", "set up a passkey or TOTP first")
	}
	codes, err := a.newRecoveryCodes(r, rc.User.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string][]string{"recovery_codes": codes})
	return nil
}

type sessionInfo struct {
	ID         string    `json:"id"`
	Current    bool      `json:"current"`
	AuthMethod string    `json:"auth_method"`
	IP         string    `json:"ip"`
	UserAgent  string    `json:"user_agent"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

func (a *API) getSessions(w http.ResponseWriter, r *http.Request, rc *Req) error {
	list, err := a.data.SessionsOfUser(r.Context(), rc.User.ID)
	if err != nil {
		return err
	}
	out := []sessionInfo{}
	for _, s := range list {
		out = append(out, sessionInfo{ID: s.PublicID, Current: s.PublicID == rc.Session.PublicID, AuthMethod: s.AuthMethod,
			IP: s.IP, UserAgent: s.UserAgent, CreatedAt: s.CreatedAt, LastSeenAt: s.LastSeenAt})
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) deleteSession(w http.ResponseWriter, r *http.Request, rc *Req) error {
	id := pathParam(r, "id")
	if err := a.data.DeleteSessionByPublicID(r.Context(), rc.User.ID, id); errors.Is(err, store.ErrNotFound) {
		return errNotFound
	} else if err != nil {
		return err
	}
	if id == rc.Session.PublicID {
		clearCookie(w, SessionCookie)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
