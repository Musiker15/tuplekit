# 7. The definition editor runs the user's statement

Date: 2026-12-06
Status: Accepted

## Context

Plan item 15 asks for views, functions, procedures, triggers and events to be
created and changed, not only shown. Their bodies are code in the server's own
language (PL/pgSQL, SQL, MariaDB's compound statements), so a form that builds
the statement from fields would cover only the simplest cases. The security
rules say that SQL is assembled on the server, with identifiers quoted by the
driver and values passed as parameters.

## Decision

- The definition editor takes one `CREATE` statement written by the user, the
  same way the SQL editor takes free SQL. Tuplekit does not assemble it, so it
  gets the SQL editor's rule (ADR 0004): the Developer role on the whole
  database. A role on one schema is not enough, because the statement can
  name any schema. Dropping an object stays with the designer's rule, a role
  on the schema.
- The server checks that the statement starts with `CREATE` and creates the
  kind the user chose. Temporary objects and materialized views are refused.
  A new object is written without `OR REPLACE`, so it cannot overwrite an
  existing one by accident. Changing an object names the object; the server
  looks it up first, and on a production connection the user types its name.
  The statement must name that object: the same name and schema (or
  database), and for a PostgreSQL trigger the same table. Otherwise the
  confirmation and the audit log would name one object while `OR REPLACE`
  overwrites another.
- Reading a name from SQL text is never quite what the server does, so
  PostgreSQL checks the result: the statement runs in a transaction, and the
  catalog rows it wrote (`xmin` of the transaction) may belong to new
  objects and to the replaced object (with a trigger's clones on
  partitions), but to no other existing object; otherwise it is rolled back.
  This also keeps a changed argument list from overwriting another overload
  of a function. MariaDB cannot roll back structure changes, so there the
  editor refuses names the server may read differently: executable comments
  (`/*! ... */`, which run only on some versions) and backslashes before the
  name (their meaning depends on the `sql_mode`). PostgreSQL's Unicode
  escapes (`U&"..."`) are refused as well. Unquoted names follow the
  servers' rules: every character outside ASCII belongs to the name, and
  MariaDB's case-insensitive names are only compared without case in ASCII.
- A new object on PostgreSQL needs an existing schema; otherwise the search
  path would put it into `public`.
- The statement is shown in a preview and runs exactly as previewed
  (fingerprint, which also covers the database, schema, kind and replaced
  object). Names without a schema land in the schema the editor shows.
- The server runs no more than one statement: PostgreSQL gets it as a
  prepared statement, MariaDB on a connection without multiple statements.
  The semicolons inside a function body or a `BEGIN ... END` block still work.
- To change an object, the editor starts from the server's own definition
  with `OR REPLACE` added.

## Consequences

The check of the statement's start only guards against mistakes, since a
user who may run the editor may run the same statement in the SQL editor. `CREATE OR REPLACE` keeps the object's rights. Renaming an
object is not possible in the editor; a new name is a new object.
PostgreSQL cannot replace a view whose columns change or a constraint
trigger; the server refuses, and the object has to be dropped and created
again. On MariaDB the definer from `SHOW CREATE` stays in the text, and the
server refuses it when the connection's account may not act for that definer.
