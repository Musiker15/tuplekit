# Architecture

Tuplekit is one Go binary with the web interface embedded. The browser never
talks to a database. Every action goes through the server, which checks the
permissions, builds the SQL and writes the audit log.

```mermaid
flowchart LR
    browser["Browser<br/>React interface"]
    proxy["Reverse proxy<br/>Apache2 or nginx, TLS"]

    subgraph server["Tuplekit server: one Go binary"]
        direction TB
        api["API<br/>REST with OpenAPI, Server-Sent Events"]
        auth["Sign-in and sessions<br/>passkeys, password with TOTP, OIDC"]
        authz["Permission checks<br/>roles per connection, database, schema"]
        sqlgen["SQL builder<br/>quoted identifiers, values as parameters"]
        drivers["Drivers with capabilities<br/>PostgreSQL, MariaDB"]
        tasks["Tasks<br/>export, import, backup"]
        audit["Audit log<br/>append-only, hash chain"]
        store[("Internal storage<br/>SQLite, credentials encrypted")]

        api --> auth --> authz
        authz --> sqlgen --> drivers
        authz --> tasks --> drivers
        api -.-> audit
        auth --- store
        audit --- store
    end

    pg[("PostgreSQL 17+")]
    maria[("MariaDB 10.6+")]
    agent["Host agent<br/>phase 4, separate process"]

    browser -- HTTPS --> proxy -- "127.0.0.1 or Unix socket" --> api
    drivers --> pg
    drivers --> maria
    tasks -. "mutual TLS, fixed command list" .-> agent
    agent -.-> pg
    agent -.-> maria

    classDef later stroke-dasharray: 5 5
    class agent later
```

The dashed host agent arrives in phase 4 and will run as a separate process
with its own permissions.

## Principles

- **Drivers report capabilities.** Each driver tells the server what the
  connected database version supports, and the interface only offers those
  features. More database systems can be added later as further drivers.
- **SQL is built on the server only.** Forms send intents such as "add a
  column", never SQL fragments. Free SQL exists only in the SQL editor.
- **The preview is what runs.** The statement shown before an action is
  exactly the statement that is executed.
- **Two kinds of credentials.** A connection either uses a stored database
  account or asks each user for their own database credentials.
- **Long operations are tasks.** Export, import and backup run in the
  background with progress, cancellation and a result log.
- **Bounded memory.** Results are paged and exports streamed. The server never
  holds a whole table in memory.

## Code layout

| Path | Contents |
| --- | --- |
| `cmd/tuplekit` | Entry point and command line (`serve`, `doctor`, ...) |
| `internal/accounts` | Database users and roles: turns intents into `CREATE`/`ALTER`/`DROP` and `GRANT`/`REVOKE` for each engine, hashes passwords, decides which rights are powerful |
| `internal/api` | REST API: route table, sessions, CSRF, permission checks, audit per request |
| `internal/auth` | Password hashing, TOTP, tokens, rate limits |
| `internal/authz` | Roles and permission checks |
| `internal/audit` | Append-only audit log with hash chain |
| `internal/config` | Configuration from TOML and environment variables |
| `internal/data` | Queries on the internal database |
| `internal/ddl` | Table designer: turns intents into DDL for each engine, with names of existing objects taken from the server |
| `internal/dbpool` | Connection pools to the managed servers, per connection, account and database |
| `internal/driver` | Driver interface, host allow list, PostgreSQL and MariaDB drivers |
| `internal/secrets` | Master key and encryption of stored credentials |
| `internal/server` | HTTP server, security headers, static files |
| `internal/sqlexec` | SQL editor: classifies statements by engine, finds `UPDATE` and `DELETE` without `WHERE`, tracks running statements for cancelling |
| `internal/sqlgen` | SQL builder for reading and changing rows; quoted identifiers, values as parameters |
| `internal/store` | SQLite storage and migrations |
| `internal/transfer` | Formats of import and export: CSV (NULL apart from empty text), JSON and SQL, all streamed |
| `internal/version` | Build information and the source link required by the AGPL |
| `web/` | React frontend, embedded into the binary from `web/dist` |
| `api/openapi.yaml` | API description; the TypeScript types are generated from it |
| `deploy/` | Example configurations for Apache2, nginx, systemd and Docker, package scripts and the deployment tests |
| `dev/` | Development environment: toolbox image, Dex, sample data |

Decisions and their reasons are recorded in [docs/adr/](adr/).
