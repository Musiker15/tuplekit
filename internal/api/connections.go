// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Musiker15/tuplekit/internal/audit"
	"github.com/Musiker15/tuplekit/internal/auth"
	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/store"
)

// connectionView never contains a password, only whether one is stored.
type connectionView struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Engine         string    `json:"engine"`
	Host           string    `json:"host"`
	Port           int       `json:"port"`
	Database       string    `json:"database"`
	TLSMode        string    `json:"tls_mode"`
	HasCACert      bool      `json:"has_ca_cert"`
	Environment    string    `json:"environment"`
	CredentialMode string    `json:"credential_mode"`
	Username       string    `json:"username"`
	HasPassword    bool      `json:"has_password"`
	HasOwnAccount  bool      `json:"has_own_account"`
	OwnUsername    string    `json:"own_username,omitempty"`
	Level          string    `json:"level"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func levelName(l authz.Level) string {
	switch l {
	case authz.Structure:
		return "structure"
	case authz.Write:
		return "write"
	case authz.Read:
		return "read"
	}
	return "none"
}

func (a *API) viewConnection(ctx context.Context, rc *Req, c *data.Connection) (connectionView, error) {
	v := connectionView{ID: c.ID, Name: c.Name, Engine: c.Engine, Host: c.Host, Port: c.Port, Database: c.Database,
		TLSMode: c.TLSMode, HasCACert: c.CACert != "", Environment: c.Environment, CredentialMode: c.CredentialMode,
		Username: c.Username, HasPassword: len(c.Secret) > 0, Level: levelName(rc.Principal.DataLevel(c.ID, "", "")),
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
	if c.CredentialMode == data.CredentialPerUser {
		own, err := a.data.UserCredential(ctx, rc.User.ID, c.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return v, err
		}
		if own != nil {
			v.HasOwnAccount, v.OwnUsername = true, own.Username
		}
	}
	return v, nil
}

func (a *API) getConnections(w http.ResponseWriter, r *http.Request, rc *Req) error {
	list, err := a.data.ListConnections(r.Context())
	if err != nil {
		return err
	}
	out := []connectionView{}
	for _, c := range list {
		if !rc.Principal.CanSeeConnection(c.ID) && !rc.Principal.Can(authz.ManageConnections) {
			continue
		}
		v, err := a.viewConnection(r.Context(), rc, c)
		if err != nil {
			return err
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// visibleConnection loads the connection in the path. A connection the user
// may not see answers 404, so its existence is not revealed.
func (a *API) visibleConnection(r *http.Request, rc *Req) (*data.Connection, error) {
	c, err := a.data.ConnectionByID(r.Context(), pathParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, err
	}
	if !rc.Principal.CanSeeConnection(c.ID) && !rc.Principal.Can(authz.ManageConnections) {
		return nil, errNotFound
	}
	rc.ConnectionID, rc.Target = c.ID, "connection:"+c.Name
	return c, nil
}

func (a *API) getConnection(w http.ResponseWriter, r *http.Request, rc *Req) error {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return err
	}
	v, err := a.viewConnection(r.Context(), rc, c)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, v)
	return nil
}

type connectionInput struct {
	Name           *string `json:"name"`
	Engine         *string `json:"engine"`
	Host           *string `json:"host"`
	Port           *int    `json:"port"`
	Database       *string `json:"database"`
	TLSMode        *string `json:"tls_mode"`
	CACert         *string `json:"ca_cert"`
	Environment    *string `json:"environment"`
	CredentialMode *string `json:"credential_mode"`
	Username       *string `json:"username"`
	// Password: absent keeps the stored one, "" removes it.
	Password *string `json:"password"`
}

// apply copies the input into c and validates the result. It returns the
// new plaintext password, if one was given.
func (a *API) applyConnection(c *data.Connection, in connectionInput) (*string, error) {
	set := func(dst *string, src *string) {
		if src != nil {
			*dst = strings.TrimSpace(*src)
		}
	}
	set(&c.Name, in.Name)
	set(&c.Engine, in.Engine)
	set(&c.Host, in.Host)
	set(&c.Database, in.Database)
	set(&c.TLSMode, in.TLSMode)
	set(&c.Environment, in.Environment)
	set(&c.CredentialMode, in.CredentialMode)
	set(&c.Username, in.Username)
	if in.CACert != nil {
		c.CACert = strings.TrimSpace(*in.CACert)
	}
	if in.Port != nil {
		c.Port = *in.Port
	}
	if err := checkName("name", c.Name, 100); err != nil {
		return nil, err
	}
	d, ok := driver.Get(driver.Engine(c.Engine))
	if !ok {
		return nil, invalid("engine", "engine must be postgres or mariadb")
	}
	if c.Port == 0 {
		c.Port = d.DefaultPort()
	}
	if c.Port < 1 || c.Port > 65535 {
		return nil, invalid("port", "port must be between 1 and 65535")
	}
	if c.Host == "" || len(c.Host) > 253 || strings.ContainsAny(c.Host, "/ \t") {
		return nil, invalid("host", "host is not valid")
	}
	if err := a.allow.Check(c.Host); err != nil {
		return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "host_not_allowed", Field: "host",
			Message: "this host is not on the allow list (connections.allowed_hosts)"}
	}
	if len(c.Database) > 128 {
		return nil, invalid("database", "database name is too long")
	}
	if c.TLSMode == "" {
		c.TLSMode = string(driver.TLSVerifyFull)
	}
	if !driver.TLSMode(c.TLSMode).Valid() {
		return nil, invalid("tls_mode", "TLS mode must be verify-full or disable")
	}
	if len(c.CACert) > 64*1024 {
		return nil, invalid("ca_cert", "CA certificate is too large")
	}
	if c.CACert != "" {
		if _, err := (driver.Params{TLS: driver.TLSVerifyFull, CACert: c.CACert}).TLSConfig(); err != nil {
			return nil, invalid("ca_cert", "CA certificate is not valid PEM")
		}
	}
	if c.Environment == "" {
		c.Environment = data.EnvTest
	}
	if c.Environment != data.EnvTest && c.Environment != data.EnvProduction {
		return nil, invalid("environment", "environment must be test or production")
	}
	if c.CredentialMode == "" {
		c.CredentialMode = data.CredentialStored
	}
	switch c.CredentialMode {
	case data.CredentialStored:
		if c.Username == "" || len(c.Username) > 128 {
			return nil, invalid("username", "database user is required")
		}
	case data.CredentialPerUser:
		c.Username, c.Secret = "", nil
		return nil, nil
	default:
		return nil, invalid("credential_mode", "credential mode must be stored or per_user")
	}
	if in.Password != nil && len(*in.Password) > 1024 {
		return nil, invalid("password", "password is too long")
	}
	return in.Password, nil
}

func (a *API) storePassword(c *data.Connection, pw *string) error {
	if pw == nil {
		return nil
	}
	if *pw == "" {
		c.Secret = nil
		return nil
	}
	blob, err := a.keys.Encrypt(data.AADConnection(c.ID), []byte(*pw))
	if err != nil {
		return err
	}
	c.Secret = blob
	return nil
}

func (a *API) postConnection(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in connectionInput
	if err := decode(r, &in); err != nil {
		return err
	}
	c := &data.Connection{ID: auth.NewID()}
	pw, err := a.applyConnection(c, in)
	if err != nil {
		return err
	}
	if err := a.storePassword(c, pw); err != nil {
		return err
	}
	if err := a.data.CreateConnection(r.Context(), c); err != nil {
		if data.IsUniqueViolation(err) {
			return &Error{Status: http.StatusConflict, Code: "name_taken", Field: "name", Message: "a connection with this name exists"}
		}
		return err
	}
	rc.ConnectionID, rc.Target = c.ID, "connection:"+c.Name
	rc.note("host", c.Host)
	v, err := a.viewConnection(r.Context(), rc, c)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, v)
	return nil
}

func (a *API) patchConnection(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in connectionInput
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return err
	}
	pw, err := a.applyConnection(c, in)
	if err != nil {
		return err
	}
	if err := a.storePassword(c, pw); err != nil {
		return err
	}
	if err := a.data.UpdateConnection(r.Context(), c); err != nil {
		if data.IsUniqueViolation(err) {
			return &Error{Status: http.StatusConflict, Code: "name_taken", Field: "name", Message: "a connection with this name exists"}
		}
		return err
	}
	a.pools.Forget(c.ID)
	rc.note("password_changed", pw != nil)
	v, err := a.viewConnection(r.Context(), rc, c)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, v)
	return nil
}

func (a *API) deleteConnection(w http.ResponseWriter, r *http.Request, rc *Req) error {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return err
	}
	if err := a.data.DeleteConnection(r.Context(), c.ID); err != nil {
		return err
	}
	a.pools.Forget(c.ID)
	// The rows of its backups went with the connection; their files go too.
	a.backups.RemoveConnection(c.ID)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type testResult struct {
	OK      bool               `json:"ok"`
	Info    *driver.ServerInfo `json:"info,omitempty"`
	Code    string             `json:"code,omitempty"`
	Message string             `json:"message,omitempty"`
}

// runTest connects, reads the server information and closes again.
func (a *API) runTest(ctx context.Context, rc *Req, c *data.Connection, username, password string) testResult {
	d, ok := driver.Get(driver.Engine(c.Engine))
	if !ok {
		return testResult{Code: "connection_failed", Message: "unknown engine"}
	}
	ctx, cancel := context.WithTimeout(ctx, a.cfg.Connections.ConnectTimeout.Duration+5*time.Second)
	defer cancel()
	rc.Result = audit.ResultError // until the test succeeds
	p := driver.Params{Host: c.Host, Port: c.Port, Database: c.Database, Username: username, Password: password,
		TLS: driver.TLSMode(c.TLSMode), CACert: c.CACert, Timeout: a.cfg.Connections.ConnectTimeout.Duration, Dial: a.allow.Dialer(nil)}
	rc.Statement = "connect; read server version"
	db, info, err := driver.Connect(ctx, d, p)
	if err != nil {
		code := "connection_failed"
		switch {
		case errors.Is(err, driver.ErrHostNotAllowed):
			code = "host_not_allowed"
		case errors.Is(err, driver.ErrUnsupportedServer):
			code = "unsupported_server"
		}
		rc.note("detail", truncate(err.Error(), 300))
		return testResult{Code: code, Message: err.Error()}
	}
	defer db.Close()
	rc.note("server_version", info.Version)
	if !info.Supported {
		return testResult{Info: &info, Code: "unsupported_server", Message: fmt.Sprintf("version %s is older than Tuplekit supports", info.Version)}
	}
	rc.Result = ""
	return testResult{OK: true, Info: &info}
}

func (a *API) postConnectionTestUnsaved(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in connectionInput
	if err := decode(r, &in); err != nil {
		return err
	}
	c := &data.Connection{}
	pw, err := a.applyConnection(c, in)
	if err != nil {
		return err
	}
	if c.CredentialMode != data.CredentialStored {
		return invalid("credential_mode", "test a per-user connection after saving it, with your own account")
	}
	rc.Target = "host:" + c.Host
	password := ""
	if pw != nil {
		password = *pw
	}
	writeJSON(w, http.StatusOK, a.runTest(r.Context(), rc, c, c.Username, password))
	return nil
}

func (a *API) postConnectionTest(w http.ResponseWriter, r *http.Request, rc *Req) error {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return err
	}
	creds, err := a.credentials(r.Context(), rc, c)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, a.runTest(r.Context(), rc, c, creds.username, creds.password))
	return nil
}

type ownCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (a *API) putOwnCredentials(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in ownCredentials
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return err
	}
	if c.CredentialMode != data.CredentialPerUser {
		return errorf(http.StatusConflict, "not_per_user", "this connection uses a stored account")
	}
	in.Username = strings.TrimSpace(in.Username)
	if in.Username == "" || len(in.Username) > 128 {
		return invalid("username", "database user is required")
	}
	if len(in.Password) > 1024 {
		return invalid("password", "password is too long")
	}
	blob, err := a.keys.Encrypt(data.AADUserCredential(rc.User.ID, c.ID), []byte(in.Password))
	if err != nil {
		return err
	}
	if err := a.data.SetUserCredential(r.Context(), rc.User.ID, c.ID, in.Username, blob); err != nil {
		return err
	}
	a.pools.ForgetAccount(c.ID, rc.User.ID)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) deleteOwnCredentials(w http.ResponseWriter, r *http.Request, rc *Req) error {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return err
	}
	if err := a.data.DeleteUserCredential(r.Context(), rc.User.ID, c.ID); err != nil {
		return err
	}
	a.pools.ForgetAccount(c.ID, rc.User.ID)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// accountCredentials is the database account a request uses.
type accountCredentials struct {
	username, password string
	// account is the user id for per-user credentials, "" for the stored account.
	account string
}

// credentials returns the account to use for c: the stored one, or the
// user's own one for per-user connections.
func (a *API) credentials(ctx context.Context, rc *Req, c *data.Connection) (accountCredentials, error) {
	switch c.CredentialMode {
	case data.CredentialPerUser:
		own, err := a.data.UserCredential(ctx, rc.User.ID, c.ID)
		if errors.Is(err, store.ErrNotFound) {
			return accountCredentials{}, errorf(http.StatusConflict, "own_account_missing", "store your own database account for this connection first")
		}
		if err != nil {
			return accountCredentials{}, err
		}
		p, err := a.keys.Decrypt(data.AADUserCredential(rc.User.ID, c.ID), own.Secret)
		if err != nil {
			return accountCredentials{}, err
		}
		return accountCredentials{username: own.Username, password: string(p), account: rc.User.ID}, nil
	default:
		creds := accountCredentials{username: c.Username}
		if len(c.Secret) > 0 {
			p, err := a.keys.Decrypt(data.AADConnection(c.ID), c.Secret)
			if err != nil {
				return accountCredentials{}, err
			}
			creds.password = string(p)
		}
		return creds, nil
	}
}
