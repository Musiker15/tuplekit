# Threat model

Tuplekit holds credentials for database servers and is reachable over the web.
A compromised instance can read, change or delete every database it knows.
This document lists what we protect, who might attack it, and the measures
against each threat, ordered by the STRIDE categories.

It covers the server, the web interface, the internal storage and the
installation. It is reviewed whenever a feature adds a new way in or out, and
before every release.

## Assets

| Asset | Why it matters |
| --- | --- |
| Database credentials | Full access to the managed databases |
| Master key | Decrypts all stored credentials and TOTP secrets |
| Data in the managed databases | The reason the tool exists |
| Sessions | A stolen session acts as its user |
| Audit log | Evidence of who did what |
| User accounts, passkeys, TOTP secrets | Lead to sessions |

## Trust boundaries

1. Browser to reverse proxy (internet or internal network, TLS).
2. Reverse proxy to Tuplekit (`127.0.0.1` or Unix socket).
3. Tuplekit to the database servers (network, TLS with certificate check by default).
4. Tuplekit to the OIDC provider (network, TLS).
5. Tuplekit to its files: configuration, master key, SQLite database.

## Attackers

- Someone on the internet without an account.
- A signed-in user who tries to exceed their role.
- A database user who controls object names or cell contents that an
  administrator will later look at.
- Someone with read access to backups or the data directory, but not to the
  master key.
- A compromised dependency or build pipeline.

## Threats and measures

### Spoofing

| Threat | Measure |
| --- | --- |
| Guessing or stuffing passwords | Argon2id hashes, rate limits per account and per IP, passkeys preferred, second factor required for Owner and Admin |
| Taking over a fresh installation | No default password; the first account needs a one-time token that only appears in the server log |
| Phishing of passwords and TOTP codes | Passkeys are bound to the origin; TOTP codes cannot be reused within their time window |
| Forged OIDC responses | Signature, issuer, audience, nonce and PKCE are verified; the state is bound to the browser |
| Forged client IP through headers | `X-Forwarded-For` counts only from proxies listed in `trusted_proxies` |

### Tampering

| Threat | Measure |
| --- | --- |
| SQL injection through forms or object names | SQL is built on the server only; identifiers are quoted by driver functions, values are parameters; fuzz tests for quoting |
| SQL injection through the database user pages | Intents instead of SQL; privilege names from a fixed list per engine and object kind; names, hosts and values quoted by the database server; see ADR 0005 |
| SQL injection when dropping functions and other objects | The object is looked up on the server first; names are quoted by the server and the argument list of a PostgreSQL function is the server's own text |
| SQL injection through object actions or the storage engine | Actions come from a fixed list per kind of object; the object is looked up on the server and its names are quoted by the server; a sequence's start value must parse as a 64-bit integer and is written from that number; a storage engine must be one the server lists, in its spelling, and is quoted as a name |
| An event running with other rights after it is switched on or off | `ALTER EVENT` names the event's current definer, so MariaDB does not make the connection's account the definer; changing it would need `SET USER` |
| Losing data by changing a storage engine or restarting a sequence | Both show their SQL first and need the Developer role; changing the engine counts as destructive and, like restarting, needs the name typed on production connections |
| SQL injection through the table designer | The interface sends intents, not SQL; names of existing columns, constraints and tables come from the server; new names, comments, values and type names reach the server as parameters and come back quoted by it (PostgreSQL `quote_literal`, `to_regtype`; MariaDB `QUOTE()` with `NO_BACKSLASH_ESCAPES` switched off for that connection, types from a fixed list); `CHECK` constraints are built from conditions, not free SQL |
| Free SQL in the SQL editor doing more than the role allows | The server classifies each statement with the lexical rules of the engine (MariaDB's executable comments count as code); unknown statements count as structure changes; reads run in a read-only transaction; one statement per request; fuzz test for the classifier; see ADR 0004 |
| A foreign key in one schema or database holding back changes in another | A foreign key needs the Editor role or higher on the referenced schema (MariaDB: database), not only the right to see it |
| Command execution through the dump programs (a class pgAdmin had to fix in its export) | `pg_dump`, `pg_restore` and `mariadb-dump` start with argument lists, never through a shell, in an environment of their own; the database name goes in as a quoted connection string or after a check that it is no option; host, account and password are in files of a private directory (0600), not in arguments or the environment; the host must be a single name or address, is checked against the allow list and resolved first, and PostgreSQL's programs connect to that address; MariaDB over TLS resolves again, so it needs the name itself on the allow list |
| One user's backup read by another on a connection with own accounts per user | Such backups are visible only to their creator |
| A stolen backup file | Each file is encrypted (XChaCha20-Poly1305 in chunks) with a random key that the master key protects; cut, reordered or changed files are refused |
| Downloading or restoring a whole database by a stolen session | Both need a fresh passkey or TOTP confirmation; restoring also the database name; listing and downloading need a role on the whole database, restoring the Developer role on the target |
| SQL injection through maintenance functions (a class pgAdmin had to fix) | The request names an operation from a fixed list per engine and a table; the server resolves the table, quotes its name and builds the statement; operations that lock or rewrite a table need the table name on production connections |
| Maintenance blocking a production table or reaching partitions outside the role | A lock timeout of ten seconds; a partitioned table needs the role on every partition's schema |
| Changing server settings to weaken it (logging off, limits raised) | Needs the Developer role on the whole connection and a fresh passkey or TOTP confirmation; the setting must be one the server lists and may not be fixed; values are checked by type and quoted by the server, MariaDB numbers and ON or OFF are parsed and written by Tuplekit; SQL preview with fingerprint; see ADR 0009 |
| A replication password shown in the settings or kept in the audit log | Settings that can hold credentials (known ones and names such as `wsrep_sst_auth` or `...secret`) are listed as `********` as defense in depth, and the audit log masks the new value |
| A Developer of one database changing server settings or roles in the SQL editor | Statements for the whole server need the Developer role on the whole connection; see ADR 0004 and 0009 |
| Installing an extension that runs code with the account's rights | Needs the Developer role on the whole database; name, version and schema must be ones the server lists and are quoted by the server; SQL preview with fingerprint; name confirmation on production connections; see ADR 0008 |
| Free SQL on MariaDB naming a database the role does not cover | On MariaDB the SQL editor needs a role on the whole connection, because a statement can name any database of the server; see ADR 0004 |
| SQL injection through the definition editor | The interface sends form fields, not SQL; names, the schema and types come back quoted by the database server, the body, defaults and trigger arguments are string literals quoted by it; language, trigger function, table and columns are taken from the server's catalog in its spelling; every other field is a fixed choice; see ADR 0007 |
| Catalog text written back into a statement of the definition editor | `SET` values are split like PostgreSQL does and every value is a literal quoted by the server; values that do not split send the function to the SQL editor; every statement runs prepared, so one text holds one statement; catalog text and the statement share one connection and search path; see ADR 0007 |
| The definition editor changing another object than the confirmed one | A change is written from the catalog entry of the object that was looked up and confirmed: its name, argument list, result and (for a trigger) table come from the server, not the request; the fingerprint covers the statements |
| A function body reaching other schemas | Writing functions and triggers needs the Developer role on the whole database, like structure changes in the SQL editor |
| Cross-site request forgery | `SameSite=Strict` cookies, CSRF token on every changing request, Origin check |
| Changing the audit log afterwards | Append-only table with triggers, hash chain over all entries, verify command |
| Changing stored credentials on disk | Authenticated encryption (XChaCha20-Poly1305) with the record id as associated data |

### Repudiation

| Threat | Measure |
| --- | --- |
| A user denies an action | Every request is logged with user, time, IP, connection, statement and result; the log can be forwarded to syslog |

### Information disclosure

| Threat | Measure |
| --- | --- |
| Stored XSS through object names or cell values | Names and values are always rendered as text, never as HTML; strict Content Security Policy without inline scripts |
| Statements of other users in the server overview | Sessions and locks need a role on the whole connection; see ADR 0006 |
| Passwords of database users in logs | PostgreSQL gets only a SCRAM-SHA-256 verifier; MariaDB hashes the password on a connection kept out of its slow and general log, and the change is refused when that is not possible or the audit plugin logs queries; hashes are masked in the preview, the audit log and error messages |
| Credentials reaching the browser | The API never returns passwords; responses only say whether a password is set |
| Reading the SQLite file or a backup of it | Credentials and TOTP secrets are encrypted; the master key lives outside the database (file with mode 0600, environment variable or systemd-creds) |
| Sniffing traffic to the database | TLS with certificate verification is the default for new connections |
| Data visible to the wrong role | Server-side permission check on every request; read-only access is also enforced in the database |
| Tuplekit used to reach internal hosts (SSRF) | Connections only to hosts on an allow list; the resolved IP is checked and dialled directly |

### Denial of service

| Threat | Measure |
| --- | --- |
| Huge results exhausting memory | Paged results, streamed exports, row and time limits per statement |
| Large imports and exports exhausting memory or disk | Files are streamed in both directions; at most 1 GiB per upload; an SQL file is stored in the data directory only while it runs |
| Long statements in the SQL editor | Time limit of at most 300 seconds, at most 10,000 rows and 16 MiB per result, a stop button that also stops the statement on the database server |
| Login floods | Rate limits; Argon2id cost is bounded |
| Slow clients holding connections | Header and idle timeouts on the HTTP server |

### Elevation of privilege

| Threat | Measure |
| --- | --- |
| An endpoint without a permission check | Every route declares its permission; a test calls every endpoint with every role and fails on unexpected access |
| Command execution through export or backup | External programs get argument lists, never a shell; no `COPY ... PROGRAM`, no `LOAD DATA LOCAL`, no free server paths |
| An SQL file running statements the role does not allow | The whole file is split and every statement checked before the first one runs; the splitter and the classifier are fuzz-tested against each other |
| File or program access on the database server through the SQL editor (`COPY`, `LOAD DATA`, `INTO OUTFILE`) | Counted as statements for the whole server, so they need the Developer role on the whole connection; the grants of the database account limit them further |
| A statement hidden in a string by a session that reads strings differently (`NO_BACKSLASH_ESCAPES`, `ANSI_QUOTES`, `standard_conforming_strings = off`) | The editor and the import read these settings from their session and classify in that mode; a statement that names them is read in every mode; the import follows a plain `SET` and reads the live setting again before each statement whose rights depend on it; sessions with a client character set other than UTF-8 are refused |
| A second statement hidden in the text of one | The classifier counts statements; MariaDB runs without multi-statements, and PostgreSQL statements go over the extended protocol, which refuses a second one |
| A write disguised by a MariaDB versioned comment that the server skips (`/*!999999 SELECT */ DROP TABLE t`) | The classifier reads the statement with and without versioned comments and keeps the stronger result; a comment nested in an executable comment needs the Developer role on the whole connection; `--` comments, words that start with digits and characters from U+0080 on follow the servers' lexers |
| DDL or role changes hidden in a `DO` block by an Editor | On PostgreSQL `DO` needs the Developer role on the whole connection; functions and procedures, and server functions in queries (`pg_read_file`, `lo_export`, `LOAD_FILE()`), are limited only by the grants of the database account, so connections for users with narrow roles should use an account without superuser rights |
| Rows exposed by switching row-level security off or dropping a policy | Needs the Developer role on the schema, a fresh passkey or TOTP confirmation and on production connections the table's name; the preview marks changes that let rows through; new policies go through the SQL editor's rules; see ADR 0011 |
| Policy conditions naming objects a reader may not see | The conditions are part of the table's structure and shown to anyone with a role in its schema, like check constraints and defaults; a condition can name tables in other schemas and constants; see ADR 0011 |
| Rights on future objects handed out unnoticed (default privileges) | Part of the database users page: Developer role on the whole connection and a fresh confirmation; they show up in the account's list of privileges; see ADR 0011 |
| Ending other people's sessions by mistake or with a stolen session | Needs a role on the whole connection and a confirmation, on production connections also passkey or TOTP; session ids are checked numbers; see ADR 0006 |
| Granting server-wide rights by mistake or with a stolen session | Managing database users needs a role on the whole connection and a passkey or TOTP confirmation; powerful rights also need the account name typed in; see ADR 0005 |
| A stolen session used for destructive actions | Passkey or TOTP confirmation before dangerous actions such as changing permissions |
| A compromised process gaining the host | Unprivileged system user, systemd sandboxing, container without root and with a read-only file system |
| A compromised dependency | Pinned versions, Dependabot, govulncheck, CodeQL, dependency review, signed releases with an SBOM |

## Known gaps

- Tuplekit has not had an external security review yet. One is planned before
  version 1.0.
- Anyone with root on the host can read the master key and the memory of the
  process. The host has to be trusted.
