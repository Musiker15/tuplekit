# Development

## Requirements

Docker with Compose and Git. Go and Node run in containers.

## Starting the environment

```sh
docker compose up
```

| Service | Address | Notes |
| --- | --- | --- |
| Tuplekit | <http://localhost:8080> | Go rebuilds on change (air), the frontend with `vite build --watch`. Reload the page after a change. |
| Dex (OIDC) | <http://localhost:5556/dex> | Mock login without a password ("Kilgore Trout", group `authors`), or `dev@example.com` / `tuplekit-dev` |
| PostgreSQL 17 / 18 / 19 | `127.0.0.1:5417` / `5418` / `5419` | User `tuplekit`, password `tuplekit-dev`, database `sample` |
| MariaDB 10.6 / 10.11 / 11.4 / 11.8 | `127.0.0.1:33106` / `33111` / `33114` / `33118` | User `tuplekit`, password `tuplekit-dev`, database `shop` |

Inside the Compose network the databases are reachable as `pg17`, `pg18`,
`pg19`, `mariadb106`, `mariadb1011`, `mariadb114` and `mariadb118` on their
default ports.

PostgreSQL 18 and MariaDB 11.8 also contain the table `shop.events` with
10 million rows. Creating it takes a few minutes on the first start.

The sample schema contains a table and a column whose names are HTML
(`<img src=x onerror=alert(1)>`). They must show up as plain text everywhere.

The app keeps its data in the volume `app-data`. To start over, run
`docker compose down -v`.

## Tests and checks

Go runs in a container through `scripts/go.sh`:

```sh
scripts/go.sh test ./...
scripts/go.sh vet ./...
```

Integration tests start real database servers with testcontainers. They need
access to the Docker socket, which `scripts/go.sh` mounts. The backup tests
also need `pg_dump` and `mariadb-dump`; the toolbox image has them, and
without them those tests are skipped unless `TUPLEKIT_REQUIRE_DUMP_TOOLS` is
set, as in the CI:

```sh
docker compose build toolbox
GO_IMAGE=tuplekit-toolbox TUPLEKIT_REQUIRE_DUMP_TOOLS=1 scripts/go.sh test -tags integration ./...
```

The browser test for backups runs a backup only with `E2E_DUMP_TOOLS=1`,
where `pg_dump` is installed next to the Tuplekit server.

Frontend checks, run in `web/`:

```sh
npm ci
npm run typecheck
npm run lint
npm run format:check
npm run check:i18n
npm test
npm run build
```

`npm run gen:api` regenerates `web/src/api/schema.d.ts` from
`api/openapi.yaml`. The CI fails when the generated file is out of date.

Linting Go code with the toolbox image:

```sh
docker compose run --rm --no-deps app golangci-lint run
```

## Browser tests

The browser tests start their own Tuplekit server under the sub path `/db`,
with an empty data directory, and run in Chromium and Firefox. Every page is
checked with axe-core against WCAG 2.2 A and AA, and the tests fail on any
console error, so a Content Security Policy violation is caught too.

They need a built binary in `bin/` (with the frontend embedded), Dex from
`docker compose up` and a PostgreSQL server:

```sh
cd web
npm run build
cd ..
scripts/go.sh build -o bin/tuplekit ./cmd/tuplekit
cd web
npx playwright install chromium firefox
E2E_PG_PORT=5418 E2E_PG_PASSWORD=tuplekit-dev npx playwright test
```

On Windows, build `bin/tuplekit.exe` with `GOOS=windows`. Passkeys are tested
with Chromium's virtual authenticator only, because Firefox has no such
interface. Set `E2E_NO_OIDC=1` to skip the single sign-on test when Dex is not
reachable.

Screen reader tests with NVDA and Orca are done by hand before larger
releases; automated checks cannot replace them.

## Lint exceptions

- `react/incompatible-library` is off. It warns that TanStack Virtual cannot be
  memoized by the React Compiler, which Tuplekit does not use.
- `web/src/components/DataGrid.tsx` turns off `jsx-a11y/prefer-tag-over-role`.
  Virtualized rows are positioned, and positioned `<tr>` elements lose their
  table semantics in browsers, so the grid uses divs with ARIA roles as in the
  WAI-ARIA grid examples.
