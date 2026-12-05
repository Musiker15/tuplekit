# Security policy

Tuplekit stores credentials for database servers and is reachable over the
web. Please report security problems privately so they can be fixed before
anyone else learns about them.

## Supported versions

Tuplekit has not been released yet. Until version 1.0, only the latest
release receives security fixes.

| Version | Supported |
| --- | --- |
| latest release | yes |
| older releases | no |

## Reporting a vulnerability

Use GitHub's private vulnerability reporting:
[Report a vulnerability](https://github.com/Musiker15/tuplekit/security/advisories/new).

Please do not open a public issue, discussion or pull request for a security
problem.

A useful report says which version or commit you tested, how to reproduce the
problem, and what an attacker gains. A proof of concept helps, but is not
required.

You will get a first answer within seven days. Once a fix is ready, it is
released together with a GitHub security advisory. If you want to be credited,
say so in the report.

## Scope

In scope: the Tuplekit server, the web interface, the official Docker image,
the `.deb` package and the example configurations under `deploy/`.

Out of scope: vulnerabilities in PostgreSQL, MariaDB, the reverse proxy or the
operating system themselves. Report those to the respective projects.

The threat model is in [docs/threat-model.md](docs/threat-model.md).
