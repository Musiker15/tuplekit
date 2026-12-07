# Using Tuplekit

This guide covers the data features: object tree, data table, import and
export, table designer and SQL editor. Installing and configuring the server is
in [install.md](install.md) and [configuration.md](configuration.md).

## Object tree

The sidebar lists your connections with their databases, schemas (PostgreSQL),
tables and views. It loads each level when you open it and shows only what
your roles let you see. The search field below a schema finds tables and views
by name. Selecting an object opens its page with the tabs Data and Structure.

### Functions, triggers and other objects

Below the tables and views of a schema (PostgreSQL) or database (MariaDB),
the object tree groups the other objects by kind: functions, procedures,
triggers, sequences, and on PostgreSQL types and domains, on MariaDB
events. Objects that belong to an extension or are created with a type (such
as the constructors of a range type) are left out.

- An object's page shows its details (language, return type, owner, start
  value of a sequence and so on) and its definition. For functions,
  procedures and triggers it is the server's own text; for PostgreSQL
  sequences, types and domains Tuplekit rebuilds it from the catalog, so
  rarely used options such as a range type's operator class are left out. On
  MariaDB the definition needs the right to see it; without it the page says
  so.
- Overloaded PostgreSQL functions appear once per argument list, and a
  trigger is named together with its table.
- With the Developer role or higher you can delete an object. The SQL is
  shown first; objects that depend on it are not deleted with it, so the
  server refuses instead. On a production connection you type the name to
  confirm.
- A view's page in the tree has a Definition link that opens the same kind of
  page for the view. On PostgreSQL, materialized views have one too.
- Some objects have actions of their own, also for the Developer role and
  with the SQL shown first:
  - Restart a sequence: you enter the value it returns next. If a table
    already holds that value, a new row can collide with the old one.
  - Switch a MariaDB event on or off. It keeps its schedule and its
    definer, so it still runs with the definer's rights. If another account
    is the definer, the connection's account needs the `SET USER` privilege;
    otherwise the server refuses.
  - Refresh a PostgreSQL materialized view: its query runs again and
    replaces the rows, and nobody can read the view until that is done.
    "Refresh without locking" (`CONCURRENTLY`) keeps the view readable and
    is offered once the view holds data and has a unique index on plain
    columns.
  On a production connection you type the name to confirm, as when
  deleting.

### Partitions

Partitions of a PostgreSQL table are left out of the object tree, because a
table can have thousands of them. The Structure tab of a partitioned table
shows its partition key and its partitions, each with its bound (for example
`FOR VALUES FROM ('2026-01-01') TO ('2027-01-01')` or `DEFAULT`), the
estimated rows and the size. Each name opens that partition's page. A
partition shows what it is a partition of and its own bound. For a partition
that has partitions itself, rows and size add up its partitions; if some of
them lie in schemas you may not see, both stay unknown. Up to 1,000
partitions are listed, and only those in schemas you may see. A parent in
such a schema is not named. New partitions are created in the SQL editor;
the designer deletes them like other tables.

### Extensions

The last entry below a PostgreSQL database opens its extensions: the
installed ones with their version and schema (if you may see it), and the
ones the server offers. Anyone with a role in the database can see the
list. Installing, updating and removing need the Developer role on the
whole database,
because an extension puts objects into schemas and its scripts run with the
rights of the connection's account.

- **Install** picks the schema for the extension's objects (or leaves it to
  the server) and a version, the default one unless you choose another. If
  the extension needs others first, they can be installed along with it
  (`CASCADE`). Extensions marked "Needs a superuser" fail unless the
  connection's account is one.
- **Update** offers the versions the server can update the installed one
  to.
- **Remove** drops the extension and its objects. If other objects depend
  on them, such as a column of the extension's type, the server refuses and
  names them; nothing else is deleted with it.

Tuplekit only uses names, versions and schemas the server lists, shows the
statement first, and on a production connection asks for the extension's
name to confirm.

### Definition editor

The definition editor has forms for PostgreSQL functions, procedures and
triggers. Tuplekit writes the statement from the fields. It needs the
Developer role on the whole database, because a function body can reach any
schema once it runs.

- **New object…** at the end of a PostgreSQL schema opens the form. A
  function has a name, arguments (mode, name, type, default value), what it
  returns, its language, volatility, parallel safety, `STRICT`, whose rights
  it runs with, and its body. A trigger has a name, its table, when it fires
  (`BEFORE`, `AFTER`, `INSTEAD OF`), its events, the columns for `UPDATE`,
  row or statement, the trigger function and its arguments.
- **Edit** on the page of a function, procedure or trigger opens the same
  form. Name, arguments and result (for a trigger, name and table) stay as
  they are; settings the form does not show, such as `COST` or `SET`, are
  kept, and a disabled trigger stays disabled. On a production connection
  you type the name to confirm.
- Ctrl+Enter in the body or **Show SQL** shows the statement before it runs.
- Views, MariaDB's objects and what the form cannot show (function bodies
  with `BEGIN ATOMIC`, functions in C, triggers with a `WHEN` condition,
  constraint triggers and triggers with transition tables) have **Change in
  the SQL editor** instead. It opens the SQL editor with the server's
  definition and `OR REPLACE`. On MariaDB the button needs the Developer
  role on the whole connection, like the SQL editor there.

## Data table

The Data tab shows the rows of a table or view, 100 per page by default.

- Click a column header, or press Enter or Space on it, to sort. A second
  click reverses the order, a third removes the sorting.
- Filters combine with AND. "contains" searches the text of the value and
  ignores case on PostgreSQL.
- The grid is one tab stop. Arrow keys, Home, End, Page Up and Page Down move
  between cells, and Enter opens the row.
- With the Editor role or higher you can add, change and delete rows of tables
  that have a primary key. Every change shows its SQL before it runs. If
  someone else changed or deleted the row in the meantime, nothing is saved.
- On a production connection, deleting rows asks you to type the table name.

Reading always runs in a read-only transaction. Values longer than 10,000
characters are cut and marked.

## Import and export

"Export" in the Data tab downloads every row of a table, not only the
current page, as CSV, JSON or SQL. The server streams the file while it reads
the table, so large tables work. If reading fails halfway, the download
breaks off instead of ending as a file that looks complete.

- CSV has a header row. NULL is an empty field without quotes; empty text is
  `""`. Comma, semicolon or tab can separate the fields.
- JSON is an array of objects. Every value is text or `null`.
- SQL is one `INSERT` per row, for the same table.
- Binary values are hex: `\x...` on PostgreSQL, `0x...` on MariaDB.

"Import" adds the rows of a CSV or JSON file (at most 1 GiB) with the Editor
role or higher. All rows go in one transaction, so a file either goes in
completely or not at all. The progress bar shows the upload, and "Stop" ends
it without saving anything.

- CSV maps the columns by the header row. Without one, the fields go to the
  columns in table order. An empty field without quotes and `\N` are NULL,
  unless you switch that off; then an empty field is empty text.
- JSON is an array of objects or one object per line. Keys are column names;
  a missing key leaves the column to its default.
- Columns the server calculates cannot be imported.

"Run SQL file" on the SQL editor page runs a script of at most 1 GiB, such as
an SQL export. Tuplekit first stores the file and checks every statement
against your role, as the SQL editor does; nothing runs if one of them is not
allowed. `UPDATE` and `DELETE` without `WHERE` need the confirmation box.
PostgreSQL runs the whole file in one transaction; MariaDB runs it statement
by statement and reports which statements are saved if one fails.
`COPY ... FROM stdin` and psql commands such as `\connect` are not supported;
create PostgreSQL dumps for Tuplekit with `pg_dump --inserts`.

## Table designer

The Structure tab of a table shows its columns, keys, foreign keys,
constraints (`UNIQUE`, `CHECK`) and indexes. With the Developer role or
higher you can change all of them, and "New table…" at the end of every
schema in the object tree creates a table.

- Every change shows its SQL first. Only these statements run, and only after
  you confirm them.
- The form sends what you want to do, not SQL. Tuplekit does not put your
  text into the statements itself: the database server quotes new names,
  comments and values and writes the data type, so the preview shows the
  type the way the server spells it (for example `numeric(10,2)`).
- Data types are a type name with an optional size, such as `varchar(100)`.
  PostgreSQL accepts every type it finds on the search path of the schema,
  including your own; a name with a schema in front (`other.mytype`) is not
  accepted. `serial` is a shorthand, not a type: choose an integer type and
  switch on automatic numbering instead. MariaDB accepts the built-in number,
  date, text, binary and JSON types; an existing column keeps any type it
  has, such as an `enum`.
- Defaults are a fixed value or one of `CURRENT_TIMESTAMP`, `CURRENT_DATE`,
  `CURRENT_TIME`, `NOW()`, `TRUE`, `FALSE`, `GEN_RANDOM_UUID()` (PostgreSQL)
  and `UUID()` (MariaDB).
- A foreign key needs the Editor role or higher on the referenced table's
  schema (on MariaDB its database), because it holds back deletes and
  updates there.
- A `CHECK` constraint is made of conditions on columns (equals, differs,
  less, at most, greater, at least, is not empty) that every row must meet.
  Other checks can be created in the SQL editor.
- On PostgreSQL, all statements of a change run in one transaction. MariaDB
  saves structure changes at once, one statement after the other; if one
  fails, the ones before it stay. Make a backup before larger changes.
- On MariaDB, changing a column restates it completely. The designer keeps
  its collation, `AUTO_INCREMENT` and `ON UPDATE` clause.
- On MariaDB, the Table section shows the storage engine and lets you choose
  another one the server offers. Every row is copied into the new engine,
  and some engines keep rows only in memory (`MEMORY`) or drop them
  (`BLACKHOLE`), so this counts as a destructive change.
- Dropping a table or a column, or changing the storage engine, on a
  production connection asks you to type the table name.

## Backups

"Backups" below a database in the object tree (on PostgreSQL after its
schemas) lists the logical backups of that database. A backup is a dump
made with `pg_dump` (custom format) or `mariadb-dump` on the Tuplekit
server, so the dump programs have to be installed there; see
[install.md](install.md).

- Listing backups needs any role on the whole database. "Back up now",
  restoring, deleting and the schedule need the Developer role there.
- A backup runs in the background; the page shows its progress and can stop
  it. The file is encrypted on the Tuplekit server with a key of its own,
  which the master key protects, so the master key is needed to read
  backups, also after `rotate-key`.
- "Download" decrypts the dump for you after your passkey or a TOTP code.
  A PostgreSQL dump restores with `pg_restore`, a MariaDB dump with the
  `mariadb` client.
- "Restore" writes a backup into a database of the same connection after
  your passkey or a TOTP code and the database name typed again.
  PostgreSQL drops the objects of the backup first and runs everything in
  one transaction; MariaDB drops and recreates the tables of the backup and
  cannot roll back.
- "Test restore" restores the backup into a temporary database on the same
  server, counts its tables and drops it again. It needs the Developer role
  on the whole connection and an account that may create databases.
- A schedule runs a backup every day, once a week or every few hours (times
  in UTC) and keeps the newest ones; older scheduled backups are deleted.
  Schedules need a connection with a stored database account, because
  nobody is signed in when they run.
- `pg_dump` has to be at least as new as the server. Tuplekit picks the
  newest one installed and says so when it is too old.
- On a connection where every user stores an own database account, each
  user sees only their own backups.
- A backup needs at least 1 GiB free on the Tuplekit server. Failed or
  stopped scheduled backups are removed with the old ones.
- MariaDB events in a backup become active where it is restored, also
  briefly in the temporary database of a restore test.

## Table maintenance

The Structure tab of a table has a Maintenance section for the Owner, Admin
and Developer roles on its schema (MariaDB: its database), the same as the
table designer. Each operation explains what it does, shows its statement
and can be stopped while it runs.

- PostgreSQL: "Vacuum" (`VACUUM`), "Vacuum and analyze", "Analyze"
  (`ANALYZE`), "Vacuum full" (`VACUUM (FULL)`), "Reindex" (`REINDEX TABLE`)
  and "Reindex without locking" (`REINDEX TABLE CONCURRENTLY`).
- MariaDB: "Analyze" (`ANALYZE TABLE`), "Check" (`CHECK TABLE`),
  "Optimize" (`OPTIMIZE TABLE`) and "Repair" (`REPAIR TABLE`). The
  messages the server returns are listed after the run.
- "Vacuum full", "Reindex", "Optimize" and "Repair" lock the table or write
  it anew; the dialog says so, and on a production connection you type the
  table name first.
- An operation waits at most ten seconds for a lock. If another session
  holds the table, it stops with "table busy" instead of making every other
  session wait behind it.
- Materialized views can be maintained too; foreign tables only analyzed.
  Views have nothing to maintain and are refused.
- On PostgreSQL the database account needs the `MAINTAIN` right on the
  table (or to own it); without it the server would skip the table, so
  Tuplekit refuses first. Maintenance of a partitioned table reaches all its
  partitions, so it needs your role on every schema they lie in.
- Stopping "Reindex without locking" leaves invalid index copies ending in
  `_ccnew`, which have to be dropped; stopping "Repair" can leave a table
  marked as damaged.
- An operation runs for at most 55 minutes. The statement is built by the
  server from the table it found; nothing you type goes into it. MariaDB's
  messages are listed after the run; if one of them is an error, the page
  says so.

## Row-level security

On PostgreSQL the Structure tab of a table has a "Row-level security"
section. It says whether row-level security is on and whether the table's
owner is held to it, and lists the policies: the command they apply to,
whether they are permissive (combined with OR) or restrictive (combined
with AND), the roles, and the conditions for visible and for new rows.

- Anyone with a role in the table's schema can read this. Switching it on
  or off, holding the owner to it, exempting the owner and deleting a
  policy need the Developer role on the schema, show the statement first
  and ask for your passkey or a TOTP code. On a production connection you
  also type the table's name.
- Switching it off, exempting the owner and deleting a policy are marked:
  afterwards roles may see or change rows the policies held back.
- With row-level security on and no policy, nobody but the owner sees a
  row. Superusers and roles with `BYPASSRLS` are never held to it.
- "New policy in the SQL editor" opens the editor with a `CREATE POLICY`
  template, because the conditions of a policy are SQL. The editor's rules
  apply: it needs the Developer role.
- The database account must own the table to change any of this.

## Server overview

"Server overview" at the end of a connection in the object tree shows what
happens on the database server.

- Database sessions lists every connection to the server with its user,
  database, client, state and the statement it runs, how long the statement
  and the open transaction have been running, and what the session waits
  for. Idle sessions and those of the server itself are hidden until you
  switch them on. The list refreshes on request or, if you switch it on,
  every five seconds.
- "Who blocks whom" names the sessions that wait for a lock another session
  holds, and the locks table lists the locks (on MariaDB the InnoDB locks
  that take part in a wait).
- "Stop statement" cancels the running statement of a session. On
  PostgreSQL its transaction then counts as failed and stays open until the
  program rolls it back; on MariaDB only the statement is undone, and an open
  transaction keeps its locks. "End session" closes the session and rolls
  back its transaction. Both ask for confirmation, on a production
  connection also with your passkey or a TOTP code.
- "Statements" lists the 50 statements that cost the server most, ordered
  by total time, time per call or calls: PostgreSQL's `pg_stat_statements`
  (the extension in the connection's database and in
  `shared_preload_libraries`) or MariaDB's `performance_schema` (switched
  on in the server's configuration). Without them the section says what is
  missing. Without the role `pg_read_all_stats`, PostgreSQL shows the
  statements of other accounts as "insufficient privilege"; MariaDB's
  account needs `SELECT` on `performance_schema`. Rows are the rows returned
  and changed.
- Sessions, locks and statements need the Owner, Admin or Developer role on
  the whole connection, because they show the statements of every user. Sizes of
  databases and of their largest tables are shown for every database you can
  see.
- The database account of the connection limits what the server reports:
  PostgreSQL shows other roles' statements only with `pg_read_all_stats`,
  MariaDB lists other accounts' sessions only with `PROCESS` and without it
  leaves out transactions, locks and who blocks whom; the page says so.

## Server configuration

"Configuration" at the end of a connection in the object tree lists the
settings of the database server: PostgreSQL's `pg_settings`, MariaDB's
global variables. Each one shows its value with the unit, the server's own
explanation and when a change takes effect: at once, for new sessions, after
a restart, or not while the server runs. A search, the categories
(PostgreSQL) and "Only changed settings" narrow the list.

- Reading needs any role on the whole connection, because the settings
  belong to the whole server. Settings that can hold a password, such as
  `primary_conninfo` or `wsrep_sst_auth`, are shown as `********`, and the
  audit log masks their new value.
- With the Owner, Admin or Developer role on the whole connection,
  "Change" sets a new value or resets the setting to the server's default.
  Tuplekit checks the value against the setting's type, list of choices and
  limits, shows the statement, and asks for your passkey or a TOTP code
  before it runs. On a production connection you also type the setting's
  name.
- PostgreSQL saves the change with `ALTER SYSTEM` in `postgresql.auto.conf`
  and reloads the configuration. Settings marked "After a restart" are saved
  but wait for the next restart; the page lists them until then. If the
  reload fails, the page says the value is saved but not loaded yet. A list
  setting such as `search_path` needs at least one entry; to empty it, reset
  it to the default.
- The value shown is the one a new session gets. Values set for one
  database or role (`ALTER DATABASE ... SET`) show up there too; "Set by"
  in the dialog names the source.
- MariaDB changes the value with `SET GLOBAL`. It is lost when the server
  restarts, so put lasting changes in the server's configuration file too.
  "Reset to default" sets the built-in default, not the value from the
  configuration file.
- On PostgreSQL the page also lists the rules of `pg_hba.conf` as the
  server read them: type, databases, users, address, sign-in method and
  options, in the order the server checks them, with the server's error
  for lines it cannot use. Only superusers may read them unless access to
  `pg_hba_file_rules` was granted; otherwise the page says so. Tuplekit
  does not change the file.
- The database account needs the right to change settings: a PostgreSQL
  superuser, or the `ALTER SYSTEM` privilege for the setting plus the right
  to run `pg_reload_conf()`; on MariaDB `SUPER` or `SYSTEM_VARIABLES_ADMIN`.
  Otherwise the server refuses.
- In the SQL editor, statements for the whole server or its host need the
  Developer role on the whole connection as well: `ALTER SYSTEM`,
  `SET GLOBAL`, roles and users, databases and tablespaces (also
  `ALTER DATABASE` of the current one), granting roles or rights on
  parameters, databases and tablespaces, `REASSIGN OWNED`, `DROP OWNED`,
  comments on shared objects, `DO` blocks, functions in C, `CHECKPOINT`,
  and `COPY`, `LOAD` or `INTO OUTFILE` with files or programs on the
  server. This guards against mistakes, not against a determined user: a
  function or procedure can still run such statements, limited only by the
  grants of the database account. A connection meant for Developers of one
  database should use an account without `SUPERUSER`, `CREATEROLE` or
  `pg_execute_server_program`.

## Database users

"Database users" at the end of a connection in the object tree lists the
users and roles of the database server. It needs the Owner, Admin or
Developer role on the whole connection, because accounts belong to the
whole server.

- Choose an account to see its properties, memberships and privileges.
  Every privilege comes with a short explanation of what it allows.
- New users and roles, new passwords, properties, memberships, grants,
  revokes and dropping an account all show their SQL first. Running them
  asks for your passkey or a TOTP code.
- Passwords are never stored by Tuplekit. PostgreSQL gets a SCRAM-SHA-256
  verifier that Tuplekit computes. MariaDB hashes the password itself
  (`mysql_native_password`) on a connection that is kept out of its slow and
  general log. The change is refused when the general log is on and the
  account lacks `SUPER` to switch it off for the session, and while the
  `server_audit` plugin logs queries. The preview and the
  audit log show `'********'` in place of the hash.
- Powerful rights need the account name typed in: superuser, replication
  and bypassing row-level security on PostgreSQL, privileges on the whole
  server (`*.*`) or on the `mysql` database on MariaDB, and memberships in
  roles that carry such rights, also through other roles. So do a new
  password, `LOGIN` or unlocking for an account that already holds such
  rights, changes that can lock the connection out of its own account, and
  dropping an account on a production connection.
- On PostgreSQL, privileges on schemas, tables and sequences are kept per
  database. Choose the database at the top of the page. "All tables in a
  schema" covers the tables that exist now, not those created later. The
  list shows privileges granted to the account itself; an owner's rights and
  rights received through a role are not repeated there.
- On MariaDB, a role's privileges count once the user turns the role on with
  `SET ROLE` or has it as default role, which you can set on the page. A new
  password keeps other sign-in methods of the account such as `unix_socket`,
  and an account that only signs in through `unix_socket` gets a password
  login in addition;
  for accounts with `ed25519` or `parsec`, change it in the SQL editor. In
  database names of a grant, `_` and `%` are wildcards; write `\_` for an
  underscore.
- Accounts of the server itself (`pg_` roles, `mariadb.sys`) are shown but
  cannot be changed.
- Default privileges (PostgreSQL) give an account rights on objects that do
  not exist yet. Choose "Tables a role creates from now on" (or sequences,
  functions, types, schemas) in the grant form, name the role that will
  create them, and a schema or none for every schema. They hold in the
  database that is open, appear in the account's list as "role → schema.*"
  and can be revoked there. The connection's account must be a member of
  the creating role. Row-level security has its own section in a table's
  Structure tab.
- The database account of the connection needs the rights to do this:
  `CREATEROLE` on PostgreSQL, `CREATE USER` and access to the `mysql`
  database on MariaDB.

## SQL editor

Open the SQL editor from the main navigation, or from an object page with
"Open in SQL editor". Pick a connection, a database and, on PostgreSQL, the
schema that unqualified names refer to. The link only shows when your role
covers the whole database (on MariaDB the whole connection), because only
then may you use the editor there.

### What your role allows

On PostgreSQL the editor needs a role on the whole database; a role on a
single schema is not enough. On MariaDB it needs a role on the whole
connection, because a statement can name any database on the server, and
that role also decides what may run: a Developer on one database who is a
Viewer on the connection may only read there. The server looks at the first
keyword of the statement:

| Statement | Role needed |
| --- | --- |
| `SELECT`, `WITH`, `SHOW`, `EXPLAIN`, `VALUES`, `TABLE`, `DESCRIBE` | Viewer |
| `INSERT`, `UPDATE`, `DELETE`, `MERGE`, `REPLACE`, `CALL`, `EXPLAIN ANALYZE` of a change | Editor |
| Everything else, including `CREATE`, `ALTER`, `DROP`, `GRANT`, `SET`, `DO` (PostgreSQL), `COPY`, `LOAD DATA`, `SELECT ... INTO` | Developer |

Reads run in a read-only transaction, so the database itself refuses a write,
for example one inside a function. The grants of the database account behind
the connection still apply on top of your role. The reasons are in
[ADR 0004](adr/0004-sql-editor-rights.md).

### Running statements

- Ctrl+Enter (Cmd+Enter on a Mac) runs the statement. Tab and Shift+Tab leave
  the editor, Ctrl+Space shows suggestions for tables and columns.
- One statement runs at a time. A trailing semicolon is fine.
- `UPDATE` and `DELETE` without `WHERE` ask for a confirmation first.
- "Try only (roll back)" runs the statement in a transaction and rolls it back,
  so you see how many rows it would change. MariaDB commits structure changes
  at once, so it cannot try them.
- The result shows at most the chosen number of rows (100, 1,000 or 10,000)
  and at most 16 MiB. The time limit is 10 to 300 seconds.
- Stop ends a running statement, on the database server as well.
- Each statement runs on its own database connection, which is closed
  afterwards. Settings such as `SET search_path` or temporary tables do not
  carry over to the next statement.

### Query plans

"Show plan" runs `EXPLAIN` for the statement (PostgreSQL `EXPLAIN (FORMAT
JSON)`, MariaDB `EXPLAIN FORMAT=JSON`) and shows the plan as a diagram: each
step with the table or index it uses, its estimated cost and rows, and a bar
for its share of the cost. "Run and measure" runs the statement with
`EXPLAIN ANALYZE` (MariaDB `ANALYZE FORMAT=JSON`) and adds the measured rows
and time; the bars then show where the time goes, each step without the
steps below it. The Table tab lists the same steps with their level, for
screen readers and keyboard use.

"Run and measure" really runs the statement, so it needs the role the
statement needs, and an `UPDATE` or `DELETE` without `WHERE` asks first. It
always runs in a transaction that is rolled back, so nothing it changes
stays (MariaDB cannot roll back structure changes, so those are refused).
On MariaDB, "Show plan" for an `INSERT`, `UPDATE` or `DELETE` also runs in a
rolled-back transaction, because MariaDB refuses it in a read-only one. On
MariaDB before 11 the plan has no cost, so the bars follow the estimated
rows. A plan that cannot be read is shown as the server returned it.

### Tabs, history and saved queries

Every tab has its own statement and result. The history keeps your last 500
statements with their outcome, and you can open any of them in a new tab or
clear the history. Saved queries have a name and are visible only to you.

The audit log records every statement as typed, values included.
