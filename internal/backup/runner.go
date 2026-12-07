// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Musiker15/tuplekit/internal/data"
	"github.com/Musiker15/tuplekit/internal/secrets"
)

// Source is how a job reaches a database server.
type Source struct {
	Target      Target
	ServerMajor int
	// Open connects to another database of the same server, for restore
	// tests; the caller closes the handle.
	Open func(ctx context.Context, database string) (*sql.DB, error)
}

// Runner runs backups, restores and restore tests in the background, a
// few at a time, and keeps their progress.
type Runner struct {
	Store *data.Store
	Keys  *secrets.Keyring
	// Dir holds the backup files; Tmp the private directories of runs.
	Dir   string
	Tmp   string
	Tools Tools
	Log   *slog.Logger
	// MaxJobs limits how many jobs run at once.
	MaxJobs int
	// Timeout limits one job.
	Timeout time.Duration

	once sync.Once
	slot chan struct{}
	mu   sync.Mutex
	jobs map[string]*job
	wg   sync.WaitGroup
}

type job struct {
	bytes  atomic.Int64
	cancel context.CancelFunc
	// backup is the backup the job reads or writes.
	backup string
}

// MinFree is the space a backup needs left on the data disk before it
// starts, so backups cannot fill the disk that the internal database and
// the audit log share.
var MinFree uint64 = 1 << 30

// ErrDiskFull means too little space is left for another backup.
var ErrDiskFull = errors.New("too little free space on the Tuplekit server for another backup")

// Busy tells whether a job works with the backup: the backup itself, a
// restore or a test of it.
func (r *Runner) Busy(backupID string) bool {
	r.init()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.jobs {
		if j.backup == backupID {
			return true
		}
	}
	return false
}

func (r *Runner) init() {
	r.once.Do(func() {
		if r.MaxJobs <= 0 {
			r.MaxJobs = 2
		}
		if r.Timeout <= 0 {
			r.Timeout = 6 * time.Hour
		}
		if r.Log == nil {
			r.Log = slog.Default()
		}
		r.slot = make(chan struct{}, r.MaxJobs)
		r.jobs = map[string]*job{}
	})
}

// NewID returns a random id for a backup or run.
func NewID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Recover marks jobs that a stopped server left running as failed and
// removes their incomplete files and leftover private directories.
func (r *Runner) Recover(ctx context.Context) error {
	r.init()
	files, err := r.Store.FailRunningJobs(ctx, "Tuplekit stopped while this was running.")
	if err != nil {
		return err
	}
	for _, f := range files {
		if p, err := r.path(f); err == nil {
			_ = os.Remove(p)
		}
	}
	dirs, _ := filepath.Glob(filepath.Join(r.Tmp, "run-*"))
	for _, d := range dirs {
		_ = os.RemoveAll(d)
	}
	return nil
}

// Wait waits for running jobs, for a clean shutdown and in tests.
func (r *Runner) Wait() { r.wg.Wait() }

// Progress returns the bytes a running job has handled so far.
func (r *Runner) Progress(id string) (int64, bool) {
	r.init()
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[id]
	if !ok {
		return 0, false
	}
	return j.bytes.Load(), true
}

// Cancel stops a running job. It returns false when none runs.
func (r *Runner) Cancel(id string) bool {
	r.init()
	r.mu.Lock()
	j, ok := r.jobs[id]
	r.mu.Unlock()
	if ok {
		j.cancel()
	}
	return ok
}

// path turns the stored relative file name into a path inside Dir.
func (r *Runner) path(file string) (string, error) {
	p := filepath.Join(r.Dir, filepath.FromSlash(file))
	if rel, err := filepath.Rel(r.Dir, p); err != nil || strings.HasPrefix(rel, "..") {
		return "", errors.New("backup file outside the backup directory")
	}
	return p, nil
}

// start registers a job and runs fn in the background once a slot is free.
func (r *Runner) start(id, backupID string, fn func(ctx context.Context, j *job)) {
	r.init()
	ctx, cancel := context.WithTimeout(context.Background(), r.Timeout)
	j := &job{cancel: cancel, backup: backupID}
	r.mu.Lock()
	r.jobs[id] = j
	r.mu.Unlock()
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer func() {
			cancel()
			r.mu.Lock()
			delete(r.jobs, id)
			r.mu.Unlock()
		}()
		select {
		case r.slot <- struct{}{}:
			defer func() { <-r.slot }()
		case <-ctx.Done():
			fn(ctx, j)
			return
		}
		fn(ctx, j)
	}()
}

// statusOf turns the end of a job into its status and error text.
func statusOf(ctx context.Context, err error) (string, string) {
	switch {
	case err == nil:
		return data.JobDone, ""
	case errors.Is(ctx.Err(), context.Canceled):
		return data.JobCancelled, "Stopped."
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return data.JobFailed, "The job took too long and was stopped."
	}
	return data.JobFailed, err.Error()
}

// tail keeps the last bytes written to it, for the log of a job.
type tail struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.ToValidUTF8(string(t.buf), "")
}

// counter counts the bytes that pass through.
type counter struct {
	w io.Writer
	n *atomic.Int64
}

func (c counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n.Add(int64(n))
	return n, err
}

// StartBackup stores b as running and dumps the database in the
// background. b needs its connection, database, engine and creator; the
// runner fills in the rest.
func (r *Runner) StartBackup(ctx context.Context, b *data.Backup, src Source) error {
	r.init()
	if b.ID == "" {
		b.ID = NewID()
	}
	key, err := NewKey()
	if err != nil {
		return err
	}
	if b.FileKey, err = r.Keys.Encrypt(data.AADBackupKey(b.ID), key); err != nil {
		return err
	}
	b.File = b.ConnectionID + "/" + b.ID + ".tkbk"
	b.Status, b.StartedAt = data.JobRunning, time.Now().UTC()
	path, err := r.path(b.File)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return err
	}
	if free, err := freeBytes(r.Dir); err == nil && free < MinFree {
		return ErrDiskFull
	}
	cmd, err := r.Tools.dumpCommand(ctx, r.Tmp, src.Target, src.ServerMajor)
	if err != nil {
		return err
	}
	b.Tool = cmd.version
	if err := r.Store.CreateBackup(ctx, b); err != nil {
		cmd.cleanup()
		return err
	}
	r.start(b.ID, b.ID, func(ctx context.Context, j *job) {
		defer cmd.cleanup()
		logs := &tail{max: 64 << 10}
		size, err := r.dump(ctx, cmd, path, key, j, logs)
		b.Status, b.Error = statusOf(ctx, err)
		b.FinishedAt, b.SizeBytes, b.Log = time.Now().UTC(), size, logs.String()
		if b.Status != data.JobDone {
			_ = os.Remove(path)
		}
		if err := r.Store.FinishBackup(context.Background(), b); err != nil {
			r.Log.Error("backup: saving the result", "backup", b.ID, "err", err)
		}
		r.Log.Info("backup finished", "backup", b.ID, "status", b.Status, "bytes", size)
		if b.Status == data.JobDone && b.ScheduleID != "" {
			r.prune(b.ScheduleID)
		}
	})
	return nil
}

func (r *Runner) dump(ctx context.Context, cmd *command, path string, key []byte, j *job, logs io.Writer) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // path() keeps it inside the backup directory
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	enc, err := Encrypt(f, key)
	if err != nil {
		return 0, err
	}
	// An argument list, no shell: the program and every argument are fixed
	// or checked by the Tools that prepared cmd.
	c := exec.CommandContext(ctx, cmd.path, cmd.args...) //nolint:gosec // see above
	c.Env, c.Dir = cmd.env, cmd.dir
	c.Stdout, c.Stderr = counter{enc, &j.bytes}, logs
	c.WaitDelay = 5 * time.Second
	if err := c.Run(); err != nil {
		return j.bytes.Load(), fmt.Errorf("%s: %w", filepath.Base(cmd.path), err)
	}
	if err := enc.Close(); err != nil {
		return j.bytes.Load(), err
	}
	if err := f.Sync(); err != nil {
		return j.bytes.Load(), err
	}
	info, err := f.Stat()
	if err != nil {
		return j.bytes.Load(), err
	}
	return info.Size(), f.Close()
}

// OpenSized is Open with the size of the plain content.
func (r *Runner) OpenSized(b *data.Backup) (io.ReadCloser, int64, error) {
	path, err := r.path(b.File)
	if err != nil {
		return nil, 0, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	in, err := r.Open(b)
	return in, PlainSize(info.Size()), err
}

// Open returns the plain content of a finished backup.
func (r *Runner) Open(b *data.Backup) (io.ReadCloser, error) {
	key, err := r.Keys.Decrypt(data.AADBackupKey(b.ID), b.FileKey)
	if err != nil {
		return nil, err
	}
	path, err := r.path(b.File)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path) //nolint:gosec // path() keeps it inside the backup directory
	if err != nil {
		return nil, err
	}
	plain, err := Decrypt(f, key)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{plain, f}, nil
}

// RemoveConnection deletes the backup files of a connection whose rows
// are gone with it.
func (r *Runner) RemoveConnection(connectionID string) {
	if p, err := r.path(connectionID); err == nil && p != filepath.Clean(r.Dir) {
		if err := os.RemoveAll(p); err != nil {
			r.Log.Error("backup: removing the files of a connection", "connection", connectionID, "err", err)
		}
	}
}

// Remove deletes a backup's file and row.
func (r *Runner) Remove(ctx context.Context, b *data.Backup) error {
	if p, err := r.path(b.File); err == nil {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return r.Store.DeleteBackup(ctx, b.ID)
}

// prune removes the oldest backups of a schedule beyond its limit.
func (r *Runner) prune(scheduleID string) {
	ctx := context.Background()
	sc, err := r.scheduleByID(ctx, scheduleID)
	if err != nil || sc == nil {
		return
	}
	list, err := r.Store.ScheduledBackups(ctx, scheduleID)
	if err != nil {
		r.Log.Error("backup: listing old backups", "schedule", scheduleID, "err", err)
		return
	}
	kept := 0
	for _, b := range list {
		if b.Status == data.JobDone && kept < sc.Keep {
			kept++
			continue
		}
		// A backup that is being restored or tested stays for now.
		if r.Busy(b.ID) {
			continue
		}
		if b.Status == data.JobDone || !b.FinishedAt.IsZero() {
			if err := r.Remove(ctx, b); err != nil {
				r.Log.Error("backup: removing an old backup", "backup", b.ID, "err", err)
			}
		}
	}
}

func (r *Runner) scheduleByID(ctx context.Context, id string) (*data.Schedule, error) {
	all, err := r.Store.Schedules(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range all {
		if s.ID == id {
			return s, nil
		}
	}
	return nil, nil
}

// StartRestore restores b into src's database in the background. clean
// drops the dump's objects first (PostgreSQL).
func (r *Runner) StartRestore(ctx context.Context, b *data.Backup, run *data.BackupRun, src Source, clean bool) error {
	r.init()
	cmd, err := r.Tools.restoreCommand(ctx, r.Tmp, src.Target, src.ServerMajor, clean)
	if err != nil {
		return err
	}
	if err := r.newRun(ctx, run, b, data.RunRestore, src.Target.Database); err != nil {
		cmd.cleanup()
		return err
	}
	r.start(run.ID, b.ID, func(ctx context.Context, j *job) {
		defer cmd.cleanup()
		logs := &tail{max: 64 << 10}
		err := r.restore(ctx, b, cmd, j, logs)
		run.Status, run.Detail = statusOf(ctx, err)
		r.finishRun(run, logs)
	})
	return nil
}

func (r *Runner) newRun(ctx context.Context, run *data.BackupRun, b *data.Backup, kind, target string) error {
	if run.ID == "" {
		run.ID = NewID()
	}
	run.BackupID, run.Kind, run.TargetDB = b.ID, kind, target
	run.Status, run.StartedAt = data.JobRunning, time.Now().UTC()
	return r.Store.CreateRun(ctx, run)
}

func (r *Runner) finishRun(run *data.BackupRun, logs *tail) {
	run.FinishedAt, run.Log = time.Now().UTC(), logs.String()
	if err := r.Store.FinishRun(context.Background(), run); err != nil {
		r.Log.Error("backup: saving the result", "run", run.ID, "err", err)
	}
	r.Log.Info("backup run finished", "run", run.ID, "kind", run.Kind, "status", run.Status)
}

func (r *Runner) restore(ctx context.Context, b *data.Backup, cmd *command, j *job, logs io.Writer) error {
	// MariaDB cannot roll a restore back, so a damaged file must not be
	// applied halfway: read it through once first.
	if b.Engine == "mariadb" {
		check, err := r.Open(b)
		if err != nil {
			return err
		}
		_, err = io.Copy(io.Discard, check)
		_ = check.Close()
		if err != nil {
			return err
		}
	}
	in, err := r.Open(b)
	if err != nil {
		return err
	}
	defer in.Close()
	c := exec.CommandContext(ctx, cmd.path, cmd.args...) //nolint:gosec // an argument list prepared by Tools, no shell
	c.Env, c.Dir = cmd.env, cmd.dir
	c.Stdin = io.TeeReader(in, counter{io.Discard, &j.bytes})
	c.Stdout, c.Stderr = logs, logs
	c.WaitDelay = 5 * time.Second
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(cmd.path), err)
	}
	return nil
}

// StartTest restores b into a new temporary database on the same server,
// counts the tables there and drops the database again. admin is a
// connection to another database of the server, which creates and drops
// the temporary one; the runner closes it when the test ends.
func (r *Runner) StartTest(ctx context.Context, b *data.Backup, run *data.BackupRun, src Source, admin *sql.DB) error {
	r.init()
	temp := "tuplekit_restore_test_" + NewID()[:12]
	target := src.Target
	target.Database = temp
	cmd, err := r.Tools.restoreCommand(ctx, r.Tmp, target, src.ServerMajor, false)
	if err != nil {
		_ = admin.Close()
		return err
	}
	if err := r.newRun(ctx, run, b, data.RunTest, temp); err != nil {
		cmd.cleanup()
		_ = admin.Close()
		return err
	}
	r.start(run.ID, b.ID, func(ctx context.Context, j *job) {
		defer cmd.cleanup()
		defer admin.Close()
		logs := &tail{max: 64 << 10}
		tables, err := r.test(ctx, b, cmd, j, logs, src, admin, temp)
		run.Status, run.Detail = statusOf(ctx, err)
		if err == nil {
			run.Detail = fmt.Sprintf("%d", tables)
		}
		r.finishRun(run, logs)
	})
	return nil
}

func (r *Runner) test(ctx context.Context, b *data.Backup, cmd *command, j *job, logs io.Writer,
	src Source, admin *sql.DB, temp string) (int, error) {
	pg := src.Target.Engine == "postgres"
	// temp is made of letters, digits and underscores only.
	quoted := "`" + temp + "`"
	if pg {
		quoted = `"` + temp + `"`
	}
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+quoted); err != nil {
		return 0, fmt.Errorf("creating the test database: %w", err)
	}
	defer func() {
		drop := "DROP DATABASE IF EXISTS " + quoted //nolint:gosec // quoted is the generated name of letters, digits and _
		if pg {
			drop += " WITH (FORCE)"
		}
		dctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := admin.ExecContext(dctx, drop); err != nil {
			r.Log.Error("backup: dropping the test database", "database", temp, "err", err)
		}
	}()
	if err := r.restore(ctx, b, cmd, j, logs); err != nil {
		return 0, err
	}
	var tables int
	if pg {
		db, err := src.Open(ctx, temp)
		if err != nil {
			return 0, err
		}
		defer db.Close()
		err = db.QueryRowContext(ctx, `SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE c.relkind IN ('r', 'p') AND n.nspname NOT IN ('pg_catalog', 'information_schema')
			  AND n.nspname NOT LIKE 'pg_toast%'`).Scan(&tables)
		return tables, err
	}
	err := admin.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'BASE TABLE'`, temp).Scan(&tables)
	return tables, err
}
