# SPDX-License-Identifier: AGPL-3.0-only
# Development image with Go, Node and the tools used by the dev environment.
FROM golang:1.27-trixie
COPY --from=node:26-trixie-slim /usr/local/bin/node /usr/local/bin/node
COPY --from=node:26-trixie-slim /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
 && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
 && go install github.com/air-verse/air@v1.67.4 \
 && go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
WORKDIR /src
