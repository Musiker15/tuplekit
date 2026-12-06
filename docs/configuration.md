# Configuration

Tuplekit reads `/etc/tuplekit/config.toml` (another file with `-config` or
`TUPLEKIT_CONFIG`). Environment variables override the file. Unknown keys in
the file are an error, so a typo does not go unnoticed.

`tuplekit doctor` checks the configuration, the master key, the internal
database, the audit log and the identity provider.

## General

| Key | Environment variable | Default | Meaning |
| --- | --- | --- | --- |
| `listen` | `TUPLEKIT_LISTEN` | `127.0.0.1:8080` | TCP address or `unix:/path/to.sock` |
| `public_url` | `TUPLEKIT_PUBLIC_URL` | `http://localhost:8080` | Address users open, with a sub path if any (`https://example.com/db`). Must be HTTPS unless the host is localhost. Passkeys and OIDC depend on it. |
| `data_dir` | `TUPLEKIT_DATA_DIR` | `/var/lib/tuplekit` | Internal SQLite database, and `tmp/` for SQL files while they run |
| `trusted_proxies` | `TUPLEKIT_TRUSTED_PROXIES` | `127.0.0.1/32`, `::1/128`, `unix` | Peers whose `X-Forwarded-For` header counts. `unix` trusts clients on the Unix socket. |
| `log_level` | `TUPLEKIT_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |

## Master key

The master key encrypts stored database passwords and TOTP secrets. It never
lives in the database. Tuplekit looks for it in this order:

1. `TUPLEKIT_MASTER_KEY` (base64, 32 bytes)
2. the systemd credential `master-key` (`LoadCredential=master-key:...`)
3. the file in `master_key.file` (`TUPLEKIT_MASTER_KEY_FILE`), default
   `<data_dir>/master.key`

If none exists, Tuplekit creates the file with mode 0600 on the first start.
A key file that group or others can read is refused. Back up the key
separately from the data directory: a backup of both together is as good as a
backup without encryption.

To replace the key, stop Tuplekit and run:

```sh
tuplekit rotate-key -new-key /etc/tuplekit/master.key.new
```

All secrets are re-encrypted in one transaction. Then put the new key in place
of the old one and start Tuplekit again.

## Sessions

| Key | Environment variable | Default |
| --- | --- | --- |
| `session.idle_timeout` | `TUPLEKIT_SESSION_IDLE_TIMEOUT` | `30m` |
| `session.absolute_timeout` | `TUPLEKIT_SESSION_ABSOLUTE_TIMEOUT` | `12h` |
| `session.reauth_window` | `TUPLEKIT_SESSION_REAUTH_WINDOW` | `5m` |

The reauth window is how long a passkey or TOTP confirmation allows dangerous
actions such as changing roles or deleting a user.

## Single sign-on (OIDC)

```toml
[oidc]
enabled = true
issuer = "https://auth.example.com/application/o/tuplekit/"
client_id = "tuplekit"
client_secret_file = "/etc/tuplekit/oidc-secret"
display_name = "Company login"
groups_claim = "groups"

[[oidc.role_mapping]]
group = "dba"
role = "admin"
```

The redirect URI to register at the provider is
`<public_url>/api/v1/auth/oidc/callback`. The client secret can also come from
`TUPLEKIT_OIDC_CLIENT_SECRET`; role mappings from
`TUPLEKIT_OIDC_ROLE_MAPPING="dba=admin,devs=developer"`.

Roles from the provider are replaced at every sign-in. Owners and admins also
need a passkey or TOTP in Tuplekit itself, even when they sign in through
OIDC. An account from the provider is never linked to an existing local
account with the same name.

## Connections

| Key | Environment variable | Default |
| --- | --- | --- |
| `connections.allowed_hosts` | `TUPLEKIT_ALLOWED_HOSTS` | `localhost`, `127.0.0.1`, `::1` |
| `connections.connect_timeout` | `TUPLEKIT_CONNECT_TIMEOUT` | `10s` |

Tuplekit only connects to database servers on the allow list. Entries are host
names, `*.example.com` wildcards, IP addresses and CIDR ranges. For a name that
is not listed itself, every address it resolves to must be in a listed range.

## Audit log

| Key | Environment variable | Default | Meaning |
| --- | --- | --- | --- |
| `audit.retention_days` | `TUPLEKIT_AUDIT_RETENTION_DAYS` | `0` | Delete entries older than this; `0` keeps everything |
| `audit.forward` | `TUPLEKIT_AUDIT_FORWARD` | empty | Copy each entry as JSON to `stdout` or `syslog` |
| `audit.mask_values` | `TUPLEKIT_AUDIT_MASK_VALUES` | `true` | Replace statement parameters with `***`. Statements from the SQL editor are logged as typed, values included |

Every API request is logged with user, time, IP, connection, statement and
result. Each entry contains the hash of the previous one;
`tuplekit audit-verify` and the audit page detect changed or removed entries.
Removing old entries through retention keeps the rest verifiable.
