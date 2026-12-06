# SPDX-License-Identifier: AGPL-3.0-only
# Production image: one binary with the embedded frontend, plus the dump
# programs for every supported server version (needed for backups later).

FROM node:26-trixie-slim@sha256:0266f6c9d930c7e62881a56f737231ea23fc02b0e96703da0784a09032f71389 AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
COPY api/ /src/api/
RUN npm run build

FROM golang:1.27-trixie@sha256:0265811751813d84b20ece57dc7af6c2f9832595c5e8dc3d138f05aca9f9bf28 AS build
ARG VERSION=dev
ARG COMMIT=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/Musiker15/tuplekit/internal/version.Version=${VERSION} -X github.com/Musiker15/tuplekit/internal/version.Commit=${COMMIT}" \
      -o /out/tuplekit ./cmd/tuplekit

FROM debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
# PostgreSQL clients 17 to 19 from the PGDG repository and the MariaDB client.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl gnupg \
 && install -d /usr/share/postgresql-common/pgdg \
 && curl -fsSL https://www.postgresql.org/media/keys/ACCC4CF8.asc | gpg --dearmor -o /usr/share/postgresql-common/pgdg/apt.gpg \
 && echo "deb [signed-by=/usr/share/postgresql-common/pgdg/apt.gpg] https://apt.postgresql.org/pub/repos/apt trixie-pgdg main" > /etc/apt/sources.list.d/pgdg.list \
 && apt-get update \
 && apt-get install -y --no-install-recommends postgresql-client-17 postgresql-client-18 postgresql-client-19 mariadb-client \
 && apt-get purge -y curl gnupg && apt-get autoremove -y \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --system --gid 10001 tuplekit \
 && useradd --system --uid 10001 --gid tuplekit --home-dir /var/lib/tuplekit --shell /usr/sbin/nologin tuplekit \
 && install -d -o tuplekit -g tuplekit -m 0700 /var/lib/tuplekit
COPY --from=build /out/tuplekit /usr/bin/tuplekit
COPY LICENSE /usr/share/doc/tuplekit/LICENSE

ENV TUPLEKIT_LISTEN=0.0.0.0:8080 \
    TUPLEKIT_DATA_DIR=/var/lib/tuplekit \
    TUPLEKIT_CONFIG=/etc/tuplekit/config.toml
USER 10001:10001
VOLUME ["/var/lib/tuplekit"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["/usr/bin/tuplekit", "healthcheck"]
ENTRYPOINT ["/usr/bin/tuplekit"]
CMD ["serve"]
