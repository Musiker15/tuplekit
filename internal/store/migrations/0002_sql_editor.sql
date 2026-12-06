-- SPDX-License-Identifier: AGPL-3.0-only
-- History and saved queries of the SQL editor, per user.

CREATE TABLE query_history (
    id            INTEGER PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    connection_id TEXT NOT NULL REFERENCES connections (id) ON DELETE CASCADE,
    database_name TEXT NOT NULL,
    schema_name   TEXT NOT NULL DEFAULT '',
    sql           TEXT NOT NULL,
    status        TEXT NOT NULL,
    row_count     INTEGER NOT NULL DEFAULT 0,
    duration_ms   INTEGER NOT NULL DEFAULT 0,
    executed_at   INTEGER NOT NULL
) STRICT;
CREATE INDEX query_history_user ON query_history (user_id, id);

CREATE TABLE saved_queries (
    id            TEXT PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name          TEXT NOT NULL,
    sql           TEXT NOT NULL,
    connection_id TEXT REFERENCES connections (id) ON DELETE SET NULL,
    database_name TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL,
    UNIQUE (user_id, name)
) STRICT;
