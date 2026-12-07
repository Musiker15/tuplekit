# 7. The definition editor builds statements from forms

Date: 2026-12-07
Status: Accepted

## Context

Plan item 15 asks for views, functions, procedures, triggers and events to be
created and changed, not only shown. The security rules say that SQL is
assembled on the server, with identifiers quoted by the driver and values
passed as parameters.

A first version took a `CREATE` statement typed by the user and ran it after
some checks. Code scanning flagged that request text reached the database as
SQL. That is what the SQL editor does by design, but the definition editor
had no reason to work that way for every kind of object. On 7 December 2026
Moritz decided to fix this in the code.

## Decision

- The definition editor has forms for PostgreSQL functions, procedures and
  triggers. The server writes every part of the statement:
  - Names, the schema and type names reach the database server as parameters
    and come back quoted by it (`quote_ident` rules, `to_regtype` and
    `to_regtypemod`), as in the table designer.
  - The body of a function or procedure is a string literal, quoted by the
    database server (`quote_literal`). Argument defaults and trigger
    arguments are string literals too.
  - The language comes from the server's list (`pg_language`, without C and
    internal), the trigger function from the functions that return `trigger`,
    take no arguments and may be executed (the server's own in `pg_catalog`
    included, but not those behind foreign keys), the table and the columns of `UPDATE OF` from the
    catalog. The statement uses the server's spelling, not the request's.
  - Volatility, parallel safety, `STRICT`, security, timing, events and level
    are fixed choices.
- A change keeps the object's identity. For a function or procedure, the
  server writes the name, argument list and result from the catalog
  (`pg_get_function_arguments`, `pg_get_function_result`); a trigger keeps
  its name and table. `CREATE OR REPLACE` would reset the clauses the form
  does not show, so the server rebuilds `COST`, `ROWS`, `LEAKPROOF`,
  `SUPPORT` and `WINDOW` from the catalog, and puts back a trigger's
  disabled, replica or always state after it.
- Text from the catalog is not trusted as SQL either. A `SET` value can hold
  any text (`SET ... FROM CURRENT` stores the session's value as it is), so
  the server splits list settings such as `search_path` the way PostgreSQL
  does and writes every value as a literal quoted by the database server.
  A value that does not split cleanly sends the function to the SQL editor.
  Every statement runs as a prepared statement, so one text never holds a
  second statement.
- The catalog text a change keeps, the quoted values and the statement go
  through one connection with the account's own search path. The server
  reads a type name in the statement the way it wrote it, so a type of the
  same name in another schema cannot turn a change into a new overload.
- Objects the form cannot show are not changed in the form: function bodies
  in standard SQL (`BEGIN ATOMIC`), functions in C or internal, functions
  with `TRANSFORM`, triggers with a `WHEN` condition, constraint triggers and
  triggers with transition tables, `SET` values that do not split as a list,
  functions in a language the account may not use, and trigger arguments
  with a line break.
- Views, and every object on MariaDB, have no form. Their bodies are SQL, not
  a value the server could quote. Their page opens the SQL editor with the
  server's definition and `OR REPLACE`; the SQL editor's rules apply there
  (ADR 0004).
- The editor needs the Developer role on the whole database, the same as
  structure changes in the SQL editor (on MariaDB the SQL editor needs it on
  the whole connection). A function body is code that can reach
  every schema once it runs, for example through a trigger on a table of the
  schema. Dropping an object stays with the designer's rule, a role on the
  schema.
- The statement is shown in a preview and runs exactly as previewed
  (fingerprint). Changing an object on a production connection needs its
  name typed. A function body is checked when it is created, with the
  account's search path, the one it will usually run with.

## Consequences

Request text no longer reaches the database as SQL in the definition editor,
which fixes the code scanning alerts. The forms cover the usual
cases: a function or procedure in PL/pgSQL, SQL or another installed
language with arguments, defaults and a return type, and a trigger with its
timing, events, columns, level, function and arguments. Return types written
as `TABLE (...)`, `WHEN` conditions, transition tables and `SET` clauses for a
new function are left to the SQL editor. A change cannot rename an object or
change its arguments; that is a new object.

The SQL editor still runs the user's own statements, as ADR 0004 describes.
On MariaDB a statement there can name another database than the one it was
opened on, so the SQL editor needs a role on the whole connection there.
