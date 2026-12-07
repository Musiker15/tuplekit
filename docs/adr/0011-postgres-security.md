# 11. Row-level security, default privileges and pg_hba.conf

Date: 2026-12-07
Status: Accepted

## Context

Plan item 20 asks for three PostgreSQL features: row-level security
policies, default privileges, and a view of the `pg_hba.conf` rules. All
three decide who sees or may do what. Switching row-level security off, or
dropping a policy, can show every row of a table to every role that may
read it. Default privileges hand rights on tables nobody has created yet.
The `pg_hba.conf` rules decide who may connect at all.

## Decision

- **Row-level security** lives in the Structure tab of a table, next to
  maintenance. Anyone with a role in the table's schema sees whether it is
  on, whether the owner is held to it, and the policies with their roles
  and conditions, because these are part of the table's structure.
  Switching it on or off, holding the owner to it or not, and dropping a
  policy need the Developer role on the schema, show their statement
  first, ask for the table's name on production connections and, like
  changes to accounts and server settings, a fresh passkey or TOTP
  confirmation every time. Switching off, exempting the owner and dropping
  a policy are marked as changes that can let rows through.
- **New policies are written in the SQL editor.** Their conditions are SQL
  expressions, and the server cannot quote an expression the way it quotes
  a name or a value (ADR 0007). "New policy in the SQL editor" opens the
  editor with a template; the editor's rules apply (`CREATE POLICY` is a
  structure change).
- **Default privileges** are part of the database users page (ADR 0005):
  they are privileges of an account, only on objects that do not exist yet.
  "Tables (or sequences, functions, types, schemas) a role creates from now
  on" are further kinds in the grant form, with the creating role and an
  optional schema. They show up in the account's list of privileges and
  can be revoked there. The rights are those of the page: the Developer
  role on the whole connection and a fresh confirmation.
- **pg_hba.conf** is shown read-only on the server configuration page
  (ADR 0009), from `pg_hba_file_rules`, with the same rights: any role on
  the whole connection. Lines the server could not use show its error.
  Only superusers may read the view unless access was granted; without it
  the page says so instead of failing. Tuplekit does not change the file:
  it lives on the server's host, which is a task for the host agent (plan
  phase 4).

## Consequences

- A designer of a schema can switch row-level security of its tables, but
  cannot write a policy through a form. The SQL editor shows the statement
  anyway, so nothing is hidden.
- Default privileges hold only in the database that is open, because
  PostgreSQL keeps them per database.
- MariaDB has none of these features; the API answers "not supported" and
  the interface does not show them.
