# 8. Extensions and partitions

Date: 2026-12-07
Status: Accepted

## Context

Plan item 15 lists extensions and partitions among the PostgreSQL objects.
An extension belongs to a whole database. Installing one runs its script
with the rights of the connection's account, and the script can create
objects in any schema, including C functions when the account is a
superuser. A partitioned table can have thousands of partitions. Until now
the object tree hid them, so they had no page at all.

## Decision

- Extensions have a page per database, linked as the last entry below a
  PostgreSQL database in the object tree. Anyone with a role in the database
  sees the list. Installing, updating and removing need the Developer role
  on the whole database; a role on one schema is not enough, because the
  script can reach every schema.
- The request names an extension, a version and a schema. The server checks
  them against `pg_available_extensions`, `pg_available_extension_versions`,
  `pg_extension_update_paths` and the schemas of the database before it
  builds the statement. The database server quotes the name and schema as
  identifiers and the version as a literal, as in the table designer.
- Removing runs `DROP EXTENSION` without `CASCADE`. If other objects depend
  on the extension, the server refuses and names them, so removing never
  deletes a user's table or column on the side. Installing may use `CASCADE`
  to install the extensions the chosen one needs.
- Like other structure changes, each change shows its statement first, runs
  only as previewed (fingerprint), and on a production connection needs the
  extension's name typed to confirm.
- Partitions stay out of the object tree. The Structure tab of a partitioned
  table lists its direct partitions with bound, estimated rows and size,
  capped at 1,000, and a partition names its parent. Partitions in schemas
  the user may not see are left out before the cap; a parent there keeps
  its bound but is not named, and rows and sizes that would include hidden
  partitions are reported as unknown. A search for a
  partition's exact name finds it, so its page can load.
- The schema of an installed extension is only named to users who may see
  it.
- Partitions are only shown. Creating, attaching and detaching them needs a
  bound, which is SQL; that stays in the SQL editor, following ADR 0007.

## Consequences

A Developer with a role on the whole database can run any extension script
the server offers. Whether that includes superuser-only extensions depends
on the connection's account, the same as for every other change. Extensions
of other engines are out of scope: MariaDB has plugins, which belong to the
server and are not covered here.
