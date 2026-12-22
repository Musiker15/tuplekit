# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Security

- Tuplekit is built with Go 1.27.5, which fixes six vulnerabilities in the
  standard library packages `net/http`, `mime/multipart` and `encoding/json`.

## [0.2.0] - 2026-12-07

The second release: milestones M2 and M3 of the plan. Besides working with
data, Tuplekit now covers running the server: database users and
privileges, the server overview, configuration, maintenance, backups with
restore tests, query analysis and, on PostgreSQL, extensions and row-level
security.

It also fixes several ways in which the SQL editor, the SQL file import and
the table designer of 0.1.0 let a change run with fewer rights than it
needed, or without the confirmation for a change of every row; see
Security. Only the latest
release receives security fixes, so please update from 0.1.0.

### Added

- PostgreSQL security: the Structure tab of a table shows its row-level
  security and policies, switches it on or off, holds the owner to it and
  deletes policies; new policies start from a template in the SQL editor.
  The database users page grants and revokes default privileges for
  objects a role creates from now on. The server configuration page lists
  the `pg_hba.conf` rules.

- Query plans in the SQL editor: "Show plan" draws the plan of a statement
  as a diagram with each step's share of the cost, "Run and measure" adds
  the measured time and rows, and a table shows the same steps. The server
  overview lists the costliest statements from `pg_stat_statements` or
  MariaDB's `performance_schema`, by total time, time per call or calls.

- Backups: logical backups of a database with `pg_dump` or `mariadb-dump`
  as background jobs, with progress and a stop button. Files are stored
  encrypted with a key per file. They can be downloaded and restored after
  a passkey or TOTP confirmation, and a restore test restores into a
  temporary database and counts the tables. Schedules run backups daily,
  weekly or every few hours and keep the newest ones. `rotate-key` also
  re-encrypts the backup keys.

- Table maintenance in the Structure tab: `VACUUM`, `ANALYZE`, `VACUUM
  (FULL)` and `REINDEX` (also without locking) on PostgreSQL, `ANALYZE`,
  `CHECK`, `OPTIMIZE` and `REPAIR TABLE` on MariaDB, for the Developer role,
  each with an explanation, an SQL preview, a stop button and the server's
  messages. Operations that lock the table ask for its name on production
  connections.

- Server configuration: a page per connection lists the settings of the
  database server with the server's explanation and when a change takes
  effect. With the Developer role on the whole connection a setting can be
  changed or reset after an SQL preview and a passkey or TOTP confirmation,
  on PostgreSQL with `ALTER SYSTEM` and a reload, on MariaDB with
  `SET GLOBAL`. Settings that can hold a password are masked.

- Extensions of a PostgreSQL database: a page lists the installed ones and
  the ones the server offers. With the Developer role on the whole database
  they can be installed into a chosen schema and version, updated to another
  version and removed, each after an SQL preview. On production connections
  the name is typed to confirm.
- Partitions of PostgreSQL tables: the Structure tab of a partitioned table
  shows its key and its partitions with bounds, rows and sizes, and a
  partition shows what it belongs to. A search for a partition's exact name
  finds it in the object tree, which otherwise leaves partitions out.
- Actions on objects, each with an SQL preview and for the Developer role:
  restart a sequence at a chosen value, switch a MariaDB event on or off (it keeps its definer),
  and refresh a PostgreSQL materialized view, also without locking it when
  it has a unique index. PostgreSQL materialized views get a page with
  their definition and can be deleted there. On production connections the
  name is typed to confirm.
- MariaDB storage engines: the table designer shows a table's engine and
  changes it to one the server offers. This counts as a destructive change,
  so production connections ask for the table name.
- Definition editor: forms create and change PostgreSQL functions,
  procedures and triggers. Tuplekit writes the statement from the fields and
  shows it before it runs; names, types and the body are quoted by the
  database server. A change keeps the object's name, arguments and the
  settings the form does not show, and on production connections the name is
  typed to confirm it. It needs the Developer role on the whole database.
  Views and MariaDB's objects open in the SQL editor with their definition.
  Views now have a page with their definition and can be deleted there.
- Functions, procedures, triggers and sequences in the object tree, on
  PostgreSQL also types and domains, on MariaDB events, each with its
  details and its definition. Developers can delete them after an SQL
  preview; on production connections the name is typed to confirm. MariaDB
  sequences are no longer listed as tables.
- Server overview: the sessions of a database server with their statements,
  durations and waits, who blocks whom, the locks, and the sizes of
  databases and their largest tables. Statements can be stopped and
  sessions ended after a confirmation, on production connections also with
  a passkey or TOTP code. Sessions and locks need a role on the whole
  connection; sizes follow the user's roles.
- Database users: list the users and roles of a server, create and drop
  them, set passwords, properties and memberships, and grant or revoke
  privileges on the server, databases, schemas, tables and sequences, each
  with a short explanation. Every change shows its SQL first and needs a
  passkey or TOTP confirmation; powerful rights such as `SUPERUSER` or
  MariaDB's `FILE` also need the account name. PostgreSQL gets passwords
  only as a SCRAM-SHA-256 verifier; MariaDB hashes them on a connection
  kept out of its general and slow log, and refuses while its audit plugin
  logs queries. Hashes are masked in the preview and the audit log.
  Managing accounts needs a role on the whole connection.

### Fixed

- The table page no longer links to the SQL editor for users whose role
  covers only one schema; the editor refused them anyway.

### Security

- In the SQL editor, statements for the whole server or its host
  (`ALTER SYSTEM`, `SET GLOBAL`, roles, users, databases, tablespaces,
  grants of roles and on shared objects, `COPY` or `LOAD` with server files
  or programs) now need the Developer role on the whole connection. A
  Developer of one PostgreSQL database could run them before.
- A MariaDB versioned comment such as `/*!999999 SELECT */` in front of a
  change no longer makes it count as a read in the SQL editor. The
  classifier reads such statements with and without these comments and
  keeps the stronger result.
- A comment nested in a MariaDB executable comment, a `--` without a space
  after it, words such as `1where` and a no-break space before `WHERE` no
  longer hide a change from the SQL editor either. A statement with a
  nested comment needs the Developer role on the whole connection.
- Names that look like keywords no longer pass for a `WHERE`: a word
  after `.`, a label after `AS` on PostgreSQL, and `$where` or `@x.where`
  on MariaDB.
- The SQL editor and the file import read strings the way their session
  does. A server or account with `NO_BACKSLASH_ESCAPES`, `ANSI_QUOTES`,
  `MSSQL` or `standard_conforming_strings = off` could hide `INTO OUTFILE`
  or a missing `WHERE` inside what looked like a string. The import reads
  the setting again before each statement where it matters, and sessions
  that do not use UTF-8 are refused.
- An SQL file for PostgreSQL may no longer begin or end a transaction. It
  runs in one, and a `COMMIT` in it saved half the file even when a later
  statement failed.
- On PostgreSQL, changes in the SQL editor and the file import ran over
  the simple protocol, which runs every statement in one text. They now go
  over the extended protocol, which refuses a second one.
- SQL files are split the way the classifier reads them: a doubled quote
  in a string with backslash escapes keeps the string open, MariaDB's `--`
  needs a space after it, dollar tags may contain any letter, and a `SET`
  of the string mode changes how the rest of the file is read.
- `DO` blocks on PostgreSQL need the Developer role on the whole
  connection. They counted as data changes, so an Editor could run DDL
  inside one.
- On MariaDB the SQL editor now needs a role on the whole connection. A role
  on one database was enough before, although a statement can name every
  database on the server. Roles on one database still cover the object
  tree, the data table and the table designer.
- A foreign key now needs the Editor role or higher on the referenced
  table's schema, on MariaDB its database. Being able to see it was enough
  before, although the key holds back deletes and updates there.

## [0.1.0] - 2026-12-06

The first release: milestone M1 of the plan. Tuplekit can browse and edit
data, run SQL, design tables and import and export them, on PostgreSQL 17 to
19 and MariaDB 10.6 to 11.8.

### Added

- Import and export: download a table as CSV, JSON or SQL, streamed while
  the server reads it, and import CSV or JSON files of up to 1 GiB in one
  transaction, with progress and a stop button. SQL files run from the SQL
  editor page after every statement was checked against the role.
- Table designer: create tables, add, change and drop columns, and manage
  primary keys, foreign keys, `UNIQUE` and `CHECK` constraints, indexes and
  comments. Every change shows its SQL before it runs. New names, comments
  and values are quoted by the database server itself. PostgreSQL runs a
  change in one transaction; for MariaDB the interface warns that structure
  changes cannot be rolled back. Dropping a table or column on a production
  connection needs the table name.
- SQL editor with syntax highlighting, completion from the schema, tabs,
  history and saved queries. Statements can be stopped while they run, also on
  the database server. Your role decides what may run: reads need Viewer,
  data changes Editor, everything else Developer, and the editor needs a role
  on the whole database. Reads run in a read-only transaction, `UPDATE` and
  `DELETE` without `WHERE` ask first, and a dry run rolls the change back.
- Data table for tables and views: paging, sorting, filters, and adding,
  changing and deleting rows. Every change shows its SQL first, and only the
  previewed statements run, in one transaction that must hit exactly one row
  per change. Deleting rows on a production connection needs the table name.
  Reading runs in a read-only transaction.
- Object tree in the sidebar with databases, schemas (PostgreSQL), tables and
  views, loaded on demand and filtered by role, with a search for tables and
  views and a page for each object.
- Repository scaffold, CI, and a Docker development environment with
  PostgreSQL 17, 18 and 19 and MariaDB 10.6, 10.11, 11.4 and 11.8.
- Sign-in with passkeys, password plus TOTP and OpenID Connect, with recovery
  codes, rate limits and a one-time setup token for the first owner.
- Server-side sessions with idle and absolute timeouts, CSRF protection and a
  passkey or TOTP confirmation before dangerous actions.
- Users with the roles Owner, Admin, Developer, Editor, Viewer and Auditor,
  per connection, database and schema, and invite links for new users.
- Connections to PostgreSQL and MariaDB with encrypted credentials, a host
  allow list, TLS with certificate checks by default and a connection test.
- Append-only audit log with a hash chain, export, retention and forwarding to
  syslog.
- Commands `doctor`, `rotate-key` and `audit-verify`.
- Web interface with sign-in, setup, second factor, connections, users,
  audit log and account pages, in English and German, with light, dark and
  high contrast themes.
- Browser tests in Chromium and Firefox with axe-core on every page, keyboard
  only flows and passkey sign-in through a virtual authenticator.
- Installation as a `.deb` package with a sandboxed systemd unit or as a
  Docker image without root, with example configurations for Apache2 and nginx
  on an own host name or under a sub path. The CI tests every example.
- Release workflow with checksums, SBOMs and cosign signatures. Base images
  are pinned by digest.

[Unreleased]: https://github.com/Musiker15/tuplekit/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/Musiker15/tuplekit/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/Musiker15/tuplekit/releases/tag/v0.1.0
