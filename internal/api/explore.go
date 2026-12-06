// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/dbpool"
	"github.com/Musiker15/tuplekit/internal/driver"
)

// target is a database (and, for PostgreSQL, a schema) on a connection.
type target struct {
	conn     *data.Connection
	drv      driver.Driver
	database string
	schema   string
}

// openDB returns a pooled handle for the connection and database, using the
// stored account or the user's own one.
func (a *API) openDB(ctx context.Context, rc *Req, c *data.Connection, database string) (*sql.DB, driver.Driver, error) {
	d, ok := driver.Get(driver.Engine(c.Engine))
	if !ok {
		return nil, nil, errorf(http.StatusUnprocessableEntity, "database_error", "unknown engine")
	}
	creds, err := a.credentials(ctx, rc, c)
	if err != nil {
		return nil, nil, err
	}
	dbName := c.Database
	key := dbpool.Key{ConnectionID: c.ID, Account: creds.account}
	if d.PerDatabasePool() {
		if database != "" {
			dbName = database
		}
		key.Database = dbName
	}
	// The password is left out on purpose: changing it updates the connection
	// (UpdatedAt), and changing an own account drops its pools right away.
	sum := sha256.Sum256([]byte(strings.Join([]string{c.Host, strconv.Itoa(c.Port), c.Database, c.TLSMode, c.CACert,
		creds.username, c.UpdatedAt.Format(time.RFC3339Nano)}, "\x00")))
	key.Fingerprint = hex.EncodeToString(sum[:])
	p := driver.Params{Host: c.Host, Port: c.Port, Database: dbName, Username: creds.username, Password: creds.password,
		TLS: driver.TLSMode(c.TLSMode), CACert: c.CACert, Timeout: a.cfg.Connections.ConnectTimeout.Duration, Dial: a.allow.Dialer(nil)}
	db, err := a.pools.Get(key, func() (*sql.DB, error) { return d.Open(p) })
	return db, d, err
}

// dbError turns an error from the database server into an API error. The
// server's message is passed on as text; the interface shows it verbatim.
func dbError(rc *Req, err error) error {
	if e := asAPIError(err); e != nil {
		return e
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errorf(http.StatusGatewayTimeout, "database_timeout", "the database server did not answer in time")
	}
	rc.Result = "error"
	rc.note("detail", truncate(err.Error(), 300))
	code := "database_error"
	if errors.Is(err, driver.ErrHostNotAllowed) {
		code = "host_not_allowed"
	}
	return &Error{Status: http.StatusBadGateway, Code: code, Message: truncate(err.Error(), 1000)}
}

// resolveTarget checks the query parameters database and schema and the
// user's right to see them.
func (a *API) resolveTarget(r *http.Request, rc *Req, needSchema bool) (*target, error) {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return nil, err
	}
	d, ok := driver.Get(driver.Engine(c.Engine))
	if !ok {
		return nil, errNotFound
	}
	t := &target{conn: c, drv: d, database: r.URL.Query().Get("database"), schema: r.URL.Query().Get("schema")}
	if t.database == "" || len(t.database) > 128 {
		return nil, invalid("database", "database is required")
	}
	if !d.HasSchemas() {
		t.schema = ""
	} else if needSchema && (t.schema == "" || len(t.schema) > 128) {
		return nil, invalid("schema", "schema is required")
	}
	rc.Target = "connection:" + c.Name + " database:" + t.database
	if t.schema != "" {
		rc.Target += " schema:" + t.schema
	}
	visible := rc.Principal.CanSeeDatabase(c.ID, t.database)
	if needSchema {
		visible = rc.Principal.CanSeeSchema(c.ID, t.database, t.schema)
	}
	if !visible {
		return nil, errNotFound
	}
	return t, nil
}

const introspectionTimeout = 30 * time.Second

func (a *API) getDatabases(w http.ResponseWriter, r *http.Request, rc *Req) error {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	db, d, err := a.openDB(ctx, rc, c, "")
	if err != nil {
		return dbError(rc, err)
	}
	list, err := d.Databases(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	out := []driver.Database{}
	for _, x := range list {
		if rc.Principal.CanSeeDatabase(c.ID, x.Name) {
			out = append(out, x)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"has_schemas": d.HasSchemas(), "databases": out})
	return nil
}

func (a *API) getSchemas(w http.ResponseWriter, r *http.Request, rc *Req) error {
	t, err := a.resolveTarget(r, rc, false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	db, d, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return dbError(rc, err)
	}
	list, err := d.Schemas(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	out := []driver.Schema{}
	for _, s := range list {
		if rc.Principal.CanSeeSchema(t.conn.ID, t.database, s.Name) {
			out = append(out, s)
		}
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (a *API) getObjects(w http.ResponseWriter, r *http.Request, rc *Req) error {
	t, err := a.resolveTarget(r, rc, true)
	if err != nil {
		return err
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 128 {
		return invalid("q", "search text is too long")
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	db, d, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return dbError(rc, err)
	}
	list, err := d.Objects(ctx, db, t.database, t.schema, q)
	if err != nil {
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, list)
	return nil
}
