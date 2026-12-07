#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Runs the Go toolchain in a container, so Go does not need to be installed.
# Usage: scripts/go.sh test ./...
# The backup tests need pg_dump and mariadb-dump; run them with the
# toolbox image: GO_IMAGE=tuplekit-toolbox (docker compose build toolbox).
set -eu
GO_IMAGE="${GO_IMAGE:-golang:1.27}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) ROOT="$(cd "$ROOT" && pwd -W)" ;; esac
exec env MSYS_NO_PATHCONV=1 docker run --rm \
  -v "$ROOT:/src" -w /src \
  -v tuplekit-gomod:/go/pkg/mod -v tuplekit-gocache:/root/.cache/go-build \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -e TESTCONTAINERS_HOST_OVERRIDE="${TESTCONTAINERS_HOST_OVERRIDE:-host.docker.internal}" \
  -e TUPLEKIT_TEST_IMAGES -e TUPLEKIT_REQUIRE_DUMP_TOOLS -e GOFLAGS \
  "$GO_IMAGE" go "$@"
