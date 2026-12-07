// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
)

// The server overview: sessions and locks of the whole server (they show
// the statements of every user, so they need a role on the whole
// connection), and sizes of the databases and tables the user can see.

func (a *API) getServerSessions(w http.ResponseWriter, r *http.Request, rc *Req) error {
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	t, db, err := a.wholeConnectionTarget(ctx, r, rc, "")
	if err != nil {
		return err
	}
	sessions, err := t.drv.Sessions(ctx, db)
	if err != nil {
		return dbError(rc, err)
	}
	// Without the right to read lock tables, the list is shorter; the
	// interface says why.
	locks, err := t.drv.Locks(ctx, db)
	limited := errors.Is(err, driver.ErrNoLockInfo)
	if limited {
		locks, err = []driver.Lock{}, nil
	}
	if err != nil {
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions, "locks": locks, "limited": limited, "database": t.database})
	return nil
}

// getServerStatements lists the statements that cost the server most. Like
// the sessions, it shows statements of every user, so it needs the
// Developer role on the whole connection (ADR 0006).
func (a *API) getServerStatements(w http.ResponseWriter, r *http.Request, rc *Req) error {
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	q := r.URL.Query()
	t, db, err := a.wholeConnectionTarget(ctx, r, rc, q.Get("database"))
	if err != nil {
		return err
	}
	order := q.Get("order")
	switch order {
	case "":
		order = driver.OrderTotal
	case driver.OrderTotal, driver.OrderMean, driver.OrderCalls:
	default:
		return invalid("order", "order is total, mean or calls")
	}
	sr, ok := t.drv.(driver.StatementReader)
	if !ok {
		return errNotFound
	}
	list, err := sr.TopStatements(ctx, db, order, 50)
	if reason, missing := driver.IsNoStatementStats(err); missing {
		writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": reason, "database": t.database,
			"statements": []driver.StatementStat{}})
		return nil
	}
	if err != nil {
		return dbError(rc, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "reason": "", "database": t.database, "statements": list})
	return nil
}

// sessionIDPattern accepts the numeric ids both servers use.
var sessionIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)

type stopRequest struct {
	SessionID string `json:"session_id"`
	// Terminate ends the session; otherwise only its running statement stops.
	Terminate bool `json:"terminate"`
}

func (a *API) postServerStop(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in stopRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	if !sessionIDPattern.MatchString(in.SessionID) {
		return invalid("session_id", "session_id must be a session number")
	}
	id, err := strconv.ParseInt(in.SessionID, 10, 64)
	if err != nil {
		return invalid("session_id", "session_id must be a session number")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	t, db, err := a.wholeConnectionTarget(ctx, r, rc, "")
	if err != nil {
		return err
	}
	rc.Target += " session:" + in.SessionID
	rc.note("terminate", in.Terminate)
	// On a production connection, stopping someone's work needs a fresh
	// confirmation with a passkey or TOTP code.
	if t.conn.Environment == data.EnvProduction && !a.reauthValid(rc.Session) {
		return errReauth
	}
	if err := t.drv.StopSession(ctx, db, id, in.Terminate); err != nil {
		if errors.Is(err, driver.ErrUnknownSession) {
			return &Error{Status: http.StatusNotFound, Code: "unknown_session", Message: "the session does not exist anymore"}
		}
		return dbError(rc, err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) getServerSizes(w http.ResponseWriter, r *http.Request, rc *Req) error {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return err
	}
	if !rc.Principal.CanSeeConnection(c.ID) {
		return errNotFound
	}
	database := r.URL.Query().Get("database")
	if len(database) > 128 {
		return invalid("database", "database is too long")
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	// Without a database the answer lists the databases; with one, the
	// largest tables of that database. Each is costly on a big server, so
	// one request computes only one of them.
	if database == "" {
		db, d, err := a.openDB(ctx, rc, c, "")
		if err != nil {
			return dbError(rc, err)
		}
		all, err := d.DatabaseSizes(ctx, db)
		if err != nil {
			return dbError(rc, err)
		}
		databases := []driver.DatabaseSize{}
		for _, s := range all {
			if rc.Principal.CanSeeDatabase(c.ID, s.Name) {
				databases = append(databases, s)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"databases": databases})
		return nil
	}
	rc.Target += " database:" + database
	if !rc.Principal.CanSeeDatabase(c.ID, database) {
		return errNotFound
	}
	db, d, err := a.openDB(ctx, rc, c, database)
	if err != nil {
		return dbError(rc, err)
	}
	all, err := d.TableSizes(ctx, db, database, "")
	if err != nil {
		return dbError(rc, err)
	}
	tables := []driver.TableSize{}
	for _, ts := range all {
		schema := ts.Schema
		if !d.HasSchemas() {
			schema = "" // MariaDB: the database is the schema
		}
		if rc.Principal.CanSeeSchema(c.ID, database, schema) {
			tables = append(tables, ts)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tables": tables, "database": database})
	return nil
}
