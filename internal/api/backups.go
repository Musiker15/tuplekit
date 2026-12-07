// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Musiker15/tuplekit/internal/authz"
	"github.com/Musiker15/tuplekit/internal/backup"
	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/driver"
	"github.com/Musiker15/tuplekit/internal/store"
)

// A backup holds the whole database, so every backup action needs a role
// on the whole database (ADR 0010): any role to list and download, the
// Developer role to create, delete, restore and schedule. A restore test
// creates a database, which acts on the whole server, so it needs the
// Developer role on the whole connection.

// backupTarget checks the connection and the role on the whole database.
func (a *API) backupTarget(r *http.Request, rc *Req, database string, need authz.Level) (*data.Connection, error) {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return nil, err
	}
	if database == "" || len(database) > 128 {
		return nil, invalid("database", "database is required")
	}
	rc.Target = "connection:" + c.Name + " database:" + database
	if !rc.Principal.CanSeeDatabase(c.ID, database) {
		return nil, errNotFound
	}
	if rc.Principal.DataLevel(c.ID, database, "") < need {
		return nil, errForbidden
	}
	return c, nil
}

// backupOf loads a backup of the connection and checks the role on its
// database.
func (a *API) backupOf(r *http.Request, rc *Req, need authz.Level) (*data.Connection, *data.Backup, error) {
	c, err := a.visibleConnection(r, rc)
	if err != nil {
		return nil, nil, err
	}
	b, err := a.data.Backup(r.Context(), pathParam(r, "backup"))
	if errors.Is(err, store.ErrNotFound) || (err == nil && (b.ConnectionID != c.ID || !ownBackup(rc, c, b))) {
		return nil, nil, errNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	if _, err := a.backupTarget(r, rc, b.Database, need); err != nil {
		return nil, nil, err
	}
	rc.Target += " backup:" + b.ID
	return c, b, nil
}

// ownBackup tells whether the user may use a backup at all. On a connection
// where every user signs in with an own database account, a backup holds
// what that account could read, so only its creator sees it (ADR 0010).
func ownBackup(rc *Req, c *data.Connection, b *data.Backup) bool {
	return c.CredentialMode != data.CredentialPerUser || b.CreatedBy == rc.User.Username
}

// systemDatabases are no target for a restore.
var systemDatabases = map[string]bool{
	"template0": true, "template1": true, "mysql": true, "sys": true,
	"information_schema": true, "performance_schema": true,
}

// backupSource builds what a dump program needs to reach a database: the
// checked address of the host, the account and the server's version.
func (a *API) backupSource(ctx context.Context, c *data.Connection, creds accountCredentials, database string) (backup.Source, error) {
	d, ok := driver.Get(driver.Engine(c.Engine))
	if !ok {
		return backup.Source{}, errNotFound
	}
	addr, err := a.allow.Resolve(ctx, nil, c.Host)
	if err != nil {
		return backup.Source{}, err
	}
	// With TLS the MariaDB client gets the host name to check the
	// certificate and resolves it itself. That is only safe for a name the
	// allow list names; a name allowed through an address range could
	// resolve elsewhere by then.
	if c.Engine == string(driver.MariaDB) && c.TLSMode != string(driver.TLSDisable) && addr != c.Host {
		return backup.Source{}, fmt.Errorf("%w: put the host name %s itself on the allow list for backups over TLS",
			driver.ErrHostNotAllowed, c.Host)
	}
	params := func(db string) driver.Params {
		return driver.Params{Host: c.Host, Port: c.Port, Database: db, Username: creds.username, Password: creds.password,
			TLS: driver.TLSMode(c.TLSMode), CACert: c.CACert, Timeout: a.cfg.Connections.ConnectTimeout.Duration,
			Dial: a.allow.Dialer(nil)}
	}
	src := backup.Source{
		Target: backup.Target{Engine: c.Engine, Host: c.Host, Addr: addr, Port: c.Port, Database: database,
			Username: creds.username, Password: creds.password, TLS: c.TLSMode, CACert: c.CACert},
		Open: func(ctx context.Context, db string) (*sql.DB, error) { return d.Open(params(db)) },
	}
	if c.Engine == string(driver.Postgres) {
		db, err := d.Open(params(database))
		if err != nil {
			return src, err
		}
		defer db.Close()
		if err := db.QueryRowContext(ctx, `SELECT current_setting('server_version_num')::int / 10000`).Scan(&src.ServerMajor); err != nil {
			return src, err
		}
	}
	return src, nil
}

// storedCredentials returns the connection's own account, which scheduled
// backups use because no user is signed in for them.
func (a *API) storedCredentials(c *data.Connection) (accountCredentials, error) {
	if c.CredentialMode == data.CredentialPerUser {
		return accountCredentials{}, errors.New("the connection has no stored account")
	}
	creds := accountCredentials{username: c.Username}
	if len(c.Secret) > 0 {
		p, err := a.keys.Decrypt(data.AADConnection(c.ID), c.Secret)
		if err != nil {
			return creds, err
		}
		creds.password = string(p)
	}
	return creds, nil
}

// jobError turns errors of the dump programs into API errors.
func jobError(rc *Req, err error) error {
	switch {
	case errors.Is(err, backup.ErrToolMissing):
		return &Error{Status: http.StatusUnprocessableEntity, Code: "dump_tool_missing", Message: err.Error()}
	case errors.Is(err, backup.ErrToolTooOld):
		return &Error{Status: http.StatusUnprocessableEntity, Code: "dump_tool_too_old", Message: err.Error()}
	case errors.Is(err, backup.ErrDiskFull):
		return &Error{Status: http.StatusInsufficientStorage, Code: "disk_full", Message: err.Error()}
	}
	return dbError(rc, err)
}

type backupView struct {
	*data.Backup
	// Progress is the number of bytes written so far while it runs.
	Progress int64            `json:"progress_bytes"`
	Runs     []*backupRunView `json:"runs"`
}

type backupRunView struct {
	*data.BackupRun
	Progress int64 `json:"progress_bytes"`
}

func (a *API) getBackups(w http.ResponseWriter, r *http.Request, rc *Req) error {
	database := r.URL.Query().Get("database")
	c, err := a.backupTarget(r, rc, database, authz.Read)
	if err != nil {
		return err
	}
	ctx := r.Context()
	list, err := a.data.Backups(ctx, c.ID, database)
	if err != nil {
		return err
	}
	out := make([]backupView, 0, len(list))
	for _, b := range list {
		if !ownBackup(rc, c, b) {
			continue
		}
		// The program's output is only of use when something failed.
		b.Log = logTail(b.Status, b.Log)
		v := backupView{Backup: b, Runs: []*backupRunView{}}
		v.Progress, _ = a.backups.Progress(b.ID)
		runs, err := a.data.Runs(ctx, b.ID)
		if err != nil {
			return err
		}
		for _, run := range runs {
			run.Log = logTail(run.Status, run.Log)
			rv := &backupRunView{BackupRun: run}
			rv.Progress, _ = a.backups.Progress(run.ID)
			v.Runs = append(v.Runs, rv)
		}
		out = append(out, v)
	}
	var schedule *data.Schedule
	if sc, err := a.data.ScheduleFor(ctx, c.ID, database); err == nil {
		schedule = sc
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"writable":     rc.Principal.DataLevel(c.ID, database, "") >= authz.Structure,
		"can_test":     rc.Principal.DataLevel(c.ID, "", "") >= authz.Structure,
		"can_schedule": c.CredentialMode != data.CredentialPerUser,
		"production":   c.Environment == data.EnvProduction,
		"schedule":     schedule,
		"backups":      out,
	})
	return nil
}

// logTail keeps the end of a failed job's output for the list.
func logTail(status, log string) string {
	if status != data.JobFailed {
		return ""
	}
	if len(log) > 4096 {
		log = log[len(log)-4096:]
	}
	return strings.ToValidUTF8(log, "")
}

type backupRequest struct {
	Database string `json:"database"`
}

func (a *API) postBackup(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in backupRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := a.backupTarget(r, rc, in.Database, authz.Structure)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	creds, err := a.credentials(ctx, rc, c)
	if err != nil {
		return err
	}
	src, err := a.backupSource(ctx, c, creds, in.Database)
	if err != nil {
		return jobError(rc, err)
	}
	b := &data.Backup{ConnectionID: c.ID, Database: in.Database, Engine: c.Engine, CreatedBy: rc.User.Username}
	if err := a.backups.StartBackup(ctx, b, src); err != nil {
		return jobError(rc, err)
	}
	rc.Target += " backup:" + b.ID
	writeJSON(w, http.StatusAccepted, map[string]any{"id": b.ID})
	return nil
}

type cancelRequest struct {
	// Run names a restore or test of the backup; empty stops the backup.
	Run string `json:"run"`
}

func (a *API) postBackupCancel(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in cancelRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	c, b, err := a.backupOf(r, rc, authz.Read)
	if err != nil {
		return err
	}
	// Stopping needs the right that started it: Developer on the backup's
	// database, on a restore's target, or on the whole connection for a test.
	id, allowed := b.ID, rc.Principal.DataLevel(c.ID, b.Database, "") >= authz.Structure
	if in.Run != "" {
		runs, err := a.data.Runs(r.Context(), b.ID)
		if err != nil {
			return err
		}
		id, allowed = "", false
		for _, run := range runs {
			if run.ID != in.Run {
				continue
			}
			id = run.ID
			if run.Kind == data.RunTest {
				allowed = rc.Principal.DataLevel(c.ID, "", "") >= authz.Structure
			} else {
				allowed = rc.Principal.DataLevel(c.ID, run.TargetDB, "") >= authz.Structure
			}
		}
	}
	if !allowed && id != "" {
		return errForbidden
	}
	if id == "" || !a.backups.Cancel(id) {
		return errorf(http.StatusConflict, "job_not_running", "nothing of this backup is running")
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

var unsafeFileChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (a *API) getBackupDownload(w http.ResponseWriter, r *http.Request, rc *Req) error {
	c, b, err := a.backupOf(r, rc, authz.Read)
	if err != nil {
		return err
	}
	if b.Status != data.JobDone {
		return errorf(http.StatusConflict, "backup_not_done", "the backup did not finish")
	}
	in, size, err := a.backups.OpenSized(b)
	if err != nil {
		return &Error{Status: http.StatusGone, Code: "backup_file_missing", Message: "the backup file cannot be read"}
	}
	defer in.Close()
	// The page asks first whether the download may start (a fresh
	// confirmation may be needed) and then lets the browser fetch it.
	if r.URL.Query().Get("check") == "1" {
		rc.note("check", true)
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	ext := ".dump"
	if b.Engine == string(driver.MariaDB) {
		ext = ".sql"
	}
	name := unsafeFileChars.ReplaceAllString(c.Name+"-"+b.Database, "_") + "-" + b.StartedAt.Format("20060102-1504") + ext
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	// With the length announced, a file that turns out damaged midway ends
	// as an incomplete download, never as a complete-looking one.
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	n, err := io.Copy(w, in)
	rc.note("bytes", n)
	if err != nil {
		rc.Result = "error"
		rc.note("detail", truncate(err.Error(), 300))
		rc.abort = true
	}
	return nil
}

func (a *API) deleteBackup(w http.ResponseWriter, r *http.Request, rc *Req) error {
	_, b, err := a.backupOf(r, rc, authz.Structure)
	if err != nil {
		return err
	}
	if b.Status == data.JobRunning || a.backups.Busy(b.ID) {
		return errorf(http.StatusConflict, "backup_running", "the backup or a restore or test of it is still running")
	}
	if err := a.backups.Remove(r.Context(), b); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type restoreRequest struct {
	// Database is the database to restore into, on the same connection.
	Database string `json:"database"`
	// Confirm must repeat the target database's name.
	Confirm string `json:"confirm"`
}

func (a *API) postBackupRestore(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in restoreRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	c, b, err := a.backupOf(r, rc, authz.Read)
	if err != nil {
		return err
	}
	if b.Status != data.JobDone {
		return errorf(http.StatusConflict, "backup_not_done", "the backup did not finish")
	}
	// Restoring overwrites the target, so the role on it decides.
	if _, err := a.backupTarget(r, rc, in.Database, authz.Structure); err != nil {
		return err
	}
	if systemDatabases[in.Database] {
		return invalid("database", "a system database is no target for a restore")
	}
	rc.Target += " backup:" + b.ID
	if in.Confirm != in.Database {
		return &Error{Status: http.StatusUnprocessableEntity, Code: "confirm_database", Field: "confirm",
			Message: "type the name of the database to restore into"}
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	creds, err := a.credentials(ctx, rc, c)
	if err != nil {
		return err
	}
	src, err := a.backupSource(ctx, c, creds, in.Database)
	if err != nil {
		return jobError(rc, err)
	}
	run := &data.BackupRun{CreatedBy: rc.User.Username}
	if err := a.backups.StartRestore(ctx, b, run, src, true); err != nil {
		return jobError(rc, err)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"id": run.ID})
	return nil
}

func (a *API) postBackupTest(w http.ResponseWriter, r *http.Request, rc *Req) error {
	c, b, err := a.backupOf(r, rc, authz.Read)
	if err != nil {
		return err
	}
	if rc.Principal.DataLevel(c.ID, "", "") < authz.Structure {
		return errForbidden
	}
	if b.Status != data.JobDone {
		return errorf(http.StatusConflict, "backup_not_done", "the backup did not finish")
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	creds, err := a.credentials(ctx, rc, c)
	if err != nil {
		return err
	}
	src, err := a.backupSource(ctx, c, creds, b.Database)
	if err != nil {
		return jobError(rc, err)
	}
	// The temporary database is created from the connection's own
	// database, which stays connected while the test runs.
	from := c.Database
	if from == "" {
		from = b.Database
	}
	admin, err := src.Open(ctx, from)
	if err != nil {
		return dbError(rc, err)
	}
	if err := admin.PingContext(ctx); err != nil {
		_ = admin.Close()
		return dbError(rc, err)
	}
	run := &data.BackupRun{CreatedBy: rc.User.Username}
	if err := a.backups.StartTest(ctx, b, run, src, admin); err != nil {
		return jobError(rc, err)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"id": run.ID})
	return nil
}

type scheduleRequest struct {
	Database   string `json:"database"`
	EveryHours int    `json:"every_hours"`
	AtMinute   int    `json:"at_minute"`
	Weekday    int    `json:"weekday"`
	Keep       int    `json:"keep"`
	Enabled    bool   `json:"enabled"`
}

func (a *API) putBackupSchedule(w http.ResponseWriter, r *http.Request, rc *Req) error {
	var in scheduleRequest
	if err := decode(r, &in); err != nil {
		return err
	}
	c, err := a.backupTarget(r, rc, in.Database, authz.Structure)
	if err != nil {
		return err
	}
	switch {
	case c.CredentialMode == data.CredentialPerUser:
		return &Error{Status: http.StatusUnprocessableEntity, Code: "schedule_needs_stored_account",
			Message: "scheduled backups need a connection with a stored database account"}
	case in.EveryHours < 0 || in.EveryHours > 168:
		return invalid("every_hours", "every_hours is 0 to 168")
	case in.AtMinute < 0 || in.AtMinute >= 24*60:
		return invalid("at_minute", "at_minute is 0 to 1439")
	case in.Weekday < -1 || in.Weekday > 6:
		return invalid("weekday", "weekday is -1 (every day) or 0 (Sunday) to 6")
	case in.Keep < 1 || in.Keep > 365:
		return invalid("keep", "keep is 1 to 365")
	}
	sc := &data.Schedule{ID: backup.NewID(), ConnectionID: c.ID, Database: in.Database, EveryHours: in.EveryHours,
		AtMinute: in.AtMinute, Weekday: in.Weekday, Keep: in.Keep, Enabled: in.Enabled, CreatedBy: rc.User.Username,
		CreatedAt: a.now().UTC()}
	if err := a.data.PutSchedule(r.Context(), sc); err != nil {
		return err
	}
	rc.note("schedule", fmt.Sprintf("every_hours=%d at_minute=%d weekday=%d keep=%d enabled=%v",
		in.EveryHours, in.AtMinute, in.Weekday, in.Keep, in.Enabled))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) deleteBackupSchedule(w http.ResponseWriter, r *http.Request, rc *Req) error {
	database := r.URL.Query().Get("database")
	c, err := a.backupTarget(r, rc, database, authz.Structure)
	if err != nil {
		return err
	}
	// Deleting a schedule that does not exist is fine: the goal holds.
	if err := a.data.DeleteSchedule(r.Context(), c.ID, database); err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// RunBackupSchedules starts due scheduled backups until ctx ends.
func (a *API) RunBackupSchedules(ctx context.Context) {
	a.backups.Schedule(ctx, func(ctx context.Context, sc *data.Schedule) error {
		c, err := a.data.ConnectionByID(ctx, sc.ConnectionID)
		if err != nil {
			return err
		}
		creds, err := a.storedCredentials(c)
		if err != nil {
			return err
		}
		sctx, cancel := context.WithTimeout(ctx, introspectionTimeout)
		defer cancel()
		src, err := a.backupSource(sctx, c, creds, sc.Database)
		if err != nil {
			return err
		}
		b := &data.Backup{ConnectionID: c.ID, Database: sc.Database, Engine: c.Engine, ScheduleID: sc.ID,
			CreatedBy: "schedule"}
		if err := a.backups.StartBackup(sctx, b, src); err != nil {
			return err
		}
		a.log.Info("scheduled backup started", "backup", b.ID, "connection", c.Name, "database", sc.Database,
			"at", time.Now().UTC().Format(time.RFC3339))
		return nil
	})
}
