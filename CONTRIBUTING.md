# Contributing to Tuplekit

Thanks for helping. This file covers what you need for a first pull request.
The plan behind the project is in [docs/PLAN.md](docs/PLAN.md) (German), the
architecture in [docs/architecture.md](docs/architecture.md).

## Before you start

For anything larger than a small fix, open an issue or a discussion first, so
we can agree on the approach before you spend time on code. Security problems
go through [private reporting](SECURITY.md).

## Development environment

You need Docker and Git. Go and Node run in containers, so you do not have to
install them.

```sh
docker compose up
```

This starts the app with automatic rebuilds, PostgreSQL 17, 18 and 19,
MariaDB 10.6, 10.11, 11.4 and 11.8, a Dex OIDC provider and sample data.
[docs/development.md](docs/development.md) lists ports, test users and the
commands for tests and linting.

## Sign-off (DCO)

Every commit needs a `Signed-off-by` line. With it you confirm the
[Developer Certificate of Origin](https://developercertificate.org/): you wrote
the change or have the right to submit it under the project's license.

```sh
git commit -s -m "feat: add connection test"
```

The CI rejects pull requests with commits that are not signed off. There is no
contributor license agreement.

## Commits and pull requests

- Work on a branch and open a pull request against `main`.
- Write commit messages as [Conventional Commits](https://www.conventionalcommits.org/):
  `feat:`, `fix:`, `docs:`, `test:`, `refactor:`, `chore:`, `ci:`.
- A pull request is merged only when the CI is green.
- Every source file starts with the line `SPDX-License-Identifier: AGPL-3.0-only`
  in a comment.

## When a feature is done

- It works on PostgreSQL and MariaDB, unless it is marked as single-engine.
- It has tests that run against real database servers, not mocks.
- Its texts exist in English and German. The CI fails when a German text is
  missing. Use the terms from the [glossary](docs/style/glossary.md).
- It can be used by keyboard alone and passes the axe accessibility checks.
- Its actions appear in the audit log.
- It is documented.

## Security rules for code

- Every API endpoint checks authentication and permissions on the server and
  writes to the audit log. A test checks every endpoint against every role.
- SQL is built only on the server. Identifiers are quoted by the driver,
  values are always passed as parameters.
- Object names and cell values are untrusted. Never render them as HTML.
- External programs are started with argument lists, never through a shell.
- Database credentials never leave the server.

## Code style

Code, comments and identifiers are in English. Go code is formatted with
`gofmt` and checked with golangci-lint. The frontend uses Prettier and oxlint.
