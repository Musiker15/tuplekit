# 5. Managing database users and privileges

Date: 2026-12-06
Status: Accepted

## Context

Milestone M2 lets users create database users and roles and grant or revoke
privileges from the interface (plan item 13). Accounts and their privileges
belong to the whole database server, not to one database or schema, so the
scopes of ADR 0003 do not map onto them directly. Some privileges hand over
the server itself: PostgreSQL's `SUPERUSER`, `REPLICATION` and `BYPASSRLS`,
MariaDB's `SUPER`, `FILE` or any write access to the `mysql` database. New
passwords must not end up in the preview, the audit log or the server's
statement log.

## Decision

- Managing accounts needs Owner, Admin or Developer on the whole connection.
  A role limited to one database or schema is not enough, because accounts
  are not limited that way either. The same holds for reading the list.
- Every change is previewed as SQL and runs only with the fingerprint of that
  preview. Running it needs a fresh confirmation with a passkey or TOTP code
  (plan, section 4: "Rechte ändern").
- A change that gives powerful rights needs the account name typed in as well.
  Powerful are the PostgreSQL attributes above, membership in a role that has
  one of them, membership in the predefined roles for server files, programs
  or all data, every MariaDB privilege on `*.*` except a few harmless ones
  (`SHOW DATABASES`, `CREATE TEMPORARY TABLES`, `LOCK TABLES`, `SHOW VIEW`,
  `BINLOG MONITOR`, `SLAVE MONITOR`), a grant option on `*.*`, every privilege
  on a database pattern that matches `mysql`, and membership in a MariaDB role
  that holds any of these. Roles count through every level of membership,
  because a member can switch to each role of the chain. Dropping an account
  on a production connection also needs the name.
- The name is also needed for a way to sign in as an account that already
  holds such rights (a new password, `LOGIN`, unlocking it) and for changes
  that can lock the connection out of its own account (a new password,
  switching `LOGIN` off, locking or dropping it).
- For PostgreSQL, Tuplekit hashes the password itself and sends only a
  SCRAM-SHA-256 verifier (SASLprep, 4096 iterations, random salt, as the
  server does it). MariaDB's `mysql_native_password` hash is built on SHA-1,
  which Tuplekit does not use for passwords; MariaDB computes it with
  `PASSWORD()` on the pinned connection, with the password as a parameter.
  That connection first keeps out of the slow log (`long_query_time` at its
  maximum, the slow log off where the session may switch it) and switches the
  general log off for the session (`sql_log_off`, needs `SUPER`), and back on
  once the hash is there. The change is refused when the general log is on
  and cannot be switched off, or when the `server_audit` plugin logs queries,
  since it ignores `sql_log_off`. Other tools on the server, such as
  `performance_schema`, are not covered. A new MariaDB
  password rewrites the account's chain of sign-in methods in its order with
  the new hash, so `unix_socket` (root on Debian) stays; accounts that use
  another plugin such as `ed25519` are refused. The hash is masked as
  `'********'` in the preview, the audit log and error messages.
- The form sends intents, not SQL. Privilege names come from a fixed list per
  engine and object kind; names, hosts and literals are quoted by the database
  server, as in the table designer.
- Accounts of the server itself (PostgreSQL's `pg_` roles, MariaDB's
  `mariadb.sys` and `PUBLIC`) are listed but cannot be changed.
- Default privileges (`ALTER DEFAULT PRIVILEGES`) and row-level security
  follow with plan item 20.

## Consequences

MariaDB users created here use `mysql_native_password`. Accounts that need
`ed25519` or `parsec` have to be set up, and their passwords changed, in the
SQL editor. On PostgreSQL, the list of privileges shows explicit grants only:
an owner's rights over its own objects and rights received through a role are
not repeated there.

The grants of the database account behind the connection still decide what
works: without `CREATEROLE` on PostgreSQL, or without `CREATE USER` and access
to the `mysql` database on MariaDB, the server refuses the change and the
interface shows its message.
