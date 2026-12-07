-- SPDX-License-Identifier: AGPL-3.0-only
-- Logical backups, their schedules, and restores and restore tests.

CREATE TABLE backup_schedules (
    id            TEXT PRIMARY KEY,
    connection_id TEXT NOT NULL REFERENCES connections (id) ON DELETE CASCADE,
    database_name TEXT NOT NULL,
    -- every_hours > 0 runs every n hours; otherwise daily at at_minute
    -- (minutes after midnight, UTC), on weekday 0 to 6 or every day (-1).
    every_hours   INTEGER NOT NULL DEFAULT 0,
    at_minute     INTEGER NOT NULL DEFAULT 0,
    weekday       INTEGER NOT NULL DEFAULT -1,
    keep          INTEGER NOT NULL,
    enabled       INTEGER NOT NULL DEFAULT 1,
    created_by    TEXT NOT NULL,
    created_at    INTEGER NOT NULL,
    last_run_at   INTEGER NOT NULL DEFAULT 0,
    UNIQUE (connection_id, database_name)
) STRICT;

CREATE TABLE backups (
    id            TEXT PRIMARY KEY,
    connection_id TEXT NOT NULL REFERENCES connections (id) ON DELETE CASCADE,
    database_name TEXT NOT NULL,
    engine        TEXT NOT NULL,
    schedule_id   TEXT REFERENCES backup_schedules (id) ON DELETE SET NULL,
    status        TEXT NOT NULL, -- running, done, failed, cancelled
    created_by    TEXT NOT NULL,
    started_at    INTEGER NOT NULL,
    finished_at   INTEGER NOT NULL DEFAULT 0,
    size_bytes    INTEGER NOT NULL DEFAULT 0,
    file          TEXT NOT NULL,
    -- The random key of the file, encrypted with the master key.
    file_key      BLOB NOT NULL,
    tool          TEXT NOT NULL DEFAULT '',
    log           TEXT NOT NULL DEFAULT '',
    error         TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX backups_target ON backups (connection_id, database_name, started_at);

-- Restores and restore tests of a backup.
CREATE TABLE backup_runs (
    id            TEXT PRIMARY KEY,
    backup_id     TEXT NOT NULL REFERENCES backups (id) ON DELETE CASCADE,
    kind          TEXT NOT NULL, -- restore, test
    target_db     TEXT NOT NULL,
    status        TEXT NOT NULL, -- running, done, failed, cancelled
    created_by    TEXT NOT NULL,
    started_at    INTEGER NOT NULL,
    finished_at   INTEGER NOT NULL DEFAULT 0,
    detail        TEXT NOT NULL DEFAULT '',
    log           TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX backup_runs_backup ON backup_runs (backup_id, started_at);
