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
access to the Docker socket, which `scripts/go.sh` mounts.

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
