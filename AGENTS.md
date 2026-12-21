# Tuplekit: instructions for Claude Code

Tuplekit is a self-hosted web dashboard that replaces phpMyAdmin and pgAdmin
for day-to-day work: data editing and server administration for PostgreSQL and
MariaDB in one interface. License: AGPL-3.0-only.

## Read this first

`docs/PLAN.md` is the approved project plan (written in German, approved by
Moritz on 2 December 2026). It is the source of truth for scope, order,
stack, security and process. Read it completely at the start of every session.

If this file and the plan disagree, or the plan does not cover a decision,
stop and ask Moritz. Do not guess.

Talk to Moritz in German. Code, comments, commit messages and repository
documentation are in English unless the plan says otherwise.

## Fixed decisions

- Databases: PostgreSQL 17 and newer, MariaDB 10.6 and newer. No MySQL, no
  SQLite as managed targets. Keep the driver interface open for more engines.
- Target: Debian 13, native (`.deb`, systemd) or Docker, always behind an
  Apache2 or nginx reverse proxy.
- Backend: Go, one binary with the frontend embedded. Frontend: React,
  TypeScript, Vite, React Aria Components, Tailwind CSS.
- Internal storage: embedded SQLite (`modernc.org/sqlite`).
- Multi-user with roles from the first version. Login with passkeys,
  password plus TOTP, and OIDC from the first version.
- No AI features in the product.
- Host agent: not before phase 4.
- Contributions: DCO sign-off, no CLA.

## Order of work

Build in the order of section 5 of the plan. Milestone M0 (items 1 to 7)
comes before any feature. Do not start a later item while an earlier one is
unfinished, unless Moritz says so.

Work on your own until the next milestone. Ask Moritz only when he has to
decide:

- anything public and irreversible (first release, making the repository
  public, force-push, deleting data or history),
- a trade-off between security and convenience,
- dropping or postponing a planned feature,
- anything that costs money or needs access you do not have.

## Security rules (section 4 of the plan)

- Every request is authenticated, authorized on the server and audit-logged.
- SQL is assembled only on the server. Identifiers are quoted through driver
  functions, values are always parameters.
- Object names and cell values are untrusted. Never render them as HTML.
- External programs such as `pg_dump` are started with argument lists, never
  through a shell.
- Database credentials are encrypted at rest and never sent to the browser.
- The service binds to `127.0.0.1` or a Unix socket by default.
- Every API endpoint is covered by the role matrix test.

## Testing

- Run the full test suite yourself before every push. Tests run against real
  PostgreSQL and MariaDB versions in Docker, not mocks.
- Never report something as tested that you did not run. State plainly what
  you could not test (for example real screen readers).
- No merge without green CI.

## Languages and text quality

- English is the source language. German must be complete from the first
  commit; CI fails when a German string is missing.
- Run every English text through the `humanizer` skill and every German text
  through the `menschlich` skill before committing. This covers UI text, error
  messages, README, documentation, release notes and templates.
- Exceptions: verbatim standard texts (license, Code of Conduct, DCO text).
- Recurring terms and labels follow the glossary in `docs/style/`.
- If one of the two skills is not available in the session, stop and tell
  Moritz instead of skipping the step.

## Accessibility

Target is WCAG 2.2 level AA. Everything must work by keyboard. Run axe-core on
every page in CI. Graphical views need an equivalent table view.

## Git and repository

- Feature branches and pull requests, also when working alone.
- Conventional Commits, signed off with `git commit -s` (DCO).
- Every source file carries the SPDX header `AGPL-3.0-only`.
- Repository layout and required files: section 10 of the plan.
- Before every push, review the change with the superpowers skill
  `requesting-code-review` and fix what it finds. Order: tests and lint
  green, review, fixes, then commit and push. This also applies to fixes
  made while Auto-fix watches a pull request.
- Turn on the desktop app's Auto-fix for every pull request right after
  opening it, without asking.
- Fix code scanning alerts in the code. Never dismiss or hide them. The
  data-flow path is in the analysis SARIF
  (`gh api -H "Accept: application/sarif+json" repos/Musiker15/tuplekit/code-scanning/analyses/<id>`).
  Scorecard alerts that are not about code (best practices badge, project
  age, reviews by a second person) go to Moritz instead.

## A feature is done when

- it works on PostgreSQL and MariaDB, or the plan marks it as single-engine,
- it has tests,
- English and German text exist and passed the text quality step,
- it passes the accessibility checks,
- it appears in the audit log,
- it is documented.

## After each work phase

List every changed file with its full path, so Moritz knows exactly what
changed.
