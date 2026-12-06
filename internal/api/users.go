// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/store"
)

const inviteTTL = 72 * time.Hour

type userView struct {
	ID          string             `json:"id"`
	Username    string             `json:"username"`
	DisplayName string             `json:"display_name"`
	Email       string             `json:"email"`
	Disabled    bool               `json:"disabled"`
	Roles       []authz.Assignment `json:"roles"`
	HasPassword bool               `json:"has_password"`
	HasTOTP     bool               `json:"has_totp"`
	Passkeys    int                `json:"passkeys"`
	OIDC        bool               `json:"oidc"`
	CreatedAt   time.Time          `json:"created_at"`
}

func (a *API) viewUser(ctx context.Context, u *data.User) (userView, error) {
	roles, err := a.data.Assignments(ctx, u.ID)
	if err != nil {
		return userView{}, err
	}
	n, err := a.data.CountPasskeys(ctx, u.ID)
	if err != nil {
		return userView{}, err
	}
	return userView{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Email: u.Email, Disabled: u.Disabled,
		Roles: roles, HasPassword: u.PasswordHash != "", HasTOTP: u.HasTOTP(), Passkeys: n, OIDC: u.OIDCIssuer != "",
		CreatedAt: u.CreatedAt}, nil
}

func (a *API) getUsers(w http.ResponseWriter, r *http.Request, _ *Req) error {
	users, err := a.data.ListUsers(r.Context())
	if err != nil {
		return err
	}
	out := []userView{}
	for _, u := range users {
		v, err := a.viewUser(r.Context(), u)
		if err != nil {
			return err
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

type roleInput struct {
	Role         authz.Role `json:"role"`
	ConnectionID string     `json:"connection_id,omitempty"`
	Database     string     `json:"database,omitempty"`
	Schema       string     `json:"schema,omitempty"`
}

// checkRoles validates assignments and enforces who may grant what: only an
// owner may grant the owner role.
func (a *API) checkRoles(ctx context.Context, rc *Req, in []roleInput) ([]authz.Assignment, error) {
	if len(in) > 100 {
		return nil, invalid("roles", "too many role assignments")
	}
	out := make([]authz.Assignment, 0, len(in))
	for _, ri := range in {
		as := authz.Assignment{ID: auth.NewID(), Role: ri.Role, ConnectionID: ri.ConnectionID, Database: ri.Database, Schema: ri.Schema, Source: "local"}
		if !as.Valid() || len(as.Database) > 128 || len(as.Schema) > 128 {
			return nil, invalid("roles", "role %q cannot be limited this way", ri.Role)
		}
		if as.Role == authz.Owner && !rc.Principal.HasRole(authz.Owner) {
			return nil, errorf(http.StatusForbidden, "cannot_modify_owner", "only an owner can grant the owner role")
		}
		if as.ConnectionID != "" {
			if _, err := a.data.ConnectionByID(ctx, as.ConnectionID); errors.Is(err, store.ErrNotFound) {
				return nil, invalid("roles", "connection %s does not exist", as.ConnectionID)
			} else if err != nil {
				return nil, err
			}
		}
		out = append(out, as)
	}
	return out, nil
}

// targetUser loads the user in the path and stops admins from touching owners.
func (a *API) targetUser(r *http.Request, rc *Req) (*data.User, []authz.Assignment, error) {
	u, err := a.data.UserByID(r.Context(), pathParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, errNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	rc.Target = "user:" + u.Username
	roles, err := a.data.Assignments(r.Context(), u.ID)
	if err != nil {
		return nil, nil, err
	}
	target := authz.Principal{Assignments: roles}
	if target.HasRole(authz.Owner) && !rc.Principal.HasRole(authz.Owner) {
		return nil, nil, errorf(http.StatusForbidden, "cannot_modify_owner", "only an owner can change an owner")
	}
	return u, roles, nil
}

type userCreate struct {
	Username    string      `json:"username"`
	DisplayName string      `json:"display_name"`
	Email       string      `json:"email"`
	Roles       []roleInput `json:"roles"`
}

type inviteView struct {
	User      userView  `json:"user"`
	InviteURL string    `json:"invite_url"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (a *API) createInvite(ctx context.Context, userID string) (string, time.Time, error) {
	token := auth.NewToken()
	expires := a.now().Add(inviteTTL).UTC()
	if err := a.data.CreateInvite(ctx, userID, auth.HashToken(token), expires); err != nil {
		return "", time.Time{}, err
	}
	// The token sits in the fragment, so it never reaches server logs or Referer headers.
	return a.appURL("/invite#" + token), expires, nil
}

func (a *API) postUser(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req userCreate
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := checkUserFields(req.Username, req.DisplayName, req.Email); err != nil {
		return err
	}
	ctx := r.Context()
	roles, err := a.checkRoles(ctx, rc, req.Roles)
	if err != nil {
		return err
	}
	u := newUser(req.Username, req.DisplayName, req.Email)
	if err := a.data.CreateUser(ctx, u); err != nil {
		if data.IsUniqueViolation(err) {
			return &Error{Status: http.StatusConflict, Code: "username_taken", Field: "username", Message: "this user name is taken"}
		}
		return err
	}
	if err := a.data.ReplaceAssignments(ctx, u.ID, "local", roles); err != nil {
		return err
	}
	rc.Target = "user:" + u.Username
	rc.note("roles", roles)
	link, expires, err := a.createInvite(ctx, u.ID)
	if err != nil {
		return err
	}
	v, err := a.viewUser(ctx, u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, inviteView{User: v, InviteURL: link, ExpiresAt: expires})
	return nil
}

type userUpdate struct {
	DisplayName *string `json:"display_name"`
	Email       *string `json:"email"`
	Disabled    *bool   `json:"disabled"`
}

func (a *API) patchUser(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req userUpdate
	if err := decode(r, &req); err != nil {
		return err
	}
	u, roles, err := a.targetUser(r, rc)
	if err != nil {
		return err
	}
	ctx := r.Context()
	if req.DisplayName != nil || req.Email != nil {
		display, email := u.DisplayName, u.Email
		if req.DisplayName != nil {
			display = *req.DisplayName
		}
		if req.Email != nil {
			email = *req.Email
		}
		if err := checkUserFields(u.Username, display, email); err != nil {
			return err
		}
		if err := a.data.UpdateProfile(ctx, u.ID, display, email, u.Locale); err != nil {
			return err
		}
	}
	if req.Disabled != nil && *req.Disabled != u.Disabled {
		if u.ID == rc.User.ID {
			return errorf(http.StatusConflict, "cannot_modify_self", "you cannot disable your own account")
		}
		if *req.Disabled && (authz.Principal{Assignments: roles}).HasRole(authz.Owner) {
			if n, err := a.data.CountOwners(ctx); err != nil {
				return err
			} else if n <= 1 {
				return errorf(http.StatusConflict, "last_owner", "the last owner cannot be disabled")
			}
		}
		if err := a.data.SetDisabled(ctx, u.ID, *req.Disabled); err != nil {
			return err
		}
		if *req.Disabled {
			if err := a.data.DeleteSessionsOfUser(ctx, u.ID, nil); err != nil {
				return err
			}
		}
		rc.note("disabled", *req.Disabled)
	}
	u, err = a.data.UserByID(ctx, u.ID)
	if err != nil {
		return err
	}
	v, err := a.viewUser(ctx, u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, v)
	return nil
}

func (a *API) deleteUser(w http.ResponseWriter, r *http.Request, rc *Req) error {
	u, roles, err := a.targetUser(r, rc)
	if err != nil {
		return err
	}
	if u.ID == rc.User.ID {
		return errorf(http.StatusConflict, "cannot_modify_self", "you cannot delete your own account")
	}
	if (authz.Principal{Assignments: roles}).HasRole(authz.Owner) {
		if n, err := a.data.CountOwners(r.Context()); err != nil {
			return err
		} else if n <= 1 {
			return errorf(http.StatusConflict, "last_owner", "the last owner cannot be deleted")
		}
	}
	if err := a.data.DeleteUser(r.Context(), u.ID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type rolesUpdate struct {
	Roles []roleInput `json:"roles"`
}

func (a *API) putUserRoles(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var req rolesUpdate
	if err := decode(r, &req); err != nil {
		return err
	}
	u, before, err := a.targetUser(r, rc)
	if err != nil {
		return err
	}
	ctx := r.Context()
	roles, err := a.checkRoles(ctx, rc, req.Roles)
	if err != nil {
		return err
	}
	wasOwner := authz.Principal{Assignments: before}.HasRole(authz.Owner)
	stillOwner := authz.Principal{Assignments: roles}.HasRole(authz.Owner)
	for _, as := range before {
		if as.Source == "oidc" && as.Role == authz.Owner {
			stillOwner = true
		}
	}
	if wasOwner && !stillOwner && !u.Disabled {
		if n, err := a.data.CountOwners(ctx); err != nil {
			return err
		} else if n <= 1 {
			return errorf(http.StatusConflict, "last_owner", "the last owner cannot lose the owner role")
		}
	}
	if err := a.data.ReplaceAssignments(ctx, u.ID, "local", roles); err != nil {
		return err
	}
	rc.note("roles", roles)
	all, err := a.data.Assignments(ctx, u.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, all)
	return nil
}

func (a *API) postUserInvite(w http.ResponseWriter, r *http.Request, rc *Req) error {
	u, _, err := a.targetUser(r, rc)
	if err != nil {
		return err
	}
	if u.OIDCIssuer != "" {
		return errorf(http.StatusConflict, "password_not_allowed", "accounts from single sign-on cannot have a password")
	}
	link, expires, err := a.createInvite(r.Context(), u.ID)
	if err != nil {
		return err
	}
	v, err := a.viewUser(r.Context(), u)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, inviteView{User: v, InviteURL: link, ExpiresAt: expires})
	return nil
}

func (a *API) postResetSecondFactor(w http.ResponseWriter, r *http.Request, rc *Req) error {
	u, _, err := a.targetUser(r, rc)
	if err != nil {
		return err
	}
	if u.ID == rc.User.ID {
		return errorf(http.StatusConflict, "cannot_modify_self", "use your account page to change your own second factor")
	}
	ctx := r.Context()
	keys, err := a.data.Passkeys(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if err := a.data.DeletePasskey(ctx, u.ID, k.ID); err != nil {
			return err
		}
	}
	if err := a.data.SetTOTP(ctx, u.ID, nil, 0); err != nil {
		return err
	}
	if err := a.data.ReplaceRecoveryCodes(ctx, u.ID, nil); err != nil {
		return err
	}
	if err := a.data.DeleteSessionsOfUser(ctx, u.ID, nil); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
