# Tuplekit

[![CI](https://github.com/Musiker15/tuplekit/actions/workflows/ci.yml/badge.svg)](https://github.com/Musiker15/tuplekit/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/Musiker15/tuplekit/badge)](https://scorecard.dev/viewer/?uri=github.com/Musiker15/tuplekit)
[![License: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSE)

A self-hosted web dashboard for working with PostgreSQL and MariaDB.

Tuplekit is meant to replace phpMyAdmin and pgAdmin for everyday work: browsing
and editing data, running SQL, designing tables and administering the server,
with one interface for both database systems. It runs as a single binary on
Debian 13 or in Docker, behind Apache2 or nginx.

Several users with roles can share one installation. Users sign in with
passkeys, a password plus TOTP, or OpenID Connect. Database credentials are
stored encrypted and never reach the browser, and every action ends up in an
append-only audit log.

[Deutsche Fassung](README.de.md)

## Status

Version 0.2 covers day-to-day data work and running PostgreSQL and MariaDB
servers: the object tree, the data table, the SQL editor, the table designer,
import and export, functions, triggers and other objects, database users
and privileges, the server overview, configuration, maintenance, backups with
restore tests and query analysis, on PostgreSQL also extensions, partitions,
row-level security and default privileges, with sign-in, roles and the audit
log. Comfort features such as a command
palette, schema comparison and replication status come in later milestones.
Tuplekit has not had an external security review yet; that is planned before
version 1.0. The full plan is in
[docs/PLAN.md](docs/PLAN.md) (German).

## Quick start for developers

You need Docker and Git. Go and Node run in containers.

```sh
git clone https://github.com/Musiker15/tuplekit.git
cd tuplekit
docker compose up
```

The app is then available at <http://localhost:8080>.

## Documentation

| Topic | Link |
| --- | --- |
| Installation | [docs/install.md](docs/install.md) |
| Configuration | [docs/configuration.md](docs/configuration.md) |
| Using Tuplekit: object tree, data table, SQL editor | [docs/usage.md](docs/usage.md) |
| Development environment | [docs/development.md](docs/development.md) |
| Architecture | [docs/architecture.md](docs/architecture.md) |
| Threat model | [docs/threat-model.md](docs/threat-model.md) |
| Architecture decisions | [docs/adr/](docs/adr/) |
| Glossary for UI texts | [docs/style/glossary.md](docs/style/glossary.md) |
| Project plan (German) | [docs/PLAN.md](docs/PLAN.md) |

## Help and contributing

Ask questions in [GitHub Discussions](https://github.com/Musiker15/tuplekit/discussions)
and report bugs as [issues](https://github.com/Musiker15/tuplekit/issues).
Security problems go through [private reporting](SECURITY.md), never into a
public issue.

Contributions are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) explains the
setup and the sign-off (DCO) every commit needs. Everyone taking part follows
the [Code of Conduct](CODE_OF_CONDUCT.md).

## License

Tuplekit is licensed under the [GNU Affero General Public License v3.0 only](LICENSE).
If you run a modified version for others, you have to offer them its source code.
