#!/bin/sh
# SPDX-License-Identifier: AGPL-3.0-only
# Fails when a source file lacks the SPDX license header.
set -eu
cd "$(dirname "$0")/.."
missing=0
for f in $(git ls-files '*.go' '*.ts' '*.tsx' '*.mjs' '*.js' '*.sh' '*.css' '*Dockerfile*' | grep -v -e '^web/src/api/schema.d.ts$' -e '/dist/'); do
  if ! head -n 5 "$f" | grep -q 'SPDX-License-Identifier: AGPL-3.0-only'; then
    echo "missing SPDX header: $f"
    missing=1
  fi
done
exit $missing
