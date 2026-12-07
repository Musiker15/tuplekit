# 10. Logical backups

Date: 2026-12-07
Status: Accepted

## Context

Plan item 18 asks for logical backups and restores as background jobs with
`pg_dump`, `pg_restore` and `mariadb-dump`, a schedule, encryption, download
and a restore test. The dump programs run on the Tuplekit server and reach
the database over the network. pgAdmin had to fix command execution in its
export, so how these programs start matters as much as who may start them.

## Decision

- A backup holds a whole database. Listing and downloading need a role on
  the whole database; creating, deleting, restoring and scheduling need the
  Developer role there. A restore test creates a database, which acts on
  the whole server (ADR 0009), so it needs the Developer role on the whole
  connection. Downloading and restoring are the "complete export" and
  "restore" of plan section 4: both need a fresh passkey or TOTP
  confirmation, and a restore needs the target database's name typed again.
- The programs start with argument lists, never through a shell, with an
  environment of their own (`HOME` in a private directory, so `~/.pgpass`
  and `~/.my.cnf` of the service do not count). Host, port, account and
  password go into files of a private 0600 directory: `PGPASSFILE` for
  PostgreSQL, `--defaults-file` for MariaDB. The PostgreSQL database name is
  passed as a quoted connection string, so a name with `=` cannot add
  parameters; names starting with `-` are refused.
- The host must be a single name or address (no lists, so libpq cannot try
  an unchecked host first). It is checked against the allow list and
  resolved by Tuplekit; PostgreSQL's programs connect to the checked
  address (`PGHOSTADDR`), and so does MariaDB's without TLS. With TLS the
  MariaDB client gets the host name to check the certificate and resolves
  it again, so a backup over TLS needs the name itself on the allow list; a
  name allowed only through an address range is refused. Names on the list
  are trusted by the operator and may resolve as DNS says.
- On a connection where every user stores an own database account, a
  backup holds what its creator's account could read. Only the creator sees,
  downloads, restores and tests it.
- A backup starts only with at least 1 GiB free on the data disk, which the
  internal database and the audit log share. System databases (`mysql`,
  `sys`, the PostgreSQL templates) are no restore target.
- Each backup file is encrypted with a random key in chunks of 64 KiB with
  XChaCha20-Poly1305 (the STREAM construction): the nonce holds the chunk's
  number and a flag for the last one, so cut, reordered or changed files
  are refused. The file key is stored encrypted with the master key and
  `rotate-key` re-encrypts it. Downloads and restores decrypt on the fly.
- `pg_dump` must be at least as new as the server; Tuplekit uses the newest
  installed version and refuses with a clear message when it is too old.
- PostgreSQL dumps use the custom format and restore with `pg_restore
  --clean --if-exists --single-transaction --exit-on-error`. MariaDB dumps
  are SQL with `--single-transaction`, routines, triggers and events, and
  without `CREATE DATABASE`, so they restore into any database.
- A download announces its length, so a file found damaged midway ends as
  an incomplete download; the page first asks with `check=1` whether the
  download may start, which brings up the passkey or TOTP confirmation. A
  MariaDB restore reads the whole file once before it applies anything,
  because MariaDB cannot roll back. A backup cannot be deleted while it is
  restored or tested.
- Jobs run in the Tuplekit process, two at a time, for at most six hours.
  The rows keep status, size, the program's version and the end of its
  output. A restart marks running jobs as failed and removes their files.
- Schedules run daily, weekly or every n hours in UTC and keep the newest
  n backups. They need a stored database account, because nobody is signed
  in when they run; their start is in the service log, not in the audit
  log, which records requests.

## Consequences

The Tuplekit server needs the client packages, and disk space for the
backups in its data directory. MariaDB events in a backup become active
where it is restored, also in the temporary database of a restore test. Physical backups with point-in-time recovery
remain for the host agent of phase 4.
