# SPDX-License-Identifier: AGPL-3.0-only
# Image built by GoReleaser from the already compiled binary. Same runtime as
# the root Dockerfile, which builds everything from source.
FROM debian:13-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
ARG TARGETPLATFORM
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
COPY ${TARGETPLATFORM}/tuplekit /usr/bin/tuplekit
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
