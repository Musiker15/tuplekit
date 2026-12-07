# 4. Rights in the SQL editor

Date: 2026-12-06
Status: Accepted

## Context

The SQL editor runs statements that users type. Roles apply per connection,
database and schema (ADR 0003), and read-only access must also be enforced by
the database, not only by the interface. Free SQL cannot be checked the way a
form can: a statement can name any schema, call functions with side effects,
and MariaDB runs code inside `/*! ... */` comments.

## Decision

- The editor needs a role on the whole database. A role on one schema is not
  enough, because a statement can reach every schema of the database. The
  object tree and the data table still work with a schema role. Users
  without the role on the whole database do not see the links into the
  editor on object pages.
- On MariaDB the editor needs a role on the whole connection. Its databases
  are namespaces of one server, and a statement can name any of them
  (`SELECT * FROM other.t`). Finding those names in free SQL is not
  reliable: `a.b` is a table in another database or a column of an alias,
  and routines and views reach further. A role on one MariaDB database still
  covers the object tree, the data table and the designer. Added on
  2026-12-07; before, a role on one database was enough there too.
- The server classifies each statement by its first keyword, after skipping
  comments, strings and quoted names with the rules of the engine. MariaDB's
  executable comments count as code. Reads (`SELECT`, `SHOW`, `EXPLAIN`, ...)
  need Viewer, data changes (`INSERT`, `UPDATE`, `DELETE`, `CALL`, ...) need
  Editor, everything else needs Developer. That includes unknown statements,
  `COPY`, `LOAD DATA`, `SELECT ... INTO` and `SET`.
- Statements for the whole server or its host need the Developer role on
  the whole connection, like the configuration and account pages (ADR
  0009). On PostgreSQL `DO` counts as such a statement, because its
  PL/pgSQL can run anything; MariaDB's `DO` only evaluates expressions and
  stays a data change. Both added on 2026-12-07; before, `DO` counted as a
  data change on PostgreSQL too.
- MariaDB's `ANALYZE [FORMAT=JSON] SELECT|INSERT|UPDATE|DELETE|...` runs
  the statement like `EXPLAIN ANALYZE` and counts the same way; every other
  `ANALYZE`, such as `ANALYZE TABLE(S)`, stays a structure change. Under
  `EXPLAIN ANALYZE` an `UPDATE` or `DELETE` without `WHERE` asks first, as
  it does on its own. MariaDB's `EXPLAIN` of a change runs in a
  transaction that is rolled back, because MariaDB refuses it read-only.
- A versioned executable comment (`/*!99999 ... */`) runs only on servers
  from that version on. The classifier reads such statements once with and
  once without these comments and keeps the stronger result, so
  `/*!999999 SELECT */ DROP TABLE t` is a structure change. Added on
  2026-12-07; before, the comment always counted as code.
- Where MariaDB skips a versioned comment, it lets one more comment nest
  inside it, and the code after that runs. A comment inside an executable
  comment therefore makes the statement a structure change for the whole
  server. The lexer follows MariaDB in two more places: `--` starts a
  comment only before a space or a control character (`1--1` is a
  subtraction), and a word that starts with digits, such as `1where`, is
  one identifier, while `1e5where` is a number and `WHERE`. For both
  engines, every character from U+0080 on, the no-break space U+00A0
  included, belongs to an unquoted identifier, and only ASCII whitespace
  separates words. Backticks quote names only on MariaDB. A word after
  `.` is a name on both engines, as is a word after `AS` on PostgreSQL; on
  MariaDB `$` starts a name and `@x.y` is one user variable. So
  `RETURNING a AS where` or `@x.where` do not pass for a `WHERE`. Added on
  2026-12-07 after a review found these gaps.
- How a server reads strings depends on the session: MariaDB's `sql_mode`
  with `NO_BACKSLASH_ESCAPES` or `ANSI_QUOTES`, PostgreSQL's
  `standard_conforming_strings`. The editor and the file import read these
  settings from their session and classify in that mode. A statement that
  names one of the settings is read in every mode. The import follows a
  plain `SET` of the setting to a string, so a `mariadb-dump` file reads as
  before. No text shows every change, though: a function may call
  `set_config`, a prepared statement may set `sql_mode`. On PostgreSQL any
  function may do that, so before each statement whose rights differ
  between modes, or that holds bytes beyond ASCII, the import reads the
  setting from its session again and checks the statement in that mode. On
  MariaDB only a structure change can (routines restore `sql_mode` and the
  character set), so the import reads the setting again after each one and
  checks every statement in it. A session whose client character set is
  not UTF-8 is refused: GBK reads bytes beyond ASCII differently, and
  MariaDB's `swe7` even reads `{` and `}` as letters.
- On PostgreSQL an SQL file runs in one transaction, so it may not begin or
  end one (`BEGIN`, `COMMIT`, `ROLLBACK`); `COMMIT` would save half of it.
- `EXPLAIN` and `ANALYZE` are judged by the statement they explain, after
  their options. String functions named `REPLACE()` or `INSERT()` and a
  `FOR UPDATE` clause do not turn a query into a change.
- Reads run in a read-only transaction, so the server rejects writes hidden in
  functions. `EXPLAIN ANALYZE` and `WITH` count as writes when they contain one.
- One statement per request. The classifier counts statements, and the drivers
  refuse a second one as well: MariaDB runs without multi-statements, and on
  PostgreSQL every statement goes over the extended protocol. database/sql
  sends a statement without arguments over the simple protocol, which runs
  any number of statements in one text; until 2026-12-07 changes in the
  editor and the import went that way.
- `UPDATE` and `DELETE` without `WHERE` run only after a confirmation.
- A dry run executes the statement in a transaction that is rolled back. It is
  refused for structure changes on MariaDB, which commits them at once.
- Each statement runs on its own connection, which is closed afterwards and
  never returns to the pool. Settings, temporary tables and `USE` from one
  statement cannot leak into the next request.
- A running statement can be cancelled by the user who started it, by an id
  the browser picks. The server stops it on the database server too
  (`pg_cancel_backend`, `KILL QUERY`), not only on the client side.
- History (the last 500 statements) and saved queries belong to one user and
  are stored in the internal database.

## Consequences

The role check is a second line of defence. The grants of the database account
behind a connection remain the first: a Viewer whose connection uses a
superuser account can still call server functions that a read-only transaction
does not stop, such as reading server files. Administrators should use an
account with matching grants for connections that viewers use.

The audit log records the statement as typed, values included. The setting
`audit.mask_values` only masks parameters of statements that Tuplekit builds
itself.

Opening a new connection per statement costs a little time, mostly with TLS.
In return, pooled connections never carry state from a user's statement.
