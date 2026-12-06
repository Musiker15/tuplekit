# 6. Rights in the server overview

Date: 2026-12-06
Status: Accepted

## Context

The server overview (plan item 14) lists every session of a database
server with the statement it runs, the locks, and the sizes of databases and
tables. Statements of other users can contain data from any database, and
stopping a statement or ending a session interrupts someone else's work.

## Decision

- Sessions and locks need Owner, Admin or Developer on the whole connection,
  the same rule as for database users (ADR 0005). Stopping a statement and
  ending a session need the same role.
- Stopping needs a confirmation dialog in the interface. On a production
  connection the server also asks for a fresh passkey or TOTP confirmation.
- Session ids are numbers checked on the server; MariaDB's `KILL` gets the
  number formatted by Tuplekit, PostgreSQL gets it as a parameter.
- Sizes are shown to everyone who can see a database. The list of databases
  and the tables of one database are filtered by the user's roles.
- The overview only reads and refreshes on request or, if the user switches
  it on, every five seconds.

## Consequences

What the overview shows still depends on the database account of the
connection: PostgreSQL hides other roles' statements without
`pg_read_all_stats`, MariaDB lists only the account's own sessions without
`PROCESS` and then cannot read transactions and locks either, and PostgreSQL
shows sizes only for databases the account may connect to. The list of
database sizes and the tables of one database are separate requests, because
each is costly on a large server.
