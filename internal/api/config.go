// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/ddl"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/sqlgen"
)

// configTimeout limits ALTER SYSTEM, SET GLOBAL and the reload.
const configTimeout = 30 * time.Second

// configTarget checks access to the settings of a database server. They
// belong to the whole server, so only a role on the whole connection
// counts: any role for reading, Developer for changing (ADR 0009).
func (a *API) configTarget(ctx context.Context, r *http.Request, rc *Req, need authz.Level) (*target, driver.ConfigManager, *sql.DB, error) {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return nil, nil, nil, err
	}
	d, ok := driver.Get(driver.Engine(c.Engine))
	if !ok {
		return nil, nil, nil, errNotFound
	}
	rc.Target = "connection:" + c.Name
	if rc.Principal.DataLevel(c.ID, "", "") < need {
		return nil, nil, nil, errForbidden
	}
	cm, ok := d.(driver.ConfigManager)
	if !ok {
		return nil, nil, nil, errNotFound
	}
	db, _, err := a.openDB(ctx, rc, c, c.Database)
	if err != nil {
		return nil, nil, nil, dbError(rc, err)
	}
	return &target{conn: c, drv: d, database: c.Database}, cm, db, nil
}

func (a *API) getConfig(w http.ResponseWriter, r *http.Request, rc *Req) error {
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	t, cm, db, err := a.configTarget(ctx, r, rc, authz.Read)
	if err != nil {
		return err
	}
	list, err := cm.Settings(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"writable": rc.Principal.DataLevel(t.conn.ID, "", "") >= authz.Structure,
		"persists": cm.ConfigPersists(),
		"settings": list,
	})
	return nil
}

type configRequest struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Reset returns the setting to the server's default.
	Reset bool `json:"reset"`
	// Confirm must repeat the setting's name on a production connection.
	Confirm     string `json:"confirm"`
	Fingerprint string `json:"fingerprint"`
}

type configPlan struct {
	*ddlPlan
	setting driver.ConfigSetting
}

// planConfig checks the change against the server's list of settings and
// builds its statements; the caller closes the plan.
func (a *API) planConfig(ctx context.Context, r *http.Request, rc *Req, in *configRequest) (_ *configPlan, err error) {
	t, cm, db, err := a.configTarget(ctx, r, rc, authz.Structure)
	if err != nil {
		return nil, err
	}
	if in.Name == "" || len(in.Name) > 128 {
		return nil, invalid("name", "name is required and at most 128 bytes")
	}
	rc.Target += " setting:" + in.Name
	p := &ddlPlan{t: t, db: db, table: in.Name}
	if p.conn, err = db.Conn(ctx); err != nil {
		return nil, dbError(rc, err)
	}
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	list, err := cm.Settings(ctx, p.conn)
	if err != nil {
		return nil, dbError(rc, err)
	}
	i := slices.IndexFunc(list, func(s driver.ConfigSetting) bool { return s.Name == in.Name })
	if i < 0 {
		return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "unknown_setting", Field: "name",
			Message: "the server has no such setting"}
	}
	s := list[i]
	if s.Applies == driver.AppliesNever {
		return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "setting_read_only", Field: "name",
			Message: "this setting cannot be changed while the server runs"}
	}
	var values []driver.ConfigValue
	if !in.Reset {
		if values, err = cm.ConfigValues(s, in.Value); err != nil {
			if errors.Is(err, driver.ErrInvalidValue) {
				return nil, &Error{Status: http.StatusUnprocessableEntity, Code: "invalid_value", Field: "value", Message: err.Error()}
			}
			return nil, err
		}
	}
	if p.res, err = ddl.WriteConfig(t.drv, s, values, in.Reset); err != nil {
		return nil, ddlError(err)
	}
	quoted, err := t.drv.QuoteValues(ctx, p.conn, p.res.Pending)
	if err != nil {
		return nil, dbError(rc, err)
	}
	filled, err := ddl.Fill(p.res, quoted)
	if err != nil {
		return nil, err
	}
	// The audit log never keeps a value that may hold credentials.
	rc.Statement = joinStatements(filled.Statements)
	if s.Sensitive && !in.Reset {
		masked := slices.Clone(quoted)
		for k, it := range p.res.Pending {
			if it.Kind == driver.QuoteLiteral {
				masked[k] = "'********'"
			}
		}
		if hidden, err := ddl.Fill(p.res, masked); err == nil {
			rc.Statement = joinStatements(hidden.Statements)
		}
	}
	p.res = filled
	p.confirm = t.conn.Environment == data.EnvProduction
	return &configPlan{ddlPlan: p, setting: s}, nil
}

func (a *API) postConfigPreview(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in configRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	p, err := a.planConfig(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	writeJSON(w, http.StatusOK, map[string]any{
		"statements":       p.res.Statements,
		"fingerprint":      sqlgen.Fingerprint(p.res.Statements),
		"confirm_required": p.confirm,
		"applies":          p.setting.Applies,
	})
	return nil
}

func (a *API) postConfigApply(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in configRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout+configTimeout+15*time.Second)
	defer cancel()
	p, err := a.planConfig(ctx, r, rc, &in)
	if err != nil {
		return err
	}
	defer p.close()
	if in.Fingerprint != sqlgen.Fingerprint(p.res.Statements) {
		return errorf(http.StatusConflict, "preview_outdated", "the statements differ from the preview; show the preview again")
	}
	if p.confirm && in.Confirm != p.setting.Name {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_object", Field: "confirm",
			Message: "type the setting's name to change it on a production connection"}
	}
	if err := p.t.drv.SessionTimeout(ctx, p.conn, configTimeout); err != nil {
		return dbError(rc, err)
	}
	// ALTER SYSTEM cannot run inside a transaction, so each statement
	// runs on its own.
	applied, err := runDDL(ctx, p.conn, true, p.res.Statements)
	rc.note("applied", applied)
	if err != nil && p.setting.Sensitive && strings.TrimSpace(in.Value) != "" {
		// The server may repeat the rejected value in its message, which
		// would put it into the audit log.
		err = &redactedError{err: err, msg: strings.ReplaceAll(err.Error(), in.Value, "********")}
	}
	if err != nil {
		// On PostgreSQL the second statement reloads the configuration.
		if applied > 0 && p.t.drv.Engine() == driver.Postgres {
			rc.Result = "error"
			return &Error{Status: http.StatusBadGateway, Code: "config_not_reloaded", Message: fmt.Sprintf(
				"the setting is saved, but the server did not reload its configuration: %s", truncate(err.Error(), 900))}
		}
		if applied > 0 {
			rc.Result = "error"
			return &Error{Status: http.StatusBadGateway, Code: "ddl_partly_applied", Message: fmt.Sprintf(
				"statement %d of %d failed, the ones before it are saved: %s", applied+1, len(p.res.Statements), truncate(err.Error(), 900))}
		}
		return dbError(rc, err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
