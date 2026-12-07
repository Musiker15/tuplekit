// SPDX-License-Identifier: AGPL-3.0-only

package data

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Musiker15/tuplekit/internal/store"
)

// Status of a backup or a restore run.
const (
	JobRunning   = "running"
	JobDone      = "done"
	JobFailed    = "failed"
	JobCancelled = "cancelled"
)

// Kinds of backup runs.
const (
	RunRestore = "restore"
	RunTest    = "test"
)

// AADBackupKey is the associated data of a backup file's key.
func AADBackupKey(backupID string) string { return "backup:" + backupID + ":key" }

// Backup is one dump file.
type Backup struct {
	ID           string    `json:"id"`
	ConnectionID string    `json:"connection_id"`
	Database     string    `json:"database"`
	Engine       string    `json:"engine"`
	ScheduleID   string    `json:"schedule_id"`
	Status       string    `json:"status"`
	CreatedBy    string    `json:"created_by"`
	StartedAt    time.Time `json:"started_at"`
	FinishedAt   time.Time `json:"finished_at"`
	SizeBytes    int64     `json:"size_bytes"`
	File         string    `json:"-"`
	FileKey      []byte    `json:"-"`
	Tool         string    `json:"tool"`
	Log          string    `json:"log"`
	Error        string    `json:"error"`
}

// BackupRun is a restore or a restore test of a backup.
type BackupRun struct {
	ID         string    `json:"id"`
	BackupID   string    `json:"backup_id"`
	Kind       string    `json:"kind"`
	TargetDB   string    `json:"target_database"`
	Status     string    `json:"status"`
	CreatedBy  string    `json:"created_by"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Detail     string    `json:"detail"`
	Log        string    `json:"log"`
}

// Schedule runs backups of a database regularly.
type Schedule struct {
	ID           string    `json:"id"`
	ConnectionID string    `json:"connection_id"`
	Database     string    `json:"database"`
	EveryHours   int       `json:"every_hours"`
	AtMinute     int       `json:"at_minute"`
	Weekday      int       `json:"weekday"`
	Keep         int       `json:"keep"`
	Enabled      bool      `json:"enabled"`
	CreatedBy    string    `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
	LastRunAt    time.Time `json:"last_run_at"`
}

func unixOrZero(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(v, 0).UTC()
}

func toUnix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

const backupColumns = `id, connection_id, database_name, engine, coalesce(schedule_id, ''), status, created_by,
	started_at, finished_at, size_bytes, file, file_key, tool, log, error`

func scanBackup(s interface{ Scan(...any) error }) (*Backup, error) {
	var b Backup
	var started, finished int64
	err := s.Scan(&b.ID, &b.ConnectionID, &b.Database, &b.Engine, &b.ScheduleID, &b.Status, &b.CreatedBy,
		&started, &finished, &b.SizeBytes, &b.File, &b.FileKey, &b.Tool, &b.Log, &b.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	b.StartedAt, b.FinishedAt = unixOrZero(started), unixOrZero(finished)
	return &b, nil
}

// CreateBackup stores a new backup, usually with status running.
func (s *Store) CreateBackup(ctx context.Context, b *Backup) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO backups (id, connection_id, database_name, engine, schedule_id,
		status, created_by, started_at, file, file_key) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.ConnectionID, b.Database, b.Engine, nullable(b.ScheduleID), b.Status, b.CreatedBy, toUnix(b.StartedAt), b.File, b.FileKey)
	return err
}

// FinishBackup records the outcome of a backup.
func (s *Store) FinishBackup(ctx context.Context, b *Backup) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE backups SET status = ?, finished_at = ?, size_bytes = ?, tool = ?, log = ?, error = ?
		WHERE id = ?`, b.Status, toUnix(b.FinishedAt), b.SizeBytes, b.Tool, b.Log, b.Error, b.ID)
	return err
}

// Backup returns one backup.
func (s *Store) Backup(ctx context.Context, id string) (*Backup, error) {
	return scanBackup(s.DB.QueryRowContext(ctx, `SELECT `+backupColumns+` FROM backups WHERE id = ?`, id))
}

// Backups lists the backups of a database, newest first.
func (s *Store) Backups(ctx context.Context, connectionID, database string) ([]*Backup, error) {
	return s.queryBackups(ctx, `SELECT `+backupColumns+` FROM backups WHERE connection_id = ? AND database_name = ?
		ORDER BY started_at DESC, rowid DESC`, connectionID, database)
}

// RunningBackups lists backups left running, for example by a restart.
func (s *Store) RunningBackups(ctx context.Context) ([]*Backup, error) {
	return s.queryBackups(ctx, `SELECT `+backupColumns+` FROM backups WHERE status = ?`, JobRunning)
}

// ScheduledBackups lists the finished backups of a schedule, newest first.
func (s *Store) ScheduledBackups(ctx context.Context, scheduleID string) ([]*Backup, error) {
	return s.queryBackups(ctx, `SELECT `+backupColumns+` FROM backups WHERE schedule_id = ? AND status <> ?
		ORDER BY started_at DESC, rowid DESC`, scheduleID, JobRunning)
}

func (s *Store) queryBackups(ctx context.Context, q string, args ...any) ([]*Backup, error) {
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Backup{}
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// DeleteBackup removes a backup and its runs; the caller removes the file.
func (s *Store) DeleteBackup(ctx context.Context, id string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM backups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// CreateRun stores a new restore or restore test.
func (s *Store) CreateRun(ctx context.Context, r *BackupRun) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO backup_runs (id, backup_id, kind, target_db, status, created_by, started_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, r.ID, r.BackupID, r.Kind, r.TargetDB, r.Status, r.CreatedBy, toUnix(r.StartedAt))
	return err
}

// FinishRun records the outcome of a run.
func (s *Store) FinishRun(ctx context.Context, r *BackupRun) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE backup_runs SET status = ?, finished_at = ?, detail = ?, log = ? WHERE id = ?`,
		r.Status, toUnix(r.FinishedAt), r.Detail, r.Log, r.ID)
	return err
}

// Runs lists the restores and tests of a backup, newest first.
func (s *Store) Runs(ctx context.Context, backupID string) ([]*BackupRun, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, backup_id, kind, target_db, status, created_by, started_at,
		finished_at, detail, log FROM backup_runs WHERE backup_id = ? ORDER BY started_at DESC, rowid DESC`, backupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*BackupRun{}
	for rows.Next() {
		var r BackupRun
		var started, finished int64
		if err := rows.Scan(&r.ID, &r.BackupID, &r.Kind, &r.TargetDB, &r.Status, &r.CreatedBy, &started, &finished,
			&r.Detail, &r.Log); err != nil {
			return nil, err
		}
		r.StartedAt, r.FinishedAt = unixOrZero(started), unixOrZero(finished)
		out = append(out, &r)
	}
	return out, rows.Err()
}

// FailRunningJobs marks backups and runs left running by a stopped server
// as failed and returns the files of those backups.
func (s *Store) FailRunningJobs(ctx context.Context, reason string) ([]string, error) {
	left, err := s.RunningBackups(ctx)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(left))
	for _, b := range left {
		files = append(files, b.File)
	}
	t := now()
	if _, err := s.DB.ExecContext(ctx, `UPDATE backups SET status = ?, finished_at = ?, error = ? WHERE status = ?`,
		JobFailed, t, reason, JobRunning); err != nil {
		return nil, err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE backup_runs SET status = ?, finished_at = ?, detail = ? WHERE status = ?`,
		JobFailed, t, reason, JobRunning)
	return files, err
}

const scheduleColumns = `id, connection_id, database_name, every_hours, at_minute, weekday, keep, enabled, created_by,
	created_at, last_run_at`

func scanSchedule(s interface{ Scan(...any) error }) (*Schedule, error) {
	var sc Schedule
	var created, last int64
	var enabled int
	err := s.Scan(&sc.ID, &sc.ConnectionID, &sc.Database, &sc.EveryHours, &sc.AtMinute, &sc.Weekday, &sc.Keep, &enabled,
		&sc.CreatedBy, &created, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sc.Enabled = enabled != 0
	sc.CreatedAt, sc.LastRunAt = unixOrZero(created), unixOrZero(last)
	return &sc, nil
}

// PutSchedule creates or replaces the schedule of a database.
func (s *Store) PutSchedule(ctx context.Context, sc *Schedule) error {
	enabled := 0
	if sc.Enabled {
		enabled = 1
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO backup_schedules (id, connection_id, database_name, every_hours,
		at_minute, weekday, keep, enabled, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (connection_id, database_name) DO UPDATE SET every_hours = excluded.every_hours,
		at_minute = excluded.at_minute, weekday = excluded.weekday, keep = excluded.keep, enabled = excluded.enabled,
		created_by = excluded.created_by, created_at = excluded.created_at`,
		sc.ID, sc.ConnectionID, sc.Database, sc.EveryHours, sc.AtMinute, sc.Weekday, sc.Keep, enabled, sc.CreatedBy, toUnix(sc.CreatedAt))
	return err
}

// ScheduleFor returns the schedule of a database.
func (s *Store) ScheduleFor(ctx context.Context, connectionID, database string) (*Schedule, error) {
	return scanSchedule(s.DB.QueryRowContext(ctx, `SELECT `+scheduleColumns+` FROM backup_schedules
		WHERE connection_id = ? AND database_name = ?`, connectionID, database))
}

// Schedules lists every enabled schedule.
func (s *Store) Schedules(ctx context.Context) ([]*Schedule, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+scheduleColumns+` FROM backup_schedules WHERE enabled = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Schedule{}
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// DeleteSchedule removes the schedule of a database; its backups stay.
func (s *Store) DeleteSchedule(ctx context.Context, connectionID, database string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM backup_schedules WHERE connection_id = ? AND database_name = ?`,
		connectionID, database)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return store.ErrNotFound
	}
	return nil
}

// MarkScheduleRun records when a schedule last started a backup.
func (s *Store) MarkScheduleRun(ctx context.Context, id string, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE backup_schedules SET last_run_at = ? WHERE id = ?`, at.Unix(), id)
	return err
}
