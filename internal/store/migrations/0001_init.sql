-- SPDX-License-Identifier: AGPL-3.0-only
-- Initial schema of the internal storage.

CREATE TABLE users (
    id             TEXT PRIMARY KEY,
    username       TEXT NOT NULL UNIQUE COLLATE NOCASE,
    display_name   TEXT NOT NULL,
    email          TEXT NOT NULL DEFAULT '',
    password_hash  TEXT,
    totp_secret    BLOB,
    totp_last_step INTEGER NOT NULL DEFAULT 0,
    webauthn_id    BLOB NOT NULL UNIQUE,
    oidc_issuer    TEXT,
    oidc_subject   TEXT,
    locale         TEXT NOT NULL DEFAULT '',
    disabled       INTEGER NOT NULL DEFAULT 0,
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    UNIQUE (oidc_issuer, oidc_subject)
) STRICT;

CREATE TABLE recovery_codes (
    user_id   TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    used_at   INTEGER,
    PRIMARY KEY (user_id, code_hash)
) STRICT;

CREATE TABLE passkeys (
    id           BLOB PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    credential   TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER
) STRICT;
CREATE INDEX passkeys_user ON passkeys (user_id);

CREATE TABLE invites (
    token_hash BLOB PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
) STRICT;

CREATE TABLE sessions (
    id_hash       BLOB PRIMARY KEY,
    public_id     TEXT NOT NULL UNIQUE,
    user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    csrf_token    TEXT NOT NULL,
    auth_method   TEXT NOT NULL,
    second_factor INTEGER NOT NULL DEFAULT 0,
    ip            TEXT NOT NULL,
    user_agent    TEXT NOT NULL,
    created_at    INTEGER NOT NULL,
    last_seen_at  INTEGER NOT NULL,
    reauth_at     INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX sessions_user ON sessions (user_id);

CREATE TABLE connections (
    id              TEXT PRIMARY KEY,
    name            TEXT NOT NULL UNIQUE COLLATE NOCASE,
    engine          TEXT NOT NULL,
    host            TEXT NOT NULL,
    port            INTEGER NOT NULL,
    database_name   TEXT NOT NULL DEFAULT '',
    tls_mode        TEXT NOT NULL,
    ca_cert         TEXT NOT NULL DEFAULT '',
    environment     TEXT NOT NULL,
    credential_mode TEXT NOT NULL,
    username        TEXT NOT NULL DEFAULT '',
    secret          BLOB,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
) STRICT;

CREATE TABLE user_connection_credentials (
    user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    connection_id TEXT NOT NULL REFERENCES connections (id) ON DELETE CASCADE,
    username      TEXT NOT NULL,
    secret        BLOB NOT NULL,
    updated_at    INTEGER NOT NULL,
    PRIMARY KEY (user_id, connection_id)
) STRICT;

CREATE TABLE role_assignments (
    id            TEXT PRIMARY KEY,
    user_id       TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role          TEXT NOT NULL,
    connection_id TEXT REFERENCES connections (id) ON DELETE CASCADE,
    database_name TEXT,
    schema_name   TEXT,
    source        TEXT NOT NULL DEFAULT 'local',
    created_at    INTEGER NOT NULL
) STRICT;
CREATE INDEX role_assignments_user ON role_assignments (user_id);

CREATE TABLE audit_log (
    seq           INTEGER PRIMARY KEY,
    ts            INTEGER NOT NULL,
    user_id       TEXT NOT NULL DEFAULT '',
    username      TEXT NOT NULL DEFAULT '',
    ip            TEXT NOT NULL DEFAULT '',
    connection_id TEXT NOT NULL DEFAULT '',
    action        TEXT NOT NULL,
    target        TEXT NOT NULL DEFAULT '',
    statement     TEXT NOT NULL DEFAULT '',
    result        TEXT NOT NULL,
    detail        TEXT NOT NULL DEFAULT '',
    prev_hash     TEXT NOT NULL,
    hash          TEXT NOT NULL
) STRICT;
CREATE INDEX audit_log_ts ON audit_log (ts);

-- Where verification starts after old entries were removed by retention.
CREATE TABLE audit_anchor (
    id   INTEGER PRIMARY KEY CHECK (id = 1),
    seq  INTEGER NOT NULL,
    hash TEXT NOT NULL
) STRICT;

CREATE TRIGGER audit_log_no_update BEFORE UPDATE ON audit_log
BEGIN
    SELECT RAISE(ABORT, 'audit log is append-only');
END;

CREATE TRIGGER audit_log_no_delete BEFORE DELETE ON audit_log
BEGIN
    SELECT RAISE(ABORT, 'audit log is append-only');
END;
