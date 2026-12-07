# 9. Server configuration

Date: 2026-12-07
Status: Accepted

## Context

Plan item 16 asks for a view of the server's settings and for changing
those that can change at runtime (`ALTER SYSTEM`, `SET GLOBAL`), with an
explanation and a note when a restart is needed. Settings belong to the
whole database server, not to one database. A change can switch logging
off, raise limits until the server runs out of memory, or point archiving
at another command, so it affects every user of the server.

## Decision

- The page needs a role on the whole connection, like the server overview
  (ADR 0006). Any data role may read the settings; changing them needs the
  Developer role or higher on the whole connection and, like changing
  database accounts (ADR 0005), a fresh passkey or TOTP confirmation every
  time. On a production connection the setting's name is typed as well.
- The explanation is the server's own (`short_desc` and `extra_desc` on
  PostgreSQL, `VARIABLE_COMMENT` on MariaDB), so it matches the version
  that runs. Tuplekit does not ship its own texts for hundreds of settings.
- When a change takes effect comes from the catalog: PostgreSQL's
  `context` (postmaster: after a restart; backend: for new sessions;
  internal: fixed; otherwise at once after the reload Tuplekit runs), and
  MariaDB's `READ_ONLY` and `VARIABLE_SCOPE`.
- The request names a setting from the server's list and a value. The
  driver checks the value against type, choices and limits. PostgreSQL gets
  every value as a literal the server quotes, list settings such as
  `search_path` as one literal per name. MariaDB needs numbers and ON or
  OFF unquoted; Tuplekit parses them and writes the number it parsed, never
  the text from the request, and the statement builder refuses anything
  else unquoted.
- PostgreSQL runs `ALTER SYSTEM` and then `pg_reload_conf()`, each on its
  own because `ALTER SYSTEM` cannot run in a transaction. If the reload
  fails, the answer says the change is saved but not loaded.
- Settings that can hold credentials (`primary_conninfo` and the archive,
  restore and passphrase commands) are listed as `********`, and the audit
  log keeps the statement with the new value masked.
- PostgreSQL shows `reset_val`, the value a new session gets, so settings
  that Tuplekit's own connection changes do not show up as changed.

## Consequences

MariaDB has no `SET PERSIST`; a change made here is lost at the next
restart. The page says so on every change. Settings that only the
configuration file can change, and restarting the server, belong to the
host agent of phase 4.
